"""Exercise the main frontend and the real shared caption engine in Node."""
import copy
import json
import shutil
import subprocess
import unittest
from pathlib import Path

from vidora import captions, server, store
from vidora.subtitle_layout import layout_segment

from .helpers import StoreTestCase

ROOT = Path(__file__).resolve().parent.parent
HARNESS = ROOT / "tests" / "frontend" / "harness.mjs"


class FrontendRuntimeTests(StoreTestCase):
    def test_the_script_runs_against_the_dom_stub(self):
        node = shutil.which("node")
        if not node:
            self.skipTest("node is not installed")
        owner = server.LOCAL_OWNER
        video_id = store.create_video("mixed player layout", owner=owner)["id"]
        store.replace_segments(video_id, [
            {"start_ms": 0, "end_ms": 1000, "source_text": "Real source", "translated_text": "真實譯文"},
            {"start_ms": 1001, "end_ms": 2000, "source_text": "unrelated", "translated_text": "其他"},
        ], owner=owner)
        segments = store.list_segments(video_id, owner=owner)
        cue = layout_segment(segments[0], {"max_width": 2000},
                             source_manual_breaks=[4], translated_manual_breaks=[2]).as_dict()
        fixtures = []
        for shape, canonical in (("standalone", cue), ("collection", {"layouts": [cue]})):
            mixed = copy.deepcopy(canonical)
            mixed["layout"] = {"cue_id": segments[0]["id"],
                               "source_lines": ["FORGED source"], "translated_lines": ["FORGED translation"]}
            saved = store.apply_subtitle_layout(video_id, mixed, owner=owner, deduplicate=False)
            # Also exercise old saved rows whose canonical data has an unvalidated sibling.
            contaminated = copy.deepcopy(saved["layout_json"])
            contaminated["layout"] = mixed["layout"]
            with store.connect() as db:
                db.execute("UPDATE subtitle_layouts SET layout_json = ? WHERE id = ?",
                           (json.dumps(contaminated), saved["id"]))
            old = store.get_subtitle_layout(video_id, saved["id"], owner=owner)
            applied = store.apply_subtitle_layout(video_id, layout_id=saved["id"], owner=owner)
            # Restore the contaminated target directly, not the already-cleaned apply result.
            with store.connect() as db:
                db.execute("UPDATE subtitle_layouts SET layout_json = ? WHERE id = ?",
                           (json.dumps(contaminated), saved["id"]))
            restored = store.restore_subtitle_layout(video_id, layout_id=saved["id"], owner=owner)
            for action, row in (("initial apply", saved), ("old saved row", old),
                                ("saved apply", applied), ("restore", restored)):
                for envelope, layout in (("store", row), ("API", server._layout_api_row(row))):
                    fixtures.append({"label": f"{shape}/{action}/{envelope}", "layout": layout,
                                     "segments": segments, "source_lines": ["Real", " source"],
                                     "translated_lines": ["真實", "譯文"]})
        result = subprocess.run(
            [node, str(HARNESS), "--subtitle-layout-fixtures"], cwd=ROOT, capture_output=True,
            input=json.dumps(fixtures), text=True, encoding="utf-8", timeout=120,
        )
        self.assertEqual(
            result.returncode, 0,
            f"frontend harness failed:\n{result.stdout}\n{result.stderr}",
        )
        self.assertIn("FRONTEND_HARNESS_OK", result.stdout)


class SharedCaptionRuntimeTests(unittest.TestCase):
    def test_shared_engine_controls_fullscreen_and_cleanup(self):
        node = shutil.which("node")
        if not node:
            self.skipTest("node is not installed")
        settings_cases = [
            {}, {"position": "top"}, {"position": "middle", "caption_alignment": ""},
            {"caption_alignment": "7.9", "font_size": "25.9", "spacing": "-2.9"},
            {"font_size": "invalid", "background_opacity": -1, "rotation": 900, "scale_x": 9999},
            {"bold": "yes", "italic": "false", "underline": "ON", "strikeout": 0,
             "inline_font_scale": "true", "border_style": " OUTLINE "},
            {"font_color": " #AbC ", "outline_color": "#ABCDEF", "secondary_color": "invalid",
             "background_color": "red;}@import url(https://invalid)"},
            {"font_family": "  Noto\nSans ,{TC}\\ ", "style_name": " A,{B}\\ ", "encoding": "134"},
            {"font_family": "中文字型" * 30, "style_name": "a" * 100,
             "margin_l": "1e2", "margin_r": -900, "margin_v": "200.5"},
        ]
        fixtures = []
        for settings in settings_cases:
            expected = captions.clean_caption_style(settings)
            expected.pop("position")
            fixtures.append({"settings": settings, "expected": expected})
        result = subprocess.run(
            [node, str(ROOT / "tests" / "frontend" / "captions-harness.mjs")],
            cwd=ROOT, capture_output=True, text=True, encoding="utf-8", timeout=60,
            input=json.dumps({"schema": captions.style_schema(), "normalisationCases": fixtures}),
        )
        self.assertEqual(result.returncode, 0, f"caption harness failed:\n{result.stdout}\n{result.stderr}")
        self.assertIn("CAPTIONS_HARNESS_OK 18", result.stdout)


if __name__ == "__main__":
    unittest.main()
