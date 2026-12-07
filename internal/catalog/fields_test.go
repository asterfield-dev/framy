// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func fixtureSnapshot(t *testing.T) (Snapshot, Vocabulary) {
	t.Helper()
	files := embeddedFiles(t)
	return Build(fixtureUpstream(t), files, fixtureDay), files.Vocabulary
}

// shownOffers calls fn for every offer the picker shows.
func shownOffers(snap Snapshot, fn func(Model, Offer)) {
	for _, m := range snap.Models {
		if !m.Shown() {
			continue
		}
		for _, of := range m.Offers {
			if of.Hidden == "" {
				fn(m, of)
			}
		}
	}
}

// Every parameter of every shown offer is a field, a role, a duplicate the
// vocabulary hides or one it leaves out on purpose: nothing is left over.
func TestTheVocabularyMapsEveryShownOffer(t *testing.T) {
	snap, v := fixtureSnapshot(t)
	if len(v.Fields) < 20 || len(v.Roles) != 4 {
		t.Fatalf("vocabulary = %d fields and %d roles", len(v.Fields), len(v.Roles))
	}
	offers := 0
	shownOffers(snap, func(m Model, of Offer) {
		if m.Kind == Speech {
			// No voice on the agent API yet (#117).
			return
		}
		offers++
		om := v.Map(m, of)
		if len(om.Unmapped) > 0 {
			t.Errorf("%s: unmapped %v", of.ID, om.Unmapped)
		}
		for _, f := range om.Fields {
			vf, _ := v.Field(f.Name)
			if !slices.Contains(vf.Kinds, m.Kind) {
				t.Errorf("%s: field %s is not one of a %s model", of.ID, f.Name, m.Kind)
			}
		}
	})
	if offers < 90 {
		t.Fatalf("only %d shown offers", offers)
	}
	if got, _ := v.Unmapped(snap); len(got) != 0 {
		t.Fatalf("Unmapped = %v", got)
	}
}

// #64 brings Krea's thinking_mode and GPT Image 2.6's complexity through
// OpenRouter as pass-through settings: they map to effort and planning.
func TestThinkingModeAndComplexityPassThrough(t *testing.T) {
	files := embeddedFiles(t)
	o := files.Overlay
	o.Models = maps.Clone(o.Models)
	k3 := o.Models["krea/k3-edit"]
	k3.Effort = &Effort{Parameter: "thinking_mode", Values: []string{"fast", "high"}}
	k3.Passthrough = map[string]Param{"thinking_mode": {Type: Enum, Values: []any{"fast", "high", "ultra"}}}
	o.Models["krea/k3-edit"] = k3
	gpt := o.Models["openai/gpt-image-2.6-flare"]
	gpt.Passthrough = map[string]Param{"complexity": {Type: Enum, Values: []any{"low", "medium", "high"}}}
	o.Models["openai/gpt-image-2.6-flare"] = gpt
	files.Overlay = o
	snap := Build(fixtureUpstream(t), files, fixtureDay)
	v := files.Vocabulary

	m := modelByID(t, snap, "krea/k3-edit")
	om := v.Map(m, m.Offers[0])
	effort, ok := om.Field("effort")
	if !ok || effort.Param != "thinking_mode" || fmt.Sprint(effort.Values) != "[low high max]" || len(om.Unmapped) > 0 {
		t.Fatalf("k3 effort = %+v, unmapped %v", effort, om.Unmapped)
	}
	s, err := v.Settings(m, m.Offers[0], map[string]any{"effort": "low"}, RunFiles{})
	if err != nil || s["thinking_mode"] != "fast" {
		t.Fatalf("effort low = %v, %v", s, err)
	}
	if got := v.FieldsOf(m, m.Offers[0], map[string]any{"thinking_mode": "ultra"})["effort"]; got != "max" {
		t.Fatalf("thinking_mode ultra reads as effort %v", got)
	}

	m = modelByID(t, snap, "openai/gpt-image-2.6-flare")
	for _, of := range m.Offers {
		if of.Provider == ElevenLabs {
			continue
		}
		planning, ok := v.Map(m, of).Field("planning")
		if !ok || planning.Param != "complexity" {
			t.Fatalf("%s planning = %+v", of.ID, planning)
		}
	}
	// A value the field has no word for is named, and the rest still map.
	m = modelByID(t, snap, "krea/k3-edit")
	of := m.Offers[0]
	of.Params = maps.Clone(of.Params)
	of.Params["thinking_mode"] = Param{Type: Enum, Values: []any{"fast", "high", "turbo"}, Passthrough: true}
	om = v.Map(m, of)
	if effort, _ := om.Field("effort"); fmt.Sprint(effort.Values) != "[low high]" || !slices.Equal(om.Unmapped, []string{"thinking_mode=turbo"}) {
		t.Fatalf("effort %v, unmapped %v", effort.Values, om.Unmapped)
	}
}

// withParam is the offer with one parameter set as given.
func withParam(of Offer, name string, p Param) Offer {
	of.Params = maps.Clone(of.Params)
	of.Params[name] = p
	return of
}

func TestWordsOfValues(t *testing.T) {
	snap, v := fixtureSnapshot(t)

	// Grok Imagine Image 2.0 has no effort in the overlay: its quality is
	// effort because its values lie on the ladder, auto among them.
	grok := modelByID(t, snap, "x-ai/grok-imagine-image-2.0")
	of := withParam(grok.Offers[0], "quality", Param{Type: Enum, Values: []any{"low", "auto", "medium"}})
	om := v.Map(grok, of)
	if f, _ := om.Field("effort"); fmt.Sprint(f.Values) != "[low medium auto]" || len(om.Unmapped) > 0 {
		t.Fatalf("grok effort %v, unmapped %v", f.Values, om.Unmapped)
	}
	// A quality of other words is no effort, and the sync names it.
	of = withParam(grok.Offers[0], "quality", Param{Type: Enum, Values: []any{"standard", "hd"}})
	om = v.Map(grok, of)
	if _, ok := om.Field("effort"); ok || !slices.Equal(om.Unmapped, []string{"quality"}) {
		t.Fatalf("quality standard/hd: fields %v, unmapped %v", om.Names(), om.Unmapped)
	}

	// Seedance 2.5's -1 is auto.
	sd := modelByID(t, snap, "bytedance/seedance-2.5")
	dur := sd.Offers[0].Params["duration"]
	dur.Values = append([]any{-1}, dur.Values...)
	of = withParam(sd.Offers[0], "duration", dur)
	om = v.Map(sd, of)
	f, _ := om.Field("duration")
	if fmt.Sprint(f.Values[:3]) != "[auto 4 5]" || f.Default != 5.0 || len(om.Unmapped) > 0 {
		t.Fatalf("seedance duration %v, default %v, unmapped %v", f.Values, f.Default, om.Unmapped)
	}
	for w, want := range map[any]any{"auto": -1, "8": 8.0, 30.0: 30.0} {
		s, err := v.Settings(sd, of, map[string]any{"duration": w}, RunFiles{})
		if err != nil || !sameValue(s["duration"], want) {
			t.Errorf("duration %v = %v, %v", w, s, err)
		}
	}
	if got := v.FieldsOf(sd, of, map[string]any{"duration": -1.0})["duration"]; got != "auto" {
		t.Fatalf("-1 reads as %v", got)
	}

	// Gemini's ultra_high is max.
	nb := modelByID(t, snap, "google/gemini-nano-banana-2.1")
	i := slices.IndexFunc(nb.Offers, func(of Offer) bool { return of.Provider == Gemini })
	om = v.Map(nb, nb.Offers[i])
	if f, _ := om.Field("input_detail"); fmt.Sprint(f.Values) != "[low medium high max]" || f.DefaultFrom != DefaultFromProvider {
		t.Fatalf("input_detail %+v", f)
	}
	s, err := v.Settings(nb, nb.Offers[i], map[string]any{"input_detail": "max", "effort": "high"}, RunFiles{})
	if err != nil || s["media_resolution"] != "ultra_high" || s["thinking_level"] != "high" {
		t.Fatalf("nano banana settings %v, %v", s, err)
	}
}

// sample is a value of each field to try: every value of an enum, both ends
// of a range, both of a boolean.
func sample(f OfferField) []any {
	switch f.Type {
	case Enum, Boolean:
		return f.Values
	case Range, Integer:
		return []any{*f.Min, *f.Max}
	case Text:
		if f.Name == LanguageParam {
			return []any{"en"}
		}
		return []any{"blurry hands"}
	}
	return nil
}

// Every value of every field goes to the offer's own settings and comes back
// as itself, and the settings name only what the offer has.
func TestFieldsGoToSettingsAndBack(t *testing.T) {
	snap, v := fixtureSnapshot(t)
	kinds := map[string]bool{}
	shownOffers(snap, func(m Model, of Offer) {
		if of.Kind == Video && of.Provider == OpenRouter && len(of.Routes) == 1 && of.Routes[0].Upstream == "" {
			// A video's own settings go out once the catalog knows its one
			// upstream, as it does when OpenRouter's answer names one.
			r := of.Routes[0]
			r.Upstream = "upstream"
			of.Routes = []Route{r}
		}
		om := v.Map(m, of)
		for _, f := range om.Fields {
			vf, _ := v.Field(f.Name)
			if vf.FastMode || len(vf.Several) > 0 {
				continue
			}
			for _, w := range sample(f) {
				fields := map[string]any{f.Name: w}
				// A run needs every required field, whichever it tries.
				for _, g := range om.Fields {
					if g.Required && g.Name != f.Name {
						fields[g.Name] = sample(g)[0]
					}
				}
				if len(f.Only) > 0 {
					for other, values := range f.Only {
						fields[other] = values[0]
					}
				}
				s, err := v.Settings(m, of, fields, RunFiles{})
				if err != nil {
					t.Errorf("%s: %s=%v: %v", of.ID, f.Name, w, err)
					continue
				}
				for name := range s {
					if _, ok := offerParams(of)[name]; !ok && !(name == LanguageParam && TakesLanguage(m, of)) {
						t.Errorf("%s: %s=%v sets %s, which the offer does not have", of.ID, f.Name, w, name)
					}
				}
				back := v.FieldsOf(m, of, s)
				if !sameValue(back[f.Name], w) {
					t.Errorf("%s: %s=%v comes back as %v (settings %v)", of.ID, f.Name, w, back[f.Name], s)
				}
				kinds[f.Type+"/"+f.Param] = true
			}
		}
	})
	// Each kind of mapping went round: a value as it is, a word for a
	// number, a part of a size, a boolean, a number for a boolean, text.
	for _, want := range []string{"enum/aspect_ratio", "enum/creativity", "enum/size", "enum/duration", "enum/media_resolution", "boolean/generate_audio", "integer/seed", "text/negativePrompt", "range/upscale_factor", "integer/frame_count", "enum/quality", "enum/thinking_level"} {
		if !kinds[want] {
			t.Errorf("no field went round as %s; got %v", want, slices.Sorted(maps.Keys(kinds)))
		}
	}
}

func fieldError(t *testing.T, err error) *FieldError {
	t.Helper()
	var fe *FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("err = %v, want a FieldError", err)
	}
	return fe
}

func TestSettingsRefuseWhatTheOfferDoesNotTake(t *testing.T) {
	snap, v := fixtureSnapshot(t)
	veo := modelByID(t, snap, "google/veo-3.1")
	gpt := modelByID(t, snap, "openai/gpt-image-2.6-flare")
	direct := gpt.Offers[0]
	if direct.Provider != OpenAI {
		t.Fatalf("offers = %v", offerIDs(gpt))
	}
	for _, tc := range []struct {
		name    string
		m       Model
		of      Offer
		fields  map[string]any
		files   RunFiles
		code    string
		field   string
		allowed string
	}{
		{"a field the model lacks", veo, veo.Offers[0], map[string]any{"format": "png"}, RunFiles{}, CodeUnsupportedField, "format", ""},
		{"no such field", veo, veo.Offers[0], map[string]any{"style": "noir"}, RunFiles{}, CodeUnsupportedField, "style", ""},
		{"an aspect it lacks", veo, veo.Offers[0], map[string]any{"aspect": "5:7"}, RunFiles{}, CodeBadValue, "aspect", "[16:9 9:16]"},
		{"a seed that is not whole", veo, veo.Offers[0], map[string]any{"seed": 1.5}, RunFiles{}, CodeBadValue, "seed", "0..2147483647"},
		{"a negative seed", veo, veo.Offers[0], map[string]any{"seed": -1.0}, RunFiles{}, CodeBadValue, "seed", "0..2147483647"},
		{"sound as text", veo, veo.Offers[0], map[string]any{"sound": "yes"}, RunFiles{}, CodeBadValue, "sound", "[false true]"},
		{"frames of a still", gpt, direct, map[string]any{"gif_frames": 4.0}, RunFiles{}, CodeUnsupportedField, "gif_frames", ""},
		{"a size it does not list", gpt, direct, map[string]any{"aspect": "3:2", "res": "2K"}, RunFiles{}, CodeBadValue, "res", "[1.5K]"},
		{"an end alone", veo, veo.Offers[0], nil, RunFiles{Roles: map[string]int{RoleEnd: 1}}, CodeWrongInputs, RoleEnd, ""},
		{"a count above the most", veo, veo.Offers[0], map[string]any{"count": 5.0}, RunFiles{}, CodeBadValue, "count", "1..4"},
		{"compression of a PNG", gpt, direct, map[string]any{"compression": 80.0}, RunFiles{}, CodeUnsupportedField, "compression", ""},
		{"a transparent JPEG", gpt, direct, map[string]any{"background": "transparent", "format": "jpeg"}, RunFiles{}, CodeBadValue, "background", "[opaque auto]"},
		{"fast before the fast model", modelByID(t, snap, "alibaba/wan-3.0"), modelByID(t, snap, "alibaba/wan-3.0").Offers[0], map[string]any{"fast": true}, RunFiles{}, CodeBadValue, "fast", "[false]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := v.Settings(tc.m, tc.of, tc.fields, tc.files)
			fe := fieldError(t, err)
			allowed := fmt.Sprint(fe.Allowed)
			if fe.Min != nil {
				allowed = valueText(*fe.Min) + ".." + valueText(*fe.Max)
			}
			if fe.Code != tc.code || fe.Field != tc.field || (tc.allowed != "" && allowed != tc.allowed) || strings.ContainsRune(fe.Message, '—') {
				t.Fatalf("error = %+v", fe)
			}
		})
	}
}

// What a value or a field goes only with is met by the value set, else the
// default: a JPEG takes compression, and a transparent background a PNG.
func TestSettingsMeetWhatAValueNeeds(t *testing.T) {
	snap, v := fixtureSnapshot(t)
	gpt := modelByID(t, snap, "openai/gpt-image-2.6-flare")
	direct := gpt.Offers[0]
	for _, fields := range []map[string]any{
		{"compression": 80.0, "format": "jpeg"},
		{"background": "transparent"},
		{"background": "transparent", "format": "webp"},
		{"background": "opaque", "format": "jpeg"},
	} {
		if _, err := v.Settings(gpt, direct, fields, RunFiles{}); err != nil {
			t.Errorf("%v: %v", fields, err)
		}
	}
	f, _ := v.Map(gpt, direct).Field("background")
	if fmt.Sprint(f.Needs) != "map[transparent:map[format:[png webp]]]" {
		t.Fatalf("background needs %v", f.Needs)
	}
}

// A condition on a parameter no field maps cannot be met by a run: the
// field that goes only with it is not mapped, nor the value that needs it,
// and the sync names both.
func TestAConditionOnAnUnmappedParameter(t *testing.T) {
	snap, v := fixtureSnapshot(t)
	gpt := modelByID(t, snap, "openai/gpt-image-2.6-flare")
	of := withParam(gpt.Offers[0], "tint", Param{Type: Enum, Values: []any{"warm", "cold"}})
	c := of.Params["output_compression"]
	c.Only = map[string][]any{"tint": {"warm"}}
	of = withParam(of, "output_compression", c)
	b := of.Params["background"]
	b.Needs = map[string]map[string][]any{"transparent": {"tint": {"cold"}}}
	of = withParam(of, "background", b)
	om := v.Map(gpt, of)
	if _, ok := om.Field("compression"); ok {
		t.Fatal("compression is mapped")
	}
	bg, _ := om.Field("background")
	if fmt.Sprint(bg.Values) != "[opaque auto]" || len(bg.Needs) > 0 {
		t.Fatalf("background %v needs %v", bg.Values, bg.Needs)
	}
	for _, want := range []string{"background=transparent", "output_compression", "tint"} {
		if !slices.Contains(om.Unmapped, want) {
			t.Errorf("%s is not among the unmapped %v", want, om.Unmapped)
		}
	}
}

// A video's own setting on OpenRouter goes under its one upstream's tag:
// while the catalog knows none, no field stands for it.
func TestAnUnsendableSettingIsNoField(t *testing.T) {
	snap, v := fixtureSnapshot(t)
	veo := modelByID(t, snap, "google/veo-3.1")
	var of Offer
	for _, o := range veo.Offers {
		if o.Provider == OpenRouter {
			of = o
		}
	}
	if !of.Params["negativePrompt"].Passthrough {
		t.Fatalf("negativePrompt = %+v", of.Params["negativePrompt"])
	}
	of.Routes = nil
	om := v.Map(veo, of)
	if _, ok := om.Field("avoid"); ok || !slices.Equal(om.Unsendable, []string{"negativePrompt"}) || slices.Contains(om.Unmapped, "negativePrompt") {
		t.Fatalf("without an upstream: fields %v, unsendable %v, unmapped %v", om.Names(), om.Unsendable, om.Unmapped)
	}
	of.Routes = []Route{{Upstream: "google-vertex"}}
	if om := v.Map(veo, of); !slices.Contains(om.Names(), "avoid") || len(om.Unsendable) > 0 {
		t.Fatalf("with an upstream: fields %v, unsendable %v", om.Names(), om.Unsendable)
	}
}

func TestSettingsOfASize(t *testing.T) {
	snap, v := fixtureSnapshot(t)
	gpt := modelByID(t, snap, "openai/gpt-image-2.6-flare")
	of := gpt.Offers[0]
	om := v.Map(gpt, of)
	if got := fmt.Sprint(om.Sizes()); got != "[[1:1 1K] [3:2 1.5K] [2:3 1.5K] [1:1 2K] [16:9 2K] [9:16 2K] [16:9 4K] [9:16 4K]]" {
		t.Fatalf("sizes = %s", got)
	}
	for _, tc := range []struct {
		fields map[string]any
		shape  float64
		want   string
	}{
		{map[string]any{"aspect": "16:9"}, 0, "2048x1152"},
		{map[string]any{"aspect": "1:1"}, 0, "1024x1024"},
		{map[string]any{"aspect": "1:1", "res": "2k"}, 0, "2048x2048"},
		{map[string]any{"res": "4K"}, 0.5, "2160x3840"},
		{map[string]any{"res": "4K"}, 0, "3840x2160"},
		{map[string]any{"res": "1.5K"}, 0.7, "1024x1536"},
	} {
		s, err := v.Settings(gpt, of, tc.fields, RunFiles{Shape: tc.shape})
		if err != nil || s["size"] != tc.want {
			t.Errorf("%v at shape %v: %v, %v; want size %s", tc.fields, tc.shape, s, err, tc.want)
		}
	}
	// No 16:9 at the default 1K: the res nearest it, as the composer's
	// shapes pick one, not the first the offer lists.
	reordered := withParam(of, "size", Param{Type: Enum, Values: []any{"3840x2160", "2048x1152", "1024x1024"}})
	if s, err := v.Settings(gpt, reordered, map[string]any{"aspect": "16:9"}, RunFiles{}); err != nil || s["size"] != "2048x1152" {
		t.Errorf("16:9 of %v: %v, %v", reordered.Params["size"].Values, s, err)
	}
	// Veo's size is a duplicate of its aspect ratio and resolution.
	veo := modelByID(t, snap, "google/veo-3.1")
	om = v.Map(veo, veo.Offers[0])
	if !slices.Equal(om.Hidden, []string{"size"}) || om.Sizes() != nil {
		t.Fatalf("veo hidden %v, sizes %v", om.Hidden, om.Sizes())
	}
	s, err := v.Settings(veo, veo.Offers[0], map[string]any{"aspect": "9:16", "res": "1080p", "duration": "8"}, RunFiles{Roles: map[string]int{RoleStart: 1, RoleEnd: 1}})
	if err != nil || s["aspect_ratio"] != "9:16" || s["resolution"] != "1080p" || s["duration"] != 8.0 || fmt.Sprint(s["frame_images"]) != "[first_frame last_frame]" || s["size"] != nil {
		t.Fatalf("veo settings = %v, %v", s, err)
	}
}

// The card's defaults are the composer's: Defaults, in the vocabulary.
func TestDefaultsAreTheComposers(t *testing.T) {
	snap, v := fixtureSnapshot(t)
	shownOffers(snap, func(m Model, of Offer) {
		om := v.Map(m, of)
		want := v.FieldsOf(m, of, Defaults(of, 0))
		for _, f := range om.Fields {
			vf, _ := v.Field(f.Name)
			if vf.FastMode || len(vf.Several) > 0 || len(f.Only) > 0 {
				continue
			}
			if !sameValue(f.Default, want[f.Name]) {
				t.Errorf("%s: %s defaults to %v, the composer's is %v", of.ID, f.Name, f.Default, want[f.Name])
			}
		}
	})
	gpt := modelByID(t, snap, "openai/gpt-image-2.6-flare")
	om := v.Map(gpt, gpt.Offers[0])
	frames, _ := om.Field("gif_frames")
	aspect, _ := om.Field("aspect")
	if frames.Default != 9.0 || fmt.Sprint(frames.Only) != "map[format:[gif]]" || aspect.Default != "1:1" || aspect.DefaultFrom != DefaultFromInput {
		t.Fatalf("gif_frames %+v, aspect %+v", frames, aspect)
	}
}

func TestFastIsTheFastModel(t *testing.T) {
	snap, v := fixtureSnapshot(t)
	wan := modelByID(t, snap, "alibaba/wan-3.0")
	var orOffer, alibabaOffer Offer
	for _, of := range wan.Offers {
		switch of.Provider {
		case OpenRouter:
			orOffer = of
		case Alibaba:
			alibabaOffer = of
		}
	}
	if orOffer.ID == "" || alibabaOffer.ID == "" {
		t.Fatalf("wan offers = %+v", wan.Offers)
	}
	om := v.Map(wan, orOffer)
	if f, ok := om.Field("fast"); !ok || f.Default != false {
		t.Fatalf("fast = %+v", f)
	}
	if _, err := v.Settings(wan, orOffer, map[string]any{"fast": true}, RunFiles{}); err == nil {
		t.Fatal("fast went without the fast model")
	}
	fm, fo, ok := FastOffer(snap.Models, wan, orOffer)
	if !ok || fm.ID != "alibaba/wan-3.0-prime" || fo.ID != "openrouter:alibaba/wan-3.0-prime" {
		t.Fatalf("fast offer = %s, %s", fm.ID, fo.ID)
	}
	if _, ao, ok := FastOffer(snap.Models, wan, alibabaOffer); !ok || ao.ID != "alibaba:wan3.0-video-prime" {
		t.Fatalf("alibaba fast offer = %s, %v", ao.ID, ok)
	}
	if s, err := v.Settings(fm, fo, map[string]any{"fast": true, "duration": 10.0}, RunFiles{}); err != nil || s["duration"] != 10.0 {
		t.Fatalf("prime settings = %v, %v", s, err)
	}
	if got := v.FieldsOf(fm, fo, nil)["fast"]; got != true {
		t.Fatalf("prime reads fast as %v", got)
	}
	veo := modelByID(t, snap, "google/veo-3.1")
	if _, err := v.Settings(veo, veo.Offers[0], map[string]any{"fast": true}, RunFiles{}); fieldError(t, err).Code != CodeUnsupportedField {
		t.Fatalf("veo fast: %v", err)
	}
}

func TestJobsSplitACount(t *testing.T) {
	snap, _ := fixtureSnapshot(t)
	gpt := modelByID(t, snap, "openai/gpt-image-2.6-flare").Offers[0]
	veo := modelByID(t, snap, "google/veo-3.1").Offers[0]
	for _, tc := range []struct {
		of    Offer
		count int
		want  string
	}{
		{gpt, 1, "[1]"}, {gpt, 10, "[10]"}, {veo, 3, "[1 1 1]"}, {veo, 0, "[]"},
	} {
		if got := fmt.Sprint(Jobs(tc.of, tc.count)); got != tc.want {
			t.Errorf("Jobs(%s, %d) = %s, want %s", tc.of.ID, tc.count, got, tc.want)
		}
	}
}

func TestShortIDs(t *testing.T) {
	snap, _ := fixtureSnapshot(t)
	seen := map[string]string{}
	for _, m := range snap.Models {
		if !m.Shown() {
			continue
		}
		short := ShortIDOf(m)
		if prev, dup := seen[short]; dup {
			t.Errorf("%s and %s share %s", prev, m.ID, short)
		}
		seen[short] = m.ID
	}
	if ShortIDOf(modelByID(t, snap, "google/veo-3.1")) != "veo-3.1" {
		t.Fatal("veo's short id")
	}
	// Saved before short ids were.
	if ShortIDOf(Model{ID: "x-ai/grok-imagine-video"}) != "grok-imagine-video" {
		t.Fatal("derived short id")
	}

	// Two makers with one slug. The build goes on and warns; every model
	// keeps its id.
	older, newer := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	same := func(createdA, createdB time.Time) Upstream {
		return Upstream{Offers: []Offer{
			{ID: "openrouter:a/same", Provider: OpenRouter, ProviderModelID: "a/same", Kind: Image, Name: "A: Same", Routes: []Route{{Provider: "a"}}, Created: createdA},
			{ID: "openrouter:b/same", Provider: OpenRouter, ProviderModelID: "b/same", Kind: Image, Name: "B: Same", Routes: []Route{{Provider: "b"}}, Created: createdB},
		}}
	}
	shorts := func(overlay string, up Upstream) (map[string]string, []string) {
		t.Helper()
		files, err := LoadFiles(fstest.MapFS{"overlay.yaml": {Data: []byte(overlay)}})
		if err != nil {
			t.Fatal(err)
		}
		snap := Build(up, files, time.Now())
		out := map[string]string{}
		for _, m := range snap.Models {
			if !m.Shown() {
				t.Fatalf("%s is not shown", m.ID)
			}
			out[m.ID] = ShortIDOf(m)
		}
		return out, snap.Warnings
	}
	for _, tc := range []struct {
		name, overlay string
		up            Upstream
		a, b, warning string
	}{
		{"the older keeps it", "models: {}\n", same(newer, older), "", "same", "model b/same keeps the short id same, and a/same has none"},
		{"the overlay's wins", "models:\n  a/same: {short_id: same}\n", same(newer, older), "same", "", "model a/same keeps the short id same"},
		{"the overlay names another", "models:\n  b/same: {short_id: same-b}\n", same(older, newer), "same", "same-b", ""},
		{"of one age, none", "models: {}\n", same(older, older), "", "", "share the short id same, so none has it"},
	} {
		got, warnings := shorts(tc.overlay, tc.up)
		if got["a/same"] != tc.a || got["b/same"] != tc.b || (tc.warning == "") != (len(warnings) == 0) ||
			(tc.warning != "" && !strings.Contains(warnings[0], tc.warning)) {
			t.Errorf("%s: short ids %v, warnings %v", tc.name, got, warnings)
		}
	}
	// OpenRouter's created reaches the offers.
	for _, of := range fixtureUpstream(t).Offers {
		if of.Provider == OpenRouter && of.Created.IsZero() {
			t.Fatalf("%s has no created", of.ID)
		}
	}
	for _, bad := range []string{"models:\n  a/x: {short_id: A/B}\n", "models:\n  a/x: {short_id: same}\n  b/y: {short_id: same}\n"} {
		if _, err := LoadFiles(fstest.MapFS{"overlay.yaml": {Data: []byte(bad)}}); err == nil {
			t.Errorf("loaded %q", bad)
		}
	}
}

func TestVocabularyRefusesAnAmbiguousMapping(t *testing.T) {
	const overlay = "models: {}\n"
	for name, fields := range map[string]string{
		"a parameter twice": "fields:\n  - {name: aspect, flag: --aspect, kinds: [image], type: enum, meaning: x, params: [size]}\n  - {name: res, flag: --res, kinds: [image], type: enum, meaning: x, params: [size]}\n",
		"a wrong flag":      "fields:\n  - {name: input_detail, flag: --input_detail, kinds: [image], type: enum, meaning: x, params: [media_resolution]}\n",
		"an unknown key":    "fields:\n  - {name: aspect, flag: --aspect, kinds: [image], type: enum, meaning: x, params: [{param: size, side: aspect}]}\n",
		"an em dash":        "fields:\n  - {name: aspect, flag: --aspect, kinds: [image], type: enum, meaning: \"a — b\", params: [aspect_ratio]}\n",
		"off its values":    "fields:\n  - {name: effort, flag: --effort, kinds: [image], type: enum, values: [low, high], meaning: x, params: [{param: q, values: {ultra: u}}]}\n",
		"left out and used": "fields:\n  - {name: aspect, flag: --aspect, kinds: [image], type: enum, meaning: x, params: [aspect_ratio]}\nunmapped: [{param: aspect_ratio, why: x}]\n",
	} {
		_, err := LoadFiles(fstest.MapFS{"overlay.yaml": {Data: []byte(overlay)}, "fields.yaml": {Data: []byte(fields)}})
		if err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}

func TestSyncLogsAFieldNotMapped(t *testing.T) {
	up := fixtureUpstream(t)
	up.Offers = slices.Clone(up.Offers)
	for i, of := range up.Offers {
		if of.ID == "openrouter:google/veo-3.1" {
			of.Params = maps.Clone(of.Params)
			of.Params["camera_path"] = Param{Type: Enum, Values: []any{"pan", "dolly"}}
			up.Offers[i] = of
		}
	}
	var logged strings.Builder
	s := &Syncer{
		Source: &fakeSource{up: up}, Files: embeddedFiles(t), Store: &fakeStore{},
		Log: slog.New(slog.NewTextHandler(&logged, nil)), Now: func() time.Time { return fixtureDay },
	}
	if err := s.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logged.String(), `msg="catalog field not mapped" detail="openrouter:google/veo-3.1: camera_path"`) {
		t.Fatalf("log:\n%s", logged.String())
	}
}

func TestOverlayMark(t *testing.T) {
	for _, bad := range []string{"models:\n  a/x: {mark: Hugging-Face}\n", "models:\n  a/x: {mark: \"a b\"}\n", "models:\n  a/x: {mark: ../x}\n"} {
		if _, err := LoadFiles(fstest.MapFS{"overlay.yaml": {Data: []byte(bad)}}); err == nil {
			t.Errorf("loaded %q", bad)
		}
	}
	files, err := LoadFiles(fstest.MapFS{"overlay.yaml": {Data: []byte("models:\n  a/x: {mark: huggingface}\n  a/y: {}\n")}})
	if err != nil {
		t.Fatal(err)
	}
	up := Upstream{Offers: []Offer{
		{ID: "openrouter:a/x", Provider: OpenRouter, ProviderModelID: "a/x", Kind: Image, Name: "A: X", Routes: []Route{{Provider: "a"}}},
		{ID: "openrouter:a/y", Provider: OpenRouter, ProviderModelID: "a/y", Kind: Image, Name: "A: Y", Routes: []Route{{Provider: "a"}}},
	}}
	got := map[string]string{}
	for _, m := range Build(up, files, time.Now()).Models {
		got[m.ID] = m.Traits.Mark
	}
	if got["a/x"] != "huggingface" || got["a/y"] != "" {
		t.Errorf("marks = %v", got)
	}
}

// Every mark the overlay names is a file the site bundles.
func TestEveryOverlayMarkHasALogo(t *testing.T) {
	marks := 0
	for id, m := range embeddedFiles(t).Overlay.Models {
		if m.Mark == "" {
			continue
		}
		marks++
		if _, err := os.Stat(filepath.Join("..", "web", "app", "logos", m.Mark+".svg")); err != nil {
			t.Errorf("model %s: mark %s has no file in internal/web/app/logos: %v", id, m.Mark, err)
		}
	}
	if marks == 0 {
		t.Error("no model has a mark, Muse Image should")
	}
}
