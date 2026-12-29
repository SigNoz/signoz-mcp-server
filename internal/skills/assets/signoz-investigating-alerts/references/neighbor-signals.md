# Neighbor signals

Which signals to compare in Tier 2, by the scope of the alert. Use the table for
the alert's most specific resource filter. For an alert on both
`k8s.namespace.name` and `service.name`, use the K8s table and add the service
signals.

- Run at most 6 queries in Tier 2. Pick the signals that say the most about this
  alert.
- The metric names below are examples. Check them with `signoz_list_metrics`
  first, and skip a signal the workspace does not have.
- "Entry spans" means `(isEntryPoint = true OR isRoot = true)` added to the scope
  filter. Without it the numbers cover every span: call them span-level, not
  requests.

## Service (`service.name = X`)

One `signoz_aggregate_traces` call per window returns the first three rows: pass
`["count()", "countIf(has_error = true)", "p95(duration_nano)", "p99(duration_nano)"]`
on entry spans with `requestType: "time_series"`.

| Signal | How to read it | What a move suggests |
|---|---|---|
| Request error rate | `countIf(has_error = true)` / `count()` × 100, per step | Errors that rise with the alert usually cascade from a dependency or a caller |
| p95 and p99 request latency | `duration_nano`, nanoseconds | With errors: saturation or a slow dependency. Without errors: a queue filling up. p99 alone: a tail regression |
| Request throughput | `count()` per step | A drop: callers stopped sending. A spike: retries or a load shift |
| Callers and dependencies | `signoz_get_service_map` with `service`, once per window: `errorRate`, `callRate`, and latency per edge | Which dependency is failing or slow, and the topology edge that supports a cause |
| Container CPU | `container.cpu.utilization` | Explains latency with errors. Flat CPU with errors points away from resources |
| Container memory | `container.memory.usage` | A leak or an out-of-memory kill |
| Pod restarts | rate of `k8s.container.restarts` or `kube_pod_container_status_restarts_total` | Restarts in the fire window point strongly to infrastructure |

If the service map has no edge for a dependency, count errors on outbound spans
grouped by a destination attribute such as `server.address`, and call the result
span-level.

## Host or VM (`host.name = X`)

| Signal | How to read it | What a move suggests |
|---|---|---|
| CPU | `system.cpu.utilization` | Pull it even when it is the alert's own metric, to see the peak against the threshold |
| Memory | `system.memory.utilization` | Memory pressure and swapping |
| Disk wait | `system.disk.io_time` or an iowait metric | Disk saturation often looks like CPU pressure |
| Network | `system.network.io` | Saturation or interface errors |
| Load average | `system.cpu.load_average.1m` | Contention that CPU percent hides |
| Services on the host | `signoz_aggregate_traces` filtered by `host.name`, grouped by `service.name` | Which workload put the host under pressure |

## K8s namespace, workload, or pod

| Signal | How to read it | What a move suggests |
|---|---|---|
| Pod restarts | restart count in the fire window against the baseline | A crash loop outweighs every other signal: report it first |
| CPU against its limit | container CPU divided by the limit | Throttling, even when raw CPU looks healthy |
| Memory against its limit | container memory divided by the limit | An out-of-memory kill, the most common K8s failure |
| Node pressure | `kube_node_status_condition` for the pressure conditions | A node problem that hits every pod on it |
| Recent rollout | a change in the deployment's updated or available replicas | A rollout that overlaps the fire is the strongest single sign of a cause |
| Errors and latency | the service signals above, scoped to the workload | How the application saw the same problem |

## No resource scope

Find the service behind a global signal first, then use its table.

- **By request error rate**: `signoz_list_services` for each window, to the last
  page. Compare `errorRate` per service.
- **By error log volume**: `signoz_aggregate_logs` with `count()`, grouped by
  `service.name`, `limit: 10`, on the error levels that Tier 3 selects.
