"""Restore a verified Vidora archive.

Offline: python -m vidora.restore ARCHIVE --confirm RESTORE
--acknowledge-separate-secrets. No network; input is an explicit local archive.
Online: the administrator API calls restore_archive(..., online=True) under an
exclusive snapshot barrier while no background job can claim work.

Rollback directories retain the previous DB/media (private mode). .restore-pending
identifies an interrupted swap; the server rolls it back at startup and
`python -m vidora.restore --recover` performs the same rollback by hand.
"""
import argparse
import json
import os
import shutil
import sys
import tempfile
import uuid
from contextlib import contextmanager
from pathlib import Path

from . import admin, backups, store

JOURNAL = ".restore-pending"
BARRIER_TIMEOUT = 30.0


def _journal_path():
    return store.DATA_DIR / JOURNAL


def pending_journal():
    """Parsed .restore-pending journal, or None when no restore was interrupted."""
    path = _journal_path()
    if not (path.exists() or path.is_symlink()):
        return None
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        data = None
    if not isinstance(data, dict):
        return {"rollback": "", "database": store.DB_PATH.name}
    return data


def recover_pending(actor="restore-recovery"):
    """Roll back an interrupted swap. Only safe while no restore is in flight."""
    journal = pending_journal()
    if journal is None:
        return None
    root = store.DATA_DIR
    name = journal.get("rollback")
    rollback = root / name if isinstance(name, str) and name not in {"", ".", ".."} and "/" not in name and "\\" not in name else None
    restored = []
    if rollback is not None and rollback.is_dir() and not rollback.is_symlink():
        for saved in sorted(rollback.iterdir()):
            if saved.is_symlink() or saved.name in {".", ".."}:
                raise ValueError("Unsafe rollback entry")
            target = root / saved.name
            if target.is_symlink():
                raise ValueError("Unsafe restore target")
            if target.is_dir():
                shutil.rmtree(target)
            else:
                target.unlink(missing_ok=True)
            os.replace(saved, target)
            restored.append(saved.name)
        shutil.rmtree(rollback, ignore_errors=True)
    _journal_path().unlink(missing_ok=True)
    try:
        admin.audit(actor, "backup.restore.recovered", name or "unknown",
                    "Rolled back interrupted restore: " + ",".join(restored))
    except Exception:
        pass
    return {"recovered": True, "restored": restored, "rollback_directory": name or ""}


@contextmanager
def _restore_guards(online=False):
    if not online:
        with backups.server_guard(), backups._lock("operations", blocking=False), backups._activity(exclusive=True):
            yield
        return
    with backups._lock("operations", blocking=False):
        if backups.downloading():
            raise admin.AdminError(409, "Download in progress")
        if pending_journal() is not None:
            raise admin.AdminError(409, "上一次線上還原未完成，請先執行 python -m vidora.restore --recover 復原後再試。")
        if store.list_processing_jobs(active_only=True):
            raise admin.AdminError(409, "背景處理工作執行中，請等待工作完成或取消後再執行還原。")
        # Announce the intent first: run_job refuses to claim work while it exists,
        # so the barrier request below cannot be overtaken by a fresh job.
        backups.set_restore_intent()
        try:
            with backups._activity(exclusive=True, timeout=BARRIER_TIMEOUT):
                if store.list_processing_jobs(active_only=True):
                    raise admin.AdminError(409, "背景處理工作執行中，請等待工作完成或取消後再執行還原。")
                yield
        finally:
            backups.clear_restore_intent()


def restore_archive(archive, *, confirm=False, acknowledge_separate_secrets=False, online=False, actor=None):
    if confirm not in (True, "RESTORE") or acknowledge_separate_secrets is not True:
        raise ValueError("Explicit RESTORE confirmation and separate-secret acknowledgement are required")
    archive = Path(archive)
    if not archive.is_file() or archive.is_symlink():
        raise ValueError("Archive must be a regular local file")
    with _restore_guards(online=online):
        root = store.DATA_DIR
        pending = _journal_path()
        if pending.exists() or pending.is_symlink():
            raise ValueError("Unfinished restore requires manual rollback before proceeding")
        if store.DB_PATH.parent.resolve() != root.resolve():
            raise ValueError("Database must be inside data directory")
        media = root / "media"
        for path in (store.DB_PATH, media):
            if path.is_symlink():
                raise ValueError("Restore targets must not be symlinks")
        rollback = root / ("restore-rollback-" + str(uuid.uuid4()))
        with tempfile.TemporaryDirectory(prefix=".restore-stage-", dir=root) as temporary:
            stage = Path(temporary)
            os.chmod(stage, 0o700)
            manifest = backups.verify_archive(archive, stage)
            if manifest["storage_mode"] != backups._mode():
                raise ValueError("Archive storage mode differs from configured storage; configure matching backend first")
            (stage / "media").mkdir(exist_ok=True, mode=0o700)
            rollback.mkdir(mode=0o700)
            moved, installed = [], []
            try:
                with pending.open("x", encoding="utf-8") as journal:
                    os.chmod(pending, 0o600)
                    journal.write(json.dumps({"rollback": rollback.name, "database": store.DB_PATH.name}))
                    journal.flush()
                    os.fsync(journal.fileno())
                # Keep WAL/SHM with the old DB. Never pair old WAL with new DB.
                targets = [store.DB_PATH, Path(str(store.DB_PATH) + "-wal"), Path(str(store.DB_PATH) + "-shm")]
                if manifest["storage_mode"] == "local":
                    targets.append(media)
                for target in targets:
                    if target.is_symlink():
                        raise ValueError("Unsafe restore target")
                    if target.exists():
                        saved = rollback / target.name
                        os.replace(target, saved)
                        moved.append((saved, target))
                for source, target in [(stage / "database.sqlite3", store.DB_PATH)] + ([(stage / "media", media)] if manifest["storage_mode"] == "local" else []):
                    os.replace(source, target)
                    installed.append(target)
                backups._check_db(store.DB_PATH, manifest["schema_version"])
                if online:
                    store.initialize()
                    admin.sync_users()
                audit_actor = actor or ("online-web" if online else "offline-cli")
                audit_detail = "Verified online restore; external secrets required" if online else "Verified offline restore; external secrets required"
                admin.audit(audit_actor, "backup.restore", archive.name, audit_detail)
                pending.unlink()
            except BaseException:
                for target in reversed(installed):
                    if target.is_dir():
                        shutil.rmtree(target)
                    else:
                        target.unlink(missing_ok=True)
                for saved, target in reversed(moved):
                    os.replace(saved, target)
                pending.unlink(missing_ok=True)
                raise
        return {"restored": True, "rollback_directory": rollback.name,
                "warning": "Supply the original VIDORA_DATABASE_KEY and separate API-key/environment/session secrets; losing the database key prevents database and backup recovery. S3 objects require separate recovery."}


def main(argv=None):
    parser = argparse.ArgumentParser(description="Restore verified Vidora database/local media with server stopped. Keep encryption keys separately; archives never include the master key.")
    parser.add_argument("archive", type=Path, nargs="?", help="Explicit local Vidora archive path")
    parser.add_argument("--confirm", choices=["RESTORE"])
    parser.add_argument("--acknowledge-separate-secrets", action="store_true", help="Acknowledge original external encryption key/environment are required")
    parser.add_argument("--recover", action="store_true", help="Roll back an interrupted restore recorded in .restore-pending")
    args = parser.parse_args(argv)
    if args.recover:
        if args.archive is not None:
            parser.error("--recover does not accept an archive path")
        try:
            result = recover_pending(actor="offline-cli")
        except Exception as error:
            print("Recovery failed: " + str(error), file=sys.stderr)
            return 1
        print(json.dumps(result or {"recovered": False}))
        return 0
    if args.archive is None or args.confirm != "RESTORE":
        parser.error("an archive path and --confirm RESTORE are required")
    try:
        result = restore_archive(args.archive, confirm=True, acknowledge_separate_secrets=args.acknowledge_separate_secrets)
    except Exception as error:
        print("Restore refused/failed: " + str(error), file=sys.stderr)
        return 1
    print(json.dumps(result))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
