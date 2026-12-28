-- SigNoz ClickHouse SQL, table view. Set both service names and the gateway
-- operation to match your traces. The gateway must propagate its own span ID.
WITH tools AS (
    SELECT trace_id,
        attributes_string['mcp.http.remote_parent_span_id'] AS remote_id,
        attributes_string['mcp.client_source'] AS source,
        attributes_string['gen_ai.tool.name'] AS tool,
        attributes_string['mcp.query.language'] AS language,
        attributes_string['mcp.query.signal'] AS signal,
        attributes_string['mcp.query.range'] AS range_bucket,
        attributes_string['mcp.tool.outcome'] AS outcome,
        attributes_number['mcp.upstream.retry_count'] AS retries,
        attributes_number['mcp.upstream.attempts_after_disconnect'] AS late_attempts,
        toUnixTimestamp64Nano(timestamp) AS started,
        started + toInt64(duration_nano) AS finished
    FROM signoz_traces.distributed_signoz_index_v3
    PREWHERE ts_bucket_start BETWEEN $start_timestamp - 1800 AND $end_timestamp
        AND timestamp >= $start_datetime AND timestamp < $end_datetime
        AND resource_string_service$$name = 'signoz-mcp-server'
        AND startsWith(name, 'tools/call ')
    WHERE mapContains(attributes_bool, 'mcp.http.disconnected')
), gateway AS (
    SELECT trace_id, span_id, response_status_code AS status,
        toUnixTimestamp64Nano(timestamp) + toInt64(duration_nano) AS closed
    FROM signoz_traces.distributed_signoz_index_v3
    PREWHERE ts_bucket_start BETWEEN $start_timestamp - 3600 AND $end_timestamp
        AND timestamp >= $start_datetime - INTERVAL 30 MINUTE AND timestamp < $end_datetime
        AND resource_string_service$$name = 'example-gateway' AND name = 'POST /mcp'
)
SELECT source, tool, language, signal, range_bucket, outcome,
    ifNull(nullIf(g.status, ''), 'unknown') AS gateway_status,
    count() AS calls,
    countIf(gateway_status = '504' OR outcome = 'timeout') AS timeouts,
    sum(retries) AS retry_count,
    sum(late_attempts) AS attempts_after_disconnect,
    sumIf(greatest(0, finished - greatest(started, g.closed)), gateway_status IN ('499', '504')) / 1e9 AS seconds_after_gateway_close
FROM tools AS t
GLOBAL LEFT ANY JOIN gateway AS g ON t.trace_id = g.trace_id AND t.remote_id = g.span_id
GROUP BY source, tool, language, signal, range_bucket, outcome, gateway_status
ORDER BY timeouts DESC, calls DESC
