// SPDX-License-Identifier: Apache-2.0
package keys

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
)

const checkedKey = "sk-proj-Zq81nT3vLw5RkE7yUo2Pd9Hs4Bj6Xc0MaGfIt"

// provider serves one canned answer and remembers the request.
type provider struct {
	*httptest.Server
	status int
	body   string
	last   atomic.Pointer[http.Request]
}

func newProvider(t *testing.T, status int, body string) *provider {
	t.Helper()
	p := &provider{status: status, body: body}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.last.Store(r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(p.status)
		_, _ = w.Write([]byte(p.body))
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *provider) checker() checker {
	return newChecker(Config{
		HTTP:       p.Client(),
		UserAgent:  "framy-test",
		OpenAIBase: p.URL, GeminiBase: p.URL, OpenRouterBase: p.URL + "/api/v1",
		XAIBase: p.URL, AlibabaBase: p.URL,
	})
}

func TestCheckAsksForTheListOfModels(t *testing.T) {
	for _, tc := range []struct {
		provider, path, query, header, value string
	}{
		{catalog.OpenAI, "/v1/models", "", "Authorization", "Bearer " + checkedKey},
		{catalog.Gemini, "/v1beta/models", "pageSize=1", "x-goog-api-key", checkedKey},
		{catalog.OpenRouter, "/api/v1/key", "", "Authorization", "Bearer " + checkedKey},
		{catalog.XAI, "/v1/api-key", "", "Authorization", "Bearer " + checkedKey},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			p := newProvider(t, 200, `{"data":[]}`)
			c := p.checker()
			if err := c.check(context.Background(), tc.provider, checkedKey); err != nil {
				t.Fatal(err)
			}
			r := p.last.Load()
			if r.Method != http.MethodGet || r.URL.Path != tc.path || r.URL.RawQuery != tc.query {
				t.Errorf("asked %s %s?%s", r.Method, r.URL.Path, r.URL.RawQuery)
			}
			if got := r.Header.Get(tc.header); got != tc.value {
				t.Errorf("%s = %q", tc.header, got)
			}
			// A key in a URL ends up in logs and proxies.
			if strings.Contains(r.URL.String(), checkedKey) || strings.Contains(r.RequestURI, checkedKey[:12]) {
				t.Errorf("the key is in the URL: %s", r.RequestURI)
			}
			if r.Header.Get("User-Agent") != "framy-test" {
				t.Errorf("user agent = %q", r.Header.Get("User-Agent"))
			}
			if tc.provider == catalog.Gemini && r.Header.Get("Authorization") != "" {
				t.Error("Gemini got an Authorization header")
			}
		})
	}
}

const (
	openAIUnauthorized = `{"error":{"message":"Incorrect API key provided: ` + "sk-proj-Zq81********************************IIt" + `. You can find your API key at https://platform.openai.com/account/api-keys.","type":"invalid_request_error","param":null,"code":"invalid_api_key"}}`
	geminiBadKey       = `{"error":{"code":400,"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"API_KEY_INVALID","domain":"googleapis.com"}]}}`
	geminiExpired      = `{"error":{"code":400,"message":"API key expired. Please renew the API key.","status":"INVALID_ARGUMENT","details":[{"reason":"API_KEY_INVALID"}]}}`
	geminiMessageOnly  = `{"error":{"code":400,"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT"}}`
	geminiOtherBadArg  = `{"error":{"code":400,"message":"Request contains an invalid argument.","status":"INVALID_ARGUMENT"}}`
)

func TestCheckVerdicts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider string
		status   int
		body     string
		want     error
	}{
		{"OpenAI accepts", catalog.OpenAI, 200, `{}`, nil},
		{"OpenAI refuses the key", catalog.OpenAI, 401, openAIUnauthorized, ErrRejected},
		{"OpenAI refuses the list", catalog.OpenAI, 403, `{"error":{"message":"You have insufficient permissions for this operation. Missing scopes: api.model.read."}}`, ErrForbidden},
		{"OpenAI is limited", catalog.OpenAI, 429, `{"error":{"code":"rate_limit_exceeded"}}`, ErrUnavailable},
		{"OpenAI is down", catalog.OpenAI, 503, ``, ErrUnavailable},
		{"OpenAI errs", catalog.OpenAI, 500, openAIUnauthorized, ErrUnavailable},
		{"OpenAI is not found", catalog.OpenAI, 404, ``, ErrUnavailable},
		{"OpenAI redirects", catalog.OpenAI, 302, ``, ErrUnavailable},
		{"OpenAI does not serve the server's country", catalog.OpenAI, 403, `{"error":{"code":"unsupported_country_region_territory","message":"Country, region, or territory not supported","param":null,"type":"request_forbidden"}}`, ErrRegion},

		{"Gemini accepts", catalog.Gemini, 200, `{}`, nil},
		{"Gemini says the key is invalid", catalog.Gemini, 400, geminiBadKey, ErrRejected},
		{"Gemini says it expired", catalog.Gemini, 400, geminiExpired, ErrRejected},
		{"Gemini says it in words only", catalog.Gemini, 400, geminiMessageOnly, ErrRejected},
		{"Gemini 400 about something else", catalog.Gemini, 400, geminiOtherBadArg, ErrUnavailable},
		{"Gemini 400 that is not JSON", catalog.Gemini, 400, `<html>`, ErrUnavailable},
		{"Gemini 401", catalog.Gemini, 401, `{"error":{"status":"UNAUTHENTICATED"}}`, ErrRejected},
		{"Gemini 403", catalog.Gemini, 403, `{"error":{"status":"PERMISSION_DENIED"}}`, ErrForbidden},
		{"Gemini 429", catalog.Gemini, 429, `{"error":{"status":"RESOURCE_EXHAUSTED"}}`, ErrUnavailable},
		{"Gemini does not serve the server's country", catalog.Gemini, 400, `{"error":{"code":400,"message":"User location is not supported for the API use.","status":"FAILED_PRECONDITION"}}`, ErrRegion},
		{"Gemini's words on another provider", catalog.OpenAI, 400, `{"error":{"message":"User location is not supported for the API use."}}`, ErrUnavailable},

		{"OpenRouter accepts", catalog.OpenRouter, 200, `{"data":{}}`, nil},
		{"OpenRouter does not know the key", catalog.OpenRouter, 401, `{"error":{"message":"User not found.","code":401}}`, ErrRejected},
		{"OpenRouter 502", catalog.OpenRouter, 502, ``, ErrUnavailable},

		{"SpaceXSI accepts", catalog.XAI, 200, xaiRecord(false, false, false), nil},
		{"SpaceXSI's key is blocked", catalog.XAI, 200, xaiRecord(false, true, false), ErrRejected},
		{"SpaceXSI's key is disabled", catalog.XAI, 200, xaiRecord(false, false, true), ErrRejected},
		{"SpaceXSI's team is blocked", catalog.XAI, 200, xaiRecord(true, false, false), ErrRejected},
		{"SpaceXSI does not know the key", catalog.XAI, 400, `{"code":"invalid-argument","error":"Incorrect API key provided. You can obtain an API key from https://console.x.ai."}`, ErrRejected},
		{"SpaceXSI 400 about something else", catalog.XAI, 400, `{"code":"invalid-argument","error":"Client specified an invalid argument"}`, ErrUnavailable},
		{"SpaceXSI 401", catalog.XAI, 401, `{"code":"unauthenticated:no-credentials","error":"No credentials presented."}`, ErrRejected},
		{"SpaceXSI 403, key or team blocked", catalog.XAI, 403, `{"code":"permission-denied","error":"Your API key or team is blocked."}`, ErrRejected},
		{"SpaceXSI 403, key disabled", catalog.XAI, 403, `{"code":"permission-denied","error":"The API key is disabled."}`, ErrRejected},
		{"SpaceXSI 403, region", catalog.XAI, 403, `{"code":"permission-denied","error":"This service is not available in your region."}`, ErrRegion},
		{"SpaceXSI 403, ACLs", catalog.XAI, 403, `{"code":"permission-denied","error":"The API key does not have access to this endpoint."}`, ErrForbidden},
		{"SpaceXSI 403, no body", catalog.XAI, 403, ``, ErrForbidden},
		{"SpaceXSI 429", catalog.XAI, 429, `{"code":"resource-exhausted","error":"Too many requests"}`, ErrUnavailable},
		{"SpaceXSI 503", catalog.XAI, 503, ``, ErrUnavailable},
		{"Google's 400 words on SpaceXSI", catalog.XAI, 400, geminiBadKey, ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newProvider(t, tc.status, tc.body)
			c := p.checker()
			err := c.check(context.Background(), tc.provider, checkedKey)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			// Gemini's 400 about another argument is the only 400 that is
			// not the key's fault, and it is not a verdict on the key.
			if err != nil {
				for _, leak := range []string{checkedKey, checkedKey[:12], "Zq81", "api-keys", "Incorrect"} {
					if strings.Contains(err.Error(), leak) {
						t.Errorf("the error carries the provider's answer or the key: %v", err)
					}
				}
			}
		})
	}
}

// xaiRecord is SpaceXSI's answer to GET /v1/api-key, as its reference
// writes it.
func xaiRecord(team, blocked, disabled bool) string {
	return fmt.Sprintf(`{"redacted_api_key":"xai-…Wq3e","user_id":"5f1c","name":"framy","create_time":"2026-11-30T10:00:00Z","modify_time":"2026-11-30T10:00:00Z","modified_by":"5f1c","team_id":"9d2a","acls":["api-key:model:*","api-key:endpoint:*"],"api_key_id":"0b7e","team_blocked":%t,"api_key_blocked":%t,"api_key_disabled":%t}`, team, blocked, disabled)
}

func TestCheckUnsupportedProvider(t *testing.T) {
	c := newProvider(t, 200, `{}`).checker()
	if err := c.check(context.Background(), "midjourney", checkedKey); !errors.Is(err, ErrUnsupportedProvider) {
		t.Fatalf("err = %v", err)
	}
}

// A redirect would carry the key's header to another host.
func TestCheckDoesNotFollowRedirects(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere.Add(1)
		w.WriteHeader(200)
	}))
	defer other.Close()
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v1beta/models", http.StatusFound)
	}))
	defer redirecting.Close()
	c := newChecker(Config{HTTP: redirecting.Client(), GeminiBase: redirecting.URL})
	err := c.check(context.Background(), catalog.Gemini, checkedKey)
	if !errors.Is(err, ErrUnavailable) {
		t.Errorf("err = %v", err)
	}
	if elsewhere.Load() != 0 {
		t.Error("the redirect was followed")
	}
}

func TestCheckWhenTheProviderIsUnreachable(t *testing.T) {
	p := newProvider(t, 200, `{}`)
	c := p.checker()
	p.Close()
	err := c.check(context.Background(), catalog.OpenAI, checkedKey)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), checkedKey) {
		t.Errorf("the error holds the key: %v", err)
	}
}

func TestCheckStopsWithItsContext(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer slow.Close()
	c := newChecker(Config{HTTP: slow.Client(), OpenAIBase: slow.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := c.check(ctx, catalog.OpenAI, checkedKey); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

// A passed check of an OpenAI key hands on the models the list named, with
// the day OpenAI gives for a shutdown, so the operator hears of a new GPT
// Image or a closing one without reading the deprecation page.
func TestCheckHandsOnTheListedModels(t *testing.T) {
	const list = `{"object":"list","data":[
		{"id":"gpt-image-2.6-flare","object":"model","shutdown_date":null},
		{"id":"gpt-image-1.5","object":"model","shutdown_date":"2026-12-01"},
		{"id":"has space","object":"model"},
		{"id":"","object":"model"}]}`
	var heard []catalog.Listed
	hear := func(provider string, models []catalog.Listed) {
		if provider != catalog.OpenAI {
			t.Errorf("provider = %q", provider)
		}
		heard = append(heard, models...)
	}
	check := func(provider string, status int, body string) {
		heard = nil
		p := newProvider(t, status, body)
		c := p.checker()
		c.listed = hear
		_ = c.check(context.Background(), provider, checkedKey)
	}

	check(catalog.OpenAI, 200, list)
	want := []catalog.Listed{{ID: "gpt-image-2.6-flare"}, {ID: "gpt-image-1.5", ShutsDown: "2026-12-01"}}
	if len(heard) != len(want) || heard[0] != want[0] || heard[1] != want[1] {
		t.Errorf("heard = %+v, want %+v", heard, want)
	}
	// Nothing for a key that did not pass, for another provider, or for an
	// answer that is not a list.
	for name, tc := range map[string]struct {
		provider string
		status   int
		body     string
	}{
		"rejected":       {catalog.OpenAI, 401, list},
		"gemini":         {catalog.Gemini, 200, list},
		"not a list":     {catalog.OpenAI, 200, `<html>`},
		"empty list":     {catalog.OpenAI, 200, `{"data":[]}`},
		"a server error": {catalog.OpenAI, 500, list},
	} {
		check(tc.provider, tc.status, tc.body)
		if len(heard) != 0 {
			t.Errorf("%s: heard %+v", name, heard)
		}
	}
}

func TestCheckAlibabaDetectsRegion(t *testing.T) {
	sg := newProvider(t, 401, `{"error":{"code":"invalid_api_key"}}`)
	eu := newProvider(t, 200, `{"object":"list","data":[{"id":"wan3.0-video"}]}`)
	var cnHits atomic.Int32
	bj := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cnHits.Add(1)
		w.WriteHeader(401)
	}))
	defer bj.Close()
	c := newChecker(Config{
		HTTP: sg.Client(),
		AlibabaRegions: map[string]string{
			"ap-southeast-1": sg.URL,
			"eu-central-1":   eu.URL,
			"cn-beijing":     bj.URL,
		},
	})
	region, err := c.checkRegion(context.Background(), catalog.Alibaba, checkedKey, "")
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if region != "eu-central-1" {
		t.Fatalf("region = %q, want eu-central-1", region)
	}
	if cnHits.Load() != 0 {
		t.Errorf("cn-beijing was probed %d times even though an international region accepted the key", cnHits.Load())
	}
	if got := eu.last.Load().URL.Path; got != "/compatible-mode/v1/models" {
		t.Errorf("path = %q", got)
	}
	if got := eu.last.Load().Header.Get("Authorization"); got != "Bearer "+checkedKey {
		t.Errorf("auth header = %q", got)
	}

	// ErrUnavailable takes priority over ErrForbidden from another region.
	forb := newProvider(t, 403, `{}`)
	down := newProvider(t, 502, `bad gateway`)
	cPrio := newChecker(Config{
		HTTP: forb.Client(),
		AlibabaRegions: map[string]string{
			"ap-southeast-1": down.URL,
			"eu-central-1":   forb.URL,
		},
	})
	if _, err := cPrio.checkRegion(context.Background(), catalog.Alibaba, checkedKey, ""); !errors.Is(err, ErrUnavailable) {
		t.Errorf("502 + 403: err = %v, want ErrUnavailable", err)
	}
}

func TestCheckAlibabaPreferredRegionAndErrors(t *testing.T) {
	var hits atomic.Int32
	sg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(401)
	}))
	defer sg.Close()
	eu := newProvider(t, 200, `{"data":[]}`)
	c := newChecker(Config{
		HTTP: eu.Client(),
		AlibabaRegions: map[string]string{
			"ap-southeast-1": sg.URL,
			"eu-central-1":   eu.URL,
		},
	})
	region, err := c.checkRegion(context.Background(), catalog.Alibaba, checkedKey, "eu-central-1")
	if err != nil || region != "eu-central-1" {
		t.Fatalf("preferred: region=%q err=%v", region, err)
	}
	if hits.Load() != 0 {
		t.Errorf("preferred region succeeded but other region was queried %d times", hits.Load())
	}

	// All regions 401 -> ErrRejected.
	bad1 := newProvider(t, 401, `{}`)
	bad2 := newProvider(t, 401, `{}`)
	cBad := newChecker(Config{
		HTTP: bad1.Client(),
		AlibabaRegions: map[string]string{
			"ap-southeast-1": bad1.URL,
			"eu-central-1":   bad2.URL,
		},
	})
	if _, err := cBad.checkRegion(context.Background(), catalog.Alibaba, checkedKey, ""); !errors.Is(err, ErrRejected) {
		t.Errorf("all 401: err = %v, want ErrRejected", err)
	}

	// One 502 + one 401 -> ErrUnavailable (do not falsely reject when a region is down).
	down := newProvider(t, 502, `bad gateway`)
	cDown := newChecker(Config{
		HTTP: bad1.Client(),
		AlibabaRegions: map[string]string{
			"ap-southeast-1": bad1.URL,
			"eu-central-1":   down.URL,
		},
	})
	if _, err := cDown.checkRegion(context.Background(), catalog.Alibaba, checkedKey, ""); !errors.Is(err, ErrUnavailable) {
		t.Errorf("401 + 502: err = %v, want ErrUnavailable", err)
	}
}
