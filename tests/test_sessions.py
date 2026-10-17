import json
import os
import unittest
import urllib.error
import urllib.request
from unittest import mock

from vidora import auth, migrations, server, store

from .helpers import ApiTestCase, StoreTestCase

OWNER = "alice@example.com"
AUTH_ENV = {
    "VIDORA_GOOGLE_CLIENT_ID": "client",
    "VIDORA_GOOGLE_CLIENT_SECRET": "secret",
    "VIDORA_GOOGLE_REDIRECT_URI": "http://localhost/auth/callback",
    "VIDORA_SESSION_SECRET": "s" * 40,
    "VIDORA_AUTH_ALLOWED_EMAILS": "alice@example.com",
}


class RevocationStoreTests(StoreTestCase):
    def test_a_fresh_fingerprint_is_not_revoked(self):
        self.assertFalse(store.session_revocation("abc123", OWNER, 1))

    def test_a_revoked_fingerprint_stays_revoked(self):
        store.revoke_session("abc123", OWNER, "2999-01-01T00:00:00+00:00")
        self.assertTrue(store.session_revocation("abc123"))
        self.assertFalse(store.session_revocation("other"))

    def test_revoking_twice_is_harmless(self):
        store.revoke_session("abc123")
        store.revoke_session("abc123")
        self.assertTrue(store.session_revocation("abc123"))

    def test_an_expired_revocation_is_pruned(self):
        store.revoke_session("old", OWNER, "2000-01-01T00:00:00+00:00")
        self.assertFalse(store.session_revocation("old"), "expired records must not be kept")

    def test_a_blank_fingerprint_is_rejected(self):
        with self.assertRaises(ValueError):
            store.revoke_session("")

    def test_an_account_wide_revocation_covers_earlier_sessions(self):
        moment = store.revoke_account_sessions(OWNER, before=1_000_000)
        self.assertEqual(moment, 1_000_000)
        self.assertTrue(store.session_revocation("", OWNER, 999_999))
        self.assertTrue(store.session_revocation("", OWNER, 1_000_000))
        self.assertFalse(store.session_revocation("", OWNER, 1_000_001))
        self.assertFalse(store.session_revocation("", "someone@example.com", 1))

    def test_an_account_wide_revocation_needs_an_account(self):
        with self.assertRaises(ValueError):
            store.revoke_account_sessions("")

    def test_an_unknown_issued_time_is_treated_as_old(self):
        store.revoke_account_sessions(OWNER, before=5)
        self.assertTrue(store.session_revocation("", OWNER, "not-a-time"))


class SessionTokenTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, AUTH_ENV)
        patcher.start()
        self.addCleanup(patcher.stop)

    def test_a_token_carries_its_issue_time(self):
        token = auth.create_session(OWNER, "google-sub")
        session = auth.read_session(token)
        self.assertEqual(session["email"], OWNER)
        self.assertTrue(auth.fingerprint(token))

    def test_signing_out_stops_the_token_immediately(self):
        token = auth.create_session(OWNER, "google-sub")
        self.assertTrue(auth.revoke_session(token))
        self.assertIsNone(auth.read_session(token), "a signed-out cookie must not work again")

    def test_signing_out_everywhere_invalidates_the_account(self):
        token = auth.create_session(OWNER, "google-sub")
        auth.revoke_account_sessions(OWNER)
        self.assertIsNone(auth.read_session(token))
        self.assertGreater(auth.revoke_account_sessions(OWNER), 0)

    def test_everywhere_does_not_touch_other_accounts(self):
        token = auth.create_session(OWNER, "google-sub")
        auth.revoke_account_sessions("bob@example.com")
        self.assertIsNotNone(auth.read_session(token))

    def test_a_tampered_token_is_refused_before_any_lookup(self):
        token = auth.create_session(OWNER, "google-sub")
        self.assertIsNone(auth.read_session(token.split(".")[0] + ".AAAA"))
        self.assertIsNone(auth.read_session("nonsense"))
        self.assertFalse(auth.revoke_session("nonsense"))
        self.assertEqual(auth.fingerprint(None), auth.fingerprint(""))

    def test_the_token_is_not_stored_in_the_clear(self):
        token = auth.create_session(OWNER, "google-sub")
        auth.revoke_session(token)
        with store.connect() as db:
            rows = db.execute("SELECT fingerprint FROM revoked_sessions").fetchall()
        self.assertTrue(rows)
        self.assertNotIn(token, rows[0][0])
        self.assertEqual(len(rows[0][0]), 64)


class LogoutRouteTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=server.LOCAL_OWNER)
        self.storage.objects["local/media.mp4"] = b"video-bytes"
        store.update_video(
            self.video["id"], {"media_key": "local/media.mp4", "filename": "v.mp4"}, owner=server.LOCAL_OWNER,
        )

    def test_the_logout_response_reports_the_scope(self):
        status, payload = self.request("POST", "/auth/logout")
        self.assertEqual(status, 200)
        self.assertTrue(payload["logged_out"])
        self.assertFalse(payload["revoked_everywhere"])

    def test_media_carries_private_cache_headers(self):
        request = urllib.request.Request(self.base_url + f"/media/{self.video['id']}", method="GET")
        with urllib.request.urlopen(request, timeout=10) as response:
            self.assertEqual(response.status, 200)
            self.assertEqual(response.headers.get("Cache-Control"), "private, max-age=0, must-revalidate")
            self.assertEqual(response.headers.get("Accept-Ranges"), "bytes")
            self.assertEqual(response.read(), b"video-bytes")

    def test_a_foreign_video_never_serves_media(self):
        other = store.create_video("別人的", owner="bob@example.com")
        request = urllib.request.Request(self.base_url + f"/media/{other['id']}", method="GET")
        with self.assertRaises(urllib.error.HTTPError) as caught:
            urllib.request.urlopen(request, timeout=10)
        self.assertEqual(caught.exception.code, 404)

    def test_a_missing_media_key_is_not_found(self):
        bare = store.create_video("空的", owner=server.LOCAL_OWNER)
        request = urllib.request.Request(self.base_url + f"/media/{bare['id']}", method="GET")
        with self.assertRaises(urllib.error.HTTPError) as caught:
            urllib.request.urlopen(request, timeout=10)
        self.assertEqual(caught.exception.code, 404)


class VideoDeleteCleanupTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=server.LOCAL_OWNER)
        self.storage.objects["local/current.mp4"] = b"current"
        self.storage.objects["local/retired.mp4"] = b"retired"
        store.update_video(
            self.video["id"],
            {"media_key": "local/current.mp4", "filename": "v.mp4", "media_type": "video/mp4"},
            owner=server.LOCAL_OWNER,
        )
        with store.connect() as db:
            db.execute(
                "INSERT INTO media_assets(id, video_id, owner, storage_key, purpose, source_version, created_at, retired_at) "
                "VALUES ('asset-old', ?, ?, 'local/retired.mp4', 'source', 0, ?, ?)",
                (self.video["id"], server.LOCAL_OWNER, store._now(), store._now()),
            )

    def test_deleting_a_video_removes_every_media_object(self):
        status, payload = self.request("DELETE", f"/api/videos/{self.video['id']}")
        self.assertEqual(status, 200, payload)
        self.assertEqual(payload["media_removed"], 2, "the retired source must be cleaned up too")
        self.assertNotIn("local/current.mp4", self.storage.objects)
        self.assertNotIn("local/retired.mp4", self.storage.objects)
        self.assertEqual(store.list_videos(owner=server.LOCAL_OWNER), [])

    def test_a_video_without_media_reports_nothing_removed(self):
        bare = store.create_video("空的", owner=server.LOCAL_OWNER)
        status, payload = self.request("DELETE", f"/api/videos/{bare['id']}")
        self.assertEqual(status, 200)
        self.assertEqual(payload["media_removed"], 0)
