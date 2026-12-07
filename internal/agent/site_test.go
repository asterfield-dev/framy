// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/api"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/db"
	"github.com/asterfield-dev/framy/internal/free"
	"github.com/asterfield-dev/framy/internal/fx"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/keys"
	"github.com/asterfield-dev/framy/internal/storage"
	"github.com/asterfield-dev/framy/internal/voices"
	"github.com/asterfield-dev/framy/internal/web"
)

// The site's job path, with fakes of what it reads and a queue that keeps
// what it is given: the agent API's runs go through the very code of POST
// /api/jobs and POST /api/batches, and a test compares the two.

// siteStore is the catalog and the person's settings.
type siteStore struct {
	api.Store
	models []catalog.Model
}

func (s *siteStore) Offer(_ context.Context, id string) (catalog.Model, catalog.Offer, error) {
	for _, m := range s.models {
		for _, of := range m.Offers {
			if of.ID == id {
				return m, of, nil
			}
		}
	}
	return catalog.Model{}, catalog.Offer{}, db.ErrNoOffer
}
func (s *siteStore) Quote(context.Context, string, time.Time) (fx.Quote, error) {
	return fx.Dollar, nil
}
func (s *siteStore) Card(context.Context, int64) (db.Card, error) { return db.Card{Name: "Ada"}, nil }
func (s *siteStore) Spent(context.Context, int64) (map[string]db.Spent, error) {
	return map[string]db.Spent{catalog.OpenRouter: {USD: 4.25, Last30DaysUSD: 1.5}}, nil
}
func (s *siteStore) Currency(context.Context, int64) (string, error)  { return "", nil }
func (s *siteStore) UserLang(context.Context, int64) (string, error)  { return "en", nil }
func (s *siteStore) Catalog(context.Context) ([]catalog.Model, error) { return s.models, nil }
func (s *siteStore) CatalogSyncedAt(context.Context) (time.Time, error) {
	return time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC), nil
}
func (s *siteStore) TypicalSeconds(context.Context) (map[string]int, error) {
	return map[string]int{}, nil
}

// siteQueue keeps the jobs it is given.
type siteQueue struct {
	mu sync.Mutex
	// refuse is what the queue answers instead, as its admission would.
	refuse  error
	next    int64
	jobs    []jobs.New
	batches [][]jobs.New
	data    *siteData
}

func (q *siteQueue) Enqueue(_ context.Context, n jobs.New) (int64, bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.next++
	id := 9000 + q.next
	q.jobs = append(q.jobs, n)
	est := n.Estimate.USD
	q.data.add(n.UserID, api.State{ID: id, Seq: 1, Status: jobs.Queued, Kind: n.Offer.Kind, Offer: n.Offer.ID, Model: n.Offer.ModelID,
		Prompt: n.Prompt, Settings: n.Settings, Surface: string(n.Surface), EstimateUSD: &est, Estimate: n.Estimate,
		CreatedAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)})
	return id, true, nil
}

func (q *siteQueue) EnqueueBatch(_ context.Context, ns []jobs.New) ([]int64, bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.refuse != nil {
		return nil, false, q.refuse
	}
	if id, ok := q.data.byKey(ns[0].DedupeKey); ok {
		var ids []int64
		for _, st := range q.data.batch(id) {
			ids = append(ids, st.ID)
		}
		return ids, false, nil
	}
	var ids []int64
	for _, n := range ns {
		q.next++
		id := 9000 + q.next
		ids = append(ids, id)
		est := n.Estimate.USD
		st := api.State{ID: id, Seq: 1, Status: jobs.Queued, Kind: n.Offer.Kind, Offer: n.Offer.ID, Model: n.Offer.ModelID,
			Prompt: n.Prompt, Settings: n.Settings, Free: n.Free, Surface: string(n.Surface), Batch: n.Batch,
			BatchFrames: n.BatchFrames, Deliver: n.Deliver, RequestDigest: n.RequestDigest, EstimateUSD: &est, Estimate: n.Estimate,
			CreatedAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
		for _, in := range n.Inputs {
			as := q.data.assets[in]
			st.Inputs = append(st.Inputs, api.Result{ID: in, ContentType: as.ContentType, Width: as.Width, Height: as.Height})
		}
		q.data.add(n.UserID, st)
		q.data.keys[n.DedupeKey] = id
	}
	q.batches = append(q.batches, ns)
	return ids, true, nil
}

// Cancel cancels a queued job as the queue does: a running one is
// jobs.ErrRunning, one that ended stays.
func (q *siteQueue) Cancel(_ context.Context, id int64) error {
	d := q.data
	d.mu.Lock()
	defer d.mu.Unlock()
	st := d.states[id]
	switch st.Status {
	case jobs.Running:
		return jobs.ErrRunning
	case jobs.Queued, jobs.Draft:
		at := time.Date(2026, 12, 1, 12, 5, 0, 0, time.UTC)
		st.Status, st.FinishedAt = jobs.Cancelled, &at
		st.Seq++
		d.states[id] = st
	}
	return nil
}

// siteData is the person's files and jobs.
type siteData struct {
	api.Data
	mu     sync.Mutex
	keys   map[string]int64
	assets map[int64]api.InputAsset
	// files are the owners of the assets.
	files  map[int64]int64
	states map[int64]api.State
	owners map[int64]int64
	conts  map[int64]api.Continuation
	// wake is what the listener does on a change of a job: the API's
	// Changed, so a stream learns of a change by a wake, not a ping.
	wake func(job int64)
	// reads counts the reads of Runs; fail fails that many of the next;
	// afterRead runs once after the next, as a change that comes between
	// a read and what follows it.
	reads     int
	fail      int
	afterRead func()
}

func newSiteData() *siteData {
	return &siteData{keys: map[string]int64{}, assets: map[int64]api.InputAsset{}, files: map[int64]int64{}, states: map[int64]api.State{}, owners: map[int64]int64{}, conts: map[int64]api.Continuation{}}
}

func (d *siteData) add(user int64, st api.State) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.states[st.ID], d.owners[st.ID] = st, user
}

func (d *siteData) ByKey(_ context.Context, key string) (int64, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	id, ok := d.keys[key]
	return id, ok, nil
}

func (d *siteData) byKey(key string) (int64, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	id, ok := d.keys[key]
	return id, ok
}

// batch is the jobs of the batch of job id, in order.
func (d *siteData) batch(id int64) []api.State {
	d.mu.Lock()
	st := d.states[id]
	d.mu.Unlock()
	out, _ := d.Batch(context.Background(), d.owners[id], id)
	if len(out) == 0 {
		return []api.State{st}
	}
	return out
}

// Runs groups the person's jobs as the database does (api.GroupRuns):
// deleted ones too.
func (d *siteData) Runs(_ context.Context, user int64, ids []int64) (map[int64]api.Run, error) {
	d.mu.Lock()
	d.reads++
	if d.fail > 0 {
		d.fail--
		d.mu.Unlock()
		return nil, errors.New("the database went away")
	}
	var all []api.State
	for id, st := range d.states {
		if d.owners[id] == user {
			all = append(all, st)
		}
	}
	after := d.afterRead
	d.afterRead = nil
	d.mu.Unlock()
	if after != nil {
		defer after()
	}
	slices.SortFunc(all, func(a, b api.State) int { return int(a.ID - b.ID) })
	return api.GroupRuns(all, ids), nil
}

// runReads is how many times Runs was read.
func (d *siteData) runReads() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.reads
}

// remove deletes a job as the library does: it stays, marked.
func (d *siteData) remove(id int64) {
	d.set(id, func(s *api.State) { s.Deleted = true })
}

// set changes a job as a worker would, its seq bumped, and wakes its
// streams as the listener would.
func (d *siteData) set(id int64, change func(*api.State)) {
	d.mu.Lock()
	st := d.states[id]
	change(&st)
	st.Seq++
	d.states[id] = st
	wake := d.wake
	d.mu.Unlock()
	if wake != nil {
		wake(id)
	}
}

// quietly changes a job with no notice, as a change no listener saw.
func (d *siteData) quietly(id int64, change func(*api.State)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st := d.states[id]
	change(&st)
	st.Seq++
	d.states[id] = st
}

func (d *siteData) Inputs(_ context.Context, user int64, ids []int64) ([]api.InputAsset, error) {
	var out []api.InputAsset
	for _, id := range ids {
		if as, ok := d.assets[id]; ok && d.files[id] == user {
			out = append(out, as)
		}
	}
	return out, nil
}

func (d *siteData) State(_ context.Context, user, id int64) (api.State, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st, ok := d.states[id]
	if !ok || d.owners[id] != user || st.Deleted {
		return api.State{}, api.ErrNotFound
	}
	return st, nil
}

func (d *siteData) Batch(_ context.Context, user, id int64) ([]api.State, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st, ok := d.states[id]
	if !ok || d.owners[id] != user || st.Batch == "" {
		return nil, nil
	}
	var out []api.State
	for jid, s := range d.states {
		if s.Batch == st.Batch && d.owners[jid] == user && !s.Deleted {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b api.State) int { return int(a.ID - b.ID) })
	return out, nil
}

// List is a page of the person's history: no draft, newest first.
func (d *siteData) List(_ context.Context, user int64, f api.Filter) ([]api.State, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []api.State
	for id, st := range d.states {
		if d.owners[id] == user && st.Status != jobs.Draft && !st.Deleted && (f.Before == 0 || id < f.Before) {
			out = append(out, st)
		}
	}
	slices.SortFunc(out, func(a, b api.State) int { return int(b.ID - a.ID) })
	if len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

func (d *siteData) Continuation(_ context.Context, user, id int64) (api.Continuation, error) {
	c, ok := d.conts[id]
	if !ok || d.owners[id] != user {
		return api.Continuation{}, api.ErrNotFound
	}
	return c, nil
}

// siteLinks presigns every file.
type siteLinks struct {
	// calls counts the reads, where it is given.
	calls *atomic.Int64
}

func (l siteLinks) LinkAll(_ context.Context, _ int64, ids []int64, _ map[int64]string) (map[int64]storage.FileLinks, error) {
	if l.calls != nil {
		l.calls.Add(1)
	}
	out := map[int64]storage.FileLinks{}
	for _, id := range ids {
		out[id] = storage.FileLinks{URL: "https://files.test/" + strconv.FormatInt(id, 10)}
	}
	return out, nil
}

// siteKeys are the person's connections.
type siteKeys struct {
	api.Connections
	list []keys.Connection
}

func (k *siteKeys) List(context.Context, int64) ([]keys.Connection, error) { return k.list, nil }

// siteAllowance is the free allowance: the person's meters, and the checks
// of the plan that the allowance's admission makes before any slot is
// counted.
type siteAllowance struct {
	usage free.Usage
}

func (a *siteAllowance) Usage(context.Context, int64) (free.Usage, error) { return a.usage, nil }

func (a *siteAllowance) Check(_ context.Context, adm jobs.Admission) error {
	plan, ok := free.PlanOf(adm.Offer)
	if !ok {
		return &free.NotFreeError{Reason: adm.Offer + " is not a model of the free allowance"}
	}
	if adm.Inputs < plan.MinInputs || adm.Inputs > plan.MaxInputs {
		return &free.NotFreeError{Reason: "too many files"}
	}
	fixed := plan.SettingsFor(adm.Inputs)
	for name, v := range adm.Settings {
		if v == nil || plan.Open(name) {
			continue
		}
		if want, ok := fixed[name]; !ok || !sameJSON(want, v) {
			return &free.NotFreeError{Reason: name + " is locked on the free allowance"}
		}
	}
	if plan.Unmetered {
		return nil
	}
	m := meterOf(a.usage, plan.Kind)
	if m.Left() == 0 {
		return &free.LimitError{Kind: plan.Kind, Limit: m.Limit, Window: m.Window, FreesAt: m.FreesAt}
	}
	return nil
}

// siteVoices are the voices the person keeps.
type siteVoices struct {
	api.Voices
	list []voices.Voice
}

func (v *siteVoices) List(context.Context, int64) ([]voices.Voice, error) { return v.list, nil }

// world is the agent API and the site's API on one server, for person 7.
type world struct {
	t     *testing.T
	site  *web.Server
	jobs  *api.API
	agent *API
	queue *siteQueue
	data  *siteData
	keys  *siteKeys
	allow *siteAllowance
	kept  *siteVoices
	store *siteStore
	// links counts the reads of presigned links.
	links *atomic.Int64
	// lastHeader is the header of the last answer.
	lastHeader http.Header
}

var (
	worldViewOnce sync.Once
	worldView     *catalogView
)

func fixtureWorldView(t *testing.T, models []catalog.Model, v catalog.Vocabulary, synced time.Time) *catalogView {
	t.Helper()
	worldViewOnce.Do(func() {
		cv := build(models, v)
		cv.synced = synced
		worldView = cv
	})
	cp := *worldView
	cp.typical = map[string]int{}
	return &cp
}

func newWorld(t *testing.T) *world {
	t.Helper()
	snap, v := fixture(t)
	models := shownOnly(snap.Models)
	w := &world{t: t, data: newSiteData(), keys: &siteKeys{}, store: &siteStore{models: models}, links: new(atomic.Int64)}
	w.allow = &siteAllowance{usage: free.Usage{
		Images: free.Meter{Limit: free.ImagesPerWindow, Window: free.ImageWindow},
		Videos: free.Meter{Limit: free.VideosPerWindow, Window: free.VideoWindow},
	}}
	w.queue = &siteQueue{data: w.data}
	w.kept = &siteVoices{}
	cfg := api.WithData(api.Config{
		Queue: w.queue, Store: w.store, Keys: w.keys, Allowance: w.allow, Person: person, Links: siteLinks{calls: w.links},
		Revoke: func(context.Context, int64) error { return nil }, Voices: w.kept,
	}, w.data)
	var err error
	if w.jobs, err = api.New(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.jobs.Close)
	w.data.wake = w.jobs.Changed
	wide := web.ClassLimit{IP: web.Bucket{Rate: 10000, Burst: 10000}, Person: web.Bucket{Rate: 10000, Burst: 10000}}
	if w.site, err = web.New(web.Config{Limits: web.Limits{web.ClassDefault: wide, web.ClassJob: wide, web.ClassUpload: wide}}); err != nil {
		t.Fatal(err)
	}
	w.jobs.Register(w.site)
	synced := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	w.agent = New(Config{
		Store:      &fakeStore{models: models, synced: synced, typical: map[string]int{}},
		Vocabulary: v, Person: person, Keys: w.keys, Allowance: w.allow, Jobs: w.jobs, SiteURL: "https://framy.test/",
	})
	w.agent.cache.current = fixtureWorldView(t, models, v, synced)
	w.agent.Register(w.site)
	return w
}

// connect gives person 7 a key at the provider.
func (w *world) connect(provider string, status keys.Status) {
	w.keys.list = append(w.keys.list, keys.Connection{Provider: provider, Last4: "x" + provider[:3], Status: status})
}

// connectWith gives person 7 a connection with custom region or capabilities.
func (w *world) connectWith(c keys.Connection) {
	if c.Last4 == "" && len(c.Provider) >= 3 {
		c.Last4 = "x" + c.Provider[:3]
	}
	w.keys.list = append(w.keys.list, c)
}

// file keeps a file of person 7's.
func (w *world) file(id int64, contentType string, width, height int, seconds float64) {
	w.fileOf(7, id, contentType, width, height, seconds)
}

// fileOf keeps a file of the person's.
func (w *world) fileOf(user, id int64, contentType string, width, height int, seconds float64) {
	w.data.assets[id] = api.InputAsset{ID: id, ContentType: contentType, Width: width, Height: height, Bytes: 100_000, Seconds: seconds}
	w.data.files[id] = user
}

func (w *world) do(method, path string, body any, hdr ...string) (int, []byte) {
	w.t.Helper()
	var b []byte
	switch x := body.(type) {
	case nil:
	case string:
		b = []byte(x)
	default:
		var err error
		if b, err = json.Marshal(x); err != nil {
			w.t.Fatal(err)
		}
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	r.Header.Set("X-Person", "1")
	r.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(hdr); i += 2 {
		if hdr[i+1] == "" {
			r.Header.Del(hdr[i])
			continue
		}
		r.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	w.site.ServeHTTP(rec, r)
	w.lastHeader = rec.Header()
	return rec.Code, rec.Body.Bytes()
}

// quote asks POST quote, wanting 200.
func (w *world) quote(req agentapi.QuoteRequest) agentapi.Quote {
	w.t.Helper()
	code, body := w.do(http.MethodPost, agentapi.PathPrefix+"quote", req)
	if code != http.StatusOK {
		w.t.Fatalf("POST quote = %d %s", code, body)
	}
	var q agentapi.Quote
	if err := json.Unmarshal(body, &q); err != nil {
		w.t.Fatal(err)
	}
	return q
}

// refused asks POST quote, wanting a refusal with the code.
func (w *world) refused(req agentapi.QuoteRequest, status int, code string) agentapi.Error {
	w.t.Helper()
	got, body := w.do(http.MethodPost, agentapi.PathPrefix+"quote", req)
	var e agentapi.Error
	if err := json.Unmarshal(body, &e); err != nil || got != status || e.Code != code {
		w.t.Fatalf("POST quote = %d %s, want %d %s", got, body, status, code)
	}
	return e
}

// resolve is the run as the agent API resolves it.
func (w *world) resolve(req agentapi.RunRequest) *planned {
	w.t.Helper()
	r := httptest.NewRequest(http.MethodPost, agentapi.PathPrefix+"quote", nil)
	c, err := w.agent.cache.get(r.Context(), w.agent.cfg.Store, w.agent.cfg.Vocabulary, time.Now())
	if err != nil {
		w.t.Fatal(err)
	}
	p, err := w.agent.payerOf(r.Context(), 7)
	if err != nil {
		w.t.Fatal(err)
	}
	// As the wire has it: numbers are float64.
	b, err := json.Marshal(req)
	if err != nil {
		w.t.Fatal(err)
	}
	req = agentapi.RunRequest{}
	if err := json.Unmarshal(b, &req); err != nil {
		w.t.Fatal(err)
	}
	pl, bad, err := w.agent.resolve(r, 7, c, p, req, false)
	if err != nil || bad != nil {
		w.t.Fatalf("resolve: %v %+v", err, bad)
	}
	return pl
}

// siteJobs starts the composer's run on the site, a job or a press of
// frames, and returns the jobs the queue was given.
func (w *world) siteJobs(frames int, run map[string]any) []jobs.New {
	w.t.Helper()
	before := len(w.queue.jobs) + len(w.queue.batches)
	if frames <= 1 {
		code, body := w.do(http.MethodPost, "/api/jobs", run, "Idempotency-Key", "k"+strconv.Itoa(before))
		if code != http.StatusAccepted {
			w.t.Fatalf("POST /api/jobs = %d %s", code, body)
		}
		return w.queue.jobs[len(w.queue.jobs)-1:]
	}
	frame := map[string]any{"offer": run["offer"], "pay": run["pay"], "settings": run["settings"]}
	press := map[string]any{"prompt": run["prompt"], "inputs": run["inputs"], "shown_usd": run["shown_usd"]}
	var fs []any
	for range frames {
		fs = append(fs, frame)
	}
	press["frames"] = fs
	code, body := w.do(http.MethodPost, "/api/batches", press, "Idempotency-Key", "k"+strconv.Itoa(before))
	if code != http.StatusAccepted {
		w.t.Fatalf("POST /api/batches = %d %s", code, body)
	}
	return w.queue.batches[len(w.queue.batches)-1]
}

// sameJob fails unless the agent's jobs are the site's: the same offer,
// settings and price.
func sameJobs(t *testing.T, name string, pl *planned, site []jobs.New) {
	t.Helper()
	if len(pl.cd.jobs) != len(site) {
		t.Fatalf("%s: %d jobs, the site makes %d", name, len(pl.cd.jobs), len(site))
	}
	for i, n := range site {
		q := pl.cd.jobs[i]
		if q.Offer.ID != n.Offer.ID {
			t.Errorf("%s: job %d on %s, the site's on %s", name, i, q.Offer.ID, n.Offer.ID)
		}
		if !reflect.DeepEqual(norm(q.Settings), norm(n.Settings)) {
			t.Errorf("%s: job %d settings %v, the site's %v", name, i, q.Settings, n.Settings)
		}
		if n.Estimate == nil || q.Estimate.USD != n.Estimate.USD || q.Estimate.MaxUSD != n.Estimate.MaxUSD || q.Estimate.Kind != n.Estimate.Kind {
			t.Errorf("%s: job %d costs %+v, the site's %+v", name, i, q.Estimate, n.Estimate)
		}
	}
}

// norm makes settings comparable: numbers as float64, lists as []any.
func norm(s map[string]any) map[string]any {
	b, _ := json.Marshal(s)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func fieldOf(p agentapi.Plan, name string) (agentapi.ResolvedField, bool) {
	for _, f := range p.Fields {
		if f.Name == name {
			return f, true
		}
	}
	return agentapi.ResolvedField{}, false
}

func (w *world) String() string { return fmt.Sprintf("world(%d keys)", len(w.keys.list)) }
