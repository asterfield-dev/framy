// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/config"
)

// started runs an agent's first framy login: it ends at once with the code
// for the person, exit 3, and polls nothing.
func (h *harness) started() map[string]any {
	h.t.Helper()
	polls := h.f.pollCount
	r := h.run("login")
	e := r.failed(h.t, agentapi.ExitPerson, agentapi.ErrAuthorizationPending)
	if n := len(r.lines(h.t)); n != 1 {
		h.t.Errorf("printed %d lines, want one envelope: %s", n, r.stdout)
	}
	if h.f.pollCount != polls {
		h.t.Error("a code nobody has seen was polled")
	}
	return e
}

func TestLoginWaitsThroughPendingAndSlowDown(t *testing.T) {
	h := newHarness(t)
	h.env["CLAUDECODE"] = "1"
	h.f.polls = []string{"authorization_pending", "slow_down", "authorization_pending", ""}

	e := h.started()
	x := extra(e)
	if e["hint"] != "framy login" || x["user_code"] != "KXWP-4RTM" || x["verification_uri_complete"] != h.f.srv.URL+"/link?c=KXWP-4RTM" ||
		x["verification_uri"] != h.f.srv.URL+"/link" || x["expires_at"] != "2026-12-01T12:10:00Z" || x["resumed"] != false || x["browser"] != false {
		t.Errorf("error %v", e)
	}
	if msg := e["message"].(string); !strings.Contains(msg, "confirm the code KXWP-4RTM") {
		t.Errorf("message %q", msg)
	}

	r := h.run("login")
	if r.code != 0 {
		t.Fatalf("exit %d: %s %s", r.code, r.stdout, r.stderr)
	}
	if n := len(r.lines(t)); n != 1 {
		t.Errorf("printed %d lines, want one envelope: %s", n, r.stdout)
	}
	var out loginOut
	r.data(t, &out)
	if out.UserID != 42 || out.Server != h.f.srv.URL || out.Label != "Claude Code on MacBook-Pro" || out.SavedTo != h.paths.Credentials() {
		t.Errorf("result %+v", out)
	}

	// The device flow as RFC 8628 has it: the interval between polls, and
	// after slow_down the interval the server names (10 s here).
	want := []time.Duration{5 * time.Second, 5 * time.Second, 10 * time.Second, 10 * time.Second}
	if len(h.clock.sleeps) != len(want) {
		t.Fatalf("slept %v, want %v", h.clock.sleeps, want)
	}
	for i := range want {
		if h.clock.sleeps[i] != want[i] {
			t.Errorf("sleep %d is %v, want %v (all %v)", i, h.clock.sleeps[i], want[i], h.clock.sleeps)
		}
	}
	if len(h.f.starts) != 1 || h.f.starts[0].Client != "framy-cli/0.1.0-alpha.12" || h.f.starts[0].Label != "Claude Code on MacBook-Pro" {
		t.Errorf("POST /auth/device got %+v", h.f.starts)
	}
	for _, ua := range h.f.agents {
		if ua != "framy-cli/0.1.0-alpha.12 (linux/arm64)" {
			t.Errorf("User-Agent %q", ua)
		}
	}

	info, err := os.Stat(h.paths.Credentials())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("credentials.json has mode %#o, want 0600", info.Mode().Perm())
	}
	creds, err := config.LoadCredentials(h.paths.Credentials())
	if err != nil || creds.Servers[h.f.srv.URL].Token != h.f.token {
		t.Errorf("saved %+v, %v", creds, err)
	}
	if _, err := os.Stat(h.paths.PendingLogin()); !os.IsNotExist(err) {
		t.Errorf("the pending sign-in is left: %v", err)
	}
	// Linux without a display opens no browser.
	if len(h.opened) != 0 {
		t.Errorf("opened %v without a display", h.opened)
	}
}

func TestLoginSlowDownWithoutAnInterval(t *testing.T) {
	h := newHarness(t)
	h.f.polls = []string{"slow_down_bare", ""}
	h.started()
	if r := h.run("login"); r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stdout)
	}
	if want := []time.Duration{5 * time.Second, 10 * time.Second}; len(h.clock.sleeps) != 2 || h.clock.sleeps[1] != want[1] {
		t.Errorf("slept %v, want %v: 5 s more after a slow_down that names no interval", h.clock.sleeps, want)
	}
}

func TestLoginRefused(t *testing.T) {
	for _, tc := range []struct{ poll, code string }{
		{"access_denied", agentapi.ErrAccessDenied},
		{"expired_token", agentapi.ErrExpiredToken},
	} {
		t.Run(tc.poll, func(t *testing.T) {
			h := newHarness(t)
			h.f.polls = []string{"authorization_pending", tc.poll}
			h.started()
			r := h.run("login")
			e := r.failed(t, agentapi.ExitPerson, tc.code)
			if e["hint"] != "framy login" {
				t.Errorf("hint %v", e["hint"])
			}
			if _, err := os.Stat(h.paths.PendingLogin()); !os.IsNotExist(err) {
				t.Errorf("a refused sign-in is kept: %v", err)
			}
			if _, err := os.Stat(h.paths.Credentials()); !os.IsNotExist(err) {
				t.Errorf("a token file was written: %v", err)
			}
		})
	}
}

func TestLoginCodeExpiresWhileNobodyAnswers(t *testing.T) {
	h := newHarness(t)
	h.f.polls = []string{"authorization_pending"}
	h.started()
	r := h.run("login", "--timeout", "1h")
	r.failed(t, agentapi.ExitPerson, agentapi.ErrExpiredToken)
	var total time.Duration
	for _, d := range h.clock.sleeps {
		total += d
	}
	if total != 600*time.Second {
		t.Errorf("waited %v in all, want the code's 10 minutes", total)
	}
}

func TestLoginTimesOutAndResumes(t *testing.T) {
	h := newHarness(t)
	h.f.polls = []string{"authorization_pending", "authorization_pending", "authorization_pending", ""}
	h.started()
	r := h.run("login", "--timeout", "12s")
	e := r.failed(t, agentapi.ExitPerson, agentapi.ErrAuthorizationPending)
	if e["hint"] != "framy login" || extra(e)["user_code"] != "KXWP-4RTM" || extra(e)["resumed"] != true {
		t.Errorf("error %v", e)
	}
	if !strings.Contains(e["message"].(string), "nobody has confirmed") {
		t.Errorf("message %v", e["message"])
	}
	p, err := config.LoadPending(h.paths.PendingLogin())
	if err != nil || p == nil || p.DeviceCode != "dc-1" {
		t.Fatalf("pending %+v, %v", p, err)
	}

	if r = h.run("login"); r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stdout)
	}
	if len(h.f.starts) != 1 {
		t.Errorf("asked for %d codes, want 1", len(h.f.starts))
	}
}

func TestLoginWaitsAboutAHundredSecondsForAnAgent(t *testing.T) {
	h := newHarness(t)
	h.f.polls = []string{"authorization_pending"}
	h.started()
	r := h.run("login")
	r.failed(t, agentapi.ExitPerson, agentapi.ErrAuthorizationPending)
	var total time.Duration
	for _, d := range h.clock.sleeps {
		total += d
	}
	if total != agentTimeout {
		t.Errorf("waited %v, want %v: an agent's command ends before 120 s", total, agentTimeout)
	}
}

func TestLoginKeepsPollingWhileTheServerIsAway(t *testing.T) {
	h := newHarness(t)
	h.f.polls = []string{"unavailable", ""}
	h.started()
	if r := h.run("login"); r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stdout)
	}

	// Away until the wait ends: exit 6, the same command, the code kept.
	h = newHarness(t)
	h.f.polls = []string{"unavailable"}
	h.started()
	r := h.run("login", "--timeout", "30s")
	e := r.failed(t, agentapi.ExitUnavailable, "unavailable")
	if e["hint"] != "framy login --timeout 30s" {
		t.Errorf("hint %v", e["hint"])
	}
	if p, err := config.LoadPending(h.paths.PendingLogin()); p == nil || err != nil {
		t.Errorf("the code was dropped: %v", err)
	}
}

func TestLoginOnATerminal(t *testing.T) {
	h := newHarness(t)
	h.term = true
	r := h.run("login")
	if r.code != 0 {
		t.Fatalf("exit %d: %s %s", r.code, r.stdout, r.stderr)
	}
	for _, want := range []string{
		"check that the page shows the code KXWP-4RTM",
		h.f.srv.URL + "/link?c=KXWP-4RTM",
		"Waiting for the answer; the code is good until 1 Dec 12:10 UTC.",
		"Signed in to " + h.f.srv.URL + " as user 42",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}
	if json.Valid([]byte(r.stdout)) {
		t.Errorf("a terminal got JSON: %s", r.stdout)
	}

	// --no-wait on a terminal: the link on stdout, the rest as an error.
	h = newHarness(t)
	h.term = true
	r = h.run("login", "--no-wait")
	if r.code != agentapi.ExitPerson || !strings.Contains(r.stdout, "KXWP-4RTM") ||
		!strings.Contains(r.stderr, "(authorization_pending)") || !strings.Contains(r.stderr, "next: framy login") {
		t.Errorf("--no-wait: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}

	// --json on a terminal is an agent's: a new code ends at once.
	h = newHarness(t)
	h.term = true
	r = h.run("login", "--json")
	r.failed(t, agentapi.ExitPerson, agentapi.ErrAuthorizationPending)
	if h.f.pollCount != 0 {
		t.Error("--json polled a code nobody has seen")
	}
}

func TestLoginOpensTheBrowserOnce(t *testing.T) {
	h := newHarness(t)
	h.goos = "darwin"
	e := h.started()
	if extra(e)["browser"] != true {
		t.Errorf("error %v", e)
	}
	if len(h.opened) != 1 || h.opened[0] != h.f.srv.URL+"/link?c=KXWP-4RTM" {
		t.Errorf("opened %v", h.opened)
	}
	info, err := os.Stat(h.paths.PendingLogin())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("pending file: %v %v", info, err)
	}

	// The next login waits on the same code and opens nothing again.
	r := h.run("login")
	if r.code != 0 || len(h.f.starts) != 1 || len(h.opened) != 1 {
		t.Errorf("exit %d, %d codes asked, %d pages opened", r.code, len(h.f.starts), len(h.opened))
	}
}

func TestLoginOpensOnlyTheServersPages(t *testing.T) {
	h := newHarness(t)
	h.goos = "darwin"
	r := h.run("login", "--no-browser")
	if r.code != agentapi.ExitPerson || len(h.opened) != 0 {
		t.Errorf("--no-browser: exit %d, opened %v", r.code, h.opened)
	}
	h = newHarness(t)
	h.goos = "darwin"
	h.env["SSH_CONNECTION"] = "10.0.0.1 22 10.0.0.2 22"
	if r := h.run("login"); r.code != agentapi.ExitPerson || len(h.opened) != 0 {
		t.Errorf("over SSH: exit %d, opened %v", r.code, h.opened)
	}
}

// TestLoginSendsNoTokenToTheDeviceFlow: the gate answers a cli token 403
// not_for_agents outside agentapi.CLIRoutes, so the start and the polls of
// framy login go without one, even with a stale token on disk, in JSON and
// on a terminal. The fake's gate fails the test on any token it refuses.
func TestLoginSendsNoTokenToTheDeviceFlow(t *testing.T) {
	for _, term := range []bool{false, true} {
		h := newHarness(t)
		h.term = term
		h.saveToken(h.f.srv.URL, tok("s"), 0o600)
		if !term {
			h.started()
		}
		if r := h.run("login"); r.code != 0 {
			t.Fatalf("terminal %v: exit %d: %s", term, r.code, r.stdout)
		}
		if len(h.f.starts) == 0 || h.f.pollCount == 0 {
			t.Fatalf("terminal %v: %d starts, %d polls", term, len(h.f.starts), h.f.pollCount)
		}
		if r := h.f.gateRefused(); len(r) > 0 {
			t.Errorf("terminal %v: the gate refused %v", term, r)
		}
	}
}

func TestLoginEndsTheTokenItReplaces(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, tok("o"), 0o600)
	h.started()
	if r := h.run("login"); r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stdout)
	}
	if len(h.f.loggedOut) != 1 || h.f.loggedOut[0] != tok("o") {
		t.Errorf("logged out %v, want the old token", h.f.loggedOut)
	}
}

func TestLoginRefusesALooseTokenFile(t *testing.T) {
	h := newHarness(t)
	h.saveToken("https://elsewhere.example", tok("x"), 0o644)
	r := h.run("login")
	e := r.failed(t, agentapi.ExitPerson, agentapi.ErrCredentialsUnsafe)
	if hint, _ := e["hint"].(string); !strings.HasPrefix(hint, "chmod 600 ") || !strings.Contains(hint, "credentials.json") {
		t.Errorf("hint %v", e["hint"])
	}
	if len(h.f.starts) != 0 {
		t.Error("a sign-in started into a loose file")
	}
}

func TestLoginLabel(t *testing.T) {
	host := func() (string, error) { return "MacBook-Pro.local", nil }
	for env, want := range map[string]string{
		"":                                      "framy CLI on MacBook-Pro",
		"CLAUDECODE=1":                          "Claude Code on MacBook-Pro",
		"CODEX_THREAD_ID=019a":                  "Codex on MacBook-Pro",
		"CODEX_SANDBOX=seatbelt":                "Codex on MacBook-Pro",
		"GEMINI_CLI=1":                          "Gemini CLI on MacBook-Pro",
		"CURSOR_AGENT=1":                        "Cursor on MacBook-Pro",
		"CURSOR_EXTENSION_HOST_ROLE=agent-exec": "Cursor on MacBook-Pro",
		"CURSOR_TRACE_ID=abc":                   "Cursor on MacBook-Pro",
		"AI_AGENT=opencode":                     "opencode on MacBook-Pro",
		"AI_AGENT=<b>x</b>":                     "bxb on MacBook-Pro",
	} {
		vars := map[string]string{}
		if k, v, ok := strings.Cut(env, "="); ok {
			vars[k] = v
		}
		if got := loginLabel(func(k string) string { return vars[k] }, host); got != want {
			t.Errorf("%s: %q, want %q", env, got, want)
		}
	}
	// Claude Code inside Cursor's terminal is Claude Code.
	both := map[string]string{"CLAUDECODE": "1", "CURSOR_TRACE_ID": "x", "AI_AGENT": "claude-code_2-1-333_agent"}
	if got := loginLabel(func(k string) string { return both[k] }, host); got != "Claude Code on MacBook-Pro" {
		t.Errorf("Claude Code in Cursor: %q", got)
	}
}

// moved points the harness at DefaultURL, whose server is the fake, and
// records the hosts the CLI asked.
func (h *harness) moved() *[]string {
	hosts := &[]string{}
	delete(h.env, "FRAMY_URL")
	to := strings.TrimPrefix(h.f.srv.URL, "http://")
	next := http.DefaultTransport
	h.f.srv.Client().Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		*hosts = append(*hosts, r.URL.Scheme+"://"+r.URL.Host)
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = "http", to
		return next.RoundTrip(r)
	})
	return hosts
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A framy updated from a version with the former address finds its token
// under that address, and is signed in at the new one.
func TestTheTokenOfTheFormerAddress(t *testing.T) {
	h := newHarness(t)
	hosts := h.moved()
	h.saveToken(formerURL, h.f.token, 0o600)
	if r := h.run("status"); r.code != 0 {
		t.Fatalf("status: exit %d %s", r.code, r.stdout)
	}
	for _, at := range *hosts {
		if at != DefaultURL {
			t.Errorf("asked %s", at)
		}
	}

	// A new sign-in takes its place and ends its session.
	old := h.f.token
	h.f.set(func() { h.f.token = tok("n"); h.f.tokens[h.f.token] = true })
	h.run("login", "--no-browser")
	h.clock.advance(time.Minute)
	if r := h.run("login", "--no-browser"); r.code != 0 {
		t.Fatalf("login: exit %d %s", r.code, r.stdout)
	}
	creds, err := config.LoadCredentials(h.paths.Credentials())
	if err != nil || len(creds.Servers) != 1 || creds.Servers[DefaultURL].Token != tok("n") {
		t.Errorf("saved %+v, %v", creds, err)
	}
	if fmt.Sprint(h.f.loggedOut) != fmt.Sprint([]string{old}) {
		t.Errorf("ended %v, want the token of the former address", h.f.loggedOut)
	}

	// An older framy on this machine may sign in again at the former
	// address: signing out leaves neither token.
	creds.Servers[formerURL] = config.Login{Token: tok("o"), UserID: 42}
	if err := creds.Save(h.paths.Credentials()); err != nil {
		t.Fatal(err)
	}
	h.f.loggedOut = nil
	if r := h.run("logout"); r.code != 0 {
		t.Fatalf("logout: exit %d %s", r.code, r.stdout)
	}
	if fmt.Sprint(h.f.loggedOut) != fmt.Sprint([]string{tok("n"), tok("o")}) {
		t.Errorf("ended %v, want both", h.f.loggedOut)
	}
	if _, err := os.Stat(h.paths.Credentials()); !os.IsNotExist(err) {
		t.Errorf("the token file is left: %v", err)
	}
}

// The former address is one of DefaultURL's alone: its token goes to no
// other server, and DefaultURL's never goes back to it.
func TestTheFormerAddressIsNoOtherServers(t *testing.T) {
	for _, c := range []struct{ saved, asked string }{
		{formerURL, "https://framy-test.asterfield.dev"},
		{formerURL, "https://framy.asterfield.dev.example"},
		{formerURL, "https://framy.asterfield.dev:8443"},
		{DefaultURL, formerURL},
	} {
		h := newHarness(t)
		hosts := h.moved()
		h.env["FRAMY_URL"] = c.asked
		h.saveToken(c.saved, h.f.token, 0o600)
		h.run("status").failed(t, agentapi.ExitPerson, agentapi.ErrSignIn)
		if len(*hosts) != 0 {
			t.Errorf("a token of %s: asked %v", c.saved, *hosts)
		}
	}
}
