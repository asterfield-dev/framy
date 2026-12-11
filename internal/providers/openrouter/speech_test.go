// SPDX-License-Identifier: Apache-2.0
package openrouter

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/catalog/catalogtest"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/metrics"
)

// mp3 is the start of an MP3 with an ID3 tag, as storage sniffs one.
var mp3 = []byte("ID3\x04\x00\x00\x00\x00\x00\x00\xff\xfb\x90\x00")

// genID is a generation id as OpenRouter names a voice's.
const genID = "gen-tts-1795432965-I0l4lmqIVyoTcf5pkYi0"

// voiceOffer is ElevenLabs v4 as OpenRouter lists it: one route that makes
// MP3 or raw PCM, with a list of voices, and speed.
func voiceOffer() catalog.Offer {
	params := map[string]catalog.Param{
		"voice":           {Type: catalog.Enum, Values: []any{"Rachel", "Adam"}},
		"response_format": {Type: catalog.Enum, Values: []any{"mp3", "pcm"}},
		"speed":           {Type: catalog.Range, Min: ptr(0.7), Max: ptr(1.2)},
	}
	return catalog.Offer{
		ID: "openrouter:elevenlabs/eleven-v4", ModelID: "elevenlabs/eleven-v4", Provider: catalog.OpenRouter,
		ProviderModelID: "elevenlabs/eleven-v4", Kind: catalog.Speech, Params: params,
		Routes: []catalog.Route{{Provider: "elevenlabs", Params: params}},
	}
}

// geminiOffer is Gemini 3.8 Flash TTS: raw PCM or WAV, a direction, two
// upstreams.
func geminiOffer() catalog.Offer {
	params := map[string]catalog.Param{
		"voice":           {Type: catalog.Enum, Values: []any{"Kore", "Puck"}},
		"response_format": {Type: catalog.Enum, Values: []any{"pcm", "wav"}},
		"instructions":    {Type: catalog.Text},
	}
	return catalog.Offer{
		ID: "openrouter:google/gemini-3.8-flash-tts", ModelID: "google/gemini-3.8-flash-tts", Provider: catalog.OpenRouter,
		ProviderModelID: "google/gemini-3.8-flash-tts", Kind: catalog.Speech, Params: params,
		Routes: []catalog.Route{{Provider: "google-ai-studio", Params: params}, {Provider: "google-vertex/global", Params: params}},
	}
}

// heygenOffer is HeyGen Voice 1 Turbo: raw PCM alone.
func heygenOffer() catalog.Offer {
	params := map[string]catalog.Param{
		"voice":           {Type: catalog.Enum, Values: []any{"nadine"}},
		"response_format": {Type: catalog.Enum, Values: []any{"pcm"}},
	}
	return catalog.Offer{
		ID: "openrouter:heygen/heygen-voice-1-turbo", ModelID: "heygen/heygen-voice-1-turbo", Provider: catalog.OpenRouter,
		ProviderModelID: "heygen/heygen-voice-1-turbo", Kind: catalog.Speech, Params: params,
		Routes: []catalog.Route{{Provider: "heygen", Params: params}},
	}
}

func voiceJob(of catalog.Offer, settings map[string]any) jobs.Job {
	return jobs.Job{
		ID: 11, UserID: 1001, OfferID: of.ID, ModelID: of.ModelID, Provider: of.Provider, Kind: catalog.Speech,
		Prompt: "Привіт, як справи?", Settings: settings, Offer: of,
	}
}

// speechFake is OpenRouter's speech API and its generation records: it
// answers the voice as told, and GET /generation with each answer of
// generation in turn, the last one again.
type speechFake struct {
	t          *testing.T
	mu         sync.Mutex
	speech     func(w http.ResponseWriter)
	generation []func(w http.ResponseWriter)
	body       map[string]any
	header     http.Header
	asked      []string
	askedKey   []string
	speeches   int
}

func (f *speechFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/audio/speech":
		f.speeches++
		f.header = r.Header.Clone()
		raw, _ := io.ReadAll(r.Body)
		f.body = nil
		if err := json.Unmarshal(raw, &f.body); err != nil {
			f.t.Errorf("speech body: %v", err)
		}
		f.speech(w)
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/generation":
		f.asked = append(f.asked, r.URL.Query().Get("id"))
		f.askedKey = append(f.askedKey, r.Header.Get("Authorization"))
		if len(f.generation) == 0 {
			http.NotFound(w, r)
			return
		}
		answer := f.generation[min(len(f.asked)-1, len(f.generation)-1)]
		answer(w)
	default:
		f.t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}
}

func serveSpeech(t *testing.T, f *speechFake) *Provider {
	t.Helper()
	f.t = t
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	p := New(Config{
		Base:       srv.URL + "/api/v1",
		HTTP:       srv.Client(),
		Referer:    AppURL,
		Title:      "framy",
		Categories: AppCategories,
		Key:        func(context.Context, jobs.Job) (string, error) { return "sk-or-v1-test", nil },
		CostWait:   2 * time.Second,
	})
	p.cfg.costPauses = []time.Duration{time.Millisecond}
	return p
}

// sound answers with audio of the type, and the generation id.
func sound(contentType string, data []byte) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("X-Generation-Id", genID)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}
}

// record is GET /generation's answer for a finished voice, as OpenRouter's
// API reference gives its fields.
func record(fields string) func(http.ResponseWriter) {
	return reply(200, `{"data":{"id":"`+genID+`","api_type":"tts","model":"elevenlabs/eleven-v4","provider_name":"ElevenLabs",`+fields+`}}`)
}

var notYet = reply(404, `{"error":{"code":404,"message":"Generation not found"}}`)

func TestAVoiceIsKeptWithItsCostFromTheGeneration(t *testing.T) {
	f := &speechFake{
		speech:     sound("audio/mpeg", mp3),
		generation: []func(http.ResponseWriter){record(`"total_cost":0.00144,"usage":0.00144,"is_byok":false,"upstream_inference_cost":null`)},
	}
	p := serveSpeech(t, f)
	j := voiceJob(voiceOffer(), map[string]any{"voice": "Rachel", "language": "uk", "speed": 1.1})
	sub, err := p.Submit(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if sub.ProviderJobID != genID {
		t.Errorf("provider job id %q, want the generation's %q", sub.ProviderJobID, genID)
	}
	out := sub.Outcome
	if out == nil || out.Err != nil || len(out.Results) != 1 {
		t.Fatalf("outcome %+v", out)
	}
	if r := out.Results[0]; r.ContentType != "audio/mpeg" || !bytes.Equal(r.Data, mp3) {
		t.Errorf("result %q %q", r.ContentType, r.Data)
	}
	if out.CostUSD == nil || *out.CostUSD != 0.00144 {
		t.Errorf("cost %v, want the generation's total_cost 0.00144", out.CostUSD)
	}

	if got := f.header.Get("Authorization"); got != "Bearer sk-or-v1-test" {
		t.Errorf("authorization %q", got)
	}
	attributed(t, f.header)
	b := f.body
	if b["model"] != "elevenlabs/eleven-v4" || b["input"] != j.Prompt || b["voice"] != "Rachel" || b["response_format"] != "mp3" || b["speed"] != 1.1 {
		t.Errorf("body %v", b)
	}
	if _, sent := b["language"]; sent {
		t.Errorf("body %v: the language is no field of the speech API", b)
	}
	if b["user"] != jobs.SafetyID(1001) {
		t.Errorf("user %v: a hash of the person's id", b["user"])
	}
	prefs, _ := b["provider"].(map[string]any)
	options, _ := prefs["options"].(map[string]any)
	eleven, _ := options["elevenlabs"].(map[string]any)
	if prefs["sort"] != "price" || eleven["language_code"] != "uk" {
		t.Errorf("provider %v: ElevenLabs takes the language as its own language_code", prefs)
	}
	if len(f.asked) != 1 || f.asked[0] != genID || f.askedKey[0] != "Bearer sk-or-v1-test" {
		t.Errorf("generation asked %v with %v, want %s once with the key that paid", f.asked, f.askedKey, genID)
	}
}

func TestAVoiceOnTheOwnKeyOfItsUpstreamCostsBothBills(t *testing.T) {
	f := &speechFake{
		speech:     sound("audio/mpeg", mp3),
		generation: []func(http.ResponseWriter){record(`"total_cost":0.0001,"is_byok":true,"upstream_inference_cost":0.002`)},
	}
	sub, err := serveSpeech(t, f).Submit(context.Background(), voiceJob(voiceOffer(), map[string]any{"voice": "Adam"}))
	if err != nil {
		t.Fatal(err)
	}
	if c := sub.Outcome.CostUSD; c == nil || *c != 0.0021 {
		t.Errorf("cost %v, want OpenRouter's fee and the upstream's bill, 0.0021", c)
	}
}

func TestTheGenerationLateThenReady(t *testing.T) {
	f := &speechFake{
		speech: sound("audio/mpeg", mp3),
		generation: []func(http.ResponseWriter){
			notYet,
			reply(503, `{"error":{"code":503,"message":"try later"}}`),
			record(`"total_cost":null`),
			record(`"total_cost":0.0009,"is_byok":false`),
		},
	}
	sub, err := serveSpeech(t, f).Submit(context.Background(), voiceJob(voiceOffer(), map[string]any{"voice": "Rachel"}))
	if err != nil {
		t.Fatal(err)
	}
	if c := sub.Outcome.CostUSD; c == nil || *c != 0.0009 {
		t.Errorf("cost %v, want 0.0009 once the record came", c)
	}
	if len(f.asked) != 4 {
		t.Errorf("asked %d times, want 4: three not ready, then the record", len(f.asked))
	}
}

func TestTheGenerationNeverReadyKeepsTheEstimate(t *testing.T) {
	f := &speechFake{speech: sound("audio/mpeg", mp3), generation: []func(http.ResponseWriter){notYet}}
	p := serveSpeech(t, f)
	p.cfg.CostWait = 100 * time.Millisecond
	p.cfg.costPauses = []time.Duration{10 * time.Millisecond}
	start := time.Now()
	sub, err := p.Submit(context.Background(), voiceJob(voiceOffer(), map[string]any{"voice": "Rachel"}))
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("took %s: the wait for the record is bounded by CostWait", took)
	}
	out := sub.Outcome
	if out == nil || out.Err != nil || len(out.Results) != 1 || out.CostUSD != nil {
		t.Fatalf("outcome %+v: the sound is kept, and the cost stays unknown, so the estimate stands", out)
	}
	if sub.ProviderJobID != genID || len(f.asked) < 2 {
		t.Errorf("provider id %q, asked %d times", sub.ProviderJobID, len(f.asked))
	}
}

func TestAGenerationTheKeyMayNotReadIsNotAskedAgain(t *testing.T) {
	f := &speechFake{speech: sound("audio/mpeg", mp3), generation: []func(http.ResponseWriter){reply(403, `{"error":{"code":403,"message":"forbidden"}}`)}}
	sub, err := serveSpeech(t, f).Submit(context.Background(), voiceJob(voiceOffer(), map[string]any{"voice": "Rachel"}))
	if err != nil || sub.Outcome == nil || sub.Outcome.Err != nil || sub.Outcome.CostUSD != nil {
		t.Fatalf("submission %+v, %v: a record not given fails nothing", sub, err)
	}
	if len(f.asked) != 1 {
		t.Errorf("asked %d times, want 1", len(f.asked))
	}
}

func TestAVoiceWithNoGenerationIDHasNoCost(t *testing.T) {
	f := &speechFake{speech: func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(mp3)
	}}
	sub, err := serveSpeech(t, f).Submit(context.Background(), voiceJob(voiceOffer(), map[string]any{"voice": "Rachel"}))
	if err != nil || sub.ProviderJobID != "" || sub.Outcome == nil || len(sub.Outcome.Results) != 1 || sub.Outcome.CostUSD != nil {
		t.Fatalf("submission %+v, %v", sub, err)
	}
	if len(f.asked) != 0 {
		t.Errorf("asked for a generation with no id: %v", f.asked)
	}
}

func TestGeminiGetsWAV(t *testing.T) {
	wavData := wav([]byte{1, 0, 2, 0}, 24000)
	f := &speechFake{speech: sound("audio/wav", wavData), generation: []func(http.ResponseWriter){record(`"total_cost":0.0003`)}}
	j := voiceJob(geminiOffer(), map[string]any{"voice": "Kore", "language": "uk", "instructions": "Warmly."})
	sub, err := serveSpeech(t, f).Submit(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	b := f.body
	if b["response_format"] != "wav" || b["instructions"] != "Warmly." {
		t.Errorf("body %v: Gemini makes no MP3, and raw PCM plays nowhere, so it gets WAV", b)
	}
	prefs := b["provider"].(map[string]any)
	if _, ok := prefs["options"]; ok {
		t.Errorf("provider %v: Gemini hears the language in the words, and takes no option for it", prefs)
	}
	if _, ok := prefs["only"]; ok {
		t.Errorf("provider %v: both upstreams make WAV", prefs)
	}
	if r := sub.Outcome.Results[0]; r.ContentType != "audio/wav" || !bytes.Equal(r.Data, wavData) {
		t.Errorf("result %q, %d bytes", r.ContentType, len(r.Data))
	}
}

func TestRawPCMIsKeptAsWAVAtItsRate(t *testing.T) {
	pcm := []byte{0x10, 0x00, 0xf0, 0xff, 0x20, 0x00, 0x7f}
	f := &speechFake{speech: sound("audio/pcm", pcm), generation: []func(http.ResponseWriter){record(`"total_cost":0.00007`)}}
	sub, err := serveSpeech(t, f).Submit(context.Background(), voiceJob(heygenOffer(), map[string]any{"voice": "nadine", "language": "uk"}))
	if err != nil {
		t.Fatal(err)
	}
	if f.body["response_format"] != "pcm" {
		t.Errorf("body %v: HeyGen makes raw PCM alone", f.body)
	}
	opts := f.body["provider"].(map[string]any)["options"].(map[string]any)
	if opts["heygen"].(map[string]any)["language"] != "uk" {
		t.Errorf("options %v: HeyGen takes the language as its own option", opts)
	}
	r := sub.Outcome.Results[0]
	if r.ContentType != "audio/wav" || string(r.Data[:4]) != "RIFF" || string(r.Data[8:16]) != "WAVEfmt " {
		t.Fatalf("result %q % x", r.ContentType, r.Data[:min(16, len(r.Data))])
	}
	le := binary.LittleEndian
	if ch, rate, bits := le.Uint16(r.Data[22:]), le.Uint32(r.Data[24:]), le.Uint16(r.Data[34:]); ch != 1 || rate != 44100 || bits != 16 {
		t.Errorf("WAV of %d channels at %d Hz, %d bits; want HeyGen's mono 44.1 kHz 16-bit", ch, rate, bits)
	}
	if n := le.Uint32(r.Data[40:]); n != 6 || !bytes.Equal(r.Data[44:], pcm[:6]) || le.Uint32(r.Data[4:]) != 36+6 {
		t.Errorf("data of %d bytes: the whole samples, the odd byte left out", n)
	}
}

func TestAFreeVoiceGoesToItsFreeID(t *testing.T) {
	of := heygenOffer()
	of.Routes[0].Free = &catalog.FreeVariant{Model: "heygen/heygen-voice-1-turbo:free"}
	f := &speechFake{speech: sound("audio/pcm", []byte{0, 0}), generation: []func(http.ResponseWriter){record(`"total_cost":0`)}}
	j := voiceJob(of, map[string]any{"voice": "nadine"})
	j.EstimateFree, j.EstimateUSD = true, ptr(0)
	sub, err := serveSpeech(t, f).Submit(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if f.body["model"] != "heygen/heygen-voice-1-turbo:free" {
		t.Errorf("model %v, want the free id", f.body["model"])
	}
	if only := f.body["provider"].(map[string]any)["only"]; len(only.([]any)) != 1 || only.([]any)[0] != "heygen" {
		t.Errorf("only %v, want the free variant's upstream", only)
	}
	if c := sub.Outcome.CostUSD; c == nil || *c != 0 {
		t.Errorf("cost %v, want 0", c)
	}

	of.Routes[0].Free = nil
	j = voiceJob(of, map[string]any{"voice": "nadine"})
	j.EstimateFree, j.EstimateUSD = true, ptr(0)
	_, err = serveSpeech(t, &speechFake{}).Submit(context.Background(), j)
	if pe := classOf(t, err); pe.Class != jobs.Invalid {
		t.Errorf("class %s: a free run priced at nothing does not go to the paid route", pe.Class)
	}
}

// Fish's S3 Pro is on OpenRouter only as its free id (4 December 2026): its
// one route is the free variant, with S2.1 Pro's settings and no price. A
// run, a cloned voice too, goes to the free id on Fish alone.
func TestAFreeOnlyVoiceGoesToItsFreeID(t *testing.T) {
	params := map[string]catalog.Param{
		"voice":           {Type: catalog.Text},
		"instructions":    {Type: catalog.Text},
		"response_format": {Type: catalog.Enum, Values: []any{"mp3", "pcm"}},
		"speed":           {Type: catalog.Range, Min: ptr(0.5), Max: ptr(2.0)},
	}
	of := catalog.Offer{
		ID: "openrouter:fish-audio/s3-pro", ModelID: "fish-audio/s3-pro", Provider: catalog.OpenRouter,
		ProviderModelID: "fish-audio/s3-pro", Kind: catalog.Speech, Params: params, InputModalities: []string{"text", "audio"},
		Routes: []catalog.Route{{Provider: "fish-audio", Params: params, Free: &catalog.FreeVariant{Model: "fish-audio/s3-pro:free", Inputs: []string{"audio"}}}},
	}
	for _, c := range []struct {
		name     string
		settings map[string]any
		inputs   []jobs.Input
	}{
		{"words", map[string]any{"speed": 1.5, "instructions": "calm"}, nil},
		{"a clone", map[string]any{"response_format": "mp3"}, []jobs.Input{clip("me")}},
	} {
		f := &speechFake{speech: sound("audio/mpeg", mp3), generation: []func(http.ResponseWriter){record(`"total_cost":0`)}}
		j := voiceJob(of, c.settings)
		if len(c.inputs) > 0 {
			j = consented(j)
		}
		j.Inputs, j.EstimateFree, j.EstimateUSD = c.inputs, true, ptr(0)
		sub, err := serveSpeech(t, f).Submit(context.Background(), j)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if f.body["model"] != "fish-audio/s3-pro:free" {
			t.Errorf("%s: model %v, want the free id", c.name, f.body["model"])
		}
		if only := f.body["provider"].(map[string]any)["only"].([]any); len(only) != 1 || only[0] != "fish-audio" {
			t.Errorf("%s: only %v, want Fish", c.name, only)
		}
		if _, cloned := f.body["input_references"]; cloned != (len(c.inputs) > 0) {
			t.Errorf("%s: input_references %v", c.name, f.body["input_references"])
		}
		if cost := sub.Outcome.CostUSD; cost == nil || *cost != 0 {
			t.Errorf("%s: cost %v, want 0", c.name, cost)
		}
	}
}

// A free voice whose key has spent the day's free requests ends as
// free_daily at once, with no wait to go again: OpenRouter names the limit
// (limit_source or its words), or it renews past a minute's. The limit of a
// minute, and a 429 of a paid route, stay rate_limited and go again.
func TestAFreeVoiceOverTheDailyLimitEndsAtOnce(t *testing.T) {
	params := map[string]catalog.Param{"voice": {Type: catalog.Text}, "response_format": {Type: catalog.Enum, Values: []any{"mp3"}}}
	free := catalog.Offer{
		ID: "openrouter:fish-audio/s3-pro", ModelID: "fish-audio/s3-pro", Provider: catalog.OpenRouter,
		ProviderModelID: "fish-audio/s3-pro", Kind: catalog.Speech, Params: params, InputModalities: []string{"text"},
		Routes: []catalog.Route{{Provider: "fish-audio", Params: params, Free: &catalog.FreeVariant{Model: "fish-audio/s3-pro:free"}}},
	}
	resetIn := func(d time.Duration) string { return strconv.FormatInt(time.Now().Add(d).UnixMilli(), 10) }
	limited := func(body string, headers map[string]string) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) {
			for k, v := range headers {
				w.Header().Set(k, v)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, body)
		}
	}
	day := `{"error":{"code":429,"message":"Rate limit exceeded: free-models-per-day. Add 10 credits to unlock 1000 free model requests per day","metadata":{"limit_source":"openrouter_free_tier_daily"}}}`
	minute := `{"error":{"code":429,"message":"Rate limit exceeded: free-models-per-min.","metadata":{"limit_source":"openrouter_free_tier_per_minute","headers":{"X-RateLimit-Limit":"20","X-RateLimit-Remaining":"0","X-RateLimit-Reset":"` + resetIn(40*time.Second) + `"}}}}`
	bare := `{"error":{"code":429,"message":"Rate limit exceeded","metadata":{"error_type":"rate_limit_exceeded"}}}`
	for _, c := range []struct {
		name    string
		paid    bool
		answer  func(http.ResponseWriter)
		want    jobs.Class
		waitMax time.Duration
	}{
		{"the day's, named", false, limited(day, nil), jobs.FreeDaily, 0},
		{"the day's, by its words only", false, limited(strings.Replace(day, `"limit_source":"openrouter_free_tier_daily"`, `"x":1`, 1), nil), jobs.FreeDaily, 0},
		{"a reset hours away", false, limited(bare, map[string]string{"X-RateLimit-Reset": resetIn(7 * time.Hour)}), jobs.FreeDaily, 0},
		{"a reset hours away in the body", false, limited(`{"error":{"code":429,"message":"Rate limit exceeded","metadata":{"headers":{"X-RateLimit-Reset":"`+resetIn(7*time.Hour)+`"}}}}`, nil), jobs.FreeDaily, 0},
		{"the minute's", false, limited(minute, map[string]string{"Retry-After": "40"}), jobs.RateLimited, time.Minute},
		{"no word of which", false, limited(bare, nil), jobs.RateLimited, 0},
		{"a paid route", true, limited(day, nil), jobs.RateLimited, 0},
	} {
		f := &speechFake{speech: c.answer}
		j := voiceJob(free, nil)
		j.EstimateFree, j.EstimateUSD = true, ptr(0)
		if c.paid {
			j = voiceJob(heygenOffer(), nil)
		}
		_, err := serveSpeech(t, f).Submit(context.Background(), j)
		pe := classOf(t, err)
		if pe.Class != c.want || pe.RetryAfter > c.waitMax {
			t.Errorf("%s: class %s, retry after %s; want %s", c.name, pe.Class, pe.RetryAfter, c.want)
		}
		if c.want == jobs.FreeDaily && !strings.Contains(pe.Said(), "Rate limit exceeded") {
			t.Errorf("%s: said %q", c.name, pe.Said())
		}
	}
}

// What framy can tell would fail, or would leave a file no browser plays,
// is refused before anything is paid.
func TestAVoiceFramyCannotKeepIsRefusedBeforeTheRun(t *testing.T) {
	unknownPCM := heygenOffer()
	unknownPCM.Routes[0].Provider = "elsewhere"
	for name, j := range map[string]jobs.Job{
		"mp3 on Gemini":            voiceJob(geminiOffer(), map[string]any{"response_format": "mp3"}),
		"a format framy lacks":     voiceJob(voiceOffer(), map[string]any{"response_format": "opus"}),
		"raw PCM at no known rate": voiceJob(unknownPCM, nil),
		"speed out of range":       voiceJob(voiceOffer(), map[string]any{"speed": 2.0}),
		"a voice not listed":       voiceJob(voiceOffer(), map[string]any{"voice": "Nobody"}),
		"a setting not listed":     voiceJob(voiceOffer(), map[string]any{"pitch": 3}),
		"a reserved field":         voiceJob(voiceOffer(), map[string]any{"output_delivery": "url"}),
		"not a language":           voiceJob(voiceOffer(), map[string]any{"language": "ukrainian please"}),
		"an empty text":            func() jobs.Job { j := voiceJob(voiceOffer(), nil); j.Prompt = "  "; return j }(),
		"a reference sound": func() jobs.Job {
			j := voiceJob(voiceOffer(), nil)
			j.Inputs = []jobs.Input{{ContentType: "audio/wav", URL: "https://r2.example/x.wav"}}
			return j
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			f := &speechFake{}
			_, err := serveSpeech(t, f).Submit(context.Background(), j)
			if pe := classOf(t, err); pe.Class != jobs.Invalid {
				t.Errorf("class %s, want %s", pe.Class, jobs.Invalid)
			}
			if f.speeches != 0 {
				t.Errorf("%d requests went", f.speeches)
			}
		})
	}
}

func TestAPCMSettingIsKeptUncompressed(t *testing.T) {
	call, err := speechRequest(voiceJob(geminiOffer(), map[string]any{"response_format": "pcm"}), time.Now())
	if err != nil || call.format != "wav" {
		t.Errorf("format %q, %v: an uncompressed sound is asked as WAV where the model makes it", call.format, err)
	}
	mai := voiceOffer()
	mai.Routes[0].Provider = "azure"
	call, err = speechRequest(voiceJob(mai, map[string]any{"response_format": "pcm"}), time.Now())
	if err != nil || call.format != "pcm" || call.pcmRate != 24000 {
		t.Errorf("format %q at %d, %v: Azure's PCM is 24 kHz, put in a WAV", call.format, call.pcmRate, err)
	}
}

func TestSpeechErrorsTakeTheirClass(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		body   string
		class  jobs.Class
		key    string
	}{
		{"bad request", 400, `{"error":{"code":400,"message":"Invalid voice"}}`, jobs.Refused, ""},
		{"moderation", 400, `{"error":{"code":400,"message":"flagged","metadata":{"error_type":"content_policy_violation"}}}`, jobs.Moderation, ""},
		{"unknown key", 401, `{"error":{"code":401,"message":"User not found."}}`, jobs.Key, "invalid"},
		{"no credits", 402, `{"error":{"code":402,"message":"Insufficient credits"}}`, jobs.Money, ""},
		{"key limit", 403, `{"error":{"code":403,"message":"Key limit exceeded","metadata":{"limit_source":"openrouter_key_limit"}}}`, jobs.Money, ""},
		{"guardrail", 403, `{"error":{"code":403,"message":"Model not allowed"}}`, jobs.Key, ""},
		{"rate limited", 429, `{"error":{"code":429,"message":"slow down"}}`, jobs.RateLimited, ""},
		{"overloaded", 529, `{"error":{"code":529,"message":"Provider overloaded"}}`, jobs.Unavailable, ""},
		{"no provider", 503, `{"error":{"code":503,"message":"No available provider"}}`, jobs.Unavailable, ""},
		{"edge timeout", 524, `<html>timeout</html>`, jobs.Timeout, ""},
		{"provider failed", 502, `{"error":{"code":502,"message":"Provider returned error"}}`, jobs.ProviderFailed, ""},
		{"server error", 500, `{"error":{"code":500,"message":"Internal"}}`, jobs.ProviderFailed, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &speechFake{speech: reply(c.status, c.body, "Retry-After", "3")}
			_, err := serveSpeech(t, f).Submit(context.Background(), voiceJob(voiceOffer(), map[string]any{"voice": "Rachel"}))
			pe := classOf(t, err)
			if pe.Class != c.class {
				t.Errorf("class %s, want %s (%v)", pe.Class, c.class, err)
			}
			var hinter interface{ KeyStatus() string }
			got := ""
			if errors.As(err, &hinter) {
				got = hinter.KeyStatus()
			}
			if got != c.key {
				t.Errorf("key status %q, want %q", got, c.key)
			}
			if (c.class == jobs.RateLimited || c.class == jobs.Unavailable) && pe.RetryAfter != 3*time.Second {
				t.Errorf("retry after %s, want 3s", pe.RetryAfter)
			}
			if strings.Contains(err.Error(), "sk-or-v1-test") {
				t.Errorf("the key is in the error: %v", err)
			}
			if len(f.asked) != 0 {
				t.Errorf("a refused voice asked for its generation")
			}
		})
	}
}

func TestAnErrorAfterTheVoiceWasTakenEndsTheRunWithItsCost(t *testing.T) {
	f := &speechFake{
		speech: func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Generation-Id", genID)
			_, _ = io.WriteString(w, `{"error":{"code":400,"message":"flagged","metadata":{"error_type":"content_policy_violation"}}}`)
		},
		generation: []func(http.ResponseWriter){record(`"total_cost":0.0004`)},
	}
	sub, err := serveSpeech(t, f).Submit(context.Background(), voiceJob(voiceOffer(), map[string]any{"voice": "Rachel"}))
	if err != nil {
		t.Fatal(err)
	}
	if out := sub.Outcome; out == nil || out.Err == nil || out.Err.Class != jobs.Moderation || len(out.Results) != 0 {
		t.Fatalf("outcome %+v", out)
	}
	if c := sub.Outcome.CostUSD; c == nil || *c != 0.0004 {
		t.Errorf("cost %v, want what the record says", c)
	}
}

func TestAVoiceLargerThanTheLimitIsNotKept(t *testing.T) {
	f := &speechFake{speech: sound("audio/mpeg", bytes.Repeat([]byte{0xff}, 2048)), generation: []func(http.ResponseWriter){record(`"total_cost":0.5`)}}
	p := serveSpeech(t, f)
	p.cfg.MaxSpeech = 1024
	sub, err := p.Submit(context.Background(), voiceJob(voiceOffer(), map[string]any{"voice": "Rachel"}))
	if err != nil {
		t.Fatal(err)
	}
	if out := sub.Outcome; out == nil || out.Err == nil || out.Err.Class != jobs.ProviderFailed || out.CostUSD == nil || *out.CostUSD != 0.5 {
		t.Fatalf("outcome %+v: a paid voice too large to keep fails, with its cost", out)
	}
}

func TestAnEmptyVoiceFails(t *testing.T) {
	f := &speechFake{speech: sound("audio/mpeg", nil), generation: []func(http.ResponseWriter){record(`"total_cost":0.001`)}}
	sub, err := serveSpeech(t, f).Submit(context.Background(), voiceJob(voiceOffer(), map[string]any{"voice": "Rachel"}))
	if err != nil || sub.Outcome == nil || sub.Outcome.Err == nil || sub.Outcome.Err.Class != jobs.ProviderFailed {
		t.Fatalf("submission %+v, %v", sub, err)
	}
}

func TestAnUnreachedSpeechAPIIsUnavailable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + ln.Addr().String() + "/api/v1"
	ln.Close()
	p := New(Config{Base: base, Key: func(context.Context, jobs.Job) (string, error) { return "sk-or-v1-test", nil }})
	_, err = p.Submit(context.Background(), voiceJob(voiceOffer(), map[string]any{"voice": "Rachel"}))
	if pe := classOf(t, err); pe.Class != jobs.Unavailable {
		t.Errorf("class %s: nothing was sent, so it may go again", pe.Class)
	}
}

func TestAVoiceNotKeptIsNotFetchedAgain(t *testing.T) {
	j := voiceJob(voiceOffer(), nil)
	j.ProviderJobID = genID
	_, err := New(Config{}).Poll(context.Background(), j)
	if pe := classOf(t, err); pe.Class != jobs.Storage {
		t.Errorf("class %s: OpenRouter keeps no voice to fetch, so the run ends as made and not kept", pe.Class)
	}
}

// Every voice model of the catalog, as the sync and the overlay make it,
// builds a request framy can keep the answer of: MP3 or WAV, or raw PCM at
// a known rate.
func TestEveryCatalogVoiceBuildsARequest(t *testing.T) {
	snap, _ := catalogtest.Built(t)
	n := 0
	for _, m := range snap.Models {
		if m.Kind != catalog.Speech {
			continue
		}
		for _, of := range m.Offers {
			if of.Provider != catalog.OpenRouter {
				continue
			}
			n++
			settings := map[string]any{}
			if p, ok := of.Params["voice"]; ok && p.Type == catalog.Enum && len(p.Values) > 0 {
				settings["voice"] = p.Values[0]
			}
			if sp := m.Traits.Speaking; sp != nil && sp.LanguageFrom == catalog.LanguageSetting {
				settings["language"] = "en"
			}
			j := voiceJob(of, settings)
			call, err := speechRequest(j, catalogtest.When)
			if err != nil {
				t.Errorf("%s: %v", of.ID, err)
				continue
			}
			switch call.format {
			case "mp3":
			case "wav", "pcm":
				if call.pcmRate == 0 {
					t.Errorf("%s: raw PCM at no known rate", of.ID)
				}
			default:
				t.Errorf("%s: format %q", of.ID, call.format)
			}
			if strings.HasPrefix(of.ProviderModelID, "google/") && call.format != "wav" {
				t.Errorf("%s: Gemini gets %s, want wav", of.ID, call.format)
			}
			if _, ok := settings["language"]; ok {
				opts, _ := call.body["provider"].(map[string]any)["options"].(map[string]map[string]any)
				if len(opts) == 0 {
					t.Errorf("%s takes the language by a setting, and the request names none", of.ID)
				}
			}
		}
	}
	if n < 30 {
		t.Errorf("%d voice offers, want the fixture's thirty-odd", n)
	}
}

// hangingSpeech is OpenRouter answering a voice with its headers and the
// first bytes, then nothing until the request is given up, and answering
// GET /generation meanwhile.
func hangingSpeech(t *testing.T, cost string) (*Provider, *atomic.Int32, chan struct{}) {
	t.Helper()
	var asked atomic.Int32
	began := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/audio/speech":
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Header().Set("X-Generation-Id", genID)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(mp3)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/api/v1/generation":
			asked.Add(1)
			record(`"total_cost":` + cost)(w)
		}
	}))
	t.Cleanup(srv.Close)
	client := srv.Client()
	client.Transport = headersCame{next: client.Transport, came: began}
	p := New(Config{
		Base: srv.URL + "/api/v1", HTTP: client, CostWait: 2 * time.Second,
		Key: func(context.Context, jobs.Job) (string, error) { return "sk-or-v1-test", nil },
	})
	p.cfg.costPauses = []time.Duration{time.Millisecond}
	return p, &asked, began
}

// headersCame closes came once the headers of a voice's answer came.
type headersCame struct {
	next http.RoundTripper
	came chan struct{}
}

func (h headersCame) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := h.next.RoundTrip(r)
	if err == nil && strings.HasSuffix(r.URL.Path, "/audio/speech") {
		close(h.came)
	}
	return resp, err
}

// A voice whose sound breaks off on the call's deadline after the answer
// began was likely paid: the run ends as a timeout with its generation's
// id, and its cost is still read.
func TestAVoiceCutShortByTheDeadlineKeepsItsIDAndCost(t *testing.T) {
	p, asked, _ := hangingSpeech(t, "0.03")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	sub, err := p.Submit(ctx, voiceJob(voiceOffer(), map[string]any{"voice": "Rachel"}))
	if err != nil {
		t.Fatalf("err %v: a voice cut short after its answer began ends with its id, not as an error", err)
	}
	if sub.ProviderJobID != genID {
		t.Errorf("provider id %q, want %q", sub.ProviderJobID, genID)
	}
	out := sub.Outcome
	if out == nil || out.Err == nil || out.Err.Class != jobs.Timeout || len(out.Results) != 0 {
		t.Fatalf("outcome %+v, want a timeout", out)
	}
	if out.CostUSD == nil || *out.CostUSD != 0.03 || asked.Load() != 1 {
		t.Errorf("cost %v, asked %d times: the charge is read after the deadline", out.CostUSD, asked.Load())
	}
}

// A stop that cuts a voice after its answer began ends it as interrupted,
// with its id, and still reads its cost, within stopCostWait.
func TestAVoiceCutShortByAStopKeepsItsIDAndCost(t *testing.T) {
	p, asked, began := hangingSpeech(t, "0.02")
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-began
		cancel()
	}()
	start := time.Now()
	sub, err := p.Submit(ctx, voiceJob(voiceOffer(), map[string]any{"voice": "Rachel"}))
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > stopCostWait {
		t.Errorf("took %s, more than a stop leaves", took)
	}
	out := sub.Outcome
	if sub.ProviderJobID != genID || out == nil || out.Err == nil || out.Err.Class != jobs.Interrupted {
		t.Fatalf("provider id %q, outcome %+v: want interrupted with its id", sub.ProviderJobID, out)
	}
	if out.CostUSD == nil || *out.CostUSD != 0.02 || asked.Load() != 1 {
		t.Errorf("cost %v, asked %d times", out.CostUSD, asked.Load())
	}
}

// A stop during the ask for the charge leaves it stopCostWait, not the
// whole CostWait.
func TestAStopShortensTheAskForTheCost(t *testing.T) {
	p := New(Config{CostWait: time.Minute})
	p.cfg.stopCostWait = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	ask, done := p.costContext(ctx)
	defer done()
	cancel()
	select {
	case <-ask.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the ask outlived the stop")
	}

	deadline, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	<-deadline.Done()
	ask, done = p.costContext(deadline)
	defer done()
	if d, ok := ask.Deadline(); !ok || time.Until(d) < 50*time.Second {
		t.Errorf("deadline in %s: a call past its deadline still gets CostWait to ask", time.Until(d))
	}
}

// The request of a voice ends CostWait before the call: the ask for its
// charge never shares the request's deadline.
func TestTheRequestLeavesTheCallTimeForTheCost(t *testing.T) {
	p := New(Config{CostWait: 20 * time.Second})
	ctx, cancel := context.WithTimeout(context.Background(), 620*time.Second)
	defer cancel()
	post, done := p.postContext(ctx)
	defer done()
	d, _ := ctx.Deadline()
	pd, ok := post.Deadline()
	if !ok || d.Sub(pd) != 20*time.Second {
		t.Errorf("the request ends %s before the call, want 20s", d.Sub(pd))
	}
	short, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	post, done = p.postContext(short)
	defer done()
	if sd, _ := short.Deadline(); func() bool { pd, _ := post.Deadline(); return !pd.Equal(sd) }() {
		t.Errorf("a call too short to share is cut")
	}
}

// Each upstream gets the language in the form it takes: ElevenLabs, HeyGen
// and AssemblyAI a language without its region, xAI and Speechify the whole
// tag.
func TestTheLanguageTakesEachUpstreamsForm(t *testing.T) {
	for _, c := range []struct {
		upstream, field string
		want            map[string]string
	}{
		{"elevenlabs", "language_code", map[string]string{"pt-BR": "pt", "en-US": "en"}},
		{"heygen", "language", map[string]string{"pt-BR": "pt", "en-US": "en"}},
		{"assemblyai/eu-north-1", "language", map[string]string{"pt-BR": "pt", "en-US": "en"}},
		{"xai", "language", map[string]string{"pt-BR": "pt-BR", "en-US": "en-US"}},
		{"speechify", "language", map[string]string{"pt-BR": "pt-BR", "en-US": "en-US"}},
	} {
		for tag, want := range c.want {
			of := voiceOffer()
			of.Routes[0].Provider = c.upstream
			call, err := speechRequest(voiceJob(of, map[string]any{"language": tag}), time.Now())
			if err != nil {
				t.Fatalf("%s %s: %v", c.upstream, tag, err)
			}
			opts := call.body["provider"].(map[string]any)["options"].(map[string]map[string]any)
			if got := opts[upstreamOf(c.upstream)][c.field]; got != want {
				t.Errorf("%s gets %v for %s, want %s", c.upstream, got, tag, want)
			}
		}
	}
}

// A voice shown free on a person's key whose free variant is gone is
// refused before it is paid; one whose price framy could not tell goes.
func TestAVoiceShownFreeOnAKeyIsNotPaidWhenItsVariantLeft(t *testing.T) {
	j := voiceJob(heygenOffer(), map[string]any{"voice": "nadine"})
	j.EstimateUSD, j.EstimateFree = ptr(0), true
	f := &speechFake{speech: sound("audio/pcm", []byte{0, 0}), generation: []func(http.ResponseWriter){record(`"total_cost":0.001`)}}
	p := serveSpeech(t, f)
	_, err := p.Submit(context.Background(), j)
	if pe := classOf(t, err); pe.Class != jobs.Invalid || f.speeches != 0 {
		t.Errorf("class %s, %d requests: a run shown free goes to no paid route", pe.Class, f.speeches)
	}
	j.EstimateFree = false
	if _, err := p.Submit(context.Background(), j); err != nil || f.speeches != 1 {
		t.Errorf("%v, %d requests: a run of a price not told, on a key, goes", err, f.speeches)
	}
}

// A BYOK record whose upstream bill is not written yet is asked again: the
// fee alone would be a cost too low.
func TestABYOKRecordWithoutTheUpstreamBillIsAskedAgain(t *testing.T) {
	f := &speechFake{
		speech: sound("audio/mpeg", mp3),
		generation: []func(http.ResponseWriter){
			record(`"total_cost":0.0001,"is_byok":true,"upstream_inference_cost":null`),
			record(`"total_cost":0.0001,"is_byok":true,"upstream_inference_cost":0.002`),
		},
	}
	sub, err := serveSpeech(t, f).Submit(context.Background(), voiceJob(voiceOffer(), map[string]any{"voice": "Adam"}))
	if err != nil {
		t.Fatal(err)
	}
	if c := sub.Outcome.CostUSD; c == nil || *c != 0.0021 || len(f.asked) != 2 {
		t.Errorf("cost %v after %d asks, want 0.0021 after 2", c, len(f.asked))
	}
}

// A charge never read is logged, with the job, the generation and the last
// status and no key, and counted.
func TestACostNeverReadIsLoggedAndCounted(t *testing.T) {
	f := &speechFake{speech: sound("audio/mpeg", mp3), generation: []func(http.ResponseWriter){notYet}}
	p := serveSpeech(t, f)
	var logged bytes.Buffer
	p.cfg.Log = slog.New(slog.NewTextHandler(&logged, nil))
	p.cfg.CostWait = 50 * time.Millisecond
	before := missing(t)
	if _, err := p.Submit(context.Background(), voiceJob(voiceOffer(), map[string]any{"voice": "Rachel"})); err != nil {
		t.Fatal(err)
	}
	line := logged.String()
	for _, want := range []string{"level=WARN", "job=11", "generation=" + genID, "status=404"} {
		if !strings.Contains(line, want) {
			t.Errorf("log %q lacks %q", line, want)
		}
	}
	if strings.Contains(line, "sk-or-v1-test") {
		t.Errorf("the key is in the log: %q", line)
	}
	if got := missing(t); got != before+1 {
		t.Errorf("framy_speech_cost_missing_total %d, want %d", got, before+1)
	}
}

func missing(t *testing.T) int {
	t.Helper()
	var sb strings.Builder
	metrics.Write(&sb)
	for _, line := range strings.Split(sb.String(), "\n") {
		if v, ok := strings.CutPrefix(line, "framy_speech_cost_missing_total "); ok {
			n, err := strconv.Atoi(v)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	t.Fatal("no framy_speech_cost_missing_total")
	return 0
}

// A WAV that comes without its header is raw PCM: framy puts it in a WAV at
// the upstream's rate, so it plays.
func TestAWAVWithoutItsHeaderIsWrapped(t *testing.T) {
	pcm := []byte{1, 0, 2, 0, 3, 0}
	f := &speechFake{speech: sound("audio/wav", pcm), generation: []func(http.ResponseWriter){record(`"total_cost":0.0003`)}}
	sub, err := serveSpeech(t, f).Submit(context.Background(), voiceJob(geminiOffer(), map[string]any{"voice": "Kore"}))
	if err != nil {
		t.Fatal(err)
	}
	r := sub.Outcome.Results[0]
	if r.ContentType != "audio/wav" || string(r.Data[:4]) != "RIFF" || !bytes.Equal(r.Data[44:], pcm) {
		t.Fatalf("result %q % x", r.ContentType, r.Data[:min(16, len(r.Data))])
	}
	if rate := binary.LittleEndian.Uint32(r.Data[24:]); rate != 24000 {
		t.Errorf("rate %d, want Gemini's 24 kHz", rate)
	}
}

// The voice that could not be kept says why, as the queue wrote it on the
// job.
func TestAVoiceNotKeptSaysWhy(t *testing.T) {
	j := voiceJob(voiceOffer(), nil)
	j.ProviderJobID, j.Error = genID, "put results/11/0.mp3: 503 SlowDown from <link>"
	_, err := New(Config{}).Poll(context.Background(), j)
	if pe := classOf(t, err); pe.Class != jobs.Storage || !strings.Contains(pe.Error(), "503 SlowDown") {
		t.Errorf("error %v: the storage's error is kept", err)
	}
}
