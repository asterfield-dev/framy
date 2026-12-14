// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// TestARunSendsWhatItsDryRunShowed: the dry run shows the OpenAI key, then
// that key stops being the payer. The run of the same command must not
// quietly charge another key: it is refused with the new plan, and its hint
// shows that plan as a dry run, which the next run then sends.
func TestARunSendsWhatItsDryRunShowed(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	args := []string{"image", "a fox", "--model", "gpt-image-2.6-flare", "--no-wait"}
	dry := append(args[:len(args):len(args)], "--dry-run")
	other := agentapi.Payer{Source: agentapi.PayOpenAI, Offer: "openai:gpt-image-2.6-flare", Last4: "ab12"}
	h.f.set(func() { h.f.runs.payer = &other })
	var d agentapi.DryRun
	h.run(dry...).data(t, &d)
	if d.Plan.Payer.Source != agentapi.PayOpenAI {
		t.Fatalf("dry run payer %+v", d.Plan.Payer)
	}
	h.f.set(func() { h.f.runs.payer = nil })
	e := h.run(args...).failed(t, agentapi.ExitMoney, agentapi.ErrPayerChanged)
	plan, _ := e["plan"].(map[string]any)
	payer, _ := plan["payer"].(map[string]any)
	if payer["source"] != agentapi.PayOpenRouter || e["hint"] != "framy image 'a fox' --model gpt-image-2.6-flare --no-wait --dry-run" {
		t.Errorf("error %v", e)
	}
	if p, c, _, s := h.counts(); p+c+s != 0 {
		t.Errorf("uploaded or started after the payer changed: %d %d %d", p, c, s)
	}

	// The hint shows the new plan; the run then sends it.
	h.run(dry...).data(t, &d)
	var out agentapi.RunResult
	h.run(args...).data(t, &out)
	want := agentapi.Shown{Source: agentapi.PayOpenRouter, Offer: "openrouter:openai/gpt-image-2.6-flare", Last4: "x7Qk", USD: 0.04355}
	if s := h.lastStart(t).Shown; s == nil || *s != want {
		t.Errorf("shown %+v", s)
	}

	// A price that went up since the dry run is refused the same way.
	h.run(dry...).data(t, &d)
	h.f.set(func() {
		h.f.runs.estimate = &agentapi.Estimate{Kind: agentapi.EstimateExact, USD: 0.5, MaxUSD: 0.5, Shown: 0.5, Label: "$0.50"}
	})
	e = h.run(args...).failed(t, agentapi.ExitMoney, agentapi.ErrPriceChanged)
	if msg, _ := e["message"].(string); !strings.Contains(msg, "$0.50") || !strings.Contains(msg, "$0.044") {
		t.Errorf("error %v", e)
	}

	// The server's own check is the last word: what the dry run showed is
	// what the run sends, so a change the quote did not see is refused
	// there.
	h.f.set(func() { h.f.runs.estimate = nil })
	h.run(dry...).data(t, &d)
	h.f.set(func() {
		h.f.runs.startRefusal = &fakeRefusal{status: 409, body: agentapi.Error{Code: agentapi.ErrPayerChanged, Plan: &agentapi.Plan{Model: "openai/gpt-image-2.6-flare"}}}
	})
	e = h.run(args...).failed(t, agentapi.ExitMoney, agentapi.ErrPayerChanged)
	if e["hint"] != "framy image 'a fox' --model gpt-image-2.6-flare --no-wait --dry-run" {
		t.Errorf("error %v", e)
	}
	if s := h.lastStart(t).Shown; s == nil || *s != want {
		t.Errorf("shown %+v", s)
	}

	// What a run sent is forgotten once it started: without a dry run, the
	// run sends what its own quote shows.
	h.f.set(func() { h.f.runs.startRefusal = nil })
	h.run(args...).data(t, &out)
	h.f.set(func() { h.f.runs.payer = &other })
	h.run(args...).data(t, &out)
	if s := h.lastStart(t).Shown; s == nil || s.Source != agentapi.PayOpenAI {
		t.Errorf("shown %+v", s)
	}
}

// TestALostAnswerIsNotHiddenByARefusal: the run's answer was lost after it
// started and spent what the key had. The same command is now refused for
// want of a payer; that must not read as "nothing started".
func TestALostAnswerIsNotHiddenByARefusal(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	args := []string{"image", "a fox", "--model", "gpt-image-2.6-flare", "--no-wait"}
	h.f.set(func() { h.f.runs.startDrop = true })
	h.run(args...).failed(t, agentapi.ExitUnavailable, agentapi.ErrNetwork)
	h.f.set(func() {
		h.f.runs.startDrop = false
		h.f.runs.planRefusal = &agentapi.Error{Code: agentapi.ErrNoPayer, Message: "no key of yours can pay for this run"}
	})
	e := h.run(args...).failed(t, agentapi.ExitMoney, agentapi.ErrNoPayer)
	if msg, _ := e["message"].(string); e["hint"] != "framy jobs --running" || !strings.Contains(msg, "may have started a run") {
		t.Errorf("error %v", e)
	}
	// Another command is another run: its refusal is its own.
	e = h.run("image", "a hare", "--model", "gpt-image-2.6-flare", "--no-wait").failed(t, agentapi.ExitMoney, agentapi.ErrNoPayer)
	if e["hint"] != "framy status" {
		t.Errorf("error %v", e)
	}
}

// TestAFileGoneAfterItsUploadStillRuns: what makes the run the same is read
// before anything goes up, so a file moved once it is uploaded does not
// leave the upload orphaned.
func TestAFileGoneAfterItsUploadStillRuns(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	ref := picture(t, t.TempDir(), "ref.png", 4, 4)
	h.f.set(func() { h.f.runs.afterUpload = func() { os.Remove(ref) } })
	var out agentapi.RunResult
	h.run("image", "a fox", "--model", "gpt-image-2.6-flare", "--ref", ref, "--no-wait").data(t, &out)
	if _, _, _, s := h.counts(); s != 1 {
		t.Errorf("%d runs started", s)
	}
}

func TestATaskIDStaysOnItsRoute(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() { h.f.runs.taskID = "../agent/v1/status" })
	e := h.run("video", "a fox", "--model", "wan-3.0", "--ref", "filemeta/testdata/clip.mp4", "--no-wait").failed(t, agentapi.ExitFailed, agentapi.ErrBadResponse)
	if e["field"] != "ref" {
		t.Errorf("error %v", e)
	}
}

// TestJobsRunningSeesARunThatJustStarted: the run moves from queued to
// running between the two asks of framy jobs --running. It is the run a
// lost answer started, and this command is the hint after one: a run
// missing here reads as nothing started, and the agent pays again.
func TestJobsRunningSeesARunThatJustStarted(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	run := h.f.addRun(agentapi.KindImage, 1)
	moved := false
	h.f.set(func() {
		h.f.runs.afterList = func() {
			if !moved {
				moved = true
				fr := h.f.runs.runs[run]
				fr.run.Jobs[0].Status = agentapi.StatusRunning
				h.f.settle(fr)
			}
		}
	})
	var page agentapi.RunsBrief
	h.run("jobs", "--running").data(t, &page)
	if len(page.Runs) != 1 || page.Runs[0].ID != run || page.Runs[0].Status != agentapi.StatusRunning {
		t.Errorf("page %+v", page)
	}
}

// TestADownloadCutOffByTheTimeGoesOnLater: the run is paid and done, and
// its file does not all come within --timeout. That is wait_timeout, exit
// 7, so the agent waits again (exit 6 would have it stop after one more
// try), and the next wait asks only for the rest: a large clip on a slow
// link comes over several waits instead of never.
func TestADownloadCutOffByTheTimeGoesOnLater(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	out := t.TempDir()
	run := h.f.addRun(agentapi.KindImage, 1, agentapi.StatusDone)
	h.f.set(func() {
		h.f.step(h.f.runs.runs[run])
		h.f.runs.stallDownloads = 1
	})
	id := ids(run)[0]
	r := h.run("wait", id, "--timeout", "0.3", "--out", out)
	if r.code != agentapi.ExitWaitTimeout {
		t.Fatalf("exit %d:\n%s%s", r.code, r.stdout, r.stderr)
	}
	lines := r.stream(t)
	res := lines[len(lines)-1]
	if e := res.Error; e == nil || e.Code != agentapi.ErrWaitTimeout || !slices.Equal(e.Runs, []int64{run}) ||
		e.Hint != "framy wait "+id+" --out "+out+" --timeout 0.3" || !strings.Contains(e.Message, "did not all download") {
		t.Fatalf("error %+v", res.Error)
	}
	if len(res.Data) != 1 || len(res.Data[0].Files) != 0 {
		t.Fatalf("data %+v", res.Data)
	}
	whole := h.fileOf(res.Data[0].Run.Results[0].ID)
	part, err := os.ReadFile(filepath.Join(out, "."+id+"-1.png.part"))
	if err != nil || len(part) != len(whole)/2 {
		t.Fatalf("part %q %v", part, err)
	}

	lines = h.run("wait", id, "--out", out).stream(t)
	if res := lines[len(lines)-1]; res.OK == nil || !*res.OK {
		t.Fatalf("result %+v", res)
	}
	if got, err := os.ReadFile(filepath.Join(out, id+"-1.png")); err != nil || string(got) != string(whole) {
		t.Errorf("file %q %v", got, err)
	}
	h.f.mu.Lock()
	ranges := slices.Clone(h.f.runs.ranges)
	h.f.mu.Unlock()
	if !slices.Equal(ranges, []string{fmt.Sprintf("bytes=%d-", len(whole)/2)}) {
		t.Errorf("ranges %v", ranges)
	}
	// The file, its sidecar and the run's sheet.
	if entries, _ := os.ReadDir(out); len(entries) != 3 {
		t.Errorf("folder %v", entries)
	}

	// framy get, within its own time, the same; and the run comes with the
	// error, as the wait gives it.
	got := h.f.addRun(agentapi.KindImage, 1, agentapi.StatusDone)
	h.f.set(func() {
		h.f.step(h.f.runs.runs[got])
		h.f.runs.stallDownloads = 1
	})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	h.ctx = ctx
	r = h.run("get", ids(got)[0], "--out", out)
	h.ctx = nil
	e := r.failed(t, agentapi.ExitWaitTimeout, agentapi.ErrWaitTimeout)
	if e["hint"] != "framy get "+ids(got)[0]+" --out "+out {
		t.Errorf("error %v", e)
	}
	var rr agentapi.RunResult
	if err := json.Unmarshal(r.envelope(t).Data, &rr); err != nil || rr.Run.ID != got || rr.Files == nil || len(rr.Files) != 0 {
		t.Errorf("data %+v %v", rr, err)
	}
	var d agentapi.RunResult
	h.run("get", ids(got)[0], "--out", out).data(t, &d)
	if len(d.Files) != 1 {
		t.Errorf("get %+v", d)
	}

	// A link refused twice: the run, and storage_unavailable.
	refused := h.f.addRun(agentapi.KindImage, 1, agentapi.StatusDone)
	h.f.set(func() {
		h.f.step(h.f.runs.runs[refused])
		h.f.runs.linkFails = 2
	})
	r = h.run("get", ids(refused)[0], "--out", out)
	r.failed(t, agentapi.ExitUnavailable, agentapi.ErrStorageUnavailable)
	if err := json.Unmarshal(r.envelope(t).Data, &rr); err != nil || rr.Run.ID != refused {
		t.Errorf("data %+v %v", rr, err)
	}
}

// TestAFolderThatCannotTakeTheFilesStopsBeforeTheRun: --out under a file
// fails before the quote, not once the paid run has ended.
func TestAFolderThatCannotTakeTheFilesStopsBeforeTheRun(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	e := h.run("image", "a fox", "--model", "gpt-image-2.6-flare", "--out", filepath.Join(file, "sub")).failed(t, agentapi.ExitFailed, agentapi.ErrLocal)
	if msg, _ := e["message"].(string); e["field"] != "out" || !strings.Contains(msg, "give another folder with --out") {
		t.Errorf("error %v", e)
	}
	if _, _, _, s := h.counts(); s != 0 {
		t.Errorf("%d runs started into a folder that cannot take their files", s)
	}

	// A folder that turns out not to take a file once the run ended: the
	// hint waits again without --out, which would fail the same way.
	out := t.TempDir()
	if err := os.Mkdir(filepath.Join(out, "813-1.png"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := h.run("image", "a fox", "--model", "gpt-image-2.6-flare", "--out", out)
	lines := r.stream(t)
	if e := lines[len(lines)-1].Error; r.code != agentapi.ExitFailed || e == nil || e.Code != agentapi.ErrLocal || e.Field != "out" ||
		e.Hint != "framy wait 813" || !strings.Contains(e.Message, "give another folder") {
		t.Errorf("exit %d, error %+v", r.code, e)
	}
}
