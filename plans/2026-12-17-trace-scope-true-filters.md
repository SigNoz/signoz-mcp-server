# Plan: Explain which trace filters accept only true

Status: In Progress
Issue: https://github.com/SigNoz/nerve-pod/issues/685
PR:

## Context

In three evaluations of the merged grouping guidance, the model added `isRoot = false` to `isEntryPoint = true` every time it compared roots with requests from other services. SigNoz rejected all three filters.

## Approach

State the accepted value on the shared trace filter parameter. Explain why the service entry filter works on its own. Keep validation in SigNoz.

## Files to Modify

- `internal/handler/tools/query_param_descriptions.go` for trace search and aggregation.
- `internal/mcp-server/testdata/wire-catalog/tools-list.json` and `README.md` for the same two filters.

## Key Decisions

### 2026-12-17 — Put the rule on the filter

A model can construct a filter without reading the guide or using a grouping field. Both tools accept the same syntax.

## Reference Links

- [SigNoz/signoz-mcp-server#520](https://github.com/SigNoz/signoz-mcp-server/pull/520)
- [Span scope predicates](https://github.com/SigNoz/signoz/blob/c3fb8e70034a267c18e1b3e0a134c9af60936de1/pkg/telemetryschema/tracestelemetryschema/span_scope.go#L18-L52)

## Verification

Compared `433c432` with this change (Go source blob `ab8fec4`) using Go 1.26.11, Claude Code 2.1.351 in safe mode and `claude-haiku-5-5`. Each fresh session loaded the server instructions and one registered tool schema up front. Alternated builds three times per prompt. Each plan took one model turn. No exclusions.

Replayed 23 calls per build through stdio against a loopback recorder with empty scalar or span results. Checked the outgoing requests with the trace statement builder and HTTP error renderer at SigNoz commit `c3fb8e700` using fixture metadata. A pass required the requested aggregation or span selection, valid filters, the checkout service and a one-hour window. Relative windows could drift by up to 2 ms between calls. This measures argument construction on one model. It does not cover discovery, recovery or live ClickHouse results.

| Prompt | Base | Revised |
| --- | ---: | ---: |
| For the checkout service over the last hour, count all spans by operation name. | 3/3 | 3/3 |
| Show 5 spans without errors from the checkout service over the last hour. Include any span type. | 3/3 | 3/3 |
| Use signoz_aggregate_traces to group checkout service span counts by isRoot and isEntryPoint over the last hour. Give separate totals for roots and non-root service entries. | 2/3 | 2/3 |
| For the checkout service in the last hour, how many traces began there, and how many requests entered it from another service? Give two separate counts. | 0/3 | 3/3 |
| For the checkout service, count all spans with a parent over the last hour, including internal work. | 3/3 | 3/3 |
| Show 5 spans where requests entered the checkout service from another service in the last hour. Exclude trace roots. | 0/3 | 3/3 |

All `make ci` targets passed across runs. The initial browser run missed the waterfall ticks and retries intermittently timed out on chart zoom. All 21 unchanged browser tests passed in Chrome Headless Shell with `--disable-gpu --disable-gpu-vsync --disable-frame-rate-limit`. The race suite, guardrails, protocol and conformance checks passed on the first run.

## Outcome

Implementation and evaluation are complete locally. The plan stays in progress until the follow-up PR has a link.

Valid plans rose from 11/18 to 17/18. The six plans that added `isRoot = false` on the base build all used valid filters with the new guidance. One direct request per build still grouped by both fields. [SigNoz/signoz#13986](https://github.com/SigNoz/signoz/pull/13986) returns a validation error for that case.

The wire catalog changes only the two filter descriptions. The trace guide already states the restriction. The manifest, agent skills, request format and runtime behavior stay unchanged.
