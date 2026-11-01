"""Cross-language SQLCipher compatibility tests for the Go side (PR-01).

These tests build cmd/vidora-ciphercheck and drive it from Python so both
implementations touch the same isolated databases in sequence, never at the
same time. They skip when the Go toolchain is absent; PR-12 turns this into a
mandatory CI job.
"""

import json
import os
import shutil
import sqlite3
import subprocess
import tempfile
import unittest
from contextlib import closing
from pathlib import Path
from unittest import mock

from vidora import database, migrations

ROOT = Path(__file__).resolve().parent.parent
KEY = "a1" * 32
OTHER_KEY = "b2" * 32
BUILD_TAGS = "sqlite_fts5 sqlite_json1"


class GoBinary:
    """Builds the Go probe once for the whole module."""

    binary = None
    reason = None
    directory = None


def setUpModule():
    GoBinary.directory = tempfile.TemporaryDirectory(prefix="vidora-go-build-")
    go = shutil.which("go") or next(
        (candidate for candidate in ("/opt/homebrew/bin/go", "/usr/local/go/bin/go") if Path(candidate).exists()),
        None,
    )
    if not go:
        GoBinary.reason = "go toolchain is not installed"
        raise unittest.SkipTest(GoBinary.reason)
    target = Path(GoBinary.directory.name) / "vidora-ciphercheck"
    result = subprocess.run(
        [go, "build", "-tags", BUILD_TAGS, "-o", str(target), "./cmd/vidora-ciphercheck"],
        cwd=ROOT,
        capture_output=True,
        text=True,
        timeout=900,
    )
    if result.returncode != 0:
        GoBinary.reason = "go build failed: " + result.stderr.strip().splitlines()[-1]
        raise unittest.SkipTest(GoBinary.reason)
    GoBinary.binary = target


def tearDownModule():
    if GoBinary.directory is not None:
        GoBinary.directory.cleanup()


class GoCipherTestCase(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory(prefix="vidora-go-cipher-")
        self.addCleanup(self.directory.cleanup)

    def path(self, name="app.sqlite3"):
        return str(Path(self.directory.name) / name)

    def run_go(self, *arguments, key=KEY):
        env = {name: value for name, value in os.environ.items() if name != "VIDORA_DATABASE_KEY"}
        if key is not None:
            env["VIDORA_DATABASE_KEY"] = key
        return subprocess.run(
            [str(GoBinary.binary), *arguments],
            capture_output=True,
            text=True,
            timeout=120,
            env=env,
        )

    def connect(self, path, key=KEY, readonly=False):
        with mock.patch.dict(os.environ, {"VIDORA_DATABASE_KEY": key}):
            return database.connect(path, readonly=readonly)


class GoSmokeTests(GoCipherTestCase):
    def test_selfcheck_reports_the_same_acceptance_set(self):
        result = self.run_go("selfcheck")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertRegex(
            result.stdout,
            r"^SQLCipher \d+\.\d+\.\d+ community: encrypted roundtrip, FTS5, JSON, WAL, stock/wrong-key refusal OK$",
        )

    def test_successful_run_never_echoes_the_key(self):
        path = self.path()
        result = self.run_go("create", path)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn(KEY, result.stdout + result.stderr)
        self.assertNotIn(OTHER_KEY, result.stdout + result.stderr)

    def test_missing_key_fails_closed_without_touching_the_filesystem(self):
        path = self.path("no-key.sqlite3")
        result = self.run_go("create", path, key=None)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("VIDORA_DATABASE_KEY", result.stderr)
        self.assertFalse(Path(path).exists())


class CrossLanguageTests(GoCipherTestCase):
    def test_go_reads_database_written_by_python(self):
        path = self.path()
        with closing(self.connect(path)) as handle:
            handle.execute("CREATE TABLE t (id INTEGER PRIMARY KEY, body TEXT)")
            handle.execute("CREATE VIRTUAL TABLE search USING fts5(body)")
            handle.execute("INSERT INTO t (id, body) VALUES (1, 'hello-世界')")
            handle.execute("INSERT INTO search (body) VALUES ('hello-世界')")
            handle.commit()
        result = self.run_go("read", path)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("body=hello-世界", result.stdout)
        self.assertIn("matched=1", result.stdout)

    def test_python_reads_database_written_by_go(self):
        path = self.path()
        self.assertEqual(self.run_go("create", path).returncode, 0)
        self.assertEqual(self.run_go("write", path).returncode, 0)
        with closing(self.connect(path, readonly=True)) as handle:
            rows = handle.execute("SELECT id, body FROM t ORDER BY id").fetchall()
        self.assertEqual([tuple(row) for row in rows], [(1, "vidora-cipher-smoke"), (2, "written-by-go")])

    def test_wrong_key_is_rejected_without_leaking_it(self):
        path = self.path()
        self.assertEqual(self.run_go("create", path).returncode, 0)
        result = self.run_go("read", path, key=OTHER_KEY)
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn(OTHER_KEY, result.stdout + result.stderr)
        self.assertNotIn(KEY, result.stdout + result.stderr)

    def test_plaintext_database_is_rejected(self):
        path = self.path("plain.sqlite3")
        with closing(sqlite3.connect(path)) as handle:
            handle.execute("CREATE TABLE t (id INTEGER PRIMARY KEY, body TEXT)")
            handle.execute("INSERT INTO t VALUES (1, 'plain')")
            handle.commit()
        result = self.run_go("read", path)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("plaintext database refused", result.stderr)

    def test_go_rebuilds_the_current_schema_from_python_ddl(self):
        source = self.path("source.sqlite3")
        with closing(self.connect(source)) as handle:
            migrations.upgrade(handle, str(Path(self.directory.name) / "backups"), "owner@example.com")
            statements = [
                row[0]
                for row in handle.execute(
                    "SELECT sql FROM sqlite_master WHERE sql IS NOT NULL AND name NOT LIKE 'sqlite_%' ORDER BY rowid"
                )
            ]
        self.assertGreater(len(statements), 100)
        script = Path(self.directory.name) / "ddl.json"
        script.write_text(json.dumps(statements, ensure_ascii=False), encoding="utf-8")
        target = self.path("replayed.sqlite3")
        result = self.run_go("replay", target, str(script))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn(f"replayed={len(statements)}", result.stdout)
        with closing(self.connect(target, readonly=True)) as handle:
            self.assertEqual(handle.execute("SELECT count(*) FROM sqlite_master WHERE type = 'table'").fetchone()[0], 68)
            self.assertEqual(migrations.current_version(handle), 0)

    def test_empty_database_file_is_rejected(self):
        path = self.path("empty.sqlite3")
        Path(path).write_bytes(b"")
        result = self.run_go("read", path)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("empty database refused", result.stderr)

    def test_transaction_rollback_keeps_python_state_intact(self):
        path = self.path()
        with closing(self.connect(path)) as handle:
            handle.execute("CREATE TABLE t (id INTEGER PRIMARY KEY, body TEXT)")
            handle.execute("INSERT INTO t VALUES (1, 'kept')")
            handle.commit()
        self.assertEqual(self.run_go("write", path).returncode, 0)
        with closing(self.connect(path)) as handle:
            handle.execute("BEGIN")
            handle.execute("DELETE FROM t")
            handle.rollback()
        with closing(self.connect(path, readonly=True)) as handle:
            self.assertEqual(handle.execute("SELECT count(*) FROM t").fetchone()[0], 2)


class PragmaPreservationTests(GoCipherTestCase):
    def test_go_open_preserves_journal_mode_and_foreign_keys(self):
        path = self.path()
        with closing(self.connect(path)) as handle:
            handle.execute("CREATE TABLE t (id INTEGER PRIMARY KEY, body TEXT)")
            handle.commit()
            before = handle.execute("PRAGMA journal_mode").fetchone()[0]
        result = self.run_go("verify", path)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn(f"journal_mode={before}", result.stdout)
        self.assertIn("foreign_keys=1", result.stdout)
        with closing(self.connect(path, readonly=True)) as handle:
            self.assertEqual(handle.execute("PRAGMA journal_mode").fetchone()[0], before)

    def test_go_accepts_all_integrity_checks_on_existing_database(self):
        path = self.path()
        with closing(self.connect(path)) as handle:
            handle.execute("CREATE TABLE t (id INTEGER PRIMARY KEY, body TEXT)")
            handle.commit()
            database.check(handle)
        result = self.run_go("verify", path)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertRegex(result.stdout, r"cipher_version=4\.\d+\.\d+")
