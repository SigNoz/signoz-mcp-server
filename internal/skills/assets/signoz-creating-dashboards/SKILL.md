---
name: signoz-creating-dashboards
description: >
  Create a new SigNoz dashboard from a natural-language intent: import a
  curated template (PostgreSQL, Redis, JVM, k8s, hostmetrics, APM, LLM,
  etc.) when one fits, or build a custom dashboard from scratch with
  metric / trace / log panels. Make sure to use this skill whenever the
  user says "create a dashboard for…", "set up monitoring for…",
  "build me a dashboard…", "I need observability for…", "import a
  dashboard template", or asks to track / visualize a service, database,
  cluster, or AI/LLM platform, even if they don't explicitly say
  "dashboard". Also use it when someone wants to "monitor", "watch", or
  "see metrics for" a technology and the natural answer is a dashboard.
metadata:
  argument-hint: <natural-language dashboard intent>
---

# Creating dashboards

SigNoz saves a dashboard whose panels all read "No data", or a second copy of
one the team already has, without an error. The checks below catch both before
the write.

If the `signoz_*` tools are unavailable, run `signoz-mcp-setup` first. Do not
call the HTTP API or write dashboard JSON without them.

Where a step asks the user something, end your turn there. An unattended run
takes the answer from its caller's context, or hands the question back to the
caller. It never writes with a guessed value.

## Choose the path

1. **Look for an existing dashboard.** Call `signoz_list_dashboards` with
   `filter` set to the most distinctive word of the request, shortened to the
   part that every spelling shares, such as `postgres`. Read
   `signoz://dashboard/list-filter-guide` before writing a longer filter. If
   nothing comes back, list again without the filter. Page with `offset`,
   raising it by the number of rows returned, until you have seen all `total`
   dashboards.

   Match on name, description, and tags, as a person would: a shared generic
   tag such as `database` does not make a Redis dashboard a match for
   PostgreSQL. A row with `legacy: true` counts as a match, but it needs
   migration or repair before anyone can modify it.

2. **Ask before creating**, even when nothing matched and the request is
   urgent. The request is not the confirmation. Put every open question in one
   message:
   - Matches: list each name, id, and creation date, and ask whether to modify
     one, create a new dashboard anyway, or stop. No match: say that you will
     create a new dashboard, and ask to proceed. Do not offer a template as a
     separate option; step 4 settles that. If the user asked which templates
     exist, run step 4's lookup first and show them.
   - Scope: if the request means some services, clusters, or pods without
     naming them, find candidates with `signoz_get_field_values` and ask which.
   - Variables: if the request names its panels and wants a dropdown, name the
     attribute it will use, list the panels, and ask which ones it filters.

3. **Modify.** If the user picks an existing dashboard, load the
   `signoz-modifying-dashboards` skill and follow it with that id and the
   user's request, without fetching the dashboard first. Do the same for any
   change requested after this skill has created a dashboard. Never call
   `signoz_patch_dashboard` or `signoz_update_dashboard` from this skill.

4. **Create: look for a template first.** Call
   `signoz_list_dashboard_templates` with `searchText` set to the technology.

   | Result | Do |
   |---|---|
   | One clear match | Use it, without a second confirmation |
   | Several plausible matches | Show the top 3 to 5 and ask which one |
   | A match for the technology, but not for every signal the user named | Use it, then load the `signoz-modifying-dashboards` skill and follow it with the new id to add the rest |
   | No entry for the technology, the user rejects the template, or the request lays out its own sections or panel types | Build a custom dashboard |

   A similar product's template is not a match. A template's panels cannot be
   read before import, so a suspected mismatch is no reason to skip it.

5. **Probe for data** before any import or create, unless the user told you to
   skip the probe. For a template, pick up to five signals that its title,
   category, and keywords suggest.
   - Metrics: `signoz_list_metrics` with `searchText` set to the technology's
     prefix. An empty result means none were active in the window (1h by
     default), so stop probing metrics.
   - Traces or logs: `signoz_aggregate_traces` or `signoz_aggregate_logs` with
     `count()` and no filter.
   - Attributes that a variable needs: `signoz_get_field_values`.

   If some signals are missing, list them and ask whether to continue. If none
   are present, say so and name the window you checked, explain that the panels
   will show "No data" until the data is ingested, and ask whether to create the
   dashboard anyway or stop.

## Import a template

6. Tell the user which template you are importing and what the probe found, then
   call `signoz_import_dashboard`. If it fails, report the error and ask whether
   to build a custom dashboard for the same signals or stop.

## Build a custom dashboard

7. **Settle the scope and the names.** A custom dashboard needs a scope: a
   service, namespace, cluster, or environment. If the request leaves it open,
   ask with candidate values. Make it a variable when the request compares all
   of them or the user has no preference. In the same message, ask which panels
   each variable filters, unless the user already said or left that to you.

   Take metric names from the probe and attributes from `signoz_get_field_keys`.
   Use the key that this workspace reports even where a guide names another, such
   as `deployment.environment` versus `deployment.environment.name`.

8. **Read the guides** before composing: `signoz://dashboard/instructions`,
   `signoz://dashboard/widgets-instructions`,
   `signoz://dashboard/widgets-examples`, and `signoz://dashboard/examples`.
   Then read the guides for each query language you use:
   - Query Builder: `signoz://dashboard/query-builder-example`, plus
     `signoz://metrics-aggregation-guide`, `signoz://traces/query-builder-guide`,
     `signoz://logs/query-builder-guide`, or `signoz://ai/query-builder-guide`
     (LLM and AI-agent telemetry).
   - PromQL: `signoz://promql/instructions`.
   - ClickHouse SQL: `signoz://dashboard/clickhouse-schema-for-logs` and
     `signoz://dashboard/clickhouse-logs-example`, or the same pair for
     `traces` or `metrics`.

   If the client cannot read them, take shapes and kinds from the
   `signoz_create_dashboard` input schema, and copy worked panels of the same
   signal from an existing dashboard with `signoz_get_dashboard`. One builder
   query can hold several aggregations, such as `count()` and
   `countIf(severity_text = 'ERROR')`, so a top-N table with a breakdown needs no
   SQL.

9. **Compose the dashboard.** For what the request leaves open, use these
   defaults:

   | | Services | Infrastructure and runtimes |
   |---|---|---|
   | Sections | Overview, Latency, Errors, Throughput | Overview, Saturation, Errors, Latency |
   | Headline panels | request rate, error rate, p50/p95/p99 latency, throughput | CPU and memory utilization, saturation, error and restart counts, throughput |
   | Variables | `service.name`, the environment key, and `k8s.*` keys on Kubernetes | `k8s.cluster.name` and `k8s.namespace.name`, or `host.name`; not `service.name`, which these signals rarely carry |

   Adapt sections and panels to the domain, such as Connections and Slow Queries
   for a database. Rules for every custom dashboard:
   - **Sections:** each section is its own Grid in `spec.layouts`, titled with
     the section name, and item coordinates restart in each Grid. There is no
     row panel.
   - **Request panels:** a service's request rate, count, latency, and error
     rate over spans need the entry-span filter. AND
     `(isEntryPoint = true OR isRoot = true)`, with its parentheses, to the
     other conditions. For incoming or HTTP requests, narrow it as "Incoming
     server requests" in `signoz://traces/query-builder-guide` shows, and use
     one filter for both sides of a ratio. If nothing separates HTTP from gRPC,
     title the panel by the traffic it counts. Do not use `signoz_calls_total`
     or `signoz_latency` for requests: both count every span.
   - **Counters:** use a per-second rate. For a low-volume or bursty counter
     (errors, restarts, OOM kills), where a rate shows as `0.03/s`, use
     `increase` over a 24h to 7d range. Its values grow with the selected range,
     so do not use it by default. Gauges need neither.
   - **Limits:** set `limit` and `order` on every standalone query and formula
     result (except on a Geo Map), and leave both off the base queries that a
     formula reads. Set `disabled: true` on those base queries, or the chart
     draws them as extra series. The dry-run tool fills in a missing `limit` or
     `order`; a saved panel does not get them.
   - **Table units:** for a builder query, key `columnUnits` by the column key,
     `A` or, when the query has several aggregations, `A.avg(duration_nano)`.
     The example in the guide uses the aggregation alias, which leaves the raw
     number without an error.
   - **Variables:** wire a variable only into the panels the user chose, or, if
     the user left that to you, into the panels whose data carries its key.
   - **Time range:** a panel computes over the range the viewer selects unless
     its `visualization.timePreference` pins a window. When the request fixes
     the window of one panel, such as errors in the last hour, pin that panel;
     list and histogram panels lack the field. For a window without a preset,
     such as a 28-day SLO, set `spec.duration` and tell the user that the
     numbers hold only while that range is selected. `spec.refreshInterval`
     holds the auto refresh; tell the user what its schema description says the
     UI does with it.
   - **Title and tags:** use the title the user gives, unchanged; otherwise name
     the technology and the scope, such as "PostgreSQL - prod-us-east-1". Do not
     copy an owner or team tag from another dashboard.

10. **Dry-run every query panel** with `signoz_execute_builder_query`, following
    "Dry-run a panel query" in `signoz://dashboard/widgets-instructions`. Take
    `start` and `end` from the Unix-ms window that a step 5 result reports, or
    any other call with `timeRange` if the probe was skipped. Send the same query,
    `limit`, and `order` that you will save. An error blocks the save: fix the
    query and run it again. An unexpected empty result also blocks it, unless the
    user has accepted that the data is missing.

    If the client cannot read that guide, wrap each saved query `spec` unchanged
    in an envelope `type` from the create schema (`builder_query`,
    `builder_ai_query`, `builder_formula`, `builder_trace_operator`, `promql`,
    `clickhouse_sql`), turn the entries of a `signoz/CompositeQuery` into
    sibling envelopes, and set `requestType` to the panel query's `kind`. In
    ClickHouse SQL, keep `$variable` unquoted and bind a value in
    `query.variables`: a hand-written literal hides a broken template. In the
    other query types, replace `$variable` with a real value, in the dry-run
    copy only.

11. **Preview.** In one plain-language paragraph without JSON, give the signals,
    scope, sections, variables and the panels each one filters, the defaults you
    chose, how many panels passed the dry-run, and any gap the user accepted.

12. **Create.** Call `signoz_create_dashboard` with `spec`, `tags`, and
    everything inside them as native JSON objects and arrays, never as strings.

## Report

Give the title, id, `webUrl`, panel count, sections, and variables. After an
import, name the signals the probe found, and do not claim that every panel has
data. Offer to adjust the panels, or to add alerts with `signoz-creating-alerts`.
