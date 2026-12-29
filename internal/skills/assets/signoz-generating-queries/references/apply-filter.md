# Attaching an `apply_filter` action

`apply_filter` replaces the query in the user's Explorer. Attach it to the final
message, in the host's format, only when the user wants a query to run there.
Leave it out for audit queries and for questions that the answer already settles.

- Copy the whole v5 `query` object from a `signoz_execute_builder_query` call
  that succeeded in this turn, including `schemaVersion: "v1"`, `start`, `end`,
  `requestType`, and `compositeQuery`. Never rebuild it by hand: an invented
  payload resets the Explorer.
- It must contain a `builder_query`, and the action's signal (`metrics`, `logs`,
  or `traces`) must match it. A Cost Meter query keeps `signal: "metrics"` and
  `source: "meter"`.
- If you answered with a simpler tool, run the same query once through
  `signoz_execute_builder_query` with a small `limit`, or leave the action out.
