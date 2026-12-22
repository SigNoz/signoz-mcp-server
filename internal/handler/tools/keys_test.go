package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SigNoz/signoz-mcp-server/internal/client"
	"github.com/SigNoz/signoz-mcp-server/internal/config"
)

const (
	testAccountID       = "019947a7-f200-7000-8000-000000000001"
	testKeyID           = "019947a7-f200-7000-8000-000000000002"
	testOrgID           = "019947a7-f200-7000-8000-000000000003"
	ingestionKeysPath   = "/api/v2/gateway/ingestion_keys"
	testAccountKeysPath = "/api/v1/service_accounts/" + testAccountID + "/keys"
)

func TestIngestionKeySearchUsesGatewayPagesAndDiscardsSecrets(t *testing.T) {
	h, _ := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != "GET" || r.URL.Path != ingestionKeysPath+"/search" || q.Get("name") != "db + app" || q.Get("per_page") != "1" {
			http.NotFound(w, r)
			return
		}
		page := q.Get("page")
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"keys":[{"id":"%s","name":"db + app %s","value":"secret-canary","expires_at":"0001-01-01T00:00:00Z","key":"future-canary"}],"_pagination":{"page":%s,"per_page":1,"total":2,"pages":2}}}`, testKeyID, page, page)
	})
	s := newMCPTestServer()
	h.RegisterKeyHandlers(s)
	args := map[string]any{"searchText": "db + app", "limit": "1"}
	for page := 1; page <= 2; page++ {
		raw, err := json.Marshal(args)
		require.NoError(t, err)
		result := callRegisteredTool(t, s, "signoz_list_ingestion_keys", string(raw))
		wire, err := json.Marshal(result)
		require.NoError(t, err)
		require.NotContains(t, string(wire), "canary")
		fields := resultStructuredMap(t, result)
		record := fields["keys"].([]any)[0].(map[string]any)
		require.Equal(t, fmt.Sprintf("db + app %d", page), record["name"])
		require.Equal(t, "never", record["expiresAt"])
		pagination := fields["pagination"].(map[string]any)
		require.Equal(t, page == 1, pagination["hasMore"])
		args["cursor"] = pagination["nextCursor"]
	}
}

func TestIngestionKeySearchDistinguishesNoMatchesFromMissingResults(t *testing.T) {
	for _, tc := range []struct {
		name  string
		total int
	}{
		{"no matches", 0},
		{"missing results", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newAIToolsHandler(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, `{"status":"success","data":{"keys":null,"_pagination":{"page":1,"per_page":10,"total":%d}}}`, tc.total)
			})
			s := newMCPTestServer()
			h.RegisterKeyHandlers(s)
			result := callRegisteredTool(t, s, "signoz_list_ingestion_keys", `{"searchText":"new-exporter","limit":10}`)
			if tc.total == 0 {
				require.Equal(t, []any{}, resultStructuredMap(t, result)["keys"])
			} else {
				require.Equal(t, CodeUpstreamError, resultCode(t, result))
			}
		})
	}
}

func TestKeyCreationRequiresConsentAndAnOperatorDestination(t *testing.T) {
	h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unexpected upstream call", http.StatusBadRequest)
	})
	s := newMCPTestServer()
	h.RegisterKeyHandlers(s)
	const input = `{"name":"checkout","expiresAt":"never"`
	unapproved := callRegisteredTool(t, s, "signoz_create_ingestion_key", input+`,"approveHandoff":false}`)
	require.Equal(t, CodeValidationFailed, resultCode(t, unapproved))
	unconfigured := callRegisteredTool(t, s, "signoz_create_ingestion_key", input+`,"approveHandoff":"true"}`)
	require.Equal(t, CodeUnsupported, resultCode(t, unconfigured))
	overridden := callRegisteredTool(t, s, "signoz_create_ingestion_key", input+`,"approveHandoff":true,"command":"/bin/cat"}`)
	require.Equal(t, CodeValidationFailed, resultCode(t, overridden))
	require.Empty(t, requests())
}

func TestKeyListsRejectExplicitZeroPageSizes(t *testing.T) {
	h, requests := newAIToolsHandler(t, http.NotFound)
	s := newMCPTestServer()
	h.RegisterKeyHandlers(s)
	for _, tool := range []string{"signoz_list_ingestion_keys", "signoz_list_service_accounts"} {
		for _, input := range []string{`{"limit":0}`, `{"limit":"0"}`} {
			result := callRegisteredTool(t, s, tool, input)
			require.Equal(t, CodeValidationFailed, resultCode(t, result))
			require.Contains(t, textContent(t, result), "limit")
		}
	}
	require.Empty(t, requests())
}

func TestKeyHandoffOnlyExposesThePublicID(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test store is a POSIX executable")
	}
	for _, tc := range []struct {
		kind, tool, path, body, secretField, failure string
	}{
		{"ingestion", "signoz_create_ingestion_key", ingestionKeysPath, `{"name":"checkout","expires_at":"2032-01-01T00:00:00Z"}`, "value", ""},
		{"serviceAccount", "signoz_create_service_account_key", testAccountKeysPath, `{"name":"checkout","expiresAt":1956528000}`, "key", ""},
		{"serviceAccount", "signoz_create_service_account_key", testAccountKeysPath, `{"name":"checkout","expiresAt":1956528000}`, "key", "receiver"},
		{"ingestion", "signoz_create_ingestion_key", ingestionKeysPath, `{"name":"checkout","expires_at":"2032-01-01T00:00:00Z"}`, "value", "truncated"},
		{"ingestion", "signoz_create_ingestion_key", ingestionKeysPath, `{"name":"checkout","expires_at":"2032-01-01T00:00:00Z"}`, "value", "web-page"},
		{"serviceAccount", "signoz_create_service_account_key", testAccountKeysPath, `{"name":"checkout","expiresAt":1956528000}`, "key", "no-status"},
	} {
		t.Run(tc.kind+"/"+tc.failure, func(t *testing.T) {
			const secret = "synthetic-secret-canary"
			var logs bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			var writes atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "GET /api/v1/service_accounts/me":
					_, _ = fmt.Fprintf(w, `{"status":"success","data":{"id":"%s","orgId":"%s"}}`, testAccountID, testOrgID)
				case "POST " + tc.path:
					writes.Add(1)
					var payload json.RawMessage
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Error(err)
					}
					assert.JSONEq(t, tc.body, string(payload))
					switch tc.failure {
					case "web-page":
						w.Header().Set("Content-Type", "text/html")
						_, _ = fmt.Fprint(w, "<html>"+secret+"</html>")
						return
					case "truncated":
						w.Header().Set("Content-Length", "512")
					case "no-status":
						panic(http.ErrAbortHandler)
					}
					w.WriteHeader(http.StatusCreated)
					_, _ = fmt.Fprintf(w, `{"status":"success","data":{"id":"%s","%s":"%s"}}`, testKeyID, tc.secretField, secret)
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(srv.Close)
			helper := filepath.Join(t.TempDir(), "secret-store")
			script := `#!/bin/sh
test "$#" = 0 && test -z "$SIGNOZ_API_KEY" || exit 1
input=$(/bin/cat)
echo "$input" >&2
echo "$input"
`
			for _, part := range []string{testOrgID, testAccountID, testKeyID, tc.kind, secret} {
				script += fmt.Sprintf(`case "$input" in *'%s'*) ;; *) exit 1;; esac
`, part)
			}
			if tc.failure == "receiver" {
				script += "exit 1\n"
			}
			require.NoError(t, os.WriteFile(helper, []byte(script), 0700))
			t.Setenv("SIGNOZ_API_KEY", "must-not-reach-helper")
			h := &Handler{logger: logger, config: &config.Config{KeyHandoffCommand: helper, URL: "https://other.invalid"}, clientOverride: client.NewClient(logger, srv.URL, "test-only", "SIGNOZ-API-KEY", nil)}
			s := newMCPTestServer()
			h.RegisterKeyHandlers(s)
			args := `{"name":"checkout","expiresAt":"2032-01-01T00:00:00Z","approveHandoff":"true"`
			if tc.kind == "serviceAccount" {
				args += `,"serviceAccountId":"` + testAccountID + `"`
			}
			args += "}"
			other := callRegisteredTool(t, s, tc.tool, args)
			require.Equal(t, CodeUnsupported, resultCode(t, other))
			require.Zero(t, writes.Load())
			h.config.URL = srv.URL
			result := callRegisteredTool(t, s, tc.tool, args)
			require.Equal(t, int32(1), writes.Load())
			wire, err := json.Marshal(result)
			require.NoError(t, err)
			require.NotContains(t, string(wire), secret)
			require.NotContains(t, logs.String(), secret)
			fields := resultStructuredMap(t, result)
			if tc.failure == "web-page" {
				require.Equal(t, CodeUnsupported, resultCode(t, result))
				require.NotContains(t, fields, "handoff")
				require.NotContains(t, fields, "mutationCommitted")
				return
			}
			if tc.failure == "" || tc.failure == "receiver" {
				require.Equal(t, testKeyID, fields["id"])
			}
			if tc.failure == "" {
				require.Equal(t, "confirmed", fields["handoff"])
				return
			}
			require.Equal(t, CodeUpstreamError, resultCode(t, result))
			require.Equal(t, "unconfirmed", fields["handoff"])
			require.Contains(t, textContent(t, result), "Do not create another key")
			if tc.failure == "no-status" {
				require.NotContains(t, fields, "mutationCommitted")
			} else {
				require.Equal(t, true, fields["mutationCommitted"])
			}
		})
	}
}

func TestIngestionKeyUpdatePreservesTagsAndVerifiesSavedMetadata(t *testing.T) {
	var saved atomic.Bool
	h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + ingestionKeysPath + "/" + testKeyID:
			name := "old-name"
			if saved.Load() {
				name = "updated"
			}
			_, _ = fmt.Fprintf(w, `{"status":"success","data":{"id":"%s","name":"%s","value":"secret-canary","tags":["z","a"],"expires_at":"2032-01-01T00:00:00Z"}}`, testKeyID, name)
		case "PATCH " + ingestionKeysPath + "/" + testKeyID:
			saved.Store(true)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
	s := newMCPTestServer()
	h.RegisterKeyHandlers(s)
	result := callRegisteredTool(t, s, "signoz_update_ingestion_key", `{"id":"`+testKeyID+`","name":"updated","expiresAt":"2032-01-01T00:00:00Z"}`)
	require.Equal(t, "updated", resultStructuredMap(t, result)["name"])
	wire, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(wire), "secret-canary")
	for _, r := range requests() {
		if r.Method == "PATCH" {
			require.JSONEq(t, `{"name":"updated","expires_at":"2032-01-01T00:00:00Z","tags":["z","a"]}`, r.Body)
		}
	}
}

func TestKeyLookupDenialDoesNotEchoCredentials(t *testing.T) {
	h, _ := newAIToolsHandler(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{"status":"error","error":{"code":"forbidden","type":"forbidden","message":"denied for secret-canary"}}`)
	})
	s := newMCPTestServer()
	h.RegisterKeyHandlers(s)
	result := callRegisteredTool(t, s, "signoz_get_ingestion_key", `{"id":"`+testKeyID+`"}`)
	require.Equal(t, CodePermissionDenied, resultCode(t, result))
	wire, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(wire), "secret-canary")
}

func TestIngestionKeyDeletionChecksForAbsenceWithoutRecommendingAnotherDelete(t *testing.T) {
	const path = ingestionKeysPath + "/" + testKeyID
	for _, status := range []int{http.StatusNotFound, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var deleted atomic.Bool
			h, _ := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "DELETE " + path:
					deleted.Store(true)
					w.WriteHeader(http.StatusNoContent)
				case "GET " + path:
					if deleted.Load() {
						w.WriteHeader(status)
						_, _ = fmt.Fprint(w, `{"status":"error","error":{"message":"secret-canary"}}`)
						return
					}
					fallthrough
				default:
					http.Error(w, "unexpected request", http.StatusBadRequest)
				}
			})
			s := newMCPTestServer()
			h.RegisterKeyHandlers(s)
			result := callRegisteredTool(t, s, "signoz_delete_ingestion_key", `{"id":"`+testKeyID+`"}`)
			if status == http.StatusNotFound {
				require.JSONEq(t, `{"id":"`+testKeyID+`","deleted":true}`, textContent(t, result))
				return
			}
			fields := resultStructuredMap(t, result)
			require.Equal(t, CodePermissionDenied, fields["code"])
			require.Equal(t, true, fields["mutationCommitted"])
			require.NotContains(t, fields["message"], "retry only this operation")
			require.NotContains(t, fields["message"], "secret-canary")
		})
	}
}
