// SPDX-License-Identifier: Apache-2.0
//go:build integration

package voices

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/db"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/migrations"
)

const bob = 1002

func testPool(t *testing.T) *pgxpool.Pool {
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
		`TRUNCATE framy.job_voice, framy.voice, framy.site_delivery, framy.chat_run, framy.job_input, framy.asset, framy.job, framy.river_job`,
		`INSERT INTO core.person (telegram_user_id) VALUES (1001), (1002) ON CONFLICT DO NOTHING`,
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	return pool
}

func service(t *testing.T, g *fakeGemini) (*Service, *pgxpool.Pool) {
	t.Helper()
	pool := testPool(t)
	s := rig(g, &fakeXAI{}, nil)
	s.cfg.Pool, s.store = pool, store{pool: pool}
	return s, pool
}

func scalar[T any](t *testing.T, pool *pgxpool.Pool, sql string, args ...any) T {
	t.Helper()
	var v T
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

// A voice made at Google is kept with its id, day and the person's word;
// one brought from SpaceXSI has no day, and bringing it again keeps one
// voice with the new name.
func TestAVoiceIsKeptWithTheWordForIt(t *testing.T) {
	g := &fakeGemini{}
	s, pool := service(t, g)
	ctx := context.Background()
	v, err := s.Create(ctx, alice, Create{Provider: catalog.Gemini, Name: "Mine", Source: 1, ConsentRecording: 2, Consent: ConsentVersion})
	if err != nil {
		t.Fatal(err)
	}
	if v.ProviderVoiceID != "voice_new" || v.Model != GeminiModel || v.ExpiresAt == nil || v.ExpiresAt.Year() != 2027 {
		t.Errorf("voice %+v", v)
	}
	by := scalar[int64](t, pool, `SELECT consent_by FROM framy.voice WHERE id = $1`, v.ID)
	version := scalar[string](t, pool, `SELECT consent_version FROM framy.voice WHERE id = $1`, v.ID)
	at := scalar[time.Time](t, pool, `SELECT consent_at FROM framy.voice WHERE id = $1`, v.ID)
	if by != alice || version != ConsentVersion || !at.Equal(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("the word: %d %q %s", by, version, at)
	}

	x, err := s.Create(ctx, alice, Create{Provider: catalog.XAI, VoiceID: "k3m9x0qz", Consent: ConsentVersion})
	if err != nil {
		t.Fatal(err)
	}
	if x.Name != "Narrator" || x.ExpiresAt != nil {
		t.Errorf("SpaceXSI's voice %+v", x)
	}
	again, err := s.Create(ctx, alice, Create{Provider: catalog.XAI, VoiceID: "k3m9x0qz", Name: "Story", Consent: ConsentVersion})
	if err != nil || again.ID != x.ID || again.Name != "Story" {
		t.Fatalf("brought again: %+v %v", again, err)
	}
	list, err := s.List(ctx, alice)
	if err != nil || len(list) != 2 {
		t.Fatalf("list %+v %v", list, err)
	}
	if others, _ := s.List(ctx, bob); len(others) != 0 {
		t.Errorf("bob sees %d voices", len(others))
	}
}

// A person keeps at most MaxPerPerson voices; Google's is deleted again
// when framy cannot keep it, so nothing stays in the project unseen.
func TestTheLimitDeletesTheVoiceAtGoogleAgain(t *testing.T) {
	g := &fakeGemini{}
	s, pool := service(t, g)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `
		INSERT INTO framy.voice (user_id, provider, provider_voice_id, name, consent_by, consent_at, consent_version)
		SELECT 1001, 'xai', 'v' || n, 'n' || n, 1001, now(), 'v' FROM generate_series(1, $1) n`, MaxPerPerson); err != nil {
		t.Fatal(err)
	}
	_, err := s.Create(ctx, alice, Create{Provider: catalog.Gemini, Name: "Mine", Source: 1, ConsentRecording: 2, Consent: ConsentVersion})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("%v, want ErrLimit", err)
	}
	if len(g.deleted) != 1 || g.deleted[0] != "voice_new" {
		t.Errorf("deleted at Google: %v", g.deleted)
	}
}

// Deleting a voice deletes it at Google first; a voice a queued or running
// job may still send stays, and so does one Google would not delete.
func TestDeletingAVoice(t *testing.T) {
	g := &fakeGemini{}
	s, pool := service(t, g)
	ctx := context.Background()
	v, err := s.Create(ctx, alice, Create{Provider: catalog.Gemini, Name: "Mine", Source: 1, ConsentRecording: 2, Consent: ConsentVersion})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Delete(ctx, bob, v.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob deletes alice's: %v", err)
	}
	// A queued job speaks with it.
	var job int64
	if _, err := pool.Exec(ctx, `
		INSERT INTO framy.catalog_model (id, kind, name, maker) VALUES ('test/tts', 'speech', 'T', 't') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO framy.catalog_offer (id, model_id, provider, provider_model_id, name, fetched_at)
		VALUES ('gemini:test-tts', 'test/tts', 'gemini', 'test-tts', 'T', now()) ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	err = pool.QueryRow(ctx, `
		INSERT INTO framy.job (user_id, surface, offer_id, model_id, provider, kind, prompt, status, queued_at)
		VALUES (1001, 'site', 'gemini:test-tts', 'test/tts', 'gemini', 'speech', 'hi', 'queued', now()) RETURNING id`).Scan(&job)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO framy.job_voice (job_id, voice_id, consent_by, consent_at, consent_version) VALUES ($1, $2, 1001, now(), 'v')`, job, v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Delete(ctx, alice, v.ID); !errors.Is(err, ErrInUse) || len(g.deleted) != 0 {
		t.Fatalf("in use: %v, deleted %v", err, g.deleted)
	}
	if _, err := pool.Exec(ctx, `UPDATE framy.job SET status = 'done', finished_at = now() WHERE id = $1`, job); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Delete(ctx, alice, v.ID); err != nil {
		t.Fatal(err)
	}
	if len(g.deleted) != 1 || g.deleted[0] != v.ProviderVoiceID {
		t.Errorf("deleted at Google: %v", g.deleted)
	}
	// The job keeps the word it ran with; its voice is gone.
	if n := scalar[int64](t, pool, `SELECT count(*) FROM framy.job_voice WHERE job_id = $1 AND voice_id IS NULL`, job); n != 1 {
		t.Errorf("the job's word: %d rows", n)
	}
	if _, err := s.Delete(ctx, alice, v.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted twice: %v", err)
	}

	// Google's own trouble keeps the voice for another try.
	g2 := &fakeGemini{}
	s2 := rig(g2, &fakeXAI{}, nil)
	s2.cfg.Pool, s2.store = pool, store{pool: pool}
	w, err := s2.Create(ctx, alice, Create{Provider: catalog.Gemini, Name: "Two", Source: 1, ConsentRecording: 2, Consent: ConsentVersion})
	if err != nil {
		t.Fatal(err)
	}
	s2.cfg.Gemini = failingDelete{g2}
	if _, err := s2.Delete(ctx, alice, w.ID); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("%v, want ErrUnavailable", err)
	}
	if n := scalar[int64](t, pool, `SELECT count(*) FROM framy.voice WHERE id = $1`, w.ID); n != 1 {
		t.Error("the voice went though Google kept it")
	}
	// It is released with its day, and listed again.
	if list, err := s2.List(ctx, alice); err != nil || len(list) != 1 || list[0].ID != w.ID || list[0].ExpiresAt == nil || !list[0].ExpiresAt.Equal(*w.ExpiresAt) {
		t.Errorf("after a failed delete: %+v, %v", list, err)
	}

	// Without a working Gemini key framy forgets it all the same and says
	// it stays at Google.
	s2.cfg.Gemini = g2
	s2.cfg.Keys = fakeKeys{err: &jobs.Error{Class: jobs.Key, Err: errors.New("the person has no Gemini key")}}
	d, err := s2.Delete(ctx, alice, w.ID)
	if err != nil || d.LeftAt != catalog.Gemini {
		t.Fatalf("%+v, %v", d, err)
	}
	if n := scalar[int64](t, pool, `SELECT count(*) FROM framy.voice WHERE id = $1`, w.ID); n != 0 {
		t.Error("the voice stayed in framy")
	}
	if len(g2.deleted) != 0 {
		t.Errorf("Google was asked without a key: %v", g2.deleted)
	}
}

// While a voice is being deleted at Google no lock is held, and no new run
// can take it: its day is past until the delete ends or is undone.
func TestAVoiceBeingDeletedTakesNoRun(t *testing.T) {
	g := &fakeGemini{}
	s, pool := service(t, g)
	ctx := context.Background()
	v, err := s.Create(ctx, alice, Create{Provider: catalog.Gemini, Name: "Mine", Source: 1, ConsentRecording: 2, Consent: ConsentVersion})
	if err != nil {
		t.Fatal(err)
	}
	s.cfg.Gemini = askedWhileHeld{fakeGemini: g, t: t, pool: pool, id: v.ID}
	if _, err := s.Delete(ctx, alice, v.ID); err != nil {
		t.Fatal(err)
	}
}

// askedWhileHeld checks, while Google is asked, that the voice's row is
// not locked and that it is past its day.
type askedWhileHeld struct {
	*fakeGemini
	t    *testing.T
	pool *pgxpool.Pool
	id   int64
}

func (a askedWhileHeld) DeleteVoice(ctx context.Context, key, id string) error {
	var live bool
	err := a.pool.QueryRow(ctx, `SELECT expires_at > now() FROM framy.voice WHERE id = $1 FOR UPDATE NOWAIT`, a.id).Scan(&live)
	if err != nil {
		a.t.Errorf("the row is locked while Google is asked: %v", err)
	} else if live {
		a.t.Error("a run could take the voice while Google deletes it")
	}
	return a.fakeGemini.DeleteVoice(ctx, key, id)
}

type failingDelete struct{ *fakeGemini }

func (failingDelete) DeleteVoice(context.Context, string, string) error {
	return &jobs.Error{Class: jobs.Unavailable, Err: errors.New("503")}
}

// A voice past its day is swept, unless a queued job may still send it;
// one that has not expired, and one with no day, stay. A voice gone at
// Google already counts as deleted.
func TestExpiredVoicesAreSwept(t *testing.T) {
	g := &fakeGemini{}
	s, pool := service(t, g)
	ctx := context.Background()
	add := func(provider, id, expires string) int64 {
		var n int64
		err := pool.QueryRow(ctx, `
			INSERT INTO framy.voice (user_id, provider, provider_voice_id, name, consent_by, consent_at, consent_version, expires_at)
			VALUES (1001, $1, $2, 'n', 1001, now(), 'v', now() + NULLIF($3, '')::interval) RETURNING id`, provider, id, expires).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	old := add("gemini", "voice_old", "-1 hour")
	fresh := add("gemini", "voice_fresh", "300 days")
	noDay := add("xai", "abcdefgh", "")
	held := add("gemini", "voice_held", "-1 hour")
	if _, err := pool.Exec(ctx, `
		INSERT INTO framy.catalog_model (id, kind, name, maker) VALUES ('test/tts', 'speech', 'T', 't') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO framy.catalog_offer (id, model_id, provider, provider_model_id, name, fetched_at)
		VALUES ('gemini:test-tts', 'test/tts', 'gemini', 'test-tts', 'T', now()) ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	var job int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO framy.job (user_id, surface, offer_id, model_id, provider, kind, prompt, status, queued_at)
		VALUES (1001, 'site', 'gemini:test-tts', 'test/tts', 'gemini', 'speech', 'hi', 'running', now()) RETURNING id`).Scan(&job); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO framy.job_voice (job_id, voice_id, consent_by, consent_at, consent_version) VALUES ($1, $2, 1001, now(), 'v')`, job, held); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List(ctx, alice); len(list) != 2 {
		t.Errorf("the list shows %d voices, want the two that have not expired", len(list))
	}
	n, err := s.Sweep(ctx)
	if err != nil || n != 1 {
		t.Fatalf("swept %d: %v", n, err)
	}
	for id, want := range map[int64]int64{old: 0, fresh: 1, noDay: 1, held: 1} {
		if got := scalar[int64](t, pool, `SELECT count(*) FROM framy.voice WHERE id = $1`, id); got != want {
			t.Errorf("voice %d: %d rows, want %d", id, got, want)
		}
	}
	if len(g.deleted) != 0 {
		t.Errorf("Google was asked to delete %v: it drops an expired voice itself", g.deleted)
	}

	// Deleting the account deletes every voice at Google, expired ones too.
	s.DeleteAll(ctx, alice)
	if len(g.deleted) != 2 {
		t.Errorf("deleted at Google: %v", g.deleted)
	}
}
