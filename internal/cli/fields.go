// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
)

var fieldsCmd = &Command{
	Name:    "fields",
	Summary: "The vocabulary of fields every model shares, and the roles of the inputs, with what each means",
	Usage:   "framy fields",
	Example: "framy fields --json",
	Setup: func(fs *flag.FlagSet) Runner {
		return func(ctx context.Context, x *Exec) (any, error) {
			v, err := x.vocabulary(ctx)
			if err != nil {
				return nil, err
			}
			return fieldsOut(*v), nil
		}
	},
}

// vocabulary is GET fields, asked once per command. Anyone may ask.
func (x *Exec) vocabulary(ctx context.Context) (*agentapi.Fields, error) {
	if x.vocab != nil {
		return x.vocab, nil
	}
	c, err := x.Client()
	if err != nil {
		return nil, err
	}
	var v agentapi.Fields
	if err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: agentapi.PathPrefix + "fields", Auth: client.Bearer}, &v); err != nil {
		return nil, err
	}
	if v.Fields == nil {
		v.Fields = []agentapi.FieldDef{}
	}
	if v.Roles == nil {
		v.Roles = []agentapi.RoleDef{}
	}
	x.vocab = &v
	return x.vocab, nil
}

// fieldsOut is GET fields as framy fields prints it.
type fieldsOut agentapi.Fields

func (f fieldsOut) writeText(w io.Writer) {
	rows := [][]string{{"field", "flag", "values or range", "meaning"}}
	for _, d := range f.Fields {
		rows = append(rows, []string{d.Name, d.Flag, fieldRange(d), d.Meaning})
	}
	writeTable(w, rows)
	fmt.Fprintln(w)
	rows = [][]string{{"role", "flag", "takes", "meaning"}}
	for _, r := range f.Roles {
		rows = append(rows, []string{r.Name, r.Flag, strings.Join(r.Media, ", "), r.Meaning})
	}
	writeTable(w, rows)
	fmt.Fprintln(w, "\nA role takes a local file or a file id, @123. framy model <id> shows which fields and values a model takes.")
}

// fieldRange is what a field of the vocabulary takes, in words: the
// values each model takes a part of, or the range.
func fieldRange(d agentapi.FieldDef) string {
	var s string
	switch {
	case len(d.Values) > 0:
		s = joinValues(d.Values, ", ")
	case d.Min != nil || d.Max != nil:
		s = rangeText(d.Min, d.Max)
	case d.Type == "boolean":
		s = "true or false"
	case d.Type == "integer":
		s = "a whole number, per model"
	case d.Type == "range":
		s = "a number, per model"
	case d.Type == "text":
		s = "text"
	default:
		s = "per model"
	}
	if d.Unit != "" {
		s += " (" + d.Unit + ")"
	}
	return s
}

// rangeText is "0 to 100", or one bound.
func rangeText(lo, hi *float64) string {
	switch {
	case lo != nil && hi != nil:
		return number(*lo) + " to " + number(*hi)
	case lo != nil:
		return number(*lo) + " or more"
	case hi != nil:
		return "up to " + number(*hi)
	}
	return ""
}

// writeTable writes rows as columns two spaces apart; the last column is
// not padded.
func writeTable(w io.Writer, rows [][]string) {
	if len(rows) == 0 {
		return
	}
	widths := make([]int, len(rows[0]))
	for _, r := range rows {
		for i, c := range r {
			if i < len(r)-1 {
				widths[i] = max(widths[i], len(c))
			}
		}
	}
	for _, r := range rows {
		var b strings.Builder
		for i, c := range r {
			if i == len(r)-1 {
				b.WriteString(c)
				break
			}
			fmt.Fprintf(&b, "%-*s  ", widths[i], c)
		}
		fmt.Fprintln(w, strings.TrimRight(b.String(), " "))
	}
}
