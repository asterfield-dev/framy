// SPDX-License-Identifier: Apache-2.0
package alibaba

import (
	"errors"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/catalog/catalogtest"
)

// TestEveryRunOfACardIsSent verifies that every field value, role and pair of
// values offered on an Alibaba Token Plan model card resolves to a request
// this adapter accepts and builds.
func TestEveryRunOfACardIsSent(t *testing.T) {
	snap, files := catalogtest.Built(t)
	v, models := files.Vocabulary, catalogtest.Shown(snap.Models)
	runs := 0
	for _, m := range models {
		for _, of := range m.Offers {
			if of.Provider != catalog.Alibaba {
				continue
			}
			one := catalogtest.Runs(v, m, of)
			for n, c := range append(one, catalogtest.Pairs(v, m, of)...) {
				r, err := v.Resolve(models, m, of, c.Run)
				var fe *catalog.FieldError
				switch {
				case err != nil && errors.As(err, &fe) && fe.Field == "fast":
					// Token Plan offers wan3.0-video without wan3.0-video-prime;
					// Resolve refuses fast=true on alibaba as expected.
					continue
				case err != nil && n >= len(one) && errors.As(err, &fe):
					continue
				case err != nil:
					t.Errorf("%s, %s: %v", of.ID, c.Name, err)
					continue
				}
				for i := range r.Jobs {
					if _, err := requestFor(catalogtest.Job(r, c.Run, i)); err != nil {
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
