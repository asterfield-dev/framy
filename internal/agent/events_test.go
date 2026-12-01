// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"bufio"
	"encoding/json"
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
	if _, page := list("status=done"); !slices.Equal(idsOf(page), []int64{older}) {
		t.Errorf("done: %v", idsOf(page))
	}
	if _, page := list("status=failed"); len(page.Runs) != 0 {
		t.Errorf("failed: %v", idsOf(page))
	}
	for _, q := range []string{"status=lost", "limit=51", "limit=0", "before=x"} {
		if code, _ := list(q); code != http.StatusBadRequest && code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d", q, code)
		}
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
	code, body := w.do(http.MethodGet, agentapi.PathPrefix+"status", nil)
	var st agentapi.Status
	if err := json.Unmarshal(body, &st); err != nil || code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	if st.UserID != 7 || st.Name != "Ada" || st.Pay != agentapi.PayAuto || st.FreeImages.Used != 2 || st.FreeImages.Left != st.FreeImages.Limit-2 ||
		st.FreeVideos.Used != 1 || st.FreeImages.WindowSeconds <= 0 {
		t.Errorf("%+v", st)
	}
	if len(st.Connections) != 1 || st.Connections[0].SpentUSD != 4.25 || st.Connections[0].Spent30d != 1.5 ||
		st.Connections[0].Last4 != "xope" || st.Connections[0].LeftUSD != nil {
		t.Errorf("%+v", st.Connections)
	}
	if code, _ := w.do(http.MethodGet, agentapi.PathPrefix+"status", nil, "X-Person", ""); code != http.StatusUnauthorized {
		t.Errorf("nobody: %d", code)
	}
}
