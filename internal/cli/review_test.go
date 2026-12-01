// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/config"
)

func TestOutputMode(t *testing.T) {
	for _, tc := range []struct {
		name string
		term bool
		env  map[string]string
		args []string
		json bool
	}{
		{"a pipe", false, nil, nil, true},
		{"a person's terminal", true, nil, nil, false},
		{"Cursor's agent in a terminal", true, map[string]string{"CURSOR_AGENT": "1"}, nil, true},
		{"Gemini CLI's shell in a terminal", true, map[string]string{"GEMINI_CLI": "1"}, nil, true},
		{"a person in Cursor's terminal", true, map[string]string{"CURSOR_TRACE_ID": "x"}, nil, false},
		{"AI_AGENT=Cursor in Cursor's terminal", true, map[string]string{"CURSOR_TRACE_ID": "x", "AI_AGENT": "Cursor"}, nil, true},
		{"AI_AGENT=cursor", true, map[string]string{"AI_AGENT": "cursor"}, nil, true},
		{"FRAMY_OUTPUT=text in a pipe", false, map[string]string{"FRAMY_OUTPUT": "text"}, nil, false},
		{"FRAMY_OUTPUT=json on a terminal", true, map[string]string{"FRAMY_OUTPUT": "JSON"}, nil, true},
		{"--text over an agent", true, map[string]string{"CLAUDECODE": "1"}, []string{"--text"}, false},
		{"--json over FRAMY_OUTPUT", false, map[string]string{"FRAMY_OUTPUT": "text"}, []string{"--json"}, true},
		{"--text before the command", false, nil, []string{"--text", "version"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.term = tc.term
			for k, v := range tc.env {
				h.env[k] = v
			}
			args := tc.args
			if len(args) == 0 || args[len(args)-1] != "version" {
				args = append([]string{"version"}, args...)
			}
			r := h.run(args...)
			if r.code != 0 || json.Valid([]byte(r.stdout)) != tc.json {
				t.Errorf("exit %d, stdout %q; want JSON %v", r.code, r.stdout, tc.json)
			}
		})
	}
	h := newHarness(t)
	h.run("version", "--json", "--text").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	h.env["FRAMY_OUTPUT"] = "yaml"
	if e := h.run("version").failed(t, agentapi.ExitUsage, agentapi.ErrUsage); e["hint"] != "unset FRAMY_OUTPUT" {
		t.Errorf("hint %v", e["hint"])
	}
}

func TestAPanicIsFramysFailure(t *testing.T) {
	withCommand(t, &Command{Name: "boom", Summary: "s", Usage: "framy boom", Example: "framy boom", Setup: func(*flag.FlagSet) Runner {
		return func(context.Context, *Exec) (any, error) { panic("a nil map") }
	}})
	h := newHarness(t)
	e := h.run("boom").failed(t, agentapi.ExitFailed, agentapi.ErrLocal)
	if !strings.Contains(e["message"].(string), "a nil map") {
		t.Errorf("message %v", e["message"])
	}

	// Mid-stream, the last line is still the result.
	withCommand(t, &Command{Name: "boomwait", Summary: "s", Usage: "framy boomwait", Example: "framy boomwait", Setup: func(*flag.FlagSet) Runner {
		return func(_ context.Context, x *Exec) (any, error) {
			x.Out.Stream().Heartbeat([]int64{1})
			panic("late")
		}
	}})
	r := h.run("boomwait")
	lines := r.lines(t)
	if r.code != agentapi.ExitFailed || len(lines) != 2 || lines[1]["event"] != agentapi.LineResult || lines[1]["ok"] != false {
		t.Errorf("exit %d: %s", r.code, r.stdout)
	}
}

func TestTheHintAfterExit6RepeatsOnlyWhatIsSafe(t *testing.T) {
	for _, repeat := range []bool{true, false} {
		name := "unsafe"
		if repeat {
			name = "safe"
		}
		withCommand(t, &Command{Name: name, Summary: "s", Usage: "framy " + name, Example: "framy " + name, Repeat: repeat,
			Setup: func(*flag.FlagSet) Runner {
				return func(context.Context, *Exec) (any, error) {
					return nil, &client.Error{Code: agentapi.ErrNetwork, Message: "no answer"}
				}
			}})
		h := newHarness(t)
		e := h.run(name, "--json").failed(t, agentapi.ExitUnavailable, agentapi.ErrNetwork)
		want := "framy jobs --running"
		if repeat {
			want = "framy safe --json"
		}
		if e["hint"] != want {
			t.Errorf("%s: hint %v, want %s", name, e["hint"], want)
		}
	}
}

func TestACommandHasABudget(t *testing.T) {
	var got []time.Duration
	for i, b := range []time.Duration{0, Unbounded} {
		name := []string{"budget", "unbounded"}[i]
		withCommand(t, &Command{Name: name, Summary: "s", Usage: "framy " + name, Example: "framy " + name, Budget: b,
			Setup: func(*flag.FlagSet) Runner {
				return func(ctx context.Context, x *Exec) (any, error) {
					if dl, ok := ctx.Deadline(); ok {
						got = append(got, time.Until(dl))
					} else {
						got = append(got, -1)
					}
					return struct{}{}, nil
				}
			}})
		newHarness(t).run(name)
	}
	if len(got) != 2 || got[0] <= 80*time.Second || got[0] > commandBudget || got[1] != -1 {
		t.Errorf("deadlines %v; want about %v, then none", got, commandBudget)
	}
	if commandBudget >= 120*time.Second {
		t.Errorf("a command may outlast the 120 s an agent's shell gives it")
	}
}

func TestFRAMYTOKENIsCheckedBeforeItIsSent(t *testing.T) {
	h := newHarness(t)
	h.env["FRAMY_TOKEN"] = "  " + h.f.token + "\n"
	if r := h.run("status"); r.code != 0 {
		t.Errorf("a token with spaces around: exit %d %s", r.code, r.stdout)
	}
	for _, bad := range []string{"fy_abc\n ", "Bearer " + h.f.token, tok("a") + "x", "fy_" + strings.Repeat("!", 43)} {
		h := newHarness(t)
		h.env["FRAMY_TOKEN"] = bad
		e := h.run("status").failed(t, agentapi.ExitPerson, agentapi.ErrSignIn)
		if !strings.Contains(e["message"].(string), "FRAMY_TOKEN") || e["hint"] != "unset FRAMY_TOKEN" {
			t.Errorf("%q: %v", bad, e)
		}
		if len(h.f.agents) != 0 {
			t.Errorf("%q was sent", bad)
		}
	}
	h = newHarness(t)
	h.saveToken(h.f.srv.URL, "fy_short", 0o600)
	if e := h.run("status").failed(t, agentapi.ExitPerson, agentapi.ErrSignIn); e["hint"] != "framy login" {
		t.Errorf("a saved token of another form: %v", e)
	}
}

// startCmd starts something through Exec.Once, as framy image will, under
// name and with budget as its Command.Budget.
func startCmd(t *testing.T, name string, budget time.Duration) {
	withCommand(t, &Command{Name: name, Summary: "s", Usage: "framy " + name + " <prompt>", Example: "framy " + name + " x", MinArgs: 1, MaxArgs: 1,
		Repeat: true, Budget: budget,
		Setup: func(*flag.FlagSet) Runner {
			return func(ctx context.Context, x *Exec) (any, error) {
				c, err := x.Client()
				if err != nil {
					return nil, err
				}
				var out map[string]int
				err = x.Once(ctx, c, client.Request{Method: http.MethodPost, Path: startPath, Auth: client.Bearer, Body: map[string]string{"prompt": x.Args[0]}}, &out)
				return out, err
			}
		}})
}

// keptKeys fails t unless want keys are kept, each private.
func (h *harness) keptKeys(t *testing.T, want int) {
	t.Helper()
	entries, _ := os.ReadDir(h.paths.Keys())
	if len(entries) != want {
		t.Errorf("%d keys kept, want %d", len(entries), want)
	}
	for _, e := range entries {
		if info, _ := e.Info(); info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v", e.Name(), info.Mode())
		}
	}
}

func TestTheKeyIsKeptOnlyWhileTheOutcomeIsUnknown(t *testing.T) {
	startCmd(t, "start", 0)
	h := newHarness(t)
	kept := func(want int) { t.Helper(); h.keptKeys(t, want) }

	// A 5xx: the server may have started it, so the key is kept, and the
	// same command sends it again. Its answer forgets it: the same command
	// once more, on purpose, is a new run.
	h.f.answerStart(http.StatusServiceUnavailable)
	h.run("start", "a fox").failed(t, agentapi.ExitUnavailable, agentapi.ErrUnavailable)
	kept(1)
	h.f.answerStart(0)
	h.run("start", "a fox")
	kept(0)
	h.run("start", "a fox")
	h.run("start", "a hen")
	k := h.f.startKeys()
	// The first try was sent 4 times, by the client's retries.
	if len(k) != 7 || k[0] == "" || k[3] != k[0] || k[4] != k[0] || k[5] == k[0] || k[6] == k[5] {
		t.Fatalf("keys %v", k)
	}
	kept(0)

	// No answer, and a 2xx that could not be read, are unknown too.
	for _, c := range []struct {
		status int
		exit   int
		code   string
	}{{startDrop, agentapi.ExitUnavailable, agentapi.ErrNetwork}, {startGarbage, agentapi.ExitFailed, agentapi.ErrBadResponse}} {
		h.f.forgetStartKeys()
		h.f.answerStart(c.status)
		h.run("start", "a hen").failed(t, c.exit, c.code)
		kept(1)
		h.f.answerStart(0)
		h.run("start", "a hen")
		if k := h.f.startKeys(); k[0] != k[len(k)-1] {
			t.Errorf("%s: keys %v", c.code, k)
		}
		kept(0)
	}

	// A kept key lives agentapi.IdempotencyKeyLife.
	h.f.forgetStartKeys()
	h.f.answerStart(http.StatusServiceUnavailable)
	h.run("start", "a cow")
	h.clock.now = h.clock.now.Add(agentapi.IdempotencyKeyLife)
	h.f.answerStart(0)
	h.run("start", "a cow")
	if k := h.f.startKeys(); k[0] == k[len(k)-1] {
		t.Errorf("a key older than its life was sent: %v", k)
	}
	kept(0)

	// A refusal is an answer: nothing started, the key is forgotten.
	h.f.forgetStartKeys()
	h.f.answerStart(http.StatusServiceUnavailable)
	h.run("start", "a dog")
	h.f.answerStart(http.StatusPaymentRequired)
	h.run("start", "a dog").failed(t, agentapi.ExitMoney, agentapi.ErrFreeLimit)
	kept(0)
	h.f.answerStart(0)
	h.run("start", "a dog")
	if k := h.f.startKeys(); len(k) != 6 || k[4] != k[0] || k[5] == k[0] {
		t.Errorf("keys after a refusal %v", k)
	}
}

// TestTheKeyOfAStopIsKept: the command stopped while its request was out,
// or ran out of its own time; either way no answer was read.
func TestTheKeyOfAStopIsKept(t *testing.T) {
	startCmd(t, "start", 0)
	startCmd(t, "soon", 300*time.Millisecond)
	h := newHarness(t)

	h.f.answerStart(startHang)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-h.f.arrived
		cancel()
	}()
	h.ctx = ctx
	h.run("start", "a fox").failed(t, agentapi.ExitFailed, agentapi.ErrInterrupted)
	h.ctx = nil
	h.keptKeys(t, 1)

	h.run("soon", "a hen").failed(t, agentapi.ExitUnavailable, agentapi.ErrNetwork)
	h.keptKeys(t, 2)

	h.f.answerStart(0)
	h.run("start", "a fox")
	h.run("soon", "a hen")
	k := h.f.startKeys()
	if len(k) != 4 || k[2] != k[0] || k[3] != k[1] || k[0] == k[1] {
		t.Errorf("keys %v", k)
	}
	h.keptKeys(t, 0)
}

// TestAKeptKeyOutlivesAnErrorBeforeSending: cli_too_old comes before the
// request is sent, so the run a 5xx may have started stays reachable.
func TestAKeptKeyOutlivesAnErrorBeforeSending(t *testing.T) {
	startCmd(t, "start", 0)
	h := newHarness(t)
	h.f.answerStart(http.StatusServiceUnavailable)
	h.run("start", "a fox").failed(t, agentapi.ExitUnavailable, agentapi.ErrUnavailable)
	h.f.set(func() { h.f.meta.MinCLI = "0.2.0" })
	h.run("start", "a fox").failed(t, agentapi.ExitPerson, agentapi.ErrCLITooOld)
	h.keptKeys(t, 1)
	h.f.set(func() { h.f.meta.MinCLI = "0.1.0-alpha.12" })
	h.f.answerStart(0)
	h.run("start", "a fox")
	if k := h.f.startKeys(); k[0] != k[len(k)-1] {
		t.Errorf("keys %v", k)
	}
	h.keptKeys(t, 0)
}

// TestALostKeyIsNotRepeated: when the key of an unknown outcome cannot be
// kept, running the command again would start a second run, so the hint
// is framy jobs --running and the message names the folder.
func TestALostKeyIsNotRepeated(t *testing.T) {
	startCmd(t, "start", 0)
	h := newHarness(t)
	if err := os.MkdirAll(h.paths.Cache, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(h.paths.Cache, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(h.paths.Cache, 0o700) })
	if f, err := os.Create(filepath.Join(h.paths.Cache, "probe")); err == nil {
		f.Close()
		t.Skip("the cache folder stays writable here (root, or no POSIX modes)")
	}
	h.f.answerStart(startDrop)
	e := h.run("start", "a fox").failed(t, agentapi.ExitUnavailable, agentapi.ErrNetwork)
	if msg, _ := e["message"].(string); e["hint"] != "framy jobs --running" || !strings.Contains(msg, h.paths.Keys()) {
		t.Errorf("hint %v, message %v", e["hint"], e["message"])
	}
	// A start that was answered says nothing of keys.
	h.f.answerStart(0)
	if r := h.run("start", "a hen"); r.code != 0 {
		t.Errorf("exit %d: %s", r.code, r.stdout)
	}
}

func TestDurationFlag(t *testing.T) {
	for in, want := range map[string]time.Duration{"100": 100 * time.Second, "2.5": 2500 * time.Millisecond, "90s": 90 * time.Second, "2m": 2 * time.Minute, "86400": 24 * time.Hour} {
		if d, err := parseDuration(in); err != nil || d != want {
			t.Errorf("%s: %v, %v", in, d, err)
		}
	}
	for _, bad := range []string{"-1", "-5s", "soon", "1e9", "0", "0s", "-0", "nan", "NaN", "inf", "+Inf", "-inf", "1e-10", "86401", "25h"} {
		if _, err := parseDuration(bad); err == nil {
			t.Errorf("%s was taken", bad)
		}
	}
	h := newHarness(t)
	for _, bad := range []string{"-3", "nan", "0"} {
		h.run("login", "--timeout", bad).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	}
	var lh commandHelpOut
	h.run("login", "--help").data(t, &lh)
	for _, f := range lh.Flags {
		if f.Name == "--timeout" && f.Type != "seconds" {
			t.Errorf("--timeout is shown as %q", f.Type)
		}
	}
}

func TestIsSet(t *testing.T) {
	var seen map[string]bool
	withCommand(t, &Command{Name: "flags", Summary: "s", Usage: "framy flags", Example: "framy flags", Setup: func(fs *flag.FlagSet) Runner {
		fs.Bool("sound", true, "")
		fs.String("aspect", "", "")
		return func(_ context.Context, x *Exec) (any, error) {
			seen = map[string]bool{"sound": x.IsSet("sound"), "aspect": x.IsSet("aspect")}
			return struct{}{}, nil
		}
	}})
	newHarness(t).run("flags", "--sound=true")
	if !seen["sound"] || seen["aspect"] {
		t.Errorf("set %v", seen)
	}
}

func TestLoginNoWaitOnAGivenCodeAsksOnce(t *testing.T) {
	h := newHarness(t)
	h.f.polls = []string{""}
	h.started()
	h.clock.now = h.clock.now.Add(30 * time.Second)
	r := h.run("login", "--no-wait")
	if r.code != 0 || h.f.pollCount != 1 {
		t.Fatalf("exit %d after %d polls: %s", r.code, h.f.pollCount, r.stdout)
	}

	// Not confirmed yet: one poll, exit 3, resumed.
	h = newHarness(t)
	h.f.polls = []string{"authorization_pending"}
	h.started()
	e := h.run("login", "--no-wait").failed(t, agentapi.ExitPerson, agentapi.ErrAuthorizationPending)
	if h.f.pollCount != 1 || extra(e)[agentapi.ExtraResumed] != true {
		t.Errorf("%d polls, %v", h.f.pollCount, e)
	}
}

func TestLoginKeepsTheSlowerInterval(t *testing.T) {
	h := newHarness(t)
	h.f.polls = []string{"slow_down", "authorization_pending"}
	h.started()
	h.run("login", "--timeout", "12")
	p, err := config.LoadPending(h.paths.PendingLogin())
	if err != nil || p == nil || p.Interval != 10 || p.PolledAt.IsZero() {
		t.Fatalf("pending %+v, %v", p, err)
	}
	// The last poll was at 5 s and the wait ended at 12 s, so the next
	// login waits the 3 s left of the kept 10 s.
	h.clock.sleeps = nil
	h.run("login", "--no-wait")
	if len(h.clock.sleeps) != 1 || h.clock.sleeps[0] != 3*time.Second {
		t.Errorf("slept %v; want 3s", h.clock.sleeps)
	}
}

func TestDoctorPathHintAndSameFile(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "framy")
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "framy")
	if err := os.Symlink(bin, link); err != nil {
		t.Skip(err)
	}
	if !sameFile(link, bin) || sameFile(bin, filepath.Join(dir, "other")) {
		t.Error("sameFile")
	}
	x := &Exec{Env: &Env{GOOS: "windows", Home: `C:\Users\ada`, Getenv: func(string) string { return "" },
		Executable: func() (string, error) { return bin, nil },
		LookPath:   func(string) (string, error) { return "", os.ErrNotExist }}}
	c := doctorPath(x)
	if c.Result != checkWarn || !strings.HasSuffix(c.Hint, "irm "+DefaultURL+"/install.ps1 | iex") || strings.Contains(c.Hint, "Environment]::") {
		t.Errorf("windows: %+v", c)
	}
	x.Env.GOOS, x.Env.Getenv = "darwin", func(k string) string {
		if k == "SHELL" {
			return "/bin/zsh"
		}
		return ""
	}
	if c := doctorPath(x); !strings.HasSuffix(c.Hint, ">> ~/.zshrc") {
		t.Errorf("zsh: %+v", c)
	}
}

func TestDoctorDoesNotSendYouToDoctor(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	h.f.meta = nil
	h.f.noStatus = true
	r := h.run("doctor")
	if strings.Contains(r.stdout, `"hint":"framy doctor"`) {
		t.Errorf("doctor names itself: %s", r.stdout)
	}
}
