// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/config"
)

// codeSignIn is the site's code for nobody signed in; the CLI gives it too
// when no token is saved for the server.
const codeSignIn = "sign_in"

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
			f.with("retry_after", int(ce.RetryAfter.Seconds()+0.999))
		}
	case errors.As(err, &loose):
		f = fail(agentapi.ErrCredentialsUnsafe, "%s", loose.Error()).hint(loose.Fix()).with("path", loose.Path)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		f = fail(client.CodeInterrupted, "the command was stopped")
	default:
		f = fail(agentapi.ErrLocal, "%s", err.Error())
	}
	if f.Exit == 0 {
		f.Exit = agentapi.ExitCode(f.Code)
	}
	if f.Hint == "" && !f.noHint {
		f.Hint = x.hintFor(f.Code)
	}
	return f
}

// hintFor is the next command after a failure with code, when there is
// one (docs/agents.md, Output). A failure that waiting cures is answered
// with the same command again.
func (x *Exec) hintFor(code string) string {
	switch code {
	case codeSignIn, "init_data_expired", "init_data_invalid",
		agentapi.ErrAccessDenied, agentapi.ErrExpiredToken, agentapi.ErrAuthorizationPending:
		return "framy login"
	case agentapi.ErrCLITooOld:
		return "framy update"
	case "free_limit", "free_closed", "not_free", "no_connection", "connection_invalid",
		"key_unreadable", "key_rejected", "key_forbidden", "key_region", agentapi.ErrNoPayer:
		return "framy status"
	case agentapi.ErrUnknownModel, "unknown_offer":
		return "framy models"
	case agentapi.ErrUnsupportedField, agentapi.ErrBadValue, "unknown_setting":
		return "framy fields"
	case agentapi.ErrServerTooOld, agentapi.ErrBadResponse, agentapi.ErrConfigUnreadable:
		return "framy doctor"
	case agentapi.ErrUsage:
		if x.Cmd != nil {
			return "framy " + x.Cmd.Name + " --help"
		}
		return "framy help"
	}
	if c := agentapi.ExitCode(code); c == agentapi.ExitUnavailable || c == agentapi.ExitWaitTimeout {
		return x.commandLine()
	}
	return ""
}

// commandLine is the command as it was run, quoted for a shell.
func (x *Exec) commandLine() string {
	parts := []string{"framy"}
	for _, a := range x.Env.Args {
		parts = append(parts, shellQuote(a))
	}
	return strings.Join(parts, " ")
}

// shellQuote quotes s for a POSIX shell when it needs it.
func shellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-:=@,+%", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
