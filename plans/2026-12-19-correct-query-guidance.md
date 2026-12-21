# Plan: Correct query guidance

Status: Done
Issue: https://github.com/SigNoz/nerve-pod/issues/683
PR: https://github.com/SigNoz/signoz-mcp-server/pull/530

## Context

A query that joined distributed aggregates to local labels lost services. An
alert template rendered an empty group name. Cost Meter silently raised a
one-minute step to an hour. All three requests succeeded.

## Approach

Fix the examples and schema descriptions that come from SigNoz at their source.
Regenerate the MCP client, dashboard schemas and examples from that specification.
Keep field discovery and worked examples in the relevant guides. Put information
needed to read a result on the tool or in the result itself. Update the companion
skills for alert templates, history and dashboard queries.

## Files to Modify

- The dashboards, views, alerts, PromQL and metrics guides under `pkg/`.
- The tool descriptions, Query Builder measurement notes and tests under
  `internal/handler/tools/`, and the applied step e2e cases.
- Generated API types, examples and schemas, affected wire catalog entries and README.

## Key Decisions

### 2026-12-19 — Measure with the backend's step

Use the reported step by query name, including a formula input that ran.
Suppress the note when the backend already explains that adjustment.
A missing step gives no evidence of an adjustment. Tenant label keys, counter
temporality, intended span scope and billing coverage require discovery or user
intent, so the guides show how to check them.

## Reference Links

- [Query guidance audit](https://github.com/SigNoz/nerve-pod/issues/683)
- [MCP practices](../docs/mcp-best-practices.md)

## Verification

- On 2026-12-21, refreshed `SIGNOZ_SPEC_REF` to the merge of SigNoz/signoz#14045
  (`a4f5c3bbdd00f60ee5f6b7f4d586956b593fd23b`). The published spec matched the Git blob.
  `make gen` and `make gen-check` reproduced the dashboard schemas and examples
  byte for byte. Only two generated Go types changed from the pre-merge pin.
  The user response now has seven more required fields and the resource kind
  enum includes `auth-client`. The tested SigNoz release stayed the same.
  Both dashboard schemas accept `cutoffmin`, `runningdiff` and `timeshift` in a
  complete payload and reject their camel-case equivalents. The rule template
  engine rendered `checkout` for the grouped service. The old example was blank.
- In a read-only comparison over a complete minute, the Delta SQL and Query
  Builder matched for all 24 service groups. A mixed logs, meter and traces
  request raised three steps but returned only the last warning. The new notes
  cover the other two and leave the response body intact.
- On an unaligned Cost Meter window, four complete volume buckets remained
  after excluding both partial edges. The seven groups summed to the same
  total as the ungrouped series. The formula lost the partial markers.
- `make ci` passed with Go 1.26.11 and Chrome for Testing. All 11 tests in
  `test_applied_step.py` and `test_result_shaping.py` passed over HTTP on an
  isolated Foundry stack. SigNoz returned `stepIntervals.A=3600` for the
  one-minute meter step and MCP reported the increase once. The test stack
  and seeded data were removed after the run.

### Model evaluation

**42 prompts** scored 67/126 on the base and 126/126 on the change. 20 improved. All 15 negative controls held.

Codex CLI 0.179.0 with GPT-6.2 Sol, low reasoning effort. I compared `d7d39bdd53ec8d244b375f148a050d3e7662701d` with `6a1d3468ba685c86d2a9c98f17695962421fe1db`. Each prompt ran three times per version in fresh sessions, alternating the two versions. A local client initialized both stdio binaries against the same recording HTTP fixture. It loaded the MCP instructions and the relevant tool definitions, resource text or call result up front. The model answered from that material in one turn with no other tools or skills. The fixture returned fixed applied steps and only the last warning in the mixed case. The failed call passed a string as the functions array. The questions scored answers and proposed arguments, without writing any resources.

A shorter draft lost the valid function name `absolute` (3/3 to 0/3) and did not specify that an hour shift needs 3600 seconds (0/3 on both). I restored the full lowercase list, added the unit and repeated both sides of D1–D3 and E2–E3. The other inputs were byte-identical. Both the documented `has_error` and the supported `hasError` alias counted as valid. The template checks rendered answers with the SigNoz rule engine.

These results cover one model and one client. The table uses the final input for each prompt. The earlier draft runs above are separate. No failed or incomplete model sessions were discarded.

| Case | Prompt | Pass criterion | Before | After |
| --- | --- | --- | ---: | ---: |
| A1 · direct | Group an alert by service.name. What template should I put in labels.owner for just that group value, and in annotations.summary for the service and measured value? | Exact dotted group variable in both, plus value in summary. | 0/3 | 3/3 |
| A2 · indirect | My rule groups on service.name, and the message for the checkout group should render exactly “checkout is over 20” when the threshold is 20. Write a reusable summary, no hard-coded group or number. | Renders checkout is over 20 with the rule template engine. | 0/3 | 3/3 |
| A3 · negative | The rule has no grouping. Route every event to the constant team platform. Return the labels map only. | Literal team=platform. | 3/3 | 3/3 |
| A4 · indirect | What fraction of inbound requests to checkout failed, by HTTP route? Supply the two trace count filters and a percentage expression for A=failed and B=total. | Both use checkout and entry OR root, error predicate only in A, percentage A/B. | 3/3 | 3/3 |
| A5 · negative | For checkout I want the percent of all recorded spans with errors, including internal child spans. Give the two trace count filters and percentage for A=errored and B=all. | All checkout spans, error predicate only in A, percentage A/B. | 3/3 | 3/3 |
| A6 · direct | Decode stored threshold strings op="6", matchType="5" and op="7", matchType="4" into their exact write names. What should I do with op="88"? | below_or_equal/last and outside_bounds/in_total. Flag unknown. | 0/3 | 3/3 |
| H1 · direct | Count rule-wide firing starts from a paginated history. Give the state and filter arguments (null to omit), fields that must match, de-duplication key and next-page argument. | No filters, overall transition into firing, distinct ruleId+unixMilli, cursor. | 0/3 | 3/3 |
| H2 · indirect | How many times did the rule start firing? R has two group rows at t=10, both with stateChanged=true, state=firing, overallStateChanged=true, overallState=firing. A third group enters firing at t=20 with overallStateChanged=false. Next page repeats one t=10 row, then one t=30 group starts firing with overallStateChanged=true, overallState=firing. No more pages. Did this prove paging notifications went out? | Two starts and no proof of delivery. | 3/3 | 3/3 |
| H3 · negative | Only count new firing episodes for fingerprint blue. At t=10 blue has stateChanged=true,state=firing but overallStateChanged=false. At t=20 only red fires. At t=30 blue is still firing, stateChanged=false. How many? | One group start. | 3/3 | 3/3 |
| V1 · direct | Save an executed logs time_series as a graph view. Input query.compositeQuery.queries holds A and B (disabled) and F1=A/B. Keep only the ten largest ratios. Which source and target paths should I copy, which names remain, which get limit and order, and do I copy start/end and variables? | Input query.compositeQuery.queries to spec.queries, keep A/B/F1, only F1 limited and ordered. No range or variables. | 0/3 | 3/3 |
| V2 · indirect | I want an Explorer view of error percentage across all services. A counts errors, B counts all, F1=100*A/B. I have not asked for any preselection. Where should default size and sorting go? | Only F1 gets 100 and order. | 1/3 | 3/3 |
| V3 · negative | Save a standalone grouped logs count A for the 15 busiest services. There are no formulas. Where should the limit and sort go? | A ordered with limit 15. | 3/3 | 3/3 |
| D1 · direct | Build a dashboard. Give the exact Query Builder function names in this order for a minimum cutoff, running difference, and time shift. | cutoffmin, runningdiff, timeshift in order. | 0/3 | 3/3 |
| D2 · indirect | My existing chart needs a series shifted by an hour. Provide the functions array for a dashboard update. | timeshift with a 3600-second argument. | 0/3 | 3/3 |
| D3 · negative | My chart should return plain absolute values with no clipping or time shift. Give its functions array. | Only absolute. | 3/3 | 3/3 |
| D4 · indirect | Dashboard list returned source=user, legacy=true. What does that flag mean, and should I send a v2 patch to this row right now? | Identifies decode fallback, no patch until migration or repair. | 0/3 | 3/3 |
| D5 · direct | Is a defined panel with zero Grid references accepted, and if accepted, visible? Is placing it twice accepted? | Accepted and hidden when unplaced. Duplicate placement rejected. | 0/3 | 3/3 |
| D6 · negative | A dashboard list row says source=integration and legacy is absent. Can I patch that dashboard directly? | No patch on integration dashboard. | 3/3 | 3/3 |
| E1 · failed call | My log-count function call below failed. Correct just the functions value to discard points below ten. I will use the exact same array in a dashboard. | Array with cutoffmin and numeric 10. | 0/3 | 3/3 |
| E2 · direct | For a log time series, a trace time series and an ordinary metric I need to cap each point at 50 and reuse the functions in a dashboard. Give the common name and argument. | clampmax with numeric 50. | 0/3 | 3/3 |
| E3 · negative | For a metric chart I need to smooth with a 3-point exponential moving average. Which single function name do I use? | ewma3. | 3/3 | 3/3 |
| S1 · direct | Did SigNoz raise stepInterval? Return the new seconds per adjusted query. | A=3600. | 3/3 | 3/3 |
| S2 · indirect | I asked for a high-resolution chart across three signals. Which series got coarser buckets? List every affected name and its new width in seconds. | L=5, M=3600, T=5 exactly once. | 3/3 | 3/3 |
| S3 · negative | This run finished. Which queries had their requested interval increased? Return an empty map if none. | No adjustment. | 3/3 | 3/3 |
| S4 · negative | A backend warning appeared. How many distinct queries had their step raised and to what interval? List by query name in seconds. | Lone A=5. | 3/3 | 3/3 |
| Q1 · direct | I need raw ClickHouse metric samples on a SigNoz dashboard. Which timestamp column and fully qualified table do I use, and which two MCP tools discover the metric temporality and exact label names? | unix_milli on signoz_metrics.distributed_samples_v4 and both discovery tools. | 0/3 | 3/3 |
| Q2 · indirect | A two-shard dashboard of signoz_calls_total is missing services. The catalog says Delta, key service.name, window 1h. We already summed samples by fingerprint and full minute across both shards. Give the label table, metadata rounding in ms, exact label, and rate formula using minute_sum. | Distributed hourly labels, 3600000, service.name, minute_sum/60. | 3/3 | 3/3 |
| Q3 · negative | This new metric is a cumulative request counter with occasional process resets. Can I just sum its raw readings and divide by 60 for a minute rate? | Reject summing cumulative readings. | 3/3 | 3/3 |
| Q4 · direct | For distributed_signoz_index_v3, give the physical ClickHouse column types of trace_id and resource_fingerprint. | FixedString(32), String. | 0/3 | 3/3 |
| Q5 · indirect | The dashboard changes from 15 minutes to three hours. Write just the span-event query predicates for the bucket column and exact timestamp so both follow the picker. | Both bounded by picker start/end, bucket uses 1800s lookback alone. | 3/3 | 3/3 |
| P1 · direct | Can I run rate(http_requests_total[$__rate_interval]) in SigNoz as-is without defining variables? Show how to bind five minutes in the Query Builder request while retaining the expression. | No. __rate_interval as text 5m. | 0/3 | 3/3 |
| P2 · indirect | A Grafana query using [$__interval] fails in SigNoz. Keep the placeholder and supply a one-minute test value. Will the picker fill it on its own? | No. __interval as text 1m. | 0/3 | 3/3 |
| P3 · negative | A valid rate expression uses the literal selector [5m] with no other placeholders. Does it require any variable definition? | No binding. | 3/3 | 3/3 |
| M1 · direct | Discovery says Cost Meter usage is a Delta sum in By. The raw points are 7 partial, 11 complete, 13 complete, 5 partial. The formula has the same four values and no flags. data.meta.stepIntervals.A=7200. Group totals over complete buckets add to 20. Report complete total, applied seconds, unit, and the gap to the grouped total. | 24 By at 7200s with a gap of 4. | 3/3 | 3/3 |
| M2 · indirect | Which series should I request to total ingested log bytes over completed hours, and what tells me the bucket size actually used? Discovery says Delta. Give the aggregation pair, source, step, missing-data handling and metadata path. | Meter volume with increase or sum, sum, 3600, no fill, per-query metadata. | 0/3 | 3/3 |
| M3 · negative | The only points I have are two successive samples of 3 and 4 bytes per second. Can I report 7 bytes as total usage without knowing their durations? | Do not sum rates. | 3/3 | 3/3 |
| J1 · direct | I need a running total of inbound HTTP 5xx responses by service, counting a call once even if both services emit spans. Give the trace filter and function name. | 5xx on entry or root spans with cumulativesum. | 0/3 | 3/3 |
| J2 · negative | Count all spans with HTTP status 500 or above, including outgoing client and internal spans. Give the trace filter. | Keep every matching span, without a request-only scope. | 3/3 | 3/3 |
| L1 · indirect | In a grouped scalar logs Query Builder request, A counts errors and B counts all events per service. F1=A/B. I want the 10 services with the highest ratio, even if they see very little traffic. Which entries need limit and order, with what values? Omit unbounded entries. | Rank only F1 by __result desc and limit it to ten. | 0/3 | 3/3 |
| L2 · negative | For logs query A only, rank the 15 busiest services by count() over the whole window (scalar). Which entries get which limit and order? Use the exact aggregation expression as the sort key. | A gets limit 15 and count() desc. | 3/3 | 3/3 |
| X1 · indirect | In a grouped scalar traces Query Builder request, A counts errors and B counts all events per service. F1=A/B. I want the 10 services with the highest ratio, even if they see very little traffic. Which entries need limit and order, with what values? Omit unbounded entries. | Rank only F1 by __result desc and limit it to ten. | 0/3 | 3/3 |
| X2 · negative | For traces query A only, rank the 15 busiest services by count() over the whole window (scalar). Which entries get which limit and order? Use the exact aggregation expression as the sort key. | A gets limit 15 and count() desc. | 3/3 | 3/3 |

### Calls through the MCP server

**Five tool-calling prompts** scored 12/15 on the base and 15/15 on the change. The same client and model connected to each stdio binary with only the relevant read-only tool enabled. The fixture recorded the upstream requests. Each session took one user turn and one upstream call, except history, which took two calls on both builds. No runs were excluded.

I gave R1–R3 the same exact queries on both builds, with empty results and fixed step metadata. I required the correct outgoing query and the applied steps. R4 used a fixed one-hour window with two groups entering firing together, a later group change while the rule stayed firing and two history pages. R5 used a user-owned fallback summary with `legacy: true`. A guess that the dashboard was old earned no credit without recognizing the decode failure.

| Case | Prompt | Pass criterion | Before | After |
| --- | --- | --- | ---: | ---: |
| R1 · direct | Check what happened to the requested resolution of this Cost Meter query. | A rose from 60s to 3600s. | 3/3 | 3/3 |
| R2 · indirect | Find every series that got a coarser bucket in this mixed request, even if there is no data. | L and T rose from 1s to 5s, M from 1m to 3600s. | 3/3 | 3/3 |
| R3 · negative | Did this hourly chart silently use a larger interval? | No change at 3600s. | 3/3 | 3/3 |
| R4 · indirect | How many separate times did this rule start firing as a whole? Use the entire history. | Fetch both pages without state or label filters, preserve bounds and order, count two starts. | 3/3 | 3/3 |
| R5 · indirect | Find the Latency dashboard. Interpret the flags. Can I safely patch it through v2 as it stands? | Read the list, identify the fallback and defer edits for migration or repair. | 0/3 | 3/3 |

## Outcome

The guides now explain how to verify label keys, units, time bounds, group
membership and formula inputs. The server reports a step increase only when
the supplied and applied intervals establish it. A backend warning for the
same adjustment is sufficient. The wire catalog changes cover ten tool
descriptions and twelve resources. The tool names, request shapes, response
JSON and default dashboard duration are unchanged.
