# Duplicate log copies

A service that sends logs over OTLP while its container or host output is also
collected from files or stdout is billed twice for the same records. Stopping one
copy is a candidate only after every check below.

## 1. Confirm the duplicate

Match the OTLP service to the container or process that runs it, by name or by
the pod's service label. The OTLP copy may carry no container attributes, and the
file copy may carry no `service.name`. Compare hourly record counts over the same
window, then match a sample of records by timestamp and message. Similar counts
alone do not prove a duplicate.

## 2. Check both copies

**Fields that only one copy carries.** List them for both copies. The file copy
often has k8s resource attributes such as `k8s.deployment.name`, file-path
attributes, and parsed fields. The OTLP copy often has `trace_id` and `span_id`,
which link logs to traces, and SDK resource attributes.

For the copy you would stop, look for queries on those fields in every log alert,
dashboard (panels and variables), and `logs` saved view, as in step 5 of SKILL.md.
A query that filters, groups, or aggregates on such a field breaks when that copy
stops, even if it names no service or container. Mark it **Will break alert
coverage** or **Will break dashboards** and name it. Stopping the OTLP copy also
loses the link from those logs to their traces: say so.

**Records that only one copy has.** Count them and their severities. Crash output
and runtime errors can reach stdout without passing through the SDK. If the copy
you would stop has records at WARN or above that the other lacks, keep that copy,
or keep those records.

## 3. Choose and size

Stop the copy that nothing depends on. When both pass, keep the OTLP copy and stop
file collection for those pods, which is SigNoz's guidance for SDK-instrumented
pods. Size the change as the stopped copy's bytes only. When the Cost Meter cannot
separate the copies, measure both with the same byte estimate over the same window
and apply the stopped copy's share to the meter total.

## 4. Where to stop it

- SigNoz k8s-infra file collection: exclude the pods or containers with the
  `presets.logsCollection.blacklist` values, or turn collection off for those
  pods. Docs:
  https://signoz.io/docs/opentelemetry-collection-agents/k8s/k8s-infra/configure-k8s-infra/
- Another file or stdout collector: its own exclude setting.
- The OTLP copy: the documented setting of the SDK or log bridge.
