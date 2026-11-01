"""Cross-language guards for the encrypted archive (PR-11a).

The archive format is the one thing that must survive a rolling migration: a
backup written by the Python server has to be restorable by the Go server and
the other way round, or an operator who upgraded mid-week loses the ability to
recover. A green ``go test`` alone cannot prove that, because the Go suite reads
its own fixtures, so this module:

1. checks ``internal/archive/testdata/archive.json`` is still reproducible from
   ``vidora/archive_crypto.py`` (``export_archive.py --check``);
2. pins the limits and operator messages both implementations must share;
3. runs the Go archive suite;
4. writes an archive with ``vidora.backups`` and verifies it with the Go
   verifier, then writes one with Go and verifies it with
   ``vidora.backups.verify_archive``.
"""

import hashlib
import json
import os
import shutil
import subprocess
import sys
import unittest
from contextlib import closing
from pathlib import Path

from vidora import backups, database, restore, store
from tests.helpers import StoreTestCase

ROOT = Path(__file__).resolve().parent.parent
FIXTURE = ROOT / "internal" / "archive" / "testdata" / "archive.json"
EXPORTER = ROOT / "scripts" / "export_archive.py"
BUILD_TAGS = "sqlite_fts5 sqlite_json1"
SECTIONS = ["crypto", "limits", "messages", "safe_names"]
MEDIA_BYTES = 1 << 20 | 4096  # one byte past CHUNK, so framing matters


def go_binary():
    found = shutil.which("go")
    if found:
        return found
    for candidate in ("/opt/homebrew/bin/go", "/usr/local/go/bin/go"):
        if Path(candidate).exists():
            return candidate
    return None


def load():
    return json.loads(FIXTURE.read_text(encoding="utf-8"))


def go_test(test_name, env=None):
    """Runs one Go test with the archive build tags and returns the process."""
    go = go_binary()
    if go is None:
        raise unittest.SkipTest("Go toolchain is not installed")
    environment = dict(os.environ)
    environment["PATH"] = "/opt/homebrew/bin:/usr/local/bin:" + environment.get("PATH", "/usr/bin:/bin")
    if env:
        environment.update(env)
    return subprocess.run(
        [go, "test", "-tags", BUILD_TAGS, "-count=1", "-run", test_name,
         "-v", "./internal/archive/"],
        cwd=ROOT,
        capture_output=True,
        text=True,
        timeout=900,
        env=environment,
    )


class ArchiveFixtureTest(unittest.TestCase):
    """The generated fixture is current and covers the whole contract."""

    def test_fixtures_match_python(self):
        if not EXPORTER.exists():
            self.fail("scripts/export_archive.py 不存在；Go 的 PR-11a fixture 無從產生")
        result = subprocess.run(
            [sys.executable, str(EXPORTER), "--check"],
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=600,
        )
        self.assertEqual(
            result.returncode,
            0,
            "internal/archive/testdata/archive.json 與 Python 實作不一致，"
            "請執行 .venv/bin/python scripts/export_archive.py\n" + result.stdout + result.stderr,
        )

    def test_fixtures_cover_every_section(self):
        self.assertEqual(sorted(load()), SECTIONS)

    def test_limits_match_the_python_server(self):
        limits = load()["limits"]
        self.assertEqual(limits["hard_bytes"], backups.HARD_BYTES)
        self.assertEqual(limits["max_files"], backups.MAX_FILES)
        self.assertEqual(limits["chunk"], backups.CHUNK)
        self.assertEqual(limits["defaults"], backups.DEFAULTS)
        self.assertEqual(limits["barrier_timeout"], backups.BARRIER_TIMEOUT)
        self.assertEqual(limits["restore_barrier_timeout"], restore.BARRIER_TIMEOUT)
        self.assertEqual(limits["restore_journal"], restore.JOURNAL)

    def test_operator_messages_match_the_python_server(self):
        messages = load()["messages"]
        self.assertEqual(messages["busy"], backups.BUSY)
        for value, expected in messages["human"].items():
            self.assertEqual(backups._human(int(value)), expected)
        for value, expected in messages["limit"].items():
            self.assertEqual(backups._limit_message(int(value)), expected)

    def test_safe_names_match_the_go_rules(self):
        rows = load()["safe_names"]
        self.assertIn("media/abc.mp4", rows)
        for name, outcome in rows.items():
            if "value" in outcome:
                self.assertEqual(str(backups._safe_name(name)), outcome["value"], name)
                continue
            self.assertEqual(outcome["error"], "Unsafe archive member", name)
            with self.assertRaises(ValueError, msg=name):
                backups._safe_name(name)

    def test_unsafe_names_are_the_windows_reserved_set(self):
        rows = load()["safe_names"]
        for name in ("CON", "media/con.txt", "media/aux", "media/com1.mp4", "media/lpt9",
                     "media/COM1.tar.gz", "media/x.", "media/x ", "media\\x", "media:x",
                     "media//x", "media/./x", "media/..", "media/", ""):
            self.assertIn("error", rows[name], name)
        for name in ("media/com0", "media/console", "media/sub/dir/file.mp4",
                     "media/中文 檔名.mp4", "database.sqlite3", "manifest.json"):
            self.assertIn("value", rows[name], name)


class GoArchiveSuiteTest(unittest.TestCase):
    """The Go archive package passes its own suite."""

    def test_go_packages_build_and_test(self):
        go = go_binary()
        if go is None:
            self.skipTest("Go toolchain is not installed")
        result = subprocess.run(
            [go, "test", "-tags", BUILD_TAGS, "-count=1", "./internal/archive/"],
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=900,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)


class PythonArchiveInteropTest(StoreTestCase):
    """Archives cross the language boundary in both directions."""

    def setUp(self):
        super().setUp()
        self.media = self.data_dir / "media" / "clips"
        self.media.mkdir(parents=True)
        (self.media / "demo.mp4").write_bytes(b"m" * MEDIA_BYTES)
        with store.connect() as db:
            db.execute(
                "INSERT INTO videos (id, title, filename, media_size_bytes, media_key, media_type,"
                " duration_ms, settings_json, created_at)"
                " VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
                ("video-1", "示範影片", "demo.mp4", MEDIA_BYTES, "clips/demo.mp4", "video/mp4",
                 1000, "{}", "2026-01-02T03:04:05Z"),
            )

    def test_go_reads_a_python_archive(self):
        archive = backups._archive(backups.create_backup()["id"])
        self.assertTrue(archive.exists())
        result = go_test(
            "TestReadsAPythonArchive",
            {"VIDORA_ARCHIVE_IN": str(archive), "VIDORA_ARCHIVE_KEY": "17" * 32},
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("PASS", result.stdout)

    def test_python_reads_a_go_archive(self):
        out = self.data_dir / "interop"
        out.mkdir()
        result = go_test(
            "TestWriteArchiveForPython",
            {"VIDORA_ARCHIVE_OUT_DIR": str(out), "VIDORA_ARCHIVE_KEY": "17" * 32},
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        archive = out / "go-backup.vdb"
        self.assertTrue(archive.exists(), result.stdout)
        self.assertEqual(
            hashlib.sha256(archive.read_bytes()).hexdigest(),
            (out / "go-backup.sha256").read_text(encoding="utf-8"),
        )
        stage = self.data_dir / "stage"
        stage.mkdir()
        manifest = backups.verify_archive(archive, stage)
        self.assertEqual(manifest["format"], 2)
        self.assertEqual(manifest["database_encryption"], "sqlcipher4")
        self.assertEqual(manifest["storage_mode"], "local")
        self.assertEqual((stage / "media" / "clips" / "demo.mp4").stat().st_size, MEDIA_BYTES)
        with closing(database.connect(stage / "database.sqlite3", readonly=True)) as db:
            database.check(db)
            rows = db.execute("SELECT media_key FROM videos").fetchall()
        self.assertEqual([row[0] for row in rows], ["clips/demo.mp4"])

    def test_go_refuses_a_tampered_archive(self):
        out = self.data_dir / "tampered"
        out.mkdir()
        result = go_test(
            "TestWriteArchiveForPython",
            {"VIDORA_ARCHIVE_OUT_DIR": str(out), "VIDORA_ARCHIVE_KEY": "17" * 32},
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        content = bytearray((out / "go-backup.vdb").read_bytes())
        content[60] ^= 1
        bad = self.data_dir / "tampered.vdb"
        bad.write_bytes(bytes(content))
        stage = self.data_dir / "tampered-stage"
        stage.mkdir()
        with self.assertRaisesRegex(ValueError, "authentication failed"):
            backups.verify_archive(bad, stage)
        self.assertEqual(list(stage.iterdir()), [])


if __name__ == "__main__":
    unittest.main()
