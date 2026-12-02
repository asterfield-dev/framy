// SPDX-License-Identifier: Apache-2.0
package xai

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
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
// has: no trimming, no discount for a tag. The two are the same float, bit for
// bit, at every length.
func TestSpeechCostIsTheEstimate(t *testing.T) {
	of := offer(t, ttsOffer)
	m := modelHolding(t, of.ID)
	check := func(text string) {
		t.Helper()
		est := price.Of(m, of, price.Request{Prompt: text, Settings: map[string]any{"speed": 1.0}})
		// The estimate prices the characters and nothing else on this route.
		var chars float64
		for _, l := range est.Lines {
			if l.Billable == catalog.InputText && l.Unit == catalog.UnitCharacter {
				chars = l.Quantity
			}
		}
		got := speechCost(text)
		if n := float64(len([]rune(text))); chars != n || est.USD != got || est.MaxUSD != got {
			t.Fatalf("%d characters: the estimate counts %v for $%v (at most $%v), the run costs $%v", int(n), chars, est.USD, est.MaxUSD, got)
		}
	}
	for _, text := range []string{
		"Hello.",
		"  Привіт, світе!\n\n[sigh] <slow><soft>Тихо.</soft></slow>  ",
		"日本語の文章です。",
	} {
		check(text)
	}
	for n := 1; n <= maxSpeechChars; n += 997 {
		check(strings.Repeat("ы", n))
	}
	for n := 1; n <= 300; n++ {
		check(strings.Repeat("a", n))
	}
	check(strings.Repeat("a", maxSpeechChars))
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
		{"too long a text for WAV", strings.Repeat("я", maxWAVChars+1), map[string]any{"response_format": "wav"}, nil},
		{"a language it does not speak", "Hi", map[string]any{"language": "xx"}, nil},
		{"pcm, which has no header", "Hi", map[string]any{"response_format": "pcm"}, nil},
		{"a pace too slow", "Hi", map[string]any{"speed": 0.5}, nil},
		{"a pace too quick", "Hi", map[string]any{"speed": 1.6}, nil},
		{"a pace that is not a number", "Hi", map[string]any{"speed": "fast"}, nil},
		{"a voice id that is not one", "Hi", map[string]any{"voice": "eve\",\"speed\":9"}, nil},
		{"a voice that is not text", "Hi", map[string]any{"voice": 7}, nil},
		{"a custom voice as a setting", "Hi", map[string]any{"voice": "k3m9x0qz"}, nil},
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

// The longest text goes in one request, with any of the built-in voices in
// any case. A custom voice's id is no setting: it goes as the job's voice,
// with the person's word (voices_test.go).
func TestSpeechTakesTheLongestTextAndAnyBuiltInVoice(t *testing.T) {
	for _, id := range []string{"EVE", "naksh", "Liora"} {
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

// WAV is not compressed, so its text is held to a quarter of MP3's; at the
// limit it still goes.
func TestSpeechWAVTakesUpToItsLimit(t *testing.T) {
	f := newFake(t)
	f.on("POST /v1/tts", reply{status: 200, body: string(wav), header: http.Header{"Content-Type": {"audio/wav"}}})
	text := strings.Repeat("ы", maxWAVChars)
	sub, err := f.provider().Submit(context.Background(), speechJob(t, text, map[string]any{"response_format": "wav"}))
	if err != nil {
		t.Fatal(err)
	}
	if c := sub.Outcome.CostUSD; c == nil || *c != speechCost(text) {
		t.Errorf("cost = %v", c)
	}
	// The same text as MP3 and a longer one as MP3 go as before.
	_, err = speechRequest(speechJob(t, strings.Repeat("ы", maxSpeechChars), map[string]any{"response_format": "mp3"}))
	if err != nil {
		t.Errorf("the longest MP3 text: %v", err)
	}
	_, err = speechRequest(speechJob(t, strings.Repeat("ы", maxWAVChars+1), map[string]any{"response_format": "wav"}))
	var pe *jobs.Error
	if !errors.As(err, &pe) || pe.Class != jobs.Invalid || !strings.Contains(err.Error(), "WAV") {
		t.Errorf("a text over the WAV limit: %v", err)
	}
}

// server answers /v1/tts with handler and says what it was asked with.
func speechServer(t *testing.T, handler http.HandlerFunc) *Provider {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New(Config{
		Base: srv.URL + "/v1", HTTP: srv.Client(), UserAgent: "framy-test",
		Key: func(context.Context, jobs.Job) (string, error) { return testKey, nil },
	})
}

// A voice is asked for audio, not for JSON alone.
func TestSpeechAcceptsAudio(t *testing.T) {
	var accept string
	p := speechServer(t, func(w http.ResponseWriter, r *http.Request) {
		accept = r.Header.Get("Accept")
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(mp3)
	})
	if _, err := p.Submit(context.Background(), speechJob(t, "Hi", nil)); err != nil {
		t.Fatal(err)
	}
	if want := "audio/mpeg, audio/wav, application/json;q=0.5"; accept != want {
		t.Errorf("Accept = %q, want %q", accept, want)
	}
}

// What a voice's answer may hold is held to 128 MiB, less where the adapter is
// set lower, and a run too large to read is a paid run that failed: its cost
// is kept.
func TestSpeechAnswerLimit(t *testing.T) {
	if maxSpeechResponse != 128<<20 || maxSpeechResponse >= DefaultMaxResponse {
		t.Fatalf("maxSpeechResponse = %d", maxSpeechResponse)
	}
	big := bytes.Repeat([]byte{0x55}, 4096)
	copy(big, mp3)
	envelope := []byte(`{"audio":"` + base64.StdEncoding.EncodeToString(big) + `","content_type":"audio/mpeg"}`)
	for name, tc := range map[string]struct {
		ct      string
		body    []byte
		chunked bool
	}{
		"bytes":                 {"audio/mpeg", big, false},
		"bytes, length unknown": {"audio/mpeg", big, true},
		"an envelope":           {"application/json", envelope, false},
	} {
		t.Run(name, func(t *testing.T) {
			p := speechServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.ct)
				if tc.chunked {
					w.(http.Flusher).Flush()
				}
				_, _ = w.Write(tc.body)
			})
			p.cfg.MaxResponse = 1024
			text := "Hello there."
			sub, err := p.Submit(context.Background(), speechJob(t, text, nil))
			if err != nil {
				t.Fatal(err)
			}
			out := sub.Outcome
			if out == nil || len(out.Results) != 0 || out.Err == nil || out.Err.Class != jobs.ProviderFailed {
				t.Fatalf("outcome = %+v", out)
			}
			if out.CostUSD == nil || *out.CostUSD != speechCost(text) {
				t.Errorf("cost = %v", out.CostUSD)
			}
			if !strings.Contains(out.Err.Error(), "larger than") {
				t.Errorf("error = %v", out.Err)
			}
			// The same answer under a limit that holds it is read.
			p.cfg.MaxResponse = 1 << 20
			sub, err = p.Submit(context.Background(), speechJob(t, text, nil))
			if err != nil || sub.Outcome.Err != nil || len(sub.Outcome.Results) != 1 || !bytes.Equal(sub.Outcome.Results[0].Data, big) {
				t.Errorf("under a limit that holds it: %v, %+v", err, sub.Outcome)
			}
		})
	}
}

// A connection cut after the answer began is a paid run that failed, not a
// free one: its cost is kept, and the run is not tried again.
func TestSpeechCutAnswerKeepsTheCost(t *testing.T) {
	envelope := `{"audio":"` + base64.StdEncoding.EncodeToString(mp3)
	for name, tc := range map[string]struct{ ct, body string }{
		"bytes":                        {"audio/mpeg", string(mp3)},
		"an envelope inside the audio": {"application/json", envelope[:len(envelope)-10]},
		"an envelope before the audio": {"application/json", `{"conte`},
	} {
		t.Run(name, func(t *testing.T) {
			p := speechServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.ct)
				w.Header().Set("Content-Length", strconv.Itoa(len(tc.body)+5000))
				_, _ = w.Write([]byte(tc.body))
			})
			text := "Hello there."
			sub, err := p.Submit(context.Background(), speechJob(t, text, nil))
			if err != nil {
				t.Fatalf("the paid run came back as an error: %v", err)
			}
			out := sub.Outcome
			if out == nil || out.Err == nil || out.Err.Class != jobs.ProviderFailed {
				t.Fatalf("outcome = %+v", out)
			}
			// A cut after the audio is whole may still lose the content type
			// only; the audio of a complete string is kept.
			if out.CostUSD == nil || *out.CostUSD != speechCost(text) {
				t.Errorf("cost = %v", out.CostUSD)
			}
		})
	}
}

// A deadline or a stop that ends the read of a paid answer keeps the cost
// and has the class the queue gives them.
func TestSpeechStoppedReadKeepsTheCost(t *testing.T) {
	release := make(chan struct{})
	p := speechServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("Content-Length", "100000")
		_, _ = w.Write(mp3)
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	t.Cleanup(func() { close(release) })
	for name, tc := range map[string]struct {
		ctx   func() (context.Context, context.CancelFunc)
		class jobs.Class
	}{
		"a deadline": {func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 200*time.Millisecond)
		}, jobs.Timeout},
		"a stop": {func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(200*time.Millisecond, cancel)
			return ctx, cancel
		}, jobs.Interrupted},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := tc.ctx()
			defer cancel()
			text := "Hello there."
			sub, err := p.Submit(ctx, speechJob(t, text, nil))
			if err != nil {
				t.Fatalf("the paid run came back as an error: %v", err)
			}
			out := sub.Outcome
			if out == nil || out.Err == nil || out.Err.Class != tc.class {
				t.Fatalf("outcome = %+v, want %s", out, tc.class)
			}
			if out.CostUSD == nil || *out.CostUSD != speechCost(text) {
				t.Errorf("cost = %v", out.CostUSD)
			}
		})
	}
}

// The envelope is read as a stream whatever the order of its members, and a
// string that is not base64 is a bad answer, not a failed read.
func TestSpeechEnvelopeShapes(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString(mp3)
	// A slash may be escaped in JSON, and base64 has slashes.
	withSlash := []byte{0xfb, 0xff, 0xfe, 0x01, 0x02, 0x03}
	slashed := base64.StdEncoding.EncodeToString(withSlash)
	if !strings.Contains(slashed, "/") {
		t.Fatal("the test bytes have no slash in base64")
	}
	escaped := strings.ReplaceAll(slashed, "/", `\/`)
	for name, tc := range map[string]struct {
		body string
		want []byte
		typ  string
		bad  bool
	}{
		"audio first":               {`{"audio":"` + b64 + `","content_type":"audio/mpeg"}`, mp3, "audio/mpeg", false},
		"audio last":                {`{"content_type":"audio/mpeg","duration":1.5,"words":[{"w":"hi"}],"audio":"` + b64 + `"}`, mp3, "audio/mpeg", false},
		"audio alone":               {` { "audio" : "` + b64 + `" } `, mp3, "audio/mpeg", false},
		"escaped slashes":           {`{"audio":"` + escaped + `"}`, withSlash, "audio/mpeg", false},
		"no audio":                  {`{"duration":1}`, nil, "", true},
		"audio null":                {`{"audio":null}`, nil, "", true},
		"audio not a string":        {`{"audio":12}`, nil, "", true},
		"audio empty":               {`{"audio":""}`, nil, "", true},
		"not base64":                {`{"audio":"%%%%"}`, nil, "", true},
		"an escape":                 {`{"audio":"\u0041AAA"}`, nil, "", true},
		"a content type of no sort": {`{"audio":"` + b64 + `","content_type":7}`, mp3, "audio/mpeg", false},
	} {
		t.Run(name, func(t *testing.T) {
			got, typ, err := readSpeech(strings.NewReader(tc.body), int64(len(tc.body)), "application/json", map[string]any{})
			var bad *badAnswer
			if tc.bad {
				if !errors.As(err, &bad) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil || !bytes.Equal(got, tc.want) || typ != tc.typ {
				t.Errorf("got %d bytes, %q, %v", len(got), typ, err)
			}
		})
	}
}

// A cut after the audio's string closed has lost only the content type, a
// hint: the audio is whole and is kept.
func TestSpeechCutAfterTheAudioKeepsTheAudio(t *testing.T) {
	body := `{"audio":"` + base64.StdEncoding.EncodeToString(mp3) + `","content_type":"aud`
	p := speechServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)+5000))
		_, _ = w.Write([]byte(body))
	})
	sub, err := p.Submit(context.Background(), speechJob(t, "Hi", nil))
	if err != nil || sub.Outcome.Err != nil || len(sub.Outcome.Results) != 1 || !bytes.Equal(sub.Outcome.Results[0].Data, mp3) {
		t.Fatalf("%v, %+v", err, sub.Outcome)
	}
}
