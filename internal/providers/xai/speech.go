// SPDX-License-Identifier: Apache-2.0
package xai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

// Speech is POST /v1/tts (docs/design.md, Voice). The request names no
// model: the endpoint is the model, grok-voice-tts-1.0 in the catalog.
//
// Its text, the job's prompt, goes as it is, SpaceXSI's tags among it:
// [pause], [laugh], <whisper>…</whisper> are said or acted by the model and
// are text to framy. Its voice is one of SpaceXSI's built-in voices, the
// catalog's list of the 28, in any case; a custom voice of the person's team
// goes only as the job's voice (j.Voice), which they added in framy with
// their word that it is theirs or that they may use it (voices.go).
//
// SpaceXSI reports no cost for speech: the answer is the audio and nothing
// else (docs.grok.com, text-to-speech, read 2 December 2026). The cost of a
// run is framy's own sum, the characters of the text sent times
// $0.000015 (speechUSDPerMillion), and every character is counted: the tags,
// the spaces and the line breaks, since SpaceXSI does not say that any is
// free, and a figure that is too low is the one that must not be shown. It is
// counted as Unicode characters, as the estimate counts them
// (internal/price), so what is shown after a run is what was shown before it.
//
// SpaceXSI does not document whether it bills characters or bytes. framy
// counts characters; if it bills bytes, Cyrillic is billed at twice the
// figure shown. The owner checks one Cyrillic run against the console's
// billing before voice goes live (docs/design.md, Voice).

const (
	// speechUSDPerMillion is SpaceXSI's price of speech, $15 a million
	// characters, the descriptor's (catalog/xai.yaml; a test holds the two
	// together).
	speechUSDPerMillion = 15
	// speechRate is the price of one character. The estimate multiplies the
	// descriptor's rate by the characters (internal/price), and so does the
	// run's cost, by the same float, so the two are the same bits.
	speechRate = speechUSDPerMillion / 1e6
	// maxSpeechChars is the longest text one request takes.
	maxSpeechChars = 60000
	// maxWAVChars is the longest text asked for as WAV, which is not
	// compressed: at the slowest pace 15,000 characters are about 67 MB of
	// audio, where 60,000 would be about 270 MB, more than a worker may hold.
	maxWAVChars = 15000
	// speechPath is under the API root.
	speechPath = "/tts"
)

// Settings of a speech run. The names are OpenRouter's, so one model shows
// the same settings on both of its offers.
const (
	voiceSetting    = "voice"
	languageSetting = "language"
	formatSetting   = "response_format"
	speedSetting    = "speed"
)

// voiceID is the shape of a voice id: a built-in voice's name or a custom
// voice's eight letters and digits, in either case. It keeps a pasted
// string from becoming anything but an id.
var voiceID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// speechCost is the charge of a text in dollars: its characters at $15 a
// million, computed as the estimate computes it, rate times characters, so the
// figure after a run is the figure shown before it, bit for bit. The product
// is never below the exact decimal.
func speechCost(text string) float64 {
	return speechRate * float64(utf8.RuneCountInString(text))
}

// speechRequest builds POST /tts and checks the run against the offer, so a
// run SpaceXSI would refuse is refused before the key is asked for.
func speechRequest(j jobs.Job) (call, error) {
	of := j.Offer
	switch n := utf8.RuneCountInString(j.Prompt); {
	case strings.TrimSpace(j.Prompt) == "":
		return call{}, refused("the text is empty")
	case n > maxSpeechChars:
		return call{}, refused("SpaceXSI reads at most %d characters at a time, and the text has %d", maxSpeechChars, n)
	}
	if err := jobs.CheckVoice(j); err != nil {
		return call{}, err
	}
	if len(j.Inputs) > 0 {
		return call{}, refused("%s takes a text and no files; a custom voice is made in SpaceXSI's console", of.ID)
	}
	body := map[string]any{
		"text": j.Prompt,
		// Required by the API; auto lets the model hear the language.
		"language": "auto",
		"output_format": map[string]any{
			"codec": "mp3",
		},
	}
	for _, name := range slices.Sorted(maps.Keys(j.Settings)) {
		v := j.Settings[name]
		if v == nil {
			continue
		}
		if _, ok := of.Params[name]; !ok {
			return call{}, refused("%s is not a setting of %s", name, of.ID)
		}
		switch name {
		case voiceSetting:
			s, _ := v.(string)
			if !voiceID.MatchString(s) {
				return call{}, refused("%q is not the id of a voice", s)
			}
			// A custom voice's id here would speak with it without the
			// person's word: it goes as the job's voice.
			if !slices.ContainsFunc(of.Params[name].Values, func(x any) bool { b, _ := x.(string); return strings.EqualFold(b, s) }) {
				return call{}, refused("%q is not a voice of SpaceXSI's; add a custom voice in framy to speak with it", s)
			}
			body["voice_id"] = s
		case languageSetting:
			if err := listed(of, name, v); err != nil {
				return call{}, err
			}
			body["language"] = v
		case formatSetting:
			if err := listed(of, name, v); err != nil {
				return call{}, err
			}
			body["output_format"] = map[string]any{"codec": v}
		case speedSetting:
			p := of.Params[name]
			f, ok := number(v)
			if !ok || p.Min == nil || p.Max == nil || f < *p.Min || f > *p.Max {
				return call{}, refused("%s=%v is not allowed for %s", name, v, of.ID)
			}
			body["speed"] = f
		default:
			return call{}, refused("framy does not send %s to SpaceXSI's speech yet", name)
		}
	}
	if j.Voice != nil {
		// A custom voice of the person's team, checked when it was added.
		switch {
		case body["voice_id"] != nil:
			return call{}, refused("the run names a voice of SpaceXSI's and a custom voice of the person's; it speaks with one")
		case !IsCustomVoiceID(j.Voice.ProviderVoiceID):
			return call{}, refused("the person's voice has no id SpaceXSI knows")
		}
		body["voice_id"] = j.Voice.ProviderVoiceID
	}
	if f, _ := body["output_format"].(map[string]any); f["codec"] == "wav" {
		if n := utf8.RuneCountInString(j.Prompt); n > maxWAVChars {
			return call{}, refused("a text of %d characters is too long for WAV, which is not compressed: at most %d, or ask for MP3, which takes up to %d", n, maxWAVChars, maxSpeechChars)
		}
	}
	return call{kind: catalog.Speech, path: speechPath, body: body}, nil
}

// speech makes the audio, which comes in the answer. Billed by the
// characters sent, a run that came back broken, empty, too large or cut off
// is billed as the text says, so its cost is kept beside the error.
func (p *Provider) speech(ctx context.Context, key string, c call) (jobs.Outcome, error) {
	resp, err := p.sendAccepting(ctx, key, http.MethodPost, c.path, c.body, speechAccept)
	if err != nil {
		return jobs.Outcome{}, err
	}
	defer resp.Body.Close()
	limit := min(p.cfg.MaxResponse, maxSpeechResponse)
	limited := http.MaxBytesReader(nil, resp.Body, limit)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		data, _ := io.ReadAll(io.LimitReader(limited, maxSmall))
		return jobs.Outcome{}, statusError(resp.StatusCode, resp.Header, data, key)
	}
	// The run was accepted, so it is billed whatever comes of the answer.
	cost := speechCost(c.body["text"].(string))
	out := jobs.Outcome{CostUSD: &cost}
	audio, ct, err := readSpeech(limited, resp.ContentLength, resp.Header.Get("Content-Type"), c.body)
	if err != nil {
		out.Err = speechError(ctx, err, limit)
		return out, nil
	}
	out.Results = []jobs.Result{{ContentType: ct, Data: audio}}
	return out, nil
}

// speechAccept is what /v1/tts is asked for: the audio, or the JSON that
// carries it, which the reference shows.
const speechAccept = "audio/mpeg, audio/wav, application/json;q=0.5"

// speechError is the error of a paid run whose answer could not be used. A
// run is not tried again: nothing here is retryable. Cut short by the
// deadline or a stop, it has the class the queue gives those.
func speechError(ctx context.Context, err error, limit int64) *jobs.Error {
	var bad *badAnswer
	switch {
	case errors.As(err, &bad):
		return &jobs.Error{Class: jobs.ProviderFailed, Err: err}
	case ctx.Err() != nil:
		class := jobs.Interrupted
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			class = jobs.Timeout
		}
		return &jobs.Error{Class: class, Err: fmt.Errorf("read the answer of spacexsi: %w", err)}
	}
	var pe *jobs.Error
	if errors.As(readError(ctx, err, limit), &pe) {
		return pe
	}
	return &jobs.Error{Class: jobs.ProviderFailed, Err: err}
}

// codecType is the media type of the codec a request asked for.
func codecType(req map[string]any) string {
	f, _ := req["output_format"].(map[string]any)
	switch f["codec"] {
	case "wav":
		return "audio/wav"
	case "pcm":
		return "audio/L16"
	}
	return "audio/mpeg"
}
