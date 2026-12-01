// SPDX-License-Identifier: Apache-2.0
package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// targets are the platforms the CLI is released for (docs/agents.md,
// Install and updates). A file built only for one of them counts too.
var targets = []string{"darwin/arm64", "darwin/amd64", "linux/amd64", "linux/arm64", "windows/amd64"}

// TestImportsNothingOfTheServer keeps the CLI a small binary that builds
// for every platform: it may import internal/agentapi, the skill it carries
// (skill/framy, which imports nothing) and its own packages, and nothing
// else of the server, which brings the database, the
// queue, Chrome and esbuild with it (docs/agents.md, Pieces).
func TestImportsNothingOfTheServer(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("go is not in PATH: %v", err)
	}
	for _, target := range targets {
		goos, goarch, _ := strings.Cut(target, "/")
		cmd := exec.Command(gobin, "list", "-deps", ".")
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go list -deps for %s: %v", target, err)
		}
		checkImports(t, target, out)
	}
}

func checkImports(t *testing.T, target string, out []byte) {
	t.Helper()
	const module = "github.com/asterfield-dev/framy/"
	allowed := []string{module + "cmd/framy-cli", module + "internal/agentapi", module + "internal/cli", module + "skill/framy"}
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
				t.Errorf("%s: the CLI imports %s", target, p)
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
			t.Errorf("%s: the CLI imports %s, a package of the server", target, p)
		}
	}
	if len(deps) == 0 {
		t.Fatalf("%s: go list -deps listed nothing", target)
	}
}
