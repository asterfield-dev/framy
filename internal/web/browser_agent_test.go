// SPDX-License-Identifier: Apache-2.0

//go:build browser

package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/asterfield-dev/framy/internal/i18n"
)

// promptAt is the English prompt of Give to your agent for a site at origin.
func promptAt(origin string) string {
	return strings.ReplaceAll(i18n.T("en", "web.agent.prompt"), "{site}", origin)
}

// clipboardStub replaces the clipboard with one that keeps what is written:
// a headless browser grants a page no permission to write to the real one.
const clipboardStub = `
const copied = [];
Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async (s) => { copied.push(s); } } });
`

// TestBrowserAgentPanel walks Give to your agent on a phone and on a desktop:
// the button in the header, the small panel with the prompt, Copy, the link
// to /agents, the keyboard kept inside it and given back to the button.
func TestBrowserAgentPanel(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	want := promptAt(ts.URL)
	for _, tc := range []struct {
		name  string
		w, h  int64
		phone bool
	}{{"phone", 390, 844, true}, {"desktop", 1440, 900, false}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := browser(t, ts.URL, tc.w, tc.h, tc.phone)
			got := js[map[string]any](t, ctx, pageHelpers+clipboardStub+`
	// The header is measured again once the faces are in (main.js, fitTop): a slow runner has them late.
	await document.fonts.ready;
	await wait();
	const btn = document.querySelector("#agentBtn"), sheet = document.querySelector("#agent");
	const br = btn.getBoundingClientRect();
	const out = { label: btn.getAttribute("aria-label"), shown: vis(btn), w: Math.round(br.width), h: Math.round(br.height),
	  word: getComputedStyle(btn, "::before").content, dir: document.dir, inTop: !!btn.closest("#top"),
	  names: document.querySelector("#top").textContent };
	btn.focus();
	btn.click();
	await until(() => vis(sheet));
	await wait();
	const r = sheet.getBoundingClientRect(), p = document.querySelector("#aprompt"), c = sheet.querySelector(".acopy"), more = sheet.querySelector("a.link");
	out.sheet = { l: Math.round(r.left), t: Math.round(r.top), r: Math.round(r.right), b: Math.round(r.bottom), vw: innerWidth, vh: innerHeight };
	out.title = sheet.querySelector("h3").textContent;
	out.prompt = p.textContent;
	out.codes = [...p.querySelectorAll("code")].map((e) => e.getAttribute("dir"));
	out.cut = p.scrollWidth > p.clientWidth + 1;
	out.copy = { text: c.textContent, h: Math.round(c.getBoundingClientRect().height), inside: c.getBoundingClientRect().bottom <= r.bottom && c.getBoundingClientRect().right <= r.right + 0.5 };
	out.more = { text: more.textContent, href: more.href, target: more.target, inside: more.getBoundingClientRect().bottom <= r.bottom };
	out.focus = document.activeElement === c;
	out.overflow = document.documentElement.scrollWidth - innerWidth;
	c.click();
	await until(() => copied.length);
	await wait();
	out.copied = copied[0];
	out.toast = document.querySelector(".toast")?.textContent || "";
	return out;`)
			if got["label"] != "Give to your agent" || got["shown"] != true || got["inTop"] != true || got["w"].(float64) < 44 || got["h"].(float64) < 40 {
				t.Errorf("the button: %v", got)
			}
			// The word shows on a wide screen, in the button's own pseudo-element so the header's text is unchanged.
			if word := got["word"].(string); strings.Contains(word, "Give to your agent") != !tc.phone {
				t.Errorf("the button's word is %q", word)
			}
			if strings.Contains(got["names"].(string), "Give to your agent") {
				t.Errorf("the header's text has the button's word: %q", got["names"])
			}
			if got["title"] != "Give to your agent" || got["prompt"] != want || got["cut"] != false || got["overflow"].(float64) > 0 {
				t.Errorf("the panel: %v", got)
			}
			if codes := got["codes"].([]any); len(codes) != 4 || codes[0] != "ltr" || codes[3] != "ltr" {
				t.Errorf("the commands are set left to right: %v", codes)
			}
			if got["copied"] != want || !strings.Contains(got["toast"].(string), "The prompt is copied.") {
				t.Errorf("Copy put %q on the clipboard and said %q", got["copied"], got["toast"])
			}
			cp, more := got["copy"].(map[string]any), got["more"].(map[string]any)
			if cp["text"] != "Copy the prompt" || cp["h"].(float64) < 44 || cp["inside"] != true || got["focus"] != true {
				t.Errorf("Copy: %v, focus %v", cp, got["focus"])
			}
			if more["text"] != "More for agents" || more["href"] != ts.URL+"/agents" || more["target"] != "_blank" || more["inside"] != true {
				t.Errorf("the link to the page: %v", more)
			}
			// A small sheet: at the foot of a phone, hung from the top at the end of a wide screen, never the whole height.
			s := got["sheet"].(map[string]any)
			l, tp, r, b, vw, vh := s["l"].(float64), s["t"].(float64), s["r"].(float64), s["b"].(float64), s["vw"].(float64), s["vh"].(float64)
			if l < 0 || r > vw || tp < 0 || b > vh+1 {
				t.Errorf("the panel is out of the screen: %v", s)
			}
			if tc.phone && (b < vh-1 || tp < 44-1 || tp < vh/5) {
				t.Errorf("on a phone the panel is not a sheet at the foot: %v", s)
			}
			if !tc.phone && (r < vw-1 || tp != 0 || b > vh/2) {
				t.Errorf("on a desktop the panel is not a small one at the end: %v", s)
			}
			// Tab goes round inside the panel; Escape closes it and gives the keyboard back to the button.
			if out := tabRound(t, ctx, "#agent", 8); len(out) > 0 {
				t.Errorf("Tab left the panel for %v", out)
			}
			res := js[map[string]any](t, ctx, pageHelpers+`
	document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
	await until(() => document.querySelector("#agent").hidden);
	await wait();
	return { closed: document.querySelector("#agent").hidden, back: document.activeElement === document.querySelector("#agentBtn"), inert: [...document.querySelectorAll("#app [inert]")].filter((e) => !e.closest(".mirror")).map((e) => e.localName + "#" + e.id + "." + e.className) };`)
			if res["closed"] != true || res["back"] != true || len(res["inert"].([]any)) > 0 {
				t.Errorf("closing: %v", res)
			}
			noErrors(t, ctx)
		})
	}
}

// The prompt is the page's language and its commands stay literal: what
// reaches the clipboard in Russian, Arabic and Japanese is the line of that
// language with the site's address in it and nothing else added, none of the
// marks that keep a name in order inside a line of Arabic.
func TestBrowserAgentPromptInEveryLanguage(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	for _, lang := range []string{"ru", "ar", "ja", "fr"} {
		ctx := browserAs(t, ts.URL, 390, 844, opened{lang: lang, phone: true})
		got := js[map[string]any](t, ctx, pageHelpers+clipboardStub+`
	const btn = document.querySelector("#agentBtn"), sheet = document.querySelector("#agent");
	btn.click();
	await until(() => vis(sheet));
	await wait();
	sheet.querySelector(".acopy").click();
	await until(() => copied.length);
	const p = document.querySelector("#aprompt"), r = sheet.getBoundingClientRect();
	return { copied: copied[0], dir: document.dir, label: btn.getAttribute("aria-label"), shown: p.textContent, cut: p.scrollWidth > p.clientWidth + 1,
	  inside: r.left >= 0 && r.right <= innerWidth && r.bottom <= innerHeight + 1, overflow: document.documentElement.scrollWidth - innerWidth };`)
		line := strings.ReplaceAll(i18n.T(lang, "web.agent.prompt"), "{site}", ts.URL)
		if got["copied"] != line || got["shown"] != line {
			t.Errorf("%s: copied %q, shown %q, want %q", lang, got["copied"], got["shown"], line)
		}
		if got["label"] != i18n.T(lang, "web.agent.button") || got["cut"] != false || got["inside"] != true || got["overflow"].(float64) > 0 {
			t.Errorf("%s: %v", lang, got)
		}
		if strings.ContainsAny(got["copied"].(string), "⁦⁧⁨⁩") {
			t.Errorf("%s: the copied prompt has marks of direction", lang)
		}
		if (lang == "ar") != (got["dir"] == "rtl") {
			t.Errorf("%s: the page reads %v", lang, got["dir"])
		}
		noErrors(t, ctx)
	}
}

// plainPage opens a page that is no part of the app, such as /agents, in a
// fresh headless Chrome of the given size, with the page's own errors kept.
func plainPage(t *testing.T, url string, w, h int64, phone bool) context.Context {
	t.Helper()
	ctx := chrome(t)
	keepOnFailure(t, ctx)
	vp := []chromedp.EmulateViewportOption{}
	if phone {
		vp = phoneScreen(w, h)
	}
	err := chromedp.Do(ctx,
		chromedp.EmulateViewport(w, h, vp...),
		chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
			_, err := cdp.Call(ctx, tg, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: watch})
			return err
		}),
		chromedp.Navigate(url),
	)
	if err != nil {
		t.Fatal(err)
	}
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if _, err := chromedp.Run(c, chromedp.Poll[bool](`!!document.querySelector("main.agp h1") && document.fonts.status === "loaded"`, chromedp.WithPollingInterval(50*time.Millisecond))); err != nil {
		t.Fatalf("the page did not come up: %v", err)
	}
	return ctx
}

// TestBrowserAgentsPage checks /agents at 390 and 1440 px: nothing sticks out
// of the screen, the tables read in both shapes, the prompt is whole and Copy
// puts it on the clipboard, and the page runs under the site's policy.
func TestBrowserAgentsPage(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	want := promptAt(ts.URL)
	for _, tc := range []struct {
		name  string
		w, h  int64
		phone bool
	}{{"phone", 390, 844, true}, {"desktop", 1440, 900, false}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := plainPage(t, ts.URL+"/agents", tc.w, tc.h, tc.phone)
			got := js[map[string]any](t, ctx, pageHelpers+clipboardStub+`
	await document.fonts.load("700 20px 'Sofia Sans Extra Condensed'");
	const out = [...document.querySelectorAll("main.agp *")].filter((el) => el.getClientRects().length && (el.getBoundingClientRect().left < -0.5 || el.getBoundingClientRect().right > innerWidth + 0.5)).map((el) => el.localName + "." + el.className);
	const pre = document.getElementById("prompt"), btn = document.getElementById("copy");
	const first = document.querySelector("main.agp tr"), cells = [...first.children].map((c) => Math.round(c.getBoundingClientRect().top));
	const info = { title: document.title, h1: document.querySelector("h1").textContent, out, overflow: document.documentElement.scrollWidth - innerWidth,
	  prompt: pre.textContent, cut: pre.scrollWidth > pre.clientWidth + 1, rows: document.querySelectorAll("main.agp tr").length, steps: document.querySelectorAll("main.agp li").length,
	  stacked: cells[0] !== cells[1], btn: Math.round(btn.getBoundingClientRect().height), label: btn.textContent,
	  font: document.fonts.check("700 20px 'Sofia Sans Extra Condensed'"), link: document.querySelector("a.logo").getAttribute("href"), lang: document.documentElement.lang };
	btn.click();
	await until(() => copied.length);
	await wait(100);
	info.copied = copied[0];
	info.said = btn.textContent;
	return info;`)
			if got["title"] != "framy for agents" || got["h1"] != "framy for agents" || got["lang"] != "en" || got["font"] != true || got["link"] != "/" {
				t.Errorf("the page: %v", got)
			}
			if out := got["out"].([]any); len(out) > 0 || got["overflow"].(float64) > 0 || got["cut"] != false {
				t.Errorf("sticks out of the screen: %v (the page %v px wide too much, the prompt cut %v)", out, got["overflow"], got["cut"])
			}
			if got["prompt"] != want || got["copied"] != want || got["said"] != "Copied" {
				t.Errorf("the prompt %q, copied %q, the button says %q", got["prompt"], got["copied"], got["said"])
			}
			// A row stands as two cells side by side on a wide screen and one over the other on a phone.
			if got["stacked"] != tc.phone {
				t.Errorf("the rows are stacked: %v", got["stacked"])
			}
			if got["rows"].(float64) < 20 || got["steps"].(float64) != float64(len(agentSteps)) || got["btn"].(float64) < 44 {
				t.Errorf("the page's tables: %v", got)
			}
			noErrors(t, ctx)
		})
	}
}

// A person signed in keeps the name beside the mark from 360 px, and the entry to Give to your agent is
// in the settings whether or not the header had room for its button: the row opens the same panel, and
// closing it goes back to the settings.
func TestBrowserAgentInSettings(t *testing.T) {
	functional(t)
	f := &fakePrefs{}
	ps := fakeSite(t, func(srv *Server) { f.mount(srv) })
	for _, c := range []struct {
		lang string
		w    int64
	}{{"ar", 360}, {"ru", 360}, {"de", 360}, {"ar", 390}, {"ru", 390}, {"de", 390}, {"ar", 430}, {"ru", 430}, {"de", 430}} {
		ctx := browserAs(t, ps.URL, c.w, 844, opened{lang: c.lang, phone: true})
		got := js[map[string]any](t, ctx, pageHelpers+`
	const top = document.querySelector("#top"), name = top.querySelector(".logo span"), btn = document.querySelector("#agentBtn");
	const out = { name: vis(name), button: vis(btn), tight: top.classList.contains("tight"), logo: top.querySelector(".logo").getAttribute("aria-label"),
	  page: document.documentElement.scrollWidth - innerWidth };
	document.querySelector("#meBtn").click();
	await until(() => vis(document.querySelector("#prefs")));
	await wait();
	const row = document.querySelector('#prefsBody [data-k="p-agent"]');
	out.row = row ? row.querySelector("b").textContent : "";
	out.rowName = row ? row.querySelector("button").getAttribute("aria-label") : "";
	row.querySelector("button").click();
	await until(() => vis(document.querySelector("#agent")));
	await wait();
	out.panel = vis(document.querySelector("#agent")); out.prefsHidden = document.querySelector("#prefs").hidden;
	document.querySelector("#agent .x").click();
	await until(() => !document.querySelector("#prefs").hidden);
	await wait();
	out.back = !document.querySelector("#prefs").hidden && document.querySelector("#agent").hidden;
	return out;`)
		if got["name"] != true || got["logo"] != "framy" || got["button"] == got["tight"] || got["page"].(float64) > 0 {
			t.Errorf("%s at %d: the header: %v", c.lang, c.w, got)
		}
		if got["row"] == "" || got["row"] != got["rowName"] || got["panel"] != true || got["prefsHidden"] != true || got["back"] != true {
			t.Errorf("%s at %d: the entry in the settings: %v", c.lang, c.w, got)
		}
		noErrors(t, ctx)
	}
}

// Where the clipboard is refused (a frame without its permission, a WebView that denies it) the words of
// the panel are selected and copied from the selection; only when that fails too the person is told to
// copy them, with the words selected for it.
func TestBrowserAgentCopyFallback(t *testing.T) {
	functional(t)
	ts := fakeAPI(t)
	for _, c := range []struct {
		name  string
		exec  string
		toast string
	}{{"execCommand works", "true", "The prompt is copied."}, {"nothing works", "false", "Could not copy"}} {
		t.Run(c.name, func(t *testing.T) {
			ctx := browser(t, ts.URL, 390, 844, true)
			got := js[map[string]any](t, ctx, pageHelpers+`
	const asked = [];
	Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async () => { throw new DOMException("denied", "NotAllowedError"); } } });
	document.execCommand = (cmd) => { asked.push([cmd, getSelection().toString()]); return `+c.exec+`; };
	document.querySelector("#agentBtn").click();
	await until(() => vis(document.querySelector("#agent")));
	await wait();
	document.querySelector("#agent .acopy").click();
	await until(() => document.querySelector(".toast"));
	return { asked, toast: document.querySelector(".toast").textContent, selected: getSelection().toString(), prompt: document.querySelector("#aprompt").textContent };`)
			asked := got["asked"].([]any)
			if len(asked) != 1 || asked[0].([]any)[0] != "copy" || asked[0].([]any)[1] != got["prompt"] || got["selected"] != got["prompt"] {
				t.Errorf("the selection copied: %v, selected %q", asked, got["selected"])
			}
			if !strings.Contains(got["toast"].(string), c.toast) {
				t.Errorf("the toast is %q, want %q", got["toast"], c.toast)
			}
			noErrors(t, ctx)
		})
	}
}
