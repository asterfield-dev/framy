// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package config

import "io/fs"

// userSuffix is empty off Unix: Windows gives each user a temp folder of
// their own.
func userSuffix() string { return "" }

// ownedByMe is true off Unix, where the temp folder is the user's own.
func ownedByMe(fs.FileInfo) bool { return true }
