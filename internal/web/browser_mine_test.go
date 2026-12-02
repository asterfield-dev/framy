// SPDX-License-Identifier: Apache-2.0

//go:build browser

package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// The wording a run with a voice of the person's is confirmed under, as GET
// /api/voices gives it (voices.ConsentVersion).
const testWordVersion = "voice-consent-2026-12-02"

// fakeMine is the person's kept voices: one made at AI Studio, which a run
// still waiting speaks with, so deleting it is refused at first.
type fakeMine struct {
	mu      sync.Mutex
	deletes int
}

func (m *fakeMine) mount(srv *Server) {
	srv.HandleFunc("GET /api/voices", func(w http.ResponseWriter, _ *http.Request) {
		writeTestJSON(w, http.StatusOK, map[string]any{
			"voices":          []any{map[string]any{"id": 7, "provider": "gemini", "provider_voice_id": "voice_abc", "name": "My voice", "created_at": "2026-12-01T10:00:00Z"}},
			"consent_version": testWordVersion, "consent_text": "I confirm that this voice is mine, or that I have the permission of the person whose voice it is.",
			"consent_phrases": []any{map[string]any{"locale": "en-US", "text": "I am the owner of this voice."}},
		})
	})
	srv.HandleFunc("DELETE /api/voices/{id}", func(w http.ResponseWriter, _ *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.deletes++
		writeTestJSON(w, http.StatusConflict, map[string]any{"error": "voice_in_use", "message": "a run still uses it"})
	})
}

// mineSite is voiceSite with a Gemini key and a voice kept at AI Studio.
func mineSite(t *testing.T) (*fakeLibrary, *fakeMine, *httptest.Server) {
	t.Helper()
	f := newFakeLibrary().withVoices()
	f.conns = []map[string]any{{"id": "c2", "provider": "gemini", "last4": "wxyz", "status": "ok"}}
	m := &fakeMine{}
	ts := fakeSiteWith(t, func(srv *Server) {
		f.mount(srv)
		m.mount(srv)
		srv.HandleFunc("GET /api/voice-samples", func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(w, http.StatusOK, map[string]any{"model": r.URL.Query().Get("model"), "samples": []any{}})
		})
		wav := silence()
		srv.HandleFunc("GET /test/voice.wav", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(wav)
		})
	}, func(cat map[string]any) {
		cat["recommend"].(map[string]any)["speech"] = []any{voiceModel}
	})
	return f, m, ts
}

// mineHelpers put the composer on Gemini's voice at AI Studio, on the
// person's key there.
const mineHelpers = voiceHelpers + `
const toGemini = async () => {
  if (!(await toVoice())) return false;
  if (phone()) { document.querySelector("#tchip").click(); await wait(700); }
  const b = document.querySelector("#how [data-seg=pay] [data-v=gemini]");
  if (b && b.getAttribute("aria-checked") !== "true") { b.click(); await wait(700); }
  return !!document.querySelector("#how .vfield");
};
const word = () => document.querySelector("#how .wordbox");
const closeTune = async () => { if (phone() && vis(document.querySelector("#tune"))) { document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); await wait(700); } };
`

// TestBrowserMine walks a voice of the person's at a phone's width and a
// desktop's: the kept voice in the sheet of voices, its deletion refused
// while a run uses it, the voice chosen, the word asked for and never
// checked for the person, Create held until it is checked, the run sent
// with custom_voice and voice_consent and no voice of the model's, the word
// asked again for the next run and for Again, and the sheet a voice is made
// in.
func TestBrowserMine(t *testing.T) {
	for _, tc := range []struct {
		name  string
		w, h  int64
		phone bool
	}{{"phone", 390, 844, true}, {"desktop", 1440, 900, false}} {
		t.Run(tc.name, func(t *testing.T) {
			f, m, ts := mineSite(t)
			ctx := browserInit(t, ts.URL, tc.w, tc.h, tc.phone, quietPlay)
			got := js[map[string]any](t, ctx, mineHelpers+`
	const out = {};
	out.gemini = await toGemini();
	await type("Hello from my own voice.");
	(await voiceField()).querySelector(".vchoose").click();
	await wait(900);
	const sheet = document.querySelector("#voices");
	out.group = !!sheet.querySelector("[data-k=vg-mine]");
	out.mine = [...sheet.querySelectorAll(".vrow.mine .vn")].map((e) => e.textContent);
	out.add = !!sheet.querySelector(".vadd");
	out.sheetWide = wide();
	sheet.querySelector(".vrow.mine .vdrop").click();
	await wait(500);
	out.asked = vis(document.querySelector("#ask"));
	document.querySelector("#ask .yes").click();
	await wait(900);
	out.toast = document.querySelector(".toast")?.textContent || "";
	out.kept = [...sheet.querySelectorAll(".vrow.mine .vn")].length;
	sheet.querySelector(".vrow.mine .vpick").click();
	await wait(900);
	out.closed = sheet.hidden;
	out.chosen = (await voiceField())?.querySelector(".vchoose")?.textContent || "";
	out.box = word()?.getAttribute("aria-checked") || "none";
	out.wording = document.querySelector("#how .wordt")?.textContent || "";
	await closeTune();
	out.held = [document.querySelector("#go").disabled, document.querySelector("#go").textContent];
	if (phone()) { document.querySelector("#tchip").click(); await wait(700); }
	word().click();
	await wait(500);
	out.checked = word().getAttribute("aria-checked");
	await closeTune();
	out.ready = !document.querySelector("#go").disabled;
	document.querySelector("#go").click();
	await wait(1500);
	out.stage = !!document.querySelector("#stage .vplayer");
	out.stageWide = wide();
	out.after = document.querySelector("#go").textContent;
	const again = [...document.querySelectorAll("#stage button")].find((b) => /again/i.test(b.textContent));
	out.again = !!again;
	again?.click();
	await wait(1200);
	out.againGo = document.querySelector("#go").textContent;
	(await voiceField())?.querySelector(".vchoose").click();
	await wait(900);
	document.querySelector("#voices .vadd").click();
	await wait(900);
	const mk = document.querySelector("#mine");
	out.make = !!mk && !mk.hidden;
	out.makeFields = [...mk.querySelectorAll(".mfield")].length;
	out.makeBox = mk.querySelector(".wordbox")?.getAttribute("aria-checked") || "none";
	out.makeGo = mk.querySelector(".mgo")?.disabled;
	out.phrase = mk.querySelector(".mphrase")?.textContent || "";
	out.makeWide = wide();
	document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
	await wait(900);
	out.makeClosed = mk.hidden;
	return out;`)
			for k, want := range map[string]any{"gemini": true, "group": true, "add": true, "asked": true, "kept": float64(1), "closed": true,
				"box": "false", "checked": "true", "ready": true, "stage": true, "again": true, "make": true, "makeBox": "false", "makeGo": true,
				"makeClosed": true, "sheetWide": true, "stageWide": true, "makeWide": true} {
				if got[k] != want {
					t.Errorf("%s is %v, want %v (all: %v)", k, got[k], want, got)
				}
			}
			if fmt.Sprint(got["mine"]) != "[My voice]" || got["chosen"] == nil || !contains(got["chosen"], "My voice") {
				t.Errorf("the kept voice: %v, chosen %v", got["mine"], got["chosen"])
			}
			if !contains(got["toast"], "still waiting or running") {
				t.Errorf("deleting a voice in use says %q", got["toast"])
			}
			if !contains(got["wording"], "I confirm that this voice is mine") {
				t.Errorf("the wording shown: %q", got["wording"])
			}
			if h, _ := got["held"].([]any); len(h) != 2 || h[0] != true || !contains(h[1], "Confirm the voice") {
				t.Errorf("Create before the word: %v", got["held"])
			}
			if !contains(got["after"], "Confirm the voice") || !contains(got["againGo"], "Confirm the voice") {
				t.Errorf("the word was not asked again: after the run %q, after Again %q", got["after"], got["againGo"])
			}
			if !contains(got["phrase"], "owner of this voice") {
				t.Errorf("Google's sentence: %q", got["phrase"])
			}
			_, created, _ := f.state()
			if len(created) != 1 {
				t.Fatalf("created %d runs, want 1 (Again asks for the word first): %v", len(created), created)
			}
			c := created[0]
			set, _ := c["settings"].(map[string]any)
			if c["offer"] != "gemini:gemini-3.8-flash-tts" || c["custom_voice"] != float64(7) || c["voice_consent"] != testWordVersion {
				t.Errorf("the run sent: %v", c)
			}
			if _, ok := set["voice"]; ok {
				t.Errorf("a voice of the model's went beside the person's: %v", set)
			}
			if m.deletes != 1 {
				t.Errorf("%d deletes", m.deletes)
			}
			noErrors(t, ctx)
		})
	}
}

func contains(v any, s string) bool { return strings.Contains(fmt.Sprint(v), s) }

// TestBrowserMineReducedMotion walks a voice of the person's with "reduce
// motion" asked: the sheet of voices with the kept ones, the voice chosen,
// the word checked, and the sheet a voice is made in. Nothing may move.
func TestBrowserMineReducedMotion(t *testing.T) {
	for _, tc := range []struct {
		name  string
		w, h  int64
		phone bool
	}{{"phone", 390, 844, true}, {"desktop", 1440, 900, false}} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, ts := mineSite(t)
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
			got := js[map[string]any](t, ctx, mineHelpers+`
	const seen = {};
	const step = async (name, fn, ms = 700) => {
	  const n = __moves.length;
	  try { await fn(); } catch (e) { seen[name] = ["failed: " + e.message]; }
	  await wait(ms);
	  if (__moves.length > n) seen[name] = [...new Set(__moves.slice(n))];
	};
	await wait(600);
	await step("voice", toGemini, 900);
	await step("voices", () => document.querySelector("#how .vfield .vchoose").click(), 900);
	await step("mine chosen", () => document.querySelector("#voices .vrow.mine .vpick").click(), 900);
	await step("word", () => word().click());
	await step("voices again", () => document.querySelector("#how .vfield .vchoose").click(), 900);
	await step("make", () => document.querySelector("#voices .vadd").click(), 900);
	await step("make word", () => document.querySelector("#mine .wordbox").click());
	await step("make closed", () => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })), 900);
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

// TestBrowserMineSmooth walks a voice of the person's on the slowed CPU of
// TestBrowserSmooth, twice, each time on the page loaded afresh: no step
// may hold the main thread over 50 ms.
func TestBrowserMineSmooth(t *testing.T) {
	for _, tc := range []struct {
		name  string
		w, h  int64
		phone bool
	}{{"phone", 390, 844, true}, {"desktop", 1440, 900, false}} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, ts := mineSite(t)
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
				js[any](t, ctx, pageHelpers+`await wait(2500); return 1;`)
				js[any](t, ctx, mineHelpers+`await toGemini(); await wait(600); return 1;`)
				before := pace(t, ctx)
				run := js[map[string]float64](t, ctx, mineHelpers+`
	let marks = [];
	const step = async (name, fn, ms = 900) => {
	  marks.push([name, performance.now()]);
	  await new Promise((r) => setTimeout(r));
	  fn();
	  await wait(ms);
	};
	window.__long = [];
	await step("voices", () => document.querySelector("#how .vfield .vchoose").click(), 1200);
	await step("mine chosen", () => document.querySelector("#voices .vrow.mine .vpick").click());
	await step("word", () => word().click());
	await step("voices again", () => document.querySelector("#how .vfield .vchoose").click(), 1200);
	await step("make", () => document.querySelector("#voices .vadd").click(), 1200);
	await step("make closed", () => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })), 1000);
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
			t.Logf("long tasks, laptop ms: %v", worst)
			noErrors(t, ctx)
		})
	}
}

// TestBrowserMineClone walks a clone on Fish S2.1 Pro at a phone's width and
// a desktop's: a sound put to a video does not go with a voice, a sound put
// to the voice does, in place of the model's voice, and Create waits for
// the person's word.
func TestBrowserMineClone(t *testing.T) {
	for _, tc := range []struct {
		name  string
		w, h  int64
		phone bool
	}{{"phone", 390, 844, true}, {"desktop", 1440, 900, false}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeLibrary()
			m := &fakeMine{}
			ts := fakeSiteWith(t, func(srv *Server) {
				f.mount(srv)
				m.mount(srv)
				srv.HandleFunc("GET /api/voice-samples", func(w http.ResponseWriter, r *http.Request) {
					writeTestJSON(w, http.StatusOK, map[string]any{"model": r.URL.Query().Get("model"), "samples": []any{}})
				})
			}, func(cat map[string]any) {
				cat["recommend"].(map[string]any)["speech"] = []any{"fish-audio/s2.1-pro"}
			})
			ctx := browserInit(t, ts.URL, tc.w, tc.h, tc.phone, quietPlay)
			got := js[map[string]any](t, ctx, mineHelpers+`
	const out = {};
	const sound = async (name) => {
	  const dt = new DataTransfer();
	  dt.items.add(new File([new Uint8Array(4096)], name, { type: "audio/wav" }));
	  const i = document.querySelector("#file"); i.files = dt.files; i.dispatchEvent(new Event("change", { bubbles: true }));
	  await wait(1200);
	};
	await sound("video.wav");
	out.videoKind = document.querySelector("#kind > button[data-v=video]")?.getAttribute("aria-checked") === "true" || document.querySelector("#kindsel").value === "video";
	out.kind = await toVoice();
	await type("Hello in a voice of my own.");
	out.hidden = document.querySelectorAll("#files .thumb").length;
	out.wordBefore = !!document.querySelector("#how .wordbox");
	await sound("mine.wav");
	out.shown = document.querySelectorAll("#files .thumb").length;
	if (phone()) { document.querySelector("#tchip").click(); await wait(700); }
	out.clone = !!document.querySelector("#how [data-k=h-clone]");
	out.field = !!document.querySelector("#how .vfield");
	out.box = word()?.getAttribute("aria-checked") || "none";
	await closeTune();
	out.held = document.querySelector("#go").textContent;
	if (phone()) { document.querySelector("#tchip").click(); await wait(700); }
	word()?.click();
	await wait(500);
	await closeTune();
	out.go = document.querySelector("#go").textContent;
	out.wide = wide();
	return out;`)
			for k, want := range map[string]any{"videoKind": true, "kind": true, "hidden": float64(0), "wordBefore": false, "shown": float64(1),
				"clone": true, "field": false, "box": "false", "wide": true} {
				if got[k] != want {
					t.Errorf("%s is %v, want %v (all: %v)", k, got[k], want, got)
				}
			}
			if !contains(got["held"], "Confirm the voice") || contains(got["go"], "Confirm the voice") {
				t.Errorf("Create before the word %q, after %q", got["held"], got["go"])
			}
			noErrors(t, ctx)
		})
	}
}
