"""Administration storage and loopback HTTP contracts; no external services are used."""
import base64
import csv
import hashlib
import io
import json
import os
import time
import unittest
import urllib.error
import urllib.parse
import urllib.request
import uuid
from datetime import datetime, timedelta, timezone
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

from vidora import admin, ai, auth, membership, search, server, store

from .helpers import ApiTestCase, StoreTestCase


ADMIN = "admin@example.com"
OWNER = "alice@example.com"
OTHER = "bob@example.com"
MASTER_BYTES = bytes(range(32))
MASTER_KEY = base64.urlsafe_b64encode(MASTER_BYTES).decode("ascii")
PROVIDER_ENV = {
    "OPENAI_API_KEY": "legacy-test-key",
    "OPENAI_BASE_URL": "https://legacy.example/v1",
    "VIDORA_CHAT_API_KEY": "environment-chat-key",
    "VIDORA_CHAT_BASE_URL": "https://chat.example/v1",
    "VIDORA_CHAT_MODEL": "chat-model",
    "VIDORA_TRANSCRIPTION_API_KEY": "environment-speech-key",
    "VIDORA_TRANSCRIPTION_BASE_URL": "https://speech.example/v1",
    "VIDORA_TRANSCRIPTION_MODEL": "speech-model",
}
AUTH_ENV = {
    "VIDORA_GOOGLE_CLIENT_ID": "test-google-client",
    "VIDORA_GOOGLE_CLIENT_SECRET": "test-google-secret",
    "VIDORA_GOOGLE_REDIRECT_URI": "http://localhost/auth/callback",
    "VIDORA_SESSION_SECRET": "administration-test-session-secret-0123456789",
    "VIDORA_AUTH_ALLOWED_EMAILS": OWNER,
    "VIDORA_ADMIN_EMAILS": ADMIN,
    "VIDORA_KEY_ENCRYPTION_KEY": MASTER_KEY,
}


class _NoRedirectHandler(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def _model_catalogue_opener(body):
    response = mock.MagicMock()
    response.__enter__.return_value.status = 200
    response.__enter__.return_value.read.return_value = body if isinstance(body, bytes) else json.dumps(body).encode("utf-8")
    opener = mock.Mock()
    opener.open.return_value = response
    return opener


class AdminEnvironmentMixin:
    def setUp(self):
        environment = {
            name: value for name, value in os.environ.items()
            if not name.startswith(("VIDORA_", "OPENAI_", "GOOGLE_", "SERPKITE_", "EXA_"))
        }
        environment.update(PROVIDER_ENV)
        environment.update(AUTH_ENV)
        patcher = mock.patch.dict(os.environ, environment, clear=True)
        patcher.start()
        self.addCleanup(patcher.stop)
        # Keep the existing database helper, but put every fixture under the checkout.
        with mock.patch("tests.helpers.tempfile.mkdtemp", side_effect=self._fixture_directory):
            super().setUp()
        patcher = mock.patch.object(ai, "_open", side_effect=AssertionError("Unexpected external AI request"))
        patcher.start()
        self.addCleanup(patcher.stop)

    @staticmethod
    def _fixture_directory(**_kwargs):
        directory = Path(__file__).resolve().parents[1] / (".admin-test-" + uuid.uuid4().hex)
        directory.mkdir()
        return str(directory)

    def db_rows(self, sql, parameters=()):
        with store.connect() as db:
            return [dict(row) for row in db.execute(sql, parameters).fetchall()]

    def listed_protocols(self):
        return {item["id"]: item["protocol"] for item in admin.list_services({})["items"]}

    def assert_admin_error(self, status, function, *args, **kwargs):
        with self.assertRaises(admin.AdminError) as caught:
            function(*args, **kwargs)
        self.assertEqual(caught.exception.status, status)
        return caught.exception

    def make_key(self, name="測試金鑰", secret="test-provider-secret-0123456789"):
        return admin.save_key(ADMIN, {"name": name, "secret": secret})

    def make_service(self, name="測試服務", kind="chat", key_id="environment:chat", **values):
        payload = {"name": name, "kind": kind, "base_url": "https://managed.example/v1",
                   "model": "managed-model", "key_id": key_id}
        payload.update(values)
        return admin.save_service(ADMIN, payload)

    def seed_usage(self, **values):
        row = {
            "id": str(uuid.uuid4()), "owner": OWNER, "service_id": "env-chat",
            "service_name": "測試服務", "kind": "chat", "model": "test-model",
            "operation": "ask", "video_id": "", "job_id": "", "status": "success",
            "input_tokens": None, "output_tokens": None, "duration_ms": 12, "error": "",
            "created_at": store._now(), "finished_at": store._now(),
        }
        row.update(values)
        with store.connect() as db:
            db.execute(
                "INSERT INTO ai_usage (" + ", ".join(row) + ") VALUES (" + ", ".join("?" for _ in row) + ")",
                tuple(row.values()),
            )
        return row["id"]


class AdminStoreTestCase(AdminEnvironmentMixin, StoreTestCase):
    pass


class AdminApiTestCase(AdminEnvironmentMixin, ApiTestCase):
    def raw_request(self, method, path, payload=None, email=ADMIN, headers=None, raw=None):
        request_headers = {"Content-Type": "application/json", "Origin": self.base_url,
                           "Sec-Fetch-Site": "same-origin"}
        if email is not None:
            token = auth.create_session(email, "google-subject-" + email)
            request_headers["Cookie"] = auth.COOKIE_NAME + "=" + token
        request_headers.update(headers or {})
        request_headers = {name: value for name, value in request_headers.items() if value is not None}
        data = raw if raw is not None else (None if payload is None else json.dumps(payload).encode("utf-8"))
        request = urllib.request.Request(self.base_url + path, data=data, headers=request_headers, method=method)
        try:
            with urllib.request.urlopen(request, timeout=10) as response:
                return response.status, response.headers, response.read()
        except urllib.error.HTTPError as error:
            with error:
                return error.code, error.headers, error.read()

    def api(self, method, path, payload=None, **kwargs):
        status, _headers, body = self.raw_request(method, path, payload, **kwargs)
        return status, json.loads(body) if body else {}

    def raw_get(self, path, headers=None):
        request = urllib.request.Request(self.base_url + path, headers=headers or {}, method="GET")
        opener = urllib.request.build_opener(_NoRedirectHandler)
        try:
            with opener.open(request, timeout=10) as response:
                return response.status, response.headers, response.read()
        except urllib.error.HTTPError as error:
            with error:
                return error.code, error.headers, error.read()

    @staticmethod
    def user_path(email):
        return "/api/admin/users/" + urllib.parse.quote(email, safe="")


class AdminPermissionTests(AdminApiTestCase):
    def test_every_read_endpoint_requires_an_authenticated_administrator(self):
        paths = ["overview", "users", "services", "keys", "usage", "errors", "audit", "jobs",
                 "health", "retention", "transcription-retries", "web-search", "jobs/missing/logs", "export/usage", "export/errors", "export/audit"]
        for email, expected in ((None, 401), (OWNER, 403)):
            for suffix in paths:
                with self.subTest(email=email, endpoint=suffix):
                    status, body = self.api("GET", "/api/admin/" + suffix, email=email)
                    self.assertEqual(status, expected, body)

    def test_mutations_are_denied_before_any_database_change(self):
        operations = [
            ("POST", "/api/admin/users", {"email": OTHER}),
            ("PUT", self.user_path(OWNER), {"enabled": False}),
            ("DELETE", "/api/admin/keys/nonexistent", {}),
            ("PUT", "/api/admin/transcription-retries", {"transcription_retry_count": 2,
                                                               "transcription_retry_delay_seconds": 5}),
            ("PUT", "/api/admin/web-search", {"provider": "serpkite", "fallback_enabled": True}),
            ("POST", "/api/admin/retention/cleanup", {}),
            ("POST", "/api/admin/services/env-transcription/test-transcription", {}),
        ]
        for email, expected in ((None, 401), (OWNER, 403)):
            for method, path, payload in operations:
                with self.subTest(email=email, method=method):
                    self.assertEqual(self.api(method, path, payload, email=email)[0], expected)
        self.assertEqual(self.db_rows("SELECT * FROM admin_audit"), [])
        self.assertEqual(self.db_rows("SELECT * FROM admin_users"), [])

    def test_local_no_auth_mode_never_grants_administration(self):
        with mock.patch.dict(os.environ, {"VIDORA_GOOGLE_CLIENT_ID": "", "VIDORA_ADMIN_EMAILS": "local," + ADMIN}):
            status, session = self.api("GET", "/api/session")
            self.assertEqual(status, 200)
            self.assertFalse(session["auth_enabled"])
            self.assertTrue(session["authenticated"])
            self.assertFalse(session["is_admin"])
            self.assertEqual(session["display_name"], "")
            for method, path in (("GET", "/api/admin/overview"), ("POST", "/api/admin/retention/cleanup")):
                with self.subTest(method=method):
                    self.assertEqual(self.api(method, path, {})[0], 401)

    def test_session_admin_flag_comes_only_from_the_current_environment(self):
        for email, authenticated, administrator in ((None, False, False), (OWNER, True, False), (ADMIN, True, True)):
            with self.subTest(email=email):
                status, session = self.api("GET", "/api/session", email=email)
                self.assertEqual(status, 200)
                self.assertEqual(session["authenticated"], authenticated)
                self.assertEqual(session["is_admin"], administrator)
        with mock.patch.dict(os.environ, {"VIDORA_ADMIN_EMAILS": "  ADMIN@EXAMPLE.COM , " + OWNER.upper()}):
            self.assertTrue(self.api("GET", "/api/session", email=OWNER)[1]["is_admin"])
        with mock.patch.dict(os.environ, {"VIDORA_ADMIN_EMAILS": "", "VIDORA_AUTH_ALLOWED_EMAILS": ADMIN}):
            self.assertFalse(self.api("GET", "/api/session")[1]["is_admin"])
            self.assertEqual(self.api("GET", "/api/admin/overview")[0], 403)

    def test_a_tampered_cookie_does_not_reach_the_admin_router(self):
        token = auth.create_session(ADMIN, "google-subject")
        damaged = token.split(".", 1)[0] + ".AAAA"
        status, _body = self.api("GET", "/api/admin/overview", headers={"Cookie": auth.COOKIE_NAME + "=" + damaged})
        self.assertEqual(status, 401)

    def test_client_role_fields_do_not_elevate_a_database_user(self):
        status, body = self.api("POST", "/api/admin/users", {
            "email": OTHER, "display_name": "新增使用者", "is_admin": True, "role": "admin",
        })
        self.assertEqual(status, 400, body)
        self.assertFalse(admin.is_admin(OTHER))
        status, _ = self.api("POST", "/api/admin/users", {"email": OTHER})
        self.assertEqual(status, 201)
        self.assertFalse(self.api("GET", "/api/session", email=OTHER)[1]["is_admin"])
        self.assertEqual(self.api("GET", "/api/admin/users", email=OTHER)[0], 403)
        status, listing = self.api("GET", "/api/admin/users?q=bob")
        self.assertEqual(status, 200)
        self.assertFalse(listing["items"][0]["is_admin"])

    def test_every_mutation_checks_origin_and_fetch_site(self):
        for method in ("POST", "PUT", "DELETE"):
            for headers in ({"Origin": "https://foreign.example"}, {"Sec-Fetch-Site": "cross-site"},
                            {"Sec-Fetch-Site": "same-site"}):
                with self.subTest(method=method, headers=headers):
                    status, body = self.api(method, "/api/admin/keys/nonexistent", {}, headers=headers)
                    self.assertEqual(status, 403, body)
        self.assertEqual(self.db_rows("SELECT * FROM admin_audit"), [])

    def test_only_json_objects_within_the_body_limit_are_accepted(self):
        for content_type in ("text/plain", "application/x-www-form-urlencoded", ""):
            with self.subTest(content_type=content_type):
                status, _body = self.api("POST", "/api/admin/users", {"email": OTHER},
                                         headers={"Content-Type": content_type})
                self.assertEqual(status, 415)
        for raw in (b"{", b"[]", b"null", b'"string"', b'{"email":"' + b"x" * 65536 + b'"}'):
            with self.subTest(raw_size=len(raw)):
                self.assertEqual(self.api("POST", "/api/admin/users", raw=raw)[0], 400)
        status, body = self.api("POST", "/api/admin/users", {"email": OTHER},
                                headers={"Content-Type": "application/json; charset=utf-8"})
        self.assertEqual(status, 201, body)

    def test_admin_lists_use_bounded_pagination_and_do_not_cache_responses(self):
        for suffix in ("users", "services", "keys", "usage", "errors", "audit", "jobs"):
            with self.subTest(endpoint=suffix):
                status, headers, raw = self.raw_request("GET", "/api/admin/" + suffix + "?limit=1000&offset=0")
                self.assertEqual(status, 200, raw)
                body = json.loads(raw)
                self.assertEqual(set(body), {"items", "total", "limit", "offset"})
                self.assertEqual((body["limit"], body["offset"]), (100, 0))
                self.assertEqual(headers.get("Cache-Control"), "no-store")
                self.assertEqual(self.api("GET", "/api/admin/" + suffix + "?limit=invalid")[0], 400)
        self.assertEqual(self.api("GET", "/api/admin/not-an-endpoint")[0], 404)


class LoginPageTests(AdminApiTestCase):
    def test_homepage_is_public_but_anonymous_workspace_visitors_must_sign_in(self):
        status, headers, body = self.raw_get("/")
        self.assertEqual(status, 200)
        self.assertEqual(headers["Cache-Control"], "no-store")
        self.assertIn(b'id="hero-title"', body)
        self.assertNotIn(b'id="appShell"', body)
        for path in ("/workspace", "/workspace/", "/static/index.html"):
            with self.subTest(path=path):
                status, headers, _body = self.raw_get(path)
                self.assertEqual(status, 302)
                self.assertEqual(headers["Location"], "/login")
        status, _headers, body = self.raw_get("/login")
        self.assertEqual(status, 200)
        page = body.decode("utf-8")
        self.assertIn("使用 Google 登入", page)
        self.assertNotIn('id="appShell"', page)

    def test_signed_in_visitors_and_local_mode_skip_the_login_page(self):
        token = auth.create_session(OWNER, "google-subject")
        headers = {"Cookie": auth.COOKIE_NAME + "=" + token}
        status, response_headers, _body = self.raw_get("/login", headers=headers)
        self.assertEqual(status, 302)
        self.assertEqual(response_headers["Location"], "/workspace")
        status, _headers, body = self.raw_get("/", headers=headers)
        self.assertEqual(status, 200)
        self.assertIn(b'id="hero-title"', body)
        for path in ("/workspace", "/workspace/", "/static/index.html"):
            with self.subTest(path=path):
                status, _headers, body = self.raw_get(path, headers=headers)
                self.assertEqual(status, 200)
                self.assertIn(b'id="appShell"', body)
        status, response_headers, _body = self.raw_get("/auth/google", headers=headers)
        self.assertEqual(status, 302)
        self.assertEqual(response_headers["Location"], "/workspace")
        status, _headers, body = self.raw_get("/auth/google", headers={**headers, "Accept": "application/json"})
        self.assertEqual(status, 200)
        self.assertEqual(json.loads(body)["authorization_url"], "/workspace")
        with mock.patch.dict(os.environ, {"VIDORA_GOOGLE_CLIENT_ID": ""}):
            status, _headers, body = self.raw_get("/")
            self.assertEqual(status, 200)
            self.assertIn(b'id="hero-title"', body)
            status, _headers, body = self.raw_get("/workspace")
            self.assertEqual(status, 200)
            self.assertIn(b'id="appShell"', body)
            self.assertEqual(self.raw_get("/login")[1]["Location"], "/workspace")

    def test_the_session_reports_the_configured_display_name(self):
        status, body = self.api("POST", "/api/admin/users", {"email": OTHER, "display_name": "小明"})
        self.assertEqual(status, 201, body)
        status, session = self.api("GET", "/api/session", email=OTHER)
        self.assertEqual(status, 200)
        self.assertEqual(session["display_name"], "小明")
        self.assertEqual(self.api("GET", "/api/session", email=OWNER)[1]["display_name"], "")


class AdminUserTests(AdminApiTestCase):
    def test_database_admission_disable_and_reenable_revoke_existing_sessions(self):
        outsider = auth.create_session(OTHER, "google-subject")
        self.assertIsNone(auth.read_session(outsider))
        status, body = self.api("POST", "/api/admin/users", {
            "email": "BOB@EXAMPLE.COM", "display_name": "測試帳號", "monthly_limit": 8,
        })
        self.assertEqual(status, 201, body)
        self.assertEqual(body["user"], {
            "email": OTHER, "display_name": "測試帳號", "enabled": True, "monthly_limit": 8,
            "membership_role": "user", "guest_quota_mode": "inherit", "guest_monthly_limit": None,
        })
        issued = int(time.time()) - 10
        with mock.patch.object(auth.time, "time", return_value=issued):
            first = auth.create_session(OTHER, "first-browser")
            second = auth.create_session(OTHER, "second-browser")
        self.assertIsNotNone(auth.read_session(first))
        cookie = {"Cookie": auth.COOKIE_NAME + "=" + first}
        self.assertEqual(self.api("GET", "/api/videos", email=None, headers=cookie)[0], 200)
        status, body = self.api("PUT", self.user_path(OTHER), {"enabled": False})
        self.assertEqual(status, 200, body)
        self.assertFalse(body["user"]["enabled"])
        self.assertIsNone(auth.read_session(first))
        self.assertIsNone(auth.read_session(second))
        self.assertEqual(self.api("GET", "/api/videos", email=None, headers=cookie)[0], 401)
        self.assertEqual(self.api("PUT", self.user_path(OTHER), {"enabled": True})[0], 200)
        self.assertIsNone(auth.read_session(first), "reenabling must not revive old browser cookies")
        with mock.patch.object(auth.time, "time", return_value=int(time.time()) + 2):
            fresh = auth.create_session(OTHER, "new-browser")
        self.assertIsNotNone(auth.read_session(fresh))
        actions = {row["action"] for row in self.db_rows("SELECT action FROM admin_audit WHERE target = ?", (OTHER,))}
        self.assertEqual(actions, {"user.create", "user.update"})

    def test_member_filters_use_effective_role_and_protected_staff_status(self):
        admin.sync_users()
        admin.save_user(ADMIN, {"email": OTHER, "membership_role": "guest", "enabled": False})
        with store.connect() as db:
            db.execute("UPDATE admin_users SET enabled = 0 WHERE email = ?", (ADMIN,))

        def listed(**filters):
            query = urllib.parse.urlencode(filters)
            return self.api("GET", "/api/admin/users?" + query)[1]["items"]

        admin_rows = listed(membership_role="admin")
        self.assertIn(ADMIN, {user["email"] for user in admin_rows})
        self.assertNotIn(ADMIN, {user["email"] for user in listed(membership_role="user")})
        self.assertIn(OWNER, {user["email"] for user in listed(membership_role="user", enabled="1")})
        self.assertIn(OTHER, {user["email"] for user in listed(membership_role="guest", enabled="0")})
        self.assertIn(ADMIN, {user["email"] for user in listed(membership_role="admin", enabled="1")})
        self.assertNotIn(ADMIN, {user["email"] for user in listed(enabled="0")})

    def test_guest_rows_use_effective_deployment_roles_in_all_member_filters(self):
        protected = {
            "admin": "membership-admin@example.com",
            "operator": "membership-operator@example.com",
            "viewer": "membership-viewer@example.com",
        }
        for email in protected.values():
            admin.save_user(ADMIN, {"email": email, "membership_role": "guest"})
        with store.connect() as db:
            db.executemany("UPDATE admin_users SET enabled = 0 WHERE email = ?", [(email,) for email in protected.values()])

        deployment_env = {
            "VIDORA_ADMIN_EMAILS": ADMIN + "," + protected["admin"],
            "VIDORA_OPERATOR_EMAILS": protected["operator"],
            "VIDORA_VIEWER_EMAILS": protected["viewer"],
        }
        with mock.patch.dict(os.environ, deployment_env):
            self.assertEqual({email: membership.role(email) for email in protected.values()}, {
                protected["admin"]: "admin",
                protected["operator"]: "user",
                protected["viewer"]: "user",
            })

            def listed(role, enabled=None):
                filters = {"membership_role": role}
                if enabled is not None:
                    filters["enabled"] = enabled
                status, body = self.api("GET", "/api/admin/users?" + urllib.parse.urlencode(filters))
                self.assertEqual(status, 200, body)
                return {item["email"]: item for item in body["items"]}

            admin_rows = listed("admin")
            user_rows = listed("user")
            guest_rows = listed("guest")
            self.assertIn(protected["admin"], admin_rows)
            self.assertNotIn(protected["admin"], user_rows)
            self.assertNotIn(protected["admin"], guest_rows)
            self.assertIn(protected["operator"], user_rows)
            self.assertIn(protected["viewer"], user_rows)
            for email in (protected["operator"], protected["viewer"]):
                self.assertNotIn(email, admin_rows)
                self.assertNotIn(email, guest_rows)
            for role, emails in (("admin", (protected["admin"],)),
                                 ("user", (protected["operator"], protected["viewer"]))):
                enabled_rows = listed(role, "1")
                disabled_rows = listed(role, "0")
                for email in emails:
                    self.assertTrue(enabled_rows[email]["enabled"])
                    self.assertNotIn(email, disabled_rows)

    def test_environment_user_disable_overrides_allowlist_but_admin_cannot_be_disabled(self):
        status, body = self.api("PUT", self.user_path(OWNER), {"enabled": False})
        self.assertEqual(status, 200, body)
        self.assertFalse(admin.account_allowed(OWNER, auth.allowed_emails()))
        self.assertEqual(self.api("GET", "/api/session", email=OWNER)[1]["authenticated"], False)
        status, _body = self.api("PUT", self.user_path(ADMIN), {"enabled": False})
        self.assertEqual(status, 409)
        self.assertTrue(admin.account_allowed(ADMIN))
        self.assertEqual(self.api("GET", "/api/admin/overview")[0], 200)

    def test_revoking_sessions_is_audited_and_does_not_revoke_another_user(self):
        admin.save_user(ADMIN, {"email": OTHER})
        with mock.patch.object(auth.time, "time", return_value=int(time.time()) - 10):
            first = auth.create_session(OTHER, "first")
            second = auth.create_session(OTHER, "second")
            untouched = auth.create_session(OWNER, "other-user")
        status, body = self.api("POST", self.user_path(OTHER) + "/revoke-sessions", {})
        self.assertEqual((status, body), (200, {"revoked": True}))
        self.assertIsNone(auth.read_session(first))
        self.assertIsNone(auth.read_session(second))
        self.assertIsNotNone(auth.read_session(untouched))
        rows = self.db_rows("SELECT actor, target FROM admin_audit WHERE action = 'user.revoke_sessions'")
        self.assertEqual(rows, [{"actor": ADMIN, "target": OTHER}])
        self.assertEqual(self.api("POST", self.user_path("missing@example.com") + "/revoke-sessions", {})[0], 404)

    def test_invalid_users_limits_and_booleans_are_rejected_without_partial_writes(self):
        payloads = [
            {"email": "not-an-email"}, {"email": "../user@example.com"}, {"email": None},
            {"email": OTHER, "enabled": "true"}, {"email": OTHER, "enabled": 1},
            {"email": OTHER, "monthly_limit": -1}, {"email": OTHER, "monthly_limit": True},
            {"email": OTHER, "monthly_limit": 1.5}, {"email": OTHER, "monthly_limit": "10"},
            {"email": OTHER, "display_name": "line\nbreak"},
        ]
        for payload in payloads:
            with self.subTest(payload=payload):
                self.assertEqual(self.api("POST", "/api/admin/users", payload)[0], 400)
        self.assertEqual(self.db_rows("SELECT * FROM admin_users WHERE email = ?", (OTHER,)), [])
        self.assertEqual(self.db_rows("SELECT * FROM admin_audit"), [])
        self.assertEqual(self.api("POST", "/api/admin/users", {"email": OTHER})[0], 201)
        self.assertEqual(self.api("POST", "/api/admin/users", {"email": OTHER})[0], 409)
        self.assertEqual(self.api("PUT", self.user_path("unknown@example.com"), {})[0], 404)
        self.assertIsNone(self.api("PUT", self.user_path(OTHER), {"monthly_limit": None})[1]["user"]["monthly_limit"])

    def test_user_search_pagination_video_counts_and_unlimited_defaults(self):
        admin.save_user(ADMIN, {"email": OTHER, "display_name": "literal_100%"})
        store.create_video("一", owner=OTHER)
        store.create_video("二", owner=OTHER)
        store.create_video("別人的", owner=OWNER)
        query = urllib.parse.urlencode({"q": "_100%", "limit": 1})
        status, result = self.api("GET", "/api/admin/users?" + query)
        self.assertEqual(status, 200)
        self.assertEqual((result["total"], len(result["items"])), (1, 1))
        user = result["items"][0]
        self.assertEqual((user["email"], user["video_count"], user["month_used"]), (OTHER, 2, 0))
        self.assertIsNone(user["monthly_limit"])
        self.assertEqual(self.api("GET", "/api/admin/users?" + query + "&offset=1")[1]["items"], [])


class AdminAdmissionStoreTests(AdminStoreTestCase):
    def test_google_login_admits_a_database_user_and_records_login(self):
        admin.save_user(ADMIN, {"email": OTHER})
        token_response = mock.MagicMock()
        token_response.__enter__.return_value.read.return_value = json.dumps({"access_token": "google-token"}).encode()
        identity_response = mock.MagicMock()
        identity_response.__enter__.return_value.read.return_value = json.dumps({
            "email": OTHER.upper(), "email_verified": True, "sub": "verified-google-subject",
        }).encode()
        with mock.patch.object(auth.urllib.request, "urlopen", side_effect=[token_response, identity_response]) as request:
            cookie = auth.exchange_code("authorization-code")
        self.assertEqual(auth.read_session(cookie)["email"], OTHER)
        self.assertEqual(request.call_count, 2)
        self.assertTrue(self.db_rows("SELECT last_login_at FROM admin_users WHERE email = ?", (OTHER,))[0]["last_login_at"])

    def test_database_admission_does_not_bypass_google_identity_verification(self):
        admin.save_user(ADMIN, {"email": OTHER})

        def exchange_identity(identity):
            responses = []
            for body in ({"access_token": "google-token"}, identity):
                response = mock.MagicMock()
                response.__enter__.return_value.read.return_value = json.dumps(body).encode()
                responses.append(response)
            with mock.patch.object(auth.urllib.request, "urlopen", side_effect=responses):
                return auth.exchange_code("authorization-code")

        for identity in (({"email": OTHER, "email_verified": False, "sub": "subject"}),
                         ({"email": OTHER, "email_verified": True})):
            with self.subTest(identity=identity), self.assertRaises(ValueError):
                exchange_identity(identity)

        membership.update_settings(ADMIN, {"registration_open": False, "guest_monthly_limit": 10})
        unknown = {"email": "unknown@example.com", "email_verified": True, "sub": "subject"}
        with self.assertRaises(PermissionError):
            exchange_identity(unknown)

        membership.update_settings(ADMIN, {"registration_open": True, "guest_monthly_limit": 10})
        cookie = exchange_identity(unknown)
        self.assertEqual(auth.read_session(cookie)["email"], "unknown@example.com")
        self.assertEqual(membership.role("unknown@example.com"), "guest")
        self.assertIsNone(self.db_rows("SELECT last_login_at FROM admin_users WHERE email = ?", (OTHER,))[0]["last_login_at"])

    def test_removed_environment_admission_does_not_become_a_database_grant(self):
        admin.sync_users()
        self.assertTrue(admin.account_allowed(OWNER, {OWNER}))
        with mock.patch.dict(os.environ, {"VIDORA_AUTH_ALLOWED_EMAILS": ""}):
            self.assertFalse(admin.account_allowed(OWNER, auth.allowed_emails()))
        admin.save_user(ADMIN, {"email": OTHER})
        self.assertTrue(admin.account_allowed(OTHER, ()))


class AdminKeyTests(AdminStoreTestCase):
    def test_aes_gcm_ciphertext_is_authenticated_and_public_records_never_contain_the_secret(self):
        from cryptography.hazmat.primitives.ciphers.aead import AESGCM
        secret = "provider-key-not-to-be-exposed-0123456789"
        key = self.make_key(secret=secret)
        stored = self.db_rows("SELECT * FROM ai_keys WHERE id = ?", (key["id"],))[0]
        self.assertNotIn(secret, json.dumps(stored))
        self.assertNotIn(secret.encode(), store.DB_PATH.read_bytes())
        packed = base64.urlsafe_b64decode(stored["ciphertext"])
        clear = AESGCM(MASTER_BYTES).decrypt(packed[:12], packed[12:], key["id"].encode()).decode()
        self.assertEqual(clear, secret)
        self.assertEqual(key["fingerprint"], hashlib.sha256(secret.encode()).hexdigest()[:16])
        self.assertNotIn("ciphertext", key)
        for result in (key, admin.list_keys({}), admin.list_records("audit", {})):
            self.assertNotIn(secret, json.dumps(result))
        self.assertEqual(admin._key_value(key["id"]), secret)

    def test_rotation_changes_fingerprint_and_ciphertext_while_metadata_updates_preserve_secret(self):
        key = self.make_key(secret="old-provider-key-0123456789")
        original = self.db_rows("SELECT ciphertext FROM ai_keys WHERE id = ?", (key["id"],))[0]["ciphertext"]
        renamed = admin.save_key(ADMIN, {"name": "重新命名", "secret": ""}, key["id"])
        self.assertEqual(renamed["fingerprint"], key["fingerprint"])
        self.assertEqual(self.db_rows("SELECT ciphertext FROM ai_keys WHERE id = ?", (key["id"],))[0]["ciphertext"], original)
        rotated = admin.save_key(ADMIN, {"secret": "new-provider-key-0123456789"}, key["id"])
        self.assertNotEqual(rotated["fingerprint"], key["fingerprint"])
        self.assertNotEqual(self.db_rows("SELECT ciphertext FROM ai_keys WHERE id = ?", (key["id"],))[0]["ciphertext"], original)
        self.assertEqual(admin._key_value(key["id"]), "new-provider-key-0123456789")
        details = [json.loads(row["detail"]) for row in self.db_rows("SELECT detail FROM admin_audit WHERE action = 'key.update'")]
        self.assertEqual([detail["rotated"] for detail in details], [False, True])

    def test_disabled_keys_are_not_used_and_reenabling_restores_the_binding(self):
        key = self.make_key()
        self.make_service(key_id=key["id"])
        self.assertTrue(ai.has_api_key())
        admin.save_key(ADMIN, {"enabled": False}, key["id"])
        self.assertEqual(ai.chat_provider()["api_key"], "")
        self.assertFalse(ai.has_api_key())
        self.assertFalse(next(item for item in admin.list_services({})["items"] if item["source"] == "database")["effective"])
        admin.save_key(ADMIN, {"enabled": True}, key["id"])
        self.assertTrue(ai.has_api_key())

    def test_missing_malformed_and_wrong_master_keys_fail_closed_without_losing_ciphertext(self):
        key = self.make_key()
        self.make_service(key_id=key["id"])
        original = self.db_rows("SELECT ciphertext FROM ai_keys WHERE id = ?", (key["id"],))[0]["ciphertext"]
        invalid = ("", "not-base64!", base64.urlsafe_b64encode(b"too-short").decode(),
                   base64.urlsafe_b64encode(b"x" * 32).decode())
        for master in invalid:
            with self.subTest(master=master), mock.patch.dict(os.environ, {"VIDORA_KEY_ENCRYPTION_KEY": master}):
                self.assert_admin_error(503, admin.managed_provider, "chat")
                self.assertFalse(ai.has_api_key())
                self.assertEqual(admin.list_keys({})["total"], 3)
                service = next(item for item in admin.list_services({})["items"] if item["source"] == "database")
                self.assertFalse(service["key_available"])
                self.assertFalse(service["effective"])
                if master != invalid[-1]:
                    self.assert_admin_error(503, self.make_key, name="不能建立")
        self.assertEqual(self.db_rows("SELECT ciphertext FROM ai_keys WHERE id = ?", (key["id"],))[0]["ciphertext"], original)
        self.assertTrue(ai.has_api_key())

    def test_unpadded_urlsafe_master_key_can_read_and_write_padded_key_ciphertexts(self):
        key = self.make_key(secret="padded-master-secret-0123456789")
        with mock.patch.dict(os.environ, {"VIDORA_KEY_ENCRYPTION_KEY": MASTER_KEY.rstrip("=")}):
            self.assertEqual(admin._key_value(key["id"]), "padded-master-secret-0123456789")
            second = self.make_key(name="unpadded", secret="unpadded-master-secret-0123456789")
        self.assertEqual(admin._key_value(second["id"]), "unpadded-master-secret-0123456789")

    def test_tampering_with_ciphertext_or_its_key_identity_is_rejected(self):
        key = self.make_key()
        original = self.db_rows("SELECT ciphertext FROM ai_keys WHERE id = ?", (key["id"],))[0]["ciphertext"]
        packed = bytearray(base64.urlsafe_b64decode(original))
        packed[-1] ^= 1
        self.assert_admin_error(503, admin._decrypt, base64.urlsafe_b64encode(packed).decode(), key["id"])
        self.assert_admin_error(503, admin._decrypt, original, str(uuid.uuid4()))

    def test_referenced_keys_cannot_be_deleted_and_environment_keys_are_readonly(self):
        key = self.make_key()
        service = self.make_service(key_id=key["id"])
        self.assert_admin_error(409, admin.delete_key, ADMIN, key["id"])
        for key_id in ("environment:chat", "environment:transcription"):
            self.assert_admin_error(409, admin.delete_key, ADMIN, key_id)
            self.assert_admin_error(409, admin.save_key, ADMIN, {"secret": "replacement"}, key_id)
        environment = [item for item in admin.list_keys({})["items"] if item["source"] == "environment"]
        self.assertTrue(all(item["read_only"] for item in environment))
        admin.delete_service(ADMIN, service["id"])
        self.assertEqual(admin.delete_key(ADMIN, key["id"]), {"deleted": True})
        self.assert_admin_error(404, admin.delete_key, ADMIN, key["id"])

    def test_invalid_key_inputs_do_not_leave_rows_or_audit_entries(self):
        for payload in ({"name": "missing secret"}, {"name": "", "secret": "key"},
                        {"name": "key", "secret": None}, {"name": "key", "secret": "line\nbreak"},
                        {"name": "key", "secret": "x" * 4097}, {"name": "key", "secret": "value", "enabled": 1}):
            with self.subTest(payload=payload):
                self.assert_admin_error(400, admin.save_key, ADMIN, payload)
        self.assertEqual(self.db_rows("SELECT * FROM ai_keys"), [])
        self.assertEqual(self.db_rows("SELECT * FROM admin_audit"), [])


class AdminServiceTests(AdminStoreTestCase):
    def test_default_switching_is_atomic_per_kind_and_does_not_change_transcription(self):
        first = self.make_service(name="first")
        second = self.make_service(name="second", model="second-model")
        speech = self.make_service(name="speech", kind="transcription", key_id="environment:transcription")
        self.assertEqual(ai.chat_provider()["service_id"], first["id"])
        admin.save_service(ADMIN, {"is_default": True}, second["id"])
        self.assertEqual(ai.chat_provider()["service_id"], second["id"])
        self.assertEqual(ai.chat_provider()["model"], "second-model")
        self.assertEqual(ai.transcription_provider()["service_id"], speech["id"])
        defaults = self.db_rows("SELECT kind, COUNT(*) AS n FROM ai_services WHERE is_default = 1 GROUP BY kind ORDER BY kind")
        self.assertEqual(defaults, [{"kind": "chat", "n": 1}, {"kind": "transcription", "n": 1}])

    def test_disabled_default_never_falls_back_to_another_service_or_environment(self):
        first = self.make_service(name="disabled default")
        self.make_service(name="available alternative")
        admin.save_service(ADMIN, {"enabled": False}, first["id"])
        provider = ai.chat_provider()
        self.assertEqual(provider["service_id"], first["id"])
        self.assertEqual(provider["api_key"], "")
        self.assertFalse(ai.has_api_key())
        self.assertTrue(ai.has_transcription_key())
        effective = [item for item in admin.list_services({})["items"] if item["kind"] == "chat" and item["effective"]]
        self.assertEqual(effective, [])

    def test_a_kind_with_custom_rows_but_no_default_fails_closed(self):
        service = self.make_service(is_default=False)
        self.assertEqual(ai.chat_provider()["service_id"], service["id"])
        self.assertFalse(ai.has_api_key())
        self.assertTrue(ai.has_transcription_key())
        admin.delete_service(ADMIN, service["id"])
        self.assertEqual(ai.chat_provider(), ai.environment_chat_provider())
        self.assertTrue(ai.has_api_key())

    def test_environment_fallback_is_independent_by_kind_and_legacy_settings_still_work(self):
        self.assertEqual(ai.chat_provider(), ai.environment_chat_provider())
        self.assertEqual(ai.transcription_provider(), ai.environment_transcription_provider())
        key = self.make_key(secret="managed-chat-key-0123456789")
        self.make_service(key_id=key["id"])
        self.assertEqual(ai.transcription_provider()["api_key"], PROVIDER_ENV["VIDORA_TRANSCRIPTION_API_KEY"])
        self.assertNotEqual(ai.chat_provider()["api_key"], ai.transcription_provider()["api_key"])
        with store.connect() as db:
            db.execute("DELETE FROM ai_services")
        overrides = {name: "" for name in PROVIDER_ENV if name.startswith("VIDORA_")}
        with mock.patch.dict(os.environ, overrides):
            self.assertEqual(ai.chat_provider(), {"api_key": "legacy-test-key", "base_url": "https://legacy.example/v1", "model": ai.DEFAULT_CHAT_MODEL})
            self.assertEqual(ai.transcription_provider(), {"api_key": "legacy-test-key", "base_url": "https://legacy.example/v1", "model": ai.DEFAULT_TRANSCRIPTION_MODEL})

    def test_legacy_gemini_endpoint_keeps_compatible_chat_and_native_speech_models(self):
        overrides = {name: "" for name in PROVIDER_ENV if name.startswith("VIDORA_")}
        overrides["OPENAI_BASE_URL"] = "https://generativelanguage.googleapis.com/v1beta"
        with mock.patch.dict(os.environ, overrides):
            self.assertEqual(ai.chat_provider()["base_url"], "https://generativelanguage.googleapis.com/v1beta/openai")
            self.assertEqual(ai.chat_provider()["model"], ai.GEMINI_CHAT_MODEL)
            self.assertEqual(ai.transcription_provider()["model"], ai.GEMINI_TRANSCRIPTION_MODEL)

    def test_service_validation_rejects_unsafe_or_invalid_configuration(self):
        changes = [
            {"base_url": "http://plain.example/v1"}, {"base_url": "https://user:password@example.com/v1"},
            {"base_url": "https://example.com/v1?key=value"}, {"base_url": "https://example.com/v1#fragment"},
            {"base_url": "https:///v1"}, {"base_url": "https://example.com:0/v1"},
            {"base_url": "https://example.com:not-a-port/v1"},
            {"base_url": "http://127.0.0.1:8317/v1?key=secret"},
            {"base_url": "http://127.0.0.1.evil.com/v1"}, {"base_url": "http://0177.0.0.1:8317/v1"},
            {"base_url": "http://%31%32%37.0.0.1:8317/v1"},
            {"base_url": "http://127.0.0.1\\@evil.com:8317/v1"},
            {"base_url": "https://ho st/v1"}, {"kind": "embedding"},
            {"key_id": "missing-key"}, {"model": ""}, {"enabled": "false"}, {"is_default": 1},
        ]
        for change in changes:
            with self.subTest(change=change):
                self.assert_admin_error(400, self.make_service, **change)
        self.assertEqual(self.db_rows("SELECT * FROM ai_services"), [])
        self.assertEqual(self.db_rows("SELECT * FROM admin_audit"), [])
        service = self.make_service()
        self.assert_admin_error(400, admin.save_service, ADMIN, {"kind": "transcription"}, service["id"])
        self.assert_admin_error(404, admin.save_service, ADMIN, {}, "unknown")
        self.assert_admin_error(404, admin.delete_service, ADMIN, "unknown")

    def test_service_validation_allows_http_for_loopback_private_networks_and_host_gateway(self):
        endpoints = (
            "http://127.0.0.1:8317/v1",
            "http://localhost:8317/v1",
            "http://api.localhost:8317/v1",
            "http://[::1]:8317/v1",
            "http://[::1]/v1",
            "http://[::ffff:127.0.0.1]:8317/v1",
            "http://host.docker.internal:8317/v1",
            "http://10.0.0.5:8317/v1",
            "http://172.31.255.255:8317/v1",
            "http://192.168.1.1:8317/v1",
            "http://100.110.146.34:8317/v1",
        )
        for endpoint in endpoints:
            with self.subTest(endpoint=endpoint):
                self.assertEqual(admin._base_url(endpoint), endpoint)
        self.make_service(base_url="http://127.0.0.1:8317/v1")
        self.assertEqual(self.db_rows("SELECT base_url FROM ai_services")[0]["base_url"], "http://127.0.0.1:8317/v1")

    def test_environment_services_are_visible_but_not_editable_or_deletable(self):
        items = admin.list_services({})["items"]
        self.assertEqual({item["id"] for item in items}, {"env-chat", "env-transcription"})
        self.assertTrue(all(item["read_only"] and item["effective"] for item in items))
        for service_id in ("env-chat", "env-transcription"):
            self.assert_admin_error(409, admin.save_service, ADMIN, {"name": "replacement"}, service_id)
            self.assert_admin_error(409, admin.delete_service, ADMIN, service_id)

    def test_connectivity_test_reads_models_then_sends_a_say_hi_inference(self):
        service = self.make_service()
        response = mock.MagicMock()
        response.__enter__.return_value.status = 200
        response.__enter__.return_value.read.return_value = b'{"data": [{"id": "test-model"}]}'
        opener = mock.Mock()
        opener.open.return_value = response
        with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener) as build, \
                mock.patch.object(ai, "complete", return_value="HI") as complete:
            result = admin.test_service(ADMIN, service["id"])
        self.assertTrue(result["ok"])
        self.assertEqual(result["reply"], "HI")
        self.assertGreaterEqual(result["latency_ms"], 0)
        request = opener.open.call_args.args[0]
        self.assertEqual(request.get_method(), "GET")
        self.assertEqual(request.full_url, "https://managed.example/v1/models")
        self.assertIsNone(request.data)
        self.assertEqual(request.get_header("Authorization"), "Bearer " + PROVIDER_ENV["VIDORA_CHAT_API_KEY"])
        self.assertEqual(opener.open.call_args.kwargs, {"timeout": 15})
        redirect_handler = build.call_args.args[0]
        if isinstance(redirect_handler, type):
            redirect_handler = redirect_handler()
        self.assertIsInstance(redirect_handler, admin._NoRedirect)
        self.assertIsNone(redirect_handler.redirect_request(request, None, 302, "Found", {}, "https://foreign.example"))
        self.assertEqual(complete.call_args.args[0], [{"role": "user", "content": "SAY HI"}])
        provider = complete.call_args.kwargs["provider"]
        self.assertEqual(provider["base_url"], "https://managed.example/v1")
        self.assertEqual(provider["model"], "managed-model")
        self.assertEqual(provider["api_key"], PROVIDER_ENV["VIDORA_CHAT_API_KEY"])
        self.assertEqual(provider["service_id"], service["id"])
        self.assertEqual(provider["service_name"], "測試服務")
        self.assertEqual(self.db_rows("SELECT action, detail FROM admin_audit WHERE action = 'service.test'"),
                         [{"action": "service.test", "detail": "reply_chars=2"}])

    def test_transcription_model_test_uses_selected_provider_and_returns_only_a_summary(self):
        service = self.make_service(kind="transcription", key_id="environment:transcription")
        audio = self.data_dir / "sample.wav"
        audio.write_bytes(b"sample audio")
        transcript = {"text": "private transcript", "segments": [{"text": "private transcript"}]}
        with mock.patch.object(ai, "transcribe_audio", return_value=transcript) as transcribe:
            result = admin.test_transcription(ADMIN, service["id"], str(audio))
        self.assertTrue(result["ok"])
        self.assertEqual(result["character_count"], len("private transcript"))
        self.assertEqual(result["segment_count"], 1)
        self.assertNotIn("private transcript", json.dumps(result))
        self.assertNotIn(PROVIDER_ENV["VIDORA_TRANSCRIPTION_API_KEY"], json.dumps(result))
        self.assertEqual(transcribe.call_args.args[0], str(audio))
        self.assertEqual(transcribe.call_args.kwargs["provider"]["model"], "managed-model")
        self.assertEqual(transcribe.call_args.kwargs["provider"]["api_key"], PROVIDER_ENV["VIDORA_TRANSCRIPTION_API_KEY"])
        self.assertEqual(self.db_rows("SELECT action, detail FROM admin_audit WHERE action = 'service.transcription_test'"),
                         [{"action": "service.transcription_test", "detail": "characters=18 segments=1"}])

    def test_transcription_test_explains_live_websocket_failures(self):
        self.assertIn("WebSocket", admin._transcription_test_error(
            RuntimeError("無法連線 Gemini Live 轉錄服務：connection refused")))
        rejected = admin._transcription_test_error(RuntimeError(
            "Gemini Live 轉錄連線失敗（HTTP 403）；供應商回應內容未保存。" + ai.AUTH_FAILURE_HINT))
        self.assertIn("HTTP 403", rejected)
        self.assertIn(ai.AUTH_FAILURE_HINT, rejected)

    def test_service_protocol_defaults_to_auto_and_is_persisted_audited_and_kept_on_update(self):
        default = self.make_service(name="default protocol")
        self.assertEqual(self.listed_protocols()[default["id"]], "auto")
        service = self.make_service(name="compatible", protocol="openai_compatible")
        self.assertEqual(self.listed_protocols()[service["id"]], "openai_compatible")
        self.assertEqual(self.db_rows("SELECT protocol FROM ai_services WHERE id = ?", (service["id"],)), [{"protocol": "openai_compatible"}])
        admin.save_service(ADMIN, {"name": "renamed"}, service["id"])
        self.assertEqual(self.listed_protocols()[service["id"]], "openai_compatible")
        admin.save_service(ADMIN, {"protocol": "gemini"}, service["id"])
        self.assertEqual(self.listed_protocols()[service["id"]], "gemini")
        details = [json.loads(row["detail"]) for row in self.db_rows("SELECT detail FROM admin_audit WHERE target = ? ORDER BY created_at, id", (service["id"],))]
        self.assertEqual([detail["protocol"] for detail in details], ["openai_compatible", "openai_compatible", "gemini"])

    def test_service_protocol_rejects_unknown_values_without_writing_anything(self):
        for value in ("grpc", "", "GEMINI-NATIVE", 1, None, ["gemini"]):
            with self.subTest(value=value):
                error = self.assert_admin_error(400, self.make_service, protocol=value)
                self.assertEqual(str(error), "API 格式不正確。")
        service = self.make_service(name="valid", protocol="openai")
        self.assert_admin_error(400, admin.save_service, ADMIN, {"protocol": "grpc"}, service["id"])
        self.assertEqual(self.db_rows("SELECT protocol FROM ai_services"), [{"protocol": "openai"}])
        self.assertEqual(len(self.db_rows("SELECT id FROM admin_audit")), 1)

    def test_managed_protocol_overrides_host_detection_for_chat_and_transcription(self):
        cases = {
            "gemini": "https://managed.example/v1/openai",
            "openai": "https://managed.example/v1",
            "openai_compatible": "https://managed.example/v1",
            "auto": "https://managed.example/v1",
        }
        for protocol, expected in cases.items():
            with self.subTest(protocol=protocol):
                with store.connect() as db:
                    db.execute("DELETE FROM ai_services")
                self.make_service(protocol=protocol)
                self.make_service(kind="transcription", key_id="environment:transcription", protocol=protocol)
                provider = ai.chat_provider()
                self.assertEqual(provider["protocol"], protocol)
                self.assertEqual(provider["base_url"], expected)
                speech = ai.transcription_provider()
                self.assertEqual(speech["protocol"], protocol)
                self.assertEqual(speech["base_url"], "https://managed.example/v1")

    def test_gemini_host_with_openai_compatible_protocol_keeps_openai_base_url(self):
        service = self.make_service(base_url="https://generativelanguage.googleapis.com/v1beta", protocol="openai_compatible")
        self.assertEqual(self.listed_protocols()[service["id"]], "openai_compatible")
        self.assertEqual(ai.chat_provider()["base_url"], "https://generativelanguage.googleapis.com/v1beta")

    def test_environment_services_expose_their_protocol(self):
        items = {item["id"]: item for item in admin.list_services({})["items"]}
        self.assertEqual(items["env-chat"]["protocol"], "auto")
        self.assertEqual(items["env-transcription"]["protocol"], "auto")
        with mock.patch.dict(os.environ, {"VIDORA_CHAT_PROTOCOL": "gemini", "VIDORA_TRANSCRIPTION_PROTOCOL": "openai_compatible"}):
            items = {item["id"]: item for item in admin.list_services({})["items"]}
        self.assertEqual(items["env-chat"]["protocol"], "gemini")
        self.assertEqual(items["env-transcription"]["protocol"], "openai_compatible")

    def _run_connectivity_test(self, service_id):
        response = mock.MagicMock()
        response.__enter__.return_value.status = 200
        response.__enter__.return_value.read.return_value = b'{"models": []}'
        opener = mock.Mock()
        opener.open.return_value = response
        with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener), \
                mock.patch.object(ai, "complete", return_value="HI"):
            result = admin.test_service(ADMIN, service_id)
        self.assertTrue(result["ok"])
        return opener.open.call_args.args[0]

    def test_connectivity_test_uses_native_gemini_models_and_key_header_for_gemini_protocol(self):
        service = self.make_service(base_url="https://proxy.example/v1beta", protocol="gemini")
        request = self._run_connectivity_test(service["id"])
        self.assertEqual(request.get_method(), "GET")
        self.assertEqual(request.full_url, "https://proxy.example/v1beta/models")
        self.assertEqual(request.get_header("X-goog-api-key"), PROVIDER_ENV["VIDORA_CHAT_API_KEY"])
        self.assertIsNone(request.get_header("Authorization"))

    def test_connectivity_test_uses_bearer_auth_for_openai_compatible_protocol_on_gemini_host(self):
        service = self.make_service(base_url="https://generativelanguage.googleapis.com/v1beta", protocol="openai_compatible")
        request = self._run_connectivity_test(service["id"])
        self.assertEqual(request.full_url, "https://generativelanguage.googleapis.com/v1beta/models")
        self.assertEqual(request.get_header("Authorization"), "Bearer " + PROVIDER_ENV["VIDORA_CHAT_API_KEY"])
        self.assertIsNone(request.get_header("X-goog-api-key"))

    def test_connectivity_test_points_loopback_services_at_the_docker_host(self):
        service = self.make_service(base_url="http://127.0.0.1:8317/v1")
        with mock.patch.object(ai, "_in_container", return_value=True):
            request = self._run_connectivity_test(service["id"])
        self.assertEqual(request.full_url, "http://host.docker.internal:8317/v1/models")

    def test_environment_connectivity_test_points_loopback_services_at_the_docker_host(self):
        with mock.patch.dict(os.environ, {"VIDORA_CHAT_BASE_URL": "http://127.0.0.1:8317/v1"}), \
                mock.patch.object(ai, "_in_container", return_value=True):
            request = self._run_connectivity_test("env-chat")
        self.assertEqual(request.full_url, "http://host.docker.internal:8317/v1/models")

    def test_models_test_reports_the_status_without_the_provider_body(self):
        service = self.make_service()
        unauthorized = urllib.error.HTTPError(
            "https://managed.example/v1/models", 401, "Unauthorized", {}, io.BytesIO(b"secret body"))
        opener = mock.Mock()
        opener.open.side_effect = unauthorized
        with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener):
            failure = self.assert_admin_error(502, admin.test_service, ADMIN, service["id"])
        self.assertIn("401", str(failure))
        self.assertIn(ai.AUTH_FAILURE_HINT, str(failure))
        self.assertNotIn("secret body", str(failure))

    def test_gemini_models_400_suggests_a_matching_api_key_without_exposing_the_body(self):
        service = self.make_service(
            base_url="https://generativelanguage.googleapis.com/v1beta", protocol="auto")
        opener = mock.Mock()
        opener.open.side_effect = urllib.error.HTTPError(
            "https://generativelanguage.googleapis.com/v1beta/models", 400, "Bad Request", {},
            io.BytesIO(b"private provider response"))
        with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener):
            error = self.assert_admin_error(502, admin.test_service, ADMIN, service["id"])
        self.assertIn("Google Gemini", str(error))
        self.assertIn("Gemini API 金鑰", str(error))
        self.assertNotIn("private provider response", str(error))

    def test_models_test_reports_sanitized_network_failures_and_audits_them(self):
        service = self.make_service()
        opener = mock.Mock()
        opener.open.side_effect = urllib.error.URLError("private response with credentials")
        with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener):
            error = self.assert_admin_error(502, admin.test_service, ADMIN, service["id"])
        self.assertNotIn("private response", str(error))
        self.assertEqual(self.db_rows("SELECT action FROM admin_audit WHERE action = 'service.test_failed'"), [{"action": "service.test_failed"}])
        self.assertEqual(self.db_rows("SELECT * FROM ai_monthly_usage"), [])

    def test_models_test_rejects_oversized_responses_missing_keys_and_unknown_services(self):
        service = self.make_service()
        response = mock.MagicMock()
        response.__enter__.return_value.status = 200
        response.__enter__.return_value.read.return_value = b"x" * 1_048_577
        opener = mock.Mock()
        opener.open.return_value = response
        with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener):
            self.assert_admin_error(502, admin.test_service, ADMIN, service["id"])
        response.__enter__.return_value.read.assert_called_once_with(1_048_577)
        key = self.make_key()
        admin.save_key(ADMIN, {"enabled": False}, key["id"])
        disabled = self.make_service(name="missing key", key_id=key["id"])
        self.assert_admin_error(409, admin.test_service, ADMIN, disabled["id"])
        self.assert_admin_error(404, admin.test_service, ADMIN, "unknown")
        self.assert_admin_error(404, admin.test_service, ADMIN, "env-unknown")

    def test_connectivity_test_records_the_say_hi_inference_in_usage_and_quota(self):
        service = self.make_service()
        opener = _model_catalogue_opener({"data": [{"id": "managed-model"}]})
        inference = json.dumps({
            "choices": [{"message": {"content": "HI"}}],
            "usage": {"prompt_tokens": 4, "completion_tokens": 1},
        }).encode("utf-8")
        with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener), \
                mock.patch.object(ai, "_open", return_value=({}, inference)):
            result = admin.test_service(ADMIN, service["id"])
        self.assertEqual(result["reply"], "HI")
        self.assertEqual(
            self.db_rows("SELECT owner, kind, model, operation, status, input_tokens, output_tokens FROM ai_usage"),
            [{"owner": ADMIN, "kind": "chat", "model": "managed-model",
              "operation": "管理員對話模型測試", "status": "success",
              "input_tokens": 4, "output_tokens": 1}],
        )
        self.assertEqual(self.db_rows("SELECT requests FROM ai_monthly_usage"), [{"requests": 1}])

    def test_connectivity_test_reports_sanitized_inference_failures(self):
        service = self.make_service()
        opener = _model_catalogue_opener({"data": []})
        failure = RuntimeError("AI 服務回應 401；供應商回應內容未保存。" + ai.AUTH_FAILURE_HINT)
        with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener), \
                mock.patch.object(ai, "complete", side_effect=failure):
            error = self.assert_admin_error(502, admin.test_service, ADMIN, service["id"])
        self.assertIn("AI 服務回應 401", str(error))
        self.assertIn(ai.AUTH_FAILURE_HINT, str(error))
        self.assertEqual(
            self.db_rows("SELECT action, detail FROM admin_audit WHERE action = 'service.test_failed'"),
            [{"action": "service.test_failed", "detail": "stage=inference"}],
        )

    def test_connectivity_test_hides_an_unreadable_inference_reply(self):
        service = self.make_service()
        opener = _model_catalogue_opener({"data": []})
        with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener), \
                mock.patch.object(ai, "complete", side_effect=KeyError("private provider payload")):
            error = self.assert_admin_error(502, admin.test_service, ADMIN, service["id"])
        self.assertIn("未保存提示詞或供應商回應內容", str(error))
        self.assertNotIn("private provider payload", str(error))

    def test_connectivity_test_rejects_an_empty_inference_reply(self):
        service = self.make_service()
        opener = _model_catalogue_opener({"data": []})
        with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener), \
                mock.patch.object(ai, "complete", return_value="   "):
            error = self.assert_admin_error(502, admin.test_service, ADMIN, service["id"])
        self.assertIn("未取得模型回覆", str(error))
        self.assertEqual(
            self.db_rows("SELECT action, detail FROM admin_audit WHERE action = 'service.test_failed'"),
            [{"action": "service.test_failed", "detail": "stage=inference"}],
        )

    def test_connectivity_test_for_transcription_skips_the_chat_inference(self):
        service = self.make_service(kind="transcription", key_id="environment:transcription")
        opener = _model_catalogue_opener({"data": []})
        with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener), \
                mock.patch.object(ai, "complete") as complete:
            result = admin.test_service(ADMIN, service["id"])
        self.assertTrue(result["ok"])
        self.assertNotIn("reply", result)
        complete.assert_not_called()
        self.assertIn("測試轉錄", result["message"])

    def test_model_catalogue_reads_saved_openai_models_and_audits_without_the_secret(self):
        secret = "catalogue-secret-0123456789"
        key = self.make_key(secret=secret)
        opener = _model_catalogue_opener({"data": [
            {"id": "gpt-6-luna"}, {"id": "gpt-6-astra", "display_name": "Astra"}, {"id": "gpt-6-astra"},
        ]})
        with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener) as build:
            result = admin.list_models(ADMIN, {
                "base_url": "https://managed.example/v1", "protocol": "auto", "kind": "chat",
                "key_id": key["id"],
            })
        request = opener.open.call_args.args[0]
        self.assertEqual(request.get_method(), "GET")
        self.assertEqual(request.full_url, "https://managed.example/v1/models")
        self.assertEqual(request.get_header("Authorization"), "Bearer " + secret)
        self.assertIsNone(request.get_header("X-goog-api-key"))
        self.assertEqual(opener.open.call_args.kwargs, {"timeout": 15})
        redirect_handler = build.call_args.args[0]
        if isinstance(redirect_handler, type):
            redirect_handler = redirect_handler()
        self.assertIsInstance(redirect_handler, admin._NoRedirect)
        self.assertEqual(result["kind"], "chat")
        self.assertEqual([model["id"] for model in result["models"]], ["gpt-6-astra", "gpt-6-luna"])
        self.assertEqual(result["models"][0]["label"], "Astra")
        self.assertEqual(result["other"], [])
        self.assertEqual((result["total"], result["other_total"], result["filtered"]), (2, 0, 0))
        self.assertFalse(result["truncated"])
        self.assertGreaterEqual(result["latency_ms"], 0)
        audit = self.db_rows("SELECT target, detail FROM admin_audit WHERE action = 'service.models'")
        self.assertEqual(audit[0]["target"], key["id"])
        detail = json.loads(audit[0]["detail"])
        self.assertEqual((detail["kind"], detail["count"], detail["other"], detail["filtered"]), ("chat", 2, 0, 0))
        self.assertNotIn(secret, json.dumps(audit))

    def test_model_catalogue_filters_known_roles_by_service_kind_and_keeps_unknown_models(self):
        body = {"data": [
            {"id": "gpt-6-astra"},
            {"id": "gpt-transcribe"},
            {"id": "gemini-3.5-transcribe"},
            {"id": "gemini-3.8-flash"},
            {"id": "gemini-3.5-transcribe-live"},
            {"id": "gemini-3.8-flash-tts"},
            {"id": "text-embedding-3-large"},
            {"id": "gpt-image-1"},
            {"id": "custom-internal-model"},
        ]}
        for kind, expected, other_expected, filtered in (
            ("chat", ["gemini-3.8-flash", "gpt-6-astra"], ["custom-internal-model"], 6),
            ("transcription", ["gemini-3.5-transcribe", "gemini-3.5-transcribe-live", "gpt-transcribe"],
             ["custom-internal-model"], 5),
        ):
            with self.subTest(kind=kind):
                opener = _model_catalogue_opener(body)
                with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener):
                    result = admin.list_models(ADMIN, {
                        "base_url": "https://managed.example/v1", "kind": kind,
                        "key_id": "environment:chat",
                    })
                self.assertEqual(result["kind"], kind)
                self.assertEqual([model["id"] for model in result["models"]], expected)
                self.assertEqual([model["id"] for model in result["other"]], other_expected)
                self.assertEqual((result["total"], result["other_total"], result["filtered"]),
                                 (len(expected), 1, filtered))

    def test_model_catalogue_reads_native_gemini_models_with_a_temporary_key(self):
        secret = "temporary-gemini-key-0123456789"
        opener = _model_catalogue_opener({"models": [
            {"name": "models/gemini-3.5-transcribe", "displayName": "Gemini 3.5 Transcribe",
             "supportedGenerationMethods": ["generateContent"]},
            {"name": "models/gemini-3.8-flash", "displayName": "Gemini 3.8 Flash",
             "supportedGenerationMethods": ["generateContent"]},
            {"name": "models/embedding-001", "displayName": "Embedding 001",
             "supportedGenerationMethods": ["embedContent"]},
        ]})
        with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener):
            result = admin.list_models(ADMIN, {
                "base_url": "https://proxy.example/v1beta", "protocol": "gemini", "kind": "transcription",
                "secret": secret,
            })
        request = opener.open.call_args.args[0]
        self.assertEqual(request.full_url, "https://proxy.example/v1beta/models")
        self.assertEqual(request.get_header("X-goog-api-key"), secret)
        self.assertIsNone(request.get_header("Authorization"))
        self.assertEqual([model["id"] for model in result["models"]], ["gemini-3.5-transcribe"])
        self.assertEqual(result["models"][0]["label"], "Gemini 3.5 Transcribe")
        self.assertEqual(result["models"][0]["methods"], ["generateContent"])
        self.assertEqual(result["other"], [])
        self.assertEqual((result["total"], result["filtered"]), (1, 2))
        self.assertEqual(self.db_rows("SELECT COUNT(*) AS n FROM ai_keys")[0]["n"], 0)
        audit = self.db_rows("SELECT target, detail FROM admin_audit")
        self.assertEqual(audit[0]["target"], "https://proxy.example/v1beta")
        detail = json.loads(audit[0]["detail"])
        self.assertTrue(detail["temporary_key"])
        self.assertEqual((detail["kind"], detail["count"], detail["other"], detail["filtered"]),
                         ("transcription", 1, 0, 2))
        for row in audit:
            self.assertNotIn(secret, json.dumps(row))

    def test_model_catalogue_deduplicates_sorts_and_caps_the_response(self):
        entries = [{"id": f"model-{index:03d}"} for index in range(505)]
        entries.append({"id": "model-000", "display_name": "duplicate"})
        opener = _model_catalogue_opener({"data": entries})
        with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener):
            result = admin.list_models(ADMIN, {
                "base_url": "https://managed.example/v1", "kind": "chat", "key_id": "environment:chat",
            })
        self.assertEqual(result["models"], [])
        self.assertEqual(len(result["other"]), admin.MODEL_LIST_LIMIT)
        self.assertEqual((result["total"], result["other_total"]), (0, 505))
        self.assertTrue(result["truncated"])
        self.assertEqual(result["other"][0], {"id": "model-000", "label": "model-000", "methods": []})
        self.assertEqual(result["other"][-1]["id"], "model-499")

    def test_model_catalogue_parser_accepts_common_provider_shapes_and_filters_unsafe_ids(self):
        parsed = admin._parse_models(["zeta", {"id": "alpha"}, {"model": "beta"}, {"id": ""}], "openai")
        self.assertEqual([model["id"] for model in parsed], ["alpha", "beta", "zeta"])
        self.assertEqual(parsed[0]["role"], "other")
        gemini = admin._parse_models({"models": [{
            "name": "models/gemini-test", "displayName": "Gemini Test",
            "supportedGenerationMethods": ["generateContent"],
        }]}, "gemini")
        self.assertEqual(gemini, [{"id": "gemini-test", "label": "Gemini Test",
                                   "methods": ["generateContent"], "role": "chat"}])
        self.assertEqual(admin._parse_models([{"id": "x" * 161}, {"id": "bad\nid"}, {"id": 3}], "openai"), [])
        self.assert_admin_error(502, admin._parse_models, {"unexpected": []}, "openai")

    def test_model_role_classifies_chat_transcription_unsupported_and_unknown_models(self):
        cases = {
            "gpt-6-astra": "chat",
            "gpt-6.1-sol": "chat",
            "chatgpt-4o-latest": "chat",
            "o3-mini": "chat",
            "gemini-3.8-flash": "chat",
            "gemini-4-argon": "chat",
            "gemma-3-27b-it": "chat",
            "claude-sonnet-4-5": "chat",
            "llama-3.3-70b-versatile": "chat",
            "mistral-large-latest": "chat",
            "qwen2.5-72b-instruct": "chat",
            "qwen2.5-omni-7b": "chat",
            "qwq-32b": "chat",
            "minicpm-v": "chat",
            "deepseek-reasoner": "chat",
            "grok-4": "chat",
            "gpt-4o-audio-preview": "chat",
            "whisper-1": "transcription",
            "gpt-transcribe": "transcription",
            "gpt-4o-mini-transcribe": "transcription",
            "gemini-3.5-transcribe": "transcription",
            "gemini-3.5-transcribe-live": "transcription",
            "qwen-audio-asr": "transcription",
            "scribe_v1": "transcription",
            "chirp_2": "transcription",
            "voxtral-mini-latest": "transcription",
            "gemini-3.8-live": "unsupported",
            "gemini-2.5-flash-native-audio-preview": "unsupported",
            "gpt-realtime": "unsupported",
            "gpt-4o-mini-tts": "unsupported",
            "gemini-3.8-flash-tts": "unsupported",
            "minimax/speech-02-hd": "unsupported",
            "gemini-3.1-flash-image": "unsupported",
            "gemini-nano-banana-2.1": "unsupported",
            "gpt-image-1": "unsupported",
            "dall-e-3": "unsupported",
            "veo-3.1": "unsupported",
            "gemini-omni-flash": "unsupported",
            "text-embedding-3-large": "unsupported",
            "omni-moderation-latest": "unsupported",
            "llama-guard-4-12b": "unsupported",
            "custom-internal-model": "other",
            "babbage-002": "other",
        }
        for identifier, expected in cases.items():
            with self.subTest(identifier=identifier):
                self.assertEqual(admin._model_role(identifier), expected)
        self.assertEqual(admin._model_role("custom-embedding-model", ["embedContent"]), "unsupported")
        self.assertEqual(admin._model_role("custom-provider-model", ["generateContent"]), "chat")
        self.assertEqual(admin._model_role("custom-provider-model", ["bidiGenerateContent"]), "unsupported")
        self.assertEqual(
            admin._model_role("gemini-3.5-transcribe-live", ["bidiGenerateContent"]), "transcription")

    def test_model_catalogue_failures_are_sanitized_and_audited(self):
        key = self.make_key(secret="catalogue-failure-secret-0123456789")
        payload = {"base_url": "https://managed.example/v1", "kind": "chat", "key_id": key["id"]}
        unauthorized = urllib.error.HTTPError(
            "https://managed.example/v1/models", 401, "Unauthorized", {}, io.BytesIO(b"private provider body"))
        opener = mock.Mock()
        opener.open.side_effect = unauthorized
        with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener):
            failure = self.assert_admin_error(502, admin.list_models, ADMIN, payload)
        self.assertIn("401", str(failure))
        self.assertIn(ai.AUTH_FAILURE_HINT, str(failure))
        self.assertNotIn("private provider body", str(failure))
        self.assertEqual(self.db_rows(
            "SELECT COUNT(*) AS n FROM admin_audit WHERE action = 'service.models_failed'")[0]["n"], 1)
        for body, message in (
            (b"not-json", "供應商模型清單格式無法解析。"),
            ({"unexpected": []}, "供應商模型清單格式無法解析。"),
            (b"x" * 1_048_577, "供應商模型清單回應過大。"),
        ):
            with self.subTest(body=str(body)[:20]):
                opener = _model_catalogue_opener(body)
                with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener):
                    failure = self.assert_admin_error(502, admin.list_models, ADMIN, payload)
                self.assertEqual(str(failure), message)
        self.assertEqual(self.db_rows(
            "SELECT COUNT(*) AS n FROM admin_audit WHERE action = 'service.models_failed'")[0]["n"], 4)
        for row in self.db_rows("SELECT target, detail FROM admin_audit"):
            self.assertNotIn("catalogue-failure-secret", json.dumps(row))

    def test_model_catalogue_validates_endpoint_protocol_kind_and_key_before_network_access(self):
        endpoint = "https://managed.example/v1"
        for payload in (
            {"base_url": endpoint},
            {"base_url": endpoint, "kind": "video"},
            {"base_url": endpoint, "kind": "chat"},
            {"base_url": endpoint, "kind": "chat", "secret": "   "},
            {"base_url": endpoint, "kind": "chat", "secret": 123},
            {"base_url": endpoint, "kind": "chat", "key_id": "missing-key"},
            {"base_url": endpoint, "kind": "chat", "protocol": "grpc", "key_id": "environment:chat"},
            {"base_url": "http://plain.example/v1", "kind": "chat", "key_id": "environment:chat"},
        ):
            with self.subTest(payload=payload):
                self.assert_admin_error(400, admin.list_models, ADMIN, payload)
        key = self.make_key()
        admin.save_key(ADMIN, {"enabled": False}, key["id"])
        self.assert_admin_error(409, admin.list_models, ADMIN,
                                {"base_url": endpoint, "kind": "chat", "key_id": key["id"]})
        self.assertEqual(self.db_rows(
            "SELECT COUNT(*) AS n FROM admin_audit WHERE action LIKE 'service.models%'")[0]["n"], 0)


class AdminResourceRouteTests(AdminApiTestCase):
    def test_key_and_service_crud_keep_secrets_out_of_http_responses_and_audits(self):
        secret = "http-key-secret-that-must-not-appear-0123456789"
        status, key_result = self.api("POST", "/api/admin/keys", {"name": "HTTP 金鑰", "secret": secret})
        self.assertEqual(status, 201, key_result)
        key = key_result["key"]
        self.assertNotIn("ciphertext", key)
        self.assertNotIn(secret, json.dumps(key_result))
        status, service_result = self.api("POST", "/api/admin/services", {
            "name": "HTTP 服務", "kind": "chat", "model": "http-model", "base_url": "https://managed.example/v1",
            "key_id": key["id"], "enabled": True, "is_default": True,
        })
        self.assertEqual(status, 201, service_result)
        service_id = service_result["service"]["id"]
        self.assertEqual(self.api("DELETE", "/api/admin/keys/" + key["id"], {})[0], 409)
        status, rotated = self.api("PUT", "/api/admin/keys/" + key["id"], {"secret": "replacement-http-key-0123456789"})
        self.assertEqual(status, 200)
        self.assertNotEqual(rotated["key"]["fingerprint"], key["fingerprint"])
        self.assertEqual(self.api("PUT", "/api/admin/services/" + service_id, {"enabled": False})[0], 200)
        for suffix in ("keys", "services", "audit"):
            result = self.api("GET", "/api/admin/" + suffix)[1]
            self.assertNotIn(secret, json.dumps(result))
            self.assertNotIn("replacement-http-key-0123456789", json.dumps(result))
        self.assertEqual(self.api("DELETE", "/api/admin/services/" + service_id, {})[0], 200)
        self.assertEqual(self.api("DELETE", "/api/admin/keys/" + key["id"], {})[0], 200)
        for method in ("PUT", "DELETE"):
            identifier = urllib.parse.quote("environment:chat", safe="")
            self.assertEqual(self.api(method, "/api/admin/keys/" + identifier, {})[0], 409)
            self.assertEqual(self.api(method, "/api/admin/services/env-chat", {})[0], 409)

    def test_service_model_catalogue_route_returns_models_and_keeps_the_key_out_of_the_response(self):
        secret = "route-catalogue-secret-0123456789"
        status, key_result = self.api("POST", "/api/admin/keys", {"name": "模型金鑰", "secret": secret})
        self.assertEqual(status, 201, key_result)
        key = key_result["key"]
        opener = _model_catalogue_opener({"data": [{"id": "gpt-route-model", "name": "Route Model"}]})
        with mock.patch.object(admin.urllib.request, "build_opener", return_value=opener):
            status, result = self.api("POST", "/api/admin/services/models", {
                "base_url": "https://managed.example/v1", "protocol": "auto", "kind": "chat",
                "key_id": key["id"],
            })
        self.assertEqual(status, 200, result)
        self.assertEqual(result["kind"], "chat")
        self.assertEqual([model["id"] for model in result["models"]], ["gpt-route-model"])
        self.assertEqual(result["other"], [])
        self.assertNotIn(secret, json.dumps(result))
        request = opener.open.call_args.args[0]
        self.assertEqual(request.full_url, "https://managed.example/v1/models")
        self.assertEqual(request.get_header("Authorization"), "Bearer " + secret)

    def test_transcription_test_route_uses_transient_audio_and_removes_the_sample(self):
        service = self.make_service(kind="transcription", key_id="environment:transcription")
        sample = b"local test audio"
        captured = {}

        def test_transcription(actor, service_id, audio_path):
            captured.update(actor=actor, service_id=service_id, audio_path=audio_path, payload=Path(audio_path).read_bytes())
            return {"ok": True, "message": "實際轉錄推論成功；音訊與逐字稿均未保存。", "latency_ms": 12,
                    "character_count": 8, "segment_count": 1}

        with mock.patch.object(admin, "test_transcription", side_effect=test_transcription):
            status, result = self.api(
                "POST", f"/api/admin/services/{service['id']}/test-transcription", email=ADMIN,
                headers={"Content-Type": "application/octet-stream", "X-Audio-Extension": ".wav"}, raw=sample,
            )
        self.assertEqual(status, 200, result)
        self.assertEqual(result["character_count"], 8)
        self.assertEqual(captured["actor"], ADMIN)
        self.assertEqual(captured["service_id"], service["id"])
        self.assertEqual(captured["payload"], sample)
        self.assertFalse(Path(captured["audio_path"]).exists())
        self.assertEqual(self.db_rows("SELECT COUNT(*) AS total FROM videos")[0]["total"], 0)

    def test_usage_group_route_returns_video_groups_and_rejects_unknown_grouping(self):
        video = store.create_video("HTTP 分組影片", owner=OWNER)["id"]
        self.seed_usage(video_id=video)
        self.seed_usage(video_id=video, status="error")
        self.seed_usage()
        status, result = self.api("GET", "/api/admin/usage?group=video")
        self.assertEqual(status, 200, result)
        self.assertEqual(result["grouped_by"], "video")
        self.assertEqual((result["total"], result["events"]), (2, 3))
        groups = {item["video_id"]: item for item in result["items"]}
        self.assertEqual((groups[video]["events"], groups[video]["successes"], groups[video]["errors"]), (2, 1, 1))
        self.assertEqual(groups[video]["video_title"], "HTTP 分組影片")
        self.assertEqual(self.api("GET", "/api/admin/usage?group=owner")[0], 400)
        status, events = self.api("GET", "/api/admin/usage?video_id=" + video + "&limit=1")
        self.assertEqual((status, events["total"], len(events["items"])), (200, 2, 1))
        self.assertEqual(events["items"][0]["video_id"], video)

    def test_error_filtering_resolution_reopening_and_audit(self):
        wanted = admin.record_error("ai", "provider failed sk-test-1234567890 https://example.com/x?token=hidden-value",
                                    owner=OWNER, operation="ask", service_id="service-one")
        admin.record_error("job", "other failure", owner=OTHER, operation="translate")
        status, result = self.api("GET", "/api/admin/errors?source=ai&resolved=false&owner=" + OWNER)
        self.assertEqual(status, 200)
        self.assertEqual([item["id"] for item in result["items"]], [wanted])
        encoded = json.dumps(result)
        self.assertNotIn("sk-test-1234567890", encoded)
        self.assertNotIn("hidden-value", encoded)
        status, body = self.api("PUT", "/api/admin/errors/" + wanted, {"resolved": True})
        self.assertEqual((status, body), (200, {"resolved": True}))
        self.assertEqual(self.api("GET", "/api/admin/errors?resolved=0&source=ai")[1]["total"], 0)
        self.assertEqual(self.api("GET", "/api/admin/errors?resolved=true")[1]["total"], 1)
        self.assertEqual(self.api("PUT", "/api/admin/errors/" + wanted, {"resolved": False})[0], 200)
        actions = [row["action"] for row in self.db_rows("SELECT action FROM admin_audit WHERE target = ? ORDER BY rowid", (wanted,))]
        self.assertEqual(actions, ["error.resolve", "error.reopen"])
        self.assertEqual(self.api("PUT", "/api/admin/errors/missing", {"resolved": True})[0], 404)
        self.assertEqual(self.api("PUT", "/api/admin/errors/" + wanted, {"resolved": "true"})[0], 400)
        self.assertEqual(self.api("GET", "/api/admin/errors?resolved=invalid")[0], 400)

    def test_export_http_headers_bom_filters_and_audit(self):
        self.seed_usage(owner=OWNER, operation="=HYPERLINK(\"https://example.com\")")
        self.seed_usage(owner=OTHER)
        status, headers, body = self.raw_request("GET", "/api/admin/export/usage?owner=" + OWNER)
        self.assertEqual(status, 200)
        self.assertTrue(body.startswith(b"\xef\xbb\xbf"))
        self.assertEqual(headers.get("Content-Type"), "text/csv; charset=utf-8")
        self.assertIn('filename="vidora-usage.csv"', headers.get("Content-Disposition"))
        self.assertEqual(headers.get("Cache-Control"), "no-store")
        self.assertEqual(headers.get("X-Content-Type-Options"), "nosniff")
        self.assertEqual(headers.get("X-Total-Count"), "1")
        self.assertEqual(headers.get("X-Export-Limit"), "10000")
        rows = list(csv.DictReader(io.StringIO(body.decode("utf-8-sig"))))
        self.assertEqual(len(rows), 1)
        self.assertEqual(rows[0]["owner"], OWNER)
        self.assertTrue(rows[0]["operation"].startswith("'="))
        self.assertEqual(self.db_rows("SELECT actor, target FROM admin_audit WHERE action = 'logs.export'"), [{"actor": ADMIN, "target": "usage"}])

    def test_retention_api_preserves_bounds_and_runs_cleanup(self):
        status, policy = self.api("GET", "/api/admin/retention")
        self.assertEqual(status, 200)
        self.assertEqual(policy["minimum_audit_days"], 30)
        status, policy = self.api("PUT", "/api/admin/retention", {"usage_days": 7, "error_days": 7, "audit_days": 30})
        self.assertEqual(status, 200)
        self.assertEqual((policy["usage_days"], policy["error_days"], policy["audit_days"]), (7, 7, 30))
        self.assertEqual(self.api("PUT", "/api/admin/retention", {"audit_days": 29})[0], 400)
        self.assertEqual(self.api("POST", "/api/admin/retention/cleanup", {})[0], 200)
        self.assertTrue(self.api("GET", "/api/admin/retention")[1]["last_cleanup_at"])

    def test_transcription_retry_api_is_admin_only_and_validates_settings_atomically(self):
        defaults = {"transcription_retry_count": 3, "transcription_retry_delay_seconds": 30}
        status, settings = self.api("GET", "/api/admin/transcription-retries")
        self.assertEqual(status, 200)
        self.assertEqual(settings, defaults)
        for field, values in (("transcription_retry_count", (-1, 11, True, "3", 3.5, None)),
                              ("transcription_retry_delay_seconds", (0, 3601, True, "30", 30.5, None))):
            for value in values:
                payload = {**defaults, field: value}
                with self.subTest(field=field, value=value):
                    self.assertEqual(self.api("PUT", "/api/admin/transcription-retries", payload)[0], 400)
                    self.assertEqual(admin.transcription_retry_settings(), defaults)
        minimum = self.api("PUT", "/api/admin/transcription-retries", {
            "transcription_retry_count": 0, "transcription_retry_delay_seconds": 1,
        })
        self.assertEqual(minimum[0], 200)
        self.assertEqual(minimum[1], {"transcription_retry_count": 0, "transcription_retry_delay_seconds": 1})
        maximum = self.api("PUT", "/api/admin/transcription-retries", {
            "transcription_retry_count": 10, "transcription_retry_delay_seconds": 3600,
        })
        self.assertEqual(maximum[0], 200)
        self.assertEqual(maximum[1], {"transcription_retry_count": 10, "transcription_retry_delay_seconds": 3600})
        self.assertEqual(len(self.db_rows("SELECT * FROM admin_audit WHERE action = 'transcription_retries.update'")), 2)

    def test_web_search_settings_store_encrypted_keys_and_drive_the_adapter(self):
        status, settings = self.api("GET", "/api/admin/web-search")
        self.assertEqual(status, 200, settings)
        self.assertEqual(settings["provider"], "serpkite")
        self.assertTrue(settings["fallback_enabled"])
        self.assertTrue(settings["encryption_ready"])
        self.assertFalse(settings["available"])
        self.assertEqual([item["id"] for item in settings["providers"]], ["serpkite", "exa"])
        self.assertTrue(all(item["source"] == "" for item in settings["providers"]))

        invalid = [
            {"provider": "google"},
            {"provider": "serpkite", "fallback_enabled": 1},
            {"provider": "serpkite", "unknown": True},
            {"provider": "serpkite", "serpkite_key": 123},
            {"provider": "serpkite", "serpkite_key": "has space"},
            {"provider": "serpkite", "serpkite_key": "x" * 513},
            {"provider": "serpkite", "serpkite_key": "key", "clear_serpkite": True},
            [],
        ]
        for payload in invalid:
            with self.subTest(payload=payload):
                self.assertEqual(self.api("PUT", "/api/admin/web-search", payload)[0], 400)
        self.assertEqual(self.db_rows("SELECT * FROM admin_audit WHERE action = 'web_search.update'"), [])

        secret = "serpkite-test-secret-0123456789"
        status, saved = self.api("PUT", "/api/admin/web-search", {
            "provider": "serpkite", "fallback_enabled": False, "serpkite_key": secret,
        })
        self.assertEqual(status, 200, saved)
        self.assertEqual(saved["provider"], "serpkite")
        self.assertFalse(saved["fallback_enabled"])
        self.assertTrue(saved["available"])
        self.assertNotIn(secret, json.dumps(saved))
        serpkite = next(item for item in saved["providers"] if item["id"] == "serpkite")
        self.assertTrue(serpkite["configured"])
        self.assertEqual(serpkite["source"], "database")
        self.assertEqual(serpkite["fingerprint"], hashlib.sha256(secret.encode()).hexdigest()[:16])
        stored = self.db_rows("SELECT serpkite_ciphertext, serpkite_fingerprint FROM web_search_settings WHERE id = 1")
        self.assertEqual(len(stored), 1)
        self.assertNotEqual(stored[0]["serpkite_ciphertext"], secret)
        self.assertNotIn(secret, stored[0]["serpkite_ciphertext"])
        self.assertEqual(stored[0]["serpkite_fingerprint"], serpkite["fingerprint"])
        self.assertEqual(self.db_rows("SELECT actor, target FROM admin_audit WHERE action = 'web_search.update'"),
                         [{"actor": ADMIN, "target": "settings"}])

        response = mock.MagicMock()
        response.__enter__.return_value.read.return_value = json.dumps({"results": [
            {"title": "來自資料庫", "link": "https://example.com/db", "snippet": "摘要"},
        ]}).encode("utf-8")
        with mock.patch.object(search.urllib.request, "urlopen", return_value=response) as urlopen:
            results = search.search("查詢")
        request = urlopen.call_args.args[0]
        self.assertEqual(request.get_header("Authorization"), "Bearer " + secret)
        self.assertEqual(results[0]["url"], "https://example.com/db")

        status, cleared = self.api("PUT", "/api/admin/web-search", {
            "provider": "serpkite", "fallback_enabled": False, "clear_serpkite": True,
        })
        self.assertEqual(status, 200, cleared)
        self.assertFalse(cleared["available"])
        serpkite = next(item for item in cleared["providers"] if item["id"] == "serpkite")
        self.assertFalse(serpkite["configured"])
        self.assertFalse(serpkite["stored"])
        self.assertEqual(self.db_rows("SELECT serpkite_ciphertext FROM web_search_settings WHERE id = 1"),
                         [{"serpkite_ciphertext": ""}])
        self.assertEqual(len(self.db_rows("SELECT * FROM admin_audit WHERE action = 'web_search.update'")), 2)
        with mock.patch.object(search.urllib.request, "urlopen") as urlopen:
            with self.assertRaises(search.SearchUnavailable):
                search.search("查詢")
        urlopen.assert_not_called()

        self.api("PUT", "/api/admin/web-search", {"provider": "exa", "fallback_enabled": False})
        with mock.patch.dict(os.environ, {"EXA_API_KEY": "environment-exa-key"}):
            status, environment = self.api("GET", "/api/admin/web-search")
        self.assertEqual(status, 200)
        self.assertTrue(environment["available"])
        self.assertEqual(environment["provider"], "exa")
        exa = next(item for item in environment["providers"] if item["id"] == "exa")
        self.assertEqual(exa["source"], "environment")
        self.assertTrue(exa["environment_configured"])

    def test_health_uses_local_checks_and_resolvers_without_network_calls(self):
        disk = SimpleNamespace(total=10 * 1024 ** 3, used=2 * 1024 ** 3, free=8 * 1024 ** 3)
        with mock.patch.object(admin.shutil, "disk_usage", return_value=disk), \
                mock.patch.object(admin.shutil, "which", return_value="available-command"), \
                mock.patch.object(ai, "chat_provider", return_value={"api_key": "configured"}), \
                mock.patch.object(ai, "transcription_provider", return_value={"api_key": "configured"}):
            status, health = self.api("GET", "/api/admin/health")
        self.assertEqual(status, 200, health)
        self.assertEqual(health["status"], "ok")
        self.assertTrue(all(item["status"] == "ok" for item in health["checks"]))
        self.assertEqual(health["storage"]["free_bytes"], disk.free)
        self.assertGreater(health["storage"]["database_bytes"], 0)
        self.assertNotIn(MASTER_KEY, json.dumps(health))
        ai._open.assert_not_called()

    def test_health_reports_missing_tools_unavailable_providers_and_bad_master_key(self):
        disk = SimpleNamespace(total=1024 ** 3, used=1024 ** 3 - 1, free=1)
        with mock.patch.object(admin.shutil, "disk_usage", return_value=disk), \
                mock.patch.object(admin.shutil, "which", return_value=None), \
                mock.patch.object(ai, "chat_provider", side_effect=admin.AdminError(503, "cannot decrypt")), \
                mock.patch.object(ai, "transcription_provider", return_value={"api_key": ""}), \
                mock.patch.dict(os.environ, {"VIDORA_KEY_ENCRYPTION_KEY": ""}):
            status, health = self.api("GET", "/api/admin/health")
        self.assertEqual(status, 200)
        self.assertEqual(health["status"], "warning")
        checks = {item["name"]: item["status"] for item in health["checks"]}
        for name in ("儲存空間", "FFmpeg", "FFprobe", "AI 金鑰加密", "對話服務", "轉錄服務"):
            self.assertEqual(checks[name], "warning", name)
        self.assertEqual(checks["SQLite"], "ok")
        ai._open.assert_not_called()


class AdminRecordsStoreTests(AdminStoreTestCase):
    def test_usage_filters_are_composable_utc_inclusive_dates_and_literal_search(self):
        expected = self.seed_usage(created_at="2026-02-02T23:59:59+00:00", operation="literal_100%", status="error")
        self.seed_usage(created_at="2026-02-03T00:00:00+00:00", operation="literal_100%", status="error")
        self.seed_usage(owner=OTHER, created_at="2026-02-02T12:00:00+00:00", operation="literal_100%", status="error")
        self.seed_usage(created_at="2026-02-02T12:00:00+00:00", operation="literalX100X", status="error")
        self.seed_usage(created_at="2026-02-02T12:00:00+00:00", operation="literal_100%", status="success")
        query = {"owner": OWNER, "kind": "chat", "status": "error", "from": "2026-02-02", "to": "2026-02-02", "q": "_100%"}
        result = admin.list_records("usage", query)
        self.assertEqual([item["id"] for item in result["items"]], [expected])
        self.assertEqual(result["total"], 1)
        exported, total = admin.export_csv(ADMIN, "usage", query)
        self.assertEqual(total, 1)
        self.assertEqual([row["id"] for row in csv.DictReader(io.StringIO(exported.decode("utf-8-sig")))], [expected])

    def test_invalid_dates_and_pagination_fail_explicitly(self):
        for kind in ("usage", "errors", "audit", "jobs"):
            for query in ({"from": "2026-02-30"}, {"to": "2026-1-01"}, {"from": "2026-03-02", "to": "2026-03-01"},
                          {"to": "9999-12-31"}, {"offset": "invalid"}):
                with self.subTest(kind=kind, query=query):
                    self.assert_admin_error(400, admin.list_records, kind, query)
        result = admin.list_records("usage", {"limit": "0", "offset": "-1"})
        self.assertEqual((result["limit"], result["offset"]), (1, 0))

    def test_usage_groups_by_video_aggregate_events_and_keep_filters_and_exports(self):
        video_a = store.create_video("分組影片 A", owner=OWNER)["id"]
        video_b = store.create_video("分組影片 B", owner=OWNER)["id"]
        self.seed_usage(video_id=video_a, created_at="2026-02-01T00:00:00+00:00")
        self.seed_usage(video_id=video_a, created_at="2026-02-01T01:00:00+00:00", status="error")
        self.seed_usage(video_id=video_b, created_at="2026-02-02T00:00:00+00:00")
        self.seed_usage(created_at="2026-02-03T00:00:00+00:00", status="blocked")
        result = admin.list_records("usage", {"group": "video", "limit": "2"})
        self.assertEqual(result["grouped_by"], "video")
        self.assertEqual((result["total"], result["events"]), (3, 4))
        self.assertEqual((result["limit"], result["offset"]), (2, 0))
        self.assertEqual([item["video_id"] for item in result["items"]], ["", video_b])
        orphan = result["items"][0]
        self.assertEqual((orphan["events"], orphan["successes"], orphan["errors"]), (1, 0, 0))
        self.assertIsNone(orphan["video_title"])
        page = admin.list_records("usage", {"group": "video", "limit": "2", "offset": "2"})
        self.assertEqual([(item["video_id"], item["events"], item["successes"], item["errors"]) for item in page["items"]],
                         [(video_a, 2, 1, 1)])
        self.assertEqual((page["items"][0]["first_at"], page["items"][0]["last_at"], page["items"][0]["video_title"]),
                         ("2026-02-01T00:00:00+00:00", "2026-02-01T01:00:00+00:00", "分組影片 A"))
        self.assertEqual((page["total"], page["events"]), (3, 4))
        single = admin.list_records("usage", {"group": "video", "video_id": video_b})
        self.assertEqual([(item["video_id"], item["events"]) for item in single["items"]], [(video_b, 1)])
        self.assertEqual((single["total"], single["events"]), (1, 1))
        orphaned = admin.list_records("usage", {"group": "video", "video_id": admin.USAGE_NO_VIDEO})
        self.assertEqual([(item["video_id"], item["events"]) for item in orphaned["items"]], [("", 1)])
        self.assertEqual([item["video_id"] for item in admin.list_records("usage", {"group": "video", "q": video_b})["items"]],
                         [video_b])
        self.assertEqual(admin.list_records("usage", {"q": video_a})["total"], 2)
        self.assert_admin_error(400, admin.list_records, "usage", {"group": "owner"})
        self.assert_admin_error(400, admin.list_records, "usage", {"group": "video", "video_id": "x" * 65})
        raw, total = admin.export_csv(ADMIN, "usage", {"group": "video"})
        rows = list(csv.DictReader(io.StringIO(raw.decode("utf-8-sig"))))
        self.assertEqual(total, 4)
        self.assertEqual(len({row["id"] for row in rows}), 4)
        self.assertNotIn("group", rows[0])
        self.assertNotIn("events", rows[0])

    def test_export_neutralizes_spreadsheet_formulas_in_all_export_types(self):
        values = ("=2+2", "+SUM(1,1)", "-1+2", "@SUM(1,1)", "  =2+2", "\tvalue", "\rvalue", "\nvalue")
        for value in values:
            self.seed_usage(operation=value)
            admin.record_error("ai", value, owner=OWNER)
            admin.audit(ADMIN, "test.record", value, "一般文字")
        for kind, field in (("usage", "operation"), ("errors", "message"), ("audit", "target")):
            with self.subTest(kind=kind):
                raw, total = admin.export_csv(ADMIN, kind, {"q": "test.record"} if kind == "audit" else {})
                self.assertTrue(raw.startswith(b"\xef\xbb\xbf"))
                rows = list(csv.DictReader(io.StringIO(raw.decode("utf-8-sig"))))
                self.assertEqual(total, len(values))
                self.assertCountEqual([row[field] for row in rows], ["'" + value for value in values])
        self.assert_admin_error(404, admin.export_csv, ADMIN, "users", {})

    def test_export_caps_rows_at_ten_thousand_but_reports_filtered_total(self):
        timestamp = "2026-01-01T00:00:00+00:00"
        with store.connect() as db:
            db.executemany(
                "INSERT INTO ai_usage(id, owner, kind, model, status, created_at) VALUES (?, ?, 'chat', 'test-model', 'success', ?)",
                [(f"usage-{index:05d}", OWNER, timestamp) for index in range(10003)],
            )
        self.seed_usage(owner=OTHER, created_at=timestamp)
        raw, total = admin.export_csv(ADMIN, "usage", {"owner": OWNER, "limit": "1", "offset": "99999"})
        rows = list(csv.DictReader(io.StringIO(raw.decode("utf-8-sig"))))
        self.assertEqual(total, 10003)
        self.assertEqual(len(rows), 10000)
        self.assertEqual(len({row["id"] for row in rows}), 10000)
        self.assertTrue(all(row["owner"] == OWNER for row in rows))
        self.assertIn("rows=10000", self.db_rows("SELECT detail FROM admin_audit WHERE action = 'logs.export'")[0]["detail"])

    def test_retention_validation_is_atomic_and_enforces_inclusive_bounds(self):
        original = admin.retention()
        for name, minimum in (("usage_days", 7), ("error_days", 7), ("audit_days", 30)):
            for value in (minimum - 1, 3651, True, "30", 30.5, None):
                with self.subTest(name=name, value=value):
                    self.assert_admin_error(400, admin.save_retention, ADMIN, {name: value})
                    self.assertEqual(admin.retention(), original)
        low = admin.save_retention(ADMIN, {"usage_days": 7, "error_days": 7, "audit_days": 30})
        self.assertEqual((low["usage_days"], low["error_days"], low["audit_days"]), (7, 7, 30))
        high = admin.save_retention(ADMIN, {"usage_days": 3650, "error_days": 3650, "audit_days": 3650})
        self.assertEqual((high["usage_days"], high["error_days"], high["audit_days"]), (3650, 3650, 3650))
        self.assertEqual(len(self.db_rows("SELECT * FROM admin_audit WHERE action = 'retention.update'")), 2)

    def test_cleanup_expires_old_incomplete_logs_but_preserves_recent_calls_and_durable_counters(self):
        admin.save_retention(ADMIN, {"usage_days": 7, "error_days": 7, "audit_days": 30})
        old = (datetime.now(timezone.utc) - timedelta(days=400)).isoformat()
        finished = self.seed_usage(created_at=old)
        old_running = self.seed_usage(created_at=old, status="running", finished_at=None)
        running = self.seed_usage(status="running", finished_at=None)
        current = self.seed_usage()
        old_error = admin.record_error("ai", "old failure", owner=OWNER)
        current_error = admin.record_error("ai", "current failure", owner=OWNER)
        admin.audit(ADMIN, "old.audit", "record")
        with store.connect() as db:
            db.execute("UPDATE service_errors SET created_at = ? WHERE id = ?", (old, old_error))
            db.execute("UPDATE admin_audit SET created_at = ? WHERE action = 'old.audit'", (old,))
            db.execute("INSERT INTO ai_monthly_usage(owner, month, requests) VALUES (?, '2020-01', 17)", (OWNER,))
        result = admin.cleanup(ADMIN)
        self.assertEqual(result["deleted"], {"usage": 2, "errors": 1, "audit": 1})
        self.assertEqual({row["id"] for row in self.db_rows("SELECT id FROM ai_usage")}, {running, current})
        for expired in (finished, old_running):
            self.assertNotIn(expired, {row["id"] for row in self.db_rows("SELECT id FROM ai_usage")})
        recent = self.db_rows("SELECT status, finished_at FROM ai_usage WHERE id = ?", (running,))[0]
        self.assertEqual(recent, {"status": "running", "finished_at": None})
        self.assertEqual(self.db_rows("SELECT id FROM service_errors"), [{"id": current_error}])
        self.assertEqual(self.db_rows("SELECT requests FROM ai_monthly_usage"), [{"requests": 17}])
        self.assertTrue(admin.retention()["last_cleanup_at"])
        self.assertTrue(admin.cleanup(force=False)["skipped"])
        self.assertEqual(len(self.db_rows("SELECT * FROM admin_audit WHERE action = 'retention.cleanup'")), 1)

    def test_overview_aggregates_cross_user_usage_failures_tokens_and_active_jobs(self):
        self.seed_usage(owner=OWNER, input_tokens=10, output_tokens=5)
        self.seed_usage(owner=OTHER, status="error", input_tokens=3, output_tokens=1)
        self.seed_usage(status="blocked")
        self.seed_usage(created_at=(datetime.now(timezone.utc) - timedelta(days=31)).isoformat(), input_tokens=999)
        admin.record_error("ai", "failure", owner=OWNER)
        for owner in (OWNER, OTHER):
            video = store.create_video("工作影片", owner=owner)
            store.create_processing_job(video["id"], owner=owner, kind="translate")
        result = admin.overview()
        self.assertEqual(result["period_days"], 30)
        self.assertEqual(len(result["trend"]), 30)
        self.assertEqual(len({item["day"] for item in result["trend"]}), 30)
        stats = result["stats"]
        self.assertEqual((stats["requests"], stats["errors"], stats["active_jobs"]), (3, 1, 2))
        self.assertEqual((stats["input_tokens"], stats["output_tokens"]), (13, 6))
        self.assertEqual(stats["success_rate"], 50.0)
        self.assertEqual(sum(item["requests"] for item in result["trend"]), 3)
        self.assertEqual(sum(item["errors"] for item in result["trend"]), 1)
        self.assertEqual(admin.overview()["stats"]["users"], 2)

    def test_overview_has_no_success_rate_when_no_inference_has_finished(self):
        self.assertIsNone(admin.overview()["stats"]["success_rate"])
        self.seed_usage(status="blocked")
        self.assertIsNone(admin.overview()["stats"]["success_rate"])


class AdminJobRouteTests(AdminApiTestCase):
    def make_private_job(self, owner=OTHER):
        video = store.create_video("跨帳號影片", owner=owner)
        return store.create_processing_job(
            video["id"], owner=owner, kind="translate", params={"private": "private-params-content"},
            glossary=[{"source": "private-glossary-content", "target": "翻譯"}],
            checkpoint={"private": "private-checkpoint-content"},
        )

    def assert_public_job(self, job):
        for field in ("params", "params_json", "glossary", "glossary_json", "checkpoint", "checkpoint_json", "corrections"):
            self.assertNotIn(field, job)
        serialized = json.dumps(job)
        for value in ("private-params-content", "private-glossary-content", "private-checkpoint-content"):
            self.assertNotIn(value, serialized)

    def test_admin_can_list_other_users_jobs_but_only_with_public_metadata(self):
        wanted = self.make_private_job()
        self.make_private_job(owner=OWNER)
        status, listing = self.api("GET", "/api/admin/jobs?owner=" + OTHER + "&status=queued")
        self.assertEqual(status, 200)
        self.assertEqual(listing["total"], 1)
        self.assertEqual(listing["items"][0]["id"], wanted["id"])
        self.assertEqual(listing["items"][0]["video_title"], "跨帳號影片")
        self.assert_public_job(listing["items"][0])
        self.assertEqual(self.api("GET", "/api/jobs/" + wanted["id"], email=OWNER)[0], 404)
        self.assertEqual(self.api("GET", "/api/admin/jobs", email=OWNER)[0], 403)

    def test_admin_cancel_and_retry_preserve_owner_without_disclosing_private_inputs(self):
        job = self.make_private_job()
        status, result = self.api("POST", "/api/admin/jobs/" + job["id"] + "/cancel", {})
        self.assertEqual(status, 200, result)
        self.assertEqual((result["job"]["owner"], result["job"]["status"]), (OTHER, "cancelled"))
        self.assert_public_job(result["job"])
        self.assertEqual(self.api("POST", "/api/admin/jobs/" + job["id"] + "/cancel", {})[0], 409)
        with mock.patch.object(server, "_start_processing_job") as start:
            status, result = self.api("POST", "/api/admin/jobs/" + job["id"] + "/retry", {})
        self.assertEqual(status, 202, result)
        retried = result["job"]
        self.assertNotEqual(retried["id"], job["id"])
        self.assertEqual((retried["owner"], retried["status"]), (OTHER, "queued"))
        self.assert_public_job(retried)
        saved = store.get_processing_job(retried["id"], owner=OTHER)
        self.assertEqual(saved["params"], job["params"])
        self.assertEqual(saved["glossary"], job["glossary"])
        self.assertEqual(saved["checkpoint"], job["checkpoint"])
        self.assertEqual(start.call_args.args[0]["id"], retried["id"])
        actions = {row["action"] for row in self.db_rows("SELECT action FROM admin_audit WHERE target = ?", (job["id"],))}
        self.assertEqual(actions, {"job.cancel", "job.retry"})

    def test_running_cancel_sets_cooperative_flag_and_final_job_retry_rules_are_enforced(self):
        job = self.make_private_job()
        worker = "test-admin-worker"
        store.claim_processing_job(job["id"], worker, 60)
        status, body = self.api("POST", "/api/admin/jobs/" + job["id"] + "/cancel", {})
        self.assertEqual(status, 200, body)
        self.assertEqual(body["job"]["status"], "running")
        self.assertTrue(store.job_cancel_requested(job["id"]))
        self.assertEqual(self.api("POST", "/api/admin/jobs/" + job["id"] + "/retry", {})[0], 409)
        store.finish_processing_job(job["id"], worker, "completed")
        self.assertEqual(self.api("POST", "/api/admin/jobs/" + job["id"] + "/retry", {})[0], 409)
        for action in ("retry", "cancel"):
            self.assertEqual(self.api("POST", "/api/admin/jobs/unknown/" + action, {})[0], 404)
            self.assertEqual(self.api("POST", "/api/admin/jobs/" + job["id"] + "/" + action, {}, email=OWNER)[0], 403)

    def test_admin_job_logs_are_ordered_paginated_redacted_and_cross_user_access_is_checked(self):
        job = self.make_private_job()
        first = store.add_job_event(job["id"], "first stage", stage="translate")
        second = store.add_job_event(job["id"], "failed https://example.com/v?token=private-token", level="error", stage="translate")
        status, logs = self.api("GET", "/api/admin/jobs/" + job["id"] + "/logs?after=" + str(first["id"]) + "&limit=1")
        self.assertEqual(status, 200, logs)
        self.assertEqual(logs["total"], 1)
        self.assertEqual([item["id"] for item in logs["items"]], [second["id"]])
        self.assertNotIn("private-token", json.dumps(logs))
        self.assertEqual(logs["items"][0]["stage"], "translate")
        self.assertEqual(logs["items"][0]["level"], "error")
        self.assertEqual(self.api("GET", "/api/admin/jobs/" + job["id"] + "/logs?after=invalid")[0], 400)
        self.assertEqual(self.api("GET", "/api/admin/jobs/unknown/logs")[0], 404)
        self.assertEqual(self.api("GET", "/api/admin/jobs/" + job["id"] + "/logs", email=OWNER)[0], 403)


if __name__ == "__main__":
    unittest.main()
