// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
)

var modelsCmd = &Command{
	Name:    "models",
	Summary: "The models, one line each: price at the defaults, typical time, free, payable; filtered and sorted",
	Usage:   "framy models [--kind image|video|speech] [--can start,end,sound] [--language uk] [--free] [--max-usd 0.10] [--sort price|time|name]",
	Example: "framy models --kind video --can start,end --sort price",
	Repeat:  true,
	Setup: func(fs *flag.FlagSet) Runner {
		mf := addModelFilter(fs)
		sortBy := fs.String("sort", "", "order by price (an unknown price last), time or name; the catalog's suggestions first when not set")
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
			return modelsOut(*ms), nil
		}
	},
}

// modelFilter is the filter flags framy models and framy pick share; the
// server applies them (GET models).
type modelFilter struct {
	kind   string
	can    string
	free   bool
	maxUSD string
	lang   string
}

func addModelFilter(fs *flag.FlagSet) *modelFilter {
	var m modelFilter
	fs.StringVar(&m.kind, "kind", "", "image, video or speech")
	fs.StringVar(&m.can, "can", "", "roles and fields a model must have, by name and comma-separated: start,end,sound (framy fields lists them)")
	fs.BoolVar(&m.free, "free", false, "only models on the free allowance")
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
	if m.free {
		q.Set("free", "true")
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

// modelsOut is GET models as framy models prints it.
type modelsOut agentapi.Models

func (m modelsOut) writeText(w io.Writer) {
	if len(m.Models) == 0 {
		fmt.Fprintln(w, "No model fits the filters.")
		return
	}
	rows := make([][]string, 0, len(m.Models))
	for _, s := range m.Models {
		rows = append(rows, modelRow(s, strings.Join(modelMarks(s.ModelInfo), ", ")))
	}
	writeTable(w, rows)
	fmt.Fprintln(w, "\nframy model <id> shows a model's card, which a first run needs.")
}

// modelRow is a model's line: short id, kind, price, typical time and a
// last column.
func modelRow(s agentapi.ModelSummary, last string) []string {
	typical := "-"
	if s.TypicalSeconds > 0 {
		typical = secondsText(s.TypicalSeconds)
	}
	return []string{modelName(s.ModelInfo), s.Kind, estimateText(s.Price), typical, last}
}

// modelName is the short id, else the id.
func modelName(m agentapi.ModelInfo) string { return orDefault(m.ShortID, m.ID) }

var pickCmd = &Command{
	Name:    "pick",
	Summary: "Models that fit a need, best first, each with a reason from the list's data",
	Usage:   "framy pick [--kind image|video|speech] [--can start,end,sound] [--language uk] [--max-usd 0.50] [--fast] [--free] [--limit 5]",
	Example: "framy pick --kind video --can start,end --max-usd 1",
	Repeat:  true,
	Setup: func(fs *flag.FlagSet) Runner {
		mf := addModelFilter(fs)
		fast := fs.Bool("fast", false, "the need is speed: the fastest typical time first, before what you can pay for now, and each reason gives the time")
		limit := fs.Int("limit", 5, "how many models at most")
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
			return pick(ms.Models, *fast, *limit), nil
		}
	},
}

// pickOut is framy pick's answer.
type pickOut agentapi.Picks

// pick ranks the models that fit. With fast, the shortest typical time
// comes first, and an unknown time last. Otherwise, and among equal times,
// those that are current and that the person can pay for now come first,
// then the catalog's suggestions, the free allowance's models and the
// cheapest. The server's order (its suggestions first) settles the rest.
func pick(models []agentapi.ModelSummary, fast bool, limit int) pickOut {
	ranked := slices.Clone(models)
	order := make(map[string]int, len(models))
	for i, m := range models {
		order[m.ID] = i
	}
	slices.SortStableFunc(ranked, func(a, b agentapi.ModelSummary) int {
		if fast {
			if c := lastUnknown(float64(a.TypicalSeconds), float64(b.TypicalSeconds), a.TypicalSeconds > 0, b.TypicalSeconds > 0); c != 0 {
				return c
			}
		}
		pa, pka := knownPrice(a.Price)
		pb, pkb := knownPrice(b.Price)
		return cmp.Or(
			cmp.Compare(staleness(a.ModelInfo), staleness(b.ModelInfo)),
			cmp.Compare(payRank(a.Payable), payRank(b.Payable)),
			-cmp.Compare(boolRank(a.Suggested), boolRank(b.Suggested)),
			-cmp.Compare(boolRank(a.Free), boolRank(b.Free)),
			lastUnknown(pa, pb, pka, pkb),
			cmp.Compare(order[a.ID], order[b.ID]),
		)
	})

	// The cheapest and the fastest of all that fit, when they can be told,
	// and the cheapest current model a key pays for: the free allowance
	// runs out, and that model must not hide behind the suggestions. An
	// outdated or deprecated one keeps its place at the end.
	cheapest, fastest, cheapestKey := math.Inf(1), math.Inf(1), math.Inf(1)
	keyAt := -1
	for i, m := range ranked {
		if p, ok := knownPrice(m.Price); ok {
			cheapest = min(cheapest, p)
			if onKey(m) && staleness(m.ModelInfo) == 0 && p < cheapestKey {
				cheapestKey, keyAt = p, i
			}
		}
		if m.TypicalSeconds > 0 {
			fastest = min(fastest, float64(m.TypicalSeconds))
		}
	}
	several := len(ranked) > 1
	shown := ranked[:min(limit, len(ranked))]
	if keyAt >= len(shown) && len(shown) > 1 {
		// It takes the last place.
		shown = append(slices.Clone(shown[:len(shown)-1]), ranked[keyAt])
	}
	out := pickOut{Picks: []agentapi.Pick{}, Fit: len(ranked)}
	for _, m := range shown {
		var why []string
		isFastest := several && m.TypicalSeconds > 0 && float64(m.TypicalSeconds) == fastest
		if fast {
			// Speed is the need, so the reason starts with it.
			if m.TypicalSeconds > 0 {
				why = append(why, "typically "+secondsText(m.TypicalSeconds))
			} else {
				why = append(why, "typical time unknown")
			}
			if isFastest {
				why = append(why, "fastest that fits")
			}
		}
		if m.Suggested {
			why = append(why, "suggested by framy")
		}
		if p, ok := knownPrice(m.Price); ok && several && p == cheapest {
			why = append(why, "cheapest that fits")
		} else if ok && several && onKey(m) && staleness(m.ModelInfo) == 0 && p == cheapestKey {
			why = append(why, "cheapest that fits on a key")
		}
		if !fast && isFastest {
			why = append(why, "fastest that fits")
		}
		for _, mark := range modelMarks(m.ModelInfo) {
			switch mark {
			case "suggested":
			case freeMark:
				why = append(why, freeReason(m))
			default:
				why = append(why, mark)
			}
		}
		out.Picks = append(out.Picks, agentapi.Pick{ModelSummary: m, Reason: strings.Join(why, "; ")})
	}
	if len(out.Picks) > 0 {
		out.Next = "framy model " + modelName(out.Picks[0].ModelInfo)
	}
	normPicks((*agentapi.Picks)(&out))
	return out
}

func (p pickOut) writeText(w io.Writer) {
	if len(p.Picks) == 0 {
		fmt.Fprintln(w, "No model fits the need; try fewer roles and fields in --can, or a higher --max-usd.")
		return
	}
	rows := make([][]string, 0, len(p.Picks))
	for i, l := range p.Picks {
		row := append([]string{fmt.Sprintf("%d.", i+1)}, modelRow(l.ModelSummary, l.Reason)...)
		rows = append(rows, row)
	}
	writeTable(w, rows)
	if more := p.Fit - len(p.Picks); more > 0 {
		fmt.Fprintf(w, "\n%d more fit; --limit %d shows them all.\n", more, p.Fit)
	}
	fmt.Fprintf(w, "\nnext: %s\n", p.Next)
}

// onKey reports whether a model of the list is priced as a key pays for
// it, not as the free allowance: a model of the allowance with no slot
// left is a key's too.
func onKey(m agentapi.ModelSummary) bool {
	return m.Price != nil && m.Price.Label != "free"
}

// freeReason is the mark of a model on the free allowance, with what keeps
// a run on it: the fields it does not let a run set send the run to a key.
func freeReason(m agentapi.ModelSummary) string {
	var fixed []string
	for _, f := range m.FieldNames {
		if !slices.Contains(m.FreeFields, f) {
			fixed = append(fixed, "--"+f)
		}
	}
	switch {
	case len(fixed) == 0:
		return freeMark
	case len(m.FreeFields) == 0:
		return freeMark + " if no field is set"
	}
	return freeMark + " unless " + orList(fixed) + " is set"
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
