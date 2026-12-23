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

// Shared error/validation string helpers used across the MCP tool handlers.
// Converging on these keeps the strings uniform so the AI assistant can tell a
// user/parameter mistake (fix and re-call) apart from an upstream SigNoz
// failure (inspect status/code before retrying).
//
// Error results also carry a machine-readable `code` via StructuredContent
// (and sometimes extra fields like status), so clients can branch on stable
// fields instead of string-matching prose, plus the text as `message`.

const (
	// validationErrorPrefix is the canonical prefix for all parameter/validation failures.
	validationErrorPrefix = "Parameter validation failed:"

	// upstreamErrorPrefix marks failures originating from the SigNoz backend
	// (any client API call), giving the LLM a detectable signal to distinguish
	// them from a local parameter mistake.
	upstreamErrorPrefix = "SigNoz API error:"

	// notAJSONObjectMessage guards read-only tools whose arguments payload is not a JSON object.
	notAJSONObjectMessage = "invalid arguments format: expected JSON object"

	// notAConfigObjectMessage is the body-carrying-tool variant (create/update tools whose payload is the resource body).
	notAConfigObjectMessage = `Parameter validation failed: the configuration object is empty or improperly formatted.`
)

// Error-code taxonomy surfaced in StructuredContent on error results. Keep this
// set small and stable — it is a contract MCP clients branch on. Values mirror
// the docs tools' {code,...} pattern (internal/docs/errors.go).
const (
	// CodeValidationFailed marks a fixable parameter/validation mistake: the
	// caller should correct the arguments and retry. Emitted by local
	// validation helpers and upstream HTTP 400 responses.
	CodeValidationFailed = toolerrors.CodeValidationFailed

	// CodeUpstreamError marks a generic SigNoz backend failure. Emitted by
	// upstreamError when no more precise status-derived code applies.
	CodeUpstreamError = toolerrors.CodeUpstreamError

	// CodeUnauthorized marks a SigNoz backend 401. The caller should re-authenticate
	// or provide valid credentials rather than blindly retrying.
	CodeUnauthorized = toolerrors.CodeUnauthorized

	// CodePermissionDenied marks a SigNoz backend 403. The caller should ask for
	// permissions or use an account with the required role.
	CodePermissionDenied = toolerrors.CodePermissionDenied

	// CodeNotFound marks a missing resource (bad id/uuid) — re-discover the id
	// rather than blindly retry. Emitted by local guards and upstream HTTP 404s.
	CodeNotFound = toolerrors.CodeNotFound

	// CodeConflict marks an upstream HTTP 409.
	CodeConflict = toolerrors.CodeConflict

	// CodeRateLimited marks an upstream HTTP 429.
	CodeRateLimited = toolerrors.CodeRateLimited

	// CodeUnsupported marks an upstream HTTP 501.
	CodeUnsupported = toolerrors.CodeUnsupported

	// CodeLicenseUnavailable marks an upstream HTTP 451.
	CodeLicenseUnavailable = toolerrors.CodeLicenseUnavailable

	// CodeCanceled marks an upstream/client-closed HTTP 499.
	CodeCanceled = toolerrors.CodeCanceled

	// CodeTimeout marks an upstream HTTP timeout response.
	CodeTimeout = toolerrors.CodeTimeout

	// CodeInternalError marks a server-side result-shaping or serialization
	// defect. The caller cannot repair this by changing tool arguments.
	CodeInternalError = toolerrors.CodeInternalError
)

const statusClientClosedConnection = 499

// errorWithCode builds an error result whose text block is message and whose
// StructuredContent carries {"code": code, "message": message}.
func errorWithCode(code, message string) *mcp.CallToolResult {
	return errorWithStructuredContent(code, message, nil)
}

// clientError classifies GetClient failures. GetClient currently fails only
// when the request context does not contain tenant credentials.
func clientError(err error) *mcp.CallToolResult {
	return errorWithCode(CodeUnauthorized, err.Error())
}

func upstreamResponseError(message string) *mcp.CallToolResult {
	return errorWithCode(CodeUpstreamError, message)
}

func validationResult(message string) *mcp.CallToolResult {
	return errorWithCode(CodeValidationFailed, message)
}

// InternalErrorResult reports local server-side shaping or serialization
// failures that callers cannot correct through tool arguments.
func InternalErrorResult(message string) *mcp.CallToolResult {
	return errorWithCode(CodeInternalError, message)
}

// errorWithCause preserves cancellation and deadline identity while using the
// supplied code for ordinary failures at the call site.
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

// errorMessageKey carries an error result's text in StructuredContent, because
// Codex and VS Code show the model only StructuredContent when a result has it.
const errorMessageKey = "message"

// mirrorErrorMessage sets StructuredContent "message" to the result's text
// blocks joined by blank lines. Call it again after any later change to the text.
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

// ensureCodedToolError is the final safety net for registered tool handlers.
// Specific call sites should still choose the most accurate stable code.
func ensureCodedToolError(res *mcp.CallToolResult) (*mcp.CallToolResult, bool) {
	if res == nil || !res.IsError {
		return res, false
	}
	existing, code := toolerrors.NormalizeStructuredContent(res.StructuredContent)
	if code != "" {
		return res, false
	}
	// MCP structuredContent is object-shaped. Invalid non-object values cannot
	// be merged, so the fallback replaces them while preserving the text block.
	structured := map[string]any{"code": CodeInternalError}
	for key, value := range existing {
		if key != "code" {
			structured[key] = value
		}
	}
	res.StructuredContent = structured
	return res, true
}

// validationError builds a canonical result of the form:
// Parameter validation failed: "<field>" <reason>
// reason is a clause that follows the quoted field, e.g. "must be a string".
func validationError(field, reason string) *mcp.CallToolResult {
	return errorWithCode(CodeValidationFailed, fmt.Sprintf(`%s %q %s`, validationErrorPrefix, field, reason))
}

// validationErrorf is validationError with a printf-style reason, for call
// sites that interpolate values into the reason.
func validationErrorf(field, reasonFormat string, args ...any) *mcp.CallToolResult {
	return validationError(field, fmt.Sprintf(reasonFormat, args...))
}

// requireStringArg reads a required string argument, returning a two-tier
// canonical error: "must be a string" for a wrong-typed value, "cannot be
// empty" for a missing or empty one (so wrong-type and absence are not conflated).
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

// optionalStringArg treats a missing or empty value as absent and rejects any
// other type, so a wrong-typed value is never dropped silently.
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

// notAJSONObjectError is the shared guard result for a non-object arguments payload.
func notAJSONObjectError() *mcp.CallToolResult {
	return errorWithCode(CodeValidationFailed, notAJSONObjectMessage)
}

// requireArgsMap normalizes the raw MCP arguments payload into a JSON object map.
// A nil payload is treated as an empty map (the common omitted-args / no-args
// call) so the per-field checks own the diagnosis — emitting a specific
// `"<field>" cannot be empty` rather than mislabeling it as malformed JSON and
// rejecting valid no-args list calls. A non-nil, non-object payload (array,
// string, scalar) returns the shared JSON-object guard.
func requireArgsMap(raw any) (map[string]any, *mcp.CallToolResult) {
	if raw == nil {
		return map[string]any{}, nil
	}
	args, ok := raw.(map[string]any)
	if !ok {
		return nil, notAJSONObjectError()
	}
	if args == nil {
		// Typed-nil map (JSON "arguments": null): normalize to a non-nil empty map.
		return map[string]any{}, nil
	}
	return args, nil
}

// notAConfigObjectError is the body-carrying-tool variant of the arguments guard.
func notAConfigObjectError() *mcp.CallToolResult {
	return errorWithCode(CodeValidationFailed, notAConfigObjectMessage)
}

// upstreamFailureLevel picks the severity for a failed outbound call:
// context.Canceled (the MCP client went away) is DEBUG, a 4xx is WARN because
// SigNoz rejected the caller's input or credentials and the tool result
// carries the code, and everything else, including timeouts and 5xx, is ERROR.
func upstreamFailureLevel(err error) slog.Level {
	level := logpkg.LevelForError(err)
	var statusErr *signozclient.HTTPStatusError
	if level == slog.LevelError && errors.As(err, &statusErr) && statusErr.StatusCode >= 400 && statusErr.StatusCode < 500 {
		return slog.LevelWarn
	}
	return level
}

// logUpstreamFailure logs a failed outbound call (SigNoz backend, template
// fetch) at upstreamFailureLevel. The record is always emitted, never
// dropped (fail open, never fail silent).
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

// keyNotFoundPattern matches the QB v5 key-resolution failure in a 400 body;
// the wording is stable across backend generations (inline in error.message or
// in error.errors[].message). If the backend rewords it, detection fails open
// and logQueryFailure's ERROR-level fallback is the drift signal.
var keyNotFoundPattern = regexp.MustCompile("key `([^`]+)` not found")

// Bounds on processing the upstream-controlled 400 body (up to 64 MiB): scan
// only the first missingFilterKeyScanBytes (a match cap alone would still walk
// the whole body), examine at most missingFilterKeyScanLimit matches, drop keys
// longer than missingFilterKeyMaxLen, surface at most missingFilterKeysLimit.
const (
	missingFilterKeysLimit    = 10
	missingFilterKeyScanLimit = 64
	missingFilterKeyMaxLen    = 256
	missingFilterKeyScanBytes = 16 << 10
)

// missingFilterKeys extracts the filter keys a QB v5 400 reported as absent from
// the workspace's field metadata. It scans only the bounded, filtered summary
// and detail messages of a positively recognized SigNoz error envelope.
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

// missingKeyGuidance builds the recovery instructions appended to a key-not-found
// error. Field keys are workspace- and signal-specific: logs carry no spec-mandated
// resource attributes (even service.name is only present when the pipeline sets it),
// so the guidance steers the agent to discover real keys instead of retrying blind.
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

// SigNoz rejects isRoot and isEntryPoint with HTTP 400 using two messages:
// "`<field>` can be filtered but not selected or grouped" from column
// resolution (groupBy) and
// "isRoot and isEntryPoint fields are not supported in selectFields" from
// request validation (raw/trace selectFields).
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

// SigNoz answers a request with no compositeQuery.queries this way, including
// one written in the older builderQueries, promQueries, or chQueries shape,
// without naming the shape it expects.
const (
	noQueriesError    = "atleast one query is required"
	noQueriesGuidance = "query_range takes compositeQuery.queries, a list of {type, spec} envelopes such as {\"type\": \"builder_query\", \"spec\": {...}}; builderQueries, promQueries, and chQueries are an older request shape. signoz://query-builder/examples has a complete request per query type."
)

// SigNoz denies a telemetry query the caller's role does not cover with code
// authz_forbidden and names the selector it checked, as in `user/<id> is not
// authorized to perform logs:read on resource "builder_query/*"`. If SigNoz
// rewords it, logQueryFailure reports the unmatched denial.
const upstreamCodeAuthZForbidden = "authz_forbidden"

var telemetryDenialPattern = regexp.MustCompile(`is not authorized to perform [a-z-]+:read on resource "(builder_query|builder_sub_query|builder_ai_query|promql|clickhouse_sql)/`)

// telemetryDenial reports whether err is SigNoz's authz_forbidden 403 and, when
// its message names the query selector SigNoz checked, that selector's query type.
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

// telemetryDenialGuidance explains the filter a role scoped to services or
// environments needs, so an agent can rewrite the query instead of only asking
// for access. signal is "logs"/"traces" for the tools with a service shortcut.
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

// logQueryFailure is the QB v5 tools' variant of logUpstreamFailure: a 400 whose
// filter references keys absent from the workspace's metadata is an expected agent
// mistake (the tool result carries the recovery guidance), so it logs at WARN with
// the missing keys attached — still always emitted, never dropped. Everything else
// keeps logUpstreamFailure's severity contract.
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

// upstreamError wraps a SigNoz backend client error with the uniform text prefix
// and the most specific structured code we can derive from the HTTP response.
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

// structuredResult is the success-path wrapper for tools whose output JSON is
// CODE-CONTROLLED — this server builds the envelope, so the same JSON is carried
// in BOTH the text block (block 0, for back-compat) and StructuredContent. Raw
// QB passthrough tools (search/aggregate/query_metrics) instead return the
// backend's variable, upstream-owned JSON verbatim and stay text-only.
//
// jsonPayload must be the exact bytes placed in the text block so the two
// representations never diverge. It is decoded with a json.Number-mode decoder
// so large SigNoz integers (> 2^53) are preserved exactly — a plain unmarshal
// into `any` routes numbers through float64 and would silently round them,
// making StructuredContent disagree with the byte-faithful text block.
func structuredResult(jsonPayload []byte) *mcp.CallToolResult {
	dec := json.NewDecoder(bytes.NewReader(jsonPayload))
	dec.UseNumber()
	var structured any
	if err := dec.Decode(&structured); err != nil {
		// Fail open: invalid JSON (shouldn't happen for a code-controlled tool)
		// falls back to a plain text result rather than erroring.
		return mcp.NewToolResultText(string(jsonPayload))
	}
	// Require exactly one JSON value: trailing junk or a second value would make
	// `structured` cover only part of block 0, so fail open to text-only.
	if err := dec.Decode(new(any)); err != io.EOF {
		return mcp.NewToolResultText(string(jsonPayload))
	}
	return mcp.NewToolResultStructured(structured, string(jsonPayload))
}

// upstreamFetchError tags an error as upstream-originated inside a helper that
// otherwise mixes upstream and local-validation failures (e.g.
// resolveFormulaSubQuery), so the caller can route only the upstream path
// through upstreamError() and leave the local validation errors raw.
type upstreamFetchError struct{ err error }

func (e *upstreamFetchError) Error() string { return e.err.Error() }
func (e *upstreamFetchError) Unwrap() error { return e.err }

// markUpstream tags err as an upstream-client failure (detectable via
// asUpstreamResult). Returns nil when err is nil.
func markUpstream(err error) error {
	if err == nil {
		return nil
	}
	return &upstreamFetchError{err: err}
}

// asUpstreamResult returns a uniform upstreamError result (and true) when err's
// chain contains an upstreamFetchError; otherwise (nil, false).
func asUpstreamResult(err error) (*mcp.CallToolResult, bool) {
	var ufe *upstreamFetchError
	if errors.As(err, &ufe) {
		return upstreamError(err), true
	}
	return nil, false
}
