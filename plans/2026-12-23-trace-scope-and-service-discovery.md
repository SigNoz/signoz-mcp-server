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
   not columns. Tool descriptions warned against putting them in `groupBy`, but
   the handlers still forwarded them upstream where SigNoz returned HTTP 500.
3. `signoz_list_services` described its trace-only coverage against logs without
   mentioning metrics-only services, and returned an empty list with no note
   pointing to `signoz_list_metrics`.

## Approach

- Keep `EntrySpanFilter` (`isEntryPoint = true OR isRoot = true`) intact for
  general service entry counts matching `signoz_list_services`, and clarify in
  `signoz://traces/query-builder-guide`, `signoz_aggregate_traces`, and
  `signoz_execute_builder_query` to add `kind_string = 'Server'` for incoming
  server or HTTP requests.
- Validate trace `groupBy` and `selectFields` before calling SigNoz in
  `signoz_aggregate_traces`, `signoz_search_traces`, and
  `signoz_execute_builder_query` (covering both `builder_query` and
  `builder_ai_query`), returning `VALIDATION_FAILED` with concrete recovery
  instructions while keeping explicit `attribute` and `resource` contexts allowed.
- Update `signoz_list_services` description, metadata, README, and empty-page-1
  result note (through `listResult`/`appendNotes`) to direct callers to
  `signoz_list_metrics` and log `service.name` values before concluding a service
  or workspace has no traffic.
- Update only the affected entries in `internal/mcp-server/testdata/wire-catalog/`
  and pair with a companion PR in `SigNoz/agent-skills`.

## Files to Modify

- `internal/handler/tools/traces_helper.go` — reject `isRoot`/`isEntryPoint` in trace `groupBy` and `selectFields`
- `internal/handler/tools/query_builder.go` — reject `isRoot`/`isEntryPoint` in builder trace `groupBy`/`selectFields` and clarify incoming server filter in tool description
- `internal/handler/tools/traces.go` — clarify incoming server filter in `signoz_aggregate_traces` description
- `pkg/querybuilder/traces_guide.go` — distinguish all entry spans from incoming `Server` requests and document `groupBy`/`selectFields` rejection
- `internal/handler/tools/services.go` — mention metrics-only services in `signoz_list_services` description and add empty-result note
- `manifest.json`, `README.md`, `internal/mcp-server/testdata/wire-catalog/` — sync contract metadata and changed wire-catalog entries
- `internal/handler/tools/traces_helper_test.go`, `query_builder_test.go`, `services_test.go` — handler-level unit tests

## Key Decisions

### 2026-12-23 — Reject span-context scope selectors only, keep attribute/resource contexts allowed

- Decision: Reject `isRoot` and `isEntryPoint` (case-insensitive) when `fieldContext` is empty, `span`, or `spanfield` (including `span.`/`spanfield.` name prefixes), while allowing explicit `attribute` or `resource` contexts.
- Rationale: SigNoz only maps span-context `isRoot`/`isEntryPoint` to filter-only search-scope selectors; a workspace could legitimately carry a custom attribute with the same name.
- Alternatives rejected: Unconditionally blocking the substring across all contexts would falsely reject custom span or resource attributes.

### 2026-12-23 — Clarify `kind_string = 'Server'` alongside `EntrySpanFilter` rather than replacing it

- Decision: Keep `EntrySpanFilter = "isEntryPoint = true OR isRoot = true"` for all service entry spans and instruct adding `kind_string = 'Server'` for incoming server or HTTP requests.
- Rationale: `signoz_list_services` counts all entry spans (including consumer/worker roots), and replacing `EntrySpanFilter` would break consumer services and existing measurement notes.

## Reference Links

- Tracking issue: https://github.com/SigNoz/nerve-pod/issues/835
- Companion skills PR: https://github.com/SigNoz/agent-skills/pull/143
- Docs: `docs/mcp-best-practices.md`, `docs/client-visible-writing-style.md`

## Verification

- `make fmt goimports`, `make check-fmt`, `make lint` (0 issues), `make check-deps`, `make check-build`, `make test-race` (all packages pass), `make check-guardrails` (19 guarded tests pass, including wire-catalog goldens and client-visible style), `make check-protocol`, `make check-conformance`, `make check-apps`, `make check-e2e-style`, `make check-e2e-update`, and `make check-repo-docs READY=1` passed.
- `make check-apps-browser` was not run locally because Chrome is not installed on this machine; MCP Apps source and assets were untouched, and GitHub Actions runs browser checks on PR.
- Skipped EVL-1 dual-build model harness run (no isolated EVL-1 runner in this session); handler tests verify all new rejection and empty-result note behaviors with zero upstream calls on rejected inputs, and Benchmark v1 live evidence in SigNoz/nerve-pod#835 motivates the changes.

## Outcome

Fixes all three items from SigNoz/nerve-pod#835 in `signoz-mcp-server`, paired with the companion `SigNoz/agent-skills` PR.
