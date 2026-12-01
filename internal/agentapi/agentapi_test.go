// SPDX-License-Identifier: Apache-2.0
package agentapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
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
		RoleRef, RoleStart, RoleEnd, RoleSource,
	}
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			t.Errorf("%q is both a field and a role, or listed twice", n)
		}
		seen[n] = true
	}
}

// TestCardAndSummary checks that a card carries its full inputs and fields
// and still decodes as a line of the model list, so neither type retypes a
// key of the other.
func TestCardAndSummary(t *testing.T) {
	card := Card{
		ModelInfo: ModelInfo{ID: "a/b", ShortID: "b", CardVersion: "v"},
		Inputs:    []CardInput{{Role: RoleRef, Media: []string{"image"}, Max: 4}},
		Fields:    []CardField{{Name: FieldAspect, Type: "enum", Values: []any{"16:9"}, DefaultFrom: SetByDefault}},
		Example:   "framy image",
	}
	b, err := json.Marshal(card)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "short_id", "card_version", "example", "pay", "inputs", "fields", "free"} {
		if _, ok := m[k]; !ok {
			t.Errorf("card JSON lacks %q: %s", k, b)
		}
	}
	for _, k := range []string{"roles", "field_names"} {
		if _, ok := m[k]; ok {
			t.Errorf("card JSON has the list's %q: %s", k, b)
		}
	}
	var s ModelSummary
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("a card does not decode as a summary: %v", err)
	}
	if s.ID != "a/b" || s.CardVersion != "v" {
		t.Errorf("summary from card = %+v", s)
	}
}

// TestEstimateKeepsZero keeps a free exact price of 0 on the wire.
func TestEstimateKeepsZero(t *testing.T) {
	b, err := json.Marshal(Estimate{Kind: EstimateExact, Label: "free"})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{`"usd":0`, `"max_usd":0`, `"shown":0`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("estimate %s lacks %s", b, k)
		}
	}
}

// TestErrorKeepsUnknownKeys reads a site error with keys Error does not
// name and writes them back.
func TestErrorKeepsUnknownKeys(t *testing.T) {
	in := `{"error":"too_large","message":"at most 50 MB","max_bytes":52428800,"setting":"size","field":"ref"}`
	var e Error
	if err := json.Unmarshal([]byte(in), &e); err != nil {
		t.Fatal(err)
	}
	if e.Code != "too_large" || e.Field != "ref" {
		t.Errorf("known fields = %+v", e)
	}
	if string(e.Extra["max_bytes"]) != "52428800" || string(e.Extra["setting"]) != `"size"` {
		t.Errorf("extra = %v", e.Extra)
	}
	if _, ok := e.Extra["error"]; ok {
		t.Error("a known key went into extra")
	}
	out, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	var a, b map[string]any
	if err := json.Unmarshal([]byte(in), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out, &b); err != nil {
		t.Fatal(err)
	}
	if len(a) != len(b) {
		t.Errorf("round trip lost keys: %s → %s", in, out)
	}
	if c := e.ForCLI("framy status"); c.Code != "too_large" || c.Hint != "framy status" || c.Extra == nil {
		t.Errorf("ForCLI = %+v", c)
	}
	cb, err := json.Marshal(Envelope{Error: &CLIError{Code: "x", Message: "y"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cb), `"code":"x"`) || !strings.Contains(string(cb), `"ok":false`) {
		t.Errorf("envelope = %s", cb)
	}
}

// TestExitCodesCoverEveryCode reads the codes of the site's API and the
// job error classes from their sources, so a code added there fails here
// until it has an exit code.
func TestExitCodesCoverEveryCode(t *testing.T) {
	sources := map[string]*regexp.Regexp{
		"../api/*.go":     regexp.MustCompile(`(?m)^\s*code\w*\s*=\s*"([a-z_]+)"`),
		"../jobs/jobs.go": regexp.MustCompile(`(?m)^\s*\w+\s+Class\s*=\s*"([a-z_]+)"`),
		"agentapi.go":     regexp.MustCompile(`(?m)^\s*Err\w+\s*=\s*"([a-z_]+)"`),
	}
	found := 0
	for glob, re := range sources {
		files, err := filepath.Glob(glob)
		if err != nil || len(files) == 0 {
			t.Fatalf("no sources at %s: %v", glob, err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range re.FindAllStringSubmatch(string(src), -1) {
				found++
				if _, ok := exitCodes[m[1]]; !ok {
					t.Errorf("%s: code %q has no exit code in exitCodes", f, m[1])
				}
			}
		}
	}
	if found < 60 {
		t.Errorf("read only %d codes; the patterns no longer match the sources", found)
	}
}

// TestExitCodesAreKnown keeps the table to the exit codes the doc names.
func TestExitCodesAreKnown(t *testing.T) {
	for code, exit := range exitCodes {
		if exit < ExitFailed || exit > ExitInspect || exit == ExitWaitTimeout {
			t.Errorf("%s maps to exit %d", code, exit)
		}
	}
	if ExitCode("no such code") != ExitFailed {
		t.Error("an unknown code must be ExitFailed")
	}
}
