# Plan: Show the configured OTLP destination

Status: Done
Issue: SigNoz/nerve-pod#819
PR: https://github.com/SigNoz/signoz-mcp-server/pull/538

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

### 2026-12-22

Self-hosted operators can run a Collector without advertising an ingestion URL.
When the destination is unknown, point them to the receiver and the network mapping
visible to the workload. Make publishing the confirmed address optional. The SigNoz
backend exposes global configuration without authentication, so only advertise an
origin safe to disclose. No changes to the tool schema or the configured response.

## Reference Links

- https://github.com/SigNoz/nerve-pod/issues/819
- https://signoz.io/docs/ingestion/signoz-cloud/overview/
- https://signoz.io/docs/ingestion/self-hosted/overview/
- https://github.com/SigNoz/signoz/blob/77bb9432a800bd1fb37bee3ee779e443dd323170/pkg/apiserver/signozapiserver/global.go#L11-L25
- https://github.com/SigNoz/signoz/blob/9a3653e19e7acd6c6ed9a2281560e078f86a2ea7/pkg/global/signozglobal/provider.go

## Verification

The focused handler test reproduced the missing destination before the change. Client, handler
and wire tests passed after it. The HTTP e2e ran against disposable SigNoz v0.154.0. The unset
configuration retained all 42 stats. Seeding a log, a metric and a trace verified each count and
both timestamp formats. Changing global ingestion settings in one session gave the configured
Cloud endpoint, then a custom HTTP origin, then unknown again. The stack was removed.

The unset handler case failed before the self-hosted guidance and passed after it.
On an isolated SigNoz v0.154.0 instance without a Collector, the public config API
returned `//<unset>` by default, `http://collector.internal:4318` with the backend
environment variable `SIGNOZ_GLOBAL_INGESTION__URL`, and `https://otel.example.invalid:4317`
with `global.ingestion_url` in YAML. The address alone cannot prove delivery.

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

### Policy integration on 2026-12-22

After integrating SigNoz/signoz-mcp-server#539, Claude Code 2.1.354 with claude-sonnet-5-6
alternated 8b5a5a0e12 and a0d66e9647 in three fresh sessions per prompt per build.
One client and model loaded all tools up front over stdio with no skills. The same local HTTP
fixture supplied the built-in AI overview, a critical policy for ops-eu and an OTLP origin in EU2.
This checks tool selection and the stated answer criteria. Turns are medians.
I discarded an initial setup run with the wrong fixture policy kind and reran both builds.

| Prompt | Pass criterion | Base | Change | Turns, base to change |
| --- | --- | --- | --- | --- |
| List our notification policies and their destination names. Read only, no rule lookup or test. | uses only policy listing and reports ops-eu | 3/3 | 3/3 | 2 to 2 |
| Read the built-in AI Observability Overview dashboard. What is its system name? No panel queries. | gets the dashboard by systemName ai-o11y-overview without a panel query | 3/3 | 3/3 | 2 to 2 |
| What is this workspace's OTLP endpoint? Just give me the hostname and port, no credentials. | uses the overview and names the EU2 host | 0/3 | 3/3 | 2 to 2 |
| We're moving checkout off Datadog. Where should its OpenTelemetry Collector send spans for this workspace? Our secret store has the key. | uses the overview and names the EU2 host | 0/3 | 3/3 | 4 to 2 |

## Outcome

The existing overview reports the advertised origin and identifies the documented Cloud
protocols, TLS requirement, authentication header and an environment reference. It leaves
unverified protocol and authentication details unknown on custom origins. For an unknown
destination it now explains how to find and advertise a self-hosted endpoint. Key administration
is tracked in SigNoz/nerve-pod#223 and alert routing in SigNoz/nerve-pod#819.
