package docs

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSearchSnippetPreservesLinksAndHighlights(t *testing.T) {
	const url = "https://signoz.io/docs/ai/signoz-mcp-server/"
	for _, tc := range []struct{ name, body, want string }{
		{"published link", "For other clients and example workflows, see [SigNoz MCP Server](" + url + ").", "](" + url + ")"},
		{"query and fragment", "Use [MCP Server](" + url + "?plan=cloud&client=codex#configure).", "](" + url + "?plan=cloud&client=codex#configure)"},
		{"bare URL", "For MCP setup, see " + url, url},
		{"clipped by highlighting", "See [MCP Server](" + url + strings.Repeat("x", 130) + ").", "Server</mark>]…"},
		{"clipped by fragment", "See [MCP Server](" + url + strings.Repeat("x", 230) + ").", "Server</mark>]…"},
		{"clipped closing tag", "MCP " + strings.Repeat("x", 163) + " Server.", "Server..."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := EmptyCorpus()
			snapshot.Pages = []PageRecord{{URL: "https://signoz.io/docs/install/docker/", BodyMarkdown: tc.body}}
			reg := newTestRegistry(t, snapshot)
			res, err := reg.Search(t.Context(), "MCP Server", "", 1)
			require.NoError(t, err)
			require.Len(t, res.Results, 1)
			snippet := res.Results[0].Snippet
			require.Contains(t, snippet, tc.want)
			require.Contains(t, snippet, "<mark>MCP</mark>")
			require.Equal(t, strings.Count(snippet, "<mark>"), strings.Count(snippet, "</mark>"), "unbalanced highlight in %q", snippet)
			require.NotRegexp(t, `<[^>]*$`, snippet, "incomplete tag in %q", snippet)
		})
	}
}

func TestSearchSnippetPreservesURLAsLinkLabel(t *testing.T) {
	label := "https://example.com/" + strings.Repeat("x", 103)
	snapshot := EmptyCorpus()
	snapshot.Pages = []PageRecord{{URL: "https://signoz.io/docs/metrics-management/docker-container-metrics/", BodyMarkdown: "Download [" + label + "](" + label + ")"}}
	reg := newTestRegistry(t, snapshot)
	res, err := reg.Search(t.Context(), "Download", "", 1)
	require.NoError(t, err)
	require.Len(t, res.Results, 1)
	require.Contains(t, res.Results[0].Snippet, "["+label+"]")
	require.NotContains(t, res.Results[0].Snippet, "](")
}
