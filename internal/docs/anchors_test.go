package docs

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFetchDocResolvesWebsiteFragmentsToReusableHeadingIDs(t *testing.T) {
	// The website uses #configure-2 for Claude Desktop, while the MCP ID selects Codex.
	const body = `# Setup
### Configure
Add Claude Code.
### Configure
Add Codex.
### Configure
Add Claude Desktop.
## Step 4: Allow Pub/Sub to call the Collector
Grant access.
## http_url
URL of the request.
## Part 1
First.
## Part 2
Second.
## Part
Third.
## Part
Fourth.
### One-Click Integration

## One-Click Integration

Connect your AWS account.
## Migration
### Language SDKs
### Language SDKs
Cloud to self-hosted.
### Language SDKs
Self-hosted to cloud.
## Export
## Export
Download a copy.`
	snapshot := EmptyCorpus()
	snapshot.Pages = []PageRecord{{URL: "https://signoz.io/docs/setup.md", BodyMarkdown: body}}
	reg := newTestRegistry(t, snapshot)
	for _, tc := range []struct{ fragment, id, section string }{
		{"configure-1", "configure-2", "### Configure\nAdd Codex."},
		{"configure-2", "configure-3", "### Configure\nAdd Claude Desktop."},
		{"step-4-allow-pubsub-to-call-the-collector", "step-4-allow-pub-sub-to-call-the-collector", "## Step 4: Allow Pub/Sub to call the Collector\nGrant access."},
		{"http%5Furl", "http-url", "## http_url\nURL of the request."},
		{"part-3", "part-3", "## Part\nFourth.\n### One-Click Integration"},
		{"one-click-integration", "one-click-integration-2", "## One-Click Integration\n\nConnect your AWS account."},
		{"language-sdks", "language-sdks-2", "### Language SDKs\nCloud to self-hosted."},
		{"language-sdks-1", "language-sdks-3", "### Language SDKs\nSelf-hosted to cloud."},
		{"export", "export-2", "## Export\nDownload a copy."},
	} {
		t.Run(tc.fragment, func(t *testing.T) {
			doc, code, err := reg.FetchDoc(t.Context(), "/docs/setup/?client=desktop#"+tc.fragment, "")
			require.NoError(t, err)
			require.Empty(t, code)
			require.Equal(t, tc.section, doc.Content)
			require.Equal(t, tc.id, doc.Heading)
			replay, code, err := reg.FetchDoc(t.Context(), doc.URL, doc.Heading)
			require.NoError(t, err)
			require.Empty(t, code)
			require.Equal(t, doc.Content, replay.Content)
		})
	}
	_, code, err := reg.FetchDoc(t.Context(), "/docs/setup/#configure-3", "")
	require.NoError(t, err)
	require.Equal(t, CodeHeadingMissing, code, "an unknown website fragment must not select a similarly numbered MCP heading")
}
