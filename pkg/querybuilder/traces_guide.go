package querybuilder

// EntrySpanFilter scopes a trace query to the spans SigNoz counts as a
// service's requests. Every text that gives a client the filter reads it here,
// except metricsrules.MetricsGuide, which this package's tests import.
const EntrySpanFilter = "isEntryPoint = true OR isRoot = true"

const TracesQueryBuilderGuide = `
=== SIGNOZ QUERY BUILDER V5 — TRACES GUIDE ===

== FILTER EXPRESSION FORMAT ==

Filters are a STRING expression in filter.expression, NOT a structured {op, items} object.

CORRECT:   "filter": {"expression": "has_error = true AND k8s.namespace.name = 'my-ns'"}
INCORRECT: "filter": {"op": "AND", "items": [...]}

Operators: =  !=  >  >=  <  <=  IN  NOT IN  LIKE  NOT LIKE  ILIKE  NOT ILIKE  CONTAINS  NOT CONTAINS  REGEXP  NOT REGEXP  BETWEEN  NOT BETWEEN  EXISTS  NOT EXISTS
Combine:   AND  OR  (use parentheses for precedence)

No other operators exist: write STARTS WITH as LIKE 'prefix%', IS NULL as NOT EXISTS, IS NOT NULL
as EXISTS, and PromQL's =~ and !~ as REGEXP and NOT REGEXP. Use search('text') to match text across span fields.
A bare word, quoted phrase alone or key:value is invalid. For a known ID, filter trace_id = '<id>'.

Examples:
  search('worldpay') AND has_error = true
  has_error = true
  duration_nano > 500000000
  status_code_string = 'Error'
  name LIKE '%payment%'
  has_error = true AND k8s.namespace.name = 'prod'
  (has_error = true OR duration_nano > 1000000000) AND service.name = 'checkout'
  isRoot = true AND service.name = 'checkout'

== SPAN SCOPE ==

  isRoot = true         — root spans, the first span of each trace
  isEntryPoint = true   — spans where a request enters a service, other than the trace root

Both fields accept only "= true" in filters. Keep them out of groupBy and selectFields;
SigNoz rejects them there.
To compare roots with non-root service entries for checkout, run the same aggregation over
the same time range with each filter separately.
  service.name = 'checkout' AND isRoot = true
  service.name = 'checkout' AND isEntryPoint = true

For all non-root spans, including internal work, filter on parent_span_id != ''.
For a breakdown by isEntryPoint, run count() with and without isEntryPoint = true.
Subtract the filtered count from the total to count the remaining spans. Keep the same
time range and other filters.

For request counts, rates and latency, use the same entry filter as signoz_list_services.
Without it, nested server spans can count one request twice. Keep the same request scope
on both sides of an error rate. isRoot = true matches roots of any kind, including Internal,
Consumer and Client.

All service entries
  ` + EntrySpanFilter + `
Incoming server requests, including gRPC
  (` + EntrySpanFilter + `) AND kind_string = 'Server'
HTTP requests when the method distinguishes HTTP from RPC
  (` + EntrySpanFilter + `) AND kind_string = 'Server' AND http_method != ''

SigNoz derives http_method from http.request.method or the older http.method. Check
server spans for the service and time range first. If methods are missing or gRPC spans
carry them too, use another verified HTTP filter or explain that you cannot isolate HTTP.

== FIELD DISCOVERY ==

An unknown key may not fail: SigNoz can match a guessed attribute, return the warning
"key <name> not found in metadata", and match no rows; read that warning as an absent key.
Built-in span columns are stable, but resource and span attributes depend
on this workspace's instrumentation. Do not guess unfamiliar field names. Discover keys, then confirm
their observed values before filtering:
  signoz_get_field_keys(signal="traces", fieldContext="span")
  signoz_get_field_keys(signal="traces", fieldContext="resource")
  signoz_get_field_keys(signal="traces", fieldContext="attribute")
  signoz_get_field_values(signal="traces", name="<field>", fieldContext="<matching context>")

Span attributes use fieldContext "attribute" everywhere: in the discovery tools and in Query Builder
selectFields and groupBy entries. Older query payloads spell the same context with the legacy value
"tag"; translate it to "attribute" for discovery, because SigNoz does not read "tag" as
"attribute" there. The resource and attribute names below are common examples, not a complete
catalog for every workspace.

== FIELD NAMES — THREE CATEGORIES ==

--- 1. Built-in span columns (snake_case, fieldContext: "span") ---

Use these directly by name in filter expressions. In selectFields, use fieldContext "span"
to make the built-in/span-column intent explicit:

  has_error            bool      — whether the span has an error
  status_message       string    — OTel status message
  status_code_string   string    — span status: 'Ok', 'Error', or 'Unset' (prefer has_error = true for errors)
  status_code          number    — numeric OTel status code
  duration_nano        number    — span duration in nanoseconds
  trace_id             string    — trace identifier
  span_id              string    — span identifier
  parent_span_id       string    — parent span identifier
  name                 string    — span/operation name
  timestamp            number    — span start timestamp
  http_method          string    — HTTP method
  http_url             string    — HTTP URL
  kind_string          string    — 'Server', 'Client', 'Internal', 'Producer', 'Consumer'
  response_status_code string    — HTTP response status as string; do not use for numeric comparisons

For numeric HTTP status comparisons, use a numeric span attribute such as
attribute.http.response.status_code after verifying it exists for your data.

selectFields entry:
  {"name": "has_error", "fieldDataType": "bool", "signal": "traces", "fieldContext": "span"}
  {"name": "duration_nano", "fieldDataType": "number", "signal": "traces", "fieldContext": "span"}
  {"name": "name", "fieldDataType": "string", "signal": "traces", "fieldContext": "span"}

--- 2. Resource attributes (dot notation, fieldContext: "resource") ---

OTel resource attributes set by the SDK/collector on the originating entity:

  service.name              string — service name
  k8s.namespace.name        string — Kubernetes namespace
  k8s.pod.name              string — Kubernetes pod name
  k8s.node.name             string — Kubernetes node name
  k8s.cluster.name          string — Kubernetes cluster name
  signoz.deployment.tier    string — custom deployment tier tag
  host.name                 string — host name

selectFields entry (fieldContext: "resource" required):
  {"name": "service.name", "fieldDataType": "string", "signal": "traces", "fieldContext": "resource"}
  {"name": "k8s.namespace.name", "fieldDataType": "string", "signal": "traces", "fieldContext": "resource"}

--- 3. Span attributes (dot notation, fieldContext: "attribute") ---

OTel span attributes set per-span:

  http.response.status_code number — HTTP status code attribute
  db.system          string — database system (e.g. "postgresql")
  db.operation       string — database operation
  rpc.method         string — RPC method name
  messaging.system   string — messaging system (e.g. "kafka")

selectFields entry (fieldContext: "attribute" required):
  {"name": "http.response.status_code", "fieldDataType": "number", "signal": "traces", "fieldContext": "attribute"}

== RESULT BOUNDS AND ORDERING ==

Set a positive limit and explicit order on standalone builder_query entries and on each
builder_formula result. For a formula, default to limit 100 and order by __result desc.
Omit limit and order on its builder_query inputs unless the user wants to rank groups
before the calculation. An input limit can drop groups before the formula runs.

For standalone builder_query entries:

  raw / trace: limit 100; order by timestamp desc
  scalar:      limit 100 groups; order by the primary aggregation desc unless the task needs another order
  time_series: limit 100 groups; order by the primary aggregation desc unless the task needs another order

In scalar and time_series builder_query entries, set order[].key.name to a groupBy key or an
expression exactly as written in aggregations (count(), p99(duration_nano)).
` + aggregateOrderColumns + `

For time_series queries with groupBy, the limit selects top groups using the ordering across the ENTIRE
time range, not each time bucket. A short-lived spike can fall outside the selected groups. Use an explicit
smaller limit only when the user asks for top N; use a larger limit when completeness
matters more than response size.

== COMPLETE WORKING EXAMPLES ==

--- Example 1: Raw error spans (requestType: "raw") ---

{
  "schemaVersion": "v1",
  "start": 1756386047000,
  "end": 1756387847000,
  "requestType": "raw",
  "compositeQuery": {
    "queries": [
      {
        "type": "builder_query",
        "spec": {
          "name": "A",
          "signal": "traces",
          "disabled": false,
          "limit": 100,
          "offset": 0,
          "order": [{"key": {"name": "timestamp"}, "direction": "desc"}],
          "having": {"expression": ""},
          "filter": {"expression": "has_error = true AND k8s.namespace.name = 'prod'"},
          "selectFields": [
            {"name": "service.name", "fieldDataType": "string", "signal": "traces", "fieldContext": "resource"},
            {"name": "name",          "fieldDataType": "string", "signal": "traces", "fieldContext": "span"},
            {"name": "has_error",     "fieldDataType": "bool",   "signal": "traces", "fieldContext": "span"},
            {"name": "duration_nano", "fieldDataType": "number", "signal": "traces", "fieldContext": "span"},
            {"name": "status_message","fieldDataType": "string", "signal": "traces", "fieldContext": "span"},
            {"name": "trace_id",      "fieldDataType": "string", "signal": "traces", "fieldContext": "span"},
            {"name": "span_id",       "fieldDataType": "string", "signal": "traces", "fieldContext": "span"}
          ]
        }
      }
    ]
  },
  "formatOptions": {"formatTableResultForUI": false, "fillGaps": false},
  "variables": {}
}

--- Example 2: Aggregation query — error count grouped by service (requestType: "scalar") ---

{
  "schemaVersion": "v1",
  "start": 1756386047000,
  "end": 1756387847000,
  "requestType": "scalar",
  "compositeQuery": {
    "queries": [
      {
        "type": "builder_query",
        "spec": {
          "name": "A",
          "signal": "traces",
          "disabled": false,
          "limit": 100,
          "offset": 0,
          "having": {"expression": ""},
          "filter": {"expression": "has_error = true"},
          "aggregations": [
            {"expression": "count()"}
          ],
          "groupBy": [
            {"name": "service.name", "fieldDataType": "string", "signal": "traces", "fieldContext": "resource"}
          ],
          "order": [{"key": {"name": "count()"}, "direction": "desc"}]
        }
      }
    ]
  },
  "formatOptions": {"formatTableResultForUI": false, "fillGaps": false},
  "variables": {}
}

--- Example 3: Time series — P99 request latency over time (requestType: "time_series") ---

{
  "schemaVersion": "v1",
  "start": 1756386047000,
  "end": 1756387847000,
  "requestType": "time_series",
  "compositeQuery": {
    "queries": [
      {
        "type": "builder_query",
        "spec": {
          "name": "A",
          "signal": "traces",
          "disabled": false,
          "stepInterval": 60,
          "limit": 100,
          "offset": 0,
          "order": [{"key": {"name": "p99(duration_nano)"}, "direction": "desc"}],
          "having": {"expression": ""},
          "filter": {"expression": "service.name = 'checkout' AND (` + EntrySpanFilter + `)"},
          "aggregations": [
            {"expression": "p99(duration_nano)"}
          ]
        }
      }
    ]
  },
  "formatOptions": {"formatTableResultForUI": false, "fillGaps": false},
  "variables": {}
}

== TIMESTAMP FORMAT ==

The top-level "start" and "end" request fields are Unix milliseconds (13-digit), e.g. 1756386047000.
Prefer start/end to bound the time window. The built-in "timestamp" COLUMN is nanosecond-scale
(DateTime64(9)), so do NOT put a millisecond value in an inline "timestamp" filter; use start/end instead.

== QUICK REFERENCE ==

| Need                        | Field              | fieldContext  |
|-----------------------------|--------------------|---------------|
| Is error span?              | has_error          | span          |
| Span duration               | duration_nano      | span          |
| Operation name              | name               | span          |
| Trace ID                    | trace_id           | span          |
| Span ID                     | span_id            | span          |
| Service name                | service.name       | resource      |
| Kubernetes namespace        | k8s.namespace.name | resource      |
| HTTP response code (attr)   | http.response.status_code | attribute |
`
