// SPDX-License-Identifier: Apache-2.0
package chat

import (
	"context"
	"strings"

	"github.com/asterfield-dev/tg"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/db"
)

// Image / Video on a preview (docs/design.md, `/img` and `/edit` in a
// group, step 4). A run from a prompt and at most one photo turns into a
// video of them, the photo its start frame, and back into an image: on the
// person's default model of the kind where a key of theirs runs it, else on
// framy's pick among the models their keys run (own.go). The files stay:
// the draft is revised in place, and the card is drawn again.

// toVideo turns an image run into a video from its prompt and its photo.
func (f *Flow) toVideo(ctx context.Context, cq *tg.CallbackQuery, run db.ChatRun, on place) error {
	answer := func(text string) error { return f.cfg.Telegram.AnswerCallbackQuery(ctx, cq.ID, text) }
	if run.Stage != db.StagePreview {
		return answer("")
	}
	if run.Taken > maxStartFrames {
		// An album is not one start frame; its preview has no such button.
		return answer("")
	}
	return f.reviseOwn(ctx, cq, run, on, catalog.Video)
}

// toImage turns a video from a prompt back into an image. An edit of a clip
// stays one.
func (f *Flow) toImage(ctx context.Context, cq *tg.CallbackQuery, run db.ChatRun, on place) error {
	answer := func(text string) error { return f.cfg.Telegram.AnswerCallbackQuery(ctx, cq.ID, text) }
	if run.Stage != db.StagePreview || run.ClipFileID != "" {
		return answer("")
	}
	inputs, err := f.cfg.Files.JobInputs(ctx, run.JobID)
	if err != nil {
		_ = answer("")
		return err
	}
	for _, a := range inputs {
		if strings.HasPrefix(a.ContentType, "video/") {
			return answer("")
		}
	}
	return f.reviseOwn(ctx, cq, run, on, catalog.Image)
}

// reviseOwn turns the run into kind: on the person's default model of that
// kind where a key of theirs runs it, else on framy's pick among the models
// their keys run. With neither, the press is told a key is needed.
func (f *Flow) reviseOwn(ctx context.Context, cq *tg.CallbackQuery, run db.ChatRun, on place, kind catalog.Kind) error {
	e, ok, err := f.ownFor(ctx, run, kind)
	if err != nil {
		_ = f.cfg.Telegram.AnswerCallbackQuery(ctx, cq.ID, "")
		return err
	}
	if !ok {
		return f.cfg.Telegram.AnswerCallbackQueryAlert(ctx, cq.ID, t(run.Lang, "panel.key_needed"))
	}
	return f.revise(ctx, cq, run, on, e.model, e.offer, e.settings, viewMain)
}
