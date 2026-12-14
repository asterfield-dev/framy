// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
)

// --prompts (docs/agents.md, Several runs at once): up to agentapi.MaxBatch
// runs from a file, with one price for all and one yes. A line is a prompt,
// or a JSON object with a prompt and what the run has of its own (a model, a
// field, a file in a role) over the command's flags. Every run is quoted
// before any starts, and nothing starts when one would be refused, so a
// mistake in the last line costs nothing. Each run keeps its key and the
// price its dry run showed by its line, as a command of one run does.

// batchLine is one run of the file.
type batchLine struct {
	n      int
	prompt string
	flags  *runFlags
}

// readBatch reads the runs of the file at path, or of stdin for -.
func (rf *runFlags) readBatch(x *Exec, path string) ([]batchLine, error) {
	bad := func(format string, a ...any) ([]batchLine, error) {
		f := usageError("--prompts "+format, a...)
		f.Field = "prompts"
		return nil, f
	}
	if len(x.Args) > 0 || rf.promptFile.set {
		return bad("is in place of the prompt; leave the argument and --prompt-file out")
	}
	if rf.cont.set {
		return bad("and --continue do not go together: a clip is gone on from by one run")
	}
	var src io.Reader
	if path == "-" {
		if f, ok := x.Env.Stdin.(*os.File); ok && isTerminal(f) {
			return bad("- reads stdin, and stdin is a terminal here; pipe the lines in, or give a file")
		}
		src = x.Env.Stdin
	} else {
		info, err := os.Stat(path)
		if err != nil {
			return bad("%s: there is no such file", path)
		}
		if info.IsDir() {
			return bad("%s is a folder; give a file", path)
		}
		f, err := os.Open(path)
		if err != nil {
			return bad("%s: %v", path, err)
		}
		defer f.Close()
		src = f
	}
	const limit = agentapi.MaxBatch * maxPromptBytes
	b, err := io.ReadAll(io.LimitReader(src, limit+1))
	switch {
	case err != nil:
		return bad("%s: %v", path, err)
	case len(b) > limit:
		return bad("%s is over %d bytes", path, limit)
	case !utf8.Valid(b):
		return bad("%s is not UTF-8 text", path)
	}
	var out []batchLine
	for i, text := range strings.Split(string(bytes.TrimPrefix(b, []byte("\ufeff"))), "\n") {
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		if len(out) == agentapi.MaxBatch {
			return bad("%s has more than %d runs; split it", path, agentapi.MaxBatch)
		}
		l := batchLine{n: i + 1, prompt: text, flags: rf}
		if strings.HasPrefix(text, "{") {
			if l.prompt, l.flags, err = rf.withLine(text); err != nil {
				return bad("%s, line %d: %v", path, i+1, err)
			}
		}
		out = append(out, l)
	}
	if len(out) == 0 {
		return bad("%s has no prompt in it", path)
	}
	return out, nil
}

// withLine is the command's flags with a JSON line's own over them: a field
// or a role it names replaces the command's.
func (rf *runFlags) withLine(text string) (string, *runFlags, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		return "", nil, fmt.Errorf("it starts with { and is not a JSON object (%v)", err)
	}
	out := *rf
	out.fields, out.files = slices.Clone(rf.fields), slices.Clone(rf.files)
	prompt := ""
	words := func(name string, raw json.RawMessage, into *string) error {
		if err := json.Unmarshal(raw, into); err != nil {
			return fmt.Errorf("%s is text in quotes", name)
		}
		return nil
	}
	for _, key := range slices.Sorted(maps.Keys(m)) {
		raw := m[key]
		name := strings.ReplaceAll(strings.TrimSpace(key), "-", "_")
		switch {
		case name == "prompt":
			if err := words(name, raw, &prompt); err != nil {
				return "", nil, err
			}
		case name == "model":
			out.model = onceFlag{set: true}
			if err := words(name, raw, &out.model.text); err != nil {
				return "", nil, err
			}
		case name == "pay" || name == "continue":
			return "", nil, fmt.Errorf("%s is the command's, not a line's", name)
		case slices.Contains(runRoles, name):
			var several []string
			if err := json.Unmarshal(raw, &several); err != nil {
				var one string
				if err := json.Unmarshal(raw, &one); err != nil {
					return "", nil, fmt.Errorf("%s is a file, or a list of files for ref", name)
				}
				several = []string{one}
			}
			if len(several) > 1 && name != agentapi.RoleRef {
				return "", nil, fmt.Errorf("%s takes one file", name)
			}
			out.files = slices.DeleteFunc(out.files, func(in inputFile) bool { return in.Role == name })
			for _, s := range several {
				in, err := parseInputArg(name, s)
				if err != nil {
					return "", nil, fmt.Errorf("%s: %w", name, err)
				}
				out.files = append(out.files, in)
			}
		default:
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			var v any
			if err := dec.Decode(&v); err != nil {
				return "", nil, fmt.Errorf("%s: %v", name, err)
			}
			switch v.(type) {
			case string, json.Number, bool:
			default:
				return "", nil, fmt.Errorf("%s is text, a number, true or false", name)
			}
			out.fields = slices.DeleteFunc(out.fields, func(g givenField) bool { return g.name == name })
			out.fields = append(out.fields, givenField{name: name, text: fmt.Sprint(v), via: `"` + key + `"`})
		}
	}
	return prompt, &out, nil
}

// batchRun is one run of a batch on its way.
type batchRun struct {
	line  batchLine
	spec  runSpec
	metas []agentapi.Input
	same  any
	rec   runRecord
	plan  agentapi.Plan
	shown agentapi.Shown
}

// batchKey is what makes a run of a batch the same when the command is run
// again: the run, and its line, since two lines may be alike on purpose.
type batchKey struct {
	Line int `json:"line"`
	Run  any `json:"run"`
}

// onLine says which line a failure is about.
func (x *Exec) onLine(n int, err error) error {
	f := x.failure(err)
	f.Message = fmt.Sprintf("line %d: %s", n, f.Message)
	return f.with(agentapi.ExtraLine, n)
}

func startBatch(ctx context.Context, x *Exec, rf *runFlags, o *runOpts, kind string) (any, error) {
	lines, err := rf.readBatch(x, o.prompts)
	if err != nil {
		return nil, err
	}
	for _, l := range lines {
		if err := l.flags.complete(kind, l.prompt); err != nil {
			return nil, x.onLine(l.n, err)
		}
	}
	c, err := x.SignedIn()
	if err != nil {
		return nil, err
	}
	var dir string
	if !o.noWait && !o.dryRun {
		if dir, err = x.outDir(&o.wait); err != nil {
			return nil, err
		}
	}
	start := client.Request{Method: http.MethodPost, Path: agentapi.PathPrefix + "runs", Auth: client.Bearer}
	runs := make([]batchRun, len(lines))
	for i, l := range lines {
		r := &runs[i]
		r.line = l
		if r.spec, err = l.flags.spec(ctx, x, kind, l.prompt); err != nil {
			return nil, x.onLine(l.n, err)
		}
		r.spec.Request.Deliver = o.deliver
		if r.metas, err = r.spec.quoteInputs(); err != nil {
			return nil, x.onLine(l.n, err)
		}
		one, err := sameRun(r.spec)
		if err != nil {
			return nil, x.onLine(l.n, err)
		}
		r.same = batchKey{Line: l.n, Run: one}
		r.rec = x.runRecord(c, start, r.same)
		ask := r.spec.Request
		ask.Inputs = r.metas
		if r.plan, err = x.quotePlan(ctx, c, ask); err != nil {
			return nil, x.onLine(l.n, r.stop(x, err))
		}
		r.shown = shownOf(r.plan)
	}

	total := sumPlans(runs)
	if f := o.cap.check(agentapi.Plan{Kind: kind, Estimate: total}); f != nil {
		f.Plan = nil
		return nil, f
	}
	var consent *agentapi.ConsentWording
	for _, r := range runs {
		if r.plan.Consent != nil {
			consent = r.plan.Consent
		}
	}
	if o.dryRun {
		out := batchOut{Runs: make([]agentapi.BatchRun, len(runs)), Estimate: total, Consent: consent}
		seen := map[string]bool{}
		for i, r := range runs {
			out.Runs[i] = agentapi.BatchRun{Line: r.line.n, Prompt: clip(r.line.prompt, 80), Model: r.plan.Model,
				Payer: agentapi.Payer{Source: r.plan.Payer.Source, Offer: r.plan.Payer.Offer, Last4: r.plan.Payer.Last4},
				Price: estimateText(&r.plan.Estimate), Count: r.plan.Count}
			if seen[r.plan.Model] {
				continue
			}
			seen[r.plan.Model] = true
			card, err := x.DryRunCard(ctx, r.plan.Model, r.plan.CardVersion)
			if err != nil {
				return nil, err
			}
			if card != nil {
				out.Cards = append(out.Cards, card)
			}
		}
		for _, r := range runs {
			r.rec.keepShown(r.shown, x.Env.Now())
		}
		return out, nil
	}

	// Everything that can stop a run is asked of every run before the first
	// one starts.
	for i := range runs {
		r := &runs[i]
		if prev, at, ok := r.rec.keptShown(x.Env.Now()); ok {
			if f := x.changedSince(prev, at, r.plan); f != nil {
				return nil, x.onLine(r.line.n, r.stop(x, f))
			}
			r.shown = prev
		}
		if err := x.RequireInspected(ctx, r.plan.Model, r.plan.CardVersion); err != nil {
			return nil, r.stop(x, err)
		}
		if _, refused := consentFor(r.plan, o.consent); refused != nil {
			return nil, r.stop(x, refused)
		}
	}
	reqs := make([]agentapi.RunRequest, len(runs))
	for i, r := range runs {
		inputs, _, err := x.uploadInputs(ctx, c, r.spec.Files, r.metas)
		if err != nil {
			return nil, x.onLine(r.line.n, r.stop(x, err))
		}
		req := r.spec.Request
		req.Model, req.Inputs, req.Shown = r.plan.Model, inputs, &r.shown
		req.VoiceConsent, _ = consentFor(r.plan, o.consent)
		reqs[i] = req
	}
	x.Out.progress(fmt.Sprintf("starting %s, %s", plural(len(runs), "run"), estimateText(&total)))
	var started []agentapi.Run
	for i, r := range runs {
		run, _, err := x.postRun(ctx, c, reqs[i], r.same)
		if err != nil {
			err = x.repeatRefused(err, started, len(runs), &o.wait)
			if len(started) > 0 {
				// The runs before this one have their answers, so the whole
				// command again would start and charge them again.
				f := x.failure(err)
				f.Message += fmt.Sprintf("; the command as it is would start them again, so give --prompts only the lines from %d on", r.line.n)
				err = f
			}
			return nil, x.onLine(r.line.n, err)
		}
		r.rec.forgetShown()
		started = append(started, run)
	}
	if o.noWait {
		out := make(runsOut, len(started))
		for i, r := range started {
			out[i] = agentapi.RunResult{Run: r, Files: []string{}}
		}
		return out, nil
	}
	return x.waitRuns(ctx, c, x.Out.Stream(), started, dir, &o.wait)
}

// stop is stopBeforeStart of one run of a batch.
func (r *batchRun) stop(x *Exec, err error) error { return x.stopBeforeStart(r.rec)(err) }

// sumPlans is what the runs cost together, as little certain as the least
// certain of them: a floor where one is a floor, unknown where one is.
func sumPlans(runs []batchRun) agentapi.Estimate {
	rank := []string{agentapi.EstimateExact, agentapi.EstimateAbout, agentapi.EstimateUpTo, agentapi.EstimateFrom, agentapi.EstimateUnknown}
	var e agentapi.Estimate
	least := 0
	for _, r := range runs {
		p := r.plan.Estimate
		e.USD += p.USD
		e.MaxUSD += max(p.MaxUSD, p.USD)
		least = max(least, slices.Index(rank, p.Kind))
	}
	round := func(v float64) float64 { return math.Round(v*1e6) / 1e6 }
	e.Kind, e.USD, e.MaxUSD = rank[least], round(e.USD), round(e.MaxUSD)
	all := fmt.Sprintf(" in all (%s)", plural(len(runs), "run"))
	switch e.Kind {
	case agentapi.EstimateExact:
		e.Shown, e.Label = e.USD, usd(e.USD)+all
	case agentapi.EstimateAbout:
		e.Shown, e.Label = e.USD, "about "+usd(e.USD)+all
	case agentapi.EstimateUpTo:
		e.Shown, e.Label = e.MaxUSD, "up to "+usd(e.MaxUSD)+all
	case agentapi.EstimateFrom:
		e.Shown, e.Label = e.USD, "from "+usd(e.USD)+all
	default:
		e = agentapi.Estimate{Kind: agentapi.EstimateUnknown, Label: "known after the run"}
	}
	return e
}

// clip is the start of a text, n characters at most.
func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n-3])) + "..."
	}
	return s
}

// batchOut is a dry run of --prompts.
type batchOut agentapi.BatchPlan

func (b batchOut) printedCards() []*agentapi.Card { return slices.Clone(b.Cards) }

func (b batchOut) writeText(w io.Writer) {
	rows := make([][]string, 0, len(b.Runs))
	for _, r := range b.Runs {
		rows = append(rows, []string{fmt.Sprintf("%d.", r.Line), r.Model, r.Price, payerText(r.Payer), r.Prompt})
	}
	writeTable(w, rows)
	fmt.Fprintf(w, "\n%s\n", estimateText(&b.Estimate))
	if c := b.Consent; c != nil {
		fmt.Fprintf(w, "needs the person's word: %q\n  once they confirm it, the runs take --voice-consent %s\n", c.ConsentText, c.ConsentVersion)
	}
	for _, c := range b.Cards {
		fmt.Fprintln(w, "\nThis machine has not shown the card of this model; here it is whole:")
		fmt.Fprintln(w)
		writeCardText(w, c)
	}
	fmt.Fprintln(w, "\nnothing ran: this was a dry run")
}
