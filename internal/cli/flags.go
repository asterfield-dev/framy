// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"flag"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/cli/shellarg"
)

// durationValue is a flag of a time span: "100" is seconds, as agents write
// it and as docs/agents.md says it, and "90s", "2m" or "1m30s" work too. A
// span must be above 0 and at most a day: zero, a negative span, NaN or an
// infinity is refused, never quietly the default.
type durationValue struct{ d *time.Duration }

func (v durationValue) String() string {
	if v.d == nil || *v.d == 0 {
		return ""
	}
	return v.d.String()
}

func (v durationValue) Set(s string) error {
	d, err := parseDuration(s)
	if err != nil {
		return err
	}
	*v.d = d
	return nil
}

const maxDuration = 24 * time.Hour

func parseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		// NaN fails every comparison, so it is named; an infinity is past
		// a day.
		if math.IsNaN(n) || n <= 0 || n > maxDuration.Seconds() {
			return 0, fmt.Errorf("%q is not a number of seconds above 0 and up to a day", s)
		}
		if d := time.Duration(n * float64(time.Second)); d > 0 {
			return d, nil
		}
		return 0, fmt.Errorf("%q is shorter than a nanosecond", s)
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%q is not a time: give seconds, 100, or 90s, 2m", s)
	}
	if d <= 0 || d > maxDuration {
		return 0, fmt.Errorf("%q is not a time above 0 and up to a day", s)
	}
	return d, nil
}

// durationFlag declares a time flag on fs: --timeout 100 or --timeout 2m.
// Its help names it "seconds".
func durationFlag(fs *flag.FlagSet, p *time.Duration, name string, value time.Duration, usage string) {
	*p = value
	fs.Var(durationValue{p}, name, strings.Replace(usage, "seconds", "`seconds`", 1))
}

// IsSet says the command line gave the flag, whatever its value: a field
// the agent did not set stays unset, so the model's default applies.
func (x *Exec) IsSet(name string) bool {
	set := false
	if x.Flags != nil {
		x.Flags.Visit(func(f *flag.Flag) {
			if f.Name == name {
				set = true
			}
		})
	}
	return set
}

// strayBoolValue finds a flag that is true or false followed by a word
// that is one: "--sound false", which the flag package reads as --sound and
// an argument "false". Arguments after -- are the command's own.
func strayBoolValue(fs *flag.FlagSet, args []string) (name, value string, ok bool) {
	for i, a := range args {
		if a == "--" {
			return "", "", false
		}
		n := strings.TrimLeft(a, "-")
		if n == a || n == "" || strings.Contains(n, "=") || i+1 >= len(args) {
			continue
		}
		f := fs.Lookup(n)
		if f == nil {
			continue
		}
		if b, isBool := f.Value.(interface{ IsBoolFlag() bool }); !isBool || !b.IsBoolFlag() {
			continue
		}
		switch v := strings.ToLower(args[i+1]); v {
		case "true", "yes", "on", "1":
			return n, "true", true
		case "false", "no", "off", "0":
			return n, "false", true
		}
	}
	return "", "", false
}

// strayBoolError is the usage error of "--sound false": it names the
// flag and how to write it.
func strayBoolError(name, value string) *Failure {
	f := usageError("--%s takes its value after =: write --%s=%s, or --%s alone for true", name, name, value, name)
	f.Field = strings.ReplaceAll(name, "-", "_")
	return f
}

// flagError is the usage error of a command line the flag package refused.
// On a command with a prompt (one with --prompt-file), an unknown flag may
// be a prompt that starts with -: the error says to put it after --, and
// when the argument cannot be a flag (it has a space), the hint is the
// command with the prompt moved there.
func flagError(fs *flag.FlagSet, args []string, err error, goos string) *Failure {
	f := usageError("%s", err.Error())
	name, undefined := strings.CutPrefix(err.Error(), "flag provided but not defined: -")
	if !undefined || fs.Lookup("prompt-file") == nil || len(args) == 0 {
		return f
	}
	f.Message += "; put -- before a prompt that starts with -"
	for i, a := range args[1:] {
		if a == "--" {
			break
		}
		n, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-"), "=")
		if !strings.HasPrefix(a, "-") || n != name || !strings.ContainsAny(a, " \t\n") {
			continue
		}
		rest := append(slices.Clone(args[:i+1]), args[i+2:]...)
		return f.hint("framy " + shellarg.Join(goos, append(rest, "--", a)))
	}
	return f
}
