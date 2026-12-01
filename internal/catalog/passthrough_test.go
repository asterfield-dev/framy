// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"fmt"
	"testing"
)

// A route's own option the composer draws gets a default like any other
// setting: GPT Image 2.6's complexity on OpenRouter starts on high, as on
// the direct port, and K3 Edit's thinking_mode, its effort, on fast.
func TestADrawnPassthroughHasADefault(t *testing.T) {
	snap := Build(fixtureUpstream(t), embeddedFiles(t), fixtureDay)
	offerOf := func(model, id string) Offer {
		t.Helper()
		for _, of := range modelByID(t, snap, model).Offers {
			if of.ID == id {
				return of
			}
		}
		t.Fatalf("%s has no offer %s", model, id)
		return Offer{}
	}
	for _, tc := range []struct {
		model, offer, name, values, want string
		passthrough                      bool
	}{
		{"openai/gpt-image-2.6-sunburst", "openrouter:openai/gpt-image-2.6-sunburst", "complexity", "[low medium high]", "high", true},
		{"openai/gpt-image-2.6-flare", "openrouter:openai/gpt-image-2.6-flare", "complexity", "[low medium high]", "high", true},
		{"openai/gpt-image-2.6-sunburst", "openai:gpt-image-2.6-sunburst", "complexity", "[low medium high]", "high", false},
		{"krea/k3-edit", "openrouter:krea/k3-edit", "thinking_mode", "[fast high]", "fast", true},
	} {
		of := offerOf(tc.model, tc.offer)
		p, ok := of.Params[tc.name]
		if !ok || p.Passthrough != tc.passthrough || fmt.Sprint(p.Values) != tc.values {
			t.Errorf("%s %s = %+v (listed %v), want %s, pass-through %v", tc.offer, tc.name, p, ok, tc.values, tc.passthrough)
			continue
		}
		if got := Defaults(of, 0)[tc.name]; got != tc.want {
			t.Errorf("%s %s starts on %v, want %s", tc.offer, tc.name, got, tc.want)
		}
		for _, r := range of.Routes {
			if r.Provider != "" && r.Params[tc.name].Type != Enum {
				t.Errorf("%s: route %s lacks %s, so the default would narrow the routes", tc.offer, r.Provider, tc.name)
			}
		}
	}
	// 2.5 and 2 take no complexity on OpenRouter, so they get none.
	for _, id := range []string{"openai/gpt-image-2.5-sunburst", "openai/gpt-image-2"} {
		for _, of := range modelByID(t, snap, id).Offers {
			if _, ok := Defaults(of, 0)["complexity"]; ok && of.Provider != OpenAI {
				t.Errorf("%s has a complexity default", of.ID)
			}
		}
	}
	if e := modelByID(t, snap, "krea/k3-edit").Traits.Effort; e == nil || e.Parameter != "thinking_mode" || fmt.Sprint(e.Values) != "[fast high]" {
		t.Errorf("k3 edit effort = %+v, want thinking_mode fast and high", e)
	}
}
