# Plan: Correct query guidance

Status: In Progress
Issue: https://github.com/SigNoz/nerve-pod/issues/683
PR:

## Context

An audit found valid queries that lost series before aggregation, a rule template
that rendered an empty group label and a Cost Meter step that silently changed
from one minute to one hour. A query can succeed in all three cases.

## Approach

Fix the examples and schema descriptions that come from SigNoz at their source.
Regenerate the MCP client, dashboard schemas and examples from that specification.
Keep field discovery and worked examples in the relevant guides. Put information
needed to read a result on the tool or in the result itself. Update the companion
skills for alert templates, history and dashboard queries.

## Files to Modify

- The dashboards, views, alerts, PromQL and metrics guides under `pkg/`.
- The tool descriptions, Query Builder measurement notes and tests under
  `internal/handler/tools/`, and the applied step e2e cases.
- Generated API types, examples and schemas, affected wire catalog entries and README.

## Key Decisions

### 2026-12-19 — Measure with the backend's step

Use the reported step by query name, including a formula input that ran.
Suppress the note when the backend already explains that adjustment.
A missing step gives no evidence of an adjustment. Tenant label keys, counter
temporality, intended span scope and billing coverage require discovery or user
intent, so the guides show how to check them.

## Reference Links

- [Query guidance audit](https://github.com/SigNoz/nerve-pod/issues/683)
- [MCP practices](../docs/mcp-best-practices.md)

## Verification

Compare fresh model sessions with the same prompts on the base and changed
builds, alternating order. Check real tool resources, the outgoing request and
the resulting notes. Run the repository checks and review the affected catalog entries.

## Outcome

In progress.
