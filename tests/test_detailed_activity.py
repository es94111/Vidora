"""Ordered playback delivery and independently retained administrator question history."""
import csv
import io
import os
from datetime import datetime, timedelta, timezone
from unittest import mock
from urllib.parse import urlencode

from vidora import activity, admin, migrations, store, usage

from .test_activity import PROVIDER, event, video_for
from .test_admin import ADMIN, OWNER, AdminApiTestCase, AdminStoreTestCase


class DetailedWatchActivityTests(AdminStoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = video_for()
        self.now = datetime.now(timezone.utc).replace(microsecond=0)

    def record(self, sequence=0, occurred=0, received=300, **values):
        payload = event(sequence=sequence, occurred_at=(self.now + timedelta(seconds=occurred)).timestamp() * 1000, **values)
        with mock.patch.object(activity, "_now", return_value=self.now + timedelta(seconds=received)):
            return activity.record_watch(self.video["id"], OWNER, payload)

    def test_delayed_events_preserve_each_transition_and_original_times(self):
        self.record()
        self.record(1, 15, event="heartbeat", position=15, watch_seconds=15)
        self.record(2, 20, event="pause", position=20, watch_seconds=20)
        self.record(3, 60, event="seek", position=90, watch_seconds=20)
        self.record(4, 60, event="start", position=90, watch_seconds=20)
        self.record(5, 80, event="ended", position=110, watch_seconds=40)
        summary = activity.list_records(ADMIN, {"type": "watch"})["items"][0]
        self.assertEqual((summary["status"], summary["watch_seconds"], summary["event_count"]), ("ended", 40, 6))
        details = activity.list_watch_events(ADMIN, summary["id"], {"limit": "2", "offset": "2"})
        self.assertEqual((details["total"], details["limit"], details["offset"], details["history_complete"]), (6, 2, 2, True))
        self.assertEqual([row["event"] for row in details["items"]], ["pause", "seek"])
        rows = self.db_rows("SELECT * FROM video_watch_events ORDER BY sequence")
        self.assertEqual([row["sequence"] for row in rows], list(range(6)))
        self.assertEqual(rows[1]["created_at"], (self.now + timedelta(seconds=15)).isoformat())
        self.assertEqual({row["received_at"] for row in rows}, {(self.now + timedelta(seconds=300)).isoformat()})

    def test_retries_are_idempotent_even_after_the_session_ended(self):
        self.record()
        self.record(1, 15, event="heartbeat", position=15, watch_seconds=15)
        self.record(2, 20, event="ended", position=20, watch_seconds=20)
        self.assertFalse(self.record(received=400)["recorded"])
        self.assertFalse(self.record(1, 15, received=400, event="heartbeat", position=15, watch_seconds=15)["recorded"])
        self.assertFalse(self.record(2, 20, received=400, event="ended", position=20, watch_seconds=20)["recorded"])
        self.assertEqual(len(self.db_rows("SELECT id FROM video_watch_events")), 3)
        self.assertEqual(self.db_rows("SELECT watch_seconds FROM video_watch_activity"), [{"watch_seconds": 20}])

    def test_conflicts_and_sequence_gaps_do_not_modify_history(self):
        self.record()
        self.assert_admin_error(409, self.record, position=1)
        self.assert_admin_error(409, self.record, occurred=1)
        self.assert_admin_error(409, self.record, 2, 15, event="heartbeat", watch_seconds=15)
        self.assertEqual(len(self.db_rows("SELECT id FROM video_watch_events")), 1)
        self.assertTrue(self.record(1, 15, event="heartbeat", watch_seconds=15)["recorded"])

    def test_seek_and_pause_never_turn_position_jumps_into_watch_time(self):
        self.record()
        self.record(1, 10, event="pause", watch_seconds=10)
        self.assert_admin_error(400, self.record, 2, 20, event="seek", position=119, watch_seconds=20)
        self.record(2, 20, event="seek", position=119, watch_seconds=10)
        self.assert_admin_error(409, self.record, 3, 30, event="heartbeat", watch_seconds=10)
        self.record(3, 30, event="start", position=119, watch_seconds=10)
        self.record(4, 31, event="ended", position=120, watch_seconds=11)
        self.assertEqual(self.db_rows("SELECT watch_seconds FROM video_watch_activity"), [{"watch_seconds": 11}])

    def test_invalid_sequence_and_timestamp_boundaries(self):
        for sequence in (True, -1, 10000, 1.5):
            with self.subTest(sequence=sequence):
                self.assert_admin_error(400, self.record, sequence)
        for occurred in (-86401, 301):
            self.assert_admin_error(409, self.record, occurred=occurred, received=0)
        for stamp, status in ((float("inf"), 400), (True, 400), (10 ** 100, 400), (253402300799000, 409)):
            with self.subTest(stamp=stamp):
                payload = event(sequence=0, occurred_at=stamp)
                self.assert_admin_error(status, activity.record_watch, self.video["id"], OWNER, payload)
        self.assertTrue(self.record(occurred=-86400, received=0)["recorded"])

    def test_new_session_limit_uses_receipt_time_not_client_capture_time(self):
        for index in range(20):
            self.record(occurred=-120, session_id=f"delayed-session-{index:04d}")
        self.assert_admin_error(429, self.record, occurred=-120, session_id="delayed-session-overflow")
        self.assertTrue(self.record(received=361, session_id="delayed-session-later")["recorded"])

    def test_v42_upgrade_keeps_only_a_labelled_snapshot_and_no_invented_questions(self):
        self.record()
        self.record(1, 20, event="pause", position=20, watch_seconds=20)
        self.seed_usage(video_id=self.video["id"])
        store.append_chat_message(self.video["id"], "user", "舊的個人聊天不回填為管理提問", owner=OWNER)
        with store.connect() as db:
            db.execute("DROP TABLE video_watch_events")
            db.execute("DROP TABLE ai_activity_questions")
            db.execute("DELETE FROM schema_migrations WHERE version = 43")
            self.assertEqual(migrations.current_version(db), 42)
        store.initialize()
        with store.connect() as db:
            self.assertEqual(migrations.current_version(db), migrations.LATEST_VERSION)
        row = activity.list_records(ADMIN, {"type": "watch"})["items"][0]
        details = activity.list_watch_events(ADMIN, row["id"], {})
        self.assertFalse(details["history_complete"])
        self.assertEqual([(item["event"], item["watch_seconds"], item["sequence"]) for item in details["items"]], [("snapshot", 20, None)])
        self.assertIsNone(activity.list_records(ADMIN, {"type": "ai"})["items"][0]["question"])
        store.initialize()
        self.assertEqual(len(self.db_rows("SELECT id FROM video_watch_events")), 1)


class AskQuestionActivityTests(AdminStoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = video_for()
        self.question = "請逐行解釋這段程式：\n" + "資料應完整保留，不截短；" * 200

    def question_activity(self, **kwargs):
        return activity.AskActivity(OWNER, self.video["id"], question=self.question,
                                    snapshot_time_ms=12000, **kwargs)

    def test_full_question_is_independent_of_personal_chat_and_survives_video_deletion(self):
        question = self.question_activity()
        question.finish()
        store.append_chat_message(self.video["id"], "user", self.question, owner=OWNER)
        store.clear_chat_messages(self.video["id"], owner=OWNER)
        store.delete_video(self.video["id"], owner=OWNER)
        row = activity.list_records(ADMIN, {"type": "ai"})["items"][0]
        self.assertEqual((row["question"], row["snapshot_time_ms"], row["status"]), (self.question, 12000, "retrieval"))
        self.assertEqual(row["video_title"], self.video["title"])
        self.assertEqual(self.db_rows("SELECT id FROM ai_usage"), [])

    def test_inference_links_one_question_to_one_activity_without_extra_charging(self):
        with usage.context(OWNER, "ask", self.video["id"]) as state:
            question = self.question_activity(usage_state=state)
            provisional = question.id
            question.kind = "chat"
            question.status = "success"
            usage.call(PROVIDER, "chat", lambda: {"answer": "不保存此回答", "usage": {"prompt_tokens": 8, "completion_tokens": 4}})
            question.finish()
        row = activity.list_records(ADMIN, {"type": "ai"})["items"][0]
        self.assertNotEqual(row["id"], provisional)
        self.assertEqual(row["id"], self.db_rows("SELECT id FROM ai_usage")[0]["id"])
        self.assertEqual((row["question"], row["kind"], row["status"], row["total_tokens"]), (self.question, "chat", "success", 12))
        self.assertEqual(len(self.db_rows("SELECT id FROM ai_activity")), 1)
        self.assertEqual(self.db_rows("SELECT requests FROM ai_monthly_usage"), [{"requests": 1}])
        self.assertEqual(len(self.db_rows("SELECT usage_id FROM ai_cost_ledger")), 1)
        self.assertNotIn("不保存此回答", str(row))

    def test_request_identity_deduplicates_questions_and_preserves_original_text(self):
        first = self.question_activity(request_id="request-0001")
        first.finish()
        repeat = activity.AskActivity(OWNER, self.video["id"], question="不覆蓋原文", request_id="request-0001")
        self.assertFalse(repeat.created)
        repeat.discard()
        repeat.finish("error")
        self.assertEqual(self.db_rows("SELECT question FROM ai_activity_questions"), [{"question": self.question}])
        self.assertEqual(self.db_rows("SELECT status FROM ai_activity"), [{"status": "retrieval"}])

    def test_error_blocked_and_cancelled_outcomes_keep_the_question(self):
        for index, result in enumerate(("error", "blocked", "cancelled")):
            with usage.context(OWNER, "ask", self.video["id"]) as state:
                question = self.question_activity(usage_state=state)
                question.kind = "chat"
                if result == "blocked":
                    self.assert_admin_error(503, usage.call, {**PROVIDER, "api_key": ""}, "chat", mock.Mock())
                elif result == "error":
                    with self.assertRaises(RuntimeError):
                        usage.call(PROVIDER, "chat", mock.Mock(side_effect=RuntimeError("private provider response")))
                else:
                    usage.call(PROVIDER, "chat", lambda: {})
                question.finish("error" if result == "blocked" else result)
                question.finish("success")
        rows = activity.list_records(ADMIN, {"type": "ai"})["items"]
        self.assertEqual({row["status"] for row in rows}, {"error", "blocked", "cancelled"})
        self.assertTrue(all(row["question"] == self.question and row["kind"] == "chat" for row in rows))
        self.assertNotIn("private provider response", str(rows))
        self.assertEqual(self.db_rows("SELECT requests FROM ai_monthly_usage"), [{"requests": 2}])

    def test_report_cleanup_keeps_questions_until_activity_expiry_and_cascades_only_history(self):
        now = datetime.now(timezone.utc)
        old = (now - timedelta(days=30)).isoformat()
        with mock.patch.object(store, "_now", return_value=old), usage.context(OWNER, "ask", self.video["id"]) as state:
            question = self.question_activity(usage_state=state)
            question.kind = "chat"
            usage.call(PROVIDER, "chat", lambda: {})
            question.finish("success")
        activity.record_watch(self.video["id"], OWNER, event())
        with store.connect() as db:
            db.execute("UPDATE video_watch_activity SET created_at = ?", (old,))
        durable = {table: self.db_rows("SELECT * FROM " + table) for table in ("ai_monthly_usage", "ai_cost_ledger", "ai_cost_monthly")}
        admin.save_retention(ADMIN, {"usage_days": 7})
        self.assertEqual(admin.cleanup(ADMIN)["deleted"]["usage"], 1)
        self.assertEqual(activity.list_records(ADMIN, {"type": "ai"})["items"][0]["question"], self.question)
        with mock.patch.object(activity, "_now", return_value=now + timedelta(days=61)):
            self.assertEqual(activity.prune(), {"watch": 1, "ai": 1})
        self.assertEqual(self.db_rows("SELECT id FROM video_watch_events"), [])
        self.assertEqual(self.db_rows("SELECT activity_id FROM ai_activity_questions"), [])
        for table, rows in durable.items():
            self.assertEqual(self.db_rows("SELECT * FROM " + table), rows, table)

    def test_running_inference_finalizes_question_after_its_report_was_cleaned(self):
        now = datetime.now(timezone.utc)
        clock = [(now - timedelta(days=8)).isoformat()]
        admin.save_retention(ADMIN, {"usage_days": 7})

        def answer():
            clock[0] = now.isoformat()
            self.assertEqual(admin.cleanup(ADMIN)["deleted"]["usage"], 1)
            return {"usage": {"prompt_tokens": 3, "completion_tokens": 2}}

        with mock.patch.object(store, "_now", side_effect=lambda: clock[0]), usage.context(OWNER, "ask", self.video["id"]) as state:
            question = self.question_activity(usage_state=state)
            question.kind = "chat"
            usage.call(PROVIDER, "chat", answer)
            question.finish("cancelled")
        row = activity.list_records(ADMIN, {"type": "ai"})["items"][0]
        self.assertEqual((row["question"], row["status"], row["total_tokens"]), (self.question, "cancelled", 5))
        self.assertEqual(self.db_rows("SELECT id FROM ai_usage"), [])


class DetailedActivityApiTests(AdminApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = video_for()
        activity.record_watch(self.video["id"], OWNER, event())
        self.identifier = self.db_rows("SELECT id FROM video_watch_activity")[0]["id"]
        self.path = f"/api/admin/activity/watch/{self.identifier}/events"

    def test_event_details_require_a_signed_in_full_admin_even_with_report_capabilities(self):
        with mock.patch.dict(os.environ, {"VIDORA_OPERATOR_EMAILS": "operator@example.com", "VIDORA_VIEWER_EMAILS": "readonly@example.com"}):
            for email, status in ((None, 401), (OWNER, 403), ("operator@example.com", 403), ("readonly@example.com", 403), (ADMIN, 200)):
                with self.subTest(email=email):
                    self.assertEqual(self.api("GET", self.path, email=email)[0], status)
        for actor in (OWNER, "operator@example.com", "readonly@example.com"):
            self.assert_admin_error(403, activity.list_watch_events, actor, self.identifier, {})
        with mock.patch.dict(os.environ, {"VIDORA_GOOGLE_CLIENT_ID": ""}):
            self.assertEqual(self.raw_request("GET", self.path)[0], 401)

    def test_event_pagination_missing_and_expired_records(self):
        status, details = self.api("GET", self.path + "?limit=1&offset=0")
        self.assertEqual(status, 200, details)
        self.assertEqual((details["total"], details["items"][0]["event"]), (1, "start"))
        self.assertEqual(self.api("GET", self.path + "?offset=1")[1]["items"], [])
        for query in ("limit=bad", "offset=99999999999999999999999"):
            self.assertEqual(self.api("GET", self.path + "?" + query)[0], 400)
        self.assertEqual(self.api("GET", self.path + "?offset=-1")[1]["offset"], 0)
        self.assertEqual(self.api("GET", "/api/admin/activity/watch/not-present/events")[0], 404)
        with store.connect() as db:
            db.execute("UPDATE video_watch_activity SET created_at = ?", ((datetime.now(timezone.utc) - timedelta(days=91)).isoformat(),))
        self.assertEqual(self.api("GET", self.path)[0], 404)

    def test_question_search_and_csv_preserve_text_without_formula_execution(self):
        question = "=SUM(1,2)\n請說明 _100% 的 <img src=x onerror=alert(1)>"
        accepted = activity.AskActivity(OWNER, self.video["id"], question=question, snapshot_time_ms=30000)
        accepted.finish()
        query = "?" + urlencode({"type": "ai", "owner": OWNER, "q": "_100%"})
        status, result = self.api("GET", "/api/admin/activity" + query)
        self.assertEqual(status, 200, result)
        self.assertEqual((result["total"], result["items"][0]["question"], result["items"][0]["snapshot_time_ms"]), (1, question, 30000))
        status, _, body = self.raw_request("GET", "/api/admin/export/activity" + query)
        self.assertEqual(status, 200)
        exported = list(csv.DictReader(io.StringIO(body.decode("utf-8-sig"))))
        self.assertEqual(exported[0]["question"], "'" + question)
        self.assertEqual(self.api("GET", "/api/admin/activity?type=ai&q=_100X")[1]["total"], 0)
        for email in (OWNER, None):
            self.assertNotEqual(self.api("GET", "/api/admin/activity" + query, email=email)[0], 200)
