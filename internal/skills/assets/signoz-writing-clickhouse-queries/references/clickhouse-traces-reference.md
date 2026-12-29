# ClickHouse traces reference

## Contents

- Tables: spans, resource fingerprints, error events
- Query patterns: resource filter, time filters, columns to prefer, attribute
  access, variables
- Panel templates: timeseries, table
- Checklist

All tables are in the `signoz_traces` database. Query the `distributed_` tables:
a table without that prefix holds only one node's rows.

## Tables

### `distributed_signoz_index_v3` (spans)

```sql
ts_bucket_start       UInt64           -- start of the 30-minute bucket, in seconds
resource_fingerprint  String
timestamp             DateTime64(9)
trace_id              FixedString(32)
span_id, parent_span_id, trace_state, links          String
name                  LowCardinality(String)
kind                  Int8
kind_string           String
duration_nano         UInt64
flags                 UInt32
status_code           Int16
status_code_string, status_message                   String
has_error             Bool
attributes_string     Map(LowCardinality(String), String)
attributes_number     Map(LowCardinality(String), Float64)
attributes_bool       Map(LowCardinality(String), Bool)
resource              JSON(max_dynamic_paths = 100)
resources_string      Map(LowCardinality(String), String)   -- deprecated
events                Array(String)

-- Pre-extracted columns, all LowCardinality(String)
response_status_code, http_method, http_url, http_host,
external_http_method, external_http_url, db_name, db_operation, is_remote

-- Indexed attribute columns, all LowCardinality(String)
resource_string_service$$name,
attribute_string_http$$route,
attribute_string_db$$system,
attribute_string_messaging$$system, attribute_string_messaging$$operation,
attribute_string_rpc$$system, attribute_string_rpc$$service, attribute_string_rpc$$method,
attribute_string_peer$$service
```

The local table is sorted by
`(ts_bucket_start, resource_fingerprint, has_error, name, timestamp)`, so filters
on those columns read the least data.

### `distributed_traces_v3_resource` (resource fingerprints)

```sql
labels                   String   -- JSON object of resource attributes
fingerprint              String
seen_at_ts_bucket_start  Int64
```

### `distributed_signoz_error_index_v2` (error events)

```sql
timestamp            DateTime64(9)
errorID, groupID, traceID                                FixedString(32)
spanID, exceptionMessage, exceptionStacktrace            String
serviceName, exceptionType                               LowCardinality(String)
exceptionEscaped     Bool
resourceTagsMap      Map(LowCardinality(String), String)
```

## Query patterns

### Resource filter

To filter on resource attributes (`service.name`, `host.name`, `k8s.*`,
`cloud.*`), select the matching fingerprints first. This saves more than any
other pattern here. Leave the CTE out when nothing filters on a resource
attribute.

```sql
WITH __resource_filter AS (
    SELECT fingerprint
    FROM signoz_traces.distributed_traces_v3_resource
    WHERE simpleJSONExtractString(labels, 'service.name') = 'myservice'
      AND seen_at_ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
)
SELECT ...
FROM signoz_traces.distributed_signoz_index_v3
WHERE resource_fingerprint GLOBAL IN __resource_filter
  AND ...
```

Join several resource conditions with `AND` inside the CTE.

### Time filters

Filter on both columns. `ts_bucket_start` is rounded down to 30 minutes, so
without `- 1800` the query loses the first bucket.

```sql
WHERE timestamp BETWEEN $start_datetime AND $end_datetime
  AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
```

### Columns to prefer over map access

1. A pre-extracted column, which combines several similar attributes: `http_method`,
   `http_url`, `http_host`, `db_name`, `db_operation`, `response_status_code`.
2. An indexed attribute column: `attribute_string_http$$route` instead of
   `attributes_string['http.route']`, and `resource_string_service$$name` instead
   of `resources_string['service.name']`. The name is `attribute_string_`,
   `attribute_number_`, or `attribute_bool_`, then the key with `$$` for each `.`.
3. The map: `attributes_string['key']`. Test that the key exists with
   `mapContains(attributes_string, 'key')`.

In `SELECT` and `GROUP BY`, read a resource attribute as
`resource.service.name::String`. In the CTE, use
`simpleJSONExtractString(labels, 'service.name')`.

### Variables

SigNoz fills `$start_datetime` and `$end_datetime` (DateTime) and
`$start_timestamp` and `$end_timestamp` (seconds) for a dashboard, for
`signoz_execute_builder_query`, and, in a session without the MCP server, for
`POST /api/v5/query_range` with the `SIGNOZ-API-KEY` header.

## Panel templates

### Timeseries

Spans per minute for the service selected in the dashboard variable `service`.
For one line per group, add the group column to `SELECT` and `GROUP BY`.

```sql
WITH __resource_filter AS (
    SELECT fingerprint
    FROM signoz_traces.distributed_traces_v3_resource
    WHERE simpleJSONExtractString(labels, 'service.name') = $service
      AND seen_at_ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
)
SELECT
    toStartOfInterval(timestamp, INTERVAL 1 MINUTE) AS ts,
    toFloat64(count()) AS value
FROM signoz_traces.distributed_signoz_index_v3
WHERE resource_fingerprint GLOBAL IN __resource_filter
  AND timestamp BETWEEN $start_datetime AND $end_datetime
  AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
GROUP BY ts
ORDER BY ts ASC
SETTINGS log_comment = 'signoz-writing-clickhouse-queries skill | YYYY-MM-DD'
```

### Table

Error spans by service. It filters on no resource attribute, so it has no CTE.

```sql
SELECT
    resource.service.name::String AS `service.name`,
    toFloat64(count()) AS value
FROM signoz_traces.distributed_signoz_index_v3
WHERE timestamp BETWEEN $start_datetime AND $end_datetime
  AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  AND has_error = true
  AND `service.name` IS NOT NULL
GROUP BY `service.name`
ORDER BY value DESC
SETTINGS log_comment = 'signoz-writing-clickhouse-queries skill | YYYY-MM-DD'
```

## Checklist

- [ ] The resource CTE is present when the query filters on a resource attribute,
      and absent otherwise.
- [ ] The CTE filters on `seen_at_ts_bucket_start`, and the main query uses
      `GLOBAL IN`.
- [ ] Every table that has them filters on its time and bucket columns, with `- 1800`
      on the start, including each side of a join.
- [ ] Pre-extracted and indexed columns replace map access where they exist.
- [ ] Every non-aggregated `SELECT` expression, including a computed one, is in
      `GROUP BY`.
- [ ] Every table name has the `distributed_` prefix.
- [ ] A timeseries query ends with `ORDER BY ts ASC`.
- [ ] The query ends with the `SETTINGS log_comment` clause.
