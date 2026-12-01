// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
)

// framy again and framy vary (docs/agents.md, Runs): a run of the person's,
// made once more.
//
//   - again sends the same request, the seed it had included, so a model
//     that takes a seed gives the same result, and one that does not gives
//     a new one;
//   - vary sends it --count times, each with a new seed of its own, one run
//     for each, so every result has a seed it can be made again with.
//
// The request is read from the server (GET runs/{id}), or from the sidecar
// of a result (<run>-<n>.framy.json), which holds all of it. Both go the way
// a run goes, in the order of docs/agents.md: quote, stop at a plan the
// server would refuse, a dry run ends with the plan, the inspect gate, POST
// runs with what the plan showed, wait. Nothing is uploaded: the inputs are
// the files the run had, by id.
//
// The payer is the run's own (a run paid by OpenAI is made again at OpenAI,
// a free one with the free allowance, which may be spent now) unless --pay
// names one: the CLI never moves a run to another payer by itself. The
// results are not sent to Telegram unless --deliver says so, whatever the
// first run did.
//
// Keys. again's request is the same each time, so its Idempotency-Key is
// the one of Exec.Once: a command whose outcome is unknown (exit 6) and is
// run again within ten minutes gets the run the first one started, and
// every answered one forgets its key, so again run on purpose makes a new
// run. vary's seeds are new each command, so its keys are too, and running
// it again after an unknown outcome starts runs of its own: its hint is
// framy jobs --running.

var againCmd = &Command{
	Name:    "again",
	Summary: "Make a run again: the same request, so the same seed; --dry-run plans it and prices it first",
	Usage:   `framy again <run | <run>-<n>.framy.json> [--pay <source>] [--deliver] [--dry-run] [--no-wait] [--timeout <seconds>] [--out <folder>]`,
	Example: "framy again 812 --dry-run",
	MinArgs: 1,
	MaxArgs: 1,
	// The same request has the same key (Exec.Once).
	Repeat: true,
	Budget: Unbounded,
	Setup: func(fs *flag.FlagSet) Runner {
		o := addRepeatFlags(fs, false)
		return func(ctx context.Context, x *Exec) (any, error) {
			return repeat(ctx, x, o, false)
		}
	},
}

var varyCmd = &Command{
	Name:    "vary",
	Summary: "Make a run again with new seeds: --count runs, each with a seed of its own; --dry-run plans and prices them first",
	Usage:   `framy vary <run | <run>-<n>.framy.json> [--count <n>] [--pay <source>] [--deliver] [--dry-run] [--no-wait] [--timeout <seconds>] [--out <folder>]`,
	Example: "framy vary 812 --count 4 --dry-run",
	MinArgs: 1,
	MaxArgs: 1,
	// New seeds are a new request: a run again after an unknown outcome
	// would start runs of its own.
	Repeat: false,
	Budget: Unbounded,
	Setup: func(fs *flag.FlagSet) Runner {
		o := addRepeatFlags(fs, true)
		return func(ctx context.Context, x *Exec) (any, error) {
			return repeat(ctx, x, o, true)
		}
	},
}

// repeatOpts are the flags of again and vary.
type repeatOpts struct {
	pay     onceFlag
	deliver bool
	dryRun  bool
	noWait  bool
	// count is vary's --count.
	count int
	wait  waitOpts
}

func addRepeatFlags(fs *flag.FlagSet, vary bool) *repeatOpts {
	o := &repeatOpts{}
	if vary {
		fs.IntVar(&o.count, "count", 1, fmt.Sprintf("how many runs, each with a seed of its own: 1 to %d for a picture, 1 to %d for a clip", agentapi.MaxCountImages, agentapi.MaxCountVideos))
	}
	fs.Var(&o.pay, "pay", "who pays, a `source`: auto, free, openrouter, openai or gemini (default: the run's own payer)")
	fs.BoolVar(&o.deliver, "deliver", false, "send the results to your Telegram chat with framy as well, unless you turned those messages off")
	fs.BoolVar(&o.dryRun, "dry-run", false, "plan it and print the plan and its price (and the card, when this machine has not shown it); nothing runs")
	fs.BoolVar(&o.noWait, "no-wait", false, "end once the runs started, with their ids; framy wait waits for them and downloads their files")
	addWaitFlags(fs, &o.wait)
	return o
}

func repeat(ctx context.Context, x *Exec, o *repeatOpts, vary bool) (any, error) {
	ctx, cancel := o.wait.begin(ctx, x)
	defer cancel()
	n := 1
	if vary {
		n = o.count
		if n < 1 || n > max(agentapi.MaxCountImages, agentapi.MaxCountVideos) {
			f := usageError("--count is 1 to %d for a picture and 1 to %d for a clip, not %d", agentapi.MaxCountImages, agentapi.MaxCountVideos, n)
			f.Field = agentapi.FieldCount
			f.Min, f.Max = ptr(1.0), ptr(float64(agentapi.MaxCountImages))
			return nil, f
		}
	}
	pay := ""
	if o.pay.set {
		var err error
		if pay, err = parsePay(o.pay.text); err != nil {
			return nil, err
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
	src, err := x.repeatSource(ctx, c, x.Args[0])
	if err != nil {
		return nil, err
	}
	req := repeatRequest(src, pay, o.deliver)
	if req.Pay == "" {
		s, err := x.Settings()
		if err != nil {
			return nil, err
		}
		req.Pay = s.Pay()
	}

	reqs := []agentapi.RunRequest{req}
	if vary {
		reqs, err = x.variations(req, n)
		if err != nil {
			return nil, err
		}
	}

	// The plan is the price of the whole command: one request, or the
	// first with --count n results for vary.
	ask := reqs[0]
	if n > 1 {
		ask = withFields(ask, agentapi.FieldCount, n)
	}
	plan, err := x.quotePlan(ctx, c, ask)
	if err != nil {
		return nil, err
	}
	// Each run of a vary is shown the price of one: the same quote with
	// one result.
	one := plan
	if n > 1 {
		if one, err = x.quotePlan(ctx, c, reqs[0]); err != nil {
			return nil, err
		}
	}

	if n > 1 && (one.Payer.Source != plan.Payer.Source || one.Payer.Offer != plan.Payer.Offer || one.Payer.Last4 != plan.Payer.Last4) {
		// Several runs side by side, where one would be paid by another
		// source than all of them (the free allowance with fewer slots
		// than runs): the agent chooses, never the CLI.
		f := fail(agentapi.ErrPayerChanged, "%d runs would not all be paid by %s, as the plan says: one would be paid by %s; name the payer with --pay",
			n, payerText(plan.Payer), payerText(one.Payer)).hint("framy status")
		f.Plan = &plan
		return nil, f
	}

	if o.dryRun {
		card, err := x.DryRunCard(ctx, plan.Model, plan.CardVersion)
		if err != nil {
			return nil, err
		}
		d := dryRunOut{Plan: plan, Card: card}
		if vary {
			d.Runs = n
		}
		return d, nil
	}
	// The gate's refusal goes back as it came: it carries the card.
	if err := x.RequireInspected(ctx, plan.Model, plan.CardVersion); err != nil {
		return nil, err
	}
	shown := &agentapi.Shown{Source: one.Payer.Source, Offer: one.Payer.Offer, Last4: one.Payer.Last4, USD: one.Estimate.Shown}

	if n > 1 {
		x.Out.progress(fmt.Sprintf("starting %d runs, %s, paid by %s", n, estimateText(&plan.Estimate), payerText(plan.Payer)))
	} else {
		x.Out.progress("starting the run, " + estimateText(&plan.Estimate) + ", paid by " + payerText(plan.Payer))
	}
	var started []agentapi.Run
	replayed := false
	for _, r := range reqs {
		r.Model = plan.Model
		r.Shown = shown
		run, again, err := x.postRun(ctx, c, r, nil)
		if err != nil {
			return nil, x.repeatRefused(err, started, n, &o.wait)
		}
		started = append(started, run)
		replayed = replayed || again
	}
	if o.noWait {
		if !vary {
			return runOut{RunResult: agentapi.RunResult{Run: started[0], Files: []string{}}, replayed: replayed}, nil
		}
		out := make(runsOut, len(started))
		for i, r := range started {
			out[i] = agentapi.RunResult{Run: r, Files: []string{}}
		}
		return out, nil
	}
	if replayed {
		x.Out.progress(replayedText)
	}
	return x.waitRuns(ctx, c, x.Out.Stream(), started, dir, &o.wait)
}

// runsOut is the runs a command started and did not wait for.
type runsOut []agentapi.RunResult

func (rs runsOut) writeText(w io.Writer) { runsText(rs).writeText(w) }

// repeatSource is the request of a run to make again: a run's id, whose
// request the server holds, or the sidecar of one of its results.
func (x *Exec) repeatSource(ctx context.Context, c *client.Client, arg string) (agentapi.RunRequest, error) {
	if id, err := strconv.ParseInt(arg, 10, 64); err == nil && id > 0 && !strings.HasPrefix(arg, "+") {
		var r agentapi.Run
		err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: runPath(id, ""), Auth: client.Bearer}, &r)
		if client.IsCode(err, agentapi.ErrNotFound) {
			f := x.failure(err)
			f.Hint = "framy jobs"
			return agentapi.RunRequest{}, f
		}
		if err != nil {
			return agentapi.RunRequest{}, err
		}
		if r.Request.Model == "" {
			return agentapi.RunRequest{}, fail(agentapi.ErrBadResponse, "framy sent run %d without its request, so it cannot be made again", id)
		}
		return r.Request, nil
	}
	if arg == "" {
		f := usageError("give a run, such as 812, or the sidecar of one of its results")
		f.Field = "run"
		return agentapi.RunRequest{}, f
	}
	s, err := readSidecar(arg)
	if err != nil {
		return agentapi.RunRequest{}, err
	}
	return requestOfSidecar(s), nil
}

// repeatRequest is a run's request as it is made again: the same, with the
// payer pay when given, the files as ids, and the results sent to Telegram
// only when asked.
func repeatRequest(src agentapi.RunRequest, pay string, deliver bool) agentapi.RunRequest {
	req := src
	req.Fields = maps.Clone(src.Fields)
	req.Inputs = nil
	for _, in := range src.Inputs {
		req.Inputs = append(req.Inputs, agentapi.Input{Role: in.Role, File: in.File})
	}
	if src.Continue != nil {
		c := *src.Continue
		req.Continue = &c
	}
	req.Deliver = deliver
	req.Shown = nil
	if pay != "" {
		req.Pay = pay
	}
	return req
}

// withFields is req with one field set.
func withFields(req agentapi.RunRequest, name string, value any) agentapi.RunRequest {
	req.Fields = maps.Clone(req.Fields)
	if req.Fields == nil {
		req.Fields = map[string]any{}
	}
	req.Fields[name] = value
	return req
}

// variations are n runs of req, each of one result with a seed of its own:
// no two alike, and none the seed the run had.
func (x *Exec) variations(req agentapi.RunRequest, n int) ([]agentapi.RunRequest, error) {
	used := map[int64]bool{}
	if seed, ok := seedOf(req.Fields); ok {
		used[seed] = true
	}
	one := req
	one.Fields = maps.Clone(req.Fields)
	delete(one.Fields, agentapi.FieldCount)
	out := make([]agentapi.RunRequest, 0, n)
	for len(out) < n {
		var b [4]byte
		if _, err := io.ReadFull(x.Env.Rand, b[:]); err != nil {
			return nil, fail(agentapi.ErrLocal, "framy could not draw a seed: %v", err)
		}
		// 31 bits: 0 to MaxSeed, each as likely as another.
		seed := int64(binary.BigEndian.Uint32(b[:]) & agentapi.MaxSeed)
		if used[seed] {
			continue
		}
		used[seed] = true
		out = append(out, withFields(one, agentapi.FieldSeed, seed))
	}
	return out, nil
}

// repeatRefused is POST runs refused or lost for the run after started ones.
// A plan that changed (payer_changed, price_changed) carries the new plan to
// show the person; the same command run again prices it afresh. When runs
// were started already, they are named, and the hint waits for them: the
// command again would start more.
func (x *Exec) repeatRefused(err error, started []agentapi.Run, n int, o *waitOpts) error {
	f := x.failure(err)
	if len(started) == 0 {
		switch f.Code {
		case agentapi.ErrPriceChanged, agentapi.ErrPayerChanged:
			f.Hint = x.commandLine()
		}
		return f
	}
	ids := make([]int64, len(started))
	results := make([]agentapi.RunResult, len(started))
	for i, r := range started {
		ids[i] = r.ID
		results[i] = agentapi.RunResult{Run: r, Files: []string{}}
	}
	f.Message += fmt.Sprintf("; %d of %d runs started before it: %s", len(started), n, joinIDs(ids))
	f.Runs = ids
	f.Hint = x.waitHint(ids, o)
	f.data = results
	return f
}
