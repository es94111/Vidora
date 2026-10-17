import unittest

from vidora import server, store

from .helpers import ApiTestCase, StoreTestCase

OWNER = "alice@example.com"
BOB = "bob@example.com"
API_OWNER = server.LOCAL_OWNER


class ReadingConsistencyTests(StoreTestCase):
    """Every editing path must treat generated reading products the same way."""

    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=OWNER)
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 900, "source_text": "one", "translated_text": ""},
        ], owner=OWNER)
        store.save_reading_assets(self.video["id"], {"summary": "s1"}, owner=OWNER)

    def kept(self):
        return store.get_reading_assets(self.video["id"], owner=OWNER)["summary"]

    def test_a_single_cue_edit_keeps_the_products_readable(self):
        saved = store.list_segments(self.video["id"], owner=OWNER)
        store.update_segment(self.video["id"], saved[0]["id"], {"translated_text": "一"}, owner=OWNER)
        self.assertEqual(self.kept()["body"], "s1")
        self.assertTrue(self.kept()["needs_update"])

    def test_a_reimport_keeps_the_products_readable(self):
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 900, "source_text": "two", "translated_text": ""},
        ], owner=OWNER)
        self.assertEqual(self.kept()["body"], "s1")
        self.assertTrue(self.kept()["needs_update"])

    def test_a_retranslation_keeps_the_products_readable(self):
        saved = store.list_segments(self.video["id"], owner=OWNER)
        store.update_translations(self.video["id"], [(saved[0]["id"], "一")], owner=OWNER)
        self.assertEqual(self.kept()["body"], "s1")
        self.assertTrue(self.kept()["needs_update"])

    def test_a_source_switch_keeps_the_products_readable(self):
        store.replace_media(self.video["id"], "v1.mp4", "k1", "video/mp4")
        store.replace_media(self.video["id"], "v2.mp4", "k2", "video/mp4")
        self.assertEqual(self.kept()["body"], "s1")
        self.assertTrue(self.kept()["needs_update"], "the live subtitles were replaced")

    def test_attaching_the_first_source_does_not_flag_anything(self):
        store.replace_media(self.video["id"], "v1.mp4", "k1", "video/mp4")
        self.assertFalse(self.kept()["needs_update"], "nothing was replaced yet")

    def test_generating_again_clears_the_flag(self):
        saved = store.list_segments(self.video["id"], owner=OWNER)
        store.update_segment(self.video["id"], saved[0]["id"], {"translated_text": "一"}, owner=OWNER)
        store.save_reading_assets(
            self.video["id"], {"summary": "s2"}, owner=OWNER,
            source_revision=store.subtitle_revision(self.video["id"], owner=OWNER),
        )
        self.assertEqual(self.kept()["body"], "s2")
        self.assertFalse(self.kept()["needs_update"])
        self.assertFalse(store.reading_status(self.video["id"])["needs_update"])

    def test_the_kept_copies_are_still_archived(self):
        saved = store.list_segments(self.video["id"], owner=OWNER)
        store.update_segment(self.video["id"], saved[0]["id"], {"translated_text": "一"}, owner=OWNER)
        versions = store.list_reading_asset_versions(self.video["id"], owner=OWNER)
        self.assertEqual([item["body"] for item in versions], ["s1"])


class CueRevisionTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=API_OWNER)
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 900, "source_text": "one", "translated_text": ""},
        ], owner=API_OWNER)

    def segment_id(self):
        return store.list_segments(self.video["id"], owner=API_OWNER)[0]["id"]

    def test_a_cue_edit_reports_the_new_revision(self):
        status, payload = self.request(
            "PUT", f"/api/videos/{self.video['id']}/transcript/{self.segment_id()}",
            {"translated_text": "一"},
        )
        self.assertEqual(status, 200, payload)
        self.assertEqual(payload["revision"], 2)
        self.assertEqual(payload["segment"]["translated_text"], "一")
        self.assertEqual(store.subtitle_revision(self.video["id"], owner=API_OWNER), 2)

    def test_the_reported_revision_makes_a_batch_apply_succeed(self):
        status, payload = self.request(
            "PUT", f"/api/videos/{self.video['id']}/transcript/{self.segment_id()}",
            {"translated_text": "一"},
        )
        revision = payload["revision"]
        status, applied = self.request(
            "PUT", f"/api/videos/{self.video['id']}/subtitles",
            {"operations": [{"type": "replace", "find": "one", "replace": "ONE"}], "base_revision": revision},
        )
        self.assertEqual(status, 200, applied)
        self.assertTrue(applied["applied"])
        self.assertEqual(applied["previous_revision"], revision)

    def test_an_unknown_segment_is_still_not_found(self):
        status, _ = self.request("PUT", f"/api/videos/{self.video['id']}/transcript/999999", {"source_text": "x"})
        self.assertEqual(status, 404)


class ReadingVersionRouteTests(ApiTestCase):
    def test_kept_reading_copies_can_be_listed(self):
        video = store.create_video("影片", owner=API_OWNER)
        store.replace_segments(video["id"], [
            {"start_ms": 0, "end_ms": 900, "source_text": "one", "translated_text": ""},
        ], owner=API_OWNER)
        store.save_reading_assets(video["id"], {"summary": "s1"}, owner=API_OWNER)
        store.replace_segments(video["id"], [
            {"start_ms": 0, "end_ms": 900, "source_text": "two", "translated_text": ""},
        ], owner=API_OWNER)

        status, payload = self.request("GET", f"/api/videos/{video['id']}/reading-versions")
        self.assertEqual(status, 200)
        self.assertEqual([item["body"] for item in payload["versions"]], ["s1"])
        self.assertEqual(payload["revision"], 2)
        self.assertTrue(payload["needs_update"])
        self.assertIn("summary", payload["stale_kinds"])

    def test_an_unknown_video_is_not_found(self):
        status, _ = self.request("GET", f"/api/videos/{'0' * 36}/reading-versions")
        self.assertEqual(status, 404)

    def test_a_foreign_video_is_not_found(self):
        other = store.create_video("別人的", owner=BOB)
        status, _ = self.request("GET", f"/api/videos/{other['id']}/reading-versions")
        self.assertEqual(status, 404)


class GenerationScopeTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.alice = store.create_video("愛麗絲的", owner=OWNER)
        self.bob = store.create_video("鮑伯的", owner=BOB)
        self.generation = store.start_chat_generation("", self.alice["id"], "愛麗絲的私密問題", owner=OWNER)

    def test_another_account_cannot_take_over_an_identifier(self):
        taken = store.start_chat_generation(
            self.generation["id"], self.bob["id"], "鮑伯的問題", owner=BOB,
        )
        self.assertIsNone(taken, "a foreign identifier must not be handed back")
        kept = store.get_chat_generation(self.generation["id"], owner=OWNER)
        self.assertEqual(kept["question"], "愛麗絲的私密問題")
        self.assertEqual(kept["video_id"], self.alice["id"])
        self.assertEqual(kept["status"], "running", "and must not be reset by someone else")

    def test_a_foreign_finish_writes_nothing(self):
        store.finish_chat_generation(
            self.generation["id"], "completed", answer_message_id="bob-message", video_id=self.bob["id"],
        )
        kept = store.get_chat_generation(self.generation["id"], owner=OWNER)
        self.assertEqual(kept["status"], "running")
        self.assertIsNone(kept["answer_message_id"])

    def test_the_owner_can_finish_and_read_it_back(self):
        store.finish_chat_generation(
            self.generation["id"], "completed", answer_message_id="mine", video_id=self.alice["id"],
        )
        self.assertEqual(store.get_chat_generation(self.generation["id"], owner=OWNER)["answer_message_id"], "mine")

    def test_the_owner_can_resume_a_stopped_identifier(self):
        store.cancel_chat_generation(self.generation["id"], owner=OWNER)
        again = store.start_chat_generation(self.generation["id"], self.alice["id"], "再問一次", owner=OWNER)
        self.assertEqual(again["status"], "cancelled", "a stopped identifier stays stopped")
        self.assertEqual(again["question"], "愛麗絲的私密問題")

    def test_the_cancellation_guard_can_be_scoped_to_the_video(self):
        store.cancel_chat_generation(self.generation["id"], owner=OWNER)
        self.assertTrue(store.chat_generation_cancelled(self.generation["id"], self.alice["id"]))
        self.assertFalse(store.chat_generation_cancelled(self.generation["id"], self.bob["id"]))


class DownloadCacheHeaderTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=API_OWNER)
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 900, "source_text": "one", "translated_text": "一"},
        ], owner=API_OWNER)

    def headers_for(self, path):
        import urllib.request
        request = urllib.request.Request(self.base_url + path, method="GET")
        with urllib.request.urlopen(request, timeout=10) as response:
            return response.headers.get("Cache-Control")

    def test_subtitle_downloads_are_not_cacheable(self):
        self.assertEqual(
            self.headers_for(f"/api/videos/{self.video['id']}/captions?format=vtt"), "no-store",
        )

    def test_bundles_are_not_cacheable(self):
        self.assertEqual(self.headers_for(f"/api/videos/{self.video['id']}/bundle"), "no-store")
