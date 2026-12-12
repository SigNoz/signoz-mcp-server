package tools

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Some clients send every scalar argument as a string. A handler that asserts
// args["limit"].(float64) or args["active"].(bool) rejects "50" or "true" even
// when the schema advertises the string form, so scalar arguments go through
// looseInt, parseLimit, parseBoolArg, or an intOrString/boolOrString field.
// This catches the direct assertion only, not a type switch, an intermediate
// variable, or a typed struct that decodes a plain bool or int.
func TestHandlersReadScalarArgumentsThroughLooseParsers(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("list handler sources: %v (%d files)", err, len(files))
	}
	argumentMaps := []string{"args", "arguments", "rawArgs"}
	scalarTypes := []string{"float64", "float32", "int", "int64", "bool"}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			assert, ok := n.(*ast.TypeAssertExpr)
			if !ok || assert.Type == nil {
				return true
			}
			typ, ok := assert.Type.(*ast.Ident)
			if !ok || !slices.Contains(scalarTypes, typ.Name) {
				return true
			}
			index, ok := assert.X.(*ast.IndexExpr)
			if !ok {
				return true
			}
			fromArguments := false
			switch m := index.X.(type) {
			case *ast.Ident:
				fromArguments = slices.Contains(argumentMaps, m.Name)
			case *ast.CallExpr:
				if sel, ok := m.Fun.(*ast.SelectorExpr); ok {
					fromArguments = sel.Sel.Name == "GetArguments"
				}
			}
			if fromArguments {
				t.Errorf("%s: tool argument asserted as %s; read it with looseInt, parseLimit, or parseBoolArg so its string form is accepted too",
					fset.Position(assert.Pos()), typ.Name)
			}
			return true
		})
	}
}
