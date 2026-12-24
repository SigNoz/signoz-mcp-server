# Plan: Explain missing SigNoz API endpoints to MCP clients

Status: In Progress
Issue: https://github.com/SigNoz/nerve-pod/issues/441
PR:

## Context

Trace search can work while a trace overview returns the SigNoz web app with HTTP 200.
Older deployments can lack an endpoint that a newer MCP server calls. A wrong base URL
or a proxy login page can produce the same response. The tool client already rejected
HTML but gave no option for an operator who cannot upgrade SigNoz. The separate identity
client accepted the page as a valid credential check or tried to parse it as an identity.

## Approach

Explain the possible missing endpoint and both version choices in the shared error.
Keep the API URL and login proxy checks. Put the guidance in both the text block and
`structuredContent.message`. Name the failed trace operation and keep the ingestion
gateway's own error mapping. Run the same HTML check on successful identity responses
before issuing an OAuth code or resolving the organization for feedback.

## Files to Modify

- `internal/client/api.go` and `internal/client/client.go` for shared detection and guidance.
- `internal/handler/tools/` for trace and gateway errors and the three tool regressions.
- `internal/oauth/` for the inline sign-in error and its regression test.
- `README.md` and `docs/architecture.md` for troubleshooting and the credential flow.

## Key Decisions

### 2026-12-24 — Keep the failure specific to the response

Keep `UPSTREAM_ERROR` and the gateway's `UNSUPPORTED`. HTML alone cannot establish
a version mismatch. A successful lookup on one route says nothing about the next.
Use the trace operation name already known to the handler, without copying a URL, ID
or HTML from the response. Do not probe the deployment, retry a write or recommend a
specific pair of versions. HTTP failures retain their status-based handling.

### 2026-12-24 — Reject web pages during identity checks

Keep the single-request credential path. An HTML 200 cannot verify a key. OAuth
redisplays the form with HTTP 502 and records `unexpected_html`. The existing warning
contains response metadata and omits the page. An HTML 404 still indicates a missing
instance. A 401 or 403 still goes through the authentication or permission handler.

## Reference Links

- [SigNoz/signoz#12621](https://github.com/SigNoz/signoz/issues/12621)
- [SigNoz/nerve-pod#537](https://github.com/SigNoz/nerve-pod/issues/537)
- [SigNoz/signoz-mcp-server#487](https://github.com/SigNoz/signoz-mcp-server/pull/487)
- [Error guidance in structured content](2026-12-06-error-message-in-structured-content.md)

## Verification

The trace test serves a recorded summary followed by the abbreviated HTML captured
in SigNoz/signoz#12621. It checks both error representations, the failing route and
redaction. Handler tests cover gateway writes, feedback delivery and OAuth redirects.
The pinned SigNoz release implements the route, so the missing-route case uses a
fixture. No live deployment or user credentials were involved.

Claude Code 2.1.358 loaded only this server's tools up front. A loopback model stub
requested one call and captured the resulting `tool_result`. The client was signed
out, so the live-model EVL-1 evaluation was skipped. These checks measure the guidance
available to the model, not tool selection or the model's final answer.

The runs alternated base `1d4eea2e` and this change against the same local SigNoz fixtures.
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

Agents receive both recovery options without a change to tool names, schemas, error
codes or result fields. The trace error identifies the failed operation even if another
route worked. OAuth rejects HTML before redirecting, and feedback stays unsent without
an identity. No manifest, wire catalog or SigNoz/agent-skills change is needed.

Targeted regressions and `GOTOOLCHAIN=go1.26.12 make ci` passed in a clean local
checkout with Node 24 and Chromium 143, including all 42 browser tests. Implementation
and verification are complete locally. The plan stays In Progress until there is a PR
to link. The broader compatibility policy remains with SigNoz/nerve-pod#441.
