"""Dependency-free runtime checks for the actual private/share playback helpers."""
import shutil
import subprocess
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]


@unittest.skipUnless(shutil.which("node"), "Node.js required")
class StreamingFrontendTests(unittest.TestCase):
    def test_playback_source_selection_and_lifecycle(self):
        result = subprocess.run(["node", "tests/frontend/streaming_harness.mjs"], cwd=ROOT,
                                text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=30)
        self.assertEqual(result.returncode, 0, f"{result.stdout}\n{result.stderr}")
        self.assertIn("WebM playback runtime:", result.stdout)
