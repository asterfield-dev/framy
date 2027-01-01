// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// eventLife is how long an event's id is kept: the account sends one again
// for seven days.
const eventLife = 8 * 24 * time.Hour

// SignIn implements Accounts.
func (p *PGSessions) SignIn(ctx context.Context, sub string, userID int64, also []int64, now time.Time) (bool, error) {
	var other bool
	err := p.end(ctx, func(tx pgx.Tx) (int64, error) {
		var was int64
		err := tx.QueryRow(ctx, `SELECT user_id FROM asterfield_person WHERE sub = $1::uuid FOR UPDATE`, sub).Scan(&was)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return 0, err
		}
		other = was != 0 && was != userID
		if was == 0 && len(also) > 0 {
			if err := tx.QueryRow(ctx, `SELECT
				EXISTS (SELECT 1 FROM job WHERE user_id = ANY($1) AND deleted_at IS NULL AND queued_at IS NOT NULL) OR
				EXISTS (SELECT 1 FROM connection WHERE user_id = ANY($1))`, also).Scan(&other); err != nil {
				return 0, err
			}
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO asterfield_person (sub, user_id, first_at, last_at) VALUES ($1::uuid, $2, $3, $3)
			 ON CONFLICT (sub) DO UPDATE SET user_id = EXCLUDED.user_id, last_at = EXCLUDED.last_at`,
			sub, userID, now); err != nil {
			return 0, err
		}
		return endAccount(ctx, tx, sub, userID)
	})
	return other, err
}

// Apply implements Accounts. The event's id is written in the transaction
// that does what it asks, so one that failed half way is not taken as done,
// and the same event at the same moment waits for the first.
func (p *PGSessions) Apply(ctx context.Context, e AccountEvent, now time.Time) (int64, error) {
	var ended int64
	err := p.end(ctx, func(tx pgx.Tx) (int64, error) {
		tag, err := tx.Exec(ctx, `INSERT INTO asterfield_event (jti, seen_at) VALUES ($1, $2) ON CONFLICT DO NOTHING`, e.ID, now)
		if err != nil || tag.RowsAffected() == 0 {
			return 0, err
		}
		switch e.Kind {
		case EventLogout:
			ended, err = endAccount(ctx, tx, e.Sub, 0)
			return ended, err
		case EventIdentities:
			// asterfield_person stays as it was: it says who framy last
			// opened as, and the next sign-in tells the person when that
			// changed.
			ended, err = endAccount(ctx, tx, e.Sub, e.UserID)
			return ended, err
		case EventDeleted:
			if ended, err = endAccount(ctx, tx, e.Sub, 0); err != nil {
				return 0, err
			}
			_, err = tx.Exec(ctx, `DELETE FROM asterfield_person WHERE sub = $1::uuid`, e.Sub)
			return ended, err
		case EventMerged:
			return mergeAccounts(ctx, tx, e.Sub, e.From)
		}
		return 0, fmt.Errorf("auth: no such event %q", e.Kind)
	})
	if err != nil {
		return 0, err
	}
	return ended, nil
}

// endAccount ends the sessions and the uncollected device sign-ins of the
// account sub, but for those of the person keep (0 for none), and says how
// many sessions there were.
//
// The order closes the way a session could slip through. Locking the
// sessions first waits for an answer to a device code one of them is giving
// (AnswerDevice), and stops a later one. Deleting the device sign-ins then
// waits for a poll that is making a CLI's session of one, and the last
// statement, with a snapshot of its own, sees that session.
func endAccount(ctx context.Context, tx pgx.Tx, sub string, keep int64) (int64, error) {
	if _, err := tx.Exec(ctx,
		`SELECT 1 FROM session s JOIN asterfield_session l USING (token_hash)
		 WHERE l.sub = $1::uuid AND s.user_id <> $2 ORDER BY token_hash FOR UPDATE OF s`, sub, keep); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx,
		`DELETE FROM device_login d USING asterfield_device l
		 WHERE l.device_hash = d.device_hash AND l.sub = $1::uuid AND d.user_id IS DISTINCT FROM $2`, sub, keep); err != nil {
		return 0, err
	}
	tag, err := tx.Exec(ctx,
		`DELETE FROM session s USING asterfield_session l
		 WHERE l.token_hash = s.token_hash AND l.sub = $1::uuid AND s.user_id <> $2`, sub, keep)
	return tag.RowsAffected(), err
}

// mergeAccounts gives the sessions of the account from to sub, so a later
// event about sub reaches them. No session ends and no work moves. When both
// accounts were in framy, asterfield_person keeps the person from was: the
// next sign-in is for the main Telegram, ends the sessions of the other and
// tells the person there are two. It returns 1, for the notice to the other
// processes, which remember whose a session is.
func mergeAccounts(ctx context.Context, tx pgx.Tx, sub, from string) (int64, error) {
	// As endAccount does: an answer to a device code under way comes first.
	if _, err := tx.Exec(ctx,
		`SELECT 1 FROM session s JOIN asterfield_session l USING (token_hash)
		 WHERE l.sub = $1::uuid ORDER BY token_hash FOR UPDATE OF s`, from); err != nil {
		return 0, err
	}
	for _, q := range []string{
		`UPDATE asterfield_device SET sub = $1::uuid WHERE sub = $2::uuid`,
		`UPDATE asterfield_session SET sub = $1::uuid WHERE sub = $2::uuid`,
		`INSERT INTO asterfield_person (sub, user_id, first_at, last_at)
		 SELECT $1::uuid, user_id, first_at, last_at FROM asterfield_person WHERE sub = $2::uuid
		 ON CONFLICT (sub) DO UPDATE SET user_id = EXCLUDED.user_id,
		   first_at = LEAST(asterfield_person.first_at, EXCLUDED.first_at)`,
	} {
		if _, err := tx.Exec(ctx, q, sub, from); err != nil {
			return 0, err
		}
	}
	_, err := tx.Exec(ctx, `DELETE FROM asterfield_person WHERE sub = $1::uuid`, from)
	return 1, err
}
