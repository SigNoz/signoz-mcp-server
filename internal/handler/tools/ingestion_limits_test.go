package tools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	ingestionKeyID = "019947a7-f200-7000-8000-0000000000ab"
	limitID        = "019947a7-f200-7000-8000-000000000002"
	limitsPath     = "/api/v2/gateway/ingestion_limits"
	limitPath      = limitsPath + "/" + limitID
)

func TestIngestionLimitsDistinguishAnEmptyListFromMissingData(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		empty          bool
	}{
		{"no limits", `{"status":"success","data":null}`, true},
		{"missing data", `{"status":"success"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newAIToolsHandler(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, tc.response)
			})
			s := newMCPTestServer()
			h.RegisterIngestionLimitHandlers(s)
			result := callRegisteredTool(t, s, "signoz_list_ingestion_limits", `{"keyId":"`+ingestionKeyID+`"}`)
			if tc.empty {
				require.Equal(t, []any{}, resultStructuredMap(t, result)["limits"])
			} else {
				require.Equal(t, CodeUpstreamError, resultCode(t, result))
			}
		})
	}
}

func TestIngestionLimitsSeparateThresholdsAndReportedUsage(t *testing.T) {
	h, _ := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v2/gateway/ingestion_keys/"+ingestionKeyID+"/limits" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `{"status":"success","data":[{"id":"`+limitID+`","key_id":"`+ingestionKeyID+`","signal":"metrics","config":{"day":{"count":10000000000000000},"second":{"count":200}},"metric":{"day":{"count":9007199254740993}},"value":"never-return-key-material"}]}`)
	})
	// The SDK decodes numbers as float64, which would round the usage count of 2^53 + 1.
	result, err := h.handleListIngestionLimits(testCtx(), makeToolRequest("signoz_list_ingestion_limits", map[string]any{"keyId": strings.ToUpper(ingestionKeyID)}))
	require.NoError(t, err)
	require.NotContains(t, textContent(t, result), "never-return-key-material")
	body, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	require.NotContains(t, string(body), "never-return-key-material")
	require.Contains(t, textContent(t, result), `"count":9007199254740993`)
	var payload struct {
		Limits []map[string]json.RawMessage `json:"limits"`
	}
	require.NoError(t, json.Unmarshal(body, &payload))
	require.NotEmpty(t, payload.Limits)
	require.JSONEq(t, `{"day":{"count":10000000000000000},"second":{"count":200}}`, string(payload.Limits[0]["config"]))
	require.Equal(t, `{"day":{"count":9007199254740993}}`, string(payload.Limits[0]["metric"]))
}

func TestCreateIngestionLimitUsesTheCanonicalRouteAndReadsBack(t *testing.T) {
	h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST " + limitsPath:
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprint(w, `{"status":"success","data":{"id":"`+limitID+`"}}`)
		case "GET " + limitPath:
			_, _ = fmt.Fprint(w, `{"status":"success","data":{"id":"`+limitID+`","key_id":"`+ingestionKeyID+`","signal":"logs","config":{"day":{"size":1073741824}},"metric":{"day":{"size":123}}}}`)
		default:
			http.NotFound(w, r)
		}
	})
	s := newMCPTestServer()
	h.RegisterIngestionLimitHandlers(s)
	const input = `{"keyId":"` + ingestionKeyID + `","signal":"logs","config":{"day":{"size":1073741824}}}`
	result := callRegisteredTool(t, s, "signoz_create_ingestion_limit", input)
	require.Contains(t, textContent(t, result), `"size":123`)
	for _, req := range requests() {
		if req.Method == "POST" {
			require.JSONEq(t, input, req.Body)
		}
	}
}

func TestIngestionLimitCreateDistinguishesAnInterruptedWriteFromARejection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		code   string
	}{
		{"interrupted after acceptance", http.StatusCreated, CodeUpstreamError},
		{"no status", 0, CodeUpstreamError},
		{"denied with incomplete body", http.StatusUnavailableForLegalReasons, CodeLicenseUnavailable},
		{"web page", http.StatusOK, CodeUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != limitsPath {
					http.NotFound(w, r)
					return
				}
				switch tc.status {
				case 0:
					panic(http.ErrAbortHandler)
				case http.StatusOK:
					w.Header().Set("Content-Type", "text/html")
					_, _ = fmt.Fprint(w, "<html>Login</html>")
				default:
					w.Header().Set("Content-Length", "512")
					w.WriteHeader(tc.status)
					_, _ = fmt.Fprint(w, `{"status":`)
				}
			})
			s := newMCPTestServer()
			h.RegisterIngestionLimitHandlers(s)
			result := callRegisteredTool(t, s, "signoz_create_ingestion_limit", `{"keyId":"`+ingestionKeyID+`","signal":"logs","config":{"day":{"size":1024}}}`)
			require.Len(t, requests(), 1)
			require.Equal(t, tc.code, resultCode(t, result))
			fields := resultStructuredMap(t, result)
			if tc.status == http.StatusCreated {
				require.Equal(t, true, fields["mutationCommitted"])
			} else {
				require.NotContains(t, fields, "mutationCommitted")
			}
			if tc.code == CodeUpstreamError {
				require.Contains(t, textContent(t, result), "Do not repeat")
				require.Contains(t, textContent(t, result), "signoz_list_ingestion_limits")
			}
			if tc.status == http.StatusOK {
				require.Contains(t, fields["message"], "ingestion gateway")
				require.Contains(t, fields["message"], "signoz-mcp-server")
			}
		})
	}
}

func TestIngestionLimitPatchPreservesOtherWindowsAndReportsFailedVerification(t *testing.T) {
	var saved atomic.Bool
	h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + limitPath:
			if saved.Load() {
				w.WriteHeader(http.StatusForbidden)
				_, _ = fmt.Fprint(w, `{"status":"error","error":{"type":"forbidden","code":"forbidden","message":"secret-in-upstream-body"}}`)
				return
			}
			_, _ = fmt.Fprint(w, `{"status":"success","data":{"id":"`+limitID+`","key_id":"`+ingestionKeyID+`","signal":"metrics","config":{"day":{"count":1000000},"second":{"count":999,"size":777}},"tags":["prod"]}}`)
		case "PATCH " + limitPath:
			saved.Store(true)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
	s := newMCPTestServer()
	h.RegisterIngestionLimitHandlers(s)
	wrongUnit := callRegisteredTool(t, s, "signoz_update_ingestion_limit", `{"id":"`+limitID+`","config":{"second":{"size":1000}}}`)
	require.Equal(t, CodeValidationFailed, resultCode(t, wrongUnit))
	require.False(t, saved.Load())
	result := callRegisteredTool(t, s, "signoz_update_ingestion_limit", `{"id":"`+limitID+`","config":{"second":{"count":1000}}}`)
	fields := resultStructuredMap(t, result)
	require.Equal(t, CodePermissionDenied, fields["code"])
	require.Equal(t, true, fields["mutationCommitted"])
	require.NotContains(t, fields["message"], "retry only this operation")
	require.Equal(t, limitID, fields["id"])
	require.NotContains(t, fmt.Sprint(fields, result.Content), "secret-in-upstream-body")
	for _, req := range requests() {
		if req.Method == "PATCH" {
			require.JSONEq(t, `{"config":{"day":{"count":1000000},"second":{"count":1000,"size":777}},"tags":["prod"]}`, req.Body)
		}
	}
}

func TestIngestionLimitClearVerifiesOnlyTheRemainingWindow(t *testing.T) {
	const day = `{"day":{"size":5000}}`
	const both = `{"day":{"size":5000},"second":{"size":10}}`
	for _, savedConfig := range []string{day, both} {
		var saved atomic.Bool
		h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.Method + " " + r.URL.Path {
			case "GET " + limitPath:
				config := both
				if saved.Load() {
					config = savedConfig
				}
				_, _ = fmt.Fprint(w, `{"status":"success","data":{"id":"`+limitID+`","key_id":"`+ingestionKeyID+`","signal":"logs","config":`+config+`}}`)
			case "PATCH " + limitPath:
				saved.Store(true)
				w.WriteHeader(http.StatusNoContent)
			default:
				http.NotFound(w, r)
			}
		})
		s := newMCPTestServer()
		h.RegisterIngestionLimitHandlers(s)
		result := callRegisteredTool(t, s, "signoz_update_ingestion_limit", `{"id":"`+limitID+`","config":{"second":null}}`)
		require.True(t, saved.Load())
		for _, req := range requests() {
			if req.Method == "PATCH" {
				require.JSONEq(t, `{"config":`+day+`}`, req.Body)
			}
		}
		fields := resultStructuredMap(t, result)
		if savedConfig == both {
			require.True(t, result.IsError)
			require.Equal(t, true, fields["mutationCommitted"])
			continue
		}
		config := fields["limit"].(map[string]any)["config"]
		require.Equal(t, map[string]any{"day": map[string]any{"size": float64(5000)}}, config)
	}
}

func TestDeleteIngestionLimitRequiresVerifiedAbsence(t *testing.T) {
	for _, exists := range []bool{true, false} {
		t.Run(fmt.Sprintf("still_present=%t", exists), func(t *testing.T) {
			var deleted atomic.Bool
			h, _ := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "DELETE " + limitPath:
					deleted.Store(true)
					// Even if an accepted delete's body cuts off, a GET can verify absence.
					w.Header().Set("Content-Length", "512")
					w.WriteHeader(http.StatusOK)
					_, _ = fmt.Fprint(w, `{"status":`)
				case "GET " + limitPath:
					if !deleted.Load() {
						http.Error(w, "delete was not requested", http.StatusBadRequest)
						return
					}
					if exists {
						_, _ = fmt.Fprint(w, `{"status":"success","data":{"id":"`+limitID+`","key_id":"`+ingestionKeyID+`","config":{"day":{"count":400}},"signal":"metrics"}}`)
						return
					}
					w.WriteHeader(http.StatusNotFound)
					_, _ = fmt.Fprint(w, `{"status":"error","error":{"type":"not-found","message":"missing limit"}}`)
				default:
					w.WriteHeader(http.StatusForbidden)
				}
			})
			s := newMCPTestServer()
			h.RegisterIngestionLimitHandlers(s)
			result := callRegisteredTool(t, s, "signoz_delete_ingestion_limit", `{"id":"`+limitID+`"}`)
			if exists {
				require.Equal(t, CodeUpstreamError, resultCode(t, result))
				require.Equal(t, true, resultStructuredMap(t, result)["mutationCommitted"])
				return
			}
			require.JSONEq(t, `{"id":"`+limitID+`","deleted":true}`, textContent(t, result))
		})
	}
}

func TestUnavailableGatewayIsDistinctFromAMissingLimit(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
	}{
		{http.StatusNotImplemented, CodeUnsupported},
		{http.StatusNotFound, CodeNotFound},
		{http.StatusUnauthorized, CodeUnauthorized},
	} {
		t.Run(tc.code, func(t *testing.T) {
			h, _ := newAIToolsHandler(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, `{"status":"error","error":{"code":"token_expired","message":"gateway-secret-canary","type":"unauthenticated"}}`)
			})
			s := newMCPTestServer()
			h.RegisterIngestionLimitHandlers(s)
			result := callRegisteredTool(t, s, "signoz_get_ingestion_limit", `{"id":"`+limitID+`"}`)
			require.Equal(t, tc.code, resultCode(t, result))
			if tc.status == http.StatusUnauthorized {
				require.Equal(t, map[string]any{"code": "token_expired"}, resultStructuredMap(t, result)["upstreamAuth"])
				require.NotContains(t, textContent(t, result), "gateway-secret-canary")
			}
		})
	}
}
