import unittest

from vidora import server, store

from .helpers import StoreTestCase


class _ReadingHandler:
    def _owner(self):
        return server.LOCAL_OWNER


class ReadingFormatCompatibilityTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.owner = server.LOCAL_OWNER
        self.video = store.create_video("閱讀格式", owner=self.owner)
        store.replace_segments(self.video["id"], [
            {"start_ms": 0, "end_ms": 1000, "source_text": "Source text", "translated_text": "來源文字"},
        ], owner=self.owner)

    def documents(self):
        video = store.get_video(self.video["id"], with_segments=True, owner=self.owner)
        return server.VidoraHandler._reading_documents(_ReadingHandler(), video)

    def test_legacy_structured_summary_is_readable_without_rewriting_storage(self):
        legacy = {
            "core_conclusion": "Evolution can improve a route.",
            "chapter_highlights": ["Choose better routes", "Mutate candidates"],
            "key_quotes": ["Nature can optimize."],
            "action_items": ["Run a simulation"],
        }
        stored = repr(legacy)
        store.save_reading_assets(
            self.video["id"], {"summary_full_original": stored},
            owner=self.owner, source_revision=1,
        )
        documents = {item["kind"]: item for item in self.documents()}
        summary = documents["summary_full_original"]
        self.assertTrue(summary["available"])
        self.assertTrue(summary["format_valid"])
        self.assertEqual(summary["format_version"], 1)
        self.assertIn("## Core conclusion", summary["body"])
        self.assertNotIn("core_conclusion", summary["body"])
        saved = store.get_reading_assets(self.video["id"], owner=self.owner)
        self.assertEqual(saved["summary_full_original"]["body"], stored)

    def test_unknown_summary_is_hidden_from_reading_and_ai_context(self):
        store.save_reading_assets(
            self.video["id"], {"summary_full_zh": "{malformed legacy data"},
            owner=self.owner, source_revision=1,
        )
        documents = {item["kind"]: item for item in self.documents()}
        summary = documents["summary_full_zh"]
        self.assertFalse(summary["available"])
        self.assertTrue(summary["format_error"])
        self.assertEqual(summary["body"], "")
        context = server._ask_summary(
            store.get_video(self.video["id"], with_segments=True, owner=self.owner), owner=self.owner,
        )
        self.assertEqual(context["body"], "")
        self.assertFalse(context["stale"])

    def test_legacy_summary_versions_are_normalized_for_comparison(self):
        old = repr({
            "core_conclusion": "A previous conclusion.",
            "chapter_highlights": ["A previous point."],
            "key_quotes": ["A previous quote."],
            "action_items": ["A previous action."],
        })
        current = (
            "## Core conclusion\n\nA current conclusion.\n\n"
            "## Chapter highlights\n\n- A current point.\n\n"
            "## Key quotes\n\n- A current quote.\n\n"
            "## Action items\n\n- A current action."
        )
        store.save_reading_assets(
            self.video["id"], {"summary_full_original": old},
            owner=self.owner, source_revision=1,
        )
        store.save_reading_assets(
            self.video["id"], {"summary_full_original": current},
            owner=self.owner, source_revision=1,
        )
        versions = server.VidoraHandler._reading_versions(
            _ReadingHandler(), self.video["id"], self.owner,
        )
        old_version = next(item for item in versions if item["body"].find("A previous conclusion.") >= 0)
        self.assertFalse(old_version.get("format_error"))
        self.assertIn("## Core conclusion", old_version["body"])


if __name__ == "__main__":
    unittest.main()
