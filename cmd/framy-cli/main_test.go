// SPDX-License-Identifier: Apache-2.0
package main

import (
	"os/exec"
	"strings"
	"testing"
)

// TestImportsNothingOfTheServer keeps the CLI a small binary that builds
// for every platform: it may import internal/agentapi and its own
// packages, and nothing else of the server, which brings the database, the
// queue, Chrome and esbuild with it (docs/agents.md, Pieces).
func TestImportsNothingOfTheServer(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("go is not in PATH: %v", err)
	}
	out, err := exec.Command(gobin, "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list -deps: %v", err)
	}
	const module = "github.com/asterfield-dev/framy/"
	allowed := []string{module + "cmd/framy-cli", module + "internal/agentapi", module + "internal/cli"}
	forbidden := []string{
		"github.com/jackc/pgx",
		"github.com/riverqueue/river",
		"github.com/chromedp",
		"github.com/evanw/esbuild",
	}
	var deps []string
	for _, p := range strings.Fields(string(out)) {
		deps = append(deps, p)
		for _, f := range forbidden {
			if strings.HasPrefix(p, f) {
				t.Errorf("the CLI imports %s", p)
			}
		}
		if !strings.HasPrefix(p, module) {
			continue
		}
		ok := false
		for _, a := range allowed {
			if p == a || strings.HasPrefix(p, a+"/") {
				ok = true
			}
		}
		if !ok {
			t.Errorf("the CLI imports %s, a package of the server", p)
		}
	}
	if len(deps) == 0 {
		t.Fatal("go list -deps listed nothing")
	}
}
