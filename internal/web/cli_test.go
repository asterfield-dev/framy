// SPDX-License-Identifier: Apache-2.0

package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/config"
)

// writeCLI puts a build for every target and their SHA256SUMS in dir, as
// the image's build does, and gives each file's bytes by name.
func writeCLI(t *testing.T, dir string, body func(name string) []byte) map[string][]byte {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	var sums strings.Builder
	for _, tg := range agentapi.CLITargets {
		name := agentapi.CLIFileName(tg.OS, tg.Arch)
		b := body(name)
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o755); err != nil {
			t.Fatal(err)
		}
		files[name] = b
		sum := sha256.Sum256(b)
		sums.WriteString(hex.EncodeToString(sum[:]) + "  " + name + "\n")
	}
	files[agentapi.CLISums] = []byte(sums.String())
	if err := os.WriteFile(filepath.Join(dir, agentapi.CLISums), files[agentapi.CLISums], 0o644); err != nil {
		t.Fatal(err)
	}
	return files
}

func fakeBuild(name string) []byte { return []byte("build of " + name + "\n") }

// cliSite is a Server with the CLI's routes alone.
func cliSite(t *testing.T, cfg CLIConfig, limits Limits) (*Server, *CLI) {
	t.Helper()
	s, err := New(Config{R2Endpoint: testR2, Limits: limits})
	if err != nil {
		t.Fatal(err)
	}
	c := NewCLI(cfg)
	c.Mount(s)
	return s, c
}

func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, target, nil)
	r.RemoteAddr = "203.0.113.7:4242"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestCLILatest(t *testing.T) {
	dir := t.TempDir()
	files := writeCLI(t, dir, fakeBuild)
	s, _ := cliSite(t, CLIConfig{Dir: dir, Version: "v0.1.0-alpha.12", SiteURL: "https://framy.example"}, nil)
	w := get(t, s, "GET", "/cli/latest.json")
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" || w.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("%d %v %s", w.Code, w.Header(), w.Body)
	}
	var rel agentapi.CLIRelease
	if err := json.Unmarshal(w.Body.Bytes(), &rel); err != nil {
		t.Fatal(err)
	}
	base := "https://framy.example/cli/0.1.0-alpha.12/"
	if rel.Version != "0.1.0-alpha.12" || rel.SumsURL != base+"SHA256SUMS" || len(rel.Files) != len(agentapi.CLITargets) {
		t.Fatalf("release %+v", rel)
	}
	for i, f := range rel.Files {
		tg := agentapi.CLITargets[i]
		sum := sha256.Sum256(files[f.Name])
		if f.OS != tg.OS || f.Arch != tg.Arch || f.Name != agentapi.CLIFileName(tg.OS, tg.Arch) || f.URL != base+f.Name ||
			f.SHA256 != hex.EncodeToString(sum[:]) || f.Bytes != int64(len(files[f.Name])) {
			t.Errorf("file %d: %+v", i, f)
		}
	}
	if rel.Files[4].Name != "framy-windows-amd64.exe" {
		t.Errorf("windows build is %q", rel.Files[4].Name)
	}
	// The keys of the contract, by name.
	var raw map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &raw)
	for _, k := range []string{"version", "files", "sums_url"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("latest.json lacks %q", k)
		}
	}
	file := raw["files"].([]any)[0].(map[string]any)
	for _, k := range []string{"os", "arch", "name", "url", "sha256", "bytes"} {
		if _, ok := file[k]; !ok {
			t.Errorf("a file lacks %q", k)
		}
	}
}

func TestCLIServesItsOwnVersionOnly(t *testing.T) {
	dir := t.TempDir()
	files := writeCLI(t, dir, fakeBuild)
	s, _ := cliSite(t, CLIConfig{Dir: dir, Version: "v0.1.0-alpha.12", SiteURL: "https://framy.example"}, nil)

	w := get(t, s, "GET", "/cli/0.1.0-alpha.12/framy-linux-amd64")
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), files["framy-linux-amd64"]) {
		t.Fatalf("%d %q", w.Code, w.Body)
	}
	sum := sha256.Sum256(files["framy-linux-amd64"])
	h := w.Header()
	if h.Get("Cache-Control") != cacheImmutable || h.Get("Content-Type") != "application/octet-stream" ||
		h.Get("ETag") != `"`+hex.EncodeToString(sum[:])+`"` || h.Get("Content-Disposition") != `attachment; filename="framy-linux-amd64"` {
		t.Errorf("headers %v", h)
	}
	// A download that resumes, and one the client already has.
	r := httptest.NewRequest("GET", "/cli/0.1.0-alpha.12/framy-linux-amd64", nil)
	r.Header.Set("Range", "bytes=0-4")
	rw := httptest.NewRecorder()
	s.ServeHTTP(rw, r)
	if rw.Code != http.StatusPartialContent || rw.Body.String() != "build" {
		t.Errorf("range: %d %q", rw.Code, rw.Body)
	}
	r = httptest.NewRequest("GET", "/cli/0.1.0-alpha.12/framy-linux-amd64", nil)
	r.Header.Set("If-None-Match", h.Get("ETag"))
	rw = httptest.NewRecorder()
	s.ServeHTTP(rw, r)
	if rw.Code != http.StatusNotModified {
		t.Errorf("If-None-Match: %d", rw.Code)
	}
	if w := get(t, s, "HEAD", "/cli/0.1.0-alpha.12/framy-windows-amd64.exe"); w.Code != 200 || w.Header().Get("Content-Length") != "33" {
		t.Errorf("HEAD: %d %v", w.Code, w.Header())
	}

	w = get(t, s, "GET", "/cli/0.1.0-alpha.12/SHA256SUMS")
	if w.Code != 200 || w.Body.String() != string(files[agentapi.CLISums]) || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		t.Errorf("sums: %d %v %q", w.Code, w.Header(), w.Body)
	}

	for _, target := range []string{
		"/cli/0.1.0-alpha.11/framy-linux-amd64", // another version
		"/cli/v0.1.0-alpha.12/framy-linux-amd64",
		"/cli/0.1.0-alpha.12/framy-plan9-amd64",
		"/cli/0.1.0-alpha.12/..%2fSHA256SUMS",
		"/cli/0.1.0-alpha.12/latest.json",
	} {
		w := get(t, s, "GET", target)
		if w.Code != http.StatusNotFound || w.Header().Get("Cache-Control") != cacheNoStore {
			t.Errorf("%s: %d %v", target, w.Code, w.Header())
			continue
		}
		var e map[string]string
		if json.Unmarshal(w.Body.Bytes(), &e) != nil || e["error"] != "not_found" || !strings.Contains(e["message"], "0.1.0-alpha.12") {
			t.Errorf("%s: %s", target, w.Body)
		}
	}
}

func TestCLIOfADevelopmentBuildIsNotKept(t *testing.T) {
	dir := t.TempDir()
	writeCLI(t, dir, fakeBuild)
	s, _ := cliSite(t, CLIConfig{Dir: dir, Version: "dev"}, nil)
	w := get(t, s, "GET", "/cli/dev/framy-darwin-arm64")
	if w.Code != 200 || w.Header().Get("Cache-Control") != cacheNoCache {
		t.Errorf("%d %v", w.Code, w.Header())
	}
	// No SITE_URL: the links are paths of this server.
	var rel agentapi.CLIRelease
	_ = json.Unmarshal(get(t, s, "GET", "/cli/latest.json").Body.Bytes(), &rel)
	if rel.Version != "dev" || rel.SumsURL != "/cli/dev/SHA256SUMS" || rel.Files[0].URL != "/cli/dev/framy-darwin-arm64" {
		t.Errorf("release %+v", rel)
	}
	s, _ = cliSite(t, CLIConfig{Dir: dir}, nil)
	rel = agentapi.CLIRelease{}
	if _ = json.Unmarshal(get(t, s, "GET", "/cli/latest.json").Body.Bytes(), &rel); rel.Version != "dev" {
		t.Errorf("no version is %q", rel.Version)
	}
}

func TestCLIWithoutBuilds(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nothing")
	broken := func(mod func(dir string)) string {
		dir := t.TempDir()
		writeCLI(t, dir, fakeBuild)
		mod(dir)
		return dir
	}
	empty := t.TempDir()
	cases := map[string]string{
		"no folder": missing,
		// A folder that is there but empty is a broken image, not a
		// laptop: an error, not info.
		"an empty folder": empty,
		"a file that differs from its checksum": broken(func(dir string) {
			_ = os.WriteFile(filepath.Join(dir, "framy-linux-arm64"), []byte("tampered"), 0o755)
		}),
		"a target without a build": broken(func(dir string) {
			_ = os.Remove(filepath.Join(dir, "framy-darwin-amd64"))
		}),
		"a checksum file with a stranger": broken(func(dir string) {
			f, _ := os.OpenFile(filepath.Join(dir, agentapi.CLISums), os.O_APPEND|os.O_WRONLY, 0)
			_, _ = f.WriteString(strings.Repeat("0", 64) + "  framy-plan9-amd64\n")
			_ = f.Close()
		}),
		"a checksum file that is not one": broken(func(dir string) {
			_ = os.WriteFile(filepath.Join(dir, agentapi.CLISums), []byte("<html>"), 0o644)
		}),
	}
	for name, dir := range cases {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			s, _ := cliSite(t, CLIConfig{Dir: dir, Version: "v0.1.0", Log: slog.New(slog.NewTextHandler(&logs, nil))}, nil)
			for _, target := range []string{"/cli/latest.json", "/cli/0.1.0/framy-linux-amd64"} {
				w := get(t, s, "GET", target)
				var e map[string]string
				if w.Code != http.StatusNotFound || json.Unmarshal(w.Body.Bytes(), &e) != nil || e["error"] != agentapi.ErrNoCLIBuild {
					t.Errorf("%s: %d %s", target, w.Code, w.Body)
				}
			}
			level, other := "level=ERROR", "level=INFO"
			if dir == missing {
				level, other = other, level
			}
			if !strings.Contains(logs.String(), level) || strings.Contains(logs.String(), other) {
				t.Errorf("log: %s", logs.String())
			}
		})
	}
}

// TestCLIFileGoneAfterTheStart: the folder was checked at the start; a
// build that disappears later is 404 no_cli_build, and latest.json still
// lists it.
func TestCLIFileGoneAfterTheStart(t *testing.T) {
	dir := t.TempDir()
	writeCLI(t, dir, fakeBuild)
	s, _ := cliSite(t, CLIConfig{Dir: dir, Version: "v0.1.0"}, nil)
	if err := os.Remove(filepath.Join(dir, "framy-linux-amd64")); err != nil {
		t.Fatal(err)
	}
	w := get(t, s, "GET", "/cli/0.1.0/framy-linux-amd64")
	var e map[string]string
	if w.Code != http.StatusNotFound || json.Unmarshal(w.Body.Bytes(), &e) != nil || e["error"] != agentapi.ErrNoCLIBuild {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if w := get(t, s, "GET", "/cli/0.1.0/framy-linux-arm64"); w.Code != 200 {
		t.Errorf("another build: %d", w.Code)
	}
}

func TestCLIFilesHaveTheirOwnLimit(t *testing.T) {
	dir := t.TempDir()
	writeCLI(t, dir, fakeBuild)
	wide := ClassLimit{IP: perSecond(1000, 1000)}
	s, _ := cliSite(t, CLIConfig{Dir: dir, Version: "v0.1.0"}, Limits{ClassDefault: wide, ClassCLI: {IP: perMinute(1, 2)}})
	for i := range 2 {
		if w := get(t, s, "GET", "/cli/0.1.0/framy-linux-amd64"); w.Code != 200 {
			t.Fatalf("download %d: %d", i, w.Code)
		}
	}
	if w := get(t, s, "GET", "/cli/0.1.0/framy-linux-amd64"); w.Code != http.StatusTooManyRequests {
		t.Errorf("third download: %d", w.Code)
	}
	if w := get(t, s, "GET", "/cli/latest.json"); w.Code != http.StatusTooManyRequests {
		t.Errorf("latest.json is not in the CLI's class: %d", w.Code)
	}
	d := DefaultLimits()[ClassCLI].IP
	if d.Burst < 4 || d.Rate <= 0 {
		t.Errorf("the default lets an address no install: %+v", d)
	}
}

// TestDockerfileBuildsTheCLI keeps the image's build of the CLI, its stage
// alone, to the targets the site serves, the version ldflags, the packages
// the CLI imports and the folder that is CLI_DIR's default.
func TestDockerfileBuildsTheCLI(t *testing.T) {
	b, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	start := strings.Index(src, "\nFROM go AS cli\n")
	if start < 0 {
		t.Fatal("the Dockerfile has no stage cli")
	}
	stage := src[start+1:]
	if end := strings.Index(stage, "\nFROM "); end >= 0 {
		stage = stage[:end]
	}
	for _, want := range []string{
		"grep -v '^#' internal/agentapi/" + agentapi.CLITargetsFile,
		`GOOS="$os" GOARCH="$arch"`, "CGO_ENABLED=0", "-trimpath",
		"-X main.version=${VERSION}", "-X main.commit=${COMMIT}", "-X main.date=${DATE}",
		`-o "/out/cli/${name}" ./cmd/framy-cli`, "ARG VERSION=dev",
	} {
		if !strings.Contains(stage, want) {
			t.Errorf("the stage cli lacks %s", want)
		}
	}
	if !strings.Contains(src, "COPY --from=cli /out/cli "+config.DefaultCLIDir+"\n") {
		t.Errorf("the image does not put the CLI in %s", config.DefaultCLIDir)
	}

	// The stage copies only some folders: every package the CLI imports,
	// on every target, must be in one.
	var copied []string
	for _, line := range strings.Split(stage, "\n") {
		if f := strings.Fields(line); len(f) == 3 && f[0] == "COPY" {
			copied = append(copied, strings.TrimPrefix(f[1], "./"))
		}
	}
	if len(copied) == 0 {
		t.Fatal("the stage cli copies nothing")
	}
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go here to list the CLI's packages")
	}
	const module = "github.com/asterfield-dev/framy/"
	for _, tg := range agentapi.CLITargets {
		cmd := exec.Command(gobin, "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", module+"cmd/framy-cli")
		cmd.Env = append(os.Environ(), "GOOS="+tg.OS, "GOARCH="+tg.Arch, "CGO_ENABLED=0")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go list for %s/%s: %v", tg.OS, tg.Arch, err)
		}
		for _, p := range strings.Fields(string(out)) {
			if !strings.HasPrefix(p, module) {
				t.Errorf("%s/%s: the CLI imports the module %s, and the stage cli downloads none", tg.OS, tg.Arch, p)
				continue
			}
			dir, ok := strings.TrimPrefix(p, module), false
			for _, c := range copied {
				ok = ok || dir == c || strings.HasPrefix(dir, c+"/")
			}
			if !ok {
				t.Errorf("%s/%s: the stage cli does not copy %s, which the CLI imports", tg.OS, tg.Arch, dir)
			}
		}
	}
}
