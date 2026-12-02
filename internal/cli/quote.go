// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
)

var quoteCmd = &Command{
	Name:    "quote",
	Summary: "Plan a run without running it: the payer and why, every field and where its value comes from, the price; --models compares",
	Usage:   `framy quote "<prompt>" --model <id> [--models <id>,<id>] [--kind image|video|speech] [--clone <file>]` + runUsage,
	Example: `framy quote "a red fox in fresh snow at dawn" --model gpt-image-2.6-flare --aspect 16:9 --models gemini-nano-banana-2.1`,
	MaxArgs: -1,
	// A quote only reads.
	Repeat: true,
	Setup: func(fs *flag.FlagSet) Runner {
		rf := addRunFlags(fs)
		addCloneFlag(fs, rf)
		models := fs.String("models", "", "more models to price the same run on, comma-separated; without --model the first is the plan's")
		kind := fs.String("kind", "", "image, video or speech (default: the model's own kind)")
		return func(ctx context.Context, x *Exec) (any, error) {
			return quote(ctx, x, rf, *models, *kind)
		}
	},
}

func quote(ctx context.Context, x *Exec, rf *runFlags, models, kind string) (any, error) {
	prompt, err := rf.prompt(x)
	if err != nil {
		return nil, err
	}
	switch kind {
	case "", agentapi.KindImage, agentapi.KindVideo, agentapi.KindSpeech:
	default:
		f := usageError("--kind is image, video or speech, not %q", kind)
		f.Field, f.Allowed = "kind", []any{agentapi.KindImage, agentapi.KindVideo, agentapi.KindSpeech}
		return nil, f
	}
	model := rf.model.text
	var compare []string
	for _, m := range strings.Split(models, ",") {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		if err := checkModelRef(m); err != nil {
			return nil, err
		}
		switch {
		case model == "":
			model = m
		case m != model && !slices.Contains(compare, m):
			compare = append(compare, m)
		}
	}
	if model == "" {
		return nil, usageError("a quote needs a model: --model <id>, or --models <id>,<id> to compare").hint("framy pick")
	}
	rf.model.text, rf.model.set = model, true
	// A quote needs a person; say so before asking anything else.
	c, err := x.SignedIn()
	if err != nil {
		return nil, err
	}

	// Without --kind the kind is left out, and the server takes the
	// model's own.
	spec, err := rf.spec(ctx, x, kind, prompt)
	if err != nil {
		return nil, err
	}
	inputs, err := spec.quoteInputs()
	if err != nil {
		return nil, err
	}
	req := agentapi.QuoteRequest{RunRequest: spec.Request, Compare: compare}
	req.Inputs = inputs

	var q agentapi.Quote
	// A quote only reads, so it may be sent again after a lost answer.
	err = c.Do(ctx, client.Request{Method: http.MethodPost, Path: agentapi.PathPrefix + "quote", Auth: client.Bearer, Body: req, Idempotent: true}, &q)
	if err != nil {
		return nil, x.withModelHint(err, model)
	}
	normQuote(&q)
	q.Compare = distinctPlans(q.Plan.Model, q.Compare)
	return quoteOut(q), nil
}

// distinctPlans drops the compared plans of a model already priced: the
// same model asked by its id and its short id is one model, known only
// once the server answers with the full id.
func distinctPlans(model string, plans []agentapi.Plan) []agentapi.Plan {
	seen := map[string]bool{model: true}
	out := plans[:0]
	for _, p := range plans {
		if seen[p.Model] {
			continue
		}
		seen[p.Model] = true
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// withModelHint gives a refusal about a field the card of model as the
// next command: it lists what the model takes.
func (x *Exec) withModelHint(err error, model string) error {
	var ce *client.Error
	if !errors.As(err, &ce) {
		return err
	}
	switch ce.Code {
	case agentapi.ErrBadValue, agentapi.ErrUnsupportedField:
		return x.failure(err).hint("framy model " + model)
	}
	return err
}

// quoteOut is POST quote's answer as framy quote prints it.
type quoteOut agentapi.Quote

func (q quoteOut) writeText(w io.Writer) {
	writePlanText(w, q.Plan)
	if len(q.Compare) == 0 {
		return
	}
	fmt.Fprintln(w, "\ncompared")
	rows := [][]string{}
	for _, p := range append([]agentapi.Plan{q.Plan}, q.Compare...) {
		if p.Refusal != nil {
			rows = append(rows, []string{"  " + p.Model, "refused", p.Refusal.Message + " (" + p.Refusal.Code + ")"})
			continue
		}
		rows = append(rows, []string{"  " + p.Model, estimateText(&p.Estimate), payerText(p.Payer)})
	}
	writeTable(w, rows)
}

// writePlanText writes a plan: what runs, who pays and why, every field
// and where its value came from, the fields left alone, the inputs.
func writePlanText(w io.Writer, p agentapi.Plan) {
	fmt.Fprintf(w, "%s, %s: %s for %s in %s\n", p.Model, p.Kind, estimateText(&p.Estimate),
		plural(p.Count, "result"), plural(p.Jobs, "job"))
	if p.Estimate.Note != "" {
		fmt.Fprintf(w, "  %s\n", p.Estimate.Note)
	}
	fmt.Fprintf(w, "payer: %s\n", payerText(p.Payer))
	if p.Payer.Why != "" {
		fmt.Fprintf(w, "  why: %s\n", p.Payer.Why)
	}
	if p.Refusal != nil {
		fmt.Fprintf(w, "would be refused: %s (%s)\n", p.Refusal.Message, p.Refusal.Code)
	}
	if c := p.Consent; c != nil {
		fmt.Fprintf(w, "needs the person's word: %q\n  once they confirm it, the run takes --voice-consent %s\n", c.ConsentText, c.ConsentVersion)
	}
	if len(p.Fields) > 0 {
		fmt.Fprintln(w, "\nfields")
		rows := make([][]string, 0, len(p.Fields))
		for _, f := range p.Fields {
			v := valueText(f.Value)
			if f.Value == nil {
				v = "-"
			}
			rows = append(rows, []string{"  " + f.Name, v, setByText(f.SetBy)})
		}
		writeTable(w, rows)
	}
	if len(p.Unused) > 0 {
		fmt.Fprintf(w, "left alone: %s\n", strings.Join(p.Unused, ", "))
	}
	if len(p.Inputs) > 0 {
		fmt.Fprintln(w, "\ninputs")
		for _, in := range p.Inputs {
			fmt.Fprintf(w, "  %s  %s\n", flagOf(in.Role), inputArgText(in))
		}
	}
	if p.CardVersion != "" {
		fmt.Fprintf(w, "card version %s\n", p.CardVersion)
	}
}

// payerText is who pays, as a plan names it.
func payerText(p agentapi.Payer) string {
	if p.Source == agentapi.PayFree {
		t := "the free allowance"
		if p.FreeLeft != nil {
			t += fmt.Sprintf(", %d of %d left after this run", *p.FreeLeft, p.FreeLimit)
		}
		if p.FreesAt != nil {
			t += ", the next frees at " + utc(*p.FreesAt)
		}
		return t
	}
	t := orDefault(p.Source, "nobody")
	if p.Last4 != "" {
		t += ", key ..." + p.Last4
	}
	return t
}

// setByText says where a field's value came from.
func setByText(s string) string {
	switch s {
	case agentapi.SetByYou:
		return "set by you"
	case agentapi.SetByDefault:
		return "default"
	case agentapi.SetByInput:
		return "from the input"
	case agentapi.SetByPlan:
		return "locked by the free plan"
	case agentapi.SetByProvider:
		return "left to the provider"
	}
	return s
}

// inputArgText is an input of a plan: a file id, or what a local file is.
func inputArgText(in agentapi.Input) string {
	if in.Meta == nil {
		return fmt.Sprintf("@%d", in.File)
	}
	m := in.Meta
	parts := []string{m.ContentType, bytesText(m.Bytes)}
	if m.Width > 0 && m.Height > 0 {
		parts = append(parts, fmt.Sprintf("%dx%d", m.Width, m.Height))
	}
	switch {
	case m.Seconds > 0:
		parts = append(parts, number(m.Seconds)+" s")
	case !strings.HasPrefix(m.ContentType, "image/"):
		// The CLI could not read the length, so it sent none: never 0 s.
		parts = append(parts, "length unknown")
	}
	if m.FPS > 0 {
		parts = append(parts, number(m.FPS)+" fps")
	}
	return "a local file, " + strings.Join(parts, ", ")
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
