// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// fakeRuns is the fake server's side of runs: the uploads of pictures and
// clips on the site's routes, the bucket a clip is put in, and POST runs as
// #92 answers it (internal/agent, runs.go).
type fakeRuns struct {
	nextFile int64
	nextRun  int64
	files    map[int64]fakeFile
	// tokens are the clips' uploads: what was put under each.
	tokens map[string][]byte
	tasks  map[string]int64 // a clip's task: its file once taken
	runs   map[int64]*fakeRun
	order  []int64 // runs, oldest first
	keys   map[string]int64

	// What the CLI sent.
	pictures []string // content types of POST /api/uploads
	clipAsks []int64  // the bytes of each POST /api/videos/uploads
	puts     []string // "content-type length authorization" of each PUT
	takes    int      // POST /api/videos
	starts   []agentapi.RunRequest
	runKeys  []string

	// Knobs.
	// busy answers POST /api/videos busy this many times.
	busy int
	// putStatus answers the bucket's PUT; 0 is 200.
	putStatus int
	// taskError ends a clip's task with this error, answered with its
	// status by GET /api/videos/{task}.
	taskError *fakeRefusal
	// maxClip is the most bytes of a clip; more is 413 too_large.
	maxClip int64
	// startRefusal answers POST runs with this refusal, once refuseAfter
	// runs were started.
	startRefusal *fakeRefusal
	refuseAfter  int
	// startDrop starts the run, or finds the one its key started, and
	// closes the connection unanswered, every time.
	startDrop bool
	// dearerOnFiles is the price of a plan whose inputs are all uploaded
	// files, where the plan of the same run with local files is the
	// card's: a clip whose length only framy can read.
	dearerOnFiles float64
	// payer, when set, pays every plan from now on.
	payer *agentapi.Payer
	// planRefusal is why every plan would be refused now.
	planRefusal *agentapi.Error
	// payerForMany pays the plan of a run of several results, where one
	// result is paid by the payer: the free allowance with fewer slots
	// than results.
	payerForMany *agentapi.Payer
	// manyDiscount takes this share off each result of a run of several, as
	// a card that prices a count differently does.
	manyDiscount float64
	// estimate, when set, prices every plan from now on.
	estimate *agentapi.Estimate
	// afterUpload runs after each picture is uploaded, outside the lock.
	afterUpload func()
	// taskID answers POST /api/videos with this task id.
	taskID string

	fakeFollow
}

// fakeFile is a file of the person's on the fake.
type fakeFile struct {
	contentType string
	data        []byte
}

// fakeRefusal is an answer of framy's that is not a 2xx.
type fakeRefusal struct {
	status int
	body   agentapi.Error
	after  time.Duration // Retry-After
}

func (r *fakeRefusal) write(w http.ResponseWriter) {
	if r.after > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(r.after.Seconds())))
	}
	if r.body.Message == "" {
		r.body.Message = "refused by the fake"
	}
	reply(w, r.status, r.body)
}

// fakeRun is a run on the fake.
type fakeRun struct {
	run agentapi.Run
	// script are the statuses its jobs take, one a step: a poll of GET
	// runs?ids= or a tick of GET events (fake_follow_test.go).
	script []string
	// fails are the codes of the jobs, by their index, that fail where the
	// others are done.
	fails map[int]string
}

func newFakeRuns() *fakeRuns {
	return &fakeRuns{
		nextFile: 100, nextRun: 812,
		files: map[int64]fakeFile{}, tokens: map[string][]byte{}, tasks: map[string]int64{},
		runs: map[int64]*fakeRun{}, keys: map[string]int64{},
		maxClip:    100 << 20,
		fakeFollow: fakeFollow{script: []string{agentapi.StatusRunning, agentapi.StatusDone}, downloads: map[int64]int{}},
	}
}

// adjust is the knobs' change of a plan.
func (r *fakeRuns) adjust(p *agentapi.Plan, req agentapi.RunRequest) {
	if r.payer != nil {
		p.Payer = *r.payer
	}
	if n, _ := req.Fields[agentapi.FieldCount].(float64); r.payerForMany != nil && n > 1 {
		p.Payer = *r.payerForMany
	}
	if n, _ := req.Fields[agentapi.FieldCount].(float64); r.manyDiscount > 0 && n > 1 {
		k := n * (1 - r.manyDiscount)
		e := &p.Estimate
		e.USD, e.MaxUSD, e.Shown = e.USD*k, e.MaxUSD*k, e.Shown*k
		e.Label = usd(e.Shown)
	}
	if r.planRefusal != nil {
		e := *r.planRefusal
		p.Refusal = &e
	}
	if r.estimate != nil {
		p.Estimate = *r.estimate
	}
	if r.dearerOnFiles > 0 && len(req.Inputs) > 0 && !slices.ContainsFunc(req.Inputs, func(in agentapi.Input) bool { return in.File == 0 }) {
		v := r.dearerOnFiles
		p.Estimate = agentapi.Estimate{Kind: agentapi.EstimateExact, USD: v, MaxUSD: v, Shown: v, Label: usd(v)}
	}
}

func (f *fake) routeRuns(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/uploads", f.handleUpload)
	mux.HandleFunc("POST /api/videos/uploads", f.handleClipUpload)
	mux.HandleFunc("PUT /bucket/{token}", f.handlePut)
	mux.HandleFunc("POST /api/videos", f.handleTake)
	mux.HandleFunc("GET /api/videos/{task}", f.handleTask)
	mux.HandleFunc("POST /api/agent/v1/runs", f.handleStart)
	f.routeFollow(mux)
}

// person answers 401 for a request without a token the fake knows.
func (f *fake) person(w http.ResponseWriter, r *http.Request) bool {
	if !f.signedIn(r) {
		reply(w, http.StatusUnauthorized, map[string]string{"error": agentapi.ErrSignIn})
		return false
	}
	return true
}

func (f *fake) newFile(contentType string, data []byte) int64 {
	f.runs.nextFile++
	f.runs.files[f.runs.nextFile] = fakeFile{contentType: contentType, data: data}
	return f.runs.nextFile
}

func (f *fake) handleUpload(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.person(w, r) {
		return
	}
	data, _ := io.ReadAll(r.Body)
	ct := http.DetectContentType(data)
	f.runs.pictures = append(f.runs.pictures, r.Header.Get("Content-Type"))
	if !strings.HasPrefix(ct, "image/") {
		reply(w, http.StatusUnsupportedMediaType, map[string]string{"error": "unsupported_type", "message": "send a picture"})
		return
	}
	id := f.newFile(ct, data)
	reply(w, http.StatusCreated, map[string]any{"id": id, "content_type": ct, "bytes": len(data), "width": 64, "height": 64})
	if after := f.runs.afterUpload; after != nil {
		f.mu.Unlock()
		after()
		f.mu.Lock()
	}
}

func (f *fake) handleClipUpload(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.person(w, r) {
		return
	}
	var req struct{ Bytes int64 }
	_ = json.NewDecoder(r.Body).Decode(&req)
	f.runs.clipAsks = append(f.runs.clipAsks, req.Bytes)
	if req.Bytes > f.runs.maxClip {
		reply(w, http.StatusRequestEntityTooLarge, map[string]any{"error": agentapi.ErrTooLarge, "message": "the clip is too big", "max_bytes": f.runs.maxClip})
		return
	}
	token := fmt.Sprintf("%032x", len(f.runs.clipAsks))
	// The link is the bucket's, signed in its query.
	reply(w, http.StatusCreated, map[string]any{"token": token, "url": f.srv.URL + "/bucket/" + token + "?X-Amz-Signature=secret", "max_bytes": f.runs.maxClip, "max_seconds": 60})
}

func (f *fake) handlePut(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs.puts = append(f.runs.puts, fmt.Sprintf("%s %d %s", r.Header.Get("Content-Type"), r.ContentLength, r.Header.Get("Authorization")))
	if f.runs.putStatus != 0 {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(f.runs.putStatus)
		_, _ = w.Write([]byte("<Error><Code>AccessDenied</Code></Error>"))
		return
	}
	f.runs.tokens[r.PathValue("token")] = data
	w.WriteHeader(http.StatusOK)
}

func (f *fake) handleTake(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.person(w, r) {
		return
	}
	f.runs.takes++
	if f.runs.busy > 0 {
		f.runs.busy--
		(&fakeRefusal{status: http.StatusServiceUnavailable, body: agentapi.Error{Code: agentapi.ErrBusy}, after: 10 * time.Second}).write(w)
		return
	}
	var req struct{ Upload string }
	_ = json.NewDecoder(r.Body).Decode(&req)
	data, ok := f.runs.tokens[req.Upload]
	if !ok {
		reply(w, http.StatusNotFound, map[string]string{"error": "no_upload", "message": "nothing was put under that token"})
		return
	}
	task := "task-" + req.Upload
	ct := http.DetectContentType(data)
	if strings.HasPrefix(string(data[min(4, len(data)):]), "ftyp") {
		ct = "video/mp4"
	}
	f.runs.tasks[task] = f.newFile(ct, data)
	if f.runs.taskID != "" {
		task = f.runs.taskID
	}
	reply(w, http.StatusAccepted, map[string]string{"task": task, "status": "processing"})
}

func (f *fake) handleTask(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.person(w, r) {
		return
	}
	id, ok := f.runs.tasks[r.PathValue("task")]
	switch {
	case !ok:
		reply(w, http.StatusNotFound, map[string]string{"error": agentapi.ErrNotFound})
	case f.runs.taskError != nil:
		f.runs.taskError.write(w)
	default:
		file := f.runs.files[id]
		reply(w, http.StatusOK, map[string]any{"task": r.PathValue("task"), "status": "done",
			"file": map[string]any{"id": id, "content_type": file.contentType, "bytes": len(file.data), "seconds": 4.2}})
	}
}

// handleStart is POST runs as #92 answers it: the same key answers the run
// it started, without its plan; a run whose inputs are not the person's
// files is refused; a run on a key must carry what it was shown, and a
// plan that changed since is refused with the plan as it is now.
func (f *fake) handleStart(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	if !f.person(w, r) {
		f.mu.Unlock()
		return
	}
	key := r.Header.Get("Idempotency-Key")
	f.runs.runKeys = append(f.runs.runKeys, key)
	if key == "" {
		f.mu.Unlock()
		reply(w, http.StatusBadRequest, agentapi.Error{Code: agentapi.ErrBadRequest, Field: "Idempotency-Key", Message: "send an Idempotency-Key"})
		return
	}
	if id, ok := f.runs.keys[key]; ok {
		run := f.runs.runs[id].run
		run.Plan = nil
		drop := f.runs.startDrop
		f.mu.Unlock()
		if drop {
			hangUp(w)
			return
		}
		w.Header().Set("Idempotent-Replayed", "true")
		reply(w, http.StatusAccepted, agentapi.Runs{Runs: []agentapi.Run{run}})
		return
	}
	var req agentapi.RunRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		f.mu.Unlock()
		reply(w, http.StatusBadRequest, agentapi.Error{Code: agentapi.ErrBadRequest, Message: err.Error()})
		return
	}
	f.runs.starts = append(f.runs.starts, req)
	if e := f.runs.startRefusal; e != nil && len(f.runs.starts) > f.runs.refuseAfter {
		f.mu.Unlock()
		e.write(w)
		return
	}
	for i, in := range req.Inputs {
		if _, ok := f.runs.files[in.File]; !ok || in.Meta != nil {
			f.mu.Unlock()
			reply(w, http.StatusBadRequest, agentapi.Error{Code: agentapi.ErrBadRequest, Field: fmt.Sprintf("inputs[%d].file", i), Message: "a run takes uploaded files"})
			return
		}
	}
	plan, refusal := f.planOf(req, req.Model)
	if refusal != nil {
		f.mu.Unlock()
		reply(w, http.StatusBadRequest, refusal)
		return
	}
	if e := unseen(plan, req.Shown); e != nil {
		f.mu.Unlock()
		reply(w, http.StatusConflict, e)
		return
	}
	f.runs.nextRun++
	id := f.runs.nextRun
	run := agentapi.Run{
		ID: id, Status: agentapi.StatusQueued, Seq: 1, Request: req, Plan: &plan,
		URL: f.srv.URL + "/r/" + strconv.FormatInt(id, 10), CreatedAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
	}
	for j := range max(plan.Jobs, 1) {
		run.Jobs = append(run.Jobs, agentapi.Job{ID: id + int64(j), Status: agentapi.StatusQueued})
	}
	f.runs.nextRun += int64(len(run.Jobs) - 1)
	f.runs.runs[id] = &fakeRun{run: run, script: slices.Clone(f.runs.script), fails: f.runs.fails}
	f.runs.order = append(f.runs.order, id)
	f.runs.keys[key] = id
	drop := f.runs.startDrop
	f.mu.Unlock()
	if drop {
		hangUp(w)
		return
	}
	reply(w, http.StatusAccepted, agentapi.Runs{Runs: []agentapi.Run{run}})
}

// hangUp closes the connection unanswered.
func hangUp(w http.ResponseWriter) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err == nil {
		conn.Close()
	}
}

// unseen is the server's check of what the run was shown (#92, runs.go).
func unseen(plan agentapi.Plan, shown *agentapi.Shown) *agentapi.Error {
	if shown != nil && (shown.Source != plan.Payer.Source || shown.Offer != plan.Payer.Offer || shown.Last4 != plan.Payer.Last4) {
		return &agentapi.Error{Code: agentapi.ErrPayerChanged, Message: "the run would now be paid by " + plan.Payer.Source, Plan: &plan}
	}
	if plan.Payer.Source == agentapi.PayFree || plan.Estimate.Kind == agentapi.EstimateUnknown {
		return nil
	}
	if shown == nil || (plan.Estimate.Shown > shown.USD && usd(plan.Estimate.Shown) != usd(shown.USD)) {
		return &agentapi.Error{Code: agentapi.ErrPriceChanged, Message: "the price is now " + plan.Estimate.Label, Plan: &plan}
	}
	return nil
}
