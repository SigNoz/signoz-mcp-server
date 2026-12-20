# Plan: Ship SigNoz skills over MCP

Status: Done
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pull/532

## Context

People connecting directly to SigNoz Cloud should get the same workflows maintained in SigNoz/agent-skills without installing or updating a plugin. The client does not report installed plugins. In a local Claude Code study with both catalogs available, all 54 natural skill activations used the plugin. Shipping newer instructions on the server cannot determine which copy a client chooses.

## Approach

Prepare a reviewable snapshot during release preparation, following the SigNoz assistant's commit pin. Embed the portable workflows and supporting files in the Go binary. Provide native MCP Skills discovery, exact manifest lookup and lazy reads behind normal transport authentication. Keep unrelated catalogs and tools unchanged. Provide explicit per-request HTTP and process opt-outs. Keep the plugin's connection settings unchanged.

## Files to Modify

- `internal/skills/`, `.versions/agent-skills`, the update script, Makefile and pre-release workflow for the snapshot
- `internal/mcp-server/`, `internal/config/` and `pkg/otel/` for registration, preferences, telemetry and wire tests
- README, manifest, release instructions and architecture docs for users and maintainers

## Key Decisions

### 2026-12-20 — Pin skills at release time

Record the exact source commit and ship the portable subset with its references.
Keep connection setup and the two migrations with local scripts in the plugin.
Review new workflows before adding them.

Hosted clients receive updates on deployment. Builds use the reviewed snapshot
offline. Per-skill revisions let unchanged skills retain their identity. Polling
for skill updates would add a second rollout mechanism. The server cannot
reliably infer a plugin installation from client metadata.

Skill file URIs are stable within one revision. This exception to RES-3
prevents replicas in a rolling deployment from returning different bytes for
the same URI. A host may ask for approval again or reset per-skill preferences
when a file changes. The ordinary resource URIs stay stable.

### 2026-12-20 — Keep the Desktop bundle installable

The MCPB packager rejects the repository manifest's top-level `resources` inventory.
Keep it for the contract checks and omit it from the packaged manifest. Desktop
can discover the resources over MCP. Pin the packager and include a default-on
boolean setting that passes the same preference as the environment variable.

## Reference Links

- [MCP Skills extension](https://github.com/modelcontextprotocol/ext-skills/blob/1556add740cef9fb4322ee084f6ecaa4574fdece/specification/beta/skills.mdx)
- [SigNoz agent skills](https://github.com/SigNoz/agent-skills)
- [MCP authoring and compatibility](../docs/mcp-best-practices.md)

## Verification

- `make skills-update` reproduced the pinned snapshot byte for byte after a
  rollback. Fixtures with a changed packager, a script, a symlink or a missing
  reference failed before replacing the snapshot. Verified the workflow with
  `actionlint`. Anthropic's MCPB configuration library and the extracted macOS
  binary verified the default on upgrade, explicit enable and explicit disable.
- Tested discovery, lookups and reads on stdio and HTTP with MCP 2025-11-25
  and 2026-07-28. Checked the tool and guide references against the actual
  server listings. A temporary workflow mentioning an Apps-only tool verified
  the full listing, and an unknown tool still failed validation.
  An independent JSON Schema and YAML check covered 73
  requests and verified all 34 skill files against the MCP Skills beta schema.
- Compared the December 9 and December 14 snapshots. Ten workflows retained
  their URIs. Both builds rejected stale reads for all three changed workflows.
  With skills disabled, the five discovery results matched the base build.
- Compared the original pin and the portability update over stdio. All 34
  files matched their packages. The four edited workflows changed URIs.
  Both builds rejected stale lookups and reads for all four. Running
  `make skills-update` twice with the published commit reproduced the same
  files that passed the clean checkout's checks.
- Replayed 12 scenarios with skill excerpts supplied directly to Sonnet 5.5
  and Opus 5.5 at medium effort. Both passed all 12 on the new pin. On the
  old pin, Sonnet omitted the explicit builder call in one saved-view plan.
  This exercise tested the instructions after loading.
- Sent 400 mixed requests to local HTTP binaries with concurrent clients.
  Opt-outs stayed local to each request, and an explicit opt-in could not
  override a process-wide disable.
- `make ci` passed on a clean copy of the staged tree with Go 1.26.11,
  including race tests, guardrails, Inspector, 12 conformance scenarios and 21
  browser tests. An intermittent chart timeout reproduced on the base branch.
  The final run passed with Node 24 and Chrome for Testing.
- The available Claude Code Team session limited the EVL-1 comparison.
  It received the extension declaration but did not request `skills/list`
  with either Sonnet 5.5 or Opus 5.5 at medium effort. The earlier activation
  study used a separate 16-skill fixture. Existing tool descriptions and
  server instructions did not change.

## Outcome

The server embeds 13 workflows and their references from
[`5f636a43`](https://github.com/SigNoz/agent-skills/commit/5f636a43b0a28eff4e8851e2f3a9292477ff8e51).
Release preparation refreshes the pin or accepts a full commit for rollback.
HTTP clients can disable skills per request. Operators and Desktop users can
turn them off for the process. Setup and full Datadog migrations still need
the plugin. Its connection settings and the server's tool contracts are unchanged.

[SigNoz/agent-skills#138](https://github.com/SigNoz/agent-skills/pull/138)
lets clients use their own skill interface for saved views. Saving a builder
query requires a successful run with its final limits and ordering. Docs,
queries, views and alert investigations use ordinary text, links or code
blocks when the host lacks the corresponding actions.

Merge the upstream change first. If that creates a new commit, refresh the
pin from that commit and verify the packaged files before merging the server
change. This keeps the next default pre-release refresh from undoing the fix.

Four rounds of independent review covered the server and snapshot. The
release check now sees the full tool list, including Apps-only tools.
