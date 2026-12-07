// SPDX-License-Identifier: Apache-2.0
package fal

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/metrics"
)

// hookNow is the hook's clock.
var hookNow = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

// jwksServer serves fal's public keys, as many as are set, and counts the
// fetches.
type jwksServer struct {
	srv     *httptest.Server
	mu      sync.Mutex
	keys    []ed25519.PublicKey
	fetches atomic.Int32
	down    atomic.Bool
}

func newJWKS(t *testing.T, keys ...ed25519.PublicKey) *jwksServer {
	s := &jwksServer{keys: keys}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.fetches.Add(1)
		if s.down.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		var set []map[string]string
		// A key of another kind is passed by.
		set = append(set, map[string]string{"kty": "RSA", "n": "x", "e": "AQAB"})
		for i, k := range s.keys {
			set = append(set, map[string]string{"kty": "OKP", "crv": "Ed25519", "kid": strconv.Itoa(i), "x": base64.RawURLEncoding.EncodeToString(k)})
		}
		json.NewEncoder(w).Encode(map[string]any{"keys": set})
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *jwksServer) set(keys ...ed25519.PublicKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = keys
}

func keyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

// memDeliveries is Deliveries in memory, with the same rules as the table: a
// delivery is fresh when none of its keys was seen.
type memDeliveries struct {
	mu       sync.Mutex
	jobs     map[int64]HookJob
	seen     map[string]bool
	looked   int
	recorded int
	woken    []int64
	jobErr   error
	recErr   error
}

func (m *memDeliveries) Job(_ context.Context, id int64) (HookJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.looked++
	if m.jobErr != nil {
		return HookJob{}, m.jobErr
	}
	j, ok := m.jobs[id]
	if !ok {
		return HookJob{}, ErrNoJob
	}
	return j, nil
}

func (m *memDeliveries) Record(_ context.Context, id int64, keys []string) (bool, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recorded++
	if m.recErr != nil {
		return false, false, m.recErr
	}
	added := 0
	for _, k := range keys {
		if !m.seen[k] {
			m.seen[k] = true
			added++
		}
	}
	if added != len(keys) {
		return false, false, nil
	}
	m.woken = append(m.woken, id)
	return true, true, nil
}

// hookRig is a hook behind the route it is served on.
type hookRig struct {
	t    *testing.T
	mem  *memDeliveries
	jwks *jwksServer
	priv ed25519.PrivateKey
	hook *Hook
	cb   Callbacks
	mux  *http.ServeMux
	logs *bytes.Buffer
	now  time.Time
}

func newRig(t *testing.T, jobs map[int64]HookJob) *hookRig {
	t.Helper()
	pub, priv := keyPair(t)
	r := &hookRig{
		t: t, mem: &memDeliveries{jobs: jobs, seen: map[string]bool{}}, jwks: newJWKS(t, pub), priv: priv,
		cb:   Callbacks{PublicURL: "https://framy.example", Secret: []byte("0123456789abcdef0123456789abcdef")},
		logs: &bytes.Buffer{}, now: hookNow,
	}
	r.hook = &Hook{
		Callbacks:  r.cb,
		Deliveries: r.mem,
		Keys:       &JWKS{URL: r.jwks.srv.URL, HTTP: r.jwks.srv.Client()},
		Log:        slog.New(slog.NewTextHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now:        func() time.Time { return r.now },
	}
	r.mux = http.NewServeMux()
	r.mux.Handle(HookPattern, r.hook)
	return r
}

// webhook is one delivery.
type webhook struct {
	method    string
	job       int64
	mac       string // the path's; the right one when empty
	body      string
	requestID string
	userID    string
	timestamp string
	signature string
}

// signed is a delivery of request for job, signed with priv at t.
func signed(priv ed25519.PrivateKey, job int64, request string, t time.Time) webhook {
	body := `{"request_id":"` + request + `","status":"OK","payload":{"images":[]}}`
	w := webhook{job: job, body: body, requestID: request, userID: "user-1", timestamp: strconv.FormatInt(t.Unix(), 10)}
	sum := sha256.Sum256([]byte(body))
	msg := w.requestID + "\n" + w.userID + "\n" + w.timestamp + "\n" + hex.EncodeToString(sum[:])
	w.signature = hex.EncodeToString(ed25519.Sign(priv, []byte(msg)))
	return w
}

func (r *hookRig) signed(job int64, request string) webhook {
	return signed(r.priv, job, request, r.now)
}

func (r *hookRig) do(d webhook) *httptest.ResponseRecorder {
	r.t.Helper()
	if d.method == "" {
		d.method = http.MethodPost
	}
	if d.mac == "" {
		d.mac = r.cb.MAC(d.job)
	}
	req := httptest.NewRequest(d.method, fmt.Sprintf("/hooks/fal/%d/%s", d.job, d.mac), strings.NewReader(d.body))
	for h, v := range map[string]string{
		"X-Fal-Webhook-Request-Id": d.requestID, "X-Fal-Webhook-User-Id": d.userID,
		"X-Fal-Webhook-Timestamp": d.timestamp, "X-Fal-Webhook-Signature": d.signature,
	} {
		if v != "" {
			req.Header.Set(h, v)
		}
	}
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	return rec
}

// hooks reads the counter of one result.
func hooks(t *testing.T, result string) int {
	t.Helper()
	var buf bytes.Buffer
	metrics.Write(&buf)
	prefix := `framy_fal_hooks_total{result="` + result + `"} `
	for line := range strings.Lines(buf.String()) {
		if v, ok := strings.CutPrefix(line, prefix); ok {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	return 0
}

var waiting = HookJob{Waiting: true, RequestID: "req-1"}

func TestASignedWebhookBringsThePollForward(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waiting})
	before := hooks(t, "woken")
	rec := r.do(r.signed(7, "req-1"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if len(r.mem.woken) != 1 || r.mem.woken[0] != 7 {
		t.Errorf("woken %v", r.mem.woken)
	}
	if hooks(t, "woken") != before+1 {
		t.Error("the woken counter did not move")
	}
	for k := range r.mem.seen {
		if !strings.HasPrefix(k, "fal:req:") && !strings.HasPrefix(k, "fal:sig:") || strings.Contains(k, "req-1") {
			t.Errorf("delivery key %q", k)
		}
	}
}

func TestAWrongPathIsRefusedBeforeAnythingIsChecked(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waiting, 8: waiting})
	before := hooks(t, "bad_path")
	other := Callbacks{PublicURL: r.cb.PublicURL, Secret: []byte(strings.Repeat("x", 32))}
	for name, mac := range map[string]string{
		"a made-up mac":           "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"the mac of another job":  r.cb.MAC(8),
		"the mac of another key":  other.MAC(7),
		"a mac that is not a mac": "x",
	} {
		d := r.signed(7, "req-1")
		d.mac = mac
		if rec := r.do(d); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d", name, rec.Code)
		}
	}
	if r.mem.looked != 0 || r.jwks.fetches.Load() != 0 {
		t.Errorf("%d lookups and %d key fetches for paths that are not the job's", r.mem.looked, r.jwks.fetches.Load())
	}
	if hooks(t, "bad_path") != before+4 {
		t.Error("bad_path was not counted")
	}
	off := &Hook{Deliveries: r.mem}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/hooks/fal/7/"+r.cb.MAC(7), nil)
	req.SetPathValue("job", "7")
	req.SetPathValue("mac", r.cb.MAC(7))
	if off.ServeHTTP(rec, req); rec.Code != http.StatusNotFound {
		t.Errorf("a hook with callbacks off: status %d", rec.Code)
	}
}

func TestABadSignatureIsRefusedBeforeTheJobIsLookedUp(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waiting})
	_, stranger := keyPair(t)
	before := hooks(t, "bad_signature")
	cases := map[string]func(*webhook){
		"no signature":          func(d *webhook) { d.signature = "" },
		"no timestamp":          func(d *webhook) { d.timestamp = "" },
		"no user":               func(d *webhook) { d.userID = "" },
		"a signature not hex":   func(d *webhook) { d.signature = "zz" + d.signature[2:] },
		"a signature too short": func(d *webhook) { d.signature = d.signature[:64] },
		"another body":          func(d *webhook) { d.body = strings.Replace(d.body, "OK", "ERROR", 1) },
		"another request":       func(d *webhook) { d.requestID = "req-2" },
		"another user":          func(d *webhook) { d.userID = "user-2" },
		"a timestamp too old":   func(d *webhook) { *d = signed(r.priv, 7, "req-1", hookNow.Add(-SignatureWindow-time.Second)) },
		"a timestamp too new":   func(d *webhook) { *d = signed(r.priv, 7, "req-1", hookNow.Add(SignatureWindow+time.Second)) },
		"a stranger's key":      func(d *webhook) { *d = signed(stranger, 7, "req-1", hookNow) },
		"a timestamp in ms":     func(d *webhook) { d.timestamp = strconv.FormatInt(hookNow.UnixMilli(), 10) },
	}
	for name, change := range cases {
		d := r.signed(7, "req-1")
		change(&d)
		if rec := r.do(d); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d", name, rec.Code)
		}
	}
	if r.mem.looked != 0 || len(r.mem.woken) != 0 {
		t.Errorf("%d lookups, woken %v", r.mem.looked, r.mem.woken)
	}
	if hooks(t, "bad_signature") != before+len(cases) {
		t.Error("bad_signature was not counted")
	}
	if strings.Contains(r.logs.String(), r.cb.MAC(7)) {
		t.Error("the path's capability is in the log")
	}
}

func TestARepeatedDeliveryDoesNothingTwice(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waiting})
	d := r.signed(7, "req-1")
	before := hooks(t, "duplicate")
	r.do(d)
	if rec := r.do(d); rec.Code != http.StatusNoContent {
		t.Fatalf("status %d", rec.Code)
	}
	// fal's retry, signed again a moment later, is the same delivery.
	r.now = r.now.Add(10 * time.Second)
	if rec := r.do(r.signed(7, "req-1")); rec.Code != http.StatusNoContent {
		t.Fatalf("status %d", rec.Code)
	}
	if len(r.mem.woken) != 1 {
		t.Errorf("woken %v", r.mem.woken)
	}
	if hooks(t, "duplicate") != before+2 {
		t.Error("duplicate was not counted")
	}
}

func TestADeliveryNotForTheWaitingRunIsIgnored(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waiting, 8: {Waiting: false, RequestID: "req-1"}, 9: {Waiting: true}})
	before := hooks(t, "ignored")
	for _, d := range []webhook{r.signed(7, "req-other"), r.signed(8, "req-1"), r.signed(9, "req-1"), r.signed(10, "req-1")} {
		if rec := r.do(d); rec.Code != http.StatusNoContent {
			t.Errorf("job %d: status %d", d.job, rec.Code)
		}
	}
	if r.mem.recorded != 0 || len(r.mem.woken) != 0 {
		t.Errorf("%d recorded, woken %v", r.mem.recorded, r.mem.woken)
	}
	if hooks(t, "ignored") != before+4 {
		t.Error("ignored was not counted")
	}
}

func TestTroubleOfFramysOwnAsksFalToTryAgain(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waiting})
	before := hooks(t, "error")
	r.mem.jobErr = errors.New("db down")
	if rec := r.do(r.signed(7, "req-1")); rec.Code != http.StatusInternalServerError {
		t.Errorf("lookup: status %d", rec.Code)
	}
	r.mem.jobErr, r.mem.recErr = nil, errors.New("db down")
	if rec := r.do(r.signed(7, "req-1")); rec.Code != http.StatusInternalServerError {
		t.Errorf("record: status %d", rec.Code)
	}
	r.mem.recErr = nil
	if rec := r.do(r.signed(7, "req-1")); rec.Code != http.StatusNoContent || len(r.mem.woken) != 1 {
		t.Errorf("the retry: status %d, woken %v", rec.Code, r.mem.woken)
	}
	if hooks(t, "error") != before+2 {
		t.Error("error was not counted")
	}
}

func TestFalsKeysAreKeptAndFetchedAgainWhenFalRotatesThem(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waiting, 8: {Waiting: true, RequestID: "req-8"}, 9: {Waiting: true, RequestID: "req-9"}})
	for i := range 3 {
		if rec := r.do(r.signed(7, "req-1")); rec.Code != http.StatusNoContent {
			t.Fatalf("delivery %d: status %d", i, rec.Code)
		}
	}
	if n := r.jwks.fetches.Load(); n != 1 {
		t.Errorf("%d fetches for three deliveries", n)
	}

	// fal rotates: a delivery with the new key fetches the keys again, once
	// the last fetch is keysAgain old.
	pub2, priv2 := keyPair(t)
	r.jwks.set(pub2)
	if rec := r.do(signed(priv2, 8, "req-8", r.now)); rec.Code != http.StatusUnauthorized {
		t.Errorf("a new key within keysAgain: status %d", rec.Code)
	}
	r.now = r.now.Add(keysAgain)
	if rec := r.do(signed(priv2, 8, "req-8", r.now)); rec.Code != http.StatusNoContent {
		t.Errorf("a new key after keysAgain: status %d", rec.Code)
	}
	if n := r.jwks.fetches.Load(); n != 2 {
		t.Errorf("%d fetches", n)
	}

	// A flood of forged signatures fetches nothing more within keysAgain.
	_, forger := keyPair(t)
	for range 20 {
		r.do(signed(forger, 9, "req-9", r.now))
	}
	if n := r.jwks.fetches.Load(); n != 2 {
		t.Errorf("%d fetches after a flood of forged signatures", n)
	}

	// Kept keys go stale after a day.
	r.now = r.now.Add(keysFor + time.Second)
	if rec := r.do(signed(priv2, 9, "req-9", r.now)); rec.Code != http.StatusNoContent {
		t.Errorf("after a day: status %d", rec.Code)
	}
	if n := r.jwks.fetches.Load(); n != 3 {
		t.Errorf("%d fetches after a day", n)
	}
}

func TestNoKeysOfFalsAsksFalToTryAgainLater(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waiting})
	r.jwks.down.Store(true)
	before := hooks(t, "error")
	for range 5 {
		if rec := r.do(r.signed(7, "req-1")); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("status %d", rec.Code)
		}
	}
	if n := r.jwks.fetches.Load(); n != 1 {
		t.Errorf("%d fetches while fal's keys are down", n)
	}
	if hooks(t, "error") != before+5 {
		t.Error("error was not counted")
	}
	r.jwks.down.Store(false)
	r.now = r.now.Add(keysAgain)
	if rec := r.do(r.signed(7, "req-1")); rec.Code != http.StatusNoContent {
		t.Errorf("after fal's keys are back: status %d", rec.Code)
	}

	// Kept keys outlive a failed fetch once they are a day old.
	r.jwks.down.Store(true)
	r.now = r.now.Add(keysFor + time.Second)
	r.mem.seen = map[string]bool{}
	if rec := r.do(r.signed(7, "req-1")); rec.Code != http.StatusNoContent {
		t.Errorf("stale keys while fal's are down: status %d", rec.Code)
	}
}

func TestOnlyPostIsServed(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waiting})
	for _, m := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		d := r.signed(7, "req-1")
		d.method = m
		if rec := r.do(d); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: status %d", m, rec.Code)
		}
	}
}

func TestATooLargeDeliveryIsRefused(t *testing.T) {
	r := newRig(t, map[int64]HookJob{7: waiting})
	d := r.signed(7, "req-1")
	d.body = strings.Repeat("x", maxHookBody+1)
	if rec := r.do(d); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status %d", rec.Code)
	}
}

func TestTheCallbackPathIsTheJobsAlone(t *testing.T) {
	cb := Callbacks{PublicURL: "https://framy.example/", Secret: []byte("0123456789abcdef0123456789abcdef")}
	if got := cb.URL(42); got != "https://framy.example/hooks/fal/42/"+cb.MAC(42) {
		t.Errorf("url %q", got)
	}
	if !cb.Valid(42, cb.MAC(42)) || cb.Valid(43, cb.MAC(42)) || cb.Valid(42, cb.MAC(42)+"=") {
		t.Error("the MAC is not the job's alone")
	}
	for _, off := range []Callbacks{{}, {PublicURL: "http://framy.example", Secret: cb.Secret}, {PublicURL: cb.PublicURL}} {
		if off.Enabled() || off.Valid(42, cb.MAC(42)) {
			t.Errorf("%+v is on", off.PublicURL)
		}
	}
}
