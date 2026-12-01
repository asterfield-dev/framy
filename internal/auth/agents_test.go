// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/asterfield-dev/framy/internal/agentapi"
)

// routesIn reads the patterns of every Handle and HandleFunc call with a
// literal pattern in a Go file of the module.
func routesIn(t *testing.T, file string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "..", file), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || (sel.Sel.Name != "Handle" && sel.Sel.Name != "HandleFunc") {
			return true
		}
		if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
			p, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, p)
		}
		return true
	})
	if len(out) == 0 {
		t.Fatalf("no routes in %s", file)
	}
	return out
}

var wildcard = regexp.MustCompile(`\{[^}]*\}`)

// TestEveryOtherRouteRefusesACLIToken goes through the routes the site
// registers and sends each a CLI's token: those of agentapi.CLIRoutes go on
// to the route, every other one is answered 403 not_for_agents by the gate.
func TestEveryOtherRouteRefusesACLIToken(t *testing.T) {
	var routes []string
	for _, f := range []string{"internal/api/api.go", "internal/auth/auth.go", "internal/web/app.go"} {
		routes = append(routes, routesIn(t, f)...)
	}
	tok, _, err := newCLIToken()
	if err != nil {
		t.Fatal(err)
	}
	allowed := 0
	for _, p := range routes {
		method, path, ok := strings.Cut(p, " ")
		if !ok {
			method, path = http.MethodGet, p
		}
		path = strings.ReplaceAll(path, "{$}", "")
		path = wildcard.ReplaceAllString(path, "x1")
		r := httptest.NewRequest(method, "https://framy.test"+path, nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		refused := Gate(w, r)
		want := !slices.Contains(agentapi.CLIRoutes, p)
		if !want {
			allowed++
		}
		if refused != want {
			t.Errorf("%s: refused %v", p, refused)
			continue
		}
		if refused && (w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"`+agentapi.ErrNotForAgents+`"`)) {
			t.Errorf("%s: %d %s", p, w.Code, w.Body)
		}
	}
	// Every route of the list but the agent API's, which is not served
	// yet, is among those registered.
	if allowed != len(agentapi.CLIRoutes)-1 {
		t.Errorf("%d of the CLI's routes found among those registered", allowed)
	}

	// Without a token, or with another one, the gate lets every route by.
	for _, auth := range []string{"", "Bearer " + strings.Repeat("A", 43), "Bearer fy", "Bearer fy_" + strings.Repeat("A", 40)} {
		r := httptest.NewRequest(http.MethodGet, "https://framy.test/api/me", nil)
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		if Gate(httptest.NewRecorder(), r) {
			t.Errorf("%q refused", auth)
		}
	}
}
