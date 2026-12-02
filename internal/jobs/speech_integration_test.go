// SPDX-License-Identifier: Apache-2.0
//go:build integration

package jobs

import (
	"context"
	"testing"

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
	p.submit = func(context.Context, Job) (Submission, error) {
		return Submission{ProviderJobID: "gen-voice-1", Outcome: &Outcome{Results: []Result{{ContentType: "audio/mpeg", Data: []byte("ID3\x04")}}}}, nil
	}
	q, pool := testQueue(t, p)
	ctx := context.Background()
	for _, stmt := range []string{
		`INSERT INTO framy.catalog_model (id, kind, name, maker) VALUES ('test/voice', 'speech', 'Test voice', 'test') ON CONFLICT DO NOTHING`,
		`INSERT INTO framy.catalog_offer (id, model_id, provider, provider_model_id, name, fetched_at)
		   VALUES ('openrouter:test/voice', 'test/voice', 'openrouter', 'test/voice', 'Test voice', now()) ON CONFLICT DO NOTHING`,
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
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
}
