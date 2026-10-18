import subprocess
import unittest
from pathlib import Path
from unittest import mock

from vidora import jobs, server, store
from vidora.subtitle_layout import layout_segment

from .helpers import ApiTestCase, StoreTestCase, quiet

OWNER = "alice@example.com"
API_OWNER = server.LOCAL_OWNER
SEGMENTS = [
    {"start_ms": 0, "end_ms": 1000, "source_text": "hello", "translated_text": "你好"},
    {"start_ms": 1000, "end_ms": 2000, "source_text": "world", "translated_text": "世界"},
]


class MediaAssetStoreTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=OWNER)
        self.other = store.create_video("別人的", owner="bob@example.com")

    def test_an_asset_records_where_it_lives(self):
        asset = store.add_media_asset(
            self.video["id"], "export/one.mp4", owner=OWNER, mime_type="video/mp4",
            size_bytes=1234, duration_ms=2000, codec="mov_text",
        )
        self.assertEqual(asset["purpose"], "export")
        self.assertEqual(asset["storage_key"], "export/one.mp4")
        self.assertEqual(asset["size_bytes"], 1234)
        self.assertEqual(asset["codec"], "mov_text")
        self.assertIsNone(asset["retired_at"])

    def test_assets_can_be_listed_by_purpose(self):
        store.add_media_asset(self.video["id"], "export/one.mp4", owner=OWNER)
        store.add_media_asset(self.video["id"], "source/two.mp4", owner=OWNER, purpose="source")
        exports = store.list_media_assets(self.video["id"], owner=OWNER, purposes=("export",))
        self.assertEqual([item["storage_key"] for item in exports], ["export/one.mp4"])
        self.assertEqual(len(store.list_media_assets(self.video["id"], owner=OWNER)), 2)
        self.assertEqual(store.list_media_assets(self.video["id"], owner="bob@example.com"), [])

    def test_a_missing_storage_key_is_rejected(self):
        with self.assertRaises(ValueError):
            store.add_media_asset(self.video["id"], "", owner=OWNER)

    def test_another_owner_cannot_attach_an_asset(self):
        self.assertIsNone(store.add_media_asset(self.video["id"], "export/one.mp4", owner="bob@example.com"))
        self.assertIsNone(store.add_media_asset("0" * 36, "export/one.mp4", owner=OWNER))

    def test_an_asset_can_be_fetched_by_id_within_its_video(self):
        asset = store.add_media_asset(self.video["id"], "export/one.mp4", owner=OWNER)
        self.assertEqual(store.get_media_asset(self.video["id"], asset["id"], owner=OWNER)["id"], asset["id"])
        self.assertIsNone(store.get_media_asset(self.other["id"], asset["id"], owner=OWNER))
        self.assertIsNone(store.get_media_asset(self.video["id"], asset["id"], owner="bob@example.com"))
        self.assertIsNone(store.get_media_asset(self.video["id"], "0" * 36, owner=OWNER))

    def test_deleting_a_video_returns_export_keys_too(self):
        store.add_media_asset(self.video["id"], "export/one.mp4", owner=OWNER)
        store.update_video(self.video["id"], {"media_key": "source/current.mp4"}, owner=OWNER)
        keys = store.delete_video(self.video["id"], owner=OWNER)
        self.assertEqual(set(keys), {"export/one.mp4", "source/current.mp4"})


class ExportJobTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("課程影片", owner=API_OWNER)
        store.replace_segments(self.video["id"], SEGMENTS, owner=API_OWNER)
        self.storage.objects["local/source.mp4"] = b"video-bytes"
        store.update_video(
            self.video["id"],
            {"media_key": "local/source.mp4", "filename": "v.mp4", "media_type": "video/mp4",
             "duration_ms": 2000},
            owner=API_OWNER,
        )
        self.commands = []
        patcher = mock.patch.object(server.shutil, "which", return_value="/usr/bin/ffmpeg")
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(server.subprocess, "run", side_effect=self.fake_ffmpeg)
        patcher.start()
        self.addCleanup(patcher.stop)

    def fake_ffmpeg(self, command, **kwargs):
        self.commands.append(command)
        Path(command[-1]).write_bytes(b"exported-video")
        return subprocess.CompletedProcess(command, 0, "", "")

    def queue(self, query=""):
        return self.request("POST", f"/api/videos/{self.video['id']}/jobs?kind=export{query}", {})

    def run_job(self, job_id):
        service = jobs.JobService(
            concurrency=1, handlers={"export": server._run_video_job}, logger=quiet,
        )
        self.addCleanup(service.stop)
        return service.run_job(job_id)

    def test_an_export_job_produces_a_downloadable_asset(self):
        status, payload = self.queue()
        self.assertEqual(status, 202, payload)
        job = payload["job"]
        self.assertEqual(job["kind"], "export")
        self.assertEqual(job["params"]["subtitle_format"], "srt")
        finished = self.run_job(job["id"])
        self.assertEqual(finished["status"], "completed", finished["error"])
        self.assertEqual(finished["step"], "輸出完成")
        self.assertTrue(finished["result_asset_id"])
        asset = store.get_media_asset(self.video["id"], finished["result_asset_id"], owner=API_OWNER)
        self.assertEqual(asset["purpose"], "export")
        self.assertEqual(asset["size_bytes"], len(b"exported-video"))
        self.assertEqual(asset["codec"], "mov_text")
        self.assertIn(asset["storage_key"], self.storage.objects)
        self.assertEqual(self.storage.objects["local/source.mp4"], b"video-bytes", "the source stays")

    def test_the_exported_asset_can_be_downloaded(self):
        _, payload = self.queue()
        finished = self.run_job(payload["job"]["id"])
        status, content_type, body = self.get_bytes(
            f"/api/videos/{self.video['id']}/exports/{finished['result_asset_id']}",
        )
        self.assertEqual(status, 200)
        self.assertEqual(body, b"exported-video")
        self.assertEqual(content_type, "video/mp4")

    def test_the_video_payload_lists_its_exports(self):
        _, payload = self.queue()
        finished = self.run_job(payload["job"]["id"])
        status, payload = self.request("GET", f"/api/videos/{self.video['id']}")
        self.assertEqual(status, 200)
        self.assertEqual([item["id"] for item in payload["video"]["exports"]], [finished["result_asset_id"]])
        self.assertEqual(payload["video"]["media_key"], "local/source.mp4")

    def test_the_language_and_format_reach_ffmpeg(self):
        store.update_video(self.video["id"], {"filename": "v.mkv"}, owner=API_OWNER)
        status, payload = self.queue("&subtitle_format=ass&language=translated")
        self.assertEqual(status, 202, payload)
        finished = self.run_job(payload["job"]["id"])
        self.assertEqual(finished["status"], "completed", finished["error"])
        command = self.commands[-1]
        self.assertEqual(command[command.index("-c:s") + 1], "ass")
        self.assertTrue(any("translated" in item for item in command if isinstance(item, str)))

    def test_an_mp4_refuses_a_subtitle_format_it_cannot_hold(self):
        status, payload = self.queue("&subtitle_format=vtt")
        self.assertEqual(status, 415)
        self.assertIn("SRT", payload["error"])
        self.assertEqual(self.commands, [])

    def test_a_rejected_request_never_starts_ffmpeg(self):
        status, payload = self.request(
            "POST", f"/api/videos/{self.video['id']}/jobs?kind=export&subtitle_format=ssa", {},
        )
        self.assertEqual(status, 415)
        self.assertIn("SRT", payload["error"])
        status, payload = self.request(
            "POST", f"/api/videos/{self.video['id']}/jobs?kind=export&language=klingon", {},
        )
        self.assertEqual(status, 415)
        self.assertEqual(self.commands, [])

    def test_missing_ffmpeg_is_reported_before_queueing(self):
        with mock.patch.object(server.shutil, "which", return_value=None):
            status, payload = self.queue()
        self.assertEqual(status, 503)
        self.assertIn("FFmpeg", payload["error"])

    def test_active_layout_is_pinned_in_export_job(self):
        layout = layout_segment(store.list_segments(self.video["id"], owner=API_OWNER)[0], {"max_width": 120})
        store.apply_subtitle_layout(
            self.video["id"], layout, owner=API_OWNER,
            base_subtitle_revision=store.subtitle_revision(self.video["id"], owner=API_OWNER),
        )
        status, payload = self.queue("&layout=active")
        self.assertEqual(status, 202, payload)
        self.assertEqual(payload["job"]["params"]["layout"], "active")
        self.assertTrue(payload["job"]["params"]["layout_snapshot"])

    def test_retry_keeps_the_original_layout_snapshot_after_active_layout_changes(self):
        first_layout = layout_segment(
            store.list_segments(self.video["id"], owner=API_OWNER)[0], {"max_width": 120},
        )
        first = store.apply_subtitle_layout(
            self.video["id"], first_layout, owner=API_OWNER,
            base_subtitle_revision=store.subtitle_revision(self.video["id"], owner=API_OWNER),
        )
        status, payload = self.queue("&layout=active")
        self.assertEqual(status, 202, payload)
        original_snapshot = payload["job"]["params"]["layout_snapshot"]
        failed = store.update_processing_job(
            payload["job"]["id"], {"status": "failed", "error": "test failure"},
        )
        self.assertEqual(failed["status"], "failed")
        second_layout = layout_segment(
            store.list_segments(self.video["id"], owner=API_OWNER)[0], {"max_width": 240},
        )
        store.apply_subtitle_layout(
            self.video["id"], second_layout, owner=API_OWNER,
            base_subtitle_revision=store.subtitle_revision(self.video["id"], owner=API_OWNER),
        )
        retried = store.retry_processing_job(payload["job"]["id"], owner=API_OWNER)
        self.assertEqual(retried["params"]["layout_snapshot"], original_snapshot)

    def test_stale_active_layout_is_rejected_before_export_queueing(self):
        layout = layout_segment(store.list_segments(self.video["id"], owner=API_OWNER)[0], {"max_width": 120})
        store.apply_subtitle_layout(
            self.video["id"], layout, owner=API_OWNER,
            base_subtitle_revision=store.subtitle_revision(self.video["id"], owner=API_OWNER),
        )
        store.update_segment(
            self.video["id"], store.list_segments(self.video["id"], owner=API_OWNER)[0]["id"],
            {"source_text": "changed"}, owner=API_OWNER,
        )
        status, payload = self.queue("&layout=active")
        self.assertEqual(status, 409)
        self.assertEqual(store.list_processing_jobs(owner=API_OWNER), [])

    def test_a_video_without_captions_cannot_be_exported(self):
        bare = store.create_video("空的", owner=API_OWNER)
        store.update_video(bare["id"], {"media_key": "local/none.mp4", "filename": "n.mp4"}, owner=API_OWNER)
        status, payload = self.request("POST", f"/api/videos/{bare['id']}/jobs?kind=export", {})
        self.assertEqual(status, 400)
        self.assertIn("字幕", payload["error"])

    def test_a_failing_render_is_recorded(self):
        def failing_ffmpeg(command, **kwargs):
            return subprocess.CompletedProcess(command, 1, "", "boom")

        with mock.patch.object(server.subprocess, "run", side_effect=failing_ffmpeg):
            _, payload = self.queue()
            finished = self.run_job(payload["job"]["id"])
        self.assertEqual(finished["status"], "failed")
        self.assertIn("FFmpeg", finished["error"])

    def test_an_unknown_or_foreign_export_is_not_found(self):
        asset = store.add_media_asset(self.video["id"], "export/one.mp4", owner=API_OWNER)
        other = store.create_video("別人的", owner="bob@example.com")
        self.assertEqual(
            self.request("GET", f"/api/videos/{other['id']}/exports/{asset['id']}")[0], 404,
        )
        self.assertEqual(
            self.request("GET", f"/api/videos/{self.video['id']}/exports/{'0' * 36}")[0], 404,
        )

    def test_a_retired_export_is_not_served(self):
        asset = store.add_media_asset(self.video["id"], "export/one.mp4", owner=API_OWNER)
        with store.connect() as db:
            db.execute("UPDATE media_assets SET retired_at = ? WHERE id = ?", (store._now(), asset["id"]))
        status, _ = self.request("GET", f"/api/videos/{self.video['id']}/exports/{asset['id']}")
        self.assertEqual(status, 404)
