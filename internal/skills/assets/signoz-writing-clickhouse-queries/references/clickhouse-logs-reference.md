# ClickHouse logs reference

## Contents

- Tables: log records, resource fingerprints
- Which column holds the body: `body` or `body_v2`
- Query patterns: resource filter, time filters, attributes, variables
- Searching the String `body`: predicates that use the skip indexes, OR of
  several patterns, punctuation, checking index use
- Panel templates: timeseries, table, payload size
- Checklist

Workspaces that store JSON log bodies also need
[clickhouse-logs-json-body.md](./clickhouse-logs-json-body.md).

All tables are in the `signoz_logs` database. Query the `distributed_` tables:
a table without that prefix holds only one node's rows.

## Tables

### `distributed_logs_v2` (log records)

```sql
timestamp             UInt64    -- nanoseconds since epoch
observed_timestamp    UInt64
ts_bucket_start       UInt64    -- start of the 30-minute bucket, in seconds
resource_fingerprint  String
id                    String    -- KSUID, for pagination and sorting
trace_id, span_id     String
trace_flags           UInt32
severity_text         LowCardinality(String)
severity_number       UInt8
body                  String    -- written empty when JSON bodies are on
body_v2               JSON(max_dynamic_paths = 0, message String)
body_promoted         JSON      -- copy of some paths; query body_v2 instead
attributes_string     Map(LowCardinality(String), String)
attributes_number     Map(LowCardinality(String), Float64)
attributes_bool       Map(LowCardinality(String), Bool)
resource              JSON(max_dynamic_paths = 100)
resources_string      Map(LowCardinality(String), String)   -- deprecated
scope_name, scope_version                            String
scope_string          Map(LowCardinality(String), String)
```

### `distributed_logs_v2_resource` (resource fingerprints)

```sql
labels                   String   -- JSON object of resource attributes
fingerprint              String
seen_at_ts_bucket_start  Int64
```

## Which column holds the body

| Workspace | `body` | `body_v2` | `use_json_body` | Query |
|---|---|---|---|---|
| Legacy | filled | column does not exist | `false` | `body` |
| Dual ingestion | filled | filled | `false` | `body` |
| JSON body | written empty | filled | `true` | `body_v2` |

Read the flag as SKILL.md step 3 says. Without the MCP server,
`GET /api/v2/features` with the `SIGNOZ-API-KEY` header returns the flags in
`data[]`; read `resolvedValue` of the entry named `use_json_body`. If SigNoz
denies either call, tell the user which access is missing and stop. Do not try
another credential.

A missing flag does not mean `false`. The mode is also unknown when
`data.featureFlags` is missing or its `available` is `false`. Run the SQL probe in
the JSON body reference in these cases. The Logs Explorer follows the same flag,
so a panel that follows it matches the Explorer.

## Query patterns

### Resource filter

To filter on resource attributes (`service.name`, `host.name`, `k8s.*`,
`cloud.*`), select the matching fingerprints first. Leave the CTE out when nothing
filters on a resource attribute.

```sql
WITH __resource_filter AS (
    SELECT fingerprint
    FROM signoz_logs.distributed_logs_v2_resource
    WHERE simpleJSONExtractString(labels, 'service.name') = 'myservice'
      AND seen_at_ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
)
SELECT ...
FROM signoz_logs.distributed_logs_v2
WHERE resource_fingerprint GLOBAL IN __resource_filter
  AND ...
```

Join several resource conditions with `AND` inside the CTE.

### Time filters

Filter on both columns. `ts_bucket_start` is rounded down to 30 minutes, so
without `- 1800` the query loses the first bucket.

```sql
WHERE timestamp >= $start_timestamp_nano AND timestamp <= $end_timestamp_nano
  AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
```

To display the time, use `fromUnixTimestamp64Nano(timestamp)`. For the latest
time, write `fromUnixTimestamp64Nano(max(timestamp))`, which converts one value
instead of every row. `toUnixTimestamp64Nano(now())` fails with `Code: 43`; use
`now64()`.

### Attributes

| Need | Expression |
|---|---|
| Attribute | `attributes_string['method'] = 'GET'` |
| Numeric attribute | `attributes_number['http.status_code'] = 200.0` |
| Boolean attribute | `attributes_bool['is_error'] = true` |
| Attribute exists | `mapContains(attributes_string, 'container_name')` |
| Resource attribute in `SELECT` or `GROUP BY` | `resource.k8s.cluster.name::String` |
| Resource attribute in the CTE | `simpleJSONExtractString(labels, 'service.name')` |

`severity_text` is a column, and its comparison is case-sensitive. Check the stored
values with `signoz_get_field_values` first.

An attribute that the workspace promoted to a selected field has its own faster
column: `attribute_string_method` instead of `attributes_string['method']`, or
`attribute_number_response$$time` instead of `attributes_number['response.time']`.
The name is `attribute_<type>_`, then the key with `$$` for each `.`. The matching
`attribute_string_method_exists` column (Bool) tests that it exists.

### Variables

| Variable | Value | Use with |
|---|---|---|
| `$start_timestamp_nano`, `$end_timestamp_nano` | nanoseconds | `timestamp` |
| `$start_timestamp`, `$end_timestamp` | seconds | `ts_bucket_start` |
| `$start_timestamp_ms`, `$end_timestamp_ms` | milliseconds | no logs column |
| `$start_datetime`, `$end_datetime` | DateTime | traces only, never the logs `timestamp` |

SigNoz fills them for a dashboard, for `signoz_execute_builder_query`, and, in a
session without the MCP server, for `POST /api/v5/query_range` with the
`SIGNOZ-API-KEY` header. Dashboard variables go in the request's `variables` map
and substitute as `$name`, `{{name}}`, or `[[name]]`.

## Searching the String `body`

Two skip indexes serve this column, `body_index_v2_token` (`tokenbf_v1`) and
`body_index_v2_ngram` (`ngrambf_v1`, 4-grams). Both are on `lower(body)`, and
ClickHouse uses an index only when the predicate contains that exact expression.
An older schema has one ngram index, `body_idx`, on `lower(body)` and no token
index.

| Predicate | Token index | Ngram index |
|---|:-:|:-:|
| `hasToken(lower(body), 'tok')` | yes | no |
| `lower(body) = 'literal'` | yes | yes |
| `lower(body) LIKE '%substr%'`, at least 4 characters | no | yes |
| `lower(body) LIKE '%a%b%'`, more selective than one part | no | yes |
| `match(lower(body), 'regex')` | no | only for literal parts |
| `lower(body) ILIKE '%x%'` | no | sometimes; use `LIKE` |
| `body LIKE`, `hasToken(body, ...)`, `position(body, ...)`, `positionCaseInsensitive(body, ...)` | no | no |

Rewrite `hasToken(body, 'Foo')` to `hasToken(lower(body), 'foo')`,
`position(...) > 0` to `lower(body) LIKE '%foo%'`, and `body LIKE 'Foo%'` to
`lower(body) LIKE 'foo%'` with the pattern's own wildcards. Write the literal in
lower case, and escape `%` and `_` in it. The rewritten form ignores case. When
the user needs an exact-case match, keep the original condition too:
`lower(body) LIKE '%foo%' AND body LIKE '%Foo%'`.

`hasToken` matches whole runs of letters and digits. A needle with a separator, such
as a space, `-`, `.`, `/`, or `_`, fails with `Code: 36, BAD_ARGUMENTS`, so
`settlement-requested` needs either `lower(body) LIKE '%settlement-requested%'` or
one `hasToken` for each part.

An OR of several `LIKE` patterns prunes almost nothing. Put a condition that all
branches share before it:

```sql
WHERE hasToken(lower(body), 'failed')
  AND lower(body) LIKE '%failed to send%'
  AND ( lower(body) LIKE '%failed to send foo%'
     OR lower(body) LIKE '%failed to send bar%' )
```

Prefer the most distinctive single token, then two `hasToken` calls, then a shared
substring. Common words such as `the`, `user`, or `error` prune little. The token
index is small and fills up on varied text, so use `LIKE` when `hasToken` does not
help.

SigNoz rejects `EXPLAIN`, so with MCP access alone, report index use as
unverified. In an authorized ClickHouse CLI session, run `EXPLAIN indexes=1` on
the query. Each `Skip` block shows `Granules: kept/total`, and the `Combined`
block shows what the query scans. No `Skip` block, or kept equal to total, means
that the predicate does not match the index expression or that the token is too
common.

## Panel templates

### Timeseries

Logs per minute for one service, one line per container. For a single line, drop
`container_name` from `SELECT`, `WHERE`, and `GROUP BY`.

```sql
WITH __resource_filter AS (
    SELECT fingerprint
    FROM signoz_logs.distributed_logs_v2_resource
    WHERE simpleJSONExtractString(labels, 'service.name') = $service
      AND seen_at_ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
)
SELECT
    toStartOfInterval(fromUnixTimestamp64Nano(timestamp), INTERVAL 1 MINUTE) AS ts,
    attributes_string['container_name'] AS container_name,
    toFloat64(count()) AS value
FROM signoz_logs.distributed_logs_v2
WHERE resource_fingerprint GLOBAL IN __resource_filter
  AND timestamp >= $start_timestamp_nano AND timestamp <= $end_timestamp_nano
  AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  AND severity_text = 'INFO'
  AND mapContains(attributes_string, 'container_name')
GROUP BY container_name, ts
ORDER BY ts ASC
SETTINGS log_comment = 'signoz-writing-clickhouse-queries skill | YYYY-MM-DD'
```

### Table

It filters on no resource attribute, so it has no CTE.

```sql
SELECT
    resource.service.name::String AS `service.name`,
    toFloat64(count()) AS value
FROM signoz_logs.distributed_logs_v2
WHERE timestamp >= $start_timestamp_nano AND timestamp <= $end_timestamp_nano
  AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
GROUP BY `service.name`
ORDER BY value DESC
SETTINGS log_comment = 'signoz-writing-clickhouse-queries skill | YYYY-MM-DD'
```

### Largest logs

For the size of each log, add `OCTET_LENGTH(body)` and
`OCTET_LENGTH(toJSONString(...))` of the three attribute maps. Order by that size
with a `LIMIT`, return `id`, and keep the range to 6 hours or less. The Logs
Explorer filter `id=<log_id>` then opens each log.

## Checklist

- [ ] The resource CTE is present when the query filters on a resource attribute,
      and absent otherwise.
- [ ] The CTE filters on `seen_at_ts_bucket_start`, and the main query uses
      `GLOBAL IN`.
- [ ] `timestamp` is compared with the `_nano` variables, and `ts_bucket_start`
      with the seconds variables and `- 1800` on the start. Each side of a join
      that has these columns filters on them too.
- [ ] The query reads the body column that the workspace fills.
- [ ] Body searches use `lower(body)` with `LIKE` or `hasToken`, and an OR of
      patterns has a shared condition before it.
- [ ] Selected-field columns replace map access where they exist.
- [ ] Every non-aggregated `SELECT` expression, including a computed one such as
      `JSONExtractString(body, 'kind')`, is in `GROUP BY`.
- [ ] The table is `signoz_logs.distributed_logs_v2`, never `signoz_logs.logs`,
      `logs`, or `distributed_logs`.
- [ ] Displayed times use `fromUnixTimestamp64Nano`, and a timeseries query ends
      with `ORDER BY ts ASC`.
- [ ] The query ends with the `SETTINGS log_comment` clause.
