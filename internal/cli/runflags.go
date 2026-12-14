// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/filemeta"
	"github.com/asterfield-dev/framy/internal/cli/shellarg"
)

// The grammar of a run's flags (docs/agents.md, Fields and Commands), one
// for framy quote now and for framy image and framy video (#72):
//
//	framy <command> "<prompt>" --model <id> [--<field> <value>]...
//	    [--field <name>=<value>]... [--ref <file>]... [--start <file>]
//	    [--end <file>] [--source <file>] [--continue <run>[-<n>]]
//	    [--pay auto|openrouter|openai|gemini|xai|alibaba|elevenlabs|fal] [--prompt-file <path|->]
//
// A command declares the flags in its Setup with addRunFlags, ends its
// Usage with runUsage, and its runner reads them with (*runFlags).prompt
// and (*runFlags).spec, which gives the request in the vocabulary and the
// files of its inputs:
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
// FileMeta (quoteInputs) and uploads nothing; a run reads each with
// readInput, which refuses a type the server refuses, then uploads it and
// sends the file ids. A file id given as @123 goes as it is.
//
// The rules:
//
//   - The prompt is the one argument, or the text of --prompt-file (a path,
//     or - for stdin); both at once is a usage error. A prompt that starts
//     with - goes after --, which ends the flags: framy quote --model m --
//     "-1 degrees". An unknown flag on a command with a prompt says so.
//   - Fields. One flag per field of the vocabulary (the Field* constants of
//     agentapi), named as the field with - for _: --aspect, --input-detail;
//     and --field <name>=<value> for any field of the vocabulary, one the
//     CLI has no flag for included, given once per field. A field given
//     twice, by its flag or by --field, is a usage error naming it.
//   - Each value is read as text and converted by the field's type in GET
//     fields (convertField): an integer or a range to a number, a boolean
//     to true or false, an enum to the vocabulary's own value when it lists
//     its values (a number stays a number), else to a number when the
//     field counts a unit (duration's seconds) and the text is one, else to
//     the text: --duration 8 is 8, --duration auto is "auto". Text that is
//     not of the type is a usage error naming the field and what it takes;
//     whether the model takes the value is the server's to say (bad_value).
//   - Only fields given are sent: a field left alone gets the composer's
//     default, never a value the CLI made up.
//   - A field that is true or false (sound, search, image_search, fast,
//     speaker_boost, remove_noise, and the boolean
//     settings of fal.ai's models such as hdr and auto_fix) has
//     three states: not given, --sound for true, --sound=false for false.
//     "--sound false" is a usage error that says to write --sound=false
//     (Main checks it for every flag that is true or false).
//   - Roles take a local path, a result of a run as its file is named
//     (812-1), or @<file id>; --ref may be given again and
//     again, --start, --end and --source once. A local file whose name
//     starts with @ is ./@name. A path that is not a file is a usage error
//     before anything is sent.
//   - --clone, of framy speech and framy quote, is a sound in the role ref:
//     a recording of the voice to speak with.
//   - --continue takes a run (812) or one result of it (812-2).
//   - --pay is one source; without it, framy config's pay (auto).

// runUsage ends the Usage of a command with a run's flags.
const runUsage = ` [--<field> <value>]... [--field <name>=<value>]... [--ref <file>]... [--start <file>] [--end <file>]` +
	` [--source <file>] [--continue <run>[-<n>]] [--pay <source>] [--prompt-file <path|->]` +
	` (a prompt that starts with - goes after --: --model <id> -- "-1 degrees")`

// maxPromptBytes bounds --prompt-file: a prompt is at most 32,000
// characters, which UTF-8 writes in at most four bytes each.
const maxPromptBytes = 4 * 32000

// boolFields are the fields that are true or false, whose flag stands alone
// for true. The flag package needs to know before it parses; GET fields
// says the type all the same.
var boolFields = []string{
	agentapi.FieldSound, agentapi.FieldSearch, agentapi.FieldImageSearch, agentapi.FieldFast,
	agentapi.FieldSpeakerBoost, agentapi.FieldRemoveNoise,
	agentapi.FieldHDR, agentapi.FieldEnableThinking, agentapi.FieldAutoFix,
	agentapi.FieldKeepAudio,
	agentapi.FieldMultiClip, agentapi.FieldPreserveAlpha,
	agentapi.FieldFaceEnhancement, agentapi.FieldKeepOutfit,
}

// runFieldNames are the fields a run has a flag for, in the order of the
// vocabulary.
var runFieldNames = []string{
	agentapi.FieldAspect, agentapi.FieldRes, agentapi.FieldDuration, agentapi.FieldEffort,
	agentapi.FieldPlanning, agentapi.FieldInputDetail, agentapi.FieldCount, agentapi.FieldFormat,
	agentapi.FieldCompression, agentapi.FieldBackground, agentapi.FieldGIFFrames, agentapi.FieldGIFFrameMS,
	agentapi.FieldSound, agentapi.FieldSeed, agentapi.FieldAvoid, agentapi.FieldSearch,
	agentapi.FieldImageSearch, agentapi.FieldUpscale, agentapi.FieldCreativity, agentapi.FieldFast,
	agentapi.FieldVoice, agentapi.FieldSecondVoice, agentapi.FieldLanguage, agentapi.FieldSpeed,
	agentapi.FieldDirection,
	agentapi.FieldStability, agentapi.FieldSimilarity, agentapi.FieldStyle, agentapi.FieldSpeakerBoost,
	agentapi.FieldTextNorm, agentapi.FieldAudioFilter, agentapi.FieldAudioSpace, agentapi.FieldAudioBG,
	agentapi.FieldAudioDistance, agentapi.FieldAudioReverb, agentapi.FieldAudioPan, agentapi.FieldRemoveNoise,
	agentapi.FieldVoiceMode, agentapi.FieldAccent, agentapi.FieldAccentStrength, agentapi.FieldMelodyStrength,
	agentapi.FieldCadenceStrength,
	agentapi.FieldSourceLanguage, agentapi.FieldCloneStrength, agentapi.FieldKeyterms,
	agentapi.FieldVisualGuidance, agentapi.FieldAudioGuidance,
	agentapi.FieldHDR, agentapi.FieldFPS, agentapi.FieldCameraMotion, agentapi.FieldEnableThinking,
	agentapi.FieldAutoFix, agentapi.FieldCodec, agentapi.FieldBitrateMode,
	agentapi.FieldKeepAudio, agentapi.FieldEditPrecision, agentapi.FieldEffectStrength, agentapi.FieldSystemPrompt,
	agentapi.FieldArtStyle, agentapi.FieldMultiClip,
	agentapi.FieldExtendOutput, agentapi.FieldSteps, agentapi.FieldImageCreativity,
	agentapi.FieldShapeStacking, agentapi.FieldPreserveAlpha, agentapi.FieldInputSharpness, agentapi.FieldMaxLayers,
	agentapi.FieldMapKind, agentapi.FieldKeepOutfit, agentapi.FieldEnhanceModel, agentapi.FieldFaceEnhancement, agentapi.FieldSubjectDetection,
	agentapi.FieldPitch, agentapi.FieldVolume, agentapi.FieldExpressiveness,
}

// runRoles are the roles of the inputs, in the order of the vocabulary.
var runRoles = []string{agentapi.RoleRef, agentapi.RoleStart, agentapi.RoleEnd, agentapi.RoleSource}

// payers are the values of --pay.
var payers = []string{
	agentapi.PayAuto, agentapi.PayOpenRouter, agentapi.PayOpenAI,
	agentapi.PayGemini, agentapi.PayXAI, agentapi.PayAlibaba, agentapi.PayElevenLabs, agentapi.PayFal,
}

// runFlags are a run's flags as parsed.
type runFlags struct {
	fs         *flag.FlagSet
	model      onceFlag
	pay        onceFlag
	cont       onceFlag
	promptFile onceFlag
	// fields are the field flags and --field in the order given.
	fields []givenField
	// files are the role flags in the order given.
	files []inputFile
}

// givenField is one field as the command line gave it.
type givenField struct {
	name string
	text string
	// via is how it was given: --aspect, or --field aspect=16:9.
	via string
}

// inputFile is one input as the command line gave it: a local file, or a
// file id of the person's.
type inputFile struct {
	Role string
	// Path is a local file, "" for a file id.
	Path string
	// File is the file id of @123, 0 for a path.
	File int64
	// Run and Result are a result named as the files are, 812-1, until
	// resultInputs finds its file id.
	Run    int64
	Result int
	// Clone: it came as --clone, a recording of a voice, which goes in the
	// role ref.
	Clone bool
}

// flag is the flag the input came by.
func (in inputFile) flag() string {
	if in.Clone {
		return "--" + cloneName
	}
	return "--" + flagName(in.Role)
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
		f := &fieldFlag{name: name, r: r, boolean: slices.Contains(boolFields, name)}
		usage := "the `value` of the field " + name + "; framy fields says what it means, framy model which values a model takes"
		if f.boolean {
			usage = "the field " + name + ", true alone or --" + flagName(name) + "=false; framy fields says what it means"
		}
		fs.Var(f, flagName(name), usage)
	}
	fs.Var(&anyField{r: r}, "field", "any field of framy fields as `name=value`, one the CLI has no flag for included; give it again for more")
	for _, role := range runRoles {
		usage := "a `file` in the role " + role + ": a local path, a result of a run as <run>-<n> (812-1), or @<file id> (./@name for a file named with @)"
		if role == agentapi.RoleRef {
			usage += "; give it again for more"
		}
		fs.Var(&roleFlag{role: role, r: r, many: role == agentapi.RoleRef}, flagName(role), usage)
	}
	fs.Var(&r.cont, "continue", "go on from a video of yours: a `run` (812), or one result of it (812-2)")
	fs.Var(&r.pay, "pay", "who pays, a `source`: auto, openrouter, openai, gemini, xai, alibaba, elevenlabs or fal (default: framy config's pay, auto)")
	fs.Var(&r.promptFile, "prompt-file", "read the prompt from a file, or from stdin with -, instead of the argument (`path`)")
	return r
}

// cloneName is the flag of a recording of a voice a voice run clones.
const cloneName = "clone"

// addCloneFlag declares --clone: a sound in the role ref, which a voice
// model speaks with. framy speech and framy quote take it.
func addCloneFlag(fs *flag.FlagSet, r *runFlags) {
	fs.Var(&cloneFlag{r: r}, cloneName, "a `file` with a recording of the voice to clone: a local sound, a result as <run>-<n>, or @<file id>; give it again where the model takes more. A run needs --voice-consent")
}

// cloneFlag adds to the same list as the roles, so the recordings keep the
// order they were given in, which a text names them by (@Audio1).
type cloneFlag struct{ r *runFlags }

func (f *cloneFlag) String() string { return "" }

func (f *cloneFlag) Set(s string) error {
	in, err := parseInputArg(agentapi.RoleRef, s)
	if err != nil {
		return err
	}
	in.Clone = true
	f.r.files = append(f.r.files, in)
	return nil
}

// flagName is the flag of a field or a role: input_detail is input-detail.
func flagName(name string) string { return strings.ReplaceAll(name, "_", "-") }

// fieldFlag is a field's own flag: --aspect 16:9.
type fieldFlag struct {
	name    string
	r       *runFlags
	boolean bool
	last    string
}

func (f *fieldFlag) String() string { return f.last }

func (f *fieldFlag) Set(s string) error {
	f.last = s
	f.r.fields = append(f.r.fields, givenField{name: f.name, text: s, via: "--" + flagName(f.name)})
	return nil
}

// IsBoolFlag lets a field that is true or false stand alone: the flag
// package then calls Set("true").
func (f *fieldFlag) IsBoolFlag() bool { return f.boolean }

// anyField is --field name=value.
type anyField struct{ r *runFlags }

func (f *anyField) String() string { return "" }

func (f *anyField) Set(s string) error {
	name, value, ok := strings.Cut(s, "=")
	name = strings.ReplaceAll(strings.TrimSpace(name), "-", "_")
	if !ok || name == "" {
		return errors.New("it takes name=value, such as --field aspect=16:9")
	}
	f.r.fields = append(f.r.fields, givenField{name: name, text: value, via: "--field " + s})
	return nil
}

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

// resultRef is a result as its file is named: <run>-<n>.
var resultRef = regexp.MustCompile(`^([1-9][0-9]{0,17})-([1-9][0-9]{0,3})$`)

// parseInputArg reads a role's value: @123 is a file id, 812-1 the first
// result of run 812, unless a local file is named so, and anything else a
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
	if m := resultRef.FindStringSubmatch(s); m != nil {
		if _, err := os.Stat(s); err != nil {
			run, _ := strconv.ParseInt(m[1], 10, 64)
			n, _ := strconv.Atoi(m[2])
			return inputFile{Role: role, Run: run, Result: n}, nil
		}
	}
	return inputFile{Role: role, Path: s}, nil
}

// resultInputs gives each input named as a result (812-1) its file id, by
// asking for its run, each run once.
func (x *Exec) resultInputs(ctx context.Context, files []inputFile) ([]inputFile, error) {
	out := slices.Clone(files)
	for i, in := range out {
		if in.Run == 0 || in.File != 0 {
			continue
		}
		c, err := x.SignedIn()
		if err != nil {
			return nil, err
		}
		f, err := x.resultFile(ctx, c, in.Run, in.Result)
		if err != nil {
			fl := x.failure(err)
			fl.Message = fmt.Sprintf("%s %d-%d: %s", in.flag(), in.Run, in.Result, fl.Message)
			fl.Field = in.Role
			return nil, fl
		}
		out[i].File = f.ID
	}
	return out, nil
}

// resultFile is the nth result of a run of the person's.
func (x *Exec) resultFile(ctx context.Context, c *client.Client, run int64, n int) (agentapi.File, error) {
	r, ok := x.asked[run]
	if !ok {
		err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: runPath(run, ""), Auth: client.Bearer}, &r)
		if client.IsCode(err, agentapi.ErrNotFound) {
			return agentapi.File{}, fail(agentapi.ErrNotFound, "no run of yours has the id %d", run).hint("framy jobs")
		}
		if err != nil {
			return agentapi.File{}, err
		}
		if x.asked == nil {
			x.asked = map[int64]agentapi.Run{}
		}
		x.asked[run] = r
	}
	// Numbered as the downloads number them.
	for i, f := range r.Results {
		if resultNumber(i, f) == n {
			return f, nil
		}
	}
	id := strconv.FormatInt(run, 10)
	if !ended(r) {
		return agentapi.File{}, usageError("run %d is %s and has no result %d yet", run, r.Status, n).hint("framy wait " + id)
	}
	return agentapi.File{}, usageError("run %d has no result %d; it has %s", run, n, plural(len(r.Results), "result")).hint("framy get " + id)
}

// prompt is the prompt: the command's one argument, or the text of
// --prompt-file; empty when there is none. A prompt given both ways, or
// split over several arguments, is a usage error that says why.
func (r *runFlags) prompt(x *Exec) (string, error) {
	if len(x.Args) > 1 {
		return "", usageError("the prompt is one argument, and %d were given (%s); put the prompt in quotes, or use --prompt-file", len(x.Args), shellarg.Join(x.Env.GOOS, x.Args))
	}
	if r.promptFile.set {
		if len(x.Args) == 1 {
			f := usageError("the prompt is given twice, as an argument and with --prompt-file; give one")
			f.Field = "prompt"
			return "", f
		}
		return r.readPromptFile(x)
	}
	if len(x.Args) == 0 {
		return "", nil
	}
	if x.Args[0] == "-" {
		f := usageError("the prompt is \"-\"; to read the prompt from stdin, give --prompt-file -")
		f.Field = "prompt"
		return "", f
	}
	return x.Args[0], nil
}

// readPromptFile is the text of --prompt-file, without the line breaks at
// its end: stdin for -, else anything that is not a folder, a pipe as
// <(...) or /dev/stdin gives it included. A terminal is refused, since
// reading it would wait for a person to type; /dev/null is not one, and
// gives an empty prompt. At most maxPromptBytes are read.
func (r *runFlags) readPromptFile(x *Exec) (string, error) {
	path := r.promptFile.text
	bad := func(format string, a ...any) (string, error) {
		f := usageError("--prompt-file "+format, a...)
		f.Field = "prompt"
		return "", f
	}
	var src io.Reader
	if path == "-" {
		if f, ok := x.Env.Stdin.(*os.File); ok && isTerminal(f) {
			return bad("- reads the prompt from stdin, and stdin is a terminal here; pipe the prompt in, or give a file")
		}
		src = x.Env.Stdin
	} else {
		f, err := os.Open(path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return bad("%s: there is no such file", path)
			}
			return bad("%s: %v", path, err)
		}
		defer f.Close()
		info, err := f.Stat()
		switch {
		case err != nil:
			return bad("%s: %v", path, err)
		case info.IsDir():
			return bad("%s is a folder; give a file", path)
		case isTerminal(f):
			return bad("%s is a terminal; pipe the prompt in with --prompt-file -, or give a file", path)
		}
		src = f
	}
	b, err := io.ReadAll(io.LimitReader(src, maxPromptBytes+1))
	switch {
	case err != nil:
		return bad("%s: %v", path, err)
	case len(b) > maxPromptBytes:
		return bad("%s is over %d bytes; a prompt is at most 32000 characters", path, maxPromptBytes)
	case !utf8.Valid(b):
		return bad("%s is not UTF-8 text", path)
	}
	text := strings.TrimRight(string(b), "\r\n")
	if strings.TrimSpace(text) == "" {
		return bad("%s is empty", path)
	}
	if path == "-" {
		x.stdinPrompt = &text
	}
	return text, nil
}

// replayArgs are a command's arguments as a hint gives them back. A prompt
// read from stdin (--prompt-file -) goes inline after --, since stdin is
// spent when the hint runs; the flag goes, in any of its spellings. A
// prompt file stays --prompt-file <path>, which can be read again. A
// command reads its prompt before anything that can fail with the same
// command as its hint.
func replayArgs(args []string, stdinPrompt *string) []string {
	if stdinPrompt == nil {
		return args
	}
	out := make([]string, 0, len(args)+2)
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			// After it there is only a prompt, which --prompt-file rules
			// out.
			break
		}
		name, _, inline := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-"), "=")
		if strings.HasPrefix(a, "-") && name == "prompt-file" {
			if !inline {
				i++
			}
			continue
		}
		out = append(out, a)
	}
	return append(out, "--", *stdinPrompt)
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

	if len(r.fields) > 0 {
		first := map[string]string{}
		for _, g := range r.fields {
			if prev, ok := first[g.name]; ok {
				f := usageError("the field %s is given twice, as %s and as %s; give it once", g.name, prev, g.via)
				f.Field = g.name
				return runSpec{}, f
			}
			first[g.name] = g.via
		}
		vocab, err := x.vocabulary(ctx)
		if err != nil {
			return runSpec{}, err
		}
		req.Fields = map[string]any{}
		for _, g := range r.fields {
			def, ok := findField(vocab, g.name)
			if !ok {
				f := usageError("the server has no field %s, so %s cannot be sent; framy fields lists the fields it has", g.name, g.via).hint("framy fields")
				f.Field = g.name
				return runSpec{}, f
			}
			v, err := convertField(def, g.text)
			if err != nil {
				return runSpec{}, err
			}
			req.Fields[g.name] = v
		}
	}

	if r.cont.set {
		c, err := parseContinue(r.cont.text)
		if err != nil {
			return runSpec{}, err
		}
		req.Continue = c
	}

	given, err := x.resultInputs(ctx, r.files)
	if err != nil {
		return runSpec{}, err
	}
	for _, in := range given {
		if in.Path == "" {
			continue
		}
		info, err := os.Stat(in.Path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return runSpec{}, usageError("%s %s: there is no such file", in.flag(), in.Path)
		case err != nil:
			return runSpec{}, usageError("%s %s: %v", in.flag(), in.Path, err)
		case !info.Mode().IsRegular():
			return runSpec{}, usageError("%s %s: not a file", in.flag(), in.Path)
		}
		if !in.Clone {
			continue
		}
		m, err := readInput(in)
		if err != nil {
			return runSpec{}, err
		}
		if !strings.HasPrefix(m.ContentType, "audio/") {
			f := usageError("--%s %s is %s; a voice is cloned from a recording, a sound", cloneName, in.Path, m.ContentType)
			f.Field = cloneName
			return runSpec{}, f
		}
	}
	return runSpec{Request: req, Files: given}, nil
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
	return parsePay(r.pay.text)
}

// parsePay reads --pay: one source. --pay free named the free allowance
// framy had until 10 December 2026, and is free_gone.
func parsePay(text string) (string, error) {
	if strings.EqualFold(strings.TrimSpace(text), agentapi.PayFreeGone) {
		f := fail(agentapi.ErrFreeGone, "framy has no free allowance any more: every run goes on your own key; pay with auto or a provider").hint("framy status")
		f.Field = "pay"
		return "", f
	}
	for _, p := range payers {
		if strings.EqualFold(strings.TrimSpace(text), p) {
			return p, nil
		}
	}
	f := usageError("--pay is %s, not %q", orList(payers), text).hint("framy status")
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
		num, numErr := strconv.ParseFloat(t, 64)
		isNum := numErr == nil && !math.IsInf(num, 0) && !math.IsNaN(num)
		if len(def.Values) > 0 {
			// The vocabulary's own value, a number as a number: 8 and 8.0
			// are the 8 it lists.
			for _, v := range def.Values {
				if f, ok := v.(float64); ok && isNum && f == num {
					return v, nil
				}
				if strings.EqualFold(valueText(v), t) {
					return v, nil
				}
			}
			f := bad(joinValues(def.Values, ", ") + " (a model takes some of them)")
			f.Allowed = def.Values
			return nil, f
		}
		// An open enum that counts a unit (duration in seconds) takes
		// numbers, and words such as auto as text.
		if def.Unit != "" && isNum {
			if num == math.Trunc(num) && math.Abs(num) < 1<<53 {
				return int64(num), nil
			}
			return num, nil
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
		m, err := readInput(in)
		if err != nil {
			return nil, err
		}
		out = append(out, agentapi.Input{Role: in.Role, Meta: &m})
	}
	return out, nil
}

// readInput reads what a local input is. A file that is not a picture, a
// clip or a sound is refused here, as the server refuses it (bad_request),
// before anything is sent or uploaded.
func readInput(in inputFile) (agentapi.FileMeta, error) {
	m, err := filemeta.Read(in.Path)
	if err != nil {
		return m, usageError("%s %s: %v", in.flag(), in.Path, err)
	}
	if !strings.HasPrefix(m.ContentType, "image/") && !strings.HasPrefix(m.ContentType, "video/") && !strings.HasPrefix(m.ContentType, "audio/") {
		f := fail(agentapi.ErrBadRequest, "%s %s is %s, which framy does not take: a file is a picture (image/...), a clip (video/...) or a sound (audio/...)", in.flag(), in.Path, m.ContentType).hint("framy fields")
		f.Field = in.Role
		return m, f
	}
	return m, nil
}
