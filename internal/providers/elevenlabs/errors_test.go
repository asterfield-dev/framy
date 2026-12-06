// SPDX-License-Identifier: Apache-2.0
package elevenlabs

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/jobs"
)

func TestStatusErrorClasses(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		body      string
		class     jobs.Class
		keyStatus string
	}{
		{"bad key", 401, `{"detail":{"type":"authentication_error","code":"invalid_api_key","message":"Invalid API key"}}`, jobs.Key, "invalid"},
		{"bad key, bare", 401, `{"detail":"nope"}`, jobs.Key, "invalid"},
		{"quota in the older form", 401, `{"detail":{"status":"quota_exceeded","message":"This request exceeds your quota of 10000."}}`, jobs.Money, "no_credits"},
		{"paid plan", 402, `{"detail":{"type":"payment_error","code":"paid_plan_required","message":"Upgrade to use this."}}`, jobs.Refused, ""},
		{"credits", 402, `{"detail":{"type":"payment_error","code":"insufficient_credits","message":"Out of credits."}}`, jobs.Money, "no_credits"},
		{"credits, no code", 402, `{"detail":{"message":"Payment required"}}`, jobs.Money, "no_credits"},
		{"restricted key", 403, `{"detail":{"type":"authorization_error","code":"missing_permissions","message":"The key lacks text_to_speech."}}`, jobs.Refused, ""},
		{"restricted key, older form, as a 401", 401, `{"detail":{"status":"missing_permissions","message":"The API key you used is missing the permission text_to_speech."}}`, jobs.Refused, ""},
		{"unusual activity, as a 401", 401, `{"detail":{"status":"detected_unusual_activity","message":"Unusual activity detected. Free Tier usage disabled."}}`, jobs.Refused, ""},
		{"unusual activity, as a 403", 403, `{"detail":{"status":"detected_unusual_activity","message":"Unusual activity detected."}}`, jobs.Refused, ""},
		{"a 403 with no word is not the key's fault", 403, `{"detail":{"message":"Forbidden."}}`, jobs.Refused, ""},
		{"bytedance approval", 403, `{"detail":{"message":"ByteDance models need approval for your workspace."}}`, jobs.Refused, ""},
		{"feature flag", 403, `{"detail":{"message":"This feature flag is not enabled."}}`, jobs.Refused, ""},
		{"rate", 429, `{"detail":{"type":"rate_limit_error","code":"rate_limit_exceeded","message":"Slow down."}}`, jobs.RateLimited, ""},
		{"concurrency", 429, `{"detail":{"code":"concurrent_limit_exceeded","message":"Too many at once."}}`, jobs.RateLimited, ""},
		{"setting", 400, `{"detail":{"type":"invalid_request_error","code":"invalid_parameter","message":"Bad seed.","param":"seed"}}`, jobs.Refused, ""},
		{"validation", 422, `{"detail":[{"loc":["body","seed"],"msg":"Input should be a valid integer","type":"int_parsing"}]}`, jobs.Refused, ""},
		{"no voice", 404, `{"detail":{"code":"voice_not_found","message":"A voice with that id does not exist."}}`, jobs.Refused, ""},
		{"moderation", 400, `{"detail":{"code":"content_against_policy","message":"The text violates our policy."}}`, jobs.Moderation, ""},
		{"server", 500, `{"detail":{"message":"boom"}}`, jobs.Unavailable, ""},
		{"unavailable", 503, ``, jobs.Unavailable, ""},
		{"gateway gave up", 504, ``, jobs.Timeout, ""},
		{"cloudflare gave up", 524, `<html>`, jobs.Timeout, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pe := statusError(c.status, http.Header{}, []byte(c.body), testKey)
			if pe.Class != c.class {
				t.Errorf("class = %s, want %s (%v)", pe.Class, c.class, pe)
			}
			var ks interface{ KeyStatus() string }
			if !errors.As(pe, &ks) {
				t.Fatal("no KeyStatus")
			}
			if got := ks.KeyStatus(); got != c.keyStatus {
				t.Errorf("KeyStatus = %q, want %q", got, c.keyStatus)
			}
		})
	}
}

func TestPaidPlanLeavesTheKeyAlone(t *testing.T) {
	// A Free or Starter key still speaks, so a 402 that only says the plan
	// lacks Flows must not mark the key as out of credits.
	pe := statusError(402, nil, []byte(`{"detail":{"code":"paid_plan_required","message":"Upgrade."}}`), testKey)
	var ae *APIError
	if !errors.As(pe, &ae) || ae.KeyStatus() != "" || pe.Class != jobs.Refused {
		t.Fatalf("error = %#v", pe)
	}
	if ae.Said() != "Upgrade." {
		t.Errorf("Said = %q", ae.Said())
	}
}

func TestErrorTextHasNoKeyAndNoEmDash(t *testing.T) {
	body := `{"detail":{"code":"x","message":"the key ` + testKey + ` and sk_00112233445566778899aabbccddeeff00 are wrong"}}`
	pe := statusError(400, nil, []byte(body), testKey)
	if s := pe.Error(); strings.Contains(s, "0123456789abcdef") || strings.Contains(s, "sk_001122") {
		t.Errorf("the key is in the error: %s", s)
	}
	if said := pe.Said(); !strings.Contains(said, "<key>") {
		t.Errorf("Said = %q", said)
	}
	for _, s := range []string{
		statusError(402, nil, nil, "").Error(),
		failedError("moderated", "No.", "").Error(),
		refused("a thing").Error(),
	} {
		if strings.ContainsRune(s, rune(0x2014)) {
			t.Errorf("em dash in %q", s)
		}
	}
}

func TestErrorWithNoBodyIsTheStatusAlone(t *testing.T) {
	pe := statusError(502, nil, []byte("<html>bad gateway</html>"), testKey)
	if pe.Said() != "" || !strings.Contains(pe.Error(), "Bad Gateway") {
		t.Errorf("error = %v, said %q", pe, pe.Said())
	}
}

func TestLongMessageIsCutShort(t *testing.T) {
	pe := statusError(400, nil, []byte(`{"detail":{"message":"`+strings.Repeat("я", 900)+`"}}`), "")
	if n := len([]rune(pe.Said())); n != 400 {
		t.Errorf("said %d characters", n)
	}
}

func TestRetryAfterIsKept(t *testing.T) {
	h := http.Header{"Retry-After": {"7"}}
	if pe := statusError(429, h, []byte(`{"detail":{"code":"rate_limit_exceeded"}}`), ""); pe.RetryAfter != 7*time.Second {
		t.Errorf("RetryAfter = %v", pe.RetryAfter)
	}
	if got := retryAfter(http.Header{"Retry-After": {time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)}}, time.Now()); got <= 0 || got > time.Minute {
		t.Errorf("a date gives %v", got)
	}
	if retryAfter(http.Header{"Retry-After": {"soon"}}, time.Now()) != 0 {
		t.Error("nonsense gives a wait")
	}
}

func TestFailureReasonsOfAGeneration(t *testing.T) {
	cases := map[string]jobs.Class{
		"moderated":          jobs.Moderation,
		"invalid_parameters": jobs.Refused,
		"charging_failed":    jobs.Money,
		"timeout":            jobs.Unavailable,
		"model_error":        jobs.ProviderFailed,
		"dependency_failed":  jobs.ProviderFailed,
		"internal_error":     jobs.ProviderFailed,
		"something new":      jobs.ProviderFailed,
	}
	for reason, class := range cases {
		pe := failedError(reason, "said "+reason, testKey)
		if pe.Class != class {
			t.Errorf("%s: class %s, want %s", reason, pe.Class, class)
		}
		if pe.Said() != "said "+reason {
			t.Errorf("%s: Said = %q", reason, pe.Said())
		}
	}
	// charging_failed is money, and the key's status says so.
	var ks interface{ KeyStatus() string }
	if pe := failedError("charging_failed", "", ""); !errors.As(pe, &ks) || ks.KeyStatus() != "no_credits" {
		t.Errorf("charging_failed leaves the key as it was")
	}
}

func TestSubmitSurfacesAnAPIErrorWithItsClass(t *testing.T) {
	f := serve(t, func(seen) reply {
		return jsonReply(401, `{"detail":{"type":"authentication_error","message":"Invalid `+testKey+`"}}`)
	})
	_, err := submit(t, f.provider(""), jobOf(t, "eleven_v4", catalog.Speech, "Hello", nil))
	pe := asJobError(t, err)
	if pe.Class != jobs.Key || strings.Contains(err.Error(), testKey) {
		t.Fatalf("error = %v", err)
	}
	var ks interface{ KeyStatus() string }
	if !errors.As(err, &ks) || ks.KeyStatus() != "invalid" {
		t.Errorf("KeyStatus is not invalid")
	}
}

func TestErrorBodyForms(t *testing.T) {
	cases := []struct{ body, code, msg string }{
		{`{"detail":{"type":"t","code":"c","message":"m","param":"p"}}`, "c", "m (p)"},
		{`{"detail":{"status":"quota_exceeded","message":"m"}}`, "quota_exceeded", "m"},
		{`{"detail":{"type":"only_type"}}`, "only_type", ""},
		{`{"detail":"plain"}`, "", "plain"},
		{`{"detail":[{"loc":["body","a","b"],"msg":"x"},{"loc":["body"],"msg":"y"}]}`, "validation_error", "a.b: x; y"},
		{`{"message":"gateway words"}`, "", "gateway words"},
	}
	for _, c := range cases {
		code, msg, ok := errorBody([]byte(c.body))
		if !ok || code != c.code || msg != c.msg {
			t.Errorf("%s: got %q %q %v", c.body, code, msg, ok)
		}
	}
	for _, bad := range []string{``, `nope`, `{}`, `{"detail":null}`, `{"detail":{}}`, `{"detail":""}`} {
		if _, _, ok := errorBody([]byte(bad)); ok {
			t.Errorf("%q read as an error", bad)
		}
	}
}

func TestTransportErrorKeepsNoSignedLinks(t *testing.T) {
	p := New(Config{Base: "https://127.0.0.1:1", Key: func(context.Context, jobs.Job) (string, string, error) { return testKey, "", nil }})
	_, err := p.Submit(context.Background(), jobOf(t, "eleven_v4", catalog.Speech, "Hello", nil))
	pe := asJobError(t, err)
	if pe.Class != jobs.Unavailable || strings.Contains(err.Error(), testKey) {
		t.Fatalf("error = %v", err)
	}
}

// A refusal for what the key may do says what is wrong in ElevenLabs' words,
// so the person can enable the permission; it is not asked to replace a
// working key.
func TestAPermissionRefusalIsSaidNotAKeyError(t *testing.T) {
	for _, body := range []string{
		`{"detail":{"status":"missing_permissions","message":"The key lacks user_read."}}`,
		`{"detail":{"type":"authorization_error","code":"missing_permissions","message":"The key lacks user_read."}}`,
		`{"detail":{"code":"x","status":"missing_permissions","message":"The key lacks user_read."}}`,
	} {
		for _, status := range []int{401, 403} {
			pe := statusError(status, nil, []byte(body), testKey)
			var ae *APIError
			if !errors.As(pe, &ae) || pe.Class != jobs.Refused || ae.KeyStatus() != "" || ae.Said() != "The key lacks user_read." {
				t.Errorf("%d %s: class %s, error %#v", status, body, pe.Class, ae)
			}
		}
	}
}

// Only a 402 of a Flows call closes the Image & Video flows of the key: the
// same word from dubbing or voice cloning says nothing about Flows.
func TestOnlyAFlowsPaidPlanClearsImageVideo(t *testing.T) {
	const body = `{"detail":{"code":"paid_plan_required","message":"Upgrade."}}`
	var ae *APIError
	pe := statusError(402, nil, []byte(body), testKey)
	if !errors.As(pe, &ae) || ae.ClearsImageVideo() {
		t.Fatalf("a 402 of an unmarked call clears: %#v", ae)
	}
	forFlow(pe)
	if !ae.ClearsImageVideo() {
		t.Error("a 402 of a Flows call does not clear")
	}
	for _, other := range []struct {
		status int
		body   string
	}{
		{402, `{"detail":{"code":"insufficient_credits","message":"Out."}}`},
		{403, `{"detail":{"status":"missing_permissions","message":"x"}}`},
		{401, `{"detail":"nope"}`},
	} {
		pe := forFlow(statusError(other.status, nil, []byte(other.body), testKey))
		if !errors.As(pe, &ae) || ae.ClearsImageVideo() {
			t.Errorf("%d %s clears", other.status, other.body)
		}
	}
}
