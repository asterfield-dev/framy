// SPDX-License-Identifier: Apache-2.0
package jobs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/asterfield-dev/framy/internal/catalog"
)

// Voice cloning (docs/design.md, Voice). A voice run may speak with a voice
// that is not one of the model's own: one cloned from the sounds among its
// files, or one the person keeps at the provider (framy.voice). Either needs
// the person's word that the voice is theirs or that they may use it, which
// the job keeps in job_voice. The queue makes no such job without it, and the
// worker sends none without it, whichever surface made the job.

// Consent is a person's word that the voice a run speaks with, or a voice
// they keep, is theirs or that they have permission to use it: who gave it,
// when, and which wording they confirmed (voices.ConsentVersion).
type Consent struct {
	By      int64
	At      time.Time
	Version string
}

// Voice is a voice the person keeps at the provider that a run speaks with.
type Voice struct {
	// ID is framy's id of the voice (framy.voice).
	ID int64
	// ProviderVoiceID is the provider's: Gemini's voice_..., or the eight
	// letters and digits of a SpaceXSI custom voice. It is not secret, and
	// it is useful only with the key of the account that made it.
	ProviderVoiceID string
}

var (
	// ErrNoConsent: a voice run that speaks with a clip or a voice of the
	// person's came without their word that the voice is theirs or that
	// they may use it.
	ErrNoConsent = errors.New("the person has not confirmed that the voice is theirs or that they may use it")
	// ErrNoVoice: the voice a new job names is not one the person keeps at
	// the offer's provider, or it has expired.
	ErrNoVoice = errors.New("no such voice of the person's at this provider")
	// ErrNotLibraryVoice: a voice run names a voice of the maker's library
	// that is not one framy offers (LibraryVoices): someone's own voice,
	// which only cloning, with the person's word, may speak with.
	ErrNotLibraryVoice = errors.New("the voice is not one of the public library voices framy offers for this model; to speak with someone's own voice, clone it from a clip with their consent")
)

// LibraryVoices reports whether a voice model's voice is an id of its
// maker's library rather than one of a list the catalog holds: Fish's, whose
// library holds Fish's own voices and the clones its users made of anyone.
// framy offers the public voices the samples sync keeps (voice_sample, owner,
// 2 December 2026), and a run may name no other, so a voice someone cloned
// at Fish never goes without the person's word (the queue, and the adapter
// again).
func LibraryVoices(model string) bool {
	return strings.HasPrefix(model, "fish-audio/")
}

// IsLibraryVoice reports whether framy offers voice on model: a row of
// voice_sample.
func IsLibraryVoice(ctx context.Context, db querier, model, voice string) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM voice_sample WHERE model = $1 AND voice = $2)`, model, voice).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("read the library voices of %s: %w", model, err)
	}
	return ok, nil
}

// checkLibraryVoice refuses a new voice job whose voice is a library id
// framy does not offer (ErrNotLibraryVoice).
func checkLibraryVoice(ctx context.Context, tx pgx.Tx, n New) error {
	v, set := n.Settings["voice"]
	if !set || v == nil || !LibraryVoices(n.Offer.ModelID) {
		return nil
	}
	s, ok := v.(string)
	if !ok {
		return ErrNotLibraryVoice
	}
	known, err := IsLibraryVoice(ctx, tx, n.Offer.ModelID, s)
	switch {
	case err != nil:
		return err
	case !known:
		return ErrNotLibraryVoice
	}
	return nil
}

// Clones reports whether a voice run's files hold a sound or a video: the
// voice the run clones. A video counts as well as a sound, because a dubbing
// clones the speakers' voices from its soundtrack as it does from a sound.
func Clones(inputs []Input) bool {
	return slices.ContainsFunc(inputs, func(in Input) bool {
		return strings.HasPrefix(in.ContentType, "audio/") || strings.HasPrefix(in.ContentType, "video/")
	})
}

// CheckVoice refuses a voice run that speaks with a clip or a stored voice
// without the person's word for it, and one whose stored voice was deleted
// before it ran. It is asked by the worker before any adapter is, and by
// each adapter that sends a clip or a voice, so no surface can make the
// queue send one. Nothing is paid by then.
func CheckVoice(j Job) error {
	if j.Kind != catalog.Speech {
		if j.Voice != nil {
			return &Error{Class: Invalid, Err: errors.New("only a voice run speaks with a voice of the person's")}
		}
		return nil
	}
	clones := Clones(j.Inputs)
	switch {
	case (clones || j.Voice != nil) && (j.Consent == nil || j.Consent.Version == "" || j.Consent.By == 0):
		return &Error{Class: Invalid, Err: ErrNoConsent}
	case j.Consent != nil && j.Voice == nil && !clones:
		return &Error{Class: Storage, Err: errors.New("the voice the run was to speak with was deleted before it ran")}
	}
	return nil
}

// insertVoice keeps the voice of a new voice job and the person's word for
// it, in the transaction that makes the job: a stored voice of theirs at the
// offer's provider, or the sounds among its files. A job that speaks with
// either and has no word is ErrNoConsent, a voice that is not theirs, not at
// that provider or past its day ErrNoVoice, and the whole job is not made.
func insertVoice(ctx context.Context, tx pgx.Tx, id int64, n New) error {
	if n.Offer.Kind != catalog.Speech {
		if n.Voice != 0 {
			return ErrNoVoice
		}
		return nil
	}
	if err := checkLibraryVoice(ctx, tx, n); err != nil {
		return err
	}
	var clones bool
	if len(n.Inputs) > 0 {
		err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM job_input i JOIN asset a ON a.id = i.asset_id
			               WHERE i.job_id = $1 AND (a.content_type LIKE 'audio/%' OR a.content_type LIKE 'video/%'))`, id).Scan(&clones)
		if err != nil {
			return fmt.Errorf("read the sounds of job %d: %w", id, err)
		}
	}
	if n.Voice == 0 && !clones {
		return nil
	}
	c := n.Consent
	if c == nil || c.Version == "" || c.By != n.UserID {
		return ErrNoConsent
	}
	if n.Voice == 0 {
		_, err := tx.Exec(ctx, `
			INSERT INTO job_voice (job_id, consent_by, consent_at, consent_version) VALUES ($1, $2, $3, $4)`,
			id, c.By, c.At, c.Version)
		if err != nil {
			return fmt.Errorf("keep the consent of job %d: %w", id, err)
		}
		return nil
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO job_voice (job_id, voice_id, consent_by, consent_at, consent_version)
		SELECT $1, v.id, $3, $4, $5 FROM voice v
		WHERE v.id = $2 AND v.user_id = $3 AND v.provider = $6 AND (v.expires_at IS NULL OR v.expires_at > now())`,
		id, n.Voice, c.By, c.At, c.Version, n.Offer.Provider)
	var pg *pgconn.PgError
	switch {
	case errors.As(err, &pg) && pg.Code == "23503":
		// The voice was being deleted (voices: the row is locked while the
		// provider deletes it), and is gone now.
		return ErrNoVoice
	case err != nil:
		return fmt.Errorf("keep the voice of job %d: %w", id, err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNoVoice
	}
	return nil
}

// touchVoice moves a stored voice's day on after a run that spoke with it
// went well: the provider keeps a voice for a time after its last use
// (Gemini a year), so its expires_at keeps the same distance from
// last_used_at. A voice with no day (SpaceXSI's) keeps none. Only a run that
// made its sound counts: one that failed may not have reached the voice.
func touchVoice(ctx context.Context, tx pgx.Tx, jobID int64) error {
	_, err := tx.Exec(ctx, `
		UPDATE voice SET expires_at = expires_at + (now() - COALESCE(last_used_at, created_at)), last_used_at = now()
		WHERE id = (SELECT voice_id FROM job_voice WHERE job_id = $1)`, jobID)
	return err
}
