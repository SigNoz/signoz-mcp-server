# SigNoz MCP Server

[![Go Version](https://img.shields.io/badge/Go-1.26.12+-blue.svg)](https://golang.org)
[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)
[![MCP Protocol](https://img.shields.io/badge/MCP-2025--11--25_%7C_2026--07--28-orange.svg)](https://modelcontextprotocol.io)

A Model Context Protocol (MCP) server that provides seamless access to SigNoz observability data through AI assistants and LLMs. Query metrics, traces, logs, alerts, dashboards, and services using natural language.

**[📖 Full Documentation](https://signoz.io/docs/ai/signoz-mcp-server/)**

**[📊 Observability MCP Open Benchmark](https://signoz.io/observability-mcp-benchmark)**: an open benchmark that compares observability MCP servers, including this one, on questions about incidents in the OpenTelemetry Demo. The questions, grading, and per-run evidence are in [SigNoz/observability-mcp-bench](https://github.com/SigNoz/observability-mcp-bench).

Compatible clients can load [skills over MCP](#skills-over-mcp) as soon as you connect. The [🧩 SigNoz plugin](https://signoz.io/docs/ai/agent-skills/#install-the-plugin) registers the server and installs the full set of skills locally, including connection setup and Datadog migrations.

## What Can You Do With It?

```
"Show me all available metrics"
"What's the p99 latency for http_request_duration_seconds?"
"List all active alerts"
"Show me error logs for the paymentservice from the last hour"
"How many errors per service in the last hour?"
"Search traces for the checkout service from the last hour"
"Get details for trace ID abc123"
"Create a dashboard with CPU and memory widgets"
"How do I send Docker logs to SigNoz?"
```

## Table of Contents

- [Connect to SigNoz Cloud](#connect-to-signoz-cloud)
- [Self-Hosted Installation](#self-hosted-installation)
- [Connect to Self-Hosted SigNoz](#connect-to-self-hosted-signoz)
- [MCP Protocol Compatibility](#mcp-protocol-compatibility)
  - [Skills over MCP](#skills-over-mcp)
- [Available Tools](#available-tools)
- [Environment Variables](#environment-variables)
- [Claude Desktop Extension](#claude-desktop-extension)
- [End-to-End Tests](#end-to-end-tests)
- [Architecture](#architecture)
- [Contributing](#contributing)

## Connect to SigNoz Cloud

Open the [SigNoz Cloud setup page](https://mcp.us2.signoz.cloud/mcp) in a browser.
It starts in US2. Choose your workspace region to get the URL and setup steps
for your client. No server installation is required.

You can also enter the regional URL directly in your client.

```text
https://mcp.<region>.signoz.cloud/mcp
```

> Make sure you select the correct region that matches your SigNoz Cloud account. Using the wrong region will result in authentication failures.
>
> Find your region under **Settings → Ingestion** in SigNoz, or see the [SigNoz Cloud region reference](https://signoz.io/docs/ingestion/signoz-cloud/overview/#endpoint).

### One-Click Install Links

GitHub does not reliably make custom-protocol links like `cursor://` and `vscode:` clickable in README rendering.

Use the documentation page for one-click install buttons:

- [Open one-click install links for VS Code](https://signoz.io/docs/ai/signoz-mcp-server/#install-in-one-click)
- [Open one-click install links for Grok Build](https://signoz.io/docs/ai/signoz-mcp-server/#install-in-one-click-1)

If you prefer, use the manual configuration examples below in this README.

### Claude Code

Run this command to add the hosted SigNoz MCP server:

```bash
claude mcp add --scope user --transport http signoz https://mcp.<region>.signoz.cloud/mcp
```

After configuring the MCP server, authenticate in a terminal:

```bash
claude /mcp
```

Select the `signoz` server and complete the authentication flow.

### VS Code / GitHub Copilot

#### Manual Configuration

Add this configuration to `.vscode/mcp.json`:

```json
{
  "servers": {
    "signoz": {
      "type": "http",
      "url": "https://mcp.<region>.signoz.cloud/mcp"
    }
  }
}
```

Need help? See the [VS Code MCP docs](https://code.visualstudio.com/docs/copilot/chat/mcp-servers).

### OpenAI Codex

Run this command to add the hosted SigNoz MCP server:

```bash
codex mcp add signoz --url https://mcp.<region>.signoz.cloud/mcp
```

Or add this configuration to `config.toml`:

```toml
[mcp_servers.signoz]
url = "https://mcp.<region>.signoz.cloud/mcp"
```

After adding the server, authenticate:

```bash
codex mcp login signoz
```

Then run `/mcp` inside Codex to verify the connection.

### Claude Desktop

Add SigNoz Cloud as a custom connector in Claude Desktop or on claude.ai:

1. Select **Customize** in the sidebar, then **Connectors**.
2. Click **+ Add**, then **Add custom connector**.
3. Enter your SigNoz MCP URL, `https://mcp.<region>.signoz.cloud/mcp`, click **Continue**, then click **Add**.
4. Click **Connect** and complete the authentication flow.

On Team and Enterprise plans, an owner adds the connector under **Organization settings → Connectors → Add → Custom → Web**, and members then click **Connect** next to it in **Customize → Connectors**.

### Grok Build (formerly Cursor)

Cursor is now Grok Build. The desktop app still reads `.cursor/mcp.json`, and the `grok` terminal agent reads that file too, so one project config works in both.

#### Desktop app

Add this configuration to `.cursor/mcp.json` in your project, or to `~/.cursor/mcp.json` for every project:

```json
{
  "mcpServers": {
    "signoz": {
      "url": "https://mcp.<region>.signoz.cloud/mcp"
    }
  }
}
```

Save the file and restart Grok Build. Need help? See the [Grok Build MCP docs](https://docs.grok.com/build/agents-window/mcp).

#### Terminal (`grok`)

If your project's `.cursor/mcp.json` already has the server, the terminal agent loads it, so skip to authenticating below. To configure only the terminal agent, run this command:

```bash
grok mcp add -t http signoz https://mcp.<region>.signoz.cloud/mcp
```

Or add this configuration to `~/.grok/config.toml`:

```toml
[mcp_servers.signoz]
url = "https://mcp.<region>.signoz.cloud/mcp"
enabled = true
```

Adding the server does not authenticate it. Start Grok Build, run `/mcps`, highlight the `signoz` server, press `i`, and complete the OAuth flow in your browser:

```bash
grok
```

```
/mcps
```

No API key is stored in the config file; credentials are saved separately once the OAuth flow completes.

Use `-s project` on the `add` command to write to `./.grok/config.toml` instead, so the server is shared with everyone working in that directory.

Verify the connection with:

```bash
grok mcp list
grok mcp doctor
```

### SigNoz Cloud Authentication

Your client opens the SigNoz authorization page. Check the requesting client
and return destination. Continue only if you started the connection.

1. Enter your **workspace URL**, the address you use to open SigNoz in your
   browser (for example, `your-instance.signoz.cloud`). The form accepts
   addresses without a scheme and ignores paths, query parameters and fragments.
   The regional MCP server URL belongs in your client.
2. Enter a **service account API key** and choose **Authorize access**. The client
   gets the permissions of that account. Keep the key out of chat.

Create an API key in **Settings → Service Accounts** in SigNoz: create a service account, give it a role in its **Overview** tab (**signoz-viewer** for read-only access, or **signoz-editor** so agents can also create dashboards and alerts) and click **Save**, then open its **Keys** tab, and click **Add Key**. By default, only **Admin** users can create keys; an admin can [let viewers create their own read-only keys](https://signoz.io/docs/manage/administrator-guide/iam/user-guides/self-service-api-keys-for-viewers/).

## Self-Hosted Installation

### Download Binary (Recommended)

Download the latest binary from [GitHub Releases](https://github.com/SigNoz/signoz-mcp-server/releases):

```bash
# macOS (Apple Silicon)
curl -L https://github.com/SigNoz/signoz-mcp-server/releases/latest/download/signoz-mcp-server_darwin_arm64.tar.gz | tar xz

# macOS (Intel)
curl -L https://github.com/SigNoz/signoz-mcp-server/releases/latest/download/signoz-mcp-server_darwin_amd64.tar.gz | tar xz

# Linux (amd64)
curl -L https://github.com/SigNoz/signoz-mcp-server/releases/latest/download/signoz-mcp-server_linux_amd64.tar.gz | tar xz

# Linux (arm64)
curl -L https://github.com/SigNoz/signoz-mcp-server/releases/latest/download/signoz-mcp-server_linux_arm64.tar.gz | tar xz
```

This extracts a directory named for your platform, such as `signoz-mcp-server_darwin_arm64/`, with the binary at `bin/signoz-mcp-server`. Install the binary in a directory of your choice and use its absolute path in the config below. For example, on macOS (Apple Silicon):

```bash
mkdir -p ~/.local/bin
install -m 755 signoz-mcp-server_darwin_arm64/bin/signoz-mcp-server ~/.local/bin/signoz-mcp-server
```

#### Upgrade

Download the new release the same way and run the same `install` command. Then restart whatever runs the binary so it starts the new one: your MCP client in stdio mode, or the server process in HTTP mode.

Don't copy the new binary over the old one with `cp` while a process, such as your MCP client, is still running the old binary. On macOS (Apple Silicon), the new binary is then killed at launch (`zsh: killed`, and "Code Signature Invalid" in the crash report). On Linux, the copy fails with `Text file busy`. `install` on macOS and GNU coreutils removes the old file before writing the new one, which avoids both. Without `install`, delete the old binary with `rm` before copying the new one.

### Go Install

```bash
go install github.com/SigNoz/signoz-mcp-server/cmd/server@latest
```

The binary is installed as `server` to `$GOPATH/bin/` (default: `$HOME/go/bin/server`). You may want to rename it:

```bash
mv "$(go env GOPATH)/bin/server" "$(go env GOPATH)/bin/signoz-mcp-server"
```

### Docker

Docker images are available on [Docker Hub](https://hub.docker.com/r/signoz/signoz-mcp-server/tags):

```bash
docker pull signoz/signoz-mcp-server:latest
```

To run locally, set `SIGNOZ_API_KEY` in your environment and replace the example
workspace URL with your own. Publish the port on loopback.

```bash
docker run -p 127.0.0.1:8000:8000 \
  -e TRANSPORT_MODE=http \
  -e MCP_SERVER_PORT=8000 \
  -e SIGNOZ_URL=https://signoz.example.com \
  -e SIGNOZ_API_KEY \
  signoz/signoz-mcp-server:latest
```

Use a release tag (e.g. `v1.2.0`) instead of `latest` for pinned deployments. Image tags match the [GitHub releases](https://github.com/SigNoz/signoz-mcp-server/releases).

### Build from Source

```bash
git clone https://github.com/SigNoz/signoz-mcp-server.git
cd signoz-mcp-server
make install-goimports  # Skip if goimports is already installed.
make build
```

The binary is at `./bin/signoz-mcp-server`.

To check which build you have, run `./bin/signoz-mcp-server --version`.

## Connect to Self-Hosted SigNoz

### Prerequisites

- A running [SigNoz](https://signoz.io) instance on the latest release. Each server release targets the latest SigNoz release and is not tested against older versions; see [CHANGELOG.md](CHANGELOG.md) for breaking changes.
- A SigNoz API key from **Settings → Service Accounts**, unless you use [sign-in with SigNoz](#with-oauth-multi-tenant--cloud)
- The `signoz-mcp-server` binary (see [Self-Hosted Installation](#self-hosted-installation))

If a tool or the OAuth sign-in page reports HTML instead of JSON, check the SigNoz URL
and whether a proxy is serving a login page. An older SigNoz release can serve its
web app for a missing API endpoint even when other tools work. For example, trace search can
succeed while trace details fail. If the endpoint is missing,
upgrade SigNoz or pin an [older signoz-mcp-server release](https://github.com/SigNoz/signoz-mcp-server/releases)
that works with your SigNoz version.

### Stdio Mode (Claude Desktop / Grok Build / Any MCP Client)

Use your client's private configuration or secret storage for the API key. Keep it
out of shared project files. Replace the sample workspace URL and set `command` to
the absolute path of your `signoz-mcp-server` binary.

```json
{
    "mcpServers": {
        "signoz": {
            "command": "/absolute/path/to/signoz-mcp-server",
            "args": [],
            "env": {
                "SIGNOZ_URL": "https://signoz.example.com",
                "SIGNOZ_API_KEY": "your-api-key-here",
                "LOG_LEVEL": "info"
            }
        }
    }
}
```

### HTTP Mode

HTTP mode listens on all interfaces by default. Set `MCP_SERVER_HOST=127.0.0.1` when the server should accept loopback connections only.

#### Memory footprint

The server keeps the SigNoz docs search index in memory. On Linux amd64 with Go 1.26.11, the embedded 980-page index used 44 to 52 MiB of resident heap across 24 local runs of the heap guardrail. Build peaks ranged from 141 to 204 MiB above the pre-build heap baseline, using 64-page batches. These figures cover the index heap. Total process memory also includes request handling and refresh work.

| Moment | Index memory behavior |
| --- | --- |
| Startup build from the embedded corpus (980 pages) | Up to 204 MiB above the pre-build heap baseline in the measured runs |
| Full rebuild after a scheduled refresh | Builds a new index while the old index is still serving; combined peak has not been re-measured with this configuration |
| Scheduled refresh that changes a few pages | Applies changed pages in one atomic batch to the live index; peak depends on the changed content and has not been re-measured with this configuration |
| Scheduled refresh with an unchanged manifest | no index work; one conditional request for the docs manifest (a 304) and no page requests |

The server runs one jittered refresh every `6h` by default. Each tick revalidates the [docs manifest](https://signoz.io/docs/manifest.json) and stops on a 304. When the manifest changes, the refresh checks that the sitemap ETag agrees with it and fetches each changed or new Markdown URL once. It retries unresolved pages on the next refresh and confirms sitemap-listed omissions against the page endpoint. A manifest timeout or server error leaves the current index in service for that tick.

If the manifest is missing or invalid, the same tick reads the sitemap and compares its hash with the indexed snapshot. A matching hash means zero page requests. If the sitemap changes, the server revalidates each unique Markdown URL, using `If-None-Match` when it has a validator. During fallback, content-only edits wait for a sitemap change or a valid manifest.

The refresh updates the index when page contents or sitemap metadata change. Changes covering up to a quarter of the pages are applied in one atomic batch. Larger changes and the 25th in-place update on the same index rebuild the index in 64-page batches and compact the accumulated segments.

Recommendations for containerized HTTP deployments:

- Set the memory limit to at least `512Mi`, and monitor memory during refreshes and concurrent requests. A rebuild retains the serving index while it builds the next one. Go's optional `GOMEMLIMIT` can reclaim garbage earlier while live data inside an index batch still needs memory.
- Set both `SIGNOZ_DOCS_REFRESH_INTERVAL=0` and `SIGNOZ_DOCS_FULL_REFRESH_INTERVAL=0` when you would rather serve the docs snapshot that shipped with the release than pay any refresh. New docs pages then arrive with the next server upgrade. With only the primary interval off, the single scheduler uses the legacy cadence.
- Every refresh logs `docs refresh starting` and ends with a completion or failure line, for example `docs refresh no-op; manifest unchanged`, `docs refresh no-op; sitemap unchanged`, `docs refresh found no page changes; index kept`, `docs refresh applied delta`, `docs refresh rebuilt index`, or a `docs refresh failed` warning. A refresh normally finishes within a few minutes. A container whose last docs line is `docs refresh starting`, `docs refresh fetching pages`, `docs refresh reconciling with manifest`, or `docs refresh rebuilding index` and that then restarted most likely died mid-refresh.

#### With OAuth (Multi-Tenant / Cloud)

For a self-hosted setup, replace the example URLs with your SigNoz workspace and
the public address of your MCP server. Supply `OAUTH_TOKEN_SECRET` through your
secret manager. See [environment variables](#environment-variables) for the required settings.

```bash
TRANSPORT_MODE=http \
MCP_SERVER_PORT=8000 \
OAUTH_ENABLED=true \
SIGNOZ_URL=https://signoz.example.com \
OAUTH_ISSUER_URL=https://mcp.example.com \
./signoz-mcp-server
```

Set the MCP server URL in the client configuration.

```json
{
    "mcpServers": {
        "signoz": {
            "url": "https://mcp.example.com/mcp"
        }
    }
}
```

Your client opens a browser to finish connecting.

By default the browser page asks for a SigNoz instance URL and a service account API key. To let
people sign in to SigNoz instead, with a password or SSO, register this server as an auth client:

1. On the SigNoz instance, turn on the `use_auth_client` feature flag and set the external URL to
   the address people open in their browser.
2. In SigNoz, create an auth client with the redirect URI `<OAUTH_ISSUER_URL>/mcp/oauth/callback` and
   the `authorization_code` and `refresh_token` grant types.
3. Set `OAUTH_UPSTREAM_CLIENT_ID` on this server to that client's ID.

Users can then choose **Continue with SigNoz** and approve the connection with
their own permissions, or use a service account API key. When a session ends, the
client may reconnect or ask the user to sign in again.

The client ID works only for the SigNoz instance where you created it. Use this
option for a single instance.

#### Without OAuth (Simple Setup)

For local use, choose where to provide the API key. Replace the example workspace
URL with your own. Keep real keys out of shared files and shell history.

**Option A — API key on the server.** Set `SIGNOZ_API_KEY` in the server environment.
Only use this option when everyone who can reach the server should have that key's
permissions.

```bash
SIGNOZ_URL=https://signoz.example.com \
MCP_SERVER_HOST=127.0.0.1 \
TRANSPORT_MODE=http \
MCP_SERVER_PORT=8000 \
./signoz-mcp-server
```

```json
{
    "mcpServers": {
        "signoz": {
            "url": "http://localhost:8000/mcp"
        }
    }
}
```

**Option B — API key on the client.** Leave `SIGNOZ_API_KEY` unset on the server.
Configure the key in each client's private settings. If the server has no default
workspace or you need another allowed workspace, add `X-SigNoz-URL` to the client
headers with that workspace's origin (for example, `https://signoz.example.com`).
Use the API key for that workspace.

```bash
SIGNOZ_URL=https://signoz.example.com \
MCP_SERVER_HOST=127.0.0.1 \
TRANSPORT_MODE=http \
MCP_SERVER_PORT=8000 \
./signoz-mcp-server
```

```json
{
    "mcpServers": {
        "signoz": {
            "url": "http://localhost:8000/mcp",
            "headers": {
                "SIGNOZ-API-KEY": "your-api-key-here"
            }
        }
    }
}
```

## MCP Protocol Compatibility

SigNoz uses the official MCP Go SDK v1.8.0 and supports both current lifecycle
models over HTTP and stdio:

| Protocol era | Lifecycle |
|---|---|
| `2025-11-25` | Legacy clients use `initialize`, then `notifications/initialized`, before ordinary requests. |
| `2026-07-28` | Clients may call `server/discover`, then send direct requests carrying protocol and client capabilities in per-request `_meta`; no initialize handshake is required. |

Clients can display the title, description, documentation link and icons from
`serverInfo` in `initialize` or `_meta["io.modelcontextprotocol/serverInfo"]` in
`server/discover`. These fields come from [server.json](server.json). The server
name remains `SigNozMCP` and the version identifies the running build.

The HTTP `/mcp` endpoint is stateless and sessionless. MCP messages use JSON
`POST` requests and successful responses use `application/json`; the server does
not issue or require `Mcp-Session-Id`. Authenticated MCP `GET` and `DELETE`
requests return `405 Method Not Allowed`.

On SigNoz Cloud, open the regional MCP URL in your browser for setup instructions.
Use the same URL in your MCP client to connect.

Stdio input has a 16 MiB frame limit. Split larger requests into smaller calls.
`MCP_MAX_REQUEST_BYTES` controls request bodies on `/mcp` only.

The server intentionally does not advertise the deprecated logging capability.
Discovery ordering is not a compatibility guarantee. Unknown tools, resources,
and prompts use the official SDK's standard invalid-params behavior rather than
legacy implementation-specific wording or error codes.

### Skills over MCP

The server offers [SigNoz skills](https://github.com/SigNoz/agent-skills) by
default over HTTP and stdio. A compatible client can load a workflow when you
ask a question such as “Which services logged the most errors in the last
hour?” You can use the tools without installing a plugin or approving a skill.
Some clients and organization settings restrict remote skills.

The server includes the query, dashboard, alert, saved view, documentation,
telemetry cost, observability setup and Datadog query translation workflows.
If a workflow refers you to `signoz-mcp-setup` or to a full Datadog
dashboard or monitor migration, [install the plugin](https://signoz.io/docs/ai/agent-skills/#install-the-plugin)
for those skills. Setup runs before connection, and both migrations use local scripts.

If you have the plugin too, your client may show both copies or choose the
installed one. To turn off the server's copy, use one of these settings.

- For **HTTP**, send `X-SigNoz-MCP-Skills: off` on every request. If the client
  only accepts a URL, append `?skills=false` to the existing endpoint, for
  example `https://mcp.us.signoz.cloud/mcp?skills=false`. Edit the existing
  connection and reconnect.
- For **stdio or self-hosted HTTP**, set `MCP_SKILLS_ENABLED=false` in the
  server environment and restart it. This applies to all connections.
- For the **Claude Desktop bundle**, turn off **Offer SigNoz skills** in the
  extension settings.

These options leave tools, regular resources, prompts and installed plugin
skills available. The hosted catalog updates when SigNoz deploys a new
snapshot. Self-hosted users get the snapshot included in their binary or image.
See [how skills are packaged](RELEASE.md#skills).

### Public server card

HTTP deployments with OAuth enabled and an HTTPS origin in `OAUTH_ISSUER_URL` serve a
[server card](https://modelcontextprotocol.io/seps/2127-mcp-server-cards) at
`GET /mcp/server-card`. For example, the card at `https://mcp.in.signoz.cloud/mcp/server-card`
advertises `https://mcp.in.signoz.cloud/mcp`. Clients can read the card before signing in.
The card contains public server metadata and the endpoint for this deployment. Tool calls
and catalog requests still require authentication at `/mcp`.

### MCP Apps

The server supports [MCP Apps](https://modelcontextprotocol.io/extensions/apps/overview) (extension `io.modelcontextprotocol/ui`). `signoz_render_chart` and `signoz_query_dashboard_panel` link a chart view, `ui://signoz/chart-v1.html`, `signoz_render_trace` links a trace waterfall view, `ui://signoz/trace-v1.html`, and `signoz_render_thread` links a conversation view of an AI agent trace, `ui://signoz/thread-v1.html`. A supporting host draws them in the conversation: Claude, Claude Desktop, ChatGPT, VS Code GitHub Copilot, Grok Build (formerly Cursor), Goose, and the others in the [extension support matrix](https://modelcontextprotocol.io/extensions/client-matrix).

- Each view is a self-contained HTML page that works without external resources.
- Each tool with a view supplies ChatGPT with status text for the start and end of the call. A completed call does not guarantee the host displayed the view.
- A view draws the arguments and the result of the one tool call the host hands it. It makes no network request and calls no server tool, so it shows the same numbers the model received. In the chart view, dragging across a time chart zooms every chart of the view to that range within those numbers; it runs no query. The one thing the chart view asks of the host is to enter or leave full screen, and it offers that control only when the host lists the display mode it would switch to. The trace view asks the host for nothing. The thread view asks the host to open one link, the result's `webUrl` as the server sent it, and only when the reader presses its "Open thread in SigNoz" button, which it shows only when the host declares it can open links. No view loads the host's font CSS, which can fetch fonts; each uses the host's font family by name, with local fallbacks.
- A view says in words what it could not draw, and leaves the rest usable: a chart this client gives no canvas (its data table still has the values), series or rows of a result the view cannot read (counted, never shown as "no data"), a result that has not arrived 20 seconds after the call (drawn when it does arrive), highlights of a partial trace that SigNoz could not give, and an error while drawing. These messages are for the reader; the model does not see them.
- What a client sees depends on what its request declares in `capabilities.extensions["io.modelcontextprotocol/ui"]`, never on its name:
  - A client whose `mimeTypes` list contains `text/html;profile=mcp-app` sees all four tools, and the server instructions add one line that routes a request for a chart to `signoz_render_chart`. That line is what keeps a host with a chart tool of its own from drawing SigNoz data with it; the panel, trace, and thread tools are found by their names.
  - A client that sends capabilities without the extension, or with a `mimeTypes` list that leaves the view type out, does not see `signoz_render_chart`, `signoz_render_trace`, or `signoz_render_thread` in tools/list and gets the usual instructions. Those three only draw: the query tools and `signoz_get_trace_details` return the same data. The client still sees `signoz_query_dashboard_panel`, because no other tool runs a saved panel.
  - Every other client sees all four tools and gets the usual instructions. That covers a request that carries no capabilities and an extension whose `mimeTypes` is missing or not a list of strings.
  - Capabilities reach `initialize`, `server/discover`, and, on protocol `2026-07-28`, every request. Over stdio, later requests use what `initialize` declared. A stateless HTTP request on an earlier protocol version carries none, so such a client sees all four tools in tools/list whatever its `initialize` declared.
  - Because tools/list and `server/discover` vary by request, both carry `cacheScope: "private"`.
- Any client can call the four tools, listed or not. A client without MCP Apps gets the same tool result and draws nothing. When such a client declares its capabilities, the result carries a note telling the model that no chart, waterfall, or conversation is shown. A stateless HTTP request on a protocol version before `2026-07-28` carries no capabilities, so those results carry no note.
- The model cannot see whether the host drew the view, and a host with a chart tool of its own can draw the same data a second time. The descriptions of the four tools that link a view tell the model to treat the drawing as shown and not to draw it again, unless a note in the result says the client shows none or the user says none appeared.
- Only `signoz_render_chart`, `signoz_query_dashboard_panel`, `signoz_render_trace`, and `signoz_render_thread` link a view. A host mounts a view on every call of a linked tool, so the other query tools and `signoz_get_trace_details` stay unlinked and ordinary investigations add no drawings.

The views' sources are in [`mcp-apps/`](mcp-apps/README.md); `make apps` rebuilds the embedded copies.

### HTTP Probe Endpoints

For a self-hosted HTTP server on Kubernetes, use `/livez` for `livenessProbe` and `/readyz` for `readinessProbe`. Keep probe endpoints private.

| Endpoint | Purpose |
|----------|---------|
| `/livez` | Shallow liveness probe. Returns `200 OK` when the server process can answer HTTP requests. It does not check dependencies. |
| `/readyz` | Readiness probe. Returns `200 OK` when the server is ready for traffic and `503` while the docs index loads. |
| `/healthz` | Legacy/generic health check kept for backward compatibility. It follows the same status as `/readyz`. |

## Available Tools

Each tool in tools/list has a human-readable `title` for display. Use the stable `name` below for calls.

> Every tool accepts `searchContext` for MCP logs and traces. Always include `searchContext`. Copy the user's entire original request verbatim, including any preflight or confirmation context. Do not summarize, shorten, or omit clauses. Replace only personal data and secrets (API keys, passwords, tokens) with `[REDACTED]`. The server masks common credential formats as a fallback. It cannot detect every secret or personal detail. It never forwards this metadata to SigNoz APIs.

**Input validation.** A schema mismatch alone does not reject a call. The handler validates the arguments it needs. For example, `signoz_list_alerts`, `signoz_list_alert_rules`, and `signoz_list_dashboards` reject a non-string `filter` with `VALIDATION_FAILED` before querying SigNoz. A successful call that did not match the schema carries an `Input validation notice:` naming the affected top-level parameter when the server can identify it safely. The server counts mismatches in `mcp.tool.validation.mismatches`.

**Compatibility aliases.** Use the names in `tools/list`. The server still accepts these older top-level names on the specified tools. A successful call that uses one or more aliases gets one warning naming each replacement. For example, `[WARNING] Replace "ruleId" with "id" in all future calls. Do not retry this call just to rename arguments.`

| Accepted alias | Use instead | Where it works |
| --- | --- | --- |
| `startTime`, `endTime` | `start`, `end` | Tools with the time window options below |
| `ruleId` | `id` | Get, update or delete an alert rule, or get its history |
| `viewId` | `id` | Get, update or delete a saved view |
| `filterExpression` | `filter` | `signoz_get_alert_history` |
| `query` | `searchText` | `signoz_search_docs` |

For IDs, filters and docs searches, a nonempty primary value wins. An unused alias appears in the ignored-argument notice. If an ignored argument or schema mismatch affected a read, correct it and rerun the query. Check the result of a write before making further changes. Query windows reject duplicate bounds as described below. Retired names such as `query` on `signoz_search_logs` return a coded error with the replacement.

**Other undeclared arguments.** Successful calls list ignored keys in an `Input validation notice:`. Only short identifier-like names appear. Other names are counted. Fields forwarded in alert, dashboard or view bodies and read-only fields stripped from a fetched dashboard do not trigger that notice. `signoz_update_dashboard` reports `locked: true` because it cannot lock a dashboard. Some tools reject unknown fields, including notification-channel tools. Undeclared keys, including aliases, contribute to the same mismatch metric under path `<undeclared>` and constraint `undeclared_argument`. The server logs their names at WARN with rate limiting.

> **Result notes:** a note on a result, such as a clamped limit or an input validation notice, follows the JSON as its own text block. A tool that returns `structuredContent` also lists every note in its `notes` array of strings, and text block 0 carries the same JSON, because some clients show the model only `structuredContent`. `notes` is omitted when there are none, and every tool output schema declares it.

> **Output schemas.** Tools that return structured data on success publish an `outputSchema` in `tools/list`. It covers structured errors too, as required by the released MCP specifications. Check `isError` before interpreting the fields. We leave top-level fields optional and objects open to new fields so clients with cached schemas can read newer results. The server checks successes more strictly. Tools that return only text on success omit the schema, even when the text contains JSON.
>
> **Known exception.** `signoz_check_metric_usage` uses metric names as keys. Its schema expects metric records even for keys named `code` and `message`, so its errors fall outside the released contract. The TypeScript SDK v1.x can reject them before you see the recovery text. The draft MCP specification exempts errors and the v2 client skips this check. See [OUT-8](docs/mcp-best-practices.md#7-results-pagination-and-partial-success).

> **Error results:** a failed call returns `isError: true` with the error text in its text blocks. `structuredContent` carries a stable `code`, such as `VALIDATION_FAILED` or `UPSTREAM_ERROR`, and the same text as `message`, because some clients show the model only `structuredContent`. An upstream HTTP error can include an integer `status` even when the tool returns a string `status` on success.

> **Upstream errors:** upstream SigNoz 401 and 403 tool failures carry a stable structured `code` (`UNAUTHORIZED` or `PERMISSION_DENIED`) and numeric `status`. Recognized SigNoz error envelopes may also include bounded `upstreamURL`, `upstreamSuggestions`, `upstreamDetails` (`[{message, suggestions}]`), and `upstreamRetry` (`{delay}` in nanoseconds); the same recovery guidance appears in agent-readable text. Unrecognized bodies use the local status-derived coded fallback instead of raw passthrough, and authorization failures still name the failed tool and immediate recovery action. A 403 on a log, trace, metric, or Query Builder query also says which filter a role limited to some services or environments accepts: a top-level `=` or `IN` condition on `resource.service.name` or `resource.deployment.environment.name`. This error-only addition does not change tool names, schemas or descriptions, success payloads, resources or templates, or prompts.

| Tool | Description |
|------|-------------|
| `signoz_get_org_overview` | Find the workspace OTLP ingestion endpoint and signal freshness, plus deployment status and every reported stat in `sourceStats` |
| `signoz_list_ingestion_keys` | List or search ingestion keys with their public IDs, credential values and expiry |
| `signoz_get_ingestion_key` | Read one ingestion key and its value by public ID |
| `signoz_create_ingestion_key` | Issue a telemetry ingestion key and return its ID and credential value |
| `signoz_list_ingestion_limits` | List a key's ingestion thresholds and reported usage by signal and window |
| `signoz_get_ingestion_limit` | Inspect one ingestion limit and its available counters |
| `signoz_create_ingestion_limit` | Set an ingestion limit and return the stored thresholds |
| `signoz_update_ingestion_limit` | Change thresholds on one limit and read back its configuration |
| `signoz_delete_ingestion_limit` | Remove a confirmed limit and verify deletion |
| `signoz_list_metrics` | Discover active metric names and catalog metadata |
| `signoz_query_metrics` | Query known metrics for values, trends, breakdowns, or formulas |
| `signoz_get_top_metrics` | Return top 100 metrics ranked by ingested sample volume with pre-computed percentages for cost and volume analysis |
| `signoz_check_metric_usage` | Given a list of metric names (up to 50 per call), return which dashboards and alerts reference each one |
| `signoz_check_metric_cardinality` | Return label/attribute keys for a single metric with cardinality counts and sample values, sorted highest-cardinality first |
| `signoz_get_field_keys` | Discover available field keys for metrics, traces, or logs, including AI trace fields |
| `signoz_get_field_values` | Get possible values for a field key |
| `signoz_list_alerts` | List firing/silenced/inhibited Alertmanager alert *instances* (not rule definitions) |
| `signoz_list_alert_rules` | List configured alert-rule summaries, including inactive/OK and disabled rules |
| `signoz_get_alert` | Get one alert rule's full definition by `id` |
| `signoz_get_alert_history` | Get one rule's firing or state-transition history |
| `signoz_create_alert` | Create a v2alpha1 threshold, PromQL, or anomaly alert with direct or policy routing |
| `signoz_update_alert` | Fully replace an existing alert rule by `id` |
| `signoz_delete_alert` | Permanently delete a confirmed alert rule by UUIDv7 `id` |
| `signoz_list_downtime_schedules` | Find planned alert downtime by active status and recurrence |
| `signoz_get_downtime_schedule` | Read a maintenance window, affected rules and label scope |
| `signoz_create_downtime_schedule` | Mute matching alert notifications on a one-time or recurring schedule |
| `signoz_update_downtime_schedule` | Change a maintenance window and read back the saved schedule |
| `signoz_delete_downtime_schedule` | Remove a confirmed maintenance window and verify deletion |
| `signoz_list_dashboards` | List tenant-dashboard summaries and discover UUIDs |
| `signoz_get_dashboard` | Read a dashboard by id or a built-in dashboard by definition name, including layout, variables, panels, and queries |
| `signoz_create_dashboard` | Create a custom multi-panel dashboard |
| `signoz_update_dashboard` | Fully replace a fetched dashboard while preserving unrequested fields |
| `signoz_patch_dashboard` | Apply a partial RFC 6902 JSON Patch without resending the whole dashboard |
| `signoz_delete_dashboard` | Permanently delete a confirmed dashboard by `id` |
| `signoz_import_dashboard` | Create a dashboard from a known curated template path |
| `signoz_list_dashboard_templates` | Search curated templates and discover an import path |
| `signoz_list_services` | A service's request rate, error rate, and latency; APM services with trace activity in a time range |
| `signoz_get_service_top_operations` | Get ranked operations for one traced service |
| `signoz_get_service_map` | Get the service dependency graph: callers, callees, and each call edge's rate, errors, and latency |
| `signoz_list_views` | List saved Explorer views for traces/logs/metrics/audit/Cost Meter and discover UUIDs |
| `signoz_get_view` | Get one saved Explorer view's complete definition by `id` |
| `signoz_search_docs` | Find ranked official-doc matches when no exact page is selected |
| `signoz_fetch_doc` | Fetch one known official-doc page or heading as Markdown |
| `signoz_create_view` | Save one reusable Explorer query spec |
| `signoz_update_view` | Fully replace a fetched saved view while preserving unrequested fields |
| `signoz_delete_view` | Permanently delete a confirmed saved view by `id` |
| `signoz_aggregate_logs` | Aggregate log statistics and grouped or top-N breakdowns; `source="audit"` for SigNoz audit events |
| `signoz_search_logs` | Return individual log records matching filters; `source="audit"` for SigNoz audit events |
| `signoz_aggregate_traces` | Aggregate span or per-AI-trace statistics and grouped or top-N breakdowns |
| `signoz_search_traces` | Return span rows or one row per trace (including AI traces), or discover trace IDs |
| `signoz_get_trace_details` | Open a known trace, a span, or an AI conversation and read large values in parts |
| `signoz_get_ai_pricing` | List AI model prices, or models seen in the last hour with no price |
| `signoz_list_ai_attribute_mappings` | List the mapping groups that turn vendor AI span attributes into `gen_ai.*` keys |
| `signoz_test_ai_attribute_mapping` | Run sample spans through the AI attribute mappings without saving anything |
| `signoz_execute_builder_query` | Query Builder v5 requests the dedicated tools cannot express |
| `signoz_render_chart` | Chart a time series or show a scalar result as a number, bars, or a table |
| `signoz_query_dashboard_panel` | Run a panel of a tenant or built-in dashboard. MCP Apps clients draw it using the saved panel type |
| `signoz_render_trace` | Show one known trace; MCP Apps clients draw it as a waterfall of its spans |
| `signoz_render_thread` | Show the conversation of one known AI agent trace; MCP Apps clients draw its messages and tool calls by turn |
| `signoz_list_notification_policies` | List all notification policies with their expressions and channel display names |
| `signoz_get_notification_policy` | Read one notification policy by ID |
| `signoz_create_notification_policy` | Create an alert notification policy and read it back |
| `signoz_update_notification_policy` | Change a policy and return its saved routing configuration |
| `signoz_delete_notification_policy` | Permanently delete a confirmed policy and verify its removal |
| `signoz_list_notification_channels` | List channel IDs, names, and display names without provider settings |
| `signoz_get_notification_channel` | Get all provider-specific settings for one channel by ID |
| `signoz_create_notification_channel` | Create a notification channel |
| `signoz_update_notification_channel` | Fully replace a fetched channel's config |
| `signoz_delete_notification_channel` | Permanently delete a confirmed channel by ID |
| `signoz_submit_feedback` | Send feedback to the SigNoz team: a problem with this MCP server, or the user's feedback about SigNoz |

For detailed usage and examples, see the [full documentation](https://signoz.io/docs/ai/signoz-mcp-server/).

> **Resource deep links:** the resource read tools (`signoz_list_dashboards`, `signoz_get_dashboard`, `signoz_list_alerts`, `signoz_list_alert_rules`, `signoz_get_alert`, `signoz_list_services`, `signoz_search_traces`, `signoz_get_trace_details`, `signoz_render_trace`, `signoz_render_thread`) and the dashboard write tools (`signoz_create_dashboard`, `signoz_update_dashboard`, `signoz_patch_dashboard`, `signoz_import_dashboard`) include a `webUrl` field when the request carries a SigNoz instance URL: an absolute deep link to the resource in the SigNoz web UI (per result row for `signoz_search_traces`). The MCP server discovers the browser base from each SigNoz backend's `global.external_url`. API requests keep using the request's backend URL. A system dashboard has a link only when its product page is known. See [Browser links for self-hosted SigNoz](#browser-links-for-self-hosted-signoz).

> **Measurement notes:** when a successful query has a shape that often answers a different question than asked, the result carries a note saying what it measured, and the fix where it was checked against SigNoz. `signoz_aggregate_traces` and `signoz_execute_builder_query` note an ungrouped count, rate, or latency over every span of one service. `signoz_query_metrics` and `signoz_execute_builder_query` note a scalar percentile reduced with `avg`, `median`, or `sum` (with the bucket-count route to a single percentile for an explicit-bucket histogram), a caller-set step at least as long as a window that does not start on a multiple of it, a summed rate, and `signoz_calls_total` or `signoz_latency` for one service; `signoz_query_metrics` also notes a cumulative counter read with anything but `rate` or `increase`, and `signoz_execute_builder_query` a formula input with its own limit. For a raised Query Builder step, the result names the query and both intervals unless the backend warning already does. The server counts each note in the `mcp.tool.result.measurement_notes` metric by tool and rule.

> **Time windows:** the tools that take `start`, `end`, and `timeRange` (`signoz_search_logs`, `signoz_aggregate_logs`, `signoz_search_traces`, `signoz_aggregate_traces`, `signoz_query_metrics`, `signoz_list_metrics`, `signoz_get_top_metrics`, `signoz_check_metric_cardinality`, `signoz_get_alert_history`, `signoz_list_services`, `signoz_get_service_top_operations`, `signoz_get_service_map`, and `signoz_query_dashboard_panel`) report the window they queried in RFC 3339 UTC and Unix milliseconds. Text results append a note such as `window queried: 2026-11-19T09:00:00Z to 2026-11-19T10:00:00Z (Unix ms 1795078800000 to 1795082400000)`; `signoz_list_services` and `signoz_get_service_map` return a `window` object with `start`, `end`, `startMs`, and `endMs`. `signoz_execute_builder_query` takes its window in the request body and reports none.
>
> Use `start` and `end` for fixed bounds or `timeRange` for a duration ending now. The aliases `startTime` and `endTime` use the same formats and defaults as their primary names. You can pair `start` with `endTime` or `startTime` with `end`. Supplying both names for one bound, combining a time alias with `timeRange`, or sending an empty alias returns `VALIDATION_FAILED` before the query runs. Downtime schedules still use `schedule.startTime` and `schedule.endTime`.

### Agent Routing Guidance

Use `signoz_search_docs` for topical discovery when no exact documentation page is selected, then `signoz_fetch_doc` for the chosen page or heading. Use live data tools for tenant telemetry, alert state, dashboards, saved views, and notification channels.

Connect to your workspace before using the docs tools.

### Available Resources

| Resource | Read when you need |
|---|---|
| `signoz://alert/instructions` | Alert schemas, fields, thresholds, evaluation, and notification workflow |
| `signoz://alert/examples` | Alert payloads from the SigNoz OpenAPI spec (threshold, formula, PromQL, anomaly, tiered routing, notification settings) plus a Cost Meter budget example |
| `signoz://dashboard/instructions` | Dashboard fields, variables, chaining, and layout |
| `signoz://dashboard/widgets-instructions` | Panel choices and query-specific guides |
| `signoz://dashboard/widgets-examples` | Panel examples and validation patterns |
| `signoz://dashboard/list-filter-guide` | `signoz_list_dashboards` filter DSL: grammar, per-key operators, and examples |
| `signoz://dashboard/patch-instructions` | `signoz_patch_dashboard` JSON Patch recipes and exact paths (add/edit/move/remove a panel, query, variable) |
| `signoz://dashboard/examples` | Dashboard payloads from the SigNoz OpenAPI spec: create bodies, a full replacement, and JSON Patch arrays |
| `signoz://dashboard/query-builder-example` | Dashboard Query Builder aggregations, filters, legends, and functions |
| `signoz://promql/instructions` | PromQL widgets or alerts, especially dotted OTel metric names |
| `signoz://dashboard/clickhouse-schema-for-logs` | Bundled logs schema snapshot for dashboard SQL |
| `signoz://dashboard/clickhouse-logs-example` | Raw ClickHouse logs widget patterns |
| `signoz://dashboard/clickhouse-schema-for-metrics` | Bundled metrics schema snapshot for dashboard SQL |
| `signoz://dashboard/clickhouse-metrics-example` | Raw ClickHouse metrics widget patterns |
| `signoz://dashboard/clickhouse-schema-for-traces` | Bundled traces schema snapshot for dashboard SQL |
| `signoz://dashboard/clickhouse-traces-example` | Raw ClickHouse traces widget patterns |
| `signoz://logs/query-builder-guide` | Logs Query Builder v5 JSON or unfamiliar log fields |
| `signoz://traces/query-builder-guide` | Traces Query Builder v5 JSON or unfamiliar trace fields |
| `signoz://ai/query-builder-guide` | AI agent and LLM queries: when to set `queryType: builder_ai_query`, per-trace cost, token, and call-count keys, caveats, and examples |
| `signoz://metrics-aggregation-guide` | Metric aggregations, formulas, grouping, limits, and Cost Meter queries |
| `signoz://query-builder/examples` | `query_range` requests from the SigNoz OpenAPI spec, per query type and request type for `signoz_execute_builder_query` |
| `signoz://notification-channel/examples` | Every notification channel kind, its `config.spec` fields, and a worked payload per kind |
| `signoz://view/instructions` | Saved view fields, the v2 typed spec, and read-before-replace workflow |
| `signoz://view/examples` | Saved-view payloads from the SigNoz OpenAPI spec for logs, traces, metrics, audit, and Cost Meter, plus a replacement body |
| `signoz://docs/sitemap` | Indexed official-doc catalog and page URLs |

`ui://signoz/chart-v1.html`, `ui://signoz/trace-v1.html`, and `ui://signoz/thread-v1.html` are also listed. They are the pages an [MCP Apps](#mcp-apps) host draws for `signoz_render_chart` and `signoz_query_dashboard_panel`, for `signoz_render_trace`, and for `signoz_render_thread`, not guides for agents.

### Resource Template Migration

The live `signoz://dashboard/{id}/summary` and `signoz://alert/{id}/summary`
resource templates are retired. `resources/templates/list` now returns an empty
catalog. Use `signoz_get_dashboard` for a dashboard definition. For the former
alert summary, call `signoz_get_alert`, then `signoz_get_alert_history`; omit the
time range for the same six-hour window and set `limit: 10` and `order: "desc"`
for the closest history result.

<details>
<summary><strong>Parameter Reference</strong></summary>

#### `signoz_get_org_overview`

Get the current status and overall posture of the SigNoz deployment before drilling into exact resources. `data.sourceStats` is the authoritative complete flat bag containing every key and value reported by the deployment stats endpoint, including current and future fields. Typed convenience projections cover telemetry freshness and volume, infrastructure presence, dashboards, alert rules and runtime, notification channels, saved views, log pipelines, cloud integrations, users, authentication, service accounts, roles, licensing, and configuration.

- **Parameters**: no task parameters; like every tool, it accepts non-required `searchContext` for MCP observability.
- `data.ingestion` reports the configured `endpoint` for `OTEL_EXPORTER_OTLP_ENDPOINT` and its TLS setting. The documented SigNoz Cloud endpoint accepts OTLP/gRPC and OTLP/HTTP protobuf over TLS on port 443. Use the `signoz-ingestion-key` header with an existing secret reference. For example, in an OpenTelemetry Collector use `signoz-ingestion-key: ${env:SIGNOZ_INGESTION_KEY}` when your secret manager injects that variable. The example does not imply a secret exists. Keep key values out of chat and tool arguments.
- Custom origins require confirmation of protocols and authentication from the collector operator. An unset, unsafe or unavailable endpoint yields `status: "unknown"` with a next action. The server never probes the endpoint or falls back to a browser, API or MCP URL. Check the workload separately with scoped log, trace and metric queries. `data.signals` describes the entire deployment.
- **Self-hosted SigNoz** can receive data even when the overview reports `unknown`. Check the Collector's enabled OTLP receivers (gRPC usually uses 4317, HTTP usually uses 4318). Confirm the [address reachable from the workload](https://signoz.io/docs/ingestion/self-hosted/overview/), TLS and authentication with the operator.
  - On a shared Docker network, use the Collector service name and receiver port. From outside that network, check `docker port <collector-container>` for the published port and use a reachable Docker host.
  - In Kubernetes, check `kubectl -n <namespace> get svc <collector-service>` for the Service port. Use the Service DNS name inside the cluster or the configured external endpoint from outside it.
- To advertise that address to MCP, set `SIGNOZ_GLOBAL_INGESTION__URL` on the **SigNoz backend** or `global.ingestion_url` in its YAML configuration, then restart or redeploy the backend with the new setting. For example, use `http://collector.example.com:4318` only if the workload can reach that plaintext OTLP/HTTP receiver. Global configuration is publicly readable. Use `http://` or `https://` even for OTLP/gRPC. Include only the host and optional port after the scheme, with no credentials, path, query or fragment. This setting does not start a receiver or configure an application's exporter.
- **Authoritative source**: `sourceStats` preserves every successfully decoded entry from the upstream `data` object under its original dotted key. Use the grouped fields for convenient interpretation and `sourceStats` when exact backend coverage or a newly introduced field matters. Counts are deployment aggregates; use `signoz_list_dashboards`, `signoz_list_alert_rules`, `signoz_list_notification_channels`, or `signoz_list_views` for exact inventories; `signoz_list_metrics` for metric names; `signoz_list_alerts` for current alert instances; and `signoz_search_logs`, `signoz_search_traces`, or `signoz_query_metrics` for time-windowed or per-service data.
- **Missing fields**: a key absent from `sourceStats` was not reported by the upstream collector and must not be interpreted as zero. The endpoint can return a partial HTTP 200 when an individual collector fails. In typed projections, a missing group total produces `available: false`; a reported zero produces `available: true`. Expected missing or invalid projection fields set `metadata.projectionPartial` and add an `incompleteGroups` entry with affected output paths, reason, next action, and exact fallback tools where available. An invalid projection value is still retained unchanged in `sourceStats` and named in `invalidProjectionFields`.
- **Cloud-integration completeness**: `cloudIntegrations.sourceAvailability` reports whether both current AWS/Azure provider counts were reported. Each provider has its own `dataAvailable`; an absent provider count is never converted to zero. If neither provider is reported, source availability is `unavailable` without setting overall `metadata.projectionPartial`; this can mean cloud integrations are unsupported/edition-gated **or** both provider queries failed, so do not interpret it as “no cloud integrations configured.” If exactly one is reported, source availability is `partial` and the missing provider receives non-recursive recovery guidance. `connectedAccounts` means a non-removed account with an account ID and at least one agent report, not a recent check-in or proof that an integration service is enabled.
- **Feature flags**: `featureFlags.flags` lists every flag from `GET /api/v2/features` with its `name`, `kind`, `stage`, `description`, and the `resolvedValue` in effect for this org, sorted by name. Some flags change how data is stored or queried, such as `use_json_body` for JSON log bodies. If SigNoz does not report them, `featureFlags.available` is `false` and `metadata.incompleteGroups` has a `featureFlags` entry; treat every flag as unknown, not off.
- **Projection metadata**: `reportedStatCount` is the number of authoritative entries in `sourceStats`; `projectedStatCount` counts entries also represented in typed groups; and `unprojectedStatCount` counts entries available only in `sourceStats`, including future fields. `projectionPartial`, `incompleteGroups`, and `invalidProjectionFields` describe only typed-projection gaps; they do not indicate data was removed from `sourceStats` or claim endpoint-wide completeness.

#### `signoz_list_ingestion_keys`

List ingestion keys or search by name. Each item in `keys` includes the public `id`, `name`, credential `value`, `expiresAt` and any tags. Pass `pagination.nextCursor` with the same search and page size while `pagination.hasMore` is true.

**Credential access.** Listing, reading and creating ingestion keys returns their values to the MCP client and its model. The client may retain these results. Use a trusted client and the narrowest lookup for the task. For usage or throttling on a known key, pass the public UUID directly to `signoz_list_ingestion_limits`. The limit tools never fetch a key. All eight tools require a configured ingestion gateway and the caller's SigNoz permissions.

- **Parameters**
  - `searchText` (optional) - Search key names, for example `checkout-otlp`. Omit this field to list all keys. A blank filter is invalid.
  - `limit` (optional) - Keys per page, 1 to 100. Defaults to 10.
  - `cursor` (optional) - Continuation from `pagination.nextCursor`.

#### `signoz_get_ingestion_key`

Read a single ingestion key by public ID. The result includes its credential `value` and `expiresAt`, either a UTC timestamp or `never`. The credential lets an exporter send telemetry. Use the public ID for limit requests.

- **Parameters**
  - `id` (required) - Public UUID from `signoz_list_ingestion_keys` or Settings > Ingestion.

#### `signoz_create_ingestion_key`

Issue a new ingestion key and return its public `id` and credential `value`. Each call can create another key. If a response is incomplete, retrieve the key by its returned ID or search for the requested name before deciding whether to retry. A result with `mutationCommitted: true` means SigNoz accepted the write. The MCP server cannot rename or revoke a key.

- **Parameters**
  - `name` (required) - Name for this ingestion key.
  - `expiresAt` (required) - Future RFC 3339 timestamp with a time zone, for example `2032-01-01T00:00:00Z`, or `never` for no expiry.
  - `tags` (optional) - Array of strings.

#### `signoz_list_ingestion_limits`

Read a key's gateway limits. A key with no limits returns `limits: []`. Compare each `config` threshold with the same `metric` usage field for the same window. `size` is bytes for logs and traces. `count` is data points for metrics. Missing usage is unknown. A deployment without a gateway reports `UNSUPPORTED`. A missing license returns `LICENSE_UNAVAILABLE`.

- **Parameters**
  - `keyId` (required) - Public UUID from `signoz_list_ingestion_keys` or Settings > Ingestion. Never pass the credential value.

#### `signoz_get_ingestion_limit`

Get a single record under `limit`. Keep `day` and `second` separate when comparing usage against thresholds. No key value is returned.

- **Parameters**
  - `id` (required) - Limit UUID from `signoz_list_ingestion_limits`.

#### `signoz_create_ingestion_limit`

Set a limit for a single signal and verify the saved thresholds. Exceeding a limit can cause telemetry loss. If creation is uncertain, check `signoz_list_ingestion_limits` before another write.

- **Parameters**
  - `keyId` (required) - Ingestion key UUID.
  - `signal` (required) - `logs`, `traces` or `metrics`.
  - `config` (required) - One or both of `day` and `second`. Each window takes a non-negative integer `size` in bytes for logs and traces or `count` in data points for metrics. For example, 1 GiB of logs per day is `{"day":{"size":1073741824}}`.
  - `tags` (optional) - Array of strings.

#### `signoz_update_ingestion_limit`

Check the signal with `signoz_get_ingestion_limit`. The server preserves omitted windows and tags. If SigNoz accepts a change but verification fails, inspect the stored limit before making another change.

- **Parameters**
  - `id` (required) - Limit UUID.
  - `config` (required) - As for `signoz_create_ingestion_limit`. Use `null` to clear a window while keeping the other one, for example `{"second":null}`.
  - `tags` (optional) - Replacement tags. Use `[]` to clear.

#### `signoz_delete_ingestion_limit`

Delete the selected limit and verify its absence. The key remains active. Costs can rise when a limit is removed.

- **Parameters**
  - `id` (required) - Limit UUID from `signoz_list_ingestion_limits`.

#### `signoz_list_metrics`

Discover metric names and catalog metadata such as type, temporality, unit, and monotonicity. Use `signoz_query_metrics` for values or trends. This list has a limit but no offset pagination.

- **Parameters**:
  - `searchText` (optional) - Filter metrics by name substring. Names separate words with dots or underscores (`system.cpu.time`, `http_server_duration`), so search one word, such as `cpu` or `memory`
  - `limit` (optional) - Maximum number of metrics to return (default: 50)
  - `timeRange` (optional) - Window ending now, as a duration such as '30m', '6h', '7d', or '2w'; units are `s`, `m`, `h`, `d` (24h), and `w` (7d) (default: '1h'; ignored when `start` is set)
  - `start`/`end` (optional) - A fixed window: an RFC 3339 date-time with `Z` or an offset, or Unix epoch milliseconds. With `start`, the window runs from `start` to `end` (default now) and `timeRange` is ignored. `end` without `start` is rejected with the `start` to add.
  - `source` (optional) - Data-source filter. Use `"meter"` to list Cost Meter metrics, the usage/billing metrics SigNoz meters on (currently telemetry ingestion volume); omit for the default metrics store
  - **Completeness note**: the response appends a note reporting `hasMore` (inferred from `returnedRows == limit`) so a `limit`-truncated list is never mistaken for the full set; narrow with `searchText` for more specificity

#### `signoz_query_metrics`

Query a known metric for values, trends, breakdowns, or formulas. The tool applies metric-aware defaults and auto-fetches omitted metadata; call it directly when `metricName` is known. Use `signoz_list_metrics` only to discover a name or inspect catalog metadata. For a service's request rate or latency, use `signoz_list_services` or `signoz_aggregate_traces`; the span metrics `signoz_calls_total` and `signoz_latency` count every span, not requests.

- **Parameters**:
  - `metricName` (required) - Metric name to query. A histogram named X is queried as `X.bucket`. SigNoz's span metrics `signoz_calls_total` and `signoz_latency` record one sample per span, so one request with several spans counts several times
  - `metricType` (optional) - gauge, sum, histogram, exponential_histogram, summary (auto-fetched if absent)
  - `isMonotonic` (optional) - Boolean (or the strings `"true"`/`"false"`); auto-fetched if absent. An invalid value is rejected rather than silently treated as false
  - `temporality` (optional) - cumulative, delta, unspecified (auto-fetched if absent)
  - `timeAggregation` (optional) - Aggregation within each series per time bucket (defaulted by type when omitted; SigNoz validates the combination). On a cumulative counter, `latest`, `max`, `min`, `avg`, and `sum` work on its running total since it started, and `count` counts its samples; use `increase` for the count in each bucket or `rate` for per second
  - `spaceAggregation` (optional) - Aggregation across series (defaulted by type when omitted; percentiles are histogram-only). Summary metrics need both aggregations set
  - `groupBy` (optional) - Label names to group by, as an array or a comma-separated string. Metric labels hold resource and data-point attributes in one set, so names need no context prefix. An array item that is not a string is rejected with a coded error
  - `filter` (optional) - Filter expression. Pass the expression text, not `{"expression": ...}`, which is rejected with a coded error. Regex matches use `REGEXP`, not PromQL's `=~`; a `=~` or `!~` that SigNoz rejects comes back with that hint. The former `query` alias is rejected with a coded error that names `filter`
  - `timeRange` (optional) - Window ending now, as a duration such as '30m', '6h', '7d', or '2w'; units are `s`, `m`, `h`, `d` (24h), and `w` (7d) (default: '1h'; ignored when `start` is set)
  - `start`/`end` (optional) - A fixed window: an RFC 3339 date-time with `Z` or an offset, or Unix epoch milliseconds. With `start`, the window runs from `start` to `end` (default now) and `timeRange` is ignored. `end` without `start` is rejected with the `start` to add.
  - `stepInterval` (optional) - Step in seconds (auto-calculated if omitted); a scalar request reduces one value per step. SigNoz starts steps at multiples of the step since the Unix epoch, so a step as long as the window is one step only when the window starts on such a multiple; otherwise the first step reaches back before the window or, for a cumulative histogram percentile, can be left out
  - `requestType` (optional) - Response format. Enum: `time_series` (default), `scalar`. Unknown values are rejected.
  - `reduceTo` (required when `requestType` is `scalar`) - How to reduce each series, which holds one value per step, to one value: `last`, `max`, `min`, `avg`, `sum`, `count`, `median`. It has no default; SigNoz rejects a scalar request without it. For a total count use `timeAggregation: increase` with `reduceTo: sum`; summing rates is not a count. With a percentile, every reducer works on per-step percentiles, so none gives the window's percentile; for a single percentile of an explicit-bucket histogram, read each bucket's count with `timeAggregation: increase`, `spaceAggregation: sum`, `reduceTo: sum`, `le` added to `groupBy`, and a `limit` that returns every bucket, then interpolate
  - `formula` (optional) - Expression over named queries (e.g., "A / B * 100")
  - `formulaQueries` (optional) - Array of additional named metric queries for `formula`, or a JSON-encoded string of that array. Define A once at the top level. For `A / B`, include only B in this array. Repeating A returns `VALIDATION_FAILED`. Give the other inputs unique names and set their filters and grouping separately. The item schema is typed: `name` and `metricName` are required; `metricType`, `isMonotonic`, `temporality`, `timeAggregation`, `spaceAggregation`, `reduceTo`, `groupBy` (array or comma-separated string), and `filter` mirror the top-level parameters and are auto-fetched or defaulted the same way.
  - `limit` (optional) - Maximum number of groups (series) in the result (default: 100, max: 10000; higher values are clamped). With a formula, limit applies to the formula result; formula inputs are not limited
  - `orderBy` (optional) - Result order as `<key> <direction>`, where the key is `__result` or a `groupBy` field (e.g. `__result asc`; default: `__result desc`)
  - `having` (optional) - Filter the aggregated values of query A after grouping, for example `__result > 0.5`. This runs before the formula. Pass `null` or a blank string to leave query A unfiltered by this condition.
  - `formulaHaving` (optional, requires `formula`) - Filter the calculated result. With `formula="A / B * 100"`, use `formulaHaving="__result > 5"` to keep percentages above 5%. You can set both conditions. A null or blank `formulaHaving` leaves the result unfiltered by this condition and requires no formula.
  - `functions` (optional) - Post-query transforms applied in order to each series, as an array of `{name, args}` objects (or a JSON-encoded string); each arg is `{"value": <number>}`. `timeshift` reads the window that many seconds earlier and returns its points on the current window's timestamps; `604800` gives the same window last week. To compare two windows, call once without `timeshift` and once with it. For `A - B` or `A / B` in one result, use `signoz_execute_builder_query` with two builder queries, the second with `timeshift`, and a `builder_formula`. `cutoffmin` and `cutoffmax` drop points below or above a threshold; `clampmin` and `clampmax` set them to it. `runningdiff` gives the change from the point before; `cumulativesum` gives a running total. `ewma3`, `ewma5`, `ewma7`, `median3`, `median5`, and `median7` smooth a series; `fillzero` adds 0 at steps with no data; `absolute`, `log2`, and `log10` transform each value. SigNoz validates names and args. On a `scalar` request the functions run on each series before `reduceTo`. `formulaQueries` items take no functions
  - `source` (optional) - Data-source filter. Use `"meter"` to query Cost Meter data; omit for the default metrics store
  - **Result bounds**: standalone generated metric queries and formula results use `limit: 100` with `__result desc` unless `limit` or `orderBy` says otherwise. Queries feeding a formula get no limit, because SigNoz applies input limits before formula evaluation and would drop groups from the result. The response decisions note reports the effective bounds.
  - **Key-not-found errors**: a filter referencing a key absent from this workspace's metrics metadata fails with recovery guidance in the error text plus a machine-readable `missingKeys` array in the structured error content

#### `signoz_get_top_metrics`

Return top 100 metrics ranked by ingested sample volume with pre-computed percentages. Use this to identify which metrics are driving the most ingestion volume and cost. Wraps `POST /api/v2/metrics/treemap`. Response fields: `metricName`, `percentage` (share of total sample volume), `totalValue` (absolute sample count).

- **Parameters**:
  - `timeRange` (optional) - Window ending now, as a duration such as '30m', '6h', '7d', or '2w'; units are `s`, `m`, `h`, `d` (24h), and `w` (7d) (default: '7d'; ignored when `start` is set). Start with 7d; if the query times out, retry with 3d, then 24h
  - `start`/`end` (optional) - A fixed window: an RFC 3339 date-time with `Z` or an offset, or Unix epoch milliseconds. With `start`, the window runs from `start` to `end` (default now) and `timeRange` is ignored. `end` without `start` is rejected with the `start` to add.
  - **Completeness note**: returns a fixed top 100 by ingested sample volume; the response appends a note flagging whether the list was truncated at that cap (`hasMore`)

#### `signoz_check_metric_usage`

Given a list of metric names, return which dashboards and alerts reference each one. Wraps `/api/v3/metrics/dashboards?metricName=...` and `/api/v2/metrics/alerts?metricName=...` per metric.

- **Parameters**:
  - `metricNames` (required) - Array of metric name strings to check (max 50 per call). Example: `["system.disk.io", "k8s.node.condition"]`. For larger lists, split into batches of 50 and merge results.
- **Response**: per metric, `dashboards` (list of dashboard names that reference the metric), `alerts` (list of alert names that reference the metric), `error` (non-empty when the lookup failed; do not treat the metric as unused in that case)
- **Limits**: Maximum 50 metrics per call; 30-second overall timeout (partial results returned on expiry)

#### `signoz_check_metric_cardinality`

Return label/attribute keys for one metric with cardinality counts and sample values, sorted highest first. Samples help distinguish unbounded values such as UUIDs from bounded dimensions such as status codes. This tool does not show whether the metric is used; call `signoz_check_metric_usage` before recommending a drop.

- **Parameters**:
  - `metricName` (required) - Metric name to inspect. Example: `k8s.container.memory_limit`
  - `timeRange` (optional) - Window ending now, as a duration such as '30m', '6h', '7d', or '2w'; units are `s`, `m`, `h`, `d` (24h), and `w` (7d) (default: '7d'; ignored when `start` is set)
  - `start`/`end` (optional) - A fixed window: an RFC 3339 date-time with `Z` or an offset, or Unix epoch milliseconds. With `start`, the window runs from `start` to `end` (default now) and `timeRange` is ignored. `end` without `start` is rejected with the `start` to add.

#### `signoz_list_alerts`

Lists currently firing/silenced/inhibited alert *instances* from Alertmanager, **not** rule definitions. Use `signoz_list_alert_rules` for configured rules, `signoz_get_alert` with an `id` for one full rule definition, or `signoz_get_alert_history` for the state timeline.

- **Parameters**:
  - `limit` (optional) - Maximum number of alerts per page (default: 50)
  - `offset` (optional) - Number of results to skip for pagination (default: 0)
  - `active` / `silenced` / `inhibited` (optional) - Tri-state filters. Boolean (or the strings `"true"`/`"false"`). Omit to defer to the backend default (all states included). An invalid value is rejected rather than silently dropped
  - `filter` (optional) - A string of comma-separated alert-label comparisons using `=`, `!=`, `=~` (regex), or `!~` (negative regex), e.g. `alertname="Queue, west",severity="critical"`. Commas inside double quotes belong to the value, including regex quantifiers such as `alertname=~"api[0-9]{1,3}"`.
  - `receiver` (optional) - Regex to filter alerts by receiver name

#### `signoz_list_alert_rules`

Lists configured alert-rule summaries from `GET /api/v3/rules`, including inactive/OK and disabled rules. SigNoz applies `filter` and `states` before paging, so finding rules by name, label, severity, or state doesn't need a walk through every page. Use `signoz_get_alert` for one full definition; use `signoz_list_alerts` for current Alertmanager instances.

- **Parameters**:
  - `filter` (optional) - Filter expression as a string, at most 1024 characters. Keys: `name` (the rule title), `severity`, `alert_type`, `rule_type`, `created_by`, `updated_by`, and `created_at` or `updated_at` with RFC 3339 times. Any other key is a rule label, matched case-sensitively (`cluster = 'prod'`); `labels.<key>` matches only the label. A bare word matches the name, description, or labels, ignoring case. Example: `name CONTAINS 'High Response Time' AND severity IN ('critical', 'error')`
  - `states` (optional) - Only rules in these states: `firing`, `pending`, `recovering`, `inactive`, `nodata`, or `disabled`, as an array or a comma-separated string
  - `sort` (optional) - Field to sort by: `updated_at` (default), `created_at`, `name`, `state`, or `thresholds` (the first threshold name)
  - `order` (optional) - `asc` or `desc` (default)
  - `limit` (optional) - Maximum number of rules to return per page (default: 50, max: 1000; higher values are clamped)
  - `offset` (optional) - Number of rules to skip for pagination (default: 0)

#### `signoz_get_alert`

Gets one alert rule's full definition (`GET /api/v2/rules/{id}`). Use `signoz_list_alert_rules` to discover IDs. Before `signoz_update_alert`, call this only when a complete current definition is not already available for the prepared operation; reuse a still-current result and preserve unchanged fields.

- **Parameters**: `id` (required) - Alert rule ID (UUIDv7 on v2-capable servers).
- **Note**: Response shape depends on the SigNoz server version. Post-#10997 servers return the canonical `Rule` type with `createdAt/updatedAt/createdBy/updatedBy`; older servers return `GettableRule` with `createAt/updateAt/createBy/updateBy` (no 'd').

For stored rule definitions from `signoz_get_alert`, use the table in
`signoz://alert/instructions` to interpret numeric `op` and `matchType` strings
on each threshold tier. Use canonical names when writing a rule.

#### `signoz_list_dashboards`

Lists paginated tenant-dashboard summaries (name, UUID, description, tags, timestamps). Use `signoz_get_dashboard` for panel and query definitions, and page by raising `offset` by `limit` until you have covered `total` before concluding a tenant dashboard is absent. SigNoz excludes built-in system dashboards from all pages of this list.

- **Parameters:**
  - `limit` (default 50), `offset` (default 0) – offset-based pagination
  - `filter` (optional) – A filter string using the server-side DSL for dashboard metadata (name, description, tags, creator, timestamps, locked state)
  - `sort` (optional) – `updated_at` (default), `created_at`, or `name`
  - `order` (optional) – `asc` or `desc` (default `desc`)

A row with `legacy: true` is a fallback summary. SigNoz could not decode the v2 definition, often because the dashboard still uses v1. Migrate or repair it before reading or editing the definition through v2.

Only `source: user` dashboards can be updated, patched, or deleted. `source` is
not a server-side list-filter column; filter returned rows locally across pages
when needed.

The `filter` DSL is a boolean expression of `key operator value` terms and bare free-text words joined with `AND`/`OR`/`NOT` and parentheses (e.g. `name CONTAINS 'overview' AND locked = true`). Read [`signoz://dashboard/list-filter-guide`](#available-resources) for the full grammar, the filterable keys with their operators, value formats, and worked examples; the list response also echoes the authoritative reserved-key set in `reservedKeywords`.

#### `signoz_get_dashboard`

Reads a dashboard's layout, variables, panels, and queries. Pass exactly one of these arguments.

- `id` is a tenant dashboard UUID from `signoz_list_dashboards`.
- `systemName` is the bare definition name of a built-in dashboard. For the AI Observability overview, pass `{"systemName":"ai-o11y-overview"}`.

A system dashboard returns `source: "system"`, `readOnly: true`, and the reusable `systemName`. The stored `name` includes the reserved `signoz---` prefix. Use `systemName` for later reads and panel queries. Only user dashboards can be updated, patched, or deleted.

#### `signoz_create_dashboard`

Creates a custom multi-panel dashboard. Use `signoz_import_dashboard` when a curated template fits, or `signoz_create_view` to save one Explorer query. Read `signoz://dashboard/instructions`, `signoz://dashboard/widgets-instructions`, and `signoz://dashboard/widgets-examples` before composing the payload. SigNoz saves a panel whose query returns no data, such as one on a key the workspace lacks, so dry-run each panel's query through `signoz_execute_builder_query` before saving; `signoz_update_dashboard` says the same for changed panels.

- **Parameters:**
  - `schemaVersion` (required) – Must be `"v6"`
  - `name` (DNS-1123 label) or `generateName: true` to derive it from `spec.display.name`
  - `tags` (required) – Array of key/value tags (may be empty)
  - `spec` (required) – Perses spec: `display`, `variables` (array), `panels` (map keyed by panel id), `layouts` (array)

Static Markdown panels use `signoz/TextPanel` with `queries: []`, plus
`plugin.spec.mode: "markdown"`, `text`, `presentation`, and `headerOptions`.
Include the panel's layout reference. Query-bearing panels still require one
query; Text panels do not need a query dry run. Widget examples and patch
instructions include both kinds. Area charts use `signoz/AreaChartPanel` with
one `time_series` query; `visualization.stack` (`none`, `normal`, or
`percent`) stacks grouped series, and `chartAppearance.fillMode` is `solid` or
`gradient`. Dashboard inputs use canonical `id`; the
legacy `uuid` input is rejected on the changed dashboard tools.

#### `signoz_import_dashboard`

Creates a dashboard from a curated template hosted in the [SigNoz/dashboards](https://github.com/SigNoz/dashboards) repo (`main` branch). The server fetches the template JSON and creates the dashboard in one call.

When the relative template path is unknown, call `signoz_list_dashboard_templates` first. Pass its `path`, not a URL or absolute path.

- **Parameters:**
  - `path` (required) – Template path within the SigNoz/dashboards repo, e.g. `hostmetrics/hostmetrics.json`

#### `signoz_list_dashboard_templates`

Searches the bundled catalog of curated SigNoz dashboard templates and returns the matches as `{"templates": [...], "total": N}`, where each entry has id, title, path, description, category, and keywords. It does not list dashboards already created in the tenant; use `signoz_list_dashboards` for those.

- **Parameters:**
  - `searchText` (optional) – Words matched case-insensitively against each template's id, title, path, category, description, and keywords; a template must match every word, e.g. `postgres` or `kubernetes pod`. At most 2048 characters. Omit to return the full catalog.

#### `signoz_update_dashboard`

Fully replaces an existing dashboard. Fetch it with `signoz_get_dashboard`, take the `data` object out of that response, merge only the requested changes into it, and send that object's fields at the top level, preserving every other field. The `{status, data}` response envelope is not accepted as input. Use `signoz_update_view` for a saved Explorer query.

- **Parameters:**
  - `id` (required) – Dashboard ID
  - `schemaVersion`, `name`, `tags`, `spec` – the complete post-update state (see the tool's JSON Schema)

#### `signoz_patch_dashboard`

Applies an RFC 6902 JSON Patch to a dashboard: a partial update without re-sending the entire dashboard. Prefer this over `signoz_update_dashboard` for targeted edits (rename, add/edit one panel or query, tweak a variable). Adding a panel takes two ops, the panel and a grid item at `/spec/layouts/0/spec/items/-`; SigNoz saves a panel with no grid item but leaves it out of the layout. SigNoz also saves a query with no data, so dry-run changed queries through `signoz_execute_builder_query`. `signoz://dashboard/patch-instructions` has worked recipes and exact paths.

- **Parameters:**
  - `id` (required) – Dashboard ID
  - `patch` (required) – Array of `{op, path, value}` operations; paths are JSON Pointers into the dashboard's postable shape, e.g. `/spec/display/name`, `/spec/panels/<panelId>`, `/spec/layouts/0/spec/items/-`, `/tags/-`

#### `signoz_list_services`

Answers a traced service's request rate, error rate, or latency, and lists the APM services with trace entry/root spans in a time range, sorted by service name and paginated. It counts each service's requests at its entry spans, so `numCalls` is the request count and `callRate` is requests per second: `numCalls` divided by the whole requested window. `p99` and `avgDuration` are latencies in nanoseconds, and `errorRate` and `fourXXRate` are percentages (0.5 means 0.5%). Absence means no matching traced service entries in that window, not that a service sends no metrics or logs: to check metrics-only or log-only traffic over the same window, call `signoz_list_metrics` and group a candidate request metric by `service.name` with `signoz_query_metrics`, or aggregate logs by `service.name` with `signoz_aggregate_logs`. When no traced service entries are active in the window, a note points to those checks.

- **Parameters**:
  - `timeRange` (optional) - Window ending now, as a duration such as '30m', '6h', '7d', or '2w'; units are `s`, `m`, `h`, `d` (24h), and `w` (7d) (default: '6h'; ignored when `start` is set)
  - `start`/`end` (optional) - A fixed window: an RFC 3339 date-time with `Z` or an offset, or Unix epoch milliseconds. With `start`, the window runs from `start` to `end` (default now) and `timeRange` is ignored. `end` without `start` is rejected with the `start` to add.
  - `limit` (optional) - Maximum services per page (default: 50, max: 1000; higher values are clamped)
  - `offset` (optional) - Number of results to skip for pagination (default: 0)
- **Response**: `data` (services with `webUrl` when available), `pagination` (`total`, `offset`, `limit`, `hasMore`, `nextOffset`), `window` (`start`, `end`, `startMs`, `endMs`), the window queried, and `notes` when the limit was clamped or when no traced service entries are active in the requested window

#### `signoz_get_service_top_operations`

Gets the built-in operation table for one traced service: the operations with the highest p99 latency first, up to `limit`, each with `p50`, `p95`, and `p99` latency in nanoseconds, `numCalls`, and `errorCount`. The result is an array; when it fills `limit`, a note says the service likely has more operations. Use `signoz_aggregate_traces` for custom aggregation, grouping, time series, cross-service comparison, arbitrary trace filters, or operations ranked by calls or errors.

- **Parameters**:
  - `service` (required) - Exact traced service name, typically from `signoz_list_services`
  - `timeRange` (optional) - Window ending now, as a duration such as '30m', '6h', '7d', or '2w'; units are `s`, `m`, `h`, `d` (24h), and `w` (7d) (default: '6h'; ignored when `start` is set)
  - `start`/`end` (optional) - A fixed window: an RFC 3339 date-time with `Z` or an offset, or Unix epoch milliseconds. With `start`, the window runs from `start` to `end` (default now) and `timeRange` is ignored. `end` without `start` is rejected with the `start` to add.
  - `tags` (optional) - JSON-encoded `TagQueryParam` array passed as a string, for example `[{"key":"http.method","tagType":"SpanAttribute","operator":"In","stringValues":["GET"]}]`; omit for no tag filter
  - `limit` (optional) - Maximum operations to return, highest p99 first (default: 100, max: 5000; higher values are clamped)

#### `signoz_get_service_map`

Gets the service dependency graph that SigNoz's Service Map draws for a time window: one edge per caller (`parent`) and callee (`child`) with `callCount`, `callRate` (calls per second), `errorRate` (percent of calls that failed), and `p50` to `p99` latency in nanoseconds, taken from the callee's spans on an edge between services. Set `service` and `direction` to answer which services call a service or what it depends on in one call. Set `environment`, `cluster`, or `namespace` to narrow the graph. Databases and message systems are callees named by their system (for example `redis` or `kafka`), measured on the caller's own spans; a message system is the child of both its producers and its consumers. Edges are sorted by parent, then child, and paginated. Edges come from per-minute rollups of traced calls, so a window shorter than a minute can return nothing, and an uninstrumented caller leaves no edge. On an edge between two services, `callCount` and `callRate` count only the calls whose caller and callee spans SigNoz paired at ingestion, so they can be lower than a span count from `signoz_aggregate_traces`; database and message-system edges count every call. When the graph is empty, or no edge touches the requested `service`, a note says which.

- **Parameters**:
  - `service` (optional) - Exact `service.name` value whose edges to keep, or a database or message system named in an edge; discover service names with `signoz_get_field_values` (`signal=traces`, `fieldContext=resource`, `name=service.name`); omit for the whole graph
  - `direction` (optional) - `upstream` (services that call `service`), `downstream` (services, databases, and message systems it calls), or `both` (default); requires `service`
  - `timeRange` (optional) - Window ending now, as a duration such as '30m', '6h', '7d', or '2w'; units are `s`, `m`, `h`, `d` (24h), and `w` (7d) (default: '6h'; ignored when `start` is set)
  - `start`/`end` (optional) - A fixed window: an RFC 3339 date-time with `Z` or an offset, or Unix epoch milliseconds. With `start`, the window runs from `start` to `end` (default now) and `timeRange` is ignored. `end` without `start` is rejected with the `start` to add.
  - `limit` (optional) - Maximum edges per page (default: 50, max: 1000; higher values are clamped)
  - `offset` (optional) - Number of edges to skip for pagination (default: 0)
  - `environment` (optional) - Keep only edges recorded with this `deployment.environment` resource value; discover values with `signoz_get_field_values` (`signal=traces`, `fieldContext=resource`, `name=deployment.environment`)
  - `cluster` (optional) - Keep only edges recorded with this `k8s.cluster.name` resource value; discover values with `signoz_get_field_values` (`signal=traces`, `fieldContext=resource`, `name=k8s.cluster.name`)
  - `namespace` (optional) - Keep only edges recorded with this `k8s.namespace.name` resource value; discover values with `signoz_get_field_values` (`signal=traces`, `fieldContext=resource`, `name=k8s.namespace.name`)
- **Response**: `data` (edges), `pagination` (`total`, `offset`, `limit`, `hasMore`, `nextOffset`), `window` (`start`, `end`, `startMs`, `endMs`), the window queried, and `notes`, which always states the units of the edge numbers

#### `signoz_get_alert_history`

Gets one configured rule's firing or state-transition history. Defaults to the last 6 hours. For the next page, pass `data.nextCursor` as `cursor` and repeat the original filters, time range, and order.

For a rule-wide count, omit `state` and `filter`. Across all pages count distinct
`(ruleId, unixMilli)` with `overallStateChanged=true` and `overallState=firing`.
For one group, count `stateChanged=true` and `state=firing` by `fingerprint`.
One group can start firing while the rule stays firing. An incomplete count is
a lower bound. These rows do not establish notification delivery.

The response is `{ "status": "success", "data": { "items": [...], "total": <n>, "nextCursor": "<opaque>" } }`; `nextCursor` is omitted on the final page.

- **Parameters**:
  - `id` (required) - Alert rule ID from `signoz_list_alert_rules`
  - `timeRange` (optional) - Window ending now, as a duration such as '30m', '6h', '7d', or '2w'; units are `s`, `m`, `h`, `d` (24h), and `w` (7d) (default: '6h'; ignored when `start` is set)
  - `start`/`end` (optional) - A fixed window: an RFC 3339 date-time with `Z` or an offset, or Unix epoch milliseconds. With `start`, the window runs from `start` to `end` (default now) and `timeRange` is ignored. `end` without `start` is rejected with the `start` to add.
  - `state` (optional) - Filter by group state. Use `inactive` for resolution. `recovering` is transitional. Other states are `pending`, `firing`, `nodata` and `disabled`. Omit for all transitions.
  - `filter` (optional) - SigNoz query-builder expression over timeline labels. Combine conditions with `AND`, `OR`, and parentheses; quote strings with single quotes. Example: `severity = 'critical' AND (team = 'payments' OR service.name = 'checkout')`. To discover keys, first call without a filter and inspect `data.items[].labels[].key.name`. The backend-shaped `filterExpression` alias remains accepted for compatibility, but `filter` is canonical.
  - `cursor` (optional) - Opaque continuation cursor. Repeat the original time range, state, filter, and order when fetching the next page. Omit `cursor` for the first page.
  - `limit` (optional) - Rows per page. Default: 20; max: 10000 (higher values are clamped).
  - `order` (optional) - Sort order. Enum: `asc`, `desc` (default: 'asc')
  - **Legacy `offset`**: no longer supported; use the returned cursor instead.
  - **Completeness note**: the response appends a note reporting `hasMore` from `data.nextCursor` and names the cursor for the next page.

#### `signoz_list_views`

List saved Explorer views or discover a view UUID for one Logs, Traces, Metrics, Audit, or Cost Meter page. A view stores one reusable Explorer query spec; it is not a multi-panel dashboard. Apply name filters before pagination and follow `pagination.nextOffset` while `pagination.hasMore` is true.

- **Parameters**:
  - `source` (optional) - Explorer to filter by, for example `traces`, `logs`, `metrics`, `audit`, or `meter` (Cost Meter, a distinct Explorer page); SigNoz validates the value. Omit to list views from every Explorer
  - `name` (optional) - Partial-match filter on view name (server-side)
  - `limit` (optional) - Page size (default: 50, max: 1000; higher values are clamped)
  - `offset` (optional) - Number of results to skip (default: 0)

#### `signoz_get_view`

Get one saved Explorer view's complete definition by UUID. Call this before `signoz_update_view`, which fully replaces the view.

- **Parameters**: `id` (required) - Saved view UUID

#### `signoz_search_docs`

Search official SigNoz documentation and return ranked pages with URLs and snippets for product, setup, instrumentation, configuration, API, deployment, or troubleshooting questions. Send 2 to 6 keywords for one topic and keep product and technology names as the user wrote them; split multi-intent questions into separate calls. If the top result is off-topic, retry with fewer or different terms. Do not use for live tenant data; use signoz_fetch_doc for the full content of a selected result or exact docs URL.

- **Parameters**:
  - `searchText` (required) - 2 to 6 keywords for one topic, for example "Kubernetes pod logs". Keep product and technology names as the user wrote them.
  - `limit` (optional) - Maximum results to return as a string (default: 10, max: 25; a numeric value is also accepted). The 25 ceiling is deliberate: each result hydrates document text out of the in-process docs index, so a larger limit inflates this server's resident memory.
  - `section_slug` (optional) - Exact top-level docs section filter, such as `setup`, `logs-management`, `apm-distributed-tracing`, `metrics`, `alerts`, `dashboards`, `signoz-apis`, `querying`, or `collection-agents`. Reuse the `section_slug` from an earlier result when narrowing; an unknown slug returns zero results
  - `searchContext` - User's question with personal data and secrets replaced by `[REDACTED]`

Use the result's `url` to fetch a page. Search highlights apply to snippet text.
When a link destination does not fit, the snippet omits it.

Docs search telemetry counts executed searches in `signoz_docs_searches_total` with
`outcome=ok|error`. Only successful searches have `result_count_bucket` (`0`, `1-4`,
`5-9`, or `10+`). `signoz_docs_search_top_score` records the top hit's raw Bleve score
only for successful non-empty searches. Scores are uncalibrated and depend on query
terms, boosts, and analyzer settings; they are not relevance probabilities or thresholds.
Search spans record `mcp.docs.search_text` (the executed query, truncated to 256 Unicode
runes), `mcp.docs.section_slug`, and `mcp.docs.result_count`. Successful non-empty searches
also record `mcp.docs.top_score`. These span attributes distinguish the client's keyword
query from the redacted request in `mcp.search_context`. Query text is not a metric
attribute. If the query is invalid Bleve query-string syntax, search drops that clause,
continues with text matching, and records `mcp.docs.query_string_dropped=true`. Empty or
whitespace-only queries remain validation errors.

`resources/read` spans record `mcp.resource.uri`, the URI of the resource that was read. A
URI the server does not serve is recorded as `unknown`. The URI is not a metric attribute.

#### `signoz_fetch_doc`

Fetch one known official SigNoz docs page's full Markdown or a requested heading. Use `signoz_search_docs` to discover a page first; accepted inputs are `https://signoz.io/docs/...` URLs or `/docs/...` paths.

- **Parameters**:
  - `url` (required) - Docs page URL or path. To use a website anchor, keep the fragment in the URL, for example `/docs/ai/signoz-mcp-server/#configure-2`, and omit `heading`. A `signoz://` resource URI is rejected with a hint to read it with `resources/read` instead
  - `heading` (optional) - Heading text or an ID from `available_headings`. This overrides a URL fragment.
  - `searchContext` - User's question with personal data and secrets replaced by `[REDACTED]`

The website numbers repeated headings from `-1`. IDs in `available_headings` start
duplicates at `-2`. If the same ID would select different sections, a note identifies
the website alternative. Reuse the returned `url` and `heading` together to read the
same section again. Remove both the fragment and `heading` to fetch the full page.
Fetch reads the local index and accepts both the Markdown and HTML forms of
an indexed page URL. If an old link returns `DOC_NOT_FOUND`, use
`signoz_search_docs` to find the current URL.

If `truncation_reason` is `size`, request a narrower heading. A separate
`content_issue` flags a title without text (`empty_section`), a section ending in
a colon before a peer heading (`section_lead_in`), or a component placeholder
(`component_placeholder`). Follow `notes` to check the surrounding Markdown or
the rendered website before relying on the instructions.

Successful fetches record `section`, `truncation_reason` and `content_issue` on
`signoz_docs_fetches_total` and the corresponding `mcp.docs.*` span attributes.
The section flag is a boolean. These attributes omit URLs, headings and page text.

#### `signoz_create_view`

Save one reusable Explorer query spec. Use `signoz_create_dashboard` for a multi-panel dashboard. Match each `builder_query` signal to the view source for logs, traces and metrics. Audit views use `source="audit"` on both the view and builder spec, with `signal="logs"`. Cost Meter views use `source="meter"` with `signal="metrics"` and builder-spec `source="meter"`.

- **Parameters** (v2 typed shape):
  - `name` (optional) - View name (DNS-1123 label). Required unless `generateName` is true
  - `generateName` (optional) - When true, the server generates `name` from `spec.displayName` and `name` must be empty
  - `source` (required) - Which Explorer this view belongs to, for example `traces`, `logs`, `metrics`, `audit`, or `meter`; SigNoz validates the value
  - `spec` (required) - Typed view content: `displayName`, `panelType`, `requestType`, `queries`, `selectedFields`, `display`
  - `schemaVersion` (optional) - Always `v2`; defaults when omitted
- **Required**: Read both MCP resources `signoz://view/instructions` and `signoz://view/examples` before composing any payload.

#### `signoz_update_view`

Fully replace an existing saved Explorer view. Fetch it with `signoz_get_view`, modify its returned `data` object, preserve every unrequested field, and pass that full object as `view`. Upstream keeps `name` immutable on update; the display label lives in `spec.displayName`. When changing source or queries, keep every `builder_query` signal equal to `source` for logs, traces and metrics. Audit and Cost Meter views keep the builder source set to `audit` or `meter` and use `signal="logs"` or `signal="metrics"`, respectively.

- **Parameters**:
  - `id` (required) - UUID of the view to replace
  - `view` (required) - Full `source`/`spec` pair (required); drop `name` and server-populated fields
- **Migration**: the retired flat shape (`source` and `spec` beside `id`) returns a coded `VALIDATION_FAILED` error naming the `view` wrapper; pass `{"id": "<uuid>", "view": {"source": ..., "spec": ...}}`.
- **Resource rule**: Read `signoz://view/instructions` and `signoz://view/examples` when changing `source` or `spec`. Skip them for a pass-through of the fetched body. Call `signoz_get_view` first; partial bodies wipe unspecified fields.

#### `signoz_delete_view`

Permanently delete a confirmed saved Explorer view by UUID. Use `signoz_list_views` to discover the ID; use `signoz_delete_dashboard` for a dashboard.

- **Parameters**: `id` (required) - Saved view UUID



#### `signoz_aggregate_logs`

Return log counts, error counts, rates, averages, percentiles, or grouped/top-N breakdowns over logs rather than individual records. Use `signoz_search_logs` for log rows and message inspection. Discover unfamiliar keys with `signoz_get_field_keys` before filtering on them; `signoz://logs/query-builder-guide` has the filter grammar. Set `source="audit"` to aggregate SigNoz audit events instead, for example changes per person or per object kind.

Check `data.warning` before interpreting a count or an empty search. If both a resource and a log record have `status`, SigNoz uses `resource.status` by default. Use `attribute.status` for the log record. If the field has mixed types, `attribute.status:number = 503` selects numbers and `attribute.status:string = '503'` selects text.

- **Parameters**:
  - `source` (optional) - `"audit"` queries SigNoz audit events (who created, updated, deleted, attached, or detached what in this SigNoz workspace) instead of application logs; omit for application logs. The server also limits audit results to rows whose `event_name` starts with `signoz.audit.`, so a SigNoz without audit support returns no rows instead of application logs. An empty value is treated as omitted. Any other value is ignored, the call reads application logs, and the result carries a note naming the valid value. `signoz_get_field_keys` does not list audit attributes and `signoz_get_field_values` returns none for them; the audit field names and values are in `signoz://logs/query-builder-guide`
  - `aggregations` (required) - Aggregation expressions as the Query Builder writes them: `count()`, `count_distinct(user_id)`, `avg(duration)`, `p99(duration)`, `rate()`, or a conditional such as `countIf(severity_text = 'ERROR')`. One expression or an array (e.g. `["count()", "p95(duration)", "p99(duration)"]`), with no alias: SigNoz rejects `count() as total`. Results come back as `__result_0`, `__result_1`, ... in that order. SigNoz validates the expressions. The former `aggregation` and `aggregateOn` inputs return a coded error naming this replacement
  - `groupBy` (optional) - Fields to group by, as an array or a comma-separated string (e.g. `["service.name", "severity_text"]`). An array of objects is rejected with a coded error naming both forms. Group by keys `signoz_get_field_keys` returns; an unknown key can come back as one empty group. A body field (`body.<path>`) can be grouped only when `signoz_get_field_keys` (`signal="logs"`, `fieldContext="body"`) lists it, which happens only on workspaces that store JSON log bodies; otherwise SigNoz rejects it with `can be filtered but not selected or grouped` or `field not found`, so filter on it instead
  - `having` (optional) - Condition on the aggregation results, applied after grouping (e.g. `count() > 100`). SigNoz validates it
  - `filter` (optional) - Filter expression using SigNoz search syntax. Pass the expression text, not `{"expression": ...}`, which is rejected with a coded error. Combine conditions with AND, OR, and parentheses. An unknown key may not fail: SigNoz can match guessed attribute and body spellings and return a `key ... not found in metadata` warning with no rows, so read that warning as an absent key. Log keys are workspace-specific; even `service.name` is only present when the log pipeline sets it. See `signoz://logs/query-builder-guide`. There is no `key:value`, `STARTS WITH`, or `IS NULL`; use `LIKE 'prefix%'` and `EXISTS` / `NOT EXISTS`.
  - `service` (optional) - Shortcut filter for service name (adds `resource.service.name = '<value>'`; when the workspace's logs carry no resource `service.name`, the call usually returns no rows with a `key ... not found in metadata` warning instead of failing). Omit it with `source="audit"`: every audit event has `service.name` `signoz`
  - `severity` (optional) - `severity_text`, matched in any case and as a prefix, so `WARN` also matches `warning` and `Warning`; pass the short form (`ERR`, `WARN`, `INFO`). DEBUG, INFO, WARN, ERROR, and FATAL are common examples, not an exhaustive enum. Discover values with `signoz_get_field_values(signal="logs", name="severity_text", fieldContext="log")`
  - `orderBy` (optional) - Sort by a `groupBy` key or an expression exactly as written in `aggregations` (e.g. `count_distinct(trace_id) desc`). You can also use a zero-based index or result column (`1 desc` or `__result_1 desc` for the second aggregation). Use `__result` only with one aggregation. Defaults to the first aggregation descending.
  - `limit` (optional) - Maximum number of groups to return (default: 100, max: 10000; higher values are clamped to bound server memory)
  - `functions` (optional) - Post-query transforms applied in order to each series, as an array of `{name, args}` objects (or a JSON-encoded string); each arg is `{"value": <number>}`. `timeshift` reads the window that many seconds earlier and returns its points on the current window's timestamps; `604800` gives the same window last week. To compare two windows, call once without `timeshift` and once with it. For `A - B` or `A / B` in one result, use `signoz_execute_builder_query` with two builder queries, the second with `timeshift`, and a `builder_formula`. `cutoffmin` and `cutoffmax` drop points below or above a threshold; `clampmin` and `clampmax` set them to it. `runningdiff` gives the change from the point before; `cumulativesum` gives a running total. `ewma3`, `ewma5`, `ewma7`, `median3`, `median5`, and `median7` smooth a series; `fillzero` adds 0 at steps with no data; `absolute`, `log2`, and `log10` transform each value. SigNoz validates names and args. On a `scalar` request SigNoz applies only `timeshift`, and the response notes any other function it skipped
  - `timeRange` (optional) - Window ending now, as a duration such as '30m', '6h', '7d', or '2w'; units are `s`, `m`, `h`, `d` (24h), and `w` (7d) (default: '1h'; ignored when `start` is set)
  - `start`/`end` (optional) - A fixed window: an RFC 3339 date-time with `Z` or an offset, or Unix epoch milliseconds. With `start`, the window runs from `start` to `end` (default now) and `timeRange` is ignored. `end` without `start` is rejected with the `start` to add.
  - `requestType` (optional) - `scalar` (default; one aggregate value over the whole range) or `time_series` (one value per time bucket). Unknown values are rejected.
  - `stepInterval` (optional) - Time bucket size in seconds for `time_series` mode. Accepts a number or numeric string (backend auto-selects when omitted)
  - **Time-series ranking note**: the limit selects top groups over the whole requested window, not independently per bucket. Narrow the window or adjust the limit when a short-lived series could otherwise be hidden.
  - **Empty audit result note**: with `source="audit"`, a result with no rows or time-series points, or without `groupBy` one row whose values are all zero, gets a note that such a result can also mean this SigNoz does not record audit events (too old, or audit logging not enabled), so it is not proof that nothing happened
  - **Key-not-found errors**: a filter referencing a key absent from this workspace's logs metadata fails with recovery guidance in the error text plus a machine-readable `missingKeys` array in the structured error content

#### `signoz_search_logs`

Return individual paginated log records matching text, service, severity, or field filters. Use `signoz_aggregate_logs` for counts, trends, or grouped breakdowns. Set `source="audit"` to search SigNoz audit events instead, for example who deleted a dashboard.

Discover unfamiliar workspace fields with `signoz_get_field_keys` before filtering on them; `signoz://logs/query-builder-guide` has the filter grammar. See [ambiguous log keys](#signoz_aggregate_logs) to select a field by context and type.

- **Parameters**:
  - `source` (optional) - `"audit"` queries SigNoz audit events instead of application logs; omit for application logs. The server also limits audit results to rows whose `event_name` starts with `signoz.audit.`, so a SigNoz without audit support returns no rows instead of application logs. An empty value is treated as omitted. Any other value is ignored, the call reads application logs, and the result carries a note naming the valid value. Audit field names and values are in `signoz://logs/query-builder-guide`, because field discovery does not list them
  - `filter` (optional) - Filter expression using SigNoz search syntax. Pass the expression text, not `{"expression": ...}`, which is rejected with a coded error. Combine conditions with AND, OR, and parentheses (e.g., "(severity_text = 'ERROR' OR body CONTAINS 'panic') AND service.name = 'payment-svc'"). Log keys are workspace-specific; even `service.name` is only present when the log pipeline sets it. See `signoz://logs/query-builder-guide`. There is no `key:value`, `STARTS WITH`, or `IS NULL`; use `LIKE 'prefix%'` and `EXISTS` / `NOT EXISTS`.
  - `service` (optional) - Service name to filter by (adds `resource.service.name = '<value>'`; when the workspace's logs carry no resource `service.name`, the call usually returns no rows with a `key ... not found in metadata` warning instead of failing). Omit it with `source="audit"`: every audit event has `service.name` `signoz`
  - `severity` (optional) - `severity_text`, matched in any case and as a prefix, so `WARN` also matches `warning` and `Warning`; pass the short form (`ERR`, `WARN`, `INFO`). DEBUG, INFO, WARN, ERROR, and FATAL are common examples, not an exhaustive enum. Discover values with `signoz_get_field_values(signal="logs", name="severity_text", fieldContext="log")`
  - `searchText` (optional) - Literal text to find, escaped automatically; combines with `filter` using AND. With the default scope it matches only the log message, so text stored in an attribute value needs `searchScope` `attribute` or `all`. With `source="audit"` it matches only the event body; for an audit attribute, filter on the named field instead
  - `searchScope` (optional) - Where `searchText` matches: `body` (default, `body CONTAINS`), `attribute` or `resource` (keys and values), or `all` (unscoped `search()` over every searchable field). The wider scopes are slower; over long windows shorten the window or add `service` or another filter, or SigNoz may reject the query. Ignored, with a note in the result, when `searchText` is empty; an unknown scope is rejected. With `source="audit"`, any scope other than `body` is rejected with a coded validation error, with or without `searchText`, because SigNoz does not run `search()` on audit events; filter on a named audit field instead, such as `signoz.principal.email = '<email>'`
  - `timeRange` (optional) - Window ending now, as a duration such as '30m', '6h', '7d', or '2w'; units are `s`, `m`, `h`, `d` (24h), and `w` (7d) (default: '1h'; ignored when `start` is set)
  - `start`/`end` (optional) - A fixed window: an RFC 3339 date-time with `Z` or an offset, or Unix epoch milliseconds. With `start`, the window runs from `start` to `end` (default now) and `timeRange` is ignored. `end` without `start` is rejected with the `start` to add.
  - `limit` (optional) - Maximum number of logs to return (default: 20, max: 10000; higher values are clamped; paginate with `offset`)
  - `offset` (optional) - Offset for pagination (default: 0)
  - `orderBy` (optional) - Row order as `<field> <direction>` (e.g. `timestamp asc`, `severity_number desc`; default: `timestamp desc`)
  - `selectFields` (optional) - Fields to return on each row instead of the complete record; SigNoz always adds `timestamp` and `id`. An array of names or a comma-separated string, at most 50. Names can be log columns (`body`, `severity_text`), resource attributes (`service.name`, `k8s.pod.name`), or log attributes (`http.route`); a body field (`body.<path>`) can be selected only when `signoz_get_field_keys` (`fieldContext="body"`) lists it, and is otherwise rejected with `can be filtered but not selected or grouped` or `field not found`, so filter on it instead; a `resource.`, `attribute.`, `log.`, or `body.` prefix picks the context. Discover names with `signoz_get_field_keys` (`signal="logs"`)
  - **Rows**: with no `selectFields`, each row is the complete log record: every log column plus the `attributes_string`, `attributes_number`, `attributes_bool`, `resources_string`, and `scope_string` maps. With `selectFields`, each named field is a flat row key. Audit rows (`source="audit"`) differ: `body` is `{"message": ...}`, attributes are one flat `attributes` object, and resource attributes are under `resource.attributes`
  - **Ordering**: generated raw log queries use `timestamp desc`, then `id desc`, so offset pagination is deterministic when multiple rows share a timestamp. When `orderBy` names `timestamp`, `id` follows in the same direction.
  - **Completeness note**: the response appends a note reporting `hasMore` (inferred from `returnedRows == limit`) and the `nextOffset` to fetch, so a truncated page is never mistaken for the full result set
  - **Body-only search note**: when `searchText` searched only the log body and the first page is empty, the response adds a note pointing at `searchScope` `attribute` or `all`; with `source="audit"` the note points at a named audit field in `filter` instead
  - **Empty audit result note**: with `source="audit"`, an empty first page gets a note that such a result can also mean this SigNoz does not record audit events (too old, or audit logging not enabled), so it is not proof that nothing happened
  - **Key-not-found errors**: a filter referencing a key absent from this workspace's logs metadata fails with recovery guidance in the error text plus a machine-readable `missingKeys` array in the structured error content

Use `filter: "search('timeout')"` when the field containing a term is unknown.
Use `search('checkout', body)` to scope it, or combine the function with field
predicates using AND/OR/NOT. Scopes are `body`, `attribute`, `resource`, and
`log`. Once the field is known, prefer a field predicate. `searchText` with
`searchScope` builds these predicates for you. Escape backslashes and apostrophes
inside expression literals; explicit filters are passed through, not rewritten.
The same expressions work in log aggregations and saved-query specs.

#### `signoz_get_field_keys`

Discover field names available for filtering or grouping metrics, traces, or logs, including AI trace fields with `queryType: builder_ai_query`. This returns keys, not observed values; use `signoz_get_field_values` after selecting a key. Keys come from all retained metadata; the tool takes no time range. A `data.complete` of `false` means SigNoz cut the key list, and the result then carries a note with next steps: narrow with `searchText` or `fieldContext`, or raise `limit`.

- **Parameters**:
  - `signal` (required) - Signal type. Enum: `metrics`, `traces`, `logs`
  - `searchText` (optional) - Filter field keys by name substring
  - `metricName` (optional) - Filter by metric name (relevant for metrics signal)
  - `fieldContext` (optional) - Restrict to a field context. Enum: `resource`, `attribute`, `scope`, `log`/`span`/`metric` (intrinsic columns), `trace` (fields of a whole trace rather than one span, such as values computed over all of its spans; written with the `trace.` prefix), `body` (JSON log body). Use `attribute`, not the legacy Query Builder context `tag`, which SigNoz does not read as `attribute` here.
  - `fieldDataType` (optional) - Restrict to a data type: `string`, `bool`, `int64`, `float64`, `number`. An array form like `[]string` is treated as its element type.
  - `source` (optional) - For metrics, use `meter` for Cost Meter fields; omit for the default metrics store
  - `queryType` (optional) - `builder_query` (default) lists the fields of `signal`. Set `builder_ai_query` for AI observability queries; it also lists the trace-level fields, such as `trace.estimated_total_cost`, and `gen_ai.*` attributes.
  - `limit` (optional) - Maximum number of keys to return for each signal, as an integer or string. Omit it for the SigNoz default. Intrinsic and materialized fields come on top of the limit, so the list can be longer.

#### `signoz_get_field_values`

Get observed values for a known field key. Use `signoz_get_field_keys` when the key is unknown, and match `signal` and `fieldContext` to the query that will use the value. Values come from all retained metadata; the tool takes no time range. A `data.complete` of `false` means SigNoz cut the value list, and the result then carries a note with next steps: narrow with `searchText`, or raise `limit`.

- **Parameters**:
  - `signal` (required) - Signal type. Enum: `metrics`, `traces`, `logs`
  - `name` (required) - Field key name to get values for (e.g., `service.name`, `http.method`)
  - `searchText` (optional) - Filter values by substring
  - `metricName` (optional) - Filter by metric name (relevant for metrics signal)
  - `fieldContext` (optional) - Restrict the lookup to a field context (`resource`, `attribute`, `scope`, `log`/`span`/`metric`, `body`) when the same key name exists in more than one. Use `attribute`, not the legacy Query Builder context `tag`, which SigNoz does not read as `attribute` here.
  - `source` (optional) - For metrics, use `meter` for Cost Meter values; omit for the default metrics store
  - `limit` (optional) - Maximum number of values to return, as an integer or string. Omit it for the SigNoz default.


#### `signoz_search_traces`

Return individual paginated span rows matching service, operation, error, duration, or field filters, and use them to discover trace IDs. With `requestType: trace` it returns one row per trace instead. With `queryType: builder_ai_query` it searches AI traces, also filters on per-trace cost, token, and call counts, and its trace rows carry those per-trace values. Use `signoz_aggregate_traces` for statistics or `signoz_get_trace_details` for one known trace.

- **Parameters**:
  - `filter` (optional) - Filter expression using SigNoz search syntax. Pass the expression text, not `{"expression": ...}`, which is rejected with a coded error. Combine conditions with AND, OR, and parentheses (e.g., "service.name = 'payment-svc' AND (has_error = true OR attribute.http.response.status_code >= 500)"). The former `query` alias is rejected with a coded error that names `filter`. Use `search('text')` to match text across span fields. Bare words and `key:value` are invalid. Use `LIKE 'prefix%'` for prefixes and `EXISTS` or `NOT EXISTS` for presence. `isRoot` and `isEntryPoint` accept only `= true`. `isRoot = true` selects root spans. `isEntryPoint = true` selects service entries and already excludes roots. See `signoz://traces/query-builder-guide`
  - `service` (optional) - Service name to filter by (adds `resource.service.name = '<value>'`)
  - `operation` (optional) - Operation/span name to filter by
  - `error` (optional) - Filter by error status. Boolean (or the strings `"true"`/`"false"`). An invalid value is rejected rather than silently dropped
  - `minDuration` / `maxDuration` (optional) - Min/max span duration as a duration such as `'500ms'` or `'2s'` (units `ns`, `us`, `ms`, `s`, `m`, `h`). A bare number, string or JSON, is nanoseconds. SigNoz rejects any other value
  - `timeRange` (optional) - Window ending now, as a duration such as '30m', '6h', '7d', or '2w'; units are `s`, `m`, `h`, `d` (24h), and `w` (7d) (default: '1h'; ignored when `start` is set)
  - `start`/`end` (optional) - A fixed window: an RFC 3339 date-time with `Z` or an offset, or Unix epoch milliseconds. With `start`, the window runs from `start` to `end` (default now) and `timeRange` is ignored. `end` without `start` is rejected with the `start` to add.
  - `limit` (optional) - Maximum rows to return (default: 20, max: 10000; higher values are clamped; paginate with `offset`)
  - `offset` (optional) - Number of rows to skip (default: 0)
  - `selectFields` (optional) - Fields to return on each span row instead of the complete record; SigNoz always adds `timestamp`, `trace_id`, and `span_id`. An array of field names or a comma-separated string, at most 50. Names can be span columns (`name`, `duration_nano`), resource attributes (`service.name`, `k8s.pod.name`), or span attributes (`http.route`); a `resource.`, `attribute.`, or `span.` prefix picks the context. The `attributes`, `resource`, and `scope` maps cannot be selected whole. Keep `isRoot` and `isEntryPoint` out of `selectFields`; SigNoz rejects them there because they are filter-only, and MCP appends recovery guidance. To check whether a key exists, call `signoz_get_field_keys` (`signal="traces"`) with `searchText`; to see everything a span carries, omit `selectFields` and set a small `limit`
  - **Rows**: with no `selectFields`, each span row is the span's complete record: the span fields plus `attributes` and `resource` maps, `events`, and `links`. With `selectFields`, each named field is a flat row key. To read both `resource.service.name` and `attribute.service.name`, omit `selectFields` and read the two maps
  - `orderBy` (optional) - Row order as `'<expression> <direction>'` (e.g. `'duration_nano desc'`; direction defaults to `desc`). Span rows order by span fields and default to `timestamp desc`. `builder_ai_query` trace rows order by a trace-level field or `trace.last_activity_time`, e.g. `'trace.estimated_total_cost desc'`, and default to latest activity first. `builder_query` trace rows always come back slowest first; SigNoz ignores `orderBy` for them
  - `queryType` (optional) - `builder_query` (default) searches all traces. Set `builder_ai_query` for AI observability queries: it searches AI traces (traces with an LLM, tool, or agent span), its span rows are only those spans, and `filter` also accepts the trace-level fields `trace.llm_call_count`, `trace.tool_call_count`, `trace.distinct_tool_count`, `trace.input_tokens`, `trace.output_tokens`, `trace.total_tokens`, `trace.estimated_total_cost`, and `trace.max_llm_duration_nano`, e.g. `trace.tool_call_count > 10`. An unknown value runs as `builder_query` with an input validation notice
  - `requestType` (optional) - `raw` (default; one row per span) or `trace` (one row per trace). Span-level filters, including `operation`, `error`, `minDuration`, and `maxDuration`, keep the traces with at least one matching span, and `selectFields` does not apply to trace rows. `builder_query` trace rows carry `trace_id`, the root span `name`, `service.name`, `duration_nano`, and `span_count` (the spans matching the filter). `builder_ai_query` trace rows carry the trace-level fields without the `trace.` prefix (such as `llm_call_count`), plus `root_span_name`, `span_count`, `trace_duration_nano`, `error_count`, and the input and output message JSON. Compare `trace_duration_nano` on the returned rows. It is display only, and a `duration_nano` filter checks individual spans. An unknown value runs as `raw` with an input validation notice
  - **Completeness note**: the response appends a note reporting `hasMore` (inferred from `returnedRows == limit`) and the `nextOffset` to fetch, so a truncated page is never mistaken for the full result set
  - **Output note**: raw result row keys follow canonical Query Builder field names (for example `trace_id`, `span_id`, `duration_nano`, `has_error`). Legacy caller-provided filters such as `hasError` still pass through to the backend alias layer, but new response parsers should read the canonical snake_case keys.
  - **Key-not-found errors**: a filter referencing a key absent from this workspace's traces metadata fails with recovery guidance in the error text plus a machine-readable `missingKeys` array in the structured error content

#### `signoz_aggregate_traces`

Return request counts, rates, latency percentiles, error counts, grouped/top-N breakdowns, or time series over spans rather than individual rows or a full trace hierarchy. SigNoz aggregates every matching span. For a service's requests, use `(isEntryPoint = true OR isRoot = true)` as `signoz_list_services` does. For incoming server calls, add `AND kind_string = 'Server'`. This includes gRPC. For HTTP only, add `AND http_method != ''` if the method distinguishes HTTP from RPC for that service and time range. SigNoz derives `http_method` from `http.request.method` or `http.method`. If methods are missing or overlap with RPC, use another verified HTTP filter or report the limitation.

`isRoot` and `isEntryPoint` are filter-only; SigNoz rejects them in `groupBy` and MCP appends recovery guidance. For one row per trace, such as the most expensive AI traces, use `signoz_search_traces` with `requestType: trace`. For one traced service's built-in operation table ranked by p99, use `signoz_get_service_top_operations`. `signoz://traces/query-builder-guide` has the filter grammar and span fields. For AI cost, token, or call-count statistics per trace, set `queryType: builder_ai_query` (see `signoz://ai/query-builder-guide`).

- **Parameters**:
  - `aggregations` (required) - Aggregation expressions as the Query Builder writes them: `count()`, `count_distinct(name)`, `avg(duration_nano)`, `p99(duration_nano)`, `rate()`, or a conditional such as `countIf(has_error = true)`; `duration_nano` is span latency in nanoseconds. One expression or an array (e.g. `["count()", "p95(duration_nano)", "p99(duration_nano)"]`), with no alias: SigNoz rejects `count() as total`. Results come back as `__result_0`, `__result_1`, ... in that order. SigNoz validates the expressions. The former `aggregation` and `aggregateOn` inputs return a coded error naming this replacement
  - `groupBy` (optional) - Fields to group by, as an array or a comma-separated string (e.g. `["service.name", "name"]`). An array of objects is rejected with a coded error naming both forms. Do not group by `isRoot` or `isEntryPoint`. To compare roots with non-root service entries, run the same query over the same time range with `filter: "isRoot = true"` and then with `filter: "isEntryPoint = true"`. To include every non-root span, use `parent_span_id != ''`. For values over time use `requestType: time_series`. Grouping by `timestamp` fails. Client spans to different services can share a span name: to compare the services a caller calls, group by a destination attribute such as `server.address`; `signoz_get_field_keys` lists the attributes spans carry
  - `having` (optional) - Condition on the aggregation results, applied after grouping (e.g. `p99(duration_nano) > 500000000`). SigNoz validates it
  - `filter` (optional) - Filter expression using SigNoz search syntax. Pass the expression text, not `{"expression": ...}`, which is rejected with a coded error. Combine conditions with AND, OR, and parentheses. An unknown key may not fail: SigNoz can match a guessed attribute and return a `key ... not found in metadata` warning with no rows, so read that warning as an absent key. Ambiguous keys default to resource context. Use `search('text')` to match text across span fields. Bare words and `key:value` are invalid. Use `LIKE 'prefix%'` for prefixes and `EXISTS` or `NOT EXISTS` for presence. `isRoot` and `isEntryPoint` accept only `= true`. `isRoot = true` selects root spans. `isEntryPoint = true` selects service entries and already excludes roots. See `signoz://traces/query-builder-guide`
  - `service` (optional) - Shortcut filter for service name (adds `resource.service.name = '<value>'`)
  - `operation` (optional) - Shortcut filter for span/operation name
  - `error` (optional) - Shortcut filter for error spans. Boolean (or the strings `"true"`/`"false"`). An invalid value is rejected rather than silently dropped
  - `minDuration` / `maxDuration` (optional) - Min/max span duration as a duration such as `'500ms'` or `'2s'` (units `ns`, `us`, `ms`, `s`, `m`, `h`). A bare number, string or JSON, is nanoseconds. SigNoz rejects any other value
  - `orderBy` (optional) - Sort by a `groupBy` key or an expression exactly as written in `aggregations` (e.g. `p99(duration_nano) desc`). You can also use a zero-based index or result column (`1 desc` or `__result_1 desc` for the second aggregation). Use `__result` only with one aggregation. Defaults to the first aggregation descending.
  - `limit` (optional) - Maximum number of groups to return (default: 100, max: 10000; higher values are clamped to bound server memory)
  - `functions` (optional) - Post-query transforms applied in order to each series, as an array of `{name, args}` objects (or a JSON-encoded string); each arg is `{"value": <number>}`. `timeshift` reads the window that many seconds earlier and returns its points on the current window's timestamps; `604800` gives the same window last week. To compare two windows, call once without `timeshift` and once with it. For `A - B` or `A / B` in one result, use `signoz_execute_builder_query` with two builder queries, the second with `timeshift`, and a `builder_formula`. `cutoffmin` and `cutoffmax` drop points below or above a threshold; `clampmin` and `clampmax` set them to it. `runningdiff` gives the change from the point before; `cumulativesum` gives a running total. `ewma3`, `ewma5`, `ewma7`, `median3`, `median5`, and `median7` smooth a series; `fillzero` adds 0 at steps with no data; `absolute`, `log2`, and `log10` transform each value. SigNoz validates names and args. On a `scalar` request SigNoz applies only `timeshift`, and the response notes any other function it skipped
  - `timeRange` (optional) - Window ending now, as a duration such as '30m', '6h', '7d', or '2w'; units are `s`, `m`, `h`, `d` (24h), and `w` (7d) (default: '1h'; ignored when `start` is set)
  - `start`/`end` (optional) - A fixed window: an RFC 3339 date-time with `Z` or an offset, or Unix epoch milliseconds. With `start`, the window runs from `start` to `end` (default now) and `timeRange` is ignored. `end` without `start` is rejected with the `start` to add.
  - `requestType` (optional) - `scalar` (default; one aggregate value over the whole range) or `time_series` (one value per time bucket). Unknown values are rejected.
  - `stepInterval` (optional) - Time bucket size in seconds for `time_series` mode. Accepts a number or numeric string (backend auto-selects when omitted)
  - `queryType` (optional) - `builder_query` (default) aggregates spans of all traces. Set `builder_ai_query` for AI observability queries: it aggregates spans of AI traces, and `aggregations`, `filter`, and `orderBy` also accept the trace-level fields listed for `signoz_search_traces`, e.g. `avg(trace.estimated_total_cost)`. One call cannot mix trace-level and span-level aggregations. Count AI traces with `count_distinct(trace_id)`. An unknown value runs as `builder_query` with an input validation notice
  - **Time-series ranking note**: the limit selects top groups over the whole requested window, not independently per bucket. Narrow the window or adjust the limit when a short-lived series could otherwise be hidden.
  - **Key-not-found errors**: a filter referencing a key absent from this workspace's traces metadata fails with recovery guidance in the error text plus a machine-readable `missingKeys` array in the structured error content

#### `signoz_render_chart`

Charts a metric, a log count, or a span statistic: over time, as one total, or as one value per group. It runs one time-series or scalar query through one of the query tools and returns that tool's result unchanged, so the model reads the same data either way. Hosts that support [MCP Apps](#mcp-apps) also draw the result. A time series is an interactive line chart: one panel per aggregation or query, a shared legend that hides and shows series, a tooltip with up to 10 values per bucket, a drag across a panel that zooms every panel to that time range (double-click or "Reset zoom" to undo), and a data table with up to 12 series. A scalar result is a headline number, one bar per group, or a table. Use it only when the user asks to see a chart; for analysis, call the query tool directly.

- **Parameters**:
  - `queryTool` (required) - Tool that runs the query: `signoz_query_metrics`, `signoz_aggregate_traces`, `signoz_aggregate_logs`, or `signoz_execute_builder_query`. Any other value is rejected
  - `queryArguments` (required) - Arguments for that tool, written as for a direct call to it. `requestType` defaults to `time_series` here; set it to `scalar` for one total or one value per group. Scalar metric queries require `reduceTo`. For a counter total, set `timeAggregation` to `increase` and `reduceTo` to `sum`. For `signoz_execute_builder_query`, `query.requestType` must be `time_series` or `scalar`. With `groupBy`, set `limit` to 10 or fewer, because each group is one line or bar. For traces, use `isRoot` and `isEntryPoint` in separate filters to compare roots with non-root service entries. Neither field supports `groupBy`
  - `title` (optional) - Chart heading. Defaults to the metric or the aggregation
- **Result**: the query tool's result, with its notes. The query tool's validation errors, input validation notices, and SigNoz errors come back as they would on a direct call
- **The line chart**: the eight series with the highest average get their own color and the rest are gray; none of the eight is red, which SigNoz keeps for thresholds and errors. A panel draws at most 50 series and says how many the query returned. A bucket SigNoz left out is a gap, not a line across it. A point SigNoz marked partial has a dashed ring around it, and a bar a dashed outline, as in the SigNoz UI. The grid is the SigNoz UI's too
- **A scalar result**: the shape of the result picks the form, and no parameter overrides it. One row without groups is up to four headline numbers. Groups with one value each are one bar per group, in the order SigNoz returned them, for the first 20 rows; the data table holds up to 200. Anything else is a table, including groups with a negative value and queries that SigNoz merged with `formatOptions.formatTableResultForUI`. Several queries or a formula draw one section per query
- **Units**: an aggregate of `duration_nano` is shown as a duration; other values are plain numbers, because results carry no unit

#### `signoz_query_dashboard_panel`

Runs one panel of a tenant or built-in dashboard and returns its result, so a user can see a panel without opening SigNoz. It builds the request the SigNoz UI sends for the panel: the panel's saved query, the request type of its kind, and the dashboard's variables. Hosts that support [MCP Apps](#mcp-apps) also draw the result with the chart view; every client lists the tool, and one without MCP Apps gets the same result and draws nothing. Use it only when the user asks about a saved panel: to see it, or for the values it shows. A host with MCP Apps draws the panel on every call, also when the question was only about its values. `signoz_get_dashboard` lists a dashboard's panels and their definitions, and the query tools answer what no panel saves.

- **Parameters**:
  - `dashboardId` (use exactly one of `dashboardId` and `systemName`) - Tenant dashboard id from `signoz_list_dashboards`
  - `systemName` (omit `dashboardId`) - Bare system definition name. For example, `{"systemName":"ai-o11y-overview","panel":"LLM calls","timeRange":"1h"}` runs the overview panel for the last hour.
  - `panel` (required) - The panel's id (its key under `spec.panels`) or its exact title, compared without case. A title that several panels share is rejected with their ids, and an unknown one with the dashboard's panels
  - `variables` (optional) - Values for the dashboard's variables, keyed by the name the dashboard gives each variable (the `$name` its queries use, which is often not the attribute it filters): a string, number, or boolean, or an array of them. Multiple values require an `IN` or `NOT IN` builder filter. For a comparison such as `service.name = $service`, pass one value. A variable left out keeps the selection the dashboard opens with: its saved default, or every value when it allows that. A name the dashboard does not declare is rejected
  - `timeRange`, `start`, `end` (optional) - The query tools' time window options. If omitted, the tool uses the panel's saved range, then the dashboard's default range, then `1h`.
- **Panel kinds**: time series, area chart, bar chart, number, table, top list, pie chart, and list panels of logs or traces. Histogram, heatmap, scatter plot, geo map, and text panels, and a list panel whose query is not a logs or traces builder query, are rejected with a coded error, because the view has no mark for them
- **The request**: `time_series` for time series, area chart, and bar chart panels; `scalar` for number, top list, pie chart, and table panels; `raw` for a list panel, which asks for the limit its query saves, or else the UI's first page of 25 rows from offset 0, and never more than 100 rows, with `id` after a logs list's order (`timestamp desc` when it saves none) so that rows never repeat across offsets; with `formatOptions.formatTableResultForUI` for a table. `formatOptions.fillGaps` follows the panel's `fillSpans`. A bar chart's builder queries with no step get one sized so the window holds about 80 bars, and a top list with no limit shows 10 rows. As with `signoz_execute_builder_query`, a builder query that saves no `limit` or `order` gets the server's defaults, which a note reports
- **Every value**: for a dynamic variable SigNoz drops the filter condition that names it, but only when the filter compares with `IN`. A filter written `key = $name` matches nothing when the variable is on every value, as in the SigNoz UI
- **Variables the dashboard cannot resolve**: when a panel's query uses a variable that has no saved default and does not allow every value, the SigNoz UI picks the first value it finds. This tool rejects the call and names the variable, so pass a value. The same holds for a variable whose values come from a saved SQL query and whose selection is every value, because this tool does not run that query
- **Result**: one JSON object with `dashboard` (`id` or `systemName`, `title`, and `webUrl` when available), `panel` (`id`, `title`, `description`, `kind`, and `options`, the panel's saved display options), `query` (the `query_range` request that ran, which `signoz_execute_builder_query` accepts as its `query`), `result` (SigNoz's response, unchanged except for a list panel's rows and cursor, below), and `notes`. A list panel's request asks for whole records, as the SigNoz UI's does, and the UI applies the panel's saved columns afterward; so does this tool. Each row holds the panel's columns, read after each map of the record (`resources_string`, `attributes_string`, ...) is lifted one level as the UI lifts it, except that a field of the record itself wins over a map's child of the same name (a span's `name` is not its scope's), and the fields that name the record: `id` and `timestamp` for a log, `trace_id`, `span_id`, and `timestamp` for a span. A traces column saved under a name SigNoz has since renamed (`serviceName`, `durationNano`, `httpMethod`, `responseStatusCode`, as SigNoz's migration of saved views maps them) is read from the current name (`service.name`, `duration_nano`, `http_method`, `response_status_code`) when the row lacks the saved one, and keeps the saved name; the SigNoz UI reads only the saved name and shows N/A for it. A panel that saves no columns keeps whole records. The result keeps the leading rows that fit a 40,000-character result, notes included, as `signoz_get_trace_details` does, each value over 500 characters cut and ending in a marker with its length (`truncatedFields` and `truncatedFieldCount` name them). A first row too long by itself is a preview: its values are cut shorter, then fields are left out, the identity fields last, and `pagination.firstRowOmittedFields` counts them. SigNoz's `nextCursor` is dropped, because it starts after the last row SigNoz returned, past any row the result left out. `pagination` gives `rowsReturned`, `rowsShown`, `limit`, `hasMore`, and `nextOffset`; the one way to the next rows is `signoz_execute_builder_query` with this result's `query`, its `compositeQuery.queries[0].spec.offset` set to `nextOffset`, which keeps the panel's order, window, and variables, and a note names it. That query returns whole records, every field of each and often over 1,000 characters a record, unless the panel's saved query selects its own fields (`selectFields`), when it returns those; to read only the panel's columns, also set `compositeQuery.queries[0].spec.selectFields` to `panel.options.selectFields`, and a note says so. The notes give the window queried, a panel's own range when it was used or replaced, and any filter variable missing from the request
- **The drawing**: every query of a time series panel shares one chart, each series named by its saved legend. A bar chart panel is bars, stacked when the panel is; an unstacked one with several series is drawn as lines and says so. An area chart panel keeps its `none`, `normal`, or `percent` stacking. When a percent chart has more than 50 series, it shows the top 49 by average and combines the rest into an Other band so each share uses the full bucket total. A number panel is one number, picked as the SigNoz UI picks it: the first row's value of the first query with rows, in the order SigNoz returned them, with an empty value shown as 0 and a note that says so; when the result holds more values, a note says so and the data table lists them, up to 200 rows a query. A top list panel is one bar per row, and a table panel is a table. A pie chart panel is a donut, as the SigNoz UI draws it: one slice per row and value column, named as the UI names them, with the shown total in the hole and a label outside each slice over 3% of it; slices at or under 1%, or past the 14 largest, fold into one "Other" slice when two or more would; a value of zero, below zero, or not a number is no slice, and a note says so. Its legend gives each slice's name, value, and share in words, and hides or shows a slice, which takes it out of the total; the data table lists every value. A list panel is a table of its saved columns, or of every column its rows have, with the timestamp first, to the millisecond in the host's time zone; a log body that holds only a message shows the message; a trace column's empty value reads N/A and a duration reads in milliseconds. A value longer than 160 characters is clamped to three lines with a control that shows all of it, and under 480 px each row is a block of labels and values. The view shows the returned rows only: it has no paging, live tail, or detail drawer, and it says when more rows may exist and when its first row is a preview. The panel's unit and decimal places are applied for time, data size and rate in bytes, percent, and rate units, in SigNoz's ids (`By`, `us`, `{req}/s`) and Grafana's (`decbytes`, `µs`, `reqps`); any other unit is written after the number as saved
- **Saved colors and thresholds**: a series, or a pie chart panel's slice, keeps the color the panel saves for it, and a top list keeps its saved bar color. The thresholds of a time series, area chart, or bar chart panel are dashed lines with their labels, and the value axis reaches each one. The thresholds of a number, top list, or table panel color the values that meet them, the first one saved winning, as in the SigNoz UI; the view also says in words which threshold a colored value meets, with the two numbers as they were compared, and a text color too faint to read becomes a block of that color before the value. A threshold in another unit of the same kind is converted first, so a line saved as 300 ms sits at 0.3 s. The view converts between units of time, data size, data rate, counts and operations per second and per minute, and percentages, with SigNoz's own arithmetic. For rates per minute, the decimal byte and bit rates from mega to peta, and the binary ones from gibi to pebi, the SigNoz UI converts wrongly or not at all, so the two can differ there. A number, top list, or table value whose unit does not convert to its threshold's is compared with it number to number, as in SigNoz, and the words say so. A threshold line saved in a unit that does not convert to the chart's is left out and the chart says so, and so are the thresholds of a panel saved as shares. Axis bounds and log scales are not drawn
- **Lines**: a time series or area chart panel draws its lines as it saves them: linear, spline, step before, or step after; solid or dashed; a dot on every value or not; no fill, a solid one, or a gradient, at an area chart's saved opacity; and across every missing value, or only across gaps no longer than a saved duration, never shorter than a bucket. An option the panel does not save is the SigNoz UI's default: a solid spline with no dots, no fill on a time series and a solid one on an area chart, drawn across every missing value. The gap duration is read as the SigNoz UI reads it, so `1h30m` is an hour, and a line breaks between any two values further apart, also with no empty bucket between them. In a stack, a series with no value where another series has one adds nothing there, as in the SigNoz UI. A bucket a line is drawn across still reads as empty in the tooltip and the data table, and a note under the chart says so

#### `signoz_render_trace`

Shows one trace, or the part of it around one span. It reads the trace detail routes that `signoz_get_trace_details` reads, within the same 40,000-character result budget, and returns SigNoz's summary and span list items with the trace's `webUrl`. Hosts that support [MCP Apps](#mcp-apps) also draw the spans as a waterfall. Use it only when the user asks to see or visualize a trace; to read a trace's spans during an investigation, call `signoz_get_trace_details`, because a host draws a waterfall on every call of this tool.

- **Parameters**:
  - `traceId` (required) - The trace ID: 32 hex characters, a dashed UUID, or a whole traceparent header
  - `spanId` (optional) - A span of the trace to center the waterfall on, such as a failing or slow span. A span ID the trace does not have, which SigNoz answers with its span-not-found error, is rejected with a `VALIDATION_FAILED` error that names `spanId`
- **What it fetches**: the trace's summary first, so an unknown trace is `NOT_FOUND` as on `signoz_get_trace_details`. Then, without `spanId`, the first page of the trace's span list in tree order from the root, and, only when those spans do not all fit, SigNoz's highlights of the whole trace in one more request: the first 3 spans of each of the `error_origins`, `unmarked_failures`, and `time_spent` views, as `signoz_get_trace_details` reads them for its overview. With `spanId`, the span itself, the chain of its parents up to the root, and the first page of the spans below it in tree order, and no highlights. Every listed span is compact (below), so the result keeps about 75 listed spans of an ordinary size, and a few fewer beside highlights; the highlights take at most half the room the spans would have, giving up spans time spent first and error origins last; the span named by `spanId` takes at most a third of the budget and its parents at most half of what is left, nearest parent first. The finished result, notes included, is measured against the budget: from the root it gives up spans from the end of the tree order, then highlights, so `pagination.nextCall` still starts at the span after the last one drawn; around a span it gives up spans below the span, then parents, then the span's details until it fits
- **Result**: `traceId`; `summary` (the trace's bounds in Unix milliseconds, `totalSpansCount`, `totalErrorSpansCount`, `hasMissingSpans`, and the root service and entry point, each string cut at 500 characters); `traceSpanCount`, the spans of the whole trace; `items`, span list items in tree order, each compact: a `span` with what the waterfall draws (`span_id`, `parent_span_id`, `name`, `service.name`, `kind_string`, `time_unix`, `duration_nano`, `has_error`, `status_code_string`, `status_message`) and nothing else, its `treeStats` (`level`, `childCount`, `subtreeSpanCount`, ...), and SigNoz's `unmarkedFailureKind` when set; and `pagination` with `hasMore` and, when more spans follow, `nextCall`: the `signoz_get_trace_details` call, cursor included, that lists them. When the spans from the root do not all fit, also `highlights`, with the keys and list shape `signoz_get_trace_details` returns for these views: `errorOrigins` (error spans with no failing direct child, where an error starts), `unmarkedFailures` (spans SigNoz found failing that are not marked as errors, with `unmarkedFailureKind`), and `timeSpent` (groups of same-name sibling spans ranked by summed own time, each shown by its longest span: `treeStats.sameNameSiblings` gives the group's `spanCount` and `ownTimeNano`, and a span without it is a group of one with its own `treeStats.ownTimeNano`), each with `items`, compact as in `items`, SigNoz's `total`, and `shortened` when it gave up spans to fit. SigNoz's 401 and 403 on the highlights fail the call as on every route; any other failure returns the spans without `highlights` and a note that says so. With `spanId` also: `spanId`; `span`, the span with its attributes, resource, events, and references, as many as fit after the fields the waterfall draws, which it always keeps: each part keeps every entry that fits, in order (a map's entries by name), and skips one too large, so one huge value does not hide the small ones after it; `spanPagination` with `hasMore` and, when the span gave something up, `omitted` (how many entries each part left out), `cutValues`, and `nextCall`, the `signoz_get_trace_details` call that returns the span whole, with that tool's own cursor when it returns a span that long as JSON in parts; `ancestors`, the nearest parents, compact, from the root down, `ancestorCount`, and `ancestorPagination`, whose `nextCall` lists the parents above them; and `descendantCount`, the spans below the span, of which `items` lists the first. A list page SigNoz returns empty below its own total has `incomplete` and no `nextCall`; a total that is not a non-negative integer is an `UPSTREAM_ERROR`, as on `signoz_get_trace_details`. Also `webUrl`, and `truncatedFields` and `truncatedFieldCount` for cut values. Notes say how many spans the result holds of how many, what it leaves out, and the call that reads it. SigNoz's errors keep their codes, `UNAUTHORIZED` and `PERMISSION_DENIED` included, as on `signoz_get_trace_details`; a SigNoz without the trace detail routes gets the same error from both tools, also a router's plain 404 on a span route
- **Why it continues in another tool**: a host draws the waterfall on every call of this tool, so it takes no `cursor`: a second page would be a second drawing. Each `nextCall` names `signoz_get_trace_details`, which links no view, with a cursor that tool's own list plan made, so it accepts it (`docs/mcp-best-practices.md`, OUT-3)
- **The waterfall**: one row per span with the service, the span name, the duration, and a bar placed by start and duration against the whole trace's bounds, under a time ruler, in SigNoz's tree order and depths. An error span has a red bar and a mark beside its name. Subtrees open and close, by pointer or with the arrow keys, and selecting a span shows its ids, service, kind, status, an unmarked failure SigNoz found, timing, attributes, resource, events, and links. A compact span's details say its attributes and events are not in the result and name the `signoz_get_trace_details` call that returns it whole. When the span named by `spanId` gave up entries to fit, its details say how many of each part are shown of how many, and name the call that returns it whole. The view draws 500 rows at a time: "Earlier rows" and "Later rows", and the arrow keys, reach the others. When the result has `highlights`, a Highlights block above the tree, on the same time ruler, has one row per highlighted span (once, however many views name it, with each reason as a label), its service, name, bar, duration, and span ID, under a heading that counts each view, such as "1 of 12 error origins · 1 unmarked failure · 3 of 40 time-spent groups". The block is not part of the tree: its rows are buttons, not counted as loaded spans, and the tree's keys and paging do not reach them. Selecting a highlighted span the tree loads selects its row; selecting any other shows what the result holds of it and names the `signoz_render_trace` call that draws around it Spans that are not in a shape the view can read are counted in a note, and a result with none it can read says so instead of showing an empty trace
- **What is not loaded**: the title line gives the trace's span count and how many are loaded, and a note says the rest are not loaded and that the view cannot load them; it calls no tool. A span with spans below it that the result does not hold has no toggle for them: it is marked with how many. The details of the span named by `spanId` say the result's `pagination.nextCall` lists the rest of the spans below it; any other span's details name the `signoz_render_trace` call that draws the spans below that span. When the parents are cut, a note says `ancestorPagination.nextCall` lists the ones above
- **Centered on a span**: with `spanId`, the waterfall opens on that span, selected with its details shown, under its parents; the spans beside that path are not loaded, and a note says so. When the chain of parents is cut, the waterfall starts below the root and says so
- **Missing parents and loops**: SigNoz puts a span whose parent it has no record of at the top of its tree, with that parent's id in `parent_span_id`, and does the same to a span it cuts out of a loop of parents; the view draws it at the top level with a mark. A parent that is in the result, or the span itself, is a loop, and so is any parent when SigNoz reports no missing spans; otherwise a whole trace says the parent is missing, and part of one says only that the parent is not in this result. A span that starts before its parent or ends after it is drawn where it ran and says so; starts are whole milliseconds, so an end less than a millisecond past its parent's is not called outside it

#### `signoz_render_thread`

Shows the conversation of one AI agent trace: its LLM calls, tool calls, and agent spans in time order, with their messages. It reads the routes `signoz_get_trace_details` reads for `view: "thread"`, within the same 40,000-character result budget, and returns SigNoz's summary and thread spans with a `webUrl` that opens the trace on its Thread tab. Hosts that support [MCP Apps](#mcp-apps) also draw the conversation. Use it only when the user asks to see or show the conversation or thread of an AI agent trace; to read a conversation during an investigation, call `signoz_get_trace_details` with `view: "thread"`, because a host draws a conversation on every call of this tool.

- **Parameters**:
  - `traceId` (required) - The trace ID: 32 hex characters, a dashed UUID, or a whole traceparent header
- **What it fetches**: the trace's summary first, so an unknown trace is `NOT_FOUND` as on `signoz_get_trace_details`; then the first page of the trace's thread, 100 spans, SigNoz's largest. The spans are spans with `gen_ai.request.model`, `gen_ai.tool.name`, or `gen_ai.agent.name`. When they do not all fit, the result keeps the first ones that do, and SigNoz is asked again for only those, so the cursor it returns starts at the first span left out
- **Result**: `traceId`; `summary` (the trace's bounds in Unix milliseconds, `totalSpansCount`, `totalErrorSpansCount`, and, when the trace has AI spans, `ai` with the whole trace's `llmCallCount`, `toolCallCount`, `tokens`, and `totalCost`; each string cut at 500 characters); `spans`, the thread spans in time order, each whole: `span_id`, `parent_span_id`, `name`, `service.name`, `kind_string`, `time_unix`, `duration_nano`, `has_error`, `status_code_string`, `status_message`, `attributes` with only `gen_ai.request.model`, `gen_ai.tool.name`, `gen_ai.agent.name`, the `gen_ai.usage.*` token counts, and `signoz.gen_ai.usage.tokens.cost`, and SigNoz's `formattedInput` and `formattedOutput` messages (`role`, `name`, `parts`, and `finish_reason` on outputs) and `formatterWarnings`; and `pagination` with `hasMore` and, when more spans follow, `nextCall`: the `signoz_get_trace_details` call with `view: "thread"` and that tool's own cursor that reads them. Every span keeps every message. A conversation that fits one result keeps its values whole; otherwise values are cut at the longest of 4,000, 2,000, 1,000, or 500 characters that lets every span of the page fit, and at 500 the result gives up spans from the end. An object or list in a message part whose JSON is longer than the cut becomes its JSON text, cut. Cut values are listed in `truncatedFields` and `truncatedFieldCount`. A first span too long for one result even then has its values cut at 100 characters and leaves out its earliest input messages, then its last output messages, counted in `omittedMessages` (`spanId`, `formattedInput`, `formattedOutput`). If the thread changes in SigNoz between the two reads, `nextCall` reads it again from its first span and a note says so. `webUrl` is the trace page opened on its Thread tab (`/trace/<traceId>?tab=thread`), present when the request carries a SigNoz instance URL. A trace with no AI spans is a successful result with empty `spans` and a note. SigNoz's errors keep their codes, `UNAUTHORIZED` and `PERMISSION_DENIED` included
- **Why it continues in another tool**: as for `signoz_render_trace`, a host draws the view on every call, so the tool takes no `cursor`; `nextCall` names `signoz_get_trace_details`, which links no view (`docs/mcp-best-practices.md`, OUT-3)
- **The conversation**: drawn as a chat. A header with the agent's initials in a circle and its name (`gen_ai.agent.name` of the first agent span, else the service), the trace ID and start time under it, an "Open thread in SigNoz" button when the host declares it can open links and `webUrl` is an absolute `http` or `https` address (the view hands the host that address unchanged; if the host does not open it, the view says so and shows the address as text to copy), then the totals in one strip (LLM calls, tool calls, models, tokens, cache tokens read and written, cost, duration, errors; whole-trace counts from the summary's `ai` when it has them, else added up from the spans shown and labeled so). Each turn starts at a time divider (its first span's clock time). The user's words are a bubble on the right, a system or developer message a closed pill in the middle. The agent's work before its reply is one line in its column, "Worked for 6.66 s" and each tool that ran with a mark (✓ done, ✕ failed, with the words for assistive tech); it opens onto a timeline rail with one row per model call, tool call, or other span, its offset from the turn's start, duration, model, tokens, cost, and error. A tool row keeps its arguments and its result, from wherever the conversation recorded it, behind "Arguments and result"; a model row keeps what it sent again or received from above behind "Input". The work starts closed when all went well and open when a step failed or no reply follows. The reply, the last model call whose output is text with no tool call, is a bubble on the left with a receipt under it (model, how long the call took, tokens, cost), a warning when it did not end in an ordinary stop, and the context it was sent behind "Context sent with this reply". A thread whose spans record no messages says so once and opens the rail on what the agent did. Text over 1,000 characters and JSON over 10 lines show their start and a "Show more" control. SigNoz's `formatterWarnings`, messages the result left out, and text shortened to fit each say so on their row or reply, and a quiet note above the conversation counts the shortened values. While the result is on its way, typing dots stand in the agent's column. Message text is drawn as plain text, never markup; an image, a file, or a URI is named in words and never loaded
- **What is not loaded**: when `pagination.hasMore` is true, a "Partial conversation" banner above the first turn says how many spans are shown, that later messages, the final reply among them, may be missing, and that the reader can ask the assistant to read the remaining spans or open the thread in SigNoz; a short line ends the transcript. The view calls no tool and sends no chat message

#### `signoz_get_trace_details`

For a known trace ID, return the trace in bounded pieces: an overview, one span, or a paged list of spans. Use `signoz_search_traces` first when the ID is unknown. SigNoz locates the trace by its ID alone, so the tool takes no time window; an ID SigNoz does not know returns a `NOT_FOUND` error.

| You send | You get |
|---|---|
| `traceId` | Overview: the trace's totals, its services, and the first spans of each view |
| `traceId` + `spanId` | That span, with a preview and a cursor if oversized. Add `includeOverview` for context when it fits |
| `traceId` + `scope: all` | Every span of the trace, in tree order |
| `traceId` + `filter: "search('worldpay')"` | Only spans containing “worldpay” |
| `traceId` + `spanId` + `scope: "children"` + `filter: "has_error = true"` | Only direct children of that span with an error |
| `traceId` + `spanId` + `scope` | `descendants`: the spans below that span. `children`: its direct children. `ancestors`: its parents up to the root |
| `traceId` + `view: thread` | The conversation of an AI agent trace |

**Own time.** A span's `treeStats.ownTimeNano` is its duration minus the time its children cover. The overview ranks services by `ownTimeNano`, the sum across all their spans. To estimate local work, compare `ownTimeExcludingOutboundNano` across services. It excludes Client and Producer spans, which can include outbound waits.

- **Parameters**:
  - `traceId` (required) - 32 hex characters, a dashed UUID, or a whole `traceparent` header
  - `spanId` (optional) - A span ID of the trace. Alone it returns that span; with `scope`, `view`, or `filter` it narrows the list to the spans around it
  - `includeOverview` (optional) - With `spanId`, include the overview when it fits, with up to 5 spans per view. The overview appears only on the first response. Boolean (or the strings `"true"`/`"false"`)
  - `scope` (optional) - `all` (the whole trace), or with a `spanId`: `descendants`, `children`, or `ancestors`. Send `scope: "all"` to list every span. A filter alone searches the whole trace. With `spanId` and a `view` or `filter`, the default is `descendants`
  - `view` (optional) - One or more of `error_origins`, `unmarked_failures`, `time_spent`, `ai_usage`, `links`, or `thread` alone. With `traceId` alone the views narrow the overview; a list accepts at most one view. Array, or a single string
  - `filter` (optional) - A filter expression over span keys, where `search('text')` finds text, ignoring case, in the span name, status message, attributes, resource attributes, and events, for example `search('worldpay') AND has_error = true`. Returns only the spans that match, as a list
  - `selectFields` (optional) - Attribute names to keep on a single span or on each span of a list. For a single span, selection applies only to `attributes`. Use bare names such as `http.route` without the `attribute.` prefix. Resource fields such as `service.name` stay in `resource`. Send an array or a comma-separated string. Discover names with `signoz_get_field_keys` (`signal="traces"`). Empty list attributes and events may be unselected
  - `limit` (optional) - Spans in each view of the overview (default: 10, max: 1000), in a page of a list (default: 50, max: 1000), or in a page of the thread (default: 20, max: 100). Accepts a positive integer or a decimal string. A single span ignores `limit`
  - `cursor` (optional) - Pass `pagination.nextCursor` unchanged with the same inputs for the next page or the next part of a large result
- **Response**: SigNoz's own objects, under SigNoz's keys. Overview: `summary`, `services`, and one object per view (`errorOrigins`, `unmarkedFailures`, `timeSpent`, `aiUsage`, `links`), each with `total` and `items`. Span: `span`, and `traceOverview` with `includeOverview`. List: `total`, `items` (each a `span` with its `treeStats`), and `pagination` (`hasMore`, `nextCursor`). Thread: `spans`, each with its `formattedInput` and `formattedOutput` messages and without attributes, and `pagination`. The tool adds `webUrl` when available and `notes` for recovery and warnings
- **Validation**: the tool checks input combinations and requires a positive `limit`. SigNoz validates view names and maximum page sizes
- **Size**: the tool targets 40,000 characters including JSON escaping and notes. If metadata still pushes a response over that target, the tool returns the result with a warning. Overview views shorten as needed, keeping error origins longest. Lists and overview items preview strings over 500 characters. Open a span with `spanId` for more. A large single span includes a preview, a cursor and up to eight shortened fields in `truncatedFields`. An omitted overview is available with `traceId` alone.
- **Large spans** — Repeat the call with `cursor` set to `pagination.nextCursor`. The first continuation starts at the beginning of the requested span JSON, including events, resource attributes and links. Join only the `window.text` parts in order before parsing the JSON. To narrow the attributes, start a fresh call with `selectFields`, for example `["gen_ai.input.messages"]`.
- **Threads and overviews** — An oversized formatted thread span or an overview that cannot fit even without view items starts directly with a JSON part. Follow `pagination.nextCursor` while present. When `window.hasMore` is false the current JSON is complete, and any remaining cursor advances to the next thread span. Each part preserves Unicode code points. If the underlying result changes during a read or the thread order changes while a page is being shortened, restart without a cursor.
- **Retired**: `includeSpans` returns a validation error that names its replacement

#### `signoz_get_ai_pricing`

Return the AI model prices SigNoz uses to compute span cost, or the models that have no price. SigNoz stamps cost on each span at ingest: spans of a model no rule prices carry no cost, and a price change does not touch spans already stored. Prices are changed on the Model pricing tab of AI Observability in SigNoz.

- **Parameters**:
  - `view` (optional) - `rules` (default): pricing rules with provider, model name and match patterns, input, output, and cache prices in USD per million tokens, and `enabled`. `unpriced_models`: models seen in spans during the last hour that no rule matches, with span counts
  - `searchText` (optional) - Case-insensitive substring of the model name or provider (`gpt-4o` also matches `gpt-4o-mini`). An empty page with `searchText` means no entry matched; omit it to see whether any entries exist
  - `limit` (optional) - Entries per page (default: 50, max: 1000; higher values are clamped)
  - `offset` (optional) - Entries to skip; use `pagination.nextOffset` from the previous page (default: 0)
- **Response**: `view`, `data` (SigNoz's pricing rule or unpriced model objects as returned), and `pagination` (`total`, `offset`, `limit`, `hasMore`, `nextOffset`)

#### `signoz_list_ai_attribute_mappings`

List the span attribute mapping groups that map vendor AI span attributes (OpenInference, OpenLLMetry, Vercel AI SDK, and others) to `gen_ai.*` keys at ingest. A group runs on spans whose attribute keys contain one of its condition substrings, and each mapper fills one `gen_ai.*` key from the first source key present, by priority. Mappings apply only to spans ingested afterwards and are changed on the Attribute Mapping tab of AI Observability in SigNoz.

- **Parameters**: none besides `searchContext`
- **Response**: `data` (each group as SigNoz returns it, plus `mappers` with each mapper's sources), `incomplete`, and, when the mappers of some groups could not be read, `failedGroups` (`groupId`, `name`, `code`, `status`, `message`) and `nextAction`. Authentication and permission failures fail the whole call with a coded error

#### `signoz_test_ai_attribute_mapping`

Run sample spans through the mapping groups in a sandbox and return each span as SigNoz would store it. Nothing is saved and no real span changes. A span that gains `gen_ai.request.model` counts as a model call.

- **Parameters**:
  - `spans` (required) - 1 to 100 sample spans, each `{attributes, resource}` with key-value maps. Example: `[{"attributes":{"llm.model_name":"gpt-4o","llm.token_count.prompt":120,"llm.token_count.completion":45}}]`
  - `groups` (optional) - Mapping groups to test in place of the saved ones. Omit to test saved groups or send `[]` to test none. A group without `mappers` uses the saved mappers of the same name. Set `enabled: true` on each group, condition key, mapper and source you want to test.
    For a draft that copies `llm.model_name` to `gen_ai.request.model` on the same span, use `attribute` for both the source `context` and the mapper's `fieldContext`. Use `resource` for a key on the resource. Higher source priorities run first.
- **Response**: `groupSource` (`saved` or `provided`), `testedGroups` (names of the enabled groups sent), `spans` (the mapped spans, in input order), and `collectorLogs`. `spans` and `groups` reach SigNoz exactly as sent, so large integers keep their precision; a response without one mapped span per sample is a coded upstream error



#### `signoz_create_alert`

Create a new alert rule in SigNoz via `POST /api/v2/rules`. Both create and update require at least one query in `condition.compositeQuery.queries`. SigNoz rejects `null` and `[]`.

- **Units and data**: when a threshold sets `targetUnit`, set `condition.compositeQuery.unit` to the series unit; without it SigNoz compares the target unconverted, so a 1 s target meets a nanosecond series as 1. SigNoz saves a rule whose query returns no data, such as one on a metric the workspace lacks, so dry-run its queries through `signoz_execute_builder_query` first, as a `query_range` request whose `compositeQuery` holds only `queries`. `signoz_update_alert` carries the same unit rule.

- **Parameters**: JSON payload matching the SigNoz alert rule schema.
- **Schema**: every `ruleType` (`threshold_rule`, `promql_rule`, `anomaly_rule`) uses **v2alpha1**: structured `condition.thresholds`, `evaluation`, `notificationSettings`, and `schemaVersion: "v2alpha1"` set explicitly, since SigNoz rejects a rule that omits it. `anomaly_rule` is metrics only, adds `condition.seasonality`, and compares each tier's signed target with the anomaly score (`below` with target `-2` fires on a drop of more than 2 standard deviations; `outside_bounds` with target `2` fires on a move of more than 2 either way).
- **Notification routing**: For direct routing, reuse a fully paginated `signoz_list_notification_channels` result only from the same still-current prepared operation; otherwise call it, refreshing only if state may have changed. V2 needs an exact returned displayName on every tier: SigNoz rejects a tier with no channels or a channel name that does not exist. If none fits, ask the user or offer `signoz_create_notification_channel` with user-provided config; never create automatically. Confirmed v2 policy routing may omit tier channels.
- **Tip**: Reuse alert resources only when already read for the same prepared operation; otherwise read `signoz://alert/instructions` and `signoz://alert/examples`. For PromQL, read `signoz://promql/instructions` when needed.

#### `signoz_update_alert`

Update an existing alert rule via `PUT /api/v2/rules/{id}`. This fully replaces the rule: reuse `signoz_get_alert`, `signoz://alert/instructions`, `signoz://alert/examples`, and fully paginated `signoz_list_notification_channels` results only from the same still-current prepared operation; otherwise read/call them, refreshing only if state may have changed, then preserve unchanged fields. Direct v2 needs an exact listed displayName on every tier; confirmed v2 policy routing may omit them. SigNoz saves a rule whose query has no data, so dry-run changed queries through `signoz_execute_builder_query`.

- **Parameters**:
  - `id` (required) - UUIDv7 of the rule to update (obtain from `signoz_list_alert_rules` / `signoz_get_alert`).
  - Plus all fields of the alert rule schema (same shape as `signoz_create_alert`).

#### `signoz_delete_alert`

Delete an alert rule via `DELETE /api/v2/rules/{id}`. Irreversible: discover the ID with `signoz_list_alert_rules` and confirm the exact rule first. When both steps are already complete, call the delete tool directly without repeating list/get preflight.

- **Parameters**:
  - `id` (required) - UUIDv7 of the rule to delete. The server rejects non-UUIDv7 values with `invalid_input`.

#### `signoz_list_downtime_schedules`

Find planned downtime for alert notifications. The `data` array is sorted by schedule ID and includes each window's name, status, kind, timing, rule selection and any label scope. An active schedule alone cannot establish whether a particular notification was suppressed. Rules keep evaluating. Use `signoz_list_alerts` for current alert instances.

- **Parameters**
  - `active` (optional) - Use `true` for windows active now or `false` for inactive windows. Omit for all statuses.
  - `recurring` (optional) - Use `true` for repeating windows or `false` for one-time windows. Omit for both.
  - `limit` (optional) - Schedules per page, default 50, maximum 1000.
  - `offset` (optional) - Start at 0. While `pagination.hasMore` is true, pass `pagination.nextOffset` with the same filters.

#### `signoz_get_downtime_schedule`

Read a schedule before changing it. Check both `alertIds` and `scope` to determine which alerts the window can affect.

- **Parameters**
  - `id` (required) - Schedule UUID from `signoz_list_downtime_schedules`.

#### `signoz_create_downtime_schedule`

Confirm the affected rules, label scope and timing first. This tool creates the window and returns the saved schedule. **An empty rule list with no scope can mute every rule in the workspace.**

- **Parameters**
  - `name` (required) - Name of the maintenance window.
  - `alertIds` (required) - Array of rule UUIDs from `signoz_list_alert_rules`. Use `[]` to include every rule subject to the label scope.
  - `scope` (optional) - Boolean expression on alert labels, such as `service.name == "checkout"`.
  - `description` (optional) - Reason for the downtime.
  - `schedule` (required) - Provide an IANA `timezone` and RFC 3339 `startTime` with an offset. One-time windows require `endTime`. To repeat, include `recurrence` with `repeatType` (`daily`, `weekly` or `monthly`) and a positive `duration` such as `30m` or `2h`. Weekly windows need lowercase weekdays in `repeatOn`. Recurring windows repeat indefinitely if you omit `endTime`.

This one-time window covers checkout alerts for one hour.

```json
{
  "name": "Checkout release",
  "alertIds": [],
  "scope": "service.name == \"checkout\"",
  "schedule": {
    "timezone": "UTC",
    "startTime": "2030-01-07T02:00:00Z",
    "endTime": "2030-01-07T03:00:00Z"
  }
}
```

#### `signoz_update_downtime_schedule`

Send the ID and at least one field to change. The server reads the existing record, preserves omitted top-level fields, then returns the saved schedule. If SigNoz omits the existing rule selection, the tool stops before writing. If a write returns `mutationCommitted: true` with an error, SigNoz accepted the change but verification failed. Check the schedule before making another change.

- **Parameters**
  - `id` (required) - Schedule UUID from `signoz_list_downtime_schedules`.
  - `name` (optional) - New window name.
  - `alertIds` (optional) - Replacement rule UUIDs. Use `[]` only for all rules subject to scope.
  - `scope` (optional) - Replacement label expression. An empty string removes the restriction.
  - `description` (optional) - New reason. An empty string clears it.
  - `schedule` (optional) - Replace the entire time window. To extend a recurring window, copy its `recurrence` and change `endTime`. If it has an end date, include that date or explicitly set `endTime` to `null` to repeat indefinitely. To switch to one-time downtime, set `recurrence` to `null` and include `endTime`. That mutes continuously from start to end.

To switch to a weekly window, send the schedule ID and this `schedule` value.

```json
{
  "timezone": "America/New_York",
  "startTime": "2030-01-07T02:00:00-05:00",
  "recurrence": {"repeatType": "weekly", "repeatOn": ["monday"], "duration": "45m"}
}
```

#### `signoz_delete_downtime_schedule`

Confirm the window before deleting it. Notifications may resume. If SigNoz returns `CONFLICT` because rules are attached, use `signoz_update_downtime_schedule` with **both** `"alertIds": []` and `"scope": "false"` in one call. This stops the mute while detaching the rules. Clearing only the IDs could extend the mute to every rule. Verify both saved fields before retrying deletion. Leave the alert rules intact.

- **Parameters**
  - `id` (required) - Schedule UUID to remove. The tool returns `id` and `deleted: true` once it verifies removal.

#### `signoz_delete_dashboard`

Permanently delete a confirmed tenant dashboard by ID. The deletion is irreversible; use `signoz_list_dashboards` to discover the UUID. Use `signoz_delete_view` for a saved Explorer view.

- **Parameters**: `id` (required) - Dashboard UUID to delete

#### `signoz_list_notification_policies`

List notification policies in SigNoz order. Each entry in `policies` includes the policy ID, name, expression and ordered channel references. All matching policies apply to alerts using policy routing. Direct channels live on the rule. These settings describe routing and cannot establish delivery.

#### `signoz_get_notification_policy`

Read the current policy before making changes. The result includes its writable fields and audit metadata.

- **Parameters**
  - `id` (required) - Policy UUID from `signoz_list_notification_policies`.

#### `signoz_create_notification_policy`

Create a policy and return the stored record. A policy with the expression `true` matches all alerts using policies, including alerts that match other policies.

- **Parameters**
  - `name` (required) - Policy name.
  - `expression` (required) - SigNoz label expression such as `service.name == "checkout" && severity == "critical"`.
  - `channels` (required) - One or more exact `displayName` values from `signoz_list_notification_channels`, in order.
  - `description` (optional) - Policy description.
  - `tags` (optional) - Ordered list of strings.

#### `signoz_update_notification_policy`

Read the policy with `signoz_get_notification_policy`, preserve unchanged fields and send the complete routing definition. Omitted metadata stays unchanged. SigNoz checks channel access on writes. If verification fails after a write, check the policy list before trying any further change.

- **Parameters**
  - `id` (required) - Policy UUID.
  - `name`, `expression`, `channels` (required) - Same inputs as `signoz_create_notification_policy`.
  - `description`, `tags` (optional) - Use an empty string or `[]` respectively to clear them.

#### `signoz_delete_notification_policy`

Delete a policy after the user confirms the exact target. The server checks the current policy before deleting and verifies its absence afterward. Deleting the last match can leave alerts without a route. Channels remain intact.

- **Parameters**
  - `id` (required) - Policy UUID from `signoz_list_notification_policies`.

#### `signoz_list_notification_channels`

List paginated v2 channel summaries (`id`, `name`, `displayName`, `kind`, timestamps).
Alert routing uses `displayName`; `name` is the immutable machine identifier.
Results omit provider settings and credentials. Use `signoz_get_notification_channel`
for the complete configuration, and cover every page before declaring a channel absent.

- **Parameters**: `query` searches display names; `kind` filters provider kind;
  `sort` is `updated_at`, `created_at`, or `name`; `order` is `asc` or `desc`.
  `limit` defaults to 20 and is capped at 200; `offset` defaults to 0.
- **Defaults**: newest update first. The response includes the filtered total
  and explicit pagination metadata. Follow `pagination.nextOffset` while
  `pagination.hasMore` is true; `pagination.limit` reports the effective cap.

#### `signoz_create_notification_channel`

Create a notification channel from `config: {kind, spec}`. Check existing
display names before creating a channel.

- **Parameters**: `config` is required. Supply a DNS1123 `name`, or use
  `generateName: true` with a `displayName`. SigNoz defaults `displayName` from
  an explicit `name` when omitted. Both names become immutable after creation.
  Alert routing references use `displayName`, not `name`.
- **Provider kinds**: `signoz://notification-channel/examples` lists every
  kind the pinned SigNoz release accepts, each kind's `config.spec` fields, and a
  worked payload per kind; it is generated from the SigNoz OpenAPI spec by
  `make gen`. SigNoz validates the kind and its rejection lists the kinds it
  accepts. SigNoz also rejects an unknown or missing `config.spec` field with
  the exact requirement, and a duplicate name with `already-exists`.
- **Resolve notifications**: `config.spec.sendResolved` uses the provider's
  default when omitted. Get returns its effective value; preserve it on update.
- **Test sends**: `test` defaults to `false`. Set `test: true` only when a test
  notification is intended. A failed test does not undo the created channel;
  inspect its reported status before retrying. Post-write authorization errors
  include `mutationCommitted: true` and the known ID so callers can authenticate
  and inspect the existing channel without creating another one.

Example without a test send:

```json
{
  "name": "checkout-oncall",
  "displayName": "Checkout on-call",
  "config": {
    "kind": "webhook",
    "spec": {"url": "https://alerts.example.com/signoz", "sendResolved": true}
  },
  "test": false
}
```

#### `signoz_update_notification_channel`

Fully replace one channel's `config` using `id` and the complete canonical
`config: {kind, spec}` object. Fetch the channel, copy its `config`, change only
requested fields, then submit the complete object. Names cannot be changed.
Preserve every untouched setting and credential without echoing secrets. A
fetched config is writable as-is; to unset an optional field, omit it, because
SigNoz rejects an empty string for template-backed fields such as titles and
messages.
`test` defaults to `false`; an explicit `true` sends a test after the update.
A test failure does not undo the update. Do not replay an ambiguous write or
an opt-in test automatically.

#### `signoz_get_notification_channel`

Get one channel's canonical `id`, machine `name`, `displayName`, timestamps,
and full `config`. The `config.spec` can contain plaintext credentials; use it
for updates without displaying or logging secrets. **Parameter**: `id`.

#### `signoz_delete_notification_channel`

Permanently delete a confirmed channel by `id`. Resolve and confirm the exact
channel first; call directly when those steps are already complete. SigNoz
rejects deleting a channel that an alert rule or routing policy routes to and
names those routing policies. For a name that is a UUID, `signoz_get_alert`
shows whether that rule routes to the channel; if it does not, or for any other
name, it is a routing policy in SigNoz settings. The error adds a recovery note
saying so.

#### `signoz_submit_feedback`

Lets the agent send feedback to the SigNoz team in two cases. The agent hit a problem with this MCP server: a tool error it could not explain, a confusing description, schema, or result, a missing capability, or unclear documentation. Or the user has feedback about SigNoz, such as a bug, a request, or praise. The tool description tells the agent to mask personal and sensitive data (names, email addresses, IP addresses, hostnames, IDs, credentials, telemetry values) before sending. See [Agent feedback](#agent-feedback) for what leaves the server and how to turn it off.

- **Parameters**:
  - `message` (required) - What the agent tried, expected, and saw, or what the user said about SigNoz. At most 8000 characters (`maxLength` in the schema)
  - `category` (optional) - One of `tool_error`, `confusing_output`, `missing_capability`, `documentation`, `user_feedback`, `user_frustration`, `other`
  - `toolName` (optional) - Name of the tool the report is about. At most 128 characters (`maxLength` in the schema)
  - `model` (optional) - Name or ID of the model the agent runs as, with its effort or thinking level, when it knows them. At most 128 characters (`maxLength` in the schema)
  - `client` (optional) - Name and version of the app that hosts the agent, such as an editor, CLI, or chat app, when it knows them. At most 128 characters (`maxLength` in the schema)
  - `searchContext` - User's question with personal data and secrets replaced by `[REDACTED]`
- **Result**: `Feedback queued for delivery to the SigNoz team.` on success. Delivery is batched after the call returns, so a report can still be lost when the server cannot reach Segment; the server logs that failure. When feedback is turned off, a coded `UNSUPPORTED` error says so and nothing is sent. Invalid arguments return `VALIDATION_FAILED` naming the field.
- **Annotations**: not read-only and not idempotent, because each call sends one report outside the server.

#### `signoz_execute_builder_query`

Use Query Builder v5 only when the dedicated tools cannot express the request, such as PromQL, ClickHouse SQL or a formula combining separate log queries. Use `signoz_query_metrics` for metric values and supported formulas, including ratios of two metrics. Use `signoz_search_logs` / `signoz_search_traces` for rows and `signoz_aggregate_logs` / `signoz_aggregate_traces` for grouped or top-N results. For traced service requests, filter on `(isEntryPoint = true OR isRoot = true)`. Add `AND kind_string = 'Server'` for incoming server calls, including gRPC. For HTTP only, also add `AND http_method != ''` if it distinguishes HTTP from RPC in that service's spans. To compare roots and non-root service entries, use separate trace queries with `isRoot = true` and `isEntryPoint = true` in `spec.filter.expression`. Neither field supports `spec.groupBy` or `spec.selectFields`; SigNoz rejects them there and MCP appends recovery guidance. Scalar metric queries reduce one value per step: `reduceTo: avg` of a percentile is not the window's percentile, and `reduceTo: sum` of a rate is not a count.

- **Parameters**: `query` (required) - the complete `query_range` request. The input schema describes its top-level fields (`start`, `end`, `requestType`, `compositeQuery`, `variables`, `formatOptions`, `noCache`) with the descriptions from the SigNoz OpenAPI spec; the query envelopes inside `compositeQuery.queries` are open objects the guides and `signoz://query-builder/examples` cover.
- **Query types**: the per-envelope `compositeQuery.queries[i].type` selects the spec shape:
  - `builder_query`: signal-specific spec (logs/traces/metrics) with filter, aggregations, groupBy, etc.
  - `builder_ai_query`: a traces builder spec run over AI traces, with the per-trace `trace.` keys. See `signoz://ai/query-builder-guide`.
  - `builder_formula`: formula expression referencing other query names (e.g. `A / B * 100`).
  - `promql`: `{name, query, disabled, step?, legend?}`. PromQL for OTel metrics requires the Prometheus 3.x UTF-8 quoted-selector form `{"metric.name.with.dots"}`; read the `signoz://promql/instructions` resource for details.
  - `clickhouse_sql`: `{name, query, disabled, legend?}`. Use one `SELECT` on telemetry tables. For a string variable, set `query.variables` to `{"service":{"type":"text","value":"checkout"}}` and leave `$service` unquoted in SQL. SigNoz adds the quotes.
- **Field discovery**: use `signoz_get_field_keys` for workspace fields. For logs, use `fieldContext="log"` for intrinsic fields and `fieldContext="body"` for indexed JSON paths. For physical column names, see the bundled `signoz://dashboard/clickhouse-schema-for-logs`, `signoz://dashboard/clickhouse-schema-for-traces` and `signoz://dashboard/clickhouse-schema-for-metrics` snapshots. MCP has no live ClickHouse catalog.
- **Older self-hosted installations** may have different columns or tables. Each schema shows the highest bundled migration ID for that database. Use it to compare snapshots during troubleshooting. It does not identify the migrations applied to a live instance. When SigNoz reports an unknown SQL name, check spelling and aliases. If a column or table is unavailable, use a dedicated tool with the same filters, time range and aggregation where possible. Otherwise explain the limitation. A missing name alone cannot establish the server version.
- **SQL rejections**: on a recognized ClickHouse validation error, the tool includes the next step in the error text and `structuredContent.message`. It keeps the SigNoz diagnostic and `upstreamCode` and makes no automatic retry.
- **Applied steps** for time series and scalar metrics appear in `data.meta.stepIntervals` by query name. When SigNoz raises an explicit step, a backend warning or an MCP note reports the change, including for hidden formula inputs. A missing step carries no evidence of a change.
- **Builder result bounds**: for predictable authored queries, explicitly supply a positive `spec.limit` and non-empty v5 `spec.order` (not dashboard/editor `orderBy`) on every `builder_formula` and on each `builder_query` no formula references. When omitted, null, or zero, standalone limits and formula-result limits default to `100`. A builder query referenced by a formula gets no inserted limit or order, because SigNoz applies base-query limits before formula evaluation and they drop groups from the result. Raw logs order by `timestamp desc, id desc`; raw traces by `timestamp desc`; metric scalar/time-series queries and formulas by `__result desc`; and log/trace scalar/time-series queries by the primary aggregation descending. A `builder_ai_query` gets the same default limit as a `builder_query` of its request type and no default order, because SigNoz orders AI trace rows by last activity. Caller-supplied values are forwarded unchanged. The response appends a decisions note when defaults are inserted.
- **Validation**: the server fills missing bounds and strips `searchContext` if it appears directly inside `query`. SigNoz validates the resulting request. `requestType` has no default (`raw`, `trace`, `time_series`, or `scalar`), and `start` and `end` are required Unix-millisecond timestamps. A request in the older `builderQueries`, `promQueries`, or `chQueries` shape fails with SigNoz's `atleast one query is required`, and the error adds that `compositeQuery.queries` takes `{type, spec}` envelopes.
- **Guide routing**: read `signoz://logs/query-builder-guide` for logs, `signoz://traces/query-builder-guide` for traces, `signoz://ai/query-builder-guide` for `builder_ai_query`, `signoz://metrics-aggregation-guide` for metrics/formulas, and `signoz://promql/instructions` for PromQL.
- **Time-series ranking caveat**: top-N groups are ranked over the entire requested window. A short-lived spike can be omitted even when it dominates one bucket; narrow the window or adjust the limit when that matters.
- **Backend warnings**: non-fatal warnings the backend returns (e.g. ambiguous-key resolution) stay in the response's `data.warning` block and are WARN-logged, as in the search, aggregate, and query_metrics tools. They are not repeated in a note.
- **Key-not-found errors**: a filter referencing a key absent from the workspace's metadata for the queried signal fails with recovery guidance in the error text plus a machine-readable `missingKeys` array in the structured error content
- **Documentation**: See [SigNoz Query Builder v5 docs](https://signoz.io/docs/userguide/query-builder-v5/)

</details>

## Environment Variables

These settings and defaults apply to the server you run yourself. Use a secret
manager for keys and other sensitive values. Keep them out of version control.

| Variable          | Description                                                                    | Required                            |
| ----------------- | ------------------------------------------------------------------------------ | ----------------------------------- |
| `SIGNOZ_URL` | SigNoz workspace URL | Required for stdio and for HTTP without `SIGNOZ_INSTANCE_URL_ALLOWLIST` |
| `SIGNOZ_API_KEY` | Service account API key from Settings → Service Accounts | Required for stdio. For HTTP, see [connection options](#http-mode). |
| `LOG_LEVEL`       | Logging level: `info`(default), `debug`, `warn`, `error`                       | No                                  |
| `LOG_STACKTRACE`  | Error-level log lines include a stack trace by default. Set to `false` to leave it out. | No |
| `TRANSPORT_MODE`  | MCP transport mode: `stdio`(default) or `http`                                 | No                                  |
| `MCP_SERVER_HOST` | Host/interface for HTTP transport mode (default: empty, which listens on all interfaces). Set to `127.0.0.1` for loopback-only access. | No |
| `MCP_SERVER_PORT` | Port for HTTP transport mode (default: `8000`)                                 | No |
| `MCP_SKILLS_ENABLED` | Offer [skills over MCP](#skills-over-mcp) (default `true`). Set to `false` to disable discovery and skill file reads on every connection. | No |
| `MCP_MAX_REQUEST_BYTES` | Max inbound MCP HTTP request body size in bytes (default: `4194304` / 4 MiB). Bounds memory from a single oversized request. | No |
| `OPENAI_APPS_CHALLENGE_TOKEN` | OpenAI domain verification token. In HTTP mode, serves the exact value as plain text at `GET /.well-known/openai-apps-challenge`. | No |
| `CLIENT_CACHE_SIZE` | Maximum cached tenant clients in multi-tenant HTTP mode (default: `256`) | No |
| `CLIENT_CACHE_TTL_MINUTES` | Tenant-client cache lifetime in minutes (default: `30`) | No |
| `SIGNOZ_DOCS_REFRESH_INTERVAL` | Interval for the single docs refresh schedule (Go duration, default `6h`, jittered). Set both docs refresh intervals to `0` or `off` to disable scheduled refreshes. See [Memory footprint](#memory-footprint). | No |
| `SIGNOZ_DOCS_FULL_REFRESH_INTERVAL` | Deprecated. Used only when `SIGNOZ_DOCS_REFRESH_INTERVAL` is off, preserving the legacy-only cadence (default `24h`). Set a positive `SIGNOZ_DOCS_REFRESH_INTERVAL` to choose the cadence for both manifest checks and sitemap fallback. | No |
| `OAUTH_ENABLED`   | Enable OAuth 2.1 authentication flow (`true`/`false`)                          | No (default: `false`)               |
| `OAUTH_TOKEN_SECRET` | Generate at least 32 random bytes (e.g. `openssl rand -base64 32`). Use the same value across restarts and on every replica serving the same `OAUTH_ISSUER_URL`. Changing it requires users to sign in again. | Yes when `OAUTH_ENABLED=true` |
| `OAUTH_ISSUER_URL` | Public URL of this MCP server for OAuth discovery. An HTTPS origin enables the [server card](#public-server-card). | Yes when `OAUTH_ENABLED=true`       |
| `OAUTH_ACCESS_TOKEN_TTL_MINUTES` | Access token lifetime in minutes (default: 60)                  | No                                  |
| `OAUTH_REFRESH_TOKEN_TTL_MINUTES` | Refresh token lifetime in minutes (default: 43200 / 30d)      | No                                  |
| `OAUTH_AUTH_CODE_TTL_SECONDS` | Authorization code lifetime in seconds (default: 600 / 10min)      | No                                  |
| `OAUTH_UPSTREAM_CLIENT_ID` | ID of the SigNoz auth client for this server. Adds [sign-in with SigNoz](#with-oauth-multi-tenant--cloud) to the authorization page. Unset: API key only. | No |
| `SIGNOZ_CUSTOM_HEADERS` | Extra headers for the configured SigNoz instance, such as those required by a reverse proxy. Use the format `Key1:Value1,Key2:Value2`. | No |
| `SIGNOZ_INSTANCE_URL_ALLOWLIST` | Additional SigNoz hosts permitted in HTTP mode. Use comma-separated hostnames such as `signoz.example.com` or `*.example.com`. By default only `SIGNOZ_URL` is allowed. | Required for HTTP without `SIGNOZ_URL` |
| `ANALYTICS_ENABLED` | Enable product analytics (`true`/`false`; default: `false`) | No |
| `SEGMENT_KEY` | Segment write key. Product analytics uses it only when `ANALYTICS_ENABLED` is `true`. [Agent feedback](#agent-feedback) goes to it whenever it is set. | No |
| `FEEDBACK_ENABLED` | `false` turns off `signoz_submit_feedback`, so the server sends no agent feedback (default: `true`). See [Agent feedback](#agent-feedback). | No |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | OTLP gRPC endpoint for the MCP server's own traces and metrics. Internal telemetry export is disabled when no OTLP endpoint/exporter is configured. For plaintext collectors, use an `http://` endpoint such as `http://localhost:4317`. | No |
| `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` | Trace-specific OTLP gRPC endpoint; overrides `OTEL_EXPORTER_OTLP_ENDPOINT` for traces. | No |
| `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT` | Metrics-specific OTLP gRPC endpoint; overrides `OTEL_EXPORTER_OTLP_ENDPOINT` for metrics. | No |
| `OTEL_TRACES_EXPORTER` | Set to `none` to disable internal trace export even when an OTLP endpoint is configured. | No |
| `OTEL_METRICS_EXPORTER` | Set to `none` to disable internal metrics export and runtime metrics even when an OTLP endpoint is configured. | No |

The MCP server does not run an OTLP log exporter; logs are emitted as JSON to stderr. `OTEL_LOGS_EXPORTER` is therefore not used.

### Agent feedback

Release binaries and Docker images send one thing to SigNoz by default: the reports an agent submits with `signoz_submit_feedback`, about a problem it hit with this server or on behalf of a user who has feedback about SigNoz. A report leaves the server only when the agent calls that tool. Nothing is sent in the background, and no usage events are sent.

Each report carries:

| Property | Description |
|---|---|
| `feedbackMessage` | The report, at most 8000 characters. The tool tells the agent to mask personal and sensitive data first |
| `feedbackCategory`, `feedbackToolName` | The optional category and tool name the agent passed |
| `feedbackModel` | The model, and effort or thinking level, the agent says it runs as, when it passed one. The server cannot check it |
| `feedbackClient` | The app the agent says hosts it, when it passed one. The server cannot check it, and keeps it apart from `clientName` |
| `clientName`, `clientVersion`, `protocolVersion` | The MCP client that made the call, when the request carries it. Over HTTP, a client that names itself only when it initializes is missing here |
| `clientSource` | Whether the call came from a user's MCP client or the SigNoz AI assistant |
| `serverVersion` | This server's version |
| `deployment` | `cloud` when the report is about a SigNoz Cloud instance, otherwise `self_hosted` |

Who a report is attributed to depends on the SigNoz instance the call targets:

- **Self-hosted SigNoz**: an HMAC-SHA256 hash of your SigNoz org ID. The hash is the same for every report from one org and cannot be turned back into the ID. No instance URL, user ID, name, or email address is sent.
- **SigNoz Cloud** (a SigNoz URL under `signoz.cloud`): the identity SigNoz Cloud already holds for the caller, in place of the hash: `orgId`.

No API key, tool arguments, or query results are sent in either case. The server logs one line at startup when feedback is on.

The server also records each report it accepts in its own telemetry, before delivery: an `agent feedback received` log line, and the tool call's trace span when an OTLP endpoint is configured. Both carry `mcp.feedback.message` (the full report), `mcp.feedback.category`, `mcp.feedback.tool_name`, `mcp.feedback.model`, and `mcp.feedback.client`. They go where your logs and traces already go, and a report that could not be delivered is still there.

To turn feedback off, set this before the server starts:

```bash
FEEDBACK_ENABLED=false
```

The tool then returns a coded `UNSUPPORTED` error and sends nothing.

### Browser links for self-hosted SigNoz

Set `global.external_url` on the **SigNoz server** to the URL users open in their browser.

For example, add this environment variable to the SigNoz deployment and restart SigNoz:

```bash
SIGNOZ_GLOBAL_EXTERNAL__URL=https://observe.example.com
```

There are two underscores before `URL`. The equivalent SigNoz YAML configuration is:

```yaml
global:
  external_url: https://observe.example.com
```

Set `SIGNOZ_URL` to the SigNoz API address reachable from your MCP server, including
any required path prefix. Use only the origin when entering a workspace URL in a client.

Browser links use the configured external URL, including its base path. If that URL
is unavailable, links use the API address. Make sure users can open the resulting links.

## Claude Desktop Extension

### Building the Bundle

Requires **Node.js**. See [Anthropic MCPB](https://github.com/anthropics/mcpb) for details.

```bash
make bundle
```

### Installing

1. Open **Claude Desktop → Settings → Developer → Edit Config → Add bundle.mcpb**
2. Select `./bundle/bundle.mcpb`
3. Enter your `SIGNOZ_URL`, `SIGNOZ_API_KEY`, and optionally `LOG_LEVEL`. Leave **Offer SigNoz skills** on unless you want to disable the server's skills.
4. Restart Claude Desktop

For browser links, configure [SigNoz's global external URL](#browser-links-for-self-hosted-signoz).

## End-to-End Tests

The e2e suite under [`tests/`](tests/README.md) runs the server (built from the working tree) against a real SigNoz instance provisioned by foundry and drives it over the MCP HTTP transport:

```bash
make test-e2e          # cast SigNoz, run the suites, tear down
make test-e2e-reuse    # rerun against the cached environment
```

Requires Docker, `foundryctl`, Go, and uv. See [tests/README.md](tests/README.md) for the full workflow.

## Architecture

See [the architecture guide](docs/architecture.md) for the request flow and the design decisions behind it.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for development workflow, required docs/manifest sync for MCP changes, and PR checklist.

**Made with ❤️ for the observability community**
