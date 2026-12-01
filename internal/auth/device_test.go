// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/metrics"
)

// cli is the framy CLI against the harness: no cookies, and a bearer token
// once it has one, which it sends to the agent API and never to sign-in.
type cli struct {
	h *harness
	b *browser
	// anon makes the calls of `framy login`, which carry no token.
	anon *browser
}

func (h *harness) cli() *cli { return &cli{h: h, b: h.browser(), anon: h.browser()} }

// start is `framy login` asking for a code.
func (c *cli) start(client, label string, headers ...string) agentapi.DeviceCode {
	c.h.t.Helper()
	body, _ := json.Marshal(agentapi.DeviceStart{Client: client, Label: label})
	r := c.anon.do(http.MethodPost, "/auth/device", string(body), headers...)
	if r.code != http.StatusOK {
		c.h.t.Fatalf("POST /auth/device: %d %s", r.code, r.body)
	}
	var out agentapi.DeviceCode
	mustJSON(c.h.t, r.body, &out)
	return out
}

// poll is one poll; it returns the token once there is one, or the error.
func (c *cli) poll(device string) (agentapi.DeviceToken, agentapi.Error) {
	c.h.t.Helper()
	body, _ := json.Marshal(agentapi.DevicePoll{DeviceCode: device})
	r := c.anon.do(http.MethodPost, "/auth/device/token", string(body))
	switch r.code {
	case http.StatusOK:
		var tok agentapi.DeviceToken
		mustJSON(c.h.t, r.body, &tok)
		return tok, agentapi.Error{}
	case http.StatusBadRequest:
		var e agentapi.Error
		mustJSON(c.h.t, r.body, &e)
		return agentapi.DeviceToken{}, e
	}
	c.h.t.Fatalf("POST /auth/device/token: %d %s", r.code, r.body)
	return agentapi.DeviceToken{}, agentapi.Error{}
}

// wantPoll polls and checks the error code ("" for a token).
func (c *cli) wantPoll(device, code string) agentapi.DeviceToken {
	c.h.t.Helper()
	tok, e := c.poll(device)
	if e.Code != code {
		c.h.t.Fatalf("poll: %q, want %q", e.Code, code)
	}
	return tok
}

// login is the whole of `framy login` with the person approving in b.
func (c *cli) login(person *browser, label string) agentapi.DeviceToken {
	c.h.t.Helper()
	code := c.start("framy-cli/0.1.0", label)
	if r := person.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNoContent {
		c.h.t.Fatalf("approve: %d %s", r.code, r.body)
	}
	tok := c.wantPoll(code.DeviceCode, "")
	c.b.bearer = tok.Token
	return tok
}

func deviceCount(t *testing.T, result string) int {
	t.Helper()
	var sb strings.Builder
	metrics.Write(&sb)
	name := `framy_device_logins_total{result="` + result + `"} `
	for _, line := range strings.Split(sb.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, name); ok {
			n, err := strconv.Atoi(rest)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	return 0
}

var shownCode = regexp.MustCompile(`^[` + userCodeAlphabet + `]{4}-[` + userCodeAlphabet + `]{4}$`)

// The flow of docs/agents.md from end to end: the CLI asks, polls while the
// person looks, the person approves on the site, the next poll gets the
// token once, and the token signs the CLI in.
func TestDeviceSignIn(t *testing.T) {
	h := newHarness(t)
	person := h.signInAs(testUserID)
	agent := h.cli()
	started, issued := deviceCount(t, "started"), deviceCount(t, "issued")

	code := agent.start("framy-cli/0.1.0-alpha.12", "Claude Code on MacBook-Pro")
	if !shownCode.MatchString(code.UserCode) {
		t.Errorf("user_code %q", code.UserCode)
	}
	if _, ok := hashToken(code.DeviceCode); !ok {
		t.Errorf("device_code %q is not 43 characters of base64url", code.DeviceCode)
	}
	if code.VerificationURI != testSiteURL+"/link" || code.VerificationURIComplete != testSiteURL+"/link?c="+code.UserCode {
		t.Errorf("links %q, %q", code.VerificationURI, code.VerificationURIComplete)
	}
	if code.ExpiresIn != 600 || code.Interval != 5 {
		t.Errorf("expires_in %d, interval %d", code.ExpiresIn, code.Interval)
	}
	agent.wantPoll(code.DeviceCode, agentapi.ErrAuthorizationPending)

	// The page shows what the CLI said of itself.
	r := person.get("/api/device/" + code.UserCode)
	var link agentapi.DeviceRequest
	mustJSON(t, r.body, &link)
	if r.code != http.StatusOK || link.UserCode != code.UserCode || link.Label != "Claude Code on MacBook-Pro" ||
		link.Client != "framy-cli/0.1.0-alpha.12" ||
		!link.ExpiresAt.Equal(h.clock.Now().Add(10*time.Minute)) || !link.CreatedAt.Equal(h.clock.Now()) {
		t.Fatalf("GET /api/device: %d %s", r.code, r.body)
	}
	// A person types it in any case, with or without the dash.
	for _, typed := range []string{strings.ToLower(code.UserCode), strings.ReplaceAll(code.UserCode, "-", "")} {
		if r := person.get("/api/device/" + typed); r.code != http.StatusOK {
			t.Errorf("GET /api/device/%s: %d", typed, r.code)
		}
	}

	if r := person.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNoContent {
		t.Fatalf("approve: %d %s", r.code, r.body)
	}
	h.clock.Advance(5 * time.Second)
	tok := agent.wantPoll(code.DeviceCode, "")
	if !strings.HasPrefix(tok.Token, "fy_") || len(tok.Token) != 46 || tok.TokenType != "Bearer" ||
		tok.ExpiresIn != int(CLISessionLife.Seconds()) || tok.UserID != testUserID {
		t.Fatalf("token answer %+v", tok)
	}
	if _, ok := hashToken(strings.TrimPrefix(tok.Token, "fy_")); !ok {
		t.Errorf("the token after fy_ is not 43 characters of base64url")
	}

	// The token works on the agent API, as a bearer, and on nothing of the
	// person's own: /api/me answers not_for_agents.
	agent.b.bearer = tok.Token
	if r := agent.b.status(); r.code != http.StatusOK || !strings.Contains(r.body, strconv.FormatInt(testUserID, 10)) {
		t.Fatalf("the agent API with the CLI's token: %d %s", r.code, r.body)
	}
	if r := agent.b.me(); r.code != http.StatusForbidden || !strings.Contains(r.body, agentapi.ErrNotForAgents) {
		t.Errorf("/api/me with the CLI's token: %d %s", r.code, r.body)
	}
	// Only its hash is kept, and the session is a cli one with the device's words.
	s, ok := h.sessions.(*memSessions).row(sha256Of(tok.Token))
	if !ok || s.Kind != KindCLI || s.Label != "Claude Code on MacBook-Pro" || s.Client != "framy-cli/0.1.0-alpha.12" || s.ID == "" {
		t.Fatalf("stored session %+v, %v", s, ok)
	}

	// The code gave its token: polling again or answering again finds nothing.
	h.clock.Advance(5 * time.Second)
	agent.wantPoll(code.DeviceCode, agentapi.ErrExpiredToken)
	if r := person.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNotFound {
		t.Errorf("approving a used code: %d", r.code)
	}
	if r := person.get("/api/device/" + code.UserCode); r.code != http.StatusNotFound {
		t.Errorf("showing a used code: %d", r.code)
	}
	if deviceCount(t, "started") != started+1 || deviceCount(t, "issued") != issued+1 {
		t.Error("the metric did not count the start and the token")
	}
}

func sha256Of(s string) [32]byte {
	_, h, _ := bearerToken(s)
	return h
}

// A code waits ten minutes; after that nothing can answer it and the CLI
// is told to start again.
func TestDeviceCodeExpires(t *testing.T) {
	h := newHarness(t)
	person := h.signInAs(testUserID)
	agent := h.cli()
	code := agent.start("framy-cli/0.1.0", "laptop")
	h.clock.Advance(10 * time.Minute)
	agent.wantPoll(code.DeviceCode, agentapi.ErrExpiredToken)
	if r := person.get("/api/device/" + code.UserCode); r.code != http.StatusNotFound {
		t.Errorf("an expired code is shown: %d", r.code)
	}
	if r := person.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNotFound {
		t.Errorf("an expired code is approved: %d", r.code)
	}

	// Approved in time but collected late is expired too.
	code = agent.start("framy-cli/0.1.0", "laptop")
	if r := person.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNoContent {
		t.Fatalf("approve: %d", r.code)
	}
	h.clock.Advance(10*time.Minute + time.Second)
	agent.wantPoll(code.DeviceCode, agentapi.ErrExpiredToken)
	// A start takes the sign-ins that expired with it: of the three made
	// here, only the new one is kept.
	agent.start("framy-cli/0.1.0", "laptop")
	if n := h.sessions.(*memSessions).deviceCount(); n != 1 {
		t.Errorf("%d sign-ins kept after a start, want only the new one", n)
	}
	// Garbage and codes framy never made are the same answer.
	agent.wantPoll("not a device code", agentapi.ErrExpiredToken)
	if dc, _, _ := newToken(); dc != "" {
		agent.wantPoll(dc, agentapi.ErrExpiredToken)
	}
	if r := agent.anon.do(http.MethodPost, "/auth/device/token", "{"); r.code != http.StatusBadRequest || !strings.Contains(r.body, "bad_request") {
		t.Errorf("a body that is not JSON: %d %s", r.code, r.body)
	}
}

// A refusal reaches the CLI once; the code is done after it.
func TestDeviceRefused(t *testing.T) {
	h := newHarness(t)
	person := h.signInAs(testUserID)
	agent := h.cli()
	code := agent.start("framy-cli/0.1.0", "laptop")
	if r := person.do(http.MethodPost, "/api/device/"+code.UserCode+"/deny", ""); r.code != http.StatusNoContent {
		t.Fatalf("deny: %d %s", r.code, r.body)
	}
	// Nothing is left to show, and approving after it is no.
	if r := person.get("/api/device/" + code.UserCode); r.code != http.StatusNotFound {
		t.Errorf("after deny: %d %s", r.code, r.body)
	}
	if r := person.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNotFound {
		t.Errorf("approve after deny: %d", r.code)
	}
	if r := person.do(http.MethodPost, "/api/device/"+code.UserCode+"/deny", ""); r.code != http.StatusNoContent {
		t.Errorf("deny again: %d", r.code)
	}
	agent.wantPoll(code.DeviceCode, agentapi.ErrAccessDenied)
	agent.wantPoll(code.DeviceCode, agentapi.ErrExpiredToken)
	if n := h.sessions.(*memSessions).count(); n != 1 {
		t.Errorf("%d sessions, want the person's own only", n)
	}
}

// One approval per code, and only by the person who gave it: another
// person sees nothing of it.
func TestDeviceIsAnsweredOnce(t *testing.T) {
	h := newHarness(t)
	ann := h.signInAs(testUserID)
	bob := h.signInAs(testUserID + 1)
	agent := h.cli()
	code := agent.start("framy-cli/0.1.0", "laptop")
	if r := ann.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNoContent {
		t.Fatalf("approve: %d", r.code)
	}
	if r := ann.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNoContent {
		t.Errorf("the same person approving again: %d", r.code)
	}
	if r := ann.do(http.MethodPost, "/api/device/"+code.UserCode+"/deny", ""); r.code != http.StatusNotFound {
		t.Errorf("denying after approving: %d", r.code)
	}
	for _, path := range []string{"", "/approve", "/deny"} {
		method := http.MethodPost
		if path == "" {
			method = http.MethodGet
		}
		if r := bob.do(method, "/api/device/"+code.UserCode+path, ""); r.code != http.StatusNotFound {
			t.Errorf("another person %s %q: %d %s", method, path, r.code, r.body)
		}
	}
	if tok := agent.wantPoll(code.DeviceCode, ""); tok.UserID != testUserID {
		t.Errorf("the token is %d's", tok.UserID)
	}
}

// Polling is one request per interval of each device code with a burst of
// 2; over it is a JSON slow_down with 5 s more, never a 429, and another
// code from the same address is not held back by it.
func TestDevicePollingTooFast(t *testing.T) {
	h := newHarness(t)
	agent, other := h.cli(), h.cli()
	slow := deviceCount(t, "slow_down")
	code := agent.start("framy-cli/0.1.0", "laptop")
	otherCode := other.start("framy-cli/0.1.0", "desktop")
	// A timer or a network that jitters may bring two at once.
	agent.wantPoll(code.DeviceCode, agentapi.ErrAuthorizationPending)
	agent.wantPoll(code.DeviceCode, agentapi.ErrAuthorizationPending)
	r := agent.anon.do(http.MethodPost, "/auth/device/token", `{"device_code":"`+code.DeviceCode+`"}`)
	var e agentapi.Error
	mustJSON(t, r.body, &e)
	if r.code != http.StatusBadRequest || e.Code != agentapi.ErrSlowDown || e.Interval != 10 {
		t.Fatalf("a third at once: %d %s", r.code, r.body)
	}
	other.wantPoll(otherCode.DeviceCode, agentapi.ErrAuthorizationPending)
	h.clock.Advance(5 * time.Second)
	agent.wantPoll(code.DeviceCode, agentapi.ErrAuthorizationPending)
	if _, e := agent.poll(code.DeviceCode); e.Code != agentapi.ErrSlowDown {
		t.Fatalf("at once after the interval: %+v", e)
	}
	if deviceCount(t, "slow_down") != slow+2 {
		t.Error("slow_down is not counted")
	}
	// Refused polls do not hold back the answer: once approved, the next
	// poll the bucket lets through gets the token.
	person := h.signInAs(testUserID)
	if r := person.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNoContent {
		t.Fatalf("approve: %d", r.code)
	}
	h.clock.Advance(5 * time.Second)
	if tok := agent.wantPoll(code.DeviceCode, ""); tok.UserID != testUserID {
		t.Errorf("token %+v", tok)
	}
}

// A CLI's token reaches the agent API, the uploads and its logout, and
// nothing else: not another device's code, the sessions, the account or the
// keys. Only a person in a browser or the Mini App confirms a device.
func TestACLITokenReachesOnlyTheAgentRoutes(t *testing.T) {
	h := newHarness(t)
	person := h.signInAs(testUserID)
	first := h.cli()
	first.login(person, "first")
	second := h.cli()
	code := second.start("framy-cli/0.1.0", "second")
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/device/" + code.UserCode},
		{http.MethodPost, "/api/device/" + code.UserCode + "/approve"},
		{http.MethodPost, "/api/device/" + code.UserCode + "/deny"},
		{http.MethodGet, "/api/sessions"},
		{http.MethodDelete, "/api/sessions/00000000-0000-4000-8000-000000000001"},
		{http.MethodPost, "/auth/logout/all"},
		{http.MethodGet, "/api/me"},
		{http.MethodDelete, "/api/me"},
		{http.MethodPatch, "/api/me"},
		{http.MethodPut, "/api/connections/openai"},
		{http.MethodPost, "/api/files/1/share"},
		{http.MethodGet, "/api/jobs"},
		{http.MethodGet, "/api/open"},
		{http.MethodDelete, "/api/uploads"},
		{http.MethodGet, "/api/agent/v1/../../me"},
	} {
		r := first.b.do(c.method, c.path, "")
		if r.code != http.StatusForbidden || !strings.Contains(r.body, `"error":"not_for_agents"`) {
			t.Errorf("%s %s with a CLI's token: %d %s", c.method, c.path, r.code, r.body)
		}
	}
	// What only has its form is refused the same; a token of another
	// length that starts with fy_ is the site's or the Mini App's kind.
	fake := &browser{h: h, cookies: map[string]string{}, bearer: "fy_" + strings.Repeat("!", 43)}
	if r := fake.me(); r.code != http.StatusForbidden {
		t.Errorf("fy_ and 43 of garbage on /api/me: %d", r.code)
	}
	fake.bearer = "fy_" + strings.Repeat("A", 40)
	if r := fake.me(); r.code != http.StatusUnauthorized || !strings.Contains(r.body, `"sign_in"`) {
		t.Errorf("43 characters that start with fy_ on /api/me: %d %s", r.code, r.body)
	}
	second.wantPoll(code.DeviceCode, agentapi.ErrAuthorizationPending)
	if r := first.b.status(); r.code != http.StatusOK {
		t.Errorf("the agent API: %d", r.code)
	}

	// The Mini App can answer a code; the site and the Mini App pass the gate.
	app := h.browser()
	h.mini(app, signInitData(testBotToken, miniAppFields(h.clock.Now(), testUserID)), http.StatusOK)
	if r := app.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNoContent {
		t.Errorf("approve in the Mini App: %d %s", r.code, r.body)
	}
	if r := person.me(); r.code != http.StatusOK {
		t.Errorf("the site's /api/me: %d", r.code)
	}
	// Nobody signed in is asked to sign in.
	if r := h.browser().get("/api/device/" + code.UserCode); r.code != http.StatusUnauthorized {
		t.Errorf("nobody: %d", r.code)
	}
}

// The allowlist as data: every route it names takes a CLI's token, by its
// method and its path, and nothing else does. Without the gate, Person
// still takes a CLI's token for nobody outside it.
func TestAgentRoutes(t *testing.T) {
	for _, c := range []struct {
		method, path string
		ok           bool
	}{
		{http.MethodGet, "/api/agent/v1/meta", true},
		{http.MethodPost, "/api/agent/v1/runs", true},
		{http.MethodGet, "/api/agent/v1/models/google/veo-3.1", true},
		{http.MethodPost, "/api/uploads", true},
		{http.MethodPost, "/api/videos/uploads", true},
		{http.MethodPost, "/api/videos", true},
		{http.MethodGet, "/api/videos/abc", true},
		{http.MethodHead, "/api/videos/abc", true},
		{http.MethodPost, "/api/files/12/last-frame", true},
		{http.MethodPost, "/auth/logout", true},
		{http.MethodGet, "/api/agent/v2/meta", false},
		{http.MethodGet, "/api/uploads", false},
		{http.MethodDelete, "/api/videos/abc", false},
		{http.MethodPost, "/api/files/12/share", false},
		{http.MethodPost, "/auth/logout/all", false},
		{http.MethodGet, "/api/me", false},
		{http.MethodGet, "/", false},
	} {
		r, _ := http.NewRequest(c.method, "https://framy.test"+c.path, nil)
		if got := agentRoute(r); got != c.ok {
			t.Errorf("%s %s: %v", c.method, c.path, got)
		}
	}

	h := newHarness(t)
	person := h.signInAs(testUserID)
	agent := h.cli()
	tok := agent.login(person, "laptop")
	for path, want := range map[string]bool{"/api/agent/v1/status": true, "/api/me": false} {
		r, _ := http.NewRequest(http.MethodGet, "https://framy.test"+path, nil)
		r.Header.Set("Authorization", "Bearer "+tok.Token)
		if _, ok := h.auth.Person(r); ok != want {
			t.Errorf("Person on %s without the gate: %v", path, ok)
		}
	}
}

// Codes that cannot be codes are refused before any lookup.
func TestUserCodes(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		c, err := newUserCode()
		if err != nil {
			t.Fatal(err)
		}
		if len(c) != userCodeLen || strings.Trim(c, userCodeAlphabet) != "" {
			t.Fatalf("code %q", c)
		}
		seen[c] = true
	}
	if len(seen) < 199 {
		t.Errorf("%d distinct codes of 200", len(seen))
	}
	for in, want := range map[string]string{
		"KXWP-BRTM":   "KXWPBRTM",
		"kxwpbrtm":    "KXWPBRTM",
		" kxwp brtm ": "KXWPBRTM",
		"KXWP-BRT":    "",
		"KXWP-BRTMM":  "",
		"KXWP-4RTM":   "",
		"KXWP-BRTA":   "",
		"KXWP-BRTМ":   "", // a Cyrillic М
		"":            "",
	} {
		got, ok := normalUserCode(in)
		if got != want || ok != (want != "") {
			t.Errorf("normalUserCode(%q) = %q, %v", in, got, ok)
		}
	}
	// RFC 8628's alphabet: twenty consonants, no vowel and no digit.
	if userCodeAlphabet != "BCDFGHJKLMNPQRSTVWXZ" {
		t.Errorf("alphabet %q", userCodeAlphabet)
	}
	h := newHarness(t)
	person := h.signInAs(testUserID)
	for _, bad := range []string{"KXWP-4RTM", "x", strings.Repeat("K", 40)} {
		if r := person.get("/api/device/" + bad); r.code != http.StatusNotFound {
			t.Errorf("%q: %d", bad, r.code)
		}
	}
}

// What a device says of itself is shown as sent, but for control and
// bidi characters, which would make the page read otherwise, and at most 64
// characters.
func TestDeviceWordsAreCleaned(t *testing.T) {
	for in, want := range map[string]string{
		"Claude Code on MacBook-Pro":    "Claude Code on MacBook-Pro",
		"  two\t\nlines \x00 here  ":    "  twolines  here  ",
		"evil\u202egnp.exe":             "evilgnp.exe",
		"a\u2066b\u2069c\u200fd\u061ce": "abcde",
		"zero\u200bwidth":               "zerowidth",
		"line\u2028two\u2029three":      "linetwothree",
		"x\U000E0041y":                  "xy",
		"soft\u00adhy":                  "softhy",
		"\ufeffbom":                     "bom",
		"Ann\u200d\u2060\u180eBob":      "AnnBob",
		"кириллица и 漢字 ok":             "кириллица и 漢字 ok",
		"bad \xff utf8":                 "bad  utf8",
		strings.Repeat("ж", maxLabel+5): strings.Repeat("ж", maxLabel),
	} {
		if got := clean(in, maxLabel); got != want {
			t.Errorf("clean(%q) = %q, want %q", in, got, want)
		}
	}
	if maxLabel != 64 {
		t.Errorf("a label is at most %d characters", maxLabel)
	}

	h := newHarness(t)
	person := h.signInAs(testUserID)
	// The client is cleaned and cut as the label is.
	code := h.cli().start("framy\u202ecli"+strings.Repeat("c", 100), "on\u202eline")
	var link agentapi.DeviceRequest
	mustJSON(t, person.get("/api/device/"+code.UserCode).body, &link)
	if link.Client != "framycli"+strings.Repeat("c", maxLabel-8) || link.Label != "online" {
		t.Errorf("shown %q, %q", link.Client, link.Label)
	}
}

// Where a sign-in came from is Cloudflare's word, and only from the proxy
// framy trusts.
func TestDeviceCountry(t *testing.T) {
	for _, c := range []struct {
		trusted     bool
		header, out string
	}{
		{true, "DE", "DE"},
		{true, "de", "DE"},
		{true, "T1", "T1"},
		{true, "XX", ""},
		{true, "DEU", ""},
		{true, "", ""},
		{false, "DE", ""},
	} {
		var h *harness
		if c.trusted {
			h = newHarness(t, withTrustedProxy())
		} else {
			h = newHarness(t)
		}
		person := h.signInAs(testUserID)
		code := h.cli().start("framy-cli/0.1.0", "laptop", "CF-IPCountry", c.header)
		var link agentapi.DeviceRequest
		mustJSON(t, person.do(http.MethodGet, "/api/device/"+code.UserCode, "", "CF-IPCountry", c.header).body, &link)
		if link.Country != c.out || link.YourCountry != c.out {
			t.Errorf("trusted %v, CF-IPCountry %q: %q and %q, want %q", c.trusted, c.header, link.Country, link.YourCountry, c.out)
		}
	}
}

// The page learns both countries, so it can say when the person answering
// is not where the request came from.
func TestDeviceCountriesDiffer(t *testing.T) {
	h := newHarness(t, withTrustedProxy())
	person := h.signInAs(testUserID)
	code := h.cli().start("framy-cli/0.1.0", "laptop", "CF-IPCountry", "NL")
	var link agentapi.DeviceRequest
	mustJSON(t, person.do(http.MethodGet, "/api/device/"+code.UserCode, "", "CF-IPCountry", "UA").body, &link)
	if link.Country != "NL" || link.YourCountry != "UA" {
		t.Errorf("countries %q and %q", link.Country, link.YourCountry)
	}
}

// Without the site's sign-in nobody can confirm a code, so none is given.
func TestDeviceSignInNeedsTheSite(t *testing.T) {
	h := newHarness(t, withoutClient())
	r := h.browser().do(http.MethodPost, "/auth/device", `{"client":"framy-cli/0.1.0","label":"x"}`)
	if r.code != http.StatusServiceUnavailable {
		t.Errorf("%d %s", r.code, r.body)
	}
	// Nor is there a key to find one by.
	dc, _, _ := newToken()
	if r := h.browser().do(http.MethodPost, "/auth/device/token", `{"device_code":"`+dc+`"}`); r.code != http.StatusServiceUnavailable {
		t.Errorf("poll: %d %s", r.code, r.body)
	}
}

// The codes are kept as HMAC-SHA256 under the stack's own key: not the
// plain SHA-256 that trying 20^8 user codes undoes, one kind of code never
// the other's, and another key another value.
func TestCodesAreKeyed(t *testing.T) {
	h := newHarness(t)
	code := "BCDFGHJK"
	got := h.auth.codeHash(userCodeKind, code)
	if got != h.auth.codeHash(userCodeKind, code) {
		t.Fatal("the same code hashes two ways")
	}
	if got == sha256.Sum256([]byte(code)) || got == h.auth.codeHash(deviceCodeKind, code) {
		t.Error("a user code is kept as a plain hash or as a device code")
	}
	if len(h.auth.deviceKey) != sha256.Size || bytes.Equal(h.auth.deviceKey, h.auth.loginKey) {
		t.Errorf("the device key is %d bytes, or the login cookie's", len(h.auth.deviceKey))
	}
	other := &Auth{deviceKey: bytes.Repeat([]byte{1}, sha256.Size)}
	if other.codeHash(userCodeKind, code) == got {
		t.Error("another key gives the same value")
	}
}

// Starting has a class of its own by address; polling is held per device
// code, since a CLI polls every five seconds for up to ten minutes.
func TestDeviceRateLimits(t *testing.T) {
	h := newHarness(t, withRealLimits())
	agent := h.cli()
	var code agentapi.DeviceCode
	refused := -1
	for i := range 20 {
		r := agent.anon.do(http.MethodPost, "/auth/device", `{"client":"framy-cli/0.1.0"}`)
		if r.code == http.StatusTooManyRequests {
			refused = i
			break
		}
		mustJSON(t, r.body, &code)
	}
	if refused != 3 {
		t.Errorf("starting was refused at %d, want 3 (its class's burst)", refused)
	}
	// The rest of /auth keeps its own allowance.
	if r := agent.anon.do(http.MethodPost, "/auth/logout", ""); r.code != http.StatusNoContent {
		t.Errorf("logout after starting was refused: %d", r.code)
	}
	for i := range 40 {
		h.clock.Advance(5 * time.Second)
		if _, e := agent.poll(code.DeviceCode); e.Code != agentapi.ErrAuthorizationPending {
			t.Fatalf("poll %d: %+v", i, e)
		}
	}

	// Answering codes is held by person, 5 at once and then 10 a minute,
	// under the address's 10; the auth class's other routes are not.
	person := h.signInAs(testUserID)
	tries := 0
	for i := range 10 {
		r := person.do(http.MethodGet, "/api/device/BCDF-GHJK", "")
		if r.code == http.StatusTooManyRequests {
			break
		}
		if r.code != http.StatusNotFound {
			t.Fatalf("try %d: %d", i, r.code)
		}
		tries++
	}
	if tries != 5 {
		t.Errorf("a person tried %d codes at once, want 5", tries)
	}
	if r := person.do(http.MethodPost, "/auth/logout", ""); r.code != http.StatusNoContent {
		t.Errorf("logout after the device class's limit: %d", r.code)
	}
}

// A store that fails says unavailable, and nothing of the flow reaches the
// log: no code, no token, no label.
func TestNothingOfADeviceSignInIsLogged(t *testing.T) {
	h := newHarness(t)
	person := h.signInAs(testUserID)
	agent := h.cli()
	label := "Secret Label of a Laptop"
	code := agent.start("framy-cli/0.1.0", label)
	tok := func() agentapi.DeviceToken {
		if r := person.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusNoContent {
			t.Fatalf("approve: %d", r.code)
		}
		return agent.wantPoll(code.DeviceCode, "")
	}()
	agent.b.bearer = tok.Token
	agent.b.status()

	mem := h.sessions.(*memSessions)
	mem.mu.Lock()
	mem.err = errors.New("the database is down")
	mem.mu.Unlock()
	if r := agent.anon.do(http.MethodPost, "/auth/device", `{"client":"c","label":"`+label+`"}`); r.code != http.StatusServiceUnavailable {
		t.Errorf("start with the store down: %d", r.code)
	}
	if r := agent.anon.do(http.MethodPost, "/auth/device/token", `{"device_code":"`+code.DeviceCode+`"}`); r.code != http.StatusServiceUnavailable {
		t.Errorf("poll with the store down: %d", r.code)
	}
	if r := person.do(http.MethodPost, "/api/device/"+code.UserCode+"/approve", ""); r.code != http.StatusServiceUnavailable && r.code != http.StatusNotFound {
		t.Errorf("approve with the store down: %d", r.code)
	}

	logs := h.logText()
	if !strings.Contains(logs, "the database is down") {
		t.Fatalf("the failures were not logged:\n%s", logs)
	}
	plain, _ := normalUserCode(code.UserCode)
	for _, s := range []string{code.DeviceCode, code.UserCode, plain, tok.Token, strings.TrimPrefix(tok.Token, "fy_"), label} {
		if strings.Contains(logs, s) {
			t.Errorf("the log holds %q", s)
		}
	}
}
