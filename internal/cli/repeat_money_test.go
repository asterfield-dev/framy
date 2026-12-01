// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// The key of framy again is the command's, not the quote's: after an unknown
// outcome the run is asked for again after the price moved, and it is the
// same run, under the same key.
func TestAgainKeepsItsKeyWhenTheQuoteMovesBetweenRetries(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() { h.f.runs.files[77] = fakeFile{contentType: "image/png"} })
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())
	id := ids(src)[0]
	h.f.set(func() { h.f.runs.startDrop = true })
	h.run("again", id, "--no-wait").failed(t, agentapi.ExitUnavailable, agentapi.ErrNetwork)

	// The price and the payer moved while the answer was lost.
	h.f.set(func() {
		h.f.runs.startDrop = false
		h.f.cat.lookup("wan-3.0").Price.Shown = 0.55
		h.f.runs.payer = &agentapi.Payer{Source: "openrouter", Offer: "openrouter:alibaba/wan-3.0", Last4: "ab12"}
	})
	var out agentapi.RunResult
	h.run("again", id, "--no-wait").data(t, &out)
	k := h.f.runs.runKeys
	if len(k) < 2 || !allEqual(k) {
		t.Errorf("keys %v", k)
	}
	if n := len(h.f.runs.keys); n != 1 {
		t.Errorf("the run started under %d keys", n)
	}
	if out.Run.Plan != nil {
		t.Errorf("the replayed run came with a plan: %+v", out.Run.Plan)
	}
	// What the second command quoted is not what the first sent, which is
	// what makes the hash of the body the wrong key.
	starts := h.startsSeen()
	if len(starts) != 1 {
		t.Fatalf("%d starts", len(starts))
	}
}

// A vary that is told to start n runs is priced as n runs of one result, the
// price each is shown and the server charges, whatever the model charges for
// a count in one run.
func TestVaryPricesNRunsOfOne(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() {
		h.f.runs.files[77] = fakeFile{contentType: "image/png"}
		h.f.runs.manyDiscount = 0.2
	})
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())

	var dry agentapi.DryRun
	h.run("vary", ids(src)[0], "--count", "4", "--dry-run").data(t, &dry)
	e := dry.Plan.Estimate
	if e.Shown != 2 || e.USD != 2 || e.MaxUSD != 2 || dry.Plan.Count != 4 || dry.Plan.Jobs != 4 || !strings.Contains(e.Label, "$2.00") || !strings.Contains(e.Label, "4 runs") {
		t.Errorf("the plan is %+v, count %d", e, dry.Plan.Count)
	}
	var out []agentapi.RunResult
	h.run("vary", ids(src)[0], "--count", "4", "--no-wait").data(t, &out)
	starts := h.startsSeen()
	if len(starts) != 4 {
		t.Fatalf("%d starts", len(starts))
	}
	var total float64
	for _, s := range starts {
		total += s.Shown.USD
	}
	if total != e.Shown {
		t.Errorf("the runs are shown %v in all, the plan says %v", total, e.Shown)
	}
	h.term = true
	r := h.run("vary", ids(src)[0], "--count", "4", "--dry-run")
	if !strings.Contains(r.stdout, "$2.00 in all (4 runs)") {
		t.Errorf("text:\n%s", r.stdout)
	}
}

// --count up to what the command takes is legal as n runs, though one quote of
// that many results is refused: the payer is asked in parts.
func TestVaryOverTheCountOfOneQuoteIsPlannedInParts(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() { h.f.runs.files[77] = fakeFile{contentType: "image/png"} })
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())

	var out []agentapi.RunResult
	h.run("vary", ids(src)[0], "--count", "6", "--no-wait").data(t, &out)
	if len(out) != 6 || len(h.startsSeen()) != 6 {
		t.Fatalf("%d runs, %d starts", len(out), len(h.startsSeen()))
	}
	var counts []float64
	for _, q := range h.f.cat.quotes {
		c, _ := q.Fields["count"].(float64)
		counts = append(counts, c)
	}
	// One run, then six results at once (refused, the clip takes four), then
	// the parts: four, and the two left.
	if want := []float64{0, 6, 4, 2}; !slices.Equal(counts, want) {
		t.Errorf("quotes by count %v, want %v", counts, want)
	}

	// A part paid by another source is refused as the whole is.
	h2 := newHarness(t)
	h2.signIn()
	h2.inspect("wan-3.0")
	h2.f.set(func() {
		h2.f.runs.files[77] = fakeFile{contentType: "image/png"}
		h2.f.runs.payerForMany = &agentapi.Payer{Source: "openrouter", Offer: "openrouter:alibaba/wan-3.0", Last4: "ab12"}
	})
	src = h2.sourceRun(agentapi.KindVideo, sourceVideo())
	e := h2.run("vary", ids(src)[0], "--count", "6", "--no-wait").failed(t, agentapi.ExitMoney, agentapi.ErrPayerChanged)
	if e["plan"] == nil || len(h2.startsSeen()) != 0 {
		t.Errorf("%v, %d starts", e, len(h2.startsSeen()))
	}
}

// The count of a run is its own: each run of a vary is one result.
func TestVaryOfARunOfSeveralResultsStartsRunsOfOne(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() { h.f.runs.files[77] = fakeFile{contentType: "image/png"} })
	req := sourceVideo()
	req.Fields["count"] = float64(3)
	src := h.sourceRun(agentapi.KindVideo, req)
	h.run("vary", ids(src)[0], "--count", "2", "--no-wait").data(t, &[]agentapi.RunResult{})
	for i, s := range h.startsSeen() {
		if _, has := s.Fields["count"]; has {
			t.Errorf("start %d has a count: %v", i, s.Fields)
		}
	}
	if n := len(h.startsSeen()); n != 2 {
		t.Errorf("%d starts", n)
	}
}

// A run that is lost after others started may exist: it is named as one that
// may, the ids of the others stay, and the hint lists every run of the person.
func TestVaryThatLosesARunAfterOthersNamesItAsMaybeStarted(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() {
		h.f.runs.files[77] = fakeFile{contentType: "image/png"}
		h.f.runs.refuseAfter = 1
		h.f.runs.startRefusal = &fakeRefusal{status: http.StatusServiceUnavailable, body: agentapi.Error{Code: agentapi.ErrUnavailable}}
	})
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())
	e := h.run("vary", ids(src)[0], "--count", "3", "--no-wait", "--out", "somewhere").failed(t, agentapi.ExitUnavailable, agentapi.ErrUnavailable)
	msg, _ := e["message"].(string)
	if !strings.Contains(msg, "run 2 of 3 may have started") || !strings.Contains(msg, "814") {
		t.Errorf("message %q", msg)
	}
	if e["hint"] != "framy jobs --running" {
		t.Errorf("hint %v", e["hint"])
	}
	if runs, _ := e["runs"].([]any); len(runs) != 1 || runs[0] != float64(814) {
		t.Errorf("runs %v", e["runs"])
	}
	// The data holds the started run, for the agent that reads only it.
	if d, _ := e["data"].([]any); len(d) != 1 {
		t.Logf("error data: %v", e["data"])
	}
}

// The plan moves between two runs of a vary: the run that is refused is
// shown the new plan, the ones that started are named, and the hint waits for
// them rather than starting more.
func TestVaryWhosePayerChangesAfterTheFirstRunNamesTheStartedOnes(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() {
		h.f.runs.files[77] = fakeFile{contentType: "image/png"}
		h.f.runs.refuseAfter = 1
		h.f.runs.startRefusal = &fakeRefusal{status: http.StatusConflict, body: agentapi.Error{Code: agentapi.ErrPayerChanged, Plan: &agentapi.Plan{Model: "alibaba/wan-3.0"}}}
	})
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())
	e := h.run("vary", ids(src)[0], "--count", "3", "--no-wait").failed(t, agentapi.ExitMoney, agentapi.ErrPayerChanged)
	if e["plan"] == nil || e["hint"] != "framy wait 814" {
		t.Errorf("error %v", e)
	}
	if msg, _ := e["message"].(string); !strings.Contains(msg, "1 of 3 runs started before it: 814") {
		t.Errorf("message %q", msg)
	}
	if runs, _ := e["runs"].([]any); len(runs) != 1 || runs[0] != float64(814) {
		t.Errorf("runs %v", e["runs"])
	}
}

// The run that paid is the payer of the run made again when the request left
// it to auto; one that named a payer keeps it, and --pay is above both.
func TestAgainPaysAsTheRunWasPaid(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() { h.f.runs.files[77] = fakeFile{contentType: "image/png"} })
	req := sourceVideo()
	req.Pay = agentapi.PayAuto
	src := h.sourceRun(agentapi.KindVideo, req)
	h.f.set(func() {
		h.f.runs.runs[src].run.Charge = &agentapi.Charge{Source: agentapi.PayOpenAI, Kind: agentapi.ChargeBilled, Label: "$0.50"}
	})
	id := ids(src)[0]
	h.run("again", id, "--no-wait").data(t, &agentapi.RunResult{})
	if got := h.lastQuote(t).Pay; got != agentapi.PayOpenAI {
		t.Errorf("quoted at %q", got)
	}
	h.run("again", id, "--no-wait", "--pay", "free").data(t, &agentapi.RunResult{})
	if got := h.lastQuote(t).Pay; got != agentapi.PayFree {
		t.Errorf("--pay was not the last word: %q", got)
	}
	// A request that named its payer is made again at it, charged otherwise.
	req.Pay = agentapi.PayOpenRouter
	src2 := h.sourceRun(agentapi.KindVideo, req)
	h.f.set(func() {
		h.f.runs.runs[src2].run.Charge = &agentapi.Charge{Source: agentapi.PayOpenAI, Kind: agentapi.ChargeBilled, Label: "$0.50"}
	})
	h.run("again", ids(src2)[0], "--no-wait").data(t, &agentapi.RunResult{})
	if got := h.lastQuote(t).Pay; got != agentapi.PayOpenRouter {
		t.Errorf("quoted at %q", got)
	}
}

// A sidecar edited by hand is only a request: it is planned and priced like
// any, a dry run starts nothing, and the server's refusals are what keep it
// within the person's own files and models.
func TestAHandEditedSidecarIsOnlyAPlan(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	dir := t.TempDir()
	side := filepath.Join(dir, "812-1.framy.json")
	body := `{"format":1,"run":812,"result":1,"kind":"video","model":"alibaba/wan-3.0","prompt":"the fox runs off","pay":"openai",
"fields":{"duration":5,"count":3,"seed":7},"parents":[{"role":"start","file":999999}]}`
	if err := os.WriteFile(side, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var dry agentapi.DryRun
	h.run("again", side, "--dry-run").data(t, &dry)
	if dry.Plan.Model != "alibaba/wan-3.0" || dry.Plan.Count != 3 || len(dry.Plan.Inputs) != 1 {
		t.Errorf("plan %+v", dry.Plan)
	}
	if q := h.lastQuote(t); q.Pay != agentapi.PayOpenAI || q.Fields["count"] != float64(3) {
		t.Errorf("quote %+v", q)
	}
	if n := len(h.startsSeen()); n != 0 {
		t.Errorf("a dry run started %d runs", n)
	}
	// Run for real, a file that is not the person's is the server's refusal.
	h.run("again", side, "--no-wait").failed(t, agentapi.ExitUsage, agentapi.ErrBadRequest)
}

// A sidecar that is not a regular file is refused, and the command does not
// wait for a pipe's writer.
func TestASidecarThatIsALinkToAFolderIsRefused(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	dir := t.TempDir()
	link := filepath.Join(dir, "812-1.framy.json")
	if err := os.Symlink(dir, link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	e := h.run("again", link).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if e["field"] != "run" {
		t.Errorf("error %v", e)
	}
}

// What is at the name of a sidecar in --out is never followed: a link is
// replaced, a folder is a local error.
func TestASidecarNeverWritesThroughALinkAndAFolderIsAnError(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() { h.f.runs.files[77] = fakeFile{contentType: "image/png"} })
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())
	id := ids(src)[0]
	next := func() string {
		h.f.mu.Lock()
		defer h.f.mu.Unlock()
		return strconvI(h.f.runs.nextRun + 1)
	}

	// A link to a file of the person's elsewhere.
	out := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim.txt")
	if err := os.WriteFile(victim, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(out, next()+"-1.framy.json")); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	h.run("again", id, "--out", out).stream(t)
	if b, _ := os.ReadFile(victim); string(b) != "mine" {
		t.Errorf("the sidecar was written through the link: %q", b)
	}
	info, err := os.Lstat(filepath.Join(out, strconvI(814)+"-1.framy.json"))
	if err != nil || !info.Mode().IsRegular() {
		t.Errorf("the link was not replaced by the sidecar: %v %v", info, err)
	}

	// A folder at the name.
	out2 := t.TempDir()
	if err := os.Mkdir(filepath.Join(out2, next()+"-1.framy.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := h.run("again", id, "--out", out2)
	r.failed(t, agentapi.ExitFailed, agentapi.ErrLocal)
}
