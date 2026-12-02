// SPDX-License-Identifier: Apache-2.0

package web

import (
	"bufio"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// The framy CLI the image carries (docs/agents.md, Install and updates):
// /cli/latest.json names the server's own version and its builds, and
// /cli/<version>/<name> and /cli/<version>/SHA256SUMS serve them. A stack
// serves only the CLI of its own build, so a CLI and the API it was
// installed from are one release, a test image from a dev commit included.
// /install.sh and /install.ps1 install it, with the site's address and the
// version written in.

//go:embed install/install.sh
var installSh string

//go:embed install/install.ps1
var installPS1 string

// CLIConfig is where the builds are and what the server is.
type CLIConfig struct {
	// Dir holds a build per agentapi.CLITargets and their SHA256SUMS
	// (config.CLIDir). A missing folder serves no CLI.
	Dir string
	// Version is the server's own, from its ldflags: "v0.1.0-alpha.12", or
	// "dev". The CLI was built with the same.
	Version string
	// SiteURL is the site's origin; the links of latest.json start with
	// it. Empty gives paths alone.
	SiteURL string
	Log     *slog.Logger
}

// CLI serves the builds of the framy CLI.
type CLI struct {
	version string
	// release: the version is a released one, whose files never change
	// under their URL; a development build's do.
	release bool
	files   map[string]cliFile
	latest  []byte
	// scripts are the installers by path, nil without SITE_URL.
	scripts map[string][]byte
}

type cliFile struct {
	path   string
	sha256 string
	size   int64
	mod    time.Time
}

// cliDownloadMax is the longest a build may take to download from the site:
// about 7 MB at the slowest speed worth waiting for.
const cliDownloadMax = 10 * time.Minute

// safeVersion is what may stand in a path of the site and in a script.
var safeVersion = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]{0,63}$`)

// scriptSite is a SITE_URL the installers may carry inside their quotes:
// https, or http for localhost, a host of lowercase letters, digits, dots
// and hyphens (an IDN as punycode), a port, and nothing else. A list of
// what is allowed, since PowerShell also ends a quote at the typographic
// quotes U+2018 to U+201B, which url.Parse lets through in a host.
var scriptSite = regexp.MustCompile(`^(https://[a-z0-9.-]+|http://(localhost|127\.0\.0\.1))(:[0-9]{1,5})?$`)

// sumsLine is a line of sha256sum's output; "*" marks binary mode.
var sumsLine = regexp.MustCompile(`^([0-9a-f]{64}) [ *]([^/\\]+)$`)

// NewCLI reads the builds in cfg.Dir and checks each against SHA256SUMS,
// once, at the start. A folder that is missing, or that does not hold a
// build for every target with its checksum, serves no CLI: an image that
// serves part of one, or files that differ from their checksums, is a
// broken build to fix, not one to install from.
func NewCLI(cfg CLIConfig) *CLI {
	log := cfg.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	c := &CLI{version: strings.TrimPrefix(cfg.Version, "v")}
	if c.version == "" {
		c.version = "dev"
	}
	c.release = agentapi.IsReleaseVersion(c.version)
	site := strings.TrimRight(cfg.SiteURL, "/")
	defer func() {
		var err error
		c.scripts, err = renderInstallers(site, c.version, c.release, c.files != nil)
		if err != nil {
			log.Warn("the installers are not served: "+agentapi.InstallShPath+" and "+agentapi.InstallPS1Path+" answer 503", "error", err)
		}
	}()
	files, release, err := loadCLI(cfg.Dir, c.version, site)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		log.Info("no builds of the framy CLI: /cli/latest.json answers 404", "dir", cfg.Dir)
		return c
	case err != nil:
		log.Error("the builds of the framy CLI are not served", "dir", cfg.Dir, "error", err)
		return c
	}
	latest, err := json.Marshal(release)
	if err != nil {
		log.Error("the builds of the framy CLI are not served", "error", err)
		return c
	}
	c.files, c.latest = files, latest
	log.Info("framy CLI served", "version", c.version, "files", len(release.Files))
	return c
}

func loadCLI(dir, version, site string) (map[string]cliFile, agentapi.CLIRelease, error) {
	var rel agentapi.CLIRelease
	if !safeVersion.MatchString(version) {
		return nil, rel, fmt.Errorf("the version %q cannot stand in a path", version)
	}
	// Only a missing folder is no CLI at all; anything missing in it is a
	// broken build.
	if _, err := os.Stat(dir); err != nil {
		return nil, rel, err
	}
	sums, err := readSums(filepath.Join(dir, agentapi.CLISums))
	if err != nil {
		return nil, rel, fmt.Errorf("%s: %v", agentapi.CLISums, err)
	}
	base := site + agentapi.CLIFilesPath + version + "/"
	files := map[string]cliFile{}
	rel = agentapi.CLIRelease{Version: version, Files: []agentapi.CLIFile{}, SumsURL: base + agentapi.CLISums}
	for _, t := range agentapi.CLITargets {
		name := agentapi.CLIFileName(t.OS, t.Arch)
		want, ok := sums[name]
		if !ok {
			return nil, rel, fmt.Errorf("%s lists no %s", agentapi.CLISums, name)
		}
		f, err := hashFile(filepath.Join(dir, name))
		if err != nil {
			return nil, rel, fmt.Errorf("%s: %v", name, err)
		}
		if f.sha256 != want {
			return nil, rel, fmt.Errorf("%s is %s, and %s says %s", name, f.sha256, agentapi.CLISums, want)
		}
		files[name] = f
		rel.Files = append(rel.Files, agentapi.CLIFile{OS: t.OS, Arch: t.Arch, Name: name, URL: base + name, SHA256: f.sha256, Bytes: f.size})
	}
	if len(sums) != len(agentapi.CLITargets) {
		return nil, rel, fmt.Errorf("%s lists %d files, not the %d of the targets", agentapi.CLISums, len(sums), len(agentapi.CLITargets))
	}
	f, err := hashFile(filepath.Join(dir, agentapi.CLISums))
	if err != nil {
		return nil, rel, fmt.Errorf("%s: %v", agentapi.CLISums, err)
	}
	files[agentapi.CLISums] = f
	return files, rel, nil
}

func readSums(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sums := map[string]string{}
	sc := bufio.NewScanner(io.LimitReader(f, 64<<10))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		m := sumsLine.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("%s has a line that is not a checksum: %q", agentapi.CLISums, line)
		}
		sums[m[2]] = m[1]
	}
	return sums, sc.Err()
}

func hashFile(path string) (cliFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return cliFile{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return cliFile{}, err
	}
	if !info.Mode().IsRegular() {
		return cliFile{}, fmt.Errorf("%s is not a file", filepath.Base(path))
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return cliFile{}, err
	}
	return cliFile{path: path, sha256: hex.EncodeToString(h.Sum(nil)), size: info.Size(), mod: info.ModTime()}, nil
}

// renderInstallers writes the site's address, the version, whether it is
// a release's (agentapi.IsReleaseVersion, the one definition both scripts
// take) and whether there are builds into the installers. Without
// SITE_URL there are none: a script that downloads from a guessed address
// would install from wherever the request said it came from. Both values
// stand inside the scripts' quotes, so both must match a list of what is
// allowed: the address scriptSite and the version safeVersion.
func renderInstallers(site, version string, release, builds bool) (map[string][]byte, error) {
	switch {
	case site == "":
		return nil, errors.New("SITE_URL is not set")
	case !scriptSite.MatchString(site):
		return nil, fmt.Errorf("SITE_URL %q is not https://<host>[:<port>] with a host of a-z, 0-9, dots and hyphens (or http://localhost)", site)
	case !safeVersion.MatchString(version):
		return nil, fmt.Errorf("the version %q cannot stand in a script", version)
	}
	r := strings.NewReplacer("@FRAMY_SITE@", site, "@FRAMY_VERSION@", version,
		"@FRAMY_RELEASE@", fmt.Sprint(release), "@FRAMY_BUILDS@", map[bool]string{true: "yes", false: "no"}[builds])
	return map[string][]byte{
		agentapi.InstallShPath:  []byte(r.Replace(installSh)),
		agentapi.InstallPS1Path: []byte(r.Replace(installPS1)),
	}, nil
}

// Mount registers the routes on s.
func (c *CLI) Mount(s *Server) {
	s.Handle("GET "+agentapi.InstallShPath, http.HandlerFunc(c.serveScript))
	s.Handle("GET "+agentapi.InstallPS1Path, http.HandlerFunc(c.serveScript))
	// latest.json and the files are one rate class: an install or an
	// update asks for both.
	s.Handle("GET "+agentapi.CLILatestPath, http.HandlerFunc(c.serveLatest), Limit(ClassCLI))
	// A build is the same for everyone, and a released one never changes
	// under its URL, so its headers let a cache keep it (PublicCache). Only
	// a Cache Rule makes Cloudflare do so for files without a known
	// extension (docs/releases.md, The CLI on the Release).
	s.Handle("GET "+agentapi.CLIFilesPath+"{version}/{name}", http.HandlerFunc(c.serveFile),
		Limit(ClassCLI), Deadlines(10*time.Second, cliDownloadMax), PublicCache())
}

// serveScript serves an installer as text, so a browser shows it to read
// before running.
func (c *CLI) serveScript(w http.ResponseWriter, r *http.Request) {
	body, ok := c.scripts[r.URL.Path]
	if !ok {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, "framy: this server has no SITE_URL an installer can carry, so it serves none\n")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", cacheNoCache)
	_, _ = w.Write(body)
}

func (c *CLI) serveLatest(w http.ResponseWriter, r *http.Request) {
	if c.files == nil {
		cliError(w, http.StatusNotFound, agentapi.ErrNoCLIBuild, "this server carries no builds of the framy CLI")
		return
	}
	// It changes with every deploy: asked again each time.
	w.Header().Set("Cache-Control", cacheNoCache)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(c.latest)
}

func (c *CLI) serveFile(w http.ResponseWriter, r *http.Request) {
	version, name := r.PathValue("version"), r.PathValue("name")
	if c.files == nil {
		cliError(w, http.StatusNotFound, agentapi.ErrNoCLIBuild, "this server carries no builds of the framy CLI")
		return
	}
	f, ok := c.files[name]
	if version != c.version || !ok {
		cliError(w, http.StatusNotFound, "not_found",
			fmt.Sprintf("this server serves the framy CLI %s only; %s lists its files", c.version, agentapi.CLILatestPath))
		return
	}
	file, err := os.Open(f.path)
	if err != nil {
		cliError(w, http.StatusNotFound, agentapi.ErrNoCLIBuild, "the build is gone from this server")
		return
	}
	defer file.Close()
	h := w.Header()
	if name == agentapi.CLISums {
		h.Set("Content-Type", "text/plain; charset=utf-8")
	} else {
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	}
	h.Set("ETag", `"`+f.sha256+`"`)
	if c.release {
		h.Set("Cache-Control", cacheImmutable)
	} else {
		h.Set("Cache-Control", cacheNoCache)
	}
	http.ServeContent(w, r, name, f.mod, file)
}

func cliError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "message": message})
}
