import type { StorybookConfig } from "@storybook/react-vite";

export default {
	framework: "@storybook/react-vite",
	typescript: { reactDocgen: false },
	stories: ["../src/connect/stories/*.stories.tsx"],
	staticDirs: [{ from: "./generated", to: "/pages" }],
} satisfies StorybookConfig;
