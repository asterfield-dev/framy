// SPDX-License-Identifier: Apache-2.0
package client

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// CodeInterrupted is the code of a command stopped while it waited: the
// name of the job class for a job a stop interrupted, which the table of
// exit codes has. The client's other codes are agentapi's: ErrNetwork,
// ErrRateLimited, ErrServerTooOld, ErrBadResponse and ErrHTTP, and the
// site's sign_in, unavailable and too_large for a status written by
// something in front of framy.
const CodeInterrupted = "interrupted"

// codeUnavailable is the site's code for framy or a provider down, and the
// CLI's for a 5xx that is not framy's JSON (docs/agents.md, Agent API).
const codeUnavailable = "unavailable"

// Error is a request that failed: the server's refusal as it wrote it, or
// what the client saw instead.
type Error struct {
	// Status is the HTTP status, 0 when no answer came.
	Status int
	Code   string
	// Message is the server's message, or the client's own.
	Message string
	// API is the body decoded as the contract's error; its Extra keeps
	// every key a newer server adds, so they reach the agent too.
	API agentapi.Error
	// RetryAfter is the server's Retry-After.
	RetryAfter time.Duration
	Method     string
	Path       string
	// Err is the transport's error, when there was no answer.
	Err error
}

func (e *Error) Error() string {
	if e.Status > 0 {
		return fmt.Sprintf("%s %s: %d %s: %s", e.Method, routeOf(e.Path), e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Err }

// IsCode says err is an *Error with the code.
func IsCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

// readError reads a refusal and closes its body. framy's own refusals are
// a JSON object with "error"; anything else (a proxy's or Cloudflare's
// page, the mux's 404, the rate limiter's text, an object with no code)
// gets its code from its status, as docs/agents.md says: 429 rate_limited,
// any 5xx unavailable. Beside those, 401 is sign_in, 404 and 405
// server_too_old (the route is not there yet), 413 too_large, and any
// other status http_error.
func readError(resp *http.Response, req Request) *Error {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	_ = resp.Body.Close()
	e := &Error{
		Status:     resp.StatusCode,
		Method:     req.Method,
		Path:       routeOf(req.Path),
		RetryAfter: retryAfter(resp.Header.Get("Retry-After"), time.Now()),
	}
	if json.Unmarshal(data, &e.API) == nil && e.API.Code != "" {
		e.Code = e.API.Code
		e.Message = e.API.Message
		if e.Message == "" {
			e.Message = strings.ToLower(http.StatusText(resp.StatusCode))
		}
		return e
	}
	e.API = agentapi.Error{}
	text := firstLine(data)
	switch s := resp.StatusCode; {
	case s >= 300 && s < 400:
		e.Code = agentapi.ErrHTTP
		e.Message = fmt.Sprintf("%s %s was redirected to %q; set FRAMY_URL to the server's address", req.Method, routeOf(req.Path), resp.Header.Get("Location"))
		return e
	case s == http.StatusUnauthorized:
		e.Code = "sign_in"
	case s == http.StatusNotFound || s == http.StatusMethodNotAllowed:
		e.Code = agentapi.ErrServerTooOld
		e.Message = fmt.Sprintf("the server has no %s %s: it is older than this CLI", req.Method, routeOf(req.Path))
		return e
	case s == http.StatusRequestEntityTooLarge:
		e.Code = "too_large"
	case s == http.StatusTooManyRequests:
		e.Code = agentapi.ErrRateLimited
	case s >= 500:
		e.Code = codeUnavailable
	default:
		e.Code = agentapi.ErrHTTP
	}
	e.Message = fmt.Sprintf("%s %s answered %d %s", req.Method, routeOf(req.Path), resp.StatusCode, http.StatusText(resp.StatusCode))
	if text != "" && mediaType(resp.Header) == "text/plain" {
		e.Message += ": " + text
	}
	return e
}

// firstLine is the first line of a text body, short.
func firstLine(b []byte) string {
	sc := bufio.NewScanner(bytes.NewReader(b))
	if !sc.Scan() {
		return ""
	}
	s := strings.TrimSpace(sc.Text())
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// routeOf is a path without its query: a presigned link's query is its
// signature, which no message may carry.
func routeOf(p string) string {
	p, _, _ = strings.Cut(p, "?")
	return p
}
