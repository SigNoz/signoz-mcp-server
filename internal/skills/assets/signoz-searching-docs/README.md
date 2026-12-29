# signoz-searching-docs

Agent skill for answering SigNoz questions with official documentation from [signoz.io/docs](https://signoz.io/docs).

This skill ships inside the official `signoz` Claude plugin and the shared `skills.sh` package.

## How it works

1. **Docs fetch**: prefers the SigNoz MCP server tools (`signoz_search_docs`, `signoz_fetch_doc`) when available, and falls back to direct HTTP fetch with `Accept: text/markdown` (which SigNoz docs support natively) so the agent gets clean markdown instead of scraping HTML.
2. **Domain heuristics**: decision trees route the user to the right guide before fetching docs, which avoids jumping to a random page without understanding the setup.

## Structure

```
plugins/signoz/skills/signoz-searching-docs/
├── SKILL.md              # Entry point: search, fetch, and answer steps, with the HTTP fallback
├── README.md
└── heuristics/
    └── sending-logs.md   # Log collection method decision tree
```

## Adding a heuristic

1. Create a new file in `heuristics/` (e.g., `sending-traces.md`)
2. Follow the pattern: what decides the choice → decision table → gotchas
3. Name the file in the first step of `SKILL.md`, with the kind of question that needs it

## Planned heuristics

- **Sending Traces**: language selection, auto vs manual instrumentation
- **Sending Metrics**: application metrics vs infrastructure vs Prometheus
- **Troubleshooting**: data not showing up, collector issues, common errors
