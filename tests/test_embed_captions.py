import subprocess
import unittest
from pathlib import Path
from unittest import mock

from vidora import server, store

from .helpers import ApiTestCase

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
