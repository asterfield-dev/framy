// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	skillpkg "github.com/asterfield-dev/framy/skill/framy"
)

// Where the skill goes, by agent (docs/agents.md, The skill).
const (
	agentClaude = "claude"
	agentCodex  = "codex"
	agentAgents = "agents"
	// agentDir is the place --dir names.
	agentDir = "dir"
)

// What install did in a place.
const (
	skillInstalled = "installed"
	skillUpdated   = "updated"
	skillUpToDate  = "up_to_date"
	skillSkipped   = "skipped"
	skillFailed    = "failed"
)

var skillCmd = &Command{
	Name:    "skill",
	Summary: "Install the skill that teaches an agent framy, print it (as Markdown, not JSON, unless --json), or say where it is installed",
	Usage:   "framy skill install [--agent claude|codex|agents]... [--dir <skills folder>] [--force] | show | path",
	Example: "framy skill install",
	MinArgs: 1,
	MaxArgs: 1,
	// Install writes what it wrote before, show and path read.
	Repeat: true,
	Setup: func(fs *flag.FlagSet) Runner {
		var o skillOpts
		fs.Var(&o.agents, "agent", "install for this agent only: claude, codex or agents (the folder every agent of the Agent Skills format reads); repeat it for several. By default claude where ~/.claude exists, and agents always; codex only when named, since it reads agents too")
		fs.StringVar(&o.dir, "dir", "", "install into the skills folder DIR, as DIR/framy/SKILL.md (a project's .claude/skills or .agents/skills)")
		fs.BoolVar(&o.force, "force", false, "replace a SKILL.md that framy did not write, a link, or a newer one")
		return func(ctx context.Context, x *Exec) (any, error) { return runSkill(x, o) }
	},
}

// agentList is the repeatable --agent.
type agentList []string

func (a *agentList) String() string { return strings.Join(*a, ",") }

func (a *agentList) Set(v string) error {
	for _, s := range strings.Split(v, ",") {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			*a = append(*a, s)
		}
	}
	return nil
}

type skillOpts struct {
	agents agentList
	dir    string
	force  bool
}

func runSkill(x *Exec, o skillOpts) (any, error) {
	verb := x.Args[0]
	switch verb {
	case "install":
		return skillInstall(x, o)
	case "show", "path":
		if len(o.agents) > 0 || o.dir != "" || o.force {
			return nil, usageError("--agent, --dir and --force are for framy skill install").hint("framy skill --help")
		}
	default:
		return nil, usageError("skill has no %q; it takes install, show or path", verb).hint("framy skill --help")
	}
	if verb == "show" {
		return skillShown{Name: skillpkg.Name, Version: x.Env.Build.Version, Content: string(skillpkg.Render(x.Env.Build.Version))}, nil
	}
	places, err := skillPlaces(x.Env)
	if err != nil {
		return nil, err
	}
	out := skillPaths{Places: []skillFound{}}
	found := installedSkills(places)
	for _, f := range found {
		out.Places = append(out.Places, skillFound{Agent: f.Agent, Path: f.Dir, Version: f.Version, Framy: f.Ours})
	}
	out.Warning = duplicateInAgents(found)
	return out, nil
}

// skillShown is framy skill show: the skill as this binary writes it. It is
// a document to read, so it is written as it is, in text or in JSON mode,
// and only an explicit --json wraps it in the envelope.
type skillShown struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Content string `json:"content"`
}

func (s skillShown) writeText(w io.Writer) { io.WriteString(w, s.Content) }

// document says what to write when no one asked for the envelope.
func (s skillShown) document() string { return s.Content }

// skillFound is a skill that is installed in a place.
type skillFound struct {
	Agent string `json:"agent"`
	// Path is the skill's folder, which holds SKILL.md.
	Path string `json:"path"`
	// Version is the stamp, empty for a SKILL.md framy did not write.
	Version string `json:"version,omitempty"`
	// Framy says framy skill install wrote it, as the stamp shows.
	Framy bool `json:"framy"`
}

// skillPaths is framy skill path: where the skill is installed.
type skillPaths struct {
	Places  []skillFound `json:"places"`
	Warning string       `json:"warning,omitempty"`
}

func (s skillPaths) writeText(w io.Writer) {
	if len(s.Places) == 0 {
		fmt.Fprintln(w, "not installed; run framy skill install")
		return
	}
	for _, p := range s.Places {
		fmt.Fprintln(w, p.Path)
	}
}

// skillPlace is a place the skill can be installed in.
type skillPlace struct {
	Agent string
	// Root is the agent's own folder (~/.claude); its existence says the
	// agent is installed on this machine.
	Root string
	// Dir is the skill's folder, which holds SKILL.md.
	Dir string
	// Default: written when no --agent is named, where Root exists.
	// Always: and where it does not. Codex is neither: it reads
	// ~/.agents/skills too, and would list the skill twice.
	Default, Always bool
}

// skillPlaces are the three places of the contract, under the home folder,
// in the order claude, codex, agents. Claude Code moves its folder with
// CLAUDE_CONFIG_DIR and Codex with CODEX_HOME, and so does the skill with
// them. A path is built with filepath.Join, so on Windows it is
// %USERPROFILE%\.claude\skills\framy.
func skillPlaces(env *Env) ([]skillPlace, error) {
	root := func(override, folder string) (string, error) {
		if override != "" {
			if d := env.Getenv(override); d != "" && filepath.IsAbs(d) {
				return d, nil
			}
		}
		if env.Home == "" {
			return "", fail(agentapi.ErrLocal, "no home folder to put the skill in; $HOME is not set").hint("framy skill install --dir <skills folder>")
		}
		return filepath.Join(env.Home, folder), nil
	}
	claude, err := root("CLAUDE_CONFIG_DIR", ".claude")
	if err != nil {
		return nil, err
	}
	codex, err := root("CODEX_HOME", ".codex")
	if err != nil {
		return nil, err
	}
	agents, err := root("", ".agents")
	if err != nil {
		return nil, err
	}
	place := func(agent, root string, def, always bool) skillPlace {
		return skillPlace{Agent: agent, Root: root, Dir: filepath.Join(root, "skills", skillpkg.Name), Default: def, Always: always}
	}
	return []skillPlace{place(agentClaude, claude, true, false), place(agentCodex, codex, false, false), place(agentAgents, agents, true, true)}, nil
}

// skillState is what a place holds.
type skillState struct {
	// Found says a SKILL.md is there: a file, or a link, even one that
	// leads nowhere. An empty file is nothing (a write that was cut short).
	Found bool
	// Link is the target of a SKILL.md that is a symbolic link.
	Link string
	// Ours says it has framy's stamp; Version is the stamp.
	Ours    bool
	Version string
	Content []byte
	Err     error
}

func inspectSkill(dir string) skillState {
	path := filepath.Join(dir, skillpkg.FileName)
	li, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return skillState{}
	}
	if err != nil {
		return skillState{Found: true, Err: err}
	}
	var st skillState
	if li.Mode()&os.ModeSymlink != 0 {
		st.Link, _ = os.Readlink(path)
		if st.Link == "" {
			st.Link = "?"
		}
	}
	b, err := os.ReadFile(path)
	switch {
	case err != nil && st.Link != "":
		// A link to nothing is still a link, which install leaves alone.
		st.Found = true
		return st
	case err != nil:
		return skillState{Found: true, Err: err}
	case len(bytes.TrimSpace(b)) == 0 && st.Link == "":
		return skillState{}
	}
	v, ours := skillpkg.Stamp(b)
	st.Found, st.Ours, st.Version, st.Content = true, ours, v, b
	return st
}

// sameFolder says two folders are one on the disk, as when ~/.claude/skills
// is a link to ~/.agents/skills. A folder that is not there is not the
// same as another.
func sameFolder(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b)
}

func statDir(dir string) os.FileInfo {
	st, err := os.Stat(dir)
	if err != nil {
		return nil
	}
	return st
}

// installedFolder is a place with a skill in it.
type installedFolder struct {
	skillPlace
	skillState
}

// installedSkills are the places that hold a SKILL.md, once each: a folder
// that is the same as an earlier one is left out.
func installedSkills(places []skillPlace) []installedFolder {
	var out []installedFolder
	var seen []os.FileInfo
next:
	for _, p := range places {
		st := inspectSkill(p.Dir)
		if !st.Found {
			continue
		}
		info := statDir(p.Dir)
		for _, s := range seen {
			if sameFolder(s, info) {
				continue next
			}
		}
		if info != nil {
			seen = append(seen, info)
		}
		out = append(out, installedFolder{p, st})
	}
	return out
}

// duplicateInAgents says when Codex would list the skill twice: its own
// folder and ~/.agents both hold framy's.
func duplicateInAgents(found []installedFolder) string {
	var codex, agents bool
	for _, f := range found {
		if !f.Ours {
			continue
		}
		switch f.Agent {
		case agentCodex:
			codex = true
		case agentAgents:
			agents = true
		}
	}
	if codex && agents {
		return "framy's skill is in both ~/.codex/skills and ~/.agents/skills, and Codex reads both, so it may list the skill twice; delete the folder in ~/.codex/skills"
	}
	return ""
}

// skillPlaceOut is what install did in one place.
type skillPlaceOut struct {
	Agent string `json:"agent"`
	// Path is the skill's folder.
	Path   string `json:"path"`
	Action string `json:"action"`
	// Version is the skill's version now; Was the one it replaced.
	Version string `json:"version,omitempty"`
	Was     string `json:"was,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// skillInstallOut is framy skill install.
type skillInstallOut struct {
	Version string          `json:"version"`
	Places  []skillPlaceOut `json:"places"`
}

func (s skillInstallOut) writeText(w io.Writer) {
	width := 0
	for _, p := range s.Places {
		width = max(width, len(p.Agent))
	}
	for _, p := range s.Places {
		line := fmt.Sprintf("%-10s %-*s  %s", strings.ReplaceAll(p.Action, "_", " "), width, p.Agent, p.Path)
		switch {
		case p.Was != "" && p.Version != "" && p.Was != p.Version:
			line += fmt.Sprintf("  (%s -> %s)", p.Was, p.Version)
		case p.Version != "" && p.Action != skillSkipped:
			line += "  (" + p.Version + ")"
		}
		fmt.Fprintln(w, line)
		if p.Reason != "" {
			fmt.Fprintf(w, "           %-*s  %s\n", width, "", p.Reason)
		}
	}
}

func skillInstall(x *Exec, o skillOpts) (any, error) {
	version := x.Env.Build.Version
	want := skillpkg.Render(version)

	type target struct {
		skillPlace
		// skip says why this place is left alone before anything is read.
		skip string
	}
	var targets []target
	switch {
	case o.dir != "":
		if len(o.agents) > 0 {
			return nil, usageError("--dir names a skills folder itself; it does not go with --agent").hint("framy skill --help")
		}
		dir, err := filepath.Abs(o.dir)
		if err != nil {
			return nil, usageError("--dir %q: %v", o.dir, err)
		}
		targets = []target{{skillPlace: skillPlace{Agent: agentDir, Dir: filepath.Join(dir, skillpkg.Name)}}}
	default:
		places, err := skillPlaces(x.Env)
		if err != nil {
			return nil, err
		}
		named := map[string]bool{}
		for _, a := range o.agents {
			if a != agentClaude && a != agentCodex && a != agentAgents {
				f := usageError("--agent %q: it takes claude, codex or agents", a).hint("framy skill --help")
				f.Field, f.Allowed = "agent", []any{agentClaude, agentCodex, agentAgents}
				return nil, f
			}
			named[a] = true
		}
		for _, p := range places {
			t := target{skillPlace: p}
			switch {
			case named[p.Agent]:
				// Asked for: written even where the agent's folder is not.
			case len(named) > 0:
				continue
			case !p.Default:
				t.skip = fmt.Sprintf("Codex reads ~/.agents/skills too, so the skill is not written twice; --agent %s writes %s", p.Agent, p.Dir)
			case !p.Always && !dirExists(p.Root):
				t.skip = fmt.Sprintf("%s does not exist, so this agent is not installed here; --agent %s installs anyway", p.Root, p.Agent)
			}
			targets = append(targets, t)
		}
	}

	out := skillInstallOut{Version: version}
	failed := 0
	var done []os.FileInfo
	var doneAgents []string
	for _, t := range targets {
		r := skillPlaceOut{Agent: t.Agent, Path: t.Dir}
		same := ""
		if info := statDir(t.Dir); info != nil {
			for i, d := range done {
				if sameFolder(d, info) {
					same = doneAgents[i]
				}
			}
		}
		switch {
		case t.skip != "":
			r.Action, r.Reason = skillSkipped, t.skip
		case same != "":
			r.Action, r.Reason = skillSkipped, "the same folder as the "+same+" place, which is done"
		default:
			r = installSkillIn(t.Dir, t.Agent, want, version, o.force)
			if info := statDir(t.Dir); info != nil && r.Action != skillFailed {
				done, doneAgents = append(done, info), append(doneAgents, t.Agent)
			}
		}
		if r.Action == skillFailed {
			failed++
		}
		out.Places = append(out.Places, r)
	}
	if failed > 0 {
		f := fail(agentapi.ErrLocal, "the skill could not be written in %d of %d places; the first: %s", failed, len(out.Places), firstFailure(out.Places)).
			with("places", out.Places)
		f.noHint, f.text = true, out
		return nil, f
	}
	return out, nil
}

func firstFailure(places []skillPlaceOut) string {
	for _, p := range places {
		if p.Action == skillFailed {
			return p.Reason
		}
	}
	return ""
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// installSkillIn writes the skill into dir when it should: nothing there,
// a skill framy wrote (an older one, or one that differs), or anything
// with force. A SKILL.md framy did not write is left alone, and so is a
// link (it points at a file the person keeps elsewhere, and a plain file
// would take its place) and a newer skill, which an older binary must not
// turn back.
func installSkillIn(dir, agent string, want []byte, version string, force bool) skillPlaceOut {
	r := skillPlaceOut{Agent: agent, Path: dir, Version: version}
	st := inspectSkill(dir)
	write := func(action, reason string) skillPlaceOut {
		if err := writeSkill(dir, want); err != nil {
			r.Action, r.Version, r.Reason = skillFailed, "", err.Error()
			return r
		}
		r.Action, r.Was, r.Reason = action, st.Version, reason
		return r
	}
	switch {
	case st.Err != nil:
		if !force {
			r.Action, r.Version, r.Reason = skillFailed, "", fmt.Sprintf("cannot read %s: %v", filepath.Join(dir, skillpkg.FileName), st.Err)
			return r
		}
		return write(skillUpdated, "replaced a SKILL.md that could not be read (--force)")
	case !st.Found:
		return write(skillInstalled, "")
	case st.Link != "":
		if !force {
			r.Action, r.Version = skillSkipped, ""
			r.Reason = fmt.Sprintf("SKILL.md is a link to %s; framy leaves links alone, so update the target, or --force replaces the link", st.Link)
			return r
		}
		st.Version = ""
		return write(skillUpdated, "replaced a link (--force)")
	case !st.Ours:
		if !force {
			r.Action, r.Version = skillSkipped, ""
			r.Reason = "a SKILL.md is there that framy did not write, so it is left alone; --force replaces it"
			return r
		}
		st.Version = ""
		return write(skillUpdated, "replaced a SKILL.md that framy did not write (--force)")
	case bytes.Equal(bytes.ReplaceAll(st.Content, []byte("\r\n"), []byte("\n")), want):
		// Line ends do not matter: a Windows editor or git may have
		// turned them into "\r\n".
		r.Action = skillUpToDate
		return r
	}
	if cmp, ok := client.CompareVersions(st.Version, version); ok && cmp > 0 && !force {
		r.Action, r.Version, r.Was = skillSkipped, st.Version, ""
		r.Reason = fmt.Sprintf("the skill there is %s, newer than this binary's %s; framy update brings the binary up, --force writes this one", st.Version, version)
		return r
	}
	return write(skillUpdated, "")
}

// writeSkill writes SKILL.md in dir through a file of its own that is
// flushed to the disk and then renamed, so an agent that reads the skill
// never sees half of it, nor an empty file after a crash.
func writeSkill(dir string, content []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".SKILL.md.*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(content)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, 0o644)
	}
	if err == nil {
		err = os.Rename(name, filepath.Join(dir, skillpkg.FileName))
	}
	if err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
