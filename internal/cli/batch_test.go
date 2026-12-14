// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// listOf writes a file of the test's and gives its path.
func listOf(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPromptsPriceAndStartEveryLine(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	clip := "filemeta/testdata/clip.mp4"
	list := listOf(t, "runs.txt", "\ufeffa fox trots\n\n"+`{"prompt": "a hen", "duration": 10, "model": "seedance-2.5"}`+"\na fox trots\n")
	args := []string{"video", "--prompts", list, "--model", "wan-3.0", "--ref", clip, "--duration", "5"}

	// One answer prices them all, with both cards, and starts nothing.
	var d agentapi.BatchPlan
	h.run(append(args, "--dry-run")...).data(t, &d)
	if len(d.Runs) != 3 || d.Runs[0].Line != 1 || d.Runs[1].Line != 3 || d.Runs[1].Model != "bytedance/seedance-2.5" || d.Runs[2].Prompt != "a fox trots" ||
		d.Estimate.USD != 2.16523 || d.Estimate.Label != "$2.17 in all (3 runs)" || len(d.Cards) != 2 {
		t.Fatalf("plan %+v", d)
	}
	if p, c, puts, s := h.counts(); p+c+puts+s != 0 {
		t.Errorf("a dry run uploaded or started: %d %d %d %d", p, c, puts, s)
	}

	var out []agentapi.RunResult
	h.run(append(args, "--no-wait")...).data(t, &out)
	starts := h.startsSeen()
	if len(out) != 3 || len(starts) != 3 {
		t.Fatalf("out %d, starts %d", len(out), len(starts))
	}
	if s := starts[1]; s.Model != "bytedance/seedance-2.5" || s.Prompt != "a hen" || s.Fields["duration"] != float64(10) || starts[0].Fields["duration"] != float64(5) {
		t.Errorf("starts %+v", starts)
	}
	// One clip went up for the three, and two lines alike are two runs.
	if _, clips, _, _ := h.counts(); clips != 1 {
		t.Errorf("%d uploads", clips)
	}
	if k := h.f.runs.runKeys; len(k) != 3 || k[0] == k[2] {
		t.Errorf("keys %v", k)
	}

	// Waiting, it streams as any command of several runs does.
	r := h.run(append(args, "--out", t.TempDir())...)
	if r.code != 0 {
		t.Errorf("exit %d: %s", r.code, r.stdout)
	}
}

func TestPromptsRefuseBeforeAnyRunStarts(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	for _, tc := range []struct{ name, text, says string }{
		{"a field the model has not", "a fox\n" + `{"prompt":"a hen","tone":"calm"}`, "line 2: "},
		{"no JSON", `{"prompt": "a fox"`, "line 1: it starts with {"},
		{"a list where one file goes", `{"prompt":"a fox","start":["a.png","b.png"]}`, "start takes one file"},
		{"who pays", `{"prompt":"a fox","pay":"fal"}`, "the command's"},
		{"nothing", "\n \n", "has no prompt"},
		{"too many", strings.Repeat("a fox\n", agentapi.MaxBatch+1), "more than"},
	} {
		r := h.run("video", "--prompts", listOf(t, "runs.txt", tc.text), "--model", "wan-3.0", "--no-wait")
		if r.code == 0 || !strings.Contains(r.stdout, strings.ReplaceAll(tc.says, `"`, `\"`)) {
			t.Errorf("%s: exit %d %s", tc.name, r.code, r.stdout)
		}
	}
	h.run("video", "a fox", "--prompts", listOf(t, "runs.txt", "a hen"), "--model", "wan-3.0").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	// A card not shown yet stops all of them.
	r := h.run("video", "--prompts", listOf(t, "runs.txt", "a fox\n"+`{"prompt":"a hen","model":"seedance-2.5"}`), "--model", "wan-3.0", "--no-wait")
	if r.code == 0 {
		t.Errorf("ran with a card unseen: %s", r.stdout)
	}
	if n := len(h.startsSeen()); n != 0 {
		t.Errorf("%d runs started", n)
	}
}

// A run refused midway says what started, as vary's does.
func TestPromptsStopMidwayWithWhatStarted(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() {
		h.f.runs.refuseAfter = 1
		h.f.runs.startRefusal = &fakeRefusal{status: 402, body: agentapi.Error{Code: agentapi.ErrConnectionInvalid}}
	})
	e := h.run("video", "--prompts", listOf(t, "runs.txt", "a fox\na hen\na cat"), "--model", "wan-3.0", "--no-wait").failed(t, agentapi.ExitMoney, agentapi.ErrConnectionInvalid)
	if runs, _ := e["runs"].([]any); len(runs) != 1 || !strings.Contains(e["message"].(string), "only the lines from 2 on") || extra(e)["line"] != float64(2) {
		t.Errorf("error %v", e)
	}
}

func TestMaxUSDRefusesADearerRun(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	run := func(args ...string) result {
		return h.run(append([]string{"video", "a fox", "--model", "wan-3.0", "--no-wait"}, args...)...)
	}
	e := run("--max-usd", "0.49").failed(t, agentapi.ExitMoney, agentapi.ErrOverCap)
	if e["field"] != "max_usd" || e["plan"] == nil || e["hint"] != "framy pick --kind video --max-usd 0.49" {
		t.Errorf("error %v", e)
	}
	run("--max-usd", "0.49", "--dry-run").failed(t, agentapi.ExitMoney, agentapi.ErrOverCap)
	run("--max-usd", "-1").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	two := listOf(t, "runs.txt", "a fox\na hen")
	h.run("video", "--prompts", two, "--model", "wan-3.0", "--no-wait", "--max-usd", "0.9").failed(t, agentapi.ExitMoney, agentapi.ErrOverCap)
	// The most a run may cost is what counts, and no most is over any cap.
	for _, est := range []agentapi.Estimate{
		{Kind: agentapi.EstimateUpTo, USD: 0.2, MaxUSD: 0.6, Shown: 0.6, Label: "up to $0.60"},
		{Kind: agentapi.EstimateFrom, USD: 0.1, MaxUSD: 0.1, Shown: 0.1, Label: "from $0.10"},
		{Kind: agentapi.EstimateUnknown, Label: "known after the run"},
	} {
		h.f.set(func() { h.f.runs.estimate = &est })
		run("--max-usd", "0.5").failed(t, agentapi.ExitMoney, agentapi.ErrOverCap)
	}
	if n := len(h.startsSeen()); n != 0 {
		t.Fatalf("%d runs started", n)
	}
	h.f.set(func() { h.f.runs.estimate = nil })
	if r := run("--max-usd", "$0.50"); r.code != 0 {
		t.Errorf("exit %d: %s", r.code, r.stdout)
	}
}

// 812-1 is the first result of run 812 wherever a file goes, as its file is
// named in --out.
func TestAResultIsAnInputByItsName(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	id := ids(h.f.addRun(agentapi.KindImage, 1, agentapi.StatusDone))[0]
	h.run("wait", id, "--out", t.TempDir())
	var file int64
	h.f.set(func() { file = h.f.findRun(idOf(t, id)).view().Results[0].ID })
	var out agentapi.RunResult
	h.run("video", "it runs", "--model", "wan-3.0", "--ref", id+"-1", "--no-wait").data(t, &out)
	if s := h.startsSeen(); len(s) != 1 || len(s[0].Inputs) != 1 || s[0].Inputs[0].File != file {
		t.Errorf("starts %+v, want file %d", s, file)
	}
	if p, c, _, _ := h.counts(); p+c != 0 {
		t.Error("a result of framy's was uploaded again")
	}
	e := h.run("video", "it runs", "--model", "wan-3.0", "--ref", id+"-7", "--no-wait").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if e["hint"] != "framy get "+id || e["field"] != "ref" {
		t.Errorf("error %v", e)
	}
	h.run("video", "it runs", "--model", "wan-3.0", "--ref", "999-1", "--no-wait").failed(t, agentapi.ExitUsage, agentapi.ErrNotFound)
}

func idOf(t *testing.T, s string) int64 {
	t.Helper()
	got, err := runIDs([]string{s})
	if err != nil {
		t.Fatal(err)
	}
	return got[0]
}

func TestDepthReadsAMapIntoMeters(t *testing.T) {
	h := newHarness(t)
	img := image.NewRGBA(image.Rect(0, 0, 30, 30))
	for i := range 900 {
		c := color.RGBA{255, 0, 0, 255} // 0.80 m
		if i/30 < 10 {
			c = color.RGBA{0, 255, 255, 255} // 5.28 m
		}
		img.SetRGBA(i%30, i/30, c)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "map.png")
	if err := writePNG(path, img); err != nil {
		t.Fatal(err)
	}
	// It needs no sign-in.
	var d agentapi.DepthReading
	h.run("depth", path, "--at", "15,2", "--at", "15,29", "--out", dir).data(t, &d)
	if d.Nearest != 0.8 || d.Farthest != 5.28 || !slices.Equal(d.Grid[0], []float64{5.28, 5.28, 5.28}) || len(d.At) != 2 || d.At[0].Meters != 5.28 || d.At[1].Meters != 0.8 {
		t.Errorf("reading %+v", d)
	}
	for _, p := range []string{d.Grey, d.Millimeters} {
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := png.Decode(f); err != nil {
			t.Errorf("%s: %v", p, err)
		}
		f.Close()
	}
	h.run("depth", path, "--at", "30,0", "--out", dir).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	h.run("depth", filepath.Join(dir, "none.png")).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	for i := range 900 {
		img.SetRGBA(i%30, i/30, color.RGBA{120, 120, 120, 255})
	}
	if err := writePNG(path, img); err != nil {
		t.Fatal(err)
	}
	h.run("depth", path, "--out", dir).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
}

func TestNamedResultsKeepTheirNames(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	dir := t.TempDir()
	id := h.f.addRun(agentapi.KindImage, 1, agentapi.StatusDone)
	h.run("wait", ids(id)[0], "--out", dir)
	h.f.set(func() {
		r := &h.f.findRun(id).run
		r.Results[0].Name, r.Results[0].Box = "red car", []int{1, 2, 3, 4}
		for i := range r.Jobs {
			for k := range r.Jobs[i].Results {
				r.Jobs[i].Results[k].Name, r.Jobs[i].Results[k].Box = "red car", []int{1, 2, 3, 4}
			}
		}
	})
	h.term = true
	if r := h.run("get", ids(id)[0], "--out", dir); !strings.Contains(r.stdout, "(red car)") {
		t.Errorf("text %s", r.stdout)
	}
	b, err := os.ReadFile(filepath.Join(dir, ids(id)[0]+"-1"+sidecarSuffix))
	if err != nil || !strings.Contains(string(b), `"name": "red car"`) {
		t.Errorf("sidecar %s %v", b, err)
	}
}
