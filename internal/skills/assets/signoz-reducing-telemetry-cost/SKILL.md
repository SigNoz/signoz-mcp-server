---
name: signoz-reducing-telemetry-cost
description: >
  Investigate and reduce SigNoz telemetry ingestion cost and metric cardinality
  across metrics, logs, and traces. Find what drives SigNoz spend (via the Cost
  Meter), which metrics have runaway or unbounded label cardinality, and safe,
  dashboard-, alert-, and Infra-page-aware ways to cut volume. Make sure to use
  this skill whenever the user asks "why is my SigNoz bill so high", "what's
  driving my ingestion cost", "reduce telemetry volume", "which metrics cost the
  most", "cardinality health check", "is this key hitting its ingestion limit",
  "adjust our ingestion cap", or "what can I safely drop", or otherwise asks
  about telemetry spend, ingestion volume, or metric cardinality, even if they
  don't say "cost" or "optimize" explicitly. Do not use it for LLM or AI-agent
  token spend; that is a trace query in signoz-generating-queries.
metadata:
  argument-hint: <investigation focus, such as metrics cost or cardinality health>
---

# Reducing telemetry cost

A metric that no dashboard uses can still power a built-in SigNoz page, a log
filter can silence an alert, and record counts can point at the wrong signal.
Measure bytes and samples first, then check what depends on the data before you
call any cut safe.

If the `signoz_*` tools are unavailable, run `signoz-mcp-setup` first. If one
tool is missing, report that gap and continue with the rest.

To check the limits of a key whose public ID you know, or to change a limit,
read `references/ingestion-limits.md` and follow it instead of the steps below.
To find out which keys reach their limit, find the metrics with item 2 of step 1
and the ingestion-key field as in item 6. Then do item 7 with the coverage call
of item 3 for every signal, grouped by that field. Otherwise always start with
step 1. A full investigation then runs steps 2 to 4 for every signal that has
Cost Meter data, the most expensive first. A question about one signal runs only
that signal's step. Logs and traces also need step 5.

Before you name an env var, config key, flag, or snippet in any recommendation,
check it in the documentation of that library or of the OpenTelemetry Collector:
`signoz_search_docs` for SigNoz docs, web search for the rest. If you cannot
check it, say that it is unconfirmed, and do not present it as a step to apply.

## 1. Measure with the Cost Meter

1. Read "Total usage over complete hours" in
   `signoz://metrics-aggregation-guide`. If the client cannot read it, the
   arguments in item 3 are enough.
2. Call `signoz_list_metrics` with `source: "meter"` and `timeRange: "7d"`. Use
   the names and units it returns, because the set of meter metrics changes.
3. Get the 7-day total of span size, span count, log size, log count, and metric
   datapoint count. Each total takes two `signoz_query_metrics` calls with
   `source: "meter"`, `stepInterval: 3600`, `timeAggregation: "increase"`, and
   `spaceAggregation: "sum"`; the defaults return a rate over one hour.
   - **Coverage:** `timeRange: "7d"` and `requestType: "time_series"`. Compare
     the hours it returns with the window, and note each hour that is missing or
     marked `partial: true`.
   - **Total:** the same window with `start` and `end` on completed hours,
     `requestType: "scalar"`, and `reduceTo: "sum"`. Do not add the points by
     hand.

   One GB is 1e9 bytes. If a query fails or returns nothing, show the query and
   say that the total could not be computed. If a signal has no meter data, say
   so instead of estimating it from record counts.
4. **Rank the signals by price.** Before you rank them, ask the user for the
   current retention of traces, logs, and metrics, because the price per GB or
   sample rises with retention. Weight each volume with its rate in
   `references/retention-pricing.md`: the highest result is the primary cost
   driver. If the user does not know, or nobody can answer, use 15 days for
   traces and logs and 1 month for metrics, and say that the ranking assumes
   default retention. The rates only order the signals. Never show a dollar cost
   or saving, and never suggest changing retention.
5. Compute bytes per record for spans and logs (size ÷ count), which tells large
   records from many records.
6. **Break the primary signal down** by environment and by service. Call
   `signoz_get_field_keys` with `signal: "metrics"` and `source: "meter"`, and
   group only by keys it returns. Report the top 10 or so per group with their
   shares. If a non-production environment takes more than 40%, recommend an
   [ingestion limit](https://signoz.io/docs/ingestion/signoz-cloud/keys/) on its
   key before any change to the signal, but only when that environment has its
   own key: a limit on a shared key drops production data.
7. **Find ingestion keys at their limit.** SigNoz drops such a key's data for
   that signal until the limit resets; a daily limit resets at midnight UTC. If
   item 6 returned an ingestion-key field (for example
   `signoz.workspace.key.id`), group each signal's size and count queries by it
   and read every key's hourly values. Check each suspect, and every key whose
   public ID you already know, with `references/ingestion-limits.md`. Never list
   or read ingestion keys: those tools return the credentials.
   - Hourly values only suggest a daily limit: on two or more days, every
     service on the key stops in the same hour, data returns at the same hour,
     and the volume in between is the same each day to within one hour's volume
     (a raised limit shows as a step to a new level). A configured limit near
     that volume supports it. Report suspected throttling until exporter
     rejections or other drop evidence from those hours confirm it. A key that
     stops on schedule while its daily volume varies is not at a limit.
   - For each confirmed or suspected key, report the signal, the volume it reaches
     each day, and the hours without data. If the limit does bind, a cut on that
     key first refills the lost hours, so report it as hours of data regained,
     never as a cost cut. Do not estimate the dropped volume from the accepted
     data.
   - Shares measured over cut-off hours are skewed: use the hours before the
     cut-off, or say so.

These rules hold for every share and size you report, in any step:

- Make the coverage call from item 3 before you report any total, also when the
  user asks for one number, and say which hours have no data. A scalar total
  looks complete even when the last hours are missing.
- Take a share from one grouped result: the group ÷ the sum of all its groups,
  including the one with an empty label. Take the absolute total from the
  ungrouped query, and mention any difference between the two. If a result holds
  exactly `limit` groups, raise `limit` and rerun first.
- Before you apply a share from a shorter window to the week, report that
  window's meter total next to the week's daily average. If it was the highest
  or lowest day, measure a second day and report both shares.
- An item cannot have a larger share than the environment, service, or key that
  contains it, on the same window and basis. If it does, find the cause before
  you report a size.
- To size something the Cost Meter does not separate, estimate bytes or samples
  from the records, take the item's share of that estimate's total, and apply it
  to the meter total for the same window. State the ratio of the estimate's
  total to the meter total. Never use a record count as a size.

## 2. Metrics

1. Rank metrics with `signoz_get_top_metrics` and work on about the top 20; the
   others are negligible one by one.
2. Pass their names to `signoz_check_metric_usage`. A metric is a drop candidate
   only when `error`, `dashboards`, and `alerts` are all empty. With an `error`,
   its usage is unknown: **Needs one check first**.
3. Check every candidate against `references/infra-do-not-drop.md`, which
   overrides an empty usage result. The Hosts and Kubernetes pages read
   `system.*`, `k8s.*`, and `container.*` metrics through built-in queries that
   the usage check cannot see. Report a match as **Infra-page dependency** and
   ask the user to confirm that they do not use that page before dropping it.
   Leave out internal `signoz_*` and `signoz.*` metrics, which power the APM pages.
4. Run `signoz_check_metric_cardinality` on the metrics that will stay, not on
   one the user agreed to drop. Classify each label with
   `references/otel-attribute-cardinality.md`.
   - Flag UNBOUNDED and IDENTIFIER labels whatever their count is today, because
     it keeps growing.
   - For a bounded label with about 100 values or more, check whether dashboards
     or alerts filter on it before you recommend merging it away.
   - On a metric that `infra-do-not-drop.md` protects, keep the entity UID and
     name labels and `k8s.pod.start_time` (the Pod Age column), whatever the
     generic fix says.
5. To cut cardinality, merge series with `aggregate_labels` in the
   `metricstransform` processor. Removing a label with `delete_key` keeps the
   sample count, which is what SigNoz bills. For a histogram, fewer bucket
   boundaries cut samples with little effect on P99. Docs:
   [drop metrics](https://signoz.io/docs/userguide/drop-metrics/),
   [drop metric labels](https://signoz.io/docs/metrics-management/dropping-metric-labels/).
6. For a high-volume metric that must stay, find out how it is produced and its
   current interval. A longer interval cuts samples, but it has to keep the
   resolution that its dashboards and alerts need. Change it at the source: the
   receiver's `collection_interval`, the Prometheus scrape interval, or
   `OTEL_METRIC_EXPORT_INTERVAL` in an SDK that supports it. Never recommend
   switching a metric between delta and cumulative temporality, which can break
   its SigNoz queries.

## 3. Logs

Every fix in steps 3 and 4 is a candidate until step 5 is done, including a
log-level change at the source. Run the log and span scans below with
`timeRange: "24h"`: the tools default to one hour, and a 7-day scan can time out
on a large tenant.

1. **Choose service or namespace.** Group the log-size meter query by
   `service.name`. If groups with a non-empty `service.name` hold 10% or more of
   the volume, work by service. Below 10%, a forwarder such as Fluent Bit sent
   the logs without `service.name`: work by namespace.
2. **Get the severity mix** with `signoz_aggregate_logs` and `count()`.
   - By service: group by `service.name, severity_text`.
   - By namespace: rank the top 10 by `k8s.namespace.name` and the environment
     key this workspace has (often `deployment.environment`). The Cost Meter has
     no namespace dimension, so counts only rank here. Then group by
     `k8s.namespace.name, severity_text`, and read `body`, `severity_text`, and
     `scope_name` in a few records per namespace from `signoz_search_logs`.

   Ignore case. High-signal is ERROR, FATAL, CRITICAL, WARN, and WARNING.
   Reducible is INFO, INFORMATION, DEBUG, TRACE, and VERBOSE.
3. **Choose the fix.** Prefer the first row that applies:

   | Most of the volume is | Candidate fix |
   |---|---|
   | reducible, from the team's own code | raise the service's log level to WARN at the source |
   | reducible, from a third-party library | Collector filter on `instrumentation_scope.name`, with the value from a sampled record's `scope_name` |
   | reducible, and the source cannot change | Collector filter on `severity_text` for the reducible values only |
   | records with an empty `severity_text` | first add a JSON or regex parser to the Collector log pipeline; no severity filter works before that |
   | `k8s.event.*` | often low value: drop if no alert uses them |
   | more than 50% high-signal | keep the logs, and report a possible real problem |

4. Do not drop a whole service or namespace, or filter a severity range that
   reaches WARN or above, when high-signal records are more than 1% of it or
   more than a trivial count. Limit the filter to the reducible severities or,
   where severity is missing, to one log category or component, and report the
   errors as a real signal.
5. When a service sends logs over OTLP and its container or host output is also
   collected, read `references/duplicate-log-copies.md` before you recommend
   stopping either copy.

Docs: [drop logs](https://signoz.io/docs/logs-management/guides/drop-logs/).

## 4. Traces

1. **Never recommend or configure trace sampling**: head, tail, probabilistic, or
   any other kind, wherever the processor sits, and even when the user asks for
   it and accepts the tradeoff. Explain that the built-in APM pages then cover
   only the retained traces, so request counts and rates undercount real
   traffic, although latency trends and error spikes may stay useful. Offer the
   noise removal below instead.
2. Find noise across all services: `signoz_aggregate_traces` with `count()`,
   `groupBy: "name"`, `limit: 20`, and no service filter.
3. Group the span-size meter query by `service.name`. For the top 3 services,
   run `signoz_aggregate_traces` with `count()`, `service`, and
   `groupBy: "name"`. Span counts show where to look; they are not bytes.
4. For every service you would reduce, get the share of error spans: `count()`
   grouped by `service.name`, then again with `error: true`. Removing healthy
   spans raises this share, so look for error-rate alerts in step 5. It is a
   share of spans, not the request error rate.
5. Health checks (`/health`, `/ready`, `grpc.health.v1.Health/Check`) and sidecar
   spans (`envoy.*`, `istio.*`, `linkerd.*`) are candidates. SQL, cache, and
   unfamiliar gRPC operations are not noise until you know which library or
   service emits them. Search for it, and say so if you cannot identify it.
6. Stop confirmed noise at the source with the documented exclusion setting of
   the SDK or instrumentation library. Identify the language and library first,
   because each has its own setting. If there is none, use a Collector filter on
   the operation name. Before you give a configuration, say that the removed
   operation disappears from the APM pages. Docs:
   [drop spans](https://signoz.io/docs/traces-management/guides/drop-spans/).
7. Only when bytes per span are unusually high, sample the spans of that service
   with `signoz_search_traces` and list the attributes or events that fill them,
   with their approximate size. Ask the user whether each one is needed, because
   large values such as query text, full URLs, stack traces, and user or request
   IDs have diagnostic value. Remove an unneeded attribute with the
   `attributes` processor (`action: delete`), and an unneeded event with the
   filter processor's `traces.spanevent` context; the `transform` processor
   cannot drop a single event.

## 5. Check what depends on the logs or spans

No tool reports usage for logs or traces, so check by hand before you call a
reduction safe.

1. **Alerts.** Page `signoz_list_alert_rules` to the end. Take the rules of type
   `LOGS_BASED_ALERT` for logs, or `TRACES_BASED_ALERT` and
   `AI_TRACES_BASED_ALERT` for traces. Add rules of any other type whose name or
   labels mention the service, because SigNoz runs the stored query whatever the
   type says. Open each with `signoz_get_alert`, and read the filter and
   `groupBy` of every query in `condition.compositeQuery.queries`, not only the
   one that resembles the data you cut. Dropping healthy spans shrinks the
   denominator of an error-rate formula, and dropping DEBUG logs can trip an
   alert that counts all records to see that instances are alive.
2. **Dashboards and saved views.** Page `signoz_list_dashboards` with `offset`
   until you have seen all `total` dashboards, and `signoz_list_views` with the
   signal as `source` to the end. Open every one with `signoz_get_dashboard` or
   `signoz_get_view`, and read its queries, including PromQL and ClickHouse SQL.
   Do not narrow the list by name or tags: "Operations Overview" can hold a
   panel on the service you are cutting.
3. If you could not page or open all of them, the status is **Needs one check
   first**, not safe.

## 6. Report

Open with one short paragraph: the primary cost driver, its volume, and the
service, environment, or metric that generates it. If several dominate, give
each share and the combined one. Name each key with confirmed or suspected
throttling by its public ID, with the evidence and the hours without data.

Then give one prioritized list that covers every signal. Each item has a status:

- **Safe to implement**
- **Needs one check first**: say which check.
- **Will break dashboards**: name the dashboard or saved view.
- **Will break alert coverage**: name the alert.
- **Infra-page dependency**: it breaks the Hosts or Kubernetes page.

Include the share of volume for each metric drop. After the list, add only
evidence that you have not stated yet. Keep it conversational, without headers,
tables, or a report per signal, and do not offer to inspect a signal you already
covered. Never call a dashboard or an alert unused, noisy, or redundant; report
counts.
