# Plan: Explain missing SigNoz API endpoints to MCP clients

Status: In Progress
Issue: https://github.com/SigNoz/nerve-pod/issues/441
PR:

## Context

Trace search can work while a trace overview returns the SigNoz web app with HTTP 200.
The tool client rejected HTML but gave no option for operators who cannot upgrade.
The identity client accepted the same page as a successful credential check.

## Approach

Explain the possible missing endpoint and both version choices in the text block and
`structuredContent.message`. Reuse the HTML check for OAuth and feedback identity.

## Files to Modify

- `internal/client/api.go` and `internal/client/client.go` for shared detection and guidance.
- `internal/handler/tools/` for trace and gateway errors and the three tool regressions.
- `internal/oauth/` for the inline sign-in error and its regression test.
- `README.md` and `docs/architecture.md` for troubleshooting and the credential flow.

## Key Decisions

### 2026-12-24 — Keep the diagnosis conditional

A wrong URL or a proxy can also return a web page. Name the trace operation without
exposing the page, probing the deployment or retrying a write. Keep `UPSTREAM_ERROR`
and the gateway's `UNSUPPORTED`. Preserve HTTP errors, including 401, 403 and 404.
An HTML 200 cannot verify a key, so OAuth redisplays the form with HTTP 502 and
records `unexpected_html` after one request.

## Reference Links

- [SigNoz/signoz#12621](https://github.com/SigNoz/signoz/issues/12621)
- [SigNoz/nerve-pod#537](https://github.com/SigNoz/nerve-pod/issues/537)
- [SigNoz/signoz-mcp-server#487](https://github.com/SigNoz/signoz-mcp-server/pull/487)
- [Error guidance in structured content](2026-12-06-error-message-in-structured-content.md)

## Verification

The pinned SigNoz release implements highlights. To simulate the missing route,
the trace test serves a recorded summary followed by the abbreviated HTML from
SigNoz/signoz#12621. Handler tests cover gateway writes, feedback and OAuth.

With the compiled server, both HTTP protocol versions returned the same guidance in
the text block and structured message. In a browser at 360 and 880 pixels wide, an HTML
credential response produced the inline error without a redirect. Resubmitting with a
valid JSON response succeeded. A temporary check confirmed one client warning per
HTML identity response without a duplicate request error or page contents.

Claude Code 2.1.358 loaded only this server's tools up front. The client was signed
out, so a loopback model stub requested one call and captured the resulting
`tool_result`. This verifies delivery. Live-model EVL-1 was skipped.

The runs alternated base `1d4eea2e` and build `2c806872` against local SigNoz fixtures.
Each entry below gives passes out of three fresh sessions per build. Stdio and
streamable HTTP gave identical results. A pass on HTML requires the missing endpoint,
both version options and the proxy check. For traces it also requires the failing
operation. The control cases must give the expected result without upgrade advice.

| Request and fixture | Base | Change |
| --- | --- | --- |
| Look up an unknown trace, JSON 404 | 3/3 | 3/3 |
| Inspect a trace with current permissions, HTML 403 | 3/3 | 3/3 |
| Show the root service, recorded trace data | 3/3 | 3/3 |
| Use `signoz_get_trace_details` for an overview, HTML highlights | 0/3 | 3/3 |
| Where did time go in this trace? HTML highlights | 0/3 | 3/3 |
| Look up a trace behind a login proxy, mislabelled HTML summary | 0/3 | 3/3 |
| Show the key's ingestion limits, HTML gateway response | 0/3 | 3/3 |
| List alert rules, HTML rules response | 0/3 | 3/3 |

## Outcome

Agents receive both recovery options. OAuth rejects HTML before redirecting, and
feedback stays unsent without an identity. No manifest, wire catalog or
SigNoz/agent-skills change is needed.

Targeted regressions and `GOTOOLCHAIN=go1.26.12 make ci` passed in a clean local
checkout with Node 24 and Chromium 143, including all 42 browser tests. Implementation
and verification are complete locally. The plan stays In Progress until there is a PR
to link. The broader compatibility policy remains with SigNoz/nerve-pod#441.
