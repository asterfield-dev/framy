// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

const (
	ttsModel   = "google/gemini-3.8-flash-tts"
	fishModel  = "fishaudio/s2-pro"
	cloneModel = "heygen/heygen-voice-1"

	consentVersion = "voice-consent-test"
	consentText    = "This voice is mine, or I may use it."
)

// voiceFake is the fake with two voice models and their samples: the bucket
// is a server of its own, as R2 is.
type voiceFake struct {
	*harness
	bucket *httptest.Server
	// asks are the sample routes asked, tokens the ones that came with an
	// Authorization header, which none may.
	asks, tokens []string
	samples      map[string][]agentapi.VoiceSample
	known        map[string][]agentapi.KnownVoice
	down         bool
}

const sampleSound = "ID3 a voice says hello"

func newVoiceFake(t *testing.T) *voiceFake {
	h := newHarness(t)
	v := &voiceFake{harness: h}
	v.bucket = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the bucket got the token")
		}
		_, _ = w.Write([]byte(sampleSound))
	}))
	t.Cleanup(v.bucket.Close)
	size := int64(len(sampleSound))
	v.samples = map[string][]agentapi.VoiceSample{
		ttsModel: {{Voice: "Kore", ContentType: "audio/wav", SizeBytes: size, Origin: "synthesized"},
			{Voice: "Gone", ContentType: "audio/wav", SizeBytes: size, Origin: "synced"}},
		fishModel: {{Voice: "fish:ab/12", ContentType: "audio/mpeg", SizeBytes: size, Origin: "synced", Name: "Narrator", Group: "official", Language: "en"}},
	}
	v.known = map[string][]agentapi.KnownVoice{
		ttsModel:  {{Voice: "Puck", VoiceFacts: agentapi.VoiceFacts{Gender: "male", Tones: []string{"bright"}}}, {Voice: "Gone", Name: "Gone"}},
		fishModel: {{Voice: "fish:ab/12", Name: "Not this", Language: "en-GB", VoiceFacts: agentapi.VoiceFacts{Gender: "female", Tones: []string{"warm", "deep"}, Uses: []string{"narration"}}}},
	}
	// The harness's fake serves everything else; the sample routes go
	// through a handler of this test in front of it.
	inner := h.f.srv.Config.Handler
	h.f.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, agentapi.PathVoiceSamples) {
			inner.ServeHTTP(w, r)
			return
		}
		h.f.mu.Lock()
		defer h.f.mu.Unlock()
		v.asks = append(v.asks, r.URL.Path)
		if r.Header.Get("Authorization") != "" {
			v.tokens = append(v.tokens, r.URL.Path)
		}
		if v.down {
			reply(w, http.StatusInternalServerError, agentapi.Error{Code: "internal", Message: "something went wrong; try again"})
			return
		}
		q := r.URL.Query()
		list := v.samples[q.Get("model")]
		if r.URL.Path == agentapi.PathVoiceSamples {
			reply(w, http.StatusOK, agentapi.VoiceSamples{Model: q.Get("model"), Samples: list, Voices: v.known[q.Get("model")]})
			return
		}
		for i, s := range list {
			if s.Voice == q.Get("voice") {
				w.Header().Set("Location", v.bucket.URL+"/samples/"+strconv.Itoa(i)+"?X-Amz-Signature=secret")
				w.WriteHeader(http.StatusFound)
				return
			}
		}
		reply(w, http.StatusNotFound, agentapi.Error{Code: agentapi.ErrNotFound, Message: "no sample of this voice"})
	})

	h.f.cat.fields.Fields = append(h.f.cat.fields.Fields,
		agentapi.FieldDef{Name: "voice", Flag: "--voice", Kinds: []string{"speech"}, Type: "text", Meaning: "Whose voice reads."},
		agentapi.FieldDef{Name: "language", Flag: "--language", Kinds: []string{"speech"}, Type: "text", Meaning: "The language."},
		agentapi.FieldDef{Name: "speed", Flag: "--speed", Kinds: []string{"speech"}, Type: "range", Unit: "times", Meaning: "The pace."},
		agentapi.FieldDef{Name: "direction", Flag: "--direction", Kinds: []string{"speech"}, Type: "text", Meaning: "How to read."},
		agentapi.FieldDef{Name: "second_voice", Flag: "--second-voice", Kinds: []string{"speech"}, Type: "text", Meaning: "A second speaker."},
	)
	h.f.cat.add(&agentapi.Card{
		ModelInfo: agentapi.ModelInfo{ID: ttsModel, ShortID: "gemini-3.8-flash-tts", Kind: "speech", Name: "Gemini 3.8 Flash TTS", Maker: "Google",
			Price: &agentapi.Estimate{Kind: agentapi.EstimateAbout, USD: 0.012, MaxUSD: 0.012, Shown: 0.012, Label: "about $0.012"}, CardVersion: "tts-1"},
		Pay:      []agentapi.PaySource{{Source: "openrouter", Offer: "openrouter:" + ttsModel, Connected: true, Last4: "x7Qk", Status: "valid"}},
		Speaking: &agentapi.CardSpeaking{MaxChars: 10000, Languages: []string{"en", "ru"}, LanguageFrom: "text"},
		Fields: []agentapi.CardField{
			{Name: "voice", Type: "enum", Values: []any{"Kore", "Puck"}, Required: true},
			{Name: "second_voice", Type: "enum", Values: []any{"Kore", "Puck"}, DefaultFrom: "provider"},
			{Name: "direction", Type: "text", DefaultFrom: "provider"},
		},
		Example: `framy speech "The red fox is back." --model gemini-3.8-flash-tts --voice Kore`,
	}, true)
	h.f.cat.add(&agentapi.Card{
		ModelInfo: agentapi.ModelInfo{ID: fishModel, ShortID: "s2-pro", Kind: "speech", Name: "S2 Pro", Maker: "Fish Audio",
			Price: &agentapi.Estimate{Kind: agentapi.EstimateAbout, USD: 0.015, MaxUSD: 0.015, Shown: 0.015, Label: "about $0.015"}, CardVersion: "fish-1"},
		Pay:      []agentapi.PaySource{{Source: "openrouter", Offer: "openrouter:" + fishModel, Connected: true, Last4: "x7Qk", Status: "valid"}},
		Speaking: &agentapi.CardSpeaking{MaxChars: 10000, LibraryVoices: true},
		Fields:   []agentapi.CardField{{Name: "voice", Type: "text", Required: true}},
		Example:  `framy speech "Hello." --model s2-pro --voice <voice>`,
	}, true)
	h.f.cat.add(&agentapi.Card{
		ModelInfo: agentapi.ModelInfo{ID: cloneModel, ShortID: "heygen-voice-1", Kind: "speech", Name: "HeyGen Voice 1", Maker: "HeyGen",
			Price: &agentapi.Estimate{Kind: agentapi.EstimateExact, USD: 0.015, MaxUSD: 0.015, Shown: 0.015, Label: "$0.015"}, CardVersion: "hey-1"},
		Pay:      []agentapi.PaySource{{Source: "openrouter", Offer: "openrouter:" + cloneModel, Connected: true, Last4: "x7Qk", Status: "valid"}},
		Speaking: &agentapi.CardSpeaking{MaxChars: 10000},
		Fields:   []agentapi.CardField{{Name: "voice", Type: "enum", Values: []any{"bram"}, Required: true}},
		Inputs:   []agentapi.CardInput{{Role: agentapi.RoleRef, Media: "audio", Max: 1}},
		Example:  `framy speech "Hello." --model heygen-voice-1 --voice bram`,
	}, true)
	return v
}

func TestAVoiceRunStatesThePriceAndSavesTheSound(t *testing.T) {
	v := newVoiceFake(t)
	v.signIn()
	out := t.TempDir()
	args := []string{"speech", "The red fox is back.", "--model", "gemini-3.8-flash-tts", "--voice", "Kore", "--direction", "slowly", "--out", out}

	// The first run of a model stops at the gate with its card, after the
	// quote.
	e := v.run(args...).failed(t, agentapi.ExitInspect, agentapi.ErrInspectFirst)
	if card, _ := e["card"].(map[string]any); card["id"] != ttsModel {
		t.Errorf("card %v", e["card"])
	}
	if _, _, _, starts := v.counts(); starts != 0 || len(v.f.cat.quotes) != 1 {
		t.Fatalf("%d runs and %d quotes before the gate", starts, len(v.f.cat.quotes))
	}

	v.term = true
	r := v.run(args...)
	if r.code != 0 {
		t.Fatalf("exit %d: %s %s", r.code, r.stdout, r.stderr)
	}
	quoted := strings.Index(r.stdout, "starting the run, about $0.012, paid by openrouter, key ...x7Qk")
	if saved := strings.Index(r.stdout, "saved "); quoted < 0 || saved < quoted {
		t.Errorf("the price does not come before the file:\n%s", r.stdout)
	}
	if strings.Contains(r.stdout+r.stderr, "sheet") {
		t.Errorf("a sound has no sheet:\n%s\n%s", r.stdout, r.stderr)
	}
	req := v.lastStart(t)
	if req.Kind != agentapi.KindSpeech || req.Prompt != "The red fox is back." || req.Fields["voice"] != "Kore" || req.Fields["direction"] != "slowly" || req.Deliver || req.Shown == nil {
		t.Errorf("request %+v", req)
	}
	file := filepath.Join(out, "813-1.mp3")
	if _, err := os.Stat(file); err != nil {
		t.Errorf("the sound: %v (%s)", err, r.stdout)
	}

	// framy wait and framy get have it again, and ask for no sheet.
	v.term = false
	for _, cmd := range []string{"wait", "get"} {
		w := v.run(cmd, "813", "--out", out)
		if w.code != 0 || strings.Contains(w.stdout, "sheet") || !strings.Contains(w.stdout, "813-1.mp3") {
			t.Errorf("framy %s: exit %d %s", cmd, w.code, w.stdout)
		}
	}
	// framy again makes the same request.
	var again agentapi.RunResult
	v.run("again", "813", "--no-wait").data(t, &again)
	if req := v.lastStart(t); req.Kind != agentapi.KindSpeech || req.Fields["voice"] != "Kore" || req.Prompt != "The red fox is back." {
		t.Errorf("again sent %+v", req)
	}
}

func TestAVoiceRunReadsItsText(t *testing.T) {
	v := newVoiceFake(t)
	v.signIn()
	v.inspect("gemini-3.8-flash-tts")

	// From stdin, and from a file, with every field of a voice.
	v.stdin = "Read me.\nAnd me.\n"
	var dry agentapi.DryRun
	v.run("speech", "--prompt-file", "-", "--model", "gemini-3.8-flash-tts", "--voice", "Kore", "--second-voice", "Puck", "--dry-run").data(t, &dry)
	q := v.lastQuote(t)
	if q.Prompt != "Read me.\nAnd me." || q.Kind != agentapi.KindSpeech || q.Fields["second_voice"] != "Puck" || dry.Plan.Estimate.Label != "about $0.012" {
		t.Errorf("quote %+v, plan %+v", q, dry.Plan)
	}
	file := filepath.Join(t.TempDir(), "text.txt")
	if err := os.WriteFile(file, []byte("From a file."), 0o644); err != nil {
		t.Fatal(err)
	}
	var quote agentapi.Quote
	v.run("quote", "--prompt-file", file, "--model", "s2-pro", "--voice", "abc", "--language", "ru", "--speed", "1.2", "--kind", "speech").failed(t, agentapi.ExitRefused, agentapi.ErrUnsupportedField)
	v.run("quote", "--prompt-file", file, "--model", "s2-pro", "--voice", "abc", "--kind", "speech").data(t, &quote)
	if q := v.lastQuote(t); q.Prompt != "From a file." || q.Fields["voice"] != "abc" {
		t.Errorf("quote %+v", q)
	}

	// No text, and the flags a sound has no use for.
	for _, args := range [][]string{
		{"speech", "--model", "gemini-3.8-flash-tts", "--voice", "Kore"},
		{"speech", "  ", "--model", "gemini-3.8-flash-tts", "--voice", "Kore"},
		{"speech", "hi", "--model", "gemini-3.8-flash-tts", "--voice", "Kore", "--deliver"},
		{"speech", "hi", "--model", "gemini-3.8-flash-tts", "--voice", "Kore", "--sheet", "none"},
	} {
		v.run(args...).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	}
	if _, _, _, starts := v.counts(); starts != 0 {
		t.Errorf("%d runs started", starts)
	}
}

func TestVoicesListsAndFetchesASample(t *testing.T) {
	v := newVoiceFake(t)
	v.signIn()

	var list agentapi.ModelVoices
	v.run("voices", "gemini-3.8-flash-tts").data(t, &list)
	if list.Model != ttsModel || list.AnyID || len(list.Voices) != 2 || !list.Voices[0].Sample || list.Voices[1].Sample || list.Voices[1].Voice != "Puck" || list.Speaking == nil {
		t.Errorf("voices %+v", list)
	}
	var fish agentapi.ModelVoices
	v.run("voices", "s2-pro").data(t, &fish)
	want := agentapi.ModelVoice{Voice: "fish:ab/12", Name: "Narrator", Group: "official", Language: "en-GB", Sample: true,
		VoiceFacts: agentapi.VoiceFacts{Gender: "female", Tones: []string{"warm", "deep"}, Uses: []string{"narration"}}}
	// A library's voices are the only ones the model takes.
	if fish.AnyID || len(fish.Voices) != 1 || !reflect.DeepEqual(fish.Voices[0], want) {
		t.Errorf("fish voices %+v", fish)
	}
	var found agentapi.ModelVoices
	v.run("voices", "gemini-3.8-flash-tts", "--search", "PUC").data(t, &found)
	if len(found.Voices) != 1 || found.Voices[0].Voice != "Puck" {
		t.Errorf("search %+v", found.Voices)
	}
	v.run("voices", "s2-pro", "--search", "narr").data(t, &found)
	if len(found.Voices) != 1 {
		t.Errorf("search by name %+v", found.Voices)
	}
	// What a voice is like is searched by, every word of it, and a man's is not in "female".
	for _, c := range []struct {
		model, text string
		want        int
	}{{"s2-pro", "warm FEMALE narration", 1}, {"s2-pro", "male", 0}, {"s2-pro", "warm angry", 0}, {"gemini-3.8-flash-tts", "male bright", 1}} {
		v.run("voices", c.model, "--search", c.text).data(t, &found)
		if len(found.Voices) != c.want {
			t.Errorf("search %q: %+v", c.text, found.Voices)
		}
	}
	v.term = true
	if r := v.run("voices", "s2-pro"); r.code != 0 || !strings.Contains(r.stdout, "Narrator") || !strings.Contains(r.stdout, "official") || !strings.Contains(r.stdout, "warm, deep") {
		t.Errorf("text: %s", r.stdout)
	}
	if r := v.run("model", "gemini-3.8-flash-tts"); !strings.Contains(r.stdout, "a run reads at most 10000 characters") || !strings.Contains(r.stdout, "required") {
		t.Errorf("card:\n%s", r.stdout)
	}
	v.term = false

	// A sample into a file named, and into the folder of --out.
	file := filepath.Join(t.TempDir(), "new", "kore.wav")
	var got agentapi.SampleResult
	v.run("voices", "gemini-3.8-flash-tts", "--sample", "Kore", "-o", file).data(t, &got)
	if b, err := os.ReadFile(file); err != nil || string(b) != sampleSound || got.Path != file || got.Bytes != int64(len(sampleSound)) || got.ContentType != "audio/wav" {
		t.Errorf("sample %+v: %q %v", got, b, err)
	}
	dir := t.TempDir()
	v.run("voices", "s2-pro", "--sample", "fish:ab/12", "--out", dir).data(t, &got)
	if got.Path != filepath.Join(dir, "s2-pro-fish-ab-12.mp3") {
		t.Errorf("path %s", got.Path)
	}
	if b, err := os.ReadFile(got.Path); err != nil || string(b) != sampleSound {
		t.Errorf("sample: %q %v", b, err)
	}

	v.run("voices", "gemini-3.8-flash-tts", "--sample", "Puck", "--out", dir).failed(t, agentapi.ExitUsage, agentapi.ErrNotFound)
	for _, args := range [][]string{
		{"voices", "wan-3.0"},
		{"voices", "s2-pro", "-o", "x.mp3"},
		{"voices", "s2-pro", "--sample", ""},
		{"voices", "s2-pro", "--sample", "a", "-o", dir},
		{"voices", "s2-pro", "--sample", "a", "-o", "x", "--out", dir},
	} {
		v.run(args...).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	}

	// Without the samples the card's voices are still listed; a sample is
	// then the server's error.
	v.down = true
	v.run("voices", "gemini-3.8-flash-tts").data(t, &list)
	if len(list.Voices) != 2 || list.SamplesError == "" || list.Voices[0].Sample {
		t.Errorf("voices %+v", list)
	}
	if r := v.run("voices", "gemini-3.8-flash-tts", "--sample", "Kore", "--out", dir); r.code == 0 {
		t.Errorf("a sample from a server that is down: %s", r.stdout)
	}

	v.f.mu.Lock()
	defer v.f.mu.Unlock()
	if len(v.asks) == 0 || len(v.tokens) != 0 {
		t.Errorf("asks %v, with a token %v", v.asks, v.tokens)
	}
}

func TestVoicesNeedsNoSignIn(t *testing.T) {
	v := newVoiceFake(t)
	var list agentapi.ModelVoices
	v.run("voices", "gemini-3.8-flash-tts").data(t, &list)
	if len(list.Voices) != 2 {
		t.Errorf("voices %+v", list)
	}
}

// A voice cloned from a local file: the price and the wording come first,
// nothing goes up without the person's word, and the run carries it.
func TestACloneNeedsTheWordBeforeAnythingGoesUp(t *testing.T) {
	v := newVoiceFake(t)
	v.signIn()
	v.inspect("heygen-voice-1")
	dir := t.TempDir()
	wav := filepath.Join(dir, "me.wav")
	if err := os.WriteFile(wav, tinyWAV(), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"speech", "The red fox is back.", "--model", "heygen-voice-1", "--clone", wav, "--out", dir}
	asked := func() int {
		v.f.mu.Lock()
		defer v.f.mu.Unlock()
		return len(v.f.runs.clipAsks)
	}

	var dry agentapi.DryRun
	v.run(append(args, "--dry-run")...).data(t, &dry)
	if c := dry.Plan.Consent; c == nil || c.ConsentVersion != consentVersion || dry.Plan.Estimate.Label != "$0.015" {
		t.Fatalf("plan %+v", dry.Plan)
	}
	q := v.lastQuote(t)
	if len(q.Inputs) != 1 || q.Inputs[0].Role != agentapi.RoleRef || q.Inputs[0].Meta == nil || !strings.HasPrefix(q.Inputs[0].Meta.ContentType, "audio/") || q.VoiceConsent != "" {
		t.Errorf("quote %+v", q)
	}

	// Without the word, and with the word for another wording.
	for _, extra := range [][]string{nil, {"--voice-consent", "voice-consent-old"}} {
		e := v.run(append(args, extra...)...).failed(t, agentapi.ExitPerson, agentapi.ErrVoiceConsent)
		if msg, _ := e["message"].(string); !strings.Contains(msg, consentText) || !strings.Contains(msg, consentVersion) {
			t.Errorf("message %q", msg)
		}
		if hint, _ := e["hint"].(string); hint != "" {
			t.Errorf("a hint that confirms for the person: %q", hint)
		}
	}
	if _, _, _, starts := v.counts(); starts != 0 || asked() != 0 {
		t.Fatalf("%d runs and %d uploads without the word", starts, asked())
	}

	if r := v.run(append(args, "--voice-consent", consentVersion, "--no-wait")...); r.code != 0 {
		t.Fatalf("exit %d: %s %s", r.code, r.stdout, r.stderr)
	}
	req := v.lastStart(t)
	if req.VoiceConsent != consentVersion || len(req.Inputs) != 1 || req.Inputs[0].Role != agentapi.RoleRef || req.Inputs[0].File == 0 || req.Fields["voice"] != nil || asked() != 1 {
		t.Errorf("request %+v, %d uploads", req, asked())
	}

	// A run made again asks for the word again.
	v.run("again", "813", "--no-wait").failed(t, agentapi.ExitPerson, agentapi.ErrVoiceConsent)
	if r := v.run("again", "813", "--no-wait", "--voice-consent", consentVersion); r.code != 0 {
		t.Fatalf("again: exit %d: %s %s", r.code, r.stdout, r.stderr)
	}
	if req := v.lastStart(t); req.VoiceConsent != consentVersion || len(req.Inputs) != 1 {
		t.Errorf("again sent %+v", req)
	}

	// A voice is cloned from a sound only.
	png := filepath.Join(dir, "me.png")
	if err := os.WriteFile(png, []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := v.run("speech", "hi", "--model", "heygen-voice-1", "--clone", png).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if e["field"] != "clone" {
		t.Errorf("%v", e)
	}
}

func TestAVoiceToolRunsWithSourceAndNoPrompt(t *testing.T) {
	v := newVoiceFake(t)
	v.signIn()
	v.f.cat.fields.Fields = append(v.f.cat.fields.Fields,
		agentapi.FieldDef{Name: agentapi.FieldStability, Flag: "--stability", Kinds: []string{"speech"}, Type: "range", Meaning: "Voice consistency."},
		agentapi.FieldDef{Name: agentapi.FieldRemoveNoise, Flag: "--remove-noise", Kinds: []string{"speech"}, Type: "boolean", Meaning: "Remove background noise."},
	)
	const vcModel = "elevenlabs/voice-changer"
	v.f.cat.add(&agentapi.Card{
		ModelInfo: agentapi.ModelInfo{ID: vcModel, ShortID: "voice-changer", Kind: "speech", Name: "Voice Changer", Maker: "ElevenLabs",
			Price: &agentapi.Estimate{Kind: agentapi.EstimateExact, USD: 0.01, MaxUSD: 0.01, Shown: 0.01, Label: "$0.01"}, CardVersion: "vc-1"},
		Pay:      []agentapi.PaySource{{Source: agentapi.PayElevenLabs, Offer: "elevenlabs:eleven_multilingual_sts_v2", Connected: true, Last4: "el99", Status: "valid"}},
		Speaking: &agentapi.CardSpeaking{MaxChars: 0},
		Inputs:   []agentapi.CardInput{{Role: agentapi.RoleSource, Media: "audio", Min: 1, Max: 1}},
		Fields: []agentapi.CardField{
			{Name: agentapi.FieldVoice, Type: "enum", Values: []any{"adam"}, Required: true},
			{Name: agentapi.FieldStability, Type: "range", DefaultFrom: "provider"},
			{Name: agentapi.FieldRemoveNoise, Type: "boolean", DefaultFrom: "provider"},
		},
		Example: "framy speech --model voice-changer --source sound.mp3 --voice adam",
	}, true)
	v.inspect("voice-changer")

	wav := filepath.Join(t.TempDir(), "in.wav")
	if err := os.WriteFile(wav, tinyWAV(), 0o644); err != nil {
		t.Fatal(err)
	}
	var dry agentapi.DryRun
	v.run("speech", "--model", "voice-changer", "--source", wav, "--voice", "adam", "--stability", "0.6", "--remove-noise", "--pay", "elevenlabs", "--dry-run").data(t, &dry)
	q := v.lastQuote(t)
	if q.Prompt != "" || q.Pay != agentapi.PayElevenLabs || q.Fields[agentapi.FieldStability] != 0.6 || q.Fields[agentapi.FieldRemoveNoise] != true ||
		len(q.Inputs) != 1 || q.Inputs[0].Role != agentapi.RoleSource {
		t.Errorf("quote %+v", q)
	}

	// Text output of framy model and framy voices omits "at most 0 characters".
	v.term = true
	if r := v.run("model", "voice-changer"); r.code != 0 || strings.Contains(r.stdout, "at most 0 characters") {
		t.Errorf("model text: exit %d\n%s", r.code, r.stdout)
	}
	if r := v.run("voices", "voice-changer"); r.code != 0 || strings.Contains(r.stdout, "at most 0 characters") {
		t.Errorf("voices text: exit %d\n%s", r.code, r.stdout)
	}
}

// tinyWAV is a tenth of a second of silence, 8 kHz mono.
func tinyWAV() []byte {
	data := make([]byte, 1600)
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+len(data)))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(8000), uint32(16000), uint16(2), uint16(16)} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(data)))
	b.Write(data)
	return b.Bytes()
}
