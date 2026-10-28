import json
import os
from unittest import mock

from vidora import ai, auth, server, sharing, store
from .helpers import ApiTestCase
from . import test_sharing as sharing_fixtures
from .test_chapters import seed_chapter_video, values

OWNER, OTHER = sharing_fixtures.OWNER, sharing_fixtures.OTHER


class ChapterApiTestCase(ApiTestCase):
    http = sharing_fixtures.SharingRouteTests.http

    def setUp(self):
        super().setUp()
        environment = mock.patch.dict(os.environ, sharing_fixtures.AUTH_ENV)
        environment.start()
        self.addCleanup(environment.stop)
        self.video = seed_chapter_video(OWNER)
        self.foreign = seed_chapter_video(OTHER)
        self.video_id = self.video["id"]
        self.path = f"/api/videos/{self.video_id}/chapters"
        self.owner_cookie = f"{auth.COOKIE_NAME}={auth.create_session(OWNER, 'chapter-owner')}"
        self.other_cookie = f"{auth.COOKIE_NAME}={auth.create_session(OTHER, 'chapter-other')}"
        self.storage.objects[self.video["media_key"]] = b"video-source"

    def api(self, method, path=None, payload=None, cookie=None):
        status, headers, raw = self.http(method, path or self.path, payload,
                                         self.owner_cookie if cookie is None else cookie)
        return status, json.loads(raw) if raw else {}

    def save(self):
        status, saved = self.api("PUT", payload={"expected_revision": 0, "chapters": values("Private chapters")})
        self.assertEqual(status, 200, saved)
        return saved


class ChapterRouteTests(ChapterApiTestCase):
    def test_private_contract_get_put_and_history_without_automatic_ai_calls(self):
        with mock.patch.object(ai, "complete") as complete:
            status, empty = self.api("GET")
            saved = self.save()
            status, loaded = self.api("GET")
        self.assertEqual(status, 200)
        self.assertEqual(empty, {"video_id": self.video_id, "revision": 0,
                                 "source_revision": empty["source_revision"], "source_version": "1",
                                 "needs_update": False, "manually_edited": False, "model": "",
                                 "updated_at": None, "chapters": []})
        self.assertEqual(saved, loaded)
        self.assertEqual(self.api("GET", f"/api/videos/{self.video_id}")[1]["video"]["duration_ms"], 10000)
        self.assertEqual([chapter["id"] for chapter in saved["chapters"]], ["intro", "project"])
        self.assertEqual(self.api("GET", self.path + "/revisions")[1]["revisions"], [saved])
        complete.assert_not_called()

    def test_manual_put_keeps_one_millisecond_chapters_even_though_ai_merges_short_topics(self):
        manual = values()
        manual[0]["end_ms"] = 1
        manual[1]["start_ms"] = 1
        status, saved = self.api("PUT", payload={"expected_revision": 0, "chapters": manual})
        self.assertEqual(status, 200, saved)
        self.assertEqual(saved["chapters"], manual)
        self.assertTrue(saved["manually_edited"])
        self.assertEqual(self.api("GET")[1]["chapters"], manual)

    def test_concurrency_and_malformed_edits_return_409_and_400_preserving_old_results(self):
        saved = self.save()
        self.assertEqual(self.api("PUT", payload={"expected_revision": 0, "chapters": values()})[0], 409)
        invalid = values()
        invalid[0]["title"] = "x" * 161
        for payload in ({"expected_revision": 1, "chapters": invalid},
                        {"expected_revision": True, "chapters": values()},
                        {"expected_revision": 1, "chapters": values(), "source_revision": 999},
                        {"chapters": values()}, {"expected_revision": 1, "chapters": []}):
            with self.subTest(payload=payload):
                self.assertEqual(self.api("PUT", payload=payload)[0], 400)
        self.assertEqual(self.api("GET")[1], saved)

    def test_owner_only_and_guests_cannot_read_or_mutate_private_chapters(self):
        for method, path, payload in (("GET", self.path, None), ("GET", self.path + "/revisions", None),
                                      ("PUT", self.path, {"expected_revision": 0, "chapters": values()}),
                                      ("POST", self.path + "/generate", {"expected_revision": 0})):
            with self.subTest(method=method, path=path):
                self.assertEqual(self.api(method, path, payload, cookie="")[0], 401)
                self.assertEqual(self.api(method, path, payload, cookie=self.other_cookie)[0], 404)
        with store.connect() as db:
            db.execute("INSERT INTO admin_users(email, membership_role, created_at, updated_at) VALUES (?, 'guest', ?, ?)",
                       (OWNER, store._now(), store._now()))
        self.assertEqual(self.api("GET")[0], 403)
        self.assertEqual(self.api("POST", self.path + "/generate", {"expected_revision": 0})[0], 403)

    def test_chapter_mutations_obey_same_origin(self):
        for method, path, payload in (("PUT", self.path, {"expected_revision": 0, "chapters": values()}),
                                      ("POST", self.path + "/generate", {"expected_revision": 0})):
            status, _, _ = self.http(method, path, payload, self.owner_cookie, {"Origin": "https://attacker.invalid"})
            self.assertEqual(status, 403)
        self.assertEqual(store.get_chapters(self.video_id)["revision"], 0)

    def test_generate_kind_chapters_and_existing_jobs_poll_cancel_retry_routes(self):
        with mock.patch.object(server, "_start_processing_job") as start, mock.patch.object(ai, "complete") as complete:
            status, payload = self.api("POST", self.path + "/generate",
                                       {"expected_revision": 0, "overwrite_confirmed": False})
            self.assertEqual(status, 202, payload)
            job = payload["job"]
            self.assertEqual(job["kind"], "chapters")
            self.assertEqual(job["status"], "queued")
            start.assert_called_once()
            status, listed = self.api("GET", "/api/jobs")
            self.assertEqual(status, 200)
            self.assertEqual(listed["jobs"][0]["id"], job["id"])
            self.assertEqual(self.api("GET", f"/api/jobs/{job['id']}")[1]["job"]["kind"], "chapters")
            self.assertEqual(self.api("POST", f"/api/jobs/{job['id']}/cancel", {})[1]["job"]["status"], "cancelled")
            status, retried = self.api("POST", f"/api/jobs/{job['id']}/retry", {})
            self.assertEqual(status, 202, retried)
            self.assertEqual(retried["job"]["kind"], "chapters")
            self.assertEqual(retried["job"]["params"], job["params"])
            complete.assert_not_called()

    def test_saved_results_require_matching_revision_and_explicit_confirmation(self):
        self.save()
        with mock.patch.object(server, "_start_processing_job"):
            for payload in ({"expected_revision": 1, "overwrite_confirmed": False},
                            {"expected_revision": 0, "overwrite_confirmed": True}):
                self.assertEqual(self.api("POST", self.path + "/generate", payload)[0], 409)
            for payload in ({"expected_revision": 1, "overwrite_confirmed": "true"},
                            {"expected_revision": True}, {"overwrite_confirmed": True},
                            {"expected_revision": 1, "unknown": True}):
                self.assertEqual(self.api("POST", self.path + "/generate", payload)[0], 400)
            status, response = self.api("POST", self.path + "/generate",
                                        {"expected_revision": 1, "overwrite_confirmed": True})
            self.assertEqual(status, 202, response)
        self.assertEqual(store.get_chapters(self.video_id)["revision"], 1)

    def test_generic_job_creation_cannot_bypass_overwrite_or_revision_guards(self):
        self.save()
        path = f"/api/videos/{self.video_id}/jobs"
        with mock.patch.object(server, "_start_processing_job"):
            for payload in ({"kind": "chapters"}, {"kind": "chapters", "expected_revision": 1},
                            {"kind": "chapters", "expected_revision": 0, "overwrite_confirmed": True}):
                self.assertIn(self.api("POST", path, payload)[0], (400, 409))
            status, response = self.api("POST", path,
                                        {"kind": "chapters", "expected_revision": 1, "overwrite_confirmed": True})
            self.assertEqual(status, 202, response)
            self.assertEqual(response["job"]["kind"], "chapters")
        self.assertEqual(store.get_chapters(self.video_id)["revision"], 1)

    def test_ai_transcript_duration_and_active_job_prerequisites(self):
        with mock.patch.object(server, "_start_processing_job"):
            with mock.patch.object(ai, "has_api_key", return_value=False):
                self.assertEqual(self.api("POST", self.path + "/generate", {"expected_revision": 0})[0], 503)
            store.update_video(self.video_id, {"duration_ms": 0})
            self.assertEqual(self.api("POST", self.path + "/generate", {"expected_revision": 0})[0], 400)
            store.update_video(self.video_id, {"duration_ms": 10000})
            status, response = self.api("POST", self.path + "/generate", {"expected_revision": 0})
            self.assertEqual(status, 202, response)
            self.assertEqual(self.api("POST", self.path + "/generate", {"expected_revision": 0})[0], 409)
            self.api("POST", f"/api/jobs/{response['job']['id']}/cancel", {})
            store.replace_segments(self.video_id, [])
            self.assertEqual(self.api("POST", self.path + "/generate", {"expected_revision": 0})[0], 400)

    def test_stale_manual_edit_returns_old_provenance_not_fresh_result(self):
        saved = self.save()
        store.update_segment(self.video_id, self.video["segments"][0]["id"], {"source_text": "Changed"})
        status, edited = self.api("PUT", payload={"expected_revision": 1, "chapters": values("User correction")})
        self.assertEqual(status, 200, edited)
        self.assertTrue(edited["needs_update"])
        self.assertEqual(edited["source_revision"], saved["source_revision"])
        self.assertEqual(edited["revision"], 2)


class SharedChapterRouteTests(ChapterApiTestCase):
    def create_share(self, folder=False, **settings):
        path = f"/api/folders/{self.video['folder_id']}/shares" if folder else f"/api/videos/{self.video_id}/shares"
        payload = {"video_ids": [self.video_id], **settings} if folder else settings
        status, response = self.api("POST", path, payload)
        self.assertEqual(status, 201, response)
        return path, response["share"]

    def open_share(self, created):
        status, headers, raw = self.http("POST", created["path"] + "open", {})
        self.assertEqual(status, 200, raw)
        return json.loads(raw), headers["Set-Cookie"].split(";", 1)[0]

    def test_share_default_off_has_no_chapter_content_and_opt_in_is_read_only(self):
        saved = self.save()
        path, created = self.create_share()
        self.assertIs(created["allow_chapters"], False)
        with mock.patch.object(store, "_chapter_source", side_effect=AssertionError("permission off must not load chapters")):
            opened, cookie = self.open_share(created)
            self.assertEqual(opened["view"]["chapters"], {"enabled": False})
            self.assertEqual(self.api("GET", created["path"] + "view", cookie=cookie)[1]["view"]["chapters"], {"enabled": False})
        update = {"allow_chapters": True, "expected_settings_revision": 0}
        status, response = self.api("PUT", path + "/" + created["id"], update)
        self.assertEqual(status, 200, response)
        self.assertTrue(response["share"]["allow_chapters"])
        self.assertEqual(response["share"]["settings_revision"], 1)
        self.assertEqual(self.api("GET", created["path"] + "view", cookie=cookie)[0], 401)
        opened, cookie = self.open_share(created)
        self.assertEqual(opened["view"]["chapters"], {"enabled": True, **saved})
        self.assertEqual(self.api("GET", created["path"] + "view", cookie=cookie)[1]["view"]["chapters"],
                         {"enabled": True, **saved})
        for method, suffix in (("POST", "chapters/generate"), ("POST", "chapters"), ("PUT", "chapters")):
            self.assertIn(self.api(method, created["path"] + suffix, {"chapters": values()}, cookie=cookie)[0], (401, 404))
        self.assertEqual(store.get_chapters(self.video_id), saved)

    def test_permission_boolean_validation_settings_concurrency_and_owner_scope(self):
        for folder in (False, True):
            with self.subTest(folder=folder):
                for value in ("true", 1, None):
                    path = f"/api/folders/{self.video['folder_id']}/shares" if folder else f"/api/videos/{self.video_id}/shares"
                    payload = {"allow_chapters": value, **({"video_ids": [self.video_id]} if folder else {})}
                    self.assertEqual(self.api("POST", path, payload)[0], 400)
                path, created = self.create_share(folder=folder, allow_chapters=True)
                self.assertTrue(created["allow_chapters"])
                target = path + "/" + created["id"]
                self.assertEqual(self.api("PUT", target, {"allow_chapters": False, "expected_settings_revision": 0},
                                          cookie=self.other_cookie)[0], 404)
                self.assertEqual(self.api("PUT", target, {"allow_chapters": False})[0], 400)
                self.assertEqual(self.api("PUT", target, {"allow_chapters": "false", "expected_settings_revision": 0})[0], 400)
                self.assertEqual(self.api("PUT", target, {"allow_chapters": False, "expected_settings_revision": 0})[0], 200)
                self.assertEqual(self.api("PUT", target, {"allow_chapters": True, "expected_settings_revision": 0})[0], 409)
                status, response = self.api("GET", path)
                self.assertEqual(status, 200)
                self.assertFalse(response["shares"][0]["allow_chapters"])

    def test_switching_permission_off_removes_content_and_invalidates_old_grant(self):
        self.save()
        path, created = self.create_share(allow_chapters=True)
        opened, cookie = self.open_share(created)
        self.assertTrue(opened["view"]["chapters"]["enabled"])
        status, _ = self.api("PUT", path + "/" + created["id"], {"allow_chapters": False, "expected_settings_revision": 0})
        self.assertEqual(status, 200)
        status, response = self.api("GET", created["path"] + "view", cookie=cookie)
        self.assertEqual(status, 401)
        self.assertNotIn("Private chapters", json.dumps(response))
        opened, _ = self.open_share(created)
        self.assertEqual(opened["view"]["chapters"], {"enabled": False})

    def test_public_views_require_the_matching_live_grant_not_owner_identity(self):
        self.save()
        _, first = self.create_share(allow_chapters=True)
        _, second = self.create_share(allow_chapters=True)
        opened, cookie = self.open_share(first)
        self.assertTrue(opened["view"]["chapters"]["enabled"])
        for bad_cookie in ("", self.owner_cookie):
            self.assertEqual(self.api("GET", first["path"] + "view", cookie=bad_cookie)[0], 401)
        self.assertEqual(self.api("GET", second["path"] + "view", cookie=cookie)[0], 401)
        self.assertEqual(self.api("GET", first["path"] + f"videos/{self.foreign['id']}", cookie=cookie)[0], 404)

    def test_expiry_revocation_disabled_owner_and_source_replacement_never_expose_results(self):
        self.save()
        for mode in ("expired", "revoked", "disabled"):
            path, created = self.create_share(allow_chapters=True)
            _, cookie = self.open_share(created)
            if mode == "expired":
                with store.connect() as db:
                    db.execute("UPDATE video_shares SET expires_at = ? WHERE id = ?", (sharing._now() - 1, created["id"]))
            elif mode == "revoked":
                sharing.revoke_share(self.video_id, created["id"], OWNER)
            patcher = mock.patch.object(sharing, "_owner_allowed", return_value=False) if mode == "disabled" else mock.patch.object(ai, "complete")
            with patcher:
                status, response = self.api("GET", created["path"] + "view", cookie=cookie)
                self.assertIn(status, (403, 410))
                self.assertNotIn("Private chapters", json.dumps(response))
        _, created = self.create_share(allow_chapters=True)
        _, cookie = self.open_share(created)
        store.replace_media(self.video_id, "replacement.mp4", "replacement.mp4", "video/mp4")
        status, response = self.api("GET", created["path"] + "view", cookie=cookie)
        self.assertEqual(status, 410)
        self.assertNotIn("Private chapters", json.dumps(response))

    def test_folder_permission_is_default_off_selected_and_video_scoped(self):
        saved = self.save()
        second = seed_chapter_video(OWNER)
        second_saved = store.save_chapters(second["id"], values("Second private chapter"), 0, owner=OWNER)
        store.save_chapters(self.foreign["id"], values("Foreign private chapter"), 0, owner=OTHER)
        path, created = self.create_share(folder=True)
        opened, cookie = self.open_share(created)
        self.assertIn("folder", opened)
        target = created["path"] + f"videos/{self.video_id}"
        self.assertEqual(self.api("GET", target, cookie=cookie)[1]["view"]["chapters"], {"enabled": False})
        status, _ = self.api("PUT", path + "/" + created["id"], {"allow_chapters": True, "expected_settings_revision": 0})
        self.assertEqual(status, 200)
        _, cookie = self.open_share(created)
        self.assertEqual(self.api("GET", target, cookie=cookie)[1]["view"]["chapters"], {"enabled": True, **saved})
        for forbidden_id in (second["id"], self.foreign["id"]):
            status, response = self.api("GET", created["path"] + f"videos/{forbidden_id}", cookie=cookie)
            self.assertEqual(status, 410)
            self.assertNotIn("private chapter", json.dumps(response))
        sharing.update_folder_selection(self.video["folder_id"], created["id"], OWNER, [self.video_id, second["id"]])
        response = self.api("GET", created["path"] + f"videos/{second['id']}", cookie=cookie)[1]
        self.assertEqual(response["view"]["chapters"], {"enabled": True, **second_saved})
        self.assertNotEqual(response["view"]["chapters"]["video_id"], self.video_id)
        self.assertEqual(self.api("GET", created["path"] + "view", cookie=cookie)[0], 404)
        self.assertEqual(store.get_chapters(self.video_id), saved)
