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
	// can are abilities, roles and fields the model must have.
	can []string
	// search are words every one of which what is said of the model must
	// have (haystack).
	search []string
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
	f.search = strings.Fields(strings.ToLower(q.Get("search")))
	var names []string
	for _, a := range agentapi.Abilities {
		names = append(names, a.Name)
	}
	for _, rd := range v.Roles {
		names = append(names, rd.Name)
	}
	// What is listed for a name it does not know: every ability and role,
	// and of the many fields those that look like it.
	listed := len(names)
	for _, fd := range v.Fields {
		names = append(names, fd.Name)
	}
	for _, c := range strings.Split(q.Get("can"), ",") {
		c = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(c)), "-", "_")
		if c == "" {
			continue
		}
		if !slices.Contains(names, c) {
			var allowed []any
			for i, n := range names {
				if i < listed || strings.Contains(n, c) || strings.Contains(c, n) {
					allowed = append(allowed, n)
				}
			}
			return f, bad("can", c+" is not something a model does, a role or a field; allowed has what models do and the roles, and framy fields lists the fields", allowed...)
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
		if f.keeps(s) && f.speaks(vw.m) && f.finds(s, vw.card.Description) {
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
		// An ability decides over a field of its name: a model with the
		// field upscale is not one that enlarges a picture of yours.
		if slices.ContainsFunc(agentapi.Abilities, func(a agentapi.Ability) bool { return a.Name == c }) {
			if !slices.Contains(s.Does, c) {
				return false
			}
		} else if !slices.Contains(s.Roles, c) && !slices.Contains(s.FieldNames, c) {
			return false
		}
	}
	return true
}

// finds: every word searched for is in what framy says of the model: its
// names, maker, note and description, and what it does.
func (f filter) finds(s agentapi.ModelSummary, description string) bool {
	if len(f.search) == 0 {
		return true
	}
	parts := []string{s.ID, s.Name, s.Maker, s.Kind, s.Family, s.Variant, s.Note, description}
	for _, a := range agentapi.Abilities {
		if slices.Contains(s.Does, a.Name) {
			parts = append(parts, a.Name, a.Meaning)
		}
	}
	hay := strings.ToLower(strings.Join(parts, "\n"))
	for _, w := range f.search {
		if !strings.Contains(hay, w) {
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

// order is the list's order: the one asked for, else by kind, what creates
// before the tools, then by maker, family and place in the family, which is
// the newest and largest first. No model is put forward; a name settles the
// rest.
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
	kinds := []string{agentapi.KindImage, agentapi.KindVideo, agentapi.KindSpeech}
	rank := func(l line) int {
		if fam := l.vw.m.Traits.Family; fam != nil {
			return fam.Rank
		}
		return 0
	}
	return cmp.Or(
		cmp.Compare(slices.Index(kinds, a.Kind), slices.Index(kinds, b.Kind)),
		cmp.Compare(boolInt(tooled(a.Does)), boolInt(tooled(b.Does))),
		cmp.Compare(strings.ToLower(a.Maker), strings.ToLower(b.Maker)),
		cmp.Compare(cmp.Or(a.Family, a.Name), cmp.Or(b.Family, b.Name)),
		cmp.Compare(rank(a), rank(b)),
		byName(),
	)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
