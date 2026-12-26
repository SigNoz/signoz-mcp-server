import { KeyRound, Link2, TriangleAlert } from "@signozhq/icons";
import { Button } from "@signozhq/ui/button";
import { Callout } from "@signozhq/ui/callout";
import { Card } from "@signozhq/ui/card";
import { Field } from "@signozhq/ui/field";
import { Input } from "@signozhq/ui/input";
import { keyGuide, newTab } from "./links";

function WorkspaceURL({ id }: { id: string }) {
	return (
		<div className="credential">
			<Field label="Workspace URL" htmlFor={id} description="Copy the address from your SigNoz workspace tab.">
				<Input
					id={id}
					name="signoz_url"
					type="text"
					inputMode="url"
					autoComplete="url"
					autoCapitalize="none"
					spellCheck={false}
					testId="workspace-url"
					prefix={<Link2 aria-hidden="true" />}
					size="lg"
					placeholder="your-workspace.signoz.cloud"
					defaultValue="{{.SignozURL}}"
					required
				/>
			</Field>
		</div>
	);
}

// Both forms must preserve the original OAuth request across retries.
function Request() {
	return (
		<>
			<input type="hidden" name="client_id" value="{{.ClientID}}" />
			<input type="hidden" name="redirect_uri" value="{{.RedirectURI}}" />
			<input type="hidden" name="state" value="{{.State}}" />
			<input type="hidden" name="code_challenge" value="{{.CodeChallenge}}" />
			<input type="hidden" name="code_challenge_method" value="{{.CodeChallengeMethod}}" />
			<input type="hidden" name="scope" value="{{.Scope}}" />
			<input type="hidden" name="csrf_token" value="{{.CSRFToken}}" />
		</>
	);
}

function KeyForm({ urlID }: { urlID: string }) {
	return (
		<form method="post" action="{{.AuthorizePath}}">
			<WorkspaceURL id={urlID} />
			<div className="credential">
				<Field
					label="Service account API key"
					htmlFor="api_key"
					description={
						<>
							Open <strong>Settings → Service Accounts</strong> in SigNoz. Select an account, then{" "}
							<strong>Keys → Add Key</strong>.{" "}
							<a href={keyGuide} {...newTab}>
								How to create a key
							</a>
						</>
					}
				>
					<Input
						name="api_key"
						testId="api-key"
						type="password"
						autoComplete="off"
						prefix={<KeyRound aria-hidden="true" />}
						size="lg"
						placeholder="Paste your API key"
						required
					/>
				</Field>
			</div>
			<Request />
			<div className="action">
				<Button testId="authorize" type="submit" size="md" variant="solid" color="primary" width="100%">
					Authorize access
				</Button>
			</div>
		</form>
	);
}

// Separate forms let Enter submit the chosen authorization method.
export function Authorize() {
	return (
		<main className="authorize">
			<h1>Authorize workspace access</h1>
			<p>Continue only if you started this connection and trust the client.</p>
			<Card padding={0}>
				<dl>
					<dt>Requesting client</dt>
					<dd>
						<bdi>{"{{.ClientName}}"}</bdi>
					</dd>
					<dt>Returns to</dt>
					<dd>
						<bdi dir="ltr">{"{{.ReturnTo}}"}</bdi>
					</dd>
				</dl>
				{"{{if .ErrorMessage}}"}
				<div className="error">
					<Callout color="danger" icon={<TriangleAlert />} size="sm">
						{"{{.ErrorMessage}}"}
					</Callout>
				</div>
				{"{{end}}{{if .SignInEnabled}}"}
				<form method="post" action="{{.AuthorizePath}}">
					<WorkspaceURL id="signoz_url" />
					<input type="hidden" name="method" value="signoz" />
					<Request />
					<div className="action">
						<Button testId="sign-in" type="submit" size="md" variant="solid" color="primary" width="100%">
							Continue with SigNoz
						</Button>
					</div>
					<p>You'll sign in to SigNoz and approve access. The client can then do anything your SigNoz role allows.</p>
				</form>
				<details open data-open="{{.APIKeyChosen}}">
					<summary>Use a service account API key instead</summary>
					<KeyForm urlID="key_signoz_url" />
				</details>
				{"{{else}}"}
				<KeyForm urlID="signoz_url" />
				{"{{end}}"}
			</Card>
			<p className="help">
				To cancel, close this tab.{" "}
				<a href="https://signoz.io/support/" {...newTab}>
					Get help
				</a>
			</p>
		</main>
	);
}
