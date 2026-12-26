package client

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient"
	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
)

func (s *SigNoz) GetTraceSummary(ctx context.Context, traceID string) (json.RawMessage, error) {
	return s.callAPI(ctx, DefaultQueryTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.GetTraceSummary(ctx, traceID)
	})
}

// GetTraceHighlights includes every view when views is empty.
func (s *SigNoz) GetTraceHighlights(ctx context.Context, traceID string, views []string, limit int) (json.RawMessage, error) {
	params := &apiclient.GetTraceHighlightsParams{Limit: optInt(limit)}
	if len(views) > 0 {
		typed := make([]apitypes.SpantypesSpanListView, len(views))
		for i, view := range views {
			typed[i] = apitypes.SpantypesSpanListView(view)
		}
		params.Views = &typed
	}
	return s.callAPI(ctx, DefaultQueryTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.GetTraceHighlights(ctx, traceID, params)
	})
}

func (s *SigNoz) GetTraceSpan(ctx context.Context, traceID, spanID string) (json.RawMessage, error) {
	return s.callAPI(ctx, DefaultQueryTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.GetTraceSpan(ctx, traceID, spanID)
	})
}

// ListTraceSpans accepts a scope of children, ancestors, or descendants
// (the default) when spanID is set.
func (s *SigNoz) ListTraceSpans(ctx context.Context, traceID, spanID, scope, view, query string, selectFields []string, offset, limit int) (json.RawMessage, error) {
	params := &apiclient.ListTraceSpansParams{
		View:   optEnum[apitypes.SpantypesSpanListView](view),
		Query:  optString(query),
		Offset: optInt(offset),
		Limit:  optInt(limit),
	}
	if len(selectFields) > 0 {
		params.SelectFields = &selectFields
	}
	return s.callAPI(ctx, DefaultQueryTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		switch {
		case spanID == "":
			return api.ListTraceSpans(ctx, traceID, params)
		case scope == "children":
			return api.ListTraceSpanChildren(ctx, traceID, spanID, (*apiclient.ListTraceSpanChildrenParams)(params))
		case scope == "ancestors":
			return api.ListTraceSpanAncestors(ctx, traceID, spanID, (*apiclient.ListTraceSpanAncestorsParams)(params))
		default:
			return api.ListTraceSpanDescendants(ctx, traceID, spanID, (*apiclient.ListTraceSpanDescendantsParams)(params))
		}
	})
}

// GetTraceThread expects the previous page's nextCursor as after.
func (s *SigNoz) GetTraceThread(ctx context.Context, traceID string, limit int, after string) (json.RawMessage, error) {
	params := &apiclient.GetTraceThreadParams{Limit: optInt(limit), After: optString(after)}
	return s.callAPI(ctx, DefaultQueryTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.GetTraceThread(ctx, traceID, params)
	})
}
