// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"bytes"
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
	"github.com/asterfield-dev/framy/internal/free"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/keys"
	"github.com/asterfield-dev/framy/internal/price"
)

const (
	gptImage   = "openai/gpt-image-2.6-flare"
	veo        = "google/veo-3.1"
	nanoBanana = "google/gemini-nano-banana-2.1"
	wan        = "alibaba/wan-3.0"
	mai        = "microsoft/mai-image-2.7-flash"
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
		site:   map[string]any{"offer": "openrouter:microsoft/mai-image-2.7-flash", "pay": "free", "settings": map[string]any{}},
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
		if p.Payer.Source != agentapi.PayOpenRouter || !strings.Contains(p.Payer.Why, "does not take this run: --aspect is locked on the free allowance") {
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
		if p := w.quote(run(gptImage, map[string]any{"res": "2K"})).Plan; p.Payer.Source != agentapi.PayOpenAI {
			t.Errorf("%+v", p.Payer)
		}
	})
	t.Run("no_payer names the sources that could", func(t *testing.T) {
		w := newWorld(t)
		w.connect(catalog.OpenRouter, keys.Valid)
		p := w.quote(run(gptImage, map[string]any{"res": "2K"})).Plan
		if p.Refusal == nil || p.Refusal.Code != agentapi.ErrNoPayer || !slices.Equal(p.Refusal.Sources, []string{agentapi.PayOpenAI, agentapi.PayFal}) || p.Payer.Source != agentapi.PayOpenAI {
			t.Errorf("%+v %+v", p, p.Refusal)
		}
		w = newWorld(t)
		p = w.quote(run(gptImage, nil)).Plan
		if p.Refusal == nil || p.Refusal.Code != agentapi.ErrNoPayer || !slices.Equal(p.Refusal.Sources, []string{agentapi.PayOpenAI, agentapi.PayOpenRouter, agentapi.PayFal}) {
			t.Errorf("%+v", p.Refusal)
		}
	})
	t.Run("planning goes through OpenRouter as well", func(t *testing.T) {
		w := newWorld(t)
		w.connect(catalog.OpenRouter, keys.Valid)
		if p := w.quote(run(gptImage, map[string]any{"planning": "low"})).Plan; p.Payer.Source != agentapi.PayOpenRouter || p.Refusal != nil {
			t.Errorf("%+v", p)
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

// SpaceXSI is a source as the other makers' APIs are: named by its code,
// refused without its key, and priced at its own offer.
func TestSpaceXSIIsASource(t *testing.T) {
	const grok = "x-ai/grok-imagine-image-2.0"
	w := newWorld(t)
	run := func(pay string) agentapi.QuoteRequest {
		return agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: grok, Prompt: "a fox", Pay: pay}}
	}
	if p := w.quote(run(agentapi.PayXAI)).Plan; p.Payer.Source != agentapi.PayXAI || p.Refusal == nil || p.Refusal.Code != "no_connection" {
		t.Errorf("without a key: %+v", p)
	}
	w.connect(catalog.XAI, keys.Invalid)
	if p := w.quote(run(agentapi.PayXAI)).Plan; p.Refusal == nil || p.Refusal.Code != "connection_invalid" {
		t.Errorf("an invalid key: %+v", p.Refusal)
	}
	w.keys.list = nil
	w.connect(catalog.XAI, keys.Valid)
	p := w.quote(run(agentapi.PayXAI)).Plan
	if p.Payer.Source != agentapi.PayXAI || p.Refusal != nil || p.Payer.Last4 == "" {
		t.Errorf("a key: %+v %+v", p, p.Refusal)
	}
	if p := w.quote(run("")).Plan; p.Payer.Source != agentapi.PayXAI || p.Refusal != nil {
		t.Errorf("auto with only that key: %+v", p.Refusal)
	}
	// A card lists the source, and the price it shows is the quote's.
	var card agentapi.Card
	code, body := w.do("GET", "/api/agent/v1/models/"+grok, nil)
	if code != http.StatusOK || json.Unmarshal(body, &card) != nil {
		t.Fatalf("card: %d %s", code, body)
	}
	var seen []string
	for _, s := range card.Pay {
		seen = append(seen, s.Source)
	}
	if !slices.Contains(seen, agentapi.PayXAI) {
		t.Errorf("the card's sources %v lack %s", seen, agentapi.PayXAI)
	}
}

// Alibaba Token Plan is a source as the other direct providers are: named by
// its code, refused without its key, and priced at its own offer.
func TestAlibabaIsASource(t *testing.T) {
	const model = "qwen/qwen-image-3-pro"
	w := newWorld(t)
	run := func(pay string) agentapi.QuoteRequest {
		return agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: model, Prompt: "a fox", Pay: pay}}
	}
	if p := w.quote(run(agentapi.PayAlibaba)).Plan; p.Payer.Source != agentapi.PayAlibaba || p.Refusal == nil || p.Refusal.Code != "no_connection" {
		t.Errorf("without a key: %+v", p)
	}
	w.connect(catalog.Alibaba, keys.Invalid)
	if p := w.quote(run(agentapi.PayAlibaba)).Plan; p.Refusal == nil || p.Refusal.Code != "connection_invalid" {
		t.Errorf("an invalid key: %+v", p.Refusal)
	}
	w.keys.list = nil
	w.connect(catalog.Alibaba, keys.Valid)
	p := w.quote(run(agentapi.PayAlibaba)).Plan
	if p.Payer.Source != agentapi.PayAlibaba || p.Refusal != nil || p.Payer.Last4 == "" {
		t.Errorf("a key: %+v %+v", p, p.Refusal)
	}
	if p := w.quote(run("")).Plan; p.Payer.Source != agentapi.PayAlibaba || p.Refusal != nil {
		t.Errorf("auto with only that key: %+v", p.Refusal)
	}
	var card agentapi.Card
	code, body := w.do("GET", "/api/agent/v1/models/"+model, nil)
	if code != http.StatusOK || json.Unmarshal(body, &card) != nil {
		t.Fatalf("card: %d %s", code, body)
	}
	var seen []string
	for _, s := range card.Pay {
		seen = append(seen, s.Source)
	}
	if !slices.Contains(seen, agentapi.PayAlibaba) {
		t.Errorf("the card's sources %v lack %s", seen, agentapi.PayAlibaba)
	}
}

// ElevenLabs is a source for speech on any key, and for Image & Video (shared
// models like Veo 3.1 and gated-only models like Creatify Aurora) only when the
// key has Pro+ Image & Video permission.
func TestElevenLabsIsASource(t *testing.T) {
	const v4 = "elevenlabs/eleven-v4"
	const aurora2 = "creatify/aurora-2"
	pro := keys.Connection{
		Provider:     catalog.ElevenLabs,
		Status:       keys.Valid,
		Capabilities: &keys.Capabilities{Tier: "pro", ImageVideo: true, IVC: boolp(true)},
	}
	freeKey := keys.Connection{
		Provider:     catalog.ElevenLabs,
		Status:       keys.Valid,
		Capabilities: &keys.Capabilities{Tier: "free", ImageVideo: false, IVC: boolp(false)},
	}

	// Speech works on any valid ElevenLabs key, including Free.
	w := newWorld(t)
	speechReq := func(pay string) agentapi.QuoteRequest {
		return agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{
			Model: v4, Prompt: "The red fox is back.", Pay: pay,
			Fields: map[string]any{"voice": "adam", "stability": 0.5, "similarity": 0.8, "audio_filter": "phone", "seed": 7},
		}}
	}
	if p := w.quote(speechReq(agentapi.PayElevenLabs)).Plan; p.Payer.Source != agentapi.PayElevenLabs || p.Refusal == nil || p.Refusal.Code != "no_connection" {
		t.Errorf("speech without key: %+v", p)
	}
	w.connectWith(freeKey)
	if p := w.quote(speechReq(agentapi.PayElevenLabs)).Plan; p.Payer.Source != agentapi.PayElevenLabs || p.Refusal != nil || p.Estimate.USD <= 0 {
		t.Errorf("speech with free key: %+v", p)
	}

	// On a shared video model (Veo 3.1), auto skips a Free ElevenLabs key, and
	// explicit --pay elevenlabs returns 403 paid_plan_required.
	veoReq := func(pay string) agentapi.QuoteRequest {
		return agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: veo, Prompt: "a fox", Pay: pay}}
	}
	if p := w.quote(veoReq("")).Plan; p.Refusal == nil || p.Refusal.Code != agentapi.ErrNoPayer || slices.Contains(p.Refusal.Sources, agentapi.PayElevenLabs) {
		t.Errorf("veo auto with free elevenlabs: %+v", p)
	}
	if e := w.refused(veoReq(agentapi.PayElevenLabs), http.StatusForbidden, agentapi.ErrPaidPlanRequired); !strings.Contains(e.Message, "Pro") {
		t.Errorf("veo explicit elevenlabs without Pro: %+v", e)
	}
	// Gated-only model returns 403 paid_plan_required without Pro+ Image & Video.
	auroraReq := agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{
		Model: aurora2, Pay: agentapi.PayElevenLabs,
		Inputs: []agentapi.Input{
			{Role: agentapi.RoleRef, Meta: &agentapi.FileMeta{ContentType: "image/png", Bytes: 200_000, Width: 1024, Height: 1024}},
			{Role: agentapi.RoleSource, Meta: &agentapi.FileMeta{ContentType: "audio/mpeg", Bytes: 200_000, Seconds: 10}},
		},
	}}
	if e := w.refused(auroraReq, http.StatusForbidden, agentapi.ErrPaidPlanRequired); !strings.Contains(e.Message, "Pro") {
		t.Errorf("aurora-2 without Pro: %+v", e)
	}
	// With no ElevenLabs key at all, the refusal is no_connection (402).
	keptKeys := w.keys.list
	w.keys.list = nil
	if e := w.refused(auroraReq, http.StatusPaymentRequired, agentapi.ErrNoConnection); !strings.Contains(e.Message, "connect an ElevenLabs key") {
		t.Errorf("aurora-2 with no key: %+v", e)
	}
	if e := w.refused(veoReq(agentapi.PayElevenLabs), http.StatusPaymentRequired, agentapi.ErrNoConnection); !strings.Contains(e.Message, "connect an ElevenLabs key") {
		t.Errorf("veo explicit elevenlabs with no key: %+v", e)
	}
	w.keys.list = keptKeys

	// With a Pro+ key with Image & Video, both Veo 3.1 and Creatify Aurora 2.0 quote.
	w.keys.list = nil
	w.connectWith(pro)
	if p := w.quote(veoReq("")).Plan; p.Payer.Source != agentapi.PayElevenLabs || p.Refusal != nil || p.Estimate.USD <= 0 {
		t.Errorf("veo auto with Pro elevenlabs: %+v", p)
	}
	if p := w.quote(auroraReq).Plan; p.Payer.Source != agentapi.PayElevenLabs || p.Refusal != nil || p.Estimate.USD <= 0 {
		t.Errorf("aurora-2 with Pro elevenlabs: %+v", p)
	}
	// Passing audio as --ref instead of --source is refused.
	badRef := auroraReq
	badRef.Inputs = []agentapi.Input{
		{Role: agentapi.RoleRef, Meta: &agentapi.FileMeta{ContentType: "image/png", Bytes: 200_000, Width: 1024, Height: 1024}},
		{Role: agentapi.RoleRef, Meta: &agentapi.FileMeta{ContentType: "audio/mpeg", Bytes: 200_000, Seconds: 10}},
	}
	w.refused(badRef, http.StatusUnprocessableEntity, agentapi.ErrWrongInputs)
}

// fal.ai is a source as the other direct providers are: named by its code,
// refused without its key, and listed on the card. At an equal price auto
// takes OpenRouter.
func TestFalIsASource(t *testing.T) {
	const model = "qwen/qwen-image-3-pro"
	w := newWorld(t)
	// catalog/fal.yaml describes no offer yet: the model gets one here, a
	// copy of its OpenRouter offer.
	i := slices.IndexFunc(w.store.models, func(m catalog.Model) bool { return m.ID == model })
	if i < 0 {
		t.Fatalf("the fixture lacks %s", model)
	}
	offers := slices.Clone(w.store.models[i].Offers)
	k := slices.IndexFunc(offers, func(of catalog.Offer) bool { return of.Provider == catalog.OpenRouter })
	if k < 0 {
		t.Fatalf("%s has no OpenRouter offer", model)
	}
	w.store.models = slices.Clone(w.store.models)
	of := offers[k]
	of.Provider, of.ID = catalog.Fal, catalog.OfferID(catalog.Fal, "fal-ai/qwen-image")
	w.store.models[i].Offers = append(offers, of)
	w.agent.cfg.Store = &fakeStore{models: w.store.models, synced: time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC), typical: map[string]int{}}
	w.agent.cache.current = nil

	run := func(pay string) agentapi.QuoteRequest {
		return agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: model, Prompt: "a fox", Pay: pay}}
	}
	if p := w.quote(run(agentapi.PayFal)).Plan; p.Payer.Source != agentapi.PayFal || p.Refusal == nil || p.Refusal.Code != "no_connection" {
		t.Errorf("without a key: %+v %+v", p.Payer, p.Refusal)
	}
	w.connect(catalog.Fal, keys.Valid)
	if p := w.quote(run(agentapi.PayFal)).Plan; p.Payer.Source != agentapi.PayFal || p.Refusal != nil || p.Payer.Last4 == "" {
		t.Errorf("a key: %+v %+v", p.Payer, p.Refusal)
	}
	if p := w.quote(run("")).Plan; p.Payer.Source != agentapi.PayFal || p.Refusal != nil {
		t.Errorf("auto with only that key: %+v %+v", p.Payer, p.Refusal)
	}
	w.connect(catalog.OpenRouter, keys.Valid)
	if p := w.quote(run("")).Plan; p.Payer.Source != agentapi.PayOpenRouter {
		t.Errorf("auto with both keys at one price: %+v", p.Payer)
	}
	var card agentapi.Card
	code, body := w.do("GET", "/api/agent/v1/models/"+model, nil)
	if code != http.StatusOK || json.Unmarshal(body, &card) != nil {
		t.Fatalf("card: %d %s", code, body)
	}
	if !slices.ContainsFunc(card.Pay, func(s agentapi.PaySource) bool { return s.Source == agentapi.PayFal }) {
		t.Errorf("the card's sources %+v lack fal", card.Pay)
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
	w.refused(gone, http.StatusNotFound, codeNotFound)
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
	if e := w.refused(req(nanoBanana, map[string]any{"background": "transparent"}), http.StatusUnprocessableEntity, agentapi.ErrUnsupportedField); !slices.Contains(e.SupportedBy, gptImage) || !slices.Contains(e.SupportedBy, mai) || slices.Contains(e.SupportedBy, nanoBanana) {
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
	// Seedance 2.5's -1 is out of its lengths (catalog/overlay.yaml), so
	// auto is not among its durations.
	if e := w.refused(req("seedance-2.5", map[string]any{"duration": "auto", "aspect": "21:9"}), http.StatusUnprocessableEntity, agentapi.ErrBadValue); e.Field != "duration" {
		t.Errorf("duration auto: %+v", e)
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
	// Another person's file is answered as one that does not exist, byte
	// for byte; so is another person's run to go on from.
	w.fileOf(8, 31, "image/png", 1024, 1024, 0)
	byFile := func(id int64) []byte {
		q := req(nanoBanana, nil)
		q.Inputs = []agentapi.Input{{Role: agentapi.RoleRef, File: id}}
		code, body := w.do(http.MethodPost, agentapi.PathPrefix+"quote", q)
		if code != http.StatusNotFound || !strings.Contains(string(body), `"not_found"`) {
			t.Errorf("file %d: %d %s", id, code, body)
		}
		return body
	}
	if theirs, none := byFile(31), byFile(404); !bytes.Equal(theirs, none) {
		t.Errorf("another person's file %s, no file %s", theirs, none)
	}
	w.data.add(8, api.State{ID: 604, Status: jobs.Done, Kind: catalog.Video, Surface: string(jobs.Site),
		Results: []api.Result{{ID: 78, ContentType: "video/mp4", Seconds: 5}}})
	w.data.conts[604] = api.Continuation{ModelID: omni, Provider: catalog.Gemini, ProviderJobID: "int-8", Status: jobs.Done}
	byRun := func(run int64) []byte {
		q := agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Prompt: "on", Continue: &agentapi.Continue{Run: run}}}
		code, body := w.do(http.MethodPost, agentapi.PathPrefix+"quote", q)
		if code != http.StatusNotFound || !strings.Contains(string(body), `"not_found"`) {
			t.Errorf("run %d: %d %s", run, code, body)
		}
		return body
	}
	if theirs, none := byRun(604), byRun(999); !bytes.Equal(theirs, none) {
		t.Errorf("another person's run %s, no run %s", theirs, none)
	}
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
	w.data.add(7, api.State{ID: 600, Status: jobs.Done, Surface: string(jobs.CLI), Batch: "b1", BatchFrames: []int32{0}, Results: video(70)})
	w.data.add(7, api.State{ID: 601, Status: jobs.Done, Surface: string(jobs.CLI), Batch: "b1", BatchFrames: []int32{1}, Results: video(71)})
	w.data.add(7, api.State{ID: 602, Status: jobs.Done, Surface: string(jobs.Site), Batch: "b2", Results: video(72)})
	w.data.add(7, api.State{ID: 603, Status: jobs.Done, Surface: string(jobs.Site), Batch: "b2", Results: video(73)})
	w.data.add(8, api.State{ID: 604, Status: jobs.Done, Surface: string(jobs.CLI), Batch: "b3"})
	ids := func(id int64) []int64 {
		run, err := runJobs(t.Context(), w.jobs, 7, id)
		if err != nil {
			return nil
		}
		var out []int64
		for _, st := range run.Jobs {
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
		{agentapi.Continue{Run: 604}, 0, codeNotFound},
		// The run's first job deleted: the run keeps its id and its numbers.
		{agentapi.Continue{Run: -600, Result: 2}, 601, ""},
		{agentapi.Continue{Run: -600}, 601, ""},
		{agentapi.Continue{Run: -600, Result: 1}, 0, "cannot_continue"},
	} {
		if tc.c.Run < 0 {
			tc.c.Run = -tc.c.Run
			w.data.remove(tc.c.Run)
		}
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
		if !strings.Contains(e.Note, tc.at+" ("+strconv.FormatFloat(tc.least, 'f', -1, 64)+" s) has no seconds") ||
			!strings.Contains(e.Note, "exact once the file is uploaded") || !strings.HasPrefix(e.Label, "from ") {
			t.Errorf("%s: %q %q", tc.model, e.Note, e.Label)
		}
		if longer.Estimate.USD <= e.USD || longer.Estimate.Kind == agentapi.EstimateFrom {
			t.Errorf("%s: a 10 s clip %+v, the floor %+v", tc.model, longer.Estimate, e)
		}
	}
}

// Clips of unknown length in roles of different floors are each named with
// the length it is priced at.
func TestEachClipOfUnknownLengthHasItsFloor(t *testing.T) {
	m := catalog.Model{Kind: catalog.Video, Traits: catalog.Traits{
		SourceVideo: &catalog.SourceVideo{MinSeconds: 2},
		References:  &catalog.References{Video: 1, VideoClip: &catalog.Clip{MinSeconds: 1}},
	}}
	clip := &agentapi.FileMeta{ContentType: "video/webm", Bytes: 1 << 20}
	x := &asked{inputs: []runInput{
		{in: agentapi.Input{Role: agentapi.RoleSource, Meta: clip}, media: "video", at: 0},
		{in: agentapi.Input{Role: agentapi.RoleRef, Meta: clip}, media: "video", at: 1},
	}}
	e := floorFor(price.Estimate{Kind: price.Exact, USD: 0.5, MaxUSD: 0.5}, x, m)
	if e.Kind != price.From || !strings.HasPrefix(e.Note, "inputs[0] (2 s) and inputs[1] (1 s) have no seconds") {
		t.Errorf("%+v", e)
	}
}

// A value of the wrong type for a field the model does not have is
// unsupported_field, naming the models that have it, never bad_value.
func TestAFieldTheModelLacksIsUnsupportedWhateverItsType(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	for _, v := range []any{3, "high"} {
		q := agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: mai, Prompt: "a fox", Fields: map[string]any{"effort": v}}}
		if e := w.refused(q, http.StatusUnprocessableEntity, agentapi.ErrUnsupportedField); e.Field != "effort" || !slices.Contains(e.SupportedBy, gptImage) {
			t.Errorf("%v: %+v", v, e)
		}
	}
}

// When nothing can pay, the person's keys that could once replaced are
// named, with their status and what to do.
func TestTheKeysPassedOverAreNamed(t *testing.T) {
	run := func(model string, fields map[string]any) agentapi.QuoteRequest {
		return agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: model, Prompt: "a fox", Fields: fields}}
	}
	w := newWorld(t)
	w.connect(catalog.OpenAI, keys.Invalid)
	p := w.quote(run(gptImage, nil)).Plan
	e := p.Refusal
	if e == nil || e.Code != agentapi.ErrNoPayer || !slices.Equal(e.Keys, []agentapi.KeyState{{Source: agentapi.PayOpenAI, Last4: "xope", Status: "invalid"}}) ||
		!strings.Contains(e.Message, "replace your OpenAI key (invalid)") || !strings.Contains(e.Message, "connect OpenRouter") {
		t.Errorf("%+v", e)
	}

	w = newWorld(t)
	usage(w, 5, 0)
	w.connect(catalog.OpenRouter, keys.Invalid)
	e = w.quote(run(mai, nil)).Plan.Refusal
	if e == nil || e.Code != codeFreeLimit || len(e.Keys) != 1 || e.Keys[0].Status != "invalid" ||
		!strings.Contains(e.Message, "replace your OpenRouter key (invalid)") || e.FreesAt == nil {
		t.Errorf("%+v", e)
	}

	w = newWorld(t)
	e = w.quote(run(gptImage, nil)).Plan.Refusal
	if e == nil || e.Code != agentapi.ErrNoPayer || len(e.Keys) != 0 || !strings.HasPrefix(e.Message, "connect a key for") {
		t.Errorf("no keys at all: %+v", e)
	}
}

// pay: free on a run the allowance does not take plans it as it would run
// on a key, its fields and jobs real, priced, and refused with not_free; it
// never looks free.
func TestAFreeRunTheAllowanceDoesNotTake(t *testing.T) {
	w := newWorld(t)
	for _, tc := range []struct {
		model  string
		fields map[string]any
	}{
		{gptImage, nil},
		{"black-forest-labs/flux-3-image-klein", map[string]any{"res": "2K"}},
		{mai, map[string]any{"aspect": "16:9"}},
	} {
		p := w.quote(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: tc.model, Prompt: "a fox", Pay: agentapi.PayFree, Fields: tc.fields}}).Plan
		if p.Refusal == nil || p.Refusal.Code != agentapi.ErrNotFree || p.Payer.Source != agentapi.PayFree ||
			p.Estimate.Label == "free" || p.Estimate.Kind == "" || p.Jobs != 1 || len(p.Fields) == 0 {
			t.Errorf("%s: %+v", tc.model, p)
		}
		if _, hasPlan := free.PlanOf(p.Payer.Offer); !hasPlan && p.Payer.FreeLeft != nil {
			t.Errorf("%s: free_left on an offer of no plan: %+v", tc.model, p.Payer)
		}
		for _, f := range p.Fields {
			if f.SetBy == agentapi.SetByPlan {
				t.Errorf("%s: %+v", tc.model, f)
			}
		}
	}
}

// A card's price and a quote's of the same run say the same: at each
// offer's defaults and at every price per value a card lists.
func TestCardPriceIsQuotePrice(t *testing.T) {
	w := newWorld(t)
	for _, p := range []string{catalog.OpenRouter, catalog.OpenAI, catalog.Gemini, catalog.XAI, catalog.Alibaba} {
		w.connect(p, keys.Valid)
	}
	w.connectWith(keys.Connection{
		Provider:     catalog.ElevenLabs,
		Status:       keys.Valid,
		Capabilities: &keys.Capabilities{Tier: "pro", ImageVideo: true, IVC: boolp(true)},
	})
	c, err := w.agent.cache.get(t.Context(), w.agent.cfg.Store, w.agent.cfg.Vocabulary, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	meta := func(f catalog.RunFile) *agentapi.FileMeta {
		ct := map[string]string{"image": "image/png", "video": "video/mp4", "audio": "audio/mpeg"}[f.Media]
		return &agentapi.FileMeta{ContentType: ct, Bytes: f.Bytes, Width: f.Width, Height: f.Height, Seconds: f.Seconds, FPS: f.FPS}
	}
	compared := 0
	checkView := func(vw *view) {
		prompt := samplePrompt(vw.m.Kind)
		if !takesText(vw.m) {
			prompt = ""
		}
		quote := func(o offerView, fields map[string]any, extra ...catalog.RunFile) agentapi.Estimate {
			fields = withRequired(o.om, fields, nil)
			req := agentapi.RunRequest{Model: vw.m.ID, Prompt: prompt, Pay: o.source, Fields: fields}
			all := catalog.Needed(vw.m, o.of)
			for _, f := range extra {
				if !slices.ContainsFunc(all, func(g catalog.RunFile) bool { return g.Role == f.Role && g.Media == f.Media }) {
					all = append(all, f)
				}
			}
			for _, f := range all {
				req.Inputs = append(req.Inputs, agentapi.Input{Role: f.Role, Meta: meta(f)})
			}
			code, body := w.do(http.MethodPost, agentapi.PathPrefix+"quote", agentapi.QuoteRequest{RunRequest: req})
			var q agentapi.Quote
			if code != http.StatusOK || json.Unmarshal(body, &q) != nil {
				t.Fatalf("%s via %s: %d %s", vw.m.ID, o.source, code, body)
			}
			return q.Plan.Estimate
		}
		same := func(what string, card, got agentapi.Estimate) {
			compared++
			// The card adds a note of its own for a part of a size.
			card.Offer, card.At, card.Note = "", nil, ""
			got.Note = ""
			if !sameJSON(card, got) {
				t.Errorf("%s %s: card %+v, quote %+v", vw.m.ID, what, card, got)
			}
		}
		for _, o := range vw.offers {
			same("via "+o.source, estimateOf(o.est), quote(o, nil))
		}
		for _, cf := range vw.card.Fields {
			for key, e := range cf.Prices {
				i := slices.IndexFunc(vw.offers, func(o offerView) bool { return o.of.ID == e.Offer })
				o := vw.offers[i]
				f, _ := o.om.Field(cf.Name)
				var x any
				values := slices.Clone(cf.Values)
				if cf.Min != nil {
					values = append(values, *cf.Min, *cf.Max)
				}
				for _, v := range values {
					if word(v) == key {
						x = v
					}
				}
				fields := map[string]any{cf.Name: x}
				for other, allowed := range f.Only {
					fields[other] = allowed[0]
				}
				for other, allowed := range f.Needs[word(x)] {
					fields[other] = allowed[0]
				}
				var extra []catalog.RunFile
				if cf.Name == agentapi.FieldInputDetail {
					extra = append(extra, samplePicture)
				}
				same(cf.Name+"="+key, e, quote(o, fields, extra...))
			}
		}
	}
	for _, vw := range c.views {
		checkView(vw)
		if vw.gated != nil {
			checkView(vw.gated)
		}
	}
	if compared < 100 {
		t.Errorf("only %d prices compared", compared)
	}
}
