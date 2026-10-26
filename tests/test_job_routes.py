import json
import threading
import unittest
from unittest import mock

from vidora import jobs, server, store

from .helpers import ApiTestCase, FakeStorage, StoreTestCase, quiet

OWNER = "local"
OTHER_OWNER = "someone@example.com"


class UrlImportRouteTests(ApiTestCase):
    def test_youtube_playlist_entries_become_independent_processing_jobs(self):
        playlist = {
            "title": "課程播放清單",
            "entries": [
                {"id": "abcdefghijk", "title": "第一課", "url": "https://www.youtube.com/watch?v=abcdefghijk"},
                {"id": "lmnopqrstuv", "title": "第二課", "url": "https://www.youtube.com/watch?v=lmnopqrstuv"},
            ],
            "skipped_count": 1,
            "truncated": False,
            "total_count": 3,
        }
        with mock.patch.object(server, "_validate_public_url", side_effect=lambda url: url), mock.patch.object(server, "is_youtube_playlist_url", return_value=True), mock.patch.object(server, "extract_youtube_playlist", return_value=playlist), mock.patch.object(server, "_start_processing_job") as start_job:
            status, payload = self.request("POST", "/api/videos/import-url", {
                "url": "https://www.youtube.com/playlist?list=PL123",
            })

        self.assertEqual(status, 202)
        self.assertEqual(payload["playlist_title"], "課程播放清單")
        self.assertEqual(payload["imported_count"], 2)
        self.assertEqual(payload["skipped_count"], 1)
        self.assertEqual(len(payload["videos"]), 2)
        self.assertEqual(len(payload["jobs"]), 2)
        self.assertEqual(start_job.call_count, 2)
        for video, job, expected_url in zip(
                payload["videos"], payload["jobs"],
                (entry["url"] for entry in playlist["entries"])):
            stored_video = store.get_video(video["id"], owner=OWNER)
            stored_job = store.get_processing_job(job["id"], owner=OWNER)
            self.assertEqual(stored_video["source_url"], expected_url)
            self.assertEqual(stored_job["video_id"], video["id"])
            self.assertEqual(stored_job["kind"], "pipeline")
            self.assertEqual(stored_job["params"]["source_url"], expected_url)

    def test_a_regular_video_url_keeps_the_single_video_response(self):
        with mock.patch.object(server, "_validate_public_url", side_effect=lambda url: url), mock.patch.object(server, "is_youtube_playlist_url", return_value=False), mock.patch.object(server, "extract_youtube_playlist") as extract, mock.patch.object(server, "_start_processing_job"):
            status, payload = self.request("POST", "/api/videos/import-url", {
                "url": "https://example.com/video.mp4",
            })
        self.assertEqual(status, 202)
        self.assertIn("video", payload)
        self.assertIn("job", payload)
        self.assertNotIn("videos", payload)
        extract.assert_not_called()
        self.assertEqual(payload["video"]["source_url"], "https://example.com/video.mp4")

    def test_playlist_extraction_errors_do_not_create_videos(self):
        with mock.patch.object(server, "_validate_public_url", side_effect=lambda url: url), mock.patch.object(server, "is_youtube_playlist_url", return_value=True), mock.patch.object(server, "extract_youtube_playlist", side_effect=ValueError("播放清單中沒有可匯入的影片。")):
            status, payload = self.request("POST", "/api/videos/import-url", {
                "url": "https://www.youtube.com/playlist?list=PL123",
            })
        self.assertEqual(status, 400)
        self.assertIn("沒有可匯入", payload["error"])


class JobApiTestCase(ApiTestCase):
    """The job routes are driven with one video that already holds media."""

    def setUp(self):
        super().setUp()
        self.storage.objects["local/media.mp4"] = b"video-bytes"
        self.video = store.create_video("測試影片", owner=OWNER)
        store.update_video(
            self.video["id"],
            {"media_key": "local/media.mp4", "filename": "v.mp4", "duration_ms": 1000},
        )

    def make_job(self, kind="pipeline", **kwargs):
        return store.create_processing_job(
            self.video["id"], owner=OWNER, kind=kind, **kwargs,
        )


class JobCreationRouteTests(JobApiTestCase):
    def test_a_new_job_is_accepted_with_202_and_its_input_revision(self):
        store.replace_segments(self.video["id"], [{"start_ms": 0, "end_ms": 500, "source_text": "a"}])
        status, payload = self.request("POST", f"/api/videos/{self.video['id']}/jobs", {"kind": "translate"})
        self.assertEqual(status, 202)
        job = payload["job"]
        self.assertEqual(job["kind"], "translate")
        self.assertEqual(job["status"], "queued")
        self.assertEqual(job["input_revision"], 1)
        self.assertEqual(job["video_id"], self.video["id"])

    def test_the_pipeline_kind_needs_media_and_an_ai_key(self):
        empty = store.create_video("沒有檔案的影片", owner=OWNER)
        status, payload = self.request("POST", f"/api/videos/{empty['id']}/jobs", {"kind": "pipeline"})
        self.assertEqual(status, 400)
        self.assertIn("上傳影片", payload["error"])
        with mock.patch.object(server.ai, "has_api_key", return_value=False):
            status, payload = self.request("POST", f"/api/videos/{self.video['id']}/jobs", {"kind": "pipeline"})
        self.assertEqual(status, 503)
        self.assertIn("OPENAI_API_KEY", payload["error"])
        self.assertIn("VIDORA_CHAT_API_KEY", payload["error"])

    def test_a_transcription_job_needs_the_speech_provider(self):
        with mock.patch.object(server.ai, "has_transcription_key", return_value=False):
            status, payload = self.request("POST", f"/api/videos/{self.video['id']}/jobs", {"kind": "transcribe"})
            self.assertEqual(status, 503)
            self.assertIn("VIDORA_TRANSCRIPTION_API_KEY", payload["error"])
            # The chat provider is configured, so translation still works.
            status, payload = self.request("POST", f"/api/videos/{self.video['id']}/jobs", {"kind": "translate"})
            self.assertEqual(status, 202)

    def test_refetch_needs_a_source_url(self):
        status, payload = self.request("POST", f"/api/videos/{self.video['id']}/jobs", {"kind": "refetch"})
        self.assertEqual(status, 400)
        self.assertIn("來源網址", payload["error"])

    def test_an_unknown_kind_is_rejected(self):
        status, payload = self.request("POST", f"/api/videos/{self.video['id']}/jobs", {"kind": "explode"})
        self.assertEqual(status, 400)
        self.assertIn("不支援的工作類型", payload["error"])

    def test_a_duplicate_submission_is_identified(self):
        first = self.make_job()
        status, payload = self.request("POST", f"/api/videos/{self.video['id']}/jobs", {"kind": "summarize"})
        self.assertEqual(status, 409)
        self.assertEqual(payload["job"]["id"], first["id"])
        self.assertIn("已在處理中", payload["error"])

    def test_jobs_of_another_owner_are_invisible(self):
        other = store.create_video("別人的影片", owner=OTHER_OWNER)
        status, _ = self.request("POST", f"/api/videos/{other['id']}/jobs", {"kind": "summarize"})
        self.assertEqual(status, 404)
        status, _ = self.request("POST", "/api/videos/does-not-exist/jobs", {"kind": "summarize"})
        self.assertEqual(status, 404)

    def test_the_job_is_visible_through_the_job_list(self):
        job = self.make_job()
        status, payload = self.request("GET", "/api/jobs?active=1")
        self.assertEqual(status, 200)
        self.assertEqual([item["id"] for item in payload["jobs"]], [job["id"]])
        self.assertEqual(payload["jobs"][0]["video_title"], "測試影片")


class JobReadAndLogRouteTests(JobApiTestCase):
    def test_a_job_can_be_read_by_id(self):
        job = self.make_job()
        status, payload = self.request("GET", f"/api/jobs/{job['id']}")
        self.assertEqual((status, payload["job"]["id"]), (200, job["id"]))
        self.assertEqual(payload["job"]["checkpoint"], {})
        self.assertEqual(payload["job"]["params"], {})

    def test_an_unknown_or_foreign_job_returns_404(self):
        job = self.make_job()
        with store.connect() as db:
            db.execute("UPDATE processing_jobs SET owner = ? WHERE id = ?", (OTHER_OWNER, job["id"]))
        for path in (f"/api/jobs/{job['id']}", f"/api/jobs/{job['id']}/logs"):
            status, _ = self.request("GET", path)
            self.assertEqual(status, 404, path)
        status, _ = self.request("GET", "/api/jobs/unknown-job")
        self.assertEqual(status, 404)

    def test_logs_expose_stages_and_respect_the_limit(self):
        job = self.make_job()
        store.add_job_event(job["id"], "開始轉錄。", stage="轉錄語音")
        store.add_job_event(job["id"], "翻譯失敗。", level="error", stage="翻譯字幕")
        status, payload = self.request("GET", f"/api/jobs/{job['id']}/logs")
        self.assertEqual(status, 200)
        self.assertEqual(
            [event["message"] for event in payload["events"]],
            ["工作已排入佇列。", "開始轉錄。", "翻譯失敗。"],
        )
        self.assertEqual(payload["events"][-1]["level"], "error")
        status, payload = self.request("GET", f"/api/jobs/{job['id']}/logs?limit=2")
        self.assertEqual(len(payload["events"]), 2)
        status, payload = self.request("GET", f"/api/jobs/{job['id']}/logs?limit=nonsense")
        self.assertEqual(len(payload["events"]), 3)

    def test_logs_hide_credentials(self):
        job = self.make_job()
        store.add_job_event(job["id"], "下載失敗 https://example.com/v.mp4?token=leakme")
        status, payload = self.request("GET", f"/api/jobs/{job['id']}/logs")
        self.assertEqual(status, 200)
        self.assertNotIn("leakme", json.dumps(payload))


class JobActionRouteTests(JobApiTestCase):
    def test_cancel_is_idempotent_and_keeps_the_job(self):
        job = self.make_job()
        status, payload = self.request("POST", f"/api/jobs/{job['id']}/cancel")
        self.assertEqual((status, payload["job"]["status"]), (200, "cancelled"))
        status, payload = self.request("POST", f"/api/jobs/{job['id']}/cancel")
        self.assertEqual((status, payload["job"]["status"]), (200, "cancelled"))
        status, _ = self.request("POST", f"/api/jobs/{job['id']}/cancel")
        self.assertEqual(status, 200)

    def test_a_finished_job_cannot_be_cancelled(self):
        job = self.make_job()
        store.claim_processing_job(job["id"], "worker:1:x", 60)
        store.finish_processing_job(job["id"], "worker:1:x", "completed")
        status, payload = self.request("POST", f"/api/jobs/{job['id']}/cancel")
        self.assertEqual(status, 409)
        self.assertIn("已結束", payload["error"])

    def test_retry_creates_a_new_job_and_only_after_failure(self):
        job = self.make_job(language="zh")
        status, payload = self.request("POST", f"/api/jobs/{job['id']}/retry")
        self.assertEqual(status, 409)
        self.assertIn("重試", payload["error"])
        store.claim_processing_job(job["id"], "worker:1:x", 60)
        store.finish_processing_job(job["id"], "worker:1:x", "failed", error="boom")
        status, payload = self.request("POST", f"/api/jobs/{job['id']}/retry")
        self.assertEqual(status, 202)
        self.assertNotEqual(payload["job"]["id"], job["id"])
        self.assertEqual(payload["job"]["language"], "zh")
        self.assertEqual(payload["job"]["status"], "queued")

    def test_actions_on_a_foreign_job_are_not_found(self):
        job = self.make_job()
        with store.connect() as db:
            db.execute("UPDATE processing_jobs SET owner = ? WHERE id = ?", (OTHER_OWNER, job["id"]))
        for action in ("retry", "cancel"):
            status, _ = self.request("POST", f"/api/jobs/{job['id']}/{action}")
            self.assertEqual(status, 404, action)


class PipelineHandlerTests(StoreTestCase):
    """Runs the real pipeline stages with the network and AI calls stubbed out."""

    def setUp(self):
        super().setUp()
        self.storage = FakeStorage()
        patcher = mock.patch.object(server, "storage_instance", self.storage)
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(server.ai, "has_transcription_key", return_value=True)
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(server.ai, "translate_title", return_value="")
        patcher.start()
        self.addCleanup(patcher.stop)

    def make_service(self):
        service = jobs.JobService(
            concurrency=1,
            handlers={kind: server._run_video_job for kind in server.JOB_STEPS},
            logger=quiet,
        )
        self.addCleanup(service.stop)
        return service

    def test_a_download_job_switches_the_source_and_keeps_the_check_point(self):
        video = store.create_video("舊影片", owner=OWNER)
        job = store.create_processing_job(
            video["id"], auto_process=False, owner=OWNER, kind="pipeline",
            params={"source_url": "https://example.com/v"},
        )
        source = self.make_source(b"fresh-bytes")
        service = self.make_service()
        with mock.patch.object(server, "download_video", return_value=("新影片", 1234, source)) as download:
            finished = service.run_job(job["id"])
        self.assertEqual(download.call_count, 1)
        self.assertEqual(finished["status"], "completed")
        self.assertEqual(finished["step"], "影片已下載")
        self.assertEqual(finished["progress"], 100)
        self.assertTrue(finished["checkpoint"]["download"])
        self.assertFalse(finished["checkpoint"].get("transcribe"))
        updated = store.get_video(video["id"], owner=OWNER)
        self.assertEqual((updated["title"], updated["duration_ms"]), ("新影片", 1234))
        self.assertEqual(updated["source_url"], "https://example.com/v")
        self.assertEqual(self.storage.objects[updated["media_key"]], b"fresh-bytes")
        self.assertEqual(finished["result_asset_id"], store.latest_media_asset_id(video["id"]))

    def test_a_retry_that_already_downloaded_does_not_download_again(self):
        video = store.create_video("舊影片", owner=OWNER)
        video = store.update_video(video["id"], {"media_key": "local/old.mp4", "filename": "old.mp4"})
        self.storage.objects["local/old.mp4"] = b"old"
        job = store.create_processing_job(
            video["id"], auto_process=False, owner=OWNER, kind="pipeline",
            params={"source_url": "https://example.com/v"}, checkpoint={"download": True},
        )
        service = self.make_service()
        with mock.patch.object(server, "download_video") as download:
            finished = service.run_job(job["id"])
        download.assert_not_called()
        self.assertEqual(finished["status"], "completed")
        self.assertEqual(store.get_video(video["id"], owner=OWNER)["filename"], "old.mp4")

    def test_a_download_job_translates_the_imported_title(self):
        video = store.create_video("舊影片", owner=OWNER)
        job = store.create_processing_job(
            video["id"], auto_process=False, owner=OWNER, kind="pipeline",
            params={"source_url": "https://example.com/v"},
        )
        source = self.make_source(b"fresh-bytes")
        service = self.make_service()
        with mock.patch.object(server, "download_video",
                              return_value=("Introduction to Deep Learning", 1234, source)), \
                mock.patch.object(server.ai, "has_api_key", return_value=True), \
                mock.patch.object(server.ai, "translate_title",
                                  return_value="深度學習導論") as translate:
            finished = service.run_job(job["id"])
        self.assertEqual(finished["status"], "completed")
        translate.assert_called_once_with("Introduction to Deep Learning")
        updated = store.get_video(video["id"], owner=OWNER)
        self.assertEqual(updated["title"], "Introduction to Deep Learning")
        self.assertEqual(updated["translated_title"], "深度學習導論")

    def test_the_assets_stage_backfills_a_missing_title_translation(self):
        video = store.create_video("Introduction to Deep Learning", owner=OWNER)
        store.replace_segments(video["id"], [
            {"start_ms": 0, "end_ms": 500, "source_text": "hello", "translated_text": "你好"},
        ], owner=OWNER)
        job = store.create_processing_job(video["id"], owner=OWNER, kind="summarize")
        service = self.make_service()
        with mock.patch.object(server.ai, "has_api_key", return_value=True), \
                mock.patch.object(server.ai, "translate_title",
                                  return_value="深度學習導論") as translate, \
                mock.patch.object(server.ai, "generate_reading_assets", return_value={"intro_zh": "簡介"}):
            finished = service.run_job(job["id"])
        self.assertEqual(finished["status"], "completed")
        translate.assert_called_once_with("Introduction to Deep Learning")
        self.assertEqual(
            store.get_video(video["id"], owner=OWNER)["translated_title"], "深度學習導論",
        )

    def test_refetch_without_a_source_url_fails_clearly(self):
        video = store.create_video("影片", owner=OWNER)
        job = store.create_processing_job(video["id"], owner=OWNER, kind="refetch")
        finished = self.make_service().run_job(job["id"])
        self.assertEqual(finished["status"], "failed")
        self.assertIn("來源網址", finished["error"])

    def test_auto_process_runs_every_stage_and_saves_a_check_point(self):
        self.storage.objects["local/media.mp4"] = b"video-bytes"
        video = store.create_video("影片", owner=OWNER)
        store.update_video(video["id"], {
            "media_key": "local/media.mp4", "filename": "v.mp4", "duration_ms": 1000,
        })
        job = store.create_processing_job(video["id"], auto_process=True, owner=OWNER)
        segments = [
            {"start_ms": 0, "end_ms": 500, "source_text": "hello"},
            {"start_ms": 500, "end_ms": 900, "source_text": "world"},
        ]
        service = self.make_service()
        with mock.patch.object(server.ai, "has_api_key", return_value=True), \
                mock.patch.object(server.speech, "transcribe_video",
                                  return_value=(segments, "en")) as transcribe, \
                mock.patch.object(server.ai, "translate_cue_batch", side_effect=self.fake_translate) as translate, \
                mock.patch.object(server.ai, "generate_reading_assets", return_value={"intro_zh": "簡介"}):
            finished = service.run_job(job["id"])
        self.assertEqual(transcribe.call_count, 1)
        self.assertEqual(translate.call_count, 1)
        self.assertEqual(finished["status"], "completed")
        self.assertEqual(finished["step"], "處理完成")
        checkpoint = finished["checkpoint"]
        self.assertTrue(checkpoint["transcribe"])
        self.assertTrue(checkpoint["translate"])
        self.assertTrue(checkpoint["assets"])
        self.assertEqual(checkpoint["translated_batches"], 1)
        self.assertEqual(checkpoint["subtitle_revision"], 2)  # the batch write bumps it
        segments = store.list_segments(video["id"])
        self.assertEqual(
            [segment["translated_text"] for segment in segments], ["譯:hello", "譯:world"],
        )
        self.assertEqual(store.get_reading_assets(video["id"])["intro_zh"]["body"], "簡介")

    def make_media_video_with_media(self):
        self.storage.objects["local/media.mp4"] = b"video-bytes"
        video = store.create_video("影片", owner=OWNER)
        store.update_video(video["id"], {
            "media_key": "local/media.mp4", "filename": "v.mp4", "duration_ms": 1000,
        })
        return video

    def run_with_transcriber(self, video, transcribe_result):
        job = store.create_processing_job(video["id"], auto_process=True, owner=OWNER)
        service = self.make_service()
        with mock.patch.object(server.ai, "has_api_key", return_value=True), \
                mock.patch.object(server.speech, "transcribe_video",
                                  return_value=transcribe_result) as transcribe, \
                mock.patch.object(server.ai, "translate_cue_batch", side_effect=self.fake_translate), \
                mock.patch.object(server.ai, "generate_reading_assets", return_value={"intro_zh": "簡介"}):
            finished = service.run_job(job["id"])
        return job, finished, transcribe

    def test_completed_transcription_clips_survive_failure_and_are_reused_on_retry(self):
        video = self.make_media_video_with_media()
        store.replace_segments(video["id"], [
            {"start_ms": 0, "end_ms": 400, "source_text": "existing subtitle"},
        ], owner=OWNER)
        job = store.create_processing_job(video["id"], owner=OWNER, kind="transcribe")
        first_clip = {"start_ms": 0, "end_ms": 500, "source_text": "saved clip"}
        second_clip = {"start_ms": 500, "end_ms": 900, "source_text": "retried clip"}
        calls = []

        def transcribe(path, duration_ms, language, candidates=None, **kwargs):
            calls.append(kwargs)
            if len(calls) == 1:
                kwargs["on_clip_complete"](0, 0, 0.5, [first_clip], "en")
                raise server.speech.TranscriptionClipError(
                    1, 0.5, 1, 4, RuntimeError("provider quota exhausted"),
                )
            self.assertEqual(kwargs["completed_clips"], {"0": {"segments": [first_clip], "detected": "en"}})
            return [first_clip, second_clip], "en"

        service = self.make_service()
        with mock.patch.object(server.admin, "transcription_retry_settings", return_value={
            "transcription_retry_count": 2,
            "transcription_retry_delay_seconds": 0.25,
        }), mock.patch.object(server.speech, "transcribe_video", side_effect=transcribe):
            failed = service.run_job(job["id"])
            self.assertEqual(failed["status"], "failed")
            self.assertIn("provider quota exhausted", failed["error"])
            self.assertEqual(failed["checkpoint"]["transcription_partial"]["clips"]["0"]["segments"], [first_clip])
            self.assertEqual(
                [item["source_text"] for item in store.list_segments(video["id"])],
                ["existing subtitle"],
            )

            retry = store.retry_processing_job(job["id"], owner=OWNER)
            completed = service.run_job(retry["id"])

        self.assertEqual(completed["status"], "completed")
        self.assertNotIn("transcription_partial", completed["checkpoint"])
        self.assertEqual(len(calls), 2)
        for call in calls:
            self.assertEqual(call["max_retries"], 2)
            self.assertEqual(call["retry_delay_seconds"], 0.25)
        self.assertEqual(
            [item["source_text"] for item in store.list_segments(video["id"])],
            ["saved clip", "retried clip"],
        )

    def test_progress_moves_while_the_clips_are_transcribed(self):
        video = self.make_media_video_with_media()
        job = store.create_processing_job(video["id"], owner=OWNER, kind="transcribe")
        seen = []

        def transcribe(path, duration_ms, language, candidates=None, on_progress=None, **kwargs):
            self.assertIsNotNone(on_progress)
            on_progress(0, 4)
            seen.append(store.get_processing_job(job["id"], owner=OWNER)["progress"])
            for done in range(1, 5):
                on_progress(done, 4)
                seen.append(store.get_processing_job(job["id"], owner=OWNER)["progress"])
            return [{"start_ms": 0, "end_ms": 500, "source_text": "hello"}], "en"

        service = self.make_service()
        with mock.patch.object(server.speech, "transcribe_video", side_effect=transcribe):
            finished = service.run_job(job["id"])
        self.assertEqual(finished["status"], "completed")
        self.assertGreater(seen[0], 20, "the percentage must leave the start marker once clips are known")
        self.assertEqual(seen, sorted(seen), "progress must never move backwards")
        self.assertEqual(len(set(seen)), len(seen), "every clip must advance the percentage")
        self.assertLess(max(seen), finished["progress"], "the stage keeps a higher value for completion")

    def test_a_fixed_language_reaches_the_transcriber(self):
        video = self.make_media_video_with_media()
        store.update_language(video["id"], {"mode": "fixed", "ids": ["es-MX"]}, owner=OWNER)
        _, finished, transcribe = self.run_with_transcriber(video, ([], ""))
        self.assertEqual(transcribe.call_args.args[2], "es", "the provider must receive the base code")
        self.assertIsNone(transcribe.call_args.kwargs["candidates"])
        self.assertEqual(finished["status"], "failed")
        self.assertIn("沒有偵測到可轉錄的語音", finished["error"])

    def test_candidate_languages_are_verified_against_the_detected_one(self):
        video = self.make_media_video_with_media()
        store.update_language(video["id"], {"mode": "candidates", "ids": ["ja", "ko"]}, owner=OWNER)
        segments = [{"start_ms": 0, "end_ms": 500, "source_text": "こんにちは"}]
        job, finished, transcribe = self.run_with_transcriber(video, (segments, "ja"))
        self.assertEqual(transcribe.call_args.args[2], "", "candidate mode must let the provider detect")
        self.assertEqual(transcribe.call_args.kwargs["candidates"], ["ja", "ko"])
        self.assertEqual(finished["status"], "completed")
        stored = store.get_video(video["id"], owner=OWNER)
        self.assertEqual(stored["language"]["detected"], "ja")
        self.assertFalse(stored["language"]["mismatch"])
        self.assertFalse(any(
            "不在候選清單" in event["message"] for event in store.list_job_events(job["id"])
        ))

    def test_a_detected_language_outside_the_candidates_is_flagged(self):
        video = self.make_media_video_with_media()
        store.update_language(video["id"], {"mode": "candidates", "ids": ["ja", "ko"]}, owner=OWNER)
        segments = [{"start_ms": 0, "end_ms": 500, "source_text": "hello"}]
        job, finished, _ = self.run_with_transcriber(video, (segments, "en"))
        self.assertEqual(finished["status"], "completed")
        stored = store.get_video(video["id"], owner=OWNER)
        self.assertEqual(stored["language"]["detected"], "en")
        self.assertTrue(stored["language"]["mismatch"], "a mismatch must not be hidden")
        self.assertTrue(any(
            "不在候選清單" in event["message"] for event in store.list_job_events(job["id"])
        ))

    def test_the_job_snapshots_the_language_selection(self):
        video = store.create_video("影片", owner=OWNER)
        store.update_language(video["id"], {"mode": "candidates", "ids": ["ja", "ko"]}, owner=OWNER)
        job = store.create_processing_job(
            video["id"], owner=OWNER, kind="pipeline",
            params={"language": {"mode": "fixed", "ids": ["en"]}},
        )
        store.update_language(video["id"], {"mode": "auto", "ids": []}, owner=OWNER)
        self.assertEqual(job["params"]["language"], {"mode": "fixed", "ids": ["en"]})

    @staticmethod
    def translation_results(batch):
        results = []
        for item in batch:
            text = f"譯:{item['source_text']}"
            segment_id = int(item["id"])
            results.append({
                "id": segment_id,
                "text": text,
                "cues": [{
                    "text": text,
                    "start_ms": int(item["start_ms"]),
                    "end_ms": int(item["end_ms"]),
                    "source_segment_ids": [segment_id],
                    "source_word_ranges": [],
                }],
            })
        return results

    def fake_translate(self, batch, glossary, context):
        return self.translation_results(batch)

    def make_media_video(self, cues):
        self.storage.objects["local/media.mp4"] = b"video-bytes"
        video = store.create_video("影片", owner=OWNER)
        store.update_video(video["id"], {
            "media_key": "local/media.mp4", "filename": "v.mp4", "duration_ms": 1000,
        })
        if cues:
            store.replace_segments(video["id"], cues)
        return video

    @staticmethod
    def cues(count):
        return [
            {"start_ms": index * 100, "end_ms": index * 100 + 90, "source_text": f"line {index}"}
            for index in range(count)
        ]

    def run_translate_only_job(self):
        """A job whose transcription is already done, so only the batches run."""
        video = self.make_media_video(self.cues(25))
        revision = store.get_video(video["id"], owner=OWNER)["current_subtitle_revision"]
        job = store.create_processing_job(
            video["id"], auto_process=True, owner=OWNER,
            checkpoint={"transcribe": True, "subtitle_revision": revision},
        )
        return video, job, revision

    def run_translate_attempt(self, job_id, translate_side_effect):
        service = self.make_service()
        with mock.patch.object(server.ai, "has_api_key", return_value=True), \
                mock.patch.object(server.speech, "transcribe_video") as transcribe, \
                mock.patch.object(server.ai, "translate_cue_batch", side_effect=translate_side_effect) as translate, \
                mock.patch.object(server.ai, "generate_reading_assets", return_value={"intro_zh": "簡介"}):
            finished = service.run_job(job_id)
        transcribe.assert_not_called()
        return finished, translate

    @staticmethod
    def fail_on_the_second_batch(calls):
        def translate(batch, glossary, context):
            calls.append(len(batch))
            if len(calls) > 1:
                raise RuntimeError("模型暫時無法使用。")
            return PipelineHandlerTests.translation_results(batch)
        return translate

    def test_an_interrupted_attempt_resumes_from_the_saved_batch(self):
        video, job, revision = self.run_translate_only_job()
        calls = []

        def vanish_on_the_second_batch(batch, glossary, context):
            calls.append(len(batch))
            if len(calls) > 1:
                store.requeue_jobs([job["id"]])  # the worker stopped mid-job
                raise jobs.JobLeaseLost("worker vanished")
            return self.translation_results(batch)

        interrupted, _ = self.run_translate_attempt(job["id"], vanish_on_the_second_batch)
        self.assertIsNone(interrupted)
        self.assertEqual(calls, [20, 5])
        interrupted = store.get_processing_job(job["id"], owner=OWNER)
        self.assertEqual(interrupted["status"], "queued")
        self.assertEqual(interrupted["checkpoint"]["translated_batches"], 1)
        self.assertEqual(interrupted["checkpoint"]["subtitle_revision"], revision + 1)

        resumed, translate = self.run_translate_attempt(job["id"], self.fake_translate)
        self.assertEqual(translate.call_count, 1)  # the finished batch is not redone
        self.assertEqual(len(translate.call_args[0][0]), 5)
        self.assertEqual(translate.call_args[0][0][-1]["source_text"], "line 24")
        self.assertEqual(resumed["status"], "completed")
        self.assertEqual(resumed["checkpoint"]["translated_batches"], 2)
        translated = [segment["translated_text"] for segment in store.list_segments(video["id"])]
        self.assertEqual(len(translated), 25)
        self.assertEqual(
            (translated[0], translated[19], translated[24]),
            ("譯:line 0", "譯:line 19", "譯:line 24"),
        )

    def test_a_retry_of_a_failed_job_resumes_the_finished_batches(self):
        video, job, _ = self.run_translate_only_job()
        failed, _ = self.run_translate_attempt(job["id"], self.fail_on_the_second_batch([]))
        self.assertEqual(failed["status"], "failed")
        retried = store.retry_processing_job(job["id"], owner=OWNER)
        self.assertEqual(retried["checkpoint"]["translated_batches"], 1)
        finished, translate = self.run_translate_attempt(retried["id"], self.fake_translate)
        self.assertEqual(translate.call_count, 1)
        self.assertEqual(finished["status"], "completed")
        translated = [segment["translated_text"] for segment in store.list_segments(video["id"])]
        self.assertEqual(len([text for text in translated if text]), 25)

    def test_rewritten_subtitles_restart_the_translation(self):
        video, job, _ = self.run_translate_only_job()
        failed, _ = self.run_translate_attempt(job["id"], self.fail_on_the_second_batch([]))
        self.assertEqual(failed["checkpoint"]["translated_batches"], 1)
        store.replace_segments(video["id"], self.cues(25))
        retried = store.retry_processing_job(job["id"], owner=OWNER)
        finished, translate = self.run_translate_attempt(retried["id"], self.fake_translate)
        self.assertEqual(translate.call_count, 2)  # the previously finished batch is redone
        self.assertEqual(finished["checkpoint"]["translated_batches"], 2)
        messages = [event["message"] for event in store.list_job_events(retried["id"])]
        self.assertTrue(any("改寫" in message for message in messages))

    def test_a_cancelled_job_stops_before_the_next_stage(self):
        self.storage.objects["local/media.mp4"] = b"video-bytes"
        video = store.create_video("影片", owner=OWNER)
        store.update_video(video["id"], {
            "media_key": "local/media.mp4", "filename": "v.mp4", "duration_ms": 1000,
        })
        job = store.create_processing_job(video["id"], auto_process=True, owner=OWNER)
        service = self.make_service()

        def cancel_after_transcribe(path, duration_ms, language, candidates=None, on_progress=None, **kwargs):
            store.request_job_cancel(job["id"], owner=OWNER)
            return [{"start_ms": 0, "end_ms": 500, "source_text": "hello"}], ""

        with mock.patch.object(server.ai, "has_api_key", return_value=True), \
                mock.patch.object(server.speech, "transcribe_video", side_effect=cancel_after_transcribe), \
                mock.patch.object(server.ai, "translate_cue_batch") as translate:
            finished = service.run_job(job["id"])
        translate.assert_not_called()
        self.assertEqual(finished["status"], "cancelled")
        self.assertTrue(finished["checkpoint"]["transcribe"])
        self.assertEqual(len(store.list_segments(video["id"])), 1)
