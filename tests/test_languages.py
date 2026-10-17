import unittest
from unittest import mock

from vidora import languages, server, store

from .helpers import ApiTestCase, StoreTestCase

OWNER = "alice@example.com"
OTHER_OWNER = "bob@example.com"
# The HTTP harness runs with authentication disabled, so routes see LOCAL_OWNER.
API_OWNER = server.LOCAL_OWNER


class CatalogueTests(unittest.TestCase):
    def test_the_catalogue_covers_the_planned_languages(self):
        entries = languages.catalogue()
        self.assertGreaterEqual(len(entries), 30)
        codes = {entry["code"] for entry in entries}
        for code in ("en", "zh", "ja", "ko", "fr", "de", "es", "pt", "it", "ru", "vi", "th",
                     "id", "ms", "tl", "hi", "ar", "tr", "nl", "pl", "sv", "da", "no", "fi",
                     "uk", "cs", "el", "he", "hu", "ro"):
            self.assertIn(code, codes, code)

    def test_regions_share_a_provider_code(self):
        self.assertEqual(languages.code_of("es-MX"), "es")
        self.assertEqual(languages.code_of("es-ES"), "es")
        self.assertEqual(languages.code_of("pt-BR"), "pt")
        self.assertNotEqual(languages.label_of("es-MX"), languages.label_of("es-ES"))

    def test_labels_are_available_in_both_directions(self):
        self.assertEqual(languages.label_of("ja"), "日文")
        self.assertEqual(languages.label_for_code("ja"), "日文")
        self.assertEqual(languages.label_for_code("zz"), "")
        self.assertEqual(languages.label_of("zz"), "")

    def test_every_entry_is_well_formed(self):
        for entry in languages.catalogue():
            self.assertTrue(entry["id"])
            self.assertTrue(entry["code"])
            self.assertTrue(entry["label"])
            self.assertTrue(entry["label_en"])
            self.assertLessEqual(len(entry["code"]), 5)


class NormaliseTests(unittest.TestCase):
    def test_auto_never_carries_a_language(self):
        self.assertEqual(languages.normalise({"moce": "x", "mode": "auto", "ids": ["ja"]}),
                         {"mode": "auto", "ids": []})
        self.assertEqual(languages.normalise(None), {"mode": "auto", "ids": []})
        self.assertEqual(languages.normalise({}), {"mode": "auto", "ids": []})

    def test_a_fixed_selection_needs_exactly_one_language(self):
        self.assertEqual(languages.normalise(mode="fixed", ids=["ja"]), {"mode": "fixed", "ids": ["ja"]})
        with self.assertRaises(languages.LanguageSelectionError):
            languages.normalise(mode="fixed", ids=[])
        with self.assertRaises(languages.LanguageSelectionError):
            languages.normalise(mode="fixed", ids=["ja", "ko"])

    def test_candidates_need_at_least_two_and_at_most_the_limit(self):
        self.assertEqual(
            languages.normalise(mode="candidates", ids=["ja", "ko"]), {"mode": "candidates", "ids": ["ja", "ko"]},
        )
        with self.assertRaises(languages.LanguageSelectionError):
            languages.normalise(mode="candidates", ids=["ja"])
        too_many = ["ja", "ko", "en", "fr", "de"]
        with self.assertRaises(languages.LanguageSelectionError):
            languages.normalise(mode="candidates", ids=too_many)

    def test_unknown_entries_and_modes_are_rejected(self):
        with self.assertRaises(languages.LanguageSelectionError):
            languages.normalise(mode="fixed", ids=["klingon"])
        with self.assertRaises(languages.LanguageSelectionError):
            languages.normalise(mode="guess", ids=["ja"])
        with self.assertRaises(languages.LanguageSelectionError):
            languages.normalise(mode="fixed", ids={"ja": True})
        with self.assertRaises(languages.LanguageSelectionError):
            languages.normalise(mode="candidates", ids=[{"id": "ja"}, "ko"])

    def test_duplicates_and_blank_entries_are_dropped(self):
        self.assertEqual(
            languages.normalise(mode="candidates", ids=["ja", "ja", "", None, "ko"]),
            {"mode": "candidates", "ids": ["ja", "ko"]},
        )

    def test_a_single_language_string_is_accepted(self):
        self.assertEqual(languages.normalise(mode="fixed", ids="ja"), {"mode": "fixed", "ids": ["ja"]})


class ResolveTests(unittest.TestCase):
    def test_fixed_uses_the_provider_code_and_no_verification(self):
        request = languages.resolve({"mode": "fixed", "ids": ["pt-BR"]})
        self.assertEqual(request["code"], "pt")
        self.assertEqual(request["candidate_codes"], [])
        self.assertFalse(request["verify"])

    def test_candidates_delegate_detection_and_ask_for_verification(self):
        request = languages.resolve({"mode": "candidates", "ids": ["es-MX", "es-ES", "ja"]})
        self.assertEqual(request["code"], "", "the provider must detect the language itself")
        self.assertEqual(request["candidate_codes"], ["es", "ja"], "region variants share one code")
        self.assertTrue(request["verify"])

    def test_auto_sends_nothing_specific(self):
        request = languages.resolve({"mode": "auto", "ids": []})
        self.assertEqual((request["code"], request["candidate_codes"], request["verify"]), ("", [], False))

    def test_describe_reports_a_mismatch_and_labels(self):
        described = languages.describe({"mode": "candidates", "ids": ["ja", "ko"]}, detected="en")
        self.assertEqual(described["labels"], ["日文", "韓文"])
        self.assertEqual(described["detected_label"], "英文")
        self.assertTrue(described["mismatch"])
        matched = languages.describe({"mode": "candidates", "ids": ["ja", "ko"]}, detected="ko")
        self.assertFalse(matched["mismatch"])
        self.assertFalse(languages.describe({"mode": "auto", "ids": []}, detected="en")["mismatch"])

    def test_summary_is_short_and_stable(self):
        self.assertEqual(languages.summary({"mode": "auto", "ids": []}), "auto")
        self.assertEqual(languages.summary({"mode": "fixed", "ids": ["ja"]}), "ja")
        self.assertEqual(languages.summary({"mode": "candidates", "ids": ["ja", "ko"]}), "ja,ko")


class LanguageStoreTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=OWNER)

    def test_a_new_video_starts_with_automatic_detection(self):
        self.assertEqual(self.video["language"]["mode"], "auto")
        self.assertEqual(self.video["language"]["ids"], [])
        self.assertEqual(self.video["language"]["detected"], "")

    def test_a_selection_is_saved_and_read_back(self):
        updated = store.update_language(self.video["id"], {"mode": "fixed", "ids": ["ja"]}, owner=OWNER)
        self.assertEqual(updated["language"]["mode"], "fixed")
        self.assertEqual(updated["language"]["ids"], ["ja"])
        self.assertEqual(updated["language"]["code"], "ja")
        self.assertEqual(updated["language"]["labels"], ["日文"])
        self.assertEqual(store.get_video(self.video["id"], owner=OWNER)["language"]["ids"], ["ja"])

    def test_candidates_are_saved_with_their_codes(self):
        updated = store.update_language(
            self.video["id"], {"mode": "candidates", "ids": ["ja", "ko"]}, owner=OWNER,
        )
        self.assertEqual(updated["language"]["candidate_codes"], ["ja", "ko"])

    def test_an_unusable_selection_is_refused(self):
        with self.assertRaises(ValueError):
            store.update_language(self.video["id"], {"mode": "fixed", "ids": []}, owner=OWNER)
        with self.assertRaises(ValueError):
            store.update_language(self.video["id"], {"mode": "candidates", "ids": ["ja"]}, owner=OWNER)
        self.assertEqual(store.get_video(self.video["id"], owner=OWNER)["language"]["mode"], "auto")

    def test_another_owner_cannot_change_the_setting(self):
        self.assertIsNone(store.update_language(self.video["id"], {"mode": "fixed", "ids": ["ja"]}, owner=OTHER_OWNER))
        self.assertEqual(store.get_video(self.video["id"], owner=OWNER)["language"]["mode"], "auto")

    def test_the_detected_language_is_recorded(self):
        store.update_language(self.video["id"], {"mode": "candidates", "ids": ["ja", "ko"]}, owner=OWNER)
        store.record_detected_language(self.video["id"], "EN")
        described = store.get_video(self.video["id"], owner=OWNER)["language"]
        self.assertEqual(described["detected"], "en")
        self.assertTrue(described["mismatch"])
        self.assertEqual(described["detected_label"], "英文")

    def test_an_empty_detection_is_ignored(self):
        self.assertIsNone(store.record_detected_language(self.video["id"], ""))
        self.assertEqual(store.get_video(self.video["id"], owner=OWNER)["language"]["detected"], "")

    def test_the_legacy_column_keeps_a_readable_summary(self):
        store.update_language(self.video["id"], {"mode": "fixed", "ids": ["es-MX"]}, owner=OWNER)
        with store.connect() as db:
            summary = db.execute(
                "SELECT language_selection FROM videos WHERE id = ?", (self.video["id"],)
            ).fetchone()[0]
        self.assertEqual(summary, "es-MX")


class LanguageRouteTests(ApiTestCase):
    def test_the_catalogue_is_served(self):
        status, payload = self.request("GET", "/api/languages")
        self.assertEqual(status, 200)
        self.assertGreaterEqual(len(payload["languages"]), 30)
        self.assertEqual(payload["modes"], list(languages.MODES))
        self.assertEqual(payload["max_candidates"], languages.MAX_CANDIDATES)
        self.assertIn("label", payload["languages"][0])

    def test_a_video_selection_is_saved_through_the_api(self):
        video = store.create_video("影片", owner=API_OWNER)
        status, payload = self.request(
            "PUT", f"/api/videos/{video['id']}/language", {"mode": "fixed", "ids": ["ja"]},
        )
        self.assertEqual(status, 200)
        self.assertEqual(payload["video"]["language"]["ids"], ["ja"])
        status, payload = self.request(
            "PUT", f"/api/videos/{video['id']}/language", {"mode": "candidates", "ids": ["ja", "ko"]},
        )
        self.assertEqual(status, 200)
        self.assertEqual(payload["video"]["language"]["mode"], "candidates")

    def test_a_bad_selection_answers_400(self):
        video = store.create_video("影片", owner=API_OWNER)
        status, payload = self.request(
            "PUT", f"/api/videos/{video['id']}/language", {"mode": "candidates", "ids": ["ja"]},
        )
        self.assertEqual(status, 400)
        self.assertIn("至少需要兩種", payload["error"])

    def test_an_unknown_video_is_not_found(self):
        status, _ = self.request(
            "PUT", f"/api/videos/{'0' * 36}/language", {"mode": "auto", "ids": []},
        )
        self.assertEqual(status, 404)

    def test_the_selection_is_visible_in_the_library_list(self):
        video = store.create_video("影片", owner=API_OWNER)
        self.request("PUT", f"/api/videos/{video['id']}/language", {"mode": "fixed", "ids": ["ko"]})
        status, payload = self.request("GET", "/api/videos")
        listed = [item for item in payload["videos"] if item["id"] == video["id"]][0]
        self.assertEqual(listed["language"]["labels"], ["韓文"])


class ImportSelectionTests(ApiTestCase):
    """G03: 匯入、上傳與重新轉錄共用同一個 `{mode, ids}` 語言選擇。"""

    def setUp(self):
        super().setUp()
        self.storage.objects["local/media.mp4"] = b"video-bytes"
        self.video = store.create_video("測試影片", owner=API_OWNER)
        store.update_video(self.video["id"], {
            "media_key": "local/media.mp4", "filename": "v.mp4", "duration_ms": 1000,
        })

    def test_an_imported_video_keeps_the_selection_it_was_imported_with(self):
        with mock.patch.object(server, "_validate_public_url", side_effect=lambda url: url):
            status, payload = self.request("POST", "/api/videos/import-url", {
                "url": "https://example.test/v.mp4",
                "language_selection": {"mode": "candidates", "ids": ["ja", "ko"]},
            })
        self.assertEqual(status, 202)
        video = store.get_video(payload["video"]["id"], owner=API_OWNER)
        self.assertEqual(video["language"]["mode"], "candidates")
        self.assertEqual(video["language"]["ids"], ["ja", "ko"])
        self.assertEqual(payload["job"]["params"]["language"]["mode"], "candidates")
        self.assertEqual(payload["job"]["language"], "ja,ko")

    def test_the_legacy_language_string_still_forces_one_language(self):
        with mock.patch.object(server, "_validate_public_url", side_effect=lambda url: url):
            status, payload = self.request("POST", "/api/videos/import-url", {
                "url": "https://example.test/v.mp4", "language": "es-MX",
            })
        self.assertEqual(status, 202)
        video = store.get_video(payload["video"]["id"], owner=API_OWNER)
        self.assertEqual(video["language"]["ids"], ["es-MX"], "the region id must survive the conversion")
        self.assertEqual(payload["job"]["params"]["language"], {"mode": "fixed", "ids": ["es-MX"]})

    def test_an_unknown_language_is_refused_before_anything_is_created(self):
        with mock.patch.object(server, "_validate_public_url", side_effect=lambda url: url):
            status, payload = self.request("POST", "/api/videos/import-url", {
                "url": "https://example.test/v.mp4", "language_selection": {"mode": "fixed", "ids": ["xx"]},
            })
        self.assertEqual(status, 400)
        self.assertIn("語言", payload["error"])

    def test_a_transcription_job_pins_its_language_selection(self):
        status, payload = self.request("POST", f"/api/videos/{self.video['id']}/jobs", {
            "kind": "transcribe", "language_selection": {"mode": "fixed", "ids": ["ja"]},
        })
        self.assertEqual(status, 202)
        self.assertEqual(payload["job"]["params"]["language"], {"mode": "fixed", "ids": ["ja"]})
        self.assertEqual(payload["job"]["language"], "ja")
        # The video setting is separate: a one-off job must not silently change it.
        self.assertEqual(
            store.get_video(self.video["id"], owner=API_OWNER)["language"]["mode"], "auto",
        )

    def test_a_job_without_a_selection_uses_the_video_setting(self):
        store.update_language(self.video["id"], {"mode": "fixed", "ids": ["ko"]}, owner=API_OWNER)
        status, payload = self.request("POST", f"/api/videos/{self.video['id']}/jobs", {"kind": "transcribe"})
        self.assertEqual(status, 202)
        self.assertNotIn("language", payload["job"]["params"])
        self.assertEqual(payload["job"]["language"], "ko")

    def test_a_bad_job_selection_answers_400(self):
        status, payload = self.request("POST", f"/api/videos/{self.video['id']}/jobs", {
            "kind": "transcribe", "language_selection": {"mode": "candidates", "ids": ["ja"]},
        })
        self.assertEqual(status, 400)
        self.assertIn("至少需要兩種", payload["error"])

    def test_a_non_transcription_job_ignores_the_selection(self):
        store.replace_segments(self.video["id"], [{"start_ms": 0, "end_ms": 500, "source_text": "a"}])
        status, payload = self.request("POST", f"/api/videos/{self.video['id']}/jobs", {
            "kind": "translate", "language_selection": {"mode": "fixed", "ids": ["ja"]},
        })
        self.assertEqual(status, 202)
        self.assertNotIn("language", payload["job"]["params"])

    def test_the_processing_route_accepts_the_shared_selection(self):
        status, payload = self.request("POST", f"/api/videos/{self.video['id']}/process", {
            "language_selection": {"mode": "fixed", "ids": ["fr"]},
        })
        self.assertEqual(status, 202)
        self.assertEqual(payload["job"]["params"]["language"], {"mode": "fixed", "ids": ["fr"]})
        self.assertEqual(
            store.get_video(self.video["id"], owner=API_OWNER)["language"]["ids"], ["fr"],
        )
