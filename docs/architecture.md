# SigNoz MCP Server — Architecture

## Request flow

```mermaid
flowchart TD
    S["Stdio"] --> M["Shared MCP catalog and handlers"]
    H["Stateless HTTP"] --> M
    M --> L["Local content · docs index, skills, app views"]
    M --> A["SigNoz API · one workspace per request"]
```

Both transports expose the same catalog. The tools a client sees depend on the
capabilities it declares. With the legacy handshake, stdio remembers the capabilities
from `initialize`. Over stateless HTTP, each request stands alone. A later request
cannot rely on an earlier `initialize`. [Modern clients](../README.md#mcp-protocol-compatibility)
can use `server/discover` and send capabilities with each request.

A stateless HTTP response cannot be resumed after a disconnect. The SDK cancels
modern calls when the connection closes. For legacy calls, the server cancels
read-only tools and their pending retries. It leaves writes to the SDK because
canceling a write cannot undo a change that already took effect.

## Workspace boundaries

Each request belongs to one workspace. A caller must never inherit another caller's
permissions, settings or results. Report access failures explicitly. An empty result
would tell the user there was no data when the server could not read it.

The API address, browser links and telemetry destination serve different purposes.
A [browser link](../README.md#browser-links-for-self-hosted-signoz) can fall back to
the workspace API address. Resolve it before a write so a failed lookup cannot make a
successful change look like a failure. If the telemetry destination is unknown, say so.
Guessing from a browser link could send data to the wrong service.

## Calls to SigNoz

Use the generated client for routes in the pinned OpenAPI spec. Derive types and
schemas from the spec where possible. Dashboard inputs need raw JSON Schema because
Go struct reflection cannot express the discriminated unions. Let SigNoz validate
its own rules. [Local copies](testing.md#one-behavior-one-layer) can reject
values the backend already accepts.

Legacy hand-written routes share the [API transport](../internal/client/doer.go) with
generated tool requests. The [route guardrail](../guardrails/upstream_routes_test.go)
checks literal paths on direct calls in `internal/client`. Review the HTTP method,
indirect calls and requests from other packages separately.

### Safe retries

Decide whether to retry based on what the operation does. A POST may only read data.
A write can succeed even if the client never receives its result. Repeating a whole
batch after one call fails could duplicate a successful write. Preserve completed
results and tell the caller when the outcome of a write is uncertain.

A client can reject a successful write if its cached schema rejects a new field.
Keep [published output schemas](mcp-best-practices.md#7-results-pagination-and-partial-success)
open while checking the full success contract on the server.

A gateway timeout can leave a range query running upstream. Return the timeout
to the caller because repeating the query could start a second expensive scan.

Check that the response contains the expected API data. A web page can return HTTP
200 even when the requested endpoint is unavailable.

### Query semantics

SigNoz resolves log and trace field names against workspace metadata. Guessing a field's
type can read the wrong attribute map and silently produce empty groups. Respect explicit
field prefixes. Metric grouping uses attribute context because resource and point labels
share one set and a bare name can select an intrinsic column.

The [bundled ClickHouse schemas](../RELEASE.md#signoz-test-target) describe collector
migrations. Only the connected instance knows which physical columns exist. Logical
field discovery cannot establish that a SQL name works. If a name fails, preserve the
backend error and suggest an equivalent query only if it keeps the measurement, time
range and filters. Never silently drop a condition or run a different query.

### Privacy

Keep personal data and secrets out of `searchContext`, diagnostics and examples.
A value a user is allowed to see in a tool result may persist in conversation history.
That permission does not extend to logs, traces or feedback reports. Treat error text
and URLs with the same care as tool arguments.

## Docs index

The website owns page URLs and publishes the Markdown. A second redirect list
can become stale when the website moves pages. Fetches read only the local index
and point the client back to search when a path is missing.

Website fragments and MCP heading IDs number repeated headings differently.
Resolve them separately so a client can open a section link and reuse the returned
ID without switching sections. Keep the original Markdown intact when it lacks
content so the client can distinguish the published text from recovery guidance.

## Docs index refresh

While the index is loading, ask the client to retry. An empty response would make
a temporary delay look like a search with no matches.

Keep the last good page when a fetch fails or its ETag disagrees with the manifest.
A missing manifest entry alone cannot delete a page still listed in the sitemap.
The [refresher](../internal/docs/refresh.go) records the manifest ETag only after
reconciliation so unresolved pages get another attempt.

## MCP Skills

[Skills](../README.md#skills-over-mcp) come from the embedded catalog. A skill and its
files share one revision. Their URIs change together so an old URI never silently
serves new content. This is a deliberate exception to
[RES-3](mcp-best-practices.md#6-resources-resource-templates-and-server-instructions).
If a skill URI becomes stale after an update, list skills again.

A client with its own copy of the skills can opt out. On HTTP that choice applies
only to the current request. Two clients in one workspace may have different local
installations.

## MCP Apps views

A tool links to an [embedded HTML view](../mcp-apps/README.md) through
`_meta.ui.resourceUri` and the flat `_meta["ui/resourceUri"]` for older hosts.
The host supplies the result to the view. The view draws that result without fetching
data again, so the user sees the same values as the model. Hosts cache HTML separately
from live results, so a changed page needs a new URI.

[Discovery](../README.md#mcp-apps) gives clients with confirmed Apps support
extra instructions. It hides drawing-only tools from clients that declare no support.
Unknown support keeps them visible. Tailor each response without changing the catalog
other clients see. Filtering happens after pagination, so even an empty page can
have a valid continuation cursor.

Keep the saved-panel query visible to every client. It is the only tool that runs a
panel with its dashboard variables. SigNoz can silently return no rows for a missing
variable. Reject unresolved required selections. Warn if a saved filter uses a variable
absent from the outgoing query, which can happen even for a declared but empty text field.

A host can mount a view on every call of a linked tool. Continue trace and thread
pagination through the data tool to avoid drawing each page. Declared support cannot
prove a view appeared, so results never claim one did. To avoid duplicate views,
the linked tools' descriptions tell the model to treat the view as shown unless the
result or the user says otherwise.
