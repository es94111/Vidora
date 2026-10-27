"""Regenerable, local WebM playback copies for local or S3 originals.

Only authorized HTTP routes expose these files. Originals remain untouched. A
source revision and immutable storage key identify each copy; encoding never
runs in a request thread. The cache is deliberately outside original media and
backup manifests and may be removed when the server is stopped.
"""
import errno
import hashlib
import os
import re
import shutil
import subprocess
import threading
import time
import uuid
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
from pathlib import Path

from .storage import LocalMediaStorage


PROFILE = "vp9-opus-720p30-v1"
WEBM_TYPE = 'video/webm; codecs="vp9, opus"'
RETRY_SECONDS = 300
CACHE_BYTES = 10 * 1024**3
CACHE_SECONDS = 7 * 86400


class PlaybackCache:
    def __init__(self, storage, root, *, workers=1, max_pending=8, timeout=21600,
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
        self.timeout = timeout
        self.max_pending = max_pending
        self.max_bytes = max_bytes
        self.max_age = max_age
        self._lock = threading.Lock()
        self._pending = set()
        self._failures = {}
        self._processes = {}
        self._closed = False
        self._missing_ffmpeg_until = 0
        if self.storage is not None:
            try:
                with self._work_guard(wait=False) as acquired:
                    if acquired:
                        self._prune_work()
            except OSError:
                pass
        self._executor = ThreadPoolExecutor(max_workers=workers, thread_name_prefix="vidora-webm")

    def source_id(self, key, revision=0):
        identity = f"{PROFILE}\0{self.namespace}\0{key}\0{revision}"
        return hashlib.sha256(identity.encode("utf-8")).hexdigest()

    def describe(self, key, revision=0, *, prepare=False):
        source_id = self.source_id(key, revision)
        path = self.root / f"{source_id}.webm"
        result = {"source_id": source_id, "mime_type": WEBM_TYPE}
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
            self._executor.submit(self._generate, source_id, key, ffmpeg)
            return {**result, "state": "preparing", "retry_after": 5}

    @contextmanager
    def _work_guard(self, *, wait):
        # One OS lock covers encoding and orphan cleanup across cache instances;
        # the kernel releases it even after a crash or forced container stop.
        path = self.root / ".work.lock"
        if path.is_symlink():
            raise OSError(errno.ELOOP, "Unsafe playback lock")
        with path.open("a+b") as stream:
            if os.fstat(stream.fileno()).st_size == 0:
                stream.write(b"0")
                stream.flush()
            while True:
                try:
                    stream.seek(0)
                    if os.name == "nt":
                        import msvcrt
                        msvcrt.locking(stream.fileno(), msvcrt.LK_NBLCK, 1)
                    else:
                        import fcntl
                        fcntl.flock(stream, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    break
                except OSError as error:
                    if error.errno not in {errno.EACCES, errno.EAGAIN}:
                        raise
                    if not wait or self._closed:
                        yield False
                        return
                    time.sleep(0.05)
            yield True

    def _prune_work(self):
        for path in self.root.glob(".*.work"):
            if re.fullmatch(r"\.[a-f0-9]{64}-[a-f0-9]{32}\.work", path.name) and not path.is_symlink():
                shutil.rmtree(path, ignore_errors=True)

    def _generate(self, source_id, key, ffmpeg):
        try:
            with self._work_guard(wait=True) as acquired:
                if acquired and not self._closed:
                    self._prune_work()
                    self._encode(source_id, key, ffmpeg)
        except Exception:
            # Encoder diagnostics can contain private paths or embedded source
            # metadata. Clients receive a stable, non-sensitive failure reason.
            with self._lock:
                self._failures[source_id] = (time.monotonic() + RETRY_SECONDS, "encoding_failed")
                if len(self._failures) > 1024:
                    self._failures.pop(next(iter(self._failures)))
        finally:
            with self._lock:
                self._pending.discard(source_id)
                now = time.monotonic()
                self._failures = {key: value for key, value in self._failures.items() if value[0] > now}

    def _encode(self, source_id, key, ffmpeg):
        work = self.root / f".{source_id}-{uuid.uuid4().hex}.work"
        try:
            work.mkdir(mode=0o700)
            source = work / "original"
            output = work / "playback.webm"
            self.originals.download_to(key, str(source))
            command = [
                ffmpeg, "-hide_banner", "-loglevel", "error", "-nostdin", "-y",
                "-threads", "2", "-filter_threads", "2", "-protocol_whitelist", "file,pipe",
                "-i", str(source), "-map", "0:v:0", "-map", "0:a:0?", "-sn", "-dn",
                "-map_metadata", "-1", "-map_chapters", "-1",
                "-vf", "scale=w='min(1280,iw)':h='min(720,ih)':force_original_aspect_ratio=decrease:force_divisible_by=2,fps=30",
                "-c:v", "libvpx-vp9", "-deadline", "realtime", "-cpu-used", "5",
                "-row-mt", "1", "-threads", "2", "-b:v", "0", "-crf", "34",
                "-pix_fmt", "yuv420p", "-g", "60", "-c:a", "libopus", "-b:a", "96k",
                "-ac", "2", "-ar", "48000", "-f", "webm", str(output),
            ]
            with self._lock:
                if self._closed:
                    return
                process = subprocess.Popen(command, stdin=subprocess.DEVNULL,
                                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
                self._processes[source_id] = process
            try:
                process.communicate(timeout=self.timeout)
            except subprocess.TimeoutExpired:
                process.kill()
                process.communicate()
                raise RuntimeError("encoding_timeout") from None
            finally:
                with self._lock:
                    self._processes.pop(source_id, None)
            if process.returncode:
                raise RuntimeError("encoding_failed")
            with output.open("rb") as stream:
                header = stream.read(64)
            if not header.startswith(b"\x1aE\xdf\xa3") or b"webm" not in header:
                raise RuntimeError("invalid_webm")
            if output.stat().st_size > self.max_bytes:
                raise RuntimeError("cache_limit")
            with self._lock:
                if self._closed:
                    return
                os.replace(output, self.root / f"{source_id}.webm")
                self._failures.pop(source_id, None)
                self._prune(source_id)
        finally:
            shutil.rmtree(work, ignore_errors=True)

    def _prune(self, keep):
        files = []
        for path in self.root.glob("*.webm"):
            try:
                stat = path.stat()
                files.append((stat.st_mtime, stat.st_size, path))
            except OSError:
                continue
        total = sum(size for _, size, _ in files)
        cutoff = time.time() - self.max_age
        for modified, size, path in sorted(files):
            if path.name == f"{keep}.webm" or (modified >= cutoff and total <= self.max_bytes):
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


def playback_cache(storage, data_dir):
    global _cache
    root = Path(data_dir).resolve() / "playback"
    with _cache_lock:
        if _cache is None or _cache.originals is not storage or _cache.root != root:
            if _cache is not None:
                _cache.close(wait=False)
            _cache = PlaybackCache(storage, root)
        return _cache


def close_cache():
    global _cache
    with _cache_lock:
        if _cache is not None:
            _cache.close()
            _cache = None
