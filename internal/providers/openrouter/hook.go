// SPDX-License-Identifier: Apache-2.0
package openrouter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asterfield-dev/framy/internal/metrics"
)

// HookPattern is the route of OpenRouter's video webhooks on the public
// server: web.Server.Handle(openrouter.HookPattern, hook).
const HookPattern = "POST " + hookPrefix + "{job}/{mac}"

const (
	idempotencyHeader = "X-OpenRouter-Idempotency-Key"
	// maxHookBody bounds a delivery: a job object is a few hundred bytes.
	maxHookBody = 64 << 10
)

// HookJob is what the hook needs to know about the job a webhook names.
type HookJob struct {
	// Waiting: the run is out at OpenRouter, and its next poll can be brought
	// forward.
	Waiting bool
}

// ErrNoJob: the job a webhook names does not exist.
var ErrNoJob = errors.New("no such job")

// Deliveries is the hook's side of the database.
type Deliveries interface {
	// Job says whether a job waits for OpenRouter.
	Job(ctx context.Context, id int64) (HookJob, error)
	// Record notes a delivery under its keys and, if none was seen before,
	// brings the job's next poll forward, in one step. fresh is false for a
	// delivery seen before, which did nothing; woken says whether a poll was
	// brought forward.
	Record(ctx context.Context, id int64, keys []string) (fresh, woken bool, err error)
}

// Hook receives OpenRouter's video webhooks. A webhook is a hint that a run
// changed, never the result: it brings the job's next poll forward and the
// poll asks OpenRouter, with the key that pays for the job. Nothing a webhook
// carries is believed, so the worst a forged one can do is cost one poll,
// which costs nothing.
//
// Its checks, in order:
//
//   - the MAC in the path, in constant time, before anything else is read:
//     the path is the capability to talk to the job at all. Every job is
//     paid from its person's own key and workspace, whose signing secret
//     framy cannot know, so a delivery is not checked beyond the path;
//   - the delivery's X-OpenRouter-Idempotency-Key against deliveries already
//     acted on, so a retry does nothing twice.
//
// Every answer that is not a failure of framy's own is a 2xx or a 4xx that
// OpenRouter has no reason to retry; the work happens in the queue, never in
// the request.
type Hook struct {
	Callbacks  Callbacks
	Deliveries Deliveries
	Log        *slog.Logger
}

func (h *Hook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	log := h.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}

	id, err := strconv.ParseInt(r.PathValue("job"), 10, 64)
	if err != nil || id <= 0 || !h.Callbacks.Valid(id, r.PathValue("mac")) {
		// The path is never logged: its last segment is the capability.
		metrics.OpenRouterHooks.Inc("bad_path")
		http.NotFound(w, r)
		return
	}
	// The body is read only to bound it: nothing a webhook carries is
	// believed.
	if _, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxHookBody)); err != nil {
		status := http.StatusBadRequest
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(w, http.StatusText(status), status)
		return
	}

	job, err := h.Deliveries.Job(r.Context(), id)
	switch {
	case errors.Is(err, ErrNoJob):
		metrics.OpenRouterHooks.Inc("ignored")
		log.Debug("openrouter webhook for a job that is gone", "job", id)
		w.WriteHeader(http.StatusNoContent)
		return
	case err != nil:
		metrics.OpenRouterHooks.Inc("error")
		log.Error("openrouter webhook: look up the job", "job", id, "error", err)
		http.Error(w, "try again", http.StatusInternalServerError)
		return
	}

	if !job.Waiting {
		// Ended, or the id is not saved yet: the poll that is due finds out.
		metrics.OpenRouterHooks.Inc("ignored")
		w.WriteHeader(http.StatusNoContent)
		return
	}

	fresh, woken, err := h.Deliveries.Record(r.Context(), id, deliveryKeys(r))
	switch {
	case err != nil:
		metrics.OpenRouterHooks.Inc("error")
		log.Error("openrouter webhook: record the delivery", "job", id, "error", err)
		http.Error(w, "try again", http.StatusInternalServerError)
		return
	case !fresh:
		metrics.OpenRouterHooks.Inc("duplicate")
		log.Debug("openrouter webhook seen before", "job", id)
	case woken:
		metrics.OpenRouterHooks.Inc("woken")
		log.Debug("openrouter webhook brought a poll forward", "job", id)
	default:
		metrics.OpenRouterHooks.Inc("ignored")
	}
	w.WriteHeader(http.StatusNoContent)
}

// deliveryKeys names a delivery for the table of those already acted on. The
// keys are digests, so the table holds nothing a request could be rebuilt
// from.
func deliveryKeys(r *http.Request) []string {
	var keys []string
	if v := strings.TrimSpace(r.Header.Get(idempotencyHeader)); v != "" {
		keys = append(keys, "idem:"+digest(v))
	}
	return keys
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// HookStore is Deliveries on PostgreSQL. Wake is jobs.Queue.PollNowTx.
type HookStore struct {
	Pool *pgxpool.Pool
	Wake func(ctx context.Context, tx pgx.Tx, jobID int64) (bool, error)
}

// deliveryTTL is how long a delivery is remembered: far longer than any
// sender retries or a signature stays valid.
const deliveryTTL = "7 days"

func (s *HookStore) Job(ctx context.Context, id int64) (HookJob, error) {
	var j HookJob
	var status string
	var providerJobID *string
	err := s.Pool.QueryRow(ctx, `
		SELECT status, provider_job_id FROM job WHERE id=$1 AND provider='openrouter'`, id).Scan(&status, &providerJobID)
	if errors.Is(err, pgx.ErrNoRows) {
		return HookJob{}, ErrNoJob
	}
	if err != nil {
		return HookJob{}, fmt.Errorf("look up job %d: %w", id, err)
	}
	j.Waiting = status == "running" && providerJobID != nil
	return j, nil
}

func (s *HookStore) Record(ctx context.Context, id int64, keys []string) (fresh, woken bool, err error) {
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		fresh = true
		if len(keys) > 0 {
			tag, err := tx.Exec(ctx, `
				INSERT INTO webhook_delivery (provider, job_id, key)
				SELECT 'openrouter', $1, k FROM unnest($2::text[]) AS k
				ON CONFLICT DO NOTHING`, id, keys)
			if err != nil {
				return err
			}
			fresh = tag.RowsAffected() == int64(len(keys))
			if _, err := tx.Exec(ctx, `DELETE FROM webhook_delivery WHERE received_at < now() - interval '`+deliveryTTL+`'`); err != nil {
				return err
			}
		}
		if !fresh {
			return nil
		}
		woken, err = s.Wake(ctx, tx, id)
		return err
	})
	return fresh, woken, err
}
