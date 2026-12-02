// SPDX-License-Identifier: Apache-2.0

//go:build windows

package web

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// TestInstallPS1OnWindows runs the Windows line, agentapi.InstallPS1Command,
// under Windows PowerShell 5.1 and PowerShell 7 against a server on a port,
// with a real build of the CLI: what TestInstallPS1 cannot do off Windows.
// It covers the run of the new build before it replaces anything, the
// user's Path in the registry (a %VAR% entry stays as it is, the value
// stays REG_EXPAND_SZ, a second run adds nothing), framy.exe set aside and
// removed by the next start, a refusal read from WebException in 5.1, and
// a redirect to no answer and a cut answer, which are GitHub not answering.
// Windows PowerShell 5.1 starts with its own default PSModulePath, as it
// does from cmd or Explorer: the one a pwsh 7 parent passes on loads 7's
// modules into it.
//
// It changes the user's Path, so it runs only where FRAMY_TEST_USER_PATH=1
// allows it, the windows-installer workflow, and puts the Path back after.
func TestInstallPS1OnWindows(t *testing.T) {
	if os.Getenv("FRAMY_TEST_USER_PATH") != "1" {
		t.Skip("it changes the user's Path; FRAMY_TEST_USER_PATH=1 allows it")
	}
	const version = "v0.0.0-ci.1"
	shells := []string{"powershell.exe", "pwsh.exe"}
	for _, sh := range shells {
		if _, err := exec.LookPath(sh); err != nil {
			t.Fatalf("no %s here: %v", sh, err)
		}
	}

	// The real CLI for windows/amd64 at that version; the other targets
	// only need to be there.
	cli := filepath.Join(t.TempDir(), "framy.exe")
	build := exec.Command("go", "build", "-trimpath", "-ldflags", "-X main.version="+version, "-o", cli, "../../cmd/framy-cli")
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=windows", "GOARCH=amd64")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	exeBytes, err := os.ReadFile(cli)
	if err != nil {
		t.Fatal(err)
	}
	is := newInstallSiteOf(t, version, func(name string) []byte {
		if name == agentapi.CLIFileName("windows", "amd64") {
			return exeBytes
		}
		return fakeBuild(name)
	})

	// The user's Path as the registry keeps it, put back after the test,
	// with an entry of a variable nobody defines and one of USERPROFILE.
	kind, before := userPath(t)
	t.Cleanup(func() { setUserPath(t, kind, before) })
	start := `%FRAMY_TEST_UNDEFINED%\bin;%USERPROFILE%\framy-test`
	if before != "" {
		start = strings.TrimRight(before, ";") + ";" + start
	}
	setUserPath(t, "ExpandString", start)

	local := t.TempDir()
	dir := filepath.Join(local, "Programs", "framy")
	run := func(sh string) (int, string) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, sh, "-NoProfile", "-NonInteractive", "-Command", agentapi.InstallPS1Command(is.url))
		cmd.Env = shellEnv(sh, "LOCALAPPDATA="+local, "FRAMY_RELEASES_URL="+is.gh.URL+"/releases")
		out, err := cmd.CombinedOutput()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return code, string(out)
	}
	files := func() string {
		entries, _ := os.ReadDir(dir)
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return strings.Join(names, " ")
	}
	installed := func() bool {
		b, err := os.ReadFile(filepath.Join(dir, "framy.exe"))
		return err == nil && string(b) == string(exeBytes)
	}
	want := start + ";" + dir

	for i, sh := range shells {
		code, out := run(sh)
		if code != 0 || !installed() || files() != "framy.exe" ||
			!strings.Contains(out, "Checked against the GitHub Release v0.0.0-ci.1.") || !strings.Contains(out, "Next: framy login") {
			t.Fatalf("%s: exit %d, files %q\n%s", sh, code, files(), out)
		}
		// The first run adds the folder; the second finds it there. The
		// second run set the first framy.exe aside, and the new one's
		// first start, its skill install, removed it.
		if added := strings.Contains(out, "Added "+dir+" to your Path"); added != (i == 0) {
			t.Errorf("%s: added %v\n%s", sh, added, out)
		}
		if k, got := userPath(t); k != "ExpandString" || got != want {
			t.Errorf("%s: the user's Path is %s %q, want ExpandString %q", sh, k, got, want)
		}
	}

	// A refusal of GitHub, read from WebException.Response in 5.1 and
	// from HttpResponseMessage in 7, keeps the framy that is there.
	is.github(404, nil)
	for _, sh := range shells {
		if code, out := run(sh); code == 0 || !installed() || files() != "framy.exe" || !strings.Contains(out, "has no SHA256SUMS") {
			t.Errorf("%s, no Release: exit %d, files %q\n%s", sh, code, files(), out)
		}
	}

	// GitHub's 302 to an address that refuses, and a 200 cut short: a
	// status came, a whole answer did not, so the install goes on and
	// says GitHub could not be reached.
	for _, broken := range []string{ghToNowhere, ghCut} {
		is.githubBroken(200, is.builds[agentapi.CLISums], broken)
		for _, sh := range shells {
			if code, out := run(sh); code != 0 || !installed() || files() != "framy.exe" || !strings.Contains(out, "GitHub could not be reached (status 0)") {
				t.Errorf("%s, an answer %s: exit %d, files %q\n%s", sh, broken, code, files(), out)
			}
		}
	}
}

// shellEnv is the test's environment for sh with env added. For Windows
// PowerShell 5.1 it leaves out PSModulePath, so 5.1 builds its own default
// as it does when a person starts it.
func shellEnv(sh string, env ...string) []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.EqualFold(sh, "powershell.exe") && strings.EqualFold(k, "PSModulePath") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, env...)
}

// userPath is the kind and the raw value of HKCU\Environment's Path, its
// %VAR% entries unexpanded; "" and "" when there is none.
func userPath(t *testing.T) (kind, value string) {
	t.Helper()
	out := powershell(t, `$k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment')
if ($null -eq $k.GetValue('Path')) { return }
[Console]::Out.Write($k.GetValueKind('Path').ToString() + "|" + $k.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames))`)
	kind, value, _ = strings.Cut(out, "|")
	return kind, value
}

// setUserPath writes HKCU\Environment's Path as kind, or removes it when
// kind is "".
func setUserPath(t *testing.T, kind, value string) {
	t.Helper()
	if kind == "" {
		powershell(t, `[Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment').DeleteValue('Path', $false)`)
		return
	}
	powershell(t, `[Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment').SetValue('Path', $env:FRAMY_TEST_VALUE, [Microsoft.Win32.RegistryValueKind]::`+kind+`)`,
		"FRAMY_TEST_VALUE="+value)
}

func powershell(t *testing.T, script string, env ...string) string {
	t.Helper()
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = shellEnv("powershell.exe", env...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("powershell: %v\n%s", err, out)
	}
	return string(out)
}
