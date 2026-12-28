package querybuilder

const aggregateOrderColumns = `You can also use a zero-based index or result column. Both 1 and __result_1 select the second
aggregation. Use __result only with one aggregation. Do not use the query name (A) or timestamp.`

const LogsQueryBuilderGuide = `
=== SIGNOZ QUERY BUILDER V5 - LOGS GUIDE ===

== FILTER EXPRESSION FORMAT ==

Filters are a STRING expression in filter.expression - NOT a structured {op, items} object.

CORRECT:   "filter": {"expression": "severity_text = 'ERROR' AND body CONTAINS 'timeout'"}
INCORRECT: "filter": {"op": "AND", "items": [...]}

Operators: =  !=  >  >=  <  <=  IN  NOT IN  LIKE  NOT LIKE  ILIKE  NOT ILIKE  CONTAINS  NOT CONTAINS  REGEXP  NOT REGEXP  BETWEEN  NOT BETWEEN  EXISTS  NOT EXISTS
Combine:   AND  OR  (use parentheses for precedence)

No other operators exist: write STARTS WITH as LIKE 'prefix%', IS NULL as NOT EXISTS, IS NOT NULL
as EXISTS, and PromQL's =~ and !~ as REGEXP and NOT REGEXP. Use an operator between the key
and the value. A colon specifies the field type, so key:value is not an equality test.
A bare word or quoted phrase with no key is a full-text search, as with search() below.

Examples:
  severity_text = 'ERROR'
  body CONTAINS 'timeout'
  service.name = 'checkout' AND severity_text IN ('ERROR', 'FATAL')   <- only if this workspace's logs carry service.name (see FIELD NAMES AND CONTEXTS)
  body.user.id = '12345'
  body.error.message ILIKE '%connection refused%'
  trace_id = 'abc123def456'
  (severity_text = 'ERROR' OR body CONTAINS 'panic') AND k8s.namespace.name = 'prod'

== FIELD NAMES AND CONTEXTS ==

An unknown key may not fail: SigNoz can match guessed attribute and body spellings, return the
warning "key <name> not found in metadata", and match no rows. Read that warning as an absent key,
not as an empty result. Do not guess field names. If unsure, call:
  signoz_get_field_keys(signal="logs", fieldContext="resource")
  signoz_get_field_keys(signal="logs", fieldContext="attribute")
  signoz_get_field_values(signal="logs", name="<field>")

Log keys are workspace-specific: logs have no spec-mandated resource attributes, so even
service.name exists only when the log pipeline sets it. A filter on a key this workspace's
logs never carried usually returns no rows with the "not found in metadata" warning (some
deployments reject it with "key ... not found" instead); discover valid keys as above and use
an existing one (e.g. k8s.deployment.name) instead of retrying the same filter.

Group by and select only keys signoz_get_field_keys returns. An unknown groupBy key can come
back as one empty group. A body field (body.<path>) filters everywhere, but group by and
selection work only for paths signoz_get_field_keys(signal="logs", fieldContext="body") lists,
and it lists body paths only where the workspace stores JSON log bodies. For any other body
path SigNoz answers "can be filtered but not selected or grouped" or "field not found"; filter
on the body field and group by an attribute instead.

Check data.warning for ambiguous keys before interpreting an empty result or a count.
If a key matches a resource and another context, SigNoz warns and filters on the resource.
Without a resource match, a bare key can match several contexts.
Use resource.status for the resource or attribute.status for the value on each log record.
Use scope.<key> for a scope attribute.

When logs store status as both a number and a string, attribute.status = 503 can match both.
Put the type after the key to select one.
  attribute.status:number = 503      matches the number 503
  attribute.status:string = '503'    matches the text '503'

--- 1. Built-in log columns ---

Use these directly by name in filter expressions:

  timestamp       datetime  - log timestamp (stored as Unix NANOSECONDS; see TIMESTAMP FORMAT)
  body            string    - rendered log body
  severity_text   string    - recorded severity, as the source wrote it; DEBUG, INFO, WARN, ERROR, and FATAL are common
                              examples, not an exhaustive enum. = is case-sensitive, so ERROR does not match error;
                              discover the values first, or use IN ('ERROR', 'error') when both spellings occur.
                              The severity shortcut on the log tools matches any case and as a prefix
  severity_number number    - numeric severity when present
  trace_id        string    - linked trace identifier
  span_id         string    - linked span identifier
  trace_flags     number    - W3C trace flags
  id              string    - unique log record id (also the default secondary sort key)
  scope_name      string    - instrumentation scope / logger name (fieldContext: "scope")
  scope_version   string    - instrumentation scope version (fieldContext: "scope")

Examples:
  severity_text = 'ERROR'
  trace_id = '4bf92f3577b34da6a3ce929d0e0e4736'
  trace_flags = 1

--- 2. Resource attributes (dot notation, fieldContext: "resource") ---

OTel resource attributes describe the emitting service, host, pod, or deployment.
Discover real keys first with signoz_get_field_keys(signal="logs", fieldContext="resource").

Common examples:
  service.name
  k8s.namespace.name
  k8s.pod.name
  k8s.cluster.name
  host.name
  deployment.environment

Filter examples:
  service.name = 'checkout'
  k8s.namespace.name = 'prod'
  resource.service.name = 'checkout'

groupBy/selectFields entry:
  {"name": "service.name", "fieldDataType": "string", "signal": "logs", "fieldContext": "resource"}

--- 3. Log attributes (fieldContext: "attribute") ---

Log attributes are key-value fields attached to individual log records.
They vary by application and collector pipeline, so discover them before use:
  signoz_get_field_keys(signal="logs", fieldContext="attribute")

Common examples when instrumented:
  http.method
  http.status_code
  exception.type
  exception.message
  workflow_run_id
  user.id

Filter examples:
  http.status_code >= 500
  attribute.http.status_code >= 500
  workflow_run_id = 'wr_123'
  attribute.workflow_run_id = 'wr_123'

groupBy/selectFields entry:
  {"name": "workflow_run_id", "fieldDataType": "string", "signal": "logs", "fieldContext": "attribute"}

--- 4. Body text and body JSON path search ---

Use body for full rendered-message text search:
  body CONTAINS 'timeout'
  body ILIKE '%connection refused%'

Use body.<json path> only when the log body is JSON and you need a nested field. If a record's body is not
valid JSON, body.<path> (and has(...)) match nothing for that row; prefer body CONTAINS / ILIKE when you
are unsure the body is JSON:
  body.user.id = '12345'
  body.error.code = 'E_CONN_RESET'
  body.request.method = 'POST'
  body.latency_ms >= 1000

For arrays inside JSON bodies, mark the path as an array with the [*] suffix and use has():
  has(body.tags[*], 'production')

--- 5. Full-text search: search() ---

Use search() when the target field is unknown or the term may appear in several fields:

  search('timeout')                                    case-insensitive; fans out to every searchable log column
  search('timeout', body)                              body column only
  search('timeout', body, resource)                    multiple scopes are ORed
  search('timeout', 'attribute')                       scopes may be quoted or bare
  NOT search('timeout') AND severity_text = 'ERROR'    surrounding filters keep normal AND/NOT semantics

Valid scopes are exactly: body, attribute, resource, and log. Invalid scopes hard-error. The
term is literal (no wildcards or regex). search() scans every column in its scopes, so it is slow
on wide time ranges: SigNoz returns a warning and may reject a query whose estimated scan is too
large. Narrow the time range, add a scope, or add resource filters. Once signoz_get_field_keys
identifies the field, prefer a field predicate:
  body CONTAINS 'timeout'                                   message text
  attribute.error.type = 'TimeoutError'                     structured attribute
  resource.service.name = 'checkout' AND search('timeout')  resource filter narrows the scan

Quoting inside filter expressions: double each backslash, escape each apostrophe with a
backslash, then wrap in single quotes. Double-quoted terms follow the same escape rules.

  search('it\'s')            term: it's
  search('C:\\logs')        term: C:\logs

The signoz_search_logs searchText parameter escapes the literal for you. With the default
searchScope (body) it builds body CONTAINS; attribute, resource, and all build search(). When
searchText and filter are both supplied they combine with AND. In a hand-written filter, % and _
inside CONTAINS or LIKE act as wildcards; write \\% and \\_ to match them literally.
A bare full-text token is still an error when the backend has no configured full-text column;
write search() explicitly.

== AUDIT EVENTS (source "audit") ==

SigNoz records each create, update, delete, attach, and detach in this SigNoz workspace as an
audit event: who changed what, and whether it succeeded. Reads are not recorded. Query audit
events with source="audit" on signoz_search_logs and signoz_aggregate_logs, or with
"source": "audit" in a logs builder_query spec. Without it, the same filters read application
logs.

Field discovery does not list audit attributes: signoz_get_field_keys does not return them and
signoz_get_field_values returns no values for them. Use the names below. To see the values present in this workspace, group by the field:
  signoz_aggregate_logs(source="audit", aggregations="count()", groupBy="signoz.principal.email")

Bare names resolve to the right context; resource.<key> and attribute.<key> also work.

Built-in columns:
  body                 "<principal> <action> <kind> (<id>)", e.g. "alice@acme.com (<user id>) deleted dashboard (<id>)";
                       a failure reads "failed to <verb>" and ends with the error type
  event_name           signoz.audit.create, signoz.audit.update, signoz.audit.delete, signoz.audit.attach,
                       signoz.audit.detach
  severity_text        INFO on success, ERROR on failure
  trace_id, span_id    the API request that made the change

Who (attribute):
  signoz.principal.email             email of the caller, when it has one
  signoz.principal.id                user or service account id
  signoz.principal.type              user, service_account
  signoz.principal.identn.provider   how the caller signed in: tokenizer (session), api_key, impersonation,
                                     internal, anonymous
  signoz.organization.id             organization id

What (attribute):
  signoz.audit.verb                  create, update, delete, attach, detach
  signoz.audit.outcome               success, failure
  signoz.audit.action_category       access_control, configuration_changes, data_access
  exception.type                     error type, on failures only

On what (resource):
  signoz.resource.kind               the changed object's kind, e.g. dashboard, rule (alert rule), saved-view,
                                     notification-channel, user, role, serviceaccount
  signoz.resource.id                 the changed object's id
  signoz.resource.object             object path ending in the id
  service.name                       always "signoz"; do not filter on it

Attach and detach also name the other object (attribute): signoz.resource.target.kind,
signoz.resource.target.id, and signoz.resource.target.object.

The API request (attribute): http.request.method, http.route, http.response.status_code (number),
url.path, client.address, user_agent.original.

Audit rows differ from application log rows: body is {"message": "..."}, attributes is one flat
object, and resource attributes are under resource.attributes. There are no attributes_string or
resources_string maps.

Filter examples:
  signoz.resource.kind = 'dashboard' AND signoz.audit.verb = 'delete'
  signoz.principal.email = 'alice@acme.com' AND signoz.audit.outcome = 'failure'
  signoz.resource.kind = 'rule' AND signoz.resource.id = '<rule id>'
  event_name IN ('signoz.audit.attach', 'signoz.audit.detach') AND signoz.resource.kind = 'role'

== RESULT BOUNDS AND ORDERING ==

Set a positive limit and explicit order on standalone builder_query entries and on each
builder_formula result. For a formula, default to limit 100 and order by __result desc.
Omit limit and order on its builder_query inputs unless the user wants to rank groups
before the calculation. An input limit can drop groups before the formula runs.

For standalone builder_query entries:

  raw:        limit 100; order by timestamp desc, then id desc for stable offset pagination
  scalar:     limit 100 groups; order by the primary aggregation desc unless the task needs another order
  time_series: limit 100 groups; order by the primary aggregation desc unless the task needs another order

In scalar and time_series builder_query entries, set order[].key.name to a groupBy key or an
expression exactly as written in aggregations (count(), count_distinct(trace_id)).
` + aggregateOrderColumns + `

For time_series queries with groupBy, the limit selects top groups using the ordering across the ENTIRE
time range, not each time bucket. A short-lived spike can fall outside the selected groups. Use an explicit
smaller limit only when the user asks for top N; use a larger limit when completeness
matters more than response size.

== COMPLETE WORKING EXAMPLES ==

--- Example 1: Raw error logs for a service (requestType: "raw") ---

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
          "signal": "logs",
          "disabled": false,
          "limit": 100,
          "offset": 0,
          "order": [
            {"key": {"name": "timestamp"}, "direction": "desc"},
            {"key": {"name": "id"}, "direction": "desc"}
          ],
          "having": {"expression": ""},
          "filter": {"expression": "service.name = 'checkout' AND severity_text = 'ERROR' AND body CONTAINS 'timeout'"}
        }
      }
    ]
  },
  "formatOptions": {"formatTableResultForUI": false, "fillGaps": false},
  "variables": {}
}

--- Example 2: Raw logs matching JSON body fields (requestType: "raw") ---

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
          "signal": "logs",
          "disabled": false,
          "limit": 100,
          "offset": 0,
          "order": [
            {"key": {"name": "timestamp"}, "direction": "desc"},
            {"key": {"name": "id"}, "direction": "desc"}
          ],
          "having": {"expression": ""},
          "filter": {"expression": "body.user.id = '12345' AND body.request.method = 'POST'"}
        }
      }
    ]
  },
  "formatOptions": {"formatTableResultForUI": false, "fillGaps": false},
  "variables": {}
}

--- Example 3: Aggregation - error count grouped by service (requestType: "scalar") ---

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
          "signal": "logs",
          "disabled": false,
          "limit": 100,
          "offset": 0,
          "having": {"expression": ""},
          "filter": {"expression": "severity_text IN ('ERROR', 'FATAL')"},
          "aggregations": [
            {"expression": "count()"}
          ],
          "groupBy": [
            {"name": "service.name", "fieldDataType": "string", "signal": "logs", "fieldContext": "resource"}
          ],
          "order": [{"key": {"name": "count()"}, "direction": "desc"}]
        }
      }
    ]
  },
  "formatOptions": {"formatTableResultForUI": false, "fillGaps": false},
  "variables": {}
}

--- Example 4: Time series - error logs per minute (requestType: "time_series") ---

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
          "signal": "logs",
          "disabled": false,
          "stepInterval": 60,
          "limit": 100,
          "offset": 0,
          "order": [{"key": {"name": "count()"}, "direction": "desc"}],
          "having": {"expression": ""},
          "filter": {"expression": "service.name = 'checkout' AND severity_text = 'ERROR'"},
          "aggregations": [
            {"expression": "count()"}
          ]
        }
      }
    ]
  },
  "formatOptions": {"formatTableResultForUI": false, "fillGaps": false},
  "variables": {}
}

--- Example 5: Cross-field full-text search (requestType: "raw") ---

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
          "signal": "logs",
          "disabled": false,
          "limit": 100,
          "offset": 0,
          "order": [
            {"key": {"name": "timestamp"}, "direction": "desc"},
            {"key": {"name": "id"}, "direction": "desc"}
          ],
          "having": {"expression": ""},
          "filter": {"expression": "search('timeout', body, resource) AND severity_text = 'ERROR'"}
        }
      }
    ]
  },
  "formatOptions": {"formatTableResultForUI": false, "fillGaps": false},
  "variables": {}
}

--- Example 6: Audit events - deletions per person and object kind (requestType: "scalar") ---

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
          "signal": "logs",
          "source": "audit",
          "disabled": false,
          "limit": 100,
          "offset": 0,
          "having": {"expression": ""},
          "filter": {"expression": "signoz.audit.verb = 'delete'"},
          "aggregations": [
            {"expression": "count()"}
          ],
          "groupBy": [
            {"name": "signoz.principal.email", "fieldDataType": "string", "signal": "logs", "fieldContext": "attribute"},
            {"name": "signoz.resource.kind", "fieldDataType": "string", "signal": "logs", "fieldContext": "resource"}
          ],
          "order": [{"key": {"name": "count()"}, "direction": "desc"}]
        }
      }
    ]
  },
  "formatOptions": {"formatTableResultForUI": false, "fillGaps": false},
  "variables": {}
}

== TIMESTAMP FORMAT ==

The top-level "start" and "end" request fields are Unix milliseconds (13-digit), e.g. 1756386047000;
the backend auto-scales them to nanoseconds. Prefer start/end to bound the time window.
The built-in "timestamp" COLUMN stores Unix NANOSECONDS, so an inline filter like "timestamp >= ..." must
use a nanosecond value (e.g. 1756386047000000000), not milliseconds; otherwise it silently matches everything.

== QUICK REFERENCE ==

| Need                         | Field example            | Context in select/groupBy |
|------------------------------|--------------------------|---------------------------|
| Log severity                 | severity_text            | log (built-in)            |
| Rendered message text        | body                     | log (built-in)            |
| JSON field inside body       | body.error.code          | body                      |
| Trace correlation            | trace_id                 | log (built-in)            |
| Service name                 | service.name             | resource                  |
| Kubernetes namespace         | k8s.namespace.name       | resource                  |
| Application log attribute    | workflow_run_id          | attribute                 |
| Cross-field full-text search | search('timeout')        | n/a (filter function)     |
| Who changed a SigNoz object  | signoz.principal.email   | attribute, source "audit" |
| Which SigNoz object changed  | signoz.resource.kind     | resource, source "audit"  |
`
