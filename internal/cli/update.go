// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/pathenv"
)

// framy update replaces the binary with the build of the version the server
// serves, which is the server's own (docs/agents.md, Install and updates),
// and then the skill, with the new binary's framy skill install.

const (
	// updateTimeout bounds the whole update, the download of about 7 MB
	// included, as commandBudget bounds a command that does not wait: it
	// ends inside the 120 s an agent's shell gives a command. --timeout
	// gives a slow line longer.
	updateTimeout = commandBudget
	// githubTimeout bounds asking GitHub for the Release's SHA256SUMS.
	githubTimeout = 20 * time.Second
	// runTimeout bounds running the new binary for its version and its
	// skill install.
	runTimeout = 30 * time.Second
	// maxBuild is the largest build the CLI takes from a server whatever
	// latest.json says, so a server that lies cannot fill the disk.
	maxBuild = 200 << 20
)

// githubReleases is agentapi.CLIReleases; a test points it at a fake.
var githubReleases = agentapi.CLIReleases

// devVersion is the version a development build of the server may name in
// latest.json (web's safeVersion): no release, so dev_build. Anything else
// that is not a release's version is a bad answer.
var devVersion = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]{0,63}$`)

var updateCmd = &Command{
	Name:    "update",
	Summary: "Replace this framy and its skill with the version the server serves",
	Usage:   "framy update [--check] [--timeout 90]",
	Example: "framy update --check",
	// Running it again only does what is left: it asks the version first.
	Repeat: true,
	// --timeout is its whole time, the download included.
	Budget: Unbounded,
	Setup: func(fs *flag.FlagSet) Runner {
		check := fs.Bool("check", false, "only say whether the server serves a newer framy; change nothing")
		var timeout time.Duration
		durationFlag(fs, &timeout, "timeout", updateTimeout, "the most seconds the whole update takes, its download of about 7 MB included")
		return func(ctx context.Context, x *Exec) (any, error) {
			// durationFlag refuses 0, a negative span, NaN and infinities.
			ctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			return runUpdate(ctx, x, *check)
		}
	},
}

func runUpdate(ctx context.Context, x *Exec, check bool) (any, error) {
	srv, err := x.Server()
	if err != nil {
		return nil, err
	}
	own := x.Env.Build.Version
	if !client.IsVersion(own) {
		return nil, fail(agentapi.ErrDevBuild, "this framy is a development build (%s); framy update replaces released builds only", own).
			hint(installCommand(x.Env.GOOS, srv))
	}
	cl, err := x.Client()
	if err != nil {
		return nil, err
	}
	// An old CLI must update even where the server no longer serves it:
	// none of these requests asks GET meta first.
	var rel agentapi.CLIRelease
	if err := cl.Do(ctx, client.Request{Method: http.MethodGet, Path: agentapi.CLILatestPath, Auth: client.Anonymous, SkipVersionCheck: true}, &rel); err != nil {
		return nil, err
	}
	host := hostOf(srv)
	// The version names the GitHub Release that checks the server, so it
	// must be one GitHub can answer for: strict semantic versioning, at
	// most 64 characters. A version with a NUL byte or of 9000 characters
	// makes GitHub answer 400 or 414, which must never pass for GitHub
	// being unreachable.
	if !agentapi.IsReleaseVersion(rel.Version) {
		if !devVersion.MatchString(rel.Version) {
			return nil, fail(agentapi.ErrBadResponse, "%s names framy version %q in %s, which is no version; nothing was replaced", host, rel.Version, agentapi.CLILatestPath).
				with(agentapi.ExtraLatest, rel.Version)
		}
		return nil, fail(agentapi.ErrDevBuild, "%s runs a development build of framy (%s); framy update installs released versions only", host, rel.Version).
			with(agentapi.ExtraLatest, rel.Version)
	}
	cmp, _ := client.CompareVersions(rel.Version, own)
	out := agentapi.Update{Server: srv, Current: own, Latest: rel.Version, Newer: cmp > 0}
	if !out.Newer || check {
		return updateOut(out), nil
	}

	var file *agentapi.CLIFile
	for i, f := range rel.Files {
		if f.OS == x.Env.GOOS && f.Arch == x.Env.GOARCH {
			file = &rel.Files[i]
		}
	}
	if file == nil || file.Name != agentapi.CLIFileName(x.Env.GOOS, x.Env.GOARCH) {
		return nil, fail(agentapi.ErrNoCLIBuild, "%s serves framy %s with no build for %s/%s", host, rel.Version, x.Env.GOOS, x.Env.GOARCH)
	}
	exe, err := x.Env.Executable()
	if err != nil {
		return nil, fail(agentapi.ErrLocal, "framy cannot tell where its own binary is: %v", err)
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}

	tmp, sum, err := download(ctx, x, cl, rel.Version, file, exe)
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp) // gone once renamed, or a leftover of a failure
	out.SHA256 = sum
	gh, err := checkGitHub(ctx, x, rel.Version, file.Name, sum)
	if err != nil {
		return nil, err
	}
	out.GitHub = gh
	if gh == agentapi.GitHubUnreachable {
		out.Notes = append(out.Notes, fmt.Sprintf("GitHub could not be reached, so framy %s was checked against %s's checksum only", rel.Version, host))
	}
	if err := checkRuns(ctx, tmp, rel.Version); err != nil {
		return nil, err
	}
	if err := replaceBinary(x.Env.GOOS, exe, tmp); err != nil {
		return nil, fail(agentapi.ErrLocal, "framy %s was downloaded and checked, but could not replace %s: %v", rel.Version, exe, err).
			hint(installCommand(x.Env.GOOS, srv))
	}
	out.Updated, out.Path = true, exe
	if note := pathNote(x, srv, exe); note != "" {
		out.Notes = append(out.Notes, note)
	}

	skill, err := runFramy(ctx, exe, "skill", "install")
	switch {
	case err != nil && ctx.Err() != nil:
		f := stoppedUpdate(ctx, fmt.Sprintf("framy was updated to %s, but its framy skill install", rel.Version), false)
		return nil, f.hint("framy skill install").with(agentapi.ExtraUpdate, out)
	case err != nil:
		return nil, fail(agentapi.ErrLocal, "framy was updated to %s, but its framy skill install did not run: %v", rel.Version, err).
			hint("framy skill install").with(agentapi.ExtraUpdate, out)
	case skill.OK:
		out.Skill = skill.Data
	case skill.Error != nil && skill.Error.Code == agentapi.ErrUsage && strings.Contains(skill.Error.Message, `no command "skill"`):
		out.Notes = append(out.Notes, fmt.Sprintf("framy %s has no skill command, so the skill was left as it was", rel.Version))
	default:
		e := skill.Error
		if e == nil {
			e = &agentapi.CLIError{Code: agentapi.ErrBadResponse, Message: "it printed no result"}
		}
		f := fail(e.Code, "framy was updated to %s, but framy skill install failed: %s", rel.Version, e.Message).
			hint("framy skill install").with(agentapi.ExtraUpdate, out)
		f.Exit = agentapi.ExitCode(e.Code)
		return nil, f
	}
	return updateOut(out), nil
}

// stoppedUpdate is the failure of an update whose context ended while what
// was under way: network when its time ran out, with a longer --timeout as
// the next command, or interrupted when it was stopped. before says
// nothing was replaced yet. It is nil while ctx goes on.
func stoppedUpdate(ctx context.Context, what string, before bool) *Failure {
	tail := ""
	if before {
		tail = "; nothing was replaced"
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fail(agentapi.ErrNetwork, "%s ran out of the update's time (--timeout)%s", what, tail).
			hint("framy update --timeout 300")
	case ctx.Err() != nil:
		return fail(agentapi.ErrInterrupted, "%s was stopped%s", what, tail)
	}
	return nil
}

// download writes the server's build into a new file beside exe, the
// binary it replaces, so that putting it in place is one rename, and
// checks its size and checksum against latest.json. The file gets exe's
// mode, with the owner's execute bit. It gives the file and its checksum;
// on any failure the file is gone.
func download(ctx context.Context, x *Exec, cl *client.Client, version string, file *agentapi.CLIFile, exe string) (path, sum string, err error) {
	if file.Bytes <= 0 || file.Bytes > maxBuild {
		return "", "", fail(agentapi.ErrBadResponse, "%s says its build is %d bytes", hostOf(cl.Base()), file.Bytes)
	}
	dir := filepath.Dir(exe)
	mode := os.FileMode(0o755)
	if info, err := os.Stat(exe); err == nil {
		mode = info.Mode().Perm() | 0o100
	}
	ext := ""
	if x.Env.GOOS == "windows" {
		ext = ".exe"
	}
	f, err := os.CreateTemp(dir, ".framy-update-*"+ext)
	if err != nil {
		srv, _ := x.Server()
		return "", "", fail(agentapi.ErrLocal, "framy update cannot write in %s, where this framy is: %v. It never uses sudo; install framy into a folder of yours instead", dir, err).
			hint(installCommand(x.Env.GOOS, srv))
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	x.Out.progress(fmt.Sprintf("Downloading framy %s for %s/%s (%.1f MB)", version, file.OS, file.Arch, float64(file.Bytes)/1e6))
	resp, err := cl.Open(ctx, client.Request{
		Method: http.MethodGet, Path: agentapi.CLIFilesPath + url.PathEscape(version) + "/" + url.PathEscape(file.Name),
		Auth: client.Anonymous, SkipVersionCheck: true, Header: http.Header{"Accept": {"application/octet-stream"}},
	})
	if err != nil {
		if f := stoppedUpdate(ctx, "the download of framy "+version, true); f != nil {
			return "", "", f
		}
		return "", "", err
	}
	defer resp.Body.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, file.Bytes+1))
	if err != nil {
		if f := stoppedUpdate(ctx, fmt.Sprintf("the download of framy %s, after %d of %d bytes,", version, n, file.Bytes), true); f != nil {
			return "", "", f
		}
		return "", "", fail(agentapi.ErrNetwork, "the download of framy %s broke off after %d of %d bytes: %v; nothing was replaced", version, n, file.Bytes, err)
	}
	sum = hex.EncodeToString(h.Sum(nil))
	if n != file.Bytes || sum != file.SHA256 {
		return "", "", fail(agentapi.ErrChecksumMismatch, "the download of %s (%d bytes, %s) is not what %s's latest.json says (%d bytes, %s); nothing was replaced",
			file.Name, n, sum, hostOf(cl.Base()), file.Bytes, file.SHA256).with(agentapi.ExtraSource, agentapi.ChecksumServer)
	}
	if err := f.Chmod(mode); err != nil && x.Env.GOOS != "windows" {
		return "", "", fail(agentapi.ErrLocal, "could not make the download executable: %v", err)
	}
	if err := f.Close(); err != nil {
		return "", "", fail(agentapi.ErrLocal, "could not write the download: %v", err)
	}
	return f.Name(), sum, nil
}

// checkGitHub compares the download with the SHA256SUMS of the GitHub
// Release of its version. The server's checksums come from where the file
// came from, so they guard the download and not the server; the Release
// is the check of the server. GitHub refusing (any 4xx but 408 and 429), a
// Release without SHA256SUMS and one that does not list the file all
// refuse, as a mismatch does: a server could otherwise name a version
// GitHub never had. Only GitHub not answering (no answer, a cut answer,
// 408, 429, 5xx, or none in its 20 s) lets the update go on, and says so.
// The update's own time running out, or a stop, is that failure, never
// GitHub being unreachable.
func checkGitHub(ctx context.Context, x *Exec, version, name, sum string) (string, error) {
	gctx, cancel := context.WithTimeout(ctx, githubTimeout)
	defer cancel()
	link := githubReleases + "/v" + url.PathEscape(version) + "/" + agentapi.CLISums
	req, err := http.NewRequestWithContext(gctx, http.MethodGet, link, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", client.UserAgent(x.Env.Build.Version, x.Env.GOOS, x.Env.GOARCH))
	unreachable := func() (string, error) {
		if f := stoppedUpdate(ctx, "the check of framy "+version+" with GitHub", true); f != nil {
			return "", f
		}
		return agentapi.GitHubUnreachable, nil
	}
	resp, err := githubClient(x).Do(req)
	if err != nil {
		return unreachable()
	}
	defer resp.Body.Close()
	refuse := func(why string) (string, error) {
		return "", fail(agentapi.ErrChecksumMismatch, "%s, so the server's framy %s cannot be checked against it; nothing was replaced", why, version).
			with(agentapi.ExtraSource, agentapi.ChecksumGitHub)
	}
	switch s := resp.StatusCode; {
	case s == http.StatusOK:
	case s == http.StatusRequestTimeout || s == http.StatusTooManyRequests || s >= 500:
		return unreachable()
	case s == http.StatusNotFound || s == http.StatusGone:
		return refuse(fmt.Sprintf("the GitHub Release v%s has no %s", version, agentapi.CLISums))
	default:
		return refuse(fmt.Sprintf("GitHub answers %d for the %s of the Release v%s", s, agentapi.CLISums, version))
	}
	want := ""
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 64<<10))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			want = strings.ToLower(fields[0])
		}
	}
	if sc.Err() != nil {
		return unreachable()
	}
	if want == "" {
		return refuse(fmt.Sprintf("the GitHub Release v%s lists no %s", version, name))
	}
	if want != sum {
		return "", fail(agentapi.ErrChecksumMismatch, "framy %s from the server (%s) differs from the GitHub Release v%s (%s); nothing was replaced", version, sum, version, want).
			with(agentapi.ExtraSource, agentapi.ChecksumGitHub)
	}
	return agentapi.GitHubMatch, nil
}

// githubClient follows GitHub's redirects to where it keeps the files, and
// never from https to http.
func githubClient(x *Exec) *http.Client {
	base := x.Env.HTTP
	if base == nil {
		base = client.NewHTTPClient()
	}
	return &http.Client{
		Transport: base.Transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("a redirect from https to http")
			}
			return nil
		},
	}
}

// checkRuns runs the new build before it replaces anything: it must start
// on this machine and say it is the version the server named. The
// update's time running out, or a stop, is that failure, not a build that
// does not run.
func checkRuns(ctx context.Context, path, version string) error {
	env, err := runFramy(ctx, path, "version")
	if err != nil {
		if f := stoppedUpdate(ctx, "the run of the downloaded framy "+version, true); f != nil {
			return f
		}
		return fail(agentapi.ErrBadResponse, "the downloaded framy %s does not run here: %v; nothing was replaced", version, err)
	}
	var v struct {
		Version string `json:"version"`
	}
	if !env.OK || json.Unmarshal(env.Data, &v) != nil || v.Version != version {
		return fail(agentapi.ErrBadResponse, "the downloaded framy says it is %q, not %s; nothing was replaced", v.Version, version)
	}
	return nil
}

// envelopeOf is the envelope a framy run with --json prints.
type envelopeOf struct {
	OK    bool               `json:"ok"`
	Data  json.RawMessage    `json:"data"`
	Error *agentapi.CLIError `json:"error"`
}

// runFramy runs a framy binary with --json and reads its envelope; err is
// a binary that did not run or printed no envelope.
func runFramy(ctx context.Context, path string, args ...string) (envelopeOf, error) {
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, path, append([]string{"--json"}, args...)...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	var r envelopeOf
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &r); err != nil || (!r.OK && r.Error == nil) {
		if runErr == nil {
			runErr = errors.New("it printed no result")
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			runErr = fmt.Errorf("%w: %s", runErr, firstLine(msg))
		}
		return envelopeOf{}, runErr
	}
	return r, nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// replaceBinary puts the new build at exe. Elsewhere one rename replaces
// it, even while it runs. Windows refuses to replace or remove a running
// exe but lets it be renamed, so the old one goes aside to <exe>.old first
// and the next run of framy removes it (removeReplaced).
func replaceBinary(goos, exe, tmp string) error {
	if goos != "windows" {
		return os.Rename(tmp, exe)
	}
	old := exe + ".old"
	if err := os.Remove(old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		// An older one still runs; go aside under a name of its own.
		old = fmt.Sprintf("%s.old-%d", exe, time.Now().UnixNano())
	}
	if err := os.Rename(exe, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(tmp, exe); err != nil {
		_ = os.Rename(old, exe)
		return err
	}
	return nil
}

// removeReplaced removes the binaries framy update set aside on Windows
// (replaceBinary), once they no longer run. A file that is still running
// stays for the next time.
func removeReplaced(goos string, executable func() (string, error)) {
	if goos != "windows" || executable == nil {
		return
	}
	exe, err := executable()
	if err != nil {
		return
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	dir, base := filepath.Dir(exe), filepath.Base(exe)+".old"
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if n := e.Name(); n == base || strings.HasPrefix(n, base+"-") {
			_ = os.Remove(filepath.Join(dir, n))
		}
	}
}

// pathNote says when a new shell will not run the binary just updated: its
// folder is not in PATH (with doctor's hint, internal/cli/pathenv), or
// another framy comes first there.
func pathNote(x *Exec, srv, exe string) string {
	found, err := x.Env.LookPath("framy")
	if err != nil {
		dir := filepath.Dir(exe)
		return fmt.Sprintf("%s is not in PATH, so a new shell does not find framy; to add it: %s", dir, pathenv.Hint(x.Env.GOOS, x.Env.Getenv("SHELL"), x.Env.Home, dir, srv))
	}
	if found = resolve(found); !sameFile(found, exe) {
		return fmt.Sprintf("framy in PATH is %s, not the one updated; the first one in PATH runs", found)
	}
	return ""
}

// installCommand is the line that installs framy from srv afresh.
func installCommand(goos, srv string) string {
	if goos == "windows" {
		return agentapi.InstallPS1Command(srv)
	}
	return agentapi.InstallShCommand(srv)
}

func hostOf(srv string) string {
	if u, err := url.Parse(srv); err == nil && u.Host != "" {
		return u.Host
	}
	return srv
}

// updateOut is agentapi.Update with its text for a person.
type updateOut agentapi.Update

func (u updateOut) writeText(w io.Writer) {
	host := hostOf(u.Server)
	cmp, _ := client.CompareVersions(u.Latest, u.Current)
	switch {
	case u.Updated:
		fmt.Fprintf(w, "Updated framy from %s to %s at %s.\n", u.Current, u.Latest, u.Path)
		if u.GitHub == agentapi.GitHubMatch {
			fmt.Fprintf(w, "Checked against %s and the GitHub Release v%s.\n", host, u.Latest)
		}
		if len(u.Skill) > 0 {
			fmt.Fprintln(w, "The skill was installed again with it.")
		}
	case u.Newer:
		fmt.Fprintf(w, "framy %s is out on %s; this is %s. Run framy update.\n", u.Latest, host, u.Current)
	case cmp < 0:
		fmt.Fprintf(w, "%s serves framy %s, older than this %s; nothing to update.\n", host, u.Latest, u.Current)
	default:
		fmt.Fprintf(w, "framy %s is the version %s serves; nothing to update.\n", u.Current, host)
	}
	for _, n := range u.Notes {
		fmt.Fprintf(w, "note: %s\n", n)
	}
}
