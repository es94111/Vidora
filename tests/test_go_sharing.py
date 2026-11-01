"""Guards for the Go sharing layer (PR-08).

``internal/share/testdata/share.json`` is generated from Python, so this module
protects two things that a green Go suite alone cannot:

1. The fixture is still reproducible. A change to token derivation, password
   hashing, settings validation or the status ordering that is not regenerated
   fails ``--check`` instead of letting the Go server answer differently.
2. The scenario tests actually ran. They skip without a Go toolchain, so this
   module reports a skip (never a pass) when Go is missing, matching
   ``tests/test_go_store.py`` and ``tests/test_go_auth.py``.
"""

import base64
import json
import shutil
import subprocess
import sys
import unittest
import uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
FIXTURE = ROOT / "internal" / "share" / "testdata" / "share.json"
EXPORTER = ROOT / "scripts" / "export_share.py"
BUILD_TAGS = "sqlite_fts5 sqlite_json1"
SECTIONS = ["constants", "emails", "masks", "password", "settings", "status", "tokens"]


def go_binary():
    found = shutil.which("go")
    if found:
        return found
    for candidate in ("/opt/homebrew/bin/go", "/usr/local/go/bin/go"):
        if Path(candidate).exists():
            return candidate
    return None


def load_fixture():
    return json.loads(FIXTURE.read_text(encoding="utf-8"))


class ShareFixtureTest(unittest.TestCase):
    """The generated fixture is present, current and covers every rule."""

    def test_fixture_matches_python(self):
        if not EXPORTER.exists():
            self.fail("scripts/export_share.py 不存在；Go 的分享 fixture 無從產生")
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
            "internal/share/testdata/share.json 與 Python 實作不一致，"
            "請執行 .venv/bin/python scripts/export_share.py\n"
            + result.stdout
            + result.stderr,
        )

    def test_fixture_covers_every_section(self):
        fixture = load_fixture()
        self.assertEqual(sorted(fixture), SECTIONS)
        self.assertGreaterEqual(len(fixture["settings"]), 35)
        self.assertGreaterEqual(len(fixture["status"]), 15)
        self.assertGreaterEqual(len(fixture["password"]["attempts"]), 8)
        self.assertGreaterEqual(len(fixture["masks"]), 4)
        self.assertTrue(fixture["tokens"])

    def test_frozen_constants_match_the_contract(self):
        constants = load_fixture()["constants"]
        # A silent change here would either shorten every grant or lengthen the
        # window in which a leaked cookie is still accepted.
        self.assertEqual(constants["view_ttl"], 28800)
        self.assertEqual(constants["history_days"], 30)
        self.assertEqual(constants["password_iterations"], 600000)
        self.assertEqual(constants["default_watermark"], "僅供授權觀看")
        self.assertEqual(len(constants["settings_fields"]), 9)
        self.assertIn("label", constants["settings_fields"])
        self.assertIn("allow_chapters", constants["settings_fields"])

    def test_tokens_keep_the_python_shape(self):
        """The alias form is derived from the share UUID, not stored."""
        for case in load_fixture()["tokens"]:
            token = case["token"]
            padding = "=" * (-len(token) % 4)
            raw = base64.urlsafe_b64decode(token + padding)
            self.assertEqual(len(raw), 32, token)
            self.assertEqual(str(uuid.UUID(bytes=raw[:16])), case["share_id"])

    def test_password_hashes_are_pbkdf2_and_never_plaintext(self):
        password = load_fixture()["password"]
        prefix = "pbkdf2_sha256$600000$00112233445566778899aabbccddeeff$"
        self.assertTrue(password["encoded"].startswith(prefix))
        self.assertNotIn("correct horse battery", password["encoded"])
        attempts = password["attempts"]
        # The same password appears in several rows, so the table is indexed by
        # position rather than by password: a malformed hash must not accept
        # the right password just because another row does.
        self.assertTrue(attempts[0]["matches"])
        self.assertEqual(attempts[0]["password"], "correct horse battery")
        self.assertFalse(attempts[1]["matches"])
        self.assertFalse(attempts[2]["matches"])
        # An empty hash means "no password", so an empty attempt matches an open
        # link while a protected link never accepts an empty attempt.
        self.assertTrue(attempts[3]["matches"])
        self.assertEqual(attempts[3]["encoded"], "")
        broken = [attempt for attempt in attempts if attempt["password"] == "correct horse battery"]
        self.assertGreaterEqual(len(broken), 5)
        self.assertFalse(any(attempt["matches"] for attempt in broken[1:]))

    def test_masks_never_reveal_a_full_address(self):
        for case in load_fixture()["masks"]:
            if not case["value"]:
                continue
            self.assertNotEqual(case["masked"], case["value"])
            self.assertIn("***@", case["masked"])

    def test_capacity_is_spent_before_status_is_reported(self):
        cases = {case["name"]: case for case in load_fixture()["status"]}
        self.assertEqual(cases["exhausted"]["status"], "exhausted")
        # The same row must still read as active where capacity is not being
        # checked, otherwise opening a link that is already at its cap would
        # break the page that explains why.
        self.assertEqual(cases["exhausted_without_capacity"]["status"], "active")
        self.assertEqual(cases["under_the_cap"]["status"], "active")
        self.assertEqual(cases["revoked"]["status"], "revoked")
        self.assertEqual(cases["expired_exactly_now"]["status"], "expired")
        self.assertEqual(cases["folder_archived"]["status"], "unavailable")

    def test_source_changes_invalidate_the_link(self):
        cases = {case["name"]: case["status"] for case in load_fixture()["status"]}
        self.assertEqual(cases["source_changed"], "source_changed")
        self.assertEqual(cases["source_missing"], "source_changed")
        self.assertEqual(cases["no_media_key"], "unavailable")

    def test_settings_reject_a_non_object_payload(self):
        """A JSON null body is not "use the defaults"; it is a client bug."""
        cases = {case["name"]: case for case in load_fixture()["settings"]}
        rejected = cases["empty_payload_is_not_an_object"]
        self.assertEqual(rejected["status"], 400)
        self.assertEqual(rejected["message"], "分享設定必須是物件。")


class GoSharingTest(unittest.TestCase):
    """Run the Go sharing packages through the repo toolchain."""

    @classmethod
    def setUpClass(cls):
        cls.go = go_binary()
        if not cls.go:
            raise unittest.SkipTest("go toolchain is not installed")

    def run_go_test(self, packages):
        result = subprocess.run(
            [self.go, "test", "-tags", BUILD_TAGS, "-count=1", packages],
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=1800,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_go_share_package(self):
        self.run_go_test("./internal/share/")

    def test_go_store_package(self):
        self.run_go_test("./internal/store/")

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
