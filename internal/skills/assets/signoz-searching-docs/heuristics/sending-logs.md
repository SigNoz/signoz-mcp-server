# Choosing how to send logs to SigNoz

Choose the collection method before you fetch a setup guide. Three things decide
it: where the logs come from, where the app runs, and whether each log must link
to a trace.

| Logs | Method | Docs |
|---|---|---|
| App logs that must link to traces | SDK OTLP export, the only method that adds `trace_id` and `span_id` automatically | [Path 1](https://signoz.io/docs/logs-management/send-logs/collection-methods/#path-1-sdk-otlp-export-for-application-logs) |
| App logs from a simple custom integration | HTTP API | [HTTP Logs API](https://signoz.io/docs/userguide/send-logs-http/) |
| App logs that need reliability, preprocessing, or collection outside the app | File + OTel Collector | [Path 3](https://signoz.io/docs/logs-management/send-logs/collection-methods/#path-3-collect-file-logs-with-the-otel-collector) |
| Kubernetes pod or container logs | k8s-infra agent, which collects pod logs automatically; check whether it is already installed. File + OTel Collector also works | [K8s Pod Logs](https://signoz.io/docs/userguide/collect_kubernetes_pod_logs/) |
| Docker or VM logs, from a file or stdout | File + OTel Collector with the filelog receiver | [Path 3](https://signoz.io/docs/logs-management/send-logs/collection-methods/#path-3-collect-file-logs-with-the-otel-collector) |
| CloudWatch, syslog, or journald | OTel Collector receivers | [Path 4](https://signoz.io/docs/logs-management/send-logs/collection-methods/#path-4-collect-logs-with-otel-collector-receivers) |
| AWS (ECS, Lambda, EC2), Azure, GCP, Heroku, Vercel, or Cloudflare | The guide for that platform; on AWS with SigNoz Cloud, check the one-click integrations first | [Platform guides](https://signoz.io/docs/logs-management/send-logs/collection-methods/#cloud-and-platform-log-collection-scenarios), [One-Click AWS](https://signoz.io/docs/integrations/aws/one-click-aws-integrations/) |
| Logs already in FluentBit, Fluentd, Logstash, or Vector | Forward them from that log processor | [Path 5](https://signoz.io/docs/logs-management/send-logs/collection-methods/#path-5-forward-logs-with-log-processors) |

If more than one row fits, recommend the simplest one for the user's environment
and state the tradeoff briefly. Then fetch the guide for the user's language or
platform.

On Kubernetes, an app that exports logs through the SDK while k8s-infra collects
its pod logs sends every log twice. Tell the user to
[disable log collection](https://signoz.io/docs/opentelemetry-collection-agents/k8s/k8s-infra/configure-k8s-infra/#disable-logs-collection)
for those pods.
