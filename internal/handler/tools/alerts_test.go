package tools

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestListAlertsSendsOneFilterPerMatcher(t *testing.T) {
	h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/alerts" {
			_, _ = w.Write([]byte(`{"status":"success","data":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{}}`))
	})
	want := []string{
		`alertname="High CPU, west"`,
		`team!="a\",b"`,
		`host=~"web[0-9]{1,3}"`,
		`path="root\\"`,
		`severity=critical`,
	}
	filter := " , " + strings.Join(want, " , ") + ", "
	result, err := h.handleListAlerts(testCtx(), makeToolRequest("signoz_list_alerts", map[string]any{"filter": filter}))
	require.NoError(t, err)
	require.False(t, result.IsError, allTextBlocks(result))
	for _, req := range requests() {
		if req.Path == "/api/v1/alerts" {
			query, err := url.ParseQuery(req.Query)
			require.NoError(t, err)
			require.Equal(t, want, query["filter"])
			return
		}
	}
	t.Fatal("no request for alert instances")
}
