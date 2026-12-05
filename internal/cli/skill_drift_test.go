// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"flag"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
	skillpkg "github.com/asterfield-dev/framy/skill/framy"
)

// docs is docs/agents.md: its lines, and the rows of its Commands table.
type docs struct {
	lines []string
	// rows is the text of each command's row in the Commands table, by
	// command name ("login", "skill", "image").
	rows map[string]string
}

func readDocs(t *testing.T) docs {
	t.Helper()
	b, err := os.ReadFile("../../docs/agents.md")
	if err != nil {
		t.Fatal(err)
	}
	d := docs{lines: strings.Split(string(b), "\n"), rows: map[string]string{}}
	in := false
	span := regexp.MustCompile("`([^`]+)`")
	for _, line := range d.lines {
		switch {
		case line == "## Commands":
			in = true
		case strings.HasPrefix(line, "## "):
			in = false
		case in && strings.HasPrefix(line, "| `"):
			first, _, _ := strings.Cut(strings.TrimPrefix(line, "|"), "|")
			for _, m := range span.FindAllStringSubmatch(first, -1) {
				if w := strings.Fields(strings.TrimPrefix(m[1], "framy ")); len(w) > 0 {
					d.rows[w[0]] = line
				}
			}
		}
	}
	if len(d.rows) < 20 {
		t.Fatalf("read %d commands from the table of docs/agents.md", len(d.rows))
	}
	return d
}

var (
	flagRe = regexp.MustCompile(`--[a-z][a-z0-9-]*`)
	spanRe = regexp.MustCompile("`([^`\n]+)`")
)

// vocabularyFlags are the flags of the fields and the roles, which a run
// takes whatever else it does.
func vocabularyFlags() map[string]bool {
	m := map[string]bool{}
	for _, n := range []string{
		agentapi.FieldAspect, agentapi.FieldRes, agentapi.FieldDuration, agentapi.FieldEffort, agentapi.FieldPlanning,
		agentapi.FieldInputDetail, agentapi.FieldCount, agentapi.FieldFormat, agentapi.FieldCompression,
		agentapi.FieldBackground, agentapi.FieldGIFFrames, agentapi.FieldGIFFrameMS, agentapi.FieldSound,
		agentapi.FieldSeed, agentapi.FieldAvoid, agentapi.FieldSearch, agentapi.FieldImageSearch,
		agentapi.FieldUpscale, agentapi.FieldCreativity, agentapi.FieldFast,
		agentapi.RoleRef, agentapi.RoleStart, agentapi.RoleEnd, agentapi.RoleSource,
	} {
		m["--"+strings.ReplaceAll(n, "_", "-")] = true
	}
	return m
}

// commandFlags are the flags a command has: its own FlagSet where the
// command is built, else those the contract gives it: in its row of the
// table, or in a code span of the document that is a command line of
// it, and for the commands
// that make a run, the vocabulary's. --json and --help are every
// command's.
func commandFlags(d docs, name string) (flags map[string]bool, built bool) {
	flags = map[string]bool{"--json": true, "--help": true, "--h": true}
	if c := lookup(name); c != nil {
		fs := flag.NewFlagSet(name, flag.ContinueOnError)
		c.Setup(fs)
		fs.VisitAll(func(f *flag.Flag) { flags["--"+f.Name] = true })
		return flags, true
	}
	add := func(s string) {
		for _, f := range flagRe.FindAllString(s, -1) {
			flags[f] = true
		}
	}
	add(d.rows[name])
	for _, line := range d.lines {
		for _, m := range spanRe.FindAllStringSubmatch(line, -1) {
			if w := strings.Fields(m[1]); len(w) >= 2 && w[0] == "framy" && w[1] == name {
				add(m[1])
			}
		}
	}
	switch name {
	case "image", "video", "quote":
		for f := range vocabularyFlags() {
			flags[f] = true
		}
	}
	return flags, false
}

// skillDrift is what is wrong with the commands, verbs, flags and numbers
// of a text of the skill, against the CLI as built and the contract.
func skillDrift(t *testing.T, d docs, text string) []string {
	t.Helper()
	var out []string
	add := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }

	anyFlag := map[string]bool{}
	for name := range d.rows {
		f, _ := commandFlags(d, name)
		for k := range f {
			anyFlag[k] = true
		}
	}
	for _, m := range spanRe.FindAllStringSubmatch(text, -1) {
		span := m[1]
		w := strings.Fields(span)
		if len(w) >= 2 && w[0] == "framy" && !strings.HasPrefix(w[1], "-") && !strings.HasPrefix(w[1], "<") {
			name := w[1]
			if _, ok := d.rows[name]; !ok && name != "help" {
				add("`%s`: %q is not a command of the table in docs/agents.md", span, name)
				continue
			}
			flags, built := commandFlags(d, name)
			for _, f := range flagRe.FindAllString(span, -1) {
				if !flags[f] {
					add("`%s`: framy %s has no %s (%s)", span, name, f, map[bool]string{true: "its flags", false: "the contract's flags for it"}[built])
				}
			}
			// The verb of a command that has them.
			if c := lookup(name); c != nil && (name == "skill" || name == "config") && len(w) >= 3 && !strings.HasPrefix(w[2], "-") && !strings.HasPrefix(w[2], "<") && !strings.HasPrefix(w[2], "\"") {
				if !strings.Contains(" "+strings.NewReplacer("|", " ", "[", " ", "]", " ").Replace(c.Usage)+" ", " "+w[2]+" ") {
					add("`%s`: framy %s has no %q (usage: %s)", span, name, w[2], c.Usage)
				}
			}
			continue
		}
		// A flag on its own, in code marks: some command has it.
		for _, f := range flagRe.FindAllString(span, -1) {
			if !anyFlag[f] && !vocabularyFlags()[f] {
				add("`%s`: no command has %s", span, f)
			}
		}
	}

	// The numbers it states are the code's.
	for _, tc := range []struct {
		re   string
		want int
		what string
	}{
		{`(\d+) s on the same code`, int(agentTimeout.Seconds()), "the wait of framy login"},
		{`(\d+) s by default`, int(agentTimeout.Seconds()), "the wait of framy wait"},
		{`every (\d+) s,`, int(heartbeat.Seconds()), "the heartbeat"},
	} {
		found := regexp.MustCompile(tc.re).FindAllStringSubmatch(text, -1)
		if len(found) == 0 {
			add("the skill no longer states %s, so it is not checked", tc.what)
		}
		for _, m := range found {
			if n, _ := strconv.Atoi(m[1]); n != tc.want {
				add("the skill says %d s for %s, the code uses %d", n, tc.what, tc.want)
			}
		}
	}
	pay := regexp.MustCompile("`--pay ([a-z|]+)`").FindStringSubmatch(text)
	if pay == nil {
		add("the skill does not list the values of --pay")
	} else if want := strings.Join([]string{agentapi.PayFree, agentapi.PayOpenRouter, agentapi.PayOpenAI, agentapi.PayGemini, agentapi.PayXAI, agentapi.PayAlibaba}, "|"); pay[1] != want {
		add("the skill lists --pay %s, the contract has %s", pay[1], want)
	}
	for _, kind := range []string{"`from`", "`unknown`"} {
		if !strings.Contains(text, kind) || !strings.Contains(" "+agentapi.EstimateFrom+" "+agentapi.EstimateUnknown+" ", " "+strings.Trim(kind, "`")+" ") {
			add("the skill names the estimate kind %s, which is not the contract's", kind)
		}
	}
	return out
}

// TestTheSkillNamesWhatTheCLIHas: every `framy <command> ...` in the skill
// is a command, its verb is one the command has, and its flags are the
// command's own (the FlagSet of one that is built, the contract's for one
// that is not yet).
func TestTheSkillNamesWhatTheCLIHas(t *testing.T) {
	d := readDocs(t)
	text := string(skillpkg.Render(harnessVersion))
	for _, p := range skillDrift(t, d, text) {
		t.Error(p)
	}
	if n := len(spanRe.FindAllString(text, -1)); n < 40 {
		t.Errorf("found only %d code spans: the check reads nothing", n)
	}
}

func TestTheDriftCheckCatchesTheCLIsOwnNames(t *testing.T) {
	d := readDocs(t)
	text := string(skillpkg.Render(harnessVersion))
	for _, tc := range []struct{ name, from, to, want string }{
		{"a flag of another command", "`framy login --json`", "`framy login --dry-run --pay openai`", "framy login has no --dry-run"},
		{"a flag of a command not built", "`framy quote --models a,b,c`", "`framy quote --models a,b,c --no-wait`", "framy quote has no --no-wait"},
		{"a verb", "`framy cancel <run>`", "`framy skill shw`", "framy skill has no \"shw\""},
		{"a command", "`framy cancel <run>`", "`framy cancell <run>`", "not a command"},
		{"a number", "100 s on the same code", "120 s on the same code", "the code uses 100"},
		{"a payer", "`--pay free|openrouter|openai|gemini|xai|alibaba`", "`--pay free|openrouter|openai|gemini|xai|alibaba|paypal`", "paypal"},
	} {
		changed := strings.Replace(text, tc.from, tc.to, 1)
		if changed == text {
			// The skill has no such text: put the line in.
			changed = text + "\n" + tc.to + "\n"
		}
		got := strings.Join(skillDrift(t, d, changed), "\n")
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: not caught (wanted %q):\n%s", tc.name, tc.want, got)
		}
	}
	// framy wait with a flag only a run has.
	got := strings.Join(skillDrift(t, d, text+"\n`framy wait 812 --dry-run`\n"), "\n")
	if !strings.Contains(got, "framy wait has no --dry-run") {
		t.Errorf("a flag of another command not caught:\n%s", got)
	}
}
