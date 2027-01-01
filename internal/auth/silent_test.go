// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/web"
)

// silently opens the address the page goes to by itself.
func (b *browser) silently(returnTo string) resp {
	return b.get("/auth/login?silent=1&return_to=" + url.QueryEscape(returnTo))
}

// isHome checks that the browser is where it was and nothing is said of it.
func isHome(t *testing.T, what string, r resp, want string) {
	t.Helper()
	if r.code != http.StatusSeeOther || r.location() != want {
		t.Errorf("%s: status %d, Location %q, want %q", what, r.code, r.location(), want)
	}
	if c := r.cookie(SessionCookie); c != nil && c.MaxAge >= 0 {
		t.Errorf("%s: a session", what)
	}
}

func (f *fakeIDP) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

func TestSilentSignIn(t *testing.T) {
	h := newHarness(t, withAccount())
	b := h.browser()
	r := b.silently("/library?kind=video")
	at, err := url.Parse(r.location())
	if err != nil || r.code != http.StatusSeeOther || !strings.HasPrefix(r.location(), h.account.URL+"/auth?") {
		t.Fatalf("status %d, Location %q", r.code, r.location())
	}
	if got := at.Query().Get("prompt"); got != "none" {
		t.Errorf("prompt %q: the account would show a page", got)
	}
	back := b.approve(r.location())
	if strings.Contains(back, "silent") {
		t.Errorf("the callback is told by its address: %s", back)
	}
	if r := b.get(back); r.location() != "/library?kind=video" {
		t.Errorf("lands at %q", r.location())
	}
	if id, ok := b.signedIn(); !ok || id != testUserID {
		t.Errorf("signed in as %d, %v", id, ok)
	}
	// A press asks for no such thing.
	if at := h.browser().startLogin("/"); strings.Contains(at, "prompt=") {
		t.Errorf("a press goes with %s", at)
	}
}

// Whatever goes wrong on the way, the person asked for nothing and hears
// nothing of it.
func TestASilentSignInSaysNothing(t *testing.T) {
	const page = "/r/12?a=1"
	refused := []string{"login_required", "interaction_required", "consent_required", "temporarily_unavailable", "access_denied", "server_error", "whatever"}
	for _, e := range refused {
		h := newHarness(t, withAccount())
		h.account.refusal = e
		b := h.browser()
		isHome(t, e, b.get(b.approve(b.silently(page).location())), page)
		if b.cookies[loginCookie] != "" {
			t.Errorf("%s: the sign-in stays in the cookie", e)
		}
	}
	for what, edit := range map[string]func(h *harness){
		"too late":              func(h *harness) { h.clock.Advance(loginLife + time.Second) },
		"the code is refused":   func(h *harness) { h.account.rejectTokens = 1 },
		"the account went down": func(h *harness) { h.account.tokenStatus = http.StatusBadGateway },
		"no Telegram": func(h *harness) {
			h.account.claims = func(c map[string]any) { delete(c, "telegram_id") }
		},
		"another nonce": func(h *harness) { h.account.claims = func(c map[string]any) { c["nonce"] = "another" } },
		"no database":   func(h *harness) { h.sessions.(*memSessions).err = errors.New("down") },
		"they signed out everywhere since": func(h *harness) {
			h.sessions.(*memSessions).outPeople[testUserID] = h.clock.Now().Add(time.Minute)
		},
	} {
		h := newHarness(t, withAccount())
		b := h.browser()
		back := b.approve(b.silently(page).location())
		edit(h)
		isHome(t, what, b.get(back), page)
	}

	// The same callback once more, as the back button brings it.
	h := newHarness(t, withAccount())
	b := h.browser()
	back := b.approve(b.silently(page).location())
	kept := b.cookies[loginCookie]
	b.get(back)
	b.cookies[loginCookie] = kept
	isHome(t, "twice", b.get(back), page)

	// A press is told as before, also one with the word in its callback.
	h = newHarness(t, withAccount())
	h.account.refusal = "access_denied"
	b = h.browser()
	if r := b.get(b.approve(b.startLogin("/")) + "&silent=1"); r.location() != "/?sign_in=cancelled" {
		t.Errorf("a press lands at %q", r.location())
	}
}

// When a browser is not to go, it is not sent: no cookie, and not a word to
// the account.
func TestASilentSignInStaysHome(t *testing.T) {
	const page = "/library"
	stays := func(what string, h *harness, b *browser) {
		t.Helper()
		asked := 0
		if h.account != nil {
			h.account.set(func() { asked = len(h.account.authRequests) })
		}
		r := b.silently(page)
		isHome(t, what, r, page)
		if r.cookie(loginCookie) != nil {
			t.Errorf("%s: a sign-in was begun", what)
		}
		if h.account != nil && len(h.account.authRequests) != asked {
			t.Errorf("%s: the account was asked", what)
		}
	}
	goes := func(what string, h *harness, b *browser) {
		t.Helper()
		if r := b.silently(page); !strings.HasPrefix(r.location(), h.account.URL+"/auth?") {
			t.Errorf("%s: stays at %q", what, r.location())
		}
	}

	h := newHarness(t)
	stays("without the account", h, h.browser())
	h = newHarness(t, withoutClient())
	stays("without any sign-in", h, h.browser())

	h = newHarness(t, withAccount())
	b := h.browser()
	b.signIn("/")
	stays("who is in already", h, b)
	if _, ok := b.signedIn(); !ok {
		t.Error("they are out now")
	}

	// Signed out here: the next way in is a press, with prompt=login.
	for _, path := range []string{"/auth/logout", "/auth/logout/all"} {
		h = newHarness(t, withAccount())
		b = h.browser()
		b.signIn("/")
		if r := b.do(http.MethodPost, path, ""); r.code != http.StatusOK {
			t.Fatal(path, r.code)
		}
		stays("after "+path, h, b)
		if at := b.startLogin("/"); !strings.Contains(at, "prompt=login") {
			t.Errorf("after %s a press goes with %s", path, at)
		}
		b.signIn("/")
		delete(b.cookies, SessionCookie)
		goes("after "+path+" and a press", h, b)
	}

	h = newHarness(t, withAccount())
	b = h.browser()
	b.signIn("/")
	h.sessions.(*memSessions).err = errors.New("down")
	h.auth.ForgetAll()
	stays("when the database is down", h, b)
}

// A browser put out from another one does not come back by itself, and comes
// back with a press. One the account put out does come back: there the person
// signed in again, or the account lets nobody in.
func TestABrowserPutOutStaysOut(t *testing.T) {
	for what, c := range map[string]struct {
		out  func(h *harness, here, there *browser)
		home bool
	}{
		"everywhere": {func(h *harness, here, _ *browser) { here.do(http.MethodPost, "/auth/logout/all", "") }, true},
		"from the list": {func(h *harness, here, there *browser) {
			hash, _ := hashToken(there.cookies[SessionCookie])
			s, _ := h.sessions.(*memSessions).row(hash)
			if r := here.do(http.MethodDelete, "/api/sessions/"+s.ID, ""); r.code != http.StatusNoContent {
				t.Fatal(r.code, r.body)
			}
		}, true},
		"with the account deleted": {func(h *harness, _, _ *browser) { _, _ = h.auth.RevokeAll(t.Context(), testUserID) }, true},
		"by the account": {func(h *harness, here, _ *browser) {
			here.h.clock.Advance(time.Minute)
			h.told(h.account.event(accountSub, eventLogout, nil))
			here.h.clock.Advance(time.Minute)
		}, false},
	} {
		h := newHarness(t, withAccount())
		here, there := h.browser(), h.browser()
		here.signIn("/")
		there.signIn("/")
		c.out(h, here, there)
		if _, ok := there.signedIn(); ok {
			t.Fatalf("%s: still in", what)
		}
		r := there.silently("/")
		if c.home {
			isHome(t, what, r, "/")
			there.signIn("/")
			if _, ok := there.signedIn(); !ok {
				t.Errorf("%s: a press does not let them in", what)
			}
			continue
		}
		if there.get(there.approve(r.location())); there.cookies[SessionCookie] == "" {
			t.Errorf("%s: %q does not let them in", what, r.location())
		}
		if _, ok := there.signedIn(); !ok {
			t.Errorf("%s: not in", what)
		}
	}
}

func TestASilentSignInNeedsAnAccountThatAnswers(t *testing.T) {
	status := func(n int) http.HandlerFunc { return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(n) } }
	for what, answer := range map[string]http.HandlerFunc{
		"a 503":              status(http.StatusServiceUnavailable),
		"the tunnel's error": status(530),
		"another page":       func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/auth", http.StatusFound) },
	} {
		h := newHarness(t, withAccount())
		h.account.health = answer
		b := h.browser()
		isHome(t, what, b.silently("/library"), "/library")
		// It is back: the answer from before is good for two seconds.
		h.account.set(func() { h.account.health = nil })
		isHome(t, what+", at once", b.silently("/library"), "/library")
		h.clock.Advance(healthFor)
		if r := b.silently("/library"); !strings.HasPrefix(r.location(), h.account.URL) {
			t.Errorf("%s: stays at %q when the account is back", what, r.location())
		}
	}

	h := newHarness(t, withAccount())
	h.account.discovery = http.StatusBadGateway
	isHome(t, "no discovery", h.browser().silently("/library"), "/library")

	h = newHarness(t, withAccount())
	h.account.Close()
	isHome(t, "nobody listens", h.browser().silently("/library"), "/library")
}

// Everybody who comes while the account hangs waits for the one question, no
// longer than it takes, and also when a press of somebody else waits for the
// account at that moment.
func TestTheAccountHangs(t *testing.T) {
	h := newHarness(t, withAccount())
	gone := make(chan struct{})
	h.account.health = func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-gone:
		}
	}
	defer close(gone)
	h.auth.account.mu.Lock()
	defer h.auth.account.mu.Unlock()

	var all sync.WaitGroup
	began := time.Now()
	for range 200 {
		all.Go(func() {
			if r := h.browser().silently("/library"); r.location() != "/library" {
				t.Errorf("sent to %q", r.location())
			}
		})
	}
	all.Wait()
	if took := time.Since(began); took < healthWait/2 || took > 3*healthWait {
		t.Errorf("200 visitors took %v", took)
	}
	h.account.set(func() {
		if h.account.healthAsked != 1 {
			t.Errorf("the account was asked %d times", h.account.healthAsked)
		}
	})
	began = time.Now()
	isHome(t, "the next one", h.browser().silently("/library"), "/library")
	if took := time.Since(began); took > healthWait/2 {
		t.Errorf("the next visitor waited %v for what is known", took)
	}
}

func TestASilentSignInWithoutMu(t *testing.T) {
	h := newHarness(t, withAccount())
	// A press waits for the account.
	h.auth.account.mu.Lock()
	defer h.auth.account.mu.Unlock()
	if r := h.browser().silently("/"); !strings.HasPrefix(r.location(), h.account.URL) {
		t.Errorf("stays at %q", r.location())
	}
}

// Over the limit nothing is said either, at the start and at the end. And the
// pages that open in one network leave its people their tries at the button.
func TestASilentSignInOverTheLimit(t *testing.T) {
	h := newHarness(t, withAccount(), func(o *harnessOpts) {
		two := web.ClassLimit{IP: web.Bucket{Rate: 0.001, Burst: 2}}
		o.limits = web.Limits{web.ClassAuth: two, web.ClassSilent: two}
	})
	b := h.browser()
	first, second := b.silently("/library"), b.silently("/library")
	isHome(t, "the third", b.silently("/library"), "/library")
	isHome(t, "the way back", b.get(b.approve(first.location())), "/library")
	for range 2 {
		if r := b.get("/auth/login"); !strings.HasPrefix(r.location(), h.account.URL) {
			t.Errorf("a press lands at %q", r.location())
		}
	}
	if r := b.get("/auth/login"); r.location() != unavailablePath {
		t.Errorf("the third press lands at %q", r.location())
	}
	if r := b.get(strings.Replace(b.approve(second.location()), "state=", "state=x", 1)); r.location() != unavailablePath {
		t.Errorf("a callback of no known sign-in lands at %q", r.location())
	}
}

// Letting a terminal in takes a press, also when the browser signed in by
// itself and lands on the page that asks.
func TestASilentSignInLetsNoTerminalIn(t *testing.T) {
	h := newHarness(t, withAccount())
	c := h.cli()
	d := c.start("framy-cli/0.1.0", "laptop")
	page := "/link?c=" + d.UserCode
	if r := c.b.get(c.b.approve(c.b.silently(page).location())); r.location() != page {
		t.Fatalf("lands at %q", r.location())
	}
	wantIn(t, c.b, testUserID, "by itself")
	c.wantPoll(d.DeviceCode, "authorization_pending")
}
