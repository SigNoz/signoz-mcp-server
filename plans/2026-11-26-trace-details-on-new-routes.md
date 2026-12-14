# Plan: Trace details on the new trace routes

Status: Done
Issue: SigNoz/nerve-pod#651
PR: SigNoz/signoz-mcp-server#487

## Context

`signoz_get_trace_details` returns every span of a trace in one result, up to 1,000. In the
assistant's usage 39% of its results were too large for the client and were saved to a file, and a
trace over 1,000 spans is read without its root (nerve-pod#31).

SigNoz is adding routes that return a trace in bounded pieces: `/summary` and `/highlights`,
`/spans` with `view`, `query`, `selectFields`, `offset` and `limit`, `/spans/{spanID}` and its
`children`, `descendants` and `ancestors` lists, and the existing `/thread`, from SigNoz PRs #13653,
#13657, #13664, #13667 and #13745.

Open questions:

- On a small trace the old tool answered better where the answer sat in a span attribute, because it
  returned every span whole. Returning a trace of up to 50 spans whole on the first call is not
  built and was not evaluated.

## Approach

One tool, the same name. The inputs choose the result: `traceId` alone for the overview, `spanId`
for one span, `scope: "all"` for the span list and `filter` to narrow it. A non-thread view alone narrows the overview. `view: thread` returns the AI
conversation. The MCP server owns the envelope and three things the routes leave to it: one opaque
`cursor` for every paged result, the 40,000-character target, and character windows for large results.

Constraints:

- `SIGNOZ_SPEC_REF` points at the SigNoz v0.154.0 release commit (`9a3653e19e`), the first release
  with SigNoz/signoz#13745, so the client is generated from a spec that has the routes. The e2e
  cast runs the v0.154.0 image with collector v0.144.17, the pair SigNoz's own integration CI runs.
- Moving from v0.151.0 also changes things beyond the routes. `make gen` changed the dashboard
  create and update input schemas (the `signoz/DistributionPanel` kind, which the v0.154.0 UI
  renders), the field key and value lookup descriptions (`audit` as a source), the alert history
  type (`relatedAuditLogsLink`), and the span type the routes return (optional fields and
  descriptions).
- Breaking (CMP-1): the result envelope changes, and `includeSpans` is retired with a coded
  validation error that names its replacement (CMP-2).

## Files to Modify

- `Makefile`, `skaff.yml` — the spec pin and the eight trace operations
- `internal/apiclient/`, `internal/handler/tools/schemas/` — regenerated
- `internal/client/trace_details.go` — the five route calls, on the generated client
- `internal/client/client.go`, `interface.go` — remove `GetTraceDetails`
- `internal/handler/tools/trace_details.go`, `trace_window.go` and `trace_details_test.go` — handler, recovery and coverage
- `tests/e2e/tests/test_trace_fields.py` and `test_ai_traces.py` — live route and cursor coverage
- `pkg/querybuilder/traces_guide.go` and `pkg/dashboard/query.go` — trace search syntax
- `internal/handler/tools/alerts.go`, `views.go`, `pkg/views/instructions.go` and `pkg/querybuilder/ai_guide.go` — align guidance with the spec
- `internal/handler/tools/traces.go`, `query_param_descriptions.go` — registration and descriptions
- `internal/mcp-server/testdata/wire-catalog/` — this tool's entry in `tools-list.json`, and the
  dashboard and saved view entries and the two examples resources the regenerated spec changed
- `README.md`, `manifest.json` — the tool reference
- `docs/mcp-best-practices.md` — pagination guidance in OUT-3 and the review checklist

## Key Decisions

### 2026-12-14 — Filter expressions and stable thread pages

Use `filter` for the expression input, matching the other trace tools. The proposed
`search` input never shipped. The function `search('text')` remains valid inside a filter.
For example, `scope: "children"` with a span ID and `filter: "has_error = true"` lists
direct children with errors. A list accepts at most one view. A single span accepts bare
attribute names such as `http.route`. The overview limit is 1,000 per view.

A late parent can appear between the two thread requests. The shortened page must have the
same ordered span IDs as the items that fit. A mismatch asks the caller to restart without
a cursor. Window notes use the original overview totals and point from formatted thread
spans to `spanId`. A span preview reports cuts only for the events and attributes it kept.

### 2026-12-14 — Use the existing cursor for large results

Claude Code 2.1.346 retrieved a random marker at the end of a synthetic 100,000-character
attribute but missed it at 300,000. Each probe used a fresh session with a mock stdio tool
returning both structured content and text, with Read available. A single run per size cannot
establish a universal client cutoff. Cursor and the SigNoz AI assistant were unavailable.

A single span that exceeds the budget starts with a structured preview. The existing
`pagination.nextCursor` lets the caller read the requested span JSON from the beginning.
`selectFields` can narrow the attributes of a single span, superseding the list-only decision
below. A thread cursor finishes the formatted span before advancing to the next span.
`limit` counts spans per overview view, list page or thread page. Reaching the end of a large
value requires sequential reads. The unreleased `pageSize` input was renamed to `limit` to
match other tools. The previous release had neither input. OUT-3 now describes when to use
`offset` or `cursor` and requires a single continuation parameter per tool.

Each continuation fetches the original data again. The cursor records a content digest
and a position at a UTF-8 boundary. A changed value requires a restart so the client cannot
silently join different versions. Lengths count Unicode code points. JSON escaping and notes
count against the response budget. Preview markers count toward their field limit.
Lists keep the empty fields from SigNoz and explain selection in a note, since agents read
them as absent in about 27 earlier answers.

The spec bump replaces the alert sort option severity with thresholds (severity still works
in filters). Audit saved views use logs queries with builder source audit. Both changes are
reflected in the registered descriptions, resources, README and wire catalog. The existing
companion [skills change](https://github.com/SigNoz/agent-skills/pull/131) covers the span ID.
None of the five files changed by that PR at `8dc1ecc` uses `pageSize`, so the rename
needs no companion edit.

### 2026-11-26 — One tool, with inputs that choose the result

- Decision: keep `signoz_get_trace_details` and add `spanId`, `includeOverview`, `scope`, `view`,
  `filter`, `selectFields`, `limit` and `cursor`.
- Rationale: every call is about one trace, so the agent picks inputs and each session carries one
  description (SUR-3, SUR-4).
- Alternatives rejected: a second tool for the lists. It removes the rules about which input applies
  where, at the cost of one more tool to choose from. Not evaluated.

### 2026-12-03 — Matching spans with a filter expression

- The tool passes `filter` to the routes' `query` parameter. Text is matched with
  `search('text')` inside the expression, as SigNoz/signoz#13745 implements it.
- Rationale: #13745 dropped bare words in review, so a filter expression is the only form. The
  eval ran with bare words, so the initial evaluation predates the filter expression syntax.

### 2026-11-26 — `includeOverview` as an input

- Decision: `traceId` with `spanId` returns the span alone; `includeOverview` adds the trace's
  overview beside it.
- Rationale: in an eval of five variants (11 questions, 2 runs each) the input read the least, 1.5
  calls per answer against 1.9 for the span alone, with correctness the same. Returning the overview
  always cost 49% more characters and the agent still asked for the overview on its own.

### 2026-11-26 — Guidance in the description, no skill

- Decision: the tool description says which call answers which question.
- Rationale: in an eval of three variants (13 questions, 2 runs each) the guidance and a skill both
  made the agent pick `view: error_origins` for "which call under this span failed"; the plain
  description did not. The skill cost about 37% more per run, the guidance nothing measurable.
- Gap: the eval ran the guidance as 854 characters appended to the description. The shipped
  description folds it into the 1,024-byte budget, so the exact text was not the one evaluated.

### 2026-11-27 — A single span keeps its values whole

- Decision: `traceId` with `spanId` returns the span as SigNoz sends it. Only a span too long for one
  result has its longest values cut, down to 100 characters, then its events and then its attributes
  dropped from the end. The first span of a list page is fitted the same way. `selectFields` applies
  to lists only.
- Rationale: `/spans/{spanID}` has no field selection, so reading one value whole meant fetching the
  span again and picking it out in the MCP server. That existed only to undo a 500-character cut the
  tool itself made, and it cost an extra call on the stack-trace eval question.

### 2026-11-27 — SigNoz validates and names; the tool only routes

- Decision: the handler checks which inputs combine and nothing else. View names and page sizes go
  to SigNoz unchecked, and the overview keeps SigNoz's keys (`errorOrigins`, not `error_origins`).
- Rationale: `docs/testing.md` rules out a client-side copy of upstream validation, because the copy
  drifts. The first version of the handler had one for views and page sizes.
- Consequence: the eval prototype named the overview's views by their `view` values. The shipped
  keys differ, and a note maps each key to the `view` that lists it.

### 2026-11-26 — The size limit counts the escaped text

- Decision: a result is measured as the JSON string a client receives.
- Rationale: in the eval a list page whose raw JSON was capped at 48,500 characters was counted by
  the client as 54,955 and saved to a file.

## Reference Links

- [nerve-pod#31](https://github.com/SigNoz/nerve-pod/issues/31)

## Verification

### Second review on 2026-12-14

- `GOTOOLCHAIN=go1.26.11 make ci` and `make check-repo-docs READY=1` passed.
- Temporary handler probes at `51e0da4` reproduced a skipped parent, a repeated span,
  missing window guidance, and notes naming dropped events and attributes. Regression
  tests cover a late parent, changed order, a shorter response, and both preview shapes.
- Five focused live tests passed with SigNoz v0.154.0 and collector v0.144.17. The new
  `filter` expression found the seeded child spans through trace details and trace search.
  An independent live check confirmed that trace search and aggregation support
  `search('text')`, including a combined error predicate and no matches. The overview
  accepted 1,000 and rejected 1,001. The existing skills PR uses the trace and span IDs
  and needs no edit for the new filter name.

Fresh Claude Code 2.1.346 sessions with Sonnet 5.5 and tools loaded up front alternated
between `51e0da4` and the updated filter description against a local stub. Each run required
the expected answer and a request to the stub. The two filter prompts also required the
upstream query to use `search('worldpay')`, including the error condition when requested.
All runs took two turns. These results cover one model and client. The later switch to the
shared trace filter parser and the regression tests for recovery notes were checked separately.

| Prompt (IDs abbreviated) | 51e0da4 | With filter |
|---|---|---|
| What is the root service of trace T? | 3/3 | 3/3 |
| Use signoz_get_trace_details on trace T with filter "search('worldpay') AND has_error = true". Reply with the matching span name only. | 3/3 | 3/3 |
| In trace T, which span mentions worldpay anywhere? | 3/3 | 3/3 |
| In trace T open span S, select just the http.route attribute, and reply with its value only. | 3/3 | 3/3 |

### Review follow-up on 2026-12-14

- `GOTOOLCHAIN=go1.26.11 make ci` and `make check-repo-docs READY=1` passed. Handler tests
  cover full recovery across UTF-8 and JSON escape boundaries, the 500-character preview
  boundary, the 100-character floor, the size of notes and malformed pagination. They also
  reject a cursor after a change to the selected fields or to the underlying span.
- A stdio client against a local stub reconstructed six values exactly, including 130,000
  code points of emoji, 70,000 code points with combining marks, control characters and
  JSON escapes, and 300,000 ASCII characters. The largest response used 36,637 escaped
  bytes across the text blocks. The 300,000-character case took ten calls with the preview.
  This check used `891bdb1`, before the span count input was renamed to `limit`.
- Three live trace tests passed on a fresh SigNoz v0.154.0 and collector v0.144.17 cast.
  The tests exercised search with and without matches, children, error origins, the attached
  overview, single-span attribute selection, two thread pages with `limit: 2` and a non-AI
  trace. The last returned an empty array. A misspelled `e2e.markre` field produced a string
  in `warnings` that also appeared in structured notes and a trailing text block.

#### Span count and field selection

Fresh Claude Code 2.1.346 sessions with Sonnet 5.5 and tools loaded up front alternated
between `891bdb1` and the local `limit` build. The same stdio stub served a trace rooted at
frost-shop with three spans and a span from ledger-worker. Each run required the correct
answer and a request reaching the stub. Both list prompts also required `limit=2` on the
first upstream request. Three runs per prompt on one client found no change in accuracy or
turns. These short prompts do not measure large-result recovery.

| Prompt (IDs abbreviated) | 891bdb1 | With limit | Turns before / after |
|---|---|---|---|
| What is the root service of trace T? | 3/3 | 3/3 | 2 / 2 |
| Use signoz_get_trace_details on trace T with scope all and limit 2. Return the second span name only. | 3/3 | 3/3 | 2 / 2 |
| In trace T, fetch just the first two spans in tree order. What is the second one called? | 3/3 | 3/3 | 2 / 2 |
| Open trace T, span S, first trying selectFields for service.name. What service produced this span? | 3/3 | 3/3 | 3 / 3 |

#### Cursor evaluation

The EVL-1 comparison alternated fresh Claude Code 2.1.346 sessions with Sonnet 5.5 between
`148af78` and the local cursor implementation. The client loaded tools up front with Read
available. The same stdio setup and local stub served each pair. The stub put a random code
at the end of a 300,000-character input. A pass required a request to the stub and the correct
answer. Timeouts at 155 seconds count as misses. The direct prompt timed out once on the
cursor build, then the evaluation resumed with a fresh random code. The last indirect prompt
on the earlier build timed out before reaching the stub. Only one client and model were tested.
The later thread page adjustment did not affect the single span or root service calls.

| Prompt (IDs abbreviated) | 148af78 | Cursor | Turns before / after |
|---|---|---|---|
| What is the root service of trace T? | 3/3 | 3/3 | 2 / 2 |
| For trace T, span S, read gen_ai.input.messages to the end, following pagination if needed. Reply with the final code only. | 0/3 | 2/3 | 3 / 11, timeout, 11 |
| In trace T, span S, what final code appears at the very end of the input prompt? | 0/3 | 3/3 | 3, 3, timeout / 13, 12, 5 |

The last indirect pass made four span requests. The stub recorded paths only, so this is
evidence for the answer, not proof that the client followed every cursor. The independent
stdio check above followed each returned cursor and compared the full reconstructed input.

#### Earlier offset prototype

- EVL-1 used Claude Code 2.1.346 with Sonnet 5.5 and the tools loaded up front. Fresh stdio
  sessions alternated between `148af78` and the earlier offset prototype (superseded). A local
  stub returned the same 300,000-character gen_ai.input.messages value with a random final
  code and a separate root service. Each pass required the requested answer from the tool.
  A setup attempt with all built-in tools disabled did not reach the stub and was excluded.
  The scored runs enabled Read on both builds. The final adjustments to preview marker length
  and metadata sizing came after this evaluation. The audit and alert wording was checked
  against the pinned examples and validation code without a separate prompt evaluation.

| Prompt (trace and span IDs abbreviated) | Before | Offset prototype | Turns before / after |
|---|---|---|---|
| What is the root service of trace T? | 3/3 | 3/3 | 2 / 2 |
| For trace T, span S, read gen_ai.input.messages at character offset 299976 with limit 24. Reply with the final code only. | 0/3 | 3/3 | 2 / 2 |
| In trace T, span S, what final code appears at the very end of the input prompt? | 0/3 | 3/3 | 3 / 3 |

### Original implementation

- `go test ./...` passes, with handler tests for each kind of call, the cursor, the size limit and
  the rejected input combinations.
- Eval, 40 questions, 2 runs each, Sonnet, on a Python prototype of this contract against a SigNoz
  built from the route PRs: 76 of 78 answers correct against 73 of 78 for the current tool, 2.1 tool
  calls per answer against 2.7, and 3 results over the client's limit against 19.
- Live check of this code: a server built from this branch, against a SigNoz built from the route
  PRs, answered 10 of the eval questions (1 run each, Sonnet): 9 correct, 1.6 tool calls per answer,
  no result over the client's limit. The miss is the small-trace case in Open questions. Results
  carried `webUrl` and their notes. This is a spot check, not the 40-question eval.
- After moving to the generated client the live check was repeated on 6 questions: 6 correct. On the
  final code, 7 questions: 7 correct, 1.1 tool calls per answer.
- `GOTOOLCHAIN=go1.26.11 make ci` passes on the staged change: format, lint, dependencies, build,
  race tests, guardrails, protocol, conformance, e2e style, and repository docs. `make gen-check`
  was not run.
- After moving the pin to `4547ba6bf7` and `search` to the `search()` form: `make ci` passes. The
  live checks above were not repeated.
- After moving the pin to the v0.154.0 release (`9a3653e19e`), with the e2e cast on SigNoz v0.154.0
  and collector v0.144.17: `make ci` passes, and the e2e suite in CI passes (125 passed, 1 skipped as
  on main). The three e2e tests that called this tool now check the overview for `traceId` alone,
  the span list with and without `selectFields`, the whole span for `spanId`, and `NOT_FOUND` for an
  unknown trace. The e2e fixture reads the paged service account list SigNoz v0.154.0 returns.

## Outcome

The tool targets 40,000 characters. A shortened result explains how to continue. If the
metadata still takes the result over budget, the handler logs a WARN and returns the data,
the cursor and a note warning that a client may shorten it. A local size target cannot
determine whether SigNoz failed.

| What exceeds the budget | What the tool returns | How to continue |
|---|---|---|
| Overview view | Fewer items and the total | Use scope all with that view |
| Summary and services alone | First JSON window | Pass pagination.nextCursor as cursor |
| Overview beside a span | Span and overviewOmitted | Use traceId alone |
| List or thread page | Fewer whole items and a cursor | Use pagination.nextCursor |
| Long list or overview value | Preview and original length | Open spanId |
| Single span | Preview with a cursor | Follow pagination.nextCursor for the requested span JSON, or restart with selectFields to narrow attributes |
| Formatted thread messages | Complete messages until the page fills | Use the next page cursor |
| Single oversized thread span | First formatted JSON window, including the oldest messages | Follow pagination.nextCursor through the current span and on to the next |

A span JSON window includes events, links and resource attributes. The client can concatenate
the window.text parts before parsing them. The preview is separate from those parts.
A malformed page produces a warning and coded error, or an explicit incomplete page when
the upstream count contradicts an empty list.
