// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// sleeps records the waits of a client instead of waiting.
type sleeps struct{ d []time.Duration }

func (s *sleeps) sleep(ctx context.Context, d time.Duration) error {
	s.d = append(s.d, d)
	return ctx.Err()
}

func newTest(t *testing.T, srv *httptest.Server, version string, s *sleeps) *Client {
	t.Helper()
	c, err := New(Config{BaseURL: srv.URL, Token: "fy_test", Version: version, GOOS: "linux", GOARCH: "arm64",
		HTTP: srv.Client(), Sleep: s.sleep, CheckVersion: true})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func TestRetriesHonourRetryAfter(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/agent/v1/meta" {
			http.NotFound(w, r)
			return
		}
		if calls.Add(1) < 3 {
			w.Header().Set("Retry-After", "2")
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "unavailable", "message": "the database is away"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"n": 1})
	}))
	defer srv.Close()
	s := &sleeps{}
	c := newTest(t, srv, "0.1.0", s)
	var out struct{ N int }
	if err := c.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodGet, Path: "/x"}, &out); err != nil {
		t.Fatal(err)
	}
	if out.N != 1 || calls.Load() != 3 {
		t.Fatalf("out %+v after %d calls", out, calls.Load())
	}
	if len(s.d) != 2 || s.d[0] != 2*time.Second || s.d[1] != 2*time.Second {
		t.Errorf("waited %v, want Retry-After's 2s twice", s.d)
	}
}

func TestA503IsNotRetriedForAPost(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/agent/v1/meta" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "unavailable"})
	}))
	defer srv.Close()
	c := newTest(t, srv, "0.1.0", &sleeps{})
	err := c.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodPost, Path: "/x", Body: map[string]int{"a": 1}}, nil)
	if !IsCode(err, "unavailable") || calls.Load() != 1 {
		t.Fatalf("err %v after %d calls; a POST without Idempotent is sent once", err, calls.Load())
	}
	calls.Store(0)
	err = c.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodPost, Path: "/x", Idempotent: true}, nil)
	if !IsCode(err, "unavailable") || calls.Load() != defaultAttempts {
		t.Fatalf("err %v after %d calls; an idempotent POST is sent %d times", err, calls.Load(), defaultAttempts)
	}
	calls.Store(0)
	h := http.Header{}
	h.Set("Idempotency-Key", "k1")
	_ = c.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodPost, Path: "/x", Header: h}, nil)
	if calls.Load() != defaultAttempts {
		t.Errorf("a POST with an Idempotency-Key was sent %d times, want %d", calls.Load(), defaultAttempts)
	}
}

func TestA429IsRetriedForAnyMethod(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/agent/v1/meta" {
			http.NotFound(w, r)
			return
		}
		if calls.Add(1) == 1 {
			// The site's limiter answers in plain text.
			w.Header().Set("Retry-After", "1")
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	s := &sleeps{}
	c := newTest(t, srv, "0.1.0", s)
	if err := c.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodPost, Path: "/x"}, nil); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || len(s.d) != 1 || s.d[0] != time.Second {
		t.Errorf("%d calls, waits %v", calls.Load(), s.d)
	}
}

func TestALongRetryAfterComesBack(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/agent/v1/meta" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Retry-After", "600")
		http.Error(w, "too many requests", http.StatusTooManyRequests)
	}))
	defer srv.Close()
	s := &sleeps{}
	c := newTest(t, srv, "0.1.0", s)
	err := c.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodGet, Path: "/x"}, nil)
	var e *Error
	if !errors.As(err, &e) || e.Code != agentapi.ErrRateLimited || e.RetryAfter != 10*time.Minute || len(s.d) != 0 {
		t.Fatalf("err %#v, waits %v; a Retry-After past a minute is the caller's", err, s.d)
	}
}

func TestConnectionErrorsAreRetriedForIdempotentRequestsOnly(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var accepted atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			conn.Close() // no answer at all
		}
	}()
	defer ln.Close()
	s := &sleeps{}
	c, err := New(Config{BaseURL: "http://" + ln.Addr().String(), Version: "dev", Sleep: s.sleep,
		HTTP: &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}})
	if err != nil {
		t.Fatal(err)
	}
	err = c.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodGet, Path: "/x"}, nil)
	if !IsCode(err, agentapi.ErrNetwork) || len(s.d) != defaultAttempts-1 {
		t.Fatalf("GET: err %v, waits %v", err, s.d)
	}
	s.d = nil
	err = c.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodPost, Path: "/x"}, nil)
	if !IsCode(err, agentapi.ErrNetwork) || len(s.d) != 0 {
		t.Fatalf("POST: err %v, waits %v; a POST that may have arrived is not sent again", err, s.d)
	}
}

func TestErrorsKeepEveryFieldOfTheServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/agent/v1/meta":
			http.NotFound(w, r)
		case "/bad":
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"error": "bad_value", "message": "aspect cannot be 5:4", "field": "aspect",
				"allowed": []string{"1:1", "16:9"}, "newer_field": 7,
			})
		case "/gone":
			http.NotFound(w, r)
		case "/html":
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("<html>bad gateway</html>"))
		}
	}))
	defer srv.Close()
	c := newTest(t, srv, "0.1.0", &sleeps{})
	ctx := context.Background()

	var e *Error
	err := c.Do(ctx, Request{Auth: Bearer, Method: http.MethodPost, Path: "/bad"}, nil)
	if !errors.As(err, &e) || e.Code != agentapi.ErrBadValue || e.API.Field != "aspect" || len(e.API.Allowed) != 2 || string(e.API.Extra["newer_field"]) != "7" {
		t.Fatalf("got %#v", err)
	}
	err = c.Do(ctx, Request{Auth: Bearer, Method: http.MethodGet, Path: "/gone?ids=1"}, nil)
	if !errors.As(err, &e) || e.Code != agentapi.ErrServerTooOld || strings.Contains(e.Message, "ids") {
		t.Fatalf("a route the server lacks: %#v", err)
	}
	err = c.Do(ctx, Request{Auth: Bearer, Method: http.MethodPost, Path: "/html"}, nil)
	if !errors.As(err, &e) || e.Code != "unavailable" || e.Status != http.StatusBadGateway {
		t.Fatalf("a proxy's page: %#v", err)
	}
}

// TestAnAnswerThatIsNotFramysIsCodedByStatus follows docs/agents.md: a
// body that is not a JSON object with a code gets its code from the
// status, and a 5xx so coded is sent again when that is safe.
func TestAnAnswerThatIsNotFramysIsCodedByStatus(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/agent/v1/meta" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		switch r.URL.Path {
		case "/cloudflare":
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(524)
			_, _ = w.Write([]byte("<html>A timeout occurred</html>"))
		case "/no-code":
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "m"})
		case "/array":
			writeJSON(w, http.StatusTooManyRequests, []string{"busy"})
		case "/odd-key":
			writeJSON(w, http.StatusPaymentRequired, map[string]any{"error": "no_payer", "message": "no key can pay", "max": "odd"})
		case "/unauthorized":
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	for _, tc := range []struct {
		method, path, code string
		calls              int32
	}{
		{http.MethodGet, "/cloudflare", "unavailable", defaultAttempts},
		{http.MethodPost, "/cloudflare", "unavailable", 1},
		{http.MethodGet, "/no-code", "unavailable", defaultAttempts},
		{http.MethodPost, "/array", agentapi.ErrRateLimited, defaultAttempts},
		{http.MethodPost, "/odd-key", "no_payer", 1},
		{http.MethodGet, "/unauthorized", "sign_in", 1},
	} {
		calls.Store(0)
		c := newTest(t, srv, "0.1.0", &sleeps{})
		err := c.Do(ctx, Request{Auth: Bearer, Method: tc.method, Path: tc.path}, nil)
		var e *Error
		if !errors.As(err, &e) || e.Code != tc.code || calls.Load() != tc.calls {
			t.Errorf("%s %s: %v after %d calls; want %s after %d", tc.method, tc.path, err, calls.Load(), tc.code, tc.calls)
			continue
		}
		if code := agentapi.ExitCode(e.Code); tc.code != "no_payer" && tc.code != "sign_in" && code != agentapi.ExitUnavailable {
			t.Errorf("%s: exit %d", tc.code, code)
		}
	}
}

func TestTheServerMustServeThisCLI(t *testing.T) {
	var metaCalls atomic.Int32
	min := "0.2.0"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/agent/v1/meta" {
			metaCalls.Add(1)
			if r.Header.Get("Authorization") != "" {
				t.Error("meta was asked with the token")
			}
			writeJSON(w, http.StatusOK, agentapi.Meta{API: 1, Server: "v0.2.1", MinCLI: min})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{})
	}))
	defer srv.Close()

	old := newTest(t, srv, "0.1.9", &sleeps{})
	for range 3 {
		err := old.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodGet, Path: "/x"}, nil)
		if !IsCode(err, agentapi.ErrCLITooOld) {
			t.Fatalf("an old CLI: %v", err)
		}
	}
	if metaCalls.Load() != 1 {
		t.Errorf("meta asked %d times by one client, want once", metaCalls.Load())
	}
	for _, v := range []string{"0.2.0", "v0.2.1", "dev"} {
		c := newTest(t, srv, v, &sleeps{})
		if err := c.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodGet, Path: "/x"}, nil); err != nil {
			t.Errorf("CLI %s: %v", v, err)
		}
	}
	skip := newTest(t, srv, "0.1.0", &sleeps{})
	if err := skip.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodGet, Path: "/x", SkipVersionCheck: true}, nil); err != nil {
		t.Errorf("SkipVersionCheck: %v", err)
	}
}

func TestHeadersAndTheTokenGoOnlyToTheServer(t *testing.T) {
	var seen http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/agent/v1/meta" {
			http.NotFound(w, r)
			return
		}
		seen = r.Header.Clone()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer other.Close()
	c := newTest(t, srv, "0.1.0-alpha.12", &sleeps{})
	ctx := context.Background()

	if err := c.Do(ctx, Request{Auth: Bearer, Method: http.MethodGet, Path: "/x"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := seen.Get("User-Agent"); got != "framy-cli/0.1.0-alpha.12 (linux/arm64)" {
		t.Errorf("User-Agent %q", got)
	}
	if got := seen.Get("Authorization"); got != "Bearer fy_test" {
		t.Errorf("Authorization %q", got)
	}
	if err := c.Do(ctx, Request{Auth: Bearer, Method: http.MethodGet, Path: "/x", Token: "fy_other"}, nil); err != nil || seen.Get("Authorization") != "Bearer fy_other" {
		t.Errorf("Token: %v, %q", err, seen.Get("Authorization"))
	}
	if err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/x", Auth: Anonymous}, nil); err != nil || seen.Get("Authorization") != "" {
		t.Errorf("NoAuth: %v, %q", err, seen.Get("Authorization"))
	}
	if err := c.Do(ctx, Request{Auth: Bearer, Method: http.MethodGet, Path: other.URL + "/file?X-Amz-Signature=s"}, nil); err != nil {
		t.Fatal(err)
	}
	if seen.Get("Authorization") != "" {
		t.Error("the token went to another origin")
	}
}

func TestParseBaseURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://framy.asterfield.dev":  "https://framy.asterfield.dev",
		"https://Framy.Asterfield.dev/": "https://framy.asterfield.dev",
		"http://localhost:8080":         "http://localhost:8080",
		"http://127.0.0.1:8080/base/":   "http://127.0.0.1:8080/base",
	} {
		u, err := ParseBaseURL(in)
		if err != nil || u.String() != want {
			t.Errorf("%q: %v, %v", in, u, err)
		}
	}
	for _, in := range []string{"framy.asterfield.dev", "http://framy.asterfield.dev", "ftp://x", "https://x/?a=1", "https://u:p@x"} {
		if _, err := ParseBaseURL(in); err == nil {
			t.Errorf("%q was taken", in)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	order := []string{"0.1.0-alpha.2", "0.1.0-alpha.11", "v0.1.0-alpha.12", "0.1.0-beta.1", "0.1.0-rc.1", "0.1.0", "0.1.1", "0.2.0", "1.0.0"}
	for i := range order {
		for j := range order {
			got, ok := CompareVersions(order[i], order[j])
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if !ok || got != want {
				t.Errorf("Compare(%s, %s) = %d, %v; want %d", order[i], order[j], got, ok, want)
			}
		}
	}
	for _, v := range []string{"dev", "", "1.2", "1.2.x", "1.2.3-"} {
		if IsVersion(v) {
			t.Errorf("%q is a version", v)
		}
	}
	if c, ok := CompareVersions("1.0.0+build.5", "1.0.0"); !ok || c != 0 {
		t.Errorf("build metadata counts: %d %v", c, ok)
	}
}

// clock is a time that the client's waits move on, so the budget of a
// request is counted as it would be.
type clock struct {
	mu  sync.Mutex
	now time.Time
	d   []time.Duration
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

func (c *clock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.d = append(c.d, d)
	c.now = c.now.Add(d)
	return ctx.Err()
}

func TestOneBudgetCoversEveryAttemptAndWait(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "25")
		http.Error(w, "too many requests", http.StatusTooManyRequests)
	}))
	defer srv.Close()
	ck := &clock{now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	c, err := New(Config{BaseURL: srv.URL, Version: "dev", HTTP: srv.Client(), Sleep: ck.Sleep, Now: ck.Now})
	if err != nil {
		t.Fatal(err)
	}
	err = c.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodGet, Path: "/x"}, nil)
	var e *Error
	// Sent at 0, 25 and 50 s; a fourth after 75 s would pass the minute.
	if !errors.As(err, &e) || e.Code != agentapi.ErrRateLimited || calls.Load() != 3 || e.RetryAfter != 25*time.Second {
		t.Fatalf("err %v after %d calls, waits %v", err, calls.Load(), ck.d)
	}

	// A Retry-After longer than what is left is not waited at all.
	calls.Store(0)
	ck.d = nil
	err = c.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodGet, Path: "/x", Timeout: 20 * time.Second}, nil)
	if !errors.As(err, &e) || calls.Load() != 1 || len(ck.d) != 0 || e.RetryAfter != 25*time.Second {
		t.Fatalf("err %v after %d calls, waits %v", err, calls.Load(), ck.d)
	}
}

func TestFramysOwn429IsAnAnswer(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "40")
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "no_payer", "message": "no key can pay"})
	}))
	defer srv.Close()
	s := &sleeps{}
	c, err := New(Config{BaseURL: srv.URL, Version: "dev", HTTP: srv.Client(), Sleep: s.sleep})
	if err != nil {
		t.Fatal(err)
	}
	err = c.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodGet, Path: "/x"}, nil)
	if !IsCode(err, agentapi.ErrNoPayer) || calls.Load() != 1 || len(s.d) != 0 {
		t.Fatalf("err %v after %d calls, waits %v", err, calls.Load(), s.d)
	}
}

func TestAHugeRetryAfterIsCapped(t *testing.T) {
	if d := retryAfter("99999999999", time.Now()); d != maxRetryAfterRead {
		t.Errorf("got %v", d)
	}
	if d := retryAfter("-5", time.Now()); d != 0 {
		t.Errorf("negative: %v", d)
	}
}

func TestATokenWithALineBreakIsNotSent(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer srv.Close()
	s := &sleeps{}
	c, err := New(Config{BaseURL: srv.URL, Token: "fy_abc\n", Version: "dev", HTTP: srv.Client(), Sleep: s.sleep})
	if err != nil {
		t.Fatal(err)
	}
	err = c.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodGet, Path: "/x"}, nil)
	if !IsCode(err, agentapi.ErrSignIn) || calls.Load() != 0 || len(s.d) != 0 {
		t.Fatalf("err %v after %d calls, waits %v", err, calls.Load(), s.d)
	}
}

func TestADevelopmentBuildAsksNoMeta(t *testing.T) {
	var meta atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/agent/v1/meta" {
			meta.Add(1)
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c := newTest(t, srv, "dev", &sleeps{})
	if err := c.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodGet, Path: "/x"}, nil); err != nil || meta.Load() != 0 {
		t.Errorf("err %v, meta asked %d times", err, meta.Load())
	}
}

// TestTheRealClientFollowsNoRedirect uses NewHTTPClient: a redirect is an
// error, and the token never reaches the other host.
func TestTheRealClientFollowsNoRedirect(t *testing.T) {
	var reached atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Add(1) }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c, err := New(Config{BaseURL: srv.URL, Token: "fy_secret", Version: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	err = c.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodPost, Path: "/x", Body: map[string]int{"a": 1}}, nil)
	if !IsCode(err, agentapi.ErrHTTP) || reached.Load() != 0 {
		t.Fatalf("err %v, the other host was reached %d times", err, reached.Load())
	}
}

// TestTheRealClientKeepsToItsBudget runs on real time: a server that takes
// the connection and never answers ends the request when its time is up,
// not after four minutes of attempts.
func TestTheRealClientKeepsToItsBudget(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var conns []net.Conn
	var mu sync.Mutex
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn) // held open, never answered
			mu.Unlock()
		}
	}()
	defer func() {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			c.Close()
		}
	}()
	c, err := New(Config{BaseURL: "http://" + ln.Addr().String(), Version: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	err = c.Do(context.Background(), Request{Auth: Bearer, Method: http.MethodGet, Path: "/x", Timeout: 300 * time.Millisecond}, nil)
	if took := time.Since(start); !IsCode(err, agentapi.ErrNetwork) || took > 5*time.Second {
		t.Fatalf("err %v after %v", err, took)
	}
}

// TestEveryRequestSaysWhetherItSendsTheToken: no route gets the token by
// default. A request that says neither Bearer nor Anonymous, or gives a
// token to an Anonymous one, is the CLI's bug and is not sent.
func TestEveryRequestSaysWhetherItSendsTheToken(t *testing.T) {
	var hits atomic.Int32
	var auth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		auth.Store(r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c := newTest(t, srv, "dev", &sleeps{})
	ctx := context.Background()
	for _, req := range []Request{
		{Method: http.MethodGet, Path: "/x"},
		{Method: http.MethodGet, Path: "/x", Auth: Anonymous, Token: "fy_other"},
	} {
		if err := c.Do(ctx, req, nil); !IsCode(err, agentapi.ErrLocal) {
			t.Errorf("%+v: %v", req, err)
		}
		if resp, err := c.Open(ctx, req); !IsCode(err, agentapi.ErrLocal) {
			if resp != nil {
				resp.Body.Close()
			}
			t.Errorf("Open %+v: %v", req, err)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("%d requests sent", hits.Load())
	}
	if err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/x", Auth: Anonymous}, nil); err != nil || auth.Load() != "" {
		t.Errorf("Anonymous: %v, %q", err, auth.Load())
	}
	if err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/x", Auth: Bearer}, nil); err != nil || auth.Load() != "Bearer fy_test" {
		t.Errorf("Bearer: %v, %q", err, auth.Load())
	}
}

// TestContentGoesWholeOnEveryAttempt sends a raw body to a PUT that fails
// once: the retry opens the content again and sends all of it, with its
// length and type, and no JSON body or token goes to another origin.
func TestContentGoesWholeOnEveryAttempt(t *testing.T) {
	var mu sync.Mutex
	var got []string
	var lengths []int64
	bucket := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := new(strings.Builder)
		_, _ = io.Copy(b, r.Body)
		mu.Lock()
		got = append(got, r.Header.Get("Content-Type")+" "+r.Header.Get("Authorization")+" "+b.String())
		lengths = append(lengths, r.ContentLength)
		n := len(got)
		mu.Unlock()
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer bucket.Close()
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	c := newTest(t, srv, "dev", &sleeps{})
	c.http = bucket.Client()
	opened := 0
	content := &Content{Type: "video/mp4", Length: 5, Open: func() (io.ReadCloser, error) {
		opened++
		return io.NopCloser(strings.NewReader("12345")), nil
	}}
	err := c.Do(context.Background(), Request{Method: http.MethodPut, Path: bucket.URL + "/incoming/1/t?X-Sig=s", Auth: Anonymous, Content: content}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if opened != 2 || len(got) != 2 || got[1] != "video/mp4  12345" || lengths[1] != 5 {
		t.Errorf("opened %d, sent %q with lengths %v", opened, got, lengths)
	}

	// An empty file goes as a body of 0 bytes, not of unknown length.
	got, lengths = nil, nil
	empty := &Content{Type: "image/png", Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("")), nil }}
	_ = c.Do(context.Background(), Request{Method: http.MethodPut, Path: bucket.URL + "/x", Auth: Anonymous, Content: empty}, nil)
	if len(lengths) == 0 || lengths[0] != 0 {
		t.Errorf("lengths %v", lengths)
	}

	// A body and content together are the CLI's bug.
	err = c.Do(context.Background(), Request{Method: http.MethodPost, Path: "/x", Auth: Bearer, Body: 1, Content: content}, nil)
	if !IsCode(err, agentapi.ErrLocal) {
		t.Errorf("err %v", err)
	}
	// Content that cannot be opened fails before anything is sent.
	broken := &Content{Open: func() (io.ReadCloser, error) { return nil, errors.New("gone") }}
	err = c.Do(context.Background(), Request{Method: http.MethodPut, Path: bucket.URL + "/y", Auth: Anonymous, Content: broken}, nil)
	if !IsCode(err, agentapi.ErrLocal) || !strings.Contains(err.Error(), "gone") {
		t.Errorf("err %v", err)
	}
}

// TestALinkThatFailsNamesItsOwnHost: a presigned link that does not answer,
// or not in time, is the bucket's failure, and the message names the
// bucket, not framy.
func TestALinkThatFailsNamesItsOwnHost(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var hold atomic.Bool
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			if !hold.Load() {
				conn.Close() // no answer at all
				continue
			}
			go func() { // an answer that never comes
				_, _ = io.Copy(io.Discard, conn)
				conn.Close()
			}()
		}
	}()
	s := &sleeps{}
	c, err := New(Config{BaseURL: srv.URL, Version: "dev", Sleep: s.sleep,
		HTTP: &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}})
	if err != nil {
		t.Fatal(err)
	}
	bucket, framy := ln.Addr().String(), srv.Listener.Addr().String()
	link := "http://" + bucket + "/files/5?X-Amz-Signature=secret"
	check := func(err error) {
		t.Helper()
		var ce *Error
		if !errors.As(err, &ce) || !strings.Contains(ce.Message, bucket) || strings.Contains(ce.Message, framy) || strings.Contains(ce.Message, "secret") {
			t.Errorf("error %v", err)
		}
	}
	_, err = c.Open(context.Background(), Request{Auth: Anonymous, Method: http.MethodGet, Path: link})
	check(err)
	hold.Store(true)
	_, err = c.Open(context.Background(), Request{Auth: Anonymous, Method: http.MethodGet, Path: link, Timeout: 50 * time.Millisecond})
	check(err)
}
