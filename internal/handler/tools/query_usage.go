package tools

import (
	"slices"
	"strings"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
	"github.com/SigNoz/signoz-mcp-server/pkg/querybuilder"
)

// AIQueryUsed inspects the caller's arguments before handlers add defaults.
// A nil result leaves non-query calls and queries we can't inspect unlabelled.
func AIQueryUsed(name string, arguments any) *bool {
	args, _ := arguments.(map[string]any)
	// A chart runs its nested query without a second tools/call.
	if name == renderChartToolName {
		name = stringValue(args["queryTool"])
		args, _ = args["queryArguments"].(map[string]any)
		if args == nil || !slices.Contains(chartQueryTools, name) {
			return nil
		}
	}

	if (name == "signoz_search_traces" || name == "signoz_aggregate_traces") && args["queryType"] == querybuilder.QueryTypeBuilderAI {
		return new(true)
	}

	var usesAIField bool
	switch name {
	case renderThreadToolName:
		return new(true)
	case builderQueryTool:
		query, _ := args["query"].(map[string]any)
		return builderAIQueryUsed(query)
	case traceDetailsToolName:
		views, _ := parseStringList("view", args["view"], "view", "error_origins", "time_spent")
		if slices.Contains(views, traceThreadView) || slices.Contains(views, string(apitypes.SpantypesSpanListViewAiUsage)) {
			return new(true)
		}
		fallthrough
	case "signoz_search_traces", "signoz_search_logs":
		fields, _ := parseFieldNameList("selectFields", args["selectFields"])
		usesAIField = slices.ContainsFunc(fields, isAIField)
		if name == "signoz_search_logs" || name == "signoz_search_traces" && args["requestType"] != requestTypeTrace {
			orderKey, _ := parseOrderBy(stringValue(args["orderBy"]))
			usesAIField = usesAIField || isAIField(orderKey)
		}
	case "signoz_aggregate_traces", "signoz_aggregate_logs":
		fields, _ := parseFieldNameList("groupBy", args["groupBy"])
		expressions, _ := parseAggregationsArg(args)
		usesAIField = slices.ContainsFunc(fields, isAIField) || slices.ContainsFunc(expressions, aiAggregation)
	case "signoz_query_metrics":
		usesAIField = aiMetric(args)
		queries, _ := args["formulaQueries"].([]any)
		if raw, ok := args["formulaQueries"].(string); ok {
			_, _ = decodeJSONArg("formulaQueries", raw, &queries)
		}
		for _, raw := range queries {
			sub, _ := raw.(map[string]any)
			if aiMetric(sub) || aiFilter(stringValue(sub["filter"])) {
				usesAIField = true
				break
			}
		}
	default:
		return nil
	}

	return new(usesAIField || aiFilter(stringValue(args["filter"])))
}

func aiMetric(args map[string]any) bool {
	fields, _ := parseFieldNameList("groupBy", args["groupBy"])
	return isAIField(stringValue(args["metricName"])) || slices.ContainsFunc(fields, isAIField)
}

func builderAIQueryUsed(query map[string]any) *bool {
	composite, _ := query["compositeQuery"].(map[string]any)
	queries, _ := composite["queries"].([]any)
	var regular, opaque bool
	for _, raw := range queries {
		envelope, _ := raw.(map[string]any)
		switch envelope["type"] {
		case querybuilder.QueryTypeBuilderAI:
			return new(true)
		case querybuilder.QueryTypeBuilder, string(apitypes.Querybuildertypesv5QueryTypeBuilderTraceOperator):
			spec, _ := envelope["spec"].(map[string]any)
			if builderUsesAIField(spec, stringValue(query["requestType"])) {
				return new(true)
			}
			regular = regular || spec != nil
			opaque = opaque || spec == nil
		case string(apitypes.Querybuildertypesv5QueryTypeBuilderFormula):
			// Formulas refer to other queries in the same request.
		default:
			opaque = true
		}
	}
	// SQL or PromQL can hide AI usage even alongside an ordinary builder query.
	if !regular || opaque {
		return nil
	}
	return new(false)
}

func builderUsesAIField(spec map[string]any, requestType string) bool {
	filter, _ := spec["filter"].(map[string]any)
	if aiFilter(stringValue(filter["expression"])) {
		return true
	}
	aggregations, _ := spec["aggregations"].([]any)
	for _, raw := range aggregations {
		aggregation, _ := raw.(map[string]any)
		if aiAggregation(stringValue(aggregation["expression"])) || isAIField(stringValue(aggregation["metricName"])) {
			return true
		}
	}
	for _, key := range []string{"groupBy", "selectFields", "order"} {
		// Only raw rows can sort on a new field. Aggregate orders can name
		// aliases, and ordinary trace rows always sort by duration.
		if key == "order" && requestType != requestTypeRaw {
			continue
		}
		fields, _ := spec[key].([]any)
		for _, raw := range fields {
			field, _ := raw.(map[string]any)
			if key == "order" {
				field, _ = field["key"].(map[string]any)
			}
			name := stringValue(field["name"])
			if isAIField(name) || field["fieldContext"] == "trace" && isAIField("trace."+name) {
				return true
			}
		}
	}
	return false
}

func aiFilter(filter string) bool {
	return aiExpression(filter, false)
}

func aiAggregation(expression string) bool {
	return aiExpression(expression, true)
}

func aiExpression(expression string, aggregation bool) bool {
	if !strings.Contains(expression, "gen_ai.") && !strings.Contains(expression, "trace.") {
		return false
	}
	tokens := tokenizeFilter(expression)
	for _, key := range filterKeys(tokens) {
		if isAIField(tokens[key.index].text) {
			return true
		}
	}
	// Read direct field arguments, wherever the call sits in an expression.
	// Only the first has* argument is a field. IN lists contain values.
	for i := 1; i+1 < len(tokens); i++ {
		if !tokens[i].is("(") || tokens[i-1].is("IN", "search") {
			continue
		}
		has := tokens[i-1].is("has", "hasAny", "hasAll", "hasToken")
		if !aggregation && !has {
			continue
		}
		args := tokens[i+1:]
		if args[0].is("DISTINCT") {
			args = args[1:]
		}
		for len(args) > 0 && args[0].word() {
			if isAIField(args[0].text) {
				return true
			}
			if has || len(args) < 2 || !args[1].is(",") {
				break
			}
			args = args[2:]
		}
	}
	return false
}

var aiTraceFieldNames = strings.Split(aiTraceKeys, ", ")

func isAIField(name string) bool {
	if key, typ, ok := strings.Cut(name, ":"); ok && typ != "" && apitypes.TelemetrytypesFieldDataType(typ).Valid() {
		name = key
	}
	if strings.HasPrefix(name, "trace.") {
		return slices.Contains(aiTraceFieldNames, name)
	}
	prefix, bare, _ := strings.Cut(name, ".")
	if prefix == "tag" || prefix == "point" || prefix != "" && apitypes.TelemetrytypesFieldContext(prefix).Valid() {
		name = bare
	}
	field, ok := strings.CutPrefix(strings.TrimPrefix(name, "signoz."), "gen_ai.")
	return ok && field != ""
}
