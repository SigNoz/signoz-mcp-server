"""Refresh the SigNoz backend pin for pre-release and read it during e2e setup."""

import json
import os
import re
import sys
from pathlib import Path
from urllib.error import URLError
from urllib.request import Request, urlopen

CASTING = Path(__file__).with_name("casting.yaml")
LATEST = "https://api.github.com/repos/SigNoz/signoz/releases/latest"
TAGS = "https://hub.docker.com/v2/namespaces/signoz/repositories/signoz/tags"
VERSION = r"v[0-9]+\.[0-9]+\.[0-9]+"
DIGEST = r"sha256:[0-9a-f]{64}"
# Match the backend pair as one unit. Preserve comments, formatting and the
# independently versioned collector, and fail if the casting layout changes.
PIN = re.compile(rf"^      image: signoz/signoz@{DIGEST}\n      version: (?P<tag>{VERSION})$", re.MULTILINE)


def pinned_version(casting: str) -> str:
    matches = list(PIN.finditer(casting))
    if len(matches) != 1:
        raise ValueError("expected one signoz/signoz image digest and version pair in tests/casting.yaml")
    return matches[0]["tag"]


def read_json(url: str) -> dict:
    request = Request(url)
    if url == LATEST and (token := os.getenv("GITHUB_TOKEN")):
        request.add_unredirected_header("Authorization", f"Bearer {token}")
    try:
        with urlopen(request, timeout=30) as response:
            return json.load(response)
    except (URLError, TimeoutError, ValueError) as exc:
        raise ValueError(f"could not fetch {url}: {exc}") from exc


def update(path: Path) -> tuple[str, str]:
    casting = path.read_text()
    current = pinned_version(casting)
    release = read_json(LATEST)
    tag = release.get("tag_name") or ""
    if release["draft"] or release["prerelease"] or not re.fullmatch(VERSION, tag):
        raise ValueError(f"expected a stable SigNoz release, got {tag!r}")
    if tuple(map(int, tag[1:].split("."))) < tuple(map(int, current[1:].split("."))):
        raise ValueError(f"refusing to downgrade SigNoz from {current} to {tag}")

    image = read_json(f"{TAGS}/{tag}")
    digest = image.get("digest") or ""
    platforms = {item["architecture"] for item in image.get("images") or [] if item["os"] == "linux"}
    if image["name"] != tag or not re.fullmatch(DIGEST, digest) or not {"amd64", "arm64"} <= platforms:
        raise ValueError(f"signoz/signoz:{tag} needs a multi-platform digest for Linux amd64 and arm64")

    updated = PIN.sub(f"      image: signoz/signoz@{digest}\n      version: {tag}", casting)
    if updated != casting:
        path.write_text(updated)
    return tag, digest


if __name__ == "__main__":
    try:
        version, digest = update(CASTING)
    except (KeyError, ValueError, OSError) as error:
        sys.exit(f"Could not refresh the e2e backend: {error}")
    print(f"SigNoz e2e target: {version} (signoz/signoz@{digest})")
    if output := os.getenv("GITHUB_OUTPUT"):
        with open(output, "a") as file:
            print(f"version={version}\ndigest={digest}", file=file)
