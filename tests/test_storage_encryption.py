import hashlib
import json
import os
import sqlite3 as stock_sqlite
import tempfile
import unittest
import zipfile
from contextlib import closing
from pathlib import Path
from unittest import mock

from vidora import archive_crypto, backups, database, encrypt_storage, migrations, restore, store
from tests.helpers import StoreTestCase

SENTINEL = "storage-sentinel-9ecb85-機密逐字稿"


class EncryptionTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        with store.connect() as db:
            db.execute("CREATE TABLE secret_data(value TEXT)")
            db.execute("INSERT INTO secret_data VALUES(?)", (SENTINEL,))

    def test_stock_sqlite_and_wrong_key_cannot_read(self):
        self.assertNotIn(SENTINEL.encode(), store.DB_PATH.read_bytes())
        with closing(stock_sqlite.connect(store.DB_PATH)) as db, self.assertRaises(stock_sqlite.DatabaseError):
            db.execute("SELECT * FROM secret_data").fetchall()
        before = store.DB_PATH.read_bytes()
        with mock.patch.dict(os.environ, {"VIDORA_DATABASE_KEY": "ab" * 32}):
            with self.assertRaises(database.StorageEncryptionError):
                store.initialize()
        self.assertEqual(before, store.DB_PATH.read_bytes())
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT value FROM secret_data").fetchone()[0], SENTINEL)

    def test_damaged_database_is_not_replaced(self):
        path = self.data_dir / "damaged.sqlite3"
        with closing(database.connect(path)) as db:
            db.execute("CREATE TABLE damaged(value TEXT)")
            db.execute("INSERT INTO damaged VALUES(?)", (SENTINEL,))
            db.commit()
        content = bytearray(path.read_bytes())
        content[4500] ^= 1
        path.write_bytes(content)
        with self.assertRaises(database.StorageEncryptionError):
            with closing(database.connect(path, readonly=True)) as db:
                database.check(db)
        self.assertEqual(path.read_bytes(), bytes(content))

    def test_missing_invalid_key_creates_no_database(self):
        target = self.data_dir / "missing.sqlite3"
        for value in ("", "a" * 63, "z" * 64, "x' OR 1=1 --"):
            with mock.patch.dict(os.environ, {"VIDORA_DATABASE_KEY": value}):
                with self.assertRaises(database.StorageEncryptionError):
                    database.connect(target)
            self.assertFalse(target.exists())

    def test_cipher_unavailable_fails_closed(self):
        db = stock_sqlite.connect(":memory:")
        self.addCleanup(db.close)
        with self.assertRaises(database.StorageEncryptionError):
            database.configure(db, bytes.fromhex("17" * 32))
        self.assertEqual(db.execute("SELECT count(*) FROM sqlite_master").fetchone()[0], 0)

    def test_fts_json_foreign_keys_wal_and_memory_temp(self):
        with store.connect() as db:
            self.assertEqual(db.execute("PRAGMA temp_store").fetchone()[0], 2)
            self.assertEqual(db.execute("PRAGMA foreign_keys").fetchone()[0], 1)
            self.assertEqual(db.execute("SELECT json_extract('{\"x\":3}', '$.x')").fetchone()[0], 3)
            self.assertEqual(db.execute("PRAGMA journal_mode=WAL").fetchone()[0], "wal")
            db.execute("CREATE VIRTUAL TABLE cipher_fts USING fts5(body)")
            db.execute("INSERT INTO cipher_fts VALUES(?)", (SENTINEL,))
            db.execute("CREATE TEMP TABLE temporary_secret(body)")
            db.execute("INSERT INTO temporary_secret VALUES(?)", (SENTINEL,))
            db.commit()
            self.assertEqual(db.execute("SELECT body FROM cipher_fts WHERE cipher_fts MATCH 'storage'").fetchone()[0], SENTINEL)
            for path in self.data_dir.iterdir():
                if path.is_file():
                    self.assertNotIn(SENTINEL.encode(), path.read_bytes(), path.name)
            self.assertTrue(Path(str(store.DB_PATH) + "-wal").exists())
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT body FROM cipher_fts WHERE cipher_fts MATCH 'storage'").fetchone()[0], SENTINEL)

    def test_migration_snapshots_are_encrypted(self):
        with store.connect() as db:
            snapshot = migrations._backup(db, self.data_dir / "backups", 1)
        self.assertNotIn(SENTINEL.encode(), snapshot.read_bytes())
        with closing(database.connect(snapshot, readonly=True)) as db:
            database.check(db)
            self.assertEqual(db.execute("SELECT value FROM secret_data").fetchone()[0], SENTINEL)
        with closing(stock_sqlite.connect(snapshot)) as db, self.assertRaises(stock_sqlite.DatabaseError):
            db.execute("SELECT * FROM secret_data").fetchall()

    def test_encrypted_archive_authentication_precedes_extraction(self):
        row = backups.create_backup()
        path = backups._archive(row["id"])
        content = path.read_bytes()
        self.assertTrue(content.startswith(archive_crypto.MAGIC))
        for marker in (SENTINEL.encode(), b"database.sqlite3", b"manifest.json"):
            self.assertNotIn(marker, content)
        with tempfile.TemporaryDirectory(dir=self.data_dir) as temporary:
            stage = Path(temporary)
            with mock.patch.dict(os.environ, {"VIDORA_DATABASE_KEY": "bc" * 32}):
                with self.assertRaisesRegex(ValueError, "authentication failed"):
                    backups.verify_archive(path, stage)
            self.assertEqual(list(stage.iterdir()), [])
            for bad_content in (content[:-1], content[:40], content[:80] + bytes([content[80] ^ 1]) + content[81:], content + b"extra"):
                bad = self.data_dir / "corrupt.vdb"
                bad.write_bytes(bad_content)
                with self.assertRaises(ValueError):
                    backups.verify_archive(bad, stage)
                self.assertEqual(list(stage.iterdir()), [])
                before = store.DB_PATH.read_bytes()
                with self.assertRaises(ValueError):
                    restore.restore_archive(bad, confirm=True, acknowledge_separate_secrets=True)
                self.assertEqual(before, store.DB_PATH.read_bytes())
                self.assertFalse(list(self.data_dir.glob(".restore-stage-*")))
        before = store.DB_PATH.read_bytes()
        with mock.patch.dict(os.environ, {"VIDORA_DATABASE_KEY": "bc" * 32}):
            with self.assertRaises(ValueError):
                restore.restore_archive(path, confirm=True, acknowledge_separate_secrets=True)
        self.assertEqual(before, store.DB_PATH.read_bytes())
        self.assertFalse(list(self.data_dir.glob(".restore-stage-*")))

    def test_archive_writer_never_deletes_existing_output(self):
        path = self.data_dir / "existing.vdb"
        path.write_bytes(b"preserved")
        with self.assertRaises(FileExistsError):
            with archive_crypto.encrypted_writer(path):
                self.fail("existing output must not open")
        self.assertEqual(path.read_bytes(), b"preserved")

    def test_long_unicode_media_names_roundtrip(self):
        media = self.data_dir / "media"
        media.mkdir(exist_ok=True)
        relative = "深層/" + "字幕" * 30 + ".vtt"
        path = media / relative
        path.parent.mkdir()
        path.write_bytes(b"unchanged-subtitle-content")
        row = backups.create_backup()
        archive = backups._archive(row["id"])
        with tempfile.TemporaryDirectory(dir=self.data_dir) as temporary:
            stage = Path(temporary)
            backups.verify_archive(archive, stage)
            self.assertEqual((stage / "media" / relative).read_bytes(), path.read_bytes())
            self.assertNotIn(SENTINEL.encode(), (stage / "database.sqlite3").read_bytes())

    def test_existing_empty_database_refused_without_replacement(self):
        path = self.data_dir / "empty.sqlite3"
        path.touch()
        with self.assertRaisesRegex(database.StorageEncryptionError, "empty database"):
            database.connect(path)
        self.assertEqual(path.read_bytes(), b"")

    def test_legacy_normal_paths_refused(self):
        plain = self.data_dir / "plaintext.sqlite3"
        with stock_sqlite.connect(plain) as db:
            db.execute("CREATE TABLE legacy(value TEXT)")
        original = plain.read_bytes()
        with self.assertRaisesRegex(database.StorageEncryptionError, "explicitly convert"):
            database.connect(plain)
        self.assertEqual(plain.read_bytes(), original)
        archive = self.data_dir / "legacy.zip"
        with zipfile.ZipFile(archive, "w") as output:
            output.writestr("database.sqlite3", original)
        with self.assertRaisesRegex(ValueError, "explicitly convert"):
            restore.restore_archive(archive, confirm=True, acknowledge_separate_secrets=True)


class LegacyConversionTests(StoreTestCase):
    def legacy_database(self):
        # Generate a representative old database only in this test's directory.
        path = self.data_dir / "legacy.sqlite3"
        with closing(database.connect(store.DB_PATH, readonly=True)) as encrypted:
            from sqlite3.dump import _iterdump
            statements = list(_iterdump(encrypted))
        with closing(stock_sqlite.connect(path)) as db:
            for statement in statements:
                db.execute(statement)
            db.execute("CREATE TABLE conversion_test(value TEXT)")
            db.execute("INSERT INTO conversion_test VALUES(?)", (SENTINEL,))
            db.execute("CREATE VIRTUAL TABLE conversion_fts USING fts5(body)")
            db.execute("INSERT INTO conversion_fts VALUES(?)", (SENTINEL,))
            db.execute("PRAGMA user_version=123")
            db.commit()
        return path

    def assert_converted(self, target):
        with closing(database.connect(target, readonly=True)) as db:
            database.check(db)
            self.assertEqual(db.execute("PRAGMA user_version").fetchone()[0], 123)
            self.assertEqual(db.execute("SELECT value FROM conversion_test").fetchone()[0], SENTINEL)
            self.assertEqual(db.execute("SELECT body FROM conversion_fts WHERE conversion_fts MATCH 'storage'").fetchone()[0], SENTINEL)
        self.assertNotIn(SENTINEL.encode(), target.read_bytes())

    def test_explicit_export_preserves_source_and_fts(self):
        source = self.legacy_database()
        before = source.read_bytes()
        target = self.data_dir / "converted.sqlite3"
        with self.assertRaises(ValueError):
            encrypt_storage.convert_database(source, target)
        encrypt_storage.convert_database(source, target, confirm=True)
        self.assertEqual(before, source.read_bytes())
        self.assert_converted(target)
        with self.assertRaises(ValueError):
            encrypt_storage.convert_database(source, target, confirm=True)
        self.assertFalse(list(self.data_dir.glob(".encrypt-stage-*")))

    def test_export_unavailable_cipher_creates_no_output(self):
        source = self.legacy_database()
        target = self.data_dir / "unavailable.sqlite3"
        before = source.read_bytes()
        with mock.patch.object(database, "configure", side_effect=database.StorageEncryptionError("unavailable")):
            with self.assertRaises(database.StorageEncryptionError):
                encrypt_storage.convert_database(source, target, confirm=True)
        self.assertFalse(target.exists())
        self.assertEqual(source.read_bytes(), before)
        self.assertFalse(list(self.data_dir.glob(".encrypt-stage-*")))

    def test_corrupt_legacy_archive_publishes_nothing(self):
        source = self.data_dir / "broken.zip"
        source.write_bytes(b"not a ZIP archive")
        target = self.data_dir / "broken.vdb"
        with self.assertRaises(zipfile.BadZipFile):
            encrypt_storage.convert_archive(source, target, confirm=True)
        self.assertEqual(source.read_bytes(), b"not a ZIP archive")
        self.assertFalse(target.exists())
        self.assertFalse(list(self.data_dir.glob(".encrypt-stage-*")))

    def test_export_includes_committed_wal(self):
        source = self.legacy_database()
        with closing(stock_sqlite.connect(source)) as db:
            db.execute("PRAGMA journal_mode=WAL")
            db.execute("INSERT INTO conversion_test VALUES('committed-wal')")
            db.commit()
            target = self.data_dir / "wal-converted.sqlite3"
            encrypt_storage.convert_database(source, target, confirm=True)
        with closing(database.connect(target, readonly=True)) as db:
            self.assertEqual(db.execute("SELECT count(*) FROM conversion_test").fetchone()[0], 2)

    def test_legacy_zip_conversion_and_restore_without_plaintext_staging(self):
        source = self.legacy_database()
        payload = source.read_bytes()
        old = self.data_dir / "legacy.zip"
        files = {"database.sqlite3": payload, "media/test.bin": b"unchanged-media"}
        manifest = {"format": 1, "schema_version": migrations.LATEST_VERSION, "storage_mode": "local",
                    "files": {name: {"size": len(body), "sha256": hashlib.sha256(body).hexdigest()} for name, body in files.items()}}
        with zipfile.ZipFile(old, "w") as archive:
            for name, body in files.items():
                archive.writestr(name, body)
            archive.writestr("manifest.json", json.dumps(manifest))
        before = old.read_bytes()
        target = self.data_dir / "converted.vdb"
        original_pack = backups._pack_archive

        def inspect_staging(output, *args):
            staged = list(output.parent.iterdir())
            self.assertEqual([p.name for p in staged], ["database.sqlite3"])
            self.assertNotIn(SENTINEL.encode(), staged[0].read_bytes())
            self.assertNotEqual(staged[0].read_bytes()[:16], b"SQLite format 3\x00")
            original_pack(output, *args)
            self.assertTrue(output.read_bytes().startswith(archive_crypto.MAGIC))

        with mock.patch.object(backups, "_pack_archive", side_effect=inspect_staging):
            result = encrypt_storage.convert_archive(old, target, confirm=True)
        self.assertIn("remain PLAINTEXT", result["warning"])
        self.assertEqual(before, old.read_bytes())
        self.assertFalse(list(self.data_dir.glob(".encrypt-stage-*")))
        result = restore.restore_archive(target, confirm=True, acknowledge_separate_secrets=True)
        self.assertTrue(result["restored"])
        self.assert_converted(store.DB_PATH)
        self.assertEqual((self.data_dir / "media/test.bin").read_bytes(), b"unchanged-media")

    def test_failed_import_preserves_source_no_output(self):
        source = self.legacy_database()
        target = self.data_dir / "failed.sqlite3"
        before = source.read_bytes()
        with mock.patch.object(encrypt_storage, "_publish", side_effect=OSError("disk full")):
            with self.assertRaises(OSError):
                encrypt_storage.convert_database(source, target, confirm=True)
        self.assertEqual(source.read_bytes(), before)
        self.assertFalse(target.exists())
        self.assertFalse(list(self.data_dir.glob(".encrypt-stage-*")))
