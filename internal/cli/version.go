// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"runtime"
)

var versionCmd = &Command{
	Name:    "version",
	Summary: "Print the CLI's version",
	Usage:   "framy version",
	Example: "framy version --json",
	Repeat:  true,
	Setup: func(fs *flag.FlagSet) Runner {
		return func(ctx context.Context, x *Exec) (any, error) {
			b := x.Env.Build
			return versionOut{Version: b.Version, Commit: b.Commit, Date: b.Date, OS: x.Env.GOOS, Arch: x.Env.GOARCH, Go: runtime.Version()}, nil
		}
	},
}

type versionOut struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
	Date    string `json:"date,omitempty"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Go      string `json:"go"`
}

func (v versionOut) writeText(w io.Writer) {
	fmt.Fprintf(w, "framy %s (%s/%s)\n", v.Version, v.OS, v.Arch)
}
