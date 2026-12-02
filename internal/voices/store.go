// SPDX-License-Identifier: Apache-2.0
package voices

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asterfield-dev/framy/internal/jobs"
)

// Voice is a voice a person keeps at a provider, as framy.voice has it.
type Voice struct {
	// ID is framy's id, what a run names as its custom_voice.
	ID int64 `json:"id"`
	// Provider is gemini or xai.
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

// remove deletes a voice of the person's: drop deletes it at the provider
// first, while the row is locked, so no run is made with it meanwhile (a
// new job's reference to it waits for the lock and then finds no voice). A
// voice a queued or running job may still send is ErrInUse; one that is not
// the person's is ErrNotFound. When drop fails, the row stays for another
// try.
func (s store) remove(ctx context.Context, user, id int64, drop func(Voice) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var inUse bool
		var v Voice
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
		if err := drop(v); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM voice WHERE id = $1`, id); err != nil {
			return fmt.Errorf("delete voice %d: %w", id, err)
		}
		return nil
	})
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
