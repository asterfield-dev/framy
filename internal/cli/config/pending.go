// SPDX-License-Identifier: Apache-2.0
package config

import (
	"errors"
	"io/fs"
	"time"
)

// Pending is a sign-in the person has not answered yet. A `framy login`
// that ends before the answer leaves one, and the next `framy login` for
// the same server waits on it instead of asking for a new code, so an agent
// whose commands may last a minute or two can give the person the link and
// come back.
//
// The device code is as good as the token once the person approves it, so
// the file is kept as private as the token file.
type Pending struct {
	Server                  string `json:"server"`
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	Label                   string `json:"label"`
	Interval                int    `json:"interval"`
	// PolledAt is the last poll, or when the code was made: the next poll,
	// from any framy login, waits Interval from it.
	PolledAt  time.Time `json:"polled_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// LoadPending reads the pending sign-in, nil when there is none. A file
// others can read is a *LooseError.
func LoadPending(path string) (*Pending, error) {
	var p Pending
	if err := readPrivateJSON(path, &p, true); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return &p, nil
}

// SavePending writes the pending sign-in with mode 0600.
func SavePending(path string, p *Pending) error { return writeJSON(path, p, 0o600) }

// RemovePending forgets the pending sign-in.
func RemovePending(path string) error { return remove(path) }
