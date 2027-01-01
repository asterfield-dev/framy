// SPDX-License-Identifier: Apache-2.0

// Package client is the framy CLI's HTTP client of the agent API and the
// sign-in routes: the bearer token, the User-Agent, deadlines, retries that
// honour Retry-After, the errors of docs/agents.md decoded, and the
// server's oldest supported CLI checked once per process.
package client

import (
	"bytes"
	"context"
	cryptorand "crypto/rand"
	"encoding/hex"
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
	// defaultTimeout bounds a request whose answer is read whole, all its
	// attempts and the waits between them; a stream (Open) is bounded by
	// its context instead.
	defaultTimeout = 60 * time.Second
	// maxRetryAfter is the longest Retry-After the client waits out by
	// itself, even with time left. A longer one comes back to the command
	// as the error, with the wait in it, so an agent is not held silently.
	maxRetryAfter = 60 * time.Second
	// maxRetryAfterRead caps a Retry-After as read, so a huge number does
	// not overflow a Duration.
	maxRetryAfterRead = 24 * time.Hour
	maxBackoff        = 8 * time.Second
	maxErrorBody      = 64 << 10
)

// Config makes a Client.
type Config struct {
	// BaseURL is the server, https://framy.asterfield.dev.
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
	// Now is the clock of the request's time budget and of Retry-After
	// dates; nil is time.Now.
	Now func() time.Time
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
	now      func() time.Time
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
		return nil, fmt.Errorf("%q is not a server address such as https://framy.asterfield.dev", s)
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
		now:      cfg.Now,
		attempts: cfg.Attempts,
		check:    cfg.CheckVersion,
	}
	if c.http == nil {
		c.http = NewHTTPClient()
	}
	if c.sleep == nil {
		c.sleep = Sleep
	}
	if c.now == nil {
		c.now = time.Now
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

// Auth says whether a request carries the bearer token. Every request
// says it, and none carries the token by default: the server's gate
// answers a cli token 403 not_for_agents on any route outside
// agentapi.CLIRoutes, and the device flow, GET meta, downloads and the
// install scripts are such routes.
type Auth int

const (
	// Anonymous sends no Authorization, even when the client has a token.
	Anonymous Auth = iota + 1
	// Bearer sends the client's token, or Request.Token, to the server's
	// own origin; another origin (a presigned link) never gets it. The
	// CLI uses it only on agentapi.CLIRoutes.
	Bearer
)

// Request is one call.
type Request struct {
	Method string
	// Path is the route on the server, "/api/agent/v1/status". An absolute
	// URL is allowed (a presigned link), and gets the token only when the
	// request is Bearer and on the server's own origin.
	Path  string
	Query url.Values
	// Body is sent as JSON when it is not nil.
	Body any
	// Content is a body sent as it is, in place of Body: a picture to POST
	// /api/uploads, a clip to its presigned PUT.
	Content *Content
	Header  http.Header
	// Auth is Bearer or Anonymous. A request that says neither is the
	// CLI's bug, refused with local_error before anything is sent.
	Auth Auth
	// Token replaces the client's token for a Bearer request.
	Token string
	// Idempotent lets a request of a method that is not idempotent be sent
	// again after a lost connection or an answer coded unavailable (framy's
	// own, or a 5xx in front of it): a poll, or a POST with an
	// Idempotency-Key. GET, HEAD, PUT, DELETE and OPTIONS always may. The
	// limiter's 429 (rate_limited) is sent again whatever the method: it
	// refused the request before anything happened. framy's own 429s
	// (too_many_streams) are answers, and come back at once.
	Idempotent bool
	// Timeout bounds the whole request: every attempt and every wait
	// between them. 0 is a minute for Do and nothing for Open; the context
	// bounds both too. A wait that does not fit in what is left is not
	// waited: the error comes back with its Retry-After.
	Timeout time.Duration
	// Attempts caps the sends of this request; 0 is the client's.
	Attempts int
	// SkipVersionCheck sends the request even when the server would refuse
	// this CLI: logout, doctor.
	SkipVersionCheck bool
	// Redirect says the answer wanted is a redirect, as a voice sample's
	// is: Open returns a 302, 303 or 307 as it came instead of failing.
	// The client follows no redirect itself.
	Redirect bool
}

// Content is a raw body: its media type, its length, sent as
// Content-Length, and what opens it afresh for each attempt, so a retry
// sends it whole again.
type Content struct {
	Type   string
	Length int64
	Open   func() (io.ReadCloser, error)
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
			return stopped(req, ctx.Err(), c.hostOf(req.Path))
		}
		if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
			return &Error{Code: agentapi.ErrNetwork, Method: req.Method, Path: routeOf(req.Path), Err: err,
				Message: fmt.Sprintf("%s did not finish its answer to %s %s in time", c.hostOf(req.Path), req.Method, routeOf(req.Path))}
		}
		return &Error{Status: resp.StatusCode, Code: agentapi.ErrBadResponse, Method: req.Method, Path: routeOf(req.Path), Err: err,
			Message: fmt.Sprintf("the answer of %s %s could not be read: %v", req.Method, routeOf(req.Path), err)}
	}
	return nil
}

// Open sends req and gives the response of a 2xx for the caller to read and
// close: a stream of events or a download. It retries as Do does. A
// Timeout bounds the stream too, until its body is closed.
func (c *Client) Open(ctx context.Context, req Request) (*http.Response, error) {
	resp, cancel, err := c.send(ctx, req, req.Timeout)
	if err != nil {
		return nil, err
	}
	resp.Body = &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

// cancelOnClose ends a request's deadline when its body is closed.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelOnClose) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

// send sends req until it is answered with a status below 300, or fails.
// With timeout > 0 the whole request, every attempt and every wait, has
// that deadline, and the returned cancel ends it once the body is read.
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
	if err := checkHeaders(req, auth); err != nil {
		return nil, nil, err
	}
	var body []byte
	switch {
	case req.Content != nil && req.Body != nil:
		return nil, nil, &Error{Code: agentapi.ErrLocal, Method: req.Method, Path: routeOf(req.Path),
			Message: fmt.Sprintf("%s %s has both a JSON body and content; this is a bug of framy", req.Method, routeOf(req.Path))}
	case req.Body != nil:
		if body, err = json.Marshal(req.Body); err != nil {
			return nil, nil, fmt.Errorf("encode %s %s: %w", req.Method, routeOf(req.Path), err)
		}
	}
	rctx, cancel := ctx, context.CancelFunc(func() {})
	var end time.Time // the budget's end by the client's clock; zero is none
	if timeout > 0 {
		rctx, cancel = context.WithTimeout(ctx, timeout)
		end = c.now().Add(timeout)
	}
	// fits says a wait of d leaves the request inside its budget and its
	// context's deadline.
	fits := func(d time.Duration) bool {
		if !end.IsZero() && c.now().Add(d).After(end) {
			return false
		}
		if dl, ok := ctx.Deadline(); ok && time.Until(dl) < d {
			return false
		}
		return true
	}
	attempts := c.attempts
	if req.Attempts > 0 {
		attempts = req.Attempts
	}
	idem := req.idempotent()
	for attempt := 1; ; attempt++ {
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		if req.Content != nil {
			rc, err := req.Content.Open()
			if err != nil {
				cancel()
				return nil, nil, &Error{Code: agentapi.ErrLocal, Method: req.Method, Path: routeOf(req.Path), Err: err,
					Message: fmt.Sprintf("the body of %s %s could not be read: %v", req.Method, routeOf(req.Path), err)}
			}
			rd = rc
			if req.Content.Length == 0 {
				// A body of 0 bytes with a reader is one of unknown
				// length to net/http.
				rc.Close()
				rd = http.NoBody
			}
		}
		hreq, err := http.NewRequestWithContext(rctx, req.Method, target, rd)
		if err != nil {
			if rc, ok := rd.(io.Closer); ok {
				rc.Close()
			}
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
		if req.Content != nil {
			// The length is the content's own: a presigned PUT takes the
			// length it was signed for and no other.
			hreq.ContentLength = req.Content.Length
			if req.Content.Type != "" {
				hreq.Header.Set("Content-Type", req.Content.Type)
			}
		}
		if auth != "" {
			hreq.Header.Set("Authorization", "Bearer "+auth)
		}

		do := c.http
		if req.Redirect {
			// Whatever the client was given, the redirect asked for is
			// answered with, never followed.
			kept := *c.http
			kept.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
			do = &kept
		}
		resp, err := do.Do(hreq)
		if err != nil {
			if rctx.Err() != nil {
				cancel()
				return nil, nil, stopped(req, rctx.Err(), c.hostOf(req.Path))
			}
			wait := backoff(attempt)
			if idem && attempt < attempts && fits(wait) {
				if err := c.sleep(rctx, wait); err != nil {
					cancel()
					return nil, nil, stopped(req, err, c.hostOf(req.Path))
				}
				continue
			}
			cancel()
			return nil, nil, &Error{Code: agentapi.ErrNetwork, Method: req.Method, Path: routeOf(req.Path), Err: err,
				Message: fmt.Sprintf("no answer from %s: %v", c.hostOf(req.Path), unwrapURLError(err))}
		}
		if resp.StatusCode < 300 || req.Redirect && isRedirect(resp.StatusCode) {
			return resp, cancel, nil
		}
		e := readError(resp, req, c.now())
		retry := e.Code == agentapi.ErrRateLimited || (idem && e.Code == agentapi.ErrUnavailable)
		wait := e.RetryAfter
		if wait <= 0 {
			wait = backoff(attempt)
		}
		if retry && attempt < attempts && wait <= maxRetryAfter && fits(wait) {
			if err := c.sleep(rctx, wait); err != nil {
				cancel()
				return nil, nil, stopped(req, err, c.hostOf(req.Path))
			}
			continue
		}
		cancel()
		return nil, nil, e
	}
}

// isRedirect says a status sends the client to another address with a GET
// or the same method.
func isRedirect(status int) bool {
	return status == http.StatusFound || status == http.StatusSeeOther || status == http.StatusTemporaryRedirect
}

// checkHeaders refuses a header the transport would refuse, before it is
// sent: a token pasted with a line break is the command's to fix, not the
// network's to retry.
func checkHeaders(req Request, auth string) error {
	bad := func(v string) bool {
		return strings.IndexFunc(v, func(r rune) bool { return r < 0x20 && r != '\t' || r == 0x7f }) >= 0
	}
	if bad(auth) {
		return &Error{Code: agentapi.ErrSignIn, Method: req.Method, Path: routeOf(req.Path),
			Message: "the token holds a control character, such as a line break; it is not a framy token"}
	}
	for k, vs := range req.Header {
		for _, v := range vs {
			if bad(v) {
				return &Error{Code: agentapi.ErrLocal, Method: req.Method, Path: routeOf(req.Path),
					Message: fmt.Sprintf("the header %s holds a control character", k)}
			}
		}
	}
	return nil
}

// target is the URL of req and the token it carries: a Bearer request to
// the server's own origin gets it, an Anonymous one and any other address
// never do.
func (c *Client) target(req Request) (string, string, error) {
	tok := ""
	switch {
	case req.Auth == Bearer:
		tok = c.token
		if req.Token != "" {
			tok = req.Token
		}
	case req.Auth != Anonymous || req.Token != "":
		return "", "", &Error{Code: agentapi.ErrLocal, Method: req.Method, Path: routeOf(req.Path),
			Message: fmt.Sprintf("%s %s does not say whether it sends the token; this is a bug of framy", req.Method, routeOf(req.Path))}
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

// hostOf is the host a request goes to: the server's, or a presigned
// link's own, so a message about the bucket does not name framy.
func (c *Client) hostOf(path string) string {
	if strings.HasPrefix(path, "https://") || strings.HasPrefix(path, "http://") {
		if u, err := url.Parse(path); err == nil && u.Host != "" {
			return u.Host
		}
	}
	return c.base.Host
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
	err := c.Do(ctx, Request{Method: http.MethodGet, Path: agentapi.PathPrefix + "meta", Auth: Anonymous, SkipVersionCheck: true}, &m)
	if IsCode(err, agentapi.ErrInterrupted) {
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
	if !IsVersion(c.version) {
		return nil
	}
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
				agentapi.ExtraCLI: rawJSON(c.version), agentapi.ExtraMinCLI: rawJSON(m.MinCLI), agentapi.ExtraServer: rawJSON(m.Server),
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

// retryAfter reads Retry-After as seconds or as a date, at most a day.
func retryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		if n < 0 {
			return 0
		}
		if n > int64(maxRetryAfterRead/time.Second) {
			return maxRetryAfterRead
		}
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			return min(d, maxRetryAfterRead)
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

// stopped is a request its context ended: interrupted when the command was
// stopped, network when its time ran out.
func stopped(req Request, err error, host string) *Error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: agentapi.ErrNetwork, Method: req.Method, Path: routeOf(req.Path), Err: err,
			Message: fmt.Sprintf("%s did not answer %s %s in the time the command has", host, req.Method, routeOf(req.Path))}
	}
	return &Error{Code: agentapi.ErrInterrupted, Method: req.Method, Path: routeOf(req.Path), Err: err,
		Message: fmt.Sprintf("stopped before %s %s was answered", req.Method, routeOf(req.Path))}
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// NewKey is a fresh Idempotency-Key, for a request that must start
// something new each time it is run (framy again, framy vary); within one
// process it still makes the client's own retries safe.
func NewKey() string {
	var b [16]byte
	_, _ = cryptorand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func rawJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
