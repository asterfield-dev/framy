// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Kind says what a session is for. A cookie is read only as a KindSite, and
// a bearer token as a KindCLI when it has the CLI's prefix and as a
// KindMiniApp otherwise, so one cannot stand in for another.
type Kind string

const (
	// KindSite is the cookie the site keeps after a sign-in.
	KindSite Kind = "site"
	// KindMiniApp is the bearer token a Mini App exchanges its initData for.
	KindMiniApp Kind = "miniapp"
	// KindCLI is the bearer token `framy login` gets once the person
	// confirmed its device code on the site.
	KindCLI Kind = "cli"
)

// Session is a row of framy.session. The secret the browser holds is not in
// it, only the SHA-256 of that secret.
type Session struct {
	Hash [32]byte
	// ID is the session's public id, a UUID the database draws when the
	// session is stored: it names the session to its owner in the settings
	// and opens nothing.
	ID     string
	UserID int64
	Kind   Kind
	// Sub is the Asterfield account the session came of (asterfield.go), ""
	// for none, SID the session of the account it was signed in with, and
	// IDToken the account's token, which a site's session keeps to sign out
	// there as well. They are written and not read back.
	Sub, SID, IDToken string
	// Label and Client are what the device said of itself, or the system
	// and the browser of a site session; either may be empty.
	Label, Client string
	// Began is when the proof the session came of was signed: the iat of an
	// id_token, the auth_date of initData, and for a CLI what the session
	// has that let it in. Zero is Created. Signing out everywhere in the
	// account ends what began by then. Written and not read back.
	Began   time.Time
	Created time.Time
	Expires time.Time
	// LastUsed is when a request last came with it, written at most once
	// an hour (lastUsedEvery); zero when none has been written.
	LastUsed time.Time
}

// DeviceState is where a device sign-in stands.
type DeviceState string

const (
	DevicePending  DeviceState = "pending"
	DeviceApproved DeviceState = "approved"
	DeviceDenied   DeviceState = "denied"
)

// DeviceLogin is a row of framy.device_login: a `framy login` waiting for the
// person (RFC 8628). Neither code is in it, only their HMAC-SHA256
// (Auth.codeHash).
type DeviceLogin struct {
	DeviceHash, UserHash   [32]byte
	Client, Label, Country string
	Created, Expires       time.Time
	State                  DeviceState
	// UserID is who answered; 0 while it is pending.
	UserID int64
}

// Poll is what one poll of a device sign-in found.
type Poll struct {
	// State is the sign-in's state; empty when there is no live one with
	// that device code (never made, expired, or already given its token).
	State DeviceState
	// UserID is whose session was made, with DeviceApproved.
	UserID int64
}

// ErrSignedOut is the answer to a sign-in made before the person signed out
// of it in the Asterfield account: the event came first, and opens nothing
// for it any more.
var ErrSignedOut = errors.New("auth: the person signed out since this sign-in")

// ErrUserCodeTaken is StartDevice's answer when another sign-in holds the
// user code; the caller draws another.
var ErrUserCodeTaken = errors.New("auth: the user code is taken")

// Sessions is where sessions and device sign-ins are kept. The Postgres one
// is the real thing; tests may bring their own.
type Sessions interface {
	// Create stores s, or answers ErrSignedOut. The person has to exist in
	// core already.
	Create(ctx context.Context, s Session) error
	// Lookup finds the live session with this hash and kind: one that has not
	// expired at now. Not finding one is (zero, false, nil).
	Lookup(ctx context.Context, hash [32]byte, kind Kind, now time.Time) (Session, bool, error)
	// Extend moves the end of the live site session with this hash to
	// expires, and reports whether there was one: a session that ended at
	// now or was deleted stays ended.
	Extend(ctx context.Context, hash [32]byte, expires, now time.Time) (bool, error)
	// Used writes now as the last use of the live session with this hash
	// and, when expires is not zero, moves its end to expires if that is
	// later. It reports whether there was one.
	Used(ctx context.Context, hash [32]byte, now, expires time.Time) (bool, error)
	// List gives the person's sessions that are live at now, the last used
	// first.
	List(ctx context.Context, userID int64, now time.Time) ([]Session, error)
	// Delete ends one session. Ending one that is gone is not an error.
	Delete(ctx context.Context, hash [32]byte) error
	// DeleteID ends the person's session with this public id (a UUID in
	// its text form) and gives its hash; found is false when the person has
	// none by that id. Of a site's session PutOut says so from then on.
	DeleteID(ctx context.Context, userID int64, id string) (hash [32]byte, found bool, err error)
	// DeleteUser ends every session of a person, and every device sign-in
	// they approved that has not given its token yet, and says how many
	// sessions there were. PutOut says so of those of the site.
	DeleteUser(ctx context.Context, userID int64) (int64, error)
	// PutOut reports whether the site's session with this hash was ended by
	// DeleteID or DeleteUser: its browser still has the cookie, and the
	// person wanted it out (silent.go).
	PutOut(ctx context.Context, hash [32]byte) (bool, error)
	// DeleteExpired removes the sessions and device sign-ins that expired
	// before the given time.
	DeleteExpired(ctx context.Context, before time.Time) (int64, error)

	// StartDevice stores a new device sign-in, or answers ErrUserCodeTaken.
	// The stack's sign-ins that expired by d.Created go first: a poll of a
	// code that is gone answers as one of a code that expired, so the table
	// holds no more than a sign-in's life of starts.
	StartDevice(ctx context.Context, d DeviceLogin) error
	// FindDevice finds the device sign-in with this user code hash that has
	// not expired at now.
	FindDevice(ctx context.Context, userHash [32]byte, now time.Time) (DeviceLogin, bool, error)
	// AnswerDevice approves or denies the pending device sign-in with this
	// user code hash for the person of the session by, and reports whether
	// there was one: a sign-in is answered once. What a session approves
	// began with it and belongs to its Asterfield account, so it ends with
	// the session in everything the account says; a session that has just
	// ended approves nothing.
	AnswerDevice(ctx context.Context, userHash [32]byte, by Session, approve bool, now time.Time) (bool, error)
	// PollDevice is one poll of the CLI, in one transaction. A pending
	// sign-in answers DevicePending and is left as it is; a denied one is
	// deleted and answers DeviceDenied; an approved one stores s as the
	// approver's session, with the sign-in's label, client and account, is deleted
	// and answers DeviceApproved. So a device code gives at most one token.
	PollDevice(ctx context.Context, deviceHash [32]byte, now time.Time, s Session) (Poll, error)
}

// SessionsChannel is the PostgreSQL channel PGSessions notifies on when it
// ends sessions, in the transaction that ends them. Every process of framy
// remembers the sessions it found for a while (Auth.ForgetAll): production,
// the test bot, and the old process during a deploy. The notice carries
// nothing, so whoever LISTENs on the shared database, which asks for no
// rights, learns only that someone signed out.
const SessionsChannel = "framy_sessions"

// PGSessions keeps sessions in framy.session and device sign-ins in
// framy.device_login. The pool's search_path is framy, as everywhere in the
// service.
//
// Production and the test bot share the tables (docs/design.md, Stacks),
// and a session works only on the stack that made it: a cookie or a token
// of the test bot, which runs code not yet released, signs nobody in on
// production. A device sign-in, likewise, is answered and polled on its own
// stack. Ending a person's sessions ends them on every stack: the person is
// one.
type PGSessions struct {
	pool  *pgxpool.Pool
	stack string
}

// NewPGSessions keeps the sessions of stack (FRAMY_STACK, "" for
// production) in the pool's database.
func NewPGSessions(pool *pgxpool.Pool, stack string) *PGSessions {
	return &PGSessions{pool: pool, stack: stack}
}

// Create implements Sessions.
func (p *PGSessions) Create(ctx context.Context, s Session) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if err := signingIn(ctx, tx); err != nil {
			return err
		}
		if err := notSignedOut(ctx, tx, s.Sub, s.SID, s.UserID, s.began()); err != nil {
			return err
		}
		if err := stillThem(ctx, tx, s.Sub, s.UserID); err != nil {
			return err
		}
		return p.insert(ctx, tx, s)
	})
}

// began is Began with its zero read.
func (s Session) began() time.Time {
	if s.Began.IsZero() {
		return s.Created
	}
	return s.Began
}

func (p *PGSessions) insert(ctx context.Context, tx pgx.Tx, s Session) error {
	_, err := tx.Exec(ctx,
		`INSERT INTO session (token_hash, user_id, kind, label, client, created_at, expires_at, stack, began_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		s.Hash[:], s.UserID, string(s.Kind), s.Label, s.Client, s.Created, s.Expires, p.stack, s.began())
	if err != nil || s.Sub == "" {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO asterfield_session (token_hash, sub, sid, id_token) VALUES ($1, $2::uuid, $3, NULLIF($4, ''))`,
		s.Hash[:], s.Sub, s.SID, s.IDToken)
	return err
}

// Lookup implements Sessions with one query on the primary keys. A session
// of another stack is not found.
func (p *PGSessions) Lookup(ctx context.Context, hash [32]byte, kind Kind, now time.Time) (Session, bool, error) {
	s := Session{Hash: hash, Kind: kind}
	var lastUsed *time.Time
	err := p.pool.QueryRow(ctx,
		`SELECT user_id, created_at, expires_at, last_used_at FROM session
		 WHERE token_hash = $1 AND kind = $2 AND expires_at > $3 AND stack = $4`,
		hash[:], string(kind), now, p.stack).Scan(&s.UserID, &s.Created, &s.Expires, &lastUsed)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Session{}, false, nil
	case err != nil:
		return Session{}, false, err
	}
	if lastUsed != nil {
		s.LastUsed = *lastUsed
	}
	return s, true, nil
}

// Extend implements Sessions: a site session of this stack that has not
// expired lasts until expires.
func (p *PGSessions) Extend(ctx context.Context, hash [32]byte, expires, now time.Time) (bool, error) {
	tag, err := p.pool.Exec(ctx,
		`UPDATE session SET expires_at = $2 WHERE token_hash = $1 AND kind = 'site' AND expires_at > $3 AND stack = $4`,
		hash[:], expires, now, p.stack)
	return tag.RowsAffected() == 1, err
}

// Used implements Sessions.
func (p *PGSessions) Used(ctx context.Context, hash [32]byte, now, expires time.Time) (bool, error) {
	var until *time.Time
	if !expires.IsZero() {
		until = &expires
	}
	tag, err := p.pool.Exec(ctx,
		`UPDATE session SET last_used_at = $2, expires_at = GREATEST(expires_at, COALESCE($3, expires_at))
		 WHERE token_hash = $1 AND expires_at > $2 AND stack = $4`,
		hash[:], now, until, p.stack)
	return tag.RowsAffected() == 1, err
}

// maxListed bounds the sessions listed: a person has a few, and a Mini App
// opened often adds one an hour at most.
const maxListed = 200

// List implements Sessions: the person's sessions of this stack, which are
// the ones that can sign them in here.
func (p *PGSessions) List(ctx context.Context, userID int64, now time.Time) ([]Session, error) {
	rows, err := p.pool.Query(ctx,
		`SELECT token_hash, public_id::text, kind, label, client, created_at, expires_at, last_used_at FROM session
		 WHERE user_id = $1 AND stack = $2 AND expires_at > $3
		 ORDER BY COALESCE(last_used_at, created_at) DESC, created_at DESC
		 LIMIT $4`,
		userID, p.stack, now, maxListed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		s := Session{UserID: userID}
		var hash []byte
		var kind string
		var lastUsed *time.Time
		if err := rows.Scan(&hash, &s.ID, &kind, &s.Label, &s.Client, &s.Created, &s.Expires, &lastUsed); err != nil {
			return nil, err
		}
		copy(s.Hash[:], hash)
		s.Kind = Kind(kind)
		if lastUsed != nil {
			s.LastUsed = *lastUsed
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Delete implements Sessions, and tells every process of framy
// (SessionsChannel).
func (p *PGSessions) Delete(ctx context.Context, hash [32]byte) error {
	return p.end(ctx, func(tx pgx.Tx) (int64, error) {
		tag, err := tx.Exec(ctx, `DELETE FROM session WHERE token_hash = $1`, hash[:])
		return tag.RowsAffected(), err
	})
}

// DeleteID implements Sessions for a session of this stack, and tells every
// process of framy (SessionsChannel).
func (p *PGSessions) DeleteID(ctx context.Context, userID int64, id string) ([32]byte, bool, error) {
	var hash [32]byte
	var found bool
	err := p.end(ctx, func(tx pgx.Tx) (int64, error) {
		var raw []byte
		err := tx.QueryRow(ctx, putOut(`user_id = $1 AND public_id = $2::uuid AND stack = $3`)+` SELECT token_hash FROM gone`,
			userID, id, p.stack).Scan(&raw)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return 0, nil
		case err != nil:
			return 0, err
		}
		copy(hash[:], raw)
		found = true
		return 1, nil
	})
	if err != nil {
		return [32]byte{}, false, err
	}
	return hash, found, nil
}

// DeleteUser implements Sessions, and tells every process of framy
// (SessionsChannel).
func (p *PGSessions) DeleteUser(ctx context.Context, userID int64) (int64, error) {
	var n int64
	err := p.end(ctx, func(tx pgx.Tx) (int64, error) {
		if err := signingOut(ctx, tx); err != nil {
			return 0, err
		}
		// An approval nobody has collected would otherwise give a token
		// after the person signed out everywhere.
		if _, err := tx.Exec(ctx, `DELETE FROM device_login WHERE user_id = $1`, userID); err != nil {
			return 0, err
		}
		err := tx.QueryRow(ctx, putOut(`user_id = $1`)+` SELECT count(*) FROM gone`, userID).Scan(&n)
		return n, err
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// putOut ends the sessions that fit where, which are `gone` for the statement
// that follows, and writes down those of the site for PutOut, for as long as
// their browsers keep the cookie.
func putOut(where string) string {
	return `WITH gone AS (DELETE FROM session WHERE ` + where + ` RETURNING token_hash, kind, expires_at),
		kept AS (INSERT INTO session_put_out (token_hash, until)
		  SELECT token_hash, expires_at FROM gone WHERE kind = 'site' ON CONFLICT DO NOTHING)`
}

// PutOut implements Sessions.
func (p *PGSessions) PutOut(ctx context.Context, hash [32]byte) (bool, error) {
	var out bool
	err := p.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM session_put_out WHERE token_hash = $1)`, hash[:]).Scan(&out)
	return out, err
}

// end runs a delete of sessions and, when it ended any, notifies
// SessionsChannel as it commits.
func (p *PGSessions) end(ctx context.Context, del func(pgx.Tx) (int64, error)) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		n, err := del(tx)
		if err != nil {
			return err
		}
		if n > 0 {
			_, err = tx.Exec(ctx, `SELECT pg_notify($1, '')`, SessionsChannel)
		}
		return err
	})
}

// DeleteExpired implements Sessions.
func (p *PGSessions) DeleteExpired(ctx context.Context, before time.Time) (int64, error) {
	tag, err := p.pool.Exec(ctx, `DELETE FROM session WHERE expires_at < $1`, before)
	if err != nil {
		return 0, err
	}
	devices, err := p.pool.Exec(ctx, `DELETE FROM device_login WHERE expires_at < $1`, before)
	if err != nil {
		return tag.RowsAffected(), err
	}
	for q, at := range map[string]time.Time{
		`DELETE FROM asterfield_event WHERE seen_at < $1`: before.Add(-eventLife),
		`DELETE FROM asterfield_out WHERE at < $1`:        before,
		`DELETE FROM asterfield_out_person WHERE at < $1`: before,
		`DELETE FROM session_put_out WHERE until < $1`:    before,
	} {
		if _, err := p.pool.Exec(ctx, q, at); err != nil {
			return tag.RowsAffected() + devices.RowsAffected(), err
		}
	}
	return tag.RowsAffected() + devices.RowsAffected(), nil
}

// StartDevice implements Sessions. The delete of the expired rows goes by
// device_login_by_expiry.
func (p *PGSessions) StartDevice(ctx context.Context, d DeviceLogin) error {
	if _, err := p.pool.Exec(ctx, `DELETE FROM device_login WHERE stack = $1 AND expires_at <= $2`, p.stack, d.Created); err != nil {
		return err
	}
	_, err := p.pool.Exec(ctx,
		`INSERT INTO device_login (device_hash, user_hash, stack, client, label, country, created_at, expires_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		d.DeviceHash[:], d.UserHash[:], p.stack, d.Client, d.Label, d.Country, d.Created, d.Expires)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" && pe.ConstraintName == "device_login_user_hash_key" {
		return ErrUserCodeTaken
	}
	return err
}

// deviceColumns are what FindDevice and PollDevice read, in scanDevice's
// order.
const deviceColumns = `device_hash, user_hash, client, label, country, created_at, expires_at, state, COALESCE(user_id, 0)`

func scanDevice(row pgx.Row) (DeviceLogin, error) {
	var d DeviceLogin
	var device, user []byte
	var state string
	err := row.Scan(&device, &user, &d.Client, &d.Label, &d.Country, &d.Created, &d.Expires, &state, &d.UserID)
	copy(d.DeviceHash[:], device)
	copy(d.UserHash[:], user)
	d.State = DeviceState(state)
	return d, err
}

// FindDevice implements Sessions.
func (p *PGSessions) FindDevice(ctx context.Context, userHash [32]byte, now time.Time) (DeviceLogin, bool, error) {
	d, err := scanDevice(p.pool.QueryRow(ctx,
		`SELECT `+deviceColumns+` FROM device_login WHERE user_hash = $1 AND stack = $2 AND expires_at > $3`,
		userHash[:], p.stack, now))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return DeviceLogin{}, false, nil
	case err != nil:
		return DeviceLogin{}, false, err
	}
	return d, true, nil
}

// AnswerDevice implements Sessions.
func (p *PGSessions) AnswerDevice(ctx context.Context, userHash [32]byte, by Session, approve bool, now time.Time) (bool, error) {
	state := DeviceDenied
	if approve {
		state = DeviceApproved
	}
	var answered bool
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if err := signingIn(ctx, tx); err != nil {
			return err
		}
		// Read here and not taken from by: a merge may have changed the
		// account, and the session may have ended since it was looked up.
		var began time.Time
		var sub, sid string
		err := tx.QueryRow(ctx,
			`SELECT COALESCE(s.began_at, s.created_at), COALESCE(l.sub::text, ''), COALESCE(l.sid, '')
			 FROM session s LEFT JOIN asterfield_session l USING (token_hash)
			 WHERE token_hash = $1 FOR SHARE OF s`, by.Hash[:]).Scan(&began, &sub, &sid)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx,
			`UPDATE device_login SET state = $3, user_id = $4, answered_at = $5, began_at = $6
			 WHERE user_hash = $1 AND stack = $2 AND state = 'pending' AND expires_at > $5`,
			userHash[:], p.stack, string(state), by.UserID, now, began)
		if answered = tag.RowsAffected() == 1; err != nil || !answered || !approve || sub == "" {
			return err
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO asterfield_device (device_hash, sub, sid)
			 SELECT device_hash, $2::uuid, $3 FROM device_login WHERE user_hash = $1`, userHash[:], sub, sid)
		return err
	})
	return answered && err == nil, err
}

// PollDevice implements Sessions. The row is locked for the transaction, so
// two polls at once of one approved sign-in make one session between them.
// A poll of one still pending writes nothing: how often a CLI may poll is
// web.ClassDevicePoll's, in memory.
func (p *PGSessions) PollDevice(ctx context.Context, deviceHash [32]byte, now time.Time, s Session) (Poll, error) {
	var out Poll
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if err := signingIn(ctx, tx); err != nil {
			return err
		}
		d, err := scanDevice(tx.QueryRow(ctx,
			`SELECT `+deviceColumns+` FROM device_login
			 WHERE device_hash = $1 AND stack = $2 AND expires_at > $3 FOR UPDATE`,
			deviceHash[:], p.stack, now))
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return nil
		case err != nil:
			return err
		}
		out = Poll{State: d.State, UserID: d.UserID}
		switch d.State {
		case DevicePending:
			return nil
		case DeviceApproved:
			s.UserID, s.Kind, s.Label, s.Client = d.UserID, KindCLI, d.Label, d.Client
			// A statement of its own, after the row's lock: the one above
			// may have waited for the approval, and would not see what was
			// written with it.
			err := tx.QueryRow(ctx,
				`SELECT COALESCE(began_at, answered_at, created_at), COALESCE(sub::text, ''), COALESCE(sid, '')
				 FROM device_login LEFT JOIN asterfield_device USING (device_hash) WHERE device_hash = $1`,
				deviceHash[:]).Scan(&s.Began, &s.Sub, &s.SID)
			if err != nil {
				return err
			}
			if err := p.insert(ctx, tx, s); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `DELETE FROM device_login WHERE device_hash = $1`, deviceHash[:])
		return err
	})
	if err != nil {
		return Poll{}, err
	}
	return out, nil
}
