import { ArrowUpRight, ClipboardCopy, SquareTerminal } from "@signozhq/icons";
import { Button } from "@signozhq/ui/button";
import { Steps } from "@signozhq/ui/steps";
import { Typography } from "@signozhq/ui/typography";
import type { ReactNode } from "react";
import { keyGuide, newTab } from "./links";
import { clientNames, marks } from "./clients";

function CopyBlock({ label, children }: { label: string; children: string }) {
	return (
		<div className="snippet">
			<pre>
				<code>{children}</code>
			</pre>
			<span className="copy" hidden>
				<Button type="button" size="sm" variant="ghost" color="secondary" prefix={<ClipboardCopy />} aria-label={label}>
					<span className="copy-label">Copy</span>
				</Button>
			</span>
			<span role="status" />
		</div>
	);
}

function StepHeading({ children }: { children: string }) {
	return (
		<Typography as="h2" variant="paragraph" size="medium" weight="bold" color="main" textOverflow="wrap">
			{children}
		</Typography>
	);
}

function Region() {
	return (
		<section>
			<StepHeading>Get your MCP server URL</StepHeading>
			<p>
				Choose the region shown in SigNoz under <strong>Settings → Ingestion</strong>.
			</p>
			<nav aria-label="Workspace region">
				{"{{range .Regions}}{{if eq .URL $.Endpoint}}"}
				<a href="{{.URL}}" aria-current="page">
					{"{{.Name}}"}
				</a>
				{"{{else}}"}
				<a href="{{.URL}}">{"{{.Name}}"}</a>
				{"{{end}}{{end}}"}
			</nav>
			<CopyBlock label="Copy MCP server URL">{"{{.Endpoint}}"}</CopyBlock>
		</section>
	);
}

type ClientID = keyof typeof clientNames;

function Client({ id, children }: { id: ClientID; children: ReactNode }) {
	return (
		<>
			<input
				id={id}
				type="radio"
				name="client"
				value={id}
				defaultChecked={id === "chatgpt"}
				aria-controls={id + "-instructions"}
			/>
			<label htmlFor={id}>
				{id === "codex" ? (
					<SquareTerminal size={21} aria-hidden="true" />
				) : (
					<svg width="20" height="20" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
						<path d={marks[id === "desktop" ? "claude" : id]} fillRule="evenodd" />
					</svg>
				)}
				{clientNames[id]}
			</label>
			<div className="instructions" id={id + "-instructions"}>
				{children}
			</div>
		</>
	);
}

function InstallLink({ url, children }: { url: string; children: string }) {
	return (
		<Typography.Link variant="label" size="base" weight="medium" display="inline-flex" gap={2} textOverflow="visible" href={url}>
			{children} <ArrowUpRight aria-hidden="true" size={14} />
		</Typography.Link>
	);
}

function Clients() {
	return (
		<section>
			<StepHeading>Add SigNoz to your client</StepHeading>
			<fieldset aria-label="Choose a client">
				<div className="clients">
					<Client id="chatgpt">
						<ol>
							<li>
								Open{" "}
								<a href="https://chatgpt.com/plugins" {...newTab}>
									Plugins
								</a>{" "}
								and select <strong>+ → Add custom MCP server</strong>.
							</li>
							<li>
								Name it <strong>SigNoz</strong>, add a short description and paste the MCP server URL above.
							</li>
							<li>
								Choose <strong>OAuth</strong>, review access and select <strong>Create as a plugin</strong>.
							</li>
						</ol>
					</Client>
					<Client id="codex">
						<p>Run these commands in your terminal. The login command opens your browser.</p>
						<CopyBlock label="Copy Codex commands">
							{"codex mcp add signoz --url {{.Endpoint}}\ncodex mcp login signoz"}
						</CopyBlock>
					</Client>
					<Client id="claude">
						<p>Run this command in your terminal to add SigNoz for all your projects.</p>
						<CopyBlock label="Copy Claude Code command">
							{"claude mcp add --scope user --transport http signoz {{.Endpoint}}"}
						</CopyBlock>
						<p>
							In Claude Code, run <code>/mcp</code>, select <strong>signoz</strong> and choose <strong>Authenticate</strong>.
						</p>
					</Client>
					<Client id="desktop">
						<p>In Claude Desktop or on claude.ai, open <strong>Customize → Connectors</strong>.</p>
						<p>
							<strong>Team and Enterprise members</strong> can select <strong>Connect</strong> next to <strong>SigNoz</strong>.
							If SigNoz is missing, ask an organization owner to open{" "}
							<strong>Organization settings → Connectors → Add → Custom → Web</strong> and add SigNoz using the MCP server URL above.
						</p>
						<p>
							<strong>On an individual plan</strong>, select <strong>+ Add → Add custom connector</strong> and paste the MCP
							server URL above. Choose <strong>Continue → Add</strong>, then <strong>Connect</strong>.
						</p>
					</Client>
					<Client id="vscode">
						<p>
							<InstallLink url="vscode:mcp/install?{{.VSCodeConfig}}">Add to VS Code</InstallLink> and confirm the installation.
							Start the server when prompted.
						</p>
						<details>
							<summary>Manual setup in .vscode/mcp.json</summary>
							<CopyBlock label="Copy VS Code configuration">{`{
  "servers": {
    "signoz": { "type": "http", "url": "{{.Endpoint}}" }
  }
}`}</CopyBlock>
						</details>
					</Client>
					<Client id="grok">
						<p>
							<InstallLink url="cursor://anysphere.cursor-deeplink/mcp/install?name=signoz&config={{.GrokConfig}}">
								Add to Grok Build
							</InstallLink>{" "}
							(formerly Cursor) or run this command in your terminal.
						</p>
						<CopyBlock label="Copy Grok Build command">{"grok mcp add -t http signoz {{.Endpoint}}"}</CopyBlock>
						<p>
							In the terminal agent, run <code>/mcps</code>, select <strong>signoz</strong> and press <code>i</code> to sign in.
						</p>
					</Client>
				</div>
			</fieldset>
			<details>
				<summary>Using another client?</summary>
				<p>
					Name the server <strong>SigNoz</strong>, paste the MCP server URL and select Streamable HTTP with OAuth.
				</p>
			</details>
		</section>
	);
}

function Access() {
	return (
		<section>
			<StepHeading>Authorize access</StepHeading>
			<p>
				When the authorization page opens, enter your <strong>workspace URL</strong> (the address in your SigNoz browser tab) and
				a <strong>service account API key</strong>. Keep the key out of chat.
			</p>
			<p>
				<a href={keyGuide} {...newTab}>
					Create a key
				</a>{" "}
				in <strong>Settings → Service Accounts</strong>. For read-only access, use the <code>signoz-viewer</code> role.
			</p>
		</section>
	);
}

function Verify() {
	return (
		<section>
			<StepHeading>Check the connection</StepHeading>
			<p>Send this prompt in your client.</p>
			<CopyBlock label="Copy test prompt">Use SigNoz to list the services that reported traces in the last hour.</CopyBlock>
			<details>
				<summary>Trouble connecting?</summary>
				<p>
					For a 401 error, check your region and reconnect. If the list is empty, check whether your workspace received traces in
					the last hour.
				</p>
				<p>If you can’t create a key or add a custom plugin, ask your workspace admin.</p>
			</details>
		</section>
	);
}

export function Setup() {
	return (
		<main className="setup">
			<h1>Connect to SigNoz Cloud</h1>
			<p>Query logs, metrics and traces from your AI client with the hosted MCP server.</p>
			<Steps.List
				aria-label="Connection steps"
				items={[{ children: <Region /> }, { children: <Clients /> }, { children: <Access /> }, { children: <Verify /> }]}
			/>
		</main>
	);
}
