// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
)

// framy wait, framy get, framy jobs and framy cancel (docs/agents.md, Runs):
// the runs a person has, whichever surface started them.

var waitCmd = &Command{
	Name:    "wait",
	Summary: "Wait for runs to end and download their files; safe to run again",
	Usage:   "framy wait <run>... [--timeout <seconds>] [--out <folder>]",
	Example: "framy wait 812 813",
	MinArgs: 1,
	MaxArgs: agentapi.MaxRunIDs,
	// It only reads and downloads.
	Repeat: true,
	Budget: Unbounded,
	Setup: func(fs *flag.FlagSet) Runner {
		o := &waitOpts{}
		addWaitFlags(fs, o)
		return func(ctx context.Context, x *Exec) (any, error) {
			return waitCommand(ctx, x, o)
		}
	},
}

func waitCommand(ctx context.Context, x *Exec, o *waitOpts) (any, error) {
	ids, err := runIDs(x.Args)
	if err != nil {
		return nil, err
	}
	ctx, cancel := o.begin(ctx, x)
	defer cancel()
	c, err := x.SignedIn()
	if err != nil {
		return nil, err
	}
	dir, err := x.outDir(o)
	if err != nil {
		return nil, err
	}
	runs, err := getRuns(ctx, c, ids)
	if err != nil {
		return nil, err
	}
	if missing := missingRuns(ids, runs); len(missing) > 0 {
		f := fail(agentapi.ErrNotFound, "no run of yours has the id %s", joinIDs(missing)).hint("framy jobs")
		f.Runs = missing
		return nil, f
	}
	return x.waitRuns(ctx, c, x.Out.Stream(), runs, dir, o)
}

// runIDs reads the ids of runs, each once.
func runIDs(args []string) ([]int64, error) {
	var ids []int64
	for _, a := range args {
		id, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(a), "#"), 10, 64)
		if err != nil || id <= 0 {
			return nil, usageError("%q is not a run's id; a run's id is a whole number, as 812", a)
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// missingRuns are the ids no run has: a run answers to its own id and to
// each of its jobs'.
func missingRuns(ids []int64, runs []agentapi.Run) []int64 {
	var out []int64
	for _, id := range ids {
		found := slices.ContainsFunc(runs, func(r agentapi.Run) bool {
			return r.ID == id || slices.ContainsFunc(r.Jobs, func(j agentapi.Job) bool { return j.ID == id })
		})
		if !found {
			out = append(out, id)
		}
	}
	return out
}

var getCmd = &Command{
	Name:    "get",
	Summary: "A run's state, who paid and what it cost, and its files into --out",
	Usage:   "framy get <run> [--out <folder>]",
	Example: "framy get 812",
	MinArgs: 1,
	MaxArgs: 1,
	Repeat:  true,
	Setup: func(fs *flag.FlagSet) Runner {
		o := &waitOpts{}
		fs.StringVar(&o.out, "out", "", "the `folder` the files go into (default: framy config's out, ./framy-out)")
		return func(ctx context.Context, x *Exec) (any, error) {
			return getCommand(ctx, x, o)
		}
	},
}

// getCommand is framy get: the run, and its files. A download that failed
// gives the run with the error, as a wait does; one the command's time ran
// out on is wait_timeout, and framy get again goes on from where it
// stopped.
func getCommand(ctx context.Context, x *Exec, o *waitOpts) (any, error) {
	ids, err := runIDs(x.Args)
	if err != nil {
		return nil, err
	}
	c, err := x.SignedIn()
	if err != nil {
		return nil, err
	}
	// Found before anything is asked: a config.json it cannot read stops
	// it here. The folder is made only for a run with files.
	dir, err := x.outFolder(o)
	if err != nil {
		return nil, err
	}
	var r agentapi.Run
	if err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: runPath(ids[0], ""), Auth: client.Bearer}, &r); err != nil {
		return nil, err
	}
	normRun(&r)
	files, joined, err := x.fetchRun(ctx, c, r, dir)
	out := runOut{RunResult: agentapi.RunResult{Run: r, Files: list(files), Joined: joined}}
	if err == nil {
		return out, nil
	}
	if cutOff(ctx, err) {
		f := fail(agentapi.ErrWaitTimeout, "the files of run %d did not all download in the time the command has; framy get again goes on from where they stopped", r.ID)
		f.Runs = []int64{r.ID}
		err = f
	}
	f := x.failure(err)
	f.data = out
	return nil, f
}

// runPath is the route of a run, and of what follows it.
func runPath(id int64, rest string) string {
	return agentapi.PathPrefix + "runs/" + strconv.FormatInt(id, 10) + rest
}

var cancelCmd = &Command{
	Name:    "cancel",
	Summary: "Cancel a run's queued jobs; a job that started runs to its end",
	Usage:   "framy cancel <run>",
	Example: "framy cancel 812",
	MinArgs: 1,
	MaxArgs: 1,
	// Cancelling twice cancels nothing more.
	Repeat: true,
	Setup: func(fs *flag.FlagSet) Runner {
		return func(ctx context.Context, x *Exec) (any, error) {
			ids, err := runIDs(x.Args)
			if err != nil {
				return nil, err
			}
			c, err := x.SignedIn()
			if err != nil {
				return nil, err
			}
			var r agentapi.Run
			err = c.Do(ctx, client.Request{Method: http.MethodPost, Path: runPath(ids[0], "/cancel"), Auth: client.Bearer, Idempotent: true}, &r)
			if client.IsCode(err, agentapi.ErrJobRunning) {
				// Nothing queued is left. A cancel before (the agent's, or
				// this one's own whose answer was lost) may have cancelled
				// what was: then the cancel is done.
				var now agentapi.Run
				if gerr := c.Do(ctx, client.Request{Method: http.MethodGet, Path: runPath(ids[0], ""), Auth: client.Bearer}, &now); gerr == nil &&
					slices.ContainsFunc(now.Jobs, func(j agentapi.Job) bool { return j.Status == agentapi.StatusCancelled }) {
					normRun(&now)
					return cancelOut{RunResult: agentapi.RunResult{Run: now, Files: []string{}}}, nil
				}
				f := x.failure(err)
				f.Hint = "framy wait " + strconv.FormatInt(ids[0], 10)
				return nil, f
			}
			if err != nil {
				return nil, err
			}
			normRun(&r)
			return cancelOut{RunResult: agentapi.RunResult{Run: r, Files: []string{}}}, nil
		}
	},
}

// cancelOut is a run after framy cancel.
type cancelOut struct{ agentapi.RunResult }

func (c cancelOut) writeText(w io.Writer) {
	writeRunText(w, c.RunResult)
	running := 0
	for _, j := range c.Run.Jobs {
		if j.Status == agentapi.StatusRunning {
			running++
		}
	}
	if running > 0 {
		fmt.Fprintf(w, "running before the cancel, so they end on their own: %s\n", plural(running, "job"))
	}
}

var jobsCmd = &Command{
	Name:    "jobs",
	Summary: "Your recent runs, newest first, from every surface; --running for those not ended",
	Usage:   "framy jobs [--running | --status <status>] [--limit <n>] [--before <run>] [--full]",
	Example: "framy jobs --running",
	Repeat:  true,
	Setup: func(fs *flag.FlagSet) Runner {
		running := fs.Bool("running", false, "only runs that are queued or running")
		status := fs.String("status", "", "only runs of this `status`: queued, running, done, partial, failed, cancelled")
		limit := fs.Int("limit", defaultJobs, fmt.Sprintf("how many runs, 1 to %d", maxJobs))
		before := fs.Int64("before", 0, "the runs before this `run`: the before of the last page")
		full := fs.Bool("full", false, "the runs whole, with their fields, files and jobs, as framy get gives one")
		return func(ctx context.Context, x *Exec) (any, error) {
			if *running && *status != "" {
				return nil, usageError("--running and --status do not go together")
			}
			if *limit < 1 || *limit > maxJobs {
				f := usageError("--limit is 1 to %d", maxJobs)
				f.Field = "limit"
				return nil, f
			}
			if x.IsSet("before") && *before <= 0 {
				f := usageError("--before is a run's id, the before of the last page")
				f.Field = "before"
				return nil, f
			}
			c, err := x.SignedIn()
			if err != nil {
				return nil, err
			}
			if !*running {
				page, err := listRuns(ctx, c, *status, *limit, *before)
				if err != nil {
					return nil, err
				}
				return jobsOut{page, *full}, nil
			}
			page, err := runningRuns(ctx, c, *limit, *before)
			if err != nil {
				return nil, err
			}
			return jobsOut{page, *full}, nil
		}
	},
}

// The pages of framy jobs, as the server's.
const (
	defaultJobs = 20
	maxJobs     = 50
)

// listRuns is a page of GET runs?status=&limit=&before=.
func listRuns(ctx context.Context, c *client.Client, status string, limit int, before int64) (agentapi.Runs, error) {
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if status != "" {
		q.Set("status", status)
	}
	if before > 0 {
		q.Set("before", strconv.FormatInt(before, 10))
	}
	var page agentapi.Runs
	err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: agentapi.PathPrefix + "runs", Auth: client.Bearer, Query: q}, &page)
	page.Runs = list(page.Runs)
	for i := range page.Runs {
		normRun(&page.Runs[i])
	}
	return page, err
}

// runningRuns is a page of the runs queued or running: a page of each,
// merged newest first. Queued is asked first: a run only moves on, so one
// that starts between the two asks is in both and keeps the later state,
// where asking running first would miss it, the very run framy jobs
// --running is the hint to find after a lost answer. A page covers its runs
// down to its own before, so the merged page keeps the runs down to the
// higher of the two and the next starts there; nothing between is skipped.
func runningRuns(ctx context.Context, c *client.Client, limit int, before int64) (agentapi.Runs, error) {
	byID := map[int64]agentapi.Run{}
	var floor int64
	for _, status := range []string{agentapi.StatusQueued, agentapi.StatusRunning} {
		page, err := listRuns(ctx, c, status, limit, before)
		if err != nil {
			return agentapi.Runs{}, err
		}
		for _, r := range page.Runs {
			byID[r.ID] = r
		}
		floor = max(floor, page.Before)
	}
	all := slices.Collect(maps.Values(byID))
	slices.SortFunc(all, func(a, b agentapi.Run) int { return cmp.Compare(b.ID, a.ID) })
	out := agentapi.Runs{Runs: []agentapi.Run{}}
	for _, r := range all {
		if r.ID < floor {
			break
		}
		if len(out.Runs) == limit {
			// The page is full: the next one starts after its last run.
			out.Before = out.Runs[len(out.Runs)-1].ID
			return out, nil
		}
		out.Runs = append(out.Runs, r)
	}
	out.Before = floor
	return out, nil
}

// jobsOut is framy jobs: agentapi.RunsBrief, or agentapi.Runs with --full.
type jobsOut struct {
	agentapi.Runs
	full bool
}

func (j jobsOut) MarshalJSON() ([]byte, error) {
	if j.full {
		return json.Marshal(j.Runs)
	}
	out := agentapi.RunsBrief{Runs: []agentapi.RunBrief{}, Before: j.Before}
	for _, r := range j.Runs.Runs {
		b := agentapi.RunBrief{ID: r.ID, Status: r.Status, Kind: r.Request.Kind, Model: r.Request.Model, Prompt: clip(r.Request.Prompt, 80),
			Results: len(r.Results), CreatedAt: r.CreatedAt}
		if r.Charge != nil {
			b.Charge = chargeText(*r.Charge)
		}
		if r.Error != nil {
			b.Error = r.Error.Code
		}
		out.Runs = append(out.Runs, b)
	}
	return json.Marshal(out)
}

func (j jobsOut) writeText(w io.Writer) {
	if len(j.Runs.Runs) == 0 {
		fmt.Fprintln(w, "no runs")
	}
	for _, r := range j.Runs.Runs {
		model := orDefault(r.Request.Model, "a model")
		line := fmt.Sprintf("%d  %s  %s  %s", r.ID, r.CreatedAt.Local().Format("2006-01-02 15:04"), model, runStateText(r))
		if r.Charge != nil {
			line += "  " + chargeText(*r.Charge)
		}
		if p := clip(r.Request.Prompt, 60); p != "" {
			line += "  " + p
		}
		fmt.Fprintln(w, line)
	}
	if j.Before > 0 {
		fmt.Fprintf(w, "more: framy jobs --before %d\n", j.Before)
	}
}
