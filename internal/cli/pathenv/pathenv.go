// SPDX-License-Identifier: Apache-2.0

// Package pathenv says how to put a folder on the PATH of every new shell of
// the person, and of nobody else: framy doctor's hint, and the installer's
// last words when ~/.local/bin is not on PATH. It imports nothing of framy.
package pathenv

import (
	"path"
	"strings"
)

// Hint is the one command that adds dir to the person's PATH for good:
//
//   - Windows: the user's own Path, through PowerShell. setx would cut the
//     value at 1024 characters and copy the machine's Path into the user's.
//   - fish: fish_add_path, which keeps it in a universal variable.
//   - zsh, bash and any other shell: an export line appended to the shell's
//     profile (~/.zshrc; ~/.bashrc, or ~/.bash_profile on macOS; else
//     ~/.profile). "export PATH=" alone would last only for that shell.
//
// shell is $SHELL, home the person's home folder; a dir inside home is
// written as $HOME/..., so the line stays right if home moves.
func Hint(goos, shell, home, dir string) string {
	if goos == "windows" {
		d := strings.ReplaceAll(dir, "'", "''")
		return `powershell -NoProfile -Command "[Environment]::SetEnvironmentVariable('Path', [Environment]::GetEnvironmentVariable('Path', 'User') + ';` + d + `', 'User')"`
	}
	name := path.Base(shell)
	if name == "fish" {
		return "fish_add_path " + shQuote(dir)
	}
	expr := dir
	if home != "" && strings.HasPrefix(dir, strings.TrimRight(home, "/")+"/") {
		expr = "$HOME/" + strings.TrimPrefix(dir, strings.TrimRight(home, "/")+"/")
	}
	line := `export PATH="` + strings.NewReplacer(`"`, `\"`, "`", "\\`").Replace(expr) + `:$PATH"`
	return "echo " + shQuote(line) + " >> " + Profile(goos, shell)
}

// Profile is the file a login or interactive shell of that kind reads, as
// a path from ~.
func Profile(goos, shell string) string {
	switch path.Base(shell) {
	case "zsh":
		return "~/.zshrc"
	case "bash":
		if goos == "darwin" {
			return "~/.bash_profile"
		}
		return "~/.bashrc"
	}
	return "~/.profile"
}

// shQuote quotes s for a POSIX shell.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
