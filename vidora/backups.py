"""Registered database/media archives; offline restoration lives in vidora.restore.

Integration: install_schema(db) from migrations only. Hold server_guard() for the
server lifetime and mutation_guard() across every DB/media mutation (including
workers). All cooperating writers must use that guard for a quiescent snapshot.
Hold download_backup(id)'s context until HTTP streaming finishes. No HTTP caller
may choose a filesystem path. Master keys/environment/session secrets are NOT
included; the entire database/archive requires the original external database key.
"""
import errno
import gzip
import hashlib
import json
import os
import re
import shutil
import io
import tarfile

from .database import sqlite3
import stat
import tempfile
import threading
import time
import uuid
from contextlib import ExitStack, closing, contextmanager
from datetime import datetime, timezone
from pathlib import Path, PurePosixPath

from . import admin, app_version, archive_crypto, database, migrations, store

CHUNK = 1024 * 1024
MAX_FILES = 100000
HARD_BYTES = 100 * 1024**3
DEFAULTS = {"enabled": False, "daily_utc": "03:00", "retain_count": 7,
            "max_archive_bytes": HARD_BYTES}
BARRIER_TIMEOUT = 300.0
BUSY = "已有備份、還原或其他維護作業進行中，請稍後再試。"
_LOCKS = {}
_LOCAL = threading.local()
_DOWNLOADS = 0
_DOWNLOADS_LOCK = threading.Lock()
_WORKER = None
_WORKER_LOCK = threading.Lock()


class _LimitExceeded(ValueError):
    pass


class _MediaChanged(Exception):
    pass


def _human(value):
    unit = 1024**3 if value >= 1024**3 else 1024**2
    return f"{value / unit:.2f} {'GiB' if unit == 1024**3 else 'MiB'}"


@contextmanager
def _operations_or_busy():
    with ExitStack() as stack:
        try:
            stack.enter_context(_lock("operations", blocking=False))
        except admin.AdminError:
            raise admin.AdminError(409, BUSY) from None
        yield


def downloading():
    """Process-wide flag: at least one response is streaming an archive."""
    with _DOWNLOADS_LOCK:
        return _DOWNLOADS > 0


def restore_intent_path():
    return store.DATA_DIR / ".restore-requested"


def restore_intent():
    path = restore_intent_path()
    return path.exists() or path.is_symlink()


def set_restore_intent():
    """Block new job claims while an online restore waits for the snapshot barrier."""
    store.DATA_DIR.mkdir(parents=True, exist_ok=True)
    fd = os.open(restore_intent_path(), os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    os.close(fd)


def clear_restore_intent():
    restore_intent_path().unlink(missing_ok=True)


def install_schema(db):
    db.execute("CREATE TABLE IF NOT EXISTS admin_backup_settings (id INTEGER PRIMARY KEY CHECK(id=1), payload TEXT NOT NULL, last_day TEXT NOT NULL DEFAULT '')")
    db.execute("CREATE TABLE IF NOT EXISTS admin_backups (id TEXT PRIMARY KEY, status TEXT NOT NULL, created_at REAL NOT NULL, finished_at REAL, size_bytes INTEGER NOT NULL DEFAULT 0, sha256 TEXT NOT NULL DEFAULT '', storage_mode TEXT NOT NULL, error TEXT NOT NULL DEFAULT '', claim_until REAL NOT NULL DEFAULT 0)")
    db.execute("INSERT OR IGNORE INTO admin_backup_settings(id,payload) VALUES(1,?)", (json.dumps(DEFAULTS),))


@contextmanager
def _lock(name, blocking=True):
    """Process + thread lock, including Windows byte-range locking; reentrant."""
    key = str(store.DATA_DIR.resolve()) + name
    lock = _LOCKS.setdefault(key, threading.RLock())
    if not lock.acquire(blocking=blocking):
        raise admin.AdminError(409, "Backup coordination lock is busy")
    held = getattr(_LOCAL, "held", {})
    _LOCAL.held = held
    stream = None
    try:
        if held.get(key, 0) == 0:
            store.DATA_DIR.mkdir(parents=True, exist_ok=True)
            path = store.DATA_DIR / (".vidora-" + name + ".lock")
            if path.is_symlink():
                raise ValueError("Unsafe lock file")
            stream = path.open("a+b")
            if path.stat().st_size == 0:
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
                except OSError:
                    if not blocking:
                        raise admin.AdminError(409, "Server or backup operation is running") from None
                    time.sleep(0.05)
        held[key] = held.get(key, 0) + 1
        try:
            yield
        finally:
            held[key] -= 1
    finally:
        if stream:
            stream.close()
        lock.release()


def server_guard():
    """Hold for entire server lifetime; only one cooperating server may run."""
    key = str(store.DATA_DIR.resolve()) + "server"
    if getattr(_LOCAL, "held", {}).get(key, 0):
        raise admin.AdminError(409, "Server or restore is already running")
    return _lock("server", blocking=False)


@contextmanager
def _probe_lock(name):
    """Yield True when no other thread/process holds the named lock; never waits."""
    try:
        context = _lock(name, blocking=False)
        context.__enter__()
    except admin.AdminError:
        yield False
        return
    try:
        yield True
    finally:
        context.__exit__(None, None, None)


@contextmanager
def _activity(exclusive=False, timeout=None):
    key = str(store.DATA_DIR.resolve())
    held = getattr(_LOCAL, "activity", {})
    _LOCAL.activity = held
    if key in held:
        if exclusive and not held[key]:
            raise RuntimeError("Cannot upgrade activity guard to snapshot barrier")
        yield
        return
    store.DATA_DIR.mkdir(parents=True, exist_ok=True)
    path = store.DATA_DIR / ".vidora-activity.lock"
    if path.is_symlink():
        raise ValueError("Unsafe activity lock")
    with path.open("a+b") as stream:
        if os.name == "nt":
            import ctypes
            import msvcrt
            from ctypes import wintypes

            class Overlapped(ctypes.Structure):
                _fields_ = [("Internal", ctypes.c_size_t), ("InternalHigh", ctypes.c_size_t),
                            ("Offset", wintypes.DWORD), ("OffsetHigh", wintypes.DWORD),
                            ("hEvent", wintypes.HANDLE)]

            kernel = ctypes.WinDLL("kernel32", use_last_error=True)
            kernel.LockFileEx.argtypes = [wintypes.HANDLE, wintypes.DWORD, wintypes.DWORD,
                                         wintypes.DWORD, wintypes.DWORD, ctypes.POINTER(Overlapped)]
            kernel.LockFileEx.restype = wintypes.BOOL
            handle = wintypes.HANDLE(msvcrt.get_osfhandle(stream.fileno()))
            overlap = Overlapped()
            deadline = None if timeout is None else time.monotonic() + timeout
            while not kernel.LockFileEx(handle, 1 | (2 if exclusive else 0), 0, 1, 0, ctypes.byref(overlap)):
                error = ctypes.get_last_error()
                if error != 33:
                    raise ctypes.WinError(error)
                if deadline is not None and time.monotonic() >= deadline:
                    raise admin.AdminError(409, "仍有進行中的請求，無法取得快照屏障；請稍後重試。")
                time.sleep(0.02)
        else:
            import fcntl
            flags = fcntl.LOCK_EX if exclusive else fcntl.LOCK_SH
            if timeout is None:
                fcntl.flock(stream, flags)
            else:
                deadline = time.monotonic() + timeout
                while True:
                    try:
                        fcntl.flock(stream, flags | fcntl.LOCK_NB)
                        break
                    except OSError:
                        if time.monotonic() >= deadline:
                            raise admin.AdminError(409, "仍有進行中的請求，無法取得快照屏障；請稍後重試。") from None
                        time.sleep(0.02)
        held[key] = exclusive
        try:
            yield
        finally:
            del held[key]


def mutation_guard():
    """Shared activity guard; concurrent jobs/heartbeats remain concurrent.

    Never synchronously wait for a backup inside this context. Backup routes must
    bypass it; backup takes an exclusive barrier. Nested DB calls are reentrant.
    """
    return _activity()


def _mode():
    return "s3" if os.environ.get("VIDORA_S3_BUCKET", "").strip() else "local"


def get_settings():
    with store.connect() as db:
        settings = json.loads(db.execute("SELECT payload FROM admin_backup_settings WHERE id=1").fetchone()[0])
    return {**settings, "storage_mode": _mode(),
            "restore_guidance": "Stop server; use python -m vidora.restore ARCHIVE --confirm RESTORE --acknowledge-separate-secrets. Save encryption master key and environment/session secrets separately; missing or mismatched database keys make the entire database/archive unrecoverable.",
            "consistency": "建立快照時會短暫暫停寫入，之後在背景壓縮加密，網站可照常使用（檔案系統需支援硬連結）。",
            "media_notice": "S3 objects require external backup; no S3 objects are fetched." if _mode() == "s3" else "Includes local media only."}


def save_settings(actor, payload):
    if not isinstance(payload, dict) or set(payload) - set(DEFAULTS):
        raise admin.AdminError(400, "Invalid backup settings")
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        value = json.loads(db.execute("SELECT payload FROM admin_backup_settings WHERE id=1").fetchone()[0])
        value.update(payload)
        if (type(value["enabled"]) is not bool or not isinstance(value["daily_utc"], str)
                or not re.fullmatch(r"(?:[01][0-9]|2[0-3]):[0-5][0-9]", value["daily_utc"])
                or type(value["retain_count"]) is not int or not 1 <= value["retain_count"] <= 50
                or type(value["max_archive_bytes"]) is not int or not 1024**2 <= value["max_archive_bytes"] <= HARD_BYTES):
            raise admin.AdminError(400, "Invalid backup settings range")
        db.execute("UPDATE admin_backup_settings SET payload=? WHERE id=1", (json.dumps(value),))
        admin._audit(db, actor, "backup.settings", "backups")
    return get_settings()


def _root():
    path = store.DATA_DIR / "admin-backups"
    if path.is_symlink():
        raise ValueError("Unsafe archive directory")
    path.mkdir(mode=0o700, exist_ok=True)
    return path


def _id(value):
    try:
        if str(uuid.UUID(value)) != value:
            raise ValueError()
    except (ValueError, TypeError, AttributeError):
        raise admin.AdminError(400, "Invalid backup ID") from None
    return value


def _registered(backup_id):
    with store.connect() as db:
        row = db.execute("SELECT * FROM admin_backups WHERE id=?", (_id(backup_id),)).fetchone()
    if row is None:
        raise admin.AdminError(404, "Backup not found")
    return dict(row)


def _archive(backup_id):
    path = _root() / (_id(backup_id) + ".vdb")
    if path.is_symlink():
        raise ValueError("Unsafe archive")
    return path


def list_backups(filters=None):
    filters = filters or {}
    try:
        size = int(filters.get("limit", filters.get("page_size", 25)))
        offset = int(filters["offset"]) if "offset" in filters else (int(filters.get("page", 1)) - 1) * size
        if offset < 0 or not 1 <= size <= 100:
            raise ValueError()
        page = offset // size + 1
    except (TypeError, ValueError):
        raise admin.AdminError(400, "Invalid pagination") from None
    status = filters.get("status")
    if status is not None and status not in {"running", "complete", "invalid", "failed"}:
        raise admin.AdminError(400, "Invalid backup status")
    where, args = (" WHERE status=?", (status,)) if status else ("", ())
    with store.connect() as db:
        total = db.execute("SELECT COUNT(*) FROM admin_backups" + where, args).fetchone()[0]
        rows = db.execute("SELECT * FROM admin_backups" + where + " ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?",
                          (*args, size, offset)).fetchall()
        running = bool(db.execute("SELECT 1 FROM admin_backups WHERE status='running' LIMIT 1").fetchone())
    return {"items": [dict(row) for row in rows], "total": total, "page": page, "page_size": size, "limit": size, "offset": offset, "running": running}


def _digest(path):
    result = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(CHUNK), b""):
            result.update(chunk)
    return result.hexdigest()


def _safe_name(name):
    p = PurePosixPath(name)
    if (not name or "\\" in name or ":" in name or "\x00" in name or p.is_absolute()
            or any(part in {"", ".", ".."} or part.endswith((".", " ")) for part in name.split("/"))
            or any(part.split(".")[0].upper() in {"CON", "PRN", "AUX", "NUL", *(f"COM{i}" for i in range(1, 10)), *(f"LPT{i}" for i in range(1, 10))} for part in p.parts)):
        raise ValueError("Unsafe archive member")
    return p


def _references(db):
    return {row[0] for row in db.execute(
        "SELECT media_key FROM videos WHERE media_key IS NOT NULL AND media_key != '' "
        "UNION SELECT assets.storage_key FROM media_assets AS assets "
        "JOIN videos ON videos.id = assets.video_id "
        "WHERE assets.storage_key != '' AND assets.retired_at IS NULL"
    )}


def _check_db(path, schema=None):
    with closing(database.connect(path, readonly=True)) as db:
        database.check(db)
        version = migrations.current_version(db)
        if not 1 <= version <= migrations.LATEST_VERSION or (schema is not None and version != schema):
            raise ValueError("Unsupported database schema")
        return version, _references(db)


def _media_files(root):
    if root.is_symlink() or (root.exists() and getattr(root.lstat(), "st_file_attributes", 0) & 0x400):
        raise ValueError("Symlink/reparse media root")
    if not root.exists():
        return
    for directory, dirs, files in os.walk(root, followlinks=False):
        for name in dirs + files:
            path = Path(directory) / name
            info = path.lstat()
            if stat.S_ISLNK(info.st_mode) or getattr(info, "st_file_attributes", 0) & 0x400:
                raise ValueError("Symlink/reparse media is forbidden")
            if name in files:
                if not stat.S_ISREG(info.st_mode):
                    raise ValueError("Nonregular media")
                yield path


def _write_archive(path, snapshot, media, mode, limit):
    schema, refs = _check_db(snapshot)
    files = [("database.sqlite3", snapshot)]
    if mode == "local":
        for p in _media_files(media):
            if len(files) >= MAX_FILES:
                raise ValueError("Too many archive files")
            files.append(("media/" + p.relative_to(media).as_posix(), p))
        names = {name for name, _ in files}
        missing = []
        for ref in sorted(refs):
            _safe_name(ref)
            if "media/" + ref not in names:
                missing.append(ref)
        if missing:
            details = []
            for ref in missing[:10]:
                name = json.dumps("media/" + ref, ensure_ascii=False)
                details.append(name if len(name) <= 160 else name[:157] + "...")
            remaining = len(missing) - len(details)
            suffix = f"; {remaining} more omitted" if remaining else ""
            raise ValueError(
                f"Database references missing local media ({len(missing)} missing): "
                f"{', '.join(details)}{suffix}"
            )
    sources = [(name, source.stat().st_size, lambda p=source: p.open("rb")) for name, source in files]
    _pack_archive(path, sources, schema, mode, limit)


class _DigestReader:
    def __init__(self, stream):
        self.stream, self.digest = stream, hashlib.sha256()

    def read(self, size=-1):
        data = self.stream.read(size)
        self.digest.update(data)
        return data


def _pack_archive(path, sources, schema, mode, limit):
    """Pack streams directly, including legacy media without plaintext staging."""
    total, entries, seen = 0, {}, set()
    with archive_crypto.encrypted_writer(path) as output, gzip.GzipFile(fileobj=output, mode="wb", compresslevel=1, mtime=0, filename="") as compressed, tarfile.open(fileobj=compressed, mode="w|", format=tarfile.GNU_FORMAT) as archive:
        for name, size, opener in sources:
            _safe_name(name)
            if name.casefold() in seen or len(seen) >= MAX_FILES:
                raise ValueError("Colliding or excessive archive names")
            seen.add(name.casefold())
            total += size
            if total > limit:
                raise _LimitExceeded("Archive exceeds configured size limit")
            info = tarfile.TarInfo(name)
            info.size, info.mode = size, 0o600
            with opener() as stream:
                reader = _DigestReader(stream)
                archive.addfile(info, reader)
                if stream.read(1):
                    raise ValueError("Archive source changed size")
            entries[name] = {"size": size, "sha256": reader.digest.hexdigest()}
        manifest = {"format": 2, "database_encryption": "sqlcipher4", "app_version": app_version(),
                    "schema_version": schema, "storage_mode": mode,
                    "secrets": "External database key/environment/session secrets required separately", "files": entries}
        body = json.dumps(manifest).encode("utf-8")
        info = tarfile.TarInfo("manifest.json")
        info.size, info.mode = len(body), 0o600
        archive.addfile(info, io.BytesIO(body))
    if path.stat().st_size > limit:
        raise _LimitExceeded("Archive exceeds configured size limit")


def verify_archive(path, destination, limit=HARD_BYTES):
    """Authenticate first, then stream only regular allowlisted files to staging.

    The database is independently SQLCipher-encrypted even while staged. No
    decrypted archive container or plaintext database is ever written to disk.
    """
    actual, seen, total, manifest = {}, set(), 0, None
    with archive_crypto.decrypted_reader(path, limit) as source, tarfile.open(fileobj=source, mode="r|gz") as archive:
        for info in archive:
            name = info.name
            p = _safe_name(name)
            if not info.isfile() or info.pax_headers or info.size < 0:
                raise ValueError("Unsupported archive member")
            if name.casefold() in seen or len(seen) >= MAX_FILES + 1:
                raise ValueError("Duplicate or excessive archive members")
            seen.add(name.casefold())
            if name == "manifest.json":
                if info.size > 16 * CHUNK or manifest is not None:
                    raise ValueError("Invalid manifest size")
                manifest = json.loads(archive.extractfile(info).read())
                continue
            if name != "database.sqlite3" and not (len(p.parts) > 1 and p.parts[0] == "media"):
                raise ValueError("Unexpected archive member")
            total += info.size
            if total > limit:
                raise ValueError("Archive size limit exceeded")
            target = destination.joinpath(*p.parts)
            target.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
            digest, size = hashlib.sha256(), 0
            with archive.extractfile(info) as stream, target.open("xb") as output:
                os.chmod(target, 0o600)
                for chunk in iter(lambda: stream.read(CHUNK), b""):
                    size += len(chunk)
                    if size > info.size:
                        raise ValueError("Expanded file size mismatch")
                    digest.update(chunk)
                    output.write(chunk)
            actual[name] = {"size": size, "sha256": digest.hexdigest()}
    if (not isinstance(manifest, dict) or manifest.get("format") != 2
            or manifest.get("database_encryption") != "sqlcipher4"
            or type(manifest.get("schema_version")) is not int
            or manifest.get("storage_mode") not in {"local", "s3"}
            or manifest.get("files") != actual or "database.sqlite3" not in actual
            or (manifest["storage_mode"] == "s3" and set(actual) != {"database.sqlite3"})):
        raise ValueError("Invalid manifest or archive checksum mismatch")
    _, refs = _check_db(destination / "database.sqlite3", manifest["schema_version"])
    if manifest["storage_mode"] == "local":
        for ref in refs:
            _safe_name(ref)
            if "media/" + ref not in actual:
                raise ValueError("Missing media reference")
    return manifest


def _recover():
    # Called only under operations lock: no active producer/download can exist.
    # OS lock release expires a crashed producer immediately, even before the
    # persisted advisory claim_until deadline; never steal a live producer.
    with store.connect() as db:
        db.execute("UPDATE admin_backups SET status='failed',error='備份未完成即中斷（例如服務重新啟動），請重新建立備份。',finished_at=?,claim_until=0 WHERE status='running'", (time.time(),))
    with store.connect() as db:
        failed = db.execute("SELECT id FROM admin_backups WHERE status='failed'").fetchall()
    for row in failed:
        _archive(row[0]).unlink(missing_ok=True)
    # A crash during an online restore leaves the intent marker behind; the
    # operations lock proves no restore is in flight now.
    clear_restore_intent()
    # Uploaded archives live in .partial-upload-*; never delete one that a
    # concurrent upload still owns.
    with _probe_lock("upload") as free:
        if free:
            for path in _root().glob(".partial-upload-*"):
                if path.is_file() and not path.is_symlink():
                    path.unlink(missing_ok=True)
    for path in _root().glob(".partial-*"):
        if path.name.startswith(".partial-upload-"):
            continue
        if path.is_dir() and not path.is_symlink():
            shutil.rmtree(path)
        elif path.is_file() and not path.is_symlink():
            path.unlink(missing_ok=True)


def _retain(count):
    with store.connect() as db:
        complete = db.execute("SELECT id FROM admin_backups WHERE status IN ('complete','invalid') ORDER BY created_at DESC,id DESC").fetchall()
        failed = db.execute("SELECT id FROM admin_backups WHERE status='failed' ORDER BY created_at DESC,id DESC").fetchall()
    for row in complete[count:] + failed[20:]:
        _archive(row[0]).unlink(missing_ok=True)
        with store.connect() as db:
            db.execute("DELETE FROM admin_backups WHERE id=?", (row[0],))


def _estimate(mode):
    try:
        with store.connect() as db:
            database_bytes = int(db.execute("PRAGMA page_count").fetchone()[0]) * int(db.execute("PRAGMA page_size").fetchone()[0])
        total = database_bytes + 65536
        if mode == "local":
            total += sum(path.stat().st_size + 1536 for path in _media_files(store.DATA_DIR / "media"))
        return total + total // 1000, database_bytes
    except (ValueError, OSError):
        # The producer reports integrity errors using the existing validation path.
        return None


def _limit_message(limit):
    return f"備份超過設定上限 {_human(limit)}。請至「備份設定」調高上限（最高 100 GiB），或先刪除不需要的影片。"


def _begin(actor, scheduled=False):
    if downloading():
        raise admin.AdminError(409, "正在下載備份，請完成後再試。")
    settings = get_settings()
    _recover()
    with store.connect() as db:
        if db.execute("SELECT COUNT(*) FROM admin_backups").fetchone()[0] >= 100:
            raise admin.AdminError(409, "備份紀錄已達 100 筆上限，請先刪除舊的或失敗的備份。")
    mode, error = _mode(), None
    estimate = _estimate(mode)
    if estimate is not None:
        size, database_bytes = estimate
        if size > settings["max_archive_bytes"]:
            error = admin.AdminError(413, f"預估備份大小 {_human(size)}；" + _limit_message(settings["max_archive_bytes"]))
        elif shutil.disk_usage(_root()).free < size + database_bytes + 16 * CHUNK:
            error = admin.AdminError(409, f"磁碟空間不足，備份預估需要至少 {_human(size + database_bytes + 16 * CHUNK)} 可用空間，請清理後再試。")
    if error is not None and not scheduled:
        raise error
    backup_id, now = str(uuid.uuid4()), time.time()
    with store.connect() as db:
        db.execute("INSERT INTO admin_backups(id,status,created_at,finished_at,storage_mode,error,claim_until) VALUES(?,?,?,?,?,?,?)",
                   (backup_id, "failed" if error else "running", now, now if error else None, mode, str(error) if error else "", 0 if error else now + 3600))
        admin._audit(db, actor, "backup.failed" if error else "backup.create", backup_id, str(error) if error else "")
    return backup_id, settings, mode, error is None


def _link_media(source, tree):
    paths = list(_media_files(source))
    tree.mkdir(mode=0o700)
    versions = {}
    unsupported = {errno.EXDEV, errno.EPERM, errno.EACCES, errno.ENOTSUP, errno.EMLINK}
    for path in paths:
        target = tree / path.relative_to(source)
        target.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        try:
            os.link(path, target)
        except OSError as error:
            if error.errno in unsupported:
                return None
            raise
        info = target.stat()
        versions[target] = (info.st_size, info.st_mtime_ns)
    return versions


def _media_changed(versions):
    for path, expected in versions.items():
        info = path.stat()
        if (info.st_size, info.st_mtime_ns) != expected:
            return True
    return False


def _build(backup_id, mode, limit):
    with tempfile.TemporaryDirectory(prefix=".partial-", dir=_root()) as temporary:
        temp = Path(temporary)
        os.chmod(temp, 0o700)
        snapshot, archive, media = temp / "database.sqlite3", temp / "archive.vdb", temp / "media"
        versions, packed = {}, False
        with _activity(exclusive=True, timeout=BARRIER_TIMEOUT):
            with store.connect() as source, closing(database.connect(snapshot)) as target:
                source.backup(target, pages=-1)
            os.chmod(snapshot, 0o600)
            if mode == "local":
                versions = _link_media(store.DATA_DIR / "media", media)
                if versions is None:
                    # Filesystems without hard links need the conservative barrier.
                    _write_archive(archive, snapshot, store.DATA_DIR / "media", mode, limit)
                    packed = True
        if not packed:
            try:
                _write_archive(archive, snapshot, media, mode, limit)
            except Exception:
                if _media_changed(versions):
                    raise _MediaChanged() from None
                raise
            if _media_changed(versions):
                raise _MediaChanged()
        os.chmod(archive, 0o600)
        digest, size = _digest(archive), archive.stat().st_size
        with archive.open("r+b") as stream:
            os.fsync(stream.fileno())
        os.replace(archive, _archive(backup_id))
    return size, digest


def _produce(actor, backup_id, settings, mode, reraise=True):
    try:
        for attempt in range(2):
            try:
                size, digest = _build(backup_id, mode, settings["max_archive_bytes"])
                break
            except _MediaChanged:
                if attempt:
                    raise admin.AdminError(409, "備份期間有影片檔被修改，請稍後再試。") from None
        with store.connect() as db:
            db.execute("UPDATE admin_backups SET status='complete',finished_at=?,size_bytes=?,sha256=?,claim_until=0 WHERE id=?", (time.time(), size, digest, backup_id))
            admin._audit(db, actor, "backup.complete", backup_id)
    except Exception as error:
        _archive(backup_id).unlink(missing_ok=True)
        if isinstance(error, admin.AdminError):
            message = str(error)
        elif isinstance(error, _LimitExceeded):
            message = _limit_message(settings["max_archive_bytes"])
        elif isinstance(error, OSError) and error.errno == errno.ENOSPC:
            message = "磁碟空間不足，請清理後再建立備份。"
        else:
            message = "備份失敗，請確認影片檔完整且磁碟空間足夠。"
        if not reraise and not isinstance(error, (admin.AdminError, _LimitExceeded)):
            try:
                error_id = admin.record_error("backup", f"{type(error).__name__}: {error}", owner=actor, operation="backup.create")
                message += f"（錯誤代碼：{error_id}）"
            except Exception:
                pass
        with store.connect() as db:
            db.execute("UPDATE admin_backups SET status='failed',finished_at=?,error=?,claim_until=0 WHERE id=?", (time.time(), message, backup_id))
            admin._audit(db, actor, "backup.failed", backup_id, message)
        if reraise:
            if isinstance(error, _LimitExceeded):
                raise admin.AdminError(413, message) from None
            raise
    _retain(settings["retain_count"])
    return _registered(backup_id)


def create_backup(actor="system"):
    with _lock("operations"):
        backup_id, settings, mode, ready = _begin(actor)
        return _produce(actor, backup_id, settings, mode) if ready else _registered(backup_id)


def start_backup(actor="system"):
    global _WORKER
    with _WORKER_LOCK:
        if _WORKER is not None and _WORKER.is_alive():
            raise admin.AdminError(409, BUSY)
        ready, result = threading.Event(), {}

        def run():
            try:
                with _operations_or_busy():
                    backup_id, settings, mode, _ = _begin(actor)
                    result["backup"] = _registered(backup_id)
                    ready.set()
                    _produce(actor, backup_id, settings, mode, reraise=False)
            except Exception as error:
                if not ready.is_set():
                    result["error"] = error
                else:
                    try:
                        admin.record_error("backup", str(error), owner=actor, operation="backup.create")
                    except Exception:
                        pass
            finally:
                ready.set()

        _WORKER = threading.Thread(target=run, name="vidora-backup", daemon=True)
        _WORKER.start()
    ready.wait()
    if "error" in result:
        raise result["error"]
    return result["backup"]


def wait_for_worker(timeout=None):
    with _WORKER_LOCK:
        worker = _WORKER
    if worker is not None:
        worker.join(timeout)


def validate_backup(actor, backup_id):
    with _operations_or_busy():
        row = _registered(backup_id)
        if row["status"] not in {"complete", "invalid"}:
            raise admin.AdminError(409, "Backup is not available")
        try:
            path = _archive(backup_id)
            if _digest(path) != row["sha256"]:
                raise ValueError("Archive checksum mismatch")
            with tempfile.TemporaryDirectory(prefix=".partial-", dir=_root()) as temporary:
                verify_archive(path, Path(temporary))
            status = "complete"
        except (OSError, ValueError, KeyError, TypeError, AttributeError, sqlite3.Error, database.StorageEncryptionError, tarfile.TarError, EOFError):
            status = "invalid"
        with store.connect() as db:
            db.execute("UPDATE admin_backups SET status=? WHERE id=?", (status, backup_id))
            admin._audit(db, actor, "backup.validate", backup_id, status)
        return _registered(backup_id)


@contextmanager
def download_backup(backup_id):
    """Yield (Path, attachment filename); context MUST span response streaming."""
    global _DOWNLOADS
    with _operations_or_busy():
        row = _registered(backup_id)
        path = _archive(backup_id)
        if row["status"] != "complete" or not path.is_file() or _digest(path) != row["sha256"]:
            raise admin.AdminError(409, "Backup is not valid for download")
        with _DOWNLOADS_LOCK:
            _DOWNLOADS += 1
        try:
            yield path, "vidora-backup-" + backup_id + ".vdb"
        finally:
            with _DOWNLOADS_LOCK:
                _DOWNLOADS -= 1


def delete_backup(actor, backup_id):
    with _lock("operations", blocking=False):
        if downloading():
            raise admin.AdminError(409, "Download in progress")
        row = _registered(backup_id)
        if row["status"] == "running":
            raise admin.AdminError(409, "Backup is in progress")
        _archive(backup_id).unlink(missing_ok=True)
        with store.connect() as db:
            db.execute("DELETE FROM admin_backups WHERE id=?", (backup_id,))
            admin._audit(db, actor, "backup.delete", backup_id)
    return {"deleted": True}


def upload_backup(actor, stream, length):
    settings = get_settings()
    max_bytes = min(settings["max_archive_bytes"], HARD_BYTES)
    if length > max_bytes:
        raise admin.AdminError(413, f"Backup exceeds maximum archive bytes ({max_bytes} bytes)")
    backup_id = str(uuid.uuid4())
    _root().mkdir(parents=True, exist_ok=True)
    temp_path = _root() / f".partial-upload-{backup_id}.vdb"
    final_path = None
    try:
        # Only uploads serialize on "upload"; the global "operations" lock is held
        # for two short phases so a slow client cannot block scheduled backups,
        # downloads or other backup routes.
        with _lock("upload", blocking=False):
            with _lock("operations", blocking=False):
                if downloading():
                    raise admin.AdminError(409, "Download in progress")
                with store.connect() as db:
                    if db.execute("SELECT COUNT(*) FROM admin_backups").fetchone()[0] >= 100:
                        raise admin.AdminError(409, "Backup registry is full; remove old failed backups")
                _recover()
            hasher = hashlib.sha256()
            received = 0
            with temp_path.open("xb") as target:
                os.chmod(temp_path, 0o600)
                while received < length:
                    chunk = stream.read(min(CHUNK, length - received))
                    if not chunk:
                        break
                    hasher.update(chunk)
                    target.write(chunk)
                    received += len(chunk)
                    if received > max_bytes:
                        raise admin.AdminError(413, f"Backup exceeds maximum archive bytes ({max_bytes} bytes)")
                if received < length:
                    raise admin.AdminError(400, "Unexpected end of upload stream")
                target.flush()
                os.fsync(target.fileno())
            digest = hasher.hexdigest()
            size = received
            with tempfile.TemporaryDirectory(prefix=".partial-", dir=_root()) as temporary:
                manifest = verify_archive(temp_path, Path(temporary), limit=max_bytes)
            mode = manifest["storage_mode"]
            if mode != _mode():
                raise admin.AdminError(
                    400, "備份封存的儲存模式與目前部署設定不符；請先設定相符的儲存後端後再上傳。")
            with _lock("operations", blocking=False):
                final_path = _archive(backup_id)
                os.replace(temp_path, final_path)
                with store.connect() as db:
                    db.execute(
                        "INSERT INTO admin_backups(id,status,created_at,finished_at,size_bytes,sha256,storage_mode,claim_until) "
                        "VALUES(?,'complete',?,?,?,?,?,0)",
                        (backup_id, time.time(), time.time(), size, digest, mode),
                    )
                    admin._audit(db, actor, "backup.upload", backup_id, f"Uploaded verified backup archive ({size} bytes)")
                # Registered: a later failure must not delete the referenced archive.
                final_path = None
                _retain(settings["retain_count"])
        return _registered(backup_id)
    except (admin.AdminError, ValueError, KeyError, TypeError, sqlite3.Error, database.StorageEncryptionError, tarfile.TarError, EOFError, OSError) as err:
        if final_path is not None:
            final_path.unlink(missing_ok=True)
        if isinstance(err, admin.AdminError):
            raise
        raise admin.AdminError(400, f"無效或已損毀的備份檔案: {err}")
    finally:
        temp_path.unlink(missing_ok=True)



def restore_backup(actor, backup_id, payload):
    from . import restore
    if not isinstance(payload, dict):
        raise admin.AdminError(400, "要求格式不正確。")
    confirm = payload.get("confirm")
    if confirm != "RESTORE":
        raise admin.AdminError(400, "必須確認還原操作（confirm 必須為 'RESTORE'）。")
    if not payload.get("acknowledge_separate_secrets"):
        raise admin.AdminError(400, "必須確認已知悉外置金鑰與外部密鑰需求。")

    row = _registered(backup_id)
    if row["status"] != "complete":
        raise admin.AdminError(409, "備份狀態不完整，無法執行還原。")
    path = _archive(backup_id)
    if not path.is_file():
        raise admin.AdminError(404, "找不到備份封存檔案。")
    if _digest(path) != row["sha256"]:
        raise admin.AdminError(409, "備份雜湊值不符，檔案可能已損毀。")

    try:
        return restore.restore_archive(
            path,
            confirm=True,
            acknowledge_separate_secrets=True,
            online=True,
            actor=actor,
        )
    except admin.AdminError:
        raise
    except ValueError as err:
        raise admin.AdminError(400, str(err))
    except Exception as err:
        try:
            detail = admin.credential_redactor()(f"{type(err).__name__}: {err}")[:2000]
        except Exception:
            detail = f"{type(err).__name__}: 詳細資料無法安全產生。"
        try:
            admin.record_error("restore", detail, owner=actor, operation="backup.restore")
        except Exception:
            pass
        raise admin.AdminError(500, "線上還原失敗，詳細資料請查看服務錯誤紀錄。")


def tick():
    try:
        with _lock("operations", blocking=False):
            _recover()
            now = datetime.now(timezone.utc)
            today = now.date().isoformat()
            with store.connect() as db:
                db.execute("BEGIN IMMEDIATE")
                row = db.execute("SELECT payload,last_day FROM admin_backup_settings WHERE id=1").fetchone()
                settings = json.loads(row[0])
                if not settings["enabled"] or now.strftime("%H:%M") < settings["daily_utc"] or row[1] == today:
                    return None
                # Durable day claim survives restart/failure; do not retry endlessly.
                db.execute("UPDATE admin_backup_settings SET last_day=? WHERE id=1", (today,))
            backup_id, settings, mode, ready = _begin("system", scheduled=True)
            if ready:
                return _produce("system", backup_id, settings, mode)
            _retain(settings["retain_count"])
            return _registered(backup_id)
    except admin.AdminError as error:
        if error.status == 409:
            return None
        raise
