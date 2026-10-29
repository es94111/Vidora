"""Public build identity, opt-in refresh, and update-time client continuity."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest import mock

from vidora import captions, updates
from .test_admin import AdminApiTestCase

ROOT = Path(__file__).resolve().parent.parent


class ClientBuildTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix=".update-build-", dir=ROOT)
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.static = self.root / "static"
        self.static.mkdir()
        (self.static / "app.js").write_text("old asset", encoding="utf-8")
        patcher = mock.patch.object(updates, "__file__", str(self.root / "vidora" / "updates.py"))
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.dict(os.environ, {
            "VIDORA_VERSION": "1.2.3", "VIDORA_BUILD_COMMIT": "a" * 40,
            "VIDORA_UPDATER_TOKEN": "never-public", "VIDORA_DATABASE_KEY": "never-public-either",
        })
        patcher.start()
        self.addCleanup(patcher.stop)
        updates.client_build.cache_clear()
        self.addCleanup(updates.client_build.cache_clear)

    def test_revision_is_public_deterministic_and_stable_for_a_process(self):
        first = updates.client_build().copy()
        self.assertEqual(set(first), {"version", "build_commit", "revision"})
        self.assertEqual(first["version"], "1.2.3")
        self.assertEqual(first["build_commit"], "a" * 40)
        self.assertRegex(first["revision"], r"^[a-f0-9]{64}$")
        self.assertNotIn("never-public", json.dumps(first))
        (self.static / ".env").write_text("not a public asset", encoding="utf-8")
        updates.client_build.cache_clear()
        self.assertEqual(first, updates.client_build())
        (self.static / "app.js").write_text("new asset", encoding="utf-8")
        self.assertEqual(first, updates.client_build(), "Running pages need one stable boot identity")
        updates.client_build.cache_clear()
        self.assertNotEqual(first["revision"], updates.client_build()["revision"])

    def test_changed_build_commit_or_version_changes_revision_without_asset_changes(self):
        original = updates.client_build()["revision"]
        os.environ["VIDORA_BUILD_COMMIT"] = "b" * 40
        updates.client_build.cache_clear()
        second = updates.client_build()["revision"]
        self.assertNotEqual(original, second)
        os.environ["VIDORA_VERSION"] = "1.2.4"
        updates.client_build.cache_clear()
        self.assertNotEqual(second, updates.client_build()["revision"])


class ClientVersionApiTests(AdminApiTestCase):
    def setUp(self):
        super().setUp()
        updates.client_build.cache_clear()
        self.addCleanup(updates.client_build.cache_clear)

    def test_version_is_public_but_updater_and_private_config_remain_authorized(self):
        with mock.patch.dict(os.environ, {"VIDORA_UPDATER_TOKEN": "do-not-return-this-token"}), \
                mock.patch.object(updates, "_request", side_effect=AssertionError("Public endpoint must not contact Docker updater")):
            status, headers, body = self.raw_request("GET", "/api/app-version", email=None)
        self.assertEqual(status, 200)
        self.assertEqual(headers["Cache-Control"], "no-store")
        body = json.loads(body)
        self.assertEqual(set(body), {"version", "build_commit", "revision"})
        self.assertRegex(body["revision"], r"^[a-f0-9]{64}$")
        self.assertNotIn("do-not-return", json.dumps(body))
        self.assertEqual(self.api("GET", "/api/config", email=None)[0], 401)
        self.assertEqual(self.api("GET", "/api/admin/updates", email=None)[0], 401)

    def test_all_pages_embed_the_served_revision_and_revalidate_assets(self):
        revision = updates.client_build()["revision"]
        for path in ("/", "/workspace", "/admin", "/history", "/static/share.html"):
            with self.subTest(path=path):
                status, headers, body = self.raw_request("GET", path)
                self.assertEqual(status, 200)
                self.assertEqual(headers["Cache-Control"], "no-store")
                source = body.decode("utf-8")
                self.assertIn(f'data-app-revision="{revision}"', source)
                self.assertNotIn("__VIDORA_APP_REVISION__", source)
        for path in ("/static/update-notice.js", "/static/update-notice.css", "/static/app.js"):
            with self.subTest(asset=path):
                status, headers, _ = self.raw_request("GET", path, email=None)
                self.assertEqual(status, 200)
                self.assertEqual(headers["Cache-Control"], "no-cache")


class BootstrapScriptSafetyTests(unittest.TestCase):
    def run_deploy(self, *, daemon_status=0, inspect_status=1, pull_status=0, env_present=True):
        with tempfile.TemporaryDirectory(prefix=".update-deploy-", dir=ROOT) as directory:
            root = Path(directory)
            shutil.copyfile(ROOT / "deploy.sh", root / "deploy.sh")
            if env_present:
                (root / ".env").write_text("# Isolated bootstrap fixture, not deployment credentials\n")
            commands = root / "docker-commands.log"
            executable = root / "docker"
            executable.write_text('#!/bin/sh\nprintf \'%s\\n\' "$*" >> "$DOCKER_TEST_LOG"\n'
                                  'case "$1" in\n'
                                  ' info) exit "$DOCKER_TEST_DAEMON";;\n'
                                  ' container) exit "$DOCKER_TEST_INSPECT";;\n'
                                  ' pull) exit "$DOCKER_TEST_PULL";;\n'
                                  ' *) exit 99;;\n'
                                  'esac\n')
            executable.chmod(0o700)
            env = dict(os.environ, PATH=str(root) + os.pathsep + "/usr/bin:/bin",
                       DOCKER_TEST_LOG=str(commands), DOCKER_TEST_DAEMON=str(daemon_status),
                       DOCKER_TEST_INSPECT=str(inspect_status), DOCKER_TEST_PULL=str(pull_status))
            result = subprocess.run(["/bin/bash", str(root / "deploy.sh")], cwd=root,
                                    env=env, capture_output=True, text=True, timeout=10)
            return result, commands.read_text().splitlines() if commands.exists() else []

    def test_existing_deployment_is_not_stopped_removed_pulled_or_recreated(self):
        result, commands = self.run_deploy(inspect_status=0)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(commands, ["info", "container inspect vidora"])
        self.assertIn("首次安裝", result.stdout)

    def test_missing_configuration_or_daemon_does_not_change_containers(self):
        result, commands = self.run_deploy(env_present=False)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(commands, [])
        result, commands = self.run_deploy(daemon_status=72)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(commands, ["info"])

    def test_pull_failure_does_not_create_a_container(self):
        result, commands = self.run_deploy(pull_status=17)
        self.assertEqual(result.returncode, 17)
        self.assertEqual(commands, ["info", "container inspect vidora",
                                    "pull --platform linux/amd64 es94111/vidora:latest"])


class UpdateNoticeRuntimeTests(unittest.TestCase):
    @unittest.skipUnless(shutil.which("node"), "Node.js is required for dependency-free frontend checks")
    def test_notice_and_playback_continuity(self):
        result = subprocess.run([shutil.which("node"), str(ROOT / "tests" / "frontend" / "update_notice_harness.mjs")],
                                cwd=ROOT, capture_output=True, text=True, timeout=30)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("update continuity assertions passed", result.stdout)

    @unittest.skipUnless(shutil.which("node"), "Node.js is required for dependency-free frontend checks")
    def test_share_outages_preserve_playback_but_not_revoked_or_expired_grants(self):
        result = subprocess.run([shutil.which("node"), str(ROOT / "tests" / "frontend" / "share_update_continuity_harness.mjs")],
                                cwd=ROOT, input=json.dumps({"schema": captions.style_schema()}),
                                capture_output=True, text=True, timeout=30)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("share update continuity assertions passed", result.stdout)
