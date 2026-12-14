// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// Sidecars (docs/agents.md, Runs): beside each result the CLI downloads,
// <run>-<n>.framy.json says how it was made (agentapi.Sidecar), enough to
// make it again or with another seed from the file alone: framy again and
// framy vary take one in place of a run's id.
//
// A sidecar is written whenever its result's file is in place, whether this
// command fetched the file or found it, and only when its content differs
// from what is there: a run waited for again leaves it alone, and a run
// that ended after a first look (framy get on a run still going wrote it
// without the charge) has it brought up to date. It is written beside its
// name and renamed when whole, as a result is, and as private (0600): it
// holds the person's prompt.

// sidecarSuffix is what follows <run>-<n> in a sidecar's name.
const sidecarSuffix = ".framy.json"

// maxSidecar bounds a sidecar read for framy again: the request of a run
// is a prompt of at most 32,000 characters and a few dozen fields.
const maxSidecar = 1 << 20

// sidecarName is the file name of a run's nth result's sidecar.
func sidecarName(run int64, n int) string {
	return strconv.FormatInt(run, 10) + "-" + strconv.Itoa(n) + sidecarSuffix
}

// sidecarOf is the sidecar of result f, the nth of run r.
func sidecarOf(r agentapi.Run, f agentapi.File, n int) agentapi.Sidecar {
	req := r.Request
	s := agentapi.Sidecar{
		Format: agentapi.SidecarFormat, Run: r.ID, Result: n, File: f.ID, Name: f.Name, Description: f.Description, Box: f.Box,
		Kind: req.Kind, Model: req.Model, Prompt: req.Prompt, Pay: req.Pay,
		Fields: map[string]any{}, Parents: []agentapi.Input{}, CreatedAt: r.CreatedAt.UTC(),
	}
	for k, v := range req.Fields {
		s.Fields[k] = v
	}
	if seed, ok := seedOf(req.Fields); ok {
		s.Seed = &seed
	}
	for _, in := range req.Inputs {
		// By file id: a path of the agent's machine is not the run's.
		s.Parents = append(s.Parents, agentapi.Input{Role: in.Role, File: in.File})
	}
	if r.Charge != nil {
		ch := *r.Charge
		s.Charge = &ch
	}
	if req.Continue != nil {
		c := *req.Continue
		s.Continue = &c
	}
	return s
}

// seedOf is the seed of a run's fields, when it has one.
func seedOf(fields map[string]any) (int64, bool) {
	var n float64
	switch v := fields[agentapi.FieldSeed].(type) {
	case float64:
		n = v
	case int64:
		n = float64(v)
	case int:
		n = float64(v)
	case json.Number:
		var err error
		if n, err = v.Float64(); err != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	if n != math.Trunc(n) || n < 0 || n > agentapi.MaxSeed {
		return 0, false
	}
	return int64(n), true
}

// writeSidecar writes s as path, unless that is what the file holds.
func writeSidecar(path string, s agentapi.Sidecar) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return fail(agentapi.ErrLocal, "%s could not be written: %v", path, err)
	}
	// Only a regular file is read for what it holds: a named pipe would
	// block the command until something wrote to it. Whatever else is at
	// that name (a link, a pipe) is replaced by the rename, never written
	// through, and a folder makes the rename fail.
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b.Bytes()) {
			return nil
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.part")
	if err != nil {
		return fail(agentapi.ErrLocal, "%s could not be written: %v", path, err)
	}
	keep := false
	defer func() {
		if !keep {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if _, err := tmp.Write(b.Bytes()); err != nil {
		return fail(agentapi.ErrLocal, "%s could not be written: %v", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fail(agentapi.ErrLocal, "%s could not be written: %v", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fail(agentapi.ErrLocal, "%s could not be written: %v", path, err)
	}
	keep = true
	return nil
}

// readSidecar reads the sidecar at path for framy again and framy vary. A
// file that is not one, or is one of a newer format, is a usage error that
// says so, never a guess.
func readSidecar(path string) (agentapi.Sidecar, error) {
	var s agentapi.Sidecar
	bad := func(format string, a ...any) (agentapi.Sidecar, error) {
		f := usageError("%s: "+format, append([]any{path}, a...)...)
		f.Field = "run"
		return s, f
	}
	// Looked at before it is opened: opening a named pipe waits for a writer.
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return bad("there is no such file; give a run, such as 812, or the sidecar of a result, <run>-<n>%s", sidecarSuffix)
	case err != nil:
		return bad("%v", err)
	case !info.Mode().IsRegular():
		return bad("not a file; give a run, such as 812, or the sidecar of a result, <run>-<n>%s", sidecarSuffix)
	}
	file, err := os.Open(path)
	if err != nil {
		return bad("%v", err)
	}
	defer file.Close()
	if info, err = file.Stat(); err != nil || !info.Mode().IsRegular() {
		return bad("not a file; give a run, such as 812, or the sidecar of a result, <run>-<n>%s", sidecarSuffix)
	}
	b, err := io.ReadAll(io.LimitReader(file, maxSidecar+1))
	switch {
	case err != nil:
		return bad("%v", err)
	case len(b) > maxSidecar:
		return bad("is over %d bytes, which no sidecar of framy is", maxSidecar)
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return bad("is not a sidecar of framy (%v)", err)
	}
	switch {
	case s.Format > agentapi.SidecarFormat:
		return bad("is a sidecar of format %d, which this framy (format %d) cannot read; framy update brings a newer one", s.Format, agentapi.SidecarFormat)
	case s.Format != agentapi.SidecarFormat || s.Model == "":
		return bad("is not a sidecar of framy: it has no format and model")
	case strings.TrimSpace(s.Prompt) == "" && len(s.Parents) == 0:
		return bad("has neither a prompt nor inputs, so there is nothing to make again")
	}
	return s, nil
}

// requestOfSidecar is the run a sidecar describes, as a request.
func requestOfSidecar(s agentapi.Sidecar) agentapi.RunRequest {
	req := agentapi.RunRequest{Kind: s.Kind, Model: s.Model, Prompt: s.Prompt, Pay: payerOfRun(s.Pay, s.Charge)}
	if len(s.Fields) > 0 {
		req.Fields = s.Fields
	}
	for _, in := range s.Parents {
		req.Inputs = append(req.Inputs, agentapi.Input{Role: in.Role, File: in.File})
	}
	req.Continue = s.Continue
	return req
}
