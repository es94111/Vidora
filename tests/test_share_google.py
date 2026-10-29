"""Google-only guest identities, editable links, and OAuth purpose isolation."""
import http.client
import json
import os
import urllib.parse
from concurrent.futures import ThreadPoolExecutor
from unittest import mock

from vidora import admin, auth, login_activity, login_limits, membership, migrations, server, sharing, store, user_sessions
from .helpers import ApiTestCase, StoreTestCase
from . import test_sharing as fixtures
from .test_login_transport import siteverify

OWNER, OTHER, RECIPIENT = fixtures.OWNER, fixtures.OTHER, fixtures.RECIPIENT
IDENTITY = {"email": RECIPIENT, "sub": "google-guest", "email_verified": True}


class GoogleShareStoreTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        env = mock.patch.dict(os.environ, fixtures.AUTH_ENV)
        env.start()
        self.addCleanup(env.stop)
        self.video = fixtures.seed_video()

    def create(self, **settings):
        return sharing.create_share(self.video["id"], OWNER, settings)

    def update(self, share, **settings):
        return sharing.update_share(self.video["id"], share["id"], OWNER, {
            "expected_settings_revision": share["settings_revision"], **settings})

    def test_only_verified_google_identity_can_satisfy_allowlist(self):
        created = self.create(allowed_emails=[RECIPIENT])
        token = fixtures.token_of(created)
        forged = {"email": RECIPIENT, "code": "123456", "challenge": "forged", "email_verified": True}
        for index, identity in enumerate((None, {}, {**IDENTITY, "email_verified": False},
                                          {**IDENTITY, "email_verified": 1}, {**IDENTITY, "sub": ""},
                                          {**IDENTITY, "email": OTHER})):
            with self.subTest(identity=identity), self.assertRaises(sharing.ShareError) as caught:
                sharing.open_view(token, forged, f"client-{index}", google_identity=identity)
            self.assertEqual(caught.exception.status, 403)
        view = sharing.open_view(token, forged, "valid", google_identity=IDENTITY)
        self.assertEqual(view["viewer_email"], RECIPIENT)
        self.assertFalse(fixtures.admin.account_allowed(RECIPIENT, auth.allowed_emails()))
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["recent_views"][0]["email"], "g***@example.net")

    def test_signed_identity_scope_tampering_expiry_and_secret_rotation(self):
        first, second = self.create(allowed_emails=[RECIPIENT]), self.create(allowed_emails=[RECIPIENT])
        token = fixtures.token_of(first)
        credential = sharing.create_google_identity(token, IDENTITY)
        self.assertEqual(sharing.read_google_identity(token, credential)["email"], RECIPIENT)
        self.assertIsNone(sharing.read_google_identity(fixtures.token_of(second), credential))
        for invalid in (None, "", "x" * 2049, credential + "a", credential.replace(".", ".é"),
                        "A" + credential[1:], credential[:-1] + ("a" if credential[-1] != "a" else "b")):
            with self.subTest(credential=invalid):
                self.assertIsNone(sharing.read_google_identity(token, invalid))
        with mock.patch.object(sharing, "_now", return_value=sharing._now() + sharing.VIEW_TTL):
            self.assertIsNone(sharing.read_google_identity(token, credential))
        with mock.patch.dict(os.environ, {"VIDORA_SESSION_SECRET": "rotated" * 8}):
            self.assertIsNone(sharing.read_google_identity(token, credential))

    def test_google_credential_creation_rejects_unknown_and_unverified_users(self):
        token = fixtures.token_of(self.create(allowed_emails=[RECIPIENT]))
        for identity in ({**IDENTITY, "email": OTHER}, {**IDENTITY, "email_verified": False}, None):
            with self.subTest(identity=identity), self.assertRaises(sharing.ShareError) as caught:
                sharing.create_google_identity(token, identity)
            self.assertEqual(caught.exception.status, 403)

    def test_restricted_parallel_opens_enforce_shared_cap(self):
        created = self.create(allowed_emails=[RECIPIENT], max_views=1)
        token = fixtures.token_of(created)

        def attempt(index):
            try:
                return sharing.open_view(token, {}, f"client-{index}", google_identity=IDENTITY)
            except sharing.ShareError as error:
                return error.status

        with ThreadPoolExecutor(max_workers=6) as pool:
            results = list(pool.map(attempt, range(6)))
        views = [result for result in results if isinstance(result, dict)]
        self.assertEqual(len(views), 1, results)
        self.assertEqual(results.count(410), 5, results)
        sharing.authorized_view(token, views[0]["session"])
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["view_count"], 1)

    def test_retired_codes_never_create_challenge_or_send_mail(self):
        token = fixtures.token_of(self.create(allowed_emails=[RECIPIENT]))
        with mock.patch.object(sharing, "_send_message") as sender:
            with self.assertRaises(sharing.ShareError) as caught:
                sharing.request_code(token, {"email": RECIPIENT}, "client")
            self.assertEqual(caught.exception.status, 410)
            sender.assert_not_called()
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT COUNT(*) FROM share_challenges").fetchone()[0], 0)

    def test_edit_keeps_url_counts_and_other_revisions(self):
        created = self.create(max_views=1)
        token = fixtures.token_of(created)
        view = sharing.open_view(token, {}, "client")
        updated = self.update(created, label="New label", max_views=3)
        self.assertEqual(updated["path"], created["path"])
        self.assertEqual(updated["view_count"], 1)
        self.assertEqual(updated["settings_revision"], 1)
        self.assertEqual(updated["ai_revision"], created["ai_revision"])
        self.assertEqual(updated["status"], "active")
        self.assertEqual(sum(item["views"] for item in updated["daily_views"]), 1)
        sharing.authorized_view(token, view["session"])
        sharing.open_view(token, {}, "next")
        unchanged = self.update(updated, label="New label", max_views=3)
        self.assertEqual(unchanged["settings_revision"], 1)

    def test_edit_rejects_stale_versions_mixed_operations_and_foreign_owners(self):
        created = self.create()
        updated = self.update(created, label="First editor")
        with self.assertRaises(sharing.ShareError) as caught:
            self.update(created, label="Stale editor")
        self.assertEqual(caught.exception.status, 409)
        for payload in ({"label": "x"}, {"label": "x", "expected_settings_revision": True},
                        {"label": "x", "expected_settings_revision": 1, "allow_ai": True},
                        {"label": "x", "expected_settings_revision": 1, "video_ids": []}):
            with self.subTest(payload=payload), self.assertRaises(sharing.ShareError) as caught:
                sharing.update_share(self.video["id"], created["id"], OWNER, payload)
            self.assertEqual(caught.exception.status, 400)
        with self.assertRaises(sharing.ShareError) as caught:
            sharing.update_share(self.video["id"], created["id"], OTHER,
                                 {"label": "stolen", "expected_settings_revision": 1})
        self.assertEqual(caught.exception.status, 404)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["label"], updated["label"])

    def test_password_keep_replace_and_remove_invalidate_only_changed_grants(self):
        created = self.create(password="original password")
        token = fixtures.token_of(created)
        first = sharing.open_view(token, {"password": "original password"}, "client")
        kept = self.update(created, label="Keep password")
        sharing.authorized_view(token, first["session"])
        changed = self.update(kept, password="replacement password")
        self.assertTrue(changed["password_protected"])
        with self.assertRaises(sharing.ShareError):
            sharing.authorized_view(token, first["session"])
        with self.assertRaises(sharing.ShareError):
            sharing.open_view(token, {"password": "original password"}, "old")
        second = sharing.open_view(token, {"password": "replacement password"}, "new")
        removed = self.update(changed, password="")
        self.assertFalse(removed["password_protected"])
        with self.assertRaises(sharing.ShareError):
            sharing.authorized_view(token, second["session"])
        sharing.open_view(token, {}, "public")

    def test_allowlist_edit_rechecks_existing_google_identity_and_preserves_history(self):
        created = self.create(allowed_emails=[RECIPIENT])
        token = fixtures.token_of(created)
        credential = sharing.create_google_identity(token, IDENTITY)
        identity = sharing.read_google_identity(token, credential)
        view = sharing.open_view(token, {}, "client", google_identity=identity)
        updated = self.update(created, allowed_emails=[OTHER])
        self.assertEqual(updated["view_count"], 1)
        self.assertEqual(len(updated["recent_views"]), 1)
        self.assertFalse(sharing.share_info(token, identity)["google_authorized"])
        with self.assertRaises(sharing.ShareError):
            sharing.authorized_view(token, view["session"])
        with self.assertRaises(sharing.ShareError):
            sharing.open_view(token, {}, "removed", google_identity=identity)
        public = self.update(updated, allowed_emails=[])
        self.assertFalse(sharing.share_info(token)["google_required"])
        sharing.open_view(token, {}, "public")
        self.assertEqual(public["path"], created["path"])

    def test_permission_changes_expire_grants_but_keep_view_statistics(self):
        for settings in ({"watermark_enabled": False}, {"watermark_text": "New mark"},
                         {"subtitles_enabled": False}, {"expires_at": "2999-01-01T00:00:00Z"}):
            with self.subTest(settings=settings):
                created = self.create()
                token = fixtures.token_of(created)
                view = sharing.open_view(token, {}, "client")
                updated = self.update(created, **settings)
                with self.assertRaises(sharing.ShareError):
                    sharing.authorized_view(token, view["session"])
                self.assertEqual(updated["view_count"], 1)
                self.assertEqual(len(updated["recent_views"]), 1)

    def test_policy_change_during_password_validation_cannot_admit_stale_view(self):
        created = self.create(password="original password")
        token = fixtures.token_of(created)
        password_matches = sharing._password_matches

        def change_settings(password, encoded):
            valid = password_matches(password, encoded)
            self.update(created, allowed_emails=[RECIPIENT])
            return valid

        with mock.patch.object(sharing, "_password_matches", side_effect=change_settings):
            with self.assertRaises(sharing.ShareError) as caught:
                sharing.open_view(token, {"password": "original password"}, "client")
        self.assertEqual(caught.exception.status, 409)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["view_count"], 0)

    def test_expired_and_exhausted_links_can_extend_but_revoked_links_cannot(self):
        created = self.create(max_views=1)
        token = fixtures.token_of(created)
        sharing.open_view(token, {}, "client")
        with store.connect() as db:
            db.execute("UPDATE video_shares SET expires_at = ? WHERE id = ?", (sharing._now() - 1, created["id"]))
        renamed = self.update(created, label="Still expired")
        self.assertEqual(renamed["status"], "expired")
        extended = self.update(renamed, expires_at=None, max_views=None)
        self.assertEqual(extended["status"], "active")
        sharing.open_view(token, {}, "next")
        sharing.revoke_share(self.video["id"], created["id"], OWNER)
        with self.assertRaises(sharing.ShareError) as caught:
            self.update(extended, max_views=10)
        self.assertEqual(caught.exception.status, 410)

    def test_folder_settings_edit_has_independent_content_revision_and_same_url(self):
        folder = self.video["folder_id"]
        created = sharing.create_share(None, OWNER, {"video_ids": [self.video["id"]]}, folder_id=folder)
        token = fixtures.token_of(created)
        view = sharing.open_view(token, {}, "client")
        revision = created["changes"]["revision"]
        updated = sharing.update_share(None, created["id"], OWNER, {
            "allowed_emails": [RECIPIENT], "expected_settings_revision": 0}, folder_id=folder)
        self.assertEqual(updated["path"], created["path"])
        self.assertEqual(updated["changes"]["revision"], revision)
        self.assertEqual(updated["video_ids"], [self.video["id"]])
        self.assertEqual(updated["ai_revision"], created["ai_revision"])
        with self.assertRaises(sharing.ShareError):
            sharing.folder_view(token, view["session"])
        access = sharing.open_view(token, {}, "google", google_identity=IDENTITY)
        self.assertEqual(sharing.folder_view(token, access["session"])["videos"][0]["id"], self.video["id"])


class GoogleShareOAuthTests(ApiTestCase):
    http = fixtures.SharingRouteTests.http
    create = fixtures.SharingRouteTests.create

    def setUp(self):
        super().setUp()
        env = mock.patch.dict(os.environ, fixtures.AUTH_ENV)
        env.start()
        self.addCleanup(env.stop)
        self.video = fixtures.seed_video()
        self.storage.objects[self.video["media_key"]] = b"fake-media"
        self.owner_cookie = f"{auth.COOKIE_NAME}={auth.create_session(OWNER, 'owner')}"
        self.owner_path = f"/api/videos/{self.video['id']}/shares"
        auth._pending_states.clear()
        auth._share_states.clear()
        self.addCleanup(auth._pending_states.clear)
        self.addCleanup(auth._share_states.clear)

    def raw(self, path, cookie="", headers=None):
        connection = http.client.HTTPConnection(*self.httpd.server_address, timeout=10)
        try:
            connection.request("GET", path, headers={**(headers or {}), "Cookie": cookie})
            response = connection.getresponse()
            return response.status, response.headers, response.read()
        finally:
            connection.close()

    def begin(self, created):
        status, headers, body = self.http("POST", created["path"] + "google", {})
        self.assertEqual(status, 200, body)
        params = urllib.parse.parse_qs(urllib.parse.urlsplit(json.loads(body)["authorization_url"]).query)
        self.assertEqual(params["prompt"], ["select_account"])
        self.assertEqual(params["scope"], ["openid email"])
        return params["state"][0], headers["Set-Cookie"].split(";", 1)[0]

    def test_callback_issues_only_scoped_google_cookie_and_no_application_membership(self):
        created = self.create(allowed_emails=[RECIPIENT])
        state, cookie = self.begin(created)
        callback = "/auth/callback?code=google-code&state=" + state
        with mock.patch.object(auth, "exchange_identity", return_value=IDENTITY) as exchange, \
                mock.patch.object(auth, "exchange_code") as app_exchange, \
                mock.patch.object(membership, "ensure_account") as admission, \
                mock.patch.object(admin, "record_login") as recorded:
            status, headers, body = self.raw(callback, cookie)
        self.assertEqual(status, 302, body)
        self.assertEqual(headers["Location"], created["path"])
        cookies = headers.get_all("Set-Cookie")
        self.assertFalse(any(value.startswith(auth.COOKIE_NAME + "=") for value in cookies))
        recorded.assert_not_called()
        google = next(value for value in cookies if value.startswith(sharing.GOOGLE_COOKIE + "="))
        self.assertIn("Path=" + created["path"], google)
        self.assertIn("HttpOnly", google)
        self.assertIn("SameSite=Lax", google)
        admission.assert_not_called()
        app_exchange.assert_not_called()
        exchange.assert_called_once()
        credential = google.split(";", 1)[0]
        status, _, body = self.http("GET", created["path"] + "info", cookie=credential)
        self.assertEqual(status, 200)
        self.assertTrue(json.loads(body)["google_authorized"])
        self.assertEqual(json.loads(self.http("GET", created["path"] + "viewer", cookie=credential)[2]),
                         {"authenticated": False, "email": ""})
        self.assertEqual(self.http("POST", created["path"] + "open", {}, credential)[0], 200)
        for path in ("/api/videos", f"/media/{self.video['id']}", "/api/admin/overview"):
            self.assertEqual(self.http("GET", path, cookie=credential)[0], 401)
        self.assertEqual(self.raw(callback, cookie)[0], 400)

    def test_allowlisted_member_verification_also_starts_a_remembered_session(self):
        created = self.create(allowed_emails=[OWNER])
        state, cookie = self.begin(created)
        member = {**IDENTITY, "email": OWNER}
        with mock.patch.object(auth, "exchange_identity", return_value=member), \
                mock.patch.object(membership, "ensure_account") as admission:
            status, headers, body = self.raw("/auth/callback?code=code&state=" + state, cookie)
        self.assertEqual(status, 302, body)
        self.assertEqual(headers["Location"], created["path"])
        admission.assert_not_called()
        session = next(value for value in headers.get_all("Set-Cookie")
                       if value.startswith(auth.COOKIE_NAME + "="))
        for attribute in ("Path=/", "HttpOnly", "SameSite=Lax", f"Max-Age={auth.SESSION_TTL_SECONDS}"):
            self.assertIn(attribute, session)
        credential = session.split(";", 1)[0]
        self.assertEqual(auth.read_session(credential.split("=", 1)[1])["email"], OWNER)
        status, _, body = self.http("GET", "/api/session", cookie=credential)
        self.assertEqual(status, 200)
        self.assertTrue(json.loads(body)["authenticated"])
        self.assertEqual(json.loads(body)["email"], OWNER)
        status, _, body = self.http("GET", "/history", cookie=credential)
        self.assertEqual(status, 200, body[:120])
        status, _, body = self.http("GET", created["path"] + "viewer", cookie=credential)
        self.assertEqual(json.loads(body), {"authenticated": True, "email": OWNER})
        # The share identity still travels separately and stays scoped to this link.
        google = next(value for value in headers.get_all("Set-Cookie")
                      if value.startswith(sharing.GOOGLE_COOKIE + "="))
        self.assertIn("Path=" + created["path"], google)
        self.assertEqual(self.http("GET", "/api/session", cookie=google)[0], 200)
        self.assertFalse(json.loads(self.http("GET", "/api/session", cookie=google)[2])["authenticated"])

    def test_share_acl_denial_never_starts_an_application_session(self):
        created = self.create(allowed_emails=[RECIPIENT])
        state, cookie = self.begin(created)
        with mock.patch.object(auth, "exchange_identity", return_value={**IDENTITY, "email": OWNER}):
            status, headers, body = self.raw("/auth/callback?code=code&state=" + state, cookie)
        self.assertEqual(status, 302, body)
        self.assertEqual(headers["Location"], created["path"] + "?google=denied")
        self.assertFalse(any(value.startswith(auth.COOKIE_NAME + "=") for value in headers.get_all("Set-Cookie")))

    def test_member_lookup_failure_never_blocks_the_share_verification(self):
        created = self.create(allowed_emails=[RECIPIENT])
        state, cookie = self.begin(created)
        with mock.patch.object(auth, "exchange_identity", return_value=IDENTITY), \
                mock.patch.object(auth, "sign_in_member", side_effect=RuntimeError("database down")):
            status, headers, body = self.raw("/auth/callback?code=code&state=" + state, cookie)
        self.assertEqual(status, 302, body)
        self.assertEqual(headers["Location"], created["path"])
        self.assertFalse(any(value.startswith(auth.COOKIE_NAME + "=") for value in headers.get_all("Set-Cookie")))
        google = next(value for value in headers.get_all("Set-Cookie")
                      if value.startswith(sharing.GOOGLE_COOKIE + "="))
        self.assertTrue(json.loads(self.http("GET", created["path"] + "info",
                                             cookie=google.split(";", 1)[0])[2])["google_authorized"])

    def test_verified_share_guests_and_members_record_one_login_with_the_visitor_ip(self):
        env = {"VIDORA_PUBLIC_ORIGIN": "https://video.example", "VIDORA_TRUSTED_PROXIES": "127.0.0.1",
               "VIDORA_GOOGLE_REDIRECT_URI": "https://video.example/auth/callback", "VIDORA_TRUST_PROXY_CLIENT_IP": "0"}
        proxy = {"Host": "video.example", "X-Forwarded-Proto": "https", "Origin": "https://video.example",
                 "X-Forwarded-For": "8.8.8.8", "User-Agent": "Mozilla/5.0 Chrome/120.0 Safari/537.36"}
        with mock.patch.dict(os.environ, env):
            for email in (RECIPIENT, OWNER):
                with self.subTest(email=email):
                    created = sharing.create_share(self.video["id"], OWNER, {"allowed_emails": [email]})
                    state = auth.new_state(share_token=fixtures.token_of(created))
                    with mock.patch.object(auth, "exchange_identity", return_value={**IDENTITY, "email": email}) as exchange, \
                            mock.patch.object(login_limits, "admit", wraps=login_limits.admit) as admit:
                        status, headers, body = self.raw("/auth/callback?code=code&state=" + state,
                                                        auth.STATE_COOKIE_NAME + "=" + state, proxy)
                    self.assertEqual(status, 302, body)
                    self.assertEqual(headers["Location"], created["path"])
                    self.assertEqual(exchange.call_args.kwargs["ip_address"], "8.8.8.8")
                    admit.assert_called_once_with("127.0.0.1", "callback")
                    events = login_activity.list_for(email)
                    self.assertEqual(len(events), 1)
                    self.assertEqual((events[0]["status"], events[0]["ip_address"]), ("success", "8.8.8.8"))
                    sessions = user_sessions.list_for(email)
                    if email == OWNER:
                        credential = next(value for value in headers.get_all("Set-Cookie")
                                          if value.startswith(auth.COOKIE_NAME + "="))
                        token = credential.split(";", 1)[0].split("=", 1)[1]
                        jti = auth._payload_without_verifying(token)["jti"]
                        self.assertEqual(user_sessions.get(email, jti)["ip_address"], "8.8.8.8")
                    else:
                        self.assertEqual(sessions, [])
                        with store.connect() as db:
                            self.assertIsNone(db.execute("SELECT email FROM admin_users WHERE email=?", (email,)).fetchone())

    def test_share_acl_denial_records_a_failure_only_for_the_verified_identity(self):
        created = self.create(allowed_emails=[RECIPIENT])
        state, cookie = self.begin(created)
        with mock.patch.object(auth, "exchange_identity", return_value={**IDENTITY, "email": OTHER}):
            status, headers, _ = self.raw("/auth/callback?code=code&state=" + state, cookie)
        self.assertEqual(status, 302)
        self.assertEqual(headers["Location"], created["path"] + "?google=denied")
        events = login_activity.list_for(OTHER)
        self.assertEqual(len(events), 1)
        self.assertEqual((events[0]["status"], events[0]["reason"]), ("failed", "share_not_allowed"))
        self.assertEqual(user_sessions.list_for(OTHER), [])

    def test_https_share_login_sets_secure_state_and_scoped_identity_cookies(self):
        env = {"VIDORA_PUBLIC_ORIGIN": "https://video.example", "VIDORA_TRUSTED_PROXIES": "127.0.0.1",
               "VIDORA_GOOGLE_REDIRECT_URI": "https://video.example/auth/callback"}
        proxy = {"Host": "video.example", "X-Forwarded-Proto": "https", "Origin": "https://video.example"}
        with mock.patch.dict(os.environ, env):
            created = sharing.create_share(self.video["id"], OWNER, {"allowed_emails": [RECIPIENT]})
            status, headers, body = self.http("POST", created["path"] + "google", {}, headers=proxy)
            self.assertEqual(status, 200, body)
            self.assertIn("Secure", headers["Set-Cookie"])
            params = urllib.parse.parse_qs(urllib.parse.urlsplit(json.loads(body)["authorization_url"]).query)
            cookie = headers["Set-Cookie"].split(";", 1)[0]
            with mock.patch.object(auth, "exchange_identity", return_value=IDENTITY):
                status, headers, _ = self.raw("/auth/callback?code=code&state=" + params["state"][0], cookie, proxy)
            self.assertEqual(status, 302)
            self.assertEqual(headers["Strict-Transport-Security"], "max-age=31536000")
            for cookie in headers.get_all("Set-Cookie"):
                self.assertIn("Secure", cookie)
                self.assertIn("HttpOnly", cookie)
                self.assertIn("SameSite=Lax", cookie)
            identity = next(value for value in headers.get_all("Set-Cookie")
                            if value.startswith(sharing.GOOGLE_COOKIE + "="))
            self.assertIn("Path=" + created["path"], identity)

    def test_callback_rechecks_acl_and_revocation_after_google_navigation(self):
        for revoked in (False, True):
            with self.subTest(revoked=revoked):
                created = self.create(allowed_emails=[RECIPIENT])
                state, cookie = self.begin(created)
                if revoked:
                    sharing.revoke_share(self.video["id"], created["id"], OWNER)
                else:
                    sharing.update_share(self.video["id"], created["id"], OWNER,
                                         {"allowed_emails": [OTHER], "expected_settings_revision": 0})
                with mock.patch.object(auth, "exchange_identity", return_value=IDENTITY):
                    status, headers, _ = self.raw("/auth/callback?code=code&state=" + state, cookie)
                self.assertEqual(status, 302)
                self.assertEqual(headers["Location"], created["path"] + "?google=denied")
                self.assertFalse(any(value.startswith(sharing.GOOGLE_COOKIE + "=")
                                     for value in headers.get_all("Set-Cookie")))
                self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["view_count"], 0)

    def test_cookie_binding_and_state_purpose_cannot_be_forged(self):
        created = self.create(allowed_emails=[RECIPIENT])
        state, cookie = self.begin(created)
        callback = "/auth/callback?code=code&state=" + state + "&share_token=attacker&return_to=https://evil.example"
        with mock.patch.object(auth, "exchange_identity", return_value=IDENTITY) as exchange:
            self.assertEqual(self.raw(callback)[0], 400)
            self.assertEqual(self.raw(callback, auth.STATE_COOKIE_NAME + "=wrong")[0], 400)
            exchange.assert_not_called()
            status, headers, _ = self.raw(callback, cookie)
            self.assertEqual(status, 302)
            self.assertEqual(headers["Location"], created["path"])

    def test_cancelled_failed_and_denied_logins_return_to_same_share_without_credentials(self):
        created = self.create(allowed_emails=[RECIPIENT])
        cases = (("error=access_denied", None, "cancelled"), ("", None, "failed"),
                 ("code=code", {**IDENTITY, "email": OTHER}, "denied"),
                 ("code=code", ValueError("private token exchange detail"), "failed"))
        for query, result, outcome in cases:
            with self.subTest(outcome=outcome):
                state, cookie = self.begin(created)
                with mock.patch.object(auth, "exchange_identity", **(
                        {"side_effect": result} if isinstance(result, Exception) else {"return_value": result})):
                    status, headers, body = self.raw(f"/auth/callback?state={state}&{query}", cookie)
                self.assertEqual(status, 302, body)
                self.assertEqual(headers["Location"], created["path"] + "?google=" + outcome)
                self.assertFalse(any(value.startswith(sharing.GOOGLE_COOKIE + "=") for value in headers.get_all("Set-Cookie")))
                self.assertNotIn(b"private token", body)

    def test_login_limits_do_not_consume_state_on_rejected_callback(self):
        created = self.create(allowed_emails=[RECIPIENT])
        state, cookie = self.begin(created)
        with mock.patch.object(login_limits, "admit", return_value=15):
            self.assertEqual(self.raw("/auth/callback?code=code&state=" + state, cookie)[0], 429)
        self.assertEqual(auth.consume_login_state(state), {"share_token": fixtures.token_of(created)})

    def test_normal_login_remains_application_only_even_with_share_query_parameter(self):
        state = auth.new_state()
        with mock.patch.object(auth, "exchange_code", return_value="application-session") as exchange, \
                mock.patch.object(auth, "exchange_identity") as identity:
            status, headers, _ = self.raw("/auth/callback?code=code&share_token=forged&state=" + state,
                                          auth.STATE_COOKIE_NAME + "=" + state)
        self.assertEqual(status, 302)
        self.assertEqual(headers["Location"], "/workspace")
        self.assertTrue(any(value.startswith(auth.COOKIE_NAME + "=") for value in headers.get_all("Set-Cookie")))
        exchange.assert_called_once()
        identity.assert_not_called()

    def test_state_expiry_and_share_only_identity_exchange(self):
        state = auth.new_state(share_token="share-purpose")
        with mock.patch.object(auth.time, "time", return_value=auth.time.time() + auth.OAUTH_STATE_TTL_SECONDS):
            self.assertIsNone(auth.consume_login_state(state))
        responses = []
        for data in ({"access_token": "google-access"}, IDENTITY):
            reply = mock.MagicMock()
            reply.__enter__.return_value = reply
            reply.read.return_value = json.dumps(data).encode()
            responses.append(reply)
        with mock.patch.object(auth.urllib.request, "urlopen", side_effect=responses), \
                mock.patch.object(membership, "ensure_account") as admission, \
                mock.patch.object(auth, "create_session") as session:
            self.assertEqual(auth.exchange_identity("code"), IDENTITY)
        admission.assert_not_called()
        session.assert_not_called()

    def test_google_userinfo_requires_verified_email_before_identity_is_trusted(self):
        for identity in ({**IDENTITY, "email_verified": False}, {**IDENTITY, "email_verified": "true"},
                         {**IDENTITY, "sub": ""}, {**IDENTITY, "email": ""}):
            responses = []
            for data in ({"access_token": "google-access"}, identity):
                reply = mock.MagicMock()
                reply.__enter__.return_value = reply
                reply.read.return_value = json.dumps(data).encode()
                responses.append(reply)
            with self.subTest(identity=identity), \
                    mock.patch.object(auth.urllib.request, "urlopen", side_effect=responses), \
                    mock.patch.object(membership, "ensure_account") as admission, \
                    mock.patch.object(auth, "create_session") as session, \
                    mock.patch.object(auth, "_record_activity"), self.assertRaises(ValueError):
                auth.exchange_identity("code")
            admission.assert_not_called()
            session.assert_not_called()

    def test_google_start_requires_same_origin_restricted_active_share(self):
        public = self.create()
        restricted = self.create(allowed_emails=[RECIPIENT])
        self.assertEqual(self.http("POST", public["path"] + "google", {})[0], 400)
        self.assertEqual(self.http("POST", restricted["path"] + "google", {},
                                   headers={"Origin": "https://evil.example"})[0], 403)
        sharing.revoke_share(self.video["id"], restricted["id"], OWNER)
        self.assertEqual(self.http("POST", restricted["path"] + "google", {})[0], 410)

    def test_owner_settings_update_and_guest_credentials_have_separate_scopes(self):
        created = self.create()
        path = self.owner_path + "/" + created["id"]
        payload = {"label": "Updated", "expected_settings_revision": 0}
        self.assertEqual(self.http("PUT", path, payload)[0], 401)
        status, _, body = self.http("PUT", path, payload, self.owner_cookie)
        self.assertEqual(status, 200, body)
        self.assertEqual(json.loads(body)["share"]["path"], created["path"])
        self.assertEqual(self.http("PUT", path, payload, self.owner_cookie)[0], 409)
        folder_path = f"/api/folders/{self.video['folder_id']}/shares"
        status, _, body = self.http("POST", folder_path, {"video_ids": [self.video["id"]]}, self.owner_cookie)
        self.assertEqual(status, 201, body)
        folder = json.loads(body)["share"]
        update_path = folder_path + "/" + folder["id"]
        status, _, body = self.http("PUT", update_path, {"allowed_emails": [RECIPIENT],
                                   "expected_settings_revision": 0}, self.owner_cookie)
        self.assertEqual(status, 200, body)
        self.assertEqual(json.loads(body)["share"]["path"], folder["path"])
        for mixed in ({"label": "x", "expected_settings_revision": 1, "video_ids": []},
                      {"label": "x", "expected_settings_revision": 1, "notification": {}},
                      {"label": "x", "expected_settings_revision": 1, "allow_ai": True}):
            self.assertEqual(self.http("PUT", update_path, mixed, self.owner_cookie)[0], 400)

    def test_existing_application_google_session_can_verify_allowlisted_member(self):
        created = self.create(allowed_emails=[OWNER])
        status, _, body = self.http("GET", created["path"] + "info", cookie=self.owner_cookie)
        self.assertEqual(status, 200)
        self.assertTrue(json.loads(body)["google_authorized"])
        self.assertEqual(self.http("POST", created["path"] + "open", {}, self.owner_cookie)[0], 200)


class GoogleShareTurnstileTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        env = mock.patch.dict(os.environ, {
            **fixtures.AUTH_ENV, "VIDORA_TURNSTILE_ENABLED": "1",
            "VIDORA_TURNSTILE_SITE_KEY": "test-site", "VIDORA_TURNSTILE_SECRET_KEY": "test-secret",
        })
        env.start()
        self.addCleanup(env.stop)
        self.video = fixtures.seed_video()
        self.storage.objects[self.video["media_key"]] = b"fake-media"
        for cache in (auth._pending_states, auth._share_states, auth._used_challenges):
            cache.clear()
            self.addCleanup(cache.clear)

    def create(self, kind, **settings):
        if kind == "folder":
            return sharing.create_share(None, OWNER, {"video_ids": [self.video["id"]], **settings},
                                        folder_id=self.video["folder_id"])
        return sharing.create_share(self.video["id"], OWNER, settings)

    def raw(self, method, path, payload=None, headers=None):
        connection = http.client.HTTPConnection(*self.httpd.server_address, timeout=10)
        try:
            body = json.dumps(payload).encode() if payload is not None else None
            connection.request(method, path, body=body, headers={"Content-Type": "application/json", **(headers or {})})
            response = connection.getresponse()
            return response.status, response.headers, response.read()
        finally:
            connection.close()

    def assert_no_authorization(self, status, headers, body, expected=403):
        self.assertEqual(status, expected, body)
        self.assertNotIn("Set-Cookie", headers)
        self.assertNotIn("authorization_url", json.loads(body))
        self.assertFalse(auth._pending_states)
        self.assertFalse(auth._share_states)

    def test_video_and_folder_verification_pages_only_relax_the_login_page_csp(self):
        with mock.patch.object(auth, "verify_turnstile") as verify:
            for kind in ("video", "folder"):
                with self.subTest(kind=kind):
                    created = self.create(kind, allowed_emails=[RECIPIENT])
                    path = created["path"] + "login"
                    status, headers, body = self.raw("GET", path + "?return_to=https://evil.example/")
                    self.assertEqual(status, 200, body)
                    self.assertIn('id="loginChallenge"', body.decode())
                    self.assertIn('src="/static/login.js"', body.decode())
                    self.assertNotIn(RECIPIENT.encode(), body)
                    self.assertNotIn(self.video["title"].encode(), body)
                    self.assertNotIn("Set-Cookie", headers)
                    csp = headers["Content-Security-Policy"]
                    for directive in ("script-src 'self'", "connect-src 'self'", "frame-src"):
                        self.assertIn(directive + " https://challenges.cloudflare.com", csp)
                    self.assertIn("default-src 'none'", csp)
                    self.assertIn("frame-ancestors 'none'", csp)
                    self.assertNotIn("unsafe-inline", csp)
                    self.assertEqual(headers["Cache-Control"], "no-store")
                    self.assertEqual(headers["Referrer-Policy"], "no-referrer")
                    self.assertIn("noindex", headers["X-Robots-Tag"])
                    status, headers, _ = self.raw("GET", path + "/")
                    self.assertEqual((status, headers["Location"]), (302, path))
                    for suffix in ("", "info", "google"):
                        _, headers, _ = self.raw("GET", created["path"] + suffix)
                        self.assertNotIn("challenges.cloudflare.com", headers["Content-Security-Policy"])
            verify.assert_not_called()
        self.assertFalse(auth._pending_states)
        self.assertFalse(auth._share_states)

    def test_missing_or_invalid_challenge_cannot_issue_share_oauth_state(self):
        payloads = ({}, {"turnstile_token": "wrong-field"}, {"cf-turnstile-response": []},
                    {"cf-turnstile-response": "x" * 2049})
        with mock.patch.object(auth.urllib.request, "urlopen") as remote:
            for kind in ("video", "folder"):
                created = self.create(kind, allowed_emails=[RECIPIENT])
                for index, payload in enumerate(payloads):
                    with self.subTest(kind=kind, case=index):
                        self.assert_no_authorization(*self.raw("POST", created["path"] + "google", payload))
            remote.assert_not_called()

    def test_failed_expired_or_unavailable_challenges_fail_closed_for_both_share_types(self):
        failures = (siteverify(success=False), siteverify(hostname="evil.example"), siteverify(action="other"),
                    siteverify(challenge_ts="2000-01-01T00:00:00Z"), TimeoutError("siteverify unavailable"))
        for kind in ("video", "folder"):
            created = self.create(kind, allowed_emails=[RECIPIENT])
            for index, failure in enumerate(failures):
                with self.subTest(kind=kind, case=index), mock.patch.object(
                        auth.urllib.request, "urlopen", side_effect=[failure]) as remote:
                    self.assert_no_authorization(*self.raw("POST", created["path"] + "google",
                                                         {"cf-turnstile-response": f"{kind}-failed-{index}"}))
                    remote.assert_called_once()

    def test_successful_challenge_preserves_callback_scope_and_cannot_be_replayed(self):
        shares = [self.create(kind, allowed_emails=[RECIPIENT]) for kind in ("video", "folder")]
        for index, created in enumerate(shares):
            payload = {"cf-turnstile-response": f"valid-share-{index}", "email": OWNER,
                       "share_token": "forged", "return_to": "https://evil.example/"}
            with self.subTest(kind=("video", "folder")[index]), mock.patch.object(
                    auth.urllib.request, "urlopen", return_value=siteverify()) as remote:
                status, headers, body = self.raw("POST", created["path"] + "google", payload)
                self.assertEqual(status, 200, body)
                request = remote.call_args.args[0]
                self.assertEqual(request.full_url, "https://challenges.cloudflare.com/turnstile/v0/siteverify")
                self.assertEqual(urllib.parse.parse_qs(request.data.decode()), {
                    "secret": ["test-secret"], "response": [payload["cf-turnstile-response"]]})
                params = urllib.parse.parse_qs(urllib.parse.urlsplit(json.loads(body)["authorization_url"]).query)
                self.assertEqual(params["prompt"], ["select_account"])
                state_cookie = headers["Set-Cookie"].split(";", 1)[0]
                with mock.patch.object(auth, "exchange_identity", return_value=IDENTITY):
                    status, headers, body = self.raw("GET", "/auth/callback?code=code&state=" + params["state"][0],
                                                     headers={"Cookie": state_cookie})
                self.assertEqual(status, 302, body)
                self.assertEqual(headers["Location"], created["path"])
                cookies = headers.get_all("Set-Cookie")
                self.assertFalse(any(cookie.startswith(auth.COOKIE_NAME + "=") for cookie in cookies))
                google = next(cookie for cookie in cookies if cookie.startswith(sharing.GOOGLE_COOKIE + "="))
                self.assertIn("Path=" + created["path"], google)
                self.assertIn("HttpOnly", google)
                cookie = {"Cookie": google.split(";", 1)[0]}
                self.assertTrue(json.loads(self.raw("GET", created["path"] + "info", headers=cookie)[2])["google_authorized"])
                self.assertEqual(self.raw("POST", created["path"] + "open", {}, cookie)[0], 200)
                for path in ("/api/videos", "/api/admin/overview"):
                    self.assertEqual(self.raw("GET", path, headers=cookie)[0], 401)
                for share in (created, shares[1 - index]):
                    self.assert_no_authorization(*self.raw("POST", share["path"] + "google", payload))
                remote.assert_called_once()

    def test_share_login_rate_limit_rejects_before_consuming_the_challenge(self):
        created = [self.create(kind, allowed_emails=[RECIPIENT]) for kind in ("video", "folder")]
        payload = {"cf-turnstile-response": "rate-limited-share"}
        with mock.patch.object(login_limits, "admit", return_value=15), mock.patch.object(
                auth.urllib.request, "urlopen") as remote:
            for share in created:
                status, headers, body = self.raw("POST", share["path"] + "google", payload)
                self.assert_no_authorization(status, headers, body, expected=429)
                self.assertEqual(headers["Retry-After"], "15")
            remote.assert_not_called()
        with mock.patch.object(auth.urllib.request, "urlopen", return_value=siteverify()) as remote:
            self.assertEqual(self.raw("POST", created[0]["path"] + "google", payload)[0], 200)
            remote.assert_called_once()

    def test_explicitly_disabled_turnstile_keeps_scoped_google_login_compatible(self):
        with mock.patch.dict(os.environ, {"VIDORA_TURNSTILE_ENABLED": "0"}), mock.patch.object(
                auth.urllib.request, "urlopen") as remote:
            for kind in ("video", "folder"):
                created = self.create(kind, allowed_emails=[RECIPIENT])
                status, headers, body = self.raw("POST", created["path"] + "google", {})
                self.assertEqual(status, 200, body)
                self.assertIn("authorization_url", json.loads(body))
                self.assertIn(auth.STATE_COOKIE_NAME + "=", headers["Set-Cookie"])
            remote.assert_not_called()

    def test_login_page_and_google_start_still_check_share_eligibility_and_origin(self):
        with mock.patch.object(auth.urllib.request, "urlopen") as remote:
            for kind in ("video", "folder"):
                public = self.create(kind)
                status, headers, _ = self.raw("GET", public["path"] + "login")
                self.assertEqual((status, headers["Location"]), (302, public["path"]))
                self.assert_no_authorization(*self.raw("POST", public["path"] + "google",
                                                     {"cf-turnstile-response": "unused-public"}), expected=400)
                restricted = self.create(kind, allowed_emails=[RECIPIENT])
                self.assert_no_authorization(*self.raw("POST", restricted["path"] + "google",
                                                     {"cf-turnstile-response": "unused-origin"},
                                                     {"Origin": "https://evil.example"}))
                sharing.revoke_share(self.video["id"] if kind == "video" else None, restricted["id"], OWNER,
                                     folder_id=self.video["folder_id"] if kind == "folder" else None)
                self.assert_no_authorization(*self.raw("GET", restricted["path"] + "login"), expected=410)
                self.assert_no_authorization(*self.raw("POST", restricted["path"] + "google",
                                                     {"cf-turnstile-response": "unused-revoked"}), expected=410)
            remote.assert_not_called()


class GoogleSharingMigrationTests(StoreTestCase):
    def test_upgrade_expires_legacy_otp_grants_but_preserves_public_grants_and_statistics(self):
        directory = self.data_dir / "legacy"
        with mock.patch.multiple(store, DATA_DIR=directory, DB_PATH=directory / "vidora.sqlite3"):
            with mock.patch.multiple(migrations, MIGRATIONS=migrations.MIGRATIONS[:35], LATEST_VERSION=35):
                store.initialize()
                video = fixtures.seed_video()
                with store.connect() as db:
                    for share_id, recipients in (("restricted", [RECIPIENT]), ("public", [])):
                        db.execute("INSERT INTO video_shares(id, video_id, owner, token_hash, source_version, "
                                   "allowed_emails_json, view_count, created_at) VALUES (?, ?, ?, ?, 1, ?, 3, ?)",
                                   (share_id, video["id"], OWNER, share_id + "-hash", json.dumps(recipients), sharing._now()))
                        db.execute("INSERT INTO share_views(session_hash, share_id, viewer_email, created_at, expires_at) "
                                   "VALUES (?, ?, ?, ?, ?)", (share_id, share_id, RECIPIENT, sharing._now(), sharing._now() + 600))
                    db.execute("INSERT INTO share_challenges(id_hash, share_id, email, code_hash, created_at, expires_at) "
                               "VALUES ('old-code', 'restricted', ?, 'hash', 1, 9999999999)", (RECIPIENT,))
            store.initialize()
            store.initialize()
            with store.connect() as db:
                rows = {row["share_id"]: row["expires_at"] for row in db.execute("SELECT * FROM share_views")}
                self.assertEqual(rows["restricted"], 0)
                self.assertGreater(rows["public"], sharing._now())
                self.assertEqual(db.execute("SELECT COUNT(*) FROM share_challenges").fetchone()[0], 0)
                self.assertEqual([row[0] for row in db.execute("SELECT view_count FROM video_shares")], [3, 3])
                self.assertEqual([row[0] for row in db.execute("SELECT settings_revision FROM video_shares")], [0, 0])
                self.assertEqual(db.execute("PRAGMA foreign_key_check").fetchall(), [])
