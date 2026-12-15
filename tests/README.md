# SigNoz MCP Server — E2E Tests

End-to-end tests that run the MCP server (built from the working tree) against a
real, ephemeral SigNoz instance provisioned by [foundry](https://github.com/SigNoz/foundry)
(Docker Compose), and drive it over the MCP HTTP transport.

## Requirements

- Docker (builds `Dockerfile.e2e` and runs the server container)
- `foundryctl` on `PATH` (or pass `--foundry-binary-path`)
- Python ≥ 3.11 and [uv](https://docs.astral.sh/uv/)
- Go (builds a native MCP server for localhost browser-link tests)

## Running

```sh
# Full run: cast SigNoz, build the server, run the suites, tear everything down.
make test-e2e

# Keep the SigNoz environment for the next run.
make setup-e2e-env

# Fast reruns against the kept environment.
make test-e2e-reuse

# Tear down the kept environment.
make cleanup-test-e2e
```

Equivalent direct invocation:

```sh
cd tests
uv sync
uv run pytest --basetemp=./tmp/ e2e/tests
```

Narrow to a file or a single test the usual way:

```sh
uv run pytest --basetemp=./tmp/ e2e/tests/test_logs.py::test_seeded_logs_are_searchable
```

## How it works

- `casting.yaml` describes the SigNoz installation foundry renders (Docker
  Compose, sqlite metastore, a throwaway root admin, stats reporting disabled).
- The session-scoped `signoz` fixture casts the stack, logs in as root,
  optionally applies a license (`--license-key`), and mints a service-account
  API key. Session teardown runs `docker compose down -v`.
- The session-scoped `mcp_server` fixture builds `Dockerfile.e2e` from the
  working tree and runs the server as a container with `TRANSPORT_MODE=http`,
  reaching the cast SigNoz through `host.docker.internal`. Its MCP port is
  published to a docker-assigned free host port (docker-py's
  `client.api.port`, the same mechanism testcontainers' `get_exposed_port`
  wraps in the signoz repo tests), then waits for `/readyz`.
- Browser-link tests run a native MCP server against the same cast SigNoz so
  literal `localhost` reaches the backend on both Linux and macOS. They temporarily
  restart only the dedicated foundry SigNoz service with
  `SIGNOZ_GLOBAL_EXTERNAL__URL` (`global.external_url`), verify the real
  `GET /api/v1/global/config` response, and restore the original setting afterward.
  MCP HTTP calls check external paths, localhost browser links, and per-request
  backend aliases; an unconfigured instance checks backend URL fallback.
  The path case includes the prefix in `SIGNOZ_URL`, because SigNoz mounts its API
  there too. Per-request alias checks use the origin cases.
  The pinned backend returns `data.external_url: "//<unset>"` when unconfigured.
- Tests talk to the server through the official Python MCP SDK
  (`fixtures/mcpclient.py` wraps it in a sync facade over a background event
  loop) and to SigNoz directly (`SigNoz.api`) for setup and verification.
  Telemetry is seeded over OTLP/HTTP (`fixtures/telemetry.py`).
- Every resource a test creates uses a unique `mcp-e2e-<slug>` name and is
  deleted before the test returns.

All fixtures live in `fixtures/` and are registered via the root `conftest.py`
`pytest_plugins`. Configuration flows through pytest CLI flags, not environment
variables: `--reuse`, `--teardown`, `--foundry-binary-path`, `--license-key`.

## Suites

- `test_query_response_paths.py` — upstream response JSON-path drift checks
  (list_metrics and top_metrics paths, completeness notes, execute_builder_query).
- `test_param_coercion.py` — ns and ms windows both find a seeded service on the
  nanosecond services API.
- `test_output_envelopes.py` — structuredContent on list and get tools,
  JSON-first query_metrics.
- `test_enums_and_grammar.py` — field-key signals, the advertised aggregation set
  and both request types vs the backend, the top-operations tag filter.
- `test_notification_channels.py` — canonical notification v2 lifecycle for every
  provider with `test: false`, config round-trip, config-free listing, an opt-in
  webhook test sink, and confirmed deletion. The sink runs on the foundry-generated
  Docker network and exposes captured requests only on host loopback; no external
  destination is contacted.
- `test_saved_views.py` — view CRUD round-trip cloned from a seeded source view.
- `test_trace_fields.py` — core trace fields, deep links, shortcut filters,
  group-by, selectFields, entry spans against every span, and span metrics
  against `signoz_list_services`, with the notes that say which was counted.
- `test_metric_aggregations.py` — counter and histogram aggregations, the
  window percentile against per-step percentiles (bucket counts and PromQL),
  step alignment, and the counter reducers, with their notes.
- `test_result_shaping.py` — several aggregations, having, functions, limits,
  formulas, and the note on a formula input with its own limit.
- `test_ai_traces.py` — seeded agent traces searched and aggregated with
  `queryType` and `requestType`: span rows for both query types, per-trace
  filters and order keys, AI trace rows with their per-trace columns, plain
  trace rows, per-trace aggregates that agree with the trace rows, and a
  `builder_ai_query` run through `signoz_execute_builder_query`, an alert, and a
  dashboard panel.
- `test_org_overview.py` — org overview conservation vs `GET /api/v1/stats`.
- `test_service_map.py` — seeded caller-to-callee calls read from both ends of the
  dependency graph, with a bounded call count, percentage error rate, and nanosecond
  latency, plus the note for a service no edge touches.
- `test_ai_pricing_and_mappings.py` — AI pricing envelopes for both views, a seeded
  model listed as unpriced, the shipped `gen_ai.llm` mapping group with its mappers, and an
  OpenInference span run through the saved mappings.
- `test_upstream_errors.py` — coded NOT_FOUND and UNAUTHORIZED upstream errors
  with the uniform prefix.
- `test_applied_step.py` — the step SigNoz applies when it raises a `stepInterval`,
  and every number the aggregate step note and the metrics guide state: the logs
  and traces minimum over 7 days, the windows that allow 60 s and 5 s buckets, the
  5 s floor, a metric step raised over 7 days, and the Cost Meter step.
- `test_render_chart.py` — every field of the time-series and scalar results that the
  MCP Apps chart view reads (request type, step per query, aggregation index, series
  labels, point timestamp, value, and partial flag; scalar columns, rows, and the
  queried-window note), the empty shapes, and the rejection of a request for rows.
- `test_render_panel.py` — a saved panel run by `signoz_render_panel`: the dashboard's
  variables reach SigNoz and change the rows (a saved default, every value, and a
  caller's value), a variable nothing resolves is rejected, each panel kind sends the
  request type SigNoz answers in the shape the view reads, and the result carries the
  saved display options, line options included. A logs list panel asks for the UI's first
  page of 25 in an order that ends in id, its rows hold the panel's columns with the
  record's id, and the result says more rows may exist; the continuation the note names,
  with the panel's columns as its `selectFields`, returns the next rows with only those
  columns; a traces list panel keeps its saved limit.
- `test_render_trace.py` — a seeded root span and its child through `signoz_render_trace`:
  the summary's counts and bounds, the span list in tree order (level, subtreeSpanCount,
  parent), every field of a compact span the MCP Apps trace view reads (ids, start in
  milliseconds, duration, kind, error and status, service), the child centered by `spanId`
  with its parent above it and its own attributes and references, the counts around it,
  `NOT_FOUND` for an unknown trace, and `VALIDATION_FAILED` naming `spanId` for a span the
  trace does not have. A trace of 146 spans, too many for one result, whose only error is a
  deep leaf: its `highlights` name that leaf as the one error origin, with the compact fields
  the view draws, and rank the sibling groups by own time with `sameNameSiblings`.
- `test_logs.py` — seeded log search, explicit scoped/unscoped search grammar,
  quoted terms, body-only legacy search text, and upstream warning preservation.
- `test_audit_logs.py` — audit events through `source="audit"`: the audit row shape,
  attribute and resource filters, a grouped count, the note on every empty result
  shape, and SigNoz rejecting `search()` on audit events.
- `test_dashboards.py` — TextPanel create/get/update/patch/default/layout
  lifecycle, global-config browser links across create/get/list/update/patch with
  a localhost backend and per-request aliases, unset-config fallback, confirmed
  cleanup, and read-only system dashboard behavior.

## CI

`.github/workflows/e2e.yaml` runs this suite on every non-fork pull request
(fork PRs run only after a maintainer applies `safe-to-test`) and on
`workflow_dispatch`, calling the same `make test-e2e` entrypoint.
