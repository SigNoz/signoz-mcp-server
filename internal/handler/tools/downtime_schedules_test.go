package tools

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDowntimeFiltersAndPagesSurviveChangesInUpstreamOrder(t *testing.T) {
	var reversed atomic.Bool
	h, _ := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/downtime_schedules" || r.URL.Query().Get("active") != "false" || r.URL.Query().Get("recurring") != "true" {
			http.NotFound(w, r)
			return
		}
		const first = `{"id":"019947a7-f200-7000-8000-000000000001","name":"First","alertIds":[],"kind":"recurring","status":"upcoming","schedule":{"timezone":"UTC","startTime":"2030-01-07T02:00:00Z","recurrence":{"duration":"1h","repeatType":"daily"}}}`
		const second = `{"id":"019947a7-f200-7000-8000-000000000002","name":"Second","alertIds":[],"kind":"recurring","status":"upcoming","schedule":{"timezone":"UTC","startTime":"2030-01-07T05:00:00Z","recurrence":{"duration":"2h","repeatType":"daily"}}}`
		if reversed.Swap(true) {
			_, _ = fmt.Fprintf(w, `{"status":"success","data":[%s,%s]}`, second, first)
		} else {
			_, _ = fmt.Fprintf(w, `{"status":"success","data":[%s,%s]}`, first, second)
		}
	})
	s := newMCPTestServer()
	h.RegisterDowntimeScheduleHandlers(s)
	first := callRegisteredTool(t, s, "signoz_list_downtime_schedules", `{"active":"false","recurring":true,"limit":"1"}`)
	page := successJSON(t, textContent(t, first))
	require.Len(t, page["data"], 1)
	require.Equal(t, "First", page["data"].([]any)[0].(map[string]any)["name"])
	next := page["pagination"].(map[string]any)["nextOffset"]
	second := callRegisteredTool(t, s, "signoz_list_downtime_schedules", fmt.Sprintf(`{"active":false,"recurring":"true","limit":1,"offset":"%v"}`, next))
	page = successJSON(t, textContent(t, second))
	require.Equal(t, "Second", page["data"].([]any)[0].(map[string]any)["name"])
	require.Equal(t, false, page["pagination"].(map[string]any)["hasMore"])
}

func TestDowntimeEditProtectsRecurrenceAndPreservesOmittedFields(t *testing.T) {
	const id = "019947a7-f200-7000-8000-00000000000a"
	const path = "/api/v1/downtime_schedules/" + id
	const fieldsToKeep = `"alertIds":["019947a7-f200-7000-8000-000000000001"],"scope":"tier == 'api'","description":"keep","schedule":{"timezone":"UTC","startTime":"2030-01-07T02:00:00Z","endTime":"2030-03-01T00:00:00Z","recurrence":{"duration":"45m","repeatType":"daily"}}`
	var saved atomic.Bool
	h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + path:
			name := "Nightly"
			if saved.Load() {
				name = "Batch"
			}
			_, _ = fmt.Fprintf(w, `{"status":"success","data":{"id":"%s","name":"%s","kind":"recurring","status":"upcoming","updatedBy":"operator",`+fieldsToKeep+`}}`, id, name)
		case "PUT " + path:
			saved.Store(true)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
	s := newMCPTestServer()
	h.RegisterDowntimeScheduleHandlers(s)
	// Changing a bound must not drop the repeat pattern, or vice versa.
	for field, edit := range map[string]string{
		"schedule.recurrence": `"endTime":"2030-06-07T02:00:00Z"`,
		"schedule.endTime":    `"recurrence":{"duration":"2h","repeatType":"daily"}`,
	} {
		rejected := callRegisteredTool(t, s, "signoz_update_downtime_schedule", `{"id":"`+id+`","schedule":{"timezone":"UTC","startTime":"2030-01-07T02:00:00Z",`+edit+`}}`)
		require.Equal(t, CodeValidationFailed, resultCode(t, rejected))
		require.Contains(t, textContent(t, rejected), field)
		require.False(t, saved.Load())
	}

	result := callRegisteredTool(t, s, "signoz_update_downtime_schedule", fmt.Sprintf(`{"id":"%s","name":"Batch","updatedBy":"operator","status":"upcoming","kind":"recurring","searchContext":"rename"}`, strings.ToUpper(id)))
	fields := resultStructuredMap(t, result)
	require.Equal(t, "Batch", fields["name"])
	require.NotContains(t, fields, "notes")
	for _, req := range requests() {
		if req.Method == "PUT" {
			require.JSONEq(t, `{"name":"Batch",`+fieldsToKeep+`}`, req.Body)
		}
	}
}

func TestDowntimeCreationPreservesIDWhenVerificationIsDenied(t *testing.T) {
	const id = "019947a7-f200-7000-8000-000000000002"
	h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/downtime_schedules":
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, `{"status":"success","data":{"id":"%s"}}`, id)
		case "GET /api/v1/downtime_schedules/" + id:
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, forbiddenBody)
		default:
			http.NotFound(w, r)
		}
	})
	s := newMCPTestServer()
	h.RegisterDowntimeScheduleHandlers(s)
	result := callRegisteredTool(t, s, "signoz_create_downtime_schedule", `{"name":"deploy","alertIds":[],"scope":"service.name == 'checkout'","schedule":{"timezone":"UTC","startTime":"2030-01-07T02:00:00Z","endTime":"2030-01-07T03:00:00Z"},"searchContext":42}`)
	fields := resultStructuredMap(t, result)
	require.Equal(t, CodePermissionDenied, fields["code"])
	require.Equal(t, true, fields["mutationCommitted"])
	require.Equal(t, id, fields["id"])
	require.Contains(t, fields["message"], id)
	require.Contains(t, fields["message"], "Do not repeat")
	require.NotContains(t, fields["message"], "retry only this operation")
	for _, req := range requests() {
		if req.Method == "POST" {
			require.JSONEq(t, `{"name":"deploy","alertIds":[],"scope":"service.name == 'checkout'","schedule":{"timezone":"UTC","startTime":"2030-01-07T02:00:00Z","endTime":"2030-01-07T03:00:00Z"}}`, req.Body)
		}
	}
}

func TestDowntimeEditStopsWhenRuleSelectionIsMissing(t *testing.T) {
	h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"status":"success","data":{"id":"019947a7-f200-7000-8000-000000000001","name":"Deploy","kind":"fixed","status":"upcoming","schedule":{"timezone":"UTC","startTime":"2030-01-07T02:00:00Z","endTime":"2030-01-07T03:00:00Z"}}}`)
	})
	s := newMCPTestServer()
	h.RegisterDowntimeScheduleHandlers(s)
	result := callRegisteredTool(t, s, "signoz_update_downtime_schedule", `{"id":"019947a7-f200-7000-8000-000000000001","name":"renamed"}`)
	require.Equal(t, CodeUpstreamError, resultCode(t, result))
	for _, req := range requests() {
		require.Equal(t, "GET", req.Method, "missing alertIds must never broaden the mute to every rule")
	}
}
