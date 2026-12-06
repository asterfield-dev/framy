// SPDX-License-Identifier: Apache-2.0
package elevenlabs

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

// APIError is a failure ElevenLabs reported: an answer that is not a 2xx, or
// a generation it took and then failed. It carries ElevenLabs' words but never
// the prompt, and never a key: keys are cut out of every message.
type APIError struct {
	// Status is the HTTP status; 200 for a generation that failed after
	// ElevenLabs took it.
	Status int
	// Code is ElevenLabs' own: detail.code, or detail.status in the older
	// form of its answers, or a generation's failure_reason.
	Code    string
	Message string
	// Failed: a generation or a dubbing that ElevenLabs took and then failed.
	Failed bool
	// forFlow: the call was a Flows one (flows.go), so a 402 for the plan says
	// the key's plan has no Image & Video flows.
	forFlow bool
	// noBody: the answer had no error of ElevenLabs', and Message is the
	// status's name, such as Cloudflare's page for a 524.
	noBody bool
}

// Said is ElevenLabs' words, for the person: none when the answer was not
// ElevenLabs', since the status's name is framy's.
func (e *APIError) Said() string {
	if e.noBody {
		return ""
	}
	return e.Message
}

func (e *APIError) Error() string {
	var b strings.Builder
	if e.Failed {
		b.WriteString("elevenlabs failed the run")
	} else {
		fmt.Fprintf(&b, "elevenlabs %d", e.Status)
	}
	if e.Code != "" {
		b.WriteString(" " + e.Code)
	}
	if e.Message != "" {
		b.WriteString(": " + e.Message)
	}
	return b.String()
}

// The words of ElevenLabs' answers that framy reads. Only the code of a
// quota and of a plan that lacks the feature are documented.
var (
	moderationWords = regexp.MustCompile(`(?i)moderat|content.?polic|against.?(our|the)?.?polic|violat|unsafe|prohibited|inappropriate`)
	keyShape        = regexp.MustCompile(`\bsk_[0-9a-fA-F*.]{8,}`)
)

// moneyCodes are the codes under which ElevenLabs says the account is out of
// credits or characters. The older form of the answer is a 401 with the
// status quota_exceeded, so the code decides before the HTTP status does.
var moneyCodes = map[string]bool{
	"quota_exceeded":            true,
	"insufficient_credits":      true,
	"credits_exhausted":         true,
	"payment_required":          true,
	"payment_failed":            true,
	"billing_issue":             true,
	"max_credit_limit_exceeded": true,
}

// KeyStatus tells the store of people's keys (internal/keys) what the answer
// proves about the key: one ElevenLabs does not know is invalid, an account
// out of credits has none. A plan that lacks the feature (a Free key asking
// for Flows, say) proves nothing: the same key still speaks, so the key's
// status stays as it is.
func (e *APIError) KeyStatus() string {
	switch {
	case e.money():
		return statusNoCredits
	case e.badKey():
		return statusInvalid
	}
	return ""
}

// ClearsImageVideo tells the store of people's keys (internal/keys) that a
// Flows call was refused for the plan, so the connection's Image & Video
// capability closes while the key keeps its status. A 402 of any other call
// (dubbing, voice cloning) says nothing about Flows.
func (e *APIError) ClearsImageVideo() bool { return e.forFlow && e.paidPlan() }

// permissionCodes are the words under which ElevenLabs refuses a call for what
// the key may do, not for who it is: a key scoped without the permission, or
// an account it flagged for unusual activity. The key itself is good, and
// replacing it would not help, so they say what is wrong and move no status,
// at any HTTP status, a 401 included.
var permissionCodes = map[string]bool{
	"missing_permissions":       true,
	"detected_unusual_activity": true,
}

func (e *APIError) permission() bool { return !e.Failed && permissionCodes[strings.ToLower(e.Code)] }

// paidPlan: the key's plan does not include what was asked.
func (e *APIError) paidPlan() bool {
	return !e.Failed && e.Status == http.StatusPaymentRequired && strings.EqualFold(e.Code, "paid_plan_required")
}

func (e *APIError) money() bool {
	if e.paidPlan() {
		return false
	}
	if moneyCodes[strings.ToLower(e.Code)] {
		return true
	}
	if e.Failed {
		return strings.EqualFold(e.Code, "charging_failed")
	}
	return e.Status == http.StatusPaymentRequired
}

func (e *APIError) badKey() bool {
	if e.Failed || e.money() || e.permission() {
		return false
	}
	if e.Status == http.StatusUnauthorized {
		return true
	}
	c := strings.ToLower(e.Code)
	return c == "authentication_error" || c == "invalid_api_key"
}

// class is what the queue does with an answer. Only a refusal before the run
// started is tried again: a 429 for the rate, a 5xx that says nothing ran. A
// request ElevenLabs gave up on (408, 504, 524) may go on and be paid, so it
// is a timeout, not a retry.
func (e *APIError) class() jobs.Class {
	s := e.Status
	switch {
	case e.Failed:
		return failureClass(e.Code, e.Message)
	case e.paidPlan():
		return jobs.Refused
	case e.money():
		return jobs.Money
	case e.permission():
		return jobs.Refused
	case e.badKey():
		return jobs.Key
	case s == http.StatusForbidden:
		// A key restricted to other endpoints, a workspace not yet approved
		// for a model, or an account blocked: the key is not at fault, so the
		// person is told what ElevenLabs said, not asked for another key.
		return jobs.Refused
	case s == http.StatusTooManyRequests:
		return jobs.RateLimited
	case s == http.StatusRequestTimeout || s == http.StatusGatewayTimeout || s == 524:
		return jobs.Timeout
	case s >= 500:
		return jobs.Unavailable
	case s >= 400 && moderationWords.MatchString(e.Code+" "+e.Message):
		return jobs.Moderation
	case s >= 400:
		// A setting or a file ElevenLabs refused, a voice or a model it does
		// not know (404).
		return jobs.Refused
	}
	return jobs.ProviderFailed
}

// failureClass maps a generation's failure_reason.
func failureClass(reason, msg string) jobs.Class {
	switch strings.ToLower(reason) {
	case "moderated":
		return jobs.Moderation
	case "invalid_parameters":
		return jobs.Refused
	case "charging_failed":
		return jobs.Money
	case "timeout":
		return jobs.Unavailable
	case "model_error", "dependency_failed", "internal_error":
		return jobs.ProviderFailed
	}
	if moderationWords.MatchString(msg) {
		return jobs.Moderation
	}
	return jobs.ProviderFailed
}

// statusError reads an answer that is not a 2xx. key is cut out of the
// message.
func statusError(status int, h http.Header, data []byte, key string) *jobs.Error {
	e := &APIError{Status: status}
	if code, msg, ok := errorBody(data); ok {
		e.Code, e.Message = scrub(code, key), scrub(msg, key)
	} else {
		e.Message, e.noBody = http.StatusText(status), true
	}
	pe := &jobs.Error{Class: e.class(), Err: e}
	if pe.Class == jobs.RateLimited || pe.Class == jobs.Unavailable {
		pe.RetryAfter = retryAfter(h, time.Now())
	}
	return pe
}

// failedError reads a generation ElevenLabs took and then failed
// (failure_reason and error_message), or a dubbing that failed (error code and
// message). The run started, so nothing is tried again.
func failedError(reason, msg, key string) *jobs.Error {
	e := &APIError{Status: http.StatusOK, Failed: true, Code: scrub(reason, key), Message: scrub(msg, key)}
	return &jobs.Error{Class: e.class(), Err: e}
}

// errorBody reads ElevenLabs' error: {"detail": {"type", "code", "message",
// "param"}}, its older {"detail": {"status", "message"}}, a plain string
// detail, or the list of {"loc", "msg"} a 422 brings.
func errorBody(data []byte) (code, message string, ok bool) {
	var top struct {
		Detail json.RawMessage `json:"detail"`
		// Some gateways answer {"error": ...} or {"message": ...}.
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &top) != nil {
		return "", "", false
	}
	if len(top.Detail) == 0 || string(top.Detail) == "null" {
		if top.Message != "" {
			return "", top.Message, true
		}
		return "", "", false
	}
	var s string
	if json.Unmarshal(top.Detail, &s) == nil {
		return "", s, s != ""
	}
	var obj struct {
		Type    string `json:"type"`
		Code    string `json:"code"`
		Status  string `json:"status"`
		Message string `json:"message"`
		Param   string `json:"param"`
	}
	if json.Unmarshal(top.Detail, &obj) == nil && (obj.Code != "" || obj.Status != "" || obj.Message != "" || obj.Type != "") {
		code = obj.Code
		if code == "" || permissionCodes[strings.ToLower(obj.Status)] {
			// The older form's status says what the key lacks even when a
			// code of its own stands beside it.
			if obj.Status != "" {
				code = obj.Status
			}
		}
		if code == "" {
			code = obj.Type
		}
		message = obj.Message
		if obj.Param != "" && message != "" {
			message += " (" + obj.Param + ")"
		}
		return code, message, true
	}
	var list []struct {
		Loc []any  `json:"loc"`
		Msg string `json:"msg"`
	}
	if json.Unmarshal(top.Detail, &list) == nil && len(list) > 0 {
		var parts []string
		for i, it := range list {
			if i == 3 {
				parts = append(parts, "and more")
				break
			}
			where := make([]string, 0, len(it.Loc))
			for _, l := range it.Loc {
				if s := fmt.Sprint(l); s != "body" {
					where = append(where, s)
				}
			}
			if len(where) > 0 {
				parts = append(parts, strings.Join(where, ".")+": "+it.Msg)
			} else {
				parts = append(parts, it.Msg)
			}
		}
		return "validation_error", strings.Join(parts, "; "), true
	}
	return "", "", false
}

// scrub takes a key out of a message that is stored and logged, and cuts a
// long one short.
func scrub(s, key string) string {
	s = strings.TrimSpace(s)
	if key != "" {
		s = strings.ReplaceAll(s, key, "<key>")
	}
	s = keyShape.ReplaceAllString(s, "<key>")
	if r := []rune(s); len(r) > 400 {
		s = string(r[:400])
	}
	return s
}

// retryAfter reads Retry-After as seconds or as a date.
func retryAfter(h http.Header, now time.Time) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

func refused(format string, args ...any) *jobs.Error {
	return &jobs.Error{Class: jobs.Refused, Err: fmt.Errorf(format, args...)}
}
