// SPDX-License-Identifier: Apache-2.0
package chat

import (
	"testing"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/i18n"
	"github.com/asterfield-dev/framy/internal/keys"
	"github.com/asterfield-dev/framy/internal/media"
)

func withKey(h *harness) {
	h.flow.cfg.Keys = fakeKeys{conns: []keys.Connection{{Provider: catalog.OpenRouter, Status: keys.Valid}}}
}

// longClip is /edit on a clip of secs, its preview sent and the calls
// forgotten.
func longClip(t *testing.T, secs float64, setup func(*harness)) *harness {
	t.Helper()
	h := videoHarness(t)
	h.clips.seconds = secs
	if setup != nil {
		setup(h)
	}
	if err := h.command(videoReply("/edit rain"), CommandVideo, "rain"); err != nil {
		t.Fatal(err)
	}
	h.tg.reset()
	return h
}

// cardButtons are the labels and the data of the latest keyboard on the
// preview: as sent, or as last edited.
func cardButtons(t *testing.T, h *harness) (text, data string) {
	t.Helper()
	calls := h.tg.cards()
	if len(calls) == 0 {
		t.Fatal("no card")
	}
	kb := calls[len(calls)-1].markup.InlineKeyboard
	switch len(kb) {
	case 1:
		return "", ""
	case 2:
		if len(kb[1]) == 1 {
			return kb[1][0].Text, kb[1][0].CallbackData
		}
	}
	t.Fatalf("keyboard = %v", labels(calls[len(calls)-1].markup))
	return "", ""
}

// shortKept makes the clip kept for the draft of longClip secs long, as a
// preview of framy's free 5 s left it (until 10 December 2026).
func shortKept(h *harness, secs float64) {
	id := h.store.jobs[1].n.Inputs[0]
	a := h.files.assets[id]
	a.Seconds = secs
	h.files.assets[id] = a
}

// A new edit keeps as much of the clip as the model takes, so its card
// offers no other length.
func TestANewEditHasNoOtherLength(t *testing.T) {
	for _, c := range []struct{ secs, kept float64 }{{4, 4}, {12.4, 12.4}, {40, 15}} {
		h := videoHarness(t)
		h.clips.seconds = c.secs
		if err := h.command(videoReply("/edit rain"), CommandVideo, "rain"); err != nil {
			t.Fatal(err)
		}
		if text, _ := cardButtons(t, h); text != "" {
			t.Errorf("%g s: button %q", c.secs, text)
		}
		if a := h.files.assets[h.store.jobs[1].n.Inputs[0]]; a.Seconds != c.kept {
			t.Errorf("%g s: kept %g s", c.secs, a.Seconds)
		}
	}
}

// A draft whose clip was kept shorter than the model takes, as a preview
// of framy's free 5 s was, takes the rest at a press, on the key.
func TestAClipKeptShortTakesTheRestOnTheKey(t *testing.T) {
	h := longClip(t, 12.4, nil)
	shortKept(h, 5)
	if err := h.press(1, 7, actKeyClip); err != nil {
		t.Fatal(err)
	}
	if len(h.tg.answers) != 1 || h.tg.answers[0] != i18n.T("en", "edit.taking", "n", "12") {
		t.Fatalf("answers = %v", h.tg.answers)
	}
	// The clip is read again and kept whole.
	if got := h.tg.methods("getFile"); len(got) != 1 || got[0].file != "clip" {
		t.Fatalf("getFile = %+v", got)
	}
	if len(h.files.cuts) != 2 || h.files.cuts[1] != nil {
		t.Fatalf("cuts = %v", h.files.cuts)
	}
	job := h.store.jobs[1]
	if len(job.n.Inputs) != 1 || job.n.Inputs[0] != 2 || job.n.Estimate == nil || job.n.Estimate.USD <= 0 {
		t.Fatalf("job = %+v", job.n)
	}
	if len(h.queue.revised) != 1 || h.queue.revised[0].Inputs[0] != 2 {
		t.Fatalf("revised = %+v", h.queue.revised)
	}
	edits := h.tg.methods("editMessageRich")
	if len(edits) != 1 || edits[0].messageID != h.store.runs[1].PreviewMessageID {
		t.Fatalf("edits = %+v", edits)
	}
	p := h.renderer.previews[len(h.renderer.previews)-1]
	if p.Chips[0] != "0:12" || p.Label != i18n.T("en", "card.key", "provider", "OpenRouter") {
		t.Errorf("card = %+v", p)
	}
	if text, _ := cardButtons(t, h); text != "" {
		t.Fatalf("button = %q", text)
	}

	// Past what the model takes, the rest is its first 15 s.
	h = longClip(t, 40, nil)
	shortKept(h, 5)
	if err := h.press(1, 7, actKeyClip); err != nil {
		t.Fatal(err)
	}
	if len(h.files.cuts) != 2 || h.files.cuts[1] == nil || *h.files.cuts[1] != (media.Cut{Seconds: 15}) {
		t.Fatalf("cuts = %v", h.files.cuts)
	}
	if len(h.tg.answers) != 1 || h.tg.answers[0] != i18n.T("en", "edit.taking", "n", "15") {
		t.Fatalf("answers = %v", h.tg.answers)
	}
}

// Old or forged data changes nothing: a length the card does not offer, a
// length on a photo run, and a length after Generate. The free 5 s framy
// had until 10 December 2026 are said to be gone.
func TestALengthTheCardDoesNotOfferChangesNothing(t *testing.T) {
	h := longClip(t, 12.4, nil)
	if err := h.press(1, 7, actKeyClip); err != nil {
		t.Fatal(err)
	}
	if len(h.queue.revised) != 0 || len(h.tg.calls) != 0 || h.tg.answers[0] != "" {
		t.Fatalf("revised %d, calls %+v, answers %v", len(h.queue.revised), h.tg.calls, h.tg.answers)
	}
	h.tg.reset()
	if err := h.press(1, 7, actFreeClip); err != nil {
		t.Fatal(err)
	}
	if len(h.queue.revised) != 0 || len(h.tg.calls) != 0 || h.tg.answers[0] != "alert:"+i18n.T("en", "run.free_gone") {
		t.Fatalf("free: revised %d, calls %+v, answers %v", len(h.queue.revised), h.tg.calls, h.tg.answers)
	}

	img := newHarness(t)
	id := img.preview(t)
	if err := img.press(id, 7, actKeyClip); err != nil {
		t.Fatal(err)
	}
	if len(img.queue.revised) != 0 || len(img.tg.calls) != 0 {
		t.Fatalf("photo run: revised %d, calls %+v", len(img.queue.revised), img.tg.calls)
	}

	shortKept(h, 5)
	if err := h.press(1, 7, actGenerate); err != nil {
		t.Fatal(err)
	}
	h.tg.reset()
	if err := h.press(1, 7, actKeyClip); err != nil {
		t.Fatal(err)
	}
	if len(h.queue.revised) != 0 || len(h.files.cuts) != 1 {
		t.Fatalf("after Generate: revised %d, cuts %d", len(h.queue.revised), len(h.files.cuts))
	}
}

// A card not drawn after the other length puts the draft back on the clip
// and the note the card still shows.
func TestALengthNotDrawnPutsTheClipBack(t *testing.T) {
	h := longClip(t, 12.4, nil)
	shortKept(h, 5)
	before, note := h.store.jobs[1].n, h.store.runs[1].Note
	h.tg.fail["editMessageRich"] = errBoom
	if err := h.press(1, 7, actKeyClip); err == nil {
		t.Fatal("no error")
	}
	after := h.store.jobs[1].n
	if len(after.Inputs) != 1 || after.Inputs[0] != before.Inputs[0] || after.Offer.ID != before.Offer.ID {
		t.Fatalf("draft = %+v, was %+v", after, before)
	}
	if got := h.store.runs[1].Note; got != note {
		t.Fatalf("note = %q, was %q", got, note)
	}
}
