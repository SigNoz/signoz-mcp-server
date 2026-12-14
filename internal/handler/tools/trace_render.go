package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	"github.com/SigNoz/signoz-mcp-server/internal/mcpapps"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	"github.com/SigNoz/signoz-mcp-server/pkg/querybuilder"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

const (
	renderTraceToolName = "signoz_render_trace"

	// traceNotShownNote is chartNotShownNote for the waterfall: it goes only on
	// a result for a client that declared capabilities without MCP Apps.
	traceNotShownNote = "note: this client did not declare MCP Apps support, so it shows no trace waterfall for this result. Give the user the spans; do not say a waterfall is displayed."

	// traceShownRule is chartShownRule for the waterfall, in the description
	// for the same reason: the model cannot see whether the host drew it.
	traceShownRule = "Treat the waterfall as shown unless a note in the result says the client shows none or the user says none appeared: do not draw the same trace again with another tool."

	// traceMissingSpansNote explains the placeholder SigNoz lists for a parent
	// it has no record of, so a model does not report it as an operation.
	traceMissingSpansNote = `note: some spans name a parent span SigNoz has no record of. SigNoz lists each such parent as a span named "Missing Span" with no service, and the spans that name it under it.`

	// traceWaterfallDriftMarker is the static log marker for a waterfall response the
	// view cannot read; grep it in production logs.
	traceWaterfallDriftMarker = "trace waterfall result is not the shape the trace view reads; the view may show none of it"
)

// traceWindowNote says a result holds part of a larger trace, with the counts
// SigNoz gave and where the rest can be read.
func traceWindowNote(shown, total int, traceID string, linked bool) string {
	note := fmt.Sprintf("note: this result is a window of a larger trace: SigNoz returned %d of its %d spans, from the root down in tree order. A span with has_children true and no spans listed under it has its children left out. totalSpansCount and totalErrorSpansCount count the whole trace. To read spans the window leaves out, call signoz_search_traces with filter trace_id = %s and start and end set to startTimestampMillis and endTimestampMillis.", shown, total, querybuilder.QuoteFilterLiteral(traceID))
	if linked {
		note += " webUrl opens the whole trace in SigNoz."
	}
	return note
}

// missingSpanName is the name SigNoz gives its stand-in for a parent span it
// has no record of (NewMissingWaterfallSpan in pkg/types/spantypes).
const missingSpanName = "Missing Span"

// waterfallSummary holds the fields of a waterfall response (SpantypesGettableWaterfallTrace)
// the tool reads. A span's other fields, gen_ai messages and attributes among
// them, are not decoded, so no value in them can stop the tool reading these.
type waterfallSummary struct {
	HasMore         *bool `json:"hasMore"`
	HasMissingSpans *bool `json:"hasMissingSpans"`
	TotalSpansCount *int  `json:"totalSpansCount"`
	Spans           *[]struct {
		SpanID       *string                    `json:"span_id"`
		ParentSpanID string                     `json:"parent_span_id"`
		Name         string                     `json:"name"`
		KindString   string                     `json:"kind_string"`
		Resource     map[string]json.RawMessage `json:"resource"`
		Level        *int                       `json:"level"`
		HasChildren  bool                       `json:"has_children"`
	} `json:"spans"`
}

// recordedSpans counts the spans of a waterfall response that SigNoz has a
// record of: not its "Missing Span" stand-ins, which have no service, no
// kind, and no parent, and which totalSpansCount does not count either.
func recordedSpans(trace *waterfallSummary) int {
	missing := trace.HasMissingSpans != nil && *trace.HasMissingSpans
	count := 0
	for _, span := range *trace.Spans {
		standIn := missing && span.Name == missingSpanName && span.ParentSpanID == "" && span.KindString == "" && len(span.Resource) == 0
		if !standIn {
			count++
		}
	}
	return count
}

// RegisterTraceViewHandlers registers signoz_render_trace and the MCP Apps
// view that draws its result as a waterfall. Like the chart tools, it is the
// only tool linked to its view: a host mounts the view on every call of a
// linked tool, so signoz_get_trace_details stays unlinked.
func (h *Handler) RegisterTraceViewHandlers(s *mcp.Server) {
	h.logger.Debug("Registering trace view handlers")

	renderTraceTool := mcp.NewTool(renderTraceToolName,
		withReadOnlyToolAnnotations(),
		mcp.WithMeta(mcpapps.ToolMeta(mcpapps.TraceResourceURI)),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
		mcp.WithDescription(
			"Use this only when the user asks to see, show, or visualize one trace, such as its waterfall or span timeline. It takes a known trace ID and reads the trace as the SigNoz trace page does: every span in tree order, or for a large trace a window that starts at the root. A client that supports MCP Apps draws the spans for the user as a waterfall: one bar per span in the parent-child tree, placed by start time and duration, with errors marked. "+traceShownRule+" To read a trace's spans while investigating, call signoz_get_trace_details instead, because a client draws a waterfall on every call of this tool. If the trace ID is unknown, find it with signoz_search_traces first."),
		mcp.WithString("traceId", mcp.Required(), mcp.Description(traceIDParamDescription)),
	)

	h.addTool(s, renderTraceTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return h.handleRenderTrace(ctx, req)
	})

	traceView := mcp.NewResource(
		mcpapps.TraceResourceURI,
		"SigNoz Trace View",
		mcp.WithResourceDescription("HTML view that an MCP Apps host draws for a signoz_render_trace result. A host loads it by itself; an agent has no reason to read it."),
		mcp.WithMIMEType(mcpapps.ResourceMIMEType),
		mcp.WithResourceSize(int64(len(mcpapps.TraceHTML))),
		mcp.WithResourceMeta(mcpapps.ResourceMeta()),
	)

	h.addResource(s, traceView, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: mcpapps.ResourceMIMEType,
				Text:     mcpapps.TraceHTML,
				Meta:     mcpapps.ResourceMeta(),
			},
		}, nil
	})
}

// handleRenderTrace reads the trace through SigNoz's waterfall endpoint, the
// one the SigNoz trace page calls.
func (h *Handler) handleRenderTrace(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, errResult := requireArgsMap(req.Params.Arguments)
	if errResult != nil {
		return errResult, nil
	}
	rawTraceID, errResult := requireStringArg(args, "traceId")
	if errResult != nil {
		return errResult, nil
	}
	traceID := cleanTraceID(rawTraceID)
	if traceID == "" {
		return validationError("traceId", "cannot be empty after removing spaces and dashes"), nil
	}

	h.logger.DebugContext(ctx, "Tool called: signoz_render_trace", slog.String("traceId", traceID))
	client, base, errResult := h.getResourceClient(ctx)
	if errResult != nil {
		return errResult, nil
	}

	body, trace, err := readTraceWaterfall(ctx, client, traceID)
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to read the trace waterfall", err, slog.String("traceId", traceID))
		return upstreamError(err), nil
	}
	_, linked := util.ResourceWebURL(base, "trace", traceID)
	result := structuredResult(util.InjectWebURL(body, base, "trace", traceID))
	appendNotes(ctx, h.logger, result, h.waterfallNotes(ctx, trace, traceID, linked)...)
	if mcpapps.SupportOf(ctx) == mcpapps.SupportAbsent {
		appendNotes(ctx, h.logger, result, traceNotShownNote)
	}
	return result, nil
}

// readTraceWaterfall asks for the trace as the SigNoz trace page does when it
// opens one: no span selected and none opened. Over SigNoz's span limit that
// returns only the trace's top-level spans, closed. The page then shows a root
// a reader has to open, and this view cannot ask again, so the tool asks as the
// page does when a reader opens the first top-level span with children: that
// span selected and opened, which returns a window of the tree from it.
func readTraceWaterfall(ctx context.Context, client signozclient.Client, traceID string) ([]byte, *waterfallSummary, error) {
	body, err := client.GetTraceWaterfall(ctx, traceID, apitypes.SpantypesPostableWaterfall{SelectedSpanId: ptr(""), UncollapsedSpans: &[]string{}})
	if err != nil {
		return nil, nil, err
	}
	trace := decodeWaterfall(body)
	open := waterfallSpanToOpen(trace)
	if open == "" {
		return body, trace, nil
	}
	body, err = client.GetTraceWaterfall(ctx, traceID, apitypes.SpantypesPostableWaterfall{SelectedSpanId: ptr(open), UncollapsedSpans: &[]string{open}})
	if err != nil {
		return nil, nil, err
	}
	return body, decodeWaterfall(body), nil
}

// decodeWaterfall reads the counts and the tree of a waterfall response, or
// returns nil when the body is not one. The body itself goes to the caller
// unchanged, so a field the summary lacks is kept.
func decodeWaterfall(body []byte) *waterfallSummary {
	var envelope struct {
		Data *waterfallSummary `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil
	}
	return envelope.Data
}

// waterfallSpanToOpen returns the span to open when a windowed response holds
// no span with its children under it, or "" when the response needs no second read.
func waterfallSpanToOpen(trace *waterfallSummary) string {
	if trace == nil || trace.HasMore == nil || !*trace.HasMore || trace.Spans == nil {
		return ""
	}
	spans := *trace.Spans
	level := func(i int) int {
		if spans[i].Level == nil {
			return 0
		}
		return *spans[i].Level
	}
	for i := 1; i < len(spans); i++ {
		if level(i) > level(i-1) {
			return ""
		}
	}
	for _, span := range spans {
		if span.HasChildren && span.SpanID != nil && *span.SpanID != "" {
			return *span.SpanID
		}
	}
	return ""
}

// waterfallNotes says what a model must know to read a waterfall response, and
// logs a WARN when the response is not the shape the view reads: the view runs
// in the user's browser and cannot report it.
func (h *Handler) waterfallNotes(ctx context.Context, trace *waterfallSummary, traceID string, linked bool) []string {
	spansReadable := trace != nil && trace.Spans != nil
	if spansReadable {
		for _, span := range *trace.Spans {
			if span.SpanID == nil || *span.SpanID == "" || span.Level == nil {
				spansReadable = false
				break
			}
		}
	}
	if !spansReadable || trace.TotalSpansCount == nil || trace.HasMore == nil {
		h.logger.WarnContext(ctx, traceWaterfallDriftMarker,
			slog.Bool("data", trace != nil),
			slog.Bool("spans.readable", spansReadable),
			slog.Bool("totalSpansCount", trace != nil && trace.TotalSpansCount != nil),
			slog.Bool("hasMore", trace != nil && trace.HasMore != nil))
	}
	if trace == nil {
		return nil
	}
	var notes []string
	if trace.HasMore != nil && *trace.HasMore && trace.Spans != nil && trace.TotalSpansCount != nil {
		notes = append(notes, traceWindowNote(recordedSpans(trace), *trace.TotalSpansCount, traceID, linked))
	}
	if trace.HasMissingSpans != nil && *trace.HasMissingSpans {
		notes = append(notes, traceMissingSpansNote)
	}
	return notes
}
