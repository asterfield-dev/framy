// SPDX-License-Identifier: Apache-2.0

//go:build browser

package web

import (
	"net/http"
	"testing"
)

// TestBrowserMoved opens the site under the address it had before: a browser
// goes on to the site's own, to the same page with its query and fragment.
// Under its own address, whatever a page names, it stays.
func TestBrowserMoved(t *testing.T) {
	functional(t)
	own := fakeAPI(t)
	before := fakeSiteWith(t, nil, nil, WithSite(own.URL))
	for _, path := range []string{"/", "/library?a=1#b", "/link?c=KXWP-RTMB", "/?model=bytedance%2Fseedance-2.6&x=%26"} {
		ctx := browser(t, before.URL+path, 1440, 900, false)
		// The page itself takes ?model= out of its address once it is read.
		got := js[map[string]any](t, ctx, `const n = performance.getEntriesByType("navigation")[0];
		return { origin: location.origin, came: n.name };`)
		if got["origin"] != own.URL || got["came"] != own.URL+path {
			t.Errorf("%s: %v, want %s", path, got, own.URL+path)
		}
		noErrors(t, ctx)
	}
}

// TestBrowserMovedMini opens the Mini App by a button that names the address
// from before, as messages already sent do: it stays there and works, since
// Telegram takes its methods from that origin alone.
func TestBrowserMovedMini(t *testing.T) {
	functional(t)
	own := fakeAPI(t)
	before := fakeSiteWith(t, func(srv *Server) {
		srv.HandleFunc("POST /auth/miniapp", func(w http.ResponseWriter, _ *http.Request) {
			writeTestJSON(w, http.StatusOK, map[string]any{"token": "test-token", "expires_in": 3600})
		})
		srv.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer test-token" {
				writeTestJSON(w, http.StatusUnauthorized, map[string]any{"error": "sign_in"})
				return
			}
			writeTestJSON(w, http.StatusOK, map[string]any{"user_id": 1, "name": "Ada", "language": "en", "currency": "USD"})
		})
	}, nil, WithSite(own.URL))
	ctx := miniBrowser(t, before.URL)
	got := js[map[string]any](t, ctx, pageHelpers+`
	await wait();
	return { origin: location.origin, mini: window.framy.mini, me: !!document.querySelector("#meBtn") };`)
	if got["origin"] != before.URL || got["mini"] != true || got["me"] != true {
		t.Errorf("the Mini App at the address from before: %v", got)
	}
	noErrors(t, ctx)
}
