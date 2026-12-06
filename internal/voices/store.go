// SPDX-License-Identifier: Apache-2.0
package voices

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asterfield-dev/framy/internal/jobs"
)

// Voice is a voice a person keeps at a provider, as framy.voice has it.
type Voice struct {
	// ID is framy's id, what a run names as its custom_voice.
	ID int64 `json:"id"`
	// Provider is gemini, xai or elevenlabs.
	Provider string `json:"provider"`
	// ProviderVoiceID is the provider's id: Gemini's voice_..., or a
	// SpaceXSI custom voice's. It is no secret: only the key of the account
	// that made it can speak with it.
	ProviderVoiceID string `json:"provider_voice_id"`
	Name            string `json:"name"`
	// Model is the model the provider made it for, "" when it did not say.
	Model      string     `json:"model,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	// ExpiresAt is when the provider drops it unless a run uses it first
	// (Gemini: a year after the last use); none for SpaceXSI's, which stay
	// until the person deletes them in its console.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// MaxPerPerson bounds the voices one person keeps in framy. Google keeps at
// most 200 in a project and SpaceXSI 30 in a team; framy's bound only keeps
// one account from filling the table.
const MaxPerPerson = 50

const columns = `id, provider, provider_voice_id, name, COALESCE(model, ''), created_at, last_used_at, expires_at`

// active is a job that may still send the voice: one queued or running.
const usedByActive = `EXISTS (SELECT 1 FROM job_voice jv JOIN job j ON j.id = jv.job_id
	WHERE jv.voice_id = v.id AND j.status IN ('queued', 'running'))`

// store reads and writes framy.voice.
type store struct{ pool *pgxpool.Pool }

func scanVoice(row pgx.Row) (Voice, error) {
	var v Voice
	err := row.Scan(&v.ID, &v.Provider, &v.ProviderVoiceID, &v.Name, &v.Model, &v.CreatedAt, &v.LastUsedAt, &v.ExpiresAt)
	return v, err
}

// list is the person's voices that have not expired, newest first.
func (s store) list(ctx context.Context, user int64) ([]Voice, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+columns+` FROM voice v
		WHERE user_id = $1 AND (expires_at IS NULL OR expires_at > now()) ORDER BY created_at DESC, id DESC`, user)
	if err != nil {
		return nil, fmt.Errorf("list the voices of %d: %w", user, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Voice, error) { return scanVoice(r) })
	if err != nil {
		return nil, fmt.Errorf("list the voices of %d: %w", user, err)
	}
	return out, nil
}

// all is every voice of the person's, expired ones too: what deleting the
// account deletes at the providers.
func (s store) all(ctx context.Context, user int64) ([]Voice, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+columns+` FROM voice v WHERE user_id = $1 ORDER BY id`, user)
	if err != nil {
		return nil, fmt.Errorf("read the voices of %d: %w", user, err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Voice, error) { return scanVoice(r) })
	if err != nil {
		return nil, fmt.Errorf("read the voices of %d: %w", user, err)
	}
	return out, nil
}

// keep writes a voice the provider made or confirmed, with the person's
// word for it. The same provider's id kept again (a SpaceXSI id pasted
// twice) takes the new name and word and stays one voice. Over
// MaxPerPerson it is ErrLimit, and nothing is written. The person is in
// core.person already: core.touch put them there when they signed in.
func (s store) keep(ctx context.Context, user int64, v Voice, c jobs.Consent) (Voice, error) {
	var out Voice
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// One person's voices are counted and written one request at a time.
		if err := jobs.LockPerson(ctx, tx, user); err != nil {
			return err
		}
		var n int
		err := tx.QueryRow(ctx, `SELECT count(*) FROM voice WHERE user_id = $1 AND provider_voice_id <> $2
			AND (expires_at IS NULL OR expires_at > now())`, user, v.ProviderVoiceID).Scan(&n)
		if err != nil {
			return err
		}
		if n >= MaxPerPerson {
			return ErrLimit
		}
		out, err = scanVoice(tx.QueryRow(ctx, `
			INSERT INTO voice AS v (user_id, provider, provider_voice_id, name, model, consent_by, consent_at, consent_version, expires_at)
			VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6, $7, $8, $9)
			ON CONFLICT (user_id, provider, provider_voice_id) DO UPDATE SET
			  name = EXCLUDED.name, model = COALESCE(EXCLUDED.model, v.model),
			  consent_by = EXCLUDED.consent_by, consent_at = EXCLUDED.consent_at,
			  consent_version = EXCLUDED.consent_version, expires_at = EXCLUDED.expires_at
			RETURNING `+columns,
			user, v.Provider, v.ProviderVoiceID, v.Name, v.Model, c.By, c.At, c.Version, v.ExpiresAt))
		return err
	})
	if err != nil {
		if errors.Is(err, ErrLimit) {
			return Voice{}, err
		}
		return Voice{}, fmt.Errorf("keep a voice of %d: %w", user, err)
	}
	return out, nil
}

// held is a voice being deleted: its row, and the day it had before
// hold took it out of use.
type held struct {
	voice   Voice
	expires *time.Time
}

// hold takes a voice of the person's out of use before it is deleted at
// its provider: its day is set to now, so the queue makes no new run with
// it (jobs.insertVoice takes a voice whose day is ahead) and the list no
// longer shows it, and no lock is held while the provider is asked. A
// voice a queued or running job may still send is ErrInUse; one that is
// not the person's is ErrNotFound. The row lock of the check orders it
// with a new job's reference to the voice: the job either came first and
// is counted, or finds the voice past its day.
func (s store) hold(ctx context.Context, user, id int64) (held, error) {
	var h held
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var inUse bool
		v := &h.voice
		err := tx.QueryRow(ctx, `SELECT `+columns+`, `+usedByActive+` FROM voice v WHERE id = $1 AND user_id = $2 FOR UPDATE`, id, user).
			Scan(&v.ID, &v.Provider, &v.ProviderVoiceID, &v.Name, &v.Model, &v.CreatedAt, &v.LastUsedAt, &v.ExpiresAt, &inUse)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrNotFound
		case err != nil:
			return fmt.Errorf("delete voice %d: %w", id, err)
		case inUse:
			return ErrInUse
		}
		h.expires = v.ExpiresAt
		if _, err := tx.Exec(ctx, `UPDATE voice SET expires_at = now() WHERE id = $1`, id); err != nil {
			return fmt.Errorf("delete voice %d: %w", id, err)
		}
		return nil
	})
	return h, err
}

// release gives a held voice its day back, when its provider would not
// delete it: the person may try again. A voice the hourly sweep took
// meanwhile, as past its day, is gone from framy and stays at the provider
// until it expires there; that is logged.
func (s store) release(ctx context.Context, h held, log *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	tag, err := s.pool.Exec(ctx, `UPDATE voice SET expires_at = $2 WHERE id = $1`, h.voice.ID, h.expires)
	switch {
	case err != nil:
		log.Error("a voice its provider would not delete stays out of use", "provider", h.voice.Provider, "voice", h.voice.ID, "error", err)
	case tag.RowsAffected() == 0:
		log.Warn("a voice its provider would not delete was swept meanwhile", "provider", h.voice.Provider, "voice", h.voice.ID)
	}
}

// forget deletes the row of a voice hold took out of use. A finished
// run's job_voice keeps the word it ran with, and its voice_id goes NULL.
// A row the sweep took first is gone all the same.
func (s store) forget(ctx context.Context, user, id int64) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM voice WHERE id = $1 AND user_id = $2`, id, user); err != nil {
		return fmt.Errorf("delete voice %d: %w", id, err)
	}
	return nil
}

// sweep deletes the voices past their day that no queued or running job
// may still send. The provider has dropped them itself (Google a year after
// the last use), so nothing is asked of it. It returns how many went.
func (s store) sweep(ctx context.Context) (int, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM voice v WHERE expires_at <= now() AND NOT `+usedByActive)
	if err != nil {
		return 0, fmt.Errorf("sweep expired voices: %w", err)
	}
	return int(tag.RowsAffected()), nil
}
