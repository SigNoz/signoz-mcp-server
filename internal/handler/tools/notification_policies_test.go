package tools

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNotificationPolicyUpdatePreservesRoutingAndReadsBack(t *testing.T) {
	const id = "019947a7-f200-7000-8000-000000000001"
	const path = "/api/v1/route_policies/" + id
	const fields = `"name":"checkout","expression":"service.name == \"checkout\"  && tier == \"api\"","channels":["Z on-call","A chat"]`
	var saved atomic.Bool
	h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + path:
			author := "before"
			if saved.Load() {
				author = "after"
			}
			_, _ = fmt.Fprintf(w, `{"status":"success","data":{"kind":"policy","id":"%s",%s,"tags":["z","a"],"description":"keep","updatedBy":"%s"}}`, id, fields, author)
		case "PUT " + path:
			saved.Store(true)
			w.Header().Set("Content-Length", "512")
			_, _ = fmt.Fprint(w, `{"status":"success","data":{"updatedBy":"write echo"}}`)
		default:
			http.NotFound(w, r)
		}
	})
	s := newMCPTestServer()
	h.RegisterNotificationPolicyHandlers(s)
	result := callRegisteredTool(t, s, "signoz_update_notification_policy", `{"id":"`+strings.ToUpper(id)+`",`+fields+`,"searchContext":"keep existing tags"}`)
	require.Equal(t, "after", resultStructuredMap(t, result)["updatedBy"])
	require.Contains(t, textContent(t, result), "&&")
	for _, req := range requests() {
		if req.Method == "PUT" {
			require.JSONEq(t, `{`+fields+`,"tags":["z","a"],"description":"keep"}`, req.Body)
		}
	}
}

func TestNotificationPolicyCannotDeleteAnAlertRuleRoute(t *testing.T) {
	const id = "019947a7-f200-7000-8000-000000000002"
	h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"id":"%s","kind":"rule","name":"direct","expression":"true","channels":["pager"]}}`, id)
	})
	s := newMCPTestServer()
	h.RegisterNotificationPolicyHandlers(s)
	result := callRegisteredTool(t, s, "signoz_delete_notification_policy", `{"id":"`+id+`"}`)
	require.Equal(t, CodeUpstreamError, resultCode(t, result))
	require.Contains(t, textContent(t, result), "signoz_update_alert")
	for _, req := range requests() {
		require.Equal(t, "GET", req.Method)
	}
}

func TestNotificationPolicyReadbackDenialPreservesTheCreatedID(t *testing.T) {
	const id = "019947a7-f200-7000-8000-000000000003"
	h, _ := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/route_policies":
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, `{"status":"success","data":{"id":"%s"}}`, id)
		case "GET /api/v1/route_policies/" + id:
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, forbiddenBody)
		default:
			http.NotFound(w, r)
		}
	})
	s := newMCPTestServer()
	h.RegisterNotificationPolicyHandlers(s)
	result := callRegisteredTool(t, s, "signoz_create_notification_policy", `{"name":"fallback","expression":"true","channels":["pager"]}`)
	fields := resultStructuredMap(t, result)
	require.Equal(t, CodePermissionDenied, fields["code"])
	require.Equal(t, true, fields["mutationCommitted"])
	require.Equal(t, id, fields["id"])
	require.Contains(t, fields["message"], "Do not repeat")
	require.NotContains(t, fields["message"], "retry only this operation")
}

func TestNotificationPolicyCreationReportsWhatSigNozConfirmed(t *testing.T) {
	for _, tc := range []struct {
		status   int
		code     string
		guidance string
	}{
		{http.StatusCreated, CodeUpstreamError, "signoz_list_notification_policies"},
		{http.StatusOK, CodeUpstreamError, "HTML"},
		{http.StatusForbidden, CodePermissionDenied, ""},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != "/api/v1/route_policies" {
					http.NotFound(w, r)
					return
				}
				switch tc.status {
				case http.StatusOK:
					w.Header().Set("Content-Type", "text/html")
					_, _ = fmt.Fprint(w, "<html>Login</html>")
				case http.StatusForbidden:
					w.WriteHeader(tc.status)
					_, _ = fmt.Fprint(w, forbiddenBody)
				default:
					w.Header().Set("Content-Length", "512")
					w.WriteHeader(tc.status)
					_, _ = fmt.Fprint(w, `{"status":`)
				}
			})
			s := newMCPTestServer()
			h.RegisterNotificationPolicyHandlers(s)
			result := callRegisteredTool(t, s, "signoz_create_notification_policy", `{"name":"fallback","expression":"true","channels":["pager"]}`)
			require.Len(t, requests(), 1)
			fields := resultStructuredMap(t, result)
			require.Equal(t, tc.code, fields["code"])
			if tc.guidance != "" {
				require.Contains(t, fields["message"], tc.guidance)
			}
			if tc.status == http.StatusCreated {
				require.Equal(t, true, fields["mutationCommitted"])
				require.Contains(t, fields["message"], "Do not repeat")
			} else {
				require.NotContains(t, fields, "mutationCommitted")
			}
		})
	}
}

func TestNotificationPolicyCreationPreservesCancellationAndRecovery(t *testing.T) {
	h, _ := newAIToolsHandler(t, http.NotFound)
	canceled, cancel := context.WithCancel(testCtx())
	cancel()
	expired, stop := context.WithDeadline(testCtx(), time.Now().Add(-time.Second))
	defer stop()
	req := makeToolRequest("signoz_create_notification_policy", map[string]any{"name": "fallback", "expression": "true", "channels": []any{"pager"}})
	for code, ctx := range map[string]context.Context{CodeCanceled: canceled, CodeTimeout: expired} {
		result, err := h.handleCreateNotificationPolicy(ctx, req)
		require.NoError(t, err)
		fields := resultStructuredMap(t, result)
		require.Equal(t, code, fields["code"])
		require.NotContains(t, fields, "mutationCommitted")
		require.Contains(t, fields["message"], "Do not repeat")
		require.Contains(t, fields["message"], "signoz_list_notification_policies")
	}
}
