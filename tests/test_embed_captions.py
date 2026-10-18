import subprocess
import time
import unittest
from pathlib import Path
from unittest import mock

from vidora import jobs, server, store
from vidora.subtitle_layout import layout_segment

from .helpers import ApiTestCase, quiet

OWNER = server.LOCAL_OWNER
SEGMENTS = [
    {"start_ms": 0, "end_ms": 1000, "source_text": "hello", "translated_text": "你好"},
    {"start_ms": 1000, "end_ms": 2000, "source_text": "world", "translated_text": "世界"},
]


class EmbedCaptionTests(ApiTestCase):
    """The embed route is driven with a fake FFmpeg so only the wiring is tested."""

    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=OWNER)
        store.update_video(
            self.video["id"],
            {"media_key": "local/media.mp4", "filename": "v.mp4", "media_type": "video/mp4",
             "duration_ms": 2000},
            owner=OWNER,
        )
        store.replace_segments(self.video["id"], SEGMENTS, owner=OWNER)
        self.storage.objects["local/media.mp4"] = b"video-bytes"
        self.commands = []
        patcher = mock.patch.object(server.shutil, "which", return_value="/usr/bin/ffmpeg")
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(server.subprocess, "run", side_effect=self.fake_ffmpeg)
        patcher.start()
        self.addCleanup(patcher.stop)

    def fake_ffmpeg(self, command, **kwargs):
        self.commands.append(command)
        Path(command[-1]).write_bytes(b"embedded-video")
        return subprocess.CompletedProcess(command, 0, "", "")

    def embed(self, query=""):
        return self.request("POST", f"/api/videos/{self.video['id']}/embed-captions{query}")

    def subtitle_option(self, name):
        command = self.commands[-1]
        return command[command.index(name) + 1]

    def subtitle_metadata(self):
        command = self.commands[-1]
        return [
            command[index + 1] for index, value in enumerate(command)
            if value == "-metadata:s:s:0"
        ]

    def test_the_default_copy_carries_bilingual_srt_captions(self):
        status, payload = self.embed()
        self.assertEqual(status, 201, payload)
        self.assertEqual((payload["format"], payload["language"]), ("srt", "bilingual"))
        self.assertEqual(self.subtitle_option("-c:s"), "mov_text")
        self.assertTrue(any("bilingual" in item for item in self.subtitle_metadata()))
        self.assertTrue(any("srt" in item for item in self.subtitle_metadata()))
        self.assertIn("雙語", payload["video"]["title"])

    def test_the_requested_language_is_written(self):
        status, payload = self.embed("?language=translated")
        self.assertEqual(status, 201)
        self.assertEqual(payload["language"], "translated")
        self.assertEqual(len(store.list_segments(payload["video"]["id"])), 2)

    def test_an_mkv_can_carry_webvtt_or_ass(self):
        store.update_video(self.video["id"], {"filename": "v.mkv"}, owner=OWNER)
        status, payload = self.embed("?format=vtt")
        self.assertEqual(status, 201, payload)
        self.assertEqual(self.subtitle_option("-c:s"), "webvtt")
        status, payload = self.embed("?format=ass")
        self.assertEqual(status, 201, payload)
        self.assertEqual(self.subtitle_option("-c:s"), "ass")

    def test_mp4_rejects_an_unsupported_subtitle_format(self):
        status, payload = self.embed("?format=vtt")
        self.assertEqual(status, 415)
        self.assertIn("SRT", payload["error"])
        self.assertEqual(self.commands, [], "FFmpeg must not run for a rejected request")

    def test_unknown_format_and_language_are_rejected(self):
        status, payload = self.embed("?format=ssa")
        self.assertEqual(status, 415)
        self.assertIn("SRT", payload["error"])
        status, payload = self.embed("?language=klingon")
        self.assertEqual(status, 415)
        self.assertIn("語言", payload["error"])

    def test_the_copy_gets_its_own_media_and_keeps_the_captions(self):
        status, payload = self.embed()
        copy = payload["video"]
        self.assertNotEqual(copy["id"], self.video["id"])
        self.assertEqual(copy["duration_ms"], 2000)
        self.assertEqual(copy["media_size_bytes"], len(b"embedded-video"))
        self.assertIn(copy["media_key"], self.storage.objects)
        original = store.get_video(self.video["id"], owner=OWNER)
        self.assertEqual(original["media_key"], "local/media.mp4")
        self.assertIn(original["media_key"], self.storage.objects)

    def test_a_video_without_captions_is_refused(self):
        bare = store.create_video("空的", owner=OWNER)
        store.update_video(bare["id"], {"media_key": "local/x.mp4", "filename": "x.mp4"}, owner=OWNER)
        status, payload = self.request("POST", f"/api/videos/{bare['id']}/embed-captions")
        self.assertEqual(status, 400)
        self.assertIn("字幕", payload["error"])

    def test_missing_ffmpeg_is_reported(self):
        with mock.patch.object(server.shutil, "which", return_value=None):
            status, payload = self.embed()
        self.assertEqual(status, 503)
        self.assertIn("FFmpeg", payload["error"])

    def test_active_layout_is_used_by_synchronous_embedding(self):
        layout = layout_segment(store.list_segments(self.video["id"], owner=OWNER)[0], {"max_width": 120})
        store.apply_subtitle_layout(
            self.video["id"], layout, owner=OWNER,
            base_subtitle_revision=store.subtitle_revision(self.video["id"], owner=OWNER),
        )
        original = server.captions.export_captions
        with mock.patch.object(server.captions, "export_captions", side_effect=original) as export:
            status, payload = self.embed("?layout=active")
        self.assertEqual(status, 201, payload)
        self.assertTrue(export.call_args.kwargs["layout"])

    def test_stale_active_layout_is_rejected_before_ffmpeg(self):
        layout = layout_segment(store.list_segments(self.video["id"], owner=OWNER)[0], {"max_width": 120})
        store.apply_subtitle_layout(
            self.video["id"], layout, owner=OWNER,
            base_subtitle_revision=store.subtitle_revision(self.video["id"], owner=OWNER),
        )
        store.update_segment(
            self.video["id"], store.list_segments(self.video["id"], owner=OWNER)[0]["id"],
            {"source_text": "changed"}, owner=OWNER,
        )
        status, payload = self.embed("?layout=active")
        self.assertEqual(status, 409)
        self.assertEqual(self.commands, [])


class EmbedJobTests(ApiTestCase):
    """G09: 建立字幕副本改由背景工作執行，而不是長時間的同步請求。"""

    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=OWNER)
        store.update_video(
            self.video["id"],
            {"media_key": "local/media.mp4", "filename": "v.mkv", "media_type": "video/x-matroska",
             "duration_ms": 2000},
            owner=OWNER,
        )
        store.replace_segments(self.video["id"], SEGMENTS, owner=OWNER)
        self.storage.objects["local/media.mp4"] = b"video-bytes"
        self.commands = []
        patcher = mock.patch.object(server.shutil, "which", return_value="/usr/bin/ffmpeg")
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(server.subprocess, "run", side_effect=self.fake_ffmpeg)
        patcher.start()
        self.addCleanup(patcher.stop)

    def fake_ffmpeg(self, command, **kwargs):
        self.commands.append(command)
        Path(command[-1]).write_bytes(b"embedded-video")
        return subprocess.CompletedProcess(command, 0, "", "")

    def make_service(self):
        service = server.job_service()
        service.logger = quiet  # an expected failure must not spam the test output
        service.start(adopt_queued=False)
        self.addCleanup(service.stop)
        return service

    def wait(self, job_id):
        for _ in range(200):
            job = store.get_processing_job(job_id, owner=OWNER)
            if job and job["status"] not in {"queued", "running"}:
                return job
            time.sleep(0.05)
        return store.get_processing_job(job_id, owner=OWNER)

    def queue(self, query=""):
        status, payload = self.request(
            "POST", f"/api/videos/{self.video['id']}/jobs?kind=embed{query}", {},
        )
        return status, payload

    def test_the_copy_is_built_by_a_background_job(self):
        self.make_service()
        status, payload = self.queue("&subtitle_format=ass&language=translated")
        self.assertEqual(status, 202, payload)
        self.assertEqual(payload["job"]["kind"], "embed")
        self.assertEqual(payload["job"]["params"]["subtitle_format"], "ass")
        finished = self.wait(payload["job"]["id"])
        self.assertEqual(finished["status"], "completed", finished["error"])
        copy_id = finished["checkpoint"]["embed_video"]
        self.assertTrue(copy_id)
        copy = store.get_video(copy_id, with_segments=True, owner=OWNER)
        self.assertEqual(copy["title"], "影片（含字幕·中文）")
        self.assertEqual(copy["media_size_bytes"], len(b"embedded-video"))
        self.assertEqual(copy["segments"][0]["source_text"], "hello")
        self.assertEqual(copy["duration_ms"], 2000, "the copy keeps the source duration")
        # The original video is untouched.
        original = store.get_video(self.video["id"], owner=OWNER)
        self.assertEqual(original["media_key"], "local/media.mp4")
        self.assertEqual(self.commands[-1][self.commands[-1].index("-c:s") + 1], "ass")

    def test_a_failed_render_leaves_no_empty_copy(self):
        def failing_ffmpeg(command, **kwargs):
            return subprocess.CompletedProcess(command, 1, "", "boom")

        with mock.patch.object(server.subprocess, "run", side_effect=failing_ffmpeg):
            self.make_service()
            _, payload = self.queue()
            finished = self.wait(payload["job"]["id"])
        self.assertEqual(finished["status"], "failed")
        self.assertIn("FFmpeg", finished["error"])
        titles = [video["title"] for video in store.list_videos(owner=OWNER)]
        self.assertNotIn("影片（含字幕·雙語）", titles, "a failed job must not leave an empty video")

    def test_a_lost_lease_still_removes_the_half_built_copy(self):
        """A step that cannot write its checkpoint must not leak an empty video."""
        status, payload = self.queue()
        self.assertEqual(status, 202, payload)
        service = jobs.JobService(
            concurrency=1, handlers={"embed": server._run_video_job}, logger=quiet,
        )
        self.addCleanup(service.stop)
        with mock.patch.object(store, "save_job_checkpoint", return_value=None), \
                mock.patch.object(server, "print", quiet, create=True):
            service.run_job(payload["job"]["id"])
        titles = [video["title"] for video in store.list_videos(owner=OWNER)]
        self.assertNotIn(
            "影片（含字幕·雙語）", titles,
            "a lease loss during the copy must not leave an empty video",
        )

    def test_an_impossible_copy_is_refused_before_queueing(self):
        video = store.create_video("MP4 影片", owner=OWNER)
        store.update_video(
            video["id"],
            {"media_key": "local/media.mp4", "filename": "v.mp4", "media_type": "video/mp4"},
            owner=OWNER,
        )
        store.replace_segments(video["id"], SEGMENTS, owner=OWNER)
        status, payload = self.request(
            "POST", f"/api/videos/{video['id']}/jobs?kind=embed&subtitle_format=ass", {},
        )
        self.assertEqual(status, 415)
        self.assertIn("SRT", payload["error"])
        status, payload = self.request(
            "POST", f"/api/videos/{video['id']}/jobs?kind=embed&language=klingon", {},
        )
        self.assertEqual(status, 415)
        self.assertEqual(self.commands, [])
        self.assertEqual(store.list_processing_jobs(owner=OWNER), [])

    def test_missing_ffmpeg_is_reported_before_queueing(self):
        with mock.patch.object(server.shutil, "which", return_value=None):
            status, payload = self.queue()
        self.assertEqual(status, 503)
        self.assertIn("FFmpeg", payload["error"])

    def test_active_layout_is_pinned_in_background_embed_job(self):
        layout = layout_segment(store.list_segments(self.video["id"], owner=OWNER)[0], {"max_width": 120})
        store.apply_subtitle_layout(
            self.video["id"], layout, owner=OWNER,
            base_subtitle_revision=store.subtitle_revision(self.video["id"], owner=OWNER),
        )
        status, payload = self.queue("&layout=active")
        self.assertEqual(status, 202, payload)
        self.assertEqual(payload["job"]["params"]["layout"], "active")
        self.assertTrue(payload["job"]["params"]["layout_snapshot"])

    def test_retry_keeps_the_original_layout_snapshot_after_active_layout_changes(self):
        first_layout = layout_segment(
            store.list_segments(self.video["id"], owner=OWNER)[0], {"max_width": 120},
        )
        store.apply_subtitle_layout(
            self.video["id"], first_layout, owner=OWNER,
            base_subtitle_revision=store.subtitle_revision(self.video["id"], owner=OWNER),
        )
        status, payload = self.queue("&layout=active")
        self.assertEqual(status, 202, payload)
        original_snapshot = payload["job"]["params"]["layout_snapshot"]
        failed = store.update_processing_job(
            payload["job"]["id"], {"status": "failed", "error": "test failure"},
        )
        self.assertEqual(failed["status"], "failed")
        second_layout = layout_segment(
            store.list_segments(self.video["id"], owner=OWNER)[0], {"max_width": 240},
        )
        store.apply_subtitle_layout(
            self.video["id"], second_layout, owner=OWNER,
            base_subtitle_revision=store.subtitle_revision(self.video["id"], owner=OWNER),
        )
        retried = store.retry_processing_job(payload["job"]["id"], owner=OWNER)
        self.assertEqual(retried["params"]["layout_snapshot"], original_snapshot)

    def test_stale_active_layout_is_rejected_before_background_queueing(self):
        layout = layout_segment(store.list_segments(self.video["id"], owner=OWNER)[0], {"max_width": 120})
        store.apply_subtitle_layout(
            self.video["id"], layout, owner=OWNER,
            base_subtitle_revision=store.subtitle_revision(self.video["id"], owner=OWNER),
        )
        store.update_segment(
            self.video["id"], store.list_segments(self.video["id"], owner=OWNER)[0]["id"],
            {"source_text": "changed"}, owner=OWNER,
        )
        status, payload = self.queue("&layout=active")
        self.assertEqual(status, 409)
        self.assertEqual(store.list_processing_jobs(owner=OWNER), [])
