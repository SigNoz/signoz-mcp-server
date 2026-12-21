package tools

import (
	"maps"
	"slices"
	"strings"

	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/checker"
	"github.com/expr-lang/expr/compiler"
	"github.com/expr-lang/expr/conf"
	"github.com/expr-lang/expr/file"
	"github.com/expr-lang/expr/parser"
	"github.com/expr-lang/expr/parser/lexer"
	"github.com/expr-lang/expr/parser/operator"
	"github.com/expr-lang/expr/vm"

	"github.com/SigNoz/signoz-mcp-server/internal/client"
)

type routeMatcher struct {
	policy client.NotificationPolicy
	tree   *parser.Tree
	test   routeTest
	fields []string
}

// Only evaluate bounded label comparisons. Never run calls, ranges, arithmetic
// or collection operations from an untrusted workspace expression.
type routeExpression struct {
	fields      map[*ast.IdentifierNode]bool
	unsupported bool
}

func (e *routeExpression) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.BoolNode, *ast.StringNode, *ast.NilNode, *ast.ArrayNode:
	case *ast.IdentifierNode:
		if n.Value == "$env" {
			e.unsupported = true
		}
		e.fields[n] = true
	case *ast.MemberNode:
		// SigNoz exposes dotted labels as nested members. Flatten only
		// literal member paths so a missing parent can never cause a lookup error.
		parent, ok := n.Node.(*ast.IdentifierNode)
		name, literal := n.Property.(*ast.StringNode)
		if !ok || !literal || n.Method || strings.Contains(name.Value, ".") {
			e.unsupported = true
			return
		}
		delete(e.fields, parent)
		field := &ast.IdentifierNode{Value: parent.Value + "." + name.Value}
		e.fields[field] = true
		ast.Patch(node, field)
	case *ast.UnaryNode:
		if n.Operator != "!" && n.Operator != "not" {
			e.unsupported = true
		}
	case *ast.BinaryNode:
		switch n.Operator {
		case "==", "!=", "contains", "startsWith", "endsWith", "in":
		case "matches":
			if _, ok := n.Right.(*ast.StringNode); !ok {
				e.unsupported = true
			}
		default:
			e.unsupported = true
		}
	default:
		e.unsupported = true
	}
}

// SigNoz accepts extra operators. Rewrite only tokens, never a quoted value,
// a comment or a member name. Lexer offsets count runes.
func routeExpressionText(input string) string {
	tokens, err := lexer.Lex(file.NewSource(input))
	if err != nil {
		return ""
	}
	source := []rune(input)
	var normalized strings.Builder
	last := 0
	for i, token := range tokens {
		if token.Kind != lexer.Operator && token.Kind != lexer.Identifier || i > 0 && tokens[i-1].Is(lexer.Operator, ".", "?.") {
			continue
		}
		var replacement string
		switch token.Value {
		case "=":
			replacement = "=="
		case "OR", "AND", "NOT", "IN", "CONTAINS":
			replacement = strings.ToLower(token.Value)
		case "regexp", "REGEXP":
			replacement = "matches"
		default:
			continue
		}
		normalized.WriteString(string(source[last:token.From]))
		normalized.WriteString(replacement)
		last = token.To
	}
	normalized.WriteString(string(source[last:]))
	return normalized.String()
}

func compileRouteMatcher(policy client.NotificationPolicy) routeMatcher {
	m := routeMatcher{policy: policy}
	if len(policy.Expression) > 4096 {
		return m
	}
	tree, err := parser.ParseWithConfig(routeExpressionText(policy.Expression), &conf.Config{MaxNodes: 256})
	if err != nil {
		return m
	}
	m.tree = tree
	m.test = m.predicate(tree.Node)
	return m
}

type routeDecision struct {
	matched bool
	known   bool
	missing []string
}

type routeTest func(labels map[string]any, noData bool) routeDecision

// Compile only the comparison leaves with Expr. A missing label matters only
// when it could still change the answer (false AND unknown, true OR unknown).
func (m *routeMatcher) predicate(node ast.Node) routeTest {
	switch n := node.(type) {
	case *ast.UnaryNode:
		if n.Operator != "!" && n.Operator != "not" {
			return nil
		}
		child := m.predicate(n.Node)
		if child == nil {
			return nil
		}
		return func(labels map[string]any, noData bool) routeDecision {
			d := child(labels, noData)
			d.matched = !d.matched
			return d
		}
	case *ast.BinaryNode:
		if operator.IsBoolean(n.Operator) {
			left, right := m.predicate(n.Left), m.predicate(n.Right)
			if left == nil || right == nil {
				return nil
			}
			decisive := n.Operator == "or" || n.Operator == "||"
			return func(labels map[string]any, noData bool) routeDecision {
				a := left(labels, noData)
				if (a.known && a.matched == decisive) || (!a.known && len(a.missing) == 0) {
					return a
				}
				b := right(labels, noData)
				if a.known || b.known && b.matched == decisive {
					return b
				}
				a.missing = append(a.missing, b.missing...)
				return a
			}
		}
	}
	check := &routeExpression{fields: make(map[*ast.IdentifierNode]bool)}
	ast.Walk(&node, check)
	if check.unsupported {
		return nil
	}
	program, err := compiler.Compile(&parser.Tree{Node: node}, nil)
	if err != nil {
		return nil
	}
	for field := range check.fields {
		m.fields = append(m.fields, field.Value)
	}
	return func(labels map[string]any, noData bool) routeDecision {
		var missing []string
		for field := range check.fields {
			key := field.Value
			value, provided := labels[key]
			dynamic := key == "ruleSource" || (noData && key == "lastSeen") || (!noData && key != "nodata" && key != "lastSeen")
			if provided && value == nil || !provided && dynamic {
				missing = append(missing, key)
			}
		}
		if len(missing) > 0 {
			return routeDecision{missing: missing}
		}
		value, err := vm.Run(program, labels)
		match, ok := value.(bool)
		return routeDecision{matched: match, known: ok && err == nil}
	}
}

func (m routeMatcher) decide(labels map[string]any, noData bool, types *conf.Config) routeDecision {
	if m.test == nil {
		return routeDecision{}
	}
	if _, err := checker.Check(m.tree, types); err == nil {
		return m.test(labels, noData)
	}
	// SigNoz type-checks even branches it won't evaluate. A missing firing
	// label like "type" can shadow a builtin and turn a compile error into a match.
	if !noData {
		partial := *types
		partial.Builtins = nil
		if _, err := checker.Check(m.tree, &partial); err == nil {
			d := m.test(labels, false)
			if d.known && !d.matched {
				return d
			}
			for _, name := range m.fields {
				if fn := types.Builtins[name]; fn != nil && fn.Type() != nil {
					d.missing = append(d.missing, name)
				}
			}
			d.known = false
			return d
		}
	}
	// The dispatcher skips invalid expressions.
	return routeDecision{known: true}
}

func (r *notificationRoute) applyPolicies(policies []routeMatcher, labels map[string]any, noData bool) {
	missing := make(map[string]bool)
	known := maps.Clone(labels)
	maps.DeleteFunc(known, func(key string, value any) bool {
		return value == nil || strings.Contains(key, ".")
	})
	types := conf.New(known)
	types.Strict = false
	for name := range labels {
		delete(types.Builtins, name)
	}
	for _, matcher := range policies {
		p := matcher.policy
		d := matcher.decide(labels, noData, types)
		ref := routePolicyRef{ID: p.Id, Name: p.Name}
		switch {
		case !d.known:
			r.UnresolvedPolicies = append(r.UnresolvedPolicies, ref)
			for _, name := range d.missing {
				missing[name] = true
			}
		case d.matched:
			r.MatchedPolicies = append(r.MatchedPolicies, ref)
			r.Channels = appendUniqueRouteValues(r.Channels, *p.Channels)
			if len(matcher.fields) == 0 {
				r.CatchAllChannels = appendUniqueRouteValues(r.CatchAllChannels, *p.Channels)
			}
		}
	}
	r.MissingLabels = slices.Sorted(maps.Keys(missing))
}

func appendUniqueRouteValues(current, names []string) []string {
	for _, name := range names {
		if !slices.Contains(current, name) {
			current = append(current, name)
		}
	}
	return current
}
