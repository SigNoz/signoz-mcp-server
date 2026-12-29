---
name: signoz-managing-views
description: >
  Create, list, inspect, update, rename, or delete a SigNoz saved Explorer view
  for traces, logs, metrics, Cost Meter, or audit events. Make sure to use this
  skill whenever the user says "save this query as a view", "save this filter",
  "bookmark this search", "list my saved views", "rename the X view", "update my
  saved view to also filter Y", "delete the X view", or wants to share a
  recurring Explorer query with their team, even if they don't say "view"
  explicitly.
metadata:
  argument-hint: <view name, source (for example traces/logs/metrics/meter/audit), and filter intent>
---

# Managing saved views

A saved view is one Explorer query that a team reuses. SigNoz saves a view that
matches no rows, or that its Explorer can never render, without an error. The
checks below catch both before the view reaches the shared list.

If the `signoz_*` tools are unavailable, run `signoz-mcp-setup` first.

**Before you create or update a view from a Datadog saved search**, read
`references/datadog-import.md`. Its checks hold even when the user approved the
write in advance.

## Create

1. **Resolve `source`**, the Explorer the view belongs to. If the request does
   not settle it, ask: filter text alone does not identify an Explorer. Usage or
   billing views are `meter`, and "who changed what in SigNoz" is `audit`. Use a
   source without an Explorer page, such as `ai_observability`, only when the
   user names it, and say that no page lists it yet.
2. **Read `signoz://view/instructions`** before composing the spec. Read
   `signoz://view/examples` when you still need a full payload. If the client
   cannot read them, copy the shape of an existing view of the same `source`
   from `signoz_get_view`.
3. **Build the query.** Load the `signoz-generating-queries` skill and follow it
   to discover the metric and fields on the view's own source (`source: "meter"`
   or `"audit"` for those). If you cannot load it, stop and say so. A key seen
   on a metric, an alert, or another view may not exist there. If discovery
   returns no audit fields, take them from the audit section of
   `signoz://logs/query-builder-guide`. Take a PromQL or SQL envelope only
   verbatim from the user or an existing view.
4. **Check that the filter matches data.** Run the exact filter over a relative
   window: `signoz_search_traces` or `signoz_search_logs` with `limit: 1`, or
   `signoz_query_metrics` for each metric. Pass `source: "audit"` or `source:
   "meter"` for those views. Use `timeRange: "1h"`, or `"24h"` for `meter`,
   which rolls up hourly. A PromQL or SQL envelope has no filter to probe: step
   5 shows whether it returns data.

   If the check fails or cannot run, do not save. If it returns nothing, and the
   user has not already accepted an empty view in plain words, show the filter
   and the window, ask whether to save anyway, revise, or stop, and end your
   turn. "Go ahead" or "don't ask" does not accept an empty view. An unattended
   run without that acceptance does not save an empty view. For a PromQL or SQL
   envelope, apply this to the result of step 5.
5. **Run the queries you will save** with `signoz_execute_builder_query`, taking
   `start` and `end` from the Unix-ms window that step 4's result, or any call
   with `timeRange`, reports. Give each standalone builder query and formula
   result a `limit` and `order` yourself: this tool fills them in, but a saved
   view does not. Leave a PromQL or SQL envelope as it is. Copy the successful
   call's `compositeQuery.queries` unchanged into `spec.queries`. For a list
   view, choose `selectedFields` that the returned rows fill in. Save `metrics`
   and `meter` views as `panelType: "graph"` with `requestType: "time_series"`.
6. **Check `signal` and builder `source` in every `builder_query`.** A mismatch
   with the view's `source` saves and never renders.

   | View `source` | Query `signal` | Query `source` |
   |---|---|---|
   | `traces`, `logs`, `metrics` | same as the view | omit |
   | `meter` | `metrics` | `meter` |
   | `audit` | `logs` | `audit` |

7. **Preview and confirm.** Show the name, source, panel type, full filter, and
   what the check returned over which window, ask the user to confirm, and end
   your turn. An unattended run shows the preview and proceeds if the check
   passed.
8. Call `signoz_create_view`.

## Find

Call `signoz_list_views` with the `name` filter, and omit `source` unless the
user named an Explorer: one call then covers all of them. The filter matches the
machine `name`, not the title that users see. If no row is the view they mean,
list again without it, page to the end, and match on `spec.displayName` before
you say that the view does not exist.

## Update

1. Call `signoz_get_view` and edit its `data`. An update replaces the whole
   view, so keep every field the user did not mention, including `source`,
   disabled queries, PromQL or SQL envelopes, and fields you do not recognize.
2. To rename a view, change `spec.displayName`. The machine `name` cannot
   change.
3. If `spec.queries` changes, follow Create steps 2 to 6 for the new query.
4. Change `source` only when the user asks to move the view. The view then
   leaves its old Explorer, and its queries must match the table above for the
   new one.
5. Before you write, show one line per changed field, such as
   `spec.displayName: "slow-checkout" → "slow-checkout-p99"`, and say what stays
   the same. When `spec.queries` or `source` changes, also ask the user to
   confirm, and end your turn.
6. Call `signoz_update_view`.

## Delete

1. Find the view, then call `signoz_get_view` with its UUID to check that the
   name and `source` are the ones the user meant.
2. Show both, ask the user to confirm the deletion, and end your turn. The
   request that started this is not the confirmation, however emphatic it was.
   An unattended run deletes only when it was authorized in advance to make
   destructive changes to views.
3. After the confirmation, call `signoz_delete_view`.

## Report

Give the view's name, UUID, and `source`, plus the returned `webUrl` when there
is one. Add the one-line diff for an update. After listing or reading views,
offer to run a query rather than to change or delete anything. If the host
offers its own restore action after a delete, do not offer a second one.
