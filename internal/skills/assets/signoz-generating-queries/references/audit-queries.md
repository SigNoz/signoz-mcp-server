# SigNoz audit events

An audit event records who created, updated, deleted, attached, or detached a
SigNoz object, and whether it succeeded. Reads are not recorded. An event names
the object by kind and id, never by its name.

1. **Check the input schema** of `signoz_search_logs` or
   `signoz_aggregate_logs`. If neither lists a `source` parameter that allows
   `"audit"`, tell the user that the connected MCP server cannot query audit
   events yet and that a self-hosted server needs an upgrade, then stop. Such a
   server ignores `source` and returns application logs, which would read as
   changes that never happened.
2. **Read the audit section of `signoz://logs/query-builder-guide`** for the
   fields, their values, and filter examples. `signoz_get_field_keys` and
   `signoz_get_field_values` with `signal: "logs"` and `source: "audit"` return
   the ones this workspace has. If the client cannot read it, use
   `signoz.principal.email` (who), `signoz.audit.verb` (`create`, `update`,
   `delete`, `attach`, `detach`), `signoz.audit.outcome` (`success`, `failure`),
   `signoz.resource.kind` (`dashboard`, `rule` for an alert rule, `saved-view`,
   `notification-channel`, `user`, `role`, `serviceaccount`), and
   `signoz.resource.id`.
3. **Query with `source: "audit"` on every call.** Without it the same filter
   reads application logs. Filter on the named fields: `searchText` finds only
   words in the event body, and SigNoz rejects `search()` and wider scopes.
   - For specific changes, use `signoz_search_logs`, filtered on kind and verb.
   - For an object the user names, first look up its id with the tool that lists
     that kind, such as `signoz_list_dashboards`, `signoz_list_alert_rules`,
     `signoz_list_views`, or `signoz_list_notification_channels`, and filter on
     `signoz.resource.id`. If the object was deleted, or no tool lists its kind,
     return the changes of that kind with their ids and say that the event does
     not record the name.
   - For counts and rankings, use `signoz_aggregate_logs`. A count includes
     failed attempts: filter on `signoz.audit.outcome = 'success'`, or group by
     the outcome to report both.
   - An attach or detach can write one row for each of its two objects. Filter
     on `signoz.resource.kind` before you count them.
4. **Report.** Quote `body.message`, which already reads as a sentence. Report a
   failed attempt as an attempt, apart from the changes that applied. Never emit
   `apply_filter`: it takes only metrics, logs, and traces.

## Empty results

An empty result does not show that nobody made a change. Run
`signoz_aggregate_logs` once with `source: "audit"`, `aggregations: "count()"`,
and `timeRange: "30d"`:

- **Zero:** say "I found no audit events in this workspace for the last 30 days.
  Either no one created, changed, or deleted anything in that time, or this
  SigNoz does not record audit events where I can query them: it is too old,
  audit logging is not enabled, or it has no active license." Do not state any
  of these causes as fact.
- **Above zero:** no recorded change matched the filter in the requested window.
