// SPDX-License-Identifier: Apache-2.0
package elevenlabs

import (
	"context"
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	catalogfiles "github.com/asterfield-dev/framy/catalog"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

func speak(t *testing.T, model, prompt string, settings map[string]any) (seen, jobs.Outcome) {
	t.Helper()
	f := serve(t, func(seen) reply { return audioReply("ID3-the-sound") })
	sub, err := submit(t, f.provider(""), jobOf(t, model, catalog.Speech, prompt, settings))
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if sub.Outcome == nil || sub.ProviderJobID != "" {
		t.Fatalf("a voice is answered at once: %+v", sub)
	}
	return f.only(t), *sub.Outcome
}

func TestTextToSpeechBody(t *testing.T) {
	s, out := speak(t, "eleven_multilingual_v2", "Hello, world", map[string]any{
		"voice": "sarah", "stability": 0.4, "similarity_boost": 0.8, "style": 0.2, "use_speaker_boost": true, "speed": 1.1,
		"seed": 42.0, "apply_text_normalization": "on",
	})
	if s.Method != "POST" || s.Path != "/v1/text-to-speech/EXAVITQu4vr4xnSDxMaL" || s.Query != "output_format=mp3_44100_128" {
		t.Errorf("request = %s %s?%s", s.Method, s.Path, s.Query)
	}
	b := s.json(t)
	want := map[string]any{"text": "Hello, world", "model_id": "eleven_multilingual_v2", "seed": 42.0, "apply_text_normalization": "on"}
	for k, v := range want {
		if b[k] != v {
			t.Errorf("%s = %v, want %v", k, b[k], v)
		}
	}
	vs, _ := b["voice_settings"].(map[string]any)
	if len(vs) != 5 || vs["stability"] != 0.4 || vs["similarity_boost"] != 0.8 || vs["style"] != 0.2 || vs["use_speaker_boost"] != true || vs["speed"] != 1.1 {
		t.Errorf("voice_settings = %v", vs)
	}
	if _, ok := b["language_code"]; ok {
		t.Error("Multilingual v2 takes no language_code")
	}
	if _, ok := b["audio_effects"]; ok {
		t.Error("audio_effects sent at their defaults")
	}
	if len(out.Results) != 1 || out.Results[0].ContentType != "audio/mpeg" || string(out.Results[0].Data) != "ID3-the-sound" {
		t.Errorf("results = %+v", out.Results)
	}
}

func TestVoiceSettingsAreOnlyTheOnesTheModelHas(t *testing.T) {
	cases := map[string][]string{
		"eleven_v4":         {"stability", "similarity_boost"},
		"eleven_v4_turbo":   {"stability", "similarity_boost"},
		"eleven_v3":         {"stability"},
		"eleven_flash_v2_5": {"stability", "similarity_boost", "speed"},
		"eleven_flash_v2":   {"stability", "similarity_boost", "speed"},
	}
	for model, want := range cases {
		all := map[string]any{"stability": 0.5, "similarity_boost": 0.5, "speed": 1.0, "style": 0.0, "use_speaker_boost": true}
		settings := map[string]any{}
		for _, name := range want {
			settings[name] = all[name]
		}
		s, _ := speak(t, model, "Hello", settings)
		vs, _ := s.json(t)["voice_settings"].(map[string]any)
		if len(vs) != len(want) {
			t.Errorf("%s: voice_settings = %v, want %v", model, vs, want)
		}
		// A setting the model has no field for is refused, never dropped.
		for name, v := range all {
			if strings.Contains(strings.Join(want, ","), name) {
				continue
			}
			j := jobOf(t, model, catalog.Speech, "Hello", map[string]any{name: v})
			if _, err := speechPlan(j); err == nil {
				t.Errorf("%s: %s was taken", model, name)
			}
		}
	}
}

func TestVoiceResolution(t *testing.T) {
	cases := []struct {
		name  string
		voice any
		want  string
	}{
		{"none is George", nil, "JBFqnCBsd6RMkjVDRZzb"},
		{"empty is George", "  ", "JBFqnCBsd6RMkjVDRZzb"},
		{"a name", "roger", "CwhRBWXzGAHq8TQ4Fs17"},
		{"a name in any case", " Bella ", "hpp4J3VqNfWAUOO0d1Us"},
		{"an id", "21m00Tcm4TlvDq8ikWAM", "21m00Tcm4TlvDq8ikWAM"},
	}
	for _, c := range cases {
		settings := map[string]any{}
		if c.voice != nil {
			settings["voice"] = c.voice
		}
		s, _ := speak(t, "eleven_v4", "Hello", settings)
		if want := "/v1/text-to-speech/" + c.want; s.Path != want {
			t.Errorf("%s: path %s, want %s", c.name, s.Path, want)
		}
	}
	if len(voiceNames) != 21 {
		t.Errorf("%d premade voices, want 21", len(voiceNames))
	}
	for name, id := range voiceNames {
		if name != strings.ToLower(name) || !voiceIDPattern.MatchString(id) || utf8.RuneCountInString(id) != 20 {
			t.Errorf("voice %s = %s", name, id)
		}
	}
}

func TestAVoiceIdIsNeverAPath(t *testing.T) {
	for _, bad := range []string{"../../v1/user", "a/b", "a b", "a?b=c", "a#b", "%2e%2e", "a\nb", "é", strings.Repeat("a", 65), "..", "a.b"} {
		j := jobOf(t, "eleven_v4", catalog.Speech, "Hello", map[string]any{"voice": bad})
		if _, err := speechPlan(j); err == nil {
			t.Errorf("voice %q was taken", bad)
		}
		j = jobOf(t, "eleven_v4", catalog.Speech, "Ann: hi\nBen: yo", map[string]any{"second_voice": bad})
		if _, err := speechPlan(j); err == nil {
			t.Errorf("second voice %q was taken", bad)
		}
		j = jobOf(t, "eleven_v4", catalog.Speech, "Hello", nil)
		j.Voice = &jobs.Voice{ID: 1, ProviderVoiceID: bad}
		j.Consent = &jobs.Consent{By: j.UserID, Version: "v"}
		if _, err := speechPlan(j); err == nil {
			t.Errorf("stored voice %q was taken", bad)
		}
	}
}

func TestAStoredVoiceSpeaksWithItsIdAndNeedsConsent(t *testing.T) {
	j := jobOf(t, "eleven_v4", catalog.Speech, "Hello", map[string]any{"voice": "roger"})
	j.Voice = &jobs.Voice{ID: 5, ProviderVoiceID: "abcDEF123456789012XY"}
	if _, err := speechPlan(j); err == nil {
		t.Fatal("a stored voice spoke without the person's word")
	}
	j.Consent = &jobs.Consent{By: j.UserID, Version: "v1"}
	pl, err := speechPlan(j)
	if err != nil {
		t.Fatal(err)
	}
	if pl.path != "/v1/text-to-speech/abcDEF123456789012XY?output_format=mp3_44100_128" {
		t.Errorf("path = %s", pl.path)
	}
}

func TestOutputFormats(t *testing.T) {
	for format, want := range map[string]struct{ query, ct string }{
		"mp3":  {"mp3_44100_128", "audio/mpeg"},
		"wav":  {"wav_24000", "audio/wav"},
		"opus": {"opus_48000_128", "audio/ogg"},
	} {
		s, out := speak(t, "eleven_v3", "Hello", map[string]any{"response_format": format})
		if s.Query != "output_format="+want.query || out.Results[0].ContentType != want.ct {
			t.Errorf("%s: %s, %s", format, s.Query, out.Results[0].ContentType)
		}
	}
	if _, err := speechPlan(jobOf(t, "eleven_v3", catalog.Speech, "Hello", map[string]any{"response_format": "flac"})); err == nil {
		t.Error("flac was taken")
	}
}

func TestLanguageCodeOnlyWhereTheModelTakesIt(t *testing.T) {
	for _, model := range []string{"eleven_v4", "eleven_v4_turbo", "eleven_v3", "eleven_flash_v2_5"} {
		s, _ := speak(t, model, "Привет", map[string]any{"language": "ru"})
		if got := s.json(t)["language_code"]; got != "ru" {
			t.Errorf("%s: language_code = %v", model, got)
		}
		s, _ = speak(t, model, "Привет", map[string]any{"language": "auto"})
		if _, ok := s.json(t)["language_code"]; ok {
			t.Errorf("%s: auto was sent as a language", model)
		}
	}
	for _, model := range []string{"eleven_multilingual_v2", "eleven_flash_v2"} {
		if _, err := speechPlan(jobOf(t, model, catalog.Speech, "Hi", map[string]any{"language": "en"})); err == nil {
			t.Errorf("%s: a language was taken", model)
		}
	}
}

func TestAudioEffectsOnlyWhenOneIsSet(t *testing.T) {
	s, _ := speak(t, "eleven_v4", "Hello", map[string]any{
		"audio_filter": "none", "audio_space": "none", "audio_bg": "none", "audio_distance": 0.0, "audio_reverb": 1.0, "audio_pan": 0.0,
	})
	if _, ok := s.json(t)["audio_effects"]; ok {
		t.Error("audio_effects at their defaults were sent")
	}
	s, _ = speak(t, "eleven_v4", "Hello", map[string]any{"audio_reverb": 0.3})
	if _, ok := s.json(t)["audio_effects"]; ok {
		t.Error("a reverb level with no space was sent")
	}
	s, _ = speak(t, "eleven_v4", "Hello", map[string]any{
		"audio_filter": "phone", "audio_space": "hall", "audio_bg": "cafe", "audio_distance": 0.4, "audio_reverb": 0.6, "audio_pan": -0.5,
	})
	fx, _ := s.json(t)["audio_effects"].(map[string]any)
	want := map[string]any{"filter_preset_id": "phone", "environment_id": "hall", "background_noise_id": "cafe", "distance": 0.4, "send_level": 0.6, "pan": -0.5}
	if len(fx) != len(want) {
		t.Fatalf("audio_effects = %v", fx)
	}
	for k, v := range want {
		if fx[k] != v {
			t.Errorf("%s = %v, want %v", k, fx[k], v)
		}
	}
	// Each one alone.
	for settings, key := range map[string]string{"audio_filter": "filter_preset_id", "audio_bg": "background_noise_id"} {
		v := map[string]string{"audio_filter": "robot", "audio_bg": "city"}[settings]
		s, _ := speak(t, "eleven_v4", "Hello", map[string]any{settings: v})
		fx, _ := s.json(t)["audio_effects"].(map[string]any)
		if len(fx) != 1 || fx[key] != v {
			t.Errorf("%s alone: %v", settings, fx)
		}
	}
	s, _ = speak(t, "eleven_v4", "Hello", map[string]any{"audio_distance": 0.2})
	if fx, _ := s.json(t)["audio_effects"].(map[string]any); len(fx) != 1 || fx["distance"] != 0.2 {
		t.Errorf("distance alone: %v", fx)
	}
	// The reverb level goes with its space and is left out when the space is none.
	s, _ = speak(t, "eleven_v4", "Hello", map[string]any{"audio_space": "tunnel"})
	if fx, _ := s.json(t)["audio_effects"].(map[string]any); fx["environment_id"] != "tunnel" || len(fx) != 1 {
		t.Errorf("a space with no level: %v", fx)
	}
}

func TestSettingsTheOfferDoesNotHaveAreRefused(t *testing.T) {
	for _, settings := range []map[string]any{
		{"nope": 1.0},
		{"stability": 2.0},
		{"seed": 1.5},
		{"seed": -1.0},
		{"apply_text_normalization": "sometimes"},
		{"audio_filter": "megaphone"},
		{"use_speaker_boost": "yes"},
	} {
		if _, err := speechPlan(jobOf(t, "eleven_multilingual_v2", catalog.Speech, "Hello", settings)); err == nil {
			t.Errorf("%v was taken", settings)
		}
	}
}

func TestSpeechRefusals(t *testing.T) {
	long := jobOf(t, "eleven_v4", catalog.Speech, "Hello", nil)
	long.Inputs = []jobs.Input{dataInput("audio/mpeg", []byte("x"))}
	long = consent(long)
	for name, j := range map[string]jobs.Job{
		"no text":          jobOf(t, "eleven_v4", catalog.Speech, "", nil),
		"a file":           long,
		"second voice":     jobOf(t, "eleven_flash_v2_5", catalog.Speech, "Ann: a\nBen: b", map[string]any{"second_voice": "roger"}),
		"a single speaker": jobOf(t, "eleven_v4", catalog.Speech, "Just text", map[string]any{"second_voice": "roger"}),
	} {
		if _, err := speechPlan(j); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	unknown := jobOf(t, "eleven_v4", catalog.Speech, "Hello", nil)
	unknown.Offer.ProviderModelID = "eleven_v9"
	if _, err := speechPlan(unknown); err == nil {
		t.Error("an unknown model was taken")
	}
}

func TestDialogue(t *testing.T) {
	text := "Ann: Hello there.\nBen (whispering): Hi!\nAnn: How is it going?\nStill Ann talking.\nben: Fine."
	s, out := speak(t, "eleven_v4", text, map[string]any{
		"voice": "roger", "second_voice": "sarah", "stability": 0.3, "similarity_boost": 0.9, "seed": 7.0,
		"apply_text_normalization": "off", "language": "en", "audio_filter": "old_radio", "response_format": "wav",
	})
	if s.Path != "/v1/text-to-dialogue" || s.Query != "output_format=wav_24000" {
		t.Errorf("request = %s?%s", s.Path, s.Query)
	}
	b := s.json(t)
	inputs, _ := b["inputs"].([]any)
	want := [][2]string{
		{"Hello there.", "CwhRBWXzGAHq8TQ4Fs17"},
		{"[whispering] Hi!", "EXAVITQu4vr4xnSDxMaL"},
		{"How is it going?\nStill Ann talking.", "CwhRBWXzGAHq8TQ4Fs17"},
		{"Fine.", "EXAVITQu4vr4xnSDxMaL"},
	}
	if len(inputs) != len(want) {
		t.Fatalf("inputs = %v", inputs)
	}
	for i, w := range want {
		in := inputs[i].(map[string]any)
		if in["text"] != w[0] || in["voice_id"] != w[1] || len(in) != 2 {
			t.Errorf("input %d = %v, want %v", i, in, w)
		}
	}
	if b["model_id"] != "eleven_v4" || b["language_code"] != "en" || b["seed"] != 7.0 || b["apply_text_normalization"] != "off" {
		t.Errorf("body = %v", b)
	}
	if ds, _ := b["settings"].(map[string]any); len(ds) != 2 || ds["stability"] != 0.3 || ds["similarity"] != 0.9 {
		t.Errorf("settings = %v", ds)
	}
	if fx, _ := b["audio_effects"].(map[string]any); fx["filter_preset_id"] != "old_radio" {
		t.Errorf("audio_effects = %v", fx)
	}
	if _, ok := b["text"]; ok {
		t.Error("a dialogue carries a text of its own")
	}
	if _, ok := b["voice_settings"]; ok {
		t.Error("a dialogue carries voice_settings")
	}
	if out.Results[0].ContentType != "audio/wav" {
		t.Errorf("type = %s", out.Results[0].ContentType)
	}
}

func TestV3AndV4ReadStylesAsTagsAndOthersDoNotHaveDialogue(t *testing.T) {
	// v3 takes the same script; the style of a turn becomes the tag it reads.
	s, _ := speak(t, "eleven_v3", "A [softly]: one\nB: two", map[string]any{"second_voice": "adam"})
	in := s.json(t)["inputs"].([]any)
	if first := in[0].(map[string]any); first["text"] != "[softly] one" || first["voice_id"] != "JBFqnCBsd6RMkjVDRZzb" {
		t.Errorf("first = %v", first)
	}
	// The setting the other offers lack.
	for _, model := range []string{"eleven_flash_v2_5", "eleven_flash_v2", "eleven_multilingual_v2"} {
		if _, err := speechPlan(jobOf(t, model, catalog.Speech, "A: one\nB: two", map[string]any{"second_voice": "adam"})); err == nil {
			t.Errorf("%s speaks a dialogue", model)
		}
	}
}

func TestScript(t *testing.T) {
	bad := map[string]string{
		"one speaker":     "Ann: hi\nAnn: again",
		"three speakers":  "A: 1\nB: 2\nC: 3",
		"no name first":   "just words\nA: 1\nB: 2",
		"an empty turn":   "A:\nB: 2",
		"no colon at all": "words only",
	}
	for name, text := range bad {
		if _, err := script(text); err == nil {
			t.Errorf("%s was a script", name)
		}
	}
	turns, err := script("We: meet at 10:30 sharp.\r\nThey: see http://x.y: foo")
	if err != nil || len(turns) != 2 || turns[0].text != "meet at 10:30 sharp." || turns[1].text != "see http://x.y: foo" {
		t.Errorf("turns = %+v, %v", turns, err)
	}
	// Names that start with a long phrase are words, not speakers.
	turns, err = script("A: first, then: this one\nB: ok")
	if err != nil || len(turns) != 2 || turns[0].text != "first, then: this one" {
		t.Errorf("turns = %+v, %v", turns, err)
	}
}

func TestSpeechCost(t *testing.T) {
	text := "Привет, мир! Hello"
	chars := float64(utf8.RuneCountInString(text))
	for model, rate := range map[string]float64{
		"eleven_v4": 0.00008, "eleven_v3": 0.00008, "eleven_multilingual_v2": 0.00008,
		"eleven_v4_turbo": 0.00004, "eleven_flash_v2_5": 0.00004, "eleven_flash_v2": 0.00004,
	} {
		_, out := speak(t, model, text, nil)
		if out.CostUSD == nil || *out.CostUSD != rate*chars {
			t.Errorf("%s: cost %v, want %v", model, out.CostUSD, rate*chars)
		}
	}
	// A dialogue costs the words of its turns, not the names of the speakers.
	_, out := speak(t, "eleven_v4_turbo", "Ann: abcde\nBen: fghij", map[string]any{"second_voice": "roger"})
	if out.CostUSD == nil || math.Abs(*out.CostUSD-0.00004*10) > 1e-12 {
		t.Errorf("dialogue cost = %v", out.CostUSD)
	}
}

// The character-cost header is what ElevenLabs billed; without a usable one
// the count is framy's.
func TestSpeechCostFollowsTheCharacterCostHeader(t *testing.T) {
	for _, tc := range []struct {
		header string
		chars  float64
	}{
		{"", 5},
		{"12", 12},
		{" 7 ", 7},
		{"0", 5},
		{"-3", 5},
		{"abc", 5},
		{"1.5", 5},
	} {
		f := serve(t, func(seen) reply {
			r := audioReply("sound")
			if tc.header != "" {
				r.header = map[string]string{"character-cost": tc.header}
			}
			return r
		})
		sub, err := submit(t, f.provider(""), jobOf(t, "eleven_v4_turbo", catalog.Speech, "abcde", nil))
		if err != nil || sub.Outcome == nil || sub.Outcome.CostUSD == nil || math.Abs(*sub.Outcome.CostUSD-0.00004*tc.chars) > 1e-12 {
			t.Errorf("header %q: %+v, %v, want %v characters", tc.header, sub.Outcome, err, tc.chars)
		}
	}
}

// TestRatesAreTheDescriptors keeps the adapter's rates and the catalog's
// descriptor together, so what is shown after a run is what was shown before.
func TestRatesAreTheDescriptors(t *testing.T) {
	raw, err := catalogfiles.FS.ReadFile("elevenlabs.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Models []struct {
			ID      string `yaml:"id"`
			Pricing []struct {
				Unit string  `yaml:"unit"`
				Cost float64 `yaml:"cost_usd"`
			} `yaml:"pricing"`
		} `yaml:"models"`
	}
	if err := yaml.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, m := range file.Models {
		spec, ok := ttsModels[m.ID]
		if !ok {
			continue
		}
		found++
		if len(m.Pricing) != 1 || m.Pricing[0].Unit != "character" || m.Pricing[0].Cost != spec.rate {
			t.Errorf("%s: descriptor %+v, adapter %v", m.ID, m.Pricing, spec.rate)
		}
	}
	if found != len(ttsModels) {
		t.Errorf("found %d of %d models in the descriptor", found, len(ttsModels))
	}
	for _, m := range file.Models {
		if m.ID == modelDubbing && (len(m.Pricing) == 0 || m.Pricing[0].Cost != dubbingRate) {
			t.Errorf("dubbing rate: %+v vs %v", m.Pricing, dubbingRate)
		}
	}
}

func TestTheAnswerIsKeptBilledWhateverComesOfIt(t *testing.T) {
	run := func(handle func(seen) reply, max int64) jobs.Outcome {
		f := serve(t, handle)
		p := f.provider("")
		if max > 0 {
			p.cfg.MaxResponse = max
		}
		sub, err := submit(t, p, jobOf(t, "eleven_v4", catalog.Speech, "Hello", nil))
		if err != nil {
			t.Fatalf("Submit: %v", err)
		}
		return *sub.Outcome
	}
	cases := map[string]struct {
		out   jobs.Outcome
		class jobs.Class
	}{
		"json instead of sound": {run(func(seen) reply { return jsonReply(200, `{"audio":"x"}`) }, 0), jobs.ProviderFailed},
		"no sound":              {run(func(seen) reply { return reply{status: 200, contentType: "audio/mpeg"} }, 0), jobs.ProviderFailed},
		"too much sound":        {run(func(seen) reply { return audioReply(strings.Repeat("x", 100)) }, 10), jobs.ProviderFailed},
	}
	for name, c := range cases {
		if c.out.Err == nil || c.out.Err.Class != c.class || len(c.out.Results) != 0 {
			t.Errorf("%s: %+v", name, c.out)
		}
		if c.out.CostUSD == nil {
			t.Errorf("%s: the cost of a run ElevenLabs took was dropped", name)
		}
	}
}

func TestAnErrorAnswerIsNotBilled(t *testing.T) {
	f := serve(t, func(seen) reply { return jsonReply(429, `{"detail":{"code":"rate_limit_exceeded","message":"slow"}}`) })
	sub, err := submit(t, f.provider(""), jobOf(t, "eleven_v4", catalog.Speech, "Hello", nil))
	pe := asJobError(t, err)
	if pe.Class != jobs.RateLimited || sub.Outcome != nil {
		t.Fatalf("class %s, outcome %+v", pe.Class, sub.Outcome)
	}
}

func TestACancelledCallIsLeftToTheQueue(t *testing.T) {
	f := serve(t, func(seen) reply { return audioReply("x") })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := f.provider("").Submit(ctx, jobOf(t, "eleven_v4", catalog.Speech, "Hello", nil))
	if err == nil {
		t.Fatal("no error")
	}
	if _, ok := err.(*jobs.Error); ok {
		t.Errorf("a stop was classified: %v", err)
	}
}
