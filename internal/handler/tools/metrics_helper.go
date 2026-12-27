package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/SigNoz/signoz-mcp-server/pkg/querybuilder"
)

const metricsLegacyQueryAliasError = `parameter validation failed: "query" is not accepted by signoz_query_metrics; use "filter" with a Query Builder filter expression (see signoz://metrics-aggregation-guide)`

type metricsQueryRequest struct {
	MetricName       string
	MetricType       string
	IsMonotonic      *bool
	Temporality      string
	TimeAggregation  string
	SpaceAggregation string
	ReduceTo         string
	GroupBy          []string
	Filter           string
	StepInterval     int64
	// Keep rejected input for the decision note while SigNoz picks the step.
	StepIntervalInvalid string
	RequestType         string
	Formula             string
	FormulaQueries      []formulaSubQuery
	Source              string
	Limit               int
	LimitClamped        bool
	OrderKey            string
	OrderDir            string
	Having              string
	FormulaHaving       string
	Functions           []querybuilder.Function
}

type formulaSubQuery struct {
	Name             string   `json:"name" jsonschema:"Unique query name, for example B. A is the top-level metric."`
	MetricName       string   `json:"metricName" jsonschema:"Metric to query, for example http_requests_total."`
	MetricType       string   `json:"metricType,omitempty" jsonschema:"gauge, sum, histogram, exponential_histogram, or summary. Omit to auto-fetch it with temporality and monotonicity."`
	IsMonotonic      *bool    `json:"isMonotonic,omitempty" jsonschema:"Whether a sum metric only increases. Auto-fetched when omitted."`
	Temporality      string   `json:"temporality,omitempty" jsonschema:"cumulative, delta, or unspecified. Auto-fetched when omitted."`
	TimeAggregation  string   `json:"timeAggregation,omitempty" jsonschema:"Aggregation over time buckets: latest, sum, avg, min, max, count, count_distinct, rate, or increase. Defaulted by metric type."`
	SpaceAggregation string   `json:"spaceAggregation,omitempty" jsonschema:"Aggregation across series: sum, avg, min, max, count, or p50 to p99 for histograms. Defaulted by metric type."`
	GroupBy          []string `json:"groupBy,omitempty" jsonschema:"Field names to group by, as an array or a comma-separated string. Use the same groupBy as the primary query so the formula can match series."`
	Filter           string   `json:"filter,omitempty" jsonschema:"Filter expression, for example \"service.name = 'checkout'\"."`
	ReduceTo         string   `json:"reduceTo,omitempty" jsonschema:"Required when requestType is scalar: how to reduce each series to one value (last, max, min, avg, sum, count, or median)."`
}

// The parser accepts string forms that the Go field types cannot express.
func formulaSubQuerySchema() map[string]any {
	schema := mcp.SchemaFor[formulaSubQuery]()
	properties, _ := schema["properties"].(map[string]any)
	if groupBy, ok := properties["groupBy"].(map[string]any); ok {
		groupBy["type"] = []string{"array", "string"}
	}
	if isMonotonic, ok := properties["isMonotonic"].(map[string]any); ok {
		isMonotonic["type"] = []string{"boolean", "string"}
	}
	return schema
}

func parseMetricsQueryArgs(args map[string]any) (*metricsQueryRequest, error) {
	metricName, _ := args["metricName"].(string)
	if metricName == "" {
		return nil, fmt.Errorf(`%s "metricName" is required. Use signoz_list_metrics to find available metrics`, validationErrorPrefix)
	}
	filter, err := readFilterRejectingQueryAlias(args, metricsLegacyQueryAliasError)
	if err != nil {
		return nil, err
	}
	requestType, err := readRequestType(args)
	if err != nil {
		return nil, err
	}
	if err := validateRequestType(requestType); err != nil {
		return nil, err
	}

	req := &metricsQueryRequest{
		MetricName:       metricName,
		MetricType:       stringArg(args, "metricType"),
		Temporality:      stringArg(args, "temporality"),
		TimeAggregation:  stringArg(args, "timeAggregation"),
		SpaceAggregation: stringArg(args, "spaceAggregation"),
		ReduceTo:         stringArg(args, "reduceTo"),
		Filter:           filter,
		RequestType:      requestType,
		Formula:          stringArg(args, "formula"),
		Source:           stringArg(args, "source"),
	}

	if v, present, err := parseBoolArg(args, "isMonotonic"); err != nil {
		return nil, err
	} else if present {
		req.IsMonotonic = &v
	}

	groupBy, err := parseFieldNameList("groupBy", args["groupBy"])
	if err != nil {
		return nil, fmt.Errorf("%s %w", validationErrorPrefix, err)
	}
	req.GroupBy = groupBy

	if si, ok := args["stepInterval"]; ok {
		if n, raw, valid := parseStepIntervalSeconds(si); valid {
			req.StepInterval = n
		} else if raw != "" {
			req.StepIntervalInvalid = raw
		}
	}

	if raw, ok := args["formulaQueries"]; ok {
		var items []map[string]any
		if _, err := decodeJSONArg("formulaQueries", raw, &items); err != nil {
			return nil, fmt.Errorf(`%w; pass an array of {name, metricName, ...} objects`, err)
		}
		for i, item := range items {
			if text, ok := item["groupBy"].(string); ok {
				names, err := parseFieldNameList("groupBy", text)
				if err != nil {
					return nil, fmt.Errorf("%s formulaQueries[%d]: %w", validationErrorPrefix, i, err)
				}
				item["groupBy"] = names
			}
			if _, ok := item["isMonotonic"].(string); ok {
				v, present, err := parseBoolArg(item, "isMonotonic")
				if err != nil {
					return nil, fmt.Errorf("%s formulaQueries[%d]: %w", validationErrorPrefix, i, err)
				}
				if present {
					item["isMonotonic"] = v
				} else {
					delete(item, "isMonotonic")
				}
			}
		}
		if len(items) > 0 {
			data, err := json.Marshal(items)
			if err != nil {
				return nil, fmt.Errorf("invalid formulaQueries: %w", err)
			}
			if err := json.Unmarshal(data, &req.FormulaQueries); err != nil {
				return nil, fmt.Errorf(`%s "formulaQueries" has the wrong shape: %v; each item is {name, metricName, metricType, isMonotonic, temporality, timeAggregation, spaceAggregation, reduceTo, groupBy, filter}`, validationErrorPrefix, err)
			}
			// SigNoz indexes queries by name. Reusing A would replace its filters.
			seen := map[string]bool{"A": true}
			for i, query := range req.FormulaQueries {
				if seen[query.Name] {
					return nil, fmt.Errorf("%s formulaQueries[%d] repeats query %q. Set A once at the top level with metricName. Give each additional query a unique name, starting with B", validationErrorPrefix, i, query.Name)
				}
				seen[query.Name] = true
			}
		}
	}

	limit, err := intArg(args, "limit", 0)
	if err != nil {
		return nil, err
	}
	req.Limit, req.LimitClamped = clampLimit(limit)
	if raw := strings.TrimSpace(stringArg(args, "orderBy")); raw != "" {
		req.OrderKey, req.OrderDir = parseOrderBy(raw)
	}
	if req.Having, err = metricCondition(args, "having"); err != nil {
		return nil, err
	}
	if req.FormulaHaving, err = metricCondition(args, "formulaHaving"); err != nil {
		return nil, err
	}
	if req.FormulaHaving != "" && strings.TrimSpace(req.Formula) == "" {
		return nil, fmt.Errorf(`%s "formulaHaving" requires "formula". Use "having" to filter query A`, validationErrorPrefix)
	}
	if req.Functions, err = parseFunctionsArg(args["functions"]); err != nil {
		return nil, err
	}

	if req.RequestType == "" {
		req.RequestType = "time_series"
	}

	return req, nil
}

// SigNoz stores all metric labels together. Without a field context,
// keys such as type and temporality can select intrinsic columns instead.
func buildGroupByFields(names []string) []querybuilder.FieldKey {
	fields := make([]querybuilder.FieldKey, 0, len(names))
	for _, name := range names {
		fields = append(fields, querybuilder.NewFieldKey(name, "metrics", "attribute", ""))
	}
	return fields
}

// SigNoz may raise the requested step. Skipped and SQL queries have no
// entry, but every reported step must be a nonnegative integer in seconds.
func responseStepIntervals(ctx context.Context, logger *slog.Logger, toolName string, response json.RawMessage) map[string]int64 {
	if logger == nil {
		logger = slog.Default()
	}
	var resp struct {
		Data struct {
			Meta struct {
				StepIntervals map[string]json.RawMessage `json:"stepIntervals"`
			} `json:"meta"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response, &resp); err != nil {
		logger.WarnContext(ctx, "qb step intervals unparsed", slog.String("tool", toolName), logpkg.ErrAttr(err))
		return nil
	}
	steps := make(map[string]int64, len(resp.Data.Meta.StepIntervals))
	for name, raw := range resp.Data.Meta.StepIntervals {
		step, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 63)
		if err != nil {
			logger.WarnContext(ctx, "qb step intervals unparsed",
				slog.String("tool", toolName), slog.String("query", name), slog.String("step", string(raw)))
			continue
		}
		steps[name] = int64(step)
	}
	return steps
}

func metricCondition(args map[string]any, key string) (string, error) {
	raw := args[key]
	if raw == nil {
		return "", nil
	}
	condition, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf(`%s %q must be a condition string such as "__result > 0.5". Omit it to keep all values`, validationErrorPrefix, key)
	}
	return strings.TrimSpace(condition), nil
}

func stringArg(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return v
}

// Parsing a numeric prefix would turn "1h" into a one-second bucket.
func parseStepIntervalSeconds(v any) (n int64, raw string, valid bool) {
	switch t := v.(type) {
	case nil:
		return 0, "", false
	case float64:
		if t > 0 && float64(int64(t)) == t {
			return int64(t), "", true
		}
		return 0, strconv.FormatFloat(t, 'f', -1, 64), false
	case int:
		if t > 0 {
			return int64(t), "", true
		}
		return 0, strconv.Itoa(t), false
	case int64:
		if t > 0 {
			return t, "", true
		}
		return 0, strconv.FormatInt(t, 10), false
	case json.Number:
		i, err := t.Int64()
		if err == nil && i > 0 {
			return i, "", true
		}
		return 0, t.String(), false
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 0, "", false
		}
		i, err := strconv.ParseInt(s, 10, 64)
		if err == nil && i > 0 {
			return i, "", true
		}
		return 0, s, false
	}
	return 0, "", false
}
