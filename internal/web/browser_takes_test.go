// SPDX-License-Identifier: Apache-2.0

//go:build browser

package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// fakeSpeech is a signed-in person with OpenRouter and Gemini keys whose
// voices are still being made: every run of POST /api/jobs and every take
// of POST /api/batches runs and never ends.
type fakeSpeech struct {
	mu      sync.Mutex
	jobs    []map[string]any // newest first
	created []map[string]any // the bodies of POST /api/jobs
	batches []map[string]any // the bodies of POST /api/batches
}

func (f *fakeSpeech) job(offer, prompt string, set map[string]any, more map[string]any) map[string]any {
	j := map[string]any{"id": int64(800 + len(f.jobs)), "seq": 1, "status": "running", "kind": "speech", "offer": offer, "model": strings.SplitN(offer, ":", 2)[1],
		"free": false, "prompt": prompt, "settings": set, "surface": "site", "inputs": []any{}, "created_at": time.Now().UTC(),
		"estimate": map[string]any{"kind": "about", "usd": 0.01, "max_usd": 0.01, "currency": "USD", "label": "$0.010"}}
	for k, v := range more {
		j[k] = v
	}
	f.jobs = append([]map[string]any{j}, f.jobs...)
	return j
}

func (f *fakeSpeech) mount(srv *Server) {
	srv.HandleFunc("GET /api/me", func(w http.ResponseWriter, _ *http.Request) {
		writeTestJSON(w, http.StatusOK, map[string]any{
			"user_id": 1, "name": "Ada", "language": "en", "currency": "USD", "deliver_to_telegram": false,
			"connections": []map[string]any{{"id": "c1", "provider": "openrouter", "last4": "abcd", "status": "ok"}, {"id": "c2", "provider": "gemini", "last4": "efgh", "status": "ok"}},
		})
	})
	srv.HandleFunc("GET /api/voices", func(w http.ResponseWriter, _ *http.Request) {
		writeTestJSON(w, http.StatusOK, map[string]any{"voices": []any{}, "consent_version": "voice-consent-2026-12-01", "consent_text": "This voice is mine."})
	})
	srv.HandleFunc("GET /api/voice-samples", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(w, http.StatusOK, map[string]any{"model": r.URL.Query().Get("model"), "samples": []any{}})
	})
	srv.HandleFunc("POST /api/jobs", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeTestJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_request"})
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.created = append(f.created, in)
		set, _ := in["settings"].(map[string]any)
		writeTestJSON(w, http.StatusAccepted, f.job(fmt.Sprint(in["offer"]), fmt.Sprint(in["prompt"]), set, nil))
	})
	srv.HandleFunc("POST /api/batches", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Prompt string `json:"prompt"`
			Frames []struct {
				Offer    string         `json:"offer"`
				Settings map[string]any `json:"settings"`
			} `json:"frames"`
		}
		var raw map[string]any
		body, err := io.ReadAll(r.Body)
		if err != nil || json.Unmarshal(body, &raw) != nil || json.Unmarshal(body, &in) != nil {
			writeTestJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_request"})
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.batches = append(f.batches, raw)
		var out []map[string]any
		for i, fr := range in.Frames {
			out = append(out, f.job(fr.Offer, in.Prompt, fr.Settings, map[string]any{"batch": "b1", "frames": []int{i}}))
		}
		writeTestJSON(w, http.StatusAccepted, map[string]any{"batch": "b1", "jobs": out})
	})
	srv.HandleFunc("GET /api/jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, j := range f.jobs {
			if j["id"] == id {
				writeTestJSON(w, http.StatusOK, j)
				return
			}
		}
		writeTestJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
	})
	srv.HandleFunc("GET /api/jobs/{id}/events", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	srv.HandleFunc("GET /api/jobs", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		writeTestJSON(w, http.StatusOK, map[string]any{"jobs": f.jobs})
	})
}

func (f *fakeSpeech) sent() (created, batches []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.created...), append([]map[string]any(nil), f.batches...)
}

// speechSite is fakeSpeech with Gemini's voice as the one the composer opens on.
func speechSite(t *testing.T) (*fakeSpeech, *httptest.Server) {
	t.Helper()
	f := &fakeSpeech{}
	ts := fakeSiteWith(t, f.mount, func(cat map[string]any) {
		cat["recommend"].(map[string]any)["speech"] = []any{voiceModel}
	})
	return f, ts
}

// waitHelpers say what a voice on its way shows: the bars of its player
// moving, and nothing of a picture's frame (its corners) or dots.
const waitHelpers = `
const waitOf = (root) => {
  const box = root && root.querySelector(".jbox.vw, .cover.voice.wait");
  const bars = box ? [...box.querySelectorAll(".vwave.going > i")] : [];
  return { wave: !!box && bars.length > 0, moving: bars.filter((b) => b.getAnimations().length > 0).length,
    corners: !!root && root.querySelectorAll(".jbox > i, .cover.none > i").length, dots: !!root && !!root.querySelector("canvas.ht") };
};
`

// TestBrowserVoiceTakes checks that frames work for a voice as takes: the
// stage's button adds a take, each take says "Take n" and its voice, a take
// set up on its own speaks with another voice, Create sends one press of
// both, and while they are made each take is the bars of a player moving,
// on the stage, in the library and in the viewer, with no frame or dots.
func TestBrowserVoiceTakes(t *testing.T) {
	functional(t)
	for _, tc := range []struct {
		name  string
		w, h  int64
		phone bool
	}{{"phone", 390, 844, true}, {"desktop", 1440, 900, false}} {
		t.Run(tc.name, func(t *testing.T) {
			f, ts := speechSite(t)
			ctx := browserInit(t, ts.URL, tc.w, tc.h, tc.phone, quietPlay)
			got := js[map[string]any](t, ctx, voiceHelpers+waitHelpers+`
	const out = {};
	out.kind = await toVoice();
	await type("Hello there, this is framy.");
	const add = document.querySelector("#stage .addf");
	out.add = [add?.textContent.trim(), add?.getAttribute("aria-label")];
	add.click();
	await wait();
	const cells = () => [...document.querySelectorAll("#stage .ghost.cell")];
	out.cells = cells().map((c) => c.querySelector(".c small")?.textContent);
	out.cellLabels = cells().map((c) => c.querySelector(".fhit")?.getAttribute("aria-label"));
	out.voices = cells().map((c) => c.querySelector(".c b")?.textContent || "");
	// The second take, set up on its own: another voice.
	cells()[1].querySelector(".fhit").click();
	await wait();
	out.scope = (document.querySelector("#stage .scopetip .t") || document.querySelector("#tune:not([hidden]) h3, #tuneTitle"))?.textContent || "";
	out.takesLabel = document.querySelector("#how [data-k=h-frames] .lt")?.textContent || "";
	const field = await voiceField();
	field.querySelector(".vchoose").click();
	await wait();
	const puck = [...document.querySelectorAll("#voices .vrow .vpick")].find((b) => b.textContent.includes("Puck"));
	puck.click();
	document.querySelector("#vdock .vgo").click();
	await wait();
	if (phone()) { document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); await wait(); }
	out.after = cells().map((c) => c.querySelector(".c b")?.textContent || "");
	out.price = /\d/.test(document.querySelector("#pnum")?.textContent || "");
	out.ready = await until(() => !document.querySelector("#go").disabled, 4000);
	document.querySelector("#go").click();
	await wait();
	out.stage = waitOf(document.querySelector("#stage"));
	out.stageCells = document.querySelectorAll("#stage .jbox.cell.vw").length;
	out.stageWide = wide();
	document.querySelector("#top .tab[data-v=library]").click();
	await wait();
	await settled();
	out.library = waitOf(tiles()[0]);
	tiles()[0].click();
	await wait();
	out.viewer = waitOf(document.querySelector("#viewer"));
	out.viewerPicks = [...document.querySelectorAll("#viewer .vpicks button")].map((b) => b.getAttribute("aria-label"));
	return out;`)
			want := map[string]string{
				"kind": "true", "add": "[Take Add a take]", "cells": "[Take 1 Take 2]", "cellLabels": "[Take 1 Take 2]",
				"price": "true", "ready": "true", "stageCells": "2", "stageWide": "true",
				"viewerPicks": "[Take 1 Take 2]",
			}
			for k, w := range want {
				if fmt.Sprint(got[k]) != w {
					t.Errorf("%s is %v, want %s (all: %v)", k, got[k], w, got)
				}
			}
			if s, _ := got["scope"].(string); !strings.Contains(s, "take 2") && !strings.Contains(s, "Take 2") {
				t.Errorf("the take set up says %q", s)
			}
			if tc.phone && got["takesLabel"] != "Takes" {
				t.Errorf("the phone's settings call them %q", got["takesLabel"])
			}
			if v, _ := got["voices"].([]any); len(v) != 2 || v[0] == "" || v[0] != v[1] {
				t.Errorf("the takes before: %v", got["voices"])
			}
			if v, _ := got["after"].([]any); len(v) != 2 || v[1] != "Puck" || v[0] == "Puck" {
				t.Errorf("the takes after the second chose Puck: %v", got["after"])
			}
			for _, where := range []string{"stage", "library", "viewer"} {
				w, _ := got[where].(map[string]any)
				if w["wave"] != true || w["moving"] == float64(0) || w["corners"] != float64(0) || w["dots"] != false {
					t.Errorf("a voice on its way in the %s: %v", where, w)
				}
			}
			created, batches := f.sent()
			if len(created) != 0 || len(batches) != 1 {
				t.Fatalf("%d runs and %d presses sent", len(created), len(batches))
			}
			frames, _ := batches[0]["frames"].([]any)
			if len(frames) != 2 || batches[0]["prompt"] != "Hello there, this is framy." {
				t.Fatalf("the press: %v", batches[0])
			}
			voices := []any{}
			for _, fr := range frames {
				voices = append(voices, fr.(map[string]any)["settings"].(map[string]any)["voice"])
			}
			if voices[1] != "Puck" || voices[0] == "Puck" {
				t.Errorf("the takes' voices sent: %v", voices)
			}
			if _, ok := batches[0]["shown_usd"]; !ok {
				t.Errorf("the press went without the price shown: %v", batches[0])
			}
			noErrors(t, ctx)
		})
	}
}

// TestBrowserVoiceWaitStill checks a voice on its way with less motion
// asked: the bars stand still on the stage, in the library and in the
// viewer, and nothing moves on the way there.
func TestBrowserVoiceWaitStill(t *testing.T) {
	t.Parallel()
	_, ts := speechSite(t)
	ctx := browserInit(t, ts.URL, 1440, 900, false, quietPlay)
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
	got := js[map[string]any](t, ctx, voiceHelpers+waitHelpers+`
	await toVoice();
	await type("Hello there.");
	await until(() => !document.querySelector("#go").disabled, 4000);
	const n = __moves.length;
	document.querySelector("#go").click();
	await wait();
	const out = { stage: waitOf(document.querySelector("#stage")) };
	document.querySelector("#top .tab[data-v=library]").click();
	await wait();
	await settled();
	out.library = waitOf(tiles()[0]);
	tiles()[0].click();
	await wait();
	out.viewer = waitOf(document.querySelector("#viewer"));
	out.moves = [...new Set(__moves.slice(n))];
	out.reduced = matchMedia("(prefers-reduced-motion: reduce)").matches;
	return out;`)
	if got["reduced"] != true {
		t.Fatalf("the walk did not go as planned: %v", got)
	}
	for _, where := range []string{"stage", "library", "viewer"} {
		w, _ := got[where].(map[string]any)
		if w["wave"] != true || w["moving"] != float64(0) || w["corners"] != float64(0) || w["dots"] != false {
			t.Errorf("a voice on its way in the %s, with less motion: %v", where, w)
		}
	}
	if m, _ := got["moves"].([]any); len(m) > 0 {
		t.Errorf("moves with less motion asked: %v", m)
	}
	noErrors(t, ctx)
}

// TestBrowserVoiceWithNoChoice opens the voice kind on a model with one
// voice, and on one with none: there is no voice to choose, so no voice
// field, no voice on the stage's frame and no count of voices in the picker.
func TestBrowserVoiceWithNoChoice(t *testing.T) {
	functional(t)
	for _, tc := range []struct {
		name  string
		shape func(p map[string]any)
	}{
		{"one voice", func(p map[string]any) {
			p["voice"] = map[string]any{"type": "enum", "values": []any{"aura-2-thalia-en"}}
		}},
		{"no voice", func(p map[string]any) { delete(p, "voice") }},
	} {
		for _, w := range []int64{390, 1440} {
			t.Run(fmt.Sprintf("%s %d", tc.name, w), func(t *testing.T) {
				ts := fakeSiteWith(t, nil, func(cat map[string]any) {
					cat["recommend"].(map[string]any)["speech"] = []any{"deepgram/flux-tts"}
					for _, m := range cat["models"].([]any) {
						if m := m.(map[string]any); m["id"] == "deepgram/flux-tts" {
							for _, o := range m["offers"].([]any) {
								tc.shape(o.(map[string]any)["params"].(map[string]any))
							}
						}
					}
				})
				ctx := browser(t, ts.URL, w, 900, w < 500)
				got := js[map[string]any](t, ctx, voiceHelpers+pickerHelpers+`
	const out = { kind: await toVoice() };
	out.model = document.querySelector("#how .mhead .mname, #dtools .chipbtn .nm")?.textContent || "";
	out.field = !!(await voiceField());
	out.fields = [...document.querySelectorAll("#how .sets [data-k]")].map((e) => e.dataset.k);
	if (phone()) { document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); await wait(); }
	out.ghost = document.querySelector("#stage .ghost .c b")?.textContent ?? null;
	out.facts = document.querySelector("#how .mhead .caps")?.textContent ?? "";
	return out;`)
				if got["kind"] != true || !strings.Contains(fmt.Sprint(got["model"]), "Flux") {
					t.Fatalf("the voice did not open on Deepgram Flux: %v", got)
				}
				if got["field"] != false || got["ghost"] != nil {
					t.Errorf("a voice with nothing to choose shows: %v", got)
				}
				if strings.Contains(fmt.Sprint(got["facts"]), "voice") {
					t.Errorf("the model's card counts its voices: %q", got["facts"])
				}
				noErrors(t, ctx)
			})
		}
	}
}

// TestBrowserVoiceTakesOnlySounds checks the file chooser of a voice offers
// sounds alone, the other kinds their photos, clips and sounds, and that a
// photo or a clip dropped or pasted on a voice is refused with the line on
// sounds. The fake server has no samples of the voice, and a list that did
// not come is not asked again on every render (it was, without end, and kept
// the page from ever settling).
func TestBrowserVoiceTakesOnlySounds(t *testing.T) {
	functional(t)
	ts := fakeSiteWith(t, nil, func(cat map[string]any) {
		cat["recommend"].(map[string]any)["speech"] = []any{"fish-audio/s2.1-pro"}
	})
	ctx := browser(t, ts.URL, 1440, 900, false)
	got := js[map[string]any](t, ctx, voiceHelpers+`
	// The samples of a voice the fake server does not have: one failure is not asked again at once, and again.
	let asked = 0; const f0 = window.fetch; window.fetch = (...a) => { if (String(a[0]).startsWith("/api/voice-samples")) asked++; return f0(...a); };
	const out = { image: document.querySelector("#file").accept };
	out.kind = await toVoice();
	out.speech = document.querySelector("#file").accept;
	const put = async (how, file) => {
	  document.querySelector(".toast")?.remove();
	  const dt = new DataTransfer();
	  dt.items.add(file);
	  if (how === "drop") document.querySelector("#composer").dispatchEvent(new DragEvent("drop", { dataTransfer: dt, bubbles: true, cancelable: true }));
	  else { document.querySelector("#prompt").focus(); document.querySelector("#prompt").dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true })); }
	  await wait();
	  return [document.querySelector(".toast")?.textContent || "", document.querySelectorAll("#files .thumb").length];
	};
	out.photo = await put("drop", new File([new Uint8Array([137, 80, 78, 71])], "a.png", { type: "image/png" }));
	out.clip = await put("paste", new File([new Uint8Array(16)], "a.mp4", { type: "video/mp4" }));
	out.stillVoice = document.querySelector("#kind > button[data-v=speech]")?.getAttribute("aria-checked");
	document.querySelector("#kind > button[data-v=video]").click();
	await wait();
	out.video = document.querySelector("#file").accept;
	out.asked = asked;
	return out;`)
	if got["kind"] != true {
		t.Fatalf("no voice kind: %v", got)
	}
	sp, _ := got["speech"].(string)
	if sp == "" || strings.Contains(sp, "image/") || strings.Contains(sp, "video/") || !strings.Contains(sp, "audio/mpeg") || !strings.Contains(sp, ".wav") {
		t.Errorf("a voice's chooser offers %q", sp)
	}
	for _, k := range []string{"image", "video"} {
		if a, _ := got[k].(string); !strings.Contains(a, "image/png") || !strings.Contains(a, "video/mp4") || !strings.Contains(a, "audio/mpeg") {
			t.Errorf("the %s chooser offers %q", k, a)
		}
	}
	for k, want := range map[string]string{"photo": "A sound goes as", "clip": "This model takes a sound, not a clip."} {
		if r, _ := got[k].([]any); len(r) != 2 || !strings.Contains(fmt.Sprint(r[0]), want) || r[1] != float64(0) {
			t.Errorf("a %s put on a voice: %v", k, got[k])
		}
	}
	if got["stillVoice"] != "true" {
		t.Errorf("a clip on a voice turned the kind: %v", got["stillVoice"])
	}
	if n, _ := got["asked"].(float64); n < 1 || n > 2 {
		t.Errorf("the samples that did not come were asked for %v times", got["asked"])
	}
	noErrors(t, ctx)
}

// TestBrowserPickerOpensInEveryKind opens the model picker in each kind,
// the voice first, at a phone's width and a desktop's, on a catalog whose
// voice family names one language for one variant and none for the others
// (Eleven: v4 Turbo English, v4 none), the shape that kept the picker of
// v0.1.0-alpha.15 from opening. Every family's card is shown on the way.
func TestBrowserPickerOpensInEveryKind(t *testing.T) {
	functional(t)
	ts := fakeSiteWith(t, nil, func(cat map[string]any) {
		for _, m := range cat["models"].([]any) {
			m := m.(map[string]any)
			tr, _ := m["traits"].(map[string]any)
			sp, _ := tr["speaking"].(map[string]any)
			switch m["id"] {
			case "elevenlabs/eleven-v4":
				delete(sp, "languages")
			case "elevenlabs/eleven-v4-turbo":
				sp["languages"] = []any{"en"}
			}
		}
	})
	for _, w := range []int64{390, 1440} {
		ctx := browser(t, ts.URL, w, 900, w < 500)
		for _, kind := range []string{"speech", "image", "video"} {
			got := js[map[string]any](t, ctx, voiceHelpers+pickerHelpers+`
	const kind = `+jsString(kind)+`, sel = document.querySelector("#kindsel");
	if (vis(document.querySelector("#kindpick"))) { sel.value = kind; sel.dispatchEvent(new Event("change", { bubbles: true })); }
	else document.querySelector("#kind > button[data-v=" + kind + "]").click();
	await wait();
	window.__errs.length = 0;
	await openPicker();
	const out = { open: !document.querySelector("#picker").hidden, rows: document.querySelectorAll("#pkrows .frow").length,
	  title: document.querySelector("#pickTitle").textContent };
	for (const r of document.querySelectorAll("#pkrows .frow")) { r.querySelector(".fhit").focus(); await sleep(5); }
	const eleven = famRow("Eleven");
	out.eleven = eleven ? eleven.querySelector(".caps")?.textContent || "" : null;
	out.errs = [...window.__errs];
	document.querySelector("#picker [data-close]").click();
	await wait();
	out.closed = document.querySelector("#picker").hidden;
	return out;`)
			if got["open"] != true || got["rows"] == float64(0) || got["closed"] != true {
				t.Errorf("%d %s: the picker %v", w, kind, got)
			}
			if e, _ := got["errs"].([]any); len(e) > 0 {
				t.Errorf("%d %s: the picker reported %v", w, kind, e)
			}
			if kind == "speech" {
				if e, _ := got["eleven"].(string); got["eleven"] == nil || strings.Contains(e, "English") {
					t.Errorf("%d: Eleven's row says %v: one variant's language is not the family's", w, got["eleven"])
				}
			}
		}
		noErrors(t, ctx)
	}
}

// TestBrowserVoiceTools checks that what else a voice model does is a switch
// of it, as a video's upscale is: ElevenLabs' tools are in the Eleven card and
// Seed Audio's dubbing in its own, none a row of the picker. On, the run goes
// to the tool, which waits for a file; off, it is back to the version.
func TestBrowserVoiceTools(t *testing.T) {
	functional(t)
	_, ts := speechSite(t)
	for _, w := range []int64{390, 1440} {
		ctx := browser(t, ts.URL, w, 900, w < 500)
		got := js[map[string]any](t, ctx, voiceHelpers+pickerHelpers+`
	const out = {};
	await toVoice();
	const pick = async (n) => { await openPicker(); famRow(n).querySelector(".fhit").click(); await wait(); };
	const card = () => [...document.querySelectorAll("#how .swrow")].map((b) => b.querySelector("b").textContent + (b.getAttribute("aria-checked") === "true" ? "*" : "")).join(", ");
	await openPicker();
	out.rows = [...document.querySelectorAll("#pkrows .frow .nm")].map((e) => e.textContent);
	document.querySelector("#picker [data-close]").click(); await wait();
	await pick("Eleven");
	out.eleven = card();
	return out;`)
		rows := ""
		for _, r := range got["rows"].([]any) {
			rows += r.(string) + "; "
		}
		for _, gone := range []string{"Dubbing", "Voice Changer", "Voice Isolator"} {
			if strings.Contains(rows, gone) {
				t.Errorf("%d: %s is a row of the picker: %s", w, gone, rows)
			}
		}
		if w > 600 {
			if got["eleven"] != "Remove noise, Dubbing, Change the voice" {
				t.Errorf("the switches of Eleven: %v", got["eleven"])
			}
			more := js[map[string]any](t, ctx, voiceHelpers+pickerHelpers+`
	const out = {}, name = () => document.querySelector("#how .mname").textContent;
	const flip = async (n) => { [...document.querySelectorAll("#how .swrow")].find((b) => b.querySelector("b").textContent === n).click(); await wait(); };
	await flip("Dubbing"); out.on = name();
	// With no words to write the file comes first, the names to keep stand under it, and the seed does where there is one.
	const under = () => [...document.querySelectorAll("#files + #pwrap > #pneg:not([hidden]) .pl, #files + #pwrap .pattach")].map((e) => e.textContent).join(",");
	const rows = () => [...document.querySelectorAll("#how .sets .sec.row .lt")].map((e) => e.textContent).join(", ");
	out.dubUnder = under(); out.dub = rows();
	await flip("Dubbing"); out.off = name();
	out.words = !!document.querySelector("#pwrap + #files");
	await flip("Change the voice"); out.seed2 = under(); out.speech = rows();
	document.querySelector('#how [data-v="singing"]').click(); await wait(); out.singing = rows();
	await flip("Change the voice");
	await openPicker(); famRow("Seed Audio").querySelector(".fhit").click(); await wait();
	out.seed = name(); await flip("Voice a clip"); out.clip = name();
	return out;`)
			if more["on"] != "Dubbing v2.5" || more["off"] != "Eleven v4" || more["seed"] != "Seed Audio 1.5" || more["clip"] != "Seed Audio 1.5 Video Dubbing" {
				t.Errorf("the switches: %v", more)
			}
			for k, v := range map[string]any{"words": true, "dubUnder": "Key terms", "dub": "Dub into, Source language, Cloning strength", "seed2": "Seed",
				"speech": "Turn into, Mode, Accent, Accent strength, Melody, Cadence, Remove noise", "singing": "Turn into, Mode, Pitch, Remove noise"} {
				if more[k] != v {
					t.Errorf("%s: %v, want %v", k, more[k], v)
				}
			}
		}
		noErrors(t, ctx)
	}
}
