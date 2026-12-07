// SPDX-License-Identifier: Apache-2.0
package fal

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asterfield-dev/framy/internal/metrics"
)

// HookPattern is the route of fal's webhooks on the public server:
// web.Server.Handle(fal.HookPattern, hook).
const HookPattern = "POST " + hookPrefix + "{job}/{mac}"

// The headers fal signs a delivery with.
const (
	requestIDHeader = "X-Fal-Webhook-Request-Id"
	userIDHeader    = "X-Fal-Webhook-User-Id"
	timestampHeader = "X-Fal-Webhook-Timestamp"
	signatureHeader = "X-Fal-Webhook-Signature"
)

const (
	// SignatureWindow is how far a delivery's timestamp may be from the
	// clock, either way.
	SignatureWindow = 300 * time.Second
	// maxHookBody bounds a delivery: the run's result, which is links.
	maxHookBody = 4 << 20
	// keysFor is how long fal's public keys are kept; keysAgain is the
	// least time between two fetches of them, so a flood of bad signatures
	// cannot make framy fetch them on every one.
	keysFor   = 24 * time.Hour
	keysAgain = 5 * time.Minute
	// keysCall bounds a fetch of the keys.
	keysCall = 10 * time.Second
)

// HookJob is what the hook needs to know about the job a webhook names.
type HookJob struct {
	// Waiting: the run is out at fal, and its next poll can be brought
	// forward.
	Waiting bool
	// RequestID is fal's request id of the run, from the job's provider id;
	// empty until it is saved.
	RequestID string
}

// ErrNoJob: the job a webhook names does not exist.
var ErrNoJob = errors.New("no such job")

// Deliveries is the hook's side of the database.
type Deliveries interface {
	// Job says whether a job waits for fal, and on which request.
	Job(ctx context.Context, id int64) (HookJob, error)
	// Record notes a delivery under its keys and, if none was seen before,
	// brings the job's next poll forward, in one step. fresh is false for a
	// delivery seen before, which did nothing; woken says whether a poll was
	// brought forward.
	Record(ctx context.Context, id int64, keys []string) (fresh, woken bool, err error)
}

// Hook receives fal's queue webhooks. A webhook is a hint that a run ended,
// never the result: it brings the job's next poll forward and the poll asks
// fal, with the key that pays for the job. Nothing a webhook carries is
// believed, so the worst a forged one can do is cost one poll, which costs
// nothing.
//
// Its checks, in order:
//
//   - the MAC in the path, in constant time, before anything else is read:
//     the path is the capability to talk to the job at all;
//   - fal's Ed25519 signature, which fal makes with its own key for every
//     account, so every delivery is checked, whoever's key paid: the hex
//     X-Fal-Webhook-Signature of the request id, the user id, the timestamp
//     and the SHA-256 of the body, a line each, by one of the keys at
//     JWKSURL, with the timestamp within SignatureWindow;
//   - the request id it names against the job's own, so a signed delivery
//     of another run does nothing;
//   - the delivery against those already acted on, so a retry or a replay
//     within the window does nothing twice.
//
// Every answer that is not a failure of framy's own is a 2xx or a 4xx that
// fal has no reason to retry; the work happens in the queue, never in the
// request.
type Hook struct {
	Callbacks  Callbacks
	Deliveries Deliveries
	// Keys are fal's public keys.
	Keys *JWKS
	Log  *slog.Logger
	// Now is the clock, for tests.
	Now func() time.Time
}

func (h *Hook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	log := h.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	now := time.Now
	if h.Now != nil {
		now = h.Now
	}

	id, err := strconv.ParseInt(r.PathValue("job"), 10, 64)
	if err != nil || id <= 0 || !h.Callbacks.Valid(id, r.PathValue("mac")) {
		// The path is never logged: its last segment is the capability.
		metrics.FalHooks.Inc("bad_path")
		http.NotFound(w, r)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxHookBody))
	if err != nil {
		status := http.StatusBadRequest
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(w, http.StatusText(status), status)
		return
	}

	d := delivery{
		requestID: r.Header.Get(requestIDHeader),
		userID:    r.Header.Get(userIDHeader),
		timestamp: r.Header.Get(timestampHeader),
		signature: r.Header.Get(signatureHeader),
	}
	switch err := h.verify(r.Context(), d, body, now()); {
	case errors.Is(err, errNoKeys):
		metrics.FalHooks.Inc("error")
		log.Error("fal webhook: fal's public keys could not be fetched", "job", id, "error", err)
		http.Error(w, "try again", http.StatusServiceUnavailable)
		return
	case err != nil:
		metrics.FalHooks.Inc("bad_signature")
		log.Warn("fal webhook refused", "job", id, "reason", err.Error())
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}

	job, err := h.Deliveries.Job(r.Context(), id)
	switch {
	case errors.Is(err, ErrNoJob):
		metrics.FalHooks.Inc("ignored")
		log.Debug("fal webhook for a job that is gone", "job", id)
		w.WriteHeader(http.StatusNoContent)
		return
	case err != nil:
		metrics.FalHooks.Inc("error")
		log.Error("fal webhook: look up the job", "job", id, "error", err)
		http.Error(w, "try again", http.StatusInternalServerError)
		return
	}
	if !job.Waiting || job.RequestID != d.requestID {
		// Ended, the id not saved yet, or a delivery of another run: the
		// poll that is due finds out.
		metrics.FalHooks.Inc("ignored")
		log.Debug("fal webhook not for a run the job waits on", "job", id, "waiting", job.Waiting)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	fresh, woken, err := h.Deliveries.Record(r.Context(), id, d.keys())
	switch {
	case err != nil:
		metrics.FalHooks.Inc("error")
		log.Error("fal webhook: record the delivery", "job", id, "error", err)
		http.Error(w, "try again", http.StatusInternalServerError)
		return
	case !fresh:
		metrics.FalHooks.Inc("duplicate")
		log.Debug("fal webhook seen before", "job", id)
	case woken:
		metrics.FalHooks.Inc("woken")
		log.Debug("fal webhook brought a poll forward", "job", id)
	default:
		metrics.FalHooks.Inc("ignored")
	}
	w.WriteHeader(http.StatusNoContent)
}

// delivery is what fal signs a webhook with.
type delivery struct {
	requestID, userID, timestamp, signature string
}

// keys name a delivery for the table of those already acted on: its run,
// which fal ends once, and its signature, which a replay cannot change. They
// are digests, so the table holds nothing a request could be rebuilt from.
func (d delivery) keys() []string {
	return []string{"fal:req:" + digest(d.requestID), "fal:sig:" + digest(strings.ToLower(d.signature))}
}

// message is the text fal signs.
func (d delivery) message(body []byte) []byte {
	sum := sha256.Sum256(body)
	return []byte(d.requestID + "\n" + d.userID + "\n" + d.timestamp + "\n" + hex.EncodeToString(sum[:]))
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// Why a signature was refused. They go in the log; the sender is told only
// that the signature is bad.
var (
	errNoSignature    = errors.New("no signature")
	errBadSignature   = errors.New("signature does not match")
	errStaleSignature = errors.New("signature outside its window")
	errNoKeys         = errors.New("no public keys of fal's")
)

// verify checks a delivery's signature. The window is checked first, so a
// stale replay costs no fetch of the keys.
func (h *Hook) verify(ctx context.Context, d delivery, body []byte, now time.Time) error {
	if d.requestID == "" || d.userID == "" || d.timestamp == "" || d.signature == "" {
		return errNoSignature
	}
	secs, err := strconv.ParseInt(d.timestamp, 10, 64)
	if err != nil {
		return errBadSignature
	}
	if dt := now.Sub(time.Unix(secs, 0)); dt > SignatureWindow || dt < -SignatureWindow {
		return errStaleSignature
	}
	sig, err := hex.DecodeString(d.signature)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errBadSignature
	}
	if h.Keys == nil {
		return errNoKeys
	}
	return h.Keys.verify(ctx, d.message(body), sig, now)
}

// JWKS is fal's public keys, fetched from URL and kept keysFor. A signature
// none of them takes fetches them again, at most once in keysAgain, in case
// fal rotated its key.
type JWKS struct {
	// URL is where the keys are, DefaultJWKSURL when empty.
	URL string
	// HTTP fetches them; a client with no timeout of its own is bounded by
	// keysCall.
	HTTP *http.Client

	mu      sync.Mutex
	keys    []ed25519.PublicKey
	fetched time.Time
	tried   time.Time
}

func (k *JWKS) verify(ctx context.Context, msg, sig []byte, now time.Time) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	stale := k.keys == nil || now.Sub(k.fetched) > keysFor
	if stale {
		k.fetch(ctx, now)
	}
	if k.keys == nil {
		return errNoKeys
	}
	if k.match(msg, sig) {
		return nil
	}
	if !stale {
		// fetch makes no call within keysAgain of the last one.
		k.fetch(ctx, now)
		if k.match(msg, sig) {
			return nil
		}
	}
	return errBadSignature
}

func (k *JWKS) match(msg, sig []byte) bool {
	for _, pub := range k.keys {
		if ed25519.Verify(pub, msg, sig) {
			return true
		}
	}
	return false
}

// fetch reads the keys. Keys that cannot be read leave those kept before;
// the time of the try is kept either way, so a fetch that fails is not
// made again before keysAgain.
func (k *JWKS) fetch(ctx context.Context, now time.Time) {
	if !k.tried.IsZero() && now.Sub(k.tried) < keysAgain {
		return
	}
	k.tried = now
	keys, err := k.read(ctx)
	if err != nil || len(keys) == 0 {
		return
	}
	k.keys, k.fetched = keys, now
}

func (k *JWKS) read(ctx context.Context) ([]ed25519.PublicKey, error) {
	link := k.URL
	if link == "" {
		link = DefaultJWKSURL
	}
	client := k.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), keysCall)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fal's keys: %d", resp.StatusCode)
	}
	var set struct {
		Keys []struct {
			Kty string `json:"kty"`
			Crv string `json:"crv"`
			X   string `json:"x"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&set); err != nil {
		return nil, err
	}
	var keys []ed25519.PublicKey
	for _, jwk := range set.Keys {
		if jwk.Kty != "OKP" || jwk.Crv != "Ed25519" {
			continue
		}
		raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(jwk.X, "="))
		if err != nil || len(raw) != ed25519.PublicKeySize {
			continue
		}
		keys = append(keys, ed25519.PublicKey(raw))
	}
	return keys, nil
}

// HookStore is Deliveries on PostgreSQL. Wake is jobs.Queue.PollNowTx.
type HookStore struct {
	Pool *pgxpool.Pool
	Wake func(ctx context.Context, tx pgx.Tx, jobID int64) (bool, error)
}

// deliveryTTL is how long a delivery is remembered: far longer than fal
// retries or a signature stays valid.
const deliveryTTL = "7 days"

func (s *HookStore) Job(ctx context.Context, id int64) (HookJob, error) {
	var status string
	var providerJobID *string
	err := s.Pool.QueryRow(ctx, `
		SELECT status, provider_job_id FROM job WHERE id=$1 AND provider='fal'`, id).Scan(&status, &providerJobID)
	if errors.Is(err, pgx.ErrNoRows) {
		return HookJob{}, ErrNoJob
	}
	if err != nil {
		return HookJob{}, fmt.Errorf("look up job %d: %w", id, err)
	}
	var j HookJob
	if providerJobID != nil {
		if _, requestID, err := parseRunID(*providerJobID); err == nil {
			j.RequestID = requestID
		}
	}
	j.Waiting = status == "running" && j.RequestID != ""
	return j, nil
}

func (s *HookStore) Record(ctx context.Context, id int64, keys []string) (fresh, woken bool, err error) {
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			INSERT INTO webhook_delivery (provider, job_id, key)
			SELECT 'fal', $1, k FROM unnest($2::text[]) AS k
			ON CONFLICT DO NOTHING`, id, keys)
		if err != nil {
			return err
		}
		fresh = tag.RowsAffected() == int64(len(keys))
		if _, err := tx.Exec(ctx, `DELETE FROM webhook_delivery WHERE received_at < now() - interval '`+deliveryTTL+`'`); err != nil {
			return err
		}
		if !fresh {
			return nil
		}
		woken, err = s.Wake(ctx, tx, id)
		return err
	})
	return fresh, woken, err
}
