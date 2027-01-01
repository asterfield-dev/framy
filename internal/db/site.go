// SPDX-License-Identifier: Apache-2.0
package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// States of a result sent from the site (migrations/020_site_delivery.sql).
const (
	DeliverySending = "sending"
	DeliverySent    = "sent"
	DeliveryClosed  = "closed"
	DeliveryFailed  = "failed"
	// DeliveryOff: the person turned the DM off in the settings
	// (migrations/025_settings.sql).
	DeliveryOff = "off"
)

// SiteResult is a job made on the site whose result the person's DM has not
// been sent. Model is the model's name, as ChatRun has it. Deliver is the
// person's setting: false when they turned the DM off. Batch is the press of
// the site that made the job (POST /api/batches), "" for a job made alone,
// and Frames are the frames of the press its results are, in their order.
type SiteResult struct {
	JobID   int64
	UserID  int64
	Prompt  string
	Kind    string
	Model   string
	Deliver bool
	Batch   string
	Frames  []int32
}

// SiteResults are the jobs this stack's site made that ended done after
// since and that no sender has taken, oldest first, at most limit of them,
// and the runs of the agent API that asked for the DM (surface cli,
// deliver). A deleted job is left out, and so is a voice: the bot and the
// chats send none.
//
// The jobs of one press come together, after its last job ended, and next
// to each other: a press is held back while one of its jobs has not ended,
// and since is measured from its last end, so a slow video does not leave
// the others behind. Every done job of a press that ended after since
// comes, however long before since it ended itself: the jobs of a press run
// two at a time and wait for a stopped stack, so a press can last longer
// than any one run.
func (s *Store) SiteResults(ctx context.Context, since time.Time, limit int) ([]SiteResult, error) {
	rows, err := s.pool.Query(ctx, `
		WITH press AS (
			SELECT b.user_id, b.batch, max(b.finished_at) AS last_end FROM job b
			WHERE (b.surface = 'site' OR (b.surface = 'cli' AND b.deliver)) AND b.kind <> 'speech' AND b.batch IS NOT NULL AND b.stack = $3 AND b.finished_at > $1
			GROUP BY b.user_id, b.batch
		), ended AS (
			SELECT j.id, j.finished_at AS at FROM job j
			WHERE (j.surface = 'site' OR (j.surface = 'cli' AND j.deliver)) AND j.kind <> 'speech' AND j.status = 'done' AND j.deleted_at IS NULL AND j.stack = $3
			  AND j.batch IS NULL AND j.finished_at > $1
			UNION ALL
			SELECT j.id, p.last_end FROM press p
			JOIN job j ON j.user_id = p.user_id AND j.batch = p.batch
			WHERE (j.surface = 'site' OR (j.surface = 'cli' AND j.deliver)) AND j.kind <> 'speech' AND j.status = 'done' AND j.deleted_at IS NULL AND j.stack = $3
		)
		SELECT j.id, j.user_id, j.prompt, j.kind, COALESCE(m.name, o.name, j.model_id), COALESCE(p.deliver_to_telegram, true),
		       COALESCE(j.batch, ''), j.batch_frames
		FROM ended e
		JOIN job j ON j.id = e.id
		LEFT JOIN catalog_offer o ON o.id = j.offer_id
		LEFT JOIN catalog_model m ON m.id = j.model_id
		LEFT JOIN profile p ON p.user_id = j.user_id
		WHERE NOT EXISTS (SELECT 1 FROM site_delivery d WHERE d.job_id = j.id)
		  AND NOT EXISTS (
			SELECT 1 FROM job b
			WHERE j.batch IS NOT NULL AND b.user_id = j.user_id AND b.batch = j.batch AND b.deleted_at IS NULL
			  AND b.status NOT IN ('done', 'failed', 'cancelled', 'expired'))
		ORDER BY e.at, COALESCE(j.batch, ''), j.id
		LIMIT $2`, since, limit, s.stack)
	if err != nil {
		return nil, fmt.Errorf("site results: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (SiteResult, error) {
		var r SiteResult
		err := row.Scan(&r.JobID, &r.UserID, &r.Prompt, &r.Kind, &r.Model, &r.Deliver, &r.Batch, &r.Frames)
		return r, err
	})
	if err != nil {
		return nil, fmt.Errorf("site results: %w", err)
	}
	return out, nil
}

// ClaimSiteResult marks the job's result as being sent and tells whether this
// call did: one sender ever gets it.
func (s *Store) ClaimSiteResult(ctx context.Context, jobID int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO site_delivery (job_id, state) VALUES ($1, 'sending') ON CONFLICT (job_id) DO NOTHING`, jobID)
	if err != nil {
		return false, fmt.Errorf("claim the site result of job %d: %w", jobID, err)
	}
	return tag.RowsAffected() == 1, nil
}

// ReleaseSiteResult gives back the claim on a result nothing of which went
// out, so a later round tries again.
func (s *Store) ReleaseSiteResult(ctx context.Context, jobID int64) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM site_delivery WHERE job_id = $1 AND state = 'sending'`, jobID); err != nil {
		return fmt.Errorf("release the site result of job %d: %w", jobID, err)
	}
	return nil
}

// EndSiteResult records that the claimed result will not be sent: state is
// DeliveryClosed, DeliveryFailed or DeliveryOff. DeliveryClosed also says it
// of the person (CloseDM).
func (s *Store) EndSiteResult(ctx context.Context, jobID int64, state string) error {
	if state != DeliveryClosed && state != DeliveryFailed && state != DeliveryOff {
		return fmt.Errorf("end the site result of job %d: %q is not an end", jobID, state)
	}
	_, err := s.pool.Exec(ctx, `
		WITH ended AS (
			UPDATE site_delivery SET state = $2, updated_at = now() WHERE job_id = $1 AND state = 'sending' RETURNING job_id
		)
		INSERT INTO dm_closed (user_id, stack)
		SELECT j.user_id, $3 FROM ended e JOIN job j ON j.id = e.job_id WHERE $2 = 'closed' AND j.user_id IS NOT NULL
		ON CONFLICT (user_id, stack) DO UPDATE SET closed_at = now()`, jobID, state, s.stack)
	if err != nil {
		return fmt.Errorf("end the site result of job %d: %w", jobID, err)
	}
	return nil
}

// CloseDM records that this stack's bot may not write to the person.
func (s *Store) CloseDM(ctx context.Context, userID int64) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO dm_closed (user_id, stack) VALUES ($1, $2)
		ON CONFLICT (user_id, stack) DO UPDATE SET closed_at = now()`, userID, s.stack)
	if err != nil {
		return fmt.Errorf("close the DM of %d: %w", userID, err)
	}
	return nil
}

// OpenDM records that it may. With again not zero, the results that did not
// come since then because it could not are taken as never tried, so the next
// round of the sender (SiteResults) sends those that are still news.
func (s *Store) OpenDM(ctx context.Context, userID int64, again time.Time) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM dm_closed WHERE user_id = $1 AND stack = $2`, userID, s.stack); err != nil || again.IsZero() {
			return err
		}
		_, err := tx.Exec(ctx, `
			DELETE FROM site_delivery d USING job j
			WHERE j.id = d.job_id AND j.user_id = $1 AND j.stack = $2 AND d.state = 'closed' AND d.updated_at > $3`, userID, s.stack, again)
		return err
	})
	if err != nil {
		return fmt.Errorf("open the DM of %d: %w", userID, err)
	}
	return nil
}

// SentSiteResult records the claimed result as sent to the DM run.ChatID in
// res, and gives the job a chat run that is done there, so Animate and a
// reply to the result work as on any result in a chat. Of run only JobID,
// ChatID and Lang are read.
//
// A job the person deleted while its result went out is recorded as sent,
// so it is not sent again, and keeps neither the message nor a chat run.
// The job's row is held meanwhile: a delete either came first and is seen
// here, or waits and then clears what is written here.
func (s *Store) SentSiteResult(ctx context.Context, run ChatRun, res ChatResult) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// It got through, so the bot may write to the person.
		if _, err := tx.Exec(ctx, `DELETE FROM dm_closed WHERE user_id = $1 AND stack = $2`, run.ChatID, s.stack); err != nil {
			return err
		}
		var deleted bool
		if err := tx.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM job WHERE id = $1 FOR SHARE`, run.JobID).Scan(&deleted); err != nil {
			return err
		}
		if deleted {
			_, err := tx.Exec(ctx, `
				UPDATE site_delivery SET state = 'sent', updated_at = now() WHERE job_id = $1 AND state = 'sending'`, run.JobID)
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE site_delivery SET state = 'sent', message_id = $2, updated_at = now()
			WHERE job_id = $1 AND state = 'sending'`, run.JobID, res.MessageID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO chat_run (job_id, chat_id, command_message_id, lang, stage,
			                      result_message_id, result_file_id, result_file_unique_id, result_file_type, result_asset_id, stack)
			VALUES ($1, $2, 0, $3, 'done', $4, NULLIF($5, ''), NULLIF($6, ''), NULLIF($7, ''), NULLIF($8::bigint, 0), $9)
			ON CONFLICT (job_id) DO NOTHING`,
			run.JobID, run.ChatID, run.Lang, res.MessageID, res.FileID, res.FileUniqueID, res.FileType, res.AssetID, s.stack)
		return err
	})
	if err != nil {
		return fmt.Errorf("record the site result of job %d as sent: %w", run.JobID, err)
	}
	return nil
}
