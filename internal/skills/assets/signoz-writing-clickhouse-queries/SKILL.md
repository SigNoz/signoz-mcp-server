---
name: signoz-writing-clickhouse-queries
description: >-
  Write raw ClickHouse SQL for a SigNoz dashboard panel: timeseries, value,
  or table widgets that the builder UI cannot express (custom joins, window
  functions, regex extraction over log bodies, aggregations beyond builder
  syntax). Trigger when the user explicitly asks for a "ClickHouse query",
  a "raw SQL panel", a "custom SQL widget", or describes a SigNoz dashboard
  panel whose query needs SQL the builder cannot produce. Anchored to
  dashboard-panel SQL specifically. For ad-hoc data exploration that does
  not need to land in a panel, use `signoz-generating-queries` instead.
---

# Writing ClickHouse queries for SigNoz panels

SigNoz saves a SQL panel even when its query reads an empty column or drops part
of the series. Follow these steps in order, so that the user gets SQL that was
checked against the workspace.

If the `signoz_*` tools are unavailable, run `signoz-mcp-setup` first. If that
is not possible, write logs or traces SQL from the local references below and say
that the query was not checked.

## 1. Read the guides for the signal

Before you write any SQL, read these in order:

- **Logs:** `signoz://dashboard/clickhouse-schema-for-logs`,
  `signoz://dashboard/clickhouse-logs-example`, then
  [the logs reference](./references/clickhouse-logs-reference.md)
- **Traces:** `signoz://dashboard/clickhouse-schema-for-traces`,
  `signoz://dashboard/clickhouse-traces-example`, then
  [the traces reference](./references/clickhouse-traces-reference.md)
- **Metrics:** `signoz://dashboard/clickhouse-schema-for-metrics`, then
  `signoz://dashboard/clickhouse-metrics-example`. Do its "Before writing SQL"
  steps on the workspace's own metric: an example copied without them can drop
  series without an error. Metrics have no local reference.

Where an example and the schema disagree on a column name or type, follow the
schema. The schema is a snapshot that can lag the workspace: a column or index
that a local reference names, such as `body_v2`, can exist although the snapshot
lacks it. An error about an unknown column or table from SigNoz overrides both.

If the client cannot read `signoz://` resources, the local reference is enough
for logs and traces. For metrics, tell the user that the metrics schema could not
be read, and do not guess table or column names.

## 2. Confirm the field names

Look up each attribute with `signoz_get_field_keys` for the signal. For logs,
`fieldContext: "log"` lists the intrinsic fields and `"body"` lists the indexed
JSON paths. A misspelled key in `attributes_string['...']` returns empty strings
without an error.

If no field holds the value the user asks for, read a few log lines of the
service before you choose a substitute from another signal: the value is often
only inside the log text.

Take physical columns from the schema or the local reference. Never infer one
from a field name. If neither they nor the tool has what the request needs, say
what is missing and stop.

## 3. For logs, find the body column

Do this before you write a predicate on the log text or on a key inside it. The
wrong column matches no rows. Unless the user told you which column the workspace
uses, call `signoz_get_org_overview` and read `resolvedValue` of `use_json_body`
in `data.featureFlags.flags`:

- `false`: use `body`, a String.
- `true`: `body` is written empty. Read
  [the JSON body reference](./references/clickhouse-logs-json-body.md) and use
  `body_v2`.
- The flag is missing, or the time range starts before the workspace moved to
  JSON bodies: read the same reference and run its SQL probe.

## 4. Write the SQL

Return the columns that the panel type draws:

| Panel | Columns | `requestType` in step 6 |
|---|---|---|
| Timeseries | `ts`, `value`, and one column per group | `time_series` |
| Value | a single `value` | `scalar` |
| Table | labelled columns | `scalar` |
| Row listing outside a panel, since list panels reject SQL | the row's columns | `raw` |

- Leave dashboard variables unquoted: `= $service` for one value, `IN $service`
  for a list. SigNoz quotes strings itself, so `'$service'` renders as
  `''checkout''`.
- A plain `IN` or `JOIN` whose subquery reads a distributed table fails under
  `distributed_product_mode='deny'`. Use the time-bounded fingerprint
  `GLOBAL IN` from the guides, or a local table in the subquery. `GLOBAL JOIN`
  copies its right side to every shard, so use it only when that side is small
  and bounded.
- Compare the traces `timestamp`, a `DateTime64(9)`, with `$start_datetime` and
  `$end_datetime`, or with `toDateTime64(<epoch seconds>, 9)` for a literal. An
  epoch-millisecond number fails with `Decimal math overflow`.
- Compare `attributes_number['key']` with a Float64 literal, such as `200.0`.
  `= 200` or `!= 200` fails with `Bad get: has UInt64, requested Float64`.
- End every query with
  `SETTINGS log_comment = 'signoz-writing-clickhouse-queries skill | YYYY-MM-DD'`
  and today's date. SigNoz monitoring reads it. If the query already has a
  `SETTINGS` clause, append `log_comment` after a comma.

## 5. Check the SQL against the reference

For logs and traces, go through the checklist at the end of each local reference
you read, and fix what fails. For metrics, check every table, column, and type
against the schema guide.

## 6. Run the SQL

Run the SQL that you will hand over, unchanged, with
`signoz_execute_builder_query`. SigNoz fills `$start_*` and `$end_*` from `start`
and `end`, as a dashboard does. Pass this as `query`:

```json
{
  "schemaVersion": "v1", "start": <Unix ms>, "end": <Unix ms>,
  "requestType": "time_series",
  "compositeQuery": {"queries": [
    {"type": "clickhouse_sql", "spec": {"name": "A", "query": "<SQL>"}}
  ]},
  "variables": {"service": {"type": "text", "value": "checkout"}}
}
```

- Take `start` and `end` from the Unix-ms window that another result reports.
  Over `timeRange: "1h"`, call `signoz_search_logs` or `signoz_search_traces` with
  the query's main filter and `limit: 1`, or `signoz_query_metrics`. The result
  also shows whether any data matches.
- Bind every dashboard variable in `variables`, with its declared type and a
  representative value. An unbound variable passes validation and fails when the
  query runs. If you do not know a required value, ask for it first.
- On `clickhouse_sql_unparseable` or `invalid ClickHouse SQL`, check the reported
  position, the bindings, and any alias used inside a comparison. Define such an
  alias in `WITH`, and keep the filters and the aggregation the same.
- For metrics, run `signoz_query_metrics` with the same metric, window, step,
  filter, and grouping, and compare the groups and their values. If the builder
  cannot express the final calculation, compare the per-step aggregation that the
  SQL uses.

If the SQL returns no rows although data matches, or its numbers differ from the
comparison, find the cause and fix the query before you hand it over.

## 7. Hand over

Give the SQL, the panel type, each dashboard variable it needs with its type, and
what the run returned over which window. If you could not run it, say that the
query was not checked. If the user also wants the panel saved, load the
`signoz-modifying-dashboards` skill for an existing dashboard, or
`signoz-creating-dashboards` for a new one, and follow it.
