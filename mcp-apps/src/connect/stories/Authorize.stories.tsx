import type { Meta, StoryObj } from "@storybook/react-vite";
import { ServerPage } from "./ServerPage";

type Args = { client: "terminal" | "web" | "desktop"; signIn: boolean; wrongURL: boolean };

/**
 * The consent form identifies the requesting client and where it will return.
 * These sample requests use synthetic data. The preview blocks submission.
 *
 * Route: `/oauth/authorize`.
 */
const meta = {
	title: "Pages/Auth/Authorize MCP",
	parameters: { layout: "fullscreen" },
	args: { client: "terminal", signIn: true, wrongURL: false },
	argTypes: {
		client: { control: "radio", options: ["terminal", "web", "desktop"] },
		signIn: { name: "SigNoz sign-in configured", control: "boolean" },
		wrongURL: { name: "MCP URL entered as workspace", control: "boolean" },
	},
	render: ({ client, signIn, wrongURL }) => (
		<ServerPage name={client + (signIn ? "-signin" : "") + (wrongURL ? "-error" : "")} title="Authorize access" />
	),
} satisfies Meta<Args>;

export default meta;
type Story = StoryObj<typeof meta>;

/** A terminal client returns to a loopback address. */
export const Default: Story = {};

/** Without an OAuth client at SigNoz, only a service account key can authorize. */
export const APIKeyOnly: Story = { args: { signIn: false } };

/** The workspace address stays editable while the key is cleared. */
export const WrongWorkspaceURL: Story = { args: { wrongURL: true } };
