# Metric types: Datadog → SigNoz

## Contents

- [SigNoz metric types](#signoz-metric-types)
- [Datadog metric types](#datadog-metric-types)
- [Aggregation mapping](#aggregation-mapping)
- [Rollup interval and step](#rollup-interval-and-step)
- [Reducing to one value](#reducing-to-one-value)
- [Units](#units)
- [Datadog integration gauges](#datadog-integration-gauges)

Choose aggregations from the **SigNoz** metric type returned by
`signoz_list_metrics`. Decide the Datadog reading from the input and the
query operation in Step 4 of [the query skill](../SKILL.md#step-4-translate).

## SigNoz metric types

| Type (as returned) | Also called | Temporality | Valid `timeAggregation` | Valid `spaceAggregation` |
|---|---|---|---|---|
| `gauge` | Gauge | none | `latest`, `sum`, `avg`, `min`, `max`, `count`, `count_distinct` | `sum`, `avg`, `min`, `max`, `count` |
| `sum`, `isMonotonic: true` | Counter | cumulative or delta | `rate`, `increase`, `latest` on a cumulative counter for the running total | `sum`, `avg`, `min`, `max`, `count` |
| `sum`, `isMonotonic: false` | UpDownCounter | cumulative or delta | `avg`, `sum`, `min`, `max`, `count`, `count_distinct` | `sum`, `avg`, `min`, `max`, `count` |
| `histogram` | Explicit-bucket histogram, stored as `X.bucket` + `X.count` + `X.sum` | cumulative or delta | leave empty | `p50`, `p75`, `p90`, `p95`, `p99` |
| `exponential_histogram` | Retained exponential histogram | delta only | leave empty | per-step percentile from `signoz://metrics-aggregation-guide` |
| `summary` | Prometheus summary, `X.quantile` + `X.count` + `X.sum` | | set both explicitly | set both explicitly |

Notes that matter during translation:

- Leave `temporality` out of the query; SigNoz resolves it from metadata.
- `rate` and `increase` on a gauge run but measure change in the value. Use
  them on a gauge only when the Datadog query did the same (`diff()`,
  `derivative()`).
- Percentile space aggregation works only on a histogram.
- A scalar request needs `reduceTo` on every metric query: `last`, `max`,
  `min`, `avg`, `sum`, `count`, `median`.
- PromQL cannot read delta series. Prefer the Query Builder.

`signoz://metrics-aggregation-guide` is authoritative if it disagrees with
this table.

## Datadog metric types

Datadog has submission types and in-app (stored) types. The in-app type drives
how a query behaves.

| Submitted as | Stored in-app as | What a query sees |
|---|---|---|
| COUNT (Agent check, API) | COUNT | events per interval |
| COUNT (DogStatsD `increment` / `count`) | RATE | events per second |
| RATE | RATE (GAUGE from an Agent check) | per-second value |
| GAUGE | GAUGE | last value per interval |
| SET | GAUGE | count of unique values per interval |
| HISTOGRAM (Agent-side) | five separate metrics: `X.avg` GAUGE, `X.count` RATE, `X.median` GAUGE, `X.95percentile` GAUGE, `X.max` GAUGE | pre-computed per host; `sum` and `min` are optional extras |
| DISTRIBUTION (server-side, DDSketch) | DISTRIBUTION, queried as `avg:X`, `count:X`, `sum:X`, `min:X`, `max:X`, and `p50:`…`p99:` when percentiles are enabled | computed across all hosts |

Source: <https://docs.datadoghq.com/metrics/types/>

Without a Datadog connection the type is not in the query text. Infer it:

| Clue in the query | Likely Datadog type |
|---|---|
| `.as_count()` or `.as_rate()` | COUNT or RATE |
| `p95:` / `p99:` prefix | DISTRIBUTION |
| Name ends in `.95percentile`, `.median`, `.avg`, `.max`, `.count` and siblings exist | HISTOGRAM |
| Wrapped in `per_second()`, `per_minute()`, `per_hour()`, `diff()`, `monotonic_diff()`, `derivative()` | The query takes a change. A running total is one possible input. |
| None of the above | The query alone leaves the type open. |

Mark an inferred type as inferred in the report.

### COUNT or RATE, when the query has no `.as_count()` / `.as_rate()`

Use Step 4 of [the query skill](../SKILL.md#step-4-translate) first. When
deciding between an interval count and a per-second rate, the step length
changes the value (60× at a 1-minute step). These collection paths can help:

1. **DogStatsD/StatsD:** the series can have scope
   `…/statsdreceiver` or the attribute `metric_type = counter`. A DogStatsD
   count is stored in Datadog as **RATE**, so use `timeAggregation: rate`
   for bare queries on an equivalent SigNoz sum.
2. **Same name through the Datadog receiver:** use the target temporality to
   reproduce the known source reading (delta sum from a DogStatsD count → `rate`).
3. **OTel counter exported to Datadog as COUNT:** use `increase` with the
   step equal to the Datadog rollup. When the source export path is unknown,
   follow the approximate fallback in Step 4.

State the unit of the result in the report: "per second" or "per <step>".

## Aggregation mapping

Datadog's query is `<space aggregator>:<metric>{…}` with an implicit or
explicit rollup. The prefix is the *space* aggregator. The *time* aggregator
is the rollup method, which defaults to `avg` for GAUGE and `sum` for COUNT
and RATE.

| Datadog query | SigNoz type found | `timeAggregation` | `spaceAggregation` | Grade |
|---|---|---|---|---|
| `avg:g{…}` on a GAUGE | gauge | `avg` | `avg` | exact |
| `sum:g{…}` on a GAUGE | gauge | `avg` | `sum` | exact |
| `max:g{…}.rollup(max, 300)` | gauge | `max`, step 300 | `max` | exact |
| `avg:g{…}` on a GAUGE | sum, not monotonic | `avg` | `avg` | exact |
| Bare GAUGE known to hold a running total | sum, monotonic, cumulative | `latest` | as in Datadog | exact for the running total when rollups agree |
| Bare GAUGE known to hold a per-second rate | sum, monotonic, cumulative | `rate` | as in Datadog | exact when rollups agree |
| `sum:c{…}.as_count()` | sum, monotonic | `increase` | `sum` | exact |
| `sum:c{…}.as_rate()` | sum, monotonic | `rate` | `sum` | exact |
| `sum:c{…}` on COUNT, no modifier | sum, monotonic | `increase` | `sum` | exact |
| `sum:c{…}` on RATE, no modifier | sum, monotonic | `rate` | `sum` | exact |
| `per_second(…)`, `per_minute(…)`, `per_hour(…)`, `derivative(…)` on a running total | sum, monotonic, cumulative | `rate`, scaled for minute or hour | as in Datadog | compare reset handling and rollup order |
| `diff(…)`, `monotonic_diff(…)` on a running total | sum, monotonic, cumulative | `increase` | as in Datadog | approximate if signed drops, resets or rollup order differ |
| `sum:c{…}.as_count()` | gauge (arrived via a path that lost the type) | no valid `increase` | | approximate: use `sum` time aggregation and say the type differs, or ask the user to fix collection |
| `p95:d{…}` on a DISTRIBUTION | histogram `d.bucket` | empty | `p95` | approximate (sketch vs buckets) |
| `p95:d{…}` on a DISTRIBUTION | retained delta `exponential_histogram` under its discovered name | empty | `p95` | approximate per step |
| `avg:d{…}` on a DISTRIBUTION | counters `d.sum`, `d.count` | `increase` on both | `sum` on both, formula `A / B` | exact |
| `count:d{…}` | counter `d.count` | `increase` | `sum` | exact |
| `sum:d{…}` | counter `d.sum` | `increase` | `sum` | exact |
| `max:d{…}` / `min:d{…}` | gauge `d.max` / `d.min` if stored | `max` / `min` | `max` / `min` | exact if stored, else unsupported |
| `avg:h.95percentile{…}` (HISTOGRAM) | histogram `h.bucket` | empty | `p95` | approximate (average of per-host p95 vs merged buckets) |
| `avg:h.median{…}` | histogram `h.bucket` | empty | `p50` | approximate |
| `avg:h.avg{…}` | counters `h.sum`, `h.count` | `increase` | `sum`, formula `A / B` | approximate (average of averages vs weighted) |
| `sum:h.count{…}.as_count()` | counter `h.count` | `increase` | `sum` | exact |
| `max:h.max{…}` | gauge `h.max` if stored | `max` | `max` | exact if stored |

Check the source statistic, grouping, unit and rollup against the applied
steps in the same window. A mean of step p95s cannot recover a window p95.
For an exponential histogram, reject cumulative temporality and hold an
unknown temporality until discovery confirms delta. If only count, sum,
min and max remain, report the missing percentile as unsupported.

If the same-name Datadog metric is stored in SigNoz (Datadog receiver path),
its SigNoz type follows the Datadog in-app type: the five HISTOGRAM series
arrive as five separate gauge/sum metrics and translate one-to-one, with no
bucket histogram to take a percentile from.

## Rollup interval and step

| Datadog | SigNoz |
|---|---|
| No `.rollup()` | omit `stepInterval`; SigNoz picks about 300 points per series |
| `.rollup(method, N)` with N ≥ 60 | `stepInterval: N` |
| `.rollup(method, N)` with N < 60 | `stepInterval: 60`, grade approximate |
| Calendar-aligned rollup (`daily`, `weekly`, `monthly`, timezone) | unsupported; nearest fixed step, grade approximate |
| `moving_rollup(q, N, method)` | unsupported |

## Reducing to one value

Datadog widgets and monitors collapse a series with an aggregator. SigNoz uses
`reduceTo`, which works on the per-step values.

| Datadog aggregator | `reduceTo` | Watch for |
|---|---|---|
| `last` | `last` | |
| `avg` | `avg` | Average of per-step percentiles is not the window percentile. Grade approximate for percentile queries. |
| `max` / `min` | `max` / `min` | |
| `sum` | `sum` | Correct for a total only with `timeAggregation: increase`. `sum` of a `rate` series is not a count. |
| `percentile` | none | unsupported |

For a ratio (`errors / hits`) reduced to one value, every input query needs
its own `reduceTo`. Dry-run it and confirm the number is plausible; note in
the report whether the ratio is of window totals or an average of per-step
ratios.

## Units

Compare the Datadog unit with the SigNoz `unit` before trusting a number or
copying a threshold.

| Quantity | Datadog convention | OTel convention | Adjustment |
|---|---|---|---|
| CPU share | percent, 0–100 | ratio, 0–1 (`*.utilization`) | formula `A * 100`, or set the panel unit to percent (0.0–1.0) |
| CPU time | percent per interval | seconds, cumulative counter (`system.cpu.time`) | `rate` then scale by core count if needed; grade approximate |
| Kubernetes CPU | nanocores | cores | `A * 1e9`, or change the unit and any threshold |
| Trace duration | seconds (`trace.*.duration`) | nanoseconds (`duration_nano`) | set the panel unit to ns, or `A / 1e9`; rescale thresholds |
| Memory, disk | bytes | bytes | none |

Never copy a threshold or a y-axis bound without applying the same scaling.

## Datadog integration gauges

An Agent check can submit a counter as a running total or convert it to
events per second. Both can appear as GAUGE in Datadog. With a connection, use
the metric metadata from `GET /api/v1/metrics/<name>`. If integration metadata
is already available, its `metadata.csv` has `metric_type`, `per_unit_name`
and `description`. An explicit `per_unit` or `per_unit_name` of `second`
supports a per-second reading. An explicit "since startup" supports a running
total. A blank per-unit, `GAUGE`, "rate of" without a time unit, and "the total
number of" leave the reading open. For example, `postgresql.rows_inserted`
has per-unit `second`, while `redis.net.commands` and `redis.cpu.sys` are
per second with blank per-unit fields. When the metadata is inconclusive,
the check's submit method can settle the input. Apply the query's modifiers
and wrappers separately in Step 4.
