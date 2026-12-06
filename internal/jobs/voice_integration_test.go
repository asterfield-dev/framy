// SPDX-License-Identifier: Apache-2.0
//go:build integration

package jobs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asterfield-dev/framy/internal/catalog"
)

var geminiVoiceOffer = catalog.Offer{ID: "gemini:test-tts", ModelID: "test/tts", Provider: "gemini", ProviderModelID: "test-tts", Kind: catalog.Speech}

// inputsOf hands a job the files job_input names, each as a link, as the
// storage does.
type inputsOf struct{ pool *pgxpool.Pool }

func (s inputsOf) Inputs(ctx context.Context, j Job) ([]Input, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.content_type FROM framy.job_input i JOIN framy.asset a ON a.id = i.asset_id
		WHERE i.job_id = $1 ORDER BY i.position`, j.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Input
	for rows.Next() {
		var ct string
		if err := rows.Scan(&ct); err != nil {
			return nil, err
		}
		out = append(out, Input{ContentType: ct, URL: "https://r2.example/in"})
	}
	return out, rows.Err()
}

// voiceQueue is a queue with OpenRouter and Gemini both answered by p, and
// the files of each job handed to it.
func voiceQueue(t *testing.T, p *fakeProvider) (*Queue, *pgxpool.Pool) {
	t.Helper()
	pool := testPool(t)
	addVoiceOffer(t, pool)
	for _, stmt := range []string{
		`INSERT INTO framy.catalog_model (id, kind, name, maker) VALUES ('test/tts', 'speech', 'Test TTS', 'test') ON CONFLICT DO NOTHING`,
		`INSERT INTO framy.catalog_offer (id, model_id, provider, provider_model_id, name, fetched_at)
		   VALUES ('gemini:test-tts', 'test/tts', 'gemini', 'test-tts', 'Test TTS', now()) ON CONFLICT DO NOTHING`,
	} {
		if _, err := pool.Exec(context.Background(), stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	q, err := NewQueue(pool, Config{
		Providers: map[string]Provider{"openrouter": p, "gemini": p},
		Sink:      p, Inputs: inputsOf{pool},
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		WaitSlot: 100 * time.Millisecond, PollEvery: 100 * time.Millisecond, StopGrace: 5 * time.Second, FetchPoll: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	return q, pool
}

func sound(t *testing.T, pool *pgxpool.Pool, user int64) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(context.Background(), `
		INSERT INTO framy.asset (user_id, kind, object_key, content_type, bytes, sha256, seconds)
		VALUES ($1, 'upload', 'u/' || $1::bigint::text || '/in/' || clock_timestamp()::text, 'audio/wav', 10, 'x', 12) RETURNING id`, user).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// fileOf is a file of the person's of a type, such as a video to dub.
func fileOf(t *testing.T, pool *pgxpool.Pool, user int64, contentType string) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(context.Background(), `
		INSERT INTO framy.asset (user_id, kind, object_key, content_type, bytes, sha256, seconds)
		VALUES ($1, 'upload', 'u/' || $1::bigint::text || '/in/' || clock_timestamp()::text, $2, 10, 'x', 12) RETURNING id`, user, contentType).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func storedVoice(t *testing.T, pool *pgxpool.Pool, user int64, provider string, expires string) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(context.Background(), `
		INSERT INTO framy.voice (user_id, provider, provider_voice_id, name, consent_by, consent_at, consent_version, created_at, expires_at)
		VALUES ($1, $2, 'voice_' || md5(clock_timestamp()::text), 'Mine', $1, now(), 'v1', now() - interval '10 days', now() + $3::interval)
		RETURNING id`, user, provider, expires).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func word(user int64) *Consent {
	return &Consent{By: user, At: time.Now().UTC().Truncate(time.Microsecond), Version: "voice-consent-2026-12-02"}
}

// A clone is made only with the person's word, and the job keeps who gave
// it, when, and its wording's version; it goes to the adapter with it.
func TestACloneKeepsThePersonsWord(t *testing.T) {
	p := newFake()
	var sent Job
	p.submit = func(_ context.Context, j Job) (Submission, error) {
		sent = j
		return Submission{Outcome: &Outcome{Results: []Result{{ContentType: "audio/mpeg", Data: []byte("ID3")}}}}, nil
	}
	q, pool := voiceQueue(t, p)
	ctx := context.Background()

	n := job(alice, speechOffer)
	n.Inputs = []int64{sound(t, pool, alice)}
	if _, _, err := q.Enqueue(ctx, n); !errors.Is(err, ErrNoConsent) {
		t.Fatalf("no word: %v, want ErrNoConsent", err)
	}
	n.Consent = word(bob)
	if _, _, err := q.Enqueue(ctx, n); !errors.Is(err, ErrNoConsent) {
		t.Fatalf("another's word: %v, want ErrNoConsent", err)
	}
	if c := scalar[int64](t, pool, `SELECT count(*) FROM framy.job WHERE user_id = $1`, alice); c != 0 {
		t.Fatalf("%d jobs were made without the word", c)
	}

	n.Consent = word(alice)
	id := enqueue(t, q, n)
	j := get(t, q, id)
	if j.Consent == nil || j.Consent.By != alice || j.Consent.Version != n.Consent.Version || !j.Consent.At.Equal(n.Consent.At) || j.Voice != nil {
		t.Fatalf("consent %+v, voice %+v", j.Consent, j.Voice)
	}
	if err := q.work(ctx, id); err != nil {
		t.Fatal(err)
	}
	if j := get(t, q, id); j.Status != Done || sent.Consent == nil || len(sent.Inputs) != 1 {
		t.Fatalf("%s, sent with %+v and %d inputs", j.Status, sent.Consent, len(sent.Inputs))
	}

	// A word with no sound is kept with nothing: a run of the model's own
	// voice needs none.
	plain := job(alice, speechOffer)
	plain.Consent = word(alice)
	id = enqueue(t, q, plain)
	if j := get(t, q, id); j.Consent != nil {
		t.Errorf("a word kept for a run that clones nothing: %+v", j.Consent)
	}
}

// A dubbing clones the speakers from the soundtrack of a video as from a
// sound: a video among a voice run's files needs the person's word too, and
// the job keeps it.
func TestAVideoToDubKeepsThePersonsWord(t *testing.T) {
	p := newFake()
	q, pool := voiceQueue(t, p)
	ctx := context.Background()
	n := job(alice, speechOffer)
	n.Inputs = []int64{fileOf(t, pool, alice, "video/mp4")}
	if _, _, err := q.Enqueue(ctx, n); !errors.Is(err, ErrNoConsent) {
		t.Fatalf("a video with no word: %v, want ErrNoConsent", err)
	}
	n.Consent = word(alice)
	id := enqueue(t, q, n)
	if j := get(t, q, id); j.Consent == nil || j.Consent.By != alice {
		t.Fatalf("consent %+v", j.Consent)
	}
	// A picture clones nothing.
	pic := job(alice, speechOffer)
	pic.Inputs = []int64{fileOf(t, pool, alice, "image/png")}
	if _, _, err := q.Enqueue(ctx, pic); err != nil {
		t.Fatalf("a picture: %v", err)
	}
}

// A job whose word was lost (a row written by hand, an old binary) is never
// sent: the worker asks again before any adapter.
func TestAWorkerSendsNoCloneWithoutTheWord(t *testing.T) {
	p := newFake()
	q, pool := voiceQueue(t, p)
	ctx := context.Background()
	n := job(alice, speechOffer)
	n.Inputs = []int64{sound(t, pool, alice)}
	n.Consent = word(alice)
	id := enqueue(t, q, n)
	if _, err := pool.Exec(ctx, `DELETE FROM framy.job_voice WHERE job_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := q.work(ctx, id); err != nil {
		t.Fatal(err)
	}
	j := get(t, q, id)
	if j.Status != Failed || j.ErrorClass != Invalid || !strings.Contains(j.Error, "confirmed") || p.count(p.submits, id) != 0 {
		t.Fatalf("%s %s %q, %d sent", j.Status, j.ErrorClass, j.Error, p.count(p.submits, id))
	}
}

// A run speaks with a stored voice of the person's at the offer's provider
// that has not expired; a run that goes well moves its day on by the time
// since it was last used.
func TestAStoredVoiceSpeaksAndKeepsItsDay(t *testing.T) {
	p := newFake()
	var sent Job
	p.submit = func(_ context.Context, j Job) (Submission, error) {
		sent = j
		return Submission{Outcome: &Outcome{Results: []Result{{ContentType: "audio/wav", Data: []byte("RIFF")}}}}, nil
	}
	q, pool := voiceQueue(t, p)
	ctx := context.Background()
	mine := storedVoice(t, pool, alice, "gemini", "100 days")
	bobs := storedVoice(t, pool, bob, "gemini", "100 days")
	gone := storedVoice(t, pool, alice, "gemini", "-1 day")
	elsewhere := storedVoice(t, pool, alice, "xai", "100 days")

	for name, v := range map[string]int64{"bob's": bobs, "expired": gone, "of another provider": elsewhere, "none": 987654} {
		n := job(alice, geminiVoiceOffer)
		n.Voice, n.Consent = v, word(alice)
		if _, _, err := q.Enqueue(ctx, n); !errors.Is(err, ErrNoVoice) {
			t.Errorf("%s: %v, want ErrNoVoice", name, err)
		}
	}
	n := job(alice, geminiVoiceOffer)
	n.Voice = mine
	if _, _, err := q.Enqueue(ctx, n); !errors.Is(err, ErrNoConsent) {
		t.Fatalf("no word: %v", err)
	}
	// Only a voice run speaks with a voice of the person's.
	img := job(alice, imageOffer)
	img.Voice, img.Consent = mine, word(alice)
	if _, _, err := q.Enqueue(ctx, img); !errors.Is(err, ErrNoVoice) {
		t.Fatalf("an image with a voice: %v", err)
	}

	n.Consent = word(alice)
	id := enqueue(t, q, n)
	before := scalar[time.Time](t, pool, `SELECT expires_at FROM framy.voice WHERE id = $1`, mine)
	if err := q.work(ctx, id); err != nil {
		t.Fatal(err)
	}
	if j := get(t, q, id); j.Status != Done || sent.Voice == nil || sent.Voice.ID != mine || !strings.HasPrefix(sent.Voice.ProviderVoiceID, "voice_") {
		t.Fatalf("%s, sent with %+v", j.Status, sent.Voice)
	}
	after := scalar[time.Time](t, pool, `SELECT expires_at FROM framy.voice WHERE id = $1`, mine)
	used := scalar[time.Time](t, pool, `SELECT last_used_at FROM framy.voice WHERE id = $1`, mine)
	// Created ten days ago and never used: the day moves on by ten days.
	if moved := after.Sub(before); moved < 10*24*time.Hour-time.Minute || moved > 10*24*time.Hour+time.Minute || time.Since(used) > time.Minute {
		t.Errorf("the day moved %s, last used %s", moved, used)
	}
	// The voice deleted before the run: the run fails before it is sent.
	id = enqueue(t, q, n)
	if _, err := pool.Exec(ctx, `DELETE FROM framy.voice WHERE id = $1`, mine); err != nil {
		t.Fatal(err)
	}
	if err := q.work(ctx, id); err != nil {
		t.Fatal(err)
	}
	if j := get(t, q, id); j.Status != Failed || j.ErrorClass != Storage || p.count(p.submits, id) != 0 {
		t.Errorf("%s %s, %d sent", j.Status, j.ErrorClass, p.count(p.submits, id))
	}
}

// A voice of Fish's library is one the samples sync keeps (voice_sample):
// any other id may be a clone of someone's made at Fish, and no job is made
// with it. Another model's voice is no library id and is not asked about.
func TestAFishVoiceIsOneOfTheLibrarys(t *testing.T) {
	q, pool := voiceQueue(t, newFake())
	ctx := context.Background()
	const public, someones = "8ef4a238714b45718ce04243307c57a7", "0123456789abcdef0123456789abcdef"
	fish := catalog.Offer{ID: "openrouter:fish-audio/s2.1-pro", ModelID: "fish-audio/s2.1-pro", Provider: "openrouter", ProviderModelID: "fish-audio/s2.1-pro", Kind: catalog.Speech}
	for _, stmt := range []string{
		`INSERT INTO framy.catalog_model (id, kind, name, maker) VALUES ('fish-audio/s2.1-pro', 'speech', 'S2.1 Pro', 'fish') ON CONFLICT DO NOTHING`,
		`INSERT INTO framy.catalog_offer (id, model_id, provider, provider_model_id, name, fetched_at)
		   VALUES ('openrouter:fish-audio/s2.1-pro', 'fish-audio/s2.1-pro', 'openrouter', 'fish-audio/s2.1-pro', 'S2.1 Pro', now()) ON CONFLICT DO NOTHING`,
		`INSERT INTO framy.voice_sample (model, voice, origin, source_url, r2_key, content_type, size_bytes, checksum, fetched_at)
		   VALUES ('fish-audio/s2.1-pro', '` + public + `', 'synced', 'https://fish.example/a.mp3', 'samples/a', 'audio/mpeg', 10, repeat('a', 64), now())
		   ON CONFLICT DO NOTHING`,
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM framy.voice_sample WHERE model = 'fish-audio/s2.1-pro'`)
	})
	for voice, want := range map[any]error{someones: ErrNotLibraryVoice, 7: ErrNotLibraryVoice, public: nil} {
		n := job(alice, fish)
		n.Settings = map[string]any{"voice": voice}
		_, _, err := q.Enqueue(ctx, n)
		if !errors.Is(err, want) && !(want == nil && err == nil) {
			t.Errorf("voice %v: %v, want %v", voice, err, want)
		}
	}
	// The same id on another model's free-text voice is not Fish's to judge.
	n := job(alice, speechOffer)
	n.Settings = map[string]any{"voice": someones}
	if _, _, err := q.Enqueue(ctx, n); err != nil {
		t.Errorf("another model: %v", err)
	}
	for voice, want := range map[string]bool{public: true, someones: false} {
		if got, err := IsLibraryVoice(ctx, pool, fish.ModelID, voice); err != nil || got != want {
			t.Errorf("IsLibraryVoice(%s) = %v, %v", voice, got, err)
		}
	}
}
