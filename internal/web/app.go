// SPDX-License-Identifier: Apache-2.0

package web

//go:generate go run ./build

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
)

// dist is what go generate makes from app/: the page and its assets, each
// asset named by its content.
//
//go:embed all:dist
var dist embed.FS

// App is framy's site and Mini App: the page at / and its files under
// /assets/. The page carries its skeleton style and boot script inline, so
// its first paint needs no other request; their hashes go into the CSP.
type App struct {
	page   []byte
	etag   string
	csp    map[string][]string
	assets map[string]asset
	// site is SITE_URL, the address the page, /agents and /llms.txt give for
	// the site itself; empty when none is configured.
	site string
	// account is the address of the Asterfield account; empty while the site
	// signs in with Telegram Login.
	account string
	// agents is the page /agents (agents.go), a template filled in per
	// request.
	agents *template.Template
}

// AppOption changes how NewApp makes the App.
type AppOption func(*App)

// WithSite gives the site's public origin (config.Config.SiteURL, which has
// no trailing slash): the page carries it for the prompt of Give to your
// agent, and /agents and /llms.txt write it into the commands they show.
func WithSite(origin string) AppOption {
	return func(a *App) { a.site = strings.TrimRight(origin, "/") }
}

// WithAccount says the site signs people in through the Asterfield account
// at this address (config.Asterfield.Issuer): the page then names no Telegram
// on its sign-in button and links to the account from the settings.
func WithAccount(issuer string) AppOption {
	return func(a *App) { a.account = issuer }
}

type asset struct {
	body  []byte
	ctype string
}

// assetTypes are the types of the files the generator writes. A file of
// another kind is a mistake in the generator and fails NewApp.
var assetTypes = map[string]string{
	".js":    "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".woff2": "font/woff2",
}

// inline finds the bodies of the page's inline <style> and <script> blocks;
// a script with a src is loaded, not inline.
var inline = regexp.MustCompile(`(?s)<(style|script)>(.*?)</(?:style|script)>`)

// NewApp reads the generated page and assets.
func NewApp(opts ...AppOption) (*App, error) {
	page, err := dist.ReadFile("dist/index.html")
	if err != nil {
		return nil, errors.New("web: no dist/index.html; run go generate ./internal/web")
	}
	a := &App{csp: map[string][]string{}, assets: map[string]asset{}}
	for _, o := range opts {
		o(a)
	}
	// The page tells the script the site's address (src/agent.js reads it).
	page = bytes.Replace(page, []byte("{{site}}"), []byte(html.EscapeString(a.site)), 1)
	// And where people sign in, when it is not Telegram Login (src/account.js).
	page = bytes.Replace(page, []byte("{{account}}"), []byte(html.EscapeString(a.account)), 1)
	a.page = page
	agents, err := dist.ReadFile("dist/agents.html")
	if err != nil {
		return nil, errors.New("web: no dist/agents.html; run go generate ./internal/web")
	}
	if a.agents, err = template.New("agents").Funcs(agentsFuncs).Parse(string(agents)); err != nil {
		return nil, fmt.Errorf("web: dist/agents.html: %w", err)
	}
	for _, m := range inline.FindAllSubmatch(page, -1) {
		dir := "style-src"
		if string(m[1]) == "script" {
			dir = "script-src"
		}
		a.csp[dir] = append(a.csp[dir], InlineHash(string(m[2])))
	}
	if len(a.csp["style-src"]) == 0 || len(a.csp["script-src"]) == 0 {
		return nil, errors.New("web: dist/index.html has no inline skeleton or boot script")
	}
	sum := sha256.Sum256(page)
	a.etag = `"` + hex.EncodeToString(sum[:8]) + `"`

	err = fs.WalkDir(dist, "dist/assets", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		ct := assetTypes[path.Ext(p)]
		if ct == "" {
			return fmt.Errorf("web: %s has no known type", p)
		}
		body, err := dist.ReadFile(p)
		if err != nil {
			return err
		}
		a.assets[path.Base(p)] = asset{body: body, ctype: ct}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Every asset the pages name must be there.
	for _, p := range [][]byte{page, agents} {
		for _, ref := range regexp.MustCompile(`/assets/([^"']+)`).FindAllSubmatch(p, -1) {
			if _, ok := a.assets[string(ref[1])]; !ok {
				return nil, fmt.Errorf("web: a page names /assets/%s, which was not generated", ref[1])
			}
		}
	}
	return a, nil
}

// CSP is the sources the page needs beyond the policy's own: the hashes of
// its inline blocks. Pass it as Config.CSPExtra.
func (a *App) CSP() map[string][]string {
	out := make(map[string][]string, len(a.csp))
	for k, v := range a.csp {
		out[k] = append([]string(nil), v...)
	}
	return out
}

// Mount registers the page and the assets on the server. The page answers
// at the addresses of its views too: the library, one run of it at
// /r/<job id>, which the page opens for whoever owns that job, and /link,
// where a person confirms the code `framy login` shows (docs/agents.md,
// Sign-in). The code is in the query (?c=KXWP-RTMB), which the page reads
// itself: the server never looks at it.
func (a *App) Mount(s *Server) {
	s.Handle("GET /{$}", http.HandlerFunc(a.servePage))
	s.Handle("GET /library", http.HandlerFunc(a.servePage))
	s.Handle("GET /link", http.HandlerFunc(a.servePage))
	s.Handle("GET /r/{id}", http.HandlerFunc(a.serveRun))
	s.Handle("GET /assets/", http.HandlerFunc(a.serveAsset))
	// For people who set an agent up, and for the agents (agents.go).
	s.Handle("GET /agents", http.HandlerFunc(a.serveAgents))
	s.Handle("GET /llms.txt", http.HandlerFunc(a.serveLLMs))
}

// serveRun answers the page for /r/<id> when the id is a job's number, and a
// 404 for anything else.
func (a *App) serveRun(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" || len(id) > 18 || strings.TrimLeft(id, "0123456789") != "" || id[0] == '0' {
		http.NotFound(w, r)
		return
	}
	a.servePage(w, r)
}

// servePage answers the page. The cache rules make it no-cache, so a browser
// asks again every time and gets a 304 while the page has not changed.
func (a *App) servePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("ETag", a.etag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(a.page))
}

// serveAsset answers one file by its hashed name; anything else is a 404
// (no listing of /assets/).
func (a *App) serveAsset(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/assets/")
	f, ok := a.assets[name]
	if !ok || strings.Contains(name, "/") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", f.ctype)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.body))
}
