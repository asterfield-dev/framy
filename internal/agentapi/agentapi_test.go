// SPDX-License-Identifier: Apache-2.0
package agentapi

import (
	"encoding/json"
	"testing"
)

// TestNamesAreUnique keeps a field and a role from sharing a name: the CLI
// turns both into flags.
func TestNamesAreUnique(t *testing.T) {
	names := []string{
		FieldAspect, FieldRes, FieldDuration, FieldEffort, FieldPlanning, FieldInputDetail,
		FieldCount, FieldFormat, FieldCompression, FieldBackground, FieldGIFFrames,
		FieldGIFFrameMS, FieldSound, FieldSeed, FieldAvoid, FieldSearch, FieldImageSearch,
		FieldUpscale, FieldCreativity, FieldFast,
		RoleRef, RoleStart, RoleEnd, RoleSource, RoleContinue,
	}
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			t.Errorf("%q is both a field and a role, or listed twice", n)
		}
		seen[n] = true
	}
}

// TestCardHasNoDuplicateKeys catches a field of Card that would shadow one of
// the ModelSummary it embeds under the same JSON name.
func TestCardHasNoDuplicateKeys(t *testing.T) {
	b, err := json.Marshal(Card{ModelSummary: ModelSummary{ID: "a/b", CardVersion: "v"}, Example: "framy image"})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "card_version", "example", "pay", "inputs", "fields"} {
		if _, ok := m[k]; !ok {
			t.Errorf("card JSON lacks %q: %s", k, b)
		}
	}
}
