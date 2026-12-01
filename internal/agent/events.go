// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/api"
)

// events answers GET events?ids=: one stream for many runs. Each run comes
// at once as an "event: run" with the whole run as its data, then again on
// every change of one of its jobs, and a ": ping" comment goes out after
// Config.Ping of quiet. The stream ends once every run has ended (a run
// deleted on the way ends too). It is one of the person's streams, the
// site's tabs included; beyond them it is too_many_streams.
func (a *API) events(w http.ResponseWriter, r *http.Request) {
	user, ok := a.require(w, r)
	if !ok {
		return
	}
	if a.cfg.Jobs == nil {
		unavailable(w)
		return
	}
	ids, bad := parseIDs(r.URL.Query().Get("ids"))
	if bad != nil {
		bad.write(w)
		return
	}
	ctx := r.Context()
	c, err := a.cache.get(ctx, a.cfg.Store, a.cfg.Vocabulary, a.cfg.Now())
	if err != nil {
		a.internal(w, r, err)
		return
	}
	// The runs and every job of theirs, which the stream follows.
	var heads, jobIDs []int64
	for _, id := range ids {
		states, err := runJobs(ctx, a.cfg.Jobs, user, id)
		switch {
		case errors.Is(err, api.ErrNotFound):
			continue
		case err != nil:
			a.internal(w, r, err)
			return
		case slices.Contains(heads, states[0].ID):
			continue
		}
		heads = append(heads, states[0].ID)
		for _, st := range states {
			jobIDs = append(jobIDs, st.ID)
		}
	}
	if len(heads) == 0 {
		newRefusal(http.StatusNotFound, codeNotFound, "none of these runs is yours").write(w)
		return
	}
	stream, refused := a.cfg.Jobs.OpenStream(user, jobIDs)
	if refused != nil {
		fromSite(refused).write(w)
		return
	}
	defer stream.Close()

	sent := map[int64]int64{}
	ended := map[int64]bool{}
	stream.Serve(w, r, user, a.cfg.Ping, func(ctx context.Context) (string, bool, error) {
		var b strings.Builder
		var p *payer
		for _, id := range heads {
			if ended[id] {
				continue
			}
			states, err := runJobs(ctx, a.cfg.Jobs, user, id)
			if errors.Is(err, api.ErrNotFound) {
				ended[id] = true
				continue
			}
			if err != nil {
				return b.String(), false, err
			}
			if seqOf(states) <= sent[id] {
				continue
			}
			if p == nil {
				got, err := a.payerOf(ctx, user)
				if err != nil {
					return b.String(), false, err
				}
				p = &got
			}
			run, err := a.view(ctx, user, c, *p, states)
			if err != nil {
				return b.String(), false, err
			}
			data, err := json.Marshal(run)
			if err != nil {
				return b.String(), false, err
			}
			fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", agentapi.EventRun, data)
			sent[id] = run.Seq
			if run.FinishedAt != nil {
				ended[id] = true
			}
		}
		return b.String(), len(ended) == len(heads), nil
	})
}

// seqOf is a run's number of changes: its jobs' summed, as Run.Seq.
func seqOf(states []api.State) int64 {
	var n int64
	for _, st := range states {
		n += st.Seq
	}
	return n
}
