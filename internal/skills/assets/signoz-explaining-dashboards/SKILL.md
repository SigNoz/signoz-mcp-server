---
name: signoz-explaining-dashboards
description: >
  Explain what an existing SigNoz dashboard shows in plain operational language:
  the panels, queries, variables, and what to watch for on each. Make sure to
  use this skill whenever the user asks "explain this dashboard", "what does my
  [X] dashboard show", "walk me through the panels", "show this saved panel",
  "explain the built-in AI overview", "what should I watch for on this
  dashboard", or "help me understand this dashboard", or otherwise asks for an
  interpretation of a dashboard's contents, even if they don't say "explain"
  explicitly. Also use it when someone is onboarding to a service and wants to
  understand what its existing observability looks like.
---

# Explaining a dashboard

A dashboard's title says little about what its queries measure. Read the saved
definition, then explain it to someone who has to act on it.

If the `signoz_*` tools are unavailable, run `signoz-mcp-setup` first.

This skill explains definitions. Do not run a panel's query unless the user asks
for current data. If the user wants to change the dashboard, load the
`signoz-modifying-dashboards` skill and follow it.

**When the user only wants to see a panel or its values**, run it with
`signoz_query_dashboard_panel` and skip steps 2 to 4. Pass the panel's key, or a
title that only one panel has, with the window and variable values the user
gave, and keep the saved defaults for the rest. Ask when a variable needs a
value that you do not have, and never drop its filter. Report the values and
stop. If the tool or the panel kind is not supported, read the saved query and
run it only when you can bind the same variables.

## 1. Find the dashboard

Skip this step when you already have the dashboard id. Otherwise call
`signoz_list_dashboards` with a word from the name as `filter`, match on
`spec.display.name`, and use the `id` of that row. `signoz_get_dashboard` does
not accept a dashboard name.

- If several dashboards match, list them with their IDs, ask which one to explain,
  and end your turn.
- If the filtered list is empty, list again without the filter, from offset 0.
- Before you say that a dashboard does not exist, page with `offset` until you
  have seen all `total` dashboards. Raise `offset` by the number of rows each
  page returned, not by `limit`: a page can hold fewer rows than you asked for.
- A built-in dashboard, such as the AI Observability overview, is not in the
  list. Pass `systemName` alone (`ai-o11y-overview`) in place of an id, and
  never use a team dashboard with the same title instead. If you do not know the
  name, ask for it. If the tool has no `systemName` parameter, say so and stop.
- If the row has `legacy: true`, stop and say that the dashboard needs migration
  or repair before it can be read.

## 2. Read the definition and its guides

1. Call `signoz_get_dashboard`. Never explain a dashboard from its title or its
   list row.
2. Read `signoz://dashboard/widgets-instructions`. Take what each panel kind,
   stack mode, and threshold draws from this guide, not from memory.
3. If the dashboard has variables or more than one Grid, read
   `signoz://dashboard/instructions`.
4. If a query's JSON does not tell you what it computes, read the guide for it:
   - `signoz/BuilderQuery`: `signoz://traces/query-builder-guide`,
     `signoz://logs/query-builder-guide`, or `signoz://metrics-aggregation-guide`
   - `signoz/AIBuilderQuery`: `signoz://ai/query-builder-guide`
   - PromQL: `signoz://promql/instructions`
   - ClickHouse SQL: `signoz://dashboard/clickhouse-schema-for-logs`,
     `signoz://dashboard/clickhouse-schema-for-traces`, or
     `signoz://dashboard/clickhouse-schema-for-metrics`

If the client cannot read these resources, use the field descriptions in the
input schema of `signoz_create_dashboard`.

## 3. Write the explanation

Follow the order below. Some hosts strip headers, bold, and emoji, so write
sentences that still read correctly without them. Translate queries into plain
language, and show query JSON only when the user asks for it. When you name the
kind of a variable or panel, say it in plain words and add the stored kind once,
as in "a list of raw rows (`signoz/ListPanel`)".

1. **Bottom line.** In one or two sentences, say what the dashboard is for and
   name the most important problem or gap you found. If you checked the
   structure and found no problem, say so. If you did not check it, give only
   the purpose.
2. **Overview.** Say what the dashboard monitors and which signals it reads.
3. **Variables.** For each one, say what it filters and what kind of control it
   is. For a list, also say where its choices come from, whether it takes
   several values, and whether it offers ALL; a text variable has none of these.
   Then name the panels that ignore the variable, because changing it does not
   change them. Before you say that a panel ignores it, search every query for
   `$name`, including each member of a composite and the text of PromQL and SQL,
   which can also write `{{name}}`, `[[name]]`, or `{{.name}}`.
4. **Panels.** Walk the Grids of `spec.layouts` in order, introduce each by its
   title, and follow its items by `y`, then `x`. If there is one untitled Grid,
   keep that order and group the panels by theme. For each panel, give its
   title, kind, and unit, what its query measures, and what to watch for.
   - Tie what to watch for to the metric that the panel queries. Say what
     healthy looks like and which pattern means trouble, as in "sustained usage
     above 80% means ...", not "watch if it is high".
   - A traces `count()` or `rate()` counts spans. Call it requests only when the
     filter includes `isEntryPoint = true OR isRoot = true`, and never call it a
     count of traces.
5. **Structural problems.** Check for each of these and report what you find:
   - A `signoz/CompositeQuery` whose members are all disabled, which draws
     nothing. Disabled inputs under an enabled formula are normal, and so is a
     `signoz/TextPanel` without a query.
   - A panel in `spec.panels` that no Grid item places. SigNoz accepts it and
     does not show it, so call it hidden, not invalid.
   - A variable that no panel or other variable's query uses.
   - A panel that needs a threshold and has none, such as utilization.
   - A counter shown without a rate or increase, which only climbs.
   - A step interval wide enough to hide spikes.
   - A `groupBy` that produces more series than the chart can show.
6. **Coverage gaps.** Suggest panels for important areas that are missing, only
   within the technology that the dashboard covers.

If the user asked only about the panels, leave out parts 5 and 6 unless
something there stands out.

## 4. Offer next steps

Offer up to three follow-ups that come from what you found, such as running one
panel with `signoz_query_dashboard_panel`, adding a panel for a gap, or creating
an alert on a threshold. Offer fewer when fewer fit. Offer none when the user
only wanted to know what the dashboard is.
