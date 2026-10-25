import unittest

from vidora import segmentation, store, subtitles

from .helpers import ApiTestCase, StoreTestCase

OWNER = "alice@example.com"
API_OWNER = "local"


class SegmentationTests(unittest.TestCase):
    def test_sentences_become_short_bilingual_cues(self):
        cue = {
            "id": 7, "ordinal": 0, "start_ms": 1000, "end_ms": 17000,
            "source_text": "Hello there. How are you? I am fine. This is a test. Another sentence here.",
            "translated_text": "你好。你好嗎？我很好。這是一個測試。這裡還有一句。",
        }
        pieces = segmentation.split_cue(cue)
        self.assertEqual([piece["source_text"] for piece in pieces], [
            "Hello there.", "How are you?", "I am fine.", "This is a test.", "Another sentence here.",
        ])
        self.assertEqual([piece["translated_text"] for piece in pieces], [
            "你好。", "你好嗎？", "我很好。", "這是一個測試。", "這裡還有一句。",
        ])
        self.assertEqual(pieces[0]["id"], 7, "the first cue keeps its id")
        self.assertEqual([piece["id"] for piece in pieces[1:]], [None] * 4)

    def test_short_cues_are_left_alone(self):
        cue = {
            "id": 3, "ordinal": 5, "start_ms": 0, "end_ms": 1000,
            "source_text": "Hi.", "translated_text": "嗨。",
        }
        self.assertEqual(segmentation.split_cue(cue), [cue])

    def test_abbreviations_decimals_and_initials_do_not_create_false_sentences(self):
        cue = {
            "id": 1, "ordinal": 0, "start_ms": 0, "end_ms": 12000,
            "source_text": "Mr. Smith arrived at 3.14 p.m. He left later. The end follows now.",
            "translated_text": "",
        }
        pieces = segmentation.split_cue(cue)
        self.assertGreater(len(pieces), 1)
        self.assertNotIn("Mr.", [piece["source_text"] for piece in pieces])
        self.assertNotIn("3.14 p.m.", [piece["source_text"] for piece in pieces])
        self.assertEqual(" ".join(piece["source_text"] for piece in pieces), cue["source_text"])

    def test_text_without_punctuation_is_wrapped_by_display_width(self):
        cue = {
            "id": 1, "ordinal": 0, "start_ms": 0, "end_ms": 10000,
            "source_text": "這是一段沒有標點符號的長中文字幕需要自動切成適合閱讀的短句讓觀眾可以快速理解內容",
            "translated_text": "",
        }
        pieces = segmentation.split_cue(cue, max_width=40)
        self.assertGreater(len(pieces), 1)
        for piece in pieces:
            self.assertLessEqual(segmentation.display_width(piece["source_text"]), 40)
        self.assertEqual("".join(piece["source_text"] for piece in pieces), cue["source_text"])

    def test_piece_times_are_monotonic_and_cover_the_original_cue(self):
        cue = {
            "id": 1, "ordinal": 0, "start_ms": 1200, "end_ms": 9000,
            "source_text": "First sentence. Second sentence. Third sentence.",
            "translated_text": "第一句。第二句。第三句。",
        }
        pieces = segmentation.split_cue(cue)
        self.assertEqual(pieces[0]["start_ms"], 1200)
        self.assertEqual(pieces[-1]["end_ms"], 9000)
        for left, right in zip(pieces, pieces[1:]):
            self.assertEqual(left["end_ms"], right["start_ms"])
        self.assertTrue(all(piece["end_ms"] > piece["start_ms"] for piece in pieces))

    def test_word_timings_decide_the_cue_boundary(self):
        cue = {
            "id": 1, "ordinal": 0, "start_ms": 0, "end_ms": 6000,
            "source_text": "First sentence. Second sentence.",
            "translated_text": "第一句。第二句。",
            "word_timings": [
                {"text": "First", "start_ms": 0, "end_ms": 400},
                {"text": "sentence.", "start_ms": 400, "end_ms": 900},
                {"text": "Second", "start_ms": 3000, "end_ms": 3400},
                {"text": "sentence.", "start_ms": 3400, "end_ms": 3900},
            ],
        }
        pieces = segmentation.split_cue(cue)
        self.assertEqual(pieces[0]["end_ms"], 3000)
        self.assertEqual(pieces[1]["start_ms"], 3000)
        self.assertEqual([word["text"] for word in pieces[0]["word_timings"]], ["First", "sentence."])
        self.assertEqual([word["text"] for word in pieces[1]["word_timings"]], ["Second", "sentence."])

    def test_split_segments_renumbers_after_each_piece(self):
        segments = [
            {"id": 1, "ordinal": 0, "start_ms": 0, "end_ms": 5000,
             "source_text": "One. Two.", "translated_text": "一。二。"},
            {"id": 2, "ordinal": 1, "start_ms": 6000, "end_ms": 7000,
             "source_text": "Short.", "translated_text": "短。"},
        ]
        result = segmentation.split_segments(segments)
        self.assertEqual([cue["ordinal"] for cue in result], list(range(len(result))))
        self.assertEqual([cue["id"] for cue in result], [1, None, 2])


class SplitLongOperationTests(unittest.TestCase):
    def setUp(self):
        self.segments = [{
            "id": 1, "ordinal": 0, "start_ms": 0, "end_ms": 6000,
            "source_text": "First sentence. Second sentence.",
            "translated_text": "第一句。第二句。", "word_timings": [],
        }]

    def test_split_long_reports_one_change(self):
        updated, changes = subtitles.apply_operations(self.segments, [{"type": "split_long"}])
        self.assertEqual(len(updated), 2)
        self.assertEqual(updated[0]["id"], 1)
        self.assertIsNone(updated[1]["id"])
        self.assertEqual(changes, [{
            "type": "split_long", "cues": 1, "pieces": 1, "before": 1, "after": 2,
        }])
        self.assertEqual(subtitles.summarise(changes), "切成短句：1 段→2 段")

    def test_already_short_cues_change_nothing(self):
        short = [{
            "id": 1, "ordinal": 0, "start_ms": 0, "end_ms": 900,
            "source_text": "Hi.", "translated_text": "嗨。",
        }]
        unchanged, no_changes = subtitles.apply_operations(short, [{"type": "split_long"}])
        self.assertEqual(unchanged, short)
        self.assertEqual(no_changes, [])

    def test_invalid_limits_are_rejected(self):
        for operation in ({"type": "split_long", "max_seconds": 0},
                          {"type": "split_long", "max_seconds": 31},
                          {"type": "split_long", "max_width": 19},
                          {"type": "split_long", "max_width": 201}):
            with self.assertRaises(subtitles.SubtitleOperationError):
                subtitles.apply_operations(self.segments, [operation])


class SplitLongStoreTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=OWNER)
        store.replace_segments(self.video["id"], [{
            "start_ms": 0, "end_ms": 6000,
            "source_text": "First sentence. Second sentence.",
            "translated_text": "第一句。第二句。",
        }], owner=OWNER)

    def test_splitting_persists_new_ids_translations_and_word_timings(self):
        result = store.update_subtitles(
            self.video["id"], [{"type": "split_long"}], owner=OWNER,
        )
        self.assertEqual(result["revision"], 2)
        self.assertFalse(result["conflict"])
        segments = store.list_segments(self.video["id"], owner=OWNER)
        self.assertEqual([segment["source_text"] for segment in segments],
                         ["First sentence.", "Second sentence."])
        self.assertEqual([segment["translated_text"] for segment in segments],
                         ["第一句。", "第二句。"])
        ids = [segment["id"] for segment in segments]
        self.assertEqual(len(set(ids)), 2)
        self.assertGreater(ids[1], ids[0], "pieces without an id receive new increasing ids")
        self.assertEqual(
            [segment["word_timings"] for segment in segments],
            [[], []],
        )
        cues = store.list_translation_cues(self.video["id"], owner=OWNER)
        self.assertEqual([cue["text"] for cue in cues], ["第一句。", "第二句。"])
        self.assertEqual(cues[0]["source_segment_ids"], [ids[0]])
        self.assertEqual(cues[1]["source_segment_ids"], [ids[1]])

    def test_splitting_keeps_the_previous_revision(self):
        store.update_subtitles(self.video["id"], [{"type": "split_long"}], owner=OWNER)
        versions = store.list_transcript_versions(self.video["id"], owner=OWNER)
        self.assertEqual(len(versions), 1)
        self.assertEqual(versions[0]["reason"], "manual_batch")
        kept = store.get_transcript_version(self.video["id"], versions[0]["id"], owner=OWNER)
        self.assertEqual([segment["source_text"] for segment in kept["segments"]],
                         ["First sentence. Second sentence."])

    def test_split_persists_word_timings_and_uses_them_for_boundaries(self):
        video = store.create_video("逐詞影片", owner=OWNER)
        store.replace_segments(video["id"], [{
            "start_ms": 0, "end_ms": 6000,
            "source_text": "First sentence. Second sentence.",
            "translated_text": "第一句。第二句。",
            "word_timings": [
                {"text": "First", "start_ms": 0, "end_ms": 400},
                {"text": "sentence.", "start_ms": 400, "end_ms": 900},
                {"text": "Second", "start_ms": 3000, "end_ms": 3400},
                {"text": "sentence.", "start_ms": 3400, "end_ms": 3900},
            ],
        }], owner=OWNER)
        store.update_subtitles(video["id"], [{"type": "split_long"}], owner=OWNER)
        segments = store.list_segments(video["id"], owner=OWNER)
        self.assertEqual([segment["end_ms"] for segment in segments], [3000, 6000])
        self.assertEqual([[word["text"] for word in segment["word_timings"]] for segment in segments],
                         [["First", "sentence."], ["Second", "sentence."]])

    def test_preview_does_not_write_new_cues(self):
        result = store.update_subtitles(
            self.video["id"], [{"type": "split_long"}], owner=OWNER, preview=True,
        )
        self.assertEqual(len(result["segments"]), 2)
        self.assertEqual(store.subtitle_revision(self.video["id"], owner=OWNER), 1)
        self.assertEqual(len(store.list_segments(self.video["id"], owner=OWNER)), 1)

    def test_splitting_keeps_translations_that_only_live_in_translation_cues(self):
        video = store.create_video("匯入影片", owner=OWNER)
        store.replace_segments(video["id"], [{
            "id": "source-a", "start_ms": 0, "end_ms": 6000,
            "source_text": "First sentence. Second sentence.",
            "translated_text": "",
        }], owner=OWNER, translation_cues=[{
            "start_ms": 0, "end_ms": 6000, "text": "第一句。第二句。",
            "source_segment_ids": ["source-a"],
        }])
        result = store.update_subtitles(video["id"], [{"type": "split_long"}], owner=OWNER)
        self.assertEqual([segment["source_text"] for segment in result["segments"]],
                         ["First sentence.", "Second sentence."])
        self.assertEqual([segment["translated_text"] for segment in result["segments"]],
                         ["第一句。", "第二句。"])
        self.assertEqual([cue["text"] for cue in store.list_translation_cues(video["id"], owner=OWNER)],
                         ["第一句。", "第二句。"])


class TranscriptImportSplitTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=API_OWNER)

    def test_imported_long_cues_are_split_before_saving(self):
        status, payload = self.request(
            "POST", f"/api/videos/{self.video['id']}/transcript",
            {"text": "1\n00:00:00,000 --> 00:00:07,000\nFirst sentence. Second sentence.\n"},
        )
        self.assertEqual(status, 200, payload)
        self.assertEqual([segment["source_text"] for segment in payload["segments"]],
                         ["First sentence.", "Second sentence."])
        self.assertEqual([segment["ordinal"] for segment in payload["segments"]], [0, 1])

    def test_imported_translation_mappings_are_not_broken_by_auto_split(self):
        status, payload = self.request(
            "POST", f"/api/videos/{self.video['id']}/transcript",
            {
                "segments": [{
                    "id": "a", "start_ms": 0, "end_ms": 5000,
                    "source_text": "First sentence. Second sentence.",
                    "translated_text": "",
                }],
                "translation_cues": [{
                    "start_ms": 0, "end_ms": 5000, "text": "第一句。第二句。",
                    "source_segment_ids": ["a"],
                }],
            },
        )
        self.assertEqual(status, 200, payload)
        self.assertEqual(len(payload["segments"]), 1,
                         "callers that supply translation mappings keep their cue ids")
        self.assertEqual(payload["translation_cues"][0]["source_segment_ids"],
                         [payload["segments"][0]["id"]])
