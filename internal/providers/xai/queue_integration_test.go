// SPDX-License-Identifier: Apache-2.0
//go:build integration

// The adapter in the real queue, against a fake SpaceXSI:
//
//	FRAMY_TEST_DATABASE_URL=postgres://… go test -tags=integration ./internal/providers/xai/
package xai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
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

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/catalog/catalogtest"
	"github.com/asterfield-dev/framy/internal/db"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/price"
	"github.com/asterfield-dev/framy/migrations"
)

const person = int64(2013)

// testPool migrates the database and puts SpaceXSI's offers in the catalog,
// which only migration 040 lets in.
func testPool(t *testing.T, offers ...catalog.Offer) *pgxpool.Pool {
	t.Helper()
	raw := os.Getenv("FRAMY_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("set FRAMY_TEST_DATABASE_URL to run the database tests")
	}
	// The tests truncate what they touch: never anything but scratch.
	if u, err := url.Parse(raw); err != nil || !strings.Contains(strings.TrimPrefix(u.Path, "/"), "test") {
		t.Fatal("FRAMY_TEST_DATABASE_URL must point at a disposable database whose name contains \"test\"")
	}
	ctx := context.Background()
	store, err := db.Connect(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	bootstrap, err := os.ReadFile(filepath.Join("..", "..", "..", "deploy", "core-init.sql"))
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
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`TRUNCATE framy.site_delivery, framy.chat_run, framy.job_voice, framy.voice, framy.job_input, framy.asset, framy.job, framy.river_job`, nil},
		{`INSERT INTO core.person (telegram_user_id) VALUES ($1) ON CONFLICT DO NOTHING`, []any{person}},
	} {
		if _, err := pool.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("%s: %v", stmt.sql, err)
		}
	}
	for _, of := range offers {
		params, _ := json.Marshal(of.Params)
		routes, _ := json.Marshal(of.Routes)
		if _, err := pool.Exec(ctx, `INSERT INTO framy.catalog_model (id, kind, name, maker) VALUES ($1, $2, $3, 'SpaceXSI') ON CONFLICT DO NOTHING`,
			of.ModelID, string(of.Kind), of.Name); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO framy.catalog_offer (id, model_id, provider, provider_model_id, name, params, routes, fetched_at)
		  VALUES ($1, $2, 'xai', $3, $4, $5, $6, now())
		  ON CONFLICT (id) DO UPDATE SET params = EXCLUDED.params, routes = EXCLUDED.routes`,
			of.ID, of.ModelID, of.ProviderModelID, of.Name, string(params), string(routes)); err != nil {
			t.Fatalf("an offer of xai: %v", err)
		}
	}
	return pool
}

// sink keeps the results in memory.
type sink struct {
	mu   sync.Mutex
	kept map[int64][]jobs.Result
}

func (s *sink) Keep(_ context.Context, j jobs.Job, results []jobs.Result) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kept[j.ID] = append(s.kept[j.ID], results...)
	return nil
}

// modelOf is the offer with the model it belongs to, as the queue stores it.
func modelOf(t *testing.T, id string) catalog.Offer {
	t.Helper()
	snap, _ := catalogtest.Built(t)
	for _, m := range snap.Models {
		for _, of := range m.Offers {
			if of.ID == "xai:"+id {
				of.ModelID = m.ID
				of.Kind = m.Kind
				return of
			}
		}
	}
	t.Fatalf("no offer xai:%s", id)
	return catalog.Offer{}
}

func startQueue(t *testing.T, pool *pgxpool.Pool, base string, s *sink) *jobs.Queue {
	t.Helper()
	q, err := jobs.NewQueue(pool, jobs.Config{
		Providers: map[string]jobs.Provider{catalog.XAI: New(Config{
			Base: base,
			Key:  func(context.Context, jobs.Job) (string, error) { return testKey, nil },
		})},
		Sink:      s,
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		WaitSlot:  100 * time.Millisecond,
		FetchPoll: 50 * time.Millisecond,
		PollEvery: 100 * time.Millisecond,
		StopGrace: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func waitFor(t *testing.T, q *jobs.Queue, id int64) jobs.Job {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		j, err := q.Get(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status.Final() {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %d still %s", id, j.Status)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestTheQueueRecordsWhatSpaceXSIAnswered(t *testing.T) {
	of := modelOf(t, "grok-imagine-image-2.0")
	pool := testPool(t, of)
	b64 := base64.StdEncoding.EncodeToString(pngBytes(t))
	var mu sync.Mutex
	calls := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		prompt, _ := body["prompt"].(string)
		mu.Lock()
		calls[prompt]++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(prompt, "revoked"):
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"code":"invalid-argument","error":"Incorrect API key provided: xai-Kq7v***Vi."}`)
		case strings.Contains(prompt, "spent"):
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"code":"resource-exhausted","error":"Your team has either used all available credits or reached its monthly spending limit."}`)
		default:
			_, _ = io.WriteString(w, `{"data":[{"b64_json":"`+b64+`","mime_type":"image/png"}],"usage":{"cost_in_usd_ticks":700000000}}`)
		}
	}))
	defer srv.Close()

	s := &sink{kept: map[int64][]jobs.Result{}}
	q := startQueue(t, pool, srv.URL+"/v1", s)
	ctx := context.Background()
	estimate := price.Estimate{Offer: of.ID, USD: 0.07, MaxUSD: 0.07, Kind: price.Exact}
	enqueue := func(prompt string) int64 {
		id, _, err := q.Enqueue(ctx, jobs.New{
			UserID: person, Surface: jobs.Site, Offer: of, Prompt: prompt,
			Settings: map[string]any{"resolution": "1.5K", "quality": "medium", "n": 1}, Estimate: &estimate,
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	made := enqueue("a fox in the snow")
	revoked := enqueue("a revoked key")
	spent := enqueue("a spent team")
	if err := q.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = q.Stop(stop)
	}()

	j := waitFor(t, q, made)
	if j.Status != jobs.Done || j.ActualUSD == nil || *j.ActualUSD != 0.07 || j.Submits != 1 {
		t.Errorf("the picture: %s, actual %v, %d submits, %s", j.Status, j.ActualUSD, j.Submits, j.Error)
	}
	s.mu.Lock()
	kept := s.kept[made]
	s.mu.Unlock()
	if len(kept) != 1 || kept[0].ContentType != "image/png" {
		t.Errorf("kept %v", kept)
	}

	// A key SpaceXSI does not know, and a team with no credits: each fails
	// at once and is not sent again.
	for _, c := range []struct {
		id     int64
		prompt string
		class  jobs.Class
	}{{revoked, "a revoked key", jobs.Key}, {spent, "a spent team", jobs.Money}} {
		j := waitFor(t, q, c.id)
		if j.Status != jobs.Failed || j.ErrorClass != c.class || j.Submits != 1 || j.ActualUSD != nil {
			t.Errorf("%s: %s %s, %d submits, actual %v", c.prompt, j.Status, j.ErrorClass, j.Submits, j.ActualUSD)
		}
		if strings.Contains(j.Error, "xai-Kq7v") {
			t.Errorf("%s: the job keeps the key's start: %q", c.prompt, j.Error)
		}
		mu.Lock()
		n := calls[c.prompt]
		mu.Unlock()
		if n != 1 {
			t.Errorf("%s: %d calls", c.prompt, n)
		}
	}
}

func TestTheQueueRunsASpaceXSIVideo(t *testing.T) {
	of := modelOf(t, "grok-imagine-video-1.5")
	pool := testPool(t, of)
	var mu sync.Mutex
	posts, gets := 0, 0
	var sent map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			if r.URL.Path != "/v1/videos/7f3c2a90-1b44-4c1e-9d55-0e8a6b1f2c3d" {
				t.Errorf("polled %s", r.URL.Path)
			}
			// Pending at the first poll, done at the second.
			gets++
			if gets == 1 {
				w.WriteHeader(http.StatusAccepted)
				_, _ = io.WriteString(w, `{"status":"pending","progress":30}`)
				return
			}
			_, _ = io.WriteString(w, `{"status":"done","video":{"url":"https://vidgen.x.ai/f/7f3c.mp4","duration":6,"respect_moderation":true},"usage":{"cost_in_usd_ticks":8400000000}}`)
			return
		}
		posts++
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &sent)
		_, _ = io.WriteString(w, `{"request_id":"7f3c2a90-1b44-4c1e-9d55-0e8a6b1f2c3d"}`)
	}))
	defer srv.Close()

	s := &sink{kept: map[int64][]jobs.Result{}}
	q := startQueue(t, pool, srv.URL+"/v1", s)
	ctx := context.Background()
	estimate := price.Estimate{Offer: of.ID, USD: 0.84, MaxUSD: 0.84, Kind: price.Exact}
	id, _, err := q.Enqueue(ctx, jobs.New{
		UserID: person, Surface: jobs.Site, Offer: of, Prompt: "an arctic fox running",
		Settings: map[string]any{"resolution": "720p", "duration": 6, "aspect_ratio": "16:9"}, Estimate: &estimate,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = q.Stop(stop)
	}()

	j := waitFor(t, q, id)
	if j.Status != jobs.Done || j.Submits != 1 || j.ProviderJobID != "7f3c2a90-1b44-4c1e-9d55-0e8a6b1f2c3d" || j.ActualUSD == nil || *j.ActualUSD != 0.84 {
		t.Errorf("the video: %s, %d submits, id %q, actual %v, %s", j.Status, j.Submits, j.ProviderJobID, j.ActualUSD, j.Error)
	}
	s.mu.Lock()
	kept := s.kept[id]
	s.mu.Unlock()
	if len(kept) != 1 || kept[0].ContentType != "video/mp4" || kept[0].URL != "https://vidgen.x.ai/f/7f3c.mp4" {
		t.Errorf("kept %v", kept)
	}
	mu.Lock()
	defer mu.Unlock()
	if posts != 1 || gets != 2 {
		t.Errorf("%d requests and %d polls, want 1 and 2", posts, gets)
	}
	if sent["model"] != "grok-imagine-video-1.5" || sent["duration"] != float64(6) || sent["resolution"] != "720p" {
		t.Errorf("sent %v", sent)
	}
}

// A voice in the queue: the audio is kept as the sound it is, and the run
// is paid at the characters of its text, which SpaceXSI does not report.
func TestTheQueueRunsASpaceXSIVoice(t *testing.T) {
	of := modelOf(t, "grok-voice-tts-1.0")
	pool := testPool(t, of)
	mp3 := append([]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), make([]byte, 64)...)
	var mu sync.Mutex
	var sent map[string]any
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &sent)
		path = r.URL.Path
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(mp3)
	}))
	defer srv.Close()

	s := &sink{kept: map[int64][]jobs.Result{}}
	q := startQueue(t, pool, srv.URL+"/v1", s)
	ctx := context.Background()
	text := "Привет, [pause] мир!"
	estimate := price.Estimate{Offer: of.ID, USD: 0.0003, MaxUSD: 0.0003, Kind: price.About}
	id, _, err := q.Enqueue(ctx, jobs.New{
		UserID: person, Surface: jobs.Site, Offer: of, Prompt: text,
		Settings: map[string]any{"voice": "luna", "language": "ru", "response_format": "mp3"}, Estimate: &estimate,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = q.Stop(stop)
	}()

	j := waitFor(t, q, id)
	// 20 characters at $15 a million.
	if j.Status != jobs.Done || j.Submits != 1 || j.ProviderJobID != "" || j.ActualUSD == nil || *j.ActualUSD != 0.0003 {
		t.Errorf("the voice: %s, %d submits, id %q, actual %v, %s", j.Status, j.Submits, j.ProviderJobID, j.ActualUSD, j.Error)
	}
	s.mu.Lock()
	kept := s.kept[id]
	s.mu.Unlock()
	if len(kept) != 1 || kept[0].ContentType != "audio/mpeg" || string(kept[0].Data) != string(mp3) {
		t.Errorf("kept %v", kept)
	}
	mu.Lock()
	defer mu.Unlock()
	if path != "/v1/tts" || sent["text"] != text || sent["voice_id"] != "luna" || sent["language"] != "ru" {
		t.Errorf("sent %s %v", path, sent)
	}
	if got := scalarString(t, pool, `SELECT queue FROM framy.river_job r JOIN framy.job j ON j.river_job_id = r.id WHERE j.id = $1`, id); got != jobs.QueueXAI {
		t.Errorf("queue %q, want %q", got, jobs.QueueXAI)
	}
}

func scalarString(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) string {
	t.Helper()
	var s string
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}
