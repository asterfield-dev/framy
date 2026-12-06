// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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
)

// block is one block of an event stream: an event with its data, or a
// comment.
type block struct {
	event, data, comment string
}

func idList(ids []int64) string {
	var s []string
	for _, id := range ids {
		s = append(s, strconv.FormatInt(id, 10))
	}
	return strings.Join(s, ",")
}

// serve runs the site on a real server, closed after every stream the
// test opened: Close waits for the streams.
func serve(t *testing.T, w *world) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(w.site)
	t.Cleanup(srv.Close)
	return srv
}

// open opens GET path on a real server as person 7.
func open(t *testing.T, srv *httptest.Server, path string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Person", "1")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// blocks reads a stream's blocks until it ends.
func blocks(resp *http.Response) <-chan block {
	out := make(chan block, 64)
	go func() {
		defer close(out)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		var b block
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if b != (block{}) {
					out <- b
				}
				b = block{}
			case strings.HasPrefix(line, ": "):
				b.comment = strings.TrimPrefix(line, ": ")
			case strings.HasPrefix(line, "event: "):
				b.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				b.data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	return out
}

func next(t *testing.T, ch <-chan block) (block, bool) {
	t.Helper()
	select {
	case b, ok := <-ch:
		return b, ok
	case <-time.After(5 * time.Second):
		t.Fatal("the stream said nothing for 5 s")
	}
	return block{}, false
}

// tenRuns starts ten runs of one video each on OpenRouter.
func tenRuns(w *world) []int64 {
	w.t.Helper()
	w.connect(catalog.OpenRouter, keys.Valid)
	req := agentapi.RunRequest{Model: veo, Prompt: "a fox"}
	req.Shown = shownOf(w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan)
	var ids []int64
	for i := range 10 {
		ids = append(ids, w.started("ten-"+strconv.Itoa(i), req).ID)
	}
	return ids
}

// One stream follows ten runs: each comes at once, then on each change,
// with pings between, and the stream ends when the last has ended.
func TestOneStreamFollowsTenRuns(t *testing.T) {
	w := newWorld(t)
	w.agent.cfg.Ping = 20 * time.Millisecond
	ids := tenRuns(w)
	srv := serve(t, w)
	resp := open(t, srv, agentapi.PathPrefix+"events?ids="+idList(ids))
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("%d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	ch := blocks(resp)
	seen := map[int64]string{}
	for len(seen) < len(ids) {
		b, ok := next(t, ch)
		if !ok {
			t.Fatalf("the stream ended after %d runs", len(seen))
		}
		if b.event != agentapi.EventRun {
			continue
		}
		var run agentapi.Run
		if err := json.Unmarshal([]byte(b.data), &run); err != nil {
			t.Fatal(err)
		}
		seen[run.ID] = run.Status
	}
	for _, id := range ids {
		if seen[id] != agentapi.StatusQueued {
			t.Errorf("run %d came first as %q", id, seen[id])
		}
	}

	pings := 0
	for pings == 0 {
		b, _ := next(t, ch)
		if b.comment == "ping" {
			pings++
		} else if b.event != "" {
			t.Errorf("an event with nothing changed: %+v", b)
		}
	}
	done := time.Date(2026, 12, 1, 12, 2, 0, 0, time.UTC)
	for i, id := range ids {
		w.data.set(id, func(s *api.State) {
			s.Status, s.FinishedAt = jobs.Done, &done
			s.Results = []api.Result{{ID: 700 + int64(i), ContentType: "video/mp4", Seconds: 8}}
		})
	}
	last := map[int64]agentapi.Run{}
	for {
		b, ok := next(t, ch)
		if !ok {
			break
		}
		if b.event == agentapi.EventRun {
			var run agentapi.Run
			if err := json.Unmarshal([]byte(b.data), &run); err != nil {
				t.Fatal(err)
			}
			last[run.ID] = run
		}
	}
	for i, id := range ids {
		run := last[id]
		if run.Status != agentapi.StatusDone || len(run.Results) != 1 || run.Results[0].ID != 700+int64(i) || run.Charge == nil {
			t.Errorf("run %d ended as %+v", id, run)
		}
	}
}

// The site's tabs and the agent's streams share the person's 3; past them
// a stream is too_many_streams, and a stream let go frees its place.
func TestStreamsCountTheSitesTabs(t *testing.T) {
	w := newWorld(t)
	ids := tenRuns(w)
	srv := serve(t, w)
	path := agentapi.PathPrefix + "events?ids=" + idList(ids[:2])
	first := open(t, srv, path)
	open(t, srv, path)
	if tab := open(t, srv, "/api/jobs/"+strconv.FormatInt(ids[0], 10)+"/events"); tab.StatusCode != http.StatusOK {
		t.Fatalf("the site's tab: %d", tab.StatusCode)
	}
	if first.StatusCode != http.StatusOK {
		t.Fatalf("%d", first.StatusCode)
	}
	over := open(t, srv, path)
	var e agentapi.Error
	if err := json.NewDecoder(over.Body).Decode(&e); err != nil || over.StatusCode != http.StatusTooManyRequests ||
		e.Code != "too_many_streams" || over.Header.Get("Retry-After") == "" {
		t.Fatalf("%d %+v %v", over.StatusCode, e, err)
	}
	first.Body.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		again := open(t, srv, path)
		if again.StatusCode == http.StatusOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("a closed stream kept its place: %d", again.StatusCode)
		}
		again.Body.Close()
		time.Sleep(10 * time.Millisecond)
	}
}

// GET events names at most 50 runs, at least one of them the person's.
func TestEventsOfWhichRuns(t *testing.T) {
	w := newWorld(t)
	many := strings.TrimSuffix(strings.Repeat("1,", maxIDs+1), ",")
	for path, want := range map[string]int{
		"events?ids=" + many: http.StatusBadRequest,
		"events":             http.StatusBadRequest,
		"events?ids=404":     http.StatusNotFound,
		"events?ids=x":       http.StatusBadRequest,
	} {
		if code, body := w.do(http.MethodGet, agentapi.PathPrefix+path, nil); code != want {
			t.Errorf("%s: %d %s", path, code, body)
		}
	}
}

// POST runs/{id}/cancel cancels the run's queued jobs; one that runs ends
// on its own.
func TestCancelARun(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	req := agentapi.RunRequest{Model: veo, Prompt: "a fox", Fields: map[string]any{"count": 3}}
	req.Shown = shownOf(w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan)
	run := w.started("cancel", req)
	ids := []int64{run.Jobs[0].ID, run.Jobs[1].ID, run.Jobs[2].ID}
	w.data.set(ids[1], func(s *api.State) { s.Status = jobs.Running })

	cancel := func(id int64) (int, agentapi.Run, []byte) {
		t.Helper()
		code, body := w.do(http.MethodPost, agentapi.PathPrefix+"runs/"+strconv.FormatInt(id, 10)+"/cancel", nil)
		var got agentapi.Run
		_ = json.Unmarshal(body, &got)
		return code, got, body
	}
	code, got, body := cancel(ids[2])
	statuses := func(r agentapi.Run) []string {
		var s []string
		for _, j := range r.Jobs {
			s = append(s, j.Status)
		}
		return s
	}
	if code != http.StatusOK || got.ID != ids[0] || got.Status != agentapi.StatusRunning ||
		!slices.Equal(statuses(got), []string{"cancelled", "running", "cancelled"}) {
		t.Fatalf("%d %s", code, body)
	}
	if code, _, body := cancel(ids[0]); code != http.StatusConflict || !strings.Contains(string(body), codeJobRunning) {
		t.Errorf("only a running job left: %d %s", code, body)
	}
	done := time.Date(2026, 12, 1, 12, 4, 0, 0, time.UTC)
	w.data.set(ids[1], func(s *api.State) {
		s.Status, s.FinishedAt = jobs.Done, &done
		s.Results = []api.Result{{ID: 801, ContentType: "video/mp4"}}
	})
	if code, got, body := cancel(ids[0]); code != http.StatusOK || got.Status != agentapi.StatusPartial || len(got.Results) != 1 {
		t.Errorf("ended: %d %s", code, body)
	}
	if code, _, _ := cancel(404); code != http.StatusNotFound {
		t.Errorf("not mine: %d", code)
	}
}

// GET runs?status=&limit=&before= lists the person's runs of every surface,
// newest first, a run of several jobs once, no draft.
func TestListRuns(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	siteRun := map[string]any{"offer": "openrouter:google/veo-3.1", "pay": "key", "shown_usd": 100, "prompt": "a fox", "settings": map[string]any{"duration": 8}}
	w.siteJobs(1, siteRun)
	req := agentapi.RunRequest{Model: veo, Prompt: "a hare", Fields: map[string]any{"count": 3}}
	req.Shown = shownOf(w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan)
	run := w.started("listed", req)
	siteRun["prompt"] = "an owl"
	w.siteJobs(1, siteRun)
	older, newer := w.siteJob("a fox"), w.siteJob("an owl")
	w.data.add(7, api.State{ID: newer + 50, Status: jobs.Draft, Kind: catalog.Video, Surface: string(jobs.DM), Offer: "openrouter:google/veo-3.1"})
	done := time.Date(2026, 12, 1, 12, 4, 0, 0, time.UTC)
	w.data.set(older, func(s *api.State) { s.Status, s.FinishedAt = jobs.Done, &done })

	list := func(query string) (int, agentapi.Runs) {
		t.Helper()
		code, body := w.do(http.MethodGet, agentapi.PathPrefix+"runs?"+query, nil)
		var out agentapi.Runs
		_ = json.Unmarshal(body, &out)
		if code == http.StatusOK && out.Runs == nil {
			t.Errorf("%s: runs is null: %s", query, body)
		}
		return code, out
	}
	idsOf := func(rs agentapi.Runs) []int64 {
		var out []int64
		for _, r := range rs.Runs {
			out = append(out, r.ID)
		}
		return out
	}
	code, page := list("limit=2")
	if code != http.StatusOK || !slices.Equal(idsOf(page), []int64{newer, run.ID}) || page.Before != run.ID || len(page.Runs[1].Jobs) != 3 {
		t.Fatalf("%d %v before %d", code, idsOf(page), page.Before)
	}
	if _, page := list("limit=2&before=" + strconv.FormatInt(page.Before, 10)); !slices.Equal(idsOf(page), []int64{older}) || page.Before != 0 {
		t.Errorf("%v before %d", idsOf(page), page.Before)
	}
	// A limit met by the last run there is has no page after it.
	if _, page := list("limit=1&before=" + strconv.FormatInt(run.ID, 10)); !slices.Equal(idsOf(page), []int64{older}) || page.Before != 0 {
		t.Errorf("the last run: %v before %d", idsOf(page), page.Before)
	}
	// A run whose first job was deleted is listed at its oldest job left,
	// with its own id.
	w.data.remove(run.ID)
	if _, page := list("limit=2"); !slices.Equal(idsOf(page), []int64{newer, run.ID}) || page.Before != run.Jobs[1].ID || len(page.Runs[1].Jobs) != 2 {
		t.Errorf("deleted first job: %v before %d", idsOf(page), page.Before)
	}
	if _, page := list("status=done"); !slices.Equal(idsOf(page), []int64{older}) {
		t.Errorf("done: %v", idsOf(page))
	}
	if _, page := list("status=failed"); len(page.Runs) != 0 {
		t.Errorf("failed: %v", idsOf(page))
	}
	for q, want := range map[string]struct {
		status int
		code   string
	}{
		"status=lost": {http.StatusUnprocessableEntity, agentapi.ErrBadValue},
		"limit=51":    {http.StatusBadRequest, codeBadRequest},
		"limit=0":     {http.StatusBadRequest, codeBadRequest},
		"before=x":    {http.StatusBadRequest, codeBadRequest},
		"before=0":    {http.StatusBadRequest, codeBadRequest},
	} {
		code, body := w.do(http.MethodGet, agentapi.PathPrefix+"runs?"+q, nil)
		var e agentapi.Error
		if err := json.Unmarshal(body, &e); err != nil || code != want.status || e.Code != want.code {
			t.Errorf("%s: %d %s, want %d %s", q, code, body, want.status, want.code)
		}
	}
}

// A list by status tells each run's status from its jobs before it shows
// one: the runs it passes by cost no links, and a page of jobs is one read
// of their runs, a batch of several jobs included.
func TestAListByStatusReadsLittle(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	req := agentapi.RunRequest{Model: veo, Prompt: "a hare", Fields: map[string]any{"count": 4}}
	req.Shown = shownOf(w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan)
	run := w.started("four", req)
	done := time.Date(2026, 12, 1, 12, 4, 0, 0, time.UTC)
	for i, j := range run.Jobs {
		w.data.set(j.ID, func(s *api.State) {
			s.Status, s.FinishedAt = jobs.Done, &done
			s.Results = []api.Result{{ID: 900 + int64(i), ContentType: "video/mp4"}}
		})
	}
	links, reads := w.links.Load(), w.data.runReads()
	code, body := w.do(http.MethodGet, agentapi.PathPrefix+"runs?status=failed", nil)
	var out agentapi.Runs
	if err := json.Unmarshal(body, &out); err != nil || code != http.StatusOK || len(out.Runs) != 0 || out.Before != 0 {
		t.Fatalf("%d %s", code, body)
	}
	if n := w.links.Load() - links; n != 0 {
		t.Errorf("%d reads of links for runs passed by", n)
	}
	if n := w.data.runReads() - reads; n != 1 {
		t.Errorf("%d reads of runs for one page", n)
	}
	code, body = w.do(http.MethodGet, agentapi.PathPrefix+"runs?status=done", nil)
	out = agentapi.Runs{}
	if err := json.Unmarshal(body, &out); err != nil || code != http.StatusOK || len(out.Runs) != 1 || out.Runs[0].ID != run.ID || len(out.Runs[0].Results) != 4 {
		t.Errorf("%d %s", code, body)
	}
}

// A page that reads 500 jobs without a run of the status asked ends there,
// empty, with its cursor; the next page goes on from it.
func TestAListByStatusStopsAfter500Jobs(t *testing.T) {
	w := newWorld(t)
	done := time.Date(2026, 12, 1, 12, 4, 0, 0, time.UTC)
	job := func(id int64, status jobs.Status) {
		w.data.add(7, api.State{ID: id, Seq: 1, Status: status, Kind: catalog.Video, Surface: string(jobs.Site),
			Offer: "openrouter:google/veo-3.1", Model: veo, FinishedAt: &done})
	}
	job(19_999, jobs.Failed)
	for i := range 600 {
		job(20_000+int64(i), jobs.Done)
	}
	code, body := w.do(http.MethodGet, agentapi.PathPrefix+"runs?status=failed", nil)
	var out agentapi.Runs
	if err := json.Unmarshal(body, &out); err != nil || code != http.StatusOK || len(out.Runs) != 0 || out.Before != 20_100 {
		t.Fatalf("%d %s", code, body)
	}
	code, body = w.do(http.MethodGet, agentapi.PathPrefix+"runs?status=failed&before="+strconv.FormatInt(out.Before, 10), nil)
	out = agentapi.Runs{}
	if err := json.Unmarshal(body, &out); err != nil || code != http.StatusOK || len(out.Runs) != 1 || out.Runs[0].ID != 19_999 || out.Before != 0 {
		t.Errorf("%d %s", code, body)
	}
}

// siteJob is the id of the site's job of the prompt.
func (w *world) siteJob(prompt string) int64 {
	w.t.Helper()
	w.data.mu.Lock()
	defer w.data.mu.Unlock()
	for id, st := range w.data.states {
		if st.Surface == string(jobs.Site) && st.Prompt == prompt {
			return id
		}
	}
	w.t.Fatalf("no site job of %q", prompt)
	return 0
}

// GET status is the person, the free meters, the keys with their spending
// and the payer a run takes when it names none.
func TestStatus(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	usage(w, 2, 1)
	st := status(t, w)
	if st.UserID != 7 || st.Name != "Ada" || st.Pay != agentapi.PayAuto || st.FreeImages == nil || st.FreeImages.Used != 2 ||
		st.FreeImages.Left != st.FreeImages.Limit-2 || st.FreeVideos == nil || st.FreeVideos.Used != 1 || st.FreeImages.WindowSeconds <= 0 {
		t.Errorf("%+v", st)
	}
	// This server keeps no count of files: they are left out, not zero.
	if st.Files != nil || st.Bytes != nil {
		t.Errorf("files %v, bytes %v", st.Files, st.Bytes)
	}
	if len(st.Connections) != 1 || st.Connections[0].SpentUSD != 4.25 || st.Connections[0].Spent30d != 1.5 ||
		st.Connections[0].Last4 != "xope" || st.Connections[0].LeftUSD != nil {
		t.Errorf("%+v", st.Connections)
	}
	if code, _ := w.do(http.MethodGet, agentapi.PathPrefix+"status", nil, "X-Person", ""); code != http.StatusUnauthorized {
		t.Errorf("nobody: %d", code)
	}
	w.agent.cfg.Allowance = nil
	if code, body := w.do(http.MethodGet, agentapi.PathPrefix+"status", nil); code != http.StatusOK || strings.Contains(string(body), "free_images") {
		t.Errorf("no allowance: %d %s", code, body)
	}
}

func status(t *testing.T, w *world) agentapi.Status {
	t.Helper()
	code, body := w.do(http.MethodGet, agentapi.PathPrefix+"status", nil)
	var st agentapi.Status
	if err := json.Unmarshal(body, &st); err != nil || code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	return st
}

// fakeLeft is OpenRouter's answer about a key.
type fakeLeft struct {
	usd   float64
	ok    bool
	err   error
	asked []string
}

func (f *fakeLeft) Left(_ context.Context, user int64, provider string) (float64, bool, error) {
	f.asked = append(f.asked, fmt.Sprintf("%d:%s", user, provider))
	return f.usd, f.ok, f.err
}

// left_usd is what OpenRouter tells of the person's key, asked at most
// once a minute for a key, anew for a key replaced, and left out when
// nothing bounds the key or OpenRouter could not be asked. Another
// provider's key, and one OpenRouter refused, are not asked about.
func TestStatusSaysWhatAKeyMayStillSpend(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	w.connect(catalog.OpenAI, keys.Valid)
	left := &fakeLeft{usd: 2.5, ok: true}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	w.agent.cfg.Left, w.agent.cfg.Now = left, func() time.Time { return now }
	leftOf := func() *float64 {
		t.Helper()
		st := status(t, w)
		if st.Connections[1].LeftUSD != nil {
			t.Errorf("OpenAI says what is left: %v", *st.Connections[1].LeftUSD)
		}
		return st.Connections[0].LeftUSD
	}
	if got := leftOf(); got == nil || *got != 2.5 || !slices.Equal(left.asked, []string{"7:openrouter"}) {
		t.Fatalf("%v %v", got, left.asked)
	}
	now = now.Add(30 * time.Second)
	if got := leftOf(); got == nil || *got != 2.5 || len(left.asked) != 1 {
		t.Errorf("within the minute: %v, asked %d times", got, len(left.asked))
	}
	left.usd = 1.75
	now = now.Add(31 * time.Second)
	if got := leftOf(); got == nil || *got != 1.75 || len(left.asked) != 2 {
		t.Errorf("after the minute: %v, asked %d times", got, len(left.asked))
	}
	w.keys.list[0].Last4 = "new1"
	if got := leftOf(); got == nil || len(left.asked) != 3 {
		t.Errorf("a new key: %v, asked %d times", got, len(left.asked))
	}
	left.err = errors.New("OpenRouter is down")
	now = now.Add(time.Minute)
	if got := leftOf(); got != nil || len(left.asked) != 4 {
		t.Errorf("an error: %v, asked %d times", got, len(left.asked))
	}
	if got := leftOf(); got != nil || len(left.asked) != 4 {
		t.Errorf("an error is kept for the minute too: %v, asked %d times", got, len(left.asked))
	}
	left.err, left.ok = nil, false
	now = now.Add(time.Minute)
	if got := leftOf(); got != nil || len(left.asked) != 5 {
		t.Errorf("a key nothing bounds: %v", got)
	}
	w.keys.list[0].Status = keys.Invalid
	now = now.Add(time.Minute)
	if got := leftOf(); got != nil || len(left.asked) != 5 {
		t.Errorf("a refused key was asked about: %v, %d", got, len(left.asked))
	}
}

// runEvents reads the stream's runs until want says enough, or the stream
// ends; the last of each run.
func runEvents(t *testing.T, ch <-chan block, want func(map[int64]agentapi.Run) bool) (map[int64]agentapi.Run, bool) {
	t.Helper()
	last := map[int64]agentapi.Run{}
	for !want(last) {
		b, ok := next(t, ch)
		if !ok {
			return last, false
		}
		if b.event != agentapi.EventRun {
			continue
		}
		var run agentapi.Run
		if err := json.Unmarshal([]byte(b.data), &run); err != nil {
			t.Fatal(err)
		}
		last[run.ID] = run
	}
	return last, true
}

// A change reaches the stream by the hub's wake, with no ping to find it;
// an id of another person's or of no job is passed by.
func TestAStreamWakesOnAChange(t *testing.T) {
	w := newWorld(t)
	w.agent.cfg.Ping = time.Hour
	ids := tenRuns(w)[:2]
	w.data.add(8, api.State{ID: 9900, Status: jobs.Queued, Surface: string(jobs.Site), Kind: catalog.Video})
	srv := serve(t, w)
	resp := open(t, srv, agentapi.PathPrefix+"events?ids="+idList([]int64{ids[0], 9900, ids[1], 404}))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d", resp.StatusCode)
	}
	ch := blocks(resp)
	first, _ := runEvents(t, ch, func(m map[int64]agentapi.Run) bool { return len(m) == 2 })
	if _, ok := first[9900]; ok || first[ids[0]].ID == 0 || first[ids[1]].ID == 0 {
		t.Fatalf("%v", first)
	}
	reads := w.data.runReads()
	done := time.Date(2026, 12, 1, 12, 2, 0, 0, time.UTC)
	w.data.set(ids[1], func(s *api.State) { s.Status, s.FinishedAt = jobs.Done, &done })
	got, _ := runEvents(t, ch, func(m map[int64]agentapi.Run) bool { return m[ids[1]].Status == agentapi.StatusDone })
	if len(got) != 1 {
		t.Errorf("a wake sent runs that did not change: %v", got)
	}
	// One wake is one read of every run still going.
	if n := w.data.runReads() - reads; n != 1 {
		t.Errorf("%d reads for one wake", n)
	}
	w.data.set(ids[0], func(s *api.State) { s.Status, s.FinishedAt = jobs.Cancelled, &done })
	if _, ok := runEvents(t, ch, func(map[int64]agentapi.Run) bool { return false }); ok {
		t.Error("the stream went on after its runs ended")
	}
}

// A change between the stream's first read and its subscription, which no
// wake reports, is in its first frames.
func TestAChangeBeforeTheSubscriptionIsSent(t *testing.T) {
	w := newWorld(t)
	w.agent.cfg.Ping = time.Hour
	id := tenRuns(w)[0]
	done := time.Date(2026, 12, 1, 12, 2, 0, 0, time.UTC)
	w.data.mu.Lock()
	w.data.afterRead = func() { w.data.quietly(id, func(s *api.State) { s.Status, s.FinishedAt = jobs.Done, &done }) }
	w.data.mu.Unlock()
	srv := serve(t, w)
	ch := blocks(open(t, srv, agentapi.PathPrefix+"events?ids="+strconv.FormatInt(id, 10)))
	got, _ := runEvents(t, ch, func(m map[int64]agentapi.Run) bool { return len(m) == 1 })
	if got[id].Status != agentapi.StatusDone {
		t.Errorf("%+v", got[id])
	}
}

// A read that fails moves nothing: a run that ended meanwhile still sends
// its last frame on the next read, and the stream ends after it.
func TestAFailedReadLosesNoRun(t *testing.T) {
	w := newWorld(t)
	w.agent.cfg.Ping = time.Hour
	ids := tenRuns(w)[:2]
	srv := serve(t, w)
	ch := blocks(open(t, srv, agentapi.PathPrefix+"events?ids="+idList(ids)))
	runEvents(t, ch, func(m map[int64]agentapi.Run) bool { return len(m) == 2 })
	done := time.Date(2026, 12, 1, 12, 2, 0, 0, time.UTC)
	w.data.mu.Lock()
	w.data.fail = 1
	w.data.mu.Unlock()
	reads := w.data.runReads()
	w.data.set(ids[0], func(s *api.State) { s.Status, s.FinishedAt = jobs.Done, &done })
	deadline := time.Now().Add(5 * time.Second)
	for w.data.runReads() == reads && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	w.data.set(ids[1], func(s *api.State) { s.Status, s.FinishedAt = jobs.Done, &done })
	got, ok := runEvents(t, ch, func(map[int64]agentapi.Run) bool { return false })
	if ok || got[ids[0]].Status != agentapi.StatusDone || got[ids[1]].Status != agentapi.StatusDone {
		t.Errorf("%v %v", ok, got)
	}
}

// GET status surfaces ElevenLabs tier, capabilities and credit counts, plus
// region when a provider connection carries one.
func TestStatusShowsElevenLabsCapabilities(t *testing.T) {
	w := newWorld(t)
	w.connectWith(keys.Connection{
		Provider: catalog.ElevenLabs,
		Last4:    "el99",
		Status:   keys.Valid,
		Capabilities: &keys.Capabilities{
			Tier: "pro", ImageVideo: true, IVC: boolp(true), CreditsUsed: 12000, CreditsLimit: 500000,
		},
	})
	w.connectWith(keys.Connection{
		Provider: catalog.Alibaba,
		Last4:    "al88",
		Status:   keys.Valid,
		Region:   "intl",
	})
	st := status(t, w)
	if len(st.Connections) != 2 {
		t.Fatalf("%+v", st.Connections)
	}
	el := st.Connections[0]
	if el.Provider != agentapi.PayElevenLabs || el.Capabilities == nil ||
		el.Capabilities.Tier != "pro" || !el.Capabilities.ImageVideo || el.Capabilities.IVC == nil || !*el.Capabilities.IVC ||
		el.Capabilities.CreditsUsed != 12000 || el.Capabilities.CreditsLimit != 500000 {
		t.Errorf("elevenlabs connection: %+v", el)
	}
	if al := st.Connections[1]; al.Provider != agentapi.PayAlibaba || al.Region != "intl" || al.Capabilities != nil {
		t.Errorf("alibaba connection: %+v", al)
	}
}
