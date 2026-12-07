// SPDX-License-Identifier: Apache-2.0
package gemini

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/catalog/catalogtest"
	"github.com/asterfield-dev/framy/internal/jobs"
)

const (
	flashTTS = "gemini-3.8-flash-tts"
	liteTTS  = "gemini-3.8-flash-lite-tts"
)

// pcm is 100 ms of silence at 24 kHz, 16 bits, mono: what Gemini sends when
// it is asked for, or answers with, raw PCM.
var pcm = make([]byte, 24000/10*2)

// wavOf is a sound the way Google's guide has a unary answer: a RIFF header
// in front of PCM.
var wavOf = wav(pcm, 24000, 1)

func speechJob(t *testing.T, model, text string, settings map[string]any) jobs.Job {
	t.Helper()
	of := offerOf(t, model)
	return jobs.Job{
		ID: 9, UserID: 1001, OfferID: of.ID, ModelID: "google/" + model, Provider: catalog.Gemini, Kind: catalog.Speech,
		Prompt: text, Settings: settings, Offer: of,
	}
}

func audioBlock(data []byte, mime string) string {
	return `{"type":"audio","mime_type":"` + mime + `","data":"` + base64.StdEncoding.EncodeToString(data) + `"}`
}

// usageTTS is a recorded usage of a run of 4 seconds: 21 tokens of text in,
// 100 tokens of audio out (25 a second).
const usageTTS = `{"total_input_tokens":21,"total_output_tokens":100,"total_thought_tokens":0,"total_tool_use_tokens":0,"total_tokens":121,` +
	`"input_tokens_by_modality":[{"modality":"text","tokens":21}],"output_tokens_by_modality":[{"modality":"audio","tokens":100}]}`

// answerTTS is a finished voice interaction, without thought steps.
func answerTTS(usageJSON string, content ...string) string {
	return `{"id":"v1_dHRzMQ","object":"interaction","status":"completed","model":"gemini-3.8-flash-tts",` +
		`"created":"2026-12-02T10:00:00Z","updated":"2026-12-02T10:00:03Z","steps":[` +
		`{"type":"model_output","content":[` + strings.Join(content, ",") + `]}],"usage":` + usageJSON + `}`
}

func asMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%v (%T) is not an object", v, v)
	}
	return m
}

func TestAOneVoiceRunStoresAWAVAndCostsItsTokens(t *testing.T) {
	p, u := serve(t, reply(200, answerTTS(usageTTS, audioBlock(wavOf, "audio/wav"))))
	sub, err := p.Submit(context.Background(), speechJob(t, flashTTS, "Привіт, як справи?", map[string]any{
		"voice": "Kore", "instructions": "warm, unhurried",
	}))
	if err != nil {
		t.Fatal(err)
	}
	out := sub.Outcome
	if out == nil || out.Err != nil || len(out.Results) != 1 {
		t.Fatalf("outcome %+v", out)
	}
	if got := out.Results[0]; got.ContentType != "audio/wav" || string(got.Data) != string(wavOf) {
		t.Errorf("result %q, %d bytes, want the WAV as it came", got.ContentType, len(got.Data))
	}
	// Flash: $0.50 a million tokens of text in, $9.00 of audio out.
	if want := 21*0.5e-6 + 100*9e-6; out.CostUSD == nil || !near(*out.CostUSD, want) {
		t.Errorf("cost %v, want %v: the tokens times the catalog's rates", out.CostUSD, want)
	}
	if sub.ProviderJobID != "" {
		t.Errorf("provider job id %q: nothing is asked about later", sub.ProviderJobID)
	}

	if u.header.Get("x-goog-api-key") != testKey || u.header.Get("Authorization") != "" {
		t.Errorf("the key goes in x-goog-api-key: %v", u.header)
	}
	b := u.body
	if b["model"] != flashTTS || b["store"] != false {
		t.Errorf("model %v store %v: Google keeps nothing of the text", b["model"], b["store"])
	}
	if _, ok := b["background"]; ok {
		t.Error("a voice is one synchronous call")
	}
	if rf := asMap(t, b["response_format"]); rf["type"] != "audio" || rf["mime_type"] != "audio/wav" {
		t.Errorf("response_format %v", rf)
	}
	cfg := asMap(t, b["generation_config"])
	if voices, _ := cfg["speech_config"].([]any); len(voices) != 1 || asMap(t, voices[0])["voice"] != "Kore" {
		t.Errorf("speech_config %v: a list of one voice for one speaker", cfg["speech_config"])
	}
	steps, _ := b["input"].([]any)
	if len(steps) != 1 || asMap(t, steps[0])["type"] != "user_input" {
		t.Fatalf("input %v: Google's guide wraps the text in a user_input", b["input"])
	}
	content, _ := asMap(t, steps[0])["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("content %v", content)
	}
	item := asMap(t, content[0])
	if item["type"] != "text" || item["text"] != "Привіт, як справи?" {
		t.Errorf("text item %v", item)
	}
	notes, _ := item["annotations"].([]any)
	if len(notes) != 1 {
		t.Fatalf("annotations %v", item["annotations"])
	}
	if n := asMap(t, notes[0]); n["type"] != "speech_metadata" || n["style"] != "warm, unhurried" || n["speaker"] != nil {
		t.Errorf("annotation %v: the style of the one voice, no speaker", n)
	}
}

func TestAPlainOneVoiceRunSendsNoAnnotation(t *testing.T) {
	p, u := serve(t, reply(200, answerTTS(usageTTS, audioBlock(wavOf, "audio/wav"))))
	if _, err := p.Submit(context.Background(), speechJob(t, liteTTS, "Hello", map[string]any{"voice": "Puck"})); err != nil {
		t.Fatal(err)
	}
	steps, _ := u.body["input"].([]any)
	content, _ := asMap(t, steps[0])["content"].([]any)
	if _, ok := asMap(t, content[0])["annotations"]; ok {
		t.Errorf("an annotation with nothing in it: %v", content[0])
	}
	if u.body["model"] != liteTTS {
		t.Errorf("model %v", u.body["model"])
	}
}

func TestATwoSpeakerRunSendsEachTurnWithItsSpeaker(t *testing.T) {
	p, u := serve(t, reply(200, answerTTS(usageTTS, audioBlock(wavOf, "audio/wav"))))
	text := "Оля: Ти чула новину?\n\nДмитро (quietly, a little amused): Яку саме?\nОля: Про море: Сказали, що сьогодні штиль.\nі хвилі майже немає.\n"
	sub, err := p.Submit(context.Background(), speechJob(t, flashTTS, text, map[string]any{
		"voice": "Leda", "second_voice": "Charon", "instructions": "cheerful",
	}))
	if err != nil || sub.Outcome == nil || sub.Outcome.Err != nil || len(sub.Outcome.Results) != 1 {
		t.Fatalf("%+v %v", sub, err)
	}
	cfg := asMap(t, asMap(t, u.body["generation_config"])["speech_config"])
	speakers, _ := cfg["speakers"].([]any)
	want := []map[string]any{{"speaker": "Оля", "voice": "Leda"}, {"speaker": "Дмитро", "voice": "Charon"}}
	if len(speakers) != 2 {
		t.Fatalf("speakers %v", cfg)
	}
	for i, w := range want {
		if got := asMap(t, speakers[i]); got["speaker"] != w["speaker"] || got["voice"] != w["voice"] {
			t.Errorf("speaker %d: %v, want %v: the first to talk has the first voice", i, got, w)
		}
	}
	steps, _ := u.body["input"].([]any)
	content, _ := asMap(t, steps[0])["content"].([]any)
	type turnOf struct{ text, speaker, style string }
	var got []turnOf
	for _, c := range content {
		item := asMap(t, c)
		notes, _ := item["annotations"].([]any)
		if len(notes) != 1 {
			t.Fatalf("turn %v has no speech_metadata", item)
		}
		n := asMap(t, notes[0])
		got = append(got, turnOf{item["text"].(string), n["speaker"].(string), n["style"].(string)})
	}
	wantTurns := []turnOf{
		{"Ти чула новину?", "Оля", "cheerful"},
		// A style in brackets is of that turn alone.
		{"Яку саме?", "Дмитро", "quietly, a little amused"},
		// A line with no name goes on with the turn before, and only the
		// first colon of a line is a name's.
		{"Про море: Сказали, що сьогодні штиль.\nі хвилі майже немає.", "Оля", "cheerful"},
	}
	if !slices.Equal(got, wantTurns) {
		t.Errorf("turns\n%v\nwant\n%v", got, wantTurns)
	}
}

func TestRawPCMIsWrappedIntoAWAVNamedAsOne(t *testing.T) {
	for _, mime := range []string{"audio/l16", "audio/L16;rate=24000", "audio/pcm", "audio/l16;codec=pcm;rate=24000;channels=1"} {
		t.Run(mime, func(t *testing.T) {
			p, _ := serve(t, reply(200, answerTTS(usageTTS, audioBlock(append(slices.Clone(pcm), 7), mime))))
			sub, err := p.Submit(context.Background(), speechJob(t, flashTTS, "Hi", map[string]any{"voice": "Kore"}))
			if err != nil || sub.Outcome.Err != nil {
				t.Fatalf("%v %+v", err, sub.Outcome)
			}
			r := sub.Outcome.Results[0]
			if r.ContentType != "audio/wav" {
				t.Errorf("type %q: raw PCM is no sound a player opens", r.ContentType)
			}
			d := r.Data
			if len(d) != 44+len(pcm) {
				t.Fatalf("%d bytes, want header and PCM, the half sample left off", len(d))
			}
			le := binary.LittleEndian
			if string(d[:4]) != "RIFF" || string(d[8:16]) != "WAVEfmt " || string(d[36:40]) != "data" {
				t.Errorf("header %q", d[:44])
			}
			if le.Uint32(d[4:]) != uint32(len(d)-8) || le.Uint16(d[20:]) != 1 || le.Uint16(d[22:]) != 1 ||
				le.Uint32(d[24:]) != 24000 || le.Uint32(d[28:]) != 48000 || le.Uint16(d[32:]) != 2 || le.Uint16(d[34:]) != 16 ||
				le.Uint32(d[40:]) != uint32(len(pcm)) {
				t.Errorf("header fields %v", d[:44])
			}
		})
	}
	t.Run("another rate", func(t *testing.T) {
		p, _ := serve(t, reply(200, answerTTS(usageTTS, audioBlock(pcm, "audio/L16;rate=16000"))))
		sub, _ := p.Submit(context.Background(), speechJob(t, flashTTS, "Hi", map[string]any{"voice": "Kore"}))
		if got := binary.LittleEndian.Uint32(sub.Outcome.Results[0].Data[24:]); got != 16000 {
			t.Errorf("rate %d", got)
		}
	})
}

func TestACostFollowsTheModelAndNeverComesOutLow(t *testing.T) {
	for _, c := range []struct {
		name, model, usage string
		want               float64
	}{
		{"Flash", flashTTS, usageTTS, 21*0.5e-6 + 100*9e-6},
		{"Flash-Lite", liteTTS, usageTTS, 21*0.5e-6 + 100*6e-6},
		// A usage that does not split by modality is priced at the dearest
		// rate of its direction: the audio's for what comes out.
		{"no split", flashTTS, `{"total_input_tokens":21,"total_output_tokens":100}`, 21*0.5e-6 + 100*9e-6},
		{"audio only", flashTTS, `{"total_input_tokens":21,"total_output_tokens":100,"input_tokens_by_modality":[{"modality":"text","tokens":21}],"output_tokens_by_modality":[{"modality":"AUDIO","tokens":100}]}`, 21*0.5e-6 + 100*9e-6},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, _ := serve(t, reply(200, answerTTS(c.usage, audioBlock(wavOf, "audio/wav"))))
			sub, err := p.Submit(context.Background(), speechJob(t, c.model, "Hi", map[string]any{"voice": "Kore"}))
			if err != nil || sub.Outcome.CostUSD == nil || !near(*sub.Outcome.CostUSD, c.want) {
				t.Errorf("cost %v (%v), want %v", sub.Outcome.CostUSD, err, c.want)
			}
		})
	}
	for name, usage := range map[string]string{
		"no usage":        `null`,
		"no output":       `{"total_input_tokens":21,"total_output_tokens":0}`,
		"an empty object": `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := serve(t, reply(200, answerTTS(usage, audioBlock(wavOf, "audio/wav"))))
			sub, err := p.Submit(context.Background(), speechJob(t, flashTTS, "Hi", map[string]any{"voice": "Kore"}))
			if err != nil || sub.Outcome.Err != nil || len(sub.Outcome.Results) != 1 {
				t.Fatalf("%v %+v", err, sub.Outcome)
			}
			if sub.Outcome.CostUSD != nil {
				t.Errorf("cost %v: a number that is wrong is worse than none, and the job keeps its estimate", *sub.Outcome.CostUSD)
			}
		})
	}
}

func TestUkrainianIsOfferedForGeminiAndOnItsOneModel(t *testing.T) {
	snap, _ := catalogtest.Built(t)
	for _, id := range []string{"google/gemini-3.8-flash-tts", "google/gemini-3.8-flash-lite-tts"} {
		var m *catalog.Model
		for i := range snap.Models {
			if snap.Models[i].ID == id {
				m = &snap.Models[i]
			}
		}
		if m == nil {
			t.Fatalf("no model %s", id)
		}
		if m.Kind != catalog.Speech || m.Hidden != "" {
			t.Errorf("%s: %s, hidden %q", id, m.Kind, m.Hidden)
		}
		var providers []string
		for _, of := range m.Offers {
			providers = append(providers, of.Provider)
		}
		slices.Sort(providers)
		if !slices.Equal(providers, []string{"fal", "gemini", "openrouter"}) {
			t.Errorf("%s: offers of %v, want one model with three", id, providers)
		}
		sp := m.Traits.Speaking
		if sp == nil || !slices.Contains(sp.Languages, "uk") || sp.LanguageFrom != catalog.LanguageText {
			t.Errorf("%s speaks %+v: Ukrainian is heard in the text", id, sp)
		}
	}
}

func TestEveryVoiceOfTheCatalogIsSent(t *testing.T) {
	for _, model := range []string{flashTTS, liteTTS} {
		of := offerOf(t, model)
		voices := of.Params["voice"].Values
		if len(voices) != 30 {
			t.Errorf("%s lists %d voices, Google has 30 prebuilt", model, len(voices))
		}
		for _, v := range voices {
			j := speechJob(t, model, "Hi", map[string]any{"voice": v, "instructions": "x"})
			if _, err := speechFor(j); err != nil {
				t.Errorf("%s, %v: %v", model, v, err)
			}
			j = speechJob(t, model, "A: one\nB: two", map[string]any{"voice": v, "second_voice": v})
			if _, err := speechFor(j); err != nil {
				t.Errorf("%s, %v as the second: %v", model, v, err)
			}
		}
		// The settings the offer lists are the ones the adapter sends.
		for name := range of.Params {
			if !slices.Contains([]string{"voice", "second_voice", "instructions"}, name) {
				t.Errorf("%s lists %s, which the adapter does not send", model, name)
			}
		}
		if len(of.Routes) != 1 || len(of.Routes[0].Prices) != 2 {
			t.Errorf("%s routes %+v", model, of.Routes)
		}
	}
}

func TestWhatGoogleCannotSpeakIsRefusedBeforeAnything(t *testing.T) {
	long := strings.Repeat("a", maxDirection+1)
	for name, c := range map[string]struct {
		text     string
		settings map[string]any
		inputs   []jobs.Input
	}{
		"no voice":                            {"Hi", map[string]any{}, nil},
		"a voice that is not Google's":        {"Hi", map[string]any{"voice": "Rachel"}, nil},
		"a setting the offer lacks":           {"Hi", map[string]any{"voice": "Kore", "speed": 1.2}, nil},
		"a style that is no text":             {"Hi", map[string]any{"voice": "Kore", "instructions": 5}, nil},
		"a style that is too long":            {"Hi", map[string]any{"voice": "Kore", "instructions": long}, nil},
		"an empty text":                       {"  \n", map[string]any{"voice": "Kore"}, nil},
		"a file":                              {"Hi", map[string]any{"voice": "Kore"}, []jobs.Input{{ContentType: "audio/wav", URL: "https://x/y"}}},
		"a second voice that is not Google's": {"A: one\nB: two", map[string]any{"voice": "Kore", "second_voice": "Rachel"}, nil},
		"a dialogue of one":                   {"A: one\nA: two", map[string]any{"voice": "Kore", "second_voice": "Puck"}, nil},
		"a dialogue of three":                 {"A: one\nB: two\nC: three", map[string]any{"voice": "Kore", "second_voice": "Puck"}, nil},
		"a dialogue with no names":            {"just words", map[string]any{"voice": "Kore", "second_voice": "Puck"}, nil},
		"a dialogue that starts nameless":     {"words\nA: one\nB: two", map[string]any{"voice": "Kore", "second_voice": "Puck"}, nil},
		"a turn with no words":                {"A: one\nB:\n", map[string]any{"voice": "Kore", "second_voice": "Puck"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			p, u := serve(t, reply(200, answerTTS(usageTTS, audioBlock(wavOf, "audio/wav"))))
			j := speechJob(t, flashTTS, c.text, c.settings)
			j.Inputs = c.inputs
			_, err := p.Submit(context.Background(), j)
			if pe := classOf(t, err); pe.Class != jobs.Invalid {
				t.Errorf("class %s (%v), want invalid: framy's own words, before anything is paid", pe.Class, err)
			}
			if u.calls != 0 {
				t.Errorf("%d calls for a run that cannot be sent", u.calls)
			}
		})
	}
}

func TestAVoiceRunNeedsAKeyAndAsksForNothingElse(t *testing.T) {
	p, u := serve(t, reply(200, answerTTS(usageTTS, audioBlock(wavOf, "audio/wav"))))
	p.cfg.Key = nil
	_, err := p.Submit(context.Background(), speechJob(t, flashTTS, "Hi", map[string]any{"voice": "Kore"}))
	if pe := classOf(t, err); pe.Class != jobs.Key || u.calls != 0 {
		t.Errorf("class %s, %d calls", pe.Class, u.calls)
	}
}

func TestEachErrorOfAVoiceRunIsOfItsClass(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		body   string
		class  jobs.Class
		key    string
	}{
		{"no billing on the project", 429, `{"error":{"code":"quota_exceeded","message":"Quota exceeded for metric: generate_content_free_tier_requests, limit: 0, model: gemini-3.8-flash-tts"}}`, jobs.Key, "needs_billing"},
		{"a wrong key", 400, `{"error":{"code":400,"status":"INVALID_ARGUMENT","message":"API key not valid. Please pass a valid API key.","details":[{"reason":"API_KEY_INVALID"}]}}`, jobs.Key, "invalid"},
		{"a spent prepaid balance", 402, `{"error":{"code":"payment_required","message":"Your Prepay credit balance is depleted."}}`, jobs.Money, "no_credits"},
		{"a key that may not do this", 403, `{"error":{"code":"permission_denied","message":"The API key does not have permission."}}`, jobs.Key, ""},
		{"a rate limit", 429, `{"error":{"code":"rate_limit_exceeded","message":"Please retry in 12s"}}`, jobs.RateLimited, ""},
		{"overloaded", 503, `{"error":{"code":"service_unavailable","message":"The model is overloaded."}}`, jobs.Unavailable, ""},
		{"a deadline", 504, `{"error":{"code":"deadline_exceeded","message":"The request didn't finish."}}`, jobs.Timeout, ""},
		{"an internal error", 500, `{"error":{"code":"api_error","message":"An unexpected error occurred."}}`, jobs.ProviderFailed, ""},
		// What a TTS model says of a text it takes for a question.
		{"a text that is no speech", 400, `{"error":{"code":"invalid_request","message":"Model tried to generate text, but it should only be used for TTS."}}`, jobs.Refused, ""},
		{"a blocked prompt", 400, `{"error":{"code":"prohibited_content","message":"The prompt was blocked."}}`, jobs.Moderation, ""},
		{"a region", 400, `{"error":{"code":"failed_precondition","message":"User location is not supported for the API use."}}`, jobs.Region, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, _ := serve(t, reply(c.status, c.body))
			_, err := p.Submit(context.Background(), speechJob(t, flashTTS, "Hi", map[string]any{"voice": "Kore"}))
			pe := classOf(t, err)
			if pe.Class != c.class {
				t.Errorf("class %s (%v), want %s", pe.Class, err, c.class)
			}
			if got := KeyStatusOf(err); got != c.key {
				t.Errorf("key status %q, want %q", got, c.key)
			}
			if strings.Contains(err.Error(), testKey) {
				t.Errorf("the key is in the error: %v", err)
			}
		})
	}
}

func TestAnAnswerWithoutSoundIsToldFromAFailure(t *testing.T) {
	for _, c := range []struct {
		name, body string
		class      jobs.Class
		reason     string
	}{
		{"words in place of speech", answerTTS(usageTTS, textBlock("I cannot read this aloud.")), jobs.Moderation, ReasonNoAudio},
		{"a blocked prompt", `{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"},"steps":[],"usage":` + usageTTS + `}`, jobs.Moderation, "PROHIBITED_CONTENT"},
		{"an error in a 200", `{"error":{"code":"safety","message":"blocked"},"steps":[]}`, jobs.Moderation, "SAFETY"},
		{"nothing at all", answerTTS(usageTTS), jobs.ProviderFailed, ""},
		{"a run that failed", `{"status":"failed","steps":[],"usage":` + usageTTS + `}`, jobs.ProviderFailed, ""},
		{"a link, not data", answerTTS(usageTTS, `{"type":"audio","mime_type":"audio/wav","uri":"https://generativelanguage.googleapis.com/v1beta/files/x"}`), jobs.ProviderFailed, ""},
		{"a sound with no data", answerTTS(usageTTS, `{"type":"audio","mime_type":"audio/wav"}`), jobs.ProviderFailed, ""},
		{"data that is not base64", answerTTS(usageTTS, `{"type":"audio","mime_type":"audio/wav","data":"!!"}`), jobs.ProviderFailed, ""},
		{"a body that is not JSON", `<html>`, jobs.ProviderFailed, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, _ := serve(t, reply(200, c.body))
			sub, err := p.Submit(context.Background(), speechJob(t, flashTTS, "Hi", map[string]any{"voice": "Kore"}))
			if err != nil {
				t.Fatal(err)
			}
			out := sub.Outcome
			if out == nil || out.Err == nil || len(out.Results) != 0 {
				t.Fatalf("outcome %+v", out)
			}
			if out.Err.Class != c.class {
				t.Errorf("class %s (%v), want %s", out.Err.Class, out.Err, c.class)
			}
			var r *Refusal
			if c.reason != "" {
				if !asRefusal(out.Err, &r) || r.Reason != c.reason {
					t.Errorf("refusal %+v, want %s", r, c.reason)
				}
			}
		})
	}
}

func asRefusal(err error, r **Refusal) bool { return errors.As(err, r) }

func TestTheWordsOfAModelThatDidNotSpeakAreKept(t *testing.T) {
	p, _ := serve(t, reply(200, answerTTS(usageTTS, textBlock("I will not read this."))))
	sub, _ := p.Submit(context.Background(), speechJob(t, flashTTS, "Hi", map[string]any{"voice": "Kore"}))
	var r *Refusal
	if !asRefusal(sub.Outcome.Err, &r) || r.Said() != "I will not read this." || r.Stage != stageResult {
		t.Errorf("%+v", r)
	}
}

func TestTheKeyNeverReachesAVoiceError(t *testing.T) {
	body := `{"error":{"code":"invalid_request","message":"Bad request for key ` + testKey + ` in project 1"}}`
	p, _ := serve(t, reply(400, body))
	_, err := p.Submit(context.Background(), speechJob(t, flashTTS, "Hi", map[string]any{"voice": "Kore"}))
	if strings.Contains(err.Error(), testKey) || !strings.Contains(err.Error(), "<key>") {
		t.Errorf("%v", err)
	}
	p, _ = serve(t, reply(200, `{"error":{"code":"safety","message":"`+testKey+`"}}`))
	sub, _ := p.Submit(context.Background(), speechJob(t, flashTTS, "Hi", map[string]any{"voice": "Kore"}))
	if strings.Contains(sub.Outcome.Err.Error(), testKey) {
		t.Errorf("%v", sub.Outcome.Err)
	}
}

func TestAVoiceIsNeverPolled(t *testing.T) {
	p, _ := serve(t, reply(200, `{}`))
	_, err := p.Poll(context.Background(), speechJob(t, flashTTS, "Hi", nil))
	if pe := classOf(t, err); pe.Class != jobs.NoAdapter {
		t.Errorf("class %s", pe.Class)
	}
}

// The recorded request is the JSON Google's guide shows.
func TestTheRequestIsGooglesGuide(t *testing.T) {
	pl, err := speechFor(speechJob(t, flashTTS, "Have a wonderful day!", map[string]any{"voice": "Kore", "instructions": "cheerful and friendly"}))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := pl.body()
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	_ = json.Unmarshal(raw, &got)
	_ = json.Unmarshal([]byte(`{
	  "model": "gemini-3.8-flash-tts",
	  "input": [{"type": "user_input", "content": [{
	    "type": "text", "text": "Have a wonderful day!",
	    "annotations": [{"type": "speech_metadata", "style": "cheerful and friendly"}]}]}],
	  "response_format": {"type": "audio", "mime_type": "audio/wav"},
	  "generation_config": {"speech_config": [{"voice": "Kore"}]},
	  "store": false
	}`), &want)
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Errorf("request\n%s\nwant\n%s", g, w)
	}
}

func TestAScriptIsReadAsGooglesGuideAndCliWriteIt(t *testing.T) {
	type tn struct{ speaker, text, style string }
	for name, c := range map[string]struct {
		text string
		want []tn
	}{
		"a time at the start of a line is words": {
			"Joe: Hi there\nWe meet at 10:30 sharp.\nAnn: Fine.",
			[]tn{{"Joe", "Hi there\nWe meet at 10:30 sharp.", "d"}, {"Ann", "Fine.", "d"}},
		},
		"a URL at the start of a line is words": {
			"Joe: See\nhttp://x.y: foo\nAnn: Ok",
			[]tn{{"Joe", "See\nhttp://x.y: foo", "d"}, {"Ann", "Ok", "d"}},
		},
		"a sentence with a colon is words": {
			"Joe: One\nWe have four words: here.\nAnn: Ok",
			[]tn{{"Joe", "One\nWe have four words: here.", "d"}, {"Ann", "Ok", "d"}},
		},
		"a style in square brackets": {
			"Joe [cheerful]: Hi\nAnn: Hello",
			[]tn{{"Joe", "Hi", "cheerful"}, {"Ann", "Hello", "d"}},
		},
		"a style in round brackets": {
			"Joe (cheerful): Hi\nAnn: Hello",
			[]tn{{"Joe", "Hi", "cheerful"}, {"Ann", "Hello", "d"}},
		},
		"Cyrillic names": {
			"Иван (шёпотом): Привет\nОля: Привіт",
			[]tn{{"Иван", "Привет", "шёпотом"}, {"Оля", "Привіт", "d"}},
		},
		"a name with a dot": {
			"Dr. Smith: yo\nAnn: hi",
			[]tn{{"Dr. Smith", "yo", "d"}, {"Ann", "hi", "d"}},
		},
		"a name of three words": {
			"Mr John Smith: yo\nAnn: hi",
			[]tn{{"Mr John Smith", "yo", "d"}, {"Ann", "hi", "d"}},
		},
		"the case of a name is no other speaker, and the first spelling is sent": {
			"Joe: one\nann: two\njoe: three\nANN: four",
			[]tn{{"Joe", "one", "d"}, {"ann", "two", "d"}, {"Joe", "three", "d"}, {"ann", "four", "d"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			turns, err := script(c.text, "d")
			if err != nil {
				t.Fatal(err)
			}
			var got []tn
			for _, x := range turns {
				got = append(got, tn{x.speaker, x.text, x.style})
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("turns\n%v\nwant\n%v", got, c.want)
			}
		})
	}
}

func TestAThirdSpeakerIsNamedWithItsLine(t *testing.T) {
	_, err := script("Joe: one\nAnn: two\n\nNote: three", "")
	if err == nil {
		t.Fatal("three speakers were taken")
	}
	for _, want := range []string{"line 4", `"Note"`, "word and a colon is read as a speaker"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q lacks %q", err, want)
		}
	}
	// The same name in another case is the second speaker, not a third.
	if _, err := script("Joe: one\nAnn: two\nJOE: three", ""); err != nil {
		t.Errorf("a name in another case is a third speaker: %v", err)
	}
	// A turn with a time and no words after the name is still a turn with none.
	if _, err := script("Joe: one\nAnn: \n", ""); err == nil || !strings.Contains(err.Error(), "no words") {
		t.Errorf("an empty turn: %v", err)
	}
}

// TestAVoiceIsCostedAtTheRatesOfItsSpan: Google doubles Gemini 3.8 TTS on
// 1 January 2027 (catalog/gemini.yaml). The worker gives the adapter the
// offer at the dearest rates from the job's creation to when Google may
// take its request (jobs: billedBy), so a run made on 31 December whose
// request goes out after midnight is costed at the new rate, the one
// Google bills it at, and a run wholly on one side of the day at that
// side's.
func TestAVoiceIsCostedAtTheRatesOfItsSpan(t *testing.T) {
	rise := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name, model    string
		made, billedBy time.Time
		in, out        float64
	}{
		{"Flash on 31 December", flashTTS, rise.Add(-time.Hour), rise.Add(-59 * time.Minute), 0.50e-6, 9e-6},
		{"Flash made before midnight, sent after", flashTTS, rise.Add(-10 * time.Second), rise.Add(50 * time.Second), 1.00e-6, 18e-6},
		{"Flash on 1 January", flashTTS, rise, rise.Add(time.Minute), 1.00e-6, 18e-6},
		{"Flash-Lite on 31 December", liteTTS, rise.Add(-time.Hour), rise.Add(-59 * time.Minute), 0.50e-6, 6e-6},
		{"Flash-Lite made before midnight, sent after", liteTTS, rise.Add(-10 * time.Second), rise.Add(50 * time.Second), 1.00e-6, 12e-6},
		{"Flash-Lite on 1 January", liteTTS, rise.Add(time.Hour), rise.Add(61 * time.Minute), 1.00e-6, 12e-6},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, _ := serve(t, reply(200, answerTTS(usageTTS, audioBlock(wavOf, "audio/wav"))))
			j := speechJob(t, c.model, "Hi", map[string]any{"voice": "Kore"})
			j.CreatedAt = c.made
			j.Offer = j.Offer.PricedDuring(c.made, c.billedBy)
			sub, err := p.Submit(context.Background(), j)
			if want := 21*c.in + 100*c.out; err != nil || sub.Outcome.CostUSD == nil || !near(*sub.Outcome.CostUSD, want) {
				t.Errorf("cost %v (%v), want %v", sub.Outcome.CostUSD, err, want)
			}
		})
	}
}
