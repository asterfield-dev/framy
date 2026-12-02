// SPDX-License-Identifier: Apache-2.0
package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/web"
)

// agentStream is a stream of the agent API on the rig: OpenStream on jobs,
// then Serve with next, which answers what the test lets it.
type agentStream struct {
	mu sync.Mutex
	// answers are what next answers, one a call; the last one repeats.
	answers []answer
	calls   int
}

type answer struct {
	frames string
	done   bool
	err    error
}

func (s *agentStream) next(context.Context) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.answers[min(s.calls, len(s.answers)-1)]
	s.calls++
	return a.frames, a.done, a.err
}

func (s *agentStream) called() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// serveAgentStream routes GET /test/stream on the rig to a stream of the
// agent API that follows jobs for alice.
func (r *rig) serveAgentStream(jobs []int64, s *agentStream, ping time.Duration) {
	r.site.HandleFunc("GET /test/stream", func(w http.ResponseWriter, req *http.Request) {
		st, refused := r.api.OpenStream(alice, jobs)
		if refused != nil {
			http.Error(w, refused.Code(), refused.Status())
			return
		}
		defer st.Close()
		st.Serve(w, req, alice, ping, s.next)
	}, web.Stream())
}

// data is the next block of the stream that carries data.
func (s *stream) data() (sseEvent, bool) {
	s.t.Helper()
	for {
		ev, ok := s.next(wait)
		if !ok || ev.Data != "" {
			return ev, ok
		}
	}
}

func runFrame(n int) string { return fmt.Sprintf("event: run\ndata: {\"n\":%d}\n\n", n) }

// A stream of many jobs wakes on a change of any of them, ends when next
// says so, and lets go of the hub and of the person's place.
func TestAStreamOfManyJobsWakesOnAnyOfThem(t *testing.T) {
	r := newRig(t)
	s := &agentStream{answers: []answer{{frames: runFrame(1)}, {frames: runFrame(2)}, {frames: runFrame(3), done: true}}}
	r.serveAgentStream([]int64{7, 8, 9}, s, time.Hour)
	st := r.openStream(alice, "/test/stream")
	if ev, ok := st.data(); !ok || ev.Data != `{"n":1}` {
		t.Fatalf("%+v %v", ev, ok)
	}
	if n := r.api.hub.open(); n != 1 {
		t.Errorf("a stream of three jobs is %d in the hub", n)
	}
	if n := r.api.streams.count(alice); n != 1 {
		t.Errorf("a stream of three jobs holds %d places", n)
	}
	r.api.Changed(9)
	if ev, ok := st.data(); !ok || ev.Data != `{"n":2}` {
		t.Fatalf("the third job: %+v %v", ev, ok)
	}
	r.api.Changed(8)
	if ev, ok := st.data(); !ok || ev.Data != `{"n":3}` {
		t.Fatalf("the second job: %+v %v", ev, ok)
	}
	if !st.ended(wait) {
		t.Fatal("done did not end the stream")
	}
	eventually(t, "the stream to let go", func() bool { return r.api.hub.open() == 0 && r.api.streams.count(alice) == 0 })
	// A job the stream does not follow wakes nothing.
	if s.called() != 3 {
		t.Errorf("next called %d times", s.called())
	}
}

// What next built before its read failed is sent, and the stream goes on:
// the next wake reads again.
func TestAFailedReadStillSendsWhatItBuilt(t *testing.T) {
	r := newRig(t)
	s := &agentStream{answers: []answer{{frames: runFrame(1)}, {frames: runFrame(2), err: errBoom}, {frames: runFrame(3), done: true}}}
	r.serveAgentStream([]int64{7, 8}, s, time.Hour)
	st := r.openStream(alice, "/test/stream")
	st.data()
	r.api.Changed(7)
	if ev, ok := st.data(); !ok || ev.Data != `{"n":2}` {
		t.Fatalf("the frame built before the error: %+v %v", ev, ok)
	}
	r.api.Changed(8)
	if ev, ok := st.data(); !ok || ev.Data != `{"n":3}` {
		t.Fatalf("%+v %v", ev, ok)
	}
	if !st.ended(wait) {
		t.Fatal("the stream did not end")
	}
}

// A stream lets go of its place when the client goes, when a write fails
// and when framy stops.
func TestAStreamLetsGoHoweverItEnds(t *testing.T) {
	t.Run("the client goes", func(t *testing.T) {
		r := newRig(t)
		r.serveAgentStream([]int64{7, 8}, &agentStream{answers: []answer{{frames: runFrame(1)}}}, time.Hour)
		st := r.openStream(alice, "/test/stream")
		st.data()
		st.close()
		eventually(t, "the stream to let go", func() bool { return r.api.hub.open() == 0 && r.api.streams.count(alice) == 0 })
	})
	t.Run("a write fails", func(t *testing.T) {
		r := newRig(t, func(o *rigOptions) {
			o.cfg = func(c *Config) { c.WriteTimeout = 100 * time.Millisecond }
		})
		big := strings.Repeat("x", 1<<20)
		r.serveAgentStream([]int64{7, 8}, &agentStream{answers: []answer{{frames: runFrame(1)}, {frames: "event: run\ndata: " + big + "\n\n"}}}, 30*time.Millisecond)
		st := r.openStream(alice, "/test/stream")
		st.data()
		// The client stops reading: a write of a megabyte a ping blocks
		// until its deadline.
		r.stuck.stuck.Store(true)
		eventually(t, "the stream to let go", func() bool { return r.api.hub.open() == 0 && r.api.streams.count(alice) == 0 })
	})
	t.Run("framy stops", func(t *testing.T) {
		r := newRig(t)
		r.serveAgentStream([]int64{7, 8}, &agentStream{answers: []answer{{frames: runFrame(1)}}}, time.Hour)
		st := r.openStream(alice, "/test/stream")
		st.data()
		r.api.Close()
		if !st.ended(wait) {
			t.Fatal("the stream outlived framy")
		}
		eventually(t, "the stream to let go", func() bool { return r.api.hub.open() == 0 && r.api.streams.count(alice) == 0 })
		if st, refused := r.api.OpenStream(alice, []int64{7}); refused == nil || refused.Code() != codeShuttingDown {
			if st != nil {
				st.Close()
			}
			t.Errorf("a stream opened while framy stops: %+v", refused)
		}
	})
}
