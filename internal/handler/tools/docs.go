package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	otelpkg "github.com/SigNoz/signoz-mcp-server/pkg/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	docsindex "github.com/SigNoz/signoz-mcp-server/internal/docs"
)

func (h *Handler) RegisterDocsHandlers(s *mcp.Server) {
	h.logger.Debug("Registering docs handlers")

	searchTool := mcp.NewTool("signoz_search_docs", "Search SigNoz documentation",
		mcp.WithOutputSchema[docsindex.SearchResponse](),
		withReadOnlyToolAnnotations(),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
		mcp.WithDescription("Search official SigNoz documentation and return ranked pages with URLs and snippets for product, setup, instrumentation, configuration, API, deployment, or troubleshooting questions. Send 2 to 6 keywords for one topic and keep product and technology names as the user wrote them; split multi-intent questions into separate calls. If the top result is off-topic, retry with fewer or different terms. Do not use for live tenant data; use signoz_fetch_doc for the full content of a selected result or exact docs URL."),
		// Requiring searchText in the schema would break the permanent query alias.
		mcp.WithString("searchText", mcp.Description(`Required. 2 to 6 keywords for one topic, for example "Kubernetes pod logs". Keep product and technology names as the user wrote them.`)),
		mcp.WithString("limit", mcp.DefaultString("10"), intOrStringType(), mcp.Description("Maximum results to return. Default: 10, max: 25 (capped to bound the docs index's memory footprint).")),
		mcp.WithString("section_slug", mcp.Description(`Optional exact top-level docs section filter, for example "setup", "logs-management", "apm-distributed-tracing", "metrics", "alerts", "dashboards", "signoz-apis", "querying", or "collection-agents". Reuse the section_slug from an earlier result when narrowing; an unknown slug returns zero results.`)),
	)
	h.addTool(s, searchTool, h.handleSearchDocs)

	fetchTool := mcp.NewTool("signoz_fetch_doc", "Read a SigNoz documentation page",
		mcp.WithOutputSchema[docsindex.FetchResult](),
		withReadOnlyToolAnnotations(),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
		mcp.WithDescription("Use this after signoz_search_docs, or when an exact official SigNoz docs URL or /docs/... path is known, to return one page's full Markdown or a requested heading. Do not use it to discover pages or query live tenant data; use signoz_search_docs for topical discovery."),
		mcp.WithString("url", mcp.Required(), mcp.Description("Full https://signoz.io/docs/... URL or /docs/... path. Keep a website section link intact, including its #fragment, and omit heading.")),
		mcp.WithString("heading", mcp.Description(`Heading text or an ID from available_headings, for example "prerequisites". Overrides any URL fragment. Website links can number repeated headings differently.`)),
	)
	h.addTool(s, fetchTool, h.handleFetchDoc)

	sitemap := mcp.NewResource(
		docsindex.DocsSitemapURI,
		"SigNoz Docs Sitemap",
		mcp.WithResourceDescription("Use this resource when an MCP client needs the indexed official SigNoz documentation catalog and page URLs. Use signoz_search_docs for topical discovery and signoz_fetch_doc for page content."),
		mcp.WithMIMEType("text/markdown"),
	)
	h.addResource(s, sitemap, h.handleDocsSitemap)
}

func (h *Handler) handleSearchDocs(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if h.docsIndex == nil || !h.docsIndex.Ready() {
		return docsindex.IndexNotReadyError(), nil
	}
	args, ok := req.Params.Arguments.(map[string]any)
	if !ok {
		return notAJSONObjectError(), nil
	}
	query, _ := args["searchText"].(string)
	if query == "" {
		query, _ = args["query"].(string)
		markAliasUsed(ctx, "query", "searchText")
	}
	if query == "" {
		return validationError("searchText", "is required"), nil
	}
	sectionSlug, _ := args["section_slug"].(string)
	limit := parseLimit(args["limit"], 10)
	h.logger.DebugContext(ctx, "Tool called: signoz_search_docs",
		slog.String("query", query),
		slog.String("section_slug", sectionSlug),
		slog.Int("limit", limit))

	span := trace.SpanFromContext(ctx)
	searchText := []rune(query)
	if len(searchText) > 256 {
		searchText = searchText[:256]
	}
	span.SetAttributes(otelpkg.MCPDocsSearchTextKey.String(string(searchText)), otelpkg.MCPDocsSectionSlugKey.String(sectionSlug))
	start := time.Now()
	result, err := h.docsIndex.Search(ctx, query, sectionSlug, limit)
	span.SetAttributes(otelpkg.MCPDocsResultCountKey.Int(len(result.Results)))
	if err == nil && len(result.Results) > 0 {
		span.SetAttributes(otelpkg.MCPDocsTopScoreKey.Float64(result.Results[0].Score))
	}
	if h.meters != nil {
		bucket := "0"
		switch {
		case len(result.Results) >= 10:
			bucket = "10+"
		case len(result.Results) >= 5:
			bucket = "5-9"
		case len(result.Results) >= 1:
			bucket = "1-4"
		}
		outcome := "ok"
		if err != nil {
			outcome = "error"
		}
		attrs := []attribute.KeyValue{attribute.String("outcome", outcome)}
		if err == nil {
			attrs = append(attrs, attribute.String("result_count_bucket", bucket))
		}
		attrs = otelpkg.AppendClientSource(ctx, attrs)
		h.meters.DocsSearches.Add(ctx, 1, metric.WithAttributes(attrs...))
		durationAttrs := otelpkg.AppendClientSource(ctx, nil)
		h.meters.DocsSearchDuration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(durationAttrs...))
		if err == nil && len(result.Results) > 0 {
			h.meters.DocsSearchTopScore.Record(ctx, result.Results[0].Score, metric.WithAttributes(durationAttrs...))
		}
	}
	if err != nil {
		if err.Error() == docsindex.CodeIndexNotReady {
			return docsindex.IndexNotReadyError(), nil
		}
		fallbackCode := CodeInternalError
		if errors.Is(err, docsindex.ErrInvalidSearchQuery) {
			fallbackCode = CodeValidationFailed
		}
		return errorWithCause(err, fallbackCode, err.Error()), nil
	}
	return structuredToolResult(result)
}

func (h *Handler) handleFetchDoc(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if h.docsIndex == nil || !h.docsIndex.Ready() {
		return docsindex.IndexNotReadyError(), nil
	}
	args, ok := req.Params.Arguments.(map[string]any)
	if !ok {
		return notAJSONObjectError(), nil
	}
	rawURL, _ := args["url"].(string)
	if rawURL == "" {
		return validationError("url", "is required"), nil
	}
	heading, _ := args["heading"].(string)
	h.logger.DebugContext(ctx, "Tool called: signoz_fetch_doc",
		slog.String("url", rawURL),
		slog.String("heading", heading))

	result, code, err := h.docsIndex.FetchDoc(ctx, rawURL, heading)
	if err != nil {
		return errorWithCause(err, CodeInternalError, err.Error()), nil
	}
	switch code {
	case "":
		return h.docsFetchResult(ctx, result)
	case docsindex.CodeOutOfScopeURL:
		return docsindex.OutOfScopeURLError(rawURL), nil
	case docsindex.CodeDocNotFound:
		return docsindex.DocNotFoundError(rawURL), nil
	case docsindex.CodeHeadingMissing:
		return docsindex.HeadingNotFoundError(result.Heading, result.AvailableHeadings), nil
	case docsindex.CodeIndexNotReady:
		return docsindex.IndexNotReadyError(), nil
	default:
		return InternalErrorResult(code), nil
	}
}

func (h *Handler) docsFetchResult(ctx context.Context, result docsindex.FetchResult) (*mcp.CallToolResult, error) {
	res, err := structuredToolResult(result)
	if err != nil {
		return nil, err
	}
	trace.SpanFromContext(ctx).SetAttributes(
		otelpkg.MCPDocsSectionKey.Bool(result.Heading != ""),
		otelpkg.MCPDocsTruncationReasonKey.String(result.TruncationReason),
		otelpkg.MCPDocsContentIssueKey.String(result.ContentIssue),
	)
	if h.meters != nil {
		attrs := []attribute.KeyValue{
			attribute.Bool("cached", true),
			attribute.Bool("section", result.Heading != ""),
			attribute.String("truncation_reason", result.TruncationReason),
			attribute.String("content_issue", result.ContentIssue),
		}
		h.meters.DocsFetches.Add(ctx, 1, metric.WithAttributes(otelpkg.AppendClientSource(ctx, attrs)...))
	}
	var notes []string
	switch result.ContentIssue {
	case docsindex.EmptySection:
		notes = append(notes, "The Markdown contains only the section title. Fetch the full page without heading or a URL fragment to see the following sections.")
	case docsindex.SectionLeadIn:
		notes = append(notes, "The section ends with a colon before another heading. Fetch the full page without heading or a URL fragment to check for additional steps.")
	case docsindex.ComponentPlaceholder:
		page := strings.TrimSuffix(result.URL, ".md")
		notes = append(notes, "The Markdown contains a component placeholder. Check the rendered page for missing instructions at "+strings.TrimSuffix(page, "/")+"/")
	}
	if result.TruncationReason == "size" {
		notes = append(notes, "The content reached the size limit. Retry with a narrower heading from available_headings.")
	}
	if result.WebsiteAlternative != "" {
		notes = append(notes, fmt.Sprintf("The heading argument selected the ID from available_headings. The website fragment #%s selects a different section. To read that section, use heading %q.", result.Heading, result.WebsiteAlternative))
	}
	appendNotes(ctx, h.logger, res, notes...)
	return res, nil
}

func (h *Handler) handleDocsSitemap(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
	if h.docsIndex == nil || !h.docsIndex.Ready() {
		return nil, fmt.Errorf("docs index is not ready")
	}
	snapshot, ok := h.docsIndex.Snapshot()
	if !ok {
		return nil, fmt.Errorf("docs index is not ready")
	}
	return []mcp.ResourceContents{
		mcp.TextResourceContents{
			URI:      req.Params.URI,
			MIMEType: "text/markdown",
			Text:     snapshot.SitemapRaw,
		},
	}, nil
}

func structuredToolResult(v any) (*mcp.CallToolResult, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return mcp.NewToolResultStructured(v, string(b)), nil
}
