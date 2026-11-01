"""Regenerable sprite-sheet storyboards for the progress-bar hover preview.

Each sprite samples one frame per interval across the whole video and packs
the thumbnails into a fixed grid, so hover previews never decode the original
in a request thread. Like the WebM playback cache these files are derivable
from the original at any time, live outside the media archive and backup
manifests, and may be removed when the server stops.
"""
import hashlib
import os
import shutil
import subprocess
import threading
import time
import uuid
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

from .storage import LocalMediaStorage


PROFILE = "hover-storyboard-v1"
COLS = 10
ROWS = 10
FRAMES = COLS * ROWS
TILE_WIDTH = 160
TILE_HEIGHT = 90
RETRY_SECONDS = 300
CACHE_BYTES = 2 * 1024**3
CACHE_SECONDS = 7 * 86400
JPEG_HEADER = b"\xff\xd8"


class StoryboardCache:
    def __init__(self, storage, root, *, workers=1, max_pending=4,
                 max_bytes=CACHE_BYTES, max_age=CACHE_SECONDS):
        self.originals = storage
        self.root = Path(root)
        try:
            self.storage = LocalMediaStorage(self.root)
        except OSError:
            self.storage = None
        if getattr(storage, "bucket", None):
            namespace = f"s3:{storage.bucket}"
        elif getattr(storage, "root", None):
            namespace = f"local:{Path(storage.root).resolve()}"
        else:
            namespace = type(storage).__module__ + "." + type(storage).__name__
        self.namespace = namespace
        self.max_pending = max_pending
        self.max_bytes = max_bytes
        self.max_age = max_age
        self._lock = threading.Lock()
        self._pending = set()
        self._failures = {}
        self._processes = {}
        self._closed = False
        self._missing_ffmpeg_until = 0
        self._sweep()
        self._executor = ThreadPoolExecutor(max_workers=workers, thread_name_prefix="vidora-storyboard")

    def source_id(self, key, revision=0):
        identity = f"{PROFILE}\0{self.namespace}\0{key}\0{revision}"
        return hashlib.sha256(identity.encode("utf-8")).hexdigest()

    def _sweep(self):
        """Remove work directories orphaned by a previous process."""
        cutoff = time.time() - 3600
        try:
            for path in self.root.glob(".*.work"):
                try:
                    if path.is_dir() and not path.is_symlink() and path.stat().st_mtime < cutoff:
                        shutil.rmtree(path, ignore_errors=True)
                except OSError:
                    continue
        except OSError:
            pass

    def describe(self, key, revision=0, duration=0.0, *, prepare=False):
        source_id = self.source_id(key, revision)
        path = self.root / f"{source_id}.jpg"
        result = {"source_id": source_id}
        with self._lock:
            try:
                if self.storage is None:
                    self.storage = LocalMediaStorage(self.root)
                if path.is_file() and path.stat().st_size:
                    try:
                        os.utime(path, None)
                    except OSError:
                        pass
                    return {**result, "state": "ready", "retry_after": 0}
            except OSError:
                return {**result, "state": "failed", "error": "cache_unavailable", "retry_after": RETRY_SECONDS}
            if self._closed:
                return {**result, "state": "failed", "error": "unavailable", "retry_after": RETRY_SECONDS}
            if duration <= 0:
                return {**result, "state": "unsupported", "retry_after": 0}
            if source_id in self._pending:
                return {**result, "state": "preparing", "retry_after": 5}
            now = time.monotonic()
            self._failures = {key: value for key, value in self._failures.items() if value[0] > now}
            failure = self._failures.get(source_id)
            if failure and now < failure[0]:
                return {**result, "state": "failed", "error": failure[1],
                        "retry_after": max(1, int(failure[0] - now))}
            if not prepare:
                return {**result, "state": "idle", "retry_after": 0}
            if len(self._pending) >= self.max_pending:
                return {**result, "state": "busy", "retry_after": 5}
            ffmpeg = shutil.which("ffmpeg") if now >= self._missing_ffmpeg_until else None
            if not ffmpeg:
                if now >= self._missing_ffmpeg_until:
                    self._missing_ffmpeg_until = now + RETRY_SECONDS
                return {**result, "state": "failed", "error": "ffmpeg_unavailable",
                        "retry_after": max(1, int(self._missing_ffmpeg_until - now))}
            self._pending.add(source_id)
            self._executor.submit(self._generate, source_id, key, duration, ffmpeg)
            return {**result, "state": "preparing", "retry_after": 5}

    def _generate(self, source_id, key, duration, ffmpeg):
        try:
            self._encode(source_id, key, duration, ffmpeg)
        except Exception:
            # Encoder diagnostics can contain private paths or embedded source
            # metadata. Clients receive a stable, non-sensitive failure reason.
            with self._lock:
                self._failures[source_id] = (time.monotonic() + RETRY_SECONDS, "storyboard_failed")
                if len(self._failures) > 1024:
                    self._failures.pop(next(iter(self._failures)))
        finally:
            with self._lock:
                self._pending.discard(source_id)
                now = time.monotonic()
                self._failures = {key: value for key, value in self._failures.items() if value[0] > now}

    def _encode(self, source_id, key, duration, ffmpeg):
        work = self.root / f".{source_id}-{uuid.uuid4().hex}.work"
        try:
            work.mkdir(mode=0o700)
            source = work / "original"
            output = work / "storyboard.jpg"
            self.originals.download_to(key, str(source))
            interval = FRAMES / max(duration, 1e-6)
            command = [
                ffmpeg, "-hide_banner", "-loglevel", "error", "-nostdin", "-y",
                "-threads", "2", "-i", str(source),
                "-map", "0:v:0", "-an", "-sn", "-dn", "-map_metadata", "-1", "-map_chapters", "-1",
                "-vf",
                (f"scale=w={TILE_WIDTH}:h={TILE_HEIGHT}:force_original_aspect_ratio=decrease:force_divisible_by=2,"
                 f"pad={TILE_WIDTH}:{TILE_HEIGHT}:(ow-iw)/2:(oh-ih)/2:color=black,"
                 f"fps={interval},tile={COLS}x{ROWS}"),
                "-frames:v", "1", "-q:v", "4", str(output),
            ]
            with self._lock:
                if self._closed:
                    return
                process = subprocess.Popen(command, stdin=subprocess.DEVNULL,
                                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
                self._processes[source_id] = process
            try:
                process.communicate(timeout=max(600, duration * 4))
            except subprocess.TimeoutExpired:
                process.kill()
                process.communicate()
                raise RuntimeError("storyboard_timeout") from None
            finally:
                with self._lock:
                    self._processes.pop(source_id, None)
            if process.returncode:
                raise RuntimeError("storyboard_failed")
            if not output.is_file():
                raise RuntimeError("storyboard_missing")
            with output.open("rb") as stream:
                header = stream.read(2)
            if not header.startswith(JPEG_HEADER):
                raise RuntimeError("invalid_storyboard")
            if output.stat().st_size > self.max_bytes:
                raise RuntimeError("storyboard_too_large")
            with self._lock:
                if self._closed:
                    return
                os.replace(output, self.root / f"{source_id}.jpg")
                self._failures.pop(source_id, None)
                self._prune(source_id)
        finally:
            shutil.rmtree(work, ignore_errors=True)

    def _prune(self, keep):
        files = []
        for path in self.root.glob("*.jpg"):
            try:
                stat = path.stat()
                files.append((stat.st_mtime, stat.st_size, path))
            except OSError:
                continue
        total = sum(size for _, size, _ in files)
        cutoff = time.time() - self.max_age
        for modified, size, path in sorted(files):
            if path.name == f"{keep}.jpg" or (modified >= cutoff and total <= self.max_bytes):
                continue
            try:
                path.unlink()
                total -= size
            except OSError:
                pass

    def close(self, *, wait=True):
        with self._lock:
            self._closed = True
            processes = list(self._processes.values())
        for process in processes:
            try:
                process.terminate()
                try:
                    process.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    process.kill()
            except OSError:
                pass
        self._executor.shutdown(wait=wait, cancel_futures=True)


_cache = None
_cache_lock = threading.Lock()


def storyboard_cache(storage, data_dir):
    global _cache
    root = Path(data_dir).resolve() / "storyboards"
    with _cache_lock:
        if _cache is None or _cache.originals is not storage or _cache.root != root:
            if _cache is not None:
                _cache.close(wait=False)
            _cache = StoryboardCache(storage, root)
        return _cache


def close_cache():
    global _cache
    with _cache_lock:
        if _cache is not None:
            _cache.close()
            _cache = None