// SPDX-License-Identifier: Apache-2.0
package openrouter

import (
	"testing"
	"time"

	catalogfiles "github.com/asterfield-dev/framy/catalog"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// overlaidOffer is an offer of the catalog the sync builds: the fixtures
// with the embedded overlay, its pass-through settings included.
func overlaidOffer(t *testing.T, id string) catalog.Offer {
	t.Helper()
	files, err := catalog.LoadFiles(catalogfiles.FS)
	if err != nil {
		t.Fatal(err)
	}
	snap := catalog.Build(fixtureUpstream(t), files, time.Date(2026, 12, 1, 21, 0, 0, 0, time.UTC))
	for _, m := range snap.Models {
		for _, of := range m.Offers {
			if of.ID == id {
				return of
			}
		}
	}
	t.Fatalf("offer %s is not in the catalog", id)
	return catalog.Offer{}
}

// GPT Image 2.6's complexity and K3 Edit's thinking_mode go among the
// route's own options, by default as nobody chose them and as chosen
// otherwise, and never as fields of the request.
func TestAPassthroughGoesAmongTheRouteOptions(t *testing.T) {
	for _, tc := range []struct {
		offer, route, name string
		chosen, want       any
	}{
		{"openrouter:openai/gpt-image-2.6-sunburst", "openai", "complexity", nil, "high"},
		{"openrouter:openai/gpt-image-2.6-flare", "openai", "complexity", "low", "low"},
		{"openrouter:krea/k3-edit", "krea", "thinking_mode", nil, "fast"},
		{"openrouter:krea/k3-edit", "krea", "thinking_mode", "high", "high"},
	} {
		of := overlaidOffer(t, tc.offer)
		settings := map[string]any{}
		if tc.chosen != nil {
			settings[tc.name] = tc.chosen
		}
		catalog.Fill(of, settings, 0)
		var inputs []jobs.Input
		if of.ProviderModelID == "krea/k3-edit" {
			inputs = []jobs.Input{{ContentType: "image/jpeg", URL: "https://r2.example/in/1.jpg"}}
		}
		body, err := imageRequest(jobs.Job{OfferID: of.ID, Offer: of, Prompt: "a fox in the snow", Settings: stored(t, settings), Inputs: inputs, UserID: 1001})
		if err != nil {
			t.Errorf("%s with %s %v: %v", tc.offer, tc.name, tc.chosen, err)
			continue
		}
		if _, top := body[tc.name]; top {
			t.Errorf("%s: %s went as a field of the request: %v", tc.offer, tc.name, body)
		}
		prefs, _ := body["provider"].(map[string]any)
		options, _ := prefs["options"].(map[string]map[string]any)
		if got := options[tc.route][tc.name]; got != tc.want {
			t.Errorf("%s: options %v, want %s.%s %v", tc.offer, prefs["options"], tc.route, tc.name, tc.want)
		}
		if _, only := prefs["only"]; only {
			t.Errorf("%s: provider %v; the one route takes it, so none is left out", tc.offer, prefs)
		}
	}
}
