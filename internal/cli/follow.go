// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/shellarg"
)

// Waiting for runs (docs/agents.md, Runs and Output): framy wait, and a run
// of framy image or framy video without --no-wait.
//
// The runs are followed on one stream, GET events?ids=, which sends each
// run whole at once and on every change, and ends once every run on it has
// ended. A stream that ends with runs still going (framy restarted) is
// opened again. When the person holds every stream they may
// (too_many_streams), or the stream cannot be had, the runs are asked of
// GET runs?ids= every few seconds instead. Each change is a run line; a
// heartbeat line with the runs not yet through (going, or their files
// downloading) comes every 30 s; and each run's files are downloaded as
// soon as it ends, into --out, while the others are still followed. A
// stream silent for longer than twice the server's ping is a connection
// that died on the way, and is opened again.
//
// The whole command keeps to --timeout. When it is over and runs go on, or
// their files did not all come, the result is wait_timeout (exit 7) with
// those runs, and framy wait on them is safe to run again: a file already
// downloaded whole is not fetched twice, and one cut off goes on from
// where it stopped.

const (
	// DefaultWait is --timeout of a command that waits: under the 120 s
	// Claude Code's shell gives a command.
	DefaultWait = 100 * time.Second
	// pollEvery is how often the runs are asked when there is no stream.
	pollEvery = 3 * time.Second
	// reopenPause is the wait before a stream that ended early is opened
	// again, and earlyEnds how many such ends in a row turn to polling.
	reopenPause = time.Second
	earlyEnds   = 3
	// maxEvent bounds one event of the stream.
	maxEvent = 8 << 20
	// streamIdle is how long a stream may be silent: the server pings
	// after 30 s without an event.
	streamIdle = 70 * time.Second
)

// ended says a run will not change any more: done, partial, failed or
// cancelled, or a status this CLI does not know with a time it finished.
func ended(r agentapi.Run) bool {
	switch r.Status {
	case agentapi.StatusDone, agentapi.StatusPartial, agentapi.StatusFailed, agentapi.StatusCancelled:
		return true
	case agentapi.StatusQueued, agentapi.StatusRunning, "":
		return false
	}
	return r.FinishedAt != nil
}

// waitOpts are the flags of a command that waits, and when it must end.
type waitOpts struct {
	timeout time.Duration
	out     string
	// The sheet flags (addSheetFlags), and what outDir made of them:
	// sheet is nil for --sheet none and for a command with no sheet.
	sheetFlags   bool
	sheetNone    string
	sheetFrames  int
	sheetDensity string
	sheet        *sheetSpec
	// deadline is when the wait ends, by Env.Now: the start of the
	// command and its --timeout.
	deadline time.Time
}

// addWaitFlags declares --timeout, --out and the sheet flags.
func addWaitFlags(fs *flag.FlagSet, o *waitOpts) {
	addTimeFlags(fs, o)
	addSheetFlags(fs, o)
}

// addTimeFlags declares --timeout and --out, for a command whose results
// have no sheet (framy speech).
func addTimeFlags(fs *flag.FlagSet, o *waitOpts) {
	durationFlag(fs, &o.timeout, "timeout", DefaultWait, "how long the command may take, in seconds (100, or 90s, 2m); the runs go on after it, and framy wait waits again; a longer one needs a longer timeout of your shell")
	fs.StringVar(&o.out, "out", "", "the `folder` the files go into (default: framy config's out, ./framy-out)")
}

// begin bounds ctx by --timeout, from now.
func (o *waitOpts) begin(ctx context.Context, x *Exec) (context.Context, context.CancelFunc) {
	o.deadline = x.Env.Now().Add(o.timeout)
	return context.WithTimeout(ctx, o.timeout)
}

// outDir is --out, else framy config's out, once it is known to take
// files (writable): a command that waits finds it before it starts or asks
// anything, so a config.json it cannot read, or a folder the files cannot
// go into, stops it before a run is paid. It reads the sheet flags too, so
// a flag that is wrong stops a run there as well.
func (x *Exec) outDir(o *waitOpts) (string, error) {
	var err error
	if o.sheet, err = x.sheetFor(o); err != nil {
		return "", err
	}
	dir, err := x.outFolder(o)
	if err != nil {
		return "", err
	}
	if err := writable(dir); err != nil {
		return "", folderFailure(dir, err)
	}
	return dir, nil
}

// outFolder is --out, else framy config's out.
func (x *Exec) outFolder(o *waitOpts) (string, error) {
	if o.out != "" {
		return o.out, nil
	}
	s, err := x.Settings()
	if err != nil {
		return "", err
	}
	return s.Out(), nil
}

// writable says files can go into dir: dir, or the nearest folder above it
// that is there, takes a file. Nothing is made, so a run refused leaves no
// folder behind.
func writable(dir string) error {
	at := filepath.Clean(dir)
	for {
		info, err := os.Stat(at)
		if err == nil {
			if !info.IsDir() {
				return fmt.Errorf("%s is not a folder", at)
			}
			break
		}
		up := filepath.Dir(at)
		if !errors.Is(err, fs.ErrNotExist) || up == at {
			return err
		}
		at = up
	}
	f, err := os.CreateTemp(at, ".framy-*.probe")
	if err != nil {
		return err
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		os.Remove(name)
		return err
	}
	return os.Remove(name)
}

// folderFailure is a folder the files cannot go into. The same folder again
// fails the same way, so the message asks for another, the field is out,
// and a hint to wait again leaves --out out.
func folderFailure(dir string, err error) *Failure {
	f := fail(agentapi.ErrLocal, "the folder %s cannot take the files: %v; give another folder with --out", dir, err)
	f.Field = "out"
	return f
}

// cutOff says a download failed because the command's time ran out.
func cutOff(ctx context.Context, err error) bool {
	return err != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded))
}

// follower follows runs until they end or the time is up.
type follower struct {
	x   *Exec
	c   *client.Client
	s   *Stream
	ids []int64

	mu   sync.Mutex
	runs map[int64]agentapi.Run
	got  map[int64]*fetched

	queue chan agentapi.Run
	busy  sync.WaitGroup
}

// fetched is what the download of a run's files gave; cut, a download the
// command's time ran out on.
type fetched struct {
	files  []string
	joined string
	err    error
	cut    bool
	// sheet is the run's contact sheet; sheetErr why it could not be had.
	sheet    *madeSheet
	sheetErr error
}

// waitRuns follows runs, given as they are now, and gives each with its
// files. It writes the lines of the wait on s. The error, when not nil, is
// a Failure that carries every run with its files: wait_timeout with the
// runs still going or not all downloaded, a download that failed, or the
// code of the first job that failed. Its hint is framy wait on the runs it
// is about, unless its code has a hint of its own.
func (x *Exec) waitRuns(ctx context.Context, c *client.Client, s *Stream, runs []agentapi.Run, dir string, o *waitOpts) ([]agentapi.RunResult, error) {
	w := &follower{x: x, c: c, s: s, runs: map[int64]agentapi.Run{}, got: map[int64]*fetched{},
		queue: make(chan agentapi.Run, len(runs))}
	for _, r := range runs {
		if !slices.Contains(w.ids, r.ID) {
			w.ids = append(w.ids, r.ID)
		}
	}
	// The downloads go on beside the wait, one run at a time. The sheets
	// are drawn beside the downloads, one at a time, by a goroutine of
	// their own: a sheet that is still being drawn holds up no run's files.
	done := make(chan struct{})
	sheets := make(chan agentapi.Run, len(runs))
	sheeted := make(chan struct{})
	go func() {
		defer close(sheeted)
		for r := range sheets {
			sh, err := x.runSheet(ctx, c, r, dir, o.sheet)
			w.mu.Lock()
			g := w.got[r.ID]
			g.sheet, g.sheetErr = sh, err
			w.mu.Unlock()
			w.busy.Done()
		}
	}()
	go func() {
		defer close(done)
		for r := range w.queue {
			files, joined, err := x.fetchRun(ctx, c, r, dir)
			w.mu.Lock()
			w.got[r.ID] = &fetched{files: files, joined: joined, err: err, cut: cutOff(ctx, err)}
			w.mu.Unlock()
			if err == nil && o.sheet != nil && sheetable(r) {
				// Counted before this run's download is done, so the wait
				// below does not end between the two.
				w.busy.Add(1)
				sheets <- r
			}
			w.busy.Done()
		}
	}()
	for _, r := range runs {
		w.update(r)
	}
	stop := x.startHeartbeat(s, w.pending)
	stopErr, lastErr := w.follow(ctx, o.deadline)
	// Every run that ended has its download queued: let them finish, with
	// heartbeats on while a large file comes.
	w.busy.Wait()
	stop()
	close(w.queue)
	<-done
	close(sheets)
	<-sheeted
	return w.result(ctx, stopErr, lastErr, o)
}

// update takes a run as it is now: a line when it changed, and its download
// once it ended.
func (w *follower) update(r agentapi.Run) {
	normRun(&r)
	w.mu.Lock()
	prev, had := w.runs[r.ID]
	if !slices.Contains(w.ids, r.ID) || had && (ended(prev) || r.Seq < prev.Seq) {
		// A run not asked about, one that ended, or an older state than
		// the one known, as a stream opened again sends.
		w.mu.Unlock()
		return
	}
	// The run comes again without its plan; the first one keeps it.
	if r.Plan == nil && had {
		r.Plan = prev.Plan
	}
	w.runs[r.ID] = r
	changed := !had || r.Seq != prev.Seq || r.Status != prev.Status
	end := ended(r)
	if end {
		w.busy.Add(1)
	}
	w.mu.Unlock()
	if changed {
		w.s.Run(r, runLineText(r))
	}
	if end {
		w.queue <- r
	}
}

// runLineText is a run's line for a person.
func runLineText(r agentapi.Run) string {
	t := fmt.Sprintf("run %d: %s", r.ID, runStateText(r))
	if r.Error != nil && ended(r) {
		t += fmt.Sprintf(": %s (%s)", r.Error.Message, r.Error.Code)
	}
	return t
}

// pending are the runs not yet through, in order: going, or ended with
// their files not yet downloaded.
func (w *follower) pending() []int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []int64
	for _, id := range w.ids {
		if r, ok := w.runs[id]; !ok || !ended(r) || w.got[id] == nil {
			out = append(out, id)
		}
	}
	return out
}

// going are the runs that have not ended, in order.
func (w *follower) going() []int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []int64
	for _, id := range w.ids {
		if r, ok := w.runs[id]; !ok || !ended(r) {
			out = append(out, id)
		}
	}
	return out
}

// follow reads the runs until all have ended, the time is up, or an error
// that waiting would not mend, which it gives as stop. last is the error of
// the last ask when that failed: the time ran out with framy or the network
// down.
func (w *follower) follow(ctx context.Context, deadline time.Time) (stop, last error) {
	polling := false
	early := 0
	over := func() bool { return ctx.Err() != nil || !w.x.Env.Now().Before(deadline) }
	for {
		going := w.going()
		if len(going) == 0 {
			return nil, nil
		}
		if over() {
			return nil, last
		}
		var err error
		if polling {
			err = w.poll(ctx, going)
		} else {
			err = w.stream(ctx, going, deadline)
		}
		switch {
		case ctx.Err() != nil:
			return nil, last
		case err == nil:
			last = nil
		case transient(err):
			// Too many streams, framy restarting, the network: the runs
			// are asked instead, until the time is up.
			last, polling = err, true
		default:
			return err, last
		}
		if len(w.going()) == 0 {
			return nil, nil
		}
		if over() {
			return nil, last
		}
		pause := pollEvery
		if !polling {
			// The stream ended with runs going: framy restarted, or the
			// connection died on the way.
			if early++; early >= earlyEnds {
				polling = true
			}
			pause = reopenPause
		}
		if err := w.x.Env.Sleep(ctx, pause); err != nil {
			return nil, last
		}
	}
}

// transient says waiting a little mends err: exit 6, framy or the network
// busy or down, too many streams included.
func transient(err error) bool {
	var ce *client.Error
	return errors.As(err, &ce) && agentapi.ExitCode(ce.Code) == agentapi.ExitUnavailable
}

// stream reads GET events?ids= until it ends, is silent longer than
// Env.StreamIdle (a connection that died on the way), or the wait's time
// is up; nil is any of these.
func (w *follower) stream(ctx context.Context, ids []int64, deadline time.Time) error {
	idle := w.x.Env.StreamIdle
	if idle <= 0 {
		idle = streamIdle
	}
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var idled atomic.Bool
	timer := time.AfterFunc(idle, func() {
		idled.Store(true)
		cancel()
	})
	defer timer.Stop()
	resp, err := w.c.Open(sctx, client.Request{
		Method: http.MethodGet, Path: agentapi.PathPrefix + "events", Auth: client.Bearer,
		Query:  url.Values{"ids": {joinIDs(ids)}},
		Header: http.Header{"Accept": {"text/event-stream"}},
	})
	if err != nil {
		if idled.Load() && ctx.Err() == nil {
			return nil
		}
		return err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), maxEvent)
	var event string
	var data strings.Builder
	for sc.Scan() {
		timer.Reset(idle)
		if !w.x.Env.Now().Before(deadline) {
			return nil
		}
		line := strings.TrimSuffix(sc.Text(), "\r")
		switch {
		case line == "":
			if event == agentapi.EventRun && data.Len() > 0 {
				var r agentapi.Run
				if err := json.Unmarshal([]byte(data.String()), &r); err != nil {
					return fail(agentapi.ErrBadResponse, "a run of GET events could not be read: %v", err)
				}
				w.update(r)
			}
			event = ""
			data.Reset()
		case strings.HasPrefix(line, ":"):
			// A comment: the server's ping.
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			if data.Len() > maxEvent {
				return fail(agentapi.ErrBadResponse, "a run of GET events is over %d bytes", maxEvent)
			}
		}
	}
	switch err := sc.Err(); {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case idled.Load():
		// Silent too long: the stream is opened again.
		return nil
	case errors.Is(err, bufio.ErrTooLong):
		return fail(agentapi.ErrBadResponse, "a line of GET events is over %d bytes", maxEvent)
	default:
		return &client.Error{Code: agentapi.ErrNetwork, Message: "the stream of the runs broke: " + err.Error(), Err: err}
	}
}

// poll asks the runs once.
func (w *follower) poll(ctx context.Context, ids []int64) error {
	runs, err := getRuns(ctx, w.c, ids)
	for _, r := range runs {
		w.update(r)
	}
	return err
}

// getRuns is GET runs?ids=: the runs of the ids, an id of none of the
// person's runs left out.
func getRuns(ctx context.Context, c *client.Client, ids []int64) ([]agentapi.Run, error) {
	var runs agentapi.Runs
	err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: agentapi.PathPrefix + "runs", Auth: client.Bearer,
		Query: url.Values{"ids": {joinIDs(ids)}}}, &runs)
	return runs.Runs, err
}

// startHeartbeat writes a heartbeat with the runs pending gives every
// Env.Heartbeat, until the function it gives is called.
func (x *Exec) startHeartbeat(s *Stream, going func() []int64) (stop func()) {
	every := x.Env.Heartbeat
	if every <= 0 {
		every = heartbeat
	}
	quit := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-quit:
				return
			case <-t.C:
				if g := going(); len(g) > 0 {
					s.Heartbeat(g)
				}
			}
		}
	}()
	return func() {
		close(quit)
		<-stopped
	}
}

// result is the wait's end: every run with its files, and the failure when
// not every run is done with its files downloaded. A failure that ended the
// wait before its time and that waiting would not mend comes first; then
// the time's end with runs going or files cut off (the agent waits again,
// and the last failed ask is in the message); then a download that failed
// (waiting again fetches it); then the first run that failed.
func (w *follower) result(ctx context.Context, stopErr, lastErr error, o *waitOpts) ([]agentapi.RunResult, error) {
	w.mu.Lock()
	out := make([]agentapi.RunResult, 0, len(w.ids))
	var going, cut, unfetched []int64
	var dlErr, sheetErr error
	var failed *agentapi.Run
	for _, id := range w.ids {
		r := w.runs[id]
		rr := agentapi.RunResult{Run: r, Files: []string{}}
		if g := w.got[id]; g != nil {
			rr.Files = list(g.files)
			rr.Joined = g.joined
			if g.sheet != nil {
				rr.Sheet, rr.SheetCells = g.sheet.path, g.sheet.cells
			}
			switch {
			case g.cut:
				cut = append(cut, id)
			case g.err != nil:
				unfetched = append(unfetched, id)
				if dlErr == nil {
					dlErr = g.err
				}
			case g.sheetErr != nil:
				// Waiting again draws the sheet again, at no cost.
				unfetched = append(unfetched, id)
				if sheetErr == nil {
					sheetErr = g.sheetErr
				}
			}
		}
		switch {
		case !ended(r):
			going = append(going, id)
		case r.Status != agentapi.StatusDone && failed == nil:
			failed = &r
		}
		out = append(out, rr)
	}
	w.mu.Unlock()

	var f *Failure
	switch {
	case len(going) > 0 && errors.Is(ctx.Err(), context.Canceled):
		// The command was stopped; the runs go on.
		f = w.x.failure(ctx.Err())
		f.Hint = w.x.waitHint(going, o, true)
	case len(going) > 0 && stopErr != nil:
		f = w.x.failure(stopErr)
		f.Message += fmt.Sprintf("; %s may still be going", plural(len(going), "run"))
		f.Runs = going
		if client.IsCode(stopErr, agentapi.ErrNotFound) {
			// The runs were deleted on the way.
			f.Hint = "framy jobs"
		} else {
			w.hintWait(f, append(going, unfetched...), o)
		}
	case len(going) > 0 || len(cut) > 0:
		var msg string
		switch {
		case len(cut) == 0:
			msg = fmt.Sprintf("%s still going after %s; the runs go on, and framy wait waits again", plural(len(going), "run"), durationText(o.timeout))
		case len(going) == 0:
			msg = fmt.Sprintf("the files of %s did not all download in %s; framy wait goes on from where they stopped", plural(len(cut), "run"), durationText(o.timeout))
		default:
			msg = fmt.Sprintf("%s still going, and the files of %d more not all downloaded, after %s; framy wait waits again and goes on from where the files stopped",
				plural(len(going), "run"), len(cut), durationText(o.timeout))
		}
		if lastErr != nil {
			msg += "; the last ask failed: " + w.x.failure(lastErr).Message
		}
		f = fail(agentapi.ErrWaitTimeout, "%s", msg)
		f.Exit = agentapi.ExitWaitTimeout
		f.Runs = append(going, cut...)
		f.Hint = w.x.waitHint(append(f.Runs, unfetched...), o, !aboutFolder(dlErr))
	case dlErr != nil:
		f = w.x.failure(dlErr)
		w.hintWait(f, unfetched, o)
	case sheetErr != nil:
		f = w.x.failure(sheetErr)
		f.Message = "the contact sheet could not be had: " + f.Message
		w.hintWait(f, unfetched, o)
	case failed != nil:
		f = w.x.runFailure(*failed)
	default:
		return out, nil
	}
	f.data = out
	return nil, f
}

// hintWait makes framy wait on ids the hint of f when waiting again is what
// helps: exit 6 or 7, or a code with no hint of its own. framy login or
// framy update stays.
func (w *follower) hintWait(f *Failure, ids []int64, o *waitOpts) {
	switch f.Exit {
	case agentapi.ExitUnavailable, agentapi.ExitWaitTimeout:
	default:
		if f.Hint != "" || f.noHint {
			return
		}
	}
	f.Hint = w.x.waitHint(ids, o, f.Field != "out")
}

// aboutFolder says err is a folder the files cannot go into.
func aboutFolder(err error) bool {
	var f *Failure
	return errors.As(err, &f) && f.Code == agentapi.ErrLocal && f.Field == "out"
}

// durationText is a time as --timeout takes it.
func durationText(d time.Duration) string {
	return strconv.FormatFloat(d.Seconds(), 'f', -1, 64) + " s"
}

// runFailure is a run that ended without every result: the code of its
// first job that failed, else the run's own.
func (x *Exec) runFailure(r agentapi.Run) *Failure {
	var e *agentapi.Error
	for _, j := range r.Jobs {
		if j.Error != nil && j.Error.Code != "" {
			e = j.Error
			break
		}
	}
	if e == nil && r.Error != nil && r.Error.Code != "" {
		e = r.Error
	}
	if e == nil {
		code := agentapi.ErrCancelled
		if r.Status != agentapi.StatusCancelled {
			code = agentapi.ErrUnavailable
		}
		e = &agentapi.Error{Code: code, Message: "the run ended " + orDefault(r.Status, "without a status")}
	}
	f := x.failure(&client.Error{Code: e.Code, Message: e.Message, API: *e})
	f.Message = fmt.Sprintf("run %d ended %s: %s", r.ID, r.Status, orDefault(e.Message, e.Code))
	if r.Status == agentapi.StatusPartial {
		f.Message += fmt.Sprintf("; %s came", plural(len(r.Results), "result"))
	}
	// The command again would wait for the same end, or start the run
	// anew, which is the agent's call: no hint but a code's own.
	if f.Hint == x.commandLine() {
		f.Hint, f.noHint = "", true
	}
	if e.Code == agentapi.ErrFreeDaily && e.Instead != nil && e.Instead.Model != "" {
		f.Hint, f.noHint = x.insteadHint(e.Instead.Model), false
	}
	return f
}

// insteadHint is the next command after a free voice whose day's free
// requests are spent: the same command on the paid model named instead, as
// a dry run, since it costs money where the run that failed did not, and
// the person sees the price first. After another command, such as framy
// wait, it is the model's card. framy speech is named for its kind.
func (x *Exec) insteadHint(model string) string {
	if x.Cmd == nil || x.Cmd.Name != agentapi.KindSpeech {
		return "framy model " + model
	}
	return "framy " + shellarg.Join(x.Env.GOOS, onModel(replayArgs(x.Env.Args, x.stdinPrompt), model))
}

// onModel is a command line with --model set to model and --dry-run added,
// both before a "--" that ends the flags.
func onModel(args []string, model string) []string {
	out := make([]string, 0, len(args)+3)
	dry := false
	end := len(args)
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			end = i
			break
		}
		name, _, inline := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-"), "=")
		switch {
		case strings.HasPrefix(a, "-") && name == "model":
			if !inline {
				i++
			}
			continue
		case strings.HasPrefix(a, "-") && name == "dry-run":
			dry = true
		}
		out = append(out, a)
	}
	out = append(out, "--model", model)
	if !dry {
		out = append(out, "--dry-run")
	}
	return append(out, args[end:]...)
}

// waitHint is framy wait on ids, with --timeout as this command had it,
// and --out too unless out is false: the folder could not take the files.
func (x *Exec) waitHint(ids []int64, o *waitOpts, out bool) string {
	args := []string{"wait"}
	var seen []int64
	for _, id := range ids {
		if !slices.Contains(seen, id) {
			seen = append(seen, id)
			args = append(args, strconv.FormatInt(id, 10))
		}
	}
	if out && o.out != "" {
		args = append(args, "--out", o.out)
	}
	if x.IsSet("timeout") {
		args = append(args, "--timeout", strconv.FormatFloat(o.timeout.Seconds(), 'f', -1, 64))
	}
	if o.sheetFlags {
		if x.IsSet("sheet") {
			args = append(args, "--sheet", o.sheetNone)
		}
		if x.IsSet("sheet-frames") {
			args = append(args, "--sheet-frames", strconv.Itoa(o.sheetFrames))
		}
		if x.IsSet("sheet-density") {
			args = append(args, "--sheet-density", o.sheetDensity)
		}
	}
	return "framy " + shellarg.Join(x.Env.GOOS, args)
}

func joinIDs(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ",")
}

// runsText are the runs of a command that waited, for a person.
type runsText []agentapi.RunResult

func (rs runsText) writeText(w io.Writer) {
	for i, rr := range rs {
		if i > 0 {
			fmt.Fprintln(w)
		}
		writeRunText(w, rr)
	}
}
