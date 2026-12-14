// SPDX-License-Identifier: Apache-2.0
package openrouter

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// The catalog's own fixtures: OpenRouter's listings of 1 December 2026.
const catalogFixtures = "../../catalog/testdata/openrouter"

// fixtureOffers builds the catalog from the fixtures, the way the sync does.
func fixtureOffers(t *testing.T) []catalog.Offer {
	t.Helper()
	return fixtureUpstream(t).Offers
}

// fixtureUpstream is OpenRouter's listings as the sync reads them, before
// the overlay.
func fixtureUpstream(t *testing.T) catalog.Upstream {
	t.Helper()
	listing := map[string]string{
		"/api/v1/models":              "models.json",
		"/api/v1/images/models":       "images.json",
		"/api/v1/videos/models":       "videos.json",
		"/api/v1/audio/speech/models": "speech.json",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := listing[r.URL.Path]; ok {
			http.ServeFile(w, r, filepath.Join(catalogFixtures, name))
			return
		}
		id, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/images/models/"), "/endpoints")
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(catalogFixtures, "endpoints", strings.ReplaceAll(id, "/", "_")+".json"))
	}))
	t.Cleanup(srv.Close)
	up, err := (&catalog.OpenRouterSource{Base: srv.URL + "/api/v1", HTTP: srv.Client(), Parallel: 4}).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return up
}

func offerNamed(t *testing.T, offers []catalog.Offer, id string) catalog.Offer {
	t.Helper()
	for _, of := range offers {
		if of.ID == id {
			return of
		}
	}
	t.Fatalf("offer %s is not in the fixtures", id)
	return catalog.Offer{}
}

// stored is what a job's settings are after the database: JSON, so numbers are
// float64 and lists are []any.
func stored(t *testing.T, settings map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Without frame_images a photo goes as a reference, and OpenRouter prices a
// reference apart: HeyGen's 768p is $0.036 a second as a start frame and $0.10
// with references.
func TestAPhotoWithoutAFrameTypeIsAReference(t *testing.T) {
	offers := fixtureOffers(t)
	of := offerNamed(t, offers, catalog.OfferID(catalog.OpenRouter, "heygen/heygen-video-1"))
	photo := jobs.Input{ContentType: "image/jpeg", URL: "https://files.example/photo.jpg"}
	j := jobs.Job{
		ID: 7, Kind: catalog.Video, Prompt: "x", Offer: of, Inputs: []jobs.Input{photo},
		Settings: stored(t, map[string]any{"duration": 5, "resolution": "768p"}),
	}
	body, err := videoRequest(j, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := body["input_references"]; !ok {
		t.Errorf("body %v", body)
	}
	if _, ok := body["frame_images"]; ok {
		t.Errorf("body %v", body)
	}
}
