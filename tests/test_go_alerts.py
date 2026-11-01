"""Cross-language guards for the operational alerts (PR-11b B3).

A green Go suite against Go-built fixtures cannot prove the port matches the
server it replaces. This module seeds the operational tables once, snapshots
that database, and lets ``vidora.alerts`` and the Go service evaluate one
identical starting point; every stored field is then compared.
"""

import json
import os
import shutil
import subprocess
import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

from vidora import alerts, store
from tests.helpers import StoreTestCase

ROOT = Path(__file__).resolve().parent.parent
ALERTS_FIXTURE = ROOT / "internal" / "alerts" / "testdata" / "alerts.json"
EXPORTER = ROOT / "scripts" / "export_alerts.py"
BUILD_TAGS = "sqlite_fts5 sqlite_json1"
NOW = datetime(2026, 2, 1, 12, 0, tzinfo=timezone.utc)
MONTH = NOW.strftime("%Y-%m")

# The five sources evaluate in this order; every one must produce a row so the
# comparison covers the whole collector rather than a single branch.
KINDS = ("failure", "stuck", "quota", "rate_limit", "login_risk")
COLUMNS = (
    "dedup_key,kind,title,message,severity,metadata,active,occurrences,"
    "acknowledged_at,acknowledged_by,resolved_at,webhook_state,attempts,"
    "created_at,updated_at,last_notified_at,next_attempt_at,delivered_at"
)


def go_binary():
    found = shutil.which("go")
    if found:
        return found
    for candidate in ("/opt/homebrew/bin/go", "/usr/local/go/bin/go"):
        if Path(candidate).exists():
            return candidate
    return None


def go_test(packages, test_name=None, env=None, timeout=900):
    """Runs a Go test package with the SQLite build tags and returns the process."""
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


def stamp(minutes):
    return (NOW - timedelta(minutes=minutes)).isoformat()


def seed_sources():
    """Fills every source with one alerting condition and one quiet account."""
    with store.connect() as db:
        alerts.install_schema(db)
        for index, status in enumerate(["success"] * 7 + ["error"] * 3):
            db.execute(
                "INSERT INTO ai_usage (id,owner,service_id,service_name,kind,model,operation,"
                "status,created_at,finished_at) VALUES (?,?,?,?,?,?,?,?,?,?)",
                (f"usage-{index}", "owner@example.com", "svc", "Service", "summary", "m",
                 "summary", status, stamp(5), stamp(5)),
            )
        for index, status in enumerate(["queued", "running"]):
            db.execute(
                "INSERT INTO videos (id,title,settings_json,created_at) VALUES (?,?,?,?)",
                (f"video-{index}", "Video", "{}", stamp(45)),
            )
            db.execute(
                "INSERT INTO processing_jobs (id,video_id,status,step,created_at,updated_at) "
                "VALUES (?,?,?,?,?,?)",
                (f"job-{index}", f"video-{index}", status, "download", stamp(45), stamp(45)),
            )
        for email, limit, requests in (
            ("alpha@example.test", 10, 9),
            ("beta@example.test", 10, 4),
            ("gamma@example.test", 100, 100),
        ):
            db.execute(
                "INSERT INTO admin_users (email,display_name,enabled,source,monthly_limit,"
                "created_at,updated_at) VALUES (?,?,1,'database',?,?,?)",
                (email, "", limit, stamp(0), stamp(0)),
            )
            db.execute(
                "INSERT INTO ai_monthly_usage (owner,month,requests) VALUES (?,?,?)",
                (email, MONTH, requests),
            )
        for index in range(11):
            db.execute(
                "INSERT INTO api_rate_limit_events (id,category,actor,peer,path,outcome,created_at)"
                " VALUES (?,?,?,?,?,?,?)",
                (f"event-{index}", "ask", f"actor-{index % 4}", "", "/api/ask", "blocked", stamp(10)),
            )
        for index, flags in enumerate([["impossible_travel"], []]):
            db.execute(
                "INSERT INTO user_login_activity (id,email,created_at,status,risk,flags)"
                " VALUES (?,?,?,'success','high',?)",
                (f"login-{index}", f"user-{index}@example.test", stamp(10), json.dumps(flags)),
            )


def stored_rows():
    rows = []
    with store.connect() as db:
        for row in db.execute(f"SELECT {COLUMNS} FROM admin_alerts ORDER BY dedup_key"):
            item = {key: row[key] for key in row.keys()}
            item["metadata"] = json.loads(item["metadata"])
            item["active"] = bool(item["active"])
            rows.append(item)
    return rows


class AlertsFixtureTest(unittest.TestCase):
    """The generated fixture is current and the Go suite passes."""

    def test_fixture_matches_python(self):
        if not EXPORTER.exists():
            self.skipTest("scripts/export_alerts.py is missing")
        self.assertTrue(ALERTS_FIXTURE.exists())
        result = subprocess.run(
            [sys.executable, str(EXPORTER), "--check"],
            cwd=ROOT, capture_output=True, text=True, timeout=600,
        )
        self.assertEqual(result.returncode, 0, f"export_alerts.py --check 失敗：{result.stdout}{result.stderr}")

    def test_go_suite_passes(self):
        result = go_test(["./internal/alerts/"])
        self.assertNotIn("--- FAIL", result.stdout + result.stderr)
        self.assertEqual(result.returncode, 0, result.stdout[-4000:] + result.stderr[-4000:])


class AlertsCrossLanguageTest(StoreTestCase):
    """Python snapshots one database; Python and Go must store the same rows."""

    def setUp(self):
        super().setUp()
        seed_sources()

    def snapshot(self, name):
        """Copies the committed database so both implementations start alike."""
        target = self.data_dir / name
        shutil.copyfile(store.DB_PATH, target)
        return target

    def go_dump(self, path, timestamps):
        output = path.with_suffix(".json")
        result = go_test(
            ["./internal/alerts/"],
            test_name="TestCrossLanguageEvaluate",
            env={
                "VIDORA_ALERTS_DB": str(path),
                "VIDORA_ALERTS_DB_KEY": "17" * 32,
                "VIDORA_ALERTS_NOW": json.dumps([moment.isoformat() for moment in timestamps]),
                "VIDORA_ALERTS_OUT": str(output),
            },
        )
        self.assertNotIn("--- FAIL", result.stdout + result.stderr)
        self.assertEqual(result.returncode, 0, result.stdout[-4000:] + result.stderr[-4000:])
        return json.loads(output.read_text(encoding="utf-8"))

    def test_go_evaluate_matches_python(self):
        snapshot = self.snapshot("go-first.sqlite3")
        result = alerts.evaluate(NOW)
        expected = stored_rows()
        self.assertEqual({row["kind"] for row in expected}, set(KINDS))

        got = self.go_dump(snapshot, [NOW])
        self.assertEqual(got["evaluated"], result)
        self.assertEqual(got["rows"], expected)

    def test_second_evaluation_matches_python(self):
        """Cooldown, occurrence counting and resolution behave the same later."""
        alerts.evaluate(NOW)
        later = NOW + timedelta(minutes=90)
        with store.connect() as db:
            # The original samples have aged out of the one hour window, so a
            # fresh batch of ten keeps the failure rate above the threshold.
            for index, status in enumerate(["error"] * 2 + ["success"] * 8):
                db.execute(
                    "INSERT INTO ai_usage (id,owner,service_id,service_name,kind,model,operation,"
                    "status,created_at,finished_at) VALUES (?,?,?,?,?,?,?,?,?,?)",
                    (f"late-{index}", "owner@example.com", "svc", "Service", "summary", "m",
                     "summary", status, later.isoformat(), later.isoformat()),
                )
            # The jobs finish, so the stuck condition clears and its row resolves.
            db.execute("UPDATE processing_jobs SET status='done',updated_at=?", (later.isoformat(),))
        snapshot = self.snapshot("go-second.sqlite3")
        result = alerts.evaluate(later)
        expected = stored_rows()

        got = self.go_dump(snapshot, [later])
        self.assertEqual(got["evaluated"], result)
        self.assertEqual(got["rows"], expected)
        self.assertEqual(len(got["rows"]), len(KINDS))
        stuck = next(row for row in got["rows"] if row["kind"] == "stuck")
        self.assertFalse(stuck["active"])
        self.assertIsNotNone(stuck["resolved_at"])
        failure = next(row for row in got["rows"] if row["kind"] == "failure")
        self.assertEqual(failure["occurrences"], 2)
