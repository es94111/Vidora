import json
import unittest

from vidora import captions, store

from .helpers import StoreTestCase

SEGMENTS = [
    {"start_ms": 0, "end_ms": 1500, "source_text": "hello {world}", "translated_text": "你好"},
    {"start_ms": 1500, "end_ms": 3000, "source_text": "second line", "translated_text": ""},
]

SETTINGS = {
    "font_size": 22,
    "font_color": "#ff0000",
    "background_color": "#111827",
    "background_opacity": 50,
    "position": "top",
}


def style_line(text):
    for line in text.splitlines():
        if line.startswith("Style: "):
            return line[len("Style: "):].split(",")
    raise AssertionError("no style line in the ASS output")


def field(text, name):
    header = [line for line in text.splitlines() if line.startswith("Format: Name")][0]
    columns = [column.strip() for column in header[len("Format: "):].split(",")]
    return dict(zip(columns, style_line(text)))[name]


class ApprovedLayoutExportTests(unittest.TestCase):
    def test_persisted_layout_prefers_exact_raw_fragments(self):
        layout = {
            "layout_json": {
                "source": {"raw_lines": [" a "]},
                "translated": {"raw_lines": ["譯文"]},
            },
            "source_lines": ["a"],
            "translated_lines": ["譯文"],
        }
        output = captions.export_captions(
            [{"start_ms": 0, "end_ms": 1000, "source_text": " a ", "translated_text": "譯文"}],
            fmt="srt", layout=layout,
        )
        self.assertIn("\n a \n譯文", output)


class IndependentTranslationExportTests(unittest.TestCase):
    def test_source_word_joining_respects_cjk_punctuation_and_hangul(self):
        self.assertEqual(captions._join_source_words(["你好，", "世界"]), "你好，世界")
        self.assertEqual(captions._join_source_words(["안녕", "하세요"]), "안녕하세요")

    def test_bilingual_export_uses_each_cues_word_mapping(self):
        segments = [{
            "id": "source-a", "start_ms": 0, "end_ms": 4000,
            "source_text": "I really enjoy this.",
            "word_timings": [
                {"text": "I"}, {"text": "really"}, {"text": "enjoy"}, {"text": "this."},
            ],
        }]
        translation_cues = [{
            "start_ms": 0, "end_ms": 1800, "text": "我真的",
            "source_segment_ids": ["source-a"],
            "source_word_ranges": [{"segment_id": "source-a", "word_start": 0, "word_end": 1}],
        }, {
            "start_ms": 2200, "end_ms": 4000, "text": "喜歡這個。",
            "source_segment_ids": ["source-a"],
            "source_word_ranges": [{"segment_id": "source-a", "word_start": 2, "word_end": 3}],
        }]

        output = captions.export_captions(segments, fmt="vtt", translation_cues=translation_cues)

        self.assertIn("\nI really\n我真的", output)
        self.assertIn("\nenjoy this.\n喜歡這個。", output)
        self.assertNotIn("I really enjoy this.", output)

    def test_multiple_word_ranges_are_combined_in_source_order(self):
        segments = [{
            "id": "source-a", "start_ms": 0, "end_ms": 2000,
            "source_text": "I really enjoy this.",
            "word_timings": [
                {"text": "I"}, {"text": "really"}, {"text": "enjoy"}, {"text": "this."},
            ],
        }]
        translation_cues = [{
            "start_ms": 0, "end_ms": 2000, "text": "我享受這個。",
            "source_segment_ids": ["source-a"],
            "source_word_ranges": [
                {"segment_id": "source-a", "word_start": 0, "word_end": 0},
                {"segment_id": "source-a", "word_start": 2, "word_end": 3},
            ],
        }]

        output = captions.export_captions(segments, fmt="vtt", translation_cues=translation_cues)

        self.assertIn("\nI enjoy this.\n我享受這個。", output)
        self.assertNotIn("I really enjoy this.", output)

    def test_missing_word_mapping_emits_source_text_only_once(self):
        segments = [{
            "id": "source-a", "start_ms": 0, "end_ms": 2000,
            "source_text": "complete source sentence",
        }]
        translation_cues = [{
            "start_ms": 0, "end_ms": 1000, "text": "第一段",
            "source_segment_ids": ["source-a"],
        }, {
            "start_ms": 1000, "end_ms": 2000, "text": "第二段",
            "source_segment_ids": ["source-a"],
        }]

        output = captions.export_captions(segments, fmt="vtt", translation_cues=translation_cues)

        self.assertEqual(output.count("complete source sentence"), 1)
        self.assertIn("\ncomplete source sentence\n第一段", output)
        self.assertIn("\n第二段", output)

    def test_one_unmapped_cue_uses_a_single_coarse_source_instead_of_mixing_alignments(self):
        segments = [{
            "id": "source-a", "start_ms": 0, "end_ms": 2000,
            "source_text": "I really enjoy this.",
            "word_timings": [
                {"text": "I"}, {"text": "really"}, {"text": "enjoy"}, {"text": "this."},
            ],
        }]
        translation_cues = [{
            "start_ms": 0, "end_ms": 1000, "text": "第一段",
            "source_segment_ids": ["source-a"],
            "source_word_ranges": [{"segment_id": "source-a", "word_start": 2, "word_end": 3}],
        }, {
            "start_ms": 1000, "end_ms": 2000, "text": "第二段",
            "source_segment_ids": ["source-a"],
        }]

        output = captions.export_captions(segments, fmt="vtt", translation_cues=translation_cues)

        self.assertEqual(output.count("I really enjoy this."), 1)
        self.assertNotIn("\nenjoy this.\n", output)


class SpeakerExportTests(unittest.TestCase):
    SEGMENTS = [
        {"start_ms": 0, "end_ms": 1500, "source_text": "hello", "translated_text": "你好",
         "speaker": "A"},
        {"start_ms": 1500, "end_ms": 3000, "source_text": "hi", "translated_text": "嗨",
         "speaker": "B"},
    ]

    def test_vtt_srt_and_ass_keep_text_without_adding_speaker_labels(self):
        for fmt in ("vtt", "srt", "ass"):
            with self.subTest(fmt=fmt):
                output = captions.export_captions(self.SEGMENTS, fmt=fmt, language="bilingual")
                self.assertIn("hello", output)
                self.assertIn("你好", output)
                self.assertIn("hi", output)
                self.assertIn("嗨", output)
                self.assertNotIn("A: hello", output)
                self.assertNotIn("B: hi", output)
                self.assertNotIn("A: 你好", output)
                self.assertNotIn("B: 嗨", output)

    def test_a_missing_translation_keeps_its_placeholder_without_a_speaker_label(self):
        output = captions.export_captions([
            {"start_ms": 0, "end_ms": 1000, "source_text": "hello", "speaker": "A"},
        ], fmt="srt", language="translated")
        self.assertIn(captions.MISSING_TRANSLATION, output)
        self.assertNotIn("A:", output)

    def test_an_approved_layout_keeps_its_raw_spacing_without_a_speaker_label(self):
        layout = {
            "layout_json": {
                "source": {"raw_lines": ["  spaced  "]},
                "translated": {"raw_lines": ["譯文"]},
            },
            "source_lines": ["spaced"],
            "translated_lines": ["譯文"],
        }
        output = captions.export_captions([
            {"start_ms": 0, "end_ms": 1000, "source_text": "spaced",
             "translated_text": "譯文", "speaker": "A"},
        ], fmt="srt", layout=layout)
        self.assertIn("\n  spaced  \n譯文", output)
        self.assertNotIn("A:", output)

    def test_independent_translation_exports_do_not_add_speaker_labels(self):
        segments = [{
            "id": "source-a", "start_ms": 0, "end_ms": 2000,
            "source_text": "Hello there.", "translated_text": "完整譯文", "speaker": "A",
            "word_timings": [{"text": "Hello"}, {"text": "there."}],
        }]
        cues = [{
            "start_ms": 0, "end_ms": 1000, "text": "你好",
            "source_segment_ids": ["source-a"],
            "source_word_ranges": [{"segment_id": "source-a", "word_start": 0, "word_end": 0}],
        }]
        for fmt in ("vtt", "srt", "ass"):
            with self.subTest(fmt=fmt):
                output = captions.export_captions(
                    segments, fmt=fmt, language="bilingual", translation_cues=cues,
                )
                self.assertIn("Hello", output)
                self.assertIn("你好", output)
                self.assertNotIn("A:", output)

    def test_literal_speaker_like_text_is_not_removed_or_rewritten(self):
        output = captions.export_captions([{
            "start_ms": 0, "end_ms": 1000, "source_text": "A: this is source text",
            "translated_text": "B: this is translated text", "speaker": "C",
        }], fmt="vtt", language="bilingual")
        self.assertIn("A: this is source text", output)
        self.assertIn("B: this is translated text", output)
        self.assertNotIn("C: ", output)


class CaptionImportSpeakerTests(unittest.TestCase):
    def test_json_import_keeps_a_capped_speaker_label(self):
        label = "S" * 60
        segments = captions.parse_transcript(json.dumps([{
            "start_ms": 0, "end_ms": 1000, "source_text": "hello", "speaker": label,
        }]), "json")
        self.assertEqual(segments[0]["speaker"], "S" * 40)

    def test_text_import_has_no_speaker(self):
        segments = captions.parse_transcript("hello", "txt", 3000)
        self.assertNotIn("speaker", segments[0])


class AssStyleTests(unittest.TestCase):
    def test_the_default_style_matches_the_player_defaults(self):
        style = captions.ass_style({})
        self.assertEqual(style["Fontname"], "Arial")
        self.assertEqual(style["Fontsize"], 42)
        self.assertEqual(style["PrimaryColour"], "&H00FFFFFF")
        self.assertEqual(style["Alignment"], 2)

    def test_the_font_size_scales_with_the_player_setting(self):
        self.assertEqual(captions.ass_style({"font_size": 12})["Fontsize"], 23)
        self.assertEqual(captions.ass_style({"font_size": 48})["Fontsize"], 91)
        self.assertEqual(captions.ass_style({"font_size": 300})["Fontsize"], 91, "the size is clamped")
        self.assertEqual(captions.ass_style({"font_size": "nonsense"})["Fontsize"], 42)

    def test_colours_are_converted_to_ass_bgr(self):
        style = captions.ass_style({"font_color": "#ff0000"})
        self.assertEqual(style["PrimaryColour"], "&H000000FF")
        self.assertEqual(captions.ass_style({"font_color": "#0a0b0c"})["PrimaryColour"], "&H000C0B0A")
        self.assertEqual(captions.ass_style({"font_color": "#abc"})["PrimaryColour"], "&H00CCBBAA")
        self.assertEqual(captions.ass_style({"font_color": "blue"})["PrimaryColour"], "&H00FFFFFF")

    def test_the_background_box_carries_the_opacity(self):
        # ASS colours are &HAABBGGRR with alpha 00 meaning fully opaque.
        self.assertEqual(captions.ass_style({"background_opacity": 100})["BackColour"], "&H00271811")
        self.assertEqual(captions.ass_style({"background_opacity": 0})["BackColour"], "&HFF271811")
        self.assertEqual(
            captions.ass_style({"background_opacity": "nonsense"})["BackColour"], "&H38271811",
        )

    def test_the_position_selects_the_alignment(self):
        self.assertEqual(captions.ass_style({"position": "bottom"})["Alignment"], 2)
        self.assertEqual(captions.ass_style({"position": "middle"})["Alignment"], 5)
        self.assertEqual(captions.ass_style({"position": "top"})["Alignment"], 8)
        self.assertEqual(captions.ass_style({"position": "everywhere"})["Alignment"], 2)

    def test_the_outline_and_shadow_group_comes_from_the_player(self):
        """G07: the outline/shadow group is shared by playback and the export."""
        style = captions.ass_style({"border_style": "outline", "outline_width": 3, "shadow_depth": 2})
        self.assertEqual(style["BorderStyle"], 1, "outline mode is BorderStyle 1")
        self.assertEqual(style["Outline"], 3)
        self.assertEqual(style["Shadow"], 2)
        box = captions.ass_style({"border_style": "box", "outline_width": 2, "shadow_depth": 1})
        self.assertEqual(box["BorderStyle"], 3, "a background box is BorderStyle 3")
        self.assertEqual(box["Outline"], 2)
        self.assertEqual(box["Shadow"], 1)

    def test_the_defaults_keep_the_previous_background_box(self):
        style = captions.ass_style({})
        self.assertEqual(style["BorderStyle"], 3)
        self.assertEqual(style["Outline"], captions.DEFAULT_OUTLINE)
        self.assertEqual(style["Shadow"], captions.DEFAULT_SHADOW)

    def test_out_of_range_values_are_bounded_on_both_sides(self):
        style = captions.ass_style({"outline_width": 99, "shadow_depth": -4})
        self.assertEqual(style["Outline"], captions.MAX_OUTLINE)
        self.assertEqual(style["Shadow"], 0)
        broken = captions.ass_style({"outline_width": "wide", "shadow_depth": None})
        self.assertEqual(broken["Outline"], captions.DEFAULT_OUTLINE)
        self.assertEqual(broken["Shadow"], captions.DEFAULT_SHADOW)

    def test_an_unknown_border_style_falls_back_to_the_box(self):
        self.assertEqual(captions.ass_style({"border_style": "glow"})["BorderStyle"], 3)
        self.assertEqual(captions.border_style_value("OUTLINE"), 1)

    def test_the_style_line_is_written_into_the_file(self):
        text = captions.export_ass(SEGMENTS, "bilingual", SETTINGS)
        self.assertEqual(len(style_line(text)), 23, "every style column must be present")
        self.assertEqual(field(text, "Fontsize"), "42")
        self.assertEqual(field(text, "PrimaryColour"), "&H000000FF")
        self.assertEqual(field(text, "BackColour"), "&H80271811")
        self.assertEqual(field(text, "Alignment"), "8")
        self.assertEqual(field(text, "BorderStyle"), "3", "the box uses the chosen background")

    def test_a_missing_style_still_produces_a_complete_header(self):
        text = captions.export_ass(SEGMENTS)
        self.assertEqual(field(text, "Name"), "Default")
        self.assertEqual(field(text, "Encoding"), "1")
        self.assertEqual(field(text, "MarginV"), "55")


class AssEventTests(unittest.TestCase):
    def test_bilingual_captions_split_on_a_line_break(self):
        text = captions.export_ass(SEGMENTS, "bilingual")
        self.assertIn(r"hello \{world\}\N你好", text)

    def test_language_selection_changes_the_dialogue_text(self):
        original = captions.export_ass(SEGMENTS, "original")
        self.assertIn(r"hello \{world\}", original)
        self.assertNotIn("你好", original)
        translated = captions.export_ass(SEGMENTS, "translated")
        self.assertIn("你好", translated)
        self.assertIn(captions.MISSING_TRANSLATION, translated)
        self.assertNotIn("second line", translated,
                         "the original must never stand in for a completed Chinese translation")

    def test_times_use_ass_centiseconds(self):
        text = captions.export_ass([
            {"start_ms": 3_725_678, "end_ms": 3_726_000, "source_text": "x", "translated_text": ""},
        ])
        self.assertIn("Dialogue: 0,1:02:05.67,1:02:06.00,Default,,0,0,0,,x", text)

    def test_braces_and_newlines_cannot_break_the_dialogue(self):
        text = captions.export_ass([
            {"start_ms": 0, "end_ms": 1, "source_text": "a{\\pos(1,1)}b\nc", "translated_text": ""},
        ])
        dialogue = [line for line in text.splitlines() if line.startswith("Dialogue: ")][0]
        self.assertIn(r"a\{\pos(1,1)\}b\Nc", dialogue)
        self.assertEqual(len([line for line in text.splitlines() if line.startswith("Dialogue: ")]), 1)

    def test_empty_segments_are_skipped(self):
        text = captions.export_ass([{"start_ms": 0, "end_ms": 1, "source_text": "  ", "translated_text": ""}])
        self.assertEqual([line for line in text.splitlines() if line.startswith("Dialogue: ")], [])


LONG_CJK = "這是一段很長的中文字幕，用來測試換行是否會在適當的位置斷開，並且不會把標點符號留在行首。"
LONG_LATIN = "This is a rather long English caption that should break at spaces and never in the middle of a word"
CLOSING_PUNCTUATION = "，。、！？；：）」』】》"
OPENING_PUNCTUATION = "（「『【《"


def ass_text_lines(text, index=0):
    dialogues = [line for line in text.splitlines() if line.startswith("Dialogue: ")]
    return dialogues[index].split(",", 9)[9].split(r"\N")


def export_one(text, style=None, mode="original"):
    segments = [{"start_ms": 0, "end_ms": 1000, "source_text": text, "translated_text": ""}]
    return captions.export_ass(segments, mode, style or {})


class AssWrapTests(unittest.TestCase):
    def test_a_short_line_is_left_alone(self):
        self.assertEqual(ass_text_lines(export_one("你好，世界")), ["你好，世界"])
        self.assertEqual(captions.wrap_caption_text("你好，世界", 1800, 42), "你好，世界")

    def test_a_long_cjk_line_is_broken_to_fit_the_frame(self):
        lines = ass_text_lines(export_one(LONG_CJK))
        self.assertGreater(len(lines), 1)
        for line in lines:
            self.assertLessEqual(len(line) * 42, 1800, line)

    def test_breaking_never_drops_or_adds_characters(self):
        self.assertEqual("".join(ass_text_lines(export_one(LONG_CJK))), LONG_CJK)
        wrapped = captions.wrap_caption_text(LONG_LATIN, 600, 42)
        self.assertEqual(" ".join(wrapped.split()), LONG_LATIN)

    def test_closing_punctuation_never_starts_a_line(self):
        for width in (300, 420, 600, 840, 1200):
            wrapped = captions.wrap_caption_text(LONG_CJK, width, 42)
            for line in wrapped.split("\n"):
                self.assertNotIn(line[0], CLOSING_PUNCTUATION, f"{width}: {line}")

    def test_opening_brackets_never_end_a_line(self):
        text = "他說（這是一個需要被完整保留在同一行的括號內容，不能被拆開）然後就離開了現場，沒有再回來"
        for width in (300, 420, 600, 840):
            wrapped = captions.wrap_caption_text(text, width, 42)
            for line in wrapped.split("\n"):
                self.assertNotIn(line[-1], OPENING_PUNCTUATION, f"{width}: {line}")

    def test_latin_text_breaks_at_spaces(self):
        wrapped = captions.wrap_caption_text(LONG_LATIN, 600, 42)
        lines = wrapped.split("\n")
        self.assertGreater(len(lines), 1)
        words = set(LONG_LATIN.split())
        for line in lines:
            self.assertTrue(set(line.split()) <= words, line)

    def test_a_word_longer_than_the_frame_is_split_instead_of_overflowing(self):
        lines = captions.wrap_caption_text("A" * 120, 600, 42).split("\n")
        self.assertGreater(len(lines), 1)
        self.assertEqual("".join(lines), "A" * 120)

    def test_authored_line_breaks_are_kept(self):
        self.assertEqual(captions.wrap_caption_text("a\nb", 600, 42), "a\nb")
        self.assertEqual(ass_text_lines(export_one("第一行\n第二行")), ["第一行", "第二行"])

    def test_a_leading_override_tag_does_not_count_towards_the_width(self):
        wrapped = captions.wrap_caption_text("{\\an8}" + LONG_CJK, 600, 42, protect_tags=True)
        first = wrapped.split("\n")[0]
        self.assertTrue(first.startswith("{\\an8}"))
        self.assertEqual(wrapped.replace("\n", ""), "{\\an8}" + LONG_CJK)

    def test_braces_are_still_escaped_after_wrapping(self):
        lines = ass_text_lines(export_one("{\\pos(1,1)}" + LONG_CJK))
        self.assertTrue(lines[0].startswith(r"\{\pos(1,1)\}"))
        self.assertEqual(len([l for l in export_one("{x}" + LONG_CJK).splitlines() if l.startswith("Dialogue: ")]), 1)

    def test_a_live_override_survives_wrapping_when_the_switch_is_on(self):
        text = export_one("{\\fs20}" + LONG_CJK, {"inline_font_scale": True})
        lines = ass_text_lines(text)
        self.assertTrue(lines[0].startswith("{\\fs20}"))
        self.assertNotIn(r"\{", "".join(lines))

    def test_a_bigger_font_needs_at_least_as_many_lines(self):
        normal = ass_text_lines(export_one(LONG_CJK, {}))
        large = ass_text_lines(export_one(LONG_CJK, {"font_size": 48}))
        self.assertGreaterEqual(len(large), len(normal))
        self.assertGreater(len(large), 1)

    def test_wider_margins_need_at_least_as_many_lines(self):
        normal = ass_text_lines(export_one(LONG_CJK, {}))
        narrow = ass_text_lines(export_one(LONG_CJK, {"margin_l": 400, "margin_r": 400, "font_size": 48}))
        self.assertGreaterEqual(len(narrow), len(normal))

    def test_each_language_of_a_bilingual_cue_is_wrapped_on_its_own(self):
        segments = [{"start_ms": 0, "end_ms": 1000, "source_text": LONG_LATIN, "translated_text": LONG_CJK}]
        lines = ass_text_lines(captions.export_ass(segments, "bilingual", {"font_size": 48}))
        source_lines = [line for line in lines if line and line[0].isascii()]
        translated_lines = [line for line in lines if line and not line[0].isascii()]
        self.assertGreater(len(source_lines), 1)
        self.assertGreater(len(translated_lines), 1)
        self.assertEqual(" ".join(source_lines), LONG_LATIN)
        self.assertEqual("".join(translated_lines), LONG_CJK)

    def test_the_wrap_style_header_is_unchanged_and_matches_the_frame(self):
        text = export_one("x")
        self.assertIn("WrapStyle: 2", text)
        self.assertIn(f"PlayResX: {captions.ASS_PLAY_RES_X}", text)

    def test_srt_and_vtt_are_not_wrapped(self):
        segments = [{"start_ms": 0, "end_ms": 1000, "source_text": LONG_CJK, "translated_text": ""}]
        for fmt in ("srt", "vtt"):
            text = captions.export_captions(segments, fmt, "original")
            self.assertIn(LONG_CJK, text, fmt)


class ApprovedLayoutExportTests(unittest.TestCase):
    def test_approved_layout_uses_exact_fragments_for_all_text_formats(self):
        segments = [{
            "id": "cue-1", "start_ms": 0, "end_ms": 1000,
            "source_text": "自然語言處理很重要", "translated_text": "Natural language processing matters",
        }]
        layout = {
            "cue_id": "cue-1",
            "source": {"lines": ["自然語言", "處理很重要"], "grapheme_breaks": [4]},
            "translated": {"lines": ["Natural language", "processing matters"], "grapheme_breaks": [15]},
        }
        srt = captions.export_captions(segments, "srt", "bilingual", layout=layout)
        vtt = captions.export_captions(segments, "vtt", "bilingual", approved_layout=layout)
        ass = captions.export_captions(segments, "ass", "bilingual", layout_result=layout)
        expected = "自然語言\n處理很重要\nNatural language\nprocessing matters"
        self.assertIn(expected, srt)
        self.assertIn(expected, vtt)
        self.assertIn(r"自然語言\N處理很重要\NNatural language\Nprocessing matters", ass)

    def test_approved_layout_prefers_raw_lines_over_grapheme_indexes(self):
        segments = [{"start_ms": 0, "end_ms": 1000, "source_text": "a😀b", "translated_text": ""}]
        layout = {"source": {"raw_lines": ["a😀", "b"], "grapheme_breaks": [2]}}
        text = captions.export_captions(segments, "srt", "original", layout=layout)
        self.assertIn("a😀\nb", text)

    def test_without_a_layout_srt_and_vtt_remain_legacy(self):
        segment = [{"start_ms": 0, "end_ms": 1000, "source_text": "first\nsecond", "translated_text": ""}]
        for fmt in ("srt", "vtt"):
            text = captions.export_captions(segment, fmt, "original")
            self.assertIn("first\nsecond", text)


class PlainCaptionTests(unittest.TestCase):
    def test_vtt_keeps_its_header_and_cues(self):
        text = captions.export_captions(SEGMENTS, "vtt", "bilingual")
        self.assertTrue(text.startswith("WEBVTT\n\n"))
        self.assertIn("00:00:00.000 --> 00:00:01.500", text)
        self.assertIn("hello {world}\n你好", text)

    def test_srt_numbers_its_cues_and_uses_commas(self):
        text = captions.export_captions(SEGMENTS, "srt", "original")
        self.assertTrue(text.startswith("1\n00:00:00,000 --> 00:00:01,500"))
        self.assertIn("\n2\n", text)

    def test_translated_only_marks_missing_translations(self):
        text = captions.export_captions(SEGMENTS, "vtt", "translated")
        self.assertIn(captions.MISSING_TRANSLATION, text)
        self.assertNotIn("second line", text)
        self.assertEqual(text.count("-->"), len(SEGMENTS))

    def test_bilingual_marks_a_missing_translation_under_its_source(self):
        text = captions.export_captions(SEGMENTS, "vtt", "bilingual")
        self.assertIn(f"second line\n{captions.MISSING_TRANSLATION}", text)

    def test_original_only_never_adds_a_translation_marker(self):
        text = captions.export_captions(SEGMENTS, "srt", "original")
        self.assertNotIn(captions.MISSING_TRANSLATION, text)

    def test_a_cue_without_any_text_is_omitted_instead_of_becoming_a_marker(self):
        text = captions.export_captions([
            {"start_ms": 0, "end_ms": 1000, "source_text": "", "translated_text": ""},
        ], "vtt", "translated")
        self.assertNotIn(captions.MISSING_TRANSLATION, text)
        self.assertNotIn("-->", text)

    def test_the_style_argument_is_ignored_for_text_formats(self):
        plain = captions.export_captions(SEGMENTS, "vtt", "bilingual")
        styled = captions.export_captions(SEGMENTS, "vtt", "bilingual", style=SETTINGS)
        self.assertEqual(plain, styled)


class StyleSchemaTests(unittest.TestCase):
    """G07: 六組 ASS 參數共用一份經驗證的 schema。"""

    def test_every_group_from_the_plan_has_fields(self):
        groups = {field["group"] for field in captions.CAPTION_STYLE_SCHEMA}
        self.assertEqual(groups, set(captions.CAPTION_STYLE_GROUPS))
        self.assertEqual(
            captions.CAPTION_STYLE_GROUPS,
            ("text", "colour", "outline", "placement", "scale", "advanced"),
        )

    def test_every_field_declares_what_it_feeds(self):
        for field in captions.CAPTION_STYLE_SCHEMA:
            self.assertTrue(field["key"])
            self.assertTrue(field["label"])
            self.assertIn(field["type"], {"int", "bool", "colour", "choice", "text"})
            if field["type"] == "int":
                self.assertLess(field["min"], field["max"])
                self.assertLessEqual(field["min"], field["default"])
                self.assertLessEqual(field["default"], field["max"])
            if field["type"] == "choice":
                self.assertIn(field["default"], [value for value, _ in field["choices"]])

    def test_the_schema_the_page_receives_has_no_server_only_details(self):
        schema = captions.style_schema()
        self.assertEqual(schema["groups"], list(captions.CAPTION_STYLE_GROUPS))
        self.assertNotIn("scale", schema["fields"][0], "the font scale stays on the server")
        self.assertEqual(len(schema["fields"]), len(captions.CAPTION_STYLE_SCHEMA))

    def test_an_empty_style_is_filled_with_the_defaults(self):
        style = captions.clean_caption_style({})
        for field in captions.CAPTION_STYLE_SCHEMA:
            self.assertEqual(style[field["key"]], field["default"])

    def test_every_field_is_bounded_or_coerced(self):
        noisy = {
            "font_family": "  Times   New Roman  ",
            "font_size": "99",
            "bold": "yes",
            "italic": 0,
            "font_color": "not-a-colour",
            "secondary_color": "#0F0",
            "background_opacity": "200",
            "border_style": "GLOW",
            "outline_width": -5,
            "shadow_depth": 99,
            "caption_alignment": "12",
            "margin_l": -1,
            "scale_x": "abc",
            "rotation": "400",
            "style_name": "",
            "encoding": "300",
            "inline_font_scale": "on",
        }
        style = captions.clean_caption_style(noisy)
        self.assertEqual(style["font_family"], "Times New Roman", "a text field is normalised")
        self.assertEqual(style["font_size"], 48)
        self.assertTrue(style["bold"])
        self.assertFalse(style["italic"])
        self.assertEqual(style["font_color"], "#ffffff", "a broken colour falls back")
        self.assertEqual(style["secondary_color"], "#0f0")
        self.assertEqual(style["background_opacity"], 100)
        self.assertEqual(style["border_style"], "box")
        self.assertEqual(style["outline_width"], 0)
        self.assertEqual(style["shadow_depth"], captions.MAX_SHADOW)
        self.assertEqual(style["caption_alignment"], 9)
        self.assertEqual(style["margin_l"], 0)
        self.assertEqual(style["scale_x"], 100)
        self.assertEqual(style["rotation"], 180)
        self.assertEqual(style["style_name"], "Default")
        self.assertEqual(style["encoding"], 255)
        self.assertTrue(style["inline_font_scale"])

    def test_a_name_field_cannot_break_the_style_line(self):
        """A comma would add a column, so the two name fields drop it."""
        style = captions.clean_caption_style({"font_family": "Arial, Bold", "style_name": "My,Style"})
        self.assertEqual(style["font_family"], "Arial Bold")
        self.assertEqual(style["style_name"], "MyStyle")
        style = captions.clean_caption_style({"font_family": "{pos}name", "style_name": "\\N"})
        self.assertEqual(style["font_family"], "posname")
        self.assertEqual(style["style_name"], "N")
        self.assertEqual(captions.clean_caption_style({"font_family": ",,,"})["font_family"], "Arial")
        text = captions.export_ass(SEGMENTS, "bilingual", {"font_family": "Arial, Bold"})
        self.assertEqual(field(text, "Fontname"), "Arial Bold")
        self.assertEqual(len(style_line(text)), 23, "the line still has exactly its own columns")

    def test_the_alignment_sets_the_playback_row(self):
        self.assertEqual(captions.clean_caption_style({"caption_alignment": 1})["position"], "bottom")
        self.assertEqual(captions.clean_caption_style({"caption_alignment": 5})["position"], "middle")
        self.assertEqual(captions.clean_caption_style({"caption_alignment": 9})["position"], "top")

    def test_the_cleaner_falls_back_to_a_legacy_position(self):
        # The stored data is migrated once (see the migration tests); this keeps
        # the cleaner honest if it ever receives a raw legacy mapping.
        style = captions.clean_caption_style({"position": "middle"})
        self.assertEqual(style["caption_alignment"], 5, "the legacy choice must survive")
        self.assertEqual(style["position"], "middle")


class FullAssStyleTests(unittest.TestCase):
    """每一組參數都要真的進入 ASS 樣式列。"""

    def test_the_text_group_reaches_the_columns(self):
        style = captions.ass_style({
            "font_family": "Noto Sans TC", "font_size": 30, "bold": True,
            "italic": True, "underline": True, "strikeout": True,
        })
        self.assertEqual(style["Fontname"], "Noto Sans TC")
        self.assertEqual(style["Fontsize"], 57)
        self.assertEqual(
            (style["Bold"], style["Italic"], style["Underline"], style["StrikeOut"]),
            (-1, -1, -1, -1),
            "ASS writes -1 for an enabled style flag",
        )
        off = captions.ass_style({})
        self.assertEqual((off["Bold"], off["Italic"]), (0, 0))

    def test_the_colour_group_carries_four_colours_and_alpha(self):
        style = captions.ass_style({
            "font_color": "#ff0000", "secondary_color": "#00ff00",
            "outline_color": "#0000ff", "background_color": "#ffffff", "background_opacity": 50,
        })
        self.assertEqual(style["PrimaryColour"], "&H000000FF")
        self.assertEqual(style["SecondaryColour"], "&H0000FF00")
        self.assertEqual(style["OutlineColour"], "&H00FF0000")
        self.assertEqual(style["BackColour"][:4], "&H80", "50% opacity is alpha 128")
        self.assertEqual(style["BackColour"][4:], "FFFFFF")

    def test_the_placement_group_reaches_alignment_and_margins(self):
        style = captions.ass_style({"caption_alignment": 7, "margin_l": 10, "margin_r": 20, "margin_v": 30})
        self.assertEqual(style["Alignment"], 7)
        self.assertEqual((style["MarginL"], style["MarginR"], style["MarginV"]), (10, 20, 30))

    def test_the_scale_group_reaches_its_columns(self):
        style = captions.ass_style({"scale_x": 120, "scale_y": 80, "spacing": 3, "rotation": -15})
        self.assertEqual((style["ScaleX"], style["ScaleY"]), (120, 80))
        self.assertEqual(style["Spacing"], 3)
        self.assertEqual(style["Angle"], -15)

    def test_the_advanced_group_names_the_style_and_encoding(self):
        style = captions.ass_style({"style_name": "My Captions", "encoding": 134})
        self.assertEqual(style["Name"], "My Captions")
        self.assertEqual(style["Encoding"], 134)
        text = captions.export_ass(SEGMENTS, "bilingual", {"style_name": "My Captions", "encoding": 134})
        self.assertEqual(field(text, "Name"), "My Captions")
        self.assertEqual(field(text, "Encoding"), "134")

    def test_inline_font_size_overrides_are_escaped_by_default(self):
        segments = [{"start_ms": 0, "end_ms": 1000, "source_text": r"a{\fs20}b", "translated_text": ""}]
        dialogue = captions.export_ass(segments, "original", {}).splitlines()[-1]
        self.assertIn(r"a\{\fs20\}b", dialogue, "an authored override must not change the look")

    def test_the_switch_lets_an_override_through(self):
        segments = [{"start_ms": 0, "end_ms": 1000, "source_text": r"a{\fs20}b", "translated_text": ""}]
        dialogue = captions.export_ass(segments, "original", {"inline_font_scale": True}).splitlines()[-1]
        self.assertIn(r"a{\fs20}b", dialogue)
        self.assertNotIn(r"\{", dialogue, "the override is live in that mode")

    def test_the_switch_never_touches_the_stored_text(self):
        segments = [{"start_ms": 0, "end_ms": 1000, "source_text": r"a{\fs20}b", "translated_text": ""}]
        captions.export_ass(segments, "original", {"inline_font_scale": True})
        self.assertEqual(segments[0]["source_text"], r"a{\fs20}b")


class CaptionSettingsTests(StoreTestCase):
    """G07: 播放與匯出共用的描邊／陰影設定會被驗證並保存。"""

    def setUp(self):
        super().setUp()
        self.video = store.create_video("影片")

    def test_a_new_video_starts_from_the_shared_defaults(self):
        settings = store.get_video(self.video["id"])["settings"]
        self.assertEqual(settings["border_style"], "box")
        self.assertEqual(settings["outline_width"], captions.DEFAULT_OUTLINE)
        self.assertEqual(settings["shadow_depth"], captions.DEFAULT_SHADOW)

    def test_the_outline_group_round_trips(self):
        saved = store.update_settings(
            self.video["id"], {"border_style": "outline", "outline_width": 4, "shadow_depth": 3},
        )
        self.assertEqual(saved["settings"]["border_style"], "outline")
        self.assertEqual(saved["settings"]["outline_width"], 4)
        self.assertEqual(saved["settings"]["shadow_depth"], 3)

    def test_values_outside_the_range_are_clamped(self):
        saved = store.update_settings(self.video["id"], {"outline_width": 99, "shadow_depth": -2})
        self.assertEqual(saved["settings"]["outline_width"], captions.MAX_OUTLINE)
        self.assertEqual(saved["settings"]["shadow_depth"], 0)
        saved = store.update_settings(self.video["id"], {"outline_width": "wide", "shadow_depth": None})
        self.assertEqual(saved["settings"]["outline_width"], captions.DEFAULT_OUTLINE)
        self.assertEqual(saved["settings"]["shadow_depth"], captions.DEFAULT_SHADOW)

    def test_an_unknown_border_style_falls_back(self):
        saved = store.update_settings(self.video["id"], {"border_style": "neon"})
        self.assertEqual(saved["settings"]["border_style"], "box")

    def test_every_schema_field_round_trips_through_the_store(self):
        wanted = {
            "font_family": "Noto Sans TC", "font_size": 40, "bold": True, "italic": True,
            "underline": True, "strikeout": True, "font_color": "#112233",
            "secondary_color": "#334455", "outline_color": "#556677",
            "background_color": "#778899", "background_opacity": 40,
            "border_style": "outline", "outline_width": 4, "shadow_depth": 3,
            "caption_alignment": 9, "margin_l": 5, "margin_r": 6, "margin_v": 7,
            "scale_x": 150, "scale_y": 50, "spacing": 5, "rotation": -30,
            "style_name": "Lecture", "encoding": 134, "inline_font_scale": True,
        }
        saved = store.update_settings(self.video["id"], wanted)["settings"]
        for key, value in wanted.items():
            self.assertEqual(saved[key], value, key)
        self.assertEqual(saved["position"], "top", "the playback row follows the grid")

    def test_a_new_style_field_cannot_be_filled_beyond_its_bounds(self):
        saved = store.update_settings(self.video["id"], {
            "scale_x": 10_000, "spacing": -900, "margin_v": 5_000, "encoding": 9_000,
            "caption_alignment": 0, "shadow_depth": 900, "font_color": "chartreuse",
        })["settings"]
        self.assertEqual(saved["scale_x"], 200)
        self.assertEqual(saved["spacing"], -20)
        self.assertEqual(saved["margin_v"], 400)
        self.assertEqual(saved["encoding"], 255)
        self.assertEqual(saved["caption_alignment"], 1)
        self.assertEqual(saved["shadow_depth"], captions.MAX_SHADOW)
        self.assertEqual(saved["font_color"], "#ffffff")

    def test_the_saved_style_reaches_the_export(self):
        store.update_settings(self.video["id"], {
            "border_style": "outline", "outline_width": 2, "shadow_depth": 1,
        })
        style = captions.ass_style(store.get_video(self.video["id"])["settings"])
        self.assertEqual(style["BorderStyle"], 1)
        self.assertEqual(style["Outline"], 2)
        self.assertEqual(style["Shadow"], 1)
