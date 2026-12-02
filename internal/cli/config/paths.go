// SPDX-License-Identifier: Apache-2.0

// Package config holds the framy CLI's own files: where they live, the token
// file, the settings of config.json, the pending sign-in and the cache.
package config

import (
	"errors"
	"path/filepath"
)

// Paths are the two folders of the CLI's files.
type Paths struct {
	// Config holds credentials.json and config.json.
	Config string
	// Cache holds what the CLI can lose: the inspect gate's record of the
	// cards shown and a sign-in that waits for the person.
	Cache string
}

// DefaultPaths are the folders docs/agents.md names: ~/.config/framy and
// ~/.cache/framy, under XDG_CONFIG_HOME and XDG_CACHE_HOME when they are
// set, and %APPDATA%\framy and %LOCALAPPDATA%\framy on Windows. This is
// os.UserConfigDir and os.UserCacheDir except on macOS, where those give
// ~/Library: the contract, the skill and the person all look in ~/.config,
// as they do for most command line tools.
func DefaultPaths(goos string, getenv func(string) string, home string) (Paths, error) {
	if goos == "windows" {
		cfg, cache := getenv("APPDATA"), getenv("LOCALAPPDATA")
		if cfg == "" || cache == "" {
			return Paths{}, errors.New("%APPDATA% or %LOCALAPPDATA% is not set")
		}
		return Paths{Config: filepath.Join(cfg, "framy"), Cache: filepath.Join(cache, "framy")}, nil
	}
	pick := func(env, fallback string) (string, error) {
		if d := getenv(env); d != "" && filepath.IsAbs(d) {
			return filepath.Join(d, "framy"), nil
		}
		if home == "" {
			return "", errors.New("$HOME is not set")
		}
		return filepath.Join(home, fallback, "framy"), nil
	}
	cfg, err := pick("XDG_CONFIG_HOME", ".config")
	if err != nil {
		return Paths{}, err
	}
	cache, err := pick("XDG_CACHE_HOME", ".cache")
	if err != nil {
		return Paths{}, err
	}
	return Paths{Config: cfg, Cache: cache}, nil
}

// Credentials is the token file.
func (p Paths) Credentials() string { return filepath.Join(p.Config, "credentials.json") }

// Settings is config.json.
func (p Paths) Settings() string { return filepath.Join(p.Config, "config.json") }

// Seen is the folder of the inspect gate's record of the cards shown on
// this machine (docs/agents.md, Inspect before a run; config.SeenCard).
func (p Paths) Seen() string { return Seen(p.Cache) }

// Seen is the folder of the inspect gate's record under a cache folder or
// the fallback folder.
func Seen(dir string) string { return filepath.Join(dir, "seen") }

// PendingLogin is a sign-in started and not yet answered.
func (p Paths) PendingLogin() string { return filepath.Join(p.Cache, "login.json") }

// Keys holds the Idempotency-Keys of recent requests that start something.
func (p Paths) Keys() string { return filepath.Join(p.Cache, "keys") }

// Shown holds what recent dry runs showed: the payer and the price a run
// of the same command sends as shown.
func (p Paths) Shown() string { return filepath.Join(p.Cache, "shown") }
