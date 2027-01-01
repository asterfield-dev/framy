// SPDX-License-Identifier: Apache-2.0

//go:build browser

package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// roundSite is a site beside an Asterfield account of another origin, as far
// as a page that signs in by itself meets them: the start, the account's
// answer and the way back.
type roundSite struct {
	*httptest.Server
	mu sync.Mutex
	// went are the return_to of the silent starts, and me how often the page
	// asked who is in.
	went []string
	me   int
	// says is what the account answers: "in", "nobody", or nothing at all.
	says string
}

func newRoundSite(t *testing.T, says string) *roundSite {
	s := &roundSite{says: says}
	account := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		says := s.says
		s.mu.Unlock()
		if says == "" {
			<-r.Context().Done()
			return
		}
		http.Redirect(w, r, r.URL.Query().Get("back")+"?says="+says, http.StatusSeeOther)
	}))
	t.Cleanup(account.Close)
	// Another site for the browser: 127.0.0.1 is the page's.
	at := strings.Replace(account.URL, "127.0.0.1", "localhost", 1)
	to := ""
	s.Server = fakeSiteWith(t, func(srv *Server) {
		srv.HandleFunc("GET /auth/login", func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if to = r.URL.Query().Get("return_to"); r.URL.Query().Get("silent") == "1" {
				s.went = append(s.went, to)
			}
			http.Redirect(w, r, at+"/?back="+neturl.QueryEscape("http://"+r.Host+"/auth/asterfield/callback"), http.StatusSeeOther)
		})
		srv.HandleFunc("GET /auth/asterfield/callback", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("says") == "in" {
				http.SetCookie(w, &http.Cookie{Name: "in", Value: "1", Path: "/"})
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			http.Redirect(w, r, to, http.StatusSeeOther)
		})
		srv.HandleFunc("POST /auth/miniapp", func(w http.ResponseWriter, _ *http.Request) {
			writeTestJSON(w, http.StatusOK, map[string]any{"token": "test-token", "expires_in": 3600})
		})
		srv.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			s.me++
			s.mu.Unlock()
			if _, err := r.Cookie("in"); err != nil {
				writeTestJSON(w, http.StatusUnauthorized, map[string]any{"error": "sign_in"})
				return
			}
			writeTestJSON(w, http.StatusOK, map[string]any{"user_id": 1, "name": "Ada", "language": "en", "currency": "USD"})
		})
		srv.HandleFunc("GET /api/jobs", func(w http.ResponseWriter, _ *http.Request) {
			writeTestJSON(w, http.StatusOK, map[string]any{"jobs": []any{}})
		})
	}, nil, WithAccount(at))
	return s
}

func (s *roundSite) rounds() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.went...)
}

func (s *roundSite) wants(t *testing.T, what string, want ...string) {
	t.Helper()
	if got := s.rounds(); !reflect.DeepEqual(got, append([]string{}, want...)) {
		t.Errorf("%s: the page went round for %q, want %q", what, got, want)
	}
}

const (
	// marked is the account's mark in the browser. drew keeps whether the
	// page before this one had shown anything when it was left.
	marked = `document.cookie = "asterfield=1; path=/";`
	drew   = `if (location.hostname === "127.0.0.1") addEventListener("pagehide", () => { const a = document.querySelector("#app"); sessionStorage.setItem("drew", String(!!a && !a.hidden)); });`

	where = `
const where = () => ({ at: location.pathname + location.search + location.hash, in: !!document.querySelector("#meBtn"), out: !!document.querySelector("#top .signin"),
  toast: document.querySelector(".toast")?.textContent || "", drew: sessionStorage.getItem("drew"), went: localStorage.getItem("framy.silent") });
`
)

func whereIs(t *testing.T, ctx context.Context) map[string]any {
	t.Helper()
	return js[map[string]any](t, ctx, pageHelpers+where+`await wait(); return where();`)
}

func again(t *testing.T, ctx context.Context, before string) {
	t.Helper()
	js[bool](t, ctx, leave+before+`setTimeout(() => location.reload(), 20); return true;`)
	reloaded(t, ctx)
}

// TestBrowserSilentSignIn opens framy in a browser that is signed in to the
// account: the person is in, at the address they opened with all of it, and
// saw nothing of the way. Signed in, the page never goes round again.
func TestBrowserSilentSignIn(t *testing.T) {
	functional(t)
	s := newRoundSite(t, "in")
	ctx := browserInit(t, s.URL+"/library?a=1&b=%D1%8F#part-2", 1440, 900, false, marked+drew)
	got := whereIs(t, ctx)
	if got["at"] != "/library?a=1&b=%D1%8F#part-2" || got["in"] != true || got["toast"] != "" || got["drew"] != "false" || got["went"] != nil {
		t.Errorf("in by itself: %v", got)
	}
	s.wants(t, "in by itself", "/library?a=1&b=%D1%8F")
	if n := js[int](t, ctx, `return history.length;`); n > 2 {
		t.Errorf("the way is %d steps in the browser's history", n)
	}
	again(t, ctx, "")
	s.wants(t, "signed in", "/library?a=1&b=%D1%8F")

	// Out and in at another site within the hour: in here again.
	again(t, ctx, `document.cookie = "in=; max-age=0; path=/";`)
	if got := whereIs(t, ctx); got["in"] != true {
		t.Errorf("the second time: %v", got)
	}
	noErrors(t, ctx)
}

// TestBrowserSilentNobody: the account lets nobody in. The site opens, says
// nothing, and does not go round again before an hour is over.
func TestBrowserSilentNobody(t *testing.T) {
	functional(t)
	s := newRoundSite(t, "nobody")
	ctx := browserInit(t, s.URL+"/?a=1#b", 390, 844, true, marked+drew)
	got := whereIs(t, ctx)
	if got["at"] != "/?a=1#b" || got["out"] != true || got["toast"] != "" || got["drew"] != "false" || got["went"] == nil {
		t.Errorf("nobody: %v", got)
	}
	again(t, ctx, "")
	s.wants(t, "within the hour", "/?a=1")
	again(t, ctx, `localStorage.setItem("framy.silent", Date.now() - 3601e3);`)
	s.wants(t, "an hour later", "/?a=1", "/?a=1")
	noErrors(t, ctx)
}

// TestBrowserSilentStays: everybody the page does not send anywhere, and who
// waits for nothing more than before.
func TestBrowserSilentStays(t *testing.T) {
	functional(t)
	const noStorage = `Storage.prototype.setItem = function () { throw new DOMException("no", "QuotaExceededError"); };`
	const lostStorage = `Storage.prototype.setItem = function () {};`
	for _, c := range []struct{ what, path, init string }{
		{"no mark", "/library", ""},
		{"another mark", "/library", `document.cookie = "asterfield=0; path=/"; document.cookie = "xasterfield=1; path=/";`},
		{"signed in", "/library", marked + `document.cookie = "in=1; path=/";`},
		{"nowhere to remember it", "/library", marked + noStorage},
		{"a memory that forgets", "/library", marked + lostStorage},
		{"a press has just ended", "/?sign_in=cancelled", marked},
		{"a terminal asks", "/link?c=KXWP-RTMB", marked},
		{"an address the server would not take", "/?a=" + strings.Repeat("x", 520), marked},
	} {
		s := newRoundSite(t, "in")
		ctx := browserInit(t, s.URL+c.path, 1440, 900, false, c.init)
		got := whereIs(t, ctx)
		s.wants(t, c.what)
		if c.path == "/?sign_in=cancelled" && got["toast"] == "" {
			t.Errorf("%s: nothing is said of it", c.what)
		}
		s.mu.Lock()
		if s.me != 1 {
			t.Errorf("%s: asked who is in %d times", c.what, s.me)
		}
		s.mu.Unlock()
		noErrors(t, ctx)
	}

	// Without the account there is nowhere to go.
	f := newFakeLink()
	f.out = true
	ts := fakeSiteWith(t, f.mount, nil)
	ctx := browserInit(t, ts.URL+"/library", 1440, 900, false, marked)
	whereIs(t, ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.logins) != 0 {
		t.Errorf("without the account: %q", f.logins)
	}

	// The Mini App signs in with what Telegram gave it.
	s := newRoundSite(t, "in")
	ctx = miniBrowser(t, s.URL)
	again(t, ctx, marked)
	s.wants(t, "the Mini App")
}

// TestBrowserSilentKeepsTheComposer: what waits for the page to come back (a
// language picked, a press of Sign in) is there after the way round.
func TestBrowserSilentKeepsTheComposer(t *testing.T) {
	functional(t)
	s := newRoundSite(t, "in")
	ctx := browser(t, s.URL+"/", 1440, 900, false)
	js[bool](t, ctx, pageHelpers+`
	const p = document.querySelector("#prompt");
	p.value = "a red kite"; p.dispatchEvent(new Event("input"));
	const cv = document.createElement("canvas"); cv.width = 64; cv.height = 36;
	cv.getContext("2d").fillRect(0, 0, 64, 36);
	const png = await new Promise((r) => cv.toBlob(r, "image/png"));
	const dt = new DataTransfer(); dt.items.add(new File([png], "kite.png", { type: "image/png" }));
	const inp = document.querySelector("#file"); inp.files = dt.files; inp.dispatchEvent(new Event("change", { bubbles: true }));
	await until(() => document.querySelector("#files .thumb"));
	await wait();
	// They signed in to another site meanwhile.
	`+marked+`
	const sel = document.querySelector(".top .glang select");
	sel.value = "de"; `+leave+` sel.dispatchEvent(new Event("change"));
	return true;`)
	reloaded(t, ctx)
	got := js[map[string]any](t, ctx, pageHelpers+`
	await until(() => document.querySelector("#files .thumb img")?.naturalWidth > 0);
	return { in: !!document.querySelector("#meBtn"), prompt: document.querySelector("#prompt").value, files: document.querySelectorAll("#files .thumb").length, toast: document.querySelector(".toast")?.textContent || "" };`)
	if got["in"] != true || got["prompt"] != "a red kite" || got["files"] != 1.0 || got["toast"] != "" {
		t.Errorf("after the way round: %v", got)
	}
	s.wants(t, "after the language", "/")
	noErrors(t, ctx)
}

// TestBrowserSilentHangs: the account takes the browser and says nothing. The
// site opens all the same.
func TestBrowserSilentHangs(t *testing.T) {
	functional(t)
	s := newRoundSite(t, "")
	began := time.Now()
	ctx := browserInit(t, s.URL+"/?a=1#b", 1440, 900, false, marked)
	got := whereIs(t, ctx)
	if got["at"] != "/?a=1#b" || got["out"] != true || got["toast"] != "" {
		t.Errorf("without the account: %v", got)
	}
	if took := time.Since(began); took < 7*time.Second {
		t.Errorf("the page waited %v: it did not go", took)
	}
	s.wants(t, "once", "/?a=1")
	noErrors(t, ctx)
}
