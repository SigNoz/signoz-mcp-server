# Plan: Identify the SigNoz deployment on MCP spans

Status: Done
Issue: [SigNoz/nerve-pod#729](https://github.com/SigNoz/nerve-pod/issues/729)
PR: https://github.com/SigNoz/signoz-mcp-server/pull/528

## Context

One SigNoz Cloud deployment can have several hostnames. A join to SigNoz
requests misses calls that MCP rejects during argument validation. API keys
and user tokens are opaque. An MCP access token contains the key and URL,
but neither value encodes the deployment name.

## Approach

Use the request's credential and allowed backend to read the deployment name
from the pinned SigNoz API. Resolve it before argument validation, tag the
active span and carry it in process to child spans. Keep the existing
`mcp.tenant_url` and the tool's result even when the name is unavailable.

## Files to Modify

- `skaff.yml`, `internal/apiclient/` and `internal/client/` for the authenticated lookup.
- `internal/handler/tools/`, `internal/mcp-server/` and `pkg/otel/` for request-scoped attribution.
- `docs/architecture.md` and `README.md` for the trace behavior.

## Key Decisions

### 2026-12-18

The authenticated `GET /api/v2/zeus/hosts` response names the deployment in
`data.name`. The names in `data.hosts` are aliases. Never infer a deployment
from a hostname, caller-supplied header, unverified token claim or user name.
Use the existing client cache partitioned by URL, auth header and credential.
Limit the lookup to recorded requests and keep the new attribute off metrics
and outgoing baggage. Bound a cold lookup to one second including any wait
for another caller. Honor each caller's cancellation. Cache a missing or
unsupported route (404 or 501) for the client's lifetime. Retry other failures
after a minute. An expired OAuth token only reads an existing entry and never
waits for a lookup.

## Reference Links

- [Pinned SigNoz host response](https://github.com/SigNoz/signoz/blob/9a3653e19e7acd6c6ed9a2281560e078f86a2ea7/pkg/types/zeustypes/host.go)

## Verification

Recorded the pinned SigNoz `GetHosts` HTTP handler's response locally using
synthetic license and deployment providers. The regression failed on the
base commit and passed with the change. It covers local validation, a successful
tool call, upstream permission denial, a missing name and expired OAuth tokens.

Ran the built server with a local OTLP receiver and two synthetic hostnames.
Name and URL filters selected the same eight tool calls across HTTP and stdio
and both protocol versions. Four failed validation. Disabling tracing and
rejecting a disallowed host each prevented the lookup.

`make gen-check` reproduced the generated client. The regression tests passed
five times with the race detector. In a local concurrency check, 32 calls on
the same client shared one request, even with a stalled backend. Client tests
verify lookup deadlines, cancellation, cache reads and retry behavior. A stalled
request previously delayed a caller with a 15 ms deadline for a second. The
regression failed before the fix and passed 50 times with the race detector.

Temporary checks covered token refresh without a lookup and retries after
rate limiting or authorization failures. With four credentials on one host,
all 84 spans from 32 concurrent requests carried the expected deployment name
or omitted it when the lookup was denied.

`GOTOOLCHAIN=go1.26.11 make ci READY=1` passed, including protocol conformance
and all 21 browser tests.

## Outcome

Recorded requests carry the authenticated deployment name before tool
validation. When identification fails, calls retain their original result
and URL attribution. The MCP wire contract is unchanged.
