// SPDX-License-Identifier: Apache-2.0

// Package pathenv says how to put a folder on the PATH of every new shell of
// the person, and of nobody else: framy doctor's hint, and the installer's
// last words when ~/.local/bin is not on PATH. It imports nothing of framy.
package pathenv

import (
	"fmt"
	"path"
	"strings"
)

// Hint is the one command that adds dir to the person's PATH for good:
//
//   - Windows: framy's installer again, from server, which adds its folder
//     to the user's own Path safely. Never PowerShell's
//     [Environment]::GetEnvironmentVariable and SetEnvironmentVariable
//     round trip, which expands the %VAR% entries and writes the user Path
//     back as REG_SZ, freezing %USERPROFILE%, %JAVA_HOME% and the like;
//     never setx, which cuts the value at 1024 characters.
//   - fish: fish_add_path, which keeps it in a universal variable.
//   - zsh, bash and any other shell: an export line appended to the shell's
//     profile (~/.zshrc; ~/.bashrc, or ~/.bash_profile on macOS; else
//     ~/.profile). "export PATH=" alone would last only for that shell.
//     install.sh prints this line word for word.
//
// shell is $SHELL, home the person's home folder; a dir inside home is
// written as $HOME/..., so the line stays right if home moves. server is
// the CLI's server URL, which serves the installer.
func Hint(goos, shell, home, dir, server string) string {
	if goos == "windows" {
		return WindowsInstall(server)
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

// windowsInstall is the PowerShell line that runs framy's installer from
// a server: TLS 1.2 on for Windows PowerShell 5.1, then install.ps1.
//
// TODO(#90): use the installer's own constant once #90 is on this base.
const windowsInstall = "[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072; irm %s/install.ps1 | iex"

// WindowsInstall is the line that installs framy on Windows from server,
// or puts it back on the user's Path.
func WindowsInstall(server string) string {
	return fmt.Sprintf(windowsInstall, strings.TrimRight(server, "/"))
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
