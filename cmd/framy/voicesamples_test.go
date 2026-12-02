// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/samples"
)

type memSamples struct{ rows map[[2]string]samples.Sample }

func (m *memSamples) List(_ context.Context, model string) ([]samples.Sample, error) {
	var out []samples.Sample
	for k, s := range m.rows {
		if k[0] == model {
			out = append(out, s)
		}
	}
	return out, nil
}
func (m *memSamples) Get(_ context.Context, model, voice string) (samples.Sample, error) {
	if s, ok := m.rows[[2]string{model, voice}]; ok {
		return s, nil
	}
	return samples.Sample{}, samples.ErrNotFound
}
func (m *memSamples) Save(_ context.Context, s samples.Sample) error {
	m.rows[[2]string{s.Model, s.Voice}] = s
	return nil
}

type namesFile struct{ model, voice string }

func (namesFile) Name() string { return "names" }
func (n namesFile) URLs(_ context.Context, model string, _ []string) (map[string]string, error) {
	if model == n.model {
		return map[string]string{n.voice: "https://maker.test/" + n.voice + ".mp3"}, nil
	}
	return nil, nil
}

type spy struct {
	plans   []samples.Plan
	budgets []float64
}

func (s *spy) Run(_ context.Context, p samples.Plan, budget float64) (samples.Result, error) {
	s.plans, s.budgets = append(s.plans, p), append(s.budgets, budget)
	return samples.Result{Made: len(p.Items), SpentUSD: p.USD}, nil
}

func voiceModel(id string, voices ...string) catalog.Model {
	values := make([]any, len(voices))
	for i, v := range voices {
		values[i] = v
	}
	return catalog.Model{ID: id, Kind: catalog.Speech, Offers: []catalog.Offer{{
		ID: "openrouter:" + id, Provider: catalog.OpenRouter, Kind: catalog.Speech,
		Params: map[string]catalog.Param{"voice": {Type: catalog.Enum, Values: values}},
		Routes: []catalog.Route{{Provider: "up", Prices: []catalog.Price{{Billable: catalog.InputText, Unit: catalog.UnitCharacter, CostUSD: 0.00002}}}},
	}}}
}

func rigSynthesis() (synthesis, *memSamples) {
	records := &memSamples{rows: map[[2]string]samples.Sample{}}
	// a has a sample kept, b a public file named but not kept, c nothing.
	records.rows[[2]string{"acme/tts", "a"}] = samples.Sample{Model: "acme/tts", Voice: "a"}
	return synthesis{
		models: []catalog.Model{voiceModel("acme/tts", "a", "b", "c")}, records: records,
		sources: []samples.Source{namesFile{"acme/tts", "b"}}, log: slog.New(slog.DiscardHandler),
		now: func() time.Time { return time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC) },
	}, records
}

// Without the flag nothing is made and nothing is brought in: the command
// has no way to spend, since it has nothing to spend with.
func TestSynthesizeIsADryRunWithoutGo(t *testing.T) {
	d, _ := rigSynthesis()
	d.sync = func(context.Context) error { t.Error("a dry run synced"); return nil }
	s := &spy{}
	d.synth = s
	var out bytes.Buffer
	if err := d.run(context.Background(), &out, false, 1); err != nil {
		t.Fatal(err)
	}
	if len(s.plans) != 0 {
		t.Fatal("a dry run synthesized")
	}
	text := out.String()
	// c only: a has its sample, and b is a file the sync brings in.
	for _, want := range []string{"1 voices on 1 models", "acme/tts", " c ", "Total: 1 voices", "Nothing was spent"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, " a  ") || strings.Contains(text, " b  ") {
		t.Errorf("the plan lists a voice that needs nothing:\n%s", text)
	}
}

func TestSynthesizeWithGoSyncsFirstAndMakesWhatIsStillMissing(t *testing.T) {
	d, records := rigSynthesis()
	synced := false
	d.sync = func(context.Context) error { synced = true; return nil } // the file of b is gone: nothing kept
	s := &spy{}
	d.synth = s
	var out bytes.Buffer
	if err := d.run(context.Background(), &out, true, 0.5); err != nil {
		t.Fatal(err)
	}
	if !synced || len(s.plans) != 1 || s.budgets[0] != 0.5 {
		t.Fatalf("synced %v, plans %d, budgets %v", synced, len(s.plans), s.budgets)
	}
	// After the sync only what is kept counts: b's file did not come, so b is made too.
	var voices []string
	for _, it := range s.plans[0].Items {
		voices = append(voices, it.Voice)
	}
	if strings.Join(voices, ",") != "b,c" {
		t.Errorf("voices %v", voices)
	}
	_ = records
}

func TestSynthesizeRefusesAPlanOverTheBudget(t *testing.T) {
	d, _ := rigSynthesis()
	d.sync = func(context.Context) error { return nil }
	s := &spy{}
	d.synth = s
	err := d.run(context.Background(), new(bytes.Buffer), true, 0.0000001)
	if err == nil || !strings.Contains(err.Error(), "over the budget") || len(s.plans) != 0 {
		t.Errorf("err %v, plans %d", err, len(s.plans))
	}
}

func TestSynthesizeStopsWhenTheFreeSyncFails(t *testing.T) {
	d, _ := rigSynthesis()
	d.sync = func(context.Context) error { return errors.New("r2 is down") }
	s := &spy{}
	d.synth = s
	if err := d.run(context.Background(), new(bytes.Buffer), true, 1); err == nil || len(s.plans) != 0 {
		t.Errorf("err %v, plans %d", err, len(s.plans))
	}
}

func TestVoiceSamplesCommandWantsAKnownCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	for _, args := range [][]string{nil, {"spend"}, {"sync", "--go"}} {
		if code := voiceSamplesMain(args, &out, &errOut); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	if !strings.Contains(errOut.String(), "usage: framy voice-samples") {
		t.Errorf("no usage in %q", errOut.String())
	}
}
