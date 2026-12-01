// SPDX-License-Identifier: Apache-2.0

//go:build !(aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris || zos || windows)

package cli

// fdIsTerminal: on the other systems the CLI does not tell, and nothing
// is a terminal.
func fdIsTerminal(uintptr) bool { return false }
