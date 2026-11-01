"""Cross-language guards for the admin console port (PR-11c).

The Go ``internal/admin`` package replaces ``vidora/admin.py``. Both sides are
handed one identical fixture (helpers) or one identical database snapshot
(listing endpoints) and the answers are compared field by field, so a passing
Go-only suite cannot hide behavioural drift.
"""

import json
import os
import shutil
import subprocess
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path
from unittest import mock

from vidora import admin, store
from tests.helpers import StoreTestCase

ROOT = Path(__file__).resolve().parent.parent
INPUT = ROOT / "internal" / "admin" / "testdata" / "cross_input.json"
BUILD_TAGS = "sqlite_fts5 sqlite_json1"
STAFF = "staff@example.test"
ENVIRONMENT = {"VIDORA_ADMIN_EMAILS": STAFF, "VIDORA_AUTH_ALLOWED_EMAILS": ""}


def go_binary():
    found = shutil.which("go")
    if found:
        return found
    for candidate in ("/opt/homebrew/bin/go", "/usr/local/go/bin/go"):
        if Path(candidate).exists():
            return candidate
    return None


def go_test(packages, test_name=None, env=None, timeout=900):
    go = go_binary()
    if go is None:
        raise unittest.SkipTest("Go toolchain is not installed")
    environment = dict(os.environ)
    environment["PATH"] = "/opt/homebrew/bin:/usr/local/bin:" + environment.get("PATH", "/usr/bin:/bin")
    if env:
        environment.update(env)
    command = [go, "test", "-tags", BUILD_TAGS, "-count=1"]
    if test_name:
        command.extend(["-run", test_name])
    command.extend(["-v", *packages])
    return subprocess.run(
        command, cwd=ROOT, capture_output=True, text=True, timeout=timeout, env=environment,
    )


def python_helpers(fixture):
    """Evaluates the shared helper fixture with the Python implementation."""
    base_urls = []
    for value in fixture["base_urls"]:
        entry = {"value": value, "result": "", "status": 0, "message": ""}
        try:
            entry["result"] = admin._base_url(value)
        except admin.AdminError as error:
            entry["status"] = error.status
            entry["message"] = error.args[0]
        base_urls.append(entry)
    safe_endpoints = {value: admin._safe_endpoint(value) for value in fixture["safe_endpoints"]}
    models = [
        {"id": case["id"], "methods": case.get("methods", []), "role": admin._model_role(case["id"], case.get("methods", []))}
        for case in fixture["models"]
    ]
    payloads = []
    for case in fixture["payloads"]:
        entry = {"wire": case["wire"], "models": [], "status": 0, "error": "", "ids": []}
        try:
            parsed = admin._parse_models(case["body"], case["wire"])
        except admin.AdminError as error:
            entry["status"] = error.status
            entry["error"] = error.args[0]
        else:
            entry["models"] = parsed
            entry["ids"] = [model["id"] for model in parsed]
        payloads.append(entry)
    return {"base_urls": base_urls, "safe_endpoints": safe_endpoints, "models": models, "payloads": payloads}


class AdminHelpersCrossTest(unittest.TestCase):
    """_base_url, _safe_endpoint, _model_role and _parse_models agree."""

    def test_fixture_exists(self):
        self.assertTrue(INPUT.exists(), "internal/admin/testdata/cross_input.json 缺少")

    def test_helpers_match(self):
        if not INPUT.exists():
            self.skipTest("fixture is missing")
        fixture = json.loads(INPUT.read_text(encoding="utf-8"))
        output = ROOT / "internal" / "admin" / "testdata" / ".cross-helpers.json"
        result = go_test(
            ["./internal/admin/"], test_name="TestCrossLanguageHelpers",
            env={"VIDORA_ADMIN_CROSS_INPUT": str(INPUT), "VIDORA_ADMIN_CROSS_OUT": str(output)},
        )
        try:
            self.assertNotIn("--- FAIL", result.stdout + result.stderr)
            self.assertEqual(result.returncode, 0, result.stdout[-4000:] + result.stderr[-4000:])
            got = json.loads(output.read_text(encoding="utf-8"))
        finally:
            output.unlink(missing_ok=True)
        self.assertEqual(got, python_helpers(fixture))

    def test_base_url_rejections_keep_python_messages(self):
        with self.assertRaises(admin.AdminError) as caught:
            admin._base_url("http://api.example.com")
        self.assertIn("HTTPS", caught.exception.args[0])
        with self.assertRaises(admin.AdminError) as caught:
            admin._base_url("ftp://example.com")
        self.assertEqual(caught.exception.status, 400)


class AdminListsCrossTest(StoreTestCase):
    """list_users, list_services and list_records agree on one snapshot."""

    def setUp(self):
        super().setUp()
        self.environment = mock.patch.dict(os.environ, ENVIRONMENT, clear=False)
        self.environment.start()
        self.addCleanup(self.environment.stop)
        now = datetime.now(timezone.utc)
        stamp = (now - timedelta(hours=3)).isoformat()
        month = now.strftime("%Y-%m")
        with store.connect() as db:
            for email, name, enabled, limit, role, login in (
                (STAFF, "Staff", 1, None, "admin", stamp),
                ("user@example.test", "User", 1, 30, "user", stamp),
                ("guest@example.test", "Guest", 1, 0, "guest", None),
                ("blocked@example.test", "Blocked", 0, None, "user", stamp),
            ):
                db.execute(
                    "INSERT INTO admin_users(email,display_name,enabled,source,monthly_limit,"
                    "membership_role,guest_quota_mode,guest_monthly_limit,last_login_at,created_at,updated_at) "
                    "VALUES (?,?,?,?,?,?,?,?,?,?,?)",
                    (email, name, enabled, "database", limit, role, "inherit", None, login, stamp, stamp),
                )
            db.execute(
                "INSERT INTO videos(id,title,owner,settings_json,created_at) VALUES (?,?,?,?,?)",
                ("video-1", "Video", "user@example.test", "{}", stamp),
            )
            db.execute(
                "INSERT INTO ai_monthly_usage(owner,month,requests) VALUES (?,?,?)",
                ("user@example.test", month, 7),
            )
            db.execute(
                "INSERT INTO ai_keys(id,name,fingerprint,ciphertext,enabled,created_at,updated_at) "
                "VALUES (?,?,?,?,?,?,?)",
                ("key-1", "Primary", "0123456789abcdef", "not-a-ciphertext", 1, stamp, stamp),
            )
            for index, (kind, name, key, protocol, enabled, default) in enumerate((
                ("chat", "Chat A", "key-1", "auto", 1, 0),
                ("chat", "Chat B", "environment:chat", "openai", 1, 1),
                ("transcription", "Speech", "environment:transcription", "auto", 1, 1),
            )):
                db.execute(
                    "INSERT INTO ai_services(id,kind,name,base_url,model,key_id,protocol,enabled,"
                    "is_default,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)",
                    (f"service-{index}", kind, name, "https://api.example.test/v1", "model-1",
                     key, protocol, enabled, default, stamp, stamp),
                )
            for index, (source, resolved) in enumerate((("ask", 0), ("summary", 1))):
                db.execute(
                    "INSERT INTO service_errors(id,owner,source,operation,service_id,job_id,video_id,"
                    "message,resolved,created_at) VALUES (?,?,?,?,?,?,?,?,?,?)",
                    (f"error-{index}", "user@example.test", source, "complete", "service-0",
                     "", "video-1", f"failure {index}", resolved, stamp),
                )
            db.execute(
                "INSERT INTO admin_audit(id,actor,action,target,detail,created_at) VALUES (?,?,?,?,?,?)",
                ("audit-1", STAFF, "service.update", "service-1", '{"kind": "chat"}', stamp),
            )

    def snapshot(self, name):
        target = self.data_dir / name
        shutil.copyfile(store.DB_PATH, target)
        return target

    def go_dump(self, path):
        output = path.with_suffix(".json")
        result = go_test(
            ["./internal/admin/"], test_name="TestCrossLanguageLists",
            env={
                "VIDORA_ADMIN_CROSS_DB": str(path),
                "VIDORA_ADMIN_CROSS_DB_KEY": "17" * 32,
                "VIDORA_ADMIN_CROSS_ENV": json.dumps(ENVIRONMENT),
                "VIDORA_ADMIN_CROSS_OUT": str(output),
            },
        )
        self.assertNotIn("--- FAIL", result.stdout + result.stderr)
        self.assertEqual(result.returncode, 0, result.stdout[-4000:] + result.stderr[-4000:])
        try:
            return json.loads(output.read_text(encoding="utf-8"))
        finally:
            output.unlink(missing_ok=True)

    def test_lists_match(self):
        snapshot = self.snapshot("go-admin.sqlite3")
        expected = {
            "users": admin.list_users({}),
            "services": admin.list_services({}),
            "errors": admin.list_records("errors", {}),
            "audit": admin.list_records("audit", {}),
        }
        got = self.go_dump(snapshot)
        self.assertEqual(got["users"], expected["users"])
        self.assertEqual(got["services"], expected["services"])
        self.assertEqual(got["errors"], expected["errors"])
        self.assertEqual(got["audit"], expected["audit"])

    def test_users_cover_every_membership_role(self):
        snapshot = self.snapshot("go-admin-roles.sqlite3")
        got = self.go_dump(snapshot)
        roles = {item["email"]: item["membership_role"] for item in got["users"]["items"]}
        self.assertEqual(roles[STAFF], "admin")
        self.assertEqual(roles["user@example.test"], "user")
        self.assertEqual(roles["guest@example.test"], "guest")
        self.assertEqual(got["users"]["total"], 4)


class AdminContractTest(unittest.TestCase):
    """The Go package builds and its unit and scenario suites pass."""

    def test_go_suite_passes(self):
        result = go_test(["./internal/admin/"])
        self.assertNotIn("--- FAIL", result.stdout + result.stderr)
        self.assertEqual(result.returncode, 0, result.stdout[-4000:] + result.stderr[-4000:])


if __name__ == "__main__":
    unittest.main()
