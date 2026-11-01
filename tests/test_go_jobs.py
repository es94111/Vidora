"""Guards for the Go job queue (PR-10a).

``internal/store/testdata/jobs.json`` is generated from Python, and it is the
only thing that keeps a Go worker from disagreeing with the Python one about
leases, checkpoints, cancellation and retries. A green Go suite alone does not
prove that, so this module checks the fixture is reproducible and that the Go
package really ran.
"""

import json
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
FIXTURE = ROOT / "internal" / "store" / "testdata" / "jobs.json"
EXPORTER = ROOT / "scripts" / "export_jobs.py"
BUILD_TAGS = "sqlite_fts5 sqlite_json1"
SECTIONS = [
    "cancel",
    "conflict",
    "constants",
    "create",
    "events",
    "finish",
    "glossary",
    "language_limits",
    "lease",
    "lease_expiry",
    "release",
    "requeue",
    "retry",
    "retry_rules",
]


def go_binary():
    found = shutil.which("go")
    if found:
        return found
    for candidate in ("/opt/homebrew/bin/go", "/usr/local/go/bin/go"):
        if Path(candidate).exists():
            return candidate
    return None


def load_fixture():
    return json.loads(FIXTURE.read_text(encoding="utf-8"))


class JobsFixtureTest(unittest.TestCase):
    """The generated fixture is present, current and covers every rule."""

    def test_fixture_matches_python(self):
        if not EXPORTER.exists():
            self.fail("scripts/export_jobs.py 不存在；Go 的工作佇列 fixture 無從產生")
        result = subprocess.run(
            [sys.executable, str(EXPORTER), "--check"],
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=600,
        )
        self.assertEqual(
            result.returncode,
            0,
            "internal/store/testdata/jobs.json 與 Python 實作不一致，"
            "請執行 .venv/bin/python scripts/export_jobs.py\n"
            + result.stdout
            + result.stderr,
        )

    def test_fixture_covers_every_section(self):
        fixture = load_fixture()
        self.assertEqual(sorted(fixture), SECTIONS)

    def test_constants_match_the_contract(self):
        constants = load_fixture()["constants"]
        # These bound how much a job can write into the database and how long a
        # dead worker may hold a video, so a silent change is a behaviour change.
        self.assertEqual(constants["statuses"], ["queued", "running", "completed", "failed", "cancelled"])
        self.assertEqual(constants["max_job_event_bytes"], 2000)
        self.assertEqual(constants["max_job_detail_bytes"], 16000)
        self.assertEqual(constants["lease_seconds"], 120)
        self.assertEqual(constants["max_lexicon_entries"], 500)
        self.assertEqual(constants["max_lexicon_source"], 120)

    def test_created_job_starts_queued_and_active(self):
        created = load_fixture()["create"]
        self.assertEqual(created["created"]["status"], "queued")
        self.assertEqual(created["created"]["step"], "等待處理")
        self.assertEqual(created["created"]["attempt"], 0)
        self.assertEqual(created["active_ids"], ["<job>"])
        self.assertEqual(created["all_count"], 1)
        self.assertEqual(created["event"]["message"], "工作已排入佇列。")
        self.assertEqual(created["event"]["stage"], "等待處理")
        # Params keep the caller's keys; a second create on the same video is
        # refused rather than silently queued twice.
        self.assertEqual(created["created"]["params"]["model"], "small")
        self.assertEqual(load_fixture()["conflict"], "這部影片已在處理中。")

    def test_inputs_are_truncated_not_rejected(self):
        case = load_fixture()["language_limits"]
        # A hostile request must not be able to grow a row without bound.
        self.assertEqual(case["language"], "x" * 20)
        self.assertEqual(case["kind"], "k" * 40)
        self.assertEqual(case["attempt"], 0)
        self.assertEqual(case["status"], "queued")

    def test_glossary_lets_the_video_override_the_account(self):
        fixture = load_fixture()
        account = {entry["source"]: entry["target"] for entry in fixture["create"]["created"]["glossary"]}
        self.assertEqual(account, {})
        merged = fixture["glossary"]["glossary"]
        self.assertEqual([entry["source"] for entry in merged], ["gpu", "Vidora"])
        # The video value wins, including its spelling, because the operator
        # typed it for this video on purpose.
        self.assertEqual(merged[0]["target"], "顯示卡")
        lease = fixture["lease"]["claimed"]["glossary"]
        self.assertEqual([entry["source"] for entry in lease], ["GPU", "Vidora"])

    def test_lease_is_exclusive_and_expiry_requeues(self):
        case = load_fixture()["lease"]
        self.assertEqual(case["claimed"]["status"], "running")
        self.assertEqual(case["claimed"]["attempt"], 1)
        self.assertIsNone(case["second_claim"])
        self.assertTrue(case["heartbeat"])
        self.assertFalse(case["stale_heartbeat"])
        self.assertEqual(case["reported"]["progress"], 40)
        self.assertIsNone(case["stale_update"])
        self.assertEqual(case["checkpoint"]["checkpoint"], {"transcript": "第一段"})
        self.assertIsNone(case["stale_checkpoint"])
        self.assertEqual(case["marked"]["result_asset_id"], "asset-1")
        self.assertEqual(case["leases"], [["<job>", "worker-a"]])
        self.assertEqual(case["reclaimed"], ["<job>"])
        # The checkpoint survives the reclaim so the next claim resumes; only a
        # claim bumps the attempt counter, a reclaim does not.
        self.assertEqual(case["after_reclaim"]["status"], "queued")
        self.assertEqual(case["after_reclaim"]["attempt"], 1)
        self.assertEqual(case["after_reclaim"]["checkpoint"], {"transcript": "第一段"})
        self.assertEqual(case["after_reclaim"]["lease_owner"], "")

    def test_finish_is_conditional_on_the_lease(self):
        case = load_fixture()["finish"]
        self.assertEqual(case["finished"]["status"], "completed")
        self.assertEqual(case["finished"]["step"], "處理完成")
        self.assertEqual(case["finished"]["attempt"], 1)
        self.assertIsNone(case["stale"])
        # A stale worker cannot append its own narrative to the finished job.
        self.assertEqual(len(case["events"]), 1)
        self.assertEqual(case["events"][0]["message"], "工作已排入佇列。")

    def test_cancel_on_a_queued_job_closes_it_immediately(self):
        case = load_fixture()["cancel"]
        self.assertEqual(case["requested"]["status"], "cancelled")
        self.assertEqual(case["requested"]["step"], "已取消")
        self.assertTrue(case["requested"]["cancel_requested"])
        self.assertTrue(case["flag"])
        # Nothing is left to claim, so the late worker gets nothing.
        self.assertIsNone(case["claimed"])
        self.assertIsNone(case["cancelled"])

    def test_requeue_keeps_the_checkpoint_and_honours_membership(self):
        case = load_fixture()["requeue"]
        self.assertEqual(case["requeued"], ["<job>"])
        self.assertEqual(case["after"]["status"], "queued")
        self.assertEqual(case["after"]["step"], "等待接續處理")
        self.assertEqual(case["after"]["lease_owner"], "")
        # A downgraded member's job is cancelled instead of handed to another
        # worker, and the ids returned are the queued ones only.
        self.assertEqual(case["cancelled"], [])
        self.assertEqual(case["cancelled_after"]["status"], "cancelled")
        self.assertEqual(case["cancelled_after"]["step"], "會員權限已變更")
        self.assertTrue(case["cancelled_after"]["cancel_requested"])

    def test_retry_replays_the_inputs_and_records_the_source(self):
        case = load_fixture()["retry"]
        retried = case["retried"]
        self.assertEqual(retried["status"], "queued")
        self.assertEqual(retried["attempt"], 0)
        self.assertEqual(retried["params"], {"model": "small"})
        self.assertEqual(retried["checkpoint"], {"transcript": "已完成"})
        self.assertEqual(retried["input_revision"], 3)
        self.assertEqual(retried["kind"], "pipeline")
        self.assertTrue(any("重試" in event["message"] for event in case["events"]))
        rules = load_fixture()["retry_rules"]
        self.assertEqual(rules["queued_job"]["raised"], "只有失敗或已取消的工作可以重試。")
        self.assertEqual(rules["bad_finish_status"]["raised"], "工作狀態不正確。")
        self.assertEqual(rules["missing_job"], {"raised": None, "returned": False})
        self.assertEqual(rules["missing_video"], {"raised": None, "returned": False})

    def test_events_are_truncated_and_redacted(self):
        case = load_fixture()["events"]
        self.assertEqual(case["count"], 6)
        # 2000 bytes of UTF-8 is 666 three-byte characters; 16000 is 5333.
        self.assertEqual(case["event_lengths"][4], 666)
        self.assertEqual(case["detail_length"], 5333)
        self.assertEqual(case["detail_stage"], "錯誤詳細資料")
        self.assertEqual(case["limits"], {"event": 2000, "detail": 16000})
        # limit is clamped into 1..1000 instead of rejected.
        self.assertEqual(case["limit_clamp"], [1, 6])
        self.assertIsNone(case["missing_job"])
        ordered = case["ordered"]
        self.assertEqual([item["length"] for item in ordered], case["event_lengths"])
        self.assertEqual(ordered[1]["level"], "info")

    def test_lease_expiry_honours_the_default_and_the_fraction(self):
        self.assertEqual(load_fixture()["lease_expiry"], [120.0, 1.0, 120.0, 0.5])

    def test_release_returns_the_job_to_the_queue(self):
        case = load_fixture()["release"]
        self.assertTrue(case["released"])
        self.assertFalse(case["stale"])
        self.assertEqual(case["job"]["status"], "queued")
        self.assertEqual(case["job"]["lease_owner"], "")


class GoJobsTest(unittest.TestCase):
    """Run the Go job packages through the repo toolchain."""

    @classmethod
    def setUpClass(cls):
        cls.go = go_binary()
        if not cls.go:
            raise unittest.SkipTest("go toolchain is not installed")

    def run_go_test(self, packages):
        result = subprocess.run(
            [self.go, "test", "-tags", BUILD_TAGS, "-count=1", packages],
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=1800,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_go_job_packages(self):
        self.run_go_test("./internal/jobs/")
        self.run_go_test("./internal/store/")


if __name__ == "__main__":
    unittest.main()
