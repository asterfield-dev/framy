// SPDX-License-Identifier: Apache-2.0
package openrouter

import (
	"errors"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/catalog/catalogtest"
	"github.com/asterfield-dev/framy/internal/free"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// TestEveryRunOfACardIsSent: every run a card describes, at each value of
// every field and with each role (catalogtest.Runs), resolves as a quote
// and a run would (catalog.Resolve) to a request OpenRouter's adapter
// sends, and so does the run of each free plan. A value the card offers
// that the adapter refuses would be priced, then fail. So would a pair of
// values (catalogtest.Pairs) that Resolve lets through and the adapter does
// not.
func TestEveryRunOfACardIsSent(t *testing.T) {
	snap, files := catalogtest.Built(t)
	v, models := files.Vocabulary, catalogtest.Shown(snap.Models)
	send := func(j jobs.Job) error {
		if j.Kind == catalog.Video {
			_, err := videoRequest(j, "")
			return err
		}
		_, err := imageRequest(j)
		return err
	}
	runs := 0
	for _, m := range models {
		for _, of := range m.Offers {
			if of.Provider != catalog.OpenRouter {
				continue
			}
			cases := catalogtest.Runs(v, m, of)
			if plan, ok := free.PlanOf(of.ID); ok {
				for _, c := range cases[:1] {
					c.Name, c.Run.Free = "free", plan
					cases = append(cases, c)
				}
			}
			one := len(cases)
			for n, c := range append(cases, catalogtest.Pairs(v, m, of)...) {
				r, err := v.Resolve(models, m, of, c.Run)
				var fe *catalog.FieldError
				switch {
				case err != nil && n >= one && errors.As(err, &fe):
					// The card rules the pair out.
					continue
				case err != nil:
					t.Errorf("%s, %s: %v", of.ID, c.Name, err)
					continue
				}
				for i := range r.Jobs {
					if err := send(catalogtest.Job(r, c.Run, i)); err != nil {
						t.Errorf("%s, %s: %v", of.ID, c.Name, err)
					}
				}
				runs++
			}
		}
	}
	if runs < 300 {
		t.Fatalf("only %d runs", runs)
	}
}
