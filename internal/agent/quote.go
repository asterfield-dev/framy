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
	// The run and the same run on each model of compare are read, then
	// priced together: one quote of the site's for all of them.
	x, bad, err := a.readRun(r, user, c, p, req.RunRequest, true)
	switch {
	case err != nil:
		a.errorOf(w, r, err)
		return
	case bad != nil:
		bad.write(w)
		return
	}
	xs := []*asked{x}
	compared := make([]*refusal, len(req.Compare))
	for i, model := range req.Compare {
		y := *x
		if bad := a.onModel(c, p, &y, model, req.Kind); bad != nil {
			compared[i] = bad
			continue
		}
		xs = append(xs, &y)
	}
	pls, bads, err := a.settle(r, user, c, p, xs)
	if err != nil {
		a.errorOf(w, r, err)
		return
	}
	if bads[0] != nil {
		bads[0].write(w)
		return
	}
	out := agentapi.Quote{Plan: pls[0].plan(a.cfg.Vocabulary)}
	next := 1
	for i, model := range req.Compare {
		run := req.RunRequest
		run.Model = model
		bad := compared[i]
		if bad == nil {
			pl, b := pls[next], bads[next]
			next++
			if b == nil {
				out.Compare = append(out.Compare, pl.plan(a.cfg.Vocabulary))
				continue
			}
			bad = b
		}
		out.Compare = append(out.Compare, refusedPlan(model, run, bad))
	}
	writeJSON(w, http.StatusOK, out)
}
