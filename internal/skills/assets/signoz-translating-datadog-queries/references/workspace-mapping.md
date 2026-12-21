# Workspace mapping memory

`name-mapping.md` lists names that *usually* match. This file records what
**this** workspace actually holds, so each name is resolved once per migration
instead of once per query.

## Where it lives

`mapping/datadog-signoz-mapping.json` in the working directory. If there is no
file system (for example a chat client), keep the same entries in the
conversation and print them at the end so the user can save them.

## Read it first, write it after

1. Before resolving any name, read the file if it exists.
2. An entry with `status: confirmed` or `decided-by-user` can be used without
   another discovery call, unless the dry run fails on it.
3. After a discovery call confirms a name, add or update the entry with the
   evidence.
4. If a dry run fails or returns no data on a mapped name, set
   `status: stale` and resolve it again. Never delete an entry the user
   decided. Ask instead.
5. Never write an entry without evidence from a tool call in this run, or a
   user decision.

## Format

```json
{
  "version": 1,
  "workspace": "<SigNoz URL or name>",
  "updated": "2026-12-07T13:00:00Z",
  "entries": [
    {
      "kind": "tag-key",
      "datadog": "env",
      "signal": "metrics",
      "scope": "*",
      "signoz": {"name": "deployment.environment.name", "context": "resource"},
      "also": [{"name": "deployment.environment", "context": "resource", "note": "older services"}],
      "status": "confirmed",
      "evidence": "signoz_get_field_keys metrics resource → both keys; values 'prod' in each",
      "at": "2026-12-07T13:00:00Z"
    },
    {
      "kind": "metric",
      "datadog": "system.cpu.user",
      "signal": "metrics",
      "signoz": {"name": "system.cpu.time", "type": "Sum", "temporality": "Cumulative",
                 "monotonic": true, "unit": "s"},
      "transform": {"filter": "state = 'user'", "aggregation": "rate", "scale": "×100 per core"},
      "status": "confirmed",
      "evidence": "signoz_list_metrics search 'cpu' → system.cpu.time; field values state=user",
      "at": "2026-12-07T13:00:00Z"
    },
    {
      "kind": "tag-value",
      "datadog": "service:checkout",
      "signal": "traces",
      "signoz": {"name": "service.name", "context": "resource", "value": "checkout"},
      "status": "confirmed",
      "evidence": "signoz_get_field_values traces service.name → checkout",
      "at": "2026-12-07T13:00:00Z"
    }
  ]
}
```

Fields:

| Field | Values |
|---|---|
| `kind` | `metric`, `tag-key`, `tag-value` |
| `datadog` | The name as it appears in the Datadog query |
| `signal` | `metrics`, `traces`, `logs`. A tag key resolves differently per signal. Keep one entry per signal |
| `scope` | `*`, or the metric name for a tag that only resolves that way on one metric |
| `signoz` | Name, field context, and for metrics the type, temporality, monotonicity and unit |
| `also` | Other keys that hold the same thing (old and new conventions). The filter must cover all of them |
| `transform` | Attribute filter, aggregation, or unit scaling needed to reproduce the Datadog value |
| `status` | `confirmed`, `ambiguous` (several candidates; list them in `also`), `missing` (searched, not found), `stale`, `decided-by-user` |
| `evidence` | The tool call and what it returned, in one line |

`missing` entries matter: they stop later queries in the same migration from
searching again, and they feed the migration report. At the start of the next
migration, search for each one once more, and update the entry when writes
are in scope.
