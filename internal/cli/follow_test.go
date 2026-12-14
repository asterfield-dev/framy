// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	skillpkg "github.com/asterfield-dev/framy/skill/framy"
)

// stream is stdout as the lines of a command that waits.
func (r result) stream(t *testing.T) []agentapi.Line {
	t.Helper()
	var out []agentapi.Line
	sc := bufio.NewScanner(strings.NewReader(r.stdout))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var l agentapi.Line
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatalf("a line is not JSON: %q (%v)", sc.Text(), err)
		}
		out = append(out, l)
	}
	if len(out) == 0 || out[len(out)-1].Event != agentapi.LineResult {
		t.Fatalf("the last line is not the result:\n%s%s", r.stdout, r.stderr)
	}
	return out
}

// statuses are the statuses the run lines gave run id, in order.
func statuses(lines []agentapi.Line, id int64) []string {
	var out []string
	for _, l := range lines {
		if l.Event == agentapi.LineRun && l.Run.ID == id {
			out = append(out, l.Run.Status)
		}
	}
	return out
}

func ids(ns ...int64) []string {
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = strconv.FormatInt(n, 10)
	}
	return out
}

// fileOf is what the fake keeps of a result.
func (h *harness) fileOf(id int64) []byte {
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	return h.f.runs.files[id].data
}

// asked reads a count of the fake's under its lock.
func (h *harness) asked(count func(r *fakeRuns) int) int {
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	return count(h.f.runs)
}

func streamsOf(r *fakeRuns) int { return r.streams }
func pollsOf(r *fakeRuns) int   { return r.polls }
func getsOf(r *fakeRuns) int    { return r.gets }

func (h *harness) downloads(id int64) int {
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	return h.f.runs.downloads[id]
}

func TestARunWaitsAndDownloads(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	out := t.TempDir()
	r := h.run("image", "a fox", "--model", "gpt-image-2.6-flare", "--out", out)
	if r.code != 0 {
		t.Fatalf("exit %d:\n%s%s", r.code, r.stdout, r.stderr)
	}
	lines := r.stream(t)
	// A line on every change: the run as POST runs gave it, with its plan,
	// then as the stream gave it.
	if got := statuses(lines, 813); !slices.Equal(got, []string{"queued", "running", "done"}) {
		t.Errorf("statuses %v", got)
	}
	if lines[0].Run.Plan == nil {
		t.Error("the first line has no plan")
	}
	res := lines[len(lines)-1]
	if res.OK == nil || !*res.OK || len(res.Data) != 1 {
		t.Fatalf("result %+v", res)
	}
	rr := res.Data[0]
	want := filepath.Join(out, "813-1.png")
	if !slices.Equal(rr.Files, []string{want}) || rr.Run.Status != agentapi.StatusDone || rr.Run.Plan == nil {
		t.Errorf("result %+v", rr)
	}
	// Who paid and how much.
	if c := rr.Run.Charge; c == nil || c.Source != agentapi.PayOpenRouter || c.Last4 != "x7Qk" || c.USD == nil || *c.USD != 0.04 {
		t.Errorf("charge %+v", rr.Run.Charge)
	}
	got, err := os.ReadFile(want)
	if err != nil || string(got) != string(h.fileOf(rr.Run.Results[0].ID)) {
		t.Errorf("file %q %v", got, err)
	}
	// Nothing but the file, its sidecar and the sheet is left in the folder.
	if entries, _ := os.ReadDir(out); len(entries) != 3 || rr.Sheet != filepath.Join(out, "813.sheet.jpg") {
		t.Errorf("folder %v", entries)
	}

	// For a person: a line a change, where the files went, and the run.
	h.term = true
	r = h.run("image", "a fox", "--model", "gpt-image-2.6-flare", "--out", out)
	for _, want := range []string{"run 814: queued", "run 814: done, 1 result", "saved " + filepath.Join(out, "814-1.png"),
		"run 814, openai/gpt-image-2.6-flare: done, 1 result", "paid: openrouter, key ...x7Qk, $0.04", "  " + filepath.Join(out, "814-1.png")} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
}

func TestAContinuationBringsItsJoinedClip(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	out := t.TempDir()
	lines := h.run("video", "on it goes", "--model", "wan-3.0", "--continue", "800", "--out", out).stream(t)
	rr := lines[len(lines)-1].Data
	if len(rr) != 1 || rr[0].Joined != filepath.Join(out, "813-joined.mp4") || !slices.Equal(rr[0].Files, []string{filepath.Join(out, "813-1.mp4")}) {
		t.Fatalf("result %+v", rr)
	}
	if _, err := os.Stat(rr[0].Joined); err != nil {
		t.Error(err)
	}
}

// TestWaitForManyRuns follows three runs on one stream: one is done, one
// partial, one goes on past --timeout. The wait writes a heartbeat with
// the runs still going, downloads what came, and ends with wait_timeout;
// framy wait again fetches nothing twice. The wait's time is the fake
// clock's, moved on a second a tick of the stream.
func TestWaitForManyRuns(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.heartbeat = 5 * time.Millisecond
	out := t.TempDir()
	done := h.f.addRun(agentapi.KindImage, 1, agentapi.StatusRunning, agentapi.StatusDone)
	partial := h.f.addRun(agentapi.KindVideo, 2, agentapi.StatusRunning, agentapi.StatusDone)
	slow := h.f.addRun(agentapi.KindImage, 1)
	h.f.set(func() {
		h.f.runs.runs[partial].fails = map[int]string{1: "moderation"}
		h.f.runs.clock, h.f.runs.tickAdvance, h.f.runs.tick = h.clock, time.Second, 5*time.Millisecond
	})

	// A run is asked by any of its jobs' ids.
	r := h.run(append(append([]string{"wait"}, ids(done, partial+1, slow)...), "--timeout", "10", "--out", out)...)
	if r.code != agentapi.ExitWaitTimeout {
		t.Fatalf("exit %d:\n%s%s", r.code, r.stdout, r.stderr)
	}
	lines := r.stream(t)
	// Heartbeats name the runs still going; at the end, the slow one.
	var beats [][]int64
	for _, l := range lines {
		if l.Event == agentapi.LineHeartbeat {
			beats = append(beats, l.Running)
			if l.At == nil || !slices.Contains(l.Running, slow) {
				t.Errorf("heartbeat %+v", l)
			}
		}
	}
	if len(beats) == 0 || !slices.Equal(beats[len(beats)-1], []int64{slow}) {
		t.Errorf("heartbeats %v", beats)
	}
	res := lines[len(lines)-1]
	e := res.Error
	if e == nil || e.Code != agentapi.ErrWaitTimeout || !slices.Equal(e.Runs, []int64{slow}) ||
		e.Hint != "framy wait "+strconv.FormatInt(slow, 10)+" --out "+out+" --timeout 10" {
		t.Fatalf("error %+v", e)
	}
	if len(res.Data) != 3 {
		t.Fatalf("data %+v", res.Data)
	}
	if d := res.Data[0]; d.Run.Status != agentapi.StatusDone || len(d.Files) != 1 {
		t.Errorf("done %+v", d)
	}
	if d := res.Data[1]; d.Run.ID != partial || d.Run.Status != agentapi.StatusPartial || !slices.Equal(d.Files, []string{filepath.Join(out, ids(partial)[0]+"-1.mp4")}) {
		t.Errorf("partial %+v", d)
	}
	if d := res.Data[2]; d.Run.Status != agentapi.StatusQueued || d.Files == nil || len(d.Files) != 0 {
		t.Errorf("slow %+v", d)
	}
	if h.asked(streamsOf) != 1 {
		t.Errorf("%d streams for one wait", h.asked(streamsOf))
	}

	// The slow run ends; waiting on it and the done one fetches only the
	// new file, and the partial run's job's code ends the wait that names
	// it.
	h.f.set(func() { h.f.runs.runs[slow].script = []string{agentapi.StatusDone} })
	file := res.Data[0].Run.Results[0].ID
	lines = h.run(append(append([]string{"wait"}, ids(slow, done)...), "--out", out)...).stream(t)
	if res := lines[len(lines)-1]; res.OK == nil || !*res.OK || len(res.Data) != 2 || len(res.Data[0].Files) != 1 || len(res.Data[1].Files) != 1 {
		t.Errorf("result %+v", res)
	}
	if n := h.downloads(file); n != 1 {
		t.Errorf("a file there already was fetched %d times", n)
	}
	r = h.run("wait", ids(partial)[0], "--out", out)
	if r.code != agentapi.ExitRefused {
		t.Errorf("exit %d", r.code)
	}
	lines = r.stream(t)
	if e := lines[len(lines)-1].Error; e == nil || e.Code != "moderation" || e.Hint != "" || !strings.Contains(e.Message, "partial") {
		t.Errorf("error %+v", e)
	}
}

func TestTooManyStreamsTurnsToPolling(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.f.set(func() { h.f.runs.tooManyStreams = -1 })
	run := h.f.addRun(agentapi.KindImage, 1, agentapi.StatusRunning, agentapi.StatusDone)
	lines := h.run("wait", ids(run)[0], "--out", t.TempDir()).stream(t)
	if res := lines[len(lines)-1]; res.OK == nil || !*res.OK {
		t.Fatalf("result %+v", res)
	}
	if got := statuses(lines, run); !slices.Equal(got, []string{"queued", "running", "done"}) {
		t.Errorf("statuses %v", got)
	}
	// The first GET runs?ids= is framy wait's own; two more moved the run.
	if h.asked(streamsOf) != 0 || h.asked(pollsOf) != 3 {
		t.Errorf("%d streams, %d polls", h.asked(streamsOf), h.asked(pollsOf))
	}
	if !slices.Contains(h.clock.sleeps, pollEvery) {
		t.Errorf("sleeps %v", h.clock.sleeps)
	}

	// A stream that ends with the run going is opened again.
	h = newHarness(t)
	h.signIn()
	h.f.set(func() { h.f.runs.dropStreams = 1 })
	run = h.f.addRun(agentapi.KindImage, 1, agentapi.StatusRunning, agentapi.StatusDone)
	lines = h.run("wait", ids(run)[0], "--out", t.TempDir()).stream(t)
	if res := lines[len(lines)-1]; res.OK == nil || !*res.OK || h.asked(streamsOf) != 2 {
		t.Errorf("result %+v after %d streams", res, h.asked(streamsOf))
	}

	// Three that end early in a row turn to asking.
	h = newHarness(t)
	h.signIn()
	h.f.set(func() { h.f.runs.dropStreams = 3 })
	run = h.f.addRun(agentapi.KindImage, 1, agentapi.StatusRunning, agentapi.StatusDone)
	lines = h.run("wait", ids(run)[0], "--out", t.TempDir()).stream(t)
	if res := lines[len(lines)-1]; res.OK == nil || !*res.OK || h.asked(streamsOf) != 3 || h.asked(pollsOf) != 3 {
		t.Errorf("result %+v after %d streams and %d polls", res, h.asked(streamsOf), h.asked(pollsOf))
	}

	// A stream silent for longer than twice the server's ping died on the
	// way: it is opened again, not waited on until --timeout.
	h = newHarness(t)
	h.signIn()
	h.streamIdle = 50 * time.Millisecond
	h.f.set(func() { h.f.runs.stallStreams = 1 })
	run = h.f.addRun(agentapi.KindImage, 1, agentapi.StatusRunning, agentapi.StatusDone)
	lines = h.run("wait", ids(run)[0], "--timeout", "5", "--out", t.TempDir()).stream(t)
	if res := lines[len(lines)-1]; res.OK == nil || !*res.OK || h.asked(streamsOf) != 2 {
		t.Errorf("result %+v after %d streams", res, h.asked(streamsOf))
	}
}

// TestAnOlderStateOfARunIsIgnored: a stream opened again may send a run as
// it was before the poll that saw it last.
func TestAnOlderStateOfARunIsIgnored(t *testing.T) {
	var out bytes.Buffer
	o := &Output{stdout: &out, json: true, now: time.Now}
	w := &follower{s: o.Stream(), ids: []int64{7}, runs: map[int64]agentapi.Run{}, got: map[int64]*fetched{}, queue: make(chan agentapi.Run, 1)}
	w.update(agentapi.Run{ID: 7, Seq: 3, Status: agentapi.StatusRunning})
	w.update(agentapi.Run{ID: 7, Seq: 2, Status: agentapi.StatusQueued})
	w.update(agentapi.Run{ID: 8, Seq: 1, Status: agentapi.StatusDone})
	if r := w.runs[7]; r.Seq != 3 || r.Status != agentapi.StatusRunning || len(w.runs) != 1 {
		t.Errorf("runs %+v", w.runs)
	}
	if n := strings.Count(out.String(), "\n"); n != 1 {
		t.Errorf("%d lines:\n%s", n, out.String())
	}
}

// TestHeartbeatsGoOnWhileTheFilesCome: the run has ended, and its file
// takes longer than a heartbeat to come: the heartbeats go on, naming it.
func TestHeartbeatsGoOnWhileTheFilesCome(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.heartbeat = 5 * time.Millisecond
	run := h.f.addRun(agentapi.KindImage, 1, agentapi.StatusDone)
	h.f.set(func() {
		h.f.step(h.f.runs.runs[run])
		h.f.runs.downloadDelay = 100 * time.Millisecond
	})
	lines := h.run("wait", ids(run)[0], "--out", t.TempDir()).stream(t)
	beats := 0
	for _, l := range lines {
		if l.Event == agentapi.LineHeartbeat {
			beats++
			if !slices.Equal(l.Running, []int64{run}) {
				t.Errorf("heartbeat %+v", l)
			}
		}
	}
	if beats == 0 {
		t.Errorf("no heartbeat while the file came: %+v", lines)
	}
}

// TestAWaitKeepsTheHintOfItsCode: signed out during a wait, the hint is
// framy login, not framy wait, which fails the same way.
func TestAWaitKeepsTheHintOfItsCode(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	run := h.f.addRun(agentapi.KindImage, 1)
	h.f.set(func() {
		h.f.runs.streamRefusal = &fakeRefusal{status: 401, body: agentapi.Error{Code: agentapi.ErrSignIn, Message: "sign in again"}}
	})
	r := h.run("wait", ids(run)[0], "--out", t.TempDir())
	lines := r.stream(t)
	if e := lines[len(lines)-1].Error; r.code != agentapi.ExitPerson || e == nil || e.Code != agentapi.ErrSignIn || e.Hint != "framy login" {
		t.Errorf("exit %d, error %+v", r.code, e)
	}
}

// TestTheTimeEndsAWaitWhoseLastAskFailed: framy is down for the last asks
// before --timeout ends. The runs go on: exit 7, with the failed ask in the
// message, not exit 6, which would have the agent stop.
func TestTheTimeEndsAWaitWhoseLastAskFailed(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	run := h.f.addRun(agentapi.KindImage, 1, agentapi.StatusRunning)
	h.f.set(func() {
		h.f.runs.tooManyStreams = -1
		h.f.runs.failPollsFrom = 3
	})
	r := h.run("wait", ids(run)[0], "--timeout", "20", "--out", t.TempDir())
	lines := r.stream(t)
	if e := lines[len(lines)-1].Error; r.code != agentapi.ExitWaitTimeout || e == nil || e.Code != agentapi.ErrWaitTimeout ||
		!strings.Contains(e.Message, "the last ask failed: framy is restarting") || !slices.Equal(e.Runs, []int64{run}) {
		t.Errorf("exit %d, error %+v", r.code, e)
	}
}

// TestACancelledOrExpiredRunEndsTheWait: the run's end is the code of its
// job, and no hint: waiting again gives the same end.
func TestACancelledOrExpiredRunEndsTheWait(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	out := t.TempDir()
	cancelled := h.f.addRun(agentapi.KindImage, 1)
	h.run("cancel", ids(cancelled)[0]).data(t, &agentapi.RunResult{})
	r := h.run("wait", ids(cancelled)[0], "--out", out)
	lines := r.stream(t)
	res := lines[len(lines)-1]
	if e := res.Error; r.code != agentapi.ExitFailed || e == nil || e.Code != agentapi.ErrCancelled || e.Hint != "" ||
		!strings.Contains(e.Message, "ended cancelled") || len(res.Data) != 1 || res.Data[0].Run.Status != agentapi.StatusCancelled {
		t.Errorf("exit %d, result %+v", r.code, res)
	}

	expired := h.f.addRun(agentapi.KindVideo, 1, agentapi.StatusRunning, agentapi.StatusDone)
	h.f.set(func() { h.f.runs.runs[expired].fails = map[int]string{0: agentapi.ErrExpired} })
	r = h.run("wait", ids(expired)[0], "--out", out)
	lines = r.stream(t)
	res = lines[len(lines)-1]
	if e := res.Error; r.code != agentapi.ExitCode(agentapi.ErrExpired) || e == nil || e.Code != agentapi.ErrExpired || e.Hint != "" ||
		len(res.Data) != 1 || res.Data[0].Run.Status != agentapi.StatusFailed || res.Data[0].Run.Jobs[0].Status != agentapi.StatusExpired {
		t.Errorf("exit %d, result %+v", r.code, res)
	}
}

// TestNoWaitGivesTheRunAtDataRunID: what a run with --no-wait gives is the
// run as a wait gives it, so its id is data.run.id, and the texts an agent
// reads say so.
func TestNoWaitGivesTheRunAtDataRunID(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	var d struct {
		Run struct {
			ID int64 `json:"id"`
		} `json:"run"`
	}
	h.run("image", "a fox", "--model", "gpt-image-2.6-flare", "--no-wait").data(t, &d)
	if d.Run.ID != 813 {
		t.Errorf("data %+v", d)
	}
	docs, err := os.ReadFile(filepath.Join("..", "..", "docs", "agents.md"))
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"SKILL.md": string(skillpkg.Render("v0.1.0")), "docs/agents.md": string(docs)} {
		if !strings.Contains(text, "`data.run.id`") {
			t.Errorf("%s does not say the run's id is data.run.id", name)
		}
	}
}

func TestDownloads(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	out := t.TempDir()
	run := h.f.addRun(agentapi.KindImage, 1, agentapi.StatusDone)
	id := ids(run)[0]

	// A link that ran out is had anew from GET runs/{id}.
	h.f.set(func() { h.f.runs.linkFails = 1 })
	lines := h.run("wait", id, "--out", out).stream(t)
	if res := lines[len(lines)-1]; res.OK == nil || !*res.OK || len(res.Data[0].Files) != 1 || h.asked(getsOf) != 1 {
		t.Fatalf("result %+v, %d gets", res, h.asked(getsOf))
	}

	// A link refused again is storage_unavailable: exit 6, and framy wait
	// fetches it.
	out = t.TempDir()
	h.f.set(func() { h.f.runs.linkFails = 2 })
	r := h.run("wait", id, "--out", out)
	if r.code != agentapi.ExitUnavailable {
		t.Errorf("exit %d", r.code)
	}
	lines = r.stream(t)
	res := lines[len(lines)-1]
	if e := res.Error; e == nil || e.Code != agentapi.ErrStorageUnavailable || e.Hint != "framy wait "+id+" --out "+out || !strings.Contains(e.Message, "403") {
		t.Errorf("error %+v", res.Error)
	}
	if len(res.Data) != 1 || res.Data[0].Run.ID != run || len(res.Data[0].Files) != 0 {
		t.Errorf("data %+v", res.Data)
	}
	if entries, _ := os.ReadDir(out); len(entries) != 0 {
		t.Errorf("a failed download left %v", entries)
	}
	lines = h.run("wait", id, "--out", out).stream(t)
	if res := lines[len(lines)-1]; res.OK == nil || !*res.OK {
		t.Errorf("result %+v", res)
	}

	// A file that came short is not kept under its name.
	h.f.set(func() { h.f.runs.shortBy = 3 })
	short := h.f.addRun(agentapi.KindImage, 1, agentapi.StatusDone)
	out = t.TempDir()
	r = h.run("wait", ids(short)[0], "--out", out)
	lines = r.stream(t)
	if e := lines[len(lines)-1].Error; r.code != agentapi.ExitUnavailable || e == nil || e.Code != agentapi.ErrStorageUnavailable || !strings.Contains(e.Message, "bytes") {
		t.Errorf("exit %d, error %+v", r.code, e)
	}
	if entries, _ := os.ReadDir(out); len(entries) != 0 {
		t.Errorf("a short download left %v", entries)
	}

	// A folder that cannot be made is the CLI's own failure.
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	e := h.run("wait", id, "--out", filepath.Join(file, "sub")).failed(t, agentapi.ExitFailed, agentapi.ErrLocal)
	if e["field"] != "out" || e["hint"] != nil || !strings.Contains(e["message"].(string), "give another folder with --out") {
		t.Errorf("error %v", e)
	}
}

// A free voice whose day's free requests are spent ends with exit 4 and, as
// the next command, the same text on the paid model named instead as a dry
// run, so the person sees its price first; after framy wait, its card.
func TestAFreeVoiceOverTheDailyLimitHintsAtItsPaidTwin(t *testing.T) {
	failed := agentapi.Run{ID: 90, Status: agentapi.StatusFailed, Jobs: []agentapi.Job{{ID: 90, Status: "failed", Error: &agentapi.Error{
		Code: agentapi.ErrFreeDaily, Message: "S3 Pro's free requests on your OpenRouter key are spent for today",
		Instead: &agentapi.Instead{Model: "fish-audio/s2.1-pro", Estimate: &agentapi.Estimate{Kind: agentapi.EstimateExact, Shown: 0.003, Label: "$0.003"}},
	}}}}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"speech", "The fox is back.", "--model", "s3-pro", "--voice", "anna"}, `framy speech 'The fox is back.' --voice anna --model fish-audio/s2.1-pro --dry-run`},
		{[]string{"speech", "--model=s3-pro", "--voice", "anna", "--", "-a fox"}, `framy speech --voice anna --model fish-audio/s2.1-pro --dry-run -- '-a fox'`},
		{[]string{"speech", "--dry-run", "--model", "s3-pro", "hi"}, `framy speech --dry-run hi --model fish-audio/s2.1-pro`},
		{[]string{"wait", "90"}, "framy model fish-audio/s2.1-pro"},
	} {
		x := &Exec{Env: &Env{Args: c.args, GOOS: "linux", Getenv: func(string) string { return "" }}, Cmd: &Command{Name: c.args[0], Repeat: true}}
		f := x.runFailure(failed)
		if f.Code != agentapi.ErrFreeDaily || f.Exit != agentapi.ExitMoney || f.Hint != c.want || f.CLIError.Instead == nil {
			t.Errorf("%q: %s exit %d hint %q, want %q", c.args, f.Code, f.Exit, f.Hint, c.want)
		}
	}
}

func TestAFailedRunEndsWithItsJobsCode(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	h.f.set(func() { h.f.runs.fails = map[int]string{0: "moderation"} })
	r := h.run("image", "a fox", "--model", "gpt-image-2.6-flare", "--out", t.TempDir())
	if r.code != agentapi.ExitRefused {
		t.Errorf("exit %d", r.code)
	}
	lines := r.stream(t)
	res := lines[len(lines)-1]
	// No hint: running the command again starts another run.
	if e := res.Error; e == nil || e.Code != "moderation" || e.Hint != "" || !strings.Contains(e.Message, "run 813 ended failed") {
		t.Errorf("error %+v", res.Error)
	}
	if len(res.Data) != 1 || res.Data[0].Run.Status != agentapi.StatusFailed {
		t.Errorf("data %+v", res.Data)
	}

	// A provider that was down is exit 6, and still no hint: the same
	// command is a new run, paid again.
	h.f.set(func() { h.f.runs.fails = map[int]string{0: agentapi.ErrUnavailable} })
	r = h.run("image", "a fox", "--model", "gpt-image-2.6-flare", "--out", t.TempDir())
	lines = r.stream(t)
	if e := lines[len(lines)-1].Error; r.code != agentapi.ExitUnavailable || e == nil || e.Code != agentapi.ErrUnavailable || e.Hint != "" {
		t.Errorf("exit %d, error %+v", r.code, e)
	}
}

func TestAStoppedWaitNamesTheRuns(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	run := h.f.addRun(agentapi.KindImage, 1)
	ctx, cancel := context.WithCancel(context.Background())
	h.ctx = ctx
	time.AfterFunc(50*time.Millisecond, cancel)
	out := t.TempDir()
	r := h.run("wait", ids(run)[0], "--out", out)
	lines := r.stream(t)
	if e := lines[len(lines)-1].Error; r.code != agentapi.ExitFailed || e == nil || e.Code != agentapi.ErrInterrupted || e.Hint != "framy wait "+ids(run)[0]+" --out "+out {
		t.Errorf("exit %d, error %+v", r.code, e)
	}
}

func TestWaitRefusals(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	run := h.f.addRun(agentapi.KindImage, 1)
	e := h.run("wait", ids(run)[0], "999").failed(t, agentapi.ExitUsage, agentapi.ErrNotFound)
	if runs, _ := e["runs"].([]any); len(runs) != 1 || runs[0] != float64(999) || e["hint"] != "framy jobs" {
		t.Errorf("error %v", e)
	}
	h.run("wait", "the-fox").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	h.run("wait").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	h.run("wait", ids(run)[0], "--timeout", "0").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
}

func TestGet(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	out := t.TempDir()
	run := h.f.addRun(agentapi.KindImage, 2, agentapi.StatusDone)
	h.f.set(func() { h.f.step(h.f.runs.runs[run]) })
	var rr agentapi.RunResult
	h.run("get", ids(run + 1)[0], "--out", out).data(t, &rr)
	if rr.Run.ID != run || rr.Run.Status != agentapi.StatusDone || len(rr.Files) != 2 || rr.Files[1] != filepath.Join(out, ids(run)[0]+"-2.png") {
		t.Errorf("run %+v", rr)
	}
	for _, f := range rr.Files {
		if _, err := os.Stat(f); err != nil {
			t.Error(err)
		}
	}
	// A run that goes on has no files yet.
	going := h.f.addRun(agentapi.KindVideo, 1)
	rr = agentapi.RunResult{}
	h.run("get", ids(going)[0], "--out", out).data(t, &rr)
	if rr.Run.Status != agentapi.StatusQueued || rr.Files == nil || len(rr.Files) != 0 {
		t.Errorf("run %+v", rr)
	}
	h.run("get", "999").failed(t, agentapi.ExitUsage, agentapi.ErrNotFound)

	h.term = true
	r := h.run("get", ids(run)[0], "--out", out)
	for _, want := range []string{"run " + ids(run)[0] + ", openai/gpt-image-2.6-flare: done, 2 results", "paid: openrouter, key ...x7Qk, $0.08"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
}

func TestCancel(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	queued := h.f.addRun(agentapi.KindImage, 1)
	var rr agentapi.RunResult
	h.run("cancel", ids(queued)[0]).data(t, &rr)
	if rr.Run.Status != agentapi.StatusCancelled || rr.Run.Jobs[0].Error == nil || rr.Run.Jobs[0].Error.Code != agentapi.ErrCancelled {
		t.Errorf("run %+v", rr.Run)
	}
	// Twice is the same.
	h.run("cancel", ids(queued)[0]).data(t, &rr)

	running := h.f.addRun(agentapi.KindImage, 1)
	h.f.set(func() {
		fr := h.f.runs.runs[running]
		fr.run.Jobs[0].Status = agentapi.StatusRunning
		fr.run.Status = agentapi.StatusRunning
	})
	e := h.run("cancel", ids(running)[0]).failed(t, agentapi.ExitRefused, agentapi.ErrJobRunning)
	if e["hint"] != "framy wait "+ids(running)[0] {
		t.Errorf("error %v", e)
	}

	// A job running and one queued: the cancel takes the queued one, and a
	// cancel again, or the CLI's own retry after a lost answer, finds
	// nothing queued, which is still a cancel done.
	both := h.f.addRun(agentapi.KindImage, 2)
	h.f.set(func() {
		fr := h.f.runs.runs[both]
		fr.run.Jobs[0].Status = agentapi.StatusRunning
		h.f.settle(fr)
	})
	for range 2 {
		rr = agentapi.RunResult{}
		h.run("cancel", ids(both)[0]).data(t, &rr)
		if rr.Run.ID != both || rr.Run.Jobs[1].Status != agentapi.StatusCancelled || rr.Run.Jobs[0].Status != agentapi.StatusRunning {
			t.Errorf("run %+v", rr.Run)
		}
	}
	h.run("cancel", "999").failed(t, agentapi.ExitUsage, agentapi.ErrNotFound)
}

func TestJobs(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	var all []int64
	for range 5 {
		all = append(all, h.f.addRun(agentapi.KindImage, 1, agentapi.StatusDone))
	}
	h.f.set(func() {
		for _, id := range all[:4] {
			h.f.step(h.f.runs.runs[id])
		}
		// all[1] runs, all[3] is queued, all[4] has not moved yet.
		h.f.runs.runs[all[1]].run.Status = agentapi.StatusRunning
		h.f.runs.runs[all[3]].run.Status = agentapi.StatusQueued
	})
	// Each page is read afresh: a page without before leaves it out.
	jobs := func(args ...string) agentapi.RunsBrief {
		t.Helper()
		var page agentapi.RunsBrief
		h.run(append([]string{"jobs"}, args...)...).data(t, &page)
		return page
	}
	page := jobs("--limit", "2")
	if len(page.Runs) != 2 || page.Runs[0].ID != all[4] || page.Runs[1].ID != all[3] || page.Before != all[3] {
		t.Fatalf("page %+v", page)
	}
	page = jobs("--limit", "2", "--before", ids(page.Before)[0])
	if len(page.Runs) != 2 || page.Runs[0].ID != all[2] {
		t.Errorf("page %+v", page)
	}
	if r := page.Runs[0]; r.Prompt == "" || r.Model == "" || r.Results != 1 || r.Kind != agentapi.KindImage {
		t.Errorf("a run in short %+v", r)
	}
	// --full is the runs whole.
	var full agentapi.Runs
	h.run("jobs", "--full", "--limit", "2").data(t, &full)
	if len(full.Runs) != 2 || len(full.Runs[0].Jobs) == 0 || full.Runs[0].Request.Prompt == "" || full.Before != all[3] {
		t.Errorf("full %+v", full)
	}
	page = jobs("--status", "running")
	if len(page.Runs) != 1 || page.Runs[0].ID != all[1] || page.Before != 0 {
		t.Errorf("running %+v", page)
	}

	// --running is queued and running, newest first.
	page = jobs("--running")
	got := []int64{}
	for _, r := range page.Runs {
		got = append(got, r.ID)
	}
	if !slices.Equal(got, []int64{all[4], all[3], all[1]}) || page.Before != 0 {
		t.Errorf("--running %v before %d", got, page.Before)
	}
	// Full, it goes on after its last run.
	page = jobs("--running", "--limit", "2")
	if len(page.Runs) != 2 || page.Before != all[3] {
		t.Errorf("--running full %+v", page)
	}
	// A page of the server that stopped early keeps the merge from
	// passing runs it did not scan.
	h.f.set(func() { h.f.runs.scanLimit = 2 })
	page = jobs("--running")
	if len(page.Runs) != 2 || page.Runs[1].ID != all[3] || page.Before != all[3] {
		t.Errorf("--running early %+v", page)
	}
	page = jobs("--running", "--before", ids(page.Before)[0])
	if len(page.Runs) != 1 || page.Runs[0].ID != all[1] {
		t.Errorf("--running next %+v", page)
	}
	h.f.set(func() { h.f.runs.scanLimit = 0 })

	h.run("jobs", "--running", "--status", "done").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	h.run("jobs", "--limit", "51").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)

	h.term = true
	r := h.run("jobs", "--limit", "2")
	if !strings.Contains(r.stdout, ids(all[4])[0]+"  ") || !strings.Contains(r.stdout, "more: framy jobs --before "+ids(all[3])[0]) {
		t.Errorf("text:\n%s", r.stdout)
	}
}
