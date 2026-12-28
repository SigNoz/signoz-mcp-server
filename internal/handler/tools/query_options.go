package tools

import (
	"encoding/json"
	"fmt"
	"strings"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	"github.com/SigNoz/signoz-mcp-server/pkg/querybuilder"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

const (
	functionsIgnoredOnScalarNote = "note: functions other than timeshift were not applied: SigNoz applies them to time_series results only. Set requestType to time_series to use them."

	aiTraceRowsNote     = "note: AI trace rows: filters, orderBy, and the limit use spans inside the time window, while each row's values cover the whole trace. estimated_total_cost is an estimate in USD from SigNoz's pricing rules, null for unpriced models (list them with signoz_get_ai_pricing, view=unpriced_models), and total_tokens already includes cache tokens."
	aiAggregateNote     = "note: AI aggregations count only spans inside the time window. Cost is an estimate in USD from SigNoz's pricing rules (null for unpriced models), and total tokens already include cache tokens."
	aiCostAggregateNote = "note: cost comes from SigNoz's pricing rules, so a null or 0 cost means a model has no price; list those models with signoz_get_ai_pricing (view=unpriced_models)."
	aiNoRowsNote        = "note: no AI traces matched in this time window. Widen it: move start earlier, or, without start, lengthen timeRange; if the app's spans use other model or tool keys (such as llm.model_name), find them with signoz_get_field_keys on the default queryType, check signoz_list_ai_attribute_mappings for a mapping to gen_ai.*, and if none exists, add one on the Attribute Mapping tab of AI Observability."

	maxSelectFields = 50

	// At about 2 KB per full record, a default page stays near 40 KB.
	defaultSearchLimit = 20
)

func functionsProperty(description string) mcp.ToolOption {
	return mcp.WithArray("functions",
		stringOrArrayType(),
		mcp.Items(mcp.SchemaFor[querybuilder.Function]()),
		mcp.Description(description))
}

// Some MCP clients encode nested arguments as JSON strings.
func decodeJSONArg(name string, raw any, dst any) (present bool, err error) {
	switch v := raw.(type) {
	case nil:
		return false, nil
	case string:
		if strings.TrimSpace(v) == "" {
			return false, nil
		}
		if err := json.Unmarshal([]byte(v), dst); err != nil {
			return true, fmt.Errorf(`%s %q is not valid JSON: %v`, validationErrorPrefix, name, err)
		}
		return true, nil
	default:
		body, err := json.Marshal(v)
		if err != nil {
			return true, fmt.Errorf(`%s %q could not be read: %v`, validationErrorPrefix, name, err)
		}
		if err := json.Unmarshal(body, dst); err != nil {
			return true, fmt.Errorf(`%s %q has the wrong shape: %v`, validationErrorPrefix, name, err)
		}
		return true, nil
	}
}

// SigNoz validates function names and arguments.
func parseFunctionsArg(raw any) ([]querybuilder.Function, error) {
	var functions []querybuilder.Function
	present, err := decodeJSONArg("functions", raw, &functions)
	if err != nil {
		return nil, fmt.Errorf(`%w; pass an array of {name, args} objects, for example [{"name": "cutoffmin", "args": [{"value": 10}]}]`, err)
	}
	if !present {
		return nil, nil
	}
	for i, function := range functions {
		if function.Name == nil || strings.TrimSpace(string(*function.Name)) == "" {
			return nil, fmt.Errorf(`%s "functions" item %d has no name; each item needs a name such as "cutoffmin" and optional args`, validationErrorPrefix, i+1)
		}
	}
	return functions, nil
}

func parseOrderBy(raw string) (key, direction string) {
	text := strings.TrimSpace(raw)
	lower := strings.ToLower(text)
	switch {
	case strings.HasSuffix(lower, " asc"):
		return strings.TrimSpace(text[:len(text)-4]), "asc"
	case strings.HasSuffix(lower, " desc"):
		return strings.TrimSpace(text[:len(text)-5]), "desc"
	default:
		return text, "desc"
	}
}

func parseFieldNameList(param string, raw any) ([]string, error) {
	return parseStringList(param, raw, "field name", "http.route", "db.statement")
}

func parseStringList(param string, raw any, item, example1, example2 string) ([]string, error) {
	commaForm := fmt.Sprintf(`pass an array of %ss or a comma-separated string, e.g. "%s, %s"`, item, example1, example2)
	var names []string
	switch v := raw.(type) {
	case nil:
	case string:
		// Some clients stringify arrays; splitting "[\"a\",\"b\"]" on commas
		// would send SigNoz keys with brackets and quotes in their names.
		// Decoding into []any keeps a null item visible to the array checks.
		if trimmed := strings.TrimSpace(v); strings.HasPrefix(trimmed, "[") {
			var items []any
			if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
				return nil, fmt.Errorf(`invalid %q value: not a valid JSON array of %ss (%v); %s`, param, item, err, commaForm)
			}
			return parseStringList(param, items, item, example1, example2)
		}
		names = strings.Split(v, ",")
	case []any:
		for _, entry := range v {
			name, ok := entry.(string)
			if !ok {
				return nil, fmt.Errorf(`invalid %q item %v: each item must be a %s string, e.g. ["%s", "%s"]`, param, util.DescribeScalar(entry), item, example1, example2)
			}
			names = append(names, name)
		}
	case []string:
		names = v
	default:
		return nil, fmt.Errorf(`invalid %q value %v: %s`, param, util.DescribeScalar(raw), commaForm)
	}
	cleaned := make([]string, 0, len(names))
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			cleaned = append(cleaned, name)
		}
	}
	return cleaned, nil
}

// SigNoz keys rows by name alone, so only one field can survive a context collision.
func selectFieldCollision(item, name, heldContext, context string) error {
	if heldContext == "" || context == "" || heldContext == context {
		return nil
	}
	return fmt.Errorf(`%s invalid "selectFields" item %q: the %s field %q already uses that row key. Select one context or omit selectFields for the complete record`, validationErrorPrefix, item, heldContext, name)
}
