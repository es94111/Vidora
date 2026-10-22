"""Registered database/media archives; offline restoration lives in vidora.restore.

Integration: install_schema(db) from migrations only. Hold server_guard() for the
server lifetime and mutation_guard() across every DB/media mutation (including
workers). All cooperating writers must use that guard for a quiescent snapshot.
Hold download_backup(id)'s context until HTTP streaming finishes. No HTTP caller
may choose a filesystem path. Master keys/environment/session secrets are NOT
included; encrypted database credentials require the original external key.
"""
import hashlib
import json
import os
import re
import shutil
import sqlite3
import stat
import tempfile
import threading
import time
import uuid
import zipfile
from contextlib import closing, contextmanager
from datetime import datetime, timezone
from pathlib import Path, PurePosixPath

from . import admin, app_version, migrations, store

CHUNK = 1024 * 1024
MAX_FILES = 100000
HARD_BYTES = 20 * 1024**3
DEFAULTS = {"enabled": False, "daily_utc": "03:00", "retain_count": 7,
            "max_archive_bytes": 2 * 1024**3}
_LOCKS = {}
_LOCAL = threading.local()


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
def _activity(exclusive=False):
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
            while not kernel.LockFileEx(handle, 1 | (2 if exclusive else 0), 0, 1, 0, ctypes.byref(overlap)):
                error = ctypes.get_last_error()
                if error != 33:
                    raise ctypes.WinError(error)
                time.sleep(0.02)
        else:
            import fcntl
            fcntl.flock(stream, fcntl.LOCK_EX if exclusive else fcntl.LOCK_SH)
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
            "restore_guidance": "Stop server; use python -m vidora.restore ARCHIVE --confirm RESTORE --acknowledge-separate-secrets. Save encryption master key and environment/session secrets separately; mismatched keys make encrypted credentials unreadable.",
            "consistency": "Quiescent snapshot only when all server and worker writers use mutation_guard; otherwise unavailable consistency guarantee.",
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
    path = _root() / (_id(backup_id) + ".zip")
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
    return {"items": [dict(row) for row in rows], "total": total, "page": page, "page_size": size, "limit": size, "offset": offset}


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
    return {row[0] for row in db.execute("SELECT media_key FROM videos WHERE media_key IS NOT NULL AND media_key != '' UNION SELECT storage_key FROM media_assets WHERE storage_key != ''")}


def _check_db(path, schema=None):
    with closing(sqlite3.connect(path)) as db:
        if db.execute("PRAGMA quick_check").fetchone()[0] != "ok":
            raise ValueError("Database integrity failure")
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
        for ref in refs:
            _safe_name(ref)
            if "media/" + ref not in names:
                raise ValueError("Database references missing local media")
    if len(files) > MAX_FILES:
        raise ValueError("Too many archive files")
    total, entries = 0, {}
    seen = set()
    with zipfile.ZipFile(path, "w", compression=zipfile.ZIP_DEFLATED, allowZip64=True) as archive:
        for name, source in files:
            _safe_name(name)
            if name.casefold() in seen:
                raise ValueError("Colliding archive names")
            seen.add(name.casefold())
            digest, size = hashlib.sha256(), 0
            with source.open("rb") as stream, archive.open(name, "w", force_zip64=True) as target:
                for chunk in iter(lambda: stream.read(CHUNK), b""):
                    total += len(chunk)
                    size += len(chunk)
                    if total > limit:
                        raise ValueError("Archive exceeds configured size limit")
                    digest.update(chunk)
                    target.write(chunk)
            entries[name] = {"size": size, "sha256": digest.hexdigest()}
        manifest = {"format": 1, "app_version": app_version(), "schema_version": schema, "storage_mode": mode,
                    "secrets": "External encryption key/environment/session secrets required separately", "files": entries}
        archive.writestr("manifest.json", json.dumps(manifest))
    if path.stat().st_size > limit:
        raise ValueError("Archive exceeds configured size limit")


def verify_archive(path, destination, limit=HARD_BYTES):
    """Extract only allowlisted members into a new private staging directory."""
    with zipfile.ZipFile(path) as archive:
        infos = archive.infolist()
        if len(infos) > MAX_FILES + 1 or len({i.filename.casefold() for i in infos}) != len(infos):
            raise ValueError("Duplicate or excessive archive members")
        for info in infos:
            _safe_name(info.filename)
            if info.is_dir() or stat.S_ISLNK(info.external_attr >> 16) or info.flag_bits & 1:
                raise ValueError("Unsupported archive member")
        info = archive.getinfo("manifest.json")
        if info.file_size > 16 * CHUNK:
            raise ValueError("Oversized manifest")
        manifest = json.loads(archive.read(info))
        if not isinstance(manifest, dict):
            raise ValueError("Invalid manifest")
        entries = manifest.get("files")
        if (manifest.get("format") != 1 or type(manifest.get("schema_version")) is not int
                or manifest.get("storage_mode") not in {"local", "s3"}
                or not isinstance(entries, dict) or "database.sqlite3" not in entries
                or set(entries) | {"manifest.json"} != {i.filename for i in infos}):
            raise ValueError("Invalid manifest")
        total = 0
        for name, expected in entries.items():
            p = _safe_name(name)
            if name != "database.sqlite3" and not (len(p.parts) > 1 and p.parts[0] == "media" and manifest["storage_mode"] == "local"):
                raise ValueError("Unexpected archive member")
            if not isinstance(expected, dict) or type(expected.get("size")) is not int or expected["size"] < 0:
                raise ValueError("Invalid manifest file")
            total += expected["size"]
            if total > limit or archive.getinfo(name).file_size != expected["size"]:
                raise ValueError("Archive size limit or mismatch")
            target = destination.joinpath(*p.parts)
            target.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
            digest, size = hashlib.sha256(), 0
            with archive.open(name) as source, target.open("xb") as output:
                os.chmod(target, 0o600)
                for chunk in iter(lambda: source.read(CHUNK), b""):
                    size += len(chunk)
                    if size > expected["size"]:
                        raise ValueError("Expanded file size mismatch")
                    digest.update(chunk)
                    output.write(chunk)
            if size != expected["size"] or digest.hexdigest() != expected.get("sha256"):
                raise ValueError("Archive checksum mismatch")
        _, refs = _check_db(destination / "database.sqlite3", manifest.get("schema_version"))
        if manifest["storage_mode"] == "local":
            for ref in refs:
                _safe_name(ref)
                if "media/" + ref not in entries:
                    raise ValueError("Missing media reference")
        return manifest


def _recover():
    # Called only under operations lock: no active producer/download can exist.
    # OS lock release expires a crashed producer immediately, even before the
    # persisted advisory claim_until deadline; never steal a live producer.
    with store.connect() as db:
        db.execute("UPDATE admin_backups SET status='failed',error='Interrupted backup',finished_at=? WHERE status='running'", (time.time(),))
    with store.connect() as db:
        failed = db.execute("SELECT id FROM admin_backups WHERE status='failed'").fetchall()
    for row in failed:
        _archive(row[0]).unlink(missing_ok=True)
    for path in _root().glob(".partial-*"):
        if path.is_dir() and not path.is_symlink():
            shutil.rmtree(path)


def _retain(count):
    with store.connect() as db:
        rows = db.execute("SELECT id FROM admin_backups WHERE status != 'running' ORDER BY created_at DESC,id DESC").fetchall()
    for row in rows[count:]:
        _archive(row[0]).unlink(missing_ok=True)
        with store.connect() as db:
            db.execute("DELETE FROM admin_backups WHERE id=?", (row[0],))


def _create(actor):
    if getattr(_LOCAL, "downloading", 0):
        raise admin.AdminError(409, "Download in progress")
    settings = get_settings()
    _recover()
    with store.connect() as db:
        if db.execute("SELECT COUNT(*) FROM admin_backups").fetchone()[0] >= 100:
            raise admin.AdminError(409, "Backup registry is full; remove old failed backups")
    backup_id, mode = str(uuid.uuid4()), _mode()
    with store.connect() as db:
        db.execute("INSERT INTO admin_backups(id,status,created_at,storage_mode,claim_until) VALUES(?,'running',?,?,?)", (backup_id, time.time(), mode, time.time()+3600))
        admin._audit(db, actor, "backup.create", backup_id)
    try:
        with tempfile.TemporaryDirectory(prefix=".partial-", dir=_root()) as temporary:
            temp = Path(temporary)
            os.chmod(temp, 0o700)
            snapshot, archive = temp / "database.sqlite3", temp / "archive.zip"
            with _activity(exclusive=True):
                with store.connect() as source, closing(sqlite3.connect(snapshot)) as target:
                    source.backup(target, pages=256, sleep=0.01)
                os.chmod(snapshot, 0o600)
                _write_archive(archive, snapshot, store.DATA_DIR / "media", mode, settings["max_archive_bytes"])
            os.chmod(archive, 0o600)
            digest, size = _digest(archive), archive.stat().st_size
            with archive.open("r+b") as stream:
                os.fsync(stream.fileno())
            os.replace(archive, _archive(backup_id))
        with store.connect() as db:
            db.execute("UPDATE admin_backups SET status='complete',finished_at=?,size_bytes=?,sha256=?,claim_until=0 WHERE id=?", (time.time(), size, digest, backup_id))
            admin._audit(db, actor, "backup.complete", backup_id)
    except Exception:
        _archive(backup_id).unlink(missing_ok=True)
        with store.connect() as db:
            db.execute("UPDATE admin_backups SET status='failed',finished_at=?,error='Backup failed; check media integrity and available disk space',claim_until=0 WHERE id=?", (time.time(), backup_id))
            admin._audit(db, actor, "backup.failed", backup_id)
        raise
    _retain(settings["retain_count"])
    return _registered(backup_id)


def create_backup(actor="system"):
    with _lock("operations"):
        return _create(actor)


def validate_backup(actor, backup_id):
    with _lock("operations"):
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
        except (OSError, ValueError, KeyError, TypeError, AttributeError, sqlite3.Error, zipfile.BadZipFile):
            status = "invalid"
        with store.connect() as db:
            db.execute("UPDATE admin_backups SET status=? WHERE id=?", (status, backup_id))
            admin._audit(db, actor, "backup.validate", backup_id, status)
        return _registered(backup_id)


@contextmanager
def download_backup(backup_id):
    """Yield (Path, attachment filename); context MUST span response streaming."""
    with _lock("operations"):
        row = _registered(backup_id)
        path = _archive(backup_id)
        if row["status"] != "complete" or not path.is_file() or _digest(path) != row["sha256"]:
            raise admin.AdminError(409, "Backup is not valid for download")
        _LOCAL.downloading = getattr(_LOCAL, "downloading", 0) + 1
        try:
            yield path, "vidora-backup-" + backup_id + ".zip"
        finally:
            _LOCAL.downloading -= 1


def delete_backup(actor, backup_id):
    with _lock("operations", blocking=False):
        if getattr(_LOCAL, "downloading", 0):
            raise admin.AdminError(409, "Download in progress")
        row = _registered(backup_id)
        if row["status"] == "running":
            raise admin.AdminError(409, "Backup is in progress")
        _archive(backup_id).unlink(missing_ok=True)
        with store.connect() as db:
            db.execute("DELETE FROM admin_backups WHERE id=?", (backup_id,))
            admin._audit(db, actor, "backup.delete", backup_id)
    return {"deleted": True}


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
            return _create("system")
    except admin.AdminError as error:
        if error.status == 409:
            return None
        raise
