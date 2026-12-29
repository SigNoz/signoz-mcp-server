---
name: signoz-generating-queries
description: >
  Generate, write, or run an ad-hoc query against SigNoz observability data
  (metrics, logs, or traces) without wrapping it in a dashboard panel or alert.
  Make sure to use this skill whenever the user asks "show me error rates",
  "query logs for timeout errors", "what's the p99 latency for the cart
  service", "how many requests hit the payment endpoint", "find slow traces",
  "errors in the last hour", "plot log volume", "show this trace waterfall",
  "show this agent conversation", "which agent runs cost the most", "LLM token
  usage by model", "LLM calls from agent runs with many tool calls", "why does
  AI Observability show no data", "who deleted the checkout dashboard", or
  otherwise asks an exploratory question that needs live observability data,
  even if they don't say "query" or "search" explicitly.
---

# Generating queries

Answer a question about live SigNoz data, and claim only what the result shows.
Most mistakes here raise no error: a guessed field matches nothing, spans get
counted as requests, and a page of rows gets reported as a total.

If the `signoz_*` tools are unavailable, run `signoz-mcp-setup` first. Do not
fall back to raw HTTP calls or invent results.

## 1. Choose the tool

The server instructions route most questions to a tool. They leave these open:

| The question is about | Do this |
|---|---|
| A rate, count, or percentile, when it names neither logs nor spans and is not about a service's requests | Use `signoz_query_metrics` if `signoz_list_metrics` returns a matching metric (a histogram for a percentile). Otherwise, or for per-span detail, use `signoz_aggregate_traces`. |
| Which service gets the most requests or traffic | `signoz_list_services` covers only services with traces and sorts them by name: page to the end. Over the same window, also look for a request metric with `signoz_list_metrics` and group its count by service. Name the busiest service across both, and say which signal each figure comes from. Do not add up two signals for one service. Log lines are not requests: name the services that send only logs as not ranked. |
| A ratio or formula over logs or spans | Use `signoz_execute_builder_query` with one `builder_query` per input and a `builder_formula`. |
| A comparison with an earlier window, or a series that is smoothed, zero-filled, capped, shown as change per step, or a running total | Read `references/functions.md` before the query. |
| LLM or AI-agent cost, tokens, models, or tool calls, or AI Observability with no data | Read `references/ai-queries.md` before the query. LLM cost is a trace attribute: never answer it from the Cost Meter. |
| "Show", "plot", or "visualize": a chart, the waterfall of one trace, or an agent conversation | Call `signoz_render_chart`, `signoz_render_trace`, or `signoz_render_thread` in place of the query tool. To analyze data, or when the client lacks that tool, use the query tool or `signoz_get_trace_details`. For a conversation, read `references/ai-queries.md` first. |
| A panel of a saved dashboard | Load the `signoz-explaining-dashboards` skill and follow it. |
| Who created, changed, or deleted a dashboard, alert rule, view, channel, user, or role | Read `references/audit-queries.md` before the query. The answer is in audit events (`source: "audit"` on the log tools), not in the tools that list those objects. |
| Ingestion volume, SigNoz cost, or billing | Follow **Cost Meter** below. |
| A join on `trace_id`, or a value inside the log body that has to be grouped | Follow **ClickHouse SQL** below. |
| Raw SQL for a dashboard panel | Load the `signoz-writing-clickhouse-queries` skill and follow it instead. |
| The Exceptions Explorer | No tool reads it. Say so, and offer an error-span or error-log query only if that answers the question. |

## 2. Discover names

Use only names that a tool returned, and never guess one: metrics from
`signoz_list_metrics`, services from `signoz_list_services`, and fields from
`signoz_get_field_keys`.

- Before you filter or group by a field, look up its key for that `signal`, with
  `metricName` for a metric. Skip this only when live output in this
  conversation already returned the key for the same signal. A name from the
  user's message or from memory does not count.
- Copy returned names exactly, not as camelCase guesses such as `traceID`.
- For audit fields, pass `signal: "logs"` and `source: "audit"`. An older SigNoz
  lists none: take the names from the audit section of
  `signoz://logs/query-builder-guide`.
- For one log level, use the `severity` argument. A `severity_text` filter is
  case-sensitive, so get the stored values from `signoz_get_field_values` first,
  and use `IN` for several levels.

## 3. Read the guide for the query

Read each guide once per conversation, before the first `filter`, aggregation
expression, formula, or builder payload of its kind. A call that uses only
shortcut parameters and `searchText` needs none.

- Traces: `signoz://traces/query-builder-guide`
- Logs: `signoz://logs/query-builder-guide`
- Metrics, metric formulas, `reduceTo`, and the Cost Meter:
  `signoz://metrics-aggregation-guide`
- PromQL: `signoz://promql/instructions`
- LLM and AI agents: `signoz://ai/query-builder-guide`
- Any `signoz_execute_builder_query` payload: `signoz://query-builder/examples`

If the client cannot read them, the tools' parameter descriptions carry the
filter and aggregation syntax, and `references/functions.md` shows the shape of a
builder payload.

## 4. Run the query

- If the user gave no time range, use the last hour on every tool except the
  Cost Meter. Some tools default to 6 hours.
- `signoz_execute_builder_query` takes only absolute `start` and `end` in Unix
  ms. Copy them from the `window queried` note of an earlier call with the same
  range. If there is none, get one with a `count()` from
  `signoz_aggregate_traces` or `signoz_aggregate_logs`.
- In a builder payload, `raw` needs logs or traces and `trace` needs traces.
- Give each standalone query and each formula result a `limit` (100 unless the
  question needs another) and an `order`. Leave both off every query that a
  formula reads, even through a disabled formula. The tool fills in missing
  bounds only for the call it runs, so a view or panel saved from your copy
  would have none. An alert rule is the exception and takes neither.
- Pass a filter that the user wrote as it is. Do not escape it again.

## 5. Check what the result supports

| Result | What you can claim |
|---|---|
| Failed or timed out | Nothing about the data. Say that the read failed and quote the error. Never report zero, "none", or a total from it. |
| Partial: `hasMore` is true, there is a `nextCursor`, a note says more may exist, or a grouped query returned exactly `limit` groups (no note flags this one) | Only the returned rows, such as "the 20 most recent matches all come from pod-a". The number of rows is not a total. |
| Complete: an aggregate over the full scope and window, or a search with `hasMore` false | "None", "all", or a total. |

When nothing comes back:

- **A complete query matched nothing.** If the result warns that a key was not
  found, the key is wrong: correct it and run again. Otherwise state the filter
  and window: "No error spans matched `service.name = 'checkout'` in the last
  hour." This does not show that the service is healthy, never ran, or is not
  instrumented. Offer a cause only as a possibility.
- **The field or metric exists but the window is empty.** Say so and suggest a
  wider range. Do not present older data as recent activity.
- **Discovery did not return the name.** `signoz_list_services` knows only
  services with traces: look for the service's logs and metrics with
  `signoz_get_field_values` (`name: "service.name"`) before you answer. A list
  that was cut short shows nothing, so narrow it or page on. From a complete list, say "not seen in
  <signal>" with the window or metadata it covers, not "does not exist" or "not
  instrumented".

## 6. Report

- Run every read-only check that the request needs before you reply. Offer only
  what goes beyond it.
- State the time range and what was counted. Builder and SQL results do not
  repeat the window.
- Describe what the data shows and never claim a root cause: "error rate rose
  from 0.2% to 4.1% at 14:05", not "the deployment caused the errors".
- When the user asks for a query to run, give only a query, filter, or arguments
  from a call that succeeded in this turn. If it failed, say what failed. If the
  user asked you not to run it, say that it is untested.
- If the host supports `apply_filter` and the user's main goal is a query for
  the Explorer, read `references/apply-filter.md` before the final message. On
  any other host use a code block, with no action markup.

## Cost Meter

- Bytes ingested exist only here. Counts of logs and spans also come from
  `signoz_aggregate_logs` and `signoz_aggregate_traces`.
- Find the metric with `signoz_list_metrics` (`timeRange: "24h"` or longer) and
  its keys with `signoz_get_field_keys` (`signal: "metrics"`), both with
  `source: "meter"`. The meter keeps few attributes. To split by one it lacks,
  count the logs or spans directly and say that this gives no bytes.
- No metric holds dollars, so do not search for "cost". Query the volume (bytes
  for logs and traces, count for metric datapoints) and multiply it by the unit
  price from Settings > Billing. Ask the user for the price if you lack it.
- A total takes two `signoz_query_metrics` calls. The rules for complete hours
  are under "Total usage over complete hours" in
  `signoz://metrics-aggregation-guide`. Both take `source: "meter"`,
  `stepInterval: 3600`, `timeAggregation: "increase"`, and
  `spaceAggregation: "sum"`. The default, `rate`, adds up to a wrong total.
  1. **Coverage:** `requestType: "time_series"` without `groupBy`. Tell the user
     which hours of the window are missing or marked `partial: true`: a total
     alone looks complete.
  2. **Total:** `requestType: "scalar"` with `reduceTo: "sum"`, and `start` and
     `end` on completed hours. If a result note says that SigNoz raised the
     step, align both to that step instead. Do not add a long series by hand.
- Compare the grouped sum with the same query without `groupBy`, and report any
  gap. If the user gave no range, use 24 hours: a one-hour window rarely holds a
  complete bucket.

## ClickHouse SQL

Send a `clickhouse_sql` query through `signoz_execute_builder_query` only when
no single builder query answers the question:

- a join on `trace_id`: two sets of logs, logs with traces, or spans of one
  trace (`c.parent_span_id = p.span_id`, or the first and last span per key);
- a value extracted from the log body with a regular expression or
  `JSONExtract*`, then grouped or counted. First check that
  `signoz_get_field_keys` with `signal: "logs"` and `fieldContext: "body"` does
  not list the path.

If such a query also compares two windows, read "Compare windows in ClickHouse
SQL" in `references/functions.md` first: a wrong bound gives a wrong count with
no error.

1. Read `signoz://dashboard/clickhouse-schema-for-logs`,
   `signoz://dashboard/clickhouse-schema-for-traces`, or both for the tables and
   column types. If the client cannot read them, or a type error stops you, load
   the `signoz-writing-clickhouse-queries` skill and use its local references.
   Load it too before SQL that reads the log body, and follow its step "For logs,
   find the body column": where SigNoz stores bodies as JSON, `body` is empty and
   the query matches nothing, without an error.
2. Bound every log and span table on `timestamp` and on
   `ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp`
   (`seen_at_ts_bucket_start` on a resource table). For `timestamp`, use
   `$start_timestamp_nano` and `$end_timestamp_nano` on logs, and
   `$start_datetime` and `$end_datetime` on traces. SigNoz fills all six from
   the request's `start` and `end`. Never write an epoch number: in milliseconds
   it overflows on the traces `timestamp`, and as a lower bound on
   `ts_bucket_start` it matches no rows with no error.
3. When the question names a service, namespace, or host, filter on its resource
   fingerprint. Use `GLOBAL IN` for a subquery on a distributed table. When you
   need columns from both sides, `GLOBAL JOIN` a small, time-bounded right side.
4. Leave your own variables unquoted, as in `= $service`, and set
   `query.variables` to `{"service":{"type":"text","value":"checkout"}}`. SigNoz
   adds the quotes to strings.
5. Aggregate in SQL and end with a `LIMIT`. Do not pull raw rows to join or
   count them yourself. A join returns one row per matching pair, which inflates
   `count()` with no error: reduce the side you take a value from to one row per
   `trace_id`, and count events with `uniqExact` on their key. Report how many
   events found no match, since an inner join drops them silently.
6. On `clickhouse_sql_unparseable` or `invalid ClickHouse SQL`, check the
   reported position, the aliases, and the bindings. Retry only with a fix that
   keeps the filters and the aggregation.
