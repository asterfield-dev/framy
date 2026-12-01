// SPDX-License-Identifier: Apache-2.0
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// The inspect gate's record (docs/agents.md, Inspect before a run): the
// version of every model card the CLI printed whole on this machine, one
// file per server and model,
//
//	<dir>/<hash of the server's address>/<hash of the model's id>.json
//
// under the cache folder's seen, and under the fallback folder's when the
// cache folder cannot be written. Each file is written whole and at once
// (a temporary file renamed over it), and no two models share one, so CLIs
// that record at the same time lose nothing and need no lock.
//
// The record is the CLI's to lose. A missing, unreadable or corrupt file is
// no record, which costs one more inspect_first and nothing else.

// SeenCard is one model's card as it was printed.
type SeenCard struct {
	// Model is the card's full id; never a short id, which the overlay can
	// give to another model.
	Model       string    `json:"model"`
	CardVersion string    `json:"card_version"`
	SeenAt      time.Time `json:"seen_at"`
}

// SeenFile is the file of model's record on server under dir.
func SeenFile(dir, server, model string) string {
	return filepath.Join(dir, hashName(server), hashName(model)+".json")
}

// hashName is a file name for any text: an id's slash, a server's colon or
// a name too long for the file system never reach the path.
func hashName(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:16])
}

// LookupSeen finds the card printed for model (a full id) on server in
// dirs: the newest record of those the folders hold.
func LookupSeen(dirs []string, server, model string) (SeenCard, bool) {
	var best SeenCard
	found := false
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		var c SeenCard
		b, err := os.ReadFile(SeenFile(dir, server, model))
		if err != nil || json.Unmarshal(b, &c) != nil || c.Model != model || c.CardVersion == "" {
			continue
		}
		if !found || c.SeenAt.After(best.SeenAt) {
			best, found = c, true
		}
	}
	return best, found
}

// RecordSeen writes the record of a card printed for server under dir. A
// card without an id or a version is never recorded.
func RecordSeen(dir, server string, c SeenCard) error {
	s, err := StageSeen(dir, server, c)
	if err != nil {
		return err
	}
	return s.Commit()
}

// StagedSeen is a record written aside and not yet in place, so no lookup
// finds it: the gate writes the record of the card it refuses a run with
// before the refusal is written, which tells whether it can be recorded at
// all, and puts it in place only once the refusal reached stdout.
type StagedSeen struct{ tmp, path string }

// StageSeen writes the record of a card printed for server aside under
// dir; Commit puts it in place, Discard drops it.
func StageSeen(dir, server string, c SeenCard) (*StagedSeen, error) {
	if c.Model == "" || c.CardVersion == "" {
		return nil, errors.New("a card without an id or a version cannot be recorded")
	}
	c.SeenAt = c.SeenAt.UTC()
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	path := SeenFile(dir, server, c.Model)
	tmp, err := stageFile(path, append(data, '\n'), 0o600)
	if err != nil {
		return nil, err
	}
	return &StagedSeen{tmp: tmp, path: path}, nil
}

// Commit puts the record in place, at once, over any older one.
func (s *StagedSeen) Commit() error { return commitFile(s.tmp, s.path) }

// Discard drops the record; the older one, if any, stays.
func (s *StagedSeen) Discard() { _ = os.Remove(s.tmp) }

// FallbackDir is the folder of the CLI's own in the temp folder, for
// records that cannot go in the cache folder (no $HOME in a sandbox, a
// cache folder that cannot be written). The temp folder is shared, so the
// folder is 0700 and refused when it is a symlink or not this user's.
// tmp is the temp folder ($TMPDIR, %TEMP%), os.TempDir() when empty; create
// creates the folder when it is not there.
func FallbackDir(tmp string, create bool) (string, error) {
	if tmp == "" {
		tmp = os.TempDir()
	}
	dir := filepath.Join(tmp, "framy"+userSuffix())
	if create {
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	info, err := os.Lstat(dir)
	switch {
	case err != nil:
		return "", err
	case info.Mode()&fs.ModeSymlink != 0:
		return "", fmt.Errorf("%s is a symlink", dir)
	case !info.IsDir():
		return "", fmt.Errorf("%s is not a folder", dir)
	case !ownedByMe(info):
		return "", fmt.Errorf("%s belongs to another user", dir)
	}
	if create && info.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return "", err
		}
	}
	return dir, nil
}
