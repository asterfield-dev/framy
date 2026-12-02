// SPDX-License-Identifier: Apache-2.0
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/db"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/keys"
	"github.com/asterfield-dev/framy/internal/metrics"
	"github.com/asterfield-dev/framy/internal/price"
)

// The site's job path as the agent API (internal/agent) takes it. The agent
// API turns a run in the vocabulary of fields into the composer's own
// request, and from there the run is priced, checked and queued by the
// code of POST /api/quote, POST /api/jobs and POST /api/batches, so the
// same choices cost the same and send the same on every surface
// (docs/agents.md, Runs).

// RunSpec is one run as the composer asks for it.
type RunSpec struct {
	// Offer is the id of an offer in the catalog.
	Offer  string
	Prompt string
	// Settings are the offer's own, as far as the run sets them; framy fills
	// the rest as it does for the site (catalog.Fill, or the free plan's).
	Settings map[string]any
	// Inputs are ids of the person's files, in the order the run takes
	// them: the frames first. Files are files not uploaded yet, by what a
	// client read of them, for a quote only.
	Inputs []int64
	Files  []FileMeta
	// Free: the free allowance pays; otherwise the person's own key at the
	// offer's provider.
	Free bool
	// Continues is a job of the person's whose video the run goes on from, 0
	// for none.
	Continues int64
	// CustomVoice is a voice the person keeps that a voice run speaks with,
	// 0 for none; VoiceConsent the version of the wording they confirmed
	// (createRequest).
	CustomVoice  int64
	VoiceConsent string
}

// item is the run as POST /api/quote takes it.
func (s RunSpec) item() quoteItem {
	pay := payKey
	if s.Free {
		pay = payFree
	}
	return quoteItem{Offer: s.Offer, Pay: pay, Prompt: s.Prompt, Settings: s.Settings, Inputs: s.Inputs, Files: s.Files, Continues: s.Continues, CustomVoice: s.CustomVoice}
}

// FileMeta is what a client read of a file before uploading it.
type FileMeta = fileMeta

// Problem says what is wrong with f, "" when nothing is.
func (f FileMeta) Problem() string {
	_, msg := f.problem()
	return msg
}

// Data is what the API reads of the job and asset rows: the pool's, unless
// WithData gives another.
type Data = data

// WithData is cfg reading the job and asset rows from d instead of the
// pool, for the tests of a package that builds on the API.
func WithData(cfg Config, d Data) Config {
	cfg.data = d
	return cfg
}

// Changed wakes the streams that follow job, as the listener does on a
// notice of its change: for the tests of a package that builds on the API
// with Data of its own, which no listener follows.
func (a *API) Changed(job int64) { a.hub.notify(job) }

// Refusal is an answer of the site's API that is not a success: a status,
// a code, a message and the fields the code names.
type Refusal = apiError

// Status is the HTTP status of the answer.
func (e *apiError) Status() int { return e.status }

// Code is the error code, as in {"error": code}.
func (e *apiError) Code() string { return e.code }

// RetryAfter is the wait Retry-After says, 0 for none.
func (e *apiError) RetryAfter() time.Duration { return e.retryAfter }

// JSON is the body of the answer, as the site writes it.
func (e *apiError) JSON() []byte {
	body := map[string]any{"error": e.code, "message": e.message}
	for k, v := range e.extra {
		body[k] = v
	}
	b, err := json.Marshal(body)
	if err != nil {
		b, _ = json.Marshal(map[string]any{"error": e.code, "message": e.message})
	}
	return b
}

// Quoted is one run priced and checked as POST /api/quote prices and checks
// it, in USD.
type Quoted struct {
	Model    catalog.Model
	Offer    catalog.Offer
	Estimate price.Estimate
	// Settings are the ones the run would go with, the continuation's
	// setting left out.
	Settings map[string]any
	// Inputs are the person's kept files the run takes, as found.
	Inputs []InputAsset
	// Refusal is why POST /api/jobs would refuse the run now; nil when it
	// would go. An offer not offered now is refused as unknown_offer, and
	// nothing else of Quoted is then set.
	Refusal *Refusal
}

// QuoteRuns prices and checks runs of a signed-in person as POST
// /api/quote does, with one read of their files and keys for all of them.
// An error is framy's own, logged already.
func (a *API) QuoteRuns(r *http.Request, user int64, specs []RunSpec) ([]Quoted, error) {
	items := make([]quoteItem, len(specs))
	for i, s := range specs {
		items[i] = s.item()
	}
	rd, err := a.quoteReads(r, user, items)
	if err != nil {
		return nil, a.internalError(r, err)
	}
	out := make([]Quoted, len(items))
	for i, it := range items {
		one, fatal := a.quoteOne(r, user, rd, it)
		if fatal != nil {
			return nil, fatal
		}
		out[i] = Quoted{Model: one.m, Offer: one.offer, Estimate: one.est, Inputs: one.inputs, Refusal: one.refusal}
		if one.found {
			out[i].Settings = withoutContinuation(one.settings)
		}
	}
	return out, nil
}

// Error makes a Refusal an error, for one that stands for framy's own
// failure.
func (e *apiError) Error() string { return e.code + ": " + e.message }

// Run is a run of the agent API (docs/agents.md, Runs) as the job table
// has it. The jobs of one POST runs are surface cli and share a batch, and
// only such a batch is one run; any other job, a site press of several
// models included, is a run of its own.
type Run struct {
	// ID is the run's first job's id, deleted or not, so it stays the
	// run's while any job of it is kept.
	ID int64
	// Seq sums the event_seq of every job of the run, deleted ones too, so
	// it only grows.
	Seq int64
	// Jobs are the jobs the person has not deleted, in order.
	Jobs []State
}

// GroupRuns are the runs ids find among all, the jobs read for them in
// order of id, deleted ones marked: each id that is a job of the person's
// finds its run; a run every job of which was deleted is found by none,
// and a chat's draft is not a run.
func GroupRuns(all []State, ids []int64) map[int64]Run {
	byID := make(map[int64]State, len(all))
	batches := map[string][]State{}
	for _, s := range all {
		byID[s.ID] = s
		if s.Surface == string(jobs.CLI) && s.Batch != "" {
			batches[s.Batch] = append(batches[s.Batch], s)
		}
	}
	out := make(map[int64]Run, len(ids))
	for _, id := range ids {
		s, ok := byID[id]
		if !ok || s.Status == jobs.Draft {
			// A chat's preview waiting for Generate is not a run yet.
			continue
		}
		members := []State{s}
		if s.Surface == string(jobs.CLI) && s.Batch != "" {
			members = batches[s.Batch]
		}
		run := Run{ID: members[0].ID}
		for _, m := range members {
			run.Seq += m.Seq
			if !m.Deleted {
				run.Jobs = append(run.Jobs, m)
			}
		}
		if len(run.Jobs) > 0 {
			out[id] = run
		}
	}
	return out
}

// Runs are the runs of the person's that ids find, by id (GroupRuns), read
// at once: the jobs, then their files.
func (a *API) Runs(ctx context.Context, user int64, ids []int64) (map[int64]Run, error) {
	return a.data.Runs(ctx, user, ids)
}

// Files are the person's files among ids, in the order of ids; fewer when
// some are not theirs or do not exist.
func (a *API) Files(ctx context.Context, user int64, ids []int64) ([]InputAsset, error) {
	return a.data.Inputs(ctx, user, ids)
}

// Job is a job of the person's: ErrNotFound for anyone else's and for one
// they deleted.
func (a *API) Job(ctx context.Context, user, id int64) (State, error) {
	return a.data.State(ctx, user, id)
}

// Press is the jobs of the batch job id is part of, in order, for its
// owner; empty for a job of no batch.
func (a *API) Press(ctx context.Context, user, id int64) ([]State, error) {
	return a.data.Batch(ctx, user, id)
}

// KeptVoice is the provider of a voice the person keeps, which a run names
// as custom_voice, or the refusal of one that is not theirs or has expired,
// as GET /api/voices no longer lists it.
func (a *API) KeptVoice(ctx context.Context, user, id int64) (string, *Refusal, error) {
	if a.cfg.Voices == nil {
		return "", voicesOff(), nil
	}
	list, err := a.cfg.Voices.List(ctx, user)
	if err != nil {
		return "", nil, err
	}
	for _, v := range list {
		if v.ID == id {
			return v.Provider, nil, nil
		}
	}
	return "", newError(http.StatusNotFound, codeVoiceNotFound, "no such voice of yours, or it expired"), nil
}

// ContinuationOf is a job of the person's as a run that goes on from it
// sees it: ErrNotFound for anyone else's.
func (a *API) ContinuationOf(ctx context.Context, user, id int64) (Continuation, error) {
	return a.data.Continuation(ctx, user, id)
}

// create is the run as POST /api/jobs takes it.
func (s RunSpec) create() createRequest {
	pay := payKey
	if s.Free {
		pay = payFree
	}
	return createRequest{Offer: s.Offer, Prompt: s.Prompt, Settings: maps.Clone(s.Settings), Inputs: s.Inputs, Pay: pay, Continues: s.Continues,
		CustomVoice: s.CustomVoice, VoiceConsent: s.VoiceConsent}
}

// Prepared is a job of a run checked and priced as POST /api/jobs checks
// and prices one, ready to queue.
type Prepared struct{ p prepared }

// Estimate is the price the job is queued with.
func (p Prepared) Estimate() price.Estimate { return *p.p.n.Estimate }

// Settings are the ones the job goes with.
func (p Prepared) Settings() map[string]any { return p.p.n.Settings }

// Offer is the offer the job runs on.
func (p Prepared) Offer() catalog.Offer { return p.p.offer }

// PrepareRun checks and prices each job of a run as POST /api/jobs checks
// and prices one: checkCreate, then prepare. A refusal is the site's
// answer to the first job it would refuse.
func (a *API) PrepareRun(r *http.Request, user int64, specs []RunSpec) ([]Prepared, *Refusal, error) {
	conns := &connList{}
	out := make([]Prepared, len(specs))
	for i, s := range specs {
		req := s.create()
		if e := checkCreate("", req); e != nil {
			return nil, e, nil
		}
		p, aerr, err := a.prepare(r, user, req, conns)
		if err != nil || aerr != nil {
			return nil, aerr, err
		}
		out[i] = Prepared{p}
	}
	return out, nil, nil
}

// RunKey is the dedupe key of the first job of the run a person's
// Idempotency-Key starts through the agent API; the n-th job's has n in
// place of 0. "#" is not a character of a key, so no other request's key
// is one of these.
func RunKey(user int64, key string) string {
	return "agent:" + strconv.FormatInt(user, 10) + ":" + key + "#0"
}

// IdempotencyKey reports whether key is one a client may send.
func IdempotencyKey(key string) bool { return idempotencyKey.MatchString(key) }

// ByKey is the job a dedupe key started, if any.
func (a *API) ByKey(ctx context.Context, key string) (int64, bool, error) {
	return a.data.ByKey(ctx, key)
}

// StartRun queues the jobs of a run in one transaction, all or none, as one
// batch of surface cli: the jobs of one POST runs of the agent API, which
// docs/agents.md, Runs, calls a run. key is the run's Idempotency-Key, and
// digest the digest of its request, kept on each job; a run the key
// started already is answered with its jobs, created false. A
// refusal of the queue or the free allowance comes back as a *Refusal.
func (a *API) StartRun(ctx context.Context, user int64, key, digest string, jobsOf []Prepared, deliver bool) ([]int64, bool, error) {
	batch, err := newBatchID()
	if err != nil {
		return nil, false, err
	}
	first := RunKey(user, key)
	ns := make([]jobs.New, len(jobsOf))
	frame := int32(0)
	for j, p := range jobsOf {
		n := p.p.n
		n.Surface, n.Batch, n.Deliver, n.RequestDigest = jobs.CLI, batch, deliver, digest
		n.DedupeKey = strings.TrimSuffix(first, "0") + strconv.Itoa(j)
		for range atOnceOf(n) {
			n.BatchFrames = append(n.BatchFrames, frame)
			frame++
		}
		ns[j] = n
	}
	ids, created, err := a.cfg.Queue.EnqueueBatch(ctx, ns)
	if err != nil {
		if e := a.refusal(err); e != nil {
			return nil, false, e
		}
		return nil, false, err
	}
	return ids, created, nil
}

// atOnceOf is how many results the job makes: its n, or one.
func atOnceOf(n jobs.New) int {
	if v, ok := n.Settings["n"].(float64); ok && v >= 1 {
		return int(v)
	}
	if v, ok := n.Settings["n"].(int); ok && v >= 1 {
		return v
	}
	return 1
}

// Links are presigned links to the person's files, by id; none while framy
// keeps no files.
func (a *API) Links(ctx context.Context, user int64, ids []int64) (map[int64]string, error) {
	if a.cfg.Links == nil || len(ids) == 0 {
		return map[int64]string{}, nil
	}
	links, err := a.cfg.Links.LinkAll(ctx, user, ids, nil)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]string, len(links))
	for id, l := range links {
		out[id] = l.URL
	}
	return out, nil
}

// Stream is an event stream of the agent API held open: one of the
// person's streams, counted with the site's tabs (Config.MaxStreams), woken
// by a change of any of the jobs it follows.
type Stream struct {
	a       *API
	s       *sub
	release func()
}

// OpenStream follows the jobs on one of the person's streams, or refuses:
// too_many_streams while they hold all of theirs, shutting_down while
// framy stops. Open it before the first read of the jobs, so a change in
// between wakes it; Close lets it go.
func (a *API) OpenStream(user int64, jobIDs []int64) (*Stream, *Refusal) {
	select {
	case <-a.hub.closed:
		e := newError(http.StatusServiceUnavailable, codeShuttingDown, "framy is restarting; reconnect")
		e.retryAfter = time.Second
		return nil, e
	default:
	}
	release, ok := a.streams.acquire(user)
	if !ok {
		metrics.StreamsRefused.Inc()
		e := newError(http.StatusTooManyRequests, codeTooManyStreams, fmt.Sprintf("at most %d event streams at once, the site's tabs included", a.cfg.MaxStreams))
		e.retryAfter = 5 * time.Second
		return nil, e.with("limit", a.cfg.MaxStreams)
	}
	metrics.StreamsOpened.Inc()
	metrics.StreamsOpen.Add(1)
	return &Stream{a: a, s: a.hub.subscribe(jobIDs...), release: release}, nil
}

// Close ends the stream's hold on the person's streams and on its jobs.
func (st *Stream) Close() {
	st.s.close()
	st.release()
	metrics.StreamsOpen.Add(-1)
}

// Serve writes the stream: next's frames at once, then again after each
// change of a job it follows, and a ": ping" comment after ping of quiet,
// until next says nothing will change, the client goes, the person signs
// out or framy stops. next reads the jobs as they are and answers what to
// send, "" for nothing new; an error of its read is logged, the frames it
// answered with the error are still sent (next counts what it answers as
// sent), and the next wake or ping reads again.
func (st *Stream) Serve(w http.ResponseWriter, r *http.Request, user int64, ping time.Duration, next func(ctx context.Context) (frames string, done bool, err error)) {
	a, ctx := st.a, r.Context()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	out := &eventWriter{w: w, rc: http.NewResponseController(w), timeout: a.cfg.WriteTimeout}

	frames, done, err := next(ctx)
	if err != nil {
		a.log.Warn("read the runs of a stream", "error", err)
	}
	if err := out.write(fmt.Sprintf("retry: %d\n\n", retryMillis) + frames); err != nil {
		a.streamEnded(user, 0, err)
		return
	}
	tick := time.NewTicker(ping)
	defer tick.Stop()
	for !done {
		quiet := false
		select {
		case <-ctx.Done():
			return
		case <-a.hub.closed:
			return
		case <-st.s.wake:
		case <-tick.C:
			quiet = true
		}
		if !a.stillSignedIn(r, user) {
			return
		}
		frames, done, err = next(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			a.log.Warn("read the runs of a stream", "error", err)
			done = false
		}
		switch {
		case frames != "":
			tick.Reset(ping)
		case quiet:
			frames = ": ping\n\n"
		default:
			continue
		}
		if err := out.write(frames); err != nil {
			a.streamEnded(user, 0, err)
			return
		}
	}
}

// History is a page of the person's jobs of every surface, newest first,
// before the job before (0 for the first page): the jobs that were queued
// and not deleted, so no draft of the chat.
func (a *API) History(ctx context.Context, user, before int64, limit int) ([]State, error) {
	return a.data.List(ctx, user, Filter{Before: before, Limit: limit})
}

// Cancel cancels a queued job, as POST /api/jobs/{id}/cancel does: a job
// that has started answers jobs.ErrRunning, and one that ended stays as it
// is. The caller has checked that the job is the person's.
func (a *API) Cancel(ctx context.Context, id int64) error {
	return a.cfg.Queue.Cancel(ctx, id)
}

// Account is what GET /api/me shows of the person that GET status of the
// agent API shows too.
type Account struct {
	Name string
	// Connections are the person's keys, and Spent what framy's runs on
	// each cost, by provider.
	Connections []keys.Connection
	Spent       map[string]db.Spent
	// Files and Bytes are what framy keeps of the person's; Stored is false
	// where the files are not counted here.
	Files  int
	Bytes  int64
	Stored bool
}

// AccountOf reads the person's account as GET /api/me reads it.
func (a *API) AccountOf(r *http.Request, user int64) (Account, error) {
	ctx := r.Context()
	card, err := a.cfg.Store.Card(ctx, user)
	if err != nil {
		return Account{}, err
	}
	out := Account{Name: card.Name}
	if out.Connections, err = a.connections(r, user); err != nil {
		return Account{}, err
	}
	if len(out.Connections) > 0 {
		if out.Spent, err = a.cfg.Store.Spent(ctx, user); err != nil {
			return Account{}, err
		}
	}
	if a.cfg.Files != nil {
		u, err := a.cfg.Files.Usage(ctx, user)
		if err != nil {
			return Account{}, err
		}
		out.Files, out.Bytes, out.Stored = u.Files, u.Bytes, true
	}
	return out, nil
}
