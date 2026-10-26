"""Deployment role grants, request revalidation and masked read-only administration."""
import json
import os
from unittest import mock

from vidora import access, admin, auth, store

from .test_admin import ADMIN, OWNER, AdminApiTestCase, AdminStoreTestCase

OPERATOR = "operator@example.com"
VIEWER = "viewer@example.com"
ROLES = {"VIDORA_OPERATOR_EMAILS": OPERATOR, "VIDORA_VIEWER_EMAILS": VIEWER}


class AdministrationRoleStoreTests(AdminStoreTestCase):
    def test_deployment_roles_are_admitted_synced_and_never_full_admins(self):
        with mock.patch.dict(os.environ, ROLES):
            admin.sync_users()
            self.assertTrue(auth.validate_config())
            for email, role in ((ADMIN, "admin"), (OPERATOR, "operator"), (VIEWER, "viewer")):
                self.assertEqual(access.role(email.upper()), role)
                self.assertTrue(admin.account_allowed(email))
                self.assertIsNotNone(auth.read_session(auth.create_session(email, "google")))
            self.assertFalse(admin.is_admin(OPERATOR))
            self.assertFalse(admin.is_admin(VIEWER))
            self.assertEqual(access.role(OWNER), "")
            self.assertIn(OPERATOR, {item["email"] for item in admin.list_users({})["items"]})
            with mock.patch.dict(os.environ, {"VIDORA_ADMIN_EMAILS": OPERATOR, "VIDORA_VIEWER_EMAILS": OPERATOR}):
                self.assertEqual(access.role(OPERATOR), "admin")

    def test_roles_cannot_be_assigned_in_payload_or_disabled_from_dashboard(self):
        with mock.patch.dict(os.environ, ROLES):
            for name in ("role", "admin_role", "is_admin", "capabilities"):
                self.assert_admin_error(400, admin.save_user, ADMIN, {"email": "new@example.com", name: "admin"})
            for email in (ADMIN, OPERATOR, VIEWER):
                self.assert_admin_error(409, admin.save_user, ADMIN, {"enabled": False}, email)
                self.assert_admin_error(403, admin.save_user, OPERATOR, {"monthly_limit": 10}, email)
                self.assert_admin_error(403, admin.revoke_user, OPERATOR, email)
            admin.save_user(OPERATOR, {"monthly_limit": 9}, OWNER)
            self.assertEqual(self.db_rows("SELECT monthly_limit FROM admin_users WHERE email = ?", (OWNER,))[0]["monthly_limit"], 9)

    def test_every_endpoint_is_default_deny_and_capabilities_are_separate(self):
        self.assertIsNone(access.endpoint_capability("POST", "future-dangerous-operation"))
        self.assertEqual(access.endpoint_capability("GET", "jobs/x/logs"), "jobs.read")
        self.assertEqual(access.endpoint_capability("POST", "services/models"), "services.write")
        with mock.patch.dict(os.environ, ROLES):
            for operation in ("users.write", "jobs.write", "alerts.ack"):
                self.assertTrue(access.can(OPERATOR, operation))
                self.assertFalse(access.can(VIEWER, operation))
            for operation in ("keys.read", "settings.read", "backups.read", "exports.read", "services.write"):
                self.assertFalse(access.can(OPERATOR, operation))
                self.assertFalse(access.can(VIEWER, operation))
                self.assertTrue(access.can(ADMIN, operation))


class AdministrationRoleApiTests(AdminApiTestCase):
    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, ROLES)
        patcher.start()
        self.addCleanup(patcher.stop)
        admin.sync_users()

    def test_role_and_capability_metadata_in_sessions(self):
        for email, role in ((ADMIN, "admin"), (OPERATOR, "operator"), (VIEWER, "viewer"), (OWNER, "")):
            status, data = self.api("GET", "/api/session", email=email)
            self.assertEqual(status, 200)
            self.assertEqual(data["admin_role"], role)
            self.assertEqual(data["admin_capabilities"], access.capabilities(email))
            self.assertEqual(data["is_admin"], email == ADMIN)

    def test_viewer_can_only_read_masked_records_without_csv_or_keys(self):
        self.seed_usage(error="private failure", owner=OWNER)
        admin.record_error("ai", "private detail", owner=OWNER)
        for path in ("overview", "users", "services", "usage", "errors", "audit", "jobs", "health"):
            status, data = self.api("GET", "/api/admin/" + path, email=VIEWER)
            self.assertEqual(status, 200, (path, data))
            if path in {"users", "usage", "errors", "audit"}:
                self.assertNotIn(OWNER, json.dumps(data))
                self.assertNotIn("private detail", json.dumps(data))
        for path in ("keys", "retention", "transcription-retries", "export/usage", "export/errors", "export/audit", "pricing", "budgets", "backups", "alerts/settings"):
            status, _ = self.api("GET", "/api/admin/" + path, email=VIEWER)
            self.assertEqual(status, 403, path)
        status, _ = self.api("PUT", self.user_path(OWNER), {"monthly_limit": 9}, email=VIEWER)
        self.assertEqual(status, 403)
        self.assertEqual(self.api("POST", "/api/admin/services/models", {}, email=VIEWER)[0], 403)

    def test_operator_can_manage_only_ordinary_users_and_operational_errors(self):
        status, data = self.api("PUT", self.user_path(OWNER), {"monthly_limit": 9}, email=OPERATOR)
        self.assertEqual(status, 200, data)
        for email in (ADMIN, OPERATOR, VIEWER):
            status, _ = self.api("PUT", self.user_path(email), {"display_name": "changed"}, email=OPERATOR)
            self.assertEqual(status, 403)
            status, _ = self.api("POST", self.user_path(email) + "/revoke-sessions", {}, email=OPERATOR)
            self.assertEqual(status, 403)
        error_id = admin.record_error("http", "service error")
        status, _ = self.api("PUT", "/api/admin/errors/" + error_id, {"resolved": True}, email=OPERATOR)
        self.assertEqual(status, 200)
        for path in ("keys", "retention", "transcription-retries", "export/usage", "backups", "budgets"):
            self.assertEqual(self.api("GET", "/api/admin/" + path, email=OPERATOR)[0], 403)
        self.assertEqual(self.api("POST", "/api/admin/services", {}, email=OPERATOR)[0], 403)
        self.assertEqual(self.api("POST", "/api/admin/services/models", {}, email=OPERATOR)[0], 403)
        services = self.api("GET", "/api/admin/services", email=OPERATOR)[1]
        self.assertNotIn("base_url", json.dumps(services))
        self.assertNotIn("key_id", json.dumps(services))

    def test_environment_removal_revokes_existing_role_on_next_request(self):
        token = auth.create_session(OPERATOR, "google")
        headers = {"Cookie": auth.COOKIE_NAME + "=" + token}
        self.assertEqual(self.api("GET", "/api/admin/users", email=None, headers=headers)[0], 200)
        with mock.patch.dict(os.environ, {"VIDORA_OPERATOR_EMAILS": "", "VIDORA_AUTH_ALLOWED_EMAILS": OWNER + "," + OPERATOR}):
            self.assertEqual(self.api("GET", "/api/admin/users", email=None, headers=headers)[0], 403)
        with mock.patch.dict(os.environ, {"VIDORA_OPERATOR_EMAILS": ""}):
            self.assertEqual(self.api("GET", "/api/admin/users", email=None, headers=headers)[0], 401)

    def test_unknown_routes_never_become_authorized_by_staff_grant(self):
        self.assertEqual(self.api("POST", "/api/admin/future-dangerous-operation", {}, email=ADMIN)[0], 404)
        with mock.patch.dict(os.environ, {"VIDORA_GOOGLE_CLIENT_ID": ""}):
            self.assertEqual(self.api("GET", "/api/session", email=None)[1]["admin_role"], "")
            self.assertEqual(self.api("GET", "/api/admin/overview", email=ADMIN)[0], 401)
