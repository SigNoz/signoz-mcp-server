# Plan: Connect a client and authorize a SigNoz workspace

Status: Done
Issue: https://github.com/SigNoz/growth-pod/issues/1942
PR: https://github.com/SigNoz/signoz-mcp-server/pull/555

## Context

The requested surfaces are the hosted browser guide at `/mcp` and the form at
`/oauth/authorize`. The guide covers three clients, leaves readers to copy by
selection, and gives little help distinguishing the MCP URL from their workspace
URL. The form handles that mistake after submission. It uses a separate dark-only
design, loads a third-party font and hides key creation instructions on hover.
Neither page uses the product's components.

## Approach

Render SigNoz Periscope components to static Go templates during the existing
frontend build. Use the same typography, header and light and dark themes for
both pages. Keep region choices and instructions usable without scripts. Make
the server URL and commands easy to copy. Give the authorization form a
recognizable client, a return destination and visible instructions for creating
a key. Keep the read-only role guidance in the setup guide. Keep all OAuth
validation, callbacks and token handling intact.

## Files to Modify

- `mcp-apps/` and `Makefile` build and check the templates, with Storybook for review.
- `.github/workflows/checks.yaml` sets up Go to generate the Chrome fixtures.
- `internal/connectui/` shares the embedded templates and local styles.
- `internal/mcp-server/setup.go` and `internal/oauth/handlers.go` supply the page data.
- The existing HTTP and OAuth tests exercise the rendered pages.
- `README.md` updates the authentication steps and keeps the existing install links.
- `docs/architecture.md` describes the rendering boundary.

## Key Decisions

### 2026-12-23 — Render product components at build time

Keep React, SigNoz UI and its styling dependencies out of the running server and
the user's browser. Use native links, radio inputs and a POST form for operations
that must work without JavaScript. Only the guide needs clipboard enhancement.
The form must never include an API key in a response or load external resources.

### 2026-12-23 — Keep the two addresses distinct

The MCP server URL comes only from the published registry and configured issuer.
The workspace URL is the address a user opens to see their data. It stays on the
authorization form. No request header, tenant value or query string customizes
an install command.

### 2026-12-23 — Exercise the same pages in Storybook and Chrome

Use the product's page stories as a reference for controls and interactions.
Generate complete documents with the Go handlers and synthetic requests. Serve
these in Storybook frames with form submission disabled. Replay them as
top-level documents in Chrome to enforce the real response policies. Native
client radios support arrow keys without loading a React runtime. The editor
links are ordinary anchors so each app can handle its own protocol.

## Reference Links

- [Public guide](https://signoz.io/docs/ai/signoz-mcp-server/)
- [Periscope steps](https://periscope.signoz.io/?path=/story/primitive-components-steps--steps-showcase)
- [Periscope fields](https://periscope.signoz.io/?path=/story/primitive-components-field--label-focuses-the-control)
- [MCP Server stories](https://github.com/SigNoz/signoz/blob/557f1f90fb0d10417a5293a8e3b426d166d87761/frontend/src/pages/Settings/McpServer/stories/McpServer.stories.tsx)
- [Login stories](https://github.com/SigNoz/signoz/blob/557f1f90fb0d10417a5293a8e3b426d166d87761/frontend/src/pages/Login/stories/Login.stories.tsx)
- [Earlier setup page](2026-12-17-mcp-setup-page.md)

## Verification

- The OAuth handler tests submit the rendered form, complete the code exchange
  and retry after a rejected key with the original workspace and state.
- A local client connected to the SigNoz demo through the dark authorization
  form. An unauthenticated tools list returned 401. The client checked the
  callback state, exchanged the code with PKCE and listed 70 tools using the
  issued token. No workspace resources changed.
- Chrome exercised all six regions and clients, both installer formats, 36
  clipboard writes, clipboard denial, setup without scripts and a local callback.
  Checked 15 widths from 320 to 1440 pixels in both themes.
- Built Storybook, exercised the controls across all 36 region and client
  combinations and checked the form and error state for three callback types.
- Axe reported no violations for the six clients and both authorization states
  in light and dark themes. Switching the system theme with JavaScript off kept
  the entered workspace and key in both the initial form and the retry form.
- `make ci READY=1 BASE=origin/main` passed, including 45 Chrome tests and all
  12 protocol conformance scenarios. `actionlint` and `npm audit` passed.

## Outcome

The hosted guide and authorization page share SigNoz components. The server
continues to negotiate HTML only for eligible browser requests. The form makes
no third-party requests. MCP tools, resources, OAuth grants and the wire
catalog are unchanged.
