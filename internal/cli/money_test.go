// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// TestARunSendsWhatItsDryRunShowed: the dry run shows the free allowance,
// then the last free slot goes elsewhere. The run of the same command must
// not quietly charge the key: it is refused with the new plan, and its hint
// shows that plan as a dry run, which the next run then sends.
func TestARunSendsWhatItsDryRunShowed(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	args := []string{"image", "a fox", "--model", "gpt-image-2.6-flare", "--no-wait"}
	dry := append(args[:len(args):len(args)], "--dry-run")
	free := agentapi.Payer{Source: agentapi.PayFree, Offer: "free:openai/gpt-image-2.6-flare"}
	h.f.set(func() { h.f.runs.payer = &free })
	var d agentapi.DryRun
	h.run(dry...).data(t, &d)
	if d.Plan.Payer.Source != agentapi.PayFree {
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
	h.f.set(func() { h.f.runs.payer = &free })
	h.run(args...).data(t, &out)
	if s := h.lastStart(t).Shown; s == nil || s.Source != agentapi.PayFree {
		t.Errorf("shown %+v", s)
	}
}

// TestALostAnswerIsNotHiddenByARefusal: the run's answer was lost after it
// started and took the last free slot. The same command is now refused for
// want of a slot; that must not read as "nothing started".
func TestALostAnswerIsNotHiddenByARefusal(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("gpt-image-2.6-flare")
	args := []string{"image", "a fox", "--model", "gpt-image-2.6-flare", "--no-wait"}
	h.f.set(func() { h.f.runs.startDrop = true })
	h.run(args...).failed(t, agentapi.ExitUnavailable, agentapi.ErrNetwork)
	h.f.set(func() {
		h.f.runs.startDrop = false
		h.f.runs.planRefusal = &agentapi.Error{Code: agentapi.ErrFreeLimit, Message: "no free image left"}
	})
	e := h.run(args...).failed(t, agentapi.ExitMoney, agentapi.ErrFreeLimit)
	if msg, _ := e["message"].(string); e["hint"] != "framy jobs --running" || !strings.Contains(msg, "may have started a run") {
		t.Errorf("error %v", e)
	}
	// Another command is another run: its refusal is its own.
	e = h.run("image", "a hare", "--model", "gpt-image-2.6-flare", "--no-wait").failed(t, agentapi.ExitMoney, agentapi.ErrFreeLimit)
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
