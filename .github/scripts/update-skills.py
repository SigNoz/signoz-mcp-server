"""Stage a reviewed subset of SigNoz/agent-skills for the MCP binary."""

import hashlib
import os
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
ASSETS = ROOT / "internal/skills/assets"
PIN = ROOT / ".versions/agent-skills"
REPO = "https://github.com/SigNoz/agent-skills"
# Review changes before running upstream code in the release job.
PACKAGER_SHA256 = "d02f81cb79665ad28aac57044d93beece2a4eb4b45dc908d0a84364405d8ad0b"

# Setup runs before connection. The two Datadog migrations use local scripts.
PORTABLE = (
    "signoz-creating-alerts",
    "signoz-creating-dashboards",
    "signoz-explaining-alerts",
    "signoz-explaining-dashboards",
    "signoz-generating-queries",
    "signoz-investigating-alerts",
    "signoz-managing-views",
    "signoz-modifying-dashboards",
    "signoz-reducing-telemetry-cost",
    "signoz-searching-docs",
    "signoz-setting-up-observability",
    "signoz-translating-datadog-queries",
    "signoz-writing-clickhouse-queries",
)


def stage(tmp: Path, ref: str) -> str:
    if ref != "main" and not re.fullmatch("[0-9a-f]{40}", ref):
        sys.exit("AGENT_SKILLS_REF must be main or a full lowercase commit SHA")
    src = tmp / "source"
    subprocess.run(["git", "init", "-q", src], check=True)

    def git(*args: str) -> str:
        return subprocess.check_output(["git", "-C", src, *args], text=True).strip()

    source = "refs/heads/main" if ref == "main" else ref
    git("fetch", "--quiet", "--no-tags", "--depth=1", REPO, source)
    sha = git("rev-parse", "FETCH_HEAD^{commit}")
    paths = ["LICENSE", "scripts/package_agent_plugin.py", "plugins/signoz"]
    for line in git("ls-tree", "-r", sha, "--", *paths).splitlines():
        if not line.startswith(("100644 ", "100755 ")):
            sys.exit(f"Unexpected link or submodule in agent-skills: {line}")
    git("-c", "core.autocrlf=false", "checkout", sha, "--", *paths)
    packager = src / "scripts/package_agent_plugin.py"
    if hashlib.sha256(packager.read_bytes()).hexdigest() != PACKAGER_SHA256:
        sys.exit(
            f"Review {REPO}/blob/{sha}/scripts/package_agent_plugin.py before updating its digest"
        )

    package = tmp / "plugin"
    subprocess.run(
        [sys.executable, "-I", "-S", packager, package],
        check=True,
        stdout=subprocess.DEVNULL,
    )
    assets = tmp / "assets"
    assets.mkdir()
    shutil.copyfile(package / "LICENSE", assets / "LICENSE")
    for name in PORTABLE:
        skill = package / "skills" / name
        entry = skill / "SKILL.md"
        if not entry.is_file():
            sys.exit(f"Missing {name}/SKILL.md at {sha}")
        for path in re.findall(
            r"(?:references|heuristics)/[\w./-]+\.md\b",
            entry.read_text(encoding="utf-8"),
        ):
            if ".." in Path(path).parts or not (skill / path).is_file():
                sys.exit(f"Missing or invalid supporting file {name}/{path} at {sha}")
        for file in skill.rglob("*"):
            if file.is_file() and (file.suffix != ".md" or file.stat().st_mode & 0o111):
                sys.exit(
                    f"Review non-Markdown or executable skill file: {file.relative_to(package)}"
                )
        shutil.copytree(skill, assets / name)
    return sha


def main() -> None:
    with tempfile.TemporaryDirectory(prefix=".skills-", dir=ASSETS.parent) as directory:
        tmp = Path(directory)
        sha = stage(tmp, os.environ.get("AGENT_SKILLS_REF", "main"))
        if ASSETS.exists():
            ASSETS.rename(tmp / "previous")
        (tmp / "assets").rename(ASSETS)
        PIN.write_text(sha + "\n", encoding="ascii")
        print(f"Review skills from {REPO}/commit/{sha}")


if __name__ == "__main__":
    main()
