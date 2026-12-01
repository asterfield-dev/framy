// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/pathenv"
)

var doctorCmd = &Command{
	Name:    "doctor",
	Summary: "Check the install, the PATH, the token, the server, the versions and the skill",
	Usage:   "framy doctor",
	Example: "framy doctor --json",
	Repeat:  true,
	Setup: func(fs *flag.FlagSet) Runner {
		return doctor
	},
}

// Results of a check.
const (
	checkOK   = agentapi.CheckOK
	checkWarn = agentapi.CheckWarn
	checkFail = agentapi.CheckFail
	checkSkip = agentapi.CheckSkip
)

// check is one line of doctor. A failed check has the code its failure
// would have, so doctor ends with that code's exit.
type check = agentapi.Check

type doctorOut struct {
	Checks []check `json:"checks"`
}

func (d doctorOut) writeText(w io.Writer) {
	width := 0
	for _, c := range d.Checks {
		width = max(width, len(c.Name))
	}
	for _, c := range d.Checks {
		fmt.Fprintf(w, "%-4s  %-*s  %s\n", c.Result, width, c.Name, c.Detail)
		if c.Hint != "" && c.Result != checkOK {
			fmt.Fprintf(w, "      %-*s  next: %s\n", width, "", c.Hint)
		}
	}
}

// doctor checks everything a command needs, in the order it needs it, and
// fails with the first failed check's code, so its exit code says what to
// do first; every check is in the output either way.
func doctor(ctx context.Context, x *Exec) (any, error) {
	var d doctorOut
	add := func(c check) {
		if c.Result == checkFail && c.Hint == "" {
			c.Hint = x.hintFor(c.Code)
		}
		d.Checks = append(d.Checks, c)
	}

	add(doctorBinary(x))
	add(doctorPath(x))
	add(doctorConfig(x))
	tokenCheck, hasToken := doctorToken(x)
	add(tokenCheck)
	meta, serverCheck := doctorServer(ctx, x)
	add(serverCheck)
	add(doctorVersion(x, meta))
	add(doctorSession(ctx, x, meta != nil || serverCheck.Code == agentapi.ErrServerTooOld, hasToken))
	add(doctorSkill(x))

	var first *check
	failed := 0
	for i := range d.Checks {
		if d.Checks[i].Result == checkFail {
			failed++
			if first == nil {
				first = &d.Checks[i]
			}
		}
	}
	if first == nil {
		return d, nil
	}
	f := fail(first.Code, "%d of %d checks failed; the first, %s: %s", failed, len(d.Checks), first.Name, first.Detail).
		hint(first.Hint).with(agentapi.ExtraChecks, d.Checks)
	f.noHint, f.text = first.Hint == "", d
	return nil, f
}

func doctorBinary(x *Exec) check {
	exe, err := x.Env.Executable()
	if err != nil {
		return check{Name: "binary", Result: checkWarn, Detail: fmt.Sprintf("framy %s (%s/%s); its path is unknown: %v", x.Env.Build.Version, x.Env.GOOS, x.Env.GOARCH, err)}
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return check{Name: "binary", Result: checkOK, Detail: fmt.Sprintf("framy %s (%s/%s) at %s", x.Env.Build.Version, x.Env.GOOS, x.Env.GOARCH, exe)}
}

// doctorPath checks that "framy" in a new shell is this binary.
func doctorPath(x *Exec) check {
	exe, err := x.Env.Executable()
	if err != nil {
		return check{Name: "path", Result: checkSkip, Detail: "the binary's path is unknown"}
	}
	exe = resolve(exe)
	found, err := x.Env.LookPath("framy")
	if err != nil {
		dir := filepath.Dir(exe)
		server, err := x.Server()
		if err != nil {
			server = DefaultURL
		}
		return check{Name: "path", Result: checkWarn, Detail: dir + " is not in PATH, so a new shell does not find framy",
			Hint: pathenv.Hint(x.Env.GOOS, x.Env.Getenv("SHELL"), x.Env.Home, dir, server)}
	}
	if found = resolve(found); !sameFile(found, exe) {
		return check{Name: "path", Result: checkWarn, Detail: "framy in PATH is " + found + ", not this binary; the first one in PATH runs"}
	}
	return check{Name: "path", Result: checkOK, Detail: "framy in PATH is this binary"}
}

// sameFile says a and b are one file: by the file system when both can be
// read, which a case or an 8.3 name on Windows does not fool, else by name.
func sameFile(a, b string) bool {
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	if errA == nil && errB == nil {
		return os.SameFile(ia, ib)
	}
	return a == b
}

func resolve(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		p = a
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p
}

func doctorConfig(x *Exec) check {
	p, err := x.Paths()
	if err != nil {
		f := x.failure(err)
		return check{Name: "config", Result: checkFail, Detail: f.Message, Code: f.Code}
	}
	if _, err := x.Settings(); err != nil {
		f := x.failure(err)
		return check{Name: "config", Result: checkFail, Detail: f.Message, Code: f.Code, Hint: f.Hint}
	}
	return check{Name: "config", Result: checkOK, Detail: "settings in " + p.Settings() + ", files the CLI may lose in " + p.Cache}
}

func doctorToken(x *Exec) (check, bool) {
	srv, err := x.Server()
	if err != nil {
		f := x.failure(err)
		return check{Name: "token", Result: checkFail, Detail: f.Message, Code: f.Code, Hint: f.Hint}, false
	}
	a := x.authState()
	switch {
	case a.err != nil:
		f := x.failure(a.err)
		return check{Name: "token", Result: checkFail, Detail: f.Message, Code: f.Code, Hint: f.Hint}, false
	case a.source == "env":
		return check{Name: "token", Result: checkOK, Detail: "FRAMY_TOKEN, for " + srv}, true
	case a.token != "":
		return check{Name: "token", Result: checkOK, Detail: fmt.Sprintf("saved for %s in %s", srv, a.source)}, true
	}
	return check{Name: "token", Result: checkFail, Detail: "no token for " + srv, Code: agentapi.ErrSignIn}, false
}

// doctorServer asks GET meta, which needs nobody signed in.
func doctorServer(ctx context.Context, x *Exec) (*agentapi.Meta, check) {
	c, err := x.Client()
	if err != nil {
		f := x.failure(err)
		return nil, check{Name: "server", Result: checkFail, Detail: f.Message, Code: f.Code, Hint: f.Hint}
	}
	m, err := c.Meta(ctx)
	if err != nil {
		f := x.failure(err)
		if f.Code == agentapi.ErrServerTooOld {
			return nil, check{Name: "server", Result: checkFail, Code: f.Code,
				Detail: c.Base() + " answers, but has no agent API yet (no GET " + agentapi.PathPrefix + "meta)"}
		}
		return nil, check{Name: "server", Result: checkFail, Detail: f.Message, Code: f.Code, Hint: f.Hint}
	}
	detail := fmt.Sprintf("%s answers: framy %s, agent API v%d", c.Base(), m.Server, m.API)
	if m.CatalogSyncedAt != nil {
		detail += ", catalog synced " + utc(*m.CatalogSyncedAt)
	}
	return m, check{Name: "server", Result: checkOK, Detail: detail}
}

func doctorVersion(x *Exec, m *agentapi.Meta) check {
	v := x.Env.Build.Version
	if !client.IsVersion(v) {
		return check{Name: "version", Result: checkWarn, Detail: "a development build (" + v + "); the server's oldest CLI is not checked"}
	}
	if m == nil {
		return check{Name: "version", Result: checkSkip, Detail: "the server did not say which CLIs it serves"}
	}
	if cmp, ok := client.CompareVersions(v, m.MinCLI); ok && cmp < 0 {
		return check{Name: "version", Result: checkFail, Code: agentapi.ErrCLITooOld,
			Detail: fmt.Sprintf("this CLI is %s; the server serves %s and newer", v, m.MinCLI)}
	}
	if cmp, ok := client.CompareVersions(v, m.Server); ok && cmp < 0 {
		return check{Name: "version", Result: checkWarn, Hint: "framy update",
			Detail: fmt.Sprintf("this CLI is %s; the server runs %s", v, m.Server)}
	}
	return check{Name: "version", Result: checkOK, Detail: "this CLI is " + v + ", which the server serves"}
}

// doctorSession asks GET status with the token, whether or not the server
// would serve this CLI otherwise: the token's own answer is what is
// checked.
func doctorSession(ctx context.Context, x *Exec, reachable, hasToken bool) check {
	if !hasToken || !reachable {
		return check{Name: "session", Result: checkSkip, Detail: "needs a token and the server"}
	}
	c, err := x.Client()
	if err != nil {
		return check{Name: "session", Result: checkSkip, Detail: err.Error()}
	}
	var st agentapi.Status
	err = c.Do(ctx, client.Request{Method: http.MethodGet, Path: agentapi.PathPrefix + "status", Auth: client.Bearer, SkipVersionCheck: true}, &st)
	if err != nil {
		f := x.failure(err)
		detail := f.Message
		if f.Code == agentapi.ErrSignIn {
			detail = "the server refused the token"
		}
		return check{Name: "session", Result: checkFail, Detail: detail, Code: f.Code, Hint: f.Hint}
	}
	return check{Name: "session", Result: checkOK, Detail: fmt.Sprintf("signed in as %s (id %d)", orDefault(st.Name, "a person"), st.UserID)}
}

// doctorSkill looks in the places framy skill install writes to (the
// agents' own folders, and ~/.agents), once for each folder on the disk, and
// says which copies there are and whether they are this binary's version. A
// SKILL.md framy did not write is the person's own, and is not a problem.
func doctorSkill(x *Exec) check {
	places, err := skillPlaces(x.Env)
	if err != nil {
		return check{Name: "skill", Result: checkSkip, Detail: "no home folder to look in"}
	}
	version := x.Env.Build.Version
	installed := installedSkills(places)
	var found, stale []string
	fixable := false // framy skill install would cure a problem
	for _, f := range installed {
		switch {
		case f.Err != nil:
			found = append(found, filepath.Join(f.Dir, "SKILL.md")+" (unreadable: "+f.Err.Error()+")")
		case !f.Ours && f.Link != "" && f.Content == nil:
			found = append(found, f.Dir+" (a link to "+f.Link+", which does not exist)")
			stale = append(stale, filepath.Join(f.Dir, "SKILL.md")+" is a link to "+f.Link+", which does not exist")
		case !f.Ours:
			found = append(found, f.Dir+" (not written by framy)")
		case f.Version == version:
			found = append(found, f.Dir+" ("+f.Version+")")
		default:
			found = append(found, f.Dir+" ("+f.Version+")")
			cmp, ok := client.CompareVersions(f.Version, version)
			switch {
			case ok && cmp > 0:
				// install leaves a newer skill alone: the binary is behind.
				stale = append(stale, fmt.Sprintf("%s is %s, newer than this binary's %s; framy update brings the binary up", f.Dir, f.Version, version))
			case f.Link != "":
				// install leaves a link alone: the file it points at is the one to update.
				stale = append(stale, fmt.Sprintf("%s is %s, not this binary's %s, and SKILL.md is a link to %s; update the link's target, or framy skill install --force replaces the link", f.Dir, f.Version, version, f.Link))
			default:
				stale = append(stale, fmt.Sprintf("%s is %s, not this binary's %s", f.Dir, f.Version, version))
				fixable = true
			}
		}
	}
	if len(found) == 0 {
		var where []string
		// The places install would write: not Claude Code's where there
		// is no Claude Code.
		for _, p := range places {
			if p.Default && (p.Always || dirExists(p.Root)) {
				where = append(where, p.Dir)
			}
		}
		return check{Name: "skill", Result: checkWarn, Hint: "framy skill install",
			Detail: "not installed in " + strings.Join(where, ", ")}
	}
	if dup := duplicateInAgents(installed); dup != "" {
		return check{Name: "skill", Result: checkWarn, Detail: dup + "; installed: " + strings.Join(found, ", ")}
	}
	if len(stale) > 0 {
		c := check{Name: "skill", Result: checkWarn, Detail: strings.Join(stale, "; ")}
		if fixable {
			c.Hint = "framy skill install"
		}
		return c
	}
	return check{Name: "skill", Result: checkOK, Detail: "installed: " + strings.Join(found, ", ")}
}
