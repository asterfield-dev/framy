// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"context"
	"crypto"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/asterfield-dev/framy/internal/config"
	"github.com/asterfield-dev/framy/internal/web"
)

const (
	eventLogout     = "http://schemas.openid.net/event/backchannel-logout"
	eventIdentities = "https://asterfield.dev/events/identities-changed"
	eventMerged     = "https://asterfield.dev/events/account-merged"
	eventDeleted    = "https://asterfield.dev/events/account-deleted"

	// otherTelegram is a second Telegram of the same person, otherSub a
	// second account.
	otherTelegram = int64(5151)
	otherSub      = "c1d5a0de-90ab-4f4e-8a51-0b7c2f7be001"
)

// event sends an event of the account to framy, as its server does: a form,
// from no browser.
func (h *harness) event(claims map[string]any) resp {
	h.t.Helper()
	return h.sendEvent(signEvent(h.t, claims))
}

func (h *harness) sendEvent(token string) resp {
	h.t.Helper()
	return h.browser().do(http.MethodPost, AsterfieldEventsPath, url.Values{"logout_token": {token}}.Encode(),
		"Content-Type", "application/x-www-form-urlencoded", "Sec-Fetch-Site", "")
}

// told is event with a 204 expected.
func (h *harness) told(claims map[string]any) {
	h.t.Helper()
	if r := h.event(claims); r.code != http.StatusNoContent {
		h.t.Fatalf("the event: %d %s\n%s", r.code, r.body, h.logText())
	}
}

func wantIn(t *testing.T, b *browser, who int64, what string) {
	t.Helper()
	if id, ok := b.signedIn(); !ok || id != who {
		t.Errorf("%s: signed in as %d, %v; want %d", what, id, ok, who)
	}
}

func wantOut(t *testing.T, b *browser, what string) {
	t.Helper()
	if id, ok := b.signedIn(); ok {
		t.Errorf("%s: still signed in as %d", what, id)
	}
}

// The round trip: the one button leads to the account, and the person who
// comes back is the Telegram number, not the account's.
func TestSignInThroughTheAccount(t *testing.T) {
	h := newHarness(t, withAccount())
	b := h.browser()
	h.people.(*memPeople).cards = map[int64][2]string{testUserID: {"Old name", "https://t.me/i/userpic/320/o.jpg"}}
	r := b.signIn("/link?c=BCDF-GHJK")
	if r.code != http.StatusSeeOther || r.location() != "/link?c=BCDF-GHJK" {
		t.Fatalf("callback: %d -> %q\n%s", r.code, r.location(), h.logText())
	}
	wantIn(t, b, testUserID, "after the callback")
	q := h.account.lastAuthRequest()
	for name, want := range map[string]string{
		"client_id": accountClientID, "scope": "openid telegram", "code_challenge_method": "S256",
		"redirect_uri": testSiteURL + "/auth/asterfield/callback", "response_type": "code", "prompt": "",
	} {
		if got := q.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if q.Get("state") == "" || q.Get("nonce") == "" || q.Get("code_challenge") == "" {
		t.Errorf("no state, nonce or challenge: %v", q)
	}
	h.account.mu.Lock()
	tr := h.account.tokenRequests[0]
	h.account.mu.Unlock()
	if !tr.basicOK || tr.bodyHasSecret {
		t.Errorf("the client authenticated in a header: %v, in the body: %v", tr.basicOK, tr.bodyHasSecret)
	}
	// core hears the number alone; the photo framy has stays.
	users := h.people.(*memPeople).users()
	if len(users) != 1 || users[0].ID != testUserID || users[0].Username != "" || users[0].FirstName != "" || users[0].LanguageCode != "" {
		t.Errorf("core was told %+v", users)
	}
	if c := h.people.(*memPeople).card(testUserID); c != [2]string{"Olesya", "https://t.me/i/userpic/320/o.jpg"} {
		t.Errorf("card %v", c)
	}
	if len(h.idp.authRequests) != 0 {
		t.Error("Telegram Login was asked as well")
	}
	s := h.sessions.(*memSessions)
	if s.accounts[accountSub].user != testUserID {
		t.Errorf("the account is not beside the number: %v", s.accounts)
	}
}

// Without ASTERFIELD_ISSUER nothing of the account is there: the button
// leads to Telegram with the cookie of before, and the routes are not there.
func TestWithoutTheAccountTheSignInIsTheOldOne(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	b.startLogin("/library")
	payload, _, _ := strings.Cut(b.cookies[loginCookie], ".")
	raw, _ := base64.RawURLEncoding.DecodeString(payload)
	if strings.Contains(string(raw), `"p":`) {
		t.Errorf("the login cookie has something new in it: %s", raw)
	}
	b.signIn("/library")
	if q := h.idp.lastAuthRequest(); q.Get("scope") != "openid profile telegram:bot_access" || q.Has("prompt") {
		t.Errorf("the request to Telegram: %v", q)
	}
	wantIn(t, b, testUserID, "through Telegram")
	r := b.do(http.MethodPost, "/auth/logout", "")
	if r.cookie(leftCookie) != nil {
		t.Error("a sign-out leaves the account's cookie")
	}
	for _, target := range []string{AsterfieldCallbackPath + "?code=x&state=y", AsterfieldEventsPath} {
		if r := b.get(target); r.code != http.StatusNotFound {
			t.Errorf("GET %s: %d", target, r.code)
		}
	}
	if r := h.sendEvent("x"); r.code != http.StatusNotFound {
		t.Errorf("an event: %d", r.code)
	}
}

// Turning the account on signs nobody out, and neither does an event about
// its Telegrams: a session made before it did not come of it. Only signing
// out everywhere ends it. A sign-in that was at Telegram meanwhile ends there.
func TestSessionsFromBeforeTheAccountGoOn(t *testing.T) {
	sessions := newMemSessions()
	before := newHarness(t, withSessions(sessions))
	old := before.browser()
	old.signIn("")
	agent := before.cli()
	agent.login(old, "laptop")
	between := before.browser()
	callback := between.approve(between.startLogin("/library"))

	after := newHarness(t, withSessions(sessions), withAccount())
	// The process that starts with the account has the same Telegram client.
	after.idp = before.idp
	after.auth.telegram.issuer = before.idp.URL
	old.h, agent.b.h, between.h = after, after, after
	wantIn(t, old, testUserID, "an old session")
	if r := between.get(callback); r.location() != "/library" {
		t.Fatalf("a sign-in under way at Telegram: %q\n%s", r.location(), after.logText())
	}
	wantIn(t, between, testUserID, "a sign-in under way")

	fresh := after.browser()
	fresh.signIn("")
	after.told(after.account.event(accountSub, eventIdentities, map[string]any{"telegram_id": otherTelegram, "telegram_ids": []int64{otherTelegram, testUserID}}))
	wantOut(t, fresh, "the session of the account")
	wantIn(t, old, testUserID, "an old session after the event")
	if r := agent.b.status(); r.code != http.StatusOK {
		t.Errorf("an old CLI after the event: %d", r.code)
	}
	after.clock.Advance(time.Second)

	// Taking the variable away: Telegram again, and a session made through
	// the account goes on.
	fresh.signIn("")
	last := newHarness(t, withSessions(sessions))
	fresh.h = last
	wantIn(t, fresh, testUserID, "a session of the account without it")
	b := last.browser()
	if r := b.signIn(""); r.location() != "/" || len(last.idp.authRequests) != 1 {
		t.Errorf("Telegram Login again: %q", r.location())
	}
}

func TestRefusedAccountTokens(t *testing.T) {
	set := func(name string, v any) func(*harness, map[string]any) {
		return func(_ *harness, c map[string]any) {
			if v == nil {
				delete(c, name)
				return
			}
			c[name] = v
		}
	}
	for _, c := range []struct {
		name           string
		claims         func(h *harness, c map[string]any)
		issue          func(t *testing.T, c map[string]any) string
		reason, result string
	}{
		{name: "another service's audience", claims: set("aud", "maply"), result: "token"},
		{name: "Telegram's client id for audience", claims: set("aud", testClientID), result: "token"},
		{name: "another issuer", claims: set("iss", "https://evil.example"), result: "token"},
		{name: "Telegram for issuer", claims: func(h *harness, c map[string]any) { c["iss"] = h.idp.URL }, result: "token"},
		{name: "expired", claims: func(h *harness, c map[string]any) { c["exp"] = h.clock.Now().Add(-time.Second).Unix() }, result: "token"},
		{name: "a foreign key", issue: signWithOtherKey, result: "token"},
		{name: "RS512", issue: signRS512, result: "token"},
		{name: "HS256 with the public key", issue: signHS256WithPublicKey, result: "token"},
		{name: "no signature", issue: func(_ *testing.T, c map[string]any) string { return signNone(c) }, result: "token"},
		{name: "the Telegram number edited", issue: func(t *testing.T, c map[string]any) string {
			return editPayload(signRS256(t, c), func(m map[string]any) { m["telegram_id"] = 1 })
		}, result: "token"},
		{name: "the nonce of another sign-in", claims: set("nonce", "another"), result: "nonce"},
		{name: "no nonce", claims: set("nonce", nil), result: "nonce"},
		{name: "an event for an id_token", issue: func(t *testing.T, c map[string]any) string {
			delete(c, "nonce")
			c["events"] = map[string]any{eventLogout: map[string]any{}}
			return signEvent(t, c)
		}, result: "nonce"},
		{name: "no Telegram", claims: set("telegram_id", nil), reason: "telegram", result: "no_telegram"},
		{name: "a null Telegram", claims: func(_ *harness, c map[string]any) { c["telegram_id"] = nil }, reason: "telegram", result: "no_telegram"},
		{name: "a Telegram of zero", claims: set("telegram_id", 0), result: "claims"},
		{name: "a Telegram of words", claims: set("telegram_id", "olesya"), result: "claims"},
		{name: "a sub that is no UUID", claims: set("sub", "1234"), result: "claims"},
		{name: "no sub", claims: set("sub", nil), result: "claims"},
		{name: "no iat", claims: set("iat", nil), result: "claims"},
		{name: "a long sid", claims: set("sid", strings.Repeat("s", maxSID+1)), result: "claims"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, withAccount())
			// The sub is known from before: that lets nobody in either.
			h.sessions.(*memSessions).accounts[accountSub] = memAccount{user: testUserID, telegrams: []int64{testUserID}}
			if c.claims != nil {
				h.account.claims = func(m map[string]any) { c.claims(h, m) }
			}
			if c.issue != nil {
				h.account.issue = func(m map[string]any) string { return c.issue(t, m) }
			}
			reason := c.reason
			if reason == "" {
				reason = "failed"
			}
			b := h.browser()
			expectRefused(t, h, b, b.signIn("/after"), reason, "asterfield_"+c.result)
			if n := len(h.people.(*memPeople).users()); n != 0 {
				t.Errorf("core.touch ran %d times for a refused token", n)
			}
		})
	}
}

func TestAccountStateAndCallbackChecks(t *testing.T) {
	edited := func(cb string, edit func(url.Values)) string {
		u, _ := url.Parse(cb)
		q := u.Query()
		edit(q)
		u.RawQuery = q.Encode()
		return u.String()
	}
	t.Run("another state", func(t *testing.T) {
		h := newHarness(t, withAccount())
		b := h.browser()
		cb := b.approve(b.startLogin(""))
		expectRefused(t, h, b, b.get(edited(cb, func(q url.Values) { q.Set("state", "another") })), "failed", "asterfield_state")
		if h.account.tokenRequestCount() != 0 {
			t.Error("the code was traded")
		}
	})
	t.Run("another browser", func(t *testing.T) {
		h := newHarness(t, withAccount())
		b, victim := h.browser(), h.browser()
		expectRefused(t, h, victim, victim.get(b.approve(b.startLogin(""))), "expired", "asterfield_no_state")
	})
	for name, iss := range map[string]string{"another iss": "https://evil.example", "no iss": ""} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, withAccount())
			b := h.browser()
			cb := b.approve(b.startLogin(""))
			expectRefused(t, h, b, b.get(edited(cb, func(q url.Values) { q.Set("iss", iss) })), "failed", "asterfield_issuer")
			if h.account.tokenRequestCount() != 0 {
				t.Error("the code was traded")
			}
		})
	}
	// An answer of the account at Telegram's callback, and the reverse.
	t.Run("the callback of the other provider", func(t *testing.T) {
		h := newHarness(t, withAccount())
		b := h.browser()
		cb := b.approve(b.startLogin(""))
		expectRefused(t, h, b, b.get(strings.Replace(cb, AsterfieldCallbackPath, "/auth/callback", 1)), "failed", "site_state")
		st := loginStateOf(t, b)
		st.Way = ""
		sealLoginState(b, st)
		expectRefused(t, h, b, b.get(cb), "failed", "asterfield_state")
		if h.account.tokenRequestCount()+h.idp.tokenRequestCount() != 0 {
			t.Error("the code was traded")
		}
	})
	t.Run("the callback twice", func(t *testing.T) {
		h := newHarness(t, withAccount())
		b := h.browser()
		cb := b.approve(b.startLogin(""))
		b.get(cb)
		expectNoSecondSession(t, h, b.get(cb), "expired", "asterfield_no_state")
	})
	t.Run("cancelled", func(t *testing.T) {
		h := newHarness(t, withAccount())
		h.account.deny = true
		b := h.browser()
		expectRefused(t, h, b, b.signIn(""), "cancelled", "asterfield_denied")
	})
}

// The account's server is down: whoever is signed in works on, and a sign-in
// is told so by framy at once, before and after the way there.
func TestTheAccountIsDown(t *testing.T) {
	h := newHarness(t, withAccount())
	in := h.browser()
	in.signIn("")
	underway := h.browser()
	cb := underway.approve(underway.startLogin(""))

	h.account.mu.Lock()
	h.account.discovery, h.account.tokenStatus = http.StatusBadGateway, http.StatusBadGateway
	h.account.mu.Unlock()
	h.clock.Advance(asterfieldRecheck + time.Second)

	wantIn(t, in, testUserID, "a session while the account is down")
	h.cli().login(in, "laptop")
	b := h.browser()
	if r := b.get("/auth/login?return_to=/library"); r.location() != "/?sign_in=unavailable" {
		t.Errorf("a sign-in: %d -> %q", r.code, r.location())
	}
	expectRefused(t, h, underway, underway.get(cb), "unavailable", "asterfield_unavailable")

	// Up, with too much to do.
	h.account.mu.Lock()
	h.account.discovery, h.account.tokenStatus = 0, http.StatusTooManyRequests
	h.account.mu.Unlock()
	h.clock.Advance(failedFor + time.Second)
	expectRefused(t, h, b, b.get(b.approve(b.startLogin(""))), "unavailable", "asterfield_unavailable")

	// Its own word that it cannot now.
	h.account.mu.Lock()
	h.account.discovery = 0
	h.account.mu.Unlock()
	h.clock.Advance(failedFor + time.Second)
	b.startLogin("")
	st := loginStateOf(t, b)
	expectRefused(t, h, b, b.get(AsterfieldCallbackPath+"?error=temporarily_unavailable&state="+st.State), "unavailable", "asterfield_unavailable")

	// And back: the next press works, with no restart.
	h.account.mu.Lock()
	h.account.tokenStatus = 0
	h.account.mu.Unlock()
	if r := b.signIn("/library"); r.location() != "/library" {
		t.Errorf("after it is up again: %q", r.location())
	}

	// Gone from the network altogether.
	h.account.Close()
	h.clock.Advance(asterfieldRecheck + time.Second)
	if r := h.browser().get("/auth/login"); r.location() != "/?sign_in=unavailable" {
		t.Errorf("a sign-in with no server: %q", r.location())
	}
	wantIn(t, b, testUserID, "a session with no server")
}

// Another main Telegram is another person of framy. Nothing of the first is
// opened by a sign-in as the second, the first's sessions of the account
// end, the page says so once, and going back brings the first back.
func TestAnotherMainTelegram(t *testing.T) {
	h := newHarness(t, withAccount())
	first := h.browser()
	first.signIn("")
	agent := h.cli()
	agent.login(first, "laptop")

	h.account.userID = otherTelegram
	b := h.browser()
	if r := b.signIn("/link?c=BCDF-GHJK"); r.location() != "/link?c=BCDF-GHJK&sign_in=other" {
		t.Fatalf("the sign-in as another Telegram: %q\n%s", r.location(), h.logText())
	}
	wantIn(t, b, otherTelegram, "the new main Telegram")
	wantOut(t, first, "the old one's session")
	if r := agent.b.status(); r.code != http.StatusUnauthorized {
		t.Errorf("the old one's CLI: %d", r.code)
	}
	// Said once.
	if r := h.browser().signIn("/"); r.location() != "/" {
		t.Errorf("the second sign-in as the new one: %q", r.location())
	}
	// Connecting OpenRouter does not go on for a person nobody was told of.
	h.account.userID = testUserID
	if r := h.browser().signIn("/oauth/openrouter/start"); r.location() != "/?sign_in=other" {
		t.Errorf("back at the first, on the way to OpenRouter: %q", r.location())
	}
	if r := h.browser().signIn("/oauth/openrouter/start"); r.location() != "/oauth/openrouter/start" {
		t.Errorf("the same person on the way to OpenRouter: %q", r.location())
	}
}

// Somebody who made things here as one Telegram comes for the first time with
// an account whose main Telegram is another: an empty library with no word
// would look like a lost one.
func TestTheFirstSignInAsAnotherTelegram(t *testing.T) {
	for name, c := range map[string]struct {
		works map[int64]bool
		ids   any
		want  string
	}{
		"the other one has works":    {map[int64]bool{otherTelegram: true}, []any{testUserID, otherTelegram}, "/?sign_in=other"},
		"written as text":            {map[int64]bool{otherTelegram: true}, []any{fmt.Sprint(testUserID), fmt.Sprint(otherTelegram)}, "/?sign_in=other"},
		"the other one is new here":  {nil, []any{testUserID, otherTelegram}, "/"},
		"only the main one has":      {map[int64]bool{testUserID: true}, []any{testUserID, otherTelegram}, "/"},
		"one Telegram":               {map[int64]bool{otherTelegram: true}, []any{testUserID}, "/"},
		"no list":                    {map[int64]bool{otherTelegram: true}, nil, "/"},
		"a list nobody can read":     {map[int64]bool{otherTelegram: true}, "x", "/"},
		"something else in the list": {map[int64]bool{otherTelegram: true}, []any{nil, "x", -1, 1.5, otherTelegram}, "/?sign_in=other"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, withAccount())
			h.sessions.(*memSessions).works = c.works
			h.account.claims = func(claims map[string]any) {
				claims["telegram_ids"] = c.ids
				if c.ids == nil {
					delete(claims, "telegram_ids")
				}
			}
			b := h.browser()
			if r := b.signIn("/"); r.location() != c.want {
				t.Errorf("lands at %q, want %q\n%s", r.location(), c.want, h.logText())
			}
			wantIn(t, b, testUserID, "the main Telegram")
			// Said once.
			if r := h.browser().signIn("/"); r.location() != "/" {
				t.Errorf("the second sign-in: %q", r.location())
			}
		})
	}
}

// Two accounts on one Telegram, one after the other (it was moved between
// them), are one person of framy. Once the first has said that it is not its
// Telegram any more, its events are not about that person.
func TestTwoAccountsOfOneTelegram(t *testing.T) {
	h := newHarness(t, withAccount())
	a, b := h.browser(), h.browser()
	a.signIn("")
	h.account.sub = otherSub
	if r := b.signIn("/"); r.location() != "/" {
		t.Errorf("the second account: %q", r.location())
	}
	h.told(h.account.event(accountSub, eventIdentities, map[string]any{"telegram_ids": []int64{}}))
	h.told(h.account.event(accountSub, eventLogout, nil))
	wantOut(t, a, "the first account")
	wantIn(t, b, testUserID, "the second account")
}

func TestSignOutEverywhereInTheAccount(t *testing.T) {
	h := newHarness(t, withAccount())
	person := h.browser()
	person.signIn("")
	agent := h.cli()
	agent.login(person, "laptop")
	// Approved, and not collected yet.
	waiting := h.cli()
	code := waiting.start("framy-cli/0.1.0", "server")
	if r := person.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNoContent {
		t.Fatalf("approve: %d", r.code)
	}
	h.account.sub, h.account.userID = otherSub, otherTelegram
	stranger := h.browser()
	stranger.signIn("")

	e := h.account.event(accountSub, eventLogout, nil)
	h.told(e)
	wantOut(t, person, "the site")
	if r := agent.b.status(); r.code != http.StatusUnauthorized {
		t.Errorf("the CLI: %d", r.code)
	}
	waiting.wantPoll(code.DeviceCode, "expired_token")
	wantIn(t, stranger, otherTelegram, "another account")

	// The same event again, after a new sign-in: it was done.
	h.clock.Advance(time.Second)
	h.account.sub, h.account.userID = accountSub, testUserID
	person.signIn("")
	h.told(e)
	wantIn(t, person, testUserID, "after the event again")
	// A new one ends that session too.
	h.told(h.account.event(accountSub, eventLogout, nil))
	wantOut(t, person, "after a new event")
}

func TestEventsAboutTheAccount(t *testing.T) {
	t.Run("another main Telegram", func(t *testing.T) {
		h := newHarness(t, withAccount())
		b := h.browser()
		b.signIn("")
		// One more Telegram, the main one as before: nobody is signed out.
		h.told(h.account.event(accountSub, eventIdentities, map[string]any{"telegram_id": testUserID, "telegram_ids": []int64{testUserID, otherTelegram}}))
		wantIn(t, b, testUserID, "the same main Telegram")
		h.clock.Advance(time.Second)
		h.told(h.account.event(accountSub, eventIdentities, map[string]any{"telegram_id": otherTelegram, "telegram_ids": []int64{otherTelegram, testUserID}}))
		wantOut(t, b, "another main Telegram")
		h.account.userID = otherTelegram
		if r := b.signIn("/"); r.location() != "/?sign_in=other" {
			t.Errorf("the next sign-in does not say it: %q", r.location())
		}
	})
	t.Run("no Telegram any more", func(t *testing.T) {
		h := newHarness(t, withAccount())
		b := h.browser()
		b.signIn("")
		h.told(h.account.event(accountSub, eventIdentities, map[string]any{"telegram_ids": []int64{}}))
		wantOut(t, b, "without a Telegram")
	})
	t.Run("the account is gone", func(t *testing.T) {
		h := newHarness(t, withAccount())
		b := h.browser()
		b.signIn("")
		h.told(h.account.event(accountSub, eventDeleted, nil))
		wantOut(t, b, "the account is gone")
		if n := len(h.sessions.(*memSessions).accounts); n != 0 {
			t.Errorf("%d accounts kept", n)
		}
		// A new account with the same Telegram is the same person.
		h.clock.Advance(time.Second)
		h.account.sub = otherSub
		if r := b.signIn("/"); r.location() != "/" {
			t.Errorf("a new account: %q", r.location())
		}
		wantIn(t, b, testUserID, "a new account")
	})
	t.Run("two accounts become one", func(t *testing.T) {
		h := newHarness(t, withAccount())
		mine := h.browser()
		mine.signIn("")
		h.account.sub, h.account.userID = otherSub, otherTelegram
		other := h.browser()
		other.signIn("")
		h.told(h.account.event(accountSub, eventMerged, map[string]any{"from": otherSub, "telegram_id": testUserID, "telegram_ids": []int64{testUserID, otherTelegram}}))
		// Nobody is signed out, and neither sees the other's.
		wantIn(t, mine, testUserID, "the account that stays")
		wantIn(t, other, otherTelegram, "the account that was joined")
		// The next sign-in is for the main Telegram, and says there are two.
		h.account.sub, h.account.userID = accountSub, testUserID
		if r := h.browser().signIn("/"); r.location() != "/?sign_in=other" {
			t.Errorf("the first sign-in after: %q", r.location())
		}
		wantOut(t, other, "the other Telegram after a sign-in")
		mine.signIn("")
		h.told(h.account.event(accountSub, eventLogout, nil))
		wantOut(t, mine, "sign out everywhere after the merge")
	})
}

func TestRefusedEvents(t *testing.T) {
	const good = eventLogout
	edit := func(f func(c map[string]any)) func(*harness) string {
		return func(h *harness) string { return signEvent(h.t, h.account.event(accountSub, good, nil, f)) }
	}
	header := func(typ any) func(*harness) string {
		return func(h *harness) string {
			k, _ := keys(h.t)
			head := map[string]any{"alg": "RS256", "kid": "test-key"}
			if typ != nil {
				head["typ"] = typ
			}
			return jwt(head, h.account.event(accountSub, good, nil), rsaSigner(k, crypto.SHA256))
		}
	}
	h := newHarness(t, withAccount())
	b := h.browser()
	b.signIn("")
	for name, token := range map[string]func(*harness) string{
		"empty":               func(*harness) string { return "" },
		"no JWT":              func(*harness) string { return "a.b.c" },
		"a foreign key":       func(h *harness) string { return signWithOtherKey(h.t, h.account.event(accountSub, good, nil)) },
		"no signature":        func(h *harness) string { return signNone(h.account.event(accountSub, good, nil)) },
		"HS256":               func(h *harness) string { return signHS256WithPublicKey(h.t, h.account.event(accountSub, good, nil)) },
		"another audience":    edit(func(c map[string]any) { c["aud"] = "maply" }),
		"another issuer":      edit(func(c map[string]any) { c["iss"] = "https://evil.example" }),
		"expired":             edit(func(c map[string]any) { c["exp"] = h.clock.Now().Add(-time.Second).Unix() }),
		"no end":              edit(func(c map[string]any) { delete(c, "exp") }),
		"no iat":              edit(func(c map[string]any) { delete(c, "iat") }),
		"iat in the future":   edit(func(c map[string]any) { c["iat"] = h.clock.Now().Add(5 * time.Minute).Unix() }),
		"no jti":              edit(func(c map[string]any) { delete(c, "jti") }),
		"a long jti":          edit(func(c map[string]any) { c["jti"] = strings.Repeat("j", 129) }),
		"a nonce":             edit(func(c map[string]any) { c["nonce"] = "n" }),
		"no sub":              edit(func(c map[string]any) { delete(c, "sub") }),
		"no events":           edit(func(c map[string]any) { delete(c, "events") }),
		"two events":          edit(func(c map[string]any) { c["events"].(map[string]any)[eventDeleted] = map[string]any{} }),
		"a toe in the future": edit(func(c map[string]any) { c["toe"] = h.clock.Now().Add(5 * time.Minute).Unix() }),
		"a toe of nothing":    edit(func(c map[string]any) { c["toe"] = -1 }),
		"a toe of words":      edit(func(c map[string]any) { c["toe"] = "yesterday" }),
		"a long sid":          edit(func(c map[string]any) { c["sid"] = strings.Repeat("s", maxSID+1) }),
		"no typ":              header(nil),
		"the typ of a JWT":    header("JWT"),
		"an id_token":         func(h *harness) string { return h.account.lastIDToken() },
		"merged with nobody":  func(h *harness) string { return signEvent(h.t, h.account.event(accountSub, eventMerged, nil)) },
		"merged with itself": func(h *harness) string {
			return signEvent(h.t, h.account.event(accountSub, eventMerged, map[string]any{"from": accountSub}))
		},
		"a Telegram of words": func(h *harness) string {
			return signEvent(h.t, h.account.event(accountSub, eventIdentities, map[string]any{"telegram_id": "olesya"}))
		},
	} {
		if r := h.sendEvent(token(h)); r.code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, r.code, r.body)
		}
	}
	wantIn(t, b, testUserID, "after every refused event")
	if n := len(h.sessions.(*memSessions).events); n != 0 {
		t.Errorf("%d refused events were kept", n)
	}

	// framy cannot keep it: the account is asked to send it again, and then
	// it is done.
	e := h.account.event(accountSub, good, nil)
	m := h.sessions.(*memSessions)
	m.mu.Lock()
	m.err = errors.New("the database is down")
	m.mu.Unlock()
	if r := h.event(e); r.code != http.StatusServiceUnavailable {
		t.Errorf("with the database down: %d", r.code)
	}
	m.mu.Lock()
	m.err = nil
	m.mu.Unlock()
	// "application/" before the type is the same type.
	k, _ := keys(t)
	if r := h.sendEvent(jwt(map[string]any{"alg": "RS256", "kid": "test-key", "typ": "application/LOGOUT+jwt"}, e, rsaSigner(k, crypto.SHA256))); r.code != http.StatusNoContent {
		t.Errorf("sent again: %d %s", r.code, r.body)
	}
	wantOut(t, b, "after the event")
}

// An event before anybody signed in since the start reads the account's keys
// itself, and asks for the event again when it cannot.
func TestAnEventAtAColdStart(t *testing.T) {
	h := newHarness(t, withAccount())
	h.account.discovery = http.StatusBadGateway
	if r := h.event(h.account.event(accountSub, eventLogout, nil)); r.code != http.StatusServiceUnavailable {
		t.Errorf("without the account's keys: %d", r.code)
	}
	h.account.discovery = 0
	h.told(h.account.event(accountSub, eventLogout, nil))
}

// On a computer several people use, whoever signed out of framy is not
// signed in again by the next press: the account is asked to sign in anew.
func TestSigningOutAsksTheAccountAnew(t *testing.T) {
	for _, target := range []string{"/auth/logout", "/auth/logout/all"} {
		h := newHarness(t, withAccount())
		b := h.browser()
		b.signIn("")
		if r := b.do(http.MethodPost, target, ""); r.code != http.StatusOK {
			t.Fatalf("%s: %d", target, r.code)
		}
		b.signIn("")
		if q := h.account.lastAuthRequest(); q.Get("prompt") != "login" {
			t.Errorf("after %s: prompt = %q", target, q.Get("prompt"))
		}
		b.signIn("")
		if q := h.account.lastAuthRequest(); q.Has("prompt") {
			t.Errorf("after a new sign-in: prompt = %q", q.Get("prompt"))
		}
	}
}

func TestNewRefusesHalfAnAccount(t *testing.T) {
	good := func() Config {
		s := newMemSessions()
		return Config{
			BotToken: testBotToken, ClientID: testClientID, ClientSecret: testClientSecret, SiteURL: testSiteURL,
			Sessions: s, Accounts: s, People: &memPeople{},
			Asterfield: config.Asterfield{Issuer: "https://asterfield.test", ClientID: "framy", ClientSecret: "s"},
		}
	}
	if _, err := New(good()); err != nil {
		t.Fatal(err)
	}
	for name, spoil := range map[string]func(*Config){
		"no Telegram client": func(c *Config) { c.ClientID, c.ClientSecret = "", "" },
		"no client id":       func(c *Config) { c.Asterfield.ClientID = "" },
		"no secret":          func(c *Config) { c.Asterfield.ClientSecret = "" },
		"no accounts":        func(c *Config) { c.Accounts = nil },
	} {
		c := good()
		spoil(&c)
		if _, err := New(c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// The account's server sends events from one address, some at once when many
// people signed out: they are not in the class of the people signing in.
func TestEventsAreNotCountedAsSignIns(t *testing.T) {
	h := newHarness(t, withAccount(), func(o *harnessOpts) {
		o.limits = web.Limits{web.ClassAuth: web.ClassLimit{IP: web.Bucket{Rate: rate.Every(time.Hour), Burst: 1}}}
	})
	for range 5 {
		h.told(h.account.event(accountSub, eventLogout, nil))
	}
}

func TestNoSecretsOfTheAccountInLogs(t *testing.T) {
	h := newHarness(t, withAccount())
	b := h.browser()
	h.account.claims = func(c map[string]any) { c["nonce"] = "wrong" }
	b.signIn("")
	failed := h.account.lastIDToken()
	h.account.claims = nil
	b.signIn("")
	bad := signWithOtherKey(t, h.account.event(accountSub, eventLogout, nil))
	h.sendEvent(bad)
	event := signEvent(t, h.account.event(accountSub, eventLogout, nil))
	session := b.cookies[SessionCookie]
	h.sendEvent(event)
	logs := h.logText()
	for name, s := range map[string]string{
		"the secret": accountClientSecret, "a refused id_token": failed, "an id_token": h.account.lastIDToken(),
		"a refused event": bad, "an event": event, "the session": session,
		"the account": accountSub, "the access token": "access-token-DO-NOT-LOG",
	} {
		if s == "" || strings.Contains(logs, s) {
			t.Errorf("the log holds %s", name)
		}
	}
}

// A sign-in through the account tells main who it was for, who then finds
// out whether the bot may write to them; one with Telegram, which asked for
// that itself, does not.
func TestASignInThroughTheAccountIsTold(t *testing.T) {
	h := newHarness(t, withAccount())
	told := make(chan int64, 4)
	h.auth.signedIn = func(ctx context.Context, userID int64) {
		if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil {
			t.Errorf("no time to ask in: %v", ctx.Err())
		}
		told <- userID
	}
	h.browser().signIn("")
	select {
	case id := <-told:
		if id != testUserID {
			t.Errorf("told of %d", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not told")
	}
	h.account.claims = func(c map[string]any) { c["nonce"] = "wrong" }
	h.browser().signIn("")
	select {
	case id := <-told:
		t.Errorf("told of %d, whose sign-in was refused", id)
	case <-time.After(50 * time.Millisecond):
	}
}
