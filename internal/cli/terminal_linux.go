// SPDX-License-Identifier: Apache-2.0

//go:build aix || linux || solaris || zos

package cli

import "golang.org/x/sys/unix"

const ioctlReadTermios = unix.TCGETS
