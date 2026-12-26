package tools

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/SigNoz/signoz-mcp-server/pkg/querybuilder"
)

const tracesLegacyQueryAliasError = `parameter validation failed: "query" is not accepted by trace tools; use "filter" with a Query Builder filter expression (see signoz://traces/query-builder-guide)`

func readTraceFilterExpr(args map[string]any) (string, error) {
	return readFilterRejectingQueryAlias(args, tracesLegacyQueryAliasError)
}

type SearchTracesRequest struct {
	FilterExpression string
	// A nil selection asks SigNoz for complete span records.
	SelectFields []querybuilder.FieldKey
	Limit        int
	LimitClamped bool
	Offset       int
	StartTime    int64
	EndTime      int64
	QueryType    string // "" means builder_query
	RequestType  string // "trace" lists one row per trace; anything else lists spans
	OrderExpr    string // "" keeps the query type's default order
	OrderDir     string
}

func parseSearchTracesArgs(args map[string]any) (*SearchTracesRequest, error) {
	filter, err := readTraceFilterExpr(args)
	if err != nil {
		return nil, err
	}
	service, _ := args["service"].(string)
	operation, _ := args["operation"].(string)
	errorFilter, errorPresent, err := parseBoolArg(args, "error")
	if err != nil {
		return nil, err
	}
	minDuration, maxDuration, err := readTraceDurations(args)
	if err != nil {
		return nil, err
	}
	filterExpr := buildTraceFilterExpr(filter, service, operation, errorFilter, errorPresent, minDuration, maxDuration)

	limit, err := intArg(args, "limit", defaultSearchLimit)
	if err != nil {
		return nil, err
	}
	limit, clamped := clampLimit(limit)

	offset, err := intArg(args, "offset", 0)
	if err != nil {
		return nil, err
	}

	startTime, endTime, err := resolveTimestamps(args, "1h")
	if err != nil {
		return nil, err
	}

	selectFields, err := parseTraceSelectFields(args["selectFields"])
	if err != nil {
		return nil, err
	}
	var orderExpr, orderDir string
	if raw := strings.TrimSpace(stringValue(args["orderBy"])); raw != "" {
		orderExpr, orderDir = parseOrderBy(raw)
	}

	queryType, _ := args["queryType"].(string)
	requestType, _ := args["requestType"].(string)

	return &SearchTracesRequest{
		QueryType:        queryType,
		RequestType:      requestType,
		OrderExpr:        orderExpr,
		OrderDir:         orderDir,
		FilterExpression: filterExpr,
		SelectFields:     selectFields,
		Limit:            limit,
		LimitClamped:     clamped,
		Offset:           offset,
		StartTime:        startTime,
		EndTime:          endTime,
	}, nil
}

func parseAggregateTracesArgs(args map[string]any) (*AggregateRequest, error) {
	service, _ := args["service"].(string)
	operation, _ := args["operation"].(string)
	errorFilter, errorPresent, err := parseBoolArg(args, "error")
	if err != nil {
		return nil, err
	}
	minDuration, maxDuration, err := readTraceDurations(args)
	if err != nil {
		return nil, err
	}
	filter, err := readTraceFilterExpr(args)
	if err != nil {
		return nil, err
	}
	filterExpr := buildTraceFilterExpr(filter, service, operation, errorFilter, errorPresent, minDuration, maxDuration)

	request, err := parseAggregateArgs(args, "traces", filterExpr)
	if err != nil {
		return nil, err
	}
	request.QueryType, _ = args["queryType"].(string)
	return request, nil
}

// Numeric durations are nanoseconds. Ignoring them would silently widen the search.
func readTraceDurations(args map[string]any) (string, string, error) {
	var out [2]string
	for i, key := range []string{"minDuration", "maxDuration"} {
		switch v := args[key].(type) {
		case nil:
		case string:
			out[i] = strings.TrimSpace(v)
		case float64:
			out[i] = strconv.FormatFloat(v, 'f', -1, 64)
		default:
			return "", "", fmt.Errorf(`parameter validation failed: %q must be a duration such as "500ms" or a number of nanoseconds`, key)
		}
	}
	return out[0], out[1], nil
}

// Parenthesize the filter because AND binds more tightly than OR.
func buildTraceFilterExpr(filter, service, operation string, errorFilter, errorPresent bool, minDuration, maxDuration string) string {
	var parts []string
	if service != "" {
		parts = append(parts, serviceShortcutPredicate(service))
	}
	if operation != "" {
		parts = append(parts, "name = "+querybuilder.QuoteFilterLiteral(operation))
	}
	if errorPresent {
		parts = append(parts, fmt.Sprintf("has_error = %t", errorFilter))
	}
	// SigNoz reads a quoted duration_nano operand as a duration ('500ms') or
	// as nanoseconds ('500000000'), and rejects anything else.
	if minDuration != "" {
		parts = append(parts, "duration_nano >= "+querybuilder.QuoteFilterLiteral(minDuration))
	}
	if maxDuration != "" {
		parts = append(parts, "duration_nano <= "+querybuilder.QuoteFilterLiteral(maxDuration))
	}
	if filter == "" {
		return strings.Join(parts, " AND ")
	}
	if len(parts) == 0 {
		return filter
	}
	return "(" + filter + ") AND " + strings.Join(parts, " AND ")
}

func parseTraceSelectFields(raw any) ([]querybuilder.FieldKey, error) {
	names, err := parseFieldNameList("selectFields", raw)
	if err != nil {
		return nil, err
	}

	var fields []querybuilder.FieldKey
	seen := make(map[string]string, len(names))
	for _, name := range names {
		field, ok := traceSelectField(name)
		if !ok {
			continue
		}
		context := querybuilder.FieldContextOf(field)
		if held, ok := seen[field.Name]; ok {
			if err := selectFieldCollision(name, field.Name, held, context); err != nil {
				return nil, err
			}
			continue
		}
		seen[field.Name] = context
		fields = append(fields, field)
	}
	if len(fields) > maxSelectFields {
		return nil, fmt.Errorf(`"selectFields" names %d fields; request at most %d per search`, len(fields), maxSelectFields)
	}
	return fields, nil
}

// Keep the legacy "tag." alias for "attribute.".
var traceSelectFieldContexts = []struct{ prefix, context string }{
	{"resource.", "resource"},
	{"attribute.", "attribute"},
	{"tag.", "attribute"},
	{"span.", "span"},
}

// SigNoz resolves unqualified fields and their types from workspace metadata.
func traceSelectField(name string) (querybuilder.FieldKey, bool) {
	if name == "" {
		return querybuilder.FieldKey{}, false
	}
	for _, c := range traceSelectFieldContexts {
		if bare, found := strings.CutPrefix(name, c.prefix); found && bare != "" {
			return querybuilder.NewFieldKey(bare, "traces", c.context, ""), true
		}
	}
	return aggregateGroupByField("traces", name), true
}
