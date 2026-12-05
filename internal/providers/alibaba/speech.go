// SPDX-License-Identifier: Apache-2.0
package alibaba

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

const (
	// speechRate is $0.20 per 10,000 characters (Alibaba International list
	// price for qwen-audio-3.0-tts-plus, catalog/alibaba.yaml).
	speechRate     = 0.00002
	maxSpeechChars = 20000
)

var voiceIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

type speechAnswer struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Output  struct {
		Audio struct {
			URL string `json:"url"`
		} `json:"audio"`
	} `json:"output"`
	Usage *struct {
		Characters int `json:"characters"`
	} `json:"usage"`
}

func speechRequest(j jobs.Job, model string) (call, error) {
	of := j.Offer
	if strings.TrimSpace(j.Prompt) == "" {
		return call{}, refused("the text is empty")
	}
	if n := len([]rune(j.Prompt)); n > maxSpeechChars {
		return call{}, refused("Alibaba reads at most %d characters at a time, and the text has %d", maxSpeechChars, n)
	}
	if err := jobs.CheckVoice(j); err != nil {
		return call{}, err
	}
	if len(j.Inputs) > 0 {
		return call{}, refused("%s takes text and no files", of.ID)
	}
	voice := "longanlingxin"
	format := "mp3"
	params := map[string]any{
		"voice":  voice,
		"format": format,
	}
	for _, name := range slices.Sorted(maps.Keys(j.Settings)) {
		v := j.Settings[name]
		if v == nil {
			continue
		}
		if err := listed(of, name, v); err != nil {
			return call{}, err
		}
		switch name {
		case "voice":
			s := fmt.Sprint(v)
			if !voiceIDPattern.MatchString(s) {
				return call{}, refused("voice %q is not a usable Alibaba voice id", s)
			}
			voice = s
			params["voice"] = s
		case "response_format":
			format = fmt.Sprint(v)
			params["format"] = format
		case "speed":
			rate, _ := floatNumber(v)
			params["rate"] = rate
		case "instructions":
			if s := strings.TrimSpace(fmt.Sprint(v)); s != "" {
				params["instruction"] = s
			}
		default:
			return call{}, refused("framy cannot send %s to Alibaba yet", name)
		}
	}
	if j.Voice != nil && j.Voice.ProviderVoiceID != "" {
		params["voice"] = j.Voice.ProviderVoiceID
	}
	body := map[string]any{
		"model":      model,
		"input":      map[string]any{"text": j.Prompt},
		"parameters": params,
	}
	return call{
		kind:   catalog.Speech,
		model:  model,
		path:   speechPath,
		body:   body,
		format: format,
	}, nil
}

func (p *Provider) speech(ctx context.Context, base, key string, c call, prompt string) (jobs.Outcome, error) {
	resp, err := p.send(ctx, base, key, http.MethodPost, c.path, c.body, false)
	if err != nil {
		return jobs.Outcome{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(http.MaxBytesReader(nil, resp.Body, p.cfg.MaxResponse))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return jobs.Outcome{}, statusError(resp.StatusCode, resp.Header, data, key)
	}
	if err != nil {
		return jobs.Outcome{}, readError(ctx, err, p.cfg.MaxResponse)
	}
	var ans speechAnswer
	if err := json.Unmarshal(data, &ans); err != nil {
		return jobs.Outcome{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("the speech answer cannot be read")}
	}
	if ans.Code != "" {
		return jobs.Outcome{}, apiBodyError(resp.StatusCode, ans.Code, ans.Message, key)
	}
	u, ok := safeAlibabaURL(ans.Output.Audio.URL)
	if !ok {
		return jobs.Outcome{}, &jobs.Error{Class: jobs.ProviderFailed, Err: errors.New("Alibaba returned no usable audio link")}
	}
	ct := "audio/mpeg"
	if c.format == "wav" {
		ct = "audio/wav"
	}
	chars := 0
	if ans.Usage != nil && ans.Usage.Characters > 0 {
		chars = ans.Usage.Characters
	} else {
		chars = cjk2Count(prompt)
	}
	usd := float64(chars) * speechRate
	return jobs.Outcome{
		Results: []jobs.Result{{ContentType: ct, URL: u}},
		CostUSD: &usd,
	}, nil
}

// cjk2Count counts Chinese (Han) characters as 2 and every other rune as 1,
// matching Alibaba's model-pricing character_cjk2 rule.
func cjk2Count(s string) int {
	n := 0
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			n += 2
		} else {
			n++
		}
	}
	return n
}
