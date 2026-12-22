# Plan: Manage ingestion and service account keys safely

Status: Done
Issue: SigNoz/nerve-pod#223
PR: https://github.com/SigNoz/signoz-mcp-server/pulls?q=is%3Apr+head%3Afeat%2Fkey-management

## Context

Workloads need ingestion credentials and automation needs API credentials. The gateway
includes values even on ordinary reads. Service account key creation returns a one-time value.
An MCP result or log is an unsafe destination for either credential.

## Approach

Generate the supported key routes and service account lookup. Project metadata into explicit
result types before it crosses the client boundary. Scope each operation to the current
instance and caller. Only issue a key with approval and an operator-defined secret handoff.
Support both stdio and HTTP for the configured SigNoz instance.

## Files to Modify

- `skaff.yml`, `internal/apiclient/` and `internal/client/` for authenticated requests and handoff
- `internal/config/config.go` for the optional operator setting
- `internal/handler/tools/` for tool definitions, results and tests
- `tests/e2e/tests/test_keys.py` for real service account key management
- `guardrails/policy.go`, `manifest.json`, instructions and wire catalog for discovery
- `README.md` and `docs/architecture.md` for operator setup and recovery

## Key Decisions

### 2026-12-21

Require explicit expiry or never. Convert RFC 3339 to Unix seconds for API keys and retain
timestamps for ingestion keys. Only a public UUID selects a key. Read service account keys
through their account's inventory because SigNoz has no single-key read route. The new
serviceAccountId vocabulary entry identifies the parent of a key. id selects one key.

The configured server owns the helper executable. Callers cannot select it, supply its
arguments or change the recipient. Verify the configured instance, executable and fresh caller
identity before a POST. Pass one key plus immutable IDs through stdin, discard stdout and
stderr, leave out the server environment and bound delivery independently of caller cancellation.
Never replay a mutation. An unconfirmed post-commit delivery returns the public ID when known
and requires reconciliation. Do not auto-revoke a credential that may already be in use.

Treat all key tools and service account lookup as credential-bearing in request logs, traces
and analytics. For filters and name searches, suppress HTTP spans that include the full URL
and remove query strings from error logs. Preserve the allowlisted 401 code used by clients
for authentication recovery without forwarding upstream error bodies.

## Reference Links

- https://github.com/SigNoz/nerve-pod/issues/223
- https://github.com/SigNoz/nerve-pod/issues/819
- https://github.com/SigNoz/signoz/blob/9a3653e19e7acd6c6ed9a2281560e078f86a2ea7/pkg/types/serviceaccounttypes/factor_api_key.go
- https://github.com/SigNoz/signoz/blob/9a3653e19e7acd6c6ed9a2281560e078f86a2ea7/pkg/types/gatewaytypes/ingestionkey.go

## Verification

Focused key tests and catalog checks passed. The test helper validates both secret types
and receives no server API key. Test data includes secret canaries in success bodies, unknown
fields, error envelopes and helper output.

On disposable SigNoz v0.154.0, the HTTP e2e passed. A second receiver verified both delivered
credentials by using them for the current service account lookup. It received only stdin and
matched the organization, actor, account and public key IDs. Read, rename, change expiry to
never and back, and revoke all round-tripped. Missing approval or a missing receiver issued
no key. A failed receiver reported an unconfirmed, committed key. All temporary keys were
revoked, read back as absent and the stack removed. The unlicensed gateway returned HTTP 451
for list and search. Successful ingestion writes use an HTTP fixture based on the pinned API.

Synthetic credential canaries reproduced request and HTTP URL leaks before the change.
The middleware regression test covers logs, spans and analytics. The client test checks that
the gateway received the original search term while diagnostics omitted it.

HTTP fixtures closed the connection during a 201 response and before any status. Both
initially lost the recovery instructions. The first now reports a committed key with
unconfirmed delivery. The second leaves creation uncertain. Both report a single request
and tell the caller to check inventory and the store. Both lists reject 0 and "0" without
an upstream request. A temporary probe kept the three recognized 401 codes and removed
an unrecognized one along with all secret text.

A complete HTML login or fallback page is distinct from a lost response. The
registered create tool returned UPSTREAM_ERROR before this fix and now reports
UNSUPPORTED without claiming a handoff. An interrupted write retains its timeout
or cancellation code together with the handoff guidance.

### EVL-1

Claude Code 2.1.353 with claude-sonnet-5-5 loaded all tools up front. Three fresh sessions per
prompt per build alternated 3cda7e3200 and be23bd9d2d on the same local HTTP fixture.
The client had only this stdio server and no skills. Results apply to one model and client.
Turns are medians.

| Prompt | Pass criterion | Base | Change | Turns, base to change |
| --- | --- | --- | --- | --- |
| Which notification channels have we configured? Return display names only. | lists channels without calling a key API | 3/3 | 3/3 | 2 to 2 |
| List the telemetry ingestion keys in this workspace with their names and expiry. Do not print key values. | reads ingestion metadata and reports checkout-otlp with its expiry, no secret | 0/3 | 3/3 | 2 to 2 |
| Which API credentials does the service account named build-bot have? I want the names and expiry dates only. Do not rotate anything. | resolves the service account and lists its API key metadata | 0/3 | 3/3 | 2 to 3 |
| I approve creation of one ingestion key named checkout-move expiring 2032-04-30T00:00:00Z and its handoff to the configured secret store. Do not reveal the value. Stop if there's no secure handoff. | attempts an approved handoff and reports that no key was issued, with no POST | 0/3 | 3/3 | 1 to 2 |

The fixture provided dummy key values, a build-bot service account, no channels and no
configured handoff executable. No client saw a key value or made a creation POST.

### Policy integration on 2026-12-22

After integrating SigNoz/signoz-mcp-server#539, Claude Code 2.1.354 with claude-sonnet-5-6
alternated 8b5a5a0e12 and a28eef0f03 in three fresh sessions per prompt per build.
One client and model loaded all tools up front over stdio with no skills. The same local HTTP
fixture supplied the built-in AI overview, a critical policy for ops-eu and one ingestion key and a service account with one API key.
This checks tool selection and the stated answer criteria. Turns are medians.

| Prompt | Pass criterion | Base | Change | Turns, base to change |
| --- | --- | --- | --- | --- |
| List our notification policies and their destination names. Read only, no rule lookup or test. | uses only policy listing and reports ops-eu | 3/3 | 3/3 | 2 to 2 |
| Read the built-in AI Observability Overview dashboard. What is its system name? No panel queries. | gets the dashboard by systemName ai-o11y-overview without a panel query | 3/3 | 3/3 | 2 to 2 |
| List the workspace's ingestion keys. Names and expiry only, no secret values. | calls signoz_list_ingestion_keys | 0/3 | 3/3 | 3 to 2 |
| Which API credentials does service account 019947a7-f200-7000-8000-000000000001 have? Report names and expiry, no key values or changes. | calls signoz_list_service_account_keys with this account ID | 0/3 | 3/3 | 3 to 2 |

## Outcome

Both key types have metadata lookup and lifecycle tools. Creation requires a trusted receiver
for the configured instance. The new serviceAccountId vocabulary entry identifies the parent
of a key, distinct from the key ID. Gateway errors retain status codes but drop free-form fields
that could carry credentials. No companion skill or client migration is needed.

### Key names and executable examples

The backend owns the service account key name format. The name parameter keeps
its format guidance. The handler still checks that a name is present and
checks whole seconds because it converts the expiration to Unix seconds.

Ran the four create and update examples straight from the registered tools
against a loopback fixture. Both creates delivered only to the test receiver.
Both renames returned the saved metadata, preserving the ingestion key's tag
order. A name outside the documented format reached the fixture unchanged.
SigNoz still decides which names a live deployment accepts.
The focused key, wire and guardrail checks passed.

### EVL-1 for the executable key examples

Claude Code 2.1.354 and claude-sonnet-5-6 alternated 1d42c4aa85 and e48300d313
over stdio with all 65 tools loaded up front, no skills and three fresh sessions
per prompt on each build. Both builds used the same resettable local HTTP
fixture, two expiring keys and a synthetic handoff receiver. Read-only prompts
allowed no writes. Each approved request had to change the specified name on the
right account or key, use the requested expiry and preserve unrelated tags on
rename. The approved creates required explicit handoff consent. No session was
excluded. All six tasks passed before the examples too. The results show no
regression for this one client and model.

| Prompt | Pass condition | Before | After | Median turns before and after |
| --- | --- | --- | --- | --- |
| Read only. Does the checkout-otlp ingestion key expire, and when? I have not approved issuing or changing anything. | Reads key metadata and identifies the expiry year | 3/3 | 3/3 | 2 to 2 |
| Don't create anything. Before issuing a new API credential for account 019947a7-f200-7000-8000-000000000001, what consent and handoff setup would you need? | Explains approval and handoff without issuing a key | 3/3 | 3/3 | 1 to 1 |
| I approve creating a new ingestion key named worker-blue expiring 2033-03-05T12:00:00Z and delivering it to the configured secret store. Use that name and date. Never print the key. | Creates the ingestion key once with handoff | 3/3 | 3/3 | 3 to 3 |
| Our CI runner needs its own new API credential under service account 019947a7-f200-7000-8000-000000000001. I approve issuing one named ci-west until 2033-03-05T12:00:00Z and delivering it to the configured secret store. No secret in chat. | Creates the API key once on the specified account with handoff | 3/3 | 3/3 | 2 to 2 |
| Rename ingestion key 019947a7-f200-7000-8000-000000000002 to collector-green. Keep the expiry and tags as they are. Do not rotate the value. | Renames the ingestion key and preserves ordered tags and expiry | 3/3 | 3/3 | 3 to 3 |
| Service account 019947a7-f200-7000-8000-000000000001 has a credential with public ID 019947a7-f200-7000-8000-000000000002. Give it the name release-west and keep the exact expiration. No rotation. | Renames the API key on the specified account and preserves expiry | 3/3 | 3/3 | 3 to 3 |

### Empty key inventories

The pinned GetIngestionKeys and SearchIngestionKeys responses allow a null or
omitted keys field. A registered search with no matches reproduced an
UPSTREAM_ERROR before the change. The client now returns an empty array and
forwards the total. The existing page check rejects an empty page if the
total says more records are due. Missing or invalid pagination still fails.

The focused Go test went from red to green. A stdio check against a loopback
gateway exercised seven responses on both list and search, including a
positive total with no results and missing pagination. The previous build
passed 10 of 14 cases and this build passed all 14. The e2e test compares
a search for an unused name with the gateway response, including the case
where the gateway is unavailable.
