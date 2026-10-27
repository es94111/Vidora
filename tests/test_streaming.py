"""WebM derivatives, bounded work, original preservation and authorized ranges."""
import hashlib
import json
import os
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from unittest import mock

from vidora import auth, server, sharing, store, streaming
from vidora.storage import LocalMediaStorage, S3MediaStorage

from .helpers import ApiTestCase, FakeStorage
from . import test_sharing as fixtures


WEBM = b"\x1aE\xdf\xa3\x01webm" + bytes(range(128))


class Encoder:
    def __init__(self, command, **kwargs):
        self.command = command
        self.returncode = None

    def communicate(self, timeout=None):
        Path(self.command[-1]).write_bytes(WEBM)
        self.returncode = 0
        return None, None


def settled(cache, key, revision=0, timeout=10):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        result = cache.describe(key, revision)
        if result["state"] not in {"preparing", "busy"}:
            return result
        time.sleep(0.01)
    raise AssertionError("WebM worker did not finish")


class PlaybackCacheTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix=".streaming-unit-", dir=Path.cwd())
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.storage = FakeStorage()
        self.storage.objects.update({"first.mp4": b"original", "second.mp4": b"second", "third.mp4": b"third"})

    def cache(self, **options):
        cache = streaming.PlaybackCache(self.storage, self.root / "playback", **options)
        self.addCleanup(cache.close)
        return cache

    def encoder(self):
        patcher = mock.patch.object(streaming.shutil, "which", return_value="ffmpeg")
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(streaming.subprocess, "Popen", side_effect=Encoder)
        encoder = patcher.start()
        self.addCleanup(patcher.stop)
        return encoder

    def test_lazy_atomic_reusable_cache_and_revision_identity(self):
        encoder = self.encoder()
        cache = self.cache()
        idle = cache.describe("first.mp4", 1)
        self.assertEqual(idle["state"], "idle")
        encoder.assert_not_called()
        self.assertEqual(cache.describe("first.mp4", 1, prepare=True)["state"], "preparing")
        ready = settled(cache, "first.mp4", 1)
        self.assertEqual(ready["state"], "ready")
        self.assertEqual((cache.root / (ready["source_id"] + ".webm")).read_bytes(), WEBM)
        self.assertEqual(cache.describe("first.mp4", 1, prepare=True), ready)
        self.assertEqual(cache.describe("first.mp4", 2)["state"], "idle")
        self.assertNotEqual(cache.source_id("first.mp4", 1), cache.source_id("first.mp4", 2))
        self.assertNotEqual(cache.source_id("first.mp4", 1), cache.source_id("second.mp4", 1))
        self.assertEqual(self.storage.objects["first.mp4"], b"original")
        self.assertEqual(encoder.call_count, 1)
        self.assertEqual(list(cache.root.glob(".*.work")), [])
        cache.close()
        replacement = streaming.PlaybackCache(self.storage, cache.root)
        self.addCleanup(replacement.close)
        self.assertEqual(replacement.describe("first.mp4", 1)["state"], "ready")

    def test_startup_removes_orphan_work_but_preserves_cache_and_unrelated_paths(self):
        cache = self.cache()
        cache.close()
        orphan = cache.root / ("." + "a" * 64 + "-" + "b" * 32 + ".work")
        orphan.mkdir()
        (orphan / "original").write_bytes(b"interrupted full original")
        (orphan / "playback.webm").write_bytes(b"partial output")
        ready = cache.root / ("c" * 64 + ".webm")
        ready.write_bytes(WEBM)
        unrelated = cache.root / ".unrelated.work"
        unrelated.mkdir()
        (unrelated / "keep").write_bytes(b"unrelated")
        replacement = self.cache()
        self.assertFalse(orphan.exists())
        self.assertEqual(ready.read_bytes(), WEBM)
        self.assertEqual((unrelated / "keep").read_bytes(), b"unrelated")
        self.assertIsNotNone(replacement.storage)

    def test_restart_reclaims_work_after_process_dies_while_holding_lock(self):
        root = self.root / "playback"
        orphan = root / ("." + "a" * 64 + "-" + "b" * 32 + ".work")
        script = f"""
import os
from pathlib import Path
from vidora.storage import LocalMediaStorage
from vidora.streaming import PlaybackCache
cache = PlaybackCache(LocalMediaStorage({str(self.root / 'originals')!r}), {str(root)!r})
with cache._work_guard(wait=True) as acquired:
    assert acquired
    work = Path({str(orphan)!r})
    work.mkdir()
    (work / "original").write_bytes(b"interrupted original")
    (work / "playback.webm").write_bytes(b"partial webm")
    os._exit(23)
"""
        result = subprocess.run([sys.executable, "-c", script], capture_output=True, text=True, timeout=10)
        self.assertEqual(result.returncode, 23, result.stderr)
        self.assertTrue(orphan.exists(), "The abrupt exit must leave work without running finally")
        self.cache()
        self.assertFalse(orphan.exists(), "A new process/cache must recover the released OS lock and reclaim work")

    def test_another_cache_never_cleans_live_work_and_reclaims_orphans_before_next_job(self):
        self.encoder()
        cache = self.cache()
        started, release = threading.Event(), threading.Event()
        self.addCleanup(release.set)
        download = self.storage.download_to

        def blocked(key, destination):
            download(key, destination)
            started.set()
            self.assertTrue(release.wait(5))

        with mock.patch.object(self.storage, "download_to", side_effect=blocked):
            cache.describe("first.mp4", prepare=True)
            self.assertTrue(started.wait(2))
            active = next(cache.root.glob(".*.work"))
            orphan = cache.root / ("." + "d" * 64 + "-" + "e" * 32 + ".work")
            orphan.mkdir()
            (orphan / "original").write_bytes(b"stale")
            replacement = self.cache()
            self.assertEqual((active / "original").read_bytes(), b"original")
            self.assertTrue(orphan.exists(), "Startup must not race a live encoder's work directory")
            release.set()
            self.assertEqual(settled(cache, "first.mp4")["state"], "ready")
        replacement.describe("second.mp4", prepare=True)
        self.assertEqual(settled(replacement, "second.mp4")["state"], "ready")
        self.assertFalse(orphan.exists())
        self.assertEqual(list(cache.root.glob(".*.work")), [])

    def test_concurrent_requests_deduplicate_and_queue_is_bounded(self):
        encoder = self.encoder()
        cache = self.cache(workers=1, max_pending=2)
        started, release = threading.Event(), threading.Event()
        self.addCleanup(release.set)
        download = self.storage.download_to

        def blocked(key, destination):
            started.set()
            self.assertTrue(release.wait(5))
            download(key, destination)

        with mock.patch.object(self.storage, "download_to", side_effect=blocked) as copies:
            first = cache.describe("first.mp4", prepare=True)
            self.assertTrue(started.wait(2))
            with ThreadPoolExecutor(max_workers=12) as pool:
                results = list(pool.map(lambda _: cache.describe("first.mp4", prepare=True), range(40)))
            self.assertTrue(all(result["state"] == "preparing" for result in results))
            self.assertFalse((cache.root / (first["source_id"] + ".webm")).exists())
            self.assertEqual(cache.describe("second.mp4", prepare=True)["state"], "preparing")
            self.assertEqual(cache.describe("third.mp4", prepare=True)["state"], "busy")
            self.assertEqual(copies.call_count, 1)
            release.set()
            self.assertEqual(settled(cache, "first.mp4")["state"], "ready")
            self.assertEqual(settled(cache, "second.mp4")["state"], "ready")
        self.assertEqual(encoder.call_count, 2)

    def test_failure_is_truthful_cooled_down_and_retriable(self):
        encoder = self.encoder()
        encoder.side_effect = OSError("private path /secret/original.mp4")
        cache = self.cache()
        cache.describe("first.mp4", prepare=True)
        failed = settled(cache, "first.mp4")
        self.assertEqual(failed["state"], "failed")
        self.assertEqual(failed["error"], "encoding_failed")
        self.assertNotIn("secret", json.dumps(failed))
        self.assertGreater(failed["retry_after"], 0)
        cache.describe("first.mp4", prepare=True)
        self.assertEqual(encoder.call_count, 1)
        self.assertEqual(list(cache.root.glob("*.webm")), [])
        self.assertEqual(list(cache.root.glob(".*.work")), [])
        encoder.side_effect = Encoder
        with cache._lock:
            cache._failures[failed["source_id"]] = (0, "encoding_failed")
        cache.describe("first.mp4", prepare=True)
        self.assertEqual(settled(cache, "first.mp4")["state"], "ready")

    def test_missing_encoder_and_unwritable_cache_keep_original_available(self):
        cache = self.cache()
        with mock.patch.object(streaming.shutil, "which", return_value=None) as which:
            self.assertEqual(cache.describe("first.mp4", prepare=True)["error"], "ffmpeg_unavailable")
            self.assertEqual(cache.describe("second.mp4", prepare=True)["state"], "failed")
            self.assertEqual(which.call_count, 1)
            self.assertEqual(cache._failures, {})
        bad_root = self.root / "not-a-directory"
        bad_root.write_bytes(b"occupied")
        bad = streaming.PlaybackCache(self.storage, bad_root)
        self.addCleanup(bad.close)
        self.assertEqual(bad.describe("first.mp4", prepare=True)["error"], "cache_unavailable")
        self.assertEqual(self.storage.objects["first.mp4"], b"original")

    def test_invalid_output_and_encoder_timeout_never_publish(self):
        for failure in ("invalid", "timeout"):
            with self.subTest(failure=failure):
                cache = self.cache()
                process = mock.Mock(returncode=0)
                if failure == "timeout":
                    process.communicate.side_effect = [subprocess.TimeoutExpired("ffmpeg", 1), (None, None)]
                else:
                    def invalid(command, **kwargs):
                        Path(command[-1]).write_bytes(b"this is not a webm container")
                        return process
                with mock.patch.object(streaming.shutil, "which", return_value="ffmpeg"), \
                     mock.patch.object(streaming.subprocess, "Popen", side_effect=invalid if failure == "invalid" else None,
                                       return_value=process):
                    cache.describe("first.mp4", prepare=True)
                    self.assertEqual(settled(cache, "first.mp4")["state"], "failed")
                if failure == "timeout":
                    process.kill.assert_called_once()
                self.assertEqual(list(cache.root.glob("*.webm")), [])
                self.assertEqual(list(cache.root.glob(".*.work")), [])

    def test_cache_prunes_old_copies_without_deleting_originals(self):
        self.encoder()
        cache = self.cache(max_bytes=len(WEBM) + 1, max_age=10)
        old = cache.root / "old.webm"
        old.write_bytes(WEBM)
        os.utime(old, (1, 1))
        cache.describe("first.mp4", prepare=True)
        self.assertEqual(settled(cache, "first.mp4")["state"], "ready")
        self.assertFalse(old.exists())
        self.assertEqual(self.storage.objects["first.mp4"], b"original")

    def test_shutdown_terminates_active_encoder_and_cleans_work(self):
        cache = self.cache()
        started, stopped = threading.Event(), threading.Event()
        process = mock.Mock(returncode=-15)
        process.communicate.side_effect = lambda **_: (started.set(), stopped.wait(5))
        process.terminate.side_effect = stopped.set
        with mock.patch.object(streaming.shutil, "which", return_value="ffmpeg"), \
             mock.patch.object(streaming.subprocess, "Popen", return_value=process):
            cache.describe("first.mp4", prepare=True)
            self.assertTrue(started.wait(2))
            cache.close()
        process.terminate.assert_called_once()
        self.assertEqual(list(cache.root.glob(".*.work")), [])
        self.assertEqual(cache.describe("second.mp4", prepare=True)["state"], "failed")


class PlaybackRouteTests(ApiTestCase):
    http = fixtures.SharingRouteTests.http

    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, fixtures.AUTH_ENV)
        patcher.start()
        self.addCleanup(patcher.stop)
        self.video = fixtures.seed_video()
        self.storage.objects[self.video["media_key"]] = b"original-mp4-bytes"
        self.cookie = f"{auth.COOKIE_NAME}={auth.create_session(fixtures.OWNER, 'owner')}"
        self.cache = streaming.PlaybackCache(self.storage, self.data_dir / "playback")
        self.addCleanup(self.cache.close)
        patcher = mock.patch.object(streaming, "playback_cache", return_value=self.cache)
        patcher.start()
        self.addCleanup(patcher.stop)

    def info(self, video=None, ready=False):
        video = video or self.video
        source_id = self.cache.source_id(video["media_key"], video["current_source_version"])
        if ready:
            (self.cache.root / (source_id + ".webm")).write_bytes(WEBM)
        return source_id

    def detail(self):
        status, _, body = self.http("GET", f"/api/videos/{self.video['id']}", cookie=self.cookie)
        self.assertEqual(status, 200, body)
        return json.loads(body)["video"]["playback"]

    def open_share(self, folder=False):
        created = sharing.create_share(None if folder else self.video["id"], fixtures.OWNER,
                                       {"video_ids": [self.video["id"]], "max_views": 1} if folder else {"max_views": 1},
                                       **({"folder_id": self.video["folder_id"]} if folder else {}))
        status, headers, body = self.http("POST", created["path"] + "open", {})
        self.assertEqual(status, 200, body)
        cookie = headers["Set-Cookie"].split(";", 1)[0]
        if folder:
            status, _, body = self.http("GET", created["path"] + f"videos/{self.video['id']}", cookie=cookie)
            self.assertEqual(status, 200, body)
        return created, json.loads(body)["view"]["playback"], cookie

    def test_private_detail_is_lazy_and_ready_ranges_head_and_download_are_distinct(self):
        with mock.patch.object(self.cache._executor, "submit") as submit:
            self.assertEqual(self.detail()["state"], "idle")
            submit.assert_not_called()
        self.info(ready=True)
        playback = self.detail()
        self.assertEqual(playback["state"], "ready")
        for header, expected in (("bytes=2-6", WEBM[2:7]), ("bytes=-4", WEBM[-4:]), ("bytes=5-", WEBM[5:])):
            status, headers, body = self.http("GET", playback["webm_url"], cookie=self.cookie, headers={"Range": header})
            self.assertEqual((status, body), (206, expected))
            self.assertEqual(headers["Content-Type"], "video/webm")
            self.assertEqual(headers["Accept-Ranges"], "bytes")
            self.assertIn("Content-Range", headers)
        status, headers, body = self.http("HEAD", playback["webm_url"], cookie=self.cookie)
        self.assertEqual((status, body, headers["Content-Length"]), (200, b"", str(len(WEBM))))
        status, headers, _ = self.http("GET", playback["webm_url"], cookie=self.cookie, headers={"Range": "bytes=9999-"})
        self.assertEqual((status, headers["Content-Range"]), (416, f"bytes */{len(WEBM)}"))
        for path in (playback["original_url"], f"/api/videos/{self.video['id']}/download"):
            status, headers, body = self.http("GET", path, cookie=self.cookie)
            self.assertEqual((status, body, headers["Content-Type"]), (200, b"original-mp4-bytes", "video/mp4"))
            self.assertEqual(bool(headers.get("Content-Disposition")), path.endswith("/download"))

    def test_private_webm_requires_owner_and_source_switch_invalidates_old_url(self):
        source_id = self.info(ready=True)
        playback = self.detail()
        foreign = f"{auth.COOKIE_NAME}={auth.create_session(fixtures.OTHER, 'other')}"
        for path in (playback["status_url"], playback["webm_url"]):
            self.assertEqual(self.http("GET", path)[0], 401)
            self.assertEqual(self.http("GET", path, cookie=foreign)[0], 404)
        store.replace_media(self.video["id"], "replacement.mp4", "replacement.mp4", "video/mp4")
        self.storage.objects["replacement.mp4"] = b"new-original"
        self.assertEqual(self.http("GET", playback["webm_url"], cookie=self.cookie)[0], 409)
        self.assertNotEqual(self.detail()["source_id"], source_id)

    def test_preparing_and_failed_are_json_and_do_not_block_health_or_original(self):
        started, release = threading.Event(), threading.Event()
        self.addCleanup(release.set)
        download = self.storage.download_to

        def blocked(key, destination):
            started.set()
            self.assertTrue(release.wait(5))
            download(key, destination)

        with mock.patch.object(self.storage, "download_to", side_effect=blocked), \
             mock.patch.object(streaming.shutil, "which", return_value="ffmpeg"), \
             mock.patch.object(streaming.subprocess, "Popen", side_effect=Encoder):
            playback = self.detail()
            status, _, body = self.http("GET", playback["status_url"], cookie=self.cookie)
            self.assertEqual((status, json.loads(body)["playback"]["state"]), (200, "preparing"))
            self.assertTrue(started.wait(2))
            status, headers, body = self.http("GET", playback["webm_url"], cookie=self.cookie)
            self.assertEqual((status, json.loads(body)["playback"]["state"]), (202, "preparing"))
            self.assertIn("application/json", headers["Content-Type"])
            self.assertEqual(self.http("GET", "/healthz")[0], 200)
            self.assertEqual(self.http("GET", playback["original_url"], cookie=self.cookie)[2], b"original-mp4-bytes")
            release.set()
            self.assertEqual(settled(self.cache, self.video["media_key"], self.video["current_source_version"])["state"], "ready")
        (self.cache.root / (playback["source_id"] + ".webm")).unlink()
        with mock.patch.object(streaming.shutil, "which", return_value=None):
            status, headers, body = self.http("GET", playback["webm_url"], cookie=self.cookie)
        self.assertEqual((status, json.loads(body)["playback"]["state"]), (503, "failed"))
        self.assertIn("application/json", headers["Content-Type"])

    def test_video_and_folder_share_webm_are_scoped_no_store_and_never_recount(self):
        self.info(ready=True)
        unselected = fixtures.seed_video()
        for folder in (False, True):
            with self.subTest(folder=folder):
                created, playback, cookie = self.open_share(folder)
                self.assertNotIn(fixtures.OWNER, json.dumps(playback))
                self.assertNotIn(self.video["media_key"], json.dumps(playback))
                for path in (playback["status_url"], playback["webm_url"]):
                    self.assertEqual(self.http("GET", path)[0], 401)
                for _ in range(2):
                    self.assertEqual(self.http("GET", playback["status_url"], cookie=cookie)[0], 200)
                    status, headers, body = self.http("GET", playback["webm_url"], cookie=cookie, headers={"Range": "bytes=0-3"})
                    self.assertEqual((status, body), (206, WEBM[:4]))
                    self.assertEqual(headers["Cache-Control"], "no-store")
                other, _, wrong_cookie = self.open_share(folder)
                self.assertIn(self.http("GET", playback["webm_url"], cookie=wrong_cookie)[0], {401, 403, 410})
                if folder:
                    self.assertEqual(self.http("GET", created["path"] + "playback", cookie=cookie)[0], 404)
                    wrong = created["path"] + f"videos/{unselected['id']}/playback/{playback['source_id']}.webm"
                    self.assertEqual(self.http("GET", wrong, cookie=cookie)[0], 410)
                listed = sharing.list_shares(None if folder else self.video["id"], fixtures.OWNER,
                                              **({"folder_id": self.video["folder_id"]} if folder else {}))
                self.assertEqual(next(row["view_count"] for row in listed if row["id"] == created["id"]), 1)
                sharing.revoke_share(None if folder else self.video["id"], created["id"], fixtures.OWNER,
                                     **({"folder_id": self.video["folder_id"]} if folder else {}))
                for path in (playback["status_url"], playback["webm_url"]):
                    self.assertEqual(self.http("GET", path, cookie=cookie)[0], 410)

    def test_expired_and_replaced_sources_cannot_reuse_share_derivatives(self):
        self.info(ready=True)
        created, playback, cookie = self.open_share()
        with store.connect() as db:
            db.execute("UPDATE video_shares SET expires_at = ? WHERE id = ?", (sharing._now() - 1, created["id"]))
        self.assertEqual(self.http("GET", playback["webm_url"], cookie=cookie)[0], 410)
        _, video_playback, video_cookie = self.open_share()
        _, folder_playback, folder_cookie = self.open_share(True)
        store.replace_media(self.video["id"], "replacement.mp4", "replacement.mp4", "video/mp4")
        for info, guest in ((video_playback, video_cookie), (folder_playback, folder_cookie)):
            self.assertEqual(self.http("GET", info["webm_url"], cookie=guest)[0], 410)
            self.assertEqual(self.http("GET", info["status_url"], cookie=guest)[0], 410)

    def test_ready_stream_rechecks_live_revision_and_guest_access(self):
        source_id = self.info(ready=True)
        handler = object.__new__(server.VidoraHandler)
        handler._stream_object = mock.Mock()
        allowed = mock.Mock(return_value=True)
        handler._serve_webm(self.video, source_id, access_check=allowed)
        check = handler._stream_object.call_args.kwargs["access_check"]
        self.assertTrue(check())
        allowed.return_value = False
        self.assertFalse(check())
        allowed.return_value = True
        store.replace_media(self.video["id"], "replacement.mp4", "replacement.mp4", "video/mp4")
        self.assertFalse(check())


@unittest.skipUnless(shutil.which("ffmpeg") and shutil.which("ffprobe"), "FFmpeg and FFprobe required")
class RealWebMTests(unittest.TestCase):
    def test_real_vp9_opus_and_silent_webm_for_local_and_s3_originals(self):
        with tempfile.TemporaryDirectory(prefix=".streaming-real-", dir=Path.cwd()) as directory:
            root = Path(directory)
            for audio in (True, False):
                source = root / ("audio.mp4" if audio else "silent.mp4")
                command = ["ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin", "-y",
                           "-f", "lavfi", "-i", "testsrc2=size=96x64:rate=10"]
                if audio:
                    command += ["-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000"]
                command += ["-t", "0.4", "-c:v", "mpeg4", "-c:a", "aac", str(source)]
                subprocess.run(command, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, timeout=30)
                original_hash = hashlib.sha256(source.read_bytes()).hexdigest()
                local = LocalMediaStorage(root / "originals")
                shutil.copyfile(source, local.root / source.name)
                s3 = object.__new__(S3MediaStorage)
                s3.bucket = "test-originals"
                s3.client = mock.Mock()
                s3.client.download_file.side_effect = lambda bucket, key, dest: shutil.copyfile(source, dest)
                for backend in (local, s3):
                    with self.subTest(audio=audio, backend=type(backend).__name__):
                        cache = streaming.PlaybackCache(backend, root / f"{type(backend).__name__}-{audio}")
                        try:
                            cache.describe(source.name, prepare=True)
                            result = settled(cache, source.name, timeout=60)
                            self.assertEqual(result["state"], "ready", result)
                            output = cache.root / (result["source_id"] + ".webm")
                            probe = subprocess.run(["ffprobe", "-v", "error", "-show_format", "-show_streams", "-of", "json", str(output)],
                                                   check=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=10)
                            metadata = json.loads(probe.stdout)
                            self.assertIn("webm", metadata["format"]["format_name"])
                            codecs = {stream["codec_name"] for stream in metadata["streams"]}
                            self.assertEqual(codecs, {"vp9", "opus"} if audio else {"vp9"})
                            self.assertEqual(hashlib.sha256(source.read_bytes()).hexdigest(), original_hash)
                            if backend is s3:
                                s3.client.download_file.assert_called_once()
                        finally:
                            cache.close()
