// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/api"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/keys"
	"github.com/asterfield-dev/framy/internal/price"
)

const (
	gptImage   = "openai/gpt-image-2.6-flare"
	veo        = "google/veo-3.1"
	nanoBanana = "google/gemini-nano-banana-2.1"
	wan        = "alibaba/wan-3.0"
	mai        = "microsoft/mai-image-2.6-flash"
	omni       = "google/gemini-omni-1.2-flash"
)

// A run in the vocabulary is the job the composer makes of the same
// choices, one kind of mapping at a time: the same offer, the same
// settings, the same price, job by job, through POST /api/jobs, or POST
// /api/batches for several results.
func TestAQuoteIsTheSitesJob(t *testing.T) {
	type want struct {
		value any
		setBy string
	}
	for _, tc := range []struct {
		name   string
		req    agentapi.RunRequest
		conns  []string
		site   map[string]any
		frames int
		fields map[string]want
		// unused are fields framy sends nothing for.
		unused []string
	}{{
		name:  "fields of their own params",
		req:   agentapi.RunRequest{Model: "veo-3.1", Fields: map[string]any{"aspect": "9:16", "res": "1080p", "duration": 8, "sound": false}},
		conns: []string{catalog.OpenRouter},
		site: map[string]any{"offer": "openrouter:google/veo-3.1", "settings": map[string]any{
			"aspect_ratio": "9:16", "resolution": "1080p", "duration": 8, "generate_audio": false}},
		fields: map[string]want{"aspect": {"9:16", agentapi.SetByYou}, "duration": {8.0, agentapi.SetByYou}},
		unused: []string{"seed"},
	}, {
		name:   "two fields of one size",
		req:    agentapi.RunRequest{Model: gptImage, Pay: agentapi.PayOpenAI, Fields: map[string]any{"aspect": "16:9", "res": "2K"}},
		conns:  []string{catalog.OpenAI},
		site:   map[string]any{"offer": "openai:gpt-image-2.6-flare", "settings": map[string]any{"size": "2048x1152"}},
		fields: map[string]want{"aspect": {"16:9", agentapi.SetByYou}, "res": {"2K", agentapi.SetByYou}, "effort": {"medium", agentapi.SetByDefault}},
	}, {
		name:   "a rung of the effort ladder",
		req:    agentapi.RunRequest{Model: gptImage, Pay: agentapi.PayOpenAI, Fields: map[string]any{"effort": "high", "format": "webp"}},
		conns:  []string{catalog.OpenAI},
		site:   map[string]any{"offer": "openai:gpt-image-2.6-flare", "settings": map[string]any{"quality": "high", "output_format": "webp"}},
		fields: map[string]want{"effort": {"high", agentapi.SetByYou}, "planning": {"high", agentapi.SetByDefault}},
	}, {
		name:   "words to avoid",
		req:    agentapi.RunRequest{Model: veo, Fields: map[string]any{"avoid": "people"}},
		conns:  []string{catalog.OpenRouter},
		site:   map[string]any{"offer": "openrouter:google/veo-3.1", "settings": map[string]any{"negativePrompt": "people"}},
		fields: map[string]want{"avoid": {"people", agentapi.SetByYou}},
	}, {
		name:   "a whole number",
		req:    agentapi.RunRequest{Model: veo, Fields: map[string]any{"seed": 42}},
		conns:  []string{catalog.OpenRouter},
		site:   map[string]any{"offer": "openrouter:google/veo-3.1", "settings": map[string]any{"seed": 42}},
		fields: map[string]want{"seed": {42.0, agentapi.SetByYou}},
	}, {
		name:   "a count one call makes",
		req:    agentapi.RunRequest{Model: gptImage, Pay: agentapi.PayOpenAI, Fields: map[string]any{"count": 3}},
		conns:  []string{catalog.OpenAI},
		site:   map[string]any{"offer": "openai:gpt-image-2.6-flare", "settings": map[string]any{}},
		frames: 3,
		fields: map[string]want{"count": {3.0, agentapi.SetByYou}},
	}, {
		name:   "a count of a job each",
		req:    agentapi.RunRequest{Model: veo, Fields: map[string]any{"count": 2}},
		conns:  []string{catalog.OpenRouter},
		site:   map[string]any{"offer": "openrouter:google/veo-3.1", "settings": map[string]any{}},
		frames: 2,
		fields: map[string]want{"count": {2.0, agentapi.SetByYou}},
	}, {
		name: "the first and last frames",
		req: agentapi.RunRequest{Model: wan, Inputs: []agentapi.Input{
			{Role: agentapi.RoleEnd, File: 12}, {Role: agentapi.RoleStart, File: 11}}},
		conns:  []string{catalog.OpenRouter},
		site:   map[string]any{"offer": "openrouter:alibaba/wan-3.0", "inputs": []int64{11, 12}, "settings": map[string]any{"frame_images": []string{"first_frame", "last_frame"}}},
		fields: map[string]want{"aspect": {"16:9", agentapi.SetByInput}, "fast": {false, agentapi.SetByDefault}},
	}, {
		name:   "the fast mode",
		req:    agentapi.RunRequest{Model: wan, Fields: map[string]any{"fast": true}},
		conns:  []string{catalog.OpenRouter},
		site:   map[string]any{"offer": "openrouter:alibaba/wan-3.0-prime", "settings": map[string]any{}},
		fields: map[string]want{"fast": {true, agentapi.SetByYou}},
	}, {
		name:   "the shape of the picture",
		req:    agentapi.RunRequest{Model: nanoBanana, Pay: agentapi.PayOpenRouter, Inputs: []agentapi.Input{{Role: agentapi.RoleRef, File: 13}}},
		conns:  []string{catalog.OpenRouter},
		site:   map[string]any{"offer": "openrouter:google/gemini-nano-banana-2.1", "inputs": []int64{13}, "settings": map[string]any{}},
		fields: map[string]want{"aspect": {"16:9", agentapi.SetByInput}, "res": {"1K", agentapi.SetByDefault}},
	}, {
		name:   "the free plan",
		req:    agentapi.RunRequest{Model: mai},
		site:   map[string]any{"offer": "openrouter:microsoft/mai-image-2.6-flash", "pay": "free", "settings": map[string]any{}},
		fields: map[string]want{"count": {1.0, agentapi.SetByDefault}},
		unused: []string{"aspect"},
	}} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			for _, p := range tc.conns {
				w.connect(p, keys.Valid)
			}
			w.file(11, "image/png", 1280, 720, 0)
			w.file(12, "image/png", 1280, 720, 0)
			w.file(13, "image/jpeg", 1600, 900, 0)
			tc.req.Prompt = "a red fox in fresh snow"
			pl := w.resolve(tc.req)

			run := tc.site
			run["prompt"] = tc.req.Prompt
			if run["pay"] == nil {
				run["pay"] = "key"
				run["shown_usd"] = 100
			}
			site := w.siteJobs(tc.frames, run)
			sameJobs(t, tc.name, pl, site)

			plan := w.quote(agentapi.QuoteRequest{RunRequest: tc.req}).Plan
			if plan.Refusal != nil || plan.Payer.Offer != site[0].Offer.ID {
				t.Fatalf("plan %+v, the site's offer %s", plan, site[0].Offer.ID)
			}
			if plan.Jobs != len(site) || plan.Count != max(tc.frames, 1) {
				t.Errorf("%d results in %d jobs, the site's %d", plan.Count, plan.Jobs, len(site))
			}
			var parts []price.Estimate
			for _, n := range site {
				parts = append(parts, *n.Estimate)
			}
			if want := estimateOf(price.Sum(parts...)); !site[0].Free && !reflect.DeepEqual(plan.Estimate, want) {
				t.Errorf("estimate %+v, the site's %+v", plan.Estimate, want)
			}
			for name, wf := range tc.fields {
				f, ok := fieldOf(plan, name)
				if !ok || !sameJSON(f.Value, wf.value) || f.SetBy != wf.setBy {
					t.Errorf("%s = %+v (%v), want %v by %s", name, f, ok, wf.value, wf.setBy)
				}
			}
			for name := range tc.req.Fields {
				if slices.Contains(plan.Unused, name) {
					t.Errorf("%s is set and listed unused: %v", name, plan.Unused)
				}
			}
			for _, name := range tc.unused {
				if _, ok := fieldOf(plan, name); ok || !slices.Contains(plan.Unused, name) {
					t.Errorf("%s: fields %+v, unused %v", name, plan.Fields, plan.Unused)
				}
			}
		})
	}
}

func usage(w *world, usedImages, usedVideos int) {
	w.allow.usage.Images.Used, w.allow.usage.Videos.Used = usedImages, usedVideos
	if usedImages >= w.allow.usage.Images.Limit {
		w.allow.usage.Images.FreesAt = time.Date(2026, 12, 2, 14, 20, 0, 0, time.UTC)
	}
}

// auto pays as docs/agents.md, Paying, says.
func TestAutoChoosesThePayer(t *testing.T) {
	run := func(model string, fields map[string]any) agentapi.QuoteRequest {
		return agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: model, Prompt: "a fox", Fields: fields}}
	}
	t.Run("free when the run fits a plan", func(t *testing.T) {
		w := newWorld(t)
		w.connect(catalog.OpenRouter, keys.Valid)
		p := w.quote(run(mai, nil)).Plan
		if p.Payer.Source != agentapi.PayFree || p.Payer.FreeLeft == nil || *p.Payer.FreeLeft != 4 || p.Payer.FreeLimit != 5 ||
			p.Estimate.Label != "free" || !strings.Contains(p.Payer.Why, "4 of 5 free pictures left") {
			t.Errorf("%+v", p)
		}
	})
	t.Run("a key when the slots are fewer than the count", func(t *testing.T) {
		w := newWorld(t)
		usage(w, 3, 0)
		w.connect(catalog.OpenRouter, keys.Valid)
		p := w.quote(run(mai, map[string]any{"count": 3})).Plan
		if p.Payer.Source != agentapi.PayOpenRouter || p.Refusal != nil || p.Jobs != 3 || !strings.Contains(p.Payer.Why, "no slot left") {
			t.Errorf("%+v", p)
		}
	})
	t.Run("free_limit when no key can pay instead", func(t *testing.T) {
		w := newWorld(t)
		usage(w, 3, 0)
		p := w.quote(run(mai, map[string]any{"count": 3})).Plan
		if p.Payer.Source != agentapi.PayFree || p.Refusal == nil || p.Refusal.Code != codeFreeLimit || !strings.Contains(p.Refusal.Message, "2 free pictures left") {
			t.Errorf("%+v", p)
		}
		usage(w, 5, 0)
		p = w.quote(run(mai, nil)).Plan
		if p.Refusal == nil || p.Refusal.Code != codeFreeLimit || p.Refusal.FreesAt == nil {
			t.Errorf("%+v", p.Refusal)
		}
	})
	t.Run("a key when the run sets what the plan locks", func(t *testing.T) {
		w := newWorld(t)
		w.connect(catalog.OpenRouter, keys.Valid)
		p := w.quote(run(mai, map[string]any{"aspect": "16:9"})).Plan
		if p.Payer.Source != agentapi.PayOpenRouter || !strings.Contains(p.Payer.Why, "does not take this run") {
			t.Errorf("%+v", p.Payer)
		}
	})
	t.Run("an invalid key is skipped", func(t *testing.T) {
		w := newWorld(t)
		w.connect(catalog.OpenAI, keys.Invalid)
		w.connect(catalog.OpenRouter, keys.Valid)
		if p := w.quote(run(gptImage, nil)).Plan; p.Payer.Source != agentapi.PayOpenRouter || p.Payer.Last4 != "xope" {
			t.Errorf("%+v", p.Payer)
		}
	})
	for _, status := range []keys.Status{keys.NoCredits, keys.NeedsBilling, keys.NeedsVerification} {
		t.Run("a key marked "+string(status)+" comes after a healthy one", func(t *testing.T) {
			w := newWorld(t)
			w.connect(catalog.OpenAI, status)
			w.connect(catalog.OpenRouter, keys.Valid)
			if p := w.quote(run(gptImage, nil)).Plan; p.Payer.Source != agentapi.PayOpenRouter {
				t.Errorf("%+v", p.Payer)
			}
		})
		t.Run("a key marked "+string(status)+" is used when it is the only one", func(t *testing.T) {
			w := newWorld(t)
			w.connect(catalog.OpenAI, status)
			p := w.quote(run(gptImage, nil)).Plan
			if p.Payer.Source != agentapi.PayOpenAI || p.Refusal != nil || !strings.Contains(p.Payer.Why, "marked "+string(status)) {
				t.Errorf("%+v", p)
			}
		})
	}
	t.Run("the cheapest key", func(t *testing.T) {
		w := newWorld(t)
		w.connect(catalog.OpenAI, keys.Valid)
		w.connect(catalog.OpenRouter, keys.Valid)
		req := run(gptImage, map[string]any{"effort": "high"})
		p := w.quote(req).Plan
		req.Pay = agentapi.PayOpenAI
		atOpenAI := w.quote(req).Plan.Estimate
		req.Pay = agentapi.PayOpenRouter
		atOpenRouter := w.quote(req).Plan.Estimate
		want := agentapi.PayOpenAI
		if atOpenRouter.MaxUSD < atOpenAI.MaxUSD {
			want = agentapi.PayOpenRouter
		}
		if p.Payer.Source != want || p.Estimate.MaxUSD > min(atOpenAI.MaxUSD, atOpenRouter.MaxUSD) {
			t.Errorf("%+v at %+v; OpenAI %+v, OpenRouter %+v", p.Payer, p.Estimate, atOpenAI, atOpenRouter)
		}
	})
	t.Run("a field one source has", func(t *testing.T) {
		w := newWorld(t)
		w.connect(catalog.OpenAI, keys.Valid)
		w.connect(catalog.OpenRouter, keys.Valid)
		if p := w.quote(run(gptImage, map[string]any{"planning": "low"})).Plan; p.Payer.Source != agentapi.PayOpenAI {
			t.Errorf("%+v", p.Payer)
		}
	})
	t.Run("no_payer names the sources that could", func(t *testing.T) {
		w := newWorld(t)
		w.connect(catalog.OpenRouter, keys.Valid)
		p := w.quote(run(gptImage, map[string]any{"planning": "low"})).Plan
		if p.Refusal == nil || p.Refusal.Code != agentapi.ErrNoPayer || !slices.Equal(p.Refusal.Sources, []string{agentapi.PayOpenAI}) || p.Payer.Source != agentapi.PayOpenAI {
			t.Errorf("%+v", p)
		}
		w = newWorld(t)
		p = w.quote(run(gptImage, nil)).Plan
		if p.Refusal == nil || p.Refusal.Code != agentapi.ErrNoPayer || len(p.Refusal.Sources) != 2 {
			t.Errorf("%+v", p.Refusal)
		}
	})
}

// At an equal price a maker's own API comes before OpenRouter, and a key
// without a problem before a cheaper one with.
func TestPayersOrder(t *testing.T) {
	at := func(usd float64) price.Estimate { return price.Estimate{Kind: price.Exact, USD: usd, MaxUSD: usd} }
	ok, short := &keys.Connection{Status: keys.Valid}, &keys.Connection{Status: keys.NoCredits}
	got := []*candidate{
		{source: agentapi.PayOpenRouter, conn: ok, est: at(0.04)},
		{source: agentapi.PayOpenAI, conn: short, est: at(0.01)},
		{source: agentapi.PayGemini, conn: ok, est: at(0.04)},
		{source: agentapi.PayOpenAI, conn: ok, est: price.Estimate{Kind: price.Unknown}},
	}
	slices.SortStableFunc(got, byPayer)
	var order []string
	for _, cd := range got {
		order = append(order, cd.source+":"+string(cd.conn.Status))
	}
	if want := []string{"gemini:valid", "openrouter:valid", "openai:valid", "openai:no_credits"}; !slices.Equal(order, want) {
		t.Errorf("%v, want %v", order, want)
	}
}

// A source named is the only one: the site's own refusals when it cannot
// pay.
func TestANamedSource(t *testing.T) {
	w := newWorld(t)
	run := func(model, pay string) agentapi.QuoteRequest {
		return agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: model, Prompt: "a fox", Pay: pay}}
	}
	if p := w.quote(run(gptImage, agentapi.PayOpenAI)).Plan; p.Refusal == nil || p.Refusal.Code != "no_connection" || p.Payer.Source != agentapi.PayOpenAI {
		t.Errorf("%+v", p)
	}
	w.connect(catalog.OpenAI, keys.Invalid)
	if p := w.quote(run(gptImage, agentapi.PayOpenAI)).Plan; p.Refusal == nil || p.Refusal.Code != "connection_invalid" {
		t.Errorf("%+v", p.Refusal)
	}
	if p := w.quote(run(veo, agentapi.PayFree)).Plan; p.Refusal == nil || p.Refusal.Code != "not_free" {
		t.Errorf("%+v", p.Refusal)
	}
	if e := w.refused(run(veo, agentapi.PayGemini), http.StatusUnprocessableEntity, agentapi.ErrBadValue); e.Field != "pay" || len(e.Allowed) == 0 {
		t.Errorf("%+v", e)
	}
	w.refused(run(veo, "stripe"), http.StatusUnprocessableEntity, agentapi.ErrBadValue)
	usage(w, 5, 0)
	if p := w.quote(run(mai, agentapi.PayFree)).Plan; p.Refusal == nil || p.Refusal.Code != codeFreeLimit || p.Refusal.FreesAt == nil {
		t.Errorf("%+v", p.Refusal)
	}
	if p := w.quote(run(mai, agentapi.PayOpenRouter)).Plan; p.Payer.Source != agentapi.PayOpenRouter || p.Refusal == nil || p.Refusal.Code != "no_connection" {
		t.Errorf("%+v", p)
	}
}

// A run that goes on from a video is paid by the provider that made it, on
// the person's key, never free.
func TestAContinuationPaysWhereTheVideoWasMade(t *testing.T) {
	w := newWorld(t)
	w.data.add(7, api.State{ID: 500, Status: jobs.Done, Kind: catalog.Video, Surface: string(jobs.Site),
		Results: []api.Result{{ID: 77, ContentType: "video/mp4", Seconds: 5}}})
	w.data.conts[500] = api.Continuation{ModelID: omni, Provider: catalog.Gemini, ProviderJobID: "int-1", Status: jobs.Done,
		Video: &api.InputAsset{ID: 77, ContentType: "video/mp4", Width: 1280, Height: 720, Seconds: 5}}
	run := func(pay string) agentapi.QuoteRequest {
		return agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Prompt: "the fox jumps", Pay: pay, Continue: &agentapi.Continue{Run: 500}}}
	}
	if p := w.quote(run("")).Plan; p.Model != omni || p.Payer.Source != agentapi.PayGemini || p.Refusal == nil || p.Refusal.Code != "no_connection" {
		t.Errorf("%+v", p)
	}
	w.connect(catalog.OpenRouter, keys.Valid)
	w.connect(catalog.Gemini, keys.Valid)
	p := w.quote(run("")).Plan
	if p.Payer.Source != agentapi.PayGemini || p.Refusal != nil || !strings.Contains(p.Payer.Why, "made it") {
		t.Errorf("%+v", p)
	}
	for _, f := range p.Fields {
		if strings.Contains(f.Name, "previous") {
			t.Errorf("the continuation's own setting is a field: %+v", f)
		}
	}
	for _, pay := range []string{agentapi.PayFree, agentapi.PayOpenRouter} {
		if e := w.refused(run(pay), http.StatusUnprocessableEntity, agentapi.ErrBadValue); e.Field != "pay" || !slices.Equal(e.Allowed, []any{"gemini"}) {
			t.Errorf("%s: %+v", pay, e)
		}
	}
	other := run("")
	other.Model = veo
	w.refused(other, http.StatusUnprocessableEntity, agentapi.ErrBadValue)
	gone := run("")
	gone.Continue.Run = 501
	w.refused(gone, http.StatusUnprocessableEntity, "cannot_continue")
	w.data.add(7, api.State{ID: 502, Status: jobs.Running, Kind: catalog.Video, Surface: string(jobs.Site)})
	w.data.conts[502] = api.Continuation{ModelID: omni, Provider: catalog.Gemini, Status: jobs.Running}
	running := run("")
	running.Continue.Run = 502
	w.refused(running, http.StatusUnprocessableEntity, "cannot_continue")
}

// What the API cannot read is refused, with what to change.
func TestAQuoteRefuses(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	req := func(model string, fields map[string]any) agentapi.QuoteRequest {
		return agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: model, Prompt: "a fox", Fields: fields}}
	}
	if code, body := w.do(http.MethodPost, agentapi.PathPrefix+"quote", req(veo, nil), "X-Person", ""); code != http.StatusUnauthorized || !strings.Contains(string(body), `"sign_in"`) {
		t.Errorf("nobody: %d %s", code, body)
	}
	w.refused(req("no/such-model", nil), http.StatusNotFound, agentapi.ErrUnknownModel)
	w.refused(req("", nil), http.StatusBadRequest, codeBadRequest)
	if e := w.refused(req(veo, map[string]any{"colour": "red"}), http.StatusUnprocessableEntity, agentapi.ErrUnsupportedField); e.Field != "colour" {
		t.Errorf("%+v", e)
	}
	if e := w.refused(req(mai, map[string]any{"background": "transparent"}), http.StatusUnprocessableEntity, agentapi.ErrUnsupportedField); !slices.Contains(e.SupportedBy, gptImage) || slices.Contains(e.SupportedBy, mai) {
		t.Errorf("%+v", e)
	}
	if e := w.refused(req(veo, map[string]any{"background": "transparent"}), http.StatusUnprocessableEntity, agentapi.ErrUnsupportedField); len(e.SupportedBy) != 0 {
		t.Errorf("a video run is told of picture models: %+v", e)
	}
	// Each field takes values of its own JSON type.
	for _, f := range []map[string]any{{"duration": "8"}, {"aspect": 16}, {"sound": "yes"}, {"count": "2"}, {"seed": "42"}, {"avoid": 1}} {
		if e := w.refused(req(veo, f), http.StatusUnprocessableEntity, agentapi.ErrBadValue); e.Field == "" {
			t.Errorf("%v: %+v", f, e)
		}
	}
	if p := w.quote(req("seedance-2.5", map[string]any{"duration": "auto", "aspect": "21:9"})).Plan; p.Refusal != nil {
		t.Errorf("duration auto: %+v", p.Refusal)
	}
	if e := w.refused(req(veo, map[string]any{"duration": 5}), http.StatusUnprocessableEntity, agentapi.ErrBadValue); e.Field != "duration" || len(e.Allowed) != 3 {
		t.Errorf("%+v", e)
	}
	if e := w.refused(req(veo, map[string]any{"count": 5}), http.StatusUnprocessableEntity, agentapi.ErrBadValue); e.Max == nil || *e.Max != 4 {
		t.Errorf("%+v", e)
	}
	w.refused(req(mai, map[string]any{"count": 7}), http.StatusUnprocessableEntity, agentapi.ErrBadValue)
	w.refused(req(veo, map[string]any{"count": 1.5}), http.StatusUnprocessableEntity, agentapi.ErrBadValue)
	kind := req(veo, nil)
	kind.Kind = agentapi.KindImage
	w.refused(kind, http.StatusUnprocessableEntity, agentapi.ErrBadValue)
	if code, body := w.do(http.MethodPost, agentapi.PathPrefix+"quote", `{"model": "veo-3.1", "colour": "red"}`); code != http.StatusBadRequest || !strings.Contains(string(body), "unknown field") {
		t.Errorf("%d %s", code, body)
	}
	notMine := req(nanoBanana, nil)
	notMine.Inputs = []agentapi.Input{{Role: agentapi.RoleRef, File: 404}}
	w.refused(notMine, http.StatusUnprocessableEntity, codeUnknownInput)
	frame := req(wan, nil)
	w.file(21, "video/mp4", 1280, 720, 4)
	frame.Inputs = []agentapi.Input{{Role: agentapi.RoleStart, File: 21}}
	if e := w.refused(frame, http.StatusUnprocessableEntity, catalog.CodeWrongInputs); e.Field != agentapi.RoleStart {
		t.Errorf("%+v", e)
	}
	many := req(gptImage, nil)
	many.Compare = slices.Repeat([]string{veo}, maxCompare+1)
	w.refused(many, http.StatusBadRequest, codeBadRequest)

	// A quote names a file not uploaded yet by what the CLI read of it.
	meta := req(nanoBanana, nil)
	meta.Pay = agentapi.PayOpenRouter
	meta.Inputs = []agentapi.Input{{Role: agentapi.RoleRef, Meta: &agentapi.FileMeta{ContentType: "image/jpeg", Bytes: 200_000, Width: 900, Height: 1600}}}
	if p := w.quote(meta).Plan; p.Refusal != nil || p.Fields[0].Name != "aspect" || p.Fields[0].Value != "9:16" || p.Fields[0].SetBy != agentapi.SetByInput {
		t.Errorf("%+v", p)
	}
	bad := req(nanoBanana, nil)
	bad.Inputs = []agentapi.Input{{Role: agentapi.RoleRef, Meta: &agentapi.FileMeta{ContentType: "image/jpeg", Bytes: -1}}}
	w.refused(bad, http.StatusBadRequest, codeBadRequest)

	off := newWorld(t)
	off.agent.cfg.Jobs = nil
	if code, _ := off.do(http.MethodPost, agentapi.PathPrefix+"quote", req(veo, nil)); code != http.StatusServiceUnavailable {
		t.Errorf("no job path: %d", code)
	}
}

// compare prices the same run on more models; one that cannot take it
// says why in its plan.
func TestAQuoteCompares(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	q := w.quote(agentapi.QuoteRequest{
		RunRequest: agentapi.RunRequest{Model: gptImage, Prompt: "a fox", Fields: map[string]any{"aspect": "16:9"}},
		Compare:    []string{"gemini-nano-banana-2.1", veo, "no/such-model"},
	})
	if q.Plan.Model != gptImage || len(q.Compare) != 3 {
		t.Fatalf("%+v", q)
	}
	if c := q.Compare[0]; c.Model != nanoBanana || c.Refusal != nil || c.Estimate.Kind == "" {
		t.Errorf("%+v", c)
	}
	if c := q.Compare[1]; c.Refusal != nil {
		t.Errorf("a video model prices the same words: %+v", c)
	}
	if c := q.Compare[2]; c.Refusal == nil || c.Refusal.Code != agentapi.ErrUnknownModel || c.Fields == nil {
		t.Errorf("%+v", c)
	}
	b, _ := json.Marshal(q)
	if strings.Contains(string(b), `"fields":null`) || strings.Contains(string(b), `"compare":null`) {
		t.Errorf("null list in %s", b)
	}
	cont := agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Prompt: "on", Continue: &agentapi.Continue{Run: 1}}, Compare: []string{veo}}
	w.refused(cont, http.StatusBadRequest, codeBadRequest)
}

// The jobs of one POST runs, a batch of surface cli, are one run that any
// of its jobs finds; any other job is a run of its own, a site press of
// several models included.
func TestTheRunOfAJob(t *testing.T) {
	w := newWorld(t)
	video := func(id int64) []api.Result { return []api.Result{{ID: id, ContentType: "video/mp4", Seconds: 5}} }
	w.data.add(7, api.State{ID: 600, Status: jobs.Done, Surface: string(jobs.CLI), Batch: "b1", Results: video(70)})
	w.data.add(7, api.State{ID: 601, Status: jobs.Done, Surface: string(jobs.CLI), Batch: "b1", Results: video(71)})
	w.data.add(7, api.State{ID: 602, Status: jobs.Done, Surface: string(jobs.Site), Batch: "b2", Results: video(72)})
	w.data.add(7, api.State{ID: 603, Status: jobs.Done, Surface: string(jobs.Site), Batch: "b2", Results: video(73)})
	w.data.add(8, api.State{ID: 604, Status: jobs.Done, Surface: string(jobs.CLI), Batch: "b3"})
	ids := func(id int64) []int64 {
		states, err := runJobs(t.Context(), w.jobs, 7, id)
		if err != nil {
			return nil
		}
		var out []int64
		for _, st := range states {
			out = append(out, st.ID)
		}
		return out
	}
	for id, want := range map[int64][]int64{600: {600, 601}, 601: {600, 601}, 602: {602}, 603: {603}, 604: nil, 999: nil} {
		if got := ids(id); !slices.Equal(got, want) {
			t.Errorf("job %d: run %v, want %v", id, got, want)
		}
	}
	for _, tc := range []struct {
		c    agentapi.Continue
		job  int64
		code string
	}{
		{agentapi.Continue{Run: 601, Result: 2}, 601, ""},
		{agentapi.Continue{Run: 600, Result: 1}, 600, ""},
		{agentapi.Continue{Run: 600}, 0, "cannot_continue"},
		{agentapi.Continue{Run: 600, Result: 3}, 0, "cannot_continue"},
		{agentapi.Continue{Run: 603}, 603, ""},
		{agentapi.Continue{Run: 604}, 0, "cannot_continue"},
	} {
		job, bad, err := w.agent.continuedJob(t.Context(), 7, tc.c)
		switch {
		case err != nil:
			t.Errorf("%+v: %v", tc.c, err)
		case tc.code == "" && (bad != nil || job != tc.job):
			t.Errorf("%+v: job %d %+v, want %d", tc.c, job, bad, tc.job)
		case tc.code != "" && (bad == nil || bad.body.Code != tc.code):
			t.Errorf("%+v: job %d %+v, want %s", tc.c, job, bad, tc.code)
		}
	}
}

// A request without a kind takes the model's; a kind the model does not
// make is bad_value on kind, naming the one it makes.
func TestTheKindIsTheModels(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	q := w.quote(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: veo, Prompt: "a fox"}})
	if q.Plan.Kind != agentapi.KindVideo || q.Plan.Refusal != nil {
		t.Errorf("%+v", q.Plan)
	}
	same := w.quote(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Kind: agentapi.KindVideo, Model: veo, Prompt: "a fox"}})
	if !reflect.DeepEqual(same.Plan.Estimate, q.Plan.Estimate) || same.Plan.Kind != q.Plan.Kind {
		t.Errorf("%+v, without the kind %+v", same.Plan, q.Plan)
	}
	e := w.refused(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Kind: agentapi.KindImage, Model: veo, Prompt: "a fox"}},
		http.StatusUnprocessableEntity, agentapi.ErrBadValue)
	if e.Field != "kind" || !slices.Equal(e.Allowed, []any{agentapi.KindVideo}) {
		t.Errorf("%+v", e)
	}
}

// A clip named by meta without its seconds has an unknown length: it is
// priced as the shortest clip the model takes, never as no clip, and the
// estimate is a floor that names the input.
func TestAClipOfUnknownLength(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	clip := func(model, role string, seconds float64) agentapi.Plan {
		t.Helper()
		in := []agentapi.Input{{Role: role, Meta: &agentapi.FileMeta{ContentType: "video/webm", Bytes: 4 << 20, Width: 1280, Height: 720, Seconds: seconds}}}
		if role == agentapi.RoleRef {
			in = append([]agentapi.Input{{Role: agentapi.RoleRef, Meta: &agentapi.FileMeta{ContentType: "image/png", Bytes: 1 << 20, Width: 1280, Height: 720}}}, in...)
		}
		return w.quote(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: model, Prompt: "the fox from the clip", Inputs: in}}).Plan
	}
	for _, tc := range []struct {
		model, role string
		least       float64
		at          string
	}{
		{wan, agentapi.RoleRef, 1, "inputs[1]"},
		{"runway/aleph-2", agentapi.RoleSource, 2, "inputs[0]"},
	} {
		unknown, shortest, longer := clip(tc.model, tc.role, 0), clip(tc.model, tc.role, tc.least), clip(tc.model, tc.role, 10)
		e := unknown.Estimate
		if unknown.Refusal != nil || e.Kind != agentapi.EstimateFrom || e.MaxUSD != e.USD || e.USD != shortest.Estimate.USD || e.USD <= 0 {
			t.Errorf("%s: %+v, at the shortest clip %+v", tc.model, e, shortest.Estimate)
		}
		if !strings.Contains(e.Note, tc.at+" has no seconds") || !strings.Contains(e.Note, "exact once the file is uploaded") ||
			!strings.Contains(e.Note, "("+strconv.FormatFloat(tc.least, 'f', -1, 64)+" s)") || !strings.HasPrefix(e.Label, "from ") {
			t.Errorf("%s: %q %q", tc.model, e.Note, e.Label)
		}
		if longer.Estimate.USD <= e.USD || longer.Estimate.Kind == agentapi.EstimateFrom {
			t.Errorf("%s: a 10 s clip %+v, the floor %+v", tc.model, longer.Estimate, e)
		}
	}
}
