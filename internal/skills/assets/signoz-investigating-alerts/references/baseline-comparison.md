# Baseline comparison

How to compare each Tier 2 signal in the fire window with a baseline window.

## Windows

- **Fire window**: 5 minutes before the fire start to 5 minutes after its end.
  The padding catches the lead-in and the recovery.
- **Baseline window**: the same window 24 hours (86,400,000 ms) earlier.
- For a fire longer than 4 hours, use the median of the same time of day over
  the previous 7 days, so that one bad day does not skew the baseline.
- If the fire falls in a known unusual time, such as a deploy or a weekly job,
  say so and continue.

## Requests

Send the same request for both windows and change only `start` and `end`. The
step, filter, `groupBy`, `limit`, and `orderBy` must match, or the two results
can hold different groups.

## Delta

```text
delta_pct = (fire_value - baseline_value) / max(baseline_value, epsilon) * 100
```

- `fire_value` is the peak of the fire window for an `above` rule (stored `op`
  "1") and the trough for a `below` rule (stored `op` "2"). A peak hides a drop,
  so for throughput compute both and use the larger change. Leave out steps
  marked `partial: true`.
- `baseline_value` is the mean of the baseline steps in either case.
- `epsilon` is the larger of 1% of the baseline and a small floor that suits the
  signal. It keeps a signal that idles at 0, such as an error rate, from
  dividing by zero.
- Beyond ±10,000%, show the absolute values instead of the ratio.

Name each statistic for what it is. The peak of a per-step p99 series is the
highest step's p99, and the mean of the series is a mean of step p99s. Neither
is the p99 of the window.

Report each signal with its step, both values, the delta, and a query the user
can run again:

```text
- p99 latency, peak 1m step: 4.1s vs 320ms baseline mean of 1m steps (+1180%)
  query: signoz_aggregate_traces, p99(duration_nano), service.name = 'checkout'
         entry spans, 60s steps, 14:27-14:45 UTC vs the same window 24h earlier
```

## When the baseline is unusable

- The same rule also fired in the baseline window, according to its history: use
  the 7-day median, or a window the user confirms was healthy.
- The service was deployed between the baseline window and the fire, so the
  baseline shows the older version: say so, because the deploy itself can explain
  a change.

One prior day says nothing about weekly patterns. If the user asks whether a
value is normal for, say, a Friday afternoon, say so and suggest an anomaly
alert, which `signoz-creating-alerts` can build.
