// SPDX-License-Identifier: Apache-2.0
package xai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"mime"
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
// are text to framy. Its voice is any id SpaceXSI knows (a built-in voice's
// name, or a custom voice's id from the console), so the request holds the
// voice to its shape and not to the catalog's list of the 28.
//
// SpaceXSI reports no cost for speech: the answer is the audio and nothing
// else (docs.grok.com, text-to-speech, read 2 December 2026). The cost of a
// run is framy's own sum, the characters of the text sent times
// $0.000015 (speechUSDPerMillion), and every character is counted: the tags,
// the spaces and the line breaks, since SpaceXSI does not say that any is
// free, and a figure that is too low is the one that must not be shown. It is
// counted as Unicode characters, as the estimate counts them
// (internal/price), so what is shown after a run is what was shown before it.

const (
	// speechUSDPerMillion is SpaceXSI's price of speech, $15 a million
	// characters, the descriptor's (catalog/xai.yaml; a test holds the two
	// together).
	speechUSDPerMillion = 15
	// maxSpeechChars is the longest text one request takes.
	maxSpeechChars = 60000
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
// million. The sum of whole numbers is divided once, so the result is the
// float nearest the decimal and never a hair below it.
func speechCost(text string) float64 {
	return float64(int64(utf8.RuneCountInString(text))*speechUSDPerMillion) / 1e6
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
	if len(j.Inputs) > 0 {
		return call{}, refused("%s takes a text and no files", of.ID)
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
	return call{kind: catalog.Speech, path: speechPath, body: body}, nil
}

// speech makes the audio, which comes in the answer. Billed by the
// characters sent, a run that came back broken, empty or withheld is billed
// as the text says, so its cost is kept beside the error.
func (p *Provider) speech(ctx context.Context, key string, c call) (jobs.Outcome, error) {
	resp, err := p.send(ctx, key, http.MethodPost, c.path, c.body)
	if err != nil {
		return jobs.Outcome{}, err
	}
	defer resp.Body.Close()
	limited := http.MaxBytesReader(nil, resp.Body, p.cfg.MaxResponse)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		data, _ := io.ReadAll(io.LimitReader(limited, maxSmall))
		return jobs.Outcome{}, statusError(resp.StatusCode, resp.Header, data, key)
	}
	data, err := io.ReadAll(limited)
	if err != nil {
		// The run was likely paid, so this is not tried again.
		return jobs.Outcome{}, readError(ctx, err, p.cfg.MaxResponse)
	}
	cost := speechCost(c.body["text"].(string))
	out := jobs.Outcome{CostUSD: &cost}
	audio, ct, err := speechAudio(resp.Header.Get("Content-Type"), data, c.body)
	if err != nil {
		out.Err = &jobs.Error{Class: jobs.ProviderFailed, Err: err}
		return out, nil
	}
	out.Results = []jobs.Result{{ContentType: ct, Data: audio}}
	return out, nil
}

// speechAnswer is the JSON SpaceXSI's reference shows for a speech request
// and the guide shows for one that asks for timestamps: the audio in base64.
type speechAnswer struct {
	Audio       string `json:"audio"`
	ContentType string `json:"content_type"`
}

// speechAudio reads the answer: the audio bytes themselves, as the guide
// says, or the JSON envelope the reference shows. framy asks for no
// timestamps, so the bytes are what is expected, but the reference does not
// say so and both are read.
func speechAudio(header string, data []byte, req map[string]any) ([]byte, string, error) {
	mediaType, _, _ := mime.ParseMediaType(header)
	named := ""
	if strings.HasPrefix(mediaType, "audio/") {
		named = mediaType
	}
	if mediaType == "application/json" || (named == "" && len(data) > 0 && data[0] == '{') {
		var a speechAnswer
		if err := json.Unmarshal(data, &a); err != nil || a.Audio == "" {
			return nil, "", errors.New("spacexsi answered with no audio")
		}
		raw, err := base64.StdEncoding.DecodeString(a.Audio)
		if err != nil {
			return nil, "", errors.New("the audio of the answer is not base64")
		}
		data, named = raw, ""
		if strings.HasPrefix(a.ContentType, "audio/") {
			named = a.ContentType
		}
	}
	if len(data) == 0 {
		return nil, "", errors.New("spacexsi answered with no audio")
	}
	// The bytes say what they are; the answer's name and the codec asked
	// for stand in where they do not (storage reads them the same way).
	if ct := http.DetectContentType(data); strings.HasPrefix(ct, "audio/") {
		return data, ct, nil
	}
	if named != "" {
		return data, named, nil
	}
	return data, codecType(req), nil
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
