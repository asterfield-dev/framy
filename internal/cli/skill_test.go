// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
	skillpkg "github.com/asterfield-dev/framy/skill/framy"
)

// The harness runs as 0.1.0-alpha.12.
const harnessVersion = "0.1.0-alpha.12"

func (h *harness) skillDir(parts ...string) string {
	return filepath.Join(append([]string{h.home}, parts...)...)
}

func (h *harness) mkdir(parts ...string) string {
	h.t.Helper()
	d := h.skillDir(parts...)
	if err := os.MkdirAll(d, 0o755); err != nil {
		h.t.Fatal(err)
	}
	return d
}

// install runs framy skill install and gives its places by agent.
func (h *harness) install(args ...string) (map[string]skillPlaceOut, skillInstallOut) {
	h.t.Helper()
	var out skillInstallOut
	h.run(append([]string{"skill", "install"}, args...)...).data(h.t, &out)
	m := map[string]skillPlaceOut{}
	for _, p := range out.Places {
		m[p.Agent] = p
	}
	return m, out
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readSkill(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func stamped(version string) string {
	return "---\nname: framy\ndescription: older\nmetadata:\n  framy-version: \"" + version + "\"\n---\nan older skill\n"
}

func TestSkillInstallGoesWhereTheAgentsAre(t *testing.T) {
	h := newHarness(t)
	h.mkdir(".claude") // Claude Code is here, Codex is too
	h.mkdir(".codex")

	got, out := h.install()
	if out.Version != harnessVersion {
		t.Errorf("version %q", out.Version)
	}
	claude := h.skillDir(".claude", "skills", "framy")
	agents := h.skillDir(".agents", "skills", "framy")
	if p := got["claude"]; p.Action != skillInstalled || p.Path != claude || p.Version != harnessVersion {
		t.Errorf("claude %+v", p)
	}
	if p := got["agents"]; p.Action != skillInstalled || p.Path != agents {
		t.Errorf("agents %+v", p)
	}
	// Codex reads ~/.agents/skills, so it is not written too.
	if p := got["codex"]; p.Action != skillSkipped || !strings.Contains(p.Reason, "~/.agents/skills") || !strings.Contains(p.Reason, "--agent codex") {
		t.Errorf("codex %+v", p)
	}
	if _, err := os.Stat(h.skillDir(".codex", "skills")); !os.IsNotExist(err) {
		t.Error("a skill was written for Codex by default")
	}
	want := string(skillpkg.Render(harnessVersion))
	for _, d := range []string{claude, agents} {
		if readSkill(t, d) != want {
			t.Errorf("%s holds another skill than the binary's", d)
		}
	}
	if v, ok := skillpkg.Stamp([]byte(want)); !ok || v != harnessVersion {
		t.Errorf("stamp %q %v", v, ok)
	}

	got, _ = h.install()
	if got["claude"].Action != skillUpToDate || got["agents"].Action != skillUpToDate {
		t.Errorf("second run %+v", got)
	}
}

func TestSkillInstallWithNoAgentFoldersStillFillsAgents(t *testing.T) {
	h := newHarness(t)
	got, _ := h.install()
	if got["agents"].Action != skillInstalled || got["claude"].Action != skillSkipped || got["codex"].Action != skillSkipped {
		t.Errorf("%+v", got)
	}
}

func TestSkillInstallForOneAgent(t *testing.T) {
	for _, tc := range []struct {
		agent string
		dir   []string
	}{
		{"claude", []string{".claude", "skills", "framy"}},
		{"codex", []string{".codex", "skills", "framy"}},
		{"agents", []string{".agents", "skills", "framy"}},
	} {
		h := newHarness(t)
		got, out := h.install("--agent", tc.agent)
		// An agent asked for is written even where its folder is not.
		if len(out.Places) != 1 || got[tc.agent].Action != skillInstalled || got[tc.agent].Path != h.skillDir(tc.dir...) {
			t.Errorf("--agent %s: %+v", tc.agent, out)
		}
		if readSkill(t, h.skillDir(tc.dir...)) != string(skillpkg.Render(harnessVersion)) {
			t.Errorf("--agent %s wrote another skill", tc.agent)
		}
	}

	// The flag may be repeated, or take a list.
	for _, args := range [][]string{{"--agent", "claude", "--agent", "CODEX"}, {"--agent", "claude,codex"}} {
		h := newHarness(t)
		got, out := h.install(args...)
		if len(out.Places) != 2 || got["claude"].Action != skillInstalled || got["codex"].Action != skillInstalled {
			t.Errorf("%v: %+v", args, out)
		}
		if _, err := os.Stat(h.skillDir(".agents")); !os.IsNotExist(err) {
			t.Errorf("%v wrote ~/.agents too", args)
		}
	}

	h := newHarness(t)
	for _, bad := range []string{"all", "cursor"} {
		e := h.run("skill", "install", "--agent", bad).failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
		if allowed, _ := e["allowed"].([]any); len(allowed) != 3 || e["field"] != "agent" {
			t.Errorf("--agent %s: error %v", bad, e)
		}
	}
}

func TestSkillInstallUpdatesAnOlderOneAndKeepsANewerOne(t *testing.T) {
	h := newHarness(t)
	claude := h.skillDir(".claude", "skills", "framy")
	writeFile(t, filepath.Join(claude, "SKILL.md"), stamped("0.1.0-alpha.3"))

	got, _ := h.install("--agent", "claude")
	if p := got["claude"]; p.Action != skillUpdated || p.Was != "0.1.0-alpha.3" || p.Version != harnessVersion {
		t.Errorf("update %+v", p)
	}
	if readSkill(t, claude) != string(skillpkg.Render(harnessVersion)) {
		t.Error("the older skill was not replaced")
	}

	// The same version with other content is still ours: written again.
	writeFile(t, filepath.Join(claude, "SKILL.md"), stamped(harnessVersion))
	if got, _ := h.install("--agent", "claude"); got["claude"].Action != skillUpdated {
		t.Errorf("same stamp, other text: %+v", got["claude"])
	}

	// A skill of a newer binary is not turned back by an older one.
	newer := stamped("0.2.0")
	writeFile(t, filepath.Join(claude, "SKILL.md"), newer)
	got, _ = h.install("--agent", "claude")
	if p := got["claude"]; p.Action != skillSkipped || p.Version != "0.2.0" || !strings.Contains(p.Reason, "newer") || !strings.Contains(p.Reason, "--force") {
		t.Errorf("newer %+v", p)
	}
	if readSkill(t, claude) != newer {
		t.Error("a newer skill was overwritten")
	}
	got, _ = h.install("--agent", "claude", "--force")
	if got["claude"].Action != skillUpdated || readSkill(t, claude) != string(skillpkg.Render(harnessVersion)) {
		t.Errorf("--force over a newer one: %+v", got["claude"])
	}
}

func TestSkillInstallLeavesAForeignSkillAlone(t *testing.T) {
	h := newHarness(t)
	mine := "---\nname: framy\ndescription: my own notes on framy\n---\nuse the blue one\n"
	dir := h.skillDir(".agents", "skills", "framy")
	writeFile(t, filepath.Join(dir, "SKILL.md"), mine)
	writeFile(t, filepath.Join(dir, "notes.txt"), "keep")

	r := h.run("skill", "install", "--agent", "agents")
	if r.code != 0 {
		t.Fatalf("a foreign skill is a skip, not a failure: exit %d %s", r.code, r.stdout)
	}
	var out skillInstallOut
	r.data(t, &out)
	p := out.Places[0]
	if p.Action != skillSkipped || !strings.Contains(p.Reason, "did not write") || !strings.Contains(p.Reason, "--force") {
		t.Errorf("foreign %+v", p)
	}
	if readSkill(t, dir) != mine {
		t.Error("a SKILL.md framy did not write was overwritten")
	}

	got, _ := h.install("--agent", "agents", "--force")
	if p := got["agents"]; p.Action != skillUpdated || p.Was != "" || !strings.Contains(p.Reason, "--force") {
		t.Errorf("--force %+v", p)
	}
	if readSkill(t, dir) != string(skillpkg.Render(harnessVersion)) {
		t.Error("--force did not replace it")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "notes.txt")); string(b) != "keep" {
		t.Error("a file of the person's beside the skill was touched")
	}
}

func TestSkillInstallInto(t *testing.T) {
	h := newHarness(t)
	skills := filepath.Join(t.TempDir(), "project", ".claude", "skills")
	dir := filepath.Join(skills, "framy")
	got, out := h.install("--dir", skills)
	if len(out.Places) != 1 || got["dir"].Path != dir || got["dir"].Action != skillInstalled {
		t.Errorf("--dir %+v", out)
	}
	// The skill's folder is named as the skill is.
	if readSkill(t, dir) != string(skillpkg.Render(harnessVersion)) {
		t.Error("the skill is not in <dir>/framy")
	}
	if _, err := os.Stat(filepath.Join(skills, "SKILL.md")); !os.IsNotExist(err) {
		t.Error("a SKILL.md was written at the root of the skills folder, where no agent reads it")
	}
	if _, err := os.Stat(h.skillDir(".agents")); !os.IsNotExist(err) {
		t.Error("--dir also wrote the default places")
	}
	if got, _ := h.install("--dir", skills); got["dir"].Action != skillUpToDate {
		t.Errorf("again %+v", got["dir"])
	}
	h.run("skill", "install", "--dir", skills, "--agent", "claude").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
}

func TestSkillInstallFollowsTheAgentsOwnFolders(t *testing.T) {
	h := newHarness(t)
	cfg := t.TempDir()
	h.env["CLAUDE_CONFIG_DIR"] = filepath.Join(cfg, "claude-home")
	h.env["CODEX_HOME"] = filepath.Join(cfg, "codex-home")
	if err := os.MkdirAll(h.env["CLAUDE_CONFIG_DIR"], 0o755); err != nil {
		t.Fatal(err)
	}
	got, _ := h.install()
	if got["claude"].Path != filepath.Join(h.env["CLAUDE_CONFIG_DIR"], "skills", "framy") || got["claude"].Action != skillInstalled {
		t.Errorf("claude %+v", got["claude"])
	}
	if got["codex"].Action != skillSkipped {
		t.Errorf("codex %+v", got["codex"])
	}
	got, _ = h.install("--agent", "codex")
	if got["codex"].Path != filepath.Join(h.env["CODEX_HOME"], "skills", "framy") {
		t.Errorf("codex %+v", got["codex"])
	}
	// A relative override is nobody's folder.
	h.env["CLAUDE_CONFIG_DIR"] = "relative"
	if got, _ := h.install("--agent", "claude"); got["claude"].Path != h.skillDir(".claude", "skills", "framy") {
		t.Errorf("relative override: %+v", got["claude"])
	}
}

// A Windows checkout or editor may have turned the file's line ends into
// "\r\n": it is still the skill, and still up to date.
func TestSkillWithWindowsLineEnds(t *testing.T) {
	h := newHarness(t)
	h.goos = "windows"
	dir := h.skillDir(".claude", "skills", "framy")
	want := string(skillpkg.Render(harnessVersion))
	writeFile(t, filepath.Join(dir, "SKILL.md"), strings.ReplaceAll(want, "\n", "\r\n"))
	if got, _ := h.install("--agent", "claude"); got["claude"].Action != skillUpToDate {
		t.Errorf("CRLF copy: %+v", got["claude"])
	}
	writeFile(t, filepath.Join(dir, "SKILL.md"), strings.ReplaceAll(stamped("0.1.0-alpha.1"), "\n", "\r\n"))
	if got, _ := h.install("--agent", "claude"); got["claude"].Action != skillUpdated || got["claude"].Was != "0.1.0-alpha.1" {
		t.Errorf("older CRLF copy: %+v", got["claude"])
	}
	if strings.Contains(readSkill(t, dir), "\r") {
		t.Error("the skill was written with CRLF")
	}
}

func TestSkillInstallFailureIsReportedPlace(t *testing.T) {
	h := newHarness(t)
	// ~/.claude/skills is a file, so nothing can be made inside it.
	writeFile(t, h.skillDir(".claude", "skills"), "in the way")
	r := h.run("skill", "install", "--agent", "claude", "--agent", "codex", "--agent", "agents")
	e := r.failed(t, agentapi.ExitFailed, agentapi.ErrLocal)
	places, _ := extra(e)["places"].([]any)
	if len(places) != 3 {
		t.Fatalf("places %v", e)
	}
	byAgent := map[string]map[string]any{}
	for _, p := range places {
		m := p.(map[string]any)
		byAgent[m["agent"].(string)] = m
	}
	if byAgent["claude"]["action"] != skillFailed || byAgent["agents"]["action"] != skillInstalled {
		t.Errorf("places %v", places)
	}
	if _, ok := e["hint"]; ok {
		t.Errorf("hint %v", e["hint"])
	}

	h.term = true
	r = h.run("skill", "install", "--agent", "claude", "--agent", "codex", "--agent", "agents")
	if !strings.Contains(r.stdout, "failed") || !strings.Contains(r.stdout, "up to date") || !strings.Contains(r.stderr, "error: the skill could not be written in 1 of 3 places") {
		t.Errorf("text:\n%s\nstderr: %s", r.stdout, r.stderr)
	}
}

func TestSkillInstallText(t *testing.T) {
	h := newHarness(t)
	h.mkdir(".claude")
	writeFile(t, h.skillDir(".agents", "skills", "framy", "SKILL.md"), stamped("0.1.0-alpha.3"))
	h.term = true
	r := h.run("skill", "install")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	for _, want := range []string{
		"installed  claude  " + h.skillDir(".claude", "skills", "framy") + "  (" + harnessVersion + ")",
		"updated    agents  " + h.skillDir(".agents", "skills", "framy") + "  (0.1.0-alpha.3 -> " + harnessVersion + ")",
		"skipped    codex",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text lacks %q:\n%s", want, r.stdout)
		}
	}
	r = h.run("skill", "install")
	if !strings.Contains(r.stdout, "up to date  claude") && !strings.Contains(r.stdout, "up to date claude") {
		t.Errorf("second run:\n%s", r.stdout)
	}
}

func TestSkillShowIsTheDocument(t *testing.T) {
	h := newHarness(t)
	want := string(skillpkg.Render(harnessVersion))
	// Not on a terminal, where the output is JSON: still the Markdown.
	if r := h.run("skill", "show"); r.code != 0 || r.stdout != want {
		t.Errorf("show without a terminal: exit %d\n%q", r.code, r.stdout)
	}
	h.term = true
	if r := h.run("skill", "show"); r.stdout != want {
		t.Errorf("show on a terminal:\n%q", r.stdout)
	}
	// Asked for in so many words, the envelope.
	h.term = false
	for _, args := range [][]string{{"skill", "show", "--json"}, {"--json", "skill", "show"}} {
		var out skillShown
		h.run(args...).data(t, &out)
		if out.Name != "framy" || out.Version != harnessVersion || out.Content != want {
			t.Errorf("%v: %q %q", args, out.Name, out.Version)
		}
	}
	h.run("skill", "show", "--force").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
}

func TestSkillPath(t *testing.T) {
	h := newHarness(t)
	var out skillPaths
	h.run("skill", "path").data(t, &out)
	if out.Places == nil || len(out.Places) != 0 {
		t.Errorf("nothing installed: %+v", out)
	}
	h.term = true
	if r := h.run("skill", "path"); !strings.Contains(r.stdout, "framy skill install") {
		t.Errorf("text %q", r.stdout)
	}

	h.term = false
	h.install("--agent", "claude")
	writeFile(t, h.skillDir(".agents", "skills", "framy", "SKILL.md"), "---\nname: framy\n---\nmine\n")
	h.run("skill", "path").data(t, &out)
	if len(out.Places) != 2 {
		t.Fatalf("places %+v", out)
	}
	if p := out.Places[0]; p.Agent != "claude" || !p.Framy || p.Version != harnessVersion || p.Path != h.skillDir(".claude", "skills", "framy") {
		t.Errorf("claude %+v", p)
	}
	if p := out.Places[1]; p.Agent != "agents" || p.Framy || p.Version != "" {
		t.Errorf("agents %+v", p)
	}
	h.term = true
	if r := h.run("skill", "path"); r.stdout != h.skillDir(".claude", "skills", "framy")+"\n"+h.skillDir(".agents", "skills", "framy")+"\n" {
		t.Errorf("text %q", r.stdout)
	}
}

func TestSkillCommandLine(t *testing.T) {
	h := newHarness(t)
	h.run("skill").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	e := h.run("skill", "frob").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if e["hint"] != "framy skill --help" {
		t.Errorf("hint %v", e["hint"])
	}
	h.run("skill", "install", "extra").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	h.run("skill", "path", "--dir", "x").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)

	var help commandHelpOut
	h.run("skill", "--help").data(t, &help)
	var names []string
	for _, f := range help.Flags {
		names = append(names, f.Name)
	}
	if strings.Join(names, " ") != "--agent --dir --force --json --text" {
		t.Errorf("flags %v", names)
	}
}

func TestNoHomeFolder(t *testing.T) {
	h := newHarness(t)
	h.home = ""
	e := h.run("skill", "install").failed(t, agentapi.ExitFailed, agentapi.ErrLocal)
	if !strings.Contains(e["message"].(string), "HOME") {
		t.Errorf("error %v", e)
	}
	// --dir needs no home.
	dir := filepath.Join(t.TempDir(), "s")
	if got, _ := h.install("--dir", dir); got["dir"].Action != skillInstalled {
		t.Errorf("--dir %+v", got["dir"])
	}
}

func TestDoctorSaysWhichSkillVersionIsInstalled(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	skillCheck := func() check {
		t.Helper()
		var out doctorOut
		r := h.run("doctor")
		e := r.envelope(t)
		if e.OK {
			r.data(t, &out)
		} else {
			t.Fatalf("doctor failed: %s", r.stdout)
		}
		for _, c := range out.Checks {
			if c.Name == "skill" {
				return c
			}
		}
		t.Fatal("no skill check")
		return check{}
	}

	// Without Claude Code, doctor does not send the person to its folder.
	c := skillCheck()
	if c.Result != checkWarn || c.Hint != "framy skill install" || strings.Contains(c.Detail, h.skillDir(".claude")) || !strings.Contains(c.Detail, h.skillDir(".agents", "skills", "framy")) {
		t.Errorf("none installed, no Claude Code: %+v", c)
	}
	h.mkdir(".claude")
	c = skillCheck()
	if c.Result != checkWarn || c.Hint != "framy skill install" || !strings.Contains(c.Detail, h.skillDir(".claude", "skills", "framy")) {
		t.Errorf("none installed: %+v", c)
	}

	h.install("--agent", "claude")
	c = skillCheck()
	if c.Result != checkOK || !strings.Contains(c.Detail, "("+harnessVersion+")") {
		t.Errorf("current: %+v", c)
	}

	writeFile(t, h.skillDir(".codex", "skills", "framy", "SKILL.md"), stamped("0.1.0-alpha.3"))
	c = skillCheck()
	if c.Result != checkWarn || c.Hint != "framy skill install" || !strings.Contains(c.Detail, "0.1.0-alpha.3") || !strings.Contains(c.Detail, "not this binary's "+harnessVersion) {
		t.Errorf("older: %+v", c)
	}

	writeFile(t, h.skillDir(".codex", "skills", "framy", "SKILL.md"), stamped("0.3.0"))
	c = skillCheck()
	// install leaves a newer copy alone, so doctor does not send the person
	// to it: the binary is what is behind.
	if c.Result != checkWarn || c.Hint != "" || !strings.Contains(c.Detail, "newer than this binary's") || !strings.Contains(c.Detail, "framy update") {
		t.Errorf("newer: %+v", c)
	}

	// framy skill install repairs the older one, and doctor agrees.
	writeFile(t, h.skillDir(".codex", "skills", "framy", "SKILL.md"), stamped("0.1.0-alpha.3"))
	h.install("--agent", "claude", "--agent", "codex")
	if c = skillCheck(); c.Result != checkOK {
		t.Errorf("after install: %+v", c)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
}

// A SKILL.md that is a link points at a file kept elsewhere (dotfiles, a
// store): a plain file would take the link's place and the next switch of
// the store would stop on it.
func TestSkillInstallLeavesALinkAlone(t *testing.T) {
	for _, tc := range []struct {
		name, target string // target's text; "" makes a link to nothing
	}{
		{"a link to framy's own older copy", stamped("0.1.0-alpha.11")},
		{"a link to a foreign file", "---\nname: framy\n---\nmine\n"},
		{"a link to nothing", ""},
	} {
		h := newHarness(t)
		store := filepath.Join(t.TempDir(), "dotfiles", "SKILL.md")
		if tc.target != "" {
			writeFile(t, store, tc.target)
		}
		dir := h.skillDir(".agents", "skills", "framy")
		symlink(t, store, filepath.Join(dir, "SKILL.md"))

		got, _ := h.install("--agent", "agents")
		p := got["agents"]
		if p.Action != skillSkipped || !strings.Contains(p.Reason, "link to "+store) || !strings.Contains(p.Reason, "--force") {
			t.Errorf("%s: %+v", tc.name, p)
		}
		if li, err := os.Lstat(filepath.Join(dir, "SKILL.md")); err != nil || li.Mode()&os.ModeSymlink == 0 {
			t.Errorf("%s: the link is gone: %v", tc.name, err)
		}
		if b, _ := os.ReadFile(store); tc.target != "" && string(b) != tc.target {
			t.Errorf("%s: the target was written through the link", tc.name)
		}

		got, _ = h.install("--agent", "agents", "--force")
		if got["agents"].Action != skillUpdated || !strings.Contains(got["agents"].Reason, "link") {
			t.Errorf("%s --force: %+v", tc.name, got["agents"])
		}
		if li, err := os.Lstat(filepath.Join(dir, "SKILL.md")); err != nil || li.Mode()&os.ModeSymlink != 0 {
			t.Errorf("%s --force: SKILL.md is still a link", tc.name)
		}
		if b, _ := os.ReadFile(store); tc.target != "" && string(b) != tc.target {
			t.Errorf("%s --force: the target changed", tc.name)
		}
	}
}

// A skill folder that is a link is followed: the file in it is a file.
func TestSkillInstallFollowsALinkedFolder(t *testing.T) {
	h := newHarness(t)
	store := filepath.Join(t.TempDir(), "store", "framy")
	writeFile(t, filepath.Join(store, "SKILL.md"), stamped("0.1.0-alpha.11"))
	symlink(t, store, h.skillDir(".agents", "skills", "framy"))
	got, _ := h.install("--agent", "agents")
	if got["agents"].Action != skillUpdated || readSkill(t, store) != string(skillpkg.Render(harnessVersion)) {
		t.Errorf("%+v", got["agents"])
	}
}

// ~/.claude/skills a link to ~/.agents/skills is one folder: written once,
// listed once.
func TestTheSameFolderTwice(t *testing.T) {
	h := newHarness(t)
	h.mkdir(".claude")
	h.mkdir(".agents", "skills")
	symlink(t, h.skillDir(".agents", "skills"), h.skillDir(".claude", "skills"))

	got, out := h.install()
	if len(out.Places) != 3 {
		t.Fatalf("%+v", out)
	}
	if got["claude"].Action != skillInstalled || got["agents"].Action != skillSkipped || !strings.Contains(got["agents"].Reason, "the same folder as the claude place") {
		t.Errorf("claude %+v, agents %+v", got["claude"], got["agents"])
	}
	var paths skillPaths
	h.run("skill", "path").data(t, &paths)
	if len(paths.Places) != 1 || paths.Places[0].Agent != "claude" {
		t.Errorf("path lists the same file twice: %+v", paths)
	}
	h.install()
	if got, _ := h.install(); got["claude"].Action != skillUpToDate {
		t.Errorf("again: %+v", got["claude"])
	}
}

// Codex reads ~/.agents/skills too: both folders holding framy's skill
// make it appear twice, and path and doctor say so.
func TestCodexListsTheSkillTwice(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	h.install("--agent", "agents", "--agent", "codex")
	var paths skillPaths
	h.run("skill", "path").data(t, &paths)
	if len(paths.Places) != 2 || !strings.Contains(paths.Warning, "twice") {
		t.Errorf("path %+v", paths)
	}
	var out doctorOut
	h.run("doctor").data(t, &out)
	for _, c := range out.Checks {
		if c.Name == "skill" && (c.Result != checkWarn || !strings.Contains(c.Detail, "twice")) {
			t.Errorf("doctor %+v", c)
		}
	}
}

// A write cut short leaves an empty file, which is nothing, not someone's
// own skill.
func TestAnEmptySkillIsNothing(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.skillDir(".agents", "skills", "framy", "SKILL.md"), " \n")
	if got, _ := h.install("--agent", "agents"); got["agents"].Action != skillInstalled {
		t.Errorf("%+v", got["agents"])
	}
}

// A link is left alone by install, so doctor names the target to update
// and does not send the person to a command that skips it.
func TestDoctorOnALinkedOlderSkill(t *testing.T) {
	h := newHarness(t)
	h.saveToken(h.f.srv.URL, h.f.token, 0o600)
	store := filepath.Join(t.TempDir(), "dotfiles", "SKILL.md")
	writeFile(t, store, stamped("0.1.0-alpha.11"))
	symlink(t, store, h.skillDir(".agents", "skills", "framy", "SKILL.md"))
	var out doctorOut
	h.run("doctor").data(t, &out)
	for _, c := range out.Checks {
		if c.Name != "skill" {
			continue
		}
		if c.Result != checkWarn || c.Hint != "" || !strings.Contains(c.Detail, "link to "+store) || !strings.Contains(c.Detail, "update the link's target") || !strings.Contains(c.Detail, "--force") {
			t.Errorf("linked older: %+v", c)
		}
		return
	}
	t.Fatal("no skill check")
}
