// SPDX-License-Identifier: Apache-2.0
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/asterfield-dev/framy/internal/cli/shellarg"
)

// LooseError is a private file that others than its owner may read. The
// CLI refuses it as the server refuses a loose KEK: a token anyone on the
// machine can read is a token anyone on the machine can use.
type LooseError struct {
	Path string
	Mode fs.FileMode
}

func (e *LooseError) Error() string {
	return fmt.Sprintf("%s can be read by others (mode %#o); only its owner may read it", e.Path, e.Mode.Perm())
}

// Fix is the command that makes the file private again.
func (e *LooseError) Fix() string { return "chmod 600 " + shellarg.Quote(runtime.GOOS, e.Path) }

// checkPrivate refuses a file group or others can read or write. Windows
// keeps access in ACLs, which the mode bits Go reports do not show, so the
// check is off there; the file lives under the person's own %APPDATA%.
func checkPrivate(path string, info fs.FileInfo) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	if info.Mode().Perm()&0o077 != 0 {
		return &LooseError{Path: path, Mode: info.Mode()}
	}
	return nil
}

// readPrivateJSON reads a file only its owner may read into v; check false
// reads it whoever may. A missing file is fs.ErrNotExist.
func readPrivateJSON(path string, v any, check bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if check {
		if err := checkPrivate(path, info); err != nil {
			return err
		}
	}
	if err := json.NewDecoder(f).Decode(v); err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	return nil
}

// writeFile replaces path with data at once: a reader sees the old file or
// the new one, never half of it, and a crash leaves the old one. The folder
// is made private when it is made.
func writeFile(path string, data []byte, perm fs.FileMode) error {
	tmp, err := stageFile(path, data, perm)
	if err != nil {
		return err
	}
	return commitFile(tmp, path)
}

// stageFile writes data to a temporary file beside path, which
// commitFile puts in place; nothing reads it until then.
func stageFile(path string, data []byte, perm fs.FileMode) (tmp string, err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return "", err
	}
	tmp = f.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	// CreateTemp makes the file 0600; a public file is widened after.
	if err := f.Chmod(perm); err != nil && runtime.GOOS != "windows" {
		f.Close()
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return tmp, nil
}

// commitFile renames a staged file over path; on failure the staged file
// is removed.
func commitFile(tmp, path string) error {
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func writeJSON(path string, v any, perm fs.FileMode) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, append(data, '\n'), perm)
}

// remove deletes path; a file already gone is not an error.
func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
