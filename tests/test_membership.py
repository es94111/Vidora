"""Product membership, guest permissions and shared-video history contracts."""
import io
import json
import os
import urllib.error
import urllib.parse
from unittest import mock

from vidora import admin, auth, membership, sharing, store

from .test_admin import ADMIN, OTHER, OWNER, AdminApiTestCase, AdminStoreTestCase
from .test_sharing import seed_video, token_of


GUEST = "new-guest@example.net"
OTHER_GUEST = "other-guest@example.net"


def oauth_response(payload):
    return io.BytesIO(json.dumps(payload).encode("utf-8"))


class MembershipOAuthTests(AdminStoreTestCase):
    def exchange(self, email, *, side_effect=None):
        responses = side_effect or [
            oauth_response({"access_token": "google-token"}),
            oauth_response({"email": email, "email_verified": True, "sub": "verified-subject"}),
        ]
        with mock.patch.object(auth.urllib.request, "urlopen", side_effect=responses):
            return auth.exchange_code("authorization-code")

    def test_open_registration_creates_guests_and_closed_policy_keeps_existing_login(self):
        token = self.exchange(GUEST)
        self.assertEqual(auth.read_session(token)["email"], GUEST)
        self.assertEqual(membership.role(GUEST), "guest")
        self.assertEqual(membership.effective_guest_limit(GUEST), 10)

        membership.update_settings(ADMIN, {"registration_open": False, "guest_monthly_limit": 10})
        self.assertEqual(auth.read_session(self.exchange(GUEST))["email"], GUEST)
        with self.assertRaises(PermissionError):
            self.exchange(OTHER)
        self.assertEqual(self.db_rows("SELECT email FROM admin_users WHERE email = ?", (OTHER,)), [])

    def test_registration_policy_is_rechecked_after_google_identity_lookup(self):
        identity = {"email": GUEST, "email_verified": True, "sub": "verified-subject"}

        calls = 0

        def close_registration_before_account_creation(*_args, **_kwargs):
            nonlocal calls
            calls += 1
            if calls == 1:
                return oauth_response({"access_token": "google-token"})
            membership.update_settings(ADMIN, {"registration_open": False, "guest_monthly_limit": 10})
            return oauth_response(identity)

        with self.assertRaises(PermissionError):
            self.exchange(GUEST, side_effect=close_registration_before_account_creation)
        self.assertEqual(self.db_rows("SELECT email FROM admin_users WHERE email = ?", (GUEST,)), [])

    def test_disabled_account_cannot_reregister_but_protected_admin_remains_admitted(self):
        admin.save_user(ADMIN, {"email": GUEST, "enabled": False, "membership_role": "guest"})
        membership.update_settings(ADMIN, {"registration_open": True, "guest_monthly_limit": 10})
        with self.assertRaises(PermissionError):
            self.exchange(GUEST)
        self.assertEqual(membership.role(GUEST), "guest")
        self.assertFalse(admin.account_allowed(GUEST))

        token = self.exchange(ADMIN)
        self.assertEqual(auth.read_session(token)["email"], ADMIN)
        self.assertEqual(membership.role(ADMIN), "admin")


class MembershipAdminApiTests(AdminApiTestCase):
    def test_full_admin_manages_registration_and_distinct_guest_quota_modes(self):
        status, settings = self.api("GET", "/api/admin/membership/settings")
        self.assertEqual(status, 200)
        self.assertEqual(settings, {"registration_open": True, "guest_monthly_limit": 10})

        status, body = self.api("POST", "/api/admin/membership/settings", {
            "registration_open": False, "guest_monthly_limit": 0,
        })
        self.assertEqual(status, 200, body)
        self.assertEqual(body["guest_monthly_limit"], 0)
        self.assertFalse(body["registration_open"])

        status, created = self.api("POST", "/api/admin/users", {
            "email": GUEST, "membership_role": "guest", "guest_quota_mode": "limited",
            "guest_monthly_limit": 0,
        })
        self.assertEqual(status, 201, created)
        user = self.api("GET", "/api/admin/users?q=" + urllib.parse.quote(GUEST))[1]["items"][0]
        self.assertEqual((user["membership_role"], user["guest_quota_mode"], user["guest_monthly_limit"],
                          user["guest_effective_limit"]), ("guest", "limited", 0, 0))

        status, updated = self.api("PUT", self.user_path(GUEST), {
            "membership_role": "guest", "guest_quota_mode": "unlimited",
        })
        self.assertEqual(status, 200, updated)
        user = self.api("GET", "/api/admin/users?q=" + urllib.parse.quote(GUEST))[1]["items"][0]
        self.assertEqual((user["guest_quota_mode"], user["guest_effective_limit"]), ("unlimited", None))

        self.api("POST", "/api/admin/membership/settings", {
            "registration_open": False, "guest_monthly_limit": 17,
        })
        self.api("PUT", self.user_path(GUEST), {
            "membership_role": "guest", "guest_quota_mode": "inherit",
        })
        user = self.api("GET", "/api/admin/users?q=" + urllib.parse.quote(GUEST))[1]["items"][0]
        self.assertEqual((user["guest_quota_mode"], user["guest_effective_limit"]), ("inherit", 17))
        actions = {row["action"] for row in self.db_rows(
            "SELECT action FROM admin_audit WHERE target IN (?, 'global')", (GUEST,),
        )}
        self.assertIn("membership.settings.update", actions)
        self.assertIn("user.create", actions)
        self.assertIn("user.update", actions)

    def test_non_admin_cannot_read_or_change_membership_settings_or_roles(self):
        self.assertEqual(self.api("GET", "/api/admin/membership/settings", email=OWNER)[0], 403)
        self.assertEqual(self.api("POST", "/api/admin/membership/settings", {
            "registration_open": False, "guest_monthly_limit": 0,
        }, email=OWNER)[0], 403)
        with self.assertRaises(admin.AdminError) as caught:
            admin.save_user(OWNER, {"email": GUEST, "membership_role": "guest"})
        self.assertEqual(caught.exception.status, 403)

    def test_guest_private_api_is_denied_but_history_and_share_view_remain_available(self):
        self.assertTrue(membership.ensure_account(GUEST, auth.allowed_emails()))
        guest_cookie = auth.create_session(GUEST, "guest-device")
        cookie_header = {"Cookie": auth.COOKIE_NAME + "=" + guest_cookie}

        self.assertEqual(self.api("GET", "/api/session", email=GUEST)[1]["membership_role"], "guest")
        self.assertEqual(self.api("GET", "/api/user/history", email=GUEST)[0], 200)
        self.assertEqual(self.api("GET", "/api/videos", email=GUEST)[0], 403)
        self.assertEqual(self.api("POST", "/api/videos/import-url", {"url": "https://example.com/v.mp4"},
                                  email=GUEST)[0], 403)
        self.assertEqual(self.api("GET", "/api/admin/users", email=GUEST)[0], 403)
        status, _headers, body = self.raw_get("/", headers=cookie_header)
        self.assertEqual(status, 200)
        self.assertIn(b'id="hero-title"', body)
        for path in ("/workspace", "/workspace/", "/static/index.html"):
            with self.subTest(path=path):
                status, headers, _body = self.raw_get(path, headers=cookie_header)
                self.assertEqual(status, 302)
                self.assertEqual(headers["Location"], "/history")
        status, _headers, history_page = self.raw_get("/history", headers=cookie_header)
        self.assertEqual(status, 200)
        self.assertIn(b'id="historyEmail"', history_page)
        self.assertIn(b'id="historyLogout"', history_page)
        status, _headers, _body = self.raw_request("POST", "/auth/logout", {}, email=None, headers=cookie_header)
        self.assertEqual(status, 200)
        self.assertIsNone(auth.read_session(guest_cookie))
        self.assertEqual(self.raw_get("/history", headers=cookie_header)[1]["Location"], "/login")


class SharedVideoHistoryTests(AdminApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = seed_video(OWNER)
        created = sharing.create_share(self.video["id"], OWNER, {})
        self.share_id = created["id"]
        self.token = token_of(created)
        self.view_session = sharing.open_view(self.token, {}, "test-client")["session"]
        self.assertTrue(membership.ensure_account(GUEST, auth.allowed_emails()))
        self.assertTrue(membership.ensure_account(OTHER_GUEST, auth.allowed_emails()))

    def cookies(self, email=None, share_session=None):
        values = []
        if email:
            values.append(auth.COOKIE_NAME + "=" + auth.create_session(email, "device-" + email))
        if share_session:
            values.append(sharing.VIEW_COOKIE + "=" + share_session)
        return {"Cookie": "; ".join(values)}

    def share_api(self, method, action, payload=None, email=None):
        return self.api(method, f"/s/{self.token}/{action}", payload, email=None,
                        headers=self.cookies(email, self.view_session))

    def test_progress_is_per_member_and_does_not_change_owners_playback_position(self):
        status, result = self.share_api("GET", "progress", email=GUEST)
        self.assertEqual((status, result), (200, {"position_ms": None}))
        status, result = self.share_api("POST", "progress", {"position_ms": 12345}, email=GUEST)
        self.assertEqual((status, result), (200, {"saved": True}))
        self.assertEqual(self.share_api("GET", "progress", email=GUEST)[1]["position_ms"], 12345)
        self.assertEqual(self.share_api("GET", "progress", email=OTHER_GUEST)[1]["position_ms"], None)

        history = self.api("GET", "/api/user/history", email=GUEST)[1]["items"]
        self.assertEqual(len(history), 1)
        self.assertEqual(history[0]["position_ms"], 12345)
        self.assertEqual(history[0]["label"], "分享影片")
        self.assertNotIn("title", history[0])
        self.assertNotIn("thumbnail", history[0])
        self.assertEqual(self.api("GET", "/api/user/history", email=OTHER_GUEST)[1]["items"], [])
        self.assertEqual(store.get_video(self.video["id"], owner=OWNER)["last_played_ms"], 0)

    def folder_share(self, count=2, **settings):
        videos = [self.video] + [seed_video(OWNER) for _ in range(count - 1)]
        created = sharing.create_share(None, OWNER, {
            "video_ids": [video["id"] for video in videos], **settings,
        }, folder_id=self.video["folder_id"])
        return created, videos

    def test_reopening_video_share_updates_one_history_entry(self):
        for index in range(7):
            self.view_session = sharing.open_view(self.token, {}, "repeat-client")["session"]
            status, result = self.share_api("POST", "progress", {"position_ms": (index + 1) * 1000}, email=GUEST)
            self.assertEqual((status, result), (200, {"saved": True}))
            history = self.api("GET", "/api/user/history", email=GUEST)[1]["items"]
            self.assertEqual(len(history), 1)
            self.assertEqual(history[0]["position_ms"], (index + 1) * 1000)
            self.assertEqual(history[0]["path"], f"/s/{self.token}/?resume={self.video['id']}")
        self.assertEqual(len(self.db_rows(
            "SELECT * FROM shared_video_history WHERE viewer_email = ?", (GUEST,),
        )), 1)

    def test_existing_folder_history_lists_share_once_without_losing_video_progress(self):
        created, videos = self.folder_share(count=7)
        timestamps = [f"2026-10-28T01:0{index}:00+00:00" for index in range(7)]
        with mock.patch.object(store, "_now", side_effect=timestamps):
            for index, video in enumerate(videos):
                self.assertTrue(membership.save_history(
                    GUEST, created["id"], video["id"], (index + 1) * 1000,
                ))
        self.assertTrue(membership.save_history(OTHER_GUEST, created["id"], videos[0]["id"], 9999))

        status, result = self.api("GET", "/api/user/history", email=GUEST)
        self.assertEqual(status, 200)
        self.assertEqual(result["items"], [{
            "position_ms": 7000, "updated_at": timestamps[-1],
            "path": created["path"] + f"?resume={videos[-1]['id']}", "label": "分享影片",
        }])
        other_history = self.api("GET", "/api/user/history", email=OTHER_GUEST)[1]["items"]
        self.assertEqual(len(other_history), 1)
        self.assertEqual(other_history[0]["position_ms"], 9999)
        self.assertEqual(other_history[0]["path"], created["path"] + f"?resume={videos[0]['id']}")
        self.assertEqual(len(self.db_rows(
            "SELECT * FROM shared_video_history WHERE viewer_email = ?", (GUEST,),
        )), 7)
        for index, video in enumerate(videos):
            self.assertEqual(membership.history_progress(GUEST, created["id"], video["id"]), (index + 1) * 1000)

    def test_reopening_folder_updates_entry_to_latest_video_and_keeps_each_position(self):
        created, videos = self.folder_share()
        token = token_of(created)
        for video, position in zip([*videos, videos[0]], [5000, 4000, 1000]):
            session = sharing.open_view(token, {}, "repeat-client")["session"]
            headers = self.cookies(GUEST, session)
            path = created["path"] + f"videos/{video['id']}/progress"
            status, result = self.api("POST", path, {"position_ms": position}, email=None, headers=headers)
            self.assertEqual((status, result), (200, {"saved": True}))
            status, result = self.api("GET", "/api/user/history", email=GUEST)
            self.assertEqual(status, 200)
            self.assertEqual(len(result["items"]), 1)
            self.assertEqual(result["items"][0]["path"], created["path"] + f"?resume={video['id']}")
            self.assertEqual(result["items"][0]["position_ms"], position)
            self.assertEqual(self.api("GET", path, email=None, headers=headers)[1]["position_ms"], position)
        self.assertEqual(membership.history_progress(GUEST, created["id"], videos[0]["id"]), 1000)
        self.assertEqual(membership.history_progress(GUEST, created["id"], videos[1]["id"]), 4000)
        self.assertEqual(len(self.db_rows(
            "SELECT * FROM shared_video_history WHERE viewer_email = ? AND share_id = ?", (GUEST, created["id"]),
        )), 2)

    def test_different_links_remain_distinct_and_sorted_by_latest_view(self):
        first, videos = self.folder_share()
        second = sharing.create_share(None, OWNER, {
            "video_ids": [video["id"] for video in videos],
        }, folder_id=self.video["folder_id"])
        with mock.patch.object(store, "_now", side_effect=[
            f"2026-10-28T02:0{index}:00+00:00" for index in range(5)
        ]):
            membership.save_history(GUEST, first["id"], videos[0]["id"], 1000)
            membership.save_history(GUEST, second["id"], videos[0]["id"], 2000)
            membership.save_history(GUEST, self.share_id, self.video["id"], 3000)
            membership.save_history(GUEST, second["id"], videos[1]["id"], 4000)
            membership.save_history(GUEST, first["id"], videos[0]["id"], 5000)
        history = self.api("GET", "/api/user/history", email=GUEST)[1]["items"]
        self.assertEqual([item["path"] for item in history], [
            first["path"] + f"?resume={videos[0]['id']}",
            second["path"] + f"?resume={videos[1]['id']}",
            f"/s/{self.token}/?resume={self.video['id']}",
        ])
        self.assertEqual([item["position_ms"] for item in history], [5000, 4000, 3000])

    def test_removed_latest_video_falls_back_to_latest_still_shared_video(self):
        created, videos = self.folder_share(count=3)
        with mock.patch.object(store, "_now", side_effect=[
            f"2026-10-28T03:0{index}:00+00:00" for index in range(3)
        ]):
            for index, video in enumerate(videos):
                membership.save_history(GUEST, created["id"], video["id"], (index + 1) * 1000)
        sharing.update_folder_selection(self.video["folder_id"], created["id"], OWNER,
                                        [videos[0]["id"], videos[1]["id"]])
        history = self.api("GET", "/api/user/history", email=GUEST)[1]["items"]
        self.assertEqual(len(history), 1)
        self.assertEqual(history[0]["path"], created["path"] + f"?resume={videos[1]['id']}")
        self.assertEqual(history[0]["position_ms"], 2000)
        self.assertEqual(history[0]["updated_at"], "2026-10-28T03:01:00+00:00")
        removed_path = created["path"] + f"videos/{videos[2]['id']}/progress"
        session = sharing.open_view(token_of(created), {}, "resume-client")["session"]
        self.assertEqual(self.api("GET", removed_path, email=None, headers=self.cookies(GUEST, session))[0], 410)
        sharing.update_folder_selection(self.video["folder_id"], created["id"], OWNER, [])
        self.assertEqual(self.api("GET", "/api/user/history", email=GUEST)[1]["items"], [])
        self.assertEqual(len(self.db_rows(
            "SELECT * FROM shared_video_history WHERE viewer_email = ? AND share_id = ?", (GUEST, created["id"]),
        )), 3)

    def test_inactive_folder_shares_are_hidden_without_deleting_progress(self):
        created, videos = self.folder_share()
        for video in videos:
            membership.save_history(GUEST, created["id"], video["id"], 1000)
        self.assertEqual(len(self.api("GET", "/api/user/history", email=GUEST)[1]["items"]), 1)
        with mock.patch.object(sharing, "_owner_allowed", return_value=False):
            self.assertEqual(self.api("GET", "/api/user/history", email=GUEST)[1]["items"], [])
        with store.connect() as db:
            db.execute("UPDATE video_shares SET expires_at = ? WHERE id = ?", (sharing._now() - 1, created["id"]))
        self.assertEqual(self.api("GET", "/api/user/history", email=GUEST)[1]["items"], [])
        with store.connect() as db:
            db.execute("UPDATE video_shares SET expires_at = NULL WHERE id = ?", (created["id"],))
        sharing.revoke_share(None, created["id"], OWNER, folder_id=self.video["folder_id"])
        self.assertEqual(self.api("GET", "/api/user/history", email=GUEST)[1]["items"], [])
        self.assertEqual(len(self.db_rows(
            "SELECT * FROM shared_video_history WHERE viewer_email = ? AND share_id = ?", (GUEST, created["id"]),
        )), 2)

    def test_history_does_not_bypass_folder_password_or_google_verification(self):
        created, videos = self.folder_share(password="correct password", allowed_emails=[GUEST])
        for video in videos:
            membership.save_history(GUEST, created["id"], video["id"], 1000)
        history = self.api("GET", "/api/user/history", email=GUEST)[1]["items"]
        self.assertEqual(len(history), 1)
        for video in videos:
            path = created["path"] + f"videos/{video['id']}"
            for suffix in ("", "/progress", "/media"):
                self.assertEqual(self.api("GET", path + suffix, email=GUEST)[0], 401)
        token = token_of(created)
        with self.assertRaises(sharing.ShareError):
            sharing.open_view(token, {}, "unauthorized-client")
        with self.assertRaises(sharing.ShareError):
            sharing.open_view(token, {"password": "correct password"}, "unauthorized-client")

    def test_anonymous_progress_is_not_persisted_and_revoked_share_is_not_in_history(self):
        self.assertEqual(self.share_api("POST", "progress", {"position_ms": 1000}, email=GUEST)[1], {"saved": True})
        status, result = self.api("POST", f"/s/{self.token}/progress", {"position_ms": 5000}, email=None,
                                  headers=self.cookies(share_session=self.view_session))
        self.assertEqual((status, result), (200, {"saved": False}))
        self.assertEqual(membership.history_progress(GUEST, self.share_id, self.video["id"]), 1000)

        sharing.revoke_share(self.video["id"], self.share_id, OWNER)
        self.assertEqual(self.api("GET", "/api/user/history", email=GUEST)[1]["items"], [])
        self.assertEqual(self.share_api("GET", "progress", email=GUEST)[0], 410)

    def test_user_downgrade_keeps_existing_share_valid_but_prevents_private_jobs(self):
        admin.save_user(ADMIN, {"membership_role": "guest"}, email=OWNER)
        self.assertEqual(membership.role(OWNER), "guest")
        status, result = self.share_api("GET", "status", email=GUEST)
        self.assertEqual(status, 200)
        self.assertTrue(result["active"])
        with self.assertRaises(ValueError):
            store.create_processing_job(self.video["id"], owner=OWNER)


class MembershipJobTests(AdminStoreTestCase):
    def test_deployment_roles_can_create_and_claim_jobs_with_raw_guest_membership(self):
        protected = {
            "admin": "job-admin@example.com",
            "operator": "job-operator@example.com",
            "viewer": "job-viewer@example.com",
        }
        ordinary_guest = GUEST
        videos = {}
        for email in (*protected.values(), ordinary_guest):
            admin.save_user(ADMIN, {"email": email, "membership_role": "guest"})
            videos[email] = store.create_video("job-" + email, owner=email)

        deployment_env = {
            "VIDORA_ADMIN_EMAILS": ADMIN + "," + protected["admin"],
            "VIDORA_OPERATOR_EMAILS": protected["operator"],
            "VIDORA_VIEWER_EMAILS": protected["viewer"],
        }
        with mock.patch.dict(os.environ, deployment_env):
            for deployment_role, email in protected.items():
                job = store.create_processing_job(videos[email]["id"], owner=email)
                self.assertIsNotNone(job, deployment_role)
                claimed = store.claim_processing_job(job["id"], "worker-" + deployment_role)
                self.assertIsNotNone(claimed, deployment_role)
                self.assertEqual(claimed["status"], "running")

            with self.assertRaises(ValueError):
                store.create_processing_job(videos[ordinary_guest]["id"], owner=ordinary_guest)

    def test_downgrade_cancels_unstarted_jobs_and_only_running_jobs_can_finish(self):
        videos = [store.create_video(f"job-{index}", owner=OTHER) for index in range(4)]
        queued = store.create_processing_job(videos[0]["id"], owner=OTHER)
        running_finish = store.create_processing_job(videos[1]["id"], owner=OTHER)
        running_release = store.create_processing_job(videos[2]["id"], owner=OTHER)
        retry_source = store.create_processing_job(videos[3]["id"], owner=OTHER)
        claimed_finish = store.claim_processing_job(running_finish["id"], "worker-finish")
        claimed_release = store.claim_processing_job(running_release["id"], "worker-release")
        claimed_failed = store.claim_processing_job(retry_source["id"], "worker-failed")
        self.assertIsNotNone(claimed_finish)
        self.assertIsNotNone(claimed_release)
        self.assertIsNotNone(claimed_failed)
        store.finish_processing_job(retry_source["id"], "worker-failed", "failed", error="retry fixture")
        admin.save_user(ADMIN, {"email": OTHER, "membership_role": "guest"})

        self.assertEqual(store.get_processing_job(queued["id"], owner=OTHER)["status"], "cancelled")
        self.assertEqual(store.get_processing_job(running_finish["id"], owner=OTHER)["status"], "running")
        self.assertEqual(store.get_processing_job(running_release["id"], owner=OTHER)["membership_cancel_on_requeue"], 1)
        completed = store.finish_processing_job(running_finish["id"], "worker-finish", "completed", step="完成")
        self.assertEqual(completed["status"], "completed")
        self.assertTrue(store.release_processing_job(running_release["id"], "worker-release"))
        self.assertEqual(store.get_processing_job(running_release["id"], owner=OTHER)["status"], "cancelled")
        self.assertIsNone(store.claim_processing_job(queued["id"], "late-worker"))
        with self.assertRaises(ValueError):
            store.create_processing_job(videos[0]["id"], owner=OTHER)
        with self.assertRaises(ValueError):
            store.retry_processing_job(retry_source["id"], owner=OTHER)
        self.assertIsNotNone(store.get_video(videos[0]["id"], owner=OTHER))
