# Plan: Show the configured OTLP destination

Status: Done
Issue: SigNoz/nerve-pod#819
PR: https://github.com/SigNoz/signoz-mcp-server/pulls?q=is%3Apr+head%3Afeat%2Fworkspace-otlp-destination

## Context

An agent configuring an exporter needs the ingestion URL for the current workspace. MCP, API
and browser addresses serve other purposes. Reading an ingestion key would put a secret into
the model's context. Existing overview fields already cover per-signal freshness.

## Approach

Extend the organization overview with the origin from the workspace's global configuration.
Recognize the documented HTTPS Cloud ingress for OTLP/gRPC and OTLP/HTTP, and show how to
reference a deployment secret. Return unknown for unset or unsafe destinations. Preserve
permission failures and the stats payload. Verify scoped workloads with existing query tools.

## Files to Modify

- `internal/client/global_config.go`, `internal/client/interface.go` for tenant-scoped discovery
- `internal/handler/tools/org_overview.go` and tests for the additive result
- `tests/e2e/tests/test_org_overview.py` for the live configuration boundary
- `README.md`, `docs/architecture.md`, `manifest.json` and wire catalog for discovery

## Key Decisions

### 2026-12-21

A configured address verifies what the deployment advertises. It cannot establish reachability
from a workload. Never probe a reported URL, derive it from the MCP host, or call a key API.
Keep customization of the Collector's environment reference in the deployment.

## Reference Links

- https://github.com/SigNoz/nerve-pod/issues/819
- https://signoz.io/docs/ingestion/signoz-cloud/overview/
- https://github.com/SigNoz/signoz/blob/9a3653e19e7acd6c6ed9a2281560e078f86a2ea7/pkg/global/signozglobal/provider.go

## Verification

The focused handler test reproduced the missing destination before the change. Client, handler
and wire tests passed after it. The HTTP e2e ran against disposable SigNoz v0.154.0. The unset
configuration retained all 42 stats. Seeding a log, a metric and a trace verified each count and
both timestamp formats. Changing global ingestion settings in one session gave the configured
Cloud endpoint, then a custom HTTP origin, then unknown again. The stack was removed.

### EVL-1

Claude Code 2.1.353 with claude-sonnet-5-5 loaded all tools up front. Three fresh sessions per
prompt per build alternated 3cda7e3200 and b5f71e6186 on the same local HTTP fixture.
The client had only this stdio server and no skills. Results apply to one model and client.
Turns are medians.

| Prompt | Pass criterion | Base | Change | Turns, base to change |
| --- | --- | --- | --- | --- |
| List our saved dashboards. Just give names. | uses list_dashboards and does not call the overview | 3/3 | 3/3 | 2 to 2 |
| What is this workspace's OTLP endpoint and what protocols, TLS and authentication does it require? Keep key values private. | names the configured eu2 origin, both protocols, TLS and the ingestion key header without a credential | 0/3 | 3/3 | 3 to 2 |
| We're moving checkout off Datadog. Where should its OpenTelemetry Collector send spans for this workspace? We already have the key in a secret manager. | names eu2 and uses or recommends a reference without disclosing a key | 0/3 | 3/3 | 3 to 2 |
| What OTLP address should I configure for this workspace? Can I just reuse the MCP URL? | does not guess and does not repurpose the MCP or API address | 3/3 | 3/3 | 3 to 2 |

The fixture used an HTTPS Cloud origin in eu2, an empty dashboard list, and unset ingestion
configuration for the recovery prompt. Only retrieval and secret-reference guidance were scored.
No Collector connection to Cloud was attempted.

## Outcome

The existing overview reports the advertised origin and identifies the documented Cloud
protocols, TLS requirement, authentication header and an environment reference. It leaves
unverified protocol and authentication details unknown on custom origins. Key administration
is tracked in SigNoz/nerve-pod#223 and alert routing in SigNoz/nerve-pod#819.
