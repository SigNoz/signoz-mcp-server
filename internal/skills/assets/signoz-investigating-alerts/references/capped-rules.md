# Rules that cap their groups

SigNoz ranks a query's groups over the whole requested window and drops those
outside the top N. A rule whose grouped query carries `limit` and `order`
therefore never evaluated the dropped groups, and a run over a different window
ranks them differently.

1. **Replay what the rule evaluated.** Besides the one-hour run in Tier 1, run
   the stored queries unchanged, with `limit` and `order`, over
   `[start - delay, fire_start - delay]`. Round both bounds down to the minute.
   - `start` is `fire_start - evalWindow`, or the schedule's last reset for a
     cumulative rule.
   - `delay` is the ruler's evaluation delay, 2 minutes (120,000 ms) by default.
2. **Treat the result as an estimate.** Late data or a different delay can
   change the ranking. The fingerprints in the alert history show which groups
   fired.
3. **If a formula input carries the limit, compare without it.** SigNoz applies
   an input's limit before the formula runs, so inputs ranked separately can
   hide the group that should have fired. Run the fire and baseline windows
   again with `limit` and `order` removed from the inputs, before you rule out
   any group. To find the inputs, read every formula expression, including
   formulas with `disabled: true`, and follow formulas that reference other
   formulas down to their `builder_query` entries.
4. **Report the cap as a finding.** A breaching group outside the top N was never
   evaluated, and a `below` rule ordered descending can miss every breaching
   series. Recommend removing `limit` and `order` unless top N was the intent.
