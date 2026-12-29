package tools

import (
	"context"
	"strings"
	"testing"
	"time"

	docsindex "github.com/SigNoz/signoz-mcp-server/internal/docs"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	"github.com/stretchr/testify/require"
)

func TestDocsHandlers(t *testing.T) {
	ctx := context.Background()

	t.Run("index not ready", func(t *testing.T) {
		h := newTestHandler(nil)
		result, err := h.handleSearchDocs(ctx, makeToolRequest("signoz_search_docs", map[string]any{"query": "docker"}))
		require.NoError(t, err)
		require.True(t, result.IsError)
		require.Equal(t, docsindex.CodeIndexNotReady, result.StructuredContent.(map[string]any)["code"])
	})

	h, cleanup := newDocsTestHandler(t)
	defer cleanup()

	t.Run("search section filter and snippet", func(t *testing.T) {
		result, err := h.handleSearchDocs(ctx, makeToolRequest("signoz_search_docs", map[string]any{
			"query":        "docker collector logs",
			"section_slug": "logs-management",
			"limit":        5,
		}))
		require.NoError(t, err)
		require.False(t, result.IsError)
		search := result.StructuredContent.(docsindex.SearchResponse)
		require.NotEmpty(t, search.Results)
		require.Equal(t, "logs-management", search.Results[0].SectionSlug)
		require.Contains(t, strings.ToLower(search.Results[0].Snippet), "docker")
	})

	t.Run("search docs requires searchText not filter", func(t *testing.T) {
		result, err := h.handleSearchDocs(ctx, makeToolRequest("signoz_search_docs", map[string]any{
			"filter": "docker collector logs",
			"limit":  5,
		}))
		require.NoError(t, err)
		require.True(t, result.IsError)
		require.Contains(t, textContent(t, result), `"searchText" is required`)
	})

	t.Run("search docs accepts canonical searchText", func(t *testing.T) {
		result, err := h.handleSearchDocs(ctx, makeToolRequest("signoz_search_docs", map[string]any{
			"searchText":   "docker collector logs",
			"section_slug": "logs-management",
			"limit":        5,
		}))
		require.NoError(t, err)
		require.False(t, result.IsError)
		search := result.StructuredContent.(docsindex.SearchResponse)
		require.NotEmpty(t, search.Results)
		require.Equal(t, "logs-management", search.Results[0].SectionSlug)
	})

	t.Run("search docs prefers searchText over legacy query", func(t *testing.T) {
		result, err := h.handleSearchDocs(ctx, makeToolRequest("signoz_search_docs", map[string]any{
			"searchText": "docker collector logs",
			"query":      "qqxxzzqq-no-such-term",
			"limit":      5,
		}))
		require.NoError(t, err)
		require.False(t, result.IsError)
		search := result.StructuredContent.(docsindex.SearchResponse)
		require.NotEmpty(t, search.Results)
	})

	t.Run("invalid query syntax falls back to matching text", func(t *testing.T) {
		result, err := h.handleSearchDocs(ctx, makeToolRequest("signoz_search_docs", map[string]any{
			"searchText": `"docker`,
		}))
		require.NoError(t, err)
		require.False(t, result.IsError)
		require.NotEmpty(t, result.StructuredContent.(docsindex.SearchResponse).Results)
	})

	t.Run("search cancellation preserves cause", func(t *testing.T) {
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()
		result, err := h.handleSearchDocs(canceledCtx, makeToolRequest("signoz_search_docs", map[string]any{
			"searchText": "docker",
		}))
		require.NoError(t, err)
		require.Equal(t, CodeCanceled, resultCode(t, result))
	})

	t.Run("fetch deadline preserves cause", func(t *testing.T) {
		expiredCtx, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
		defer cancel()
		result, err := h.handleFetchDoc(expiredCtx, makeToolRequest("signoz_fetch_doc", map[string]any{
			"url": "/docs/install/docker/",
		}))
		require.NoError(t, err)
		require.Equal(t, CodeTimeout, resultCode(t, result))
	})

	t.Run("fetch errors", func(t *testing.T) {
		result, err := h.handleFetchDoc(ctx, makeToolRequest("signoz_fetch_doc", map[string]any{"url": "https://example.com/docs/logs/"}))
		require.NoError(t, err)
		require.Equal(t, docsindex.CodeOutOfScopeURL, result.StructuredContent.(map[string]any)["code"])

		result, err = h.handleFetchDoc(ctx, makeToolRequest("signoz_fetch_doc", map[string]any{"url": "signoz://traces/query-builder-guide"}))
		require.NoError(t, err)
		require.Equal(t, docsindex.CodeOutOfScopeURL, result.StructuredContent.(map[string]any)["code"])
		require.Contains(t, result.Content[0].(*mcp.TextContent).Text, "signoz:// URIs are MCP resources: read them with resources/read, not signoz_fetch_doc.")

		result, err = h.handleFetchDoc(ctx, makeToolRequest("signoz_fetch_doc", map[string]any{"url": "https://signoz.io/docs/missing/"}))
		require.NoError(t, err)
		require.Equal(t, docsindex.CodeDocNotFound, result.StructuredContent.(map[string]any)["code"])

		result, err = h.handleFetchDoc(ctx, makeToolRequest("signoz_fetch_doc", map[string]any{"url": "/docs/install/docker/", "heading": "start-the-service"}))
		require.NoError(t, err)
		require.True(t, result.IsError, "a code comment cannot be fetched as a section")
		require.Equal(t, docsindex.CodeHeadingMissing, resultCode(t, result))
		require.Contains(t, result.StructuredContent.(map[string]any)["available_headings"], docsindex.Heading{ID: "start", Text: "Start", Level: 2})
	})

	t.Run("fetch truncation and duplicate heading disambiguation", func(t *testing.T) {
		result, err := h.handleFetchDoc(ctx, makeToolRequest("signoz_fetch_doc", map[string]any{"url": "/docs/large/"}))
		require.NoError(t, err)
		require.False(t, result.IsError)
		fetched := result.StructuredContent.(docsindex.FetchResult)
		require.Equal(t, "size", fetched.TruncationReason)
		require.LessOrEqual(t, len(fetched.Content), 256*1024)

		result, err = h.handleFetchDoc(ctx, makeToolRequest("signoz_fetch_doc", map[string]any{"url": "/docs/duplicate-headings/", "heading": "setup-2"}))
		require.NoError(t, err)
		require.False(t, result.IsError, "a repeated heading at a different level must remain fetchable")
		fetched = result.StructuredContent.(docsindex.FetchResult)
		require.Equal(t, "setup-2", fetched.Heading)
		require.Equal(t, "### Setup\n\nsecond setup", fetched.Content)
	})

	t.Run("fetch keeps code comments inside the section", func(t *testing.T) {
		result, err := h.handleFetchDoc(ctx, makeToolRequest("signoz_fetch_doc", map[string]any{"url": "/docs/install/docker/", "heading": "## Start"}))
		require.NoError(t, err)
		require.False(t, result.IsError)
		fetched := result.StructuredContent.(docsindex.FetchResult)
		require.Equal(t, "## Start\n\n```bash\n# Start the service\ndocker compose up\n```\n\nCheck the logs.", fetched.Content)
		require.Equal(t, "none", fetched.TruncationReason)
		require.Equal(t, []docsindex.Heading{
			{ID: "install-signoz-using-docker", Text: "Install SigNoz Using Docker", Level: 1},
			{ID: "start", Text: "Start", Level: 2},
			{ID: "verify", Text: "Verify", Level: 2},
		}, fetched.AvailableHeadings)
	})

	t.Run("sitemap resource", func(t *testing.T) {
		contents, err := h.handleDocsSitemap(ctx, mcp.ReadResourceRequest{Params: mcp.ReadResourceParams{URI: docsindex.DocsSitemapURI}})
		require.NoError(t, err)
		require.Len(t, contents, 1)
		text := contents[0]
		require.Equal(t, docsindex.DocsSitemapURI, text.URI)
		require.Contains(t, text.Text, "Send logs to SigNoz")
	})
}

func newDocsTestHandler(t *testing.T) (*Handler, func()) {
	t.Helper()
	h := newTestHandler(nil)
	ctx, cancel := context.WithCancel(context.Background())
	reg, err := docsindex.NewIndexRegistry(ctx, docsHandlerSnapshot())
	require.NoError(t, err)
	h.SetDocsIndex(reg)
	return h, func() {
		cancel()
		reg.Close(context.Background())
	}
}

func docsHandlerSnapshot() docsindex.CorpusSnapshot {
	now := time.Now().UTC()
	logs := "# Send logs to SigNoz\n\n## Docker collector\n\nCollect Docker logs with the OpenTelemetry Collector and send them to SigNoz.\n"
	large := "# Large Doc\n\n" + strings.Repeat("large content line\n", 20000)
	docker := "# Install SigNoz Using Docker\n\n## Start\n\n```bash\n# Start the service\ndocker compose up\n```\n\nCheck the logs.\n\n## Verify\n\nOpen the UI.\n"
	duplicate := "# Duplicate Headings\n\n## Setup\n\nfirst setup\n\n### Setup\n\nsecond setup\n\n## Done\n\nfinished\n"
	pages := []docsindex.PageRecord{
		docsHandlerPage("https://signoz.io/docs/logs-management/send-logs-to-signoz/", "Send logs to SigNoz", "logs-management", "Logs Management > Send logs", logs, now),
		docsHandlerPage("https://signoz.io/docs/install/docker/", "Install SigNoz Using Docker", "install", "Install > Docker", docker, now),
		docsHandlerPage("https://signoz.io/docs/large/", "Large Doc", "test", "Test > Large", large, now),
		docsHandlerPage("https://signoz.io/docs/duplicate-headings/", "Duplicate Headings", "test", "Test > Duplicate", duplicate, now),
	}
	sitemap := "- [Send logs to SigNoz](https://signoz.io/docs/logs-management/send-logs-to-signoz/)\n- [Install SigNoz Using Docker](https://signoz.io/docs/install/docker/)\n"
	return docsindex.CorpusSnapshot{
		SchemaVersion: docsindex.CorpusSchemaVersion,
		BuiltAt:       now,
		SitemapRaw:    sitemap,
		SitemapHash:   docsindex.SitemapHash(sitemap),
		Pages:         pages,
	}
}

func docsHandlerPage(url, title, section, breadcrumb, body string, fetchedAt time.Time) docsindex.PageRecord {
	return docsindex.PageRecord{
		URL:               url,
		Title:             title,
		SectionSlug:       section,
		SectionBreadcrumb: breadcrumb,
		HeadingsJSON:      docsindex.HeadingSearchJSON(body),
		BodyMarkdown:      body,
		FetchedAt:         fetchedAt,
	}
}
