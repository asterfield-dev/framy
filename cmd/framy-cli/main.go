// SPDX-License-Identifier: Apache-2.0

// Command framy-cli builds framy, the command line program of framy for AI
// agents (docs/agents.md):
//
//	go build -o framy ./cmd/framy-cli
//
// A release sets the version as the server's build does:
//
//	-ldflags "-X main.version=v0.1.0-alpha.12 -X main.commit=<sha> -X main.date=<time>"
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/asterfield-dev/framy/internal/cli"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Main(ctx, cli.OSEnv(cli.Build{Version: version, Commit: commit, Date: date}))
	stop()
	os.Exit(code)
}
