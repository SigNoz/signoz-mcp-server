import { ArrowUpRight, BookOpen } from "@signozhq/icons";
import { Typography } from "@signozhq/ui/typography";
import type { ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { Authorize } from "./Authorize";
import { Logo } from "./Logo";
import { Setup } from "./Setup";
import { newTab } from "./links";

function Page({ title, children }: { title: string; children: ReactNode }) {
	return (
		<html lang="en">
			<head>
				<meta charSet="utf-8" />
				<meta name="viewport" content="width=device-width, initial-scale=1" />
				<title>{title + " | SigNoz MCP Server"}</title>
				<style>{"{{template `styles.css`}}"}</style>
			</head>
			<body>
				<header>
					<div className="bar">
						<div className="brand">
							<a href="https://signoz.io/" {...newTab}>
								<Logo />
								SigNoz
							</a>
							<span>MCP Server</span>
						</div>
						<Typography.Link
							variant="label"
							size="base"
							weight="medium"
							display="inline-flex"
							gap={2}
							textOverflow="visible"
							href="{{guide}}"
							{...newTab}
						>
							<BookOpen size={16} aria-hidden="true" /> Docs <ArrowUpRight size={14} aria-hidden="true" />
						</Typography.Link>
					</div>
				</header>
				{children}
				<template>{"{{template `licenses.txt`}}"}</template>
			</body>
		</html>
	);
}

export const setup = renderToStaticMarkup(
	<Page title="Connect to SigNoz Cloud">
		<Setup />
		<script>{"{{.CopyScript}}"}</script>
	</Page>,
);

export const authorize = renderToStaticMarkup(
	<Page title="Authorize access">
		<Authorize />
	</Page>,
	// React cannot render an attribute that Go decides on.
).replace('open="" data-open="{{.APIKeyChosen}}"', "{{if .APIKeyChosen}}open{{end}}");
