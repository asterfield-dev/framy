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
	"path/filepath"
	"regexp"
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
	s, c := cliSite(t, CLIConfig{Dir: dir, Version: "v0.1.0-alpha.12", SiteURL: "https://framy.example"}, nil)
	if !c.Served() || c.Version() != "0.1.0-alpha.12" {
		t.Fatalf("served %v, version %q", c.Served(), c.Version())
	}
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
		h.Get("ETag") != `"`+hex.EncodeToString(sum[:])+`"` || !strings.Contains(h.Get("Content-Disposition"), "framy-linux-amd64") {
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
	s, c := cliSite(t, CLIConfig{Dir: dir, Version: "dev"}, nil)
	if c.Version() != "dev" {
		t.Fatalf("version %q", c.Version())
	}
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
	if _, c := cliSite(t, CLIConfig{Dir: dir}, nil); c.Version() != "dev" {
		t.Errorf("no version is %q", c.Version())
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
	cases := map[string]string{
		"no folder": missing,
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
			s, c := cliSite(t, CLIConfig{Dir: dir, Version: "v0.1.0", Log: slog.New(slog.NewTextHandler(&logs, nil))}, nil)
			if c.Served() {
				t.Fatal("served")
			}
			for _, target := range []string{"/cli/latest.json", "/cli/0.1.0/framy-linux-amd64"} {
				w := get(t, s, "GET", target)
				var e map[string]string
				if w.Code != http.StatusNotFound || json.Unmarshal(w.Body.Bytes(), &e) != nil || e["error"] != agentapi.ErrNoCLIBuild {
					t.Errorf("%s: %d %s", target, w.Code, w.Body)
				}
			}
			level := "level=ERROR"
			if dir == missing {
				level = "level=INFO"
			}
			if !strings.Contains(logs.String(), level) {
				t.Errorf("log: %s", logs.String())
			}
		})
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
	if w := get(t, s, "GET", "/cli/latest.json"); w.Code != 200 {
		t.Errorf("latest.json is in the CLI's class: %d", w.Code)
	}
	d := DefaultLimits()[ClassCLI].IP
	if d.Burst < 4 || d.Rate <= 0 {
		t.Errorf("the default lets an address no install: %+v", d)
	}
}

// TestDockerfileBuildsTheCLI keeps the image's build of the CLI to the
// targets the site serves, and its folder to the default of CLI_DIR.
func TestDockerfileBuildsTheCLI(t *testing.T) {
	b, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	m := regexp.MustCompile(`for target in ([a-z0-9/ ]+);`).FindStringSubmatch(src)
	if m == nil {
		t.Fatal("the Dockerfile has no loop over the CLI's targets")
	}
	var want []string
	for _, tg := range agentapi.CLITargets {
		want = append(want, tg.OS+"/"+tg.Arch)
	}
	if got := strings.Fields(m[1]); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("the Dockerfile builds %v, the site serves %v", got, want)
	}
	if !strings.Contains(src, "/out/cli "+config.DefaultCLIDir+"\n") {
		t.Errorf("the image does not put the CLI in %s", config.DefaultCLIDir)
	}
	for _, flag := range []string{"-X main.version=${VERSION}", "-X main.commit=${COMMIT}", "-X main.date=${DATE}", "./cmd/framy-cli"} {
		if !strings.Contains(src, flag) {
			t.Errorf("the CLI's build lacks %s", flag)
		}
	}
}
