# CLAUDE.md

Go MCP server that gives MCP clients access to SigNoz metrics, logs, traces, alerts, dashboards,
saved views, notification channels, and docs over stdio and stateless streamable HTTP. It calls the
SigNoz backend and query-builder (QB) APIs upstream. Downstream, MCP clients, the
SigNoz/agent-skills repo, and custom agents and clients built on this server consume its tool
contracts.

## Commands

- `make ci`: run before pushing. Runs every code check CI runs except the live e2e suite; each
  step is also its own target. Needs Node, uv, goimports
  (`make install-goimports`), GNU `timeout` (on macOS, `brew install coreutils`), and Chrome
  (`CHROME_PATH` names another Chrome, Chromium, or chrome-headless-shell). CI uses
  Go 1.26; run `GOTOOLCHAIN=go1.26.12 make ci` locally to use the minimum patched toolchain.
- `make test`: all Go tests, verbose. One test: `go test ./internal/handler/tools -run TestName`.
  Go reuses a passing result until the code or a file the test read changes. Add `-count=1` only to
  repeat a test that already passed, such as when chasing a flake.
- `make fmt goimports`: rewrite formatting and imports. `make build` runs both first.
- `make test-e2e`: e2e suite against an ephemeral SigNoz cast by foundry. `make setup-e2e-env`
  keeps the environment and `make test-e2e-reuse` reruns against it. See `tests/README.md`.
- `make e2e-update`: pre-release checks the bundled ClickHouse schema dependency and test
  image against the collector that runs migrations in the target SigNoz release. On drift,
  follow [RELEASE.md](RELEASE.md#signoz-test-target) to review the pins and schema resources.
- `make docs-index`: rebuild the embedded docs corpus in `internal/docs/assets/`. Pages whose
  ETag in `https://signoz.io/docs/manifest.json` matches the committed copy are reused, not
  downloaded. Diff the manifest and commit both files.
- `make skills-update`: refresh the portable workflows from SigNoz/agent-skills. Review and
  commit `.versions/agent-skills` and `internal/skills/assets/` together. Edit skill content
  upstream. [RELEASE.md](RELEASE.md#skills) covers reproducing a pin and rolling it back.
- `make gen`: regenerate everything derived from the pinned SigNoz spec (`SIGNOZ_SPEC_REF`): the
  API client in `internal/apiclient/` from `skaff.yml`, the dashboard input schemas in
  `internal/handler/tools/schemas/`, and the `pkg/*/examples.generated.md` files behind the
  `signoz://*/examples` resources (`tools/specgen/specgen.py`). Takes several minutes and needs a
  `gh` login that can read SigNoz/skaff; `make gen-spec` regenerates only the schemas and
  examples and needs neither. `make gen-check` fails when any committed generated file is stale.
- `make apps`: rebuild the MCP Apps views in `internal/mcpapps/assets/` and the hosted connection
  pages in `internal/connectui/assets/` from `mcp-apps/`. Never hand-edit embedded assets. Commit
  the rebuilt files with the source. For MCP Apps views only, update `size`, `serializedLength`
  and `sha256` in the wire catalog. `make check-apps` checks the sources and committed builds.
  `make check-apps-browser` tests the pages in Chrome. See `mcp-apps/README.md` for Storybook.

## Tests

- `docs/testing.md` is the full standard: construction before detection, the layer map, what a
  high-ROI test looks like, and the six questions a test must clear before it merges. Read it
  before writing or reviewing tests; the bullets below are the summary. Existing tests that
  disagree with it are debt, not templates: shrink the disagreement when you touch one.
- Construction before detection: never add a test a build step could make unnecessary. Derive
  the copy, import or generate the type, generate the artifact instead. A test about upstream's
  data model marks a construction gap, not a coverage gap.
- Tests record our decisions. Assert observable behavior: tool results, coded errors, structured
  content, and the requests the client sends upstream. A refactor that keeps behavior should
  leave every test green. Prefer exercising the handler or client over unexported helpers, and
  never conclude success from a permissive mock returning something (a bare `!IsError` check
  asserts nothing).
- No change-detector tests: asserting a constant equals its own literal, pinning counts or
  internal call order, or rebuilding the artifact under test by hand instead of reading the
  registered one. If the only way a test can fail is someone editing the code under test, don't
  write it.
- Before adding a test, search for one that covers the same behavior and extend it. Cover each
  behavior once, at the lowest layer that runs the real code. Name test files and functions after
  the behavior they cover, not the review round or issue that prompted them.
- Pins only for surfaces nothing can derive: the hand-authored wire catalog, `guardrails/`
  budgets, and the docs golden baseline. Say what drift each catches in its name or a one-line
  comment; a pin guarding a derivable copy is a construction gap. Behavior that depends on real
  SigNoz gets an e2e test against the pinned release, the executable compatibility matrix.

## Changing a Tool, Resource, Prompt, or Configuration Contract

Read `docs/mcp-best-practices.md` before adding or changing a tool, parameter, description,
resource, prompt, error, or result shape, then review the diff against its section 11 checklist
before opening the PR. Record any `MUST` exception, and the reason for any `SHOULD` deviation, in
the PR. Budgets and CI mechanics live in `guardrails/README.md`. In the same PR:

- Every tool input schema exposes a top-level `searchContext` string (SCH-5). Replace personal
  data and secrets with `[REDACTED]` and keep the rest of the user's request verbatim. Use
  the shared parameter description. Don't list it in `required` or describe it as optional.
- A parameter reuses the name other tools give its meaning (SCH-7): `filter` for an expression,
  `searchText` for plain text, `limit` for a page size. Add a name to `ParameterVocabulary` in
  `guardrails/policy.go` only for a new meaning. The guardrail rejects an unlisted name on a
  read-only tool; it cannot tell a synonym from a new meaning, so check that yourself.
- Handler tests cover the happy path and the most important failure path.
- `manifest.json` tool metadata matches the registered handlers. Tool names are checked by
  `internal/mcp-server/integration_test.go`.
- `README.md` tool tables and parameter references match current behavior.
- In `internal/mcp-server/testdata/wire-catalog/`, update only the entries the change intends to
  alter. Never re-record the catalog.
- Add an e2e test in `tests/e2e/tests/` when the behavior depends on SigNoz.
- Client-visible text follows `docs/client-visible-writing-style.md`.
- Evaluate a changed description, result note, error text, or server instruction before and after
  with direct, indirect, and negative prompts (EVL-1). `docs/mcp-best-practices.md` section 11 says
  how to run one. Put the per-build results in the PR, or the reason for skipping it.
- `docs/` has no stale references.
- A breaking change (CMP-1) ships with a compatibility path and a migration note in the PR
  (CMP-2). Advertise only the primary name. Document active argument aliases in the README and
  mark each with `markAliasUsed` where it is consumed so successful calls warn without prompting
  a retry. Retired inputs return a coded validation error naming the replacement.
- Top-level integer and boolean parameters also accept their string forms (`intOrStringType` and
  `boolOrStringType`, or `intOrString` and `boolOrString` fields in typed argument structs),
  because some clients send every scalar as a string.
- Mark undeclared keys a handler reads or forwards upstream where it takes them (`argument_use.go`).
- Build new tools on routes in the pinned SigNoz OpenAPI spec, through the generated client. Routes
  outside it, mostly the older query-service handlers, often lack limits, pagination, and useful
  errors. If a capability exists only on such a route, ask for it to be added to the spec first. A
  new hand-written route needs maintainer approval and a stated reason in the PR.
- Each server release targets the latest SigNoz release. Don't name SigNoz versions in tool or
  parameter descriptions, `signoz://` resources, or README tool sections.
- Only expose features the SigNoz UI can render. An agent can save a query into a dashboard or
  saved view, so a request type or panel the UI lacks (for example logs and traces heatmaps)
  breaks it there.
- The PR summary lists the doc and metadata updates and says whether SigNoz/agent-skills needs a
  companion change (CMP-3), with a link when it does. Changes to what skills teach need one: a
  renamed or removed tool or parameter, a payload shape, or documented behavior, like the
  `query`→`filter` rename. Additive or internal changes don't.

## Client-Visible Writing Style

When editing tool or parameter descriptions, `signoz://` resources, prompts, server instructions,
or `manifest.json` descriptions, follow `docs/client-visible-writing-style.md`. Skip it for code,
tests, and internal docs.

## Guardrail Changes

- Follow `guardrails/README.md`. Keep policy in `guardrails/policy.go`, the sorted
  `TestGuardrail_*` inventory in `guardrails/tests.txt`, and package-sensitive tests beside their
  packages.
- Never weaken a guardrail merely to pass CI. Document intentional relaxations in the PR
  summary.
- `make check-guardrails` runs the inventory check and the guarded tests. Lint changed workflows
  with `actionlint`.

## External Contracts

Upstream, this server consumes the SigNoz backend and QB APIs. Downstream, MCP clients,
SigNoz/agent-skills, and custom agents and clients parse its tool outputs, error codes, and
`signoz://` resources, so those are contracts too (CMP-1). Fixture tests only prove our code
matches our assumption of a contract. They don't catch drift such as a renamed field, a changed QB
envelope, or a new output shape. For code that parses an upstream response or shapes a tool output:

- Use an e2e test or a sanitized recording of a real response. Preserve field names, types
  and nesting. Replace identifying values before saving a fixture.
- When tests can't catch it, observability must. Add a metric or WARN log that fires when the
  contract appears violated.
- Fail open, but never fail silent. Pair every fail-open cross-boundary parse with a detectable
  signal.
- Don't hide global upstream failures inside partial item results. SigNoz 401/403 must propagate
  through the shared coded error path (`upstreamError` for tools) so clients can re-authenticate or
  handle permissions.

Delegate verification against a live SigNoz instance to a subagent (Agent tool). That covers
creating, reading, updating, or deleting real alerts, dashboards, or views, and any multi-step API
probing with credentials. The subagent must delete every resource it creates and confirm it's gone,
never print or persist credentials, report which fields round-tripped server-side, and prefer
copying an existing resource's shape over hand-crafting one.

## Public documentation

Apply [Before you push or post](CONTRIBUTING.md#before-you-push-or-post) to every doc,
including this file. Describe public guarantees and safe setup. Keep authentication
internals, sensitive security controls and private deployment details out.

### Architecture documentation

`docs/architecture.md` explains decisions and constraints that are hard to infer from the code.

- Check the affected text and diagrams against the implementation. Correct or remove stale
  claims in the same PR, even when the change adds no new behavior.
- Add a decision only if a future contributor could reasonably make a wrong change without it.
  Explain why the constraint exists and what would break. A new tool, parameter, endpoint, or
  test that follows an existing pattern needs no architecture entry.
- Keep each decision in one place. Revise it there and link to the source of truth for details.
  Remove what code, tests, or guardrails now make obvious. Keep the reason if it still prevents
  mistakes. If the guide already covers the decision accurately and concisely, leave it alone.
- Keep implementation walkthroughs, function and file inventories, configuration values,
  exact limits, payload schemas, build instructions, and migration history out of the guide.

## Done Bar

- Tests cover the happy path and the most important failure path, written to the Tests rules.
- Tool, resource, prompt, or configuration changes: the checklist above, plus a review against
  the `docs/mcp-best-practices.md` section 11 checklist.
- Upstream parsing changes: an e2e test or sanitized recorded response, plus a WARN log or metric
  for contract violations.
- Transport or protocol-runtime changes: prove both protocol eras on every production transport
  (CMP-4 to CMP-6) and run `make check-protocol check-conformance`.
- Docs search or ranking changes: `internal/docs/golden_test.go` still passes its per-style recall
  and precision gates against the baseline.
- Check documentation changes against the [public documentation rules](#public-documentation).
  For changes that affect a design decision or documented behavior, follow the
  [architecture documentation rules](#architecture-documentation).
- `make ci` passes.

## Code Style

- Default to no comment. Prefer clearer names, stronger types, better APIs, and lint rules.
  Use 1–3 lines only for a constraint, external quirk, or invariant the code can't express.
  Skip restatements of names, obvious behavior, and test steps. Run `make check-comments`.
- Logging: structured `log/slog`, with variable data in attributes rather than the message. Never
  log API keys, `Authorization` headers, OAuth tokens or encrypted blobs, or other credentials.
- Errors: tool handlers return coded results (`upstreamError`, `errorWithCode`) instead of Go
  errors, so clients get a code and recovery guidance.
- Don't silence the gate: fix the cause instead of adding `//nolint`. When one is unavoidable,
  name the linter and say why, e.g. `//nolint:errcheck // best-effort close`.
- Generated files: rebuild the docs corpus with `make docs-index` and the SigNoz API client,
  dashboard schemas, and examples resources with `make gen`. Never hand-edit
  `internal/docs/assets/corpus.gob.gz`, `internal/apiclient/`,
  `internal/handler/tools/schemas/*.json`, or `pkg/*/examples.generated.md`.

## Git & PR

- Follow [Before you push or post](CONTRIBUTING.md#before-you-push-or-post). Check every outgoing
  commit and patch, including code comments and fixtures. Check PR text, review replies, media
  and linked artifacts before posting.
- Conventional commits and PR titles: `feat:`, `fix:`, `chore:`, `refactor:`, `test:`, `docs:`,
  e.g. `chore(rate-limits): centralize override defaults`.
- Mark a breaking change with `!` after the type or scope, e.g. `feat!:` or `fix(alerts)!:`. The
  release workflows list these commits under "Breaking changes" in `CHANGELOG.md`.
- One concern per PR. If the description says "also", split it.
- Push when the change is ready for review or needs CI, not after every commit: each push runs about
  18 minutes of jobs on shared runners.
- Remove your worktree (`git worktree remove <path>`) once its PR is merged or closed. Each one
  holds 200 MB or more once `node_modules` is installed.
- On one machine, run `make ci`, the e2e suite, and the browser tests one at a time, across all
  worktrees. Each can use every core.
- Follow the [PR template](.github/pull_request_template.md). Remove unused headings and comments.
  Explain the problem, fix and verification in plain bullets. Skip the diff recap and agent
  conversation. Link public follow-ups. Use closing keywords only in the PR body. End with
  the model and harness that did the work. Update the body whenever the diff changes.
- Create GitHub issues in `SigNoz/nerve-pod` by default, and in another repo only when asked.
  Include a `Context:` line naming the docs an agent should read, e.g.
  `Context: docs/mcp-best-practices.md`.
- When babysitting a PR, poll checks and comments newer than the last push. Verify each bot
  finding against the source. Reply with the fixing commit or a reason for keeping the code
  before resolving the thread.
  Stay quiet when nothing is new. Stop when checks pass on the latest commit and every bot finding
  has a fix or a reply.
