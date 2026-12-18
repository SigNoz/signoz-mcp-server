# Plan: Help agents read trace fields in the right place

Status: Done
Issue: https://github.com/SigNoz/nerve-pod/issues/656
PR: https://github.com/SigNoz/signoz-mcp-server/pull/516

## Context

From November 20 to December 1, four AI trace searches asked for the same field in resource and span attributes. One query tried to filter on the whole trace duration returned in a trace row.

## Approach

Explain how to read both values on a complete span and how to compare durations on returned AI trace rows. Keep the existing validation, request shapes and error code.

## Files to Modify

- `internal/handler/tools/query_param_descriptions.go` and `query_options.go` for first-call and retry guidance.
- `internal/handler/tools/tool_error_codes_test.go` for the rejected call.
- `tests/fixtures/telemetry.py` and `tests/e2e/tests/test_ai_traces.py` for same-name fields and whole-trace durations.
- `pkg/querybuilder/ai_guide.go`, `README.md` and the affected wire catalog entries for the same guidance.

## Key Decisions

### 2026-12-16 — Preserve both meanings

- Decision: Keep rejecting two explicit contexts for one selected name. Offer the complete record in the shared search error.
- Rationale: Selected fields share a flat key. Complete spans keep resource and span attributes in separate maps. Replacing a trace duration filter with a span duration filter would change which traces match.

## Reference Links

- [AI query failures](https://github.com/SigNoz/nerve-pod/issues/656)
- [SigNoz field deduplication](https://github.com/SigNoz/signoz/blob/06bdf35a6/pkg/querybuilder/collision.go#L36-L50)
- [Filterable AI fields](https://github.com/SigNoz/signoz/blob/06bdf35a6/pkg/telemetryschema/aitelemetryschema/const.go#L29-L41)

## Verification

- `make ci` and `make check-repo-docs READY=1` passed. The chart zoom and trace ruler browser tests were timing-sensitive on macOS. The full run passed with headless Chromium using `--disable-gpu --disable-frame-rate-limit`.
- The registered handler returned `VALIDATION_FAILED` and told the caller to omit `selectFields`. The wire catalog and race tests passed.
- Both affected AI trace e2e tests passed on the pinned SigNoz. The same span returned different `e2e.context` values in the resource and attribute maps. The looping trace had a larger `trace_duration_nano` than the shorter trace.
- The SigNoz statement builder rejected a filter on `trace.trace_duration_nano` and accepted filters on `duration_nano` and `trace.max_llm_duration_nano`.
- Skipped the EVL-1 model comparison because this session has no isolated model evaluation harness. These tests verify the recovery path and its result, not how often agents choose it.

## Outcome

Updated the trace search parameter descriptions, shared search error and AI guide. The server still sends the caller's selected fields and filters unchanged. No schema, result shape or default changed.
