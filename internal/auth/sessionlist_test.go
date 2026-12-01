// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

const safariOnMac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15"

func (b *browser) sessions() []agentapi.Session {
	b.h.t.Helper()
	r := b.get("/api/sessions")
	if r.code != http.StatusOK {
		b.h.t.Fatalf("GET /api/sessions: %d %s", r.code, r.body)
	}
	var out agentapi.Sessions
	mustJSON(b.h.t, r.body, &out)
	return out.Sessions
}

func byKind(list []agentapi.Session, kind Kind) agentapi.Session {
	for _, s := range list {
		if s.Kind == string(kind) {
			return s
		}
	}
	return agentapi.Session{}
}

// Every session of the person is listed, browsers, the Mini App and agents
// alike, with what the settings show of each, and the request's own marked.
func TestSessionsAreListed(t *testing.T) {
	h := newHarness(t)
	h.idp.userID = testUserID
	site := h.browser()
	site.ua = safariOnMac
	if cb := site.signIn(""); cb.location() != "/" {
		t.Fatalf("sign-in: %q", cb.location())
	}
	app := h.browser()
	h.mini(app, signInitData(testBotToken, miniAppFields(h.clock.Now(), testUserID)), http.StatusOK)
	agent := h.cli()
	agent.login(site, "Codex on build-box")
	other := h.signInAs(testUserID + 1)

	list := site.sessions()
	if len(list) != 3 {
		t.Fatalf("%d sessions: %+v", len(list), list)
	}
	ids := map[string]bool{}
	for _, s := range list {
		if !publicID.MatchString(s.ID) || ids[s.ID] {
			t.Errorf("id %q", s.ID)
		}
		ids[s.ID] = true
		if s.CreatedAt.IsZero() || !s.ExpiresAt.After(h.clock.Now()) {
			t.Errorf("times of %+v", s)
		}
	}
	web, cli := byKind(list, KindSite), byKind(list, KindCLI)
	if !web.Current || web.Client != "Safari" || web.Label != "macOS" || web.LastUsedAt == nil {
		t.Errorf("the site's own session: %+v", web)
	}
	if cli.Current || cli.Label != "Codex on build-box" || cli.Client != "framy-cli/0.1.0" ||
		!cli.ExpiresAt.Equal(h.clock.Now().Add(CLISessionLife)) {
		t.Errorf("the CLI's session: %+v", cli)
	}
	if byKind(list, KindMiniApp).Current {
		t.Error("the Mini App's session is marked current on the site")
	}
	// Another person sees only their own.
	if list := other.sessions(); len(list) != 1 || ids[list[0].ID] {
		t.Errorf("another person's list: %+v", list)
	}
	if r := h.browser().get("/api/sessions"); r.code != http.StatusUnauthorized {
		t.Errorf("nobody: %d", r.code)
	}
}

// Ending one session leaves the others, and a person ends only their own.
func TestEndingOneSessionLeavesTheOthers(t *testing.T) {
	h := newHarness(t)
	site := h.signInAs(testUserID)
	app := h.browser()
	h.mini(app, signInitData(testBotToken, miniAppFields(h.clock.Now(), testUserID)), http.StatusOK)
	agent := h.cli()
	agent.login(site, "laptop")
	bob := h.signInAs(testUserID + 1)
	cli := byKind(site.sessions(), KindCLI)

	// Bob cannot end Ann's, nor tell it from one that does not exist.
	for _, id := range []string{cli.ID, "00000000-0000-4000-8000-0000000000ff", "not-an-id", strings.Repeat("A", 40)} {
		if r := bob.do(http.MethodDelete, "/api/sessions/"+id, ""); r.code != http.StatusNotFound {
			t.Errorf("Bob ending %q: %d %s", id, r.code, r.body)
		}
	}
	if r := agent.b.status(); r.code != http.StatusOK {
		t.Fatalf("the CLI after Bob tried: %d", r.code)
	}

	if r := site.do(http.MethodDelete, "/api/sessions/"+cli.ID, ""); r.code != http.StatusNoContent {
		t.Fatalf("ending the CLI's session: %d %s", r.code, r.body)
	}
	// Gone at once despite the cache, and the rest stay.
	if r := agent.b.status(); r.code != http.StatusUnauthorized {
		t.Errorf("the CLI after its end: %d", r.code)
	}
	if _, ok := site.signedIn(); !ok {
		t.Error("the site was signed out")
	}
	if _, ok := app.signedIn(); !ok {
		t.Error("the Mini App was signed out")
	}
	if r := site.do(http.MethodDelete, "/api/sessions/"+cli.ID, ""); r.code != http.StatusNotFound {
		t.Errorf("ending it again: %d", r.code)
	}
	if _, ok := bob.signedIn(); !ok {
		t.Error("Bob was signed out")
	}

	// Ending the page's own session is a sign-out: the cookie goes too.
	own := byKind(site.sessions(), KindSite)
	r := site.do(http.MethodDelete, "/api/sessions/"+own.ID, "")
	if r.code != http.StatusNoContent || r.cookie(SessionCookie) == nil || r.cookie(SessionCookie).MaxAge >= 0 {
		t.Errorf("ending its own: %d, cookie %v", r.code, r.cookie(SessionCookie))
	}
	if _, ok := site.signedIn(); ok {
		t.Error("still signed in after ending its own session")
	}
	// A cross-site DELETE is refused before it ends anything.
	appOwn := byKind(app.sessions(), KindMiniApp)
	if r := app.do(http.MethodDelete, "/api/sessions/"+appOwn.ID, "", "Sec-Fetch-Site", "cross-site"); r.code != http.StatusForbidden {
		t.Errorf("a cross-site DELETE: %d", r.code)
	}
}

// Sign out everywhere ends the CLI's sessions too, and an approval the CLI
// has not collected yet.
func TestSignOutEverywhereEndsTheCLI(t *testing.T) {
	h := newHarness(t)
	site := h.signInAs(testUserID)
	agent := h.cli()
	agent.login(site, "laptop")
	late := h.cli()
	code := late.start("framy-cli/0.1.0", "late")
	if r := site.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNoContent {
		t.Fatalf("approve: %d", r.code)
	}
	if r := site.do(http.MethodPost, "/auth/logout/all", ""); r.code != http.StatusNoContent {
		t.Fatalf("logout/all: %d", r.code)
	}
	if r := agent.b.status(); r.code != http.StatusUnauthorized {
		t.Errorf("the CLI after sign out everywhere: %d", r.code)
	}
	late.wantPoll(code.DeviceCode, agentapi.ErrExpiredToken)
}

// `framy logout` posts its token to /auth/logout, which ends that session
// and no other.
func TestCLILogoutEndsItsToken(t *testing.T) {
	h := newHarness(t)
	site := h.signInAs(testUserID)
	agent := h.cli()
	agent.login(site, "laptop")
	other := h.cli()
	other.login(site, "server")
	tok := agent.b.bearer
	if r := agent.b.do(http.MethodPost, "/auth/logout", ""); r.code != http.StatusNoContent {
		t.Fatalf("logout: %d", r.code)
	}
	if _, ok := h.sessions.(*memSessions).row(sha256Of(tok)); ok {
		t.Error("the CLI's session row outlived its logout")
	}
	if r := agent.b.status(); r.code != http.StatusUnauthorized {
		t.Errorf("the token after its logout: %d", r.code)
	}
	if r := other.b.status(); r.code != http.StatusOK {
		t.Errorf("the other CLI after the first logged out: %d", r.code)
	}
	if _, ok := site.signedIn(); !ok {
		t.Error("the site was signed out")
	}
}

// A CLI's token is read only as one: not as a cookie, not without its
// prefix, and a Mini App's or a site's secret with the prefix is nothing.
func TestCLITokensAreTheirOwnKind(t *testing.T) {
	h := newHarness(t)
	site := h.signInAs(testUserID)
	agent := h.cli()
	tok := agent.login(site, "laptop")
	app := h.browser()
	miniTok := h.mini(app, signInitData(testBotToken, miniAppFields(h.clock.Now(), testUserID)), http.StatusOK)
	for name, b := range map[string]*browser{
		"as a cookie":               {h: h, cookies: map[string]string{SessionCookie: tok.Token}},
		"without its prefix":        {h: h, cookies: map[string]string{}, bearer: strings.TrimPrefix(tok.Token, "fy_")},
		"a Mini App token with fy_": {h: h, cookies: map[string]string{}, bearer: "fy_" + miniTok},
		"a cookie with fy_":         {h: h, cookies: map[string]string{}, bearer: "fy_" + site.cookies[SessionCookie]},
		"fy_ and garbage":           {h: h, cookies: map[string]string{}, bearer: "fy_xyz"},
	} {
		if r := b.status(); r.code != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, r.code)
		}
	}

	// A Mini App's token is 43 characters of base64url and may start with
	// fy_ itself: it stays the Mini App's, and the gate lets it by.
	lucky := "fy_" + strings.Repeat("A", 40)
	if err := h.sessions.Create(t.Context(), Session{
		Hash: sha256Of(lucky), UserID: testUserID, Kind: KindMiniApp, Created: h.clock.Now(), Expires: h.clock.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	b := &browser{h: h, cookies: map[string]string{}, bearer: lucky}
	if r := b.me(); r.code != http.StatusOK {
		t.Errorf("a Mini App token that starts with fy_ on /api/me: %d %s", r.code, r.body)
	}
}

// A CLI's session lasts 90 days from its last use: a request renews it, at
// most once a day, and one left alone ends.
func TestCLISessionIsRenewedWhileUsed(t *testing.T) {
	h := newHarness(t)
	site := h.signInAs(testUserID)
	agent := h.cli()
	tok := agent.login(site, "laptop")
	mem := h.sessions.(*memSessions)
	hash := sha256Of(tok.Token)
	issued, _ := mem.row(hash)

	h.clock.Advance(12 * time.Hour)
	agent.b.status()
	if s, _ := mem.row(hash); !s.Expires.Equal(issued.Expires) {
		t.Errorf("renewed after 12 hours: %v", s.Expires)
	}
	h.clock.Advance(13 * time.Hour)
	agent.b.status()
	renewed, _ := mem.row(hash)
	if !renewed.Expires.Equal(h.clock.Now().Add(CLISessionLife)) {
		t.Errorf("after a day: %v, want %v", renewed.Expires, h.clock.Now().Add(CLISessionLife))
	}
	h.clock.Advance(CLISessionLife - time.Hour)
	if r := agent.b.status(); r.code != http.StatusOK {
		t.Fatalf("89 days after its last renewal: %d", r.code)
	}
	h.clock.Advance(CLISessionLife + time.Hour)
	if r := agent.b.status(); r.code != http.StatusUnauthorized {
		t.Errorf("90 days unused: %d", r.code)
	}
}

// The last use is written when a lookup goes to the store and the one
// written is an hour old, not at every request.
func TestLastUseIsWrittenAtMostHourly(t *testing.T) {
	h := newHarness(t)
	site := h.signInAs(testUserID)
	mem := h.sessions.(*memSessions)
	writes := func() int {
		mem.mu.Lock()
		defer mem.mu.Unlock()
		return mem.used
	}
	site.me()
	start := writes()
	if start == 0 {
		t.Fatal("the first use was not written")
	}
	for range 5 {
		site.me()
	}
	h.clock.Advance(cacheTTL + time.Second)
	site.me()
	h.clock.Advance(30 * time.Minute)
	site.me()
	if n := writes(); n != start {
		t.Errorf("%d writes within the hour", n-start)
	}
	h.clock.Advance(31 * time.Minute)
	site.me()
	if n := writes(); n != start+1 {
		t.Errorf("%d writes after the hour, want 1", n-start)
	}
	own := byKind(site.sessions(), KindSite)
	if own.LastUsedAt == nil || !own.LastUsedAt.Equal(h.clock.Now()) {
		t.Errorf("last used %v, want %v", own.LastUsedAt, h.clock.Now())
	}
}

func TestDescribeAgent(t *testing.T) {
	for ua, want := range map[string][2]string{
		safariOnMac: {"Safari", "macOS"},
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36":                         {"Chrome", "Windows"},
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0":           {"Edge", "Windows"},
		"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0":                                                                  {"Firefox", "Linux"},
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1": {"Safari", "iPhone"},
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148":                           {"", "iPhone"},
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36":                   {"Chrome", "Android"},
		"curl/8.7.1": {"", ""},
		"":           {"", ""},
	} {
		if b, s := describeAgent(ua); b != want[0] || s != want[1] {
			t.Errorf("%q: %q, %q", ua, b, s)
		}
	}
}
