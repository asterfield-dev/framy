// SPDX-License-Identifier: Apache-2.0
//go:build unix

package cli

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// A named pipe where a sidecar should be blocks nothing: framy again refuses
// it, and a download beside one replaces it.
func TestASidecarThatIsAPipeBlocksNothing(t *testing.T) {
	h := newHarness(t)
	h.signIn()
	h.inspect("wan-3.0")
	h.f.set(func() { h.f.runs.files[77] = fakeFile{contentType: "image/png"} })
	src := h.sourceRun(agentapi.KindVideo, sourceVideo())

	pipe := filepath.Join(t.TempDir(), "812-1.framy.json")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Skip("no pipes here:", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.run("again", pipe).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("framy again waits for the writer of a pipe")
	}

	// In --out the pipe is at the name of the next run's sidecar.
	out := t.TempDir()
	h.f.mu.Lock()
	next := h.f.runs.nextRun + 1
	h.f.mu.Unlock()
	fifo := filepath.Join(out, strconvI(next)+"-1.framy.json")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done = make(chan struct{})
	go func() {
		defer close(done)
		h.run("again", ids(src)[0], "--out", out).stream(t)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a download waits for the writer of a pipe")
	}
}
