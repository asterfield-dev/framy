// SPDX-License-Identifier: Apache-2.0

// Package cli is the framy command line program, made for AI agents first
// (docs/agents.md): a small dispatcher of subcommands on the standard
// flag package, the output contract, and the commands themselves, one file
// each. It imports internal/agentapi and nothing else of the server.
//
// A command is a *Command in registry (commands.go): its name, one line of purpose, its
// usage and one example for --help, and Setup, which declares its flags and
// returns what runs it. The runner gets an *Exec (the environment, the
// arguments, the client, the files) and returns its data or an error; it
// never writes to stdout itself (see Output).
package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/config"
)

// DefaultURL is the server a CLI talks to unless FRAMY_URL names another.
const DefaultURL = "https://framy.asterfield.dev"

const (
	// commandBudget bounds a command that does not wait: every request,
	// retry and Retry-After in it. It ends well inside the 120 s at which
	// Claude Code's Bash stops a command by default, so the agent always
	// gets the envelope.
	commandBudget = 90 * time.Second
	// Unbounded is the Budget of a command that waits and keeps to its own
	// --timeout (framy login, framy wait).
	Unbounded time.Duration = -1
)

// Build is what the binary was built as, from the ldflags of the release.
type Build struct {
	Version string
	Commit  string
	Date    string
}

// Env is everything the CLI takes from its process, so that a test can give
// its own. Main fills what is left nil or empty from the real process,
// except Paths and Home, which a test must set to stay off the machine's
// own files.
type Env struct {
	// Args are the arguments after the program's name.
	Args []string
	// Stdin is what --prompt-file - reads; nil is empty.
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	Getenv func(string) string
	// Terminal says stdout is a terminal: text for a person, unless an
	// agent runs the command (see outputJSON).
	Terminal bool
	Build    Build
	GOOS     string
	GOARCH   string
	// Home is the person's home folder; Paths, when set, replaces the
	// folders made from it.
	Home  string
	Paths *config.Paths
	// HTTP sends the requests; nil is client.NewHTTPClient().
	HTTP       *http.Client
	Now        func() time.Time
	Sleep      func(context.Context, time.Duration) error
	Hostname   func() (string, error)
	Executable func() (string, error)
	LookPath   func(string) (string, error)
	// OpenURL shows a page in the person's browser.
	OpenURL func(goos, url string) error
	// Heartbeat is how often a command that waits writes a heartbeat
	// line; 0 is every 30 s.
	Heartbeat time.Duration
	// Rand is where framy vary's seeds come from; nil is crypto/rand.
	Rand io.Reader
	// StreamIdle is how long the stream of a wait may be silent before it
	// is opened again; 0 is 70 s.
	StreamIdle time.Duration
}

// OSEnv is the environment of this process.
func OSEnv(b Build) Env {
	home, _ := os.UserHomeDir()
	return Env{
		Args:     os.Args[1:],
		Stdin:    os.Stdin,
		Stdout:   os.Stdout,
		Stderr:   os.Stderr,
		Getenv:   os.Getenv,
		Terminal: isTerminal(os.Stdout),
		Build:    b,
		Home:     home,
	}
}

func (e *Env) fill() {
	if e.Stdin == nil {
		e.Stdin = strings.NewReader("")
	}
	if e.Stdout == nil {
		e.Stdout = io.Discard
	}
	if e.Stderr == nil {
		e.Stderr = io.Discard
	}
	if e.Getenv == nil {
		e.Getenv = func(string) string { return "" }
	}
	if e.GOOS == "" {
		e.GOOS = runtime.GOOS
	}
	if e.GOARCH == "" {
		e.GOARCH = runtime.GOARCH
	}
	if e.Build.Version == "" {
		e.Build.Version = "dev"
	}
	e.Build.Version = strings.TrimPrefix(e.Build.Version, "v")
	if e.Now == nil {
		e.Now = time.Now
	}
	if e.Sleep == nil {
		e.Sleep = client.Sleep
	}
	if e.Hostname == nil {
		e.Hostname = os.Hostname
	}
	if e.Executable == nil {
		e.Executable = os.Executable
	}
	if e.LookPath == nil {
		e.LookPath = exec.LookPath
	}
	if e.OpenURL == nil {
		e.OpenURL = openURL
	}
	if e.Rand == nil {
		e.Rand = rand.Reader
	}
}

// Command is one subcommand.
type Command struct {
	Name string
	// Summary is one line of purpose.
	Summary string
	// Usage is the synopsis, "framy login [--no-browser]".
	Usage   string
	Example string
	// Args bounds the positional arguments; Max -1 is any number.
	MinArgs, MaxArgs int
	// Repeat says running the same command again after exit 6 or 7 does
	// nothing twice: it reads, it waits, or it starts its run through
	// Exec.Once. Its hint after exit 6 or 7 is then the command itself;
	// otherwise it is framy jobs --running, to see what did start.
	Repeat bool
	// Budget bounds the command's time: 0 is commandBudget; Unbounded
	// leaves it to the command's own --timeout.
	Budget time.Duration
	// Setup declares the command's flags on fs and returns what runs it.
	Setup func(fs *flag.FlagSet) Runner
}

// Runner runs a command and returns its data, which the dispatcher writes
// as text or as the envelope's data.
type Runner func(ctx context.Context, x *Exec) (any, error)

// Exec is one run of a command.
type Exec struct {
	Env  *Env
	Cmd  *Command
	Args []string
	Out  *Output
	// Flags are the command's flags as parsed; IsSet says which the
	// command line gave.
	Flags *flag.FlagSet

	paths    *config.Paths
	server   string
	auth     *authState
	cl       *client.Client
	settings *config.Settings
	// keyLost says why the Idempotency-Key of a request whose outcome is
	// unknown could not be kept (Once), so running the command again
	// could start it twice.
	keyLost string
	vocab   *agentapi.Fields
	// asked are the runs already read for an input named as a result, and
	// upped the files already uploaded, by absolute path.
	asked map[int64]agentapi.Run
	upped map[string]int64
	// stdinPrompt is the prompt read from stdin (--prompt-file -), which a
	// hint gives back inline: the hint's command has no stdin to read.
	stdinPrompt *string
}

// Main runs the command line in env and returns the exit code. A panic is
// a failure of framy's own, local_error and exit 1, with its envelope or
// last line, never the runtime's exit 2, which an agent would read as its
// own mistake.
func Main(ctx context.Context, env Env) (code int) {
	env.fill()
	out := &Output{stdout: env.Stdout, stderr: env.Stderr, now: env.Now}
	x := &Exec{Env: &env, Out: out}
	defer func() {
		if r := recover(); r != nil {
			if !out.json {
				fmt.Fprintf(env.Stderr, "%s\n", debug.Stack())
			}
			code = x.finish(nil, fail(agentapi.ErrLocal, "framy failed: %v; this is a bug of framy", r))
		}
	}()
	removeReplaced(env.GOOS, env.Executable)
	var modeErr error
	out.json, modeErr = outputJSON(&env)

	args := env.Args
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch strings.TrimLeft(args[0], "-") {
		case "json":
			out.json, out.jsonFlag, modeErr = true, true, nil
			args = args[1:]
		case "text":
			out.json, out.jsonFlag, modeErr = false, false, nil
			args = args[1:]
		case "h", "help":
			args = append([]string{"help"}, args[1:]...)
		case "version":
			args = append([]string{"version"}, args[1:]...)
		default:
			return x.finish(nil, usageError("framy has no flag %s before a command", args[0]))
		}
	}
	if len(args) == 0 {
		args = []string{"help"}
	}
	cmd := lookup(args[0])
	if cmd == nil {
		return x.finish(nil, usageError("framy has no command %q", args[0]).hint("framy help"))
	}
	x.Cmd = cmd

	fs := flag.NewFlagSet(cmd.Name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	jsonFlag := fs.Bool("json", false, "print JSON, as for an agent")
	textFlag := fs.Bool("text", false, "print text, as for a person")
	run := cmd.Setup(fs)
	x.Flags = fs
	pos, err := parseArgs(fs, args[1:])
	switch {
	case *jsonFlag && *textFlag:
		return x.finish(nil, usageError("--json and --text do not go together"))
	case *jsonFlag:
		out.json, out.jsonFlag, modeErr = true, true, nil
	case *textFlag:
		out.json, out.jsonFlag, modeErr = false, false, nil
	}
	if errors.Is(err, flag.ErrHelp) {
		return x.finish(commandHelp(cmd, fs), nil)
	}
	if err != nil {
		return x.finish(nil, flagError(fs, args, err, env.GOOS))
	}
	if name, value, ok := strayBoolValue(fs, args[1:]); ok {
		return x.finish(nil, strayBoolError(name, value))
	}
	if modeErr != nil {
		return x.finish(nil, modeErr)
	}
	if len(pos) < cmd.MinArgs || (cmd.MaxArgs >= 0 && len(pos) > cmd.MaxArgs) {
		return x.finish(nil, usageError("wrong number of arguments; usage: %s", cmd.Usage))
	}
	x.Args = pos
	if cmd.Budget != Unbounded {
		budget := cmd.Budget
		if budget <= 0 {
			budget = commandBudget
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	return x.finish(run(ctx, x))
}

// outputJSON says whether the output is JSON (docs/agents.md, Output):
// FRAMY_OUTPUT=json or text when set; else JSON unless stdout is a terminal
// and no known agent runs the command, for Cursor's, Gemini CLI's and
// Codex's agents may run commands in a terminal of their own. --json and
// --text, read after, decide over both.
func outputJSON(env *Env) (bool, error) {
	auto := !env.Terminal || agentRuns(env.Getenv)
	switch v := strings.ToLower(strings.TrimSpace(env.Getenv("FRAMY_OUTPUT"))); v {
	case "":
		return auto, nil
	case "json":
		return true, nil
	case "text":
		return false, nil
	default:
		return auto, usageError("FRAMY_OUTPUT is %q; it takes json or text", v).hint("unset FRAMY_OUTPUT")
	}
}

// finish writes the result or the failure and gives the exit code.
func (x *Exec) finish(data any, err error) int {
	if _, runs := data.([]agentapi.RunResult); err == nil && x.Out.streaming && data != nil && !runs {
		err = fmt.Errorf("framy %s waited and then gave %T, not its runs", x.Cmd.Name, data)
	}
	if err != nil {
		f := x.failure(err)
		werr := x.Out.fail(f)
		if werr != nil {
			fmt.Fprintf(x.Env.Stderr, "framy could not write its output: %v\n", werr)
		}
		if f.written != nil {
			f.written(werr == nil)
		}
		return f.Exit
	}
	cards, werr := x.Out.ok(data)
	if werr != nil {
		// Nothing reached stdout whole, so no card counts as shown, and
		// the command did not give its result.
		fmt.Fprintf(x.Env.Stderr, "framy could not write its output: %v\n", werr)
		return agentapi.ExitFailed
	}
	// A card written whole counts as seen by the inspect gate (gate.go).
	x.recordPrinted(cards)
	return 0
}

// parseArgs parses flags wherever they are among the arguments, as an
// agent tends to put them last: "framy config set pay openai --json". After
// "--" everything is an argument.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return pos, nil
		}
		consumed := len(args) - len(rest)
		if consumed > 0 && args[consumed-1] == "--" {
			return append(pos, rest...), nil
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
}
