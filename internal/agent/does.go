// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/price"
)

// What a model is for, what it reaches and what it weighs
// (docs/agents.md, Choosing a model): facts read from the catalog, the same
// rule for every model, so an agent compares them without framy putting one
// forward.

// toolDoes is what each tool of the overlay does. A way of a model to draw
// (vector, utility, styles, svg) makes a picture from words, so it is no
// tool here.
var toolDoes = map[string][]string{
	"upscale":      {agentapi.DoesUpscale},
	"bit_depth":    {agentapi.DoesBitDepth},
	"cutout":       {agentapi.DoesCutout, agentapi.DoesTransparent},
	"background":   {agentapi.DoesCutout, agentapi.DoesTransparent},
	"layerize":     {agentapi.DoesLayers, agentapi.DoesTransparent},
	"maps":         {agentapi.DoesDepth, agentapi.DoesNormals, agentapi.DoesObjects},
	"vectorize":    {agentapi.DoesVectorize, agentapi.DoesSVG},
	"edit":         {agentapi.DoesEdit},
	"extend":       {agentapi.DoesExtend},
	"reframe":      {agentapi.DoesReframe},
	"relight":      {agentapi.DoesRelight},
	"camera":       {agentapi.DoesCamera},
	"composite":    {agentapi.DoesComposite},
	"render":       {agentapi.DoesRender},
	"recast":       {agentapi.DoesRecast},
	"lip_sync":     {agentapi.DoesLipSync},
	"dub":          {agentapi.DoesDub},
	"dub_clip":     {agentapi.DoesDub},
	"voice_change": {agentapi.DoesVoiceChange},
	"denoise":      {agentapi.DoesIsolate},
	"stems":        {agentapi.DoesStems},
}

var drawingWays = []string{"vector", "utility", "styles", "svg"}

// doesOf are the abilities of a model, in the order of agentapi.Abilities.
func doesOf(m catalog.Model, offers []offerView, c agentapi.Card) []string {
	tool := m.Traits.Tool
	fam := m.Traits.Family
	if tool == "" && fam != nil && !slices.Contains(drawingWays, fam.Tool) {
		tool = fam.Tool
	}
	has := map[string]bool{}
	for _, d := range toolDoes[tool] {
		has[d] = true
	}
	if fam != nil && (fam.Format == "vector" || fam.Tool == "svg") {
		has[agentapi.DoesSVG] = true
	}
	input := func(role, media string) bool {
		return slices.ContainsFunc(c.Inputs, func(in agentapi.CardInput) bool { return in.Role == role && in.Media == media })
	}
	field := func(name string) (agentapi.CardField, bool) {
		i := slices.IndexFunc(c.Fields, func(f agentapi.CardField) bool { return f.Name == name })
		if i < 0 {
			return agentapi.CardField{}, false
		}
		return c.Fields[i], true
	}
	if f, ok := field(agentapi.FieldBackground); ok && slices.Contains(f.Values, any("transparent")) {
		has[agentapi.DoesTransparent] = true
	}
	if _, ok := field(agentapi.FieldGIFFrames); ok {
		has[agentapi.DoesGIF] = true
	}
	if tool == "" {
		switch {
		case m.Traits.EditOf != "":
			has[agentapi.DoesEdit] = true
		case m.Traits.ExtendOf != "":
			has[agentapi.DoesExtend] = true
		case m.Kind == catalog.Video && input(agentapi.RoleSource, "audio"):
			has[agentapi.DoesAvatar] = true
		default:
			if slices.ContainsFunc(offers, func(o offerView) bool { return len(catalog.Needed(m, o.of)) == 0 }) {
				has[agentapi.DoesCreate] = true
			}
			if fam != nil && fam.Tool == "styles" {
				has[agentapi.DoesStyle] = true
			} else if m.Kind == catalog.Image && input(agentapi.RoleRef, "image") || m.Kind == catalog.Video && input(agentapi.RoleSource, "video") {
				has[agentapi.DoesEdit] = true
			}
		}
		if m.Kind == catalog.Speech && input(agentapi.RoleRef, "audio") {
			has[agentapi.DoesClone] = true
		}
		if input(agentapi.RoleStart, "image") {
			has[agentapi.DoesAnimate] = true
		}
	}
	if m.Traits.Continue {
		has[agentapi.DoesContinue] = true
	}
	if _, ok := field(agentapi.FieldSecondVoice); ok {
		has[agentapi.DoesDialogue] = true
	}
	var out []string
	for _, a := range agentapi.Abilities {
		if has[a.Name] {
			out = append(out, a.Name)
		}
	}
	return out
}

// reachOf is the most the card says a model makes or takes; nil for
// nothing to say.
func reachOf(c agentapi.Card) *agentapi.Reach {
	var r agentapi.Reach
	for _, f := range c.Fields {
		switch f.Name {
		case agentapi.FieldRes:
			for _, v := range f.Values {
				if s, ok := v.(string); ok && s != agentapi.Auto {
					// The values are in the vocabulary's order, the smallest
					// first.
					r.Res = s
				}
			}
		case agentapi.FieldDuration:
			if f.Max != nil {
				r.Seconds = *f.Max
			}
			for _, v := range f.Values {
				if n, ok := asNumber(v); ok {
					r.Seconds = max(r.Seconds, n)
				}
			}
		}
	}
	for _, in := range c.Inputs {
		switch {
		case in.Role == agentapi.RoleRef && in.Media == "image":
			r.Refs = max(r.Refs, in.Max)
		case in.Role == agentapi.RoleSource:
			r.InputSeconds = max(r.InputSeconds, in.MaxSecs)
		}
	}
	if c.Speaking != nil && !tooled(c.Does) {
		r.Chars = c.Speaking.MaxChars
	}
	if r == (agentapi.Reach{}) {
		return nil
	}
	return &r
}

// tooled says a model with these abilities works only on a file.
func tooled(does []string) bool { return !slices.Contains(does, agentapi.DoesCreate) }

func asNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

// pricedAt is the value of a field a price was taken at: what at says, else
// the card's default; nil when the provider decides.
func pricedAt(c agentapi.Card, at map[string]any, name string) any {
	if v, ok := at[name]; ok {
		return v
	}
	for _, f := range c.Fields {
		if f.Name == name {
			return f.Default
		}
	}
	return nil
}

// priceFor says what a price at the defaults is of.
func priceFor(c agentapi.Card, at map[string]any) string {
	var parts []string
	say := func(name, format string) {
		if v := pricedAt(c, at, name); v != nil && v != any(agentapi.Auto) {
			parts = append(parts, fmt.Sprintf(format, word(v)))
		}
	}
	if c.Kind == agentapi.KindSpeech && !tooled(c.Does) {
		return fmt.Sprintf("%d characters", speechSample)
	}
	if v, ok := asNumber(pricedAt(c, at, agentapi.FieldDuration)); ok {
		parts = append(parts, number(v)+" s")
	}
	say(agentapi.FieldRes, "%s")
	say(agentapi.FieldEffort, "%s effort")
	for _, in := range []struct{ media, text string }{{"video", "your clip of 5 s"}, {"audio", "your sound of 5 s"}} {
		if n, ok := at[agentapi.RoleSource].(int); ok && n > 0 && slices.ContainsFunc(c.Inputs, func(i agentapi.CardInput) bool {
			return i.Role == agentapi.RoleSource && i.Media == in.media && i.MinSecs <= 5 && (i.MaxSecs == 0 || i.MaxSecs >= 5)
		}) {
			parts = append(parts, in.text)
			break
		}
	}
	return strings.Join(parts, ", ")
}

// perSecond is a video's price over its seconds, 0 where either is not
// known.
func perSecond(c agentapi.Card, e price.Estimate, at map[string]any) float64 {
	if c.Kind != agentapi.KindVideo || tooled(c.Does) || e.Kind == price.Unknown {
		return 0
	}
	secs, ok := asNumber(pricedAt(c, at, agentapi.FieldDuration))
	if !ok || secs <= 0 {
		return 0
	}
	return math.Ceil(estimateOf(e).Shown/secs*1e4) / 1e4
}

// weigh sets the weight of every model that creates: the third its price is
// in among the current ones of its kind, taken at its cheapest open offer so
// it is the same for everybody.
func weigh(views []*view) {
	figure := func(vw *view) (float64, bool) {
		var best *offerView
		for i := range vw.offers {
			if best == nil || cheaper(vw.offers[i].est, best.est) {
				best = &vw.offers[i]
			}
		}
		if best == nil || best.est.Kind == price.Unknown || tooled(vw.card.Does) {
			return 0, false
		}
		if vw.m.Kind == catalog.Video {
			s := perSecond(vw.card, best.est, best.at)
			return s, s > 0
		}
		return estimateOf(best.est).Shown, true
	}
	for _, kind := range []catalog.Kind{catalog.Image, catalog.Video, catalog.Speech} {
		var now []float64
		for _, vw := range views {
			if x, ok := figure(vw); ok && vw.m.Kind == kind && vw.card.Outdated == "" && !vw.card.Deprecated {
				now = append(now, x)
			}
		}
		if len(now) < 3 {
			continue
		}
		slices.Sort(now)
		light, heavy := now[(len(now)-1)/3], now[(2*len(now)-1)/3]
		for _, vw := range views {
			x, ok := figure(vw)
			if !ok || vw.m.Kind != kind {
				continue
			}
			w := agentapi.WeightMedium
			switch {
			case x <= light:
				w = agentapi.WeightLight
			case x > heavy:
				w = agentapi.WeightHeavy
			}
			vw.card.Weight = w
			if vw.gated != nil {
				vw.gated.card.Weight = w
			}
		}
	}
}
