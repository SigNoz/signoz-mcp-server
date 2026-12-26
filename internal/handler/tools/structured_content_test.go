package tools

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
)

func TestStructuredResult_CarriesSameJSONInBothRepresentations(t *testing.T) {
	payload := []byte(`{"pagination":{"total":2},"data":[{"id":"a"},{"id":"b"}]}`)
	res := structuredResult(payload)

	if res.IsError {
		t.Fatalf("structuredResult should not be an error result")
	}
	if res.StructuredContent == nil {
		t.Fatalf("structuredResult must populate StructuredContent")
	}
	// Older clients read the original JSON from block 0.
	if got := textContent(t, res); got != string(payload) {
		t.Fatalf("text block = %q, want %q", got, string(payload))
	}
	if !sameJSONValue(t, payload, res.StructuredContent) {
		gotBytes, _ := json.Marshal(res.StructuredContent)
		t.Fatalf("structured content does not match payload\npayload=%s\nstructured=%s", payload, gotBytes)
	}
}

// Decoding both sides with json.Number ignores key order without masking
// precision loss when two large integers round to the same float64.
func sameJSONValue(t *testing.T, wantJSON []byte, structured any) bool {
	t.Helper()
	decodeNum := func(b []byte) any {
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return v
	}
	gotBytes, err := json.Marshal(structured)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	return reflect.DeepEqual(decodeNum(wantJSON), decodeNum(gotBytes))
}

func TestStructuredResult_PreservesLargeIntegersAtEveryDepth(t *testing.T) {
	// 2^53 + 1 is the first positive integer that float64 rounds.
	const bigInt = "9007199254740993"
	payload := []byte(`{"timestampNano":` + bigInt + `,"rows":[{"ts":` + bigInt + `}],"meta":{"count":` + bigInt + `}}`)
	res := structuredResult(payload)

	if res.StructuredContent == nil {
		t.Fatalf("structuredResult must populate StructuredContent")
	}
	if got := textContent(t, res); got != string(payload) {
		t.Fatalf("text block = %q, want %q", got, string(payload))
	}
	gotBytes, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	got := string(gotBytes)
	if n := strings.Count(got, bigInt); n != 3 {
		t.Fatalf("large ints not preserved: found %d of literal %s in %s", n, bigInt, got)
	}
	if strings.Contains(got, "9007199254740992") || strings.Contains(got, "e+") || strings.Contains(got, "E+") {
		t.Fatalf("StructuredContent rounded/exponential-formatted a big integer: %s", got)
	}
}

func TestStructuredResult_FailsOpenOnInvalidJSON(t *testing.T) {
	res := structuredResult([]byte(`not json`))
	if res.IsError {
		t.Fatalf("structuredResult should fail open, not error")
	}
	if res.StructuredContent != nil {
		t.Fatalf("invalid JSON should not populate StructuredContent, got %#v", res.StructuredContent)
	}
	if got := textContent(t, res); got != "not json" {
		t.Fatalf("text block = %q, want raw payload", got)
	}
}

// Decoding just the first value would make StructuredContent disagree with the text block.
func TestStructuredResult_FailsOpenOnTrailingData(t *testing.T) {
	cases := []struct {
		name    string
		payload string
	}{
		{"trailing junk", `{"id":"a"} garbage`},
		{"two values", `{"id":"a"}{"id":"b"}`},
		{"value then array", `{"id":"a"} [1,2,3]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := structuredResult([]byte(tc.payload))
			if res.IsError {
				t.Fatalf("should fail open, not error")
			}
			if res.StructuredContent != nil {
				t.Fatalf("trailing data must NOT populate StructuredContent, got %#v", res.StructuredContent)
			}
			if got := textContent(t, res); got != tc.payload {
				t.Fatalf("text block = %q, want raw payload %q", got, tc.payload)
			}
		})
	}

	res := structuredResult([]byte("{\"id\":\"a\"}\n  \t"))
	if res.StructuredContent == nil {
		t.Fatalf("single value with trailing whitespace must keep StructuredContent")
	}
}

// Adding a notice re-encodes block 0, which can round numbers or HTML-escape "<".
func TestNoticeOnAStructuredResultKeepsExactNumbersAndText(t *testing.T) {
	const bigInt = "9007199254740993" // 2^53 + 1, which float64 rounds to ...992
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"id":"rule-1","alert":"cpu < 90%","version":` + bigInt + `}}`))
	}))
	t.Cleanup(upstream.Close)
	h := newTestHandler(signozclient.NewClient(logpkg.New("error"), upstream.URL, "k", "SIGNOZ-API-KEY", nil))
	server := newMCPTestServer()
	h.RegisterAllToolHandlers(server)

	result := callRegisteredTool(t, server, "signoz_get_alert", `{"id":"rule-1","stray":"x"}`)

	if result.IsError {
		t.Fatalf("unexpected error result: %s", allTextBlocks(result))
	}
	if notes := structuredNotes(t, result); len(notes) != 1 || !strings.Contains(notes[0], `"stray"`) {
		t.Fatalf("StructuredContent notes = %q, want the notice naming \"stray\"", notes)
	}
	block0 := textContent(t, result)
	if !strings.Contains(block0, `"version":`+bigInt) {
		t.Fatalf("block 0 must keep the exact integer %s: %s", bigInt, block0)
	}
	if !strings.Contains(block0, `"cpu < 90%"`) {
		t.Fatalf("block 0 must keep \"<\" unescaped: %s", block0)
	}
}

// Raw Query Builder payloads vary too much for a stable output schema.
func TestRawPassthroughResults_CarryNoStructuredContent(t *testing.T) {
	payload := []byte(`{"status":"success","data":[]}`)
	results := map[string]*mcp.CallToolResult{
		"search_logs and search_traces":       rawSearchResult(testCtx(), nil, "signoz_search_logs", payload, 100, 0, false, ""),
		"aggregate_logs and aggregate_traces": aggregateResult(testCtx(), nil, "signoz_aggregate_logs", payload, false),
	}
	for tools, result := range results {
		if result.StructuredContent != nil {
			t.Errorf("%s result carries structuredContent %#v; raw passthrough payloads stay text-only", tools, result.StructuredContent)
		}
	}
}
