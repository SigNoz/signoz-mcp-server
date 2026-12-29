---
name: signoz-investigating-alerts
description: >
  Diagnose why a SigNoz alert fired by correlating the alert's own signal with
  neighbor signals (error rate, latency, throughput, CPU/memory), traces, and
  logs around the fire window, and rank likely causes. Make sure to use this
  skill whenever the user asks "why did this alert fire", "what caused alert X",
  "investigate this alert", "why did this fire without paging", "RCA for the
  alert that paged me", "what's wrong with [service]" in the context of a recent
  fire, or otherwise asks for a root-cause analysis of a firing or recently
  fired alert. Read-only; does not modify any alert or notification.
metadata:
  argument-hint: <alert name or rule id> [time window]
---

# Investigating alerts

Find out why an alert fired, in three tiers with a gate after each of the first
two. The gates keep a quiet alert from pulling hundreds of traces and logs, and
keep one coincident signal from being reported as the cause.

This skill only reads. If the user also asks to change the alert, recommend the
change and do not make it.

If the `signoz_*` tools are unavailable, run `signoz-mcp-setup` first.

## 1. Find the alert and the fire

1. **Resolve the rule.** For a name, call `signoz_list_alert_rules` with `filter`
   set to one distinctive word of it. List without the filter if nothing close
   comes back. When several rules fit, take the one whose recent fires match the
   request. State the rule (name and ID) and the fire time you assumed, and
   continue.
2. **Read the definition.** Call `signoz_get_alert`, then read
   `signoz://alert/instructions` before interpreting thresholds, units,
   evaluation, or `limit`, unless you already read it in this conversation. If
   the client cannot read it, stored `op` "1" is above and "2" is below; name
   any other field you could not interpret.
3. **Read the history.** Call `signoz_get_alert_history` with `timeRange: "7d"`,
   `order: "desc"`, `limit: 200`, and no `state`, because you need the starts and
   the ends. Page until the result's note says that all matching results were
   returned. Use a longer range when the user names an older fire, or when the
   rule's `state` is firing and no start came back.
4. **Stop if the complete history has no firing transition.** Open the reply with
   "The history returned no fire for '<alert>' in <window>", also when the user
   asked a yes-or-no question. Nowhere in the reply write that the alert "did not
   fire" or that no notification was sent: retention, or a rule recreated under a
   new ID, can empty the history, and no tool shows delivery. Report the history,
   the current `state`, `disabled`, and delivery as separate facts. Offer to
   explain the rule with `signoz-explaining-alerts`.

   If the user asked about a specific period, first replay the stored query over
   it (Step 2, item 1) and say how close the values came to the threshold. Keep
   the rule's step, because a count guard or a threshold gives another result at
   another step:
   - Rolling rule: copy its `stepInterval`, and do not widen it to cover the
     period. If `meta.stepIntervals` shows a larger step than a replay over one
     `evalWindow` does, use shorter parts.
   - Cumulative rule: start each replay at a scheduled reset, in the rule's
     timezone, and end it at the next reset or at the end of the period,
     whichever comes first. Judge only the evaluations inside the period.

   If the history is incomplete, say so and give counts as "at least N".
5. **Build the incident.** Take the rows with `overallStateChanged: true`, one
   per `unixMilli`, in ascending order. A row with `overallState: "firing"`
   opens an incident and the next `"inactive"` closes it. One that is still open
   ends at the end of the window in the history note. Investigate the most recent
   incident unless the user named another.
6. **Find the series that fired.** Split the rows by `fingerprint` and use only
   those with `stateChanged: true` to date each group. Their `labels` name the
   service, host, or other group that fired: scope every later query to them.
7. **Name the pattern**, from the rule's incidents or from one named
   fingerprint, never across fingerprints: `one-off`, `sustained` (still firing
   after an evaluation cycle), `flapping` (3 or more fires within 1h), or
   `recurring` (regular intervals).
8. **For a missed page**, load the `signoz-explaining-alerts` skill and follow
   its routing step for this rule, and compare `signoz_list_downtime_schedules`
   with the labels and time of the fire. A matching window does not prove that
   it muted the alert. If delivery is all the user asked about, report this with
   the missing evidence and stop here.

## 2. Tier 1: was the fire real?

1. Replay the stored query from 30 minutes before the fire start to 30 minutes
   after it with `signoz_execute_builder_query`. Send
   `{start, end, requestType: "time_series", compositeQuery: {queries: <the rule's condition.compositeQuery.queries, unchanged>}}`.
   `start` and `end` are Unix ms: the firing row's `unixMilli` minus and plus
   1,800,000, but no later than the end of the window in the history note.
   - To see one fired series, add its labels to the filter and leave the limit
     alone.
   - If a grouped query or a formula input carries `limit`, read
     `references/capped-rules.md`: the rule evaluated only the top N groups.
2. Work out:
   - **Extreme value** during the fire: the peak for an `above` rule, the trough
     for a `below` rule.
   - **Breach**: `(peak - threshold) / threshold * 100`, inverted for `below`,
     with the target converted to the unit of the series. When the target is 0
     or the series is an anomaly score, give the absolute distance instead.
   - **Duration**: the rule's incident or the selected series' interval. Say
     which.
   - **Level before the fire**: the mean of the 30 minutes before it.
3. **Gate.** If the breach is under 10% and the fire was shorter than one
   evaluation window, the fire is marginal. So is a flapping rule whose fires
   are each marginal. Skip to Step 5 with one hypothesis: the threshold or
   `matchType` is too sensitive. The gate does not apply when you could not
   compute a percentage.

## 3. Tier 2: did anything else move?

For an `anomaly_rule`, skip to Step 4: its score already compares the signal
with a learned baseline.

1. Read `references/neighbor-signals.md` for the signals that fit the alert's
   scope, and `references/baseline-comparison.md` for the delta formula and for
   baselines you cannot use.
2. Query each signal over the fire, padded by 5 minutes on both sides, and over
   the same window 24 hours (86,400,000 ms) earlier. Use
   `signoz_aggregate_traces`, `signoz_aggregate_logs`, or `signoz_query_metrics`
   with `requestType: "time_series"`, and `signoz_get_service_map` for callers
   and dependencies. All take `start` and `end` in Unix ms.
3. Compute the percent change of each signal and rank by its absolute size.
4. **Gate.** If you measured the neighbors and none moved by 25% or more, call it
   an isolated fire. Skip to Step 5 with hypotheses about the alert's own query:
   a changed data source, changed instrumentation, or a silent failure that only
   this signal shows. A signal you could not read is not flat: if you could read
   none, say so and continue to Step 4.

## 4. Tier 3: what failed?

Look at the fire window only.

1. **Traces**, for a service with trace data: `signoz_search_traces` with the
   scope filter and `has_error = true`. Group the rows by `name` and
   `status_message`, and keep the top 3 with one trace ID each. When the name
   does not identify the failing call, open the span with
   `signoz_get_trace_details`.
2. **Logs**: `signoz_search_logs` with the scope filter and `severity` for one
   level. For several levels, get the stored values of `severity_text` from
   `signoz_get_field_values` and filter with `severity_text IN (...)`, which is
   case-sensitive. Group the rows by message pattern or `exception.type`, and
   keep the top 3 with their counts.
3. Each search returns 20 rows by default. Report counts as "14 of 20 sampled",
   never as totals for the window.
4. If traces and logs point to the same service, dependency, or code path, that
   is the leading hypothesis.

## 5. Report

Every claim cites the query that produced it, and every trace ID, rule ID, and
name comes from a tool result. A query that failed or timed out rules nothing
out. "None" and "all" need a complete result.

Write a short triage card in this order:

1. **TL;DR**, one or two sentences: leading hypothesis, confidence, blast radius,
   and the most useful next action. For example: "checkout error rate hit 12.4%
   (threshold 5%) for 8m at 14:32 UTC, most likely because payments-api is timing
   out (high confidence). Open trace `7af3a09b…` to see the failing call."
2. **What fired**: alert name and ID, window in UTC and relative time, extreme
   value against the threshold, duration, and pattern. Result notes print each
   window in both UTC and Unix ms: work out the times from them.
3. **Investigation trail**: earlier fires in the history and any change you have
   evidence of, then one line per check. Start each with the word "Confirmed",
   "Ruled out", or "Not checked" (with the error). Do not use an emoji or symbol,
   which a host can strip. For example:
   - History: third fire in 7d; the earlier two lasted under 5m.
   - Confirmed, Tier 1: peak error rate 12.4% against 5%.
   - Ruled out, CPU and memory pressure: flat through the fire.
   - Not checked, error logs: the query timed out.
4. **Likely causes**, at most 3, ranked. Give each one:
   - A specific hypothesis: "checkout is timing out on calls to payments-api",
     not "the service is unhealthy".
   - Evidence: the numbers, the change against the baseline, the trace or log
     pattern, and the query with its filter and window so the user can run it
     again.
   - Confidence. **High** needs two or more of: it moved before the alert, a
     dependency edge, a shared service or entity, matching metric, log, or trace
     evidence, a recent deploy or config change. **Medium** is evidence from one
     tier plus one of those. **Low** is one signal that moved alone: call it a
     co-occurring signal, not a cause.
5. **Ruled out**: what the evidence eliminated, with a one-line reason each. Skip
   it if there is nothing.
6. **Next steps**: concrete actions, such as the trace to open, the exact filter
   and window to query, the team to page, or, for a marginal fire, the new value
   for `target`, `matchType`, or `recoveryTarget`. If the host has a follow-up
   format, also offer up to 3 of them there.

If only Tier 1 ran, keep the hypotheses at low confidence and say what was not
checked. If nothing reaches medium confidence, open with "No clear root cause
found" and list what you checked and ruled out. A wrong cause costs more
incident time than none.

Go no further than the alert's own service and its direct callers and
dependencies. SigNoz has no deployments tool: mention a deploy only when the user
or a signal shows one, such as a changed `service.version`, and call it a cause
only with evidence from the signals.
