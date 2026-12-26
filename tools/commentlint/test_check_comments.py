import unittest
from pathlib import Path

from check_comments import lint


class CommentLintTest(unittest.TestCase):
    def test_reports_the_comment_after_a_directive(self):
        source = "#!/usr/bin/env bash\n# Step 1: Start the server\nstart"
        self.assertIn("test.sh:2: Remove the step label.", lint(Path("test.sh"), source))

    def test_rejects_restatements(self):
        for path, source, name in [
            ("client.go", "package api\n// ParseURL parses a URL.\nfunc ParseURL() {}", "ParseURL"),
            ("logs.go", "package api\n// FetchLog fetches a log.\nfunc FetchLog() {}", "FetchLog"),
            ("query.go", "package api\n// Build query specs\nvar querySpecs []string", "querySpecs"),
            ("app.go", "package api\nfunc init() {\n// Register alerts\nh.registerAlerts()\n}", "registerAlerts"),
            ("cache.ts", "/** Returns the cache key. */\nexport const cacheKey = 'id';", "cacheKey"),
            ("auth.py", "# Get user\n@cached\ndef get_user(): pass", "get_user"),
        ]:
            with self.subTest(path=path):
                self.assertIn(f"repeats {name}", "\n".join(lint(Path(path), source)))

    def test_rejects_boilerplate_and_long_explanations(self):
        for path, source, reason in [
            ("test.py", "# Arrange\nsetup()", "step label"),
            ("test.go", "// ! Arrange", "step label"),
            ("app.go", "//### Helpers", "section divider"),
            ("view.tsx", "const view = <p>{/* === Buttons === */}</p>", "section divider"),
            ("util.ts", "/** @param {number} limit */\nfunction fetchRows(limit: number) {}", "JSDoc"),
            ("ci.yaml", "# one\n# two\n# three\n# four\nx: 1", "at most 3 lines"),
            ("chart.ts", "// Line width scales with DPR.\n// two\n// three\n// four", "at most 3 lines"),
            ("page.css", "/*\n * one\n * two\n * three\n * four\n */", "at most 3 lines"),
        ]:
            with self.subTest(path=path):
                self.assertIn(reason, "\n".join(lint(Path(path), source)))

    def test_keeps_constraints_directives_and_literal_text(self):
        for path, source in [
            ("client.go", "package api\n// ParseURL must reject hosts that bypass the allowlist.\nfunc ParseURL() {}"),
            ("main.go", "package api\n//go:embed assets/*\n// One\n// two\n// three\nvar pages embed.FS"),
            ("mask.go", "package api\n// Mask tokens as ***"),
            ("output.go", "package api\n// Output:\n// ---\n// second\n// third\n// fourth"),
            ("key.go", "package api\nvar a = 1 // cache key\nvar cacheKey string"),
            ("units.ts", "const units = [\n1, // ns\n2, // μs\n3, // ms\n4, // s\n]"),
            ("text.mjs", "const literal = `\n// Arrange\n// =====\n`;"),
            ("prompt.py", "prompt = '''\n# Step 1: Setup\n# ===\n'''"),
            ("ci.yml", "run: |\n  # Arrange\n  echo test"),
            ("bundle.js", "/* @license MIT\n * one\n * two\n * three\n */"),
            ("util.js", "/** @param {number} limit */\nfunction fetchRows(limit) {}"),
            ("internal/apiclient/client.go", "package api\n// Setup"),
            ("internal/mcpapps/assets/chart.js", "// Setup"),
        ]:
            with self.subTest(path=path):
                self.assertEqual([], list(lint(Path(path), source)))
