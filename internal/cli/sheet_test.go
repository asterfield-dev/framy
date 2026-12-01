// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// doneRun puts a run of the person's on the fake that has ended.
func (h *harness) doneRun(kind string, jobs int) int64 {
	id := h.f.addRun(kind, jobs, agentapi.StatusDone)
	h.f.set(func() { h.f.step(h.f.runs.runs[id]) })
	return id
}

func (h *harness) sheetsAsked() []agentapi.SheetRequest {
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	return slices.Clone(h.f.runs.sheets)
}

func TestARunComesWithItsSheet(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	out := t.TempDir()
	lines := h.run("image", "a fox", "--model", "gpt-image-2.6-flare", "--out", out).stream(t)
	res := lines[len(lines)-1]
	if res.OK == nil || !*res.OK || len(res.Data) != 1 {
		t.Fatalf("result %+v", res)
	}
	rr := res.Data[0]
	want := filepath.Join(out, "813.sheet.jpg")
	if rr.Sheet != want || len(rr.SheetCells) != 1 || rr.SheetCells[0].Result != 1 || rr.SheetCells[0].File != rr.Run.Results[0].ID {
		t.Errorf("sheet %q cells %+v", rr.Sheet, rr.SheetCells)
	}
	// The sheet of the whole run, at the defaults, asked once the run ended.
	if got := h.sheetsAsked(); len(got) != 1 || !jsonEqual(got[0], agentapi.SheetRequest{Run: 813, Frames: 9, Density: "mid"}) {
		t.Errorf("asked %+v", got)
	}
	b, err := os.ReadFile(want)
	if err != nil || !strings.HasPrefix(string(b), "a sheet of ") {
		t.Errorf("sheet file %q %v", b, err)
	}

	// For a person, the sheet comes first.
	h.term = true
	r := h.run("image", "a fox", "--model", "gpt-image-2.6-flare", "--out", out)
	i, j := strings.Index(r.stdout, "sheet: "+filepath.Join(out, "814.sheet.jpg")), strings.Index(r.stdout, "  "+filepath.Join(out, "814-1.png"))
	if i < 0 || j < 0 || i > j {
		t.Errorf("text:\n%s", r.stdout)
	}
}

func TestTheSheetFlagsAndTheConfig(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	out := t.TempDir()
	run := func(extra ...string) {
		h.t.Helper()
		args := append([]string{"image", "a fox", "--model", "gpt-image-2.6-flare", "--out", out}, extra...)
		if r := h.run(args...); r.code != 0 {
			t.Fatalf("exit %d:\n%s%s", r.code, r.stdout, r.stderr)
		}
	}
	last := func() agentapi.SheetRequest { a := h.sheetsAsked(); return a[len(a)-1] }

	run("--sheet-frames", "16", "--sheet-density", "high")
	if got := last(); got.Frames != 16 || got.Density != "high" {
		t.Errorf("flags: %+v", got)
	}
	// framy config sets the defaults of this machine; a flag is over it.
	h.run("config", "set", "sheet_frames", "12")
	h.run("config", "set", "sheet_density", "low")
	run()
	if got := last(); got.Frames != 12 || got.Density != "low" {
		t.Errorf("config: %+v", got)
	}
	run("--sheet-density", "mid")
	if got := last(); got.Frames != 12 || got.Density != "mid" {
		t.Errorf("flag over config: %+v", got)
	}
	// --sheet none leaves it out.
	n := len(h.sheetsAsked())
	var rr agentapi.RunResult
	h.run("image", "a fox", "--model", "gpt-image-2.6-flare", "--out", out, "--sheet", "none", "--no-wait").data(t, &rr)
	lines := h.run("image", "a fox", "--model", "gpt-image-2.6-flare", "--out", out, "--sheet", "none").stream(t)
	if len(h.sheetsAsked()) != n || lines[len(lines)-1].Data[0].Sheet != "" {
		t.Errorf("a sheet was made with --sheet none: %+v", lines[len(lines)-1].Data)
	}
}

// A sheet flag that is wrong, or a config that is, stops a run before it is
// quoted, let alone paid for.
func TestABadSheetFlagStopsBeforeTheRun(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	base := []string{"image", "a fox", "--model", "gpt-image-2.6-flare", "--out", t.TempDir()}
	for name, extra := range map[string][]string{
		"few frames":      {"--sheet-frames", "3"},
		"many frames":     {"--sheet-frames", "37"},
		"density":         {"--sheet-density", "huge"},
		"sheet value":     {"--sheet", "yes"},
		"none and frames": {"--sheet", "none", "--sheet-frames", "8"},
	} {
		e := h.run(append(append([]string{}, base...), extra...)...).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
		if name == "few frames" && (e["min"] != float64(4) || e["max"] != float64(36) || e["field"] != "sheet_frames") {
			t.Errorf("%s: %v", name, e)
		}
	}
	if len(h.f.cat.quotes) != 0 || len(h.startsSeen()) != 0 {
		t.Errorf("a run went on: %d quotes, %d starts", len(h.f.cat.quotes), len(h.startsSeen()))
	}
}

func TestASheetThatIsBusyIsAskedAgain(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	h.f.set(func() { h.f.runs.sheetBusy = 2 })
	out := t.TempDir()
	lines := h.run("image", "a fox", "--model", "gpt-image-2.6-flare", "--out", out).stream(t)
	if res := lines[len(lines)-1]; res.OK == nil || !*res.OK || res.Data[0].Sheet == "" {
		t.Fatalf("result %+v", res)
	}
	// The same request three times, each after the Retry-After.
	got := h.sheetsAsked()
	if len(got) != 3 || !jsonEqual(got[0], got[1]) || !jsonEqual(got[1], got[2]) {
		t.Errorf("asked %+v", got)
	}
	waited := 0
	for _, d := range h.clock.sleeps {
		if d == 15*time.Second {
			waited++
		}
	}
	if waited != 2 {
		t.Errorf("sleeps %v", h.clock.sleeps)
	}
}

// A sheet that could not be had does not cost the results: they are
// downloaded, the failure says so, and framy wait draws the sheet at no
// cost without fetching a file twice.
func TestASheetThatFailsLeavesTheResults(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	h.f.set(func() { h.f.runs.sheetDown = true })
	out := t.TempDir()
	r := h.run("image", "a fox", "--model", "gpt-image-2.6-flare", "--out", out)
	if r.code != agentapi.ExitUnavailable {
		t.Fatalf("exit %d:\n%s", r.code, r.stdout)
	}
	lines := r.stream(t)
	res := lines[len(lines)-1]
	if e := res.Error; res.OK == nil || *res.OK || e == nil || e.Code != agentapi.ErrUnavailable ||
		!strings.Contains(e.Message, "contact sheet") || e.Hint != "framy wait 813 --out "+out {
		t.Fatalf("result %+v", res)
	}
	if len(res.Data) != 1 || len(res.Data[0].Files) != 1 || res.Data[0].Sheet != "" {
		t.Errorf("data %+v", res.Data)
	}
	h.f.set(func() { h.f.runs.sheetDown = false })
	lines = h.run("wait", "813", "--out", out).stream(t)
	res = lines[len(lines)-1]
	if res.OK == nil || !*res.OK || res.Data[0].Sheet != filepath.Join(out, "813.sheet.jpg") {
		t.Errorf("result %+v", res)
	}
	if n := h.downloads(res.Data[0].Run.Results[0].ID); n != 1 {
		t.Errorf("the result was fetched %d times", n)
	}
}

func TestASheetWhoseLinkRanOutIsAskedAgain(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	h.f.set(func() { h.f.runs.sheetLinkFails = 1 })
	lines := h.run("image", "a fox", "--model", "gpt-image-2.6-flare", "--out", t.TempDir()).stream(t)
	if res := lines[len(lines)-1]; res.OK == nil || !*res.OK || res.Data[0].Sheet == "" || len(h.sheetsAsked()) != 2 {
		t.Errorf("result %+v, asked %d times", res, len(h.sheetsAsked()))
	}
}

// A run that made nothing has nothing to show, and no sheet is asked for.
func TestNoSheetWithoutResults(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	failed := h.f.addRun(agentapi.KindImage, 1, agentapi.StatusDone)
	h.f.set(func() { h.f.runs.runs[failed].fails = map[int]string{0: "moderation"} })
	r := h.run("wait", ids(failed)[0], "--out", t.TempDir())
	if r.code != agentapi.ExitRefused || len(h.sheetsAsked()) != 0 {
		t.Errorf("exit %d, %d sheets", r.code, len(h.sheetsAsked()))
	}
}

// framy wait takes the sheet flags, and its hints carry them.
func TestWaitTakesTheSheetFlagsAndHintsKeepThem(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	out := t.TempDir()
	done := h.f.addRun(agentapi.KindImage, 1, agentapi.StatusDone)
	slow := h.f.addRun(agentapi.KindImage, 1)
	r := h.run("wait", ids(done, slow)[0], ids(done, slow)[1], "--out", out, "--timeout", "0.3", "--sheet-frames", "12", "--sheet-density", "high")
	if r.code != agentapi.ExitWaitTimeout {
		t.Fatalf("exit %d:\n%s", r.code, r.stdout)
	}
	lines := r.stream(t)
	e := lines[len(lines)-1].Error
	if want := "framy wait " + ids(slow)[0] + " --out " + out + " --timeout 0.3 --sheet-frames 12 --sheet-density high"; e == nil || e.Hint != want {
		t.Errorf("error %+v, want hint %s", e, want)
	}
	if got := h.sheetsAsked(); len(got) != 1 || !jsonEqual(got[0], agentapi.SheetRequest{Run: done, Frames: 12, Density: "high"}) {
		t.Errorf("asked %+v", got)
	}
	h.run("wait", ids(done)[0], "--sheet", "none", "--out", out).stream(t)
	if len(h.sheetsAsked()) != 1 {
		t.Error("--sheet none still asked for a sheet")
	}
	// framy get is a read of the run and its files, with no sheet.
	var rr agentapi.RunResult
	h.run("get", ids(done)[0], "--out", out).data(t, &rr)
	if rr.Sheet != "" || len(h.sheetsAsked()) != 1 {
		t.Errorf("framy get made a sheet: %+v", rr)
	}
}

func TestASheetOfAClipHasFramesAndTimes(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	out := t.TempDir()
	lines := h.run("video", "the fox", "--model", "wan-3.0", "--out", out, "--sheet-frames", "4").stream(t)
	rr := lines[len(lines)-1].Data[0]
	if len(rr.SheetCells) != 4 || rr.SheetCells[2].At == nil || *rr.SheetCells[2].At != 2 || rr.SheetCells[3].Result != 1 {
		t.Errorf("cells %+v", rr.SheetCells)
	}
}

func TestSheetOnDemand(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	out := t.TempDir()
	done := h.doneRun(agentapi.KindImage, 2)
	id := ids(done)[0]
	var s agentapi.SheetResult
	h.run("sheet", id, "--frames", "16", "--density", "high", "--out", out).data(t, &s)
	if s.Sheet != filepath.Join(out, id+".sheet.jpg") || len(s.Cells) != 0 && s.Cells[0].N != 1 || s.File.ID == 0 || s.File.URL != "" {
		t.Errorf("sheet %+v", s)
	}
	if got := h.sheetsAsked(); len(got) != 1 || !jsonEqual(got[0], agentapi.SheetRequest{Run: done, Frames: 16, Density: "high"}) {
		t.Errorf("asked %+v", got)
	}
	if b, _ := os.ReadFile(s.Sheet); !strings.Contains(string(b), `"frames":16`) {
		t.Errorf("file %q", b)
	}
	// A sheet of another density is the same name with other content.
	h.run("sheet", id, "--density", "low", "--out", out).data(t, &s)
	if b, _ := os.ReadFile(s.Sheet); !strings.Contains(string(b), `"density":"low"`) {
		t.Errorf("file %q", b)
	}

	// One result of a run is a file of the person's.
	h.f.set(func() { h.f.runs.runs[done].script = nil })
	var one agentapi.SheetResult
	h.run("sheet", id+"-1", "--out", out).data(t, &one)
	res := h.f.findRun(done).run.Results[0]
	if got := h.sheetsAsked(); got[len(got)-1].Run != 0 || !slices.Equal(got[len(got)-1].Files, []int64{res.ID}) || one.Sheet != filepath.Join(out, id+"-1.sheet.jpg") {
		t.Errorf("asked %+v, sheet %q", got, one.Sheet)
	}
	h.run("sheet", id+"-9", "--out", out).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)

	// Files, by id, named by the sheet's own.
	h.f.set(func() {
		h.f.runs.files[77] = fakeFile{contentType: "image/png"}
		h.f.runs.files[78] = fakeFile{contentType: "image/png"}
	})
	var files agentapi.SheetResult
	h.run("sheet", "@77", "@78", "--out", out).data(t, &files)
	if got := h.sheetsAsked(); !slices.Equal(got[len(got)-1].Files, []int64{77, 78}) || files.Sheet != filepath.Join(out, "sheet-"+strconvI(files.File.ID)+".sheet.jpg") {
		t.Errorf("asked %+v, sheet %q", got, files.Sheet)
	}

	// For a person.
	h.term = true
	r := h.run("sheet", id, "--out", out)
	if !strings.Contains(r.stdout, "sheet: "+filepath.Join(out, id+".sheet.jpg")) {
		t.Errorf("text:\n%s", r.stdout)
	}
}

func TestSheetOnDemandRefusals(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	out := t.TempDir()
	running := h.f.addRun(agentapi.KindImage, 1)
	failed := h.f.addRun(agentapi.KindImage, 1, agentapi.StatusDone)
	h.f.set(func() { h.f.runs.runs[failed].fails = map[int]string{0: "moderation"} })
	h.run("wait", ids(failed)[0], "--out", out)

	e := h.run("sheet", ids(running)[0], "--out", out).failed(t, agentapi.ExitRefused, agentapi.ErrJobActive)
	if e["hint"] != "framy wait "+ids(running)[0] {
		t.Errorf("hint %v", e["hint"])
	}
	h.run("sheet", ids(failed)[0], "--out", out).failed(t, agentapi.ExitRefused, agentapi.ErrNoResults)
	e = h.run("sheet", "999", "--out", out).failed(t, agentapi.ExitUsage, agentapi.ErrNotFound)
	if e["hint"] != "framy jobs" {
		t.Errorf("hint %v", e["hint"])
	}
	for _, args := range [][]string{
		{"812", "813"}, {"812", "@5"}, {"@5", "812"}, {"@x"}, {"@5", "@5"}, {"abc"}, {"0"}, {"812-0"},
		{"812", "--frames", "3"}, {"812", "--density", "huge"},
	} {
		h.run(append([]string{"sheet"}, append(args, "--out", out)...)...).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	}
}

// A sheet still being drawn when the time is up is told to ask again.
func TestSheetOnDemandBusyUntilTheTimeIsUp(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	done := h.doneRun(agentapi.KindImage, 1)
	h.f.set(func() { h.f.runs.sheetBusy = -1 })
	r := h.run("sheet", ids(done)[0], "--out", t.TempDir(), "--timeout", "0.2")
	e := r.failed(t, agentapi.ExitUnavailable, agentapi.ErrNetwork)
	hint, _ := e["hint"].(string)
	if len(h.sheetsAsked()) < 2 || !strings.HasPrefix(hint, "framy sheet "+ids(done)[0]+" --out ") || !strings.HasSuffix(hint, " --timeout 0.2") {
		t.Errorf("asked %d times, error %v", len(h.sheetsAsked()), e)
	}
	// Busy, then drawn.
	h.f.set(func() { h.f.runs.sheetBusy = 1 })
	var s agentapi.SheetResult
	h.run("sheet", ids(done)[0], "--out", t.TempDir()).data(t, &s)
	if s.Sheet == "" {
		t.Error("no sheet")
	}
}
