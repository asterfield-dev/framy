// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"

	framycatalog "github.com/asterfield-dev/framy/catalog"
)

// Every field of catalog/fields.yaml has its flag on a run, in the
// vocabulary's order, and a field that is true or false stands alone for
// true, so a field the server adds is not reachable only by --field.
func TestEveryFieldOfTheVocabularyHasAFlag(t *testing.T) {
	b, err := framycatalog.FS.ReadFile("fields.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Fields []struct {
			Name string `yaml:"name"`
			Flag string `yaml:"flag"`
			Type string `yaml:"type"`
		} `yaml:"fields"`
	}
	if err := yaml.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	var names, bools []string
	for _, f := range v.Fields {
		names = append(names, f.Name)
		if f.Flag != "--"+flagName(f.Name) {
			t.Errorf("%s: flag %s, the CLI's --%s", f.Name, f.Flag, flagName(f.Name))
		}
		if f.Type == "boolean" {
			bools = append(bools, f.Name)
		}
	}
	if !slices.Equal(runFieldNames, names) {
		t.Errorf("the CLI's fields %v, the vocabulary's %v", runFieldNames, names)
	}
	got := slices.Sorted(slices.Values(boolFields))
	if want := slices.Sorted(slices.Values(bools)); !slices.Equal(got, want) {
		t.Errorf("the CLI's boolean fields %v, the vocabulary's %v", got, want)
	}
}
