// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/config"
)

// Contact sheets (docs/agents.md, Sheets): one picture of every result of
// a run, which an agent looks at instead of many files. A run makes one as
// its results come (framy image and video, again, vary and wait), unless
// --sheet none; framy sheet makes one by hand, of a run, of one result, or
// of files.
//
// POST sheets answers within 90 s: the sheet (201 drawn, 200 found), or
// 503 busy with Retry-After, which says to repeat the same request, which
// is free: the drawing goes on and the repeat joins it. The CLI repeats it
// until the command's own time is up. A sheet is a copy for the CLI to
// download at once: <run>.sheet.<ext> in --out, always written afresh, as
// the sheet of another density has the same name.

// maxBusyWait is the longest Retry-After a busy sheet is waited out for, as
// the client's own rule for any other request.
const maxBusyWait = time.Minute

// sheetSpec is what a sheet is asked for: the frames of a clip, and the
// density of the cells.
type sheetSpec struct {
	frames  int
	density string
}

// addSheetFlags declares --sheet, --sheet-frames and --sheet-density.
func addSheetFlags(fs *flag.FlagSet, o *waitOpts) {
	o.sheetFlags = true
	fs.StringVar(&o.sheetNone, "sheet", "", "`none` leaves out the contact sheet that comes with the run's results (default: make one)")
	fs.IntVar(&o.sheetFrames, "sheet-frames", 0, fmt.Sprintf("frames of a clip on its sheet, %d to %d (default: framy config's sheet_frames, %d)",
		agentapi.SheetFramesMin, agentapi.SheetFramesMax, agentapi.SheetFramesDefault))
	fs.StringVar(&o.sheetDensity, "sheet-density", "", "the cells of the sheet: `low` 192 px, mid 320 px or high 512 px on the long side (default: framy config's sheet_density, mid)")
}

// sheetFor reads the sheet flags of a command that waits, with framy
// config's defaults under them: nil when there is to be none. A command
// does it before it asks anything, so a flag or a config.json that is wrong
// stops it before a paid run.
func (x *Exec) sheetFor(o *waitOpts) (*sheetSpec, error) {
	if !o.sheetFlags {
		return nil, nil
	}
	if x.IsSet("sheet") {
		if !strings.EqualFold(strings.TrimSpace(o.sheetNone), "none") {
			f := usageError("--sheet takes none, to leave the sheet out, not %q; --sheet-frames and --sheet-density shape it", o.sheetNone)
			f.Field = "sheet"
			f.Allowed = []any{"none"}
			return nil, f
		}
		if x.IsSet("sheet-frames") || x.IsSet("sheet-density") {
			f := usageError("--sheet none and --sheet-frames or --sheet-density do not go together")
			f.Field = "sheet"
			return nil, f
		}
		return nil, nil
	}
	frames, density, err := x.sheetParams("sheet-frames", "sheet-density", o.sheetFrames, o.sheetDensity)
	if err != nil {
		return nil, err
	}
	return &sheetSpec{frames: frames, density: density}, nil
}

// sheetParams are the frames and the density of a sheet: the flags when
// given, else framy config's.
func (x *Exec) sheetParams(framesFlag, densityFlag string, frames int, density string) (int, string, error) {
	s, err := x.Settings()
	if err != nil {
		return 0, "", err
	}
	if !x.IsSet(framesFlag) {
		frames = s.SheetFrames()
	}
	if frames < agentapi.SheetFramesMin || frames > agentapi.SheetFramesMax {
		f := usageError("--%s is %d to %d, not %d", framesFlag, agentapi.SheetFramesMin, agentapi.SheetFramesMax, frames)
		f.Field = "sheet_frames"
		f.Min, f.Max = ptr(float64(agentapi.SheetFramesMin)), ptr(float64(agentapi.SheetFramesMax))
		return 0, "", f
	}
	if !x.IsSet(densityFlag) {
		density = s.SheetDensity()
	}
	density = strings.ToLower(strings.TrimSpace(density))
	key, _ := config.LookupKey("sheet_density")
	if !slices.Contains(key.Allowed, density) {
		f := usageError("--%s is %s, not %q", densityFlag, orList(key.Allowed), density)
		f.Field = "sheet_density"
		for _, a := range key.Allowed {
			f.Allowed = append(f.Allowed, a)
		}
		return 0, "", f
	}
	return frames, density, nil
}

// sheetName is the file name of a sheet of a type ct: stem.sheet.<ext>.
func sheetName(stem, ct string) string {
	return stem + ".sheet" + extOf(ct)
}

// madeSheet is a sheet drawn, downloaded and named.
type madeSheet struct {
	path  string
	file  agentapi.File
	cells []agentapi.SheetCell
}

// makeSheet asks for the sheet of req, waiting out busy as long as ctx
// lasts, and downloads it to dir as sheetName(stem). A link that ran out
// is had anew by the same request, which finds the sheet ready.
func (x *Exec) makeSheet(ctx context.Context, c *client.Client, req agentapi.SheetRequest, dir, stem string) (*madeSheet, error) {
	var err error
	for round := 0; round < 2; round++ {
		var sh agentapi.Sheet
		if sh, err = x.askSheet(ctx, c, req); err != nil {
			return nil, err
		}
		if sh.File.ID <= 0 {
			return nil, fail(agentapi.ErrBadResponse, "POST sheets answered with no file")
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fail(agentapi.ErrLocal, "the folder %s could not be made: %v", dir, err)
		}
		name := stem
		if name == "" {
			// A sheet of files has no run to be named by: its own id keeps
			// two apart.
			name = "sheet-" + strconv.FormatInt(sh.File.ID, 10)
		}
		path := filepath.Join(dir, sheetName(name, sh.File.ContentType))
		err = x.download(ctx, c, sh.File, path)
		if err == nil {
			cells := sh.Cells
			if cells == nil {
				cells = []agentapi.SheetCell{}
			}
			x.Out.progress("saved " + path)
			sh.File.URL = ""
			return &madeSheet{path: path, file: sh.File, cells: cells}, nil
		}
		if !staleLink(err) {
			break
		}
	}
	return nil, downloadFailure(err, "the sheet")
}

// askSheet is POST sheets, repeated while the answer is busy.
func (x *Exec) askSheet(ctx context.Context, c *client.Client, req agentapi.SheetRequest) (agentapi.Sheet, error) {
	for {
		var sh agentapi.Sheet
		// The same request again joins the drawing or finds the sheet, so
		// it may be sent again after a lost answer. One answer may take
		// the 90 s the server gives it.
		err := c.Do(ctx, client.Request{Method: http.MethodPost, Path: agentapi.PathPrefix + "sheets", Auth: client.Bearer,
			Body: req, Idempotent: true, Timeout: timeLeft(ctx)}, &sh)
		var ce *client.Error
		if !errors.As(err, &ce) || ce.Code != agentapi.ErrBusy {
			return sh, err
		}
		// A Retry-After that does not fit in the time left, or is longer than
		// a minute, is not slept through to the same end: the busy comes back
		// at once, with it, and the same command asks again at no cost.
		if ce.RetryAfter > maxBusyWait {
			return sh, ce
		}
		if dl, ok := ctx.Deadline(); ok && ce.RetryAfter > time.Until(dl) {
			return sh, ce
		}
		if serr := x.Env.Sleep(ctx, max(ce.RetryAfter, busyPause)); serr != nil {
			// The time is up with the sheet still drawn: say so, and that
			// the same command asks again at no cost.
			return sh, ce
		}
	}
}

// sheetable says a run has a result to put on a sheet: any that is not a
// sound.
func sheetable(r agentapi.Run) bool {
	return slices.ContainsFunc(r.Results, func(f agentapi.File) bool { return !strings.HasPrefix(f.ContentType, "audio/") })
}

// runSheet is the sheet of a run that ended, drawn with its results: nil
// when the run has none to show.
func (x *Exec) runSheet(ctx context.Context, c *client.Client, r agentapi.Run, dir string, s *sheetSpec) (*madeSheet, error) {
	if s == nil || !sheetable(r) {
		return nil, nil
	}
	return x.makeSheet(ctx, c, agentapi.SheetRequest{Run: r.ID, Frames: s.frames, Density: s.density}, dir, strconv.FormatInt(r.ID, 10))
}

var sheetCmd = &Command{
	Name:    "sheet",
	Summary: "A contact sheet on demand: one picture of every result of a run, of one result, or of files; cells are numbered",
	Usage:   "framy sheet <run | <run>-<n> | @<file>...> [--frames <n>] [--density low|mid|high] [--out <folder>] [--timeout <seconds>]",
	Example: "framy sheet 812 --frames 16 --density high",
	MinArgs: 1,
	MaxArgs: agentapi.SheetCellsMax,
	// A sheet is kept for 24 hours, and asking again is free.
	Repeat: true,
	Budget: Unbounded,
	Setup: func(fs *flag.FlagSet) Runner {
		o := &waitOpts{}
		var frames int
		var density string
		durationFlag(fs, &o.timeout, "timeout", DefaultWait, "how long the command may take, in seconds (100, or 90s, 2m); a sheet is drawn once, and the same command asks again at no cost")
		fs.StringVar(&o.out, "out", "", "the `folder` the sheet goes into (default: framy config's out, ./framy-out)")
		fs.IntVar(&frames, "frames", 0, fmt.Sprintf("frames of a clip, %d to %d; a run of several clips gets at most %d in all (default: framy config's sheet_frames, %d)",
			agentapi.SheetFramesMin, agentapi.SheetFramesMax, agentapi.SheetCellsMax, agentapi.SheetFramesDefault))
		fs.StringVar(&density, "density", "", "the cells: `low` 192 px, mid 320 px or high 512 px on the long side (default: framy config's sheet_density, mid)")
		return func(ctx context.Context, x *Exec) (any, error) {
			return sheetCommand(ctx, x, o, frames, density)
		}
	},
}

func sheetCommand(ctx context.Context, x *Exec, o *waitOpts, frames int, density string) (any, error) {
	target, err := parseSheetTarget(x.Args)
	if err != nil {
		return nil, err
	}
	ctx, cancel := o.begin(ctx, x)
	defer cancel()
	frames, density, err = x.sheetParams("frames", "density", frames, density)
	if err != nil {
		return nil, err
	}
	dir, err := x.outDir(o)
	if err != nil {
		return nil, err
	}
	c, err := x.SignedIn()
	if err != nil {
		return nil, err
	}
	req := agentapi.SheetRequest{Frames: frames, Density: density}
	stem := ""
	switch {
	case target.files != nil:
		req.Files = target.files
	case target.result == 0:
		req.Run = target.run
		stem = strconv.FormatInt(target.run, 10)
	default:
		// One result of a run is a file of the person's.
		var r agentapi.Run
		if err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: runPath(target.run, ""), Auth: client.Bearer}, &r); err != nil {
			return nil, x.sheetFailure(err, target)
		}
		// Numbered as the downloads number them.
		i := -1
		for k, f := range r.Results {
			if resultNumber(k, f) == target.result {
				i = k
				break
			}
		}
		if i < 0 {
			f := usageError("run %d has no result %d; it has %s", target.run, target.result, plural(len(r.Results), "result"))
			f.Field = "run"
			return nil, f.hint("framy get " + strconv.FormatInt(target.run, 10))
		}
		req.Files = []int64{r.Results[i].ID}
		stem = fmt.Sprintf("%d-%d", target.run, target.result)
	}
	sh, err := x.makeSheet(ctx, c, req, dir, stem)
	if err != nil {
		return nil, x.sheetFailure(err, target)
	}
	return sheetOut{agentapi.SheetResult{Sheet: sh.path, File: sh.file, Cells: sh.cells}}, nil
}

// sheetTarget is what framy sheet was asked about.
type sheetTarget struct {
	run    int64
	result int
	files  []int64
}

// parseSheetTarget reads the arguments: a run (812), one result of it
// (812-2), or files of the person's (@123 ...), not a mix.
func parseSheetTarget(args []string) (sheetTarget, error) {
	bad := func(format string, a ...any) (sheetTarget, error) {
		f := usageError(format, a...)
		f.Field = "run"
		return sheetTarget{}, f
	}
	var t sheetTarget
	for _, a := range args {
		if rest, ok := strings.CutPrefix(a, "@"); ok {
			id, err := strconv.ParseInt(rest, 10, 64)
			if err != nil || id <= 0 {
				return bad("%q is not a file id: an id is @ and a number, such as @123", a)
			}
			if t.run != 0 {
				return bad("a sheet is of a run or of files, not both")
			}
			if slices.Contains(t.files, id) {
				return bad("file %d is named twice", id)
			}
			t.files = append(t.files, id)
			continue
		}
		if t.files != nil || t.run != 0 {
			return bad("a sheet is of one run or one result, or of files such as @123; %d arguments were given", len(args))
		}
		runText, resultText, hasResult := strings.Cut(a, "-")
		run, err := strconv.ParseInt(strings.TrimPrefix(runText, "#"), 10, 64)
		n := 0
		if err == nil && hasResult {
			n, err = strconv.Atoi(resultText)
		}
		if err != nil || run <= 0 || (hasResult && n <= 0) {
			return bad("%q is not a run, such as 812, a result of one, such as 812-2, or a file, such as @123", a)
		}
		t.run, t.result = run, n
	}
	return t, nil
}

// sheetFailure gives what a sheet that could not be had asks of the agent.
func (x *Exec) sheetFailure(err error, t sheetTarget) error {
	var ce *client.Error
	if !errors.As(err, &ce) {
		return err
	}
	f := x.failure(err)
	switch ce.Code {
	case agentapi.ErrJobActive:
		if t.run > 0 {
			f.Hint = "framy wait " + strconv.FormatInt(t.run, 10)
		}
	case agentapi.ErrNotFound:
		f.Hint = "framy jobs"
	}
	return f
}

// sheetOut is a sheet for a person.
type sheetOut struct{ agentapi.SheetResult }

func (s sheetOut) writeText(w io.Writer) {
	fmt.Fprintf(w, "sheet: %s\n", s.Sheet)
	fmt.Fprintf(w, "%s\n", plural(len(s.Cells), "cell"))
}
