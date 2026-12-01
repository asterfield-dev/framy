// SPDX-License-Identifier: Apache-2.0

// Package shellarg quotes the arguments of a command the CLI gives as a hint
// (the same command again after exit 6, 7 or 8, a fix to run), for the shell
// of the system the hint is read on: a POSIX shell on Unix, PowerShell on
// Windows. It is the one quoting function of the CLI.
package shellarg

import "strings"

// Quote quotes s for the shell of goos when it needs it.
func Quote(goos, s string) string {
	if goos == "windows" {
		return powerShell(s)
	}
	return posix(s)
}

// Join quotes each argument and joins them with spaces.
func Join(goos string, args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = Quote(goos, a)
	}
	return strings.Join(q, " ")
}

// posix leaves a word of letters, digits and / . _ - : = @ , + % as it
// is, and puts anything else in single quotes, where only ' needs care:
// it ends the quotes, is escaped, and opens them again.
func posix(s string) string {
	if safe(s, "/._-:=@,+%") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// powerShell leaves a word of letters, digits and / . _ - : = + as it is;
// PowerShell reads , as a list and @ as splatting, so those are quoted. In
// single quotes nothing is expanded, and a single quote, straight or
// curly, which PowerShell takes as one too, is written twice. A bare --
// is quoted as well: some versions of PowerShell may take it as their own
// end of parameters and not pass it on, and '--' reaches the command as
// -- in every version.
func powerShell(s string) string {
	if s != "--" && safe(s, "/._-:=+") {
		return s
	}
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		switch r {
		case '\'', '‘', '’', '‚', '‛':
			b.WriteRune(r)
		}
		b.WriteRune(r)
	}
	b.WriteByte('\'')
	return b.String()
}

func safe(s, punct string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(punct, r)) {
			return false
		}
	}
	return true
}
