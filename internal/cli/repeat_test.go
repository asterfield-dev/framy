// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// seedsOf is a source of random bytes that gives these words, so that a test
// knows the seeds framy vary draws.
func seedsOf(words ...uint32) *bytes.Reader {
	var b []byte
	for _, w := range words {
		b = binary.BigEndian.AppendUint32(b, w)
	}
	return bytes.NewReader(b)
}

// sourceRun puts a finished run on the fake, as the site or an earlier
// command made it, with the request as the server would hold it.
func (h *harness) sourceRun(kind string, req agentapi.RunRequest) int64 {
	h.t.Helper()
	id := h.f.addRun(kind, 1, agentapi.StatusDone)
	h.f.set(func() {
		fr := h.f.runs.runs[id]
		fr.run.Request = req
		fr.script = nil
	})
	return id
}

func sourceVideo() agentapi.RunRequest {
	return agentapi.RunRequest{
		Kind: agentapi.KindVideo, Model: "alibaba/wan-3.0", Prompt: "the fox runs off", Pay: agentapi.PayOpenRouter,
		Fields:  map[string]any{"duration": float64(5), "seed": float64(7), "sound": true},
		Inputs:  []agentapi.Input{{Role: "start", File: 77}},
		Deliver: true,
	}
}

func (h *harness) startsSeen() []agentapi.RunRequest {
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	return slices.Clone(h.f.runs.starts)
}

func TestAgainSendsTheSameRequestAndACommandThatWasAnsweredMakesANewRun(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() { h.f.runs.files[77] = fakeFile{contentType: "image/png"} })
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())

	var first agentapi.RunResult
	h.run("again", ids(src)[0], "--no-wait").data(t, &first)
	if first.Run.ID == src || first.Run.Status != agentapi.StatusQueued || first.Run.Plan == nil {
		t.Errorf("run %+v", first.Run)
	}
	got := h.lastStart(t)
	// The same request: the model, the prompt, every field with the seed,
	// the inputs by id, the payer of the run. The plan it saw goes with it,
	// and the results go to Telegram only when asked.
	want := sourceVideo()
	want.Model = "alibaba/wan-3.0"
	want.Deliver = false
	want.Shown = &agentapi.Shown{Source: "openrouter", Offer: "openrouter:alibaba/wan-3.0", Last4: "x7Qk", USD: 0.5}
	if !jsonEqual(got, want) {
		t.Errorf("request\n got %s\nwant %s", mustJSON(got), mustJSON(want))
	}
	if q := h.lastQuote(t); q.Shown != nil || !jsonEqual(q.Fields, want.Fields) || q.Pay != "openrouter" {
		t.Errorf("quote %+v", q)
	}

	// The same command on purpose makes another run, under a key of its own.
	var second agentapi.RunResult
	h.run("again", ids(src)[0], "--no-wait", "--deliver", "--pay", "openai").data(t, &second)
	h.run("again", ids(src)[0], "--no-wait").data(t, &agentapi.RunResult{})
	if second.Run.ID == first.Run.ID {
		t.Errorf("again twice made run %d twice", second.Run.ID)
	}
	starts := h.startsSeen()
	if len(starts) != 3 || !starts[1].Deliver || starts[1].Pay != agentapi.PayOpenAI || starts[2].Deliver || starts[2].Pay != agentapi.PayOpenRouter {
		t.Errorf("starts %+v", starts)
	}
	keys := h.f.runs.runKeys
	if len(keys) != 3 || keys[0] == keys[1] || keys[1] == keys[2] || keys[0] == keys[2] {
		t.Errorf("keys %v", keys)
	}
}

func jsonEqual(a, b any) bool { return bytes.Equal(mustJSON(a), mustJSON(b)) }

// A run whose outcome is unknown starts nothing twice when the same command
// is run again: the key of an unknown outcome is kept, as for a run, and the
// one that was answered is forgotten.
func TestAgainAfterAnUnknownOutcomeStartsNothingTwice(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() { h.f.runs.files[77] = fakeFile{contentType: "image/png"} })
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())
	id := ids(src)[0]
	h.f.set(func() { h.f.runs.startDrop = true })

	e := h.run("again", id, "--no-wait").failed(t, agentapi.ExitUnavailable, agentapi.ErrNetwork)
	if e["hint"] != "framy again "+id+" --no-wait" {
		t.Errorf("hint %v", e["hint"])
	}
	h.f.set(func() { h.f.runs.startDrop = false })
	var out agentapi.RunResult
	r := h.run("again", id, "--no-wait")
	r.data(t, &out)
	if len(h.f.runs.keys) != 1 || len(h.startsSeen()) != 1 {
		t.Errorf("the run started %d times under %d keys", len(h.startsSeen()), len(h.f.runs.keys))
	}
	if k := h.f.runs.runKeys; len(k) < 2 || !allEqual(k) {
		t.Errorf("keys %v", k)
	}
	// The answered command forgot its key: the next one is a new run.
	h.run("again", id, "--no-wait").data(t, &out)
	if len(h.f.runs.keys) != 2 {
		t.Errorf("a command that was answered did not start a new run: %d keys", len(h.f.runs.keys))
	}
}

func allEqual(ss []string) bool {
	for _, s := range ss {
		if s != ss[0] {
			return false
		}
	}
	return true
}

func TestAgainDryRunPlansAndPricesFirst(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.f.set(func() { h.f.runs.files[77] = fakeFile{contentType: "image/png"} })
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())

	// The first plan of a model comes with its card, as a run's does.
	var dry agentapi.DryRun
	h.run("again", ids(src)[0], "--dry-run").data(t, &dry)
	if dry.Plan.Model != "alibaba/wan-3.0" || dry.Plan.Estimate.Shown != 0.5 || dry.Card == nil || dry.Runs != 0 {
		t.Errorf("dry run %+v", dry)
	}
	var seed any
	for _, f := range dry.Plan.Fields {
		if f.Name == "seed" {
			seed = f.Value
		}
	}
	if seed != float64(7) {
		t.Errorf("the plan has seed %v, not the run's", seed)
	}
	if n := len(h.startsSeen()); n != 0 || len(h.f.runs.pictures) != 0 {
		t.Errorf("a dry run started %d runs", n)
	}
	dry = agentapi.DryRun{}
	h.run("again", ids(src)[0], "--dry-run").data(t, &dry)
	if dry.Card != nil {
		t.Error("the card came twice")
	}

	// For a person.
	h.term = true
	r := h.run("again", ids(src)[0], "--dry-run")
	for _, want := range []string{"alibaba/wan-3.0", "nothing ran: this was a dry run"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
}

func TestAgainStopsAtTheGateAndAtARefusedPlan(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.f.set(func() { h.f.runs.files[77] = fakeFile{contentType: "image/png"} })
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())
	id := ids(src)[0]

	// A model whose card this machine has not shown: refused after the
	// quote, with the card.
	e := h.run("again", id, "--no-wait").failed(t, agentapi.ExitInspect, agentapi.ErrInspectFirst)
	if card, _ := e["card"].(map[string]any); card["id"] != "alibaba/wan-3.0" {
		t.Errorf("card %v", e["card"])
	}
	if len(h.startsSeen()) != 0 {
		t.Error("a run started before the gate")
	}

	// A plan the server would refuse stops there, a dry run included.
	h.inspect("wan-3.0")
	h.f.set(func() {
		h.f.runs.planRefusal = &agentapi.Error{Code: agentapi.ErrNoPayer, Message: "no key of yours can pay for this run"}
	})
	for _, args := range [][]string{{"again", id, "--no-wait"}, {"again", id, "--dry-run"}, {"vary", id, "--no-wait"}} {
		e := h.run(args...).failed(t, agentapi.ExitMoney, agentapi.ErrNoPayer)
		if e["plan"] == nil {
			t.Errorf("%v: no plan in %v", args, e)
		}
	}
	if len(h.startsSeen()) != 0 {
		t.Error("a refused plan started a run")
	}
}

func TestAgainWaitsAndDownloads(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() { h.f.runs.files[77] = fakeFile{contentType: "image/png"} })
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())
	out := t.TempDir()
	lines := h.run("again", ids(src)[0], "--out", out).stream(t)
	res := lines[len(lines)-1]
	if res.OK == nil || !*res.OK || len(res.Data) != 1 || res.Data[0].Run.ID == src {
		t.Fatalf("result %+v", res)
	}
	rr := res.Data[0]
	id := strconvI(rr.Run.ID)
	if want := []string{filepath.Join(out, id+"-1.mp4")}; !slices.Equal(rr.Files, want) {
		t.Errorf("files %v, want %v", rr.Files, want)
	}
	if _, err := os.Stat(filepath.Join(out, id+"-1.framy.json")); err != nil {
		t.Error(err)
	}

	// For a person.
	h.term = true
	r := h.run("again", ids(src)[0], "--out", out)
	if !strings.Contains(r.stdout, "paid: openrouter, key ...x7Qk, $0.04") {
		t.Errorf("text:\n%s", r.stdout)
	}
}

func TestAgainOfARunThatIsNotYours(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	e := h.run("again", "999").failed(t, agentapi.ExitUsage, agentapi.ErrNotFound)
	if e["hint"] != "framy jobs" {
		t.Errorf("hint %v", e["hint"])
	}
	h.run("again", "--pay", "everyone", "999").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	h.run("vary", "999", "--count", "0").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	h.run("vary", "999", "--count", "9").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
}

func TestVaryStartsARunForEverySeed(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() { h.f.runs.files[77] = fakeFile{contentType: "image/png"} })
	// 7 is the run's own seed, and 5 is drawn twice: neither is used again.
	h.rand = seedsOf(7, 5, 5, 0x80000009, 4)
	req := sourceVideo()
	req.Fields["count"] = float64(2)
	src := h.sourceRun(agentapi.KindVideo, req)

	var out []agentapi.RunResult
	h.run("vary", ids(src)[0], "--count", "3", "--no-wait").data(t, &out)
	if len(out) != 3 {
		t.Fatalf("data %+v", out)
	}
	starts := h.startsSeen()
	if len(starts) != 3 {
		t.Fatalf("starts %d", len(starts))
	}
	var seeds []float64
	for i, s := range starts {
		seed, _ := s.Fields["seed"].(float64)
		seeds = append(seeds, seed)
		// Each is one result, the run's own request otherwise.
		if _, has := s.Fields["count"]; has || s.Fields["duration"] != float64(5) || s.Fields["sound"] != true ||
			s.Prompt != "the fox runs off" || s.Pay != agentapi.PayOpenRouter || s.Deliver || len(s.Inputs) != 1 {
			t.Errorf("start %d: %+v", i, s)
		}
		// Each run was shown the price of one run.
		if s.Shown == nil || s.Shown.USD != 0.5 {
			t.Errorf("start %d shown %+v", i, s.Shown)
		}
	}
	if !slices.Equal(seeds, []float64{5, 9, 4}) {
		t.Errorf("seeds %v", seeds)
	}
	if k := h.f.runs.runKeys; len(k) != 3 || k[0] == k[1] || k[1] == k[2] {
		t.Errorf("keys %v", k)
	}
	for i, rr := range out {
		if rr.Run.ID != int64(814+i) || len(rr.Files) != 0 {
			t.Errorf("run %d: %+v", i, rr)
		}
	}
	// The price is of one run, the quote each run is shown; the quote of the
	// three results at once is asked for its payer.
	qs := h.f.cat.quotes
	if len(qs) != 2 || qs[0].Fields["count"] != nil || qs[1].Fields["count"] != float64(3) || qs[0].Fields["seed"] != float64(5) {
		t.Errorf("quotes %+v", qs)
	}
}

func TestVaryDryRunPricesAllOfThem(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.f.set(func() { h.f.runs.files[77] = fakeFile{contentType: "image/png"} })
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())

	var dry agentapi.DryRun
	h.run("vary", ids(src)[0], "--count", "4", "--dry-run").data(t, &dry)
	if dry.Runs != 4 || dry.Plan.Count != 4 || dry.Card == nil {
		t.Errorf("dry run %+v", dry)
	}
	if len(h.startsSeen()) != 0 {
		t.Error("a dry run started a run")
	}
	h.term = true
	r := h.run("vary", ids(src)[0], "--count", "4", "--dry-run")
	for _, want := range []string{"would start 4 runs, each with a seed of its own", "nothing ran: this was a dry run"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
}

func TestVaryWaitsForEveryRun(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() { h.f.runs.files[77] = fakeFile{contentType: "image/png"} })
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())
	out := t.TempDir()
	lines := h.run("vary", ids(src)[0], "--count", "2", "--out", out).stream(t)
	res := lines[len(lines)-1]
	if res.OK == nil || !*res.OK || len(res.Data) != 2 {
		t.Fatalf("result %+v", res)
	}
	seen := map[int64]bool{}
	for _, rr := range res.Data {
		if len(rr.Files) != 1 {
			t.Errorf("files %v", rr.Files)
		}
		// The sidecar of each says its own seed.
		var s agentapi.Sidecar
		b, err := os.ReadFile(filepath.Join(out, strconvI(rr.Run.ID)+"-1.framy.json"))
		if err != nil || json.Unmarshal(b, &s) != nil || s.Seed == nil || *s.Seed == 7 || seen[*s.Seed] {
			t.Errorf("sidecar %s %v", b, err)
		} else {
			seen[*s.Seed] = true
		}
	}
}

// vary has no seed to give to a model without one: the server says so.
func TestVaryNeedsAModelWithASeed(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	src := h.sourceRun(agentapi.KindImage, agentapi.RunRequest{Kind: agentapi.KindImage, Model: "openai/gpt-image-2.6-flare", Prompt: "a fox", Pay: agentapi.PayOpenRouter})
	e := h.run("vary", ids(src)[0], "--no-wait").failed(t, agentapi.ExitRefused, agentapi.ErrUnsupportedField)
	if e["field"] != "seed" {
		t.Errorf("error %v", e)
	}
	if len(h.startsSeen()) != 0 {
		t.Error("a run started")
	}
}

// Runs that one payer would not pay all of are not started: the agent
// names the payer.
func TestVaryNeverSplitsThePayers(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() {
		h.f.runs.files[77] = fakeFile{contentType: "image/png"}
		h.f.runs.payerForMany = &agentapi.Payer{Source: "openrouter", Offer: "openrouter:alibaba/wan-3.0", Last4: "ab12"}
	})
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())
	e := h.run("vary", ids(src)[0], "--count", "2", "--no-wait").failed(t, agentapi.ExitMoney, agentapi.ErrPayerChanged)
	if e["plan"] == nil || !strings.Contains(e["message"].(string), "--pay") {
		t.Errorf("error %v", e)
	}
	if len(h.startsSeen()) != 0 {
		t.Error("a run started")
	}
	// A dry run says so too, rather than a plan that cannot be run.
	h.run("vary", ids(src)[0], "--count", "2", "--dry-run").failed(t, agentapi.ExitMoney, agentapi.ErrPayerChanged)
}

// A run refused after others started names the started ones, and the hint
// waits for them: the command again would start more.
func TestVaryThatStopsHalfWayNamesTheRunsStarted(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() {
		h.f.runs.files[77] = fakeFile{contentType: "image/png"}
		h.f.runs.refuseAfter = 1
		h.f.runs.startRefusal = &fakeRefusal{status: http.StatusPaymentRequired, body: agentapi.Error{Code: agentapi.ErrNoPayer}}
	})
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())
	r := h.run("vary", ids(src)[0], "--count", "3", "--no-wait", "--out", "somewhere")
	e := r.failed(t, agentapi.ExitMoney, agentapi.ErrNoPayer)
	if !strings.Contains(e["message"].(string), "1 of 3 runs started") || e["hint"] != "framy wait 814 --out somewhere" {
		t.Errorf("error %v", e)
	}
	if runs, _ := e["runs"].([]any); len(runs) != 1 || runs[0] != float64(814) {
		t.Errorf("runs %v", e["runs"])
	}
	// A vary whose outcome is unknown is not run again as it is.
	h.f.set(func() {
		h.f.runs.startRefusal = &fakeRefusal{status: http.StatusServiceUnavailable, body: agentapi.Error{Code: agentapi.ErrUnavailable}}
		h.f.runs.refuseAfter = 0
	})
	e = h.run("vary", ids(src)[0], "--no-wait").failed(t, agentapi.ExitUnavailable, agentapi.ErrUnavailable)
	if e["hint"] != "framy jobs --running" {
		t.Errorf("hint %v", e["hint"])
	}
}

func TestAPlanThatChangedIsShownAndTheSameCommandPricesItAgain(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() { h.f.runs.files[77] = fakeFile{contentType: "image/png"} })
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())
	h.f.set(func() {
		h.f.runs.startRefusal = &fakeRefusal{status: http.StatusConflict, body: agentapi.Error{Code: agentapi.ErrPriceChanged, Plan: &agentapi.Plan{Model: "alibaba/wan-3.0"}}}
	})
	e := h.run("again", ids(src)[0], "--no-wait").failed(t, agentapi.ExitMoney, agentapi.ErrPriceChanged)
	// The hint is the same command as a dry run, never the command itself.
	if e["hint"] != "framy again "+ids(src)[0]+" --no-wait --dry-run" || e["plan"] == nil {
		t.Errorf("error %v", e)
	}
}

// A result can be made again from its sidecar alone.
func TestASidecarSaysHowAResultWasMade(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	dir := t.TempDir()
	start := picture(t, dir, "start.png", 16, 9)
	out := filepath.Join(dir, "out")
	lines := h.run("video", "the fox runs off", "--model", "wan-3.0", "--start", start, "--seed", "42", "--duration", "5", "--out", out).stream(t)
	rr := lines[len(lines)-1].Data[0]
	side := filepath.Join(out, strconvI(rr.Run.ID)+"-1.framy.json")
	b, err := os.ReadFile(side)
	if err != nil {
		t.Fatal(err)
	}
	var s agentapi.Sidecar
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	want := agentapi.Sidecar{
		Format: 1, Run: rr.Run.ID, Result: 1, File: rr.Run.Results[0].ID, Kind: "video", Model: "alibaba/wan-3.0", Prompt: "the fox runs off",
		Seed: ptr(int64(42)), Fields: map[string]any{"duration": float64(5), "seed": float64(42)}, Pay: "auto",
		Parents: []agentapi.Input{{Role: "start", File: 101}}, Charge: rr.Run.Charge, CreatedAt: rr.Run.CreatedAt,
	}
	if !jsonEqual(s, want) {
		t.Errorf("sidecar\n got %s\nwant %s", mustJSON(s), mustJSON(want))
	}
	// The file is JSON with a key for each of what the issue lists.
	var raw map[string]any
	_ = json.Unmarshal(b, &raw)
	for _, k := range []string{"run", "model", "prompt", "seed", "fields", "charge", "parents"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("the sidecar has no %q: %s", k, b)
		}
	}
	// Waiting again leaves it as it is, and no half file.
	before, _ := os.Stat(side)
	h.run("wait", strconvI(rr.Run.ID), "--out", out).stream(t)
	after, _ := os.Stat(side)
	if !after.ModTime().Equal(before.ModTime()) {
		t.Error("a sidecar that had not changed was written again")
	}
	if info, err := os.Stat(side); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("a sidecar holds the prompt and is private: %v %v", info, err)
	}
	if entries, _ := os.ReadDir(out); len(entries) != 3 {
		t.Errorf("folder %v", entries)
	}

	// framy again takes the sidecar in place of the run, and sends what the
	// run was: the same files by id, the same seed.
	var again agentapi.RunResult
	h.run("again", side, "--no-wait").data(t, &again)
	got := h.lastStart(t)
	if got.Model != "alibaba/wan-3.0" || got.Prompt != "the fox runs off" || got.Fields["seed"] != float64(42) || got.Fields["duration"] != float64(5) ||
		len(got.Inputs) != 1 || got.Inputs[0] != (agentapi.Input{Role: "start", File: 101}) || got.Pay != agentapi.PayOpenRouter {
		t.Errorf("request %+v", got)
	}
	// And vary from it gives other seeds.
	h.run("vary", side, "--no-wait").data(t, &[]agentapi.RunResult{})
	if seed := h.lastStart(t).Fields["seed"]; seed == float64(42) || seed == nil {
		t.Errorf("seed %v", seed)
	}
}

func TestASidecarThatIsNotOneIsRefused(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for name, path := range map[string]string{
		"missing":  filepath.Join(dir, "nothing.framy.json"),
		"folder":   dir,
		"garbage":  write("garbage.json", "not json"),
		"other":    write("other.json", `{"hello": "world"}`),
		"newer":    write("newer.json", `{"format": 2, "model": "a/b", "prompt": "x"}`),
		"nothing":  write("nothing.json", `{"format": 1, "model": "a/b"}`),
		"too long": write("long.json", `{"format": 1, "model": "a/b", "prompt": "`+strings.Repeat("x", maxSidecar)+`"}`),
	} {
		for _, cmd := range []string{"again", "vary"} {
			e := h.run(cmd, path, "--dry-run").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
			if e["field"] != "run" {
				t.Errorf("%s %s: %v", cmd, name, e)
			}
		}
	}
	if len(h.f.cat.quotes) != 0 {
		t.Error("something was quoted")
	}
}

// The file names a sidecar goes under are made by framy from numbers, so
// nothing a run says can take them out of --out.
func TestSidecarNames(t *testing.T) {
	if got := sidecarName(812, 3); got != "812-3.framy.json" {
		t.Errorf("name %q", got)
	}
	if resultName(812, 3, "image/png") != strings.TrimSuffix(sidecarName(812, 3), sidecarSuffix)+".png" {
		t.Error("a sidecar is not named like its result")
	}
}
