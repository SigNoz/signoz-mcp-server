---
name: signoz-translating-datadog-queries
description: "Translate one Datadog query (a metric query, a log search, a span/APM query, or a formula over them) into a SigNoz Query Builder query, resolve every metric and tag name against what the SigNoz workspace actually stores, and dry-run the result. Make sure to use this skill whenever the user pastes a Datadog query such as `avg:system.cpu.user{env:prod} by {host}` or `sum:trace.http.request.errors{service:web}.as_count()`, asks \"what is the SigNoz equivalent of this Datadog query\", \"convert this Datadog query\", \"how do I write this DD metric / log / APM query in SigNoz\", or when another Datadog migration skill needs a single query translated. Also use it for questions about how Datadog metric types, tags, and facets map onto SigNoz metric types and OpenTelemetry attributes. Use it even if they never say \"translate\" or \"convert\", for example when they paste a Datadog query and ask why SigNoz shows no data for it.\n"
metadata:
  argument-hint: <a Datadog query, or a Datadog widget/monitor query object>
---

# Translate a Datadog query

Translate one Datadog query and resolve its names against the workspace.
For a dashboard or monitor migration, load this skill once and apply it to
each query. The caller owns the dry run of the final panel or alert query.
Run Step 6 here for standalone translations. Translation is read-only.
Return findings to the caller for a nested query. Never submit feedback
from a translation or a dry run. To finish checking a query already
migrated on its own, hand the original and executed queries and replay
evidence to `signoz-verifying-datadog-migration` for the final check.
Preserve any read-only or no-feedback request.

## Prerequisites

This skill calls SigNoz MCP tools (`signoz_list_metrics`,
`signoz_get_field_keys`, `signoz_get_field_values`,
`signoz_execute_builder_query`, `signoz_query_metrics`,
`signoz_aggregate_traces`, `signoz_aggregate_logs`). Confirm the `signoz_*`
tools are available. If the client defers tools, load the discovery and
execution tools for the signals in this task in one tool search. Reuse
tools the caller has loaded. Offer `signoz-mcp-setup` if the tools are
unavailable. Avoid setup changes during audits and previews. Mark
untested queries unverified.

A Datadog connection is optional. Use it for metric metadata when the
source reading needs confirmation. Reuse each result for the same metric.

For a whole dashboard use `signoz-migrating-datadog-dashboards`. For a
native SigNoz query use `signoz-generating-queries`. If telemetry is
missing, explain the gap first. Suggest `signoz-migrating-datadog-instrumentation`
for collection changes. A translation request alone gives no permission to edit.

## The two rules that decide most translations

1. **The SigNoz side decides the shape, not the Datadog side.** The same
   Datadog metric can arrive in SigNoz as a gauge, a monotonic sum, or a
   histogram depending on how it is collected (OTel receiver, Datadog
   receiver, Prometheus scrape). Read the type from `signoz_list_metrics` and
   choose aggregations for that type. See
   [`references/metric-types.md`](references/metric-types.md).
2. **A name is resolved only by live output.** The tables in
   [`references/name-mapping.md`](references/name-mapping.md) produce
   *candidates*. A candidate becomes a resolution when a discovery tool returns
   it for the same signal in this conversation.

## Workflow

### Step 1: Parse the Datadog query

Identify the query family and pull it apart. If you need the grammar or a
worked example, read the section for that family in
[`references/datadog-query-syntax.md`](references/datadog-query-syntax.md).

| Family | How to recognise it | Parts to extract |
|---|---|---|
| Metric | `agg:metric.name{scope} by {tags}` | space aggregator, metric name, scope filters, group-by tags, `.as_count()` / `.as_rate()`, `.rollup()`, `.fill()`, wrapping functions, arithmetic |
| APM trace metric | a metric query whose name starts with `trace.` | same as metric, plus the operation name embedded in the metric name and the suffix (`hits`, `errors`, `duration`, `apdex`) |
| Logs | `data_source: logs`, or search text with `status:` / `@attr:` | search string, compute (aggregation + measure), group-by facets with limit and sort |
| Spans | `data_source: spans`, or search text with `resource_name:` / `operation_name:` | search string, compute, group-by facets |
| Formula | a `formulas` array, or arithmetic between queries | each referenced query (translate separately), the expression, limit/order |

Anything else (`rum`, `events`, `process`, `network`, `ci_pipelines`,
`security_signals`, `slo`, `cloud_cost`, `profiles`) has no SigNoz signal.
Report it as `unsupported` and stop.

Template variables (`$env`, `$service.value`) are not names to resolve. Keep
them as variables and record which tag key each one stands for.

### Step 2: Pick the SigNoz signal

| Datadog source | SigNoz signal | Notes |
|---|---|---|
| Metric (not `trace.*`) | metrics | |
| `trace.<op>.hits` / `.errors` / `.duration` / `trace.<op>` | **traces**, scoped to entry spans | Datadog trace metrics count service entry spans. Aggregate spans with `(isEntryPoint = true OR isRoot = true)`. Add `AND kind_string = 'Server'` for incoming calls, which include gRPC. For HTTP, database, and outbound client operations, see "APM trace metrics" in `references/datadog-query-syntax.md`. The span metrics `signoz_calls_total` / `signoz_latency.bucket` count every span, so use them only when the user accepts that difference or needs longer retention. |
| `trace.<op>.apdex` | none in Query Builder | `unsupported`; a ClickHouse SQL panel can compute it (`signoz-writing-clickhouse-queries`). |
| Metric that Datadog generated from logs or spans (log-based or span-based custom metric) | **logs** or **traces** | Not stored in SigNoz. Read its definition from Datadog (filter, compute, group-by) and translate that query. See "Metrics Datadog generates from logs and spans" in `references/datadog-query-syntax.md`. |
| Logs | logs | |
| Spans | traces | |

### Step 3: Resolve names against the workspace

Resolve every metric name, tag key, and filter value.

Reuse evidence only within this run for the same source org, workspace,
service, environment and collection route. In a coordinated migration,
including nested dashboard and monitor calls, use the caller's fresh
in-memory mapping. Skip all disk mapping reads and writes. Rediscover after
a scope, version or route change. Confirm fresh scoped data before handover.

For standalone calls treat saved entries, including `confirmed` and
`decided-by-user`, as candidates. Recheck them and any missing names against
live discovery once per scope. Flag stale decisions instead of replacing them.
Follow [`references/workspace-mapping.md`](references/workspace-mapping.md)
for workspace checks and persistence. An audit or preview writes nothing.

Send independent reads as multiple tool calls in the same assistant
message when the client supports it. Load the relevant guides while
discovery runs. First send catalog searches for distinct metric names and
key discovery for known signals. Then send metric-scoped key lookups and
value lookups as soon as their metric and key scopes are known. Wait for
results before sending any call whose arguments depend on them.

Resolve each tag **per metric**: the same Datadog tag can be a resource
attribute on one metric and a point attribute on another. DogStatsD and StatsD
can have `service` and `env` as point attributes. OTLP often has resource
`service.name`. An environment can sit under `deployment.environment.name`
or the older `deployment.environment`. If the keys cover complementary parts
of the same verified population, filter on both (`(a = 'prod' OR b = 'prod')`).
Check overlapping records for conflicts first. Hold conflicting selections.
For a negated filter, negate the whole group
(`NOT (a = 'prod' OR b = 'prod')`). `a != 'prod' OR b != 'prod'` lets the
excluded value back in through the key a series lacks.

For each name try, in order:

1. **Same name.** A receiver, namespace or transform can rename a series.
   Search for the original name first with
   `signoz_list_metrics(searchText: "<one distinctive word>")`.
2. **Candidate from the mapping tables** in
   [`references/name-mapping.md`](references/name-mapping.md).
3. **Keyword search.** One distinctive word of the metric name
   (`searchText: "cpu"`), or `signoz_get_field_keys(signal, searchText)` for a
   tag.
4. **Generated in Datadog?** Before blocking, check whether Datadog generated
   the metric from logs or spans (see Step 2). If so, translate its definition
   instead of looking for a stored metric.
5. **Resolve or block.** Narrow candidates by source, unit and observed groups.
   Return remaining conflicts together with the affected queries. If nothing
   matches, mark the name `blocked` and say what was searched.

One `signoz_list_metrics` substring search can cover several candidates
with a shared distinctive substring. Reuse each returned exact match and
its type, temporality, monotonicity and unit. Narrow or search again for
unresolved candidates when the search or time range may have missed them.

For a histogram suffix, search the base name before considering a rename.
Check for the original series, `.bucket`, `.sum` and `.count`. If the average
is absent, divide the increases of the matching sum and count with identical
groups and steps. Explain how weighting can change the result. Without
those series, describe the missing inputs and hold the query. Do not run
an unrelated metric as a diagnostic. Equal units or values cannot prove a
rename. For a percentile, look for an explicit bucket series, a retained
delta exponential histogram or a matching stored quantile. Min, max, sum
and count alone cannot recover a percentile. Offer a verified mean
or maximum only as a labeled alternative. If the entire family is absent,
ask how it was collected and whether the destination kept its histogram.
See [metric types](references/metric-types.md).

For tag keys, scope discovery to the signal and metric you are querying:
`signoz_get_field_keys(signal: "metrics", metricName: "<resolved metric>")`.
A scoped response can confirm several keys. Check it for every needed
name and context before sending more searches. If the list was cut, use
narrow searches for missing keys. Check both old and new environment keys
when they could hold the value. Keep the scope when reusing evidence across
formula inputs or panels.

For filter values, call `signoz_get_field_values` on the resolved key and
context. When the candidate key and context are known, a matching value
from that scoped lookup also confirms the key. Use key discovery if you
still need its descriptor or must distinguish candidates. Reuse a value
result for the same signal, metric, context, key and covered literals or
variable samples. Narrow a cut list before concluding a value is missing.
Workspace-wide values may belong to another service. For a renamed span
attribute such as `db.system` and `db.system.name`, check both keys even
when the old key lists the requested value. Compare counts under the
original service and filters in the same window. Keep the verified key
or combine complementary populations as above. Never add an entry-span
filter to an ordinary span search.

For a field used only for grouping, use its discovered descriptor and
report observed groups from the dry run. List values separately if needed
for a filter, a template variable, or to decide a mapping.

Use [standard tag mappings](references/name-mapping.md#resource-tags) and
the effective deployment or Collector configuration before asking about an
alias. For example, map `env:prod` to `deployment.environment.name=production`
automatically when the deployment explicitly links those values and a fresh
scoped query selects the intended group and excludes its neighbor. Record the
evidence and reuse it within this scope. An equivalent spelling in another
metric, service or environment needs its own evidence.

Datadog lowercases values. A single near match or successful query alone
cannot establish equivalence. With one unresolved candidate, a diagnostic
dry run may show its effect. Mark it unconfirmed and keep the grade `blocked`.
With several candidates or none, skip that dry run. Return unresolved choices
to the calling skill for one combined review. In standalone use ask once
about remaining conflicts and report missing data separately.

Record each resolution as
`<datadog name> → <signoz name> (<how it was confirmed>)`.

For coordinated runs, test the complete selector against an included
group, an excluded neighbor and records without the field. Preserve the
source's missing-tag behavior, especially for negative matches. A rare
event with no recent matches needs a known occurrence or an approved
replay. Never remove a predicate to make a query return data.

### Step 4: Translate

Before writing Query Builder JSON, open the guide once per signal used.
Read `signoz://metrics-aggregation-guide` for metrics,
`signoz://traces/query-builder-guide` for traces, and
`signoz://logs/query-builder-guide` for logs. Read
`signoz://query-builder/examples` if you still need a complete request.
If resources are unavailable, use the tool schema and
[`references/signoz-data-model.md`](references/signoz-data-model.md).

#### Read counters in their Datadog form

For each counter or change function, follow wrappers through formula aliases.
A change function suggests a running total. For the input, use explicit
Datadog metadata (when connected), then a documented example below, then a
title or unit that specifies the reading of a bare query. `GAUGE`, a blank
per-unit and generic count wording leave the input open.

| Datadog query | Equivalent SigNoz cumulative counter |
|---|---|
| Bare running total / per-second rate / per-interval count | `latest` / `rate` / `increase` |
| `per_second` or `derivative` / `per_minute` / `per_hour` on a running total | `rate` / `rate` × 60 / `rate` × 3600. Check signed drops, resets and rollup order. |
| `diff` or `monotonic_diff` on a running total | `increase` per aligned step. Grade approximate if signed drops, resets or rollup order differ. |
| `.as_count()` / `.as_rate()` on COUNT or RATE | `increase` per step / `rate`. On GAUGE keep the base reading. |
| Bare DogStatsD or StatsD count (statsd receiver scope, or attribute `metric_type = counter`) | `rate`. Datadog stores it as a per-second RATE. Only `.as_count()` makes it `increase`. |

Apply operations from the inside out. On a rate, interval count or level, take
the change after reconstructing that input (`diff` → `runningdiff`, per-time
change → divide by elapsed seconds, then scale). Report unsupported operations.
If the input is unclear, choose the reading best supported by the metric
name, the SigNoz description and the integration it comes from. An Agent
integration gauge is a running total or a per-second rate. An OTel counter
exported to Datadog is an interval count. Grade it `approximate` and give the
alternate reading and one check that would settle it, such as the check's
submit method.

| Datadog examples | Base reading |
|---|---|
| Redis `redis.keys.expired`, `redis.keys.evicted`, `redis.net.rejected` | Running total |
| Redis `redis.net.commands`, `redis.cpu.sys` / `.user`, `redis.stats.keyspace_hits` / `_misses`, DogStatsD counts | Per second |

Compare the source reading and unit with the discovered SigNoz type,
temporality and unit. If the target already stores the desired values, use
its own rollup. See the applicable aggregation and unit sections in
[`references/metric-types.md`](references/metric-types.md) for other types
or receiver paths.

Verify what a single source series measures before copying its space
aggregation. Inspect target dimensions for a split into disjoint parts.
Rebuild an additive total by summing the parts per source entity after
computing each counter's rate or increase. Then apply the requested
aggregation across those entities. Avoid summing replicas or combining
parent totals with their children. If the second aggregation is needed
and unavailable, flag the difference. Map the remaining query parts below.

| Datadog part | SigNoz part |
|---|---|
| Space aggregator prefix (`avg:`, `sum:`, `max:`, `min:`) | `spaceAggregation` over equivalent contributors |
| Rollup method (explicit `.rollup(method, s)` or the type default) | Preserve the counter operation above and check any additional rollup. For other metrics choose `timeAggregation` for the **SigNoz** type. |
| Rollup interval | `stepInterval` (metrics minimum is 60 s) |
| Percentile aggregator (`p95:`) on a distribution | Use the discovered histogram and the [percentile checks](references/metric-types.md#aggregation-mapping) for the source rollup. |
| `{a:x,b:y}` | `filter.expression`: `a = 'x' AND b = 'y'` with resolved keys |
| `by {tag}` | `groupBy` with the field descriptor returned by discovery |
| Formula `query1 / query2` | `builder_formula` over named builder queries (`A / B`) |
| Widget `aggregator` | `reduceTo` on scalar requests |
| Monitor time aggregator | the calling skill maps the rule's window and threshold reducer |
| Other wrapping functions | SigNoz query function if one exists, else `unsupported` |

The per-type aggregation table, the function table, and the filter operator
table are in [`references/metric-types.md`](references/metric-types.md) and
[`references/datadog-query-syntax.md`](references/datadog-query-syntax.md).

Negation: Datadog `!tag:value` also matches series that lack the tag. SigNoz
`!=` behaves the same way, so translate it directly and do **not** add an
`EXISTS` guard, which would change the result.

Record the final units after arithmetic. A panel unit only changes display.
Use a formula when the numeric series must be rescaled. For a reconstructed
metric, verify that inputs cover the same entities and check which
aggregation happens before the formula. A ratio of sums weights contributors
by the denominator. For native Trace Analytics `@duration`, both it and
SigNoz `duration_nano` are in nanoseconds. Check other duration measures
individually.

### Step 5: Grade the translation

Give every query exactly one grade:

| Grade | Meaning |
|---|---|
| `exact` | Same data, same aggregation semantics. Small step-alignment differences are expected. |
| `approximate` | Runs and answers the same question, but a known semantic difference remains. State it in one sentence. |
| `unsupported` | No SigNoz equivalent for the source, function, or data. Nothing was produced. |
| `blocked` | A name could not be resolved, or the data is not in SigNoz. List what was searched. |

**ClickHouse SQL fallback.** When the Query Builder cannot express the query
(apdex, a field inside an unparsed JSON body, arithmetic the builder lacks)
but SQL can, offer a `clickhouse_sql` query and label it `SQL fallback`. Grade
it at most `approximate`. A SQL panel does not follow dashboard variables
unless you template them, and it bypasses the builder's metric-type handling.
The Query Builder translation itself stays `unsupported`. Report both.
Before writing the SQL, read the schema and the example for the signal:
`signoz://dashboard/clickhouse-schema-for-metrics` with
`signoz://dashboard/clickhouse-metrics-example`,
`signoz://dashboard/clickhouse-schema-for-traces` with
`signoz://dashboard/clickhouse-traces-example`, or
`signoz://dashboard/clickhouse-schema-for-logs` with
`signoz://dashboard/clickhouse-logs-example`. If the client cannot read
resources, follow `signoz-writing-clickhouse-queries` for traces and logs.
That skill has no metrics schema, so grade a metrics SQL fallback `blocked`
and say that the schema could not be read.

Always `approximate`, never `exact`:

- Percentiles. Datadog distributions use DDSketch; SigNoz interpolates within
  histogram buckets.
- `avg:` / `max:` over a Datadog histogram's `.95percentile` series. Datadog
  aggregates per-host percentiles; SigNoz merges buckets first.
- `trace.*` metrics answered from spans when span sampling differs from
  Datadog's or equivalence is unverified. Trace Analytics monitors use spans
  that directly match a custom retention filter. A SigNoz span query covers
  its own ingested population. Keep the source span filters and grade the
  translation approximate if the populations differ or are unverified.
- Reconstructed metrics when source and target coverage, rollups or
  contributor weighting differ or are unverified.
- Any query where a function was omitted or its behavior changed.
- Ratios when the reduction order changes. Datadog metric monitors with
  `.as_count()` sum before division. The classic evaluation path divides first.
  Compare the source order with the SigNoz formula and its reducer.

### Step 6: Dry-run

For a monitor, hand the query to the monitor skill's Step 7 without
display limits or ordering. If the alert itself ranks groups, also pass
the ranking statistic, direction, group count and window for replay.

For a dashboard, hand the resolved builder query to the dashboard skill's
Step 6. That step tests the finished panel using its final request type,
limits, order and variable wiring.

For a standalone translation, dry-run the final query over the requested
window or the last hour with the matching signal tool or
`signoz_execute_builder_query`. To convert a relative window for the
builder, copy Unix-ms `start` and `end` from the `window queried` note of
an earlier call with the matching `timeRange`. If needed, run a scoped
signal query with that `timeRange` first. Use the request type the result
needs, such as `time_series` or `scalar` with `reduceTo`. For ClickHouse SQL,
keep the unquoted placeholders and bind discovered values in `query.variables`.
For builder queries, replace each `$variable` with one discovered value in
the dry-run copy only.

Use a positive `limit` and an `order` accepted by the signal and request
type on standalone builder outputs and formulas. For aggregate builder
queries, use the actual aggregation expression or a group-by key.
`__result` also works for metrics and formulas. For raw logs or traces, use
the signal guide's row ordering. Leave bounds unset on inputs referenced
by a formula so they do not drop groups before it runs.

- Server or validation error → fix and retry; never return a query that errors.
- Empty result → check for renamed fields in the same scope, then widen
  the window once to suit the signal's cadence. If still empty, grade
  `blocked` and report both windows. Keep every source filter.
- Data returned → record `returns data` with the window. For metrics check
  `data.meta.stepIntervals` and warnings for each input, including hidden
  ones. Compare like buckets. If SigNoz raised a required rollup and you
  cannot align it, report the difference and withhold an exact grade.

With Datadog connected, run the Datadog query and the SigNoz query over the
same window and compare the values. Scope the Datadog query to the same hosts
or instances: with `{*}`, a shared account also returns other teams' systems
under the same metric names. A dry run proves the query executes; it
does not prove the numbers match.

### Step 7: Report

Return one record per query, in this order: the outcome first (the grade and
what the dry run returned, with the next action when one is needed), then the
source query, the translation, the names and the query object. Callers rely on
these fields:

```
Grade:     approximate: answered from spans, so it follows span sampling.
Dry run:   returns data, last 30 minutes.
Datadog:   sum:trace.http.request.errors{env:prod,service:checkout}.as_count()
           / sum:trace.http.request.hits{env:prod,service:checkout}.as_count()
Signal:    traces (HTTP server entries)
SigNoz:    A = count() where has_error = true AND <scope>
           B = count() where <scope>
           F = A / B
           <scope> = service.name = 'checkout' AND deployment.environment = 'prod'
                     AND (isEntryPoint = true OR isRoot = true)
                     AND kind_string = 'Server' AND http_method != ''
Names:     trace.http.request.* → spans (metric not stored in the workspace)
           http_method → set on checkout's HTTP requests only, in the checked window
           service → service.name (resource, traces)
           env → deployment.environment (resource, traces; value 'prod' present)
Query:     <the exact query object passed to signoz_execute_builder_query>
```

Include the full query object when resolved. If a migration skill is the
caller, pass this record within the migration and mark the dry run
pending until the caller tests the final payload. Show a standalone user
each fact once next to the executed query object.

## Guardrails

- **Never invent a name.** Mapping tables give candidates; discovery confirms.
- **Never carry a key across signals.** Resolve tags per signal and per metric.
- **Never silently drop a function, a filter, or a group-by.** If it cannot be
  translated, say so and lower the grade.
- **Never return an untested query as verified.** If the dry run could not
  run, say that instead.
- Explain any missing data and recommend only verified collection changes.
- **Read-only.** This skill creates nothing. Saving a panel or alert belongs
  to the dashboard and monitor skills.
- **One query per invocation.** A formula counts as one query; a dashboard
  does not.

## References

- [`references/signoz-data-model.md`](references/signoz-data-model.md): how SigNoz stores metrics, traces, and logs, for a Datadog reader.
- [`references/metric-types.md`](references/metric-types.md): SigNoz metric types, Datadog metric types, and the aggregation mapping between them.
- [`references/datadog-query-syntax.md`](references/datadog-query-syntax.md): Datadog metric, log, and span query grammar, filters, and functions.
- [`references/name-mapping.md`](references/name-mapping.md): Datadog tags, reserved attributes, and metric names → OpenTelemetry candidates.
- [`references/workspace-mapping.md`](references/workspace-mapping.md): the per-workspace mapping memory file: format, when to read and write it.
