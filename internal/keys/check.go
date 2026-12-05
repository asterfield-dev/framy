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
	// DefaultAlibabaRegion is Singapore (International), the default Token
	// Plan region when none was stored yet.
	DefaultAlibabaRegion = "ap-southeast-1"
)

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
	// listed hears the models a provider's list named when a check passed:
	// OpenAI's, with the day each one is shut down. Nil hears nothing.
	listed func(provider string, models []catalog.Listed)
}

// check asks the provider whether it accepts the key, with a call that costs
// nothing: the list of models, or for OpenRouter and SpaceXSI the key's own
// record. The key goes in a header, never in the URL, which a log would carry.
func (c *checker) check(ctx context.Context, provider, key string) error {
	_, err := c.checkRegion(ctx, provider, key, "")
	return err
}

// checkRegion is check, also returning the detected region for regional
// providers (Alibaba Token Plan). preferredRegion, when non-empty, is checked
// first on re-checks before probing the remaining regions.
func (c *checker) checkRegion(ctx context.Context, provider, key, preferredRegion string) (string, error) {
	if provider == catalog.Alibaba {
		return c.checkAlibaba(ctx, key, preferredRegion)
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
	default:
		return "", ErrUnsupportedProvider
	}
	return "", c.checkOne(ctx, provider, target, header, key)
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

func (c *checker) checkOne(ctx context.Context, provider, target, header, key string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return fmt.Errorf("%w: build the request", ErrUnavailable)
	}
	if header == "Authorization" {
		req.Header.Set(header, "Bearer "+key)
	} else {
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
