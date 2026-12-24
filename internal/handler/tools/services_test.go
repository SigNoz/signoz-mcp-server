package tools

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
)

// When no traced services are active in the window, signoz_list_services must
// point callers to metrics and logs before concluding the workspace has no traffic.
func TestListServicesEmptyResultNotesMetricsAndLogs(t *testing.T) {
	body := `{"status":"success","data":[]}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer upstream.Close()
	h := newTestHandler(signozclient.NewClient(logpkg.New("error"), upstream.URL, "k", "SIGNOZ-API-KEY", nil))
	server := newMCPTestServer()
	h.RegisterServiceHandlers(server)

	empty := callRegisteredTool(t, server, "signoz_list_services", `{"timeRange":"1h"}`)
	require.False(t, empty.IsError)
	notes := structuredNotes(t, empty)
	require.Contains(t, notes, listServicesEmptyNote)
	var foundTextNote bool
	for _, block := range empty.Content[1:] {
		if text, ok := mcp.AsTextContent(block); ok && text.Text == listServicesEmptyNote {
			foundTextNote = true
		}
	}
	require.True(t, foundTextNote, "empty-services note must appear in content blocks as well as structuredContent.notes")

	pagedEmpty := callRegisteredTool(t, server, "signoz_list_services", `{"timeRange":"1h","offset":50}`)
	require.False(t, pagedEmpty.IsError)
	require.Contains(t, structuredNotes(t, pagedEmpty), listServicesEmptyNote)

	body = `{"status":"success","data":[{"serviceName":"checkout","numCalls":10,"callRate":0.1}]}`
	nonEmpty := callRegisteredTool(t, server, "signoz_list_services", `{"timeRange":"1h"}`)
	require.False(t, nonEmpty.IsError)
	require.NotContains(t, structuredNotes(t, nonEmpty), listServicesEmptyNote)

	pastLastPage := callRegisteredTool(t, server, "signoz_list_services", `{"timeRange":"1h","offset":50}`)
	require.False(t, pastLastPage.IsError)
	require.NotContains(t, structuredNotes(t, pastLastPage), listServicesEmptyNote)
}
