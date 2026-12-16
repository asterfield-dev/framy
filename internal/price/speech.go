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
// voice is not known before the run: it is read from the text at a slow
// pace, so the price shown does not come out low. A character of the
// scripts that say a syllable a character (Han, kana, Hangul) takes longer
// to say than a letter. Typical narration is about 14 to 17 letters a
// second in English and 4 to 5 syllables a second in Chinese or Japanese;
// the pace read is well below both.
const (
	slowLettersPerSecond = 9.0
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
		catalog.InputText + "/" + catalog.UnitCharacterCJK2,
		catalog.InputText + "/" + catalog.UnitCharacterCJK3,
		catalog.InputText + "/" + catalog.UnitByte,
		catalog.InputText + "/" + catalog.UnitToken,
		catalog.InputAudio + "/" + catalog.UnitSecond,
		catalog.InputVideo + "/" + catalog.UnitSecond,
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
// is counted as it is billed: in characters, in characters with a Han
// ideograph as two (Qwen, Seed-TTS) or as three and kana as two and a half
// (StepAudio), in UTF-8 bytes (Fish, so a Cyrillic
// letter is two), or in tokens at about two characters a token, more than
// English takes, so the estimate does not come out low for Cyrillic. The
// audio is counted in seconds, or in the model's tokens a second (Gemini's
// 25), from the length speechSeconds gives.
func (c *calc) speechQuantity(billable, unit string) (lo, hi float64, ok bool) {
	text := c.speechText()
	switch billable + "/" + unit {
	case catalog.InputText + "/" + catalog.UnitCharacter:
		n := float64(utf8.RuneCountInString(text))
		return n, n, true
	case catalog.InputText + "/" + catalog.UnitCharacterCJK2:
		var n float64
		for _, r := range text {
			n++
			if unicode.Is(unicode.Han, r) {
				n++
			}
		}
		return n, n, true
	case catalog.InputText + "/" + catalog.UnitCharacterCJK3:
		var n float64
		for _, r := range text {
			switch {
			case unicode.Is(unicode.Han, r):
				n += 3
			case unicode.In(r, unicode.Hiragana, unicode.Katakana):
				n += 2.5
			default:
				n++
			}
		}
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
	case catalog.InputAudio + "/" + catalog.UnitSecond:
		c.pricedAudio = true
		var s float64
		for _, sec := range c.req.AudioSecs {
			if sec > 0 {
				s += sec
			}
		}
		if s == 0 {
			if c.req.Video != nil || len(c.req.Clips) > 0 {
				// A video is attached (Dubbing): the input_video line prices
				// it, and the unused modality adds no $0 line.
				return 0, 0, true
			}
			// A sound with no length yet is not free: it is not known.
			c.outputUnknown("the length of the sound")
			return 0, 0, false
		}
		c.about()
		return math.Ceil(s), math.Ceil(s), true
	case catalog.InputVideo + "/" + catalog.UnitSecond:
		var s float64
		if len(c.req.Clips) > 0 {
			for _, sec := range c.req.Clips {
				if sec > 0 {
					s += sec
				}
			}
		} else if c.req.Video != nil && c.req.Video.Seconds > 0 {
			s = c.req.Video.Seconds
		}
		if s == 0 {
			if c.req.Video != nil || len(c.req.Clips) > 0 {
				c.outputUnknown("the length of the video")
				return 0, 0, false
			}
			// No video: a sound run (Dubbing of audio) leaves this line out.
			return 0, 0, true
		}
		c.about()
		return math.Ceil(s), math.Ceil(s), true
	case catalog.OutputAudio + "/" + catalog.UnitSecond:
		s, ok := c.speechSeconds()
		return s, s, ok
	case catalog.OutputAudio + "/" + catalog.UnitToken:
		per := c.hints.AudioTokensPerSecond
		if per <= 0 {
			c.outputUnknown("the audio tokens of the voice")
			return 0, 0, false
		}
		s, ok := c.speechSeconds()
		return math.Ceil(s * per), math.Ceil(s * per), ok
	}
	return 0, 0, false
}

// speechSeconds is the length of the voice the price is read at, and marks
// the line being added (calc.length). Read from the text, it is the text
// said at the slow pace, at the speed set (or the model's default), no
// longer than the model makes: a guess that errs long, so the price is
// "about" and the figure shown is not low. Where the model picks the length
// (catalog.Speaking.ModelPicksLength), it is the most the model makes, and
// the price "up to" that; with no most, the price is unknown. The direction
// is not read aloud, so it does not count here.
func (c *calc) speechSeconds() (float64, bool) {
	sp := c.m.Traits.Speaking
	if sp != nil && sp.ModelPicksLength {
		if sp.MaxSeconds <= 0 {
			c.outputUnknown("the length of the voice")
			return 0, false
		}
		c.length = UpTo
		return math.Ceil(sp.MaxSeconds), true
	}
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
	s := letters/slowLettersPerSecond + syllables/slowSyllablesPerSec
	if speed := c.speechSpeed(); speed > 0 {
		s /= speed
	}
	if sp != nil && sp.MaxSeconds > 0 {
		s = math.Min(s, sp.MaxSeconds)
	}
	c.length = About
	// Billed by the second or part of one.
	return math.Ceil(s), true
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
