"""Resumable, request-limited video uploads."""
import os
import time
import unittest
import urllib.parse
from pathlib import Path
from unittest import mock

from vidora import rate_limits, server, store, uploads

from .helpers import ApiTestCase
from .test_rate_limits import policy_payload


class UploadSessionTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        for name, value in (
            ("configured_chunk_size", 4),
            ("configured_ttl", 3600),
        ):
            patcher = mock.patch.object(uploads, name, return_value=value)
            patcher.start()
            self.addCleanup(patcher.stop)
        patcher = mock.patch.object(server.VidoraHandler, "_probe_duration_ms", return_value=1000)
        patcher.start()
        self.addCleanup(patcher.stop)

    def video(self, title="上傳測試"):
        return store.create_video(title, owner=server.LOCAL_OWNER)

    def create(self, video_id, size=10, filename="clip.mp4", content_type="video/mp4"):
        return self.request("POST", f"/api/videos/{video_id}/uploads", {
            "filename": filename, "content_type": content_type, "size": size,
        })

    def chunk(self, video_id, upload_id, offset, data):
        return self.request_bytes(
            "PUT", f"/api/videos/{video_id}/uploads/{upload_id}?offset={offset}",
            data, content_type="application/octet-stream",
        )

    def complete(self, video_id, upload_id, query=""):
        return self.request(
            "POST", f"/api/videos/{video_id}/uploads/{upload_id}/complete{query}", None,
        )

    def test_chunks_are_appended_and_the_media_switch_uses_the_result(self):
        video = self.video()
        payload = b"abcdefghij"
        status, body = self.create(video["id"], len(payload))
        self.assertEqual(status, 201)
        upload_id = body["upload"]["upload_id"]
        self.assertEqual(body["upload"]["offset"], 0)
        self.assertEqual(body["upload"]["chunk_size"], 4)
        path = uploads.get(upload_id, video["id"], server.LOCAL_OWNER).path

        for offset, data in ((0, payload[:4]), (4, payload[4:8]), (8, payload[8:])):
            status, body = self.chunk(video["id"], upload_id, offset, data)
            self.assertEqual(status, 200)
            self.assertEqual(body["upload"]["offset"], offset + len(data))

        status, body = self.complete(video["id"], upload_id)
        self.assertEqual(status, 201)
        self.assertEqual(body["video"]["id"], video["id"])
        self.assertIsNone(body["job"])
        self.assertEqual(list(self.storage.objects.values()), [payload])
        self.assertFalse(Path(path).exists())
        self.assertIsNone(uploads.get(upload_id, video["id"], server.LOCAL_OWNER))

    def test_offset_mismatch_returns_the_current_position_and_can_resume(self):
        video = self.video()
        payload = b"01234567"
        _status, body = self.create(video["id"], len(payload))
        upload_id = body["upload"]["upload_id"]
        self.assertEqual(self.chunk(video["id"], upload_id, 0, payload[:3])[0], 200)

        status, body = self.chunk(video["id"], upload_id, 0, payload[:4])
        self.assertEqual(status, 409)
        self.assertEqual(body["offset"], 3)

        self.assertEqual(self.chunk(video["id"], upload_id, 3, payload[3:7])[0], 200)
        self.assertEqual(self.chunk(video["id"], upload_id, 7, payload[7:])[0], 200)
        self.assertEqual(self.complete(video["id"], upload_id)[0], 201)
        self.assertEqual(list(self.storage.objects.values()), [payload])

    def test_completion_rejects_an_incomplete_file(self):
        video = self.video()
        _status, body = self.create(video["id"], 6)
        upload_id = body["upload"]["upload_id"]
        self.assertEqual(self.chunk(video["id"], upload_id, 0, b"abc")[0], 200)

        status, body = self.complete(video["id"], upload_id)
        self.assertEqual(status, 409)
        self.assertEqual(body["offset"], 3)
        self.assertIsNotNone(uploads.get(upload_id, video["id"], server.LOCAL_OWNER))

        self.assertEqual(self.chunk(video["id"], upload_id, 3, b"def")[0], 200)
        self.assertEqual(self.complete(video["id"], upload_id)[0], 201)

    def test_a_chunk_larger_than_the_configured_size_is_rejected_without_losing_data(self):
        video = self.video()
        _status, body = self.create(video["id"], 10)
        upload_id = body["upload"]["upload_id"]

        status, body = self.chunk(video["id"], upload_id, 0, b"abcde")
        self.assertEqual(status, 413)
        self.assertEqual(body["offset"], 0)

        self.assertEqual(self.chunk(video["id"], upload_id, 0, b"abcd")[0], 200)
        self.assertEqual(self.chunk(video["id"], upload_id, 4, b"efgh")[0], 200)
        self.assertEqual(self.chunk(video["id"], upload_id, 8, b"ij")[0], 200)
        self.assertEqual(self.complete(video["id"], upload_id)[0], 201)

    def test_creation_validates_size_extension_and_content_type(self):
        video = self.video()
        for payload, expected in (
            ({"size": 0, "filename": "a.mp4", "content_type": "video/mp4"}, 400),
            ({"size": 5, "filename": "a.txt", "content_type": "video/mp4"}, 415),
            ({"size": 5, "filename": "a.mp4", "content_type": "text/plain"}, 415),
        ):
            with self.subTest(payload=payload):
                status, _body = self.request(
                    "POST", f"/api/videos/{video['id']}/uploads", payload,
                )
                self.assertEqual(status, expected)
        with mock.patch.dict(os.environ, {"VIDORA_MAX_UPLOAD_BYTES": "5"}):
            status, _body = self.create(video["id"], 6)
        self.assertEqual(status, 413)

    def test_creation_rejects_malformed_or_incomplete_json(self):
        video = self.video()
        status, _body = self.request_bytes(
            "POST", f"/api/videos/{video['id']}/uploads", b"{",
            content_type="application/json",
        )
        self.assertEqual(status, 400)
        status, _body = self.request(
            "POST", f"/api/videos/{video['id']}/uploads",
            {"filename": "clip.mp4", "content_type": "video/mp4"},
        )
        self.assertEqual(status, 400)

    def test_a_new_session_replaces_an_unfinished_one_for_the_same_video(self):
        video = self.video()
        _status, first = self.create(video["id"], 8)
        first_id = first["upload"]["upload_id"]
        self.assertEqual(self.chunk(video["id"], first_id, 0, b"abcd")[0], 200)
        first_path = uploads.get(first_id, video["id"], server.LOCAL_OWNER).path

        status, second = self.create(video["id"], 8)
        self.assertEqual(status, 201)
        self.assertNotEqual(second["upload"]["upload_id"], first_id)
        self.assertEqual(second["upload"]["offset"], 0)
        self.assertFalse(Path(first_path).exists())
        self.assertIsNone(uploads.get(first_id, video["id"], server.LOCAL_OWNER))

    def test_replacing_a_session_does_not_count_its_temp_bytes_against_disk_free(self):
        video = self.video()
        free = uploads.DISK_RESERVE_BYTES + 4
        with mock.patch.object(
            uploads.shutil, "disk_usage",
            return_value=mock.Mock(free=free),
        ):
            status, first = self.create(video["id"], 4)
            self.assertEqual(status, 201)
            upload_id = first["upload"]["upload_id"]
            self.assertEqual(self.chunk(video["id"], upload_id, 0, b"abcd")[0], 200)
            status, _body = self.create(video["id"], 4)
        self.assertEqual(status, 201)

    def test_disk_reservation_counts_bytes_outstanding_sessions_can_still_write(self):
        first, second = self.video("第一"), self.video("第二")
        free = uploads.DISK_RESERVE_BYTES + 10
        with mock.patch.object(
            uploads.shutil, "disk_usage",
            return_value=mock.Mock(free=free),
        ):
            self.assertEqual(self.create(first["id"], 10)[0], 201)
            status, body = self.create(second["id"], 5)
        self.assertEqual(status, 507)
        self.assertIn("暫存空間不足", body["error"])

    def test_a_chunk_beyond_the_declared_file_size_is_rejected(self):
        video = self.video()
        with mock.patch.object(uploads, "configured_chunk_size", return_value=100):
            _status, body = self.create(video["id"], 4)
            upload_id = body["upload"]["upload_id"]
            status, payload = self.chunk(video["id"], upload_id, 0, b"abcdefgh")
        self.assertEqual(status, 413)
        self.assertEqual(payload["offset"], 0)
        self.assertEqual(uploads.get(upload_id, video["id"], server.LOCAL_OWNER).received, 0)

    def test_completion_while_processing_returns_a_conflict_without_an_offset(self):
        video = self.video()
        _status, body = self.create(video["id"], 4)
        upload_id = body["upload"]["upload_id"]
        self.assertEqual(self.chunk(video["id"], upload_id, 0, b"abcd")[0], 200)
        store.create_processing_job(video["id"], owner=server.LOCAL_OWNER)

        status, payload = self.complete(video["id"], upload_id)
        self.assertEqual(status, 409)
        self.assertNotIn("offset", payload)
        self.assertIsNotNone(uploads.get(upload_id, video["id"], server.LOCAL_OWNER))

    def test_invalid_language_selection_keeps_the_completed_session(self):
        video = self.video()
        _status, body = self.create(video["id"], 4)
        upload_id = body["upload"]["upload_id"]
        self.assertEqual(self.chunk(video["id"], upload_id, 0, b"abcd")[0], 200)
        selection = urllib.parse.quote('{"mode": "fixed", "ids": ["zz"]}')
        with mock.patch.object(server.ai, "has_transcription_key", return_value=True), \
                mock.patch.object(server.ai, "has_api_key", return_value=True):
            status, payload = self.complete(
                video["id"], upload_id, f"?auto_process=1&language_selection={selection}",
            )
        self.assertEqual(status, 422)
        self.assertIn("不支援的語言代碼", payload["error"])
        self.assertIsNotNone(uploads.get(upload_id, video["id"], server.LOCAL_OWNER))

    def test_cancel_removes_the_session_and_temporary_file(self):
        video = self.video()
        _status, body = self.create(video["id"], 4)
        upload_id = body["upload"]["upload_id"]
        self.assertEqual(self.chunk(video["id"], upload_id, 0, b"ab")[0], 200)
        path = uploads.get(upload_id, video["id"], server.LOCAL_OWNER).path

        status, body = self.request(
            "DELETE", f"/api/videos/{video['id']}/uploads/{upload_id}", None,
        )
        self.assertEqual(status, 200)
        self.assertTrue(body["cancelled"])
        self.assertFalse(Path(path).exists())
        self.assertIsNone(uploads.get(upload_id, video["id"], server.LOCAL_OWNER))

    def test_expired_sessions_disappear_and_release_their_file(self):
        video = self.video()
        _status, body = self.create(video["id"], 4)
        upload_id = body["upload"]["upload_id"]
        session = uploads.get(upload_id, video["id"], server.LOCAL_OWNER)
        session.expires_at = time.time() - 1

        status, _body = self.request(
            "GET", f"/api/videos/{video['id']}/uploads/{upload_id}", None,
        )
        self.assertEqual(status, 404)
        self.assertFalse(Path(session.path).exists())
        self.assertIsNone(uploads.get(upload_id, video["id"], server.LOCAL_OWNER))

    def test_the_rate_limit_counts_sessions_not_chunks(self):
        rate_limits.save_settings(
            "admin@example.com", policy_payload(upload={"attempts": 1, "cooldown_seconds": 30}),
        )
        rate_limits.reset()
        first, second = self.video("第一"), self.video("第二")
        status, body = self.create(first["id"], 8)
        self.assertEqual(status, 201)
        upload_id = body["upload"]["upload_id"]
        self.assertEqual(self.chunk(first["id"], upload_id, 0, b"abcd")[0], 200)
        self.assertEqual(self.chunk(first["id"], upload_id, 4, b"efgh")[0], 200)

        status, _body = self.create(second["id"], 8)
        self.assertEqual(status, 429)

    def test_only_two_upload_sessions_per_owner_are_kept(self):
        with mock.patch.object(uploads, "MAX_OWNER_SESSIONS", 1):
            first, second = self.video("第一"), self.video("第二")
            status, body = self.create(first["id"], 4)
            self.assertEqual(status, 201)
            upload_id = body["upload"]["upload_id"]
            self.assertEqual(self.create(second["id"], 4)[0], 409)
            self.assertEqual(self.request(
                "DELETE", f"/api/videos/{first['id']}/uploads/{upload_id}", None,
            )[0], 200)
            self.assertEqual(self.create(second["id"], 4)[0], 201)

    def test_deleting_a_video_cancels_its_upload(self):
        video = self.video()
        _status, body = self.create(video["id"], 4)
        upload_id = body["upload"]["upload_id"]
        self.assertEqual(self.chunk(video["id"], upload_id, 0, b"ab")[0], 200)
        path = uploads.get(upload_id, video["id"], server.LOCAL_OWNER).path

        self.assertEqual(self.request("DELETE", f"/api/videos/{video['id']}", None)[0], 200)
        self.assertFalse(Path(path).exists())
        self.assertIsNone(uploads.get(upload_id, video["id"], server.LOCAL_OWNER))

    def test_the_single_request_upload_still_works(self):
        video = self.video()
        status, body = self.request_bytes(
            "PUT", f"/api/videos/{video['id']}/media?filename=clip.mp4",
            b"single-request", content_type="video/mp4",
        )
        self.assertEqual(status, 201)
        self.assertEqual(body["video"]["id"], video["id"])
        self.assertEqual(list(self.storage.objects.values()), [b"single-request"])

    def test_unknown_or_foreign_upload_sessions_return_not_found(self):
        video = self.video()
        other = self.video("其他")
        _status, body = self.create(video["id"], 4)
        upload_id = body["upload"]["upload_id"]

        self.assertEqual(self.request(
            "GET", f"/api/videos/{other['id']}/uploads/{upload_id}", None,
        )[0], 404)
        self.assertEqual(self.request(
            "POST", f"/api/videos/{other['id']}/uploads/{upload_id}/complete", None,
        )[0], 404)
        self.assertEqual(self.request(
            "GET", f"/api/videos/{video['id']}/uploads/not-a-session", None,
        )[0], 404)

    def test_config_advertises_the_chunk_size(self):
        status, body = self.request("GET", "/api/config", None)
        self.assertEqual(status, 200)
        self.assertEqual(body["upload_chunk_bytes"], 4)

    def test_periodic_cleanup_expires_sessions_and_startup_removes_orphans(self):
        video = self.video()
        _status, body = self.create(video["id"], 4)
        session = uploads.get(body["upload"]["upload_id"], video["id"], server.LOCAL_OWNER)
        session.expires_at = time.time() - 1
        self.assertEqual(uploads.cleanup(), 1)
        self.assertFalse(Path(session.path).exists())

        orphan = self.data_dir / "vidora-upload-crashed"
        orphan.write_bytes(b"stale")
        self.assertEqual(uploads.cleanup_orphans(self.data_dir), 1)
        self.assertFalse(orphan.exists())


if __name__ == "__main__":
    unittest.main()
