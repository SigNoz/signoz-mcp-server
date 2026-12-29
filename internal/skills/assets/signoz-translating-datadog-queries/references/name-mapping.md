# Datadog names → OpenTelemetry candidates

## Contents

- [Where Datadog tags come from](#where-datadog-tags-come-from)
- [Resource tags](#resource-tags)
- [Span and log attributes](#span-and-log-attributes)
- [Metric names](#metric-names)

Every row is a **candidate**. Confirm it with `signoz_get_field_keys`,
`signoz_get_field_values`, or `signoz_list_metrics` for the signal you are
querying before using it. What a workspace stores depends on its collectors:

- **OTel-native collection** → OTel names (right-hand column).
- **Datadog receiver / DogStatsD bridge** → check for retained Datadog names
  (left-hand column) and receiver-specific translations.
- **Prometheus scrape** → exporter names with underscores.

## Where Datadog tags come from

| Datadog tag kind | Example | How it is written in queries |
|---|---|---|
| Unified service tags | `env`, `service`, `version` | `env:prod` |
| Host and infrastructure tags | `host`, `region`, `availability-zone`, `kube_namespace`, `pod_name` | `kube_namespace:payments` |
| Integration tags | `db`, `queue`, `topic`, `device`, `interface` | `device:sda1` |
| Custom tags from the app or Agent config | `team`, `tier`, `customer` | `team:checkout` |
| Log reserved attributes | `host`, `source`, `service`, `status`, `trace_id`, `message` | `status:error` |
| Log and span attributes (facets) | `@http.status_code`, `@usr.id` | prefixed with `@` |
| Span core fields | `resource_name`, `operation_name`, `span.kind`, `@duration` | `resource_name:"GET /cart"` |

Tag values are lowercased by Datadog and may be normalised (`-` and `_`
handling, 200-character limit). OTel attribute values keep their original
case. Compare case-insensitively to find candidates. Confirm the deployment
and selected groups before using the exact SigNoz spelling. Keep distinct
values separate when normalization would merge groups.

## Resource tags

Source: Datadog's semantic mapping,
<https://docs.datadoghq.com/opentelemetry/mapping/semantic_mapping/>, read in
reverse.

| Datadog tag | OTel attribute | Notes |
|---|---|---|
| `env` | `deployment.environment.name` | older data uses `deployment.environment`; both occur |
| `service` | `service.name` | |
| `version` | `service.version` | |
| `host` | `host.name` | not in Datadog's table; standard OTel host attribute |
| `container_id` | `container.id` | |
| `container_name` | `container.name` | |
| `image_name` | `container.image.name` | |
| `image_tag` | `container.image.tag` | |
| `cloud_provider` | `cloud.provider` | |
| `region` | `cloud.region` | |
| `zone`, `availability-zone`, `availability_zone` | `cloud.availability_zone` | |
| `kube_cluster_name` | `k8s.cluster.name` | |
| `kube_namespace` | `k8s.namespace.name` | |
| `pod_name` | `k8s.pod.name` | |
| `kube_container_name` | `k8s.container.name` | |
| `kube_deployment` | `k8s.deployment.name` | |
| `kube_replica_set` | `k8s.replicaset.name` | |
| `kube_stateful_set` | `k8s.statefulset.name` | |
| `kube_daemon_set` | `k8s.daemonset.name` | |
| `kube_job` | `k8s.job.name` | |
| `kube_cronjob` | `k8s.cronjob.name` | |
| `kube_node` | `k8s.node.name` | not in Datadog's table |
| `kube_app_name`, `kube_app_instance`, `kube_app_version`, `kube_app_component`, `kube_app_part_of`, `kube_app_managed_by` | `app.kubernetes.io/name`, `/instance`, `/version`, `/component`, `/part-of`, `/managed-by` | often stored as `k8s.pod.labels.<label>`; discover |
| `task_family` | `aws.ecs.task.family` | |
| `task_arn` | `aws.ecs.task.arn` | |
| `task_version` | `aws.ecs.task.revision` | |
| `ecs_cluster_name` | `aws.ecs.cluster.arn` | value is an ARN in OTel, a name in Datadog |
| `ecs_container_name` | `aws.ecs.container.arn` | same caveat |
| custom tags (`team`, `tier`, …) | no rule | search `signoz_get_field_keys(searchText: "<tag>")`; often the same name, or under a prefix |

## Span and log attributes

| Datadog attribute | OTel attribute | Notes |
|---|---|---|
| `@http.status_code` | `http.response.status_code` | older: `http.status_code` |
| `@http.method` | `http.request.method` | older: `http.method` |
| `@http.url` | `url.full` | older: `http.url` |
| `@http.route` | `http.route` | |
| `@http.useragent` | `user_agent.original` | |
| `@http.client_ip` | `client.address` | |
| `@http.server_name` | `server.address` | |
| `@http.version` | `network.protocol.version` | |
| `@http.referrer` | `http.request.header.referrer` | |
| `@http.request.headers.<h>` | `http.request.header.<h>` | |
| `@http.response.headers.<h>` | `http.response.header.<h>` | |
| `@http.request.content_length` | `http.request.body.size` | |
| `@http.response.content_length` | `http.response.body.size` | |
| `@db.system` | `db.system.name` or `db.system` | Compare both on the selected service. A value from a different service cannot confirm the key. |
| `@db.statement`, `@messaging.*`, `@rpc.*` | same key, or the current OTel rename | discover |
| `@error.message`, `@error.type`, `@error.stack` | `exception.message`, `exception.type`, `exception.stacktrace` | on spans these live on the exception event; `has_error` and `status_message` are the queryable span fields |

Span core fields (SigNoz built-in columns, `fieldContext: span`):

| Datadog | SigNoz | Notes |
|---|---|---|
| `resource_name` | `name` | candidate; verify values |
| `operation_name` | none | see `datadog-query-syntax.md` |
| `status:error` | `has_error = true` | |
| `@duration` | `duration_nano` | nanoseconds |
| `span.kind` | `kind_string` | `Server`, `Client`, `Internal`, `Producer`, `Consumer` |
| `trace_id` | `trace_id` | Datadog IDs are 64-bit decimal unless 128-bit IDs are enabled; OTel IDs are 32 hex characters. A literal ID does not carry over. |
| `span.type` (`web`, `http`, `sql`, `redis`, …) | derived | `web` → server kind; `http` → client kind without a database system; database types → verified `db.system.name` or `db.system` value |

Log reserved attributes (SigNoz built-in columns, `fieldContext: log`):

| Datadog | SigNoz | Notes |
|---|---|---|
| `message` | `body` | |
| `status` | `severity_text` | discover values: `ERROR` vs `error` vs `Error` |
| `host` | `host.name` (resource) | |
| `service` | `service.name` (resource) | present only if the collector sets it |
| `source` | none | integration name; look for a custom attribute |
| `trace_id`, `span_id` | `trace_id`, `span_id` | format differs, see above |

## Metric names

There is no one-to-one rule. Datadog often splits one OTel metric into several
by an attribute, and scales the unit. Datadog publishes the full table at
<https://docs.datadoghq.com/opentelemetry/mapping/metrics_mapping/>; fetch the
section for the integration you need when the hints below are not enough.

The rows below are hints from that mapping and from the OTel receivers. They
were not all re-checked against the live page. Treat every row as a search
term for `signoz_list_metrics`, then confirm the type, unit, and attributes.

### Host (Datadog Agent → `hostmetrics` receiver)

| Datadog | OTel candidate | Attribute filter | Unit change |
|---|---|---|---|
| `system.cpu.user`, `.system`, `.idle`, `.iowait`, `.stolen` | `system.cpu.utilization` | `state` = `user`, `system`, `idle`, `wait`, `steal` | percent → ratio |
| same, when utilization is not collected | `system.cpu.time` (counter, seconds) | same `state` values | use `rate`, then scale |
| `system.load.1`, `.5`, `.15` | `system.cpu.load_average.1m`, `.5m`, `.15m` | | |
| `system.mem.used` | `system.memory.usage` | `state = used` | |
| `system.mem.free` | `system.memory.usage` | `state = free` | |
| `system.mem.total` | sum of `system.memory.usage` over all states | | |
| `system.mem.pct_usable` | `system.memory.utilization` | by `state` | definition differs; approximate |
| `system.swap.used`, `.free` | `system.paging.usage` | `state` = `used`, `free` | |
| `system.disk.in_use` | `system.filesystem.utilization` | | fraction in both |
| `system.disk.used`, `.free` | `system.filesystem.usage` | `state` = `used`, `free` | |
| `system.io.r_s`, `system.io.w_s` | `system.disk.operations` | `direction` = `read`, `write` | counter → `rate` |
| `system.net.bytes_rcvd`, `.bytes_sent` | `system.network.io` | `direction` = `receive`, `transmit` | counter → `rate` |
| `system.net.packets_in.error`, `.packets_out.error` | `system.network.errors` | `direction` | counter |
| `system.uptime` | `system.uptime` | | |

Tag changes on host metrics: `device` → `device`; `host` → `host.name`;
per-core `cpu` tag → `cpu`.

### Containers and Kubernetes (`kubeletstats`, `k8s_cluster` receivers)

| Datadog | OTel candidate | Notes |
|---|---|---|
| `kubernetes.cpu.usage.total` | `k8s.pod.cpu.usage` / `container.cpu.usage` | nanocores → cores; older receivers emit `*.cpu.utilization` |
| `kubernetes.memory.usage` | `k8s.pod.memory.usage` / `container.memory.usage` | |
| `kubernetes.memory.working_set` | `k8s.pod.memory.working_set` / `container.memory.working_set` | |
| `kubernetes.memory.rss` | `k8s.pod.memory.rss` / `container.memory.rss` | |
| `kubernetes.network.rx_bytes`, `.tx_bytes` | `k8s.pod.network.io` | `direction` = `receive`, `transmit` |
| `kubernetes.filesystem.usage` | `k8s.pod.filesystem.usage` / `container.filesystem.usage` | |
| `kubernetes.cpu.requests`, `.limits` | `k8s.container.cpu_request`, `k8s.container.cpu_limit` | |
| `kubernetes.memory.requests`, `.limits` | `k8s.container.memory_request`, `k8s.container.memory_limit` | |
| `kubernetes.containers.restarts` | `k8s.container.restarts` | |
| `kubernetes_state.deployment.replicas_desired`, `.replicas_available` | `k8s.deployment.desired`, `k8s.deployment.available` | |
| `kubernetes_state.pod.status_phase` | `k8s.pod.phase` | numeric phase in OTel, tag in Datadog |
| `kubernetes_state.node.status` | `k8s.node.condition_ready` | |
| `docker.cpu.usage`, `docker.mem.rss`, `container.cpu.usage`, `container.memory.usage` | `container.cpu.*`, `container.memory.*` | from `docker_stats` or `kubeletstats` |

### Integrations

For MySQL, PostgreSQL, Redis, Kafka, NGINX, Apache, MongoDB, Elasticsearch and
similar, the OTel receiver uses a different naming scheme from the Datadog
integration (`postgresql.connections` vs `postgresql.backends`, for example).
Search by technology: `signoz_list_metrics(searchText: "postgresql")`, read
the descriptions, and match on meaning. A SigNoz dashboard template for the
technology (`signoz_list_dashboard_templates`) is often a faster route than
translating integration panels one by one.

Datadog agent → OTel receiver names that were checked against Datadog's own numbers
for the same Redis and PostgreSQL (Datadog's prebuilt dashboards, same window):

| Datadog | OTel receiver | Note |
|---|---|---|
| `redis.net.clients` | `redis.clients.connected` | |
| `redis.net.commands` (a rate) | `redis.commands.processed`, `rate` | |
| `redis.keys`, `redis.expires` | `redis.db.keys`, `redis.db.expires` (by `db`) | |
| `redis.stats.keyspace_hits` / `_misses` | `redis.keyspace.hits` / `.misses`, `rate` | per second in Datadog: a hit-rate formula is a recent ratio; `latest` would give the lifetime ratio |
| `redis.keys.expired`, `redis.keys.evicted` | same names | running totals. On a cumulative target, use `latest` for a bare query and `rate` × 60 for `per_minute(…)`. See [Step 4](../SKILL.md#step-4-translate) for other wrappers. |
| `redis.mem.used`, `.rss`, `.fragmentation_ratio`, `.maxmemory` | `redis.memory.used`, `.rss`, `.fragmentation_ratio`, `redis.maxmemory` | |
| `redis.cpu.sys`, `.user` | `redis.cpu.time` by `state`, `rate` | |
| `redis.net.rejected`, `redis.net.slaves`, `redis.rdb.changes_since_last` | `redis.connections.rejected`, `redis.slaves.connected`, `redis.rdb.changes_since_last_save` | |
| `redis.info.latency_ms`, `redis.slowlog.*`, `redis.key.length`, `redis.replication.delay` | none | missing |
| `postgresql.connections` by `db` | `postgresql.backends` by `postgresql.database.name` | non-monotonic sum: `avg`/`latest` |
| `postgresql.max_connections` | `postgresql.connection.max` | |
| `postgresql.rows_inserted/updated/deleted/fetched/returned` | `postgresql.tup_*` (optional) or the matching table operation counter, `rate` | Prefer a verified per-database series. For a database total from table-only counters, sum per-table rates per instance and database. Check whether Datadog relation metrics mixed database and table series under one name. If so, report the population difference. |
| `postgresql.index_scans` | `postgresql.index.scans` (by index), `rate` | |
| `postgresql.live_rows`, `.dead_rows` | `postgresql.rows` by `state` | |
| `postgresql.total_size` | `postgresql.table.size` | approximate: OTel is `pg_total_relation_size`. Datadog adds up the table's main data file, its indexes and the TOAST table's main file, and leaves out the free-space and visibility maps and the TOAST index (to limit size calls). OTel reads higher by those parts, which is a large share on small tables |
| `postgresql.bgwriter.checkpoints_timed` / `_requested` | `postgresql.bgwriter.checkpoint.count` by `type` = `scheduled` / `requested` | |
| `postgresql.seq_scans`, `postgresql.locks`, `postgresql.temp_bytes`, `postgresql.function.calls`, `postgresql.replication_delay` | none by default (some are optional receiver metrics: `postgresql.sequential_scans`, `postgresql.database.locks`, `postgresql.temp_files`) | missing unless enabled |

Datadog's newer templates set `semantic_mode: "combined"` on queries: Datadog then also
reads the OTel names above. The SigNoz translation ignores the field.

### Cloud provider metrics

`aws.*`, `azure.*`, `gcp.*` metrics come from Datadog's cloud integrations. In
SigNoz they arrive through the cloud integration or a CloudWatch / Azure
Monitor / GCP exporter under different names. Search by service
(`searchText: "rds"`); if nothing is found, the metric is `blocked` until the
integration is set up.

### APM

`trace.*` → span queries. See `datadog-query-syntax.md`.

### Datadog-internal metrics

`datadog.*` (agent health, estimated usage, API rate limits) have no SigNoz
equivalent: `unsupported`. For ingestion volume and usage, the SigNoz
equivalent is the Cost Meter (`signoz_list_metrics(source: "meter")`).
