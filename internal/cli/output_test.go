// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// streamOf is a command that waits, as framy wait will be, with its output
// in buffers.
func streamOf(jsonOut bool) (*Exec, *bytes.Buffer, *bytes.Buffer) {
	var out, errb bytes.Buffer
	at := time.Date(2026, 12, 1, 12, 0, 30, 0, time.UTC)
	env := &Env{Args: []string{"wait", "812"}, Getenv: func(string) string { return "" }, Now: func() time.Time { return at }}
	o := &Output{stdout: &out, stderr: &errb, json: jsonOut, now: env.Now}
	return &Exec{Env: env, Cmd: &Command{Name: "wait", Repeat: true}, Out: o}, &out, &errb
}

func readLines(t *testing.T, b *bytes.Buffer) []agentapi.Line {
	t.Helper()
	var lines []agentapi.Line
	for _, l := range strings.Split(strings.TrimRight(b.String(), "\n"), "\n") {
		var v agentapi.Line
		dec := json.NewDecoder(strings.NewReader(l))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&v); err != nil {
			t.Fatalf("not an agentapi.Line: %s (%v)", l, err)
		}
		lines = append(lines, v)
	}
	return lines
}

func TestStreamWritesLines(t *testing.T) {
	x, out, _ := streamOf(true)
	s := x.Out.Stream()
	s.Run(agentapi.Run{ID: 812, Status: "running"}, "812 running")
	s.Heartbeat([]int64{812})
	code := x.finish([]agentapi.RunResult{{Run: agentapi.Run{ID: 812, Status: "done"}, Files: []string{"framy-out/812-1.png"}}}, nil)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	lines := readLines(t, out)
	if len(lines) != 3 {
		t.Fatalf("%d lines: %s", len(lines), out)
	}
	if lines[0].Event != agentapi.LineRun || lines[0].Run == nil || lines[0].Run.ID != 812 {
		t.Errorf("run line %+v", lines[0])
	}
	if hb := lines[1]; hb.Event != agentapi.LineHeartbeat || len(hb.Running) != 1 || hb.At == nil || hb.At.Second() != 30 {
		t.Errorf("heartbeat %+v", hb)
	}
	if r := lines[2]; r.Event != agentapi.LineResult || r.OK == nil || !*r.OK || len(r.Data) != 1 || r.Data[0].Files[0] != "framy-out/812-1.png" {
		t.Errorf("result %+v", r)
	}
	if !strings.HasPrefix(out.String(), `{"event":"run"`) {
		t.Errorf("a line does not start with its event: %s", out)
	}
}

func TestStreamEndsWithTheFailure(t *testing.T) {
	x, out, _ := streamOf(true)
	x.Out.Stream().Heartbeat([]int64{812, 813})
	f := fail(agentapi.ErrWaitTimeout, "812 and 813 go on")
	f.Runs = []int64{812, 813}
	if code := x.finish(nil, f); code != agentapi.ExitWaitTimeout {
		t.Errorf("exit %d", code)
	}
	lines := readLines(t, out)
	r := lines[len(lines)-1]
	if r.Event != agentapi.LineResult || r.OK == nil || *r.OK || r.Error == nil || r.Error.Code != agentapi.ErrWaitTimeout ||
		len(r.Error.Runs) != 2 || r.Error.Hint != "framy wait 812" {
		t.Errorf("result %+v, error %+v", r, r.Error)
	}

	// A command that waits returns its runs; anything else is the CLI's bug.
	x, out, _ = streamOf(true)
	x.Out.Stream()
	if code := x.finish(struct{}{}, nil); code != agentapi.ExitFailed {
		t.Errorf("exit %d", code)
	}
	if r := readLines(t, out)[0]; r.Error == nil || r.Error.Code != agentapi.ErrLocal {
		t.Errorf("result %+v", r)
	}
}

func TestStreamForAPerson(t *testing.T) {
	x, out, _ := streamOf(false)
	s := x.Out.Stream()
	s.Run(agentapi.Run{ID: 812}, "812 running")
	s.Heartbeat([]int64{812})
	if out.String() != "812 running\n" {
		t.Errorf("a person got %q", out)
	}
}

func TestJSONKeepsHTMLAsItIs(t *testing.T) {
	x, out, _ := streamOf(true)
	x.finish(nil, fail(agentapi.ErrBadValue, "aspect <b>5:4</b> & more"))
	if !strings.Contains(out.String(), `"aspect <b>5:4</b> & more"`) {
		t.Errorf("escaped: %s", out)
	}
	x, out, _ = streamOf(true)
	x.Out.Stream().Line(agentapi.Line{Event: agentapi.LineRun, Run: &agentapi.Run{ID: 1, Request: agentapi.RunRequest{Prompt: "a <cat> & a dog"}}}, "")
	if !strings.Contains(out.String(), `"a <cat> & a dog"`) {
		t.Errorf("escaped: %s", out)
	}
}
