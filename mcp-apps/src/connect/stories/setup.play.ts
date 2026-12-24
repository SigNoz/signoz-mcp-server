import type { StoryContext } from "@storybook/react-vite";
import { expect, fireEvent, waitFor, within } from "storybook/test";
import { clientNames } from "../clients";

export type SetupArgs = { region: string; client: keyof typeof clientNames };

export async function chooseClient({ mount, canvasElement, args }: StoryContext<SetupArgs>) {
	// Remount on a control change so the interaction uses the new region's page.
	await mount();
	const body = await waitFor(() => {
		const body = canvasElement.querySelector("iframe")?.contentDocument?.body;
		if (!body?.querySelector("main")) throw new Error("Waiting for the setup guide");
		return body;
	});
	const page = within(body);
	const name = clientNames[args.client];
	// userEvent patches focus on the iframe, which React tries to restore
	// after a change of region has removed that document.
	fireEvent.click(page.getByRole("radio", { name }));
	await expect(body.querySelector(`#${args.client}-instructions`)).toBeVisible();
	await expect(page.getByText(`https://mcp.${args.region.toLowerCase()}.signoz.cloud/mcp`, { exact: true })).toBeVisible();
}
