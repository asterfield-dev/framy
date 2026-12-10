// SPDX-License-Identifier: Apache-2.0
package catalog

import "regexp"

// Settings of a voice run framy reads by name.
const (
	// LanguageParam is framy's setting of the language a voice reads in.
	LanguageParam = "language"
	// VoiceParam is whose voice reads the text.
	VoiceParam = "voice"
	// SecondVoiceParam is the voice of a dialogue's second speaker.
	SecondVoiceParam = "second_voice"
	// speechFormatParam is the setting of what a voice comes as, and
	// rawFormat its value of raw PCM, which no field offers: framy keeps no
	// raw sound, and only the adapter knows whose it can put in a WAV.
	speechFormatParam = "response_format"
	rawFormat         = "pcm"
)

// MaxSpeechChars is the longest text a voice run takes where the model's own
// limit is not lower: a voice's request has ten minutes to answer with the
// sound, and a longer text may not be read in them (docs/design.md, Voice,
// Length of a text). It is also HeyGen's own cap.
const MaxSpeechChars = 10000

// languageTag is a BCP 47 tag as a voice's language is given: what the
// adapters send, so that a run is not priced and then refused.
var languageTag = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8}){0,3}$`)

// SpeechTextLimit is the longest text, in characters, one voice run of the
// model takes: the highest offer limit among m.Offers (or MaxSpeechChars when
// none are attached), bounded by Speaking.MaxChars.
func SpeechTextLimit(m Model) int {
	if len(m.Offers) > 0 {
		best := 0
		for _, of := range m.Offers {
			if n := TextLimit(m, of); n > best {
				best = n
			}
		}
		if best > 0 {
			return best
		}
	}
	if s := m.Traits.Speaking; s != nil && s.MaxChars > 0 && s.MaxChars < MaxSpeechChars {
		return s.MaxChars
	}
	return MaxSpeechChars
}

// onlyRaw says a voice offer makes raw PCM and nothing else.
func onlyRaw(of Offer, params map[string]Param) bool {
	p, ok := params[speechFormatParam]
	if of.Kind != Speech || !ok || p.Type != Enum {
		return false
	}
	for _, v := range p.Values {
		if v != rawFormat {
			return false
		}
	}
	return true
}

// TakesLanguage reports whether a run of the offer may set the language: a
// voice whose descriptor lists the setting, or whose model takes the language
// from a setting of the request (Speaking.LanguageFrom), which no API of
// OpenRouter lists among its parameters.
func TakesLanguage(m Model, of Offer) bool {
	if of.Kind != Speech {
		return false
	}
	if _, ok := offerParams(of)[LanguageParam]; ok {
		return true
	}
	return m.Traits.Speaking != nil && m.Traits.Speaking.LanguageFrom == LanguageSetting
}
