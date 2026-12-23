package tools

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/SigNoz/signoz-mcp-server/pkg/querybuilder"
)

const tracesLegacyQueryAliasError = `parameter validation failed: "query" is not accepted by trace tools; use "filter" with a Query Builder filter expression (see signoz://traces/query-builder-guide)`

// readTraceFilterExpr reads the canonical filter parameter for trace tools.
func readTraceFilterExpr(args map[string]any) (string, error) {
	return readFilterRejectingQueryAlias(args, tracesLegacyQueryAliasError)
}

// SearchTracesRequest holds the parsed parameters for a trace search query.
type SearchTracesRequest struct {
	FilterExpression string
	// SelectFields is nil when the caller named none, so SigNoz returns each
	// span's complete record.
	SelectFields []querybuilder.FieldKey
	Limit        int
	LimitClamped bool
	Offset       int
	StartTime    int64
	EndTime      int64
	QueryType    string // envelope type, forwarded as given; "" means builder_query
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

// parseAggregateTracesArgs validates and parses arguments for the aggregate_traces tool.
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
	for _, field := range request.GroupBy {
		if isTraceScopeSelector(field.Name, querybuilder.FieldContextOf(field)) {
			return nil, traceScopeFieldError("groupBy", field.Name, true)
		}
	}
	request.QueryType, _ = args["queryType"].(string)
	return request, nil
}

// readTraceDurations reads minDuration and maxDuration as strings. A JSON
// number is nanoseconds; dropping it would silently widen the search.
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

// buildTraceFilterExpr combines the caller's filter with the trace shortcut
// filters. The filter is parenthesized when shortcuts join it, because AND
// binds tighter than OR, and shortcut values are quoted literals. The error
// shortcut applies only when errorPresent is true.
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

// parseTraceSelectFields returns the fields the caller named. It accepts an
// array of names or a comma-separated string; a resource., attribute., tag., or
// span. prefix sets the field context.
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
		if isTraceScopeSelector(field.Name, context) {
			return nil, traceScopeFieldError("selectFields", name, false)
		}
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

// traceSelectFieldContexts maps accepted name prefixes to the Query Builder
// field context. "tag." is the legacy spelling of "attribute.".
var traceSelectFieldContexts = []struct{ prefix, context string }{
	{"resource.", "resource"},
	{"attribute.", "attribute"},
	{"tag.", "attribute"},
	{"span.", "span"},
}

// traceSelectField keeps a context prefix the caller wrote and otherwise
// sends the bare name, which SigNoz resolves against the workspace's own
// field metadata, type included.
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

// isTraceScopeSelector reports whether a trace field targets SigNoz's
// filter-only span search-scope selectors (isRoot, isEntryPoint), which are
// not columns and fail in groupBy or selectFields. Explicit resource or
// attribute contexts refer to workspace attributes and stay allowed.
func isTraceScopeSelector(name, fieldContext string) bool {
	if ctx := strings.ToLower(strings.TrimSpace(fieldContext)); ctx != "" && ctx != "span" && ctx != "spanfield" {
		return false
	}
	bare := strings.TrimSpace(name)
	lower := strings.ToLower(bare)
	switch {
	case strings.HasPrefix(lower, "span."):
		bare = bare[len("span."):]
	case strings.HasPrefix(lower, "spanfield."):
		bare = bare[len("spanfield."):]
	case strings.Contains(bare, "."):
		return false
	}
	return strings.EqualFold(bare, "isRoot") || strings.EqualFold(bare, "isEntryPoint")
}

func traceScopeFieldError(param, name string, grouping bool) error {
	if grouping {
		return fmt.Errorf(
			`%s %q cannot include %q because isRoot and isEntryPoint are filter-only trace scope selectors, not columns. Remove %q from %s; compare roots and non-root service entries in separate queries over the same time range with filters "isRoot = true" and "isEntryPoint = true", or use "parent_span_id != ''" for all non-root spans`,
			validationErrorPrefix, param, name, name, param)
	}
	return fmt.Errorf(
		`%s %q cannot include %q because isRoot and isEntryPoint are filter-only trace scope selectors, not columns. Remove %q from %s and filter on "isRoot = true" or "isEntryPoint = true" instead`,
		validationErrorPrefix, param, name, name, param)
}
