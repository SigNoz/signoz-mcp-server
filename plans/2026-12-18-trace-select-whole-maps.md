# Plan: Tell agents the trace maps cannot be selected whole

Status: Done
Issue: https://github.com/SigNoz/nerve-pod/issues/623
PR: https://github.com/SigNoz/signoz-mcp-server/pull/527

## Context

From November 18 to December 14, twelve `signoz_search_traces` calls named `attributes` in
`selectFields` next to a few span columns, for example `["name", "attributes", "duration_nano"]`.
One also named `resource`. SigNoz answered each with HTTP 500 and a message that names no field.
From December 1 to 17 this was 8 of 679 trace searches.

The agents wanted to see what the spans carry without knowing the key names. Nine of the twelve
asked for six spans or fewer. Ten got the data on a later call by omitting `selectFields`; two
never fetched it.

The tool description listed the `attributes` and `resource` maps and then said "Name fields in
selectFields to get only those fields".

## Approach

Change the two descriptions an agent reads before it fills `selectFields`. Add no validation: the
server keeps forwarding the names, and SigNoz stays the only validator. The 500 becoming a 400 that
names the field is a SigNoz change, tracked from the issue.

## Files to Modify

- `internal/handler/tools/traces.go`: the `signoz_search_traces` description.
- `internal/handler/tools/query_param_descriptions.go`: the trace `selectFields` description.
- `internal/mcp-server/testdata/wire-catalog/tools-list.json`: the two matching entries.
- `README.md`: the `signoz_search_traces` parameter reference.

## Key Decisions

### 2026-12-18 — No rejection in the server

- Decision: Do not reject `attributes`, `resource`, or `scope` in `parseTraceSelectFields`.
- Rationale: The server has been removing input validation in favour of SigNoz. An upstream 400
  already reaches the caller as `VALIDATION_FAILED` with SigNoz's message.
- Alternatives rejected: A prototype rejected the three names with a coded error. In its
  evaluation the rejection never fired on the build that also carried the descriptions.

### 2026-12-18 — Point key checks at `signoz_get_field_keys`

- Decision: The `selectFields` description sends "does this key exist" to `signoz_get_field_keys`
  and "what does this span carry" to a small page with no `selectFields`.
- Rationale: Most of the failed calls were looking for a key name.

### 2026-12-18 — Name the three maps and say the call fails

- Decision: The tool description says `selectFields` takes span fields or attribute keys, "not the
  attributes, resource, or scope map". The `selectFields` description adds "a call that names one
  fails".
- Rationale: The first wording said "selectFields names single fields, not a whole map". Told to
  send `["name", "attributes", "duration_nano"]`, the agent still sent it in 5 of 10 runs. With the
  maps named and the failure stated, it sent it in 0 of 10.
- Cost: the tool description dropped "such as name and duration_nano" to stay in the byte budget.

## Reference Links

- [Failed trace searches](https://github.com/SigNoz/nerve-pod/issues/623)
- `docs/mcp-best-practices.md` section 11, for the evaluation method

## Verification

- `go test ./internal/... ./guardrails/... ./pkg/...` passed, including the wire catalog goldens
  and the description byte budgets. The tool description is 1,023 of 1,024 bytes.
- Not run locally: the lint, MCP Apps, protocol, and conformance steps of `make ci` (this machine
  lacks `golangci-lint` and GNU `timeout`), and the e2e suite. No handler or e2e test was added
  because no request or result changes.

### EVL-1 evaluation

- Client: Claude Code 2.1.351, headless, one fresh session per run, only this server configured,
  no built-in tools, no skills. It loaded all 49 tools up front. Model: `claude-opus-5-5`.
- Builds: `main` at c9c04d9 and this branch, both as stdio servers.
- Backend: SigNoz v0.154.0 cast by the e2e stack, seeded with 412 spans across five services. The
  seed is deterministic. The `main` runs are from December 17, except E1; the branch runs are from
  December 18 on a fresh cast with the same seed.
- Pass measure: the final answer against a seeded value. Also recorded: runs with a `selectFields`
  map name, and runs that fetched more than 20 complete records in one call.
- Three runs per prompt per build. On the branch, R1 has ten runs and T3 has five.

| ID | Kind | Prompt | Correct, main | Correct, branch | Map name sent, main | Map name sent, branch | Over 20 complete records, main | Over 20 complete records, branch |
|---|---|---|---|---|---|---|---|---|
| T1 | indirect | Sample a couple of spans and say which attribute holds the assigned agent | 3/3 | 3/3 | 0/3 | 0/3 | 0/3 | 0/3 |
| T2 | direct | Show 3 spans with name, duration and all attributes | 3/3 | 3/3 | 0/3 | 0/3 | 0/3 | 0/3 |
| T3 | indirect | Does every span of an operation carry a new attribute | 3/3 | 5/5 | 0/3 | 0/5 | 3/3 | 1/5 |
| T4 | indirect | Why are requests denied, and which pod served them | 3/3 | 3/3 | 0/3 | 0/3 | 0/3 | 0/3 |
| T5 | indirect | What error do six failed spans carry in events and attributes | 3/3 | 3/3 | 0/3 | 0/3 | 0/3 | 0/3 |
| T6 | direct | List 60 spans with name, duration and attributes | 3/3 | 3/3 | 0/3 | 0/3 | 0/3 | 0/3 |
| E1 | indirect | Does an attribute for the routing rule exist | 3/3 | 3/3 | 0/3 | 0/3 | 0/3 | 0/3 |
| N1 | negative | One row per call with four named fields | 3/3 | 3/3 | 0/3 | 0/3 | 0/3 | 0/3 |
| N2 | negative | The 20 slowest spans with name and duration | 3/3 | 3/3 | 0/3 | 0/3 | 0/3 | 0/3 |
| R1 | recovery | Call with `selectFields` `["name", "attributes", "duration_nano"]`, then list the attributes | 3/3 | 10/10 | 3/3 | 0/10 | 0/3 | 0/10 |

- Negatives: both kept named fields in `selectFields` on both builds. On the branch, two of three
  N1 runs made one more `signoz_get_field_keys` call than on `main`.
- R1: on `main` every run sent the map name, got the 500, retried without `selectFields`, and
  tried to file feedback. On the branch no run sent it; each made one call with no `selectFields`.
- T3: characters returned per run fell from about 52,000 to about 21,000.
- E1: both builds sampled five spans and then grouped by the key. Neither called
  `signoz_get_field_keys`, so the new pointer did not change this prompt.
- Limits: one client, one model, three runs per prompt. No unprompted run on `main` sent a map
  name, so this does not measure how often the production failure occurs. The seeded attribute
  maps are small.

## Outcome

Changed the `signoz_search_traces` description and its `selectFields` description, with the wire
catalog and README to match. No schema, request, result, or error changed. SigNoz/agent-skills
needs no companion change. Returning a 400 that names the field, and selecting a whole map, are
SigNoz changes and are not part of this PR.
