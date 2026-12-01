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
// writes, compares or keys a hint on is a constant of internal/agentapi,
// never a literal, so agentapi's test sees each one in the exit table
// (docs/agents.md, Output). It looks at fail's first argument, IsCode's
// code, a Code field set, a comparison with a code (x.Code or a variable
// named code) on either side, and the cases of a switch on one.
func TestCodesAreConstants(t *testing.T) {
	fset := token.NewFileSet()
	found := 0
	// literal is a string literal other than "", which is no code: a test
	// that a code is there is not one of a code.
	literal := func(e ast.Expr) bool {
		lit, ok := e.(*ast.BasicLit)
		return ok && lit.Kind == token.STRING && lit.Value != `""` && lit.Value != "``"
	}
	// isCode is an expression that holds an error code.
	isCode := func(e ast.Expr) bool {
		switch e := e.(type) {
		case *ast.SelectorExpr:
			return e.Sel.Name == "Code"
		case *ast.Ident:
			return e.Name == "code"
		}
		return false
	}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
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
					if isCode(l) && i < len(n.Rhs) && literal(n.Rhs[i]) {
						bad(n, "a code set")
					}
				}
			case *ast.BinaryExpr:
				if n.Op == token.EQL || n.Op == token.NEQ {
					if isCode(n.X) || isCode(n.Y) {
						found++
						if literal(n.X) || literal(n.Y) {
							bad(n, "a code compared")
						}
					}
				}
			case *ast.SwitchStmt:
				if n.Tag == nil || !isCode(n.Tag) {
					return true
				}
				for _, s := range n.Body.List {
					for _, e := range s.(*ast.CaseClause).List {
						found++
						if literal(e) {
							bad(e, "a case of a switch on a code")
						}
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 40 {
		t.Fatalf("found %d codes; the test no longer reads the sources", found)
	}
}
