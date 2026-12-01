// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/config"
)

const (
	// agentTimeout is how long framy login waits by default with JSON
	// output, an agent's: under the 120 s at which Claude Code's Bash stops
	// a command by default, as framy wait does. A person reading text waits
	// until the code expires.
	agentTimeout = 100 * time.Second
	// slowDown is what RFC 8628 adds to the interval after a slow_down
	// that names no interval.
	slowDown = 5 * time.Second
	// pendingMargin: a pending code with less than this left is not worth
	// giving the person.
	pendingMargin = 30 * time.Second
)

var loginCmd = &Command{
	Name:    "login",
	Summary: "Sign in: the person opens a link and confirms the code",
	Usage:   "framy login [--no-browser] [--no-wait] [--timeout 100s]",
	Example: "framy login",
	Setup: func(fs *flag.FlagSet) Runner {
		var o loginOpts
		fs.BoolVar(&o.noBrowser, "no-browser", false, "print the link and do not open a browser")
		fs.BoolVar(&o.noWait, "no-wait", false, "print the link and the code and end at once (exit 3); the next framy login waits for the answer")
		fs.DurationVar(&o.timeout, "timeout", 0, "stop waiting after this long (exit 3); the code stays good, and framy login waits on it again (default 100s, or until the code expires on a terminal)")
		return func(ctx context.Context, x *Exec) (any, error) { return login(ctx, x, o) }
	},
}

type loginOpts struct {
	noBrowser bool
	noWait    bool
	timeout   time.Duration
}

// loginCode is the link and the code the person needs.
type loginCode struct {
	UserCode                string
	VerificationURI         string
	VerificationURIComplete string
	ExpiresAt               time.Time
	// Browser says the CLI opened the link in a browser on this machine.
	Browser bool
	// Resumed says the code is an earlier framy login's, still good.
	Resumed bool
}

func (c loginCode) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Open this link and check that the page shows the code %s:\n  %s", c.UserCode, c.VerificationURIComplete)
	if c.Browser {
		b.WriteString("\nIt is open in your browser.")
	}
	return b.String()
}

// loginOut is a finished sign-in.
type loginOut struct {
	Server  string `json:"server"`
	UserID  int64  `json:"user_id"`
	Label   string `json:"label"`
	SavedTo string `json:"saved_to"`
	// ExpiresIn is the token's life in seconds as the server gave it; a
	// token of the CLI's lives on while it is used.
	ExpiresIn int `json:"expires_in,omitempty"`
	// EnvToken: FRAMY_TOKEN is set, and wins over the saved token.
	EnvToken bool `json:"env_token,omitempty"`
}

func (l loginOut) writeText(w io.Writer) {
	fmt.Fprintf(w, "Signed in to %s as user %d. The token is saved in %s.\n", l.Server, l.UserID, l.SavedTo)
	if l.EnvToken {
		fmt.Fprintln(w, "FRAMY_TOKEN is set in this environment, and framy uses it instead.")
	}
}

// login signs in with a device code (docs/agents.md, Sign-in). It waits
// for the person only on a code they can have seen: in text on a terminal,
// or the code of an earlier framy login. With JSON output, an agent's, a
// new code ends the command at once, so the agent can give it to the
// person: what the command prints reaches nobody before it ends.
func login(ctx context.Context, x *Exec, o loginOpts) (any, error) {
	srv, err := x.Server()
	if err != nil {
		return nil, err
	}
	p, err := x.Paths()
	if err != nil {
		return nil, err
	}
	// A new token goes only into a private file.
	if _, err := config.LoadCredentials(p.Credentials()); err != nil {
		return nil, err
	}
	c, err := x.Client()
	if err != nil {
		return nil, err
	}

	pend, err := config.LoadPending(p.PendingLogin())
	var loose *config.LooseError
	if errors.As(err, &loose) {
		// Someone else could read that device code: start afresh.
		_ = config.RemovePending(p.PendingLogin())
		pend, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	resumed := pend != nil && pend.Server == srv && x.Env.Now().Add(pendingMargin).Before(pend.ExpiresAt)
	if !resumed {
		if pend, err = startLogin(ctx, x, c, srv); err != nil {
			return nil, err
		}
		if err := config.SavePending(p.PendingLogin(), pend); err != nil {
			return nil, fmt.Errorf("keep the sign-in in %s: %w", p.PendingLogin(), err)
		}
	}

	code := loginCode{
		UserCode:                pend.UserCode,
		VerificationURI:         pend.VerificationURI,
		VerificationURIComplete: pend.VerificationURIComplete,
		ExpiresAt:               pend.ExpiresAt,
		Resumed:                 resumed,
	}
	link := pend.VerificationURIComplete
	if !resumed && !o.noBrowser && hasDisplay(x.Env.GOOS, x.Env.Getenv) && sameSite(link, srv) {
		code.Browser = x.Env.OpenURL(x.Env.GOOS, link) == nil
	}
	if o.noWait || (x.Out.JSON() && !resumed) {
		f := awaiting(code, fmt.Sprintf("open %s and confirm the code %s; it is good until %s",
			code.VerificationURIComplete, code.UserCode, utc(code.ExpiresAt)))
		f.text = code
		return nil, f
	}
	x.Out.progress(code.text() + "\nWaiting for the answer; the code is good until " + utc(code.ExpiresAt) + ".")
	return pollLogin(ctx, x, c, pend, code, o.timeout)
}

// awaiting is a sign-in that waits on the person: exit 3, the code and its
// link in extra, and framy login, which waits on the same code, as the
// next command.
func awaiting(c loginCode, msg string) *Failure {
	return fail(agentapi.ErrAuthorizationPending, "%s", msg).
		hint("framy login").
		with("user_code", c.UserCode).
		with("verification_uri", c.VerificationURI).
		with("verification_uri_complete", c.VerificationURIComplete).
		with("expires_at", c.ExpiresAt).
		with("browser", c.Browser).
		with("resumed", c.Resumed)
}

func (c loginCode) writeText(w io.Writer) { fmt.Fprintln(w, c.text()) }

// startLogin asks the server for a device code (docs/agents.md, Sign-in).
func startLogin(ctx context.Context, x *Exec, c *client.Client, srv string) (*config.Pending, error) {
	label := loginLabel(x.Env.Getenv, x.Env.Hostname)
	var dc agentapi.DeviceCode
	err := c.Do(ctx, client.Request{
		Method: http.MethodPost,
		Path:   "/auth/device",
		Body:   agentapi.DeviceStart{Client: "framy-cli/" + x.Env.Build.Version, Label: label},
		NoAuth: true,
	}, &dc)
	if err != nil {
		return nil, err
	}
	if dc.DeviceCode == "" || dc.UserCode == "" || dc.VerificationURI == "" {
		return nil, fail(agentapi.ErrBadResponse, "the server's answer to POST /auth/device lacks the device code, the user code or the link")
	}
	if dc.VerificationURIComplete == "" {
		dc.VerificationURIComplete = dc.VerificationURI
	}
	if dc.Interval <= 0 {
		dc.Interval = 5
	}
	if dc.ExpiresIn <= 0 {
		dc.ExpiresIn = 600
	}
	return &config.Pending{
		Server:                  srv,
		DeviceCode:              dc.DeviceCode,
		UserCode:                dc.UserCode,
		VerificationURI:         dc.VerificationURI,
		VerificationURIComplete: dc.VerificationURIComplete,
		Label:                   label,
		Interval:                dc.Interval,
		ExpiresAt:               x.Env.Now().Add(time.Duration(dc.ExpiresIn) * time.Second).UTC(),
	}, nil
}

// pollLogin asks for the token every interval until the person answers,
// the code expires or the wait reaches its timeout.
func pollLogin(ctx context.Context, x *Exec, c *client.Client, pend *config.Pending, code loginCode, timeout time.Duration) (any, error) {
	p, _ := x.Paths()
	interval := time.Duration(pend.Interval) * time.Second
	deadline := pend.ExpiresAt
	if timeout <= 0 && x.Out.JSON() {
		timeout = agentTimeout
	}
	if timeout > 0 {
		if d := x.Env.Now().Add(timeout); d.Before(deadline) {
			deadline = d
		}
	}
	var lastErr error
	for {
		wait := min(interval, max(deadline.Sub(x.Env.Now()), 0))
		if err := x.Env.Sleep(ctx, wait); err != nil {
			return nil, err
		}
		if !x.Env.Now().Before(pend.ExpiresAt) {
			_ = config.RemovePending(p.PendingLogin())
			return nil, fail(agentapi.ErrExpiredToken, "the code expired before the person answered")
		}
		var tok agentapi.DeviceToken
		err := c.Do(ctx, client.Request{
			Method:     http.MethodPost,
			Path:       "/auth/device/token",
			Body:       agentapi.DevicePoll{DeviceCode: pend.DeviceCode},
			NoAuth:     true,
			Idempotent: true,
		}, &tok)
		var ce *client.Error
		errors.As(err, &ce)
		switch {
		case err == nil:
			return finishLogin(ctx, x, c, pend, tok)
		case ce == nil:
			return nil, err
		case ce.Code == agentapi.ErrAuthorizationPending:
			lastErr = nil
		case ce.Code == agentapi.ErrSlowDown:
			// The server names the new interval; RFC 8628 adds 5 s
			// when it does not.
			if n := time.Duration(ce.API.Interval) * time.Second; n > 0 {
				interval = n
			} else {
				interval += slowDown
			}
			lastErr = nil
		case ce.Code == agentapi.ErrAccessDenied:
			_ = config.RemovePending(p.PendingLogin())
			return nil, fail(ce.Code, "the sign-in was refused on the site")
		case ce.Code == agentapi.ErrExpiredToken:
			_ = config.RemovePending(p.PendingLogin())
			return nil, fail(ce.Code, "the code expired before the person answered")
		case agentapi.ExitCode(ce.Code) == agentapi.ExitUnavailable:
			// The server or the network may come back while the code
			// is good; the person's answer is kept on the server.
			lastErr = err
		default:
			return nil, err
		}
		if !x.Env.Now().Before(deadline) {
			if lastErr != nil {
				// Exit 6 and the same command: the code is still kept.
				return nil, lastErr
			}
			return nil, awaiting(code, fmt.Sprintf("nobody has confirmed the code %s at %s yet; it is good until %s",
				code.UserCode, code.VerificationURIComplete, utc(code.ExpiresAt)))
		}
	}
}

// finishLogin saves the token for this server, forgets the pending
// sign-in, and ends the session of the token it replaces.
func finishLogin(ctx context.Context, x *Exec, c *client.Client, pend *config.Pending, tok agentapi.DeviceToken) (any, error) {
	if tok.Token == "" || (tok.TokenType != "" && !strings.EqualFold(tok.TokenType, "bearer")) {
		return nil, fail(agentapi.ErrBadResponse, "the server's answer to POST /auth/device/token holds no bearer token")
	}
	p, _ := x.Paths()
	creds, err := config.LoadCredentials(p.Credentials())
	if err != nil {
		return nil, err
	}
	old := creds.Servers[pend.Server].Token
	creds.Servers[pend.Server] = config.Login{Token: tok.Token, UserID: tok.UserID, Label: pend.Label, SavedAt: x.Env.Now().UTC()}
	if err := creds.Save(p.Credentials()); err != nil {
		return nil, fail(agentapi.ErrLocal, "the sign-in succeeded, but the token could not be saved in %s: %v; end the session on the site under Devices and agents", p.Credentials(), err)
	}
	_ = config.RemovePending(p.PendingLogin())
	if old != "" && old != tok.Token {
		// The replaced token is gone from this machine; end its session
		// too, so the list on the site holds no session nobody can use.
		_ = c.Do(ctx, client.Request{Method: http.MethodPost, Path: "/auth/logout", Token: old, Idempotent: true,
			SkipVersionCheck: true, Timeout: 10 * time.Second}, nil)
	}
	return loginOut{
		Server:    pend.Server,
		UserID:    tok.UserID,
		Label:     pend.Label,
		SavedTo:   p.Credentials(),
		ExpiresIn: tok.ExpiresIn,
		EnvToken:  x.Env.Getenv("FRAMY_TOKEN") != "",
	}, nil
}

// utc is a time as an agent and a person both read it, "3 Dec 14:20 UTC".
func utc(t time.Time) string { return t.UTC().Format("2 Jan 15:04 UTC") }
