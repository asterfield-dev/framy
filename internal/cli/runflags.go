// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/filemeta"
)

// The grammar of a run's flags (docs/agents.md, Fields and Commands), one
// for framy quote now and for framy image and framy video (#72):
//
//	framy <command> "<prompt>" --model <id> [--<field> <value>]...
//	    [--ref <file>]... [--start <file>] [--end <file>] [--source <file>]
//	    [--continue <run>[-<n>]] [--pay auto|free|openrouter|openai|gemini]
//
// A command declares the flags in its Setup with addRunFlags, and its
// runner reads them with (*runFlags).spec, which gives the request in the
// vocabulary and the files of its inputs:
//
//	Setup: func(fs *flag.FlagSet) Runner {
//		rf := addRunFlags(fs)
//		return func(ctx context.Context, x *Exec) (any, error) {
//			prompt, err := rf.prompt(x)
//			...
//			spec, err := rf.spec(ctx, x, agentapi.KindImage, prompt)
//
// spec.Request has the kind, the model, the prompt, the payer, the fields
// and the continuation; its Inputs are empty. spec.Files are the inputs in
// the order the flags were given: a quote reads each local file's
// FileMeta (quoteInputs) and uploads nothing; a run uploads each local
// file and sends the file ids. A file id given as @123 goes as it is.
//
// The rules:
//
//   - Fields. One flag per field of the vocabulary (the Field* constants of
//     agentapi), named as the field with - for _: --aspect, --input-detail.
//     Each is read as text and converted by the field's type in GET fields
//     (convertField): an integer or a range to a number, a boolean to true
//     or false, an enum to the vocabulary's own value when it lists its
//     values, else to a number when the field counts a unit (duration's
//     seconds) and the text is one, else to the text. Text that is not of
//     the type is a usage error naming the field and what it takes; whether
//     the model takes the value is the server's to say (bad_value).
//   - Only fields given are sent (read with fs.Visit): a field left alone
//     gets the composer's default, never a value the CLI made up.
//   - A field that is true or false (sound, search, image_search, fast)
//     stands alone for true and takes =false for false: --sound,
//     --sound=false. "--sound false" is a usage error that says so, since
//     the flag package would read "false" as the prompt.
//   - Roles take a local path or @<file id>; --ref may be given again and
//     again, --start, --end and --source once. A path that is not a file is
//     a usage error before anything is sent.
//   - --continue takes a run (812) or one result of it (812-2).
//   - --pay is one source; without it, framy config's pay (auto).
//   - A field, a role or --continue given twice is a usage error.

// boolFields are the fields that are true or false, whose flag stands alone
// for true. The flag package needs to know before it parses; GET fields
// says the type all the same.
var boolFields = []string{agentapi.FieldSound, agentapi.FieldSearch, agentapi.FieldImageSearch, agentapi.FieldFast}

// runFieldNames are the fields a run has a flag for, in the order of the
// vocabulary.
var runFieldNames = []string{
	agentapi.FieldAspect, agentapi.FieldRes, agentapi.FieldDuration, agentapi.FieldEffort,
	agentapi.FieldPlanning, agentapi.FieldInputDetail, agentapi.FieldCount, agentapi.FieldFormat,
	agentapi.FieldCompression, agentapi.FieldBackground, agentapi.FieldGIFFrames, agentapi.FieldGIFFrameMS,
	agentapi.FieldSound, agentapi.FieldSeed, agentapi.FieldAvoid, agentapi.FieldSearch,
	agentapi.FieldImageSearch, agentapi.FieldUpscale, agentapi.FieldCreativity, agentapi.FieldFast,
}

// runRoles are the roles of the inputs, in the order of the vocabulary.
var runRoles = []string{agentapi.RoleRef, agentapi.RoleStart, agentapi.RoleEnd, agentapi.RoleSource}

// payers are the values of --pay.
var payers = []string{agentapi.PayAuto, agentapi.PayFree, agentapi.PayOpenRouter, agentapi.PayOpenAI, agentapi.PayGemini}

// runFlags are a run's flags as parsed.
type runFlags struct {
	fs    *flag.FlagSet
	model onceFlag
	pay   onceFlag
	cont  onceFlag
	// files are the role flags in the order given.
	files []inputFile
}

// inputFile is one input as the command line gave it: a local file, or a
// file id of the person's.
type inputFile struct {
	Role string
	// Path is a local file, "" for a file id.
	Path string
	// File is the file id of @123, 0 for a path.
	File int64
}

// runSpec is a run as its flags say it: the request in the vocabulary,
// without inputs, and the inputs to read or upload.
type runSpec struct {
	Request agentapi.RunRequest
	Files   []inputFile
}

// addRunFlags declares the grammar's flags on fs.
func addRunFlags(fs *flag.FlagSet) *runFlags {
	r := &runFlags{fs: fs}
	fs.Var(&r.model, "model", "the model, by `id` or short id (framy models lists them)")
	for _, name := range runFieldNames {
		f := &fieldFlag{name: name, boolean: slices.Contains(boolFields, name)}
		usage := "the `value` of the field " + name + "; framy fields says what it means, framy model which values a model takes"
		if f.boolean {
			usage = "the field " + name + ", true alone or --" + flagName(name) + "=false; framy fields says what it means"
		}
		fs.Var(f, flagName(name), usage)
	}
	for _, role := range runRoles {
		usage := "a `file` in the role " + role + ": a local path, or @<file id> for one of yours"
		if role == agentapi.RoleRef {
			usage += "; give it again for more"
		}
		fs.Var(&roleFlag{role: role, r: r, many: role == agentapi.RoleRef}, flagName(role), usage)
	}
	fs.Var(&r.cont, "continue", "go on from a video of yours: a `run` (812), or one result of it (812-2)")
	fs.Var(&r.pay, "pay", "who pays, a `source`: auto, free, openrouter, openai or gemini (default: framy config's pay, auto)")
	return r
}

// flagName is the flag of a field or a role: input_detail is input-detail.
func flagName(name string) string { return strings.ReplaceAll(name, "_", "-") }

// fieldFlag is a field's flag: text until spec converts it.
type fieldFlag struct {
	name    string
	text    string
	set     bool
	boolean bool
}

func (f *fieldFlag) String() string { return f.text }

func (f *fieldFlag) Set(s string) error {
	if f.set {
		return fmt.Errorf("--%s is given twice", flagName(f.name))
	}
	f.text, f.set = s, true
	return nil
}

// IsBoolFlag lets a field that is true or false stand alone: the flag
// package then calls Set("true").
func (f *fieldFlag) IsBoolFlag() bool { return f.boolean }

// onceFlag is a text flag that may be given once.
type onceFlag struct {
	text string
	set  bool
}

func (f *onceFlag) String() string { return f.text }

func (f *onceFlag) Set(s string) error {
	if f.set {
		return errors.New("it is given twice")
	}
	f.text, f.set = s, true
	return nil
}

// roleFlag is a role's flag; every role adds to one list, so the inputs
// keep the order they were given in.
type roleFlag struct {
	role string
	r    *runFlags
	many bool
}

func (f *roleFlag) String() string { return "" }

func (f *roleFlag) Set(s string) error {
	if !f.many {
		for _, in := range f.r.files {
			if in.Role == f.role {
				return fmt.Errorf("--%s is given twice; only --ref takes several files", f.role)
			}
		}
	}
	in, err := parseInputArg(f.role, s)
	if err != nil {
		return err
	}
	f.r.files = append(f.r.files, in)
	return nil
}

// parseInputArg reads a role's value: @123 is a file id, anything else a
// local path. A local file named with a leading @ is ./@name.
func parseInputArg(role, s string) (inputFile, error) {
	if rest, ok := strings.CutPrefix(s, "@"); ok {
		id, err := strconv.ParseInt(rest, 10, 64)
		if err != nil || id <= 0 {
			return inputFile{}, fmt.Errorf("%q is not a file id: an id is @ and a number, such as @123 (a local file named with @ is ./%s)", s, s)
		}
		return inputFile{Role: role, File: id}, nil
	}
	if s == "" {
		return inputFile{}, errors.New("it needs a file: a local path, or @<file id>")
	}
	return inputFile{Role: role, Path: s}, nil
}

// prompt is the prompt, the command's one argument; empty when there is
// none. A stray true or false after a field that stands alone, and a
// prompt split over several arguments, are usage errors that say why.
func (r *runFlags) prompt(x *Exec) (string, error) {
	if name, value, ok := strayBoolValue(x.Env.Args); ok {
		f := usageError("--%s takes its value after =: write --%s=%s, or --%s alone for true", name, name, strings.ToLower(value), name)
		f.Field = strings.ReplaceAll(name, "-", "_")
		return "", f
	}
	switch len(x.Args) {
	case 0:
		return "", nil
	case 1:
		return x.Args[0], nil
	}
	return "", usageError("the prompt is one argument, and %d were given (%s); put the prompt in quotes", len(x.Args), quoteArgs(x.Args))
}

// strayBoolValue finds a field that stands alone followed by true or false
// on the command line: "--sound false", which the flag package reads as
// --sound and an argument "false".
func strayBoolValue(args []string) (name, value string, ok bool) {
	for i, a := range args {
		if a == "--" {
			return "", "", false
		}
		flagText := strings.TrimLeft(a, "-")
		if flagText == a || strings.Contains(flagText, "=") || i+1 >= len(args) {
			continue
		}
		for _, b := range boolFields {
			if flagText != flagName(b) {
				continue
			}
			switch strings.ToLower(args[i+1]) {
			case "true", "false", "yes", "no", "on", "off", "1", "0":
				return flagText, args[i+1], true
			}
		}
	}
	return "", "", false
}

func quoteArgs(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = shellQuote(a)
	}
	return strings.Join(q, " ")
}

// spec reads the flags into a run of kind with prompt: the payer from the
// flag or framy config, the fields given converted by GET fields, the
// continuation, and the inputs, each local path checked to be a file.
func (r *runFlags) spec(ctx context.Context, x *Exec, kind, prompt string) (runSpec, error) {
	req := agentapi.RunRequest{Kind: kind, Model: r.model.text, Prompt: prompt}
	if r.model.set {
		if err := checkModelRef(r.model.text); err != nil {
			return runSpec{}, err
		}
	}

	pay, err := r.payer(x)
	if err != nil {
		return runSpec{}, err
	}
	req.Pay = pay

	var given []*fieldFlag
	r.fs.Visit(func(f *flag.Flag) {
		if ff, ok := f.Value.(*fieldFlag); ok {
			given = append(given, ff)
		}
	})
	if len(given) > 0 {
		vocab, err := x.vocabulary(ctx)
		if err != nil {
			return runSpec{}, err
		}
		req.Fields = map[string]any{}
		for _, ff := range given {
			def, ok := findField(vocab, ff.name)
			if !ok {
				f := usageError("the server has no field %s, so --%s cannot be sent; framy fields lists the fields it has", ff.name, flagName(ff.name)).hint("framy fields")
				f.Field = ff.name
				return runSpec{}, f
			}
			v, err := convertField(def, ff.text)
			if err != nil {
				return runSpec{}, err
			}
			req.Fields[ff.name] = v
		}
	}

	if r.cont.set {
		c, err := parseContinue(r.cont.text)
		if err != nil {
			return runSpec{}, err
		}
		req.Continue = c
	}

	for _, in := range r.files {
		if in.Path == "" {
			continue
		}
		info, err := os.Stat(in.Path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return runSpec{}, usageError("--%s %s: there is no such file", in.Role, in.Path)
		case err != nil:
			return runSpec{}, usageError("--%s %s: %v", in.Role, in.Path, err)
		case !info.Mode().IsRegular():
			return runSpec{}, usageError("--%s %s: not a file", in.Role, in.Path)
		}
	}
	return runSpec{Request: req, Files: slices.Clone(r.files)}, nil
}

// payer is --pay, else framy config's pay.
func (r *runFlags) payer(x *Exec) (string, error) {
	if !r.pay.set {
		s, err := x.Settings()
		if err != nil {
			return "", err
		}
		return s.Pay(), nil
	}
	for _, p := range payers {
		if strings.EqualFold(strings.TrimSpace(r.pay.text), p) {
			return p, nil
		}
	}
	f := usageError("--pay is %s, not %q", orList(payers), r.pay.text).hint("framy status")
	f.Field = "pay"
	for _, p := range payers {
		f.Allowed = append(f.Allowed, p)
	}
	return "", f
}

// parseContinue reads --continue: a run, 812, or a result of it, 812-2.
func parseContinue(s string) (*agentapi.Continue, error) {
	runText, resultText, hasResult := strings.Cut(strings.TrimSpace(s), "-")
	run, err := strconv.ParseInt(runText, 10, 64)
	ok := err == nil && run > 0
	result := 0
	if ok && hasResult {
		result, err = strconv.Atoi(resultText)
		ok = err == nil && result > 0
	}
	if !ok {
		f := usageError("--continue takes a run, such as 812, or one result of it, such as 812-2, not %q", s).hint("framy jobs")
		f.Field = "continue"
		return nil, f
	}
	return &agentapi.Continue{Run: run, Result: result}, nil
}

func findField(v *agentapi.Fields, name string) (agentapi.FieldDef, bool) {
	for _, d := range v.Fields {
		if d.Name == name {
			return d, true
		}
	}
	return agentapi.FieldDef{}, false
}

// convertField turns a flag's text into the field's value by its type in
// GET fields, or a usage error that names the field and what it takes.
func convertField(def agentapi.FieldDef, text string) (any, error) {
	t := strings.TrimSpace(text)
	bad := func(takes string) *Failure {
		f := usageError("--%s takes %s, not %q", flagName(def.Name), takes, text).hint("framy fields")
		f.Field = def.Name
		return f
	}
	inRange := func(v float64, takes string) error {
		if (def.Min != nil && v < *def.Min) || (def.Max != nil && v > *def.Max) {
			f := bad(takes + " from " + rangeText(def.Min, def.Max))
			f.Min, f.Max = def.Min, def.Max
			return f
		}
		return nil
	}
	switch def.Type {
	case "integer":
		v, err := strconv.ParseInt(t, 10, 64)
		if err != nil {
			f := bad("a whole number")
			f.Min, f.Max = def.Min, def.Max
			return nil, f
		}
		if err := inRange(float64(v), "a whole number"); err != nil {
			return nil, err
		}
		return v, nil
	case "range":
		v, err := strconv.ParseFloat(t, 64)
		if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
			f := bad("a number")
			f.Min, f.Max = def.Min, def.Max
			return nil, f
		}
		if err := inRange(v, "a number"); err != nil {
			return nil, err
		}
		return v, nil
	case "boolean":
		switch strings.ToLower(t) {
		case "true", "yes", "on", "1":
			return true, nil
		case "false", "no", "off", "0":
			return false, nil
		}
		f := bad("true or false")
		f.Allowed = []any{true, false}
		return nil, f
	case "text":
		if t == "" {
			return nil, bad("text")
		}
		return text, nil
	case "enum":
		if t == "" {
			return nil, bad("a value")
		}
		if len(def.Values) > 0 {
			for _, v := range def.Values {
				if strings.EqualFold(valueText(v), t) {
					return v, nil
				}
			}
			f := bad(joinValues(def.Values, ", ") + " (a model takes some of them)")
			f.Allowed = def.Values
			return nil, f
		}
		// An open enum that counts a unit (duration in seconds) takes
		// numbers, and words such as auto.
		if def.Unit != "" {
			if v, err := strconv.ParseFloat(t, 64); err == nil && !math.IsInf(v, 0) && !math.IsNaN(v) {
				if v == math.Trunc(v) && math.Abs(v) < 1<<53 {
					return int64(v), nil
				}
				return v, nil
			}
		}
		return t, nil
	}
	// A type this CLI does not know goes as the text, for the server to
	// judge.
	return text, nil
}

// quoteInputs are the inputs of a quote: a file id as it is, a local file
// by what it is (FileMeta), with nothing uploaded.
func (s runSpec) quoteInputs() ([]agentapi.Input, error) {
	out := make([]agentapi.Input, 0, len(s.Files))
	for _, in := range s.Files {
		if in.Path == "" {
			out = append(out, agentapi.Input{Role: in.Role, File: in.File})
			continue
		}
		m, err := filemeta.Read(in.Path)
		if err != nil {
			return nil, usageError("--%s %s: %v", in.Role, in.Path, err)
		}
		out = append(out, agentapi.Input{Role: in.Role, Meta: &m})
	}
	return out, nil
}
