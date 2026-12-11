// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"cmp"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/catalog"
)

// The orders of the model list besides the catalog's own.
const (
	sortPrice = "price"
	sortTime  = "time"
	sortName  = "name"
)

// filter is what GET models asks for.
type filter struct {
	kind string
	// can are roles and fields the model must have.
	can []string
	// maxUSD bounds the most a run at the defaults can cost; NaN for none.
	maxUSD float64
	sort   string
	// lang is the primary subtag of a language the voice must speak: a
	// voice whose maker lists its languages and leaves it out is left out,
	// and so is every model that is not a voice. Empty for any.
	lang string
}

// parseFilter reads the query of GET models, or the refusal of a filter it
// cannot read, which names the values it takes.
func parseFilter(r *http.Request, v catalog.Vocabulary) (filter, *agentapi.Error) {
	q := r.URL.Query()
	f := filter{kind: q.Get("kind"), sort: q.Get("sort"), maxUSD: math.NaN()}
	bad := func(field, message string, allowed ...any) *agentapi.Error {
		return &agentapi.Error{Code: agentapi.ErrBadValue, Field: field, Message: message, Allowed: allowed}
	}
	if f.kind != "" && f.kind != agentapi.KindImage && f.kind != agentapi.KindVideo && f.kind != agentapi.KindSpeech {
		return f, bad("kind", "kind is image, video or speech", agentapi.KindImage, agentapi.KindVideo, agentapi.KindSpeech)
	}
	if f.sort != "" && f.sort != sortPrice && f.sort != sortTime && f.sort != sortName {
		return f, bad("sort", "sort is price, time or name", sortPrice, sortTime, sortName)
	}
	if s := q.Get("free"); s != "" {
		// framy had a free allowance until 10 December 2026: free=true
		// asked for its models, and no model is free now. free=false
		// asked for all the others, which is every model.
		b, err := strconv.ParseBool(s)
		switch {
		case err != nil:
			return f, bad("free", "free is true or false", true, false)
		case b:
			return f, &agentapi.Error{Code: agentapi.ErrFreeGone, Field: "free",
				Message: "framy has no free allowance any more: every run goes on your own key; leave free out"}
		}
	}
	if s := q.Get("max_usd"); s != "" {
		x, err := strconv.ParseFloat(s, 64)
		if err != nil || x < 0 || math.IsInf(x, 0) || math.IsNaN(x) {
			zero := 0.0
			e := bad("max_usd", "max_usd is a number of dollars, 0 or more")
			e.Min = &zero
			return f, e
		}
		f.maxUSD = x
	}
	if s := q.Get("language"); s != "" {
		primary, _, _ := strings.Cut(strings.ToLower(s), "-")
		if !languageSubtag.MatchString(primary) {
			return f, bad("language", "language is a language tag, such as en, uk or pt-BR")
		}
		f.lang = primary
	}
	var names []any
	for _, fd := range v.Fields {
		names = append(names, fd.Name)
	}
	for _, rd := range v.Roles {
		names = append(names, rd.Name)
	}
	for _, c := range strings.Split(q.Get("can"), ",") {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if !slices.Contains(names, any(c)) {
			return f, bad("can", c+" is not a field or a role; framy fields lists them", names...)
		}
		f.can = append(f.can, c)
	}
	return f, nil
}

// line is one model of the list, with what it is sorted by.
type line struct {
	agentapi.ModelSummary
	vw *view
}

// list is GET models: a line per shown model but the fast modes, which are
// the fast field of their model, as the person sees it, filtered and
// sorted.
func list(c *catalogView, p payer, f filter) agentapi.Models {
	var lines []line
	for _, raw := range c.views {
		vw := raw.forPayer(p)
		if vw == nil || vw.m.Traits.FastOf != "" {
			continue
		}
		s := agentapi.ModelSummary{
			ModelInfo: vw.infoFor(p, c.typical), Roles: vw.roles, FieldNames: make([]string, 0, len(vw.card.Fields)),
		}
		if s.Roles == nil {
			s.Roles = []string{}
		}
		for _, fd := range vw.card.Fields {
			s.FieldNames = append(s.FieldNames, fd.Name)
		}
		if f.keeps(s) && f.speaks(vw.m) {
			lines = append(lines, line{s, vw})
		}
	}
	slices.SortStableFunc(lines, f.order)
	out := agentapi.Models{Models: make([]agentapi.ModelSummary, 0, len(lines))}
	for _, l := range lines {
		out.Models = append(out.Models, l.ModelSummary)
	}
	return out
}

// languageSubtag is the primary subtag of a language tag.
var languageSubtag = regexp.MustCompile(`^[a-z]{2,3}$`)

// speaks: with a language asked for, the model is a voice that speaks it,
// or one whose maker lists no languages (catalog.Speaks), which may.
func (f filter) speaks(m catalog.Model) bool {
	if f.lang == "" {
		return true
	}
	yes, known := catalog.Speaks(m, f.lang)
	return m.Kind == catalog.Speech && (yes || !known)
}

func (f filter) keeps(s agentapi.ModelSummary) bool {
	switch {
	case f.kind != "" && s.Kind != f.kind:
		return false
	case !math.IsNaN(f.maxUSD) && !withinBudget(s.Price, f.maxUSD):
		return false
	}
	for _, c := range f.can {
		if !slices.Contains(s.Roles, c) && !slices.Contains(s.FieldNames, c) {
			return false
		}
	}
	return true
}

// withinBudget reports whether the most a run at the defaults can cost is
// known and at most max: an unknown price has no figure, and a from price
// only a floor.
func withinBudget(e *agentapi.Estimate, max float64) bool {
	if e == nil || e.Kind == agentapi.EstimateUnknown || e.Kind == agentapi.EstimateFrom {
		return false
	}
	return e.MaxUSD <= max+1e-12
}

// order is the list's order: the one asked for, else the catalog's
// suggestions first, by place, then the featured models; a name settles
// the rest.
func (f filter) order(a, b line) int {
	byName := func() int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	}
	// last puts a missing figure after every known one.
	last := func(x, y float64, xok, yok bool) int {
		switch {
		case xok != yok:
			if xok {
				return -1
			}
			return 1
		case !xok:
			return 0
		}
		return cmp.Compare(x, y)
	}
	switch f.sort {
	case sortPrice:
		known := func(l line) bool { return l.Price != nil && l.Price.Kind != agentapi.EstimateUnknown }
		pa, pb := 0.0, 0.0
		if known(a) {
			pa = a.Price.Shown
		}
		if known(b) {
			pb = b.Price.Shown
		}
		return cmp.Or(last(pa, pb, known(a), known(b)), byName())
	case sortTime:
		return cmp.Or(last(float64(a.TypicalSeconds), float64(b.TypicalSeconds), a.TypicalSeconds > 0, b.TypicalSeconds > 0), byName())
	case sortName:
		return byName()
	}
	return cmp.Or(
		last(float64(a.vw.suggest), float64(b.vw.suggest), a.vw.suggest > 0, b.vw.suggest > 0),
		-cmp.Compare(boolInt(a.vw.m.Featured), boolInt(b.vw.m.Featured)),
		byName(),
	)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
