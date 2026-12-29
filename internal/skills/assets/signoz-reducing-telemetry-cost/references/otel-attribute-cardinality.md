# Metric label cardinality by attribute

## Profiles

| Profile | What it does on a metric | Action |
|---|---|---|
| UNBOUNDED | Every new URL, query, or stack trace adds a series, without a ceiling | Merge it away, whatever the count is today |
| IDENTIFIER | Unique per request, message, or session; never belongs on a metric | Merge it away, and stop emitting it at the SDK |
| ACCUMULATING | A new value per pod restart or deploy. The count shows past churn, not active series: 20,000 `k8s.pod.uid` values can be 50 running pods. Explain this when you report it | Merge it away after a usage check, but on Infra-page metrics keep the labels that `infra-do-not-drop.md` lists |
| DEPLOYMENT_DEPENDENT | Grows with hosts, services, or topics: fine at 10, a problem at 500 | Check the actual count |
| BOUNDED | A fixed set of values | Keep |

For metrics that the Infrastructure page uses, the labels that
`infra-do-not-drop.md` says to keep override every action here.

## How to remove a label

Merge the series with the `aggregate_labels` action of the Collector's
`metricstransform` processor, or stop emitting the label at the SDK. Merging
lowers the sample count, which is what SigNoz bills. `delete_key` in the
`transform` processor leaves the same number of samples and creates colliding
series that SigNoz sums. If the label is essential to what the metric means, drop
the whole metric or fix it at the SDK instead.

Docs: https://signoz.io/docs/metrics-management/dropping-metric-labels/ and, for
log resource attributes,
https://signoz.io/docs/logs-management/guides/remove-resource-attributes/

## Attributes

| Area | UNBOUNDED | DEPLOYMENT_DEPENDENT | BOUNDED |
|---|---|---|---|
| HTTP, network | `url.full`, `http.url`, `http.target`, `url.path`, `url.query`, `client.port`, `net.peer.port` | `net.peer.name`, `client.address`, `server.address`, `network.peer.address` | `http.route`, `http.method`, `http.request.method`, `http.status_code`, `http.response.status_code`, `http.scheme`, `http.flavor`, `network.protocol.name`, `network.protocol.version`, `net.host.port`, `server.port`, `network.local.address` |
| Database | `db.query.text`, `db.statement` | `db.name`, `db.sql.table`, `db.collection.name`, `db.cassandra.keyspace`, `db.hbase.namespace`, `db.mongodb.collection` | `db.operation`, `db.operation.name`, `db.system`, `db.redis.database_index` |
| Messaging | `messaging.kafka.message_key` | `messaging.destination.name`, `messaging.kafka.consumer_group`, `messaging.rabbitmq.routing_key` | `messaging.operation`, `messaging.system`, `messaging.kafka.partition` |
| RPC | | | `rpc.method`, `rpc.service`, `rpc.system`, `rpc.grpc.status_code` |
| Kubernetes | | `k8s.job.name`, `k8s.node.name` | `k8s.namespace.name`, `k8s.deployment.name`, `k8s.statefulset.name`, `k8s.daemonset.name`, `k8s.cronjob.name`, `k8s.cluster.name`, `k8s.container.name` |
| Process, runtime | `process.pid`, `process.command_line`, `process.command_args`, `thread.id` | `process.runtime.version`, `thread.name` | `process.executable.path`, `process.executable.name`, `process.runtime.name`, `process.owner` |
| Errors | `exception.stacktrace`, `exception.message`, `error.stack` | | `exception.type`, `error.type` |
| Cloud | `cloud.resource_id`, `aws.lambda.invoked_arn`, `faas.instance`, `faas.id` | `cloud.account.id`, `faas.version` | `cloud.provider`, `cloud.region`, `cloud.availability_zone`, `faas.name` |
| Service, SDK | | `service.version`, `service.instance.id` | `service.name` (always keep), `service.namespace`, `deployment.environment`, `telemetry.sdk.name`, `telemetry.sdk.version`, `telemetry.sdk.language` |

- ACCUMULATING: `k8s.pod.uid`, `k8s.pod.name`, `k8s.pod.start_time`,
  `k8s.replicaset.name`, `container.id`.
- IDENTIFIER: `trace.id`, `trace_id`, `span.id`, `span_id`, `request.id`,
  `session.id`, `user.id`, `enduser.id`, `messaging.message_id`,
  `messaging.message.id`.

Look at the sample values before you classify these:

- URL attributes: recommend `http.route`, the templated path, as the replacement.
- Query text: recommend `db.operation.name`.
- `net.peer.port`: unbounded when it holds a client's ephemeral port, bounded when
  it holds a server port.
- `client.address`, `network.peer.address`, and `net.peer.name`: bounded inside a
  mesh, unbounded for public clients or user-supplied hosts.
- `messaging.destination.name` and routing keys: unbounded when created per user
  or tenant.
- `k8s.job.name`: unbounded when the name contains a timestamp or an ID.
- `service.instance.id`: about one per running pod is expected. A random UUID or a
  timestamp makes it ACCUMULATING.
- `service.version`: grows when CI deploys a version per commit.
- `thread.name`: bounded for a fixed pool, unbounded for request-scoped threads.

## An attribute not listed here

1. User-supplied, request-scoped, or containing IDs: UNBOUNDED.
2. A timestamp, UUID, or hash: IDENTIFIER or UNBOUNDED.
3. New after each pod restart or container replacement: ACCUMULATING.
4. About as many values as instances, nodes, or pods: DEPLOYMENT_DEPENDENT.
5. From a fixed vocabulary set at deploy time: BOUNDED, once the count confirms it.

When unsure, report the attribute, its count, and the pattern of its values (for
example "looks like UUIDs"), and let the user decide.
