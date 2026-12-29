package tools

import "github.com/google/jsonschema-go/jsonschema"

type traceOutputFields struct {
	WebURL          string    `json:"webUrl,omitempty"`
	TruncatedFields traceCuts `json:"truncatedFields,omitempty"`
	TruncatedCount  int       `json:"truncatedFieldCount,omitempty"`
}

type traceDetailsOutput struct {
	traceOutputFields
	Summary            map[string]any `json:"summary,omitempty" jsonschema:"Trace summary alongside the requested highlight lists."`
	Services           []any          `json:"services,omitempty"`
	Span               map[string]any `json:"span,omitempty" jsonschema:"One span, possibly a preview if pagination.hasMore is true."`
	TraceOverview      map[string]any `json:"traceOverview,omitempty"`
	OverviewOmitted    bool           `json:"overviewOmitted,omitempty"`
	Items              []any          `json:"items,omitempty" jsonschema:"Page of spans for the requested scope."`
	Total              int64          `json:"total,omitempty"`
	FirstSpanShortened bool           `json:"firstSpanShortened,omitempty"`
	Spans              []any          `json:"spans,omitempty" jsonschema:"Conversation spans in time order."`
	Window             *struct {
		Text        string `json:"text" jsonschema:"Append these parts in order before parsing the JSON."`
		TotalLength int    `json:"totalLength"`
		HasMore     bool   `json:"hasMore"`
	} `json:"window,omitempty"`
	Pagination *struct {
		HasMore    bool   `json:"hasMore"`
		Incomplete bool   `json:"incomplete,omitempty"`
		NextCursor string `json:"nextCursor,omitempty" jsonschema:"Pass as cursor with the same arguments to continue."`
	} `json:"pagination,omitempty"`
}

func traceDetailVariants(s *jsonschema.Schema) {
	// SigNoz adds a top-level list for each requested highlight.
	s.AdditionalProperties = nil
	for _, key := range []string{"summary", "span", "items", "spans", "window"} {
		s.AnyOf = append(s.AnyOf, &jsonschema.Schema{Required: []string{key}})
	}
}

type traceViewOutput struct {
	traceOutputFields
	TraceID    string              `json:"traceId"`
	Summary    map[string]any      `json:"summary"`
	Pagination traceViewPagination `json:"pagination"`
}

type traceViewPagination struct {
	HasMore    bool `json:"hasMore"`
	Incomplete bool `json:"incomplete,omitempty"`
	NextCall   *struct {
		Tool      string         `json:"tool"`
		Arguments map[string]any `json:"arguments"`
	} `json:"nextCall,omitempty" jsonschema:"Call this tool with these arguments to read the rest."`
}

type traceWaterfallOutput struct {
	traceViewOutput
	Items          []any          `json:"items" jsonschema:"Spans from the root or descendants of the selected span, in tree order."`
	TraceSpanCount int64          `json:"traceSpanCount,omitempty"`
	Highlights     map[string]any `json:"highlights,omitempty"`
	SpanID         string         `json:"spanId,omitempty"`
	Span           map[string]any `json:"span,omitempty"`
	SpanPagination *struct {
		traceViewPagination
		Omitted   map[string]any `json:"omitted,omitempty"`
		CutValues int            `json:"cutValues,omitempty"`
	} `json:"spanPagination,omitempty"`
	Ancestors          []any                `json:"ancestors,omitempty"`
	AncestorCount      int64                `json:"ancestorCount,omitempty"`
	AncestorPagination *traceViewPagination `json:"ancestorPagination,omitempty"`
	DescendantCount    int64                `json:"descendantCount,omitempty"`
}

type traceThreadOutput struct {
	traceViewOutput
	Spans           []any          `json:"spans" jsonschema:"Conversation spans with their messages, in time order."`
	OmittedMessages map[string]any `json:"omittedMessages,omitempty"`
}
