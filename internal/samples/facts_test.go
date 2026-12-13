// SPDX-License-Identifier: Apache-2.0

package samples

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// siteVoices are the voices each model of the site's test catalog lists.
func siteVoices(t *testing.T) map[string][]string {
	t.Helper()
	b, err := os.ReadFile("../web/testdata/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var cat struct {
		Models []struct {
			ID     string `json:"id"`
			Offers []struct {
				Params map[string]struct {
					Values []any `json:"values"`
				} `json:"params"`
			} `json:"offers"`
		} `json:"models"`
	}
	if err := json.Unmarshal(b, &cat); err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, m := range cat.Models {
		out[m.ID] = []string{}
		for _, o := range m.Offers {
			for _, v := range o.Params["voice"].Values {
				if s, ok := v.(string); ok {
					out[m.ID] = append(out[m.ID], s)
				}
			}
		}
	}
	return out
}

// Every file of data/voices is read, its words are framy's, and it is
// of models the catalog has: a mistyped model would lose a whole file without a word.
func TestTheKnownVoicesAreOfTheCatalog(t *testing.T) {
	all, err := known()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 25 {
		t.Fatalf("%d models", len(all))
	}
	site := siteVoices(t)
	for model, voices := range all {
		ids, ok := site[model]
		if !ok {
			t.Errorf("no model %s", model)
			continue
		}
		// The test catalog is a fixture of a day and the files were read from the live one, so a voice may be new to it.
		if len(ids) > 0 && !slices.ContainsFunc(voices, func(v Voice) bool { return slices.Contains(ids, v.Voice) }) {
			t.Errorf("%s: none of the voices is one the model lists", model)
		}
		for _, v := range voices {
			if v.Name == "" || v.Name != strings.TrimSpace(v.Name) || strings.ContainsRune(v.Name+v.Description, '—') {
				t.Errorf("%s %s: name %q, description %q", model, v.Voice, v.Name, v.Description)
			}
			if v.Language != "" && languageTag(v.Language) != v.Language {
				t.Errorf("%s %s: language %q", model, v.Voice, v.Language)
			}
		}
	}
}

func TestAFileOfVoicesIsStrict(t *testing.T) {
	for name, text := range map[string]string{
		"no models":    "a\tA\t\t\t\t\t\t",
		"columns":      "# models: m\na\tA",
		"gender":       "# models: m\na\tA\t\tlady\t\t\t\t",
		"age":          "# models: m\na\tA\t\t\tteen\t\t\t",
		"tone":         "# models: m\na\tA\t\t\t\twarm,nice\t\t",
		"use":          "# models: m\na\tA\t\t\t\t\tsinging\t",
		"stands twice": "# models: m\na\tA\t\t\t\t\t\t\na\tB\t\t\t\t\t\t",
	} {
		if _, _, err := parseVoices(text); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// The documented voices come first and as documented; a library's follow
// with what the sync read, and a row that says nothing is left out.
func TestTheKnownVoicesWithTheSamples(t *testing.T) {
	got := VoicesKnown("google/gemini-3.8-flash-tts", []Sample{
		{Voice: "Kore", Name: "not this"},
		{Voice: "x", Name: "ATLAS - Deep & Cinematic", Facts: Facts{Gender: "male"}},
		{Voice: "nothing"},
	})
	if len(got) != 31 {
		t.Fatalf("%d voices", len(got))
	}
	if k := got[slices.IndexFunc(got, func(v Voice) bool { return v.Voice == "Kore" })]; k.Name != "Kore" || k.Gender != "female" || !slices.Contains(k.Tones, "confident") {
		t.Errorf("Kore: %+v", k)
	}
	if x := got[30]; x.Voice != "x" || x.Name != "Atlas" || x.Gender != "male" {
		t.Errorf("the library's: %+v", x)
	}
	if VoicesKnown("nothing/here", nil) != nil {
		t.Error("voices of no model")
	}
}

func TestTheNameInATitle(t *testing.T) {
	for title, want := range map[string]string{
		"Brian - Deep, Resonant and Comforting": "Brian",
		"MinhSon_VI | Warm Deep":                "MinhSon_VI",
		"桃桃｜软萌俏皮少女音":                            "桃桃",
		"ERICK BARROSO":                         "Erick Barroso",
		"LW":                                    "LW",
		"АЛЁНА 💥 ком дир":                       "Алёна ком дир",
		"Jun-Voice-for-Videos":                  "Jun-Voice-for-Videos",
		"- Deep":                                "- Deep",
		"Uncle Roger":                           "Uncle Roger",
		"":                                      "",
	} {
		if got := DisplayName(title); got != want {
			t.Errorf("%q is %q, want %q", title, got, want)
		}
	}
}

// Every word the tags are read into is one framy has a translation of.
func TestTheTagsAreFramysWords(t *testing.T) {
	for tag := range tagFacts {
		f := factsOf(tag)
		if f.Empty() {
			t.Errorf("%s says nothing", tag)
		}
		if err := f.check(); err != nil {
			t.Errorf("%s: %v", tag, err)
		}
	}
}
