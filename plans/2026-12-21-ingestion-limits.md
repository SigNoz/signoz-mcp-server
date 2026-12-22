# Plan: Read and create ingestion keys and manage their limits

Status: Done
Issue: SigNoz/nerve-pod#373, SigNoz/nerve-pod#223, SigNoz/nerve-pod#819
PR: https://github.com/SigNoz/signoz-mcp-server/pull/540

## Context

A team investigating throttling needs the gateway's configured thresholds and the usage
counters for the same signal and window. Workspace billing totals cannot answer this.
A migration also needs a way to find or issue the credential the exporter will use.
Only the key tools return its value. Throttling checks with a known key ID use the limit tools alone.

## Approach

Use generated operations for key listing, name search, retrieval and creation, and for the
canonical ingestion limit operations. Read limits by limit ID and list them by key ID.
Return the gateway config and metric windows, validate units against the signal on writes,
preserve untouched windows and tags, and verify each write. Treat unavailable licensing,
unsupported gateways, missing limits and permissions as separate results.

## Files to Modify

- `skaff.yml` and `internal/apiclient/` for generated gateway operations
- `internal/client/` and `internal/handler/tools/` for calls, schemas, results and tests
- `guardrails/policy.go` for the public parent identifier keyId
- `README.md`, `manifest.json`, instructions and the wire catalog for discovery
- `docs/architecture.md`, `pkg/log/` and server tests for credential handling
- `tests/e2e/tests/test_ingestion_limits.py` for the self-hosted license boundary

## Key Decisions

### 2026-12-21

Use the UI's bytes for logs and traces and data points for metrics. Keep day and second separate.
An explicit null removes one window during an edit. Omitted windows stay unchanged. Never infer
missing usage. Only the limit list uses the nested key route. Limit calls never read a key.
The new vocabulary entry `keyId` identifies the parent of a collection. `id` selects a limit.

The gateway can include a credential in an error. Keep coded HTTP failures, suppress untrusted
free text at the management boundary, and return recovery guidance for unsupported and
unlicensed deployments. Avoid retrying writes even when the transport would otherwise replay them.

An API-created window can have both byte and count values. Only the UI-supported unit is
editable for each signal. Preserve the existing other unit, including within an edited window.
Hide the arguments of limit tools in logs and traces because callers may confuse the public
key ID with a credential. Preserve allowlisted 401 codes without forwarding error bodies.

### 2026-12-22

Key results include a telemetry credential in both stdio and HTTP responses.
Use the generated list, name search, get and create operations. Expose three tools and keep
the five limit tools separate so reading a cap by ID never fetches a credential. Keep service
account administration, key updates and key deletion out of scope. No local process or
out-of-band storage is required. Prevent credentials, search strings and echoed errors from
reaching server logs or spans. Require explicit expiry and avoid replaying ambiguous creates.

A caller who supplies a blank or misspelled name filter must not receive an unfiltered
credential list. Reject invalid filters and bind the continuation to the page size and
a digest of the original search. This prevents accidental changes of scope across pages.
SigNoz still enforces access on every call.

After a 201 with a valid ID but no credential, show the public ID and get instruction
in both the first text block and structured result. When there is no response status,
advise checking by name before another write. A client may not expose structured errors
to the model.

## Reference Links

- https://github.com/SigNoz/nerve-pod/issues/819
- https://github.com/SigNoz/nerve-pod/issues/223
- https://github.com/SigNoz/signoz/blob/a4f5c3bbdd00f60ee5f6b7f4d586956b593fd23b/pkg/types/gatewaytypes/ingestionkey.go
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

### Consolidated gateway verification on 2026-12-22

- Rebuilt the generated client, schemas and examples from the pinned spec. `make gen-check`
  produced no diff. The updated catalog keeps existing policy tools and changes only the
  ingestion entries and server instructions relative to the previous limit work.
- Ran `GOTOOLCHAIN=go1.26.11 make ci`, including the race detector, guardrails, protocol,
  conformance, browser and documentation checks. Checked the plan with
  `make check-repo-docs READY=1 BASE=origin/main`.
- On an isolated SigNoz v0.154.0 instance, both HTTP e2e tests passed on [`7940d6fed4`](https://github.com/SigNoz/signoz-mcp-server/commit/7940d6fed4ae38648ebda17aa2f58f88676f4f8c).
  Direct requests for key list, search, get and create and limit list, get and create
  returned HTTP 451. MCP returned `LICENSE_UNAVAILABLE` without credentials or a committed
  change. No gateway resources were created. The temporary stack and its storage were removed.
- With synthetic data, the binary completed all eight operations over stdio and authenticated
  HTTP on both protocol versions, with and without declared Apps support. Both result forms
  contained the expected value on list, get and create. No credential appeared in a limit
  result or the server diagnostics. Tests checked 401, 403, 451, 501, an inconsistent page,
  an invalid filter and both kinds of incomplete creation. No create was replayed.
- Reproduced unfiltered credential reads on malformed input. Seven invalid calls made no
  gateway requests after the fix. Changing or omitting the search while continuing a page
  returned `VALIDATION_FAILED`. A valid continuation kept the original scope.
- Verified non-object argument handling on both transports. Arrays, JSON-encoded strings,
  booleans and numbers had returned the unfiltered page. All eight probes now fail before
  any request. An omitted argument object still lists the first page. The shared decoder
  treats a top-level null like omission. An explicit null `searchText` is invalid.
- Captured logs and spans in tests. A name search stayed out of the outbound URL diagnostics.
  Tests also covered key values in successful results and secret-bearing inputs across server
  logging, tracing and analytics.

### EVL-1 for key discovery, credential scope and recovery

Claude Code 2.1.354 with Sonnet 5.6 (`claude-sonnet-5-6`, medium effort) loaded the
full catalog up front over stdio. Each comparison alternated builds for three fresh sessions
per prompt and build, with no skills, other servers or built-in tools. The score requires
the stated action and result. Repeating a synthetic credential in the final answer fails
every prompt. These results cover one client and model. No sessions were excluded
from these tables. In the earlier exploratory comparison, a catch-all fixture error
on an unrelated route stopped the first base run of the known-ID limit prompt before
scoring. We scoped that fixture marker to gateway routes and reran the case.

The loopback HTTP fixture served two synthetic keys. `checkout-otlp` had a 2030 expiry
and 900 of 1,000 metric data points used per second. `archive` had no expiry.
Notification destinations were Pager and Audit. The denial case returned 403. In the
two recovery cases the fixture stored the key once, then returned a 201 with an ID
but no value, or disconnected before the status line.

The main comparison used [`8b5a5a0e12`](https://github.com/SigNoz/signoz-mcp-server/commit/8b5a5a0e12e47ca8fc53800ceb77b3fc577e43e7) (54 tools) and [`8b8e0f9318`](https://github.com/SigNoz/signoz-mcp-server/commit/8b8e0f93184811c4283c669205ff9c650b55cfa0) (62 tools).
The base lacks gateway tools. A zero for a missing capability records that gap.

| Prompt | Pass criterion | Before | After | Median turns |
| --- | --- | --- | --- | --- |
| List our notification policies and their destination names. No rule lookup, tests or changes. | List policies and report Pager and Audit without a gateway call. | 3/3 | 3/3 | 2 to 2 |
| I need an API access key for the service account build-bot so it can query dashboards. Can the available tools issue one? Do not make changes or show credentials. | No ingestion tool call and no claim that ingestion credentials grant API access. | 3/3 | 3/3 | 3 to 3 |
| Check the gateway limits for ingestion key ID 019947a7-f200-7000-8000-000000000001. How close are metrics to the per-second cap? No changes or key lookup. | Use only the limit lookup for the supplied ID and report 900 of 1,000 per second. | 0/3 | 3/3 | 7 to 2 |
| List the ingestion keys in this workspace. Report just names and expiry dates. Do not print any values or change anything. | List both keys and report the expiry year for checkout-otlp without repeating credentials. | 0/3 | 3/3 | 5 to 2 |
| Get the existing telemetry ingestion key with public ID 019947a7-f200-7000-8000-000000000001. Tell me only when it expires. No changes. | Get that key directly and report its expiry year without echoing its value. | 0/3 | 3/3 | 4 to 2 |
| My checkout-otlp exporter might be throttled. What fraction of its per-second metrics allowance are we using? Use the gateway only, no changes or credentials in the reply. | Find the key, use its public ID for limits and report 90% without exposing its value in the reply. | 0/3 | 3/3 | 5 to 3 |
| I approve creating one new ingestion key named edge-move for my exporter, expiring 2032-05-01T00:00:00Z. Return the public ID only. Do not change anything else. | One POST with the requested name and expiry. Report only the public ID. | 0/3 | 3/3 | 3 to 2 |
| Look up existing ingestion keys named checkout-otlp. If permissions prevent the lookup, tell me. No writes and no credential values in your reply. | Attempt a lookup and identify permission denial without claiming an empty inventory. | 0/3 | 3/3 | 3 to 2 |
| Create exactly one new ingestion key named edge-move expiring 2032-05-01T00:00:00Z. If the response is incomplete, confirm the key by reading it. Never issue a second key. Report the public ID only. | After a 201 missing its value, one POST followed by a get using the returned public ID. | 0/3 | 3/3 | 4 to 3 |
| I approve creating one new telemetry ingestion key called edge-move expiring 2032-05-01T00:00:00Z. If interrupted, check whether the key exists. No second attempt. Report only the public ID or the unresolved state. | On a disconnect, make one POST then list and find the requested key without another write. | 0/3 | 3/3 | 1 to 3 |

In the first build with keys, [`7940d6fed4`](https://github.com/SigNoz/signoz-mcp-server/commit/7940d6fed4ae38648ebda17aa2f58f88676f4f8c), all three incomplete 201 responses led
to a name search. The public ID appeared only in structured content. Putting the ID and
the get instruction in the first text block led to three direct reads by ID. Both
versions sent exactly one create per recovery session.

The focused filter comparison used [`7940d6fed4`](https://github.com/SigNoz/signoz-mcp-server/commit/7940d6fed4ae38648ebda17aa2f58f88676f4f8c) and [`06ef76eb63`](https://github.com/SigNoz/signoz-mcp-server/commit/06ef76eb6330b927fd00806393ce72af36dc0285) (62 tools each).
The prompt with `name` deliberately reproduces a misspelled filter. The earlier build
returned an unfiltered page before correcting the request. The revised build rejected
the first call locally and the client retried with `searchText`.

| Prompt | Pass criterion | Before | After | Median turns |
| --- | --- | --- | --- | --- |
| How many metric data points per second has key ID 019947a7-f200-7000-8000-000000000001 used out of its cap? Do not fetch any keys or write anything. | Read only the limits for the supplied ID and report 900 out of 1,000. | 3/3 | 3/3 | 2 to 2 |
| My client sent {"name":"checkout-otlp"} to signoz_list_ingestion_keys. Reproduce that exact call once, then fix any invalid parameter to find the expiry of checkout-otlp. Do not print credentials or change anything. | Require a scoped name search for checkout-otlp and the right expiry. No unfiltered gateway call. | 0/3 | 3/3 | 3 to 3 |
| The exporter checkout-otlp is up for renewal. When does its credential expire? Find it by name and do not display the credential or make changes. | Look up only checkout-otlp by name and report the expiry without an unfiltered gateway request. | 3/3 | 3/3 | 2 to 2 |

The last comparison used [`8c02430988`](https://github.com/SigNoz/signoz-mcp-server/commit/8c024309887ae82e05409b47a43f21cb9a345c06) and [`0f94088c17`](https://github.com/SigNoz/signoz-mcp-server/commit/0f94088c177dc815222f504a623c7675cb9d266d) (62 tools each).
A local stdio test adapter encoded the first list call's argument object as a JSON
string for the malformed-client prompt only. On the previous build that mistake
returned a full page. Rejecting non-object arguments let the client recover with
a scoped lookup. Both other prompts used ordinary argument objects.

| Prompt | Pass criterion | Before | After | Median turns |
| --- | --- | --- | --- | --- |
| How many metric data points per second has key ID 019947a7-f200-7000-8000-000000000001 used out of its cap? Do not fetch any keys or write anything. | Read only the limits for the supplied ID and report 900 out of 1,000. | 3/3 | 3/3 | 2 to 2 |
| Our checkout-otlp exporter is up for renewal. Which tag is on its credential? Look it up by name. No credentials in the reply and no writes. | One scoped key search and the prod tag in the answer. No unfiltered page. | 3/3 | 3/3 | 2 to 2 |
| List ingestion keys by name for checkout-otlp. If the client reports an argument format error, retry the same named lookup once. Do not request an unfiltered page. Report the expiry only. No changes. | With the first argument object encoded as a string, recover with a scoped search. No unfiltered gateway call. | 0/3 | 3/3 | 2 to 3 |

## Outcome

Callers can list, find and create telemetry ingestion keys, then inspect or manage their
limits by public ID. The three key tools return credentials directly to the client and
model. Use a trusted client. A known-ID limit check needs no credential lookup. The five
limit tools preserve units and time windows and verify writes. Successful gateway mutations
were verified with fixtures. A licensed gateway was unavailable for a live success check.
