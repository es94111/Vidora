"""Runs the Node harness that exercises static/app.js against a DOM stub."""
import shutil
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
HARNESS = ROOT / "tests" / "frontend" / "harness.mjs"


class FrontendRuntimeTests(unittest.TestCase):
    def test_the_script_runs_against_the_dom_stub(self):
        node = shutil.which("node")
        if not node:
            self.skipTest("node is not installed")
        result = subprocess.run(
            [node, str(HARNESS)], cwd=ROOT, capture_output=True, text=True, timeout=120,
        )
        self.assertEqual(
            result.returncode, 0,
            f"frontend harness failed:\n{result.stdout}\n{result.stderr}",
        )
        self.assertIn("FRONTEND_HARNESS_OK", result.stdout)


if __name__ == "__main__":
    unittest.main()
