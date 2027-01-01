// SPDX-License-Identifier: Apache-2.0
package config

import (
	"errors"
	"net/url"
	"strings"
)

// TelegramLogin is the Telegram Login client that BotFather gives the site
// (Mini App settings, Login Widget): the id and the secret of an OpenID
// Connect client at oauth.telegram.org. Without it the site cannot sign
// anyone in, and the rest of the service runs.
type TelegramLogin struct {
	ClientID     string
	ClientSecret string
}

// Enabled: the client is set.
func (t TelegramLogin) Enabled() bool { return t.ClientID != "" }

// Asterfield is framy as a client of the Asterfield account, the family's one
// sign-in (docs/design.md, Accounts): the account's address and the id and
// the secret framy has there. With it the site's one button leads to the
// account; without it the site signs in with Telegram Login, as before.
type Asterfield struct {
	Issuer       string
	ClientID     string
	ClientSecret string
}

// Enabled: the account's address is set.
func (a Asterfield) Enabled() bool { return a.Issuer != "" }

// loadAsterfield reads ASTERFIELD_ISSUER and, only with it, the client: so
// taking that one variable away takes the account away whole, and a manifest
// may name the secret's file before it exists.
//
// The Telegram Login client stays required. The keys of the login cookie and
// of the device codes are derived from its secret, and it is what signs
// people in again when the variable goes.
func loadAsterfield(login TelegramLogin) (Asterfield, error) {
	raw := valueOrDefault("ASTERFIELD_ISSUER", "")
	if raw == "" {
		return Asterfield{}, nil
	}
	var a Asterfield
	var err error
	if a.Issuer, err = ParseSiteURL(raw); err != nil {
		return Asterfield{}, errors.New("ASTERFIELD_ISSUER must be the origin of the Asterfield account, over https (http for localhost only), with no path")
	}
	a.ClientID = valueOrDefault("ASTERFIELD_CLIENT_ID", "")
	if a.ClientSecret, err = secret("ASTERFIELD_CLIENT_SECRET"); err != nil {
		return Asterfield{}, err
	}
	switch {
	case a.ClientID == "" || a.ClientSecret == "":
		return Asterfield{}, errors.New("ASTERFIELD_ISSUER needs ASTERFIELD_CLIENT_ID and ASTERFIELD_CLIENT_SECRET")
	case !login.Enabled():
		return Asterfield{}, errors.New("ASTERFIELD_ISSUER needs the Telegram Login client to stay (TELEGRAM_LOGIN_CLIENT_ID, TELEGRAM_LOGIN_CLIENT_SECRET): keys are derived from its secret")
	}
	return a, nil
}

// loadSite reads SITE_URL and the Telegram Login client.
func loadSite() (string, TelegramLogin, error) {
	var login TelegramLogin
	var err error
	if login.ClientID, err = secret("TELEGRAM_LOGIN_CLIENT_ID"); err != nil {
		return "", TelegramLogin{}, err
	}
	if login.ClientSecret, err = secret("TELEGRAM_LOGIN_CLIENT_SECRET"); err != nil {
		return "", TelegramLogin{}, err
	}
	var site string
	if raw := valueOrDefault("SITE_URL", ""); raw != "" {
		if site, err = ParseSiteURL(raw); err != nil {
			return "", TelegramLogin{}, errors.New("SITE_URL " + err.Error())
		}
	}
	switch {
	case (login.ClientID == "") != (login.ClientSecret == ""):
		return "", TelegramLogin{}, errors.New("TELEGRAM_LOGIN_CLIENT_ID and TELEGRAM_LOGIN_CLIENT_SECRET go together")
	case login.Enabled() && site == "":
		return "", TelegramLogin{}, errors.New("SITE_URL is required with the Telegram Login client: it makes the redirect URI")
	}
	return site, login, nil
}

// ParseSiteURL checks the site's public origin and returns it without a
// trailing slash. It has to be https, with no path, query or credentials; http
// is accepted for localhost only, where browsers take a Secure cookie.
func ParseSiteURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.User != nil || u.Opaque != "" {
		return "", errors.New("must be an origin such as https://framy.asterfield.dev, with no path")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !localHost(u.Hostname()) {
			return "", errors.New("must be https, except for localhost")
		}
	default:
		return "", errors.New("must be an https URL")
	}
	// OpenRouter names an app by the host of its callback: one spelling.
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}
