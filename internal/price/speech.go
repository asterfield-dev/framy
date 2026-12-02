// SPDX-License-Identifier: Apache-2.0
package price

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/asterfield-dev/framy/internal/catalog"
)

// The pace of speech, for a voice billed by its length. The length of a
// voice is not known before the run: it is read from the text at a likely
// pace and at a slow one, the most framy expects. A character of the
// scripts that say a syllable a character (Han, kana, Hangul) takes longer
// to say than a letter. Typical narration is about 14 to 17 letters a
// second in English and 4 to 5 syllables a second in Chinese or Japanese;
// the slow pace is well below both, so the most is not low.
const (
	lettersPerSecond     = 14.0
	slowLettersPerSecond = 9.0
	syllablesPerSecond   = 4.5
	slowSyllablesPerSec  = 3.0
	// speedKey is the setting of the pace a voice model takes, 1 when it
	// has none.
	speedKey = "speed"
	// instructionsKey is a voice model's direction of the delivery. Fish
	// writes it into the text, as bracketed words, and bills them as text
	// (OpenRouter's text to speech guide, 2 December 2026); it is counted
	// as text for every model, which errs on the dear side.
	instructionsKey = "instructions"
)

// speechLine reports whether a voice's price line is one the estimate
// reads.
func speechLine(billable, unit string) bool {
	switch billable + "/" + unit {
	case catalog.InputText + "/" + catalog.UnitCharacter,
		catalog.InputText + "/" + catalog.UnitByte,
		catalog.InputText + "/" + catalog.UnitToken,
		catalog.OutputAudio + "/" + catalog.UnitSecond,
		catalog.OutputAudio + "/" + catalog.UnitToken:
		return true
	}
	return false
}

// speechText is what a voice model is billed for reading: the text, and
// the direction of the delivery where one is set.
func (c *calc) speechText() string {
	text := c.req.Prompt
	if v, ok := c.req.Settings[instructionsKey].(string); ok && strings.TrimSpace(v) != "" {
		// Fish puts it in brackets before the text.
		text = "[" + v + "] " + text
	}
	return text
}

// speechQuantity is how much of a voice's billable the run takes. The text
// is counted as it is billed: in characters, in UTF-8 bytes (Fish, so a
// Cyrillic letter is two), or in tokens at about two characters a token,
// more than English takes, so the estimate does not come out low for
// Cyrillic. The audio is counted in seconds, or in the model's tokens a
// second (Gemini's 25), from the length the text likely takes to say and
// the most it may (speechSeconds).
func (c *calc) speechQuantity(billable, unit string) (lo, hi float64, ok bool) {
	text := c.speechText()
	switch billable + "/" + unit {
	case catalog.InputText + "/" + catalog.UnitCharacter:
		n := float64(utf8.RuneCountInString(text))
		return n, n, true
	case catalog.InputText + "/" + catalog.UnitByte:
		n := float64(len(text))
		return n, n, true
	case catalog.InputText + "/" + catalog.UnitToken:
		t := math.Ceil(float64(utf8.RuneCountInString(text)) / 2)
		if t > 0 {
			c.about()
		}
		return t, t, true
	case catalog.OutputAudio + "/" + catalog.UnitSecond:
		sLo, sHi := c.speechSeconds()
		c.guessed = true
		return sLo, sHi, true
	case catalog.OutputAudio + "/" + catalog.UnitToken:
		per := c.hints.AudioTokensPerSecond
		if per <= 0 {
			c.outputUnknown("the audio tokens of the voice")
			return 0, 0, false
		}
		sLo, sHi := c.speechSeconds()
		c.guessed = true
		return math.Ceil(sLo * per), math.Ceil(sHi * per), true
	}
	return 0, 0, false
}

// speechSeconds is how long the voice likely is, and the most framy expects
// it to be: the prompt read at the likely and at the slow pace, at the
// speed set (or the model's default), no longer than the model makes. The
// direction is not read aloud, so it does not count here.
func (c *calc) speechSeconds() (lo, hi float64) {
	var letters, syllables float64
	for _, r := range c.req.Prompt {
		switch {
		case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul):
			syllables++
		case unicode.IsSpace(r) && r != ' ':
			// A line break is a pause about as long as a letter.
			letters++
		default:
			letters++
		}
	}
	lo = letters/lettersPerSecond + syllables/syllablesPerSecond
	hi = letters/slowLettersPerSecond + syllables/slowSyllablesPerSec
	if speed := c.speechSpeed(); speed > 0 {
		lo, hi = lo/speed, hi/speed
	}
	if sp := c.m.Traits.Speaking; sp != nil && sp.MaxSeconds > 0 {
		lo, hi = math.Min(lo, sp.MaxSeconds), math.Min(hi, sp.MaxSeconds)
	}
	// Billed by the second or part of one.
	return math.Ceil(lo), math.Ceil(hi)
}

// speechSpeed is the pace set, the model's default where it is not, and 1
// where the model has none: 0.5 says the text in twice the time.
func (c *calc) speechSpeed() float64 {
	if v, ok := c.number(speedKey); ok && v > 0 {
		return v
	}
	if p, ok := c.of.Params[speedKey]; ok {
		if d, ok := toFloat(p.Default); ok && d > 0 {
			return d
		}
	}
	return 1
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}
