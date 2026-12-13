// SPDX-License-Identifier: Apache-2.0

package samples

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/catalog/catalogtest"
	"github.com/asterfield-dev/framy/internal/price"
	"github.com/asterfield-dev/framy/internal/providers/openrouter"
	"github.com/asterfield-dev/framy/internal/r2/r2test"
)

func nothingHave(string, string) bool { return false }

func itemsOf(p Plan, model string) []Planned {
	var out []Planned
	for _, it := range p.Items {
		if it.Model == model {
			out = append(out, it)
		}
	}
	return out
}

func TestThePlanListsOnlyVoicesWithNoSample(t *testing.T) {
	m := speechModel("acme/tts", "a", "b", "c", "d")
	have := func(model, voice string) bool { return model == "acme/tts" && (voice == "a" || voice == "b") }
	p := BuildPlan([]catalog.Model{m}, have, time.Now())
	if len(p.Items) != 2 || p.Items[0].Voice != "c" || p.Items[1].Voice != "d" {
		t.Fatalf("items %+v", p.Items)
	}
	it := p.Items[0]
	if it.Language != "en" || it.Text != Lines["en"] || it.Format != "" {
		t.Errorf("item %+v", it)
	}
	// The estimate is the catalog's rate for the characters of the line, as
	// the site shows it, and the total is their sum.
	want := price.Of(m, m.Offers[0], price.Request{Prompt: Lines["en"], Settings: map[string]any{"voice": "c"}}).Most()
	if want <= 0 || it.USD != want {
		t.Errorf("estimate %v, want %v", it.USD, want)
	}
	if p.USD != it.USD+p.Items[1].USD || p.Unpriced != 0 {
		t.Errorf("total %v of %+v", p.USD, p.Items)
	}
}

func TestThePlanLeavesOutWhatNeedsNoSample(t *testing.T) {
	dep := speechModel("acme/old", "a", "b")
	dep.Traits.Deprecated = &catalog.Deprecation{ShutsDown: "2026-12-18", Successor: "acme/new"}
	pcm := speechModel("acme/pcm", "a")
	pcm.Offers[0].Params["response_format"] = catalog.Param{Type: catalog.Enum, Values: []any{"pcm"}}
	wavOnly := speechModel("acme/wav", "a")
	wavOnly.Offers[0].Params["response_format"] = catalog.Param{Type: catalog.Enum, Values: []any{"pcm", "wav"}}
	both := speechModel("acme/both", "a")
	both.Offers[0].Params["response_format"] = catalog.Param{Type: catalog.Enum, Values: []any{"pcm", "wav", "mp3"}}
	library := speechModel("fish-audio/s2.1-pro") // free text: no voices to go through
	seed := speechModel("bytedance-seed/seed-tts-3-0", "multi_male_ryan_v3_uranus_bigtts", "multi_female_zendaya_p1_v3_uranus_bigtts")
	image := catalog.Model{ID: "x/img", Kind: catalog.Image}
	direct := speechModel("acme/direct", "a")
	direct.Offers[0].Provider = catalog.XAI

	p := BuildPlan([]catalog.Model{dep, pcm, wavOnly, both, library, seed, image, direct}, nothingHave, time.Now())
	got := map[string]string{}
	for _, it := range p.Items {
		got[it.Model+"/"+it.Voice] = it.Format
	}
	want := map[string]string{
		"acme/wav/a": "wav", "acme/both/a": "mp3",
		// The five celebrity voices are never made.
		"bytedance-seed/seed-tts-3-0/multi_male_ryan_v3_uranus_bigtts": "",
	}
	if len(got) != len(want) {
		t.Errorf("items %v, want %v", got, want)
	}
	for k, f := range want {
		if g, ok := got[k]; !ok || g != f {
			t.Errorf("%s: %q %v, want %q", k, g, ok, f)
		}
	}
	why := map[string]string{}
	for _, s := range p.Skipped {
		why[s.Model] = s.Why
	}
	if !strings.Contains(why["acme/old"], "shutting it down on 2026-12-18") || !strings.Contains(why["acme/pcm"], "PCM") || !strings.Contains(why["acme/direct"], "no OpenRouter offer") {
		t.Errorf("skipped %v", why)
	}
}

func TestAVoiceReadsInItsOwnLanguage(t *testing.T) {
	for _, c := range []struct{ model, voice, want string }{
		{"microsoft/mai-voice-2.1", "de-DE-Klaus:MAI-Voice-2.1", "de"},
		{"microsoft/mai-voice-2.1", "nb-NO-Grant:MAI-Voice-2.1", "nb"},
		{"microsoft/mai-voice-2.1", "xx-XX-Nobody:MAI-Voice-2.1", "en"}, // a language with no line
		{"hexgrad/kokoro-82m", "jf_alpha", "ja"},
		{"hexgrad/kokoro-82m", "zm_yunxi", "zh"},
		{"hexgrad/kokoro-82m", "af_heart", "en"},
		{"hexgrad/kokoro-82m", "ef_dora", "es"},
		{"hexgrad/kokoro-82m", "x", "en"},
		{"google/gemini-3.8-flash-tts", "Kore", "en"},
		{"elevenlabs/eleven-v4", "de-DE-Klaus", "en"},            // only the models that name it
		{"assemblyai/assemblyai-tts-1-1", "aai-magdalena", "de"}, // its maker's documentation says it
		{"qwen/qwen-audio-3.1-tts-flash", "qwen-audio-3.1-tts-flash-veter_ru", "ru"},
		{"qwen/qwen-audio-3.1-tts-flash", "qwen-audio-3.1-tts-flash-solglimt_nn", "nb"},
		{"qwen/qwen-audio-3.1-tts-flash", "qwen-audio-3.1-tts-flash-hiraya_tl", "en"}, // fil, which has no line
		{"qwen/qwen-audio-3.1-tts-flash", "qwen-audio-3.1-tts-flash-aurora_pt_br", "pt"},
		{"qwen/qwen-audio-3.1-tts-flash", "qwen-audio-3.1-tts-flash-zetwal_crs", "en"}, // a language with no line
	} {
		if got := LanguageOf(c.model, c.voice); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.model, c.voice, got, c.want)
		}
	}
	for lang, line := range Lines {
		if n := len([]rune(line)); n < 10 || n > 60 {
			t.Errorf("the line of %s has %d characters", lang, n)
		}
	}
}

// A voice's language is named only where its id says it.
func TestVoiceLanguage(t *testing.T) {
	for _, c := range []struct{ model, voice, want string }{
		{"microsoft/mai-voice-2.1", "de-DE-Klaus:MAI-Voice-2.1", "de"},
		{"hexgrad/kokoro-82m", "jf_alpha", "ja"},
		{"deepgram/aura-2", "aura-2-thalia-en", "en"},
		{"deepgram/aura-2", "aura-2-ama-ja", "ja"},
		{"mistralai/voxtral-mini-tts-3-0", "gb_oliver_sad", "en"},
		{"mistralai/voxtral-mini-tts-3-0", "fr_marie_neutral", "fr"},
		{"mistralai/voxtral-mini-tts-3-0", "voice_589", ""},
		{"google/gemini-3.8-flash-tts", "Kore", ""},
		{"elevenlabs/eleven-v4", "george", ""},
		{"qwen/qwen-audio-3.1-tts-flash", "qwen-audio-3.1-tts-flash-veter_ru", "ru"},
		{"qwen/qwen-audio-3.1-tts-flash", "qwen-audio-3.1-tts-flash-zoria_uk", "uk"},
		{"qwen/qwen-audio-3.1-tts-flash", "qwen-audio-3.1-tts-flash-zorka_be", "be"},
		{"qwen/qwen-audio-3.1-tts-flash", "qwen-audio-3.1-tts-flash-brisa_es_mx", "es"},
		{"qwen/qwen-audio-3.1-tts-flash", "qwen-audio-3.1-tts-flash-solglimt_nn", "nb"},
		{"qwen/qwen-audio-3.1-tts-flash", "qwen-audio-3.1-tts-flash-hiraya_tl", "fil"},
		{"qwen/qwen-audio-3.1-tts-flash", "qwen-audio-3.1-tts-flash-aurora_pt_br", "pt"},
		{"qwen/qwen-audio-3.1-tts-flash", "qwen-audio-3.1-tts-flash-bituon_ceb", "ceb"},
		{"qwen/qwen-audio-3.1-tts-flash", "Emily_v3.1", ""},
		{"qwen/qwen-audio-3.1-tts-flash", "longanhuan_v3.1", ""},
		{"qwen/qwen-audio-3.0-tts-plus", "longanlingxin", ""},
	} {
		if got := VoiceLanguage(c.model, c.voice); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.model, c.voice, got, c.want)
		}
	}
}

func TestWritePlanShowsEverythingTheOwnerDecidesOn(t *testing.T) {
	m := speechModel("microsoft/mai-voice-2.1", "de-DE-Klaus:MAI-Voice-2.1", "en-US-Ethan:MAI-Voice-2.1")
	dep := speechModel("acme/old", "a")
	dep.Traits.Deprecated = &catalog.Deprecation{ShutsDown: "2026-12-31"}
	p := BuildPlan([]catalog.Model{m, dep}, nothingHave, time.Now())
	var out bytes.Buffer
	WritePlan(&out, p, 1)
	text := out.String()
	for _, want := range []string{
		"2 voices on 1 models", Lines["de"], Lines["en"],
		"microsoft/mai-voice-2.1", "de-DE-Klaus:MAI-Voice-2.1", "en-US-Ethan:MAI-Voice-2.1",
		"acme/old", "shutting it down on 2026-12-31", "Total: 2 voices", "(budget $1.00)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the plan does not say %q:\n%s", want, text)
		}
	}
}

// HeyGen makes raw PCM only, at a rate the speech adapter knows: its twenty
// voices are in the plan, built from the catalog as the sync builds it, and
// priced as the paid runs the synthesis makes, though Turbo lists a free
// variant. The 14 of fal.ai's 24 HeyGen voices that the 1 December OpenRouter
// fixture does not list yet are left out with a reason, since the synthesis
// runs on OpenRouter; the 10 shared voices use the same lowercase ids.
func TestThePlanHasHeyGensVoicesAndWhatTheyCost(t *testing.T) {
	snap, _ := catalogtest.Built(t)
	p := BuildPlan(catalogtest.Shown(snap.Models), nothingHave, catalogtest.When)
	for _, model := range []string{"heygen/heygen-voice-1", "heygen/heygen-voice-1-turbo"} {
		items := itemsOf(p, model)
		if len(items) != 10 {
			t.Fatalf("%s: %d voices in the plan, want 10; skipped %+v", model, len(items), p.Skipped)
		}
		if !slices.Contains(p.Skipped, Skip{Model: model, Voices: 14, Why: "voices OpenRouter does not take, only another provider"}) {
			t.Errorf("%s: fal.ai's voices are not left out: %+v", model, p.Skipped)
		}
		for _, it := range items {
			if it.Format != "pcm" || it.PCMRate != 44100 || it.USD <= 0 || it.Note != "" {
				t.Errorf("%+v", it)
			}
		}
	}
	var out bytes.Buffer
	WritePlan(&out, p, 0)
	for _, want := range []string{"heygen/heygen-voice-1-turbo", fmt.Sprintf("--budget %.2f", SuggestedBudget(p.USD))} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the plan does not say %q", want)
		}
	}
}

func TestTheSuggestedBudgetIsAboveTheTotal(t *testing.T) {
	for _, total := range []float64{0, 0.001, 0.3291, 1.23, 2.0000000000000004} {
		if got := SuggestedBudget(total); got <= total || got > total+0.0200001 {
			t.Errorf("%v: %v", total, got)
		}
	}
}

func TestSynthesisPutsRawPCMInAWAV(t *testing.T) {
	pcm := []byte{1, 0, 2, 0, 3, 0, 4, 0}
	var asked map[string]any
	answer := "audio/pcm"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&asked)
		w.Header().Set("Content-Type", answer)
		_, _ = w.Write(pcm)
	}))
	defer srv.Close()
	m := speechModel("heygen/heygen-voice-1", "nadine")
	params := map[string]catalog.Param{
		"voice":           {Type: catalog.Enum, Values: []any{"nadine"}},
		"response_format": {Type: catalog.Enum, Values: []any{"pcm"}},
	}
	m.Offers[0].Params = params
	m.Offers[0].Routes[0].Provider, m.Offers[0].Routes[0].Params = "heygen", params
	plan := BuildPlan([]catalog.Model{m}, nothingHave, time.Now())
	bucket, records := r2test.New(t), newRecords()
	s := &Synthesizer{HTTP: srv.Client(), Base: srv.URL, Key: "k", Records: records, Bucket: bucket.Client(t), Log: slog.New(slog.DiscardHandler)}
	res, err := s.Run(context.Background(), plan, 1)
	if err != nil || res.Made != 1 {
		t.Fatalf("result %+v %v, plan %+v", res, err, plan)
	}
	if asked["response_format"] != "pcm" || asked["model"] != "heygen/heygen-voice-1" {
		t.Errorf("request %v", asked)
	}
	smp, err := records.Get(context.Background(), "heygen/heygen-voice-1", "nadine")
	if err != nil || smp.ContentType != "audio/wav" {
		t.Fatalf("sample %+v %v", smp, err)
	}
	o, ok := bucket.Get(smp.Key)
	if !ok || !bytes.Equal(o.Data, openrouter.WAV(pcm, 44100)) {
		t.Errorf("the object is not the PCM in a WAV at 44.1 kHz")
	}

	// An error with a 200 is no PCM to put in a WAV.
	answer = "application/json"
	records, bucket = newRecords(), r2test.New(t)
	s.Records, s.Bucket = records, bucket.Client(t)
	if res, _ = s.Run(context.Background(), plan, 1); res.Made != 0 || res.Failed != 1 || len(bucket.Keys()) != 0 {
		t.Errorf("result %+v, keys %v", res, bucket.Keys())
	}
}

// fakeRouter is OpenRouter's /audio/speech.
type fakeRouter struct {
	*httptest.Server
	calls atomic.Int32
	seen  []map[string]any
	auth  []string
	fail  func(n int) bool
}

func newRouter(t *testing.T) *fakeRouter {
	t.Helper()
	f := &fakeRouter{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(f.calls.Add(1))
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.seen = append(f.seen, body)
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		if r.URL.Path != "/audio/speech" || r.Method != http.MethodPost {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if f.fail != nil && f.fail(n) {
			http.Error(w, `{"error":"no credits for sk-or-secret"}`, http.StatusPaymentRequired)
			return
		}
		w.Header().Set("X-Generation-Id", "gen-1")
		_, _ = w.Write(mp3)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeRouter) synth(t *testing.T, records Records, bucket *r2test.Server) *Synthesizer {
	return &Synthesizer{
		HTTP: f.Client(), Base: f.URL, Key: "sk-or-secret", UserAgent: "framy-test",
		Records: records, Bucket: bucket.Client(t), Prefix: "p/", Log: slog.New(slog.DiscardHandler),
		Now: func() time.Time { return time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC) },
	}
}

func TestSynthesisMakesTheSamplesOnTheOwnersKey(t *testing.T) {
	m := speechModel("acme/tts", "a", "b")
	m.Offers[0].Params["response_format"] = catalog.Param{Type: catalog.Enum, Values: []any{"pcm", "mp3"}}
	plan := BuildPlan([]catalog.Model{m}, nothingHave, time.Now())
	router, bucket, records := newRouter(t), r2test.New(t), newRecords()
	s := router.synth(t, records, bucket)

	res, err := s.Run(context.Background(), plan, 1)
	if err != nil {
		t.Fatal(err)
	}
	if res.Made != 2 || res.Failed != 0 || res.SpentUSD != plan.USD {
		t.Fatalf("result %+v, plan %v", res, plan.USD)
	}
	if router.auth[0] != "Bearer sk-or-secret" {
		t.Errorf("Authorization %q", router.auth[0])
	}
	if b := router.seen[0]; b["model"] != "acme/tts" || b["voice"] != "a" || b["input"] != Lines["en"] || b["response_format"] != "mp3" {
		t.Errorf("request %v", b)
	}
	smp, err := records.Get(context.Background(), "acme/tts", "a")
	if err != nil || smp.Origin != Synthesized || smp.SourceURL != "" || smp.ContentType != "audio/mpeg" || !strings.HasPrefix(smp.Key, "p/voice/") {
		t.Errorf("sample %+v %v", smp, err)
	}
	if o, ok := bucket.Get(smp.Key); !ok || !bytes.Equal(o.Data, mp3) {
		t.Error("the sound is not in the bucket")
	}

	// A second run pays for nothing: every voice has its sample.
	res, err = s.Run(context.Background(), plan, 1)
	if err != nil || res.Made != 0 || res.Skipped != 2 || router.calls.Load() != 2 {
		t.Errorf("second run %+v %v, %d calls", res, err, router.calls.Load())
	}
}

func TestSynthesisStopsAtTheBudget(t *testing.T) {
	plan := BuildPlan([]catalog.Model{speechModel("acme/tts", "a", "b", "c")}, nothingHave, time.Now())
	router, bucket, records := newRouter(t), r2test.New(t), newRecords()
	res, err := router.synth(t, records, bucket).Run(context.Background(), plan, plan.Items[0].USD*1.5)
	if err != nil || res.Made != 1 || res.Skipped != 2 || router.calls.Load() != 1 {
		t.Errorf("result %+v %v, %d calls", res, err, router.calls.Load())
	}
}

func TestSynthesisStopsWhenTheKeyIsRefusedAndNeverSaysIt(t *testing.T) {
	plan := BuildPlan([]catalog.Model{speechModel("acme/tts", "a", "b", "c", "d", "e")}, nothingHave, time.Now())
	router, bucket, records := newRouter(t), r2test.New(t), newRecords()
	router.fail = func(int) bool { return true }
	res, err := router.synth(t, records, bucket).Run(context.Background(), plan, 1)
	if err == nil || res.Failed != MaxInRow || router.calls.Load() != MaxInRow {
		t.Fatalf("result %+v %v, %d calls", res, err, router.calls.Load())
	}
	if strings.Contains(err.Error(), "sk-or-secret") {
		t.Errorf("the key is in the error: %v", err)
	}
	if rows, _ := records.List(context.Background(), "acme/tts"); len(rows) != 0 {
		t.Errorf("rows %+v", rows)
	}
}

func TestSynthesisRefusesWhatIsNotASound(t *testing.T) {
	plan := BuildPlan([]catalog.Model{speechModel("acme/tts", "a")}, nothingHave, time.Now())
	bucket, records := r2test.New(t), newRecords()
	html := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html>") }))
	defer html.Close()
	s := &Synthesizer{HTTP: html.Client(), Base: html.URL, Key: "k", Records: records, Bucket: bucket.Client(t), Log: slog.New(slog.DiscardHandler)}
	res, _ := s.Run(context.Background(), plan, 1)
	if res.Made != 0 || res.Failed != 1 || len(bucket.Keys()) != 0 {
		t.Errorf("result %+v, keys %v", res, bucket.Keys())
	}
}
