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
// rates of 2 December 2026): characters, UTF-8 bytes (Fish, two to a
// Cyrillic letter), tokens (Gemini, text in and 25 audio tokens a second
// out) and seconds (Seed Audio). The length of a voice is a guess, so a
// price that rests on it is "about", from the likely pace to a slow one.
func TestVoiceEstimates(t *testing.T) {
	const cyrillic = "Привет, мир" // 11 characters, 20 bytes
	const english = "Hello there, friend"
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
		// 19 characters: 10 text tokens; 2 s at 14 letters a second, 3 at 9:
		// 50 to 75 audio tokens.
		{"Gemini in tokens", "openrouter:google/gemini-3.8-flash-tts", english, nil, 10*0.0000005 + 50*0.000009, 10*0.0000005 + 75*0.000009, About, catalog.UnitToken, 10},
		{"Seed Audio by the second", "openrouter:bytedance-seed/seed-audio-1-0", english, nil, 2 * 0.0025, 3 * 0.0025, About, catalog.UnitSecond, 2},
		// At twice the pace: 0.7 s and 1.1 s, billed as 1 and 2.
		{"Seed Audio at twice the pace", "openrouter:bytedance-seed/seed-audio-1-0", english, map[string]any{"speed": 2.0}, 1 * 0.0025, 2 * 0.0025, About, catalog.UnitSecond, 1},
		// No longer than the model makes: 120 s, $0.30.
		{"Seed Audio at its longest", "openrouter:bytedance-seed/seed-audio-1-0", strings.Repeat("a", 3000), nil, 0.3, 0.3, About, catalog.UnitSecond, 120},
		// DeepInfra only, at $0.99 a million.
		{"Kokoro", "openrouter:hexgrad/kokoro-82m", "Hello", nil, 5 * 0.00000099, 5 * 0.00000099, Exact, catalog.UnitCharacter, 5},
		// $11.25 a million is OpenRouter's rate with its 25% off already.
		{"Simba", "openrouter:speechify/simba-3.5", "Hello", nil, 5 * 0.00001125, 5 * 0.00001125, Exact, catalog.UnitCharacter, 5},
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

// The slow pace makes a voice's most, so a text the model says slowly is
// not priced low: Chinese at 4.5 syllables a second, and 3 at the slowest.
func TestAVoiceOfSyllablesTakesLonger(t *testing.T) {
	m, of := offer(t, "openrouter:bytedance-seed/seed-audio-1-0")
	e := Of(m, of, Request{Prompt: strings.Repeat("你好", 9), Settings: catalog.Defaults(of, 0)})
	// 18 syllables: 4 s likely, 6 s at most.
	if !nearly(e.USD, 4*0.0025) || !nearly(e.MaxUSD, 6*0.0025) || e.Kind != About {
		t.Fatalf("estimate = $%v up to $%v, %s", e.USD, e.MaxUSD, e.Kind)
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
