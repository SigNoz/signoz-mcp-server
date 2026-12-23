import type { Meta, StoryObj } from "@storybook/react-vite";
import { useArgs } from "storybook/preview-api";
import { remotes } from "../../../../server.json";
import { ServerPage } from "./ServerPage";
import { clientNames } from "../clients";
import { chooseClient, type SetupArgs } from "./setup.play";

const regions = remotes.map(({ url }) => new URL(url).hostname.split(".")[1].toUpperCase());

/**
 * The public guide uses the selected region for the endpoint, commands and install links.
 *
 * Route: `/mcp`.
 */
const meta = {
	title: "Pages/Setup/MCP Server",
	tags: ["play"],
	parameters: { layout: "fullscreen" },
	args: { region: "US2", client: "chatgpt" },
	argTypes: {
		region: { control: "select", options: regions },
		client: { control: { type: "select", labels: clientNames }, options: Object.keys(clientNames) },
	},
	play: chooseClient,
	render: function Setup({ region }) {
		const [, updateArgs] = useArgs<SetupArgs>();
		return <ServerPage key={region} name={region} title="MCP setup" onRegionChange={(region) => updateArgs({ region })} />;
	},
} satisfies Meta<SetupArgs>;

export default meta;
type Story = StoryObj<SetupArgs>;

/** The steps a browser sees on the regional endpoint. */
export const Default: Story = {};

/** Switching clients updates the command without leaving the selected region. */
export const ClaudeCode: Story = { args: { client: "claude" } };
