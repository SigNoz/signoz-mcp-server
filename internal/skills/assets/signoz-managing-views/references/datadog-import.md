# Importing a Datadog saved search

These checks apply on top of the Create and Update steps, even for a single view
and even when the user approved the write in advance. Keep any tighter limit that
the caller set.

1. **Verify every selector.** Check each field and value on the destination
   signal, and keep every predicate of the source. If one is missing, unresolved,
   or cannot be sampled, stop before the write and return the proposed filter with
   the missing evidence. A guessed attribute prefix, a broader search, or a warning
   after the save does not replace a missing field.
2. **For logs and traces, decide in this order:**
   1. If the user forbids reading individual records, stay in preview. Run neither
      a sample search nor a raw builder query. An aggregate count does not clear
      the write.
   2. Otherwise `signoz_search_logs` or `signoz_search_traces` with `limit: 1`
      must succeed on the exact filter you will save. After a timeout or an error,
      stay in preview: a builder result does not replace this check.
   3. Only a successful search with zero matches can use the empty-view exception
      in Create step 4. Permission to save an empty view never overrides the
      checks above.
3. **Compare after the write.** Check the saved source, filters, and grouping
   against the preview, with `signoz_get_view` if the response is incomplete.
4. **Hand over the evidence.** In a full migration, return it to the coordinator in
   one batch. For a standalone import, load the
   `signoz-verifying-datadog-migration` skill and follow it for the final check
   before you reply; only the reporter it assigns may submit feedback. If it is not
   installed, use the same-agent fallback in step 6 of
   `signoz-migrating-from-datadog`. A held write or an accepted empty view is not
   evidence of a defect.
