---
name: signoz-searching-docs
description: >
  Look up information in SigNoz documentation. Make sure to use this skill
  whenever the user asks "how do I", "where in the docs", "what does the
  docs say about", "find docs for", or otherwise needs reference material
  on SigNoz instrumentation, OpenTelemetry setup, self-hosted deployment,
  API endpoints, auth headers, or troubleshooting steps, even if they
  don't say the word "docs" explicitly. Docs lookup only; for actions
  inside SigNoz, the agent will pick the matching `signoz-*` action skill.
---

# Searching SigNoz docs

Answer only from official `signoz.io` docs and API reference pages that you
fetched, not from memory: page paths, header names, and setup steps change.

If the `signoz_*` tools are unavailable, use **Without the MCP tools** below.

1. **Logs first.** If the question is about collecting or sending logs, read
   [`heuristics/sending-logs.md`](./heuristics/sending-logs.md) before you
   search. It picks the collection method that fits the user's environment.
2. **Search** with `signoz_search_docs`, once per topic. Pass `section_slug`
   when the question maps to one docs section, such as `alerts` or `querying`.
   When the question has only one usable term, such as `Retention?`, send that
   term alone. If the top result is off-topic, or the slug returns nothing,
   search once more with other terms and without the slug. If that misses too, say
   that you did not find the topic in the docs.
3. **Fetch** the best match with `signoz_fetch_doc`. Pass `heading` when the
   question is about one sub-section. Fetch only a URL that a search returned,
   the logs file lists, or the user pasted. Never build a `/docs/...` path from
   memory: search even when you think you know it. One page is enough for a
   narrow question. Fetch several when it spans setup and troubleshooting, or a
   method and a language guide.
4. **Check `truncation_reason`.** `"size"` means that `content` stops early:
   fetch the same URL again with the closest entry from `available_headings`. If
   a `heading` returns only its title, its text sits under the entries that
   follow it in `available_headings`: fetch those, or the page without
   `heading`. If the part you need is still missing, say that the page you read
   is incomplete. Do not conclude that a setting does not exist.
5. **Answer** from the fetched pages, and cite the canonical URL of each page
   you used as a link. Explain the documented steps; do not carry them out in
   SigNoz.

## Without the MCP tools

GET `https://signoz.io/docs/sitemap.md`, choose the pages that answer the
question, and GET only URLs listed there, with the header
`Accept: text/markdown`. Prefer setup, troubleshooting, and API reference pages
to overviews.

## Message actions

Use a message action only when the host defines it and allows it here:
`open_docs` with the URL of the main page, and `follow_up` with one or two next
steps. Otherwise suggest a next step in plain text and write no action markup.
Never emit `apply_filter` for a docs answer: it replaces the user's current
Explorer query.
