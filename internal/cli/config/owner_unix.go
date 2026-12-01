// SPDX-License-Identifier: Apache-2.0

//go:build unix

package config

import (
	"io/fs"
	"os"
	"strconv"
	"syscall"
)

// userSuffix tells the users of a shared temp folder apart: -501.
func userSuffix() string { return "-" + strconv.Itoa(os.Getuid()) }

// ownedByMe says this process's user owns the file.
func ownedByMe(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
