"""Guards for the Go media layer (PR-09).

``internal/media/testdata/media.json`` is generated from Python, so this module
protects two things that a green Go suite alone cannot:

1. The fixture is still reproducible. A change to content-type guessing, range
   handling, cache identity or upload accounting that is not regenerated fails
   ``--check`` instead of letting the Go server answer differently.
2. The Go tests actually ran. They skip without a Go toolchain, so this module
   reports a skip (never a pass) when Go is missing, matching
   ``tests/test_go_store.py`` and ``tests/test_go_sharing.py``.
"""

import json
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
FIXTURE = ROOT / "internal" / "media" / "testdata" / "media.json"
EXPORTER = ROOT / "scripts" / "export_media.py"
BUILD_TAGS = "sqlite_fts5 sqlite_json1"
SECTIONS = ["constants", "content_types", "derived", "ranges", "upload_ids", "uploads"]


def go_binary():
    found = shutil.which("go")
    if found:
        return found
    for candidate in ("/opt/homebrew/bin/go", "/usr/local/go/bin/go"):
        if Path(candidate).exists():
            return candidate
    return None


def load_fixture():
    return json.loads(FIXTURE.read_text(encoding="utf-8"))


class MediaFixtureTest(unittest.TestCase):
    """The generated fixture is present, current and covers every rule."""

    def test_fixture_matches_python(self):
        if not EXPORTER.exists():
            self.fail("scripts/export_media.py 不存在；Go 的媒體 fixture 無從產生")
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
            "internal/media/testdata/media.json 與 Python 實作不一致，"
            "請執行 .venv/bin/python scripts/export_media.py\n"
            + result.stdout
            + result.stderr,
        )

    def test_fixture_covers_every_section(self):
        fixture = load_fixture()
        self.assertEqual(sorted(fixture), SECTIONS)
        self.assertGreaterEqual(len(fixture["content_types"]), 30)
        self.assertGreaterEqual(len(fixture["derived"]), 8)
        self.assertGreaterEqual(len(fixture["ranges"]), 30)
        self.assertGreaterEqual(len(fixture["upload_ids"]), 8)
        self.assertEqual(len(fixture["uploads"]), 6)

    def test_frozen_constants_match_the_contract(self):
        constants = load_fixture()["constants"]
        # A silent change here would alter what every viewer can stream or how
        # much disk an outstanding upload may claim.
        self.assertEqual(constants["playback_profile"], "vp9-opus-720p30-v1")
        self.assertEqual(constants["playback_mime_type"], 'video/webm; codecs="vp9, opus"')
        self.assertEqual(constants["playback_cache_bytes"], 10 * 1024 ** 3)
        self.assertEqual(constants["storyboard_profile"], "hover-storyboard-v1")
        self.assertEqual((constants["storyboard_columns"], constants["storyboard_rows"]), (10, 10))
        self.assertEqual(constants["storyboard_frames"], 100)
        self.assertEqual((constants["storyboard_tile_width"], constants["storyboard_tile_height"]), (160, 90))
        self.assertEqual(constants["upload_session_pattern"], "^[A-Za-z0-9_-]{16,64}$")
        self.assertEqual(constants["upload_max_total_bytes"], 16 * 1024 ** 3)
        self.assertEqual(constants["upload_max_owner_sessions"], 2)

    def test_content_types_pin_the_platform_table(self):
        """mimetypes and Go's mime package disagree, so both are pinned."""
        table = {case["filename"]: case["type"] for case in load_fixture()["content_types"]}
        # ".ass" is an Apple audio container in this table, not a subtitle file:
        # the Go port has to reproduce the surprise rather than "fix" it.
        self.assertEqual(table["clip.ass"], "audio/aac")
        self.assertEqual(table["clip.m4a"], "audio/mp4a-latm")
        self.assertEqual(table["clip.mp4"], "video/mp4")
        self.assertEqual(table["clip.webm"], "video/webm")
        self.assertEqual(table["clip.srt"], "application/x-subrip")
        self.assertEqual(table["clip.vtt"], "text/vtt")
        # Case folding and unknown extensions fall back to the octet stream.
        self.assertEqual(table["clip.MP4"], "video/mp4")
        self.assertEqual(table["clip.gifv"], "application/octet-stream")
        self.assertEqual(table["clip.srt.bak"], "application/octet-stream")
        self.assertEqual(table["clip"], "application/octet-stream")

    def test_derived_ids_differ_per_profile_and_revision(self):
        cases = load_fixture()["derived"]
        by_profile = {}
        for case in cases:
            self.assertEqual(len(case["source_id"]), 64, case)
            by_profile.setdefault(case["profile"], set()).add(case["source_id"])
        self.assertEqual(len(by_profile), 2)
        # Revisions must produce distinct objects, otherwise a re-encode would
        # serve the previous WebM to a viewer who already saw it.
        revisions = {
            case["source_id"] for case in cases
            if case["profile"] == "vp9-opus-720p30-v1" and case["namespace"] == "local:/srv/vidora/media"
        }
        self.assertEqual(len(revisions), 3)

    def test_range_responses_cover_the_satisfiable_matrix(self):
        cases = {case["name"]: case for case in load_fixture()["ranges"]}
        self.assertEqual(cases["media:whole"]["status"], 200)
        self.assertEqual(cases["media:middle"]["headers"]["Content-Range"], "bytes 2-6/10")
        self.assertEqual(cases["media:middle"]["body"], "23456")
        self.assertEqual(cases["media:suffix"]["body"], "6789")
        self.assertEqual(cases["media:suffix_too_long"]["body"], "0123456789")
        # An end past the object is clamped instead of rejected.
        self.assertEqual(cases["media:clamped_end"]["headers"]["Content-Range"], "bytes 0-9/10")
        for name in ("start_beyond_size", "reversed", "empty_suffix", "two_ranges"):
            case = cases[f"media:{name}"]
            self.assertEqual(case["status"], 416, name)
            self.assertEqual(case["headers"]["Content-Range"], "bytes */10", name)
            self.assertEqual(case["headers"]["Content-Length"], "0", name)
        # A request without a Range header is a 200, not a 206 with the full body.
        self.assertNotIn("Content-Range", cases["media:blank"]["headers"])
        self.assertEqual(cases["media:head"]["body"], "")

    def test_downloads_are_attachments_and_streams_are_not(self):
        cases = {case["name"]: case for case in load_fixture()["ranges"]}
        disposition = cases["download:whole"]["headers"]["Content-Disposition"]
        self.assertTrue(disposition.startswith("attachment; filename*=UTF-8''"), disposition)
        self.assertNotIn("Content-Disposition", cases["media:whole"]["headers"])
        for name in ("media:whole", "download:whole"):
            self.assertEqual(cases[name]["headers"]["Accept-Ranges"], "bytes")

    def test_upload_cases_report_the_python_messages(self):
        cases = {case["name"]: case for case in load_fixture()["uploads"]}
        self.assertEqual(cases["empty"]["status"], 400)
        self.assertEqual(cases["empty"]["message"], "影片檔案是空的。")
        self.assertEqual(cases["first"]["status"], 0)
        self.assertEqual(cases["first"]["upload_id_length"], 32)
        self.assertTrue(cases["replace"]["replaced_temp_removed"])
        self.assertTrue(cases["replace"]["new_id"])
        self.assertEqual(cases["replace"]["active_sessions"], 1)
        self.assertEqual(cases["owner_cap"]["status"], 409)
        self.assertEqual(cases["owner_cap"]["message"], "已有其他上傳正在進行，請先完成或取消。")
        self.assertEqual(cases["global_cap"]["status"], 503)
        # The budget counts declared sizes, not the bytes still outstanding.
        self.assertEqual(cases["total_bytes"]["status"], 507)
        self.assertEqual(cases["total_bytes"]["message"], "上傳暫存空間已滿，請稍後再試。")


class GoMediaTest(unittest.TestCase):
    """Run the Go media package through the repo toolchain."""

    @classmethod
    def setUpClass(cls):
        cls.go = go_binary()
        if not cls.go:
            raise unittest.SkipTest("go toolchain is not installed")

    def run_go_test(self, packages):
        result = subprocess.run(
            [self.go, "test", "-tags", BUILD_TAGS, "-count=1", packages],
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=1800,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_go_media_package(self):
        self.run_go_test("./internal/media/")

    def test_go_packages_build(self):
        result = subprocess.run(
            [self.go, "vet", "-tags", BUILD_TAGS, "./..."],
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=1800,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)


if __name__ == "__main__":
    unittest.main()
