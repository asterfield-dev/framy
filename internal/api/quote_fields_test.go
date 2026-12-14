// SPDX-License-Identifier: Apache-2.0
package api

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestTheSitesQuoteFieldsAreTheServers holds the fields the fake server of
// the site's browser tests takes to those POST /api/quote takes: a field
// only the page knows is refused here, with every price asked beside it.
func TestTheSitesQuoteFieldsAreTheServers(t *testing.T) {
	raw, err := os.ReadFile("../web/testdata/quote-fields.json")
	if err != nil {
		t.Fatal(err)
	}
	var fake struct{ Request, Item, File []string }
	if err := json.Unmarshal(raw, &fake); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		fake []string
		typ  reflect.Type
	}{
		{"request", fake.Request, reflect.TypeFor[quoteRequest]()},
		{"item", fake.Item, reflect.TypeFor[quoteItem]()},
		{"file", fake.File, reflect.TypeFor[fileMeta]()},
	} {
		var want []string
		for i := range c.typ.NumField() {
			name, _, _ := strings.Cut(c.typ.Field(i).Tag.Get("json"), ",")
			want = append(want, name)
		}
		slices.Sort(want)
		slices.Sort(c.fake)
		if !slices.Equal(c.fake, want) {
			t.Errorf("%s: the fake takes %v, the server %v", c.name, c.fake, want)
		}
	}
}
