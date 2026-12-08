// SPDX-License-Identifier: Apache-2.0
package fal

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/catalog/catalogtest"
)

// TestEveryRunOfACardIsSent verifies that every field value, role and pair
// of values offered on a fal.ai model card resolves to a request this
// adapter accepts and builds, and that every offer of catalog/fal.yaml has
// its row in the table and every row its offer.
func TestEveryRunOfACardIsSent(t *testing.T) {
	snap, files := catalogtest.Built(t)
	v, models := files.Vocabulary, catalogtest.Shown(snap.Models)
	runs := 0
	seen := map[string]bool{}
	for _, m := range models {
		for _, of := range m.Offers {
			if of.Provider != catalog.Fal {
				continue
			}
			seen[of.ProviderModelID] = true
			if _, ok := specs[of.ProviderModelID]; !ok {
				t.Errorf("%s has no row in the table", of.ID)
				continue
			}
			one := catalogtest.Runs(v, m, of)
			for n, c := range append(one, catalogtest.Pairs(v, m, of)...) {
				if n >= len(one) && strings.HasPrefix(c.Name, "voice=") && strings.Contains(c.Name, " language=") {
					// Seed-TTS has 518 voices in 119 languages; each value goes
					// on its own above, and nothing here ties one to the other.
					continue
				}
				r, err := v.Resolve(models, m, of, c.Run)
				var fe *catalog.FieldError
				switch {
				case err != nil && errors.As(err, &fe) && fe.Field == "fast" && fe.Code == catalog.CodeUnsupportedField:
					// A model whose fast twin fal does not carry.
					continue
				case err != nil && n >= len(one) && errors.As(err, &fe):
					continue
				case err != nil:
					t.Errorf("%s, %s: %v", of.ID, c.Name, err)
					continue
				}
				for i := range r.Jobs {
					j := catalogtest.Job(r, c.Run, i)
					got, err := requestFor(j)
					if err != nil && n >= len(one) && refusedPair(of.ProviderModelID, j.Settings) {
						continue
					}
					if err != nil {
						t.Errorf("%s, %s: %v", of.ID, c.Name, err)
						continue
					}
					for _, p := range schemaProblems(t, got) {
						t.Errorf("%s, %s: %s", of.ID, c.Name, p)
					}
				}
				runs++
			}
		}
	}
	if len(seen) == 0 {
		t.Skip("catalog/fal.yaml lists no offer yet")
	}
	for id := range specs {
		if !seen[id] {
			t.Errorf("the table has %s, which no shown offer of catalog/fal.yaml names", id)
		}
	}
	if runs < 66 {
		t.Fatalf("only %d runs", runs)
	}
}

// refusedPair: a pair of values a card cannot rule out and fal refuses,
// which the adapter refuses before anything is sent (TestRunsFalWouldRefuseAreRefusedFirst).
func refusedPair(pmid string, settings map[string]any) bool {
	switch pmid {
	case "lightricks/ltx-2.5/fast":
		d, _ := floatNumber(settings["duration"])
		return d > 10 && (slices.Contains([]any{"2K", "4K"}, settings["resolution"]) ||
			slices.ContainsFunc([]any{48.0, 50.0}, func(x any) bool { return sameValue(x, settings["fps"]) }))
	case "topaz/upscale/video/precision":
		m := settings["enhance_model"]
		f, ok := floatNumber(settings["upscale_factor"])
		return ok && f != 2 && (m == "proteus_natural" || m == "gaia_2")
	}
	return false
}

// TestTheTableNamesOnlyTheCardsSettings: a rename, a value map or an
// omission of a setting the card does not have is a typo, and the setting
// it meant would go to fal under framy's name.
func TestTheTableNamesOnlyTheCardsSettings(t *testing.T) {
	snap, _ := catalogtest.Built(t)
	checked := 0
	for _, m := range snap.Models {
		for _, of := range m.Offers {
			s, ok := specs[of.ProviderModelID]
			if of.Provider != catalog.Fal || !ok {
				continue
			}
			checked++
			has := func(what, name string) {
				if _, ok := of.Params[name]; !ok {
					t.Errorf("%s: %s names %s, which the card does not have", of.ID, what, name)
				}
			}
			for name := range s.Rename {
				has("Rename", name)
			}
			for name, values := range s.Values {
				has("Values", name)
				p := of.Params[name]
				for word := range values {
					if p.Type == catalog.Enum && !slices.ContainsFunc(p.Values, func(x any) bool { return sameValue(x, word) }) {
						t.Errorf("%s: Values maps %s=%s, which the card does not offer", of.ID, name, word)
					}
				}
			}
			for mo, ms := range s.Modes {
				for _, name := range ms.Omit {
					has("Omit of "+string(mo), name)
				}
			}
		}
	}
	if checked == 0 {
		t.Skip("catalog/fal.yaml lists no offer yet")
	}
}
