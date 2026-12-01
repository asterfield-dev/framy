// SPDX-License-Identifier: Apache-2.0
package cli

import (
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

// Server is the server's address: FRAMY_URL, or framy.ws04.cc.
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

// authState is where the token came from.
type authState struct {
	token string
	// source is "env" for FRAMY_TOKEN or the token file's path.
	source string
	login  config.Login
	err    error
}

// auth finds the token for the server: FRAMY_TOKEN first, for a machine
// with no home such as CI, then the token file's entry for this server.
func (x *Exec) authState() *authState {
	if x.auth != nil {
		return x.auth
	}
	a := &authState{}
	x.auth = a
	if t := x.Env.Getenv("FRAMY_TOKEN"); t != "" {
		a.token, a.source = t, "env"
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
	if l, ok := creds.Servers[srv]; ok && l.Token != "" {
		a.token, a.source, a.login = l.Token, p.Credentials(), l
	}
	return a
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
		return nil, fail(codeSignIn, "not signed in to %s", srv)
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
	if err != nil {
		return nil, fail(agentapi.ErrConfigUnreadable, "%v", err)
	}
	x.settings = s
	return s, nil
}
