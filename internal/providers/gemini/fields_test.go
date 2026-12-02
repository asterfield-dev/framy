// SPDX-License-Identifier: Apache-2.0
package gemini

import (
	"errors"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/catalog/catalogtest"
)

// TestEveryRunOfACardIsSent: every run a card describes, at each value of
// every field and with each role (catalogtest.Runs), resolves as a quote
// and a run would (catalog.Resolve) to a request Gemini's adapter sends. A
// value the card offers that the adapter refuses would be priced, then
// fail. So would a pair of values (catalogtest.Pairs) that Resolve lets
// through and the adapter does not.
func TestEveryRunOfACardIsSent(t *testing.T) {
	snap, files := catalogtest.Built(t)
	v, models := files.Vocabulary, catalogtest.Shown(snap.Models)
	runs := 0
	for _, m := range models {
		for _, of := range m.Offers {
			if of.Provider != catalog.Gemini {
				continue
			}
			one := catalogtest.Runs(v, m, of)
			for n, c := range append(one, catalogtest.Pairs(v, m, of)...) {
				r, err := v.Resolve(models, m, of, c.Run)
				var fe *catalog.FieldError
				switch {
				case err != nil && n >= len(one) && errors.As(err, &fe):
					// The card rules the pair out.
					continue
				case err != nil:
					t.Errorf("%s, %s: %v", of.ID, c.Name, err)
					continue
				}
				for i := range r.Jobs {
					j := catalogtest.Job(r, c.Run, i)
					var err error
					if j.Kind == catalog.Speech {
						_, err = speechFor(j)
					} else {
						_, err = planFor(j)
					}
					if err != nil {
						t.Errorf("%s, %s: %v", of.ID, c.Name, err)
					}
				}
				runs++
			}
		}
	}
	if runs < 30 {
		t.Fatalf("only %d runs", runs)
	}
}
