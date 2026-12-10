// SPDX-License-Identifier: Apache-2.0
package elevenlabs

import (
	"errors"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/catalog/catalogtest"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// planFor is what Submit checks before it asks for the key.
func planFor(j jobs.Job) (plan, error) {
	switch j.Kind {
	case catalog.Image:
		return imagePlan(j)
	case catalog.Video:
		return videoPlan(j)
	}
	return speechPlan(j)
}

// TestEveryRunOfACardIsSent verifies that every field value, role and pair of
// values offered on an ElevenLabs model card resolves to a request this
// adapter accepts and builds.
func TestEveryRunOfACardIsSent(t *testing.T) {
	snap, files := catalogtest.Built(t)
	v, models := files.Vocabulary, catalogtest.Shown(snap.Models)
	runs, offers := 0, map[string]bool{}
	for _, m := range models {
		for _, of := range m.Offers {
			if of.Provider != catalog.ElevenLabs {
				continue
			}
			offers[of.ID] = true
			one := catalogtest.Runs(v, m, of)
			for n, c := range append(one, catalogtest.Pairs(v, m, of)...) {
				r, err := v.Resolve(models, m, of, c.Run)
				var fe *catalog.FieldError
				switch {
				case err != nil && n >= len(one) && errors.As(err, &fe):
					continue
				case err != nil && strings.HasPrefix(c.Name, "ref ") && ownsItsFiles(of.ProviderModelID):
					// The portrait and the sound of a lip-sync, and the clip of a
					// voice tool, are its needed files, so a second of either is
					// the card's to refuse.
					continue
				case err != nil:
					t.Errorf("%s, %s: %v", of.ID, c.Name, err)
					continue
				}
				for i := range r.Jobs {
					j := catalogtest.Job(r, c.Run, i)
					// A text field takes the harness's sample words, which are not
					// an id of a voice: a voice is one of the names or an id.
					for _, name := range []string{voiceSetting, secondVoiceParam} {
						if _, ok := j.Settings[name]; ok {
							j.Settings[name] = "george"
						}
					}
					if of.ProviderModelID == modelDubbing {
						// A dubbing has no default language: the run names the one
						// it is dubbed into, as the card makes the person choose.
						if _, ok := j.Settings[languageSetting]; !ok {
							if j.Settings == nil {
								j.Settings = map[string]any{}
							}
							j.Settings[languageSetting] = "de"
						}
					}
					if _, err := planFor(j); err != nil {
						t.Errorf("%s, %s: %v", of.ID, c.Name, err)
					}
				}
				runs++
			}
		}
	}
	if len(offers) != len(ttsModels)+len(imageModels)+len(videoModels)+5 {
		t.Errorf("the catalog shows %d ElevenLabs offers, the adapter has %d models", len(offers), len(ttsModels)+len(imageModels)+len(videoModels)+5)
	}
	if runs < 100 {
		t.Fatalf("only %d runs", runs)
	}
}

func ownsItsFiles(model string) bool {
	return strings.HasPrefix(model, "creatify-aurora") || strings.Contains(model, "_sts_") || model == modelSTSv2 || model == modelIsolation
}
