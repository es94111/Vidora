from unittest import mock

from vidora import server, store

from .helpers import StoreTestCase


OWNER = "local"
OTHER_OWNER = "other@example.com"


def source_rows(*texts):
    return [
        {"start_ms": index * 1000, "end_ms": index * 1000 + 900, "source_text": text}
        for index, text in enumerate(texts)
    ]


class TranslationPreviewStoreTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("候選翻譯測試", owner=OWNER)
        saved = store.replace_segments(self.video["id"], source_rows("First line.", "Second line."), owner=OWNER)
        store.update_translations(self.video["id"], [(saved[0]["id"], "目前第一句"), (saved[1]["id"], "目前第二句")], owner=OWNER)
        self.segments = store.list_segments(self.video["id"], owner=OWNER)

    def save_preview(self):
        updates = [(item["id"], f"候選 {index}") for index, item in enumerate(self.segments)]
        cues = [{
            "text": text, "start_ms": item["start_ms"], "end_ms": item["end_ms"],
            "source_segment_ids": [item["id"]], "source_word_ranges": [],
        } for (segment_id, text), item in zip(updates, self.segments)]
        return store.save_translation_preview(
            self.video["id"], updates, cues, owner=OWNER,
            base_revision=store.subtitle_revision(self.video["id"], owner=OWNER),
            source_digest=server._segments_digest(self.segments),
        )

    def test_saving_a_candidate_does_not_change_live_subtitles(self):
        preview = self.save_preview()
        self.assertIsNotNone(preview)
        self.assertFalse(preview["stale"])
        self.assertEqual(preview["items"][0]["current_text"], "目前第一句")
        self.assertEqual(preview["items"][0]["candidate_text"], "候選 0")
        self.assertEqual(
            [item["translated_text"] for item in store.list_segments(self.video["id"], owner=OWNER)],
            ["目前第一句", "目前第二句"],
        )

    def test_candidates_are_owner_scoped_and_expire(self):
        preview = self.save_preview()
        self.assertIsNone(store.get_translation_preview(self.video["id"], preview["id"], owner=OTHER_OWNER))
        with store.connect() as db:
            db.execute("UPDATE translation_previews SET expires_at = '2000-01-01T00:00:00+00:00' WHERE id = ?", (preview["id"],))
        self.assertIsNone(store.get_translation_preview(self.video["id"], preview["id"], owner=OWNER))

    def test_changed_subtitles_mark_candidate_stale_and_block_apply(self):
        preview = self.save_preview()
        store.update_segment(self.video["id"], self.segments[0]["id"], {"source_text": "Edited source."}, owner=OWNER)
        loaded = store.get_translation_preview(self.video["id"], preview["id"], owner=OWNER)
        self.assertTrue(loaded["stale"])
        with self.assertRaisesRegex(ValueError, "修訂已變更"):
            store.update_translations(
                self.video["id"], [(item["id"], item["candidate_text"]) for item in loaded["items"]],
                owner=OWNER, expected_revision=loaded["base_revision"],
            )
        self.assertEqual(store.list_segments(self.video["id"], owner=OWNER)[0]["translated_text"], "")

    def test_candidate_apply_archives_current_translation(self):
        preview = self.save_preview()
        loaded = store.get_translation_preview(self.video["id"], preview["id"], owner=OWNER)
        saved = store.update_translations(
            self.video["id"], [(item["id"], item["candidate_text"]) for item in loaded["items"]],
            owner=OWNER,
            expected_sources={item["id"]: item["source_text"] for item in loaded["items"]},
            translation_cues=loaded["translation_cues"],
            expected_revision=loaded["base_revision"],
        )
        self.assertEqual([item["translated_text"] for item in saved], ["候選 0", "候選 1"])
        versions = store.list_transcript_versions(self.video["id"], owner=OWNER)
        self.assertEqual([item["reason"] for item in versions], ["retranslate"])
        archived = store.get_transcript_version(self.video["id"], versions[0]["id"], owner=OWNER)
        self.assertEqual([item["translated_text"] for item in archived["segments"]], ["目前第一句", "目前第二句"])


class TranslationPreviewJobTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("候選翻譯工作測試", owner=OWNER)
        self.segments = store.replace_segments(
            self.video["id"], source_rows("First line.", "Second line."), owner=OWNER,
        )

    def context(self):
        class Context:
            job = {"owner": OWNER}
            video_id = self.video["id"]
            glossary = []
            checkpoint = {}

            def __init__(self):
                self.reports = []
                self.saved = {}

            def check(self):
                return None

            def report(self, *values):
                self.reports.append(values)

            def save_checkpoint(self, **values):
                self.saved.update(values)
                self.checkpoint.update(values)

        return Context()

    def translation_results(self, batch, *args):
        return [{
            "id": item["id"], "text": f"候選 {item['source_text']}", "cues": [{
                "text": f"候選 {item['source_text']}", "start_ms": item["start_ms"],
                "end_ms": item["end_ms"], "source_segment_ids": [item["id"]],
                "source_word_ranges": [],
            }],
        } for item in batch]

    def test_job_generates_preview_without_mutating_subtitles(self):
        context = self.context()
        with mock.patch.object(server.ai, "has_api_key", return_value=True), \
             mock.patch.object(server.ai, "translate_cue_batch", side_effect=self.translation_results):
            server._job_step_translate_preview(context)
        self.assertTrue(context.saved["translation_preview_id"])
        preview = store.get_translation_preview(self.video["id"], context.saved["translation_preview_id"], owner=OWNER)
        self.assertEqual(len(preview["items"]), 2)
        self.assertEqual([item["translated_text"] for item in store.list_segments(self.video["id"], owner=OWNER)], ["", ""])

    def test_job_discards_result_if_subtitles_change_while_generating(self):
        context = self.context()

        def edit_during_generation(batch, *args):
            result = self.translation_results(batch)
            store.update_segment(self.video["id"], self.segments[0]["id"], {"source_text": "Edited source."}, owner=OWNER)
            return result

        with mock.patch.object(server.ai, "has_api_key", return_value=True), \
             mock.patch.object(server.ai, "translate_cue_batch", side_effect=edit_during_generation):
            with self.assertRaisesRegex(ValueError, "字幕已在翻譯期間變更"):
                server._job_step_translate_preview(context)
        self.assertEqual(context.saved, {})
        self.assertEqual(store.list_segments(self.video["id"], owner=OWNER)[0]["source_text"], "Edited source.")
