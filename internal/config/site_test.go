// SPDX-License-Identifier: Apache-2.0
package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setSite(t *testing.T) {
	t.Helper()
	setBase(t)
	for _, k := range []string{"SITE_URL", "TELEGRAM_LOGIN_CLIENT_ID", "TELEGRAM_LOGIN_CLIENT_SECRET", "TELEGRAM_LOGIN_CLIENT_ID_FILE", "TELEGRAM_LOGIN_CLIENT_SECRET_FILE",
		"ASTERFIELD_ISSUER", "ASTERFIELD_CLIENT_ID", "ASTERFIELD_CLIENT_SECRET", "ASTERFIELD_CLIENT_SECRET_FILE"} {
		t.Setenv(k, "")
	}
}

func TestLoadSiteDefaultsToNothing(t *testing.T) {
	setSite(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SiteURL != "" || cfg.TelegramLogin.Enabled() {
		t.Fatalf("site %q, login %+v", cfg.SiteURL, cfg.TelegramLogin)
	}
}

func TestLoadTelegramLogin(t *testing.T) {
	setSite(t)
	secretFile := filepath.Join(t.TempDir(), "login-secret")
	if err := os.WriteFile(secretFile, []byte("the-client-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TELEGRAM_LOGIN_CLIENT_ID", "1234567890")
	t.Setenv("TELEGRAM_LOGIN_CLIENT_SECRET_FILE", secretFile)
	t.Setenv("SITE_URL", "https://framy.asterfield.dev/")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SiteURL != "https://framy.asterfield.dev" || cfg.TelegramLogin != (TelegramLogin{ClientID: "1234567890", ClientSecret: "the-client-secret"}) || !cfg.TelegramLogin.Enabled() {
		t.Fatalf("site %q, login %+v", cfg.SiteURL, cfg.TelegramLogin)
	}

	// The site alone is fine: other features use it.
	t.Setenv("TELEGRAM_LOGIN_CLIENT_ID", "")
	t.Setenv("TELEGRAM_LOGIN_CLIENT_SECRET_FILE", "")
	if cfg, err = Load(); err != nil || cfg.SiteURL != "https://framy.asterfield.dev" || cfg.TelegramLogin.Enabled() {
		t.Fatalf("site alone: %q %+v %v", cfg.SiteURL, cfg.TelegramLogin, err)
	}
}

func TestLoadTelegramLoginRefusals(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"an id without a secret":     {"TELEGRAM_LOGIN_CLIENT_ID": "1", "SITE_URL": "https://framy.asterfield.dev"},
		"a secret without an id":     {"TELEGRAM_LOGIN_CLIENT_SECRET": "s3cret-value", "SITE_URL": "https://framy.asterfield.dev"},
		"a client without a site":    {"TELEGRAM_LOGIN_CLIENT_ID": "1", "TELEGRAM_LOGIN_CLIENT_SECRET": "s3cret-value"},
		"a site over http":           {"SITE_URL": "http://framy.asterfield.dev"},
		"a site with a path":         {"SITE_URL": "https://framy.asterfield.dev/app"},
		"a site that is not a URL":   {"SITE_URL": "framy.asterfield.dev"},
		"the secret twice":           {"TELEGRAM_LOGIN_CLIENT_SECRET": "s3cret-value", "TELEGRAM_LOGIN_CLIENT_SECRET_FILE": "/nonexistent", "TELEGRAM_LOGIN_CLIENT_ID": "1", "SITE_URL": "https://framy.asterfield.dev"},
		"a secret file that is gone": {"TELEGRAM_LOGIN_CLIENT_SECRET_FILE": "/nonexistent/secret", "TELEGRAM_LOGIN_CLIENT_ID": "1", "SITE_URL": "https://framy.asterfield.dev"},
	} {
		t.Run(name, func(t *testing.T) {
			setSite(t)
			for k, v := range env {
				t.Setenv(k, v)
			}
			_, err := Load()
			if err == nil {
				t.Fatal("Load accepted it")
			}
			if strings.Contains(err.Error(), "s3cret-value") {
				t.Fatalf("the error holds the secret: %v", err)
			}
		})
	}
}

func TestLoadAsterfield(t *testing.T) {
	setSite(t)
	t.Setenv("SITE_URL", "https://framy.asterfield.dev")
	t.Setenv("TELEGRAM_LOGIN_CLIENT_ID", "1234567890")
	t.Setenv("TELEGRAM_LOGIN_CLIENT_SECRET", "telegram-secret")
	secretFile := filepath.Join(t.TempDir(), "asterfield-secret")

	// Everything but the address is set, and the file is not there yet: the
	// account is off, and nothing of it is read.
	t.Setenv("ASTERFIELD_CLIENT_ID", "framy")
	t.Setenv("ASTERFIELD_CLIENT_SECRET_FILE", secretFile)
	cfg, err := Load()
	if err != nil || cfg.Asterfield != (Asterfield{}) || cfg.Asterfield.Enabled() {
		t.Fatalf("without ASTERFIELD_ISSUER: %+v, %v", cfg.Asterfield, err)
	}

	if err := os.WriteFile(secretFile, []byte("account-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASTERFIELD_ISSUER", "https://account.example/")
	cfg, err = Load()
	want := Asterfield{Issuer: "https://account.example", ClientID: "framy", ClientSecret: "account-secret"}
	if err != nil || cfg.Asterfield != want || !cfg.Asterfield.Enabled() || !cfg.TelegramLogin.Enabled() {
		t.Fatalf("with it: %+v, %v", cfg.Asterfield, err)
	}
}

func TestLoadAsterfieldRefusals(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"no client id":        {"ASTERFIELD_CLIENT_ID": ""},
		"no secret":           {"ASTERFIELD_CLIENT_SECRET": ""},
		"over http":           {"ASTERFIELD_ISSUER": "http://account.example"},
		"with a path":         {"ASTERFIELD_ISSUER": "https://account.example/oauth"},
		"no Telegram client":  {"TELEGRAM_LOGIN_CLIENT_ID": "", "TELEGRAM_LOGIN_CLIENT_SECRET": ""},
		"the secret two ways": {"ASTERFIELD_CLIENT_SECRET_FILE": "/nonexistent"},
	} {
		t.Run(name, func(t *testing.T) {
			setSite(t)
			for k, v := range map[string]string{
				"SITE_URL": "https://framy.asterfield.dev", "TELEGRAM_LOGIN_CLIENT_ID": "1", "TELEGRAM_LOGIN_CLIENT_SECRET": "t",
				"ASTERFIELD_ISSUER": "https://account.example", "ASTERFIELD_CLIENT_ID": "framy", "ASTERFIELD_CLIENT_SECRET": "s3cret-value",
			} {
				t.Setenv(k, v)
			}
			if _, err := Load(); err != nil {
				t.Fatalf("before the change: %v", err)
			}
			for k, v := range env {
				t.Setenv(k, v)
			}
			_, err := Load()
			if err == nil {
				t.Fatal("Load accepted it")
			}
			if strings.Contains(err.Error(), "s3cret-value") {
				t.Fatalf("the error holds the secret: %v", err)
			}
		})
	}
}

func TestParseSiteURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://framy.asterfield.dev":      "https://framy.asterfield.dev",
		" https://framy.asterfield.dev/ ":   "https://framy.asterfield.dev",
		"https://framy.asterfield.dev:8443": "https://framy.asterfield.dev:8443",
		"http://localhost:8080":             "http://localhost:8080",
		"http://127.0.0.1:8080/":            "http://127.0.0.1:8080",
		"http://[::1]:8080":                 "http://[::1]:8080",
	} {
		if got, err := ParseSiteURL(in); err != nil || got != want {
			t.Errorf("ParseSiteURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "framy.asterfield.dev", "ftp://framy.asterfield.dev", "http://framy.asterfield.dev", "https://framy.asterfield.dev/app",
		"https://framy.asterfield.dev?x=1", "https://framy.asterfield.dev#x", "https://user:pass@framy.asterfield.dev", "https://", "//framy.asterfield.dev",
	} {
		if got, err := ParseSiteURL(in); err == nil {
			t.Errorf("ParseSiteURL(%q) = %q, want an error", in, got)
		}
	}
}
