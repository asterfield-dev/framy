// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"fmt"
	"maps"
	"slices"
)

// Where a resolved field's value came from (ResolvedField.SetBy), in the
// agent API's words (agentapi.SetBy...): DefaultFromFramy, DefaultFromInput
// and DefaultFromProvider are the others.
const (
	SetByYou  = "you"
	SetByPlan = "free_plan"
	// SetByDerived: framy chose the value to go with another field the run
	// set, as the aspect 16:9 of --res 4K, which does not come at 1:1.
	SetByDerived = "derived"
)

// More codes of a run Resolve refuses, as the site's API answers them.
const (
	// CodeNotFree: a free run sets a field its plan locks, or locks to
	// another value.
	CodeNotFree = "not_free"
	// CodeCannotContinue: the model does not go on from a video at this
	// provider, or the run is free.
	CodeCannotContinue = "cannot_continue"
)

// RunFile is one file of a run in the role the run gives it.
type RunFile struct {
	// Role is a role of the vocabulary (ref, start, end, source), Media
	// image, video or audio.
	Role, Media   string
	Width, Height int
	// Seconds is a clip's or a sound's length, Bytes its size, FPS a clip's
	// frames a second; 0 when not known.
	Seconds float64
	Bytes   int64
	FPS     float64
}

// The sample files a price is taken with where a model cannot run without
// files (Needed), and the test of every run a card describes: a 1024x1024
// picture, a 5 s clip at 720p, a 5 s sound.
var (
	SamplePicture = RunFile{Media: "image", Width: 1024, Height: 1024, Bytes: 300_000}
	SampleClip    = RunFile{Media: "video", Width: 1280, Height: 720, Seconds: 5, Bytes: 4_000_000, FPS: 30}
	SampleSound   = RunFile{Media: "audio", Seconds: 5, Bytes: 100_000}
)

// Needed are the fewest files the offer runs with, as samples: the start
// frame of a video model that needs one, else a picture as a reference for
// each the model needs, a clip as the source or a reference, and a sound,
// each clip and sound within the lengths the model takes. Nil for a model
// that needs none.
func Needed(m Model, of Offer) []RunFile {
	in := InputsOf(m, of)
	var out []RunFile
	switch img := in.Images; {
	case img == nil || img.Min == 0:
	case m.Kind == Video && img.Frames > 0:
		f := SamplePicture
		f.Role = RoleStart
		out = append(out, f)
	default:
		for range img.Min {
			f := SamplePicture
			f.Role = RoleRef
			out = append(out, f)
		}
	}
	clips := func(c *ClipInputs, sample RunFile, role string) {
		if c == nil {
			return
		}
		for range c.Min {
			f := sample
			f.Role = role
			if c.Secs != nil {
				f.Seconds = within(f.Seconds, c.Secs.Min, c.Secs.Max)
			}
			out = append(out, f)
		}
	}
	if v := in.Videos; v != nil {
		role := RoleRef
		if v.Role == RoleSource {
			role = RoleSource
		}
		clips(v, SampleClip, role)
	}
	if a := in.Audio; a != nil {
		role := RoleRef
		if a.Role == RoleSource {
			role = RoleSource
		}
		clips(a, SampleSound, role)
	}
	// A model that needs at least one file of any kind it takes (Dubbing: an
	// audio or a video clip) gets a sample sound when no single kind has Min > 0.
	for len(out) < in.FilesMin {
		if a := in.Audio; a != nil {
			f := SampleSound
			f.Role = RoleRef
			if a.Role == RoleSource {
				f.Role = RoleSource
			}
			if a.Secs != nil {
				f.Seconds = within(f.Seconds, a.Secs.Min, a.Secs.Max)
			}
			out = append(out, f)
		} else if v := in.Videos; v != nil {
			f := SampleClip
			f.Role = RoleRef
			if v.Role == RoleSource {
				f.Role = RoleSource
			}
			if v.Secs != nil {
				f.Seconds = within(f.Seconds, v.Secs.Min, v.Secs.Max)
			}
			out = append(out, f)
		} else {
			break
		}
	}
	return out
}

// within brings x into a span of seconds, where 0 is no bound.
func within(x, lo, hi float64) float64 {
	if lo > 0 && x < lo {
		x = lo
	}
	if hi > 0 && x > hi {
		x = hi
	}
	return x
}

// FreePlan is what Resolve keeps of the free allowance's plan of an offer:
// free.Plan has it.
type FreePlan interface {
	// SettingsFor are the settings the plan fixes for a run of that many
	// files.
	SettingsFor(inputs int) map[string]any
	// Open reports whether a run may set the setting to any value.
	Open(name string) bool
}

// Run is a run in the vocabulary's words, as an agent asks for it.
type Run struct {
	// Fields are the fields the run sets, by name; a nil value is not set.
	// fast and count are among them.
	Fields map[string]any
	// Files are the run's files, in the order sent.
	Files []RunFile
	// Continues is the provider's id of the job whose video the run goes on
	// from, "" for none. The caller has checked that the job is the
	// person's, done, and made by this model at this provider, as the
	// site's continuation does.
	Continues string
	// Free is the plan of the offer when the free allowance pays, nil when
	// a key does.
	Free FreePlan
	// OwnVoice: a voice run speaks with a voice the person keeps
	// (RunFiles.OwnVoice).
	OwnVoice bool
}

// ResolvedField is one field of a resolved run, with where its value came
// from: SetByYou; SetByPlan; DefaultFromInput, a default that follows the
// first file's shape or a length the files allow; SetByDerived, a value
// chosen to go with another field the run set; else DefaultFromFramy, the
// offer's default.
type ResolvedField struct {
	Name  string
	Value any
	SetBy string
}

// Resolved is a run as the offer takes it: what a job of it is made with.
type Resolved struct {
	// Model and Offer are what runs: the fast model's where fast is on.
	Model Model
	Offer Offer
	// Settings are the job's settings, as the site's would be for the same
	// run: every default filled, or the free plan's.
	Settings map[string]any
	// Fields are the offer's fields the run has a value for, in the
	// vocabulary's order; Unused are the others, which framy does not send:
	// the provider decides them, or they do not go with the rest.
	Fields []ResolvedField
	Unused []string
	// Order lists Run.Files by index in the order the job takes them: the
	// start frame, the end frame, then the rest as sent.
	Order []int
	// Count is the files as the catalog counts them, with the length the
	// run asks for; Shape the width over the height of the first file in
	// Order that has both, 0 for none.
	Count Count
	Shape float64
	// Jobs are the results of each job the run becomes, in order
	// (JobSettings).
	Jobs []int
}

// JobSettings are the settings of job i of the run: Settings, with n the
// job's results where the offer has n.
func (r Resolved) JobSettings(i int) map[string]any {
	out := maps.Clone(r.Settings)
	if _, ok := r.Offer.Params["n"]; ok && i >= 0 && i < len(r.Jobs) {
		out["n"] = r.Jobs[i]
	}
	return out
}

// Resolve turns a run in the vocabulary's words into the job of the offer
// it goes to, in the order the composer makes a job (internal/api,
// prepare), so a quote, a run and a card describe one run the same way:
//
//  1. fast on a model whose fast mode is another model moves the run to
//     that model's offer at the same provider (FastOffer);
//  2. the files: each role and medium the offer takes, start and end first;
//  3. the fields, in the offer's own settings (Settings);
//  4. a continuation, under the provider's setting (ContinueSetting);
//  5. on the free allowance, the plan's locks, then its settings;
//  6. the frames among the pictures (FillFrames) and the length the files
//     allow (FitDuration);
//  7. the files against the offer's limits (Inputs.Check);
//  8. on a key, framy's default of every setting left out, at the shape of
//     the first file (Fill), and on a GIF a frame size whose sheet fits
//     (FitGIF);
//  9. every field read back with where its value came from (SetBy), and
//     count split into jobs (Jobs; a free job makes one result).
//
// models are the catalog's, for the fast mode. Every refusal is a
// *FieldError: unsupported_field and bad_value as Settings says them,
// wrong_inputs for the files, not_free for a free plan's lock, and
// cannot_continue. What Resolve leaves to the caller is what needs more
// than the catalog: who pays and whether they may (the person's keys, the
// allowance's slots and budget, as Allowance.Check), the job a run
// continues, and the price (price.Of with the settings and the files).
func (v Vocabulary) Resolve(models []Model, m Model, of Offer, run Run) (Resolved, error) {
	fields := map[string]any{}
	for name, x := range run.Fields {
		if x != nil {
			fields[name] = x
		}
	}
	asked := m.ID
	m, of, err := v.fastOf(models, m, of, fields)
	switch {
	case err != nil:
		return Resolved{}, err
	case m.ID != asked && run.Free != nil:
		// The plan is the offer's that was asked for.
		return Resolved{}, &FieldError{Code: CodeNotFree, Field: "fast", Allowed: []any{false}, Message: "the free allowance runs " + asked + " without --fast"}
	}
	out := Resolved{Model: m, Offer: of}
	roles, err := v.files(m, of, run.Files, &out)
	if err != nil {
		return Resolved{}, err
	}
	settings, err := v.Settings(m, of, fields, RunFiles{Roles: roles, Shape: out.Shape, OwnVoice: run.OwnVoice})
	if err != nil {
		return Resolved{}, err
	}
	om := v.Map(m, of)
	if run.Continues != "" {
		setting, ok := ContinueSetting(of.Provider)
		switch {
		case !m.Traits.Continue || !ok:
			return Resolved{}, &FieldError{Code: CodeCannotContinue, Field: "continue", Message: m.ID + " does not continue a video through " + of.Provider}
		case run.Free != nil:
			return Resolved{}, &FieldError{Code: CodeCannotContinue, Field: "continue", Message: "a run that continues a video goes on your own key"}
		}
		settings[setting] = run.Continues
		out.Count.Continues = true
	}
	var fixed map[string]any
	if run.Free != nil {
		fixed = run.Free.SettingsFor(len(run.Files))
		if err := lockedBy(om, settings, fixed, run.Free); err != nil {
			return Resolved{}, err
		}
		for name, x := range fixed {
			if cur, set := settings[name]; !set || cur == nil {
				settings[name] = x
			}
		}
	}
	FillFrames(settings, m, of, out.Count.Images)
	out.Count.Frames = frameCount(settings)
	_, lengthSet := settings[durationParam]
	FitDuration(settings, m, of, &out.Count)
	_, fitted := settings[durationParam]
	fitted = fitted && !lengthSet
	if err := InputsOf(m, of).Check(m.Kind, out.Count); err != nil {
		return Resolved{}, &FieldError{Code: CodeWrongInputs, Message: err.Error()}
	}
	if run.Free == nil {
		Fill(of, settings, out.Shape)
	}
	// A GIF is drawn as one sheet of its frames, so its size is a frame's
	// (GIFValues): the picture size the fields name steps down to the
	// largest frame of its shape whose sheet fits, as in the composer.
	FitGIF(of, settings)
	out.Settings = settings

	count := 1
	values := v.FieldsOf(m, of, settings)
	for _, f := range om.Fields {
		vf, _ := v.Field(f.Name)
		x, has := values[f.Name]
		if len(vf.Several) > 0 {
			x, has = 1.0, true
			if n, ok := numberOf(fields[f.Name]); ok {
				x, count = n, int(n)
			}
		}
		if !has {
			out.Unused = append(out.Unused, f.Name)
			continue
		}
		by := DefaultFromFramy
		_, yours := fields[f.Name]
		switch {
		case yours:
			by = SetByYou
		case fixed != nil && f.Param != "" && fixed[f.Param] != nil && len(vf.Several) == 0:
			// A free plan fixes n, the results of a job, never count, the
			// results of the run: each takes a job and a slot of its own.
			by = SetByPlan
		case f.DefaultFrom == DefaultFromInput && out.Shape > 0:
			by = DefaultFromInput
		case len(vf.Several) > 0 || sameValue(x, f.Default):
		case fitted && f.Param == durationParam:
			// A length the files allow, as Veo's 8 s from a reference.
			by = DefaultFromInput
		default:
			// Not the offer's default: the nearest pair of a size to a part
			// the run set, or a default that follows another setting.
			by = SetByDerived
		}
		out.Fields = append(out.Fields, ResolvedField{Name: f.Name, Value: x, SetBy: by})
	}
	if run.Free != nil {
		out.Jobs = slices.Repeat([]int{1}, count)
	} else {
		out.Jobs = Jobs(of, count)
	}
	return out, nil
}

// fastOf is the model and offer a run goes to: with fast on a model whose
// fast mode is another model, that model's offer at the same provider.
func (v Vocabulary) fastOf(models []Model, m Model, of Offer, fields map[string]any) (Model, Offer, error) {
	i := slices.IndexFunc(v.Fields, func(f VocabField) bool { return f.FastMode })
	if i < 0 || m.Traits.Fast == "" {
		return m, of, nil
	}
	name := v.Fields[i].Name
	x, set := fields[name]
	if !set {
		return m, of, nil
	}
	f, _ := v.Map(m, of).Field(name)
	w, err := f.check(x)
	if err != nil || w != true {
		// Settings refuses it, or takes fast off as the model's own.
		return m, of, err
	}
	fm, fo, ok := FastOffer(models, m, of)
	if !ok {
		return m, of, &FieldError{Code: CodeUnsupportedField, Field: name,
			Message: fmt.Sprintf("%s has no fast mode through %s", m.ID, of.Provider)}
	}
	return fm, fo, nil
}

// files counts a run's files by role and medium, refusing one the offer
// does not take in that role, and puts their order, count and shape in
// out.
func (v Vocabulary) files(m Model, of Offer, files []RunFile, out *Resolved) (map[string]int, error) {
	in := InputsOf(m, of)
	takes := rolesOf(m, of)
	roles := map[string]int{}
	wrong := func(role, msg string) error {
		return &FieldError{Code: CodeWrongInputs, Field: role, Message: msg}
	}
	for _, f := range files {
		i := slices.IndexFunc(v.Roles, func(r VocabRole) bool { return r.Name == f.Role })
		switch {
		case i < 0:
			return nil, wrong(f.Role, f.Role+" is not a role; framy fields lists them")
		case !slices.Contains(v.Roles[i].Media, f.Media):
			return nil, wrong(f.Role, fmt.Sprintf("%s takes %s, not %s", flagOf(f.Role), listWords(anyOf(v.Roles[i].Media)), f.Media))
		case !slices.Contains(takes, f.Role):
			return nil, wrong(f.Role, fmt.Sprintf("%s takes no %s", m.ID, flagOf(f.Role)))
		}
		if f.Role == RoleRef {
			ok := false
			switch f.Media {
			case "image":
				ok = in.Images != nil && in.Images.Refs > 0
			case "video":
				ok = in.Videos != nil && in.Videos.Role == RoleReference
			case "audio":
				ok = in.Audio != nil && in.Audio.Role == RoleReference
			}
			if !ok {
				if f.Media == "audio" && in.Audio != nil && in.Audio.Role == RoleSource {
					return nil, wrong(f.Role, fmt.Sprintf("%s takes audio as --source, not --ref", m.ID))
				}
				return nil, wrong(f.Role, fmt.Sprintf("%s takes no %s as %s", m.ID, f.Media, flagOf(f.Role)))
			}
		}
		if f.Role == RoleSource {
			ok := false
			switch f.Media {
			case "video":
				ok = in.Videos != nil && in.Videos.Role == RoleSource
			case "audio":
				ok = in.Audio != nil && in.Audio.Role == RoleSource
			}
			if !ok {
				if f.Media == "audio" && in.Audio != nil && in.Audio.Role == RoleSource {
					return nil, wrong(f.Role, fmt.Sprintf("%s takes audio as --source, not --ref", m.ID))
				}
				return nil, wrong(f.Role, fmt.Sprintf("%s takes no %s as %s", m.ID, f.Media, flagOf(f.Role)))
			}
		}
		roles[f.Role]++
		c := &out.Count
		switch f.Media {
		case "image":
			c.Images++
		case "video":
			c.Videos++
			c.VideoSecs = append(c.VideoSecs, f.Seconds)
			c.VideoBytes = append(c.VideoBytes, f.Bytes)
		case "audio":
			c.Audio++
			c.AudioSecs = append(c.AudioSecs, f.Seconds)
			c.AudioBytes = append(c.AudioBytes, f.Bytes)
		}
	}
	for _, role := range []string{RoleStart, RoleEnd} {
		for i, f := range files {
			if f.Role == role {
				out.Order = append(out.Order, i)
			}
		}
	}
	for i, f := range files {
		if f.Role != RoleStart && f.Role != RoleEnd {
			out.Order = append(out.Order, i)
		}
	}
	for _, i := range out.Order {
		if f := files[i]; f.Width > 0 && f.Height > 0 {
			out.Shape = float64(f.Width) / float64(f.Height)
			break
		}
	}
	return roles, nil
}

func anyOf(words []string) []any {
	out := make([]any, len(words))
	for i, w := range words {
		out[i] = w
	}
	return out
}

// lockedBy refuses a setting of a free run that its plan does not leave
// open and fixes to another value, or does not fix at all.
func lockedBy(om OfferFields, settings, fixed map[string]any, plan FreePlan) error {
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		x := settings[name]
		if x == nil || plan.Open(name) {
			continue
		}
		field := name
		if name == framesParam {
			field = RoleStart
		} else if i := slices.IndexFunc(om.Fields, func(f OfferField) bool { return f.Param == name }); i >= 0 {
			field = om.Fields[i].Name
		}
		want, ok := fixed[name]
		if !ok {
			return &FieldError{Code: CodeNotFree, Field: field, Message: flagOf(field) + " is locked on the free allowance"}
		}
		if !sameValue(want, x) {
			e := &FieldError{Code: CodeNotFree, Field: field, Message: flagOf(field) + " is locked on the free allowance"}
			if i := slices.IndexFunc(om.Fields, func(f OfferField) bool { return f.Name == field }); i >= 0 && field != RoleStart {
				w, _ := om.Fields[i].word(want)
				e.Allowed = []any{w}
				if f := om.Fields[i]; f.Part != "" {
					if s, ok := pairOf(om.sizes, want); ok {
						e.Allowed = []any{map[string]string{PartAspect: s.aspect, PartRes: s.res}[f.Part]}
					}
				}
				e.Message = fmt.Sprintf("%s is locked to %s on the free allowance", flagOf(field), valueText(e.Allowed[0]))
			}
			return e
		}
	}
	return nil
}

// ContinueSetting is the setting a provider continues a video by: the id
// of the job that made it, at the provider (docs/design.md, Actions on a
// result). Which models take it is the overlay's continue trait.
func ContinueSetting(provider string) (string, bool) {
	s, ok := continueSettings[provider]
	return s, ok
}

// ContinueSettings are the settings of every provider's continuation,
// which framy fills itself.
func ContinueSettings() []string { return slices.Sorted(maps.Values(continueSettings)) }

var continueSettings = map[string]string{
	OpenRouter: "previous_job_id",
	Gemini:     "previous_interaction_id",
}

// FillFrames makes the pictures of a run on a video model that takes no
// reference images its frames, first then last, where the run did not say:
// sent as references they would fail. images is how many pictures the run
// has.
func FillFrames(settings map[string]any, m Model, of Offer, images int) {
	if v, set := settings[framesParam]; m.Kind != Video || images == 0 || (set && v != nil) {
		return
	}
	in := InputsOf(m, of)
	if in.Images == nil || in.Images.Refs > 0 {
		return
	}
	var types []string
	for _, v := range of.Params[framesParam].Values {
		if s, ok := v.(string); ok && len(types) < images {
			types = append(types, s)
		}
	}
	if len(types) > 0 {
		settings[framesParam] = types
	}
}

// durationParam is a video's length in seconds.
const durationParam = "duration"

// FitDuration gives a video from reference images, frames or a source a
// length its model makes those at, where the run sets none: framy's default
// length would be refused, as Veo 3.1 makes a video from references at 8 s
// only. It puts the length the run asks for in c, which Inputs.Check holds
// against the files.
func FitDuration(settings map[string]any, m Model, of Offer, c *Count) {
	if v, set := settings[durationParam]; !set || v == nil {
		if d := InputsOf(m, of).Durations(*c); len(d) > 0 {
			settings[durationParam] = durationValue(of, DefaultDuration(d))
		}
	}
	c.Duration = secondsOf(settings[durationParam])
}

// durationValue is a length as the offer lists it, so a run's settings
// carry the value of its enum.
func durationValue(of Offer, secs float64) any {
	for _, v := range of.Params[durationParam].Values {
		if secondsOf(v) == secs {
			return v
		}
	}
	return secs
}

// secondsOf reads a length from the settings: a JSON number, or an int
// from the catalog. Anything else is 0, no length.
func secondsOf(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	}
	return 0
}

// frameCount is how many frame types the frame_images setting names.
func frameCount(settings map[string]any) int {
	switch list := settings[framesParam].(type) {
	case []string:
		return len(list)
	case []any:
		return len(list)
	}
	return 0
}
