// SPDX-License-Identifier: Apache-2.0

//go:build browser

package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// fakeLink is the server of a device sign-in, as internal/auth answers it
// (docs/agents.md, Sign-in): one code, KXWP-RTMB, that the person confirms.
// It stands on the fake of the settings, which knows who is signed in; out
// starts it signed out, and Telegram's sign-in is the redirect that signs
// the person in again.
type fakeLink struct {
	fakePrefs
	label, client        string
	country, yourCountry string
	// state is the code's: "pending", "approved" or "denied" (answered, and
	// the CLI has not taken it yet), "taken" (the CLI took the answer, so the
	// code is gone) or "" (no such code).
	state string
	// shown is what GET answers instead of the request, when not 0.
	shown                  int
	approves, denies, gets int
	// lose makes the first answer of that kind ("approve" or "deny") reach
	// the server and come back 503, and the CLI take it before the person
	// presses again when taken is set: what the page sees is a failure, and
	// the next press an answer the server has already given.
	lose   string
	taken  bool
	logins []string
	// refuse answers every approval and denial with that status.
	refuse int
}

const linkCode = "KXWP-RTMB"

func newFakeLink() *fakeLink {
	return &fakeLink{label: "Claude Code on MacBook-Pro", client: "framy-cli/0.1.0-alpha.12", country: "DE", yourCountry: "DE", state: "pending"}
}

func (f *fakeLink) mount(srv *Server) {
	f.fakePrefs.mount(srv)
	known := func(r *http.Request) bool {
		return strings.ReplaceAll(strings.ToUpper(r.PathValue("code")), "-", "") == strings.ReplaceAll(linkCode, "-", "")
	}
	srv.HandleFunc("GET /api/device/{code}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.gets++
		switch {
		case f.out:
			writeTestJSON(w, http.StatusUnauthorized, map[string]any{"error": "sign_in"})
		case f.shown != 0:
			writeTestJSON(w, f.shown, map[string]any{"error": "rate_limited"})
		case !known(r) || f.state != "pending":
			writeTestJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		default:
			writeTestJSON(w, http.StatusOK, map[string]any{"user_code": linkCode, "label": f.label, "client": f.client, "country": f.country,
				"your_country": f.yourCountry, "created_at": time.Now().UTC(), "expires_at": time.Now().Add(10 * time.Minute).UTC()})
		}
	})
	answer := func(kind, state string, count *int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			defer f.mu.Unlock()
			*count++
			switch {
			case f.out:
				writeTestJSON(w, http.StatusUnauthorized, map[string]any{"error": "sign_in"})
			case f.refuse != 0:
				writeTestJSON(w, f.refuse, map[string]any{"error": "rate_limited"})
			case !known(r) || f.state == "" || f.state == "taken":
				writeTestJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
			case f.state == state:
				w.WriteHeader(http.StatusNoContent)
			case f.state != "pending":
				writeTestJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
			case f.lose == kind:
				f.lose = ""
				f.state = state
				if f.taken {
					f.state = "taken"
				}
				writeTestJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "unavailable"})
			default:
				f.state = state
				w.WriteHeader(http.StatusNoContent)
			}
		}
	}
	srv.HandleFunc("POST /api/device/{code}/approve", answer("approve", "approved", &f.approves))
	srv.HandleFunc("POST /api/device/{code}/deny", answer("deny", "denied", &f.denies))
	// Telegram's sign-in, done at once: the person comes back to return_to.
	srv.HandleFunc("GET /auth/login", func(w http.ResponseWriter, r *http.Request) {
		to := r.URL.Query().Get("return_to")
		f.mu.Lock()
		f.logins = append(f.logins, to)
		f.out = false
		f.mu.Unlock()
		if !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") {
			to = "/"
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	})
}

const linkHelpers = `
const lk = () => document.querySelector("#link");
const rows = () => [...lk().querySelectorAll(".srow")].map((r) => ({ title: r.querySelector(".l b")?.textContent, lines: [...r.querySelectorAll(".l > span")].map((x) => x.textContent), bad: r.classList.contains("bad") }));
const acts = () => [...lk().querySelectorAll(".lact button")].map((b) => b.textContent.trim());
const press = (label) => [...lk().querySelectorAll("button")].find((b) => b.textContent.trim() === label);
const pending = () => until(() => lk() && !lk().hidden && lk().querySelector(".lcode"));
const said = () => lk().querySelector(".lerr")?.textContent || "";
const told = () => lk().querySelector(".lsay")?.textContent || "";
// What sticks out of the page, sideways.
const out = () => [...lk().querySelectorAll("*")].filter(vis).filter((el) => { const r = el.getBoundingClientRect(); return r.left < -0.5 || r.right > innerWidth + 0.5; }).map((el) => el.tagName + "." + el.className);
`

func link(t *testing.T, ctx context.Context, body string) map[string]any {
	t.Helper()
	return js[map[string]any](t, ctx, pageHelpers+linkHelpers+body)
}

// TestBrowserLink checks the page where a device is confirmed: what the
// device says is shown as text and as its own words, the countries and the
// code stand beside it, and one press connects it. At phone width and wide.
func TestBrowserLink(t *testing.T) {
	functional(t)
	for _, c := range []struct {
		w, h  int64
		phone bool
	}{{390, 844, true}, {1440, 900, false}} {
		t.Run(fmt.Sprint(c.w), func(t *testing.T) {
			f := newFakeLink()
			// A label is the device's to write: tags in it stay text.
			f.label = `Claude <img src=x onerror=alert(1)> on MacBook`
			ts := fakeSite(t, f.mount)
			ctx := browserAs(t, ts.URL+"/link?c="+linkCode, c.w, c.h, opened{phone: c.phone})
			s := link(t, ctx, `
			await pending();
			await wait();
			const size = press("Connect").getBoundingClientRect();
			return { title: document.title, view: document.querySelector("#app").dataset.view, create: document.querySelector("#create").hidden, h1: lk().querySelector("h1").textContent,
			  groups: [...lk().querySelectorAll(".group")].map((g) => g.textContent), rows: rows(), acts: acts(), imgs: lk().querySelectorAll("img").length,
			  dir: getComputedStyle(lk().querySelector(".lcode bdi")).direction, h: Math.round(size.height), out: out(), page: document.documentElement.scrollWidth - innerWidth,
			  tab: document.querySelector(".tab[aria-current]")?.textContent || "" };`)
			rows := fmt.Sprint(s["rows"])
			want := "[map[bad:false lines:[framy-cli/0.1.0-alpha.12] title:Claude <img src=x onerror=alert(1)> on MacBook] " +
				"map[bad:false lines:[Your browser: Germany] title:Request from: Germany] " +
				"map[bad:false lines:[Check that this code matches the one in your terminal] title:KXWP-RTMB]]"
			if s["title"] != "Connect a device · framy" || s["view"] != "link" || s["create"] != true || s["h1"] != "Connect a device" ||
				fmt.Sprint(s["groups"]) != "[The device says]" || rows != want || fmt.Sprint(s["acts"]) != "[Connect Deny]" || s["imgs"].(float64) != 0 ||
				s["dir"] != "ltr" || s["h"].(float64) < 44 || len(s["out"].([]any)) > 0 || s["page"].(float64) > 0 || s["tab"] != "" {
				t.Errorf("the page: %v", s)
			}

			// Opening the page sends nothing but the read, and opening it again does the same.
			f.with(func() {
				if f.approves != 0 || f.denies != 0 || f.gets != 1 {
					t.Errorf("after opening: %d reads, %d approvals, %d denials", f.gets, f.approves, f.denies)
				}
			})
			js[bool](t, ctx, leave+`location.reload(); return true;`)
			reloaded(t, ctx)
			link(t, ctx, `await pending();`)
			f.with(func() {
				if f.approves != 0 || f.denies != 0 || f.gets != 2 {
					t.Errorf("after opening again: %d reads, %d approvals, %d denials", f.gets, f.approves, f.denies)
				}
			})

			// One press connects it, and the page says the device is.
			s = link(t, ctx, `
			press("Connect").click();
			await until(() => rows()[0]?.title === "Device connected");
			await wait(100);
			return { rows: rows(), acts: acts(), said: said() };`)
			if fmt.Sprint(s["rows"]) != "[map[bad:false lines:[You can go back to the terminal] title:Device connected]]" || fmt.Sprint(s["acts"]) != "[]" || s["said"] != "" {
				t.Errorf("after Connect: %v", s)
			}
			f.with(func() {
				if f.approves != 1 || f.denies != 0 || f.state != "approved" {
					t.Errorf("approved %d times, denied %d, state %q", f.approves, f.denies, f.state)
				}
			})
			noErrors(t, ctx)
		})
	}
}

// TestBrowserLinkAnswers checks Deny, a press that is sent twice at once,
// and a second press after an answer that did not come back: the same
// answer again is no error, and a code the CLI has taken meanwhile reads
// as done and not as a code that did not work.
func TestBrowserLinkAnswers(t *testing.T) {
	functional(t)
	// Deny.
	f := newFakeLink()
	ts := fakeSite(t, f.mount)
	ctx := browser(t, ts.URL+"/link?c="+linkCode, 390, 844, true)
	s := link(t, ctx, `
	await pending();
	press("Deny").click();
	await until(() => rows()[0]?.title === "Device refused");
	return { rows: rows(), acts: acts() };`)
	if fmt.Sprint(s["rows"]) != "[map[bad:false lines:[] title:Device refused]]" || fmt.Sprint(s["acts"]) != "[]" {
		t.Errorf("after Deny: %v", s)
	}
	f.with(func() {
		if f.denies != 1 || f.approves != 0 || f.state != "denied" {
			t.Errorf("denied %d times, approved %d, state %q", f.denies, f.approves, f.state)
		}
	})
	noErrors(t, ctx)

	// Two presses at once send one answer.
	f = newFakeLink()
	ts = fakeSite(t, f.mount)
	ctx = browser(t, ts.URL+"/link?c="+linkCode, 1440, 900, false)
	s = link(t, ctx, `
	await pending();
	const b = press("Connect");
	b.click(); b.click();
	await until(() => rows()[0]?.title === "Device connected");
	await wait();
	return { rows: rows() };`)
	f.with(func() {
		if f.approves != 1 {
			t.Errorf("two presses sent %d answers: %v", f.approves, s)
		}
	})

	// The answer reached the server and its reply did not come back: the page
	// says so and keeps the buttons, and the same press again is answered 204.
	f = newFakeLink()
	f.lose = "approve"
	ts = fakeSite(t, f.mount)
	ctx = browser(t, ts.URL+"/link?c="+linkCode, 390, 844, true)
	s = link(t, ctx, `
	await pending();
	press("Connect").click();
	await until(() => said());
	const failed = { said: said(), acts: acts() };
	press("Connect").click();
	await until(() => rows()[0]?.title === "Device connected");
	return { failed, rows: rows(), said: said() };`)
	if fmt.Sprint(s["failed"]) != "map[acts:[Connect Deny] said:Something went wrong (unavailable). Try again.]" ||
		fmt.Sprint(s["rows"]) != "[map[bad:false lines:[You can go back to the terminal] title:Device connected]]" || s["said"] != "" {
		t.Errorf("a press that came back failed: %v", s)
	}
	f.with(func() {
		if f.approves != 2 {
			t.Errorf("answers sent: %d", f.approves)
		}
	})

	// The same, and the CLI took the answer before the second press: the code
	// is 404 by then. Whether the answer was heard or the code expired
	// unheard is not known, so the page says to look at the terminal: not
	// "connected", and not "did not work", with either answer pressed second.
	for _, c := range []struct {
		second string
		taken  bool
	}{{"Connect", true}, {"Deny", true}, {"Deny", false}} {
		second := c.second
		f = newFakeLink()
		f.lose, f.taken = "approve", c.taken
		ts = fakeSite(t, f.mount)
		ctx = browser(t, ts.URL+"/link?c="+linkCode, 1440, 900, false)
		s = link(t, ctx, `
		await pending();
		press("Connect").click();
		await until(() => said());
		press("`+second+`").click();
		await until(() => told());
		await wait(100);
		return { rows: rows(), told: told(), acts: acts() };`)
		if s["told"] != "Check your terminal. If the device is connected, you can end it in Devices and agents." || fmt.Sprint(s["rows"]) != "[]" || fmt.Sprint(s["acts"]) != "[]" {
			t.Errorf("%+v: %v", c, s)
		}
		noErrors(t, ctx)
	}

	// A 404 to a first press is a code that no longer works.
	f = newFakeLink()
	ts = fakeSite(t, f.mount)
	ctx = browser(t, ts.URL+"/link?c="+linkCode, 390, 844, true)
	link(t, ctx, `await pending();`)
	f.with(func() { f.state = "taken" })
	s = link(t, ctx, `
	press("Deny").click();
	await until(() => rows()[0]?.title === "This code did not work");
	return { rows: rows() };`)
	if !strings.Contains(fmt.Sprint(s["rows"]), "lines:[The code is wrong or has expired. Run framy login again to get a new one.]") {
		t.Errorf("a code gone before the press: %v", s)
	}
	noErrors(t, ctx)
}

// TestBrowserLinkGone checks a code the server does not know, one that is
// answered or has expired (all 404), and a limit that makes the page ask
// again.
func TestBrowserLinkGone(t *testing.T) {
	functional(t)
	for _, c := range []struct{ w, h int64 }{{390, 844}, {1440, 900}} {
		f := newFakeLink()
		f.state = ""
		ts := fakeSite(t, f.mount)
		ctx := browser(t, ts.URL+"/link?c="+linkCode, c.w, c.h, c.w < 600)
		s := link(t, ctx, `
		await until(() => lk() && !lk().hidden && rows().length);
		await wait();
		return { rows: rows(), acts: acts(), out: out(), page: document.documentElement.scrollWidth - innerWidth };`)
		if fmt.Sprint(s["rows"]) != "[map[bad:false lines:[The code is wrong or has expired. Run framy login again to get a new one.] title:This code did not work]]" ||
			fmt.Sprint(s["acts"]) != "[]" || len(s["out"].([]any)) > 0 || s["page"].(float64) > 0 {
			t.Errorf("at %d, a code the server does not know: %v", c.w, s)
		}
		noErrors(t, ctx)
	}

	// Too many tries: the line of the limit, and Try again asks once more.
	f := newFakeLink()
	f.shown = http.StatusTooManyRequests
	ts := fakeSite(t, f.mount)
	ctx := browser(t, ts.URL+"/link?c="+linkCode, 390, 844, true)
	s := link(t, ctx, `
	await until(() => said());
	const first = { said: said(), acts: acts() };
	return first;`)
	if s["said"] != "framy is busy right now. Try again in a minute." || fmt.Sprint(s["acts"]) != "[Try again]" {
		t.Errorf("over the limit: %v", s)
	}
	f.with(func() { f.shown = 0 })
	s = link(t, ctx, `
	press("Try again").click();
	await pending();
	return { rows: rows().length, acts: acts() };`)
	if s["rows"].(float64) != 3 || fmt.Sprint(s["acts"]) != "[Connect Deny]" {
		t.Errorf("after Try again: %v", s)
	}
	noErrors(t, ctx)
}

// TestBrowserLinkCountries checks the line of the countries: the request's
// beside the browser's, in the page's language, and a plain warning when
// they differ or either is not known; none when they match or neither is known.
func TestBrowserLinkCountries(t *testing.T) {
	functional(t)
	for _, c := range []struct {
		country, yours, lang string
		want                 string
	}{
		{"DE", "DE", "", "[map[bad:false lines:[Your browser: Germany] title:Request from: Germany]]"},
		{"DE", "US", "", "[map[bad:true lines:[Your browser: United States The countries differ. Connect only if you recognize this device.] title:Request from: Germany]]"},
		{"DE", "US", "ru", "[map[bad:true lines:[Твой браузер: Соединенные Штаты Страны не совпадают. Подключай, только если узнаёшь это устройство.] title:Запрос из страны: Германия]]"},
		{"DE", "US", "be", "[map[bad:true lines:[Твой браўзер: Злучаныя Штаты Амерыкі Краіны не супадаюць. Падключай, толькі калі пазнаеш гэту прыладу.] title:Запыт з краіны: Германія]]"},
		{"T1", "DE", "", "[map[bad:true lines:[Your browser: Germany The countries differ. Connect only if you recognize this device.] title:Request from: Tor]]"},
		// One side not known is not a match: the row warns and says "?" for it.
		{"", "DE", "", "[map[bad:true lines:[Your browser: Germany The countries differ. Connect only if you recognize this device.] title:Request from: ?]]"},
		{"DE", "", "", "[map[bad:true lines:[Your browser: ? The countries differ. Connect only if you recognize this device.] title:Request from: Germany]]"},
		{"", "", "", "[]"},
	} {
		f := newFakeLink()
		f.country, f.yourCountry = c.country, c.yours
		ts := fakeSite(t, f.mount)
		if c.lang != "" {
			f.with(func() { f.language, f.langPick = c.lang, true })
		}
		ctx := browserAs(t, ts.URL+"/link?c="+linkCode, 390, 844, opened{phone: true, lang: c.lang})
		s := link(t, ctx, `
		await pending();
		await wait();
		return { from: rows().filter((r) => r.title !== "KXWP-RTMB").slice(1), rtl: document.dir };`)
		if got := fmt.Sprint(s["from"]); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
		noErrors(t, ctx)
	}
}

// TestBrowserLinkSignIn checks a person who is not signed in: the page asks
// to sign in with Telegram, and after it comes back to the same page with the
// same code, from the page's button and from the header's alike. Without a
// code in the address the page asks for it.
func TestBrowserLinkSignIn(t *testing.T) {
	functional(t)
	for _, c := range []struct{ w, h int64 }{{390, 844}, {1440, 900}} {
		for _, via := range []string{`document.querySelector("#link .lact .primary")`, `document.querySelector("#top .signin")`} {
			f := newFakeLink()
			f.out = true
			ts := fakeSite(t, f.mount)
			ctx := browser(t, ts.URL+"/link?c="+linkCode, c.w, c.h, c.w < 600)
			s := link(t, ctx, `
			await until(() => lk() && !lk().hidden && lk().querySelector(".lsay"));
			await wait();
			return { h1: lk().querySelector("h1").textContent, say: lk().querySelector(".lsay").textContent, acts: acts(), rows: rows().length, out: out() };`)
			if s["h1"] != "Connect a device" || s["say"] != "Sign in to connect the device." || fmt.Sprint(s["acts"]) != "[Sign in with Telegram]" || s["rows"].(float64) != 0 || len(s["out"].([]any)) > 0 {
				t.Errorf("signed out: %v", s)
			}
			js[bool](t, ctx, leave+via+`.click(); return true;`)
			reloaded(t, ctx)
			s = link(t, ctx, `
			await pending();
			return { path: location.pathname + location.search, rows: rows().length, acts: acts(), code: lk().querySelector(".lcode").textContent };`)
			f.with(func() {
				if len(f.logins) != 1 || f.logins[0] != "/link?c="+linkCode {
					t.Errorf("signed in through %s with return_to %q", via, f.logins)
				}
			})
			if s["path"] != "/link?c="+linkCode || s["rows"].(float64) != 3 || fmt.Sprint(s["acts"]) != "[Connect Deny]" || s["code"] != linkCode {
				t.Errorf("back from Telegram: %v", s)
			}
			noErrors(t, ctx)
		}
	}
}

// TestBrowserLinkCode checks the page opened with no code in its address:
// it asks for the code, takes it as it is typed (either case, with or
// without the dash), and refuses what cannot be one without asking the server.
func TestBrowserLinkCode(t *testing.T) {
	functional(t)
	f := newFakeLink()
	ts := fakeSite(t, f.mount)
	ctx := browser(t, ts.URL+"/link", 390, 844, true)
	s := link(t, ctx, `
	await until(() => lk() && !lk().hidden && lk().querySelector("form.lform"));
	await wait(100);
	const input = lk().querySelector("input");
	const first = { say: lk().querySelector(".lsay").textContent, focus: document.activeElement === input, label: input.getAttribute("aria-label"), next: lk().querySelector("form button").textContent };
	// Letters the server never makes (a vowel, a digit) are no code.
	input.value = "ABCD-1234";
	lk().querySelector("form").requestSubmit();
	await wait(100);
	first.bad = lk().querySelector("input").getAttribute("aria-invalid");
	first.still = !!lk().querySelector("form.lform");
	return first;`)
	f.with(func() {
		if s["say"] != "Enter the code your terminal shows." || s["focus"] != true || s["label"] != "Code" || s["next"] != "Next" ||
			s["bad"] != "true" || s["still"] != true || f.gets != 0 {
			t.Errorf("without a code: %v, asked the server %d times", s, f.gets)
		}
	})
	if m := link(t, ctx, `return { m: lk().querySelector("input").getAttribute("maxlength") };`)["m"]; m != "16" {
		t.Errorf("maxlength %q cuts a pasted code with spaces around it", m)
	}
	s = link(t, ctx, `
	lk().querySelector("input").value = " \tkxwp rtmb ";
	lk().querySelector("form").requestSubmit();
	await pending();
	return { path: location.pathname + location.search, rows: rows().length, code: lk().querySelector(".lcode").textContent, title: document.title };`)
	if s["path"] != "/link?c="+linkCode || s["rows"].(float64) != 3 || s["code"] != linkCode || s["title"] != "Connect a device · framy" {
		t.Errorf("a typed code: %v", s)
	}
	noErrors(t, ctx)
}

// TestBrowserLinkArabic checks a page that reads from the right with a long
// label: the device's words keep their own direction, nothing sticks out at
// either width, and a label of one long word breaks instead of widening the
// page.
func TestBrowserLinkArabic(t *testing.T) {
	functional(t)
	arabic := "وكيل ذكاء اصطناعي يعمل على حاسوب المكتب في الطابق الثاني"
	if n := len([]rune(arabic)); n > 64 {
		t.Fatalf("the label has %d characters, a device may send 64", n)
	}
	for _, c := range []struct {
		w, h  int64
		phone bool
		label string
		rtl   bool
	}{
		{390, 844, true, arabic, true},
		{1440, 900, false, arabic, true},
		{390, 844, true, strings.Repeat("A", 64), false},
		{360, 640, true, "Claude Code في MacBook", false},
	} {
		f := newFakeLink()
		f.label, f.client, f.yourCountry = c.label, "framy-cli/0.1.0-alpha.12", "US"
		ts := fakeSite(t, f.mount)
		f.with(func() { f.language, f.langPick = "ar", true })
		ctx := browserAs(t, ts.URL+"/link?c="+linkCode, c.w, c.h, opened{phone: c.phone, lang: "ar"})
		s := link(t, ctx, `
		await pending();
		await wait();
		const own = lk().querySelector(".srow bdi");
		return { dir: document.dir, rtl: own.matches(":dir(rtl)"), label: own.textContent, from: rows()[1].title, acts: acts(), out: out(), page: document.documentElement.scrollWidth - innerWidth,
		  code: lk().querySelector(".lcode").textContent, codeDir: getComputedStyle(lk().querySelector(".lcode bdi")).direction,
		  h1At: Math.round(lk().querySelector("h1").getBoundingClientRect().right), edge: lk().getBoundingClientRect().right };`)
		if s["dir"] != "rtl" || s["rtl"] != c.rtl || s["label"] != c.label || len(s["out"].([]any)) > 0 || s["page"].(float64) > 0 ||
			s["code"] != linkCode || s["codeDir"] != "ltr" || fmt.Sprint(s["acts"]) != "[ربط رفض]" || !strings.Contains(s["from"].(string), "ألمانيا") {
			t.Errorf("%+v: %v", c, s)
		}
		noErrors(t, ctx)
	}
}

// TestBrowserLinkRefused checks an answer the server refuses: a session that
// ended while the page was open (401) goes back to the sign-in with a toast,
// and a limit (429) leaves the code and both buttons for another press.
func TestBrowserLinkRefused(t *testing.T) {
	functional(t)
	f := newFakeLink()
	ts := fakeSite(t, f.mount)
	ctx := browser(t, ts.URL+"/link?c="+linkCode, 390, 844, true)
	link(t, ctx, `await pending();`)
	f.with(func() { f.out = true })
	s := link(t, ctx, `
	press("Connect").click();
	await until(() => told() && !lk().querySelector(".lcode"));
	return { told: told(), acts: acts(), rows: rows().length, toast: document.querySelector(".toast")?.textContent || "" };`)
	if s["told"] != "Sign in to connect the device." || fmt.Sprint(s["acts"]) != "[Sign in with Telegram]" || s["rows"].(float64) != 0 || s["toast"] == "" {
		t.Errorf("an answer after the session ended: %v", s)
	}
	noErrors(t, ctx)

	f = newFakeLink()
	ts = fakeSite(t, f.mount)
	ctx = browser(t, ts.URL+"/link?c="+linkCode, 1440, 900, false)
	link(t, ctx, `await pending();`)
	f.with(func() { f.refuse = http.StatusTooManyRequests })
	s = link(t, ctx, `
	press("Deny").click();
	await until(() => said());
	await wait(100);
	return { said: said(), acts: acts(), rows: rows().length, off: [...lk().querySelectorAll(".lact button")].map((b) => b.disabled) };`)
	if s["said"] != "framy is busy right now. Try again in a minute." || fmt.Sprint(s["acts"]) != "[Connect Deny]" || s["rows"].(float64) != 3 || fmt.Sprint(s["off"]) != "[false false]" {
		t.Errorf("an answer over the limit: %v", s)
	}
	f.with(func() { f.refuse = 0 })
	link(t, ctx, `press("Deny").click(); await until(() => rows()[0]?.title === "Device refused");`)
	f.with(func() {
		if f.denies != 2 || f.state != "denied" {
			t.Errorf("denied %d times, state %q", f.denies, f.state)
		}
	})
	noErrors(t, ctx)
}

// TestBrowserLinkLanguages checks the page in all sixteen languages at phone
// width: nothing sticks out, and no button is shorter than its own text (a
// label that wraps makes the button taller, not clipped).
func TestBrowserLinkLanguages(t *testing.T) {
	functional(t)
	for _, lang := range []string{"en", "ru", "uk", "es", "fr", "de", "it", "pl", "cs", "tr", "sv", "be", "ca", "zh", "ja", "ar"} {
		f := newFakeLink()
		f.yourCountry = "US"
		ts := fakeSite(t, f.mount)
		f.with(func() { f.language, f.langPick = lang, true })
		ctx := browserAs(t, ts.URL+"/link?c="+linkCode, 360, 740, opened{phone: true, lang: lang})
		s := link(t, ctx, `
		await pending();
		await wait();
		const bs = [...lk().querySelectorAll(".lact button")];
		return { out: out(), page: document.documentElement.scrollWidth - innerWidth, rows: rows().length, bad: rows().filter((r) => r.bad).length,
		  clipped: bs.filter((b) => b.scrollHeight > b.clientHeight + 1 || b.getBoundingClientRect().height < 47.5).length, acts: bs.length,
		  empty: [...lk().querySelectorAll("h1, .srow b, button")].filter((x) => !x.textContent.trim()).length };`)
		if len(s["out"].([]any)) > 0 || s["page"].(float64) > 0 || s["rows"].(float64) != 3 || s["bad"].(float64) != 1 || s["clipped"].(float64) != 0 || s["acts"].(float64) != 2 || s["empty"].(float64) != 0 {
			t.Errorf("%s: %v", lang, s)
		}
		noErrors(t, ctx)
	}
}

// TestBrowserLinkBlank checks what a device writes as only spaces: it is no
// name, so the page names the device by what else it sent, or "Agent".
func TestBrowserLinkBlank(t *testing.T) {
	functional(t)
	for _, c := range []struct {
		label, client, title string
		lines                string
	}{
		{"   ", "", "Agent", "[]"},
		{" \t ", "framy-cli/0.1.0", "framy-cli/0.1.0", "[]"},
		{"  Claude Code  ", "  ", "Claude Code", "[]"},
	} {
		f := newFakeLink()
		f.label, f.client = c.label, c.client
		ts := fakeSite(t, f.mount)
		ctx := browser(t, ts.URL+"/link?c="+linkCode, 390, 844, true)
		s := link(t, ctx, `await pending(); return rows()[0];`)
		if fmt.Sprint(s["title"]) != c.title || fmt.Sprint(s["lines"]) != c.lines {
			t.Errorf("%q, %q: %v", c.label, c.client, s)
		}
		noErrors(t, ctx)
	}
}

// TestBrowserDevices checks the sessions in the settings, at phone width and
// wide: the one the page runs on stands first with its tag and signs out,
// the others are ended one by one (a failed end leaves the row and says
// so), the list that did not load leaves the way out and a way to ask
// again, and the Mini App has no sign-out of its own.
func TestBrowserDevices(t *testing.T) {
	functional(t)
	for _, c := range []struct {
		w, h  int64
		phone bool
	}{{390, 844, true}, {1440, 900, false}} {
		t.Run(fmt.Sprint(c.w), func(t *testing.T) {
			f := &fakePrefs{}
			ts := fakeSite(t, f.mount)
			ctx := browser(t, ts.URL, c.w, c.h, c.phone)
			s := prefs(t, ctx, devicesHelpers+`
			document.querySelector("#meBtn").click();
			await until(() => !sheet().hidden && sess().length === 3);
			await wait();
			const groups = [...document.querySelectorAll("#prefs .group h4")].map((g) => g.textContent);
			const body = document.querySelector("#prefsBody"), w = body.getBoundingClientRect();
			const wide = [...body.querySelectorAll("button, .l")].filter(vis).filter((el) => { const r = el.getBoundingClientRect(); return r.left < w.left - 0.5 || r.right > w.right + 0.5; }).length;
			return { groups, sess: sess(), account: [...document.querySelectorAll('#prefsBody [data-k="p-out"] .sacts > button')].map((b) => b.textContent.trim()), wide,
			  label: [...body.querySelectorAll('[data-k^="p-sess-"] button')].map((b) => b.getAttribute("aria-label")) };`)
			sess := fmt.Sprint(s["sess"])
			if !strings.Contains(sess, "btns:[Sign out] id:"+sessHere) || !strings.Contains(sess, "title:macOSThis device") ||
				!strings.Contains(sess, "btns:[End] id:"+sessAgent) || !strings.Contains(sess, "title:Claude Code on MacBook-Pro") ||
				!strings.Contains(sess, "btns:[End] id:"+sessOther) || !strings.Contains(sess, "title:iPhone") ||
				strings.Index(sess, sessHere) > strings.Index(sess, sessAgent) || strings.Index(sess, sessAgent) > strings.Index(sess, sessOther) ||
				fmt.Sprint(s["groups"]) != "[Model keys Default models General Devices and agents Account]" ||
				fmt.Sprint(s["account"]) != "[Sign out everywhere]" || s["wide"].(float64) != 0 ||
				fmt.Sprint(s["label"]) != "[<nil> End Claude Code on MacBook-Pro End iPhone]" {
				t.Errorf("the list: %v", s)
			}
			// What each line says: the kind and the client, and when it began and was last used.
			s = prefs(t, ctx, devicesHelpers+`
			return { here: sess()[0].sub, agent: sess()[1].sub, other: sess()[2].sub };`)
			if !strings.HasPrefix(s["here"].(string), "Browser · ChromeSigned in ") || !strings.Contains(s["here"].(string), " · Last used ") ||
				!strings.HasPrefix(s["agent"].(string), "Agent · framy-cli/0.1.0-alpha.12Signed in ") || !strings.HasPrefix(s["other"].(string), "Browser · SafariSigned in ") {
				t.Errorf("the lines: %v", s)
			}

			// A refused end leaves the row and says so; the next press ends it.
			f.with(func() { f.endDown = 1 })
			s = prefs(t, ctx, devicesHelpers+`
			end(2).click();
			await until(() => toastText());
			const failed = { toast: toastText(), rows: sess().length, btn: sess()[2].btns };
			await wait(100);
			end(2).click();
			await until(() => sess().length === 2);
			await wait();
			return { failed, ids: sess().map((x) => x.id), toast: toastText() };`)
			if fmt.Sprint(s["failed"]) != "map[btn:[End] rows:3 toast:framy is busy right now. Try again in a minute.]" || fmt.Sprint(s["ids"]) != "["+sessHere+" "+sessAgent+"]" {
				t.Errorf("ending the other browser: %v", s)
			}
			// A refusal that is no limit gives its code, not the word for a busy server.
			f.with(func() { f.endDown, f.endStatus = 1, http.StatusForbidden })
			s = prefs(t, ctx, devicesHelpers+`
			const before = toastText();
			end(1).click();
			await until(() => toastText() && toastText() !== before);
			const refused = { toast: toastText(), rows: sess().length };
			await wait();
			return refused;`)
			if fmt.Sprint(s) != "map[rows:2 toast:Something went wrong (refused). Try again.]" {
				t.Errorf("a refused end: %v", s)
			}
			// Ending the agent's session.
			s = prefs(t, ctx, devicesHelpers+`
			end(1).click();
			await until(() => sess().length === 1);
			await wait();
			return { ids: sess().map((x) => x.id), btns: sess()[0].btns };`)
			if fmt.Sprint(s["ids"]) != "["+sessHere+"]" || fmt.Sprint(s["btns"]) != "[Sign out]" {
				t.Errorf("ending the agent: %v", s)
			}
			f.with(func() {
				if fmt.Sprint(f.ended) != "["+sessOther+" "+sessAgent+"]" {
					t.Errorf("ended on the server: %v", f.ended)
				}
			})

			// Sign out in the row of this session signs out, after the question.
			s = prefs(t, ctx, devicesHelpers+`
			btn(sheet(), "Sign out").click();
			const q = await yes();
			await until(() => sheet().hidden && document.querySelector(".signin"));
			return { q };`)
			if s["q"] != "Sign out of framy?" {
				t.Errorf("sign out: %v", s)
			}
			f.with(func() {
				if !f.out {
					t.Error("the session was not ended on the server")
				}
			})
			noErrors(t, ctx)
		})
	}

	// A list that did not load: this session is there at once with its way out, the
	// line says what failed, and Try again loads it.
	f := &fakePrefs{}
	ts := fakeSite(t, f.mount)
	f.with(func() { f.listDown = 1 })
	ctx := browser(t, ts.URL, 390, 844, true)
	s := prefs(t, ctx, devicesHelpers+`
	document.querySelector("#meBtn").click();
	await until(() => !sheet().hidden && document.querySelector('#prefsBody [data-k="p-sess-fail"]'));
	await wait();
	const failed = { sess: sess().map((x) => x.btns.join()), fail: document.querySelector('#prefsBody [data-k="p-sess-fail"]').textContent };
	btn(document.querySelector('#prefsBody [data-k="p-sess-fail"]'), "Try again").click();
	await until(() => sess().length === 3);
	await wait();
	return { failed, after: sess().length, fail: !!document.querySelector('#prefsBody [data-k="p-sess-fail"]') };`)
	if fmt.Sprint(s["failed"]) != "map[fail:Could not load the listTry again sess:[Sign out]]" || s["after"].(float64) != 3 || s["fail"] != false {
		t.Errorf("a list that did not load: %v", s)
	}
	noErrors(t, ctx)

	// The Mini App: its session is the one the page runs on, with no sign-out; an agent's
	// can be ended; and a long label of the device's own words stays in the sheet.
	f = &fakePrefs{}
	arabic := "وكيل ذكاء اصطناعي يعمل على حاسوب المكتب في الطابق الثاني"
	f.sessions = []map[string]any{
		session(sessHere, "miniapp", "iPhone", "Telegram", time.Hour, 5*time.Minute, true),
		session(sessAgent, "cli", arabic, strings.Repeat("W", 64), 48*time.Hour, time.Hour, false),
		// A name of only spaces is no name.
		session("0b6f0e3a-7c1d-4d40-9a55-2f6d8d1b7c10", "site", "  ", " ", 72*time.Hour, 0, false),
	}
	ts = fakeSite(t, f.mount)
	ctx = miniBrowser(t, ts.URL)
	s = prefs(t, ctx, devicesHelpers+`
	await until(() => window.__tg.settings);
	window.__tg.settings();
	await until(() => !sheet().hidden && sess().length === 3);
	await wait();
	const body = document.querySelector("#prefsBody"), w = body.getBoundingClientRect();
	const wide = [...body.querySelectorAll("button, .l, bdi, small")].filter(vis).filter((el) => { const r = el.getBoundingClientRect(); return r.left < w.left - 0.5 || r.right > w.right + 0.5; }).length;
	return { sess: sess().map((x) => [x.title, x.btns.join()]), wide, page: document.documentElement.scrollWidth - innerWidth };`)
	if fmt.Sprint(s["sess"]) != "[[iPhoneThis device ] ["+arabic+" End] [Browser End]]" || s["wide"].(float64) != 0 || s["page"].(float64) > 0 {
		t.Errorf("the Mini App: %v", s)
	}
	noErrors(t, ctx)
}

const devicesHelpers = `
const sess = () => [...document.querySelectorAll('#prefsBody [data-k^="p-sess-"]:not([data-k="p-sess-fail"])')].map((r) => ({ id: r.dataset.k.slice(7), title: r.querySelector(".l b").textContent,
  sub: r.querySelector(".l > span").textContent, btns: [...r.querySelectorAll(".sacts > button")].map((b) => b.textContent.trim()) }));
const end = (i) => [...document.querySelectorAll('#prefsBody [data-k^="p-sess-"]:not([data-k="p-sess-fail"])')][i].querySelector(".sacts > button");
`
