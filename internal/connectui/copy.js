if (navigator.clipboard?.writeText) {
	for (const snippet of document.querySelectorAll(".snippet")) {
		const code = snippet.querySelector("code");
		const button = snippet.querySelector("button");
		const status = snippet.querySelector("[role=status]");
		const label = button.querySelector(".copy-label");
		snippet.querySelector(".copy").hidden = false;
		let reset;
		button.addEventListener("click", async () => {
			try {
				await navigator.clipboard.writeText(code.textContent);
				label.textContent = "Copied";
				status.textContent = "Copied to clipboard";
			} catch {
				window.getSelection().selectAllChildren(code);
				label.textContent = "Selected";
				status.textContent = "Text selected. Use your device’s copy command.";
			}
			clearTimeout(reset);
			reset = setTimeout(() => {
				label.textContent = "Copy";
				status.textContent = "";
			}, 2500);
		});
	}
}
