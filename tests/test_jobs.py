import json
import os
import socket
import threading
import time
import unittest
from unittest import mock

from vidora import admin, jobs, store

from .helpers import StoreTestCase

OWNER = "local"
OTHER_OWNER = "someone@example.com"
WORKER_A = "worker-a:111:aaaaaaaa"
WORKER_B = "worker-b:222:bbbbbbbb"


class JobTestCase(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("測試影片", owner=OWNER)

    def make_job(self, **kwargs):
        kwargs.setdefault("owner", OWNER)
        return store.create_processing_job(self.video["id"], **kwargs)

    def row(self, sql, params=()):
        with store.connect() as db:
            return db.execute(sql, params).fetchone()


class RedactionTests(unittest.TestCase):
    def test_api_keys_and_bearers_are_hidden(self):
        text = "download failed key=sk-proj-AbCd1234efgh Authorization: Bearer abcdef123456"
        cleaned = jobs.redact(text)
        self.assertNotIn("sk-proj-AbCd1234efgh", cleaned)
        self.assertNotIn("abcdef123456", cleaned)
        self.assertIn("download failed", cleaned)

    def test_search_provider_keys_are_hidden(self):
        cleaned = jobs.redact("SERPKITE_API_KEY=serp-secret EXA_API_KEY: exa-secret")
        self.assertNotIn("serp-secret", cleaned)
        self.assertNotIn("exa-secret", cleaned)

    def test_signed_urls_and_cookies_are_hidden(self):
        cleaned = jobs.redact(
            "GET https://cdn.example.com/v.mp4?token=secret123&expires=99 Cookie: vidora_session=xyz"
        )
        self.assertNotIn("secret123", cleaned)
        self.assertNotIn("vidora_session=xyz", cleaned)
        self.assertIn("https://cdn.example.com/v.mp4", cleaned)

    def test_credentials_in_urls_are_hidden(self):
        self.assertEqual(
            jobs.redact("https://user:hunter2@example.com/a.mp4"),
            "https://[已隱藏]@example.com/a.mp4",
        )

    def test_ordinary_messages_survive(self):
        self.assertEqual(jobs.redact("已產生 42 段字幕。"), "已產生 42 段字幕。")

    def test_none_becomes_empty_text(self):
        self.assertEqual(jobs.redact(None), "")


class RedactionInLogsTests(JobTestCase):
    def test_event_messages_are_redacted_when_written_by_the_context(self):
        service = jobs.JobService(concurrency=1, handlers={})
        job = self.make_job()
        context = jobs.JobContext(service, job, WORKER_A)
        context.note("失敗：https://cdn.example.com/v.mp4?token=leakme")
        events = store.list_job_events(job["id"], owner=OWNER)
        self.assertEqual(len(events), 2)  # the queued event plus this one
        self.assertNotIn("leakme", events[-1]["message"])
        self.assertIn("https://cdn.example.com/v.mp4", events[-1]["message"])


class LeaseTests(JobTestCase):
    def test_only_one_worker_can_claim_a_job(self):
        job = self.make_job()
        first = store.claim_processing_job(job["id"], WORKER_A, 60)
        self.assertEqual(first["status"], "running")
        self.assertEqual(first["lease_owner"], WORKER_A)
        self.assertEqual(first["attempt"], 1)
        self.assertIsNone(store.claim_processing_job(job["id"], WORKER_B, 60))

    def test_claiming_a_finished_job_is_refused(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], WORKER_A, 60)
        store.finish_processing_job(job["id"], WORKER_A, "completed")
        self.assertIsNone(store.claim_processing_job(job["id"], WORKER_B, 60))

    def test_claim_records_an_expiry_timestamp(self):
        job = self.make_job()
        claimed = store.claim_processing_job(job["id"], WORKER_A, 60)
        self.assertTrue(claimed["lease_expires_at"])
        self.assertGreater(claimed["lease_expires_at"], store._now())

    def test_claim_records_when_the_job_first_started(self):
        job = self.make_job()
        self.assertIsNone(job["started_at"])
        first = store.claim_processing_job(job["id"], WORKER_A, 60)
        self.assertTrue(first["started_at"])
        self.assertTrue(store.release_processing_job(job["id"], WORKER_A, "等待接續處理"))
        resumed = store.claim_processing_job(job["id"], WORKER_B, 60)
        self.assertEqual(resumed["started_at"], first["started_at"])

    def test_heartbeat_extends_only_the_holders_lease(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], WORKER_A, 60)
        store.heartbeat_processing_job(job["id"], WORKER_A, 600)
        self.assertGreater(
            self.row("SELECT lease_expires_at FROM processing_jobs WHERE id = ?", (job["id"],))[0],
            store._now(),
        )
        self.assertFalse(store.heartbeat_processing_job(job["id"], WORKER_B, 600))

    def test_leased_updates_are_limited_to_the_holder(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], WORKER_A, 60)
        updated = store.update_leased_job(job["id"], WORKER_A, {"step": "轉錄語音", "progress": 30})
        self.assertEqual((updated["step"], updated["progress"]), ("轉錄語音", 30))
        self.assertIsNone(store.update_leased_job(job["id"], WORKER_B, {"step": "偷改", "progress": 99}))

    def test_leased_updates_ignore_unknown_and_out_of_range_fields(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], WORKER_A, 60)
        updated = store.update_leased_job(job["id"], WORKER_A, {
            "status": "completed", "progress": 400, "step": "進行中",
        })
        self.assertEqual(updated["status"], "running")
        self.assertEqual(updated["progress"], 100)

    def test_the_checkpoint_round_trips(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], WORKER_A, 60)
        store.save_job_checkpoint(job["id"], WORKER_A, {"transcribe": True, "translated_batches": 3})
        reloaded = store.get_processing_job(job["id"], owner=OWNER)
        self.assertEqual(reloaded["checkpoint"]["translated_batches"], 3)
        self.assertTrue(reloaded["checkpoint"]["transcribe"])

    def test_a_stale_worker_cannot_finish_the_job_it_lost(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], WORKER_A, 60)
        self.assertEqual(store.requeue_jobs([job["id"]], "reclaimed"), [job["id"]])
        store.claim_processing_job(job["id"], WORKER_B, 60)
        self.assertIsNone(store.finish_processing_job(job["id"], WORKER_A, "completed"))
        self.assertIsNone(store.finish_processing_job(job["id"], WORKER_A, "failed", error="stale"))
        current = store.get_processing_job(job["id"], owner=OWNER)
        self.assertEqual(current["status"], "running")
        self.assertEqual(current["lease_owner"], WORKER_B)

    def test_only_known_final_statuses_are_accepted(self):
        with self.assertRaises(ValueError):
            store.finish_processing_job("any", WORKER_A, "queued")
        with self.assertRaises(ValueError):
            store.update_processing_job("any", {"status": "paused"})


class ReclaimTests(JobTestCase):
    def test_expired_leases_go_back_to_the_queue_with_a_log(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], WORKER_A, 60)
        with store.connect() as db:
            db.execute(
                "UPDATE processing_jobs SET lease_expires_at = ? WHERE id = ?",
                (store.lease_expiry(-60), job["id"]),
            )
        self.assertEqual(store.reclaim_expired_jobs(), [job["id"]])
        reclaimed = store.get_processing_job(job["id"], owner=OWNER)
        self.assertEqual(reclaimed["status"], "queued")
        self.assertEqual(reclaimed["lease_owner"], "")
        self.assertIsNone(reclaimed["lease_expires_at"])
        self.assertEqual(reclaimed["checkpoint"], {})
        self.assertTrue(any("重新排入佇列" in event["message"] for event in store.list_job_events(job["id"])))

    def test_a_lease_without_an_owner_is_reclaimed(self):
        job = self.make_job()
        with store.connect() as db:
            db.execute(
                "UPDATE processing_jobs SET status = 'running', lease_owner = '', lease_expires_at = NULL "
                "WHERE id = ?", (job["id"],),
            )
        self.assertEqual(store.reclaim_expired_jobs(), [job["id"]])

    def test_a_live_lease_is_left_alone(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], f"{socket.gethostname()}:{os.getpid()}:live", 600)
        self.assertEqual(store.reclaim_expired_jobs(), [])
        self.assertEqual(store.requeue_jobs([]), [])
        self.assertEqual(
            store.get_processing_job(job["id"], owner=OWNER)["status"], "running",
        )

    def test_only_running_jobs_can_be_requeued(self):
        job = self.make_job()
        self.assertEqual(store.requeue_jobs([job["id"]]), [])
        self.assertEqual(store.get_processing_job(job["id"], owner=OWNER)["status"], "queued")

    def test_lease_owner_liveness(self):
        self.assertFalse(jobs._lease_owner_alive(""))
        self.assertFalse(jobs._lease_owner_alive("nonsense"))
        self.assertFalse(jobs._lease_owner_alive(f"{socket.gethostname()}:999999999:x"))
        self.assertTrue(jobs._lease_owner_alive(f"{socket.gethostname()}:{os.getpid()}:x"))
        self.assertTrue(jobs._lease_owner_alive("other-host:1:x"))

    def test_the_service_adopts_orphaned_jobs_of_a_dead_worker(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], f"{socket.gethostname()}:999999999:gone", 600)
        service = jobs.JobService(concurrency=1, handlers={}, logger=lambda *_: None)
        self.addCleanup(service.stop)
        self.assertEqual(service.reclaim(), [job["id"]])
        self.assertEqual(store.get_processing_job(job["id"], owner=OWNER)["status"], "queued")
        self.assertIn(job["id"], list(service._queued))


class CancelTests(JobTestCase):
    def test_cancelling_a_queued_job_is_immediate_and_idempotent(self):
        job = self.make_job()
        first = store.request_job_cancel(job["id"], owner=OWNER)
        self.assertEqual(first["status"], "cancelled")
        self.assertTrue(first["cancel_requested"])
        self.assertTrue(first["finished_at"])
        self.assertIsNone(store.claim_processing_job(job["id"], WORKER_A, 60))
        second = store.request_job_cancel(job["id"], owner=OWNER)
        self.assertEqual(second["status"], "cancelled")
        self.assertEqual(len(store.list_job_events(job["id"])), 2)

    def test_cancelling_a_running_job_flags_it_for_the_worker(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], WORKER_A, 60)
        flagged = store.request_job_cancel(job["id"], owner=OWNER)
        self.assertEqual(flagged["status"], "running")
        self.assertEqual(flagged["step"], "正在取消")
        self.assertTrue(store.job_cancel_requested(job["id"]))
        finished = store.finish_processing_job(job["id"], WORKER_A, "cancelled", "已取消")
        self.assertEqual(finished["status"], "cancelled")

    def test_a_finished_job_keeps_its_result(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], WORKER_A, 60)
        store.finish_processing_job(job["id"], WORKER_A, "completed")
        unchanged = store.request_job_cancel(job["id"], owner=OWNER)
        self.assertEqual(unchanged["status"], "completed")
        self.assertFalse(unchanged["cancel_requested"])

    def test_another_owner_cannot_cancel_or_see_a_job(self):
        job = self.make_job()
        self.assertIsNone(store.request_job_cancel(job["id"], owner=OTHER_OWNER))
        self.assertIsNone(store.get_processing_job(job["id"], owner=OTHER_OWNER))
        self.assertEqual(store.list_job_events(job["id"], owner=OTHER_OWNER), [])
        self.assertEqual(store.get_processing_job(job["id"], owner=OWNER)["status"], "queued")

    def test_cancelling_an_unknown_job_returns_none(self):
        self.assertIsNone(store.request_job_cancel("0" * 36, owner=OWNER))


class RetryTests(JobTestCase):
    def test_retry_reuses_the_original_inputs_and_finished_stages(self):
        job = self.make_job(language="zh", auto_process=True, kind="pipeline",
                            params={"source_url": "https://example.com/v"}, attempt=1)
        store.claim_processing_job(job["id"], WORKER_A, 60)
        store.save_job_checkpoint(job["id"], WORKER_A, {"download": True})
        store.finish_processing_job(job["id"], WORKER_A, "failed", "處理失敗", "下載失敗")
        retried = store.retry_processing_job(job["id"], owner=OWNER)
        self.assertNotEqual(retried["id"], job["id"])
        self.assertEqual(retried["status"], "queued")
        self.assertEqual(retried["kind"], "pipeline")
        self.assertEqual(retried["language"], "zh")
        self.assertTrue(retried["auto_process"])
        self.assertEqual(retried["params"], {"source_url": "https://example.com/v"})
        self.assertEqual(retried["attempt"], 0)
        self.assertTrue(retried["checkpoint"]["download"])
        self.assertTrue(
            any("重試" in event["message"] for event in store.list_job_events(retried["id"]))
        )

    def test_retry_keeps_the_glossary_snapshot(self):
        store.update_settings(self.video["id"], {"glossary": [{"source": "Vidora", "target": "維多拉"}]})
        job = self.make_job()
        store.claim_processing_job(job["id"], WORKER_A, 60)
        store.finish_processing_job(job["id"], WORKER_A, "failed", error="boom")
        retried = store.retry_processing_job(job["id"], owner=OWNER)
        self.assertEqual(
            [(item["source"], item["target"]) for item in retried["glossary"]],
            [("Vidora", "維多拉")],
        )

    def test_retry_is_refused_for_a_finished_or_active_job(self):
        job = self.make_job()
        with self.assertRaises(ValueError):
            store.retry_processing_job(job["id"], owner=OWNER)
        store.claim_processing_job(job["id"], WORKER_A, 60)
        store.finish_processing_job(job["id"], WORKER_A, "failed", error="boom")
        retried = store.retry_processing_job(job["id"], owner=OWNER)
        self.assertEqual(retried["video_id"], self.video["id"])
        with self.assertRaises(ValueError):  # the retry is still queued
            store.retry_processing_job(job["id"], owner=OWNER)
        self.assertEqual(store.get_processing_job(retried["id"], owner=OWNER)["status"], "queued")

    def test_retry_of_a_cancelled_job_is_allowed_and_of_a_foreign_job_refused(self):
        job = self.make_job()
        store.request_job_cancel(job["id"], owner=OWNER)
        self.assertIsNone(store.retry_processing_job(job["id"], owner=OTHER_OWNER))
        self.assertEqual(store.retry_processing_job(job["id"], owner=OWNER)["status"], "queued")


class JobSnapshotTests(JobTestCase):
    def test_a_new_job_snapshots_the_language_settings_and_glossary(self):
        store.update_settings(self.video["id"], {"glossary": [{"source": "TT", "target": "TT"}]})
        job = self.make_job(language="ja")
        self.assertEqual(job["language"], "ja")
        self.assertEqual(job["input_revision"], 0)
        self.assertEqual(
            [(item["source"], item["target"]) for item in job["glossary"]], [("TT", "TT")],
        )
        self.assertEqual(job["kind"], "pipeline")
        self.assertEqual(job["params"], {})
        self.assertFalse(job["cancel_requested"])
        self.assertEqual(job["attempt"], 0)  # not started yet
        self.assertEqual(store.claim_processing_job(job["id"], WORKER_A, 60)["attempt"], 1)

    def test_the_input_revision_defaults_to_the_current_subtitle_revision(self):
        store.replace_segments(self.video["id"], [{"start_ms": 0, "end_ms": 500, "source_text": "a"}])
        store.replace_segments(self.video["id"], [{"start_ms": 0, "end_ms": 500, "source_text": "b"}])
        self.assertEqual(store.get_video(self.video["id"])["current_subtitle_revision"], 2)
        job = self.make_job()
        self.assertEqual(job["input_revision"], 2)

    def test_job_lists_carry_the_video_title_and_kind(self):
        job = self.make_job(kind="translate")
        listed = store.list_processing_jobs(owner=OWNER)
        self.assertEqual([item["id"] for item in listed], [job["id"]])
        self.assertEqual(listed[0]["video_title"], "測試影片")
        self.assertEqual(listed[0]["kind"], "translate")
        self.assertEqual(store.list_processing_jobs(active_only=True, owner=OWNER)[0]["id"], job["id"])

    def test_a_second_active_job_is_refused(self):
        self.make_job()
        with self.assertRaises(ValueError):
            self.make_job()

    def test_initialize_keeps_interrupted_jobs_for_the_worker_to_reclaim(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], f"{socket.gethostname()}:{os.getpid()}:live", 600)
        store.initialize()
        self.assertEqual(store.get_processing_job(job["id"], owner=OWNER)["status"], "running")

    def test_missing_video_returns_none(self):
        self.assertIsNone(store.create_processing_job("0" * 36, owner=OWNER))
        self.assertIsNone(store.create_processing_job(self.video["id"], owner=OTHER_OWNER))


def quiet(*args, **kwargs):
    return None


class ServiceExecutionTests(JobTestCase):
    def make_service(self, handler, log=None, **kwargs):
        service = jobs.JobService(
            concurrency=1, handlers={"pipeline": handler}, logger=log or quiet, **kwargs,
        )
        self.addCleanup(service.stop)
        return service

    def test_a_successful_job_is_closed_with_the_last_step(self):
        seen = []

        def handler(context):
            seen.append(context.job_id)
            context.report("轉錄語音", 42, "開始轉錄。")
            context.save_checkpoint(transcribe=True)

        job = self.make_job()
        service = self.make_service(handler)
        finished = service.run_job(job["id"])
        self.assertEqual(seen, [job["id"]])
        self.assertEqual(finished["status"], "completed")
        self.assertEqual(finished["step"], "轉錄語音")
        self.assertEqual(finished["progress"], 42)
        self.assertEqual(finished["lease_owner"], "")
        self.assertIsNone(finished["lease_expires_at"])
        self.assertTrue(finished["finished_at"])
        messages = [event["message"] for event in store.list_job_events(job["id"])]
        self.assertIn("工作完成。", messages)

    def test_a_failing_job_records_a_redacted_reason(self):
        logged = []

        def handler(context):
            raise RuntimeError("yt-dlp failed: https://cdn.example.com/v.mp4?token=leakme")

        job = self.make_job()
        service = self.make_service(handler, log=logged.append)
        finished = service.run_job(job["id"])
        self.assertEqual(finished["status"], "failed")
        self.assertEqual(finished["step"], "處理失敗")
        self.assertNotIn("leakme", finished["error"])
        self.assertTrue(finished["finished_at"])
        errors = [event for event in store.list_job_events(job["id"]) if event["level"] == "error"]
        self.assertEqual(len(errors), 1)
        self.assertNotIn("leakme", errors[0]["message"])
        self.assertEqual(len(logged), 1)
        self.assertNotIn("leakme", logged[0])

    def test_a_failing_job_records_the_full_error_detail(self):
        class DetailedError(RuntimeError):
            detail = "收到的 id：0, 2\n原始回應：api_key=leakme"

        def handler(context):
            raise DetailedError("翻譯服務未依序回傳所有字幕")

        job = self.make_job()
        finished = self.make_service(handler).run_job(job["id"])
        self.assertEqual(finished["status"], "failed")
        details = [
            event for event in store.list_job_events(job["id"])
            if event["stage"] == jobs.ERROR_DETAIL_STAGE
        ]
        self.assertEqual(len(details), 1)
        self.assertEqual(details[0]["level"], jobs.ERROR_DETAIL_LEVEL)
        message = details[0]["message"]
        self.assertIn("DetailedError: 翻譯服務未依序回傳所有字幕", message)
        self.assertIn("收到的 id：0, 2", message)
        self.assertIn("Traceback", message)
        self.assertIn("handler", message)
        self.assertNotIn("leakme", message)

    def test_failure_reports_hide_arbitrary_saved_and_environment_keys(self):
        import secrets

        saved_secret = "saved-provider-credential-9382c7"
        environment_secret = "environment-provider-credential-9213ac"
        with mock.patch.dict(os.environ, {
            "VIDORA_KEY_ENCRYPTION_KEY": secrets.token_urlsafe(32),
            "VIDORA_CHAT_API_KEY": environment_secret,
        }):
            admin.save_key("admin@example.test", {"name": "測試金鑰", "secret": saved_secret})

            class DetailedError(RuntimeError):
                detail = f"供應商診斷：{saved_secret} / {environment_secret}"

            def handler(context):
                raise DetailedError(f"推論失敗：{saved_secret} / {environment_secret}")

            logged = []
            job = self.make_job()
            finished = self.make_service(handler, log=logged.append).run_job(job["id"])
            report = "\n".join([finished["error"], *logged, *[
                event["message"] for event in store.list_job_events(job["id"])
            ]])
            self.assertEqual(finished["status"], "failed")
            self.assertIn("DetailedError", report)
            for secret in (saved_secret, environment_secret):
                self.assertNotIn(secret, report)
            with store.connect() as db:
                self.assertNotIn(saved_secret, str(db.execute("SELECT * FROM ai_keys").fetchone()[:]))

    def test_failure_reports_fail_closed_if_credential_loading_fails(self):
        def handler(context):
            raise RuntimeError("sensitive-provider-diagnostic")

        job = self.make_job()
        with mock.patch.object(admin, "credential_redactor", side_effect=OSError("unavailable")):
            finished = self.make_service(handler).run_job(job["id"])
        self.assertEqual(finished["status"], "failed")
        self.assertNotIn("sensitive-provider-diagnostic", finished["error"])
        self.assertNotIn("sensitive-provider-diagnostic", str(store.list_job_events(job["id"])))

    def test_the_error_detail_is_larger_than_a_normal_event_but_still_capped(self):
        class HugeError(RuntimeError):
            detail = "x" * 20000

        def handler(context):
            raise HugeError("太長")

        job = self.make_job()
        self.make_service(handler).run_job(job["id"])
        message = next(
            event["message"] for event in store.list_job_events(job["id"])
            if event["stage"] == jobs.ERROR_DETAIL_STAGE
        )
        self.assertGreater(len(message.encode("utf-8")), store.MAX_JOB_EVENT_BYTES)
        self.assertLessEqual(len(message.encode("utf-8")), store.MAX_JOB_DETAIL_BYTES)
        self.assertIn("HugeError: 太長", message)

    def test_a_cancelled_job_has_no_error_detail_event(self):
        def handler(context):
            store.request_job_cancel(context.job_id, owner=OWNER)
            raise RuntimeError("轉錄服務沒有回應。")

        job = self.make_job()
        self.make_service(handler).run_job(job["id"])
        stages = [event["stage"] for event in store.list_job_events(job["id"])]
        self.assertNotIn(jobs.ERROR_DETAIL_STAGE, stages)

    def test_cancelled_jobs_stop_between_stages(self):
        def handler(context):
            context.report("下載影片", 5)
            store.request_job_cancel(context.job_id, owner=OWNER)
            context.report("下載完成", 14)

        job = self.make_job()
        service = self.make_service(handler)
        finished = service.run_job(job["id"])
        self.assertEqual(finished["status"], "cancelled")
        self.assertTrue(finished["cancel_requested"])
        self.assertTrue(any(
            "已取消" in event["message"] for event in store.list_job_events(job["id"])
        ))

    def test_a_job_without_a_handler_fails_with_a_clear_message(self):
        job = self.make_job()
        service = jobs.JobService(concurrency=1, handlers={}, logger=quiet)
        self.addCleanup(service.stop)
        finished = service.run_job(job["id"])
        self.assertEqual(finished["status"], "failed")
        self.assertIn("不支援的工作類型", finished["error"])

    def test_a_lost_lease_stops_the_handler_and_leaves_the_job_alone(self):
        outcome = {}

        def handler(context):
            store.requeue_jobs([context.job_id])
            store.claim_processing_job(context.job_id, WORKER_B, 600)
            outcome["raised"] = False
            try:
                context.report("轉錄語音", 30)
            except jobs.JobLeaseLost:
                outcome["raised"] = True

        job = self.make_job()
        service = self.make_service(handler)
        finished = service.run_job(job["id"])
        self.assertIsNone(finished)
        self.assertTrue(outcome["raised"])
        current = store.get_processing_job(job["id"], owner=OWNER)
        self.assertEqual(current["status"], "running")
        self.assertEqual(current["lease_owner"], WORKER_B)

    def test_run_job_ignores_a_job_that_is_not_queued(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], WORKER_A, 600)
        service = self.make_service(lambda context: None)
        self.assertIsNone(service.run_job(job["id"]))

    def test_submit_deduplicates_and_reports_pending_work(self):
        service = self.make_service(lambda context: None, poll_seconds=0.05)
        job = self.make_job()
        self.assertTrue(service.submit(job["id"]))
        self.assertFalse(service.submit(job["id"]))
        self.assertGreaterEqual(service.pending_count(), 1)

    def test_start_runs_queued_jobs_and_stop_shuts_the_pool_down(self):
        done = threading.Event()

        def handler(context):
            context.report("處理中", 50)
            done.set()

        job = self.make_job()
        service = jobs.JobService(
            concurrency=2, handlers={"pipeline": handler}, poll_seconds=0.05, logger=quiet,
        )
        self.addCleanup(service.stop)
        service.start()
        self.assertTrue(done.wait(5), "worker did not pick up the queued job")
        deadline = time.time() + 5
        while time.time() < deadline:
            if store.get_processing_job(job["id"], owner=OWNER)["status"] == "completed":
                break
            time.sleep(0.02)
        self.assertEqual(store.get_processing_job(job["id"], owner=OWNER)["status"], "completed")
        service.stop()
        self.assertFalse(service.started)
        self.assertEqual(service._threads, [])

    def test_a_cancelled_job_that_then_fails_is_reported_as_cancelled(self):
        def handler(context):
            store.request_job_cancel(context.job_id, owner=OWNER)
            raise RuntimeError("轉錄服務沒有回應。")

        job = self.make_job()
        finished = self.make_service(handler).run_job(job["id"])
        self.assertEqual(finished["status"], "cancelled")
        self.assertEqual(finished["error"], "使用者取消工作。")
        warnings = [event for event in store.list_job_events(job["id"]) if event["level"] == "warn"]
        self.assertTrue(any("轉錄服務沒有回應" in event["message"] for event in warnings))

    def test_a_handler_that_ignores_cancellation_is_still_closed_out(self):
        def handler(context):
            context.report("轉錄語音", 20)
            store.request_job_cancel(context.job_id, owner=OWNER)

        job = self.make_job()
        service = self.make_service(handler)
        finished = service.run_job(job["id"])
        self.assertEqual(finished["status"], "cancelled")

    def test_events_are_ordered_oldest_first_and_limited(self):
        job = self.make_job()
        for index in range(5):
            store.add_job_event(job["id"], f"訊息 {index}", stage="測試")
        events = store.list_job_events(job["id"], owner=OWNER, limit=3)
        self.assertEqual([event["message"] for event in events], ["訊息 2", "訊息 3", "訊息 4"])
        self.assertLess(events[0]["id"], events[-1]["id"])

    def test_events_are_capped_and_blank_lines_are_ignored(self):
        job = self.make_job()
        self.assertIsNone(store.add_job_event(job["id"], "   "))
        store.add_job_event(job["id"], "x" * 5000)
        longest = store.list_job_events(job["id"])[-1]["message"]
        self.assertLessEqual(len(longest.encode("utf-8")), store.MAX_JOB_EVENT_BYTES)
        self.assertIsNone(store.add_job_event("0" * 36, "no such job"))

    def test_an_event_can_opt_into_a_larger_cap(self):
        job = self.make_job()
        store.add_job_event(job["id"], "y" * 5000, max_bytes=store.MAX_JOB_DETAIL_BYTES)
        longest = store.list_job_events(job["id"])[-1]["message"]
        self.assertGreater(len(longest.encode("utf-8")), store.MAX_JOB_EVENT_BYTES)
        self.assertLessEqual(len(longest.encode("utf-8")), store.MAX_JOB_DETAIL_BYTES)

    def test_unknown_event_level_is_still_stored(self):
        job = self.make_job()
        store.add_job_event(job["id"], "怪怪的", level="notice")
        self.assertEqual(store.list_job_events(job["id"])[-1]["level"], "notice")

    def test_job_params_survive_a_json_round_trip(self):
        job = self.make_job(params={"source_url": "https://example.com/a", "note": "中文"})
        with store.connect() as db:
            raw = db.execute(
                "SELECT params_json FROM processing_jobs WHERE id = ?", (job["id"],)
            ).fetchone()[0]
        self.assertEqual(json.loads(raw)["note"], "中文")
        self.assertEqual(store.get_processing_job(job["id"])["params"]["note"], "中文")

    def test_malformed_json_columns_do_not_break_decoding(self):
        job = self.make_job()
        with store.connect() as db:
            db.execute(
                "UPDATE processing_jobs SET params_json = 'not json', glossary_json = '', "
                "checkpoint_json = 'null' WHERE id = ?", (job["id"],),
            )
        decoded = store.get_processing_job(job["id"])
        self.assertEqual(decoded["params"], {})
        self.assertEqual(decoded["glossary"], [])
        self.assertEqual(decoded["checkpoint"], {})
