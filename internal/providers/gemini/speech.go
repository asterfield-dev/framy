// SPDX-License-Identifier: Apache-2.0
package gemini

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// Settings of a voice run, named as OpenRouter names the same ones where it
// has them (docs/design.md, Voice), so one model's two offers take the same
// settings.
const (
	voiceSetting        = "voice"
	secondVoiceSetting  = "second_voice"
	instructionsSetting = "instructions"

	// maxDirection bounds a style: Google asks for it short, since a long
	// persona drifts, and it is billed as input.
	maxDirection = 500
	// maxSpeakerName bounds the name of a speaker in a script.
	maxSpeakerName = 32
	// maxSpeakerWords bounds it in words: a longer start of a line is a
	// sentence with a colon in it.
	maxSpeakerWords = 3
	// pcmRate is the rate of the sound Gemini TTS makes: 24 kHz, mono,
	// 16 bits (the guide's "Audio output formats").
	pcmRate = 24000
)

// A voice is spoken, not read: Google's guide has the text read aloud
// verbatim, tags such as <laugh> and the angle-bracketed ones included.
//
// speakerLine is one turn of a two-speaker script: "Name: words", or
// "Name (how to say it): words" or "Name [how to say it]: words" for a style
// of that turn alone (Google's own CLI writes the second). The name is a plain
// label of at most maxSpeakerWords words, and the colon after it is followed
// by a space or ends the line, so "We meet at 10:30 sharp." and
// "http://x.y: foo" are words and not a speaker; a colon later in the line
// belongs to the words.
var speakerLine = regexp.MustCompile(`^\s*([\p{L}\p{N}][\p{L}\p{N} _.'-]*?)\s*(?:[(\[]([^()\[\]]*)[)\]])?\s*:(?:\s+(.*)|$)`)

// speechPlan is a voice run that framy has checked before anything is paid.
type speechPlan struct {
	model string
	// turns are what is said, in order; one for a single voice, which may
	// hold the whole text.
	turns []turn
	// voices are the speakers' voices: one, or two for a dialogue, in the
	// order the speakers first talk.
	voices []string
	// dialogue: the run has two speakers, and every turn is annotated with
	// who says it.
	dialogue bool
}

type turn struct {
	speaker string
	text    string
	style   string
}

// speechFor checks a voice run against the offer's descriptor. What framy
// can tell is wrong comes back as refused, so nothing is paid for it.
func speechFor(j jobs.Job) (speechPlan, error) {
	of := j.Offer
	if of.ProviderModelID == "" {
		return speechPlan{}, refused("the offer %s has no model id", j.OfferID)
	}
	if strings.TrimSpace(j.Prompt) == "" {
		return speechPlan{}, refused("the text is empty")
	}
	if err := jobs.CheckVoice(j); err != nil {
		return speechPlan{}, err
	}
	if len(j.Inputs) > 0 {
		return speechPlan{}, refused("%s takes no files, only the text; a voice of the person's is made first (voices)", of.ID)
	}
	var voice, second, direction string
	for _, name := range slices.Sorted(maps.Keys(j.Settings)) {
		v := j.Settings[name]
		if v == nil {
			continue
		}
		param, listed := of.Params[name]
		if !listed {
			return speechPlan{}, refused("%s is not a setting of %s", name, of.ID)
		}
		if !accepts(param, v) {
			return speechPlan{}, refused("%s=%v is not allowed for %s", name, v, of.ID)
		}
		s, _ := v.(string)
		switch name {
		case voiceSetting:
			voice = s
		case secondVoiceSetting:
			second = s
		case instructionsSetting:
			direction = strings.TrimSpace(s)
			if utf8.RuneCountInString(direction) > maxDirection {
				return speechPlan{}, refused("the instructions are longer than %d characters; Google asks for a short style", maxDirection)
			}
		default:
			return speechPlan{}, refused("framy does not send %s to Gemini yet", name)
		}
	}
	if j.Voice != nil {
		// A voice of the person's, kept in their key's project.
		switch {
		case voice != "":
			return speechPlan{}, refused("the run names a voice of the model's and one of the person's; it speaks with one")
		case second != "":
			return speechPlan{}, refused("Google speaks a dialogue with its own voices only, not with a voice of the person's")
		case !IsVoiceID(j.Voice.ProviderVoiceID):
			return speechPlan{}, refused("the person's voice has no id Gemini knows")
		}
		voice = j.Voice.ProviderVoiceID
	}
	if voice == "" {
		return speechPlan{}, refused("the run names no voice, and Gemini has none of its own to speak with")
	}
	p := speechPlan{model: of.ProviderModelID, voices: []string{voice}}
	if second == "" {
		p.turns = []turn{{text: j.Prompt, style: direction}}
		return p, nil
	}
	turns, err := script(j.Prompt, direction)
	if err != nil {
		return speechPlan{}, err
	}
	p.dialogue, p.turns, p.voices = true, turns, []string{voice, second}
	return p, nil
}

// Dialogue says whether text reads as the script of two speakers, as a run
// with a second voice takes it: what the adapter would refuse, said before a
// price is given.
func Dialogue(text string) error {
	_, err := script(text, "")
	var je *jobs.Error
	if errors.As(err, &je) {
		return je.Err
	}
	return err
}

// script reads a two-speaker text into turns. Each line that starts with
// "Name:" begins a turn; a line without a name goes on with the turn before
// it. The first speaker to talk is the one of voice, the second of
// second_voice, and Google takes exactly two. Names are the same speaker
// whatever their case, and Google is given the first spelling. A turn takes
// the style in its own brackets, else direction.
func script(text, direction string) ([]turn, error) {
	var turns []turn
	var order []string
	for n, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if m := speakerLine.FindStringSubmatch(line); m != nil &&
			utf8.RuneCountInString(m[1]) <= maxSpeakerName && len(strings.Fields(m[1])) <= maxSpeakerWords {
			name := m[1]
			i := slices.IndexFunc(order, func(o string) bool { return strings.EqualFold(o, name) })
			if i < 0 {
				if len(order) == 2 {
					return nil, refused("a dialogue has two speakers, and line %d brings a third, %q; a line that starts with a word and a colon is read as a speaker, so a line that goes on with the turn before must not", n+1, name)
				}
				order = append(order, name)
				i = len(order) - 1
			}
			style := cmp.Or(strings.TrimSpace(m[2]), direction)
			turns = append(turns, turn{speaker: order[i], text: strings.TrimSpace(m[3]), style: style})
			continue
		}
		if len(turns) == 0 {
			return nil, refused("a dialogue starts with a line of the form %q", "Name: words")
		}
		last := &turns[len(turns)-1]
		last.text += "\n" + line
	}
	if len(order) != 2 {
		return nil, refused("a dialogue needs lines of two speakers, and the text has %d", len(order))
	}
	for _, t := range turns {
		if strings.TrimSpace(t.text) == "" {
			return nil, refused("%s has a turn with no words", t.speaker)
		}
	}
	return turns, nil
}

// speechRequest is the body of a voice run on POST /interactions. Google's
// guide wraps the text in a user_input step whose content holds one text
// per turn, each with its speech_metadata; the sound comes back in the
// answer, so nothing is stored (Store false) and nothing runs in the
// background.
type speechRequest struct {
	Model            string          `json:"model"`
	Input            []speechStep    `json:"input"`
	ResponseFormat   responseFormat  `json:"response_format"`
	GenerationConfig speechGenConfig `json:"generation_config"`
	Store            bool            `json:"store"`
}

type speechStep struct {
	Type    string       `json:"type"`
	Content []speechText `json:"content"`
}

type speechText struct {
	Type        string           `json:"type"`
	Text        string           `json:"text"`
	Annotations []speechMetadata `json:"annotations,omitempty"`
}

// speechMetadata is the speaker of a turn and the style it is said in.
type speechMetadata struct {
	Type    string `json:"type"`
	Speaker string `json:"speaker,omitempty"`
	Style   string `json:"style,omitempty"`
}

type speechGenConfig struct {
	// SpeechConfig is a list of one voice for a single speaker, and an
	// object of speakers for a dialogue: the two forms of the guide.
	SpeechConfig any `json:"speech_config"`
}

type voiceChoice struct {
	Voice string `json:"voice"`
}

type speakerVoice struct {
	Speaker string `json:"speaker"`
	Voice   string `json:"voice"`
}

type speakers struct {
	Speakers []speakerVoice `json:"speakers"`
}

// body builds the request of a checked voice run. WAV is asked for by name
// (the unary default), so a player takes the file as it is; a sound that
// comes as raw PCM is wrapped on the way in (sound).
func (p speechPlan) body() ([]byte, error) {
	r := speechRequest{
		Model:          p.model,
		ResponseFormat: responseFormat{Type: "audio", MimeType: "audio/wav"},
	}
	content := make([]speechText, 0, len(p.turns))
	for _, t := range p.turns {
		item := speechText{Type: "text", Text: t.text}
		if t.speaker != "" || t.style != "" {
			item.Annotations = []speechMetadata{{Type: "speech_metadata", Speaker: t.speaker, Style: t.style}}
		}
		content = append(content, item)
	}
	r.Input = []speechStep{{Type: "user_input", Content: content}}
	if p.dialogue {
		// The names of the speakers in the order they first talk, each with
		// its voice.
		var sp []speakerVoice
		for _, t := range p.turns {
			if !slices.ContainsFunc(sp, func(s speakerVoice) bool { return s.Speaker == t.speaker }) {
				sp = append(sp, speakerVoice{Speaker: t.speaker, Voice: p.voices[len(sp)]})
			}
		}
		r.GenerationConfig.SpeechConfig = speakers{Speakers: sp}
	} else {
		r.GenerationConfig.SpeechConfig = []voiceChoice{{Voice: p.voices[0]}}
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return nil, &jobs.Error{Class: jobs.Internal, Err: err}
	}
	return raw, nil
}

// speak runs a voice: one synchronous call that answers with the sound.
func (p *Provider) speak(ctx context.Context, j jobs.Job) (jobs.Submission, error) {
	pl, err := speechFor(j)
	if err != nil {
		return jobs.Submission{}, err
	}
	key, err := p.key(ctx, j)
	if err != nil {
		return jobs.Submission{}, err
	}
	body, err := pl.body()
	if err != nil {
		return jobs.Submission{}, err
	}
	raw, err := p.do(ctx, key, http.MethodPost, "/interactions", body, p.cfg.MaxResponse)
	if err != nil {
		return jobs.Submission{}, err
	}
	out := speechOutcome(j.Offer, raw, key)
	return jobs.Submission{Outcome: &out}, nil
}

// speechOutcome reads the 200 of a voice run. The cost is the tokens the
// answer reports, text in and audio out, at the offer's rates; with no
// usage, or usage that holds no output, it is nil and the job keeps its
// estimate, which is labelled as one.
func speechOutcome(of catalog.Offer, raw []byte, key string) jobs.Outcome {
	var r interaction
	if err := json.Unmarshal(raw, &r); err != nil {
		// The run was likely paid, so this is not tried again.
		return jobs.Outcome{Err: &jobs.Error{Class: jobs.ProviderFailed, Err: fmt.Errorf("read the answer of gemini: %w", err)}}
	}
	out := jobs.Outcome{CostUSD: cost(pricesOf(of), r.Usage)}
	m := collect(r, "audio")
	if len(m.media) == 0 {
		out.Err = noResult(r, raw, m.text, key, catalog.Speech)
		return out
	}
	if !trustworthy(r.Usage) {
		out.CostUSD = nil
	}
	// Google's SDK takes the last sound of the answer.
	res, err := sound(m.media[len(m.media)-1])
	if err != nil {
		// The run is billed in full, so the cost stays.
		out.Err = &jobs.Error{Class: jobs.ProviderFailed, Err: fmt.Errorf("the audio of the answer: %w", err)}
		return out
	}
	out.Results = []jobs.Result{res}
	return out
}

// sound decodes the audio of an answer into a file a player opens. A WAV is
// kept as it is, raw PCM is given a WAV header (Gemini's PCM is 16-bit
// little-endian, mono, 24 kHz unless the type says another rate), and any
// other sound keeps the type Google named, which storage checks against the
// bytes.
func sound(b block) (jobs.Result, error) {
	data := b.Data.Data
	switch {
	case b.Data.Err != nil:
		return jobs.Result{}, b.Data.Err
	case len(data) == 0 && b.URI != "":
		// A Files API link needs the key to open; the sink has none.
		return jobs.Result{}, errors.New("the audio came as a link, not as data")
	case len(data) == 0:
		return jobs.Result{}, errors.New("an audio with no data")
	}
	if bytes.HasPrefix(data, []byte("RIFF")) && len(data) >= 12 && string(data[8:12]) == "WAVE" {
		return jobs.Result{ContentType: "audio/wav", Data: data}, nil
	}
	mime, params, _ := strings.Cut(strings.ToLower(strings.TrimSpace(b.MimeType)), ";")
	mime = strings.TrimSpace(mime)
	switch mime {
	case "audio/l16", "audio/pcm", "audio/raw", "audio/x-raw":
		rate, channels := pcmRate, 1
		for _, kv := range strings.Split(params, ";") {
			k, v, _ := strings.Cut(strings.TrimSpace(kv), "=")
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
				switch strings.TrimSpace(k) {
				case "rate":
					rate = n
				case "channels":
					channels = n
				}
			}
		}
		if rate > 192000 || channels > 8 {
			return jobs.Result{}, fmt.Errorf("a sound of %d Hz and %d channels is not one Gemini makes", rate, channels)
		}
		return jobs.Result{ContentType: "audio/wav", Data: wav(data, rate, channels)}, nil
	}
	if strings.HasPrefix(mime, "audio/") {
		return jobs.Result{ContentType: mime, Data: data}, nil
	}
	if t := http.DetectContentType(data); strings.HasPrefix(t, "audio/") {
		return jobs.Result{ContentType: t, Data: data}, nil
	}
	return jobs.Result{}, fmt.Errorf("the answer holds %q, not a sound", mime)
}

// wav puts a RIFF header on 16-bit little-endian PCM. A half sample at the
// end is dropped.
func wav(pcm []byte, rate, channels int) []byte {
	pcm = pcm[:len(pcm)&^1]
	var b bytes.Buffer
	b.Grow(44 + len(pcm))
	le := binary.LittleEndian
	w := func(v any) { _ = binary.Write(&b, le, v) }
	b.WriteString("RIFF")
	w(uint32(36 + len(pcm)))
	b.WriteString("WAVEfmt ")
	w(uint32(16))
	w(uint16(1)) // PCM
	w(uint16(channels))
	w(uint32(rate))
	w(uint32(rate * channels * 2))
	w(uint16(channels * 2))
	w(uint16(16))
	b.WriteString("data")
	w(uint32(len(pcm)))
	b.Write(pcm)
	return b.Bytes()
}
