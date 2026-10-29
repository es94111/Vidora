"""Inference attribution, quota reservations and worker/request integration."""
import io
import json
from vidora.database import sqlite3
import threading
import unittest
import urllib.error
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
from datetime import datetime, timedelta, timezone
from unittest import mock

from vidora import admin, ai, jobs, store, usage

from .test_admin import ADMIN, OTHER, OWNER, PROVIDER_ENV, AdminApiTestCase, AdminStoreTestCase


PROVIDER = {
    "api_key": "mock-provider-key-0123456789", "base_url": "https://provider.example/v1",
    "model": "mock-model", "service_id": "service-one", "service_name": "測試供應商",
}


def completion(content="測試回答", **extra):
    return {"choices": [{"message": {"content": content}}], **extra}


class UsageTestCase(AdminStoreTestCase):
    def records(self):
        return self.db_rows("SELECT * FROM ai_usage ORDER BY rowid")

    def set_limit(self, limit, owner=OWNER):
        admin.sync_users()
        if owner not in {ADMIN, OWNER}:
            return admin.save_user(ADMIN, {"email": owner, "monthly_limit": limit})
        return admin.save_user(ADMIN, {"monthly_limit": limit}, owner)

    def charged(self, owner=OWNER, month=None):
        month = month or datetime.now(timezone.utc).strftime("%Y-%m")
        rows = self.db_rows("SELECT requests FROM ai_monthly_usage WHERE owner = ? AND month = ?", (owner, month))
        return rows[0]["requests"] if rows else 0

    def infer(self, callback=None, owner=OWNER, kind="chat", provider=None):
        with usage.context(owner, "ask", "video-one", "job-one"):
            return usage.call(provider or PROVIDER, kind, callback or (lambda: "answer"))


class UsageAttributionTests(UsageTestCase):
    def test_success_records_owner_service_video_job_tokens_and_duration_without_prompt_content(self):
        private_prompt = "private user prompt that must not be logged"
        response = {"answer": private_prompt, "usage": {"prompt_tokens": 17, "completion_tokens": 9}}
        with mock.patch.object(usage.time, "monotonic", side_effect=[100.0, 100.125]):
            self.assertIs(self.infer(lambda: response), response)
        rows = self.records()
        self.assertEqual(len(rows), 1)
        row = rows[0]
        expected = {"owner": OWNER, "operation": "ask", "video_id": "video-one", "job_id": "job-one",
                    "service_id": "service-one", "service_name": "測試供應商", "model": "mock-model", "kind": "chat",
                    "status": "success", "input_tokens": 17, "output_tokens": 9, "duration_ms": 125, "error": ""}
        for name, value in expected.items():
            self.assertEqual(row[name], value, name)
        self.assertTrue(row["finished_at"])
        self.assertEqual(self.charged(), 1)
        self.assertEqual(self.db_rows("SELECT * FROM service_errors"), [])
        self.assertNotIn(private_prompt, json.dumps(row))
        self.assertNotIn(PROVIDER["api_key"], json.dumps(row))

    def test_usage_is_running_and_charged_before_callback_and_finishes_afterward(self):
        def callback():
            row = self.records()[0]
            self.assertEqual(row["status"], "running")
            self.assertIsNone(row["finished_at"])
            self.assertEqual(self.charged(), 1)
            return "done"
        self.assertEqual(self.infer(callback), "done")
        self.assertEqual(self.records()[0]["status"], "success")

    def test_failed_inference_is_charged_and_records_only_sanitized_error_metadata(self):
        private = "private request, transcript and provider response"
        error = RuntimeError(private)
        with self.assertRaises(RuntimeError) as caught:
            self.infer(mock.Mock(side_effect=error))
        self.assertIs(caught.exception, error)
        row = self.records()[0]
        self.assertEqual(row["status"], "error")
        self.assertTrue(row["finished_at"])
        self.assertEqual(self.charged(), 1)
        errors = self.db_rows("SELECT * FROM service_errors")
        self.assertEqual(len(errors), 1)
        self.assertEqual((errors[0]["owner"], errors[0]["source"], errors[0]["operation"]), (OWNER, "ai", "ask"))
        self.assertEqual((errors[0]["service_id"], errors[0]["video_id"], errors[0]["job_id"]), ("service-one", "video-one", "job-one"))
        self.assertIn("RuntimeError", row["error"])
        self.assertNotIn(private, json.dumps([row, errors]))

    def test_wrapped_http_failure_records_status_but_never_response_body_url_or_credentials(self):
        provider_body = io.BytesIO(b"private-provider-response-body")
        http_error = urllib.error.HTTPError("https://provider.example/v1?token=private-url-token", 401,
                                           "private-status-message", {}, provider_body)
        self.addCleanup(http_error.close)

        def fail():
            try:
                raise http_error
            except urllib.error.HTTPError as cause:
                raise RuntimeError("private-wrapper-message") from cause

        with self.assertRaises(RuntimeError):
            self.infer(fail)
        record = self.records()[0]
        self.assertIn("401", record["error"])
        self.assertEqual(record["status"], "error")
        exported = json.dumps([record, self.db_rows("SELECT * FROM service_errors")])
        for private in ("private-provider-response-body", "private-url-token", "private-status-message", "private-wrapper-message"):
            self.assertNotIn(private, exported)
        self.assertEqual(self.charged(), 1)

    def test_nested_contexts_restore_owner_operation_and_tokens_after_inner_inference(self):
        def outer():
            usage.capture_tokens({"usage": {"input_tokens": 7, "output_tokens": 3}})
            with usage.context(OTHER, "translate", "video-two", "job-two"):
                usage.call(PROVIDER, "transcription", lambda: {"usage": {"input_tokens": 22, "output_tokens": 11}})
            return "outer answer"
        self.infer(outer)
        outer_row, inner_row = self.records()
        self.assertEqual((outer_row["owner"], outer_row["operation"], outer_row["input_tokens"], outer_row["output_tokens"]), (OWNER, "ask", 7, 3))
        self.assertEqual((inner_row["owner"], inner_row["operation"], inner_row["video_id"], inner_row["job_id"]), (OTHER, "translate", "video-two", "job-two"))
        self.assertEqual((inner_row["input_tokens"], inner_row["output_tokens"]), (22, 11))
        self.assertEqual(self.charged(OWNER), 1)
        self.assertEqual(self.charged(OTHER), 1)
        self.assertEqual(usage.call(PROVIDER, "chat", lambda: "outside context"), "outside context")
        self.assertEqual(len(self.records()), 2)

    def test_context_resets_even_after_exception_and_outside_context_keeps_legacy_behavior(self):
        with self.assertRaisesRegex(RuntimeError, "original"):
            self.infer(lambda: (_ for _ in ()).throw(RuntimeError("original")))
        count = len(self.records())
        callback = mock.Mock(return_value="unattributed")
        self.assertEqual(usage.call({"model": "legacy-model"}, "chat", callback), "unattributed")
        callback.assert_called_once_with()
        self.assertEqual(len(self.records()), count)

    def test_default_operation_and_environment_service_identity_are_recorded(self):
        provider = {name: PROVIDER[name] for name in ("api_key", "model", "base_url")}
        with usage.context(OWNER):
            usage.call(provider, "transcription", lambda: {})
        row = self.records()[0]
        self.assertEqual(row["service_id"], "env-transcription")
        self.assertEqual(row["operation"], "transcription")
        self.assertEqual((row["video_id"], row["job_id"]), ("", ""))
        self.assertIsNone(row["input_tokens"])
        self.assertIsNone(row["output_tokens"])

    def test_token_metadata_variants_and_invalid_values(self):
        responses = [
            ({"usage": {"prompt_tokens": 12, "completion_tokens": 5}}, (12, 5)),
            ({"usage": {"input_tokens": 9, "output_tokens": 4}}, (9, 4)),
            ({"usage_metadata": {"promptTokenCount": 8, "candidatesTokenCount": 3}}, (8, 3)),
            ({"usageMetadata": {"promptTokenCount": 7, "candidatesTokenCount": 2}}, (7, 2)),
            ({"usage": {"total_input_tokens": 6, "total_output_tokens": 1}}, (6, 1)),
            ({"usage": {"prompt_tokens": 0, "completion_tokens": 0}}, (0, 0)),
            ({"usage": {"prompt_tokens": -1, "completion_tokens": True}}, (None, None)),
            ({"usage": {"prompt_tokens": "8", "completion_tokens": 4.5}}, (None, None)),
            ({"usage": [1, 2]}, (None, None)), ({"usage": None}, (None, None)),
        ]
        for response, expected in responses:
            with self.subTest(response=response):
                self.infer(lambda response=response: response)
                row = self.records()[-1]
                self.assertEqual((row["input_tokens"], row["output_tokens"]), expected)

    def test_absent_metadata_in_normalized_result_does_not_erase_captured_provider_tokens(self):
        def callback():
            usage.capture_tokens({"usage": {"total_input_tokens": 31, "total_output_tokens": 13}})
            return {"text": "normalized transcript", "segments": []}
        self.infer(callback)
        row = self.records()[0]
        self.assertEqual((row["input_tokens"], row["output_tokens"]), (31, 13))
        self.infer(lambda: {})
        following = self.records()[1]
        self.assertIsNone(following["input_tokens"], "tokens from a previous inference must not leak")
        self.assertIsNone(following["output_tokens"])

    def test_concurrent_inferences_keep_owner_operation_and_tokens_in_their_own_context(self):
        owners = ["thread-" + str(index) + "@example.com" for index in range(6)]
        barrier = threading.Barrier(len(owners))

        def infer_for_owner(index):
            owner = owners[index]

            def callback():
                usage.capture_tokens({"usage": {"input_tokens": index + 1, "output_tokens": index + 10}})
                barrier.wait(timeout=20)
                return {"text": "normalized response"}

            with usage.context(owner, "operation-" + str(index), "video-" + str(index), "job-" + str(index)):
                usage.call(PROVIDER, "chat", callback)
            usage.call(PROVIDER, "chat", lambda: "outside reset context")

        with ThreadPoolExecutor(max_workers=len(owners)) as pool:
            list(pool.map(infer_for_owner, range(len(owners))))
        rows = {row["owner"]: row for row in self.records()}
        self.assertEqual(len(rows), len(owners))
        for index, owner in enumerate(owners):
            with self.subTest(owner=owner):
                row = rows[owner]
                self.assertEqual((row["operation"], row["video_id"], row["job_id"]),
                                 ("operation-" + str(index), "video-" + str(index), "job-" + str(index)))
                self.assertEqual((row["input_tokens"], row["output_tokens"]), (index + 1, index + 10))
                self.assertEqual(self.charged(owner), 1)

    def test_only_attempted_managed_key_is_marked_last_used(self):
        used = self.make_key(name="used")
        untouched = self.make_key(name="untouched")
        service = self.make_service(key_id=used["id"])
        provider = admin.managed_provider("chat")
        self.infer(provider=provider)
        keys = {row["id"]: row for row in self.db_rows("SELECT id, last_used_at FROM ai_keys")}
        self.assertTrue(keys[used["id"]]["last_used_at"])
        self.assertIsNone(keys[untouched["id"]]["last_used_at"])
        self.assertEqual(self.records()[0]["service_id"], service["id"])


class MonthlyQuotaTests(UsageTestCase):
    def test_unlimited_is_the_default_for_both_database_users_and_unregistered_local_owners(self):
        self.set_limit(None)
        for owner in (OWNER, "local"):
            with self.subTest(owner=owner):
                for _ in range(4):
                    self.infer(owner=owner)
                self.assertEqual(self.charged(owner), 4)
        self.assertTrue(all(row["status"] == "success" for row in self.records()))

    def test_limit_includes_failed_calls_and_blocks_without_invoking_the_provider(self):
        self.set_limit(2)
        self.infer()
        with self.assertRaises(RuntimeError):
            self.infer(mock.Mock(side_effect=RuntimeError("failed inference")))
        callback = mock.Mock()
        self.assert_admin_error(429, self.infer, callback)
        callback.assert_not_called()
        self.assertEqual(self.charged(), 2)
        self.assertEqual([row["status"] for row in self.records()], ["success", "error", "blocked"])
        blocked = self.records()[-1]
        self.assertIsNone(blocked["finished_at"])
        self.assertIsNone(blocked["input_tokens"])
        self.assertEqual(blocked["duration_ms"], 0)
        self.assertEqual(len(self.db_rows("SELECT * FROM service_errors")), 1)

    def test_zero_quota_blocks_every_call_and_lowering_a_limit_never_erases_usage(self):
        self.set_limit(0)
        callback = mock.Mock()
        self.assert_admin_error(429, self.infer, callback)
        callback.assert_not_called()
        self.assertEqual(self.charged(), 0)
        self.set_limit(None)
        self.infer()
        self.set_limit(0)
        self.assert_admin_error(429, self.infer, callback)
        self.assertEqual(self.charged(), 1)
        self.set_limit(2)
        self.infer()
        self.assertEqual(self.charged(), 2)

    def test_disabled_accounts_fail_before_network_without_charging_and_admin_environment_is_protected(self):
        self.set_limit(None)
        admin.save_user(ADMIN, {"enabled": False}, OWNER)
        callback = mock.Mock()
        self.assert_admin_error(403, self.infer, callback)
        callback.assert_not_called()
        self.assertEqual(self.charged(), 0)
        self.assertEqual(self.records()[0]["status"], "blocked")
        with store.connect() as db:
            db.execute("UPDATE admin_users SET enabled = 0 WHERE email = ?", (ADMIN,))
        self.infer(owner=ADMIN)
        self.assertEqual(self.charged(ADMIN), 1)

    def test_missing_provider_credential_is_blocked_but_never_charged(self):
        self.set_limit(1)
        callback = mock.Mock()
        self.assert_admin_error(503, self.infer, callback, provider=dict(PROVIDER, api_key=""))
        callback.assert_not_called()
        self.assertEqual(self.charged(), 0)
        self.assertEqual(self.records()[0]["status"], "blocked")
        self.infer()
        self.assertEqual(self.charged(), 1)

    def test_concurrent_reservations_never_overshoot_a_monthly_limit(self):
        self.set_limit(5)
        workers = 16
        barrier = threading.Barrier(workers)
        callback_owners = []
        lock = threading.Lock()

        def reserve(index):
            barrier.wait(timeout=20)

            def callback():
                with lock:
                    callback_owners.append(index)
                return "accepted"

            try:
                self.infer(callback)
                return 200
            except admin.AdminError as error:
                return error.status

        with ThreadPoolExecutor(max_workers=workers) as pool:
            statuses = list(pool.map(reserve, range(workers)))
        self.assertEqual(statuses.count(200), 5, statuses)
        self.assertEqual(statuses.count(429), workers - 5, statuses)
        self.assertEqual(len(callback_owners), 5)
        self.assertEqual(self.charged(), 5)
        self.assertEqual(len(self.records()), workers)
        self.assertEqual(sum(row["status"] == "success" for row in self.records()), 5)
        self.assertEqual(sum(row["status"] == "blocked" for row in self.records()), workers - 5)

    def test_inflight_request_consumes_the_last_slot_before_it_finishes(self):
        self.set_limit(1)
        entered = threading.Event()
        release = threading.Event()

        def callback():
            entered.set()
            if not release.wait(timeout=10):
                raise AssertionError("test failed to release the inference")
            return "first"

        with ThreadPoolExecutor(max_workers=1) as pool:
            future = pool.submit(self.infer, callback)
            try:
                self.assertTrue(entered.wait(timeout=10))
                self.assertEqual(self.records()[0]["status"], "running")
                second = mock.Mock()
                self.assert_admin_error(429, self.infer, second)
                second.assert_not_called()
            finally:
                release.set()
            self.assertEqual(future.result(timeout=10), "first")
        self.assertEqual(self.charged(), 1)
        self.assertEqual([row["status"] for row in self.records()], ["success", "blocked"])

    def test_quotas_are_per_owner_but_shared_by_chat_and_transcription(self):
        self.set_limit(1)
        self.set_limit(1, owner=OTHER)
        self.infer(owner=OWNER, kind="chat")
        self.assert_admin_error(429, self.infer, owner=OWNER, kind="transcription")
        self.infer(owner=OTHER, kind="transcription")
        self.assertEqual(self.charged(OWNER), 1)
        self.assertEqual(self.charged(OTHER), 1)

    def test_utc_months_roll_over_without_resetting_previous_month_counters(self):
        self.set_limit(1)
        with mock.patch.object(store, "_now", return_value="2026-12-31T23:59:59+00:00"):
            self.infer()
            self.assert_admin_error(429, self.infer)
        with mock.patch.object(store, "_now", return_value="2027-01-01T00:00:00+00:00"):
            self.infer()
        self.assertEqual(self.charged(month="2026-12"), 1)
        self.assertEqual(self.charged(month="2027-01"), 1)
        counters = self.db_rows("SELECT month, requests FROM ai_monthly_usage WHERE owner = ? ORDER BY month", (OWNER,))
        self.assertEqual(counters, [{"month": "2026-12", "requests": 1}, {"month": "2027-01", "requests": 1}])

    def test_month_is_derived_from_utc_not_local_timestamp_offset(self):
        self.set_limit(None)
        with mock.patch.object(store, "_now", return_value="2026-03-01T07:59:59+08:00"):
            self.infer()
        with mock.patch.object(store, "_now", return_value="2026-03-01T08:00:00+08:00"):
            self.infer()
        self.assertEqual(self.charged(month="2026-02"), 1)
        self.assertEqual(self.charged(month="2026-03"), 1)

    def test_month_timestamp_is_obtained_only_after_the_write_reservation_is_acquired(self):
        real_connect = store.connect
        reserved = {"active": False}
        statements = []

        class TracedConnection:
            def __init__(self, connection):
                self.connection = connection

            def execute(self, statement, parameters=()):
                result = self.connection.execute(statement, parameters)
                statements.append(statement)
                if statement == "BEGIN IMMEDIATE":
                    reserved["active"] = True
                return result

        @contextmanager
        def traced_connect():
            with real_connect() as db:
                yield TracedConnection(db)

        def timestamp():
            self.assertTrue(reserved["active"], "month sampled before acquiring the SQLite write lock")
            return "2026-04-01T00:00:00+00:00"

        with mock.patch.object(store, "connect", side_effect=traced_connect), \
                mock.patch.object(store, "_now", side_effect=timestamp):
            self.infer()
        self.assertEqual(statements[0], "BEGIN IMMEDIATE")
        self.assertEqual(self.charged(month="2026-04"), 1)

    def test_retention_cannot_reset_the_current_month_quota_even_after_all_old_logs_are_removed(self):
        self.set_limit(1)
        self.infer()
        old = (datetime.now(timezone.utc) - timedelta(days=400)).isoformat()
        with store.connect() as db:
            db.execute("UPDATE ai_usage SET created_at = ?", (old,))
        admin.save_retention(ADMIN, {"usage_days": 7})
        self.assertEqual(admin.cleanup(ADMIN)["deleted"]["usage"], 1)
        self.assertEqual(self.records(), [])
        self.assertEqual(self.charged(), 1)
        callback = mock.Mock()
        self.assert_admin_error(429, self.infer, callback)
        callback.assert_not_called()
        self.assertEqual(self.charged(), 1)
        user = next(row for row in admin.list_users({})["items"] if row["email"] == OWNER)
        self.assertEqual(user["month_used"], 1)


class UsageTelemetryFailureTests(UsageTestCase):
    def test_reservation_database_failure_prevents_the_remote_call(self):
        callback = mock.Mock()
        with mock.patch.object(store, "connect", side_effect=sqlite3.OperationalError("database unavailable")):
            with self.assertRaises(sqlite3.OperationalError):
                self.infer(callback)
        callback.assert_not_called()
        self.assertEqual(self.records(), [])
        self.assertEqual(self.charged(), 0)

    def test_finalization_failure_preserves_successful_remote_result_and_durable_charge(self):
        real_connect = store.connect
        connections = 0

        @contextmanager
        def fail_on_finalize():
            nonlocal connections
            connections += 1
            if connections > 1:
                raise sqlite3.OperationalError("completion telemetry unavailable")
            with real_connect() as db:
                yield db

        callback = mock.Mock(return_value="already delivered response")
        with mock.patch.object(store, "connect", side_effect=fail_on_finalize), mock.patch("builtins.print"):
            self.assertEqual(self.infer(callback), "already delivered response")
        callback.assert_called_once_with()
        self.assertEqual(self.charged(), 1)
        self.assertEqual(self.records()[0]["status"], "running")
        self.assertIsNone(self.records()[0]["finished_at"])

    def test_finalization_failure_never_replaces_the_original_inference_exception(self):
        original = RuntimeError("original provider failure")
        real_connect = store.connect
        connections = 0

        @contextmanager
        def fail_on_finalize():
            nonlocal connections
            connections += 1
            if connections > 1:
                raise sqlite3.OperationalError("completion telemetry unavailable")
            with real_connect() as db:
                yield db

        callback = mock.Mock(side_effect=original)
        with mock.patch.object(store, "connect", side_effect=fail_on_finalize), mock.patch("builtins.print"):
            with self.assertRaises(RuntimeError) as caught:
                self.infer(callback)
        self.assertIs(caught.exception, original)
        callback.assert_called_once_with()
        self.assertEqual(self.charged(), 1)
        self.assertEqual(self.records()[0]["status"], "running")


class ProviderUsageIntegrationTests(UsageTestCase):
    def test_complete_keeps_normal_payload_and_captures_usage_from_provider_response(self):
        response = completion("回答", usage={"prompt_tokens": 15, "completion_tokens": 6})
        with usage.context(OWNER, "ask", "video-http"), mock.patch.object(ai, "_request", return_value=response) as request:
            self.assertEqual(ai.complete([{"role": "user", "content": "private question"}], json_mode=True), "回答")
        args = request.call_args.args
        self.assertEqual(args[0], "https://chat.example/v1/chat/completions")
        self.assertEqual(args[2], PROVIDER_ENV["VIDORA_CHAT_API_KEY"])
        payload = json.loads(args[1])
        self.assertEqual(payload["model"], PROVIDER_ENV["VIDORA_CHAT_MODEL"])
        self.assertEqual(payload["response_format"], {"type": "json_object"})
        row = self.records()[0]
        self.assertEqual((row["input_tokens"], row["output_tokens"], row["status"]), (15, 6, "success"))
        self.assertEqual((row["owner"], row["video_id"], row["operation"]), (OWNER, "video-http", "ask"))
        self.assertNotIn("private question", json.dumps(row))

    def test_transcription_tracks_its_own_provider_and_reads_a_closed_audio_fixture(self):
        audio = self.make_source(b"RIFFmock-audio", name="speech.wav")
        response = {"text": "轉錄內容", "segments": [], "usage": {"input_tokens": 9, "output_tokens": 4}}
        with usage.context(OWNER, "transcribe", "video-audio", "job-audio"), \
                mock.patch.object(ai, "_request", return_value=response) as request:
            self.assertIs(ai.transcribe_audio(str(audio), "zh"), response)
        self.assertEqual(request.call_args.args[0], "https://speech.example/v1/audio/transcriptions")
        self.assertEqual(request.call_args.args[2], PROVIDER_ENV["VIDORA_TRANSCRIPTION_API_KEY"])
        self.assertIn(b"RIFFmock-audio", request.call_args.args[1])
        row = self.records()[0]
        self.assertEqual((row["kind"], row["model"], row["status"]), ("transcription", "speech-model", "success"))
        self.assertEqual((row["input_tokens"], row["output_tokens"]), (9, 4))
        self.assertEqual(row["job_id"], "job-audio")
        self.assertNotIn("轉錄內容", json.dumps(row, ensure_ascii=False))

    def test_gemini_normalization_preserves_interaction_token_totals(self):
        audio = self.make_source(b"mock-audio", name="gemini.wav")
        response = {"output_text": "Gemini 逐字稿", "usage": {"total_input_tokens": 41, "total_output_tokens": 17}}
        provider = {"api_key": "gemini-mock-key", "base_url": "https://generativelanguage.googleapis.com/v1beta",
                    "model": ai.GEMINI_TRANSCRIPTION_MODEL}
        with usage.context(OWNER, "transcribe", "gemini-video", "gemini-job"), \
                mock.patch.object(ai, "transcription_provider", return_value=provider), \
                mock.patch.object(ai, "_open", return_value=({}, json.dumps(response).encode())) as request:
            transcript = ai.transcribe_audio(str(audio), "zh")
        self.assertEqual(transcript["text"], "Gemini 逐字稿")
        self.assertNotIn("usage", transcript)
        self.assertEqual(request.call_count, 1, "the clip is sent inline, with no upload or cleanup")
        self.assertEqual(request.call_args.args[0].full_url, "https://generativelanguage.googleapis.com/v1beta/interactions")
        payload = json.loads(request.call_args.args[0].data)
        self.assertEqual(payload["input"][0]["type"], "user_input")
        self.assertEqual(payload["input"][0]["content"][0]["type"], "audio")
        self.assertNotIn("uri", payload["input"][0]["content"][0])
        row = self.records()[0]
        self.assertEqual((row["input_tokens"], row["output_tokens"]), (41, 17))
        self.assertEqual(row["status"], "success")

    def test_blocked_complete_and_transcription_never_invoke_network_or_open_audio(self):
        self.set_limit(0)
        with usage.context(OWNER, "ask"), mock.patch.object(ai, "_request") as request:
            self.assert_admin_error(429, ai.complete, [{"role": "user", "content": "blocked"}])
            self.assert_admin_error(429, ai.transcribe_audio, str(self.data_dir / "does-not-exist.wav"))
        request.assert_not_called()
        ai._open.assert_not_called()
        self.assertEqual(self.charged(), 0)
        self.assertEqual([row["status"] for row in self.records()], ["blocked", "blocked"])

    def test_managed_service_and_key_are_attributed_in_real_complete_instrumentation(self):
        key = self.make_key(secret="managed-secret-0123456789")
        service = self.make_service(name="managed chat", key_id=key["id"])
        with usage.context(OWNER, "summarize", "summary-video", "summary-job"), \
                mock.patch.object(ai, "_request", return_value=completion()) as request:
            ai.complete([{"role": "user", "content": "summarize"}])
        self.assertEqual(request.call_args.args[0], "https://managed.example/v1/chat/completions")
        self.assertEqual(request.call_args.args[2], "managed-secret-0123456789")
        row = self.records()[0]
        self.assertEqual((row["service_id"], row["service_name"], row["operation"]), (service["id"], "managed chat", "summarize"))
        self.assertTrue(self.db_rows("SELECT last_used_at FROM ai_keys WHERE id = ?", (key["id"],))[0]["last_used_at"])


class JobUsageIntegrationTests(UsageTestCase):
    def make_job(self, owner=OWNER, kind="summarize"):
        video = store.create_video("背景工作影片", owner=owner)
        return store.create_processing_job(video["id"], owner=owner, kind=kind)

    def run_job(self, job, callback):
        service = jobs.JobService(concurrency=1, handlers={job["kind"]: callback}, logger=lambda *_args: None)
        self.addCleanup(service.stop)
        return service.run_job(job["id"])

    def test_worker_automatically_attributes_ai_calls_to_original_owner_video_and_job(self):
        job = self.make_job(owner=OTHER)
        with mock.patch.object(ai, "_request", return_value=completion(usage={"prompt_tokens": 6, "completion_tokens": 2})):
            final = self.run_job(job, lambda _ctx: ai.complete([{"role": "user", "content": "job prompt"}]))
        self.assertEqual(final["status"], "completed")
        row = self.records()[0]
        self.assertEqual((row["owner"], row["video_id"], row["job_id"], row["operation"]),
                         (OTHER, job["video_id"], job["id"], "summarize"))
        self.assertEqual((row["input_tokens"], row["output_tokens"]), (6, 2))
        self.assertEqual(self.charged(OTHER), 1)
        self.assertEqual(self.charged(OWNER), 0)

    def test_failed_worker_inference_produces_ai_and_job_errors_with_matching_attribution(self):
        job = self.make_job()
        with mock.patch.object(ai, "_request", side_effect=RuntimeError("private provider text")):
            final = self.run_job(job, lambda _ctx: ai.complete([{"role": "user", "content": "private input"}]))
        self.assertEqual(final["status"], "failed")
        self.assertEqual(self.records()[0]["status"], "error")
        errors = self.db_rows("SELECT * FROM service_errors")
        self.assertEqual({row["source"] for row in errors}, {"ai", "job"})
        self.assertTrue(all(row["owner"] == OWNER and row["video_id"] == job["video_id"] and row["job_id"] == job["id"] for row in errors))
        self.assertNotIn("private provider text", json.dumps(errors))
        self.assertEqual(self.charged(), 1)

    def test_worker_quota_block_fails_job_without_contacting_provider(self):
        self.set_limit(0)
        job = self.make_job()
        with mock.patch.object(ai, "_request") as request:
            final = self.run_job(job, lambda _ctx: ai.complete([{"role": "user", "content": "blocked job"}]))
        request.assert_not_called()
        self.assertEqual(final["status"], "failed")
        self.assertEqual(self.records()[0]["status"], "blocked")
        self.assertEqual(self.records()[0]["job_id"], job["id"])
        self.assertEqual(self.charged(), 0)
        self.assertEqual(self.db_rows("SELECT source FROM service_errors"), [{"source": "job"}])


class RequestUsageIntegrationTests(AdminApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("AI 測試影片", owner=OWNER)
        store.replace_segments(self.video["id"], [{"start_ms": 0, "end_ms": 1000, "source_text": "影片介紹測試字幕", "translated_text": "測試字幕"}], owner=OWNER)

    def ask(self):
        return self.api("POST", "/api/videos/" + self.video["id"] + "/ask",
                        {"question": "影片介紹什麼？", "current_time_ms": 0, "persist": False}, email=OWNER)

    def test_normal_ask_api_automatically_attributes_usage_to_signed_in_owner_and_video(self):
        with mock.patch.object(ai, "_request", return_value=completion("測試回答", usage={"prompt_tokens": 23, "completion_tokens": 8})) as request:
            status, body = self.ask()
        self.assertEqual(status, 200, body)
        self.assertEqual(body["answer"], "測試回答")
        request.assert_called_once()
        records = self.db_rows("SELECT * FROM ai_usage")
        self.assertEqual(len(records), 1)
        row = records[0]
        self.assertEqual((row["owner"], row["video_id"], row["job_id"], row["operation"]), (OWNER, self.video["id"], "", "ask"))
        self.assertEqual((row["input_tokens"], row["output_tokens"], row["status"]), (23, 8, "success"))
        self.assertEqual(self.db_rows("SELECT owner, requests FROM ai_monthly_usage"), [{"owner": OWNER, "requests": 1}])
        self.assertEqual(self.db_rows("SELECT owner, video_id, status FROM ai_activity"),
                         [{"owner": OWNER, "video_id": self.video["id"], "status": "success"}])

    def test_retrieval_only_ask_is_logged_even_when_chat_persistence_is_disabled(self):
        with mock.patch.object(ai, "has_api_key", return_value=False), \
                mock.patch.object(ai, "complete") as complete:
            status, body = self.ask()
        self.assertEqual(status, 200, body)
        complete.assert_not_called()
        self.assertEqual(body["usage"], {})
        self.assertEqual(body["usage_id"], "")
        self.assertEqual(self.db_rows("SELECT owner, video_id, share_id, status, kind FROM ai_activity"),
                         [{"owner": OWNER, "video_id": self.video["id"], "share_id": "",
                           "status": "retrieval", "kind": "retrieval"}])
        for table in ("ai_usage", "ai_cost_ledger", "ai_monthly_usage", "chat_messages"):
            self.assertEqual(self.db_rows("SELECT * FROM " + table), [])

    def test_quota_error_is_http_429_not_a_successful_graceful_answer_fallback(self):
        admin.sync_users()
        admin.save_user(ADMIN, {"monthly_limit": 0}, OWNER)
        with mock.patch.object(ai, "_request") as request:
            status, body = self.ask()
        self.assertEqual(status, 429, body)
        request.assert_not_called()
        self.assertNotIn("answer", body)
        self.assertEqual(self.db_rows("SELECT status FROM ai_usage"), [{"status": "blocked"}])
        self.assertEqual(self.db_rows("SELECT * FROM ai_monthly_usage"), [])
        self.assertEqual(self.db_rows("SELECT status FROM chat_generations"), [{"status": "failed"}])
        self.assertEqual(self.db_rows("SELECT status FROM ai_activity"), [{"status": "blocked"}])

    def test_missing_key_503_still_allows_existing_graceful_transcript_fallback_without_charging(self):
        with mock.patch.object(ai, "chat_provider", return_value={"api_key": "", "base_url": "https://chat.example/v1", "model": "chat-model"}), \
                mock.patch.object(ai, "_request") as request:
            status, body = self.ask()
        self.assertEqual(status, 200, body)
        self.assertTrue(body["answer"])
        self.assertTrue(body["notice"])
        request.assert_not_called()
        self.assertEqual(self.db_rows("SELECT status FROM ai_usage"), [{"status": "blocked"}])
        self.assertEqual(self.db_rows("SELECT * FROM ai_monthly_usage"), [])
        self.assertEqual(self.db_rows("SELECT status FROM ai_activity"), [{"status": "blocked"}])


if __name__ == "__main__":
    unittest.main()
