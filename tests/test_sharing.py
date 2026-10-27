import io
import json
import os
import secrets
import uuid
import urllib.error
import urllib.request
from concurrent.futures import ThreadPoolExecutor
from unittest import mock

from vidora import admin, auth, captions, migrations, server, sharing, store
from vidora.subtitle_layout import layout_segment

from .helpers import ApiTestCase, StoreTestCase


OWNER = "alice@example.com"
OTHER = "bob@example.com"
RECIPIENT = "guest@example.net"
AUTH_ENV = {
    "VIDORA_GOOGLE_CLIENT_ID": "client",
    "VIDORA_GOOGLE_CLIENT_SECRET": "test-secret",
    "VIDORA_GOOGLE_REDIRECT_URI": "http://localhost/auth/callback",
    "VIDORA_SESSION_SECRET": "s" * 40,
    "VIDORA_AUTH_ALLOWED_EMAILS": f"{OWNER},{OTHER}",
    "VIDORA_SMTP_HOST": "smtp.example.net",
    "VIDORA_SMTP_FROM": "vidora@example.net",
    "VIDORA_SMTP_PORT": "587",
    "VIDORA_SMTP_SECURITY": "starttls",
    "VIDORA_SMTP_USERNAME": "test-user",
    "VIDORA_SMTP_PASSWORD": "test-password",
}


def seed_video(owner=OWNER):
    video = store.create_video("Private source title", owner=owner)
    store.replace_media(video["id"], "private.mp4", f"{owner}/private.mp4", "video/mp4")
    store.update_video(video["id"], {"translated_title": "私密影片", "source_url": "https://example.com/private"}, owner=owner)
    store.replace_segments(video["id"], [{"start_ms": 0, "end_ms": 1000, "source_text": "Hello", "translated_text": "你好"}], owner=owner)
    return store.get_video(video["id"], owner=owner)


def token_of(created):
    return created["path"].split("/")[2]


class SharingStoreTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, AUTH_ENV)
        patcher.start()
        self.addCleanup(patcher.stop)
        self.video = seed_video()
        self.foreign = seed_video(OTHER)
        self.sender = mock.patch.object(sharing, "send_code")
        self.sent = self.sender.start()
        self.addCleanup(self.sender.stop)

    def create(self, **settings):
        return sharing.create_share(self.video["id"], OWNER, settings)

    def test_opaque_link_and_password_are_never_stored_in_clear(self):
        created = self.create(password="correct password", label="Client")
        token = token_of(created)
        self.assertRegex(token, "^" + sharing.TOKEN_PATTERN + "$")
        with store.connect() as db:
            row = dict(db.execute("SELECT * FROM video_shares WHERE id = ?", (created["id"],)).fetchone())
        self.assertNotIn(token, json.dumps(row))
        self.assertNotIn("correct password", json.dumps(row))
        self.assertEqual(row["token_hash"], sharing._hash(token))
        self.assertTrue(sharing._password_matches("correct password", row["password_hash"]))
        listed = sharing.list_shares(self.video["id"], OWNER)[0]
        self.assertTrue(listed["password_protected"])
        self.assertEqual(listed["path"], created["path"])
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["path"], created["path"])
        for key in ("token", "token_hash", "password", "password_hash", "video_id", "media_key"):
            self.assertNotIn(key, listed)

    def legacy_share(self, **settings):
        created = self.create(**settings)
        legacy = secrets.token_urlsafe(32)
        with store.connect() as db:
            db.execute("UPDATE video_shares SET token_hash = ? WHERE id = ?", (sharing._hash(legacy), created["id"]))
        return created, legacy

    def test_legacy_random_link_and_repeatable_alias_share_limits_sessions_and_revocation(self):
        created, legacy = self.legacy_share(max_views=2, password="correct password", label="Legacy")
        alias = token_of(sharing.list_shares(self.video["id"], OWNER)[0])
        self.assertNotEqual(alias, legacy)
        self.assertEqual(alias, token_of(created))
        first = sharing.open_view(legacy, {"password": "correct password"}, "client")
        second = sharing.open_view(alias, {"password": "correct password"}, "client")
        for token in (legacy, alias):
            sharing.authorized_view(token, first["session"])
            sharing.authorized_view(token, second["session"])
            with self.assertRaises(sharing.ShareError) as caught:
                sharing.open_view(token, {"password": "correct password"}, "client")
            self.assertEqual(caught.exception.status, 410)
        row = sharing.list_shares(self.video["id"], OWNER)[0]
        self.assertEqual(row["id"], created["id"])
        self.assertEqual(row["label"], "Legacy")
        self.assertEqual(row["view_count"], 2)
        self.assertEqual(sum(day["views"] for day in row["daily_views"]), 2)
        sharing.revoke_share(self.video["id"], created["id"], OWNER)
        for token in (legacy, alias):
            with self.assertRaises(sharing.ShareError) as caught:
                sharing.authorized_view(token, first["session"])
            self.assertEqual(caught.exception.status, 410)

    def test_aliases_share_password_attempt_rate_limit(self):
        created, legacy = self.legacy_share(password="correct password")
        alias = token_of(created)
        for index in range(10):
            with self.assertRaises(sharing.ShareError) as caught:
                sharing.open_view(legacy if index % 2 else alias, {"password": "wrong password"}, "client")
            self.assertEqual(caught.exception.status, 403)
        for token in (legacy, alias):
            with self.assertRaises(sharing.ShareError) as caught:
                sharing.open_view(token, {"password": "correct password"}, "client")
            self.assertEqual(caught.exception.status, 429)

    def test_otp_challenge_is_single_use_across_legacy_and_alias_urls(self):
        created, legacy = self.legacy_share(allowed_emails=[RECIPIENT])
        challenge = sharing.request_code(legacy, {"email": RECIPIENT}, "client")["challenge"]
        payload = {"email": RECIPIENT, "challenge": challenge, "code": self.sent.call_args.args[1]}
        view = sharing.open_view(token_of(created), payload, "client")
        sharing.authorized_view(legacy, view["session"])
        with self.assertRaises(sharing.ShareError) as caught:
            sharing.open_view(legacy, payload, "client")
        self.assertEqual(caught.exception.status, 403)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["view_count"], 1)

    def test_signed_alias_rejects_tampering_invalid_encoding_and_unknown_share(self):
        created, _ = self.legacy_share()
        token = token_of(created)
        tokens = ["", "a" * 42, "a" * 44, "!" * 43, None,
                  ("A" if token[0] != "A" else "B") + token[1:],
                  token[:-2] + ("A" if token[-2] != "A" else "B") + token[-1],
                  sharing._share_token(str(uuid.uuid4()))]
        alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
        tokens.append(token[:-1] + alphabet[alphabet.index(token[-1]) + 1])
        for invalid in tokens:
            with self.subTest(token=invalid), self.assertRaises(sharing.ShareError) as caught:
                sharing.share_info(invalid)
            self.assertEqual(caught.exception.status, 404)

    def test_secret_rotation_changes_alias_but_preserves_original_hashed_link(self):
        created = self.create()
        original = token_of(created)
        with mock.patch.dict(os.environ, {"VIDORA_SESSION_SECRET": "t" * 40}):
            changed = token_of(sharing.list_shares(self.video["id"], OWNER)[0])
            self.assertNotEqual(changed, original)
            sharing.share_info(original)
            access = sharing.open_view(changed, {}, "client")
            sharing.authorized_view(original, access["session"])
        sharing.share_info(original)
        with self.assertRaises(sharing.ShareError) as caught:
            sharing.share_info(changed)
        self.assertEqual(caught.exception.status, 404)

    def test_owner_scope_applies_to_create_list_and_revoke(self):
        created = self.create()
        with self.assertRaises(sharing.ShareError) as caught:
            sharing.create_share(self.foreign["id"], OWNER, {})
        self.assertEqual(caught.exception.status, 404)
        self.assertEqual(sharing.list_shares(self.video["id"], OTHER), [])
        with self.assertRaises(sharing.ShareError):
            sharing.revoke_share(self.video["id"], created["id"], OTHER)
        sharing.share_info(token_of(created))

    def test_local_unauthenticated_mode_cannot_enable_external_shares(self):
        with mock.patch.dict(os.environ, {"VIDORA_GOOGLE_CLIENT_ID": ""}):
            self.assertFalse(sharing.enabled())
            with self.assertRaises(sharing.ShareError) as caught:
                self.create()
        self.assertEqual(caught.exception.status, 503)
        for key in ("VIDORA_GOOGLE_CLIENT_SECRET", "VIDORA_GOOGLE_REDIRECT_URI", "VIDORA_SESSION_SECRET"):
            with self.subTest(key=key), mock.patch.dict(os.environ, {key: ""}):
                self.assertFalse(sharing.enabled())

    def test_settings_validation_and_timezone_normalization(self):
        bad = ({"password": "short"}, {"password": 123}, {"max_views": 0}, {"max_views": True},
               {"max_views": "5"}, {"max_views": 1_000_001}, {"allowed_emails": "x@y.net"},
               {"allowed_emails": ["bad\n@example.net"]}, {"allowed_emails": [RECIPIENT] * 21},
               {"expires_at": "2999-01-01T00:00:00"}, {"expires_at": "2000-01-01T00:00:00Z"},
               {"watermark_enabled": "true"}, {"subtitles_enabled": 1}, {"label": "x" * 81})
        for settings in bad:
            with self.subTest(settings=settings), self.assertRaises(sharing.ShareError):
                self.create(**settings)
        created = self.create(expires_at="2999-01-01T08:00:00+08:00", allowed_emails=[RECIPIENT.upper(), RECIPIENT])
        self.assertEqual(created["expires_at"], "2999-01-01T00:00:00+00:00")
        self.assertEqual(created["allowed_emails"], [RECIPIENT])

    def test_expiry_revocation_source_change_and_disabled_owner_reject_existing_views(self):
        for reason in ("expiry", "revocation", "source", "disabled"):
            with self.subTest(reason=reason):
                created = self.create()
                token = token_of(created)
                access = sharing.open_view(token, {}, "127.0.0.1")
                with store.connect() as db:
                    if reason == "expiry":
                        db.execute("UPDATE video_shares SET expires_at = ? WHERE id = ?", (sharing._now(), created["id"]))
                    elif reason == "revocation":
                        db.execute("UPDATE video_shares SET revoked_at = ? WHERE id = ?", (sharing._now(), created["id"]))
                    elif reason == "source":
                        db.execute("UPDATE videos SET current_source_version = current_source_version + 1 WHERE id = ?", (self.video["id"],))
                    else:
                        db.execute("INSERT INTO admin_users(email, source, enabled, created_at, updated_at) "
                                   "VALUES (?, 'database', 0, ?, ?)", (OWNER, store._now(), store._now()))
                with self.assertRaises(sharing.ShareError) as caught:
                    sharing.authorized_view(token, access["session"])
                self.assertEqual(caught.exception.status, 410)

    def test_view_cap_is_atomic_and_existing_view_can_continue(self):
        created = self.create(max_views=1)
        token = token_of(created)

        def attempt(index):
            try:
                return sharing.open_view(token, {}, f"client-{index}")
            except sharing.ShareError as error:
                return error.status

        with ThreadPoolExecutor(max_workers=6) as pool:
            results = list(pool.map(attempt, range(6)))
        successes = [result for result in results if isinstance(result, dict)]
        self.assertEqual(len(successes), 1, results)
        self.assertEqual([result for result in results if isinstance(result, int)], [410] * 5)
        sharing.authorized_view(token, successes[0]["session"])
        listed = sharing.list_shares(self.video["id"], OWNER)[0]
        self.assertEqual(listed["view_count"], 1)
        self.assertEqual(listed["status"], "exhausted")
        self.assertEqual(sum(day["views"] for day in listed["daily_views"]), 1)

    def test_each_open_counts_but_media_authorization_does_not(self):
        created = self.create()
        token = token_of(created)
        first = sharing.open_view(token, {}, "same-client")
        second = sharing.open_view(token, {}, "same-client")
        for _ in range(4):
            sharing.authorized_view(token, first["session"])
            sharing.authorized_view(token, second["session"])
        row = sharing.list_shares(self.video["id"], OWNER)[0]
        self.assertEqual(row["view_count"], 2)
        self.assertEqual(len(row["recent_views"]), 2)
        with store.connect() as db:
            raw = str([tuple(r) for r in db.execute("SELECT * FROM share_views")])
        self.assertNotIn(first["session"], raw)
        self.assertNotIn(second["session"], raw)

    def test_sessions_are_scoped_to_one_link_and_have_a_ttl(self):
        first, second = self.create(), self.create()
        access = sharing.open_view(token_of(first), {}, "client")
        with self.assertRaises(sharing.ShareError) as caught:
            sharing.authorized_view(token_of(second), access["session"])
        self.assertEqual(caught.exception.status, 401)
        with mock.patch.object(sharing, "_now", return_value=access["expires_at"]):
            with self.assertRaises(sharing.ShareError) as caught:
                sharing.authorized_view(token_of(first), access["session"])
        self.assertEqual(caught.exception.status, 401)

    def test_view_expiry_is_clamped_and_history_cleanup_keeps_lifetime_total(self):
        from datetime import datetime, timezone
        now = sharing._now()
        deadline = datetime.fromtimestamp(now + 120, timezone.utc).isoformat()
        created = self.create(expires_at=deadline)
        token = token_of(created)
        access = sharing.open_view(token, {}, "client")
        self.assertEqual(access["expires_at"], now + 120)
        old = now - (sharing.HISTORY_DAYS + 1) * 86400
        with store.connect() as db:
            db.execute("UPDATE share_views SET created_at = ?, expires_at = ?", (old, old + 1))
            db.execute("UPDATE share_daily_views SET day = ?", (sharing._iso(old)[:10],))
            db.execute("INSERT INTO share_rate_limits(key_hash, count, expires_at) VALUES ('expired', 1, ?)", (old,))
        sharing.open_view(token, {}, "client")
        listed = sharing.list_shares(self.video["id"], OWNER)[0]
        self.assertEqual(listed["view_count"], 2)
        self.assertEqual(len(listed["recent_views"]), 1)
        self.assertEqual(sum(day["views"] for day in listed["daily_views"]), 1)
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT COUNT(*) FROM share_views").fetchone()[0], 1)
            self.assertIsNone(db.execute("SELECT key_hash FROM share_rate_limits WHERE key_hash='expired'").fetchone())

    def test_daily_history_includes_exactly_thirty_utc_dates(self):
        created = self.create()
        now = sharing._now()
        with store.connect() as db:
            for days in range(31):
                db.execute("INSERT INTO share_daily_views(share_id, day, views) VALUES (?, ?, 1)",
                           (created["id"], sharing._iso(now - days * 86400)[:10]))
        listed = sharing.list_shares(self.video["id"], OWNER)[0]
        self.assertEqual(len(listed["daily_views"]), 30)
        sharing.open_view(token_of(created), {}, "client")
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT COUNT(*) FROM share_daily_views").fetchone()[0], 30)

    def test_upgrade_from_v22_preserves_video_and_adds_sharing_tables(self):
        legacy_dir = self.data_dir / "legacy"
        with mock.patch.multiple(store, DATA_DIR=legacy_dir, DB_PATH=legacy_dir / "vidora.sqlite3"):
            with mock.patch.multiple(migrations, MIGRATIONS=migrations.MIGRATIONS[:22], LATEST_VERSION=22):
                store.initialize()
                with store.connect() as db:
                    db.execute("INSERT INTO folders(id, name, owner, created_at, updated_at) VALUES ('old-folder', 'Old', ?, '', '')", (OWNER,))
                    db.execute("INSERT INTO videos(id, folder_id, owner, title, settings_json, created_at) VALUES ('old-video', 'old-folder', ?, 'Private source title', '{}', '')", (OWNER,))
            store.initialize()
            self.assertEqual(store.get_video("old-video", owner=OWNER)["title"], "Private source title")
            store.replace_media("old-video", "private.mp4", "private.mp4", "video/mp4")
            sharing.create_share("old-video", OWNER, {})
            self.assertTrue(list(store.DATA_DIR.glob("backups/vidora-v22-*.sqlite3")))

    def test_password_failure_does_not_consume_view_and_is_rate_limited(self):
        created = self.create(password="correct password")
        token = token_of(created)
        with mock.patch.object(sharing, "_password_matches", return_value=False):
            for _ in range(10):
                with self.assertRaises(sharing.ShareError) as caught:
                    sharing.open_view(token, {"password": "wrong"}, "client")
                self.assertEqual(caught.exception.status, 403)
            with self.assertRaises(sharing.ShareError) as caught:
                sharing.open_view(token, {"password": "wrong"}, "client")
            self.assertEqual(caught.exception.status, 429)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["view_count"], 0)
        access = sharing.open_view(token, {"password": "correct password"}, "another-client")
        self.assertEqual(access["share"]["id"], created["id"])

    def test_email_otp_is_one_use_scoped_and_not_an_application_account(self):
        created = self.create(allowed_emails=[RECIPIENT])
        token = token_of(created)
        challenge = sharing.request_code(token, {"email": RECIPIENT}, "client")["challenge"]
        code = self.sent.call_args.args[1]
        self.assertRegex(code, r"^[0-9]{6}$")
        payload = {"email": RECIPIENT, "code": code, "challenge": challenge}
        with store.connect() as db:
            raw = str([tuple(r) for r in db.execute("SELECT * FROM share_challenges")])
        self.assertNotIn(challenge, raw)
        self.assertNotIn(code, raw)
        access = sharing.open_view(token, payload, "client")
        self.assertEqual(access["viewer_email"], RECIPIENT)
        self.assertFalse(admin.account_allowed(RECIPIENT, auth.allowed_emails()))
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["recent_views"][0]["email"], "g***@example.net")
        with self.assertRaises(sharing.ShareError) as caught:
            sharing.open_view(token, payload, "client")
        self.assertEqual(caught.exception.status, 403)

    def test_one_otp_cannot_admit_multiple_concurrent_views(self):
        created = self.create(allowed_emails=[RECIPIENT])
        token = token_of(created)
        challenge = sharing.request_code(token, {"email": RECIPIENT}, "client")["challenge"]
        payload = {"email": RECIPIENT, "challenge": challenge, "code": self.sent.call_args.args[1]}

        def attempt(index):
            try:
                sharing.open_view(token, payload, f"client-{index}")
                return 200
            except sharing.ShareError as error:
                return error.status

        with ThreadPoolExecutor(max_workers=6) as pool:
            results = list(pool.map(attempt, range(6)))
        self.assertEqual(results.count(200), 1, results)
        self.assertEqual(results.count(403), 5, results)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["view_count"], 1)

    def test_otp_attempts_are_persisted_and_exhausted_after_five_failures(self):
        created = self.create(allowed_emails=[RECIPIENT])
        token = token_of(created)
        challenge = sharing.request_code(token, {"email": RECIPIENT}, "client")["challenge"]
        code = self.sent.call_args.args[1]
        wrong = "111111" if code != "111111" else "222222"
        for _ in range(5):
            with self.assertRaises(sharing.ShareError):
                sharing.open_view(token, {"email": RECIPIENT, "challenge": challenge, "code": wrong}, "client")
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT attempts FROM share_challenges").fetchone()[0], 5)
        with self.assertRaises(sharing.ShareError):
            sharing.open_view(token, {"email": RECIPIENT, "challenge": challenge, "code": code}, "client")
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["view_count"], 0)

    def test_otp_expires_and_cannot_be_used_for_other_share_or_email(self):
        created, other = self.create(allowed_emails=[RECIPIENT]), self.create(allowed_emails=[RECIPIENT])
        token = token_of(created)
        challenge = sharing.request_code(token, {"email": RECIPIENT}, "client")["challenge"]
        code = self.sent.call_args.args[1]
        payload = {"email": RECIPIENT, "challenge": challenge, "code": code}
        with self.assertRaises(sharing.ShareError):
            sharing.open_view(token_of(other), payload, "client")
        with self.assertRaises(sharing.ShareError):
            sharing.open_view(token, {**payload, "email": "another@example.net"}, "client")
        with mock.patch.object(sharing, "_now", return_value=sharing._now() + sharing.CODE_TTL):
            with self.assertRaises(sharing.ShareError):
                sharing.open_view(token, payload, "client")

    def test_unknown_recipient_gets_generic_reply_but_no_email(self):
        created = self.create(allowed_emails=[RECIPIENT])
        token = token_of(created)
        result = sharing.request_code(token, {"email": "outsider@example.net"}, "client")
        self.assertEqual(result["message"], sharing.GENERIC_CODE_MESSAGE)
        self.assertRegex(result["challenge"], "^" + sharing.TOKEN_PATTERN + "$")
        self.sent.assert_not_called()
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT COUNT(*) FROM share_challenges").fetchone()[0], 0)
        with self.assertRaises(sharing.ShareError):
            sharing.open_view(token, {"email": "outsider@example.net", "code": "000000", "challenge": result["challenge"]}, "client")

    def test_smtp_failure_is_generic_and_removes_unusable_challenge(self):
        created = self.create(allowed_emails=[RECIPIENT])
        self.sent.side_effect = OSError("smtp credential secret detail")
        with self.assertRaises(sharing.ShareError) as caught:
            sharing.request_code(token_of(created), {"email": RECIPIENT}, "client")
        self.assertEqual(caught.exception.status, 503)
        self.assertNotIn("credential", str(caught.exception))
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT COUNT(*) FROM share_challenges").fetchone()[0], 0)

    def test_resending_codes_is_rate_limited_and_needs_password(self):
        created = self.create(allowed_emails=[RECIPIENT], password="correct password")
        token = token_of(created)
        with self.assertRaises(sharing.ShareError):
            sharing.request_code(token, {"email": RECIPIENT, "password": "wrong"}, "client")
        self.sent.assert_not_called()
        payload = {"email": RECIPIENT, "password": "correct password"}
        sharing.request_code(token, payload, "client")
        with self.assertRaises(sharing.ShareError) as caught:
            sharing.request_code(token, payload, "client")
        self.assertEqual(caught.exception.status, 429)
        self.assertEqual(self.sent.call_count, 1)

    def test_missing_smtp_disables_email_only_not_basic_sharing(self):
        with mock.patch.dict(os.environ, {"VIDORA_SMTP_HOST": ""}):
            self.assertFalse(sharing.email_available())
            self.create()
            with self.assertRaises(sharing.ShareError) as caught:
                self.create(allowed_emails=[RECIPIENT])
        self.assertEqual(caught.exception.status, 503)

    def test_deleting_video_cascades_all_sharing_data(self):
        created = self.create(allowed_emails=[RECIPIENT])
        token = token_of(created)
        challenge = sharing.request_code(token, {"email": RECIPIENT}, "client")["challenge"]
        sharing.open_view(token, {"email": RECIPIENT, "code": self.sent.call_args.args[1], "challenge": challenge}, "client")
        store.delete_video(self.video["id"], owner=OWNER)
        with store.connect() as db:
            for table in ("video_shares", "share_views", "share_daily_views", "share_challenges"):
                self.assertEqual(db.execute(f"SELECT COUNT(*) FROM {table}").fetchone()[0], 0)
        with self.assertRaises(sharing.ShareError):
            sharing.share_info(token)

    def test_logs_redact_share_link_secrets(self):
        token = token_of(self.create())
        self.assertNotIn(token, store.redact(f'GET /s/{token}/media?foo=bar HTTP/1.1'))
        self.assertNotIn(token, store.redact(f'https://example.net/s/{token}/'))


class SharingRouteTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, AUTH_ENV)
        patcher.start()
        self.addCleanup(patcher.stop)
        self.video = seed_video()
        self.storage.objects[self.video["media_key"]] = b"0123456789abcdef"
        self.owner_cookie = f"{auth.COOKIE_NAME}={auth.create_session(OWNER, 'owner')}"
        self.owner_path = f"/api/videos/{self.video['id']}/shares"

    def http(self, method, path, payload=None, cookie="", headers=None):
        request_headers = {"Content-Type": "application/json", **(headers or {})}
        if cookie:
            request_headers["Cookie"] = cookie
        request = urllib.request.Request(self.base_url + path, method=method,
                                         data=json.dumps(payload).encode() if payload is not None else None,
                                         headers=request_headers)
        try:
            response = urllib.request.urlopen(request, timeout=10)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            return response.status, response.headers, response.read()

    def create(self, **settings):
        status, _, body = self.http("POST", self.owner_path, settings, self.owner_cookie)
        self.assertEqual(status, 201, body)
        return json.loads(body)["share"]

    def open(self, created, payload=None):
        status, headers, body = self.http("POST", created["path"] + "open", payload or {})
        self.assertEqual(status, 200, body)
        cookie = headers.get("Set-Cookie").split(";", 1)[0]
        return json.loads(body)["view"], cookie, headers

    def test_guest_cannot_access_any_internal_read_or_mutation_api(self):
        created = self.create()
        _, cookie, _ = self.open(created)
        for method, path, body in (
            ("GET", "/api/videos", None), ("GET", f"/api/videos/{self.video['id']}", None),
            ("GET", f"/media/{self.video['id']}", None), ("GET", self.owner_path, None),
            ("GET", "/api/admin/overview", None), ("POST", "/api/upload", {}),
            ("POST", "/api/videos", {"title": "new"}),
            ("POST", f"/api/videos/{self.video['id']}/ask", {"question": "hi"}),
            ("POST", f"/api/videos/{self.video['id']}/jobs", {"kind": "summarize"}),
            ("PUT", f"/api/videos/{self.video['id']}", {"title": "changed"}),
            ("DELETE", f"/api/videos/{self.video['id']}", None),
            ("POST", self.owner_path, {}),
        ):
            with self.subTest(method=method, path=path):
                status, _, _ = self.http(method, path, body, cookie)
                self.assertEqual(status, 401)
        self.assertEqual(store.get_video(self.video["id"])["title"], "Private source title")

    def test_metadata_is_minimal_until_unlock_and_view_has_only_granted_caption_identifiers(self):
        created = self.create(password="correct password", allowed_emails=[RECIPIENT])
        status, headers, body = self.http("GET", created["path"] + "info")
        self.assertEqual(status, 200)
        self.assertEqual(json.loads(body), {"password_required": True, "email_required": True})
        self.assertNotIn(RECIPIENT.encode(), body)
        plain = self.create()
        view, _, _ = self.open(plain)
        self.assertEqual(view["title"], "Private source title")
        self.assertEqual(len(view["caption_tracks"]), 3)
        encoded = json.dumps(view)
        for value in (self.video["media_key"], "source_url", "summary", "speaker", "word_timings", "glossary", OWNER):
            self.assertNotIn(value, encoded)
        self.assertEqual(view["captions"]["preference_scope"], {"share_id": plain["id"], "video_id": self.video["id"]})
        self.assertEqual(set(view["captions"]["segments"][0]), {
            "id", "ordinal", "start_ms", "end_ms", "source_text", "translated_text"})
        self.assertEqual(headers.get("Cache-Control"), "no-store")
        self.assertEqual(headers.get("Referrer-Policy"), "no-referrer")
        self.assertIn("frame-ancestors 'none'", headers.get("Content-Security-Policy"))

    def test_media_and_subtitles_require_guest_session_and_support_ranges_without_recount(self):
        created = self.create(max_views=1)
        path = created["path"]
        for suffix in ("media", "captions/bilingual.vtt", "status"):
            self.assertEqual(self.http("GET", path + suffix)[0], 401)
        view, cookie, headers = self.open(created)
        self.assertIn("HttpOnly", headers.get("Set-Cookie"))
        self.assertIn("SameSite=Strict", headers.get("Set-Cookie"))
        self.assertIn("Path=" + path, headers.get("Set-Cookie"))
        for start, end in ((0, 3), (4, 7)):
            status, response_headers, body = self.http("GET", view["media_url"], cookie=cookie,
                                                     headers={"Range": f"bytes={start}-{end}"})
            self.assertEqual(status, 206)
            self.assertEqual(body, self.storage.objects[self.video["media_key"]][start:end + 1])
            self.assertEqual(response_headers.get("Cache-Control"), "no-store")
            self.assertIsNone(response_headers.get("Content-Disposition"))
        status, _, body = self.http("GET", path + "captions/bilingual.vtt", cookie=cookie)
        self.assertEqual(status, 200)
        self.assertIn(b"WEBVTT", body)
        self.assertIn("你好".encode(), body)
        self.assertEqual(self.http("GET", path + "status", cookie=cookie)[0], 200)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["view_count"], 1)
        self.assertEqual(self.http("POST", path + "open", {}, cookie)[0], 410)

    def test_legacy_and_redisplayed_alias_both_stream_and_revoke_as_one_share(self):
        created = self.create(max_views=2)
        legacy = secrets.token_urlsafe(32)
        with store.connect() as db:
            db.execute("UPDATE video_shares SET token_hash = ? WHERE id = ?", (sharing._hash(legacy), created["id"]))
        _, _, body = self.http("GET", self.owner_path, cookie=self.owner_cookie)
        alias = json.loads(body)["shares"][0]
        self.assertEqual(alias["path"], created["path"])
        for path in (f"/s/{legacy}/", alias["path"]):
            view, cookie, headers = self.open({"path": path})
            self.assertIn("Path=" + path, headers.get("Set-Cookie"))
            status, _, body = self.http("GET", view["media_url"], cookie=cookie, headers={"Range": "bytes=0-3"})
            self.assertEqual((status, body), (206, b"0123"))
            self.assertEqual(self.http("GET", path + "captions/bilingual.vtt", cookie=cookie)[0], 200)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["view_count"], 2)
        self.assertEqual(self.http("DELETE", self.owner_path + "/" + created["id"], cookie=self.owner_cookie)[0], 200)
        for path in (f"/s/{legacy}/", alias["path"]):
            self.assertEqual(self.http("GET", path + "info")[0], 410)

    def test_reopening_with_existing_cookie_is_a_new_counted_view(self):
        created = self.create()
        _, cookie, _ = self.open(created)
        self.assertEqual(self.http("POST", created["path"] + "open", {}, cookie)[0], 200)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["view_count"], 2)

    def test_owner_can_revoke_each_link_independently_and_guests_cannot(self):
        first, second = self.create(), self.create()
        _, cookie, _ = self.open(first)
        url = self.owner_path + "/" + first["id"]
        self.assertEqual(self.http("DELETE", url, cookie=cookie)[0], 401)
        self.assertEqual(self.http("DELETE", url, cookie=self.owner_cookie)[0], 200)
        self.assertEqual(self.http("DELETE", url, cookie=self.owner_cookie)[0], 200)
        for suffix in ("media", "captions/original.vtt", "status"):
            self.assertEqual(self.http("GET", first["path"] + suffix, cookie=cookie)[0], 410)
        self.assertEqual(self.http("POST", first["path"] + "open", {})[0], 410)
        self.open(second)

    def test_foreign_authenticated_owner_cannot_manage_links(self):
        created = self.create()
        cookie = f"{auth.COOKIE_NAME}={auth.create_session(OTHER, 'other')}"
        for method, path, payload in (("GET", self.owner_path, None), ("POST", self.owner_path, {}),
                                      ("DELETE", self.owner_path + "/" + created["id"], None)):
            self.assertEqual(self.http(method, path, payload, cookie)[0], 404)

    def test_otp_email_route_gates_open_and_renders_verified_viewer_only(self):
        created = self.create(allowed_emails=[RECIPIENT], password="correct password", watermark_text="Client review")
        payload = {"email": RECIPIENT, "password": "correct password"}
        with mock.patch.object(sharing, "send_code") as sender:
            status, _, body = self.http("POST", created["path"] + "code", payload)
        self.assertEqual(status, 202, body)
        challenge = json.loads(body)["challenge"]
        self.assertEqual(self.http("POST", created["path"] + "open", payload)[0], 403)
        view, _, _ = self.open(created, {**payload, "challenge": challenge, "code": sender.call_args.args[1]})
        self.assertEqual(view["watermark"], {"enabled": True, "text": "Client review", "viewer": RECIPIENT})

    def test_granted_captions_have_all_style_defaults_and_only_public_content_fields(self):
        video_id = self.video["id"]
        store.update_settings(video_id, {"caption_mode": "translated", "caption_format": "ass",
            "font_size": 34, "font_color": "#123456", "scale_x": 137,
            "glossary": [{"source": "owner-term", "target": "private-glossary"}],
            "private_editor_note": "owner-private-note"}, owner=OWNER)
        store.replace_segments(video_id, [{"id": "source-1", "start_ms": 0, "end_ms": 1000,
            "source_text": "A: literal source", "translated_text": "B: literal translation",
            "speaker": "private-speaker", "word_timings": [{"text": "A:", "start_ms": 0, "end_ms": 100}]}],
            owner=OWNER, translation_cues=[{"start_ms": 200, "end_ms": 900, "text": "Independent translation",
                "source_segment_ids": ["source-1"]}])
        created = self.create()
        view, cookie, _ = self.open(created)
        data = view["captions"]
        schema = captions.style_schema()
        self.assertEqual(data["schema"], json.loads(json.dumps(schema)))
        self.assertEqual((len(schema["fields"]), len(schema["groups"])), (25, 6))
        self.assertEqual(set(data), {"enabled", "id", "revision", "preference_scope", "schema", "duration_ms",
                                     "settings", "segments", "translation_cues", "layout"})
        self.assertEqual(set(data["settings"]), {row["key"] for row in schema["fields"]} | {
            "caption_mode", "caption_language_override", "caption_format"})
        owner_settings = store.get_video(video_id, owner=OWNER)["settings"]
        self.assertEqual(data["settings"], {key: owner_settings[key] for key in data["settings"]})
        self.assertEqual(data["revision"], store.subtitle_revision(video_id, owner=OWNER))
        self.assertEqual(data["segments"][0]["source_text"], "A: literal source")
        self.assertEqual(set(data["translation_cues"][0]), {"id", "ordinal", "start_ms", "end_ms", "text"})
        self.assertEqual((data["translation_cues"][0]["start_ms"], data["translation_cues"][0]["end_ms"]), (200, 900))
        encoded = json.dumps(data)
        for private in (OWNER, "speaker", "word_timings", "source_segment_ids", "source_word_ranges",
                        "owner-private-note", "private-glossary", "media_key", "source_url", "chat", "summary"):
            self.assertNotIn(private, encoded)
        self.assertEqual(self.http("PUT", f"/api/videos/{video_id}", {"settings": {"font_size": 12}}, cookie)[0], 401)
        self.assertEqual(store.get_video(video_id, owner=OWNER)["settings"], owner_settings)

    def test_approved_layout_sends_exact_lines_and_language_but_no_editor_context(self):
        video_id = self.video["id"]
        store.replace_segments(video_id, [{"start_ms": 0, "end_ms": 1000,
            "source_text": "A: literal  source", "translated_text": "B: 字面  翻譯"}], owner=OWNER, translation_cues=[])
        segment = store.list_segments(video_id, owner=OWNER)[0]
        approved = layout_segment(segment, {"max_width": 2000}, source_manual_breaks=[10], translated_manual_breaks=[5])
        saved = store.apply_subtitle_layout(video_id, approved, owner=OWNER,
            reasons=[{"reason": "private-review-note"}],
            layout_context={"language_mode": "bilingual", "private_note": "private-layout-context", "owner": OWNER})
        store.update_settings(video_id, {"caption_mode": "auto", "caption_format": "ass"}, owner=OWNER)
        view, _, _ = self.open(self.create())
        self.assertEqual(view["captions"]["layout"], {"language_mode": "bilingual", "layouts": [{
            "cue_id": segment["id"], "ordinal": 0,
            "source": {"raw_lines": ["A: literal", "  source"]},
            "translated": {"raw_lines": ["B: 字面", "  翻譯"]},
        }]})
        self.assertIsNone(view["captions"]["settings"]["caption_language_override"])
        encoded = json.dumps(view["captions"]["layout"])
        for private in (saved["id"], OWNER, "private", "reason", "hash", "protection", "revision", "policy"):
            self.assertNotIn(private, encoded)
        with store.connect() as db:
            db.execute("UPDATE subtitle_layouts SET base_subtitle_revision = ? WHERE id = ?",
                       (saved["base_subtitle_revision"] - 1, saved["id"]))
        self.assertIsNone(self.open(self.create())[0]["captions"]["layout"], "Stale approved layouts cannot cross the share boundary")

    def test_caption_payload_rechecks_source_version_after_reading_content(self):
        created = self.create()
        def replace_during_read(*args, **kwargs):
            store.replace_media(self.video["id"], "replacement.mp4", "replacement.mp4", "video/mp4")
            return None
        with mock.patch.object(store, "get_active_subtitle_layout", side_effect=replace_during_read):
            status, _, body = self.http("POST", created["path"] + "open", {})
        self.assertEqual(status, 410, body)
        self.assertNotIn(b"Hello", body)

    def test_share_csp_only_allows_blob_in_media(self):
        created = self.create()
        _, _, headers = self.open(created)
        directives = dict(part.strip().split(" ", 1) for part in headers["Content-Security-Policy"].split(";") if part.strip())
        self.assertEqual(directives, {
            "default-src": "'none'", "script-src": "'self'", "style-src": "'self'", "img-src": "'self'",
            "media-src": "'self' blob:", "connect-src": "'self'", "form-action": "'self'",
            "frame-ancestors": "'none'", "base-uri": "'none'", "object-src": "'none'",
        })

    def test_subtitles_can_be_disabled_and_other_share_cookie_is_refused(self):
        first, second = self.create(subtitles_enabled=False), self.create()
        view, cookie, _ = self.open(first)
        self.assertEqual(view["caption_tracks"], [])
        self.assertEqual(view["captions"], {"enabled": False})
        self.assertNotIn("Hello", json.dumps(view))
        for mode in ("original", "translated", "bilingual"):
            self.assertEqual(self.http("GET", first["path"] + f"captions/{mode}.vtt", cookie=cookie)[0], 403)
        self.assertEqual(self.http("GET", second["path"] + "media", cookie=cookie)[0], 401)

    def test_cross_origin_open_and_code_requests_are_refused(self):
        created = self.create()
        for suffix in ("open", "code"):
            self.assertEqual(self.http("POST", created["path"] + suffix, {},
                                       headers={"Origin": "https://attacker.example"})[0], 403)
        self.assertEqual(sharing.list_shares(self.video["id"], OWNER)[0]["view_count"], 0)

    def test_management_redisplays_same_link_only_to_authenticated_owner(self):
        created = self.create()
        status, _, body = self.http("GET", self.owner_path, cookie=self.owner_cookie)
        self.assertEqual(status, 200)
        payload = json.loads(body)
        self.assertTrue(payload["sharing_enabled"])
        self.assertTrue(payload["email_available"])
        self.assertEqual(payload["shares"][0]["id"], created["id"])
        self.assertEqual(payload["shares"][0]["path"], created["path"])
        self.assertEqual(self.http("GET", self.owner_path, cookie=self.owner_cookie)[1].get("Cache-Control"), "no-store")
        self.assertEqual(self.http("GET", self.owner_path)[0], 401)
        foreign = f"{auth.COOKIE_NAME}={auth.create_session(OTHER, 'other')}"
        self.assertEqual(self.http("GET", self.owner_path, cookie=foreign)[0], 404)
        self.assertNotIn(b'"token_hash"', body)
        self.assertNotIn(b'"password_hash"', body)

    def test_owner_link_requires_login_configuration_and_password_validation(self):
        with mock.patch.dict(os.environ, {"VIDORA_GOOGLE_CLIENT_ID": ""}):
            local = store.create_video("Local", owner="local")
            store.replace_media(local["id"], "a.mp4", "local/file", "video/mp4")
            path = f"/api/videos/{local['id']}/shares"
            status, _, body = self.http("GET", path)
            self.assertEqual(status, 200)
            self.assertFalse(json.loads(body)["sharing_enabled"])
            self.assertEqual(self.http("POST", path, {})[0], 503)
        self.assertEqual(self.http("POST", self.owner_path, {"password": "short"}, self.owner_cookie)[0], 400)

    def test_secure_deployments_use_secure_guest_cookie(self):
        created = self.create()
        with mock.patch.dict(os.environ, {"VIDORA_GOOGLE_REDIRECT_URI": "https://example.net/auth/callback"}):
            _, _, headers = self.open(created)
        self.assertIn("Secure", headers.get("Set-Cookie"))
        with mock.patch.dict(os.environ, {"VIDORA_PUBLIC_ORIGIN": "https://example.net",
                                         "VIDORA_TRUSTED_PROXIES": "127.0.0.1"}):
            status, headers, _ = self.http("POST", created["path"] + "open", {}, headers={
                "Host": "example.net", "X-Forwarded-Proto": "https", "Origin": "https://example.net",
            })
        self.assertEqual(status, 200)
        self.assertIn("Secure", headers.get("Set-Cookie"))

    def test_revoked_or_expired_shares_reject_all_public_credentials(self):
        for column in ("revoked_at", "expires_at"):
            created = self.create()
            _, cookie, _ = self.open(created)
            with store.connect() as db:
                db.execute(f"UPDATE video_shares SET {column} = ? WHERE id = ?", (sharing._now(), created["id"]))
            for method, action in (("GET", "info"), ("GET", "media"), ("GET", "status"),
                                    ("GET", "captions/bilingual.vtt"), ("POST", "open"), ("POST", "code")):
                with self.subTest(column=column, action=action):
                    self.assertEqual(self.http(method, created["path"] + action, {} if method == "POST" else None, cookie)[0], 410)

    def test_share_html_and_range_errors_are_not_cached(self):
        created = self.create()
        status, headers, _ = self.http("GET", created["path"])
        self.assertEqual(status, 200)
        self.assertEqual(headers.get("Cache-Control"), "no-store")
        self.assertIn("noindex", headers.get("X-Robots-Tag"))
        self.assertEqual(headers.get("Cross-Origin-Resource-Policy"), "same-origin")
        _, cookie, _ = self.open(created)
        status, headers, _ = self.http("GET", created["path"] + "media", cookie=cookie, headers={"Range": "bytes=999-"})
        self.assertEqual(status, 416)
        self.assertEqual(headers.get("Cache-Control"), "no-store")

    def test_unknown_public_routes_never_fall_through_to_owner_api(self):
        created = self.create()
        for suffix in ("api/videos", "download", "captions/all.json", "../../api/videos", "ask"):
            self.assertEqual(self.http("GET", created["path"] + suffix)[0], 404)
        self.assertEqual(self.http("GET", "/s/not-a-valid-token/info")[0], 404)

    def test_long_stream_rechecks_authorization_and_closes_when_revoked(self):
        handler = object.__new__(server.VidoraHandler)
        handler.headers = {}
        handler.wfile = io.BytesIO()
        handler.send_response = mock.Mock()
        handler.send_header = mock.Mock()
        handler.end_headers = mock.Mock()
        handler.close_connection = False
        clock = mock.Mock()
        clock.monotonic.side_effect = [0, 2]
        allowed = mock.Mock(side_effect=[True, False])
        with mock.patch.object(server, "time", clock):
            handler._stream_object(self.video["media_key"], "video/mp4", cache_control="no-store", access_check=allowed)
        self.assertEqual(allowed.call_count, 2)
        self.assertTrue(handler.close_connection)
        self.assertEqual(handler.wfile.getvalue(), b"")


class SmtpTests(StoreTestCase):
    def test_starttls_and_ssl_use_verified_tls_and_do_not_return_secrets(self):
        with mock.patch.dict(os.environ, AUTH_ENV), mock.patch.object(sharing.smtplib, "SMTP") as smtp:
            client = smtp.return_value
            sharing.send_code(RECIPIENT, "123456")
            smtp.assert_called_once_with("smtp.example.net", 587, timeout=10)
            client.starttls.assert_called_once()
            client.login.assert_called_once_with("test-user", "test-password")
            message = client.send_message.call_args.args[0]
            self.assertEqual(message["To"], RECIPIENT)
            self.assertIn("123456", message.get_content())
            self.assertNotIn("test-password", message.as_string())
        with mock.patch.dict(os.environ, {**AUTH_ENV, "VIDORA_SMTP_SECURITY": "ssl", "VIDORA_SMTP_PORT": "465"}), \
                mock.patch.object(sharing.smtplib, "SMTP_SSL") as smtp_ssl:
            sharing.send_code(RECIPIENT, "123456")
            self.assertEqual(smtp_ssl.call_args.args, ("smtp.example.net", 465))
            smtp_ssl.return_value.starttls.assert_not_called()

    def test_plaintext_or_incomplete_smtp_configuration_is_unavailable(self):
        with mock.patch.dict(os.environ, AUTH_ENV):
            for settings in ({"VIDORA_SMTP_SECURITY": "none"}, {"VIDORA_SMTP_PORT": "bad"},
                             {"VIDORA_SMTP_FROM": "bad\n@example.net"}, {"VIDORA_SMTP_PASSWORD": ""}):
                with self.subTest(settings=settings), mock.patch.dict(os.environ, settings):
                    self.assertFalse(sharing.email_available())
