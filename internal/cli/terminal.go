// SPDX-License-Identifier: Apache-2.0
package cli

import "os"

// isTerminal says f is a terminal, which a person reads or types into. A
// pipe, a file or /dev/null, which is what an agent's command has, is not:
// the check asks the terminal driver (isatty), not whether f is a
// character device, as /dev/null is one too.
func isTerminal(f *os.File) bool {
	rc, err := f.SyscallConn()
	if err != nil {
		return false
	}
	tty := false
	if err := rc.Control(func(fd uintptr) { tty = fdIsTerminal(fd) }); err != nil {
		return false
	}
	return tty
}
