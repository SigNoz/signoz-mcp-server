# One burn-rate rule for two windows

A burn-rate rule compares bad events / total events with the target over a long
window and over a short one, and fires only when both are above it. Divide the
counts of the whole window. Do not average per-minute percentages, because a
quiet minute then counts as much as a busy one. A builder formula divides each
`stepInterval` bucket, so use one of the two forms below.

Both forms return the lower of the two ratios at every evaluation, also when it
is far below the target, so the tier's `target` and `recoveryTarget` decide when
the rule fires and recovers. Put neither into the query. The value is a
percentage: 14.4x on a 99.5% SLO is a target of `7.2`.

Dry-run the query with `start` and `end` one long window apart. Take them from a
probe whose `timeRange` is the long window (`1h`, `6h`, `3d`), and compare the
value with the counts that the probe returned.

## Traces or logs: ClickHouse SQL

Set `ruleType: "threshold_rule"`, `queryType: "clickhouse_sql"`, `unit:
"percent"`, `evalWindow` to the long window, and `matchType: "at_least_once"`:
the query returns one point. Replace the service name, the bad event in both
`countIf` calls (such as `duration_nano > 200000000` for a latency SLO), and
`300`, the short window in seconds. Leave out the last condition only when the
SLI counts every span.

```sql
WITH
  toDateTime($end_timestamp) AS t,
  t - 300 AS short_start,
  __resource_filter AS (
    SELECT DISTINCT fingerprint
    FROM signoz_traces.distributed_traces_v3_resource
    WHERE simpleJSONExtractString(labels, 'service.name') = 'checkout'
      AND seen_at_ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  )
SELECT
  t AS ts,
  least(
    countIf(has_error) * 100 / count(),
    countIf(has_error AND timestamp >= short_start) * 100
      / greatest(countIf(timestamp >= short_start), 1)
  ) AS value
FROM signoz_traces.distributed_signoz_index_v3
WHERE resource_fingerprint GLOBAL IN __resource_filter
  AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  AND timestamp >= toDateTime($start_timestamp) AND timestamp < t
  AND (parent_span_id = '' OR (name, resource_string_service$$name) GLOBAL IN (
    SELECT DISTINCT name, serviceName
    FROM signoz_traces.distributed_top_level_operations
    WHERE time >= toDateTime($start_timestamp)))
HAVING count() > 0
```

For logs, change four things:

- Read `signoz_logs.distributed_logs_v2` and
  `signoz_logs.distributed_logs_v2_resource`.
- `timestamp` holds Unix nanoseconds. Compare it with `$start_timestamp_nano` and
  `$end_timestamp_nano`, and set `short_start` to
  `$end_timestamp_nano - 300 * 1000000000`. Keep `toDateTime($end_timestamp)` for
  `ts` only.
- Drop the `parent_span_id` condition, which only spans have.
- Use a log condition for the bad event, such as `severity_text = 'ERROR'`.

## Request counters: PromQL

Set `ruleType: "promql_rule"`, `queryType: "promql"`, `unit: "percent"`,
`evalWindow: "5m0s"`, and `matchType: "last"`. The ranges hold the two windows.
This form is for one series without grouping:

```promql
clamp_max(
  (sum(increase({"payment.attempts", outcome="failed"}[1h])) or vector(0)) / sum(increase({"payment.attempts"}[1h])) * 100,
  scalar((sum(increase({"payment.attempts", outcome="failed"}[5m])) or vector(0)) / clamp_min(sum(increase({"payment.attempts"}[5m])) or vector(0), 1) * 100)
)
```

`or vector(0)` gives 0% while no failure has been counted yet, and `clamp_min`
gives 0% when the short window has no requests, so the rule recovers. Do not
join the windows with `and ... > 7.2`: that drops every point whose short ratio
is at or below the target, so a healthy dry-run looks empty and the last breach
lingers after recovery.
