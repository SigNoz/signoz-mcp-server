---
name: signoz-setting-up-observability
description: >
  Run the end-to-end observability setup for a service whose telemetry already
  flows into SigNoz: capture the SLI/SLO, explore the data (RED/USE), then build
  focused dashboards, saved Explorer views, and burn-rate and absent-data alerts,
  with a tuning loop. Make sure to use this skill whenever the user says "set up
  observability after ingestion", "now that data is flowing, give me dashboards
  and alerts", "onboard this service to SigNoz end-to-end", "I want the full
  monitoring setup for X", or asks to go from raw telemetry to a complete
  dashboard + alerts + views package, even if they don't say "observability"
  explicitly. Also use it for SLO, burn-rate, or error-budget alerts, even with
  no dashboard. For any other single artifact (just a dashboard, one threshold
  alert, a saved view, or a one-off query) use signoz-creating-dashboards,
  signoz-creating-alerts, signoz-managing-views, or signoz-generating-queries
  directly.
metadata:
  argument-hint: <service name + what to set up (dashboard / alerts / views)>
---

# Setting up observability after ingestion

Take a service from raw telemetry to dashboards, views, and alerts that follow
its SLO. The sibling skills named below build each artifact. This skill owns the
order and the decisions that none of them can make alone: scope, SLO, thresholds,
and what to skip.

If the `signoz_*` tools are unavailable, run `signoz-mcp-setup` first. Do not use
raw HTTP or invent payloads instead.

If no telemetry reaches SigNoz yet, because the user says so or step 2 finds no
traces, metrics, or logs, load the `signoz-searching-docs` skill and follow it
to help the user send some first.

An unattended run takes the step 1 answers and the step 5 sign-off from upstream
context instead of blocking, and lists its assumptions in the hand-off.

## 1. Triage

Get these answers before any tool call. Use what the request already says, ask
for the rest in one message, and offer "explore the data first" as an option.

1. What does the service do, and which databases, queues, or external APIs does
   it call?
2. Which deliverables: dashboards, alerts, views? Skip the step for any that the
   user does not want.
3. Should you add infra panels (CPU, memory, restarts)? Skip them when a platform
   team already owns the host dashboard.
4. What does success look like for the service's users? One line is enough, and
   it becomes the SLI.
5. Who owns the service, which tier and environment is it, and is there a
   runbook? These become alert labels and annotations. Never invent a runbook
   URL.

## 2. Inventory what exists

Sweep once, only far enough to decide whether to extend or create:

- `signoz_list_services` confirms that the service reports and gives the exact
  name that every later filter uses. It lists only services with entry or root
  spans: when the service is missing, look for other spans with
  `signoz_aggregate_traces`, and for metrics and logs as the tool's description
  says.
- `signoz_list_dashboards`, `signoz_list_alert_rules`, `signoz_list_views`, and
  `signoz_list_notification_channels` show what is there. Page each to a match or
  to the end. For dashboards, page with `offset` until you have seen all `total`.
- `signoz_get_alert` on each alert that covers the service gives its threshold,
  its channels, and `notificationSettings.usePolicy`. The alert list shows none of
  them, so do not say who an alert pages without it.

If a dashboard, view, or alert already covers the service, do not build a second
one beside it. Keep its ID and plan to extend it. After the sign-off in step 5,
and not before, load the `signoz-modifying-dashboards` or
`signoz-managing-views` skill and follow it, or call `signoz_update_alert`, in
place of the create in steps 6 to 8.

## 3. Capture the SLI and SLO

Do this before designing anything, so that alerts follow the error budget that
users lose:

- **SLI**: good events / valid events, such as successful checkout requests / all
  checkout requests. Health checks, synthetic probes, scanners, and long-poll
  endpoints are not valid events.
- **SLO**: a target over a rolling window, such as 99.5% over 30 days.
- **Error budget**: 1 - SLO. State a remaining budget only when you measured the
  bad and valid events over the whole SLO window.

## 4. Explore the data

Load the `signoz-generating-queries` skill and follow it to find which RED
signals (rate, errors, duration) the service sends and, when infra is in scope,
which USE signals (utilization, saturation, errors). Keep the baselines, volumes,
and error counts you measure: steps 5 to 9 use them. Then settle:

- **Gaps.** A missing signal is an instrumentation gap. Tell the user before you
  build around it.
- **Requests.** Count requests on entry spans: add
  `AND (isEntryPoint = true OR isRoot = true)`, with its parentheses, to the
  service filter. If the SLI is about incoming or HTTP requests, narrow it as
  "Incoming server requests" in `signoz://traces/query-builder-guide` shows, and
  use one filter for good and valid events. If nothing separates HTTP from gRPC,
  that is an instrumentation gap. `signoz_calls_total` and `signoz_latency`
  count every span: label a panel or alert built on them span-level, and do not
  present it as the request SLI.
- **Dependencies.** Find them in the traces, even when the user listed some.
  `signoz_get_service_map` with `service` and `direction: "downstream"` returns
  services, databases, and queues with their call rate, error rate, and latency.
  An external API that sends no spans may be missing there: look for it on client
  spans (`kind_string = 'Client'`), grouped by a destination attribute that
  `signoz_get_field_keys` returns.
- **Infra join.** Host, container, and k8s metrics often carry no `service.name`.
  Confirm which attribute (`k8s.deployment.name`, `k8s.pod.name`, `host.name`)
  ties them to this workload, and scope the infra panels by it. If none does, ask
  the user for the workload selector.
- **Tenants.** For a multi-tenant or multi-region service, find a stable
  attribute without personal data, such as `tenant.id` or `region`, and break
  down by it. An aggregate hides an outage of one tenant.
- **Scanners.** When the SLI counts every request to the service, subtract
  scanner traffic with
  `<route field> NOT REGEXP '/\\.(env|git|aws|ssh|well-known)'`. Leave out the
  usual `EXISTS` guard here, so that valid events without that field still count.
- **Labels.** Place each label by its number of distinct values:

  | Values | Use |
  |---|---|
  | under 20 (`severity`, `team`) | alert label, notification policy |
  | under 100, readable (`environment`, `tenant`) | dashboard variable |
  | under 500 | `groupBy` on panels |
  | unbounded (raw URLs, user, session, or request IDs) | traces and logs only, never metrics |

## 5. Agree on thresholds and routes

Propose concrete values for everything below through the host's question tool. Do
not ask an open question such as "what threshold do you want?". Get explicit
sign-off on scope, thresholds, and routes before you build, and end your turn to
get it.

1. **Burn rates.** Start from this table for a 30-day budget:

   | Severity | Burn rate | Long window | Short window | Route |
   |---|---|---|---|---|
   | critical | 14.4x | 1h | 5m | PagerDuty |
   | warning | 6x | 6h | 30m | Slack |
   | info | 1x | 3d | 6h | ticket queue |

   The firing target is burn rate x (1 - SLO): 14.4x is 1.44% for a 99.9% SLO and
   7.2% for 99.5%.
2. **Recovery.** Every numeric alert recovers on the healthy side of its target:
   fire above 80% and recover at 70%, or fire below 100 req/s and recover at 120.
3. **Baselines.** Flag any that affects a threshold, such as "the error rate is
   5.1% today, so a 5% alert would fire constantly".
4. **Routes per severity tier.** Use channels that the step 2 sweep returned, and
   never invent a channel name or webhook URL. When the user wants
   policy routing, load the `signoz-creating-alerts` skill now and follow its
   routing step before you present the plan: check every match in
   `signoz_list_notification_policies`, including catch-alls, and show who gets
   each tier and the no-data alert. Flag group labels you do not know and
   policies you cannot read.

A shared policy also routes other services' alerts. Get a separate approval of
the exact name, expression, and ordered channels before you create, change, or
delete one, and create no alert that depends on it until the saved policy is
verified. Read `references/shared-policy-changes.md` before such a write, and
when an earlier write is still unverified.

## 6. Dashboards

Load the `signoz-creating-dashboards` skill and follow it once per board. Prefer
several focused boards, one per audience. Use one board with rows when a split
would leave several boards with a few panels each.

- **Service**: request rate, errors, and p50/p95/p99 latency. This is the on-call
  board.
- **Infra**, if the user wants it: USE panels scoped by the attribute from step 4,
  often from a stock template.
- **Dependencies**, if there are any: p99 and error rate per dependency.
- **SLO**: the SLI and error budget, by tenant when there are several.

Pass these as intent: a "what to watch for" description with the measured
baseline and a drill-down on each panel, a "start here" note at the top of each
board, and the measured volume of each counter, which decides between a rate and
a count per interval.

## 7. Saved views

Load the `signoz-managing-views` skill and follow it for each view. Say which
columns each view shows:

- ERROR and FATAL logs of the service.
- API requests: a traces list with the request filter from step 4 and
  `kind_string = 'Server'`, that shows operation or route, status code,
  duration, and `trace_id`.
- Failing spans (`has_error = true`) and slow spans (`duration_nano` over the SLI
  limit) of the main operation, and failed sub-flows such as OAuth.
- Error logs that carry a `trace_id`, so that a log spike leads to its traces,
  and slow or failed traces that lead back to their logs.

Give every view the environment or tenant filter of the dashboards. No column
shows personal data or user identifiers.

## 8. Alerts

Load the `signoz-creating-alerts` skill and follow it for each alert. Confirm each
route first, then create the alerts one routing tier at a time. Do not create one
alert per metric. Hand over:

- **Burn-rate pairs for the SLI**, one rule per row agreed in step 5, never a
  static threshold. Pass the bad and total events, both windows, the firing
  target, and the recovery value, and have that skill build the rule from its
  burn-rate reference. Both windows go into one rule, because separate rules
  page on every short spike. Events that come from traces carry the entry-span
  filter from step 4; a request counter must measure the SLI's own events. If
  the data has no clean split of bad and total events, use a threshold tuned to
  the baseline and say so.
- **Presence and traffic alerts.** A service that stops sending data burns no
  error budget, so burn-rate alerts stay silent. Add a presence alert on the
  primary signal and an alert on traffic volume, with a floor under the quietest
  hour of the last day or more, not under the last hour. Presence needs the
  combined rule that `signoz-creating-alerts` asks the user to approve; if they
  decline, report it as not created.
- **Labels and annotations**: team, tier, environment, the runbook if it is real,
  and the measured baseline.

The last-hour breach count from that skill cannot grade a 6h or 3d window: zero
breaches there does not mean that the alert is tuned.

Before you test delivery, check `signoz_list_downtime_schedules` for a window
that covers the rule, its labels, and the time, or ask the operator when you
cannot read it, and test outside the window. An empty rule list covers every
rule in the label scope. Leave inhibition rules to the user in the SigNoz UI.
Create a maintenance window with `signoz_create_downtime_schedule` only when the
user asks for one and confirms its time and rules.

## 9. Hand off

Write sentences that read correctly without headers, bold labels, or emoji, in
this order:

1. What now exists and the most important open item, such as "checkout has a
   service dashboard, three views, and two burn-rate alerts to PagerDuty and
   Slack. There is no presence alert yet, because you declined the combined rule."
2. The ID of each dashboard, view, alert, and changed policy, with the `webUrl`
   when a tool returned one.
3. TODOs: open questions, gaps, assumptions, and anything not created.
4. The baselines and alerts to tune again after a week of data.
