// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// resolved is path with its links followed, as framy open opens it.
func resolved(t *testing.T, path string) string {
	t.Helper()
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestOpenShowsTheRunsPage(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.goos = "darwin"
	run := h.doneRun(agentapi.KindImage, 2)
	// A page the answer names is never the one opened.
	h.f.set(func() { h.f.runs.runs[run].run.URL = "https://evil.example/r/1" })
	want := h.f.srv.URL + "/r/" + ids(run)[0]

	var out agentapi.OpenResult
	h.run("open", ids(run)[0]).data(t, &out)
	if out.URL != want || out.Run != run || !out.Opened || len(h.opened) != 1 || h.opened[0] != want {
		t.Errorf("open %+v, opened %v, want %s", out, h.opened, want)
	}
	// One of its jobs finds the run.
	h.run("open", ids(run + 1)[0]).data(t, &out)
	if out.URL != want || len(h.opened) != 2 {
		t.Errorf("open %+v, opened %v", out, h.opened)
	}

	// For a person: the link, and what was done.
	h.term = true
	r := h.run("open", ids(run)[0])
	if !strings.Contains(r.stdout, want) || !strings.Contains(r.stdout, "launched on this machine") {
		t.Errorf("text:\n%s", r.stdout)
	}
}

// Nothing opens where no person sits in front of the screen, and the link is
// printed all the same.
func TestOpenOpensNothingOverSSHOrWithoutADisplay(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	run := h.doneRun(agentapi.KindImage, 1)
	want := h.f.srv.URL + "/r/" + ids(run)[0]
	cases := map[string]struct {
		goos string
		env  map[string]string
		args []string
		why  string
	}{
		"ssh":          {"darwin", map[string]string{"SSH_CONNECTION": "1.2.3.4 22 5.6.7.8 22"}, nil, "no display"},
		"ssh tty":      {"linux", map[string]string{"SSH_TTY": "/dev/pts/1", "DISPLAY": ":0"}, nil, "no display"},
		"no display":   {"linux", nil, nil, "no display"},
		"no browser":   {"darwin", nil, []string{"--no-browser"}, "--no-browser"},
		"no wayland":   {"linux", map[string]string{"XDG_SESSION_TYPE": "x11"}, nil, "no display"},
		"windows ssh":  {"windows", map[string]string{"SSH_CONNECTION": "x"}, nil, "no display"},
		"only display": {"linux", map[string]string{"DISPLAY": ":0"}, []string{"--no-browser"}, "--no-browser"},
	}
	for name, c := range cases {
		h.goos = c.goos
		for k, v := range c.env {
			h.env[k] = v
		}
		var out agentapi.OpenResult
		h.run(append([]string{"open", ids(run)[0]}, c.args...)...).data(t, &out)
		if out.Opened || out.URL != want || !strings.Contains(out.Why, c.why) {
			t.Errorf("%s: %+v", name, out)
		}
		for k := range c.env {
			delete(h.env, k)
		}
	}
	if len(h.opened) != 0 {
		t.Errorf("opened %v", h.opened)
	}
	// With a display on Linux it opens.
	h.goos = "linux"
	h.env["WAYLAND_DISPLAY"] = "wayland-0"
	var out agentapi.OpenResult
	h.run("open", ids(run)[0]).data(t, &out)
	if !out.Opened || len(h.opened) != 1 {
		t.Errorf("%+v %v", out, h.opened)
	}
}

func TestOpenARunThatIsNotYours(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.goos = "darwin"
	e := h.run("open", "999").failed(t, agentapi.ExitUsage, agentapi.ErrNotFound)
	if e["hint"] != "framy jobs" || len(h.opened) != 0 {
		t.Errorf("%v %v", e, h.opened)
	}
	// Signed out, a run is sign_in; the server is never guessed at.
	h2 := newHarness(t)
	h2.goos = "darwin"
	h2.run("open", "812").failed(t, agentapi.ExitPerson, agentapi.ErrSignIn)
	if len(h2.opened) != 0 {
		t.Errorf("opened %v", h2.opened)
	}
}

func TestOpenOpensFilesFramyMakes(t *testing.T) {
	h := newHarness(t)
	h.goos = "darwin"
	dir := t.TempDir()
	png := resolved(t, picture(t, dir, "812-1.png", 4, 4))
	var out agentapi.OpenResult
	h.run("open", png).data(t, &out)
	if out.File != png || !out.Opened || len(h.opened) != 1 || h.opened[0] != png {
		t.Errorf("%+v %v", out, h.opened)
	}
	// A path that is relative or starts with a dash is opened by its
	// absolute path, never read as an option of the program that opens it.
	t.Chdir(dir)
	if err := os.WriteFile("-a.png", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.run("open", "--", "-a.png").data(t, &out)
	abs, _ := filepath.Abs("-a.png")
	abs = resolved(t, abs)
	if out.File != abs || h.opened[len(h.opened)-1] != abs || !filepath.IsAbs(abs) {
		t.Errorf("%+v %v", out, h.opened)
	}
	// Over SSH the path is printed and nothing is opened.
	h.env["SSH_CONNECTION"] = "x"
	n := len(h.opened)
	h.run("open", png).data(t, &out)
	if out.Opened || len(h.opened) != n || !strings.Contains(out.Why, "no display") {
		t.Errorf("%+v", out)
	}
}

func TestOpenRefusesWhatIsNotAFramyFile(t *testing.T) {
	h := newHarness(t)
	h.goos = "darwin"
	dir := t.TempDir()
	write := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	png := write("fine.png")
	if err := os.Symlink(write("script.sh"), filepath.Join(dir, "link.png")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	for name, arg := range map[string]string{
		"a script":           write("run.sh"),
		"a program":          write("a.exe"),
		"an app":             write("Calculator.app"),
		"no ending":          write("812"),
		"a sidecar":          write("812-1.framy.json"),
		"a link to a script": filepath.Join(dir, "link.png"),
		"a folder":           dir,
		"a link":             "https://example.com/a.png",
		"a file link":        "file://" + png,
		"a missing file":     filepath.Join(dir, "nothing.png"),
		"an option":          "--app",
	} {
		args := []string{"open", arg}
		if strings.HasPrefix(arg, "-") {
			args = []string{"open", "--", arg}
		}
		e := h.run(args...).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
		if e["field"] != "file" {
			t.Errorf("%s: %v", name, e)
		}
	}
	if len(h.opened) != 0 {
		t.Errorf("opened %v", h.opened)
	}
}

// What was checked is what is opened: a link is opened as the file it points
// to, never as the name, which could be pointed elsewhere after the check.
func TestOpenOpensTheResolvedPath(t *testing.T) {
	h := newHarness(t)
	h.goos = "darwin"
	dir := t.TempDir()
	target := resolved(t, picture(t, dir, "812-1.png", 4, 4))
	link := filepath.Join(dir, "latest.png")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	var out agentapi.OpenResult
	h.run("open", link).data(t, &out)
	if out.File != target || len(h.opened) != 1 || h.opened[0] != target {
		t.Errorf("out %+v, the opener got %v, want %s", out, h.opened, target)
	}
}

// On Windows a network path is refused without being looked at: looking
// connects to its host.
func TestOpenRefusesNetworkPathsOnWindows(t *testing.T) {
	h := newHarness(t)
	h.goos = "windows"
	for _, arg := range []string{`\\host\share\x.png`, `//host/share/x.png`, `\\?\UNC\host\share\x.png`, `\\localhost\c$\x.png`} {
		e := h.run("open", "--", arg).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
		if msg, _ := e["message"].(string); e["field"] != "file" || !strings.Contains(msg, "network path") {
			t.Errorf("%s: %v", arg, e)
		}
	}
	if len(h.opened) != 0 {
		t.Errorf("opened %v", h.opened)
	}
}
