"""Storyboard hover previews: sprite cache, private routes and share scoping."""
import json
import os
import tempfile
import time
import unittest
from pathlib import Path
from unittest import mock

from vidora import auth, server, sharing, store, storyboards, streaming

from .helpers import ApiTestCase, FakeStorage
from . import test_sharing as fixtures


BOARD_JPEG = b"\xff\xd8" + bytes(range(126))


class BoardEncoder:
    def __init__(self, command, **kwargs):
        self.command = command
        self.returncode = None

    def communicate(self, timeout=None):
        Path(self.command[-1]).write_bytes(BOARD_JPEG)
        self.returncode = 0
        return None, None


def settled(cache, key, duration, revision=0, timeout=10):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        result = cache.describe(key, revision, duration)
        if result["state"] not in {"preparing", "busy"}:
            return result
        time.sleep(0.01)
    raise AssertionError("Storyboard worker did not finish")


class StoryboardCacheTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix=".storyboard-unit-", dir=Path.cwd())
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.storage = FakeStorage()
        self.storage.objects.update({"first.mp4": b"original"})

    def cache(self, **options):
        cache = storyboards.StoryboardCache(self.storage, self.root / "storyboards", **options)
        self.addCleanup(cache.close)
        return cache

    def encoder(self):
        patcher = mock.patch.object(storyboards.shutil, "which", return_value="ffmpeg")
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(storyboards.subprocess, "Popen", side_effect=BoardEncoder)
        encoder = patcher.start()
        self.addCleanup(patcher.stop)
        return encoder

    def test_unsupported_without_duration_and_ready_once_prepared(self):
        encoder = self.encoder()
        cache = self.cache()
        self.assertEqual(cache.describe("first.mp4", 1, 0)["state"], "unsupported")
        encoder.assert_not_called()
        self.assertEqual(cache.describe("first.mp4", 1, 60, prepare=True)["state"], "preparing")
        ready = settled(cache, "first.mp4", 60, 1)
        self.assertEqual(ready["state"], "ready")
        self.assertEqual((cache.root / (ready["source_id"] + ".jpg")).read_bytes(), BOARD_JPEG)
        self.assertEqual(cache.describe("first.mp4", 1, 60, prepare=True), ready)
        self.assertEqual(cache.describe("first.mp4", 2, 60)["state"], "idle")

    def test_failure_is_cooled_down_and_retriable(self):
        encoder = self.encoder()
        encoder.side_effect = OSError("private path /secret/original.mp4")
        cache = self.cache()
        cache.describe("first.mp4", prepare=True, duration=60)
        failed = settled(cache, "first.mp4", 60)
        self.assertEqual(failed["state"], "failed")
        self.assertEqual(failed["error"], "storyboard_failed")
        self.assertNotIn("secret", json.dumps(failed))
        self.assertGreater(failed["retry_after"], 0)
        cache.describe("first.mp4", prepare=True, duration=60)
        self.assertEqual(encoder.call_count, 1)
        self.assertEqual(list(cache.root.glob("*.jpg")), [])
        self.assertEqual(list(cache.root.glob(".*.work")), [])
        encoder.side_effect = BoardEncoder
        deadline = time.monotonic() + 5
        # The first job may still be draining its pending slot; clear the
        # cooldown until a fresh submission is accepted.
        while time.monotonic() < deadline:
            with cache._lock:
                cache._failures[failed["source_id"]] = (0, "storyboard_failed")
            if cache.describe("first.mp4", prepare=True, duration=60)["state"] == "preparing":
                break
            time.sleep(0.02)
        self.assertEqual(settled(cache, "first.mp4", 60)["state"], "ready")

    def test_missing_encoder_keeps_original_available(self):
        cache = self.cache()
        with mock.patch.object(storyboards.shutil, "which", return_value=None) as which:
            self.assertEqual(cache.describe("first.mp4", prepare=True, duration=60)["error"], "ffmpeg_unavailable")
            self.assertEqual(which.call_count, 1)
            self.assertEqual(cache._failures, {})
        self.assertEqual(self.storage.objects["first.mp4"], b"original")

    def test_invalid_output_never_publishes(self):
        process = mock.Mock(returncode=0)

        def invalid(command, **kwargs):
            Path(command[-1]).write_bytes(b"\x00\x00not jpeg")
            return process

        with mock.patch.object(storyboards.shutil, "which", return_value="ffmpeg"), \
             mock.patch.object(storyboards.subprocess, "Popen", side_effect=invalid):
            cache = self.cache()
            cache.describe("first.mp4", prepare=True, duration=60)
            self.assertEqual(settled(cache, "first.mp4", 60)["state"], "failed")
        self.assertEqual(list(cache.root.glob("*.jpg")), [])
        self.assertEqual(list(cache.root.glob(".*.work")), [])

    def test_cache_prunes_old_copies_without_deleting_originals(self):
        self.encoder()
        cache = self.cache(max_bytes=len(BOARD_JPEG) + 1, max_age=10)
        old = cache.root / "old.jpg"
        old.write_bytes(BOARD_JPEG)
        os.utime(old, (1, 1))
        cache.describe("first.mp4", prepare=True, duration=60)
        self.assertEqual(settled(cache, "first.mp4", 60)["state"], "ready")
        self.assertFalse(old.exists())
        self.assertEqual(self.storage.objects["first.mp4"], b"original")


class StoryboardRouteTests(ApiTestCase):
    http = fixtures.SharingRouteTests.http

    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, fixtures.AUTH_ENV)
        patcher.start()
        self.addCleanup(patcher.stop)
        self.video = fixtures.seed_video()
        store.update_video(self.video["id"], {"duration_ms": 60000}, owner=fixtures.OWNER)
        self.video = store.get_video(self.video["id"], owner=fixtures.OWNER)
        self.storage.objects[self.video["media_key"]] = b"original-mp4-bytes"
        self.cookie = f"{auth.COOKIE_NAME}={auth.create_session(fixtures.OWNER, 'owner')}"
        self.board_cache = storyboards.StoryboardCache(self.storage, self.data_dir / "storyboards")
        self.addCleanup(self.board_cache.close)
        patcher = mock.patch.object(server.storyboards, "storyboard_cache", return_value=self.board_cache)
        patcher.start()
        self.addCleanup(patcher.stop)
        webm_cache = streaming.PlaybackCache(self.storage, self.data_dir / "playback")
        self.addCleanup(webm_cache.close)
        patcher = mock.patch.object(streaming, "playback_cache", return_value=webm_cache)
        patcher.start()
        self.addCleanup(patcher.stop)

    def ready_board(self):
        source_id = self.board_cache.source_id(self.video["media_key"], self.video["current_source_version"])
        (self.board_cache.root / f"{source_id}.jpg").write_bytes(BOARD_JPEG)
        return source_id

    def playback(self):
        status, _, body = self.http("GET", f"/api/videos/{self.video['id']}", cookie=self.cookie)
        self.assertEqual(status, 200, body)
        return json.loads(body)["video"]["playback"]

    def await_ready(self, status_url, cookie):
        deadline = time.monotonic() + 5
        while time.monotonic() < deadline:
            status, _, body = self.http("GET", status_url, cookie=cookie)
            storyboard = json.loads(body)["storyboard"]
            if storyboard["state"] == "ready":
                return storyboard
            time.sleep(0.02)
        self.fail("Storyboard never became ready")

    def test_playback_payload_serves_ready_sprite_and_rejects_unknown_sids(self):
        source_id = self.ready_board()
        storyboard = self.playback()["storyboard"]
        self.assertEqual(storyboard["state"], "ready")
        self.assertEqual(storyboard["url"], f"/media/{self.video['id']}/storyboards/{source_id}.jpg")
        self.assertEqual(storyboard["status_url"], f"/api/videos/{self.video['id']}/storyboards")
        self.assertEqual((storyboard["cols"], storyboard["rows"], storyboard["frames"]), (10, 10, 100))
        self.assertEqual(storyboard["duration_ms"], 60000)
        self.assertEqual((storyboard["tile_width"], storyboard["tile_height"]), (160, 90))
        status, headers, body = self.http("GET", storyboard["url"], cookie=self.cookie)
        self.assertEqual((status, body, headers["Content-Type"]), (200, BOARD_JPEG, "image/jpeg"))
        self.assertIn("max-age=86400", headers["Cache-Control"])
        status, headers, body = self.http("GET", storyboard["url"], cookie=self.cookie, headers={"Range": "bytes=0-1"})
        self.assertEqual((status, body), (206, BOARD_JPEG[:2]))
        self.assertEqual(
            self.http("GET", f"/media/{self.video['id']}/storyboards/{'0' * 64}.jpg", cookie=self.cookie)[0], 409)

    def test_storyboard_status_prepares_and_reaches_ready(self):
        playback = self.playback()
        self.assertEqual(playback["storyboard"]["state"], "idle")
        self.assertNotIn("url", playback["storyboard"])
        with mock.patch.object(storyboards.shutil, "which", return_value="ffmpeg"), \
             mock.patch.object(storyboards.subprocess, "Popen", side_effect=BoardEncoder):
            status, _, body = self.http("GET", playback["storyboard"]["status_url"], cookie=self.cookie)
            self.assertEqual((status, json.loads(body)["storyboard"]["state"]), (200, "preparing"))
            rebuilt = self.await_ready(playback["storyboard"]["status_url"], self.cookie)
            self.assertIn(f"/media/{self.video['id']}/storyboards/", rebuilt["url"])
        self.assertEqual(self.http("GET", rebuilt["url"], cookie=self.cookie)[2], BOARD_JPEG)

    def test_access_requires_owner_and_missing_duration_is_unsupported(self):
        store.update_video(self.video["id"], {"duration_ms": 0}, owner=fixtures.OWNER)
        storyboard = self.playback()["storyboard"]
        self.assertEqual(storyboard["state"], "unsupported")
        self.assertNotIn("url", storyboard)
        self.assertEqual(self.http("GET", f"/api/videos/{self.video['id']}/storyboards")[0], 401)
        foreign = f"{auth.COOKIE_NAME}={auth.create_session(fixtures.OTHER, 'other')}"
        self.assertEqual(self.http("GET", f"/api/videos/{self.video['id']}/storyboards", cookie=foreign)[0], 404)

    def test_video_and_folder_share_storyboards_are_scoped(self):
        source_id = self.ready_board()
        for folder in (False, True):
            with self.subTest(folder=folder):
                created = sharing.create_share(None if folder else self.video["id"], fixtures.OWNER,
                                               {"video_ids": [self.video["id"]], "max_views": 10} if folder
                                               else {"max_views": 10},
                                               **({"folder_id": self.video["folder_id"]} if folder else {}))
                status, headers, body = self.http("POST", created["path"] + "open", {})
                self.assertEqual(status, 200, body)
                cookie = headers["Set-Cookie"].split(";", 1)[0]
                if folder:
                    status, _, body = self.http("GET", created["path"] + f"videos/{self.video['id']}", cookie=cookie)
                    self.assertEqual(status, 200, body)
                storyboard = json.loads(body)["view"]["playback"]["storyboard"]
                self.assertEqual(storyboard["url"],
                                 f"/s/{fixtures.token_of(created)}"
                                 + (f"/videos/{self.video['id']}" if folder else "")
                                 + f"/storyboards/{source_id}.jpg")
                status, headers, body = self.http("GET", storyboard["url"], cookie=cookie)
                self.assertEqual((status, body), (200, BOARD_JPEG))
                self.assertEqual(headers["Cache-Control"], "no-store")
                self.assertEqual(self.http("GET", storyboard["url"])[0], 401)
                self.assertEqual(self.http("GET", storyboard["status_url"], cookie=cookie)[0], 200)
                sharing.revoke_share(None if folder else self.video["id"], created["id"], fixtures.OWNER,
                                     **({"folder_id": self.video["folder_id"]} if folder else {}))
                self.assertEqual(self.http("GET", storyboard["url"], cookie=cookie)[0], 410)

    def test_share_storyboard_rebuilds_when_pruned(self):
        source_id = self.ready_board()
        created = sharing.create_share(self.video["id"], fixtures.OWNER, {"max_views": 10})
        _, headers, body = self.http("POST", created["path"] + "open", {})
        cookie = headers["Set-Cookie"].split(";", 1)[0]
        storyboard = json.loads(body)["view"]["playback"]["storyboard"]
        (self.board_cache.root / f"{source_id}.jpg").unlink()
        with mock.patch.object(storyboards.shutil, "which", return_value="ffmpeg"), \
             mock.patch.object(storyboards.subprocess, "Popen", side_effect=BoardEncoder):
            status, _, payload = self.http("GET", storyboard["url"], cookie=cookie)
            self.assertEqual((status, json.loads(payload)["storyboard"]["state"]), (202, "preparing"))
            rebuilt = self.await_ready(storyboard["status_url"], cookie)
            self.assertEqual(rebuilt["url"], storyboard["url"])
        self.assertEqual(self.http("GET", storyboard["url"], cookie=cookie)[2], BOARD_JPEG)