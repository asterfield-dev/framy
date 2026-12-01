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
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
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
// heartbeat line with the runs still going comes every 30 s; and each run's
// files are downloaded as soon as it ends, into --out, while the others are
// still followed.
//
// The whole command keeps to --timeout. When it is over and runs go on, the
// result is wait_timeout (exit 7) with those runs, and framy wait on them
// is safe to run again: a file already downloaded whole is not fetched
// twice.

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

// addWaitFlags declares --timeout and --out.
func addWaitFlags(fs *flag.FlagSet, o *waitOpts) {
	durationFlag(fs, &o.timeout, "timeout", DefaultWait, "how long the command may take, in seconds (100, or 90s, 2m); the runs go on after it, and framy wait waits again; a longer one needs a longer timeout of your shell")
	fs.StringVar(&o.out, "out", "", "the `folder` the files go into (default: framy config's out, ./framy-out)")
	addSheetFlags(fs, o)
}

// begin bounds ctx by --timeout, from now.
func (o *waitOpts) begin(ctx context.Context, x *Exec) (context.Context, context.CancelFunc) {
	o.deadline = x.Env.Now().Add(o.timeout)
	return context.WithTimeout(ctx, o.timeout)
}

// outDir is --out, else framy config's out, and it reads the sheet flags
// too. A command finds them before it starts or asks anything, so a flag
// that is wrong or a config.json it cannot read stops it there, before a
// paid run.
func (x *Exec) outDir(o *waitOpts) (string, error) {
	var err error
	if o.sheet, err = x.sheetFor(o); err != nil {
		return "", err
	}
	if o.out != "" {
		return o.out, nil
	}
	s, err := x.Settings()
	if err != nil {
		return "", err
	}
	return s.Out(), nil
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

// fetched is what the download of a run's files gave.
type fetched struct {
	files  []string
	joined string
	err    error
	// sheet is the run's contact sheet; sheetErr why it could not be had.
	sheet    *madeSheet
	sheetErr error
}

// waitRuns follows runs, given as they are now, and gives each with its
// files. It writes the lines of the wait on s. The error, when not nil, is
// a Failure that carries every run with its files: wait_timeout with the
// runs still going, a download that failed, or the code of the first job
// that failed. Its hint is framy wait on the runs it is about.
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
			got := &fetched{files: files, joined: joined, err: err}
			w.mu.Lock()
			w.got[r.ID] = got
			w.mu.Unlock()
			if err == nil && o.sheet != nil && len(r.Results) > 0 {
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
	stop := x.startHeartbeat(s, w.going)
	err := w.follow(ctx, o.deadline)
	stop()
	// Every run that ended has its download queued: let them finish.
	w.busy.Wait()
	close(w.queue)
	<-done
	close(sheets)
	<-sheeted
	return w.result(ctx, err, o)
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
// that waiting would not mend. At the time's end it gives the error of the
// last ask when that failed, else nil.
func (w *follower) follow(ctx context.Context, deadline time.Time) error {
	polling := false
	early := 0
	var last error
	for {
		going := w.going()
		if len(going) == 0 {
			return nil
		}
		if ctx.Err() != nil || !w.x.Env.Now().Before(deadline) {
			return last
		}
		var err error
		if polling {
			err = w.poll(ctx, going)
		} else {
			err = w.stream(ctx, going)
		}
		switch {
		case ctx.Err() != nil:
			return last
		case err == nil:
			last = nil
		case transient(err):
			// Too many streams, framy restarting, the network: the runs
			// are asked instead, until the time is up.
			last, polling = err, true
		default:
			return err
		}
		if len(w.going()) == 0 {
			return nil
		}
		pause := pollEvery
		if !polling {
			// The stream ended with runs going: framy restarted.
			if early++; early >= earlyEnds {
				polling = true
			}
			pause = reopenPause
		}
		if err := w.x.Env.Sleep(ctx, pause); err != nil {
			return last
		}
	}
}

// transient says waiting a little mends err: exit 6, framy or the network
// busy or down, too many streams included.
func transient(err error) bool {
	var ce *client.Error
	return errors.As(err, &ce) && agentapi.ExitCode(ce.Code) == agentapi.ExitUnavailable
}

// stream reads GET events?ids= until it ends; nil is a stream that ended.
func (w *follower) stream(ctx context.Context, ids []int64) error {
	resp, err := w.c.Open(ctx, client.Request{
		Method: http.MethodGet, Path: agentapi.PathPrefix + "events", Auth: client.Bearer,
		Query:  url.Values{"ids": {joinIDs(ids)}},
		Header: http.Header{"Accept": {"text/event-stream"}},
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	rd := bufio.NewReader(resp.Body)
	var event string
	var data strings.Builder
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return &client.Error{Code: agentapi.ErrNetwork, Message: "the stream of the runs broke: " + err.Error(), Err: err}
		}
		line = strings.TrimRight(line, "\r\n")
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

// startHeartbeat writes a heartbeat with the runs still going every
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
// not every run is done with its files downloaded. Runs still going come
// first (the agent waits again), then a download that failed (waiting
// again fetches it), then the first run that failed.
func (w *follower) result(ctx context.Context, followErr error, o *waitOpts) ([]agentapi.RunResult, error) {
	w.mu.Lock()
	out := make([]agentapi.RunResult, 0, len(w.ids))
	var going, unfetched []int64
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
		f.Hint = w.x.waitHint(going, o)
	case len(going) > 0 && followErr != nil:
		f = w.x.failure(followErr)
		f.Message += fmt.Sprintf("; %s may still be going", plural(len(going), "run"))
		f.Runs = going
		f.Hint = w.x.waitHint(append(going, unfetched...), o)
		if client.IsCode(followErr, agentapi.ErrNotFound) {
			// The runs were deleted on the way.
			f.Hint = "framy jobs"
		}
	case len(going) > 0:
		f = fail(agentapi.ErrWaitTimeout, "%s still going after %s; the runs go on, and framy wait waits again",
			plural(len(going), "run"), durationText(o.timeout))
		f.Runs = going
		f.Hint = w.x.waitHint(append(going, unfetched...), o)
	case dlErr != nil:
		f = w.x.failure(dlErr)
		f.Hint = w.x.waitHint(unfetched, o)
	case sheetErr != nil:
		f = w.x.failure(sheetErr)
		f.Message = "the contact sheet could not be had: " + f.Message
		f.Hint = w.x.waitHint(unfetched, o)
	case failed != nil:
		f = w.x.runFailure(*failed)
	default:
		return out, nil
	}
	f.data = out
	return nil, f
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
	return f
}

// waitHint is framy wait on ids, with --out and --timeout as this command
// had them.
func (x *Exec) waitHint(ids []int64, o *waitOpts) string {
	args := []string{"wait"}
	var seen []int64
	for _, id := range ids {
		if !slices.Contains(seen, id) {
			seen = append(seen, id)
			args = append(args, strconv.FormatInt(id, 10))
		}
	}
	if o.out != "" {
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
