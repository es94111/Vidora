"""Video titles keep their source text and remember a Traditional Chinese rendering.

The translation is stored beside the title instead of replacing it, so the
original stays searchable and the library can show both lines. A stale
translation must never outlive the title it was made from.
"""
import io
import unittest
from contextlib import redirect_stdout
from unittest import mock

from vidora import ai, server, store

from .helpers import ApiTestCase, StoreTestCase

OWNER = "local"
OTHER_OWNER = "someone@example.com"


class CleanTitleTranslationTests(unittest.TestCase):
    def test_a_plain_line_is_returned_as_is(self):
        self.assertEqual(ai.clean_title_translation("深度學習導論"), "深度學習導論")

    def test_a_code_fence_is_removed(self):
        self.assertEqual(ai.clean_title_translation("```\n深度學習導論\n```"), "深度學習導論")
        self.assertEqual(ai.clean_title_translation("```text\n深度學習導論\n```"), "深度學習導論")

    def test_a_labelled_reply_keeps_only_the_title(self):
        for raw in ("標題：深度學習導論", "翻譯:深度學習導論", "繁體中文：深度學習導論", "中文：深度學習導論"):
            with self.subTest(raw=raw):
                self.assertEqual(ai.clean_title_translation(raw), "深度學習導論")

    def test_wrapping_quotes_and_markers_are_stripped(self):
        for raw in ('「深度學習導論」', '"深度學習導論"', "**深度學習導論**", "《深度學習導論》"):
            with self.subTest(raw=raw):
                self.assertEqual(ai.clean_title_translation(raw), "深度學習導論")

    def test_notes_after_the_first_line_are_dropped(self):
        self.assertEqual(ai.clean_title_translation("深度學習導論\n\n希望有幫助。"), "深度學習導論")

    def test_inner_whitespace_is_collapsed_and_capped(self):
        self.assertEqual(ai.clean_title_translation("  深度   學習  "), "深度 學習")
        self.assertEqual(len(ai.clean_title_translation("字" * 400)), 160)

    def test_an_empty_reply_stays_empty(self):
        for raw in ("", "   ", None, "```\n```"):
            with self.subTest(raw=raw):
                self.assertEqual(ai.clean_title_translation(raw), "")


class TranslateTitleTests(unittest.TestCase):
    def translate(self, title, reply):
        with mock.patch.object(ai, "complete", return_value=reply) as complete:
            return ai.translate_title(title), complete

    def test_a_translation_comes_back_cleaned(self):
        translated, _ = self.translate("Introduction to Deep Learning", "```\n深度學習導論\n```")
        self.assertEqual(translated, "深度學習導論")

    def test_the_prompt_asks_for_taiwan_traditional_chinese(self):
        _, complete = self.translate("Introduction to Deep Learning", "深度學習導論")
        messages = complete.call_args.args[0]
        prompt = messages[1]["content"]
        self.assertIn("台灣繁體中文", prompt)
        self.assertIn("Introduction to Deep Learning", prompt)
        self.assertIn("只回傳翻譯後的一行標題", prompt)
        self.assertIn("台灣用語", messages[0]["content"])

    def test_a_blank_title_is_not_sent_to_the_model(self):
        with mock.patch.object(ai, "complete") as complete:
            self.assertEqual(ai.translate_title("   "), "")
        complete.assert_not_called()

    def test_an_unchanged_reply_is_reported_as_missing(self):
        translated, _ = self.translate("ML", "ML")
        self.assertEqual(translated, "")


class VideoTitleStoreTests(StoreTestCase):
    def test_a_translation_is_stored_beside_the_title(self):
        video = store.create_video("深度學習導論", owner=OWNER, translated_title="深度學習導論")
        self.assertEqual(video["title"], "深度學習導論")
        self.assertEqual(video["translated_title"], "深度學習導論")

    def test_a_translation_defaults_to_empty(self):
        video = store.create_video("Course", owner=OWNER)
        self.assertEqual(video["translated_title"], "")

    def test_a_stored_translation_is_normalised(self):
        video = store.create_video("Course", owner=OWNER, translated_title="  深度   學習  ")
        self.assertEqual(video["translated_title"], "深度 學習")
        capped = store.update_video(video["id"], {"translated_title": "字" * 400}, owner=OWNER)
        self.assertEqual(len(capped["translated_title"]), 160)

    def test_a_new_title_clears_the_stale_translation(self):
        video = store.create_video("Course", owner=OWNER, translated_title="課程")
        updated = store.update_video(video["id"], {"title": "Advanced Course"}, owner=OWNER)
        self.assertEqual(updated["title"], "Advanced Course")
        self.assertEqual(updated["translated_title"], "")
        self.assertEqual(store.get_video(video["id"], owner=OWNER)["translated_title"], "")

    def test_saving_the_same_title_keeps_its_translation(self):
        video = store.create_video("Course", owner=OWNER, translated_title="課程")
        updated = store.update_video(video["id"], {"title": "  Course  "}, owner=OWNER)
        self.assertEqual(updated["translated_title"], "課程")

    def test_a_translation_supplied_with_a_new_title_is_kept(self):
        video = store.create_video("Course", owner=OWNER, translated_title="課程")
        updated = store.update_video(
            video["id"], {"title": "Advanced Course", "translated_title": "進階課程"}, owner=OWNER,
        )
        self.assertEqual(updated["translated_title"], "進階課程")

    def test_a_blank_title_is_still_rejected(self):
        video = store.create_video("Course", owner=OWNER, translated_title="課程")
        with self.assertRaises(ValueError):
            store.update_video(video["id"], {"title": "   "}, owner=OWNER)

    def test_another_owner_cannot_read_or_change_the_translation(self):
        video = store.create_video("Course", owner=OWNER, translated_title="課程")
        self.assertIsNone(store.get_video(video["id"], owner=OTHER_OWNER))
        self.assertIsNone(store.update_video(
            video["id"], {"translated_title": "別人的"}, owner=OTHER_OWNER,
        ))
        self.assertEqual(store.get_video(video["id"], owner=OWNER)["translated_title"], "課程")

    def test_search_matches_the_translated_title(self):
        translated = store.create_video("Introduction", owner=OWNER, translated_title="深度學習導論")
        store.create_video("其他影片", owner=OWNER, translated_title="烹飪基礎")
        found = store.list_videos(owner=OWNER, search="深度")
        self.assertEqual([video["id"] for video in found], [translated["id"]])

    def test_search_still_matches_the_original_title(self):
        video = store.create_video("Deep Learning", owner=OWNER, translated_title="深度學習")
        found = store.list_videos(owner=OWNER, search="Learning")
        self.assertEqual([item["id"] for item in found], [video["id"]])


class VideoTitleApiTests(ApiTestCase):
    def test_creating_a_video_translates_and_saves_the_title(self):
        with mock.patch.object(server.ai, "translate_title", return_value="深度學習導論") as translate:
            status, payload = self.request("POST", "/api/videos", {"title": "Introduction to Deep Learning"})
        self.assertEqual(status, 201)
        self.assertEqual(payload["video"]["title"], "Introduction to Deep Learning")
        self.assertEqual(payload["video"]["translated_title"], "深度學習導論")
        translate.assert_called_once_with("Introduction to Deep Learning")
        saved = store.get_video(payload["video"]["id"], owner=OWNER)
        self.assertEqual(saved["translated_title"], "深度學習導論")

    def test_renaming_a_video_replaces_the_translation(self):
        video = store.create_video("Course", owner=OWNER, translated_title="課程")
        with mock.patch.object(server.ai, "translate_title", return_value="進階課程") as translate:
            status, payload = self.request("PUT", f"/api/videos/{video['id']}", {"title": "Advanced Course"})
        self.assertEqual(status, 200)
        self.assertEqual(payload["video"]["translated_title"], "進階課程")
        translate.assert_called_once_with("Advanced Course")
        self.assertEqual(store.get_video(video["id"], owner=OWNER)["translated_title"], "進階課程")

    def test_an_explicit_translation_skips_the_model(self):
        video = store.create_video("Course", owner=OWNER)
        with mock.patch.object(server.ai, "translate_title") as translate:
            status, payload = self.request("PUT", f"/api/videos/{video['id']}", {
                "title": "Advanced Course", "translated_title": "進階課程",
            })
        self.assertEqual(status, 200)
        self.assertEqual(payload["video"]["translated_title"], "進階課程")
        translate.assert_not_called()
        self.assertEqual(store.get_video(video["id"], owner=OWNER)["translated_title"], "進階課程")

    def test_a_favourite_toggle_never_calls_the_model(self):
        video = store.create_video("Course", owner=OWNER, translated_title="課程")
        with mock.patch.object(server.ai, "translate_title") as translate:
            status, payload = self.request("PUT", f"/api/videos/{video['id']}", {"favorite": True})
        self.assertEqual(status, 200)
        self.assertEqual(payload["video"]["translated_title"], "課程")
        translate.assert_not_called()

    def test_a_failed_translation_still_saves_the_title(self):
        with mock.patch.object(server.ai, "translate_title", side_effect=RuntimeError("model down")), \
                redirect_stdout(io.StringIO()) as output:
            status, payload = self.request("POST", "/api/videos", {"title": "Introduction"})
        self.assertEqual(status, 201)
        self.assertEqual(payload["video"]["title"], "Introduction")
        self.assertEqual(payload["video"]["translated_title"], "")
        self.assertIn("title translation failed", output.getvalue())

    def test_a_failed_rename_translation_keeps_the_original_title(self):
        video = store.create_video("Course", owner=OWNER, translated_title="課程")
        with mock.patch.object(server.ai, "translate_title", side_effect=RuntimeError("model down")), \
                redirect_stdout(io.StringIO()):
            status, payload = self.request("PUT", f"/api/videos/{video['id']}", {"title": "Advanced Course"})
        self.assertEqual(status, 200)
        self.assertEqual(payload["video"]["title"], "Advanced Course")
        self.assertEqual(payload["video"]["translated_title"], "")

    def test_no_api_key_leaves_the_translation_empty(self):
        with mock.patch.object(server.ai, "has_api_key", return_value=False) as key, \
                mock.patch.object(server.ai, "translate_title") as translate:
            status, payload = self.request("POST", "/api/videos", {"title": "Introduction"})
        self.assertEqual(status, 201)
        self.assertEqual(payload["video"]["translated_title"], "")
        key.assert_called()
        translate.assert_not_called()

    def test_the_video_list_exposes_both_titles(self):
        store.create_video("Introduction", owner=OWNER, translated_title="深度學習導論")
        status, payload = self.request("GET", "/api/videos")
        self.assertEqual(status, 200)
        video = payload["videos"][0]
        self.assertEqual((video["title"], video["translated_title"]), ("Introduction", "深度學習導論"))


if __name__ == "__main__":
    unittest.main()
