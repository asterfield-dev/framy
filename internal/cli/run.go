// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/shellarg"
)

// framy image, framy video and framy speech (docs/agents.md, Runs and
// Paying): one grammar of flags (runflags.go), and one way to run:
//
//  1. read the prompt first, so a hint carries one read from stdin;
//  2. quote: the plan names the model, the payer and the price, and a plan
//     the server would refuse stops here, with the plan;
//  3. a dry run prints the plan, and the card when this machine has not
//     shown it, and ends;
//  4. the inspect gate (gate.go), before anything is uploaded;
//  5. upload the local files (upload.go);
//  6. POST runs with what the person was shown (Shown): the plan of the
//     command's dry run within agentapi.IdempotencyKeyLife, else of its
//     own quote; through Exec.OnceBy, so the same command again after an
//     unknown outcome starts nothing new;
//  7. wait for the run and download its files (follow.go), unless
//     --no-wait.
//
// The whole command keeps to --timeout, 100 s unless set. A command whose
// key is kept from a lost answer, and which stops before POST runs, says a
// run may have started (stopBeforeStart).

var imageCmd = &Command{
	Name:    "image",
	Summary: "Make pictures with a model: quotes first, then runs; --ref edits or follows pictures, --dry-run only plans",
	Usage:   `framy image "<prompt>" --model <id> [--count <n>] [--dry-run] [--no-wait] [--timeout <seconds>] [--out <folder>] [--deliver]` + runUsage,
	Example: `framy image "a red fox in fresh snow at dawn" --model gpt-image-2.6-flare --aspect 16:9`,
	MaxArgs: -1,
	// A run starts through Exec.OnceBy; a dry run only reads.
	Repeat: true,
	// It keeps to its --timeout.
	Budget: Unbounded,
	Setup: func(fs *flag.FlagSet) Runner {
		return runSetup(fs, agentapi.KindImage)
	},
}

var videoCmd = &Command{
	Name:    "video",
	Summary: "Make videos with a model: quotes first, then runs; --start, --end, --ref, --source edits, --continue goes on; --dry-run only plans",
	Usage:   `framy video "<prompt>" --model <id> [--count <n>] [--dry-run] [--no-wait] [--timeout <seconds>] [--out <folder>] [--deliver]` + runUsage,
	Example: `framy video "the fox trots off through the snow" --model wan-3.0 --start fox.png --duration 5`,
	MaxArgs: -1,
	Repeat:  true,
	Budget:  Unbounded,
	Setup: func(fs *flag.FlagSet) Runner {
		return runSetup(fs, agentapi.KindVideo)
	},
}

// speechCmd is a run of a voice model: the prompt is the text read aloud,
// the result a sound. A sound has no contact sheet, and framy does not send
// one to Telegram, so the command has neither flag.
var speechCmd = &Command{
	Name:    "speech",
	Summary: "Read a text aloud, or change, isolate or dub a recording (--source), with a voice model: quotes first, then runs; --voice says whose voice, --dry-run only plans",
	Usage:   `framy speech ("<text>" | --source <file>) --model <id> [--voice <voice> | --clone <file>] [--voice-consent <version>] [--dry-run] [--no-wait] [--timeout <seconds>] [--out <folder>]` + runUsage,
	Example: `framy speech "The red fox is back." --model gemini-3.8-flash-tts --voice Kore`,
	MaxArgs: -1,
	Repeat:  true,
	Budget:  Unbounded,
	Setup: func(fs *flag.FlagSet) Runner {
		return runSetup(fs, agentapi.KindSpeech)
	},
}

// runOpts are the flags of a run beside the grammar's.
type runOpts struct {
	dryRun  bool
	deliver bool
	noWait  bool
	// consent is --voice-consent.
	consent string
	// cap is --max-usd.
	cap capFlag
	// prompts is --prompts, a file of several runs (batch.go).
	prompts string
	wait    waitOpts
}

// capFlag is --max-usd of a run: the most it may cost.
type capFlag struct{ usd *float64 }

func (f *capFlag) String() string {
	if f == nil || f.usd == nil {
		return ""
	}
	return strconv.FormatFloat(*f.usd, 'f', -1, 64)
}

func (f *capFlag) Set(s string) error {
	v, err := strconv.ParseFloat(strings.TrimPrefix(strings.TrimSpace(s), "$"), 64)
	if err != nil || v < 0 || math.IsInf(v, 0) || math.IsNaN(v) {
		return errors.New("it is a number of dollars, 0 or more, such as 0.25")
	}
	f.usd = &v
	return nil
}

func addCapFlag(fs *flag.FlagSet, into *capFlag) {
	fs.Var(into, "max-usd", "the most the whole command may cost, in `dollars`: a run whose estimate could be over it, or has no upper bound, is refused before anything is uploaded or charged")
}

// check refuses a plan whose price could be over the cap: the most the
// estimate says, and a price that is only a floor or not known has no most.
func (f *capFlag) check(p agentapi.Plan) *Failure {
	if f.usd == nil {
		return nil
	}
	e := p.Estimate
	var out *Failure
	switch {
	case e.Kind == agentapi.EstimateUnknown || e.Kind == agentapi.EstimateFrom:
		out = fail(agentapi.ErrOverCap, "the price is %s, which has no upper bound, so framy cannot keep it within --max-usd %s; nothing ran", estimateText(&e), f)
	case max(e.MaxUSD, e.USD) > *f.usd+1e-9:
		out = fail(agentapi.ErrOverCap, "the run costs %s, over --max-usd %s; nothing ran. A lower --res, --duration, --effort or --count, or another model, costs less", estimateText(&e), f)
	default:
		return nil
	}
	out.Field, out.Max, out.Plan = "max_usd", f.usd, &p
	out.Hint = fmt.Sprintf("framy pick --kind %s --max-usd %s", p.Kind, f)
	return out
}

func runSetup(fs *flag.FlagSet, kind string) Runner {
	rf := addRunFlags(fs)
	o := &runOpts{}
	fs.BoolVar(&o.dryRun, "dry-run", false, "plan the run and print the plan (and the card, when this machine has not shown it); nothing runs and nothing is uploaded")
	fs.BoolVar(&o.noWait, "no-wait", false, "end once the run started, with its id; framy wait waits for it and downloads its files")
	addCapFlag(fs, &o.cap)
	fs.StringVar(&o.prompts, "prompts", "", fmt.Sprintf("a `file` of up to %d runs, or - for stdin, in place of the prompt: a prompt per line, or a JSON object per line with its prompt and what differs, as {\"prompt\": \"a fox\", \"aspect\": \"16:9\", \"ref\": \"fox.png\"}; --dry-run prices them all together", agentapi.MaxBatch))
	if kind == agentapi.KindSpeech {
		addCloneFlag(fs, rf)
		addConsentFlag(fs, &o.consent)
		addTimeFlags(fs, &o.wait)
	} else {
		fs.BoolVar(&o.deliver, "deliver", false, "send the results to your Telegram chat with framy as well, unless you turned those messages off")
		addWaitFlags(fs, &o.wait)
	}
	return func(ctx context.Context, x *Exec) (any, error) {
		return startRun(ctx, x, rf, o, kind)
	}
}

func startRun(ctx context.Context, x *Exec, rf *runFlags, o *runOpts, kind string) (any, error) {
	ctx, cancel := o.wait.begin(ctx, x)
	defer cancel()
	if o.prompts != "" {
		return startBatch(ctx, x, rf, o, kind)
	}
	prompt, err := rf.prompt(x)
	if err != nil {
		return nil, err
	}
	if err := rf.complete(kind, prompt); err != nil {
		return nil, err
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
	spec, err := rf.spec(ctx, x, kind, prompt)
	if err != nil {
		return nil, err
	}
	spec.Request.Deliver = o.deliver
	metas, err := spec.quoteInputs()
	if err != nil {
		return nil, err
	}
	// What makes two runs of this command the same, before anything is
	// asked or uploaded: the key a lost answer kept, and the plan a dry run
	// showed, are found by it.
	same, err := sameRun(spec)
	if err != nil {
		return nil, err
	}
	start := client.Request{Method: http.MethodPost, Path: agentapi.PathPrefix + "runs", Auth: client.Bearer}
	rec := x.runRecord(c, start, same)
	stop := x.stopBeforeStart(rec)

	ask := spec.Request
	ask.Inputs = metas
	plan, err := x.quotePlan(ctx, c, ask)
	if err != nil {
		return nil, stop(err)
	}

	if f := o.cap.check(plan); f != nil {
		return nil, stop(f)
	}

	if o.dryRun {
		card, err := x.DryRunCard(ctx, plan.Model, plan.CardVersion)
		if err != nil {
			return nil, err
		}
		// The run of this command sends what the person was shown here.
		rec.keepShown(shownOf(plan), x.Env.Now())
		return dryRunOut{Plan: plan, Card: card}, nil
	}

	// The run sends what its dry run showed, so a payer or a price that
	// changed since is refused with the new plan instead of charged; a run
	// with no dry run sends what its own quote showed.
	shown := shownOf(plan)
	if prev, at, ok := rec.keptShown(x.Env.Now()); ok {
		if f := x.changedSince(prev, at, plan); f != nil {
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

	inputs, uploaded, err := x.uploadInputs(ctx, c, spec.Files, metas)
	if err != nil {
		return nil, stop(err)
	}
	req := spec.Request
	req.Model = plan.Model
	req.Inputs = inputs
	req.Shown = &shown
	// Added here, so the word is no part of what makes two runs the same
	// (sameRun): the run is the one its dry run showed.
	req.VoiceConsent = consent
	x.Out.progress("starting the run, " + estimateText(&plan.Estimate) + ", paid by " + payerText(plan.Payer))
	run, replayed, err := x.postRun(ctx, c, req, same)
	if err != nil {
		return nil, x.runRefused(err, uploaded)
	}
	rec.forgetShown()
	out := runOut{RunResult: agentapi.RunResult{Run: run, Files: []string{}}, replayed: replayed}
	if o.noWait {
		return out, nil
	}
	if out.replayed {
		x.Out.progress(replayedText)
	}
	// From here on the output is the lines of the wait, and a failure
	// names the run to wait for, not the command, which would start
	// another.
	return x.waitRuns(ctx, c, x.Out.Stream(), []agentapi.Run{run}, dir, &o.wait)
}

// complete says what a run lacks before anything is asked: its model, and a
// prompt where no file stands for it.
func (rf *runFlags) complete(kind, prompt string) error {
	if !rf.model.set {
		f := usageError("a run needs a model: --model <id>; framy pick --kind %s suggests one", kind).hint("framy pick --kind " + kind)
		f.Field = "model"
		return f
	}
	hasSource := slices.ContainsFunc(rf.files, func(in inputFile) bool { return in.Role == agentapi.RoleSource })
	if kind == agentapi.KindSpeech && strings.TrimSpace(prompt) == "" && !hasSource {
		f := usageError("a voice run needs the text to read, as the argument or with --prompt-file <path|-> (or --source for voice tools)")
		f.Field = "prompt"
		return f
	}
	if strings.TrimSpace(prompt) == "" && len(rf.files) == 0 {
		f := usageError("a run needs a prompt, as the argument or with --prompt-file; only a run with an input file (an edit, an upscale) may go without one")
		f.Field = "prompt"
		return f
	}
	return nil
}

const replayedText = "the same command started this run before; nothing new started"

// addConsentFlag declares --voice-consent.
func addConsentFlag(fs *flag.FlagSet, into *string) {
	fs.StringVar(into, "voice-consent", "", "the `version` of the consent wording the person confirmed, that a voice which is not the model's own (--clone, or a voice they keep), or the one in a recording or a clip given as --source, is theirs or that they may use it; the plan shows both. Never pass it without their word")
}

// consentFor is the voice_consent a run of the plan sends: none where the
// voice is the model's own, else the version given, which must be that of
// the wording the plan shows. Without it nothing is uploaded or run, and the
// failure says what to show the person. It gives no command to run next:
// the word is theirs to give, not the caller's.
func consentFor(plan agentapi.Plan, given string) (string, *Failure) {
	c := plan.Consent
	if c == nil {
		return "", nil
	}
	if given == c.ConsentVersion {
		return given, nil
	}
	f := fail(agentapi.ErrVoiceConsent, "the run speaks with a voice that is not the model's own, or works on a recording or a clip of someone's voice, which needs the person's word. Show them: %q Only once they confirm it, run the command again with --voice-consent %s",
		c.ConsentText, c.ConsentVersion).with("consent_version", c.ConsentVersion).with("consent_text", c.ConsentText)
	f.Plan, f.noHint = &plan, true
	return "", f
}

// quotePlan quotes ask and gives the plan. A plan the server would refuse
// is that refusal, with the plan, and nothing is run or uploaded.
func (x *Exec) quotePlan(ctx context.Context, c *client.Client, ask agentapi.RunRequest) (agentapi.Plan, error) {
	x.Out.progress("quoting")
	var q agentapi.Quote
	err := c.Do(ctx, client.Request{Method: http.MethodPost, Path: agentapi.PathPrefix + "quote", Auth: client.Bearer,
		Body: agentapi.QuoteRequest{RunRequest: ask}, Idempotent: true}, &q)
	if err != nil {
		return agentapi.Plan{}, x.withModelHint(err, ask.Model)
	}
	normQuote(&q)
	plan := q.Plan
	if plan.Refusal != nil {
		// The run would be refused as it is: nothing runs and nothing is
		// uploaded, a dry run included, and the plan says what to change.
		f := x.failure(&client.Error{Code: plan.Refusal.Code, Message: plan.Refusal.Message, API: *plan.Refusal})
		f.Plan = &plan
		return agentapi.Plan{}, f
	}
	if plan.Model == "" {
		return agentapi.Plan{}, fail(agentapi.ErrBadResponse, "the quote named no model")
	}
	return plan, nil
}

// postRun starts a run with an Idempotency-Key kept by same, or by the
// request's own body when same is nil (Exec.OnceBy, Exec.Once). A run
// started before by the same key comes back without its plan: replayed.
func (x *Exec) postRun(ctx context.Context, c *client.Client, req agentapi.RunRequest, same any) (run agentapi.Run, replayed bool, err error) {
	var runs agentapi.Runs
	hreq := client.Request{Method: http.MethodPost, Path: agentapi.PathPrefix + "runs", Auth: client.Bearer, Body: req}
	if same == nil {
		err = x.Once(ctx, c, hreq, &runs)
	} else {
		err = x.OnceBy(ctx, c, hreq, same, &runs)
	}
	if err != nil {
		return agentapi.Run{}, false, err
	}
	if len(runs.Runs) != 1 || runs.Runs[0].ID <= 0 {
		return agentapi.Run{}, false, fail(agentapi.ErrBadResponse, "POST runs answered %d runs, not the one it started", len(runs.Runs))
	}
	run = runs.Runs[0]
	normRun(&run)
	return run, run.Plan == nil, nil
}

// shownOf is what a plan shows the person: who pays and the price.
func shownOf(p agentapi.Plan) agentapi.Shown {
	return agentapi.Shown{Source: p.Payer.Source, Offer: p.Payer.Offer, Last4: p.Payer.Last4, USD: p.Estimate.Shown}
}

// stopBeforeStart is how a run stops before POST runs. When a key of this
// command is kept, an earlier run of it lost its answer and may have
// started: a refusal now (no key that can pay, say) is no proof that nothing runs, so the message says so and the hint is
// framy jobs --running, before anything else is tried.
func (x *Exec) stopBeforeStart(rec runRecord) func(error) error {
	made, kept := rec.keptKey(x.Env.Now())
	return func(err error) error {
		if !kept {
			return err
		}
		f := x.failure(err)
		f.Message += fmt.Sprintf("; the same command lost its answer at %s and may have started a run then", made.UTC().Format(time.RFC3339))
		f.Hint = "framy jobs --running"
		return f
	}
}

// changedSince refuses a run whose quote no longer shows what its dry run
// showed at at, as the server would (payer_changed, price_changed), before
// anything is uploaded: another payer, or a price whose label went up.
func (x *Exec) changedSince(prev agentapi.Shown, at time.Time, plan agentapi.Plan) *Failure {
	when := at.UTC().Format(time.RFC3339)
	var f *Failure
	switch now := shownOf(plan); {
	case now.Source != prev.Source || now.Offer != prev.Offer || now.Last4 != prev.Last4:
		f = fail(agentapi.ErrPayerChanged, "the run would now be paid by %s, not by %s as its dry run showed at %s; show the person the new plan",
			payerText(plan.Payer), payerText(agentapi.Payer{Source: prev.Source, Offer: prev.Offer, Last4: prev.Last4}), when)
	case plan.Estimate.Kind != agentapi.EstimateUnknown &&
		now.USD > prev.USD && usd(now.USD) != usd(prev.USD):
		f = fail(agentapi.ErrPriceChanged, "the price is now %s, higher than the %s its dry run showed at %s; show the person the new plan",
			plan.Estimate.Label, usd(prev.USD), when)
	default:
		return nil
	}
	f.Plan = &plan
	f.Hint = x.dryRunHint(nil)
	return f
}

// runRefused is POST runs refused. A plan that changed since it was shown
// (payer_changed, price_changed) carries the new plan, and the hint is the
// same command as a dry run: it shows the plan as it is now and keeps it
// as the one the run then sends, so the command itself is never the way
// past the person. When files went up for the run, the hint names them by
// their ids, so they do not go up again and the quote prices them as they
// are: a clip whose length the CLI could not read is priced exactly only
// once framy has it.
func (x *Exec) runRefused(err error, uploaded uploads) error {
	var ce *client.Error
	if !errors.As(err, &ce) {
		return err
	}
	switch ce.Code {
	case agentapi.ErrPriceChanged, agentapi.ErrPayerChanged:
	default:
		return err
	}
	f := x.failure(err)
	f.Hint = x.dryRunHint(uploaded)
	if len(uploaded) > 0 {
		f.Message += "; the files are uploaded, and the command in the hint names them by id"
	}
	return f
}

// dryRunHint is this command as a dry run, with the files uploaded for it
// named by their ids.
func (x *Exec) dryRunHint(uploaded uploads) string {
	args := replayArgs(withUploads(x.Env.Args, uploaded), x.stdinPrompt)
	at := len(args)
	for i, a := range args {
		if a == "--" {
			at = i
			break
		}
	}
	args = append(args[:at:at], append([]string{"--dry-run"}, args[at:]...)...)
	return "framy " + shellarg.Join(x.Env.GOOS, args)
}

// withUploads is the command line with each uploaded file's path, after a
// role's flag, given as its id: --ref clip.webm is --ref @812.
func withUploads(args []string, uploaded uploads) []string {
	if len(uploaded) == 0 {
		return args
	}
	roles := map[string]bool{cloneName: true}
	for _, r := range runRoles {
		roles[flagName(r)] = true
	}
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			out = append(out, args[i:]...)
			break
		}
		name, value, inline := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") || !roles[name] {
			out = append(out, a)
			continue
		}
		if !inline {
			out = append(out, a)
			if i+1 < len(args) {
				i++
				out = append(out, idOr(args[i], uploaded))
			}
			continue
		}
		out = append(out, a[:len(a)-len(value)]+idOr(value, uploaded))
	}
	return out
}

func idOr(path string, uploaded uploads) string {
	if id, ok := uploaded[path]; ok {
		return fmt.Sprintf("@%d", id)
	}
	return path
}

// sameRun is what makes two runs of a command the same for its
// Idempotency-Key (Exec.OnceBy): the request as the command line gave it,
// a model as named and a file by its path, size and time of change, never
// by the id of an upload made for this run, nor by what the plan showed.
func sameRun(spec runSpec) (any, error) {
	type fileKey struct {
		Role    string    `json:"role"`
		Path    string    `json:"path,omitempty"`
		Bytes   int64     `json:"bytes,omitempty"`
		ModTime time.Time `json:"mod_time,omitzero"`
		File    int64     `json:"file,omitempty"`
	}
	files := make([]fileKey, 0, len(spec.Files))
	for _, in := range spec.Files {
		if in.Path == "" {
			files = append(files, fileKey{Role: in.Role, File: in.File})
			continue
		}
		abs, err := filepath.Abs(in.Path)
		if err != nil {
			abs = in.Path
		}
		info, err := os.Stat(in.Path)
		if err != nil {
			return nil, usageError("--%s %s: %v", in.Role, in.Path, err)
		}
		files = append(files, fileKey{Role: in.Role, Path: abs, Bytes: info.Size(), ModTime: info.ModTime().UTC()})
	}
	return struct {
		Request agentapi.RunRequest `json:"request"`
		Files   []fileKey           `json:"files"`
	}{spec.Request, files}, nil
}

// normRun keeps the lists of a run from being null.
func normRun(r *agentapi.Run) {
	r.Jobs = list(r.Jobs)
	if r.Plan != nil {
		normPlan(r.Plan)
	}
}

// dryRunOut is a dry run as framy image and framy video print it: the plan,
// and the card when this machine has not shown it, which counts as shown
// once the output is written (gate.go).
type dryRunOut agentapi.DryRun

func (d dryRunOut) printedCards() []*agentapi.Card {
	if d.Card == nil {
		return nil
	}
	return []*agentapi.Card{d.Card}
}

func (d dryRunOut) writeText(w io.Writer) {
	writePlanText(w, d.Plan)
	if d.Card != nil {
		fmt.Fprintln(w, "\nThis machine has not shown the card of the model; here it is whole:")
		fmt.Fprintln(w)
		writeCardText(w, d.Card)
	}
	if d.Runs > 1 {
		fmt.Fprintf(w, "\nit would start %d runs, each with a seed of its own; the price above is of all of them\n", d.Runs)
	}
	fmt.Fprintln(w, "\nnothing ran: this was a dry run")
}

// runOut is a run as framy prints it: the run, and the local paths of its
// files; as JSON, agentapi.RunResult.
type runOut struct {
	agentapi.RunResult
	// replayed: the same command started the run before, and this one
	// started nothing.
	replayed bool
}

func (r runOut) writeText(w io.Writer) {
	writeRunText(w, r.RunResult)
	if r.replayed {
		fmt.Fprintln(w, replayedText)
	}
}

// writeRunText writes a run for a person: what it is and how it stands,
// who pays or paid and how much, its files and its page.
func writeRunText(w io.Writer, rr agentapi.RunResult) {
	r := rr.Run
	model := orDefault(r.Request.Model, "a model")
	if r.Plan != nil && r.Plan.Model != "" {
		model = r.Plan.Model
	}
	fmt.Fprintf(w, "run %d, %s: %s\n", r.ID, model, runStateText(r))
	switch {
	case r.Charge != nil:
		fmt.Fprintf(w, "paid: %s\n", chargeText(*r.Charge))
	case r.Plan != nil:
		fmt.Fprintf(w, "will be paid by %s, %s\n", payerText(r.Plan.Payer), estimateText(&r.Plan.Estimate))
	}
	if r.Error != nil {
		fmt.Fprintf(w, "error: %s (%s)\n", r.Error.Message, r.Error.Code)
	}
	// The sheet comes first: it is what to look at first.
	if rr.Sheet != "" {
		fmt.Fprintf(w, "sheet: %s\n", rr.Sheet)
	}
	for i, f := range rr.Files {
		line := "  " + f
		if len(rr.Files) == len(r.Results) && r.Results[i].Name != "" {
			line += "  (" + r.Results[i].Name + ")"
		}
		fmt.Fprintln(w, line)
	}
	if rr.Joined != "" {
		fmt.Fprintf(w, "  %s (joined with the video it goes on from)\n", rr.Joined)
	}
	if r.URL != "" {
		fmt.Fprintf(w, "page: %s\n", r.URL)
	}
}

// runStateText is a run's status in words, with its jobs while there are
// several going.
func runStateText(r agentapi.Run) string {
	t := orDefault(r.Status, "unknown")
	if n := len(r.Jobs); n > 1 && !ended(r) {
		ended := 0
		for _, j := range r.Jobs {
			if j.Status != agentapi.StatusQueued && j.Status != agentapi.StatusRunning {
				ended++
			}
		}
		t += fmt.Sprintf(", %d of %d jobs ended", ended, n)
	}
	if n := len(r.Results); n > 0 {
		t += ", " + plural(n, "result")
	}
	return t
}

// chargeText is who paid and how much, as the run's charge says it.
func chargeText(ch agentapi.Charge) string {
	if ch.Free {
		// A past run of the free allowance framy had.
		return orDefault(ch.Label, "free")
	}
	who := orDefault(ch.Source, "the provider")
	if ch.Last4 != "" {
		who += ", key ..." + ch.Last4
	}
	label := ch.Label
	if label == "" && ch.USD != nil {
		label = usd(*ch.USD)
	}
	return who + ", " + orDefault(label, "cost not known")
}
