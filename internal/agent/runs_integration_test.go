// SPDX-License-Identifier: Apache-2.0
//go:build integration

// POST runs on a real PostgreSQL, queue and free allowance: two requests
// with one Idempotency-Key at once, and a payer or the free slots changing
// between POST quote and POST runs.
//
//	FRAMY_TEST_DATABASE_URL=postgres://… go test -tags=integration ./internal/agent/
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/api"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/db"
	"github.com/asterfield-dev/framy/internal/free"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/keys"
	"github.com/asterfield-dev/framy/internal/web"
	"github.com/asterfield-dev/framy/migrations"
)

// dbWorld is the agent API and the site's API on one server for person 7,
// on the scratch database: the fixture's catalog, the real queue (not
// started: nothing runs) and the real free allowance.
type dbWorld struct {
	*world
	pool  *pgxpool.Pool
	allow *free.Allowance
}

func newDBWorld(t *testing.T) *dbWorld {
	t.Helper()
	raw := os.Getenv("FRAMY_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("set FRAMY_TEST_DATABASE_URL to run the database tests")
	}
	if u, err := url.Parse(raw); err != nil || !strings.Contains(strings.TrimPrefix(u.Path, "/"), "test") {
		t.Fatal("FRAMY_TEST_DATABASE_URL must point at a disposable database whose name contains \"test\"")
	}
	ctx := context.Background()
	store, err := db.Connect(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	bootstrap, err := os.ReadFile(filepath.Join("..", "..", "deploy", "core-init.sql"))
	if err != nil {
		t.Fatal(err)
	}
	pool := store.Pool()
	if _, err := pool.Exec(ctx, string(bootstrap)); err != nil {
		t.Fatalf("core bootstrap: %v", err)
	}
	if err := store.Migrate(ctx, migrations.FS, jobs.MigrateRiver); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for _, stmt := range []string{
		`TRUNCATE framy.site_delivery, framy.chat_run, framy.job_voice, framy.voice, framy.job_input, framy.asset, framy.job, framy.river_job, framy.profile`,
		`INSERT INTO core.person (telegram_user_id) VALUES (7) ON CONFLICT DO NOTHING`,
		// Other packages' tests leave catalogs of their own: the fixture's
		// replaces them, with no guard against a catalog that shrank.
		`UPDATE framy.catalog_offer SET disabled_at = now() WHERE disabled_at IS NULL`,
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	snap, v := fixture(t)
	if _, err := store.SaveCatalog(ctx, snap, time.Now()); err != nil {
		t.Fatalf("save the catalog: %v", err)
	}
	quiet := slog.New(slog.DiscardHandler)
	allow, err := free.New(free.Config{Pool: pool, DailyBudgetUSD: 1, Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	queue, err := jobs.NewQueue(pool, jobs.Config{Providers: map[string]jobs.Provider{}, Admit: allow, Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, keys: &siteKeys{}}
	if w.jobs, err = api.New(api.Config{
		Pool: pool, Queue: queue, Store: store, Keys: w.keys, Allowance: allow, Person: person, Links: siteLinks{},
		Revoke: func(context.Context, int64) error { return nil }, Log: quiet,
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.jobs.Close)
	wide := web.ClassLimit{IP: web.Bucket{Rate: 1000, Burst: 1000}, Person: web.Bucket{Rate: 1000, Burst: 1000}}
	if w.site, err = web.New(web.Config{Limits: web.Limits{web.ClassDefault: wide, web.ClassJob: wide, web.ClassUpload: wide}}); err != nil {
		t.Fatal(err)
	}
	w.jobs.Register(w.site)
	w.agent = New(Config{Store: store, Vocabulary: v, Person: person, Keys: w.keys, Allowance: allow, Jobs: w.jobs, SiteURL: "https://framy.test/", Log: quiet})
	w.agent.Register(w.site)
	return &dbWorld{world: w, pool: pool, allow: allow}
}

// answer is what POST runs answered.
type answer struct {
	code     int
	body     []byte
	replayed bool
	run      agentapi.Run
	err      agentapi.Error
}

// post sends POST runs with the key; safe to call from several goroutines.
func (w *dbWorld) post(key string, req agentapi.RunRequest) answer {
	b, _ := json.Marshal(req)
	r := httptest.NewRequest(http.MethodPost, agentapi.PathPrefix+"runs", bytes.NewReader(b))
	r.Header.Set("X-Person", "1")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Idempotency-Key", key)
	rec := httptest.NewRecorder()
	w.site.ServeHTTP(rec, r)
	a := answer{code: rec.Code, body: rec.Body.Bytes(), replayed: rec.Header().Get("Idempotent-Replayed") == "true"}
	if a.code == http.StatusAccepted {
		var out agentapi.Runs
		if json.Unmarshal(a.body, &out) == nil && len(out.Runs) == 1 {
			a.run = out.Runs[0]
		}
	} else {
		_ = json.Unmarshal(a.body, &a.err)
	}
	return a
}

// both sends the two requests with one key at once.
func (w *dbWorld) both(key string, a, b agentapi.RunRequest) (answer, answer) {
	var x, y answer
	var wg sync.WaitGroup
	start := make(chan struct{})
	wg.Add(2)
	go func() { defer wg.Done(); <-start; x = w.post(key, a) }()
	go func() { defer wg.Done(); <-start; y = w.post(key, b) }()
	close(start)
	wg.Wait()
	return x, y
}

// jobsOf counts the jobs the key started.
func (w *dbWorld) jobsOf(key string) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(context.Background(), `SELECT count(*) FROM job WHERE dedupe_key LIKE $1`, api.RunKey(7, key)[:len(api.RunKey(7, key))-1]+"%").Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// Two requests with one key at once start one run: one is answered with
// it and its plan, the other with the same run, replayed, without one.
// Two different requests with one key start one run, and the other is
// idempotency_key_reused.
func TestTwoRequestsWithOneKeyAtOnce(t *testing.T) {
	w := newDBWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	req := agentapi.RunRequest{Model: veo, Prompt: "a fox", Fields: map[string]any{"count": 2}}
	req.Shown = shownOf(w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan)
	for i := range 8 {
		key := fmt.Sprintf("race-%d", i)
		x, y := w.both(key, req, req)
		if x.code != http.StatusAccepted || y.code != http.StatusAccepted {
			t.Fatalf("%s: %d %s; %d %s", key, x.code, x.body, y.code, y.body)
		}
		if x.replayed == y.replayed || x.run.ID != y.run.ID || x.run.ID == 0 {
			t.Errorf("%s: replayed %v and %v, runs %d and %d", key, x.replayed, y.replayed, x.run.ID, y.run.ID)
		}
		for _, a := range []answer{x, y} {
			if (a.run.Plan == nil) != a.replayed || len(a.run.Jobs) != 2 {
				t.Errorf("%s: %s", key, a.body)
			}
		}
		if n := w.jobsOf(key); n != 2 {
			t.Errorf("%s started %d jobs", key, n)
		}
	}
	other := req
	other.Prompt = "a hare"
	for i := range 8 {
		key := fmt.Sprintf("reuse-%d", i)
		x, y := w.both(key, req, other)
		ok, reused := x, y
		if x.code != http.StatusAccepted {
			ok, reused = y, x
		}
		if ok.code != http.StatusAccepted || ok.replayed || reused.code != http.StatusUnprocessableEntity || reused.err.Code != agentapi.ErrKeyReused {
			t.Fatalf("%s: %d %s; %d %s", key, x.code, x.body, y.code, y.body)
		}
		if n := w.jobsOf(key); n != 2 {
			t.Errorf("%s started %d jobs", key, n)
		}
	}
}

// The last free slot goes to one run, whichever of two requests with its
// key comes first; the other is answered with that run, and the next
// request is refused.
func TestTheLastFreeSlotWithOneKeyAtOnce(t *testing.T) {
	w := newDBWorld(t)
	req := agentapi.RunRequest{Model: mai, Prompt: "a fox"}
	for i := range free.ImagesPerWindow - 1 {
		if a := w.post(fmt.Sprintf("slot-%d", i), req); a.code != http.StatusAccepted {
			t.Fatalf("run %d: %d %s", i, a.code, a.body)
		}
	}
	x, y := w.both("last", req, req)
	if x.code != http.StatusAccepted || y.code != http.StatusAccepted || x.replayed == y.replayed || x.run.ID != y.run.ID {
		t.Fatalf("%d %s; %d %s", x.code, x.body, y.code, y.body)
	}
	if n := w.jobsOf("last"); n != 1 {
		t.Errorf("the last slot started %d jobs", n)
	}
	u, err := w.allow.Usage(context.Background(), 7)
	if err != nil || u.Images.Left() != 0 {
		t.Errorf("%+v %v", u.Images, err)
	}
	if a := w.post("over", req); a.code != http.StatusTooManyRequests || a.err.Code != codeFreeLimit {
		t.Errorf("%d %s", a.code, a.body)
	}
}

// A plan quoted on a key that is replaced or stops working before POST
// runs starts nothing: the new plan, or the reason none pays.
func TestTheKeyChangesBetweenQuoteAndRun(t *testing.T) {
	w := newDBWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	req := agentapi.RunRequest{Model: veo, Prompt: "a fox"}
	plan := w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan
	req.Shown = shownOf(plan)

	w.keys.list = []keys.Connection{{Provider: catalog.OpenRouter, Last4: "new1", Status: keys.Valid}}
	a := w.post("replaced", req)
	if a.code != http.StatusConflict || a.err.Code != agentapi.ErrPayerChanged || a.err.Plan == nil || a.err.Plan.Payer.Last4 != "new1" {
		t.Errorf("replaced: %d %s", a.code, a.body)
	}
	w.keys.list = []keys.Connection{{Provider: catalog.OpenRouter, Last4: plan.Payer.Last4, Status: keys.Invalid}}
	a = w.post("invalid", req)
	if a.code == http.StatusAccepted || a.err.Code != agentapi.ErrNoPayer || len(a.err.Keys) != 1 || a.err.Keys[0].Status != string(keys.Invalid) {
		t.Errorf("invalid: %d %s", a.code, a.body)
	}
	for _, key := range []string{"replaced", "invalid"} {
		if n := w.jobsOf(key); n != 0 {
			t.Errorf("%s started %d jobs", key, n)
		}
	}
	// The key that was shown, working again, runs the plan.
	w.keys.list = []keys.Connection{{Provider: catalog.OpenRouter, Last4: plan.Payer.Last4, Status: keys.Valid}}
	if a := w.post("back", req); a.code != http.StatusAccepted || a.replayed || a.run.Plan == nil || a.run.Plan.Payer.Last4 != plan.Payer.Last4 {
		t.Errorf("back: %d %s", a.code, a.body)
	}
}

// A free plan whose slots are taken before POST runs starts nothing: the
// limit, or the plan on the person's key.
func TestTheFreeSlotsRunOutBetweenQuoteAndRun(t *testing.T) {
	w := newDBWorld(t)
	req := agentapi.RunRequest{Model: mai, Prompt: "a fox"}
	plan := w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan
	if plan.Payer.Source != agentapi.PayFree {
		t.Fatalf("%+v", plan.Payer)
	}
	req.Shown = shownOf(plan)
	for i := range free.ImagesPerWindow {
		other := agentapi.RunRequest{Model: mai, Prompt: fmt.Sprintf("a hare %d", i)}
		if a := w.post(fmt.Sprintf("other-%d", i), other); a.code != http.StatusAccepted {
			t.Fatalf("run %d: %d %s", i, a.code, a.body)
		}
	}
	if a := w.post("late", req); a.code != http.StatusTooManyRequests || a.err.Code != codeFreeLimit {
		t.Errorf("no key: %d %s", a.code, a.body)
	}
	w.connect(catalog.OpenRouter, keys.Valid)
	a := w.post("late-key", req)
	if a.code != http.StatusConflict || a.err.Code != agentapi.ErrPayerChanged || a.err.Plan == nil || a.err.Plan.Payer.Source != agentapi.PayOpenRouter {
		t.Errorf("a key: %d %s", a.code, a.body)
	}
	for _, key := range []string{"late", "late-key"} {
		if n := w.jobsOf(key); n != 0 {
			t.Errorf("%s started %d jobs", key, n)
		}
	}
	// What the refusal showed runs.
	req.Shown = shownOf(*a.err.Plan)
	if a := w.post("late-key", req); a.code != http.StatusAccepted || a.replayed {
		t.Errorf("shown: %d %s", a.code, a.body)
	}
}
