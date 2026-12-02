// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// releaseServer is a framy server's /cli/ and GitHub's releases in one: a
// build of the CLI for every target, each a shell script that answers
// version and skill install as a framy of that version would.
type releaseServer struct {
	t       *testing.T
	srv     *httptest.Server
	version string
	builds  map[string][]byte

	mu sync.Mutex
	// served replaces the bytes of a build the server sends, as a
	// download that went wrong on the way.
	served map[string][]byte
	// github is the SHA256SUMS of the Release: nil answers 404, and
	// githubStatus another status instead.
	github       []byte
	githubStatus int
	// skill is what the new binary's skill install does: "ok", "unknown"
	// (an older framy without the command) or "fail".
	skill     string
	downloads int
	noLatest  bool
	// hooks answer a path in place of the server, outside its lock.
	hooks map[string]http.HandlerFunc
}

func newReleaseServer(t *testing.T, version string) *releaseServer {
	if runtime.GOOS == "windows" {
		t.Skip("the builds are shell scripts")
	}
	rs := &releaseServer{t: t, version: version, builds: map[string][]byte{}, served: map[string][]byte{}, skill: "unknown", hooks: map[string]http.HandlerFunc{}}
	rs.srv = httptest.NewServer(http.HandlerFunc(rs.serve))
	t.Cleanup(rs.srv.Close)
	rs.setVersion(version)
	githubReleases = rs.srv.URL + "/gh"
	t.Cleanup(func() { githubReleases = agentapi.CLIReleases })
	return rs
}

// setVersion makes the builds of version, with the Release's sums to match.
func (rs *releaseServer) setVersion(version string) {
	rs.version = version
	var sums strings.Builder
	for _, tg := range agentapi.CLITargets {
		name := agentapi.CLIFileName(tg.OS, tg.Arch)
		rs.builds[name] = []byte(fakeFramy(version, tg.OS, tg.Arch))
		fmt.Fprintf(&sums, "%s  %s\n", sha(rs.builds[name]), name)
	}
	rs.github = []byte(sums.String())
}

func fakeFramy(version, goos, goarch string) string {
	return `#!/bin/sh
# framy ` + version + ` for ` + goos + `/` + goarch + `
case "$*" in
"--json version") echo '{"ok":true,"data":{"version":"` + version + `","os":"` + goos + `","arch":"` + goarch + `"}}' ;;
"--json skill install")
  case "$(cat "$(dirname "$0")/skill-mode" 2>/dev/null)" in
  ok) echo '{"ok":true,"data":{"installed":["claude"]}}' ;;
  fail) echo '{"ok":false,"error":{"code":"local_error","message":"cannot write ~/.claude/skills"}}'; exit 1 ;;
  *) echo '{"ok":false,"error":{"code":"usage","message":"framy has no command \"skill\"","hint":"framy help"}}'; exit 2 ;;
  esac ;;
*) exit 9 ;;
esac
`
}

func sha(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func (rs *releaseServer) serve(w http.ResponseWriter, r *http.Request) {
	rs.mu.Lock()
	hook := rs.hooks[r.URL.Path]
	rs.mu.Unlock()
	if hook != nil {
		hook(w, r)
		return
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	p := r.URL.Path
	switch {
	case p == agentapi.CLILatestPath:
		if rs.noLatest {
			http.NotFound(w, r)
			return
		}
		rel := agentapi.CLIRelease{Version: rs.version, SumsURL: rs.srv.URL + "/cli/" + rs.version + "/SHA256SUMS"}
		for _, tg := range agentapi.CLITargets {
			name := agentapi.CLIFileName(tg.OS, tg.Arch)
			b := rs.builds[name]
			rel.Files = append(rel.Files, agentapi.CLIFile{OS: tg.OS, Arch: tg.Arch, Name: name,
				URL: rs.srv.URL + "/cli/" + rs.version + "/" + name, SHA256: sha(b), Bytes: int64(len(b))})
		}
		reply(w, 200, rel)
	case strings.HasPrefix(p, "/cli/"+rs.version+"/"):
		name := strings.TrimPrefix(p, "/cli/"+rs.version+"/")
		b, ok := rs.served[name]
		if !ok {
			b, ok = rs.builds[name]
		}
		if !ok {
			reply(w, 404, map[string]string{"error": "not_found"})
			return
		}
		rs.downloads++
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(b)
	case p == "/gh/v"+rs.version+"/SHA256SUMS":
		if rs.githubStatus != 0 {
			w.WriteHeader(rs.githubStatus)
			return
		}
		if rs.github == nil {
			http.NotFound(w, r)
			return
		}
		// GitHub redirects a release's file to where it keeps it.
		http.Redirect(w, r, "/gh-objects/sums", http.StatusFound)
	case p == "/gh-objects/sums":
		_, _ = w.Write(rs.github)
	default:
		http.NotFound(w, r)
	}
}

// installed is a framy binary of version 0.1.0-alpha.12 in a folder of its
// own, which the harness runs as.
func installed(t *testing.T, h *harness, rs *releaseServer) string {
	t.Helper()
	dir := t.TempDir()
	exe := filepath.Join(dir, "framy")
	if err := os.WriteFile(exe, []byte(fakeFramy("0.1.0-alpha.12", "linux", "arm64")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skill-mode"), []byte(rs.skill), 0o644); err != nil {
		t.Fatal(err)
	}
	h.exe, h.lookPath = exe, exe
	h.env["FRAMY_URL"] = rs.srv.URL
	// The update reports the binary it replaced, links resolved: a temp
	// folder on macOS is under a link.
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return exe
}

func (rs *releaseServer) skillMode(t *testing.T, exe, mode string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(filepath.Dir(exe), "skill-mode"), []byte(mode), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// leftovers are the files of the binary's folder beside framy and the test's
// own skill-mode.
func leftovers(t *testing.T, exe string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(exe))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if n := e.Name(); n != "framy" && n != "skill-mode" {
			out = append(out, n)
		}
	}
	return out
}

func TestUpdateToANewerVersion(t *testing.T) {
	h := newHarness(t)
	rs := newReleaseServer(t, "0.1.0-alpha.13")
	exe := installed(t, h, rs)

	r := h.run("update")
	var out agentapi.Update
	r.data(t, &out)
	want := rs.builds["framy-linux-arm64"]
	if !out.Updated || !out.Newer || out.Current != "0.1.0-alpha.12" || out.Latest != "0.1.0-alpha.13" || out.Path != exe ||
		out.SHA256 != sha(want) || out.GitHub != agentapi.GitHubMatch || out.Server != rs.srv.URL {
		t.Errorf("update %+v", out)
	}
	if got := readFile(t, exe); got != string(want) {
		t.Errorf("the binary is now %q", got)
	}
	if info, err := os.Stat(exe); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("mode %v, %v", info.Mode(), err)
	}
	// The new framy of alpha.13 has no skill command: noted, not failed.
	if len(out.Skill) != 0 || len(out.Notes) != 1 || !strings.Contains(out.Notes[0], "no skill command") {
		t.Errorf("skill %s, notes %q", out.Skill, out.Notes)
	}
	if l := leftovers(t, exe); len(l) != 0 {
		t.Errorf("left in the folder: %v", l)
	}
	// Again: the binary is the server's version now.
	out = agentapi.Update{}
	h.version = "v0.1.0-alpha.13"
	r = h.run("update")
	r.data(t, &out)
	if out.Updated || out.Newer || rs.downloads != 1 {
		t.Errorf("second update %+v, %d downloads", out, rs.downloads)
	}
}

func TestUpdateInstallsTheSkillWithTheNewBinary(t *testing.T) {
	h := newHarness(t)
	rs := newReleaseServer(t, "0.1.0-alpha.13")
	exe := installed(t, h, rs)
	rs.skillMode(t, exe, "ok")
	r := h.run("update")
	var out agentapi.Update
	r.data(t, &out)
	if !out.Updated || string(out.Skill) != `{"installed":["claude"]}` || len(out.Notes) != 0 {
		t.Errorf("update %+v, skill %s", out, out.Skill)
	}

	h = newHarness(t)
	rs = newReleaseServer(t, "0.1.0-alpha.13")
	exe = installed(t, h, rs)
	rs.skillMode(t, exe, "fail")
	e := h.run("update").failed(t, agentapi.ExitFailed, agentapi.ErrLocal)
	if e["hint"] != "framy skill install" || !strings.Contains(e["message"].(string), "updated to 0.1.0-alpha.13") {
		t.Errorf("error %v", e)
	}
	if upd, _ := extra(e)["update"].(map[string]any); upd["updated"] != true {
		t.Errorf("extra %v", extra(e))
	}
	if readFile(t, exe) != string(rs.builds["framy-linux-arm64"]) {
		t.Error("the binary was not replaced")
	}
}

// TestUpdateSaysWhenANewShellRunsAnotherFramy: the update replaced the
// binary that ran, which a new shell may not find.
func TestUpdateSaysWhenANewShellRunsAnotherFramy(t *testing.T) {
	h := newHarness(t)
	rs := newReleaseServer(t, "0.1.0-alpha.13")
	exe := installed(t, h, rs)
	h.lookPath = "-"
	h.env["SHELL"] = "/bin/zsh"
	var out agentapi.Update
	h.run("update").data(t, &out)
	want := filepath.Dir(exe) + " is not in PATH, so a new shell does not find framy; to add it: echo 'export PATH=\"" + filepath.Dir(exe) + ":$PATH\"' >> ~/.zshrc"
	if !out.Updated || len(out.Notes) != 2 || out.Notes[0] != want {
		t.Errorf("notes %q", out.Notes)
	}

	h = newHarness(t)
	rs = newReleaseServer(t, "0.1.0-alpha.13")
	installed(t, h, rs)
	h.lookPath = "/usr/local/bin/framy"
	out = agentapi.Update{}
	h.run("update").data(t, &out)
	if !out.Updated || len(out.Notes) != 2 || out.Notes[0] != "framy in PATH is /usr/local/bin/framy, not the one updated; the first one in PATH runs" {
		t.Errorf("notes %q", out.Notes)
	}
}

func TestUpdateCheckChangesNothing(t *testing.T) {
	h := newHarness(t)
	rs := newReleaseServer(t, "0.1.0-alpha.13")
	exe := installed(t, h, rs)
	before := readFile(t, exe)
	r := h.run("update", "--check")
	var out agentapi.Update
	r.data(t, &out)
	if out.Updated || !out.Newer || out.Latest != "0.1.0-alpha.13" || rs.downloads != 0 || readFile(t, exe) != before {
		t.Errorf("check %+v, %d downloads", out, rs.downloads)
	}
	h.term = true
	r = h.run("update", "--check")
	if !strings.Contains(r.stdout, "framy 0.1.0-alpha.13 is out on") || !strings.Contains(r.stdout, "Run framy update") {
		t.Errorf("text %q", r.stdout)
	}
}

func TestUpdateWhenTheServerIsNotNewer(t *testing.T) {
	for _, v := range []string{"0.1.0-alpha.12", "0.1.0-alpha.11"} {
		h := newHarness(t)
		rs := newReleaseServer(t, v)
		exe := installed(t, h, rs)
		before := readFile(t, exe)
		r := h.run("update")
		var out agentapi.Update
		r.data(t, &out)
		if out.Updated || out.Newer || rs.downloads != 0 || readFile(t, exe) != before {
			t.Errorf("%s: %+v", v, out)
		}
		h.term = true
		r = h.run("update")
		if (v == "0.1.0-alpha.11") != strings.Contains(r.stdout, "older than this") {
			t.Errorf("%s: text %q", v, r.stdout)
		}
	}
}

func TestUpdateRefusesADownloadThatDiffers(t *testing.T) {
	cases := map[string]func(rs *releaseServer){
		"the server's checksum": func(rs *releaseServer) {
			rs.served["framy-linux-arm64"] = []byte("#!/bin/sh\necho tampered\n")
		},
		"the GitHub Release's checksum": func(rs *releaseServer) {
			rs.github = []byte(strings.Repeat("ab", 32) + "  framy-linux-arm64\n")
		},
		"a Release without SHA256SUMS": func(rs *releaseServer) { rs.github = nil },
		"a Release that is gone":       func(rs *releaseServer) { rs.githubStatus = http.StatusGone },
		// GitHub refusing is never GitHub being unreachable: a server can
		// bring a 400 or a 414 about with the version it names.
		"GitHub refusing":         func(rs *releaseServer) { rs.githubStatus = http.StatusForbidden },
		"GitHub's bad request":    func(rs *releaseServer) { rs.githubStatus = http.StatusBadRequest },
		"GitHub's path too long":  func(rs *releaseServer) { rs.githubStatus = http.StatusRequestURITooLong },
		"GitHub's 2xx of nothing": func(rs *releaseServer) { rs.githubStatus = http.StatusNoContent },
		"a Release without the build": func(rs *releaseServer) {
			rs.github = []byte(strings.Repeat("ab", 32) + "  framy-darwin-arm64\n")
		},
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			rs := newReleaseServer(t, "0.1.0-alpha.13")
			exe := installed(t, h, rs)
			before := readFile(t, exe)
			spoil(rs)
			e := h.run("update").failed(t, agentapi.ExitFailed, agentapi.ErrChecksumMismatch)
			if !strings.Contains(e["message"].(string), "nothing was replaced") {
				t.Errorf("message %v", e["message"])
			}
			if want := agentapi.ChecksumGitHub; name == "the server's checksum" {
				if extra(e)[agentapi.ExtraSource] != agentapi.ChecksumServer {
					t.Errorf("extra %v", extra(e))
				}
			} else if extra(e)[agentapi.ExtraSource] != want {
				t.Errorf("extra %v", extra(e))
			}
			if readFile(t, exe) != before {
				t.Error("the binary was replaced")
			}
			if l := leftovers(t, exe); len(l) != 0 {
				t.Errorf("left in the folder: %v", l)
			}
		})
	}
}

func TestUpdateGoesOnWhenGitHubIsUnreachable(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusBadGateway, http.StatusRequestTimeout, http.StatusTooManyRequests} {
		h := newHarness(t)
		rs := newReleaseServer(t, "0.1.0-alpha.13")
		exe := installed(t, h, rs)
		rs.githubStatus = status
		var out agentapi.Update
		h.run("update").data(t, &out)
		if !out.Updated || out.GitHub != agentapi.GitHubUnreachable || len(out.Notes) != 2 || !strings.Contains(out.Notes[0], "GitHub could not be reached") {
			t.Errorf("%d: update %+v", status, out)
		}
		if readFile(t, exe) != string(rs.builds["framy-linux-arm64"]) {
			t.Errorf("%d: the binary was not replaced", status)
		}
	}
	var out agentapi.Update
	h := newHarness(t)
	rs := newReleaseServer(t, "0.1.0-alpha.13")

	// No answer at all.
	installed(t, h, rs)
	githubReleases = "http://127.0.0.1:1/gh"
	out = agentapi.Update{}
	h.run("update").data(t, &out)
	if !out.Updated || out.GitHub != agentapi.GitHubUnreachable {
		t.Errorf("update %+v", out)
	}
}

// TestUpdateRefusesAVersionGitHubCannotAnswerFor: the version names the
// Release that checks the server, so a version GitHub would answer 400 or
// 414 for (a NUL byte, 9000 characters) is a bad answer, refused before
// anything is downloaded; it never turns the check into "unreachable".
func TestUpdateRefusesAVersionGitHubCannotAnswerFor(t *testing.T) {
	for _, v := range []string{
		"99.0.0-a\u0000b",
		"99.0.0-a%00b",
		"99.0.0-a b",
		"1.2.3-" + strings.Repeat("a", agentapi.MaxReleaseVersion),
		"1.2.3-" + strings.Repeat("a", 9000),
	} {
		h := newHarness(t)
		rs := newReleaseServer(t, v)
		exe := installed(t, h, rs)
		before := readFile(t, exe)
		e := h.run("update").failed(t, agentapi.ExitFailed, agentapi.ErrBadResponse)
		if !strings.Contains(e["message"].(string), "which is no version") || readFile(t, exe) != before || rs.downloads != 0 {
			t.Errorf("%.20q: %v, %d downloads", v, e, rs.downloads)
		}
	}
	// The longest a release may be is a release.
	h := newHarness(t)
	v := "1.2.3-" + strings.Repeat("a", agentapi.MaxReleaseVersion-6)
	rs := newReleaseServer(t, v)
	installed(t, h, rs)
	var out agentapi.Update
	h.run("update").data(t, &out)
	if !out.Updated || out.Latest != v || out.GitHub != agentapi.GitHubMatch {
		t.Errorf("update %+v", out)
	}
}

// TestUpdateOutOfTimeOrStopped: the update's own time running out is
// network with a longer --timeout as the next command, and a stop is
// interrupted, wherever it happens: in the download, cut off too, in the
// check with GitHub or in the run of the new build. Nothing is replaced and
// nothing is left beside the binary.
func TestUpdateOutOfTimeOrStopped(t *testing.T) {
	const ghPath = "/gh/v0.1.0-alpha.13/SHA256SUMS"
	const filePath = "/cli/0.1.0-alpha.13/framy-linux-arm64"
	// half sends the first half of the build and keeps the rest back.
	half := func(rs *releaseServer, w http.ResponseWriter) {
		b := rs.builds["framy-linux-arm64"]
		w.Header().Set("Content-Length", fmt.Sprint(len(b)))
		_, _ = w.Write(b[:len(b)/2])
		w.(http.Flusher).Flush()
	}
	cases := []struct {
		name string
		// set makes the server misbehave; stop stops the run.
		set  func(rs *releaseServer, stop context.CancelFunc)
		args []string
		exit int
		code string
		want string
	}{
		{"the download out of time", func(rs *releaseServer, _ context.CancelFunc) {
			rs.hooks[filePath] = func(w http.ResponseWriter, r *http.Request) { half(rs, w); <-r.Context().Done() }
		}, []string{"--timeout", "1"}, agentapi.ExitUnavailable, agentapi.ErrNetwork, "ran out of the update's time (--timeout); nothing was replaced"},
		{"the download stopped", func(rs *releaseServer, stop context.CancelFunc) {
			rs.hooks[filePath] = func(w http.ResponseWriter, r *http.Request) { half(rs, w); stop(); <-r.Context().Done() }
		}, nil, agentapi.ExitCode(agentapi.ErrInterrupted), agentapi.ErrInterrupted, "was stopped; nothing was replaced"},
		{"the download cut off", func(rs *releaseServer, _ context.CancelFunc) {
			rs.hooks[filePath] = func(w http.ResponseWriter, r *http.Request) {
				half(rs, w)
				conn, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					conn.Close()
				}
			}
		}, nil, agentapi.ExitUnavailable, agentapi.ErrNetwork, "broke off after"},
		{"the check with GitHub out of time", func(rs *releaseServer, _ context.CancelFunc) {
			rs.hooks[ghPath] = func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
		}, []string{"--timeout", "1"}, agentapi.ExitUnavailable, agentapi.ErrNetwork, "the check of framy 0.1.0-alpha.13 with GitHub ran out of the update's time"},
		{"the check with GitHub stopped", func(rs *releaseServer, stop context.CancelFunc) {
			rs.hooks[ghPath] = func(w http.ResponseWriter, r *http.Request) { stop(); <-r.Context().Done() }
		}, nil, agentapi.ExitCode(agentapi.ErrInterrupted), agentapi.ErrInterrupted, "the check of framy 0.1.0-alpha.13 with GitHub was stopped"},
		{"the run of the new build out of time", func(rs *releaseServer, _ context.CancelFunc) {
			b := []byte("#!/bin/sh\nexec sleep 30\n")
			rs.builds["framy-linux-arm64"] = b
			rs.github = []byte(sha(b) + "  framy-linux-arm64\n")
		}, []string{"--timeout", "1"}, agentapi.ExitUnavailable, agentapi.ErrNetwork, "the run of the downloaded framy 0.1.0-alpha.13 ran out of the update's time"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			rs := newReleaseServer(t, "0.1.0-alpha.13")
			exe := installed(t, h, rs)
			before := readFile(t, exe)
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			h.ctx = ctx
			c.set(rs, stop)
			e := h.run(append([]string{"update"}, c.args...)...).failed(t, c.exit, c.code)
			if !strings.Contains(e["message"].(string), c.want) {
				t.Errorf("message %v", e["message"])
			}
			if wantHint := c.code == agentapi.ErrNetwork && c.args != nil; wantHint != (e["hint"] == "framy update --timeout 300") {
				t.Errorf("hint %v", e["hint"])
			}
			if readFile(t, exe) != before {
				t.Error("the binary was replaced")
			}
			if l := leftovers(t, exe); len(l) != 0 {
				t.Errorf("left in the folder: %v", l)
			}
		})
	}
}

// TestUpdateKeepsTheMode: the new binary gets the old one's mode, with the
// owner's execute bit.
func TestUpdateKeepsTheMode(t *testing.T) {
	for _, mode := range []os.FileMode{0o700, 0o750, 0o755} {
		h := newHarness(t)
		rs := newReleaseServer(t, "0.1.0-alpha.13")
		exe := installed(t, h, rs)
		if err := os.Chmod(exe, mode); err != nil {
			t.Fatal(err)
		}
		var out agentapi.Update
		h.run("update").data(t, &out)
		if info, err := os.Stat(exe); !out.Updated || err != nil || info.Mode().Perm() != mode {
			t.Errorf("%v: updated %v, mode %v", mode, out.Updated, info.Mode())
		}
	}
}

func TestUpdateRefusesADevelopmentBuild(t *testing.T) {
	h := newHarness(t)
	rs := newReleaseServer(t, "0.1.0-alpha.13")
	installed(t, h, rs)
	h.version = "dev"
	e := h.run("update").failed(t, agentapi.ExitPerson, agentapi.ErrDevBuild)
	if e["hint"] != agentapi.InstallShCommand(rs.srv.URL) {
		t.Errorf("hint %v", e["hint"])
	}
	h.goos = "windows"
	e = h.run("update").failed(t, agentapi.ExitPerson, agentapi.ErrDevBuild)
	if e["hint"] != agentapi.InstallPS1Command(rs.srv.URL) {
		t.Errorf("hint %v", e["hint"])
	}

	// A server that runs a development build has nothing to update to.
	h = newHarness(t)
	rs = newReleaseServer(t, "dev")
	exe := installed(t, h, rs)
	before := readFile(t, exe)
	h.run("update").failed(t, agentapi.ExitPerson, agentapi.ErrDevBuild)
	if readFile(t, exe) != before || rs.downloads != 0 {
		t.Error("updated to a development build")
	}
}

func TestUpdateRefusesWhatItCannotInstall(t *testing.T) {
	// No build for this system.
	h := newHarness(t)
	rs := newReleaseServer(t, "0.1.0-alpha.13")
	installed(t, h, rs)
	h.goos = "freebsd"
	h.run("update").failed(t, agentapi.ExitFailed, agentapi.ErrNoCLIBuild)

	// A server from before /cli/latest.json.
	h = newHarness(t)
	rs = newReleaseServer(t, "0.1.0-alpha.13")
	installed(t, h, rs)
	rs.noLatest = true
	h.run("update").failed(t, agentapi.ExitFailed, agentapi.ErrServerTooOld)

	// A build that says it is another version.
	h = newHarness(t)
	rs = newReleaseServer(t, "0.1.0-alpha.13")
	exe := installed(t, h, rs)
	before := readFile(t, exe)
	b := []byte(fakeFramy("0.1.0-alpha.99", "linux", "arm64"))
	rs.builds["framy-linux-arm64"] = b
	rs.github = []byte(sha(b) + "  framy-linux-arm64\n")
	e := h.run("update").failed(t, agentapi.ExitFailed, agentapi.ErrBadResponse)
	if !strings.Contains(e["message"].(string), "0.1.0-alpha.99") || readFile(t, exe) != before || len(leftovers(t, exe)) != 0 {
		t.Errorf("error %v", e)
	}
}

func TestUpdateNeverUsesSudo(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes in any folder")
	}
	h := newHarness(t)
	rs := newReleaseServer(t, "0.1.0-alpha.13")
	exe := installed(t, h, rs)
	dir := filepath.Dir(exe)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	e := h.run("update").failed(t, agentapi.ExitFailed, agentapi.ErrLocal)
	if e["hint"] != agentapi.InstallShCommand(rs.srv.URL) || !strings.Contains(e["message"].(string), "never uses sudo") {
		t.Errorf("error %v", e)
	}
}

// TestUpdateOnWindowsSetsTheRunningBinaryAside walks what Windows needs on
// any system: the running exe is renamed aside, the new one takes its name,
// and the next run removes the old one.
func TestUpdateOnWindowsSetsTheRunningBinaryAside(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "framy.exe")
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(exe, "old")
	write(filepath.Join(dir, "new.exe"), "new")
	if err := replaceBinary("windows", exe, filepath.Join(dir, "new.exe")); err != nil {
		t.Fatal(err)
	}
	if readFile(t, exe) != "new" || readFile(t, exe+".old") != "old" {
		t.Errorf("after: %q, aside %q", readFile(t, exe), readFile(t, exe+".old"))
	}
	// The next update removes the one set aside before.
	write(filepath.Join(dir, "newer.exe"), "newer")
	if err := replaceBinary("windows", exe, filepath.Join(dir, "newer.exe")); err != nil {
		t.Fatal(err)
	}
	if readFile(t, exe) != "newer" || readFile(t, exe+".old") != "new" {
		t.Errorf("second: %q, aside %q", readFile(t, exe), readFile(t, exe+".old"))
	}
	write(exe+".old-123", "older")
	write(filepath.Join(dir, "framy.exe.older"), "keep")

	removeReplaced("linux", func() (string, error) { return exe, nil })
	if _, err := os.Stat(exe + ".old"); err != nil {
		t.Error("removed on another system")
	}
	removeReplaced("windows", func() (string, error) { return exe, nil })
	for _, gone := range []string{exe + ".old", exe + ".old-123"} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s is still there", filepath.Base(gone))
		}
	}
	for _, kept := range []string{exe, filepath.Join(dir, "framy.exe.older")} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s is gone", filepath.Base(kept))
		}
	}

	// Elsewhere one rename does it.
	write(filepath.Join(dir, "unix"), "unix")
	if err := replaceBinary("linux", exe, filepath.Join(dir, "unix")); err != nil || readFile(t, exe) != "unix" {
		t.Errorf("linux: %v", err)
	}
	if _, err := os.Stat(exe + ".old"); !os.IsNotExist(err) {
		t.Error("linux set the old one aside")
	}
}

func TestUpdateFlags(t *testing.T) {
	h := newHarness(t)
	var ch commandHelpOut
	h.run("update", "--help").data(t, &ch)
	names := map[string]string{}
	for _, f := range ch.Flags {
		names[f.Name] = f.Default
	}
	if _, ok := names["--check"]; !ok || names["--timeout"] != "1m30s" {
		t.Errorf("update --help: %+v", ch.Flags)
	}
	h.run("update", "--timeout", "0s").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
}
