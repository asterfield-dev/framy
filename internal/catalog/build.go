// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Build joins what OpenRouter listed with the hand-written offers and applies
// the overlay. It does not fail on upstream drift, such as an overlay entry
// for a model OpenRouter dropped: that becomes a warning, and the sync goes
// on. It is BuildAfter with no catalog before.
func Build(up Upstream, files Files, now time.Time) Snapshot {
	return BuildAfter(nil, up, files, now)
}

// BuildAfter is Build after the catalog saved before, prior: its shown
// models with their shown offers, as the store's Catalog gives them, nil
// when there is none. It carries over what one fetch could not read and an
// agent relies on: the one upstream of a video whose endpoints failed this
// time (Upstream.NoUpstream), and each short id, which the model that held
// it keeps (shortIDs).
func BuildAfter(prior []Model, up Upstream, files Files, now time.Time) Snapshot {
	up.Offers = carryUpstreams(up.Offers, up.NoUpstream, prior)
	o := files.Overlay
	snap := Snapshot{Keep: slices.Clone(up.Partial), KeepKinds: slices.Sorted(maps.Keys(up.Unread)), FilesSHA256: files.SHA256}
	warn := func(format string, args ...any) {
		snap.Warnings = append(snap.Warnings, fmt.Sprintf(format, args...))
	}

	expiringBefore := day(now).AddDate(0, 0, o.HideExpiringWithinDays)
	byModel := map[string][]Offer{}
	freeOnly, waits := takeFreeOnly(up, o, warn)
	snap.Keep = append(snap.Keep, waits...)
	for _, offer := range slices.Concat(up.Offers, freeOnly, files.Offers) {
		if _, unread := up.Unread[offer.Kind]; unread {
			// A kind whose listing was not read keeps the rows it had, a
			// hand-written offer's too: a voice shown with SpaceXSI's offer
			// alone would drop OpenRouter's from the picker for an hour.
			continue
		}
		// A hand-written rate that changes on a day shows the one in force
		// at this sync; a run reads its own (Offer.PricedAt).
		offer = offer.PricedAt(now)
		offer.ModelID = o.modelOf(offer)
		ov := o.Models[offer.ModelID]
		ov.Exclude = o.excludeOf(offer.ModelID, offer.Provider)
		offer = applyOverlay(offer, ov)
		switch {
		case len(offer.Routes) == 0:
			offer.Hidden = "no route runs it"
		case offer.ExpiresOn != nil && offer.ExpiresOn.Before(expiringBefore):
			offer.Hidden = "expires " + offer.ExpiresOn.Format(time.DateOnly)
		}
		byModel[offer.ModelID] = append(byModel[offer.ModelID], offer)
	}
	// An offer the store keeps belongs to a model that must not look gone.
	kept := map[string]bool{}
	for _, id := range snap.Keep {
		provider, model, _ := strings.Cut(id, ":")
		kept[o.modelOf(Offer{ID: id, Provider: provider, ProviderModelID: model})] = true
	}
	// So does a model of a kind whose listing was not read: one the catalog
	// had, a voice the overlay describes, and one it hides, which the
	// catalog before does not show.
	for _, m := range prior {
		if _, unread := up.Unread[m.Kind]; unread {
			kept[m.ID] = true
		}
	}
	if _, unread := up.Unread[Speech]; unread {
		for id, ov := range o.Models {
			if ov.Speaking != nil || len(ov.Upstreams) > 0 || ov.Hide != "" {
				kept[id] = true
			}
		}
	}

	for _, id := range slices.Sorted(maps.Keys(byModel)) {
		offers := byModel[id]
		SortOffers(offers)
		kind := offers[0].Kind
		offers = slices.DeleteFunc(offers, func(of Offer) bool {
			if of.Kind != kind {
				warn("model %s: offer %s is a %s model, the others are %s; left out", id, of.ID, of.Kind, kind)
				return true
			}
			return false
		})
		m := describe(id, kind, offers, o.Models[id], o.Makers)
		m.Hidden = hiddenBy(id, o)
		if slices.ContainsFunc(freeOnly, func(f Offer) bool { return o.modelOf(f) == id }) {
			m.Traits.PaidTwin = o.Models[id].ParamsFrom
		} else if twin := o.Models[id].PaidTwin; twin != "" && slices.ContainsFunc(m.Offers, func(of Offer) bool {
			return slices.ContainsFunc(of.Routes, func(r Route) bool { return r.Free != nil })
		}) {
			m.Traits.PaidTwin = twin
		}
		// The maker's own shutdown day hides a model as OpenRouter's does an
		// offer: nobody should start relying on it.
		if d := m.Traits.Deprecated; m.Hidden == "" && d != nil && d.ShutsDown != "" {
			if t, err := time.Parse(time.DateOnly, d.ShutsDown); err == nil && t.Before(expiringBefore) {
				m.Hidden = "shuts down " + d.ShutsDown
			}
		}
		if m.Featured && m.Hidden != "" {
			warn("model %s is featured but hidden: %s", id, m.Hidden)
		}
		if m.Featured && !slices.ContainsFunc(offers, func(of Offer) bool { return of.Hidden == "" }) {
			warn("model %s is featured but every offer is hidden", id)
		}
		if e := m.Traits.Effort; e != nil {
			checkEffort(id, *e, offers, warn)
		}
		if kind == Video && m.Hidden == "" {
			checkSourceVideo(id, m.Traits.SourceVideo, offers, warn)
		}
		if r := m.Traits.References; r != nil {
			checkDurations(id, "references.image_durations", r.ImageDurations, offers, warn)
			checkDurations(id, "references.frame_durations", r.FrameDurations, offers, warn)
		}
		if s := m.Traits.SourceVideo; s != nil {
			checkDurations(id, "source_video.durations", s.Durations, offers, warn)
		}
		if h := m.Traits.Price; h != nil {
			checkPrice(id, *h, offers, warn)
		}
		checkSpeech(id, kind, o.Models[id], offers, warn)
		for _, name := range slices.Sorted(maps.Keys(o.Models[id].Passthrough)) {
			if !slices.ContainsFunc(offers, func(of Offer) bool { _, ok := of.Params[name]; return ok }) {
				warn("model %s: no offer accepts the pass-through setting %s", id, name)
			}
		}
		snap.Models = append(snap.Models, m)
	}
	for _, id := range slices.Sorted(maps.Keys(o.Models)) {
		if _, ok := byModel[id]; !ok && !kept[id] {
			warn("overlay: model %s is in no source", id)
		}
		// Once OpenRouter lists a free-only model itself, its own settings
		// are read and the overlay's source of them only waits to mislead.
		if o.Models[id].ParamsFrom != "" && slices.ContainsFunc(byModel[id], func(of Offer) bool {
			return of.Provider == OpenRouter && !slices.ContainsFunc(freeOnly, func(f Offer) bool { return f.ID == of.ID })
		}) {
			warn("model %s: params_from is set, but OpenRouter lists the model's own settings; remove it", id)
		}
	}
	arrange(snap.Models, o, kept, warn)
	shortIDs(snap.Models, o.Models, holders(prior), warn)
	snap.Untaken = untaken(up, snap.Models, snap.Keep, o)
	snap.Undescribed = undescribed(snap.Models, o)
	return snap
}

// takeFreeOnly gives each free-only model whose overlay names a params_from
// (Upstream.FreeOnly) the settings and inputs of that model's OpenRouter
// offer, route by route by the upstream's tag, and lets its free variant
// take every input the offer does: OpenRouter's /models lists text alone
// for Fish's S3 Pro, which a run of 4 December 2026 showed to clone a voice
// from a clip as S2.1 Pro does. A free-only model the overlay does not
// describe is left out (untaken names it). waits are the free-only offers
// whose source the store keeps as it was this time: they are kept too.
func takeFreeOnly(up Upstream, o Overlay, warn func(string, ...any)) (out []Offer, waits []string) {
	listed := map[string]Offer{}
	for _, of := range up.Offers {
		if of.Provider == OpenRouter {
			listed[of.ProviderModelID] = of
		}
	}
	for _, of := range up.FreeOnly {
		if _, unread := up.Unread[of.Kind]; unread {
			continue
		}
		id := o.modelOf(of)
		from := o.Models[id].ParamsFrom
		if from == "" {
			continue
		}
		src, ok := listed[from]
		switch {
		case !ok && slices.Contains(up.Partial, OfferID(OpenRouter, from)):
			waits = append(waits, of.ID)
			continue
		case !ok:
			warn("model %s: params_from %s, which OpenRouter does not list; left out", id, from)
			continue
		case src.Kind != of.Kind:
			warn("model %s: params_from %s is a %s model, and it is a %s one; left out", id, from, src.Kind, of.Kind)
			continue
		}
		of.Params = maps.Clone(src.Params)
		of.InputModalities = union(of.InputModalities, src.InputModalities)
		inputs := slices.DeleteFunc(slices.Clone(of.InputModalities), func(k string) bool { return k == "text" })
		routes := slices.Clone(of.Routes)
		for i, r := range routes {
			params, passthrough := src.Params, []string(nil)
			if k := slices.IndexFunc(src.Routes, func(s Route) bool { return s.Provider == r.Provider }); k >= 0 {
				params, passthrough = src.Routes[k].Params, src.Routes[k].Passthrough
			}
			r.Params, r.Passthrough = maps.Clone(params), slices.Clone(passthrough)
			if r.Free != nil {
				v := *r.Free
				v.Inputs = union(v.Inputs, inputs)
				r.Free = &v
			}
			routes[i] = r
		}
		of.Routes = routes
		out = append(out, of)
	}
	return out, waits
}

// union is a with each value of b it lacks, in order.
func union(a, b []string) []string {
	out := slices.Clone(a)
	for _, v := range b {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// untaken says what /models lists as an image, a video or a voice that the
// snapshot took for no model, one line per id: neither an offer nor a free
// variant of one, nor kept as it was, nor hidden by the overlay. A kind
// whose listing was not read says nothing.
func untaken(up Upstream, models []Model, keep []string, o Overlay) []string {
	taken := map[string]bool{}
	for _, m := range models {
		for _, of := range m.Offers {
			if of.Provider != OpenRouter {
				continue
			}
			taken[of.ProviderModelID] = true
			for _, r := range of.Routes {
				if r.Free != nil {
					taken[r.Free.Model] = true
				}
			}
		}
	}
	for _, id := range keep {
		if provider, model, _ := strings.Cut(id, ":"); provider == OpenRouter {
			taken[model] = true
		}
	}
	var out []string
	for _, id := range slices.Sorted(maps.Keys(up.Listed)) {
		kind := up.Listed[id]
		model, free := strings.CutSuffix(id, freeSuffix)
		if _, unread := up.Unread[kind]; unread || kind == "" || taken[id] || taken[model] {
			continue
		}
		owner := o.modelOf(Offer{ID: OfferID(OpenRouter, model), Provider: OpenRouter, ProviderModelID: model})
		if hiddenBy(id, o) != "" || hiddenBy(owner, o) != "" {
			continue
		}
		why := "OpenRouter's listing of its kind does not carry it; hide it in the overlay if it is to stay out"
		if free {
			why = "OpenRouter lists it only as this free id; name the model whose settings it takes in the overlay (params_from), or hide it"
		}
		out = append(out, fmt.Sprintf("openrouter: %s, a %s model on /models, is taken for no model: %s", id, kind, why))
	}
	return out
}

// undescribed are the models taken from OpenRouter that the overlay has no
// entry for and does not hide, by id.
func undescribed(models []Model, o Overlay) []string {
	var out []string
	for _, m := range models {
		if _, ok := o.Models[m.ID]; ok || m.Hidden != "" || !slices.ContainsFunc(m.Offers, func(of Offer) bool { return of.Provider == OpenRouter }) {
			continue
		}
		out = append(out, m.ID)
	}
	return out
}

// carryUpstreams gives each video offer whose upstream was not read this
// time the one upstream it had in prior, so its own settings stay on its
// card. An offer prior does not have, or had with no single upstream, stays
// as read.
func carryUpstreams(offers []Offer, unread []string, prior []Model) []Offer {
	if len(unread) == 0 || len(prior) == 0 {
		return offers
	}
	before := map[string]string{}
	for _, m := range prior {
		for _, of := range m.Offers {
			if len(of.Routes) == 1 && of.Routes[0].Upstream != "" {
				before[of.ID] = of.Routes[0].Upstream
			}
		}
	}
	out := slices.Clone(offers)
	for i, of := range out {
		u, had := before[of.ID]
		if !had || !slices.Contains(unread, of.ID) || len(of.Routes) != 1 || of.Routes[0].Upstream != "" {
			continue
		}
		routes := slices.Clone(of.Routes)
		routes[0].Upstream = u
		out[i].Routes = routes
	}
	return out
}

// holders are the short ids of the shown models of prior: the model that
// held each, by short id.
func holders(prior []Model) map[string]string {
	out := map[string]string{}
	for _, m := range prior {
		if s := ShortIDOf(m); s != "" && shown(m) {
			out[s] = m.ID
		}
	}
	return out
}

// shortIDs settles shown models that would share a short id: the one the
// overlay names keeps it; else the one that held it in the catalog before
// (held, by short id), so a model shown again after a while takes no name
// from the one agents have used since; else the oldest by OpenRouter's
// created, so a newcomer on OpenRouter takes no name agents already use.
// The rest go without one. The build goes on, as the hourly sync must, and
// warns; every model keeps its id. A hidden model takes no short id from a
// shown one.
func shortIDs(models []Model, overlay map[string]ModelOverlay, held map[string]string, warn func(string, ...any)) {
	by := map[string][]int{}
	for i, m := range models {
		if shown(m) {
			by[m.Traits.ShortID] = append(by[m.Traits.ShortID], i)
		}
	}
	for _, short := range slices.Sorted(maps.Keys(by)) {
		clash := by[short]
		if len(clash) < 2 {
			continue
		}
		keeper := -1
		holder := slices.IndexFunc(clash, func(i int) bool { return held[short] == models[i].ID })
		if named := slices.DeleteFunc(slices.Clone(clash), func(i int) bool { return overlay[models[i].ID].ShortID != short }); len(named) == 1 {
			keeper = named[0]
		} else if holder >= 0 {
			keeper = clash[holder]
		} else {
			slices.SortStableFunc(clash, func(a, b int) int { return createdOf(models[a]).Compare(createdOf(models[b])) })
			if !createdOf(models[clash[0]]).Equal(createdOf(models[clash[1]])) {
				keeper = clash[0]
			}
		}
		var without []string
		for _, i := range clash {
			if i != keeper {
				without = append(without, models[i].ID)
				models[i].Traits.ShortID = models[i].ID
			}
		}
		slices.Sort(without)
		if keeper < 0 {
			warn("models %s share the short id %s, so none has it; name one in the overlay (short_id)", strings.Join(without, " and "), short)
			continue
		}
		has := "has"
		if len(without) > 1 {
			has = "have"
		}
		warn("model %s keeps the short id %s, and %s %s none; name another in the overlay (short_id)",
			models[keeper].ID, short, strings.Join(without, " and "), has)
	}
}

// createdOf is when OpenRouter first listed the model: the earliest of its
// offers'; zero for a model only described by hand, which came first.
func createdOf(m Model) time.Time {
	var out time.Time
	for _, of := range m.Offers {
		if !of.Created.IsZero() && (out.IsZero() || of.Created.Before(out)) {
			out = of.Created
		}
	}
	return out
}

// SortOffers orders a model's offers: the underlying makers' direct
// USD-billed APIs first, then OpenRouter, SpaceXSI and fal.ai, then
// credit-billed / gated aggregators (Alibaba Token Plan and ElevenLabs),
// breaking ties by offer id.
func SortOffers(offers []Offer) {
	slices.SortFunc(offers, func(a, b Offer) int {
		if c := cmp.Compare(offerProviderRank(a.Provider), offerProviderRank(b.Provider)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
}

// offerProviderRank orders a model's offers: the underlying makers' direct
// USD-billed APIs first, then OpenRouter, SpaceXSI and fal.ai, then
// credit-billed / gated aggregators (Alibaba Token Plan and ElevenLabs).
func offerProviderRank(provider string) int {
	switch provider {
	case Gemini:
		return 0
	case OpenAI:
		return 1
	case OpenRouter:
		return 2
	case XAI:
		return 3
	case Fal:
		return 4
	case Alibaba:
		return 5
	case ElevenLabs:
		return 6
	default:
		return 7
	}
}

// describe fills a model from the overlay first, then from OpenRouter's
// "Maker: Name", then from a hand-written offer. A maker's other name
// becomes the one shown.
func describe(id string, kind Kind, offers []Offer, ov ModelOverlay, makerNames map[string]string) Model {
	m := Model{
		ID:       id,
		Kind:     kind,
		Name:     ov.Name,
		Maker:    ov.Maker,
		Featured: ov.Featured,
		Offers:   offers,
		Traits: Traits{
			Effort:      ov.Effort,
			References:  ov.References,
			SourceVideo: ov.SourceVideo,
			PicksLength: ov.PicksLength,
			Price:       ov.Price,
			Continue:    ov.Continue,
			Faces:       ov.Faces,
			FastOf:      ov.FastOf,
			EditOf:      ov.EditOf,
			ExtendOf:    ov.ExtendOf,
			Tool:        ov.Tool,
			Deprecated:  ov.Deprecated,
			ShortID:     cmp.Or(ov.ShortID, defaultShortID(id)),
			Mark:        ov.Mark,
			Speaking:    ov.Speaking,
		},
	}
	if ov.Family != nil {
		f := *ov.Family
		m.Traits.Family = &f
	}
	for _, of := range offers {
		if of.Provider != OpenRouter {
			continue
		}
		maker, name, ok := strings.Cut(of.Name, ": ")
		if !ok {
			maker, name = "", of.Name
		}
		if m.Name == "" {
			m.Name = name
		}
		if m.Maker == "" {
			m.Maker = maker
		}
		if m.Description == "" {
			m.Description = plain(of.Description)
		}
	}
	for _, of := range offers {
		if m.Name == "" {
			m.Name = of.Name
		}
		if m.Maker == "" {
			m.Maker = makers[of.Provider]
		}
		if m.Description == "" {
			m.Description = plain(of.Description)
		}
	}
	if shown, ok := makerNames[m.Maker]; ok {
		m.Maker = shown
	}
	return m
}

func hiddenBy(id string, o Overlay) string {
	if why := o.Models[id].Hide; why != "" {
		return why
	}
	for _, r := range o.Hide {
		if ok, _ := path.Match(r.Match, id); ok {
			return r.Why
		}
	}
	return ""
}

// keepsUpstream reports whether the overlay's upstreams keep a route of
// this tag. A tag is matched by its provider, the part before the slash, as
// upstreams.at matches one: OpenRouter writes a region after it and renames
// it at times (mistral/eu and mistral/zdr), which must not drop every route.
func keepsUpstream(keep []string, tag string) bool {
	base, _, _ := strings.Cut(tag, "/")
	return slices.ContainsFunc(keep, func(k string) bool {
		kb, _, _ := strings.Cut(k, "/")
		return kb == base
	})
}

// applyOverlay keeps an OpenRouter offer to the upstreams the overlay
// names, writes a voice model's units on its prices, removes the excluded
// values and adds the values of the pass-through settings the offer
// accepts, on the offer and on each route.
func applyOverlay(offer Offer, ov ModelOverlay) Offer {
	if len(ov.Upstreams) > 0 && offer.Provider == OpenRouter {
		offer.Routes = slices.DeleteFunc(slices.Clone(offer.Routes), func(r Route) bool { return !keepsUpstream(ov.Upstreams, r.Provider) })
		for i := range offer.Routes {
			offer.Routes[i].Pinned = true
		}
	}
	if h := ov.Price; h != nil && len(h.Units) > 0 && offer.Kind == Speech {
		offer.Routes = slices.Clone(offer.Routes)
		for i := range offer.Routes {
			prices := slices.Clone(offer.Routes[i].Prices)
			for j, p := range prices {
				if unit, ok := h.Units[p.Billable]; ok {
					prices[j].Unit = unit
				}
			}
			offer.Routes[i].Prices = prices
			if len(offer.Routes[i].Schedule) > 0 {
				schedule := slices.Clone(offer.Routes[i].Schedule)
				for j, p := range schedule {
					if unit, ok := h.Units[p.Billable]; ok {
						schedule[j].Unit = unit
					}
				}
				offer.Routes[i].Schedule = schedule
			}
		}
	}
	if len(ov.Exclude) == 0 && len(ov.Passthrough) == 0 {
		return offer
	}
	offer.Params = maps.Clone(offer.Params)
	offer.Routes = slices.Clone(offer.Routes)
	for i := range offer.Routes {
		offer.Routes[i].Params = maps.Clone(offer.Routes[i].Params)
	}
	for _, params := range allParams(&offer) {
		for name, drop := range ov.Exclude {
			p, ok := params[name]
			if !ok {
				continue
			}
			if p.Type == Text {
				// A text takes any value: the excluded ones are refused
				// when a run sets them.
				p.Refused = slices.Clone(p.Refused)
				for _, d := range drop {
					if !slices.ContainsFunc(p.Refused, func(x any) bool { return sameValue(x, d) }) {
						p.Refused = append(p.Refused, d)
					}
				}
				params[name] = p
				continue
			}
			if p.Type == Boolean {
				// Excluding either side of a boolean leaves no choice to toggle.
				if slices.ContainsFunc(drop, func(x any) bool { _, ok := x.(bool); return ok }) {
					delete(params, name)
				}
				continue
			}
			if p = p.without(drop); len(p.Values) == 0 {
				delete(params, name)
				continue
			}
			params[name] = p
		}
	}
	for _, name := range slices.Sorted(maps.Keys(ov.Passthrough)) {
		p := ov.Passthrough[name]
		p.Passthrough = true
		accepted := false
		for i := range offer.Routes {
			if offer.Routes[i].accepts(name) {
				accepted = true
				if offer.Routes[i].Params == nil {
					offer.Routes[i].Params = map[string]Param{}
				}
				offer.Routes[i].Params[name] = p
			}
		}
		if !accepted {
			// The model's other offer may take it; Build warns when none does.
			continue
		}
		if offer.Params == nil {
			offer.Params = map[string]Param{}
		}
		offer.Params[name] = p
	}
	return offer
}

func allParams(offer *Offer) []map[string]Param {
	out := []map[string]Param{offer.Params}
	for i := range offer.Routes {
		if offer.Routes[i].Params != nil {
			out = append(out, offer.Routes[i].Params)
		}
	}
	return out
}

// checkEffort warns when no offer has the effort's parameter, or an offer
// lacks one of its values.
func checkEffort(model string, e Effort, offers []Offer, warn func(string, ...any)) {
	found := false
	for _, of := range offers {
		p, ok := of.Params[e.Parameter]
		if !ok {
			continue
		}
		found = true
		if p.Type != Enum {
			warn("model %s: effort parameter %s of %s is a %s, not an enum", model, e.Parameter, of.ID, p.Type)
			continue
		}
		for _, v := range e.Values {
			if !slices.ContainsFunc(p.Values, func(x any) bool { return sameValue(x, v) }) {
				warn("model %s: effort value %s is not offered by %s", model, v, of.ID)
			}
		}
	}
	if !found {
		warn("model %s: no offer has the effort parameter %s", model, e.Parameter)
	}
}

// checkSourceVideo warns when the overlay's source_video and the offers'
// inputs disagree, and when a new model looks like an editor the overlay has
// not marked: one that takes text and video and nothing else.
func checkSourceVideo(model string, s *SourceVideo, offers []Offer, warn func(string, ...any)) {
	takes := func(of Offer) bool { return slices.Contains(of.InputModalities, "video") }
	if s != nil && !slices.ContainsFunc(offers, takes) {
		warn("model %s: source_video is set, but no offer takes a video", model)
	}
	if s != nil && s.Required {
		return
	}
	for _, of := range offers {
		if of.Hidden == "" && takes(of) && !slices.Contains(of.InputModalities, "image") {
			warn("model %s: %s takes only text and video; mark source_video.required", model, of.ID)
			return
		}
	}
}

// checkDurations warns when a length the overlay gives a video from some
// files (field) is not one any offer makes.
func checkDurations(model, field string, durations []float64, offers []Offer, warn func(string, ...any)) {
	for _, d := range durations {
		if !slices.ContainsFunc(offers, func(of Offer) bool { return lasts(of.Params["duration"], d) }) {
			warn("model %s: %s has %g s, but no offer makes that duration", model, field, d)
		}
	}
}

// lasts reports whether a duration parameter has this many seconds.
func lasts(p Param, secs float64) bool {
	switch p.Type {
	case Enum:
		return slices.ContainsFunc(p.Values, func(v any) bool { n, ok := number(v); return ok && n == secs })
	case Range:
		return p.Min != nil && p.Max != nil && *p.Min <= secs && secs <= *p.Max
	}
	return false
}

var (
	markdownLink = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	// OpenRouter cuts descriptions short with "...", sometimes inside a
	// link's URL.
	cutLink = regexp.MustCompile(`\[([^\]]+)\]\([^)]*$`)
	cutEnd  = regexp.MustCompile(`\s*(\.\.\.|…)$`)
)

// plain makes a source's description the text a person reads beside a
// model. Markdown links go, since they point at OpenRouter's own pages. Only
// whole sentences stay: OpenRouter cuts a description at its length, and the
// sentence it cut is dropped rather than shown broken off. A sentence about
// what the model costs or how its API is called goes too: framy shows its
// own price, which the provider's per-image rate is not, and the parameters
// are framy's controls.
func plain(s string) string {
	s = strings.TrimSpace(markdownLink.ReplaceAllString(s, "$1"))
	cut := cutLink.MatchString(s) || cutEnd.MatchString(s)
	s = cutEnd.ReplaceAllString(cutLink.ReplaceAllString(s, ""), "")
	all := sentences(s)
	if cut && len(all) > 0 && !strings.ContainsRune(".!?", rune(all[len(all)-1][len(all[len(all)-1])-1])) {
		all = all[:len(all)-1]
	}
	keep := all[:0]
	for _, x := range all {
		if !strings.HasPrefix(x, "Pricing") && !strings.ContainsAny(x, "$`") {
			keep = append(keep, x)
		}
	}
	return strings.Join(keep, " ")
}

// sentences splits text where a sentence ends: a full stop, a question or
// an exclamation mark before a space and a capital, so "Veo 3.1" and "e.g.
// a photo" stay whole.
func sentences(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if !strings.ContainsRune(".!?", rune(s[i])) || i+2 >= len(s) || s[i+1] != ' ' {
			continue
		}
		if r, _ := utf8.DecodeRuneInString(s[i+2:]); unicode.IsUpper(r) {
			out = append(out, strings.TrimSpace(s[start:i+1]))
			start = i + 2
		}
	}
	if rest := strings.TrimSpace(s[start:]); rest != "" {
		out = append(out, rest)
	}
	return out
}

func day(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// IsLongSKU reports whether a video SKU is for a long video only, as
// HeyGen's long_duration_seconds_768p is (PriceHints.Long).
func IsLongSKU(name string) bool {
	return slices.Contains(strings.Split(name, "_"), "long")
}

// checkPrice warns when the overlay's price hints name what no offer bills or
// offers, so a renamed variant or a new resolution shows up in the log.
func checkPrice(model string, h PriceHints, offers []Offer, warn func(string, ...any)) {
	bills := func(match func(Price) bool) bool {
		for _, of := range offers {
			for _, r := range of.Routes {
				if slices.ContainsFunc(r.Prices, match) {
					return true
				}
			}
		}
		return false
	}
	offered := func(param string, value string) bool {
		return slices.ContainsFunc(offers, func(of Offer) bool {
			p, ok := of.Params[param]
			return ok && slices.ContainsFunc(p.Values, func(v any) bool { return sameValue(v, value) })
		})
	}
	for _, billable := range slices.Sorted(maps.Keys(h.Tokens)) {
		billed := func(p Price) bool { return p.Billable == billable && p.Unit == "token" }
		if !bills(billed) && !slices.ContainsFunc(h.Unlisted, billed) {
			warn("model %s: price.tokens.%s, but no offer bills %s in tokens", model, billable, billable)
		}
		// An output is counted by the resolution it is made at, an input by
		// the Input detail it is read at.
		param, what := "resolution", "resolution"
		if strings.HasPrefix(billable, "input_") {
			param, what = "media_resolution", "Input detail"
		}
		for _, key := range slices.Sorted(maps.Keys(h.Tokens[billable])) {
			if key != Any && !offered(param, key) {
				warn("model %s: price.tokens.%s.%s, but no offer has that %s", model, billable, key, what)
			}
		}
	}
	for _, quality := range slices.Sorted(maps.Keys(h.OpenAITokens)) {
		if !offered("quality", quality) {
			warn("model %s: price.openai_tokens.%s, but no offer has that quality", model, quality)
		}
	}
	for _, quality := range slices.Sorted(maps.Keys(h.OpenAITokenFactor)) {
		if !offered("quality", quality) {
			warn("model %s: price.openai_token_factor.%s, but no offer has that quality", model, quality)
		}
	}
	hasSKU := func(name string) bool {
		return slices.ContainsFunc(offers, func(of Offer) bool {
			return slices.ContainsFunc(of.Routes, func(r Route) bool { _, ok := r.SKUs[name]; return ok })
		})
	}
	for _, variant := range slices.Sorted(maps.Keys(h.Variants)) {
		if !bills(func(p Price) bool { return p.Variant == variant }) && !hasSKU(variant) {
			warn("model %s: price.variants.%s, but no offer has that variant or SKU", model, variant)
		}
	}
	for _, billable := range slices.Sorted(maps.Keys(h.Skip)) {
		if !bills(func(p Price) bool { return p.Billable == billable }) {
			warn("model %s: price.skip.%s, but no offer bills it", model, billable)
		}
	}
	// An unlisted line is needed while some route lists prices without it;
	// once OpenRouter lists it everywhere, the overlay's copy only waits to
	// go stale.
	for _, u := range h.Unlisted {
		needed := slices.ContainsFunc(offers, func(of Offer) bool {
			return slices.ContainsFunc(of.Routes, func(r Route) bool {
				return len(r.Prices) > 0 && !slices.ContainsFunc(r.Prices, func(p Price) bool { return p.Billable == u.Billable && p.Unit == u.Unit })
			})
		})
		if !needed {
			warn("model %s: price.unlisted %s per %s, but no route lists prices without it", model, u.Billable, u.Unit)
		}
	}
	if h.Long != nil && !slices.ContainsFunc(offers, func(of Offer) bool {
		return slices.ContainsFunc(of.Routes, func(r Route) bool {
			return slices.ContainsFunc(slices.Collect(maps.Keys(r.SKUs)), IsLongSKU)
		})
	}) {
		warn("model %s: price.long, but no offer has a long SKU", model)
	}
	for _, res := range slices.Sorted(maps.Keys(h.Sizes)) {
		if !offered("resolution", res) {
			warn("model %s: price.sizes.%s, but no offer has that resolution", model, res)
		}
		for _, ratio := range slices.Sorted(maps.Keys(h.Sizes[res])) {
			if !offered("aspect_ratio", ratio) {
				warn("model %s: price.sizes.%s.%s, but no offer has that aspect ratio", model, res, ratio)
			}
		}
	}
}

// checkSpeech warns when the overlay's voice entries do not fit the model:
// what a voice model speaks or is billed in, on a model that is not one; an
// upstream the overlay keeps that no offer has, which leaves the offer with
// no route; a unit for a billable no offer bills; and audio tokens with no
// count of them per second, which leaves the price unknown.
func checkSpeech(model string, kind Kind, ov ModelOverlay, offers []Offer, warn func(string, ...any)) {
	h := ov.Price
	if kind != Speech {
		if ov.Speaking != nil {
			warn("model %s: speaking is set, but it is a %s model", model, kind)
		}
		if h != nil && (len(h.Units) > 0 || h.AudioTokensPerSecond > 0) {
			warn("model %s: price.units or price.audio_tokens_per_second, but it is a %s model", model, kind)
		}
		return
	}
	for _, tag := range ov.Upstreams {
		if !slices.ContainsFunc(offers, func(of Offer) bool {
			return of.Provider == OpenRouter && slices.ContainsFunc(of.Routes, func(r Route) bool { return keepsUpstream([]string{tag}, r.Provider) })
		}) {
			warn("model %s: upstreams keeps %s, which no OpenRouter route of it is", model, tag)
		}
	}
	bills := func(billable, unit string) bool {
		return slices.ContainsFunc(offers, func(of Offer) bool {
			return slices.ContainsFunc(of.Routes, func(r Route) bool {
				return slices.ContainsFunc(r.Prices, func(p Price) bool { return p.Billable == billable && (unit == "" || p.Unit == unit) })
			})
		})
	}
	// A model OpenRouter serves only free bills nothing yet; its units are
	// written for the day its paid id runs.
	free := !slices.ContainsFunc(offers, func(of Offer) bool {
		return slices.ContainsFunc(of.Routes, func(r Route) bool { return r.Free == nil || len(r.Prices) > 0 })
	})
	if h != nil {
		for _, billable := range slices.Sorted(maps.Keys(h.Units)) {
			if !bills(billable, "") && !free {
				warn("model %s: price.units.%s, but no offer bills it", model, billable)
			}
		}
	}
	// A model the overlay hides for want of the count says so in its hide.
	if bills(OutputAudio, UnitToken) && (h == nil || h.AudioTokensPerSecond <= 0) && ov.Hide == "" {
		warn("model %s: bills the audio in tokens; say how many a second takes in price.audio_tokens_per_second", model)
	}
}
