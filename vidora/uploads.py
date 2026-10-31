"""In-process resumable upload sessions.

Each session appends request bodies to one temporary file so a browser can keep
individual requests below a proxy's request-body limit (Cloudflare Free/Pro
reject requests over 100 MB).  Vidora runs as one process against SQLite, so the
registry is intentionally in memory: a restart makes clients start over.
Temporary files are removed when a session completes, is cancelled, or expires.
"""
import os
import re
import secrets
import shutil
import tempfile
import threading
import time
from pathlib import Path

SESSION_ID = re.compile(r"^[A-Za-z0-9_-]{16,64}$")
DEFAULT_CHUNK_BYTES = 4 * 1024 ** 2
MIN_CHUNK_BYTES = 1024 ** 2
MAX_CHUNK_BYTES = 64 * 1024 ** 2
DEFAULT_TTL_SECONDS = 24 * 60 * 60
MAX_SESSIONS = 64
MAX_OWNER_SESSIONS = 2
MAX_TOTAL_BYTES = 16 * 1024 ** 3
DISK_RESERVE_BYTES = 256 * 1024 ** 2
READ_BYTES = 1024 ** 2


class UploadError(Exception):
    """A request that cannot touch this upload session, with an HTTP status."""

    def __init__(self, status, message, offset=None):
        super().__init__(message)
        self.status = status
        self.offset = offset


class UploadSession:
    def __init__(self, video_id, owner, filename, media_type, size, path, chunk_size):
        self.id = secrets.token_urlsafe(24)
        self.video_id = video_id
        self.owner = owner
        self.filename = filename
        self.media_type = media_type
        self.size = size
        self.path = path
        self.chunk_size = chunk_size
        self.received = 0
        self.created_at = time.time()
        self.expires_at = self.created_at + configured_ttl()
        self.closed = False
        self.lock = threading.Lock()

    def payload(self):
        return {
            "upload_id": self.id,
            "filename": self.filename,
            "size": self.size,
            "offset": self.received,
            "chunk_size": self.chunk_size,
            "expires_in": max(0, int(self.expires_at - time.time())),
        }


_lock = threading.Lock()
_sessions = {}


def _env_int(name, default, low, high):
    try:
        value = int(os.environ.get(name, str(default)))
    except (TypeError, ValueError):
        value = default
    return max(low, min(high, value))


def configured_chunk_size():
    return _env_int("VIDORA_UPLOAD_CHUNK_BYTES", DEFAULT_CHUNK_BYTES, MIN_CHUNK_BYTES, MAX_CHUNK_BYTES)


def configured_ttl():
    return _env_int("VIDORA_UPLOAD_SESSION_TTL_SECONDS", DEFAULT_TTL_SECONDS, 60, 7 * 24 * 60 * 60)


def _unlink(session):
    try:
        os.unlink(session.path)
    except OSError:
        pass


def _drop_locked(session):
    """Remove a session; the caller holds the registry lock and the session lock."""
    session.closed = True
    _sessions.pop(session.id, None)
    _unlink(session)


def _cleanup_locked():
    now = time.time()
    for session in list(_sessions.values()):
        if session.expires_at > now:
            continue
        # Never wait for a session that is currently appending a chunk.
        if not session.lock.acquire(blocking=False):
            continue
        try:
            if session.expires_at <= now:
                _drop_locked(session)
        finally:
            session.lock.release()


def _valid_id(upload_id):
    return isinstance(upload_id, str) and SESSION_ID.fullmatch(upload_id) is not None


def create(video_id, owner, filename, media_type, size, directory):
    if size <= 0:
        raise UploadError(400, "影片檔案是空的。")
    directory = os.fspath(directory)
    try:
        os.makedirs(directory, exist_ok=True)
        free = shutil.disk_usage(directory).free
    except OSError:
        free = None
    with _lock:
        _cleanup_locked()
        # One session per video/owner keeps retries predictable and bounds disk use.
        replaced = [
            item for item in _sessions.values()
            if item.video_id == video_id and item.owner == owner
        ]
        claimed = []
        try:
            # Keep the locks through the checks so an append cannot start before replacement.
            for existing in replaced:
                if not existing.lock.acquire(blocking=False):
                    raise UploadError(409, "這部影片已有上傳正在進行，請稍後再試。")
                claimed.append(existing)
            remaining = [item for item in _sessions.values() if item not in replaced]
            if sum(1 for item in remaining if item.owner == owner) >= MAX_OWNER_SESSIONS:
                raise UploadError(409, "已有其他上傳正在進行，請先完成或取消。")
            if len(remaining) >= MAX_SESSIONS:
                raise UploadError(503, "目前的上傳工作過多，請稍後再試。")
            if sum(item.size for item in remaining) + size > MAX_TOTAL_BYTES:
                raise UploadError(507, "上傳暫存空間已滿，請稍後再試。")
            if free is not None:
                # Append never re-checks free space, so reserve every byte that
                # outstanding sessions can still write, plus the new declaration.
                projected = sum(max(0, item.size - item.received) for item in remaining) + size
                if projected + DISK_RESERVE_BYTES > free:
                    raise UploadError(507, "伺服器暫存空間不足，請稍後再試。")
            for existing in replaced:
                _drop_locked(existing)
            try:
                fd, path = tempfile.mkstemp(prefix="vidora-upload-", dir=directory)
                os.close(fd)
            except OSError:
                raise UploadError(507, "無法建立暫存檔，請稍後再試。") from None
            session = UploadSession(
                video_id, owner, filename, media_type, size, path, configured_chunk_size(),
            )
            _sessions[session.id] = session
            return session
        finally:
            for existing in claimed:
                existing.lock.release()


def get(upload_id, video_id, owner):
    if not _valid_id(upload_id):
        return None
    with _lock:
        _cleanup_locked()
        session = _sessions.get(upload_id)
        if session is None or session.video_id != video_id or session.owner != owner:
            return None
        return session


def _reconcile(session):
    try:
        actual = os.path.getsize(session.path)
    except OSError:
        actual = 0
    if actual != session.received:
        session.received = actual


def status(session):
    with session.lock:
        if session.closed or session.expires_at <= time.time():
            return None
        _reconcile(session)
        return session.payload()


def append(session, offset, stream, length):
    with session.lock:
        if session.closed or session.expires_at <= time.time():
            raise UploadError(404, "上傳工作已過期，請重新開始。")
        _reconcile(session)
        if offset != session.received:
            raise UploadError(409, "上傳位置已變更，請從目前位置續傳。", session.received)
        if length <= 0:
            raise UploadError(400, "上傳區塊是空的。")
        if length > session.chunk_size:
            raise UploadError(413, "單一上傳區塊超過伺服器允許的大小。", session.received)
        if session.received + length > session.size:
            raise UploadError(413, "上傳區塊超過檔案大小。", session.received)
        try:
            with open(session.path, "ab") as target:
                remaining = length
                while remaining:
                    chunk = stream.read(min(READ_BYTES, remaining))
                    if not chunk:
                        raise ConnectionError("上傳中斷。")
                    target.write(chunk)
                    remaining -= len(chunk)
                target.flush()
        finally:
            # A dropped connection is resumable: remember exactly what reached disk.
            _reconcile(session)
            session.expires_at = time.time() + configured_ttl()
        return session.received


def take(upload_id, video_id, owner):
    """Claim a complete session for finalisation, or report the current offset."""
    if not _valid_id(upload_id):
        return None
    with _lock:
        _cleanup_locked()
        session = _sessions.get(upload_id)
        if session is None or session.video_id != video_id or session.owner != owner:
            return None
        if not session.lock.acquire(blocking=False):
            raise UploadError(409, "上傳仍在進行，請稍後再完成。")
        try:
            if session.closed or session.expires_at <= time.time():
                return None
            _reconcile(session)
            if session.received != session.size:
                raise UploadError(409, "影片尚未上傳完整。", session.received)
            session.closed = True
            _sessions.pop(session.id, None)
            return session
        finally:
            session.lock.release()


def cancel(upload_id, video_id, owner):
    if not _valid_id(upload_id):
        return False
    with _lock:
        session = _sessions.get(upload_id)
        if session is None or session.video_id != video_id or session.owner != owner:
            return False
        if not session.lock.acquire(blocking=False):
            raise UploadError(409, "上傳仍在進行，請稍後再取消。")
        try:
            if session.closed:
                return False
            _drop_locked(session)
            return True
        finally:
            session.lock.release()


def cancel_for_video(video_id, owner):
    removed = 0
    with _lock:
        candidates = [
            item.id for item in _sessions.values()
            if item.video_id == video_id and item.owner == owner
        ]
    for upload_id in candidates:
        try:
            removed += int(cancel(upload_id, video_id, owner))
        except UploadError:
            pass
    return removed


def reset():
    """Drop all sessions; used by tests and process-level maintenance."""
    with _lock:
        for session in list(_sessions.values()):
            session.closed = True
            _unlink(session)
        _sessions.clear()


def cleanup():
    """Expire abandoned sessions; called by the periodic maintenance thread."""
    with _lock:
        before = len(_sessions)
        _cleanup_locked()
        return before - len(_sessions)


def cleanup_orphans(directory):
    """Remove temporary files left by a previous process before serving."""
    removed = 0
    for path in Path(directory).glob("vidora-upload-*"):
        if not path.is_file():
            continue
        try:
            path.unlink()
            removed += 1
        except OSError:
            pass
    return removed
