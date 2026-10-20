import json
import unittest
from unittest import mock

from vidora import admin, ai

FIELDS = ("intro_original", "intro_zh", "summary_original", "summary_zh",
          "summary_full_original", "summary_full_zh")


def full_summary(language):
    if language == "zh":
        return ("## 核心結論\n\n核心結論內容\n\n"
                "## 章節重點\n\n- 章節重點內容\n\n"
                "## 關鍵引述\n\n- 可核對引述\n\n"
                "## 行動項目\n\n- 行動內容")
    return ("## Core conclusion\n\nCore conclusion text\n\n"
            "## Chapter highlights\n\n- Chapter highlight\n\n"
            "## Key quotes\n\n- Verifiable quote\n\n"
            "## Action items\n\n- Action item")


def complete_payload(**overrides):
    payload = {key: f"{key} 內容" for key in FIELDS}
    payload["summary_full_original"] = full_summary("original")
    payload["summary_full_zh"] = full_summary("zh")
    payload.update(overrides)
    return json.dumps(payload, ensure_ascii=False)


def segments(count, text_size=200):
    return [
        {
            "start_ms": index * 5000,
            "end_ms": index * 5000 + 5000,
            "source_text": f"segment {index} " + "x" * text_size,
            "translated_text": f"片段 {index}",
        }
        for index in range(count)
    ]


class TranscriptLineTests(unittest.TestCase):
    def test_lines_carry_a_timestamp_and_both_languages(self):
        lines = ai.transcript_lines([
            {"start_ms": 3_725_000, "end_ms": 3_730_000, "source_text": "hello", "translated_text": "你好"},
            {"start_ms": 61_000, "end_ms": 62_000, "source_text": "only original", "translated_text": ""},
        ])
        self.assertEqual(lines, [
            "[01:02:05] hello / 你好",
            "[00:01:01] only original",
        ])

    def test_empty_segments_are_skipped(self):
        self.assertEqual(ai.transcript_lines([{"start_ms": 0, "end_ms": 1, "source_text": "  "}]), [])


class SplitTests(unittest.TestCase):
    def test_a_short_transcript_stays_in_one_part(self):
        lines = [f"[00:00:0{index}] line {index}" for index in range(10)]
        self.assertEqual(len(ai.split_transcript(lines)), 1)

    def test_every_line_lands_in_exactly_one_part(self):
        lines = [f"[00:00:00] {'y' * 200} {index}" for index in range(200)]
        chunks = ai.split_transcript(lines, budget=2000)
        self.assertGreater(len(chunks), 1)
        self.assertEqual([line for chunk in chunks for line in chunk], lines)
        for chunk in chunks:
            if len(chunks) > 1 and chunk is not chunks[-1]:
                self.assertLessEqual(sum(len(line) + 1 for line in chunk), 2000)

    def test_a_sliver_at_the_end_is_folded_back(self):
        lines = [f"{'z' * 400}" for _ in range(6)] + ["[00:00:00] tiny"]
        chunks = ai.split_transcript(lines, budget=1000)
        self.assertEqual([line for chunk in chunks for line in chunk], lines)
        self.assertGreater(len(chunks), 1)
        self.assertEqual(chunks[-1][-1], "[00:00:00] tiny")
        self.assertGreater(len(chunks[-1]), 1, "the sliver must join the previous part")
        self.assertLessEqual(
            sum(len(line) + 1 for line in chunks[-1]), 1000, "folding must respect the budget",
        )

    def test_a_large_tail_is_kept_as_its_own_part(self):
        lines = [f"{'z' * 400}" for _ in range(4)]
        chunks = ai.split_transcript(lines, budget=1000)
        self.assertEqual(len(chunks), 2)
        self.assertEqual([line for chunk in chunks for line in chunk], lines)

    def test_no_lines_means_no_parts(self):
        self.assertEqual(ai.split_transcript([]), [])


class ShortTranscriptTests(unittest.TestCase):
    def test_one_call_keeps_the_transcript_whole(self):
        with mock.patch.object(ai, "complete", return_value=complete_payload()) as complete:
            result = ai.generate_reading_assets(segments(3))
        self.assertEqual(complete.call_count, 1)
        prompt = complete.call_args.args[0][-1]["content"]
        self.assertIn("segment 2", prompt)
        self.assertIn("[00:00:10]", prompt)
        self.assertEqual(sorted(result), sorted(FIELDS))

    def test_a_missing_field_is_an_error(self):
        with mock.patch.object(ai, "complete", return_value=json.dumps({"intro_zh": "只有一個"})):
            with self.assertRaises(RuntimeError) as caught:
                ai.generate_reading_assets(segments(2))
        self.assertIn("格式不正確", str(caught.exception))

    def test_structured_complete_summaries_become_markdown(self):
        payload = complete_payload()
        body = json.loads(payload)
        body["summary_full_zh"] = {
            "core_conclusion": "用演化概念尋找較短路線。",
            "chapter_highlights": ["選擇較佳路線", "以交叉與突變探索"],
            "key_quotes": [{"time": "00:01:02", "text": "自然界善於最佳化。"}],
            "action_items": ["實作一個小型模擬"],
        }
        with mock.patch.object(ai, "complete", return_value=json.dumps(body, ensure_ascii=False)):
            result = ai.generate_reading_assets(segments(3))
        self.assertIn("## 核心結論", result["summary_full_zh"])
        self.assertIn("- 00:01:02：自然界善於最佳化。", result["summary_full_zh"])
        self.assertIn("- 實作一個小型模擬", result["summary_full_zh"])

    def test_legacy_python_dictionary_summary_is_read_as_markdown(self):
        legacy = repr({
            "core_conclusion": "以演化方式搜尋最佳路線。",
            "chapter_highlights": ["選擇", "交叉與突變"],
            "key_quotes": "自然界善於最佳化。",
            "action_items": ["執行模擬"],
        })
        normalized = ai.normalize_reading_asset("summary_full_zh", legacy, allow_legacy=True)
        self.assertIn("## 核心結論", normalized)
        self.assertIn("- 自然界善於最佳化。", normalized)

    def test_invalid_summary_shapes_are_rejected_instead_of_stringified(self):
        for invalid in ({"chapter_highlights": ["少了結論"]}, ["清單"], None, "一般段落"):
            with self.subTest(invalid=invalid):
                payload = json.loads(complete_payload())
                payload["summary_full_zh"] = invalid
                with mock.patch.object(ai, "complete", return_value=json.dumps(payload, ensure_ascii=False)):
                    with self.assertRaises(RuntimeError):
                        ai.generate_reading_assets(segments(2))

    def test_legacy_summary_parser_does_not_execute_code(self):
        body = "__import__('pathlib').Path('/tmp/vidora-summary-probe').touch()"
        self.assertIsNone(ai.normalize_reading_asset("summary_full_zh", body, allow_legacy=True))

    def test_no_segments_is_rejected(self):
        with self.assertRaises(ValueError):
            ai.generate_reading_assets([])


class LongTranscriptTests(unittest.TestCase):
    def test_a_long_transcript_is_summarised_in_parts_without_being_cut(self):
        calls = []

        def fake_complete(messages, json_mode=False):
            prompt = messages[-1]["content"]
            calls.append(prompt)
            if json_mode and "分段" in prompt and "points" in prompt:
                index = prompt.split("分段 ")[1].split("／")[0]
                return json.dumps({
                    "points": [f"[00:0{index}] 重點 {index}"],
                    "quotes": [{"time": "00:00:01", "text": f"引述 {index}"}],
                }, ensure_ascii=False)
            return complete_payload()

        transcript = segments(400)
        with mock.patch.object(ai, "complete", side_effect=fake_complete):
            result = ai.generate_reading_assets(transcript)

        chunk_calls = [prompt for prompt in calls if "points" in prompt]
        final_call = calls[-1]
        self.assertGreater(len(chunk_calls), 1, "a long transcript must be split")
        self.assertNotIn("[中段字幕略]", " ".join(calls))
        self.assertIn("segment 399", " ".join(chunk_calls), "the tail must not be dropped")
        self.assertIn("segment 0 ", " ".join(chunk_calls), "the head must not be dropped")
        self.assertEqual(final_call.count("segment 399"), 0, "the final pass reads the summaries")
        self.assertIn("分段 1／", final_call)
        self.assertEqual(sorted(result), sorted(FIELDS))

    def test_every_segment_appears_in_some_part(self):
        seen = []

        def fake_complete(messages, json_mode=False):
            prompt = messages[-1]["content"]
            seen.append(prompt)
            if "points" in prompt:
                return json.dumps({"points": ["重點"], "quotes": []}, ensure_ascii=False)
            return complete_payload()

        transcript = segments(120, text_size=400)
        with mock.patch.object(ai, "complete", side_effect=fake_complete):
            ai.generate_reading_assets(transcript)
        joined = " ".join(seen)
        for index in range(120):
            self.assertIn(f"segment {index} ", joined, f"segment {index} must be summarised")

    def test_progress_is_reported_for_each_part(self):
        progress = []

        def fake_complete(messages, json_mode=False):
            if "points" in messages[-1]["content"]:
                return json.dumps({"points": ["重點"], "quotes": []})
            return complete_payload()

        with mock.patch.object(ai, "complete", side_effect=fake_complete):
            ai.generate_reading_assets(
                segments(200, text_size=400),
                on_progress=lambda index, total: progress.append((index, total)),
            )
        self.assertGreater(len(progress), 0)
        self.assertEqual(progress[0], (1, len(progress)))
        self.assertEqual(progress[-1][0], len(progress))

    def test_a_failing_part_names_its_position(self):
        calls = {"count": 0}

        def fake_complete(messages, json_mode=False):
            calls["count"] += 1
            if calls["count"] == 2:
                raise RuntimeError("模型逾時")
            if "points" in messages[-1]["content"]:
                return json.dumps({"points": ["重點"], "quotes": []})
            return complete_payload()

        with mock.patch.object(ai, "complete", side_effect=fake_complete):
            with self.assertRaises(RuntimeError) as caught:
                ai.generate_reading_assets(segments(200, text_size=400))
        self.assertIn("2／", str(caught.exception))
        self.assertIn("模型逾時", str(caught.exception))

    def test_administrator_denials_keep_their_http_status(self):
        for status in (403, 429, 503):
            with self.subTest(status=status):
                denial = admin.AdminError(status, "AI 請求已拒絕")
                with mock.patch.object(ai, "complete", side_effect=denial):
                    with self.assertRaises(admin.AdminError) as caught:
                        ai.generate_reading_assets(segments(200, text_size=400))
                self.assertIs(caught.exception, denial)

    def test_a_part_without_usable_content_is_an_error(self):
        def fake_complete(messages, json_mode=False):
            if "points" in messages[-1]["content"]:
                return json.dumps({"points": [], "quotes": []})
            return complete_payload()

        with mock.patch.object(ai, "complete", side_effect=fake_complete):
            with self.assertRaises(RuntimeError) as caught:
                ai.generate_reading_assets(segments(200, text_size=400))
        self.assertIn("沒有回傳可用的重點", str(caught.exception))

    def test_summaries_render_points_and_quotes_with_part_numbers(self):
        rendered = ai.render_chunk_summaries([
            {"index": 1, "points": ["a"], "quotes": [{"time": "00:01", "text": "引"}]},
            {"index": 2, "points": ["b"], "quotes": []},
        ])
        self.assertIn("[分段 1／2]", rendered)
        self.assertIn("- a", rendered)
        self.assertIn("引述 00:01：引", rendered)
        self.assertIn("[分段 2／2]", rendered)
