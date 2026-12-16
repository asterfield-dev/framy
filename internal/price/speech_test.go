// SPDX-License-Identifier: Apache-2.0
package price

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
)

// nearly: a voice costs fractions of a cent, so a millionth of a cent counts.
func nearly(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

// A voice is priced from its text, in the unit it is billed in (OpenRouter's
// rates of 2 December 2026): characters, characters with a Han ideograph as
// two (Qwen, Seed-TTS), UTF-8 bytes (Fish, two to a Cyrillic letter), tokens
// (Gemini, text in and 25 audio tokens a second out) and seconds (Seed
// Audio). A length read from the text is a guess, so a price that rests on
// it is "about", and the figure shown is at the slow pace, never the likely
// one. Seed Audio's length is the model's to pick, so its price is "up to"
// its longest.
func TestVoiceEstimates(t *testing.T) {
	const cyrillic = "Привет, мир" // 11 characters, 20 bytes
	const english = "Hello there, friend"
	const chinese = "你好，世界"    // 4 Han, 1 full-width comma
	const japanese = "こんにちは世界" // 5 kana, 2 Han
	for _, c := range []struct {
		name, offer string
		prompt      string
		settings    map[string]any
		usd, max    float64
		kind        Kind
		unit        string
		quantity    float64
	}{
		{"ElevenLabs by the character", "openrouter:elevenlabs/eleven-v4", cyrillic, nil, 11 * 0.00008, 11 * 0.00008, Exact, catalog.UnitCharacter, 11},
		{"Fish by the byte, Cyrillic twice", "openrouter:fish-audio/s2.1-pro", cyrillic, nil, 20 * 0.000015, 20 * 0.000015, Exact, catalog.UnitByte, 20},
		{"Fish by the byte, English once", "openrouter:fish-audio/s2.1-pro", english, nil, 19 * 0.000015, 19 * 0.000015, Exact, catalog.UnitByte, 19},
		// Fish writes the direction into the text and bills it: "[calm] ".
		{"Fish bills its direction", "openrouter:fish-audio/drama-3", cyrillic, map[string]any{"instructions": "calm"}, 27 * 0.00001, 27 * 0.00001, Exact, catalog.UnitByte, 27},
		// Alibaba counts a Chinese character as two, kana and the rest once.
		{"Qwen, a Han character twice", "openrouter:qwen/qwen-audio-3.0-tts-flash", chinese, nil, 9 * 0.000015, 9 * 0.000015, Exact, catalog.UnitCharacterCJK2, 9},
		{"Qwen, kana once", "openrouter:qwen/qwen-audio-3.0-tts-plus", japanese, nil, 9 * 0.00002, 9 * 0.00002, Exact, catalog.UnitCharacterCJK2, 9},
		{"Qwen, Cyrillic once", "openrouter:qwen/qwen3-tts-1.7b", cyrillic, nil, 11 * 0.00002, 11 * 0.00002, Exact, catalog.UnitCharacterCJK2, 11},
		{"Seed-TTS, a Han character twice", "openrouter:bytedance-seed/seed-tts-3-0", chinese, nil, 9 * 0.00002, 9 * 0.00002, Exact, catalog.UnitCharacterCJK2, 9},
		// 19 characters: 10 text tokens; 2.1 s at 9 letters a second, billed
		// as 3: 75 audio tokens, the figure shown.
		{"Gemini in tokens", "openrouter:google/gemini-3.8-flash-tts", english, nil, 10*0.0000005 + 75*0.000009, 10*0.0000005 + 75*0.000009, About, catalog.UnitToken, 10},
		// The direct offers (#112) have the same shape at Google's own rates,
		// today's: $0.50 in, $9.00 out for Flash and $6.00 for Flash-Lite.
		{"Gemini direct, Flash", "gemini:gemini-3.8-flash-tts", english, nil, 10*0.0000005 + 75*0.000009, 10*0.0000005 + 75*0.000009, About, catalog.UnitToken, 10},
		{"Gemini direct, Flash-Lite", "gemini:gemini-3.8-flash-lite-tts", english, nil, 10*0.0000005 + 75*0.000006, 10*0.0000005 + 75*0.000006, About, catalog.UnitToken, 10},
		// The model picks the length: up to its 120 s, $0.30, whatever the
		// text and the pace.
		{"Seed Audio up to its longest", "openrouter:bytedance-seed/seed-audio-1-0", english, nil, 0.3, 0.3, UpTo, catalog.UnitSecond, 120},
		{"Seed Audio at twice the pace", "openrouter:bytedance-seed/seed-audio-1-0", english, map[string]any{"speed": 2.0}, 0.3, 0.3, UpTo, catalog.UnitSecond, 120},
		{"Seed Audio of a long text", "openrouter:bytedance-seed/seed-audio-1-0", strings.Repeat("a", 3000), nil, 0.3, 0.3, UpTo, catalog.UnitSecond, 120},
		// 1.5 up to ModelArk's 6 minutes, $0.90: OpenRouter does not say
		// whether it caps 1.5 lower, and the estimate never shows less.
		{"Seed Audio 1.5 up to its longest", "openrouter:bytedance-seed/seed-audio-1-5", english, nil, 0.9, 0.9, UpTo, catalog.UnitSecond, 360},
		// DeepInfra only, at $0.99 a million.
		{"Kokoro", "openrouter:hexgrad/kokoro-82m", "Hello", nil, 5 * 0.00000099, 5 * 0.00000099, Exact, catalog.UnitCharacter, 5},
		// $11.25 a million is OpenRouter's rate with its 25% off already
		// (the fixture of 2 December 2026; $15 with none on 4 December).
		{"Simba", "openrouter:speechify/simba-3.5", "Hello", nil, 5 * 0.00001125, 5 * 0.00001125, Exact, catalog.UnitCharacter, 5},
		// MiniMax, $100 and $60 a million characters (4 December 2026), a
		// Han character counted twice.
		{"MiniMax HD, a Han character twice", "openrouter:minimax/speech-2.8-hd", chinese, nil, 9 * 0.0001, 9 * 0.0001, Exact, catalog.UnitCharacterCJK2, 9},
		{"MiniMax Turbo", "openrouter:minimax/speech-2.8-turbo", english, nil, 19 * 0.00006, 19 * 0.00006, Exact, catalog.UnitCharacterCJK2, 19},
		{"AssemblyAI", "openrouter:assemblyai/assemblyai-tts-1", english, nil, 19 * 0.000015, 19 * 0.000015, Exact, catalog.UnitCharacter, 19},
		// StepFun counts a Han character as three and kana as two and a half.
		{"StepAudio, a Han character three times", "openrouter:stepfun/stepaudio-3-tts", chinese, nil, 13 * 0.000014, 13 * 0.000014, Exact, catalog.UnitCharacterCJK3, 13},
		{"StepAudio, kana two and a half times", "openrouter:stepfun/stepaudio-3-tts", japanese, nil, 18.5 * 0.000014, 18.5 * 0.000014, Exact, catalog.UnitCharacterCJK3, 18.5},
		{"StepAudio, English once", "openrouter:stepfun/stepaudio-3-tts", english, nil, 19 * 0.000014, 19 * 0.000014, Exact, catalog.UnitCharacterCJK3, 19},
		// Orpheus on DeepInfra only, at $7 a million (Together's $15 is left out).
		{"Orpheus", "openrouter:canopylabs/orpheus-3b-0.1-ft", "Hello", nil, 5 * 0.000007, 5 * 0.000007, Exact, catalog.UnitCharacter, 5},
		{"CSM", "openrouter:sesame/csm-1b", "Hello", nil, 5 * 0.000007, 5 * 0.000007, Exact, catalog.UnitCharacter, 5},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, of := offer(t, c.offer)
			settings := catalog.Defaults(of, 0)
			for k, v := range c.settings {
				settings[k] = v
			}
			e := Of(m, of, Request{Prompt: c.prompt, Settings: settings, Now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)})
			if !nearly(e.USD, c.usd) || !nearly(e.MaxUSD, c.max) || e.Kind != c.kind || len(e.Unknown) != 0 {
				t.Fatalf("estimate = $%.8f up to $%.8f, %s %v; want $%.8f up to $%.8f, %s\nlines %+v", e.USD, e.MaxUSD, e.Kind, e.Unknown, c.usd, c.max, c.kind, e.Lines)
			}
			if len(e.Lines) == 0 || e.Lines[0].Unit != c.unit || e.Lines[0].Quantity != c.quantity {
				t.Errorf("lines %+v, want %v %s first", e.Lines, c.quantity, c.unit)
			}
			if e.Discount != 0 {
				t.Errorf("a discount of %v", e.Discount)
			}
		})
	}
}

// A voice billed by the second whose length follows from the text is priced
// at the slow pace, 9 letters or 3 syllables a second, and "about": the
// figure shown is not the likely 14 letters or 4.5 syllables a second, which
// would put it low. A text of syllables takes longer than one of letters,
// and the speed set shortens it.
func TestAVoiceBilledByTheSecondIsShownAtTheSlowPace(t *testing.T) {
	m, of := offer(t, "openrouter:bytedance-seed/seed-audio-1-0")
	sp := *m.Traits.Speaking
	sp.ModelPicksLength = false
	m.Traits.Speaking = &sp
	for _, c := range []struct {
		name    string
		prompt  string
		speed   float64
		seconds float64
	}{
		// 19 letters: 2.1 s, billed as 3 (2 at 14 a second).
		{"letters", "Hello there, friend", 0, 3},
		// 18 syllables: 6 s (4 at 4.5 a second).
		{"syllables", strings.Repeat("你好", 9), 0, 6},
		// At twice the pace: 1.06 s, billed as 2.
		{"twice the pace", "Hello there, friend", 2, 2},
		// No longer than the model makes.
		{"its longest", strings.Repeat("a", 3000), 0, 120},
	} {
		t.Run(c.name, func(t *testing.T) {
			settings := catalog.Defaults(of, 0)
			if c.speed > 0 {
				settings["speed"] = c.speed
			}
			e := Of(m, of, Request{Prompt: c.prompt, Settings: settings})
			want := c.seconds * 0.0025
			if !nearly(e.USD, want) || !nearly(e.MaxUSD, want) || e.Kind != About {
				t.Fatalf("estimate = $%v up to $%v, %s; want $%v, about", e.USD, e.MaxUSD, e.Kind, want)
			}
			if len(e.Lines) != 1 || e.Lines[0].Quantity != c.seconds {
				t.Errorf("lines %+v, want %v s", e.Lines, c.seconds)
			}
		})
	}
}

// A model that picks its length and names no longest has no price before
// the run.
func TestAVoiceWhoseLengthHasNoBoundIsUnknown(t *testing.T) {
	m, of := offer(t, "openrouter:bytedance-seed/seed-audio-1-0")
	sp := *m.Traits.Speaking
	sp.MaxSeconds = 0
	m.Traits.Speaking = &sp
	if e := Of(m, of, Request{Prompt: "Hello", Settings: catalog.Defaults(of, 0)}); e.Kind != Unknown {
		t.Fatalf("estimate = %+v", e)
	}
}

// HeyGen Voice 1 Turbo's free id runs a voice from words, at no price, while
// OpenRouter lists it.
func TestAVoiceOnItsFreeVariant(t *testing.T) {
	m, of := offer(t, "openrouter:heygen/heygen-voice-1-turbo")
	e := Of(m, of, Request{Prompt: "Hello", Settings: catalog.Defaults(of, 0), Now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)})
	if !e.Free || e.USD != 0 || e.Kind != Exact {
		t.Fatalf("estimate = %+v", e)
	}
	// A cloned voice takes a sound, which the free id does not.
	if e := Of(m, of, Request{Prompt: "Hello", Settings: catalog.Defaults(of, 0), Sounds: 1, Now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}); e.Free {
		t.Fatalf("a voice from a sound is free: %+v", e)
	}
}

// Fish's S3 Pro has been paid on OpenRouter since 16 December 2026, with its
// free id as a free route: a voice from words is free, and a voice cloned
// from a clip, which OpenRouter does not list for the free id, is paid.
func TestS3ProIsFreeFromWords(t *testing.T) {
	m, of := offer(t, "openrouter:fish-audio/s3-pro")
	day := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	if e := Of(m, of, Request{Prompt: "Привет", Settings: catalog.Defaults(of, 0), Now: day}); !e.Free || e.USD != 0 || e.Kind != Exact || e.Route != "fish-audio" {
		t.Errorf("from words: estimate = %+v", e)
	}
	if e := Of(m, of, Request{Prompt: "Привет", Settings: catalog.Defaults(of, 0), Sounds: 1, Now: day}); e.Free || e.USD <= 0 {
		t.Errorf("from a clip: estimate = %+v", e)
	}
}

// A voice whose rates are not known is not free: its price is unknown, as
// is one billed in audio tokens with no count of them a second.
func TestAVoiceWithNoRateIsUnknown(t *testing.T) {
	m, of := offer(t, "openrouter:elevenlabs/eleven-v4")
	of.Routes = []catalog.Route{{Provider: "elevenlabs"}}
	if e := Of(m, of, Request{Prompt: "Hello", Settings: catalog.Defaults(of, 0)}); e.Kind != Unknown {
		t.Errorf("no rates: %+v", e)
	}
	m, of = offer(t, "openrouter:google/gemini-3.8-flash-tts")
	m.Traits.Price = nil
	if e := Of(m, of, Request{Prompt: "Hello", Settings: catalog.Defaults(of, 0)}); e.Kind != Unknown {
		t.Errorf("audio tokens with no count: %+v", e)
	}
}

// The voices' lines are ones the estimate reads, and every shown voice has
// a price before the run.
func TestCheckReadsTheVoices(t *testing.T) {
	for _, line := range Check(fixtureCatalog(t)) {
		for _, m := range fixtureCatalog(t).Models {
			if m.Kind == catalog.Speech && strings.Contains(line, m.ID) {
				t.Errorf("%s", line)
			}
		}
	}
}

// TestGeminiDirectIsEstimatedAtTheRatesOfItsMoment: Google doubles Gemini
// 3.8 TTS on 1 January 2027 (catalog/gemini.yaml). The snapshot here was
// built on 1 December, before the day, as the last sync of 2026 would be;
// a run made from midnight on is estimated at the new rates all the same,
// before the next sync shows them. The same model through OpenRouter
// follows OpenRouter's price, which the sync reads.
func TestGeminiDirectIsEstimatedAtTheRatesOfItsMoment(t *testing.T) {
	const english = "Hello there, friend."
	rise := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		offer       string
		at          time.Time
		in, out     float64
		description string
	}{
		{"gemini:gemini-3.8-flash-tts", rise.Add(-time.Second), 0.50e-6, 9e-6, "Flash on 31 December"},
		{"gemini:gemini-3.8-flash-tts", rise, 1.00e-6, 18e-6, "Flash at midnight"},
		{"gemini:gemini-3.8-flash-tts", rise.Add(10 * time.Minute), 1.00e-6, 18e-6, "Flash before the first sync of 2027"},
		{"gemini:gemini-3.8-flash-lite-tts", rise.Add(-time.Second), 0.50e-6, 6e-6, "Flash-Lite on 31 December"},
		{"gemini:gemini-3.8-flash-lite-tts", rise, 1.00e-6, 12e-6, "Flash-Lite at midnight"},
		{"openrouter:google/gemini-3.8-flash-tts", rise, 0.50e-6, 9e-6, "OpenRouter's offer, until its sync"},
	} {
		t.Run(c.description, func(t *testing.T) {
			m, of := offer(t, c.offer)
			e := Of(m, of, Request{Prompt: english, Settings: catalog.Defaults(of, 0), Now: c.at})
			// 10 tokens of text, 3 s of voice: 75 tokens.
			if want := 10*c.in + 75*c.out; !nearly(e.USD, want) || !nearly(e.MaxUSD, want) {
				t.Errorf("estimate $%.8f up to $%.8f, want $%.8f; lines %+v", e.USD, e.MaxUSD, want, e.Lines)
			}
		})
	}
}
