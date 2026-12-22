// SPDX-License-Identifier: Apache-2.0
package elevenlabs

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/asterfield-dev/framy/internal/jobs"
)

// A voice (docs/design.md, Voice) is POST /v1/text-to-speech/{voice_id}, or
// POST /v1/text-to-dialogue when the run names a second voice. Both answer
// with the audio, and bill the characters of the text at the model's rate.
//
// A text is read aloud as it is, ElevenLabs' audio tags among it: [whispers]
// and [laughs] are acted by the v3 and v4 models and are text to framy.

const (
	// defaultVoice is George, the voice a run with none speaks with.
	defaultVoice = "JBFqnCBsd6RMkjVDRZzb"
	// maxSpeakerName and maxSpeakerWords bound the name of a speaker in a
	// script, as Gemini's adapter bounds it, so one script reads the same on
	// both offers.
	maxSpeakerName  = 32
	maxSpeakerWords = 3
)

// Settings of a voice run, named as the descriptor names them.
const (
	languageSetting = "language"
	formatSetting   = "response_format"
	seedSetting     = "seed"
	normSetting     = "apply_text_normalization"
)

// voiceNames are the library's premade voices by the first names OpenRouter
// gives them, in lowercase, with their ids at ElevenLabs (docs/research/voice/
// elevenlabs.md, read from GET /v1/voices on 2 December 2026). A voice a run
// names that is not here is an id.
var voiceNames = map[string]string{
	"roger":   "CwhRBWXzGAHq8TQ4Fs17",
	"sarah":   "EXAVITQu4vr4xnSDxMaL",
	"laura":   "FGY2WhTYpPnrIDTdsKH5",
	"charlie": "IKne3meq5aSn9XLyUdCD",
	"george":  "JBFqnCBsd6RMkjVDRZzb",
	"callum":  "N2lVS1w4EtoT3dr4eOWO",
	"river":   "SAz9YHcvj6GT2YYXdXww",
	"harry":   "SOYHLrjzK2X1ezoPC6cr",
	"liam":    "TX3LPaxmHKxFdv7VOQHJ",
	"alice":   "Xb7hH8MSUJpSbSDYk0k2",
	"matilda": "XrExE9yKIg1WjnnlVkGX",
	"will":    "bIHbv24MWmeRgasZH58o",
	"jessica": "cgSgspJ2msm6clMCkdW9",
	"eric":    "cjVigY5qzO86Huf0OWal",
	"bella":   "hpp4J3VqNfWAUOO0d1Us",
	"chris":   "iP95p4xoKVk53GoZ742B",
	"brian":   "nPczCjzI2devNBz1zQrb",
	"daniel":  "onwK4e9ZLuTAKqWW03F9",
	"lily":    "pFZP5JQG7iQjIQuC4Bku",
	"adam":    "pNInz6obpgDQGcFmaJgB",
	"bill":    "pqHfZKP75CvOlQylNhV4",
}

// format is a file type a run asks for, and the output_format that makes it.
type format struct {
	output      string
	contentType string
}

var formats = map[string]format{
	"mp3":  {output: "mp3_44100_128", contentType: "audio/mpeg"},
	"wav":  {output: "wav_24000", contentType: "audio/wav"},
	"opus": {output: "opus_48000_128", contentType: "audio/ogg"},
}

// ttsSpec is what a text-to-speech model takes. Its price is a rate per
// character, the descriptor's (catalog/elevenlabs.yaml; a test holds the two
// together), and ElevenLabs refuses a field its model has no use for, so each
// carries only its own.
type ttsSpec struct {
	rate float64
	// language: the model takes language_code. Multilingual v2 and Flash v2
	// read the language from the text.
	language bool
	// dialogue: the model speaks a script of two voices.
	dialogue bool
	// voiceSettings are the fields of voice_settings it has.
	voiceSettings []string
	// tags: the model reads audio tags, so the style of a script's turn goes
	// in front of it as one.
	tags bool
}

var ttsModels = map[string]ttsSpec{
	modelV4:       {rate: 0.00008, language: true, dialogue: true, tags: true, voiceSettings: []string{"stability", "similarity_boost"}},
	modelV4Turbo:  {rate: 0.00004, language: true, tags: true, voiceSettings: []string{"stability", "similarity_boost"}},
	modelV3:       {rate: 0.00008, language: true, dialogue: true, tags: true, voiceSettings: []string{"stability"}},
	modelFlashV25: {rate: 0.00004, language: true, voiceSettings: []string{"stability", "similarity_boost", "speed"}},
	modelFlashV2:  {rate: 0.00004, voiceSettings: []string{"stability", "similarity_boost", "speed"}},
	modelMultiV2:  {rate: 0.00008, voiceSettings: []string{"stability", "similarity_boost", "style", "use_speaker_boost", "speed"}},
}

// elevenLang maps BCP 47 language tags to the ISO 639-1 codes ElevenLabs expects.
func elevenLang(code string) string {
	if strings.EqualFold(code, "nb") {
		return "no"
	}
	return code
}

// effectSettings are the settings that make audio_effects.
var effectSettings = []string{"audio_filter", "audio_space", "audio_bg", "audio_distance", "audio_reverb", "audio_pan"}

// voiceRun is what the settings of a voice run say, read once.
type voiceRun struct {
	voice, second string
	format        format
	language      string
	norm          string
	seed          *int
	// settings are the voice_settings the model has, as set.
	settings map[string]any
	effects  map[string]any
	// noise is remove_background_noise, set only for a voice changer.
	noise *bool
	// changer are Voice Changer v2's controls, as set.
	changer map[string]any
}

// readVoiceRun reads the settings of a run that takes the names in allowed:
// the voice ones of ttsSpec.voiceSettings, and the rest of the common ones.
func readVoiceRun(j jobs.Job, allowed []string) (voiceRun, error) {
	r := voiceRun{format: formats["mp3"], settings: map[string]any{}, changer: map[string]any{}}
	fx := map[string]any{}
	err := settingsOf(j, nil, func(name string, v any) error {
		switch name {
		case voiceSetting:
			r.voice = text(v)
		case secondVoiceParam:
			r.second = text(v)
		case languageSetting:
			if s := text(v); s != "" && !strings.EqualFold(s, "auto") {
				r.language = s
			}
		case formatSetting:
			f, ok := formats[text(v)]
			if !ok {
				return refused("%v is not a file type framy asks ElevenLabs for", v)
			}
			r.format = f
		case seedSetting:
			n, _ := wholeNumber(v)
			r.seed = &n
		case normSetting:
			r.norm = text(v)
		case "remove_background_noise":
			b, _ := v.(bool)
			r.noise = &b
		default:
			if slices.Contains(effectSettings, name) {
				fx[name] = v
				return nil
			}
			if _, ok := changerDefaults[name]; ok {
				r.changer[name] = v
				return nil
			}
			if !slices.Contains(allowed, name) {
				return refused("framy does not send %s to ElevenLabs for %s", name, j.Offer.ID)
			}
			r.settings[name] = v
		}
		return nil
	})
	if err != nil {
		return voiceRun{}, err
	}
	r.effects = audioEffects(fx)
	return r, nil
}

// audioEffects is the audio_effects object of the settings, or nil when every
// effect is at its default: ElevenLabs processes only what is asked.
func audioEffects(s map[string]any) map[string]any {
	out := map[string]any{}
	if v := text(s["audio_filter"]); v != "" && v != "none" {
		out["filter_preset_id"] = v
	}
	if v := text(s["audio_space"]); v != "" && v != "none" {
		out["environment_id"] = v
	}
	if v := text(s["audio_bg"]); v != "" && v != "none" {
		out["background_noise_id"] = v
	}
	if f, ok := floatNumber(s["audio_distance"]); ok && f > 0 {
		out["distance"] = f
	}
	if f, ok := floatNumber(s["audio_pan"]); ok && f != 0 {
		out["pan"] = f
	}
	if len(out) == 0 {
		return nil
	}
	// The send level goes only with a space to send the voice to.
	if _, ok := out["environment_id"]; ok {
		if f, ok := floatNumber(s["audio_reverb"]); ok {
			out["send_level"] = f
		}
	}
	return out
}

// voiceID finds the id a voice speaks with: the person's own, which they
// added in framy with their word for it, else the run's setting, which is one
// of the premade names or an id of a voice in the account.
func voiceID(of string, stored *jobs.Voice, set string) (string, error) {
	if stored != nil {
		if !voiceIDPattern.MatchString(stored.ProviderVoiceID) {
			return "", refused("the person's voice has no id ElevenLabs knows")
		}
		return stored.ProviderVoiceID, nil
	}
	return namedVoice(of, set)
}

func namedVoice(of, set string) (string, error) {
	set = strings.TrimSpace(set)
	if set == "" {
		return defaultVoice, nil
	}
	if id, ok := voiceNames[strings.ToLower(set)]; ok {
		return id, nil
	}
	if !voiceIDPattern.MatchString(set) {
		return "", refused("%q is not the id of a voice, and %s has no premade voice of that name", set, of)
	}
	return set, nil
}

// speechPlan checks a voice run against the offer's descriptor and builds its
// request. What framy can tell is wrong comes back as refused, so nothing is
// sent for it.
func speechPlan(j jobs.Job) (plan, error) {
	switch j.Offer.ProviderModelID {
	case modelSTSv2, modelSTSMulti, modelSTSEnglish:
		return convertPlan(j)
	case modelIsolation:
		return isolatePlan(j)
	case modelDubbing, modelDubbingV2:
		return dubPlan(j)
	}
	spec, ok := ttsModels[j.Offer.ProviderModelID]
	if !ok {
		return plan{}, refused("the offer %s names no model framy knows at ElevenLabs", j.OfferID)
	}
	return ttsPlan(j, spec)
}

func ttsPlan(j jobs.Job, spec ttsSpec) (plan, error) {
	of := j.Offer
	if strings.TrimSpace(j.Prompt) == "" {
		return plan{}, refused("the text is empty")
	}
	if err := jobs.CheckVoice(j); err != nil {
		return plan{}, err
	}
	if len(j.Inputs) > 0 {
		return plan{}, refused("%s takes a text and no files; a voice of the person's is made first (voices)", of.ID)
	}
	r, err := readVoiceRun(j, spec.voiceSettings)
	if err != nil {
		return plan{}, err
	}
	if r.language != "" && !spec.language {
		return plan{}, refused("%s reads the language from the text and takes no language", of.ID)
	}
	if r.second != "" && !spec.dialogue {
		return plan{}, refused("%s does not speak a dialogue", of.ID)
	}
	voice, err := voiceID(of.ID, j.Voice, r.voice)
	if err != nil {
		return plan{}, err
	}
	query := "?output_format=" + url.QueryEscape(r.format.output)
	pl := plan{op: opSpeak, model: of.ProviderModelID, outType: r.format.contentType, rate: spec.rate}
	body := map[string]any{"model_id": of.ProviderModelID}
	if r.language != "" {
		body["language_code"] = elevenLang(r.language)
	}
	if r.seed != nil {
		body["seed"] = *r.seed
	}
	if r.norm != "" {
		body["apply_text_normalization"] = r.norm
	}
	if r.effects != nil {
		body["audio_effects"] = r.effects
	}
	chars := utf8.RuneCountInString(j.Prompt)
	if r.second == "" {
		body["text"] = j.Prompt
		if len(r.settings) > 0 {
			body["voice_settings"] = r.settings
		}
		pl.path = "/v1/text-to-speech/" + url.PathEscape(voice) + query
	} else {
		second, err := namedVoice(of.ID, r.second)
		if err != nil {
			return plan{}, err
		}
		turns, err := script(j.Prompt)
		if err != nil {
			return plan{}, err
		}
		chars = 0
		inputs := make([]any, 0, len(turns))
		for _, t := range turns {
			line := t.text
			if t.style != "" && spec.tags {
				line = "[" + t.style + "] " + line
			}
			chars += utf8.RuneCountInString(line)
			id := voice
			if t.speaker == 1 {
				id = second
			}
			inputs = append(inputs, map[string]any{"text": line, "voice_id": id})
		}
		body["inputs"] = inputs
		// A dialogue has its own settings: stability, and similarity for the
		// similarity_boost of a single voice.
		ds := map[string]any{}
		if v, ok := r.settings["stability"]; ok {
			ds["stability"] = v
		}
		if v, ok := r.settings["similarity_boost"]; ok {
			ds["similarity"] = v
		}
		if len(ds) > 0 {
			body["settings"] = ds
		}
		pl.path = "/v1/text-to-dialogue" + query
	}
	pl.json = body
	cost := spec.rate * float64(chars)
	pl.cost = &cost
	return pl, nil
}

// A script is read as Gemini's adapter reads one, so a text that is a
// dialogue on one offer is a dialogue on the other: each line that starts with
// "Name:" begins a turn, "Name (how to say it): words" or "Name [how]: words"
// gives the turn a style, and a line without a name goes on with the turn
// before it. The name is a plain label of at most maxSpeakerWords words, and
// the colon after it is followed by a space or ends the line, so "We meet at
// 10:30 sharp." and "http://x.y: foo" are words and not a speaker.
var speakerLine = regexp.MustCompile(`^\s*([\p{L}\p{N}][\p{L}\p{N} _.'-]*?)\s*(?:[(\[]([^()\[\]]*)[)\]])?\s*:(?:\s+(.*)|$)`)

type turn struct {
	// speaker is 0 for the speaker who talks first, 1 for the other.
	speaker int
	text    string
	style   string
}

// script reads a two-speaker text into turns. The first speaker to talk is
// the one of voice, the second of second_voice; ElevenLabs is given the
// voices, never the names, and the same name in another case is the same
// speaker.
func script(text string) ([]turn, error) {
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
			turns = append(turns, turn{speaker: i, text: strings.TrimSpace(m[3]), style: strings.TrimSpace(m[2])})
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
			return nil, refused("%s has a turn with no words", order[t.speaker])
		}
	}
	return turns, nil
}

// speak runs a voice: one call that answers with the audio.
func (p *Provider) speak(ctx context.Context, base, key string, pl plan) (jobs.Submission, error) {
	req, err := jsonRequest(http.MethodPost, pl.path, pl.json)
	if err != nil {
		return jobs.Submission{}, err
	}
	out, err := p.audio(ctx, base, key, req, pl)
	if err != nil {
		return jobs.Submission{}, err
	}
	return jobs.Submission{Outcome: &out}, nil
}

// audio sends a call that answers with sound. The audio is the answer, so
// once ElevenLabs took the run it is billed whatever comes of the body: a body
// that broke off, was empty or was too large ends the run with its cost kept.
func (p *Provider) audio(ctx context.Context, base, key string, req request, pl plan) (jobs.Outcome, error) {
	req.accept = "audio/*, application/json;q=0.5"
	resp, err := p.send(ctx, base, key, req)
	if err != nil {
		return jobs.Outcome{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, maxSmall))
		return jobs.Outcome{}, statusError(resp.StatusCode, resp.Header, data, key)
	}
	out := jobs.Outcome{CostUSD: pl.cost}
	if n, ok := billedCharacters(resp.Header); ok && pl.rate > 0 {
		// What ElevenLabs says it billed is the truer count: it reads the
		// text as it was normalised, not as framy counted it.
		cost := pl.rate * float64(n)
		out.CostUSD = &cost
	}
	if mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mt == "application/json" || mt == "text/html" {
		out.Err = &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("elevenlabs answered with text, not sound")}
		return out, nil
	}
	limit := p.cfg.MaxResponse
	data, err := io.ReadAll(http.MaxBytesReader(nil, resp.Body, limit))
	switch {
	case err != nil:
		out.Err = soundError(ctx, err, limit)
	case len(data) == 0:
		out.Err = &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("elevenlabs answered with no sound")}
	default:
		out.Results = []jobs.Result{{ContentType: cmp.Or(pl.outType, "audio/mpeg"), Data: data}}
	}
	return out, nil
}

// billedCharacters reads the character-cost header of a voice answer: a
// positive whole number, else not usable.
func billedCharacters(h http.Header) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(h.Get("character-cost")))
	return n, err == nil && n > 0
}

// soundError is the error of a run whose answer could not be used. Cut short
// by the deadline or a stop, it has the class the queue gives those.
func soundError(ctx context.Context, err error, limit int64) *jobs.Error {
	if ctx.Err() != nil {
		class := jobs.Interrupted
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			class = jobs.Timeout
		}
		return &jobs.Error{Class: class, Err: fmt.Errorf("read the answer of elevenlabs: %w", err)}
	}
	var pe *jobs.Error
	if errors.As(readError(ctx, err, limit), &pe) {
		return pe
	}
	return &jobs.Error{Class: jobs.ProviderFailed, Err: err}
}
