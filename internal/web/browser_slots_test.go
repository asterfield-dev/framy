// SPDX-License-Identifier: Apache-2.0

//go:build browser

package web

import (
	"encoding/json"
	"fmt"
	"image"
	_ "image/png"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestBrowserVideoSlots checks the slots of a video (docs/design.md, Video):
// nothing, Start, Start and End, and References each run as that mode, the
// frames going first with frame_images saying which they are; a last frame
// hides the models that take none, references hide the models that take
// fewer, and a model that cannot take what is attached gives way to one
// that can. Omni says the model picks the length, and the wait shows the
// time that went by.
func TestBrowserVideoSlots(t *testing.T) {
	functional(t)
	runs := &fakeRuns{}
	ts := fakeSiteWith(t, func(srv *Server) {
		runs.mount(srv)
		// A photo framy keeps gets its width as its id, so the test can tell
		// the order the run sends them in.
		srv.HandleFunc("POST /api/uploads", func(w http.ResponseWriter, r *http.Request) {
			c, _, err := image.DecodeConfig(r.Body)
			if err != nil {
				writeTestJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "unreadable"})
				return
			}
			writeTestJSON(w, http.StatusCreated, map[string]any{"id": c.Width, "content_type": "image/png", "bytes": 100, "width": c.Width, "height": c.Height})
		})
	}, func(cat map[string]any) {
		omniPicksTheLength(cat)
		suggestsSeedance(cat)
	})
	ctx := browser(t, ts.URL, 1440, 900, false)
	// The steps go in a few calls, each under the helper's 30 seconds; what
	// the page sent is kept on window between them.
	step := func(body string) map[string]any {
		return js[map[string]any](t, ctx, pageHelpers+runHelpers+slotHelpers+body)
	}
	js[bool](t, ctx, `
	window.__quotes = []; window.__sent = [];
	const fetch0 = window.fetch;
	window.fetch = (u, o) => {
	  const s = String(u);
	  if (s.endsWith("/api/quote")) __quotes.push(JSON.parse(o.body));
	  if (s.endsWith("/api/jobs") && o?.method === "POST") __sent.push(JSON.parse(o.body));
	  return fetch0(u, o);
	};
	return true;`)
	s := step(`
	const out = {};
	document.querySelectorAll("#kind > button")[1].click();
	// The empty row of files was hidden: nothing of it leaves on the switch,
	// least of all its hint squeezed into a column at the page's edge.
	out.ghost = [...document.querySelectorAll("[aria-hidden='true']")].some((e) => e.textContent.includes("or a clip to change"));
	await wait();
	out.empty = groups();
	out.loose = !!document.querySelector("#files .addfile:not(.slotadd)");
	await dropOn("start", [await png(64, 36)]);
	out.start = groups(); out.m1 = model(); out.pay1 = own()?.pay;
	await dropOn("end", [await png(48, 48)]);
	out.both = groups(); out.m2 = model(); out.f2 = frames();
	out.list2 = await listed();
	return out;`)
	merge := func(m map[string]any) {
		for k, v := range m {
			s[k] = v
		}
	}
	merge(step(`
	const out = {};
	// A new start frame takes the old one's place; the run still sends it first.
	await dropOn("start", [await png(80, 45)]);
	out.swap = groups();
	const p = document.querySelector("#prompt");
	p.value = "done"; p.dispatchEvent(new Event("input"));
	await wait();
	document.querySelector("#go").click();
	for (let i = 0; i < 60 && !__sent.length; i++) await wait(100);
	const j = __sent[0];
	out.job = j ? { inputs: j.inputs, frames: j.settings.frame_images, offer: j.offer } : null;
	await wait();
	// Back to the composer: without the start frame, the end frame becomes the start.
	[...document.querySelectorAll("#stage .jacts button")].find((b) => b.textContent.trim() === "Edit")?.click();
	await wait();
	document.querySelector('#files [data-k="g-start"] .thumb .rm').click();
	await wait();
	out.promoted = groups();
	document.querySelector('#files [data-k="g-start"] .thumb .rm').click();
	await wait();
	out.cleared = groups();
	return out;`))
	merge(step(`
	const out = {};
	await dropOn("ref", [await png(40, 40), await png(41, 40), await png(42, 40), await png(43, 40)]);
	out.refs = groups(); out.m3 = model(); out.f3 = frames(); out.n3 = (own()?.files || []).length;
	out.list3 = await listed();
	for (const b of [...document.querySelectorAll("#files .thumb .rm")]) { b.click(); await wait(); }
	await wait();
	// Omni picks the length itself.
	document.querySelector("#how .mhead").click();
	await wait();
	const q = document.querySelector("#pksearch");
	q.value = "Gemini Omni"; q.dispatchEvent(new Event("input", { bubbles: true }));
	await wait();
	document.querySelector("#pkrows .frow .fhit").click();
	await wait();
	out.omni = document.querySelector("#how [data-k='h-f-duration']")?.textContent || "";
	return out;`))
	// Omni runs on an AI Studio key, which this person has not connected: the
	// wait is checked on a model of their OpenRouter key.
	merge(step(`
	document.querySelectorAll("#kind > button")[0].click();
	await wait();
	const r = await press("running", (s) => s.label === "Making it");
	return { took: r.sub };`))
	if s["empty"] != "start:0+ ref:0+" || s["loose"] != false || s["ghost"] != false {
		t.Errorf("empty slots: %v, plain add button %v, the hidden hint left on the switch %v", s["empty"], s["loose"], s["ghost"])
	}
	// One picture in Start stays on the composer's video model, on the person's key.
	if s["start"] != "start:1 end:0+" || s["m1"] != "FLUX Video 3.1" || s["pay1"] != "key" {
		t.Errorf("Start: %v on %v paid %v", s["start"], s["m1"], s["pay1"])
	}
	// FLUX Video 3.1 takes no last frame: the composer moves to a model that does.
	if s["both"] != "start:1 end:1" || s["m2"] != "Seedance 2.6" || s["f2"] != `["first_frame","last_frame"]` {
		t.Errorf("Start and End: %v on %v, frames %v", s["both"], s["m2"], s["f2"])
	}
	has := func(list any, word string) bool { return strings.Contains(fmt.Sprint(list), word) }
	if l := s["list2"]; has(l, "HeyGen") || has(l, "Gen-4.5") || has(l, "Hailuo 2.3") || has(l, "Aleph") || !has(l, "Wan") || !has(l, "Gemini Omni") {
		t.Errorf("models offered for a first and a last frame: %v", l)
	}
	if s["swap"] != "start:1 end:1" {
		t.Errorf("a new start frame: %v", s["swap"])
	}
	job, _ := s["job"].(map[string]any)
	if fmt.Sprint(job["inputs"]) != "[80 48]" || fmt.Sprint(job["frames"]) != "[first_frame last_frame]" || job["offer"] != "openrouter:bytedance/seedance-2.6" {
		t.Errorf("the run of two frames: %v", job)
	}
	if s["promoted"] != "start:1 end:0+" || s["cleared"] != "start:0+ ref:0+" {
		t.Errorf("removing frames: %v, then %v", s["promoted"], s["cleared"])
	}
	if s["refs"] != "ref:4+" || s["m3"] != "Seedance 2.6" || s["f3"] != "null" || s["n3"] != float64(4) {
		t.Errorf("References: %v on %v, frames %v, %v files", s["refs"], s["m3"], s["f3"], s["n3"])
	}
	if l := s["list3"]; has(l, "Veo") || has(l, "Gen-4.5") || !has(l, "HeyGen") || !has(l, "Seedance") || !has(l, "Wan") {
		t.Errorf("models offered for four references: %v", l)
	}
	if !strings.Contains(fmt.Sprint(s["omni"]), "The model picks it, 3–10 s") {
		t.Errorf("Omni's length: %q", s["omni"])
	}
	if took := fmt.Sprint(s["took"]); len(took) != 4 || !strings.HasPrefix(took, "0:0") {
		t.Errorf("the wait shows %q, want the time since the press", took)
	}
	noErrors(t, ctx)
}

// suggestsSeedance has Seedance 2.6 in HappyWan's place among the suggested
// videos: this person has OpenRouter's key alone, and the fixture of
// OpenRouter has no HappyWan, as OpenRouter itself does.
func suggestsSeedance(cat map[string]any) {
	video := cat["recommend"].(map[string]any)["video"].([]any)
	video[slices.Index(video, any("alibaba/happywan"))] = "bytedance/seedance-2.6"
}

// omniPicksTheLength has Gemini Omni 1.2 pick a video's length itself, from
// 3 to 10 seconds, as Omni 1.1 did: no model of the catalog of 1 December
// 2026 does, and the composer still shows such a length.
func omniPicksTheLength(cat map[string]any) {
	for _, m := range cat["models"].([]any) {
		m := m.(map[string]any)
		if m["id"] != "google/gemini-omni-1.2-flash" {
			continue
		}
		m["traits"].(map[string]any)["picks_length"] = map[string]any{"min": 3, "max": 10}
		for _, of := range m["offers"].([]any) {
			of := of.(map[string]any)
			delete(of["params"].(map[string]any), "duration")
			if d, ok := of["defaults"].(map[string]any); ok {
				delete(d, "duration")
			}
		}
	}
}

// TestBrowserVideoSounds checks a sound in References: it turns a start
// frame into a reference, goes on a key as every run does, hides the
// models that take no sound, and goes up as a clip does, by the bucket and
// POST /api/videos, its id joining the run's inputs.
func TestBrowserVideoSounds(t *testing.T) {
	functional(t)
	runs := &fakeRuns{}
	var put, took atomic.Int32
	var asked atomic.Int64
	ts := fakeSite(t, func(srv *Server) {
		runs.mount(srv)
		srv.HandleFunc("POST /api/uploads", func(w http.ResponseWriter, r *http.Request) {
			c, _, err := image.DecodeConfig(r.Body)
			if err != nil {
				writeTestJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "unreadable"})
				return
			}
			writeTestJSON(w, http.StatusCreated, map[string]any{"id": c.Width, "content_type": "image/png", "bytes": 100, "width": c.Width, "height": c.Height})
		})
		srv.HandleFunc("POST /api/videos/uploads", func(w http.ResponseWriter, r *http.Request) {
			// The link is made for the sound's size, which the page says.
			var body struct {
				Bytes int64 `json:"bytes"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Bytes < 1 {
				writeTestJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_request", "field": "bytes"})
				return
			}
			asked.Store(body.Bytes)
			writeTestJSON(w, http.StatusCreated, map[string]any{"url": "/bucket/sound", "token": "tok", "max_bytes": 100 << 20})
		})
		srv.HandleFunc("PUT /bucket/sound", func(w http.ResponseWriter, r *http.Request) {
			// The bucket takes only the length the link was made for.
			if r.ContentLength != asked.Load() {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if strings.HasPrefix(r.Header.Get("Content-Type"), "audio/") {
				put.Add(1)
			}
			w.WriteHeader(http.StatusOK)
		})
		srv.HandleFunc("POST /api/videos", func(w http.ResponseWriter, r *http.Request) {
			took.Add(1)
			writeTestJSON(w, http.StatusAccepted, map[string]any{"task": "snd"})
		})
		srv.HandleFunc("GET /api/videos/snd", func(w http.ResponseWriter, r *http.Request) {
			writeTestJSON(w, http.StatusOK, map[string]any{"status": "done", "file": map[string]any{"id": 900, "content_type": "audio/wav", "bytes": 48044, "seconds": 3, "audio": true}})
		})
	})
	ctx := browser(t, ts.URL, 1440, 900, false)
	step := func(body string) map[string]any {
		return js[map[string]any](t, ctx, pageHelpers+runHelpers+slotHelpers+soundHelpers+body)
	}
	js[bool](t, ctx, `
	window.__quotes = []; window.__sent = [];
	const fetch0 = window.fetch;
	window.fetch = (u, o) => {
	  const s = String(u);
	  if (s.endsWith("/api/quote")) __quotes.push(JSON.parse(o.body));
	  if (s.endsWith("/api/jobs") && o?.method === "POST") __sent.push(JSON.parse(o.body));
	  return fetch0(u, o);
	};
	return true;`)
	s := step(`
	const out = {};
	document.querySelectorAll("#kind > button")[1].click();
	await wait();
	await dropOn("start", [await png(64, 36)]);
	// A sound dropped anywhere is a reference, and the start frame becomes one too.
	const dt = new DataTransfer();
	dt.items.add(wav(3));
	document.body.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer: dt }));
	await wait();
	out.groups = groups(); out.model = model();
	const it = own();
	out.pay = it?.pay; out.frames = frames();
	out.sound = (it?.files || []).find((f) => f.content_type?.startsWith("audio/")) || null;
	out.tag = [...document.querySelectorAll('#files [data-k="g-ref"] .thumb .tag')].map((x) => x.textContent).join(",");
	out.list = await listed();
	return out;`)
	merge := func(m map[string]any) {
		for k, v := range m {
			s[k] = v
		}
	}
	merge(step(`
	const p = document.querySelector("#prompt");
	p.value = "with a sound"; p.dispatchEvent(new Event("input"));
	await wait();
	document.querySelector("#go").click();
	for (let i = 0; i < 80 && !__sent.length; i++) await wait(100);
	const j = __sent[0];
	return { job: j ? { inputs: j.inputs, offer: j.offer, frames: j.settings.frame_images || null } : null };`))
	if s["groups"] != "ref:2+" || s["model"] != "FLUX Video 3.1" || s["pay"] != "key" || s["frames"] != "null" {
		t.Errorf("a sound beside a start frame: %v on %v paid %v, frames %v", s["groups"], s["model"], s["pay"], s["frames"])
	}
	if snd, _ := s["sound"].(map[string]any); snd == nil || snd["content_type"] != "audio/wav" || snd["seconds"] != float64(3) {
		t.Errorf("the sound in the quote: %v", s["sound"])
	}
	if !strings.Contains(fmt.Sprint(s["tag"]), "3 s") {
		t.Errorf("the sound's length on its cell: %q", s["tag"])
	}
	has := func(list any, word string) bool { return strings.Contains(fmt.Sprint(list), word) }
	if l := s["list"]; has(l, "Veo") || has(l, "Grok") || !has(l, "HeyGen") || !has(l, "Seedance") || !has(l, "Wan") {
		t.Errorf("models offered for a sound: %v", l)
	}
	job, _ := s["job"].(map[string]any)
	if fmt.Sprint(job["inputs"]) != "[64 900]" || job["offer"] != "openrouter:black-forest-labs/flux-3-1-video" || job["frames"] != nil || put.Load() != 1 || took.Load() != 1 {
		t.Errorf("the run with a sound: %v, put %d, taken %d", job, put.Load(), took.Load())
	}
	noErrors(t, ctx)
}

// TestBrowserClipFrameRate checks that a clip's frame rate, read from the
// index of an MP4 or a QuickTime file before Create, goes with its quote: an
// upscale is billed by it, and without it the price is a range up to 60
// frames a second. A file whose index says none goes without.
func TestBrowserClipFrameRate(t *testing.T) {
	functional(t)
	ts := fakeSite(t, func(srv *Server) { (&fakeRuns{}).mount(srv) })
	ctx := browser(t, ts.URL, 1440, 900, false)
	js[bool](t, ctx, `
	window.__quotes = [];
	const fetch0 = window.fetch;
	window.fetch = (u, o) => {
	  if (String(u).endsWith("/api/quote")) __quotes.push(JSON.parse(o.body));
	  return fetch0(u, o);
	};
	return true;`)
	s := js[map[string]any](t, ctx, pageHelpers+runHelpers+slotHelpers+clipHelpers+`
	const out = {};
	document.querySelectorAll("#kind > button")[1].click();
	await wait();
	const drop = async (f) => {
	  const dt = new DataTransfer();
	  dt.items.add(f);
	  document.body.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer: dt }));
	  await wait();
	  return (own()?.files || []).find((x) => x.content_type?.startsWith("video/")) || null;
	};
	const rm = async () => { for (const b of [...document.querySelectorAll("#files .thumb .rm")]) { b.click(); await wait(); } await wait(); };
	// 60 frames of 1001/30000 s after a sound track: 29.97 a second.
	out.mp4 = await drop(mp4(60, 30000, 1001, "video/mp4", "c.mp4"));
	await rm();
	out.mov = await drop(mp4(48, 24, 1, "video/quicktime", "c.mov"));
	await rm();
	out.webm = await drop(new File([new Uint8Array(64)], "c.webm", { type: "video/webm" }));
	return out;`)
	for name, want := range map[string]any{"mp4": 29.97, "mov": float64(24), "webm": nil} {
		f, _ := s[name].(map[string]any)
		if f == nil || f["fps"] != want {
			t.Errorf("the %s clip in the quote: %v, want fps %v", name, s[name], want)
		}
	}
}

// clipHelpers make an MP4 or QuickTime file with no frames but their index:
// a sound track, then a video track of n frames of delta at scale a second.
const clipHelpers = `
const atom = (type, ...parts) => {
  const n = 8 + parts.reduce((a, p) => a + p.length, 0), b = new Uint8Array(n);
  new DataView(b.buffer).setUint32(0, n);
  b.set([...type].map((c) => c.charCodeAt(0)), 4);
  let o = 8;
  for (const p of parts) { b.set(p, o); o += p.length; }
  return b;
};
const u32 = (...xs) => { const b = new Uint8Array(4 * xs.length), v = new DataView(b.buffer); xs.forEach((x, i) => v.setUint32(i * 4, x)); return b; };
const chars = (s) => Uint8Array.from(s, (c) => c.charCodeAt(0));
const track = (handler, scale, length, stts) => atom("trak", atom("mdia",
  atom("mdhd", u32(0, 0, 0, scale, length, 0)),
  atom("hdlr", u32(0, 0), chars(handler), u32(0, 0, 0), new Uint8Array(1)),
  atom("minf", atom("stbl", atom("stts", u32(0, 1, ...stts))))));
const mp4 = (n, scale, delta, type, name) => new File([
  atom("ftyp", chars("isom"), u32(512), chars("isommp41")),
  atom("moov", track("soun", 48000, 96000, [94, 1024]), track("vide", scale, n * delta, [n, delta])),
  atom("mdat"),
], name, { type });
`

// TestBrowserReferencesSetTheLength checks a model that makes a video from
// reference images at fewer lengths than it lists: on Veo 3.1 the length
// offers 4, 6 and 8 s, only 8 s can be chosen once pictures go as references
// (4 and 6 s stay in sight, saying why), every quote
// asks for 8 s then, and the person's own choice comes back with the
// references gone.
func TestBrowserReferencesSetTheLength(t *testing.T) {
	functional(t)
	runs := &fakeRuns{}
	ts := fakeSiteWith(t, func(srv *Server) {
		runs.mount(srv)
		srv.HandleFunc("POST /api/uploads", func(w http.ResponseWriter, r *http.Request) {
			c, _, err := image.DecodeConfig(r.Body)
			if err != nil {
				writeTestJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "unreadable"})
				return
			}
			writeTestJSON(w, http.StatusCreated, map[string]any{"id": c.Width, "content_type": "image/png", "bytes": 100, "width": c.Width, "height": c.Height})
		})
	}, veoOwnRow)
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+runHelpers+slotHelpers+`
	window.__quotes = [];
	const fetch0 = window.fetch;
	window.fetch = (u, o) => {
	  if (String(u).endsWith("/api/quote")) __quotes.push(JSON.parse(o.body));
	  return fetch0(u, o);
	};
	const out = {};
	const lengths = () => [...document.querySelectorAll("#how [data-seg='set-duration'] > button")].map((b) => b.firstChild.textContent + (b.getAttribute("aria-checked") === "true" ? "*" : "") + (b.disabled ? "-" : ""));
	const why = () => [...document.querySelectorAll('#how [data-k^="h-off-duration-"]')].map((x) => x.textContent).join(" / ");
	const veo = (from) => __quotes.slice(from).flatMap((q) => q.items).filter((it) => it.offer === "openrouter:google/veo-3.1");
	document.querySelectorAll("#kind > button")[1].click();
	await wait();
	document.querySelector("#how .mhead").click();
	await wait();
	const q = document.querySelector("#pksearch");
	q.value = "Veo"; q.dispatchEvent(new Event("input", { bubbles: true }));
	await wait();
	document.querySelector("#pkrows .frow .fhit").click();
	await wait();
	out.model = model();
	[...document.querySelectorAll("#how [data-seg='set-duration'] > button")].find((b) => b.textContent.startsWith("4"))?.click();
	await wait();
	out.words = lengths();
	const from = __quotes.length;
	await dropOn("ref", [await png(40, 40), await png(41, 40)]);
	out.refs = groups(); out.model2 = model(); out.withRefs = lengths(); out.why = why();
	out.asked = [...new Set(veo(from).map((it) => it.settings?.duration))];
	for (const b of [...document.querySelectorAll("#files .thumb .rm")]) { b.click(); await wait(); }
	await wait();
	out.after = lengths();
	return out;`)
	if s["model"] != "Veo 3.1" || s["model2"] != "Veo 3.1" || s["refs"] != "ref:2+" {
		t.Fatalf("model %v, then %v with %v", s["model"], s["model2"], s["refs"])
	}
	if fmt.Sprint(s["words"]) != "[4 s* 6 s 8 s]" {
		t.Errorf("lengths from words: %v", s["words"])
	}
	// The lengths references take away stay in sight, not to be chosen, and are never quoted.
	if fmt.Sprint(s["withRefs"]) != "[4 s- 6 s- 8 s*]" || s["why"] != "4 s and 6 s not with references" || fmt.Sprint(s["asked"]) != "[8]" {
		t.Errorf("lengths with references: %v (%q), quoted at %v", s["withRefs"], s["why"], s["asked"])
	}
	if fmt.Sprint(s["after"]) != "[4 s* 6 s 8 s]" {
		t.Errorf("lengths with the references gone: %v", s["after"])
	}
	noErrors(t, ctx)
}

// TestBrowserFramesSetTheLength checks a model that makes a video from
// frames at fewer lengths than from words, as Gemini Omni 1.2 makes 3 to
// 10 s from frames and 15 from words: here Veo 3.1 given frame_durations of
// 4 and 6 s. With a start frame only those can be chosen (8 s stays in
// sight, saying why), a length chosen
// above them goes as the nearest, 6 s, and the choice comes back with the
// frame gone.
func TestBrowserFramesSetTheLength(t *testing.T) {
	functional(t)
	runs := &fakeRuns{}
	ts := fakeSiteWith(t, func(srv *Server) {
		runs.mount(srv)
		srv.HandleFunc("POST /api/uploads", func(w http.ResponseWriter, r *http.Request) {
			c, _, err := image.DecodeConfig(r.Body)
			if err != nil {
				writeTestJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "unreadable"})
				return
			}
			writeTestJSON(w, http.StatusCreated, map[string]any{"id": c.Width, "content_type": "image/png", "bytes": 100, "width": c.Width, "height": c.Height})
		})
	}, func(cat map[string]any) {
		veoOwnRow(cat)
		for _, m := range cat["models"].([]any) {
			if m := m.(map[string]any); m["id"] == "google/veo-3.1" {
				for _, of := range m["offers"].([]any) {
					if img, ok := of.(map[string]any)["inputs"].(map[string]any)["images"].(map[string]any); ok {
						img["frame_durations"] = []any{4, 6}
					}
				}
			}
		}
	})
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+runHelpers+slotHelpers+`
	window.__quotes = [];
	const fetch0 = window.fetch;
	window.fetch = (u, o) => {
	  if (String(u).endsWith("/api/quote")) __quotes.push(JSON.parse(o.body));
	  return fetch0(u, o);
	};
	const out = {};
	const lengths = () => [...document.querySelectorAll("#how [data-seg='set-duration'] > button")].map((b) => b.firstChild.textContent + (b.getAttribute("aria-checked") === "true" ? "*" : "") + (b.disabled ? "-" : ""));
	const why = () => [...document.querySelectorAll('#how [data-k^="h-off-duration-"]')].map((x) => x.textContent).join(" / ");
	const veo = (from) => __quotes.slice(from).flatMap((q) => q.items).filter((it) => it.offer === "openrouter:google/veo-3.1" && it.pay);
	document.querySelectorAll("#kind > button")[1].click();
	await wait();
	document.querySelector("#how .mhead").click();
	await wait();
	const q = document.querySelector("#pksearch");
	q.value = "Veo"; q.dispatchEvent(new Event("input", { bubbles: true }));
	await wait();
	document.querySelector("#pkrows .frow .fhit").click();
	await wait();
	out.model = model();
	[...document.querySelectorAll("#how [data-seg='set-duration'] > button")].find((b) => b.textContent.startsWith("8"))?.click();
	await wait();
	out.words = lengths();
	const from = __quotes.length;
	await dropOn("start", [await png(64, 36)]);
	out.groups = groups(); out.withFrame = lengths(); out.why = why();
	out.asked = [...new Set(veo(from).map((it) => it.settings?.duration))];
	for (const b of [...document.querySelectorAll("#files .thumb .rm")]) { b.click(); await wait(); }
	await wait();
	out.after = lengths();
	return out;`)
	if s["model"] != "Veo 3.1" || s["groups"] != "start:1 end:0+" {
		t.Fatalf("model %v, groups %v", s["model"], s["groups"])
	}
	if fmt.Sprint(s["words"]) != "[4 s 6 s 8 s*]" {
		t.Errorf("lengths from words: %v", s["words"])
	}
	if fmt.Sprint(s["withFrame"]) != "[4 s 6 s* 8 s-]" || s["why"] != "8 s not with a start or end photo" || fmt.Sprint(s["asked"]) != "[6]" {
		t.Errorf("lengths with a frame: %v (%q), quoted at %v", s["withFrame"], s["why"], s["asked"])
	}
	if fmt.Sprint(s["after"]) != "[4 s 6 s 8 s*]" {
		t.Errorf("lengths with the frame gone: %v", s["after"])
	}
	noErrors(t, ctx)
}

// TestBrowserSeedAndLeaveOut checks the two settings a person types, at the
// foot of the prompt: each is a button until it is pressed, a seed takes only
// digits, what to leave out keeps its words, typing them asks for no price,
// and the next run carries both. Emptied, each is a button again and is not
// sent. The next model that takes them has them too, whatever its name for them.
func TestBrowserSeedAndLeaveOut(t *testing.T) {
	functional(t)
	runs := &fakeRuns{}
	ts := fakeSite(t, runs.mount)
	ctx := browser(t, ts.URL, 1440, 900, false)
	js[bool](t, ctx, `
	window.__quotes = []; window.__sent = [];
	const fetch0 = window.fetch;
	window.fetch = (u, o) => {
	  const s = String(u);
	  if (s.endsWith("/api/quote")) __quotes.push(JSON.parse(o.body));
	  if (s.endsWith("/api/jobs") && o?.method === "POST") __sent.push(JSON.parse(o.body));
	  return fetch0(u, o);
	};
	return true;`)
	const help = pageHelpers + slotHelpers + `
	const out = {};
	const open = (it) => JSON.stringify([it?.settings?.seed ?? null, it?.settings?.negativePrompt ?? null]);
	const type = async (el, v) => { el.value = v; el.dispatchEvent(new Event("input", { bubbles: true })); el.dispatchEvent(new Event("change", { bubbles: true })); await wait(); };
	const seed = () => document.querySelector("#pbits input"), avoid = () => document.querySelector("#pneg textarea");
	const buttons = () => [...document.querySelectorAll("#pbits > .pattach")].map((b) => b.textContent.trim());
	const press = async (k) => { document.querySelector('#pbits [data-b="' + k + '"]').click(); await wait(); };
	const choose = async (search, row) => {
	  document.querySelector("#how .mhead").click();
	  await wait();
	  const q = document.querySelector("#pksearch");
	  q.value = search; q.dispatchEvent(new Event("input", { bubbles: true }));
	  await wait();
	  [...document.querySelectorAll("#pkrows .frow")].find((x) => x.querySelector(".nm").textContent === row).querySelector(".fhit").click();
	  await wait();
	};
	const run = async () => {
	  const n = __sent.length, p = document.querySelector("#prompt");
	  p.value = "done"; p.dispatchEvent(new Event("input"));
	  await wait();
	  document.querySelector("#go").click();
	  for (let i = 0; i < 60 && __sent.length === n; i++) await wait(100);
	  await wait();
	  return open(__sent[n]);
	};
	`
	s := js[map[string]any](t, ctx, help+`
	document.querySelectorAll("#kind > button")[1].click();
	await wait();
	document.querySelector("#how .mhead").click();
	await wait();
	const q = document.querySelector("#pksearch");
	q.value = "Veo"; q.dispatchEvent(new Event("input", { bubbles: true }));
	await wait();
	// Veo 3.1 stands in the Gemini Omni row, outdated: a search shows its pill.
	const vr = document.querySelector("#pkrows .frow");
	([...vr.querySelectorAll(".pill")].find((b) => b.textContent.trim() === "Veo 3.1") || vr.querySelector(".fhit")).click();
	await wait();
	out.model = model();
	out.labels = buttons();
	out.settings = document.querySelectorAll("#how .ofield").length;
	out.empty = await run();
	await press("neg");
	out.focus = [document.activeElement === avoid()];
	const from = __quotes.length;
	await type(avoid(), "text, blur");
	await press("seed");
	out.focus.push(document.activeElement === seed());
	seed().value = "12a 3"; seed().dispatchEvent(new Event("input", { bubbles: true }));
	out.typed = seed().value;
	seed().dispatchEvent(new Event("change", { bubbles: true }));
	await wait();
	out.asked = __quotes.length - from;
	out.kept = [seed().value, avoid().value];
	out.run = await run();
	return out;`)
	maps.Copy(s, js[map[string]any](t, ctx, help+`
	await choose("Kandinsky", "Kandinsky 6.0 Pro");
	out.next = [model(), seed()?.value ?? "-", avoid()?.value ?? "-"].join("|");
	document.querySelector('#how [data-k="sw-upscale"]').click();
	await wait();
	out.tool = [document.querySelector(".pseed input")?.value, !!document.querySelector("#files + #pwrap"), !!document.querySelector("#how .ofield.seed")].join("|");
	await choose("Kandinsky", "Kandinsky 6.0 Pro");
	// The cross takes the seed away; what to leave out, emptied and left, is a button again.
	document.querySelector(".pseed .bx").click();
	await wait();
	avoid().focus();
	await type(avoid(), "  ");
	document.querySelector("#prompt").focus();
	await wait();
	out.back = buttons();
	out.cleared = await run();
	return out;`))
	if s["model"] != "Veo 3.1" {
		t.Fatalf("model %v", s["model"])
	}
	if fmt.Sprint(s["labels"]) != "[Leave out Seed]" {
		t.Errorf("the typed settings: %v", s["labels"])
	}
	if fmt.Sprint(s["focus"]) != "[true true]" || s["settings"] != float64(0) || fmt.Sprint(s["back"]) != "[Leave out Seed]" {
		t.Errorf("pressed, the fields have the focus: %v; among the settings %v; emptied, the buttons %v", s["focus"], s["settings"], s["back"])
	}
	if s["next"] != "Kandinsky 6.0 Pro|123|text, blur" {
		t.Errorf("on the next model: %v, want Veo's seed and words to leave out", s["next"])
	}
	if s["tool"] != "123|true|false" {
		t.Errorf("a tool with no prompt: its seed, whether it stands under the file, and whether among the settings: %v, want 123|true|false", s["tool"])
	}
	if s["empty"] != "[null,null]" || s["cleared"] != "[null,null]" {
		t.Errorf("empty, the run carried %v, and emptied again %v", s["empty"], s["cleared"])
	}
	if s["typed"] != "123" || fmt.Sprint(s["kept"]) != "[123 text, blur]" {
		t.Errorf("typed %q, kept %v", s["typed"], s["kept"])
	}
	if s["asked"] != float64(0) {
		t.Errorf("typing them asked for %v prices", s["asked"])
	}
	if s["run"] != `[123,"text, blur"]` {
		t.Errorf("the run carries %v", s["run"])
	}
	noErrors(t, ctx)
}

// soundHelpers make a WAV of a few seconds of silence.
const soundHelpers = `
const wav = (secs) => {
  const rate = 8000, n = rate * secs, b = new ArrayBuffer(44 + n * 2), v = new DataView(b);
  const s = (o, x) => [...x].forEach((c, i) => v.setUint8(o + i, c.charCodeAt(0)));
  s(0, "RIFF"); v.setUint32(4, 36 + n * 2, true); s(8, "WAVE"); s(12, "fmt "); v.setUint32(16, 16, true); v.setUint16(20, 1, true); v.setUint16(22, 1, true);
  v.setUint32(24, rate, true); v.setUint32(28, rate * 2, true); v.setUint16(32, 2, true); v.setUint16(34, 16, true); s(36, "data"); v.setUint32(40, n * 2, true);
  return new File([b], "s" + secs + ".wav", { type: "audio/wav" });
};
`

// slotHelpers drop pictures on a slot and read the slots, the model and the
// composer's own quote.
const slotHelpers = `
const png = async (w, h) => { const cv = document.createElement("canvas"); cv.width = w; cv.height = h; return new File([await new Promise((r) => cv.toBlob(r, "image/png"))], "p" + w + ".png", { type: "image/png" }); };
async function dropOn(slot, files) {
  const g = document.querySelector('#files [data-k="g-' + slot + '"]');
  const dt = new DataTransfer();
  for (const f of files) dt.items.add(f);
  g.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer: dt }));
  await wait();
}
const groups = () => [...document.querySelectorAll("#files .fgroup.slot")].map((g) => g.dataset.k.slice(2) + ":" + g.querySelectorAll(".thumb").length + (g.querySelector(".slotadd") ? "+" : "")).join(" ");
const model = () => document.querySelector("#how .mname").textContent;
// The composer's own run is the item with a payment; the prices beside a choice have none.
const own = () => { for (let i = __quotes.length - 1; i >= 0; i--) { const it = __quotes[i].items.find((x) => x.pay); if (it) return it; } return null; };
const frames = () => JSON.stringify(own()?.settings?.frame_images || null);
async function listed() {
  document.querySelector("#how .mhead").click();
  await wait();
  const names = [...document.querySelectorAll("#pkrows .frow .nm, #pkrows .rcard .nm")].map((x) => x.textContent);
  document.querySelector("#picker [data-close]").click();
  await wait();
  return names;
}
`

// TestBrowserCutterRTL checks the editor of a clip's part in Arabic: time
// runs left to right as on the player's bar, so the first frame of the
// timeline stands on the left, under the start of the window, and Frame back
// is the button on the left.
func TestBrowserCutterRTL(t *testing.T) {
	functional(t)
	runs := &fakeRuns{lang: "ar"}
	ts := fakeSite(t, runs.mount)
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+`
	async function until(f, n = 60) { for (let i = 0; i < n; i++) { const v = f(); if (v) return v; await wait(100); } return null; }
	document.querySelectorAll("#kind > button")[1].click();
	await wait();
	const b = Uint8Array.from(atob(`+jsString(loopWebM)+`), (c) => c.charCodeAt(0));
	const dt = new DataTransfer();
	dt.items.add(new File([b], "loop.webm", { type: "video/webm" }));
	document.body.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer: dt }));
	// On the OpenRouter key.
	(await until(() => document.querySelector('#bar [data-seg="pay"] [data-v="openrouter"]')))?.click();
	const link = await until(() => document.querySelector('#files [data-k="f-cut"] .link-t'));
	if (!link) return { link: false };
	link.click();
	await until(() => !document.querySelector("#cutter").hidden && document.querySelector("#cutter .timeline .win").style.width);
	await wait();
	const tl = document.querySelector("#cutter .timeline"), r = tl.getBoundingClientRect(), x = (el) => Math.round(el.getBoundingClientRect().left - r.left);
	const cv = [...tl.querySelectorAll("canvas")], ib = [...document.querySelectorAll("#cutter .transport > .ib")];
	return { dir: document.dir, line: getComputedStyle(tl).direction, first: x(cv[0]), last: x(cv.at(-1)), win: x(tl.querySelector(".win")),
	  back: ib[0].getAttribute("aria-label") === document.querySelector("#cutter .transport > .ib").getAttribute("aria-label") && x(ib[0]) < x(ib[2]) };`)
	if s["dir"] != "rtl" || s["line"] != "ltr" || s["first"] != float64(0) || s["last"].(float64) <= 0 || s["win"] != float64(0) || s["back"] != true {
		t.Errorf("the cutter right to left: %v", s)
	}
	noErrors(t, ctx)
}

// TestBrowserCutterTimes checks that the editor of a clip's part says its
// times with the same figures everywhere: on the Start and End buttons, in
// the part under the timeline, and in the composer once the part is taken.
func TestBrowserCutterTimes(t *testing.T) {
	functional(t)
	runs := &fakeRuns{}
	ts := fakeSite(t, runs.mount)
	ctx := browser(t, ts.URL, 390, 844, true)
	s := js[map[string]any](t, ctx, pageHelpers+`
	async function until(f, n = 60) { for (let i = 0; i < n; i++) { const v = f(); if (v) return v; await wait(100); } return null; }
	document.querySelectorAll("#kind > button")[1].click();
	await wait();
	const b = Uint8Array.from(atob(`+jsString(loopWebM)+`), (c) => c.charCodeAt(0));
	const dt = new DataTransfer();
	dt.items.add(new File([b], "loop.webm", { type: "video/webm" }));
	document.body.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer: dt }));
	(await until(() => document.querySelector('#bar [data-seg="pay"] [data-v="openrouter"]')))?.click();
	const link = await until(() => document.querySelector('#files [data-k="f-cut"] .link-t'));
	if (!link) return { link: false };
	link.click();
	await until(() => !document.querySelector("#cutter").hidden && document.querySelector("#cutter .timeline .win").style.width);
	await wait();
	// The end one frame back, where a tenth would round it.
	document.querySelector('#cutter .edges [data-v="end"]').click(); await wait(100);
	document.querySelectorAll("#cutter .transport > .ib")[0].click(); await wait(100);
	const edges = ["start", "end"].map((k) => document.querySelector('#cutter .edges [data-v="' + k + '"] small').textContent), read = document.querySelector("#cutter .readout").textContent;
	document.querySelector("#cutter .take").click();
	const taken = (await until(() => document.querySelector('#files [data-k="f-cut"]')?.textContent.match(/Part \S+ s/)?.[0])) || "";
	return { edges: edges.join(","), read, taken };`)
	if s["edges"] != "0.00 s,1.97 s" || s["read"] != "Part 0.00 s – 1.97 s · 1.97 s" || s["taken"] != "Part 0–1.97 s" {
		t.Errorf("the part's times: %v", s)
	}
	noErrors(t, ctx)
}

// TestBrowserClipReadLate checks a clip the browser reads slowly: it comes
// into the composer after the wait with no length, and when its length is
// read later the composer shows it and prices the run with it.
func TestBrowserClipReadLate(t *testing.T) {
	t.Parallel()
	runs := &fakeRuns{}
	ts := fakeSite(t, runs.mount)
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+`
	async function until(f, n = 60) { for (let i = 0; i < n; i++) { const v = f(); if (v) return v; await wait(100); } return null; }
	window.__quotes = [];
	const fetch0 = window.fetch;
	window.fetch = (u, o) => { if (String(u).endsWith("/api/quote")) __quotes.push(JSON.parse(o.body)); return fetch0(u, o); };
	const secsQuoted = () => { for (let i = __quotes.length - 1; i >= 0; i--) for (const it of __quotes[i].items) { const c = (it.files || []).find((f) => f.content_type?.startsWith("video/")); if (c && it.pay) return c.seconds; } return null; };
	document.querySelectorAll("#kind > button")[1].click();
	await wait();
	// The wait for the clip is short here, and the browser gets to the clip three seconds late:
	// long after the composer took it, well inside the half minute it may still be read.
	const st0 = window.setTimeout, mk = document.createElement.bind(document), src = Object.getOwnPropertyDescriptor(HTMLMediaElement.prototype, "src");
	window.setTimeout = (fn, ms, ...a) => st0(fn, ms === 8000 ? 150 : ms, ...a);
	let slow = true;
	document.createElement = (tag, o) => {
	  const el = mk(tag, o);
	  if (tag === "video" && slow) { slow = false; Object.defineProperty(el, "src", { configurable: true, get() { return src.get.call(el); }, set(x) { st0(() => src.set.call(el, x), 3000); } }); }
	  return el;
	};
	const b = Uint8Array.from(atob(`+jsString(loopWebM)+`), (c) => c.charCodeAt(0));
	const dt = new DataTransfer();
	dt.items.add(new File([b], "loop.webm", { type: "video/webm" }));
	document.body.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer: dt }));
	const tag = () => document.querySelector("#files .thumb.clip .tag")?.textContent ?? null;
	await until(() => tag() !== null);
	window.setTimeout = st0; document.createElement = mk;
	(await until(() => document.querySelector('#bar [data-seg="pay"] [data-v="openrouter"]')))?.click();
	await wait();
	const before = { tag: tag(), secs: secsQuoted() };
	await until(() => /2/.test(tag() || "") && secsQuoted() === 2, 60);
	return { before, after: { tag: tag(), secs: secsQuoted() }, poster: !!document.querySelector("#files .thumb.clip img") };`)
	before, _ := s["before"].(map[string]any)
	after, _ := s["after"].(map[string]any)
	if before["tag"] != "" || after["tag"] != "2 s" || after["secs"] != float64(2) || s["poster"] != true {
		t.Errorf("a clip read late: %v", s)
	}
	noErrors(t, ctx)
}

// TestBrowserAClipToEditRunsTheModelsEdit checks one model, one place
// (owner, 10 December 2026): Kling 4.0 is one row of the picker, and a clip
// attached to it as the one to edit goes to Kling 4.0 Video Edit, the same
// model at its edit endpoint, while a clip among the references stays a
// reference of Kling 4.0.
func TestBrowserAClipToEditRunsTheModelsEdit(t *testing.T) {
	functional(t)
	runs := &fakeRuns{}
	ts := fakeSiteWith(t, runs.mount, klingCurrent)
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+slotHelpers+`
	async function until(f, n = 60) { for (let i = 0; i < n; i++) { const v = f(); if (v) return v; await wait(100); } return null; }
	window.__quotes = [];
	const fetch0 = window.fetch;
	window.fetch = (u, o) => { if (String(u).endsWith("/api/quote")) __quotes.push(JSON.parse(o.body)); return fetch0(u, o); };
	const offer = () => own()?.offer || "";
	const clipFile = () => new File([Uint8Array.from(atob(`+jsString(loopWebM)+`), (c) => c.charCodeAt(0))], "loop.webm", { type: "video/webm" });
	document.querySelectorAll("#kind > button")[1].click();
	await wait();
	const out = {};
	document.querySelector("#how .mhead").click();
	await wait();
	out.rows = [...document.querySelectorAll("#pkrows .frow .nm")].map((x) => x.textContent).filter((x) => x.startsWith("Kling"));
	[...document.querySelectorAll("#pkrows .frow")].find((r) => r.querySelector(".nm").textContent === "Kling").querySelector(".fhit").click();
	await until(() => document.querySelector("#picker").hidden);
	await wait();
	// The row opens on 4.5, which takes no clip; 4.0 beside it does.
	[...document.querySelectorAll("#how [data-seg=var] > button")].find((b) => b.textContent.includes("4.0")).click();
	await wait();
	out.plain = offer();
	const dt = new DataTransfer();
	dt.items.add(clipFile());
	document.body.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer: dt }));
	out.edit = await until(() => (offer().includes("video-to-video") ? offer() : ""), 80);
	out.name = model();
	// Without the clip the run is Kling 4.0's again; its price was asked already, so it is not asked again.
	document.querySelector('#files .thumb .rm').click();
	await wait();
	await dropOn("ref", [clipFile()]);
	await wait();
	out.ref = offer();
	return out;`)
	want := map[string]any{
		"rows": []any{"Kling"}, "plain": "fal:kling/v4", "edit": "fal:kling/v4/video-to-video/edit",
		"name": "Kling 4.0", "ref": "fal:kling/v4",
	}
	for k, v := range want {
		if fmt.Sprint(s[k]) != fmt.Sprint(v) {
			t.Errorf("%s = %v, want %v (all: %v)", k, s[k], v, s)
		}
	}
	noErrors(t, ctx)
}

// TestBrowserAClipIsEditedOrExtended checks the choice a clip to work on
// brings where the model both edits and extends: Edit at first, then
// Extend; at the maker's own endpoints (HappyWan Edit and Extend on
// fal.ai), or as the task of the model's own offer (Gemini Omni on
// OpenRouter, given the task here). Kling 4.0 only edits, so it asks
// nothing; Grok's edit and extension are pills of its own row.
func TestBrowserAClipIsEditedOrExtended(t *testing.T) {
	functional(t)
	runs := &fakeRuns{}
	ts := fakeSiteWith(t, runs.mount, func(cat map[string]any) {
		klingCurrent(cat)
		for _, m := range cat["models"].([]any) {
			if m := m.(map[string]any); m["id"] == "google/gemini-omni-1.2-flash" {
				for _, of := range m["offers"].([]any) {
					if of := of.(map[string]any); of["provider"] == "openrouter" {
						of["params"].(map[string]any)["task"] = map[string]any{"type": "enum", "values": []any{"generate", "edit", "extend"}}
					}
				}
			}
		}
	})
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+slotHelpers+`
	async function until(f, n = 60) { for (let i = 0; i < n; i++) { const v = f(); if (v) return v; await wait(100); } return null; }
	window.__quotes = [];
	const fetch0 = window.fetch;
	window.fetch = (u, o) => { if (String(u).endsWith("/api/quote")) __quotes.push(JSON.parse(o.body)); return fetch0(u, o); };
	const ran = () => { const it = own(); return it ? it.offer + (it.settings?.task ? " task=" + it.settings.task : "") : ""; };
	const modes = () => [...(document.querySelector('#how [data-seg="set-clip_mode"]')?.querySelectorAll(":scope > button") || [])].map((b) => b.textContent.trim() + (b.getAttribute("aria-checked") === "true" ? "*" : "")).join(",");
	const clipFile = () => new File([Uint8Array.from(atob(`+jsString(loopWebM)+`), (c) => c.charCodeAt(0))], "loop.webm", { type: "video/webm" });
	async function choose(row, pill) {
	  document.querySelector("#how .mhead").click();
	  await wait();
	  const r = [...document.querySelectorAll("#pkrows .frow")].find((x) => x.querySelector(".nm").textContent === row);
	  (pill ? [...r.querySelectorAll(".pill")].find((b) => b.textContent.trim() === pill) : r.querySelector(".fhit")).click();
	  await until(() => document.querySelector("#picker").hidden);
	  await wait();
	}
	async function pay(p) { document.querySelector('#bar [data-seg="pay"] [data-v="' + p + '"]')?.click(); await wait(); }
	async function mode(k) { [...document.querySelectorAll('#how [data-seg="set-clip_mode"] button')].find((b) => b.dataset.v === k)?.click(); await wait(); }
	document.querySelectorAll("#kind > button")[1].click();
	await wait();
	const out = {};
	// The endpoints that edit or extend are not rows of the picker.
	document.querySelector("#how .mhead").click();
	await wait();
	out.rows = [...document.querySelectorAll("#pkrows .frow .nm")].map((x) => x.textContent).filter((x) => ["HappyWan Edit", "HappyWan Extend", "Hailuo H3 Max Extend", "Kling 4.0 Video Edit", "Kling 4.0 Flash Video Edit"].includes(x)).join(",");
	document.querySelector("#picker [data-close]").click();
	await wait();
	await choose("HappyWan");
	const dt = new DataTransfer();
	dt.items.add(clipFile());
	document.body.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer: dt }));
	await until(() => document.querySelector('#files .thumb'));
	await pay("fal");
	out.hwModes = modes(); out.hwEdit = ran();
	await mode("extend");
	out.hwExtend = ran(); out.hwModes2 = modes();
	// Grok's edit and extension are tools of its row: no pills in the list,
	// switches in the composer's card, and no choice of modes.
	document.querySelector("#how .mhead").click();
	await wait();
	out.grokPills = [...([...document.querySelectorAll("#pkrows .frow")].find((x) => x.querySelector(".nm").textContent === "Grok Imagine Video")?.querySelectorAll(".pill") || [])].map((b) => b.textContent.trim()).join(",");
	document.querySelector("#picker [data-close]").click();
	await wait();
	await choose("Grok Imagine Video");
	await pay("xai");
	out.grokEdit = ran(); out.grokModes = modes();
	out.grokWork = [...document.querySelectorAll("#how .swrow")].map((b) => b.getAttribute("aria-label")).join(",");
	document.querySelector('#how [data-k="sw-extend"]')?.click();
	await wait();
	out.grokExtend = ran();
	await choose("Gemini Omni");
	await pay("openrouter");
	// The choice of Extend made on HappyWan stays.
	out.omniModes = modes();
	out.omniExtend = ran(); out.omniLength = String(own()?.settings?.duration ?? "none");
	await mode("edit");
	out.omniEdit = ran();
	await pay("gemini");
	out.omniGemini = ran(); out.omniGeminiModes = modes();
	await choose("Kling");
	out.kling = ran(); out.klingModes = modes();
	return out;`)
	want := map[string]string{
		"rows": "", "hwModes": "Edit*,Extend", "hwEdit": "fal:alibaba/happy-wan-edit", "hwExtend": "fal:alibaba/happy-wan-extend", "hwModes2": "Edit,Extend*",
		"grokPills": "", "grokModes": "", "grokWork": "Edit,Extend",
		"grokExtend": "xai:grok-imagine-video/extensions", "grokEdit": "xai:grok-imagine-video/edits",
		"omniEdit": "openrouter:google/gemini-omni-1.2-flash task=edit", "omniModes": "Edit,Extend*",
		"omniExtend": "openrouter:google/gemini-omni-1.2-flash task=extend",
		// Through AI Studio Omni edits the clip as it always has, and asks nothing.
		"omniGemini": "gemini:gemini-omni-1.2-flash", "omniGeminiModes": "",
		"kling": "fal:kling/v4/video-to-video/edit", "klingModes": "",
	}
	for k, v := range want {
		if fmt.Sprint(s[k]) != v {
			t.Errorf("%s = %v, want %v (all: %v)", k, s[k], v, s)
		}
	}
	// OpenRouter's Omni takes an attached clip with a task only with the length it adds.
	if s["omniLength"] == "none" {
		t.Errorf("Omni extends a clip on OpenRouter with no length: %v", s)
	}
	noErrors(t, ctx)
}

// TestBrowserHDRWaitsFor1080p checks that Kling 4.0's HDR, which goes at
// 1080p and 4K only, is in sight at 720p, off, not to be pressed, and says
// where it goes, and that the run asks for none.
func TestBrowserHDRWaitsFor1080p(t *testing.T) {
	functional(t)
	runs := &fakeRuns{}
	ts := fakeSiteWith(t, runs.mount, klingCurrent)
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+slotHelpers+`
	async function until(f, n = 60) { for (let i = 0; i < n; i++) { const v = f(); if (v) return v; await wait(100); } return null; }
	window.__quotes = [];
	const fetch0 = window.fetch;
	window.fetch = (u, o) => { if (String(u).endsWith("/api/quote")) __quotes.push(JSON.parse(o.body)); return fetch0(u, o); };
	document.querySelectorAll("#kind > button")[1].click();
	await wait();
	document.querySelector("#how .mhead").click();
	await wait();
	[...document.querySelectorAll("#pkrows .frow")].find((x) => x.querySelector(".nm").textContent === "Kling").querySelector(".fhit").click();
	await until(() => document.querySelector("#picker").hidden);
	await wait();
	// The row opens on 4.5, which has no HDR; 4.0 beside it has.
	[...document.querySelectorAll("#how [data-seg=var] > button")].find((b) => b.textContent.includes("4.0")).click();
	await wait();
	const hdr = document.querySelector('#how .tog[aria-label="HDR"]');
	return { model: model(), run: own()?.settings?.resolution + " " + (own()?.settings?.hdr ?? "none"),
	  shown: !!hdr, disabled: !!hdr?.disabled, on: hdr?.getAttribute("aria-checked") ?? "", says: hdr?.querySelector("small")?.textContent ?? "" };`)
	want := map[string]any{"model": "Kling 4.0", "run": "720p none", "shown": true, "disabled": true, "on": "false", "says": "HDR only with 1080p and 4K"}
	for k, v := range want {
		if s[k] != v {
			t.Errorf("%s = %v, want %v (all: %v)", k, s[k], v, s)
		}
	}
	noErrors(t, ctx)
}

// TestBrowserClipToolPricedPerSecond checks a tool that keeps the length of
// the clip it works on: before a clip is attached, its price is that of ten
// seconds of 720p divided by ten and read per second, in the composer's
// variants and in the picker's row of a tool alone; with a clip, the price is
// of that clip.
func TestBrowserClipToolPricedPerSecond(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	// The picker's prices are asked for while the page is idle after it loads: the quotes are
	// collected from the first line of the page.
	ctx := browserInit(t, ts.URL, 1440, 900, false, `
	window.__quotes = [];
	const quoteFetch = window.fetch;
	window.fetch = (u, o) => { if (String(u).endsWith("/api/quote")) { __quotes.push(...JSON.parse(o.body).items); window.__quoteLang = o.headers["Accept-Language"]; } return quoteFetch(u, o); };`)
	s := js[map[string]any](t, ctx, pageHelpers+slotHelpers+`
	async function until(f, n = 60) { for (let i = 0; i < n; i++) { const v = f(); if (v) return v; await wait(100); } return null; }
	const clipFile = () => new File([Uint8Array.from(atob(`+jsString(loopWebM)+`), (c) => c.charCodeAt(0))], "loop.webm", { type: "video/webm" });
	const vars = () => Object.fromEntries([...document.querySelectorAll('#how .swrow')].map((b) => [b.getAttribute("aria-label"), (b.querySelector(".swp") || b.querySelector("small")).textContent.trim()]).concat([["3.1", document.querySelector("#how [data-seg=var]") ? "a choice of one" : ""]]));
	document.querySelectorAll("#kind > button")[1].click();
	await wait();
	const out = {};
	document.querySelector("#how .mhead").click();
	await until(() => /\d/.test([...document.querySelectorAll("#pkrows .frow")].find((x) => x.querySelector(".nm").textContent === "Topaz Upscale Video")?.querySelector(".fprice b")?.textContent || ""));
	const topaz = [...document.querySelectorAll("#pkrows .frow")].find((x) => x.querySelector(".nm").textContent === "Topaz Upscale Video");
	const line = (n) => { const r = [...document.querySelectorAll("#pkrows .frow")].find((x) => x.querySelector(".nm").textContent === n); return r ? [...r.querySelectorAll(".fprice b, .fprice small")].map((x) => x.textContent.trim()).join(" | ") : "no row"; };
	await until(() => /\d/.test(line("OmniHuman v2")));
	out.omni = line("OmniHuman v2"); out.aleph = line("Aleph 2.0"); out.lang = [window.__quoteLang, document.documentElement.lang].join();
	const order = [...document.querySelectorAll("#pkrows .frow .nm")].map((x) => x.textContent);
	out.after_seedance = order.indexOf("OmniHuman v2") === order.indexOf("Seedance") + 1;
	out.topaz = topaz ? [...topaz.querySelectorAll(".fprice b, .fprice small")].map((x) => x.textContent.trim()).join(" | ") : "no row";
	[...document.querySelectorAll("#pkrows .frow")].find((x) => x.querySelector(".nm").textContent === "FLUX Video").querySelector(".fhit").click();
	await until(() => document.querySelector("#picker").hidden);
	await until(() => /\d/.test(vars().Upscale || ""));
	out.before = vars();
	out.sample = __quotes.filter((it) => it.offer.endsWith("flux-video-upscale")).map((it) => JSON.stringify(it.files)).pop() || "";
	const dt = new DataTransfer();
	dt.items.add(clipFile());
	document.body.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer: dt }));
	await until(() => document.querySelector("#files .thumb"));
	await until(() => /\d$/.test(vars().Upscale || ""));
	out.after = vars();
	return out;`)
	before, _ := s["before"].(map[string]any)
	after, _ := s["after"].(map[string]any)
	perS := regexp.MustCompile(`^≈ \$0\.0\d+/s$`)
	if e, _ := before["Upscale"].(string); !perS.MatchString(e) {
		t.Errorf("FLUX Video Upscale before a clip = %q, want a price per second; all %v", e, before)
	}
	if v, _ := before["3.1"].(string); v != "" {
		t.Error("FLUX Video has one version, and the card offers it as a choice")
	}
	if got := s["sample"]; got != `[{"content_type":"video/mp4","seconds":10,"width":1280,"height":720,"fps":24}]` {
		t.Errorf("Upscale was priced with %v, want ten seconds of 720p", got)
	}
	if got, _ := s["topaz"].(string); !regexp.MustCompile(`^≈ \$0\.0\d+ \| per second$`).MatchString(got) {
		t.Errorf("the Topaz row = %q, want its price per second, said once", got)
	}
	// A photo that speaks is as long as its sound, and comes after the maker's models that start from words.
	if got, _ := s["omni"].(string); !regexp.MustCompile(`\d \| per second$`).MatchString(got) {
		t.Errorf("the OmniHuman row = %q, want its price per second", got)
	}
	if got, _ := s["aleph"].(string); !regexp.MustCompile(`\d \| per second$`).MatchString(got) {
		t.Errorf("the Aleph row = %q, want its price per second", got)
	}
	if s["lang"] != "en,en" {
		t.Errorf("the quotes asked for, and the page: %v, want the page's language", s["lang"])
	}
	if s["after_seedance"] != true {
		t.Error("OmniHuman v2 is not under Seedance")
	}
	if e, _ := after["Upscale"].(string); e == "" || strings.HasSuffix(e, "/s") {
		t.Errorf("FLUX Video Upscale with a clip = %q, want the clip's price; all %v", e, after)
	}
	noErrors(t, ctx)
}

// TestBrowserToolsOfAModel checks where a maker's tools stand. A tool of one
// very model is a switch of that model: on, the run goes to the tool, with the
// model's version still chosen, one switch at a time; off, back to the model. A
// tool of no version its maker names is a switch too: while it is on no
// version is chosen, and off it goes back to the one it was turned on from.
// The picker has a row for neither, finds the model by the tool's
// name, and keeps the tools of no model at the end, with what they do.
func TestBrowserToolsOfAModel(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+slotHelpers+`
	async function until(f, n = 60) { for (let i = 0; i < n; i++) { const v = f(); if (v) return v; await wait(100); } return null; }
	const rows = () => [...document.querySelectorAll("#pkrows .frow")], nm = (r) => r.querySelector(".nm").textContent;
	const open = async () => { document.querySelector("#how .mhead").click(); await wait(); };
	const choose = async (n) => { await open(); rows().find((r) => nm(r) === n).querySelector(".fhit").click(); await until(() => document.querySelector("#picker").hidden); await wait(); };
	const name = () => document.querySelector("#how .mname").textContent;
	const togs = () => [...document.querySelectorAll('#how .mcard .swrow')];
	const state = () => togs().map((b) => b.getAttribute("aria-label") + (b.getAttribute("aria-checked") === "true" ? "*" : "") + (b.disabled ? "!" + b.querySelector("small").textContent : "")).join(", ");
	const flip = async (n) => { togs().find((b) => b.getAttribute("aria-label") === n).click(); await wait(); };
	const seg = (k) => [...document.querySelectorAll('#how [data-seg="' + k + '"] > button')].map((b) => b.querySelector("bdi").textContent + (b.getAttribute("aria-checked") === "true" ? "*" : "")).join(", ");
	const out = {};
	await open();
	out.names = rows().map(nm).filter((x) => /Nano|Krea 3|K3|Layerize|Recraft|Upscale|RMBG/.test(x)).join(", ");
	out.last = [...document.querySelectorAll("#pkrows .ghead")].at(-1).textContent;
	out.topaz = rows().find((r) => nm(r) === "Topaz Upscale Image").querySelector(".fsub").textContent;
	const q = document.querySelector("#pksearch");
	q.value = "layers"; q.dispatchEvent(new Event("input", { bubbles: true }));
	await wait();
	out.found = rows().map(nm).join(", ");
	document.querySelector("#picker [data-close]").click();
	await wait();
	await choose("Nano Banana");
	out.off = [name(), state()].join(" | ");
	await flip("Upscale");
	out.up = [name(), state()].join(" | ");
	await flip("Layered SVG");
	out.svg = [name(), state()].join(" | ");
	await flip("Layered SVG");
	out.back = [name(), state()].join(" | ");
	await flip("Upscale");
	await open();
	out.row = rows().filter((r) => r.getAttribute("aria-current") === "true").map(nm).join(", ");
	// The row is the model itself: pressed, the switch goes off.
	document.querySelector("#pkrows .frow[aria-current='true'] .fhit").click();
	await wait();
	out.again = [name(), state()].join(" | ");
	// A photo: Upscale takes one, the SVG none and says so. Krea 3 edits it, with no switch.
	const photo = async () => { const c = document.createElement("canvas"); c.width = 400; c.height = 300; c.getContext("2d").fillRect(0, 0, 400, 300);
	  const dt = new DataTransfer(); dt.items.add(new File([await new Promise((r) => c.toBlob(r))], "a.png", { type: "image/png" }));
	  document.body.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer: dt })); await until(() => document.querySelector("#files .thumb")); await wait(); };
	await photo();
	out.photo = state();
	await choose("Krea 3");
	const pays = () => document.querySelectorAll('#bar [data-seg="pay"] > button').length;
	out.krea = [name(), state(), pays()].join(" | ");
	document.querySelector("#files .thumb button").click();
	await wait();
	out.words = [name(), state(), pays()].join(" | ");
	await choose("Seedream");
	out.seedream = [seg("var"), state()].join(" | ");
	await flip("Split into layers");
	out.layers = [seg("var"), state()].join(" | ");
	return out;`)
	for k, want := range map[string]string{
		"names":    "Nano Banana, Krea 3, Recraft, Bria Upscale Exact, RMBG 3.0, Recraft Remove Background, Recraft Vectorize Pro, Topaz Upscale Image",
		"last":     "Photo tools",
		"topaz":    "Enlarges an image of yours up to 4 times without redrawing it",
		"found":    "Seedream, Nano Banana",
		"off":      "Nano Banana 3 | Layered SVG, Upscale",
		"up":       "Nano Banana 3 Upscale | Layered SVG, Upscale*",
		"svg":      "Nano Banana 3 SVG | Layered SVG*, Upscale",
		"back":     "Nano Banana 3 | Layered SVG, Upscale",
		"row":      "Nano Banana",
		"again":    "Nano Banana 3 | Layered SVG, Upscale",
		"photo":    "Layered SVG!Takes no photos, Upscale",
		"krea":     "Krea 3 |  | 2",
		"words":    "Krea 3 |  | 0",
		"seedream": " | Split into layers",
		"layers":   " | Split into layers*",
	} {
		if s[k] != want {
			t.Errorf("%s = %q, want %q", k, s[k], want)
		}
	}
	noErrors(t, ctx)
}

// TestBrowserToolsOfAVideoModel checks the same of the video models, whose tools
// work on a clip.
func TestBrowserToolsOfAVideoModel(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+slotHelpers+`
	async function until(f, n = 60) { for (let i = 0; i < n; i++) { const v = f(); if (v) return v; await wait(100); } return null; }
	const rows = () => [...document.querySelectorAll("#pkrows .frow")], nm = (r) => r.querySelector(".nm").textContent;
	const open = async () => { document.querySelector("#how .mhead").click(); await wait(); };
	const choose = async (n) => { await open(); rows().find((r) => nm(r) === n).querySelector(".fhit").click(); await until(() => document.querySelector("#picker").hidden); await wait(); };
	const name = () => document.querySelector("#how .mname").textContent;
	const togs = () => [...document.querySelectorAll('#how .mcard .swrow')];
	const state = () => togs().map((b) => b.getAttribute("aria-label") + (b.getAttribute("aria-checked") === "true" ? "*" : "") + (b.disabled ? "!" + b.querySelector("small").textContent : "")).join(", ");
	const flip = async (n) => { togs().find((b) => b.getAttribute("aria-label") === n).click(); await wait(); };
	const seg = (k) => [...document.querySelectorAll('#how [data-seg="' + k + '"] > button')].map((b) => b.querySelector("bdi").textContent + (b.getAttribute("aria-checked") === "true" ? "*" : "")).join(", ");
	const out = {};
	document.querySelectorAll("#kind > button")[1].click();
	await wait();
	await open();
	const clipHead = [...document.querySelectorAll("#pkrows .ghead")].at(-1);
	const clipTools = rows().filter((r) => clipHead.compareDocumentPosition(r) & Node.DOCUMENT_POSITION_FOLLOWING);
	out.clipTools = [clipHead.textContent, ...clipTools.map(nm).sort()].join(", ");
	out.aleph = clipTools.find((r) => nm(r) === "Aleph 2.0")?.querySelector(".fsub").textContent || "not among the clip tools";
	document.querySelector("#picker [data-close]").click();
	await wait();
	await choose("LTX");
	out.ltx = [name(), seg("var"), state()].join(" | ");
	[...document.querySelectorAll('#how [data-seg="var"] > button')][1].click();
	await wait();
	await flip("Upscale");
	out.ltxUp = [name(), seg("var"), state()].join(" | ");
	await flip("Upscale");
	out.ltxOff = [name(), seg("var")].join(" | ");
	return out;`)
	for k, want := range map[string]string{
		"clipTools": "Clip tools, Aleph 2.0, Descript Lip Sync v2.5, Recast Pro, Seed Audio 1.5 Video Translation, Topaz Bit Depth, Topaz Upscale Video, VEED Reframe",
		"aleph":     "Changes a clip of yours of 2 to 30 s as you describe",
		"ltx":       "LTX 2.5 Pro | 2.5 Pro*, 2.5 Fast | Edit, Reframe, Render a layout, Upscale",
		"ltxUp":     "LTX 2.5 Upscale | 2.5 Pro, 2.5 Fast | Edit, Reframe, Render a layout, Upscale*",
		"ltxOff":    "LTX 2.5 Fast | 2.5 Pro, 2.5 Fast*",
	} {
		if s[k] != want {
			t.Errorf("%s = %q, want %q", k, s[k], want)
		}
	}
	noErrors(t, ctx)
}

// TestBrowserNothingToChoose checks what a video model's form says where
// there is little to set: a length that is always the same is on the card
// and not a setting, an upscale of three factors is a slider as a resolution
// is, and a tool of a clip asks for a clip, not for a photo that speaks.
func TestBrowserNothingToChoose(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+slotHelpers+`
	async function until(f, n = 60) { for (let i = 0; i < n; i++) { const v = f(); if (v) return v; await wait(100); } return null; }
	async function choose(row) {
	  document.querySelector("#how .mhead").click();
	  await wait();
	  [...document.querySelectorAll("#pkrows .frow")].find((x) => x.querySelector(".nm").textContent === row).querySelector(".fhit").click();
	  await until(() => document.querySelector("#picker").hidden);
	  await wait();
	}
	const hint = () => document.querySelector('#files [data-k="f-hint"]')?.textContent || "";
	document.querySelectorAll("#kind > button")[1].click();
	await wait();
	const out = {};
	await choose("Kandinsky 6.0 Pro");
	out.length = [...document.querySelectorAll("#how .sec")].some((x) => x.textContent.includes("Length"));
	out.card = document.querySelector("#how .mhead").textContent;
	document.querySelector('#how [data-k="sw-upscale"]').click();
	await wait();
	out.sr = hint();
	out.ticks = [...document.querySelectorAll("#how .steps .ticks > button > span:first-child")].map((x) => x.textContent).join(",");
	const r = document.querySelector("#how .steps input");
	if (r) { r.value = 2; r.dispatchEvent(new Event("input", { bubbles: true })); r.dispatchEvent(new Event("change", { bubbles: true })); await wait(); }
	out.on = document.querySelector("#how .steps .ticks > button.on > span")?.textContent || "";
	await choose("Hailuo");
	[...document.querySelectorAll("#how [data-seg='var'] > button")].find((b) => b.querySelector("bdi").textContent === "H3 Max").click();
	await wait();
	document.querySelector('#how .swrow[aria-label="Relight"]').click();
	await wait();
	out.relight = hint();
	return out;`)
	if card, _ := s["card"].(string); s["length"] != false || !strings.Contains(card, "5 s") {
		t.Errorf("Kandinsky 6.0 Pro: a length setting %v, card %q; want its 5 s on the card only", s["length"], card)
	}
	if s["sr"] != "Add a clip to work on." || s["relight"] != "Add a clip to work on and a photo to go by." {
		t.Errorf("the hints = %q and %q", s["sr"], s["relight"])
	}
	if s["ticks"] != "×2,×2.25,×4" || s["on"] != "×4" {
		t.Errorf("the upscale's slider = %q, moved to its end %q", s["ticks"], s["on"])
	}
	noErrors(t, ctx)
}

// TestBrowserPhotoToolWithAHint checks a tool that works on a photo and takes
// words only as a hint (RMBG 3.0): the photo is asked for first, and the
// prompt under it says what it is for and that it may stay empty.
func TestBrowserPhotoToolWithAHint(t *testing.T) {
	functional(t)
	ts := fakeSite(t, nil)
	ctx := browser(t, ts.URL, 1440, 900, false)
	got := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+`
	const state = () => ({ first: document.querySelector("#files").nextElementSibling?.id === "pwrap", says: document.querySelector("#prompt").placeholder, hint: document.querySelector("#files .fhint")?.textContent || "" });
	await chooseFam("RMBG 3.0");
	const tool = state();
	await chooseFam("FLUX");
	return { tool, model: state() };`)
	if s := fmt.Sprint(got["tool"]); s != "map[first:true hint:Add a photo to work on. says:What to keep or remove (optional)]" {
		t.Errorf("RMBG 3.0 asks: %s", s)
	}
	if m := got["model"].(map[string]any); m["first"] != false || m["says"] != "Describe the image" {
		t.Errorf("FLUX asks: %v", m)
	}
	noErrors(t, ctx)
}

// TestBrowserRareTools checks the fold of the tools few need, Nano Banana 3's
// cutouts, layers and maps (owner, 14 December 2026): shut at first, one that
// is on stays in its place while the fold is open and in sight once it is shut.
func TestBrowserRareTools(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	ctx := browser(t, ts.URL, 1440, 900, false)
	s := js[map[string]any](t, ctx, pageHelpers+slotHelpers+`
	document.querySelector("#how .mhead").click(); await wait();
	[...document.querySelectorAll("#pkrows .frow")].find((r) => r.querySelector(".nm").textContent === "Nano Banana").querySelector(".fhit").click(); await wait();
	const togs = () => [...document.querySelectorAll("#how .mcard .swrow")], more = () => document.querySelector('#how [data-k="sw-more"]');
	const state = () => document.querySelector("#how .mname").textContent + " | " + more().getAttribute("aria-expanded") + " | " +
	  togs().map((b) => b.getAttribute("aria-label") + (b.getAttribute("aria-checked") === "true" ? "*" : "")).join(", ");
	const out = { shut: state() };
	more().click(); await wait();
	out.open = state();
	togs().at(-1).click(); await wait();
	out.on = state() + " | " + !!document.querySelector('#how [data-k*="map_kind"]');
	more().click(); await wait();
	out.kept = state();
	return out;`)
	for k, want := range map[string]string{
		"shut": "Nano Banana 3 | false | Layered SVG, Upscale",
		"open": "Nano Banana 3 | true | Layered SVG, Upscale, Cut out objects, Split into layers, Depth or object map",
		"on":   "Nano Banana 3 Maps | true | Layered SVG, Upscale, Cut out objects, Split into layers, Depth or object map* | true",
		"kept": "Nano Banana 3 Maps | false | Depth or object map*, Layered SVG, Upscale",
	} {
		if s[k] != want {
			t.Errorf("%s = %q, want %q", k, s[k], want)
		}
	}
	noErrors(t, ctx)
}

// TestBrowserAClipPicksItsProvider checks that framy finds the provider that
// takes what is attached (owner, 18 December 2026): Nano Banana 3 reads a clip
// at Google and fal.ai and not at OpenRouter, so a clip moves the run there
// while it is attached, OpenRouter is turned off and says who takes it, and
// with no key there the composer offers to connect one. A clip on Seedance
// 2.6 is edited at fal.ai, and on OpenRouter, once pressed, is a reference:
// the run is always at the provider shown.
func TestBrowserAClipPicksItsProvider(t *testing.T) {
	functional(t)
	helpers := `
	async function until(f, n = 60) { for (let i = 0; i < n; i++) { const v = f(); if (v) return v; await wait(100); } return null; }
	window.__quotes = [];
	const fetch0 = window.fetch;
	window.fetch = (u, o) => { if (String(u).endsWith("/api/quote")) __quotes.push(JSON.parse(o.body)); return fetch0(u, o); };
	const clipFile = () => new File([Uint8Array.from(atob(` + jsString(loopWebM) + `), (c) => c.charCodeAt(0))], "loop.webm", { type: "video/webm" });
	async function choose(row, pill) {
	  document.querySelector("#how .mhead").click();
	  await wait();
	  const r = [...document.querySelectorAll("#pkrows .frow")].find((x) => x.querySelector(".nm").textContent === row);
	  (pill ? [...r.querySelectorAll(".pill")].find((b) => b.textContent.trim() === pill) : r.querySelector(".fhit")).click();
	  await until(() => document.querySelector("#picker").hidden);
	  await wait();
	}
	const payBtn = (p) => document.querySelector('#bar [data-seg="pay"] [data-v="' + p + '"]');
	const paid = () => document.querySelector('#bar [data-seg="pay"] [aria-checked="true"]')?.dataset.v;
	async function attach() {
	  const dt = new DataTransfer();
	  dt.items.add(clipFile());
	  document.body.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer: dt }));
	  await until(() => document.querySelector("#files .thumb"));
	  await wait();
	}
	const kind = () => document.querySelector('#kind [aria-checked="true"]').dataset.v;
	const hint = () => document.querySelector('#files [data-k="f-hint"]')?.textContent || "";
	const out = {};
	`
	for _, c := range []struct {
		name string
		also []string
		js   string
		want map[string]any
	}{
		{"a key that takes it", []string{"gemini"}, `
	await choose("Nano Banana");
	payBtn("openrouter").click(); await wait();
	out.before = paid();
	await attach();
	out.kind = kind(); out.with = paid(); out.offer = own()?.offer; out.files = own()?.files?.length;
	out.off = payBtn("openrouter").disabled; out.says = payBtn("openrouter").title; out.hint = hint().includes("through");
	document.querySelector("#files .thumb .rm").click(); await wait();
	out.after = paid(); out.back = payBtn("openrouter").disabled;`,
			map[string]any{"before": "openrouter", "kind": "image", "with": "gemini", "offer": "gemini:gemini-nano-banana-3", "files": float64(1),
				"off": true, "says": "With these files the model runs through AI Studio or fal.ai.", "hint": false, "after": "openrouter", "back": false}},
		{"no key that takes it", nil, `
	await choose("Nano Banana");
	await attach();
	out.kind = kind(); out.with = paid(); out.offer = own()?.offer; out.files = own()?.files?.length || 0; out.hint = hint();
	document.querySelector('#files [data-k="f-hint"] button').click(); await wait();
	out.prefs = !document.querySelector("#prefs").hidden;`,
			map[string]any{"kind": "image", "with": "openrouter", "offer": "openrouter:google/gemini-nano-banana-3", "files": float64(0),
				"hint": "With these files the model runs through AI Studio or fal.ai. Connect AI Studio", "prefs": true}},
		{"an edit at the maker's endpoint", []string{"fal"}, `
	document.querySelectorAll("#kind > button")[1].click(); await wait();
	await choose("Seedance", "2.6");
	await attach();
	out.with = paid(); out.offer = own()?.offer;
	payBtn("openrouter").click(); await wait();
	out.pressed = paid(); out.ref = own()?.offer;`,
			map[string]any{"with": "fal", "offer": "fal:bytedance/seedance-2.6/edit", "pressed": "openrouter", "ref": "openrouter:bytedance/seedance-2.6"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			runs := &fakeRuns{also: c.also}
			ts := fakeSite(t, runs.mount)
			ctx := browser(t, ts.URL, 1440, 900, false)
			got := js[map[string]any](t, ctx, pageHelpers+slotHelpers+helpers+c.js+"\nreturn out;")
			for k, v := range c.want {
				if got[k] != v {
					t.Errorf("%s = %v, want %v (all: %v)", k, got[k], v, got)
				}
			}
			noErrors(t, ctx)
		})
	}
}
