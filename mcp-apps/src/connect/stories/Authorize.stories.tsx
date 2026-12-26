import type { Meta, StoryObj } from "@storybook/react-vite";
import { ServerPage } from "./ServerPage";

type Args = { client: "terminal" | "web" | "desktop"; signIn: boolean; wrongURL: boolean };

/** The /oauth/authorize preview uses synthetic requests and blocks submission. */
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

export const Default: Story = {};

export const APIKeyOnly: Story = { args: { signIn: false } };

export const WrongWorkspaceURL: Story = { args: { wrongURL: true } };
