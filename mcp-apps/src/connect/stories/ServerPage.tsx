import type { SyntheticEvent } from "react";
import "./stories.css";

type Props = {
	name: string;
	title: string;
	onRegionChange?: (region: string) => void;
};

// Each Go response has its own document, fonts and color scheme. Keep region
// navigation local to Storybook and prevent the sample form from posting.
export function ServerPage({ name, title, onRegionChange }: Props) {
	function linkRegions(event: SyntheticEvent<HTMLIFrameElement>) {
		const page = event.currentTarget.contentDocument;
		if (!page || !onRegionChange) return;
		for (const link of page.querySelectorAll("nav a")) {
			link.addEventListener("click", (click) => {
				click.preventDefault();
				onRegionChange(link.textContent);
			});
		}
	}
	return (
		<iframe
			className="server-page"
			title={title}
			src={`./pages/${name}.html`}
			sandbox={onRegionChange ? undefined : "allow-same-origin"}
			onLoad={linkRegions}
		/>
	);
}
