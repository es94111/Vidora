"""Updater bridge and administrator permissions without a Docker daemon."""
import json
import os
from pathlib import Path
import tempfile
import threading
import unittest
from unittest import mock

from vidora import access, admin, docker_updater, updates
from .test_admin import ADMIN, OWNER, AdminApiTestCase
from .test_docker_updater import FakeEngine, TOKEN as HELPER_TOKEN

OLD = "sha256:" + "a" * 64
NEW = "sha256:" + "b" * 64
TOKEN = "updater-test-token-" + "x" * 32
STATUS = {
    "phase": "available", "message": "有可用更新", "can_update": True,
    "current_image_id": OLD, "latest_image_id": NEW, "current_version": "1.0.0", "latest_version": "1.1.0",
    "checked_at": "2026-06-15T12:00:00Z", "operation_id": "test-operation",
}


class UpdateClientTests(unittest.TestCase):
    def setUp(self):
        patcher = mock.patch.dict(os.environ, {"VIDORA_UPDATER_URL": "http://updater:8080", "VIDORA_UPDATER_TOKEN": TOKEN}, clear=True)
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(updates.http.client, "HTTPConnection")
        self.connection_class = patcher.start()
        self.addCleanup(patcher.stop)
        self.connection = self.connection_class.return_value
        self.response = self.connection.getresponse.return_value
        self.response.status = 200
        self.response.getheader.return_value = "application/json; charset=utf-8"
        self.response.read.return_value = json.dumps(STATUS).encode()

    def test_status_is_bounded_allowlisted_and_authenticated(self):
        self.response.read.return_value = json.dumps({**STATUS, "token": TOKEN, "Config": {"Env": ["SECRET=x"]}}).encode()
        result = updates.status()
        self.assertTrue(result["reachable"])
        self.assertTrue(result["can_update"])
        self.assertNotIn(TOKEN, json.dumps(result))
        self.assertNotIn("Config", result)
        self.connection_class.assert_called_once_with("updater", port=8080, timeout=5)
        self.assertEqual(self.connection.request.call_args.args[:2], ("GET", "/status"))
        self.assertEqual(self.connection.request.call_args.kwargs["headers"]["Authorization"], "Bearer " + TOKEN)
        self.response.read.assert_called_once_with(updates.MAX_RESPONSE_BYTES + 1)
        self.connection.close.assert_called_once()

    def test_missing_url_disables_without_connecting(self):
        os.environ["VIDORA_UPDATER_URL"] = ""
        result = updates.status()
        self.assertFalse(result["configured"])
        self.assertFalse(result["can_update"])
        self.connection_class.assert_not_called()

    def test_invalid_deployment_configuration_never_sends_token(self):
        for url in ("file:///docker.sock", "http://user:pass@updater", "http://updater/a", "http://updater?x=y",
                    "http://updater#fragment", "http://updater:bad", "http://updater:0", "http://updater\n.evil"):
            with self.subTest(url=url):
                os.environ["VIDORA_UPDATER_URL"] = url
                self.assertFalse(updates.status()["reachable"])
        self.connection_class.assert_not_called()

    def test_redirect_authentication_and_upstream_errors_are_safe_unavailable(self):
        for code in (301, 302, 401, 403, 500):
            with self.subTest(code=code):
                self.response.status = code
                result = updates.status()
                self.assertTrue(result["configured"])
                self.assertFalse(result["reachable"])
                self.assertNotIn(TOKEN, json.dumps(result))
        self.assertEqual(self.connection_class.call_count, 5)

    def test_network_and_invalid_responses_are_safe(self):
        for raw in (b"not-json", b"[]", b'{"phase":"unknown"}', b'{"phase":{}}', b"x" * 16385):
            with self.subTest(raw=raw[:40]):
                self.response.read.return_value = raw
                self.assertFalse(updates.status()["reachable"])
        self.connection.getresponse.side_effect = OSError("internal-secret " + TOKEN)
        result = updates.status()
        self.assertFalse(result["reachable"])
        self.assertNotIn(TOKEN, json.dumps(result))

    def test_invalid_image_or_active_phase_never_enables_install(self):
        for values in ({"latest_image_id": "latest"}, {"current_image_id": ""}, {"latest_image_id": OLD},
                       {"phase": "updating"}, {"can_update": "true"}):
            with self.subTest(values=values):
                self.response.read.return_value = json.dumps({**STATUS, **values}).encode()
                self.assertFalse(updates.status()["can_update"])

    @mock.patch.object(admin, "audit")
    def test_check_and_install_use_fixed_paths_and_audit_before_dispatch(self, audit):
        calls = []
        audit.side_effect = lambda *_args: calls.append("audit")
        self.connection.request.side_effect = lambda *_args, **_kwargs: calls.append("dispatch")
        for operation, path, body in (("check", "/check", {}),
                                      ("install", "/update", {"confirm": "UPDATE", "expected_image_id": NEW})):
            with self.subTest(operation=operation):
                result = updates.request_operation(ADMIN, operation, body)
                self.assertTrue(result["reachable"])
                args = self.connection.request.call_args
                self.assertEqual(args.args[:2], ("POST", path))
                self.assertEqual(json.loads(args.kwargs["body"]), body)
        self.assertEqual(calls, ["audit", "dispatch", "audit", "dispatch"])

    @mock.patch.object(admin, "audit")
    def test_payloads_cannot_choose_image_container_or_commands(self, audit):
        for operation, body in (("check", {"image": "evil"}), ("check", []), ("install", {}),
                                ("install", {"confirm": "NO", "expected_image_id": NEW}),
                                ("install", {"confirm": "UPDATE", "expected_image_id": "latest"}),
                                ("install", {"confirm": "UPDATE", "expected_image_id": NEW, "container": "other"})):
            with self.subTest(operation=operation, body=body):
                with self.assertRaises(admin.AdminError) as caught:
                    updates.request_operation(ADMIN, operation, body)
                self.assertEqual(caught.exception.status, 400)
        audit.assert_not_called()
        self.connection_class.assert_not_called()

    @mock.patch.object(admin, "audit")
    def test_busy_or_stale_install_is_a_conflict(self, _audit):
        self.response.status = 409
        with self.assertRaises(admin.AdminError) as caught:
            updates.request_operation(ADMIN, "install", {"confirm": "UPDATE", "expected_image_id": NEW})
        self.assertEqual(caught.exception.status, 409)


class UpdateHelperIntegrationTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix=".updater-integration-", dir=Path(__file__).resolve().parent.parent)
        self.addCleanup(directory.cleanup)
        self.engine = FakeEngine()
        settings = docker_updater.Settings(
            token=HELPER_TOKEN, host="127.0.0.1", state_dir=directory.name,
            docker_socket="/never-use-docker.sock", self_hostname="integration-updater",
        )
        self.service = docker_updater.Updater(settings, engine=self.engine, sleep=lambda _: None)
        self.server = docker_updater.UpdaterHTTPServer(("127.0.0.1", 0), self.service)
        self.server_thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.server_thread.start()
        self.addCleanup(self.close_server)
        environment = {
            "VIDORA_UPDATER_URL": f"http://127.0.0.1:{self.server.server_address[1]}",
            "VIDORA_UPDATER_TOKEN": HELPER_TOKEN,
        }
        patcher = mock.patch.dict(os.environ, environment, clear=True)
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(updates.admin, "audit")
        self.audit = patcher.start()
        self.addCleanup(patcher.stop)

    def join_operation(self):
        worker = self.service._thread
        if worker is not None:
            worker.join(3)
            self.assertFalse(worker.is_alive(), "Fake Docker operation did not finish")

    def close_server(self):
        try:
            self.join_operation()
        finally:
            self.server.shutdown()
            self.server.server_close()
            self.server_thread.join(3)

    def check_available(self):
        accepted = updates.request_operation(ADMIN, "check", {})
        self.assertTrue(accepted["reachable"])
        self.join_operation()
        available = updates.status()
        self.assertEqual(available["phase"], "available", available)
        self.assertTrue(available["can_update"])
        self.assertNotEqual(available["current_image_id"], available["latest_image_id"])
        return available

    def test_real_http_check_and_install_contract(self):
        idle = updates.status()
        self.assertEqual(idle["phase"], "idle")
        self.assertTrue(idle["configured"])
        self.assertTrue(idle["reachable"])
        self.assertFalse(idle["can_update"])
        available = self.check_available()
        expected = available["latest_image_id"]
        accepted = updates.request_operation(ADMIN, "install", {"confirm": "UPDATE", "expected_image_id": expected})
        self.assertTrue(accepted["reachable"])
        self.join_operation()
        completed = updates.status()
        self.assertEqual(completed["phase"], "succeeded", completed)
        self.assertEqual(completed["current_image_id"], expected)
        self.assertFalse(completed["can_update"])
        self.assertNotIn(HELPER_TOKEN, json.dumps(completed))
        self.assertNotIn("transaction", completed)
        self.audit.assert_has_calls([
            mock.call(ADMIN, "update.check.requested", "latest"),
            mock.call(ADMIN, "update.install.requested", expected),
        ])

    def test_stale_confirmation_is_a_real_http_conflict(self):
        available = self.check_available()
        digit = "0" if available["latest_image_id"][-1] != "0" else "1"
        stale = "sha256:" + digit * 64
        with self.assertRaises(admin.AdminError) as caught:
            updates.request_operation(ADMIN, "install", {"confirm": "UPDATE", "expected_image_id": stale})
        self.assertEqual(caught.exception.status, 409)
        self.assertEqual(updates.status()["phase"], "available")

    def test_shared_token_mismatch_is_service_unavailability(self):
        os.environ["VIDORA_UPDATER_TOKEN"] = "incorrect-token-" + "x" * 32
        status = updates.status()
        self.assertFalse(status["reachable"])
        self.assertFalse(status["can_update"])
        self.assertNotIn(HELPER_TOKEN, json.dumps(status))
        with self.assertRaises(admin.AdminError) as caught:
            updates.request_operation(ADMIN, "check", {})
        self.assertEqual(caught.exception.status, 503)
        self.assertEqual(self.service.status()["phase"], "idle")

    def test_failed_replacement_rolls_back_and_requires_fresh_check(self):
        available = self.check_available()
        with mock.patch.object(self.engine, "create_container", side_effect=docker_updater.EngineError(500)):
            updates.request_operation(ADMIN, "install", {
                "confirm": "UPDATE", "expected_image_id": available["latest_image_id"],
            })
            self.join_operation()
        recovered = updates.status()
        self.assertEqual(recovered["phase"], "rolled_back", recovered)
        self.assertEqual(recovered["current_image_id"], available["current_image_id"])
        self.assertFalse(recovered["can_update"])
        with self.assertRaises(admin.AdminError) as caught:
            updates.request_operation(ADMIN, "install", {
                "confirm": "UPDATE", "expected_image_id": available["latest_image_id"],
            })
        self.assertEqual(caught.exception.status, 409)
        self.check_available()


class AdminUpdateApiTests(AdminApiTestCase):
    def test_authenticated_admin_api_reaches_real_helper_and_records_audit(self):
        directory = tempfile.TemporaryDirectory(prefix=".updater-api-", dir=Path(__file__).resolve().parent.parent)
        self.addCleanup(directory.cleanup)
        service = docker_updater.Updater(docker_updater.Settings(
            token=HELPER_TOKEN, state_dir=directory.name, docker_socket="/never-use-docker.sock",
            self_hostname="integration-updater",
        ), engine=FakeEngine(), sleep=lambda _: None)
        server = docker_updater.UpdaterHTTPServer(("127.0.0.1", 0), service)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()

        def wait_operation():
            if service._thread is not None:
                service._thread.join(3)
                self.assertFalse(service._thread.is_alive())

        def close_helper():
            try:
                wait_operation()
            finally:
                server.shutdown()
                server.server_close()
                thread.join(3)

        self.addCleanup(close_helper)
        with mock.patch.dict(os.environ, {
            "VIDORA_UPDATER_URL": f"http://127.0.0.1:{server.server_address[1]}",
            "VIDORA_UPDATER_TOKEN": HELPER_TOKEN,
        }):
            status, body = self.api("POST", "/api/admin/updates/check", {})
            self.assertEqual(status, 202, body)
            wait_operation()
            status, available = self.api("GET", "/api/admin/updates")
            self.assertEqual(status, 200, available)
            self.assertTrue(available["can_update"])
            status, body = self.api("POST", "/api/admin/updates/install", {
                "confirm": "UPDATE", "expected_image_id": available["latest_image_id"],
            })
            self.assertEqual(status, 202, body)
            wait_operation()
            status, completed = self.api("GET", "/api/admin/updates")
        self.assertEqual(status, 200, completed)
        self.assertEqual(completed["phase"], "succeeded", completed)
        self.assertEqual(completed["current_image_id"], available["latest_image_id"])
        rows = self.db_rows("SELECT actor,action,target,detail FROM admin_audit ORDER BY rowid")
        self.assertEqual([row["action"] for row in rows], ["update.check.requested", "update.install.requested"])
        self.assertNotIn(HELPER_TOKEN, json.dumps(rows))

    def test_only_full_admin_can_read_or_request_updates(self):
        os.environ["VIDORA_OPERATOR_EMAILS"] = "operator@example.com"
        os.environ["VIDORA_VIEWER_EMAILS"] = "viewer@example.com"
        for email, expected in ((None, 401), (OWNER, 403), ("operator@example.com", 403), ("viewer@example.com", 403)):
            for method, suffix, body in (("GET", "updates", None), ("POST", "updates/check", {}),
                                         ("POST", "updates/install", {"confirm": "UPDATE", "expected_image_id": NEW})):
                with self.subTest(email=email, suffix=suffix):
                    self.assertEqual(self.api(method, "/api/admin/" + suffix, body, email=email)[0], expected)
        self.assertIn("updates.write", access.ROLE_CAPABILITIES["admin"])
        self.assertNotIn("updates.read", access.ROLE_CAPABILITIES["operator"])
        self.assertEqual(self.db_rows("SELECT * FROM admin_audit"), [])

    def test_disabled_status_is_200_but_mutation_is_503(self):
        status, body = self.api("GET", "/api/admin/updates")
        self.assertEqual(status, 200)
        self.assertFalse(body["configured"])
        self.assertEqual(self.api("POST", "/api/admin/updates/check", {})[0], 503)

    def test_cross_origin_request_is_rejected_before_updater_call(self):
        with mock.patch.object(updates, "request_operation") as request:
            self.assertEqual(self.api("POST", "/api/admin/updates/check", {}, headers={"Origin": "https://evil.example"})[0], 403)
            request.assert_not_called()

    def test_local_no_auth_mode_does_not_allow_updates(self):
        for name in ("VIDORA_GOOGLE_CLIENT_ID", "VIDORA_GOOGLE_CLIENT_SECRET", "VIDORA_GOOGLE_REDIRECT_URI", "VIDORA_SESSION_SECRET"):
            os.environ[name] = ""
        self.assertEqual(self.api("GET", "/api/admin/updates", email=None)[0], 401)

    def test_successful_action_is_accepted_and_audited_without_credentials(self):
        with mock.patch.dict(os.environ, {"VIDORA_UPDATER_URL": "http://updater:8080", "VIDORA_UPDATER_TOKEN": TOKEN}), \
                mock.patch.object(updates, "_request", return_value=STATUS) as request:
            status, body = self.api("POST", "/api/admin/updates/install", {"confirm": "UPDATE", "expected_image_id": NEW})
        self.assertEqual(status, 202, body)
        request.assert_called_once_with("/update", {"confirm": "UPDATE", "expected_image_id": NEW})
        rows = self.db_rows("SELECT actor,action,target,detail FROM admin_audit")
        self.assertEqual(rows[0]["actor"], ADMIN)
        self.assertEqual(rows[0]["action"], "update.install.requested")
        self.assertEqual(rows[0]["target"], NEW)
        self.assertNotIn(TOKEN, json.dumps(rows))
