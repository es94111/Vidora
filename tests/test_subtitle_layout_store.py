import unittest

from vidora import store
from vidora.subtitle_layout import LayoutPolicy, layout_segment

from .helpers import StoreTestCase


OWNER = "alice@example.com"
OTHER_OWNER = "bob@example.com"


class SubtitleLayoutStoreTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=OWNER)
        store.replace_segments(
            self.video["id"],
            [{
                "start_ms": 0,
                "end_ms": 2500,
                "source_text": "自然語言處理很重要",
                "translated_text": "Natural language processing matters",
            }],
            owner=OWNER,
        )
        self.video_id = self.video["id"]
        self.revision = store.subtitle_revision(self.video_id, owner=OWNER)
        self.layout_policy = LayoutPolicy(max_width=120)
        self.layout = layout_segment(
            store.list_segments(self.video_id, owner=OWNER)[0],
            self.layout_policy,
        )

    def save(self, **kwargs):
        return store.apply_subtitle_layout(
            self.video_id,
            self.layout,
            owner=OWNER,
            base_subtitle_revision=self.revision,
            **kwargs,
        )

    def test_create_read_list_and_active_layout(self):
        saved = self.save(
            policy={"max_width": 120, "max_lines": 2},
            reasons=[{"break": 2, "reason": "phrase"}],
            layout_context={"language_mode": "bilingual", "width": 120},
        )
        self.assertTrue(saved["created"])
        self.assertEqual(saved["layout_revision"], 1)
        self.assertTrue(saved["active"])
        self.assertEqual(store.get_subtitle_layout(self.video_id, saved["id"], owner=OWNER)["manual_breaks"], [])
        self.assertEqual(len(store.list_subtitle_layouts(self.video_id, owner=OWNER)), 1)
        self.assertEqual(store.get_active_subtitle_layout(self.video_id, owner=OWNER)["id"], saved["id"])
        self.assertEqual(saved["layout_policy"], {"max_width": 120, "max_lines": 2})
        self.assertEqual(saved["layout_context"]["language_mode"], "bilingual")

    def test_owner_isolation(self):
        saved = self.save()
        self.assertIsNone(store.get_subtitle_layout(self.video_id, saved["id"], owner=OTHER_OWNER))
        self.assertEqual(store.list_subtitle_layouts(self.video_id, owner=OTHER_OWNER), [])
        self.assertIsNone(store.get_active_subtitle_layout(self.video_id, owner=OTHER_OWNER))
        self.assertIsNone(
            store.apply_subtitle_layout(
                self.video_id, layout_id=saved["id"], owner=OTHER_OWNER,
            )
        )

    def test_stale_revision_and_hash_are_conflicts_without_writes(self):
        first = self.save()
        store.update_segment(
            self.video_id,
            store.list_segments(self.video_id, owner=OWNER)[0]["id"],
            {"source_text": "文字已經變更"},
            owner=OWNER,
        )
        stale_revision = store.apply_subtitle_layout(
            self.video_id,
            first["id"],
            owner=OWNER,
            base_subtitle_revision=self.revision,
        )
        self.assertTrue(stale_revision["conflict"])
        self.assertEqual(stale_revision["reason"], "subtitle_revision")
        self.assertEqual(len(store.list_subtitle_layouts(self.video_id, owner=OWNER)), 1)

        current_revision = store.subtitle_revision(self.video_id, owner=OWNER)
        stale_hash = store.apply_subtitle_layout(
            self.video_id,
            self.layout,
            owner=OWNER,
            base_subtitle_revision=current_revision,
            content_hash="0" * 64,
        )
        self.assertTrue(stale_hash["conflict"])
        self.assertEqual(stale_hash["reason"], "content_hash")
        self.assertEqual(len(store.list_subtitle_layouts(self.video_id, owner=OWNER)), 1)

    def test_repeated_identical_apply_is_deduplicated(self):
        first = self.save()
        second = self.save()
        self.assertEqual(first["id"], second["id"])
        self.assertEqual(first["layout_revision"], second["layout_revision"])
        self.assertTrue(second["deduplicated"])
        self.assertEqual(len(store.list_subtitle_layouts(self.video_id, owner=OWNER)), 1)

    def test_apply_rejects_forged_display_lines_without_writes(self):
        first = self.save()
        before_segments = store.list_segments(self.video_id, owner=OWNER)
        before_revision = store.subtitle_revision(self.video_id, owner=OWNER)
        before_history = store.list_subtitle_layouts(self.video_id, owner=OWNER)
        before_active = store.get_active_subtitle_layout(self.video_id, owner=OWNER)
        changed = dict(self.layout.as_dict())
        changed["source_lines"] = ["different display line"]
        with self.assertRaises(ValueError):
            store.apply_subtitle_layout(
                self.video_id,
                changed,
                owner=OWNER,
                base_subtitle_revision=self.revision,
            )
        self.assertEqual(store.list_segments(self.video_id, owner=OWNER), before_segments)
        self.assertEqual(store.subtitle_revision(self.video_id, owner=OWNER), before_revision)
        self.assertEqual(store.list_subtitle_layouts(self.video_id, owner=OWNER), before_history)
        self.assertEqual(store.get_active_subtitle_layout(self.video_id, owner=OWNER), before_active)

    def test_restore_creates_layout_revision_without_changing_subtitles(self):
        first = self.save()
        alternate = layout_segment(
            store.list_segments(self.video_id, owner=OWNER)[0],
            LayoutPolicy(max_width=240),
        )
        second = store.apply_subtitle_layout(
            self.video_id,
            alternate,
            owner=OWNER,
            policy={"max_width": 240},
            base_subtitle_revision=self.revision,
        )
        before_segments = store.list_segments(self.video_id, owner=OWNER)
        before_revision = store.subtitle_revision(self.video_id, owner=OWNER)
        restored = store.restore_subtitle_layout(
            self.video_id, layout_id=first["id"], owner=OWNER,
        )
        after_segments = store.list_segments(self.video_id, owner=OWNER)
        self.assertEqual(restored["layout_revision"], 3)
        self.assertEqual(restored["restored_from"], first["id"])
        self.assertEqual(restored["source_lines"], first["source_lines"])
        self.assertEqual(store.get_active_subtitle_layout(self.video_id, owner=OWNER)["id"], restored["id"])
        self.assertEqual(before_revision, store.subtitle_revision(self.video_id, owner=OWNER))
        self.assertEqual(before_segments, after_segments)
        self.assertNotEqual(second["id"], restored["id"])

    def test_restore_rejects_stale_layout_after_subtitle_change(self):
        first = self.save()
        segment = store.list_segments(self.video_id, owner=OWNER)[0]
        store.update_segment(self.video_id, segment["id"], {"translated_text": "已改譯文"}, owner=OWNER)
        result = store.restore_subtitle_layout(self.video_id, layout_id=first["id"], owner=OWNER)
        self.assertTrue(result["conflict"])
        self.assertEqual(result["reason"], "layout_stale")


class SubtitleLayoutMigrationTests(StoreTestCase):
    def test_latest_schema_contains_layout_table_and_constraints(self):
        with store.connect() as db:
            self.assertGreaterEqual(db.execute("SELECT MAX(version) FROM schema_migrations").fetchone()[0], 12)
            columns = {
                row["name"]
                for row in db.execute("PRAGMA table_info(subtitle_layouts)").fetchall()
            }
            self.assertTrue({
                "layout_policy", "policy_version", "layout_revision", "base_subtitle_revision",
                "content_hash", "manual_breaks", "locked_ranges", "warnings", "reasons",
                "layout_context", "source_lines", "translated_lines", "source_breaks",
                "translated_breaks", "layout_json", "restored_from",
            } <= columns)
            indexes = {
                row["name"]
                for row in db.execute("PRAGMA index_list(subtitle_layouts)").fetchall()
            }
        self.assertIn("idx_subtitle_layouts_one_active", indexes)


if __name__ == "__main__":
    unittest.main()
