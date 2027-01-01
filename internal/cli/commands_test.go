// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

func TestStatus(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	r := h.run("status")
	var out statusOut
	r.data(t, &out)
	if out.Server != h.f.srv.URL || out.UserID != 42 || len(out.Connections) != 2 ||
		out.Connections[0].LeftUSD == nil || *out.Connections[0].LeftUSD != 8.77 {
		t.Errorf("status %+v", out)
	}

	h.term = true
	r = h.run("status")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	for _, want := range []string{
		"Ada (id 42) on " + h.f.srv.URL,
		"openrouter ...x7Qk  valid  spent $1.23, $0.4 in 30 days, $8.77 left",
		"openai     ...ab12  verified  spent $0.041, $0.041 in 30 days, the provider does not say what is left",
		"files 12 (5.0 MB)",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}

	// ElevenLabs capabilities and credit counts appear in text output.
	h.f.status.Connections = append(h.f.status.Connections,
		agentapi.Connection{
			Provider: agentapi.PayElevenLabs, Last4: "el99", Status: "valid",
			Capabilities: &agentapi.Capabilities{Tier: "pro", ImageVideo: true, IVC: ptr(true), CreditsUsed: 12000, CreditsLimit: 500000},
		},
		agentapi.Connection{
			Provider: agentapi.PayElevenLabs, Last4: "fr11", Status: "valid",
			Capabilities: &agentapi.Capabilities{Tier: "free", ImageVideo: false, IVC: ptr(false), CreditsUsed: 500, CreditsLimit: 10000},
		},
		// A scoped key reads no subscription: no tier, no IVC, and no claim
		// that it opens speech only.
		agentapi.Connection{
			Provider: agentapi.PayElevenLabs, Last4: "sc77", Status: "valid",
			Capabilities: &agentapi.Capabilities{},
		},
	)
	r = h.run("status")
	for _, want := range []string{
		"elevenlabs ...el99  valid  spent $0.00, $0.00 in 30 days, 488000 of 500000 credits left (tier pro, image & video, IVC)",
		"elevenlabs ...fr11  valid  spent $0.00, $0.00 in 30 days, 9500 of 10000 credits left (tier free, speech only)",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("elevenlabs status lacks %q:\n%s", want, r.stdout)
		}
	}
	if line, _, _ := strings.Cut(r.stdout[strings.Index(r.stdout, "...sc77"):], "\n"); strings.Contains(line, "speech only") || strings.Contains(line, "tier") {
		t.Errorf("a scoped key's line claims a plan: %q", line)
	}

	// A server that counts no files says nothing of them, and nothing of
	// free runs, which framy has none of.
	h.f.status.Files, h.f.status.Bytes = nil, nil
	r = h.run("status")
	if strings.Contains(r.stdout, "free images") || strings.Contains(r.stdout, "free videos") {
		t.Errorf("status speaks of free runs:\n%s", r.stdout)
	}
	for _, want := range []string{"files not counted on this server"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
}

func TestStatusNeedsAToken(t *testing.T) {
	h := newHarness(t)
	r := h.run("status")
	e := r.failed(t, agentapi.ExitPerson, "sign_in")
	if e["hint"] != "framy login" {
		t.Errorf("hint %v", e["hint"])
	}
	if h.f.metaCount != 0 || len(h.f.agents) != 0 {
		t.Error("asked the server without a token")
	}

	// A token of another server is not sent here.
	h.saveToken("https://framy.asterfield.dev", tok("p"), 0o600)
	h.run("status").failed(t, agentapi.ExitPerson, "sign_in")

	// FRAMY_TOKEN stands for the file; the server refuses this one.
	h.env["FRAMY_TOKEN"] = tok("r")
	r = h.run("status")
	r.failed(t, agentapi.ExitPerson, "sign_in")
	h.env["FRAMY_TOKEN"] = h.f.token
	if r := h.run("status"); r.code != 0 {
		t.Errorf("FRAMY_TOKEN: exit %d %s", r.code, r.stdout)
	}
}

func TestALooseTokenFileIsRefused(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o644)
	r := h.run("status")
	e := r.failed(t, agentapi.ExitPerson, agentapi.ErrCredentialsUnsafe)
	if e["hint"] != "chmod 600 "+h.paths.Credentials() && e["hint"] != "chmod 600 '"+h.paths.Credentials()+"'" {
		t.Errorf("hint %v", e["hint"])
	}
	if !strings.Contains(e["message"].(string), "0644") {
		t.Errorf("message %v", e["message"])
	}
	if len(h.f.agents) != 0 {
		t.Error("the loose token was sent")
	}
}

func TestTheServerNoLongerServesThisCLI(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	h.f.meta.MinCLI = "0.2.0"
	e := h.run("status").failed(t, agentapi.ExitPerson, agentapi.ErrCLITooOld)
	if e["hint"] != "framy update" || extra(e)["min_cli"] != "0.2.0" {
		t.Errorf("error %v", e)
	}
}

func TestAServerWithoutTheAgentAPI(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	h.f.meta = nil
	h.f.noStatus = true
	e := h.run("status").failed(t, agentapi.ExitFailed, agentapi.ErrServerTooOld)
	if e["hint"] != "framy doctor" || !strings.Contains(e["message"].(string), "GET /api/agent/v1/status") {
		t.Errorf("error %v", e)
	}
}

func TestLogout(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	r := h.run("logout")
	var out logoutOut
	r.data(t, &out)
	if !out.WasSignedIn || !out.Ended || out.Removed != h.paths.Credentials() {
		t.Errorf("logout %+v", out)
	}
	if len(h.f.loggedOut) != 1 || h.f.loggedOut[0] != h.f.token {
		t.Errorf("server ended %v", h.f.loggedOut)
	}
	if _, err := os.Stat(h.paths.Credentials()); !os.IsNotExist(err) {
		t.Errorf("the token file is left: %v", err)
	}

	r = h.run("logout")
	r.data(t, &out)
	if out.WasSignedIn || out.Ended {
		t.Errorf("logout twice: %+v", out)
	}
}

func TestLogoutDeletesTheTokenWhenTheServerFails(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o644) // loose, and logout still works
	h.f.logoutStatus = 500
	r := h.run("logout")
	e := r.failed(t, agentapi.ExitFailed, "internal")
	if _, ok := e["hint"]; ok {
		t.Errorf("a hint after the token is gone: %v", e["hint"])
	}
	if extra(e)["removed"] != h.paths.Credentials() || !strings.Contains(e["message"].(string), "Devices and agents") {
		t.Errorf("error %v", e)
	}
	if _, err := os.Stat(h.paths.Credentials()); !os.IsNotExist(err) {
		t.Errorf("the token file is left: %v", err)
	}
}

func TestLogoutKeepsOtherServersTokens(t *testing.T) {
	h := newHarness(t)
	h.saveToken("https://framy.asterfield.dev", tok("p"), 0o600)
	r := h.run("logout")
	var out logoutOut
	r.data(t, &out)
	if out.WasSignedIn {
		t.Errorf("signed out of a server it was not signed in to: %+v", out)
	}
	b, _ := os.ReadFile(h.paths.Credentials())
	if !strings.Contains(string(b), tok("p")) {
		t.Error("another server's token was deleted")
	}
}

func TestDoctor(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	skill := filepath.Join(h.home, ".claude", "skills", "framy", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skill), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skill, []byte("---\nname: framy\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := h.run("doctor")
	var out doctorOut
	r.data(t, &out)
	got := map[string]string{}
	for _, c := range out.Checks {
		got[c.Name] = c.Result
	}
	for _, name := range []string{"binary", "path", "config", "token", "server", "version", "session", "skill"} {
		if got[name] != checkOK {
			t.Errorf("%s is %q: %+v", name, got[name], out.Checks)
		}
	}
	if h.f.metaCount != 1 {
		t.Errorf("meta asked %d times", h.f.metaCount)
	}
}

func TestDoctorFailsWithTheFirstProblemsCode(t *testing.T) {
	h := newHarness(t)
	r := h.run("doctor")
	e := r.failed(t, agentapi.ExitPerson, "sign_in")
	checks, _ := extra(e)["checks"].([]any)
	if len(checks) != 8 || e["hint"] != "framy login" {
		t.Errorf("error %v", e)
	}

	h.term = true
	r = h.run("doctor")
	for _, want := range []string{"fail  token", "skip  session", "warn  skill"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
	if !strings.Contains(r.stderr, "error: 2 of 8 checks failed") && !strings.Contains(r.stderr, "error: 1 of 8 checks failed") {
		t.Errorf("stderr %q", r.stderr)
	}

	h.term = false
	h.env["FRAMY_URL"] = "http://127.0.0.1:1"
	h.saveToken("http://127.0.0.1:1", tok("x"), 0o600)
	h.run("doctor").failed(t, agentapi.ExitUnavailable, agentapi.ErrNetwork)
}

func TestConfig(t *testing.T) {
	h := newHarness(t)
	var s setting
	h.run("config", "get", "pay").data(t, &s)
	if s.Value != "auto" || s.Set {
		t.Errorf("default pay: %+v", s)
	}
	h.run("config", "set", "pay", "OpenRouter").data(t, &s)
	if s.Value != "openrouter" || !s.Set {
		t.Errorf("set pay: %+v", s)
	}
	h.run("config", "set", "sheet_frames", "16", "--json").data(t, &s)
	if s.Value != "16" {
		t.Errorf("set sheet_frames: %+v", s)
	}
	b, err := os.ReadFile(h.paths.Settings())
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]any
	if err := json.Unmarshal(b, &file); err != nil || file["pay"] != "openrouter" || file["sheet_frames"] != float64(16) {
		t.Errorf("config.json %s", b)
	}

	var l configList
	h.run("config", "list").data(t, &l)
	if len(l.Settings) != 4 || l.Path != h.paths.Settings() {
		t.Errorf("list %+v", l)
	}

	e := h.run("config", "set", "pay", "paypal").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if allowed, _ := e["allowed"].([]any); len(allowed) != 8 || e["field"] != "pay" {
		t.Errorf("error %v", e)
	}
	e = h.run("config", "set", "sheet_frames", "40").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if e["min"] != float64(4) || e["max"] != float64(36) {
		t.Errorf("error %v", e)
	}
	h.run("config", "set", "sheet_density", "huge").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	h.run("config", "get", "color").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	h.run("config", "frob").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	h.run("config").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)

	h.run("config", "unset", "pay").data(t, &s)
	if s.Value != "auto" || s.Set {
		t.Errorf("unset: %+v", s)
	}

	h.term = true
	r := h.run("config", "get", "sheet_frames")
	if r.stdout != "16\n" {
		t.Errorf("text %q", r.stdout)
	}

	if err := os.WriteFile(h.paths.Settings(), []byte(`{"pay":"bitcoin"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	h.term = false
	// A value this CLI does not take fails the commands that read it, with
	// the command that repairs it; framy config itself still works.
	e = h.run("doctor").failed(t, agentapi.ExitPerson, agentapi.ErrConfigUnreadable)
	if e["hint"] != "framy config unset pay" {
		t.Errorf("hint %v", e["hint"])
	}
	var list configList
	h.run("config", "list").data(t, &list)
	if list.Settings[0].Key != "pay" || list.Settings[0].Value != "auto" || !strings.Contains(list.Settings[0].Problem, "bitcoin") {
		t.Errorf("list %+v", list.Settings[0])
	}
	h.run("config", "set", "pay", "openai").data(t, &s)
	if b, _ := os.ReadFile(h.paths.Settings()); !strings.Contains(string(b), `"pay": "openai"`) || strings.Contains(string(b), "bitcoin") {
		t.Errorf("repaired %s", b)
	}
	if err := os.WriteFile(h.paths.Settings(), []byte(`not json`), 0o644); err != nil {
		t.Fatal(err)
	}
	if e := h.run("config", "list").failed(t, agentapi.ExitPerson, agentapi.ErrConfigUnreadable); e["hint"] != nil {
		t.Errorf("hint %v for a file only a person can fix", e["hint"])
	}
}

func TestHelp(t *testing.T) {
	h := newHarness(t)
	var out helpOut
	h.run("help").data(t, &out)
	if len(out.Commands) != len(registry) {
		t.Errorf("help lists %d commands of %d", len(out.Commands), len(registry))
	}
	for _, c := range registry {
		if c.Summary == "" || strings.Contains(c.Summary, "\n") || c.Usage == "" || !strings.HasPrefix(c.Example, "framy "+c.Name) {
			t.Errorf("%s: summary %q, usage %q, example %q", c.Name, c.Summary, c.Usage, c.Example)
		}
		var ch commandHelpOut
		h.run(c.Name, "--help").data(t, &ch)
		if ch.Name != c.Name || ch.Example != c.Example || len(ch.Flags) == 0 {
			t.Errorf("%s --help: %+v", c.Name, ch)
		}
	}
	var lh commandHelpOut
	h.run("help", "login").data(t, &lh)
	names := map[string]bool{}
	for _, f := range lh.Flags {
		names[f.Name] = true
	}
	for _, n := range []string{"--no-browser", "--no-wait", "--timeout", "--json"} {
		if !names[n] {
			t.Errorf("login's help lacks %s: %+v", n, lh.Flags)
		}
	}

	// The flags of fields are named in a line, not explained one by one.
	var ih commandHelpOut
	h.run("image", "--help").data(t, &ih)
	if !slices.Contains(ih.Fields, "--res") || ih.FieldsNote == "" || slices.ContainsFunc(ih.Flags, func(f flagHelp) bool { return f.Name == "--res" }) ||
		!slices.ContainsFunc(ih.Flags, func(f flagHelp) bool { return f.Name == "--max-usd" }) {
		t.Errorf("image --help: %+v", ih)
	}

	h.term = true
	r := h.run()
	if r.code != 0 || !strings.Contains(r.stdout, "login") || !strings.Contains(r.stdout, "framy <command> --help") {
		t.Errorf("framy alone: %d %s", r.code, r.stdout)
	}
	r = h.run("login", "-h")
	if !strings.Contains(r.stdout, "Example:\n  framy login\n") {
		t.Errorf("login -h:\n%s", r.stdout)
	}
}

func TestUsageErrors(t *testing.T) {
	h := newHarness(t)
	e := h.run("frobnicate").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if e["hint"] != "framy help" {
		t.Errorf("hint %v", e["hint"])
	}
	e = h.run("status", "--bogus").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if e["hint"] != "framy status --help" {
		t.Errorf("hint %v", e["hint"])
	}
	h.run("status", "extra").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	h.run("--bogus", "status").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	h.env["FRAMY_URL"] = "http://framy.example"
	h.run("status").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)

	h.term = true
	r := h.run("frobnicate")
	if r.stdout != "" || !strings.Contains(r.stderr, "error: framy has no command") || !strings.Contains(r.stderr, "next: framy help") {
		t.Errorf("text failure: stdout %q stderr %q", r.stdout, r.stderr)
	}
}

func TestVersion(t *testing.T) {
	h := newHarness(t)
	var v versionOut
	h.run("version").data(t, &v)
	if v.Version != "0.1.0-alpha.12" || v.Commit != "abc1234" || v.OS != "linux" || v.Arch != "arm64" {
		t.Errorf("version %+v", v)
	}
	h.term = true
	if r := h.run("--version"); r.stdout != "framy 0.1.0-alpha.12 (linux/arm64)\n" {
		t.Errorf("text %q", r.stdout)
	}
	if r := h.run("--json", "version"); !json.Valid([]byte(r.stdout)) {
		t.Errorf("--json on a terminal: %q", r.stdout)
	}
	if r := h.run("version", "--json"); !json.Valid([]byte(r.stdout)) {
		t.Errorf("--json after the command: %q", r.stdout)
	}
}

func TestParseArgs(t *testing.T) {
	for _, tc := range []struct {
		args []string
		pos  string
		json bool
	}{
		{[]string{"set", "pay", "openai"}, "set pay openai", false},
		{[]string{"set", "--json", "pay", "openai"}, "set pay openai", true},
		{[]string{"set", "pay", "openai", "--json"}, "set pay openai", true},
		{[]string{"--json", "--", "set", "--json"}, "set --json", true},
	} {
		fs := flag.NewFlagSet("config", flag.ContinueOnError)
		j := fs.Bool("json", false, "")
		pos, err := parseArgs(fs, tc.args)
		if err != nil || strings.Join(pos, " ") != tc.pos || *j != tc.json {
			t.Errorf("%q: %q %v %v", tc.args, pos, *j, err)
		}
	}
}

func TestLogoutText(t *testing.T) {
	h := newHarness(t)
	h.term = true
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	h.env["FRAMY_TOKEN"] = tok("e")
	h.f.tokens[tok("e")] = true
	r := h.run("logout")
	for _, want := range []string{"Signed out of " + h.f.srv.URL, "deleted from " + h.paths.Credentials(), "FRAMY_TOKEN is still set"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
	if len(h.f.loggedOut) != 2 {
		t.Errorf("ended %v, want the env's and the file's", h.f.loggedOut)
	}
	delete(h.env, "FRAMY_TOKEN")
	if r := h.run("logout"); !strings.Contains(r.stdout, "Not signed in to") {
		t.Errorf("second logout: %q", r.stdout)
	}
}
