// SPDX-License-Identifier: Apache-2.0
package pathenv

import (
	"strings"
	"testing"
)

func TestHint(t *testing.T) {
	for _, tc := range []struct{ goos, shell, home, dir, want string }{
		{"darwin", "/bin/zsh", "/Users/ada", "/Users/ada/.local/bin",
			`echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc`},
		{"darwin", "/bin/bash", "/Users/ada", "/Users/ada/.local/bin",
			`echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bash_profile`},
		{"linux", "/usr/bin/bash", "/home/ada", "/opt/framy/bin",
			`echo 'export PATH="/opt/framy/bin:$PATH"' >> ~/.bashrc`},
		{"linux", "", "/home/ada", "/home/ada/it's/bin",
			`echo 'export PATH="$HOME/it'\''s/bin:$PATH"' >> ~/.profile`},
		{"linux", "/usr/bin/fish", "/home/ada", "/home/ada/.local/bin",
			`fish_add_path '/home/ada/.local/bin'`},
		{"windows", "", `C:\Users\ada`, `C:\Users\ada\AppData\Local\Programs\framy`,
			`[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072; irm https://framy.asterfield.dev/install.ps1 | iex`},
	} {
		if got := Hint(tc.goos, tc.shell, tc.home, tc.dir, "https://framy.asterfield.dev"); got != tc.want {
			t.Errorf("%s %s %s:\n got %s\nwant %s", tc.goos, tc.shell, tc.dir, got, tc.want)
		}
	}
}

// TestWindowsHint: on Windows the hint is the installer from the CLI's own
// server, never a rewrite of the Path that would freeze its %VAR% entries.
func TestWindowsHint(t *testing.T) {
	for server, want := range map[string]string{
		"https://framy.asterfield.dev": "irm https://framy.asterfield.dev/install.ps1 | iex",
		"http://localhost:8080/":       "irm http://localhost:8080/install.ps1 | iex",
		"https://staging.example":      "irm https://staging.example/install.ps1 | iex",
	} {
		got := Hint("windows", "", `C:\Users\ada`, `D:\tools\framy`, server)
		if !strings.HasPrefix(got, "[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072; ") ||
			!strings.HasSuffix(got, want) {
			t.Errorf("%s: %s", server, got)
		}
		for _, bad := range []string{"Environment]::", "setx", "REG_", "%"} {
			if strings.Contains(got, bad) {
				t.Errorf("%s: the hint has %q: %s", server, bad, got)
			}
		}
	}
}
