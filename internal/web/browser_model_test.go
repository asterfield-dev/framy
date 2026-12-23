// SPDX-License-Identifier: Apache-2.0

//go:build browser

package web

import (
	"context"
	"fmt"
	"net/http"
	neturl "net/url"
	"sync/atomic"
	"testing"
)

// modelLook is what a link to a model changes, and what it leaves: the kind,
// the model on the composer's card, the address, the words, the photos, what
// the composer says of them, and the button.
const modelLook = `
const look = () => ({ kind: document.querySelector("#kind > button[aria-checked=true]")?.dataset.v || "",
  head: document.querySelector("#how .mname")?.textContent || "", at: location.pathname + location.search + location.hash,
  prompt: document.querySelector("#prompt").value, toast: document.querySelector(".toast")?.textContent || "",
  thumbs: [...document.querySelectorAll("#files .thumb img")].filter((i) => i.complete && i.naturalWidth > 0).length,
  files: document.querySelector("#files").textContent, go: document.querySelector("#go").textContent + "|" + document.querySelector("#go").disabled });
const photo = async (name) => {
  const cv = document.createElement("canvas"); cv.width = 64; cv.height = 36;
  cv.getContext("2d").fillRect(0, 0, 64, 36);
  const png = await new Promise((r) => cv.toBlob(r, "image/png"));
  const dt = new DataTransfer(); dt.items.add(new File([png], name, { type: "image/png" }));
  const inp = document.querySelector("#file"); inp.files = dt.files; inp.dispatchEvent(new Event("change", { bubbles: true }));
  await shown();
};
// A photo's picture is decoded in its own time, later on a busy machine.
const shown = async () => { for (let i = 0; i < 60 && !look().thumbs; i++) await sleep(50); await wait(); };
const say = async (words) => { const p = document.querySelector("#prompt"); p.value = words; p.dispatchEvent(new Event("input")); await wait(); };
`

func modelLink(id string) string { return "/?model=" + neturl.QueryEscape(id) }

// openAt loads another address of the site in the same tab and says how the
// composer looks there.
func openAt(t *testing.T, ctx context.Context, address string) map[string]any {
	t.Helper()
	js[bool](t, ctx, leave+`location.assign(`+jsString(address)+`); return true;`)
	reloaded(t, ctx)
	return js[map[string]any](t, ctx, pageHelpers+modelLook+`await wait(); return look();`)
}

// TestBrowserModelLink opens framy signed out by links to a model,
// /?model=<id of the catalog>: the kind and the model of the link, as the
// picker chooses them, and an address without it. An id the page does not
// offer leaves the page as it opens without one, and says nothing.
func TestBrowserModelLink(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	ctx := browser(t, ts.URL, 1440, 900, false)
	plain := js[map[string]any](t, ctx, pageHelpers+modelLook+`await wait(); return look();`)
	for _, c := range []struct{ name, query, kind, head, at string }{
		{"image", "?model=google%2Fgemini-nano-banana-3", "image", "Nano Banana 3", "/"},
		{"video", "?model=bytedance%2Fseedance-2.6", "video", "Seedance 2.6", "/"},
		{"speech", "?model=elevenlabs%2Feleven-v4", "speech", "Eleven v4", "/"},
		{"a slash as it is", "?model=bytedance/seedance-2.6-flash", "video", "Seedance 2.6 Flash", "/"},
		{"older version", "?model=google%2Fgemini-nano-banana-2.1", "image", "Nano Banana 2.1", "/"},
		{"older version of a video", "?model=bytedance%2Fseedance-2.0", "video", "Seedance 2.0", "/"},
		{"tool of a model", "?model=google%2Fgemini-nano-banana-3-upscale", "image", "Nano Banana 3 Upscale", "/"},
		{"tool of no model", "?model=topaz%2Fupscale-image", "image", "Topaz Upscale Image", "/"},
		{"fast mode", "?model=alibaba%2Fhappywan-prime", "video", "HappyWan", "/"},
		{"fast mode of an edit", "?model=alibaba%2Fhappywan-edit-prime", "video", "HappyWan", "/"},
		{"edit of photos", "?model=krea%2Fk3-edit", "image", "Krea 3", "/"},
		{"the rest of the address", "?utm=ranky&model=bytedance%2Fseedance-2.6#top", "video", "Seedance 2.6", "/?utm=ranky#top"},
		{"unknown", "?model=nobody%2Fnothing-1", "", "", "/"},
		{"empty", "?model=", "", "", "/"},
		{"a name of JavaScript's own", "?model=__proto__", "", "", "/"},
		{"a model only a Pro key of ElevenLabs shows", "?model=creatify%2Faurora-2", "", "", "/"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.head == "" {
				c.kind, c.head = fmt.Sprint(plain["kind"]), fmt.Sprint(plain["head"])
			}
			got := openAt(t, ctx, ts.URL+"/"+c.query)
			if got["kind"] != c.kind || got["head"] != c.head || got["at"] != c.at || got["toast"] != "" || got["prompt"] != "" {
				t.Errorf("%s: %v, want %s, %s at %s", c.query, got, c.kind, c.head, c.at)
			}
			noErrors(t, ctx)
		})
	}
	// Gone from the address, the model is of that one visit.
	if got := openAt(t, ctx, ts.URL+"/"); got["head"] != plain["head"] || got["kind"] != plain["kind"] {
		t.Errorf("the page after a link = %v, want %v", got, plain)
	}
}

// TestBrowserModelLinkFirstPaint checks that the composer is drawn once, on
// the model of the link: no other model stands there first, on a phone too.
func TestBrowserModelLinkFirstPaint(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	const names = `
	window.__names = [];
	const note = () => { for (const el of document.querySelectorAll("#how .mname, #dtools .chipbtn .nm")) if (el.textContent && window.__names.at(-1) !== el.textContent) window.__names.push(el.textContent); };
	new MutationObserver(note).observe(document, { childList: true, subtree: true, characterData: true });`
	for _, s := range []struct {
		w, h  int64
		phone bool
	}{{1440, 900, false}, {390, 844, true}} {
		ctx := browserInit(t, ts.URL+modelLink("bytedance/seedance-2.6"), s.w, s.h, s.phone, names)
		got := js[[]string](t, ctx, pageHelpers+`await wait(); return window.__names;`)
		if len(got) == 0 {
			t.Fatalf("%d px: no model was drawn", s.w)
		}
		for _, n := range got {
			if n != "Seedance 2.6" {
				t.Errorf("%d px: the models drawn = %q", s.w, got)
				break
			}
		}
		noErrors(t, ctx)
	}
}

// TestBrowserModelLinkKeepsDraft opens a link to a model over words typed
// before, and over a photo the model does not take: both stay, and the
// composer says of the photo what it says when the model is picked by hand.
func TestBrowserModelLinkKeepsDraft(t *testing.T) {
	functional(t)
	const textOnly = "recraft/recraft-v2"
	ts := fakeSite(t, func(srv *Server) {
		srv.HandleFunc("GET /api/me", func(w http.ResponseWriter, _ *http.Request) {
			writeTestJSON(w, http.StatusUnauthorized, map[string]any{"error": "sign_in"})
		})
		// A load the page makes itself keeps the photos; it comes back by a link.
		srv.HandleFunc("GET /auth/login", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, modelLink(textOnly), http.StatusFound)
		})
	})
	ctx := browser(t, ts.URL, 1440, 900, false)
	js[bool](t, ctx, pageHelpers+modelLook+`await say("a red kite"); return true;`)
	if got := openAt(t, ctx, ts.URL+modelLink("bytedance/seedance-2.6")); got["prompt"] != "a red kite" || got["kind"] != "video" || got["head"] != "Seedance 2.6" {
		t.Errorf("over the words: %v", got)
	}
	openAt(t, ctx, ts.URL+modelLink("google/gemini-nano-banana-3"))
	before := js[map[string]any](t, ctx, pageHelpers+modelLook+leave+`await photo("kite.png"); const was = look(); document.querySelector("#top .signin").click(); return was;`)
	reloaded(t, ctx)
	linked := js[map[string]any](t, ctx, pageHelpers+modelLook+`await shown(); return look();`)
	picked := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+modelLook+`
	await chooseFam("Nano Banana");
	await openPicker();
	const q = document.querySelector("#pksearch");
	q.value = "Recraft V2"; q.dispatchEvent(new Event("input", { bubbles: true }));
	await wait();
	[...famRow("Recraft").querySelectorAll(".pill")].find((b) => b.textContent.trim() === "V2").click();
	await wait();
	return look();`)
	if before["thumbs"] != 1.0 || linked["thumbs"] != 1.0 || linked["prompt"] != "a red kite" || linked["head"] != "Recraft V2" || linked["at"] != "/" {
		t.Errorf("over a photo: before %v, by the link %v", before, linked)
	}
	for _, k := range []string{"kind", "head", "thumbs", "files", "go", "prompt"} {
		if linked[k] != picked[k] {
			t.Errorf("%s by the link = %q, picked by hand %q", k, linked[k], picked[k])
		}
	}
	if linked["files"] == before["files"] {
		t.Errorf("nothing said of the photo Recraft V2 does not take: %q", linked["files"])
	}
	noErrors(t, ctx)
}

// TestBrowserModelLinkAcrossSignIn comes by a link signed out and signs in:
// the model is still the one of the link, for a voice too, and where it is
// the one framy would have picked itself, though the person has another
// default. The frames come along, a voice's takes too. A default of theirs gives way to the link when they are signed in
// already, and comes back with the next plain load.
func TestBrowserModelLinkAcrossSignIn(t *testing.T) {
	functional(t)
	var signed atomic.Bool
	ts := fakeSite(t, func(srv *Server) {
		srv.HandleFunc("GET /api/me", func(w http.ResponseWriter, _ *http.Request) {
			if !signed.Load() {
				writeTestJSON(w, http.StatusUnauthorized, map[string]any{"error": "sign_in"})
				return
			}
			writeTestJSON(w, http.StatusOK, map[string]any{
				"user_id": 1, "name": "Ada", "language": "en", "currency": "USD",
				"default_models": map[string]any{"image": "google/gemini-nano-banana-2.1", "video": "alibaba/happywan"},
				"connections":    []map[string]any{{"id": "c1", "provider": "openrouter", "last4": "abcd", "status": "ok"}},
			})
		})
		srv.HandleFunc("GET /auth/login", func(w http.ResponseWriter, r *http.Request) {
			signed.Store(true)
			http.Redirect(w, r, r.URL.Query().Get("return_to"), http.StatusFound)
		})
	})
	ctx := browser(t, ts.URL, 1440, 900, false)
	own := js[map[string]any](t, ctx, pageHelpers+modelLook+`await wait(); return look();`)
	for _, c := range []struct{ id, kind, head string }{
		{"microsoft/mai-image-2.7-flash", "image", fmt.Sprint(own["head"])}, // framy's own choice
		{"google/gemini-nano-banana-3", "image", "Nano Banana 3"},
		{"bytedance/seedance-2.6", "video", "Seedance 2.6"},
		{"elevenlabs/eleven-v4", "speech", "Eleven v4"},
	} {
		signed.Store(false)
		if got := openAt(t, ctx, ts.URL+modelLink(c.id)); got["kind"] != c.kind || got["head"] != c.head {
			t.Errorf("%s signed out: %v", c.id, got)
		}
		// A second frame (a take, of a voice) comes along.
		js[bool](t, ctx, pageHelpers+leave+`document.querySelector("#stage .addf").click(); await wait(); document.querySelector("#top .signin").click(); return true;`)
		reloaded(t, ctx)
		got := js[map[string]any](t, ctx, pageHelpers+modelLook+`await wait(); return { ...look(), me: !!document.querySelector("#meBtn"), frames: document.querySelectorAll("#stage .ghost.cell").length };`)
		if got["me"] != true || got["kind"] != c.kind || got["head"] != c.head || got["at"] != "/" || got["frames"] != 2.0 {
			t.Errorf("%s after signing in: %v", c.id, got)
		}
		noErrors(t, ctx)
	}
	if got := openAt(t, ctx, ts.URL+modelLink("google/gemini-nano-banana-3")); got["head"] != "Nano Banana 3" {
		t.Errorf("signed in, over a default: %v", got)
	}
	if got := openAt(t, ctx, ts.URL+"/"); got["head"] != "Nano Banana 2.1" {
		t.Errorf("the default after the link: %v", got)
	}
	noErrors(t, ctx)
}

// TestBrowserModelLinkWithoutKey opens a link to a model none of the person's
// keys runs: the page says what it says when the model is picked by hand, and
// nothing runs.
func TestBrowserModelLinkWithoutKey(t *testing.T) {
	functional(t)
	var runs atomic.Int32
	ts := fakeSite(t, func(srv *Server) {
		srv.HandleFunc("GET /api/me", func(w http.ResponseWriter, _ *http.Request) {
			writeTestJSON(w, http.StatusOK, map[string]any{
				"user_id": 1, "name": "Ada", "language": "en", "currency": "USD",
				"connections": []map[string]any{{"id": "c1", "provider": "openrouter", "last4": "abcd", "status": "ok"}},
			})
		})
		srv.HandleFunc("POST /api/jobs", func(w http.ResponseWriter, _ *http.Request) {
			runs.Add(1)
			writeTestJSON(w, http.StatusConflict, map[string]any{"error": "test"})
		})
	})
	ctx := browser(t, ts.URL, 1440, 900, false)
	js[bool](t, ctx, pageHelpers+modelLook+`await say("a red kite"); return true;`)
	linked := openAt(t, ctx, ts.URL+modelLink("krea/krea-3"))
	picked := js[map[string]any](t, ctx, pageHelpers+pickerHelpers+modelLook+`await chooseFam("Nano Banana"); await chooseFam("Krea 3"); return look();`)
	if linked["head"] != "Krea 3" || linked["go"] != picked["go"] || linked["files"] != picked["files"] || linked["toast"] != "" {
		t.Errorf("by the link %v, picked by hand %v", linked, picked)
	}
	if n := runs.Load(); n != 0 {
		t.Errorf("%d runs", n)
	}
	noErrors(t, ctx)
}

// TestBrowserMiniModelLink opens the Mini App at a link with a model: it
// takes it as the site does, and Telegram's launch data stay in the fragment.
func TestBrowserMiniModelLink(t *testing.T) {
	functional(t)
	f := &fakeRuns{}
	ts := fakeSite(t, f.mount)
	ctx := miniPage(t, ts.URL+modelLink("bytedance/seedance-2.6"), 390, 844, "8.0")
	got := js[map[string]any](t, ctx, pageHelpers+`
	await wait();
	return { mini: window.framy.mini, me: document.documentElement.classList.contains("mini"), name: document.querySelector("#dtools .chipbtn .nm")?.textContent || "",
	  q: location.search, launch: location.hash.startsWith("#tgWebAppData=") };`)
	if got["mini"] != true || got["name"] != "Seedance 2.6" || got["q"] != "" || got["launch"] != true {
		t.Errorf("the Mini App by a link: %v", got)
	}
	noErrors(t, ctx)
}
