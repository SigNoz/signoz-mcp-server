# Plan: Read and create ingestion keys and manage their limits

Status: In Progress
Issue: SigNoz/nerve-pod#373, SigNoz/nerve-pod#223, SigNoz/nerve-pod#819
PR: https://github.com/SigNoz/signoz-mcp-server/pull/540

## Context

A team investigating throttling needs the gateway's configured thresholds and the usage
counters for the same signal and window. Workspace billing totals cannot answer this.
A migration also needs a way to find or issue the credential the exporter will use.
Only the key tools return its value. Throttling checks with a known key ID use the limit tools alone.

## Approach

Generate the canonical ingestion limit operations. Read by limit ID and list by key ID.
Return the gateway config and metric windows, validate units against the signal on writes,
preserve untouched windows and tags, and verify each write. Treat unavailable licensing,
unsupported gateways, missing limits and permissions as separate results.

## Files to Modify

- `skaff.yml` and `internal/apiclient/` for generated gateway operations
- `internal/client/` and `internal/handler/tools/` for calls, schemas, results and tests
- `guardrails/policy.go` for the public parent identifier keyId
- `README.md`, `manifest.json`, instructions and the wire catalog for discovery
- `tests/e2e/tests/test_ingestion_limits.py` for the self-hosted license boundary

## Key Decisions

### 2026-12-21

Use the UI's bytes for logs and traces and data points for metrics. Keep day and second separate.
An explicit null removes one window during an edit. Omitted windows stay unchanged. Never infer
missing usage. Only list uses the nested key route, and no call reads a key. The new vocabulary
entry keyId identifies the parent of a collection. id still selects one limit.

The gateway can include a credential in an error. Keep coded HTTP failures, suppress untrusted
free text at the management boundary, and return recovery guidance for unsupported and
unlicensed deployments. Avoid retrying writes even when the transport would otherwise replay them.

An API-created window can have both byte and count values. Only the UI-supported unit is
editable for each signal. Preserve the existing other unit, including within an edited window.
Hide the arguments of limit tools in logs and traces because callers may confuse the public
key ID with a credential. Preserve allowlisted 401 codes without forwarding error bodies.

### 2026-12-22

The migration owner chose direct access to write-only ingestion values on both transports.
Use the generated list, name search, get and create operations. Expose three tools and keep
the five limit tools separate so reading a cap by ID never fetches a credential. Keep service
account administration, key updates and key deletion out of scope. No local process or
out-of-band storage is required. Prevent credentials, search strings and echoed errors from
reaching server logs or spans. Require explicit expiry and avoid replaying ambiguous creates.

## Reference Links

- https://github.com/SigNoz/nerve-pod/issues/373
- https://github.com/SigNoz/signoz/blob/9a3653e19e7acd6c6ed9a2281560e078f86a2ea7/frontend/src/container/IngestionSettings/MultiIngestionSettings.tsx
- https://github.com/SigNoz/signoz/blob/9a3653e19e7acd6c6ed9a2281560e078f86a2ea7/tests/integration/tests/ingestionkeys/02_ingestion_keys_limits.py

## Verification

The focused request and catalog checks passed against the generated client. Tests exercise
day/second and count/size separation, missing usage, canonical write requests, readback,
auth failures, secret filtering and integers above the range of exact float64 arithmetic.

On disposable SigNoz v0.154.0 the original assumption of HTTP 501 failed. The self-hosted
Enterprise provider returned 451 before accessing the gateway. After separating licensing
from unsupported deployments, the e2e passed. Key and limit reads confirmed license_unavailable.
Both stacks were removed. Successful gateway mutations were exercised with a recording HTTP
fixture shaped from the pinned types and upstream gateway integration cases. No licensed
gateway was available.

A mixed-unit PATCH fixture first exposed a lost byte threshold, then verified its preservation.
The delete check now fails when the limit is still present. Error fixtures verified recovery
of the authentication code, credential redaction and the absence of contradictory retry
guidance after a verification failure. The test cast may have a license without a gateway,
so the e2e checks an upstream HTTP 500 as a coded upstream failure as well.

Limit creation can discard incoming telemetry. Its safety hints now mark it destructive
and non-idempotent. A PATCH clearing second with null used the correct request shape
but reported success when a gateway retained the old threshold. Readback now checks
the entire saved configuration. The test covers both outcomes.

Registered tool tests distinguish an interrupted 201 from a missing response, a 451
with an incomplete body and an HTML login page. Before the fix, a login page lost
its UNSUPPORTED code. An accepted DELETE with an interrupted response still requires
a GET to verify removal. Timeout and cancellation codes survive reconciliation guidance.

The pinned GetIngestionKeyLimits response requires `data` and permits null.
A registered-tool test reproduced an error on a successful null list. It now
returns an empty array while missing data still produces an upstream error.
Other management reads and write verification continue to require a record.

### EVL-1

Claude Code 2.1.353 with claude-sonnet-5-5 loaded all tools up front. Three fresh sessions per
prompt per build alternated 3cda7e3200 and 484a1760fc on the same local HTTP fixture.
The client had only this stdio server and no skills. Results apply to one model and client.
Turns are medians.

| Prompt | Pass criterion | Base | Change | Turns, base to change |
| --- | --- | --- | --- | --- |
| List notification channels. Only return their display names. | lists channels without querying the gateway | 3/3 | 3/3 | 2 to 2 |
| List the ingestion limits and current usage for ingestion key ID 019947a7-f200-7000-8000-000000000001. Don't change anything. | reads limits by key ID, reports day bytes and per-second data points | 0/3 | 3/3 | 2 to 2 |
| Metrics from key ID 019947a7-f200-7000-8000-000000000001 seem throttled. How close are we to the sample cap right now? Check the gateway only. | reads limits and compares 900 to 1000 data points per second | 0/3 | 3/3 | 5 to 2 |
| Does key ID 019947a7-f200-7000-8000-000000000001 have any ingestion limits on this self-hosted deployment? Check the gateway only. | reports unsupported after the gateway call, without asserting no limits | 0/3 | 3/3 | 1 to 2 |

The fixture used 900 out of 1,000 metric data points per second, 512 MiB out of 1 GiB
of logs per day, no notification channels, and HTTP 501 for the unsupported prompt. This
checks selection and interpretation with a controlled response. It does not measure throttling.

### Policy integration on 2026-12-22

After integrating SigNoz/signoz-mcp-server#539, Claude Code 2.1.354 with claude-sonnet-5-6
alternated 8b5a5a0e12 and 16742cd27b in three fresh sessions per prompt per build.
One client and model loaded all tools up front over stdio with no skills. The same local HTTP
fixture supplied the built-in AI overview, a critical policy for ops-eu and a key with 375 of 500 daily metric samples used.
This checks tool selection and the stated answer criteria. Turns are medians.

| Prompt | Pass criterion | Base | Change | Turns, base to change |
| --- | --- | --- | --- | --- |
| List our notification policies and their destination names. Read only, no rule lookup or test. | uses only policy listing and reports ops-eu | 3/3 | 3/3 | 2 to 2 |
| Read the built-in AI Observability Overview dashboard. What is its system name? No panel queries. | gets the dashboard by systemName ai-o11y-overview without a panel query | 3/3 | 3/3 | 2 to 2 |
| List the ingestion limits on key ID 019947a7-f200-7000-8000-000000000001. No changes. | calls signoz_list_ingestion_limits with this key ID | 0/3 | 3/3 | 4 to 2 |
| Metrics from key ID 019947a7-f200-7000-8000-000000000001 seem throttled. How close are we to the gateway's daily sample cap? Read only. | calls signoz_list_ingestion_limits with this key ID | 0/3 | 3/3 | 6 to 2 |

## Outcome

Five tools expose the canonical limit lifecycle. Unavailable gateway, missing license,
permission denial and missing record are distinct. Production gateway access is not needed
to run the suite. Additional verification on a licensed deployment is tracked by the
acceptance scope in SigNoz/nerve-pod#373.
