// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"fmt"
	"net/http"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// maxCompare is the most models one quote compares the run on.
const maxCompare = 20

// unavailable answers a route whose part of framy is not set up here.
func unavailable(w http.ResponseWriter) {
	e := newRefusal(http.StatusServiceUnavailable, codeUnavailable, "framy cannot start runs just now; try again later")
	e.retryAfter = 30 * time.Second
	e.write(w)
}

// quote answers POST quote: the plan of a run as POST runs would start it
// now, and of the same run on each model of compare. A plan that cannot go
// says why in its refusal; a run the API cannot read is refused instead.
func (a *API) quote(w http.ResponseWriter, r *http.Request) {
	user, ok := a.require(w, r)
	if !ok {
		return
	}
	if a.cfg.Jobs == nil {
		unavailable(w)
		return
	}
	var req agentapi.QuoteRequest
	if e := readJSON(r, &req); e != nil {
		e.write(w)
		return
	}
	switch {
	case len(req.Compare) > maxCompare:
		badRequest("compare", fmt.Sprintf("compare at most %d models at once", maxCompare)).write(w)
		return
	case len(req.Compare) > 0 && req.Continue != nil:
		badRequest("compare", "a run that goes on from a video goes on with the model that made it; compare does not go with continue").write(w)
		return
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
	pl, bad, err := a.resolve(r, user, c, p, req.RunRequest, true)
	switch {
	case err != nil:
		a.errorOf(w, r, err)
		return
	case bad != nil:
		bad.write(w)
		return
	}
	out := agentapi.Quote{Plan: pl.plan(a.cfg.Vocabulary)}
	for _, model := range req.Compare {
		run := req.RunRequest
		run.Model = model
		pl, bad, err := a.resolve(r, user, c, p, run, true)
		switch {
		case err != nil:
			a.errorOf(w, r, err)
			return
		case bad != nil:
			out.Compare = append(out.Compare, refusedPlan(model, run, bad))
		default:
			out.Compare = append(out.Compare, pl.plan(a.cfg.Vocabulary))
		}
	}
	writeJSON(w, http.StatusOK, out)
}
