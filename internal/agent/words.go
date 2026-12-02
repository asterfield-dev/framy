// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/fx"
	"github.com/asterfield-dev/framy/internal/price"
)

// estimateOf is an estimate as the agent API writes it, in USD, labelled
// in English as the site's quote labels it.
func estimateOf(e price.Estimate) agentapi.Estimate {
	out := agentapi.Estimate{Kind: string(e.Kind), USD: dollars(e.USD), MaxUSD: dollars(max(e.MaxUSD, e.USD)), Note: e.Note}
	if e.Free {
		return agentapi.Estimate{Kind: agentapi.EstimateExact, Label: "free"}
	}
	switch e.Kind {
	case price.Unknown:
		out.Label = "known after the run"
		return out
	case price.UpTo:
		out.Shown, out.Label = out.MaxUSD, "up to "+usd(out.MaxUSD)
	case price.About:
		out.Shown, out.Label = out.USD, "about "+usd(out.USD)
	case price.From:
		out.Shown, out.Label = out.USD, "from "+usd(out.USD)
	default:
		out.Shown, out.Label = out.USD, usd(out.USD)
	}
	if e.Discount > 0 {
		// The share off the figure shown, as the site's quote says it: less
		// than the route's where part of it is at a rate the discount leaves
		// out, none where all of it is.
		list := dollars(e.ListUSD)
		if e.Kind == price.UpTo {
			list = dollars(e.ListMaxUSD)
		}
		off := 1 - out.Shown/list
		if math.Abs(off-e.Discount) < 1e-9 {
			off = e.Discount
		}
		if list > 0 && off >= 0.005 {
			out.Discount, out.ListUSD = off, list
		}
	}
	return out
}

func usd(x float64) string { return fx.Format(x, fx.USD, "en") }

// dollars drops the noise of float sums, 2.4000000000000004, and never
// rounds a price down: it goes up to the next billionth of a dollar. Zero
// is +0, never the -0 the rounding gives it.
func dollars(x float64) float64 {
	if x <= 0 {
		return 0
	}
	return math.Ceil(x*1e9-1e-6) / 1e9
}

// rule is a sentence of a card and the sources it holds for.
type rule struct {
	text    string
	sources []string
}

func addRule(rules []rule, text, source string) []rule {
	i := slices.IndexFunc(rules, func(r rule) bool { return r.text == text })
	if i < 0 {
		return append(rules, rule{text: text, sources: []string{source}})
	}
	if !slices.Contains(rules[i].sources, source) {
		rules[i].sources = append(rules[i].sources, source)
	}
	return rules
}

// sentences writes the rules, each naming its sources unless it holds for
// all total of them; a total below 0 names them always.
func sentences(rules []rule, total int) []string {
	var out []string
	for _, r := range rules {
		if len(r.sources) == total {
			out = append(out, r.text)
			continue
		}
		with := "With " + payFlags(r.sources)
		if rest, ok := strings.CutPrefix(r.text, "With "); ok {
			out = append(out, with+" and "+rest)
			continue
		}
		out = append(out, with+", "+lowerFirst(r.text))
	}
	return out
}

func lowerFirst(s string) string {
	r := []rune(s)
	if len(r) > 1 && unicode.IsUpper(r[0]) && unicode.IsLower(r[1]) {
		r[0] = unicode.ToLower(r[0])
	}
	return string(r)
}

// payFlags names sources as the CLI chooses them: "--pay openai".
func payFlags(sources []string) string {
	return "--pay " + strings.Join(sources, " or --pay ")
}

// flagOf is the CLI's flag of a field or a role: --input-detail.
func flagOf(name string) string { return "--" + strings.ReplaceAll(name, "_", "-") }

// word writes a value as a card's sentence and a price's key say it.
func word(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return number(x)
	case int:
		return strconv.Itoa(x)
	case bool:
		return strconv.FormatBool(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func number(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }

// orWords lists values as a sentence does: "a", "a or b", "a, b or c".
func orWords(values []any) string {
	words := make([]string, len(values))
	for i, v := range values {
		words[i] = word(v)
	}
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " or " + words[len(words)-1]
}

// secondsWords lists lengths: "8", "8 or 10", and a run of whole seconds as
// a range, "3 to 10".
func secondsWords(d []float64) string {
	if len(d) > 2 && slices.IsSorted(d) && d[len(d)-1]-d[0] == float64(len(d)-1) && d[0] == math.Trunc(d[0]) {
		return number(d[0]) + " to " + number(d[len(d)-1])
	}
	values := make([]any, len(d))
	for i, x := range d {
		values[i] = x
	}
	return orWords(values)
}

func sameJSON(a, b any) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && string(x) == string(y)
}

// sortedJSON is a set of values to compare with another.
func sortedJSON(values []any) []string {
	out := make([]string, len(values))
	for i, v := range values {
		b, _ := json.Marshal(v)
		out[i] = string(b)
	}
	slices.Sort(out)
	return out
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
}
