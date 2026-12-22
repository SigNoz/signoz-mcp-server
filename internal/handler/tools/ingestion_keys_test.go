package tools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

const ingestionKeysPath = "/api/v2/gateway/ingestion_keys"

func TestIngestionKeySearchPagesByNameAndReturnsValues(t *testing.T) {
	h, _ := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != "GET" || r.URL.Path != ingestionKeysPath+"/search" || q.Get("name") != "db + app" || q.Get("per_page") != "1" {
			http.NotFound(w, r)
			return
		}
		page := q.Get("page")
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"keys":[{"id":"%s","name":"db + app %s","value":"credential-%s","expires_at":"0001-01-01T00:00:00Z"}],"_pagination":{"page":%s,"per_page":1,"total":2}}}`, ingestionKeyID, page, page, page)
	})
	s := newMCPTestServer()
	h.RegisterIngestionKeyHandlers(s)
	args := map[string]any{"searchText": "db + app", "limit": "1"}
	for page := 1; page <= 2; page++ {
		raw, err := json.Marshal(args)
		require.NoError(t, err)
		result := callRegisteredTool(t, s, "signoz_list_ingestion_keys", string(raw))
		fields := resultStructuredMap(t, result)
		require.Len(t, fields["keys"], 1)
		key := fields["keys"].([]any)[0].(map[string]any)
		require.Equal(t, fmt.Sprintf("credential-%d", page), key["value"])
		require.Equal(t, "never", key["expiresAt"])
		pagination := fields["pagination"].(map[string]any)
		require.Equal(t, page == 1, pagination["hasMore"])
		if page == 1 {
			require.NotEmpty(t, pagination["nextCursor"])
			args["cursor"] = pagination["nextCursor"]
			for _, wrong := range []map[string]any{
				{"cursor": args["cursor"], "limit": "1"},
				{"cursor": args["cursor"], "limit": "1", "searchText": "different"},
				{"cursor": args["cursor"], "limit": "2", "searchText": "db + app"},
			} {
				bad, err := json.Marshal(wrong)
				require.NoError(t, err)
				failure := callRegisteredTool(t, s, "signoz_list_ingestion_keys", string(bad))
				require.Equal(t, CodeValidationFailed, resultCode(t, failure))
				require.Contains(t, textContent(t, failure), "cursor")
			}
		} else {
			require.NotContains(t, pagination, "nextCursor")
		}
	}
}

func TestIngestionKeyInventoryDistinguishesEmptyAndIncompletePages(t *testing.T) {
	for _, tc := range []struct {
		name  string
		data  string
		empty bool
	}{
		{"no keys", `{"keys":null,"_pagination":{"page":1,"per_page":10,"total":0}}`, true},
		{"omitted empty list", `{"_pagination":{"page":1,"per_page":10,"total":0}}`, true},
		{"missing records", `{"keys":null,"_pagination":{"page":1,"per_page":10,"total":1}}`, false},
		{"missing pagination", `{"keys":[]}`, false},
		{"different page", `{"keys":[],"_pagination":{"page":2,"per_page":10,"total":0}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != ingestionKeysPath || r.URL.Query().Get("page") != "1" || r.URL.Query().Get("per_page") != "10" {
					http.NotFound(w, r)
					return
				}
				_, _ = fmt.Fprintf(w, `{"status":"success","data":%s}`, tc.data)
			})
			s := newMCPTestServer()
			h.RegisterIngestionKeyHandlers(s)
			result := callRegisteredTool(t, s, "signoz_list_ingestion_keys", `{}`)
			if tc.empty {
				require.Equal(t, []any{}, resultStructuredMap(t, result)["keys"])
			} else {
				require.Equal(t, CodeUpstreamError, resultCode(t, result))
			}
		})
	}
}

func TestIngestionKeyLookupReturnsOnlyTheRequestedCredential(t *testing.T) {
	h, _ := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != ingestionKeysPath+"/"+ingestionKeyID && r.URL.Path != ingestionKeysPath+"/"+limitID {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `{"status":"success","data":{"id":"`+ingestionKeyID+`","name":"logs","value":"fixture-only","tags":["edge"],"expires_at":"2032-01-01T02:00:00+02:00","limits":[{"signal":"logs"}]}}`)
	})
	s := newMCPTestServer()
	h.RegisterIngestionKeyHandlers(s)
	key := callRegisteredTool(t, s, "signoz_get_ingestion_key", `{"id":"`+ingestionKeyID+`"}`)
	require.JSONEq(t, `{"id":"`+ingestionKeyID+`","name":"logs","value":"fixture-only","tags":["edge"],"expiresAt":"2032-01-01T00:00:00Z"}`, textContent(t, key))
	other := callRegisteredTool(t, s, "signoz_get_ingestion_key", `{"id":"`+limitID+`"}`)
	require.Equal(t, CodeUpstreamError, resultCode(t, other))
	require.NotContains(t, textContent(t, other), "fixture-only")
}

func TestCreateIngestionKeyReturnsTheIssuedValue(t *testing.T) {
	h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != ingestionKeysPath {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprint(w, `{"status":"success","data":{"id":"`+ingestionKeyID+`","value":"fresh-credential"}}`)
	})
	s := newMCPTestServer()
	h.RegisterIngestionKeyHandlers(s)
	result := callRegisteredTool(t, s, "signoz_create_ingestion_key", `{"name":"exporter","expiresAt":"2099-03-01T11:12:13+05:30","tags":["prod"],"searchContext":"Issue an exporter key"}`)
	require.Equal(t, map[string]any{"id": ingestionKeyID, "value": "fresh-credential"}, resultStructuredMap(t, result))
	require.JSONEq(t, `{"name":"exporter","expires_at":"2099-03-01T05:42:13Z","tags":["prod"]}`, requests()[0].Body)
}

func TestIngestionKeyCreateRecoversWithoutIssuingADuplicate(t *testing.T) {
	for _, tc := range []struct {
		name      string
		committed bool
	}{
		{"created without a value", true},
		{"connection lost before status", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
				if !tc.committed {
					panic(http.ErrAbortHandler)
				}
				w.WriteHeader(http.StatusCreated)
				_, _ = fmt.Fprint(w, `{"status":"success","data":{"id":"`+ingestionKeyID+`"}}`)
			})
			s := newMCPTestServer()
			h.RegisterIngestionKeyHandlers(s)
			result := callRegisteredTool(t, s, "signoz_create_ingestion_key", `{"name":"checkout","expiresAt":"never"}`)
			require.Len(t, requests(), 1)
			require.JSONEq(t, `{"name":"checkout","expires_at":"0001-01-01T00:00:00Z"}`, requests()[0].Body)
			require.Equal(t, CodeUpstreamError, resultCode(t, result))
			if tc.committed {
				require.Equal(t, true, resultStructuredMap(t, result)["mutationCommitted"])
				require.Equal(t, ingestionKeyID, resultStructuredMap(t, result)["id"])
				require.Contains(t, textContent(t, result), "signoz_get_ingestion_key")
				require.Contains(t, textContent(t, result), ingestionKeyID)
			} else {
				require.Contains(t, textContent(t, result), "signoz_list_ingestion_keys")
				require.NotContains(t, resultStructuredMap(t, result), "mutationCommitted")
			}
		})
	}
}

func TestInvalidIngestionKeyRequestsDoNotReachTheGateway(t *testing.T) {
	h, requests := newAIToolsHandler(t, http.NotFound)
	s := newMCPTestServer()
	h.RegisterIngestionKeyHandlers(s)
	for _, tc := range []struct{ tool, args, field string }{
		{"signoz_create_ingestion_key", `{"name":"checkout","expiresAt":"2020-01-01T00:00:00Z"}`, "expiresAt"},
		{"signoz_create_ingestion_key", `{"name":"checkout","expiresAt":"never","value":"client-supplied"}`, "value"},
		{"signoz_get_ingestion_key", `{"id":"not-a-public-id"}`, "id"},
		{"signoz_list_ingestion_keys", `["checkout"]`, "JSON object"},
		{"signoz_list_ingestion_keys", `"{\"searchText\":\"checkout\"}"`, "JSON object"},
		{"signoz_list_ingestion_keys", `{"name":"checkout"}`, "searchText"},
		{"signoz_list_ingestion_keys", `{"searchText":null}`, "searchText"},
		{"signoz_list_ingestion_keys", `{"searchText":" "}`, "searchText"},
		{"signoz_list_ingestion_keys", `{"cursor":null}`, "cursor"},
		{"signoz_list_ingestion_keys", `{"cursor":""}`, "cursor"},
		{"signoz_list_ingestion_keys", `{"limit":"0"}`, "limit"},
	} {
		result := callRegisteredTool(t, s, tc.tool, tc.args)
		require.Equal(t, CodeValidationFailed, resultCode(t, result))
		require.Contains(t, textContent(t, result), tc.field)
	}
	require.Empty(t, requests())
}
