"""Cross-language guard for the read-only MCP error search (PR-11c)."""

import json
import os
import shutil
import subprocess
import unittest
from pathlib import Path

from vidora import mcp_errors, store
from tests.helpers import StoreTestCase

ROOT = Path(__file__).resolve().parent.parent
BUILD_TAGS = "sqlite_fts5 sqlite_json1"


def go_binary():
    found = shutil.which("go")
    if found:
        return found
    for candidate in ("/opt/homebrew/bin/go", "/usr/local/go/bin/go"):
        if Path(candidate).exists():
            return candidate
    return None


def go_test(packages, test_name=None, env=None, timeout=900):
    go = go_binary()
    if go is None:
        raise unittest.SkipTest("Go toolchain is not installed")
    environment = dict(os.environ)
    environment["PATH"] = "/opt/homebrew/bin:/usr/local/bin:" + environment.get("PATH", "/usr/bin:/bin")
    if env:
        environment.update(env)
    command = [go, "test", "-tags", BUILD_TAGS, "-count=1"]
    if test_name:
        command.extend(["-run", test_name])
    command.extend(["-v", *packages])
    return subprocess.run(
        command, cwd=ROOT, capture_output=True, text=True, timeout=timeout, env=environment,
    )


class MCPErrorsCrossTest(StoreTestCase):
    def setUp(self):
        super().setUp()
        long_message = "x" * 2100
        with store.connect() as db:
            for row in (
                ("err-1", "ask", "complete", "plain failure", 0, "2026-05-04T10:00:00.000000+00:00"),
                ("err-2", "summary", "complete", "api_key=sk-test-0123456789", 1, "2026-05-04T11:00:00.000000+00:00"),
                ("err-3", "ask", "complete", long_message, 0, "2026-05-04T12:00:00.000000+00:00"),
            ):
                db.execute(
                    "INSERT INTO service_errors(id,owner,source,operation,service_id,job_id,video_id,"
                    "message,resolved,created_at) VALUES (?,?,?,?,?,?,?,?,?,?)",
                    (row[0], "owner@example.test", row[1], row[2], "svc", "", "video", row[3], row[4], row[5]),
                )

    def test_search_and_get_match(self):
        snapshot = self.data_dir / "mcp.sqlite3"
        shutil.copyfile(store.DB_PATH, snapshot)
        output = self.data_dir / "mcp.json"
        result = go_test(
            ["./internal/mcperrors/"], test_name="TestCrossLanguageSearch",
            env={"VIDORA_MCP_DB": str(snapshot), "VIDORA_MCP_KEY": "17" * 32, "VIDORA_MCP_OUT": str(output)},
        )
        self.assertNotIn("--- FAIL", result.stdout + result.stderr)
        self.assertEqual(result.returncode, 0, result.stdout[-4000:] + result.stderr[-4000:])
        got = json.loads(output.read_text(encoding="utf-8"))
        expected = {
            "blank": mcp_errors.search_errors(),
            "narrowed": mcp_errors.search_errors(query="failure", resolved=False, limit=1),
            "found": mcp_errors.get_error("err-2"),
            "missing": mcp_errors.get_error("nope"),
        }
        self.assertEqual(got, expected)

    def test_python_validation_messages(self):
        with self.assertRaises(ValueError):
            mcp_errors.search_errors("x" * 201)
        with self.assertRaises(ValueError):
            mcp_errors.search_errors(limit=0)
        with self.assertRaises(ValueError):
            mcp_errors.get_error("  ")

    def test_go_suite_passes(self):
        result = go_test(["./internal/mcperrors/"])
        self.assertNotIn("--- FAIL", result.stdout + result.stderr)
        self.assertEqual(result.returncode, 0, result.stdout[-4000:] + result.stderr[-4000:])


if __name__ == "__main__":
    unittest.main()
