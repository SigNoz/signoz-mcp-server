"""Refresh the SigNoz backend pin for pre-release and read it during e2e setup."""

import json
import os
import re
import subprocess
import sys
from pathlib import Path
from urllib.error import URLError
from urllib.request import Request, urlopen

CASTING = Path(__file__).with_name("casting.yaml")
LATEST = "https://api.github.com/repos/SigNoz/signoz/releases/latest"
REPOSITORIES = "https://hub.docker.com/v2/namespaces/signoz/repositories"
COLLECTOR = "github.com/SigNoz/signoz-otel-collector"
INTEGRATION = "https://raw.githubusercontent.com/SigNoz/signoz/{tag}/.github/workflows/integrationci.yaml"
VERSION = r"v[0-9]+\.[0-9]+\.[0-9]+"
COLLECTOR_VERSION = VERSION + r"(?:-rc\.[0-9]+)?"
DIGEST = r"sha256:[0-9a-f]{64}"
# Preserve comments, formatting and the independently versioned collector,
# and fail if the casting layout changes.
PIN = re.compile(rf"^      image: signoz/signoz@{DIGEST}\n      version: (?P<tag>{VERSION})$", re.MULTILINE)


def pinned_version(casting: str) -> str:
    matches = list(PIN.finditer(casting))
    if len(matches) != 1:
        raise ValueError("expected one signoz/signoz image digest and version pair in tests/casting.yaml")
    return matches[0]["tag"]


def fetch(url: str) -> str:
    request = Request(url)
    if url == LATEST and (token := os.getenv("GITHUB_TOKEN")):
        request.add_unredirected_header("Authorization", f"Bearer {token}")
    try:
        with urlopen(request, timeout=30) as response:
            return response.read().decode()
    except (URLError, TimeoutError, ValueError) as exc:
        raise ValueError(f"could not fetch {url}: {exc}") from exc


def image_digest(name: str, tag: str) -> str:
    image = json.loads(fetch(f"{REPOSITORIES}/{name}/tags/{tag}"))
    digest = image.get("digest") or ""
    platforms = {item["architecture"] for item in image.get("images") or [] if item["os"] == "linux"}
    if image["name"] != tag or not re.fullmatch(DIGEST, digest) or not {"amd64", "arm64"} <= platforms:
        raise ValueError(f"signoz/{name}:{tag} needs a multi-platform digest for Linux amd64 and arm64")
    return digest


def check_collector(tag: str, casting: str, module: str) -> None:
    # SigNoz runs migrations with its integration matrix image, which can differ from its Go dependency.
    workflow = fetch(INTEGRATION.format(tag=tag))
    matrix = re.findall(r"^ +signoz-otel-collector-version: *\n((?: *(?:[-#].*)?\n)+)", workflow, re.MULTILINE)
    pin = re.fullmatch(rf"\s*- ({COLLECTOR_VERSION})\s*", matrix[0]) if len(matrix) == 1 else None
    if not pin:
        raise ValueError(f"expected one signoz-otel-collector-version in SigNoz {tag} integrationci.yaml")
    version = pin[1]
    digest = image_digest("signoz-otel-collector", version)
    pins = re.findall(
        rf"^      image: signoz/signoz-otel-collector@({DIGEST})\n      version: ({COLLECTOR_VERSION})$",
        casting,
        re.MULTILINE,
    )
    if module != f"{COLLECTOR} {version}" or pins != [(digest, version)]:
        raise ValueError(
            f"SigNoz {tag} tests migrations with signoz/signoz-otel-collector:{version} ({digest}). "
            f"Found {module} and casting pins {pins}. Review go.mod, tests/casting.yaml and the ClickHouse "
            "schema resources together before retrying. See RELEASE.md#signoz-test-target."
        )


def update(path: Path, module: str) -> tuple[str, str]:
    casting = path.read_text()
    current = pinned_version(casting)
    release = json.loads(fetch(LATEST))
    tag = release.get("tag_name") or ""
    if release["draft"] or release["prerelease"] or not re.fullmatch(VERSION, tag):
        raise ValueError(f"expected a stable SigNoz release, got {tag!r}")
    if tuple(map(int, tag[1:].split("."))) < tuple(map(int, current[1:].split("."))):
        raise ValueError(f"refusing to downgrade SigNoz from {current} to {tag}")

    check_collector(tag, casting, module)
    digest = image_digest("signoz", tag)
    updated = PIN.sub(f"      image: signoz/signoz@{digest}\n      version: {tag}", casting)
    if updated != casting:
        path.write_text(updated)
    return tag, digest


if __name__ == "__main__":
    try:
        selected = subprocess.check_output(["go", "list", "-m", COLLECTOR], cwd=CASTING.parent.parent, text=True)
        version, digest = update(CASTING, selected.strip())
    except (KeyError, ValueError, OSError, subprocess.CalledProcessError) as error:
        sys.exit(f"Could not refresh the e2e backend: {error}")
    print(f"SigNoz e2e target: {version} (signoz/signoz@{digest})")
    if output := os.getenv("GITHUB_OUTPUT"):
        with open(output, "a") as file:
            print(f"version={version}\ndigest={digest}", file=file)
