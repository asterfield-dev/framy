// SPDX-License-Identifier: Apache-2.0
package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// TestCodesAreConstants reads the CLI's sources: every error code it
// writes or keys a hint on is a constant of internal/agentapi, never a
// literal, so agentapi's test sees each one in the exit table
// (docs/agents.md, Output). It looks at fail's first argument, a Code field
// or IsCode's code given as a string, and the cases of hintFor.
func TestCodesAreConstants(t *testing.T) {
	fset := token.NewFileSet()
	found := 0
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		literal := func(e ast.Expr) bool {
			lit, ok := e.(*ast.BasicLit)
			return ok && lit.Kind == token.STRING
		}
		bad := func(n ast.Node, what string) {
			t.Errorf("%s: %s is a string literal; declare the code in internal/agentapi", fset.Position(n.Pos()), what)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				name := ""
				switch fn := n.Fun.(type) {
				case *ast.Ident:
					name = fn.Name
				case *ast.SelectorExpr:
					name = fn.Sel.Name
				}
				switch {
				case name == "fail" && len(n.Args) > 0:
					found++
					if literal(n.Args[0]) {
						bad(n, "fail's code")
					}
				case name == "IsCode" && len(n.Args) > 1 && literal(n.Args[1]):
					bad(n, "IsCode's code")
				}
			case *ast.KeyValueExpr:
				if k, ok := n.Key.(*ast.Ident); ok && k.Name == "Code" && literal(n.Value) {
					bad(n, "a Code field")
				}
			case *ast.AssignStmt:
				for i, l := range n.Lhs {
					if s, ok := l.(*ast.SelectorExpr); ok && s.Sel.Name == "Code" && i < len(n.Rhs) && literal(n.Rhs[i]) {
						bad(n, "a Code field")
					}
				}
			case *ast.FuncDecl:
				if n.Name.Name != "hintFor" {
					return true
				}
				ast.Inspect(n.Body, func(m ast.Node) bool {
					if cc, ok := m.(*ast.CaseClause); ok {
						for _, e := range cc.List {
							found++
							if literal(e) {
								bad(e, "a case of hintFor")
							}
						}
					}
					return true
				})
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 20 {
		t.Fatalf("found %d codes; the test no longer reads the sources", found)
	}
}
