// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/config"
)

// The inspect gate (docs/agents.md, Inspect before a run): an agent must
// have read every field of a model before it runs it, so the CLI refuses a
// run on a model whose current card it has not printed whole on this
// machine, and gives the card with the refusal.
//
// A card is recorded as seen (config.SeenCard, one file per server and
// model) only when the command's output carried it whole and was written:
// Exec.finish records the cards Output.ok reports, which are the cards in
// the data for JSON and the cards writeCardText wrote for text. The refusal
// follows the same rule in two steps: RequireInspected writes its card's
// record aside before the refusal is written, so that a machine where
// nothing can be recorded ends in a plain error instead of one refusal
// after another, and Exec.finish puts it in place only when stdout took
// the refusal (Failure.written); otherwise it is dropped. Nothing else
// records a card, so no command can mark a card it did not show.
//
// Records are kept by the card's full id. A short id is resolved by the
// card itself (GET models/{id} answers the full id) before any record is
// read for it, so a short id the overlay moves to another model never
// answers for the old one.
//
// For the run commands (framy image, framy video, again, vary):
//
//   - Quote first, as a run must (the payer and the price it sends as
//     shown come from the plan), then call
//     x.RequireInspected(ctx, plan.Model, plan.CardVersion) before
//     POST runs, and before uploading anything. On nil, run. On an error,
//     return it from the runner exactly as it came, unwrapped: it is the
//     inspect_first refusal (exit 8) with the whole card in CLIError.Card
//     and as the text a person sees, and its card is recorded once the
//     refusal is written, so the same command run again passes. Read the
//     prompt before anything that can fail, so that the hint (the same
//     command) carries a prompt read from stdin inline (replayArgs).
//     Never start a run when it fails, whatever the error.
//   - A dry run does not refuse. Call x.DryRunCard(ctx, plan.Model,
//     plan.CardVersion) and put the card it gives (nil when the current
//     card was printed before) in agentapi.DryRun.Card, and return that
//     DryRun as the command's data. A type of its own must implement
//     cardCarrier for JSON and print the card with writeCardText in its
//     writeText; the card is recorded once the output is written.
//
// A version from the model list (agentapi.ModelSummary.CardVersion) works
// as well as a plan's; an empty version never passes, and makes the gate
// ask the card for the current one. Forgetting to show a card the gate gave
// only costs one more refusal later; skipping RequireInspected is the only
// way to run a model unseen, so every command that starts a run calls it.

// cardCarrier is data whose JSON carries cards whole: framy model's card,
// a dry run of #72's own type. Text never counts by this: there a card
// counts when writeCardText wrote it.
type cardCarrier interface {
	printedCards() []*agentapi.Card
}

// cardsIn are the cards the JSON of data carries whole.
func cardsIn(data any) []*agentapi.Card {
	var cards []*agentapi.Card
	switch d := data.(type) {
	case cardCarrier:
		cards = d.printedCards()
	case agentapi.Card:
		cards = []*agentapi.Card{&d}
	case *agentapi.Card:
		cards = []*agentapi.Card{d}
	case agentapi.DryRun:
		cards = []*agentapi.Card{d.Card}
	case *agentapi.DryRun:
		if d != nil {
			cards = []*agentapi.Card{d.Card}
		}
	}
	out := cards[:0]
	for _, c := range cards {
		if c != nil && c.ID != "" {
			out = append(out, c)
		}
	}
	return out
}

// Inspected says the card of model (a full id) at version was printed
// whole on this machine for this server. An empty version is never
// inspected: the gate cannot tell which card it is.
func (x *Exec) Inspected(model, version string) bool {
	return x.seenRecords().has(model, version)
}

// RequireInspected is the gate before a run: nil when the card of model at
// version (empty for unknown) was printed on this machine; otherwise the
// inspect_first refusal with the current card, which is recorded as seen
// once the refusal is written.
// See the comment at the top of this file before calling it.
func (x *Exec) RequireInspected(ctx context.Context, model, version string) error {
	seen := x.seenRecords()
	if seen.has(model, version) {
		return nil
	}
	card, err := x.fetchCard(ctx, model)
	if err != nil {
		return err
	}
	// The plan's version may be older than the card now: the card the
	// agent read is what counts.
	prev, had := seen.lookup(card.ID)
	if had && prev.CardVersion == card.CardVersion {
		return nil
	}
	// The record is written aside now, which tells whether it can be
	// written at all, and put in place once the refusal reached stdout:
	// a refusal the agent never got shows the card again next time.
	staged, err := x.stageCards(card)
	if err != nil {
		return x.unrecorded(card, err)
	}
	msg := fmt.Sprintf("framy has not shown the card of %s on this machine; read every field of it below, then run the same command again", card.ID)
	if had {
		msg = fmt.Sprintf("the card of %s changed since framy showed it on %s; read it again below, then run the same command again", card.ID, utc(prev.SeenAt))
	}
	f := fail(agentapi.ErrInspectFirst, "%s", msg).hint(x.commandLine())
	f.Card = card
	f.text = cardOut(*card)
	f.written = func(ok bool) {
		if !ok {
			discard(staged)
			return
		}
		if err := commit(staged); err != nil {
			x.tellUnrecorded([]*agentapi.Card{card}, err)
		}
	}
	return f
}

// DryRunCard is the card a dry run prints with its plan: the current card
// of model when the card at version (empty for unknown) was not printed on
// this machine, else nil. It records nothing itself: the card is recorded
// when the dry run's output carrying it is written (Exec.finish).
func (x *Exec) DryRunCard(ctx context.Context, model, version string) (*agentapi.Card, error) {
	seen := x.seenRecords()
	if seen.has(model, version) {
		return nil, nil
	}
	card, err := x.fetchCard(ctx, model)
	if err != nil {
		return nil, err
	}
	if prev, ok := seen.lookup(card.ID); ok && prev.CardVersion == card.CardVersion {
		return nil, nil
	}
	return card, nil
}

// unrecorded is the refusal when the card cannot be recorded in the cache
// folder nor in the fallback folder: the card is given all the same, but as
// local_error, since refusing with inspect_first again and again would send
// the agent round in a loop.
func (x *Exec) unrecorded(card *agentapi.Card, err error) *Failure {
	fix := "make the cache folder writable"
	if p, perr := x.Paths(); perr == nil {
		fix = "make " + p.Cache + " writable"
	}
	if x.Env.GOOS != "windows" {
		fix += ", or set XDG_CACHE_HOME to a folder framy can write"
	}
	f := fail(agentapi.ErrLocal, "the card of %s is below, but framy cannot record that it showed it, in the cache folder or in the temp folder (%v), so every run of it would stop at this card: %s", card.ID, err, fix)
	f.Card = card
	f.text = cardOut(*card)
	f.noHint = true
	return f
}

// seenHere are the folders of the record as they stand for this server.
type seenHere struct {
	dirs   []string
	server string
}

// seenRecords are where the records are read: the cache folder's, then the
// fallback folder's. Without a server there are none.
func (x *Exec) seenRecords() seenHere {
	srv, err := x.Server()
	if err != nil {
		return seenHere{}
	}
	var dirs []string
	if p, err := x.Paths(); err == nil {
		dirs = append(dirs, p.Seen())
	}
	if d, err := config.FallbackDir(x.tempDir(), false); err == nil {
		dirs = append(dirs, config.Seen(d))
	}
	return seenHere{dirs: dirs, server: srv}
}

// tempDir is the temp folder the environment names; empty for the
// system's.
func (x *Exec) tempDir() string {
	if x.Env.GOOS == "windows" {
		return orDefault(x.Env.Getenv("TEMP"), x.Env.Getenv("TMP"))
	}
	return x.Env.Getenv("TMPDIR")
}

func (s seenHere) lookup(model string) (config.SeenCard, bool) {
	if s.server == "" || len(s.dirs) == 0 {
		return config.SeenCard{}, false
	}
	return config.LookupSeen(s.dirs, s.server, model)
}

// has says the card of model at version was printed; never for an empty
// version.
func (s seenHere) has(model, version string) bool {
	if version == "" {
		return false
	}
	c, ok := s.lookup(model)
	return ok && c.CardVersion == version
}

// stageCards writes the records of the cards aside (config.StageSeen): in
// the cache folder, else in the fallback folder, made only when it is
// needed. It fails, leaving nothing behind, when a card fits in neither.
func (x *Exec) stageCards(cards ...*agentapi.Card) ([]*config.StagedSeen, error) {
	srv, err := x.Server()
	if err != nil {
		return nil, err
	}
	main, mainErr := "", error(nil)
	if p, err := x.Paths(); err == nil {
		main = p.Seen()
	} else {
		mainErr = err
	}
	fallback, fallbackErr, tried := "", error(nil), false
	now := x.Env.Now().UTC()
	var staged []*config.StagedSeen
	for _, c := range cards {
		if c == nil || c.ID == "" || c.CardVersion == "" {
			continue
		}
		rec := config.SeenCard{Model: c.ID, CardVersion: c.CardVersion, SeenAt: now}
		if main != "" {
			s, err := config.StageSeen(main, srv, rec)
			if mainErr = err; err == nil {
				staged = append(staged, s)
				continue
			}
		}
		if !tried {
			tried = true
			if d, err := config.FallbackDir(x.tempDir(), true); err == nil {
				fallback = config.Seen(d)
			} else {
				fallbackErr = err
			}
		}
		if fallback != "" {
			s, err := config.StageSeen(fallback, srv, rec)
			if fallbackErr = err; err == nil {
				staged = append(staged, s)
				continue
			}
		}
		discard(staged)
		return nil, errors.Join(mainErr, fallbackErr)
	}
	return staged, nil
}

// commit puts staged records in place.
func commit(staged []*config.StagedSeen) error {
	var errs []error
	for _, s := range staged {
		errs = append(errs, s.Commit())
	}
	return errors.Join(errs...)
}

// discard drops staged records.
func discard(staged []*config.StagedSeen) {
	for _, s := range staged {
		s.Discard()
	}
}

// recordCards records the cards as printed now. It fails when a card fits
// in neither folder.
func (x *Exec) recordCards(cards ...*agentapi.Card) error {
	staged, err := x.stageCards(cards...)
	if err != nil {
		return err
	}
	return commit(staged)
}

// recordPrinted records the cards the written output carried. It runs
// after the output is written, so a failure to record can only be told: a
// run of the model then shows the card again.
func (x *Exec) recordPrinted(cards []*agentapi.Card) {
	if len(cards) == 0 {
		return
	}
	if err := x.recordCards(cards...); err != nil {
		x.tellUnrecorded(cards, err)
	}
}

// tellUnrecorded says on stderr that cards already written could not be
// recorded.
func (x *Exec) tellUnrecorded(cards []*agentapi.Card, err error) {
	ids := make([]string, len(cards))
	for i, c := range cards {
		ids[i] = c.ID
	}
	fmt.Fprintf(x.Env.Stderr, "framy could not record that it showed the card of %s (%v); a run of it will show the card again\n", strings.Join(ids, ", "), err)
}

// fetchCard is GET models/{id}. Anyone may ask; with a token the card
// shows the person's own ways to pay. A card without an id or a version is
// one the gate cannot keep, so it is a bad answer.
func (x *Exec) fetchCard(ctx context.Context, model string) (*agentapi.Card, error) {
	if err := checkModelRef(model); err != nil {
		return nil, err
	}
	c, err := x.Client()
	if err != nil {
		return nil, err
	}
	var card agentapi.Card
	if err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: modelPath(model), Auth: client.Bearer}, &card); err != nil {
		return nil, err
	}
	switch {
	case card.ID == "":
		return nil, fail(agentapi.ErrBadResponse, "the card of %s has no id", model)
	case card.CardVersion == "":
		return nil, fail(agentapi.ErrBadResponse, "the card of %s has no card_version", card.ID)
	}
	normCard(&card)
	return &card, nil
}
