# Functions and window comparison

SigNoz applies the `functions` list in order, after the aggregation and before
any formula. The `functions` parameter of `signoz_query_metrics`,
`signoz_aggregate_logs`, and `signoz_aggregate_traces` describes each name; on
`signoz_query_metrics` the list applies to query A, not to `formulaQueries`. In
`signoz_execute_builder_query`, it goes on the `spec` of a `builder_query`.

## Compare a window with an earlier one

`timeshift` takes a positive number of seconds to look back: `3600` for an hour,
`86400` for a day, `604800` for a week. Choose the shape from the question:

- **Two values or two series side by side:** call the same tool twice with the
  same arguments, the second time with
  `functions: [{"name": "timeshift", "args": [{"value": 604800}]}]`. Both results
  carry the current window's timestamps.
- **The difference or ratio in one result:** use `signoz_execute_builder_query`
  with two builder queries and a `builder_formula`: `A - B` for the change, or
  `(A - B) / B * 100` for the change in percent. Give A and B the same filter,
  `groupBy`, and `stepInterval`, no `limit`, and shift only B. The example
  `function_timeshift_week_over_week` in `signoz://query-builder/examples` is
  the full payload. If the client cannot read it, send
  `requestType: "time_series"` with three queries in `compositeQuery.queries`: A,
  which is B without `functions`, and these two:

```json
{"type": "builder_query", "spec": {"name": "B", "signal": "logs", "stepInterval": 900,
  "aggregations": [{"expression": "count()"}],
  "filter": {"expression": "severity_text = 'ERROR'"},
  "functions": [{"name": "timeshift", "args": [{"value": 604800}]}]}},
{"type": "builder_formula", "spec": {"name": "F1", "expression": "A - B", "limit": 100,
  "order": [{"key": {"name": "__result"}, "direction": "desc"}]}}
```

The first and last steps of a window are often partial (`"partial": true`) in
both queries. Compare full steps, or say that the edges are partial. Report both
windows in absolute UTC, for example "10:00 to 11:00 UTC on 2026-11-10 against
the same hour on 2026-11-03".

## Compare windows in ClickHouse SQL

Use this only when the question already needs SQL for a join or a log-body
extraction (`SKILL.md`, **ClickHouse SQL**). Otherwise use `timeshift`. A wrong
bound gives a wrong count with no error.

1. Set the request's `start` and `end` to span both windows, on whole
   seconds. `$start_datetime` and `$end_datetime` drop fractions of a second.
2. Give each window its own start-inclusive, end-exclusive bounds, as
   offsets from a variable: `$end_datetime - INTERVAL 1 DAY` on traces,
   `$end_timestamp_nano - 3600000000000` (one hour) on logs. A single split
   point is correct only when the two windows touch. The windows must not
   overlap; for overlapping windows, run one query per window.
3. Keep only the rows inside one of the windows, in `WHERE`. A group seen
   only in the gap between them would otherwise take a place under the
   `LIMIT`.
4. Aggregate each window with an `-If` function, such as `countIf`, `sumIf`,
   or `quantileIf`.
5. For a comparison per time bucket, group by the bucket's offset from the
   start of its own window, so both values for the same offset share a row.
   Send it as `requestType: "scalar"`: a `time_series` result needs a
   timestamp column, and SigNoz drops the rows that have none.
6. When a join pairs two rows that must fall in the same window, join on the
   window as well as on the keys.
7. Report both windows in absolute UTC.

## Shape a series

These need `requestType: "time_series"` on the log and trace tools. What the
parameter description leaves out:

- `runningdiff` drops the first point, and a reset gives a negative step. Put
  `clampmin` with `0` after it to remove that step.
- `cumulativesum` starts again with each window.
- `median3`, `median5`, and `median7` remove a spike that lasts one step. `ewma3`,
  `ewma5`, and `ewma7` only soften it; their optional argument is a weight from
  0 to 1, and a higher one follows the raw series more closely.
- `fillzero` needs no arguments: it fills the window at the query's step. Use it
  for counts of sparse events.
- `log2` and `log10` have no result for zero and negative values.
- `anomaly` takes named arguments. Read its example in
  `signoz://query-builder/examples` before you use it. For an anomaly alert rule,
  load the `signoz-creating-alerts` skill instead.
