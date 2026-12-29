---
name: signoz-modifying-dashboards
description: >
  Modify or delete an existing SigNoz dashboard: add or remove panels, edit a
  panel's query, threshold, or unit, rename the dashboard, change a panel type
  (graph ↔ table ↔ value), rearrange the layout, add or edit variables, or
  update tags. Make sure to use this skill whenever the user says "add a panel
  to my dashboard", "change the query on this panel", "remove the latency
  widget", "rename my dashboard", "delete this dashboard", "update the filters",
  "rearrange the layout", "add a variable", "change panel type from graph to
  table", or otherwise asks to change something on a dashboard that already
  exists, even if they don't say "modify" or "edit" explicitly.
---

# Modifying dashboards

A dashboard is shared, and SigNoz accepts edits that quietly break it: a copied
panel with a stale filter, a removal that hits the wrong grid item, a query that
returns nothing. The steps below catch these before the write.

If the `signoz_*` tools are unavailable, run `signoz-mcp-setup` first. Do not
call the HTTP API or hand-edit dashboard JSON without them.

1. **Find the dashboard.** Use an id from the user or the context. Otherwise
   call `signoz_list_dashboards` with `filter` set to one word of the name. Read
   `signoz://dashboard/list-filter-guide` before writing a longer filter. If
   nothing comes back, list again without the filter. Page with `offset`,
   raising it by the number of rows returned, until you have seen all `total`
   dashboards; only then say that it does not exist. Built-in dashboards, such
   as the AI Observability overview, are not listed and are read-only: stop, and
   offer a separate copy through the `signoz-creating-dashboards` skill. Never
   change a team dashboard with the same title instead. To look one up, pass
   `systemName` alone to `signoz_get_dashboard`, never as the `id`. If several
   match, ask which one. If its row has `legacy: true`, stop and explain that it
   needs migration or repair first. It can still be deleted: go to step 4.

   If the user wants a new dashboard instead, load the
   `signoz-creating-dashboards` skill and follow it.

2. **Fetch it** with `signoz_get_dashboard`, even for a small patch: the ops
   need its real panel ids and grid item indices. If its `source` is not `user`
   or `readOnly` is true, stop, explain that it cannot be changed, and offer a
   copy.

3. **Plan all the changes together** against that one state, and send them as a
   single write.

4. **Confirm before anything is lost or unclear.** Ask the user to confirm, and
   end your turn, when the request:
   - deletes the dashboard. That cannot be undone, so show its name, id, and
     panels. If it cannot be fetched, as with a legacy dashboard, find its row in
     `signoz_list_dashboards` and show the name and id from there. If its `source`
     is not `user` or it is `locked`, say that it cannot be deleted, and stop.
     Call `signoz_delete_dashboard` only after the user confirms;
   - removes a panel, a variable, or a `groupBy` key, replaces a whole query, or
     changes a query's signal or aggregation (such as p99 to avg);
   - could mean more than one panel;
   - restructures sections or adds many panels at once.

   The request is not the confirmation, even with "just do it quickly". Cover the
   whole plan in one question. For anything else, such as a rename, an added
   panel, a unit, a threshold, a panel type, or a layout change, go ahead without
   asking. A new variable has its own question in step 6.

5. **Read the guides that the change needs:**
   - Any patch: `signoz://dashboard/patch-instructions`.
   - A new panel or variable, a changed panel type or query, or a layout change:
     `signoz://dashboard/instructions`,
     `signoz://dashboard/widgets-instructions`, and
     `signoz://dashboard/widgets-examples`.
   - A Query Builder query: `signoz://dashboard/query-builder-example`, plus
     `signoz://metrics-aggregation-guide`, `signoz://traces/query-builder-guide`,
     `signoz://logs/query-builder-guide`, or `signoz://ai/query-builder-guide`
     (LLM and AI-agent telemetry).
   - A PromQL query: `signoz://promql/instructions`.
   - A ClickHouse SQL query: `signoz://dashboard/clickhouse-schema-for-logs` and
     `signoz://dashboard/clickhouse-logs-example`, or the same pair for `traces`
     or `metrics`.

   If the client cannot read them, take field shapes from the
   `signoz_update_dashboard` input schema, since the patch schema omits them, and
   copy panel, grid item, and variable shapes from the fetched dashboard.

6. **Compose the ops** for `signoz_patch_dashboard`.
   - **Removals:** when one patch removes several entries from the same array,
     remove the highest index first. Each removal renumbers the entries after it,
     and a stale index drops the wrong one without an error. Leave the positions
     of the remaining panels alone; the UI closes the gap.
   - **New panel:** give it a short id such as `error-rate`. If the dashboard has
     a panel of the same kind, copy it, then compare every field that identifies
     the data with the request: aggregation, `groupBy`, `filter.expression`,
     `order`, `legend`, alias, and `signal`. A copy with one stale field saves,
     and can still return data in the dry-run. Take a new metric's name from
     `signoz_list_metrics`.
   - **Placement:** each section is its own Grid in `spec.layouts`, with its own
     title and coordinates; there is no row panel. Append the grid item to the
     section the user meant (`/spec/layouts/<n>/spec/items/-`), at `x: 0` below
     the lowest item of that Grid unless the user asked for side by side.
   - **Panel type:** first check that the new kind accepts the panel's query. The
     query `plugin` description in the `signoz_update_dashboard` input schema
     lists the rejections; pie and table panels, for example, reject PromQL. Then
     change the panel plugin and the query `kind` together (`time_series` to
     `scalar` for a table), follow the new kind's shape in
     `signoz://dashboard/widgets-examples`, and keep the query itself.
   - **Table units:** for a builder query, key `columnUnits` by the column key,
     `A` or, when the query has several aggregations, `A.avg(duration_nano)`.
     The example in the guide uses the aggregation alias, which leaves the raw
     number without an error.
   - **Limits:** set `limit` and `order` on every standalone query and formula
     result you add or change (except on a Geo Map), and leave both off the base
     queries that a formula reads. Set `disabled: true` on those base queries,
     or the chart draws them as extra series. The dry-run tool fills in a
     missing `limit` or `order`; a saved panel does not get them. Keep a limit
     that the panel sets on purpose. A limit on a formula's base query drops
     series from the result, so remove it unless it is a deliberate top N.
   - **Variable:** find the attribute with `signoz_get_field_keys` and use the key
     that this workspace reports even where a guide names another, such as
     `deployment.environment` versus `deployment.environment.name`. Unless the
     user already said which panels it filters, list the panels, ask whether it
     applies to all or some, and end your turn. Then change only those panels.
   - **Default range or refresh:** set `spec.duration` or `spec.refreshInterval`,
     and tell the user what their descriptions in the `signoz_update_dashboard`
     input schema say the UI does with them.

7. **Dry-run every query you added or changed**, including one that only gained a
   variable or a new panel type, with `signoz_execute_builder_query`. Follow
   "Dry-run a panel query" in `signoz://dashboard/widgets-instructions`. Take
   `start` and `end` from the Unix-ms window that a call with `timeRange: "1h"`
   reports: `signoz_query_dashboard_panel` on the panel you are changing, or
   `signoz_query_metrics`, `signoz_aggregate_traces`, or `signoz_aggregate_logs`
   for a new one. Send the same query, `limit`, and `order` that you will save.
   An error blocks the write: fix the query and run it again, or stop and report
   it. An unexpected empty result also blocks it, unless the user accepts that the
   data is missing.

   If the client cannot read that guide, wrap each saved query `spec` unchanged
   in an envelope `type` from the update schema (`builder_query`,
   `builder_ai_query`, `builder_formula`, `builder_trace_operator`, `promql`,
   `clickhouse_sql`), turn the entries of a `signoz/CompositeQuery` into sibling
   envelopes, and set `requestType` to the panel query's `kind`. In ClickHouse
   SQL, keep `$variable` unquoted and bind a value in `query.variables`: a
   hand-written literal hides a broken template. In the other query types,
   replace `$variable` with a real value, in the dry-run copy only.

8. **Write** with one `signoz_patch_dashboard` call. If most of the dashboard
   changes, or that tool is unavailable, read `signoz://dashboard/examples` and
   send the full state, with only the fields that its schema accepts, through
   `signoz_update_dashboard` instead.

   If a write times out or its outcome is unclear, fetch the dashboard again and
   rebuild the write from that state with only the changes that are missing. The
   first write may be saved, and repeating an indexed `remove` would delete
   something else. Never resend a rejected payload unchanged. Try an approach at
   most twice, then change it: copy an existing panel instead of composing one,
   or split the patch, keeping a panel and its grid item together. If two
   approaches fail, stop and give the user the ops and the error text.

9. **Report** what changed, with the `webUrl`, and offer further changes.
