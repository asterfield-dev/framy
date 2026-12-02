// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// fakeFollow is the fake server's side of following runs, as #94 answers
// it (internal/agent, events.go and runs.go): GET events?ids=, GET
// runs?ids=, GET runs/{id}, GET runs?status=, POST runs/{id}/cancel, and
// the bucket's links to the results. A run moves on along its script, one
// step a poll or a tick of a stream.
type fakeFollow struct {
	// script is the script of every run started from now on; fails its
	// jobs that fail.
	script []string
	fails  map[int]string
	// tick is the time between the steps of a stream; 0 is 2 ms.
	tick time.Duration

	// Knobs.
	// tooManyStreams answers GET events too_many_streams this many times;
	// -1 always.
	tooManyStreams int
	// dropStreams ends this many streams after their first events.
	dropStreams int
	// linkFails answers this many downloads 403, as a link run out.
	linkFails int
	// shortBy says each result is this many bytes longer than it is.
	shortBy int64
	// scanLimit ends a page of GET runs?status= after this many runs.
	scanLimit int
	// afterList runs under the lock after each GET runs?status=.
	afterList func()
	// streamRefusal answers GET events.
	streamRefusal *fakeRefusal
	// failPollsFrom answers GET runs?ids= 503 from this poll on.
	failPollsFrom int
	// stallStreams streams send nothing after their start until closed.
	stallStreams int
	// stallDownloads downloads send half the file, then nothing until
	// closed.
	stallDownloads int
	// downloadDelay is the time before a download answers.
	downloadDelay time.Duration
	// clock, when set, moves on by tickAdvance at each tick of a stream,
	// which then pings every tick: the wait's time passes as the stream
	// goes.
	clock       *fakeClock
	tickAdvance time.Duration

	// What the CLI asked.
	streams   int           // GET events opened
	polls     int           // GET runs?ids=
	gets      int           // GET runs/{id}
	downloads map[int64]int // GET of each file's link
	lists     []string      // the queries of GET runs?status=
	ranges    []string      // the Range of each download that had one
}

func (f *fake) routeFollow(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/agent/v1/events", f.handleEvents)
	mux.HandleFunc("GET /api/agent/v1/runs", f.handleRuns)
	mux.HandleFunc("GET /api/agent/v1/runs/{id}", f.handleRun)
	mux.HandleFunc("POST /api/agent/v1/runs/{id}/cancel", f.handleCancel)
	mux.HandleFunc("GET /files/{id}", f.handleDownload)
}

// addRun puts a run of the person's on the fake, as the site would start
// it: jobs jobs of kind, queued, with a script; it gives its id.
func (f *fake) addRun(kind string, jobs int, script ...string) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs.nextRun++
	id := f.runs.nextRun
	run := agentapi.Run{
		ID: id, Status: agentapi.StatusQueued, Seq: 1, Request: agentapi.RunRequest{Kind: kind, Model: "openai/gpt-image-2.6-flare", Prompt: "a fox"},
		URL: f.srv.URL + "/r/" + strconv.FormatInt(id, 10), CreatedAt: time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC).Add(time.Duration(id) * time.Minute),
	}
	for j := range jobs {
		run.Jobs = append(run.Jobs, agentapi.Job{ID: id + int64(j), Status: agentapi.StatusQueued})
	}
	f.runs.nextRun += int64(jobs - 1)
	f.runs.runs[id] = &fakeRun{run: run, script: script}
	f.runs.order = append(f.runs.order, id)
	return id
}

// findRun is the run with the id, its own or one of its jobs'.
func (f *fake) findRun(id int64) *fakeRun {
	for _, fr := range f.runs.runs {
		if fr.run.ID == id || slices.ContainsFunc(fr.run.Jobs, func(j agentapi.Job) bool { return j.ID == id }) {
			return fr
		}
	}
	return nil
}

// view is the run as the agent API writes it: without its plan, which only
// POST runs carries.
func (fr *fakeRun) view() agentapi.Run {
	r := fr.run
	r.Plan = nil
	return r
}

func jobEnded(status string) bool {
	return status != agentapi.StatusQueued && status != agentapi.StatusRunning
}

// step moves a run one step along its script.
func (f *fake) step(fr *fakeRun) {
	if len(fr.script) == 0 {
		return
	}
	status := fr.script[0]
	fr.script = fr.script[1:]
	r := &fr.run
	for i := range r.Jobs {
		j := &r.Jobs[i]
		if jobEnded(j.Status) {
			continue
		}
		switch {
		case status == agentapi.StatusDone && fr.fails[i] == agentapi.ErrExpired:
			j.Status = agentapi.StatusExpired
			j.Error = &agentapi.Error{Code: agentapi.ErrExpired, Message: "the provider did not finish in time"}
		case status == agentapi.StatusDone && fr.fails[i] != "":
			j.Status = agentapi.StatusFailed
			j.Error = &agentapi.Error{Code: fr.fails[i], Message: "the provider refused the job"}
		case status == agentapi.StatusDone:
			j.Status = status
			j.Results = []agentapi.File{f.resultFile(r.Request.Kind)}
			cost := 0.04
			j.Charge = &agentapi.Charge{Source: agentapi.PayOpenRouter, Last4: "x7Qk", Kind: agentapi.ChargeBilled, USD: &cost, Label: "$0.04"}
		default:
			j.Status = status
		}
	}
	f.settle(fr)
}

// settle sums a run up from its jobs, as #92's view does.
func (f *fake) settle(fr *fakeRun) {
	r := &fr.run
	r.Seq++
	r.Results = nil
	var queued, done, cancelled, ended int
	var charge *agentapi.Charge
	for _, j := range r.Jobs {
		for _, res := range j.Results {
			res.N = len(r.Results) + 1
			r.Results = append(r.Results, res)
		}
		switch j.Status {
		case agentapi.StatusQueued:
			queued++
		case agentapi.StatusDone:
			done++
		case agentapi.StatusCancelled:
			cancelled++
		}
		if jobEnded(j.Status) {
			ended++
		}
		if j.Charge != nil {
			if charge == nil {
				c := *j.Charge
				c.USD = new(float64)
				charge = &c
			}
			*charge.USD += *j.Charge.USD
			charge.Label = usd(*charge.USD)
		}
	}
	n := len(r.Jobs)
	switch {
	case queued == n:
		r.Status = agentapi.StatusQueued
	case ended < n:
		r.Status = agentapi.StatusRunning
	case done == n:
		r.Status = agentapi.StatusDone
	case done > 0:
		r.Status = agentapi.StatusPartial
	case cancelled == n:
		r.Status = agentapi.StatusCancelled
	default:
		r.Status = agentapi.StatusFailed
	}
	if ended == n {
		at := time.Date(2026, 12, 1, 12, 1, 0, 0, time.UTC)
		r.FinishedAt = &at
		r.Charge = charge
		if r.Request.Continue != nil && done > 0 && r.Joined == nil {
			j := f.resultFile(agentapi.KindVideo)
			r.Joined = &j
		}
		if len(r.Results) == 0 {
			for _, j := range r.Jobs {
				if j.Error != nil {
					e := *j.Error
					r.Error = &e
					break
				}
			}
		}
	}
}

// resultFile is a new result of kind with its link.
func (f *fake) resultFile(kind string) agentapi.File {
	ct := "image/png"
	if kind == agentapi.KindVideo {
		ct = "video/mp4"
	}
	data := []byte(fmt.Sprintf("result %d of the fake", f.runs.nextFile+1))
	id := f.newFile(ct, data)
	return agentapi.File{ID: id, ContentType: ct, Bytes: int64(len(data)) + f.runs.shortBy, Width: 64, Height: 64,
		URL: f.srv.URL + "/files/" + strconv.FormatInt(id, 10) + "?X-Amz-Signature=secret"}
}

// parseIDs reads ids=, as the server does.
func fakeIDs(s string) ([]int64, bool) {
	var ids []int64
	for _, p := range strings.Split(s, ",") {
		id, err := strconv.ParseInt(p, 10, 64)
		if err != nil || id <= 0 {
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, len(ids) > 0 && len(ids) <= agentapi.MaxRunIDs
}

// runsOf are the runs of the ids, each once.
func (f *fake) runsOf(ids []int64) []*fakeRun {
	var out []*fakeRun
	for _, id := range ids {
		if fr := f.findRun(id); fr != nil && !slices.Contains(out, fr) {
			out = append(out, fr)
		}
	}
	return out
}

func (f *fake) handleEvents(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	if !f.person(w, r) {
		f.mu.Unlock()
		return
	}
	ids, ok := fakeIDs(r.URL.Query().Get("ids"))
	if !ok {
		f.mu.Unlock()
		reply(w, http.StatusBadRequest, agentapi.Error{Code: agentapi.ErrBadRequest, Field: "ids"})
		return
	}
	if f.runs.streamRefusal != nil {
		refusal := *f.runs.streamRefusal
		f.mu.Unlock()
		refusal.write(w)
		return
	}
	if n := f.runs.tooManyStreams; n != 0 {
		if n > 0 {
			f.runs.tooManyStreams--
		}
		f.mu.Unlock()
		(&fakeRefusal{status: http.StatusTooManyRequests, body: agentapi.Error{Code: agentapi.ErrTooManyStreams}, after: 5 * time.Second}).write(w)
		return
	}
	runs := f.runsOf(ids)
	if len(runs) == 0 {
		f.mu.Unlock()
		reply(w, http.StatusNotFound, agentapi.Error{Code: agentapi.ErrNotFound, Message: "none of these runs is yours"})
		return
	}
	f.runs.streams++
	drop := f.runs.dropStreams > 0
	if drop {
		f.runs.dropStreams--
	}
	stall := f.runs.stallStreams > 0
	if stall {
		f.runs.stallStreams--
	}
	tick := cmpOr(f.runs.tick, 2*time.Millisecond)
	clock, advance := f.runs.clock, f.runs.tickAdvance
	f.mu.Unlock()

	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flush := func(s string) bool {
		if _, err := fmt.Fprint(w, s); err != nil {
			return false
		}
		w.(http.Flusher).Flush()
		return true
	}
	if !flush("retry: 3000\n\n") {
		return
	}
	if stall {
		// A connection that died on the way: nothing more comes.
		<-r.Context().Done()
		return
	}
	sent := map[int64]int64{}
	for n := 0; ; n++ {
		var b strings.Builder
		all := true
		f.mu.Lock()
		for _, fr := range runs {
			v := fr.view()
			if v.Seq > sent[v.ID] {
				fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", agentapi.EventRun, mustJSON(v))
				sent[v.ID] = v.Seq
			}
			if v.FinishedAt == nil {
				all = false
			}
		}
		f.mu.Unlock()
		if n%3 == 2 || clock != nil {
			b.WriteString(": ping\n\n")
		}
		if !flush(b.String()) || all || drop {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(tick):
		}
		if clock != nil {
			clock.advance(advance)
		}
		f.mu.Lock()
		for _, fr := range runs {
			f.step(fr)
		}
		f.mu.Unlock()
	}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func cmpOr[T comparable](a, b T) T {
	var zero T
	if a != zero {
		return a
	}
	return b
}

// handleRuns is GET runs?ids= (each poll moves the runs a step) and GET
// runs?status=&limit=&before=.
func (f *fake) handleRuns(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.person(w, r) {
		return
	}
	q := r.URL.Query()
	if !q.Has("ids") {
		f.listRuns(w, r)
		return
	}
	ids, ok := fakeIDs(q.Get("ids"))
	if !ok {
		reply(w, http.StatusBadRequest, agentapi.Error{Code: agentapi.ErrBadRequest, Field: "ids"})
		return
	}
	f.runs.polls++
	if f.runs.failPollsFrom > 0 && f.runs.polls >= f.runs.failPollsFrom {
		reply(w, http.StatusServiceUnavailable, agentapi.Error{Code: agentapi.ErrUnavailable, Message: "framy is restarting"})
		return
	}
	out := agentapi.Runs{Runs: []agentapi.Run{}}
	for _, fr := range f.runsOf(ids) {
		if f.runs.polls > 1 {
			f.step(fr)
		}
		out.Runs = append(out.Runs, fr.view())
	}
	reply(w, http.StatusOK, out)
}

func (f *fake) listRuns(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f.runs.lists = append(f.runs.lists, q.Encode())
	limit := 20
	if s := q.Get("limit"); s != "" {
		limit, _ = strconv.Atoi(s)
	}
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	status := q.Get("status")
	out := agentapi.Runs{Runs: []agentapi.Run{}}
	scanned := 0
	for i := len(f.runs.order) - 1; i >= 0; i-- {
		id := f.runs.order[i]
		if before > 0 && id >= before {
			continue
		}
		if len(out.Runs) == limit {
			out.Before = out.Runs[len(out.Runs)-1].ID
			break
		}
		if f.runs.scanLimit > 0 && scanned == f.runs.scanLimit {
			// The page ends early, at the run it scanned last.
			out.Before = f.runs.order[i+1]
			break
		}
		scanned++
		v := f.runs.runs[id].view()
		if status == "" || v.Status == status {
			out.Runs = append(out.Runs, v)
		}
	}
	reply(w, http.StatusOK, out)
	if f.runs.afterList != nil {
		f.runs.afterList()
	}
}

func (f *fake) handleRun(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.person(w, r) {
		return
	}
	f.runs.gets++
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	fr := f.findRun(id)
	if fr == nil {
		reply(w, http.StatusNotFound, agentapi.Error{Code: agentapi.ErrNotFound, Message: fmt.Sprintf("run %d is not one of yours", id)})
		return
	}
	reply(w, http.StatusOK, fr.view())
}

// handleCancel cancels a run's queued jobs; a run none of whose jobs could
// be cancelled because they run is job_running.
func (f *fake) handleCancel(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.person(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	fr := f.findRun(id)
	if fr == nil {
		reply(w, http.StatusNotFound, agentapi.Error{Code: agentapi.ErrNotFound, Message: fmt.Sprintf("run %d is not one of yours", id)})
		return
	}
	cancelled, running := 0, 0
	for i := range fr.run.Jobs {
		switch j := &fr.run.Jobs[i]; j.Status {
		case agentapi.StatusQueued:
			j.Status = agentapi.StatusCancelled
			j.Error = &agentapi.Error{Code: agentapi.ErrCancelled, Message: "the job was cancelled"}
			cancelled++
		case agentapi.StatusRunning:
			running++
		}
	}
	if cancelled == 0 && running > 0 {
		reply(w, http.StatusConflict, agentapi.Error{Code: agentapi.ErrJobRunning, Message: "the run's jobs are running and cannot be stopped; they end on their own"})
		return
	}
	if cancelled > 0 {
		f.settle(fr)
	}
	reply(w, http.StatusOK, fr.view())
}

// handleDownload is the bucket: a file by its signed link, no token, and
// the bytes from a Range's first on.
func (f *fake) handleDownload(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	f.runs.downloads[id]++
	file, ok := f.runs.files[id]
	fails := f.runs.linkFails > 0
	if fails {
		f.runs.linkFails--
	}
	stall := f.runs.stallDownloads > 0 && ok && !fails
	if stall {
		f.runs.stallDownloads--
	}
	rng := r.Header.Get("Range")
	if rng != "" {
		f.runs.ranges = append(f.runs.ranges, rng)
	}
	delay := f.runs.downloadDelay
	f.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	switch {
	case r.Header.Get("Authorization") != "":
		http.Error(w, "a presigned link takes no token", http.StatusBadRequest)
		return
	case !ok:
		http.Error(w, "<Error><Code>NoSuchKey</Code></Error>", http.StatusNotFound)
		return
	case fails || r.URL.Query().Get("X-Amz-Signature") == "":
		http.Error(w, "<Error><Code>AccessDenied</Code><Message>Request has expired</Message></Error>", http.StatusForbidden)
		return
	}
	data, from := file.data, 0
	if v, ok := strings.CutPrefix(rng, "bytes="); ok {
		first, _, _ := strings.Cut(v, "-")
		n, err := strconv.Atoi(first)
		if err != nil || n >= len(data) {
			w.Header().Set("Content-Range", "bytes */"+strconv.Itoa(len(data)))
			http.Error(w, "<Error><Code>InvalidRange</Code></Error>", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		from = n
	}
	w.Header().Set("Content-Type", file.contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)-from))
	if from > 0 {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(data)-1, len(data)))
		w.WriteHeader(http.StatusPartialContent)
	}
	if stall {
		_, _ = w.Write(data[from : from+(len(data)-from)/2])
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		return
	}
	_, _ = w.Write(data[from:])
}
