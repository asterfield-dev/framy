// SPDX-License-Identifier: Apache-2.0
package openrouter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/asterfield-dev/framy/internal/metrics"
)

// memDeliveries is Deliveries in memory, with the same rules as the table: a
// delivery is fresh when none of its keys was seen.
type memDeliveries struct {
	mu       sync.Mutex
	jobs     map[int64]HookJob
	seen     map[string]bool
	looked   int
	recorded int
	woken    []int64
	jobErr   error
	recErr   error
	// wakes is whether the job's poll can be brought forward.
	wakes bool
}

func newMem(jobs map[int64]HookJob) *memDeliveries {
	return &memDeliveries{jobs: jobs, seen: map[string]bool{}, wakes: true}
}

func (m *memDeliveries) Job(_ context.Context, id int64) (HookJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.looked++
	if m.jobErr != nil {
		return HookJob{}, m.jobErr
	}
	j, ok := m.jobs[id]
	if !ok {
		return HookJob{}, ErrNoJob
	}
	return j, nil
}

func (m *memDeliveries) Record(_ context.Context, id int64, keys []string) (bool, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recorded++
	if m.recErr != nil {
		return false, false, m.recErr
	}
	added := 0
	for _, k := range keys {
		if !m.seen[k] {
			m.seen[k] = true
			added++
		}
	}
	fresh := added == len(keys)
	if !fresh {
		return false, false, nil
	}
	if m.wakes {
		m.woken = append(m.woken, id)
	}
	return true, m.wakes, nil
}

func (m *memDeliveries) wokenCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.woken)
}

// hookRig is a hook behind the route it is served on.
type hookRig struct {
	t    *testing.T
	mem  *memDeliveries
	hook *Hook
	cb   Callbacks
	mux  *http.ServeMux
	logs *bytes.Buffer
}

func newRig(t *testing.T, jobs map[int64]HookJob) *hookRig {
	t.Helper()
	r := &hookRig{t: t, mem: newMem(jobs), cb: testCallbacks(), logs: &bytes.Buffer{}}
	r.hook = &Hook{
		Callbacks:  r.cb,
		Deliveries: r.mem,
		Log:        slog.New(slog.NewTextHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
	r.mux = http.NewServeMux()
	r.mux.Handle(HookPattern, r.hook)
	return r
}

// delivery is one webhook request.
type delivery struct {
	method    string
	job       int64
	mac       string // the path's; the right one when empty
	body      string
	signature string // sent, never checked
	idem      string
}

func (r *hookRig) do(d delivery) *httptest.ResponseRecorder {
	r.t.Helper()
	if d.method == "" {
		d.method = http.MethodPost
	}
	if d.mac == "" {
		d.mac = r.cb.MAC(d.job)
	}
	req := httptest.NewRequest(d.method, fmt.Sprintf("/hooks/or/%d/%s", d.job, d.mac), strings.NewReader(d.body))
	if d.signature != "" {
		req.Header.Set("X-OpenRouter-Signature", d.signature)
	}
	if d.idem != "" {
		req.Header.Set("X-OpenRouter-Idempotency-Key", d.idem)
	}
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	return rec
}

// hooks reads the counter of one result.
func hooks(t *testing.T, result string) int {
	t.Helper()
	var buf bytes.Buffer
	metrics.Write(&buf)
	prefix := `framy_openrouter_hooks_total{result="` + result + `"} `
	for line := range strings.Lines(buf.String()) {
		if v, ok := strings.CutPrefix(line, prefix); ok {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	return 0
}

var waitingJob = HookJob{Waiting: true}

const completedBody = `{"id":"gen-vid-1","status":"completed"}`

func TestAWebhookBringsItsPollForward(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waitingJob})
	before := hooks(t, "woken")
	rec := r.do(delivery{job: 7, body: completedBody, idem: "idem-1"})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if got := r.mem.woken; len(got) != 1 || got[0] != 7 {
		t.Errorf("woken %v", got)
	}
	if hooks(t, "woken") != before+1 {
		t.Error("the woken counter did not move")
	}
}

func TestAWrongPathMACIsRefusedBeforeAnythingIsLookedUp(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waitingJob, 8: waitingJob})
	before := hooks(t, "bad_path")
	other := Callbacks{PublicURL: r.cb.PublicURL, Secret: []byte(strings.Repeat("x", 32))}
	for name, d := range map[string]delivery{
		"a made-up mac":           {job: 7, mac: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"},
		"the mac of another job":  {job: 7, mac: r.cb.MAC(8)},
		"the mac of another key":  {job: 7, mac: other.MAC(7)},
		"a mac that is not a mac": {job: 7, mac: "x"},
	} {
		t.Run(name, func(t *testing.T) {
			d.body = completedBody
			if rec := r.do(d); rec.Code != http.StatusNotFound {
				t.Errorf("status %d", rec.Code)
			}
		})
	}
	if r.mem.looked != 0 || r.mem.recorded != 0 {
		t.Errorf("%d lookups and %d records for paths that are not the job's", r.mem.looked, r.mem.recorded)
	}
	if hooks(t, "bad_path") != before+4 {
		t.Error("bad_path was not counted")
	}
}

func TestAJobIdThatIsNotAJobIdIsNotFound(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waitingJob})
	for _, id := range []string{"abc", "-7", "0", "7.0", "99999999999999999999"} {
		req := httptest.NewRequest(http.MethodPost, "/hooks/or/"+id+"/"+r.cb.MAC(7), nil)
		rec := httptest.NewRecorder()
		r.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("job %q: status %d", id, rec.Code)
		}
	}
	if r.mem.looked != 0 {
		t.Errorf("%d lookups", r.mem.looked)
	}
}

func TestOnlyPostIsServed(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waitingJob})
	for _, m := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		if rec := r.do(delivery{method: m, job: 7}); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: status %d", m, rec.Code)
		}
	}
	if r.mem.looked != 0 {
		t.Error("a lookup for a method that is not served")
	}
}

func TestARetryDoesNothingTwice(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waitingJob})
	before := hooks(t, "duplicate")
	if rec := r.do(delivery{job: 7, body: completedBody, idem: "idem-1"}); rec.Code != http.StatusNoContent {
		t.Fatalf("first: status %d", rec.Code)
	}
	// OpenRouter retries a delivery it thinks failed with the same key; a
	// retry is answered like the first, so the sender stops, and does
	// nothing.
	if rec := r.do(delivery{job: 7, body: completedBody, idem: "idem-1", signature: "t=2,v1=bb"}); rec.Code != http.StatusNoContent {
		t.Errorf("status %d", rec.Code)
	}
	if r.mem.wokenCount() != 1 {
		t.Errorf("woken %d times", r.mem.wokenCount())
	}
	if hooks(t, "duplicate") != before+1 {
		t.Error("the duplicate was not counted")
	}
	// A new key is a new event.
	if rec := r.do(delivery{job: 7, body: `{"id":"gen-vid-1","status":"in_progress"}`, idem: "idem-2"}); rec.Code != http.StatusNoContent {
		t.Fatalf("status %d", rec.Code)
	}
	if r.mem.wokenCount() != 2 {
		t.Errorf("woken %d times for a new event", r.mem.wokenCount())
	}
}

func TestADeliveryIsKeptAsADigestOfItsKey(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waitingJob})
	r.do(delivery{job: 7, body: completedBody, idem: "idem-secret-ish", signature: "t=1,v1=00"})
	for k := range r.mem.seen {
		if !strings.HasPrefix(k, "idem:") {
			t.Errorf("key %q", k)
		}
		if strings.Contains(k, "idem-secret-ish") {
			t.Errorf("key %q holds what it came from", k)
		}
	}
	if len(r.mem.seen) != 1 {
		t.Errorf("keys %v: want the idempotency key alone", r.mem.seen)
	}
}

func TestAWebhookOnlyBringsAPollForward(t *testing.T) {
	// Every run is paid from its person's own key, in a workspace whose
	// secret framy does not have: whatever arrives at the right path is a
	// signal, and what it says is not read.
	for name, d := range map[string]delivery{
		"no signature":           {job: 7, body: completedBody},
		"a signature of nothing": {job: 7, body: completedBody, signature: "t=1,v1=00"},
		"a body that lies":       {job: 7, body: `{"status":"failed","usage":{"cost":0}}`, idem: "k"},
		"no body":                {job: 7},
		"a body that is no JSON": {job: 7, body: "<<<"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, map[int64]HookJob{7: waitingJob})
			if rec := r.do(d); rec.Code != http.StatusNoContent {
				t.Fatalf("status %d", rec.Code)
			}
			if r.mem.wokenCount() != 1 {
				t.Errorf("woken %d times", r.mem.wokenCount())
			}
		})
	}
}

func TestAWebhookForARunThatIsNotWaitingChangesNothing(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: {Waiting: false}})
	if rec := r.do(delivery{job: 7, body: completedBody, idem: "k"}); rec.Code != http.StatusNoContent {
		t.Fatalf("status %d", rec.Code)
	}
	if r.mem.recorded != 0 || r.mem.wokenCount() != 0 {
		t.Errorf("recorded %d, woken %d", r.mem.recorded, r.mem.wokenCount())
	}
}

func TestAJobThatIsGoneIsAnsweredLikeAnyOther(t *testing.T) {
	r := newRig(t, map[int64]HookJob{})
	before := hooks(t, "ignored")
	if rec := r.do(delivery{job: 7, body: completedBody}); rec.Code != http.StatusNoContent {
		t.Errorf("status %d: OpenRouter must not retry a job framy no longer has", rec.Code)
	}
	if hooks(t, "ignored") != before+1 {
		t.Error("not counted as ignored")
	}
}

func TestADatabaseFailureAsksOpenRouterToTryAgain(t *testing.T) {
	boom := errors.New("connection refused to postgres://framy:hunter2@db/framy")
	t.Run("looking up the job", func(t *testing.T) {
		r := newRig(t, map[int64]HookJob{7: waitingJob})
		r.mem.jobErr = boom
		before := hooks(t, "error")
		rec := r.do(delivery{job: 7, body: completedBody, idem: "k"})
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status %d", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "hunter2") {
			t.Errorf("the error reached the sender: %q", rec.Body)
		}
		if hooks(t, "error") != before+1 {
			t.Error("not counted")
		}
	})
	t.Run("recording the delivery", func(t *testing.T) {
		r := newRig(t, map[int64]HookJob{7: waitingJob})
		r.mem.recErr = boom
		rec := r.do(delivery{job: 7, body: completedBody, idem: "k"})
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status %d", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "hunter2") {
			t.Errorf("the error reached the sender: %q", rec.Body)
		}
	})
}

func TestABodyAboveTheCapIsRefused(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waitingJob})
	big := strings.Repeat("x", maxHookBody+1)
	rec := r.do(delivery{job: 7, body: big})
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status %d", rec.Code)
	}
	if r.mem.looked != 0 || r.mem.wokenCount() != 0 {
		t.Error("a body above the cap was looked at")
	}
	// A body at the cap is fine.
	if rec := r.do(delivery{job: 7, body: strings.Repeat("x", maxHookBody)}); rec.Code != http.StatusNoContent {
		t.Errorf("at the cap: status %d", rec.Code)
	}
}

// The path is the capability: it is not logged, and nothing the sender sent
// is, beyond the job.
func TestTheLogsHoldNeitherThePathNorWhatTheSenderSent(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waitingJob})
	mac := r.cb.MAC(7)
	wrongMAC := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

	r.do(delivery{job: 7, mac: wrongMAC, body: completedBody})
	r.do(delivery{job: 7, body: completedBody, signature: "t=1,v1=feedface", idem: "idem-visible-key"})
	r.mem.recErr = errors.New("db down")
	r.do(delivery{job: 7, body: completedBody, idem: "idem-visible-key-3"})

	logs := r.logs.String()
	if !strings.Contains(logs, "job=7") {
		t.Fatalf("nothing was logged about the job:\n%s", logs)
	}
	for _, secret := range []string{mac, wrongMAC, "feedface", string(r.cb.Secret), "idem-visible-key", "hooks/or"} {
		if strings.Contains(logs, secret) {
			t.Errorf("the log has %q:\n%s", secret, logs)
		}
	}
}
