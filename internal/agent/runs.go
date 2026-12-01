// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/api"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/metrics"
)

// maxIDs is the most runs one GET runs?ids= or GET events?ids= names.
const maxIDs = 50

// startRun answers POST runs: 202 with the run at once, its plan beside
// it. The run is the plan POST quote gives, started through the site's
// job path as one batch of surface cli, after a check that the agent was
// shown who pays and a price no lower than now. A repeated request with
// the same Idempotency-Key starts nothing and answers with the run it
// started.
func (a *API) startRun(w http.ResponseWriter, r *http.Request) {
	user, ok := a.require(w, r)
	if !ok {
		return
	}
	if a.cfg.Jobs == nil {
		unavailable(w)
		return
	}
	ctx := r.Context()
	key := r.Header.Get("Idempotency-Key")
	if !api.IdempotencyKey(key) {
		badRequest("Idempotency-Key", "send an Idempotency-Key header of 1 to 128 letters, digits and . _ : -; a repeated request with the same key starts nothing").write(w)
		return
	}
	c, err := a.cache.get(ctx, a.cfg.Store, a.cfg.Vocabulary, a.cfg.Now())
	if err != nil {
		a.internal(w, r, err)
		return
	}
	// A request that started a run already is answered with it before
	// anything else is checked: what it was may have changed since.
	if id, found, err := a.cfg.Jobs.ByKey(ctx, api.RunKey(user, key)); err != nil {
		a.internal(w, r, err)
		return
	} else if found {
		a.accepted(w, r, user, c, id, nil, false)
		return
	}

	var req agentapi.RunRequest
	if e := readJSON(r, &req); e != nil {
		e.write(w)
		return
	}
	p, err := a.payerOf(ctx, user)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	pl, bad, err := a.resolve(r, user, c, p, req, false)
	switch {
	case err != nil:
		a.errorOf(w, r, err)
		return
	case bad != nil:
		bad.write(w)
		return
	case pl.refusal != nil:
		pl.refusal.write(w)
		return
	}
	plan := pl.plan(a.cfg.Vocabulary)
	if e := unseenPlan(plan, req.Shown); e != nil {
		e.write(w)
		return
	}

	specs := make([]api.RunSpec, len(pl.cd.jobs))
	for j, n := range pl.cd.sizes {
		settings := pl.cd.settings
		if n > 1 {
			settings = withN(settings, n)
		}
		specs[j] = pl.x.spec(pl.cd, settings)
	}
	prepared, refused, err := a.cfg.Jobs.PrepareRun(r, user, specs)
	switch {
	case err != nil:
		a.errorOf(w, r, err)
		return
	case refused != nil:
		fromSite(refused).write(w)
		return
	}
	ids, created, err := a.cfg.Jobs.StartRun(ctx, user, key, prepared, req.Deliver)
	if err != nil {
		a.errorOf(w, r, err)
		return
	}
	if created {
		metrics.AgentRuns.Add(1, plan.Kind, plan.Payer.Source)
	}
	a.accepted(w, r, user, c, ids[0], &plan, created)
}

// unseenPlan refuses a run the agent was not shown as it would go now:
// payer_changed when another source, offer or key would pay, and
// price_changed when the price would show higher in USD than the figure
// shown, or when a run on a key comes without one and framy can price it.
// Both carry the plan as it is now.
func unseenPlan(plan agentapi.Plan, shown *agentapi.Shown) *refusal {
	if shown != nil && (shown.Source != plan.Payer.Source || shown.Offer != plan.Payer.Offer || shown.Last4 != plan.Payer.Last4) {
		e := newRefusal(http.StatusConflict, agentapi.ErrPayerChanged,
			fmt.Sprintf("the run would now be paid by %s; show the new plan and ask again", payerWords(plan.Payer)))
		e.body.Plan = &plan
		return e
	}
	if plan.Payer.Source == agentapi.PayFree || plan.Estimate.Kind == agentapi.EstimateUnknown {
		return nil
	}
	msg := ""
	switch {
	case shown == nil:
		msg = "a run on a key needs shown, the payer and the price the plan showed; show this one and ask again"
	case dearer(plan.Estimate, shown.USD):
		msg = fmt.Sprintf("the price is now %s, higher than the %s shown; show the new plan and ask again", plan.Estimate.Label, usd(shown.USD))
	default:
		return nil
	}
	e := newRefusal(http.StatusConflict, codePriceChanged, msg)
	e.body.Plan = &plan
	return e
}

// dearer reports whether the estimate shows a higher price than the figure
// shown, as the site compares (internal/api, dearer): in the label's own
// rounding, so a change too small to change the label is none.
func dearer(e agentapi.Estimate, shown float64) bool {
	if e.Kind == agentapi.EstimateUnknown || !(shown >= 0) {
		return false
	}
	return e.Shown > shown && usd(e.Shown) != usd(shown)
}

func payerWords(p agentapi.Payer) string {
	switch {
	case p.Source == agentapi.PayFree:
		return "the free allowance"
	case p.Last4 != "":
		return sourceName(p.Source) + ", key …" + p.Last4
	}
	return sourceName(p.Source)
}

// accepted answers 202 with the run job id is part of, as it is now, and
// its plan for a run just started.
func (a *API) accepted(w http.ResponseWriter, r *http.Request, user int64, c *catalogView, id int64, plan *agentapi.Plan, created bool) {
	ctx := r.Context()
	states, err := runJobs(ctx, a.cfg.Jobs, user, id)
	switch {
	case errors.Is(err, api.ErrNotFound):
		// The run this key started was deleted since; the key starts no other.
		newRefusal(http.StatusNotFound, codeNotFound, "the run this request started was deleted").write(w)
		return
	case err != nil:
		a.internal(w, r, err)
		return
	}
	p, err := a.payerOf(ctx, user)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	run, err := a.view(ctx, user, c, p, states)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	run.Plan = plan
	if !created {
		w.Header().Set("Idempotent-Replayed", "true")
	}
	writeJSON(w, http.StatusAccepted, agentapi.Runs{Runs: []agentapi.Run{run}})
}

// getRun answers GET runs/{id}: the run any of whose jobs has the id.
func (a *API) getRun(w http.ResponseWriter, r *http.Request) {
	user, ok := a.require(w, r)
	if !ok {
		return
	}
	if a.cfg.Jobs == nil {
		unavailable(w)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		badRequest("id", "a run's id is a whole number").write(w)
		return
	}
	runs, err := a.runsOf(r, user, []int64{id})
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if len(runs) == 0 {
		newRefusal(http.StatusNotFound, codeNotFound, fmt.Sprintf("run %d is not one of yours", id)).write(w)
		return
	}
	writeJSON(w, http.StatusOK, runs[0])
}

// listRuns answers GET runs?ids=, the runs of the ids in the order asked,
// each once, an id that finds no run of the person's left out; and GET
// runs?status=&limit=&before=, the person's runs (recentRuns).
func (a *API) listRuns(w http.ResponseWriter, r *http.Request) {
	user, ok := a.require(w, r)
	if !ok {
		return
	}
	if a.cfg.Jobs == nil {
		unavailable(w)
		return
	}
	if !r.URL.Query().Has("ids") {
		a.recentRuns(w, r, user)
		return
	}
	ids, bad := parseIDs(r.URL.Query().Get("ids"))
	if bad != nil {
		bad.write(w)
		return
	}
	runs, err := a.runsOf(r, user, ids)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, agentapi.Runs{Runs: runs})
}

// parseIDs reads ids=1,2,3: at least one, at most maxIDs.
func parseIDs(s string) ([]int64, *refusal) {
	if strings.TrimSpace(s) == "" {
		return nil, badRequest("ids", "ids names the runs, as ids=812,813")
	}
	parts := strings.Split(s, ",")
	if len(parts) > maxIDs {
		return nil, badRequest("ids", fmt.Sprintf("at most %d runs at once", maxIDs))
	}
	ids := make([]int64, 0, len(parts))
	for _, p := range parts {
		id, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64)
		if err != nil || id <= 0 {
			return nil, badRequest("ids", fmt.Sprintf("%q is not a run's id", p))
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// runsOf are the runs of the ids, each once, in the order of the first id
// that finds it.
func (a *API) runsOf(r *http.Request, user int64, ids []int64) ([]agentapi.Run, error) {
	ctx := r.Context()
	c, err := a.cache.get(ctx, a.cfg.Store, a.cfg.Vocabulary, a.cfg.Now())
	if err != nil {
		return nil, err
	}
	p, err := a.payerOf(ctx, user)
	if err != nil {
		return nil, err
	}
	out := []agentapi.Run{}
	var seen []int64
	for _, id := range ids {
		states, err := runJobs(ctx, a.cfg.Jobs, user, id)
		if errors.Is(err, api.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if slices.Contains(seen, states[0].ID) {
			continue
		}
		seen = append(seen, states[0].ID)
		run, err := a.view(ctx, user, c, p, states)
		if err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, nil
}

// Pages of GET runs?status=.
const (
	defaultRuns = 20
	maxRuns     = 50
	// maxScan is how many jobs one page reads at most looking for runs of
	// the status asked; the page then ends early, with its cursor.
	maxScan = 500
)

// statuses are a run's, which GET runs?status= takes.
var statuses = []any{agentapi.StatusQueued, agentapi.StatusRunning, agentapi.StatusDone, agentapi.StatusPartial, agentapi.StatusFailed, agentapi.StatusCancelled}

// recentRuns answers GET runs?status=&limit=&before=: the person's runs of
// every surface, newest first, of the status asked or any, no draft of the
// chat. A run comes at its id, its first job's, and before is the id of
// the last run of the previous page.
func (a *API) recentRuns(w http.ResponseWriter, r *http.Request, user int64) {
	q := r.URL.Query()
	status := q.Get("status")
	if status != "" && !slices.Contains(statuses, any(status)) {
		badValue("status", "status is one of a run's", statuses...).write(w)
		return
	}
	limit := defaultRuns
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > maxRuns {
			badRequest("limit", fmt.Sprintf("limit is 1 to %d", maxRuns)).write(w)
			return
		}
		limit = n
	}
	var before int64
	if s := q.Get("before"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 1 {
			badRequest("before", "before is the id of the last run of the previous page").write(w)
			return
		}
		before = n
	}
	ctx := r.Context()
	c, err := a.cache.get(ctx, a.cfg.Store, a.cfg.Vocabulary, a.cfg.Now())
	if err != nil {
		a.internal(w, r, err)
		return
	}
	p, err := a.payerOf(ctx, user)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	out := agentapi.Runs{Runs: []agentapi.Run{}}
	cursor, scanned := before, 0
	for len(out.Runs) < limit {
		if scanned >= maxScan {
			out.Before = cursor
			break
		}
		page, err := a.cfg.Jobs.History(ctx, user, cursor, maxRuns)
		if err != nil {
			a.internal(w, r, err)
			return
		}
		for _, st := range page {
			cursor = st.ID
			scanned++
			states := []api.State{st}
			if st.Surface == string(jobs.CLI) && st.Batch != "" {
				// A run of the agent API is listed at its first job; the
				// others of its batch came before it, newer.
				if states, err = a.cfg.Jobs.Press(ctx, user, st.ID); err != nil {
					a.internal(w, r, err)
					return
				}
				if len(states) == 0 || states[0].ID != st.ID {
					continue
				}
			}
			run, err := a.view(ctx, user, c, p, states)
			if err != nil {
				a.internal(w, r, err)
				return
			}
			if status != "" && run.Status != status {
				continue
			}
			out.Runs = append(out.Runs, run)
			if len(out.Runs) == limit {
				out.Before = cursor
				break
			}
		}
		if len(page) < maxRuns {
			if len(out.Runs) < limit {
				out.Before = 0
			}
			break
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// cancelRun answers POST runs/{id}/cancel: each job of the run that is
// still queued is cancelled, and the run comes back as it is now. A job
// that started runs to its end, as on the site; a run none of whose jobs
// could be cancelled because they run is job_running.
func (a *API) cancelRun(w http.ResponseWriter, r *http.Request) {
	user, ok := a.require(w, r)
	if !ok {
		return
	}
	if a.cfg.Jobs == nil {
		unavailable(w)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		badRequest("id", "a run's id is a whole number").write(w)
		return
	}
	ctx := r.Context()
	states, err := runJobs(ctx, a.cfg.Jobs, user, id)
	switch {
	case errors.Is(err, api.ErrNotFound):
		newRefusal(http.StatusNotFound, codeNotFound, fmt.Sprintf("run %d is not one of yours", id)).write(w)
		return
	case err != nil:
		a.internal(w, r, err)
		return
	}
	cancelled, running := 0, 0
	for _, st := range states {
		switch st.Status {
		case jobs.Queued:
			switch err := a.cfg.Jobs.Cancel(ctx, st.ID); {
			case errors.Is(err, jobs.ErrRunning):
				running++
			case err != nil:
				a.internal(w, r, err)
				return
			default:
				cancelled++
			}
		case jobs.Running:
			running++
		}
	}
	if cancelled == 0 && running > 0 {
		newRefusal(http.StatusConflict, codeJobRunning, "the run's jobs are running and cannot be stopped; they end on their own").write(w)
		return
	}
	runs, err := a.runsOf(r, user, []int64{states[0].ID})
	switch {
	case err != nil:
		a.internal(w, r, err)
	case len(runs) == 0:
		newRefusal(http.StatusNotFound, codeNotFound, fmt.Sprintf("run %d is not one of yours", id)).write(w)
	default:
		writeJSON(w, http.StatusOK, runs[0])
	}
}
