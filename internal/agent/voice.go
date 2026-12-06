// SPDX-License-Identifier: Apache-2.0
package agent

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/providers/gemini"
)

// Voices in the agent API (docs/agents.md, Voices): a run of the kind speech
// whose prompt is the text read.

// speechSentence is the text a voice's card is priced with, repeated to
// speechSample characters, and speechExample the one its example says.
const (
	speechSentence = "A red fox trots through fresh snow at dawn, and the camera follows it. "
	speechSample   = 1000
	speechExample  = "The red fox is back, and so is the snow."
)

// samplePrompt is the prompt a card prices a model of the kind with.
func samplePrompt(kind catalog.Kind) string {
	switch kind {
	case catalog.Video:
		return videoPrompt
	case catalog.Speech:
		return strings.Repeat(speechSentence, speechSample/len(speechSentence)+1)[:speechSample]
	}
	return imagePrompt
}

// withRequired is fields with a stand-in for each field the offer requires
// and the run does not set, so a card can price a model whose voice a run
// must choose. The voice does not change the price.
func withRequired(om catalog.OfferFields, fields map[string]any, files []catalog.RunFile) map[string]any {
	// A recording or a picture of a voice stands for the voice.
	if slices.ContainsFunc(files, func(f catalog.RunFile) bool { return f.Role == catalog.RoleRef }) {
		return fields
	}
	out := fields
	for _, f := range om.Fields {
		if !f.Required || fields[f.Name] != nil {
			continue
		}
		stand := standIn(f.Name, f.Values)
		out = maps.Clone(out)
		if out == nil {
			out = map[string]any{}
		}
		out[f.Name] = stand
	}
	return out
}

// standIn is the value a card gives a required field it prices or shows: the
// first the field lists, English for a language so that a price is never taken
// at Afrikaans, the first value of an alphabetical list.
func standIn(name string, values []any) any {
	if name == agentapi.FieldLanguage && slices.Contains(values, any("en")) {
		return "en"
	}
	if len(values) > 0 {
		return values[0]
	}
	return "voice"
}

// requiredBy says a field is required when every offer that has it requires
// it; where only some do, a rule names them.
func requiredBy(offers []offerView, has []int, vf catalog.VocabField, rules []string) (bool, []string) {
	var need []string
	for _, i := range has {
		if f, _ := offers[i].om.Field(vf.Name); f.Required {
			need = append(need, offers[i].source)
		}
	}
	if len(need) > 0 && len(need) < len(has) {
		rules = append(rules, fmt.Sprintf("With %s, a run needs %s.", payFlags(need), flagOf(vf.Name)))
	}
	return len(need) > 0 && len(need) == len(has), rules
}

// takesText reports whether any offer of m takes text input as a prompt.
// Audio-to-audio tools (Voice Changer, Voice Isolator, Dubbing) and
// audio-driven video models (Creatify Aurora) run without a text prompt.
func takesText(m catalog.Model) bool {
	return slices.ContainsFunc(m.Offers, offerTakesText)
}

func offerTakesText(of catalog.Offer) bool {
	return len(of.InputModalities) == 0 || slices.Contains(of.InputModalities, "text")
}

// speaksAnother says the run needs the person's word for a voice (the site's
// voiceOf): it speaks with a voice the person keeps, or a recording or a
// clip is among its files, whether a voice cloned from it as a reference or
// a source that a changer, an isolator or a dubbing works on, whose speakers'
// voices the provider hears.
func (x *asked) speaksAnother() bool {
	if x.vw.m.Kind != catalog.Speech {
		return false
	}
	return x.voiceAt != "" || slices.ContainsFunc(x.inputs, func(in runInput) bool {
		return in.media == "audio" || in.media == "video"
	})
}

// speakingOf is what a voice model's card says beside its fields.
func speakingOf(m catalog.Model) *agentapi.CardSpeaking {
	maxChars := catalog.SpeechTextLimit(m)
	if !takesText(m) {
		maxChars = 0
	}
	out := &agentapi.CardSpeaking{MaxChars: maxChars, LibraryVoices: jobs.LibraryVoices(m.ID)}
	if s := m.Traits.Speaking; s != nil {
		out.Languages, out.LanguageFrom = slices.Clone(s.Languages), s.LanguageFrom
	}
	return out
}

// dialogueRule is what a card with a second voice says of the text.
const dialogueRule = `With --second-voice, the prompt is the script of two speakers: each turn starts a line as "Name: words", and the first to talk reads with --voice.`

// cloneRules are what a voice's card says of speaking with another voice:
// the recordings and pictures its offers take, and the person's word.
func cloneRules(m catalog.Model) []string {
	var sound catalog.ClipInputs
	var picture catalog.ImageInputs
	for _, of := range m.Offers {
		in := catalog.InputsOf(m, of)
		if in.Audio != nil && in.Audio.Role != catalog.RoleSource && in.Audio.Max > sound.Max {
			sound = *in.Audio
		}
		if in.Images != nil && in.Images.Refs > picture.Refs {
			picture = *in.Images
		}
	}
	var out []string
	if sound.Max > 0 {
		out = append(out, "To speak with a cloned voice, give a recording of it with --clone <file> and leave --voice out. "+
			"The person must confirm first that the voice is theirs or that they may use it (--voice-consent).")
		if sound.Experimental {
			out = append(out, "Cloning on this model is experimental: no run has shown yet that it takes the recording.")
		}
	}
	if sound.Max > 1 {
		out = append(out, fmt.Sprintf("With several recordings, name each in the text as @Audio1 to @Audio%d, in the order given.", sound.Max))
	}
	switch {
	case picture.Refs > 0 && picture.NeedsAudio:
		out = append(out, "A picture of the speaker's scene (--ref) goes only beside a recording.")
	case picture.Refs > 0 && picture.Alone:
		out = append(out, "A picture alone (--ref, without --voice) designs a voice from it.")
	}
	return out
}

// speechRules are the sentences of a voice's card about its text.
func speechRules(m catalog.Model, s *agentapi.CardSpeaking, fields []agentapi.CardField) []string {
	var out []string
	if takesText(m) {
		out = append(out,
			fmt.Sprintf("The prompt is the text the voice reads, at most %d characters.", s.MaxChars),
			fmt.Sprintf("The prices on this card are for a text of %d characters; framy quote prices yours.", speechSample),
		)
	}
	if s.LibraryVoices {
		out = append(out, "--voice takes a voice that framy voices lists for this model, and no other id of the maker's library; to speak with someone's own voice, clone it with their consent.")
	}
	switch s.LanguageFrom {
	case catalog.LanguageText:
		out = append(out, "The model hears the language in the words.")
	case catalog.LanguageVoice:
		out = append(out, "Each voice speaks its own language.")
	}
	if slices.ContainsFunc(fields, func(f agentapi.CardField) bool { return f.Name == agentapi.FieldSecondVoice }) {
		out = append(out, dialogueRule)
	}
	return out
}

// voiceExample is a command that runs a voice model.
func voiceExample(m catalog.Model, inputs []agentapi.CardInput, fields []agentapi.CardField) string {
	id := catalog.ShortIDOf(m)
	if id == "" {
		id = m.ID
	}
	parts := []string{"framy", string(m.Kind)}
	if takesText(m) {
		parts = append(parts, strconv.Quote(speechExample))
	}
	parts = append(parts, "--model", id)
	if !takesText(m) {
		for _, in := range inputs {
			if in.Role == agentapi.RoleSource && in.Media == "audio" {
				parts = append(parts, "--source", "sound.mp3")
				break
			}
		}
	}
	if i := slices.IndexFunc(fields, func(f agentapi.CardField) bool { return f.Name == agentapi.FieldVoice }); i >= 0 {
		voice := "<voice>"
		if len(fields[i].Values) > 0 {
			voice = word(fields[i].Values[0])
		}
		parts = append(parts, "--voice", voice)
	}
	// Any other field the run cannot go without (Dubbing: the language).
	for _, f := range fields {
		if f.Required && f.Name != agentapi.FieldVoice {
			parts = append(parts, flagOf(f.Name), word(standIn(f.Name, f.Values)))
		}
	}
	return strings.Join(parts, " ")
}

// textRefusal refuses what a voice run cannot read: no text, more than one
// run of the model takes, which is bad_value with the most, or a second
// voice for a text that is no dialogue. Audio-to-audio tools without text
// input need no prompt.
func textRefusal(m catalog.Model, text string, fields map[string]any) *refusal {
	if !takesText(m) {
		return nil
	}
	if strings.TrimSpace(text) == "" {
		return badValue("prompt", "a voice run needs the text to read, as its prompt")
	}
	most := catalog.SpeechTextLimit(m)
	if n := utf8.RuneCountInString(text); n > most {
		e := badValue("prompt", fmt.Sprintf("the text is %d characters, and one run of %s takes at most %d: split it into several runs", n, m.ID, most))
		e.body.Max = ptr(float64(most))
		return e
	}
	// A model with no second voice refuses the field itself.
	second := slices.ContainsFunc(m.Offers, func(of catalog.Offer) bool {
		_, ok := of.Params[catalog.SecondVoiceParam]
		return ok
	})
	if second && fields[agentapi.FieldSecondVoice] != nil {
		if err := gemini.Dialogue(text); err != nil {
			return badValue("prompt", "with --second-voice the text is a dialogue of two speakers: "+err.Error())
		}
	}
	return nil
}
