# Metrics that built-in pages depend on

The Hosts and Kubernetes pages query the metrics below through built-in queries,
and they fail silently when the data is missing. `signoz_check_metric_usage`
looks only at dashboards and alerts, so it reports these metrics as unused. They
are often the largest metrics by volume, `k8s.node.condition` and
`k8s.container.*_utilization` in particular.

If a drop candidate matches anything here, report it as **Infra-page dependency:
dropping it breaks the Hosts or Kubernetes page; confirm that you do not use that
page first.** Match whole families: keeping one metric too many costs a little,
and dropping one too many breaks a page without an error. SigNoz docs write some
names without the `k8s.` or `system.` prefix (`pod.cpu.usage`, `host.cpu.usage`),
so match both forms.

## Hosts page

`system.cpu.*`, `system.memory.*`, `system.disk.*`, `system.network.*`,
`system.filesystem.*`, `system.paging.*`, `system.processes.*`, and
`host.cpu.usage`. SigNoz docs do not list the exact names the page queries; they
are in the frontend's Hosts query builders.

## Kubernetes page

`k8s.pod.*`, `k8s.container.*`, `k8s.node.*`, `container.*`, `k8s.deployment.*`,
`k8s.replicaset.*`, `k8s.statefulset.*`, `k8s.daemonset.*`, `k8s.job.*`,
`k8s.cronjob.*`, `k8s.hpa.*`, `k8s.volume.*`, `k8s.namespace.*`, and
`k8s.cluster.*`. Each tab reads its own family.

SigNoz docs name these metrics explicitly:

- Entity lookup, without which rows do not open: `k8s.pod.cpu.usage`,
  `k8s.node.cpu.usage`.
- Pods: `k8s.pod.cpu_request_utilization`, `k8s.pod.cpu_limit_utilization`,
  `k8s.pod.memory_request_utilization`, `k8s.pod.memory_limit_utilization`,
  `k8s.pod.memory.usage`, `k8s.pod.uptime`, `k8s.pod.status_reason`.
- Containers: `container.cpu.usage`, `container.uptime`, and
  `k8s.container.cpu_request_utilization`, `k8s.container.cpu_limit_utilization`,
  `k8s.container.memory_request_utilization`,
  `k8s.container.memory_limit_utilization`.
- Nodes: `k8s.node.condition`, `k8s.node.uptime`.

## Labels these metrics must keep

- Hosts: `host.name`, without which the host cannot be opened, and `host.id` as
  the fallback.
- Kubernetes entities: `k8s.pod.uid`, `k8s.pod.name`, `k8s.node.uid`,
  `k8s.node.name`, `k8s.deployment.name`, `k8s.namespace.name`,
  `k8s.statefulset.name`, `k8s.daemonset.name`, `k8s.job.name`,
  `k8s.cronjob.name`, and `k8s.container.name`. Without the UID, opening the
  entity fails with an internal error. Container rows use `k8s.pod.uid` and
  `k8s.container.name`, not `container.id`.
- Page columns: `k8s.pod.start_time` (Pod Age) and `k8s.pod.ip` on Pod metrics,
  and `k8s.volume.type` on volume metrics.

## APM and Services pages

SigNoz generates these metrics from spans, and the APM pages read nothing else:
`signoz_calls_total`, `signoz_latency_bucket`, `signoz_latency_count`,
`signoz_latency_sum`, `signoz_db_latency_count`, `signoz_db_latency_sum`,
`signoz_external_call_latency_count`, `signoz_external_call_latency_sum`, and the
dotted variants such as `signoz_latency.bucket`. Never list them as drop
candidates. If the user asks about them, say that dropping them breaks the APM
pages.

OpenTelemetry `http.server.*` and `rpc.*` metrics do not power the APM pages.
Treat them as ordinary metrics: unused ones can be dropped, and histograms that
stay can lose some buckets.
