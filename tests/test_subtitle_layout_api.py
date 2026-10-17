import unittest

from vidora import server, store

from .helpers import ApiTestCase


OWNER = server.LOCAL_OWNER


class SubtitleLayoutApiTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("字幕排版測試", owner=OWNER)
        store.replace_segments(
            self.video["id"],
            [
                {
                    "start_ms": 0,
                    "end_ms": 3000,
                    "source_text": "這是很長的原文字幕，應該依照語意換行。",
                    "translated_text": "This is a long subtitle that should wrap by phrase.",
                },
                {
                    "start_ms": 3000,
                    "end_ms": 6000,
                    "source_text": "第二個字幕片段",
                    "translated_text": "Second cue",
                },
            ],
            owner=OWNER,
        )
        self.video_id = self.video["id"]
        self.path = f"/api/videos/{self.video_id}/subtitle-layouts"

    def test_preview_is_read_only_and_uses_live_cue_content(self):
        revision = store.subtitle_revision(self.video_id, owner=OWNER)
        status, current = self.request("GET", self.path)
        self.assertEqual(status, 200, current)
        self.assertEqual(current["current_revision"], revision)
        self.assertEqual(current["layouts"], [])

        status, payload = self.request(
            "POST", self.path + "/preview", {
                "segments": [{
                    "id": store.list_segments(self.video_id, owner=OWNER)[0]["id"],
                    "source_text": "偽造文字不應被保存",
                    "start_ms": 999,
                }],
                "policy": {"max_width": 120, "max_lines": 2},
                "manual_breaks": [3],
                "base_subtitle_revision": revision,
            },
        )
        self.assertEqual(status, 200, payload)
        self.assertTrue(payload["content_preserved"])
        self.assertEqual(payload["base_subtitle_revision"], revision)
        self.assertEqual(len(payload["layouts"]), 1)
        preview = payload["layouts"][0]
        self.assertEqual(preview["source_text"], "這是很長的原文字幕，應該依照語意換行。")
        self.assertEqual(preview["start_ms"], 0)
        self.assertEqual(preview["end_ms"], 3000)
        self.assertNotIn("偽造文字不應被保存", preview["source_text"])
        self.assertEqual(store.list_subtitle_layouts(self.video_id, owner=OWNER), [])
        self.assertEqual(store.subtitle_revision(self.video_id, owner=OWNER), revision)

    def test_scalar_language_mode_only_layouts_selected_language(self):
        revision = store.subtitle_revision(self.video_id, owner=OWNER)
        status, payload = self.request(
            "POST", self.path + "/preview", {
                "language_mode": "original",
                "base_subtitle_revision": revision,
            },
        )
        self.assertEqual(status, 200, payload)
        self.assertEqual(payload["language_mode"], "original")
        self.assertTrue(payload["layouts"][0]["source_lines"])
        self.assertEqual(payload["layouts"][0]["translated_lines"], [])

        status, payload = self.request(
            "POST", self.path + "/preview", {
                "language_mode": "translated",
                "base_subtitle_revision": revision,
            },
        )
        self.assertEqual(status, 200, payload)
        self.assertEqual(payload["language_mode"], "translated")
        self.assertEqual(payload["layouts"][0]["source_lines"], [])
        self.assertTrue(payload["layouts"][0]["translated_lines"])

    def test_apply_list_active_and_restore_preserve_subtitles(self):
        segments_before = store.list_segments(self.video_id, owner=OWNER)
        revision = store.subtitle_revision(self.video_id, owner=OWNER)
        status, preview = self.request(
            "POST", self.path + "/preview", {
                "policy": {"max_width": 140},
                "base_subtitle_revision": revision,
            },
        )
        self.assertEqual(status, 200, preview)

        status, applied = self.request(
            "POST", self.path + "/apply", {
                "layout": preview,
                "base_subtitle_revision": revision,
                "content_hash": preview["content_hash"],
            },
        )
        self.assertEqual(status, 200, applied)
        self.assertTrue(applied["applied"])
        saved = applied["layout"]
        self.assertTrue(saved["active"])
        self.assertEqual(saved["base_subtitle_revision"], revision)
        self.assertEqual(len(saved["layouts"]), 2)

        status, listing = self.request("GET", self.path)
        self.assertEqual(status, 200, listing)
        self.assertEqual(len(listing["layouts"]), 1)
        self.assertEqual(listing["active"]["id"], saved["id"])
        status, active = self.request("GET", self.path + "/active")
        self.assertEqual(status, 200, active)
        self.assertEqual(active["active"]["id"], saved["id"])

        # A second layout creates a history row, then restore creates a new
        # row while leaving subtitle rows and subtitle revision untouched.
        status, second = self.request(
            "POST", self.path + "/apply", {
                "policy": {"max_width": 80},
                "base_subtitle_revision": revision,
                "content_hash": preview["content_hash"],
            },
        )
        self.assertEqual(status, 200, second)
        self.assertNotEqual(second["layout"]["id"], saved["id"])

        status, restored = self.request(
            "POST", self.path + "/restore", {
                "layout_id": saved["id"],
                "base_subtitle_revision": revision,
                "content_hash": preview["content_hash"],
            },
        )
        self.assertEqual(status, 200, restored)
        self.assertTrue(restored["restored"])
        self.assertEqual(restored["layout"]["restored_from"], saved["id"])
        self.assertEqual(store.list_segments(self.video_id, owner=OWNER), segments_before)
        self.assertEqual(store.subtitle_revision(self.video_id, owner=OWNER), revision)

    def test_stale_revision_and_hash_return_409_without_layout_writes(self):
        revision = store.subtitle_revision(self.video_id, owner=OWNER)
        status, preview = self.request(
            "POST", self.path + "/preview", {
                "base_subtitle_revision": revision,
            },
        )
        self.assertEqual(status, 200, preview)
        store.update_segment(
            self.video_id,
            store.list_segments(self.video_id, owner=OWNER)[0]["id"],
            {"source_text": "字幕已經被其他分頁修改"},
            owner=OWNER,
        )
        before = len(store.list_subtitle_layouts(self.video_id, owner=OWNER))

        status, conflict = self.request(
            "POST", self.path + "/apply", {
                "layout": preview,
                "base_subtitle_revision": revision,
                "content_hash": preview["content_hash"],
            },
        )
        self.assertEqual(status, 409, conflict)
        self.assertTrue(conflict["conflict"])
        self.assertIn(conflict["reason"], {"subtitle_revision", "content_hash"})
        self.assertEqual(len(store.list_subtitle_layouts(self.video_id, owner=OWNER)), before)

        current_revision = store.subtitle_revision(self.video_id, owner=OWNER)
        status, conflict = self.request(
            "POST", self.path + "/apply", {
                "policy": {"max_width": 100},
                "base_subtitle_revision": current_revision,
                "content_hash": "0" * 64,
            },
        )
        self.assertEqual(status, 409, conflict)
        self.assertEqual(conflict["reason"], "content_hash")
        self.assertEqual(len(store.list_subtitle_layouts(self.video_id, owner=OWNER)), before)

    def test_foreign_owner_cannot_read_or_mutate_layouts(self):
        foreign = store.create_video("別人的影片", owner="other@example.com")
        store.replace_segments(
            foreign["id"],
            [{"start_ms": 0, "end_ms": 1000, "source_text": "foreign"}],
            owner="other@example.com",
        )
        foreign_path = f"/api/videos/{foreign['id']}/subtitle-layouts"
        self.assertEqual(self.request("GET", foreign_path)[0], 404)
        self.assertEqual(self.request("GET", foreign_path + "/active")[0], 404)
        self.assertEqual(self.request("POST", foreign_path + "/preview", {})[0], 404)
        self.assertEqual(self.request("POST", foreign_path + "/apply", {})[0], 404)
        self.assertEqual(self.request("POST", foreign_path + "/restore", {"layout_revision": 1})[0], 404)


if __name__ == "__main__":
    unittest.main()
