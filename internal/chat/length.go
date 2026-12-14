// SPDX-License-Identifier: Apache-2.0
package chat

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/asterfield-dev/tg"

	"github.com/asterfield-dev/framy/internal/db"
	"github.com/asterfield-dev/framy/internal/fx"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/media"
	"github.com/asterfield-dev/framy/internal/price"
)

// The other length of a clip (docs/design.md, `/edit`). An edit takes as
// much of the clip as its model takes. A preview made while framy had its
// free video (until 10 December 2026) may have kept less, the free 5 s; it
// offers the length the model takes. Only the part a run takes is kept, so
// the clip is read from Telegram again and kept at the other length, the
// draft takes it in place of the one it had, and the card is drawn again.
// The free 5 s (actFreeClip) are gone: an old button of them is told so.

// clipChoice is the other length of the clip a preview offers.
type clipChoice struct {
	// action is actKeyClip.
	action string
	// seconds is how much of the clip the run takes; whole, all of it.
	seconds float64
	whole   bool
}

// otherLength is the other length of the clip the preview offers, if
// there is one: the length the model takes, while the run takes less of the
// clip than that.
func (d draft) otherLength() (clipChoice, bool) {
	if !d.clip {
		return clipChoice{}, false
	}
	keyMax := 0.0
	if s := d.model.Traits.SourceVideo; s != nil {
		keyMax = float64(s.MaxSeconds)
	}
	onKey := clipChoice{action: actKeyClip, seconds: keyMax}
	if d.clipSeconds <= keyMax+clipSlack {
		onKey = clipChoice{action: actKeyClip, seconds: d.clipSeconds, whole: true}
	}
	if keyMax > 0 && d.keptSeconds < onKey.seconds-clipSlack {
		return onKey, true
	}
	return clipChoice{}, false
}

// label is the choice's button. Its words say it runs on the person's key.
func (c clipChoice) label(lang string) string {
	n := wholeSeconds(c.seconds)
	if c.whole {
		return t(lang, "edit.key_whole", "n", n)
	}
	return t(lang, "edit.key_first", "n", n)
}

// cut is the part of the clip the choice keeps: nil for the whole clip.
func (c clipChoice) cut() *media.Cut {
	if c.whole {
		return nil
	}
	return &media.Cut{Seconds: c.seconds}
}

// otherLength takes the length of the run's clip that the preview offers.
// The press is answered at once, with a word that the clip is being taken,
// since reading and keeping it can take seconds; whatever goes wrong after
// that leaves the draft as the card shows it.
func (f *Flow) otherLength(ctx context.Context, cq *tg.CallbackQuery, run db.ChatRun, on place, action string) error {
	answer := func(text string) error { return f.cfg.Telegram.AnswerCallbackQuery(ctx, cq.ID, text) }
	if run.Stage != db.StagePreview || run.ClipFileID == "" {
		return answer("")
	}
	s, err := f.stateOf(ctx, run)
	if err != nil {
		_ = answer("")
		return err
	}
	c, ok := s.otherLength()
	if !ok || c.action != action {
		// The card changed since the button was drawn.
		return answer("")
	}
	_ = answer(t(run.Lang, "edit.taking", "n", wholeSeconds(c.seconds)))
	if err := f.cfg.Telegram.SendChatAction(ctx, run.ChatID, run.ThreadID, chatAction(true)); err != nil {
		f.log.Debug("chat action not sent", "chat", run.ChatID, "error", err)
	}
	dir, done, err := f.cfg.Work.Dir("chat")
	if err != nil {
		return err
	}
	defer done()
	src := filepath.Join(dir, media.In)
	if err := f.download(ctx, run.ClipFileID, run.ClipBytes, f.cfg.MaxVideo, src); err != nil {
		return fmt.Errorf("read the clip again: %w", err)
	}
	a, err := f.cfg.Files.KeepVideo(ctx, run.UserID, src, c.cut())
	if err != nil {
		return err
	}
	if limits := s.model.Traits.SourceVideo; limits != nil && limits.MaxMiB > 0 && a.Bytes > int64(limits.MaxMiB)<<20 {
		return fmt.Errorf("%g s of the clip: %w", c.seconds, &tooBigError{int64(limits.MaxMiB) << 20})
	}
	est := price.Of(s.model, s.offer, priceRequest(run.Prompt, s.settings, nil, &price.Video{Seconds: a.Seconds, Width: a.Width, Height: a.Height, FPS: a.FPS}))
	n := jobs.New{
		UserID: run.UserID, Offer: s.offer, Prompt: run.Prompt, Settings: s.settings,
		Estimate: &est, Inputs: []int64{a.ID},
	}
	if q := s.quote; q.Code != fx.USD {
		n.FX = &q
	}
	err = f.cfg.Queue.Revise(ctx, run.JobID, n)
	switch {
	case errors.Is(err, jobs.ErrNotDraft):
		f.close(ctx, run, db.StagePreview)
		return nil
	case err != nil:
		return err
	}
	if err := f.drawLength(ctx, cq.ID, run.JobID, on, c, dir); err != nil {
		// The card shows the length the run had, and so does the draft.
		f.putBack(ctx, run, on, viewMain, s.inputs, true, err)
		return err
	}
	return nil
}

// drawLength draws the card of a run that has just taken the length c of
// its clip, kept in dir. The press was answered with a word already;
// Telegram may still take it for the requester's own preview.
func (f *Flow) drawLength(ctx context.Context, press string, jobID int64, on place, c clipChoice, dir string) error {
	note := ""
	if c.cut() != nil {
		note = noteClipCut
	}
	if err := f.cfg.Store.SetChatRunNote(ctx, jobID, note); err != nil {
		return err
	}
	fresh, err := f.cfg.Store.ChatRun(ctx, jobID)
	if err != nil {
		return err
	}
	s, err := f.stateOf(ctx, fresh)
	if err != nil {
		return err
	}
	// The part kept starts where the clip does, so its first frame is the
	// clip's.
	poster, err := f.cfg.Clips.Poster(ctx, dir)
	if err != nil {
		return err
	}
	return f.drawCard(ctx, fresh, press, on, viewMain, s, dir, []string{poster})
}
