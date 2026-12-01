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
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/config"
)

// DefaultURL is the server a CLI talks to unless FRAMY_URL names another.
const DefaultURL = "https://framy.ws04.cc"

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
	Args   []string
	Stdout io.Writer
	Stderr io.Writer
	Getenv func(string) string
	// Terminal says stdout is a terminal: text for a person.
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
}

// OSEnv is the environment of this process.
func OSEnv(b Build) Env {
	home, _ := os.UserHomeDir()
	return Env{
		Args:     os.Args[1:],
		Stdout:   os.Stdout,
		Stderr:   os.Stderr,
		Getenv:   os.Getenv,
		Terminal: isTerminal(os.Stdout),
		Build:    b,
		Home:     home,
	}
}

// isTerminal says f is a terminal (a character device): a person reads
// it. A pipe or a file, which is what an agent's command has, is not.
func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func (e *Env) fill() {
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

	paths    *config.Paths
	server   string
	auth     *authState
	cl       *client.Client
	settings *config.Settings
}

// Main runs the command line in env and returns the exit code.
func Main(ctx context.Context, env Env) int {
	env.fill()
	out := &Output{stdout: env.Stdout, stderr: env.Stderr, json: !env.Terminal, now: env.Now}
	x := &Exec{Env: &env, Out: out}

	args := env.Args
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch strings.TrimLeft(args[0], "-") {
		case "json":
			out.json = true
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
	jsonFlag := fs.Bool("json", false, "print JSON even on a terminal")
	run := cmd.Setup(fs)
	pos, err := parseArgs(fs, args[1:])
	if *jsonFlag {
		out.json = true
	}
	if errors.Is(err, flag.ErrHelp) {
		return x.finish(commandHelp(cmd, fs), nil)
	}
	if err != nil {
		return x.finish(nil, usageError("%s", err.Error()))
	}
	if len(pos) < cmd.MinArgs || (cmd.MaxArgs >= 0 && len(pos) > cmd.MaxArgs) {
		return x.finish(nil, usageError("wrong number of arguments; usage: %s", cmd.Usage))
	}
	x.Args = pos
	return x.finish(run(ctx, x))
}

// finish writes the result or the failure and gives the exit code.
func (x *Exec) finish(data any, err error) int {
	if _, runs := data.([]agentapi.RunResult); err == nil && x.Out.streaming && data != nil && !runs {
		err = fmt.Errorf("framy %s waited and then gave %T, not its runs", x.Cmd.Name, data)
	}
	if err != nil {
		f := x.failure(err)
		x.Out.fail(f)
		return f.Exit
	}
	x.Out.ok(data)
	return 0
}

// parseArgs parses flags wherever they are among the arguments, as an
// agent tends to put them last: "framy config set pay free --json". After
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
