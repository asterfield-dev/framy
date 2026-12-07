// SPDX-License-Identifier: Apache-2.0
package fal

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/jobs"
)

func TestStatusErrorsAreClassedAsTheQueueNeedsThem(t *testing.T) {
	for _, tc := range []struct {
		status    int
		body      string
		class     jobs.Class
		keyStatus string
		said      string
	}{
		{401, `{"detail":"Invalid key"}`, jobs.Key, "invalid", "Invalid key"},
		{401, `{"error":{"type":"authorization_error","message":"No user found for Key ID"}}`, jobs.Key, "invalid", "No user found for Key ID"},
		{403, `{"detail":"User is locked. Reason: Exhausted balance."}`, jobs.Money, "no_credits", "User is locked. Reason: Exhausted balance."},
		{403, `{"detail":"Insufficient credits"}`, jobs.Money, "no_credits", "Insufficient credits"},
		{403, `{"detail":"Forbidden"}`, jobs.Key, "", "Forbidden"},
		{402, `{}`, jobs.Money, "no_credits", ""},
		{422, `{"detail":[{"loc":["body","prompt"],"msg":"NSFW content detected","type":"value_error"}]}`, jobs.Moderation, "", "prompt: NSFW content detected"},
		{422, `{"detail":[{"loc":["body"],"msg":"x","type":"content_policy_violation"}]}`, jobs.Moderation, "", "x"},
		{422, `{"detail":[{"loc":["body","num_images"],"msg":"must be at most 4","type":"less_than_equal"}]}`, jobs.Refused, "", "num_images: must be at most 4"},
		{400, `{"detail":"Bad request"}`, jobs.Refused, "", "Bad request"},
		{404, `{"detail":"Application not found"}`, jobs.Refused, "", "Application not found"},
		{408, ``, jobs.Timeout, "", ""},
		{429, `{"detail":"Rate limited"}`, jobs.RateLimited, "", "Rate limited"},
		{500, `{"detail":"Internal error"}`, jobs.ProviderFailed, "", "Internal error"},
		{502, `<html>bad gateway</html>`, jobs.ProviderFailed, "", ""},
		{503, ``, jobs.Unavailable, "", ""},
		{504, ``, jobs.Timeout, "", ""},
		{522, `<html>cloudflare</html>`, jobs.Unavailable, "", ""},
		{524, ``, jobs.Timeout, "", ""},
	} {
		pe := statusError(tc.status, http.Header{}, []byte(tc.body), testKey)
		var e *APIError
		if !errors.As(pe, &e) {
			t.Fatalf("%d: %v", tc.status, pe)
		}
		if pe.Class != tc.class || e.KeyStatus() != tc.keyStatus || pe.Said() != tc.said {
			t.Errorf("%d %s: class %s, key status %q, said %q", tc.status, tc.body, pe.Class, e.KeyStatus(), pe.Said())
		}
	}
}

func TestOnlyARefusalBeforeTheRunWaitsItsRetryAfter(t *testing.T) {
	h := http.Header{"Retry-After": {"30"}}
	if pe := statusError(429, h, nil, ""); pe.RetryAfter != 30*time.Second {
		t.Errorf("429 waits %s", pe.RetryAfter)
	}
	if pe := statusError(422, h, nil, ""); pe.RetryAfter != 0 {
		t.Errorf("422 waits %s", pe.RetryAfter)
	}
	date := http.Header{"Retry-After": {time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)}}
	if pe := statusError(503, date, nil, ""); pe.RetryAfter <= 0 || pe.RetryAfter > time.Minute {
		t.Errorf("503 with a date waits %s", pe.RetryAfter)
	}
}

func TestAFailedRunIsClassedByItsType(t *testing.T) {
	for _, tc := range []struct {
		typ, msg string
		class    jobs.Class
	}{
		{"content_policy_violation", "flagged", jobs.Moderation},
		{"", "The output was flagged by the safety checker", jobs.Moderation},
		{"image_too_small", "Image too small", jobs.Refused},
		{"face_detection_error", "No face found", jobs.Refused},
		{"generation_timeout", "took too long", jobs.Timeout},
		{"internal_server_error", "", jobs.ProviderFailed},
		{"downstream_service_error", "upstream failed", jobs.ProviderFailed},
	} {
		pe := runError(tc.typ, tc.msg, "")
		if pe.Class != tc.class {
			t.Errorf("%s %q: %s", tc.typ, tc.msg, pe.Class)
		}
		if tc.msg == "" && pe.Said() != "" {
			t.Errorf("framy's words were given as fal's: %q", pe.Said())
		}
	}
}

func TestAKeyIsCutOutOfEveryMessage(t *testing.T) {
	other := "fal_abcdefghijklmnopqrst:0011223344556677889900aabbccddee"
	body := `{"detail":"key ` + testKey + ` and ` + other + ` and the secret 00112233445566778899aabbccddeeff alone"}`
	pe := statusError(401, nil, []byte(body), testKey)
	for _, leak := range []string{testKey, other, "00112233445566778899aabbccddeeff", "0011223344556677889900aabbccddee"} {
		if strings.Contains(pe.Error(), leak) || strings.Contains(pe.Said(), leak) {
			t.Errorf("%q is in %q", leak, pe.Error())
		}
	}
	if pe := runError("x", "the key "+testKey, testKey); strings.Contains(pe.Error(), testKey) {
		t.Errorf("the key is in %q", pe.Error())
	}
}

func TestALongMessageIsClipped(t *testing.T) {
	pe := statusError(400, nil, []byte(`{"detail":"`+strings.Repeat("é", 600)+`"}`), "")
	if n := len(pe.Said()); n > 500 || n == 0 || !strings.HasPrefix(pe.Said(), "é") {
		t.Errorf("%d bytes", n)
	}
}
