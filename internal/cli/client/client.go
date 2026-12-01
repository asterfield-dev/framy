// SPDX-License-Identifier: Apache-2.0

// Package client is the framy CLI's HTTP client of the agent API and the
// sign-in routes: the bearer token, the User-Agent, deadlines, retries that
// honour Retry-After, the errors of docs/agents.md decoded, and the
// server's oldest supported CLI checked once per process.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

const (
	// defaultAttempts is how many times a request is sent at most: the
	// first time and three retries.
	defaultAttempts = 4
	// defaultTimeout bounds one attempt of a request whose answer is read
	// whole; a stream (Open) is bounded by its context instead.
	defaultTimeout = 60 * time.Second
	// maxRetryAfter is the longest Retry-After the client waits out by
	// itself. A longer one comes back to the command as the error, with
	// the wait in it, so an agent is not held silently.
	maxRetryAfter = 60 * time.Second
	maxBackoff    = 8 * time.Second
	maxErrorBody  = 64 << 10
)

// Config makes a Client.
type Config struct {
	// BaseURL is the server, https://framy.ws04.cc.
	BaseURL string
	// Token is the bearer token, empty for nobody.
	Token string
	// Version is the CLI's version, for the User-Agent and the check of
	// the server's min_cli.
	Version      string
	GOOS, GOARCH string
	// HTTP sends the requests; nil is NewHTTPClient().
	HTTP *http.Client
	// Sleep waits between attempts; nil is a timer that ends with ctx.
	Sleep func(context.Context, time.Duration) error
	// Attempts is how many times a request may be sent; 0 is 4.
	Attempts int
	// CheckVersion makes the first request ask GET meta and refuse to go
	// on with cli_too_old when the server no longer serves Version.
	CheckVersion bool
}

// Client talks to one framy server.
type Client struct {
	base     *url.URL
	token    string
	version  string
	ua       string
	http     *http.Client
	sleep    func(context.Context, time.Duration) error
	attempts int
	check    bool

	metaMu   sync.Mutex
	metaDone bool
	meta     *agentapi.Meta
	metaErr  error
}

// NewHTTPClient is the transport the CLI uses: deadlines on every step of a
// connection, the proxy of the environment, and no redirects (the API never
// redirects, and a redirect would turn a POST into a GET). It has no
// overall timeout because a stream or a download outlasts any; Do bounds
// each attempt instead.
func NewHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
			ExpectContinueTimeout: time.Second,
			IdleConnTimeout:       90 * time.Second,
			MaxIdleConns:          10,
			ForceAttemptHTTP2:     true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// ParseBaseURL checks a server address: http or https with a host, https
// unless the host is this machine, since the token goes with every
// request. A trailing slash is dropped.
func ParseBaseURL(s string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("%q is not a server address such as https://framy.ws04.cc", s)
	}
	if u.Scheme == "http" && !isLoopback(u.Hostname()) {
		return nil, fmt.Errorf("%q is plain http; the token goes only over https, except to this machine", s)
	}
	if u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("%q has a query, a fragment or a user; give the server's address alone", s)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// New makes a client.
func New(cfg Config) (*Client, error) {
	base, err := ParseBaseURL(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	c := &Client{
		base:     base,
		token:    cfg.Token,
		version:  cfg.Version,
		ua:       UserAgent(cfg.Version, cfg.GOOS, cfg.GOARCH),
		http:     cfg.HTTP,
		sleep:    cfg.Sleep,
		attempts: cfg.Attempts,
		check:    cfg.CheckVersion,
	}
	if c.http == nil {
		c.http = NewHTTPClient()
	}
	if c.sleep == nil {
		c.sleep = Sleep
	}
	if c.attempts <= 0 {
		c.attempts = defaultAttempts
	}
	return c, nil
}

// UserAgent is framy-cli/<version> (<os>/<arch>), as docs/agents.md has it.
func UserAgent(version, goos, goarch string) string {
	return fmt.Sprintf("framy-cli/%s (%s/%s)", version, goos, goarch)
}

// Base is the server's address, without a trailing slash.
func (c *Client) Base() string { return c.base.String() }

// HasToken says the client sends a bearer token.
func (c *Client) HasToken() bool { return c.token != "" }

// Sleep waits d or until ctx ends.
func Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Request is one call.
type Request struct {
	Method string
	// Path is the route on the server, "/api/agent/v1/status". An absolute
	// URL is allowed (a presigned link), and gets the token only when it
	// is on the server's own origin.
	Path  string
	Query url.Values
	// Body is sent as JSON when it is not nil.
	Body   any
	Header http.Header
	// Token replaces the client's token for this request; NoAuth sends
	// none.
	Token  string
	NoAuth bool
	// Idempotent lets a request of a method that is not idempotent be sent
	// again after a lost connection or an answer coded unavailable (framy's
	// own, or a 5xx in front of it): a poll, or a POST with an
	// Idempotency-Key. GET, HEAD, PUT, DELETE and OPTIONS always may. A 429
	// is always sent again: the limiter refused it before anything
	// happened.
	Idempotent bool
	// Timeout bounds each attempt of Do; 0 is a minute.
	Timeout time.Duration
	// SkipVersionCheck sends the request even when the server would refuse
	// this CLI: logout, doctor.
	SkipVersionCheck bool
}

func (r Request) idempotent() bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete, http.MethodOptions:
		return true
	}
	return r.Idempotent || (r.Header != nil && r.Header.Get("Idempotency-Key") != "")
}

// Do sends req and decodes a JSON answer into out (when out is not nil).
// Any answer but 2xx is an *Error.
func (c *Client) Do(ctx context.Context, req Request, out any) error {
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	resp, cancel, err := c.send(ctx, req, timeout)
	if err != nil {
		return err
	}
	defer cancel()
	defer resp.Body.Close()
	if out == nil || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil
	}
	if !isJSON(resp.Header) {
		return &Error{Status: resp.StatusCode, Code: agentapi.ErrBadResponse, Method: req.Method, Path: routeOf(req.Path),
			Message: fmt.Sprintf("%s %s answered %s, not JSON", req.Method, routeOf(req.Path), mediaType(resp.Header))}
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		if ctx.Err() != nil {
			return interrupted(req, ctx.Err())
		}
		return &Error{Status: resp.StatusCode, Code: agentapi.ErrBadResponse, Method: req.Method, Path: routeOf(req.Path), Err: err,
			Message: fmt.Sprintf("the answer of %s %s could not be read: %v", req.Method, routeOf(req.Path), err)}
	}
	return nil
}

// Open sends req and gives the response of a 2xx for the caller to read and
// close: a stream of events or a download. It retries as Do does.
func (c *Client) Open(ctx context.Context, req Request) (*http.Response, error) {
	resp, _, err := c.send(ctx, req, 0)
	return resp, err
}

// send sends req until it is answered with a status below 300, or fails.
// With timeout > 0 each attempt has that deadline, and the returned cancel
// ends it once the body is read.
func (c *Client) send(ctx context.Context, req Request, timeout time.Duration) (*http.Response, context.CancelFunc, error) {
	if c.check && !req.SkipVersionCheck {
		if err := c.CheckVersion(ctx); err != nil {
			return nil, nil, err
		}
	}
	target, auth, err := c.target(req)
	if err != nil {
		return nil, nil, err
	}
	var body []byte
	if req.Body != nil {
		if body, err = json.Marshal(req.Body); err != nil {
			return nil, nil, fmt.Errorf("encode %s %s: %w", req.Method, routeOf(req.Path), err)
		}
	}
	idem := req.idempotent()
	for attempt := 1; ; attempt++ {
		actx, cancel := ctx, context.CancelFunc(func() {})
		if timeout > 0 {
			actx, cancel = context.WithTimeout(ctx, timeout)
		}
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		hreq, err := http.NewRequestWithContext(actx, req.Method, target, rd)
		if err != nil {
			cancel()
			return nil, nil, err
		}
		for k, vs := range req.Header {
			hreq.Header[k] = vs
		}
		hreq.Header.Set("User-Agent", c.ua)
		if hreq.Header.Get("Accept") == "" {
			hreq.Header.Set("Accept", "application/json")
		}
		if body != nil {
			hreq.Header.Set("Content-Type", "application/json")
		}
		if auth != "" {
			hreq.Header.Set("Authorization", "Bearer "+auth)
		}

		resp, err := c.http.Do(hreq)
		if err != nil {
			cancel()
			if ctx.Err() != nil {
				return nil, nil, interrupted(req, ctx.Err())
			}
			if idem && attempt < c.attempts {
				if err := c.sleep(ctx, backoff(attempt)); err != nil {
					return nil, nil, interrupted(req, err)
				}
				continue
			}
			return nil, nil, &Error{Code: agentapi.ErrNetwork, Method: req.Method, Path: routeOf(req.Path), Err: err,
				Message: fmt.Sprintf("no answer from %s: %v", c.base.Host, unwrapURLError(err))}
		}
		if resp.StatusCode < 300 {
			return resp, cancel, nil
		}
		e := readError(resp, req)
		cancel()
		retry := resp.StatusCode == http.StatusTooManyRequests || (idem && e.Code == codeUnavailable)
		if retry && attempt < c.attempts && e.RetryAfter <= maxRetryAfter {
			wait := e.RetryAfter
			if wait <= 0 {
				wait = backoff(attempt)
			}
			if err := c.sleep(ctx, wait); err != nil {
				return nil, nil, interrupted(req, err)
			}
			continue
		}
		return nil, nil, e
	}
}

// target is the URL of req and the token it may carry: the server's own
// origin gets it, any other address never does.
func (c *Client) target(req Request) (string, string, error) {
	tok := c.token
	if req.Token != "" {
		tok = req.Token
	}
	if req.NoAuth {
		tok = ""
	}
	var u *url.URL
	if strings.HasPrefix(req.Path, "https://") || strings.HasPrefix(req.Path, "http://") {
		p, err := url.Parse(req.Path)
		if err != nil {
			return "", "", err
		}
		if p.Scheme != c.base.Scheme || !strings.EqualFold(p.Host, c.base.Host) {
			tok = ""
		}
		u = p
	} else {
		p, err := url.Parse(req.Path)
		if err != nil {
			return "", "", err
		}
		u = c.base.JoinPath(p.Path)
		u.RawQuery = p.RawQuery
	}
	if len(req.Query) > 0 {
		q := u.Query()
		for k, vs := range req.Query {
			q[k] = vs
		}
		u.RawQuery = q.Encode()
	}
	return u.String(), tok, nil
}

// backoff is the wait before attempt n+1 when the server named none:
// 0.5 s, 1 s, 2 s and so on up to 8 s, give or take a fifth so that many
// CLIs do not come back at once.
func backoff(n int) time.Duration {
	d := 500 * time.Millisecond << (n - 1)
	if d > maxBackoff || d <= 0 {
		d = maxBackoff
	}
	return time.Duration(float64(d) * (0.8 + 0.4*rand.Float64()))
}

// Meta is GET meta, asked once per client; the CLI makes one client per
// process. A command stopped while asking is not remembered as the answer.
func (c *Client) Meta(ctx context.Context) (*agentapi.Meta, error) {
	c.metaMu.Lock()
	defer c.metaMu.Unlock()
	if c.metaDone {
		return c.meta, c.metaErr
	}
	var m agentapi.Meta
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: agentapi.PathPrefix + "meta", NoAuth: true, SkipVersionCheck: true}, &m)
	if IsCode(err, CodeInterrupted) {
		return nil, err
	}
	c.metaDone = true
	if err != nil {
		c.metaErr = err
		return nil, err
	}
	c.meta = &m
	return c.meta, nil
}

// CheckVersion refuses with cli_too_old when the server's min_cli is newer
// than this CLI. A development build is not checked, and neither is a
// server without GET meta: it says nothing of min_cli, and the route a
// command asks for tells whether it is there.
func (c *Client) CheckVersion(ctx context.Context) error {
	m, err := c.Meta(ctx)
	if err != nil {
		if IsCode(err, agentapi.ErrServerTooOld) {
			return nil
		}
		return err
	}
	if m.MinCLI == "" {
		return nil
	}
	if cmp, ok := CompareVersions(c.version, m.MinCLI); ok && cmp < 0 {
		return &Error{
			Code:    agentapi.ErrCLITooOld,
			Message: fmt.Sprintf("this framy CLI is %s, and %s serves %s and newer", c.version, c.base.Host, m.MinCLI),
			API: agentapi.Error{Extra: map[string]json.RawMessage{
				"cli": rawJSON(c.version), "min_cli": rawJSON(m.MinCLI), "server": rawJSON(m.Server),
			}},
		}
	}
	return nil
}

func isJSON(h http.Header) bool {
	mt := mediaType(h)
	return mt == "application/json" || strings.HasSuffix(mt, "+json")
}

func mediaType(h http.Header) string {
	ct := h.Get("Content-Type")
	if ct == "" {
		return "no content type"
	}
	mt, _, _ := strings.Cut(ct, ";")
	return strings.ToLower(strings.TrimSpace(mt))
}

// retryAfter reads Retry-After as seconds or as a date.
func retryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil {
		if n < 0 {
			return 0
		}
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

func unwrapURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func interrupted(req Request, err error) *Error {
	return &Error{Code: CodeInterrupted, Method: req.Method, Path: routeOf(req.Path), Err: err,
		Message: fmt.Sprintf("stopped before %s %s was answered", req.Method, routeOf(req.Path))}
}

func rawJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
