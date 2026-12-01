// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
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
// A card is recorded as seen in seen.json (config.Seen) only when the
// command's output carries it whole: Exec.finish records the cards of the
// data it wrote (framy model's card, a dry run's), and RequireInspected
// records the card of its refusal just before the refusal is written, so
// that a cache folder framy cannot write ends in a plain error instead of
// one refusal after another. Nothing else records a card, so no command
// can mark a card it did not show.
//
// For the run commands (framy image, framy video, again, vary):
//
//   - Quote first, as a run must (the payer and the price it sends as
//     shown come from the plan), then call
//     x.RequireInspected(ctx, plan.Model, plan.CardVersion) before
//     POST runs, and before uploading anything. On nil, run. On an error,
//     return it from the runner exactly as it came, unwrapped: it is the
//     inspect_first refusal (exit 8) with the whole card in CLIError.Card
//     and as the text a person sees, and the card is already recorded, so
//     the same command run again passes. Never start a run when it fails,
//     whatever the error.
//   - A dry run does not refuse. Call x.DryRunCard(ctx, plan.Model,
//     plan.CardVersion) and put the card it gives (nil when the current
//     card was printed before) in agentapi.DryRun.Card, and return that
//     DryRun as the command's data, or a type of its own that implements
//     cardCarrier and prints the card whole (writeCardText) in its
//     writeText. The card is recorded once the output is written.
//
// A version from the model list (agentapi.ModelSummary.CardVersion) works
// as well as a plan's; an empty version makes the gate ask the card for
// the current one. Forgetting to show a card the gate gave only costs one
// more refusal later; skipping RequireInspected is the only way to run a
// model unseen, so every command that starts a run calls it.

// cardCarrier is data that prints cards whole, so writing it records them
// as seen: framy model's card and a dry run's.
type cardCarrier interface {
	printedCards() []*agentapi.Card
}

// cardsIn are the cards data prints whole.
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

// Inspected says the card of model (an id or a short id) at version was
// printed whole on this machine for this server. An empty version is never
// inspected: the gate cannot tell which card it is.
func (x *Exec) Inspected(model, version string) bool {
	return x.loadSeen().has(model, version)
}

// RequireInspected is the gate before a run: nil when the card of model at
// version (empty for unknown) was printed on this machine; otherwise the
// inspect_first refusal with the current card, which it records as seen.
// See the comment at the top of this file before calling it.
func (x *Exec) RequireInspected(ctx context.Context, model, version string) error {
	seen := x.loadSeen()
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
	if err := x.recordCards(card); err != nil {
		return x.unrecorded(card, err)
	}
	msg := fmt.Sprintf("framy has not shown the card of %s on this machine; read every field of it below, then run the same command again", card.ID)
	if had {
		msg = fmt.Sprintf("the card of %s changed since framy showed it on %s; read it again below, then run the same command again", card.ID, utc(prev.SeenAt))
	}
	f := fail(agentapi.ErrInspectFirst, "%s", msg).hint(x.commandLine())
	f.Card = card
	f.text = cardOut(*card)
	return f
}

// DryRunCard is the card a dry run prints with its plan: the current card
// of model when the card at version (empty for unknown) was not printed on
// this machine, else nil. It records nothing itself: the card is recorded
// when the dry run's output carrying it is written (Exec.finish).
func (x *Exec) DryRunCard(ctx context.Context, model, version string) (*agentapi.Card, error) {
	seen := x.loadSeen()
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

// unrecorded is the refusal when seen.json cannot be written: the card is
// given all the same, but as local_error, since refusing with inspect_first
// again and again would send the agent round in a loop.
func (x *Exec) unrecorded(card *agentapi.Card, err error) *Failure {
	where := "the cache folder"
	if p, perr := x.Paths(); perr == nil {
		where = p.Cache
	}
	fix := "make " + where + " writable"
	if x.Env.GOOS != "windows" {
		fix += ", or set XDG_CACHE_HOME to a folder framy can write"
	}
	f := fail(agentapi.ErrLocal, "the card of %s is below, but framy cannot record that it showed it (%v), so every run of it would stop at this card: %s", card.ID, err, fix)
	f.Card = card
	f.text = cardOut(*card)
	f.noHint = true
	return f
}

// seenHere is seen.json as it stands for this server.
type seenHere struct {
	seen   *config.Seen
	server string
}

// loadSeen reads seen.json; without a server or a folder it is empty.
func (x *Exec) loadSeen() seenHere {
	srv, err := x.Server()
	if err != nil {
		return seenHere{seen: &config.Seen{}}
	}
	p, err := x.Paths()
	if err != nil {
		return seenHere{seen: &config.Seen{}, server: srv}
	}
	return seenHere{seen: config.LoadSeen(p.Seen()), server: srv}
}

func (s seenHere) lookup(model string) (config.SeenCard, bool) {
	return s.seen.Lookup(s.server, model)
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

// recordCards writes the cards to seen.json as printed now.
func (x *Exec) recordCards(cards ...*agentapi.Card) error {
	srv, err := x.Server()
	if err != nil {
		return err
	}
	p, err := x.Paths()
	if err != nil {
		return err
	}
	now := x.Env.Now().UTC()
	m := map[string]config.SeenCard{}
	for _, c := range cards {
		if c == nil || c.ID == "" {
			continue
		}
		m[c.ID] = config.SeenCard{ShortID: c.ShortID, CardVersion: c.CardVersion, SeenAt: now}
	}
	return config.RecordSeen(p.Seen(), srv, m)
}

// recordPrinted records the cards the written output carried. It runs
// after the output is written, so a failure to record can only be told: a
// run of the model then shows the card again.
func (x *Exec) recordPrinted(data any) {
	cards := cardsIn(data)
	if len(cards) == 0 {
		return
	}
	if err := x.recordCards(cards...); err != nil {
		ids := make([]string, len(cards))
		for i, c := range cards {
			ids[i] = c.ID
		}
		fmt.Fprintf(x.Env.Stderr, "framy could not record that it showed the card of %s (%v); a run of it will show the card again\n", strings.Join(ids, ", "), err)
	}
}

// fetchCard is GET models/{id}. Anyone may ask; with a token the card
// shows the person's own ways to pay.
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
	if card.ID == "" {
		return nil, fail(agentapi.ErrBadResponse, "the card of %s has no id", model)
	}
	return &card, nil
}
