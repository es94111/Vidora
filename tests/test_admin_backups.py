import json
import os
import shutil
from vidora.database import sqlite3
import subprocess
import sys
import tempfile
import threading
import unittest
import uuid
import io
import tarfile
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from unittest import mock

from vidora import admin, archive_crypto, backups, database, jobs, restore, store


class BackupTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(dir=Path.cwd())
        self.root = Path(self.temp.name)
        self.patches = [mock.patch.object(store, "DATA_DIR", self.root),
                        mock.patch.object(store, "DB_PATH", self.root / "vidora.sqlite3"),
                        mock.patch.dict(os.environ, {"VIDORA_S3_BUCKET": ""})]
        for patch in self.patches:
            patch.start()
        store.initialize()
        with store.connect() as db:
            backups.install_schema(db)
            db.execute("CREATE TABLE backup_test(value TEXT)")
            db.execute("INSERT INTO backup_test VALUES('original')")
        (self.root / "media").mkdir()
        (self.root / "media" / "sample.bin").write_bytes(b"media" * 2000)
        (self.root / "master.key").write_text("master-secret")
        (self.root / ".env").write_text("session-secret")

    def tearDown(self):
        backups.wait_for_worker()
        for patch in reversed(self.patches):
            patch.stop()
        self.temp.cleanup()

    def backup(self):
        return backups.create_backup("admin@example.test")

    def archive(self, row):
        return self.root / "admin-backups" / (row["id"] + ".vdb")

    def contents(self, row):
        with archive_crypto.decrypted_reader(self.archive(row), backups.HARD_BYTES) as stream, tarfile.open(fileobj=stream, mode="r|gz") as archive:
            return {info.name: archive.extractfile(info).read() for info in archive}

    def write_archive(self, path, members, symlink=None):
        path.unlink(missing_ok=True)
        with archive_crypto.encrypted_writer(path) as stream, tarfile.open(fileobj=stream, mode="w|gz") as archive:
            for name, data in members.items():
                info = tarfile.TarInfo(name)
                if name == symlink:
                    info.type, info.linkname = tarfile.SYMTYPE, "outside"
                else:
                    info.size = len(data)
                archive.addfile(info, io.BytesIO(data))

    def test_roundtrip_secrets_audit_and_validation(self):
        row = self.backup()
        self.assertEqual(row["status"], "complete")
        self.assertEqual(backups.validate_backup("admin", row["id"])["status"], "complete")
        contents = self.contents(row)
        self.assertEqual(set(contents), {"manifest.json", "database.sqlite3", "media/sample.bin"})
        self.assertNotIn(b"master-secret", contents["manifest.json"])
        self.assertNotIn(b"original", contents["database.sqlite3"])
        self.assertNotIn(b"sample.bin", self.archive(row).read_bytes())
        with store.connect() as db:
            db.execute("UPDATE backup_test SET value='changed'")
        (self.root / "media" / "sample.bin").write_bytes(b"changed")
        result = restore.restore_archive(self.archive(row), confirm=True, acknowledge_separate_secrets=True)
        self.assertEqual((self.root / "media" / "sample.bin").read_bytes(), b"media" * 2000)
        self.assertTrue((self.root / result["rollback_directory"] / "vidora.sqlite3").is_file())
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT value FROM backup_test").fetchone()[0], "original")
            self.assertTrue(db.execute("SELECT count(*) FROM admin_audit WHERE action='backup.create'").fetchone()[0])
        self.assertEqual((self.root / "master.key").read_text(), "master-secret")

    def test_settings_atomic_and_disabled(self):
        self.assertIsNone(backups.tick())
        original = backups.get_settings()
        for payload in ({"enabled": True, "retain_count": 0}, {"daily_utc": "25:30"}, {"max_archive_bytes": True}, {"path": "bad"}, {"enabled": 1}, {"daily_utc": "x" * 100000}):
            with self.assertRaises(admin.AdminError):
                backups.save_settings("admin", payload)
            self.assertEqual(backups.get_settings(), original)
        backups.save_settings("admin", {"retain_count": 2})
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT count(*) FROM admin_audit WHERE action='backup.settings'").fetchone()[0], 1)

    def test_schedule_restart_claim_and_retention(self):
        backups.save_settings("admin", {"enabled": True, "daily_utc": "00:00", "retain_count": 2})
        first = backups.tick()
        self.assertEqual(first["status"], "complete")
        self.assertIsNone(backups.tick())
        with store.connect() as db:
            backups.install_schema(db)
        self.assertIsNone(backups.tick())
        self.backup()
        self.backup()
        self.assertEqual(backups.list_backups()["total"], 2)
        self.assertFalse(self.archive(first).exists())

    def test_background_packaging_keeps_website_responsive_and_refuses_conflicts(self):
        previous = self.backup()
        packing, release = threading.Event(), threading.Event()
        original = backups._write_archive

        def pack(*args):
            packing.set()
            if not release.wait(5):
                raise TimeoutError("packaging not released")
            return original(*args)

        with mock.patch.object(backups, "_write_archive", side_effect=pack):
            try:
                row = backups.start_backup("admin")
                self.assertEqual(row["status"], "running")
                self.assertTrue(packing.wait(3))
                with ThreadPoolExecutor(max_workers=1) as pool:
                    def read_and_write():
                        with store.connect() as db:
                            db.execute("INSERT INTO backup_test VALUES('while packing')")
                            return db.execute("SELECT COUNT(*) FROM backup_test").fetchone()[0]
                    self.assertEqual(pool.submit(read_and_write).result(timeout=2), 2)
                for action in (lambda: backups.start_backup(),
                               lambda: backups.validate_backup("admin", previous["id"]),
                               lambda: backups.download_backup(previous["id"]).__enter__()):
                    with self.assertRaises(admin.AdminError) as raised:
                        action()
                    self.assertEqual(raised.exception.status, 409)
                self.assertTrue(backups.list_backups({"status": "complete"})["running"])
            finally:
                release.set()
                backups.wait_for_worker()
        self.assertEqual(backups._registered(row["id"])["status"], "complete")
        self.assertFalse(backups.list_backups()["running"])

    def test_preflight_disk_space_and_scheduled_limit_failure(self):
        with mock.patch.object(backups.shutil, "disk_usage", return_value=shutil._ntuple_diskusage(100, 100, 0)):
            with self.assertRaises(admin.AdminError) as raised:
                self.backup()
        self.assertEqual(raised.exception.status, 409)
        self.assertIn("磁碟空間不足", str(raised.exception))
        self.assertEqual(backups.list_backups()["total"], 0)
        backups.save_settings("admin", {"enabled": True, "daily_utc": "00:00"})
        with mock.patch.object(backups, "_estimate", return_value=(backups.HARD_BYTES + 1, 1024)):
            row = backups.tick()
        self.assertEqual(row["status"], "failed")
        self.assertIn("100 GiB", row["error"])
        self.assertIsNone(backups.tick())

    def test_hard_links_preserve_snapshot_during_atomic_media_replacement(self):
        original = backups._write_archive
        live = self.root / "media" / "sample.bin"

        def pack(*args):
            replacement = self.root / "replacement"
            replacement.write_bytes(b"new media")
            with backups.mutation_guard():
                os.replace(replacement, live)
                with store.connect() as db:
                    db.execute("UPDATE backup_test SET value='new'")
            return original(*args)

        with mock.patch.object(backups, "_write_archive", side_effect=pack):
            row = self.backup()
        self.assertEqual(self.contents(row)["media/sample.bin"], b"media" * 2000)
        self.assertEqual(live.read_bytes(), b"new media")
        self.assertEqual(backups.validate_backup("admin", row["id"])["status"], "complete")

    def test_in_place_media_changes_retry_snapshot(self):
        original, calls = backups._write_archive, []

        def pack(*args):
            calls.append(True)
            if len(calls) == 1:
                (self.root / "media" / "sample.bin").write_bytes(b"changed in place")
            return original(*args)

        with mock.patch.object(backups, "_write_archive", side_effect=pack):
            row = self.backup()
        self.assertEqual(len(calls), 2)
        self.assertEqual(self.contents(row)["media/sample.bin"], b"changed in place")
        self.assertEqual(list((self.root / "admin-backups").glob(".partial-*")), [])

    def test_unsupported_hard_links_fall_back_to_guarded_snapshot(self):
        import errno
        original = backups._write_archive

        def pack(*args):
            self.assertTrue(backups._LOCAL.activity[str(self.root.resolve())])
            return original(*args)

        with mock.patch.object(backups.os, "link", side_effect=OSError(errno.EXDEV, "unsupported")), \
                mock.patch.object(backups, "_write_archive", side_effect=pack):
            row = self.backup()
        self.assertEqual(self.contents(row)["media/sample.bin"], b"media" * 2000)

    def test_failed_records_do_not_evict_successful_backups(self):
        backups.save_settings("admin", {"retain_count": 2})
        complete = [self.backup(), self.backup()]
        with store.connect() as db:
            for index in range(25):
                db.execute("INSERT INTO admin_backups(id,status,created_at,storage_mode) VALUES(?,'failed',?,'local')",
                           (str(uuid.uuid4()), 9999999999 + index))
        backups._retain(2)
        self.assertEqual(backups.list_backups()["total"], 22)
        self.assertTrue(all(self.archive(row).exists() for row in complete))

    def test_limit_defaults_and_migration_preserve_customized_limits(self):
        from vidora import migrations
        self.assertEqual(backups.get_settings()["max_archive_bytes"], 100 * 1024**3)
        backups.save_settings("admin", {"max_archive_bytes": 100 * 1024**3})
        with self.assertRaises(admin.AdminError):
            backups.save_settings("admin", {"max_archive_bytes": 100 * 1024**3 + 1})
        for old, expected in ((2 * 1024**3, 100 * 1024**3), (5 * 1024**3, 5 * 1024**3)):
            with store.connect() as db:
                db.execute("UPDATE admin_backup_settings SET payload=?", (json.dumps({**backups.DEFAULTS, "max_archive_bytes": old}),))
                migrations._backup_size_limit(db, "")
            self.assertEqual(backups.get_settings()["max_archive_bytes"], expected)

    def test_pagination_aliases_use_exact_offsets(self):
        with store.connect() as db:
            for created in range(5):
                db.execute("INSERT INTO admin_backups(id,status,created_at,storage_mode) VALUES(?,'failed',?,'local')",
                           (str(uuid.uuid4()), created))
        page = backups.list_backups({"page": "2", "page_size": "2"})
        self.assertEqual([row["created_at"] for row in page["items"]], [2, 1])
        self.assertEqual((page["page"], page["offset"], page["limit"]), (2, 2, 2))
        offset = backups.list_backups({"offset": "1", "limit": "2", "page": "ignored"})
        self.assertEqual([row["created_at"] for row in offset["items"]], [3, 2])
        self.assertEqual((offset["page"], offset["offset"], offset["page_size"]), (1, 1, 2))
        for values in ({"page": "0"}, {"offset": "-1"}, {"limit": "101"}, {"page": "invalid"}):
            with self.assertRaises(admin.AdminError):
                backups.list_backups(values)

    def test_interrupted_claim_cleanup(self):
        identifier = str(uuid.uuid4())
        with store.connect() as db:
            db.execute("INSERT INTO admin_backups(id,status,created_at,storage_mode,claim_until) VALUES(?,'running',0,'local',99999999999)", (identifier,))
        partial = self.root / "admin-backups" / ".partial-old"
        partial.mkdir(parents=True)
        (partial / "secret").write_text("partial")
        backups.tick()
        self.assertEqual(backups._registered(identifier)["status"], "failed")
        self.assertFalse(partial.exists())

    def test_failure_cleanup_and_safe_error(self):
        with mock.patch.object(backups, "_write_archive", side_effect=OSError("private path secret")):
            with self.assertRaises(OSError):
                self.backup()
        row = backups.list_backups()["items"][0]
        self.assertEqual(row["status"], "failed")
        self.assertNotIn("private", row["error"])
        self.assertEqual(list((self.root / "admin-backups").glob("*.vdb")), [])
        self.assertEqual(list((self.root / "admin-backups").glob(".partial-*")), [])

    def test_tampering_invalid_and_download_refused(self):
        row = self.backup()
        with self.archive(row).open("ab") as stream:
            stream.write(b"tamper")
        self.assertEqual(backups.validate_backup("admin", row["id"])["status"], "invalid")
        with self.assertRaises(admin.AdminError), backups.download_backup(row["id"]):
            pass

    def test_unregistered_and_traversal_ids(self):
        for identifier in ("../master.key", str(uuid.uuid4())):
            with self.assertRaises(admin.AdminError), backups.download_backup(identifier):
                pass
        row = self.backup()
        self.assertEqual(backups.delete_backup("admin", row["id"]), {"deleted": True})
        self.assertFalse(self.archive(row).exists())

    def test_malicious_archives_do_not_touch_original(self):
        row = self.backup()
        for name, symlink in (("../outside", False), ("media/link", True), ("C:/outside", False), ("media/CON", False)):
            bad = self.root / "bad.zip"
            members = {**self.contents(row), name: b"oops"}
            self.write_archive(bad, members, symlink=name if symlink else None)
            with self.assertRaises(ValueError):
                restore.restore_archive(bad, confirm=True, acknowledge_separate_secrets=True)
            self.assertFalse((self.root / "outside").exists())
            with store.connect() as db:
                self.assertEqual(db.execute("SELECT value FROM backup_test").fetchone()[0], "original")

    def test_server_lock_same_thread_and_size_guard(self):
        row = self.backup()
        with backups.server_guard():
            with self.assertRaises(admin.AdminError):
                restore.restore_archive(self.archive(row), confirm=True, acknowledge_separate_secrets=True)
        backups.save_settings("admin", {"max_archive_bytes": 1024**2})
        (self.root / "media" / "large.bin").write_bytes(b"X" * (2 * 1024**2))
        with self.assertRaises(admin.AdminError) as raised:
            self.backup()
        self.assertEqual(raised.exception.status, 413)
        self.assertIn("預估備份大小", str(raised.exception))
        self.assertEqual(backups.list_backups()["total"], 1)
        self.assertTrue(self.archive(row).exists())

    def test_symlink_metadata_rejected_without_host_privilege(self):
        fake = mock.Mock(st_mode=0o120777, st_file_attributes=0)
        original = Path.lstat
        def lstat(path, *args, **kwargs):
            if path.name == "sample.bin":
                return fake
            return original(path, *args, **kwargs)
        with mock.patch.object(Path, "lstat", lstat):
            with self.assertRaisesRegex(ValueError, "Symlink"):
                self.backup()

    def test_failed_daily_claim_is_not_retried_after_restart(self):
        backups.save_settings("admin", {"enabled": True, "daily_utc": "00:00"})
        with mock.patch.object(backups, "_write_archive", side_effect=OSError("disk full")):
            with self.assertRaises(OSError):
                backups.tick()
        with store.connect() as db:
            backups.install_schema(db)
        self.assertIsNone(backups.tick())
        self.assertEqual(backups.list_backups()["items"][0]["status"], "failed")

    def test_invalid_schema_and_database_quick_check_rejected(self):
        row = self.backup()
        bad = self.root / "bad.zip"
        for corrupt_database in (False, True):
            members = self.contents(row)
            manifest = json.loads(members["manifest.json"])
            manifest["schema_version"] = 99999
            if corrupt_database:
                import hashlib
                members["database.sqlite3"] = b"not a database"
                manifest["files"]["database.sqlite3"] = {"size": 14, "sha256": hashlib.sha256(b"not a database").hexdigest()}
            members["manifest.json"] = json.dumps(manifest).encode()
            self.write_archive(bad, members)
            with self.assertRaises((ValueError, sqlite3.Error, database.StorageEncryptionError)):
                restore.restore_archive(bad, confirm=True, acknowledge_separate_secrets=True)

    def test_internal_checksum_failure(self):
        row = self.backup()
        bad = self.root / "bad.vdb"
        members = self.contents(row)
        members["media/sample.bin"] = b"X" * len(members["media/sample.bin"])
        self.write_archive(bad, members)
        with self.assertRaises(ValueError):
            restore.restore_archive(bad, confirm=True, acknowledge_separate_secrets=True)

    def test_missing_referenced_media(self):
        with store.connect() as db:
            db.execute("INSERT INTO videos(id,title,settings_json,created_at,media_key,owner) VALUES('v','test','{}','now','missing','local')")
        with self.assertRaises(ValueError) as raised:
            self.backup()
        self.assertEqual(
            str(raised.exception),
            'Database references missing local media (1 missing): "media/missing"',
        )

    def test_active_media_asset_missing(self):
        with store.connect() as db:
            db.execute(
                "INSERT INTO videos(id,title,settings_json,created_at,media_key,owner) "
                "VALUES('asset-video','test','{}','now','','local')"
            )
            db.execute(
                "INSERT INTO media_assets(id,video_id,owner,storage_key,purpose,source_version,"
                "mime_type,created_at) VALUES('asset','asset-video','local','active-missing',"
                "'source',1,'video/mp4','now')"
            )
        with self.assertRaises(ValueError) as raised:
            self.backup()
        self.assertEqual(
            str(raised.exception),
            'Database references missing local media (1 missing): "media/active-missing"',
        )

    def test_retired_and_orphaned_media_assets_do_not_block_backup(self):
        with store.connect() as db:
            db.execute(
                "INSERT INTO videos(id,title,settings_json,created_at,media_key,owner) "
                "VALUES('live-video','test','{}','now','','local')"
            )
            db.execute(
                "INSERT INTO media_assets(id,video_id,owner,storage_key,purpose,source_version,"
                "mime_type,created_at,retired_at) VALUES('retired','live-video','local',"
                "'retired-missing','source',1,'video/mp4','now','now')"
            )

        db = database.connect(store.DB_PATH)
        try:
            db.execute("PRAGMA foreign_keys = OFF")
            db.execute(
                "INSERT INTO media_assets(id,video_id,owner,storage_key,purpose,source_version,"
                "mime_type,created_at) VALUES('orphan','deleted-video','local','orphan-missing',"
                "'source',1,'video/mp4','now')"
            )
            db.commit()
        finally:
            db.close()

        row = self.backup()
        self.assertEqual(row["status"], "complete")
        self.assertEqual(
            set(self.contents(row)),
            {"manifest.json", "database.sqlite3", "media/sample.bin"},
        )

    def test_s3_notice_no_network_or_media(self):
        with mock.patch.dict(os.environ, {"VIDORA_S3_BUCKET": "external-bucket"}):
            self.assertIn("external backup", backups.get_settings()["media_notice"])
            row = self.backup()
            self.assertEqual(set(self.contents(row)), {"database.sqlite3", "manifest.json"})

    def test_symlink_rejected(self):
        link = self.root / "media" / "linked"
        try:
            link.symlink_to(self.root / "master.key")
        except OSError:
            self.skipTest("Host cannot create symlinks")
        with self.assertRaisesRegex(ValueError, "Symlink"):
            self.backup()

    def test_server_lock_refuses_restore_cross_process(self):
        row = self.backup()
        with backups.server_guard():
            env = {**os.environ, "VIDORA_DATA_DIR": str(self.root)}
            proc = subprocess.run([sys.executable, "-m", "vidora.restore", str(self.archive(row)), "--confirm", "RESTORE", "--acknowledge-separate-secrets"], env=env, capture_output=True, text=True, timeout=15)
        self.assertEqual(proc.returncode, 1)
        self.assertIn("running", proc.stderr)

    def test_restore_confirmation_and_rollback(self):
        row = self.backup()
        with self.assertRaises(ValueError):
            restore.restore_archive(self.archive(row))
        original = os.replace
        failed = False
        def replace(source, target):
            nonlocal failed
            if Path(source).name == "media" and ".restore-stage-" in str(source) and not failed:
                failed = True
                raise OSError("injected install failure")
            return original(source, target)
        with mock.patch.object(restore.os, "replace", side_effect=replace):
            with self.assertRaises(OSError):
                restore.restore_archive(self.archive(row), confirm=True, acknowledge_separate_secrets=True)
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT value FROM backup_test").fetchone()[0], "original")
        self.assertEqual((self.root / "media" / "sample.bin").read_bytes(), b"media" * 2000)
        self.assertFalse((self.root / ".restore-pending").exists())

    def test_shared_guard_concurrent_heartbeat_and_exclusive_barrier(self):
        with backups.mutation_guard():
            with backups.mutation_guard():
                with ThreadPoolExecutor(max_workers=1) as pool:
                    def heartbeat():
                        with backups.mutation_guard(), store.connect() as db:
                            return db.execute("SELECT 1").fetchone()[0]
                    self.assertEqual(pool.submit(heartbeat).result(timeout=5), 1)
        with backups._activity(exclusive=True):
            with backups.mutation_guard():
                pass

    def test_snapshot_waits_for_mutation_and_concurrent_backups(self):
        entered, release = threading.Event(), threading.Event()
        def writer():
            with backups.mutation_guard():
                entered.set()
                release.wait(10)
        with ThreadPoolExecutor(max_workers=3) as pool:
            active = pool.submit(writer)
            self.assertTrue(entered.wait(3))
            future = pool.submit(self.backup)
            try:
                self.assertFalse(future.done())
            finally:
                release.set()
            active.result(timeout=5)
            self.assertEqual(future.result(timeout=10)["status"], "complete")
            rows = list(pool.map(lambda _: self.backup(), range(2)))
        self.assertEqual(len({r["id"] for r in rows}), 2)

    def test_download_holds_retention_lock(self):
        row = self.backup()
        with backups.download_backup(row["id"]) as (path, filename):
            self.assertTrue(path.is_file())
            self.assertTrue(filename.endswith(".vdb"))
            with ThreadPoolExecutor(max_workers=1) as pool:
                future = pool.submit(backups.delete_backup, "admin", row["id"])
                with self.assertRaises(admin.AdminError):
                    future.result(timeout=5)
        self.assertTrue(path.is_file())

    def test_upload_backup_valid_and_corrupt(self):
        row = self.backup()
        data = self.archive(row).read_bytes()

        uploaded = backups.upload_backup("admin@example.test", io.BytesIO(data), len(data))
        self.assertEqual(uploaded["status"], "complete")
        self.assertEqual(uploaded["size_bytes"], len(data))
        self.assertEqual(uploaded["sha256"], row["sha256"])
        self.assertTrue(self.archive(uploaded).is_file())
        with store.connect() as db:
            self.assertTrue(db.execute("SELECT count(*) FROM admin_audit WHERE action='backup.upload'").fetchone()[0])

        with self.assertRaises(admin.AdminError) as ctx:
            backups.upload_backup("admin@example.test", io.BytesIO(b"corrupt-data-not-a-vdb"), 22)
        self.assertEqual(ctx.exception.status, 400)
        self.assertFalse(list((self.root / "admin-backups").glob(".partial-*")))

        with self.assertRaises(admin.AdminError) as ctx:
            backups.upload_backup("admin@example.test", io.BytesIO(data[:10]), len(data))
        self.assertEqual(ctx.exception.status, 400)

        with mock.patch.object(backups, "get_settings", return_value={"max_archive_bytes": 100, "retain_count": 5}):
            with self.assertRaises(admin.AdminError) as ctx:
                backups.upload_backup("admin@example.test", io.BytesIO(data), len(data))
            self.assertEqual(ctx.exception.status, 413)

    def test_online_restore_backup_flow(self):
        row = self.backup()
        with store.connect() as db:
            db.execute("UPDATE backup_test SET value='changed_online'")
        (self.root / "media" / "sample.bin").write_bytes(b"changed media")

        result = backups.restore_backup("admin@example.test", row["id"], {
            "confirm": "RESTORE",
            "acknowledge_separate_secrets": True,
        })
        self.assertTrue(result["restored"])
        self.assertEqual((self.root / "media" / "sample.bin").read_bytes(), b"media" * 2000)
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT value FROM backup_test").fetchone()[0], "original")
            self.assertTrue(db.execute("SELECT count(*) FROM admin_audit WHERE action='backup.restore'").fetchone()[0])
        self.assertTrue((self.root / result["rollback_directory"] / "vidora.sqlite3").is_file())

    def test_online_restore_guards_active_jobs_and_confirmation(self):
        row = self.backup()
        with self.assertRaises(admin.AdminError) as ctx:
            backups.restore_backup("admin@example.test", row["id"], "not-a-dict")
        self.assertEqual(ctx.exception.status, 400)

        with self.assertRaises(admin.AdminError) as ctx:
            backups.restore_backup("admin@example.test", row["id"], {"confirm": "WRONG", "acknowledge_separate_secrets": True})
        self.assertEqual(ctx.exception.status, 400)

        with self.assertRaises(admin.AdminError) as ctx:
            backups.restore_backup("admin@example.test", row["id"], {"confirm": "RESTORE", "acknowledge_separate_secrets": False})
        self.assertEqual(ctx.exception.status, 400)

        with self.assertRaises(admin.AdminError) as ctx:
            backups.restore_backup("admin@example.test", str(uuid.uuid4()), {"confirm": "RESTORE", "acknowledge_separate_secrets": True})
        self.assertEqual(ctx.exception.status, 404)

        with store.connect() as db:
            db.execute("UPDATE admin_backups SET status='invalid' WHERE id=?", (row["id"],))
        with self.assertRaises(admin.AdminError) as ctx:
            backups.restore_backup("admin@example.test", row["id"], {"confirm": "RESTORE", "acknowledge_separate_secrets": True})
        self.assertEqual(ctx.exception.status, 409)

        with store.connect() as db:
            db.execute("UPDATE admin_backups SET status='complete' WHERE id=?", (row["id"],))
        with mock.patch.object(store, "list_processing_jobs", return_value=[{"id": "job1", "status": "running"}]):
            with self.assertRaises(admin.AdminError) as ctx:
                backups.restore_backup("admin@example.test", row["id"], {"confirm": "RESTORE", "acknowledge_separate_secrets": True})
            self.assertEqual(ctx.exception.status, 409)
            self.assertIn("背景處理工作", str(ctx.exception))

    def test_upload_rejects_foreign_storage_mode_before_registration(self):
        with mock.patch.object(backups, "_mode", return_value="s3"):
            row = self.backup()
        self.assertEqual(self.contents(row).keys(), {"database.sqlite3", "manifest.json"})
        data = self.archive(row).read_bytes()

        with self.assertRaises(admin.AdminError) as ctx:
            backups.upload_backup("admin@example.test", io.BytesIO(data), len(data))
        self.assertEqual(ctx.exception.status, 400)
        self.assertIn("儲存模式", str(ctx.exception))
        self.assertFalse(list((self.root / "admin-backups").glob(".partial-*")))
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT count(*) FROM admin_backups").fetchone()[0], 1)

    def test_recover_pending_rolls_back_interrupted_swap(self):
        rollback = self.root / ("restore-rollback-" + str(uuid.uuid4()))
        rollback.mkdir(mode=0o700)
        (rollback / "media").mkdir()
        (rollback / "media" / "sample.bin").write_bytes(b"saved media")
        journal = self.root / restore.JOURNAL
        journal.write_text(json.dumps({"rollback": rollback.name, "database": store.DB_PATH.name}), encoding="utf-8")
        (self.root / "media" / "sample.bin").write_bytes(b"half-swapped media")
        self.assertIsNotNone(restore.pending_journal())

        with self.assertRaises(admin.AdminError) as ctx:
            restore.restore_archive(self.archive(self.backup()), confirm=True, acknowledge_separate_secrets=True, online=True)
        self.assertEqual(ctx.exception.status, 409)
        self.assertIn("--recover", str(ctx.exception))

        result = restore.recover_pending("test-suite")
        self.assertTrue(result["recovered"])
        self.assertEqual(result["restored"], ["media"])
        self.assertEqual((self.root / "media" / "sample.bin").read_bytes(), b"saved media")
        self.assertFalse(journal.exists())
        self.assertFalse(rollback.exists())
        self.assertIsNone(restore.pending_journal())
        self.assertIsNone(restore.recover_pending("test-suite"))
        with store.connect() as db:
            self.assertTrue(db.execute("SELECT count(*) FROM admin_audit WHERE action='backup.restore.recovered'").fetchone()[0])

    def test_recover_pending_rejects_unsafe_journal_paths(self):
        rollback = self.root / ("restore-rollback-" + str(uuid.uuid4()))
        rollback.mkdir(mode=0o700)
        (rollback / "media").mkdir()
        for name in ("../escape", "nested/path", "..", ""):
            (self.root / restore.JOURNAL).write_text(json.dumps({"rollback": name}), encoding="utf-8")
            result = restore.recover_pending("test-suite")
            self.assertEqual(result["restored"], [])
            self.assertTrue(rollback.is_dir())
            self.assertIsNone(restore.pending_journal())

    def test_recover_pending_cli(self):
        rollback = self.root / ("restore-rollback-" + str(uuid.uuid4()))
        rollback.mkdir(mode=0o700)
        (rollback / "media").mkdir()
        (rollback / "media" / "sample.bin").write_bytes(b"cli media")
        (self.root / restore.JOURNAL).write_text(json.dumps({"rollback": rollback.name}), encoding="utf-8")
        (self.root / "media" / "sample.bin").write_bytes(b"swapped media")
        env = {**os.environ, "VIDORA_DATA_DIR": str(self.root)}
        proc = subprocess.run([sys.executable, "-m", "vidora.restore", "--recover"], env=env, capture_output=True, text=True, timeout=30)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertTrue(json.loads(proc.stdout)["recovered"])
        self.assertEqual((self.root / "media" / "sample.bin").read_bytes(), b"cli media")
        self.assertFalse((self.root / restore.JOURNAL).exists())
        again = subprocess.run([sys.executable, "-m", "vidora.restore", "--recover"], env=env, capture_output=True, text=True, timeout=30)
        self.assertEqual(again.returncode, 0, again.stderr)
        self.assertEqual(json.loads(again.stdout), {"recovered": False})

    def test_restore_intent_blocks_new_job_claims(self):
        service = jobs.JobService(handlers={}, logger=lambda *_: None)
        backups.set_restore_intent()
        self.assertTrue(backups.restore_intent())
        with mock.patch.object(store, "claim_processing_job") as claim:
            self.assertIsNone(service.run_job("job-1"))
            claim.assert_not_called()
        with self.assertRaises(FileExistsError):
            backups.set_restore_intent()
        with backups._lock("operations"):
            backups._recover()
        self.assertFalse(backups.restore_intent())
        with mock.patch.object(store, "claim_processing_job", return_value=None) as claim:
            self.assertIsNone(service.run_job("job-1"))
            claim.assert_called_once()

    def test_recover_preserves_partials_of_a_live_upload(self):
        partial = self.root / "admin-backups" / ".partial-upload-live.vdb"
        partial.parent.mkdir(parents=True, exist_ok=True)
        partial.write_bytes(b"in-flight upload")
        entered, release = threading.Event(), threading.Event()

        def uploader():
            with backups._lock("upload", blocking=False):
                entered.set()
                release.wait(10)

        worker = threading.Thread(target=uploader, daemon=True)
        worker.start()
        try:
            self.assertTrue(entered.wait(5))
            with backups._lock("operations"):
                backups._recover()
            self.assertTrue(partial.is_file(), "a live upload owns its temporary archive")
            with self.assertRaises(admin.AdminError) as ctx:
                backups.upload_backup("admin@example.test", io.BytesIO(b"x"), 1)
            self.assertEqual(ctx.exception.status, 409)
        finally:
            release.set()
            worker.join(10)
        with backups._lock("operations"):
            backups._recover()
        self.assertFalse(partial.exists())

    def test_download_flag_is_visible_across_threads(self):
        row = self.backup()
        entered, release = threading.Event(), threading.Event()

        def downloader():
            with backups.download_backup(row["id"]):
                entered.set()
                release.wait(10)

        worker = threading.Thread(target=downloader, daemon=True)
        worker.start()
        try:
            self.assertTrue(entered.wait(5))
            self.assertTrue(backups.downloading())
            with self.assertRaises(admin.AdminError) as ctx:
                backups.upload_backup("admin@example.test", io.BytesIO(self.archive(row).read_bytes()), self.archive(row).stat().st_size)
            self.assertEqual(ctx.exception.status, 409)
        finally:
            release.set()
            worker.join(10)
        self.assertFalse(backups.downloading())


if __name__ == "__main__":
    unittest.main()
