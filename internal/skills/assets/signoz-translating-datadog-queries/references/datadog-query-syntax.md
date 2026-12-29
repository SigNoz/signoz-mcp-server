# Datadog query syntax, and what each part becomes in SigNoz

## Contents

- [Metric queries](#metric-queries)
- [Log queries](#log-queries)
- [Metrics Datadog generates from logs and spans](#metrics-datadog-generates-from-logs-and-spans)
- [Span queries](#span-apm-queries)
- [APM trace metrics](#apm-trace-metrics)

Three query languages appear in Datadog dashboards and monitors: metric
queries, log search, and span search. Formulas combine any of them.

## Metric queries

```
<space_agg>:<metric_name>{<scope>} by {<group_tags>}.<modifier>()
```

Worked breakdown:

```
sum:http.requests{env:prod,service:web,!status:2xx} by {host,version}.as_count().rollup(sum, 300)
│   │             │                                    │                │           └ time aggregation: sum per 300 s
│   │             │                                    │                └ treat as a count, not a rate
│   │             │                                    └ one series per host and version
│   │             └ filters, comma means AND
│   └ metric name
└ space aggregator: how series are combined
```

| Part | Values | SigNoz |
|---|---|---|
| Space aggregator | `avg`, `sum`, `min`, `max`; on distributions also `count`, `p50`, `p75`, `p90`, `p95`, `p99` | `spaceAggregation` (see `metric-types.md`) |
| Scope | `{*}` or a filter list | `filter.expression`; `{*}` means no filter |
| Group | `by {tag1,tag2}` | `groupBy`, one entry per tag, using the discovered field descriptor |
| `.as_count()` / `.as_rate()` | on COUNT and RATE metrics | `timeAggregation: increase` / `rate` |
| `.rollup(method, seconds)` | `avg`, `sum`, `min`, `max`, `count` | `timeAggregation` and `stepInterval` |
| `.fill(mode)` | `null`, `zero`, `linear`, `last`, optional limit in seconds | `zero` → `fillzero` function or the panel's `fillSpans`; `linear` / `last` → display-only, see the panel's `spanGaps`; `null` → nothing |

### Scope filters

| Datadog | SigNoz filter | Notes |
|---|---|---|
| `tag:value` | `key = 'value'` | |
| `a:x,b:y` or `a:x AND b:y` | `a = 'x' AND b = 'y'` | comma is AND |
| `a:x OR a:y` | `a IN ('x', 'y')` | or `(a = 'x' OR a = 'y')` |
| `a IN (x,y)` | `a IN ('x', 'y')` | |
| `!tag:value`, `NOT tag:value` | `key != 'value'` | Both sides also match series without the tag. Do not add `EXISTS`. |
| `a NOT IN (x,y)` | `a NOT IN ('x', 'y')` | |
| `tag:val*` | `key LIKE 'val%'` | |
| `tag:*val*` | `key CONTAINS 'val'` | |
| `tag:*` | `key EXISTS` | |
| `!tag:*` | `key NOT EXISTS` | |
| bare tag with no value (`{canary}`) | none | A valueless tag has no OTel form. `blocked`; ask what attribute carries it. |
| `$var` | `key IN $var` | `$var` stands for `<prefix>:<selected value>`; the key is the variable's prefix tag, resolved like any tag |
| `$var.value` | `$var` as a value | used when the author wrote `tag:$var.value` |
| `{$var}` where the variable default is `*` | filter omitted when "all" is selected | SigNoz treats ALL on a dynamic variable as no filter |

### Functions

A function wraps a query: `per_second(sum:x{*})`. SigNoz applies functions as
an ordered `functions` list on the query or formula. The SigNoz names below
are the canonical wire values (SigNoz also accepts them in lower case and stores them that way).

| Datadog | SigNoz | Grade effect |
|---|---|---|
| `abs()` | `absolute` | none |
| `log2()`, `log10()` | `log2`, `log10` | none |
| `cumsum()` | `cumulativesum` | none |
| `diff()`, `monotonic_diff()`, `per_second()`, `per_minute()`, `per_hour()`, `derivative()` | Apply the counter rule in [Step 4](../SKILL.md#step-4-translate) to the source reading. `diff()` on a gauge level maps to `runningdiff`. | Check the input, resets and rollup order. |
| `ewma_3()`, `ewma_5()`, `ewma_7()` | `ewma3`, `ewma5`, `ewma7` | none |
| `ewma_1()`, `ewma_10()`, `ewma_20()`, `ewma()` | nearest of `ewma3` / `ewma7` | approximate |
| `median_3()`, `median_5()`, `median_7()` | `median3`, `median5`, `median7` | none |
| `median_9()`, `median()` | nearest available | approximate |
| `timeshift(q, -N)` | `timeshift` with `N` seconds | none |
| `hour_before()` | `timeshift` 3600 | none |
| `day_before()` | `timeshift` 86400 | none |
| `week_before()` | `timeshift` 604800 | none |
| `month_before()` | `timeshift` 2419200 (28 days) | approximate; confirm the intended shift |
| `calendar_shift()` | nearest fixed `timeshift` | approximate |
| `clamp_min(q, v)`, `clamp_max(q, v)` | `clampmin`, `clampmax` with `v` | none |
| `cutoff_min(q, v)`, `cutoff_max(q, v)` | `cutoffmin`, `cutoffmax` with `v` | none |
| `default_zero()` | `fillzero` for gaps in returned time series | approximate. Datadog can interpolate gauges before filling. SigNoz does not create a missing series |
| `exclude_null()` | filter `<group key> EXISTS` | none |
| `top(q, N, 'mean'\|'max'\|…, 'desc')` | For display, `order` by the aggregation + `limit: N`. For monitors pass the ranking to the alert replay. | approximate if the window or ranking statistic differs |
| `round()`, `ceil()`, `floor()`, `pow()` | none (`ceil` and `floor` are not formula functions) | drop if only cosmetic and say so, else unsupported |
| `integral()`, `dt()`, `throughput()` | none | unsupported |
| `autosmooth()`, `weighted()`, `moving_rollup()` | none | drop smoothing, approximate |
| `anomalies()`, `outliers()`, `forecast()` | none in a dashboard query. In a monitor, `anomalies()` becomes a SigNoz anomaly alert rule (`signoz-migrating-datadog-monitors`). | dashboard: draw the base query, approximate |
| `trend_line()`, `robust_trend()`, `piecewise_constant()` | none | draw the base query, approximate |
| `count_not_null(q by {k})` ("how many hosts / pods report") | the same metric with `spaceAggregation: count` and no group-by: SigNoz counts the series | approximate: counts series that have a point in the step, not series whose value is non-null after aggregation |
| `count_nonzero()` | none (SigNoz cannot count groups by value) | unsupported; offer `count_not_null` behaviour if zeros are rare and say so |

Formula arithmetic (`+ - * /`, parentheses, constants) carries over directly.
SigNoz formula functions are `abs`, `exp`, `exp2`, `exp10`, `log`, `ln`,
`log2`, `log10`, `sqrt`, `cbrt`, trigonometric functions, and `now`.

Function names in the count, exclusion, interpolation, rank, algorithm, and
regression groups were not re-checked against the live Datadog docs when this
file was written. If a query uses a function missing from the table, treat it
as unsupported and report its name.

### Legacy and modern request shapes

Older widgets carry the query as one string; newer ones split it.

```json
{"q": "sum:http.requests{env:prod}.as_count() / sum:http.requests{*}.as_count()"}
```

```json
{
  "queries": [
    {"data_source": "metrics", "name": "query1", "query": "sum:http.requests{env:prod}.as_count()", "aggregator": "sum"},
    {"data_source": "metrics", "name": "query2", "query": "sum:http.requests{*}.as_count()", "aggregator": "sum"}
  ],
  "formulas": [{"formula": "query1 / query2 * 100", "alias": "Share %", "limit": {"count": 10, "order": "desc"}}],
  "response_format": "scalar"
}
```

- Rename `query1`, `query2` to `A`, `B`; the formula becomes `A / B * 100`.
- A legacy `q` with arithmetic holds several queries; split them the same way.
- `aggregator` → `reduceTo`. `alias` → `legend` (or the aggregation `alias`
  for table columns). `limit.count` / `limit.order` → `limit` / `order`.
- Queries that feed only a formula are hidden in Datadog. In SigNoz mark them
  `disabled: true` and leave `limit` / `order` off them.

## Log queries

```json
{
  "data_source": "logs", "name": "query1", "indexes": ["*"],
  "search": {"query": "service:web status:error @http.status_code:[500 TO 599] -@user.id:bot*"},
  "compute": {"aggregation": "count"},
  "group_by": [{"facet": "@http.url_details.path", "limit": 10, "sort": {"aggregation": "count", "order": "desc"}}]
}
```

Legacy widgets use `log_query` with the same `search` / `compute` /
`group_by` fields.

### Search string

| Datadog | SigNoz filter | Notes |
|---|---|---|
| terms separated by spaces | `AND` | |
| `A OR B`, `A AND B`, parentheses | same | |
| `-term`, `NOT term` | `NOT (…)` or the negative operator | |
| `service:web` (reserved attribute or tag, no `@`) | resolved key `= 'web'` | reserved: `host`, `source`, `service`, `status`, `trace_id`, `message` |
| `@attr:value` (facet / attribute) | resolved attribute `= 'value'` | discover with `fieldContext: attribute`, then `body` for JSON bodies |
| `status:error` | `severity_text = '<discovered value>'` | values differ in case and wording; discover them |
| `status:(error OR critical)` | `severity_text IN (…)` | |
| `@n:>100`, `@n:[100 TO 200]` | `n > 100`, `n BETWEEN 100 AND 200` | check the field is numeric |
| `@attr:val*` | `attr LIKE 'val%'` | |
| bare word `timeout` | `body CONTAINS 'timeout'` | Datadog matches the message attribute |
| `"exact phrase"` | `body CONTAINS 'exact phrase'` | |
| `*:value` (search all attributes) | `search('value')` | slow over wide ranges; approximate |
| `source:nginx` | none standard | `source` has no OTel equivalent; look for a collector-set attribute, else `blocked` |
| `index:main`, `indexes` | none | SigNoz has no log indexes; drop and note |

### Compute and group-by

| Datadog `compute` | SigNoz aggregation |
|---|---|
| `count` | `count()` |
| `cardinality` of `@f` | `count_distinct(f)` |
| `avg` / `sum` / `min` / `max` of `@f` | `avg(f)` / `sum(f)` / `min(f)` / `max(f)` |
| `pc50`…`pc99`, `median` of `@f` | `p50(f)`…`p99(f)` |
| `interval` (ms) | `stepInterval` (seconds) |

`group_by[].facet` → `groupBy`. `limit` and `sort` → `limit` and `order` on
the aggregation expression. Datadog applies the limit per facet in nested
group-bys; SigNoz applies one limit to the combined groups, so multi-facet
top-N is approximate.

## Metrics Datadog generates from logs and spans

Datadog creates some metrics itself; SigNoz stores nothing under those names.

| Kind | How to recognise it | SigNoz equivalent |
|---|---|---|
| `trace.*` APM metrics | name starts with `trace.` | a span query on entry spans (see "APM trace metrics" below). SigNoz's span metrics (`signoz_calls_total`, `signoz_latency.bucket`) or an OTel span-metrics connector (`traces.span.metrics.*`) exist too, but count every span: approximate |
| Log-based custom metrics | listed by `GET /api/v2/logs/config/metrics` | a log query built from that definition |
| Span-based custom metrics | listed by `GET /api/v2/apm/config/metrics` | a span query built from that definition |

For a custom metric, read its definition from Datadog rather than guessing
from the name. Each one has:
- `filter.query`: the log or span search. Translate it as in the sections on
  log and span queries.
- `compute.aggregation_type`: `count` becomes `count()`. `distribution` of
  `compute.path` becomes `avg`/`pNN` of that field, matching the metric
  query's aggregator.
- `group_by[].path`, each stored as the tag named `tag_name`: map them to the
  SigNoz fields, and map the metric query's tags through `tag_name`.

A query time window still applies: `.as_count()` on a count metric is
`count()` per step; the default rate is `count()` divided by the step.
Without read access to that endpoint, ask the user for the definition, and
grade nothing above approximate until it is confirmed.

Report that the result is computed from logs or spans at query time. Over
long ranges that is slower than a stored metric. If the user needs a stored
metric, it can be generated in the collector before ingestion (for example
the OTel `count` connector, or a span-metrics connector with the needed
dimensions). Do not set that up unasked.

## Span (APM) queries

```json
{
  "data_source": "spans", "name": "query1",
  "search": {"query": "env:prod service:web operation_name:http.request resource_name:\"GET /cart\" status:error"},
  "compute": {"aggregation": "pc95", "metric": "@duration"},
  "group_by": [{"facet": "resource_name", "limit": 10}]
}
```

Legacy widgets use `apm_query`. The search grammar is the log grammar.

| Datadog | SigNoz | Notes |
|---|---|---|
| `service:web` | `service.name = 'web'` | resource |
| `env:prod` | discovered environment key | `deployment.environment` or `deployment.environment.name` |
| `resource_name:"GET /cart"` | `name = 'GET /cart'` | Candidate only. The Datadog resource is close to the OTel span name; confirm with `signoz_get_field_values(name)`. |
| `operation_name:http.request` | none direct | Datadog's operation name is the instrumentation's span type. For incoming HTTP requests, use `kind_string = 'Server'` with an HTTP filter checked as under "APM trace metrics", and say that it is an approximation. Do not add the entry-span scope: a span search also returns server spans nested inside another. |
| `status:error` | `has_error = true` | |
| `status:ok` | `has_error = false` | |
| `@http.status_code:500` | `http.response.status_code = 500` | or `http.status_code` on older instrumentation; discover |
| `@http.status_code:5*` | `http.response.status_code >= 500` | numeric attribute; `response_status_code` is the string column |
| `@duration:>1s` | `duration_nano > 1000000000` | convert to nanoseconds |
| `span.kind:server`, `@span.kind:server` | `kind_string = 'Server'` | |
| "service entry spans" / top-level spans | `isEntryPoint = true OR isRoot = true` | the default scope of Datadog trace metrics |
| `@peer.service`, `@db.system`, other `@` tags | attribute of the same or OTel-renamed key | discover |
| compute `count` | `count()` | |
| compute `pc95` of `@duration` | `p95(duration_nano)` | result in ns |
| compute `avg` of `@duration` | `avg(duration_nano)` | |
| compute `cardinality` of `@usr.id` | `count_distinct(<resolved key>)` | |

Error rate over spans is two queries and a formula:

```
A: count()  filter: <scope> AND has_error = true
B: count()  filter: <scope>
F: A / B * 100
```

## APM trace metrics

`trace.<operation>.<suffix>` are metrics Datadog derives from service entry
spans. SigNoz stores no metric per operation. Translate to spans:

| Datadog metric | SigNoz span query (with the entry-span scope, except the client operations noted below) |
|---|---|
| `trace.<op>.hits` | `count()` (`.as_rate()` → `rate()`) |
| `trace.<op>.hits.by_http_status` | `count()`. The suffix makes the HTTP status tag available: filter or group by the status attribute only when the query does |
| `trace.<op>.errors` | `count()` with `has_error = true` |
| `trace.<op>.errors.by_http_status` | the errors query, with the same rule for the status attribute |
| `trace.<op>` with `p95:` (distribution) | `p95(duration_nano)` |
| `trace.<op>.duration` (legacy) with `avg:` | `avg(duration_nano)`; Datadog reports seconds |
| `trace.<op>.duration.by_service` | grouped by `service.name` |
| `trace.<op>.apdex` | unsupported in Query Builder |

`<op>` itself (`http.request`, `servlet.request`, `rack.request`) has no
SigNoz field. Narrow by `service.name` and the entry-span scope; add
`kind_string` when the operation implies one (`*.request` on the serving side
→ `Server`; database and outbound client operations → `Client`, and then drop
the entry-span scope because client spans are not entry spans).

Server entries include gRPC. For an HTTP operation, inspect the server spans of
the same service and window. Add `AND http_method != ''` if it separates HTTP
from RPC, and keep the same filter on errors and hits. If methods are missing or
overlap, use another HTTP filter that you checked, or grade the translation
`blocked` and say which evidence is missing.

The alternative is the span metrics `signoz_calls_total`,
`signoz_latency.bucket`, `signoz_db_latency_*`,
`signoz_external_call_latency_*`. They are cheaper over long ranges but count
every span and label them with `operation` (the span name) and `span.kind`.
Use them only on request and grade the result approximate.
