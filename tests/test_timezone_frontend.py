import shutil
import subprocess
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]


class TimezoneFrontendTests(unittest.TestCase):
    @unittest.skipUnless(shutil.which("node"), "Node.js is required")
    def test_timezone_conversions_and_live_updates(self):
        result = subprocess.run(
            ["node", "tests/frontend/timezone_harness.mjs"],
            cwd=ROOT, text=True, capture_output=True, timeout=30,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_shared_script_loaded_before_page_scripts(self):
        for page, script in (("index", "share-manager"), ("share", "share"), ("history", "history"), ("admin", "admin")):
            html = (ROOT / "static" / f"{page}.html").read_text()
            self.assertIn("data-timezone-toggle", html)
            self.assertIn('/static/timezone.css', html)
            self.assertLess(html.index('/static/timezone.js'), html.index(f'/static/{script}.js'))
