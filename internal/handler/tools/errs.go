package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"

	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/SigNoz/signoz-mcp-server/pkg/toolerrors"
)

// Text-only clients use these prefixes to distinguish invalid arguments from upstream failures.

const (
	validationErrorPrefix = "Parameter validation failed:"

	upstreamErrorPrefix = "SigNoz API error:"

	notAJSONObjectMessage = "invalid arguments format: expected JSON object"

	notAConfigObjectMessage = `Parameter validation failed: the configuration object is empty or improperly formatted.`
)

// MCP clients branch on these stable StructuredContent codes to choose a recovery action.
const (
	// Local validation failures and upstream 400s both call for corrected arguments.
	CodeValidationFailed = toolerrors.CodeValidationFailed

	CodeUpstreamError = toolerrors.CodeUpstreamError

	CodeUnauthorized = toolerrors.CodeUnauthorized

	CodePermissionDenied = toolerrors.CodePermissionDenied

	// Rediscover the resource ID before retrying a failed lookup.
	CodeNotFound = toolerrors.CodeNotFound

	CodeConflict = toolerrors.CodeConflict

	CodeRateLimited = toolerrors.CodeRateLimited

	CodeUnsupported = toolerrors.CodeUnsupported

	CodeLicenseUnavailable = toolerrors.CodeLicenseUnavailable

	CodeCanceled = toolerrors.CodeCanceled

	CodeTimeout = toolerrors.CodeTimeout

	// Callers cannot fix a local serialization failure by changing arguments.
	CodeInternalError = toolerrors.CodeInternalError
)

const statusClientClosedConnection = 499

func errorWithCode(code, message string) *mcp.CallToolResult {
	return errorWithStructuredContent(code, message, nil)
}

// GetClient fails only when tenant credentials are missing from the request context.
func clientError(err error) *mcp.CallToolResult {
	return errorWithCode(CodeUnauthorized, err.Error())
}

func upstreamResponseError(message string) *mcp.CallToolResult {
	return errorWithCode(CodeUpstreamError, message)
}

func validationResult(message string) *mcp.CallToolResult {
	return errorWithCode(CodeValidationFailed, message)
}

func InternalErrorResult(message string) *mcp.CallToolResult {
	return errorWithCode(CodeInternalError, message)
}

func errorWithCause(err error, fallbackCode, message string) *mcp.CallToolResult {
	code := fallbackCode
	switch {
	case errors.Is(err, context.Canceled):
		code = CodeCanceled
	case errors.Is(err, context.DeadlineExceeded):
		code = CodeTimeout
	}
	return errorWithCode(code, message)
}

func errorWithStructuredContent(code, message string, fields map[string]any) *mcp.CallToolResult {
	res := mcp.NewToolResultError(message)
	structured := map[string]any{"code": code}
	for key, value := range fields {
		if key == "code" || value == nil {
			continue
		}
		if text, ok := value.(string); ok && text == "" {
			continue
		}
		structured[key] = value
	}
	res.StructuredContent = structured
	mirrorErrorMessage(res)
	return res
}

// Codex and VS Code may show the model only StructuredContent, so it must include the error text.
const errorMessageKey = "message"

// Mirror again after changing the text so structured clients see the same recovery guidance.
func mirrorErrorMessage(res *mcp.CallToolResult) {
	if res == nil || !res.IsError {
		return
	}
	texts := make([]string, 0, len(res.Content))
	for _, content := range res.Content {
		if text, ok := mcp.AsTextContent(content); ok && text.Text != "" {
			texts = append(texts, text.Text)
		}
	}
	if len(texts) == 0 {
		return
	}
	structured, _ := toolerrors.NormalizeStructuredContent(res.StructuredContent)
	if structured == nil {
		structured = map[string]any{}
	}
	structured[errorMessageKey] = strings.Join(texts, "\n\n")
	res.StructuredContent = structured
}

// This fallback cannot infer a specific recovery code. Handlers should supply one.
func ensureCodedToolError(res *mcp.CallToolResult) (*mcp.CallToolResult, bool) {
	if res == nil || !res.IsError {
		return res, false
	}
	existing, code := toolerrors.NormalizeStructuredContent(res.StructuredContent)
	if code != "" {
		return res, false
	}
	// MCP requires an object, so only object fields can survive the fallback.
	structured := map[string]any{"code": CodeInternalError}
	for key, value := range existing {
		if key != "code" {
			structured[key] = value
		}
	}
	res.StructuredContent = structured
	return res, true
}

func validationError(field, reason string) *mcp.CallToolResult {
	return errorWithCode(CodeValidationFailed, fmt.Sprintf(`%s %q %s`, validationErrorPrefix, field, reason))
}

func validationErrorf(field, reasonFormat string, args ...any) *mcp.CallToolResult {
	return validationError(field, fmt.Sprintf(reasonFormat, args...))
}

func requireStringArg(args map[string]any, key string) (string, *mcp.CallToolResult) {
	if args == nil {
		return "", validationError(key, "cannot be empty")
	}
	raw, present := args[key]
	if !present {
		return "", validationError(key, "cannot be empty")
	}
	s, ok := raw.(string)
	if !ok {
		return "", validationError(key, "must be a string")
	}
	if s == "" {
		return "", validationError(key, "cannot be empty")
	}
	return s, nil
}

func optionalStringArg(args map[string]any, key string) (string, *mcp.CallToolResult) {
	raw, present := args[key]
	if !present || raw == nil {
		return "", nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", validationError(key, "must be a string")
	}
	return value, nil
}

func notAJSONObjectError() *mcp.CallToolResult {
	return errorWithCode(CodeValidationFailed, notAJSONObjectMessage)
}

// Omitted arguments are valid for no-argument calls. Let field validators
// diagnose missing inputs on tools that require them.
func requireArgsMap(raw any) (map[string]any, *mcp.CallToolResult) {
	if raw == nil {
		return map[string]any{}, nil
	}
	args, ok := raw.(map[string]any)
	if !ok {
		return nil, notAJSONObjectError()
	}
	if args == nil {
		// A typed nil map survives the interface nil check above.
		return map[string]any{}, nil
	}
	return args, nil
}

func notAConfigObjectError() *mcp.CallToolResult {
	return errorWithCode(CodeValidationFailed, notAConfigObjectMessage)
}

// A 4xx usually means SigNoz rejected the caller's input or credentials.
// Keep client cancellations at DEBUG.
func upstreamFailureLevel(err error) slog.Level {
	level := logpkg.LevelForError(err)
	var statusErr *signozclient.HTTPStatusError
	if level == slog.LevelError && errors.As(err, &statusErr) && statusErr.StatusCode >= 400 && statusErr.StatusCode < 500 {
		return slog.LevelWarn
	}
	return level
}

func (h *Handler) logUpstreamFailure(ctx context.Context, msg string, err error, attrs ...slog.Attr) {
	level := upstreamFailureLevel(err)
	if level == slog.LevelDebug {
		msg += " (request cancelled by client)"
	}
	args := make([]any, 0, len(attrs)+1)
	for _, attr := range attrs {
		args = append(args, attr)
	}
	args = append(args, logpkg.ErrAttr(err))
	h.logger.Log(ctx, level, msg, args...)
}

// QB v5 can name missing keys in error.message or error.errors[].message.
// If the wording changes, logQueryFailure still logs the upstream failure.
var keyNotFoundPattern = regexp.MustCompile("key `([^`]+)` not found")

// A match limit alone would still scan the entire input when no key matches.
const (
	missingFilterKeysLimit    = 10
	missingFilterKeyScanLimit = 64
	missingFilterKeyMaxLen    = 256
	missingFilterKeyScanBytes = 16 << 10
)

// Only use filtered messages from recognized SigNoz errors for recovery suggestions.
func missingFilterKeys(err error) []string {
	var statusErr *signozclient.HTTPStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusBadRequest {
		return nil
	}
	parsed := signozclient.ParseUpstreamErrorBody(statusErr.Body)
	if !parsed.Recognized {
		return nil
	}
	var candidate strings.Builder
	candidate.WriteString(parsed.Message)
	for _, detail := range parsed.Details {
		candidate.WriteByte('\n')
		candidate.WriteString(detail.Message)
	}
	body := candidate.String()
	if len(body) > missingFilterKeyScanBytes {
		body = body[:missingFilterKeyScanBytes]
	}
	matches := keyNotFoundPattern.FindAllStringSubmatch(body, missingFilterKeyScanLimit)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, missingFilterKeysLimit)
	keys := make([]string, 0, missingFilterKeysLimit)
	for _, m := range matches {
		key := m[1]
		if len(key) > missingFilterKeyMaxLen {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
		if len(keys) == missingFilterKeysLimit {
			break
		}
	}
	if len(keys) == 0 {
		return nil
	}
	return keys
}

func missingKeyGuidance(keys []string, signal string) string {
	quoted := make([]string, len(keys))
	for i, key := range keys {
		quoted[i] = "`" + key + "`"
	}

	var b strings.Builder
	noun := "this workspace's data"
	if signal != "" {
		noun = "this workspace's " + signal + " data"
	}
	verb := "does"
	if len(keys) > 1 {
		verb = "do"
	}
	fmt.Fprintf(&b, "The filter references %s, which %s not exist in %s.", strings.Join(quoted, ", "), verb, noun)
	if signal == "logs" {
		b.WriteString(" Log attributes are workspace-specific: logs have no spec-mandated resource attributes, so even standard keys like service.name are only present when the log pipeline sets them.")
	}
	if signal != "" {
		fmt.Fprintf(&b, ` Discover valid keys with signoz_get_field_keys (signal=%q; fieldContext="resource" for resource attributes), then retry with an existing key`, signal)
	} else {
		b.WriteString(` Discover valid keys with signoz_get_field_keys for the queried signal (fieldContext="resource" for resource attributes), then retry with an existing key`)
	}
	if signal == "logs" {
		b.WriteString(" (for service scoping, workspaces without service.name often carry k8s.deployment.name or k8s.container.name)")
	}
	b.WriteString(", or remove the failing condition.")
	return b.String()
}

// Only the cross-signal Query Builder tool (signal == "") accepts ClickHouse SQL.
// Prefer its validator code to text matches, since parser messages can quote arbitrary SQL.
func upstreamQueryError(err error, signal string) *mcp.CallToolResult {
	res := upstreamError(err)
	fields, _ := res.StructuredContent.(map[string]any)
	if signal == "" && fields["status"] == http.StatusBadRequest {
		code, _ := fields["upstreamCode"].(string)
		if guidance := clickHouseSQLGuidance(code); guidance != "" {
			return withQueryGuidance(res, guidance)
		}
	}

	keys := missingFilterKeys(err)
	deniedQueryType, _ := telemetryDenial(err)
	var guidance string
	switch {
	case len(keys) > 0:
		guidance = missingKeyGuidance(keys, signal)
		fields["missingKeys"] = keys
	case (signal == "traces" || signal == "") && isTraceScopeFilterOnlyError(err):
		guidance = traceScopeFilterOnlyGuidance
	case strings.Contains(err.Error(), promQLMatcherParseError):
		guidance = promQLMatcherGuidance
	case strings.Contains(err.Error(), noQueriesError):
		guidance = noQueriesGuidance
	case deniedQueryType != "":
		guidance = telemetryDenialGuidance(deniedQueryType, signal)
	default:
		return res
	}
	return withQueryGuidance(res, guidance)
}

func withQueryGuidance(res *mcp.CallToolResult, guidance string) *mcp.CallToolResult {
	if len(res.Content) == 1 {
		if tc, ok := res.Content[0].(*mcp.TextContent); ok {
			tc.Text += "\n\n" + guidance
			mirrorErrorMessage(res)
		}
	}
	return res
}

func clickHouseSQLGuidance(code string) string {
	switch code {
	case "clickhouse_sql_internal_database", "clickhouse_sql_not_select":
		return `Use one SELECT on telemetry tables. Stop catalog lookups via system, information_schema, SHOW or DESCRIBE. ` +
			`For intrinsic log fields call signoz_get_field_keys(signal="logs", fieldContext="log"). Use fieldContext="body" for indexed JSON paths or signal="traces", fieldContext="span" for span fields. ` +
			`To inspect one message call signoz_search_logs(selectFields=["body"], limit=1) with the requested filters and time range. ` +
			`For SQL columns read the bundled snapshots at signoz://dashboard/clickhouse-schema-for-logs, signoz://dashboard/clickhouse-schema-for-traces or signoz://dashboard/clickhouse-schema-for-metrics. ` +
			`MCP has no live catalog, physical storage sizes, cluster topology or view refresh history. Check retention in workspace settings.`
	case "clickhouse_sql_unparseable":
		return `Check spec.query near the reported position. For variables in signoz_execute_builder_query, bind query.variables (for example {"service":{"type":"text","value":"checkout"}}) and leave $service unquoted. SigNoz quotes strings. For simple counts use signoz_aggregate_logs or signoz_aggregate_traces.`
	case "clickhouse_sql_table_function":
		return "For sample rows use SELECT 1 AS n UNION ALL SELECT 2. For stored data query a telemetry table directly."
	case "clickhouse_sql_reading_function":
		return `MCP cannot read external files or dictionaries. Use CASE for a fixed mapping or find resource attributes with signoz_get_field_keys for the signal and fieldContext="resource".`
	case "clickhouse_sql_not_single_statement":
		return "Put one SELECT in each spec.query. Use UNION ALL for compatible result sets or separate query envelopes for independent results."
	case "clickhouse_sql_readonly_override":
		return "Remove the readonly override from SETTINGS in spec.query."
	case "clickhouse_sql_parser_panic":
		return "Do not retry the same SQL. Simplify spec.query to one SELECT and report a minimal sanitized example if the parser still fails."
	default:
		return ""
	}
}

// QB returns different 400 messages for groupBy and selectFields.
var traceScopeFilterOnlyPattern = regexp.MustCompile("(?i)(`(isRoot|isEntryPoint)` can be filtered but not selected or grouped|isRoot and isEntryPoint fields are not supported in selectFields)")

const traceScopeFilterOnlyGuidance = `isRoot and isEntryPoint are filter-only trace scope selectors, not columns. Remove them from groupBy or selectFields; compare roots and non-root service entries in separate queries over the same time range with filters "isRoot = true" and "isEntryPoint = true", or use "parent_span_id != ''" for all non-root spans.`

func isTraceScopeFilterOnlyError(err error) bool {
	var statusErr *signozclient.HTTPStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusBadRequest {
		return false
	}
	parsed := signozclient.ParseUpstreamErrorBody(statusErr.Body)
	if !parsed.Recognized {
		return false
	}
	var candidate strings.Builder
	candidate.WriteString(parsed.Message)
	for _, detail := range parsed.Details {
		candidate.WriteByte('\n')
		candidate.WriteString(detail.Message)
	}
	body := candidate.String()
	if len(body) > missingFilterKeyScanBytes {
		body = body[:missingFilterKeyScanBytes]
	}
	return traceScopeFilterOnlyPattern.MatchString(body)
}

// SigNoz's filter parser stops at the "~" of a PromQL =~ or !~ matcher; its error
// lists the expected tokens but never names the Query Builder regex operator.
const (
	promQLMatcherParseError = "but got '~'"
	promQLMatcherGuidance   = "`=~` and `!~` are PromQL matchers. Query Builder filters use REGEXP and NOT REGEXP instead, for example `k8s.pod.name REGEXP 'checkout-.*'`."
)

// SigNoz gives the same error for an empty query list and the legacy request format.
const (
	noQueriesError    = "atleast one query is required"
	noQueriesGuidance = "query_range takes compositeQuery.queries, a list of {type, spec} envelopes such as {\"type\": \"builder_query\", \"spec\": {...}}; builderQueries, promQueries, and chQueries are an older request shape. signoz://query-builder/examples has a complete request per query type."
)

// SigNoz names the denied query selector in its message. If the wording
// changes, logQueryFailure reports the unrecognized denial.
const upstreamCodeAuthZForbidden = "authz_forbidden"

var telemetryDenialPattern = regexp.MustCompile(`is not authorized to perform [a-z-]+:read on resource "(builder_query|builder_sub_query|builder_ai_query|promql|clickhouse_sql)/`)

// An empty query type with denied=true means the selector could not be identified.
func telemetryDenial(err error) (queryType string, denied bool) {
	var statusErr *signozclient.HTTPStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusForbidden {
		return "", false
	}
	parsed := signozclient.ParseUpstreamErrorBody(statusErr.Body)
	if !parsed.Recognized || parsed.Code != upstreamCodeAuthZForbidden {
		return "", false
	}
	if match := telemetryDenialPattern.FindStringSubmatch(parsed.Message); match != nil {
		return match[1], true
	}
	return "", true
}

// A scoped role may allow the query once it names an authorized service or environment.
func telemetryDenialGuidance(queryType, signal string) string {
	switch queryType {
	case "promql", "clickhouse_sql":
		language := "PromQL"
		if queryType == "clickhouse_sql" {
			language = "ClickHouse SQL"
		}
		return fmt.Sprintf("Your role does not allow %s queries. If it allows Query Builder queries for some services or environments, write this as a Query Builder query that filters on one of them with `resource.service.name` or `resource.deployment.environment.name`.", language)
	}
	var b strings.Builder
	b.WriteString("If your role limits which services or environments you can query, SigNoz runs a Query Builder query only when its filter has a top-level `=` or `IN` condition that names an allowed value of `resource.service.name`, `resource.deployment.environment.name`, or `signoz.workspace.key.id`, joined to the rest of the filter with AND. It denies a bare `service.name`, a condition inside OR or NOT, and an `IN` list with any value the role does not allow.")
	if signal == "logs" || signal == "traces" {
		b.WriteString(" The `service` parameter adds `resource.service.name = '<value>'`.")
	}
	b.WriteString(" Ask the user which services or environments they can query instead of guessing values.")
	return b.String()
}

func (h *Handler) logQueryFailure(ctx context.Context, msg string, err error, attrs ...slog.Attr) {
	keys := missingFilterKeys(err)
	if len(keys) == 0 {
		if queryType, denied := telemetryDenial(err); denied && queryType == "" {
			msg += " (permission denial names no query selector; scoped-role guidance skipped)"
		}
		h.logUpstreamFailure(ctx, msg, err, attrs...)
		return
	}
	args := make([]any, 0, len(attrs)+2)
	for _, attr := range attrs {
		args = append(args, attr)
	}
	args = append(args, slog.Any("missingKeys", keys), logpkg.ErrAttr(err))
	h.logger.Log(ctx, slog.LevelWarn, msg+" (filter references keys missing from workspace field metadata)", args...)
}

func upstreamError(err error) *mcp.CallToolResult {
	var statusErr *signozclient.HTTPStatusError
	if !errors.As(err, &statusErr) {
		return errorWithCause(err, CodeUpstreamError, fmt.Sprintf("%s %s", upstreamErrorPrefix, err.Error()))
	}

	parsed := signozclient.ParseUpstreamErrorBody(statusErr.Body)
	message := fmt.Sprintf("%s %s", upstreamErrorPrefix, err.Error())
	fields := map[string]any{
		"status": statusErr.StatusCode,
	}
	if parsed.Code != "" {
		fields["upstreamCode"] = parsed.Code
	}
	if parsed.Message != "" {
		fields["upstreamMessage"] = parsed.Message
	}
	if parsed.Type != "" {
		fields["upstreamType"] = parsed.Type
	}
	if parsed.URL != "" {
		fields["upstreamURL"] = parsed.URL
	}
	if len(parsed.Suggestions) > 0 {
		fields["upstreamSuggestions"] = parsed.Suggestions
	}
	if len(parsed.Details) > 0 {
		fields["upstreamDetails"] = parsed.Details
	}
	if parsed.Retry != nil {
		fields["upstreamRetry"] = parsed.Retry
	}
	if code := statusErr.AssistantAuthCode(); code != "" {
		fields["upstreamAuth"] = map[string]string{"code": code}
	}

	return errorWithStructuredContent(upstreamCodeForStatus(statusErr.StatusCode, parsed.Type), message, fields)
}

func upstreamCodeForStatus(status int, upstreamType string) string {
	switch status {
	case http.StatusBadRequest:
		return CodeValidationFailed
	case http.StatusUnauthorized:
		return CodeUnauthorized
	case http.StatusForbidden:
		return CodePermissionDenied
	case http.StatusNotFound:
		return CodeNotFound
	case http.StatusConflict:
		return CodeConflict
	case http.StatusTooManyRequests:
		return CodeRateLimited
	case http.StatusNotImplemented:
		return CodeUnsupported
	case http.StatusUnavailableForLegalReasons:
		return CodeLicenseUnavailable
	case statusClientClosedConnection:
		return CodeCanceled
	case http.StatusGatewayTimeout:
		return CodeTimeout
	default:
		if status == http.StatusServiceUnavailable {
			switch upstreamType {
			case "canceled":
				return CodeCanceled
			case "timeout":
				return CodeTimeout
			}
		}
		return CodeUpstreamError
	}
}

func appendAuthorizationOperation(res *mcp.CallToolResult, toolName string) {
	structured, code := toolerrors.NormalizeStructuredContent(res.StructuredContent)
	// A failed read after a successful write must never prompt a second write.
	if committed, _ := structured["mutationCommitted"].(bool); committed {
		return
	}
	status, ok := structured["status"].(int)
	if !ok {
		return
	}

	var recovery string
	switch {
	case status == http.StatusUnauthorized && code == CodeUnauthorized:
		recovery = fmt.Sprintf("Authentication failed for `%s`. Re-authenticate with valid SigNoz credentials, then retry only this operation.", toolName)
	case status == http.StatusForbidden && code == CodePermissionDenied:
		recovery = fmt.Sprintf("Permission denied for `%s`. Request access to this SigNoz operation, then retry only this operation.", toolName)
	default:
		return
	}

	for i, content := range res.Content {
		text, ok := mcp.AsTextContent(content)
		if !ok {
			continue
		}
		text.Text += "\n\n" + recovery
		res.Content[i] = text
		return
	}
}

func boundedErrorDetail(detail string) string {
	return logpkg.TruncBody([]byte(strings.TrimSpace(detail)))
}

// StructuredContent must match the first text block used by older clients.
// UseNumber prevents rounding integers above 2^53. Raw QB responses stay text-only.
func structuredResult(jsonPayload []byte) *mcp.CallToolResult {
	dec := json.NewDecoder(bytes.NewReader(jsonPayload))
	dec.UseNumber()
	var structured any
	if err := dec.Decode(&structured); err != nil {
		return mcp.NewToolResultText(string(jsonPayload))
	}
	// A second value or trailing junk would leave StructuredContent incomplete.
	if err := dec.Decode(new(any)); err != io.EOF {
		return mcp.NewToolResultText(string(jsonPayload))
	}
	return mcp.NewToolResultStructured(structured, string(jsonPayload))
}

// Helpers can return both validation and upstream failures. Only the latter
// should go through upstreamError so clients receive the correct recovery code.
type upstreamFetchError struct{ err error }

func (e *upstreamFetchError) Error() string { return e.err.Error() }
func (e *upstreamFetchError) Unwrap() error { return e.err }

func markUpstream(err error) error {
	if err == nil {
		return nil
	}
	return &upstreamFetchError{err: err}
}

func asUpstreamResult(err error) (*mcp.CallToolResult, bool) {
	var ufe *upstreamFetchError
	if errors.As(err, &ufe) {
		return upstreamError(err), true
	}
	return nil, false
}
