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
        self.assertIn("second line", translated, "a missing translation falls back to the original")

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

    def test_translated_only_falls_back_to_the_original(self):
        text = captions.export_captions(SEGMENTS, "vtt", "translated")
        self.assertIn("second line", text)
        self.assertEqual(text.count("-->"), len(SEGMENTS))

    def test_the_style_argument_is_ignored_for_text_formats(self):
        plain = captions.export_captions(SEGMENTS, "vtt", "bilingual")
        styled = captions.export_captions(SEGMENTS, "vtt", "bilingual", style=SETTINGS)
        self.assertEqual(plain, styled)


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

    def test_the_saved_style_reaches_the_export(self):
        store.update_settings(self.video["id"], {
            "border_style": "outline", "outline_width": 2, "shadow_depth": 1,
        })
        style = captions.ass_style(store.get_video(self.video["id"])["settings"])
        self.assertEqual(style["BorderStyle"], 1)
        self.assertEqual(style["Outline"], 2)
        self.assertEqual(style["Shadow"], 1)
