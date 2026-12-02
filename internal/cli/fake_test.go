// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/config"
)

// fake is a framy server with the routes of the contract the CLI uses:
// meta, the device flow, logout and status, the discovery routes of
// fake_agent_test.go (fields, models, a card, quote), and the runs and
// uploads of fake_runs_test.go.
type fake struct {
	t   *testing.T
	srv *httptest.Server

	mu sync.Mutex
	// meta is GET meta's answer; nil answers 404, as a server without the
	// agent API does.
	meta *agentapi.Meta
	// polls are the answers of POST /auth/device/token in turn: an error
	// code, or "" for the token. The last repeats.
	polls  []string
	token  string
	tokens map[string]bool // tokens the server accepts
	// logoutStatus is the status of POST /auth/logout; 0 is 204.
	logoutStatus int
	status       agentapi.Status
	cat          *fakeCatalog
	runs         *fakeRuns
	// noStatus answers GET status with the mux's 404.
	noStatus bool

	// startStatus answers POST startPath, which a test command calls
	// through Exec.Once; 0 is 200, startDrop closes the connection,
	// startGarbage is a 200 cut short, startHang tells arrived and never
	// answers.
	startStatus int
	keys        []string // the Idempotency-Key of each POST startPath
	arrived     chan struct{}
	refused     []string // requests the gate refused for their token

	starts    []agentapi.DeviceStart
	pollCount int
	metaCount int
	loggedOut []string
	agents    []string // User-Agent of each request
}

func newFake(t *testing.T) *fake {
	f := &fake{
		t:       t,
		meta:    &agentapi.Meta{API: 1, Server: "v0.1.0-alpha.12", MinCLI: "0.1.0-alpha.12"},
		polls:   []string{""},
		token:   tok("a"),
		tokens:  map[string]bool{},
		arrived: make(chan struct{}, 8),
		cat:     newFakeCatalog(),
		runs:    newFakeRuns(),
		status: agentapi.Status{
			UserID: 42, Name: "Ada", Pay: "auto",
			FreeImages: &agentapi.Meter{Used: 2, Limit: 5, Left: 3, WindowSeconds: 86400},
			FreeVideos: &agentapi.Meter{Used: 1, Limit: 1, Left: 0, WindowSeconds: 604800},
			Connections: []agentapi.Connection{
				{Provider: "openrouter", Last4: "x7Qk", Status: "valid", SpentUSD: 1.23, Spent30d: 0.4, LeftUSD: ptr(8.77)},
				{Provider: "openai", Last4: "ab12", Status: "verified", SpentUSD: 0.041, Spent30d: 0.041},
			},
			Files: ptr(12), Bytes: ptr(int64(5 << 20)),
		},
	}
	f.status.FreeVideos.FreesAt = ptr(time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC))
	f.tokens[f.token] = true
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/agent/v1/meta", f.handleMeta)
	mux.HandleFunc("POST /auth/device", f.handleDevice)
	mux.HandleFunc("POST /auth/device/token", f.handleToken)
	mux.HandleFunc("POST /auth/logout", f.handleLogout)
	mux.HandleFunc("GET /api/agent/v1/status", f.handleStatus)
	mux.HandleFunc("POST "+startPath, func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.keys = append(f.keys, r.Header.Get("Idempotency-Key"))
		status, n := f.startStatus, len(f.keys)
		f.mu.Unlock()
		switch status {
		case 0:
			reply(w, http.StatusOK, map[string]int{"run": n})
		case startHang:
			// The server notices a closed connection only once the
			// body is read.
			_, _ = io.Copy(io.Discard, r.Body)
			f.arrived <- struct{}{}
			select {
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
			}
		case startDrop:
			conn, _, err := http.NewResponseController(w).Hijack()
			if err == nil {
				conn.Close()
			}
		case startGarbage:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"run":`))
		case http.StatusPaymentRequired:
			reply(w, status, map[string]string{"error": agentapi.ErrFreeLimit})
		default:
			reply(w, status, map[string]string{"error": agentapi.ErrUnavailable})
		}
	})
	mux.HandleFunc("GET /api/agent/v1/fields", f.handleFields)
	mux.HandleFunc("GET /api/agent/v1/models", f.handleModels)
	mux.HandleFunc("GET /api/agent/v1/models/{id...}", f.handleCard)
	mux.HandleFunc("POST /api/agent/v1/quote", f.handleQuote)
	f.routeRuns(mux)
	// The gate of the server: a token outside agentapi.CLIRoutes is 403
	// not_for_agents, and in a test the CLI's bug.
	gate := http.NewServeMux()
	for _, p := range agentapi.CLIRoutes {
		gate.Handle(p, http.NotFoundHandler())
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.agents = append(f.agents, r.Header.Get("User-Agent"))
		f.mu.Unlock()
		if r.Header.Get("Authorization") != "" {
			if _, pattern := gate.Handler(r); pattern == "" {
				f.mu.Lock()
				f.refused = append(f.refused, r.Method+" "+r.URL.Path)
				f.mu.Unlock()
				reply(w, http.StatusForbidden, map[string]string{"error": agentapi.ErrNotForAgents})
				return
			}
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	t.Cleanup(func() {
		if r := f.gateRefused(); len(r) > 0 {
			t.Errorf("the CLI sent its token outside agentapi.CLIRoutes: %v", r)
		}
	})
	return f
}

// gateRefused is every request the gate refused for its token.
func (f *fake) gateRefused() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.refused...)
}

// tok is a token of framy's form made of one letter: fy_ and 43 of it.
func tok(letter string) string { return "fy_" + strings.Repeat(letter, 43) }

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fake) handleMeta(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.metaCount++
	if f.meta == nil {
		http.NotFound(w, r)
		return
	}
	reply(w, http.StatusOK, f.meta)
}

func (f *fake) handleDevice(w http.ResponseWriter, r *http.Request) {
	var s agentapi.DeviceStart
	if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"error": "bad_request"})
		return
	}
	f.mu.Lock()
	f.starts = append(f.starts, s)
	f.mu.Unlock()
	reply(w, http.StatusOK, agentapi.DeviceCode{
		DeviceCode: "dc-1", UserCode: "KXWP-4RTM",
		VerificationURI:         f.srv.URL + "/link",
		VerificationURIComplete: f.srv.URL + "/link?c=KXWP-4RTM",
		ExpiresIn:               600, Interval: 5,
	})
}

func (f *fake) handleToken(w http.ResponseWriter, r *http.Request) {
	var p agentapi.DevicePoll
	_ = json.NewDecoder(r.Body).Decode(&p)
	if r.Header.Get("Authorization") != "" {
		f.t.Error("a poll carried a token")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if p.DeviceCode != "dc-1" {
		reply(w, http.StatusBadRequest, map[string]string{"error": "expired_token"})
		return
	}
	i := min(f.pollCount, len(f.polls)-1)
	f.pollCount++
	switch code := f.polls[i]; code {
	case "":
		reply(w, http.StatusOK, agentapi.DeviceToken{Token: f.token, TokenType: "Bearer", ExpiresIn: 7776000, UserID: 42})
	case "slow_down":
		reply(w, http.StatusBadRequest, map[string]any{"error": code, "interval": 10})
	case "slow_down_bare":
		reply(w, http.StatusBadRequest, map[string]any{"error": "slow_down"})
	case "unavailable":
		reply(w, http.StatusServiceUnavailable, map[string]any{"error": code})
	default:
		reply(w, http.StatusBadRequest, map[string]any{"error": code})
	}
}

func (f *fake) handleLogout(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	f.loggedOut = append(f.loggedOut, tok)
	if f.logoutStatus != 0 {
		code := "unavailable"
		if f.logoutStatus == http.StatusInternalServerError {
			code = "internal"
		}
		reply(w, f.logoutStatus, map[string]string{"error": code})
		return
	}
	delete(f.tokens, tok)
	w.WriteHeader(http.StatusNoContent)
}

func (f *fake) handleStatus(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.noStatus {
		http.NotFound(w, r)
		return
	}
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !f.tokens[tok] {
		reply(w, http.StatusUnauthorized, map[string]string{"error": "sign_in"})
		return
	}
	reply(w, http.StatusOK, f.status)
}

// withCommand adds a command for one test.
func withCommand(t *testing.T, c *Command) {
	registry = append(registry, c)
	t.Cleanup(func() { registry = registry[:len(registry)-1] })
}

// answerStart sets how POST startPath answers from now on. It locks: a
// dropped connection tells the test nothing the race detector sees.
func (f *fake) answerStart(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startStatus = status
}

// startKeys is the Idempotency-Key of each POST startPath so far.
func (f *fake) startKeys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.keys...)
}

func (f *fake) forgetStartKeys() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys = nil
}

// startPath is a route of the agent API that starts something, as POST
// runs does.
const startPath = agentapi.PathPrefix + "test/start"

// Answers of POST startPath that are not a status.
const (
	startDrop    = -1
	startGarbage = -2
	startHang    = -3
)

// set changes the fake under its lock.
func (f *fake) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

// fakeClock is a time that sleeping moves on.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

// advance moves the clock on, as time passing while a stream goes.
func (c *fakeClock) advance(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.now = c.now.Add(d) }

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return ctx.Err()
}

// harness runs the CLI against a fake server in a folder of its own.
type harness struct {
	t     *testing.T
	f     *fake
	clock *fakeClock
	paths config.Paths
	home  string
	// ctx is the context of the next runs; nil is context.Background().
	ctx    context.Context
	env    map[string]string
	term   bool
	goos   string
	opened []string
	// exe is the binary's path, "" for /opt/framy/bin/framy; version is
	// the build's, "" for v0.1.0-alpha.12.
	exe, version string
	// lookPath is what PATH finds as framy, "" for /opt/framy/bin/framy
	// and "-" for nothing.
	lookPath string
	// stdin is what the command reads on stdin, unless stdinFile is set;
	// stdout, when set, takes the output in place of the result's buffer.
	stdin     string
	stdinFile *os.File
	stdout    io.Writer
	// noHome runs without $HOME and without the test's folders, as a
	// sandbox does: the CLI has no folder of its own.
	noHome bool
	// heartbeat is Env.Heartbeat, streamIdle Env.StreamIdle, rand Env.Rand.
	heartbeat  time.Duration
	streamIdle time.Duration
	rand       io.Reader
}

func newHarness(t *testing.T) *harness {
	dir := t.TempDir()
	h := &harness{
		t:     t,
		f:     newFake(t),
		clock: &fakeClock{now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)},
		paths: config.Paths{Config: filepath.Join(dir, "config", "framy"), Cache: filepath.Join(dir, "cache", "framy")},
		home:  filepath.Join(dir, "home"),
		goos:  "linux",
	}
	// The temp folder of the gate's fallback is the test's own.
	h.env = map[string]string{"FRAMY_URL": h.f.srv.URL, "TMPDIR": filepath.Join(dir, "tmp")}
	// A run that waits without --out downloads into ./framy-out, which
	// for a test is this package's folder: no test may.
	t.Cleanup(func() {
		if _, err := os.Stat("framy-out"); err == nil {
			os.RemoveAll("framy-out")
			t.Error("a test downloaded into ./framy-out; give it --out")
		}
	})
	if err := os.MkdirAll(h.env["TMPDIR"], 0o700); err != nil {
		t.Fatal(err)
	}
	return h
}

type result struct {
	code   int
	stdout string
	stderr string
}

func (h *harness) run(args ...string) result {
	h.t.Helper()
	var out, errb bytes.Buffer
	paths := h.paths
	ctx := h.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	exe, version := h.exe, h.version
	if exe == "" {
		exe = "/opt/framy/bin/framy"
	}
	if version == "" {
		version = "v0.1.0-alpha.12"
	}
	var stdout io.Writer = &out
	if h.stdout != nil {
		stdout = h.stdout
	}
	var stdin io.Reader = strings.NewReader(h.stdin)
	if h.stdinFile != nil {
		stdin = h.stdinFile
	}
	env := Env{
		Args:       args,
		Stdin:      stdin,
		Stdout:     stdout,
		Stderr:     &errb,
		Getenv:     func(k string) string { return h.env[k] },
		Terminal:   h.term,
		Build:      Build{Version: version, Commit: "abc1234", Date: "2026-12-01T00:00:00Z"},
		GOOS:       h.goos,
		GOARCH:     "arm64",
		Home:       h.home,
		Paths:      &paths,
		HTTP:       h.f.srv.Client(),
		Now:        h.clock.Now,
		Sleep:      h.clock.Sleep,
		Hostname:   func() (string, error) { return "MacBook-Pro.local", nil },
		Executable: func() (string, error) { return exe, nil },
		LookPath: func(string) (string, error) {
			switch h.lookPath {
			case "":
				return "/opt/framy/bin/framy", nil
			case "-":
				return "", exec.ErrNotFound
			}
			return h.lookPath, nil
		},
		OpenURL: func(goos, link string) error {
			h.opened = append(h.opened, link)
			return nil
		},
		Heartbeat:  h.heartbeat,
		StreamIdle: h.streamIdle,
		Rand:       h.rand,
	}
	if h.noHome {
		env.Paths, env.Home = nil, ""
	}
	code := Main(ctx, env)
	return result{code: code, stdout: out.String(), stderr: errb.String()}
}

// envelope is the last line of stdout as the envelope of the contract.
type envelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error map[string]any  `json:"error"`
}

func (r result) lines(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	sc := bufio.NewScanner(strings.NewReader(r.stdout))
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("stdout line is not JSON: %q (%v)", sc.Text(), err)
		}
		out = append(out, m)
	}
	return out
}

func (r result) envelope(t *testing.T) envelope {
	t.Helper()
	lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n")
	var e envelope
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &e); err != nil {
		t.Fatalf("the last line of stdout is not an envelope: %q (%v)", r.stdout, err)
	}
	return e
}

func (r result) data(t *testing.T, v any) {
	t.Helper()
	e := r.envelope(t)
	if !e.OK {
		t.Fatalf("not ok: exit %d, %s %s", r.code, r.stdout, r.stderr)
	}
	if err := json.Unmarshal(e.Data, v); err != nil {
		t.Fatalf("data: %v in %s", err, e.Data)
	}
}

// failed checks a failure's exit code and error code and gives its error
// object.
func (r result) failed(t *testing.T, exit int, code string) map[string]any {
	t.Helper()
	if r.code != exit {
		t.Errorf("exit %d, want %d; stdout %s stderr %s", r.code, exit, r.stdout, r.stderr)
	}
	e := r.envelope(t)
	if e.OK || e.Error == nil {
		t.Fatalf("ok envelope for a failure: %s", r.stdout)
	}
	if e.Error["code"] != code {
		t.Errorf("code %v, want %s: %v", e.Error["code"], code, e.Error)
	}
	if msg, _ := e.Error["message"].(string); msg == "" {
		t.Errorf("no message: %v", e.Error)
	}
	return e.Error
}

func (h *harness) saveToken(server, token string, perm os.FileMode) {
	h.t.Helper()
	c := &config.Credentials{Servers: map[string]config.Login{server: {Token: token, UserID: 42}}}
	if err := c.Save(h.paths.Credentials()); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Chmod(h.paths.Credentials(), perm); err != nil {
		h.t.Fatal(err)
	}
}

// extra is the error object's extra.
func extra(e map[string]any) map[string]any {
	m, _ := e["extra"].(map[string]any)
	return m
}
