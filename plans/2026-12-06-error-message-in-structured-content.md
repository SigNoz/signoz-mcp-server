# Plan: Error Message In Structured Content

Status: Done
Issue: https://github.com/SigNoz/nerve-pod/issues/725
PR: https://github.com/SigNoz/signoz-mcp-server/pull/492

## Context

Codex and VS Code show the model only a tool result's `structuredContent` when the result has one,
and drop the `content` blocks. Codex's `CallToolResult::as_function_call_output_payload` returns the
serialized `structured_content` without checking `is_error`; VS Code's
`mcpLanguageModelToolContribution.ts` keeps text blocks only when `structuredContent` is absent.

Every tool error result carried `structuredContent` `{"code": ...}` (ERR-1), so on these hosts the
model got the code without the message: no field name, accepted forms, or next step (ERR-2, ERR-3).
In our production telemetry, 249 of 17,524 Codex tool calls in the 7 days to 2026-12-06 were errors.

## Approach

Error results carry their text in `structuredContent.message` as well as in the text blocks.

Text changes after construction in three places: `upstreamQueryError` adds key guidance,
`appendAuthorizationOperation` adds 401/403 recovery in `errorCodeDecorator`, and handlers append
recovery notes as extra text blocks (`signoz_get_alert_history`, `signoz_delete_notification_channel`,
`signoz_get_org_overview`). So `message` is set when the result is built and set again in
`errorCodeDecorator` after its last change to the text. Results built outside the decorator (the
panic recovery and the serialization fallback) use `InternalErrorResult`, which sets it when built.

## Files to Modify

- `internal/handler/tools/errs.go` — `mirrorErrorMessage`, called by `errorWithStructuredContent`
- `internal/handler/tools/schema_compat.go` — `errorCodeDecorator` calls it after the last change
- `internal/mcp-server/testdata/wire-catalog/tool-error-coded-*.json` — `message` in the two coded
  error entries
- `docs/mcp-best-practices.md`, `README.md` — ERR-1 and the error result shape

## Key Decisions

### 2026-12-06 — `message` joins every text block

- Decision: `message` is the error's text blocks joined by blank lines, not only block 0.
- Rationale: some handlers append recovery steps to an error as their own text block. With block 0
  alone, structured-only hosts would still lose them.

### 2026-12-06 — set it in the decorator, not only in constructors

- Decision: `errorCodeDecorator` sets `message` again after `appendAuthorizationOperation`.
- Rationale: three paths change the text after the result is built, and the decorator is the last
  code every registered tool's error passes through.
- Consequence: `message` replaces a `message` a handler set itself. None does.

### 2026-12-06 — typed structured content becomes a map

- Decision: an error whose `structuredContent` is a typed value with a known code is normalized to a
  map so it can gain `message`. The wire JSON keeps the same fields.
- Rationale: no production handler returns typed error content; the decorator already normalizes
  uncoded typed content the same way.

### 2026-12-06 — success results are unchanged

- Decision: successful results keep the serialized JSON in text block 0 beside `structuredContent`.
- Rationale: the MCP spec says a tool SHOULD return it, and none of the identified clients in our
  traffic is confirmed to send both copies to the model. Hosts that forward both fields now see an
  error message twice; error results are short.

## Reference Links

- [SigNoz/nerve-pod#725](https://github.com/SigNoz/nerve-pod/issues/725)
- [Codex `as_function_call_output_payload`](https://github.com/openai/codex/blob/main/codex-rs/protocol/src/models.rs)
- [VS Code `mcpLanguageModelToolContribution.ts`](https://github.com/microsoft/vscode/blob/main/src/vs/workbench/contrib/mcp/common/mcpLanguageModelToolContribution.ts)

## Verification

- `TestProductionHTTPUpstreamErrorGuidanceWire`: over the production HTTP transport, in both protocol
  eras, an upstream 400's `structuredContent.message` equals its text block.
- `TestErrorCodeDecorator_AddsOperationSpecificAuthorizationRecovery`: `message` includes the 401/403
  recovery the decorator appends.
- `TestAlertHistoryNotFoundAddsRecoveryTextAndKeepsItsCodedError`: `message` is every text block,
  including the recovery note block, joined by blank lines.
- Wire catalog: the two `tool-error-coded-*` entries now include `message`.
- The built server binary over stdio: `signoz_get_alert` with no `id` returned `VALIDATION_FAILED`,
  and `signoz_list_services` against an unreachable SigNoz returned `UPSTREAM_ERROR`. In both,
  `structuredContent.message` equaled the text block.
- `make ci` gates pass. `check-deps` ran as `go mod tidy -diff` plus `go mod verify` against a clean
  module cache, because the local cache has a modified module directory.
- EVL-1 skipped: no description, note, error text, or instruction changed; the error text only
  gains a second location.

## Outcome

Done. Every coded tool error carries `structuredContent.message`. Success results are unchanged.
