"""Guards for the Go text layer (PR-10b slice B2).

``internal/textlayout/testdata/layout.json`` and
``internal/segmentation/testdata/segmentation.json`` are generated from Python,
so this module protects two things a green Go suite alone cannot:

1. The fixtures are still reproducible. A change to the layout policy, the
   grapheme splitter, the wrap algorithm or the cue splitter that is not
   regenerated fails ``--check`` instead of letting the Go server lay out
   subtitles differently.
2. The Go tests actually ran. They skip without a Go toolchain, so this module
   reports a skip (never a pass) when Go is missing, matching
   ``tests/test_go_store.py``, ``tests/test_go_media.py`` and
   ``tests/test_go_ai.py``.
"""

import json
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
LAYOUT_FIXTURE = ROOT / "internal" / "textlayout" / "testdata" / "layout.json"
SEGMENTATION_FIXTURE = ROOT / "internal" / "segmentation" / "testdata" / "segmentation.json"
EXPORTER = ROOT / "scripts" / "export_text.py"
UNICODE_TABLES = ROOT / "scripts" / "gen_unicode_tables.py"
BUILD_TAGS = "sqlite_fts5 sqlite_json1"
TEXT_SECTIONS = [
    "constants",
    "graphemes",
    "language_mode",
    "policy",
    "segments",
    "subtitle",
    "text",
    "widths",
    "wrap",
]
SEGMENTATION_SECTIONS = [
    "boundary_ranks",
    "constants",
    "cues",
    "display_width",
    "segments",
    "splits",
]


def go_binary():
    found = shutil.which("go")
    if found:
        return found
    for candidate in ("/opt/homebrew/bin/go", "/usr/local/go/bin/go"):
        if Path(candidate).exists():
            return candidate
    return None


def load(path):
    return json.loads(path.read_text(encoding="utf-8"))


def subtitle_case(kwargs):
    for case in load(LAYOUT_FIXTURE)["subtitle"]:
        if case["kwargs"] == kwargs:
            return case["result"]["value"]
    raise AssertionError(f"fixture has no layout_subtitle case for {kwargs}")


class TextFixtureTest(unittest.TestCase):
    """The generated fixtures are present, current and describe the rules."""

    def test_fixtures_match_python(self):
        if not EXPORTER.exists():
            self.fail("scripts/export_text.py 不存在；Go 的排版 fixture 無從產生")
        result = subprocess.run(
            [sys.executable, str(EXPORTER), "--check"],
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=600,
        )
        self.assertEqual(
            result.returncode,
            0,
            "internal/textlayout/testdata/layout.json 或 "
            "internal/segmentation/testdata/segmentation.json 與 Python 實作不一致，"
            "請執行 .venv/bin/python scripts/export_text.py\n"
            + result.stdout
            + result.stderr,
        )

    def test_unicode_tables_match_python(self):
        # The East Asian Width and combining-class tables are generated from
        # CPython's unicodedata; a stale table makes the Go width maths disagree
        # with the fixtures for characters nobody thought to test.
        result = subprocess.run(
            [sys.executable, str(UNICODE_TABLES), "--check"],
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=600,
        )
        self.assertEqual(
            result.returncode,
            0,
            "internal/textlayout/unicode_tables.go 與 Python 的 unicodedata 不一致，"
            "請執行 .venv/bin/python scripts/gen_unicode_tables.py\n"
            + result.stdout
            + result.stderr,
        )

    def test_fixtures_cover_every_section(self):
        self.assertEqual(sorted(load(LAYOUT_FIXTURE)), TEXT_SECTIONS)
        self.assertEqual(sorted(load(SEGMENTATION_FIXTURE)), SEGMENTATION_SECTIONS)

    def test_default_policy_keeps_the_viewer_defaults(self):
        policy = load(LAYOUT_FIXTURE)["constants"]["default_policy"]
        # These are the numbers the player renders with when a share link has no
        # overrides; a silent change would reflow every existing subtitle.
        self.assertEqual(policy["font_size"], 22.0)
        self.assertEqual(policy["max_width"], 640.0)
        self.assertEqual(policy["max_lines"], 2)
        self.assertEqual(policy["min_duration"], 1.0)
        self.assertEqual(policy["max_duration"], 7.0)
        self.assertEqual(policy["line_spacing"], 0.0)
        self.assertTrue(policy["keep_manual_breaks"])
        self.assertEqual(
            policy["read_speed_limits"], {"en": 20.0, "zh": 12.0, "zh-hant": 12.0}
        )

    def test_policy_aliases_resolve_to_the_same_field(self):
        cases = load(LAYOUT_FIXTURE)["policy"]
        aliased = [case for case in cases if "read_speed" in case["mapping"]]
        self.assertTrue(aliased, "fixture must keep one read_speed alias case")
        mapping = aliased[0]["mapping"]
        value = aliased[0]["result"]["value"]
        self.assertEqual(value["read_speed_limits"], mapping["read_speed"])
        # The alias is only a convenience spelling: the canonical key wins.
        self.assertNotIn("read_speed", value)

    def test_graphemes_keep_marks_and_line_breaks_whole(self):
        clusters = {case["text"]: case for case in load(LAYOUT_FIXTURE)["graphemes"]}
        combined = clusters["a\u0301bc"]
        self.assertEqual(combined["clusters"], ["a\u0301", "b", "c"])
        self.assertEqual(combined["visible"], 3)
        # A combining mark never starts a cluster of its own.
        self.assertEqual(combined["boundaries"], [0, 2, 3, 4])
        windows = clusters["a\r\nb"]
        self.assertEqual(windows["clusters"], ["a", "\r\n", "b"])
        self.assertEqual(windows["boundaries"], [0, 1, 3, 4])
        self.assertEqual(windows["width_em"][1], 0.0)
        # Line breaks are not visible graphemes.
        self.assertEqual(windows["visible"], 2)

    def test_widths_charge_full_width_characters_double(self):
        widths = {case["text"]: case["width"] for case in load(LAYOUT_FIXTURE)["widths"]}
        self.assertEqual(widths["你好世界"], 88.0)
        self.assertEqual(widths["你好世界"], 4 * 22.0)
        # Spacing is paid per grapheme, so the ASCII sentence is wider than 10em.
        self.assertEqual(widths["Hello world"], 127.60000000000001)

    def test_reading_speed_warnings_quote_the_configured_limit(self):
        value = subtitle_case({"start_ms": 1000, "end_ms": 3000})
        warnings = [w for w in value["warnings"] if w["code"] == "reading_speed_exceeded"]
        self.assertEqual(len(warnings), 2, "both the source and translated fields are checked")
        source, translated = warnings
        self.assertEqual(source["language"], "zh")
        self.assertEqual(source["details"]["limit"], 12.0)
        self.assertEqual(source["details"]["speed"], 13.0)
        self.assertIn("approximately 13.00 visible graphemes/second", source["message"])
        self.assertIn("configured limit of 12.00", source["message"])
        self.assertEqual(translated["language"], "en")
        self.assertEqual(translated["details"]["limit"], 20.0)
        self.assertEqual(translated["details"]["speed"], 26.0)

    def test_duration_warnings_keep_their_threshold(self):
        value = subtitle_case({"start_ms": 0, "end_ms": 500})
        short = [w for w in value["warnings"] if w["code"] == "duration_too_short"]
        self.assertEqual(len(short), 1)
        self.assertEqual(short[0]["details"], {"duration_seconds": 0.5, "minimum": 1.0})
        self.assertIn("shorter than the 1.00-second quality-check threshold", short[0]["message"])
        long = subtitle_case({"start_ms": 0, "end_ms": 9000})
        tooLong = [w for w in long["warnings"] if w["code"] == "duration_too_long"]
        self.assertEqual(len(tooLong), 1)
        self.assertEqual(tooLong[0]["details"], {"duration_seconds": 9.0, "maximum": 7.0})

    def test_manual_breaks_report_only_the_language_that_asked(self):
        value = subtitle_case({"start_ms": 0, "end_ms": 4000, "source_manual_breaks": [2]})
        # The untranslated side stays null rather than an empty list, so callers
        # can tell "no manual break" from "manual break at offset 0".
        self.assertEqual(value["manual_breaks"], {"source": [2], "translated": None})
        both = subtitle_case(
            {"start_ms": 0, "end_ms": 4000, "manual_breaks": [2], "translated_manual_breaks": [4]}
        )
        self.assertEqual(both["manual_breaks"], {"source": [2], "translated": [4]})

    def test_language_mode_normalises_what_it_accepts(self):
        modes = {case["mode"]: case["result"]["value"] for case in load(LAYOUT_FIXTURE)["language_mode"]}
        self.assertEqual(modes[" Original "]["mode"], "original")
        self.assertFalse(modes[" Original "]["translated_enabled"])
        # Anything unrecognised falls back to the bilingual default.
        self.assertEqual(modes[""]["mode"], "bilingual")
        self.assertEqual(modes[7]["mode"], "bilingual")
        self.assertEqual(modes["auto"]["mode"], "bilingual")

    def test_segments_accept_the_original_text_alias(self):
        cases = {json.dumps(case["segment"], sort_keys=True): case for case in load(LAYOUT_FIXTURE)["segments"]}
        aliased = cases[json.dumps({"end": 20, "original_text": "你好", "start": 10, "translated_text": "Hello"}, sort_keys=True)]
        value = aliased["result"]["value"]
        self.assertEqual(value["source_text"], "你好")
        self.assertEqual(value["translated_text"], "Hello")
        self.assertEqual((value["start_ms"], value["end_ms"]), (10, 20))
        self.assertTrue(value["content_preserved"])

    def test_wrap_lines_join_with_newlines(self):
        cases = {case["max_width"]: case for case in load(LAYOUT_FIXTURE)["wrap"]}
        wrapped = cases[150]["result"]["value"]
        self.assertEqual(
            wrapped["lines"], ["The quick", "brown fox", "jumps over", "the lazy dog"]
        )
        self.assertEqual(wrapped["text"], "\n".join(wrapped["lines"]))

    def test_display_width_counts_full_width_characters_twice(self):
        widths = {case["text"]: case["width"] for case in load(SEGMENTATION_FIXTURE)["display_width"]}
        self.assertEqual(widths["你好"], 4)
        self.assertEqual(widths["abc"], 3)
        self.assertEqual(widths["你好world"], 9)
        # Ideographic spaces and line breaks are not visible at all.
        self.assertEqual(widths["\u3000"], 0)
        self.assertEqual(widths["x\r\ny"], 2)
        # Emoji count by base cluster, so a skin tone adds nothing.
        self.assertEqual(widths["👍🏽"], 2)

    def test_boundary_ranks_rank_sentences_above_clauses(self):
        ranks = {case["text"]: case["ranks"] for case in load(SEGMENTATION_FIXTURE)["boundary_ranks"]}
        self.assertEqual(ranks["第一句。第二句！"], {"4": 0, "8": 0})
        self.assertEqual(ranks["a,b;c:d"], {"2": 1, "4": 0, "6": 1})
        self.assertEqual(ranks["x y  z"], {"2": 2, "5": 2})
        # A sentence with no punctuation offers no boundary at all.
        self.assertEqual(ranks["沒有標點的句子"], {})
        # "3.14" is a number, not the end of a sentence.
        self.assertEqual(ranks["3.14 是圓周率"], {"5": 2})

    def test_splitter_constants_pin_the_public_defaults(self):
        constants = load(SEGMENTATION_FIXTURE)["constants"]
        self.assertEqual(constants["default_max_seconds"], 7.0)
        self.assertEqual(constants["default_max_width"], 68)
        self.assertEqual(constants["min_piece_ms"], 200)
        self.assertEqual(constants["max_pieces_per_cue"], 200)
        self.assertEqual(
            constants["rank_penalty"], {"0": 0, "1": 18, "2": 26, "3": 40}
        )

    def test_cue_pieces_stay_contiguous_and_drop_the_id(self):
        for case in load(SEGMENTATION_FIXTURE)["cues"]:
            pieces = case["result"]["value"]
            if len(pieces) < 2:
                continue
            cue = case["cue"]
            self.assertEqual(pieces[0]["start_ms"], max(0, cue.get("start_ms") or 0))
            self.assertEqual(pieces[-1]["end_ms"], cue["end_ms"])
            for earlier, later in zip(pieces, pieces[1:]):
                self.assertEqual(earlier["end_ms"], later["start_ms"])
                self.assertGreater(earlier["end_ms"], earlier["start_ms"])
                # Only the first piece keeps the cue id; the rest are new rows.
                self.assertIsNone(later["id"])
            self.assertEqual(pieces[0].get("id"), cue.get("id"))
            # Every piece carries the field even when there are no word timings.
            self.assertTrue(all(isinstance(piece["word_timings"], list) for piece in pieces))

    def test_segment_rows_are_renumbered(self):
        cases = load(SEGMENTATION_FIXTURE)["segments"]
        for case in cases:
            rows = case["result"]["value"]
            self.assertEqual([row["ordinal"] for row in rows], list(range(len(rows))))
        # Splitting one cue keeps its id on the first piece only...
        split = cases[0]["result"]["value"]
        self.assertEqual([row["id"] for row in split], ["a", None])
        # ...while a cue that needs no split keeps the id it came in with.
        kept = cases[2]["result"]["value"]
        self.assertEqual([row["id"] for row in kept], ["a", "b"])
        self.assertEqual(kept[1]["source_text"], "")


class GoTextTest(unittest.TestCase):
    """Run the Go text packages through the repo toolchain."""

    @classmethod
    def setUpClass(cls):
        cls.go = go_binary()
        if not cls.go:
            raise unittest.SkipTest("go toolchain is not installed")

    def run_go_test(self, *packages):
        result = subprocess.run(
            [self.go, "test", "-tags", BUILD_TAGS, "-count=1", *packages],
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=1800,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_go_text_packages(self):
        self.run_go_test("./internal/textlayout/", "./internal/segmentation/")


if __name__ == "__main__":
    unittest.main()
