// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/api"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/keys"
	"github.com/asterfield-dev/framy/internal/voices"
)

const (
	elevenV3 = "elevenlabs/eleven-v3"
	grokTTS  = "x-ai/grok-voice-tts-1.0"
	geminiLT = "google/gemini-3.8-flash-lite-tts"
	text     = "The red fox is back, and so is the snow."
)

func cardField(c agentapi.Card, name string) (agentapi.CardField, bool) {
	i := slices.IndexFunc(c.Fields, func(f agentapi.CardField) bool { return f.Name == name })
	if i < 0 {
		return agentapi.CardField{}, false
	}
	return c.Fields[i], true
}

func TestAVoiceCard(t *testing.T) {
	w := newWorld(t)
	code, body := w.do(http.MethodGet, agentapi.PathPrefix+"models/"+elevenV3, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var c agentapi.Card
	mustDecode(t, body, &c)
	if c.Kind != agentapi.KindSpeech || len(c.Inputs) != 0 || !strings.HasPrefix(c.Example, "framy speech ") || !strings.Contains(c.Example, "--voice ") {
		t.Fatalf("kind %s, inputs %v, example %q", c.Kind, c.Inputs, c.Example)
	}
	// ElevenLabs v3's own limit is under framy's 10,000.
	if c.Speaking == nil || c.Speaking.MaxChars != 5000 || c.Speaking.LanguageFrom != catalog.LanguageSetting {
		t.Fatalf("speaking %+v", c.Speaking)
	}
	voice, ok := cardField(c, agentapi.FieldVoice)
	if !ok || !voice.Required || len(voice.Values) < 20 || voice.Pricing {
		t.Fatalf("voice %+v", voice)
	}
	for _, name := range []string{agentapi.FieldLanguage, agentapi.FieldSpeed, agentapi.FieldFormat} {
		if _, ok := cardField(c, name); !ok {
			t.Errorf("no field %s: %+v", name, c.Fields)
		}
	}
	if c.Price == nil || c.Price.USD <= 0 {
		t.Errorf("price %+v", c.Price)
	}

	// A model with no limit of its own takes 10,000, and hears the language
	// in the words: it has no field for it.
	_, body = w.do(http.MethodGet, agentapi.PathPrefix+"models/"+geminiLT, nil)
	mustDecode(t, body, &c)
	if c.Speaking.MaxChars != catalog.MaxSpeechChars {
		t.Errorf("max chars %d", c.Speaking.MaxChars)
	}
	if _, ok := cardField(c, agentapi.FieldDirection); !ok {
		t.Errorf("no direction: %+v", c.Fields)
	}
	if _, ok := cardField(c, agentapi.FieldLanguage); ok {
		t.Error("a language on a model that takes none")
	}

	code, body = w.do(http.MethodGet, agentapi.PathPrefix+"models?kind=speech", nil)
	var list struct {
		Models []agentapi.ModelSummary `json:"models"`
	}
	mustDecode(t, body, &list)
	if code != http.StatusOK || len(list.Models) < 10 || slices.ContainsFunc(list.Models, func(m agentapi.ModelSummary) bool { return m.Kind != agentapi.KindSpeech }) {
		t.Fatalf("%d %d voices", code, len(list.Models))
	}
}

func TestAVoiceQuoteAndRun(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	req := agentapi.RunRequest{Model: elevenV3, Prompt: text, Fields: map[string]any{"voice": "adam", "language": "uk", "speed": 1.1}}

	plan := w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan
	if plan.Kind != agentapi.KindSpeech || plan.Payer.Source != agentapi.PayOpenRouter || plan.Estimate.USD <= 0 || plan.Refusal != nil {
		t.Fatalf("plan %+v", plan)
	}

	// A voice must be chosen.
	e := w.refused(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: elevenV3, Prompt: text}}, 422, agentapi.ErrBadValue)
	if e.Field != agentapi.FieldVoice || len(e.Allowed) < 20 {
		t.Errorf("no voice: %+v", e)
	}
	// A text over the model's limit, and none.
	long := req
	long.Prompt = strings.Repeat("ї", 5001)
	e = w.refused(agentapi.QuoteRequest{RunRequest: long}, 422, agentapi.ErrBadValue)
	if e.Field != "prompt" || e.Max == nil || *e.Max != 5000 {
		t.Errorf("long: %+v", e)
	}
	long.Prompt = strings.Repeat("ї", 5000)
	w.quote(agentapi.QuoteRequest{RunRequest: long})
	long.Prompt = " "
	w.refused(agentapi.QuoteRequest{RunRequest: long}, 422, agentapi.ErrBadValue)
	// A language is a tag, refused before a price is given.
	bad := req
	bad.Fields = map[string]any{"voice": "adam", "language": "Ukrainian language"}
	e = w.refused(agentapi.QuoteRequest{RunRequest: bad}, 422, agentapi.ErrBadValue)
	if e.Field != agentapi.FieldLanguage {
		t.Errorf("language: %+v", e)
	}
	// A voice is not sent to Telegram.
	dm := req
	dm.Deliver = true
	e = w.refused(agentapi.QuoteRequest{RunRequest: dm}, 422, agentapi.ErrBadValue)
	if e.Field != "deliver" {
		t.Errorf("deliver: %+v", e)
	}
	// A model that hears the language in the words has no field for it.
	w.refused(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: geminiLT, Prompt: text,
		Fields: map[string]any{"voice": "Kore", "language": "uk"}}}, 422, agentapi.ErrUnsupportedField)

	req.Shown = shownOf(plan)
	run := w.started("voice-1", req)
	job := w.queue.batches[len(w.queue.batches)-1][0]
	if job.Offer.Kind != catalog.Speech || job.Prompt != text || job.Settings["voice"] != "adam" || job.Settings["language"] != "uk" || job.Settings["speed"] != 1.1 {
		t.Fatalf("job %s %q %v", job.Offer.Kind, job.Prompt, job.Settings)
	}
	if run.Request.Kind != agentapi.KindSpeech || run.Request.Fields[agentapi.FieldVoice] != "adam" || run.Request.Fields[agentapi.FieldLanguage] != "uk" {
		t.Errorf("request %+v", run.Request)
	}
}

// A second voice reads a dialogue, and a text that is none is refused before
// a price is given.
func TestASecondVoiceTakesADialogue(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.Gemini, keys.Valid)
	req := agentapi.RunRequest{Model: geminiLT, Prompt: text, Fields: map[string]any{"voice": "Kore", "second_voice": "Puck"}}
	e := w.refused(agentapi.QuoteRequest{RunRequest: req}, 422, agentapi.ErrBadValue)
	if e.Field != "prompt" || !strings.Contains(e.Message, "Name: words") {
		t.Errorf("monologue: %+v", e)
	}
	req.Prompt = "Ann: The red fox is back.\nBen: And so is the snow."
	if plan := w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan; plan.Refusal != nil || plan.Payer.Source != agentapi.PayGemini {
		t.Errorf("plan %+v", plan)
	}
	_, body := w.do(http.MethodGet, agentapi.PathPrefix+"models/"+geminiLT, nil)
	var c agentapi.Card
	mustDecode(t, body, &c)
	if !slices.Contains(c.Rules, dialogueRule) {
		t.Errorf("rules %q", c.Rules)
	}
}

func mustDecode(t *testing.T, body []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(body, v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
}

// SpaceXSI's own offer has a voice of its own, so auto may leave it out.
func TestSpaceXSIHasAVoiceOfItsOwn(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.XAI, keys.Valid)
	plan := w.quote(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: grokTTS, Prompt: text}}).Plan
	if plan.Payer.Source != agentapi.PayXAI || plan.Refusal != nil {
		t.Fatalf("plan %+v", plan)
	}
}

const heygen = "heygen/heygen-voice-1"

// A voice cloned from a recording is priced without the model's own voice,
// and the plan says it needs the person's word, which a run must carry.
func TestACloneNeedsThePersonsWord(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	meta := agentapi.RunRequest{Model: heygen, Prompt: text, Inputs: []agentapi.Input{
		{Role: agentapi.RoleRef, Meta: &agentapi.FileMeta{ContentType: "audio/wav", Bytes: 600_000, Seconds: 20}}}}
	plan := w.quote(agentapi.QuoteRequest{RunRequest: meta}).Plan
	if plan.Refusal != nil || plan.Estimate.USD <= 0 || plan.Consent == nil || plan.Consent.ConsentVersion != voices.ConsentVersion || plan.Consent.ConsentText == "" {
		t.Fatalf("plan %+v", plan)
	}
	// The recording is the voice.
	both := meta
	both.Fields = map[string]any{"voice": "bram"}
	e := w.refused(agentapi.QuoteRequest{RunRequest: both}, 422, agentapi.ErrBadValue)
	if e.Field != agentapi.FieldVoice {
		t.Errorf("a voice beside a recording: %+v", e)
	}
	// A run of the model's own voice needs no word.
	own := w.quote(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: heygen, Prompt: text, Fields: map[string]any{"voice": "bram"}}}).Plan
	if own.Consent != nil {
		t.Errorf("own voice: %+v", own.Consent)
	}

	w.file(9, "audio/wav", 0, 0, 20)
	req := agentapi.RunRequest{Model: heygen, Prompt: text, Inputs: []agentapi.Input{{Role: agentapi.RoleRef, File: 9}}}
	req.Shown = shownOf(w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan)
	code, body, _ := w.run("clone-1", req)
	if code != http.StatusUnprocessableEntity || !strings.Contains(string(body), "voice_consent") || !strings.Contains(string(body), voices.ConsentVersion) {
		t.Fatalf("no word: %d %s", code, body)
	}
	req.VoiceConsent = voices.ConsentVersion
	run := w.started("clone-2", req)
	job := w.queue.batches[len(w.queue.batches)-1][0]
	if len(job.Inputs) != 1 || job.Consent == nil || job.Consent.Version != voices.ConsentVersion || job.Settings["voice"] != nil {
		t.Fatalf("job %+v %+v %v", job.Inputs, job.Consent, job.Settings)
	}
	if run.Request.VoiceConsent != "" {
		t.Errorf("the run keeps the word: %+v", run.Request)
	}

	_, body = w.do(http.MethodGet, agentapi.PathPrefix+"models/"+heygen, nil)
	var c agentapi.Card
	mustDecode(t, body, &c)
	if !slices.ContainsFunc(c.Rules, func(r string) bool { return strings.Contains(r, "--clone") }) {
		t.Errorf("rules %q", c.Rules)
	}
}

// A voice the person keeps speaks only at its provider, in place of the
// model's own.
func TestAKeptVoiceSpeaksAtItsProvider(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	w.connect(catalog.Gemini, keys.Valid)
	w.kept.list = []voices.Voice{{ID: 4, Provider: catalog.Gemini}}
	req := agentapi.RunRequest{Model: geminiLT, Prompt: text, CustomVoice: 4}
	plan := w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan
	if plan.Refusal != nil || plan.Payer.Source != agentapi.PayGemini || plan.Consent == nil {
		t.Fatalf("plan %+v", plan)
	}
	both := req
	both.Inputs = []agentapi.Input{{Role: agentapi.RoleRef, Meta: &agentapi.FileMeta{ContentType: "audio/wav", Bytes: 600_000, Seconds: 20}}}
	w.refused(agentapi.QuoteRequest{RunRequest: both}, 422, agentapi.ErrBadValue)
	req.CustomVoice = 5
	w.refused(agentapi.QuoteRequest{RunRequest: req}, 404, "voice_not_found")
	w.refused(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: grokTTS, Prompt: text, CustomVoice: 4}}, 422, agentapi.ErrBadValue)

	req.CustomVoice, req.Shown = 4, shownOf(plan)
	code, body, _ := w.run("kept-1", req)
	if code != http.StatusUnprocessableEntity || !strings.Contains(string(body), "voice_consent") {
		t.Fatalf("no word: %d %s", code, body)
	}
	req.VoiceConsent = voices.ConsentVersion
	w.started("kept-2", req)
	job := w.queue.batches[len(w.queue.batches)-1][0]
	if job.Voice != 4 || job.Consent == nil {
		t.Fatalf("job %d %+v", job.Voice, job.Consent)
	}
}

// S3 Pro's free requests spent for the day: the run fails as free_daily
// (exit 4: the agent shows the person the price and asks) and names S2.1
// Pro, the paid model of the same voices and settings, with its price for
// the same text.
func TestAFreeVoiceOverTheDailyLimitNamesItsPaidTwin(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.OpenRouter, keys.Valid)
	req := agentapi.RunRequest{Model: "fish-audio/s3-pro", Prompt: text, Fields: map[string]any{"voice": "e58b0d7efca34eb38d5c4985e378abcb"}}
	plan := w.quote(agentapi.QuoteRequest{RunRequest: req}).Plan
	if plan.Refusal != nil || plan.Payer.Source != agentapi.PayOpenRouter || plan.Estimate.Shown != 0 {
		t.Fatalf("plan %+v", plan)
	}
	req.Shown = shownOf(plan)
	run := w.started("s3-1", req)
	id := run.Jobs[0].ID
	w.data.set(id, func(s *api.State) {
		s.Status, s.ErrorClass, s.Error, s.Said = jobs.Failed, jobs.FreeDaily, "Rate limit exceeded: free-models-per-day.", true
	})
	_, got := w.getRun(id)
	e := got.Jobs[0].Error
	if e == nil || e.Code != agentapi.ErrFreeDaily || e.Instead == nil || e.Instead.Model != "fish-audio/s2.1-pro" ||
		e.Instead.Estimate == nil || e.Instead.Estimate.Shown <= 0 || !strings.Contains(e.Message, "S2.1 Pro has the same voices") {
		t.Fatalf("error %+v", e)
	}
	if agentapi.ExitCode(e.Code) != agentapi.ExitMoney {
		t.Errorf("exit %d", agentapi.ExitCode(e.Code))
	}
	twin := w.quote(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{Model: "fish-audio/s2.1-pro", Prompt: text, Fields: req.Fields}}).Plan
	if twin.Estimate.Label != e.Instead.Estimate.Label {
		t.Errorf("the price named %q, a quote of S2.1 Pro %q", e.Instead.Estimate.Label, twin.Estimate.Label)
	}
	if got.Error == nil || got.Error.Instead == nil {
		t.Errorf("the run's error %+v", got.Error)
	}
}

// ElevenLabs voice tools take --source audio with no text prompt, and Voice
// Changer accepts a kept ElevenLabs IVC voice alongside --source audio.
func TestElevenLabsVoiceToolsAndKeptVoice(t *testing.T) {
	w := newWorld(t)
	w.connect(catalog.ElevenLabs, keys.Valid)
	w.kept.list = []voices.Voice{{ID: 11, Provider: catalog.ElevenLabs}}
	audio := agentapi.Input{Role: agentapi.RoleSource, Meta: &agentapi.FileMeta{ContentType: "audio/mpeg", Bytes: 300_000, Seconds: 30}}

	// Voice Isolator: prompt-less, --source audio, priced by its length. The
	// provider hears the speakers, so every run on a recording or a clip goes
	// with the person's word (voice_consent).
	var card agentapi.Card
	_, body := w.do(http.MethodGet, agentapi.PathPrefix+"models/elevenlabs/voice-isolator", nil)
	mustDecode(t, body, &card)
	if card.Speaking == nil || card.Speaking.MaxChars != 0 || !strings.Contains(card.Example, "--source ") {
		t.Fatalf("voice-isolator card: speaking %+v, example %q", card.Speaking, card.Example)
	}
	isoPlan := w.quote(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{
		Model: "elevenlabs/voice-isolator", Inputs: []agentapi.Input{audio},
	}}).Plan
	if isoPlan.Refusal != nil || isoPlan.Payer.Source != agentapi.PayElevenLabs || isoPlan.Estimate.USD <= 0 || isoPlan.Consent == nil {
		t.Fatalf("voice-isolator plan: %+v", isoPlan)
	}

	// Voice Changer with stock voice: prompt-less, and the word still asked for
	// the recording it turns into that voice.
	vcPlan := w.quote(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{
		Model: "elevenlabs/voice-changer", Inputs: []agentapi.Input{audio},
		Fields: map[string]any{"voice": "adam", "remove_noise": true},
	}}).Plan
	if vcPlan.Refusal != nil || vcPlan.Payer.Source != agentapi.PayElevenLabs || vcPlan.Estimate.USD <= 0 || vcPlan.Consent == nil {
		t.Fatalf("voice-changer plan: %+v", vcPlan)
	}

	// Voice Changer with kept ElevenLabs IVC voice alongside --source audio:
	// allowed, routes to ElevenLabs, and requires voice consent.
	vcKept := w.quote(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{
		Model: "elevenlabs/voice-changer", Inputs: []agentapi.Input{audio}, CustomVoice: 11,
	}}).Plan
	if vcKept.Refusal != nil || vcKept.Payer.Source != agentapi.PayElevenLabs || vcKept.Consent == nil {
		t.Fatalf("voice-changer with kept voice: %+v", vcKept)
	}

	// Eleven v4 with kept ElevenLabs IVC voice.
	v4Kept := w.quote(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{
		Model: "elevenlabs/eleven-v4", Prompt: text, CustomVoice: 11,
	}}).Plan
	if v4Kept.Refusal != nil || v4Kept.Payer.Source != agentapi.PayElevenLabs || v4Kept.Consent == nil {
		t.Fatalf("eleven-v4 with kept voice: %+v", v4Kept)
	}

	// Dubbing v2.5: prompt-less, --source audio + target language.
	dubPlan := w.quote(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{
		Model: "elevenlabs/dubbing", Inputs: []agentapi.Input{audio},
		Fields: map[string]any{"language": "es", "source_language": "en"},
	}}).Plan
	if dubPlan.Refusal != nil || dubPlan.Payer.Source != agentapi.PayElevenLabs || dubPlan.Estimate.USD <= 0 || dubPlan.Consent == nil {
		t.Fatalf("dubbing plan: %+v", dubPlan)
	}
	// A prompt is refused, not dropped, on a model that reads no text.
	e := w.refused(agentapi.QuoteRequest{RunRequest: agentapi.RunRequest{
		Model: "elevenlabs/voice-isolator", Prompt: "clean it up", Inputs: []agentapi.Input{audio},
	}}, http.StatusUnprocessableEntity, agentapi.ErrBadValue)
	if e.Field != "prompt" || !strings.Contains(e.Message, "takes no text") {
		t.Errorf("voice-isolator with a prompt: %+v", e)
	}
}
