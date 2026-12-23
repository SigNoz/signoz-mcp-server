import { KeyRound, Link2, LockKeyhole, TriangleAlert } from "@signozhq/icons";
import { Button } from "@signozhq/ui/button";
import { Callout } from "@signozhq/ui/callout";
import { Card } from "@signozhq/ui/card";
import { Field } from "@signozhq/ui/field";
import { Input } from "@signozhq/ui/input";
import { keyGuide, newTab } from "./links";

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
				<form method="post" action="{{.AuthorizePath}}">
					{"{{if .ErrorMessage}}"}
					<Callout color="danger" icon={<TriangleAlert />} size="sm">
						{"{{.ErrorMessage}}"}
					</Callout>
					{"{{end}}"}
					<div className="credential">
						<Field label="Workspace URL" htmlFor="signoz_url" description="Copy the address from your SigNoz workspace tab.">
							<Input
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
					<input type="hidden" name="client_id" value="{{.ClientID}}" />
					<input type="hidden" name="redirect_uri" value="{{.RedirectURI}}" />
					<input type="hidden" name="state" value="{{.State}}" />
					<input type="hidden" name="code_challenge" value="{{.CodeChallenge}}" />
					<input type="hidden" name="code_challenge_method" value="{{.CodeChallengeMethod}}" />
					<input type="hidden" name="scope" value="{{.Scope}}" />
					<input type="hidden" name="csrf_token" value="{{.CSRFToken}}" />
					<div className="permissions">
						<LockKeyhole aria-hidden="true" size={16} />
						<p>
							This client gets the permissions of your service account. Use <code>signoz-viewer</code> for read-only access.
						</p>
					</div>
					<div className="action">
						<Button testId="authorize" type="submit" size="md" variant="solid" color="primary" width="100%">
							Authorize access
						</Button>
					</div>
				</form>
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
