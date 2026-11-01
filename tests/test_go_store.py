"""Guards for the Go data layer (PR-06).

Two things must never drift silently:

1. ``internal/store/migrations.json`` is generated from ``vidora/migrations.py``.
   If a migration changes and the manifest is not regenerated, the Go server
   would create a different schema than Python. ``--check`` turns that into a
   test failure instead of a production surprise.
2. The Go store's own tests must actually run. They skip without a Go
   toolchain, so this module reports a skip (never a pass) when Go is missing,
   matching ``tests/test_go_server.py``.
"""

import json
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MANIFEST = ROOT / "internal" / "store" / "migrations.json"
EXPORTER = ROOT / "scripts" / "export_migrations.py"
BUILD_TAGS = "sqlite_fts5 sqlite_json1"


def go_binary():
    found = shutil.which("go")
    if found:
        return found
    for candidate in ("/opt/homebrew/bin/go", "/usr/local/go/bin/go"):
        if Path(candidate).exists():
            return candidate
    return None


class MigrationManifestTest(unittest.TestCase):
    """The generated manifest is present, current and internally consistent."""

    def test_manifest_matches_python_migrations(self):
        if not EXPORTER.exists():
            self.fail("scripts/export_migrations.py 不存在；Go 的 migration 清單無從產生")
        result = subprocess.run(
            [sys.executable, str(EXPORTER), "--check"],
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=300,
        )
        self.assertEqual(
            result.returncode,
            0,
            "internal/store/migrations.json 與 vidora/migrations.py 不一致，"
            "請執行 .venv/bin/python scripts/export_migrations.py\n"
            + result.stdout
            + result.stderr,
        )

    def test_manifest_covers_every_migration(self):
        from vidora import migrations

        manifest = json.loads(MANIFEST.read_text(encoding="utf-8"))
        self.assertEqual(manifest["latest_version"], migrations.LATEST_VERSION)
        self.assertEqual(
            [(step["version"], step["name"]) for step in manifest["steps"]],
            [(version, name) for version, name, _ in migrations.MIGRATIONS],
        )
        for step in manifest["steps"]:
            self.assertTrue(step["statements"], f"v{step['version']} 沒有記錄任何 statement")

    def test_manifest_keeps_nondeterminism_as_placeholders(self):
        manifest = json.loads(MANIFEST.read_text(encoding="utf-8"))
        self.assertEqual(manifest["placeholders"], {"now": "{{now}}", "uuid": "{{uuid}}"})
        blob = MANIFEST.read_text(encoding="utf-8")
        # A frozen timestamp would make every fresh install claim the same
        # creation time; a frozen UUID would collide with another install.
        self.assertNotRegex(blob, r"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}")


class GoStoreTest(unittest.TestCase):
    """Run the Go store package's own tests through the repo toolchain."""

    @classmethod
    def setUpClass(cls):
        cls.go = go_binary()
        if not cls.go:
            raise unittest.SkipTest("go toolchain is not installed")

    def test_go_store_package(self):
        result = subprocess.run(
            [self.go, "test", "-tags", BUILD_TAGS, "./internal/store/"],
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=1800,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_go_packages_build(self):
        result = subprocess.run(
            [self.go, "vet", "-tags", BUILD_TAGS, "./..."],
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=1800,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)


if __name__ == "__main__":
    unittest.main()
