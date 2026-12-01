// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/api"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// view is the run of its jobs, in order, as the agent API writes it: its
// status summed up, its results numbered across its jobs, its charge, and
// its request in the vocabulary as far as the jobs' settings map to it.
func (a *API) view(ctx context.Context, user int64, c *catalogView, p payer, states []api.State) (agentapi.Run, error) {
	first := states[0]
	run := agentapi.Run{
		ID: first.ID, Status: runStatus(states), Jobs: []agentapi.Job{},
		URL: strings.TrimRight(a.cfg.SiteURL, "/") + "/r/" + strconv.FormatInt(first.ID, 10), CreatedAt: first.CreatedAt,
		Request: requestOf(c, a.cfg.Vocabulary, states),
	}
	var ids []int64
	for _, st := range states {
		for _, f := range st.Results {
			ids = append(ids, f.ID)
		}
		if st.Joined != nil {
			ids = append(ids, st.Joined.ID)
		}
	}
	links, err := a.cfg.Jobs.Links(ctx, user, ids)
	if err != nil {
		return agentapi.Run{}, err
	}
	n := 0
	var charges []agentapi.Charge
	ended := true
	for _, st := range states {
		run.Seq += st.Seq
		job := agentapi.Job{ID: st.ID, Status: string(st.Status)}
		for _, f := range st.Results {
			n++
			file := fileOf(f, links)
			file.N = n
			job.Results = append(job.Results, file)
			run.Results = append(run.Results, file)
		}
		if st.Joined != nil && run.Joined == nil {
			j := fileOf(*st.Joined, links)
			run.Joined = &j
		}
		if e := jobError(st); e != nil {
			job.Error = e
		}
		if ch := chargeOf(st, p); ch != nil {
			job.Charge = ch
			charges = append(charges, *ch)
		}
		if !st.Ended() {
			ended = false
		}
		if st.FinishedAt != nil && (run.FinishedAt == nil || st.FinishedAt.After(*run.FinishedAt)) {
			at := *st.FinishedAt
			run.FinishedAt = &at
		}
		run.Jobs = append(run.Jobs, job)
	}
	if !ended {
		run.FinishedAt = nil
	}
	if ended && len(charges) > 0 {
		run.Charge = sumCharges(charges, first, p)
	}
	if ended && len(run.Results) == 0 {
		run.Error = runError(run.Jobs)
	}
	run.TypicalSeconds = c.typical[first.Offer]
	return run, nil
}

// runStatus sums the jobs' statuses up (agentapi, Statuses).
func runStatus(states []api.State) string {
	var queued, done, cancelled, ended int
	for _, st := range states {
		switch st.Status {
		case jobs.Queued, jobs.Draft:
			queued++
		case jobs.Done:
			done++
		case jobs.Cancelled:
			cancelled++
		}
		if st.Ended() {
			ended++
		}
	}
	switch {
	case queued == len(states):
		return agentapi.StatusQueued
	case ended < len(states):
		return agentapi.StatusRunning
	case done == len(states):
		return agentapi.StatusDone
	case done > 0:
		return agentapi.StatusPartial
	case cancelled == len(states):
		return agentapi.StatusCancelled
	}
	return agentapi.StatusFailed
}

func fileOf(f api.Result, links map[int64]string) agentapi.File {
	return agentapi.File{ID: f.ID, ContentType: f.ContentType, Bytes: f.Bytes, Width: f.Width, Height: f.Height, Seconds: f.Seconds, URL: links[f.ID]}
}

// jobError is why a job ended without results: its error class, or
// cancelled or expired.
func jobError(st api.State) *agentapi.Error {
	switch {
	case st.Status == jobs.Cancelled:
		return &agentapi.Error{Code: agentapi.ErrCancelled, Message: "the job was cancelled"}
	case st.Status == jobs.Expired:
		return &agentapi.Error{Code: agentapi.ErrExpired, Message: "the provider did not finish in time"}
	case st.Status == jobs.Failed:
		code := string(st.ErrorClass)
		if code == "" {
			code = string(jobs.ProviderFailed)
		}
		msg := st.Error
		if msg == "" {
			msg = "the job failed"
		}
		return &agentapi.Error{Code: code, Message: msg}
	}
	return nil
}

// runError is why a run that ended made nothing: its first job's error, or
// no_results when every job was done and none made a file.
func runError(jobsOf []agentapi.Job) *agentapi.Error {
	for _, j := range jobsOf {
		if j.Error != nil {
			e := *j.Error
			return &e
		}
	}
	return &agentapi.Error{Code: agentapi.ErrNoResults, Message: "the run ended without a result"}
}

func sourceName(source string) string {
	if source == agentapi.PayFree {
		return "the free allowance"
	}
	return catalog.ProviderName(source)
}

// sourceOf is who paid for the job: free, or the provider of its offer.
func sourceOf(st api.State) string {
	if st.Free {
		return agentapi.PayFree
	}
	provider, _, _ := strings.Cut(st.Offer, ":")
	return provider
}

// chargeOf is what a job that ended cost: the provider's bill, or else the
// estimate it went with, labelled as one. A job that failed or was
// cancelled without a bill is unknown. nil before the job ends.
func chargeOf(st api.State, p payer) *agentapi.Charge {
	if !st.Ended() {
		return nil
	}
	ch := &agentapi.Charge{Source: sourceOf(st), Free: st.Free}
	if conn, ok := p.conns[ch.Source]; ok && !st.Free {
		ch.Last4 = conn.Last4
	}
	switch {
	case st.ActualUSD != nil:
		x := dollars(*st.ActualUSD)
		ch.Kind, ch.USD, ch.Label = agentapi.ChargeBilled, &x, usd(x)
	case (st.Status == jobs.Done || st.Status == jobs.Expired) && st.EstimateUSD != nil:
		x := dollars(*st.EstimateUSD)
		ch.Kind, ch.USD, ch.Label = agentapi.ChargeEstimate, &x, "about "+usd(x)+", by the estimate: the provider sent no bill"
	default:
		ch.Kind, ch.Label = agentapi.ChargeUnknown, "not known: the provider sent no bill"
	}
	if st.Free {
		ch.Label = "free"
	}
	return ch
}

// sumCharges is the run's charge: the sum of its jobs', of the kind of the
// least certain of them, with the free slots left after it.
func sumCharges(charges []agentapi.Charge, first api.State, p payer) *agentapi.Charge {
	out := &agentapi.Charge{Source: charges[0].Source, Last4: charges[0].Last4, Kind: agentapi.ChargeBilled, Free: charges[0].Free}
	total := 0.0
	for _, ch := range charges {
		switch {
		case ch.Kind == agentapi.ChargeUnknown:
			out.Kind = agentapi.ChargeUnknown
		case ch.Kind == agentapi.ChargeEstimate && out.Kind == agentapi.ChargeBilled:
			out.Kind = agentapi.ChargeEstimate
		}
		if ch.USD != nil {
			total += *ch.USD
		}
	}
	if out.Kind != agentapi.ChargeUnknown {
		x := dollars(total)
		out.USD = &x
	}
	switch {
	case out.Free:
		out.Label = "free"
		if p.usage != nil {
			m := meterOf(*p.usage, first.Kind)
			left := m.Left()
			out.FreeLeft, out.FreeLimit = &left, m.Limit
			out.Label = fmt.Sprintf("free, %d of %d left", left, m.Limit)
			if !m.FreesAt.IsZero() {
				at := m.FreesAt.UTC()
				out.FreesAt = &at
				out.Label += ", the next frees at " + at.Format("15:04 UTC, 2 Jan")
			}
		}
	case out.Kind == agentapi.ChargeBilled:
		out.Label = usd(*out.USD)
	case out.Kind == agentapi.ChargeEstimate:
		out.Label = "about " + usd(*out.USD) + ", by the estimate: the provider sent no bill"
	default:
		out.Label = "not known: the provider sent no bill"
	}
	return out
}

// requestOf is the run's request in the vocabulary, as far as its jobs'
// settings map to it: the model (the one whose fast mode ran, with fast),
// the fields of the offer's settings, the count of results asked, the
// payer, the files by role and whether it asked for the DM. A request it
// does not map (an offer gone from the catalog) keeps the model and the
// words.
func requestOf(c *catalogView, v catalog.Vocabulary, states []api.State) agentapi.RunRequest {
	first := states[0]
	req := agentapi.RunRequest{Kind: string(first.Kind), Model: first.Model, Prompt: first.Prompt, Pay: sourceOf(first), Deliver: first.Deliver}
	count := 0
	for _, st := range states {
		count += max(len(st.BatchFrames), resultsOf(st.Settings))
	}
	m, of, ok := offerOf(c.models, first.Offer)
	if !ok {
		return req
	}
	if m.Traits.FastOf != "" {
		req.Model = m.Traits.FastOf
	}
	req.Fields = v.FieldsOf(m, of, first.Settings)
	if len(req.Fields) == 0 {
		req.Fields = nil
	}
	if count > 1 {
		if req.Fields == nil {
			req.Fields = map[string]any{}
		}
		req.Fields[agentapi.FieldCount] = float64(count)
	} else if req.Fields != nil {
		delete(req.Fields, agentapi.FieldCount)
	}
	frames := 0
	if fi, ok := first.Settings["frame_images"].([]any); ok {
		frames = len(fi)
	}
	source := m.Traits.SourceVideo != nil
	for _, in := range first.Inputs {
		role := agentapi.RoleRef
		switch {
		case strings.HasPrefix(in.ContentType, "image/") && frames > 0:
			role = agentapi.RoleStart
			if frames == 1 && len(req.Inputs) > 0 && req.Inputs[len(req.Inputs)-1].Role == agentapi.RoleStart {
				role = agentapi.RoleEnd
			}
			frames--
		case strings.HasPrefix(in.ContentType, "video/") && source:
			role, source = agentapi.RoleSource, false
		}
		req.Inputs = append(req.Inputs, agentapi.Input{Role: role, File: in.ID})
	}
	return req
}

// resultsOf is how many results a job's settings ask for: its n, or one.
func resultsOf(settings map[string]any) int {
	if n, ok := settings["n"].(float64); ok && n >= 1 {
		return int(n)
	}
	return 1
}

// offerOf finds an offer and its model in the catalog.
func offerOf(models []catalog.Model, id string) (catalog.Model, catalog.Offer, bool) {
	for _, m := range models {
		for _, of := range m.Offers {
			if of.ID == id {
				return m, of, true
			}
		}
	}
	return catalog.Model{}, catalog.Offer{}, false
}
