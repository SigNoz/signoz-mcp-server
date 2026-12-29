package client

import "testing"

func TestQueryLabelsDescribeInputsWithoutCopyingCallerValues(t *testing.T) {
	for _, tc := range []struct {
		body, language, signal, bucket string
	}{
		{`{"start":1,"end":3600000,"compositeQuery":{"queries":[{"type":"builder_query","spec":{"signal":"logs","disabled":true}},{"type":"builder_formula"}]}}`, "builder_query", "logs", "lt_1h"},
		{`{"start":1,"end":3600001,"compositeQuery":{"queries":[{"type":"promql"}]}}`, "promql", "metrics", "1h_to_1d"},
		{`{"start":1,"end":86400001,"compositeQuery":{"queries":[{"type":"clickhouse_sql","spec":{"query":"SELECT 1"}}]}}`, "clickhouse_sql", "unknown", "1d_to_7d"},
		{`{"start":1,"end":604800001,"compositeQuery":{"queries":[{"type":"builder_ai_query","spec":{"signal":"traces"}}]}}`, "builder_ai_query", "traces", "7d_to_30d"},
		{`{"start":1,"end":2592000001,"compositeQuery":{"queries":[{"type":"builder_query","spec":{"signal":"logs"}},{"type":"builder_query","spec":{"signal":"traces"}}]}}`, "builder_query", "mixed", "gte_30d"},
		{`{"compositeQuery":{"queries":[{"type":"promql"},{"type":"builder_query","spec":{"signal":"metrics"}}]}}`, "mixed", "metrics", "unknown"},
		{`{"start":2,"end":1,"compositeQuery":{"queries":[{"type":"builder_query","spec":{"signal":"user-defined"}}]}}`, "builder_query", "unknown", "unknown"},
		{`{"compositeQuery":{"queries":[{"type":"user-defined","spec":{"signal":"logs"}}]}}`, "unknown", "unknown", "unknown"},
	} {
		language, signal, bucket := queryShape([]byte(tc.body))
		if language != tc.language || signal != tc.signal || bucket != tc.bucket {
			t.Errorf("%s: got %s/%s/%s, want %s/%s/%s", tc.body, language, signal, bucket, tc.language, tc.signal, tc.bucket)
		}
	}
}
