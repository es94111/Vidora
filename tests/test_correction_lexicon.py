"""轉錄校正詞庫的資料層、API 與工作整合測試（G05）。"""
import time
import unittest
from unittest import mock

from vidora import jobs, server, store

from .helpers import ApiTestCase, StoreTestCase, quiet

# Auth is off in the API tests, so the loopback owner is server.LOCAL_OWNER.
OWNER = server.LOCAL_OWNER
OTHER_OWNER = "bob@example.com"


def rule(source, target, note=""):
    return {"source": source, "target": target, "note": note}


class CorrectionLexiconStoreTests(StoreTestCase):
    def test_a_new_account_has_no_rules(self):
        lexicon = store.get_correction_lexicon(OWNER)
        self.assertEqual(lexicon["entries"], [])
        self.assertEqual(lexicon["revision"], 0)
        self.assertEqual(lexicon["limit"], 200)
        self.assertEqual(lexicon["max_field_length"], 120)

    def test_rules_round_trip_and_are_sorted(self):
        saved = store.save_correction_lexicon(OWNER, [rule("Vidora", "維多拉"), rule("API", "介面")])
        self.assertEqual([item["source"] for item in saved["entries"]], ["API", "Vidora"])
        self.assertEqual(saved["revision"], 1)

    def test_case_variants_are_two_different_rules(self):
        saved = store.save_correction_lexicon(OWNER, [rule("cat", "貓"), rule("Cat", "貓科")])
        self.assertEqual([item["source"] for item in saved["entries"]], ["Cat", "cat"])

    def test_a_stale_revision_refuses_to_save(self):
        first = store.save_correction_lexicon(OWNER, [rule("A", "甲")])
        stale = store.save_correction_lexicon(OWNER, [rule("B", "乙")], base_revision=0)
        self.assertIsNone(stale)
        self.assertEqual([item["source"] for item in store.get_correction_lexicon(OWNER)["entries"]], ["A"])
        second = store.save_correction_lexicon(OWNER, [rule("B", "乙")], base_revision=first["revision"])
        self.assertEqual(second["revision"], 2)

    def test_an_empty_save_clears_the_rules_but_keeps_the_revision(self):
        store.save_correction_lexicon(OWNER, [rule("A", "甲")])
        cleared = store.save_correction_lexicon(OWNER, [])
        self.assertEqual(cleared["entries"], [])
        self.assertEqual(cleared["revision"], 2)

    def test_other_accounts_never_see_the_rules(self):
        store.save_correction_lexicon(OWNER, [rule("私有", "私")])
        self.assertEqual(store.get_correction_lexicon(OTHER_OWNER)["entries"], [])

    def test_too_long_a_rule_is_refused(self):
        with self.assertRaises(ValueError):
            store.save_correction_lexicon(OWNER, [rule("x" * 121, "y")])

    def test_the_snapshot_carries_the_revision_and_the_rules(self):
        store.save_correction_lexicon(OWNER, [rule("Vidora", "維多拉")])
        snapshot = store.correction_snapshot(OWNER)
        self.assertEqual(snapshot["revision"], 1)
        self.assertEqual(snapshot["rules"], [{"source": "Vidora", "target": "維多拉", "note": ""}])
        # A snapshot keeps working after the account rules changed.
        store.save_correction_lexicon(OWNER, [rule("其他", "他")])
        self.assertEqual(
            store.resolve_corrections(OWNER, snapshot),
            [{"source": "Vidora", "target": "維多拉", "note": ""}],
        )

    def test_resolving_without_a_snapshot_uses_the_live_rules(self):
        store.save_correction_lexicon(OWNER, [rule("Vidora", "維多拉")])
        self.assertEqual(store.resolve_corrections(OWNER, None)[0]["target"], "維多拉")


class ApplyCorrectionRulesTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=OWNER)
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 500, "source_text": "Vidora 很好", "translated_text": ""},
            {"start_ms": 500, "end_ms": 900, "source_text": "沒有命中", "translated_text": ""},
        ])

    def test_a_match_rewrites_the_cue_and_bumps_the_revision(self):
        before = store.get_video(self.video["id"], owner=OWNER)["current_subtitle_revision"]
        result = store.apply_correction_rules(self.video["id"], [rule("Vidora", "維多拉")], owner=OWNER)
        self.assertEqual(result["changed"], 1)
        self.assertEqual(result["revision"], before + 1)
        segments = store.list_segments(self.video["id"], owner=OWNER)
        self.assertEqual(segments[0]["source_text"], "維多拉 很好")
        self.assertEqual(segments[1]["source_text"], "沒有命中")

    def test_the_uncorrected_text_is_kept_as_a_version(self):
        store.apply_correction_rules(self.video["id"], [rule("Vidora", "維多拉")], owner=OWNER)
        versions = store.list_transcript_versions(self.video["id"], owner=OWNER)
        self.assertTrue(versions, "the raw transcription must stay readable")
        detail = store.get_transcript_version(self.video["id"], versions[0]["id"], owner=OWNER)
        self.assertEqual(detail["segments"][0]["source_text"], "Vidora 很好")

    def test_a_single_pass_never_chains_rules(self):
        result = store.apply_correction_rules(
            self.video["id"], [rule("Vidora", "維多拉"), rule("維多拉", "維多拉公司")], owner=OWNER,
        )
        self.assertEqual(result["changed"], 1)
        self.assertEqual(
            store.list_segments(self.video["id"], owner=OWNER)[0]["source_text"], "維多拉 很好",
        )

    def test_no_match_does_not_create_a_revision(self):
        before = store.get_video(self.video["id"], owner=OWNER)["current_subtitle_revision"]
        result = store.apply_correction_rules(self.video["id"], [rule("cat", "貓")], owner=OWNER)
        self.assertEqual(result["changed"], 0)
        self.assertEqual(result["revision"], before)
        self.assertEqual(store.list_transcript_versions(self.video["id"], owner=OWNER), [])

    def test_an_empty_rule_set_is_a_no_op(self):
        before = store.get_video(self.video["id"], owner=OWNER)["current_subtitle_revision"]
        result = store.apply_correction_rules(self.video["id"], [], owner=OWNER)
        self.assertEqual(result["changed"], 0)
        self.assertEqual(result["revision"], before)

    def test_correction_marks_reading_assets_as_stale(self):
        store.save_reading_assets(
            self.video["id"], {"intro_zh": "舊簡介"}, owner=OWNER, source_revision=1,
        )
        store.apply_correction_rules(self.video["id"], [rule("Vidora", "維多拉")], owner=OWNER)
        status = store.reading_status(self.video["id"])
        self.assertTrue(status["needs_update"])
        self.assertIn("intro_zh", status["stale_kinds"])

    def test_another_owner_cannot_correct_the_cues(self):
        self.assertIsNone(
            store.apply_correction_rules(self.video["id"], [rule("Vidora", "維多拉")], owner=OTHER_OWNER)
        )
        self.assertEqual(
            store.list_segments(self.video["id"], owner=OWNER)[0]["source_text"], "Vidora 很好",
        )


class CorrectionLexiconApiTests(ApiTestCase):
    def test_the_rule_book_round_trips_through_the_api(self):
        status, payload = self.request("PUT", "/api/correction-lexicon", {
            "entries": [rule("Vidora", "維多拉")], "revision": 0,
        })
        self.assertEqual(status, 200)
        self.assertEqual(payload["revision"], 1)
        self.assertEqual(payload["limit"], 200)
        status, payload = self.request("GET", "/api/correction-lexicon")
        self.assertEqual(status, 200)
        self.assertEqual(payload["entries"][0]["target"], "維多拉")

    def test_a_stale_revision_returns_409_with_the_remote_rules(self):
        self.request("PUT", "/api/correction-lexicon", {"entries": [rule("A", "甲")], "revision": 0})
        status, payload = self.request("PUT", "/api/correction-lexicon", {
            "entries": [rule("B", "乙")], "revision": 0,
        })
        self.assertEqual(status, 409)
        self.assertIn("其他分頁", payload["error"])
        self.assertEqual(payload["correction_lexicon"]["revision"], 1)
        self.assertEqual(payload["correction_lexicon"]["entries"][0]["source"], "A")

    def test_an_invalid_payload_is_rejected(self):
        status, payload = self.request("PUT", "/api/correction-lexicon", {"entries": "不是清單"})
        self.assertEqual(status, 400)
        status, payload = self.request("PUT", "/api/correction-lexicon", {
            "entries": [rule("x" * 121, "y")],
        })
        self.assertEqual(status, 400)
        self.assertIn("120", payload["error"])

    def test_the_translation_glossary_is_untouched(self):
        store.save_lexicon(OWNER, [{"source": "Vidora", "target": "維多拉", "note": ""}])
        status, payload = self.request("GET", "/api/lexicon")
        self.assertEqual(status, 200)
        self.assertEqual(payload["entries"][0]["source"], "Vidora")
        status, payload = self.request("GET", "/api/correction-lexicon")
        self.assertEqual(payload["entries"], [], "the two rule books must stay separate")


class CorrectionJobIntegrationTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.storage.objects["local/media.mp4"] = b"video-bytes"
        self.video = store.create_video("測試影片", owner=OWNER)
        store.update_video(self.video["id"], {
            "media_key": "local/media.mp4", "filename": "v.mp4", "duration_ms": 1000,
        })
        patcher = mock.patch.object(server.ai, "generate_chapters", return_value=[
            {"id": "corrected", "title": "校正後的小節", "points": [], "start_ms": 0, "end_ms": 1000},
        ])
        self.generate_chapters = patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(
            server.ai, "correct_transcript_batch",
            side_effect=lambda items, *args, **kwargs: [
                {"id": item["id"], "text": item["text"]} for item in items
            ],
        )
        self.correct_transcript = patcher.start()
        self.addCleanup(patcher.stop)

    def make_service(self):
        service = jobs.JobService(concurrency=1, poll_seconds=0.01, logger=quiet)
        for kind in server.JOB_STEPS:
            service.register(kind, server._run_video_job)
        return service

    def test_a_new_job_pins_the_rules_it_started_with(self):
        store.save_correction_lexicon(OWNER, [rule("Vidora", "維多拉")])
        status, payload = self.request("POST", f"/api/videos/{self.video['id']}/jobs", {"kind": "transcribe"})
        self.assertEqual(status, 202)
        snapshot = payload["job"]["params"]["corrections"]
        self.assertEqual(snapshot["revision"], 1)
        self.assertEqual(snapshot["rules"][0]["source"], "Vidora")
        # Changing the account rules afterwards must not change the queued job.
        store.save_correction_lexicon(OWNER, [rule("別的字", "別")])
        stored = store.get_processing_job(payload["job"]["id"], owner=OWNER)
        self.assertEqual(stored["params"]["corrections"]["rules"][0]["source"], "Vidora")

    def test_a_translation_job_does_not_pin_the_rules(self):
        status, payload = self.request("POST", f"/api/videos/{self.video['id']}/jobs", {"kind": "translate"})
        self.assertEqual(status, 202)
        self.assertNotIn("corrections", payload["job"]["params"])

    def run_transcribe_job(self, segments):
        job = store.create_processing_job(
            self.video["id"], owner=OWNER, kind="transcribe",
            corrections=store.correction_snapshot(OWNER),
        )
        service = self.make_service()
        with mock.patch.object(server.speech, "transcribe_video", return_value=(segments, "en")):
            finished = service.run_job(job["id"])
        return job, finished

    def test_corrections_run_before_translation(self):
        store.save_correction_lexicon(OWNER, [rule("Vidora", "維多拉")])
        segments = [{"start_ms": 0, "end_ms": 500, "source_text": "Vidora 很好"}]
        job, finished = self.run_transcribe_job(segments)
        self.assertEqual(finished["status"], "completed")
        self.assertEqual(
            store.list_segments(self.video["id"], owner=OWNER)[0]["source_text"], "維多拉 很好",
        )
        self.generate_chapters.assert_called_once()
        self.assertEqual(self.generate_chapters.call_args.args[0][0]["source_text"], "維多拉 很好")
        messages = [event["message"] for event in store.list_job_events(job["id"], owner=OWNER)]
        self.assertTrue(
            any("轉錄校正詞庫 r1" in message for message in messages),
            f"the job log must say what was corrected: {messages}",
        )

    def test_a_job_without_matching_rules_still_completes(self):
        store.save_correction_lexicon(OWNER, [rule("cat", "貓")])
        segments = [{"start_ms": 0, "end_ms": 500, "source_text": "沒有命中"}]
        job, finished = self.run_transcribe_job(segments)
        self.assertEqual(finished["status"], "completed")
        self.assertEqual(
            store.list_segments(self.video["id"], owner=OWNER)[0]["source_text"], "沒有命中",
        )

    def test_old_videos_are_not_rewritten_when_the_rules_change(self):
        segments = [{"start_ms": 0, "end_ms": 500, "source_text": "Vidora"}]
        _, finished = self.run_transcribe_job(segments)
        self.assertEqual(finished["status"], "completed")
        revision = store.get_video(self.video["id"], owner=OWNER)["current_subtitle_revision"]
        store.save_correction_lexicon(OWNER, [rule("Vidora", "維多拉")])
        self.assertEqual(
            store.get_video(self.video["id"], owner=OWNER)["current_subtitle_revision"], revision,
        )

    def test_the_route_queues_work_that_corrects_the_transcript(self):
        """The HTTP route, the real worker pool and the correction pass together."""
        store.save_correction_lexicon(OWNER, [rule("Vidora", "維多拉")])
        segments = [{"start_ms": 0, "end_ms": 500, "source_text": "Vidora 很好"}]
        service = server.job_service()
        service.start(adopt_queued=False)
        try:
            with mock.patch.object(server.speech, "transcribe_video", return_value=(segments, "en")):
                status, payload = self.request(
                    "POST", f"/api/videos/{self.video['id']}/jobs", {"kind": "transcribe"},
                )
                self.assertEqual(status, 202)
                job_id = payload["job"]["id"]
                finished = None
                for _ in range(200):
                    job = store.get_processing_job(job_id, owner=OWNER)
                    if job and job["status"] not in {"queued", "running"}:
                        finished = job
                        break
                    time.sleep(0.05)
        finally:
            service.stop()
        self.assertIsNotNone(finished, "the job must reach a terminal state")
        self.assertEqual(finished["status"], "completed", finished["error"])
        self.assertEqual(
            store.list_segments(self.video["id"], owner=OWNER)[0]["source_text"], "維多拉 很好",
        )
        versions = store.list_transcript_versions(self.video["id"], owner=OWNER)
        raw = store.get_transcript_version(self.video["id"], versions[0]["id"], owner=OWNER)
        self.assertEqual(raw["segments"][0]["source_text"], "Vidora 很好")


if __name__ == "__main__":
    unittest.main()
