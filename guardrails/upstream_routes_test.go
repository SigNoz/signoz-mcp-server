package guardrails

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// handWrittenRequestHelpers send a request the generated client did not build;
// the value is the index of the URL argument.
var handWrittenRequestHelpers = map[string]int{"doRequest": 2, "doReplaySafePost": 1, "doRequestWithReplayPolicy": 2}

// rawRequestBuilders may build an *http.Request only inside the shared sender.
var rawRequestBuilders = []string{"NewRequest", "NewRequestWithContext"}

// TestGuardrail_HandWrittenUpstreamRoutesAreAllowlisted fails when code in
// internal/client sends SigNoz a request the generated client did not build,
// to a path not in HandWrittenUpstreamRoutes. Each hand-written call must pass
// its URL as s.baseURL+"/api/..." so the path is checked whole; the HTTP
// method is not part of the allowlist.
func TestGuardrail_HandWrittenUpstreamRoutesAreAllowlisted(t *testing.T) {
	fset := token.NewFileSet()
	files, err := filepath.Glob(filepath.Join("..", "internal", "client", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("list internal/client: %v (%d files)", err, len(files))
	}
	var got []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			inHelper := enclosingHelper(f, call.Pos()) != ""
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "http" && slices.Contains(rawRequestBuilders, sel.Sel.Name) {
				if !inHelper {
					t.Errorf("%s: http.%s outside the shared request helpers; send hand-written requests through s.doRequest so "+
						"this guardrail can check the route", fset.Position(call.Pos()), sel.Sel.Name)
				}
				return true
			}
			urlArg, ok := handWrittenRequestHelpers[sel.Sel.Name]
			if !ok || inHelper {
				// Calls between the helpers forward a URL they were given.
				return true
			}
			route := baseURLRoute(call, urlArg)
			if route == "" {
				t.Errorf("%s: %s URL is not s.baseURL+\"/api/...\"; pass the whole path as one literal so this guardrail can check it",
					fset.Position(call.Pos()), sel.Sel.Name)
				return true
			}
			got = append(got, route)
			if !slices.Contains(HandWrittenUpstreamRoutes, route) {
				t.Errorf("%s: hand-written SigNoz route %s is not allowlisted. Build new tools on routes in the pinned SigNoz "+
					"OpenAPI spec through the generated client (internal/apiclient, skaff.yml). If the route exists only outside "+
					"the spec, ask for it to be added there; a new hand-written route needs maintainer approval and a stated reason "+
					"in the PR, then an entry in guardrails/policy.go HandWrittenUpstreamRoutes.", fset.Position(call.Pos()), route)
			}
			return true
		})
	}
	sort.Strings(got)
	for _, want := range HandWrittenUpstreamRoutes {
		if !slices.Contains(got, want) {
			t.Errorf("allowlisted route %s is no longer called; remove it from HandWrittenUpstreamRoutes", want)
		}
	}
}

// baseURLRoute returns the path when a helper's URL argument is exactly
// <x>.baseURL + "/api/...", and "" for any other expression.
func baseURLRoute(call *ast.CallExpr, urlArg int) string {
	if urlArg >= len(call.Args) {
		return ""
	}
	bin, ok := call.Args[urlArg].(*ast.BinaryExpr)
	if !ok || bin.Op != token.ADD {
		return ""
	}
	base, ok := bin.X.(*ast.SelectorExpr)
	if !ok || base.Sel.Name != "baseURL" {
		return ""
	}
	lit, ok := bin.Y.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return ""
	}
	route, err := strconv.Unquote(lit.Value)
	if err != nil || !strings.HasPrefix(route, "/api/") {
		return ""
	}
	return route
}

func enclosingHelper(f *ast.File, pos token.Pos) string {
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || pos < fn.Pos() || pos > fn.End() {
			continue
		}
		if _, ok := handWrittenRequestHelpers[fn.Name.Name]; ok {
			return fn.Name.Name
		}
	}
	return ""
}
