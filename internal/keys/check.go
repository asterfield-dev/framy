// SPDX-License-Identifier: Apache-2.0
package keys

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/asterfield-dev/framy/internal/catalog"
)

// The ways a check ends without a key that passed. Each wraps nothing from
// the provider's answer: OpenAI's 401 message echoes a prefix of the key.
var (
	// ErrRejected: the provider refused the key itself: a 401, or Gemini's
	// 400 API_KEY_INVALID. It is revoked, mistyped or not a key of this
	// provider. Also OpenAI's 401 for a key that an IP allowlist keeps
	// framy's server away from, which the answer does not set apart.
	ErrRejected = errors.New("the provider does not accept this key")
	// ErrForbidden: the provider knows the key but refuses it the list of
	// models, a 403. The key may be restricted to other calls, or to other
	// addresses. A restricted OpenAI key that cannot list models might still
	// generate; the list is all a check can see, so nothing is said of such
	// a key.
	ErrForbidden = errors.New("the provider refuses this key the list of models")
	// ErrRegion: the provider does not serve the country framy's server is
	// in: Gemini's 400 "User location is not supported", OpenAI's 403
	// unsupported_country_region_territory. Nothing is known of the key, and
	// no run on it could go until the server's address changes.
	ErrRegion = errors.New("the provider does not serve the country framy's server is in")
	// ErrUnavailable: the check did not reach an answer about the key: the
	// network, a 429 or a 5xx. Nothing is known; try again.
	ErrUnavailable = errors.New("the key could not be checked just now")
)

// The provider's roots. A check appends its path.
const (
	DefaultOpenAIBase     = "https://api.openai.com"
	DefaultGeminiBase     = "https://generativelanguage.googleapis.com"
	DefaultOpenRouterBase = "https://openrouter.ai/api/v1"
	DefaultXAIBase        = "https://api.x.ai"
	DefaultElevenLabsBase = "https://api.elevenlabs.io"
	// DefaultFalBase is fal.ai's platform API, where a key is checked; runs
	// go to its queue (queue.fal.run).
	DefaultFalBase = "https://api.fal.ai"
	// DefaultAlibabaRegion is Singapore (International), the default Token
	// Plan region when none was stored yet.
	DefaultAlibabaRegion = "ap-southeast-1"
)

// ElevenLabsResidencyRegions are ElevenLabs' isolated Enterprise data
// residency regions (https://api.<region>.residency.elevenlabs.io). Standard
// accounts use DefaultElevenLabsBase with an empty region.
var ElevenLabsResidencyRegions = []string{"eu", "in", "sg"}

// ElevenLabsBase returns the HTTPS API root for an ElevenLabs region: empty
// or "global" selects the default production host, and a residency region
// selects its isolated host. Returns "" for an unknown region name.
func ElevenLabsBase(region string) string {
	if region == "" || region == "global" {
		return DefaultElevenLabsBase
	}
	if !slices.Contains(ElevenLabsResidencyRegions, region) {
		return ""
	}
	return "https://api." + region + ".residency.elevenlabs.io"
}

// AlibabaTokenPlanRegions are the Alibaba Cloud Model Studio Token Plan
// regional servers (https://token-plan.<region>.maas.aliyuncs.com), checked
// when a key is saved so a Token Plan key from any server works without
// asking the person to pick one.
var AlibabaTokenPlanRegions = []string{
	"ap-southeast-1",
	"us-east-1",
	"eu-central-1",
	"ap-northeast-1",
	"cn-beijing",
	"cn-shanghai",
}

// AlibabaTokenPlanBase returns the HTTPS API root for a Token Plan region in
// the allowlist, or "" for any unknown name.
func AlibabaTokenPlanBase(region string) string {
	if !slices.Contains(AlibabaTokenPlanRegions, region) {
		return ""
	}
	return "https://token-plan." + region + ".maas.aliyuncs.com"
}

// maxCheckBody bounds what is read of an answer. A Gemini error is parsed, and
// it is a few hundred bytes. OpenAI's list of models is read too and is a few
// tens of kilobytes at most; one that does not fit is not read, and the check
// stands.
const maxCheckBody = 64 << 10

type checker struct {
	http      *http.Client
	userAgent string
	bases     map[string]string
	// alibabaRegions overrides the Token Plan regional bases in tests.
	alibabaRegions map[string]string
	// elevenLabsRegions overrides ElevenLabs residency bases in tests.
	elevenLabsRegions map[string]string
	// listed hears the models a provider's list named when a check passed:
	// OpenAI's, with the day each one is shut down. Nil hears nothing.
	listed func(provider string, models []catalog.Listed)
}

type checkResult struct {
	region string
	caps   *Capabilities
	// imageVideoKnown: the Flows probe got an answer that settles
	// caps.ImageVideo (a 200 for yes; a 401, 402 or 403 for no). Without
	// one, a recheck keeps the value the last check found.
	imageVideoKnown bool
}

func boolPtr(b bool) *bool { return &b }

// elevenLabsMissingPermission reports whether an ElevenLabs error body says
// the key lacks a permission: {"detail": {"status": "missing_permissions"}},
// or the same word as the detail's code.
func elevenLabsMissingPermission(body []byte) bool {
	var e struct {
		Detail json.RawMessage `json:"detail"`
	}
	if json.Unmarshal(body, &e) != nil || len(e.Detail) == 0 {
		return false
	}
	var d struct {
		Status string `json:"status"`
		Code   string `json:"code"`
	}
	if json.Unmarshal(e.Detail, &d) != nil {
		return false
	}
	return d.Status == "missing_permissions" || d.Code == "missing_permissions"
}

// check asks the provider whether it accepts the key, with a call that costs
// nothing: the list of models, for OpenRouter and SpaceXSI the key's own
// record, for fal.ai the account's storage settings. The key goes in a header, never in the URL, which a log would carry.
func (c *checker) check(ctx context.Context, provider, key string) error {
	_, err := c.checkInfo(ctx, provider, key, "")
	return err
}

// checkRegion is check, also returning the detected region for regional
// providers (Alibaba Token Plan).
func (c *checker) checkRegion(ctx context.Context, provider, key, preferredRegion string) (string, error) {
	res, err := c.checkInfo(ctx, provider, key, preferredRegion)
	return res.region, err
}

// checkInfo validates a key and returns its detected region and capabilities.
func (c *checker) checkInfo(ctx context.Context, provider, key, preferredRegion string) (checkResult, error) {
	if provider == catalog.Alibaba {
		reg, err := c.checkAlibaba(ctx, key, preferredRegion)
		return checkResult{region: reg}, err
	}
	if provider == catalog.ElevenLabs {
		return c.checkElevenLabs(ctx, key, preferredRegion)
	}
	var target, header string
	switch provider {
	case catalog.OpenAI:
		target, header = c.bases[provider]+"/v1/models", "Authorization"
	case catalog.Gemini:
		target, header = c.bases[provider]+"/v1beta/models?pageSize=1", "x-goog-api-key"
	case catalog.OpenRouter:
		target, header = c.bases[provider]+"/key", "Authorization"
	case catalog.XAI:
		// The key's own record, with whether it or its team is blocked.
		target, header = c.bases[provider]+"/v1/api-key", "Authorization"
	case catalog.Fal:
		// Free, and needs no balance: as of 7 December 2026 a valid key
		// with $0 on the account gets a 200, a key fal.ai does not know a
		// 401 {"error":{"type":"authorization_error",...}}.
		target, header = c.bases[provider]+"/v1/storage/settings", "Authorization"
	default:
		return checkResult{}, ErrUnsupportedProvider
	}
	return checkResult{}, c.checkOne(ctx, provider, target, header, key)
}

// checkAlibaba finds which Token Plan server accepts the key. When a single
// override base is configured (tests), only that endpoint is queried.
// Otherwise, if preferredRegion is set (re-check), that region is checked
// first. On a miss or initial save, international Token Plan servers are
// probed in parallel first, and China mainland servers (cn-*) are queried only
// if none of the international servers accepted the key.
func (c *checker) checkAlibaba(ctx context.Context, key, preferredRegion string) (string, error) {
	if base := c.bases[catalog.Alibaba]; base != "" {
		reg := preferredRegion
		if reg == "" {
			reg = DefaultAlibabaRegion
		}
		err := c.checkOne(ctx, catalog.Alibaba, base+"/compatible-mode/v1/models", "Authorization", key)
		if err != nil {
			return "", err
		}
		return reg, nil
	}
	baseOf := func(region string) string {
		if len(c.alibabaRegions) > 0 {
			return strings.TrimRight(c.alibabaRegions[region], "/")
		}
		return AlibabaTokenPlanBase(region)
	}
	var intl, china []string
	for _, r := range AlibabaTokenPlanRegions {
		if baseOf(r) == "" {
			continue
		}
		if strings.HasPrefix(r, "cn-") {
			china = append(china, r)
		} else {
			intl = append(intl, r)
		}
	}
	if preferredRegion != "" && baseOf(preferredRegion) != "" {
		err := c.checkOne(ctx, catalog.Alibaba, baseOf(preferredRegion)+"/compatible-mode/v1/models", "Authorization", key)
		if err == nil {
			return preferredRegion, nil
		}
		if !errors.Is(err, ErrRejected) {
			return "", err
		}
		intl = slices.DeleteFunc(intl, func(r string) bool { return r == preferredRegion })
		china = slices.DeleteFunc(china, func(r string) bool { return r == preferredRegion })
	}

	probeGroup := func(regions []string) (won string, errUnavailable, errForbidden, errRejected error) {
		if len(regions) == 0 {
			return "", nil, nil, nil
		}
		probeCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		type res struct {
			region string
			err    error
		}
		ch := make(chan res, len(regions))
		var wg sync.WaitGroup
		for _, region := range regions {
			target := baseOf(region) + "/compatible-mode/v1/models"
			wg.Add(1)
			go func(reg, u string) {
				defer wg.Done()
				err := c.checkOne(probeCtx, catalog.Alibaba, u, "Authorization", key)
				if err == nil {
					cancel()
				}
				ch <- res{region: reg, err: err}
			}(region, target)
		}
		go func() {
			wg.Wait()
			close(ch)
		}()
		for r := range ch {
			if r.err == nil && won == "" {
				won = r.region
				continue
			}
			switch {
			case errors.Is(r.err, ErrUnavailable):
				if errUnavailable == nil {
					errUnavailable = r.err
				}
			case errors.Is(r.err, ErrForbidden):
				if errForbidden == nil {
					errForbidden = r.err
				}
			case errors.Is(r.err, ErrRejected):
				if errRejected == nil {
					errRejected = r.err
				}
			}
		}
		return won, errUnavailable, errForbidden, errRejected
	}

	var errUnavailable, errForbidden, errRejected error
	for _, group := range [][]string{intl, china} {
		won, u, f, r := probeGroup(group)
		if won != "" {
			return won, nil
		}
		if errUnavailable == nil {
			errUnavailable = u
		}
		if errForbidden == nil {
			errForbidden = f
		}
		if errRejected == nil {
			errRejected = r
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	// ErrUnavailable wins over ErrForbidden so a 5xx on the home region is
	// never masked by a 403 from another region.
	switch {
	case errUnavailable != nil:
		return "", errUnavailable
	case errForbidden != nil:
		return "", errForbidden
	case errRejected != nil:
		return "", errRejected
	}
	return "", ErrRejected
}

// checkElevenLabs validates an ElevenLabs key (xi-api-key), detects isolated
// Enterprise data residency when the global host rejects the key, and probes
// whether the account and key have Pro+ Image & Video Flows access.
func (c *checker) checkElevenLabs(ctx context.Context, key, preferredRegion string) (checkResult, error) {
	probeBase := func(ctx context.Context, base string) (checkResult, error) {
		doGet := func(path string) (int, []byte, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
			if err != nil {
				return 0, nil, fmt.Errorf("%w: build the request", ErrUnavailable)
			}
			req.Header.Set("xi-api-key", key)
			req.Header.Set("Accept", "application/json")
			if c.userAgent != "" {
				req.Header.Set("User-Agent", c.userAgent)
			}
			resp, err := c.http.Do(req)
			if err != nil {
				if ctx.Err() != nil {
					return 0, nil, ctx.Err()
				}
				var ue *url.Error
				if errors.As(err, &ue) {
					err = ue.Err
				}
				return 0, nil, fmt.Errorf("%w: %s did not answer: %v", ErrUnavailable, providerName(catalog.ElevenLabs), err)
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(io.LimitReader(resp.Body, maxCheckBody))
			return resp.StatusCode, body, nil
		}

		status, body, err := doGet("/v1/user/subscription")
		if err != nil {
			return checkResult{}, err
		}
		caps := &Capabilities{}
		// A restricted key without user_read can still carry models_read, so
		// its missing permission is not a refusal of the key: the list of
		// models settles it, and the plan's details stay unknown.
		fallback := false
		switch status {
		case http.StatusOK:
			var sub struct {
				Tier           string `json:"tier"`
				CharacterCount int    `json:"character_count"`
				CharacterLimit int    `json:"character_limit"`
				CanUseIVC      bool   `json:"can_use_instant_voice_cloning"`
			}
			if json.Unmarshal(body, &sub) == nil {
				caps.Tier = strings.TrimSpace(sub.Tier)
				caps.CreditsUsed = sub.CharacterCount
				caps.CreditsLimit = sub.CharacterLimit
				caps.IVC = boolPtr(sub.CanUseIVC)
			}
		case http.StatusUnauthorized:
			if !elevenLabsMissingPermission(body) {
				return checkResult{}, ErrRejected
			}
			fallback = true
		case http.StatusForbidden:
			fallback = true
		default:
			return checkResult{}, fmt.Errorf("%w: %s answered %d", ErrUnavailable, providerName(catalog.ElevenLabs), status)
		}
		if fallback {
			mStatus, mBody, mErr := doGet("/v1/models")
			if mErr != nil {
				return checkResult{}, mErr
			}
			switch {
			case mStatus == http.StatusOK:
			case (mStatus == http.StatusUnauthorized || mStatus == http.StatusForbidden) && elevenLabsMissingPermission(mBody):
				return checkResult{}, ErrForbidden
			case mStatus == http.StatusUnauthorized:
				return checkResult{}, ErrRejected
			case mStatus == http.StatusForbidden:
				return checkResult{}, ErrForbidden
			default:
				return checkResult{}, fmt.Errorf("%w: %s answered %d", ErrUnavailable, providerName(catalog.ElevenLabs), mStatus)
			}
		}

		// Probe Flows Image & Video access (requires Pro+ plan and the
		// image_video_generation / flows permission). Three answers: a 200
		// opens it and a 401, 402 or 403 closes it; anything else (a 404, a
		// 429, a 5xx, no answer) settles nothing, and a recheck keeps what it
		// found before.
		res := checkResult{caps: caps}
		if fStatus, _, fErr := doGet("/v1/flows/image?page_size=1"); fErr == nil {
			switch fStatus {
			case http.StatusOK:
				caps.ImageVideo, res.imageVideoKnown = true, true
			case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden:
				res.imageVideoKnown = true
			}
		}
		return res, nil
	}

	if base := c.bases[catalog.ElevenLabs]; base != "" {
		res, err := probeBase(ctx, base)
		if err != nil {
			return checkResult{}, err
		}
		res.region = preferredRegion
		return res, nil
	}

	baseOf := func(region string) string {
		if len(c.elevenLabsRegions) > 0 {
			if u, ok := c.elevenLabsRegions[region]; ok {
				return strings.TrimRight(u, "/")
			}
		}
		return ElevenLabsBase(region)
	}

	if preferredRegion != "" {
		if base := baseOf(preferredRegion); base != "" {
			if res, err := probeBase(ctx, base); err == nil {
				res.region = preferredRegion
				return res, nil
			} else if !errors.Is(err, ErrRejected) {
				return checkResult{}, err
			}
		}
	}

	// Standard accounts live on the global host; only fall back to isolated
	// Enterprise residency hosts when the global host rejects the key (401).
	if base := baseOf(""); base != "" {
		res, err := probeBase(ctx, base)
		if err == nil {
			res.region = ""
			return res, nil
		}
		if !errors.Is(err, ErrRejected) {
			return checkResult{}, err
		}
	}

	type attempt struct {
		res checkResult
		err error
	}
	resRegions := make([]string, 0, len(ElevenLabsResidencyRegions))
	for _, r := range ElevenLabsResidencyRegions {
		if r == preferredRegion || baseOf(r) == "" {
			continue
		}
		resRegions = append(resRegions, r)
	}
	if len(resRegions) == 0 {
		return checkResult{}, ErrRejected
	}
	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	ch := make(chan attempt, len(resRegions))
	var wg sync.WaitGroup
	for _, reg := range resRegions {
		wg.Add(1)
		go func(region string) {
			defer wg.Done()
			res, err := probeBase(probeCtx, baseOf(region))
			if err == nil {
				cancel()
			}
			res.region = region
			ch <- attempt{res: res, err: err}
		}(reg)
	}
	wg.Wait()
	close(ch)
	var errUnavailable, errForbidden error
	for a := range ch {
		if a.err == nil {
			return a.res, nil
		}
		if errors.Is(a.err, ErrUnavailable) && errUnavailable == nil {
			errUnavailable = a.err
		}
		if errors.Is(a.err, ErrForbidden) && errForbidden == nil {
			errForbidden = a.err
		}
	}
	if ctx.Err() != nil {
		return checkResult{}, ctx.Err()
	}
	if errUnavailable != nil {
		return checkResult{}, errUnavailable
	}
	if errForbidden != nil {
		return checkResult{}, errForbidden
	}
	return checkResult{}, ErrRejected
}

func (c *checker) checkOne(ctx context.Context, provider, target, header, key string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return fmt.Errorf("%w: build the request", ErrUnavailable)
	}
	switch {
	case header == "Authorization" && provider == catalog.Fal:
		// fal.ai's scheme is Key, not Bearer.
		req.Header.Set(header, "Key "+key)
	case header == "Authorization":
		req.Header.Set(header, "Bearer "+key)
	default:
		req.Header.Set(header, key)
	}
	req.Header.Set("Accept", "application/json")
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The cause of a url.Error: its URL is not secret, but it is not
		// worth carrying either.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("%w: %s did not answer: %v", ErrUnavailable, providerName(provider), err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxCheckBody))
	err = verdict(provider, resp.StatusCode, body)
	if err == nil && c.listed != nil && provider == catalog.OpenAI {
		if models := openAIModels(body); len(models) > 0 {
			c.listed(provider, models)
		}
	}
	return err
}

// openAIModels reads the ids and shutdown days of GET /v1/models. The list is
// a few hundred models at most and fits maxCheckBody; one that does not
// parses as nothing, and the check stands without it. The ids are the
// account's own and go to the operator chat, so only those that look like a
// model id are kept.
func openAIModels(body []byte) []catalog.Listed {
	var list struct {
		Data []struct {
			ID           string  `json:"id"`
			ShutdownDate *string `json:"shutdown_date"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &list) != nil {
		return nil
	}
	var out []catalog.Listed
	for _, m := range list.Data {
		if len(m.ID) == 0 || len(m.ID) > 80 || strings.ContainsAny(m.ID, " \t\r\n/") {
			continue
		}
		l := catalog.Listed{ID: m.ID}
		if m.ShutdownDate != nil {
			l.ShutsDown = *m.ShutdownDate
		}
		out = append(out, l)
	}
	return out
}

// verdict turns a status into the outcome of a check.
func verdict(provider string, status int, body []byte) error {
	name := providerName(provider)
	switch {
	case status == http.StatusOK && provider == catalog.XAI && xaiKeyBlocked(body):
		// The record answers, and says the key cannot be used.
		return ErrRejected
	case status == http.StatusOK:
		return nil
	case status == http.StatusUnauthorized:
		return ErrRejected
	case status == http.StatusBadRequest && provider == catalog.Gemini && geminiKeyInvalid(body):
		// Google answers a bad key with a 400, not a 401.
		return ErrRejected
	case status == http.StatusBadRequest && provider == catalog.XAI && xaiKeyInvalid(body):
		// So does SpaceXSI.
		return ErrRejected
	case status == http.StatusForbidden && provider == catalog.XAI && xaiForbidden(body, xaiBlockedWords):
		// A 403 that says the key or its team is blocked or disabled: the
		// record GET /v1/api-key would show, as the adapter reads it.
		return ErrRejected
	case status == http.StatusForbidden && provider == catalog.XAI && xaiForbidden(body, xaiRegionWords):
		// SpaceXSI does not serve framy's server's country.
		return ErrRegion
	case regionRefused(provider, status, body):
		// Not the key: framy's server, which the person cannot change.
		return ErrRegion
	case status == http.StatusForbidden:
		return ErrForbidden
	}
	// A 429, a 5xx, or something this code does not expect: it says nothing
	// about the key.
	return fmt.Errorf("%w: %s answered %d", ErrUnavailable, name, status)
}

// locationWords are what Google's 400 says when it does not serve the
// country a request came from, as the Gemini adapter reads it.
var locationWords = regexp.MustCompile(`(?i)\blocation is not supported\b`)

// regionRefused reads the answer of a provider that does not serve the
// country framy's server is in: Gemini's 400 FAILED_PRECONDITION "User
// location is not supported for the API use", OpenAI's 403 with the code
// unsupported_country_region_territory. Only the code and the message are
// looked at.
func regionRefused(provider string, status int, body []byte) bool {
	var e struct {
		Error struct {
			// A number in Google's RPC form, a string at OpenAI.
			Code    json.RawMessage `json:"code"`
			Message string          `json:"message"`
		} `json:"error"`
	}
	if json.NewDecoder(bytes.NewReader(body)).Decode(&e) != nil {
		return false
	}
	switch {
	case provider == catalog.Gemini && status == http.StatusBadRequest:
		return locationWords.MatchString(e.Error.Message)
	case provider == catalog.OpenAI && status == http.StatusForbidden:
		var code string
		return json.Unmarshal(e.Error.Code, &code) == nil && code == "unsupported_country_region_territory"
	}
	return false
}

// geminiKeyInvalid reads Google's error: reason API_KEY_INVALID in the
// details, or the message that says so. Only these two fields are looked at.
func geminiKeyInvalid(body []byte) bool {
	var e struct {
		Error struct {
			Message string `json:"message"`
			Details []struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.NewDecoder(bytes.NewReader(body)).Decode(&e) != nil {
		return false
	}
	for _, d := range e.Error.Details {
		if d.Reason == "API_KEY_INVALID" {
			return true
		}
	}
	return strings.Contains(e.Error.Message, "API key not valid")
}

// xaiKeyInvalid reads SpaceXSI's 400 for a key it does not know:
// {"code":"invalid-argument","error":"Incorrect API key provided. …"}. Only
// these two fields are looked at.
func xaiKeyInvalid(body []byte) bool {
	var e struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	if json.NewDecoder(bytes.NewReader(body)).Decode(&e) != nil {
		return false
	}
	return strings.Contains(e.Error, "Incorrect API key") || strings.Contains(e.Error, "API key is invalid")
}

// The words of SpaceXSI's 403, the same the adapter reads
// (internal/providers/xai): a blocked or disabled key or team, and a country
// it does not serve. Any other 403 is a key whose ACLs leave something out.
var (
	xaiBlockedWords = regexp.MustCompile(`(?i)\b(api key|team)\b[^.]*\bis (blocked|disabled)\b`)
	xaiRegionWords  = regexp.MustCompile(`(?i)not available in your (country|region)|(country|region|territory) (is )?not supported`)
)

// xaiForbidden reports whether the message of SpaceXSI's error body has the
// words.
func xaiForbidden(body []byte, words *regexp.Regexp) bool {
	var e struct {
		Error string `json:"error"`
	}
	if json.NewDecoder(bytes.NewReader(body)).Decode(&e) != nil {
		return false
	}
	return words.MatchString(e.Error)
}

// xaiKeyBlocked reads the record GET /v1/api-key answers: a key that is
// disabled, or blocked with its team, is refused on every call.
func xaiKeyBlocked(body []byte) bool {
	var r struct {
		TeamBlocked    bool `json:"team_blocked"`
		APIKeyBlocked  bool `json:"api_key_blocked"`
		APIKeyDisabled bool `json:"api_key_disabled"`
	}
	if json.NewDecoder(bytes.NewReader(body)).Decode(&r) != nil {
		return false
	}
	return r.TeamBlocked || r.APIKeyBlocked || r.APIKeyDisabled
}
