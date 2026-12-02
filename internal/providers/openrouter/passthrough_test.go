// SPDX-License-Identifier: Apache-2.0
package openrouter

import (
	"fmt"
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
// route's own options, never as fields of the request, and only when they
// differ from what the provider does without them (Param.Default). At that
// value, filled in or chosen, nothing is sent, so a run at the defaults
// goes as it did before framy drew the setting.
func TestAPassthroughGoesAmongTheRouteOptions(t *testing.T) {
	for _, tc := range []struct {
		offer, route, name string
		chosen, want       any // want nil: not sent
	}{
		{"openrouter:openai/gpt-image-2.6-sunburst", "openai", "complexity", nil, nil},
		{"openrouter:openai/gpt-image-2.6-sunburst", "openai", "complexity", "high", nil},
		{"openrouter:openai/gpt-image-2.6-flare", "openai", "complexity", "low", "low"},
		{"openrouter:openai/gpt-image-2.6-flare", "openai", "complexity", "medium", "medium"},
		{"openrouter:krea/k3-edit", "krea", "thinking_mode", nil, nil},
		{"openrouter:krea/k3-edit", "krea", "thinking_mode", "fast", nil},
		{"openrouter:krea/k3-edit", "krea", "thinking_mode", "high", "high"},
	} {
		of := overlaidOffer(t, tc.offer)
		settings := map[string]any{}
		if tc.chosen != nil {
			settings[tc.name] = tc.chosen
		}
		catalog.Fill(of, settings, 0)
		if settings[tc.name] == nil {
			t.Errorf("%s: Fill gave %s no value", tc.offer, tc.name)
		}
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
		options, sent := prefs["options"].(map[string]map[string]any)
		switch {
		case tc.want == nil && sent:
			t.Errorf("%s with %s %v: options %v; the provider's default is not sent", tc.offer, tc.name, tc.chosen, options)
		case tc.want != nil && options[tc.route][tc.name] != tc.want:
			t.Errorf("%s: options %v, want %s.%s %v", tc.offer, prefs["options"], tc.route, tc.name, tc.want)
		}
		if _, only := prefs["only"]; only {
			t.Errorf("%s: provider %v; the one route takes it, so none is left out", tc.offer, prefs)
		}
	}
}

// A pass-through at the provider's default is dropped before the routes are
// chosen: it leaves every route open, while another value goes only to the
// routes that take it.
func TestAPassthroughAtItsDefaultLeavesEveryRoute(t *testing.T) {
	p := catalog.Param{Type: catalog.Enum, Values: []any{"low", "medium", "high"}, Default: "high", Passthrough: true}
	of := catalog.Offer{
		ID: "openrouter:test/image", ModelID: "test/image", Provider: catalog.OpenRouter, ProviderModelID: "test/image", Kind: catalog.Image,
		Params: map[string]catalog.Param{"complexity": p},
		Routes: []catalog.Route{
			{Provider: "plans", Params: map[string]catalog.Param{"complexity": p}},
			{Provider: "plain", Params: map[string]catalog.Param{}},
		},
	}
	for _, tc := range []struct {
		chosen string
		only   string
		sent   bool
	}{
		{"high", "", false},
		{"low", "[plans]", true},
	} {
		body, err := imageRequest(jobs.Job{OfferID: of.ID, Offer: of, Prompt: "a fox in the snow", Settings: map[string]any{"complexity": tc.chosen}, UserID: 1001})
		if err != nil {
			t.Fatalf("complexity %s: %v", tc.chosen, err)
		}
		prefs := body["provider"].(map[string]any)
		only := ""
		if o, ok := prefs["only"]; ok {
			only = fmt.Sprint(o)
		}
		_, sent := prefs["options"]
		if only != tc.only || sent != tc.sent {
			t.Errorf("complexity %s: provider %v, want only %q and options sent %v", tc.chosen, prefs, tc.only, tc.sent)
		}
	}
}
