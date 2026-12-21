package dashboard

import "github.com/SigNoz/signoz-mcp-server/pkg/querybuilder"

const ClickhouseSqlQueryForMetrics = `
SigNoz Metrics ClickHouse Query Examples
Source: https://signoz.io/docs/userguide/write-a-metrics-clickhouse-query/

Before writing SQL
1. Use signoz_list_metrics to check the exact metric name, type, temporality and unit.
2. Pass signal="metrics" and metricName to signoz_get_field_keys. Check filter
   values with signoz_get_field_values. Use the exact keys returned. For example,
   service.name and service_name are different keys.
3. Match the metadata table to the dashboard window. Round the metadata start
   down to its interval. Keep the sample bounds at the selected start and end.

Window length          Distributed metadata table                  Interval (ms)
under 6 hours          distributed_time_series_v4                   3600000
6 hours to < 1 day     distributed_time_series_v4_6hrs             21600000
1 day to < 7 days      distributed_time_series_v4_1day             86400000
7 days or longer       distributed_time_series_v4_1week           604800000

The examples below assume a window under six hours. Change the table and
interval together for longer windows. A direct join on each shard can use
local labels. After aggregating distributed samples by fingerprint, join
distributed labels so that fingerprints from other shards still match.
Deduplicate labels by fingerprint and the keys you need.

Inspect the label keys and temporality
  SELECT DISTINCT fingerprint, temporality, labels
  FROM signoz_metrics.distributed_time_series_v4
  WHERE metric_name = 'signoz_calls_total'
    AND unix_milli >= intDiv({{.start_timestamp_ms}}, 3600000) * 3600000
    AND unix_milli < {{.end_timestamp_ms}}
  LIMIT 10

Raw samples
  SELECT unix_milli, value
  FROM signoz_metrics.distributed_samples_v4
  WHERE metric_name = 'signoz_calls_total'
    AND unix_milli >= {{.start_timestamp_ms}}
    AND unix_milli < {{.end_timestamp_ms}}
  LIMIT 10

Delta counter: spans per second by service
signoz_calls_total counts every span, including work inside a request. For
request counts, query traces with (` + querybuilder.EntrySpanFilter + `).
Use this example only after confirming Delta temporality and service.name.
Each Delta sample is an increment. Sum increments in each complete minute
and divide by 60. The outer filter drops minutes cut by either window edge.

  SELECT fromUnixTimestamp64Milli(bucket_ms) AS ts, service,
         sum(observations) / 60 AS value
  FROM (
      SELECT fingerprint, intDiv(unix_milli, 60000) * 60000 AS bucket_ms,
             sum(value) AS observations
      FROM signoz_metrics.distributed_samples_v4
      WHERE metric_name = 'signoz_calls_total'
        AND unix_milli >= {{.start_timestamp_ms}}
        AND unix_milli < {{.end_timestamp_ms}}
      GROUP BY fingerprint, bucket_ms
  ) AS sample
  INNER JOIN (
      SELECT DISTINCT fingerprint, JSONExtractString(labels, 'service.name') AS service
      FROM signoz_metrics.distributed_time_series_v4
      WHERE metric_name = 'signoz_calls_total'
        AND temporality = 'Delta'
        AND unix_milli >= intDiv({{.start_timestamp_ms}}, 3600000) * 3600000
        AND unix_milli < {{.end_timestamp_ms}}
        AND JSONExtractString(labels, 'service.name') != ''
  ) AS meta USING (fingerprint)
  WHERE bucket_ms >= {{.start_timestamp_ms}}
    AND bucket_ms + 60000 <= {{.end_timestamp_ms}}
  GROUP BY bucket_ms, service
  ORDER BY ts, service

Use {{service}} as the legend. To filter by a dashboard variable, add
AND JSONExtractString(labels, 'service.name') = {{.service_name}} to the
metadata query after defining the variable service_name on the dashboard.
Before saving, compare each series with signoz_query_metrics over the same
complete minutes, filters and groups. Use timeAggregation="rate",
spaceAggregation="sum" and stepInterval=60. Check the applied step and
the number of groups returned.

Other calculations
- For a cumulative counter, compute changes per fingerprint in timestamp
  order before summing across series. Use the new reading after a reset.
  Include a prior sample to measure the first change. Without one, omit that
  change. Divide by elapsed seconds for rates. Summing the readings counts
  the same events repeatedly.
- For a span error percentage, verify the status key and error value first.
  For status.code, add JSONExtractString(labels, 'status.code') AS status
  to the metadata SELECT. Replace sum(observations) / 60 with
  100 * sumIf(observations, status = 'STATUS_CODE_ERROR')
  / nullIf(sum(observations), 0). Keep all statuses in the denominator.
- For an explicit histogram, discover the .bucket metric and its le label.
  Compute bucket increases by fingerprint, then sum by timestamp, group and
  le. Keep the +Inf bucket. For p99 use histogramQuantile on the ordered
  numeric bounds and corresponding counts, or use signoz_query_metrics with
  spaceAggregation="p99" and omit timeAggregation.
- For a gauge, aggregate readings directly with avg, min or max.
`

const ClickhouseSqlQueryForLogs = `
	SigNoz Logs ClickHouse Query Examples
Source: https://signoz.io/docs/userguide/logs_clickhouse_queries/

================================================================================
ESSENTIAL PATTERNS
================================================================================
Resource Filter Template (CTE):
  WITH __resource_filter AS (
      SELECT fingerprint
      FROM signoz_logs.distributed_logs_v2_resource
      WHERE (simpleJSONExtractString(labels, 'service.name') = 'myservice')
        AND seen_at_ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  )
  SELECT ...
  FROM signoz_logs.distributed_logs_v2
  WHERE resource_fingerprint GLOBAL IN __resource_filter
    AND timestamp >= $start_timestamp_nano
    AND timestamp <= $end_timestamp_nano
    AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp

Multiple Resource Filters:
  WHERE (simpleJSONExtractString(labels, 'service.name') = 'demo')
    AND (simpleJSONExtractString(labels, 'environment') = 'production')

================================================================================
TIMESERIES QUERIES
================================================================================
Basic Count Per Minute:
  WITH __resource_filter AS (...)
  SELECT toStartOfInterval(fromUnixTimestamp64Nano(timestamp), INTERVAL 1 MINUTE) AS ts,
         toFloat64(count()) AS value
  FROM signoz_logs.distributed_logs_v2
  WHERE resource_fingerprint GLOBAL IN __resource_filter
    AND timestamp >= $start_timestamp_nano
    AND timestamp <= $end_timestamp_nano
    AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  GROUP BY ts
  ORDER BY ts ASC;

Group By Standard Attribute:
  SELECT toStartOfInterval(fromUnixTimestamp64Nano(timestamp), INTERVAL 1 MINUTE) AS ts,
         attributes_string['container_name'] as container_name,
         toFloat64(count()) AS value
  FROM signoz_logs.distributed_logs_v2
  WHERE resource_fingerprint GLOBAL IN __resource_filter
    AND timestamp >= $start_timestamp_nano
    AND timestamp <= $end_timestamp_nano
    AND mapContains(attributes_string, 'container_name')
    AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  GROUP BY container_name, ts
  ORDER BY ts ASC;

Multiple Filters (Severity + Attribute + Resource):
  WITH __resource_filter AS (
      SELECT fingerprint
      FROM signoz_logs.distributed_logs_v2_resource
      WHERE (simpleJSONExtractString(labels, 'service.name') = 'demo')
        AND seen_at_ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  )
  SELECT toStartOfInterval(fromUnixTimestamp64Nano(timestamp), INTERVAL 1 MINUTE) AS ts,
         toFloat64(count()) AS value
  FROM signoz_logs.distributed_logs_v2
  WHERE resource_fingerprint GLOBAL IN __resource_filter
    AND timestamp >= $start_timestamp_nano
    AND timestamp <= $end_timestamp_nano
    AND severity_text = 'INFO'
    AND attributes_string['method'] = 'GET'
    AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  GROUP BY ts
  ORDER BY ts ASC;

Using Indexed (Selected) Fields:
  Replace: attributes_string['method']
  With:    attribute_string_method

  WHERE severity_text = 'INFO'
    AND attribute_string_method = 'GET'

================================================================================
VALUE QUERIES (SINGLE AGGREGATED VALUE)
================================================================================
Average from Timeseries:
  WITH __resource_filter AS (...)
  SELECT avg(value) as value, any(ts) as ts
  FROM (
      SELECT toStartOfInterval(fromUnixTimestamp64Nano(timestamp), INTERVAL 1 MINUTE) AS ts,
             toFloat64(count()) AS value
      FROM signoz_logs.distributed_logs_v2
      WHERE resource_fingerprint GLOBAL IN __resource_filter
        AND timestamp >= $start_timestamp_nano
        AND timestamp <= $end_timestamp_nano
        AND severity_text = 'INFO'
        AND attributes_string['method'] = 'GET'
        AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
      GROUP BY ts
      ORDER BY ts ASC
  )
================================================================================
COMMON USE CASES
================================================================================
Logs by Kubernetes Cluster:
  SELECT toStartOfInterval(fromUnixTimestamp64Nano(timestamp), INTERVAL 1 MINUTE) AS ts,
         resource.k8s.cluster.name::String as k8s_cluster_name,
         toFloat64(count()) AS value
  FROM signoz_logs.distributed_logs_v2
  WHERE resource_fingerprint GLOBAL IN __resource_filter
    AND timestamp >= $start_timestamp_nano
    AND timestamp <= $end_timestamp_nano
    AND k8s_cluster_name IS NOT NULL
    AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  GROUP BY k8s_cluster_name, ts
  ORDER BY ts ASC;

================================================================================
KEY PATTERNS
================================================================================
Timestamp Filtering (Always Include Both):
  ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  AND timestamp >= $start_timestamp_nano
  AND timestamp <= $end_timestamp_nano

Attribute Access:

  Resource Attributes (SELECT/GROUP BY):
    resource.<keyname>::String
    Examples:
      resource.service.name::String
      resource.k8s.cluster.name::String
      resource.k8s.namespace.name::String

  Resource Attributes (WHERE - Non-indexed):
    simpleJSONExtractString(labels, 'resource.name')

  Resource Attributes (WHERE - Indexed):
    resource_string_resource$$name
    Example: resource_string_service$$name

  Standard Attributes (Non-indexed):
    attributes_string['attribute_name']
    Check existence: mapContains(attributes_string, 'attribute_name')

  Standard Attributes (Indexed/Selected):
    attribute_string_attribute_name
    Example: attribute_string_method

Common Severity Filters:
  severity_text = 'ERROR'
  severity_text = 'WARN'
  severity_text = 'INFO'
  severity_text IN ('ERROR', 'FATAL')

Variables:
  $start_timestamp      - Unix timestamp (seconds)
  $end_timestamp        - Unix timestamp (seconds)
  $start_timestamp_nano - Unix timestamp (nanoseconds)
  $end_timestamp_nano   - Unix timestamp (nanoseconds)

Legend Formatting:
  For grouped chart queries, return label columns in SELECT/GROUP BY and set the dashboard legend with {{column_name}}.
  Example: container_name column -> legend {{container_name}}

Common Fields:
  - severity_text         - Log severity level
  - body                  - Log message body
  - trace_id              - Associated trace ID
  - span_id               - Associated span ID
  - resource_fingerprint  - Resource fingerprint for filtering

Performance Tips:
  1. Always use resource filter CTE for service filtering
  2. Include both timestamp filters (ts_bucket_start and timestamp)
  3. Use indexed/selected attributes when available
  4. Filter on IS NOT NULL for grouped fields
  5. Add 1800s buffer to ts_bucket_start for safety
  6. Use mapContains() before accessing non-indexed attributes

Indexed vs Non-Indexed Attributes:

  When to use indexed (selected) fields:
    - Frequently queried attributes
    - High cardinality fields
    - Performance-critical queries

  Syntax comparison:
    Non-indexed (slower):  attributes_string['method'] = 'GET'
    Indexed (faster):      attribute_string_method = 'GET'

  Check if attribute exists (non-indexed):
    mapContains(attributes_string, 'attribute_name')
`

const ClickhouseSqlQueryForTraces = `
	SigNoz Traces ClickHouse Query Examples
Source: https://signoz.io/docs/userguide/writing-clickhouse-traces-query/

================================================================================
ESSENTIAL PATTERNS
================================================================================
Resource Filter Template (CTE):
  WITH __resource_filter AS (
      SELECT fingerprint
      FROM signoz_traces.distributed_traces_v3_resource
      WHERE (simpleJSONExtractString(labels, 'service.name') = 'myservice')
        AND seen_at_ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  )
  SELECT ...
  FROM signoz_traces.distributed_signoz_index_v3
  WHERE resource_fingerprint GLOBAL IN __resource_filter
    AND timestamp BETWEEN {{.start_datetime}} AND {{.end_datetime}}
    AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp

Multiple Resource Filters:
  WHERE (simpleJSONExtractString(labels, 'service.name') = 'frontend')
    AND (simpleJSONExtractString(labels, 'environment') = 'production')

================================================================================
TIMESERIES QUERIES
================================================================================
Basic Count Per Minute:
  WITH __resource_filter AS (...)
  SELECT toStartOfInterval(timestamp, INTERVAL 1 MINUTE) AS ts,
         toFloat64(count()) AS value
  FROM signoz_traces.distributed_signoz_index_v3
  WHERE resource_fingerprint GLOBAL IN __resource_filter
    AND timestamp BETWEEN {{.start_datetime}} AND {{.end_datetime}}
    AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  GROUP BY ts
  ORDER BY ts ASC;

Custom Interval (100ms):
  SELECT fromUnixTimestamp64Milli(intDiv(toUnixTimestamp64Milli(timestamp), 100) * 100) AS interval,
         toFloat64(count()) AS count
  FROM signoz_traces.distributed_signoz_index_v3
  WHERE resource_string_service$$name='frontend'
    AND duration_nano >= 50*exp10(6)  -- 50ms
    AND timestamp BETWEEN {{.start_datetime}} AND {{.end_datetime}}
    AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  GROUP BY interval
  ORDER BY interval ASC;

Group By Standard Attribute:
  SELECT toStartOfInterval(timestamp, INTERVAL 1 MINUTE) AS interval,
         attributes_string['http.method'] AS method,
         toFloat64(avg(duration_nano)) AS value
  FROM signoz_traces.distributed_signoz_index_v3
  WHERE attributes_string['http.method'] != ''
    AND timestamp BETWEEN {{.start_datetime}} AND {{.end_datetime}}
    AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  GROUP BY (method, interval)
  ORDER BY (method, interval) ASC;

================================================================================
VALUE QUERIES (SINGLE AGGREGATED VALUE)
================================================================================
Average from Timeseries:
  SELECT avg(value) as value, any(ts) as ts
  FROM (
      SELECT toStartOfInterval(timestamp, INTERVAL 1 MINUTE) AS ts,
             toFloat64(avg(duration_nano)) AS value
      FROM signoz_traces.distributed_signoz_index_v3
      WHERE resource_fingerprint GLOBAL IN __resource_filter
        AND timestamp BETWEEN {{.start_datetime}} AND {{.end_datetime}}
        AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
        AND http_method = 'GET'
      GROUP BY ts
      ORDER BY ts ASC
  )

================================================================================
TABLE QUERIES
================================================================================
Group By with Table Format:
  SELECT now() as ts,
         http_method,
         toFloat64(avg(duration_nano)) AS avg_duration_nano
  FROM signoz_traces.distributed_signoz_index_v3
  WHERE resource_fingerprint GLOBAL IN __resource_filter
    AND timestamp BETWEEN {{.start_datetime}} AND {{.end_datetime}}
    AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
    AND http_method IS NOT NULL
    AND http_method != ''
  GROUP BY http_method, ts
  ORDER BY avg_duration_nano DESC;

================================================================================
ADVANCED USE CASES
================================================================================
Extract Span Event Attributes:
  WITH arrayFilter(x -> JSONExtractString(x, 'name')='Getting customer', events) AS filteredEvents
  SELECT toStartOfInterval(timestamp, INTERVAL 1 MINUTE) AS interval,
         toFloat64(count()) AS count,
         arrayJoin(arrayMap(x -> JSONExtractString(JSONExtractString(x, 'attributeMap'), 'customer_id'),
                            filteredEvents)) AS customer_id
  FROM signoz_traces.distributed_signoz_index_v3
  WHERE not empty(filteredEvents)
    AND timestamp BETWEEN {{.start_datetime}} AND {{.end_datetime}}
    AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  GROUP BY (customer_id, interval)
  ORDER BY (customer_id, interval) ASC;

Latency Between Spans in Trace:
  SELECT interval, round(avg(time_diff), 2) AS avg_latency_ms
  FROM (
      SELECT interval, trace_id,
             if(startTime1 != 0 AND startTime2 != 0,
                (toUnixTimestamp64Nano(startTime2) - toUnixTimestamp64Nano(startTime1)) / 1000000,
                nan) AS time_diff
      FROM (
          SELECT toStartOfInterval(timestamp, toIntervalMinute(1)) AS interval,
                 trace_id,
                 minIf(timestamp, resource_string_service$$name='driver' AND name='/driver.DriverService/FindNearest') AS startTime1,
                 minIf(timestamp, resource_string_service$$name='route' AND name='HTTP GET /route') AS startTime2
          FROM signoz_traces.distributed_signoz_index_v3
          WHERE timestamp BETWEEN {{.start_datetime}} AND {{.end_datetime}}
            AND ts_bucket_start BETWEEN {{.start_timestamp}} - 1800 AND {{.end_timestamp}}
            AND resource_string_service$$name IN ('driver', 'route')
          GROUP BY (interval, trace_id)
      )
  )
  WHERE isNaN(time_diff) = 0
  GROUP BY interval
  ORDER BY interval ASC;

Cross-Signal Query (Logs):
  SELECT toStartOfInterval(fromUnixTimestamp64Nano(timestamp), INTERVAL 1 MINUTE) AS interval,
         toFloat64(count()) AS value
  FROM signoz_logs.distributed_logs_v2
  WHERE timestamp BETWEEN $start_timestamp_nano AND $end_timestamp_nano
    AND ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  GROUP BY interval
  ORDER BY interval ASC;

================================================================================
KEY PATTERNS
================================================================================
Timestamp Filtering (Always Include Both):
  ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
  AND timestamp BETWEEN {{.start_datetime}} AND {{.end_datetime}}

Attribute Access:

  Resource Attributes (SELECT/GROUP BY):
    resource.<keyname>::String
    Example: resource.service.name::String

  Resource Attributes (WHERE - Non-indexed):
    simpleJSONExtractString(labels, 'resource.name')

  Resource Attributes (WHERE - Indexed):
    resource_string_resource$$name

  Standard Attributes (Non-indexed):
    attributes_string['attribute_name']

  Standard Attributes (Indexed):
    attribute_string_attribute_name

Duration Conversions:
  duration_nano >= 50*exp10(6)      -- 50ms to nanoseconds
  duration_nano / 1000000            -- nanoseconds to milliseconds

Variables:
  $start_timestamp    - Unix timestamp (seconds)
  $end_timestamp      - Unix timestamp (seconds)
  {{.start_datetime}} - DateTime format
  {{.end_datetime}}   - DateTime format

Legend Formatting:
  For grouped chart queries, return label columns in SELECT/GROUP BY and set the dashboard legend with {{column_name}}.
  Example: method column -> legend {{method}}

Common Fields:
  - has_error             - Boolean (span error status)
  - http_method           - String (GET, POST, etc.)
  - duration_nano         - UInt64 (span duration)
  - trace_id              - FixedString(32) (trace identifier)
  - resource_fingerprint  - String (for filtering)
  - events                - Array (span events)

Performance Tips:
  1. Always use resource filter CTE for service filtering
  2. Include both timestamp filters
  3. Use indexed attributes when available
  4. Filter on IS NOT NULL and != '' for string fields
  5. Add 1800s buffer to ts_bucket_start for safety
`

const Querybuilder = `
SigNoz Query Builder Reference
Consolidated guide for SigNoz Query Builder, search syntax, operators, and advanced querying.

================================================================================
METRICS NAMING CONVENTIONS (CRITICAL FOR QUERY BUILDER)
================================================================================

When querying OpenTelemetry metrics in Query Builder, you MUST use the correct metric name format:

CRITICAL RULE: OpenTelemetry histogram and summary metrics use DOT NOTATION for suffixes, NOT underscores.

Correct Format (with dots):
  - otelcol_connector_received_items.sum
  - otelcol_processor_batch_batch_send_size.sum
  - signoz_latency.sum
  - signoz_latency.count
  - signoz_latency.bucket
  - http_request_duration_seconds.sum
  - http_request_duration_seconds.count

WRONG Format (with underscores - DO NOT USE):
  - otelcol_connector_received_items_sum        ❌ WRONG
  - otelcol_connector_received_items_count      ❌ WRONG
  - signoz_latency_sum                          ❌ WRONG
  - http_request_duration_seconds_count         ❌ WRONG

Common Metric Suffixes (use dots):
  .sum       - Sum of all values (histogram/summary)
  .count     - Count of observations (histogram/summary)
  .bucket    - Histogram bucket (for percentile calculations)
  .min       - Minimum value
  .max       - Maximum value

Examples by Metric Type:

  Counter Metrics (no suffix needed):
    - http_requests_total
    - signoz_calls_total
    - otelcol_receiver_accepted_spans

  Gauge Metrics (no suffix needed):
    - system_memory_usage
    - process_resident_memory_bytes

  Histogram Metrics (use .sum, .count, .bucket):
    - signoz_latency.sum          (total latency)
    - signoz_latency.count        (number of spans, not requests)
    - signoz_latency.bucket       (for percentiles)
    - http_request_duration.sum
    - http_request_duration.count

  Summary Metrics (use .sum, .count, .quantile):
    - rpc_duration_seconds.sum
    - rpc_duration_seconds.count

When selecting metrics in Query Builder:
  1. Search for the base metric name (e.g., "otelcol_connector_received_items")
  2. Select the appropriate suffix variant (e.g., "otelcol_connector_received_items.sum")
  3. NEVER manually append _sum, _count, etc. with underscores

Common OpenTelemetry Collector Metrics:
  - otelcol_receiver_accepted_spans.sum
  - otelcol_receiver_refused_spans.sum
  - otelcol_processor_batch_batch_send_size.sum
  - otelcol_processor_batch_batch_send_size.count
  - otelcol_exporter_sent_spans.sum
  - otelcol_exporter_send_failed_spans.sum
  - otelcol_connector_received_items.sum
  - otelcol_connector_produced_items.sum

Common SigNoz Metrics:
  - signoz_latency.sum
  - signoz_latency.count
  - signoz_latency.bucket
  - signoz_calls_total

================================================================================
QUERY BUILDER CORE FEATURES
================================================================================

Filtering:
  Apply filters using operators: =, !=, >, >=, <, <=, IN, NOT IN, LIKE, ILIKE, CONTAINS, EXISTS
  Example: service.name = 'api' AND http.status_code >= 400

Aggregation Functions:
  Statistical: count(), count_distinct(), sum(), avg(), min(), max()
  Percentiles: p50(), p95(), p99()
  Rate: rate(), rate_sum(), rate_avg()

Grouping & Result Manipulation:
  Group By: Segment data by attributes
  Order By: Sort ascending/descending
  Limit: Top N results (for time series: limits number of series, not data points)
  Having: Filter aggregated results - count() > 1000 AND count() < 5000
  Missing Values: Records without grouping key → grouped as "". Use field EXISTS to exclude.

Legend Formatting:
  For grouped chart queries, set legend with {{attribute_name}} placeholders that exactly match groupBy keys.
  Required for graph/timeseries, bar, pie, and histogram panels when groupBy is non-empty.
  Examples:
    - groupBy service.name -> legend {{service.name}}
    - groupBy service.name and http.method -> legend {{service.name}} - {{http.method}}
  Without legend, SigNoz shows raw query identifiers.

Multi-Query Analysis:
  Combine queries with formulas:
    - Error Rate: (errors / total) * 100
    - SLA: (requests_under_200ms / total) * 100
  Math Functions: +, -, *, /, log, ln, sqrt, exp, sin, cos, abs, now

Time Aggregation:
  Auto Step Interval:
    - Traces/Logs: Min 5s, auto (time_range / 300) rounded to 5s
    - Metrics: Min 60s, varies by time range
    - Max: 1,500 data points per series
  Examples for traces and logs:
    - 1 hour → 10s steps (360 points)
    - 24 hours → 285s steps (about 300 points)

Trace Operators (V5):
  Analyze parent-child relationships between the spans of traces builder queries, by query name:
    - => Direct child
    - -> Descendant
    - && Both present in the trace
    - || Either present
    - NOT Absent
  Example: A => B, where query A filters service.name = 'frontend' and query B filters service.name = 'customer'

Metrics-Specific Features:
  Temporal Aggregation: Rate, Increase
  Spatial Aggregation: Across dimensions (service, region, etc.)
  Advanced Functions:
    - Exclusion: Cut Off Min/Max
    - Arithmetic: Absolute, Log2, Log10
    - Smoothing: EWMA 3/5/7
    - Time Shift: Time Shift 3600 (1 hour)

  Cost Meter (usage/billing metrics):
    Set source: "meter" on a metrics builder query to chart Cost Meter metrics
    (e.g. signoz.meter.log.size). Discover the current set via signoz_list_metrics
    with source=meter. Meter data is bucketed hourly.

================================================================================
SEARCH SYNTAX
================================================================================

Basic Structure:
  field operator value
  Combine: condition1 AND condition2 OR condition3
  Precedence: NOT > AND > OR (use parentheses!)

Operators Reference:

  Comparison:
    =, !=, <>, <, <=, >, >=

  String Matching:
    - LIKE '%pattern%' - Case-sensitive, wildcards: % (any chars), _ (single char)
    - ILIKE '%pattern%' - Case-insensitive
    - CONTAINS 'text' - Contains text
    - REGEXP 'pattern' - RE2 regex

  Range & Set:
    - BETWEEN min AND max - Inclusive range
    - IN ('val1', 'val2') - Value in list

  Existence:
    - EXISTS - Field exists
    - NOT EXISTS - Field missing

  Boolean:
    - AND, OR, NOT

Field Existence Behavior:

  CRITICAL: Operators behave differently with missing fields!

  Positive Operators (Check Existence):
    =, >, <, LIKE, ILIKE, BETWEEN, IN, CONTAINS, REGEXP
    Example: response_time > 500 only matches records WITH the field.

  Negative Operators (Don't Check):
    !=, <>, NOT LIKE, NOT ILIKE, NOT BETWEEN, NOT IN, NOT CONTAINS, NOT REGEXP
    Example: service.name != 'redis' matches records WITHOUT the field too!

  Best Practice:
    Ambiguous:
      service.name != 'redis'  // Includes records without service.name!
    Explicit:
      service.name EXISTS AND service.name != 'redis'
    Or use positive operators:
      service.name IN ('api', 'web', 'auth')  // Automatically checks existence

Common Pitfalls:
  1. Quoting: quote string values, status = 'active'
  2. LIKE wildcards: message LIKE '%error%' not message LIKE 'error'
  3. Array syntax: region IN ('us', 'eu') not region IN 'us', 'eu'
  4. Precedence: (a OR b) AND c not a OR b AND c
  5. Case: LIKE is case-sensitive, ILIKE is case-insensitive

Regular Expression (REGEXP):
  RE2 Syntax - Fast, safe, linear time
  Common Patterns:
    . - Any character
    * - Zero or more
    + - One or more
    ? - Zero or one
    [abc] - Character set
    \d - Digit
    \w - Word character
    \s - Whitespace
  Examples:
    email REGEXP '^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}$'
    ip_address REGEXP '^\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}$'
    url REGEXP '^https://'
    level REGEXP '^(ERROR|WARN|FATAL)$'
  Note: RE2 doesn't support lookahead/lookbehind or backreferences.

================================================================================
FULL-TEXT SEARCH (LOGS AND TRACES)
================================================================================

For traces, use search('checkout') to match text across span fields or name CONTAINS 'checkout'
to match the span name. Combine search with field predicates such as has_error = true.

For logs, name the field instead of writing a bare word or quoted phrase:
  body CONTAINS 'failed to connect'          // literal text in the message
  body ILIKE '%connection refused%'          // case-insensitive pattern
  body REGEXP '^\\[SnapshotGenerator id=\\d+\\]'  // RE2 regex on the message
  search('timeout')                          // every searchable field, when no single field holds the term

search() can be slow over wide time ranges. See signoz://logs/query-builder-guide for
log scopes and signoz://traces/query-builder-guide for trace filters.

Escaping:
  Only escape these two:
    - Single quote: \'
    - Backslash: \\
  Examples:
    body CONTAINS 'user\'s email'
    body CONTAINS 'C:\\Program Files\\App'
  No escaping needed for: ", [, ], $, etc.

Combining with Fields:
  body CONTAINS 'payment failed' AND service.name = 'payment-service' AND severity_text = 'ERROR'

Performance Tips:
  1. Narrow time range
  2. Add field filters (service.name, severity_text)
  3. Avoid leading wildcards
  4. Start simple, add complexity incrementally

================================================================================
FUNCTIONS REFERENCE
================================================================================

For JSON body fields only.

hasToken(field, "value"):
  Find whole-word token in string (not substring).
  Examples:
    hasToken(body, "john@test.com")
    hasToken(body, "uuid-123")
  Matches: uuid123 in "The uuid123 was generated"
  Doesn't match: uuid123 in "abcuuid123xyz"

has(field, value):
  Check if array contains value.
  Examples:
    has(body.tags, 'production')
    has(body.user_ids, 12345)
    has(body.regions, 'us-east')
  Requires: Field must be an array in JSON body.

Combining Functions:
  has(body.tags, 'production') AND status_code IN (500, 502, 503)
  has(body.user_ids, 12345) AND severity_text = 'ERROR'
  NOT has(body.tags, 'debug')

Common Errors:
  - "unknown function" - Check spelling/case
  - "expects key and value" - Provide both parameters
  - "supports only body JSON" - Use body. prefix (except hasToken)

================================================================================
ADVANCED SEARCH EXAMPLES
================================================================================

Complex Boolean Logic:
  (service.name = 'auth' OR service.name = 'user') AND status_code >= 400

Nested Conditions:
  region = 'us-east' AND (
    (status = 'error' AND retry_count > 3) OR
    (status = 'timeout' AND response_time_ms > 5000)
  )

Production Incident Investigation:
  deployment.environment = 'production' AND
  severity_text IN ('ERROR', 'FATAL') AND (
    (error.type = 'DatabaseError' AND body CONTAINS 'connection') OR
    (error.type = 'TimeoutError' AND response_time_ms > 30000) OR
    (http.status_code >= 500 AND http.url LIKE '%/critical/%')
  )

User Experience Monitoring:
  user.tier = 'premium' AND
  service.name = 'api-gateway' AND (
    (http.method = 'GET' AND response_time_ms > 2000) OR
    (http.method = 'POST' AND response_time_ms > 5000)
  ) AND
  k8s.namespace.name = 'production'

Security Event Detection:
  (
    (body CONTAINS 'authentication failed' AND client.ip NOT LIKE '10.%') OR
    (http.status_code = 403 AND request_count > 10) OR
    (body REGEXP '(sql injection|xss|csrf)' AND severity_text = 'WARNING')
  )

Performance Degradation:
  service.name = 'database-service' AND (
    (query.type = 'SELECT' AND execution_time_ms > 1000 AND
     table_name IN ('users', 'orders', 'payments')) OR
    (query.type IN ('INSERT', 'UPDATE') AND execution_time_ms > 500 AND
     affected_rows > 1000)
  ) AND deployment.environment = 'production'

Kubernetes Pod Issues:
  k8s.pod.name LIKE 'payment-service-%' AND
  k8s.namespace.name = 'production' AND (
    (severity_text = 'ERROR' AND body CONTAINS 'OOMKilled') OR
    (restart_count > 5) OR
    (body CONTAINS 'CrashLoopBackOff')
  )

Cross-Service Transaction Tracing:
  (trace_id = '123e4567-e89b-12d3-a456-426614174000' OR
   correlation_id = 'ORDER-2024-001') AND
  service.name IN ('order-service', 'payment-service', 'inventory-service')

Feature Flag Analysis:
  has(body.feature_flags, 'new-checkout-flow') AND (
    (conversion.success = true AND response_time_ms < 3000) OR
    (severity_text = 'ERROR' AND body CONTAINS 'feature flag evaluation failed')
  ) AND deployment.environment = 'production'

================================================================================
BEST PRACTICES
================================================================================

Query Building Workflow:
  1. Start broad: service.name = 'payment' AND deployment.environment = 'production'
  2. Add severity: ... AND severity_text IN ('ERROR', 'FATAL')
  3. Add conditions: ... AND (http.status_code >= 500 OR response_time_ms > 5000)
  4. Add context: ... AND user.tier = 'premium'

Performance Optimization:

  Query Level:
    1. Filter early - Apply restrictive filters first
    2. Limit scope - Use specific time ranges
    3. Resource attributes - Use indexed fields (service.name, severity_text)
    4. Aggregation efficiency - Choose appropriate time windows

  Dashboard Level:
    1. Adjust refresh frequency
    2. Optimize time ranges
    3. Limit concurrent queries

Common Patterns:
  Pattern                | Example                              | Use Case
  -----------------------|--------------------------------------|---------------------------
  Multi-service          | service IN ('a', 'b')                | Cross-service analysis
  Nested OR              | (cond1 OR cond2) AND cond3           | Complex filtering
  Range + Pattern        | status >= 400 AND url LIKE '%api%'   | API error tracking
  Regex + Field          | body REGEXP 'pattern' AND service='x'| Pattern detection
  Array + Field          | has(body.tags, 'x') AND status = 'y' | Tag-based filtering

Troubleshooting:
  Slow Queries:
    - Check time range
    - Use resource attributes in WHERE
    - Reduce GROUP BY cardinality
    - Increase aggregation intervals
  No Results:
    - Verify filter syntax
    - Check time range includes data
    - Confirm field existence
  Unexpected Results:
    - Review AND vs OR logic
    - Check operator precedence (use parentheses!)
    - Validate field existence behavior

================================================================================
QUICK REFERENCE TABLES
================================================================================

Operators Summary:
  Category     | Positive (Checks Exists)        | Negative (Doesn't Check)
  -------------|----------------------------------|----------------------------------
  Equality     | =                                | !=, <>
  Comparison   | <, <=, >, >=                     | -
  Pattern      | LIKE, ILIKE                      | NOT LIKE, NOT ILIKE
  Range        | BETWEEN                          | NOT BETWEEN
  Set          | IN                               | NOT IN
  Text         | CONTAINS                         | NOT CONTAINS
  Regex        | REGEXP                           | NOT REGEXP
  Existence    | EXISTS                           | NOT EXISTS

Aggregation Functions:
  Function         | Syntax                  | Description
  -----------------|-------------------------|--------------------------------
  Count            | count()                 | Total occurrences
  Count Distinct   | count_distinct(field)   | Unique values
  Sum              | sum(field)              | Total of values
  Average          | avg(field)              | Mean value
  Min/Max          | min(field), max(field)  | Range boundaries
  Percentiles      | p50(), p95(), p99()     | Distribution analysis
  Rate             | rate()                  | Occurrences per time unit
  Rate Sum         | rate_sum(field)         | Change in totals
  Rate Avg         | rate_avg(field)         | Change in averages

Common Query Patterns:
  Operation        | Syntax                      | Example
  -----------------|-----------------------------|---------------------------------
  Equality         | field = 'value'             | service.name = 'api'
  Comparison       | field > value               | duration > 1000
  Pattern          | field LIKE '%pattern%'      | message LIKE '%error%'
  Case-insensitive | field ILIKE '%pattern%'     | path ILIKE '%/api/%'
  In list          | field IN (val1, val2)       | region IN ('us', 'eu')
  Exists           | field EXISTS                | user_id EXISTS
  Log text         | body CONTAINS 'text'        | body CONTAINS 'connection timeout'
  Regex            | field REGEXP 'pattern'      | email REGEXP '^[a-z]+@'
  Array check      | has(field, value)           | has(body.tags, 'prod')
  Token search     | hasToken(field, "token")    | hasToken(body, "uuid123")
`
