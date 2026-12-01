// SPDX-License-Identifier: Apache-2.0

//go:build darwin || linux

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// TestPromptFileReadsPipes: --prompt-file takes what a shell gives for a
// prompt, a pipe as <(...), a named pipe or /dev/stdin, bounded as a file
// is; /dev/null is an empty prompt, not a terminal.
func TestPromptFileReadsPipes(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	quote := func(args ...string) result {
		return h.run(append([]string{"quote", "--model", "wan-3.0"}, args...)...)
	}
	var q agentapi.Quote

	// <(echo 'a fox') is /dev/fd/N, the end of a pipe.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString("a fox from a pipe\n"); err != nil {
		t.Fatal(err)
	}
	w.Close()
	quote("--prompt-file", fmt.Sprintf("/dev/fd/%d", r.Fd())).data(t, &q)
	r.Close()
	if p := h.lastQuote(t).Prompt; p != "a fox from a pipe" {
		t.Errorf("pipe: prompt %q", p)
	}

	// A named pipe.
	fifo := filepath.Join(t.TempDir(), "prompt")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	go func() {
		f, err := os.OpenFile(fifo, os.O_WRONLY, 0)
		if err != nil {
			return
		}
		_, _ = f.WriteString("a fox from a fifo")
		f.Close()
	}()
	quote("--prompt-file", fifo).data(t, &q)
	if p := h.lastQuote(t).Prompt; p != "a fox from a fifo" {
		t.Errorf("fifo: prompt %q", p)
	}

	// /dev/stdin, when stdin is a pipe: the test's own stdin is the pipe
	// for the while, as framy's is under "echo ... | framy".
	r, w, err = os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.WriteString("a fox on stdin")
	w.Close()
	saved, err := unix.Dup(0)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Dup2(int(r.Fd()), 0); err != nil {
		t.Fatal(err)
	}
	quote("--prompt-file", "/dev/stdin").data(t, &q)
	if err := unix.Dup2(saved, 0); err != nil {
		t.Fatal(err)
	}
	unix.Close(saved)
	r.Close()
	if p := h.lastQuote(t).Prompt; p != "a fox on stdin" {
		t.Errorf("/dev/stdin: prompt %q", p)
	}

	before := len(h.f.cat.quotes)
	// - < /dev/null and the path /dev/null: an empty prompt.
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if isTerminal(null) {
		t.Fatal("/dev/null is taken for a terminal")
	}
	h.stdinFile = null
	for _, args := range [][]string{{"--prompt-file", "-"}, {"--prompt-file", os.DevNull}} {
		e := quote(args...).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
		if msg := e["message"].(string); !strings.Contains(msg, "is empty") || strings.Contains(msg, "terminal") {
			t.Errorf("%v: %v", args, e)
		}
	}
	h.stdinFile = nil

	// A pipe over the limit is refused after maxPromptBytes+1 bytes.
	r, w, err = os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = w.WriteString(strings.Repeat("a", maxPromptBytes+4096))
		w.Close()
	}()
	e := quote("--prompt-file", fmt.Sprintf("/dev/fd/%d", r.Fd())).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	r.Close()
	if !strings.Contains(e["message"].(string), "is over") {
		t.Errorf("a long pipe: %v", e)
	}
	if len(h.f.cat.quotes) != before {
		t.Errorf("%d refused prompts reached the server", len(h.f.cat.quotes)-before)
	}

	// Neither a pipe nor a file is a terminal.
	pr, pw, _ := os.Pipe()
	defer pr.Close()
	defer pw.Close()
	file, _ := os.Create(filepath.Join(t.TempDir(), "f"))
	defer file.Close()
	if isTerminal(pr) || isTerminal(pw) || isTerminal(file) {
		t.Error("a pipe or a file is taken for a terminal")
	}
}
