---
name: signoz-creating-alerts
description: >
  Create a new SigNoz alert rule from a natural-language intent: threshold,
  anomaly, log-volume, error-rate, latency, or absent-data alerts across
  metrics, logs, traces, and exceptions. Make sure to use this skill whenever
  the user says "alert me when…", "notify me if…", "set up monitoring for…",
  "page me on…", "create an alert for…", or asks for a new alert/notification
  rule, even if they don't say the word "alert" explicitly. Also use it when
  someone asks to be notified about error rates, latency spikes, log volume,
  CPU/memory pressure, or anomalous behavior on a service or host.
metadata:
  argument-hint: <natural-language alert intent>
---

# Creating an alert

SigNoz saves a rule whose query returns no data, counts the wrong spans, or
skips most of its groups, and reports no error. Such a rule stays silent during
the incident it was meant for. The steps below catch this before the write.

If the `signoz_*` tools are unavailable, run `signoz-mcp-setup` first. Do not
use raw HTTP or invent a config instead.

## 1. Settle the inputs

A rule needs all of these. Never call `signoz_create_alert` with a guessed one:

- **Scope**: a resource-attribute filter such as `service.name = 'checkout'`.
  When the user says "any service", group by `service.name` instead.
- **Condition and threshold**: when the user gives no number, derive a sensible
  default and say in the preview that you chose it.
- **Routing**: notification channels that exist, or an explicit request to route
  by an org notification policy whose match you confirm in step 6.

Look up what is missing with `signoz_get_field_keys`, `signoz_get_field_values`,
`signoz_list_metrics`, and `signoz_list_notification_channels`. If an input is
still open, stop before any write and ask: name what is missing, list the real
values you found, and let the user type one that you did not find. When nobody
can answer, take the input from upstream context. If it is not there, report
what is missing and create nothing.

**Alerts only on missing data.** SigNoz has no such rule: every rule needs at
least one tier in `condition.thresholds`, and `alertOnAbsent` only adds to it.
Say so, look up the metric and channel so that the offer is concrete, offer a
rule that combines a threshold with `alertOnAbsent`, and end your turn. Do not
pick a threshold or create the combined rule until the user approves.

## 2. Check for a duplicate

Do this before probing data. Call `signoz_list_alert_rules` with a `filter` on
the service, host, or namespace name, and page to the end. The filter does not
read queries, so a search for "checkoutservice" misses a rule titled
"checkout-svc". If no match is a duplicate, list again without the filter and
page to the end.

A duplicate has the same signal, the same scope, and a similar threshold. If you
find one, show it, ask whether to create another rule anyway, change that one
with `signoz_update_alert`, or cancel, and end your turn.

## 3. Probe the exact combination

A metric and a service can both exist while that service never sends that metric.
Run the rule's own filter once with `timeRange: "1h"`:

- Metrics: `signoz_query_metrics` with the exact `metricName`. It fills in
  aggregations that a saved rule does not get, so copy the `timeAggregation` and
  `spaceAggregation` it reports into the rule. The exception is a ratio or a
  utilization: the default `sum` adds up pods or hosts, so 45% on each of two
  pods reads as 90%. Probe and save it with `avg` or `max`, also when you group
  it, because one pod or host can send several series.
- Logs: `signoz_aggregate_logs`. Traces: `signoz_aggregate_traces`. Use
  `aggregations: "count()"` for both.
- PromQL or ClickHouse SQL: probe the metric, logs, or spans it reads in the same
  way.

If nothing comes back, widen the window once to `24h`. If it is still empty, ask
the user before you build anything, and end your turn. Say which combination
returned nothing and offer a way forward: for a metric,
`signoz_get_field_values` with `signal: "metrics"`, `name: "service.name"`, and
`metricName` lists the services that do send it.

**Crash-log alerts are the one case that continues on empty.** A log alert on a
crash, panic, OOMKilled, or FATAL line matches nothing in a healthy system. Build
and dry-run it, then show the zero matches in the preview and ask the user to
confirm before you save. Do not extend this to an alert that needs a steady flow
of data.

## 4. Build the rule

Read `signoz://alert/instructions` and `signoz://alert/examples` before you
compose the payload, unless you already read them for this alert. Read these too
when they apply:

- PromQL: `signoz://promql/instructions`. If the user did not supply the
  expression, load the `signoz-generating-queries` skill, follow it to write and
  test one, and come back.
- LLM calls or AI agents: `signoz://ai/query-builder-guide`, before you choose
  `alertType`. The rule is an `AI_TRACES_BASED_ALERT` with a `builder_ai_query`.
  Tell the user that the SigNoz alert UI has no editor for this type yet.
- ClickHouse SQL, which exception alerts also use (their table is in the traces
  schema): `signoz://dashboard/clickhouse-schema-for-logs`,
  `signoz://dashboard/clickhouse-schema-for-traces`, or
  `signoz://dashboard/clickhouse-schema-for-metrics`. Take only table and column
  names from them; the rest is about dashboard panels.

If the client cannot read these guides, find a rule with the same `alertType`,
`ruleType`, and query type in `signoz_list_alert_rules`, copy its shape from
`signoz_get_alert`, and drop `id`, `state`, `createdAt`, `updatedAt`,
`createdBy`, `updatedBy`, and `webUrl`. A fetched rule can hold numeric codes,
so write the words yourself: `op` is `above`, `below`, `equal`, `not_equal`,
`above_or_equal`, `below_or_equal`, or `outside_bounds`; `matchType` is
`at_least_once`, `all_the_times`, `on_average`, `in_total`, or `last`. An
anomaly tier compares a signed score: `above` 3 for spikes, `below` -3 for
drops, `outside_bounds` 3 for both.

Check these yourself, because most of them save without an error:

- **Requests are entry spans.** For a service's request count, rate, error rate,
  or latency, add `AND (isEntryPoint = true OR isRoot = true)` to every trace
  query in the rule. The guide's p99 example leaves it out. That scope also
  holds root spans that are not incoming calls. For incoming or HTTP requests,
  narrow it as "Incoming server requests" in
  `signoz://traces/query-builder-guide` shows, with the same filter on both
  sides of a ratio. If nothing separates HTTP from gRPC on this service, say so
  and stop: do not save an HTTP rule that counts gRPC. When the user wants every
  span, omit the filter and call the rule span-level in the preview.
  `signoz_calls_total` and `signoz_latency` count every span too: say so when a
  rule uses them.
- **No `limit` or `order`** on any query or formula. They cut a grouped rule to
  its top N series over the whole window, so a group that spikes briefly is never
  evaluated and a `below` rule can miss every breach. Set them, as v5 `order` and
  never `orderBy`, only when the user asks to alert on the top N.
- **Grouping**: each `groupBy[].name` is an exact discovered key, never empty.
  Omit `groupBy` when nothing is grouped.
- **Ratio metrics**: for a percent target on a 0 to 1 metric, set
  `compositeQuery.unit: "percentunit"` and `targetUnit: "percent"`.
- **Log severity** is case-sensitive in a filter. Check the stored values with
  `signoz_get_field_values` before you write `severity_text IN ('ERROR', 'FATAL')`.
- **Low-traffic guard**: give the percentile query two `aggregations`, the
  percentile first because the rule evaluates the first one, then `count()`. Put
  `count() > N` in its `having.expression` and set `stepInterval` to the user's
  bucket (60 for "per minute"). A formula cannot compare, so `A * (B > 50)` does
  not work.

Follow the user's words for the window and the match: "at any point" is
`matchType: "at_least_once"`, "for 5 minutes straight" is `"all_the_times"`, and
"more than 50 in 5 minutes" is `"in_total"`: the others compare single
`stepInterval` buckets or their average, never the sum of the window. A metric
counter also needs `timeAggregation: "increase"` there, because `rate` adds up
per-second values. Otherwise use `"on_average"` for CPU, memory, and latency,
`"at_least_once"` for error counts and error rates, a 5m window, and a 1m
frequency. For an SLO burn rate, read `references/burn-rate-rule.md` and use its
query. Do not copy extras from the examples that the user did not ask for: leave
`renotify` off and add no filter of your own. In the annotations, `summary` is
one line with the scope and `{{$value}}`; `description` adds `{{$threshold}}`,
the group values, and where to look.

**Severity.** Name each threshold tier by its severity:

1. Use the severity the user names for that tier. "Warn me" and "a warning" name
   `warning`.
2. Otherwise take the first matching row below, or `warning`. An urgency cue
   changes it: "page me", "wake me up", or "urgent" makes it `critical`; "just
   FYI", "no paging", or "low priority" turns `critical` into `warning` and
   `warning` into `info`.
3. A cue tied to one threshold ("page me at 90%") applies to that tier only. Ask
   when the cues for one tier conflict.

| Intent | Default |
|---|---|
| One crash event: OOMKilled, CrashLoopBackOff, panic, FATAL line | critical |
| Service down, or no data from a production service | critical |
| SLO burn rate | 14.4x or more: critical; 6x to under 14.4x: warning; under 6x: info |
| Error rate with a threshold above 1% | critical |
| Error-log or exception count, latency, CPU, memory, disk, traffic anomaly | warning |

The examples set `labels.severity`. Leave it out unless the user asks for the
alert list to show a severity; then use the value they name.

## 5. Dry-run the stored queries

Always do this before `signoz_create_alert`. Pass the rule's
`condition.compositeQuery.queries`, unchanged, to `signoz_execute_builder_query`
with `requestType: "time_series"`, and fix any error. Take `start` and `end`
from the Unix-ms window that step 3's result reports; for a burn-rate rule, from
a probe over its long window. The step 3 tools are no substitute, because each
builds its own query. This tool adds a display `limit` and `order` to its run;
keep them out of the rule.

If the run returns no points, the saved rule would never evaluate its threshold.
Unless this is a crash-log alert, tell the user, ask how to go on as in step 3,
and end your turn.

Then count the returned points that breach the threshold and report "N of M
returned points breached in the last 1h", or name the window you used. Never call
them fires: a fire also depends on the evaluation window and `matchType`.

- More than about 30 breaches is a likely alert storm: recommend a stricter
  threshold or a `recoveryTarget`.
- Zero breaches is normal. Do not suggest loosening the threshold unless the user expects
  the alert to fire right now.
- For a few, report the count and let the user judge.
- When the grouping can return more groups than the run's `limit`, say that the
  count covers only the returned groups.
- For an anomaly rule, keep the anomaly function and, for the dry-run only, add
  the argument `{"name": "seasonality", "value": "<the rule's seasonality>"}`.
  Count the points in `anomalyScores` whose score is a finite number that passes
  the target, and say how many had none (`NaN` or `Inf`: the baseline is flat or
  missing). If no score is finite, say that this checks the data and not the
  scoring.
- For a crash-log alert from step 3, skip the count.

## 6. Settle the routing

**Channels.** Page `signoz_list_notification_channels` to the end. Put the exact
`displayName` in every tier's `channels`. If none fits, show the choices, ask, and
end your turn.

**Org notification policy**, only when the user asks for one. Call
`signoz_list_notification_policies` and check every tier, the rule labels, and
the group labels you know against every expression, including `true`: the alert
goes to every policy that matches. A fired alert carries its tier's name as
`threshold.name` and, in lower case, as `severity`, whatever `labels.severity`
says. A query filter alone puts no label on the alert. With `alertOnAbsent:
true`, check the no-data alert as well. It carries the rule labels and
`nodata="true"`, its `alertname` is `[No data] <rule name>`, and it has no
`severity`, `threshold.name`, or group labels. Once every route is confirmed,
set `notificationSettings.usePolicy: true`, leave out tier `channels`, keep the
labels and tiers that match, and name every destination in the preview.

If the policies cannot be read, say that overlap is unchecked and ask for the
match criteria. If a required route is unverified, or the user wants one
destination and another policy also matches, explain why and end your turn before
any write. Never invent a label, change a policy, or switch to a direct channel
on your own.

**Creating or changing a channel.** Read `signoz://notification-channel/examples`
before you compose `config`, then use `signoz_create_notification_channel` or
`signoz_update_notification_channel`.

- Webhook URLs and integration keys are secrets. Pass the value straight to the
  tool and never repeat it in a reply, a preview, a question, or any field the
  host may store: name the channel by `displayName`. After a failed call, ask the
  user to paste it again.
- After an authentication error with `mutationCommitted: true`, the channel is
  saved. Keep its ID, check it once access works, and repeat neither the write
  nor the test. Report a failed test separately from the write. A test that was
  sent does not prove that the provider delivered it.
- On `PERMISSION_DENIED`, say which access is missing and stop. The user can pick
  a channel that already exists. Never reach for another credential.
- When the user only asks how to set up a channel, point to the Notification
  Channels page in the SigNoz UI and do not ask for the secret.

## 7. Preview

Show one paragraph in plain language, without JSON: what fires and for which
scope, each tier's threshold, its severity and why (the table row or the user's
cue), the evaluation window and frequency, the route, any default you chose, and
the breach count. For a crash-log alert with zero matches, ask the user to
confirm and end your turn.

## 8. Create and report

Call `signoz_create_alert`. If SigNoz reports a duplicate name, do not add a
suffix or update the other rule: offer a new name or a change to the existing one.

Report the alert's ID and name, the `webUrl` if a tool returned one, what it
watches, its thresholds and severities, its route, and the breach count.
