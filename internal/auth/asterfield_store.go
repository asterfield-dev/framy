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

// signingIn and signingOut are the two sides of one lock, held until tx ends:
// whatever makes a session, or lets a device have one, shares it, and
// whatever ends the sessions of a person has it alone. So a sign-out sees
// every session made before it, and every sign-in after it sees the sign-out
// (notSignedOut), with nothing between. Both are a few rows of work, so one
// lock serves everybody.
func signingIn(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('framy.sign_out', 0))`)
	return err
}

func signingOut(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('framy.sign_out', 0))`)
	return err
}

// notSignedOut is ErrSignedOut for a sign-in that began no later than the
// person signed out of it, as the person, with any account, or of the account
// sub ("" for none), and for one of a session sid that ended there. The
// account counts in whole seconds, and the same second is out as well (its
// contract); an ended session of it signs nobody in again, whenever.
func notSignedOut(ctx context.Context, tx pgx.Tx, sub, sid string, userID int64, began time.Time) error {
	var out bool
	err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM asterfield_out_person WHERE user_id = $1 AND at >= $2)
		 OR EXISTS (SELECT 1 FROM asterfield_out
		   WHERE sub = NULLIF($3, '')::uuid AND (sid = '' AND main <> $1 AND at >= $2 OR sid <> '' AND sid = $4))`,
		userID, began.Truncate(time.Second), sub, sid).Scan(&out)
	if err == nil && out {
		err = ErrSignedOut
	}
	return err
}

// stillThem is ErrSignedOut for a session of the account sub for userID when
// it signed in as another Telegram since: that one ended the sessions of this
// one, and would miss a session that is written only now. The row is held, so
// whoever signs in as another waits for the session and ends it.
func stillThem(ctx context.Context, tx pgx.Tx, sub string, userID int64) error {
	var last int64
	err := tx.QueryRow(ctx, `SELECT user_id FROM asterfield_person WHERE sub = NULLIF($1, '')::uuid FOR SHARE`, sub).Scan(&last)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err == nil && last != userID {
		err = ErrSignedOut
	}
	return err
}

// SignIn implements Accounts.
func (p *PGSessions) SignIn(ctx context.Context, in AccountSignIn, now time.Time) (bool, error) {
	var other bool
	err := p.end(ctx, func(tx pgx.Tx) (int64, error) {
		if err := signingIn(ctx, tx); err != nil {
			return 0, err
		}
		if err := notSignedOut(ctx, tx, in.Sub, in.SID, in.UserID, in.At); err != nil {
			return 0, err
		}
		var was int64
		err := tx.QueryRow(ctx, `SELECT user_id FROM asterfield_person WHERE sub = $1::uuid FOR UPDATE`, in.Sub).Scan(&was)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return 0, err
		}
		other = was != 0 && was != in.UserID
		if was == 0 && len(in.Also) > 0 {
			if err := tx.QueryRow(ctx, `SELECT
				EXISTS (SELECT 1 FROM job WHERE user_id = ANY($1) AND deleted_at IS NULL AND queued_at IS NOT NULL) OR
				EXISTS (SELECT 1 FROM connection WHERE user_id = ANY($1))`, in.Also).Scan(&other); err != nil {
				return 0, err
			}
		}
		// An event, or another sign-in, may have told of newer Telegrams
		// already.
		tag, err := tx.Exec(ctx,
			`INSERT INTO asterfield_person AS a (sub, user_id, telegram_ids, version, told_at, first_at, last_at)
			 VALUES ($1::uuid, $2, $3, $6, $4, $5, $5)
			 ON CONFLICT (sub) DO UPDATE SET user_id = EXCLUDED.user_id, last_at = EXCLUDED.last_at,
			   telegram_ids = CASE WHEN (a.version, a.told_at) > (EXCLUDED.version, EXCLUDED.told_at) THEN a.telegram_ids ELSE EXCLUDED.telegram_ids END,
			   version = EXCLUDED.version, told_at = GREATEST(a.told_at, EXCLUDED.told_at)
			 WHERE a.version <= EXCLUDED.version`,
			in.Sub, in.UserID, append([]int64{in.UserID}, in.Also...), in.At, now, in.Version)
		if err != nil {
			return 0, err
		}
		if tag.RowsAffected() == 0 {
			// Its main Telegram may not be that any more. The next sign-in says
			// which one is.
			return 0, ErrSignedOut
		}
		return endSessions(ctx, tx, ending{sub: in.Sub, keep: in.UserID}, in.At)
	})
	return other && err == nil, err
}

// Apply implements Accounts. The event's id is written in the transaction
// that does what it asks, so one that failed half way is not taken as done,
// and the same event at the same moment waits for the first.
func (p *PGSessions) Apply(ctx context.Context, e AccountEvent, now time.Time) (int64, error) {
	var ended int64
	err := p.end(ctx, func(tx pgx.Tx) (int64, error) {
		if err := signingOut(ctx, tx); err != nil {
			return 0, err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO asterfield_event (jti, seen_at) VALUES ($1, $2) ON CONFLICT DO NOTHING`, e.ID, now)
		if err != nil || tag.RowsAffected() == 0 {
			return 0, err
		}
		switch e.Kind {
		case EventLogout:
			ended, err = signOut(ctx, tx, e)
		case EventIdentities:
			ended, err = changeIdentities(ctx, tx, e)
		case EventMerged:
			err = mergeAccounts(ctx, tx, e)
		case EventDeleted:
			// The person may go on here as they did before there was an
			// account: only what came of it ends.
			if err = shut(ctx, tx, e.Sub, "", 0, e.At); err != nil {
				return 0, err
			}
			if ended, err = endSessions(ctx, tx, ending{sub: e.Sub}, e.At); err != nil {
				return 0, err
			}
			_, err = tx.Exec(ctx, `DELETE FROM asterfield_person WHERE sub = $1::uuid`, e.Sub)
		default:
			err = fmt.Errorf("auth: no such event %q", e.Kind)
		}
		return ended, err
	})
	if err != nil {
		return 0, err
	}
	return ended, nil
}

// signOut is "sign out everywhere": every session of every Telegram of the
// account that began by then ends, whatever it came of: of those the event
// names, which may be gone from the account since, and of those framy knows of,
// which may be there since. When they disconnected framy the account is
// forgotten. With e.SID it is one session of the account that ended, and only
// what came of it here; with e.Own its browser alone.
func signOut(ctx context.Context, tx pgx.Tx, e AccountEvent) (int64, error) {
	if err := shut(ctx, tx, e.Sub, e.SID, 0, e.At); err != nil {
		return 0, err
	}
	what := ending{sub: e.Sub, sid: e.SID, browser: e.Own}
	if e.SID == "" {
		err := tx.QueryRow(ctx, `SELECT telegram_ids FROM asterfield_person WHERE sub = $1::uuid`, e.Sub).Scan(&what.people)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return 0, err
		}
		what.people = append(what.people, e.Telegrams...)
		if _, err := tx.Exec(ctx,
			`INSERT INTO asterfield_out_person AS o (user_id, at) SELECT DISTINCT unnest($1::bigint[]), $2::timestamptz
			 ON CONFLICT (user_id) DO UPDATE SET at = GREATEST(o.at, EXCLUDED.at)`, what.people, e.At); err != nil {
			return 0, err
		}
	}
	n, err := endSessions(ctx, tx, what, e.At)
	if err == nil && e.Disconnected {
		_, err = tx.Exec(ctx, `DELETE FROM asterfield_person WHERE sub = $1::uuid`, e.Sub)
	}
	return n, err
}

// changeIdentities ends the account's sessions for a number that is not its
// main Telegram any more, and keeps which Telegrams it has. An event that is
// older than what framy knows already changes nothing. Whom framy
// opened as last stays as it was: the next sign-in tells the person when that
// is another.
func changeIdentities(ctx context.Context, tx pgx.Tx, e AccountEvent) (int64, error) {
	var older bool
	err := tx.QueryRow(ctx, `SELECT (version, told_at) > ($2, $3) FROM asterfield_person WHERE sub = $1::uuid`, e.Sub, e.Version, e.At).Scan(&older)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) || older {
		return 0, err
	}
	if err := shut(ctx, tx, e.Sub, "", e.UserID, e.At); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE asterfield_person SET telegram_ids = $2, version = $4, told_at = $3 WHERE sub = $1::uuid`,
		e.Sub, append([]int64{}, e.Telegrams...), e.At, e.Version); err != nil {
		return 0, err
	}
	return endSessions(ctx, tx, ending{sub: e.Sub, keep: e.UserID}, e.At)
}

// shut writes that no sign-in of the account from before at opens anything
// here any more: notSignedOut reads it.
func shut(ctx context.Context, tx pgx.Tx, sub, sid string, main int64, at time.Time) error {
	_, err := tx.Exec(ctx,
		`INSERT INTO asterfield_out AS o (sub, sid, main, at) VALUES ($1::uuid, $2, $3, $4)
		 ON CONFLICT (sub, sid, main) DO UPDATE SET at = GREATEST(o.at, EXCLUDED.at)`, sub, sid, main, at)
	return err
}

// ending says which sessions end: those of people, and those that came of the
// account sub, of its one session sid when that is set, but for the sessions
// of the person keep. With browser the programs let in from them stay.
type ending struct {
	people   []int64
	sub, sid string
	keep     int64
	browser  bool
}

// endSessions ends the sessions that began by at, in its whole second, or
// with a sid whenever they began, and the device sign-ins they approved that
// no CLI has collected. It says how many sessions there were.
func endSessions(ctx context.Context, tx pgx.Tx, e ending, at time.Time) (int64, error) {
	args := []any{e.people, e.sub, e.sid, e.keep, at.Truncate(time.Second).Add(time.Second), e.browser}
	if _, err := tx.Exec(ctx,
		`DELETE FROM device_login WHERE NOT $6 AND ($3 <> '' OR COALESCE(began_at, answered_at) < $5) AND device_hash IN (
		   SELECT device_hash FROM device_login WHERE user_id = ANY($1::bigint[])
		   UNION ALL
		   SELECT device_hash FROM asterfield_device JOIN device_login USING (device_hash)
		   WHERE sub = $2::uuid AND ($3 = '' OR sid = $3) AND user_id IS DISTINCT FROM $4)`, args...); err != nil {
		return 0, err
	}
	tag, err := tx.Exec(ctx,
		`DELETE FROM session WHERE (NOT $6 OR kind = 'site') AND ($3 <> '' OR COALESCE(began_at, created_at) < $5) AND token_hash IN (
		   SELECT token_hash FROM session WHERE user_id = ANY($1::bigint[])
		   UNION ALL
		   SELECT token_hash FROM asterfield_session JOIN session USING (token_hash)
		   WHERE sub = $2::uuid AND ($3 = '' OR sid = $3) AND user_id <> $4)`, args...)
	return tag.RowsAffected(), err
}

// mergeAccounts gives the sessions of the account e.From to e.Sub, so a later
// event about it reaches them. No session ends and no work moves. When both
// accounts were in framy, asterfield_person keeps the person From was: the
// next sign-in is for the main Telegram, ends the sessions of the other and
// tells the person there are two. The Telegrams are those the event names, or
// those framy heard of since: one From had and the account has no more is
// nobody's here.
func mergeAccounts(ctx context.Context, tx pgx.Tx, e AccountEvent) error {
	// A sign-in of From on its way here would make a session of an account
	// nothing is ever said of again.
	if err := shut(ctx, tx, e.From, "", 0, e.At); err != nil {
		return err
	}
	for _, q := range []string{
		`UPDATE asterfield_device SET sub = $1::uuid WHERE sub = $2::uuid`,
		`UPDATE asterfield_session SET sub = $1::uuid WHERE sub = $2::uuid`,
	} {
		if _, err := tx.Exec(ctx, q, e.Sub, e.From); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO asterfield_person AS a (sub, user_id, telegram_ids, version, told_at, first_at, last_at)
		 SELECT $1::uuid, user_id, $3, $4, $5, first_at, last_at FROM asterfield_person WHERE sub = $2::uuid
		 ON CONFLICT (sub) DO UPDATE SET user_id = EXCLUDED.user_id,
		   telegram_ids = CASE WHEN (a.version, a.told_at) > (EXCLUDED.version, EXCLUDED.told_at) THEN a.telegram_ids ELSE EXCLUDED.telegram_ids END,
		   version = GREATEST(a.version, EXCLUDED.version), told_at = GREATEST(a.told_at, EXCLUDED.told_at), first_at = LEAST(a.first_at, EXCLUDED.first_at)`,
		e.Sub, e.From, append([]int64{}, e.Telegrams...), e.Version, e.At); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM asterfield_person WHERE sub = $1::uuid`, e.From)
	return err
}

// Account implements Accounts.
func (p *PGSessions) Account(ctx context.Context, hash [32]byte) (idToken string, ok bool, err error) {
	err = p.pool.QueryRow(ctx, `SELECT COALESCE(id_token, '') FROM asterfield_session WHERE token_hash = $1`, hash[:]).Scan(&idToken)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return idToken, err == nil, err
}
