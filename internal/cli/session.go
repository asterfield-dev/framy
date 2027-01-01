// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"errors"
	"strings"

	"github.com/asterfield-dev/framy/internal/agentapi"
	"github.com/asterfield-dev/framy/internal/cli/client"
	"github.com/asterfield-dev/framy/internal/cli/config"
)

// Paths are the CLI's folders.
func (x *Exec) Paths() (config.Paths, error) {
	if x.paths != nil {
		return *x.paths, nil
	}
	if x.Env.Paths != nil {
		x.paths = x.Env.Paths
		return *x.paths, nil
	}
	p, err := config.DefaultPaths(x.Env.GOOS, x.Env.Getenv, x.Env.Home)
	if err != nil {
		return config.Paths{}, fail(agentapi.ErrConfigUnreadable, "no folder for framy's files: %v", err)
	}
	x.paths = &p
	return p, nil
}

// Server is the server's address: FRAMY_URL, or framy.asterfield.dev.
func (x *Exec) Server() (string, error) {
	if x.server != "" {
		return x.server, nil
	}
	raw := x.Env.Getenv("FRAMY_URL")
	if raw == "" {
		raw = DefaultURL
	}
	u, err := client.ParseBaseURL(raw)
	if err != nil {
		return "", usageError("FRAMY_URL: %v", err).hint("unset FRAMY_URL")
	}
	x.server = u.String()
	return x.server, nil
}

// formerURL is the address DefaultURL's server had before it moved to
// asterfield.dev.
const formerURL = "https://framy.ws04.cc"

// tokenAddresses are the addresses whose saved tokens are srv's: its own,
// and for DefaultURL the one that server had before. It is the same server
// with the same sessions, so a framy that was updated stays signed in. No
// other server gets a token saved for another address.
func tokenAddresses(srv string) []string {
	if srv == DefaultURL {
		return []string{srv, formerURL}
	}
	return []string{srv}
}

// authState is where the token came from.
type authState struct {
	token string
	// source is "env" for FRAMY_TOKEN or the token file's path.
	source string
	login  config.Login
	err    error
}

// authState finds the token for the server: FRAMY_TOKEN first, for a
// machine with no home such as CI, then the token file's entry for this
// server (tokenAddresses). A token not of framy's form is sign_in at once,
// never a request that fails as the network.
func (x *Exec) authState() *authState {
	if x.auth != nil {
		return x.auth
	}
	a := &authState{}
	x.auth = a
	if t := envToken(x.Env.Getenv); t != "" {
		a.token, a.source = t, "env"
		if !validToken(t) {
			a.err = fail(agentapi.ErrSignIn, "FRAMY_TOKEN is not a framy token (%s and %d characters of base64url); set it to the token framy login saved, or unset it", agentapi.TokenPrefix, agentapi.TokenLen-len(agentapi.TokenPrefix)).
				hint("unset FRAMY_TOKEN")
		}
		return a
	}
	srv, err := x.Server()
	if err != nil {
		a.err = err
		return a
	}
	p, err := x.Paths()
	if err != nil {
		a.err = err
		return a
	}
	creds, err := config.LoadCredentials(p.Credentials())
	if err != nil {
		a.err = err
		return a
	}
	for _, addr := range tokenAddresses(srv) {
		l := creds.Servers[addr]
		if l.Token == "" {
			continue
		}
		a.token, a.source, a.login = l.Token, p.Credentials(), l
		if !validToken(l.Token) {
			a.err = fail(agentapi.ErrSignIn, "the token saved in %s for %s is not a framy token; sign in again", p.Credentials(), addr)
		}
		break
	}
	return a
}

// envToken is FRAMY_TOKEN without the spaces and line breaks a pasted
// secret brings.
func envToken(getenv func(string) string) string {
	return strings.TrimSpace(getenv("FRAMY_TOKEN"))
}

// validToken says t has the form of a framy token: fy_ and 43 characters
// of base64url (agentapi.TokenLen in all).
func validToken(t string) bool {
	if len(t) != agentapi.TokenLen || !strings.HasPrefix(t, agentapi.TokenPrefix) {
		return false
	}
	return strings.IndexFunc(t[len(agentapi.TokenPrefix):], func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	}) < 0
}

// Client is the process's one client of the server, with the token when
// there is one. It checks the server's min_cli before its first request.
func (x *Exec) Client() (*client.Client, error) {
	if x.cl != nil {
		return x.cl, nil
	}
	srv, err := x.Server()
	if err != nil {
		return nil, err
	}
	a := x.authState()
	c, err := client.New(client.Config{
		BaseURL:      srv,
		Token:        a.token,
		Version:      x.Env.Build.Version,
		GOOS:         x.Env.GOOS,
		GOARCH:       x.Env.GOARCH,
		HTTP:         x.Env.HTTP,
		Sleep:        x.Env.Sleep,
		Now:          x.Env.Now,
		CheckVersion: true,
	})
	if err != nil {
		return nil, err
	}
	x.cl = c
	return c, nil
}

// SignedIn is the client for a command that needs a person: it fails with
// sign_in when no token is saved for this server, and with
// credentials_unsafe when the token file is readable by others.
func (x *Exec) SignedIn() (*client.Client, error) {
	a := x.authState()
	if a.err != nil {
		return nil, a.err
	}
	if a.token == "" {
		srv, _ := x.Server()
		return nil, fail(agentapi.ErrSignIn, "not signed in to %s", srv)
	}
	return x.Client()
}

// Settings is config.json.
func (x *Exec) Settings() (*config.Settings, error) {
	if x.settings != nil {
		return x.settings, nil
	}
	p, err := x.Paths()
	if err != nil {
		return nil, err
	}
	s, err := config.LoadSettings(p.Settings())
	var se *config.SettingError
	switch {
	case errors.As(err, &se):
		return nil, fail(agentapi.ErrConfigUnreadable, "%v", err).hint("framy config unset " + se.Key)
	case err != nil:
		f := fail(agentapi.ErrConfigUnreadable, "%v; fix or delete the file", err)
		f.noHint = true
		return nil, f
	}
	x.settings = s
	return s, nil
}
