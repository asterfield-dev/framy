// SPDX-License-Identifier: Apache-2.0
//go:build integration

package jobs

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/price"
)

var speechOffer = catalog.Offer{ID: "openrouter:test/voice", ModelID: "test/voice", Provider: "openrouter", ProviderModelID: "test/voice", Kind: catalog.Speech}

// A voice is a job as a picture is: its text is the prompt, its voice,
// language and format are settings, and it waits in a queue of its own
// (migration 042 lets the kind in). OpenRouter answers it with the sound
// and the id its charge is read by, which the job keeps (#111).
func TestAVoiceIsAJobOfItsOwnQueue(t *testing.T) {
	p := newFake()
	var left time.Duration
	p.submit = func(ctx context.Context, _ Job) (Submission, error) {
		d, _ := ctx.Deadline()
		left = time.Until(d)
		return Submission{ProviderJobID: "gen-voice-1", Outcome: &Outcome{Results: []Result{{ContentType: "audio/mpeg", Data: []byte("ID3\x04")}}}}, nil
	}
	q, pool := testQueue(t, p)
	ctx := context.Background()
	addVoiceOffer(t, pool)
	n := job(alice, speechOffer)
	n.Prompt = "Привіт, як справи?"
	n.Settings = map[string]any{"voice": "Kore", "language": "uk", "response_format": "mp3"}
	n.Estimate = &price.Estimate{
		Offer: speechOffer.ID, USD: 0.0003, MaxUSD: 0.0005, Kind: price.About,
		Lines: []price.Line{{Billable: catalog.InputText, Unit: catalog.UnitByte, Quantity: 33, RateUSD: 0.000015, USD: 0.000495}},
	}
	id := enqueue(t, q, n)

	queue := scalar[string](t, pool, `SELECT r.queue FROM framy.river_job r JOIN framy.job j ON j.river_job_id = r.id WHERE j.id = $1`, id)
	if queue != QueueOpenRouterSpeech {
		t.Fatalf("queue %q, want %q", queue, QueueOpenRouterSpeech)
	}
	// The attempt has a voice's limits, on any provider's queue.
	if speech := scalar[bool](t, pool, `SELECT COALESCE((r.args->>'speech')::boolean, false) FROM framy.river_job r JOIN framy.job j ON j.river_job_id = r.id WHERE j.id = $1`, id); !speech {
		t.Fatal("the River job of a voice does not say it is one")
	}
	j := get(t, q, id)
	if j.Kind != catalog.Speech || j.Prompt != n.Prompt || j.Settings["voice"] != "Kore" || j.Settings["language"] != "uk" || j.Settings["response_format"] != "mp3" {
		t.Fatalf("job: kind %s, prompt %q, settings %v", j.Kind, j.Prompt, j.Settings)
	}

	if err := q.work(ctx, id); err != nil {
		t.Fatal(err)
	}
	j = get(t, q, id)
	if j.Status != Done || j.ProviderJobID != "gen-voice-1" || j.ActualUSD != nil || j.EstimateUSD == nil || *j.EstimateUSD != 0.0003 {
		t.Fatalf("job: %s, provider id %q, actual %v, estimate %v", j.Status, j.ProviderJobID, j.ActualUSD, j.EstimateUSD)
	}
	if kept := p.count(p.kept, id); kept != 1 {
		t.Fatalf("kept %d results", kept)
	}
	if left <= speechCall || left > speechCall+SpeechCostWait {
		t.Errorf("the call had %s, want the request's %s and the cost's %s", left, speechCall, SpeechCostWait)
	}
}

func addVoiceOffer(t *testing.T, pool interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}) {
	t.Helper()
	for _, stmt := range []string{
		`INSERT INTO framy.catalog_model (id, kind, name, maker) VALUES ('test/voice', 'speech', 'Test voice', 'test') ON CONFLICT DO NOTHING`,
		`INSERT INTO framy.catalog_offer (id, model_id, provider, provider_model_id, name, fetched_at)
		   VALUES ('openrouter:test/voice', 'test/voice', 'openrouter', 'test/voice', 'Test voice', now()) ON CONFLICT DO NOTHING`,
	} {
		if _, err := pool.Exec(context.Background(), stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
}

// A voice made and not kept ends as storage with why the copy failed: the
// queue writes the error on the job, without a class and without its links,
// for the poll that cannot fetch the voice again.
func TestAVoiceNotKeptSaysWhy(t *testing.T) {
	p := newFake()
	p.submit = func(context.Context, Job) (Submission, error) {
		cost := 0.004
		return Submission{ProviderJobID: "gen-voice-2", Outcome: &Outcome{Results: []Result{{ContentType: "audio/mpeg", Data: []byte("ID3\x04")}}, CostUSD: &cost}}, nil
	}
	p.onKeep = func(context.Context, Job) error {
		return errors.New(`put "https://acct.r2.cloudflarestorage.com/framy/results/9.mp3": 503 SlowDown`)
	}
	var seen string
	p.poll = func(_ context.Context, j Job) (Outcome, error) {
		seen = j.Error
		return Outcome{}, &Error{Class: Storage, Err: errors.New("the voice could not be kept (" + j.Error + ")")}
	}
	q, pool := testQueue(t, p)
	ctx := context.Background()
	addVoiceOffer(t, pool)
	id := enqueue(t, q, job(alice, speechOffer))

	var ke *keepError
	if err := q.work(ctx, id); !errors.As(err, &ke) {
		t.Fatalf("the first attempt: %v, want a keep error", err)
	}
	if j := get(t, q, id); j.Status != Running || j.ErrorClass != "" || !strings.Contains(j.Error, "503 SlowDown") || strings.Contains(j.Error, "cloudflarestorage") {
		t.Fatalf("%s, class %q, error %q: the error is kept without a class or a link", j.Status, j.ErrorClass, j.Error)
	}
	if err := q.work(ctx, id); err != nil {
		t.Fatal(err)
	}
	j := get(t, q, id)
	if j.Status != Failed || j.ErrorClass != Storage || !strings.Contains(j.Error, "503 SlowDown") || !strings.Contains(seen, "503 SlowDown") {
		t.Fatalf("%s %s %q (the poll saw %q): want storage, saying why", j.Status, j.ErrorClass, j.Error, seen)
	}
	if j.ActualUSD == nil || *j.ActualUSD != 0.004 {
		t.Errorf("cost %v, want the one written before the copy", j.ActualUSD)
	}
}
