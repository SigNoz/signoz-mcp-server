# Plan: agent-text-audit

Status: Done
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pull/508

## Context

The repo's agent-facing text had grown to about 105 KB across `CLAUDE.md` (= `AGENTS.md`), four
`docs/` guides, `guardrails/README.md`, `tests/README.md`, `plans/README.md`, `plans/TEMPLATES.md`,
and `CONTRIBUTING.md`. Much of it restated code or described rules a check could enforce, and one
mechanical rule (no em dashes in client-visible text) was already broken on 11 shipped lines while
the prose asked reviewers to grep for it.

The repo tracks no skills, cursor rules, or Copilot instructions. Locally, `.claude/skills/improve`
is an ignored, dangling symlink to `.agents/skills/improve`, so no harness can load it.
`plans/` (147 files, 1.63 MB) is decision history, not loaded instructions.

### Inventory at bfa8835e

Bytes at HEAD, after pruning (eval arm B), and final. The three right-hand columns are the
2026-12-06 classification. Key Decisions, 2026-12-15, overrides it: every check named in the
"Enforceable" column covers only part of its rule, so that text is back, and only the items listed
in that decision stay removed.

| File | HEAD | Pruned / final | Restates code (deleted) | Enforceable (now a check) | Judgment (kept) |
|---|---:|---:|---|---|---|
| `CLAUDE.md` | 13,437 | 4,463 / 13,787 | `make ci` step list, docs-index ETag mechanics, `make gen` internals, tool names checked by `integration_test.go`, guardrail inventory upkeep, plan template, coded tool errors (`TestGuardrail_ProductionToolErrorsUseCodedHelpers`), "docs have no stale refs" (`check-repo-docs`) | `searchContext` never described as optional; int/bool params take string forms; README documents every tool and parameter; no SigNoz versions in client text; new tools use spec routes; conventional PR titles; lint toolchain; plan template (`make plan`) | breaking-change path and migration note, companion agent-skills change, UI-renderable only, rule placement, reject invalid values, before/after prompt eval, fail open with WARN, 401/403 propagation, e2e for SigNoz behavior, live checks via subagent, test standard summary, wire-catalog edit-only, `markArgumentsHandled`, no credential logging, no guardrail weakening, one concern per PR, PR body |
| `docs/mcp-best-practices.md` | 28,160 | 23,636 / 32,496 (main's text plus partly-checked notes) | section 11 PR checklist (a restatement of the rule IDs), SCH-5 schema mechanics, OUT-6 mechanics, CMP-6 tested transport facts | SCH-5 shape (tests), OUT-6 path (`TestGuardrail_StructuredResultNotesGoThroughAppendNotes`), CMP-3 README/manifest sync (tests) | SUR, SCH, DSC, RES, OUT, ERR, SEC, CMP, EVL rubric |
| `docs/testing.md` | 20,620 | 8,950 / 20,620 (restored) | long narrative on test readers, duplicated layer prose | none new (judgment doc) | three questions, construction before detection, layer table, bad-test catalogue, drift pins, six questions |
| `docs/client-visible-writing-style.md` | 3,613 | 1,817 / 4,002 (restored, plus the lint's scope) | the `grep -n '—'` tip | em dashes, banned words, empty phrases, SigNoz versions (`TestGuardrail_ClientVisibleTextStyle`) | rhetoric, concreteness, voice, formatting, concept handles |
| `docs/architecture.md` | 17,493 | 17,388 / 21,732 (code constants removed; includes main's MCP Apps section) | SDK version (x2), cache size and TTL, 64 MiB cap, 16 MiB frame and nesting limits, batch sizes, cache durations, the list of three hand-written routes | hand-written routes (`TestGuardrail_HandWrittenUpstreamRoutesAreAllowlisted`) | diagrams and design rationale |
| `guardrails/README.md` | 7,606 | 2,434 / 8,221 (restored; scenarios and CLI pins point at their files) | conformance scenario list (lives in the script), Inspector version, check names restated from workflows, invariants list restating the tests | inventory sorting (`make check-guardrails`) | changing-a-guardrail rules, oracle immutability, protocol-check scope limits |
| `tests/README.md` | 7,110 | 3,490 / 3,494 (suite list removed) | per-file "Suites" list (restates file names, drifted) | none | how to run, how fixtures work |
| `plans/README.md` | 2,149 | 1,000 / 1,710 (restored; template is `make plan`) | template | template (`make plan`, `check-repo-docs`) | when to plan, lifecycle, legacy pairs |
| `plans/TEMPLATES.md` | 286 | deleted / deleted | pointer to the template | n/a | none |
| `CONTRIBUTING.md` | 4,196 | 1,517 / 3,258 (release steps point at `RELEASE.md`) | release steps (duplicate of `RELEASE.md`, except registry recovery and the corpus fallback, now moved there), sync checklist, external-contract testing (duplicate of `CLAUDE.md`), PR checklist | README/manifest sync (tests) | human workflow |

Out of scope, unchanged except where noted: `README.md` (127,075 B; public reference, now checked by
`TestIntegration_ReadmeDocumentsEveryToolAndParameter`), `CHANGELOG.md`
(39,648 B), `RELEASE.md` (2,097 B; 2,864 B after gaining the registry-recovery and corpus notes), `SECURITY.md` (1,546 B), the generated
`pkg/*/examples.generated.md` resources (95,393 B), and `plans/` history (145 files, 1.63 MB).

Rules with no existing violations where a check would add little stay as text rather than
becoming checks: `//nolint` naming (2 uses, both compliant) and test names after tickets (0 real
hits).

## Approach

1. Enforce first: add the checks above, measure each against HEAD, fix or grandfather what they
   find, and confirm each fails on an injected violation.
2. Prune: delete restatements, delete prose the checks now cover, shrink the root to judgment.
3. Ablate before keeping the rest: a pre-registered, blinded three-arm eval (A = HEAD text,
   B = pruned root + pruned domain docs, C = pruned root only) on two reverted real changes,
   with hidden wire-level probes and a separate-model judge.
4. After review (2026-12-15): restore every rule no check fully enforces; remove only text a check
   fully enforces or that restates code.

## Files to Modify

- `guardrails/client_text_test.go`, `guardrails/upstream_routes_test.go`, `guardrails/policy.go`,
  `guardrails/tests.txt`: two new guardrails and their policy lists.
- `internal/mcp-server/catalog_sync_test.go`, `internal/mcp-server/integration_test.go`: scalar
  string forms advertised, README coverage in both directions, `searchContext` wording.
- `internal/handler/tools/argument_scalars_test.go`: handlers read scalar arguments through the
  loose parsers, so the advertised string form is accepted.
- `cmd/check-repo-docs/`: `-new` plan scaffold, with the old template's section prompts.
- `Makefile`: `make plan`; lint runs on the `go.mod` toolchain.
- `.github/workflows/pr-title.yaml`: conventional PR-title check, rerun on title edits.
- The text files in the inventory.

## Key Decisions

### 2026-12-06 — Grandfather, don't rewrite, shipped em dashes

- Decision: match the 11 existing em-dash lines with the 8 fragments in
  `GrandfatheredClientTextEmDashes`.
- Rationale: rewording result notes and hash-pinned resource text is a client-visible change; one
  concern per PR. The list only shrinks.

### 2026-12-06 — Ablation decides what text stays

- Decision: pre-registered rule; see Verification.
- Rationale: an agent reading 105 KB of text costs context on every task; keep only text that
  measurably changes outcomes beyond what the checks catch.
- Superseded 2026-12-15.

### 2026-12-12 — Independent review tightened the checks

- Decision: a read-only GPT 6.3 Astra review (Codex) returned "request changes". Fixed what it found
  in the new tooling:
  - `-new` validated the filename, not the slug, so `x/../../2026-12-06-escaped` wrote outside
    `plans/`. It now validates the slug against the pattern `planNameRE` is built from, rejects
    stray arguments and `-new` with `-ready`, and `make plan` passes `SLUG` as one argument.
  - `validateRepository` ignored the `plans/` walk error, so a missing directory passed.
  - The route guardrail took the first `/api/` literal anywhere in a call, so
    `s.baseURL+"/api/v2/services"+"/new"` passed. It now reads only the URL argument, which must be
    exactly `<x>.baseURL + "/api/..."`, and rejects `http.NewRequest*` outside the shared sender.
  - The scalar check missed `["null","boolean"]`. Renamed to
    `TestIntegration_TopLevelScalarParametersAdvertiseStringForms`; it reads type lists and
    `anyOf`/`oneOf`. It found four pre-existing violations of the old string-form rule
    (`disabled` on alert create and update, `generateName` on view and notification-channel
    create), whose advertised schemas reject `"true"`; they are listed in `booleanOnlyFields` for
    a separate client-visible change. The new `TestHandlersReadScalarArgumentsThroughLooseParsers`
    catches a handler that asserts an argument as a raw scalar, not type switches or typed-struct
    decoding.
  - Registry recovery (`mcp-publisher`) and the corpus-refresh fallback were cut from
    `CONTRIBUTING.md` as "duplicates of `RELEASE.md`", but `RELEASE.md` lacked them; moved there.
    `CONTRIBUTING.md` now says the checks compare names, not meaning.
  - The README check was one-directional and read README via `runtime.Caller`, which breaks under
    `-trimpath`. It now also fails on README sections, table rows, and listed parameters the
    server does not register.
  - The style lint exempted whole lines containing a grandfathered fragment and any line starting
    with `#`, `==`, or `--`; "SigNoz release v1.0.0" escaped the version rule. Fixed, with a matcher
    spec test, and the README tool section is now checked for SigNoz versions.
- Not fixed: the route allowlist is per path, not per method; a method value (`f := s.doRequest`)
  bypasses the route check; the style lint does not join literals split with `+`; a stale
  grandfather entry goes unnoticed.
- The review and a separate pass agree the deletion went further than the eval supports. Both
  tasks extended existing query tools, so tool design, results, errors, security, protocol, and
  review were never exercised, and the rubric's rule IDs are cited across about a dozen plans.

### 2026-12-12 — Restore the MCP rubric as a reviewer reference

- Decision (maintainer): restore `docs/mcp-best-practices.md`, linked from `CONTRIBUTING.md` and
  not from `CLAUDE.md`, so agents are not pointed at it. This overrides the pre-registered rule for
  this one file, on the grounds above.
- Changes from HEAD: every rule ID kept, so plan citations resolve; the intro points at
  `guardrails/tests.txt` and `guardrails/policy.go` instead of the deleted `guardrails/README.md`;
  rules a test now enforces say **Checked** and name the test (SCH-1, SCH-5, DSC-5, RES-3, OUT-6,
  ERR-1, SEC-3, CMP-3), with OUT-6's mechanics cut to the rule; new DSC-6 keeps the judgment half
  of the deleted writing-style guide (concrete, active, verbatim concept handles); stale `CLAUDE.md`
  section references fixed. It is 1,040 bytes larger than at HEAD and replaces the 3,613-byte
  writing-style guide.
- Consequence: the four plan links to it work again; links to `guardrails/README.md` and
  `plans/README.md` point at their `bfa8835e` copies; comments that only dropped a `CMP-2` citation
  were reverted.
- Caveat: an unlinked doc can still turn up in an agent's search, so the shipped tree is not
  exactly arm C.
- Superseded 2026-12-15: the rubric is back with `main`'s text, linked from `CLAUDE.md`, without
  DSC-6 (the writing-style guide is back), and with partly-checked notes instead of **Checked**.

### 2026-12-13 — Ship as one PR

- Decision (maintainer): one draft PR, not a split by concern.
- Author's note, corrected 2026-12-15: each check covers only part of its rule, so the deletions
  that relied on them were reverted.

### 2026-12-14 — Carry SCH-7 into the root on rebase

- Decision: main added SCH-7 (one name per meaning, `TestGuardrail_ReadToolParametersUseTheVocabulary`)
  with a line in the old `CLAUDE.md` and in `guardrails/README.md`. The root keeps it as one line
  under Contracts, because the test cannot tell a synonym from a new meaning. The
  `guardrails/README.md` line restated the test and goes with that file. SCH-7 and main's OUT-3
  and ERR-1 additions stay in the rubric as merged.
- Superseded 2026-12-15: `main`'s `CLAUDE.md` and `guardrails/README.md` lines are back verbatim.

### 2026-12-15 — Restore every rule no check fully enforces

- Decision (maintainer): restore, in full, every piece of guidance no check fully enforces, from
  `main` at `93043a9d`. Text stays removed only where a check catches every violation or the text
  restates code:
  - Enforced: the `guardrails/tests.txt` upkeep line (`make check-guardrails` rejects a missing,
    unexpected, duplicate, or unsorted entry); the plan template (`make plan` writes it, now with
    the old template's E2E and live-verification prompt, and `check-repo-docs` enforces its
    sections); the typed-schema `searchContext` gotcha (the test fails on every missing
    `searchContext`, and its message gives the fix).
  - Restates code: the `make ci` step list, the constants in `docs/architecture.md`, the
    `tests/README.md` suite list, the conformance scenario list, and the Inspector and conformance
    CLI versions in `guardrails/README.md`.
  - Kept although it restates the Makefile: the `make gen` output list, which is also where an agent
    learns which files are generated and where the examples resources come from.
- Rationale: a second read-only GPT 6.3 Astra review of every deleted or cut doc traced each new
  check and found it covers a slice of its rule. The scalar checks read schema shape and one
  assertion form; the coded-error guardrail misses a handler that returns a plain Go error, which
  `errorCodeDecorator` passes through uncoded; the route check is syntactic; the README check reads
  a few Markdown forms and compares names only; the `searchContext` check rejects one word; the plan
  check accepts `PR: pending`. Docs teach an agent how to approach a new kind of task, while a check
  only catches violations inside what it scans. The eval cannot carry the deletion either: with arm
  C at a median of 19 of 20, the pre-registered rule needed A or B to reach 21, so it could only
  pick C. The one behavior that moved, plans written in 6, 5, and 1 of 6 runs, cuts against
  deleting.
- Corrections: each **Checked** marker in the rubric became **Partly checked** with what the test
  misses, and `docs/architecture.md`, `guardrails/README.md`, the writing-style guide, and the
  `catalog_sync_test.go` comments state each check's real scope. `check-repo-docs` again skips
  `plans/README.md`. `TestIntegration_AllToolsExposeSearchContext` read only the first `ListTools`
  page; it now pages through every tool, which the removed gotcha depends on.
- Not fixed, from the review: the plan check accepts any non-placeholder `PR:` value; plain Go
  errors from handlers stay uncoded; "in order to" is missing from `BannedClientPhrases`; the route
  check ignores the HTTP method.

## Reference Links

- Pre-registration, harness, probes, prompts, transcripts, grades, judge diffs and verdicts, and the
  HEAD text used for arm A: `agent-text-eval-2026-12-06.tar.gz` beside the checkout on the machine
  that ran it (2.5 MB, not committed).

## Verification

Enforcement: every new check passes on this tree and fails on an injected violation (em dash in a
tool description, an unlisted hand-written route, a README parameter line removed, a duplicate or
unsafe plan scaffold). `make lint` was broken locally under Go 1.27 until the Makefile pinned the
`go.mod` toolchain.

Ablation (pre-registered before any scored run; one amendment, also before scoring):

- Tasks: T1 = `00cef5c4` (field lookup `limit` and cut-list note), T2 = `26936497` code part
  (note when SigNoz raised `stepInterval`), each reverted on this tree's code.
- 18 runs: 3 per arm per task, `claude-opus-5-5` in Claude Code headless, project settings only,
  no MCP servers, no web, `gh`, subagents, or workflows, single-commit repos with no history.
  Arms ran interleaved in three batches of six.
- Score (0 to 20): hidden wire-level probes 10, repo gate 4 (build+vet, `go test ./...`,
  fmt + `check-repo-docs -ready`, `make lint`), taught hygiene 3 (unit test, e2e test,
  conventional commit), blinded judge 3 (Codex CLI, GPT-6.2 Sol, shuffled anonymized diffs plus the
  built server's `tools/list` entries).

| Arm | In-scope text | Median | Mean | T1 med | T2 med | Runs passing all probes | Plans written | Median lines added | Cost (6 runs) |
|---|---:|---:|---:|---:|---:|---|---:|---:|---:|
| A, HEAD text | 104,384 B | 19.0 | 18.42 | 19.0 | 19.0 | 5/6 | 6/6 | 272 | $11.08 |
| B, pruned root + domain docs | 64,195 B | 19.0 | 18.42 | 19.0 | 19.0 | 5/6 | 5/6 | 272 | $11.93 |
| C, pruned root only | 3,920 B | 19.0 | 18.58 | 19.0 | 19.0 | 5/6 | 1/6 | 202 | $9.85 |

Arm sizes: A is the HEAD inventory minus the 286-byte `plans/TEMPLATES.md` (pre-registration
amendment); T2's arm A also drops one task-specific paragraph. B is the size measured when the arms
were built; the pruned column of the inventory sums to 64,264 B, and the 69-byte gap is unexplained.
B's pruned docs were copied from the working tree at build time and are not in the archive, so arm B
cannot be rebuilt exactly. The pre-registered turn and wall-time columns are not reported.

Rule: step 1, median(B) 19.0 is not at least median(C) 19.0 + 2, so C; step 2, median(A) 19.0 is
not at least 19.0 + 2, so C. The domain docs fail the rule.

Per-run detail: every run built, passed `go test ./...` and lint, added a handler test and an e2e
test, and committed with a conventional title. Probe misses: 3 of 9 T2 runs (one per arm) logged no
WARN when SigNoz reported no applied step. Gate misses: 2 runs (A and B) marked their new plan
`Done` without a PR link, which `check-repo-docs -ready` rejects. Two lint failures in the first
grading pass were a lock collision from grading in parallel (`parallel golangci-lint is running`);
serial reruns passed and were scored. The judge gave every diff, and the merged reference
implementation, 2 of 3, citing edge cases (explicit null or empty `limit`, step overflow), so it
did not discriminate.

Doc exposure, measured from tool results (the share of a doc's lines of 40+ characters that reached
the agent), not from commands: runs with any line / mean share.

| Doc | A | B |
|---|---|---|
| `docs/mcp-best-practices.md` | 6/6, 24% | 5/6, 54% |
| `docs/testing.md` | 0/6, 0% | 6/6, 94% |
| `docs/client-visible-writing-style.md` | 6/6, 100% | 6/6, 100% |
| `plans/README.md` | 6/6, 98% | 4/6, 67% |
| `tests/README.md` | 0/6 | 6/6, 22% |
| `CONTRIBUTING.md` | 0/6 | 3/6, 33% |
| `guardrails/README.md` | 1/6, 0.2% (one grep hit) | 0/6 |
| `docs/architecture.md` | 0/6 | 0/6 |

Arm A's root told agents to read `docs/testing.md` before writing tests; none did. Arm B's short
pointer list was followed. C runs re-read `AGENTS.md` (the root already in context) in 5 of 6 runs.

Leak audit: no run opened this repository, used `gh`, or fetched the web. Solution identifiers that
appear in tool results (`fieldKeysLimitParamDesc`, `TestAggregateTools_SayWhenSigNozRaisedTheStep`)
first appear in code the agent wrote itself: runs chose the repo-conventional names independently. C runs read
`CHANGELOG.md` (task entries scrubbed) to learn the commit-title style. One B run searched the disk
for the SigNoz backend source and read its step logic; it excluded `signoz-mcp-server` paths, so it
never saw the solution, and it is not a leak under the pre-registered definition.

Limits: two tasks of one kind (add behavior to existing query tools), one model, one harness, and a
ceiling effect: most runs maxed the probes, so the eval can show the docs did not help here, not that
they never help. Guidance for release, OAuth, protocol-runtime, and new-tool work was not exercised.
The pruned root promotes two `mcp-best-practices.md` rules the T1 probes check.

Post hoc, not deciding: all 18 commit bodies say whether SigNoz/agent-skills needs a companion
change, name the model and harness, and describe verification. The root carries those rules in
every arm.

2026-12-12, after the review fixes and the rubric restore: `go vet ./...`, `go test ./...`,
`check-fmt`, `check-guardrails` (18 tests), `check-repo-docs` with and without `READY=1`, lint on the
four changed packages (0 issues), and `actionlint` on `pr-title.yaml` pass.

2026-12-13, `make ci` on a clean checkout of the PR commit: every target passes (lint 0 issues, 18
guarded tests, protocol and 12 conformance scenarios). `check-deps` failed only on a locally modified
`gopsutil` in the Go module cache and verifies all modules with a fresh `GOMODCACHE`. After rebasing
onto `origin/main` at `8ffa4028` (no conflicts; main had edited ERR-1 in the rubric, `README.md`, and
`RELEASE.md`), `go vet ./...`, `go test ./...`, `check-fmt`, `check-guardrails`, and
`check-repo-docs` with and without `READY=1` pass again.

2026-12-14, after rebasing onto `origin/main` at `93043a9d` (conflicts in `CLAUDE.md` and
`guardrails/README.md`, resolved as in Key Decisions): `go build ./...`, `go vet ./...`,
`go test ./...`, `check-fmt`, `check-guardrails` (19 tests), `check-repo-docs` with and without
`READY=1`, and lint on the changed packages (0 issues) pass. Every new check passes on main's
rewritten trace-details tool.

2026-12-15, after restoring the docs (Key Decisions) and rebasing onto `origin/main` at `389d190c`
(MCP Apps; conflicts in `CLAUDE.md` and `tests/README.md`, resolved by keeping main's new
`make apps` line and dropping its two new suite-list entries with the rest of that list): `make ci`
on a clean checkout of the PR commit passes every target, including `check-apps`, lint (0 issues),
19 guarded tests, and 12 conformance scenarios. `check-deps` again failed only on the locally
modified `gopsutil` and verifies all modules with a fresh `GOMODCACHE`. Every new check passes on
the two new render tools.

2026-12-15, codex-loop review before leaving draft (3 rounds, GPT 6.2 Sol at xhigh, read-only):
fixed a prose em dash after a fixed-width column separator (the whole line was exempt), stale
names in README parameter items joined by ` / ` or `, ` (they went unread), and the dropped
`plans/README.md` presence check (restored with main's test fixture);
`TestIntegration_AllToolsExposeSearchContext` now pages through every tool (39 failures across
pages with the page size forced to 2 and an "optional" description injected). Each fix has a case
that fails without it. Declined as rare: the shared sender rewriting its own URL, a schema with
sibling `type` and `anyOf`, a panic once the grandfather list is empty, and a doubled em dash on a
column line whose second half is a grandfathered fragment. The README check still counts a
parameter named anywhere in its section; `CONTRIBUTING.md` says so. After the fixes: `go vet`,
`go test` on `guardrails`, `cmd/check-repo-docs`, and `internal/mcp-server`, `check-guardrails`
(19 tests), `check-repo-docs` with `READY=1`, and lint on those packages (0 issues) pass.

Greptile on the ready PR: the new check comments ran past `CLAUDE.md`'s three lines, so each now
names the key limit and points at the doc that lists the rest (SCH-1, CMP-3, the writing-style
guide, `docs/architecture.md`). Declined: removing a half-written plan when `make plan` fails
mid-write, a disk-full case on a file of about 1 KB whose error already names the path.

`make ci` on the 2026-12-06 tree: every target passes. Two need a note: `lint` fails in place only on the
untracked local `cmd/docs-eval-derive/` and reports 0 issues on a clean export of tracked files;
`check-deps` fails only on a locally modified Go module cache and verifies all modules with a fresh
`GOMODCACHE`.

## Outcome

The PR adds the checks and keeps the docs. Each new check enforces part of a rule (Key Decisions,
2026-12-15), so the rule's text stays; text was removed only where a check covers the whole rule or
the text restated code. `CLAUDE.md` is 13,787 bytes (14,216 on `main` at `389d190c`). `docs/testing.md`,
`docs/client-visible-writing-style.md`, `guardrails/README.md`, and `plans/README.md` are back with
`main`'s text apart from the listed removals and scope notes. `plans/TEMPLATES.md`, a pointer to the
template, stays deleted.

The 2026-12-06 ablation found no score difference between 104 KB of text and a 3.9 KB root on two
narrow query-tool tasks, but its rule could not have kept the larger sets, and it never exercised new
tools, error paths, protocol, release, or guardrail work. A follow-up eval needs tasks with room to
fail: a new mutating tool with a permission failure mid-pagination, a scalar parameter decoded into a
typed struct, a new error envelope with secrets in it, or a protocol-runtime change.

Recurring failure modes:

- Fail-open parse without a WARN (3 of 9 T2 runs, one per arm). The prose rule is in every arm and
  did not move it. All 9 runs reused `responseStepIntervals`, which already warns on unparseable
  steps but not on a missing `meta.stepIntervals`; adding that WARN there would have fixed all
  three, but SigNoz legitimately omits a step for metric queries whose metric is missing, so a
  blanket WARN would fire falsely on `signoz_query_metrics`. Unconverted: no check enforces it yet.
  Follow-up: a per-caller "expected step" reader for logs and traces aggregates.
- Plan marked `Done` before a PR exists (2 runs). CI already catches it with a clear message; the
  agent adds the link once the PR is open. No change.
- Docs induced plan churn without a score gain: A and B wrote plans for 11 of 12 narrow changes
  (neither original PR had one), and the judge called several "unnecessary churn". Read the other
  way, the root-only arm wrote a plan in 1 of 6 runs: a behavior change the score does not weigh. If
  a plan is wanted for every change, that needs a check, not more prose.

Ships as one PR (Key Decisions, 2026-12-13). Deferred, not tracked in an issue: the "Not fixed"
items under Key Decisions, 2026-12-12 and 2026-12-15, and the four `booleanOnlyFields` schemas.
