// SPDX-License-Identifier: Apache-2.0

package web

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/i18n"
)

// appSite is a Server with only the generated app on it.
func appSite(t *testing.T) (*site, *App) {
	t.Helper()
	app, err := NewApp()
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Config{R2Endpoint: testR2, CSPExtra: app.CSP()})
	if err != nil {
		t.Fatal(err)
	}
	app.Mount(srv)
	return &site{Server: srv}, app
}

// TestAppSaysTheAccount checks that the page carries the address of the
// Asterfield account when the site signs in there, and an empty one when it
// does not: the same page either way.
func TestAppSaysTheAccount(t *testing.T) {
	for _, c := range []struct {
		opts []AppOption
		want string
	}{
		{nil, `<meta name="framy-account" content="">`},
		{[]AppOption{WithAccount("")}, `<meta name="framy-account" content="">`},
		{[]AppOption{WithAccount("https://account.test")}, `<meta name="framy-account" content="https://account.test">`},
	} {
		app, err := NewApp(c.opts...)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(app.page), c.want); n != 1 || strings.Contains(string(app.page), "{{") {
			t.Errorf("%s is in the page %d times", c.want, n)
		}
	}
}

func TestAppPage(t *testing.T) {
	s, app := appSite(t)
	rr := s.get(t, "/")
	body := rr.Body.String()
	if rr.Code != 200 || rr.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("status %d, type %q", rr.Code, rr.Header().Get("Content-Type"))
	}
	csp := rr.Header().Get("Content-Security-Policy")
	// The inline skeleton and boot script run because their hashes are in
	// the policy, and only those: no 'unsafe-inline', no nonce.
	for dir, hashes := range app.CSP() {
		if len(hashes) != 1 {
			t.Errorf("%s has %d inline blocks", dir, len(hashes))
		}
		for _, h := range hashes {
			if !strings.Contains(csp, dir+" 'self'") || !strings.Contains(csp, h) {
				t.Errorf("csp %q lacks %s %s", csp, dir, h)
			}
		}
	}
	if strings.Contains(csp, "unsafe") || strings.Contains(csp, "nonce") {
		t.Errorf("csp %q", csp)
	}
	// Nothing from outside but Telegram's script, which only the Mini App loads.
	for _, m := range regexp.MustCompile(`https?://[^"' )]+`).FindAllString(body, -1) {
		if m != "https://telegram.org/js/telegram-web-app.js" {
			t.Errorf("the page names %s", m)
		}
	}
	etag := rr.Header().Get("ETag")
	if etag == "" || rr.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("etag %q, cache %q", etag, rr.Header().Get("Cache-Control"))
	}
	rr = s.do(t, req{target: "/", header: map[string]string{"If-None-Match": etag}})
	if rr.Code != http.StatusNotModified || rr.Body.Len() != 0 {
		t.Errorf("revalidation: status %d, %d bytes", rr.Code, rr.Body.Len())
	}
	rr = s.do(t, req{method: http.MethodHead, target: "/"})
	if rr.Code != 200 || rr.Body.Len() != 0 || rr.Header().Get("Content-Security-Policy") != csp {
		t.Errorf("HEAD: status %d, headers %v", rr.Code, rr.Header())
	}
}

// The library and a run of it are the same page; an address that is not a
// job's number is not.
func TestAppViews(t *testing.T) {
	s, _ := appSite(t)
	page := s.get(t, "/").Body.String()
	// /link is the page too, with the code of the device in its query, which the page reads itself.
	for _, p := range []string{"/library", "/r/1", "/r/42", "/link", "/link?c=KXWP-RTMB"} {
		if rr := s.get(t, p); rr.Code != 200 || rr.Body.String() != page {
			t.Errorf("%s: status %d", p, rr.Code)
		}
	}
	for _, p := range []string{"/r/", "/r/abc", "/r/0", "/r/01", "/r/-1", "/r/1x", "/r/1234567890123456789", "/library/x", "/link/KXWP-RTMB"} {
		if rr := s.get(t, p); rr.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", p, rr.Code)
		}
	}
}

func TestAppAssets(t *testing.T) {
	s, app := appSite(t)
	page := s.get(t, "/").Body.String()
	refs := regexp.MustCompile(`/assets/[^"']+`).FindAllString(page, -1)
	if len(refs) < 2 {
		t.Fatalf("the page names %v", refs)
	}
	types := map[string]string{".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".json": "application/json", ".svg": "image/svg+xml", ".png": "image/png"}
	for _, ref := range refs {
		rr := s.get(t, ref)
		ext := ref[strings.LastIndex(ref, "."):]
		if rr.Code != 200 || rr.Header().Get("Cache-Control") != cacheImmutable || rr.Header().Get("Content-Type") != types[ext] {
			t.Errorf("%s: status %d, cache %q, type %q", ref, rr.Code, rr.Header().Get("Cache-Control"), rr.Header().Get("Content-Type"))
		}
	}
	// Every file of dist is named by its content, so all of them are cached for a year.
	for name, a := range app.assets {
		if !hashedName.MatchString(name) {
			t.Errorf("%s has no hash in its name", name)
		}
		rr := s.get(t, "/assets/"+name)
		if rr.Code != 200 || rr.Header().Get("Content-Type") != a.ctype || rr.Header().Get("Cache-Control") != cacheImmutable {
			t.Errorf("%s: status %d, type %q, cache %q", name, rr.Code, rr.Header().Get("Content-Type"), rr.Header().Get("Cache-Control"))
		}
	}
	for _, p := range []string{"/assets/", "/assets/missing.3f9a1c2b4d5e.js", "/assets/app.js", "/assets/../index.html"} {
		if rr := s.get(t, p); rr.Code == 200 {
			t.Errorf("%s: status %d", p, rr.Code)
		}
	}
	// Every language has its lines.
	n := 0
	for name := range app.assets {
		if strings.HasPrefix(name, "texts-") {
			n++
		}
	}
	if n != 16 {
		t.Errorf("%d languages of texts", n)
	}
}

// TestAppLinesGetTheirValues checks each t("key", {…}) of the app against
// its English line: every value it passes fills a {placeholder} of the line,
// and every placeholder gets a value, so nobody reads "{n}" on the page.
// A call with values held in a variable is not checked.
func TestAppLinesGetTheirValues(t *testing.T) {
	call := regexp.MustCompile(`\bt\("([a-z0-9_.]+)"(?:\s*,\s*\{([^{}]*)\})?\s*\)`)
	holes := regexp.MustCompile(`\{(\w+)\}`)
	files, err := filepath.Glob("app/src/*.js")
	if err != nil || len(files) == 0 {
		t.Fatalf("no app sources: %v", err)
	}
	checked := 0
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range call.FindAllStringSubmatch(string(src), -1) {
			key := "web." + m[1]
			if !i18n.Has(key) {
				continue // TestEveryKeyTheCodeNamesExists covers the names
			}
			passed, ok := valueNames(m[2])
			if !ok {
				continue
			}
			want := map[string]bool{}
			for _, h := range holes.FindAllStringSubmatch(i18n.T("en", key), -1) {
				want[h[1]] = true
			}
			for k := range passed {
				if !want[k] {
					t.Errorf("%s: %s gets {%s}, which its line does not have", path, m[1], k)
				}
			}
			for k := range want {
				if !passed[k] {
					t.Errorf("%s: %s leaves {%s} unfilled", path, m[1], k)
				}
			}
			checked++
		}
	}
	if checked < 100 {
		t.Errorf("only %d calls checked", checked)
	}
}

// valueNames reads the names of an object literal's values, as in
// `n: fmtNum(x), at`; false when a spread makes them unknown.
func valueNames(obj string) (map[string]bool, bool) {
	out := map[string]bool{}
	depth, start := 0, 0
	parts := []string{}
	for i, r := range obj {
		switch r {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, obj[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, obj[start:])
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if strings.HasPrefix(p, "...") {
			return nil, false
		}
		name, _, _ := strings.Cut(p, ":")
		out[strings.Trim(strings.TrimSpace(name), `"'`)] = true
	}
	return out, true
}

// TestTakesSayWhatFramesSay checks the lines of a voice's takes against the
// frames' they stand for (frt in state.js picks one by the kind): every
// web.take.<k> has its web.fr.<k> with the same {placeholders} in every
// language, and every frt("<k>", {…}) names a line both have, with the
// values its English line asks for.
func TestTakesSayWhatFramesSay(t *testing.T) {
	holes := regexp.MustCompile(`\{(\w+)\}`)
	names := func(s string) string {
		var out []string
		for _, h := range holes.FindAllStringSubmatch(s, -1) {
			out = append(out, h[1])
		}
		return strings.Join(out, ",")
	}
	takes := 0
	for _, key := range i18n.Keys() {
		k, ok := strings.CutPrefix(key, "web.take.")
		if !ok {
			continue
		}
		takes++
		if !i18n.Has("web.fr." + k) {
			t.Errorf("web.take.%s stands for no web.fr.%s", k, k)
			continue
		}
		for _, lang := range i18n.Codes() {
			if a, b := names(i18n.T(lang, "web.fr."+k)), names(i18n.T(lang, key)); a != b {
				t.Errorf("%s: web.take.%s fills {%s}, web.fr.%s {%s}", lang, k, b, k, a)
			}
		}
	}
	if takes == 0 {
		t.Fatal("no web.take.* lines")
	}
	call := regexp.MustCompile(`\bfrt\("([a-z0-9_]+)"(?:\s*,\s*\{([^{}]*)\})?`)
	files, err := filepath.Glob("app/src/*.js")
	if err != nil || len(files) == 0 {
		t.Fatalf("no app sources: %v", err)
	}
	calls := 0
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range call.FindAllStringSubmatch(string(src), -1) {
			calls++
			for _, key := range []string{"web.fr." + m[1], "web.take." + m[1]} {
				if !i18n.Has(key) {
					t.Errorf("%s: frt(%q) has no %s", path, m[1], key)
				}
			}
			passed, ok := valueNames(m[2])
			if !ok {
				continue
			}
			for _, h := range holes.FindAllStringSubmatch(i18n.T("en", "web.take."+m[1]), -1) {
				if !passed[h[1]] {
					t.Errorf("%s: frt(%q) leaves {%s} unfilled", path, m[1], h[1])
				}
			}
			for k := range passed {
				if !strings.Contains(i18n.T("en", "web.take."+m[1]), "{"+k+"}") {
					t.Errorf("%s: frt(%q) gets {%s}, which its line does not have", path, m[1], k)
				}
			}
		}
	}
	if calls < 20 {
		t.Errorf("only %d calls of frt found", calls)
	}
}
