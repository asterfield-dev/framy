// SPDX-License-Identifier: Apache-2.0

//go:build browser

package web

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/evanw/esbuild/pkg/api"

	kit "github.com/asterfield-dev/kit/bundle"
)

// voiceModel is the voice the checks make: Gemini's, which needs a voice and
// takes a second one for a dialogue.
const voiceModel = "google/gemini-3.8-flash-tts"

// voiceResult is a voice framy made, as GET /api/jobs gives it.
func voiceResult(id int) map[string]any {
	return map[string]any{"id": id, "content_type": "audio/wav", "bytes": 8044, "seconds": 2, "url": "/test/voice.wav",
		"download": "/test/voice.wav?download=1"}
}

// withVoices turns two of the done runs (58 and 57) into voices.
func (f *fakeLibrary) withVoices() *fakeLibrary {
	for _, id := range []int64{58, 57} {
		_, j := f.find(id)
		j["kind"], j["offer"], j["model"] = "speech", "gemini:gemini-3.8-flash-tts", voiceModel
		j["settings"] = map[string]any{"voice": "Kore"}
		j["prompt"] = fmt.Sprintf("Hello from framy, run %d.", id)
		j["results"] = []any{voiceResult(1000 + int(id))}
	}
	return f
}

// silence is half a second of a WAV file: something a browser can read the
// length of, with no sound to play.
func silence() []byte {
	const rate, n = 8000, 4000
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+2*n))
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, binary.LittleEndian, []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(2 * rate), uint16(2), uint16(16)})
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(2*n))
	b.Write(make([]byte, 2*n))
	return b.Bytes()
}

// voiceSite is the signed-in person of fakeLibrary with two voices among the
// runs, the samples of the first three voices of every model, and Gemini's
// voice as the one the composer opens on.
func voiceSite(t *testing.T) (*fakeLibrary, *httptest.Server) {
	t.Helper()
	f := newFakeLibrary().withVoices()
	return f, voiceSiteOf(t, f, func(cat map[string]any) {
		cat["recommend"].(map[string]any)["speech"] = []any{voiceModel}
	})
}

// voiceSiteOf is voiceSite for the person f, with the catalog edit makes.
func voiceSiteOf(t *testing.T, f *fakeLibrary, edit func(cat map[string]any)) *httptest.Server {
	t.Helper()
	return fakeSiteWith(t, func(srv *Server) {
		f.mount(srv)
		srv.HandleFunc("GET /api/voice-samples", func(w http.ResponseWriter, r *http.Request) {
			model := r.URL.Query().Get("model")
			var out []map[string]any
			for _, v := range []string{"Zephyr", "Puck", "Charon"} {
				out = append(out, map[string]any{"voice": v, "content_type": "audio/wav", "size_bytes": 8044, "origin": "maker",
					"url": "/test/voice.wav?sample=" + v})
			}
			writeTestJSON(w, http.StatusOK, map[string]any{"model": model, "samples": out})
		})
		wav := silence()
		srv.HandleFunc("GET /test/voice.wav", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(wav)
		})
	}, edit)
}

// quietPlay stands in for the sound card: play() and pause() say what they
// did, as a browser does, with nothing to hear and no gesture asked for.
const quietPlay = `
(() => {
  const P = HTMLMediaElement.prototype;
  Object.defineProperty(P, "paused", { configurable: true, get() { return !this.__on; } });
  P.play = function () { if (!this.__on) { this.__on = true; this.dispatchEvent(new Event("play")); } return Promise.resolve(); };
  P.pause = function () { if (this.__on) { this.__on = false; this.dispatchEvent(new Event("pause")); } };
})();
`

// voiceHelpers open the composer's voices and its sheet of voices.
const voiceHelpers = libHelpers + `
const phone = () => !!document.querySelector("#tchip") && getComputedStyle(document.querySelector("#tchip")).display !== "none" && !!document.querySelector("#tchip").getClientRects().length;
// On a phone the kind is the system's list (#kindsel), on a desktop the buttons.
const toVoice = async () => {
  const sel = document.querySelector("#kindsel"), k = document.querySelector("#kind > button[data-v=speech]");
  if (vis(document.querySelector("#kindpick"))) { sel.value = "speech"; sel.dispatchEvent(new Event("change", { bubbles: true })); }
  else if (k && vis(k)) k.click();
  else return false;
  await wait();
  return document.querySelector("#kind > button[data-v=speech]")?.getAttribute("aria-checked") === "true";
};
const voiceField = async () => {
  if (phone() && !document.querySelector("#tune:not([hidden]) .vfield")) { document.querySelector("#tchip").click(); await wait(); }
  return document.querySelector("#how .vfield");
};
const type = async (v) => { const p = document.querySelector("#prompt"); p.value = v; p.dispatchEvent(new Event("input", { bubbles: true })); await wait(); };
const wide = () => document.documentElement.scrollWidth <= innerWidth + 1;
`

// TestBrowserVoice walks a voice through the site at a phone's width and a
// desktop's: the kind, the count of the text against the model's limit, the
// voice the model needs, its sheet with the samples, one playing at a time,
// the price of the text, Create, and the voice in the library and the
// viewer, with its player, its text and the download.
func TestBrowserVoice(t *testing.T) {
	functional(t)
	for _, tc := range []struct {
		name  string
		w, h  int64
		phone bool
	}{{"phone", 390, 844, true}, {"desktop", 1440, 900, false}} {
		t.Run(tc.name, func(t *testing.T) {
			f, ts := voiceSite(t)
			ctx := browserInit(t, ts.URL, tc.w, tc.h, tc.phone, quietPlay)
			got := js[map[string]any](t, ctx, voiceHelpers+`
	const out = {};
	out.pick = vis(document.querySelector("#kindpick")) === (innerWidth < 960);
	out.kind = await toVoice();
	out.pickIcon = !vis(document.querySelector("#kindpick")) || !!document.querySelector("#kindic .ic.speech, #kindic svg.speech");
	out.model = document.querySelector("#how .mhead, #dtools .chipbtn")?.textContent || "";
	out.files = !!document.querySelector("#files") && vis(document.querySelector("#files"));
	out.count = document.querySelector("#pcount")?.textContent || "";
	out.placeholder = document.querySelector("#prompt").placeholder;
	await type("x".repeat(10001));
	out.long = [document.querySelector("#go").disabled, document.querySelector("#go").textContent, document.querySelector("#pcount")?.className || ""];
	await type("Hello there, this is framy.");
	out.short = [document.querySelector("#go").disabled, document.querySelector("#pcount")?.textContent || ""];
	const field = await voiceField();
	out.field = !!field;
	if (!field) return out;
	field.querySelector(".vchoose").click();
	await wait();
	const sheet = document.querySelector("#voices");
	out.sheet = !sheet.hidden;
	out.rows = sheet.querySelectorAll(".vrow").length;
	const plays = [...sheet.querySelectorAll(".vrow .vplay")];
	out.samples = plays.length;
	if (plays.length >= 2) {
	  plays[0].click(); await wait();
	  const on = () => plays.map((b) => b.classList.contains("on"));
	  const one = on();
	  plays[1].click(); await wait();
	  const two = on();
	  plays[1].click(); await wait();
	  const none = on();
	  out.playing = [one.slice(0, 2), two.slice(0, 2), none.slice(0, 2)];
	}
	out.sheetWide = wide();
	const kore = [...sheet.querySelectorAll(".vrow .vpick")].find((b) => b.textContent.includes("Kore"));
	kore.click();
	await wait();
	out.kept = [!sheet.hidden, sheet.querySelectorAll(".vrow.on").length, kore.getAttribute("aria-checked"), sheet.querySelector("#vdock .vn")?.textContent].join();
	sheet.querySelector("#vdock .vgo").click();
	await wait();
	out.closed = sheet.hidden;
	out.chosen = (await voiceField())?.querySelector(".vn")?.textContent || "";
	out.second = !!document.querySelector("#how .vfield + .vfield, #how [data-k] .vfield ~ .vfield") || document.querySelectorAll("#how .vfield").length;
	if (phone()) { document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); await wait(); }
	out.price = document.querySelector("#bar")?.textContent || "";
	out.ready = !document.querySelector("#go").disabled;
	document.querySelector("#go").click();
	await wait();
	out.stage = !!document.querySelector("#stage .vplayer");
	out.stageWide = wide();
	document.querySelector("#top .tab[data-v=library]").click();
	await settled();
	document.querySelector("#library [data-seg=lib] [data-v=speech]").click();
	await wait();
	await settled();
	out.covers = tiles().map((e) => !!e.querySelector(".cover.voice"));
	out.libWide = wide();
	tiles()[0].click();
	await wait();
	const v = document.querySelector("#viewer");
	out.viewer = !!v && !v.hidden;
	out.player = !!v?.querySelector(".vplayer audio[src]");
	out.text = v?.textContent.includes("Hello") || false;
	out.download = !!v?.querySelector("a[href*='voice.wav?download']");
	out.time = await until(() => v?.querySelector(".vplayer .ptime")?.textContent.includes("/") && v.querySelector(".vplayer .ptime").textContent, 4000) || "";
	v?.querySelector(".vplayer .pp")?.click();
	await wait();
	out.on = !!v?.querySelector(".vplayer.on");
	out.viewerWide = wide();
	return out;`)
			for k, want := range map[string]any{"pick": true, "pickIcon": true, "kind": true, "files": false, "field": true, "sheet": true, "closed": true, "ready": true,
				"stage": true, "viewer": true, "player": true, "text": true, "download": true, "on": true,
				"sheetWide": true, "stageWide": true, "libWide": true, "viewerWide": true} {
				if got[k] != want {
					t.Errorf("%s is %v, want %v (all: %v)", k, got[k], want, got)
				}
			}
			if c, _ := got["count"].(string); !strings.Contains(c, "10,000") && !strings.Contains(c, "10000") {
				t.Errorf("the count does not show the limit: %q", c)
			}
			if l, _ := got["long"].([]any); len(l) != 3 || l[0] != true || !strings.Contains(fmt.Sprint(l[1]), "Text too long") || !strings.Contains(fmt.Sprint(l[2]), "over") {
				t.Errorf("a text over the limit: %v", got["long"])
			}
			if s, _ := got["short"].([]any); len(s) != 2 || s[0] != false {
				t.Errorf("a short text: %v", got["short"])
			}
			if got["samples"] != float64(3) || fmt.Sprint(got["playing"]) != "[[true false] [false true] [false false]]" {
				t.Errorf("the samples: %v, playing %v", got["samples"], got["playing"])
			}
			if got["kept"] != "true,1,true,Kore" {
				t.Errorf("a voice pressed is marked and the sheet stays: %v", got["kept"])
			}
			if got["chosen"] != "Kore" {
				t.Errorf("the voice chosen reads %q", got["chosen"])
			}
			if c, _ := got["covers"].([]any); len(c) < 2 || c[0] != true || c[1] != true {
				t.Errorf("the voices in the library: %v", got["covers"])
			}
			if tm, _ := got["time"].(string); !strings.Contains(tm, "/") {
				t.Errorf("the player knows no length: %q", tm)
			}
			_, created, _ := f.state()
			if len(created) != 1 {
				t.Fatalf("created %d runs: %v", len(created), created)
			}
			c := created[0]
			set, _ := c["settings"].(map[string]any)
			if !strings.HasSuffix(fmt.Sprint(c["offer"]), "gemini-3.8-flash-tts") || set["voice"] != "Kore" || c["prompt"] != "Hello there, this is framy." || c["pay"] == "free" {
				t.Errorf("the run sent: %v", c)
			}
			if _, ok := set["second_voice"]; ok {
				t.Errorf("a second voice no one chose was sent: %v", set)
			}
			noErrors(t, ctx)
		})
	}
}

// TestBrowserVoiceReducedMotion walks the voices with "reduce motion" asked:
// the kind, the sheet of voices, a sample, the library's voices and the
// viewer's player playing. Nothing may move on the way.
func TestBrowserVoiceReducedMotion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		w, h  int64
		phone bool
	}{{"phone", 390, 844, true}, {"desktop", 1440, 900, false}} {
		t.Run(tc.name, func(t *testing.T) {
			_, ts := voiceSite(t)
			ctx := browserInit(t, ts.URL, tc.w, tc.h, tc.phone, quietPlay)
			err := chromedp.Do(ctx, chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
				if _, err := cdp.Call(ctx, tg, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{{Name: "prefers-reduced-motion", Value: "reduce"}}}); err != nil {
					return err
				}
				_, err := cdp.Call(ctx, tg, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: moves})
				return err
			}), chromedp.Reload())
			if err != nil {
				t.Fatal(err)
			}
			ready(t, ctx)
			got := js[map[string]any](t, ctx, voiceHelpers+`
	const seen = {};
	const step = async (name, fn) => {
	  const n = __moves.length;
	  try { await fn(); } catch (e) { seen[name] = ["failed: " + e.message]; }
	  await wait();
	  if (__moves.length > n) seen[name] = [...new Set(__moves.slice(n))];
	};
	const esc = () => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
	await wait();
	await step("voice", toVoice);
	await step("text", () => type("Hello there."));
	await step("settings", voiceField);
	await step("voices", () => document.querySelector("#how .vfield .vchoose").click());
	await step("sample", () => document.querySelector("#voices .vrow .vplay").click());
	await step("sample stopped", () => document.querySelector("#voices .vrow .vplay.on").click());
	await step("voices closed", esc);
	if (phone()) await step("settings closed", esc);
	await step("library", () => document.querySelector("#top .tab[data-v=library]").click());
	await settled();
	await step("library voices", () => document.querySelector("#library [data-seg=lib] [data-v=speech]").click());
	await settled();
	await step("viewer", () => tiles()[0].click());
	await step("play", () => document.querySelector("#viewer .vplayer .pp").click());
	await step("pause", () => document.querySelector("#viewer .vplayer .pp").click());
	await step("viewer closed", esc);
	return { reduced: matchMedia("(prefers-reduced-motion: reduce)").matches, seen };`)
			if got["reduced"] != true {
				t.Fatalf("the walk did not go as planned: %v", got)
			}
			if seen, _ := got["seen"].(map[string]any); len(seen) > 0 {
				t.Errorf("moves with less motion asked: %v", seen)
			}
			noErrors(t, ctx)
		})
	}
}

// TestBrowserVoiceSmooth walks the voices as TestBrowserSmooth walks the
// composer, on the same slowed CPU: the kind, the settings on a phone, the
// sheet of voices with its 30 rows and their samples, the library's voices
// and the viewer's player. The walk runs twice, each time on the page loaded
// afresh, so a first, cold opening counts; each step counts its better run.
func TestBrowserVoiceSmooth(t *testing.T) {
	for _, tc := range []struct {
		name  string
		w, h  int64
		phone bool
	}{{"phone", 390, 844, true}, {"desktop", 1440, 900, false}} {
		t.Run(tc.name, func(t *testing.T) {
			_, ts := voiceSite(t)
			ctx := browserInit(t, ts.URL, tc.w, tc.h, tc.phone, quietPlay)
			scale := slowCPU(t, ctx)
			var runs []map[string]float64
			for n := range 2 {
				if n > 0 {
					if _, err := chromedp.Run(ctx, chromedp.Reload()); err != nil {
						t.Fatal(err)
					}
					ready(t, ctx)
				}
				js[any](t, ctx, pageHelpers+`await wait(); return 1;`)
				before := pace(t, ctx)
				run := js[map[string]float64](t, ctx, voiceHelpers+`
	let marks = [];
	const step = async (name, fn) => {
	  marks.push([name, performance.now()]);
	  await new Promise((r) => setTimeout(r));
	  fn();
	  await wait();
	};
	const esc = () => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
	window.__long = [];
	await step("voice", () => toVoice());
	if (phone()) await step("settings", () => document.querySelector("#tchip").click());
	await step("voices", () => document.querySelector("#how .vfield .vchoose").click());
	await step("sample", () => document.querySelector("#voices .vrow .vplay").click());
	await step("search", () => { const q = document.querySelector("#vsearch"); q.value = "ch"; q.dispatchEvent(new Event("input", { bubbles: true })); });
	await step("voice marked", () => document.querySelector("#voices .vrow .vpick").click());
	await step("voice chosen", () => document.querySelector("#vdock .vgo").click());
	if (phone()) await step("settings closed", esc);
	await step("image", () => { const sel = document.querySelector("#kindsel"); if (vis(document.querySelector("#kindpick"))) { sel.value = "image"; sel.dispatchEvent(new Event("change", { bubbles: true })); } else document.querySelector("#kind > button[data-v=image]").click(); });
	await step("library", () => document.querySelector("#top .tab[data-v=library]").click());
	await step("library voices", () => document.querySelector("#library [data-seg=lib] [data-v=speech]").click());
	await step("viewer", () => tiles()[0].click());
	await step("play", () => document.querySelector("#viewer .vplayer .pp").click());
	await step("viewer closed", esc);
	await step("create", () => document.querySelector("#top .tab[data-v=create]").click());
	marks.push(["end", performance.now()]);
	const run = {};
	for (const [name] of marks.slice(0, -1)) run[name] = 0;
	for (const [at, ms] of window.__long) {
	  const m = marks.filter((x) => x[1] <= at).pop();
	  if (m && m[0] !== "end") run[m[0]] = Math.max(run[m[0]], ms);
	}
	return run;`)
				runs = append(runs, paced(run, before, pace(t, ctx)))
			}
			if slow := js[float64](t, ctx, cpuWork); slow*scale < 2*cpuRef {
				t.Fatalf("the page loaded again is not slowed: %.1f ms", slow)
			}
			worst := map[string]float64{}
			for name, ms := range runs[0] {
				best := ms
				if v, ok := runs[1][name]; ok {
					best = min(best, v)
				}
				if best > 0 {
					worst[name] = best
				}
			}
			for name, ms := range worst {
				if ms > 50 {
					t.Errorf("%s held the main thread %.0f ms on the laptop's slow CPU (all: %v, each run: %v)", name, ms, worst, runs)
				}
			}
			t.Logf("long tasks, laptop ms: %v (each run: %v)", worst, runs)
			noErrors(t, ctx)
		})
	}
}

// moduleBundle builds a module of the app that needs no more of the page than
// its texts, without the makers' logos, for a test of its functions alone.
func moduleBundle(t *testing.T, contents string) string {
	t.Helper()
	res := api.Build(api.BuildOptions{
		Stdin: &api.StdinOptions{
			Contents:   contents,
			ResolveDir: "app/src",
			Loader:     api.LoaderJS,
		},
		Bundle: true,
		Format: api.FormatIIFE,
		Plugins: []api.Plugin{kit.Plugin(), {Name: "assets", Setup: func(b api.PluginBuild) {
			b.OnResolve(api.OnResolveOptions{Filter: `^assets:logos$`}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
				return api.OnResolveResult{Path: a.Path, Namespace: "assets"}, nil
			})
			b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "assets"}, func(api.OnLoadArgs) (api.OnLoadResult, error) {
				s := "export default {};"
				return api.OnLoadResult{Contents: &s, Loader: api.LoaderJS}, nil
			})
		}}},
	})
	if len(res.Errors) > 0 {
		t.Fatalf("bundling a module: %v", res.Errors[0].Text)
	}
	return string(res.OutputFiles[0].Contents)
}

// TestBrowserVoiceNamesAndLanguages holds the names and languages the site
// reads from a voice's id: a Qwen-Audio voice of one language says it at the
// end of its id, a region after it where there is one, and a version ends
// the name of the others.
func TestBrowserVoiceNamesAndLanguages(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	ctx := browser(t, ts.URL, 1440, 900, false)
	js[bool](t, ctx, moduleBundle(t, `import * as C from "./catalog.js"; window.__catalog = C;`)+"; return true;")
	got := js[[][]string](t, ctx, `const C = window.__catalog;
	const model = (id, langs) => ({ id, traits: { speaking: { languages: langs, language_from: "voice" } } });
	const flash = model("qwen/qwen-audio-3.1-tts-flash", ["en", "zh", "ru", "uk", "be", "es", "pt"]);
	const plus = model("qwen/qwen-audio-3.1-tts-plus", ["en", "zh"]);
	const kokoro = model("hexgrad/kokoro-82m", ["en", "ja"]);
	const aura = model("deepgram/aura-2", ["en", "ja"]);
	const voxtral = model("mistralai/voxtral-mini-tts-3-0", ["en", "fr"]);
	const mai = model("microsoft/mai-voice-2.1", ["de", "en"]);
	const old = model("qwen/qwen-audio-3.0-tts-flash", ["en", "zh"]);
	const seed = model("bytedance-seed/seed-tts-3-0", ["en", "zh"]);
	return [
	  [flash, "qwen-audio-3.1-tts-flash-veter_ru"], [flash, "qwen-audio-3.1-tts-flash-zoria_uk"], [flash, "qwen-audio-3.1-tts-flash-zorka_be"],
	  [flash, "qwen-audio-3.1-tts-flash-brisa_es_mx"], [flash, "qwen-audio-3.1-tts-flash-aurora_pt_br"], [flash, "qwen-audio-3.1-tts-flash-or_he"],
	  [flash, "qwen-audio-3.1-tts-flash-solglimt_nn"], [flash, "qwen-audio-3.1-tts-flash-hiraya_tl"],
	  [flash, "Emily_v3.1"], [flash, "longanhuan_v3.1"], [plus, "longanlingxin_v3.1"], [old, "longanhuan_v3.6"], [old, "loongjohn"],
	  [mai, "de-DE-Klaus:MAI-Voice-2.1"], [aura, "aura-2-thalia-en"], [aura, "aura-2-ama-ja"], [kokoro, "jf_alpha"], [kokoro, "af_heart"],
	  [voxtral, "fr_marie_neutral"], [voxtral, "voice_589"], [seed, "zh_male_jingqiangkanye_moon_bigtts"],
	  [model("assemblyai/assemblyai-tts-1-1", ["en"]), "aai-oriol"],
	].map(([m, id]) => [id, C.voiceName(m, id), C.voiceLang(m, id)]);`)
	want := [][]string{
		{"qwen-audio-3.1-tts-flash-veter_ru", "Veter", "ru"},
		{"qwen-audio-3.1-tts-flash-zoria_uk", "Zoria", "uk"},
		{"qwen-audio-3.1-tts-flash-zorka_be", "Zorka", "be"},
		{"qwen-audio-3.1-tts-flash-brisa_es_mx", "Brisa", "es"},
		{"qwen-audio-3.1-tts-flash-aurora_pt_br", "Aurora", "pt"},
		{"qwen-audio-3.1-tts-flash-or_he", "Or", "he"},
		{"qwen-audio-3.1-tts-flash-solglimt_nn", "Solglimt", "nb"},
		{"qwen-audio-3.1-tts-flash-hiraya_tl", "Hiraya", "fil"},
		{"Emily_v3.1", "Emily", ""},
		{"longanhuan_v3.1", "Longanhuan", ""},
		{"longanlingxin_v3.1", "Longanlingxin", ""},
		{"longanhuan_v3.6", "Longanhuan", ""},
		{"loongjohn", "Loongjohn", ""},
		{"de-DE-Klaus:MAI-Voice-2.1", "Klaus", "de"},
		{"aura-2-thalia-en", "Thalia", "en"},
		{"aura-2-ama-ja", "Ama", "ja"},
		{"jf_alpha", "Alpha", "ja"},
		{"af_heart", "Heart", "en"},
		{"fr_marie_neutral", "Fr Marie Neutral", "fr"},
		{"voice_589", "voice_589", ""},
		{"zh_male_jingqiangkanye_moon_bigtts", "Jingqiangkanye", "zh"},
		{"aai-oriol", "Oriol", ""},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		for i := range want {
			if i >= len(got) || fmt.Sprint(got[i]) != fmt.Sprint(want[i]) {
				var g []string
				if i < len(got) && len(got[i]) == 3 {
					g = got[i][1:]
				}
				t.Errorf("%s: name and language %q, want %q", want[i][0], g, want[i][1:])
			}
		}
	}
}

// TestBrowserVoiceDefaults opens the voices on the catalog's suggestions:
// S3 Pro first, and Gemini 3.8 Flash TTS for a person writing Belarusian,
// which S3 Pro does not speak. A run of S3 Pro over the day's free limit
// names its paid twin, and the button switches the composer to it with the
// same text, sending nothing.
func TestBrowserVoiceDefaults(t *testing.T) {
	functional(t)
	const head = `(document.querySelector("#how .mhead, #dtools .chipbtn")?.textContent || "")`
	t.Run("belarusian", func(t *testing.T) {
		f := newFakeLibrary().withVoices()
		f.lang = "be"
		ctx := browserInit(t, voiceSiteOf(t, f, nil).URL, 1440, 900, false, quietPlay)
		got := js[string](t, ctx, voiceHelpers+`await toVoice(); return `+head+`;`)
		if !strings.Contains(got, "Gemini") || strings.Contains(got, "S3") {
			t.Errorf("a Belarusian voice opens on %q, want Gemini 3.8 Flash TTS", got)
		}
		noErrors(t, ctx)
	})
	t.Run("free day", func(t *testing.T) {
		f := newFakeLibrary().withVoices()
		ctx := browserInit(t, voiceSiteOf(t, f, nil).URL, 1440, 900, false, quietPlay)
		got := js[map[string]any](t, ctx, voiceHelpers+runHelpers+`
	const out = {};
	await toVoice();
	out.model = `+head+`;
	await type("fail:free_daily");
	if (document.querySelector("#go").disabled) {
	  (await voiceField())?.querySelector(".vchoose")?.click();
	  await wait();
	  document.querySelector("#voices .vrow .vpick")?.click();
	  document.querySelector("#vdock .vgo")?.click();
	  await wait();
	}
	const s = await press("fail:free_daily", (s) => s.failed);
	out.label = s.label; out.why = s.why; out.acts = s.acts; out.timeout = !!s.timeout;
	[...document.querySelectorAll("#stage .jacts button")].find((b) => b.textContent.trim().startsWith("Switch to"))?.click();
	await wait();
	out.after = `+head+`;
	out.prompt = document.querySelector("#prompt").value;
	return out;`)
		if m, _ := got["model"].(string); !strings.Contains(m, "S3 Pro") {
			t.Errorf("an English voice opens on %q, want S3 Pro", m)
		}
		if got["timeout"] == true || got["label"] != "Free requests spent" ||
			!strings.Contains(fmt.Sprint(got["why"]), "free requests on your OpenRouter key are spent for today") ||
			!strings.Contains(fmt.Sprint(got["why"]), "S2.1 Pro has the same voices and settings for $0.010") ||
			!strings.HasPrefix(fmt.Sprint(got["acts"]), "[Switch to S2.1 Pro") {
			t.Errorf("the free day: %v", got)
		}
		if a, _ := got["after"].(string); !strings.Contains(a, "S2.1 Pro") || got["prompt"] != "fail:free_daily" {
			t.Errorf("after the switch the composer is on %q with %q", a, got["prompt"])
		}
		if _, created, _ := f.state(); len(created) != 1 {
			t.Errorf("the switch sent a run: %d created", len(created))
		}
		noErrors(t, ctx)
	})
}

// TestBrowserVoiceWords: text normalization is a button at the foot of the
// text. Pressed, its choices roll out; one pressed is kept and the button comes
// back with it, Escape closes them with nothing changed, and a price is asked
// with what was chosen. The file's format is a list by who is paid on a wide
// screen, and among the settings on a phone.
func TestBrowserVoiceWords(t *testing.T) {
	functional(t)
	for _, tc := range []struct {
		name  string
		w, h  int64
		phone bool
	}{{"phone", 390, 844, true}, {"small phone", 320, 568, true}, {"desktop", 1440, 900, false}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeLibrary()
			ts := fakeSiteWith(t, func(srv *Server) { f.mount(srv) }, func(cat map[string]any) {
				cat["recommend"].(map[string]any)["speech"] = []any{"elevenlabs/eleven-v4"}
			})
			ctx := browserInit(t, ts.URL, tc.w, tc.h, tc.phone, quietPlay+`
	window.__norm = [];
	const fetch1 = window.fetch;
	window.fetch = (u, o) => { if (String(u).endsWith("/api/quote")) for (const it of JSON.parse(o.body).items) __norm.push(it.settings?.apply_text_normalization); return fetch1(u, o); };`)
			got := js[map[string]any](t, ctx, voiceHelpers+`
	const out = {}, $q = (s) => document.querySelector(s);
	await toVoice();
	[...document.querySelectorAll("#pay [role=radio]")].find((b) => b.dataset.v === "fal").click();
	await wait();
	const chip = () => $q("#pbits .pnb")?.textContent, inside = () => { const a = $q("#pbits > *").getBoundingClientRect(), b = $q("#pwrap").getBoundingClientRect(); return a.left >= b.left && a.right <= b.right && wide(); };
	out.first = [chip(), inside()].join();
	$q("#pbits .pnb").click(); await wait();
	out.open = [[...document.querySelectorAll("#pbits .pnc > .seg > button")].map((b) => b.textContent).join("/"), $q("#pbits .pnorm [aria-checked=true]").textContent, inside()].join();
	$q("#pbits .pnorm [data-v=off]").click(); await wait();
	out.off = [chip(), $q("#pbits .pnb").classList.contains("set"), !!$q("#pbits .pnorm"), inside()].join();
	out.asked = __norm.at(-1);
	$q("#pbits .pnb").click(); await wait();
	$q("#pbits .pnorm [aria-checked=true]").dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); await wait();
	out.escape = [chip(), document.activeElement === $q("#pbits .pnb")].join();
	const list = $q("#pay .pfmt select");
	out.list = list ? [...list.options].map((x) => x.textContent).join() : "";
	if (list) { list.value = "opus"; list.dispatchEvent(new Event("change", { bubbles: true })); await wait(); out.format = $q("#pay .pfmt select").value; }
	out.row = !!$q("#how [data-seg=set-response_format]");
	return out;`)
			want := map[string]any{
				"first": "Text normalizationAuto,true", "open": "Auto/On/Off,Auto,true", "off": "Text normalizationOff,true,false,true", "asked": "off",
				"escape": "Text normalizationOff,true", "list": "MP3,OPUS", "format": "opus", "row": false,
			}
			if tc.phone {
				want["list"] = ""
				delete(want, "format")
			}
			for k, w := range want {
				if !reflect.DeepEqual(got[k], w) {
					t.Errorf("%s is %v, want %v", k, got[k], w)
				}
			}
			noErrors(t, ctx)
		})
	}
}

// TestBrowserVoicePicker sifts a library as Fish's by what its voices are
// like: the list opens in the page's language, the language, the gender and
// the use narrow it, a word of a tone finds its voices, the most used come
// first, and a voice marked is kept however the sheet is closed.
func TestBrowserVoicePicker(t *testing.T) {
	functional(t)
	type fact = map[string]any
	var smps, voices []fact
	add := func(id, name, lang, gender string, pop int, tones, uses []string) {
		smps = append(smps, fact{"voice": id, "content_type": "audio/wav", "size_bytes": 8044, "origin": "synced", "group": "community", "name": name + " - a title", "url": "/test/voice.wav?sample=" + id})
		voices = append(voices, fact{"voice": id, "name": name, "language": lang, "gender": gender, "tones": tones, "uses": uses, "popularity": pop})
	}
	for i := range 20 {
		g, tone, use := "female", "warm", "narration"
		if i%2 == 1 {
			g, tone, use = "male", "deep", "ads"
		}
		add(fmt.Sprintf("%032x", i), fmt.Sprintf("Voice %d", i), "en-US", g, i, []string{tone, "calm"}, []string{use, "conversation"})
	}
	add("ru1", "Жанна", "ru", "female", 900, []string{"warm"}, []string{"narration"})
	add("gb1", "Nigel", "en-GB", "male", 500, []string{"raspy"}, []string{"narration", "conversation"})
	for _, tc := range []struct {
		name  string
		w, h  int64
		phone bool
	}{{"phone", 390, 844, true}, {"small phone", 320, 568, true}, {"desktop", 1440, 900, false}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeLibrary()
			ts := fakeSiteWith(t, func(srv *Server) {
				f.mount(srv)
				srv.HandleFunc("GET /api/voice-samples", func(w http.ResponseWriter, r *http.Request) {
					writeTestJSON(w, http.StatusOK, map[string]any{"model": r.URL.Query().Get("model"), "samples": smps, "voices": voices})
				})
				wav := silence()
				srv.HandleFunc("GET /test/voice.wav", func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "audio/wav")
					_, _ = w.Write(wav)
				})
			}, func(cat map[string]any) {
				cat["recommend"].(map[string]any)["speech"] = []any{"fish-audio/s2.1-pro"}
			})
			ctx := browserInit(t, ts.URL, tc.w, tc.h, tc.phone, quietPlay+`
	window.__voices = [];
	const fetch1 = window.fetch;
	window.fetch = (u, o) => { if (String(u).endsWith("/api/quote")) for (const it of JSON.parse(o.body).items) __voices.push([it.settings?.voice, it.settings?.second_voice].join()); return fetch1(u, o); };`)
			got := js[map[string]any](t, ctx, voiceHelpers+touchHelpers+`
	const out = {}, $q = (s) => document.querySelector(s);
	const names = () => [...document.querySelectorAll("#vrows .vrow:not([data-k=v-none]) .vn")].map((e) => e.textContent);
	const line = (n) => [...document.querySelectorAll("#vrows .vrow")].find((r) => r.querySelector(".vn").textContent === n)?.querySelector("small")?.textContent;
	const find = async (v) => { const i = $q("#vsearch"); i.value = v; i.dispatchEvent(new Event("input", { bubbles: true })); await wait(150); return names(); };
	await toVoice();
	(await voiceField()).querySelector(".vchoose").click();
	await wait();
	out.lang = $q("#vlang").value; out.langs = [...$q("#vlang").options].map((o) => o.textContent);
	out.first = names().slice(0, 2); out.n = names().length;
	out.lines = [line("Nigel"), line("Voice 19")];
	out.uses = [...document.querySelectorAll("#vuses button")].map((b) => b.textContent);
	out.wide = wide();
	if (phone()) out.touch = touch();
	$q("#vgen [data-v=male]").click(); await wait();
	out.men = names().length;
	$q("#vuses [data-k=vu-ads]").click(); await wait();
	out.ads = names().length;
	$q("#vuses [data-k=vu-ads]").click(); $q("#vgen > [data-v='']").click(); await wait();
	out.raspy = await find("RÁSPY");
	out.male = (await find("male deep")).length;
	out.none = [(await find("angry")).length, $q("#vrows .vnote")?.textContent];
	out.code = await find("00000003");
	await find("");
	const sel = $q("#vlang"); sel.value = ""; sel.dispatchEvent(new Event("change", { bubbles: true })); await wait();
	out.all = names().slice(0, 2);
	out.ru = line("Жанна");
	[...document.querySelectorAll("#vrows .vpick")].find((b) => b.textContent.includes("Жанна")).click();
	await wait();
	out.dock = [$q("#vdock .vn").textContent, $q("#vdock .vplay").getAttribute("aria-pressed"), $q("#vrows .vrow.on .vplay").classList.contains("on")].join();
	const body = $q("#voices .body").getBoundingClientRect(), dock = $q("#vdock").getBoundingClientRect();
	out.room = body.height >= 120 && dock.bottom <= innerHeight + 1 && dock.top >= body.bottom - 1;
	document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
	await wait();
	out.chosen = (await voiceField()).querySelector(".vn").textContent;
	out.like = (await voiceField()).querySelector("small")?.textContent;
	// A second voice is added from the plus of the first, goes with the run and is taken away again.
	$q("#v2add").click(); await wait();
	$q("#vlang").value = ""; $q("#vlang").dispatchEvent(new Event("change", { bubbles: true })); await wait();
	[...document.querySelectorAll("#vrows .vpick")].find((b) => b.textContent.includes("Nigel")).click();
	await wait(); $q("#vdock .vgo").click(); await wait();
	await voiceField();
	const lines = () => [...document.querySelectorAll("#how .vfield")].map((b) => b.querySelector(".vn").textContent + " " + Math.round(b.getBoundingClientRect().height)).join();
	out.two = lines(); out.asked = __voices.at(-1);
	$q("#how .vfield.two .vbtn").click(); await wait();
	out.alone = lines(); out.focus = document.activeElement.id; out.script = !!$q("#how [data-k=h-script]");
	// A voice of one maker's library goes to no other maker's model, and is there again on the way back.
	const model = async (q) => {
	  if (phone()) { $q("#tune:not([hidden]) .x")?.click(); await wait(); }
	  (phone() ? $q("#mchip") : $q("#mhead")).click(); await wait();
	  const i = $q("#picker input[type=search]"); i.value = q; i.dispatchEvent(new Event("input", { bubbles: true })); await wait();
	  $q("#pkrows .frow .fhit").click(); await wait();
	  return (await voiceField()).querySelector(".vn").textContent;
	};
	out.eleven = await model("Multilingual v2"); out.fish = await model("S2.1 Pro");
	return out;`)
			want := map[string]any{
				"lang": "en", "langs": []any{"All languages · 22", "English · 21", "Russian · 1"},
				"first": []any{"Nigel", "Voice 19"}, "n": 21.0,
				"lines": []any{"male · raspy · United Kingdom", "male · low, calm · United States"},
				"uses":  []any{"Stories11", "Ads10"}, "wide": true,
				"men": 11.0, "ads": 10.0, "raspy": []any{"Nigel"}, "male": 10.0,
				"none": []any{0.0, "No voice is like that. Take a filter off."}, "code": []any{"Voice 3"},
				"all": []any{"Жанна", "Nigel"}, "ru": "female · warm · Russian",
				"two": "Жанна 46,Nigel 46", "asked": "ru1,gb1", "alone": "Жанна 46", "focus": "v2add", "script": false, "fish": "Жанна",
				"dock": "Жанна,true,true", "room": true, "chosen": "Жанна", "like": "female · warm",
			}
			for k, w := range want {
				if !reflect.DeepEqual(got[k], w) {
					t.Errorf("%s is %v, want %v", k, got[k], w)
				}
			}
			if got["eleven"] == "Жанна" || got["eleven"] == "ru1" || got["eleven"] == "" {
				t.Errorf("ElevenLabs reads with Fish's voice: %v", got["eleven"])
			}
			if tc.phone {
				touched := got["touch"].(map[string]any)
				if fmt.Sprint(touched["small"], touched["stolen"]) != "[] []" {
					t.Errorf("under a finger: %v", touched)
				}
			}
			noErrors(t, ctx)
		})
	}
}

// TestBrowserLibraryVoiceLines checks the voices of the library: lines a
// person plays where they stand, one at a time, and a press of several that
// is one line with its count. A sound is never asked for as a picture, in the
// list, in the viewer or under it, which once left broken tiles.
func TestBrowserLibraryVoiceLines(t *testing.T) {
	functional(t)
	for _, w := range []int64{1440, 390} {
		f, ts := voiceSite(t)
		// Runs 60 and 59 are one press: two voices in one job, one in the other.
		for i, id := range []int64{60, 59} {
			_, j := f.find(id)
			j["kind"], j["offer"], j["model"], j["status"] = "speech", "gemini:gemini-3.8-flash-tts", voiceModel, "done"
			j["prompt"], j["batch"] = "One text, three voices.", "v1"
			j["settings"], j["frames"], j["results"] = map[string]any{"voice": "Kore"}, []int{0, 2}, []any{voiceResult(1), voiceResult(2)}
			if i == 1 {
				j["settings"], j["frames"], j["results"] = map[string]any{"voice": "Puck"}, []int{1}, []any{voiceResult(3)}
			}
			delete(j, "error")
		}
		ctx := browserInit(t, ts.URL+"/library", w, 900, w < 960, quietPlay)
		got := js[map[string]any](t, ctx, voiceHelpers+`
	await settled();
	const lines = () => [...document.querySelectorAll("#library .li.line")], of = (text) => lines().find((e) => e.textContent.includes(text));
	const asked = () => performance.getEntriesByType("resource").filter((r) => r.name.includes("voice.wav") && r.initiatorType === "img").length + document.querySelectorAll("img[src*='voice.wav']").length;
	for (let i = 0; i < 20 && !of("One text"); i++) { document.querySelector("#library").lastElementChild.scrollIntoView(); scrollTo(0, 1e6); await wait(); }
	const press = of("One text"), one = of("run 58"), r = { tall: lines().map((e) => Math.round(e.getBoundingClientRect().height)).filter((x) => x > 62) };
	r.press = press.textContent; r.n = lines().filter((e) => e.textContent.includes("One text")).length;
	const play = (e) => e.querySelector(".cover button");
	play(one).click(); await wait();
	r.first = [play(one).getAttribute("aria-pressed"), play(press).getAttribute("aria-pressed")].join();
	play(press).click(); await wait();
	r.second = [play(one).getAttribute("aria-pressed"), play(press).getAttribute("aria-pressed")].join();
	r.stayed = location.pathname;
	press.querySelector("a").click(); await wait();
	const v = document.querySelector("#viewer");
	r.path = location.pathname; r.picks = [...v.querySelectorAll(".vpicks button")].map((b) => b.textContent.trim()).join();
	r.player = Math.round(v.querySelector(".vplayer").getBoundingClientRect().height); r.still = !document.querySelector("#library .cover button[aria-pressed=true]");
	r.asked = asked(); r.wide = wide();
	return r;`)
		if len(got["tall"].([]any)) > 0 || got["n"] != float64(1) || !strings.Contains(fmt.Sprint(got["press"]), "×3") || got["first"] != "true,false" || got["second"] != "false,true" ||
			got["stayed"] != "/library" || got["path"] != "/r/60" || got["picks"] != "Kore,Puck,Kore" || got["player"].(float64) > 90 || got["still"] != true || got["asked"] != float64(0) || got["wide"] != true {
			t.Errorf("at %d the voices of the library: %v", w, got)
		}
		noErrors(t, ctx)
	}
}
