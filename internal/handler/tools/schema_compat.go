package tools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	otelpkg "github.com/SigNoz/signoz-mcp-server/pkg/otel"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
	"github.com/google/jsonschema-go/jsonschema"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const (
	// InputValidationNoticePrefix marks the advisory text block appended to a
	// successful result whose arguments mismatched the advertised schema.
	inputValidationNoticePrefix = "Input validation notice:"
	maxValidationMetadataLength = 96

	undeclaredArgumentPath       = "<undeclared>"
	undeclaredArgumentConstraint = "undeclared_argument"
	validationLogInterval        = time.Minute
	inputValidationNoticeAdvice  = " The call still ran best-effort: mismatched values may have been ignored or replaced with defaults. Adjust the flagged parameter(s) and re-call if the results look off."

	// Bounds on the client-chosen key names an ignored-arguments notice repeats.
	maxReflectedArgumentNames  = 10
	maxReflectedArgumentLength = 64
)

type validationLogState struct {
	nextAllowedUnixNano atomic.Int64
}

type compiledToolSchema struct {
	validator      *jsonschema.Resolved
	diagnostic     *jsonschema.Resolved
	properties     []string
	requiredFields []string
}

type validationMismatch struct {
	parameters []string
	path       string
	constraint string
}

var schemaMapFields = map[string]struct{}{
	"$defs":             {},
	"definitions":       {},
	"dependentSchemas":  {},
	"patternProperties": {},
	"properties":        {},
}

var schemaValueFields = map[string]struct{}{
	"additionalItems":       {},
	"additionalProperties":  {},
	"contains":              {},
	"else":                  {},
	"if":                    {},
	"items":                 {},
	"not":                   {},
	"propertyNames":         {},
	"then":                  {},
	"unevaluatedItems":      {},
	"unevaluatedProperties": {},
}

var schemaArrayFields = map[string]struct{}{
	"allOf":       {},
	"anyOf":       {},
	"oneOf":       {},
	"prefixItems": {},
}

func (h *Handler) addTool(s *mcp.Server, tool mcp.Tool, handler mcp.ToolHandlerFunc) {
	tool = cloneTool(tool)
	normalizeToolSchemas(&tool)

	input, inputErr := compileToolSchema(tool.Name, "input", inputSchemaJSON(tool))
	if inputErr != nil {
		h.recordSchemaCompileFailure(context.Background(), tool.Name, "input", inputErr)
	}
	output, outputErr := compileToolSchema(tool.Name, "output", outputSchemaJSON(tool))
	if outputErr != nil {
		h.recordSchemaCompileFailure(context.Background(), tool.Name, "output", outputErr)
	}

	if input != nil || output != nil {
		handler = h.validationDecorator(tool.Name, input, output, handler)
	}
	h.rememberValidatedTool(s, tool.Name, handler)
	handler = h.errorCodeDecorator(tool.Name, handler)
	handler = h.toolInvocationDecorator(tool.Name, handler)
	h.registerTool(s, tool, handler)
}

// toolInvocationDecorator is the repository-owned safety boundary around every
// registered tool. The official SDK intentionally does not recover panics.
// Keep panic details operator-side and return the same coded error channel used
// by ordinary tool failures instead of leaking a panic value as JSON-RPC text.
func (h *Handler) toolInvocationDecorator(toolName string, next mcp.ToolHandlerFunc) mcp.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (result *mcp.CallToolResult, err error) {
		ctx = util.SetToolName(ctx, toolName)
		if h.logger != nil {
			h.logger.DebugContext(ctx, "tool call started")
		}
		defer func() {
			if recover() == nil {
				return
			}
			if h.logger != nil {
				h.logger.ErrorContext(ctx, "tool handler panic recovered",
					slog.String("gen_ai.tool.name", toolName),
					logpkg.ErrAttr(fmt.Errorf("tool handler panic")),
					slog.String("stack", logpkg.TruncBody(debug.Stack())))
			}
			result = InternalErrorResult("Internal server error: tool handler failed unexpectedly. Retry once; if it persists, report this as a server bug.")
			err = nil
		}()
		return next(ctx, req)
	}
}

func cloneTool(tool mcp.Tool) mcp.Tool {
	clone := tool
	clone.InputSchema = cloneSchemaValue(tool.InputSchema)
	clone.OutputSchema = cloneSchemaValue(tool.OutputSchema)
	if tool.Annotations != nil {
		annotations := *tool.Annotations
		if tool.Annotations.DestructiveHint != nil {
			value := *tool.Annotations.DestructiveHint
			annotations.DestructiveHint = &value
		}
		if tool.Annotations.OpenWorldHint != nil {
			value := *tool.Annotations.OpenWorldHint
			annotations.OpenWorldHint = &value
		}
		clone.Annotations = &annotations
	}
	clone.Icons = append([]mcp.Icon(nil), tool.Icons...)
	return clone
}

func cloneSchemaValue(schema any) any {
	if schema == nil {
		return nil
	}
	b, err := json.Marshal(schema)
	if err != nil {
		panic(fmt.Errorf("clone tool schema (type %T): marshal: %w", schema, err))
	}
	return append(json.RawMessage(nil), b...)
}

// AddTool exposes the production registration path to server composition and
// end-to-end tests while keeping all built-in registrations on h.addTool.
func (h *Handler) AddTool(s *mcp.Server, tool mcp.Tool, handler mcp.ToolHandlerFunc) {
	h.addTool(s, tool, handler)
}

func inputSchemaJSON(tool mcp.Tool) json.RawMessage {
	if tool.InputSchema == nil {
		return nil
	}
	b, _ := json.Marshal(tool.InputSchema)
	return b
}

func outputSchemaJSON(tool mcp.Tool) json.RawMessage {
	if tool.OutputSchema == nil {
		return nil
	}
	b, _ := json.Marshal(tool.OutputSchema)
	return b
}

type compiledSchemaKey struct {
	toolName  string
	direction string
	schema    [sha256.Size]byte
}

// compiledSchemas shares compiled schemas between handlers in one process. Compiling the full
// catalog dominates registration, and tests register it hundreds of times. Entries are read-only
// after compilation, and the schema digest in the key keeps a changed schema from reusing one.
var compiledSchemas sync.Map // compiledSchemaKey -> *compiledToolSchema

func compileToolSchema(toolName, direction string, raw json.RawMessage) (*compiledToolSchema, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	key := compiledSchemaKey{toolName: toolName, direction: direction, schema: sha256.Sum256(raw)}
	if cached, ok := compiledSchemas.Load(key); ok {
		return cached.(*compiledToolSchema), nil
	}
	compiled, err := compileToolSchemaUncached(toolName, direction, raw)
	if err != nil {
		return nil, err
	}
	shared, _ := compiledSchemas.LoadOrStore(key, compiled)
	return shared.(*compiledToolSchema), nil
}

func compileToolSchemaUncached(toolName, direction string, raw json.RawMessage) (*compiledToolSchema, error) {
	var schema jsonschema.Schema
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil, fmt.Errorf("decode schema: %w", err)
	}
	resourceURL := fmt.Sprintf("mem:///signoz/tools/%s/%s-schema.json", toolName, direction)
	validator, err := schema.Resolve(&jsonschema.ResolveOptions{BaseURI: resourceURL})
	if err != nil {
		return nil, fmt.Errorf("compile schema: %w", err)
	}

	properties := make([]string, 0, len(schema.Properties))
	for name := range schema.Properties {
		properties = append(properties, name)
	}
	sort.Strings(properties)
	requiredFields := append([]string(nil), schema.Required...)
	sort.Strings(requiredFields)

	var diagnostic *jsonschema.Resolved
	if len(properties) > 0 {
		// Keep only the keywords needed to validate one declared top-level
		// property at a time. Local definitions remain available so schemas such
		// as the dashboard spec can still resolve their internal references.
		probe := &jsonschema.Schema{
			Schema:      schema.Schema,
			Type:        "object",
			Properties:  schema.Properties,
			Defs:        schema.Defs,
			Definitions: schema.Definitions,
		}
		probeURL := fmt.Sprintf("mem:///signoz/tools/%s/%s-diagnostic-schema.json", toolName, direction)
		// Diagnosis is advisory. If a future schema cannot compile independently,
		// retain the primary validator and fall back to <root>/schema metadata.
		diagnostic, _ = probe.Resolve(&jsonschema.ResolveOptions{BaseURI: probeURL})
	}

	return &compiledToolSchema{
		validator:      validator,
		diagnostic:     diagnostic,
		properties:     properties,
		requiredFields: requiredFields,
	}, nil
}

// validationDecorator owns schema validation and never rejects a call.
// Input mismatches and undeclared arguments the handler did not take are
// served best-effort with an in-band notice appended to the successful result,
// so agents that read results can self-correct while agents that don't still
// get a usable answer. Output mismatches and missing structured content are
// telemetry-only (fail open, never silent): they are our defects, not the
// caller's.
func (h *Handler) validationDecorator(toolName string, input, output *compiledToolSchema, next mcp.ToolHandlerFunc) mcp.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var notices, undeclared []string
		if input != nil {
			if err := validateArguments(input.validator, req); err != nil {
				mismatch := diagnoseValidationMismatch(input, req.Params.Arguments, true)
				h.recordValidationMismatch(ctx, req, toolName, "input", mismatch.path, mismatch.constraint)
				notices = append(notices, inputValidationNotice(mismatch))
			}
			if undeclared = undeclaredArguments(input, req.Params.Arguments); len(undeclared) > 0 {
				h.recordUndeclaredArguments(ctx, req, toolName, undeclared)
			}
		}
		var use *argumentUse
		if len(undeclared) > 0 {
			ctx, use = withArgumentUse(ctx)
		}

		result, err := next(ctx, req)
		if err != nil || result == nil {
			return result, err
		}
		if !result.IsError {
			if ignored := use.unhandled(undeclared); len(ignored) > 0 {
				notices = append(notices, ignoredArgumentsNotice(ignored))
			}
			appendNotes(ctx, h.logger, result, notices...)
		}
		if result.IsError || output == nil {
			return result, nil
		}
		if result.StructuredContent == nil {
			h.recordMissingStructuredContent(ctx, req, toolName)
			return result, nil
		}
		if err := validateSchemaValue(output.validator, result.StructuredContent, false); err != nil {
			mismatch := diagnoseValidationMismatch(output, result.StructuredContent, false)
			h.recordValidationMismatch(ctx, req, toolName, "output", mismatch.path, mismatch.constraint)
		}
		return result, nil
	}
}

func (h *Handler) errorCodeDecorator(toolName string, next mcp.ToolHandlerFunc) mcp.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		result, err := next(ctx, req)
		if err != nil || result == nil || !result.IsError {
			return result, err
		}
		result, appliedFallback := ensureCodedToolError(result)
		appendAuthorizationOperation(result, toolName)
		// Handlers and the step above can add text after construction.
		mirrorErrorMessage(result)
		if !appliedFallback {
			return result, nil
		}
		if h.logger != nil {
			h.logger.WarnContext(ctx, "tool returned an uncoded error result; applying fallback",
				slog.String("gen_ai.tool.name", toolName),
				slog.String("fallback.code", CodeInternalError))
		}
		return result, nil
	}
}

// validateArguments receives the ordinary JSON tree decoded once at the
// server boundary (or by the adapter in focused handler tests).
func validateArguments(schema *jsonschema.Resolved, req mcp.CallToolRequest) error {
	value := req.Params.Arguments
	if value == nil {
		value = map[string]any{}
	}
	return schema.Validate(value)
}

func validateSchemaValue(schema *jsonschema.Resolved, value any, nilAsObject bool) error {
	if value == nil && nilAsObject {
		value = map[string]any{}
	}
	b, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode validation value: %w", err)
	}
	if err := json.Unmarshal(b, &value); err != nil {
		return fmt.Errorf("decode validation value: %w", err)
	}
	return schema.Validate(value)
}

// diagnoseValidationMismatch attributes a failed full-schema validation using
// only repository-owned schema metadata. It never parses validator error text
// and never reflects client-provided keys into responses or metric dimensions.
func diagnoseValidationMismatch(schema *compiledToolSchema, value any, nilAsObject bool) validationMismatch {
	if value == nil && nilAsObject {
		value = map[string]any{}
	}
	object, ok := value.(map[string]any)
	if !ok {
		return validationMismatch{path: "<root>", constraint: "type"}
	}

	constraints := make(map[string]string)
	for _, name := range schema.requiredFields {
		if _, present := object[name]; !present {
			constraints[name] = "required"
		}
	}
	if schema.diagnostic != nil {
		for _, name := range schema.properties {
			propertyValue, present := object[name]
			if !present {
				continue
			}
			if err := schema.diagnostic.Validate(map[string]any{name: propertyValue}); err != nil {
				constraints[name] = "schema"
			}
		}
	}

	parameters := make([]string, 0, len(constraints))
	for name := range constraints {
		parameters = append(parameters, name)
	}
	sort.Strings(parameters)
	if len(parameters) == 0 {
		return validationMismatch{path: "<root>", constraint: "schema"}
	}
	if len(parameters) == 1 {
		name := parameters[0]
		return validationMismatch{
			parameters: parameters,
			path:       boundedMetadata(name),
			constraint: constraints[name],
		}
	}

	constraint := constraints[parameters[0]]
	for _, name := range parameters[1:] {
		if constraints[name] != constraint {
			constraint = "schema"
			break
		}
	}
	return validationMismatch{parameters: parameters, path: "<multiple>", constraint: constraint}
}

// inputValidationNotice is appended to a successful result when the arguments
// did not match the advertised schema. Parameter names come only from the
// advertised schema; values and validator-library error text never reach the
// client. Wording stays soft because handlers may still normalize the input.
func inputValidationNotice(mismatch validationMismatch) string {
	var detail string
	switch len(mismatch.parameters) {
	case 0:
		detail = " the arguments did not fully match this tool's input schema."
	case 1:
		if mismatch.constraint == "required" {
			detail = fmt.Sprintf(" required parameter %q was missing.", mismatch.parameters[0])
		} else {
			detail = fmt.Sprintf(" parameter %q did not fully match its advertised schema.", mismatch.parameters[0])
		}
	default:
		if mismatch.constraint == "required" {
			detail = fmt.Sprintf(" required parameters %s were missing.", quotedParameterList(mismatch.parameters))
		} else {
			detail = fmt.Sprintf(" parameters %s did not fully match their advertised schemas.", quotedParameterList(mismatch.parameters))
		}
	}
	return inputValidationNoticePrefix + detail + inputValidationNoticeAdvice
}

// ignoredArgumentsNotice is appended to a successful result whose arguments
// included undeclared keys the handler did not mark as handled. The keys are the
// caller's own, but only short identifier-like names are repeated back; any
// other name is only counted.
func ignoredArgumentsNotice(names []string) string {
	var listed []string
	for _, name := range names {
		if len(listed) < maxReflectedArgumentNames && reflectableArgumentName(name) {
			listed = append(listed, name)
		}
	}
	unlisted := len(names) - len(listed)

	var subject string
	switch {
	case len(listed) == 0:
		subject = countedNoun(unlisted, "argument", "arguments")
	case len(listed) == 1 && unlisted == 0:
		subject = fmt.Sprintf("the argument %q", listed[0])
	case unlisted == 0:
		subject = "the arguments " + quotedParameterList(listed)
	default:
		subject = "the arguments " + joinList(append(quoteEach(listed), countedNoun(unlisted, "other", "others")))
	}
	it, they, was := "them", "they", "were"
	if len(names) == 1 {
		it, they, was = "it", "it", "was"
	}
	return fmt.Sprintf("%s this tool ignored %s because its input schema does not declare %s, so the call ran without %s. If %s %s meant to change the result, re-call using the parameters this tool declares.",
		inputValidationNoticePrefix, subject, it, it, they, was)
}

func countedNoun(count int, singular, plural string) string {
	if count == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %s", count, plural)
}

func reflectableArgumentName(name string) bool {
	if name == "" || len(name) > maxReflectedArgumentLength {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_':
		case i > 0 && (r >= '0' && r <= '9' || r == '.' || r == '-'):
		default:
			return false
		}
	}
	return true
}

func quotedParameterList(parameters []string) string {
	return joinList(quoteEach(parameters))
}

func quoteEach(values []string) []string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = fmt.Sprintf("%q", value)
	}
	return quoted
}

func joinList(items []string) string {
	switch len(items) {
	case 1:
		return items[0]
	case 2:
		return items[0] + " and " + items[1]
	}
	return strings.Join(items[:len(items)-1], ", ") + ", and " + items[len(items)-1]
}

func boundedMetadata(value string) string {
	value = strings.TrimSpace(strings.SplitN(value, "\n", 2)[0])
	if len(value) > maxValidationMetadataLength {
		value = value[:maxValidationMetadataLength]
	}
	return value
}

func (h *Handler) recordValidationMismatch(ctx context.Context, req mcp.CallToolRequest, toolName, direction, path, constraint string) {
	if h.logger.Enabled(ctx, slog.LevelWarn) {
		if h.shouldLogValidationRequest(toolName, direction, path, constraint) {
			h.logger.WarnContext(ctx, "tool schema validation mismatch (repeats rate-limited; see mcp.tool.validation.mismatches)",
				slog.String("gen_ai.tool.name", toolName),
				slog.String("validation.direction", direction),
				slog.String("validation.path", path),
				slog.String("validation.constraint", constraint),
				slog.String("mcp.request", logpkg.RedactedTruncAny(req)))
		}
	}
	if h.meters != nil {
		attrs := []attribute.KeyValue{
			attribute.String("gen_ai.tool.name", toolName),
			attribute.String("validation.direction", direction),
			attribute.String("validation.path", path),
			attribute.String("validation.constraint", constraint),
		}
		attrs = otelpkg.AppendClientSource(ctx, attrs)
		h.meters.ToolValidationMismatches.Add(ctx, 1, metric.WithAttributes(attrs...))
	}
}

// undeclaredArguments lists the top-level argument keys the tool's input
// schema does not declare. Input schemas are opened, so the validator never
// flags them; ignoredArgumentsNotice reports the ones the handler doesn't take.
func undeclaredArguments(schema *compiledToolSchema, arguments any) []string {
	object, ok := arguments.(map[string]any)
	if !ok {
		return nil
	}
	var undeclared []string
	for name := range object {
		if _, declared := slices.BinarySearch(schema.properties, name); !declared {
			undeclared = append(undeclared, name)
		}
	}
	sort.Strings(undeclared)
	return undeclared
}

// recordUndeclaredArguments counts every undeclared key, including the aliases
// a handler still reads. The key names are client-chosen, so they go only into
// the log, never into metric dimensions or limiter keys.
func (h *Handler) recordUndeclaredArguments(ctx context.Context, req mcp.CallToolRequest, toolName string, names []string) {
	if h.logger.Enabled(ctx, slog.LevelWarn) && h.shouldLogValidationRequest(toolName, "input", undeclaredArgumentPath, undeclaredArgumentConstraint) {
		h.logger.WarnContext(ctx, "tool called with arguments its input schema does not declare (repeats rate-limited; see mcp.tool.validation.mismatches)",
			slog.String("gen_ai.tool.name", toolName),
			slog.String("validation.undeclared_arguments", boundedMetadata(strings.Join(names, ","))),
			slog.String("mcp.request", logpkg.RedactedTruncAny(req)))
	}
	if h.meters != nil {
		attrs := []attribute.KeyValue{
			attribute.String("gen_ai.tool.name", toolName),
			attribute.String("validation.direction", "input"),
			attribute.String("validation.path", undeclaredArgumentPath),
			attribute.String("validation.constraint", undeclaredArgumentConstraint),
		}
		attrs = otelpkg.AppendClientSource(ctx, attrs)
		h.meters.ToolValidationMismatches.Add(ctx, 1, metric.WithAttributes(attrs...))
	}
}

func (h *Handler) recordSchemaCompileFailure(ctx context.Context, toolName, direction string, err error) {
	h.logger.ErrorContext(ctx, "tool schema compilation failed; validation disabled for schema",
		slog.String("gen_ai.tool.name", toolName),
		slog.String("validation.direction", direction),
		slog.String("error", boundedMetadata(err.Error())))
	if h.meters != nil {
		h.meters.ToolSchemaCompileFailures.Add(ctx, 1, metric.WithAttributes(
			attribute.String("gen_ai.tool.name", toolName),
			attribute.String("validation.direction", direction)))
	}
}

func (h *Handler) recordMissingStructuredContent(ctx context.Context, req mcp.CallToolRequest, toolName string) {
	if h.logger.Enabled(ctx, slog.LevelWarn) {
		if h.shouldLogValidationRequest(toolName, "output", "<root>", "missing_structured_content") {
			h.logger.WarnContext(ctx, "successful schema-declaring tool returned no structured content (repeats rate-limited; see mcp.tool.output.missing_structured_content)",
				slog.String("gen_ai.tool.name", toolName),
				slog.String("mcp.request", logpkg.RedactedTruncAny(req)))
		}
	}
	if h.meters != nil {
		attrs := []attribute.KeyValue{attribute.String("gen_ai.tool.name", toolName)}
		attrs = otelpkg.AppendClientSource(ctx, attrs)
		h.meters.ToolOutputMissingStructuredContent.Add(ctx, 1, metric.WithAttributes(attrs...))
	}
}

func (h *Handler) shouldLogValidationRequest(toolName, direction, path, constraint string) bool {
	key := toolName + "|" + direction + "|" + path + "|" + constraint
	value, _ := h.validationLogs.LoadOrStore(key, &validationLogState{})
	state := value.(*validationLogState)

	now := time.Now().UnixNano()
	for {
		next := state.nextAllowedUnixNano.Load()
		if now < next {
			return false
		}
		if state.nextAllowedUnixNano.CompareAndSwap(next, now+validationLogInterval.Nanoseconds()) {
			return true
		}
	}
}

func normalizeToolSchemas(tool *mcp.Tool) {
	tool.InputSchema = normalizeSchemaValue(tool.InputSchema, !canonicalChannelSchema(tool.Name))
	tool.OutputSchema = declareResultNotes(normalizeSchemaValue(tool.OutputSchema, false))
}

// declareResultNotes adds the optional notes array to an object output schema,
// because appendNotes can add notes to any tool's structured result. A schema
// that already declares notes keeps its own definition.
func declareResultNotes(schema any) any {
	if schema == nil {
		return nil
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return schema
	}
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil || object["type"] != "object" {
		return schema
	}
	properties, _ := object["properties"].(map[string]any)
	if properties == nil {
		properties = map[string]any{}
	}
	if _, declared := properties[resultNotesKey]; declared {
		return schema
	}
	notes := map[string]any{
		"type":        "array",
		"items":       map[string]any{"type": "string"},
		"description": resultNotesDescription,
	}
	// A map-shaped output can hold an entry named "notes", so the key takes both.
	if entry, ok := object["additionalProperties"].(map[string]any); ok {
		notes = map[string]any{"anyOf": []any{entry, notes}}
	}
	properties[resultNotesKey] = notes
	object["properties"] = properties
	b, err := json.Marshal(object)
	if err != nil {
		return schema
	}
	return json.RawMessage(b)
}

// Channel v2 inputs retain upstream's closed config objects instead of the
// legacy best-effort input normalization used by other tools.
func canonicalChannelSchema(name string) bool {
	switch name {
	case "signoz_create_notification_channel", "signoz_update_notification_channel",
		"signoz_list_notification_channels", "signoz_get_notification_channel",
		"signoz_delete_notification_channel":
		return true
	default:
		return false
	}
}

func normalizeSchemaValue(schema any, input bool) any {
	if schema == nil {
		return nil
	}
	b, err := json.Marshal(schema)
	if err != nil {
		return schema
	}
	if input {
		return normalizeRawInputSchema(b)
	}
	return normalizeRawSchema(b)
}

func normalizeRawInputSchema(raw json.RawMessage) json.RawMessage {
	var schema any
	if err := json.Unmarshal(raw, &schema); err != nil {
		return raw
	}
	normalized := openInputObjects(normalizeJSONSchema(schema))
	b, err := json.Marshal(normalized)
	if err != nil {
		return raw
	}
	return b
}

func normalizeRawSchema(raw json.RawMessage) json.RawMessage {
	var schema any
	if err := json.Unmarshal(raw, &schema); err != nil {
		return raw
	}
	normalized := normalizeJSONSchema(schema)
	b, err := json.Marshal(normalized)
	if err != nil {
		return raw
	}
	return b
}

func openInputObjects(schema any) any {
	switch typed := schema.(type) {
	case map[string]any:
		if closed, ok := typed["additionalProperties"].(bool); ok && !closed {
			delete(typed, "additionalProperties")
		}
		for key, value := range typed {
			typed[key] = openInputObjects(value)
		}
	case []any:
		for i, value := range typed {
			typed[i] = openInputObjects(value)
		}
	}
	return schema
}

func normalizeJSONSchema(schema any) any {
	switch typed := schema.(type) {
	case bool:
		if typed {
			return map[string]any{}
		}
		return typed
	case map[string]any:
		for key, value := range typed {
			switch {
			case isSchemaMapField(key):
				normalizeSchemaMap(value)
			case isSchemaValueField(key):
				typed[key] = normalizeJSONSchema(value)
			case isSchemaArrayField(key):
				normalizeSchemaArray(value)
			}
		}
	}
	return schema
}

func normalizeSchemaMap(value any) {
	schemas, ok := value.(map[string]any)
	if !ok {
		return
	}
	for name, schema := range schemas {
		schemas[name] = normalizeJSONSchema(schema)
	}
}

func normalizeSchemaArray(value any) {
	schemas, ok := value.([]any)
	if !ok {
		return
	}
	for i, schema := range schemas {
		schemas[i] = normalizeJSONSchema(schema)
	}
}

func isSchemaMapField(key string) bool {
	_, ok := schemaMapFields[key]
	return ok
}

func isSchemaValueField(key string) bool {
	_, ok := schemaValueFields[key]
	return ok
}

func isSchemaArrayField(key string) bool {
	_, ok := schemaArrayFields[key]
	return ok
}
