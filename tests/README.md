# SigNoz MCP Server — E2E Tests

End-to-end tests that run the MCP server (built from the working tree) against a
real, ephemeral SigNoz instance provisioned by [foundry](https://github.com/SigNoz/foundry)
(Docker Compose), and drive it over the MCP HTTP transport.

## Requirements

- Docker (builds `Dockerfile.e2e` and runs the server container)
- `foundryctl` on `PATH` (or pass `--foundry-binary-path`)
- Python ≥ 3.11 and [uv](https://docs.astral.sh/uv/)
- Go on macOS (builds a native MCP server for localhost browser-link tests; Linux copies it from
  the image)

## Running

```sh
# Full run: cast SigNoz, build the server, run the suites, tear everything down.
make test-e2e

# Keep the SigNoz environment for the next run.
make setup-e2e-env

# Fast, parallel reruns against the kept environment. E2E_WORKERS sets the worker count (default 8).
make test-e2e-reuse

# Tear down the kept environment.
make cleanup-test-e2e
```

Equivalent direct invocation:

```sh
cd tests
uv sync
uv run pytest --basetemp=./tmp/ e2e/tests
```

Narrow to a file or a single test the usual way:

```sh
uv run pytest --basetemp=./tmp/ e2e/tests/test_logs.py::test_seeded_logs_are_searchable
```

## Parallel runs

`make test-e2e-reuse` runs each test once, in two passes: tests not marked `serial` across
`E2E_WORKERS` workers, then the `serial` ones alone. Most tests sleep until the telemetry they
seeded is queryable, so workers mostly overlap waiting, not CPU. All workers share one SigNoz and
one MCP server container.

A new test runs beside the others, so

- name everything it creates or seeds from `test_id` or a `uuid`, never from the clock, and assert
  only on what it created
- request the `telemetry` fixture if it seeds anything, because it may be the first test to reach the
  collector
- change channels, policies, and alert rules through `MCPClient`, which lets one worker at a time do
  so, because SigNoz loses Alertmanager changes that overlap
- mark it `@pytest.mark.serial` if it restarts SigNoz, changes a workspace-wide setting, or compares
  workspace-wide counts or lists between calls

`-n` needs `--reuse` and an environment that is already up; `make test-e2e` stays serial.

Recast a kept environment after about five full runs. Its collector tracks at most 256 services and
reports later ones as `overflow_service`, which fails the span-metric test.

## How it works

- `casting.yaml` describes the SigNoz installation foundry renders (Docker
  Compose, sqlite metastore, a throwaway root admin, stats reporting disabled).
  [Pre-release](../RELEASE.md#signoz-test-target) runs `make e2e-update` to
  pin the latest stable SigNoz version and multi-platform digest. The suite
  checks the running backend against that version, including with `--reuse`.
  After a pin change, run `make cleanup-test-e2e` before recreating a cached stack.
- The session-scoped `signoz` fixture casts the stack, logs in as root,
  optionally applies a license (`--license-key`), and mints a service-account
  API key. Session teardown runs `docker compose down -v`.
- The session-scoped `mcp_server_image` fixture builds `Dockerfile.e2e` from the
  working tree, and `mcp_server` runs the server as a container with `TRANSPORT_MODE=http`,
  reaching the cast SigNoz through `host.docker.internal`. Its MCP port is
  published to a docker-assigned free host port (docker-py's
  `client.api.port`, the same mechanism testcontainers' `get_exposed_port`
  wraps in the signoz repo tests), then waits for `/readyz`.
- Browser-link tests run a native MCP server against the same cast SigNoz so
  literal `localhost` reaches the backend on both Linux and macOS. They temporarily
  restart only the dedicated foundry SigNoz service with
  `SIGNOZ_GLOBAL_EXTERNAL__URL` (`global.external_url`), verify the real
  `GET /api/v1/global/config` response, and restore the original setting afterward.
  MCP HTTP calls check external paths, localhost browser links, and per-request
  backend aliases; an unconfigured instance checks backend URL fallback.
  The path case includes the prefix in `SIGNOZ_URL`, because SigNoz mounts its API
  there too. Per-request alias checks use the origin cases.
  The pinned backend returns `data.external_url: "//<unset>"` when unconfigured.
- Tests talk to the server through the official Python MCP SDK
  (`fixtures/mcpclient.py` wraps it in a sync facade over a background event
  loop) and to SigNoz directly (`SigNoz.api`) for setup and verification.
  Telemetry is seeded over OTLP/HTTP (`fixtures/telemetry.py`). `seed_ai_trace` seeds AI
  traces with model, tool, and token attributes and no messages; `seed_ai_conversation` seeds
  one whose spans carry their `gen_ai` messages and a tool call, for the fields the thread
  view reads (`test_render_thread.py`).
- Every resource a test creates uses a unique `mcp-e2e-<slug>` name and is
  deleted before the test returns.

All fixtures live in `fixtures/` and are registered via the root `conftest.py`
`pytest_plugins`. Configuration flows through pytest CLI flags, not environment
variables: `--reuse`, `--teardown`, `--foundry-binary-path`, `--license-key`.

## CI

`.github/workflows/e2e.yaml` runs this suite on every pull request, in the merge queue, and on
`workflow_dispatch`, through `make setup-e2e-env` and `make test-e2e-reuse`. Fork and Dependabot
pull requests run it too, with a read-only token and no secrets.
