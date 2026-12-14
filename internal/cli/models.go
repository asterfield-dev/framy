// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/shellarg"
)

var modelsCmd = &Command{
	Name:    "models",
	Summary: "The models, one line each: what it does, its price at the defaults, its weight and limits; filtered, searched and sorted",
	Usage:   "framy models [--kind image|video|speech] [--can <ability|role|field>,...] [--search <words>] [--language uk] [--max-usd 0.10] [--sort price|time|name] [--all] [--full]",
	Example: "framy models --search depth",
	Repeat:  true,
	Setup: func(fs *flag.FlagSet) Runner {
		mf := addModelFilter(fs)
		sortBy := fs.String("sort", "", "order by price (an unknown price last), time or name; by kind, maker and family when not set")
		all := fs.Bool("all", false, "outdated and deprecated models too, which are left out otherwise")
		full := fs.Bool("full", false, "everything the server says of each model: its fields, the price in parts, the card's version")
		return func(ctx context.Context, x *Exec) (any, error) {
			q, err := mf.query()
			if err != nil {
				return nil, err
			}
			switch *sortBy {
			case "", "price", "time", "name":
			default:
				f := usageError("--sort is price, time or name, not %q", *sortBy)
				f.Field, f.Allowed = "sort", []any{"price", "time", "name"}
				return nil, f
			}
			if *sortBy != "" {
				q.Set("sort", *sortBy)
			}
			ms, err := x.listModels(ctx, q)
			if err != nil {
				return nil, err
			}
			older := 0
			if !*all {
				now := slices.DeleteFunc(slices.Clone(ms.Models), func(m agentapi.ModelSummary) bool { return staleness(m.ModelInfo) > 0 })
				// Where only older ones fit, they are the answer.
				if len(now) > 0 {
					older, ms.Models = len(ms.Models)-len(now), now
				}
			}
			if *full {
				return modelsFull(*ms), nil
			}
			out := modelsOut{Models: make([]agentapi.ModelBrief, 0, len(ms.Models)), Older: older}
			for _, m := range ms.Models {
				out.Models = append(out.Models, briefOf(m))
			}
			return out, nil
		}
	},
}

// modelFilter is the filter flags framy models and framy pick share; the
// server applies them (GET models).
type modelFilter struct {
	kind   string
	can    string
	search string
	maxUSD string
	lang   string
}

func addModelFilter(fs *flag.FlagSet) *modelFilter {
	var m modelFilter
	fs.StringVar(&m.kind, "kind", "", "image, video or speech")
	fs.StringVar(&m.can, "can", "", "what a model must do or take, comma-separated: an ability ("+abilityNames()+"), a role (start,end) or a field (sound); framy fields says what each means")
	fs.StringVar(&m.search, "search", "", "`words` to find in a model's names, maker, note, description and what it does; every word must be there")
	fs.StringVar(&m.maxUSD, "max-usd", "", "only models whose run at the defaults costs at most this many dollars; a model whose price is unknown is left out")
	fs.StringVar(&m.lang, "language", "", "only voices that speak this language, by its tag (uk, be, pt-BR); a voice whose maker lists no languages stays")
	return &m
}

// query is the filter as GET models' query, or a usage error.
func (m *modelFilter) query() (url.Values, error) {
	q := url.Values{}
	switch m.kind {
	case "":
	case agentapi.KindImage, agentapi.KindVideo, agentapi.KindSpeech:
		q.Set("kind", m.kind)
	default:
		f := usageError("--kind is image, video or speech, not %q", m.kind)
		f.Field, f.Allowed = "kind", []any{agentapi.KindImage, agentapi.KindVideo, agentapi.KindSpeech}
		return nil, f
	}
	if m.can != "" {
		var names []string
		for _, n := range strings.Split(m.can, ",") {
			if n = strings.TrimSpace(n); n != "" {
				names = append(names, n)
			}
		}
		q.Set("can", strings.Join(names, ","))
	}
	if words := strings.TrimSpace(m.search); words != "" {
		q.Set("search", words)
	}
	if m.lang != "" {
		q.Set("language", m.lang)
	}
	if m.maxUSD != "" {
		v, err := strconv.ParseFloat(strings.TrimPrefix(m.maxUSD, "$"), 64)
		if err != nil || v < 0 || math.IsInf(v, 0) || math.IsNaN(v) {
			f := usageError("--max-usd is a number of dollars, 0 or more, such as 0.25, not %q", m.maxUSD)
			f.Field, f.Min = "max_usd", ptr(0.0)
			return nil, f
		}
		q.Set("max_usd", strconv.FormatFloat(v, 'f', -1, 64))
	}
	return q, nil
}

// listModels is GET models. Anyone may ask; with a token each line says
// whether the person can pay for it now.
func (x *Exec) listModels(ctx context.Context, q url.Values) (*agentapi.Models, error) {
	c, err := x.Client()
	if err != nil {
		return nil, err
	}
	var ms agentapi.Models
	if err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: agentapi.PathPrefix + "models", Auth: client.Bearer, Query: q}, &ms); err != nil {
		return nil, err
	}
	normModels(&ms)
	return &ms, nil
}

func abilityNames() string {
	names := make([]string, len(agentapi.Abilities))
	for i, a := range agentapi.Abilities {
		names[i] = a.Name
	}
	return strings.Join(names, ", ")
}

// briefOf is a line of the list in as few words as a choice needs.
func briefOf(m agentapi.ModelSummary) agentapi.ModelBrief {
	b := agentapi.ModelBrief{
		ID: modelName(m.ModelInfo), Kind: m.Kind, Price: estimateText(m.Price), USDPerSecond: m.USDPerSecond,
		Weight: m.Weight, Does: list(m.Does), Takes: m.Roles, UpTo: reachText(m.UpTo), TypicalSeconds: m.TypicalSeconds,
		Note: m.Note, Payable: m.Payable, Outdated: m.Outdated, Deprecated: m.Deprecated, ShutsDown: m.ShutsDown,
	}
	if _, known := knownPrice(m.Price); known && m.PriceFor != "" {
		b.Price += " for " + m.PriceFor
	}
	return b
}

// reachText is the most a model makes or takes: "4K, 30 s, 14 refs".
func reachText(r *agentapi.Reach) string {
	if r == nil {
		return ""
	}
	var parts []string
	if r.Res != "" {
		parts = append(parts, r.Res)
	}
	if r.Seconds > 0 {
		parts = append(parts, number(r.Seconds)+" s")
	}
	if r.InputSeconds > 0 {
		parts = append(parts, "a source of "+number(r.InputSeconds)+" s")
	}
	if r.Refs > 0 {
		parts = append(parts, plural(r.Refs, "ref"))
	}
	if r.Chars > 0 {
		parts = append(parts, strconv.Itoa(r.Chars)+" characters")
	}
	return strings.Join(parts, ", ")
}

// modelsOut is what framy models prints: a short line per model.
type modelsOut agentapi.ModelsBrief

func (m modelsOut) writeText(w io.Writer) {
	if len(m.Models) == 0 {
		fmt.Fprintln(w, "No model fits the filters.")
		return
	}
	writeModelRows(w, m.Models, briefMarks)
	if m.Older > 0 {
		fmt.Fprintf(w, "\n%s left out; --all lists them too.\n", plural(m.Older, "older model"))
	}
	fmt.Fprintln(w, "\nframy model <id> shows a model's card, which a first run needs.")
}

// modelsFull is GET models whole, with --full.
type modelsFull agentapi.Models

func (m modelsFull) writeText(w io.Writer) {
	short := modelsOut{}
	for _, s := range m.Models {
		short.Models = append(short.Models, briefOf(s))
	}
	short.writeText(w)
}

// writeModelRows writes a line per model: id, kind, weight, price, typical
// time, what it does, and a last column.
func writeModelRows(w io.Writer, models []agentapi.ModelBrief, last func(agentapi.ModelBrief) string) {
	rows := make([][]string, 0, len(models))
	for _, m := range models {
		typical := "-"
		if m.TypicalSeconds > 0 {
			typical = secondsText(m.TypicalSeconds)
		}
		rows = append(rows, []string{m.ID, m.Kind, orDefault(m.Weight, "-"), m.Price, typical, strings.Join(m.Does, " "), last(m)})
	}
	writeTable(w, rows)
}

// briefMarks are the marks of a line beside its figures.
func briefMarks(m agentapi.ModelBrief) string {
	marks := modelMarks(agentapi.ModelInfo{Payable: m.Payable, Outdated: m.Outdated, Deprecated: m.Deprecated, ShutsDown: m.ShutsDown})
	if m.UpTo != "" {
		marks = append([]string{"up to " + m.UpTo}, marks...)
	}
	return strings.Join(marks, ", ")
}

// modelName is the short id, else the id.
func modelName(m agentapi.ModelInfo) string { return orDefault(m.ShortID, m.ID) }

var pickCmd = &Command{
	Name:    "pick",
	Summary: "A few models that fit a need, spread from the cheapest to the dearest, each with facts to choose by; framy puts none forward",
	Usage:   "framy pick [--kind image|video|speech] [--can <ability|role|field>,...] [--search <words>] [--language uk] [--max-usd 0.50] [--fast] [--limit 5] [--full]",
	Example: "framy pick --kind video --can start,end --max-usd 1",
	Repeat:  true,
	Setup: func(fs *flag.FlagSet) Runner {
		mf := addModelFilter(fs)
		fast := fs.Bool("fast", false, "the need is speed: the fastest typical time first, before what you can pay for now, and each reason gives the time")
		limit := fs.Int("limit", 5, "how many models at most")
		full := fs.Bool("full", false, "everything the server says of each model as well, under model")
		return func(ctx context.Context, x *Exec) (any, error) {
			q, err := mf.query()
			if err != nil {
				return nil, err
			}
			if *limit < 1 {
				f := usageError("--limit is 1 or more, not %d", *limit)
				f.Field, f.Min = "limit", ptr(1.0)
				return nil, f
			}
			ms, err := x.listModels(ctx, q)
			if err != nil {
				return nil, err
			}
			models := ms.Models
			if mf.search == "" {
				models = forNeed(models, strings.Split(q.Get("can"), ","))
			}
			out := pick(models, *fast, *limit)
			if len(out.Picks) > 0 {
				out.Next = "framy " + shellarg.Join(x.Env.GOOS, mf.again())
			}
			if !*full {
				for i := range out.Picks {
					out.Picks[i].Model = nil
				}
			}
			return out, nil
		}
	},
}

// again is framy models with the filter as the command gave it.
func (m *modelFilter) again() []string {
	args := []string{"models"}
	for _, f := range []struct{ name, value string }{
		{"kind", m.kind}, {"can", m.can}, {"search", m.search}, {"language", m.lang}, {"max-usd", m.maxUSD},
	} {
		if f.value != "" {
			args = append(args, "--"+f.name, f.value)
		}
	}
	return args
}

// forNeed leaves out the tools nobody asked for: a model that only works on
// a file of the person's fits a need that names what it does, and is no
// answer to "a picture".
func forNeed(models []agentapi.ModelSummary, can []string) []agentapi.ModelSummary {
	return slices.DeleteFunc(slices.Clone(models), func(m agentapi.ModelSummary) bool {
		if len(m.Does) == 0 || slices.Contains(m.Does, agentapi.DoesCreate) {
			return false
		}
		return !slices.ContainsFunc(can, func(c string) bool {
			c = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(c)), "-", "_")
			return slices.Contains(m.Does, c) || c == agentapi.RoleSource || c == agentapi.RoleStart && slices.Contains(m.Does, agentapi.DoesAnimate)
		})
	})
}

// pickOut is framy pick's answer.
type pickOut agentapi.Picks

// costOf is the figure two models of a kind compare by: a video's price by
// the second, else the price at the defaults.
func costOf(m agentapi.ModelSummary) (float64, bool) {
	if m.USDPerSecond > 0 {
		return m.USDPerSecond, true
	}
	return knownPrice(m.Price)
}

// pick chooses among the models that fit, by one rule for all of them
// (docs/agents.md, Choosing a model). With fast, the shortest typical time
// comes first, and an unknown time last. Otherwise the current models the
// person can pay for now are laid out by price and cut into limit parts, and
// each part gives one: of a family not given yet, then the one that does and
// takes the most kinds of things, then the first of the list, which is the
// newest of its family. The cheapest is always one of them. Those that cannot be paid for now fill the places left, and
// then the outdated.
func pick(models []agentapi.ModelSummary, fast bool, limit int) pickOut {
	out := pickOut{Picks: []agentapi.Pick{}, Fit: len(models)}
	if len(models) == 0 {
		return out
	}
	order := make(map[string]int, len(models))
	for i, m := range models {
		order[m.ID] = i
	}
	byCost := func(a, b agentapi.ModelSummary) int {
		pa, oka := costOf(a)
		pb, okb := costOf(b)
		return cmp.Or(lastUnknown(pa, pb, oka, okb), cmp.Compare(order[a.ID], order[b.ID]))
	}
	tier := func(m agentapi.ModelSummary) int { return staleness(m.ModelInfo)*3 + payRank(m.Payable) }
	var chosen []agentapi.ModelSummary
	if fast {
		chosen = slices.Clone(models)
		slices.SortStableFunc(chosen, func(a, b agentapi.ModelSummary) int {
			return cmp.Or(
				lastUnknown(float64(a.TypicalSeconds), float64(b.TypicalSeconds), a.TypicalSeconds > 0, b.TypicalSeconds > 0),
				cmp.Compare(tier(a), tier(b)), byCost(a, b))
		})
		chosen = chosen[:min(limit, len(chosen))]
	} else {
		tiers := map[int][]agentapi.ModelSummary{}
		for _, m := range models {
			tiers[tier(m)] = append(tiers[tier(m)], m)
		}
		for _, t := range slices.Sorted(maps.Keys(tiers)) {
			if left := limit - len(chosen); left > 0 {
				part := tiers[t]
				slices.SortStableFunc(part, byCost)
				chosen = append(chosen, spread(part, left, order)...)
			}
		}
	}

	// What the prices compare with: the cheapest of the kind among those
	// that come first, current and payable now where there are any.
	first := map[string]int{}
	for _, m := range models {
		if t, ok := first[m.Kind]; !ok || tier(m) < t {
			first[m.Kind] = tier(m)
		}
	}
	cheapest, fastest := map[string]float64{}, math.Inf(1)
	for _, m := range models {
		if p, ok := costOf(m); ok && tier(m) == first[m.Kind] {
			if c, had := cheapest[m.Kind]; !had || p < c {
				cheapest[m.Kind] = p
			}
		}
		if m.TypicalSeconds > 0 {
			fastest = min(fastest, float64(m.TypicalSeconds))
		}
	}
	several := len(models) > 1
	for _, m := range chosen {
		var why []string
		isFastest := several && m.TypicalSeconds > 0 && float64(m.TypicalSeconds) == fastest
		if fast {
			// Speed is the need, so the reason starts with it.
			if m.TypicalSeconds > 0 {
				why = append(why, "typically "+secondsText(m.TypicalSeconds))
			} else {
				why = append(why, "typical time unknown")
			}
		}
		if isFastest {
			why = append(why, "fastest that fits")
		}
		p, ok := costOf(m)
		low, compared := cheapest[m.Kind]
		switch {
		case !ok:
			why = append(why, "price not known before the run")
		case !several || !compared:
		case p == low && tier(m) == first[m.Kind]:
			why = append(why, "cheapest that fits")
		case p < low:
			why = append(why, "cheaper still")
		case low > 0:
			why = append(why, strconv.FormatFloat(p/low, 'f', 1, 64)+"x the cheapest")
		}
		for _, mark := range modelMarks(m.ModelInfo) {
			if mark != "payable now" {
				why = append(why, mark)
			}
		}
		out.Picks = append(out.Picks, agentapi.Pick{ModelBrief: briefOf(m), Reason: strings.Join(why, "; "), Model: &m})
	}
	return out
}

// spread chooses n of models, which are in order of price: the cheapest, and
// one of each of the n-1 parts the rest is cut into.
func spread(models []agentapi.ModelSummary, n int, order map[string]int) []agentapi.ModelSummary {
	if len(models) <= n {
		return models
	}
	out := []agentapi.ModelSummary{models[0]}
	given := map[string]bool{familyOf(models[0]): true}
	rest := models[1:]
	for i := range n - 1 {
		part := rest[i*len(rest)/(n-1) : (i+1)*len(rest)/(n-1)]
		best := slices.MinFunc(part, func(a, b agentapi.ModelSummary) int {
			breadth := func(m agentapi.ModelSummary) int { return len(m.Does) + len(m.Roles) }
			return cmp.Or(
				cmp.Compare(boolRank(given[familyOf(a)]), boolRank(given[familyOf(b)])),
				-cmp.Compare(breadth(a), breadth(b)),
				cmp.Compare(order[a.ID], order[b.ID]),
			)
		})
		given[familyOf(best)] = true
		out = append(out, best)
	}
	return out
}

// familyOf is the line a model is of, itself for one that stands alone.
func familyOf(m agentapi.ModelSummary) string { return orDefault(m.Family, m.ID) }

func (p pickOut) writeText(w io.Writer) {
	if len(p.Picks) == 0 {
		fmt.Fprintln(w, "No model fits the need; try fewer things in --can, or a higher --max-usd.")
		return
	}
	lines := make([]agentapi.ModelBrief, len(p.Picks))
	why := map[string]string{}
	for i, l := range p.Picks {
		lines[i], why[l.ID] = l.ModelBrief, l.Reason
	}
	writeModelRows(w, lines, func(m agentapi.ModelBrief) string { return why[m.ID] })
	if more := p.Fit - len(p.Picks); more > 0 {
		fmt.Fprintf(w, "\n%d more fit. These are spread over the prices; none is framy's favourite.\n", more)
	}
	fmt.Fprintf(w, "\nall of them: %s\n", p.Next)
}

// staleness puts current models first, then outdated ones, then the
// deprecated and those about to shut down.
func staleness(m agentapi.ModelInfo) int {
	switch {
	case m.Deprecated || m.ShutsDown != "":
		return 2
	case m.Outdated != "":
		return 1
	}
	return 0
}

// payRank puts payable now first, then unknown (nobody signed in), then
// not payable.
func payRank(p *bool) int {
	switch {
	case p == nil:
		return 1
	case *p:
		return 0
	}
	return 2
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// knownPrice is the figure a price shows, unless it is unknown.
func knownPrice(e *agentapi.Estimate) (float64, bool) {
	if e == nil || e.Kind == agentapi.EstimateUnknown {
		return 0, false
	}
	return e.Shown, true
}

// lastUnknown compares two figures, a missing one after every known one.
func lastUnknown(a, b float64, aok, bok bool) int {
	switch {
	case aok && !bok:
		return -1
	case !aok && bok:
		return 1
	case !aok:
		return 0
	}
	return cmp.Compare(a, b)
}
