# Contributing to SigNoz MCP Server

Thanks for contributing to SigNoz MCP Server.

## Development workflow

1. Fork the repository and create a feature branch.
2. Make your changes with tests.
3. Run `make ci`. It runs every code check CI runs except the live e2e suite, and each check is also its
   own target in the `CI` section of the `Makefile`. For a quick loop, run `go test ./...`.
4. Open a pull request with a conventional-commit title (`fix(alerts): ...`) and a body that says
   the problem, the fix, and how you verified it.

The checks fail when `README.md` drifts from the registered tool and parameter names,
`manifest.json` from the tool names, or the wire catalog or the guardrail inventory from the code,
and print what to update. They compare names, not meaning, so update the README and manifest
descriptions in the same PR when behavior changes. `CLAUDE.md` lists the review rules no check can
enforce. Tests that run against a live SigNoz are in `tests/` (see
[tests/README.md](tests/README.md)).

Reviewers judge changes to tools, resources, prompts, results, and errors against
[docs/mcp-best-practices.md](docs/mcp-best-practices.md). Plans and reviews cite its rule IDs
(`SUR-1`, `OUT-7`), and its section 11 says how to run a before/after prompt evaluation.

## Releases

See [RELEASE.md](RELEASE.md). The server is listed on the
[MCP Registry](https://registry.modelcontextprotocol.io) as `io.github.SigNoz/signoz-mcp-server`;
the release workflow publishes the committed `server.json`.
