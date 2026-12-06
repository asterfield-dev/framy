// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/config"
	"github.com/asterfield-dev/framy/internal/cli/shellarg"
)

// Failure is how a command fails: the error the CLI prints
// (agentapi.CLIError: a code, a message, the next command and the
// details) and the exit code. A command returns one, or any error, which
// becomes one; the dispatcher writes it.
type Failure struct {
	agentapi.CLIError
	// Exit is the exit code; 0 takes the code's own (agentapi.ExitCode).
	Exit int
	// text is what a person sees on stdout before the error: doctor's
	// table.
	text texter
	// noHint: there is no next command, so the code's own is not given.
	noHint bool
	// written, when set, is told once the failure was written, with
	// whether stdout took it whole: the gate puts the record of the card
	// it refuses with in place only then.
	written func(ok bool)
	// data is what the command got before it failed, beside the error:
	// the runs of a command that waited, with the files it downloaded
	// ([]agentapi.RunResult, the data of its result line), or the run of
	// framy get.
	data any
}

func (f *Failure) Error() string { return f.Code + ": " + f.Message }

// fail is a failure with a code and a message.
func fail(code, format string, a ...any) *Failure {
	return &Failure{CLIError: agentapi.CLIError{Code: code, Message: fmt.Sprintf(format, a...)}}
}

func ptr[T any](v T) *T { return &v }

// usageError is a wrong command line.
func usageError(format string, a ...any) *Failure {
	return fail(agentapi.ErrUsage, format, a...)
}

// hint sets the next command.
func (f *Failure) hint(h string) *Failure {
	f.Hint = h
	return f
}

// with adds a detail of the CLI's own under the error's extra.
func (f *Failure) with(key string, v any) *Failure {
	b, err := json.Marshal(v)
	if err != nil {
		return f
	}
	if f.Extra == nil {
		f.Extra = map[string]json.RawMessage{}
	}
	f.Extra[key] = b
	return f
}

// failure turns any error into a Failure with its exit code and hint.
func (x *Exec) failure(err error) *Failure {
	var f *Failure
	var ce *client.Error
	var loose *config.LooseError
	switch {
	case errors.As(err, &f):
	case errors.As(err, &ce):
		f = &Failure{CLIError: ce.API.ForCLI("")}
		f.Code, f.Message = ce.Code, ce.Message
		if ce.RetryAfter > 0 {
			f.with(agentapi.ExtraRetryAfter, int(ce.RetryAfter.Seconds()+0.999))
		}
	case errors.As(err, &loose):
		f = fail(agentapi.ErrCredentialsUnsafe, "%s", loose.Error()).hint(loose.Fix()).with(agentapi.ExtraPath, loose.Path)
	case errors.Is(err, context.DeadlineExceeded):
		f = fail(agentapi.ErrNetwork, "the command ran out of its time waiting for the server")
	case errors.Is(err, context.Canceled):
		f = fail(agentapi.ErrInterrupted, "the command was stopped")
	default:
		f = fail(agentapi.ErrLocal, "%s", err.Error())
	}
	if f.Exit == 0 {
		f.Exit = agentapi.ExitCode(f.Code)
	}
	if x.keyLost != "" {
		f.Message += "; " + x.keyLost + ", so running the command again could start it twice"
	}
	if f.Hint == "" && !f.noHint {
		f.Hint = x.hintFor(f.Code)
	}
	return f
}

// hintFor is the next command after a failure with code, when there is
// one (docs/agents.md, Output). After exit 6 or 7 it is the command again
// when the command is Repeat, and framy jobs --running when running it
// again could start something twice: the command is not Repeat, or the key
// that made it so could not be kept (x.keyLost).
func (x *Exec) hintFor(code string) string {
	switch code {
	case agentapi.ErrSignIn, agentapi.ErrInitDataExpired, agentapi.ErrInitDataInvalid,
		agentapi.ErrAccessDenied, agentapi.ErrExpiredToken, agentapi.ErrAuthorizationPending:
		return "framy login"
	case agentapi.ErrCLITooOld:
		return "framy update"
	case agentapi.ErrFreeLimit, agentapi.ErrFreeClosed, agentapi.ErrNotFree, agentapi.ErrNoConnection,
		agentapi.ErrConnectionInvalid, agentapi.ErrKeyUnreadable, agentapi.ErrKeyRejected,
		agentapi.ErrKeyForbidden, agentapi.ErrPaidPlanRequired, agentapi.ErrKeyRegion, agentapi.ErrNoPayer:
		return "framy status"
	case agentapi.ErrUnknownModel, agentapi.ErrUnknownOffer:
		return "framy models"
	case agentapi.ErrUnsupportedField, agentapi.ErrBadValue, agentapi.ErrUnknownSetting:
		return "framy fields"
	case agentapi.ErrServerTooOld, agentapi.ErrBadResponse:
		if x.Cmd != nil && x.Cmd.Name == "doctor" {
			return "" // doctor is where this is said
		}
		return "framy doctor"
	case agentapi.ErrUsage:
		if x.Cmd != nil {
			return "framy " + x.Cmd.Name + " --help"
		}
		return "framy help"
	}
	if c := agentapi.ExitCode(code); c == agentapi.ExitUnavailable || c == agentapi.ExitWaitTimeout {
		if x.keyLost == "" && (x.Cmd == nil || x.Cmd.Repeat) {
			return x.commandLine()
		}
		return "framy jobs --running"
	}
	return ""
}

// commandLine is the command as it was run, quoted for the shell of the
// system it runs on (shellarg), with a prompt read from stdin inline
// (replayArgs).
func (x *Exec) commandLine() string {
	return "framy " + shellarg.Join(x.Env.GOOS, replayArgs(x.Env.Args, x.stdinPrompt))
}
