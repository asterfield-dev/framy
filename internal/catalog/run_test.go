// SPDX-License-Identifier: Apache-2.0
package catalog

import (
	"fmt"
	"maps"
	"slices"
	"testing"
)

// fakePlan is a free plan as free.Plan has one: settings it fixes, the ones
// it leaves open, and a start frame named as one.
type fakePlan struct {
	fixed      map[string]any
	open       []string
	startFrame bool
}

func (p fakePlan) SettingsFor(inputs int) map[string]any {
	out := maps.Clone(p.fixed)
	if p.startFrame && inputs == 1 {
		out[framesParam] = []string{firstFrame}
	}
	return out
}

func (p fakePlan) Open(name string) bool { return slices.Contains(p.open, name) }

func offerOf(t *testing.T, m Model, provider string) Offer {
	t.Helper()
	for _, of := range m.Offers {
		if of.Provider == provider && of.Hidden == "" {
			return of
		}
	}
	t.Fatalf("%s has no offer at %s: %v", m.ID, provider, offerIDs(m))
	return Offer{}
}

func resolved(r Resolved) map[string]string {
	out := map[string]string{}
	for _, f := range r.Fields {
		out[f.Name] = fmt.Sprintf("%s=%s", valueText(f.Value), f.SetBy)
	}
	return out
}

// Resolve takes a run's steps in the composer's order: the length a
// reference allows, the size of an aspect, framy's defaults, and every
// field read back with where its value came from: Veo's 8 s from a
// reference is the input's, not the default 6 s.
func TestResolveTakesTheComposersSteps(t *testing.T) {
	snap, v := fixtureSnapshot(t)
	veo := modelByID(t, snap, "google/veo-3.1")
	of := offerOf(t, veo, OpenRouter)
	picture := RunFile{Role: RoleRef, Media: "image", Width: 1024, Height: 1024}

	r, err := v.Resolve(snap.Models, veo, of, Run{Files: []RunFile{picture}})
	if err != nil {
		t.Fatal(err)
	}
	got := resolved(r)
	if got["duration"] != "8=input" || r.Count.Duration != 8 || r.Count.Images != 1 || !slices.Equal(r.Jobs, []int{1}) {
		t.Fatalf("Veo from a reference: %v, count %+v, jobs %v", got, r.Count, r.Jobs)
	}
	if _, err := v.Resolve(snap.Models, veo, of, Run{Fields: map[string]any{"duration": 6.0}, Files: []RunFile{picture}}); fieldError(t, err).Code != CodeWrongInputs {
		t.Fatalf("6 s from a reference: %v", err)
	}

	gpt := modelByID(t, snap, "openai/gpt-image-2.6-flare")
	direct := offerOf(t, gpt, OpenAI)
	r, err = v.Resolve(snap.Models, gpt, direct, Run{Fields: map[string]any{"aspect": "16:9", "count": 3.0}})
	if err != nil {
		t.Fatal(err)
	}
	got = resolved(r)
	if got["aspect"] != "16:9=you" || got["res"] != "2K=derived" || got["effort"] != "medium=default" || got["count"] != "3=you" {
		t.Fatalf("GPT Image at 16:9: %v", got)
	}
	if r.Settings["size"] != "2048x1152" || !slices.Equal(r.Jobs, []int{3}) || r.JobSettings(0)["n"] != 3 {
		t.Fatalf("settings %v, jobs %v, job %v", r.Settings, r.Jobs, r.JobSettings(0))
	}
	if r, err := v.Resolve(snap.Models, veo, of, Run{}); err != nil || resolved(r)["duration"] != "6=default" {
		t.Fatalf("Veo from words: %v, %v", err, resolved(r))
	}
	for _, name := range []string{"compression", "gif_frames", "gif_frame_ms"} {
		if !slices.Contains(r.Unused, name) {
			t.Errorf("%s is not among the unused %v", name, r.Unused)
		}
	}
	for _, f := range r.Fields {
		if slices.Contains(r.Unused, f.Name) {
			t.Errorf("%s is resolved and unused", f.Name)
		}
	}
}

// A value framy chose to go with a field the run set is derived, not the
// card's default: GPT Image's 4K comes at 16:9 only, and 16:9 not at the
// default 1K.
func TestResolveSaysWhatIsDerived(t *testing.T) {
	snap, v := fixtureSnapshot(t)
	gpt := modelByID(t, snap, "openai/gpt-image-2.6-flare")
	of := offerOf(t, gpt, OpenAI)
	for _, tc := range []struct {
		fields      map[string]any
		field, want string
	}{
		{map[string]any{"res": "4K"}, "aspect", "16:9=derived"},
		{map[string]any{"res": "1.5K"}, "aspect", "3:2=derived"},
		{map[string]any{"aspect": "16:9"}, "res", "2K=derived"},
		{map[string]any{"res": "2K"}, "aspect", "1:1=default"},
		{map[string]any{"aspect": "1:1"}, "res", "1K=default"},
	} {
		r, err := v.Resolve(snap.Models, gpt, of, Run{Fields: tc.fields})
		if err != nil {
			t.Fatal(err)
		}
		if got := resolved(r)[tc.field]; got != tc.want {
			t.Errorf("%v: %s = %s, want %s", tc.fields, tc.field, got, tc.want)
		}
	}
}

// An agent's GIF goes as the composer's does: the picture size its fields
// name steps down to the largest frame of that shape whose sheet fits the
// frames, so the adapter is never handed a sheet OpenAI would not draw.
func TestResolveAGIFTakesFramesThatFit(t *testing.T) {
	snap, v := fixtureSnapshot(t)
	gpt := modelByID(t, snap, "openai/gpt-image-2.6-flare")
	of := offerOf(t, gpt, OpenAI)
	for _, tc := range []struct {
		fields map[string]any
		want   string
	}{
		{map[string]any{"format": "gif"}, "960x960"},
		{map[string]any{"format": "gif", "aspect": "1:1", "res": "2K"}, "960x960"},
		{map[string]any{"format": "gif", "gif_frames": 16.0}, "720x720"},
		{map[string]any{"format": "gif", "aspect": "16:9"}, "1280x720"},
		{map[string]any{"aspect": "1:1", "res": "2K"}, "2048x2048"},
	} {
		r, err := v.Resolve(snap.Models, gpt, of, Run{Fields: tc.fields})
		if err != nil {
			t.Errorf("%v: %v", tc.fields, err)
			continue
		}
		if got := r.Settings["size"]; got != tc.want || CheckGIF(of, r.Settings) != nil {
			t.Errorf("%v: size %v, want %s (%v)", tc.fields, got, tc.want, CheckGIF(of, r.Settings))
		}
	}
}

// The files of a run go in the order the job takes them, start and end
// first, each in a role and medium the offer takes; a default that follows
// the input takes the first file's shape.
func TestResolveTheFiles(t *testing.T) {
	snap, v := fixtureSnapshot(t)
	veo := modelByID(t, snap, "google/veo-3.1")
	of := offerOf(t, veo, OpenRouter)
	tall := RunFile{Media: "image", Width: 720, Height: 1280}
	start, end := tall, tall
	start.Role, end.Role = RoleStart, RoleEnd
	r, err := v.Resolve(snap.Models, veo, of, Run{Files: []RunFile{end, start}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.Order, []int{1, 0}) || r.Count.Frames != 2 || resolved(r)["aspect"] != "9:16=input" {
		t.Fatalf("order %v, count %+v, fields %v", r.Order, r.Count, resolved(r))
	}
	for _, tc := range []struct {
		name string
		file RunFile
	}{
		{"no such role", RunFile{Role: "mask", Media: "image"}},
		{"a clip as a frame", RunFile{Role: RoleStart, Media: "video"}},
		{"a role the model lacks", RunFile{Role: RoleSource, Media: "video"}},
		{"a medium of ref it lacks", RunFile{Role: RoleRef, Media: "audio"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := v.Resolve(snap.Models, veo, of, Run{Files: []RunFile{tc.file}})
			if fe := fieldError(t, err); fe.Code != CodeWrongInputs || fe.Field != tc.file.Role {
				t.Fatalf("error = %+v", fe)
			}
		})
	}
}

// fast moves the run to the fast model's offer, as one of its fields; a
// free run stays on its plan's model.
func TestResolveFast(t *testing.T) {
	snap, v := fixtureSnapshot(t)
	wan := modelByID(t, snap, "alibaba/wan-3.0")
	of := offerOf(t, wan, OpenRouter)
	r, err := v.Resolve(snap.Models, wan, of, Run{Fields: map[string]any{"fast": true}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Model.ID != "alibaba/wan-3.0-prime" || r.Offer.ModelID != r.Model.ID || resolved(r)["fast"] != "true=you" {
		t.Fatalf("fast ran %s on %s: %v", r.Model.ID, r.Offer.ID, resolved(r))
	}
	r, err = v.Resolve(snap.Models, wan, of, Run{})
	if err != nil || r.Model.ID != wan.ID || resolved(r)["fast"] != "false=default" {
		t.Fatalf("not fast: %v, %v", err, resolved(r))
	}
	_, err = v.Resolve(snap.Models, wan, of, Run{Fields: map[string]any{"fast": true}, Free: fakePlan{}})
	if fe := fieldError(t, err); fe.Code != CodeNotFree || fe.Field != "fast" {
		t.Fatalf("free and fast: %+v", fe)
	}
	_, err = v.Resolve(nil, wan, of, Run{Fields: map[string]any{"fast": true}})
	if fe := fieldError(t, err); fe.Code != CodeUnsupportedField || fe.Field != "fast" {
		t.Fatalf("fast with no fast model: %+v", fe)
	}
	if _, err := v.Settings(wan, of, map[string]any{"fast": true}, RunFiles{}); fieldError(t, err).Code != CodeBadValue {
		t.Fatalf("Settings with fast on: %v", err)
	}
}

// A free run takes its plan's settings and refuses a field the plan locks;
// what the plan leaves out is not sent, and a job makes one result.
func TestResolveAFreeRun(t *testing.T) {
	snap, v := fixtureSnapshot(t)
	heygen := modelByID(t, snap, "heygen/heygen-video-1")
	of := offerOf(t, heygen, OpenRouter)
	plan := fakePlan{fixed: map[string]any{"duration": 5, "resolution": "768p"}, startFrame: true}
	start := RunFile{Role: RoleStart, Media: "image", Width: 1024, Height: 1024}

	r, err := v.Resolve(snap.Models, heygen, of, Run{Files: []RunFile{start}, Free: plan, Fields: map[string]any{"count": 2.0}})
	if err != nil {
		t.Fatal(err)
	}
	got := resolved(r)
	if got["duration"] != "5=free_plan" || got["res"] != "768p=free_plan" || !slices.Equal(r.Jobs, []int{1, 1}) {
		t.Fatalf("free HeyGen: %v, jobs %v", got, r.Jobs)
	}
	if _, set := r.Settings["aspect_ratio"]; set || !slices.Contains(r.Unused, "aspect") {
		t.Fatalf("free settings %v, unused %v", r.Settings, r.Unused)
	}
	for _, tc := range []struct {
		fields  map[string]any
		field   string
		allowed string
	}{
		{map[string]any{"duration": 8.0}, "duration", "[5]"},
		{map[string]any{"aspect": "16:9"}, "aspect", "[]"},
	} {
		_, err := v.Resolve(snap.Models, heygen, of, Run{Fields: tc.fields, Free: plan})
		if fe := fieldError(t, err); fe.Code != CodeNotFree || fe.Field != tc.field || fmt.Sprint(fe.Allowed) != tc.allowed {
			t.Fatalf("%v: %+v", tc.fields, fe)
		}
	}
	if _, err := v.Resolve(snap.Models, heygen, of, Run{Fields: map[string]any{"duration": 5.0}, Free: plan}); err != nil {
		t.Fatalf("the locked value itself: %v", err)
	}
	if _, err := v.Resolve(snap.Models, heygen, of, Run{Continues: "job-1", Free: plan}); fieldError(t, err).Code != CodeCannotContinue {
		t.Fatalf("a free continuation: %v", err)
	}

	// A plan that fixes n fixes the results of a job, never count, the
	// results of the run: count is the default's or the agent's.
	mai := modelByID(t, snap, "microsoft/mai-image-2.6-flash")
	maiOf := offerOf(t, mai, OpenRouter)
	nPlan := fakePlan{fixed: map[string]any{"n": 1}}
	for _, tc := range []struct {
		fields map[string]any
		want   string
	}{
		{nil, "1=default"},
		{map[string]any{"count": 3.0}, "3=you"},
	} {
		r, err := v.Resolve(snap.Models, mai, maiOf, Run{Fields: tc.fields, Free: nPlan})
		if err != nil {
			t.Fatal(err)
		}
		if got := resolved(r)["count"]; got != tc.want {
			t.Errorf("free MAI, %v: count %q, want %q", tc.fields, got, tc.want)
		}
	}
	if got := resolved(r)["count"]; got != "2=you" {
		t.Errorf("free HeyGen: count %q", got)
	}
}

// A continuation goes under the provider's setting, on a model that goes
// on from a video.
func TestResolveAContinuation(t *testing.T) {
	snap, v := fixtureSnapshot(t)
	omni := modelByID(t, snap, "google/gemini-omni-1.2-flash")
	of := offerOf(t, omni, Gemini)
	r, err := v.Resolve(snap.Models, omni, of, Run{Continues: "v1_abc"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Settings["previous_interaction_id"] != "v1_abc" || !r.Count.Continues {
		t.Fatalf("settings %v, count %+v", r.Settings, r.Count)
	}
	veo := modelByID(t, snap, "google/veo-3.1")
	if _, err := v.Resolve(snap.Models, veo, offerOf(t, veo, OpenRouter), Run{Continues: "job-1"}); fieldError(t, err).Code != CodeCannotContinue {
		t.Fatalf("Veo goes on: %v", err)
	}
}

// The site's composer and Resolve fill frames and fit the length the same
// way: they are one function. Veo's pictures stay references, and make an
// 8 s video; a model with frames and no references takes them as frames.
func TestFramesAndLengthOfTheSite(t *testing.T) {
	snap, _ := fixtureSnapshot(t)
	veo := modelByID(t, snap, "google/veo-3.1")
	of := offerOf(t, veo, OpenRouter)
	settings := map[string]any{}
	FillFrames(settings, veo, of, 2)
	c := Count{Images: 2, Frames: frameCount(settings)}
	FitDuration(settings, veo, of, &c)
	if c.Frames != 0 || c.Duration != 8 || secondsOf(settings["duration"]) != 8 {
		t.Fatalf("Veo: settings %v, count %+v", settings, c)
	}
	found := false
	shownOffers(snap, func(m Model, of Offer) {
		in := InputsOf(m, of)
		if found || m.Kind != Video || in.Images == nil || in.Images.Refs > 0 || in.Images.Frames < 2 {
			return
		}
		found = true
		settings := map[string]any{}
		FillFrames(settings, m, of, 2)
		if frameCount(settings) != 2 {
			t.Fatalf("%s: %v", of.ID, settings)
		}
	})
	if !found {
		t.Fatal("no model with two frames and no references")
	}
}
