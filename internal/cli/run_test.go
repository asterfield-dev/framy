// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// picture writes a PNG of w by h named name in dir.
func picture(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func (h *harness) signIn() { h.saveToken(h.f.srv.URL, h.f.token, 0o600) }

// inspect shows the card of model, so the gate lets its runs through.
func (h *harness) inspect(model string) {
	h.t.Helper()
	if r := h.run("model", model); r.code != 0 {
		h.t.Fatalf("framy model %s: exit %d %s", model, r.code, r.stdout)
	}
}

// lastStart is the body of the last POST runs.
func (h *harness) lastStart(t *testing.T) agentapi.RunRequest {
	t.Helper()
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	if len(h.f.runs.starts) == 0 {
		t.Fatal("no run was started")
	}
	return h.f.runs.starts[len(h.f.runs.starts)-1]
}

// counts are what the fake saw of uploads and runs.
func (h *harness) counts() (pictures, clips, puts, starts int) {
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	r := h.f.runs
	return len(r.pictures), len(r.clipAsks), len(r.puts), len(r.starts)
}

func TestImageRunStartsAfterTheGate(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	ref := picture(t, t.TempDir(), "ref.png", 8, 6)
	args := []string{"image", "a red fox in fresh snow", "--model", "gpt-image-2.6-flare", "--aspect", "16:9", "--ref", ref, "--count", "2", "--no-wait"}

	// The first run of a model stops at the gate with its card, after the
	// quote and before anything goes up.
	e := h.run(args...).failed(t, agentapi.ExitInspect, agentapi.ErrInspectFirst)
	if card, _ := e["card"].(map[string]any); card["id"] != "openai/gpt-image-2.6-flare" {
		t.Errorf("card %v", e["card"])
	}
	if len(h.f.cat.quotes) != 1 || h.lastQuote(t).Inputs[0].Meta == nil {
		t.Errorf("the quote before the gate: %+v", h.f.cat.quotes)
	}
	if p, c, _, s := h.counts(); p+c+s != 0 {
		t.Errorf("uploaded %d pictures and %d clips and started %d runs before the gate", p, c, s)
	}

	// The same command again runs.
	var out agentapi.RunResult
	h.run(args...).data(t, &out)
	if out.Run.ID != 813 || out.Run.Status != agentapi.StatusQueued || out.Run.Plan == nil || out.Files == nil || len(out.Files) != 0 {
		t.Errorf("run %+v", out)
	}
	req := h.lastStart(t)
	if req.Kind != "image" || req.Model != "openai/gpt-image-2.6-flare" || req.Prompt != "a red fox in fresh snow" || req.Pay != "auto" ||
		req.Fields["aspect"] != "16:9" || req.Fields["count"] != float64(2) || req.Deliver {
		t.Errorf("request %+v", req)
	}
	// The picture went up as a picture, and the run names it by its id.
	if p, c, _, _ := h.counts(); p != 1 || c != 0 || h.f.runs.pictures[0] != "image/png" {
		t.Errorf("uploads: %d pictures %v, %d clips", p, h.f.runs.pictures, c)
	}
	if len(req.Inputs) != 1 || req.Inputs[0] != (agentapi.Input{Role: "ref", File: 101}) {
		t.Errorf("inputs %+v", req.Inputs)
	}
	// What the plan showed goes with the run.
	want := agentapi.Shown{Source: "openrouter", Offer: "openrouter:openai/gpt-image-2.6-flare", Last4: "x7Qk", USD: 0.04355}
	if req.Shown == nil || *req.Shown != want {
		t.Errorf("shown %+v, want %+v", req.Shown, want)
	}
	if k := h.f.runs.runKeys; len(k) != 1 || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(k[0]) {
		t.Errorf("Idempotency-Key %q", k)
	}

	// --deliver asks for the DM.
	h.run(append(args, "--deliver")...).data(t, &out)
	if !h.lastStart(t).Deliver {
		t.Error("--deliver did not ask for the DM")
	}
}

func TestEveryRole(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	dir := t.TempDir()
	start := picture(t, dir, "start.png", 16, 9)
	end := picture(t, dir, "end.png", 16, 10)
	h.f.set(func() { h.f.runs.files[77] = fakeFile{contentType: "image/png"} })
	clip, sound, source := "filemeta/testdata/clip.mp4", "filemeta/testdata/tone.wav", "filemeta/testdata/frag.mp4"
	var out agentapi.RunResult
	h.run("video", "the fox runs off", "--model", "wan-3.0", "--start", start, "--end", end,
		"--ref", clip, "--ref", sound, "--ref", "@77", "--ref", clip, "--source", source,
		"--continue", "800-2", "--duration", "5", "--sound=false", "--no-wait").data(t, &out)
	req := h.lastStart(t)
	// Inputs keep the order of the flags; a path given twice went up once.
	got := []string{}
	for _, in := range req.Inputs {
		got = append(got, in.Role+" "+strconvI(in.File))
	}
	if want := []string{"start 101", "end 102", "ref 103", "ref 104", "ref 77", "ref 103", "source 105"}; !slices.Equal(got, want) {
		t.Errorf("inputs %v, want %v", got, want)
	}
	if req.Continue == nil || *req.Continue != (agentapi.Continue{Run: 800, Result: 2}) {
		t.Errorf("continue %+v", req.Continue)
	}
	if req.Fields["duration"] != float64(5) || req.Fields["sound"] != false {
		t.Errorf("fields %v", req.Fields)
	}
	// Pictures as the body of POST /api/uploads; clips and sounds by the
	// presigned PUT of exactly their length, with no token, and taken.
	p, c, puts, _ := h.counts()
	if p != 2 || c != 3 || puts != 3 || h.f.runs.takes != 3 {
		t.Fatalf("%d pictures, %d clip links, %d puts, %d takes", p, c, puts, h.f.runs.takes)
	}
	info, _ := os.Stat(clip)
	if h.f.runs.puts[0] != "video/mp4 "+strconvI(info.Size())+" " || !strings.HasPrefix(h.f.runs.puts[1], "audio/") {
		t.Errorf("puts %q", h.f.runs.puts)
	}
	if h.f.runs.clipAsks[0] != info.Size() {
		t.Errorf("asked a link for %d bytes", h.f.runs.clipAsks[0])
	}

	// A prompt after -- and from stdin.
	h.run("video", "--model", "wan-3.0", "--no-wait", "--", "-1 degrees outside").data(t, &out)
	if h.lastStart(t).Prompt != "-1 degrees outside" {
		t.Errorf("prompt %q", h.lastStart(t).Prompt)
	}
	h.stdin = "a fox from stdin\n"
	h.run("video", "--model", "wan-3.0", "--prompt-file", "-", "--no-wait").data(t, &out)
	if h.lastStart(t).Prompt != "a fox from stdin" {
		t.Errorf("prompt %q", h.lastStart(t).Prompt)
	}
}

func strconvI(n int64) string { return strconv.FormatInt(n, 10) }

func TestDryRun(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	clip := "filemeta/testdata/clip.mp4"
	var d agentapi.DryRun
	h.run("video", "a fox trots", "--model", "wan-3.0", "--ref", clip, "--duration", "10", "--dry-run").data(t, &d)
	if d.Card == nil || d.Card.ID != "alibaba/wan-3.0" || d.Plan.Model != "alibaba/wan-3.0" || d.Plan.Payer.Source != "openrouter" ||
		d.Plan.Estimate.Label != "$0.50" || len(d.Plan.Fields) == 0 {
		t.Fatalf("dry run %+v", d)
	}
	if f := d.Plan.Fields[0]; f.Name != "duration" || f.Value != float64(10) || f.SetBy != agentapi.SetByYou {
		t.Errorf("field %+v", f)
	}
	// Nothing went up and nothing started.
	if p, c, puts, s := h.counts(); p+c+puts+s != 0 {
		t.Errorf("a dry run uploaded or started: %d %d %d %d", p, c, puts, s)
	}
	// The card was printed with the plan, so the next dry run leaves it
	// out and the run passes the gate.
	var again agentapi.DryRun
	h.run("video", "a fox trots", "--model", "wan-3.0", "--dry-run").data(t, &again)
	if again.Card != nil {
		t.Error("the card came twice")
	}
	var out agentapi.RunResult
	h.run("video", "a fox trots", "--model", "wan-3.0", "--no-wait").data(t, &out)

	// In text the dry run prints the plan and the whole card, which then
	// counts as shown.
	h.term = true
	r := h.run("video", "a fox", "--model", "seedance-2.5", "--dry-run")
	for _, want := range []string{"bytedance/seedance-2.5, video: $1.17 for 1 result in 1 job", "payer: openrouter, key ...x7Qk",
		"Seedance 2.5 (bytedance/seedance-2.5, short id seedance-2.5)", "fields\n  --duration", "nothing ran: this was a dry run"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
	if c, ok := h.seen("bytedance/seedance-2.5"); !ok || c.CardVersion != "seed-1" {
		t.Errorf("seen %+v", c)
	}
	h.term = false
	h.run("video", "a fox", "--model", "seedance-2.5", "--no-wait").data(t, &out)
}

func TestRunRefusals(t *testing.T) {
	notes := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(notes, []byte("plain words, not a picture"), 0o644); err != nil {
		t.Fatal(err)
	}
	big := "filemeta/testdata/clip.mp4"
	for _, c := range []struct {
		name  string
		args  []string
		setup func(h *harness)
		exit  int
		code  string
		field string
		hint  string
		plan  bool
	}{
		{name: "no model", args: []string{"image", "a fox"}, exit: 2, code: agentapi.ErrUsage, field: "model", hint: "framy pick --kind image"},
		{name: "no prompt", args: []string{"video", "--model", "wan-3.0"}, exit: 2, code: agentapi.ErrUsage, field: "prompt"},
		{name: "not a picture", args: []string{"image", "a fox", "--model", "gpt-image-2.6-flare", "--ref", notes}, exit: 2, code: agentapi.ErrBadRequest, field: "ref"},
		{name: "unknown model", args: []string{"image", "a fox", "--model", "nope"}, exit: 2, code: agentapi.ErrUnknownModel, hint: "framy models"},
		{name: "sign in", args: []string{"image", "a fox", "--model", "gpt-image-2.6-flare"}, setup: func(h *harness) { h.saveToken(h.f.srv.URL, tok("z"), 0o600) },
			exit: 3, code: agentapi.ErrSignIn, hint: "framy login"},
		{name: "no free slot", args: []string{"image", "a fox", "--model", "gpt-image-2.6-flare"},
			setup: func(h *harness) {
				h.f.runs.planRefusal = &agentapi.Error{Code: agentapi.ErrNoPayer, Message: "no key of yours can pay for this run"}
			},
			exit: 4, code: agentapi.ErrNoPayer, hint: "framy status", plan: true},
		{name: "payer changed", args: []string{"image", "a fox", "--model", "gpt-image-2.6-flare"},
			setup: func(h *harness) {
				h.f.runs.startRefusal = &fakeRefusal{status: http.StatusConflict, body: agentapi.Error{Code: agentapi.ErrPayerChanged, Plan: &agentapi.Plan{Model: "openai/gpt-image-2.6-flare"}}}
			},
			exit: 4, code: agentapi.ErrPayerChanged, hint: "framy image 'a fox' --model gpt-image-2.6-flare --dry-run", plan: true},
		{name: "price changed", args: []string{"image", "a fox", "--model", "gpt-image-2.6-flare"},
			setup: func(h *harness) {
				h.f.runs.startRefusal = &fakeRefusal{status: http.StatusConflict, body: agentapi.Error{Code: agentapi.ErrPriceChanged, Plan: &agentapi.Plan{Model: "openai/gpt-image-2.6-flare"}}}
			},
			exit: 4, code: agentapi.ErrPriceChanged, hint: "framy image 'a fox' --model gpt-image-2.6-flare --dry-run", plan: true},
		{name: "unsupported field", args: []string{"image", "a fox", "--model", "gpt-image-2.6-flare", "--upscale", "2"},
			exit: 5, code: agentapi.ErrUnsupportedField, field: "upscale", hint: "framy model gpt-image-2.6-flare"},
		{name: "wrong inputs", args: []string{"video", "a fox", "--model", "wan-3.0"},
			setup: func(h *harness) {
				h.f.runs.startRefusal = &fakeRefusal{status: http.StatusUnprocessableEntity, body: agentapi.Error{Code: agentapi.ErrWrongInputs, Field: "start"}}
			},
			exit: 5, code: agentapi.ErrWrongInputs, field: "start"},
		{name: "clip too large", args: []string{"video", "a fox", "--model", "wan-3.0", "--ref", big},
			setup: func(h *harness) { h.f.runs.maxClip = 100 }, exit: 5, code: agentapi.ErrTooLarge, field: "ref"},
		{name: "clip too long", args: []string{"video", "a fox", "--model", "wan-3.0", "--ref", big},
			setup: func(h *harness) {
				h.f.runs.taskError = &fakeRefusal{status: http.StatusUnprocessableEntity, body: agentapi.Error{Code: "video_too_long",
					Extra: map[string]json.RawMessage{"seconds": json.RawMessage("72.5"), "max_seconds": json.RawMessage("60")}}}
			}, exit: 5, code: "video_too_long", field: "ref"},
		{name: "bucket refused", args: []string{"video", "a fox", "--model", "wan-3.0", "--ref", big},
			setup: func(h *harness) { h.f.runs.putStatus = http.StatusForbidden }, exit: 6, code: agentapi.ErrStorageUnavailable, field: "ref"},
		{name: "framy down", args: []string{"video", "a fox", "--model", "wan-3.0"},
			setup: func(h *harness) {
				h.f.runs.startRefusal = &fakeRefusal{status: http.StatusServiceUnavailable, body: agentapi.Error{Code: agentapi.ErrUnavailable}}
			},
			exit: 6, code: agentapi.ErrUnavailable, hint: "framy video 'a fox' --model wan-3.0"},
		{name: "not inspected", args: []string{"video", "a fox", "--model", "seedance-2.5"}, exit: 8, code: agentapi.ErrInspectFirst,
			hint: "framy video 'a fox' --model seedance-2.5"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			h.signIn()
			h.inspect("wan-3.0")
			h.inspect("gpt-image-2.6-flare")
			if c.setup != nil {
				h.f.set(func() { c.setup(h) })
			}
			e := h.run(c.args...).failed(t, c.exit, c.code)
			if c.field != "" && e["field"] != c.field {
				t.Errorf("field %v, want %s", e["field"], c.field)
			}
			if c.hint != "" && e["hint"] != c.hint {
				t.Errorf("hint %v, want %s", e["hint"], c.hint)
			}
			if _, ok := e["plan"].(map[string]any); ok != c.plan {
				t.Errorf("plan %v", e["plan"])
			}
		})
	}
}

func TestBusyIsWaitedOut(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() { h.f.runs.busy = 2 })
	var out agentapi.RunResult
	h.run("video", "a fox", "--model", "wan-3.0", "--ref", "filemeta/testdata/clip.mp4", "--no-wait").data(t, &out)
	if h.f.runs.takes != 3 {
		t.Errorf("takes %d", h.f.runs.takes)
	}
	waits := 0
	for _, d := range h.clock.sleeps {
		if d == 10*time.Second {
			waits++
		}
	}
	if waits != 2 {
		t.Errorf("sleeps %v: busy's Retry-After twice", h.clock.sleeps)
	}
}

// TestAnUnknownOutcomeStartsNothingTwice loses the answer of POST runs: the
// same command again sends the same key, though its picture goes up again
// under a new id, and gets the run the first started.
func TestAnUnknownOutcomeStartsNothingTwice(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	ref := picture(t, t.TempDir(), "ref.png", 4, 4)
	args := []string{"image", "a fox", "--model", "gpt-image-2.6-flare", "--ref", ref, "--no-wait"}
	h.f.set(func() { h.f.runs.startDrop = true })
	e := h.run(args...).failed(t, agentapi.ExitUnavailable, agentapi.ErrNetwork)
	if e["hint"] != "framy image 'a fox' --model gpt-image-2.6-flare --ref "+ref+" --no-wait" {
		t.Errorf("hint %v", e["hint"])
	}
	h.f.set(func() { h.f.runs.startDrop = false })
	h.term = true
	r := h.run(args...)
	if r.code != 0 || !strings.Contains(r.stdout, "the same command started this run before") || !strings.Contains(r.stdout, "run 813") {
		t.Errorf("exit %d:\n%s%s", r.code, r.stdout, r.stderr)
	}
	// The client tried a few times, and the second command once, all with
	// one key; one run started.
	keys, runs := h.runKeys()
	first := keys[0]
	if len(distinct(keys)) != 1 || len(runs) != 1 {
		t.Errorf("keys %v, runs %v", keys, runs)
	}
	if p, _, _, _ := h.counts(); p != 2 {
		t.Errorf("pictures %d: the second command uploads again", p)
	}
	// Answered, the key is gone: the same command once more is a new run.
	h.term = false
	var out agentapi.RunResult
	h.run(args...).data(t, &out)
	last := func() string { k, _ := h.runKeys(); return k[len(k)-1] }
	if out.Run.ID != 814 || last() == first {
		t.Errorf("run %d with key %s", out.Run.ID, last())
	}
	// A changed file is another command, with a key of its own, kept the
	// same way.
	picture(t, filepath.Dir(ref), "ref.png", 5, 5)
	h.f.set(func() { h.f.runs.startDrop = true })
	h.run(args...).failed(t, agentapi.ExitUnavailable, agentapi.ErrNetwork)
	dropped := last()
	h.f.set(func() { h.f.runs.startDrop = false })
	h.run(args...).data(t, &out)
	if last() != dropped || dropped == first || out.Run.ID != 815 {
		t.Errorf("keys %v, run %d", keys, out.Run.ID)
	}
}

// runKeys are the Idempotency-Keys of POST runs so far, and the runs.
func (h *harness) runKeys() ([]string, []int64) {
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	return slices.Clone(h.f.runs.runKeys), slices.Clone(h.f.runs.order)
}

func distinct(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return slices.Compact(out)
}

// TestAPriceKnownOnlyAfterTheUpload runs a clip whose length the CLI cannot
// read: the quote prices it from the card, framy prices it exactly once it
// has the file and refuses the run as dearer, and the hint runs it again on
// the uploaded file, which goes up no more.
func TestAPriceKnownOnlyAfterTheUpload(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() { h.f.runs.dearerOnFiles = 1.5 })
	e := h.run("video", "a fox", "--model", "wan-3.0", "--ref", "filemeta/testdata/clip.webm", "--no-wait").failed(t, agentapi.ExitMoney, agentapi.ErrPriceChanged)
	plan, _ := e["plan"].(map[string]any)
	est, _ := plan["estimate"].(map[string]any)
	if est["shown"] != 1.5 {
		t.Errorf("plan %v", plan)
	}
	if e["hint"] != "framy video 'a fox' --model wan-3.0 --ref @101 --no-wait --dry-run" || !strings.Contains(e["message"].(string), "the files are uploaded") {
		t.Errorf("error %v", e)
	}
	// The hint shows the plan of the uploaded file, and the run then sends
	// what it showed.
	var d agentapi.DryRun
	h.run("video", "a fox", "--model", "wan-3.0", "--ref", "@101", "--dry-run").data(t, &d)
	if d.Plan.Estimate.Shown != 1.5 {
		t.Errorf("dry run %+v", d.Plan.Estimate)
	}
	var out agentapi.RunResult
	h.run("video", "a fox", "--model", "wan-3.0", "--ref", "@101", "--no-wait").data(t, &out)
	if _, c, _, _ := h.counts(); c != 1 {
		t.Errorf("the clip went up %d times", c)
	}
	if s := h.lastStart(t).Shown; s == nil || s.USD != 1.5 {
		t.Errorf("shown %+v", s)
	}
}

func TestWithUploads(t *testing.T) {
	up := uploads{"a.png": 5, "b c.mp4": 6}
	got := withUploads([]string{"video", "x", "--ref", "a.png", "-start=a.png", "--end", "a.png.bak", "--source=b c.mp4", "--model", "a.png", "--", "--ref"}, up)
	want := []string{"video", "x", "--ref", "@5", "-start=@5", "--end", "a.png.bak", "--source=@6", "--model", "a.png", "--", "--ref"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestAStartedRunInText(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.term = true
	r := h.run("video", "a fox", "--model", "wan-3.0", "--ref", "filemeta/testdata/clip.mp4", "--no-wait")
	for _, want := range []string{"uploading filemeta/testdata/clip.mp4 (video/mp4, 4.1 KB)", "run 813, alibaba/wan-3.0: queued",
		"will be paid by openrouter, key ...x7Qk, $0.50", "page: " + h.f.srv.URL + "/r/813"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
}
