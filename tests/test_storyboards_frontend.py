"""Dependency-free runtime checks for the storyboard hover-preview helpers."""
import shutil
import subprocess
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]


@unittest.skipUnless(shutil.which("node"), "Node.js required")
class StoryboardFrontendTests(unittest.TestCase):
    def test_hover_preview_frame_rendering_and_lifecycle(self):
        result = subprocess.run(["node", "tests/frontend/storyboard_harness.mjs"], cwd=ROOT,
                                text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=30)
        self.assertEqual(result.returncode, 0, f"{result.stdout}\n{result.stderr}")
        self.assertIn("Storyboard hover preview runtime:", result.stdout)

    def test_existing_player_control_harness_still_passes(self):
        result = subprocess.run(["node", "tests/frontend/chapters_harness.mjs"], cwd=ROOT,
                                text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=60)
        self.assertEqual(result.returncode, 0, f"{result.stdout}\n{result.stderr}")