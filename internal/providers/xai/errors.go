// SPDX-License-Identifier: Apache-2.0
package xai

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/jobs"
)

// Key statuses an answer proves, as internal/keys names them.
const (
	statusInvalid   = "invalid"
	statusNoCredits = "no_credits"
)

// APIError is a failure SpaceXSI reported: an answer that is not a 2xx, or a
// video that failed. It carries SpaceXSI's words but never the prompt, and
// never a key: keys are cut out of every message.
type APIError struct {
	// Status is the HTTP status; 200 for a video that failed after
	// SpaceXSI took it.
	Status int
	// Code is SpaceXSI's, such as invalid-argument on an HTTP error, or
	// invalid_argument on a failed video.
	Code    string
	Message string
	// Failed: a video SpaceXSI took and then failed.
	Failed bool
	// noBody: the answer had no error of SpaceXSI's, and Message is the
	// status's name, such as Cloudflare's page for a 524.
	noBody bool
}

// Said is SpaceXSI's words, for the person: none when the answer was not
// SpaceXSI's, since the status's name is framy's.
func (e *APIError) Said() string {
	if e.noBody {
		return ""
	}
	return e.Message
}

func (e *APIError) Error() string {
	var b strings.Builder
	if e.Failed {
		b.WriteString("spacexsi failed the video")
	} else {
		fmt.Fprintf(&b, "spacexsi %d", e.Status)
	}
	if e.Code != "" {
		b.WriteString(" " + e.Code)
	}
	if e.Message != "" {
		b.WriteString(": " + e.Message)
	}
	return b.String()
}

// The words of SpaceXSI's answers that framy reads. Only the money words
// are not in SpaceXSI's documentation: they are those of the answers people
// have shown for a team with no credits ("has either used all available
// credits or reached its monthly spending limit", "doesn't have any credits
// yet"), under a 403 or a 429.
var (
	badKeyWords     = regexp.MustCompile(`(?i)incorrect api key|api key is invalid|invalid api key`)
	blockedWords    = regexp.MustCompile(`(?i)\b(api key|team)\b[^.]*\bis (blocked|disabled)\b`)
	moneyWords      = regexp.MustCompile(`(?i)\bcredits?\b|spending limit|insufficient (balance|funds)`)
	moderationWords = regexp.MustCompile(`(?i)moderat|content polic|usage (guidelines|policy)|violat|unsafe|inappropriate|not allowed to generate`)
	regionWords     = regexp.MustCompile(`(?i)not available in your (country|region)|(country|region|territory) (is )?not supported`)
)

// KeyStatus tells the store of people's keys (internal/keys) what the answer
// proves about the key: one SpaceXSI does not know, or one it blocked, is
// invalid; a team out of credits has none. Anything else proves nothing,
// such as a key restricted to other models.
func (e *APIError) KeyStatus() string {
	switch {
	case e.money():
		return statusNoCredits
	case e.badKey(), e.Status == http.StatusForbidden && blockedWords.MatchString(e.Message):
		return statusInvalid
	}
	return ""
}

// badKey: SpaceXSI does not know the key. Without one it answers 401; with
// a wrong one, a 400 that says so.
func (e *APIError) badKey() bool {
	return !e.Failed && (e.Status == http.StatusUnauthorized ||
		e.Status == http.StatusBadRequest && badKeyWords.MatchString(e.Message))
}

func (e *APIError) money() bool {
	return e.Status == http.StatusPaymentRequired ||
		(e.Status == http.StatusForbidden || e.Status == http.StatusTooManyRequests || e.Failed) && moneyWords.MatchString(e.Message)
}

// class is what the queue does with an HTTP error. Only a refusal before the
// run started is tried again: a 429 for the rate, a 503, a request
// Cloudflare could not hand on. A 500 or a 502 is not: nobody can tell
// whether the run was paid.
func (e *APIError) class() jobs.Class {
	switch s := e.Status; {
	case e.money():
		return jobs.Money
	case e.badKey():
		return jobs.Key
	case s == http.StatusForbidden && regionWords.MatchString(e.Message):
		return jobs.Region
	case s == http.StatusForbidden:
		// A blocked key or team, or a key whose ACLs leave out the
		// endpoint or the model.
		return jobs.Key
	case s == http.StatusTooManyRequests:
		return jobs.RateLimited
	case s == http.StatusServiceUnavailable || unreached[s]:
		return jobs.Unavailable
	case s == http.StatusRequestTimeout || s == http.StatusGatewayTimeout || s == 524:
		// The run may go on, and be paid, after the answer gave up.
		return jobs.Timeout
	case s >= 400 && s < 500 && moderationWords.MatchString(e.Message):
		return jobs.Moderation
	case s >= 400 && s < 500:
		// A setting or a file SpaceXSI refused, or a model it does not
		// know (404).
		return jobs.Refused
	}
	return jobs.ProviderFailed
}

// unreached are the answers of Cloudflare, in front of the API, for a
// request it could not hand on (521, 522, 523, 525, 526): nothing ran,
// nothing was billed and sending it again is safe. A 520 and a 524 came
// after SpaceXSI had the request.
var unreached = map[int]bool{521: true, 522: true, 523: true, 525: true, 526: true}

// errorBody reads SpaceXSI's error: {"code": "…", "error": "…"}, or the
// OpenAI-shaped {"error": {"message", "code"}} its compatible routes write.
func errorBody(data []byte) (code, message string, ok bool) {
	var flat struct {
		Code  json.RawMessage `json:"code"`
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(data, &flat) != nil || len(flat.Error) == 0 {
		return "", "", false
	}
	if json.Unmarshal(flat.Error, &message) == nil {
		return text(flat.Code), message, true
	}
	var nested struct {
		Message string          `json:"message"`
		Code    json.RawMessage `json:"code"`
	}
	if json.Unmarshal(flat.Error, &nested) != nil {
		return "", "", false
	}
	return text(nested.Code), nested.Message, true
}

func text(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}

// statusError reads an answer that is not a 2xx. key is cut out of the
// message.
func statusError(status int, h http.Header, data []byte, key string) *jobs.Error {
	e := &APIError{Status: status}
	if code, msg, ok := errorBody(data); ok {
		e.Code, e.Message = scrub(code, key), scrub(strings.TrimSpace(msg), key)
	} else {
		e.Message, e.noBody = http.StatusText(status), true
	}
	pe := &jobs.Error{Class: e.class(), Err: e}
	if pe.Class == jobs.RateLimited || pe.Class == jobs.Unavailable {
		pe.RetryAfter = retryAfter(h, time.Now())
	}
	return pe
}

// failedError reads a video SpaceXSI took and then failed:
// error {code, message}, code one of invalid_argument (a bad input, or
// moderation), permission_denied, failed_precondition (the model or the
// settings do not have what was asked), service_unavailable and
// internal_error. The run started, so nothing is tried again.
func failedError(code, message, key string) *jobs.Error {
	e := &APIError{Status: http.StatusOK, Failed: true, Code: scrub(code, key), Message: scrub(strings.TrimSpace(message), key)}
	class := jobs.ProviderFailed
	switch {
	case e.money():
		class = jobs.Money
	case moderationWords.MatchString(e.Message):
		class = jobs.Moderation
	case code == "invalid_argument", code == "failed_precondition":
		class = jobs.Refused
	case code == "permission_denied":
		class = jobs.Key
	}
	return &jobs.Error{Class: class, Err: e}
}

// keyShape matches a SpaceXSI key, or the part of one an answer echoes.
var keyShape = regexp.MustCompile(`\bxai-[A-Za-z0-9_*.\-]+`)

// scrub takes a key out of a message that is stored and logged.
func scrub(s, key string) string {
	if key != "" {
		s = strings.ReplaceAll(s, key, "<key>")
	}
	return keyShape.ReplaceAllString(s, "<key>")
}

// retryAfter reads Retry-After as seconds or as a date. SpaceXSI documents
// none; it is read in case one comes.
func retryAfter(h http.Header, now time.Time) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if secs, err := strconv.ParseInt(v, 10, 64); err == nil {
		return max(time.Duration(secs)*time.Second, 0)
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(t.Sub(now), 0)
	}
	return 0
}

// refused is a run the adapter does not send, since it would fail: framy's
// own words, before anything reaches the provider.
func refused(format string, args ...any) *jobs.Error {
	return &jobs.Error{Class: jobs.Invalid, Err: fmt.Errorf(format, args...)}
}
