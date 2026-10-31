"""Run the shared chapter controller against a small DOM and API fixture."""
import shutil
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent


class ChapterFrontendTests(unittest.TestCase):
    def test_chapter_controller_runtime(self):
        node = shutil.which("node")
        if not node:
            self.skipTest("node is not installed")
        result = subprocess.run(
            [node, str(ROOT / "tests/frontend/chapters_harness.mjs")],
            cwd=ROOT, capture_output=True, text=True, encoding="utf-8", timeout=60,
        )
        self.assertEqual(result.returncode, 0, f"{result.stdout}\n{result.stderr}")
        self.assertIn("CHAPTERS_FRONTEND_HARNESS_OK", result.stdout)

    def test_both_pages_load_chapters_before_their_entrypoint(self):
        for page, script in (("index.html", "app.js"), ("share.html", "share.js")):
            with self.subTest(page=page):
                html = (ROOT / "static" / page).read_text(encoding="utf-8")
                self.assertLess(html.index('src="/static/chapters.js"'), html.index(f'src="/static/{script}"'))
                self.assertLess(html.index('src="/static/player-controls.js"'), html.index(f'src="/static/{script}"'))
                self.assertIn('href="/static/player-controls.css"', html)
        html = (ROOT / "static/index.html").read_text(encoding="utf-8")
        self.assertIn('id="shareChaptersEnabled" type="checkbox">', html)
