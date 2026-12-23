# Plan: trace-scope-and-service-discovery

Status: Done
Issue: https://github.com/SigNoz/nerve-pod/issues/835
PR: https://github.com/SigNoz/signoz-mcp-server/pull/556

## Context

Benchmark v1 live runs surfaced three recurring query-correctness bugs across
`signoz-mcp-server` and `agent-skills` (SigNoz/nerve-pod#835):

1. `isEntryPoint = true OR isRoot = true` was prescribed unconditionally for
   service request queries, without noting that `isRoot = true` (`parent_span_id = ''`)
   also matches non-server roots (`Internal`, `Consumer`, `Client`). That skewed
   incoming server endpoint failure rates and fabricated an endpoint ranking when
   zero incoming `Server` spans existed.
2. `isRoot` and `isEntryPoint` are filter-only search-scope selectors in SigNoz,
   not columns. SigNoz/signoz#13986 (v0.157.0) rejects them in `groupBy` with
   HTTP 400 (`` `<field>` can be filtered but not selected or grouped ``), and
   raw/trace `selectFields` validation already returned HTTP 400
   (`isRoot and isEntryPoint fields are not supported in selectFields`),
   replacing the HTTP 500 seen on older SigNoz builds, but MCP did not mention
   the `selectFields` restriction or attach recovery guidance to SigNoz's 400s.
3. `signoz_list_services` described its trace-only coverage against logs without
   mentioning metrics-only services, pointed only to unwindowed `signoz_get_field_values`,
   and returned an empty list with no note guiding callers to windowed metrics and logs checks.

## Approach

- Keep `EntrySpanFilter` (`isEntryPoint = true OR isRoot = true`) intact for
  general service entry counts matching `signoz_list_services`, and clarify in
  `signoz://traces/query-builder-guide`, `signoz_aggregate_traces`, and
  `signoz_execute_builder_query` to add `kind_string = 'Server'` for incoming
  server or HTTP requests.
- Keep query validation in SigNoz (per `docs/testing.md` and
  `plans/2026-12-16-trace-span-scope-guidance.md`), document keeping `isRoot`
  and `isEntryPoint` out of `selectFields` alongside `groupBy`, and append
  recovery guidance in `upstreamQueryError` when SigNoz returns a recognized
  HTTP 400 matching either `` `(isRoot|isEntryPoint)` can be filtered but not selected or grouped ``
  or `isRoot and isEntryPoint fields are not supported in selectFields`.
- Update `signoz_list_services` description, metadata, README, and empty-window
  result note (for any `total == 0` response through `listResult`/`appendNotes`)
  to direct callers to windowed `signoz_list_metrics` + `signoz_query_metrics`
  (grouped by `service.name`) and `signoz_aggregate_logs` before concluding a
  service or workspace has no traffic.
- Extend `tests/e2e/tests/test_trace_fields.py` to pin both the
  `kind_string = 'Server'` exclusion of an `Internal` root and SigNoz's 400 +
  MCP recovery guidance on `groupBy: "isRoot"` and `selectFields: ["isEntryPoint"]`.
- Update only the affected entries in `internal/mcp-server/testdata/wire-catalog/`
  and pair with a companion PR in `SigNoz/agent-skills`.

## Files to Modify

- `internal/handler/tools/errs.go` — append trace-scope recovery guidance in `upstreamQueryError` for SigNoz's filter-only 400 on `isRoot`/`isEntryPoint`
- `internal/handler/tools/query_builder.go` — clarify incoming server filter in `signoz_execute_builder_query` description
- `internal/handler/tools/query_param_descriptions.go` — document keeping `isRoot`/`isEntryPoint` out of `selectFields`
- `pkg/types/querybuilder.go` — document keeping `isRoot`/`isEntryPoint` out of `spec.selectFields` alongside `spec.groupBy`
- `internal/handler/tools/traces.go` — clarify incoming server filter in `signoz_aggregate_traces` description
- `pkg/querybuilder/traces_guide.go` — distinguish all entry spans from incoming `Server` requests and document `groupBy`/`selectFields` rejection
- `internal/handler/tools/services.go` — clarify trace entry/root scope, document windowed metrics/logs checks, and emit empty-window note when `total == 0`
- `manifest.json`, `README.md`, `internal/mcp-server/testdata/wire-catalog/` — sync contract metadata and changed wire-catalog entries
- `internal/handler/tools/upstream_query_error_test.go`, `services_test.go` — unit tests for recovery guidance and empty-services note
- `tests/fixtures/telemetry.py`, `tests/e2e/tests/test_trace_fields.py` — e2e coverage for `Internal` root exclusion and SigNoz filter-only 400 + guidance

## Key Decisions

### 2026-12-23 — Keep validation in SigNoz and enrich `upstreamQueryError`

- Decision: Do not add a local preflight validator for `isRoot`/`isEntryPoint`; let SigNoz validate `groupBy` and `selectFields` per request type, envelope type, and normalized field key, and attach recovery guidance in `upstreamQueryError` when SigNoz returns a recognized 400 with either `` `(isRoot|isEntryPoint)` can be filtered but not selected or grouped `` or `isRoot and isEntryPoint fields are not supported in selectFields`.
- Rationale: `SigNoz/signoz#13986` (shipped in v0.157.0, the pinned e2e release) rejects both fields in `groupBy` with HTTP 400 before querying ClickHouse, and raw/trace `selectFields` validation already returns HTTP 400. Keeping validation in SigNoz honors `docs/testing.md` ("SigNoz is the only validator") and `plans/2026-12-16-trace-span-scope-guidance.md`, avoids rejecting valid saved dashboard panels with leftover `selectFields` on scalar/time-series requests, and handles normalized field names across `builder_query`, `builder_ai_query`, and `builder_trace_operator` `groupBy` without duplicating upstream normalization (note: SigNoz logs a warning and drops unsupported `builder_trace_operator` `selectFields` instead of returning an error).
- Alternatives rejected: Local preflight validation in `traces_helper.go` and `query_builder.go`, which risked contract drift across typed suffixes, query envelope types, and `requestType` rules.

### 2026-12-23 — Clarify `kind_string = 'Server'` alongside `EntrySpanFilter` rather than replacing it

- Decision: Keep `EntrySpanFilter = "isEntryPoint = true OR isRoot = true"` for all service entry spans and instruct adding `kind_string = 'Server'` for incoming server or HTTP requests.
- Rationale: `signoz_list_services` counts all entry spans (including consumer/worker roots), and replacing `EntrySpanFilter` would break consumer services and existing measurement notes.

## Reference Links

- Tracking issue: https://github.com/SigNoz/nerve-pod/issues/835
- Upstream SigNoz fix: https://github.com/SigNoz/signoz/pull/13986
- Prior decision: `plans/2026-12-16-trace-span-scope-guidance.md`
- Companion skills PR: https://github.com/SigNoz/agent-skills/pull/143
- Docs: `docs/testing.md`, `docs/mcp-best-practices.md`, `docs/client-visible-writing-style.md`

## Verification

- `make fmt goimports`, `make check-fmt`, `make lint` (0 issues), `make check-deps`, `make check-build`, `make test-race` (all packages pass), `make check-guardrails` (19 guarded tests pass, including wire-catalog goldens and client-visible style), `make check-protocol`, `make check-conformance`, `make check-apps`, `make check-e2e-style`, `make check-e2e-update`, and `make check-repo-docs READY=1` passed.
- `make check-apps-browser` was not run locally because Chrome is not installed on this machine; MCP Apps source and assets were untouched, and GitHub Actions runs browser checks (`checks/apps`) and the live e2e suite (`e2e/e2e` against SigNoz v0.157.0) on PR.
- Skipped EVL-1 dual-build model harness run (no isolated EVL-1 runner in this session); unit tests cover `upstreamQueryError` recovery guidance and `signoz_list_services` empty-window notes, e2e tests cover the `kind_string = 'Server'` exclusion of `Internal` roots and SigNoz's filter-only 400 + recovery guidance, and Benchmark v1 live evidence in SigNoz/nerve-pod#835 motivates the changes.

## Outcome

Fixes all three items from SigNoz/nerve-pod#835 in `signoz-mcp-server`, keeping SigNoz as the single query validator and pairing with the companion `SigNoz/agent-skills` PR.
