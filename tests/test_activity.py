"""Playback telemetry and the full-administrator-only 90-day activity feed."""
import csv
import io
import json
import os
import uuid
from datetime import datetime, timedelta, timezone
from unittest import mock

from vidora import activity, admin, auth, login_activity, migrations, sharing, store, usage

from .test_admin import ADMIN, OTHER, OWNER, AdminApiTestCase, AdminStoreTestCase


BROWSER = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Chrome/120.0 Safari/537.36"
PROVIDER = {"api_key": "test-provider-key", "service_id": "activity-provider", "service_name": "測試供應商", "model": "activity-model"}


def video_for(owner=OWNER, title="觀看測試影片"):
    video = store.create_video(title, owner=owner)
    store.replace_media(video["id"], "video.mp4", owner + "/video.mp4", "video/mp4")
    store.update_video(video["id"], {"duration_ms": 120000}, owner=owner)
    return store.get_video(video["id"], owner=owner)


def event(**values):
    return {"session_id": "playback-session-0001", "event": "start", "position": 0, "duration": 120, "watch_seconds": 0, **values}


class WatchActivityStoreTests(AdminStoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = video_for()
        self.now = datetime.now(timezone.utc).replace(microsecond=0)

    def record(self, seconds=0, **values):
        with mock.patch.object(activity, "_now", return_value=self.now + timedelta(seconds=seconds)):
            return activity.record_watch(self.video["id"], OWNER, event(**values))

    def test_v40_installs_schema_and_safe_historical_ai_attribution(self):
        legacy = self.data_dir / "v39-upgrade"
        with mock.patch.multiple(store, DATA_DIR=legacy, DB_PATH=legacy / "vidora.sqlite3"):
            with mock.patch.multiple(migrations, MIGRATIONS=tuple(step for step in migrations.MIGRATIONS if step[0] <= 39), LATEST_VERSION=39):
                store.initialize()
            private = self.seed_usage()
            anonymous = self.seed_usage(operation="分享連結提問")
            personal = self.seed_usage(operation="分享連結提問")
            blocked = self.seed_usage(operation="分享連結提問", status="blocked")
            with store.connect() as db:
                self.assertEqual(migrations.current_version(db), 39)
                for usage_id, scope in ((anonymous, "anonymous"), (personal, "personal")):
                    db.execute("INSERT INTO share_ai_requests(share_id, request_hash, scope, owner, month, usage_id, created_at) "
                               "VALUES ('legacy-share', ?, ?, ?, '2026-10', ?, ?)",
                               (usage_id, scope, OWNER, usage_id, store._now()))
            store.initialize()
            with store.connect() as db:
                self.assertEqual(migrations.current_version(db), migrations.LATEST_VERSION)
                self.assertIsNotNone(db.execute("SELECT name FROM sqlite_master WHERE name = 'video_watch_activity'").fetchone())
            rows = {item["id"]: item for item in activity.list_records(ADMIN, {"type": "ai"})["items"]}
            self.assertEqual(rows[private]["owner"], OWNER)
            self.assertEqual(rows[anonymous]["owner"], "anonymous")
            self.assertEqual(rows[personal]["owner"], "unknown")
            self.assertEqual(rows[blocked]["owner"], "unknown")
            self.assertEqual(rows[personal]["share_id"], "legacy-share")

    def test_heartbeats_upsert_and_throttle_without_double_counting(self):
        self.assertTrue(self.record()["recorded"])
        self.assertTrue(self.record(1, event="heartbeat", position=1, watch_seconds=1)["throttled"])
        self.assertTrue(self.record(30, event="heartbeat", position=45, watch_seconds=30)["recorded"])
        self.assertTrue(self.record(31, event="heartbeat", position=46, watch_seconds=31)["throttled"])
        rows = self.db_rows("SELECT * FROM video_watch_activity")
        self.assertEqual(len(rows), 1)
        self.assertEqual((rows[0]["position"], rows[0]["watch_seconds"]), (45, 30))
        item = activity.list_records(ADMIN, {"type": "watch"})["items"][0]
        self.assertEqual((item["owner"], item["video_title"], item["progress"]), (OWNER, self.video["title"], 37.5))
        for field in ("scope_key", "session_key", "user_agent", "ip_address"):
            self.assertNotIn(field, item)

    def test_pause_resume_and_end_exclude_paused_time_and_end_is_idempotent(self):
        self.record()
        self.record(30, event="pause", position=30, watch_seconds=30)
        self.assert_admin_error(409, self.record, 40, event="heartbeat", position=40, watch_seconds=30)
        self.assert_admin_error(400, self.record, 45, event="start", position=30, watch_seconds=40)
        self.record(60, event="start", position=30, watch_seconds=30)
        self.record(90, event="ended", position=120, watch_seconds=60)
        self.assertTrue(self.record(91, event="ended", position=120, watch_seconds=60)["throttled"])
        self.assert_admin_error(409, self.record, 100, event="start", watch_seconds=60)
        row = self.db_rows("SELECT status, watch_seconds FROM video_watch_activity")[0]
        self.assertEqual(row, {"status": "ended", "watch_seconds": 60.0})

    def test_watch_counts_cannot_run_ahead_of_wall_time_or_move_backwards(self):
        self.record()
        self.assert_admin_error(400, self.record, 10, event="heartbeat", watch_seconds=100)
        self.record(30, event="heartbeat", watch_seconds=30)
        self.assert_admin_error(400, self.record, 40, event="heartbeat", watch_seconds=20)
        self.assert_admin_error(409, self.record, 86401, event="start", watch_seconds=30)
        self.assertEqual(self.db_rows("SELECT watch_seconds FROM video_watch_activity")[0]["watch_seconds"], 30)

    def test_rapid_state_changes_cannot_repeatedly_spend_clock_tolerance(self):
        self.record()
        self.record(1, event="pause", watch_seconds=5)
        self.record(1, event="start", watch_seconds=5)
        self.assert_admin_error(400, self.record, 1, event="pause", watch_seconds=10)
        self.assertEqual(self.db_rows("SELECT watch_seconds FROM video_watch_activity")[0]["watch_seconds"], 5)

    def test_invented_heartbeats_and_durations_are_rejected(self):
        for values, code in (({"event": "heartbeat"}, 409), ({"watch_seconds": 10}, 409),
                             ({"duration": 999}, 400), ({"position": 125}, 400)):
            with self.subTest(values=values):
                self.assert_admin_error(code, self.record, **values)
        self.assertEqual(self.db_rows("SELECT * FROM video_watch_activity"), [])

    def test_new_session_bursts_are_bounded(self):
        for index in range(20):
            self.record(session_id=f"playback-session-{index:04d}")
        self.assert_admin_error(429, self.record, session_id="playback-session-overflow")
        self.assertTrue(self.record(61, session_id="playback-session-later")["recorded"])

    def test_same_client_identifier_is_isolated_between_users(self):
        other = video_for(OTHER)
        self.record()
        activity.record_watch(other["id"], OTHER, event())
        rows = self.db_rows("SELECT owner FROM video_watch_activity")
        self.assertEqual({row["owner"] for row in rows}, {OWNER, OTHER})

    def test_operational_ai_billing_is_separate_from_activity_viewer(self):
        share = sharing.create_share(self.video["id"], OWNER, {"allow_ai": True, "ai_anonymous_limit": 3})
        for viewer, anonymous in (("", True), (OTHER, False)):
            with usage.context(viewer, "分享連結提問", self.video["id"], share_id=share["id"],
                               request_id="request-" + uuid.uuid4().hex, anonymous=anonymous):
                result = usage.call(PROVIDER, "chat", lambda: {"usage": {"prompt_tokens": 8, "completion_tokens": 4},
                                                            "answer": "this answer is not activity metadata"})
                self.assertIsInstance(result, dict)
        items = activity.list_records(ADMIN, {"type": "ai"})["items"]
        self.assertEqual({item["owner"] for item in items}, {"anonymous", OTHER})
        self.assertEqual({item["total_tokens"] for item in items}, {12})
        self.assertEqual({item["share_id"] for item in items}, {share["id"]})
        self.assertEqual({item["owner"] for item in self.db_rows("SELECT owner FROM ai_cost_ledger")}, {OWNER})
        self.assertEqual(self.db_rows("SELECT owner, requests FROM ai_monthly_usage"), [{"owner": OTHER, "requests": 1}])
        text = json.dumps(items)
        for private in ("this answer", "error", "request_hash", "api_key"):
            self.assertNotIn(private, text)

    def test_ai_errors_and_blocked_calls_keep_actor_attribution_without_content(self):
        share = sharing.create_share(self.video["id"], OWNER, {"allow_ai": True})
        with usage.context(OWNER, "ask", self.video["id"]):
            usage.call(PROVIDER, "chat", lambda: {})
        with usage.context(OTHER, "分享連結提問", self.video["id"], share_id=share["id"], request_id="errored-request-01"):
            with self.assertRaises(RuntimeError):
                usage.call(PROVIDER, "chat", mock.Mock(side_effect=RuntimeError("private-prompt-and-provider-content")))
        callback = mock.Mock()
        with usage.context(OTHER, "分享連結提問", self.video["id"], share_id=share["id"], request_id="blocked-request-01"):
            self.assert_admin_error(503, usage.call, {**PROVIDER, "api_key": ""}, "chat", callback)
        callback.assert_not_called()
        rows = activity.list_records(ADMIN, {"type": "ai"})["items"]
        self.assertEqual({row["status"] for row in rows}, {"success", "error", "blocked"})
        self.assertEqual({row["owner"] for row in rows if row["status"] != "success"}, {OTHER})
        self.assertTrue(all(row["total_tokens"] is None for row in rows))
        self.assertNotIn("private-prompt-and-provider-content", json.dumps(self.db_rows("SELECT * FROM ai_usage")))
        self.assertTrue(all("error" not in row for row in rows))

    def test_pruning_removes_only_old_events_and_preserves_accounting_and_idempotency(self):
        old = self.now - timedelta(days=91)
        boundary = self.now - timedelta(days=90)
        with mock.patch.object(activity, "_now", return_value=old):
            activity.record_watch(self.video["id"], OWNER, event(session_id="old-watch-session"))
        with mock.patch.object(activity, "_now", return_value=boundary):
            activity.record_watch(self.video["id"], OWNER, event(session_id="boundary-watch-session"))
        login_activity.record_success(OWNER, geo={}, now=old)
        self.seed_usage(created_at=old.isoformat(), status="running", finished_at=None)
        kept = self.seed_usage(created_at=boundary.isoformat())
        with usage.context(OWNER, "ask", self.video["id"]):
            usage.call(PROVIDER, "chat", lambda: {"usage": {"prompt_tokens": 10, "completion_tokens": 5}})
        with store.connect() as db:
            db.execute("UPDATE admin_settings SET usage_days=3650, last_cleanup_at=? WHERE id=1", (store._now(),))
            db.execute("INSERT INTO share_ai_requests VALUES ('old-share', 'request-hash', 'personal', ?, '2026-01', 'old-id', ?, 0)",
                       (OWNER, old.isoformat()))
            before = {table: [tuple(row) for row in db.execute("SELECT * FROM " + table)]
                      for table in ("ai_monthly_usage", "ai_cost_ledger", "ai_cost_monthly", "share_ai_requests")}
        with mock.patch.object(activity, "_now", return_value=self.now):
            items = activity.list_records(ADMIN, {})["items"]
            self.assertEqual({item["type"] for item in items}, {"watch", "ai"})
            self.assertEqual(activity.prune(), {"watch": 1, "ai": 1})
        self.assertEqual(login_activity.prune(), 1)
        self.assertIn(kept, {row["id"] for row in self.db_rows("SELECT id FROM ai_activity")})
        self.assertEqual(len(self.db_rows("SELECT id FROM ai_usage")), 3, "Activity pruning must not shorten report retention")
        self.assertEqual(len(self.db_rows("SELECT id FROM video_watch_activity")), 1)
        with store.connect() as db:
            for table, rows in before.items():
                self.assertEqual([tuple(row) for row in db.execute("SELECT * FROM " + table)], rows, table)

    def test_maintenance_prunes_even_when_operational_cleanup_was_recent(self):
        self.record()
        old = (self.now - timedelta(days=91)).isoformat()
        with store.connect() as db:
            db.execute("UPDATE video_watch_activity SET created_at=?", (old,))
            db.execute("UPDATE admin_settings SET last_cleanup_at=?, usage_days=3650 WHERE id=1", (store._now(),))
        self.seed_usage(created_at=old)
        with mock.patch("vidora.alerts.tick"), mock.patch("vidora.backups.tick"):
            admin.maintenance_tick()
        self.assertEqual(self.db_rows("SELECT id FROM video_watch_activity"), [])
        self.assertEqual(self.db_rows("SELECT id FROM ai_activity"), [])
        self.assertEqual(len(self.db_rows("SELECT id FROM ai_usage")), 1)


class AIActivityRetentionTests(AdminStoreTestCase):
    def setUp(self):
        super().setUp()
        self.now = datetime.now(timezone.utc).replace(microsecond=0)

    def test_seven_day_reports_keep_private_signed_and_anonymous_activity_for_ninety_days(self):
        video = video_for()
        share = sharing.create_share(video["id"], OWNER, {"allow_ai": True, "ai_anonymous_limit": 3})
        old = (self.now - timedelta(days=30)).isoformat()
        contexts = ((OWNER, "", False), (OTHER, share["id"], False), ("", share["id"], True))
        with mock.patch.object(store, "_now", return_value=old):
            for viewer, share_id, anonymous in contexts:
                with usage.context(viewer, "分享連結提問" if share_id else "ask", video["id"], share_id=share_id,
                                   request_id="retention-" + uuid.uuid4().hex, anonymous=anonymous):
                    usage.call(PROVIDER, "chat", lambda: {"usage": {"prompt_tokens": 8, "completion_tokens": 4}})
        durable = ("ai_monthly_usage", "ai_cost_ledger", "ai_cost_monthly", "share_ai_requests", "video_shares")
        before = {table: self.db_rows("SELECT * FROM " + table) for table in durable}
        admin.save_retention(ADMIN, {"usage_days": 7})
        self.assertEqual(admin.cleanup(ADMIN)["deleted"]["usage"], 3)
        self.assertEqual(self.db_rows("SELECT id FROM ai_usage"), [])
        with mock.patch.object(activity, "_now", return_value=self.now):
            self.assertEqual(activity.prune()["ai"], 0)
            result = activity.list_records(ADMIN, {"type": "ai"})
            self.assertEqual(result["total"], 3)
            self.assertEqual({row["owner"] for row in result["items"]}, {OWNER, OTHER, "anonymous"})
            self.assertTrue(all(row["status"] == "success" and row["total_tokens"] == 12 for row in result["items"]))
        for table in durable:
            self.assertEqual(self.db_rows("SELECT * FROM " + table), before[table], table)
        with mock.patch.object(activity, "_now", return_value=self.now + timedelta(days=61)):
            self.assertEqual(activity.list_records(ADMIN, {"type": "ai"})["total"], 0)
            self.assertEqual(activity.prune()["ai"], 3)
        self.assertEqual(self.db_rows("SELECT id FROM ai_activity"), [])
        for table in durable:
            self.assertEqual(self.db_rows("SELECT * FROM " + table), before[table], table)

    def test_longer_report_policy_survives_activity_expiry_and_later_report_cleanup(self):
        old = (self.now - timedelta(days=120)).isoformat()
        identifier = self.seed_usage(created_at=old, finished_at=old)
        admin.save_retention(ADMIN, {"usage_days": 3650})
        self.assertEqual(admin.cleanup(ADMIN)["deleted"]["usage"], 0)
        with mock.patch.object(activity, "_now", return_value=self.now):
            self.assertEqual(activity.list_records(ADMIN, {"type": "ai"})["total"], 0)
            self.assertEqual(activity.prune(), {"watch": 0, "ai": 1})
            self.assertEqual(activity.prune(), {"watch": 0, "ai": 0})
        self.assertEqual(self.db_rows("SELECT id FROM ai_usage"), [{"id": identifier}])
        admin.save_retention(ADMIN, {"usage_days": 7})
        self.assertEqual(admin.cleanup(ADMIN)["deleted"]["usage"], 1)
        self.assertEqual(self.db_rows("SELECT id FROM ai_activity"), [])

    def test_v41_backfills_recent_v40_records_without_billing_owner_confusion(self):
        legacy = self.data_dir / "v40-retention-upgrade"
        with mock.patch.multiple(store, DATA_DIR=legacy, DB_PATH=legacy / "vidora.sqlite3"):
            with mock.patch.multiple(migrations, MIGRATIONS=tuple(step for step in migrations.MIGRATIONS if step[0] <= 40), LATEST_VERSION=40):
                store.initialize()
            recent = (self.now - timedelta(days=30)).isoformat()
            private = self.seed_usage(created_at=recent)
            signed = self.seed_usage(created_at=recent, owner=OWNER, activity_actor=OTHER,
                                     activity_share_id="legacy-share", activity_viewer_type="account")
            anonymous = self.seed_usage(created_at=recent, owner=OWNER, activity_actor="",
                                        activity_share_id="legacy-share", activity_viewer_type="anonymous")
            unknown = self.seed_usage(created_at=recent, owner=OWNER, activity_actor="",
                                      activity_share_id="legacy-share", activity_viewer_type="unknown")
            expired = self.seed_usage(created_at=(self.now - timedelta(days=91)).isoformat())
            store.initialize()
            with store.connect() as db:
                self.assertEqual(migrations.current_version(db), migrations.LATEST_VERSION)
                db.execute("DELETE FROM ai_usage")
            rows = {row["id"]: row for row in activity.list_records(ADMIN, {"type": "ai"})["items"]}
            self.assertEqual(set(rows), {private, signed, anonymous, unknown})
            self.assertEqual({key: row["owner"] for key, row in rows.items()},
                             {private: OWNER, signed: OTHER, anonymous: "anonymous", unknown: "unknown"})
            self.assertNotIn(expired, {row["id"] for row in self.db_rows("SELECT id FROM ai_activity")})
            columns = set(self.db_rows("SELECT * FROM ai_activity")[0])
            self.assertFalse(columns & {"error", "job_id", "service_id", "request_hash", "prompt", "answer"})

    def test_finalization_updates_activity_even_if_report_cleanup_removed_the_running_call(self):
        admin.save_retention(ADMIN, {"usage_days": 7})
        for failing in (False, True):
            clock = [(self.now - timedelta(days=8)).isoformat()]

            def provider():
                clock[0] = self.now.isoformat()
                self.assertEqual(admin.cleanup(ADMIN)["deleted"]["usage"], 1)
                if failing:
                    raise RuntimeError("private-provider-response")
                return {"usage": {"prompt_tokens": 8, "completion_tokens": 4}}

            with mock.patch.object(store, "_now", side_effect=lambda: clock[0]), usage.context(OWNER, "ask"):
                if failing:
                    with self.assertRaises(RuntimeError):
                        usage.call(PROVIDER, "chat", provider)
                else:
                    usage.call(PROVIDER, "chat", provider)
        self.assertEqual(self.db_rows("SELECT id FROM ai_usage"), [])
        rows = activity.list_records(ADMIN, {"type": "ai"})["items"]
        self.assertEqual({row["status"] for row in rows}, {"success", "error"})
        self.assertEqual({row["updated_at"] for row in rows}, {self.now.isoformat()})
        completed = next(row for row in rows if row["status"] == "success")
        self.assertEqual(completed["total_tokens"], 12)
        self.assertEqual(self.db_rows("SELECT requests FROM ai_monthly_usage"), [{"requests": 2}])
        self.assertEqual(len(self.db_rows("SELECT usage_id FROM ai_cost_ledger")), 2)
        self.assertNotIn("private-provider-response", json.dumps(self.db_rows("SELECT * FROM ai_activity")))

    def test_activity_metadata_updates_and_rollback_are_atomic_with_usage(self):
        identifier = self.seed_usage(status="running", finished_at=None)
        with self.assertRaises(RuntimeError):
            with store.connect() as db:
                db.execute("UPDATE ai_usage SET status='success', input_tokens=8, output_tokens=4 WHERE id=?", (identifier,))
                self.assertEqual(db.execute("SELECT status FROM ai_activity WHERE id=?", (identifier,)).fetchone()[0], "success")
                raise RuntimeError("abort usage transaction")
        self.assertEqual(self.db_rows("SELECT status FROM ai_activity"), [{"status": "running"}])
        with store.connect() as db:
            db.execute("UPDATE ai_usage SET status='blocked' WHERE id=?", (identifier,))
            db.execute("UPDATE ai_usage SET status='success', input_tokens=8, output_tokens=4 WHERE id=?", (identifier,))
        rows = activity.list_records(ADMIN, {"type": "ai"})["items"]
        self.assertEqual(len(rows), 1)
        self.assertEqual((rows[0]["status"], rows[0]["total_tokens"]), ("success", 12))


class WatchActivityApiTests(AdminApiTestCase):
    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, {"VIDORA_AUTH_ALLOWED_EMAILS": OWNER + "," + OTHER})
        patcher.start()
        self.addCleanup(patcher.stop)
        self.video = video_for()
        self.path = f"/api/videos/{self.video['id']}/watch"

    def share(self, **values):
        created = sharing.create_share(self.video["id"], OWNER, values)
        token = created["path"].split("/")[2]
        opened = sharing.open_view(token, {}, "127.0.0.1")
        return created, token, {"Cookie": sharing.VIEW_COOKIE + "=" + opened["session"]}

    def test_watch_requires_owner_authentication_and_same_origin(self):
        for email, expected in ((None, 401), (OTHER, 404), (ADMIN, 404), (OWNER, 200)):
            with self.subTest(email=email):
                status, body = self.api("POST", self.path, event(), email=email)
                self.assertEqual(status, expected, body)
        status, _ = self.api("POST", self.path, event(session_id="cross-site-session"), email=OWNER,
                             headers={"Origin": "https://attacker.example"})
        self.assertEqual(status, 403)
        self.assertEqual(len(self.db_rows("SELECT * FROM video_watch_activity")), 1)

    def test_watch_without_login_in_local_mode_is_not_attributed_to_local_owner(self):
        with mock.patch.dict(os.environ, {"VIDORA_GOOGLE_CLIENT_ID": ""}):
            self.assertEqual(self.api("POST", self.path, event(), email=None)[0], 401)
        self.assertEqual(self.db_rows("SELECT id FROM video_watch_activity"), [])

    def test_malformed_or_unbounded_events_never_create_records(self):
        invalid = [{}, {**event(), "owner": OTHER}, event(session_id="bad"), event(session_id=[]),
                   event(event="view"), event(event=[]), event(position=-1), event(position=True),
                   event(position="1"), event(position=float("nan")), event(duration=float("inf")),
                   event(duration=0), event(watch_seconds=-1), event(watch_seconds=86401),
                   event(watch_seconds=10**400), event(position=1000), event(duration=604801)]
        for payload in invalid:
            with self.subTest(payload=repr(payload)[:120]):
                self.assertEqual(self.api("POST", self.path, payload, email=OWNER)[0], 400)
        self.assertEqual(self.api("POST", self.path, event(), email=OWNER,
                                  headers={"Content-Type": "text/plain"})[0], 415)
        self.assertEqual(self.raw_request("POST", self.path, email=OWNER, raw=b"not-json")[0], 400)
        self.assertEqual(self.raw_request("POST", self.path, email=OWNER, raw=b" " * 4097)[0], 400)
        self.assertEqual(self.db_rows("SELECT id FROM video_watch_activity"), [])

    def test_media_and_page_requests_are_not_playback_activity(self):
        self.storage.objects[self.video["media_key"]] = b"video-bytes"
        self.assertEqual(self.raw_request("GET", f"/api/videos/{self.video['id']}", email=OWNER)[0], 200)
        self.assertEqual(self.raw_request("GET", f"/media/{self.video['id']}", email=OWNER)[0], 200)
        self.assertEqual(self.db_rows("SELECT id FROM video_watch_activity"), [])

    def test_authorized_share_views_always_expose_the_selected_video_id_for_tracking(self):
        folder = store.create_folder("分享資料夾", owner=OWNER)
        store.move_videos([self.video["id"]], folder["id"], owner=OWNER)
        for folder_mode in (False, True):
            for subtitles in (False, True):
                with self.subTest(folder=folder_mode, subtitles=subtitles):
                    settings = {"subtitles_enabled": subtitles}
                    if folder_mode:
                        settings["video_ids"] = [self.video["id"]]
                    created = sharing.create_share(
                        None if folder_mode else self.video["id"], OWNER, settings,
                        **({"folder_id": folder["id"]} if folder_mode else {}),
                    )
                    status, headers, body = self.raw_request("POST", created["path"] + "open", {}, email=None)
                    self.assertEqual(status, 200, body)
                    grant = {"Cookie": headers["Set-Cookie"].split(";", 1)[0]}
                    result = json.loads(body)
                    if folder_mode:
                        status, result = self.api("GET", created["path"] + f"videos/{self.video['id']}",
                                                  email=None, headers=grant)
                        self.assertEqual(status, 200, result)
                    self.assertEqual(result["view"].get("id"), self.video["id"])
                    self.assertEqual(result["view"]["captions"]["enabled"], subtitles)
        self.assertEqual(self.db_rows("SELECT id FROM video_watch_activity"), [])

    def test_share_events_require_a_current_grant_and_never_label_anonymous_as_owner(self):
        created, token, headers = self.share()
        path = created["path"] + "watch"
        self.assertEqual(self.api("POST", path, event(), email=None)[0], 401)
        self.assertEqual(self.api("POST", path, event(), email=None, headers=headers)[0], 200)
        status, result = self.api("GET", "/api/admin/activity?type=watch")
        self.assertEqual(status, 200, result)
        self.assertEqual((result["items"][0]["owner"], result["items"][0]["viewer_type"]), ("anonymous", "anonymous"))
        self.assertNotIn(token, json.dumps(result))
        self.assertNotIn(headers["Cookie"].split("=", 1)[1], json.dumps(self.db_rows("SELECT * FROM video_watch_activity")))
        sharing.revoke_share(self.video["id"], created["id"], OWNER)
        self.assertEqual(self.api("POST", path, event(event="heartbeat"), email=None, headers=headers)[0], 410)
        self.assertEqual(len(self.db_rows("SELECT * FROM video_watch_activity")), 1)

    def test_share_payloads_obey_validation_and_same_origin_and_preserve_error_statuses(self):
        created, _token, headers = self.share()
        path = created["path"] + "watch"
        for payload, expected in (({**event(), "owner": OWNER}, 400), (event(event="heartbeat"), 409)):
            self.assertEqual(self.api("POST", path, payload, email=None, headers=headers)[0], expected)
        cross_origin = {**headers, "Origin": "https://attacker.example"}
        self.assertEqual(self.api("POST", path, event(), email=None, headers=cross_origin)[0], 403)
        wrong_type = {**headers, "Content-Type": "text/plain"}
        self.assertEqual(self.api("POST", path, event(), email=None, headers=wrong_type)[0], 415)
        self.assertEqual(self.db_rows("SELECT id FROM video_watch_activity"), [])

    def test_signed_in_share_viewer_and_verified_recipient_are_actual_viewers(self):
        created, _token, headers = self.share()
        credential = auth.create_session(OTHER, "actual-viewer")
        headers["Cookie"] += "; " + auth.COOKIE_NAME + "=" + credential
        self.assertEqual(self.api("POST", created["path"] + "watch", event(), email=None, headers=headers)[0], 200)
        second, _token, other_headers = self.share()
        with store.connect() as db:
            db.execute("UPDATE share_views SET viewer_email=? WHERE share_id=?", ("verified@example.net", second["id"]))
        other_headers["Cookie"] += "; " + auth.COOKIE_NAME + "=" + credential
        self.assertEqual(self.api("POST", second["path"] + "watch", event(), email=None, headers=other_headers)[0], 200)
        rows = self.db_rows("SELECT owner FROM video_watch_activity")
        self.assertEqual({row["owner"] for row in rows}, {OTHER, "verified@example.net"})

    def test_expired_grants_and_changed_sources_are_denied(self):
        created, _token, headers = self.share()
        with store.connect() as db:
            db.execute("UPDATE share_views SET expires_at=0 WHERE share_id=?", (created["id"],))
        self.assertEqual(self.api("POST", created["path"] + "watch", event(), email=None, headers=headers)[0], 401)
        second, _token, other_headers = self.share()
        store.replace_media(self.video["id"], "changed.mp4", "changed.mp4", "video/mp4")
        self.assertEqual(self.api("POST", second["path"] + "watch", event(), email=None, headers=other_headers)[0], 410)
        self.assertEqual(self.db_rows("SELECT id FROM video_watch_activity"), [])

    def test_folder_watch_is_restricted_to_selected_active_videos(self):
        folder = store.create_folder("分享資料夾", owner=OWNER)
        store.move_videos([self.video["id"]], folder["id"], owner=OWNER)
        created = sharing.create_share(None, OWNER, {"video_ids": [self.video["id"]]}, folder_id=folder["id"])
        token = created["path"].split("/")[2]
        grant = sharing.open_view(token, {}, "127.0.0.1")
        headers = {"Cookie": sharing.VIEW_COOKIE + "=" + grant["session"]}
        selected = created["path"] + f"videos/{self.video['id']}/watch"
        outside = video_for(OTHER)
        self.assertEqual(self.api("POST", created["path"] + "watch", event(), email=None, headers=headers)[0], 404)
        self.assertEqual(self.api("POST", selected, event(), email=None, headers=headers)[0], 200)
        denied = created["path"] + f"videos/{outside['id']}/watch"
        self.assertEqual(self.api("POST", denied, event(), email=None, headers=headers)[0], 410)
        outside_folder = store.create_folder("不分享的資料夾", owner=OWNER)
        store.move_videos([self.video["id"]], outside_folder["id"], owner=OWNER)
        self.assertEqual(self.api("POST", selected, event(event="heartbeat"), email=None, headers=headers)[0], 410)
        self.assertEqual(len(self.db_rows("SELECT id FROM video_watch_activity")), 1)


class AdministratorActivityApiTests(AdminApiTestCase):
    def setUp(self):
        super().setUp()
        self.now = datetime.now(timezone.utc).replace(microsecond=0)
        self.video = video_for(title="活動搜尋 _100%")

    def seed(self):
        activity.record_watch(self.video["id"], OWNER, event())
        login_activity.record_success(OWNER, "203.0.113.10", BROWSER, geo={})
        self.seed_usage(video_id=self.video["id"], input_tokens=10, output_tokens=5, operation="活動搜尋 _100%")

    def test_feed_and_export_are_full_admin_only_including_operator_and_readonly_denials(self):
        with mock.patch.dict(os.environ, {"VIDORA_OPERATOR_EMAILS": "operator@example.com", "VIDORA_VIEWER_EMAILS": "readonly@example.com"}):
            for email, expected in ((None, 401), (OWNER, 403), ("operator@example.com", 403), ("readonly@example.com", 403), (ADMIN, 200)):
                for suffix in ("activity", "export/activity"):
                    with self.subTest(email=email, suffix=suffix):
                        self.assertEqual(self.raw_request("GET", "/api/admin/" + suffix, email=email)[0], expected)
        for email in (OWNER, "operator@example.com"):
            self.assert_admin_error(403, activity.list_records, email, {})
            self.assert_admin_error(403, activity.export_csv, email, {})
        with mock.patch.dict(os.environ, {"VIDORA_GOOGLE_CLIENT_ID": ""}):
            self.assertEqual(self.raw_request("GET", "/api/admin/activity")[0], 401)

    def test_normalized_metadata_pagination_and_privacy(self):
        self.seed()
        status, payload = self.api("GET", "/api/admin/activity?limit=2&offset=1")
        self.assertEqual(status, 200, payload)
        self.assertEqual((payload["total"], payload["limit"], payload["offset"], payload["retention_days"]), (3, 2, 1, 90))
        all_items = self.api("GET", "/api/admin/activity")[1]["items"]
        self.assertEqual({item["type"] for item in all_items}, {"watch", "login", "ai"})
        for item in all_items:
            self.assertEqual(item["owner"], OWNER)
            self.assertTrue({"id", "type", "created_at", "status", "video_id", "video_title"} <= item.keys())
        login = next(item for item in all_items if item["type"] == "login")
        self.assertEqual(login["ip_address"], "203.0.113.10")
        self.assertEqual(login["device"]["browser"], "Chrome")
        self.assertNotIn("user_agent", login)
        self.assertNotIn("_user_agent", login)
        self.assertNotIn("latitude", login)
        ai = next(item for item in all_items if item["type"] == "ai")
        self.assertEqual(ai["total_tokens"], 15)
        self.assertNotIn("error", ai)

    def test_type_user_video_literal_search_and_dates_compose_with_pagination(self):
        self.seed()
        self.seed_usage(owner=OTHER, video_id=self.video["id"], operation="活動搜尋 _100%")
        self.seed_usage(video_id="different", operation="活動搜尋 _100%")
        day = self.now.strftime("%Y-%m-%d")
        path = (f"/api/admin/activity?type=ai&owner={OWNER}&video_id={self.video['id']}"
                f"&from={day}&to={day}&q=_100%25&limit=1&offset=0")
        status, result = self.api("GET", path)
        self.assertEqual(status, 200, result)
        self.assertEqual((result["total"], len(result["items"])), (1, 1))
        self.assertEqual(result["items"][0]["video_title"], self.video["title"])
        self.assertEqual(self.api("GET", "/api/admin/activity?type=login&q=203.0.113.10")[1]["total"], 1)
        self.assertEqual(self.api("GET", "/api/admin/activity?q=literal_not_present")[1]["total"], 0)
        for query in ("type=other", "from=2026-02-30", "to=2026-1-01", "from=2026-03-02&to=2026-03-01",
                      "limit=bad", "offset=bad", "offset=999999999999999999999999999"):
            with self.subTest(query=query):
                self.assertEqual(self.api("GET", "/api/admin/activity?" + query)[0], 400)

    def test_utc_day_filter_understands_offsets_and_hides_expired_events_before_maintenance(self):
        day = self.now.replace(hour=0, minute=0, second=0)
        expected = self.seed_usage(created_at=(day + timedelta(hours=23, minutes=59)).isoformat())
        offset = self.seed_usage(created_at=(day - timedelta(hours=7)).astimezone(timezone(timedelta(hours=-8))).isoformat())
        self.seed_usage(created_at=(day + timedelta(days=1)).isoformat())
        expired = (self.now - timedelta(days=91)).isoformat()
        self.seed_usage(created_at=expired)
        login_activity.record_success(OWNER, geo={}, now=self.now - timedelta(days=91))
        with mock.patch.object(activity, "_now", return_value=self.now - timedelta(days=91)):
            activity.record_watch(self.video["id"], OWNER, event())
        with mock.patch.object(activity, "_now", return_value=self.now):
            status, result = self.api("GET", f"/api/admin/activity?from={day:%Y-%m-%d}&to={day:%Y-%m-%d}")
            self.assertEqual(status, 200, result)
            self.assertEqual({row["id"] for row in result["items"]}, {expected})
            all_rows = self.api("GET", "/api/admin/activity")[1]["items"]
            self.assertEqual({row["type"] for row in all_rows}, {"ai"})
            self.assertIn(offset, {row["id"] for row in all_rows})
            status, _, body = self.raw_request("GET", "/api/admin/export/activity")
            self.assertEqual(status, 200)
            exported = list(csv.DictReader(io.StringIO(body.decode("utf-8-sig"))))
            self.assertEqual(len(exported), 3)
        self.assertEqual(len(self.db_rows("SELECT id FROM ai_usage")), 4, "Read endpoints must not mutate retention or accounting")

    def test_ai_json_and_csv_keep_ninety_day_activity_after_seven_day_report_cleanup(self):
        created = (self.now - timedelta(days=30)).isoformat()
        identifier = self.seed_usage(created_at=created, finished_at=created, video_id=self.video["id"],
                                     operation="retained _100%", input_tokens=8, output_tokens=4)
        admin.save_retention(ADMIN, {"usage_days": 7})
        self.assertEqual(admin.cleanup(ADMIN)["deleted"]["usage"], 1)
        self.assertEqual(self.api("GET", "/api/admin/usage")[1]["total"], 0)
        day = created[:10]
        query = (f"?type=ai&owner={OWNER}&video_id={self.video['id']}&from={day}&to={day}&q=_100%25&limit=1")
        status, result = self.api("GET", "/api/admin/activity" + query)
        self.assertEqual(status, 200, result)
        self.assertEqual((result["total"], result["retention_days"]), (1, 90))
        row = result["items"][0]
        self.assertEqual((row["id"], row["video_title"], row["total_tokens"]), (identifier, self.video["title"], 12))
        status, headers, body = self.raw_request("GET", "/api/admin/export/activity" + query)
        self.assertEqual((status, headers["X-Total-Count"]), (200, "1"))
        exported = list(csv.DictReader(io.StringIO(body.decode("utf-8-sig"))))
        self.assertEqual([row["id"] for row in exported], [identifier])
        self.assertEqual(admin.cleanup(ADMIN)["deleted"]["usage"], 0)
        self.assertEqual(activity.prune()["ai"], 0)
        self.assertEqual(self.api("GET", "/api/admin/activity?type=ai")[1]["total"], 1)

    def test_longer_report_retention_does_not_extend_activity_json_or_csv(self):
        created = (self.now - timedelta(days=120)).isoformat()
        identifier = self.seed_usage(created_at=created, finished_at=created, video_id=self.video["id"])
        admin.save_retention(ADMIN, {"usage_days": 3650})
        self.assertEqual(admin.cleanup(ADMIN)["deleted"]["usage"], 0)
        self.assertEqual(self.api("GET", "/api/admin/activity?type=ai")[1]["total"], 0)
        status, headers, body = self.raw_request("GET", "/api/admin/export/activity?type=ai")
        self.assertEqual((status, headers["X-Total-Count"]), (200, "0"))
        self.assertEqual(list(csv.DictReader(io.StringIO(body.decode("utf-8-sig")))), [])
        self.assertEqual(activity.prune()["ai"], 1)
        status, result = self.api("GET", "/api/admin/usage")
        self.assertEqual(status, 200, result)
        self.assertEqual([row["id"] for row in result["items"]], [identifier])

    def test_csv_filters_ignore_page_parameters_escape_formulas_and_audit_the_export(self):
        self.seed()
        first = self.seed_usage(operation="=HYPERLINK(\"malicious\")", video_id=self.video["id"])
        second = self.seed_usage(operation="=second", video_id=self.video["id"])
        status, headers, body = self.raw_request("GET", "/api/admin/export/activity?type=ai&q=%3D&limit=1&offset=99")
        self.assertEqual(status, 200)
        self.assertTrue(headers["Content-Type"].startswith("text/csv"))
        self.assertEqual(headers["Cache-Control"], "no-store")
        self.assertEqual(headers["X-Total-Count"], "2")
        rows = list(csv.DictReader(io.StringIO(body.decode("utf-8-sig"))))
        self.assertEqual({row["id"] for row in rows}, {first, second})
        self.assertTrue(all(row["operation"].startswith("'=") for row in rows))
        self.assertNotIn("_user_agent", rows[0])
        self.assertEqual(self.db_rows("SELECT target FROM admin_audit WHERE action='logs.export'"), [{"target": "activity"}])
