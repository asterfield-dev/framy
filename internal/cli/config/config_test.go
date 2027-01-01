// SPDX-License-Identifier: Apache-2.0
package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/cli/shellarg"
)

func TestDefaultPaths(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	for _, tc := range []struct {
		goos                string
		vars                map[string]string
		home, config, cache string
	}{
		{"darwin", nil, "/Users/ada", "/Users/ada/.config/framy", "/Users/ada/.cache/framy"},
		{"linux", nil, "/home/ada", "/home/ada/.config/framy", "/home/ada/.cache/framy"},
		{"linux", map[string]string{"XDG_CONFIG_HOME": "/x/cfg", "XDG_CACHE_HOME": "/x/cache"}, "/home/ada", "/x/cfg/framy", "/x/cache/framy"},
		// A relative XDG folder is ignored, as the XDG spec asks.
		{"linux", map[string]string{"XDG_CONFIG_HOME": "cfg"}, "/home/ada", "/home/ada/.config/framy", "/home/ada/.cache/framy"},
	} {
		p, err := DefaultPaths(tc.goos, env(tc.vars), tc.home)
		if err != nil || p.Config != filepath.FromSlash(tc.config) || p.Cache != filepath.FromSlash(tc.cache) {
			t.Errorf("%s %v: %+v, %v", tc.goos, tc.vars, p, err)
		}
	}
	p, err := DefaultPaths("windows", env(map[string]string{"APPDATA": `C:\Users\ada\AppData\Roaming`, "LOCALAPPDATA": `C:\Users\ada\AppData\Local`}), "")
	if err != nil || !strings.HasSuffix(p.Credentials(), "credentials.json") || !strings.Contains(p.Config, "Roaming") || !strings.Contains(p.Cache, "Local") {
		t.Errorf("windows: %+v, %v", p, err)
	}
	if _, err := DefaultPaths("linux", env(nil), ""); err == nil {
		t.Error("no home and no XDG folders gave paths")
	}
}

func TestCredentialsArePrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps access in ACLs")
	}
	path := filepath.Join(t.TempDir(), "framy", "credentials.json")
	c, err := LoadCredentials(path)
	if err != nil || len(c.Servers) != 0 {
		t.Fatalf("missing file: %+v, %v", c, err)
	}
	c.Servers["https://framy.asterfield.dev"] = Login{Token: "fy_a", UserID: 1}
	if err := c.Save(path); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		info, err := os.Stat(p)
		if err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v; want %#o", p, info.Mode(), err, want)
		}
	}
	c, err = LoadCredentials(path)
	if err != nil || c.Servers["https://framy.asterfield.dev"].Token != "fy_a" {
		t.Fatalf("read back %+v, %v", c, err)
	}

	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	_, err = LoadCredentials(path)
	var loose *LooseError
	if !errors.As(err, &loose) || loose.Path != path || !strings.Contains(loose.Error(), "0640") || loose.Fix() != "chmod 600 "+shellarg.Quote(runtime.GOOS, path) {
		t.Fatalf("a file the group can read: %v", err)
	}
	if c, err := LoadCredentialsAnyway(path); err != nil || c.Servers["https://framy.asterfield.dev"].Token != "fy_a" {
		t.Errorf("LoadCredentialsAnyway: %+v, %v", c, err)
	}

	// Saving makes it private again, and the last token removes the file.
	delete(c.Servers, "https://framy.asterfield.dev")
	if err := c.Save(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("an empty token file is kept: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 0 {
		t.Errorf("left behind %v", entries)
	}
}

func TestSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"pay":"OpenAI","sheet_frames":16,"from_a_newer_cli":[1,2]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Pay() != "openai" || s.SheetFrames() != 16 || s.SheetDensity() != "mid" || s.Out() != "./framy-out" {
		t.Errorf("pay %q frames %d density %q out %q", s.Pay(), s.SheetFrames(), s.SheetDensity(), s.Out())
	}
	for key, bad := range map[string]string{"pay": "card", "sheet_frames": "3", "sheet_density": "max", "out": ""} {
		if _, err := s.Set(key, bad); err == nil {
			t.Errorf("%s took %q", key, bad)
		}
	}
	if _, err := s.Set("color", "red"); err == nil {
		t.Error("an unknown key was set")
	}
	if _, err := s.Set("sheet_frames", " 36 "); err != nil {
		t.Error(err)
	}
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), `"sheet_frames": 36`) || !strings.Contains(string(b), `"from_a_newer_cli"`) {
		t.Errorf("saved %s", b)
	}

	for _, bad := range []string{`{"sheet_frames":"many"}`, `{"pay":"card"}`, `not json`} {
		if err := os.WriteFile(path, []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadSettings(path); err == nil {
			t.Errorf("%s was read", bad)
		}
	}
}

func TestPendingIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps access in ACLs")
	}
	path := filepath.Join(t.TempDir(), "login.json")
	if p, err := LoadPending(path); p != nil || err != nil {
		t.Fatalf("missing file: %+v, %v", p, err)
	}
	if err := SavePending(path, &Pending{Server: "https://framy.asterfield.dev", DeviceCode: "dc"}); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	var loose *LooseError
	if _, err := LoadPending(path); !errors.As(err, &loose) {
		t.Errorf("a loose pending file: %v", err)
	}
	if err := RemovePending(path); err != nil {
		t.Fatal(err)
	}
	if err := RemovePending(path); err != nil {
		t.Errorf("removing twice: %v", err)
	}
}
