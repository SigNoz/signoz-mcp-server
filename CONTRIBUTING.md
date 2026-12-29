# Contributing to SigNoz MCP Server

Thanks for contributing to SigNoz MCP Server.

## Development workflow

1. Fork the repository and create a feature branch.
2. Make your changes with tests where applicable.
3. Run local checks before opening a PR.
4. Check what will become public and open a pull request using the [template](.github/pull_request_template.md).

## Before you push or post

This repository is public. Keep customer PII, customer and workspace identifiers, credentials,
and sensitive internal service details out of it. This includes names, email addresses, tenant
URLs, internal service names, hosts, cluster IDs, deployment details and production usage figures.
Never paste customer messages, real user prompts, production queries, logs or traces.

**Public documentation.** Describe supported behavior and the steps users need to connect or
self-host safely. Keep authentication internals, sensitive security controls, and private deployment
details out of public docs. If a design decision depends on those details, state the guarantee
and what a user would observe if it broke. Keep internal runbooks in private documentation.
Apply the same check to diagrams, examples, screenshots and link targets.

- **Before pushing**, review the branch name and each outgoing commit's message and patch.
  Check code comments, fixtures, examples, generated files and docs. A later deletion leaves
  the original in history.
- **Before posting**, review PR titles and descriptions, issues, discussions, review comments,
  screenshots, recordings, attachments and linked artifacts. Open each link and inspect the
  original, including unlisted Gists. Recheck the final squash message before merging. GitHub
  copies the PR body into it by default.
- Use synthetic data such as `alice@example.com` and `checkout.example.com`. If a recording is
  essential, redact it irreversibly before uploading and verify the exported copy. Keep private
  evidence in the restricted issue. Report exposures [privately](SECURITY.md).

## Commits and pull requests

- Use Conventional Commits for the PR title and commits. Mark breaking changes with `!`.
  Omit the commit body when the subject suffices. Otherwise explain the decision briefly.
- Keep one concern per PR. Use only the template headings that apply and remove the placeholder
  comments. In a few bullets, explain the problem, what changed and how you verified it. Skip
  boilerplate, a replay of the diff and details of conversations with an agent. Update the
  description when the change evolves.
- Link public follow-ups to their tickets. Put `Closes owner/repo#123` only in the PR description
  for issues the change resolves. Keep private ticket links and details out of public text.
  Include breaking changes and migration steps under Additional Information.
- Make review fixes in new commits. Merge `main` into a published branch to update it. Reserve
  rebases for stacked PRs. Fix generated output at its source and regenerate it in the same PR.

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

- **Pin the contract.** Test against a live SigNoz instance with synthetic data or use a sanitized recording that preserves the upstream response shape.
- **When tests can't catch it, observability must.** If a break only manifests against real data, add a metric or WARN log that fires when the contract appears violated (e.g. a passthrough that found rows but could not locate the expected field), so silent degradation is detectable in production.
- **Fail open, but never fail silent.** Pair every fail-open cross-boundary parse with a detectable signal.

## Pull request checklist

- [ ] Checked every outgoing commit, public message, attachment and link for sensitive data
- [ ] Code/tests updated as needed
- [ ] README/docs updated for user-facing changes
- [ ] `manifest.json` updated for MCP tool metadata changes
- [ ] Validation commands and results included in PR description
