// SPDX-License-Identifier: Apache-2.0
package xai

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/catalog/catalogtest"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/price"
)

const ttsOffer = "grok-voice-tts-1.0"

// mp3 is the start of an MP3 file: an ID3v2 header, which is what the bytes
// of a recorded answer begin with, and what storage tells an MP3 by.
var mp3 = append([]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), make([]byte, 64)...)

// wav is the start of a WAV file.
var wav = append([]byte("RIFF\x24\x00\x00\x00WAVEfmt "), make([]byte, 24)...)

// modelHolding is the model an offer belongs to, as the catalog builds it.
func modelHolding(t *testing.T, offerID string) catalog.Model {
	t.Helper()
	snap, _ := catalogtest.Built(t)
	for _, m := range snap.Models {
		for _, of := range m.Offers {
			if of.ID == offerID {
				return m
			}
		}
	}
	t.Fatalf("no model holds %s", offerID)
	return catalog.Model{}
}

func speechJob(t *testing.T, text string, settings map[string]any) jobs.Job {
	t.Helper()
	of := offer(t, ttsOffer)
	return jobs.Job{ID: 12, UserID: 7, OfferID: of.ID, Provider: catalog.XAI, Kind: catalog.Speech,
		Prompt: text, Settings: settings, Offer: of}
}

// audio is a recorded answer: the bytes, as the guide says, typed by the
// header.
func audio(b []byte) reply {
	return reply{status: 200, body: string(b), header: http.Header{"Content-Type": {"audio/mpeg"}}}
}

// A voice is one call that answers with the audio. The cost is framy's own
// sum: SpaceXSI says none.
func TestSpeechStoresTheAudioAndItsCost(t *testing.T) {
	f := newFake(t)
	f.on("POST /v1/tts", audio(mp3))
	// Tags and the spaces around them count; so does a Cyrillic letter once.
	text := "Привет! [pause] <whisper>Тише…</whisper> [laugh]"
	j := speechJob(t, text, map[string]any{"voice": "sirius", "language": "ru", "response_format": "mp3", "speed": 1.25})
	sub, err := f.provider().Submit(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	out := sub.Outcome
	if out == nil || out.Err != nil || len(out.Results) != 1 || sub.ProviderJobID != "" {
		t.Fatalf("outcome = %+v, provider id %q", out, sub.ProviderJobID)
	}
	if r := out.Results[0]; r.ContentType != "audio/mpeg" || string(r.Data) != string(mp3) || r.URL != "" {
		t.Errorf("result = %s, %d bytes, %q", r.ContentType, len(r.Data), r.URL)
	}
	chars := len([]rune(text))
	if chars != 48 {
		t.Fatalf("the test text has %d characters", chars)
	}
	// 48 characters at $15 a million: $0.00072, the float of that decimal.
	if out.CostUSD == nil || *out.CostUSD != 0.00072 {
		t.Errorf("cost = %v", out.CostUSD)
	}
	s := f.last(t)
	if s.method != "POST" || s.path != "/v1/tts" || s.auth != "Bearer "+testKey || strings.Contains(s.raw, testKey) {
		t.Errorf("sent %s %s with %q to %q", s.method, s.path, s.auth, s.raw)
	}
	want := map[string]any{
		"text": text, "voice_id": "sirius", "language": "ru", "speed": 1.25,
		"output_format": map[string]any{"codec": "mp3"},
	}
	if !same(s.body, want) {
		t.Errorf("body = %v\nwant %v", s.body, want)
	}
}

// With nothing set, SpaceXSI gets what its API requires: a language, auto,
// and the format framy keeps, MP3; no model, no voice.
func TestSpeechAsksForMP3AndAutoByDefault(t *testing.T) {
	f := newFake(t)
	f.on("POST /v1/tts", audio(mp3))
	if _, err := f.provider().Submit(context.Background(), speechJob(t, "Hello.", nil)); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"text": "Hello.", "language": "auto", "output_format": map[string]any{"codec": "mp3"}}
	if got := f.last(t).body; !same(got, want) {
		t.Errorf("body = %v\nwant %v", got, want)
	}
}

// The characters are counted as the estimate counts them, so a voice costs
// after the run what it was shown to cost before it, and as many as the text
// has: no trimming, no discount for a tag.
func TestSpeechCostIsTheEstimate(t *testing.T) {
	of := offer(t, ttsOffer)
	for _, text := range []string{
		"Hello.",
		"  Привіт, світе!\n\n[sigh] <slow><soft>Тихо.</soft></slow>  ",
		"日本語の文章です。",
		strings.Repeat("a", maxSpeechChars),
	} {
		est := price.Of(modelHolding(t, of.ID), of, price.Request{Prompt: text, Settings: map[string]any{"speed": 1.0}})
		got := speechCost(text)
		// The estimate prices the characters and nothing else on this route.
		var chars float64
		for _, l := range est.Lines {
			if l.Billable == catalog.InputText && l.Unit == catalog.UnitCharacter {
				chars = l.Quantity
			}
		}
		if chars != float64(len([]rune(text))) || est.USD != got {
			t.Errorf("%q: the estimate counts %v characters for $%v, the run costs $%v", text[:min(len(text), 12)], chars, est.USD, got)
		}
	}
	if got := speechCost(strings.Repeat("a", maxSpeechChars)); got != 0.9 {
		t.Errorf("60,000 characters cost $%v, want $0.9", got)
	}
}

// The rate in the code is the rate in the descriptor.
func TestSpeechRateIsTheDescriptors(t *testing.T) {
	of := offer(t, ttsOffer)
	n := 0
	for _, r := range of.Routes {
		for _, p := range r.Prices {
			if p.Billable == catalog.InputText && p.Unit == catalog.UnitCharacter {
				n++
				if got := p.CostUSD * 1e6; got != speechUSDPerMillion {
					t.Errorf("the descriptor prices a million characters at $%v, the adapter at $%d", got, speechUSDPerMillion)
				}
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d price lines for the characters", n)
	}
}

// The reference shows a JSON envelope for the answer, the guide shows bytes:
// both are read, and the audio is typed by its own bytes.
func TestSpeechAnswers(t *testing.T) {
	envelope := func(b []byte, ct string) reply {
		return ok(`{"audio":"` + base64.StdEncoding.EncodeToString(b) + `","content_type":"` + ct + `","duration":1.5}`)
	}
	for _, tc := range []struct {
		name     string
		answer   reply
		settings map[string]any
		wantType string
		wantData []byte
	}{
		{"mp3 bytes", audio(mp3), nil, "audio/mpeg", mp3},
		{"wav bytes, typed by the header", reply{status: 200, body: string(wav), header: http.Header{"Content-Type": {"audio/wav"}}}, map[string]any{"response_format": "wav"}, "audio/wave", wav},
		{"bytes with no type", reply{status: 200, body: string(mp3), header: http.Header{"Content-Type": {"application/octet-stream"}}}, nil, "audio/mpeg", mp3},
		{"an envelope", envelope(mp3, "audio/mpeg"), nil, "audio/mpeg", mp3},
		{"an envelope that names the wrong type", envelope(wav, "audio/mpeg"), map[string]any{"response_format": "wav"}, "audio/wave", wav},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.on("POST /v1/tts", tc.answer)
			sub, err := f.provider().Submit(context.Background(), speechJob(t, "Hi", tc.settings))
			if err != nil {
				t.Fatal(err)
			}
			out := sub.Outcome
			if out == nil || out.Err != nil || len(out.Results) != 1 {
				t.Fatalf("outcome = %+v", out)
			}
			if r := out.Results[0]; r.ContentType != tc.wantType || string(r.Data) != string(tc.wantData) {
				t.Errorf("result = %s, %d bytes", r.ContentType, len(r.Data))
			}
			if out.CostUSD == nil || *out.CostUSD != 0.00003 {
				t.Errorf("cost = %v", out.CostUSD)
			}
		})
	}
}

// An answer with no audio in it was paid for by the characters sent: the
// run fails, and its cost is kept.
func TestSpeechWithoutAudioKeepsTheCost(t *testing.T) {
	for name, a := range map[string]reply{
		"empty":             audio(nil),
		"an empty envelope": ok(`{"audio":"","content_type":"audio/mpeg"}`),
		"a broken envelope": ok(`{"audio":"%%%"}`),
		"not an envelope":   ok(`{"error":"?"}`),
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.on("POST /v1/tts", a)
			sub, err := f.provider().Submit(context.Background(), speechJob(t, "Hello there.", nil))
			if err != nil {
				t.Fatal(err)
			}
			out := sub.Outcome
			if out == nil || len(out.Results) != 0 || out.Err == nil || out.Err.Class != jobs.ProviderFailed {
				t.Fatalf("outcome = %+v", out)
			}
			if out.CostUSD == nil || *out.CostUSD != 0.00018 {
				t.Errorf("cost = %v", out.CostUSD)
			}
		})
	}
}

// What framy can tell is wrong is refused before the key is asked for and
// before anything is sent.
func TestSpeechRefusedBeforeItIsSent(t *testing.T) {
	for _, tc := range []struct {
		name     string
		text     string
		settings map[string]any
		inputs   []jobs.Input
	}{
		{"no text", "  \n", nil, nil},
		{"too long a text", strings.Repeat("я", maxSpeechChars+1), nil, nil},
		{"a language it does not speak", "Hi", map[string]any{"language": "xx"}, nil},
		{"pcm, which has no header", "Hi", map[string]any{"response_format": "pcm"}, nil},
		{"a pace too slow", "Hi", map[string]any{"speed": 0.5}, nil},
		{"a pace too quick", "Hi", map[string]any{"speed": 1.6}, nil},
		{"a pace that is not a number", "Hi", map[string]any{"speed": "fast"}, nil},
		{"a voice id that is not one", "Hi", map[string]any{"voice": "eve\",\"speed\":9"}, nil},
		{"a voice that is not text", "Hi", map[string]any{"voice": 7}, nil},
		{"a setting it has no name for", "Hi", map[string]any{"instructions": "whisper"}, nil},
		{"a file", "Hi", nil, []jobs.Input{photo(1)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			j := speechJob(t, tc.text, tc.settings)
			j.Inputs = tc.inputs
			_, err := f.provider().Submit(context.Background(), j)
			assertClass(t, err, jobs.Invalid)
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.got) != 0 {
				t.Errorf("%d requests were sent", len(f.got))
			}
		})
	}
}

// The longest text goes in one request. And the voice is not held to the
// catalog's list: a custom voice's id (#114) goes as it is.
func TestSpeechTakesTheLongestTextAndAnyVoiceID(t *testing.T) {
	for _, id := range []string{"EVE", "k3m9x0qz", "naksh", "my_voice-2"} {
		f := newFake(t)
		f.on("POST /v1/tts", audio(mp3))
		text := strings.Repeat("ы", maxSpeechChars)
		sub, err := f.provider().Submit(context.Background(), speechJob(t, text, map[string]any{"voice": id}))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if got := f.last(t).body["voice_id"]; got != id {
			t.Errorf("voice_id = %v, want %s", got, id)
		}
		if c := sub.Outcome.CostUSD; c == nil || *c != 0.9 {
			t.Errorf("cost = %v", c)
		}
	}
}

// Each class of SpaceXSI's errors on /v1/tts reaches the queue as the class
// the other runs use, with the status of the key it proves. The bodies are
// recorded: SpaceXSI's {"code", "error"} (the reference's, and what /v1/tts
// answered a bad request with on 2 December 2026).
func TestSpeechErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		class  jobs.Class
		key    string
		retry  time.Duration
		header http.Header
	}{
		{"no key", 401, `{"code":"unauthenticated:no-credentials","error":"No credentials presented."}`, jobs.Key, "invalid", 0, nil},
		{"a wrong key", 400, `{"code":"invalid-argument","error":"Incorrect API key provided: xai-Kq7v***Vi. You can obtain an API key from https://console.x.ai."}`, jobs.Key, "invalid", 0, nil},
		{"a blocked key", 403, `{"code":"permission-denied","error":"Your API key or team is blocked."}`, jobs.Key, "invalid", 0, nil},
		{"a key kept from voice", 403, `{"code":"permission-denied","error":"The caller does not have permission to execute the specified operation."}`, jobs.Key, "", 0, nil},
		{"no credits yet", 403, `{"code":"permission-denied","error":"Your newly created team doesn't have any credits yet. You can purchase credits on https://console.x.ai."}`, jobs.Money, "no_credits", 0, nil},
		{"the spending limit", 429, `{"code":"resource-exhausted","error":"Your team has either used all available credits or reached its monthly spending limit."}`, jobs.Money, "no_credits", 0, nil},
		{"a rate", 429, `{"code":"resource-exhausted","error":"Too many requests"}`, jobs.RateLimited, "", 7 * time.Second, http.Header{"Retry-After": {"7"}}},
		{"a region", 403, `{"error":"This service is not available in your region."}`, jobs.Region, "", 0, nil},
		{"an unknown voice", 404, `{"code":"not-found","error":"Voice not found."}`, jobs.Refused, "", 0, nil},
		{"an unknown language", 400, `{"code":"Client specified an invalid argument","error":"Invalid language."}`, jobs.Refused, "", 0, nil},
		{"a bad field", 422, `{"error":{"message":"speed must be between 0.7 and 1.5","code":"invalid_request"}}`, jobs.Refused, "", 0, nil},
		{"a text moderation stopped", 400, `{"code":"invalid-argument","error":"The text violates our usage guidelines."}`, jobs.Moderation, "", 0, nil},
		{"overloaded", 503, `{"code":"unavailable","error":"Service temporarily unavailable"}`, jobs.Unavailable, "", 0, nil},
		{"Cloudflare could not reach it", 522, `<html>`, jobs.Unavailable, "", 0, nil},
		{"Cloudflare gave up", 524, `<html>`, jobs.Timeout, "", 0, nil},
		{"a gateway timeout", 504, ``, jobs.Timeout, "", 0, nil},
		{"an internal error", 500, `{"code":"internal","error":"Internal error"}`, jobs.ProviderFailed, "", 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.on("POST /v1/tts", reply{status: tc.status, body: tc.body, header: tc.header})
			_, err := f.provider().Submit(context.Background(), speechJob(t, "Hello there.", nil))
			var pe *jobs.Error
			if !errors.As(err, &pe) || pe.Class != tc.class {
				t.Fatalf("err = %v, want %s", err, tc.class)
			}
			var hint interface{ KeyStatus() string }
			got := ""
			if errors.As(err, &hint) {
				got = hint.KeyStatus()
			}
			if got != tc.key {
				t.Errorf("key status = %q, want %q", got, tc.key)
			}
			if pe.RetryAfter != tc.retry {
				t.Errorf("retry after = %v", pe.RetryAfter)
			}
			if msg := err.Error(); strings.Contains(msg, testKey) || strings.Contains(msg, "xai-Kq7v") || strings.Contains(msg, "Hello there") {
				t.Errorf("the error carries the key or the text: %v", err)
			}
		})
	}
}

func TestSpeechNeedsAKeyBeforeAnythingIsSent(t *testing.T) {
	p := New(Config{Base: "http://127.0.0.1:1/v1"})
	_, err := p.Submit(context.Background(), speechJob(t, "Hi", nil))
	assertClass(t, err, jobs.Key)
}

func TestSpeechIsNotPolled(t *testing.T) {
	_, err := New(Config{}).Poll(context.Background(), speechJob(t, "Hi", nil))
	assertClass(t, err, jobs.NoAdapter)
}
