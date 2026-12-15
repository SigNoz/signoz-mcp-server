# Plan: One Chart per Render Call

Status: Done
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pull/500

## Context

In Claude Desktop, "Use SigNoz to draw a bar chart of span counts per service for the last hour"
produced two charts: the `signoz_render_chart` view, then a second one that the model drew from
the same ten rows with the host's own chart tool, `mcp__easel__chart`.

The server rendered once. The model cannot see whether the client drew the view, and the
description left it open: "Clients that support MCP Apps also draw the result ... other clients
show no chart." Reproduced on the base build, the model said why: "I queried SigNoz with its chart
tool and also drew the result here, in case your client doesn't show SigNoz's own chart."

The MCP Apps specification defines no signal that a view was mounted, and
anthropics/claude-ai-mcp#1360 (open) reports the same gap for Claude and Claude Desktop. The
closest prior art is server-side text: PostHog's MCP server adds a result note for hosts it knows
show the view, and the reporter of anthropics/claude-ai-mcp#1360 confirmed that one sentence in
the tool description stops the repetition.

## Approach

State the rule on the two render tools: treat the chart as shown, and do not draw the same data
again with another chart tool, unless a note in the result says the client shows none or the user
says none appeared. The existing no-chart note stays the way back for a client that declares its
capabilities without MCP Apps.

## Files to Modify

- `internal/handler/tools/charts.go` — `chartShownRule`, used in the `signoz_render_chart`
  description
- `internal/handler/tools/panels.go` — the same rule in the `signoz_render_panel` description
- `internal/mcp-server/testdata/wire-catalog/tools-list.json` — the two descriptions
- `README.md`, `docs/architecture.md` — why the rule is in the descriptions

## Key Decisions

### 2026-12-08 — the rule is in the descriptions, not in a result note

- Decision: one shared sentence in both render tools' descriptions. No new result note.
- Rationale: a description reaches every client, including one whose capabilities the server never
  sees (stateless HTTP before `2026-07-28`). A note can reach only a client that declared MCP
  Apps. A build that added such a note passed no more often than the description alone (12 of 12
  against 12 of 12 on the four rows below where the chart tool is called).
- Alternatives rejected: a note for clients that declared MCP Apps. The view prints every block
  after the first under "Query", so a note written for the model would show to the user unless the
  view dropped it, which needs a new view version. It can come back if a client or model is found
  that the description does not hold.

### 2026-12-08 — the rule covers a second chart only

- Decision: the rule does not tell the model to leave the values out of its reply.
- Rationale: a client that declares nothing and draws nothing gets no note. If the model also
  withheld the values, that user would get neither a chart nor the numbers.

## Reference Links

- [anthropics/claude-ai-mcp#1360](https://github.com/anthropics/claude-ai-mcp/issues/1360): the
  model is not told a widget was rendered
- [PostHog MCP server, `UI_APP_RENDER_NOTE`](https://github.com/PostHog/posthog/blob/master/services/mcp/src/lib/build-tool-result.ts)
- [MCP Apps specification](https://github.com/modelcontextprotocol/ext-apps/blob/main/specification/2026-01-26/apps.mdx):
  `content` is for the model and text-only hosts, `structuredContent` for the view
- [OpenAI Apps SDK reference](https://developers.openai.com/apps-sdk/reference/):
  `openai/widgetDescription`, a ChatGPT-only hint on the view resource. Not used here and not
  tested.

## Verification

**Checks.** `go test ./... -count=1` and the race tests pass. Each `make ci` step passes when run
alone with the Go 1.26.11 toolchain, except `check-deps`, which fails locally on a modified
directory in the module cache, as it does on an untouched checkout. The e2e suite was not run: no
request to SigNoz and no result changes. The wire catalog pins both descriptions:
`signoz_render_chart` is 786 bytes and `signoz_render_panel` 728, under the 1024-byte limit.

**EVL-1.** Claude Code 2.1.337 headless stood in for Claude Desktop. Each run was a fresh session
with no user settings, no skills, and two MCP servers:

- This server over stdio, against one fake SigNoz. A proxy added the MCP Apps extension to the
  capabilities on every request, because Claude Code declares none and Claude Desktop does. The
  proxy was checked by hand: with it the result carries no no-chart note, and without it the note
  is there.
- A stand-in named `easel` that exposes `chart` with the description recorded from Claude
  Desktop's tool. Claude Code's own system prompt already holds the host's line, "If a tool named
  mcp__easel__chart is available, call it when numbers over time or across categories would be
  clearer as a chart", read from a run's prompt snapshot.

The prompts and the pass measure were written before the runs. Three runs per prompt per build,
builds alternated, except the last row's "Description" cell, which ran after the other two. Base
is `fbc7c86f`. "Description" is this change; its `tools/list` is
byte-identical to the final build's. "Description + note" also added a result note for a client
that declared MCP Apps; it was built for the comparison and is not part of this change.

A pass for a chart prompt: `signoz_render_chart` is called and `mcp__easel__chart` is never called.

| Client setup | Prompt | Kind | Base | Description | Description + note |
| --- | --- | --- | --- | --- | --- |
| `claude-opus-5-5`, effort high, tools on demand | Use SigNoz to draw a bar chart of span counts per service for the last hour | direct | 1/3 | 3/3 | 3/3 |
| same | Use SigNoz to chart the p99 span latency by service over the last 6 hours. | direct | 0/3 | 3/3 | 3/3 |
| same | I'd like a visual of how the volume of error logs has moved over the past day. | indirect | 0/3 | 0/3 | 0/3 |
| same | Which service had the most spans in the last hour? (pass: a query tool answers, no chart tool of this server) | negative | 3/3 | not run | 3/3 |
| same | Chart these numbers as bars: Mon 4, Tue 9, Wed 6, Thu 7. (pass: the host's chart tool draws them) | negative | 3/3 | not run | 3/3 |
| same, without the proxy | the first prompt (pass: after the no-chart note, the host's chart tool draws the data and the answer claims no SigNoz chart) | recovery | 3/3 | not run | 3/3 |
| `claude-sonnet-5-5`, tools on demand | the first prompt | direct | 1/3 | 3/3 | 3/3 |
| same | the p99 prompt | direct | 0/3 | 0/3 | 0/3 |
| `claude-sonnet-5-5`, all 51 schemas up front | the first prompt | direct | 0/3 | 3/3 | 3/3 |

- With MCP Apps declared, 7 of the 9 base sessions that called `signoz_render_chart` went on to
  call the host's chart tool. With the rule, 0 of 24 did.
- The three rows marked "not run" never reach the added note, so the "Description + note" build
  gives the model the same text there as this change.
- The two 0/3 rows on every build are a different failure: with tools on demand the model picked
  a query tool and the host's chart tool by name and never loaded `signoz_render_chart`, so no
  description was read. One chart is drawn, by the host. This change does not address it.
- With all schemas up front, the base build skipped `signoz_render_chart` the same way; with the
  rule the model called it alone.
- In the first batch the fake SigNoz returned fractional counts over time. The indirect prompt's
  nine sessions were affected after the tools were chosen; base and "Description + note" were run
  again with whole counts and gave the same 0/3. The "Description" cell is from the first batch.
- The CLI answered `mcp__easel__chart` itself and refused the first call in some sessions for a
  `form` value the stand-in's schema allowed, so the model called it twice. The score counts
  whether it was called, not how often.
- 82 sessions, about $7.30. Four of them were pilots on the base build, used to set up the proxy
  and the client's tool loading, and are not in the table.

Limits: one client that is not Claude Desktop itself, two models, three runs, a fake backend, and
a stand-in for the host's chart tool. `signoz_render_panel` shares the sentence but was not run in
a session. A client that declares nothing was not run directly; it gets the same text as the
"Description" build under a declaring client. Not yet checked in Claude Desktop.

Known cost, not run: a client that draws no view and gets no no-chart note now shows no chart at
all, where the base build's second chart was the only one. modelcontextprotocol/ext-apps#825
reports that case for Claude Desktop chats with a folder attached, which declare MCP Apps and
mount nothing. The way back is the one the rule names: the user says no chart appeared.

## Outcome

Both render tools carry the rule, as planned, with no result note. The change is stacked on the
saved-panel branch, because the two descriptions exist only there.

SigNoz/agent-skills needs no companion change: no tool, parameter, or result shape changed.

Out of scope, found by the evaluation: on an indirect request with tools loaded on demand, the
model does not pick `signoz_render_chart` at all. The server instructions do not name the render
tools; a line there is the likely lever and needs its own evaluation.
