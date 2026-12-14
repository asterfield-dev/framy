// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"math"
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
// The payer is the run's own (a run paid by OpenAI is made again at OpenAI;
// a run of the free allowance framy had until 10 December 2026 goes to
// auto, on the person's keys) unless --pay names one: the CLI never moves a run to another payer by itself. The
// results are not sent to Telegram unless --deliver says so, whatever the
// first run did.
//
// Keys. again's key is kept by the command, never by the plan (Exec.OnceBy,
// as framy image does): the request of the run, the payer as the command
// gave it and whether the results are delivered. A command whose outcome is
// unknown (exit 6) and is run again within ten minutes gets the run the
// first one started, whatever the quote says by then, and every answered
// one forgets its key, so again run on purpose makes a new run. vary's
// seeds are new each command, so its requests are too, and running it again
// after an unknown outcome starts runs of its own: its hint is framy jobs
// --running.
//
// The price of vary is that of its runs: --count runs of one result, each
// shown the price of one, so the plan says n times that. The quote of n
// results at once is asked only for its payer (several runs side by side
// may not be paid by the one that pays one), in parts of what the model
// takes at once.

var againCmd = &Command{
	Name:    "again",
	Summary: "Make a run again: the same request, so the same seed; --dry-run plans it and prices it first",
	Usage:   `framy again <run | <run>-<n>.framy.json> [--pay <source>] [--deliver] [--voice-consent <version>] [--dry-run] [--no-wait] [--timeout <seconds>] [--out <folder>]`,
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
	Usage:   `framy vary <run | <run>-<n>.framy.json> [--count <n>] [--pay <source>] [--deliver] [--voice-consent <version>] [--dry-run] [--no-wait] [--timeout <seconds>] [--out <folder>]`,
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
	// consent is --voice-consent: a run that spoke with a voice that is not
	// the model's own asks for the person's word again.
	consent string
	cap     capFlag
	// count is vary's --count.
	count int
	wait  waitOpts
}

func addRepeatFlags(fs *flag.FlagSet, vary bool) *repeatOpts {
	o := &repeatOpts{}
	if vary {
		fs.IntVar(&o.count, "count", 1, fmt.Sprintf("how many runs, each with a seed of its own: 1 to %d for a picture, 1 to %d for a clip", agentapi.MaxCountImages, agentapi.MaxCountVideos))
	}
	fs.Var(&o.pay, "pay", "who pays, a `source`: auto, openrouter, openai, gemini, xai, alibaba, elevenlabs or fal (default: the run's own payer)")
	fs.BoolVar(&o.deliver, "deliver", false, "send the results to your Telegram chat with framy as well, unless you turned those messages off")
	fs.BoolVar(&o.dryRun, "dry-run", false, "plan it and print the plan and its price (and the card, when this machine has not shown it); nothing runs")
	fs.BoolVar(&o.noWait, "no-wait", false, "end once the runs started, with their ids; framy wait waits for them and downloads their files")
	addCapFlag(fs, &o.cap)
	addConsentFlag(fs, &o.consent)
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
	// What makes this command the same when it is run again: the request as
	// the run had it and the flags gave it, before the settings fill in the
	// payer and before any quote.
	var same any = againKey{Request: req}
	if vary {
		// vary's seeds are new each time; what makes two commands the same
		// is the request they start from and how many runs.
		same = varyKey{Request: req, Count: n}
	}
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

	// What the key a lost answer kept, and the plan a dry run showed, are
	// found by, before anything is asked, as for a run.
	start := client.Request{Method: http.MethodPost, Path: agentapi.PathPrefix + "runs", Auth: client.Bearer}
	rec := x.runRecord(c, start, same)
	stop := x.stopBeforeStart(rec)

	// Each run is of one request, and is shown the price of it; the plan is
	// n of them.
	one, err := x.quotePlan(ctx, c, reqs[0])
	if err != nil {
		return nil, stop(err)
	}
	plan := one
	if n > 1 {
		if err := x.samePayer(ctx, c, reqs[0], n, one); err != nil {
			return nil, stop(err)
		}
		plan = timesRuns(one, n)
	}

	if f := o.cap.check(plan); f != nil {
		return nil, stop(f)
	}

	if o.dryRun {
		card, err := x.DryRunCard(ctx, plan.Model, plan.CardVersion)
		if err != nil {
			return nil, err
		}
		// The run of this command sends what the person was shown here: the
		// payer and the price of one run, which is what each is shown.
		rec.keepShown(shownOf(one), x.Env.Now())
		d := dryRunOut{Plan: plan, Card: card}
		if vary {
			d.Runs = n
		}
		return d, nil
	}
	// The runs send what the dry run showed, so a payer or a price that
	// changed since is refused with the new plan instead of charged.
	shown := shownOf(one)
	if prev, at, ok := rec.keptShown(x.Env.Now()); ok {
		if f := x.changedSince(prev, at, one); f != nil {
			f.Plan = &plan
			return nil, stop(f)
		}
		shown = prev
	}
	// The gate's refusal goes back as it came: it carries the card.
	if err := x.RequireInspected(ctx, plan.Model, plan.CardVersion); err != nil {
		return nil, stop(err)
	}
	consent, refused := consentFor(plan, o.consent)
	if refused != nil {
		return nil, stop(refused)
	}

	if n > 1 {
		x.Out.progress(fmt.Sprintf("starting %d runs, %s, paid by %s", n, estimateText(&plan.Estimate), payerText(plan.Payer)))
	} else {
		x.Out.progress("starting the run, " + estimateText(&plan.Estimate) + ", paid by " + payerText(plan.Payer))
	}
	var started []agentapi.Run
	replayed := false
	for _, r := range reqs {
		r.Model = plan.Model
		r.Shown = &shown
		r.VoiceConsent = consent
		// again keeps its key by the command; vary's requests are new each
		// time, so the body keeps theirs.
		var key any
		if !vary {
			key = same
		}
		run, again, err := x.postRun(ctx, c, r, key)
		if err != nil {
			return nil, x.repeatRefused(err, started, n, &o.wait)
		}
		if len(started) == 0 {
			rec.forgetShown()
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

// againKey is what keeps the Idempotency-Key of framy again: the command,
// not what the quote said.
type againKey struct {
	Request agentapi.RunRequest `json:"again"`
}

// varyKey is what makes two framy vary commands the same, for the plan their
// dry run showed: the request they start from, not the seeds they draw.
type varyKey struct {
	Request agentapi.RunRequest `json:"vary"`
	Count   int                 `json:"count"`
}

// samePayer checks that n runs side by side are paid as one is: the quote
// of n results at once, in parts of the most the model takes at once, has
// the payer of one result. Where one would be paid by another source than
// all of them, the agent chooses, never the CLI. A model that takes no count has nothing to
// quote; each run is shown its payer all the same, and POST runs refuses
// the one that would change.
func (x *Exec) samePayer(ctx context.Context, c *client.Client, first agentapi.RunRequest, n int, one agentapi.Plan) error {
	part := n
	for left := n; left > 1; {
		take := min(part, left)
		if take < 2 {
			break
		}
		p, err := x.quotePlan(ctx, c, withFields(first, agentapi.FieldCount, take))
		if err != nil {
			if limit, ok := countLimit(err); ok && limit >= 1 && limit < take {
				part = limit
				continue
			}
			if isUnsupported(err, agentapi.FieldCount) {
				return nil
			}
			return err
		}
		if p.Payer.Source != one.Payer.Source || p.Payer.Offer != one.Payer.Offer || p.Payer.Last4 != one.Payer.Last4 {
			f := fail(agentapi.ErrPayerChanged, "%d runs would not all be paid by %s, as the plan says: %d of them would be paid by %s; name the payer with --pay",
				n, payerText(one.Payer), take, payerText(p.Payer)).hint("framy status")
			f.Plan = &p
			return f
		}
		left -= take
	}
	return nil
}

// apiErrorOf is the server's error in err, as the quote's refusals come back
// (a client error, or the failure made of one).
func apiErrorOf(err error) (code, field string, max *float64, ok bool) {
	var f *Failure
	var ce *client.Error
	switch {
	case errors.As(err, &f):
		return f.Code, f.Field, f.Max, true
	case errors.As(err, &ce):
		return ce.Code, ce.API.Field, ce.API.Max, true
	}
	return "", "", nil, false
}

// countLimit is the most results a refusal of count says the model takes.
func countLimit(err error) (int, bool) {
	code, field, max, ok := apiErrorOf(err)
	if !ok || code != agentapi.ErrBadValue || field != agentapi.FieldCount || max == nil {
		return 0, false
	}
	return int(*max), true
}

// isUnsupported says err is the model having no such field.
func isUnsupported(err error, field string) bool {
	code, f, _, ok := apiErrorOf(err)
	return ok && code == agentapi.ErrUnsupportedField && f == field
}

// timesRuns is the plan of n runs of one's, each paid the price of one: the
// estimate n times, which is what POST runs charges.
func timesRuns(one agentapi.Plan, n int) agentapi.Plan {
	p := one
	k := float64(n)
	round := func(v float64) float64 { return math.Round(v*k*1e6) / 1e6 }
	e := &p.Estimate
	e.USD, e.MaxUSD, e.Shown = round(e.USD), round(e.MaxUSD), round(e.Shown)
	switch e.Kind {
	case agentapi.EstimateExact:
		e.Label = usd(e.Shown)
	case agentapi.EstimateAbout:
		e.Label = "about " + usd(e.Shown)
	case agentapi.EstimateUpTo:
		e.Label = "up to " + usd(e.Shown)
	case agentapi.EstimateFrom:
		e.Label = "from " + usd(e.Shown)
	}
	if e.Kind != agentapi.EstimateUnknown && e.Label != "" {
		e.Label += fmt.Sprintf(" in all (%d runs)", n)
	}
	p.Count *= n
	p.Jobs *= n
	return p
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
		req := r.Request
		req.Pay = payerOfRun(req.Pay, r.Charge)
		return req, nil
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
	req := requestOfSidecar(s)
	req.Pay = payerOfRun(req.Pay, nil)
	return req, nil
}

// payerOfRun is the payer a run is made again with: the one that paid for
// it, when its request left it to auto and a charge says who that was, so a
// run paid by OpenAI is made again at OpenAI and not wherever auto picks
// now. A request that named its payer keeps it. A run of the free
// allowance framy had until 10 December 2026 is made again by auto, on the
// person's keys: neither its request's pay free nor its charge's source
// free can pay now.
func payerOfRun(pay string, ch *agentapi.Charge) string {
	if strings.EqualFold(pay, agentapi.PayFreeGone) {
		pay = agentapi.PayAuto
	}
	if pay != "" && pay != agentapi.PayAuto || ch == nil {
		return pay
	}
	if p, err := parsePay(ch.Source); err == nil && p != agentapi.PayAuto {
		return p
	}
	return pay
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
	req.Shown, req.VoiceConsent = nil, ""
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
// command again would start more. When the answer to the run that failed was
// never read (outcomeUnknown), that run may exist and be charged as well: the
// message says so, the ids stay in runs, and the hint is framy jobs
// --running, which lists it with the others.
func (x *Exec) repeatRefused(err error, started []agentapi.Run, n int, o *waitOpts) error {
	f := x.failure(err)
	if len(started) == 0 {
		switch f.Code {
		case agentapi.ErrPriceChanged, agentapi.ErrPayerChanged:
			// The same command as a dry run: it shows the plan as it is now and
			// keeps it as the one the run then sends.
			f.Hint = x.dryRunHint(nil)
		}
		return f
	}
	ids := make([]int64, len(started))
	results := make([]agentapi.RunResult, len(started))
	for i, r := range started {
		ids[i] = r.ID
		results[i] = agentapi.RunResult{Run: r, Files: []string{}}
	}
	if outcomeUnknown(err) {
		f.Message += fmt.Sprintf("; run %d of %d may have started and been charged, with no answer read; %d started before it: %s", len(started)+1, n, len(started), joinIDs(ids))
		f.Hint = "framy jobs --running"
	} else {
		f.Message += fmt.Sprintf("; %d of %d runs started before it: %s", len(started), n, joinIDs(ids))
		f.Hint = x.waitHint(ids, o, true)
	}
	f.Runs = ids
	f.data = results
	return f
}
