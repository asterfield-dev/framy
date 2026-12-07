// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/free"
	"github.com/asterfield-dev/framy/internal/i18n"
	"github.com/asterfield-dev/framy/internal/keys"
	"github.com/asterfield-dev/framy/internal/price"
)

// view is a model as the agent API describes it to anybody: its card
// without what depends on the person (who pays, the price they would pay),
// made once per sync.
type view struct {
	m      catalog.Model
	offers []offerView
	card   agentapi.Card
	roles  []string
	// suggest is the model's best place among the catalog's suggestions, 0
	// when it is suggested nowhere.
	suggest int
	plan    *free.Plan
	// freeOpen are the fields a run on the free allowance may set, by
	// their names; a run that sets any other field of the card goes to a
	// key.
	freeOpen []string
	// gated is the view with capability-gated offers (ElevenLabs Pro+ Image &
	// Video) included, nil when the model has no gated offers or has only
	// gated offers (gatedOnly).
	gated     *view
	gatedOnly bool
}

// forPayer returns the view of the model the person is allowed to see: with
// capability-gated offers included only when their connections allow them, or
// nil when every offer of the model is gated for them.
func (vw *view) forPayer(p payer) *view {
	if vw == nil {
		return nil
	}
	if vw.gatedOnly {
		if p.allows(catalog.ElevenLabs, vw.m.Kind) {
			return vw
		}
		return nil
	}
	if vw.gated != nil && p.allows(catalog.ElevenLabs, vw.m.Kind) {
		return vw.gated
	}
	return vw
}

// hasOffer reports whether this view or its gated counterpart has an offer
// from source.
func (vw *view) hasOffer(source string) bool {
	if vw == nil {
		return false
	}
	has := func(v *view) bool {
		return slices.ContainsFunc(v.offers, func(o offerView) bool { return o.source == source })
	}
	return has(vw) || (vw.gated != nil && has(vw.gated))
}

// offerView is one offer of the model, with its fields and its price at
// the defaults.
type offerView struct {
	of     catalog.Offer
	source string
	om     catalog.OfferFields
	est    price.Estimate
	// at is what est was taken at beyond the card's defaults (atOf).
	at map[string]any
}

// sourceOrder is the order a card lists the sources in: the makers' own
// USD-billed APIs, then OpenRouter, then fal.ai, then Alibaba Token Plan and
// ElevenLabs (whose USD figures on shared models are reference equivalents of
// subscription credits, so OpenRouter's real USD bills appear on shared model
// cards and win ties in auto).
var sourceOrder = []string{agentapi.PayOpenAI, agentapi.PayGemini, agentapi.PayXAI, agentapi.PayOpenRouter, agentapi.PayFal, agentapi.PayAlibaba, agentapi.PayElevenLabs}

func sourceRank(s string) int {
	if i := slices.Index(sourceOrder, s); i >= 0 {
		return i
	}
	return len(sourceOrder)
}

// The prompts a card prices runs with and its example says.
const (
	imagePrompt = "a red fox in fresh snow at dawn"
	videoPrompt = "a red fox trots through fresh snow at dawn, the camera follows"
)

// samplePicture is the picture the prices of input_detail are for. A card
// prices a model that needs files with the fewest it runs with
// (catalog.Needed), and its prices say so in at.
var samplePicture = func() catalog.RunFile {
	f := catalog.SamplePicture
	f.Role = catalog.RoleRef
	return f
}()

// build describes every shown model of the catalog.
func build(models []catalog.Model, v catalog.Vocabulary) *catalogView {
	models = catalog.OfKinds(models, catalog.Image, catalog.Video, catalog.Speech)
	cv := &catalogView{models: models, byID: map[string]*view{}, byShort: map[string]*view{}}
	b := builder{v: v, models: models}
	shared := map[string]bool{}
	for _, m := range models {
		if !m.Shown() {
			continue
		}
		vw := b.view(m)
		if len(vw.offers) == 0 {
			// Every offer is of a provider the agent API does not name.
			continue
		}
		cv.views = append(cv.views, vw)
		cv.byID[m.ID] = vw
		s := catalog.ShortIDOf(m)
		if _, dup := cv.byShort[s]; dup {
			// Saved by two syncs, as when one model's entry did not decode:
			// the name finds neither.
			shared[s] = true
		}
		if s != "" {
			cv.byShort[s] = vw
		}
	}
	for s := range shared {
		delete(cv.byShort, s)
	}
	return cv
}

type builder struct {
	v      catalog.Vocabulary
	models []catalog.Model
}

func (b builder) view(m catalog.Model) *view {
	var all, open []catalog.Offer
	for _, of := range m.Offers {
		if of.Hidden != "" {
			continue
		}
		all = append(all, of)
		if !catalog.NeedsImageVideo(of.Provider, m.Kind) {
			open = append(open, of)
		}
	}
	if len(all) == 0 {
		return &view{m: m}
	}
	if len(open) == len(all) {
		return b.viewOf(m, all)
	}
	if len(open) == 0 {
		vw := b.viewOf(m, all)
		vw.gatedOnly = true
		return vw
	}
	vw := b.viewOf(m, open)
	vw.gated = b.viewOf(m, all)
	return vw
}

func (b builder) viewOf(m catalog.Model, rawOffers []catalog.Offer) *view {
	vw := &view{m: m}
	for _, of := range rawOffers {
		om := b.v.Map(m, of)
		if m.Traits.Fast != "" {
			if _, _, ok := catalog.FastOffer(b.models, m, of); !ok {
				om.Fields = slices.DeleteFunc(om.Fields, func(f catalog.OfferField) bool { return f.Name == agentapi.FieldFast })
			}
		}
		vw.offers = append(vw.offers, offerView{of: of, source: of.Provider, om: om})
	}
	slices.SortStableFunc(vw.offers, func(x, y offerView) int { return cmp.Compare(sourceRank(x.source), sourceRank(y.source)) })
	defaults := cardDefaults(b.v.Fields, vw.offers)
	for i := range vw.offers {
		est, r, files, _ := b.estimate(m, vw.offers[i].of, nil, nil)
		vw.offers[i].est, vw.offers[i].at = est, atOf(r, "", defaults, files)
	}
	for _, place := range m.Traits.Recommend {
		if vw.suggest == 0 || place < vw.suggest {
			vw.suggest = place
		}
	}

	c := agentapi.Card{ModelInfo: infoOf(m), Description: m.Description}
	if d := m.Traits.Deprecated; d != nil {
		c.Successor = d.Successor
	}
	var rules []string
	c.Inputs, rules = b.inputs(m, vw.offers)
	c.Fields, c.Combos = b.fields(m, vw.offers, &rules)
	c.Rules = append(rules, b.modelRules(m, vw.offers, c.Fields)...)
	for _, o := range vw.offers {
		c.Unmapped = append(c.Unmapped, o.om.Unmapped...)
		c.Unmapped = append(c.Unmapped, o.om.Known...)
		c.Unmapped = append(c.Unmapped, o.om.Unsendable...)
	}
	slices.Sort(c.Unmapped)
	c.Unmapped = slices.Compact(c.Unmapped)
	c.Pay, vw.plan, vw.freeOpen = b.pay(m, vw.offers, &c.Rules)
	c.Example = example(m, c.Inputs)
	if m.Kind == catalog.Speech {
		c.Speaking = speakingOf(m)
		c.Example = voiceExample(m, c.Inputs, c.Fields)
		c.Rules = append(c.Rules, speechRules(m, c.Speaking, c.Fields)...)
		c.Rules = append(c.Rules, cloneRules(m)...)
	}
	c.CardVersion = versionOf(c)
	vw.card = c
	for _, r := range b.v.Roles {
		if slices.ContainsFunc(c.Inputs, func(in agentapi.CardInput) bool { return in.Role == r.Name }) {
			vw.roles = append(vw.roles, r.Name)
		}
	}
	return vw
}

// infoOf is what a card and a line of the list say of any model.
func infoOf(m catalog.Model) agentapi.ModelInfo {
	info := agentapi.ModelInfo{
		ID: m.ID, ShortID: catalog.ShortIDOf(m), Kind: string(m.Kind), Name: m.Name, Maker: m.Maker,
		Note: noteOf(m.ID), Free: m.Free, Suggested: len(m.Traits.Recommend) > 0,
	}
	if f := m.Traits.Family; f != nil {
		info.Outdated = f.OutdatedBy
	}
	if d := m.Traits.Deprecated; d != nil {
		info.Deprecated, info.ShutsDown = true, d.ShutsDown
	}
	return info
}

// noteOf is the model's note in English: a line of the interface, so it
// lives in i18n under note.<model id>.
func noteOf(model string) string {
	key := "note." + model
	if !i18n.Has(key) {
		return ""
	}
	return i18n.T("en", key)
}

// resolveOffer resolves run against of. A model that takes a sound as its
// source (Voice Changer, Voice Isolator, Dubbing, Creatify Aurora) refuses a
// sound given as --ref with a word of its own, where the vocabulary would only
// say that the model takes no reference.
func resolveOffer(v catalog.Vocabulary, models []catalog.Model, m catalog.Model, of catalog.Offer, run catalog.Run) (catalog.Resolved, error) {
	if in := catalog.InputsOf(m, of); in.Audio != nil && in.Audio.Role == catalog.RoleSource {
		for _, f := range run.Files {
			if f.Media == "audio" && f.Role == catalog.RoleRef {
				return catalog.Resolved{}, &catalog.FieldError{
					Code:    catalog.CodeWrongInputs,
					Field:   catalog.RoleRef,
					Message: fmt.Sprintf("%s takes audio as --source, not --ref", m.ID),
				}
			}
		}
	}
	return v.Resolve(models, m, of, run)
}

// estimate prices a run of the offer with the fields given and the rest at
// the composer's defaults, as a quote would (catalog.Resolve), with the
// fewest files the model runs with (catalog.Needed) and those of extra in a
// role and medium they do not fill. all are the files it is priced with. A
// run the offer refuses is priced as unknown, and ok is false.
func (b builder) estimate(m catalog.Model, of catalog.Offer, fields map[string]any, extra []catalog.RunFile) (e price.Estimate, r catalog.Resolved, all []catalog.RunFile, ok bool) {
	all = catalog.Needed(m, of)
	for _, f := range extra {
		if !slices.ContainsFunc(all, func(g catalog.RunFile) bool { return g.Role == f.Role && g.Media == f.Media }) {
			all = append(all, f)
		}
	}
	if m.Kind == catalog.Speech {
		fields = withRequired(b.v.Map(m, of), fields, all)
	}
	r, err := resolveOffer(b.v, b.models, m, of, catalog.Run{Fields: fields, Files: all})
	if err != nil {
		return price.Estimate{Offer: of.ID, Kind: price.Unknown}, r, all, false
	}
	return priceOf(r, all, samplePrompt(m.Kind)), r, all, true
}

// priceOf is the price of a resolved run: each of its jobs at its own n,
// summed by price.Sum as a quote sums them (plan.go, price), one job too,
// so a card and a quote of the same run say the same.
func priceOf(r catalog.Resolved, files []catalog.RunFile, prompt string) price.Estimate {
	req := priceRequest(r, files, prompt)
	var parts []price.Estimate
	for i := range r.Jobs {
		job := req
		job.Settings = r.JobSettings(i)
		parts = append(parts, price.Of(r.Model, r.Offer, job))
	}
	return price.Sum(parts...)
}

// priceRequest is what the price of a resolved run reads of its files, as
// the site's quote reads them (internal/api, priceRequest): the frames are
// the first pictures, the other pictures references, the first clip the
// video, every clip's length, the sounds.
func priceRequest(r catalog.Resolved, files []catalog.RunFile, prompt string) price.Request {
	req := price.Request{Settings: r.Settings, Prompt: prompt}
	for _, i := range r.Order {
		f := files[i]
		switch f.Media {
		case "image":
			if req.Frames < r.Count.Frames {
				req.Frames++
				continue
			}
			req.Images = append(req.Images, price.Image{Width: f.Width, Height: f.Height})
		case "video":
			if req.Video == nil {
				req.Video = &price.Video{Seconds: f.Seconds, Width: f.Width, Height: f.Height, FPS: f.FPS}
			}
			req.Clips = append(req.Clips, f.Seconds)
		case "audio":
			req.Sounds++
			if f.Seconds > 0 {
				req.AudioSecs = append(req.AudioSecs, f.Seconds)
			}
		}
	}
	return req
}

// inputs are the card's inputs, a row per role and medium, from every
// offer: a row only some offers have says which. The rules are those of
// the inputs alone.
func (b builder) inputs(m catalog.Model, offers []offerView) ([]agentapi.CardInput, []string) {
	type row struct {
		in      agentapi.CardInput
		sources []string
	}
	var rows []row
	var rules []rule
	for _, o := range offers {
		in := catalog.InputsOf(m, o.of)
		for _, r := range inputRows(m, in) {
			i := slices.IndexFunc(rows, func(x row) bool { return sameJSON(x.in, r) })
			if i < 0 {
				rows = append(rows, row{in: r})
				i = len(rows) - 1
			}
			rows[i].sources = append(rows[i].sources, o.source)
		}
		for _, text := range inputRules(m, in) {
			rules = addRule(rules, text, o.source)
		}
	}
	out := make([]agentapi.CardInput, 0, len(rows))
	for _, r := range rows {
		if len(r.sources) < len(offers) {
			r.in.Note = "only with " + payFlags(r.sources)
		}
		out = append(out, r.in)
	}
	return out, sentences(rules, len(offers))
}

// inputRows are the rows of one offer's inputs.
func inputRows(m catalog.Model, in catalog.Inputs) []agentapi.CardInput {
	var out []agentapi.CardInput
	if img := in.Images; img != nil {
		if img.Refs > 0 {
			r := agentapi.CardInput{Role: agentapi.RoleRef, Media: "image", Max: img.Refs}
			// A picture is a must for an image edit's model and for a video
			// that needs a portrait (Creatify Aurora), not for a reference
			// of a video that also takes frames.
			if m.Kind == catalog.Image || (m.Traits.References != nil && m.Traits.References.ImageRequired) {
				r.Min = img.Min
			}
			out = append(out, r)
		}
		if img.Frames > 0 {
			r := agentapi.CardInput{Role: agentapi.RoleStart, Media: "image", Max: 1}
			if m.Kind == catalog.Video {
				// Min is 1 only where the model needs a start frame.
				r.Min = img.Min
			}
			out = append(out, r)
		}
		if img.Frames > 1 {
			out = append(out, agentapi.CardInput{Role: agentapi.RoleEnd, Media: "image", Max: 1})
		}
	}
	clip := func(c *catalog.ClipInputs, role, media string) {
		if c == nil {
			return
		}
		r := agentapi.CardInput{Role: role, Media: media, Min: c.Min, Max: c.Max, TotalSecs: c.TotalSecs, MaxBytes: c.MaxBytes}
		if c.Secs != nil {
			r.MinSecs, r.MaxSecs = c.Secs.Min, c.Secs.Max
		}
		out = append(out, r)
	}
	if v := in.Videos; v != nil {
		role := agentapi.RoleRef
		if v.Role == catalog.RoleSource {
			role = agentapi.RoleSource
		}
		clip(v, role, "video")
	}
	if a := in.Audio; a != nil {
		role := agentapi.RoleRef
		if a.Role == catalog.RoleSource {
			role = agentapi.RoleSource
		}
		clip(a, role, "audio")
	}
	return out
}

// inputRules are the sentences of one offer's inputs.
func inputRules(m catalog.Model, in catalog.Inputs) []string {
	var out []string
	img := in.Images
	if img != nil && img.Refs > 0 && len(img.RefDurations) > 0 && m.Kind == catalog.Video {
		out = append(out, fmt.Sprintf("With a picture as --ref, --duration is %s.", secondsWords(img.RefDurations)))
	}
	if img != nil && img.Frames > 0 && len(img.FrameDurations) > 0 {
		out = append(out, fmt.Sprintf("With --start, --duration is %s.", secondsWords(img.FrameDurations)))
	}
	if v := in.Videos; v != nil && v.Role == catalog.RoleSource && len(v.Durations) > 0 {
		with := "--source"
		if m.Traits.Continue {
			with = "--source or --continue"
		}
		out = append(out, fmt.Sprintf("With %s, --duration is %s, the seconds the model adds.", with, secondsWords(v.Durations)))
	}
	// A frame goes with no other file but the end frame (Inputs.Check).
	var others []string
	if (img != nil && img.Refs > 0) || (in.Videos != nil && in.Videos.Role == catalog.RoleReference) || (in.Audio != nil && in.Audio.Role != catalog.RoleSource) {
		others = append(others, flagOf(agentapi.RoleRef))
	}
	if (in.Videos != nil && in.Videos.Role == catalog.RoleSource) || (in.Audio != nil && in.Audio.Role == catalog.RoleSource) {
		others = append(others, flagOf(agentapi.RoleSource))
	}
	if m.Kind == catalog.Video && img != nil && img.Frames > 0 && len(others) > 0 {
		out = append(out, fmt.Sprintf("--start and --end do not go with %s.", strings.Join(others, " or ")))
	}
	if img != nil && img.Frames > 1 {
		out = append(out, "--end needs --start.")
	}
	// A video model that follows the length of a sound it is given: the
	// sound sets the length, so the length sets the price.
	if m.Kind == catalog.Video && in.Audio != nil && in.Audio.Role == catalog.RoleSource {
		out = append(out, "The result is as long as --source, so its length sets the price.")
	}
	switch {
	case in.Files > 0 && in.Files == in.FilesMin:
		if len(others) == 1 && others[0] == flagOf(agentapi.RoleSource) {
			out = append(out, fmt.Sprintf("Exactly %d %s as --source.", in.Files, pluralFile(in.Files)))
		} else {
			out = append(out, fmt.Sprintf("Exactly %d %s in all.", in.Files, pluralFile(in.Files)))
		}
	default:
		if in.Files > 0 {
			out = append(out, fmt.Sprintf("At most %d %s in all.", in.Files, pluralFile(in.Files)))
		}
		if in.FilesMin > 0 {
			out = append(out, fmt.Sprintf("At least %d %s in all.", in.FilesMin, pluralFile(in.FilesMin)))
		}
	}
	return out
}

func pluralFile(n int) string {
	if n == 1 {
		return "file"
	}
	return "files"
}

// fields are the card's fields, from every offer: values and ranges
// joined, the default and the prices of the first offer that has the
// field, and a rule where another offer differs. combos are the pairs of
// aspect and res that exist, when not every pair does.
func (b builder) fields(m catalog.Model, offers []offerView, rules *[]string) ([]agentapi.CardField, []map[string]any) {
	out := []agentapi.CardField{}
	var differ []rule
	var conds []string
	defaults := cardDefaults(b.v.Fields, offers)
	for _, vf := range b.v.Fields {
		var has []int
		for i, o := range offers {
			if _, ok := o.om.Field(vf.Name); ok {
				has = append(has, i)
			}
		}
		if len(has) == 0 {
			continue
		}
		first, _ := offers[has[0]].om.Field(vf.Name)
		cf := agentapi.CardField{
			Name: vf.Name, Type: first.Type, Values: slices.Clone(first.Values), Min: first.Min, Max: first.Max,
			Default: first.Default, DefaultFrom: first.DefaultFrom, Only: first.Only,
		}
		var seen map[string]bool
		if len(has) > 1 {
			seen = make(map[string]bool, len(cf.Values))
			for _, y := range cf.Values {
				if b, err := json.Marshal(y); err == nil {
					seen[string(b)] = true
				}
			}
		}
		for _, i := range has[1:] {
			f, _ := offers[i].om.Field(vf.Name)
			for _, x := range f.Values {
				b, err := json.Marshal(x)
				if err != nil {
					cf.Values = append(cf.Values, x)
					continue
				}
				k := string(b)
				if !seen[k] {
					seen[k] = true
					cf.Values = append(cf.Values, x)
				}
			}
			if f.Min != nil && (cf.Min == nil || *f.Min < *cf.Min) {
				cf.Min = f.Min
			}
			if f.Max != nil && (cf.Max == nil || *f.Max > *cf.Max) {
				cf.Max = f.Max
			}
		}
		if len(vf.Values) > 0 {
			slices.SortStableFunc(cf.Values, func(x, y any) int {
				return slices.Index(vf.Values, fmt.Sprint(x)) - slices.Index(vf.Values, fmt.Sprint(y))
			})
		}
		for _, i := range has {
			f, _ := offers[i].om.Field(vf.Name)
			for _, text := range differs(cf, f) {
				differ = addRule(differ, text, offers[i].source)
			}
		}
		// What the field and its values go only with, by the offers that
		// have it.
		var when []rule
		for _, i := range has {
			f, _ := offers[i].om.Field(vf.Name)
			if len(f.Only) > 0 {
				when = addRule(when, fmt.Sprintf("%s goes only with %s.", flagOf(vf.Name), condWords(f.Only)), offers[i].source)
			}
			for _, value := range slices.Sorted(maps.Keys(f.Needs)) {
				text := fmt.Sprintf("%s %s goes only with %s.", flagOf(vf.Name), value, condWords(f.Needs[value]))
				when = addRule(when, text, offers[i].source)
			}
		}
		conds = append(conds, sentences(when, len(has))...)
		if len(has) < len(offers) {
			for _, i := range has {
				cf.Sources = append(cf.Sources, offers[i].source)
			}
		}
		cf.Required, conds = requiredBy(offers, has, vf, conds)
		b.prices(m, offers, has, vf, &cf, defaults)
		if cf.Pricing && vf.Name == agentapi.FieldInputDetail {
			conds = append(conds, fmt.Sprintf("The prices of %s are for one %dx%d picture as --ref.", flagOf(vf.Name), samplePicture.Width, samplePicture.Height))
		}
		out = append(out, cf)
	}
	*rules = append(*rules, sentences(differ, -1)...)
	*rules = append(*rules, conds...)

	// The pairs of a size, where not every pair exists.
	var combos []map[string]any
	for _, o := range offers {
		sizes := o.om.Sizes()
		if len(sizes) == 0 || fullProduct(sizes) {
			continue
		}
		for _, s := range sizes {
			pair := map[string]any{agentapi.FieldAspect: s[0], agentapi.FieldRes: s[1]}
			if !slices.ContainsFunc(combos, func(c map[string]any) bool { return maps.Equal(c, pair) }) {
				combos = append(combos, pair)
			}
		}
		text := "Only the pairs of --aspect and --res under combos exist."
		if len(offers) > 1 {
			text = "With " + payFlags([]string{o.source}) + ", only the pairs of --aspect and --res under combos exist."
		}
		*rules = append(*rules, text)
	}
	return out, combos
}

// differs says how one offer's field differs from the card's: the values
// it takes, its range, its default.
func differs(cf agentapi.CardField, f catalog.OfferField) []string {
	flag := flagOf(cf.Name)
	var out []string
	if len(f.Values) > 0 && !sameJSON(sortedJSON(f.Values), sortedJSON(cf.Values)) {
		out = append(out, fmt.Sprintf("%s is %s.", flag, orWords(f.Values)))
	}
	if f.Min != nil && cf.Min != nil && (*f.Min != *cf.Min || *f.Max != *cf.Max) {
		out = append(out, fmt.Sprintf("%s is %s to %s.", flag, number(*f.Min), number(*f.Max)))
	}
	switch {
	case f.DefaultFrom == catalog.DefaultFromProvider && cf.DefaultFrom != catalog.DefaultFromProvider:
		out = append(out, fmt.Sprintf("%s is left to the provider when not set.", flag))
	case f.Default != nil && !sameJSON(f.Default, cf.Default):
		out = append(out, fmt.Sprintf("%s defaults to %s.", flag, word(f.Default)))
	}
	return out
}

func fullProduct(sizes [][2]string) bool {
	aspects, res := map[string]bool{}, map[string]bool{}
	for _, s := range sizes {
		aspects[s[0]], res[s[1]] = true, true
	}
	return len(sizes) == len(aspects)*len(res)
}

// prices fills the price of each value of a field that changes the price,
// the rest at the defaults: every value of an enum, both ends of a range,
// one result and the most for count, the fast model's price for fast. A
// value is priced on the first offer that takes it, which the price names;
// with what it goes only with, or needs; input_detail with one picture as
// --ref; a part of a size with the other part at its default where the pair
// exists, else at the nearest pair, which the price's note names. A price
// taken where another field is not at the card's default says so in at.
func (b builder) prices(m catalog.Model, offers []offerView, has []int, vf catalog.VocabField, cf *agentapi.CardField, defaults map[string]catalog.OfferField) {
	if vf.Name == agentapi.FieldVoice || vf.Name == agentapi.FieldSecondVoice {
		// Whose voice reads does not change the price, and a model has
		// hundreds.
		return
	}
	var values []any
	switch cf.Type {
	case catalog.Text:
		return
	case catalog.Range, catalog.Integer:
		if vf.Name == agentapi.FieldSeed || cf.Min == nil {
			return
		}
		values = []any{*cf.Min, *cf.Max}
	default:
		values = cf.Values
	}
	var files []catalog.RunFile
	if vf.Name == agentapi.FieldInputDetail {
		files = []catalog.RunFile{samplePicture}
	}
	prices := map[string]agentapi.Estimate{}
	var seen []price.Estimate
	for _, x := range values {
		o, f, ok := offerTaking(offers, has, vf.Name, x)
		if !ok {
			continue
		}
		fields := map[string]any{vf.Name: x}
		for other, allowed := range f.Only {
			fields[other] = allowed[0]
		}
		for other, allowed := range f.Needs[word(x)] {
			fields[other] = allowed[0]
		}
		est, r, all, _ := b.estimate(m, o.of, fields, files)
		e := estimateOf(est)
		e.Offer = o.of.ID
		e.At = atOf(r, vf.Name, defaults, all)
		if note := partNote(o, f, x, r); note != "" {
			e.Note = strings.TrimPrefix(e.Note+"; "+note, "; ")
		}
		prices[word(x)] = e
		seen = append(seen, est)
	}
	if slices.ContainsFunc(seen, func(e price.Estimate) bool { return !samePrice(e, seen[0]) }) {
		cf.Pricing, cf.Prices = true, prices
	}
}

// cardDefaults are the fields as the card shows their defaults: each from
// the first offer that has it. A field the card does not have is not a key.
func cardDefaults(fields []catalog.VocabField, offers []offerView) map[string]catalog.OfferField {
	out := map[string]catalog.OfferField{}
	for _, vf := range fields {
		for _, o := range offers {
			if f, ok := o.om.Field(vf.Name); ok {
				out[vf.Name] = f
				break
			}
		}
	}
	return out
}

// atOf is what a price was taken at beyond the card's defaults: the fields
// other than name whose value is not the card's default, {"aspect": "16:9"}
// for GPT Image's 4K, which does not come at 1:1; and the sample files, by
// role, {"ref": 1} for a model that needs a picture. A field whose card
// default follows the first file, and that did, is at its default. Nil when
// there is nothing.
func atOf(r catalog.Resolved, name string, defaults map[string]catalog.OfferField, files []catalog.RunFile) map[string]any {
	at := map[string]any{}
	for _, f := range r.Fields {
		d, onCard := defaults[f.Name]
		switch {
		case f.Name == name || !onCard || d.Required || sameJSON(f.Value, d.Default):
		case d.DefaultFrom == catalog.DefaultFromInput && f.SetBy == catalog.DefaultFromInput:
		default:
			at[f.Name] = f.Value
		}
	}
	for _, f := range files {
		n, _ := at[f.Role].(int)
		at[f.Role] = n + 1
	}
	if len(at) == 0 {
		return nil
	}
	return at
}

// partNote says where the price of one part of a size is not at the other
// part's default: "at --aspect 16:9; 4K does not come at 1:1".
func partNote(o offerView, f catalog.OfferField, x any, r catalog.Resolved) string {
	if f.Part == "" {
		return ""
	}
	other := agentapi.FieldAspect
	if f.Part == catalog.PartAspect {
		other = agentapi.FieldRes
	}
	d, ok := o.om.Field(other)
	if !ok || d.Default == nil {
		return ""
	}
	i := slices.IndexFunc(r.Fields, func(rf catalog.ResolvedField) bool { return rf.Name == other })
	if i < 0 || sameJSON(r.Fields[i].Value, d.Default) {
		return ""
	}
	return fmt.Sprintf("at %s %s; %s does not come at %s", flagOf(other), word(r.Fields[i].Value), word(x), word(d.Default))
}

// offerTaking is the first offer whose field takes the value.
func offerTaking(offers []offerView, has []int, name string, x any) (offerView, catalog.OfferField, bool) {
	for _, i := range has {
		f, _ := offers[i].om.Field(name)
		n, isNumber := x.(float64)
		switch {
		case len(f.Values) > 0 && !slices.ContainsFunc(f.Values, func(y any) bool { return sameJSON(x, y) }):
		case f.Min != nil && (!isNumber || n < *f.Min || n > *f.Max):
		default:
			return offers[i], f, true
		}
	}
	return offerView{}, catalog.OfferField{}, false
}

func samePrice(a, b price.Estimate) bool {
	return a.Kind == b.Kind && math.Abs(a.USD-b.USD) < 1e-9 && math.Abs(a.MaxUSD-b.MaxUSD) < 1e-9
}

// modelRules are the sentences between the fields and the rest of the
// model: a default that follows the input, the length the model picks, the
// fast mode, going on from a run.
func (b builder) modelRules(m catalog.Model, offers []offerView, fields []agentapi.CardField) []string {
	var out []string
	for _, f := range fields {
		if f.DefaultFrom == catalog.DefaultFromInput {
			out = append(out, fmt.Sprintf("Without %s, %s follows the shape of the first input.", flagOf(f.Name), f.Name))
		}
		if f.Name == agentapi.FieldDuration && slices.ContainsFunc(f.Values, func(x any) bool { return x == agentapi.Auto }) {
			out = append(out, "--duration auto lets the model pick the length; the price is up to its longest.")
		}
		if f.Name == agentapi.FieldCount && len(offers) > 0 {
			switch most := catalog.AtOnce(offers[0].of); {
			case f.Max == nil || float64(most) >= *f.Max:
			case most == 1:
				out = append(out, "Each result of --count is a job of its own, charged on its own.")
			default:
				out = append(out, fmt.Sprintf("--count above %d runs as several jobs of up to %d, each charged on its own.", most, most))
			}
		}
	}
	if l := m.Traits.PicksLength; l != nil {
		out = append(out, fmt.Sprintf("The model picks the length, %d to %d s; the price is up to the longest.", l.Min, l.Max))
	}
	if s := m.Traits.SourceVideo; s != nil && s.KeepsLength {
		out = append(out, "The result is as long as --source, so its length sets the price.")
	}
	if len(offers) > 0 {
		if rule := neededRule(catalog.Needed(m, offers[0].of)); rule != "" {
			out = append(out, rule)
		}
	}
	if m.Traits.Continue {
		out = append(out, "--continue <run> goes on from the video of a run of this model.")
	}
	switch {
	case m.Traits.FastOf != "":
		out = append(out, fmt.Sprintf("This is the fast mode of %s; --fast is always on.", b.named(m.Traits.FastOf)))
	case m.Traits.Fast != "":
		out = append(out, fmt.Sprintf("--fast runs %s, the model's faster mode, at its price.", b.named(m.Traits.Fast)))
	}
	return out
}

// condWords says a condition on fields: "--format png or webp".
func condWords(cond map[string][]any) string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(cond)) {
		out = append(out, flagOf(name)+" "+orWords(cond[name]))
	}
	return strings.Join(out, " and ")
}

// named is a model as a sentence names it: "Wan 3.0 Prime (alibaba/wan-3.0-prime)".
func (b builder) named(id string) string {
	if i := slices.IndexFunc(b.models, func(m catalog.Model) bool { return m.ID == id }); i >= 0 && b.models[i].Name != "" {
		return b.models[i].Name + " (" + id + ")"
	}
	return id
}

// pay is the sources a card lists: the free allowance where the model has a
// plan, and each provider of an offer, and the fields a free run may set.
// Who is connected is the person's, filled in later.
func (b builder) pay(m catalog.Model, offers []offerView, rules *[]string) ([]agentapi.PaySource, *free.Plan, []string) {
	out := []agentapi.PaySource{}
	var plan *free.Plan
	var openNames []string
	for _, o := range offers {
		p, ok := free.PlanOf(o.of.ID)
		if !ok {
			continue
		}
		plan = &p
		locks := b.v.FieldsOf(m, o.of, p.Settings())
		var open []string
		for _, f := range o.om.Fields {
			if f.Param != "" && p.Open(f.Param) {
				delete(locks, f.Name)
				open = append(open, flagOf(f.Name))
				openNames = append(openNames, f.Name)
			}
		}
		out = append(out, agentapi.PaySource{Source: agentapi.PayFree, Offer: o.of.ID, Locks: locks})
		*rules = append(*rules, freeRules(p, open)...)
		break
	}
	for _, o := range offers {
		s := agentapi.PaySource{Source: o.source, Offer: o.of.ID}
		if len(offers) > 1 {
			for _, f := range o.om.Fields {
				if !slices.ContainsFunc(offers, func(x offerView) bool {
					_, has := x.om.Field(f.Name)
					return x.of.ID != o.of.ID && has
				}) {
					s.Only = append(s.Only, f.Name)
				}
			}
		}
		out = append(out, s)
	}
	return out, plan, openNames
}

// freeRules say what a free run takes.
func freeRules(p free.Plan, open []string) []string {
	var out []string
	if len(open) > 0 {
		out = append(out, fmt.Sprintf("With --pay free, a run sets only %s; the rest is as its locks say.", strings.Join(open, " and ")))
	} else {
		out = append(out, "With --pay free, a run sets no field; its locks say what it gets.")
	}
	switch {
	case p.StartFrame():
		out = append(out, "With --pay free, a run takes at most one picture, as --start.")
	case p.MaxSourceSeconds > 0:
		out = append(out, fmt.Sprintf("With --pay free, --source is at most %s s.", number(p.MaxSourceSeconds)))
	case p.MaxInputs > 0:
		out = append(out, fmt.Sprintf("With --pay free, a run takes at most %d pictures.", p.MaxInputs))
	case p.Kind == catalog.Image:
		out = append(out, "With --pay free, a run takes no picture.")
	}
	return out
}

// example is a command that runs the model with the inputs it needs.
func example(m catalog.Model, inputs []agentapi.CardInput) string {
	id := catalog.ShortIDOf(m)
	if id == "" {
		id = m.ID
	}
	parts := []string{"framy", string(m.Kind)}
	if takesText(m) {
		prompt := imagePrompt
		if m.Kind == catalog.Video {
			prompt = videoPrompt
		}
		parts = append(parts, strconv.Quote(prompt))
	}
	parts = append(parts, "--model", id)
	needed := map[string]bool{}
	for _, in := range inputs {
		if in.Min > 0 && in.Note == "" {
			needed[in.Role+" "+in.Media] = true
		}
	}
	for _, need := range []struct{ key, flag string }{
		{"ref image", "--ref photo.jpg"}, {"start image", "--start first.jpg"}, {"source video", "--source clip.mp4"},
		{"source audio", "--source sound.mp3"}, {"ref video", "--ref clip.mp4"}, {"ref audio", "--ref sound.mp3"},
	} {
		if needed[need.key] {
			parts = append(parts, need.flag)
		}
	}
	return strings.Join(parts, " ")
}

// versionOf is the card's version: a hash of what an agent must know of
// it, without its prices and what of its sources is the person's (who is
// connected, with which key).
func versionOf(c agentapi.Card) string {
	fields := slices.Clone(c.Fields)
	for i := range fields {
		fields[i].Pricing, fields[i].Prices = false, nil
	}
	pay := make([]agentapi.PaySource, len(c.Pay))
	for i, s := range c.Pay {
		pay[i] = agentapi.PaySource{Source: s.Source, Offer: s.Offer, Locks: s.Locks, Only: s.Only}
	}
	b, _ := json.Marshal(struct {
		Kind     string
		Inputs   []agentapi.CardInput
		Fields   []agentapi.CardField
		Combos   []map[string]any
		Rules    []string
		Unmapped []string
		Pay      []agentapi.PaySource
	}{c.Kind, c.Inputs, fields, c.Combos, c.Rules, c.Unmapped, pay})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// cardFor is the card as the person sees it: who of the sources they have,
// whether they can pay, and the price they would.
func (vw *view) cardFor(p payer, typical map[string]int) agentapi.Card {
	c := vw.card
	c.ModelInfo = vw.infoFor(p, typical)
	c.Pay = slices.Clone(c.Pay)
	for i := range c.Pay {
		s := &c.Pay[i]
		if s.Source == agentapi.PayFree {
			s.Connected = p.signedIn
			continue
		}
		if conn, ok := p.conns[s.Source]; ok {
			s.Connected, s.Last4, s.Status = true, conn.Last4, string(conn.Status)
		}
	}
	return c
}

// infoFor is the model's info as the person sees it.
func (vw *view) infoFor(p payer, typical map[string]int, sets ...string) agentapi.ModelInfo {
	info := vw.card.ModelInfo
	freeSlot := vw.freeSlot(p)
	if vw.plan != nil && !vw.freeTakes(sets) {
		// The need sets a field the free allowance does not: priced, and
		// filtered, as a key's.
		info.Free, freeSlot = false, false
	}
	var payable []offerView
	for _, o := range vw.offers {
		if c, ok := p.conns[o.source]; ok && c.Status != keys.Invalid && c.Allows(vw.m.Kind) {
			payable = append(payable, o)
		}
	}
	if p.signedIn {
		can := freeSlot || len(payable) > 0
		info.Payable = &can
	}
	pool := payable
	if len(pool) == 0 {
		pool = vw.offers
	}
	var best *offerView
	for i := range pool {
		if best == nil || cheaper(pool[i].est, best.est) {
			best = &pool[i]
		}
	}
	switch {
	case freeSlot:
		info.Price = &agentapi.Estimate{Kind: agentapi.EstimateExact, Label: "free"}
	case best != nil:
		e := estimateOf(best.est)
		e.At = best.at
		info.Price = &e
	}
	if best != nil {
		info.TypicalSeconds = typical[best.of.ID]
	}
	for _, o := range vw.offers {
		if info.TypicalSeconds == 0 {
			info.TypicalSeconds = typical[o.of.ID]
		}
	}
	return info
}

// freeTakes reports whether a free run can set every one of names that is
// a field of the card; roles and fields the model lacks are not its to say.
func (vw *view) freeTakes(names []string) bool {
	for _, n := range names {
		if slices.ContainsFunc(vw.card.Fields, func(f agentapi.CardField) bool { return f.Name == n }) && !slices.Contains(vw.freeOpen, n) {
			return false
		}
	}
	return true
}

// freeSlot reports whether the person can run the model on the free
// allowance now: a plan that takes no slot, or a slot of its kind left.
func (vw *view) freeSlot(p payer) bool {
	if vw.plan == nil || !p.signedIn {
		return false
	}
	if vw.plan.Unmetered {
		return true
	}
	if p.usage == nil {
		return false
	}
	meter := p.usage.Images
	if vw.plan.Kind == catalog.Video {
		meter = p.usage.Videos
	}
	return meter.Left() > 0
}

// cheaper orders estimates by the most a run can cost, an unknown last.
func cheaper(a, b price.Estimate) bool {
	if (a.Kind == price.Unknown) != (b.Kind == price.Unknown) {
		return b.Kind == price.Unknown
	}
	return a.Most() < b.Most()-1e-12
}

// neededRule says which files the card's prices are taken with, for a model
// that cannot run without: "The prices on this card are for a 1024x1024
// picture as --ref."
func neededRule(files []catalog.RunFile) string {
	type group struct {
		f catalog.RunFile
		n int
	}
	var groups []group
	for _, f := range files {
		if i := slices.IndexFunc(groups, func(g group) bool { return g.f.Role == f.Role && g.f.Media == f.Media }); i >= 0 {
			groups[i].n++
			continue
		}
		groups = append(groups, group{f: f, n: 1})
	}
	var parts []string
	for _, g := range groups {
		count := "a"
		if g.n > 1 {
			count = strconv.Itoa(g.n)
		}
		var what string
		switch g.f.Media {
		case "image":
			what = fmt.Sprintf("%s %dx%d picture", count, g.f.Width, g.f.Height)
		case "video":
			what = fmt.Sprintf("%s %s s clip at %dp", count, number(g.f.Seconds), g.f.Height)
		default:
			what = fmt.Sprintf("%s %s s sound", count, number(g.f.Seconds))
		}
		if g.n > 1 {
			what += "s"
		}
		parts = append(parts, what+" as "+flagOf(g.f.Role))
	}
	if len(parts) == 0 {
		return ""
	}
	return "The prices on this card are for " + strings.Join(parts, " and ") + "."
}
