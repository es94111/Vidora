import io
import unittest
import zipfile

from vidora import server, store
from vidora.subtitle_layout import layout_segment

from .helpers import ApiTestCase

API_OWNER = server.LOCAL_OWNER
SEGMENTS = [
    {"start_ms": 0, "end_ms": 1000, "source_text": "line 0", "translated_text": "第 0 行"},
    {"start_ms": 1000, "end_ms": 2000, "source_text": "line 1", "translated_text": "第 1 行"},
]


class ReadingProvenanceTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=API_OWNER)
        store.replace_segments(self.video["id"], SEGMENTS, owner=API_OWNER)
        store.save_reading_assets(
            self.video["id"], {"intro_zh": "簡介"}, owner=API_OWNER,
            source_revision=1, model="test-model",
        )

    def test_an_asset_records_the_revision_it_came_from(self):
        assets = store.get_reading_assets(self.video["id"], owner=API_OWNER)
        self.assertEqual(assets["intro_zh"]["source_revision"], 1)
        self.assertEqual(assets["intro_zh"]["model"], "test-model")
        self.assertFalse(assets["intro_zh"]["needs_update"])

    def test_an_edit_marks_the_asset_as_needing_a_refresh(self):
        store.update_subtitles(self.video["id"], [{"type": "delete", "id": 1}], owner=API_OWNER)
        status = store.reading_status(self.video["id"])
        self.assertEqual(status["revision"], 2)
        self.assertTrue(status["needs_update"])
        self.assertIn("intro_zh", status["stale_kinds"])

    def test_an_asset_without_an_origin_asks_for_a_refresh(self):
        other = store.create_video("舊影片", owner=API_OWNER)
        store.replace_segments(other["id"], SEGMENTS, owner=API_OWNER)
        with store.connect() as db:
            db.execute(
                "INSERT INTO reading_assets(video_id, kind, body, updated_at) VALUES (?, 'intro_zh', '舊的', ?)",
                (other["id"], store._now()),
            )
        assets = store.get_reading_assets(other["id"], owner=API_OWNER)
        self.assertEqual(assets["intro_zh"]["source_revision"], 0)
        self.assertTrue(assets["intro_zh"]["needs_update"], "an asset of unknown origin must be refreshed")
        self.assertTrue(store.reading_status(other["id"])["needs_update"])

    def test_the_reading_route_reports_the_revision(self):
        status, payload = self.request("GET", f"/api/videos/{self.video['id']}/reading")
        self.assertEqual(status, 200)
        self.assertEqual(payload["revision"], 1)
        self.assertFalse(payload["needs_update"])
        document = [item for item in payload["documents"] if item["kind"] == "intro_zh"][0]
        self.assertEqual(document["source_revision"], 1)
        self.assertEqual(document["model"], "test-model")
        self.assertFalse(document["needs_update"])

    def test_the_route_flags_stale_products_after_an_edit(self):
        store.update_subtitles(self.video["id"], [{"type": "delete", "id": 1}], owner=API_OWNER)
        status, payload = self.request("GET", f"/api/videos/{self.video['id']}/reading")
        self.assertTrue(payload["needs_update"])
        self.assertEqual(payload["stale_kinds"], ["intro_zh"])

    def test_legacy_structured_summary_is_rendered_for_reading_and_ask_ai(self):
        legacy = {
            "core_conclusion": "演化概念可用來搜尋較短路線。",
            "chapter_highlights": ["定義適應度", "選擇、交叉與突變"],
            "key_quotes": ["自然界善於最佳化。"],
            "action_items": ["測試不同的突變方法"],
        }
        store.save_reading_assets(
            self.video["id"], {"summary_full_original": repr(legacy)},
            owner=API_OWNER, source_revision=store.subtitle_revision(self.video["id"], owner=API_OWNER),
        )
        status, payload = self.request("GET", f"/api/videos/{self.video['id']}/reading")
        self.assertEqual(status, 200)
        document = next(item for item in payload["documents"] if item["kind"] == "summary_full_original")
        self.assertTrue(document["available"])
        self.assertEqual(document["format_version"], 1)
        self.assertIn("## Core conclusion", document["body"])
        self.assertNotIn("core_conclusion", document["body"])
        self.assertEqual(payload["invalid_format_kinds"], [])

        summary = server._ask_summary(
            store.get_video(self.video["id"], with_segments=True), owner=API_OWNER,
        )
        self.assertIn("## Core conclusion", summary["body"])

    def test_unrecognized_complete_summary_is_marked_invalid(self):
        store.save_reading_assets(
            self.video["id"], {"summary_full_zh": "{not a summary object"},
            owner=API_OWNER, source_revision=store.subtitle_revision(self.video["id"], owner=API_OWNER),
        )
        status, payload = self.request("GET", f"/api/videos/{self.video['id']}/reading")
        self.assertEqual(status, 200)
        document = next(item for item in payload["documents"] if item["kind"] == "summary_full_zh")
        self.assertFalse(document["available"])
        self.assertTrue(document["format_error"])
        self.assertIn("summary_full_zh", payload["invalid_format_kinds"])

    def test_the_chinese_transcript_marks_a_cue_without_a_translation(self):
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 1000, "source_text": "original only", "translated_text": ""},
            {"start_ms": 1000, "end_ms": 2000, "source_text": "translated", "translated_text": "已翻譯"},
        ], owner=API_OWNER)
        status, payload = self.request("GET", f"/api/videos/{self.video['id']}/reading")
        self.assertEqual(status, 200)
        documents = {item["kind"]: item for item in payload["documents"]}
        chinese = documents["transcript_zh"]["body"]
        self.assertIn("（尚未翻譯）", chinese)
        self.assertNotIn("original only", chinese, "the source must never stand in for a missing Chinese line")
        self.assertIn("已翻譯", chinese)
        bilingual = documents["transcript_bilingual"]["body"]
        self.assertIn("original only", bilingual)
        self.assertIn("（尚未翻譯）", bilingual)
        self.assertIn("original only", documents["transcript_original"]["body"])

    def test_a_missing_video_has_no_status(self):
        self.assertIsNone(store.reading_status("0" * 36))


class BundleTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("課程影片", owner=API_OWNER)
        store.replace_segments(self.video["id"], SEGMENTS, owner=API_OWNER)
        store.save_reading_assets(
            self.video["id"], {
                "intro_zh": "簡介",
                "summary_full_zh": (
                    "## 核心結論\n\n完整總結\n\n"
                    "## 章節重點\n\n- 章節\n\n"
                    "## 關鍵引述\n\n- 引述\n\n"
                    "## 行動項目\n\n- 行動"
                ),
            }, owner=API_OWNER,
        )

    def archive_of(self, query=""):
        status, content_type, body = self.get_bytes(f"/api/videos/{self.video['id']}/bundle{query}")
        self.assertEqual(status, 200)
        self.assertIn("application/zip", content_type)
        return zipfile.ZipFile(io.BytesIO(body))

    def names(self, query=""):
        with self.archive_of(query) as archive:
            return archive.namelist()

    def test_the_combined_bundle_has_captions_and_text(self):
        names = self.names()
        self.assertIn("captions/transcript-original.vtt", names)
        self.assertIn("captions/transcript-zh.vtt", names)
        self.assertIn("captions/transcript-bilingual.vtt", names)
        self.assertIn("captions/transcript.srt", names)
        self.assertIn("captions/transcript.ass", names)
        self.assertIn("captions/transcript.json", names)
        self.assertIn("reading/intro_zh.txt", names)
        self.assertIn("reading/summary_full_zh.md", names)
        self.assertIn("reading/README.txt", names)

    def test_the_captions_bundle_leaves_the_text_out(self):
        names = self.names("?kind=captions")
        self.assertIn("captions/transcript.ass", names)
        self.assertNotIn("reading/intro_zh.txt", names)
        self.assertNotIn("reading/README.txt", names)

    def test_the_text_bundle_leaves_the_captions_out(self):
        names = self.names("?kind=text")
        self.assertIn("reading/intro_zh.txt", names)
        self.assertNotIn("captions/transcript.json", names)

    def test_the_readme_names_the_revision_and_stale_products(self):
        store.update_subtitles(self.video["id"], [{"type": "delete", "id": 1}], owner=API_OWNER)
        with self.archive_of("?kind=text") as archive:
            readme = archive.read("reading/README.txt").decode("utf-8")
            names = archive.namelist()
        self.assertIn("字幕修訂：r2", readme)
        self.assertIn("intro_zh", readme)
        self.assertIn("reading/README.txt", names)

    def test_an_unknown_kind_is_rejected(self):
        status, payload = self.request("GET", f"/api/videos/{self.video['id']}/bundle?kind=video")
        self.assertEqual(status, 400)
        self.assertIn("all、text 或 captions", payload["error"])

    def test_a_foreign_video_bundle_is_not_found(self):
        other = store.create_video("別人的", owner="bob@example.com")
        status, _ = self.request("GET", f"/api/videos/{other['id']}/bundle")
        self.assertEqual(status, 404)

    def test_active_layout_is_shared_by_bundle_caption_formats(self):
        layout = layout_segment(store.list_segments(self.video["id"], owner=API_OWNER)[0], {"max_width": 120})
        saved = store.apply_subtitle_layout(
            self.video["id"], layout, owner=API_OWNER,
            base_subtitle_revision=store.subtitle_revision(self.video["id"], owner=API_OWNER),
        )
        with self.archive_of("?layout=active&kind=captions") as archive:
            srt = archive.read("captions/transcript.srt").decode("utf-8")
            vtt = archive.read("captions/transcript-bilingual.vtt").decode("utf-8")
            ass = archive.read("captions/transcript.ass").decode("utf-8")
        self.assertIn("line 0\n第 0 行", srt)
        self.assertIn("line 0\n第 0 行", vtt)
        self.assertIn(r"line 0\N第 0 行", ass)

    def test_active_layout_without_a_saved_layout_is_byte_for_byte_legacy(self):
        for fmt in ("srt", "vtt", "ass"):
            legacy_status, legacy_type, legacy = self.get_bytes(
                f"/api/videos/{self.video['id']}/captions?format={fmt}",
            )
            selected_status, selected_type, selected = self.get_bytes(
                f"/api/videos/{self.video['id']}/captions?format={fmt}&layout=active",
            )
            self.assertEqual((legacy_status, legacy_type), (200, selected_type))
            self.assertEqual(selected_status, 200)
            self.assertEqual(selected, legacy, fmt)

    def test_invalid_and_stale_layout_selectors_are_rejected(self):
        status, payload = self.request(
            "GET", f"/api/videos/{self.video['id']}/captions?layout=preview",
        )
        self.assertEqual(status, 400)
        self.assertIn("active", payload["error"])
        layout = layout_segment(store.list_segments(self.video["id"], owner=API_OWNER)[0], {"max_width": 120})
        store.apply_subtitle_layout(
            self.video["id"], layout, owner=API_OWNER,
            base_subtitle_revision=store.subtitle_revision(self.video["id"], owner=API_OWNER),
        )
        store.update_segment(
            self.video["id"], store.list_segments(self.video["id"], owner=API_OWNER)[0]["id"],
            {"source_text": "changed"}, owner=API_OWNER,
        )
        status, payload = self.request(
            "GET", f"/api/videos/{self.video['id']}/captions?layout=active",
        )
        self.assertEqual(status, 409)
        self.assertIn("過期", payload["error"])
