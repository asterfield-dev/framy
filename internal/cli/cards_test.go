// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// goldenCards are the server's own cards: testdata/cards holds copies of
// the golden cards of #82 (internal/agent/testdata/golden at ef364304),
// so a change of their shape breaks a test here.
func goldenCards(t *testing.T) map[string]agentapi.Card {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("testdata", "cards", "*.json"))
	if err != nil || len(paths) < 3 {
		t.Fatalf("golden cards: %v %v", paths, err)
	}
	cards := map[string]agentapi.Card{}
	for _, p := range paths {
		var c agentapi.Card
		dec := json.NewDecoder(bytes.NewReader(mustRead(t, p)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&c); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		cards[c.ID] = c
	}
	return cards
}

// TestGoldenCardsInText prints the server's cards whole: every input, every
// field by its flag, every way to pay with its offer.
func TestGoldenCardsInText(t *testing.T) {
	for id, c := range goldenCards(t) {
		var b bytes.Buffer
		p := &printer{w: &b}
		writeCardText(p, &c)
		text := b.String()
		if len(p.cards) != 1 || p.cards[0].ID != id {
			t.Errorf("%s: printed cards %v", id, p.cards)
		}
		want := []string{"card version " + c.CardVersion, estimateText(c.Price), c.Example}
		for _, in := range c.Inputs {
			if !regexp.MustCompile(`(?m)^  ` + flagOf(in.Role) + ` +` + in.Media + `  `).MatchString(text) {
				t.Errorf("%s lacks the input %s %s:\n%s", id, flagOf(in.Role), in.Media, text)
			}
		}
		for _, f := range c.Fields {
			want = append(want, "  "+flagOf(f.Name)+"  ")
		}
		for _, s := range c.Pay {
			want = append(want, "offer "+s.Offer)
		}
		want = append(want, c.Rules...)
		for _, w := range want {
			if !strings.Contains(text, w) {
				t.Errorf("%s lacks %q:\n%s", id, w, text)
			}
		}
	}
}

// TestDurationAgainstGoldenCards converts --duration as GET fields types
// it (an enum counting seconds, no values) and finds the value each real
// card lists: 8 is the number 8, auto the text.
func TestDurationAgainstGoldenCards(t *testing.T) {
	def, ok := findField(&newFakeCatalog().fields, agentapi.FieldDuration)
	if !ok || def.Type != "enum" || def.Unit != "seconds" || len(def.Values) != 0 {
		t.Fatalf("duration in the vocabulary %+v", def)
	}
	cards := goldenCards(t)
	for _, id := range []string{"bytedance/seedance-2.5", "google/veo-3.1"} {
		var values []any
		for _, f := range cards[id].Fields {
			if f.Name == agentapi.FieldDuration {
				values = f.Values
			}
		}
		if len(values) == 0 {
			t.Fatalf("%s has no duration values", id)
		}
		listed := map[string]bool{}
		for _, v := range values {
			b, _ := json.Marshal(v)
			listed[string(b)] = true
		}
		for _, v := range values {
			got, err := convertField(def, valueText(v))
			b, _ := json.Marshal(got)
			if err != nil || !listed[string(b)] {
				t.Errorf("%s: --duration %s is %s, %v; the card lists %v", id, valueText(v), b, err, values)
			}
		}
		got, _ := convertField(def, "8")
		if b, _ := json.Marshal(got); string(b) != "8" || !listed["8"] {
			t.Errorf("%s: --duration 8 is %s", id, b)
		}
	}
	if got, _ := convertField(def, "auto"); got != "auto" {
		t.Errorf("auto is %#v", got)
	}

	// An enum whose vocabulary lists numbers takes them as numbers.
	nums := agentapi.FieldDef{Name: "duration", Type: "enum", Values: []any{float64(4), float64(6), float64(8)}}
	for _, text := range []string{"8", "8.0", " 8 "} {
		if got, err := convertField(nums, text); err != nil || got != float64(8) {
			t.Errorf("%q: %#v %v", text, got, err)
		}
	}
	if _, err := convertField(nums, "auto"); err == nil {
		t.Error("auto was taken by an enum of numbers")
	}
}

// nullLists finds the lists of v that would be null in its JSON: nil
// slices without omitempty.
func nullLists(v reflect.Value, path string) []string {
	var out []string
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			out = nullLists(v.Elem(), path)
		}
	case reflect.Slice:
		for i := range v.Len() {
			out = append(out, nullLists(v.Index(i), fmt.Sprintf("%s[%d]", path, i))...)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			if !f.IsExported() {
				continue
			}
			name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "-" {
				continue
			}
			fv := v.Field(i)
			if f.Anonymous && name == "" {
				out = append(out, nullLists(fv, path)...)
				continue
			}
			if fv.Kind() == reflect.Slice && fv.IsNil() && !strings.Contains(opts, "omitempty") {
				out = append(out, path+"."+name)
			}
			out = append(out, nullLists(fv, path+"."+name)...)
		}
	}
	return out
}

// TestNoNullLists runs every command that prints the server's data against
// a server that answers every list as null, and normalizes each printed
// type from its zero value: no list comes out null.
func TestNoNullLists(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	h.f.cat.nulls = true
	check := func(name string, v any) {
		t.Helper()
		if bad := nullLists(reflect.ValueOf(v), name); len(bad) > 0 {
			t.Errorf("null lists: %v", bad)
		}
	}
	var fields agentapi.Fields
	h.run("fields").data(t, &fields)
	check("fields", fields)
	var models agentapi.Models
	h.run("models").data(t, &models)
	check("models", models)
	var picks agentapi.Picks
	h.run("pick").data(t, &picks)
	check("pick", picks)
	var card agentapi.Card
	h.run("model", "wan-3.0").data(t, &card)
	check("model", card)
	var q agentapi.Quote
	h.run("quote", "a fox", "--model", "wan-3.0", "--models", "seedance-2.5,nope").data(t, &q)
	if len(q.Compare) != 2 {
		t.Fatalf("compare %+v", q.Compare)
	}
	check("quote", q)

	// The gate records the card as it was printed.
	withProbe(t)
	r := h.run("gate-probe", "bytedance/seedance-2.5", "seed-1")
	if e := r.failed(t, agentapi.ExitInspect, agentapi.ErrInspectFirst); e["card"].(map[string]any)["fields"] == nil {
		t.Errorf("the refusal's card %v", e["card"])
	}

	// From zero values.
	var zf agentapi.Fields
	normFields(&zf)
	check("zero fields", zf)
	var zm agentapi.Models
	normModels(&zm)
	check("zero models", zm)
	var zp agentapi.Picks
	normPicks(&zp)
	check("zero picks", zp)
	var zc agentapi.Card
	normCard(&zc)
	check("zero card", zc)
	zq := agentapi.Quote{Compare: []agentapi.Plan{{}}}
	normQuote(&zq)
	check("zero quote", zq)
	check("pick of nothing", pick(nil, true, 5))

	// What is printed is what the test read: the JSON has no null.
	for _, args := range [][]string{{"fields"}, {"models"}, {"pick"}, {"model", "wan-3.0"}, {"quote", "a fox", "--model", "wan-3.0", "--models", "nope"}} {
		if out := h.run(args...).stdout; strings.Contains(out, "null") {
			t.Errorf("%v printed null: %s", args, out)
		}
	}
}
