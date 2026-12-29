---
name: signoz-explaining-alerts
description: >
  Describe what an existing SigNoz alert rule does in plain language: the signal
  it watches, its threshold and evaluation behavior, where it notifies, and how
  often it has fired. Make sure to use this skill whenever the user asks "what
  does this alert do", "explain alert X", "walk me through this rule", "how does
  my [Y] alert work", "is this alert configured correctly", "who would this
  alert page", "is this alert muted for maintenance", or asks for an
  interpretation of an existing rule. Use `signoz-investigating-alerts` to
  diagnose a specific firing incident.
metadata:
  argument-hint: <alert name or rule id>
---

# Explaining alerts

Explain a rule from its stored definition: its name can contradict its filter,
and an empty history is easily misread as a healthy service. This skill only
reads. Never send a test notification or change a rule or its routing, and run
the alert's query only if the user asks for current values.

If the `signoz_*` tools are unavailable, run `signoz-mcp-setup` first.

## 1. Find the rule

Use a rule ID directly, including one in an alert URL. For a name, call
`signoz_list_alert_rules` with `filter` set to one distinctive word of it: the
whole phrase can miss a rule that is worded differently. If nothing close comes
back, list without the filter to the end before saying that it does not exist.

If several rules fit, list them and ask which one the user means. When nobody
can answer, take the closest. Whenever you interpreted the request, say which
rule you explained, by name and ID.

## 2. Read the definition

1. Call `signoz_get_alert`.
2. Read `signoz://alert/instructions` before decoding, unless already read in
   this conversation. If the client cannot read it, use these stored codes and
   name any field you could not interpret:
   - `op`: 1 above, 2 below, 3 equal, 4 not equal, 5 above or equal, 6 below or
     equal, 7 outside bounds.
   - `matchType`: 1 any point in the window, 2 every point, 3 the average,
     4 the sum, 5 the last point.
   - A tier without `targetUnit` is in `compositeQuery.unit`.
   - A `having` drops each `stepInterval` bucket that fails it, before the rule
     evaluates the window.

## 3. Read the firing history

Call `signoz_get_alert_history` with `timeRange: "7d"`, `order: "desc"`,
`limit: 200`, and no `state` or `filter`. Do it for a disabled rule too: it can
have earlier fires. Page until the result's note says that all matching results
were returned. Otherwise say that the history is incomplete and count "at least
N".

- One rule fire is one `unixMilli` with `overallStateChanged: true` and
  `overallState: "firing"`, however many label-group rows share it. A single
  group starting to fire is a series fire: call it that and give its labels,
  because the rule may already have been firing. Report `nodata` separately.
- Summarize in one line: "Fired N times in the last 7d (last fire 2h ago)."
  Measure the age from the end of the window in the result's note.
- For a complete history without fires, write "No firing events were returned
  for the last 7d", never "has not fired". Retention, or a rule recreated under
  a new ID, can empty it; say so when the user relies on the answer. It does not
  show that the service is healthy, that the threshold is wrong, or that the
  rule is inactive now.

Report history, current `state`, configuration, and delivery as separate facts;
none proves another. Only a timestamped provider receipt for that event shows
delivery. If a provider accepted the message, report acceptance, with its source
and time. Without a receipt, delivery is unknown, even after a fire or a passed
channel test.

## 4. Work out the routing

Read `notificationSettings.usePolicy` and name each tier's destinations. For a
disabled rule, say what would apply if enabled. If the routing mode is unclear,
say what is missing.

| `usePolicy` | A breach notifies | Missing data notifies, only with `condition.alertOnAbsent: true` |
|---|---|---|
| `false` | Each tier's own `channels`, for anomaly rules too. A tier without channels is unrouted. Skip the policy lookup. | The channels of all tiers combined |
| `true` | The channels of every matching policy in `signoz_list_notification_policies`, including a catch-all `true`. Ignore tier channels even when no policy matches: there is no fallback. | The policies that match one rule-wide alert, which carries `nodata="true"`, the rule labels, and `alertname` `[No data] <rule name>`, but no `severity`, `threshold.name`, or group labels |

With policy routing:

- Match on the rule labels, on the firing tier's name as `threshold.name` and in
  lower case as `severity` (whatever `labels.severity` says), and on group
  labels that the user or a history row shows. A query filter alone does not
  establish a group label.
- Separate definite matches from conditional ones, and name the missing label,
  unexpanded template, or expression that leaves a match open. Say that nothing
  matches only when you can rule out every policy.
- If the lookup is denied or unavailable, the destinations are unknown.

One sample can cross two tiers, and a critical alert can then inhibit the
warning notification for the same group. Silences and planned maintenance can
also mute one while the rule keeps evaluating. When that matters to the
question, page `signoz_list_downtime_schedules`, with inactive windows for a
past or future time, and match each window's time, timezone, recurrence, rule
IDs, and label scope with the alert. An empty `alertIds` covers every rule in
the scope. A match does not prove that a notification was suppressed. For alerts
firing now, also check `signoz_list_alerts`.

`notificationSettings.groupBy` bundles alerts into one notification and is
separate from the query's `groupBy`. `renotify` sets the repeat interval and the
states that repeat.

## 5. Answer

Open with the answer to the question asked: what fires, for what scope, and
where it notifies for "what does it do"; the verdict and the top 1 to 3 changes
for an audit; the mechanism for "how does X work"; the exact value for one
setting. Then give the history line, and say so if the rule is disabled.

Explain the rest in prose, without raw JSON unless asked. Skip any part that
adds nothing.

- **What it watches.** The signal, measure, and scope in plain words. For a
  formula, say what each query and the one in `selectedQueryName` compute, such
  as "A × 100 / B, the error percentage". List every `IN` and `NOT IN` value so
  the user can check them. Say what each `groupBy` key does, such as "fires
  separately per service". A trace query without
  `isEntryPoint = true OR isRoot = true` measures every span: call its numbers
  span-level, not requests.
- **When it fires.** Each tier's name, target, unit, and match rule, checked
  "every `<frequency>` over the last `<evalWindow>`". A cumulative rule totals
  from its schedule's last reset. SigNoz has no Prometheus-style `for`:
  `at_least_once` fires on a single point, which in a builder query is one
  `stepInterval` bucket. A 60s count above 25 means more than 25 in one minute,
  not in the whole window; only `in_total` adds the buckets up. Mention
  `recoveryTarget`, or the risk of flapping without one when values sit near the
  target.
- **Anomaly rules.** Say that the target is in standard deviations from the
  learned pattern, not in the metric's unit, and that a target nearer 0 fires
  more often. Name the `seasonality` and the directions caught: `above` 3 catches
  only rises, `below` -3 only drops, and `outside_bounds` 3 both.
- **Where it notifies.** The result of Step 4.
- **Concerns.** Only those below that apply and matter:
  - A critical signal without `alertOnAbsent`: a crashed service stays silent.
  - `alertOnAbsent` without `nodata` in `renotify.alertStates`: it notifies once
    and then goes silent.
  - A label or annotation template that does not use an exact query `groupBy`
    key. `{{$labels.service_name}}` can render blank; `{{$service.name}}` and
    `{{index $labels "service.name"}}` work, as do `{{$value}}` and
    `{{$threshold}}`. Rule labels do not fill templates.
  - A `having` on an aggregation that the same logs or traces query does not
    select, such as `count() > 50` without `count()` in its `aggregations`.
    Another query's `count()` does not supply it, so do not say the guard works.
  - Every tier notifies the same channel.
  - A `groupBy` with many values, such as pod and partition, can cause a
    notification storm.
  - Text that contradicts the rule: "for over 5 minutes" with `at_least_once`,
    or a name that says checkout over a filter on payments.

A `labels.severity` that is missing or differs from the tier is not a gap: a
fired alert carries its tier's severity, and the label only shows in the rule
list.

## 6. Audit

Skip this step unless the user asked whether the rule is right or what to
change. Judge the threshold, `matchType`, window, tiers, and runbook text
against how critical and busy the signal is. Also check:

- `limit` and `order` on a grouped query: only the top N series are evaluated,
  and a `below` rule ordered descending can miss every breach. Recommend
  removing both unless top N is the intent.
- `IN` and `NOT IN` lists with values that look out of place or missing.
- Fire rate: more than 10 fires a day suggests a tight threshold. No returned
  fires when the user expected some suggests a loose threshold, a wrong query,
  or missing history. Present these as possibilities to check.

## 7. Follow up

Offer up to 3 next steps that the explanation points to, and none when the user
is only inspecting. If the user wants a fire diagnosed, load the
`signoz-investigating-alerts` skill and follow it.
