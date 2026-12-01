// SPDX-License-Identifier: Apache-2.0
package config

import (
	"errors"
	"io/fs"
	"time"
)

// Credentials is credentials.json: a token for each server the CLI signed
// in to, by the server's address. A token goes only to the server that
// gave it, so FRAMY_URL pointed elsewhere finds no token rather than
// sending this one to a stranger.
type Credentials struct {
	Servers map[string]Login `json:"servers"`
}

// Login is one server's token.
type Login struct {
	Token   string    `json:"token"`
	UserID  int64     `json:"user_id,omitempty"`
	Label   string    `json:"label,omitempty"`
	SavedAt time.Time `json:"saved_at"`
}

// LoadCredentials reads the token file. A missing file is no credentials;
// a file others can read is a *LooseError, and its token is not used.
func LoadCredentials(path string) (*Credentials, error) { return loadCredentials(path, true) }

// LoadCredentialsAnyway reads the token file even when others can read it:
// for framy logout, which ends the session and removes the token.
func LoadCredentialsAnyway(path string) (*Credentials, error) { return loadCredentials(path, false) }

func loadCredentials(path string, check bool) (*Credentials, error) {
	var c Credentials
	if err := readPrivateJSON(path, &c, check); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return &Credentials{Servers: map[string]Login{}}, nil
		}
		return nil, err
	}
	if c.Servers == nil {
		c.Servers = map[string]Login{}
	}
	return &c, nil
}

// Save writes the token file with mode 0600, or removes it when it holds no
// token.
func (c *Credentials) Save(path string) error {
	if len(c.Servers) == 0 {
		return remove(path)
	}
	return writeJSON(path, c, 0o600)
}
