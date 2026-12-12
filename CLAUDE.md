# CLAUDE.md

Go MCP server that gives MCP clients SigNoz metrics, logs, traces, alerts, dashboards, saved views,
notification channels, and docs over stdio and stateless streamable HTTP. It calls SigNoz through a
client generated from the pinned SigNoz OpenAPI spec. MCP clients, SigNoz/agent-skills, and custom
agents parse its tool names, schemas, results, error codes, and `signoz://` resources, so each of
those is a contract.

## Commands

- `make ci` before pushing: every code check CI runs except e2e. Needs Node, uv, goimports
  (`make install-goimports`), and GNU `timeout` (macOS: `brew install coreutils`).
  Each step is its own target; failures say what to fix.
- One test: `go test ./internal/handler/tools -run TestName -count=1`. Rewrite formatting:
  `make fmt goimports`.
- `make test-e2e` runs `tests/e2e` against an ephemeral SigNoz (needs Docker and `foundryctl`).
- Generated, never hand-edited: `internal/apiclient/`, `internal/handler/tools/schemas/*.json`,
  and `pkg/*/examples.generated.md` (`make gen`), and `internal/docs/assets/` (`make docs-index`).
- `make plan SLUG=<slug>` starts the plan a non-trivial or multi-session change needs.

## What the checks cannot catch

Contracts
- Breaking changes (removing or renaming a tool, parameter, resource, or error code; narrowing a
  type; making a parameter required; changing an annotation or a parsed result shape) need a
  compatibility path and a migration note in the PR body, and `!` in the title. A retired input
  gets a coded validation error that names its replacement.
- Say in the PR whether SigNoz/agent-skills needs a companion change: yes when what the skills
  teach changes (a tool or parameter name, a payload shape, documented behavior); no for additive
  or internal changes.
- Expose only what the SigNoz UI can render; an agent can save a query into a dashboard or view.
- A parameter reuses the name other tools give its meaning: `filter` for an expression,
  `searchText` for plain text, `limit` for a page size. The vocabulary guardrail rejects an
  unlisted name but can't tell a synonym from a new meaning; add one only for a new meaning.
- A rule that prevents a wrong answer or failed call goes on the tool or parameter it applies to,
  not only in a `signoz://` resource. Never silently replace an invalid value with a default;
  reject it with a coded error that names the field and the accepted forms.
- When a description, note, error text, or server instruction changes what agents do, compare
  before and after with direct, indirect, and negative prompts and put the results in the PR, or
  say why you skipped it.

Upstream
- Fail open, never fail silent: pair every lenient parse of a SigNoz response with a WARN log or
  metric that fires when the response breaks the contract.
- SigNoz 401 and 403 propagate through `upstreamError`; never fold them into per-item results.
- Behavior that depends on real SigNoz gets an e2e test in `tests/e2e/tests/`.
- Live-SigNoz verification runs in a subagent that deletes everything it creates, never prints
  credentials, and reports which fields round-tripped.

Tests
- Prefer construction to detection: derive, import, or generate a copy instead of testing it.
- Assert what a client observes (results, coded errors, structured content, the upstream request)
  through the registered tool or real client: the happy path and the most important failure
  path. A bare `!IsError` asserts nothing; don't pin counts, constants, call order, or a
  hand-rebuilt copy of the artifact under test.
- Extend the test that covers a behavior before adding one; name tests after the behavior.
- In `internal/mcp-server/testdata/wire-catalog/`, edit only the entries your change alters.

Code and PRs
- Mark undeclared argument keys a handler reads or forwards with `markArgumentsHandled`.
- `log/slog` with data in attributes; never log credentials, `Authorization`, or tokens.
- Don't weaken a guardrail to pass CI; explain an intended relaxation in the PR.
- One concern per PR. Body: the problem, the fix, how you verified it, then the model and harness.
  Mark the plan `Done` with its outcome before the PR leaves draft. Current code beats plans.
