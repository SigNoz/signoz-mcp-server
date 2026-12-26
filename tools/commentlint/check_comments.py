from __future__ import annotations

import re
import subprocess
from pathlib import Path

from ast_grep_py import SgNode, SgRoot

LANGUAGES = {
    ".go": "go",
    ".ts": "typescript",
    ".tsx": "tsx",
    ".js": "javascript",
    ".mjs": "javascript",
    ".css": "css",
    ".py": "python",
    ".sh": "bash",
    ".yaml": "yaml",
    ".yml": "yaml",
}
MAX_LINES = 3
GENERATED = (
    "internal/apiclient",
    "internal/connectui/assets",
    "internal/mcpapps/assets",
    "internal/skills/assets",
    "internal/docs/assets",
)
DIRECTIVE = re.compile(
    r"//(?:go:|line .+:\d+$|nolint\b|lint:| \+build )|"
    r"/[/*]\s*(?:@ts-|eslint-|prettier-ignore)|"
    r"#!|#\s*(?:(?i:noqa)\b|type:\s*ignore\b|fmt:\s*(?:on|off|skip)\b|"
    r"ruff:|shellcheck |yaml-language-server:|actionlint-)"
)
HEADER = re.compile(r"^(?:@license\b|copyright\b|SPDX-|(?:Unordered )?Output:)", re.IGNORECASE)
DIVIDER = re.compile(r"^([-=_*~#/])\1{2,}|([-=_*~#])\2{3,}$")
STEP = re.compile(
    r"(?:arrange|act|assert|given|when|then|setup|teardown)\s*[:.]?|step \d+(?:[:.)](?:\s.*)?)?", re.IGNORECASE
)
REDUNDANT_TAG = re.compile(r"^@(?:param(?:\s+\w+)?|returns?)$|^@(?:param|returns?|type|typedef)\s+\{")
FILLER = {"a", "an", "the", "of", "for", "to", "and", "is", "are", "this", "its", "new"}
VERBS = {"get", "set", "return", "build", "create", "represent", "contain"}


def words(text: str) -> set[str]:
    text = re.sub(r"(?<=[a-z0-9])(?=[A-Z])|(?<=[A-Z])(?=[A-Z][a-z])", " ", text)
    return set(re.findall(r"[^\W_]+", text.lower()))


def following_name(comment: SgNode) -> str | None:
    node = comment.next()
    if not node or node.range().start.line != comment.range().end.line + 1:
        return None
    if node.kind() in {"block", "statement_list"} and node.named_children():
        node = node.named_children()[0]
    if node.kind() == "export_statement":
        node = node.field("declaration")
    elif node.kind() == "decorated_definition":
        node = node.field("definition")
    if not node:
        return None
    if node.kind() in {
        "lexical_declaration",
        "variable_declaration",
        "type_declaration",
        "var_declaration",
        "const_declaration",
        "expression_statement",
    }:
        children = node.named_children()
        if len(children) != 1:
            return None
        node = children[0]
    name = node.field("name")
    if node.kind() in {"assignment", "short_var_declaration"}:
        name = node.field("left")
    if node.kind() in {"call", "call_expression"}:
        name = node.field("function")
        if name:
            name = name.field("field") or name.field("property") or name.field("attribute") or name
    return name.text() if name and name.text().isidentifier() else None


def blocks(root: SgNode, source: str):
    lines = source.split("\n")
    group = []
    for node in root.find_all(kind="comment"):
        start = node.range().start
        standalone = not lines[start.line][: start.column].strip()
        block = node.text().startswith("/*")
        if group:
            previous = group[-1].range().start
            if block or not standalone or start.line != previous.line + 1 or start.column != previous.column:
                yield group, True
                group = []
        if standalone and not block:
            group.append(node)
        else:
            yield [node], standalone
    if group:
        yield group, True


def problem(lines: list[str], name: str | None, path: Path) -> str | None:
    if HEADER.match(lines[0]):
        return None
    if any(DIVIDER.search(line) for line in lines):
        return "Remove the section divider."
    if len(lines) > MAX_LINES:
        return f"Keep only the non-obvious reason in at most {MAX_LINES} lines."
    if any(STEP.fullmatch(line.removeprefix("!").strip()) for line in lines):
        return "Remove the step label."
    if path.suffix in {".ts", ".tsx"} and any(REDUNDANT_TAG.match(line) for line in lines):
        return "Remove the empty JSDoc tag or the type already expressed in TypeScript."
    if name:
        content, identifiers = words(" ".join(lines)), words(name)
        extra = content - identifiers - FILLER
        allowed = identifiers | VERBS
        if content & identifiers and all(
            w.removesuffix("s") in allowed or w.removesuffix("es") in allowed for w in extra
        ):
            return f"Remove the comment that repeats {name}."
    return None


def lint(path: Path, source: str):
    if "vendor" in path.parts or any(path.is_relative_to(folder) for folder in GENERATED):
        return
    root = SgRoot(source, LANGUAGES[path.suffix]).root()
    for group, standalone in blocks(root, source):
        lines = []
        for node in group:
            raw = node.text()
            if raw.startswith("/*!") or DIRECTIVE.match(raw):
                continue
            if not lines:
                first = node.range().start
            if raw.startswith("/*"):
                lines = [re.sub(r"^\s*\* ?", "", line).strip() for line in raw[2:-2].splitlines()]
                lines = [line for line in lines if line]
            elif text := raw.removeprefix("//" if raw.startswith("//") else "#").strip():
                lines.append(text)
        if not lines:
            continue
        if message := problem(lines, following_name(group[-1]) if standalone else None, path):
            yield f"{path}:{first.line + 1}: {message}"


def main() -> int:
    paths = subprocess.check_output(["git", "ls-files", "-z"], text=True).split("\0")
    failures = 0
    for path in map(Path, paths):
        if path.suffix not in LANGUAGES or path.is_symlink() or not path.is_file():
            continue
        for diagnostic in lint(path, path.read_text(encoding="utf-8")):
            print(diagnostic)
            failures += 1
    return int(failures > 0)


if __name__ == "__main__":
    raise SystemExit(main())
