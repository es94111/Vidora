"""Guards for the Go authentication layer (PR-07).

The golden fixture has two jobs:

1. ``internal/auth/testdata/auth.json`` is generated from Python. If a session
   rule, capability matrix, throttle default or redaction pattern changes and
   the fixture is not regenerated, ``--check`` fails instead of letting the Go
   server silently answer differently.
2. The Go parity tests must actually run. They skip without a Go toolchain, so
   this module reports a skip (never a pass) when Go is missing, matching
   ``tests/test_go_store.py``.
"""

import json
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
FIXTURE = ROOT / "internal" / "auth" / "testdata" / "auth.json"
EXPORTER = ROOT / "scripts" / "export_auth.py"
BUILD_TAGS = "sqlite_fts5 sqlite_json1"


def go_binary():
    found = shutil.which("go")
    if found:
        return found
    for candidate in ("/opt/homebrew/bin/go", "/usr/local/go/bin/go"):
        if Path(candidate).exists():
            return candidate
    return None


class AuthFixtureTest(unittest.TestCase):
    """The generated fixture is present, current and covers every rule."""

    def test_fixture_matches_python(self):
        if not EXPORTER.exists():
            self.fail("scripts/export_auth.py 不存在；Go 的認證 fixture 無從產生")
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
            "internal/auth/testdata/auth.json 與 Python 實作不一致，"
            "請執行 .venv/bin/python scripts/export_auth.py\n"
            + result.stdout
            + result.stderr,
        )

    def test_fixture_covers_every_section(self):
        fixture = json.loads(FIXTURE.read_text(encoding="utf-8"))
        self.assertEqual(
            sorted(fixture),
            ["activity", "capabilities", "devices", "login_limits", "rate_limits", "redact", "session"],
        )
        self.assertGreaterEqual(len(fixture["session"]["cases"]), 16)
        self.assertGreaterEqual(len(fixture["capabilities"]["endpoints"]), 61)
        self.assertGreaterEqual(len(fixture["devices"]["agents"]), 8)
        self.assertGreaterEqual(len(fixture["login_limits"]["cases"]), 5)
        self.assertGreaterEqual(len(fixture["rate_limits"]["cases"]), 3)

    def test_fixture_never_contains_a_live_secret(self):
        """The fixture records behaviour, not deployment material."""
        fixture = json.loads(FIXTURE.read_text(encoding="utf-8"))
        session = fixture["session"]
        self.assertEqual(session["secret"], "0123456789abcdef0123456789abcdef")
        token = session["token"]
        # A real session cookie would be signed with a deployment secret; the
        # fixture must stay reproducible from the documented test values only.
        self.assertTrue(token)
        self.assertNotEqual(token, "")

    def test_revoked_sessions_are_not_valid(self):
        """A regression here would let revoked cookies keep working."""
        fixture = json.loads(FIXTURE.read_text(encoding="utf-8"))
        expectations = {
            case["name"]: case["expect"]["valid"] for case in fixture["session"]["cases"]
        }
        self.assertFalse(expectations["revoked_session"])
        self.assertFalse(expectations["account_revoked_same_second"])
        self.assertFalse(expectations["account_revoked_later"])
        self.assertTrue(expectations["account_revoked_earlier"])
        self.assertTrue(expectations["valid"])


class GoAuthTest(unittest.TestCase):
    """Run the Go auth-related packages through the repo toolchain."""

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

    def test_go_auth_package(self):
        self.run_go_test("./internal/auth/")

    def test_go_access_package(self):
        self.run_go_test("./internal/access/")

    def test_go_account_package(self):
        self.run_go_test("./internal/account/")

    def test_go_transport_package(self):
        self.run_go_test("./internal/transport/")

    def test_go_web_package(self):
        self.run_go_test("./internal/web/")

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
