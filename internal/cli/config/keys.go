// SPDX-License-Identifier: Apache-2.0
package config

import (
	"encoding/json"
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

// KeptKey is the key kept in dir for the request whose hash is hash, and
// when it was made, when one younger than life is there. Keys older than
// life are deleted on the way.
func KeptKey(dir, hash string, now time.Time, life time.Duration) (key string, made time.Time, ok bool) {
	pruneKeys(dir, now, life)
	var k storedKey
	b, err := os.ReadFile(keyFile(dir, hash))
	if err != nil || json.Unmarshal(b, &k) != nil || k.Key == "" || now.Before(k.CreatedAt) || now.Sub(k.CreatedAt) >= life {
		return "", time.Time{}, false
	}
	return k.Key, k.CreatedAt, true
}

// KeepKey keeps key, made at made, for the request whose hash is hash: no
// answer to it was read, so the server may have started it. The file holds
// no secret, but its name comes from a prompt, so the folder is private.
func KeepKey(dir, hash, key string, made time.Time) error {
	return writeJSON(keyFile(dir, hash), storedKey{Key: key, CreatedAt: made.UTC()}, 0o600)
}

// ForgetKey deletes the key kept for the request whose hash is hash: an
// answer to it was read, so its outcome is known.
func ForgetKey(dir, hash string) error { return remove(keyFile(dir, hash)) }

func keyFile(dir, hash string) string { return filepath.Join(dir, hash+".json") }

func pruneKeys(dir string, now time.Time, life time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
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
