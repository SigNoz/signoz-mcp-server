package tools

import (
	"maps"
	"slices"
	"strings"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/vm"

	"github.com/SigNoz/signoz-mcp-server/internal/client"
)

type routeMatcher struct {
	policy  client.NotificationPolicy
	program *vm.Program
	fields  []string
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
		if n.Operator != "!" && n.Operator != "not" && n.Operator != "NOT" {
			e.unsupported = true
		}
	case *ast.BinaryNode:
		switch n.Operator {
		case "==", "=", "!=", "and", "AND", "&&", "or", "OR", "||", "contains", "CONTAINS", "startsWith", "endsWith", "in", "IN":
		case "matches", "regexp", "REGEXP":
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

func compileRouteMatcher(policy client.NotificationPolicy) routeMatcher {
	m := routeMatcher{policy: policy}
	if len(policy.Expression) > 4096 {
		return m
	}
	check := &routeExpression{fields: make(map[*ast.IdentifierNode]bool)}
	program, err := expr.Compile(policy.Expression, expr.MaxNodes(256), expr.DisableAllBuiltins(), expr.Optimize(false), expr.Patch(check), expr.AsBool())
	if err != nil || check.unsupported {
		return m
	}
	m.program = program
	for field := range check.fields {
		m.fields = append(m.fields, field.Value)
	}
	return m
}

func (m routeMatcher) match(labels map[string]any, noData bool) (bool, bool, []string) {
	if m.program == nil {
		return false, false, nil
	}
	var missing []string
	for _, key := range m.fields {
		value, provided := labels[key]
		if provided && value == nil || !provided && (key == "ruleSource" || key == "lastSeen" || (!noData && key != "nodata")) {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		return false, false, missing
	}
	value, err := expr.Run(m.program, labels)
	match, ok := value.(bool)
	return match, ok && err == nil, nil
}

func (r *notificationRoute) applyPolicies(policies []routeMatcher, labels map[string]any, noData bool) {
	missing := make(map[string]bool)
	for _, matcher := range policies {
		p := matcher.policy
		matched, known, fields := matcher.match(labels, noData)
		ref := routePolicyRef{ID: p.Id, Name: p.Name}
		switch {
		case !known:
			r.UnresolvedPolicies = append(r.UnresolvedPolicies, ref)
			for _, name := range fields {
				missing[name] = true
			}
		case matched:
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
