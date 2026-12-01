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
	h.mkdir(".claude") // Claude Code is here, Codex is not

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
	if p := got["codex"]; p.Action != skillSkipped || !strings.Contains(p.Reason, ".codex") || !strings.Contains(p.Reason, "--agent codex") {
		t.Errorf("codex %+v", p)
	}
	if _, err := os.Stat(h.skillDir(".codex")); !os.IsNotExist(err) {
		t.Error("a folder for Codex was made though Codex is not here")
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

	// With Codex there too, it gets the skill.
	h.mkdir(".codex")
	got, _ = h.install()
	if got["codex"].Action != skillInstalled || got["claude"].Action != skillUpToDate || got["agents"].Action != skillUpToDate {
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

	h := newHarness(t)
	got, out := h.install("--agent", "ALL")
	if len(out.Places) != 3 || got["claude"].Action != skillInstalled || got["codex"].Action != skillInstalled || got["agents"].Action != skillInstalled {
		t.Errorf("--agent all: %+v", out)
	}

	e := h.run("skill", "install", "--agent", "cursor").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
	if allowed, _ := e["allowed"].([]any); len(allowed) != 4 || e["field"] != "agent" {
		t.Errorf("error %v", e)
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
	dir := filepath.Join(t.TempDir(), "my", "framy-skill")
	got, out := h.install("--dir", dir)
	if len(out.Places) != 1 || got["dir"].Path != dir || got["dir"].Action != skillInstalled {
		t.Errorf("--dir %+v", out)
	}
	if readSkill(t, dir) != string(skillpkg.Render(harnessVersion)) {
		t.Error("the skill is not in the folder itself")
	}
	if _, err := os.Stat(h.skillDir(".agents")); !os.IsNotExist(err) {
		t.Error("--dir also wrote the default places")
	}
	if got, _ := h.install("--dir", dir); got["dir"].Action != skillUpToDate {
		t.Errorf("again %+v", got["dir"])
	}
	h.run("skill", "install", "--dir", dir, "--agent", "claude").failed(t, agentapi.ExitUsage, agentapi.ErrUsage)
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
	r := h.run("skill", "install", "--agent", "all")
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
	r = h.run("skill", "install", "--agent", "all")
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

func TestSkillShow(t *testing.T) {
	h := newHarness(t)
	var out skillShown
	h.run("skill", "show").data(t, &out)
	if out.Name != "framy" || out.Version != harnessVersion || out.Content != string(skillpkg.Render(harnessVersion)) {
		t.Errorf("show %q %q", out.Name, out.Version)
	}
	h.term = true
	if r := h.run("skill", "show"); r.stdout != out.Content {
		t.Errorf("text is not the skill itself:\n%s", r.stdout)
	}
	h.term = false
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
	if strings.Join(names, " ") != "--agent --dir --force --json" {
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

	c := skillCheck()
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
	if c.Result != checkWarn || !strings.Contains(c.Detail, "newer than this binary's") {
		t.Errorf("newer: %+v", c)
	}

	// framy skill install repairs the older one, and doctor agrees.
	writeFile(t, h.skillDir(".codex", "skills", "framy", "SKILL.md"), stamped("0.1.0-alpha.3"))
	h.install()
	if c = skillCheck(); c.Result != checkOK {
		t.Errorf("after install: %+v", c)
	}
}
