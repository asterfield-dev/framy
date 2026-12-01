// SPDX-License-Identifier: Apache-2.0
package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// storedKey is one Idempotency-Key in the keys folder, in a file named by
// the hash of the request it was made for.
type storedKey struct {
	Key       string    `json:"key"`
	CreatedAt time.Time `json:"created_at"`
}

// IdempotencyKey is the key for the request whose hash is hash: the one
// kept in dir when it is younger than life, else a new one from newKey,
// kept there from now. Keys older than life are deleted on the way. The
// file holds no secret, but its name comes from a prompt, so the folder is
// private. A key that cannot be kept is still returned, with the error.
func IdempotencyKey(dir, hash string, now time.Time, life time.Duration, newKey func() string) (key, file string, err error) {
	file = filepath.Join(dir, hash+".json")
	var k storedKey
	if b, err := os.ReadFile(file); err == nil && json.Unmarshal(b, &k) == nil && k.Key != "" &&
		!now.Before(k.CreatedAt) && now.Sub(k.CreatedAt) < life {
		return k.Key, file, nil
	}
	pruneKeys(dir, now, life)
	k = storedKey{Key: newKey(), CreatedAt: now.UTC()}
	return k.Key, file, writeJSON(file, k, 0o600)
}

// ForgetKey deletes a kept key: the request it was for was refused, so
// nothing started.
func ForgetKey(file string) error { return remove(file) }

func pruneKeys(dir string, now time.Time, life time.Duration) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) || err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		var k storedKey
		b, err := os.ReadFile(p)
		if err != nil || json.Unmarshal(b, &k) != nil || now.Sub(k.CreatedAt) >= life || now.Before(k.CreatedAt) {
			_ = os.Remove(p)
		}
	}
}
