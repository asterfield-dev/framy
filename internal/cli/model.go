// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"math"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

var modelCmd = &Command{
	Name:    "model",
	Summary: "A model's card: its inputs, every field with its values, defaults and prices, the rules, and how to pay; read it before the first run",
	Usage:   "framy model <id or short id>",
	Example: "framy model gpt-image-2.6-flare",
	MinArgs: 1,
	MaxArgs: 1,
	Repeat:  true,
	Setup: func(fs *flag.FlagSet) Runner {
		return func(ctx context.Context, x *Exec) (any, error) {
			card, err := x.fetchCard(ctx, x.Args[0])
			if err != nil {
				return nil, err
			}
			// Written whole, the card counts as seen (gate.go).
			return cardOut(*card), nil
		}
	},
}

// checkModelRef refuses a model id that cannot be one: the catalog's ids
// are a maker and a name ("google/veo-3.1"), short ids the name alone, of
// letters, digits and . _ - : + ~. It keeps a path out of the card's URL.
func checkModelRef(id string) error {
	ok := id != ""
	for _, seg := range strings.Split(id, "/") {
		if seg == "" || seg == "." || seg == ".." {
			ok = false
		}
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-:+~", r)) {
			ok = false
		}
	}
	if !ok {
		return usageError("%q is not a model id; framy models lists them", id).hint("framy models")
	}
	return nil
}

// modelPath is the card's route; an id's slash stays a slash.
func modelPath(id string) string {
	segs := strings.Split(id, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return agentapi.PathPrefix + "models/" + strings.Join(segs, "/")
}

// cardOut is a model's card as framy model prints it; as JSON it is the
// card itself.
type cardOut agentapi.Card

// printedCards: as JSON the card is the data, whole.
func (c cardOut) printedCards() []*agentapi.Card {
	card := agentapi.Card(c)
	return []*agentapi.Card{&card}
}

func (c cardOut) writeText(w io.Writer) {
	card := agentapi.Card(c)
	writeCardText(w, &card)
}

// writeCardText writes a whole card for a person or an agent reading text:
// every input, field, rule and way to pay, nothing left out. It is what
// makes a card printed in text: written to the output's printer, the card
// counts as seen once the output is written (Output.ok), so the card the
// gate records is the card the text showed.
func writeCardText(w io.Writer, c *agentapi.Card) {
	if p, ok := w.(*printer); ok {
		p.cards = append(p.cards, c)
	}
	title := c.Name
	if title == "" {
		title = c.ID
	}
	ids := c.ID
	if c.ShortID != "" && c.ShortID != c.ID {
		ids += ", short id " + c.ShortID
	}
	fmt.Fprintf(w, "%s (%s)\n", title, ids)
	what := c.Kind
	if c.Maker != "" {
		what += " by " + c.Maker
	}
	if c.Note != "" {
		what += ". " + c.Note
	}
	fmt.Fprintln(w, what)
	if c.Description != "" {
		fmt.Fprintln(w, c.Description)
	}
	price := "at the defaults: " + estimateText(c.Price)
	if c.TypicalSeconds > 0 {
		price += "; typically " + secondsText(c.TypicalSeconds)
	}
	fmt.Fprintln(w, price)
	if d := estimateDetail(c.Price); d != "" {
		fmt.Fprintf(w, "  %s\n", d)
	}
	if marks := modelMarks(c.ModelInfo); len(marks) > 0 {
		fmt.Fprintln(w, strings.Join(marks, "; "))
	}
	if c.Successor != "" && c.Successor != c.Outdated {
		fmt.Fprintf(w, "successor: %s\n", c.Successor)
	}
	fmt.Fprintf(w, "card version %s\n", orDefault(c.CardVersion, "none"))

	fmt.Fprintln(w, "\npay with")
	if len(c.Pay) == 0 {
		fmt.Fprintln(w, "  nothing: no source can pay for this model now")
	}
	rows := [][]string{}
	for _, p := range c.Pay {
		rows = append(rows, []string{"  " + p.Source, paySourceText(p)})
	}
	writeTable(w, rows)

	fmt.Fprintln(w, "\ninputs")
	if len(c.Inputs) == 0 {
		fmt.Fprintln(w, "  none: the prompt alone")
	}
	rows = rows[:0]
	for _, in := range c.Inputs {
		rows = append(rows, []string{"  " + flagOf(in.Role), in.Media, inputText(in)})
	}
	writeTable(w, rows)

	if s := c.Speaking; s != nil && (s.MaxChars > 0 || len(s.Languages) > 0) {
		fmt.Fprintln(w, "\nspeaking")
		if s.MaxChars > 0 {
			fmt.Fprintf(w, "  a run reads at most %d characters\n", s.MaxChars)
		}
		if len(s.Languages) > 0 {
			fmt.Fprintf(w, "  languages: %s\n", strings.Join(s.Languages, ", "))
		}
	}

	fmt.Fprintln(w, "\nfields")
	if len(c.Fields) == 0 {
		fmt.Fprintln(w, "  none")
	}
	for _, f := range c.Fields {
		writeCardField(w, f)
	}

	if len(c.Combos) > 0 {
		fmt.Fprintln(w, "\ncombos: only these combinations of their values exist")
		for _, combo := range c.Combos {
			fmt.Fprintf(w, "  %s\n", comboText(combo))
		}
	}
	if len(c.Rules) > 0 {
		fmt.Fprintln(w, "\nrules")
		for _, r := range c.Rules {
			fmt.Fprintf(w, "  %s\n", r)
		}
	}
	if len(c.Unmapped) > 0 {
		fmt.Fprintln(w, "\nnot mapped yet, so a run cannot set them")
		fmt.Fprintf(w, "  %s\n", strings.Join(c.Unmapped, ", "))
	}
	if c.Example != "" {
		fmt.Fprintf(w, "\nexample\n  %s\n", c.Example)
	}
}

// writeCardField writes one field: its flag and values, then its default,
// its price and when it applies.
func writeCardField(w io.Writer, f agentapi.CardField) {
	values := ""
	switch {
	case f.Type == "boolean":
		values = "true or false"
	case len(f.Values) > 0:
		values = joinValues(f.Values, ", ")
	case f.Min != nil || f.Max != nil:
		values = rangeText(f.Min, f.Max)
		if f.Type == "integer" {
			values += ", whole"
		}
	case f.Type == "text":
		values = "text"
	default:
		values = f.Type
	}
	fmt.Fprintf(w, "  %s  %s\n", flagOf(f.Name), values)
	var notes []string
	if f.Required {
		notes = append(notes, "required")
	} else {
		notes = append(notes, defaultText(f))
	}
	if f.Pricing {
		notes = append(notes, "changes the price")
	}
	if len(f.Sources) > 0 {
		notes = append(notes, "only with --pay "+orList(f.Sources))
	}
	if len(f.Only) > 0 {
		notes = append(notes, onlyText(f.Only))
	}
	fmt.Fprintf(w, "      %s\n", strings.Join(notes, "; "))
	if p := pricesText(f); p != "" {
		fmt.Fprintf(w, "      prices: %s\n", p)
	}
}

// defaultText says what a field becomes when a run leaves it, and why.
func defaultText(f agentapi.CardField) string {
	v := valueText(f.Default)
	switch f.DefaultFrom {
	case agentapi.SetByProvider:
		return "when not set, framy sends nothing and the provider decides"
	case agentapi.SetByInput:
		if f.Default == nil {
			return "default from the first input"
		}
		return "default from the first input, else " + v
	case agentapi.SetByPlan:
		return "default " + v + ", which the free plan locks"
	case agentapi.SetByDefault, "":
		if f.Default == nil {
			return "no default"
		}
		return "default " + v
	}
	return fmt.Sprintf("default %s (%s)", v, f.DefaultFrom)
}

// pricesText is the estimate of each value the server could price, in the
// order of the field's values, else by number.
func pricesText(f agentapi.CardField) string {
	if len(f.Prices) == 0 {
		return ""
	}
	var keys []string
	seen := map[string]bool{}
	for _, v := range f.Values {
		k := valueText(v)
		if _, ok := f.Prices[k]; ok && !seen[k] {
			keys = append(keys, k)
			seen[k] = true
		}
	}
	var rest []string
	for k := range f.Prices {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Slice(rest, func(i, j int) bool {
		a, aerr := strconv.ParseFloat(rest[i], 64)
		b, berr := strconv.ParseFloat(rest[j], 64)
		if aerr == nil && berr == nil {
			return a < b
		}
		return rest[i] < rest[j]
	})
	keys = append(keys, rest...)
	parts := make([]string, len(keys))
	for i, k := range keys {
		e := f.Prices[k]
		parts[i] = k + " " + estimateText(&e)
		if d := estimateDetail(&e); d != "" {
			parts[i] += " (" + d + ")"
		}
	}
	return strings.Join(parts, ", ")
}

// onlyText is "only with --format png, jpeg or webp".
func onlyText(only map[string][]any) string {
	names := make([]string, 0, len(only))
	for k := range only {
		names = append(names, k)
	}
	slices.Sort(names)
	parts := make([]string, len(names))
	for i, n := range names {
		vals := make([]string, len(only[n]))
		for j, v := range only[n] {
			vals[j] = valueText(v)
		}
		parts[i] = flagOf(n) + " " + orList(vals)
	}
	return "only with " + strings.Join(parts, " and ")
}

// comboText is one combination as the flags that make it.
func comboText(combo map[string]any) string {
	names := make([]string, 0, len(combo))
	for k := range combo {
		names = append(names, k)
	}
	slices.Sort(names)
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = flagOf(n) + " " + valueText(combo[n])
	}
	return strings.Join(parts, " ")
}

// inputText is how many files a role and medium takes, and their limits.
func inputText(in agentapi.CardInput) string {
	var parts []string
	switch {
	case in.Min == in.Max:
		parts = append(parts, fmt.Sprintf("exactly %d", in.Max))
	case in.Min == 0:
		parts = append(parts, fmt.Sprintf("up to %d", in.Max))
	default:
		parts = append(parts, fmt.Sprintf("%d to %d", in.Min, in.Max))
	}
	switch {
	case in.MinSecs > 0 && in.MaxSecs > 0:
		parts = append(parts, fmt.Sprintf("%s to %s s each", number(in.MinSecs), number(in.MaxSecs)))
	case in.MaxSecs > 0:
		parts = append(parts, fmt.Sprintf("up to %s s each", number(in.MaxSecs)))
	case in.MinSecs > 0:
		parts = append(parts, fmt.Sprintf("at least %s s each", number(in.MinSecs)))
	}
	if in.TotalSecs > 0 {
		parts = append(parts, fmt.Sprintf("%s s in all", number(in.TotalSecs)))
	}
	if in.MaxBytes > 0 {
		parts = append(parts, "up to "+decimalBytes(in.MaxBytes)+" each")
	}
	if in.Note != "" {
		parts = append(parts, in.Note)
	}
	return strings.Join(parts, "; ")
}

// paySourceText is one way to pay, as the card shows it.
func paySourceText(p agentapi.PaySource) string {
	var parts []string
	switch {
	case p.Source == agentapi.PayFree && p.Connected:
		parts = append(parts, "the free allowance")
	case p.Source == agentapi.PayFree:
		parts = append(parts, "the free allowance, once signed in")
	case p.Connected:
		k := "key"
		if p.Last4 != "" {
			k += " ..." + p.Last4
		}
		if p.Status != "" {
			k += " (" + p.Status + ")"
		}
		parts = append(parts, k)
	default:
		parts = append(parts, "not connected")
	}
	if p.Offer != "" {
		parts = append(parts, "offer "+p.Offer)
	}
	if len(p.Locks) > 0 {
		parts = append(parts, "locks "+comboText(p.Locks))
	}
	if len(p.Only) > 0 {
		flags := make([]string, len(p.Only))
		for i, n := range p.Only {
			flags[i] = flagOf(n)
		}
		parts = append(parts, "only this way has "+strings.Join(flags, ", "))
	}
	return strings.Join(parts, "; ")
}

// modelMarks are the words of the list and the card on a model's state.
// freeMark is the mark of a model on the free allowance.
const freeMark = "on the free allowance"

func modelMarks(m agentapi.ModelInfo) []string {
	var marks []string
	if m.Free {
		marks = append(marks, freeMark)
	}
	if m.Payable != nil {
		if *m.Payable {
			marks = append(marks, "payable now")
		} else {
			marks = append(marks, "not payable now")
		}
	}
	if m.Suggested {
		marks = append(marks, "suggested")
	}
	if m.Outdated != "" {
		marks = append(marks, "outdated by "+m.Outdated)
	}
	if m.Deprecated {
		d := "deprecated"
		if m.ShutsDown != "" {
			d += ", shuts down " + m.ShutsDown
		}
		marks = append(marks, d)
	} else if m.ShutsDown != "" {
		marks = append(marks, "shuts down "+m.ShutsDown)
	}
	return marks
}

// estimateText is an estimate's label, or "price unknown".
func estimateText(e *agentapi.Estimate) string {
	switch {
	case e == nil:
		return "price unknown"
	case e.Label != "":
		return e.Label
	case e.Kind == agentapi.EstimateUnknown:
		return "price unknown"
	}
	return usd(e.Shown)
}

// estimateDetail is what an estimate says beside its label: the listed
// price and the share taken off it, and why a price is only a floor.
func estimateDetail(e *agentapi.Estimate) string {
	if e == nil {
		return ""
	}
	var parts []string
	if e.ListUSD > 0 && e.Discount > 0 {
		parts = append(parts, fmt.Sprintf("listed at %s, %s%% off", usd(e.ListUSD), number(math.Round(e.Discount*1000)/10)))
	}
	if e.Note != "" {
		parts = append(parts, e.Note)
	}
	return strings.Join(parts, "; ")
}

// secondsText is a typical time: "~45 s", "~3 min".
func secondsText(s int) string {
	if s < 90 {
		return fmt.Sprintf("~%d s", s)
	}
	return fmt.Sprintf("~%d min", (s+30)/60)
}

// flagOf is a field's or a role's flag: input_detail is --input-detail.
func flagOf(name string) string { return "--" + strings.ReplaceAll(name, "_", "-") }

// valueText is a value of a field as it is typed on the command line.
func valueText(v any) string {
	switch x := v.(type) {
	case nil:
		return "none"
	case string:
		return x
	case float64:
		return number(x)
	case bool:
		return strconv.FormatBool(x)
	}
	return fmt.Sprint(v)
}

func joinValues(vs []any, sep string) string {
	parts := make([]string, len(vs))
	for i, v := range vs {
		parts[i] = valueText(v)
	}
	return strings.Join(parts, sep)
}

// number writes a number without a needless fraction: 8, 1.5.
func number(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// orList is "a", "a or b", "a, b or c".
func orList(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " or " + items[len(items)-1]
}

// decimalBytes is a limit as a provider writes it: 200 MB, 52.4 MB.
func decimalBytes(n int64) string {
	for _, u := range []struct {
		size float64
		name string
	}{{1e9, "GB"}, {1e6, "MB"}, {1e3, "kB"}} {
		if float64(n) >= u.size {
			return number(math.Round(float64(n)/u.size*10)/10) + " " + u.name
		}
	}
	return fmt.Sprintf("%d B", n)
}
