// SPDX-License-Identifier: Apache-2.0
package alibaba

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

const (
	statusInvalid   = "invalid"
	statusNoCredits = "no_credits"
)

// APIError is a failure Alibaba Model Studio reported. Keys are stripped from
// every message before it is stored or returned.
type APIError struct {
	Status  int
	Code    string
	Message string
	Failed  bool
	noBody  bool
}

// Said returns Alibaba's own error text for display to the person.
func (e *APIError) Said() string {
	if e.noBody {
		return ""
	}
	return e.Message
}

func (e *APIError) Error() string {
	var b strings.Builder
	if e.Failed {
		b.WriteString("alibaba failed the task")
	} else {
		fmt.Fprintf(&b, "alibaba %d", e.Status)
	}
	if e.Code != "" {
		b.WriteString(" " + e.Code)
	}
	if e.Message != "" {
		b.WriteString(": " + e.Message)
	}
	return b.String()
}

var (
	keyPattern      = regexp.MustCompile(`sk-[A-Za-z0-9_-]{8,}`)
	moneyWords      = regexp.MustCompile(`(?i)arrearage|overdue|quota|credit|insufficient|balance|exhausted|free tier|subscription`)
	moderationWords = regexp.MustCompile(`(?i)inappropriate|data.?inspection|moderat|unsafe|prohibited|content.?filter|content.?policy`)
	badKeyWords     = regexp.MustCompile(`(?i)invalid.?api.?key|incorrect api key|unauthorized|authentication`)
)

// KeyStatus tells internal/keys what an answer proves about the stored key.
func (e *APIError) KeyStatus() string {
	switch {
	case e.money():
		return statusNoCredits
	case e.badKey():
		return statusInvalid
	}
	return ""
}

func (e *APIError) badKey() bool {
	if e.Status == http.StatusUnauthorized {
		return true
	}
	return badKeyWords.MatchString(e.Code) || badKeyWords.MatchString(e.Message)
}

func (e *APIError) money() bool {
	if e.Status == http.StatusPaymentRequired {
		return true
	}
	c := strings.ToLower(e.Code)
	if strings.Contains(c, "arrearage") || strings.Contains(c, "allocationquota") || strings.Contains(c, "insufficient") || strings.Contains(c, "quotaexhausted") {
		return true
	}
	return (e.Status == http.StatusForbidden || e.Status == http.StatusTooManyRequests) && moneyWords.MatchString(e.Message)
}

func (e *APIError) moderation() bool {
	return strings.EqualFold(e.Code, "DataInspectionFailed") || moderationWords.MatchString(e.Code) || moderationWords.MatchString(e.Message)
}

func refused(format string, args ...any) *jobs.Error {
	return &jobs.Error{Class: jobs.Refused, Err: fmt.Errorf(format, args...)}
}

func statusError(status int, h http.Header, body []byte, key string) *jobs.Error {
	ae := parseAPIError(status, body, key)
	return classify(ae, retryAfter(h))
}

func apiBodyError(status int, code, msg, key string) *jobs.Error {
	ae := &APIError{
		Status:  status,
		Code:    strings.TrimSpace(code),
		Message: cleanMessage(msg, key),
	}
	return classify(ae, 0)
}

func taskError(code, msg, key string) *jobs.Error {
	ae := &APIError{
		Status:  http.StatusOK,
		Code:    strings.TrimSpace(code),
		Message: cleanMessage(msg, key),
		Failed:  true,
	}
	return classify(ae, 0)
}

func classify(ae *APIError, wait time.Duration) *jobs.Error {
	switch {
	case ae.badKey():
		return &jobs.Error{Class: jobs.Key, Err: ae}
	case ae.money():
		return &jobs.Error{Class: jobs.Money, Err: ae}
	case strings.EqualFold(ae.Code, "DataInspectionFailed"):
		return &jobs.Error{Class: jobs.Moderation, Err: ae}
	case ae.Status == http.StatusForbidden:
		return &jobs.Error{Class: jobs.Key, Err: ae}
	case ae.moderation():
		return &jobs.Error{Class: jobs.Moderation, Err: ae}
	case ae.Status == http.StatusTooManyRequests || strings.HasPrefix(strings.ToLower(ae.Code), "throttl"):
		return &jobs.Error{Class: jobs.RateLimited, RetryAfter: wait, Err: ae}
	case ae.Status >= 500 || ae.Status == http.StatusRequestTimeout:
		return &jobs.Error{Class: jobs.Unavailable, RetryAfter: wait, Err: ae}
	case ae.Failed && (strings.EqualFold(ae.Code, "InvalidParameter") || strings.EqualFold(ae.Code, "InvalidURL")):
		return &jobs.Error{Class: jobs.Refused, Err: ae}
	case ae.Failed:
		return &jobs.Error{Class: jobs.ProviderFailed, Err: ae}
	case ae.Status >= 400 && ae.Status < 500:
		return &jobs.Error{Class: jobs.Refused, Err: ae}
	}
	return &jobs.Error{Class: jobs.ProviderFailed, Err: ae}
}

func parseAPIError(status int, body []byte, key string) *APIError {
	var top struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Error   *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &top) == nil {
		code, msg := top.Code, top.Message
		if top.Error != nil {
			if code == "" {
				code = top.Error.Code
			}
			if msg == "" {
				msg = top.Error.Message
			}
		}
		if code != "" || msg != "" {
			return &APIError{
				Status:  status,
				Code:    strings.TrimSpace(code),
				Message: cleanMessage(msg, key),
			}
		}
	}
	return &APIError{
		Status:  status,
		Message: http.StatusText(status),
		noBody:  true,
	}
}

func cleanMessage(msg, key string) string {
	s := strings.TrimSpace(msg)
	if key != "" {
		s = strings.ReplaceAll(s, key, "[redacted]")
	}
	s = keyPattern.ReplaceAllString(s, "[redacted]")
	if runes := []rune(s); len(runes) > 400 {
		s = string(runes[:400])
	}
	return s
}

func retryAfter(h http.Header) time.Duration {
	if h == nil {
		return 0
	}
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}
