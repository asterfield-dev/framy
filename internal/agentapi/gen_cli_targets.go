// SPDX-License-Identifier: Apache-2.0

//go:build ignore

// gen_cli_targets writes cli-targets.txt from agentapi.CLITargets, for the
// Dockerfile and the CI scripts: go generate ./internal/agentapi.
package main

import (
	"log"
	"os"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

func main() {
	if err := os.WriteFile(agentapi.CLITargetsFile, []byte(agentapi.CLITargetsText()), 0o644); err != nil {
		log.Fatal(err)
	}
}
