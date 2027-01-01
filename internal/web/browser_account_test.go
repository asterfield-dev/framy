// SPDX-License-Identifier: Apache-2.0

//go:build browser

package web

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// The Asterfield account the site signs in with in these tests, and the
// link that lets the bot write to a person.
const (
	testAccount = "https://account.test"
	testOpenBot = "https://t.me/framy_test_bot?start=dm"
)

const accountHelpers = `
const mark = (b) => b?.querySelector("svg path")?.getAttribute("d") || "";
const asked = () => { const a = document.querySelector("#ask"); return a.hidden ? null : { title: a.querySelector("h2").textContent, text: a.querySelector("p")?.textContent || "",
  btns: [...a.querySelectorAll("button")].map((b) => b.textContent.trim()).join("|") }; };
const here = () => location.pathname + location.search;
const toBot = () => [...document.querySelectorAll("#stage .jacts > a")].filter((a) => a.href.includes("start=dm")).map((a) => a.textContent.trim() + " " + a.getAttribute("target") + " " + a.getAttribute("href"));
`

// TestBrowserAccountSignIn checks the one sign-in button of each page: it
// names Telegram, with Telegram's plane, only while the site signs in with
// Telegram Login.
func TestBrowserAccountSignIn(t *testing.T) {
	functional(t)
	marks := map[string]bool{}
	for _, c := range []struct {
		name, says string
		opts       []AppOption
	}{
		{"Sign in with Telegram", "Sign in with Telegram to see", nil},
		{"Sign in", "Sign in to see", []AppOption{WithAccount(testAccount)}},
	} {
		f := newFakeLink()
		f.out = true
		ts := fakeSiteWith(t, f.mount, nil, c.opts...)
		drawn := ""
		for _, path := range []string{"/", "/library", "/link?c=" + linkCode} {
			ctx := browser(t, ts.URL+path, 1440, 900, false)
			got := js[map[string]any](t, ctx, pageHelpers+accountHelpers+`
			const top = document.querySelector("#top .signin");
			const main = [...document.querySelectorAll(".lempty .go, #link .lact .primary")].find(vis);
			return { top: top.getAttribute("aria-label"), shown: [...top.querySelectorAll("span")].filter(vis).map((s) => s.textContent).join("|"), mark: mark(top),
			  main: main?.textContent.trim() || "", mainMark: mark(main), lib: [...document.querySelectorAll(".lempty p")].filter(vis).map((p) => p.textContent).join("") };`)
			if got["top"] != c.name || got["shown"] != c.name || got["mark"] == "" {
				t.Errorf("%q at %s: %v", c.name, path, got)
			}
			if path != "/" && (got["main"] != c.name || got["mainMark"] != got["mark"]) {
				t.Errorf("%q at %s: the page's own button: %v", c.name, path, got)
			}
			if lib := got["lib"].(string); path == "/library" && !strings.HasPrefix(lib, c.says) {
				t.Errorf("%q: the library says %q", c.name, lib)
			}
			drawn = got["mark"].(string)
			noErrors(t, ctx)
		}
		marks[drawn] = true
		// The button leads to the site's own sign-in, which knows where to go on to.
		ctx := browser(t, ts.URL+"/library", 1440, 900, false)
		js[bool](t, ctx, leave+`setTimeout(() => document.querySelector("#top .signin").click(), 50); return true;`)
		reloaded(t, ctx)
		f.mu.Lock()
		logins := fmt.Sprint(f.logins)
		f.mu.Unlock()
		if logins != "[/library]" {
			t.Errorf("%q leads to the sign-in with return_to %s", c.name, logins)
		}
	}
	if len(marks) != 2 {
		t.Errorf("both sign-ins are drawn with %d marks", len(marks))
	}
}

// TestBrowserAccountOther checks a sign-in with an Asterfield account whose
// main Telegram is another one now: the page says once whose works these
// are and where the earlier ones stay, and goes on to where the person was
// going, a device's code among it.
func TestBrowserAccountOther(t *testing.T) {
	functional(t)
	f := newFakeLink()
	runs, ts := fakeSiteWith(t, (&fakeRuns{}).mount, nil, WithAccount(testAccount)), fakeSiteWith(t, f.mount, nil, WithAccount(testAccount))
	for _, c := range []struct{ site, at, left string }{
		{runs.URL, "/?sign_in=other", "/"},
		{runs.URL, "/library?sign_in=other", "/library"},
		{ts.URL, "/link?c=" + linkCode + "&sign_in=other", "/link?c=" + linkCode},
	} {
		ctx := browser(t, c.site+c.at, 390, 844, true)
		got := js[map[string]any](t, ctx, pageHelpers+accountHelpers+`
		const q = await until(asked);
		await wait();
		const at = document.querySelector("#ask .box").getBoundingClientRect();
		const url = here(), fits = at.left >= 0 && at.right <= innerWidth && at.top >= 0 && at.bottom <= innerHeight;
		document.querySelector("#ask .yes").click();
		await wait();
		return { ...q, url, fits, gone: !asked(), toast: document.querySelector(".toast")?.textContent || "", link: document.querySelector("#link .lcode")?.textContent || "" };`)
		if got["title"] != "This is another Telegram" || !strings.Contains(got["text"].(string), "The earlier ones are safe") || got["btns"] != "Got it" ||
			got["url"] != c.left || got["fits"] != true || got["gone"] != true || got["toast"] != "" {
			t.Errorf("%s: %v", c.at, got)
		}
		if strings.HasPrefix(c.at, "/link") && !strings.Contains(got["link"].(string), linkCode) {
			t.Errorf("the device's code after the notice: %q", got["link"])
		}
		noErrors(t, ctx)
	}

	// Signed out meanwhile, nobody is told whose works these are.
	f.mu.Lock()
	f.out = true
	f.mu.Unlock()
	ctx := browser(t, ts.URL+"/?sign_in=other", 390, 844, true)
	if got := js[map[string]any](t, ctx, pageHelpers+accountHelpers+`await wait(300); return { asked: !!asked(), url: here() };`); got["asked"] != false || got["url"] != "/" {
		t.Errorf("signed out: %v", got)
	}

	// An account with no Telegram signs nobody in, and says what to do.
	ctx = browser(t, ts.URL+"/?sign_in=telegram", 390, 844, true)
	got := js[map[string]any](t, ctx, pageHelpers+accountHelpers+`
	const say = await until(() => document.querySelector(".toast")?.textContent);
	return { say, url: here(), signin: vis(document.querySelector("#top .signin")) };`)
	if got["say"] != "framy needs a Telegram in your Asterfield account. Connect it there and sign in again." || got["url"] != "/" || got["signin"] != true {
		t.Errorf("no Telegram in the account: %v", got)
	}
}

// TestBrowserAccountPrefs checks the settings of a person who signed in with
// the Asterfield account: a link to it, and, while the bot may not write to
// them, a row that says so with a link that lets it. Started in Telegram,
// the bot is asked about at once when they come back.
func TestBrowserAccountPrefs(t *testing.T) {
	functional(t)
	f := &fakePrefs{openBot: testOpenBot}
	ts := fakeSiteWith(t, f.mount, nil, WithAccount(testAccount))
	// A row of the settings that is no provider's goes by its key.
	const look = `
	const rowOf = (k) => document.querySelector('#prefsBody [data-k="p-' + k + '"]');
	const r = (p) => { const x = rowOf(p), a = x?.querySelector(".sacts > a"), b = x?.getBoundingClientRect(); return x ? { title: x.querySelector(".l b").textContent, sub: x.querySelector(".l > span").textContent,
	  href: a?.getAttribute("href"), target: a?.target, rel: a?.rel, text: a?.textContent.trim(), name: a?.getAttribute("aria-label") || "", big: a ? a.getBoundingClientRect().height >= 32 && a.getBoundingClientRect().width >= 32 : false,
	  cut: [...x.querySelectorAll("*")].some((e) => vis(e) && e.getBoundingClientRect().right > b.right + 0.5) } : null; };`
	for _, w := range []int64{1440, 390} {
		f.with(func() { f.openBot = testOpenBot })
		ctx := browser(t, ts.URL, w, 844, w < 960)
		got := js[map[string]any](t, ctx, pageHelpers+look+`
		document.querySelector("#meBtn").click();
		await until(() => rowOf("af"));
		await wait();
		return { af: r("af"), bot: r("bot"), tg: !!rowOf("tg") };`)
		af, _ := got["af"].(map[string]any)
		if af["title"] != "Asterfield account" || af["href"] != testAccount+"/account" || af["target"] != "_blank" || af["rel"] != "noopener" ||
			af["name"] != "Asterfield account" || af["big"] != true || af["cut"] != false {
			t.Errorf("%d: the account's row: %v", w, af)
		}
		bot, _ := got["bot"].(map[string]any)
		if bot["title"] != "The bot cannot write to you yet" || bot["href"] != testOpenBot || bot["text"] != "Open the bot" || bot["target"] != "_blank" || bot["big"] != true ||
			bot["cut"] != false || got["tg"] != true {
			t.Errorf("%d: the bot's row: %v", w, bot)
		}

		// Results kept off the chat need no bot.
		off := js[map[string]any](t, ctx, pageHelpers+look+`
		rowOf("tg").querySelector(".tog").click();
		await wait(100);
		const none = r("bot");
		rowOf("tg").querySelector(".tog").click();
		await wait(100);
		return { none, again: !!r("bot") };`)
		if off["none"] != nil || off["again"] != true {
			t.Errorf("%d: the bot's row with the chat off: %v", w, off)
		}

		// The bot started, the person comes back to the tab.
		f.with(func() { f.openBot = "" })
		back := js[map[string]any](t, ctx, pageHelpers+look+`
		const turn = (v) => { Object.defineProperty(document, "visibilityState", { configurable: true, get: () => v }); document.dispatchEvent(new Event("visibilitychange")); };
		turn("hidden"); await wait(50); turn("visible");
		await until(() => !rowOf("bot"), 4000);
		return { bot: r("bot"), tg: !!rowOf("tg") };`)
		if back["bot"] != nil || back["tg"] != true {
			t.Errorf("%d: back from the bot: %v", w, back)
		}
		noErrors(t, ctx)
	}

	// The site that signs in with Telegram has neither, and the Mini App never.
	plain := &fakePrefs{}
	ctx := browser(t, fakeSite(t, plain.mount).URL, 1440, 900, false)
	got := js[map[string]any](t, ctx, pageHelpers+look+`document.querySelector("#meBtn").click(); await until(() => rowOf("tg")); await wait(); return { af: !!rowOf("af"), bot: !!rowOf("bot") };`)
	if got["af"] != false || got["bot"] != false {
		t.Errorf("with Telegram Login: %v", got)
	}
	f.with(func() { f.openBot = testOpenBot })
	ctx = miniBrowser(t, ts.URL)
	got = js[map[string]any](t, ctx, pageHelpers+look+`await until(() => document.querySelector("#meBtn")); document.querySelector("#meBtn").click(); await until(() => rowOf("out")); await wait();
	return { af: !!rowOf("af"), bot: !!rowOf("bot") };`)
	if got["af"] != false || got["bot"] != false {
		t.Errorf("the Mini App: %v", got)
	}
}

// TestBrowserAccountToTelegram checks a run while the bot may not write to
// the person: its result has a link that brings it to the chat, and so has
// the wait for a video, which promises the library and not the chat. There
// is no link once the bot may write, or when results stay off the chat.
func TestBrowserAccountToTelegram(t *testing.T) {
	functional(t)
	for _, c := range []struct {
		name string
		runs *fakeRuns
		link bool
	}{
		{"closed", &fakeRuns{openBot: testOpenBot}, true},
		{"open", &fakeRuns{}, false},
		{"off", &fakeRuns{openBot: testOpenBot, offDM: true}, false},
	} {
		ts := fakeSiteWith(t, c.runs.mount, nil, WithAccount(testAccount))
		for _, w := range []int64{1440, 390} {
			ctx := browser(t, ts.URL, w, 844, w < 960)
			got := js[map[string]any](t, ctx, pageHelpers+runHelpers+accountHelpers+`
			await press("done", (s) => s.done);
			const done = toBot(), at = document.querySelector("#stage .jacts > a[target]")?.getBoundingClientRect();
			const fits = !at || (at.left >= 0 && at.right <= innerWidth && at.height >= 40), page = document.documentElement.scrollWidth - innerWidth;
			const busy = () => document.querySelector("#stage .jacts .busy");
			await press("running", busy);
			const image = toBot();
			document.querySelectorAll("#kind > button")[1]?.click();
			await wait();
			await press("running", () => busy() && /library|chat/.test(busy().textContent));
			const line = busy().getBoundingClientRect(), jacts = document.querySelector("#stage .jacts").getBoundingClientRect();
			return { done, fits, page, image: image.length, video: toBot(), says: busy().textContent.trim(), wide: innerWidth >= 960 || Math.abs(line.width - jacts.width) < 1 };`)
			want, says := "[]", "chat"
			if c.link {
				want = "[Get it in Telegram _blank " + testOpenBot + "]"
			}
			if c.name != "open" {
				says = "library"
			}
			if fmt.Sprint(got["done"]) != want || fmt.Sprint(got["video"]) != want || got["image"] != float64(0) || !strings.Contains(got["says"].(string), says) ||
				got["wide"] != true || got["fits"] != true || got["page"] != float64(0) {
				t.Errorf("%s at %d: %v, want %s", c.name, w, got, want)
			}
			noErrors(t, ctx)
		}
	}
}

// TestBrowserAccountSignOut checks Sign out and Sign out everywhere of a
// session that came of the account: the question says what else ends, the
// browser goes through the account and comes back to a page that says it is
// out, and an account that did not answer is named as still open.
func TestBrowserAccountSignOut(t *testing.T) {
	functional(t)
	through := 0
	f := &fakePrefs{}
	ts := fakeSiteWith(t, func(srv *Server) {
		f.mount(srv)
		// The account's page, on the site's own origin here.
		srv.HandleFunc("GET /account/end_session", func(w http.ResponseWriter, r *http.Request) {
			f.with(func() { through++ })
			http.Redirect(w, r, "/", http.StatusSeeOther)
		})
	}, nil, WithAccount(testAccount))
	const press = `
	const out = async (everywhere) => {
	  document.querySelector("#meBtn").click();
	  const btn = () => everywhere ? document.querySelector('#prefsBody [data-k="p-out"] button') : document.querySelector('#prefsBody [data-k^="p-sess-"] .here')?.closest("[data-k]").querySelector("button");
	  (await until(btn)).click();
	  const q = await until(asked);
	  setTimeout(() => document.querySelector("#ask .yes").click(), 50);
	  return q;
	};`
	const also = "If you signed in with your Asterfield account, this browser signs out of it too, and so do the sites and agents connected from here."
	for _, everywhere := range []bool{false, true} {
		for _, w := range []int64{1440, 390} {
			name := fmt.Sprintf("everywhere %v at %d", everywhere, w)
			f.with(func() {
				f.out, f.allOut, through, f.outSays = false, false, 0, map[string]any{"account": "/account/end_session?id_token_hint=x"}
			})
			ctx := browser(t, ts.URL, w, 844, w < 960)
			q := js[map[string]any](t, ctx, leave+pageHelpers+accountHelpers+press+fmt.Sprintf(`return await out(%v);`, everywhere))
			if q["text"] != also {
				t.Errorf("%s: the question says %q", name, q["text"])
			}
			reloaded(t, ctx)
			got := js[map[string]any](t, ctx, pageHelpers+`
			const say = await until(() => document.querySelector(".toast")?.textContent);
			return { say, url: location.pathname + location.search, signin: vis(document.querySelector("#top .signin")), left: sessionStorage.getItem("framy.out") };`)
			f.with(func() {
				if got["say"] != "You signed out." || got["url"] != "/" || got["signin"] != true || got["left"] != nil || through != 1 {
					t.Errorf("%s: back from the account %d times: %v", name, through, got)
				}
			})
			noErrors(t, ctx)

			// The account does not answer.
			f.with(func() { f.out, f.allOut, f.outSays = false, false, map[string]any{"account_open": true} })
			ctx = browser(t, ts.URL, w, 844, w < 960)
			got = js[map[string]any](t, ctx, pageHelpers+accountHelpers+press+fmt.Sprintf(`
			await out(%v);
			const open = await until(() => asked()?.btns === "Got it" && asked());
			await wait();
			const at = document.querySelector("#ask .box").getBoundingClientRect(), fits = at.left >= 0 && at.right <= innerWidth && at.top >= 0 && at.bottom <= innerHeight;
			const signin = vis(document.querySelector("#top .signin")), sheet = !!document.querySelector(".sheet:not([hidden])");
			document.querySelector("#ask .yes").click();
			await wait();
			return { ...open, fits, signin, sheet, gone: !asked(), toast: document.querySelector(".toast")?.textContent || "" };`, everywhere))
			if got["title"] != "Your Asterfield account is still open" || !strings.Contains(got["text"].(string), "You are out of framy.") || !strings.Contains(got["text"].(string), "sign out at account.test as well") ||
				got["fits"] != true || got["signin"] != true || got["sheet"] != false || got["gone"] != true || got["toast"] != "" {
				t.Errorf("%s, with the account down: %v", name, got)
			}
			noErrors(t, ctx)
		}
	}

	// A session from before the account: nothing more to do.
	f.with(func() { f.out, f.allOut, through, f.outSays = false, false, 0, nil })
	ctx := browser(t, ts.URL, 1440, 900, false)
	got := js[map[string]any](t, ctx, pageHelpers+accountHelpers+press+`await out(false); return { say: await until(() => document.querySelector(".toast")?.textContent), asked: !!asked() };`)
	if got["say"] != "You signed out." || got["asked"] != false || through != 0 {
		t.Errorf("a session from before the account: %v", got)
	}

	// The site that signs in with Telegram says nothing of an account.
	plain := &fakePrefs{}
	ctx = browser(t, fakeSite(t, plain.mount).URL, 1440, 900, false)
	if q := js[map[string]any](t, ctx, pageHelpers+accountHelpers+press+`return await out(false);`); q["text"] != "" {
		t.Errorf("with Telegram Login the question says %q", q["text"])
	}
}
