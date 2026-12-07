// SPDX-License-Identifier: Apache-2.0
package fal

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

// APIError is a failure fal.ai reported: an answer that is not a 2xx, or a
// run its runner failed. It carries fal's words but never the prompt, and
// never a key: keys are cut out of every message.
type APIError struct {
	// Status is the HTTP status; 0 for a run that failed after fal took it.
	Status int
	// Type is fal's kind of error, such as content_policy_violation: the
	// type of the first detail of a 422, error.type of the platform API, or
	// the error_type of a failed run.
	Type    string
	Message string
	// Failed: a run fal took and its runner then failed.
	Failed bool
	// noBody: the answer had no words of fal's, and Message is framy's,
	// such as the status's name for Cloudflare's page of a 524.
	noBody bool
}

// Said is fal's words, for the person.
func (e *APIError) Said() string {
	if e.noBody {
		return ""
	}
	return e.Message
}

func (e *APIError) Error() string {
	var b strings.Builder
	if e.Failed {
		b.WriteString("fal.ai failed the run")
	} else {
		fmt.Fprintf(&b, "fal.ai %d", e.Status)
	}
	if e.Type != "" {
		b.WriteString(" " + e.Type)
	}
	if e.Message != "" {
		b.WriteString(": " + e.Message)
	}
	return b.String()
}

// The words of fal's answers framy reads. An account with no balance gets
// a 403 "User is locked. Reason: Exhausted balance. Top up your balance at
// fal.ai/dashboard/billing."
var (
	moneyWords      = regexp.MustCompile(`(?i)exhausted balance|insufficient|\bcredits?\b|top up|user is locked|billing`)
	moderationWords = regexp.MustCompile(`(?i)content[ _]?polic|nsfw|safety|moderat|flagged|inappropriate`)
)

// KeyStatus tells the store of people's keys (internal/keys) what the answer
// proves about the key: one fal does not know is invalid; an account with no
// balance has none. A 403 for anything else proves nothing, such as a key
// whose scope leaves out the model.
func (e *APIError) KeyStatus() string {
	switch {
	case e.money():
		return statusNoCredits
	case !e.Failed && e.Status == http.StatusUnauthorized:
		return statusInvalid
	}
	return ""
}

func (e *APIError) money() bool {
	return e.Status == http.StatusPaymentRequired || e.Status == http.StatusForbidden && moneyWords.MatchString(e.Message)
}

func (e *APIError) moderated() bool {
	return e.Type == "content_policy_violation" || moderationWords.MatchString(e.Message)
}

// class is what the queue does with an HTTP error. Only a refusal before the
// run started is tried again: a 429, a 503, a request Cloudflare could not
// hand on. A 500 or a 502 is not: nobody can tell whether the run was queued
// and will be paid.
func (e *APIError) class() jobs.Class {
	switch s := e.Status; {
	case e.money():
		return jobs.Money
	case s == http.StatusUnauthorized, s == http.StatusForbidden:
		// A key fal does not know, or one whose scope leaves out the model.
		return jobs.Key
	case s == http.StatusTooManyRequests:
		return jobs.RateLimited
	case s == http.StatusServiceUnavailable || unreached[s]:
		return jobs.Unavailable
	case s == http.StatusRequestTimeout || s == http.StatusGatewayTimeout || s == 524:
		// The run may go on, and be paid, after the answer gave up.
		return jobs.Timeout
	case s >= 400 && s < 500 && e.moderated():
		return jobs.Moderation
	case s >= 400 && s < 500:
		// A setting or a file fal refused (422), or an endpoint it does not
		// know (404).
		return jobs.Refused
	}
	return jobs.ProviderFailed
}

// unreached are the answers of Cloudflare, in front of fal, for a request it
// could not hand on (521, 522, 523, 525, 526): nothing ran, nothing was
// billed and sending it again is safe. A 520 and a 524 came after fal had the
// request.
var unreached = map[int]bool{521: true, 522: true, 523: true, 525: true, 526: true}

// errorBody reads fal's error: {"detail": "…"}, a validation error
// {"detail": [{"loc", "msg", "type"}]}, or the platform API's
// {"error": {"type", "message"}}.
func errorBody(data []byte) (typ, message string, ok bool) {
	var env struct {
		Detail  json.RawMessage `json:"detail"`
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(data, &env) != nil {
		return "", "", false
	}
	if len(env.Detail) > 0 {
		var s string
		if json.Unmarshal(env.Detail, &s) == nil {
			return "", s, true
		}
		var list []struct {
			Loc  []any  `json:"loc"`
			Msg  string `json:"msg"`
			Type string `json:"type"`
		}
		if json.Unmarshal(env.Detail, &list) == nil && len(list) > 0 {
			d := list[0]
			msg := d.Msg
			if f := field(d.Loc); f != "" && msg != "" {
				msg = f + ": " + msg
			}
			return d.Type, msg, true
		}
	}
	if len(env.Error) > 0 {
		var s string
		if json.Unmarshal(env.Error, &s) == nil {
			return "", s, true
		}
		var obj struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		if json.Unmarshal(env.Error, &obj) == nil && (obj.Type != "" || obj.Message != "") {
			return obj.Type, obj.Message, true
		}
	}
	if env.Message != "" {
		return "", env.Message, true
	}
	return "", "", false
}

// field names the field a validation error is about, without "body": its
// loc is ["body", "image_url"].
func field(loc []any) string {
	var parts []string
	for _, x := range loc {
		s := fmt.Sprint(x)
		if s == "body" && len(parts) == 0 {
			continue
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, ".")
}

// statusError reads an answer that is not a 2xx. key is cut out of the
// message.
func statusError(status int, h http.Header, data []byte, key string) *jobs.Error {
	e := &APIError{Status: status}
	if typ, msg, ok := errorBody(data); ok {
		e.Type, e.Message = clipWords(scrub(typ, key)), clipWords(scrub(strings.TrimSpace(msg), key))
	} else {
		e.Message, e.noBody = http.StatusText(status), true
	}
	pe := &jobs.Error{Class: e.class(), Err: e}
	if pe.Class == jobs.RateLimited || pe.Class == jobs.Unavailable {
		pe.RetryAfter = retryAfter(h, time.Now())
	}
	return pe
}

// runError reads a run fal took and its runner then failed, from the
// error_type and error of its status. The run started, so nothing is tried
// again.
func runError(typ, message, key string) *jobs.Error {
	e := &APIError{Failed: true, Type: clipWords(scrub(typ, key)), Message: clipWords(scrub(strings.TrimSpace(message), key))}
	if e.Message == "" {
		e.Message, e.noBody = "no reason given", true
	}
	class := jobs.ProviderFailed
	switch {
	case e.moderated():
		class = jobs.Moderation
	case e.Type == "generation_timeout" || e.Type == "request_timeout":
		class = jobs.Timeout
	case refusedTypes[e.Type] || strings.HasPrefix(e.Type, "image_") || strings.HasPrefix(e.Type, "file_") ||
		strings.HasPrefix(e.Type, "audio_") || strings.HasPrefix(e.Type, "video_"):
		// The run's input was not one the model takes.
		class = jobs.Refused
	}
	return &jobs.Error{Class: class, Err: e}
}

// refusedTypes are fal's error types for an input the model does not take.
var refusedTypes = map[string]bool{
	"face_detection_error": true, "feature_not_supported": true, "greater_than": true, "greater_than_equal": true,
	"less_than": true, "less_than_equal": true, "one_of": true, "sequence_too_long": true, "sequence_too_short": true,
	"invalid_archive": true, "archive_file_count_below_minimum": true, "archive_file_count_exceeds_maximum": true,
}

// keyShape matches a fal key, or what an answer echoes of one: an id, a
// colon and a secret of hex digits (internal/keys, falKey).
var keyShape = regexp.MustCompile(`(?:fal_[A-Za-z0-9_-]{16,}|[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}):[0-9a-fA-F*]{8,}`)

// scrub takes a key out of a message that is stored and logged.
func scrub(s, key string) string {
	if key != "" {
		s = strings.ReplaceAll(s, key, "<key>")
		if _, secret, ok := strings.Cut(key, ":"); ok && len(secret) >= 8 {
			s = strings.ReplaceAll(s, secret, "<key>")
		}
	}
	return keyShape.ReplaceAllString(s, "<key>")
}

// clipWords keeps fal's words to a size a row and a person's reason can
// hold.
func clipWords(s string) string {
	const limit = 500
	if len(s) <= limit {
		return s
	}
	return strings.ToValidUTF8(s[:limit], "")
}

// retryAfter reads Retry-After as seconds or as a date.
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
