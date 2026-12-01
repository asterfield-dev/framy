// SPDX-License-Identifier: Apache-2.0
package pathenv

import "testing"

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
			`powershell -NoProfile -Command "[Environment]::SetEnvironmentVariable('Path', [Environment]::GetEnvironmentVariable('Path', 'User') + ';C:\Users\ada\AppData\Local\Programs\framy', 'User')"`},
	} {
		if got := Hint(tc.goos, tc.shell, tc.home, tc.dir); got != tc.want {
			t.Errorf("%s %s %s:\n got %s\nwant %s", tc.goos, tc.shell, tc.dir, got, tc.want)
		}
	}
}
