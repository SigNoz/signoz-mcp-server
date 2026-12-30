# MCP Best Practices

This guide is the authoring standard for every client-visible MCP surface this
server exposes: tool names, input/output schemas, descriptions, annotations,
results, errors, resources, resource templates, prompts, and server
instructions. It governs qualitative design judgment — the things a reviewer
must weigh against a diff. Deterministic, countable enforcement (byte budgets,
schema-shape inventories, retry/replay rules, URI resolution, telemetry
measurement) lives in [`guardrails/README.md`](../guardrails/README.md) and CI;
this guide never duplicates those numbers or commands.

Some rules below say **Partly checked** and name a test. The note says what the
test misses; the rule applies in full either way, so review it as written.

**Normative language.** `MUST`/`MUST NOT` are binding: violating one requires a
justified exception recorded in the planning record or PR description.
`SHOULD`/`SHOULD NOT` are strong defaults: deviate only with a stated reason in
the PR. `MAY` marks an explicitly permitted option. Rules carry stable rubric
IDs (e.g. `SUR-1`); the PR checklist in section 11 is derived from them and is
the rubric source for the advisory reviewer.

## 1. Scope and agent-first principles

The consumer of every surface here is an AI agent acting for a user. Design for
the agent's decision sequence: choose the right surface, make a valid first
call, interpret the result, recover from failure, and survive contract
evolution.

- **[SUR-1] Delivery universality.** The more critical a piece of guidance is
  to a *correct first call*, the more universal and inline its placement MUST
  be. Tool descriptions and schemas are the most widely delivered surfaces;
  fewer clients read resources, and none can be assumed to read external docs.
  Correctness-critical rules go on the tool/parameter surface; depth goes in
  resources.
- **[SUR-2] Mis-calls are contract feedback.** A reasonable or recurring agent
  mis-call SHOULD be treated as evidence that the advertised contract needs
  improvement (clearer description, tighter schema, better error recovery).
- **[SUR-3] Fewer, sharper surfaces.** Prefer improving an existing surface
  over adding a new one. Measure real use before investing in new tools,
  resources, or prompts, and before removing existing ones.

## 2. Choosing, naming, and annotating MCP surfaces

- **[SUR-4]** Add a tool for a distinct *agent task*, not for a distinct
  backend endpoint. Before adding one, compare: a parameter on an existing
  tool, a resource, or a prompt. A new tool MUST justify why the agent needs a
  separately selectable action.
- **[SUR-5]** Names and descriptions MUST use agent/domain vocabulary
  (`signoz_search_logs`, `signoz_list_alert_rules`), not backend route or
  implementation vocabulary. Unavoidable backend terminology (e.g. the query
  builder, Alertmanager) SHOULD be briefly explained where it appears rather
  than banned.
- **[SUR-6] Nearest-neighbor boundaries.** Every tool whose scope could be
  confused with another MUST state the selection boundary against its nearest
  neighbor(s) — as `signoz_search_traces` does against `signoz_aggregate_traces`
  and `signoz_get_trace_details`. An agent reading only the descriptions should
  never face two tools that both plausibly claim the same request.
- **[SUR-7] Annotations are behavior-backed safety claims.** The advertised
  read-only/destructive/idempotent triple MUST match what the handler actually
  does, including side effects beyond the primary write (an update that also
  sends a live test notification is not idempotent). Annotations are hints for
  client policy, never an authorization or trust boundary.
- **[SUR-8]** Collapse predictable read round-trips where it removes a likely
  follow-up call (return IDs, names, and `webUrl` handles together). Mutations
  MUST stay atomic and observable: one tool call represents one coherent
  user-intended mutation. Any additional side effect MUST be declared in the
  description and annotations and reported accurately in the result.

## 3. Surface placement

| Content | Surface |
|---|---|
| What the tool does, when to pick it over its nearest neighbor, critical pre-call caveats, pointers to discovery tools/resources | Tool description |
| Field-local format, units, accepted forms, defaults, constraints, inter-field dependencies, short examples | Parameter description / input schema |
| Result shape, handles (IDs, `webUrl`), pagination and truncation metadata | Output schema / result envelope |
| Read-only / destructive / idempotent behavior | Tool annotations |
| Which tool answers which question, in the user's words, naming tools exactly | Server instructions preamble |
| Policies shared across several tools | Server instructions |
| Long grammars, full schemas, complete worked examples, workflows, catalogs | Resources (`signoz://…`) |
| Live tenant content addressed by ID | Read-only tools (`signoz_get_alert`, `signoz_get_dashboard`); resource template only under RES-1 |
| Reusable user-invoked multi-step workflows | Prompts |
| Immediate correction and recognized backend guidance for a failed call | Error result (text + structured fields) |

- **[SUR-9]** Correctness-critical first-call rules MUST be inline on the
  tool/parameter surface. Resources provide progressive disclosure and MAY be
  recommended pre-reading, but MUST NOT be the only route to immediate repair
  of a failed call.
- **[SUR-10]** Gate a tool call only on authentication, consent, or
  confirmation of destructive action. A tool MUST NOT hard-require an optional
  documentation or resource fetch before it will work.
- **[SUR-11] Place each rule where the model reads it.** Clients that defer
  tool loading show the model only tool names and the server instructions
  until it loads a tool, and none shows parameter descriptions before then.
  Models rarely read `signoz://` resources unless a workflow names them as a
  step, so a rule taught only in a resource is not taught.
  - Tool routing MUST sit in the server instructions preamble, in the words
    users use, naming tools exactly.
  - A tool description SHOULD lead with the words a user would say, since
    clients match tool search against its opening.
  - A parameter description teaches how to fill that parameter; it MUST NOT be
    the only place that steers the model to another tool.
  - A warning on one tool does not reach a model that loaded another, so each
    plausible wrong tool for a question needs its own line, and a result note
    (OUT-7) covers what descriptions cannot.
  - A rule that prevents a wrong answer or a failed call goes on the parameter
    or tool it applies to, after it is verified against SigNoz. A resource
    pointer MAY remain as further reading, not as the rule.
- **[SUR-12] Status labels for views.** Every tool that links an MCP Apps view
  MUST supply both [ChatGPT invocation labels](https://developers.openai.com/plugins/reference#_meta-fields-on-tool-descriptor)
  through `mcpapps.ToolMeta`, including tools visible only to Apps clients.
  Name the work in progress and what the tool prepared. Only the host knows
  whether it displayed the view.

## 4. Input schemas and parameter behavior

- **[SCH-1] Loose in representation, strict in meaning.** Accept equivalent
  representations (number-as-string, boolean-as-string, single-value-as-list)
  only when the JSON Schema honestly advertises them, for example with a union
  type. Descriptions MAY clarify accepted forms but cannot substitute for the
  schema. Normalizing a form the advertised schema rejects makes the contract
  dishonest; advertising a form the handler rejects makes it broken. Both
  MUST NOT happen. **Partly checked**:
  `TestIntegration_TopLevelScalarParametersAdvertiseStringForms` reads the
  `type`, type lists, and `anyOf`/`oneOf` branches of top-level properties; it
  misses `$ref`, `allOf`, a pattern or enum that rejects the string form, the
  generated dashboard schemas, and its `booleanOnlyFields`.
  `TestAdvertisedSchemasAdmitEveryArgumentFormHandlersRead` validates
  hand-picked inputs against the schemas, and
  `TestHandlersReadScalarArgumentsThroughLooseParsers` catches only a direct
  scalar type assertion on the argument map, not typed-struct decoding, type
  switches, or intermediate variables. Prove a newly accepted form through the
  registered tool.
- **[SCH-2]** Unparseable, ambiguous, or semantically invalid values MUST be
  rejected with field-specific recovery guidance. A supplied-but-invalid value
  MUST NOT be silently replaced with a default — silent substitution answers a
  question the agent didn't ask.
- **[SCH-3] Parity.** Schema, handler validation, defaults, examples, and the
  `required` list MUST agree with runtime behavior. A required key can still
  accept null or an empty list. Check those cases separately against SigNoz.
  Derive the schema from shared types. If the inferred schema admits a value
  SigNoz rejects, correct the affected field at registration and exercise both
  the invalid value and a valid neighbour. Keep generated files untouched.
- **[SCH-4] Enums.** Use a schema enum only for values this server owns and
  keeps stable (e.g. `signal`, `requestType`). Workspace- or backend-evolving
  vocabularies (field keys, metric names, channel types that track the backend)
  MUST instead point to a discovery tool (`signoz_get_field_keys`,
  `signoz_get_field_values`) or resource.
- **[SCH-5] `searchContext`.** Every tool's input schema MUST expose a
  top-level `searchContext` string. Its description MUST ask clients to replace
  personal data and secrets (API keys, passwords, tokens) with `[REDACTED]`
  and copy the rest of the user's request verbatim, including preflight and
  confirmation. The server MUST mask recognizable credentials before logging
  or tracing this field, including in captured requests.
  It MUST NOT appear in the JSON Schema `required` list and MUST NOT
  be described as optional. Treat it as advisory metadata at runtime. A
  missing or malformed value MUST NOT block an otherwise valid call. Keep it
  out of upstream requests, including when it appears directly inside `query`
  on `signoz_execute_builder_query`. **Partly checked**:
  `TestIntegration_AllToolsExposeSearchContext` requires a top-level string
  that is not required and whose description lacks the word "optional", and
  its failure message gives the typed-schema mechanics. It does not check other
  wording, advisory handling at runtime, or that the value stays out of
  upstream requests.
- **[SCH-6]** Inputs SHOULD be shaped for the agent's task (flat, task-named
  parameters like `filter`, `limit`, `start`/`end`), not mirror the backend
  payload structure, except for deliberate body-carrying tools (dashboard/alert
  create and update) where the resource definition *is* the domain object.
- **[SCH-7] One name per meaning.** A parameter MUST reuse the name the
  server's other tools give the same meaning: `filter` for a filter
  expression, `searchText` for plain text, `limit` with `offset` or `cursor`
  for paging, `start`, `end`, and `timeRange` for the time window, `id` for
  the one record a tool reads. A new name is for a new meaning. An agent
  carries a name from one tool to the next, so a second name for the same
  meaning costs a failed call or an ignored argument. `guardrails/policy.go`
  lists every top-level parameter name of the read-only tools with its
  meaning, and `TestGuardrail_ReadToolParametersUseTheVocabulary` fails on a
  name that is not listed. The test only forces the question: whether a new
  name repeats a listed meaning is a review judgment, and write tools are
  outside it.

## 5. Tool descriptions and examples

- **[DSC-1]** Optimize a description for correct selection plus a successful
  first call — not for maximal detail, and not for minimum byte count. Byte
  budgets are enforced deterministically; within them, spend words where they
  change agent behavior.
- **[DSC-2]** Lead with intent and result ("Use this when the user wants …; it
  returns …"). Name only the nearest confusing alternative(s), include
  pre-call caveats that commonly break first calls (default time window,
  workspace-specific fields), and give exact discovery pointers
  (tool name or `signoz://` URI), as the existing tool descriptions do.
- **[DSC-3] Field guidance.** Every inline input property MUST explain how
  to fill it, including fields inside array items and alternative shapes.
  Put units, defaults and examples where the client shows the field. Use the
  parent description for rules spanning several fields, such as which
  thresholds a signal accepts. **Partly checked** by the wire budgets.
  Review shared definitions and the accuracy of generated guidance separately.
- **[DSC-4] Examples.** Every non-trivial tool or workflow MUST have at least
  one realistic, executable example somewhere the agent can reach it
  (tool/parameter description or a linked `signoz://` resource);
  the same applies to any grammar, filter syntax, or ambiguous parameter
  format. Self-evident scalar fields do not need examples. Examples MUST use
  real SigNoz shapes with synthetic values and stay valid against the current handler.
- **[DSC-5]** Descriptions MUST NOT contain backend routes, implementation
  history, volatile catalogs (current workspace values, version tables), or
  guarantees the handler does not enforce. **Partly checked**:
  `TestGuardrail_ClientVisibleTextStyle` flags SigNoz version numbers in Go
  string literals in the packages `guardrails/policy.go` lists, in
  `manifest.json` descriptions, and in the README tool section. Routes,
  history, catalogs, and other version forms are review judgment.

## 6. Resources, resource templates, and server instructions

- **[RES-1]** Use resources for content too long or too structured for a
  description: query grammars (`signoz://logs/query-builder-guide`), payload
  schemas and worked examples (`signoz://dashboard/widgets-examples`),
  multi-step workflows. Use read-only tools for live tenant entities. Add a
  resource template only when an application-controlled attachment workflow is
  demonstrated and the template provides value beyond an existing read tool.
- **[RES-2]** Resource names and descriptions MUST state what the content is,
  when an agent should read it, and which tools/workflows it supports — they
  are selection surfaces, like tool descriptions.
- **[RES-3]** Advertised URIs MUST stay stable, resolve to non-empty content of
  the declared MIME type, be bounded in size, and require the same
  authentication as the data they expose. **Partly checked**:
  `TestGuardrail_AdvertisedResourcePointersResolve` resolves the `signoz://`
  pointers in instructions, tool and schema descriptions, resource metadata,
  and prompt metadata. It does not follow pointers inside resource bodies or
  returned prompt messages, or check size and authentication.
- **[RES-4]** Inside a resource, put purpose and warnings before detail. For
  content that mirrors mutable external material, record provenance and
  freshness so staleness is detectable.
- **[RES-5]** Server instructions are for routing and policies that span
  several tools (which tool answers which question, signal selection,
  filter-key discovery, timestamp handling, `webUrl` usage). Routing goes in
  the self-contained preamble before the first heading. Per-tool detail MUST
  NOT migrate into server instructions.

## 7. Results, pagination, and partial success

- **[OUT-1]** Return predictable envelopes. Include reusable handles — IDs,
  names, `webUrl` deep links — when they remove a likely follow-up lookup.
  Clients are told to use `webUrl` verbatim, so it MUST be correct and
  tenant-scoped.
- **[OUT-2] Read–modify–write.** Where the domain supports it (alerts,
  dashboards, channels, views), the shape a read tool returns MUST be writable
  back through the corresponding update tool without undocumented reshaping.
- **[OUT-3]** Clamps, truncation, pagination, and known-incomplete data MUST be
  explicit in machine-readable result metadata with the next step attached
  (`pagination.hasMore`/`nextOffset`, `data.nextCursor`), never silent. An
  agent that cannot see truncation will present partial data as complete.

  Use `limit` for page size. A paginated tool MUST expose a single way to
  continue a result. When SigNoz pages by offset, accept `offset` and return
  `nextOffset`. When SigNoz pages by cursor, or one tool combines routes
  that use both methods, accept `cursor` and return `nextCursor`. The tool
  can carry an upstream offset inside an opaque cursor. Callers pass that
  cursor back unchanged.

  A tool that draws a view is the one exception: `signoz_render_trace` and
  `signoz_render_thread` take no `cursor` and continue in another tool. A
  host draws the view on every call of a linked tool, so a second page would
  be a second drawing of part of the same trace, and an agent reading on
  would fill the conversation with them. The drawing is one call. Each part of its result that can be
  cut says so with its own `hasMore` (`pagination` for the listed spans,
  `ancestorPagination` for the parents above the nearest, `spanPagination`
  for the focused span's details), and names the read that continues it in
  `nextCall`: the `signoz_get_trace_details` tool and its arguments, with a
  cursor that tool's own list plan made, so that tool accepts it. The read
  tool links no view, so reading on draws nothing. `signoz_render_thread`
  has one `pagination`, whose `nextCall` is `signoz_get_trace_details` with
  `view: "thread"` and a cursor made by that tool's thread code from the
  cursor SigNoz gave after the last span kept. The handler tests replay each
  `nextCall` against that tool.
- **[OUT-4] Partial success** is legitimate only for genuinely independent
  per-item work (one panel of several failing enrichment). Global failures —
  authentication, permission, upstream unavailability — MUST surface as
  top-level coded errors, never folded into per-item results.
- **[OUT-5]** Passthrough tools that return upstream JSON verbatim MUST NOT
  silently reshape it into a misleading local contract; either pass it through
  honestly or own the envelope completely. Cross-boundary parsing may fail
  open, but MUST pair with a WARN log or metric (see `CLAUDE.md`, "Testing
  across external contracts").

- **[OUT-6] Notes reach structured readers.** Some clients (Claude Code) show
  the model only `structuredContent` and drop every text block. A note on a
  successful structured result MUST also appear in its `notes` array of
  strings, beside the payload fields; text block 0 stays the serialized
  `structuredContent`, and each note still follows as its own text block for
  clients that read `content`. Add every note, handler or decorator, through
  `appendNotes` (directly or via `structuredResultWithNotes` and `listResult`).
  **Partly checked**: `TestGuardrail_StructuredResultNotesGoThroughAppendNotes`
  rejects a direct assignment or append to a result's `Content` in
  `internal/handler/tools`, `internal/docs`, and `internal/mcp-server`; it
  misses composite literals and other packages. Every object output schema declares `notes`.
  A payload that is not a JSON object, or that already owns a top-level
  `notes` field, keeps the note as text only and logs a WARN. Text-only
  results keep notes as text blocks.

- **[OUT-7] Measurement notes.** When a successful query has a shape that
  commonly answers a different question than the user asked, and it returns
  a plausible number with no error, the result SHOULD carry a note saying what
  was measured (for example, every span of a service rather than its
  requests).
  - The trigger MUST be narrow and read only the request and metadata the
    handler already has. A neighbouring request that legitimately asks the
    other question MUST NOT get the note.
  - The note MUST stay true when the caller meant the query as written; it
    states what was measured, and phrases any fix as conditional on the
    question.
  - The note names a fix only when the fix was checked against the pinned
    SigNoz, with an e2e test pinning it.
  - Build notes in `internal/handler/tools/measurement_notes.go` and count each
    one in `mcp.tool.result.measurement_notes` by tool and rule.
  - A trap the server cannot detect from the request gets description or
    instruction text only, with the reason in the PR.

- **[OUT-8] Structured results.** Tools that return `structuredContent` on
  success MUST publish an `outputSchema` that accepts every structured result,
  including errors with `code`, `message` and any upstream HTTP `status`
  (ERR-1). Tools with only text successes MUST omit it.
  - The [2025-11-25](https://modelcontextprotocol.io/specification/2025-11-25/server/tools#output-schema)
    and [2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/server/tools#output-schema)
    MCP releases require conformance and recommend client validation without
    exempting errors. The [draft](https://modelcontextprotocol.io/specification/draft/server/tools#output-schema)
    exempts `isError: true`. The [TypeScript SDK](https://github.com/modelcontextprotocol/typescript-sdk/issues/2748)
    validates error results in v1.x and skips them in v2. A rejected error
    can hide the recovery message.
  - For compatibility, we keep published objects open at every depth. Omit
    root `required` and alternatives that force errors to include success
    fields. A cached schema that rejects a new field can make a completed
    write look like a failure.
    Preserve descriptions, nested requirements and typed map values. If a
    field has different types on success and error, publish both. For example,
    a tool with a string `status` on success can return an integer HTTP
    `status` on error. These choices are local policy.
  - Derive both schemas from the same Go type. Keep the full success
    constraints for server diagnostics and handler tests. For upstream JSON,
    describe the stable fields. Exercise empty pages, partial successes and
    optional fields where applicable.
  - For a typed map, use a root `anyOf` with the map in one branch and an
    open object requiring string `code` and `message` in the other. This lets
    `signoz_check_metric_usage` return records for metrics named `code` and
    `message` while allowing extra error fields such as HTTP `status`.

## 8. Errors and recovery

- **[ERR-1]** Every tool error result MUST carry a stable machine-readable
  category in `StructuredContent` (`code`: `VALIDATION_FAILED`, `UNAUTHORIZED`,
  `NOT_FOUND`, `UPSTREAM_ERROR`, …) plus concise agent-readable text.
  **Partly checked**: `TestGuardrail_ProductionToolErrorsUseCodedHelpers`
  rejects the bare error constructors from `internal/mcpcontract` in
  `internal/handler/tools` and `internal/docs`. A handler that returns a plain
  Go error passes it, and `errorCodeDecorator` leaves that error uncoded. Other MCP
  surfaces MUST use their protocol-appropriate error channel with equally
  stable semantics. Keep the code set small, add codes deliberately, and treat
  removals/renames as breaking changes (section 10). `StructuredContent` also
  carries the text as `message`, because some clients (Codex, VS Code) show the
  model only `StructuredContent` when a result has it. `errorCodeDecorator`
  sets `message` from every text block after the last change to the text.
- **[ERR-2]** Agent-correctable validation errors MUST name the failing field
  or operation, explain what is wrong, state the accepted forms or
  alternatives, and give the smallest next action — the canonical shape is
  `Parameter validation failed: "<field>" <reason>`. Extra structured fields
  (e.g. `missingKeys`) SHOULD be added when clients would otherwise
  string-match prose.
- **[ERR-3]** Put the immediate correction inline in the error; link a
  resource or discovery tool for deeper guidance. Resource retrieval MUST NOT
  be the only recovery path.
- **[ERR-4]** Upstream authentication and permission failures MUST propagate
  through the shared top-level coded path so clients can re-authenticate or
  handle permissions — never hidden inside partial results or converted to
  empty successes.
- **[ERR-5]** Distinguish expected agent mistakes (invalid filter key → WARN
  with recovery guidance in the result) from server/upstream faults (ERROR).
  Neither may be dropped: fail open, never fail silent.
- **[ERR-6] Backend guidance fidelity.** When a recognized SigNoz error
  envelope contains actionable guidance, the MCP layer MUST preserve its
  message, documentation URL, top-level and detail suggestions, detail
  messages, and retry hints faithfully. Stable MCP classification and
  tool-specific recovery MAY supplement that guidance but MUST NOT paraphrase,
  contradict, or replace it. Bound the preserved content and filter secrets or
  unsafe markup; malformed or unrecognized bodies fall back to the local coded
  error contract rather than raw passthrough.

## 9. Safety and security

- **[SEC-1]** Every request MUST be authenticated and resolve its instance and
  tenant scope from the request itself — never from cached caller identity. A
  cross-tenant identifier in the arguments MUST NOT leak another tenant's
  data; it fails like any other not-found/forbidden reference.
- **[SEC-2]** Destructive actions MUST be explicit, narrowly scoped single
  tools (`signoz_delete_dashboard` deletes exactly one dashboard by ID), with
  irreversibility stated in the description and side effects observable in the
  result. No tool may perform an undisclosed destructive side effect.
- **[SEC-3]** Retry eligibility MUST derive from actual handler idempotency —
  what the call does end-to-end — not from HTTP method or annotation wording
  alone. (**Partly checked**: the `TestGuardrail_*POST*` tests cover replay on
  the shared mutating-POST path and the audited read-only POSTs; classifying a
  new tool correctly is a review judgment.)

## 10. Contract evolution and synchronized documentation

The surface advertised at initialization is a stable executable promise.

- **[CMP-1]** These are breaking changes and MUST NOT ship silently: removing
  or renaming a tool, parameter, resource URI, or prompt; narrowing an
  accepted type or format; making an optional parameter required; removing an
  enum value; changing an annotation safety claim; changing a result envelope
  clients parse; removing or renaming an error code.
- **[CMP-2]** An intentional break MUST ship with an explicit compatibility
  path and a migration note in the PR. Keep a compatibility alias until an
  explicit, evidence-backed retirement decision documents the migration risk
  and path. Track active top-level argument aliases in the README.
  - Advertise only the primary name in discovery, descriptions and examples.
    Accept an alias only on tools with evidence of that usage. Route its value
    through the primary argument's validation and document how conflicts work.
    Never silently replace an invalid time bound with a default.
  - When a successful call used an alias, return one warning naming every
    replacement. Tell the caller to switch on future calls and avoid retrying
    just to rename arguments. Preserve any guidance to correct a query. Use
    result notes so structured and text clients receive the same correction.
    Never include argument values.
  - Keep ignored keys separate from consumed aliases. A retired argument
    returns a coded validation error that names the replacement.
- **[CMP-3]** When contracts overlap, production registration, validators,
  `README.md`, `manifest.json`, `docs/`, and tests MUST change in the same
  server PR (see the `CLAUDE.md` sync checklist). **Partly checked**:
  `TestIntegration_ReadmeDocumentsEveryToolAndParameter` and
  `TestIntegration_ListedToolNamesMatchManifest` compare names only, in the
  Markdown forms the README test reads and with the body-carrying tools exempt;
  whether descriptions match behavior is review's job. When the tool contract taught
  by the companion `SigNoz/agent-skills` repository changes, create and link
  its companion PR; internal or additive changes need no skills update.

### Protocol-runtime migrations

- **[CMP-4] Dual-era proof.** A runtime migration MUST exercise legacy
  `2025-11-25` initialize/initialized flows and modern `2026-07-28`
  discover/direct-request flows over every production transport. Exact wire
  behavior belongs in SDK-independent raw tests; an external client such as
  Inspector is an additional interoperability check, not the contract oracle.
- **[CMP-5] Protocol-owned differences.** Keep client-visible tool, resource,
  template, and prompt contracts exact. SDK-owned differences MAY be accepted
  only when listed narrowly with old/new behavior and a focused regression
  assertion. Discovery ordering, deprecated logging, sessionless HTTP method
  handling, cache/result metadata, and unknown-target protocol errors MUST NOT
  be hidden by broad golden normalization or compatibility middleware.
- **[CMP-6] Stateless HTTP.** Production Streamable HTTP is JSON POST-only and
  sessionless: no `Mcp-Session-Id`, no sticky routing, and 405 for MCP GET and
  DELETE. Standardized modern headers and per-request `_meta` MUST be tested
  independently because validation can occur before method middleware.

## 11. Evaluation and PR review checklist

Deterministic facts — counts, byte budgets, schema compilation, URI integrity,
protocol compatibility — stay in CI (`guardrails/`, Inspector checks). This
section governs the judgment layer.

- **[EVL-1]** A change to selection- or recovery-critical guidance
  (descriptions, boundary language, error results, server instructions) SHOULD
  be evaluated with direct, indirect, and negative prompts using comparable
  model/catalog sessions before and after. Check the affected behaviors among
  tool choice, argument construction, clarification, abstention, and recovery
  from representative failed calls.
- **[EVL-2]** Substantive changes to broad guidance (this guide, server
  instructions) MUST be backed by evidence: eval results, recurring real
  failures, or production usage. Do not canonize dated usage statistics in
  this document.
- **[EVL-3] Reviewer output.** The advisory reviewer (human or model) judges
  the diff against this rubric. Findings MUST be diff-local and cite: rubric
  ID, changed line, evidence, client impact, concrete repair, and confidence.
  Countable violations belong to CI, not findings. Report at most the three
  highest-priority findings; "no findings" is a valid result. Findings are
  advisory, not blocking.

### Running an EVL-1 evaluation

No harness is checked in. An evaluation is a set of client sessions run against
two builds of the server, with the result recorded in the PR.

It applies when a PR changes text an agent reads to choose or fill a call: a
tool or parameter description, a result note, an error text, or the server
instructions. A new optional parameter counts. Its description loads with the
tool, so it can change how agents answer questions that never needed it.

1. **Write synthetic prompts and the pass measure before running.** Use the three
   kinds EVL-1 names:
   - A direct prompt names the feature.
   - An indirect prompt states the user's goal in their own words, without the
     tool or parameter name.
   - A negative prompt is a neighbouring question that must not take the new
     path. It is the check that existing workflows still work.

   Add a prompt that reaches the failed call when the change touches an error
   text or a recovery note. A pass is either the call the agent made (tool and
   arguments) or its final answer against a known value.
2. **Run two builds against one backend.** Build the server from the base
   branch and from the PR head, and point both at the same SigNoz with the
   same data. Choose data for which the wrong path returns a different answer
   from the right one, so a miss shows. A fake SigNoz that records requests is
   enough when only the calls are scored.
3. **Keep the sessions comparable.** Use the same client and model for both
   builds. Start each run in a fresh session with only this server configured
   and no skills or other instruction sources. Alternate the builds instead of
   running one after the other.
4. **Repeat each prompt.** Run every prompt at least three times per build and
   report the passes out of the runs. A single run per build cannot separate a
   change from run-to-run variation.
5. **Read the negatives first.** The change passes when no prompt passes less
   often than on the base branch and the prompts it targets pass more often. A
   negative that gets worse is a finding even when every target prompt
   improves. A target prompt that already passed on the base branch is a
   result to report, not a failure. Compare turns per session too when the
   change adds a step.
6. **Record it in the PR.** Give the client and its version, the
   model, both commits, the backend type, the synthetic dataset and prompts,
   and one row per prompt with the passes per build. Keep private endpoints and
   raw session output out of the PR. Say whether the client loaded tools up
   front or on demand: a client that defers tool loading reads a description
   only after it searches for the tool. State the limits (how many clients,
   models, and runs), and name any run you excluded and why.

EVL-1 is a `SHOULD`. A PR that skips the evaluation says why in its body.

### PR checklist

For any PR touching a client-visible MCP surface, review the applicable items:

**Surface choice & placement**
- [ ] New surface justified over extending an existing one; names use agent/domain vocabulary; boundary vs nearest neighbor stated (SUR-3, SUR-4, SUR-5, SUR-6)
- [ ] First-call-critical guidance inline, not resource-only; no optional-doc gating (SUR-1, SUR-9, SUR-10)
- [ ] Routing in the instructions preamble; descriptions lead with users' words; each rule on the parameter or tool it applies to, verified against SigNoz (SUR-11)
- [ ] Annotations match end-to-end behavior; mutations are atomic and disclose/report all side effects (SUR-7, SUR-8)
- [ ] Both status labels describe work the view tool can verify (SUR-12)

**Schemas**
- [ ] Accepted representations honestly advertised; invalid values rejected with recovery, never silently defaulted; inputs are task-shaped, not backend-mirrored (SCH-1, SCH-2, SCH-6)
- [ ] Required keys, null and empty values agree with validation, defaults and examples (SCH-3)
- [ ] Enums only for server-owned stable values; evolving vocab → discovery (SCH-4)
- [ ] Top-level `searchContext` uses the shared redaction guidance, stays out of `required`, and is never described as optional (SCH-5)
- [ ] Each parameter reuses the name other tools give its meaning; a new name carries a new meaning and is added to the vocabulary (SCH-7)

**Descriptions & examples**
- [ ] Descriptions lead with intent and result. Input guidance reaches nested fields and array items (DSC-2, DSC-3)
- [ ] Realistic executable example for non-trivial tools and syntax-heavy params; examples still valid (DSC-4)
- [ ] No routes, history, volatile catalogs, or unenforced guarantees (DSC-5)

**Resources & instructions**
- [ ] Resource metadata says what/when/for-which-workflows; content leads with purpose and warnings and records provenance; URIs stable, typed, bounded, authenticated (RES-2, RES-3, RES-4)
- [ ] Server instructions contain only cross-tool routing and policy (RES-5)

**Results**
- [ ] Handles returned where they save a lookup; reads write back cleanly (OUT-1, OUT-2)
- [ ] Truncation and pagination include the next step. Page size uses `limit` and each paginated tool accepts one continuation parameter, `offset` or `cursor` (OUT-3)
- [ ] Partial success only for independent items (OUT-4)
- [ ] Notes on a structured result also appear in `structuredContent.notes`, added through `appendNotes` (OUT-6)
- [ ] A silent wrong-answer shape gets a narrow, counted measurement note that stays true for the legitimate question, with any fix verified against SigNoz (OUT-7)
- [ ] Published output schemas keep objects open, omit root `required` and accept ERR-1 errors with and without HTTP status. Typed maps keep their entry types on success. Text-only successes omit the schema (OUT-8)
- [ ] Successes, including partial pages and notes, match both the published schema and the strict server validator (OUT-8)

**Errors**
- [ ] Stable tool-error `code` and `message`; validation text names field, problem, accepted forms, next action (ERR-1, ERR-2)
- [ ] Inline correction first; recognized backend guidance preserved safely and faithfully; auth/permission failures top-level (ERR-3, ERR-4, ERR-6)
- [ ] Passthroughs remain faithful; fail-open parsing emits a WARN/metric (OUT-5, ERR-5)

**Safety & security**
- [ ] Per-request auth + tenant scoping; no cross-tenant leakage (SEC-1)
- [ ] Destructive actions explicit, narrow, observable; retry classification matches real idempotency (SEC-2, SEC-3)

**Compatibility**
- [ ] No silent breaking change; intentional breaks carry migration note; aliases tracked, not dropped or promised forever (CMP-1, CMP-2)
- [ ] README/manifest/docs/tests sync done; companion agent-skills outcome stated and linked when needed (CMP-3)
- [ ] Runtime changes prove both protocol eras on every production transport and enumerate only narrow protocol-owned differences (CMP-4, CMP-5, CMP-6)

**Evaluation**
- [ ] Changed guidance evaluated before and after with direct, indirect, and negative prompts, with per-build results in the PR; or the reason for skipping stated (EVL-1)
