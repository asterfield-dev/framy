// SPDX-License-Identifier: Apache-2.0
package framy

import (
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// frontmatter and body of the rendered skill.
func parts(t *testing.T) (front, body string) {
	t.Helper()
	text := string(Render("0.1.0-alpha.12"))
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		t.Fatal("SKILL.md does not start with ---")
	}
	front, body, ok = strings.Cut(rest, "\n---\n")
	if !ok {
		t.Fatal("the frontmatter is not closed")
	}
	return front, body
}

// TestFrontmatter keeps to what Claude Code, Codex and the Agent Skills
// format read (code.claude.com/docs/en/skills, developers.openai.com/codex/
// skills, agentskills.io/specification): a name that is the folder's, a
// description of at most 1024 characters that says when to use the skill
// and has no angle brackets (Claude Code shows them escaped), and the
// stamp in metadata, a map the format keeps for the author.
func TestFrontmatter(t *testing.T) {
	front, _ := parts(t)
	fields := map[string]string{}
	for _, line := range strings.Split(front, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && !strings.HasPrefix(line, " ") {
			fields[k] = strings.TrimSpace(v)
		}
	}
	if fields["name"] != Name || Name != "framy" {
		t.Errorf("name %q", fields["name"])
	}
	d := fields["description"]
	if len(d) == 0 || len(d) > 1024 {
		t.Errorf("description is %d characters; the format takes 1 to 1024", len(d))
	}
	if strings.ContainsAny(d, "<>") {
		t.Errorf("description has angle brackets: %q", d)
	}
	for _, trigger := range []string{"image", "video", "edit", "generate"} {
		if !strings.Contains(strings.ToLower(d), trigger) {
			t.Errorf("description lacks %q, so an agent may not pick the skill for it", trigger)
		}
	}
	if _, ok := fields["metadata"]; !ok {
		t.Error("no metadata map for the stamp")
	}
	for k := range fields {
		switch k {
		case "name", "description", "metadata":
		default:
			t.Errorf("frontmatter key %q: only the fields every agent reads (name, description, metadata) belong here", k)
		}
	}
	if strings.Count(string(source), placeholder) != 1 {
		t.Errorf("the source must have %s exactly once", placeholder)
	}
}

// TestShortAndPlain: an agent reads the whole file each time it uses
// framy, so every line costs, and no text a person or an agent reads has a
// dash for a pause (AGENTS.md).
func TestShortAndPlain(t *testing.T) {
	text := string(Render("0.1.0-alpha.12"))
	if n := strings.Count(text, "\n"); n > 150 {
		t.Errorf("SKILL.md is %d lines; move what is rarely needed out, or cut", n)
	}
	for _, dash := range []string{"—", "–", "―"} {
		if strings.Contains(text, dash) {
			t.Errorf("SKILL.md has the dash %q", dash)
		}
	}
	if strings.Contains(text, "\r") {
		t.Error("Render left a carriage return")
	}
	if strings.Contains(text, placeholder) {
		t.Error("Render left the placeholder")
	}
}

func TestRenderAndStamp(t *testing.T) {
	for _, v := range []string{"0.1.0-alpha.12", "1.2.3", "0.2.0-rc.1+build.5", "dev"} {
		got, ok := Stamp(Render(v))
		if !ok || got != v {
			t.Errorf("Render(%q) is stamped %q (%v)", v, got, ok)
		}
	}
	// A version that would break the YAML is a development build's.
	for _, v := range []string{"", "1\"\n---", "a b", "1.0\r\nx"} {
		if got, ok := Stamp(Render(v)); !ok || got != "dev" {
			t.Errorf("Render(%q) is stamped %q (%v), want dev", v, got, ok)
		}
	}
}

func TestStamp(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
		ok               bool
	}{
		{"quoted", "---\nname: framy\nmetadata:\n  framy-version: \"0.1.0\"\n---\nbody", "0.1.0", true},
		{"single quotes", "---\nmetadata:\n  framy-version: '0.1.0'\n---\n", "0.1.0", true},
		{"no quotes", "---\nmetadata:\n  framy-version: 0.1.0\n---\n", "0.1.0", true},
		{"tab", "---\nmetadata:\n\tframy-version: 0.1.0\n---\n", "0.1.0", true},
		{"windows line ends", "---\r\nname: framy\r\nmetadata:\r\n  framy-version: \"0.1.0\"\r\n---\r\nbody\r\n", "0.1.0", true},
		{"foreign", "---\nname: framy\ndescription: mine\n---\nbody", "", false},
		{"no frontmatter", "framy-version: 0.1.0\n", "", false},
		{"in the body", "---\nname: framy\n---\n  framy-version: \"0.1.0\"\n", "", false},
		{"not under metadata", "---\nframy-version: 0.1.0\n---\n", "", false},
		{"empty", "---\nmetadata:\n  framy-version: \"\"\n---\n", "", false},
		{"nothing", "", "", false},
	} {
		got, ok := Stamp([]byte(tc.text))
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: %q %v, want %q %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

// contract is docs/agents.md and the wire package's source: what the skill
// may name.
type contract struct {
	doc, api string
	// commands are the first words after "framy" in the command table.
	commands map[string]bool
	flags    map[string]bool
	words    map[string]bool
}

func loadContract(t *testing.T) contract {
	t.Helper()
	c := contract{
		doc:      read(t, "../../docs/agents.md"),
		api:      read(t, "../../internal/agentapi/agentapi.go"),
		commands: map[string]bool{},
		flags:    map[string]bool{},
		words:    map[string]bool{},
	}
	// The Commands table: | `framy login`, `logout` | What |
	_, table, ok := strings.Cut(c.doc, "\n## Commands\n")
	if !ok {
		t.Fatal("docs/agents.md has no Commands section")
	}
	table, _, _ = strings.Cut(table, "\n## ")
	span := regexp.MustCompile("`([^`]+)`")
	for _, row := range strings.Split(table, "\n") {
		if !strings.HasPrefix(row, "| `") {
			continue
		}
		first, _, _ := strings.Cut(strings.TrimPrefix(row, "|"), "|")
		for _, m := range span.FindAllStringSubmatch(first, -1) {
			name := strings.TrimPrefix(m[1], "framy ")
			if w := strings.Fields(name); len(w) > 0 {
				c.commands[w[0]] = true
			}
		}
	}
	if len(c.commands) < 20 {
		t.Fatalf("read %d commands from the table: %v", len(c.commands), c.commands)
	}
	// The flags are those of the contract: written in the document, or a
	// field or a role of the vocabulary.
	flag := regexp.MustCompile(`--[a-z][a-z0-9-]*`)
	for _, f := range flag.FindAllString(c.doc, -1) {
		c.flags[f] = true
	}
	for _, n := range []string{
		agentapi.FieldAspect, agentapi.FieldRes, agentapi.FieldDuration, agentapi.FieldEffort, agentapi.FieldPlanning,
		agentapi.FieldInputDetail, agentapi.FieldCount, agentapi.FieldFormat, agentapi.FieldCompression,
		agentapi.FieldBackground, agentapi.FieldGIFFrames, agentapi.FieldGIFFrameMS, agentapi.FieldSound,
		agentapi.FieldSeed, agentapi.FieldAvoid, agentapi.FieldSearch, agentapi.FieldImageSearch,
		agentapi.FieldUpscale, agentapi.FieldCreativity, agentapi.FieldFast,
		agentapi.RoleRef, agentapi.RoleStart, agentapi.RoleEnd, agentapi.RoleSource,
	} {
		c.flags["--"+strings.ReplaceAll(n, "_", "-")] = true
	}
	// Every word of the document and of the wire package: a name in the
	// skill that is in neither is invented.
	word := regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
	for _, w := range word.FindAllString(c.doc+"\n"+c.api, -1) {
		c.words[w] = true
	}
	return c
}

// problems are what is wrong with a text of the skill against the
// contract, one line each: a command that is not in the table, a flag that
// is not the contract's, a word in code marks that is in neither the
// document nor the wire types, a code in a row of the exit table with
// another exit code, a code in a sentence that says another exit, and an
// exit code without a row.
func problems(t *testing.T, c contract, body string) []string {
	t.Helper()
	var out []string
	add := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }

	span := regexp.MustCompile("`([^`\n]+)`")
	flag := regexp.MustCompile(`--[a-z][a-z0-9-]*`)
	snake := regexp.MustCompile(`^[a-z]+(_[a-z]+)+$`)
	for _, m := range span.FindAllStringSubmatch(body, -1) {
		s := m[1]
		if strings.HasPrefix(s, "framy ") {
			name := strings.Fields(s)[1]
			if !strings.HasPrefix(name, "-") && !strings.HasPrefix(name, "<") && !c.commands[name] {
				add("`%s`: framy has no command %q in the table of docs/agents.md", s, name)
			}
		}
		for _, f := range flag.FindAllString(s, -1) {
			if !c.flags[f] {
				add("`%s`: %s is not a flag of the contract", s, f)
			}
		}
		if snake.MatchString(s) && !c.words[s] {
			add("`%s` is in neither docs/agents.md nor internal/agentapi", s)
		}
		if jsonPath.MatchString(s) {
			if p := badPath(s); p != "" {
				add("`%s`: %s", s, p)
			}
		}
	}
	for _, f := range flag.FindAllString(body, -1) {
		if !c.flags[f] {
			add("%s is not a flag of the contract", f)
		}
	}

	// The table: a code in a row has the row's exit code, one-word codes
	// (busy, timeout, moderation) included.
	rows := map[int]string{}
	row := regexp.MustCompile(`^\| (\d) \|`)
	for _, line := range strings.Split(body, "\n") {
		if m := row.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[1])
			rows[n] = line
		}
	}
	for n := agentapi.ExitOK; n <= agentapi.ExitInspect; n++ {
		if rows[n] == "" {
			add("no row for exit %d", n)
		}
	}
	word := regexp.MustCompile("`([a-z][a-z_]*)`")
	for n, line := range rows {
		for _, m := range word.FindAllStringSubmatch(line, -1) {
			if agentapi.Known(m[1]) && agentapi.ExitCode(m[1]) != n {
				add("the row of exit %d names %s, whose exit code is %d", n, m[1], agentapi.ExitCode(m[1]))
			}
		}
	}

	// Prose: in a sentence that says "exit N", each code has that exit.
	exitNum := regexp.MustCompile(`(?i)\bexit (\d)\b`)
	for _, sentence := range regexp.MustCompile(`[.;\n|]`).Split(body, -1) {
		if strings.HasPrefix(strings.TrimSpace(sentence), "| ") {
			continue
		}
		nums := map[int]bool{}
		for _, m := range exitNum.FindAllStringSubmatch(sentence, -1) {
			n, _ := strconv.Atoi(m[1])
			nums[n] = true
		}
		if len(nums) == 0 {
			continue
		}
		for _, m := range word.FindAllStringSubmatch(sentence, -1) {
			if agentapi.Known(m[1]) && !nums[agentapi.ExitCode(m[1])] {
				add("%q says exit %v, and %s exits %d", strings.TrimSpace(sentence), keys(nums), m[1], agentapi.ExitCode(m[1]))
			}
		}
	}
	return out
}

// pathRoots are the JSON objects a dotted name in the skill starts from:
// error.card is the card in the error of the envelope, charge.free the
// free flag of a run's charge. data is what --no-wait gives: a run as a
// wait gives each, its id at data.run.id.
var pathRoots = map[string]reflect.Type{
	"error":  reflect.TypeOf(agentapi.CLIError{}),
	"plan":   reflect.TypeOf(agentapi.Plan{}),
	"charge": reflect.TypeOf(agentapi.Charge{}),
	"run":    reflect.TypeOf(agentapi.Run{}),
	"data":   reflect.TypeOf(agentapi.RunResult{}),
}

// extraKeys are the keys of error.extra that the CLI writes.
var extraKeys = []string{
	agentapi.ExtraUserCode, agentapi.ExtraVerificationURI, agentapi.ExtraVerificationURIComplete,
	agentapi.ExtraExpiresAt, agentapi.ExtraBrowser, agentapi.ExtraResumed, agentapi.ExtraRetryAfter,
	agentapi.ExtraChecks, agentapi.ExtraRemoved, agentapi.ExtraPath,
}

// jsonPath is a dotted name such as error.card or charge.free.
var jsonPath = regexp.MustCompile(`^(error|plan|charge|run|data|extra)(\.[a-z_]+)+$`)

// badPath says why a dotted name does not lead to a key of the wire types,
// or "" when it does. A name is read through the json tags of the structs,
// and error.extra and extra take the keys the CLI writes.
func badPath(path string) string {
	parts := strings.Split(path, ".")
	var cur reflect.Type
	i := 1
	if parts[0] == "extra" {
		return badExtra(path, parts[1:])
	}
	cur = pathRoots[parts[0]]
	for ; i < len(parts); i++ {
		for cur.Kind() == reflect.Ptr || cur.Kind() == reflect.Slice {
			cur = cur.Elem()
		}
		if cur == reflect.TypeOf(agentapi.CLIError{}) && parts[i] == "extra" {
			return badExtra(path, parts[i+1:])
		}
		if cur.Kind() != reflect.Struct {
			return fmt.Sprintf("%s: %s is not an object with keys", path, parts[i-1])
		}
		var next reflect.Type
		for f := 0; f < cur.NumField() && next == nil; f++ {
			field := cur.Field(f)
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			switch {
			case name == parts[i]:
				next = field.Type
			case field.Anonymous && name == "":
				// An embedded struct's keys are the outer one's.
				if sub := field.Type; sub.Kind() == reflect.Struct {
					for g := 0; g < sub.NumField(); g++ {
						if n, _, _ := strings.Cut(sub.Field(g).Tag.Get("json"), ","); n == parts[i] {
							next = sub.Field(g).Type
						}
					}
				}
			}
		}
		if next == nil {
			return fmt.Sprintf("%s: %s has no key %q", path, cur.Name(), parts[i])
		}
		cur = next
	}
	return ""
}

func badExtra(path string, rest []string) string {
	if len(rest) != 1 {
		return ""
	}
	for _, k := range extraKeys {
		if k == rest[0] {
			return ""
		}
	}
	return fmt.Sprintf("%s: the CLI writes no extra key %q", path, rest[0])
}

func keys(m map[int]bool) []int {
	var out []int
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestNamesOnlyWhatTheContractHas keeps the skill from drifting from
// docs/agents.md and internal/agentapi (internal/cli's test goes on with
// the commands' own flags and verbs).
func TestNamesOnlyWhatTheContractHas(t *testing.T) {
	c := loadContract(t)
	front, body := parts(t)
	for _, p := range problems(t, c, front+"\n"+body) {
		t.Error(p)
	}
	if n := len(regexp.MustCompile("`[^`\n]+`").FindAllString(body, -1)); n < 40 {
		t.Errorf("found only %d code spans: the check reads nothing", n)
	}
}

// TestTheCheckCatchesDrift runs the check on skills with one thing wrong,
// each of which it must refuse.
func TestTheCheckCatchesDrift(t *testing.T) {
	c := loadContract(t)
	_, body := parts(t)
	for _, tc := range []struct{ name, from, to, want string }{
		{"a command", "`framy status`", "`framy frobnicate`", "no command"},
		{"a flag", "`--can ref`", "`--can-do ref`", "not a flag"},
		{"a code", "`wait_timeout`", "`wait_forever`", "neither docs"},
		{"a one-word code in a row", "| 1 | framy or the provider failed |", "| 1 | `busy`, framy or the provider failed |", "busy"},
		{"a code in the wrong row", "| 7 | `wait_timeout` |", "| 7 | `timeout` |", "timeout"},
		{"a code in prose with another exit", "(exit 4), show", "(exit 5), show", "price_changed"},
		{"a path to a flag that is not there", "`charge.free`", "`charge.freed`", "has no key \"freed\""},
		{"a path to a key of the error that is not there", "`error.runs`", "`error.run`", "has no key \"run\""},
		{"a path to a key that is not there, second", "`error.card`", "`error.cards`", "has no key \"cards\""},
		{"an extra key the CLI does not write", "`extra.retry_after`", "`extra.retry_in`", "extra key"},
		{"a missing row", "| 8 | `inspect_first` |", "| 9 | `inspect_first` |", "no row for exit 8"},
	} {
		text := strings.Replace(body, tc.from, tc.to, 1)
		if text == body {
			t.Fatalf("%s: the skill has no %q to change", tc.name, tc.from)
		}
		got := strings.Join(problems(t, c, text), "\n")
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: not caught (wanted %q):\n%s", tc.name, tc.want, got)
		}
	}
}

// TestNoDollarBeforeADigit: Claude Code replaces $0, $1 and $ARGUMENTS in
// a skill with the arguments it was invoked with, and an escape would show
// as a stray backslash in other agents. So prices are written in words.
func TestNoDollarBeforeADigit(t *testing.T) {
	text := string(Render("0.1.0-alpha.12"))
	if m := regexp.MustCompile(`\$(\d|ARGUMENTS|\{)`).FindString(text); m != "" {
		t.Errorf("SKILL.md has %q, which Claude Code would substitute", m)
	}
	if strings.Contains(text, "\\$") {
		t.Error("SKILL.md escapes a dollar sign")
	}
}

// TestSaysWhatTheContractAsks: each point docs/agents.md, The skill, asks
// the skill to say is there.
func TestSaysWhatTheContractAsks(t *testing.T) {
	_, body := parts(t)
	for _, want := range []string{
		"framy login --json",          // sign in, with the link and the code for the person
		"user_code",                   //
		"resumed",                     //
		"framy status",                // the pipeline, in order
		"framy pick",                  //
		"framy models",                //
		"framy model <id>",            //
		"--dry-run",                   //
		"--no-wait",                   //
		"`data.run.id`",               //
		"framy wait",                  //
		"framy get",                   //
		"sheet",                       //
		"framy again",                 //
		"framy vary",                  //
		"--continue",                  //
		"what it cost and who paid",   // the report
		"charge.label",                //
		"free_left",                   //
		"framy fields",                // the vocabulary is the truth
		"inspect_first",               // the gate
		"error.card",                  //
		"Never loop on a refusal",     // money
		"Never switch `--pay`",        //
		"payer_changed",               //
		"price_changed",               //
		"plan.estimate.shown",         //
		"0.25 USD",                    //
		"`from` or `unknown`",         //
		"Free runs never ask",         //
		"Never reword a prompt",       // moderation
		"moderation",                  //
		"error.frees_at",              // paying
		"no_payer",                    //
		"your shell tool's own limit", // waiting
		"wait_timeout",                //
		"error.runs",                  //
		"extra.retry_after",           // exit 6
		"--json",                      // output
		"FRAMY_OUTPUT=json",           //
		"hint",                        //
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the skill lacks %q", want)
		}
	}
	order := []string{"`framy status`", "`framy pick", "`framy model <id>`", "--dry-run", "--no-wait", "sheet", "`framy again", "cost and who paid"}
	at := 0
	for _, w := range order {
		i := strings.Index(body[at:], w)
		if i < 0 {
			t.Errorf("%q is missing or out of order in the pipeline", w)
			continue
		}
		at += i
	}
}

// TestTheKeysItNamesAreWritten: the keys the skill names under error.extra
// are keys the CLI writes.
func TestTheKeysItNamesAreWritten(t *testing.T) {
	_, body := parts(t)
	for _, k := range []string{agentapi.ExtraVerificationURIComplete, agentapi.ExtraUserCode, agentapi.ExtraResumed, agentapi.ExtraRetryAfter} {
		if badExtra("extra."+k, []string{k}) != "" || !strings.Contains(body, k) {
			t.Errorf("the skill does not name the extra key %s, or the CLI does not write it", k)
		}
	}
}
