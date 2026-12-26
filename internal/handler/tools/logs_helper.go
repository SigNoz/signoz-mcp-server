package tools

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/SigNoz/signoz-mcp-server/pkg/querybuilder"
)

const logsLegacyQueryAliasError = `parameter validation failed: "query" is not accepted by log tools; use "filter" with a Query Builder filter expression (see signoz://logs/query-builder-guide)`

func readLogFilterExpr(args map[string]any) (string, error) {
	return readFilterRejectingQueryAlias(args, logsLegacyQueryAliasError)
}

// Reject query even when filter is present so callers see the migration error.
func readFilterRejectingQueryAlias(args map[string]any, aliasError string) (string, error) {
	if _, exists := args["query"]; exists {
		return "", errors.New(aliasError)
	}
	raw, exists := args["filter"]
	if !exists || raw == nil {
		return "", nil
	}
	filter, ok := raw.(string)
	if !ok {
		return "", errFilterExpressionObject()
	}
	trimmed := strings.TrimSpace(filter)
	if trimmed == "" {
		return "", nil
	}
	// The Query Builder wire object sent as text would reach SigNoz as a
	// full-text search on logs and silently match nothing.
	if strings.HasPrefix(trimmed, "{") {
		var wire map[string]any
		if json.Unmarshal([]byte(trimmed), &wire) == nil {
			if _, wrapped := wire["expression"]; wrapped {
				return "", errFilterExpressionObject()
			}
		}
	}
	return filter, nil
}

const filterExpressionObjectHint = `"filter" takes the expression text as a string, such as "service.name = 'api'", not {"expression": ...}`

func errFilterExpressionObject() error {
	return fmt.Errorf("%s %s", validationErrorPrefix, filterExpressionObjectHint)
}

// TODO: use apitypes.TelemetrytypesSourceAudit once the SigNoz spec lists audit.
const logSourceAudit = "audit"

// SigNoz silently queries application logs for unknown sources. Warn callers about that fallback.
func readLogSource(args map[string]any) (source string, ignored bool) {
	raw, exists := args["source"]
	if !exists || raw == nil || raw == "" {
		return "", false
	}
	if raw == logSourceAudit {
		return logSourceAudit, false
	}
	return "", true
}

// Older SigNoz servers ignore source. The event filter keeps application logs out of audit results.
const auditEventCondition = "event_name LIKE 'signoz.audit.%'"

func filterForLogSource(filter, source string) string {
	if source != logSourceAudit {
		return filter
	}
	if strings.TrimSpace(filter) == "" {
		return auditEventCondition
	}
	return "(" + filter + ") AND " + auditEventCondition
}

const sourceIgnoredNote = `note: source was ignored because only "` + logSourceAudit + `" is supported, so this result covers application logs; set source="` + logSourceAudit + `" for SigNoz audit events.`

// The default audit provider records nothing, making disabled auditing look like zero matches.
const auditEmptyResultNote = "note: an empty or all-zero audit result can also mean this SigNoz does not record audit events (it is too old, or audit logging is not enabled), so do not read it as proof that nothing happened."

const auditSearchTextNote = "note: searchText searched only the audit event body. To match a person, object, or outcome, filter on a named audit field instead, such as signoz.principal.email = 'alice@acme.com' or signoz.resource.kind = 'dashboard'; signoz://logs/query-builder-guide lists the audit fields."

// Wider scopes use search(), which the audit store rejects.
func validateAuditSearchScope(scope, source string) error {
	if source != logSourceAudit || scope == "" || scope == "body" {
		return nil
	}
	return fmt.Errorf(`%s "searchScope" %q is not supported with source="audit" because SigNoz does not run search() on audit events. Omit searchScope to search the event body, or filter on a named audit field instead, such as signoz.principal.email = 'alice@acme.com'`, validationErrorPrefix, scope)
}

// An ungrouped count() over no events can return a single scalar row
// of zeros and nulls. Other aggregations can legitimately return zero.
func auditAggregateEmpty(payload []byte, zeroRowIsEmpty bool) (empty, known bool) {
	var envelope struct {
		Data struct {
			Data struct {
				Results json.RawMessage `json:"results"`
			} `json:"data"`
		} `json:"data"`
	}
	if json.Unmarshal(payload, &envelope) != nil {
		return false, false
	}
	results, ok := decodeArrayOrNull(envelope.Data.Data.Results)
	if !ok {
		return false, false
	}
	var rows [][]any
	points := 0
	for _, raw := range results {
		// Both scalar data and time-series aggregations may be null when empty.
		var result struct {
			Data         json.RawMessage `json:"data"`
			Aggregations json.RawMessage `json:"aggregations"`
		}
		if json.Unmarshal(raw, &result) != nil {
			return false, false
		}
		switch {
		case len(result.Data) > 0:
			var data [][]any
			dec := json.NewDecoder(bytes.NewReader(result.Data))
			dec.UseNumber()
			if dec.Decode(&data) != nil {
				return false, false
			}
			rows = append(rows, data...)
		case len(result.Aggregations) > 0:
			var buckets []struct {
				Series []struct {
					Values []json.RawMessage `json:"values"`
				} `json:"series"`
			}
			if json.Unmarshal(result.Aggregations, &buckets) != nil {
				return false, false
			}
			for _, bucket := range buckets {
				for _, series := range bucket.Series {
					points += len(series.Values)
				}
			}
		default:
			return false, false
		}
	}
	if points > 0 {
		return false, true
	}
	if len(rows) == 0 {
		return true, true
	}
	if !zeroRowIsEmpty || len(rows) > 1 {
		return false, true
	}
	for _, cell := range rows[0] {
		if !isZeroOrNull(cell) {
			return false, true
		}
	}
	return true, true
}

// A zero countIf alone says nothing about events outside its condition.
func hasPlainCount(aggregations []string) bool {
	for _, aggregation := range aggregations {
		if strings.ReplaceAll(strings.ToLower(aggregation), " ", "") == "count()" {
			return true
		}
	}
	return false
}

func isZeroOrNull(cell any) bool {
	if cell == nil {
		return true
	}
	number, ok := cell.(json.Number)
	if !ok {
		return false
	}
	value, err := number.Float64()
	return err == nil && value == 0
}

func parseAggregateLogsArgs(args map[string]any) (*AggregateRequest, error) {
	service, _ := args["service"].(string)
	severity, _ := args["severity"].(string)
	filter, err := readLogFilterExpr(args)
	if err != nil {
		return nil, err
	}
	filterExpr := buildLogFilterExpr(filter, service, severity, "", "")

	reqData, err := parseAggregateArgs(args, "logs", filterExpr)
	if err != nil {
		return nil, err
	}
	reqData.Source, reqData.SourceIgnored = readLogSource(args)
	reqData.FilterExpression = filterForLogSource(reqData.FilterExpression, reqData.Source)
	return reqData, nil
}

type SearchLogsRequest struct {
	FilterExpression string
	// A valid scope without searchText has no effect, so the search can proceed.
	SearchScopeIgnored bool
	// Recovery for an empty body-only search depends on the log source.
	BodyOnlySearchText bool
	// Nil requests complete log records.
	SelectFields []querybuilder.FieldKey
	OrderKey     string
	OrderDir     string
	Limit        int
	LimitClamped bool
	Offset       int
	StartTime    int64
	EndTime      int64
	// An empty source selects application logs.
	Source        string
	SourceIgnored bool
}

func parseSearchLogsArgs(args map[string]any) (*SearchLogsRequest, error) {
	filter, err := readLogFilterExpr(args)
	if err != nil {
		return nil, err
	}
	service, _ := args["service"].(string)
	severity, _ := args["severity"].(string)
	searchText, _ := args["searchText"].(string)
	searchScope, _ := args["searchScope"].(string)
	source, sourceIgnored := readLogSource(args)
	if err := validateAuditSearchScope(searchScope, source); err != nil {
		return nil, err
	}
	if err := validateLogSearchScope(searchScope); err != nil {
		return nil, err
	}
	filterExpr := buildLogFilterExpr(filter, service, severity, searchText, searchScope)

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

	selectFields, err := parseLogSelectFields(args["selectFields"])
	if err != nil {
		return nil, err
	}
	var orderKey, orderDir string
	if raw := strings.TrimSpace(stringValue(args["orderBy"])); raw != "" {
		orderKey, orderDir = parseOrderBy(raw)
	}

	return &SearchLogsRequest{
		FilterExpression:   filterForLogSource(filterExpr, source),
		SearchScopeIgnored: searchScope != "" && searchText == "",
		BodyOnlySearchText: searchText != "" && (searchScope == "" || searchScope == "body"),
		SelectFields:       selectFields,
		OrderKey:           orderKey,
		OrderDir:           orderDir,
		Limit:              limit,
		LimitClamped:       clamped,
		Offset:             offset,
		StartTime:          startTime,
		EndTime:            endTime,
		Source:             source,
		SourceIgnored:      sourceIgnored,
	}, nil
}

var logSelectFieldContexts = []struct{ prefix, context string }{
	{"resource.", "resource"},
	{"attribute.", "attribute"},
	{"log.", "log"},
	{"body.", "body"},
}

// As in trace searches, SigNoz resolves the context of unprefixed names.
func parseLogSelectFields(raw any) ([]querybuilder.FieldKey, error) {
	names, err := parseFieldNameList("selectFields", raw)
	if err != nil {
		return nil, err
	}
	var fields []querybuilder.FieldKey
	seen := make(map[string]string, len(names))
	for _, name := range names {
		field := querybuilder.NewFieldKey(name, "logs", "", "")
		for _, c := range logSelectFieldContexts {
			if bare, found := strings.CutPrefix(name, c.prefix); found && bare != "" {
				field = querybuilder.NewFieldKey(bare, "logs", c.context, "")
				break
			}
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

var logContainsPatternEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// Escape ILIKE metacharacters before quoting the value for Query Builder.
func quoteLogContainsLiteral(value string) string {
	return querybuilder.QuoteFilterLiteral(logContainsPatternEscaper.Replace(value))
}

// Preserve the caller's expression verbatim. Only shortcut values need quoting.
func buildLogFilterExpr(filter, service, severity, searchText, searchScope string) string {
	var parts []string
	if filter != "" {
		if service == "" && severity == "" && searchText == "" {
			return filter
		}
		parts = append(parts, "("+filter+")")
	}
	if service != "" {
		parts = append(parts, serviceShortcutPredicate(service))
	}
	if severity != "" {
		parts = append(parts, severityPredicate(severity))
	}
	if searchText != "" {
		parts = append(parts, logSearchTextPredicate(searchText, searchScope))
	}
	return strings.Join(parts, " AND ")
}

// Service-scoped roles require the resource prefix. A bare service.name gets a 403.
func serviceShortcutPredicate(service string) string {
	return "resource.service.name = " + querybuilder.QuoteFilterLiteral(service)
}

// Sources vary in case and spelling, e.g. WARN and Warning. Only the trailing % is a wildcard.
func severityPredicate(severity string) string {
	return "severity_text ILIKE " + querybuilder.QuoteFilterLiteral(logContainsPatternEscaper.Replace(severity)+"%")
}

// Body searches use the cheaper CONTAINS predicate. An unscoped search() covers all fields.
var logSearchScopes = []string{"body", "attribute", "resource", "all"}

func validateLogSearchScope(scope string) error {
	if scope == "" || slices.Contains(logSearchScopes, scope) {
		return nil
	}
	return fmt.Errorf(`parameter validation failed: "searchScope" %q is not supported; use one of: %s`, scope, strings.Join(logSearchScopes, ", "))
}

const searchScopeIgnoredNote = "note: searchScope was ignored because searchText is empty; pass searchText to search for text in that scope."

const bodyOnlySearchTextNote = "note: searchText searched only the log body. Set searchScope to attribute to search attribute values, or all to search every searchable field; those scopes scan more, so narrow the time range if SigNoz rejects the query."

func logSearchTextPredicate(searchText, scope string) string {
	switch scope {
	case "", "body":
		return "body CONTAINS " + quoteLogContainsLiteral(searchText)
	case "all":
		return "search(" + querybuilder.QuoteFilterLiteral(searchText) + ")"
	default:
		return "search(" + querybuilder.QuoteFilterLiteral(searchText) + ", " + scope + ")"
	}
}
