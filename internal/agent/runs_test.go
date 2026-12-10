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
	"github.com/asterfield-dev/framy/internal/metrics"
)

// shownOf is what the plan showed, as the CLI sends it back.
func shownOf(p agentapi.Plan) *agentapi.Shown {
	return &agentapi.Shown{Source: p.Payer.Source, Offer: p.Payer.Offer, Last4: p.Payer.Last4, USD: p.Estimate.Shown}
}

// run posts POST runs with the key.
func (w *world) run(key string, req agentapi.RunRequest) (int, []byte, http.Header) {
	w.t.Helper()
	b, _ := json.Marshal(req)
	code, body := w.do(http.MethodPost, agentapi.PathPrefix+"runs", string(b), "Idempotency-Key", key)
	return code, body, w.lastHeader
}

// started posts POST runs, wanting 202, and returns the run.
func (w *world) started(key string, req agentapi.RunRequest) agentapi.Run {
	w.t.Helper()
	code, body, _ := w.run(key, req)
	if code != http.StatusAccepted {
		w.t.Fatalf("POST runs = %d %s", code, body)
	}
	var out agentapi.Runs
	if err := json.Unmarshal(body, &out); err != nil || len(out.Runs) != 1 {
		w.t.Fatalf("POST runs: %v %s", err, body)
	}
	return out.Runs[0]
}

func (w *world) getRun(id int64) (int, agentapi.Run) {
	w.t.Helper()
	code, body := w.do(http.MethodGet, agentapi.PathPrefix+"runs/"+strconv.FormatInt(id, 10), nil)
	var run agentapi.Run
	_ = json.Unmarshal(body, &run)
	return code, run
}

// A run starts the jobs the site would: the same offer, settings and price
// as POST /api/jobs and POST /api/batches give the queue, as one batch of
// surface cli.
func TestARunIsTheSitesJobs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		req    agentapi.RunRequest
		conns  []string
		site   map[string]any
		frames int
	}{{
		name:  "fields of their own params",
		req:   agentapi.RunRequest{Model: "veo-3.1", Fields: map[string]any{"aspect": "9:16", "duration": 8}},
		conns: []string{catalog.OpenRouter},
		site:  map[string]any{"offer": "openrouter:google/veo-3.1", "settings": map[string]any{"aspect_ratio": "9:16", "duration": 8}},
	}, {
		name:   "a count in one job",
		req:    agentapi.RunRequest{Model: gptImage, Pay: agentapi.PayOpenAI, Fields: map[string]any{"count": 3, "aspect": "16:9", "res": "2K"}},
		conns:  []string{catalog.OpenAI},
		site:   map[string]any{"offer": "openai:gpt-image-2.6-flare", "settings": map[string]any{"size": "2048x1152"}},
		frames: 3,
	}, {
		name:   "a count in several jobs",
		req:    agentapi.RunRequest{Model: veo, Fields: map[string]any{"count": 2}},
		conns:  []string{catalog.OpenRouter},
		site:   map[string]any{"offer": "openrouter:google/veo-3.1", "settings": map[string]any{}},
		frames: 2,
	}, {
		name:  "frames",
		req:   agentapi.RunRequest{Model: wan, Inputs: []agentapi.Input{{Role: agentapi.RoleStart, File: 11}, {Role: agentapi.RoleEnd, File: 12}}},
		conns: []string{catalog.OpenRouter},
		site:  map[string]any{"offer": "openrouter:alibaba/wan-3.0", "inputs": []int64{11, 12}, "settings": map[string]any{"frame_images": []string{"first_frame", "last_frame"}}},
	}, {
		name:   "count",
		req:    agentapi.RunRequest{Model: mai, Fields: map[string]any{"count": 2}},
		conns:  []string{catalog.OpenRouter},
		site:   map[string]any{"offer": "openrouter:microsoft/mai-image-2.7-flash", "settings": map[string]any{}},
		frames: 2,
	}} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			for _, p := range tc.conns {
				w.connect(p, keys.Valid)
			}
			w.file(11, "image/png", 1280, 720, 0)
			w.file(12, "image/png", 1280, 720, 0)
			tc.req.Prompt = "a red fox in fresh snow"
			plan := w.quote(agentapi.QuoteRequest{RunRequest: tc.req}).Plan
			tc.req.Shown = shownOf(plan)
			run := w.started("run-1", tc.req)
			agent := w.queue.batches[len(w.queue.batches)-1]

			req := tc.site
			req["prompt"] = tc.req.Prompt
			if req["pay"] == nil {
				req["pay"], req["shown_usd"] = "key", 100
			}
			site := w.siteJobs(tc.frames, req)
			if len(agent) != len(site) || len(run.Jobs) != len(site) || run.Plan == nil || run.Plan.Jobs != len(site) {
				t.Fatalf("%d jobs (%d in the run), the site's %d", len(agent), len(run.Jobs), len(site))
			}
			for i := range site {
				a, s := agent[i], site[i]
				if a.Offer.ID != s.Offer.ID || !reflect.DeepEqual(norm(a.Settings), norm(s.Settings)) || !reflect.DeepEqual(a.Estimate, s.Estimate) ||
					!slices.Equal(a.Inputs, s.Inputs) || a.Prompt != s.Prompt {
					t.Errorf("job %d:\n%+v\nthe site's\n%+v", i, a, s)
				}
				if a.Surface != jobs.CLI || a.Batch == "" || a.Batch != agent[0].Batch || a.Deliver || a.FX != nil ||
					a.DedupeKey != "agent:7:run-1#"+strconv.Itoa(i) {
					t.Errorf("job %d: surface %s, batch %q, deliver %v, key %q", i, a.Surface, a.Batch, a.Deliver, a.DedupeKey)
				}
			}
			if run.ID != run.Jobs[0].ID || run.Status != agentapi.StatusQueued || run.URL != "https://framy.test/r/"+strconv.FormatInt(run.ID, 10) {
				t.Errorf("%+v", run)
			}
			if run.Request.Model != plan.Model || run.Request.Prompt != tc.req.Prompt || run.Request.Pay != plan.Payer.Source {
				t.Errorf("request %+v", run.Request)
			}
			if n, _ := tc.req.Fields["count"].(int); n > 1 && run.Request.Fields["count"] != float64(n) {
				t.Errorf("count %v", run.Request.Fields)
			}
		})
	}
}

// A repeated request with the same key starts nothing and answers with
// the run it started; a key is needed.
func TestARunStartsOncePerKey(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	req := agentapi.RunRequest{Model: veo, Prompt: "a fox", Fields: map[string]any{"count": 2}}
	req.Shown = shownOf(w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan)
	before := metricValue(t, `framy_agent_runs_total{kind="video",payer="openrouter"}`)
	first := w.started("again", req)
	code, body, hdr := w.run("again", req)
	var again agentapi.Runs
	_ = json.Unmarshal(body, &again)
	if code != http.StatusAccepted || hdr.Get("Idempotent-Replayed") != "true" || len(again.Runs) != 1 || again.Runs[0].ID != first.ID || len(w.queue.batches) != 1 {
		t.Errorf("%d %s, %d batches", code, body, len(w.queue.batches))
	}
	if again.Runs[0].Plan != nil {
		t.Errorf("a replay has a plan: %+v", again.Runs[0].Plan)
	}
	if got := metricValue(t, `framy_agent_runs_total{kind="video",payer="openrouter"}`); got != before+1 {
		t.Errorf("runs counted %v, then %v", before, got)
	}
	if code, body, _ := w.run("", req); code != http.StatusBadRequest || !strings.Contains(string(body), "Idempotency-Key") {
		t.Errorf("no key: %d %s", code, body)
	}
	if code, _, _ := w.run("a key with spaces", req); code != http.StatusBadRequest {
		t.Errorf("a bad key: %d", code)
	}
}

// A key starts one request: the same request again, with what a quote
// showed since, is answered with the run; another request with the key is
// idempotency_key_reused and starts nothing.
func TestAKeyIsOneRequests(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	req := agentapi.RunRequest{Model: veo, Prompt: "a fox"}
	req.Shown = shownOf(w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan)
	first := w.started("one", req)
	again := req
	again.Shown = &agentapi.Shown{Source: req.Shown.Source, Offer: req.Shown.Offer, Last4: req.Shown.Last4, USD: req.Shown.USD + 1}
	if code, body, hdr := w.run("one", again); code != http.StatusAccepted || hdr.Get("Idempotent-Replayed") != "true" || !strings.Contains(string(body), `"id":`+strconv.FormatInt(first.ID, 10)) {
		t.Errorf("the same request, shown again: %d %s", code, body)
	}
	other := req
	other.Prompt = "a hare"
	code, body, _ := w.run("one", other)
	var e agentapi.Error
	if err := json.Unmarshal(body, &e); err != nil || code != http.StatusUnprocessableEntity || e.Code != agentapi.ErrKeyReused ||
		!strings.Contains(e.Message, strconv.FormatInt(first.ID, 10)) || e.Plan != nil {
		t.Errorf("another request: %d %s", code, body)
	}
	if len(w.queue.batches) != 1 {
		t.Errorf("%d batches", len(w.queue.batches))
	}
	if agentapi.ExitCode(agentapi.ErrKeyReused) != agentapi.ExitUsage {
		t.Errorf("exit %d", agentapi.ExitCode(agentapi.ErrKeyReused))
	}
	// A figure below zero is no figure a plan shows.
	neg := req
	neg.Shown = &agentapi.Shown{Source: req.Shown.Source, Offer: req.Shown.Offer, Last4: req.Shown.Last4, USD: -1}
	code, body, _ = w.run("neg", neg)
	if err := json.Unmarshal(body, &e); err != nil || code != http.StatusBadRequest || e.Code != codeBadRequest || e.Field != "shown.usd" {
		t.Errorf("shown.usd -1: %d %s", code, body)
	}
}

// A run on a key with no price to show still needs the payer shown.
func TestAnUnknownPriceStillShowsThePayer(t *testing.T) {
	plan := agentapi.Plan{
		Payer:    agentapi.Payer{Source: agentapi.PayOpenRouter, Offer: "openrouter:google/veo-3.1", Last4: "x7Qk"},
		Estimate: agentapi.Estimate{Kind: agentapi.EstimateUnknown, Label: "price unknown"},
	}
	e := unseenPlan(plan, nil)
	if e == nil || e.status != http.StatusConflict || e.body.Code != agentapi.ErrPayerChanged || e.body.Plan == nil || !strings.Contains(e.body.Message, "key …x7Qk") {
		t.Fatalf("%+v", e)
	}
	shown := &agentapi.Shown{Source: plan.Payer.Source, Offer: plan.Payer.Offer, Last4: plan.Payer.Last4}
	if e := unseenPlan(plan, shown); e != nil {
		t.Errorf("shown: %+v", e.body)
	}
	plan.Estimate = agentapi.Estimate{Kind: agentapi.EstimateExact, USD: 0.4, Shown: 0.4, Label: "$0.40"}
	if e := unseenPlan(plan, nil); e == nil || e.body.Code != codePriceChanged {
		t.Errorf("a known price, nothing shown: %+v", e)
	}
}

// A run keeps its id and its seq when its first job is deleted: the id
// still finds it, a replay of its key still answers with it, and its
// results keep their numbers.
func TestARunOutlivesItsFirstJob(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	req := agentapi.RunRequest{Model: veo, Prompt: "a fox", Fields: map[string]any{"count": 3}}
	req.Shown = shownOf(w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan)
	run := w.started("keep", req)
	ids := []int64{run.Jobs[0].ID, run.Jobs[1].ID, run.Jobs[2].ID}
	finished := time.Date(2026, 12, 1, 12, 3, 0, 0, time.UTC)
	for i, id := range ids[:2] {
		w.data.set(id, func(s *api.State) {
			s.Status, s.FinishedAt = jobs.Done, &finished
			s.Results = []api.Result{{ID: 700 + int64(i), ContentType: "video/mp4", Seconds: 6}}
		})
	}
	_, before := w.getRun(ids[1])
	w.data.remove(ids[0])
	for _, id := range []int64{ids[0], ids[1], ids[2]} {
		code, got := w.getRun(id)
		if code != http.StatusOK || got.ID != ids[0] || len(got.Jobs) != 2 || got.Seq <= before.Seq || len(got.Results) != 1 || got.Results[0].N != 2 {
			t.Errorf("by %d: %d %+v", id, code, got)
		}
	}
	code, body, hdr := w.run("keep", req)
	var again agentapi.Runs
	if err := json.Unmarshal(body, &again); err != nil || code != http.StatusAccepted || hdr.Get("Idempotent-Replayed") != "true" || again.Runs[0].ID != ids[0] {
		t.Errorf("replay: %d %s", code, body)
	}
	for _, id := range ids {
		w.data.remove(id)
	}
	if code, _ := w.getRun(ids[1]); code != http.StatusNotFound {
		t.Errorf("all deleted: %d", code)
	}
	if code, body, _ := w.run("keep", req); code != http.StatusNotFound || !strings.Contains(string(body), "deleted") {
		t.Errorf("replay of a deleted run: %d %s", code, body)
	}
	if len(w.queue.batches) != 1 {
		t.Errorf("%d batches", len(w.queue.batches))
	}
}

func metricValue(t *testing.T, line string) float64 {
	t.Helper()
	var b strings.Builder
	metrics.Write(&b)
	for _, l := range strings.Split(b.String(), "\n") {
		if v, ok := strings.CutPrefix(l, line+" "); ok {
			f, _ := strconv.ParseFloat(v, 64)
			return f
		}
	}
	return 0
}

// A run carries what the agent was shown; another payer or a higher price
// now starts nothing and answers with the new plan.
func TestARunNeedsWhatWasShown(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	req := agentapi.RunRequest{Model: veo, Prompt: "a fox"}
	plan := w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan
	refused := func(key string, shown *agentapi.Shown, code string) agentapi.Error {
		t.Helper()
		r := req
		r.Shown = shown
		got, body, _ := w.run(key, r)
		var e agentapi.Error
		if err := json.Unmarshal(body, &e); err != nil || got != http.StatusConflict || e.Code != code || e.Plan == nil {
			t.Fatalf("%d %s, want 409 %s with the plan", got, body, code)
		}
		return e
	}
	refused("k1", nil, codePriceChanged)
	lower := shownOf(plan)
	lower.USD = plan.Estimate.Shown - 0.5
	if e := refused("k2", lower, codePriceChanged); !reflect.DeepEqual(e.Plan.Estimate, plan.Estimate) {
		t.Errorf("%+v", e.Plan)
	}
	other := shownOf(plan)
	other.Last4 = "zzzz"
	refused("k3", other, agentapi.ErrPayerChanged)
	other = shownOf(plan)
	other.Source, other.Offer = agentapi.PayOpenAI, "openai:microsoft/mai-image-2.7-flash"
	refused("k4", other, agentapi.ErrPayerChanged)
	if len(w.queue.batches) != 0 {
		t.Fatalf("a refused run started %d batches", len(w.queue.batches))
	}
	// Less than a cent lower shows the same label: no change.
	near := shownOf(plan)
	near.USD -= 0.000001
	r := req
	r.Shown = near
	if code, body, _ := w.run("k5", r); code != http.StatusAccepted {
		t.Errorf("%d %s", code, body)
	}
	// A run nobody can pay is refused with the reason, and starts nothing:
	// framy pays for no run.
	w.keys.list = nil
	if e := (func() agentapi.Error {
		code, body, _ := w.run("k7", agentapi.RunRequest{Model: mai, Prompt: "a fox"})
		var e agentapi.Error
		_ = json.Unmarshal(body, &e)
		if code != http.StatusPaymentRequired {
			t.Errorf("%d %s", code, body)
		}
		return e
	})(); e.Code != agentapi.ErrNoPayer {
		t.Errorf("%+v", e)
	}
	// Nor does pay free, which framy had until 10 December 2026.
	if code, body, _ := w.run("k8", agentapi.RunRequest{Model: mai, Prompt: "a fox", Pay: agentapi.PayFreeGone}); code != http.StatusUnprocessableEntity || !strings.Contains(string(body), `"free_gone"`) {
		t.Errorf("pay free: %d %s", code, body)
	}
	if len(w.queue.batches) != 1 {
		t.Errorf("%d batches", len(w.queue.batches))
	}
}

// dearer compares as the label shows the price.
func TestDearerAsTheLabelShows(t *testing.T) {
	at := func(kind string, shown float64) agentapi.Estimate { return agentapi.Estimate{Kind: kind, Shown: shown} }
	for _, tc := range []struct {
		e     agentapi.Estimate
		shown float64
		want  bool
	}{
		{at(agentapi.EstimateExact, 0.04), 0.04, false},
		{at(agentapi.EstimateExact, 0.041), 0.04, true},
		{at(agentapi.EstimateExact, 0.0400001), 0.04, true},
		{at(agentapi.EstimateExact, 0.041), 0.0405, false},
		{at(agentapi.EstimateAbout, 0.03), 0.04, false},
		{at(agentapi.EstimateUpTo, 1.5), 1.2, true},
		{at(agentapi.EstimateUnknown, 9), 0, false},
	} {
		if got := dearer(tc.e, tc.shown); got != tc.want {
			t.Errorf("%+v against %v: %v", tc.e, tc.shown, got)
		}
	}
}

// The run's status sums its jobs' up.
func TestARunsStatus(t *testing.T) {
	st := func(ss ...jobs.Status) []api.State {
		var out []api.State
		for _, s := range ss {
			out = append(out, api.State{Status: s})
		}
		return out
	}
	for want, states := range map[string][]api.State{
		agentapi.StatusQueued:    st(jobs.Queued, jobs.Queued),
		agentapi.StatusRunning:   st(jobs.Queued, jobs.Running),
		agentapi.StatusDone:      st(jobs.Done, jobs.Done),
		agentapi.StatusPartial:   st(jobs.Done, jobs.Failed),
		agentapi.StatusCancelled: st(jobs.Cancelled, jobs.Cancelled),
		agentapi.StatusFailed:    st(jobs.Failed, jobs.Cancelled, jobs.Expired),
	} {
		if got := runStatus(states); got != want {
			t.Errorf("%v: %s, want %s", states, got, want)
		}
	}
	if got := runStatus(st(jobs.Done, jobs.Running)); got != agentapi.StatusRunning {
		t.Errorf("%s", got)
	}
}

// A run's results are numbered across its jobs, its charge is their sum,
// and any of its jobs' ids finds it.
func TestARunAsItGoes(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	req := agentapi.RunRequest{Model: veo, Prompt: "a fox", Fields: map[string]any{"count": 3}, Deliver: true}
	req.Shown = shownOf(w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan)
	run := w.started("view", req)
	if len(run.Jobs) != 3 || !run.Request.Deliver || !w.queue.batches[0][0].Deliver {
		t.Fatalf("%+v", run)
	}
	ids := []int64{run.Jobs[0].ID, run.Jobs[1].ID, run.Jobs[2].ID}
	finished := time.Date(2026, 12, 1, 12, 3, 0, 0, time.UTC)
	// The second job ends first: its result is number 2 now and after, as
	// the frame it was queued for, never 1 while the first is going.
	w.data.set(ids[1], func(s *api.State) {
		s.Status, s.FinishedAt, s.KeyLast4 = jobs.Done, &finished, "x7Qk"
		s.Results = []api.Result{{ID: 502, ContentType: "video/mp4", Seconds: 6}}
	})
	if code, got := w.getRun(ids[2]); code != http.StatusOK || got.ID != ids[0] || got.Status != agentapi.StatusRunning || got.Charge != nil ||
		got.Seq != 4 || len(got.Results) != 1 || got.Results[0].N != 2 {
		t.Errorf("%d %+v", code, got)
	}
	w.data.set(ids[0], func(s *api.State) {
		cost := 3.2
		s.Status, s.ActualUSD, s.FinishedAt, s.KeyLast4 = jobs.Done, &cost, &finished, "x7Qk"
		s.Results = []api.Result{{ID: 501, ContentType: "video/mp4", Seconds: 6}}
	})
	// The person replaces the key: the charge names the one the jobs went
	// with.
	w.keys.list = []keys.Connection{{Provider: catalog.OpenRouter, Last4: "new1", Status: keys.Valid}}
	w.data.set(ids[2], func(s *api.State) {
		s.Status, s.ErrorClass, s.Error, s.FinishedAt = jobs.Failed, jobs.Moderation, "the provider refused the prompt", &finished
	})
	_, got := w.getRun(ids[1])
	if got.Status != agentapi.StatusPartial || len(got.Results) != 2 || got.Results[1].N != 2 || got.Results[1].ID != 502 ||
		got.Results[1].URL != "https://files.test/502" || got.Jobs[1].Results[0].N != 2 || got.Error != nil || got.FinishedAt == nil {
		t.Errorf("%+v", got)
	}
	if got.Jobs[2].Error == nil || got.Jobs[2].Error.Code != "moderation" {
		t.Errorf("%+v", got.Jobs[2])
	}
	// One job failed without a bill: the run cost at least the other two.
	if c := got.Charge; c == nil || c.Kind != agentapi.ChargeAtLeast || c.USD == nil || *c.USD <= 3.2 || c.Source != agentapi.PayOpenRouter ||
		c.Last4 != "x7Qk" || !strings.HasPrefix(c.Label, "at least $") || !strings.Contains(c.Label, "job "+strconv.FormatInt(ids[2], 10)) {
		t.Errorf("charge %+v", got.Charge)
	}
	if c := got.Jobs[2].Charge; c == nil || c.Kind != agentapi.ChargeUnknown || c.Last4 != "" {
		t.Errorf("a job never sent names a key: %+v", c)
	}
	if c := got.Jobs[1].Charge; c == nil || c.Kind != agentapi.ChargeEstimate || c.USD == nil || !strings.Contains(c.Label, "estimate") {
		t.Errorf("job charge %+v", c)
	}

	// GET runs?ids= names each run once, leaves out what is not the
	// person's, and takes at most 50.
	code, body := w.do(http.MethodGet, agentapi.PathPrefix+"runs?ids="+strconv.FormatInt(ids[2], 10)+",404,"+strconv.FormatInt(ids[0], 10), nil)
	var list agentapi.Runs
	if err := json.Unmarshal(body, &list); err != nil || code != http.StatusOK || len(list.Runs) != 1 || list.Runs[0].ID != ids[0] {
		t.Errorf("%d %s", code, body)
	}
	many := strings.TrimSuffix(strings.Repeat("1,", maxIDs+1), ",")
	if code, _ := w.do(http.MethodGet, agentapi.PathPrefix+"runs?ids="+many, nil); code != http.StatusBadRequest {
		t.Errorf("51 ids: %d", code)
	}
	if code, body := w.do(http.MethodGet, agentapi.PathPrefix+"runs?ids=", nil); code != http.StatusBadRequest {
		t.Errorf("no ids: %d %s", code, body)
	}
	if code, body := w.do(http.MethodGet, agentapi.PathPrefix+"runs?ids=", nil); code != http.StatusBadRequest || strings.Contains(string(body), "null") {
		t.Errorf("%d %s", code, body)
	}
	if code, _ := w.getRun(404); code != http.StatusNotFound {
		t.Errorf("not mine: %d", code)
	}
}

// A run's charge names the key that went out, though its first job never
// did, and is at least what the known part cost.
func TestARunsChargeNamesTheKeyThatWentOut(t *testing.T) {
	cost := 0.5
	got := sumCharges([]agentapi.Charge{
		{Source: agentapi.PayOpenRouter, Kind: agentapi.ChargeUnknown},
		{Source: agentapi.PayOpenRouter, Kind: agentapi.ChargeBilled, USD: &cost, Last4: "x7Qk"},
	}, []int64{31, 32}, api.State{}, payer{})
	if got.Kind != agentapi.ChargeAtLeast || got.Last4 != "x7Qk" || got.USD == nil || *got.USD != 0.5 || got.Label != "at least $0.50; the cost of job 31 is not known: the provider sent no bill" {
		t.Errorf("%+v", got)
	}
}

// A run that ended without a file says why: its first job's error, or
// no_results. A past run of the free allowance framy had until 10 December
// 2026 still says the allowance paid it.
func TestARunWithoutResults(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	req := agentapi.RunRequest{Model: mai, Prompt: "a fox"}
	req.Shown = shownOf(w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan)
	run := w.started("past", req)
	finished := time.Date(2026, 12, 1, 12, 1, 0, 0, time.UTC)
	w.data.set(run.ID, func(s *api.State) { s.Status, s.FinishedAt, s.Free = jobs.Done, &finished, true })
	_, got := w.getRun(run.ID)
	if got.Status != agentapi.StatusDone || got.Error == nil || got.Error.Code != agentapi.ErrNoResults {
		t.Errorf("%+v", got)
	}
	if c := got.Charge; c == nil || !c.Free || c.Source != agentapi.PayFreeGone || c.Last4 != "" || c.Label != "free" {
		t.Errorf("%+v", got.Charge)
	}
	hare := agentapi.RunRequest{Model: mai, Prompt: "a hare"}
	hare.Shown = shownOf(w.quote(agentapi.QuoteRequest{RunRequest: hare}).Plan)
	cancelled := w.started("past-2", hare)
	w.data.set(cancelled.ID, func(s *api.State) { s.Status, s.FinishedAt = jobs.Cancelled, &finished })
	if _, got := w.getRun(cancelled.ID); got.Status != agentapi.StatusCancelled || got.Error == nil || got.Error.Code != agentapi.ErrCancelled {
		t.Errorf("%+v", got)
	}
}

// A refusal of the queue starts nothing and is the site's answer.
func TestARunTheQueueRefuses(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	w.queue.refuse = jobs.ErrNoInput
	req := agentapi.RunRequest{Model: mai, Prompt: "a fox"}
	req.Shown = shownOf(w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan)
	code, body, _ := w.run("full", req)
	if code != http.StatusUnprocessableEntity || !strings.Contains(string(body), `"unknown_input"`) {
		t.Errorf("%d %s", code, body)
	}
}

// Jobs made elsewhere are runs of their own: a site press of several
// models is a run per job.
func TestJobsOfTheSiteAreRunsOfTheirOwn(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	site := w.siteJobs(2, map[string]any{"offer": "openrouter:google/veo-3.1", "pay": "key", "shown_usd": 100, "prompt": "a fox", "settings": map[string]any{"duration": 8}})
	_ = site
	var ids []int64
	for id, st := range w.data.states {
		if st.Surface == string(jobs.Site) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	if len(ids) != 2 {
		t.Fatalf("%v", ids)
	}
	for _, id := range ids {
		code, run := w.getRun(id)
		if code != http.StatusOK || run.ID != id || len(run.Jobs) != 1 {
			t.Errorf("job %d: %d %+v", id, code, run)
		}
	}
}

// Every route of the agent API is one a cli token reaches, and a request
// is the person's by the bearer or by the site's cookie alike.
func TestTheRoutesTakeTheCLIAndTheSite(t *testing.T) {
	for _, route := range []string{"POST quote", "POST runs", "GET runs", "GET runs/{id}"} {
		method, path, _ := strings.Cut(route, " ")
		covered := slices.ContainsFunc(agentapi.CLIRoutes, func(p string) bool {
			return strings.HasSuffix(p, "/") && strings.HasPrefix(agentapi.PathPrefix+path, p) || p == method+" "+agentapi.PathPrefix+path
		})
		if !covered {
			t.Errorf("%s is not among the CLI's routes", route)
		}
	}
	w := newWorld(t)
	w.agent.cfg.Person = func(r *http.Request) (int64, bool, error) {
		if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer "+agentapi.TokenPrefix) {
			return 7, true, nil
		}
		if c, err := r.Cookie("framy_session"); err == nil && c.Value == "site" {
			return 7, true, nil
		}
		return 0, false, nil
	}
	req := agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: mai, Prompt: "a fox"}}
	for _, hdr := range [][]string{
		{"X-Person", "", "Authorization", "Bearer " + agentapi.TokenPrefix + strings.Repeat("a", 43)},
		{"X-Person", "", "Cookie", "framy_session=site"},
	} {
		if code, body := w.do(http.MethodPost, agentapi.PathPrefix+"quote", req, hdr...); code != http.StatusOK {
			t.Errorf("%v: %d %s", hdr[2], code, body)
		}
	}
	if code, _ := w.do(http.MethodPost, agentapi.PathPrefix+"quote", req, "X-Person", ""); code != http.StatusUnauthorized {
		t.Errorf("nobody: %d", code)
	}
}

// A run repeated (again, vary) speaks with the same voice of the person's,
// and asks their word for it again: the consent is never carried over.
func TestARepeatedRunKeepsTheVoiceButNotTheConsent(t *testing.T) {
	of := catalog.Offer{ID: "openrouter:google/gemini-3.8-flash-tts", ModelID: "google/gemini-3.8-flash-tts", Provider: catalog.Gemini, Kind: catalog.Speech}
	c := &catalogView{models: []catalog.Model{{ID: of.ModelID, Kind: catalog.Speech, Offers: []catalog.Offer{of}}}}
	for _, offer := range []string{of.ID, "gone:from-the-catalog"} {
		req := requestOf(c, catalog.Vocabulary{}, []api.State{{Kind: catalog.Speech, Offer: offer, Model: of.ModelID, Prompt: "hello", CustomVoice: 7}})
		if req.CustomVoice != 7 || req.VoiceConsent != "" {
			t.Errorf("%s: custom_voice %d, voice_consent %q; want 7 and none", offer, req.CustomVoice, req.VoiceConsent)
		}
	}
}
