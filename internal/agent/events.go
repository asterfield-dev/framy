// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"context"
	"encoding/json"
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
	// The runs and every job of theirs, which the stream follows. A change
	// between this read and the subscription is not lost: the stream's
	// first frames are read after it.
	found, err := a.cfg.Jobs.Runs(ctx, user, ids)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	f := &follow{a: a, user: user, c: c, sent: map[int64]int64{}, ended: map[int64]bool{}}
	var jobIDs []int64
	for _, id := range ids {
		run, ok := found[id]
		if !ok || slices.Contains(f.heads, run.ID) {
			continue
		}
		f.heads = append(f.heads, run.ID)
		for _, st := range run.Jobs {
			jobIDs = append(jobIDs, st.ID)
		}
	}
	if len(f.heads) == 0 {
		newRefusal(http.StatusNotFound, codeNotFound, "none of these runs is yours").write(w)
		return
	}
	stream, refused := a.cfg.Jobs.OpenStream(user, jobIDs)
	if refused != nil {
		fromSite(refused).write(w)
		return
	}
	defer stream.Close()
	stream.Serve(w, r, user, a.cfg.Ping, f.next)
}

// follow is what one stream of GET events has sent of its runs.
type follow struct {
	a     *API
	user  int64
	c     *catalogView
	heads []int64
	// sent is the seq of each run as last sent; ended, the runs that will
	// not change again.
	sent  map[int64]int64
	ended map[int64]bool
}

// next reads the runs still going in one read and answers a frame for each
// that changed since it was sent, and whether every run has ended. sent and
// ended move only once every frame is built: a read that fails sends
// nothing and moves nothing, and the next wake or ping reads again. A run
// deleted on the way ends with no frame.
func (f *follow) next(ctx context.Context) (string, bool, error) {
	var going []int64
	for _, id := range f.heads {
		if !f.ended[id] {
			going = append(going, id)
		}
	}
	if len(going) == 0 {
		return "", true, nil
	}
	found, err := f.a.cfg.Jobs.Runs(ctx, f.user, going)
	if err != nil {
		return "", false, err
	}
	var changed []api.Run
	var gone []int64
	for _, id := range going {
		run, ok := found[id]
		switch {
		case !ok:
			gone = append(gone, id)
		case run.Seq > f.sent[id]:
			changed = append(changed, run)
		}
	}
	var b strings.Builder
	if len(changed) > 0 {
		p, err := f.a.payerOf(ctx, f.user)
		if err != nil {
			return "", false, err
		}
		views, err := f.a.views(ctx, f.user, f.c, p, changed)
		if err != nil {
			return "", false, err
		}
		for _, v := range views {
			data, err := json.Marshal(v)
			if err != nil {
				return "", false, err
			}
			fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", agentapi.EventRun, data)
		}
		for _, v := range views {
			f.sent[v.ID] = v.Seq
			if v.FinishedAt != nil {
				f.ended[v.ID] = true
			}
		}
	}
	for _, id := range gone {
		f.ended[id] = true
	}
	return b.String(), len(f.ended) == len(f.heads), nil
}
