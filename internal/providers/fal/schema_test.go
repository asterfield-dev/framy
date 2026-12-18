// SPDX-License-Identifier: Apache-2.0
package fal

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"sort"
	"sync"
	"testing"
)

// endpointSchema is the input of one fal.ai endpoint as its OpenAPI schema
// gave it on 7 December 2026, with the unit price fal's pricing API gave
// the same day (testdata/schemas.json; Krea 3, Qwen-Audio 3.1 TTS and Seed
// Audio 1.5 Video Dubbing are of 8 December, Magi 2, FLUX 3.1 Video and
// VEED Reframe of 10 December, Muse Image, Muse Image 2 and Muse Video 2 of 17
// December, Seedance 2.6 of 18 December, their prices from their model pages): the fields framy may send, their types and values, and the ones a
// request must carry.
type endpointSchema struct {
	UnitPrice float64                `json:"unit_price"`
	Unit      string                 `json:"unit"`
	Required  []string               `json:"required"`
	Fields    map[string]fieldSchema `json:"fields"`
}

type fieldSchema struct {
	// Type is string, integer, number, boolean, array, object, size (a
	// preset name of its Enum or {"width", "height"}), or any: a value of
	// its Enum, which mixes numbers and words as LTX's lengths 6 and auto.
	Type string   `json:"type"`
	Enum []any    `json:"enum"`
	Min  *float64 `json:"min"`
	Max  *float64 `json:"max"`
}

var (
	schemasOnce sync.Once
	schemas     map[string]endpointSchema
	schemasErr  error
)

func loadSchemas(t testing.TB) map[string]endpointSchema {
	t.Helper()
	schemasOnce.Do(func() {
		data, err := os.ReadFile("testdata/schemas.json")
		if err != nil {
			schemasErr = err
			return
		}
		schemasErr = json.Unmarshal(data, &schemas)
	})
	if schemasErr != nil {
		t.Fatal(schemasErr)
	}
	return schemas
}

// schemaProblems is what fal's schema of the endpoint would refuse in a
// body framy built: a field it does not have, a value of the wrong type or
// outside its values, a field it requires that is missing.
func schemaProblems(t testing.TB, c call) []string {
	s, ok := loadSchemas(t)[c.endpoint]
	if !ok {
		return []string{c.endpoint + " has no schema"}
	}
	raw, err := json.Marshal(c.body)
	if err != nil {
		return []string{err.Error()}
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return []string{err.Error()}
	}
	var out []string
	for _, name := range s.Required {
		if _, ok := body[name]; !ok {
			out = append(out, "required "+name+" is missing")
		}
	}
	for name, v := range body {
		f, ok := s.Fields[name]
		if !ok {
			out = append(out, fmt.Sprintf("%s is not a field of %s", name, c.endpoint))
			continue
		}
		if p := f.problem(v); p != "" {
			out = append(out, fmt.Sprintf("%s = %v: %s", name, v, p))
		}
	}
	sort.Strings(out)
	return out
}

func (f fieldSchema) problem(v any) string {
	inEnum := func() string {
		if len(f.Enum) > 0 && !slices.ContainsFunc(f.Enum, func(x any) bool { return sameValue(x, v) }) {
			return fmt.Sprintf("not one of %v", f.Enum)
		}
		return ""
	}
	switch f.Type {
	case "string":
		if _, ok := v.(string); !ok {
			return "not text"
		}
		return inEnum()
	case "boolean":
		if _, ok := v.(bool); !ok {
			return "not true or false"
		}
	case "integer", "number":
		n, ok := v.(float64)
		switch {
		case !ok:
			return "not a number"
		case f.Type == "integer" && math.Trunc(n) != n:
			return "not a whole number"
		case f.Min != nil && n < *f.Min, f.Max != nil && n > *f.Max:
			return "out of range"
		}
		return inEnum()
	case "any":
		return inEnum()
	case "array":
		if _, ok := v.([]any); !ok {
			return "not a list"
		}
	case "size":
		switch x := v.(type) {
		case string:
			return inEnum()
		case map[string]any:
			if _, ok := x["width"].(float64); !ok {
				return "no width"
			}
			if _, ok := x["height"].(float64); !ok {
				return "no height"
			}
		default:
			return "neither a preset nor a size"
		}
	}
	return ""
}

func TestTheTableIsFalsSchemaAndPrice(t *testing.T) {
	all := loadSchemas(t)
	table := map[string]bool{}
	for id, s := range specs {
		for m, ms := range s.Modes {
			table[ms.Endpoint] = true
			sc, ok := all[ms.Endpoint]
			if !ok {
				t.Errorf("%s (%s): %s has no schema", id, m, ms.Endpoint)
				continue
			}
			if sc.UnitPrice != ms.UnitPrice {
				t.Errorf("%s (%s): %s costs %v a unit, fal's pricing API said %v", id, m, ms.Endpoint, ms.UnitPrice, sc.UnitPrice)
			}
		}
		for endpoint, price := range s.ExtraPrices {
			table[endpoint] = true
			sc, ok := all[endpoint]
			if !ok {
				t.Errorf("%s (extra): %s has no schema", id, endpoint)
				continue
			}
			if sc.UnitPrice != price {
				t.Errorf("%s (extra): %s costs %v a unit, fal's pricing API said %v", id, endpoint, price, sc.UnitPrice)
			}
		}
	}
	for endpoint := range all {
		if !table[endpoint] {
			t.Errorf("%s is in no row of the table", endpoint)
		}
	}
}
