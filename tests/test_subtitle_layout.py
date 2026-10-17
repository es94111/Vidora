import unittest

from vidora.subtitle_layout import (
    LayoutPolicy,
    LockedRange,
    grapheme_boundaries,
    grapheme_clusters,
    estimate_text_width,
    layout_segment,
    layout_subtitle,
    layout_text,
    visible_grapheme_count,
    wrap_lines,
)


class GraphemeTests(unittest.TestCase):
    def test_clusters_keep_combining_marks_flags_keycaps_and_zwj_sequences(self):
        values = {
            "e\u0301": ("e\u0301",),
            "🇹🇼": ("🇹🇼",),
            "1️⃣": ("1️⃣",),
            "👩🏽‍💻": ("👩🏽‍💻",),
        }
        for text, expected in values.items():
            self.assertEqual(grapheme_clusters(text), expected)
            self.assertEqual(len(grapheme_boundaries(text)) - 1, 1)

    def test_visible_count_excludes_whitespace_and_format_tags(self):
        self.assertEqual(visible_grapheme_count(" {\\an8} e\u0301\n"), 1)

    def test_literal_braces_are_counted_when_tag_protection_is_disabled(self):
        self.assertGreater(visible_grapheme_count("{world}", protect_format_tags=False), 0)
        self.assertGreater(estimate_text_width("{world}", protect_format_tags=False), 0)
        self.assertEqual(grapheme_clusters("{world}", False), tuple("{world}"))
        self.assertEqual(grapheme_boundaries("👩🏽‍💻x"), (0, 4, 5))


class LayoutTextTests(unittest.TestCase):
    def test_short_text_stays_on_one_line_and_is_unchanged(self):
        result = layout_text("你好，世界", policy={"max_width": 300})
        self.assertEqual(result.lines, ("你好，世界",))
        self.assertEqual(result.raw_lines, ("你好，世界",))
        self.assertTrue(result.content_preserved)
        self.assertEqual(result.warnings, ())

    def test_cjk_punctuation_and_protected_terms_are_not_split(self):
        text = "我們介紹自然語言處理，然後繼續。"
        result = layout_text(text, policy={"max_width": 150}, protected_terms=["自然語言處理"])
        self.assertEqual("".join(result.raw_lines).replace("\n", ""), text)
        self.assertTrue(any("自然語言處理" in line for line in result.lines))
        self.assertFalse(any(line.startswith(("，", "。")) for line in result.lines))

    def test_english_words_numbers_urls_and_identifiers_remain_whole(self):
        text = "Use OpenAI API v1.2.3 at https://example.com/x and 3.5 GB."
        result = layout_text(text, policy={"max_width": 180}, protected_terms=["OpenAI API"])
        joined = " ".join(line.strip() for line in result.raw_lines).split()
        self.assertEqual(" ".join(joined), text)
        for unit in ("OpenAI API", "v1.2.3", "https://example.com/x", "3.5 GB"):
            self.assertIn(unit, "\n".join(result.lines))

    def test_manual_break_is_retained_and_conflicts_are_reported(self):
        result = layout_text(
            "自然語言處理",
            policy={"max_width": 70},
            locked_ranges=[LockedRange(0, 6, "term")],
            manual_breaks=[3],
        )
        self.assertEqual(result.raw_lines, ("自然語", "言處理"))
        self.assertTrue(any(item.code == "manual_break_conflict" for item in result.warnings))
        self.assertEqual("".join(result.raw_lines), "自然語言處理")

    def test_existing_newlines_are_kept_without_changing_source(self):
        result = layout_text("first\nsecond", policy={"max_width": 1000})
        self.assertEqual(result.text, "first\nsecond")
        self.assertEqual(result.lines, ("first", "second"))
        self.assertTrue(result.content_preserved)

    def test_narrow_unbreakable_content_is_retained_and_warned(self):
        text = "https://example.com/a-very-long-path"
        result = layout_text(text, policy={"max_width": 30})
        self.assertEqual("".join(result.raw_lines), text)
        self.assertTrue(result.has_no_legal_fit)


class SubtitleLayoutTests(unittest.TestCase):
    def test_bilingual_result_preserves_content_and_timing(self):
        segment = {
            "start_ms": 1200,
            "end_ms": 3200,
            "source_text": "Before you update the settings, back up the original file.",
            "translated_text": "更新設定之前，請先備份原始檔案。",
        }
        result = layout_segment(segment, policy={"max_width": 220})
        self.assertEqual(result.start_ms, 1200)
        self.assertEqual(result.end_ms, 3200)
        self.assertEqual(result.source_text, segment["source_text"])
        self.assertEqual(result.translated_text, segment["translated_text"])
        self.assertTrue(result.content_preserved)
        self.assertTrue(result.timing_preserved)
        self.assertGreaterEqual(result.total_lines, 2)

    def test_missing_translation_does_not_duplicate_source(self):
        result = layout_subtitle("原文", "", policy={"max_width": 100})
        self.assertEqual(result.display_lines, ("原文",))
        self.assertEqual(result.translated.lines, ())

    def test_language_mode_disables_the_other_language(self):
        segment = {"source_text": "原文內容", "translated_text": "translated content"}
        original = layout_segment(segment, language_mode="original")
        translated = layout_segment(segment, language_mode="translated")
        self.assertEqual(original.language_mode, "original")
        self.assertTrue(original.source_lines)
        self.assertEqual(original.translated_lines, ())
        self.assertEqual(translated.source_lines, ())
        self.assertTrue(translated.translated_lines)

    def test_layout_segment_does_not_mutate_input_mapping(self):
        segment = {"start_ms": 0, "end_ms": 1000, "source_text": "hello", "translated_text": "你好"}
        original = dict(segment)
        layout_segment(segment)
        self.assertEqual(segment, original)

    def test_reading_speed_warning_uses_visible_graphemes(self):
        result = layout_subtitle(
            "你好世界",
            "",
            start_ms=0,
            end_ms=1000,
            policy=LayoutPolicy(read_speed_limits={"zh": 2}, max_width=None),
        )
        self.assertTrue(any(item.code == "reading_speed_exceeded" for item in result.warnings))

    def test_policy_aliases_and_wrap_convenience(self):
        policy = LayoutPolicy.from_mapping({"width": 120, "font": 20, "max_lines": None})
        self.assertEqual(policy.max_width, 120)
        self.assertEqual(policy.font_size, 20)
        self.assertEqual(wrap_lines("hello world", 100, font_px=20), ("hello", "world"))


if __name__ == "__main__":
    unittest.main()
