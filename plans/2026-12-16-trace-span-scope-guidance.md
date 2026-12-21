# Plan: Compare trace roots and service entries with filters

Status: Done
Issue: https://github.com/SigNoz/nerve-pod/issues/685
PR: https://github.com/SigNoz/signoz-mcp-server/pull/520

## Context

Seven trace aggregations grouped by `isRoot` or `isEntryPoint` in the issue sample. All seven returned HTTP 500. SigNoz lists both fields in discovery and evaluates them as predicates.

## Approach

Show the two filtered queries where agents choose grouping fields. Keep the same service, time range and aggregation so the counts are comparable. Explain when to use all non-root spans.

## Files to Modify

- `internal/handler/tools/query_param_descriptions.go`, `charts.go` and `pkg/types/querybuilder.go` for the three query inputs.
- `pkg/querybuilder/traces_guide.go`, `README.md` and the affected wire catalog entries for the guidance and examples.
- `tests/e2e/tests/test_trace_fields.py` for the caller and callee counts.

## Key Decisions

### 2026-12-16 — Keep query validation in SigNoz

Teach the current filter syntax in MCP. A local rejection would keep blocking queries if SigNoz adds grouping support. A root span starts a trace. A non-root service entry continues a trace. Internal spans can match neither, so the guide explains how to get the remaining count by subtraction.

## Reference Links

- [SigNoz/nerve-pod#685](https://github.com/SigNoz/nerve-pod/issues/685)
- [Span scope predicates](https://github.com/SigNoz/signoz/blob/1b5c61378dacf29cac60e7a51d7733e0cc609f30/pkg/telemetryschema/tracestelemetryschema/span_scope.go#L18-L52)

## Verification

- `make ci` and `make check-repo-docs READY=1` passed. The suite included the protocol checks and all 21 headless browser tests. Rechecked lint, the wire catalog and the trace handler tests after refining the wording.
- The registered trace aggregation, Query Builder and chart tools expose the new guidance. The wire catalog diff covers those three descriptions and the trace guide's size and content digest.
- Both trace filter tests passed through the MCP HTTP server against SigNoz v0.154.0. Three calls gave the caller three roots and zero non-root entries, and the callee zero roots and three non-root entries. The combined filter counted three requests at each service.
- Skipped EVL-1 because this session has no isolated model evaluation harness. The tests check the suggested queries and their results. They do not measure how often an agent chooses them.

## Outcome

The guidance leaves the query payload, validation and defaults unchanged. [SigNoz/signoz#13959](https://github.com/SigNoz/signoz/pull/13959) covers the separate conditional aggregation failure.
