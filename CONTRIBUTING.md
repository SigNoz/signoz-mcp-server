# Contributing to SigNoz MCP Server

Thanks for contributing to SigNoz MCP Server.

## Development workflow

1. Fork the repository and create a feature branch.
2. Make your changes with tests where applicable.
3. Run local checks before opening a PR.
4. Open a pull request with a clear summary and validation steps.

## Releases

See [RELEASE.md](RELEASE.md). The server is listed on the
[MCP Registry](https://registry.modelcontextprotocol.io) as `io.github.SigNoz/signoz-mcp-server`;
the release workflow publishes the committed `server.json`.

## Required sync for MCP changes

If your PR adds, removes, or renames MCP tools/resources/config behavior, update docs and metadata in the same PR:

- `README.md` (tool list and parameter references)
- `manifest.json` (`tools` names/descriptions)
- Relevant files in `docs/` when user-facing behavior changes

This prevents drift between implementation, manifest metadata, and public docs.

CI fails when `README.md` misses or names a stale tool or parameter, or `manifest.json` misses a
tool name. It compares names, not meaning: a parameter named anywhere in its tool's section counts
as documented, so keep the Parameters list and descriptions current yourself.

## Review standard

Reviewers judge changes to tools, resources, prompts, results, and errors against
[docs/mcp-best-practices.md](docs/mcp-best-practices.md). Reviews cite its rule IDs
(`SUR-1`, `OUT-7`), and its section 11 says how to run a before/after prompt evaluation.

Prefer a clearer name, type, or API over a comment. If the code can't express a constraint, explain
it in 1–3 lines. `make check-comments` flags repeated names, step labels, dividers, redundant TypeScript
tags, and longer blocks in tracked Go, Python, JavaScript, TypeScript, CSS, shell, and YAML files.

## Suggested validation

Run `make ci` before pushing. It runs everything the PR gate runs except the live e2e suite, and each step is also its own target (see the `CI` section of the `Makefile`). One step, `make check-apps-browser`, draws the MCP Apps views in the Chrome installed on your machine; set `CHROME_PATH` to use another Chrome, Chromium, or chrome-headless-shell. For a quicker loop, run what is relevant for your change:

```bash
go test ./...
```

## Testing across external contracts

This server depends on external parties — it consumes the SigNoz backend / query-builder (QB) API (upstream) and produces tool outputs that MCP clients and custom agents and clients consume (downstream). Fixture-based unit tests only prove our code matches our *assumption* of those contracts; they do not catch the contract drifting out from under us (a renamed field, a changed QB response envelope, a new output shape). When you parse an upstream response or shape a tool output:

- **Pin the contract, and test against reality where you can.** Beyond fixture unit tests, add a periodic/integration test against a live instance (or a recorded real response) so upstream drift fails a test, not a user.
- **When tests can't catch it, observability must.** If a break only manifests against real data, add a metric or WARN log that fires when the contract appears violated (e.g. a passthrough that found rows but could not locate the expected field), so silent degradation is detectable in production.
- **Fail open, but never fail silent.** Pair every fail-open cross-boundary parse with a detectable signal.

## Pull request checklist

- [ ] Code/tests updated as needed
- [ ] README/docs updated for user-facing changes
- [ ] `manifest.json` updated for MCP tool metadata changes
- [ ] Validation commands and results included in PR description
