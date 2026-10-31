from unittest import mock

from vidora import ai, jobs, server, store, usage
from .helpers import StoreTestCase
from .test_chapters import PROVIDER, WORKER, seed_chapter_video, values


class AutomaticChapterJobTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = seed_chapter_video()
        self.video_id = self.video["id"]
        self.service = jobs.JobService(
            concurrency=1, handlers={kind: server._run_video_job for kind in server.JOB_STEPS},
            logger=lambda text: None,
        )
        self.addCleanup(self.service.stop)
        for name, result in (("has_api_key", True), ("chat_provider", PROVIDER)):
            patcher = mock.patch.object(ai, name, return_value=result)
            patcher.start()
            self.addCleanup(patcher.stop)
        patcher = mock.patch.object(
            ai, "correct_transcript_batch",
            side_effect=lambda items, *args, **kwargs: [
                {"id": item["id"], "text": item["text"]} for item in items
            ],
        )
        self.correct_transcript = patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(ai, "generate_chapters", return_value=values("Automatic"))
        self.generate = patcher.start()
        self.addCleanup(patcher.stop)

    def make_job(self, kind="pipeline"):
        return store.create_processing_job(
            self.video_id, owner="local", kind=kind, auto_process=True,
            checkpoint={"download": True, "transcribe": True, "translate": True, "assets": True},
        )

    def seed_ai_chapters(self):
        job = store.create_processing_job(self.video_id, owner="local", kind="chapters",
                                           params={"expected_revision": 0})
        store.claim_processing_job(job["id"], WORKER, 60)
        saved, _ = store.publish_chapters(job["id"], WORKER, values("Previous AI"), model="old-model")
        return saved

    def change_transcript(self):
        store.update_segment(self.video_id, self.video["segments"][0]["id"], {"source_text": "Revised transcript"})

    def assert_generated(self, result):
        self.assertEqual(result["status"], "completed", result.get("error"))
        self.assertEqual(result["progress"], 100)
        self.assertEqual(result["step"], "處理完成")
        self.assertTrue(result["checkpoint"]["automatic_chapters"])
        self.generate.assert_called_once()
        saved = store.get_chapters(self.video_id)
        self.assertEqual(result["checkpoint"]["chapters_revision"], saved["revision"])
        self.assertEqual(saved["chapters"][0]["title"], "Automatic")
        self.assertEqual(saved["model"], "chapter-model")
        self.assertFalse(saved["manually_edited"])
        self.assertFalse(saved["needs_update"])
        self.assertEqual(len(self.generate.call_args.args[0]), 3)
        self.assertEqual(self.generate.call_args.args[1], 10000)
        self.assertIsNone(self.service.run_job(result["id"]))
        with store.connect() as db:
            row = db.execute("SELECT generation_job_id FROM video_chapter_revisions WHERE video_id = ? "
                             "ORDER BY revision DESC LIMIT 1", (self.video_id,)).fetchone()
        self.assertEqual(row["generation_job_id"], result["id"])

    def test_pipeline_generates_missing_chapters_and_atomically_finishes_the_parent(self):
        job = self.make_job()

        def generate(*args, **kwargs):
            attribution = usage._context.get()
            self.assertEqual(attribution["job_id"], job["id"])
            self.assertEqual(attribution["owner"], "local")
            self.assertEqual(attribution["operation"], "automatic_chapters")
            self.assertEqual(store.get_processing_job(job["id"])["progress"], 95)
            kwargs["progress"](1, 1)
            self.assertEqual(store.get_processing_job(job["id"])["progress"], 99)
            self.assertEqual(store.get_chapters(self.video_id)["revision"], 0)
            kwargs["check"]()
            return values("Automatic")

        self.generate.side_effect = generate
        result = self.service.run_job(job["id"])
        self.assert_generated(result)
        self.assertEqual(result["checkpoint"]["automatic_chapters_source"]["source_revision"],
                         store.get_video(self.video_id)["current_subtitle_revision"])

    def test_transcribe_job_also_generates_chapters(self):
        self.assert_generated(self.service.run_job(self.make_job("transcribe")["id"]))

    def test_retranscription_refreshes_ai_chapters_and_keeps_previous_revision(self):
        self.seed_ai_chapters()
        self.change_transcript()
        self.assertTrue(store.get_chapters(self.video_id)["needs_update"])
        self.assert_generated(self.service.run_job(self.make_job("transcribe")["id"]))
        history = store.list_chapter_revisions(self.video_id)
        self.assertEqual([item["revision"] for item in history], [2, 1])
        self.assertEqual(history[1]["chapters"][0]["title"], "Previous AI")

    def test_current_ai_chapters_do_not_spend_another_request(self):
        old = self.seed_ai_chapters()
        result = self.service.run_job(self.make_job()["id"])
        self.assertEqual(result["status"], "completed")
        self.assertEqual(result["checkpoint"]["automatic_chapters_skipped"], "up_to_date")
        self.generate.assert_not_called()
        self.assertEqual(store.get_chapters(self.video_id), old)

    def test_manual_chapters_are_preserved_even_when_stale(self):
        store.save_chapters(self.video_id, values("Manual"), 0)
        self.change_transcript()
        old = store.get_chapters(self.video_id)
        result = self.service.run_job(self.make_job()["id"])
        self.assertEqual(result["status"], "completed")
        self.assertEqual(result["checkpoint"]["automatic_chapters_skipped"], "manually_edited")
        self.generate.assert_not_called()
        self.assertEqual(store.get_chapters(self.video_id), old)
        self.assertTrue(old["needs_update"])

    def test_manual_edit_during_generation_wins_without_failing_transcription(self):
        def edit(*args, **kwargs):
            store.save_chapters(self.video_id, values("Manual edit wins"), 0)
            return values("Discard this AI output")

        self.generate.side_effect = edit
        result = self.service.run_job(self.make_job()["id"])
        self.assertEqual(result["status"], "completed")
        self.assertTrue(result["checkpoint"]["automatic_chapters"])
        self.assertEqual(result["checkpoint"]["automatic_chapters_skipped"], "manually_edited")
        self.assertEqual(result["checkpoint"]["chapters_revision"], 1)
        saved = store.get_chapters(self.video_id)
        self.assertEqual(saved["chapters"][0]["title"], "Manual edit wins")
        self.assertTrue(saved["manually_edited"])
        self.assertEqual(len(store.list_chapter_revisions(self.video_id)), 1)

    def test_manual_edit_before_source_capture_also_completes_without_ai(self):
        source = store.chapter_generation_source

        def edit(*args, **kwargs):
            store.save_chapters(self.video_id, values("Manual edit wins"), 0)
            return source(*args, **kwargs)

        with mock.patch.object(store, "chapter_generation_source", side_effect=edit):
            result = self.service.run_job(self.make_job()["id"])
        self.assertEqual(result["status"], "completed")
        self.assertEqual(result["checkpoint"]["automatic_chapters_skipped"], "manually_edited")
        self.generate.assert_not_called()

    def test_speech_only_configuration_skips_chapters_without_failing(self):
        with mock.patch.object(ai, "has_api_key", return_value=False), \
                mock.patch.object(ai, "chat_provider") as provider:
            result = self.service.run_job(self.make_job("transcribe")["id"])
        self.assertEqual(result["status"], "completed")
        self.assertEqual(result["progress"], 100)
        self.assertEqual(result["checkpoint"]["automatic_chapters_skipped"], "no_chat_provider")
        self.generate.assert_not_called()
        provider.assert_not_called()
        self.assertEqual(store.get_chapters(self.video_id)["revision"], 0)

    def test_download_only_pipeline_does_not_generate(self):
        job = store.create_processing_job(self.video_id, owner="local", auto_process=False,
                                           checkpoint={"download": True})
        result = self.service.run_job(job["id"])
        self.assertEqual(result["status"], "completed")
        self.assertFalse(result["checkpoint"].get("automatic_chapters"))
        self.generate.assert_not_called()

    def test_failure_preserves_old_chapters_and_retry_resumes_only_chapters(self):
        self.seed_ai_chapters()
        self.change_transcript()
        old = store.get_chapters(self.video_id)
        self.generate.side_effect = RuntimeError("Chapter provider unavailable")
        failed = self.service.run_job(self.make_job()["id"])
        self.assertEqual(failed["status"], "failed")
        self.assertEqual(store.get_chapters(self.video_id), old)
        for name in ("transcribe", "translate", "assets"):
            self.assertTrue(failed["checkpoint"][name])
        captured = failed["checkpoint"]["automatic_chapters_source"]
        self.generate.side_effect = None
        self.generate.reset_mock()
        retried = store.retry_processing_job(failed["id"], owner="local")
        self.assertEqual(retried["checkpoint"]["automatic_chapters_source"], captured)
        with mock.patch.object(server.speech, "transcribe_video") as transcribe, \
                mock.patch.object(ai, "translate_cue_batch") as translate, \
                mock.patch.object(ai, "generate_reading_assets") as assets:
            result = self.service.run_job(retried["id"])
        transcribe.assert_not_called()
        translate.assert_not_called()
        assets.assert_not_called()
        self.assert_generated(result)
        self.assertEqual(len(store.list_chapter_revisions(self.video_id)), 2)

    def test_invalid_output_does_not_replace_existing_chapters(self):
        self.seed_ai_chapters()
        self.change_transcript()
        old = store.get_chapters(self.video_id)
        self.generate.return_value = [{"title": "Invalid output"}]
        result = self.service.run_job(self.make_job()["id"])
        self.assertEqual(result["status"], "failed")
        self.assertEqual(store.get_chapters(self.video_id), old)

    def test_cancellation_during_generation_preserves_transcript_and_old_chapters(self):
        self.seed_ai_chapters()
        self.change_transcript()
        old = store.get_chapters(self.video_id)
        transcript = store.list_segments(self.video_id)
        job = self.make_job()

        def cancel(*args, **kwargs):
            store.request_job_cancel(job["id"])
            return values("Discard cancelled AI output")

        self.generate.side_effect = cancel
        result = self.service.run_job(job["id"])
        self.assertEqual(result["status"], "cancelled")
        self.assertEqual(store.get_chapters(self.video_id), old)
        self.assertEqual(store.list_segments(self.video_id), transcript)
        self.assertFalse(result["checkpoint"].get("automatic_chapters"))

    def test_source_changes_reject_output_and_retry_does_not_silently_rebase(self):
        job = self.make_job()

        def change(*args, **kwargs):
            self.change_transcript()
            return values("Discard stale AI output")

        self.generate.side_effect = change
        failed = self.service.run_job(job["id"])
        self.assertEqual(failed["status"], "failed")
        self.assertEqual(store.get_chapters(self.video_id)["revision"], 0)
        self.generate.reset_mock()
        retried = store.retry_processing_job(job["id"], owner="local")
        result = self.service.run_job(retried["id"])
        self.assertEqual(result["status"], "failed")
        self.generate.assert_not_called()
        self.assertEqual(store.get_chapters(self.video_id)["revision"], 0)

    def test_automatic_publisher_rechecks_lease_and_cancellation(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], WORKER, 60)
        source = store.chapter_generation_source(self.video_id, {"expected_revision": 0})
        params = {"expected_revision": 0, "overwrite_confirmed": True,
                  **{key: source[key] for key in
                     ("source_revision", "source_version", "source_hash", "duration_ms")}}
        store.save_job_checkpoint(job["id"], WORKER, {"automatic_chapters_source": params})
        with self.assertRaises(jobs.JobLeaseLost):
            store.publish_chapters(job["id"], "wrong-worker", values())
        with store.connect() as db:
            db.execute("UPDATE processing_jobs SET lease_expires_at = '2000-01-01' WHERE id = ?", (job["id"],))
        with self.assertRaises(jobs.JobLeaseLost):
            store.publish_chapters(job["id"], WORKER, values())
        store.request_job_cancel(job["id"])
        with self.assertRaises(jobs.JobCancelled):
            store.publish_chapters(job["id"], WORKER, values())
        self.assertEqual(store.get_chapters(self.video_id)["revision"], 0)
