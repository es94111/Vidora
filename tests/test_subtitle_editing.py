import json
import unittest

from vidora import server, store, subtitles

from .helpers import ApiTestCase, StoreTestCase

OWNER = "alice@example.com"
API_OWNER = server.LOCAL_OWNER


def cues(count=3):
    return [
        {"start_ms": index * 1000, "end_ms": index * 1000 + 900, "source_text": f"line {index}", "translated_text": f"第 {index} 行"}
        for index in range(count)
    ]


class OperationTests(unittest.TestCase):
    def setUp(self):
        self.segments = [
            {"id": 1, "ordinal": 0, "start_ms": 0, "end_ms": 900, "source_text": "Vidora rocks", "translated_text": "Vidora 很棒"},
            {"id": 2, "ordinal": 1, "start_ms": 1000, "end_ms": 1900, "source_text": "second VIDORA line", "translated_text": "第二行"},
            {"id": 3, "ordinal": 2, "start_ms": 2000, "end_ms": 2900, "source_text": "third", "translated_text": ""},
        ]

    def test_a_literal_replacement_is_case_insensitive_by_default(self):
        updated, changes = subtitles.apply_operations(self.segments, [
            {"type": "replace", "find": "vidora", "replace": "維多拉"},
        ])
        self.assertEqual(updated[0]["source_text"], "維多拉 rocks")
        self.assertEqual(updated[0]["translated_text"], "維多拉 很棒")
        self.assertEqual(updated[1]["source_text"], "second 維多拉 line")
        self.assertEqual(changes[0]["replacements"], 3)
        self.assertEqual(changes[0]["cues"], 2)

    def test_the_field_scope_can_be_limited(self):
        updated, _ = subtitles.apply_operations(self.segments, [
            {"type": "replace", "find": "vidora", "replace": "X", "field": "translated_text"},
        ])
        self.assertEqual(updated[0]["source_text"], "Vidora rocks")
        self.assertEqual(updated[0]["translated_text"], "X 很棒")

    def test_case_sensitive_search_is_opt_in(self):
        updated, changes = subtitles.apply_operations(self.segments, [
            {"type": "replace", "find": "VIDORA", "replace": "X", "case_sensitive": True},
        ])
        self.assertEqual(updated[0]["source_text"], "Vidora rocks")
        self.assertEqual(updated[1]["source_text"], "second X line")
        self.assertEqual(changes[0]["replacements"], 1)

    def test_a_regex_search_is_opt_in_and_keeps_group_references(self):
        pattern = r"line (\w+)"
        segments = [{"id": 1, "ordinal": 0, "start_ms": 0, "end_ms": 900,
                     "source_text": "line one and line two", "translated_text": ""}]
        updated, changes = subtitles.apply_operations(segments, [
            {"type": "replace", "find": pattern, "replace": r"[\1]", "regex": True},
        ])
        self.assertEqual(updated[0]["source_text"], "[one] and [two]")
        self.assertEqual(changes[0]["replacements"], 2)
        literal, literal_changes = subtitles.apply_operations(segments, [
            {"type": "replace", "find": pattern, "replace": "X"},
        ])
        self.assertEqual(literal[0]["source_text"], "line one and line two")
        self.assertEqual(literal_changes, [], "the same text stays literal unless regex is asked for")

    def test_an_invalid_regex_is_rejected(self):
        with self.assertRaises(subtitles.SubtitleOperationError) as caught:
            subtitles.apply_operations(self.segments, [{"type": "replace", "find": "(", "regex": True}])
        self.assertIn("正規表示式", str(caught.exception))

    def test_an_empty_search_is_refused_instead_of_matching_everything(self):
        with self.assertRaises(subtitles.SubtitleOperationError) as caught:
            subtitles.apply_operations(self.segments, [{"type": "replace", "find": "", "replace": "X"}])
        self.assertIn("要取代的文字", str(caught.exception))

    def test_special_literals_are_matched_as_text(self):
        segments = [{"id": 1, "ordinal": 0, "start_ms": 0, "end_ms": 1, "source_text": "a\\Nb (x) [y] *z*", "translated_text": ""}]
        updated, _ = subtitles.apply_operations(segments, [{"type": "replace", "find": "\\N", "replace": "/"}])
        self.assertEqual(updated[0]["source_text"], "a/b (x) [y] *z*")

    def test_a_replacement_limit_is_respected(self):
        updated, changes = subtitles.apply_operations(self.segments, [
            {"type": "replace", "find": "vidora", "replace": "X", "limit": 1},
        ])
        self.assertEqual(changes[0]["replacements"], 1)
        self.assertEqual(updated[1]["source_text"], "second VIDORA line")

    def test_cue_text_can_be_rewritten_by_id(self):
        updated, changes = subtitles.apply_operations(self.segments, [
            {"type": "set_text", "id": 2, "source_text": "  新的原文  ", "translated_text": "新的翻譯"},
        ])
        self.assertEqual(updated[1]["source_text"], "新的原文")
        self.assertEqual(updated[1]["translated_text"], "新的翻譯")
        self.assertEqual(changes[0]["fields"], ["source_text", "translated_text"])

    def test_a_source_rewrite_clears_the_outdated_translation(self):
        updated, changes = subtitles.apply_operations(self.segments, [
            {"type": "set_text", "id": 2, "source_text": "新的原文"},
        ])
        self.assertEqual(updated[1]["source_text"], "新的原文")
        self.assertEqual(updated[1]["translated_text"], "", "an old translation must not describe a new source")
        self.assertEqual(changes[0]["fields"], ["source_text", "translated_text"])
        self.assertEqual(updated[0]["translated_text"], "Vidora 很棒", "other cues stay untouched")

    def test_a_source_rewrite_with_a_new_translation_keeps_the_pair(self):
        updated, changes = subtitles.apply_operations(self.segments, [
            {"type": "set_text", "id": 2, "source_text": "新的原文", "translated_text": "新的翻譯"},
        ])
        self.assertEqual(updated[1]["translated_text"], "新的翻譯")
        self.assertEqual(changes[0]["fields"], ["source_text", "translated_text"])

    def test_a_source_only_replacement_clears_translations(self):
        updated, changes = subtitles.apply_operations(self.segments, [
            {"type": "replace", "find": "vidora", "replace": "維多拉", "field": "source_text"},
        ])
        self.assertEqual(updated[0]["source_text"], "維多拉 rocks")
        self.assertEqual(updated[0]["translated_text"], "")
        self.assertEqual(updated[1]["translated_text"], "")
        self.assertEqual(updated[2]["translated_text"], "", "a cue without a translation stays empty")
        self.assertEqual(changes[0]["translations_cleared"], 2)
        self.assertIn("translated_text", changes[0]["fields"])

    def test_a_both_field_replacement_keeps_the_matching_translation(self):
        updated, changes = subtitles.apply_operations(self.segments, [
            {"type": "replace", "find": "vidora", "replace": "維多拉"},
        ])
        self.assertEqual(updated[0]["translated_text"], "維多拉 很棒")
        self.assertEqual(updated[1]["translated_text"], "", "an unaffected translation is stale once its source changed")
        self.assertEqual(changes[0]["translations_cleared"], 1)

    def test_deleting_the_last_cue_keeps_the_ordinals_dense(self):
        updated, changes = subtitles.apply_operations(self.segments, [{"type": "delete", "id": 3}])
        self.assertEqual([cue["id"] for cue in updated], [1, 2])
        self.assertEqual([cue["ordinal"] for cue in updated], [0, 1])
        self.assertEqual(changes[0]["id"], 3)

    def test_a_literal_backslash_n_can_be_removed(self):
        """G04: the batch window offers "移除字面 \\N" as its own literal step."""
        segments = [
            {"id": 1, "ordinal": 0, "start_ms": 0, "end_ms": 900,
             "source_text": "first\\Nsecond", "translated_text": "第一\\N第二"},
            {"id": 2, "ordinal": 1, "start_ms": 1000, "end_ms": 1900,
             "source_text": "clean", "translated_text": ""},
        ]
        updated, changes = subtitles.apply_operations(segments, [
            {"type": "replace", "find": "\\N", "replace": "", "field": "both", "case_sensitive": True},
        ])
        self.assertEqual(updated[0]["source_text"], "firstsecond")
        self.assertEqual(updated[0]["translated_text"], "第一第二")
        self.assertEqual(updated[1]["source_text"], "clean")
        self.assertEqual(changes[0]["replacements"], 2)
        self.assertEqual(changes[0]["cues"], 1)

    def test_removing_the_line_break_never_touches_a_real_newline(self):
        segments = [
            {"id": 1, "ordinal": 0, "start_ms": 0, "end_ms": 900,
             "source_text": "first\nsecond", "translated_text": ""},
        ]
        updated, changes = subtitles.apply_operations(segments, [
            {"type": "replace", "find": "\\N", "replace": "", "case_sensitive": True},
        ])
        self.assertEqual(changes, [], "a real newline must not be reported as a change")
        self.assertEqual(updated[0]["source_text"], "first\nsecond")

    def test_neighbouring_cues_can_be_merged(self):
        updated, changes = subtitles.apply_operations(self.segments, [
            {"type": "merge", "ids": [1, 2]},
        ])
        self.assertEqual(len(updated), 2)
        self.assertEqual(updated[0]["source_text"], "Vidora rocks\nsecond VIDORA line")
        self.assertEqual((updated[0]["start_ms"], updated[0]["end_ms"]), (0, 1900))
        self.assertEqual(changes[0]["merged"], [1, 2])

    def test_merging_keeps_translations_only_when_all_are_complete(self):
        updated, _ = subtitles.apply_operations(self.segments, [{"type": "merge", "ids": [1, 2]}])
        self.assertEqual(updated[0]["translated_text"], "Vidora 很棒\n第二行")
        partial, _ = subtitles.apply_operations(self.segments, [{"type": "merge", "ids": [2, 3]}])
        self.assertEqual(partial[1]["translated_text"], "", "a partial translation cannot match the merged source")
        orphaned = [
            {"id": 1, "ordinal": 0, "start_ms": 0, "end_ms": 900, "source_text": "", "translated_text": "只有翻譯"},
            {"id": 2, "ordinal": 1, "start_ms": 1000, "end_ms": 1900, "source_text": "second", "translated_text": "第二"},
        ]
        orphan_merge, _ = subtitles.apply_operations(orphaned, [{"type": "merge", "ids": [1, 2]}])
        self.assertEqual(orphan_merge[0]["translated_text"], "",
                         "a translation cannot survive when part of the merged source is missing")

    def test_only_adjacent_or_distinct_cues_can_be_merged(self):
        with self.assertRaises(subtitles.SubtitleOperationError):
            subtitles.apply_operations(self.segments, [{"type": "merge", "ids": [1, 3]}])
        with self.assertRaises(subtitles.SubtitleOperationError):
            subtitles.apply_operations(self.segments, [{"type": "merge", "ids": [1, 1]}])
        with self.assertRaises(subtitles.SubtitleOperationError):
            subtitles.apply_operations(self.segments, [{"type": "merge", "ids": [1]}])

    def test_times_can_be_adjusted_and_must_stay_ordered(self):
        updated, _ = subtitles.apply_operations(self.segments, [
            {"type": "retime", "id": 1, "start_ms": 100, "end_ms": 800},
        ])
        self.assertEqual((updated[0]["start_ms"], updated[0]["end_ms"]), (100, 800))
        with self.assertRaises(subtitles.SubtitleOperationError):
            subtitles.apply_operations(self.segments, [{"type": "retime", "id": 1, "end_ms": 0}])

    def test_unknown_cues_operations_and_payloads_are_rejected(self):
        with self.assertRaises(subtitles.SubtitleOperationError):
            subtitles.apply_operations(self.segments, [{"type": "set_text", "id": 99, "source_text": "x"}])
        with self.assertRaises(subtitles.SubtitleOperationError):
            subtitles.apply_operations(self.segments, [{"type": "explode"}])
        with self.assertRaises(subtitles.SubtitleOperationError):
            subtitles.apply_operations(self.segments, "not-a-list")
        with self.assertRaises(subtitles.SubtitleOperationError):
            subtitles.apply_operations(self.segments, ["not-a-dict"])
        with self.assertRaises(subtitles.SubtitleOperationError):
            subtitles.apply_operations(self.segments, [{"type": "replace", "find": "a", "field": "wrong"}])
        with self.assertRaises(subtitles.SubtitleOperationError):
            subtitles.apply_operations(self.segments, [{"type": "replace", "find": "a"}] * 201)

    def test_a_summary_describes_the_work(self):
        _, changes = subtitles.apply_operations(self.segments, [
            {"type": "replace", "find": "vidora", "replace": "X"},
            {"type": "delete", "id": 3},
        ])
        summary = subtitles.summarise(changes)
        self.assertIn("取代文字 1 次", summary)
        self.assertIn("刪除片段 1 次", summary)
        self.assertIn("共取代 3 處", summary)


class SubtitleStoreTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=OWNER)
        store.replace_segments(self.video["id"], cues(), owner=OWNER)

    def test_a_batch_edit_saves_one_new_revision(self):
        result = store.update_subtitles(
            self.video["id"], [{"type": "replace", "find": "line", "replace": "台詞"}], owner=OWNER,
        )
        self.assertEqual(result["previous_revision"], 1)
        self.assertEqual(result["revision"], 2)
        self.assertFalse(result["conflict"])
        self.assertEqual(result["summary"], "取代文字 1 次、共取代 3 處")
        self.assertEqual(
            [segment["source_text"] for segment in store.list_segments(self.video["id"])],
            ["台詞 0", "台詞 1", "台詞 2"],
        )

    def test_editing_a_source_clears_its_translation(self):
        segment = store.list_segments(self.video["id"], owner=OWNER)[0]
        store.update_segment(self.video["id"], segment["id"], {"source_text": "new source"}, owner=OWNER)
        saved = store.list_segments(self.video["id"], owner=OWNER)[0]
        self.assertEqual(saved["source_text"], "new source")
        self.assertEqual(saved["translated_text"], "", "a stale translation must be cleared with its source")

    def test_the_echoed_translation_does_not_survive_a_source_edit(self):
        """The client sends both fields, so an unchanged translation means "not edited"."""
        segment = store.list_segments(self.video["id"], owner=OWNER)[0]
        store.update_segment(self.video["id"], segment["id"], {
            "source_text": "new source",
            "translated_text": segment["translated_text"],
        }, owner=OWNER)
        saved = store.list_segments(self.video["id"], owner=OWNER)[0]
        self.assertEqual(saved["translated_text"], "")

    def test_a_new_translation_saved_with_a_new_source_is_kept(self):
        segment = store.list_segments(self.video["id"], owner=OWNER)[0]
        store.update_segment(self.video["id"], segment["id"], {
            "source_text": "new source",
            "translated_text": "新的翻譯",
        }, owner=OWNER)
        saved = store.list_segments(self.video["id"], owner=OWNER)[0]
        self.assertEqual(saved["translated_text"], "新的翻譯")

    def test_translations_are_rejected_when_the_source_changed_meanwhile(self):
        segments = store.list_segments(self.video["id"], owner=OWNER)
        translations = [(segment["id"], f"翻譯 {index}") for index, segment in enumerate(segments)]
        expected = {segment["id"]: segment["source_text"] for segment in segments}
        expected[segments[1]["id"]] = "過期的原文"
        with self.assertRaises(ValueError):
            store.update_translations(self.video["id"], translations, owner=OWNER, expected_sources=expected)
        kept = store.list_segments(self.video["id"], owner=OWNER)
        self.assertEqual(
            [segment["translated_text"] for segment in kept],
            [segment["translated_text"] for segment in segments],
        )
        self.assertEqual(store.subtitle_revision(self.video["id"], owner=OWNER), 1)

    def test_translations_are_saved_when_the_sources_still_match(self):
        segments = store.list_segments(self.video["id"], owner=OWNER)
        translations = [(segment["id"], f"翻譯 {index}") for index, segment in enumerate(segments)]
        expected = {segment["id"]: segment["source_text"] for segment in segments}
        store.update_translations(self.video["id"], translations, owner=OWNER, expected_sources=expected)
        self.assertEqual(
            [segment["translated_text"] for segment in store.list_segments(self.video["id"], owner=OWNER)],
            ["翻譯 0", "翻譯 1", "翻譯 2"],
        )

    def test_the_previous_revision_is_kept_for_comparison(self):
        store.update_subtitles(self.video["id"], [{"type": "replace", "find": "line", "replace": "台詞"}], owner=OWNER)
        versions = store.list_transcript_versions(self.video["id"], owner=OWNER)
        self.assertEqual(len(versions), 1)
        self.assertEqual(versions[0]["reason"], "manual_batch")
        self.assertEqual(versions[0]["revision"], 1)
        self.assertEqual(versions[0]["segment_count"], 3)
        kept = store.get_transcript_version(self.video["id"], versions[0]["id"], owner=OWNER)
        self.assertIn("line 0", kept["segments"][0]["source_text"])

    def test_a_stale_revision_is_reported_and_writes_nothing(self):
        result = store.update_subtitles(
            self.video["id"], [{"type": "delete", "id": 1}], base_revision=0, owner=OWNER,
        )
        self.assertTrue(result["conflict"])
        self.assertEqual(result["revision"], 1)
        self.assertEqual(len(store.list_segments(self.video["id"])), 3)

    def test_preview_applies_nothing(self):
        result = store.update_subtitles(
            self.video["id"], [{"type": "replace", "find": "line", "replace": "台詞"}],
            owner=OWNER, preview=True,
        )
        self.assertTrue(result["segments"][0]["source_text"].startswith("台詞"))
        self.assertEqual(len(store.list_segments(self.video["id"])), 3)
        self.assertEqual(store.subtitle_revision(self.video["id"], owner=OWNER), 1)

    def test_reading_assets_are_kept_but_flagged_for_refresh(self):
        store.save_reading_assets(self.video["id"], {"intro_zh": "簡介"}, owner=OWNER)
        store.update_subtitles(self.video["id"], [{"type": "delete", "id": 1}], owner=OWNER)
        assets = store.get_reading_assets(self.video["id"], owner=OWNER)
        self.assertEqual(assets["intro_zh"]["body"], "簡介")
        self.assertTrue(assets["intro_zh"]["needs_update"])
        self.assertTrue(store.reading_status(self.video["id"])["needs_update"])

    def test_an_empty_change_list_does_not_create_a_revision(self):
        result = store.update_subtitles(
            self.video["id"], [{"type": "replace", "find": "nothing", "replace": "x"}], owner=OWNER,
        )
        self.assertEqual(result["changes"], [])
        self.assertEqual(result["revision"], 1)
        self.assertEqual(store.subtitle_revision(self.video["id"], owner=OWNER), 1)

    def test_another_owner_cannot_edit_the_subtitles(self):
        self.assertIsNone(store.update_subtitles(
            self.video["id"], [{"type": "delete", "id": 1}], owner="bob@example.com",
        ))
        self.assertEqual(store.subtitle_revision(self.video["id"], owner=OWNER), 1)

    def test_the_revision_helper_hides_foreign_videos(self):
        self.assertIsNone(store.subtitle_revision(self.video["id"], owner="bob@example.com"))
        self.assertEqual(store.subtitle_revision(self.video["id"]), 1)


class TranslationCueStoreTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=OWNER)
        self.segments = store.replace_segments(self.video["id"], [{
            "id": "source-a", "start_ms": 0, "end_ms": 4000,
            "source_text": "one two three four",
            "word_timings": [
                {"text": "one", "start_ms": 0, "end_ms": 800},
                {"text": "two", "start_ms": 1000, "end_ms": 1800},
                {"text": "three", "start_ms": 2200, "end_ms": 3000},
                {"text": "four", "start_ms": 3200, "end_ms": 4000},
            ],
        }], owner=OWNER, translation_cues=[{
            "start_ms": 0, "end_ms": 4000, "text": "第一句第二句",
            "source_segment_ids": ["source-a"],
            "source_word_ranges": [{
                "segment_id": "source-a", "word_start": 0, "word_end": 3,
            }],
        }])
        self.cue = store.list_translation_cues(self.video["id"], owner=OWNER)[0]

    def test_import_remaps_source_and_word_range_ids(self):
        self.assertEqual(self.cue["source_segment_ids"], [self.segments[0]["id"]])
        self.assertEqual(self.cue["source_word_ranges"], [{
            "segment_id": self.segments[0]["id"], "word_start": 0, "word_end": 3,
        }])

    def test_fractional_seconds_word_timings_are_preserved(self):
        segments = store.replace_segments(self.video["id"], [{
            "start_ms": 0, "end_ms": 1000, "source_text": "fractional",
            "word_timings": [{"text": "fractional", "start": 0.125, "end": 0.375}],
        }], owner=OWNER)

        self.assertEqual(segments[0]["word_timings"], [{
            "text": "fractional", "start_ms": 125, "end_ms": 375,
        }])

    def test_word_aligned_split_preserves_source_ranges_and_timing(self):
        split = store.split_translation_cue(self.video["id"], self.cue["id"], {
            "first_text": "第一句", "second_text": "第二句", "word_boundary": 2,
        }, owner=OWNER)
        self.assertEqual([(item["start_ms"], item["end_ms"]) for item in split], [(0, 1800), (2200, 4000)])
        self.assertEqual([item["text"] for item in split], ["第一句", "第二句"])
        self.assertEqual([item["source_word_ranges"] for item in split], [
            [{"segment_id": self.segments[0]["id"], "word_start": 0, "word_end": 1}],
            [{"segment_id": self.segments[0]["id"], "word_start": 2, "word_end": 3}],
        ])
        self.assertEqual(store.subtitle_revision(self.video["id"], owner=OWNER), 2)

    def test_translation_cues_reject_unmapped_sources_without_replacing_data(self):
        with self.assertRaisesRegex(ValueError, "來源無法對應"):
            store.replace_segments(self.video["id"], [{
                "id": "source-b", "start_ms": 0, "end_ms": 1000,
                "source_text": "replacement",
            }], owner=OWNER, translation_cues=[{
                "start_ms": 0, "end_ms": 1000, "text": "不應保存",
                "source_segment_ids": ["missing"],
            }])
        self.assertEqual(store.list_segments(self.video["id"], owner=OWNER)[0]["source_text"], "one two three four")
        self.assertEqual(store.list_translation_cues(self.video["id"], owner=OWNER)[0]["text"], "第一句第二句")
        self.assertEqual(store.subtitle_revision(self.video["id"], owner=OWNER), 1)

    def test_translation_cue_edits_validate_the_source_time_range(self):
        with self.assertRaisesRegex(ValueError, "位於來源字幕範圍"):
            store.update_translation_cue(self.video["id"], self.cue["id"], {
                "start_ms": 0, "end_ms": 4001,
            }, owner=OWNER)
        saved = store.update_translation_cue(self.video["id"], self.cue["id"], {
            "start_ms": 100, "end_ms": 3900, "text": "已校對",
        }, owner=OWNER)
        self.assertEqual((saved["start_ms"], saved["end_ms"], saved["text"]), (100, 3900, "已校對"))
        self.assertEqual(store.subtitle_revision(self.video["id"], owner=OWNER), 2)


class SubtitleRouteTests(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片", owner=API_OWNER)
        store.replace_segments(self.video["id"], cues(), owner=API_OWNER)

    def add_translation_cues(self):
        segments = store.list_segments(self.video["id"], owner=API_OWNER)
        store.replace_segments(self.video["id"], segments, owner=API_OWNER, translation_cues=[
            {"start_ms": 0, "end_ms": 400, "text": "甲", "source_segment_ids": [segments[0]["id"]]},
            {"start_ms": 401, "end_ms": 900, "text": "乙", "source_segment_ids": [segments[0]["id"]]},
        ])
        return store.list_translation_cues(self.video["id"], owner=API_OWNER)

    def test_translation_cue_edit_split_and_merge_routes_preserve_mappings(self):
        cue_a, cue_b = self.add_translation_cues()
        status, payload = self.request(
            "PUT", f"/api/videos/{self.video['id']}/translation-cues/{cue_a['id']}",
            {"start_ms": 0, "end_ms": 400, "text": "更新甲"},
        )
        self.assertEqual(status, 200, payload)
        self.assertEqual(payload["translation_cue"]["text"], "更新甲")
        self.assertEqual(payload["translation_cue"]["source_segment_ids"], cue_a["source_segment_ids"])
        self.assertEqual(payload["revision"], 3)

        status, payload = self.request(
            "POST", f"/api/videos/{self.video['id']}/translation-cues/{cue_a['id']}/split",
            {"split_at_ms": 200, "first_text": "甲一", "second_text": "甲二"},
        )
        self.assertEqual(status, 200, payload)
        self.assertEqual([cue["text"] for cue in payload["translation_cues"]], ["甲一", "甲二", "乙"])
        self.assertTrue(all(cue["source_segment_ids"] == cue_a["source_segment_ids"]
                            for cue in payload["translation_cues"][:2]))
        self.assertEqual(payload["revision"], 4)

        first, second = payload["translation_cues"][:2]
        status, payload = self.request(
            "POST", f"/api/videos/{self.video['id']}/translation-cues/merge",
            {"cue_ids": [first["id"], second["id"]]},
        )
        self.assertEqual(status, 200, payload)
        self.assertEqual(payload["translation_cue"]["text"], "甲一甲二")
        self.assertEqual(payload["translation_cue"]["source_segment_ids"], cue_a["source_segment_ids"])
        self.assertEqual(payload["translation_cues"][1]["id"], cue_b["id"])
        self.assertEqual(payload["revision"], 5)

    def test_translation_cue_json_export_and_import_round_trip(self):
        cues_before = self.add_translation_cues()
        status, _, exported = self.get_text(f"/api/videos/{self.video['id']}/captions?format=json")
        self.assertEqual(status, 200)
        payload = json.loads(exported)
        self.assertEqual(payload["schema_version"], 2)
        self.assertEqual([cue["text"] for cue in payload["translation_cues"]], ["甲", "乙"])

        status, imported = self.request(
            "POST", f"/api/videos/{self.video['id']}/transcript",
            {"text": exported, "format": "json"},
        )
        self.assertEqual(status, 200, imported)
        self.assertEqual([cue["text"] for cue in imported["translation_cues"]], ["甲", "乙"])
        self.assertEqual(
            [cue["source_segment_ids"] for cue in imported["translation_cues"]],
            [[segment["id"]] for segment in imported["segments"][:1]] * 2,
        )
        self.assertEqual(len(cues_before), len(imported["translation_cues"]))

    def test_a_preview_reports_the_changes_without_saving(self):
        status, payload = self.request(
            "POST", f"/api/videos/{self.video['id']}/subtitles/preview",
            {"operations": [{"type": "replace", "find": "line", "replace": "台詞"}]},
        )
        self.assertEqual(status, 200)
        self.assertTrue(payload["preview"])
        self.assertEqual(payload["summary"], "取代文字 1 次、共取代 3 處")
        self.assertEqual(payload["segments"][0]["source_text"], "台詞 0")
        self.assertEqual(store.subtitle_revision(self.video["id"], owner=API_OWNER), 1)

    def test_applying_saves_a_revision_and_returns_the_cues(self):
        status, payload = self.request(
            "PUT", f"/api/videos/{self.video['id']}/subtitles",
            {"operations": [{"type": "replace", "find": "line", "replace": "台詞"}], "base_revision": 1},
        )
        self.assertEqual(status, 200, payload)
        self.assertTrue(payload["applied"])
        self.assertEqual(payload["previous_revision"], 1)
        self.assertEqual(payload["revision"], 2)
        self.assertEqual(len(payload["segments"]), 3)

    def test_a_stale_revision_answers_409(self):
        self.request(
            "PUT", f"/api/videos/{self.video['id']}/subtitles",
            {"operations": [{"type": "delete", "id": 1}], "base_revision": 1},
        )
        status, payload = self.request(
            "PUT", f"/api/videos/{self.video['id']}/subtitles",
            {"operations": [{"type": "delete", "id": 2}], "base_revision": 1},
        )
        self.assertEqual(status, 409)
        self.assertIn("重新載入", payload["error"])
        self.assertEqual(payload["current_revision"], 2)
        self.assertEqual(len(store.list_segments(self.video["id"], owner=API_OWNER)), 2)

    def test_a_single_operation_shorthand_is_accepted(self):
        status, payload = self.request(
            "PUT", f"/api/videos/{self.video['id']}/subtitles",
            {"operation": {"type": "retime", "id": 1, "start_ms": 10, "end_ms": 20}},
        )
        self.assertEqual(status, 200, payload)
        self.assertEqual(store.list_segments(self.video["id"], owner=API_OWNER)[0]["start_ms"], 10)

    def test_a_bad_operation_answers_400(self):
        status, payload = self.request(
            "PUT", f"/api/videos/{self.video['id']}/subtitles",
            {"operations": [{"type": "explode"}]},
        )
        self.assertEqual(status, 400)
        self.assertIn("不支援的操作類型", payload["error"])
        status, payload = self.request(
            "PUT", f"/api/videos/{self.video['id']}/subtitles", {"operations": [{"type": "delete", "id": 99}]},
        )
        self.assertEqual(status, 400)
        self.assertIn("找不到字幕片段", payload["error"])

    def test_nothing_to_change_is_reported_without_a_revision(self):
        status, payload = self.request(
            "PUT", f"/api/videos/{self.video['id']}/subtitles",
            {"operations": [{"type": "replace", "find": "absent", "replace": "x"}]},
        )
        self.assertEqual(status, 200)
        self.assertFalse(payload["applied"])
        self.assertEqual(payload["revision"], 1)

    def test_revisions_can_be_listed_and_read(self):
        self.request(
            "PUT", f"/api/videos/{self.video['id']}/subtitles",
            {"operations": [{"type": "replace", "find": "line", "replace": "台詞"}]},
        )
        status, payload = self.request("GET", f"/api/videos/{self.video['id']}/subtitle-revisions")
        self.assertEqual(status, 200)
        self.assertEqual(payload["current_revision"], 2)
        self.assertEqual(len(payload["revisions"]), 1)
        version_id = payload["revisions"][0]["id"]
        status, payload = self.request(
            "GET", f"/api/videos/{self.video['id']}/subtitle-revisions/{version_id}",
        )
        self.assertEqual(status, 200)
        self.assertEqual(len(payload["revision"]["segments"]), 3)
        status, _ = self.request("GET", f"/api/videos/{self.video['id']}/subtitle-revisions/unknown")
        self.assertEqual(status, 404)

    def test_a_running_job_blocks_subtitle_edits(self):
        store.update_video(
            self.video["id"], {"media_key": "local/v.mp4", "filename": "v.mp4"}, owner=API_OWNER,
        )
        job = store.create_processing_job(self.video["id"], owner=API_OWNER)
        store.claim_processing_job(job["id"], "worker:1:x", 600)
        status, payload = self.request(
            "PUT", f"/api/videos/{self.video['id']}/subtitles",
            {"operations": [{"type": "delete", "id": 1}]},
        )
        self.assertEqual(status, 409)
        self.assertIn("背景處理", payload["error"])

    def test_a_foreign_video_is_not_found(self):
        other = store.create_video("別人的", owner="bob@example.com")
        status, _ = self.request(
            "PUT", f"/api/videos/{other['id']}/subtitles", {"operations": [{"type": "delete", "id": 1}]},
        )
        self.assertEqual(status, 404)
        status, _ = self.request("GET", f"/api/videos/{other['id']}/subtitle-revisions")
        self.assertEqual(status, 404)
