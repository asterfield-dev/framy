// SPDX-License-Identifier: Apache-2.0
package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/config"
	"github.com/asterfield-dev/framy/internal/web"
)

func TestFalCallbacksFollowTheConfig(t *testing.T) {
	if cb := falCallbacks(config.Hooks{}); cb.Enabled() {
		t.Error("callbacks are on with nothing configured")
	}
	if cb := falCallbacks(config.Hooks{PublicURL: "https://framy.example"}); cb.Enabled() {
		t.Error("callbacks are on with no path secret")
	}
	cb := falCallbacks(hooksOn)
	if !cb.Enabled() || !strings.HasPrefix(cb.URL(7), "https://framy.example/hooks/fal/7/") {
		t.Errorf("callbacks %+v, url %s", cb, cb.URL(7))
	}
}

// fal's MAC and OpenRouter's share the path secret but not the domain: the
// path of one provider's job is never the path of the other's.
func TestFalAndOpenRouterPathsDiffer(t *testing.T) {
	if falCallbacks(hooksOn).MAC(7) == openRouterCallbacks(hooksOn).MAC(7) {
		t.Error("fal and OpenRouter make the same MAC of a job")
	}
	if falCallbacks(hooksOn).Valid(7, openRouterCallbacks(hooksOn).MAC(7)) {
		t.Error("an OpenRouter path is taken by the fal hook")
	}
}

func falHookServer(t *testing.T, cfg config.Hooks) (*web.Server, *bytes.Buffer) {
	t.Helper()
	site, err := web.New(web.Config{})
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	// The route needs the database and fal's keys only after the path is
	// right and the body read; a request that stops before that never
	// reaches the nil pool and queue or the network.
	mountFalHook(site, cfg, nil, nil, slog.New(slog.NewTextHandler(logs, nil)))
	return site, logs
}

func TestTheFalHookIsOnlyMountedWhenCallbacksAre(t *testing.T) {
	site, logs := falHookServer(t, config.Hooks{})
	rec := httptest.NewRecorder()
	site.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/hooks/fal/7/x", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("status %d with callbacks off", rec.Code)
	}
	if !strings.Contains(logs.String(), "fal.ai callbacks are off") {
		t.Errorf("nothing said that callbacks are off:\n%s", logs)
	}
	// fal's own signature checks every delivery: no secret of framy's is
	// needed, so nothing warns when the hook is on.
	if _, quiet := falHookServer(t, hooksOn); quiet.Len() != 0 {
		t.Errorf("logs with callbacks on:\n%s", quiet)
	}
}

// The hook takes a POST from another site, refuses a path that is not the
// job's, and reads at most 64 KiB.
func TestTheFalHookTakesACrossSitePostAndChecksThePath(t *testing.T) {
	site, _ := falHookServer(t, hooksOn)
	mac := falCallbacks(hooksOn).MAC(7)

	post := func(path string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		req.Header.Set("Origin", "https://evil.example")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		rec := httptest.NewRecorder()
		site.ServeHTTP(rec, req)
		return rec
	}

	rec := post("/hooks/fal/7/"+strings.Repeat("A", 43), []byte("{}"))
	if rec.Code != http.StatusNotFound {
		t.Errorf("a wrong mac: status %d: the cross-site check must not stand in front of the hook", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("Cache-Control %q", cc)
	}
	if rec := post("/hooks/fal/7/"+openRouterCallbacks(hooksOn).MAC(7), []byte("{}")); rec.Code != http.StatusNotFound {
		t.Errorf("OpenRouter's mac of the job: status %d", rec.Code)
	}
	rec = post("/hooks/fal/7/"+mac, bytes.Repeat([]byte("x"), 64<<10+1))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("a body above 64 KiB: status %d", rec.Code)
	}

	get := httptest.NewRecorder()
	site.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/hooks/fal/7/"+mac, nil))
	if get.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: status %d", get.Code)
	}
}

// Both hooks live on one server without a clash of routes.
func TestBothHooksMountTogether(t *testing.T) {
	site, err := web.New(web.Config{})
	if err != nil {
		t.Fatal(err)
	}
	discard := slog.New(slog.DiscardHandler)
	mountOpenRouterHook(site, hooksOn, nil, nil, discard)
	mountFalHook(site, hooksOn, nil, nil, discard)
	for _, path := range []string{"/hooks/or/7/x", "/hooks/fal/7/x"} {
		rec := httptest.NewRecorder()
		site.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d", path, rec.Code)
		}
	}
}
