// SPDX-License-Identifier: Apache-2.0

package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/pathenv"
)

func TestInstallersCarryTheSite(t *testing.T) {
	dir := t.TempDir()
	writeCLI(t, dir, fakeBuild)
	site := "https://framy.example"
	s, _ := cliSite(t, CLIConfig{Dir: dir, Version: "v0.1.0-alpha.12", SiteURL: site}, nil)
	for p, lines := range map[string][]string{
		// The Windows line is agentapi.InstallPS1Command everywhere,
		// install.sh's word for a Windows shell included.
		"/install.sh":  {"#   " + agentapi.InstallShCommand(site) + "\n", "install framy from PowerShell: " + agentapi.InstallPS1Command("$site") + `" ;;`},
		"/install.ps1": {"#   " + agentapi.InstallPS1Command(site) + "\n"},
	} {
		w := get(t, s, "GET", p)
		body := w.Body.String()
		if w.Code != 200 || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" || w.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: %d %v", p, w.Code, w.Header())
		}
		for _, want := range append(lines, "'https://framy.example'", "'0.1.0-alpha.12'", "'true'", "'yes'") {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not carry %s", p, want)
			}
		}
		if strings.Contains(body, "@FRAMY_") {
			t.Errorf("%s keeps a placeholder", p)
		}
	}

	// Whether the version is a release's is the server's one definition,
	// agentapi.IsReleaseVersion, written into both scripts.
	for version, release := range map[string]string{"dev": "false", "v1.2.3+build.5": "false", "v1.2.3.4": "false", "v1.2.3-rc.1": "true"} {
		s, _ = cliSite(t, CLIConfig{Dir: dir, Version: version, SiteURL: site}, nil)
		for _, p := range []string{"/install.sh", "/install.ps1"} {
			if w := get(t, s, "GET", p); w.Code != 200 || !strings.Contains(w.Body.String(), "release = '"+release+"'") && !strings.Contains(w.Body.String(), "release='"+release+"'") {
				t.Errorf("%s, %s: %d, not release %s", version, p, w.Code, release)
			}
		}
	}

	// Without builds the scripts still serve, and say so when run.
	s, _ = cliSite(t, CLIConfig{Dir: filepath.Join(dir, "none"), Version: "v0.1.0-alpha.12", SiteURL: "https://framy.example"}, nil)
	if w := get(t, s, "GET", "/install.sh"); w.Code != 200 || !strings.Contains(w.Body.String(), "builds='no'") {
		t.Errorf("without builds: %d", w.Code)
	}

	// Without SITE_URL, or with one off the list of what may stand in
	// the quotes, there is no installer: it would download from a guessed
	// address, or run what the address says. One line in the log says so.
	for _, site := range []string{
		"",
		"https://framy.example/'; rm -rf ~; '",
		"https://framy.example$(id)",
		// PowerShell ends a quote at U+2019 too; url.Parse lets it into a
		// host.
		"https://framy.example\u2019;calc;\u2019",
		"https://framy.example/path",
		"https://Framy.example",
		"http://framy.example",
		"ftp://framy.example",
	} {
		var logs bytes.Buffer
		s, _ = cliSite(t, CLIConfig{Dir: dir, Version: "v0.1.0", SiteURL: site, Log: slog.New(slog.NewTextHandler(&logs, nil))}, nil)
		for _, p := range []string{"/install.sh", "/install.ps1"} {
			if w := get(t, s, "GET", p); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "SITE_URL") {
				t.Errorf("site %q, %s: %d %q", site, p, w.Code, w.Body.String())
			}
		}
		if n := strings.Count(logs.String(), "the installers are not served"); n != 1 {
			t.Errorf("site %q: %d log lines\n%s", site, n, logs.String())
		}
	}
	for _, site := range []string{"https://framy.example:8443", "https://xn--frmy-5qa.example", "http://localhost:8080", "http://127.0.0.1:18080"} {
		s, _ = cliSite(t, CLIConfig{Dir: dir, Version: "v0.1.0", SiteURL: site}, nil)
		if w := get(t, s, "GET", "/install.ps1"); w.Code != 200 || !strings.Contains(w.Body.String(), "$site = '"+site+"'") {
			t.Errorf("site %q: %d", site, w.Code)
		}
	}
}

// installSite is a framy server on a real port with every build a shell
// script that answers as framy of its version would, and a GitHub of its
// releases beside it.
type installSite struct {
	url    string
	builds map[string][]byte
	dir    string
	gh     *httptest.Server
	ghMu   sync.Mutex
	ghSums []byte
	ghCode int
	// ghBroken, when set, is how GitHub's answer goes wrong after its
	// status line: ghToNowhere or ghCut.
	ghBroken string
	version  string
}

const (
	// ghToNowhere redirects the Release's file to an address that
	// refuses: curl prints the 302 it saw and fails.
	ghToNowhere = "to nowhere"
	// ghCut answers 200 and stops partway through the body.
	ghCut = "cut"
)

func newInstallSite(t *testing.T, version string) *installSite {
	t.Helper()
	v := strings.TrimPrefix(version, "v")
	return newInstallSiteOf(t, version, func(name string) []byte {
		return []byte(fmt.Sprintf(`#!/bin/sh
# %s
case "$*" in
"--json version") echo '{"ok":true,"data":{"version":"%s"}}' ;;
"--json skill install")
  if [ -f "$HOME/skill-ok" ]; then echo '{"ok":true,"data":{}}'; exit 0; fi
  echo '{"ok":false,"error":{"code":"usage","message":"framy has no command \"skill\""}}'; exit 2 ;;
*) exit 9 ;;
esac
`, name, v))
	})
}

// newInstallSiteOf is an installSite whose builds are build(name).
func newInstallSiteOf(t *testing.T, version string, build func(name string) []byte) *installSite {
	t.Helper()
	is := &installSite{version: version, dir: t.TempDir()}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	is.url = "http://" + ln.Addr().String()
	v := strings.TrimPrefix(version, "v")
	is.builds = writeCLI(t, is.dir, build)
	is.ghSums = is.builds[agentapi.CLISums]
	is.ghCode = 200
	wide := ClassLimit{IP: perSecond(1000, 1000)}
	s, _ := cliSite(t, CLIConfig{Dir: is.dir, Version: version, SiteURL: is.url}, Limits{ClassDefault: wide, ClassCLI: wide})
	srv := httptest.NewUnstartedServer(s)
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)

	is.gh = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		is.ghMu.Lock()
		defer is.ghMu.Unlock()
		switch r.URL.Path {
		case "/releases/v" + v + "/SHA256SUMS":
			if is.ghCode != 200 {
				w.WriteHeader(is.ghCode)
				return
			}
			// GitHub redirects a release's file to where it keeps it.
			if is.ghBroken == ghToNowhere {
				http.Redirect(w, r, "http://127.0.0.1:1/objects/sums", http.StatusFound)
				return
			}
			http.Redirect(w, r, "/objects/sums", http.StatusFound)
		case "/objects/sums":
			if is.ghBroken == ghCut {
				// The whole list, then the connection closes 100 bytes
				// short of the length it announced.
				w.Header().Set("Content-Length", strconv.Itoa(len(is.ghSums)+100))
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(is.ghSums)
				conn, _, err := http.NewResponseController(w).Hijack()
				if err == nil {
					conn.Close()
				}
				return
			}
			_, _ = w.Write(is.ghSums)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(is.gh.Close)
	return is
}

func (is *installSite) github(code int, sums []byte) {
	is.githubBroken(code, sums, "")
}

// githubBroken is github with an answer that goes wrong after its status
// line (ghToNowhere, ghCut).
func (is *installSite) githubBroken(code int, sums []byte, broken string) {
	is.ghMu.Lock()
	defer is.ghMu.Unlock()
	is.ghCode, is.ghSums, is.ghBroken = code, sums, broken
}

func (is *installSite) script(t *testing.T, name string) []byte {
	t.Helper()
	resp, err := http.Get(is.url + name)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("%s: %d %s", name, resp.StatusCode, b)
	}
	return b
}

// installRun is one run of install.sh, as curl | sh runs it.
type installRun struct {
	shell, http      string // the shell, and curl or wget
	os, arch         string // what uname says
	translated       string // what sysctl says of Rosetta
	home, installDir string
	path             string // PATH beyond the tools
	shellEnv         string // SHELL
	releases         string // FRAMY_RELEASES_URL
	script           []byte // what sh reads, nil for the site's install.sh
}

type installResult struct {
	code   int
	stdout string
	stderr string
	out    string
}

// tools is a folder of the programs install.sh may use, links to this
// machine's, without the HTTP client it is not to use, and with uname and
// sysctl that say what the run asks.
func tools(t *testing.T, r installRun) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"awk", "basename", "cat", "chmod", "cp", "cut", "dirname", "mkdir", "mktemp", "mv", "rm", "sed", "sha256sum", "shasum", "openssl", "perl", r.http} {
		p, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		if err := os.Symlink(p, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("uname", fmt.Sprintf("case \"$1\" in -s) echo %s ;; -m) echo %s ;; esac\n", r.os, r.arch))
	write("sysctl", fmt.Sprintf("[ -n %q ] && echo %s\n", r.translated, r.translated))
	return dir
}

func runInstall(t *testing.T, script []byte, r installRun) installResult {
	t.Helper()
	sh, err := exec.LookPath(r.shell)
	if err != nil {
		t.Skipf("no %s here", r.shell)
	}
	if r.http == "" {
		r.http = "curl"
	}
	if _, err := exec.LookPath(r.http); err != nil {
		t.Skipf("no %s here", r.http)
	}
	path := tools(t, r)
	if r.path != "" {
		path += ":" + r.path
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh)
	cmd.Stdin = bytes.NewReader(script)
	cmd.Env = []string{"PATH=" + path, "HOME=" + r.home, "SHELL=" + r.shellEnv, "FRAMY_RELEASES_URL=" + r.releases, "TMPDIR=" + t.TempDir()}
	if r.installDir != "" {
		cmd.Env = append(cmd.Env, "FRAMY_INSTALL_DIR="+r.installDir)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return installResult{code: code, stdout: stdout.String(), stderr: stderr.String(), out: stdout.String() + stderr.String()}
}

func (is *installSite) run(t *testing.T, r installRun) installResult {
	t.Helper()
	if r.shell == "" {
		r.shell = "sh"
	}
	if r.os == "" {
		r.os, r.arch = "Linux", "x86_64"
	}
	if r.home == "" {
		r.home = t.TempDir()
	}
	if r.shellEnv == "" {
		r.shellEnv = "/bin/zsh"
	}
	if r.releases == "" {
		r.releases = is.gh.URL + "/releases"
	}
	script := r.script
	if script == nil {
		script = is.script(t, "/install.sh")
	}
	return runInstall(t, script, r)
}

// installedIn is the framy a run put in dir, "" when there is none, and
// the other files of the folder.
func installedIn(t *testing.T, dir string) (string, []string) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	var others []string
	for _, e := range entries {
		if e.Name() != "framy" {
			others = append(others, e.Name())
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "framy"))
	if err != nil {
		return "", others
	}
	info, _ := os.Stat(filepath.Join(dir, "framy"))
	if info.Mode().Perm() != 0o755 {
		t.Errorf("framy is %v", info.Mode())
	}
	return string(b), others
}

func skipOnWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for macOS and Linux")
	}
}

func TestInstallShInEveryShell(t *testing.T) {
	skipOnWindows(t)
	is := newInstallSite(t, "v0.1.0-alpha.12")
	for _, shell := range []string{"sh", "dash", "bash"} {
		t.Run(shell, func(t *testing.T) {
			home := t.TempDir()
			r := is.run(t, installRun{shell: shell, home: home})
			if r.code != 0 {
				t.Fatalf("exit %d: %s", r.code, r.out)
			}
			got, others := installedIn(t, filepath.Join(home, ".local", "bin"))
			if got != string(is.builds["framy-linux-amd64"]) || len(others) != 0 {
				t.Errorf("installed %q, beside it %v", got, others)
			}
			for _, want := range []string{
				"Downloading framy 0.1.0-alpha.12 for linux/amd64 from " + is.url,
				"Checked against the GitHub Release v0.1.0-alpha.12.",
				"is not in your PATH",
				`echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc`,
				"This framy has no skill command yet",
				"Next: framy login",
			} {
				if !strings.Contains(r.stdout, want) {
					t.Errorf("no %q in\n%s", want, r.out)
				}
			}
			if r.stderr != "" {
				t.Errorf("stderr: %s", r.stderr)
			}
		})
	}
}

// TestInstallShAdvisesAsDoctorDoes: the PATH advice of install.sh is word
// for word framy doctor's, internal/cli/pathenv.Hint.
func TestInstallShAdvisesAsDoctorDoes(t *testing.T) {
	skipOnWindows(t)
	is := newInstallSite(t, "v0.1.0-alpha.12")
	for _, c := range []struct {
		os, goos, shell string
		dir             func(home string) string
	}{
		{"Linux", "linux", "/bin/zsh", nil},
		{"Linux", "linux", "/bin/bash", nil},
		{"Darwin", "darwin", "/bin/bash", nil},
		{"Linux", "linux", "/usr/bin/fish", nil},
		{"Linux", "linux", "/bin/sh", nil},
		{"Darwin", "darwin", "/bin/zsh", func(home string) string { return filepath.Join(home, "it's \"my\" `bin`") }},
		{"Linux", "linux", "/usr/bin/fish", func(home string) string { return filepath.Join(home, "it's bin") }},
		{"Linux", "linux", "/bin/bash", func(string) string { return filepath.Join(os.TempDir(), "framy-advice", "bin") }},
	} {
		home := t.TempDir()
		dir := filepath.Join(home, ".local", "bin")
		install := ""
		if c.dir != nil {
			dir = c.dir(home)
			install = dir
			t.Cleanup(func() { os.RemoveAll(dir) })
		}
		r := is.run(t, installRun{os: c.os, arch: "arm64", home: home, shellEnv: c.shell, installDir: install})
		want := "\n  " + pathenv.Hint(c.goos, c.shell, home, dir, is.url) + "\n"
		if r.code != 0 || !strings.Contains(r.stdout, want) {
			t.Errorf("%s, %s, %s: exit %d, want%s in\n%s", c.os, c.shell, dir, r.code, want, r.out)
		}
	}
}

func TestInstallShPicksTheBuild(t *testing.T) {
	skipOnWindows(t)
	is := newInstallSite(t, "v0.1.0-alpha.12")
	for _, c := range []struct{ os, arch, translated, want string }{
		{"Darwin", "arm64", "", "framy-darwin-arm64"},
		{"Darwin", "x86_64", "0", "framy-darwin-amd64"},
		// A shell under Rosetta on an Apple silicon Mac.
		{"Darwin", "x86_64", "1", "framy-darwin-arm64"},
		{"Linux", "aarch64", "", "framy-linux-arm64"},
		{"Linux", "amd64", "", "framy-linux-amd64"},
	} {
		dir := filepath.Join(t.TempDir(), "bin")
		r := is.run(t, installRun{os: c.os, arch: c.arch, translated: c.translated, installDir: dir, path: dir})
		got, _ := installedIn(t, dir)
		if r.code != 0 || got != string(is.builds[c.want]) {
			t.Errorf("%s/%s: exit %d, installed %.40q\n%s", c.os, c.arch, r.code, got, r.out)
		}
		if strings.Contains(r.out, "not in your PATH") {
			t.Errorf("%s/%s: PATH advice for a folder in PATH", c.os, c.arch)
		}
	}
	for _, c := range []struct{ os, arch, want string }{
		{"FreeBSD", "amd64", "framy has no build for FreeBSD"},
		{"Linux", "i686", "framy has no build for Linux on i686"},
		{"Linux", "riscv64", "framy has no build for Linux on riscv64"},
		{"MINGW64_NT-10.0", "x86_64", agentapi.InstallPS1Command(is.url)},
	} {
		home := t.TempDir()
		r := is.run(t, installRun{os: c.os, arch: c.arch, home: home})
		if got, _ := installedIn(t, filepath.Join(home, ".local", "bin")); r.code != 1 || got != "" || !strings.Contains(r.stderr, c.want) {
			t.Errorf("%s/%s: exit %d, installed %q\n%s", c.os, c.arch, r.code, got, r.out)
		}
	}
}

func TestInstallShReplacesAnOlderFramy(t *testing.T) {
	skipOnWindows(t)
	is := newInstallSite(t, "v0.1.0-alpha.12")
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "skill-ok"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "framy"), []byte("#!/bin/sh\necho old\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := is.run(t, installRun{home: home, shellEnv: "/usr/local/bin/fish"})
	got, others := installedIn(t, bin)
	if r.code != 0 || got != string(is.builds["framy-linux-amd64"]) || len(others) != 0 {
		t.Errorf("exit %d, installed %.40q, beside it %v\n%s", r.code, got, others, r.out)
	}
	if !strings.Contains(r.stdout, "Installed the framy skill") || !strings.Contains(r.stdout, "fish_add_path '"+bin+"'") {
		t.Errorf("output\n%s", r.out)
	}
}

func TestInstallShChecksWithGitHub(t *testing.T) {
	skipOnWindows(t)
	is := newInstallSite(t, "v0.1.0-alpha.12")
	other := []byte(strings.Repeat("ab", 32) + "  framy-linux-amd64\n")
	for _, c := range []struct {
		name     string
		code     int
		sums     []byte
		releases string
		broken   string
		ok       bool
		want     string
	}{
		{"a match", 200, is.builds[agentapi.CLISums], "", "", true, "Checked against the GitHub Release v0.1.0-alpha.12."},
		{"a mismatch", 200, other, "", "", false, "differs from the GitHub Release v0.1.0-alpha.12"},
		{"a Release without the build", 200, []byte(strings.Repeat("ab", 32) + "  framy-darwin-arm64\n"), "", "", false, "lists no framy-linux-amd64"},
		{"no Release", 404, nil, "", "", false, "has no SHA256SUMS"},
		{"gone", 410, nil, "", "", false, "has no SHA256SUMS"},
		// A 4xx is GitHub refusing, which a server can bring about with
		// the version it names: never "unreachable".
		{"a refusal", 403, nil, "", "", false, "GitHub answers 403 for the SHA256SUMS of the Release v0.1.0-alpha.12"},
		{"a bad request", 400, nil, "", "", false, "GitHub answers 400"},
		{"a long path", 414, nil, "", "", false, "GitHub answers 414"},
		{"a timeout", 408, nil, "", "", true, "GitHub could not be reached (status 408)"},
		{"too many requests", 429, nil, "", "", true, "GitHub could not be reached (status 429)"},
		{"a failure", 503, nil, "", "", true, "GitHub could not be reached (status 503)"},
		{"no answer", 200, nil, "http://127.0.0.1:1/releases", "", true, "GitHub could not be reached (status 000)"},
		// GitHub sends the Release's file elsewhere, and the answer ends
		// there or partway through: curl has printed a 302 or a 200 by
		// then, but no answer came.
		{"a redirect to no answer", 200, is.builds[agentapi.CLISums], "", ghToNowhere, true, "GitHub could not be reached (status 000)"},
		{"a cut answer", 200, is.builds[agentapi.CLISums], "", ghCut, true, "GitHub could not be reached (status 000)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			is.githubBroken(c.code, c.sums, c.broken)
			dir := filepath.Join(t.TempDir(), "bin")
			r := is.run(t, installRun{installDir: dir, releases: c.releases})
			got, others := installedIn(t, dir)
			if c.ok != (r.code == 0) || c.ok != (got != "") || len(others) != 0 || !strings.Contains(r.out, c.want) {
				t.Errorf("exit %d, installed %v, beside it %v\n%s", r.code, got != "", others, r.out)
			}
		})
	}
}

func TestInstallShRefusesADownloadThatDiffers(t *testing.T) {
	skipOnWindows(t)
	is := newInstallSite(t, "v0.1.0-alpha.12")
	// The build changed on the server's disk after it started: what it
	// serves no longer matches its SHA256SUMS.
	p := filepath.Join(is.dir, "framy-linux-amd64")
	b := bytes.Replace(is.builds["framy-linux-amd64"], []byte("exit 9"), []byte("exit 8"), 1)
	if err := os.WriteFile(p, b, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "bin")
	r := is.run(t, installRun{installDir: dir})
	if got, _ := installedIn(t, dir); r.code != 1 || got != "" || !strings.Contains(r.stderr, "does not match the server's SHA256SUMS") {
		t.Errorf("exit %d, installed %v\n%s", r.code, got != "", r.out)
	}
}

// TestInstallShKeepsAFramyThatWorks: the new build runs, and says it is
// the version, before it replaces anything.
func TestInstallShKeepsAFramyThatWorks(t *testing.T) {
	skipOnWindows(t)
	for name, body := range map[string]string{
		"a build that does not run":       "#!/bin/sh\necho 'exec format error' >&2\nexit 126\n",
		"a build of another version":      "#!/bin/sh\necho '{\"ok\":true,\"data\":{\"version\":\"0.1.0-alpha.99\"}}'\n",
		"a build that prints no envelope": "#!/bin/sh\n",
	} {
		t.Run(name, func(t *testing.T) {
			is := newInstallSite(t, "v0.1.0-alpha.12")
			// The server's own build, with its sums and the Release's.
			b := []byte(body)
			if err := os.WriteFile(filepath.Join(is.dir, "framy-linux-amd64"), b, 0o755); err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(b)
			sums := withSum(is.builds[agentapi.CLISums], "framy-linux-amd64", hex.EncodeToString(sum[:]))
			// The server reads both from its disk on each request.
			if err := os.WriteFile(filepath.Join(is.dir, agentapi.CLISums), sums, 0o644); err != nil {
				t.Fatal(err)
			}
			is.github(200, sums)
			bin := filepath.Join(t.TempDir(), "bin")
			if err := os.MkdirAll(bin, 0o755); err != nil {
				t.Fatal(err)
			}
			old := "#!/bin/sh\necho old\n"
			if err := os.WriteFile(filepath.Join(bin, "framy"), []byte(old), 0o755); err != nil {
				t.Fatal(err)
			}
			r := is.run(t, installRun{installDir: bin, path: bin})
			got, others := installedIn(t, bin)
			if r.code != 1 || got != old || len(others) != 0 || !strings.Contains(r.stderr, "nothing was installed") {
				t.Errorf("exit %d, framy %q, beside it %v\n%s", r.code, got, others, r.out)
			}
		})
	}
}

// withSum is sums with name's checksum replaced by sum.
func withSum(sums []byte, name, sum string) []byte {
	lines := strings.Split(string(sums), "\n")
	for i, l := range lines {
		if strings.HasSuffix(l, "  "+name) {
			lines[i] = sum + "  " + name
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

// TestInstallShCutShort: curl | sh runs what arrived; a script cut
// anywhere installs nothing, or, cut after its last word, all of it.
func TestInstallShCutShort(t *testing.T) {
	skipOnWindows(t)
	is := newInstallSite(t, "v0.1.0-alpha.12")
	script := is.script(t, "/install.sh")
	want := string(is.builds["framy-linux-amd64"])
	cuts := []int{len(script)}
	for n := 0; n < len(script); n += 97 {
		cuts = append(cuts, n)
	}
	for _, n := range cuts {
		dir := filepath.Join(t.TempDir(), "bin")
		r := is.run(t, installRun{installDir: dir, script: script[:n]})
		got, others := installedIn(t, dir)
		if got != "" && (got != want || r.code != 0) || len(others) != 0 || n == len(script) && got != want {
			t.Fatalf("cut at %d of %d: exit %d, framy %.40q, beside it %v\n%s", n, len(script), r.code, got, others, r.out)
		}
	}
}

func TestInstallShOfADevelopmentBuild(t *testing.T) {
	skipOnWindows(t)
	is := newInstallSite(t, "dev")
	is.github(404, nil)
	dir := filepath.Join(t.TempDir(), "bin")
	r := is.run(t, installRun{installDir: dir})
	if got, _ := installedIn(t, dir); r.code != 0 || got != string(is.builds["framy-linux-amd64"]) || !strings.Contains(r.stdout, "development build") {
		t.Errorf("exit %d\n%s", r.code, r.out)
	}
}

func TestInstallShWithWget(t *testing.T) {
	skipOnWindows(t)
	is := newInstallSite(t, "v0.1.0-alpha.12")
	for _, c := range []struct {
		code   int
		broken string
		ok     bool
		want   string
	}{
		{200, "", true, "Checked against the GitHub Release"},
		{404, "", false, "has no SHA256SUMS"},
		{403, "", false, "GitHub answers 403"},
		{503, "", true, "GitHub could not be reached (status 503)"},
		// wget fails (GNU wget with 4) after the 302 or the 200 it saw.
		{200, ghToNowhere, true, "GitHub could not be reached (status 000)"},
		{200, ghCut, true, "GitHub could not be reached (status 000)"},
	} {
		is.githubBroken(c.code, is.builds[agentapi.CLISums], c.broken)
		dir := filepath.Join(t.TempDir(), "bin")
		r := is.run(t, installRun{http: "wget", installDir: dir})
		if got, _ := installedIn(t, dir); c.ok != (r.code == 0) || c.ok != (got != "") || !strings.Contains(r.out, c.want) {
			t.Errorf("GitHub %d %s: exit %d\n%s", c.code, c.broken, r.code, r.out)
		}
	}
}

func TestInstallShWithoutBuilds(t *testing.T) {
	skipOnWindows(t)
	s, _ := cliSite(t, CLIConfig{Dir: filepath.Join(t.TempDir(), "none"), Version: "v0.1.0", SiteURL: "https://framy.example"}, nil)
	script := get(t, s, "GET", "/install.sh").Body.Bytes()
	home := t.TempDir()
	r := runInstall(t, script, installRun{shell: "sh", http: "curl", os: "Linux", arch: "x86_64", home: home})
	if r.code != 1 || !strings.Contains(r.stderr, "https://framy.example carries no builds of the framy CLI") {
		t.Errorf("exit %d\n%s", r.code, r.out)
	}
	// The template itself refuses to run.
	r = runInstall(t, []byte(installSh), installRun{shell: "sh", http: "curl", os: "Linux", arch: "x86_64", home: home})
	if r.code != 1 || !strings.Contains(r.stderr, "this is the template of the installer") {
		t.Errorf("template: exit %d\n%s", r.code, r.out)
	}
}

// TestInstallPS1WhenTheMoveFails runs install.ps1 under PowerShell 7 with
// a Move-Item that refuses to put framy.new.exe in place, as Windows may
// for a file it holds. The framy.exe that was there is said to be back
// only when it is: when it cannot be moved back, the message names where
// it is; when there was none, the message says nothing of one.
func TestInstallPS1WhenTheMoveFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("on Windows the script changes the user's PATH")
	}
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("no pwsh here")
	}
	is := newInstallSite(t, "v0.1.0-alpha.12")
	// A function comes before the cmdlet of the same name, in the
	// script that iex runs too.
	const mock = `function Move-Item {
    param([string]$LiteralPath, [string]$Destination, $ErrorAction)
    if ($LiteralPath -like '*framy.new.exe') { throw 'refused by the test' }
    if ($env:FRAMY_TEST_NO_RESTORE -and $Destination -like '*framy.exe') { throw 'refused by the test' }
    Microsoft.PowerShell.Management\Move-Item -LiteralPath $LiteralPath -Destination $Destination
}
`
	for _, c := range []struct {
		name      string
		old       bool
		noRestore bool
		files     string
		want      string
		not       string
	}{
		{"the old one goes back", true, false, "framy.exe", "refused by the test; the framy.exe that was there is back", ""},
		{"the old one stays aside", true, true, "framy.exe.old", "refused by the test; the framy.exe that was there is now ", "is back"},
		{"there was none", false, false, "", "refused by the test", "that was there"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if c.old {
				if err := os.WriteFile(filepath.Join(dir, "framy.exe"), []byte("old"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, pwsh, "-NoProfile", "-NonInteractive", "-Command", mock+"irm "+is.url+"/install.ps1 | iex")
			cmd.Env = append(os.Environ(), "FRAMY_RELEASES_URL="+is.gh.URL+"/releases", "FRAMY_INSTALL_DIR="+dir)
			if c.noRestore {
				cmd.Env = append(cmd.Env, "FRAMY_TEST_NO_RESTORE=1")
			}
			out, err := cmd.CombinedOutput()
			if _, ok := err.(*exec.ExitError); !ok {
				t.Fatalf("want a failure, got %v\n%s", err, out)
			}
			entries, _ := os.ReadDir(dir)
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			// pwsh wraps an error's message at the console's width.
			flat := strings.Join(strings.Fields(string(out)), " ")
			if got := strings.Join(names, " "); got != c.files || !strings.Contains(flat, c.want) || (c.not != "" && strings.Contains(flat, c.not)) {
				t.Errorf("files %q\n%s", got, out)
			}
			if c.old {
				b, _ := os.ReadFile(filepath.Join(dir, c.files))
				if string(b) != "old" {
					t.Errorf("%s is %q, not the old framy.exe", c.files, b)
				}
			}
			if c.noRestore && !strings.Contains(flat, filepath.Join(dir, "framy.exe.old")) {
				t.Errorf("the message does not name %s\n%s", filepath.Join(dir, "framy.exe.old"), out)
			}
		})
	}
}

// TestInstallPS1WhenTheBodyStopsQuietly runs install.ps1 under PowerShell 7
// with an Invoke-WebRequest that keeps GitHub's SHA256SUMS cut in half and
// says nothing, as Windows PowerShell 5.1 does with a body that stops short
// (7 throws). The file is shorter than its Content-Length, so GitHub gave
// no whole answer: the install goes on with a warning, as install.sh does.
func TestInstallPS1WhenTheBodyStopsQuietly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("on Windows the script changes the user's PATH")
	}
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("no pwsh here")
	}
	is := newInstallSite(t, "v0.1.0-alpha.12")
	const mock = `function Invoke-WebRequest {
    param([string]$Uri, [string]$OutFile, [switch]$PassThru, [switch]$UseBasicParsing, [int]$TimeoutSec)
    $answer = Microsoft.PowerShell.Utility\Invoke-WebRequest -Uri $Uri -OutFile $OutFile -PassThru -UseBasicParsing
    if ($Uri -like '*/releases/*/SHA256SUMS') {
        $b = [IO.File]::ReadAllBytes($OutFile)
        [IO.File]::WriteAllBytes($OutFile, [byte[]]$b[0..([int]($b.Length / 2) - 1)])
    }
    if ($PassThru) { return $answer }
}
`
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, pwsh, "-NoProfile", "-NonInteractive", "-Command", mock+"irm "+is.url+"/install.ps1 | iex")
	cmd.Env = append(os.Environ(), "FRAMY_RELEASES_URL="+is.gh.URL+"/releases", "FRAMY_INSTALL_DIR="+dir)
	out, err := cmd.CombinedOutput()
	b, _ := os.ReadFile(filepath.Join(dir, "framy.exe"))
	flat := strings.Join(strings.Fields(string(out)), " ")
	if err != nil || string(b) != string(is.builds["framy-windows-amd64.exe"]) || !strings.Contains(flat, "GitHub could not be reached (status 0)") {
		t.Errorf("%v, installed %v\n%s", err, len(b) > 0, out)
	}
}

// TestInstallPS1 runs install.ps1 under PowerShell 7 where it is installed.
// Off Windows it only downloads, checks and places framy.exe, into
// FRAMY_INSTALL_DIR; on Windows the test leaves PATH alone by not running
// it there.
func TestInstallPS1(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("on Windows the script changes the user's PATH")
	}
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("no pwsh here")
	}
	is := newInstallSite(t, "v0.1.0-alpha.12")
	run := func(dir, releases string) (int, string) {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, pwsh, "-NoProfile", "-NonInteractive", "-Command", "irm "+is.url+"/install.ps1 | iex")
		cmd.Env = append(os.Environ(), "FRAMY_RELEASES_URL="+releases)
		if dir != "" {
			cmd.Env = append(cmd.Env, "FRAMY_INSTALL_DIR="+dir)
		}
		out, err := cmd.CombinedOutput()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return code, string(out)
	}
	exe := func(dir string) string {
		b, _ := os.ReadFile(filepath.Join(dir, "framy.exe"))
		return string(b)
	}
	files := func(dir string) string {
		entries, _ := os.ReadDir(dir)
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return strings.Join(names, " ")
	}
	want := string(is.builds["framy-windows-amd64.exe"])

	dir := filepath.Join(t.TempDir(), "framy")
	code, out := run(dir, is.gh.URL+"/releases")
	if code != 0 || exe(dir) != want || files(dir) != "framy.exe" || !strings.Contains(out, "Checked against the GitHub Release v0.1.0-alpha.12.") {
		t.Fatalf("exit %d, files %s\n%s", code, files(dir), out)
	}
	sum := sha256.Sum256([]byte(want))
	if !bytes.Contains(is.builds[agentapi.CLISums], []byte(hex.EncodeToString(sum[:]))) {
		t.Error("the sums do not list the build")
	}

	// Again over it: the old one goes aside, as a running one must.
	code, out = run(dir, is.gh.URL+"/releases")
	if code != 0 || files(dir) != "framy.exe framy.exe.old" || exe(dir) != want {
		t.Errorf("again: exit %d, files %s\n%s", code, files(dir), out)
	}

	is.github(200, []byte(strings.Repeat("ab", 32)+"  framy-windows-amd64.exe\n"))
	dir = filepath.Join(t.TempDir(), "framy")
	if code, out = run(dir, is.gh.URL+"/releases"); code == 0 || exe(dir) != "" || !strings.Contains(out, "differs from the GitHub Release") {
		t.Errorf("mismatch: exit %d\n%s", code, out)
	}
	is.github(404, nil)
	if code, out = run(dir, is.gh.URL+"/releases"); code == 0 || exe(dir) != "" || !strings.Contains(out, "has no SHA256SUMS") {
		t.Errorf("no Release: exit %d\n%s", code, out)
	}
	is.github(400, nil)
	if code, out = run(dir, is.gh.URL+"/releases"); code == 0 || exe(dir) != "" || !strings.Contains(out, "GitHub answers 400") {
		t.Errorf("a refusal: exit %d\n%s", code, out)
	}
	is.github(503, nil)
	if code, out = run(dir, is.gh.URL+"/releases"); code != 0 || exe(dir) != want || !strings.Contains(out, "GitHub could not be reached (status 503)") {
		t.Errorf("GitHub failing: exit %d\n%s", code, out)
	}
	_ = os.Remove(filepath.Join(dir, "framy.exe"))
	if code, out = run(dir, "http://127.0.0.1:1/releases"); code != 0 || exe(dir) != want || !strings.Contains(out, "GitHub could not be reached") {
		t.Errorf("no answer: exit %d\n%s", code, out)
	}
	for _, broken := range []string{ghToNowhere, ghCut} {
		is.githubBroken(200, is.builds[agentapi.CLISums], broken)
		if code, out = run(dir, is.gh.URL+"/releases"); code != 0 || exe(dir) != want || !strings.Contains(out, "GitHub could not be reached (status 0)") {
			t.Errorf("an answer %s: exit %d\n%s", broken, code, out)
		}
	}
	// Off Windows without FRAMY_INSTALL_DIR it points to install.sh.
	if code, out = run("", is.gh.URL+"/releases"); code == 0 || !strings.Contains(out, "curl -fsSL "+is.url+"/install.sh | sh") {
		t.Errorf("off Windows: exit %d\n%s", code, out)
	}
}
