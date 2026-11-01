"""Cross-language guards for the cost ledger and budget warnings (PR-11b).

A green Go suite against Go-built fixtures cannot prove the port matches the
server it replaces. This module builds a ledger with ``vidora.costs``, then asks
the Go service to report on the very same database and compares the two answers.
"""

import json
import os
import shutil
import subprocess
import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path

from vidora import costs, store
from tests.helpers import StoreTestCase

ROOT = Path(__file__).resolve().parent.parent
COSTS_FIXTURE = ROOT / "internal" / "costs" / "testdata" / "costs.json"
EXPORTER = ROOT / "scripts" / "export_costs.py"
BUILD_TAGS = "sqlite_fts5 sqlite_json1"
CURRENT = datetime.now(timezone.utc).strftime("%Y-%m")
PAST = "2024-05"
EMPTY = "2030-01"
MONTHS = (CURRENT, PAST, EMPTY)

OWNER_A = "alpha@example.test"
OWNER_B = "beta@example.test"
OWNER_C = "gamma@example.test"
SERVICE = "acme"
MODEL = "gpt-5.4"

BUDGETS = {
    "currency": "USD",
    "global_usd": "0.000002",
    "per_owner_usd": {OWNER_A: "0.000000", OWNER_C: "5"},
    "warn_percent": "1",
    "enforcement": "warn_only",
}

# owner, model, month, tokens, finalize
USAGE = (
    # Measured: 1.5M input at $1/M plus 250k output at $2/M is exactly $2.000000.
    (OWNER_A, MODEL, CURRENT, (1500000, 250000), True),
    # No token counts at all: recorded but unknown, so the estimate is incomplete.
    (OWNER_A, MODEL, CURRENT, (None, None), True),
    # Priced after the request: the snapshot has no rate, so it stays unknown.
    (OWNER_B, "unpriced", CURRENT, (10, 10), True),
    # Zero input is still a measurement.
    (OWNER_B, MODEL, PAST, (0, 1), True),
    # Reserved and never finalised: pending, and it blocks estimate_complete.
    (OWNER_C, MODEL, CURRENT, None, False),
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


class CostsFixtureTest(unittest.TestCase):
    """The generated fixture is current and the Go suite passes."""

    def test_fixture_matches_python(self):
        if not EXPORTER.exists():
            self.fail("scripts/export_costs.py 不存在；Go 的 PR-11b fixture 無從產生")
        result = subprocess.run(
            [sys.executable, str(EXPORTER), "--check"],
            cwd=ROOT, capture_output=True, text=True, timeout=300,
        )
        self.assertEqual(result.returncode, 0, f"export_costs.py --check 失敗：{result.stdout}{result.stderr}")
        self.assertTrue(COSTS_FIXTURE.exists())

    def test_go_suite_passes(self):
        result = go_test(["./internal/costs/"])
        self.assertNotIn("--- FAIL", result.stdout + result.stderr)
        self.assertEqual(result.returncode, 0, result.stdout[-4000:] + result.stderr[-4000:])


class CostsCrossLanguageTest(StoreTestCase):
    """Python writes the ledger; Python and Go must report the same numbers."""

    def setUp(self):
        super().setUp()
        with store.connect() as db:
            costs.install_schema(db)
            db.execute(
                "INSERT INTO ai_pricing VALUES (?, ?, ?, ?, ?, ?)",
                ("price-1", SERVICE, MODEL, "1", "2", "2024-01-01T00:00:00.000000+00:00"),
            )
            db.execute(
                "INSERT INTO ai_cost_settings VALUES (1, ?)",
                (json.dumps(BUDGETS),),
            )
            for index, (owner, model, month, tokens, finalize) in enumerate(USAGE):
                usage_id = f"usage-{index}"
                db.execute(
                    "INSERT INTO ai_usage (id, owner, service_id, model, operation, kind, "
                    "service_name, video_id, status, created_at) "
                    "VALUES (?, ?, ?, ?, 'ask', 'chat', '測試服務', '', 'success', ?)",
                    (usage_id, owner, SERVICE, model, f"{month}-01T00:00:00.000000+00:00"),
                )
                db.commit()
                db.execute("BEGIN IMMEDIATE")
                costs.reserve(db, usage_id, owner, month, SERVICE, model)
                if finalize:
                    costs.finalize(db, usage_id, *tokens)
                db.execute("COMMIT")

    def go_dump(self):
        output = self.data_dir / "go-costs.json"
        result = go_test(
            ["./internal/costs/"],
            test_name="TestCrossLanguageReport",
            env={
                "VIDORA_COSTS_DB": str(store.DB_PATH),
                "VIDORA_COSTS_DB_KEY": "17" * 32,
                "VIDORA_COSTS_MONTHS": json.dumps(list(MONTHS)),
                "VIDORA_COSTS_CURRENT": CURRENT,
                "VIDORA_COSTS_OUT": str(output),
            },
        )
        self.assertNotIn("--- FAIL", result.stdout + result.stderr)
        self.assertEqual(result.returncode, 0, result.stdout[-4000:] + result.stderr[-4000:])
        return json.loads(output.read_text(encoding="utf-8"))

    def test_go_report_matches_python(self):
        got = self.go_dump()
        self.assertEqual(got["budgets"], costs.get_budgets())
        for month in MONTHS:
            with self.subTest(month=month):
                self.assertEqual(got["reports"][month], costs.report({"month": month}))
        self.assertEqual(got["alerts"], costs.budget_alerts())
        self.assertEqual(got["failure"]["status"], 400)
        self.assertEqual(got["failure"]["message"], "month must be YYYY-MM")

    def test_ledger_is_not_empty(self):
        """The comparison is only meaningful if every state is represented."""
        report = costs.report({"month": CURRENT})
        states = {(owner["known"], owner["unknown"], owner["pending"]) for owner in report["owners"]}
        self.assertIn((1, 1, 0), states)
        self.assertIn((0, 0, 1), states)
        self.assertEqual(costs.report({"month": EMPTY})["totals"]["requests"], 0)
        self.assertTrue(costs.budget_alerts())

    def test_budget_alerts_stay_warnings(self):
        """Reaching a threshold warns; it never blocks inference."""
        alerts = costs.budget_alerts()
        self.assertEqual({alert["metadata"]["scope"] for alert in alerts}, {"global", "owner"})
        for alert in alerts:
            self.assertEqual(alert["severity"], "warning")
            self.assertTrue(alert["metadata"]["reached"])
            self.assertEqual(alert["metadata"]["enforcement"], "warn_only")
        global_alert = next(alert for alert in alerts if alert["metadata"]["scope"] == "global")
        # $2.000000 of estimate against a $0.000002 budget is over, and still served.
        self.assertTrue(global_alert["metadata"]["exceeded"])
        self.assertEqual(global_alert["key"], f"ai-budget:{CURRENT}:global:site")
