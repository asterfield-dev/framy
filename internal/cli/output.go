// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// Output writes what a command gives (docs/agents.md, Output): short text
// for a person at a terminal; one JSON envelope on stdout anywhere else or
// with --json. A command that waits writes NDJSON instead, each line an
// agentapi.Line, and its result as the last line.
//
// A command never writes to stdout itself: it returns its data, and the
// dispatcher gives it to Output. That keeps stdout to exactly one envelope,
// or to the lines of a command that waits, which is what an agent parses.
type Output struct {
	stdout io.Writer
	stderr io.Writer
	json   bool
	// jsonFlag: --json was given, not only guessed from where stdout goes.
	jsonFlag bool
	now      func() time.Time
	// streaming: the command wrote lines, so its result is a LineResult
	// line rather than an envelope.
	streaming bool
	mu        sync.Mutex
}

// heartbeat is how often a command that waits writes a heartbeat line.
const heartbeat = 30 * time.Second

// texter is data that knows how to say itself to a person. Data without it
// is shown as indented JSON on a terminal too.
type texter interface {
	writeText(w io.Writer)
}

// JSON says the output is JSON rather than text.
func (o *Output) JSON() bool { return o.json }

// progress tells a person at a terminal what the command is doing while it
// works. An agent gets nothing: its stdout is the envelope alone.
func (o *Output) progress(text string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.json {
		fmt.Fprintln(o.stdout, text)
	}
}

// document is data that is a text to read, such as the skill: it is written
// as it is, in text or in JSON mode, unless --json was asked for in so many
// words (an exception to the envelope, made for what agents read as a
// document).
type document interface {
	document() string
}

// ok writes a command's result. After lines, the result is the last line;
// its data is the runs (finish checks).
func (o *Output) ok(data any) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.json && o.streaming {
		runs, _ := data.([]agentapi.RunResult)
		writeLine(o.stdout, agentapi.Line{Event: agentapi.LineResult, OK: ptr(true), Data: runs})
		return
	}
	if d, ok := data.(document); ok && !o.jsonFlag {
		io.WriteString(o.stdout, d.document())
		return
	}
	if o.json {
		writeLine(o.stdout, agentapi.Envelope{OK: true, Data: data})
		return
	}
	if t, ok := data.(texter); ok {
		t.writeText(o.stdout)
		return
	}
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		fmt.Fprintf(o.stdout, "%v\n", data)
		return
	}
	fmt.Fprintf(o.stdout, "%s\n", b)
}

// fail writes a failure: the envelope on stdout as JSON; for a person, the
// failure's own text (doctor's table) on stdout and the error on stderr.
func (o *Output) fail(f *Failure) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.json {
		e := f.CLIError
		if o.streaming {
			writeLine(o.stdout, agentapi.Line{Event: agentapi.LineResult, OK: ptr(false), Error: &e})
			return
		}
		writeLine(o.stdout, agentapi.Envelope{OK: false, Error: &e})
		return
	}
	if f.text != nil {
		f.text.writeText(o.stdout)
	}
	fmt.Fprintf(o.stderr, "error: %s (%s)\n", f.Message, f.Code)
	if f.Hint != "" {
		fmt.Fprintf(o.stderr, "next: %s\n", f.Hint)
	}
}

// Stream is the output of a command that waits (framy wait, a run without
// --no-wait): for an agent, NDJSON, one agentapi.Line per change and per
// heartbeat, and the result as the last line, which the dispatcher writes
// from what the command returns; for a person, a line of text per change.
type Stream struct{ o *Output }

// Stream starts the lines of a command that waits. From here on its result
// is a LineResult line, so the command must return []agentapi.RunResult.
func (o *Output) Stream() *Stream {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.streaming = true
	return &Stream{o: o}
}

// Line writes one line: l as JSON for an agent, or text for a person. An
// empty text writes nothing for a person.
func (s *Stream) Line(l agentapi.Line, text string) {
	o := s.o
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.json {
		writeLine(o.stdout, l)
		return
	}
	if text != "" {
		fmt.Fprintln(o.stdout, text)
	}
}

// Run writes a run that changed.
func (s *Stream) Run(r agentapi.Run, text string) {
	s.Line(agentapi.Line{Event: agentapi.LineRun, Run: &r}, text)
}

// Heartbeat writes the heartbeat with the runs still going; a person sees
// nothing. A command that waits writes one every heartbeat.
func (s *Stream) Heartbeat(running []int64) {
	at := s.o.now().UTC()
	s.Line(agentapi.Line{Event: agentapi.LineHeartbeat, Running: running, At: &at}, "")
}

// writeLine writes v as one line of JSON. HTML is not escaped: a prompt, a
// message or Markdown with <, > or & reaches the agent as it is.
func writeLine(w io.Writer, v any) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		b.Reset()
		enc.Encode(agentapi.Envelope{Error: &agentapi.CLIError{Code: agentapi.ErrLocal, Message: "the output could not be written as JSON: " + err.Error()}})
	}
	w.Write(b.Bytes())
}
