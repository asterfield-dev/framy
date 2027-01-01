// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/config"
)

var logoutCmd = &Command{
	Name:    "logout",
	Summary: "Sign out: end this machine's session and delete its token",
	Usage:   "framy logout",
	Example: "framy logout",
	Repeat:  true,
	Setup: func(fs *flag.FlagSet) Runner {
		return logout
	},
}

type logoutOut struct {
	Server string `json:"server"`
	// WasSignedIn: there was a token to end.
	WasSignedIn bool `json:"was_signed_in"`
	// Ended: the server ended the session of every token.
	Ended bool `json:"ended"`
	// Removed is the token file the token was deleted from.
	Removed string `json:"removed,omitempty"`
	// EnvToken: FRAMY_TOKEN is set; its session is ended, and the variable
	// is the environment's to unset.
	EnvToken bool `json:"env_token,omitempty"`
}

func (l logoutOut) writeText(w io.Writer) {
	switch {
	case !l.WasSignedIn:
		fmt.Fprintf(w, "Not signed in to %s.\n", l.Server)
	case l.Removed != "":
		fmt.Fprintf(w, "Signed out of %s: the session is ended and the token deleted from %s.\n", l.Server, l.Removed)
	default:
		fmt.Fprintf(w, "Signed out of %s: the session is ended.\n", l.Server)
	}
	if l.EnvToken {
		fmt.Fprintln(w, "FRAMY_TOKEN is still set in this environment; unset it.")
	}
}

// logout ends the session of the saved token and of FRAMY_TOKEN, and
// deletes the saved one whether or not the server could end it: the
// person asked for this machine to hold no token. A session the server
// did not end is a failure, so the agent tells the person to end it on the
// site.
func logout(ctx context.Context, x *Exec) (any, error) {
	srv, err := x.Server()
	if err != nil {
		return nil, err
	}
	p, err := x.Paths()
	if err != nil {
		return nil, err
	}
	out := logoutOut{Server: srv}
	var tokens []string
	if t := envToken(x.Env.Getenv); t != "" {
		// A value not of framy's form ends no session; only its variable
		// is left to unset.
		if validToken(t) {
			tokens = append(tokens, t)
		}
		out.EnvToken = true
	}
	creds, err := config.LoadCredentialsAnyway(p.Credentials())
	if err != nil {
		return nil, err
	}
	for _, addr := range tokenAddresses(srv) {
		l, ok := creds.Servers[addr]
		if !ok {
			continue
		}
		if validToken(l.Token) {
			tokens = append(tokens, l.Token)
		}
		delete(creds.Servers, addr)
		out.Removed = p.Credentials()
	}
	if out.Removed != "" {
		if err := creds.Save(p.Credentials()); err != nil {
			return nil, fmt.Errorf("delete the token from %s: %w", p.Credentials(), err)
		}
	}
	if pend, _ := config.LoadPending(p.PendingLogin()); pend != nil && pend.Server == srv {
		_ = config.RemovePending(p.PendingLogin())
	}
	out.WasSignedIn = len(tokens) > 0
	if !out.WasSignedIn {
		return out, nil
	}
	c, err := x.Client()
	if err != nil {
		return nil, err
	}
	var first error
	for _, t := range tokens {
		err := c.Do(ctx, client.Request{Method: http.MethodPost, Path: "/auth/logout", Auth: client.Bearer, Token: t,
			Idempotent: true, SkipVersionCheck: true, Timeout: 20 * time.Second}, nil)
		if err != nil && first == nil {
			first = err
		}
	}
	if first != nil {
		f := x.failure(first)
		f.Message = "the session may still be open; end it on the site under Devices and agents (" + f.Message + ")"
		if out.Removed != "" {
			f.Message = "the token is deleted from " + out.Removed + ", but " + f.Message
		}
		if out.Removed != "" {
			f.with(agentapi.ExtraRemoved, out.Removed)
		}
		// The saved token is gone, so running logout again cannot end
		// its session; only the site can.
		f.Hint, f.noHint = "", out.Removed != ""
		return nil, f
	}
	out.Ended = true
	return out, nil
}
