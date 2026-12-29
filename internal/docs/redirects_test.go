package docs

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFetchDocFollowsPublishedRedirectOnlyWhenOriginalIsMissing(t *testing.T) {
	const original = "https://signoz.io/docs/instrumentation/opentelemetry-nodejs"
	const target = "https://signoz.io/docs/instrumentation/javascript/opentelemetry-nodejs.md"
	ctx := t.Context()
	snapshot := CorpusSnapshot{
		SchemaVersion: CorpusSchemaVersion,
		Pages:         []PageRecord{{URL: target, BodyMarkdown: "# Node.js\n\n## Setup\n\nInstall the SDK."}},
	}
	reg, err := NewIndexRegistry(ctx, snapshot)
	require.NoError(t, err)
	defer reg.Close(context.Background())

	for _, source := range []string{original, original + "/", original + ".md"} {
		doc, code, err := reg.FetchDoc(ctx, source, "setup")
		require.NoError(t, err)
		require.Empty(t, code, source)
		require.Equal(t, target, doc.URL)
		require.Equal(t, "## Setup\n\nInstall the SDK.", doc.Content)
	}
	_, code, err := reg.FetchDoc(ctx, original+"-missing", "")
	require.NoError(t, err)
	require.Equal(t, CodeDocNotFound, code)

	snapshot.Pages = append(snapshot.Pages, PageRecord{URL: original + ".md", BodyMarkdown: "# Restored guide"})
	require.NoError(t, reg.Swap(ctx, snapshot))
	doc, code, err := reg.FetchDoc(ctx, original, "")
	require.NoError(t, err)
	require.Empty(t, code)
	require.Equal(t, "# Restored guide", doc.Content)
}
