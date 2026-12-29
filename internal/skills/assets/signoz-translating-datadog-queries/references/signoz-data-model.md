# The SigNoz data model, for a Datadog reader

## Contents

- [Three signals, three sets of field names](#three-signals-three-sets-of-field-names)
- [Field contexts](#field-contexts)
- [Metrics](#metrics)
- [Traces](#traces)
- [Logs](#logs)
- [Filter expression syntax (all signals)](#filter-expression-syntax-all-signals)
- [Request types](#request-types)
- [What storage changes in a translation](#what-storage-changes-in-a-translation)

This file explains the differences that change how a query is written. It is
not the schema. The schema lives in the SigNoz MCP resources, which track the
server; read those before writing query JSON:

| Need | Resource |
|---|---|
| Metric aggregations, `reduceTo`, formulas, step interval | `signoz://metrics-aggregation-guide` |
| Trace filters, built-in span fields, entry-span scope | `signoz://traces/query-builder-guide` |
| Log filters, `body`, `search()`, JSON paths | `signoz://logs/query-builder-guide` |
| Complete query requests per signal and request type | `signoz://query-builder/examples` |
| Filter operators, functions, legends | `signoz://dashboard/query-builder-example` |
| Dashboard and panel JSON | `signoz://dashboard/instructions`, `signoz://dashboard/widgets-instructions`, `signoz://dashboard/widgets-examples` |

## Three signals, three sets of field names

Datadog applies one tag set (`env`, `service`, `host`, …) across metrics, logs,
and traces. SigNoz stores three signals with OpenTelemetry names, and a key
that exists on one signal may be missing on another. Discover keys per signal.

| | Metrics | Traces | Logs |
|---|---|---|---|
| What a query aggregates | a named metric | spans | log records |
| Aggregation | `metricName` + `timeAggregation` + `spaceAggregation` | expression: `count()`, `p99(duration_nano)`, `avg(<field>)` | expression: `count()`, `count_distinct(<field>)`, `avg(<field>)` |
| Filter | `filter.expression` string | `filter.expression` string | `filter.expression` string |
| Free-text search | none | `search('…')` | `body CONTAINS '…'`, `search('…')` |
| Key discovery | `signoz_get_field_keys(signal: "metrics", metricName)` | `signoz_get_field_keys(signal: "traces", fieldContext)` | `signoz_get_field_keys(signal: "logs", fieldContext)` |

## Field contexts

Every field belongs to a context. Discovery returns it, and `groupBy` /
`selectFields` entries must carry it.

| Context | What it holds | Datadog analogue |
|---|---|---|
| `resource` | Attributes of the emitting entity: `service.name`, `host.name`, `k8s.namespace.name`, `deployment.environment` | Host and unified-service tags (`service`, `host`, `env`, `kube_namespace`) |
| `attribute` | Per-span or per-record attributes: `http.response.status_code`, `db.system` | Span tags and log facets (`@http.status_code`) |
| `span` | Built-in span columns: `name`, `duration_nano`, `has_error`, `kind_string`, `trace_id` | Span core fields: `resource_name`, `@duration`, `status`, `span.kind` |
| `log` | Built-in log columns: `body`, `severity_text`, `timestamp`, `trace_id` | Reserved log attributes: `message`, `status`, `trace_id` |
| `body` | Fields inside a JSON log body | Nested log attributes |

Metric labels are different: resource and data-point attributes are merged
into one label set per metric, written with no context prefix.

Prefer resource attributes in filters; they are the indexed path.

## Metrics

- A metric has a **type** (gauge, sum, histogram, exponential histogram,
  summary), a **temporality** (cumulative, delta), and for sums an
  **isMonotonic** flag. `signoz_list_metrics` returns all three plus the unit.
- Aggregation is two steps: **time aggregation** inside each series per step,
  then **space aggregation** across series. Datadog has the same two steps
  under the names *rollup* and *space aggregator*.
- An explicit histogram named `X` is stored as `X.bucket` (histogram) plus the counters
  `X.count` and `X.sum`, and sometimes gauges `X.min` / `X.max`. Suffixes use a
  dot, never an underscore. Query `X.bucket` for percentiles.
- Metric names keep their OTel dots (`system.cpu.time`). Prometheus-scraped
  metrics keep underscores (`http_requests_total`). Both forms can coexist.
- Minimum step for metrics is 60 seconds.

Details and the Datadog mapping: [`metric-types.md`](metric-types.md).

## Traces

- Queries aggregate **spans**. There are no per-operation trace metrics like
  Datadog's `trace.<operation>.hits`; the equivalent is a span aggregation.
- For service entries filter `(isEntryPoint = true OR isRoot = true)`.
  Roots can be of any kind. For inbound calls add `AND kind_string = 'Server'`.
  This includes gRPC. For HTTP only, verify the HTTP operation or attributes.
- Errors are `has_error = true`. Duration is `duration_nano` (nanoseconds).
  The span name is `name`. The span kind is `kind_string`
  (`Server`, `Client`, `Internal`, `Producer`, `Consumer`).
- SigNoz also derives span metrics (`signoz_calls_total`,
  `signoz_latency.bucket`, …). They count every span and are labelled with
  `operation` (the span name) and `span.kind`.

## Logs

- The message is `body`. Severity is `severity_text` (and `severity_number`).
- Text search always names a field: `body CONTAINS 'timeout'`. A bare word
  does not work.
- Resource fields such as `service.name` are present only if the collector
  sets them; check before filtering.

## Filter expression syntax (all signals)

One string, SQL-like: `key = 'value' AND other.key IN ('a', 'b')`.

Operators: `=`, `!=`, `<`, `<=`, `>`, `>=`, `IN`, `NOT IN`, `LIKE`, `ILIKE`,
`CONTAINS`, `REGEXP`, `BETWEEN`, `EXISTS`, and their `NOT` forms. Combine with
`AND`, `OR`, parentheses. String values are single-quoted. `LIKE` uses `%` and
`_` wildcards.

Negative operators also match records where the field is missing.

## Request types

| Datadog `response_format` / use | SigNoz `requestType` |
|---|---|
| `timeseries` | `time_series` |
| `scalar` (query value, top list, table, pie) | `scalar`, with `reduceTo` on each metric query |
| `event_list` (log or span stream) | `raw` |
| heatmap widget | `heatmap` |

## What storage changes in a translation

1. **Percentiles.** Check for a matching quantile or a histogram with its
   distribution intact. A retained delta exponential histogram supports
   [per-step percentiles](metric-types.md#aggregation-mapping) without an
   explicit `X.bucket` series. A sum and count give only a mean.
2. **Span scope.** Match the source operation. Unfiltered SigNoz queries
   count every span. An entry filter can exclude the very client spans a
   database or outbound operation measures.
3. **Long windows read rollups.** Small differences over 30 days are expected.
   Do not fail a check on them alone.
4. **Dropped labels.** A label dropped by a reduction rule is not in the series.
   Report the panel as blocked for that `by {}`. Do not drop the group-by
   silently.
5. **Exceptions.** Datadog error-tracking queries go to the Exceptions data
   (`signoz_error_index_v2`), not to span `status_code` alone.
