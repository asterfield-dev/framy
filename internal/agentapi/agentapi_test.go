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
		FieldVoice, FieldSecondVoice, FieldLanguage, FieldSpeed, FieldDirection,
		FieldStability, FieldSimilarity, FieldStyle, FieldSpeakerBoost, FieldTextNorm,
		FieldAudioFilter, FieldAudioSpace, FieldAudioBG, FieldAudioDistance, FieldAudioReverb,
		FieldAudioPan, FieldRemoveNoise, FieldSourceLanguage, FieldCloneStrength, FieldKeyterms,
		FieldEnhancePrompt, FieldVisualGuidance, FieldAudioGuidance,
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
		Inputs:    []CardInput{{Role: RoleRef, Media: "image", Max: 4}},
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

// TestErrorSurvivesOddKeys keeps the code and the message when a known key
// has another type or comes in another case.
func TestErrorSurvivesOddKeys(t *testing.T) {
	for _, in := range []string{
		`{"error":"free_limit","message":"m","frees_at":1700000000}`,
		`{"error":"free_limit","message":"m","min":"1"}`,
		`{"error":"free_limit","message":"m","FIELD":"f"}`,
	} {
		var e Error
		if err := json.Unmarshal([]byte(in), &e); err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if e.Code != "free_limit" || e.Message != "m" || e.Field != "" || e.FreesAt != nil || e.Min != nil || len(e.Extra) != 1 {
			t.Errorf("%s: %+v", in, e)
		}
		out, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), `"FIELD"`) && strings.Contains(string(out), `"field"`) {
			t.Errorf("%s: both cases written: %s", in, out)
		}
	}
	var e Error
	if err := json.Unmarshal([]byte(`{"error":{"code":"x"},"message":"m"}`), &e); err != nil || e.Code != "" || e.Message != "m" {
		t.Errorf("an object for error: %+v, %v", e, err)
	}
	if err := json.Unmarshal([]byte(`<html>502</html>`), &e); err == nil {
		t.Error("a body that is not JSON must fail, so the CLI names it by status")
	}
}

// TestExitCodesCoverEveryCode reads the codes of the site's API and the
// job error classes from their sources, so a code added there fails here
// until it has an exit code.
func TestExitCodesCoverEveryCode(t *testing.T) {
	code := regexp.MustCompile(`(?m)^\s*code\w*(?:\s+string)?\s*=\s*"([a-z_]+)"`)
	sources := []struct {
		glob     string
		re       *regexp.Regexp
		optional bool // the package may not exist yet
	}{
		{"../api/*.go", code, false},
		{"../agent/*.go", code, true},
		{"../auth/*.go", regexp.MustCompile(`writeError\(w, [^,]+, "([a-z_]+)"`), false},
		{"../jobs/jobs.go", regexp.MustCompile(`(?m)^\s*\w+\s+Class\s*=\s*"([a-z_]+)"`), false},
		{"agentapi.go", regexp.MustCompile(`(?m)^\s*Err\w+\s*=\s*"([a-z_]+)"`), false},
	}
	found := 0
	for _, src := range sources {
		glob, re := src.glob, src.re
		files, err := filepath.Glob(glob)
		if err != nil || (len(files) == 0 && !src.optional) {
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
		if exit < ExitFailed || exit > ExitInspect || (exit == ExitWaitTimeout) != (code == ErrWaitTimeout) {
			t.Errorf("%s maps to exit %d", code, exit)
		}
	}
	if ExitCode("no such code") != ExitFailed {
		t.Error("an unknown code must be ExitFailed")
	}
}

// TestRunRequestLeavesKindOut sends no kind when the agent named none, so
// the server takes the model's own.
func TestRunRequestLeavesKindOut(t *testing.T) {
	b, err := json.Marshal(RunRequest{Model: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"kind"`) {
		t.Errorf("an empty kind is sent: %s", b)
	}
}

// TestCLITargetsFile keeps the list the Dockerfile and the CI scripts read
// in step with CLITargets.
func TestCLITargetsFile(t *testing.T) {
	b, err := os.ReadFile(CLITargetsFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != CLITargetsText() {
		t.Errorf("%s is not CLITargets; run go generate ./internal/agentapi", CLITargetsFile)
	}
	lines := 0
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if !strings.HasPrefix(l, "#") {
			lines++
			if len(strings.Fields(l)) != 3 {
				t.Errorf("line %q is not os arch name", l)
			}
		}
	}
	if lines != len(CLITargets) {
		t.Errorf("%d targets in the file, %d in CLITargets", lines, len(CLITargets))
	}
}
