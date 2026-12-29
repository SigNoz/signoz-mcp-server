# Check ingestion limits without retrieving credentials

1. Use the public key UUID from the request, verified metadata or Settings
   → Ingestion. Never pass a credential as an ID. Listing or reading keys
   returns their secret values to the model. Skip those tools.
2. Use `signoz_list_ingestion_limits` with `keyId` or, for a known limit
   ID, `signoz_get_ingestion_limit`. Compare `metric` with `config` for
   the same signal and window. Logs and traces use bytes, metrics use data
   points. A per-second cap can bind below the daily cap. Missing usage
   is unknown. An empty list means no configured limits on that key.
   Unavailable tools, gateway, license or permissions leave limits unverified.
3. Match the time of any suspected loss to exporter rejections or other
   drop evidence. Current usage alone cannot prove a past outage. Without
   drop evidence, report the observed gap and possible causes.
4. A cost review is read-only. For a requested change, verify the exact
   key, signal, units and window with the owner. Include the risk of lost
   telemetry when tightening a cap or higher spend when relaxing one.
   Check every service sharing the key. Use the owning IaC if managed.
5. Only for the authorized change, reuse a matching limit or use
   `signoz_create_ingestion_limit` for a missing one. Read the current
   limit before `signoz_update_ingestion_limit`. Omit unchanged windows
   and tags. Clearing one window with `null` keeps the other. Use
   `signoz_delete_ingestion_limit` only for confirmed removal of that
   entire limit. The key stays active. Verify the stored result. Reconcile
   an uncertain or committed write by reading before any further change.
