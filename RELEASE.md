# Releasing

## Versions

- The version is `.version` in [`manifest.json`](manifest.json) and [`server.json`](server.json), with no `v` prefix: `0.20.0`. `server.json` also pins the image tag the MCP Registry lists. Its `remotes` list one hosted URL per SigNoz Cloud region; edit them by hand when a region is added, since the release workflows change only the version and image tag.
- The git tag and GitHub release are the version with a `v` prefix: `v0.20.0`.
- Only `vX.Y.Z` and `vX.Y.Z-<suffix>` tags build anything.
- A version with a suffix such as `-rc.N` is a pre-release. It builds the image, binaries and chart, but is not published to the MCP Registry.
- The `signoz-mcp-server` chart's `version` and `appVersion` in SigNoz/charts follow the release: `0.20.0` and `v0.20.0`.

## Steps

1. Run the [pre-release](.github/workflows/pre-release.yaml) workflow with the version, e.g. `0.20.0` or `0.20.0-rc.0`. It opens a `chore: pre-release v<version>` PR that sets the version in `manifest.json` and `server.json` and adds the `CHANGELOG.md` entry.
2. Review the [SigNoz test target](#signoz-test-target), skills and docs changes. Select **Approve workflows to run** in the PR merge box when prompted. Wait for `e2e` to pass on the latest commit before merging.
3. [Create the release](https://github.com/SigNoz/signoz-mcp-server/releases/new) in the GitHub UI: tag `v<version>` on the merge commit, title `v<version>`, generated release notes, and "Set as a pre-release" for a pre-release version. Publish it.
4. The tag runs two workflows:
   - [dockerbuildci](.github/workflows/dockerbuildci.yaml) pushes the image to Docker Hub and GCP, then publishes the committed `server.json` to the MCP Registry and runs [`scripts/chart.sh`](scripts/chart.sh), which opens a `chore(signoz-mcp-server): bump SigNoz MCP Server to v<version>` PR on SigNoz/charts. To redo either, re-run the workflow on the tag; both skip what is already done.
   - [binarybuildci](.github/workflows/binarybuildci.yaml) builds the linux and darwin binaries with GoReleaser and attaches their `tar.gz` archives and a checksums file to the release.
5. Review and merge the chart PR on SigNoz/charts.
6. The [post-release](.github/workflows/post-release.yaml) workflow runs on the published release. If `manifest.json`, `server.json` or `CHANGELOG.md` on `main` do not match the tag, it opens a `chore: post-release v<version>` PR to fix them; otherwise it does nothing.

## SigNoz test target

Every pre-release runs `make e2e-update`, including release candidates. It
resolves the [latest stable SigNoz release](https://github.com/SigNoz/signoz/releases/latest)
and pins that version and its Docker Hub image digest for Linux amd64 and
arm64 in [the casting file](tests/casting.yaml). The PR lists both values.
Ordinary test runs use the committed digest.

The workflow opens or updates the PR with `GITHUB_TOKEN`. [GitHub holds
the PR checks for approval](https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/trigger-a-workflow)
until someone with write access approves them. Check again after a refresh
pushes a new commit.

If the tag or multi-platform image is unavailable, pre-release stops before
opening a PR. Retry once both are published. If the new backend breaks a
test, reproduce it with `make e2e-update` and `make test-e2e` and fix the
incompatibility before releasing.

The collector has its own release cycle. On every pre-release, `make e2e-update`
checks the collector that runs ClickHouse migrations in the stable SigNoz tag's
`.github/workflows/integrationci.yaml`. A stable SigNoz release can use a
release candidate of the collector. The collector selected by `go list -m`
for the bundled schemas and the collector version and multi-platform image
digest in `tests/casting.yaml` must match that target. If the target is
ambiguous or the pins differ, the command stops before writing the backend pin.

On drift, review the migration changes. Set `github.com/SigNoz/signoz-otel-collector`
in `go.mod` to the reported version, run `go mod tidy` and update the ingester
version and digest in `tests/casting.yaml`. Check the exported schemas against
the migrations and update the changed resource sizes and hashes in the wire
catalog. Run `make e2e-update` and `make test-e2e` before retrying pre-release.
An unchanged collector needs no refresh.

Changes to the generated API client need a separate review. To refresh it,
set `SIGNOZ_SPEC_REF` in the Makefile to the SigNoz release commit and run
`make gen`.

## Skills

Pre-release runs `make skills-update` and includes the resulting files in the
version PR. Review [the source commit](.versions/agent-skills) and the changes to
[`internal/skills/assets/`](internal/skills/assets/) together. A normal Go or
Docker build uses only the committed snapshot. A skill change reaches users
with a server deployment or binary upgrade.

The [update script](.github/scripts/update-skills.py) resolves
[`SigNoz/agent-skills`](https://github.com/SigNoz/agent-skills) main to one
commit and uses the plugin's portable packager. It verifies the packager's
digest before execution and imports only the reviewed Markdown workflows,
their supporting files and the upstream license. Review upstream packaging
changes before updating the digest. To add a workflow, check its references,
tool requirements and any local dependencies before extending `PORTABLE`.

To reproduce the committed snapshot, run the following at the repository root.

```sh
make skills-update AGENT_SKILLS_REF="$(cat .versions/agent-skills)"
git status --short -- .versions/agent-skills internal/skills/assets/
```

For a targeted update or rollback, supply a full 40-character commit ID in
`AGENT_SKILLS_REF` locally or the pre-release workflow's `agent_skills_ref` input. The
command checks discovery and file integrity through the production handlers.
If the refresh or verification fails, the workflow stops before opening the PR.

## Docs corpus

The pre-release workflow also rebuilds the embedded docs corpus and adds it to its PR when the docs tests pass. If the refresh fails, the workflow logs a warning and keeps the committed corpus. Post-release attempts the same refresh when it reconciles a skipped version bump, so the next release picks it up.

## Publishing to the MCP Registry by hand

If re-running dockerbuildci on the tag does not publish, check out the tagged commit and, as a SigNoz GitHub org member, run `mcp-publisher login github`, then `mcp-publisher publish`. This publishes the committed `server.json`.
