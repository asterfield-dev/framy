// SPDX-License-Identifier: Apache-2.0
package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	catalogfiles "github.com/asterfield-dev/framy/catalog"
	"github.com/asterfield-dev/framy/internal/catalog"
)

// siteCatalog is the catalog the site's browser tests run on: GET
// /api/catalog in English over the OpenRouter fixture of internal/catalog
// and the overlay, as the store would give them back.
const siteCatalog = "../web/testdata/catalog.json"

// fixtureDay is the day the OpenRouter fixture was read.
var fixtureDay = time.Date(2026, 12, 1, 21, 0, 0, 0, time.UTC)

// FRAMY_WRITE_SITE_CATALOG=1 writes the site's test catalog again from the
// fixture and the overlay, after either changes:
//
//	FRAMY_WRITE_SITE_CATALOG=1 go test -run TestWriteTheSiteCatalog ./internal/api/
func TestWriteTheSiteCatalog(t *testing.T) {
	if os.Getenv("FRAMY_WRITE_SITE_CATALOG") != "1" {
		t.Skip("FRAMY_WRITE_SITE_CATALOG=1 writes it")
	}
	body := catalogBody(fixtureCatalog(t), "en", map[string]int{}, true, fixtureDay, fixtureDay)
	out, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(siteCatalog, append(out, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The site's tests offer the free models the server offers: a change of
// the free model reaches the browser tests, which otherwise test one the
// server no longer has.
func TestTheSiteCatalogHasTheFreeAllowance(t *testing.T) {
	raw, err := os.ReadFile(siteCatalog)
	if err != nil {
		t.Fatal(err)
	}
	var site struct {
		Free json.RawMessage `json:"free"`
	}
	if err := json.Unmarshal(raw, &site); err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(freeAllowanceJSON(fixtureCatalog(t), true, fixtureDay))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(site.Free, want) {
		t.Fatalf("the site's test catalog has another free allowance; write it again (TestWriteTheSiteCatalog)\nsite:   %s\nserver: %s", site.Free, want)
	}
}

// fixtureCatalog builds the catalog from the OpenRouter fixture and the
// overlay, and keeps what the store's Catalog returns: models and offers
// that are on and not hidden, featured first, then by kind, name and id.
// The voices are left out, as the site's catalog leaves them (#116).
func fixtureCatalog(t *testing.T) []catalog.Model {
	t.Helper()
	files, err := catalog.LoadFiles(catalogfiles.FS)
	if err != nil {
		t.Fatal(err)
	}
	src := &catalog.OpenRouterSource{Base: fixtureServer(t).URL + "/api/v1", Parallel: 4, Now: func() time.Time { return fixtureDay }}
	up, err := src.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []catalog.Model
	for _, m := range catalog.OfKinds(catalog.Build(up, files, fixtureDay).Models, catalog.Image, catalog.Video) {
		if m.Hidden != "" {
			continue
		}
		m.Offers = slices.DeleteFunc(slices.Clone(m.Offers), func(of catalog.Offer) bool { return of.Hidden != "" })
		if len(m.Offers) == 0 {
			continue
		}
		slices.SortFunc(m.Offers, func(a, b catalog.Offer) int { return strings.Compare(a.ID, b.ID) })
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b catalog.Model) int {
		if a.Featured != b.Featured {
			if a.Featured {
				return -1
			}
			return 1
		}
		return cmp.Or(strings.Compare(string(a.Kind), string(b.Kind)), strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	return out
}

// fixtureServer serves internal/catalog's OpenRouter fixture as OpenRouter
// would.
func fixtureServer(t *testing.T) *httptest.Server {
	t.Helper()
	const dir = "../catalog/testdata/openrouter"
	listing := map[string]string{
		"/api/v1/models":              "models.json",
		"/api/v1/images/models":       "images.json",
		"/api/v1/videos/models":       "videos.json",
		"/api/v1/audio/speech/models": "speech.json",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := listing[r.URL.Path]; ok {
			http.ServeFile(w, r, filepath.Join(dir, name))
			return
		}
		if rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/models/"); ok {
			id, _ := strings.CutSuffix(rest, "/endpoints")
			name := filepath.Join(dir, "model-endpoints", strings.NewReplacer("/", "_", ":", "_").Replace(id)+".json")
			if _, err := os.Stat(name); err != nil {
				http.NotFound(w, r)
				return
			}
			http.ServeFile(w, r, name)
			return
		}
		id, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/images/models/"), "/endpoints")
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(dir, "endpoints", strings.ReplaceAll(id, "/", "_")+".json"))
	}))
	t.Cleanup(srv.Close)
	return srv
}
