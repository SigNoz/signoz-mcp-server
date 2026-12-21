package tools

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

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
