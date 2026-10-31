"""Playback-only activity telemetry shared by private and public players."""
import shutil
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


class WatchActivityFrontendTests(unittest.TestCase):
    def test_both_players_load_shared_tracker_before_their_page_script(self):
        for page, script in (("index.html", "app.js"), ("share.html", "share.js")):
            with self.subTest(page=page):
                html = (ROOT / "static" / page).read_text(encoding="utf-8")
                self.assertLess(html.index('src="/static/watch-activity.js"'), html.index(f'src="/static/{script}"'))

    @unittest.skipUnless(shutil.which("node"), "Node.js required")
    def test_actual_playback_lifecycle_and_request_order(self):
        result = subprocess.run(
            ["node", "tests/frontend/watch_activity_harness.mjs"], cwd=ROOT,
            text=True, capture_output=True, timeout=30,
        )
        self.assertEqual(result.returncode, 0, f"{result.stdout}\n{result.stderr}")
        self.assertIn("WATCH_ACTIVITY_HARNESS_OK 16", result.stdout)
