"""Guards for the Go video-import guard (PR-10c).

``internal/downloader/testdata/downloader.json`` is generated from
``vidora/downloader.py``, so this module protects two things a green Go suite
alone cannot:

1. The fixture is still reproducible. A change to a message, an address range or
   a redirect rule that is not regenerated fails ``--check`` instead of letting
   the Go importer answer differently from the baseline.
2. The Go tests actually ran. They skip without a Go toolchain, so this module
   reports a skip (never a pass) when Go is missing, matching
   ``tests/test_go_ai3.py``.
"""

import json
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
FIXTURE = ROOT / "internal" / "downloader" / "testdata" / "downloader.json"
EXPORTER = ROOT / "scripts" / "export_downloader.py"
BUILD_TAGS = "sqlite_fts5 sqlite_json1"
SECTIONS = ["addresses", "constants", "limits", "location", "playlists", "thumbnails",
            "validate", "youtube"]


def go_binary():
    found = shutil.which("go")
    if found:
        return found
    for candidate in ("/opt/homebrew/bin/go", "/usr/local/go/bin/go"):
        if Path(candidate).exists():
            return candidate
    return None


def load():
    return json.loads(FIXTURE.read_text(encoding="utf-8"))["downloader"]


class FixtureTest(unittest.TestCase):
    """The generated fixture is present, current and covers every rule."""

    def test_fixtures_match_python(self):
        if not EXPORTER.exists():
            self.fail("scripts/export_downloader.py 不存在；Go 的 PR-10c fixture 無從產生")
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
            "internal/downloader/testdata/downloader.json 與 Python 實作不一致，"
            "請執行 .venv/bin/python scripts/export_downloader.py\n" + result.stdout + result.stderr,
        )

    def test_fixtures_cover_every_section(self):
        self.assertEqual(sorted(load()), SECTIONS)

    def test_constants_pin_the_importer_contract(self):
        constants = load()["constants"]
        self.assertEqual(constants["max_redirects"], 5)
        self.assertEqual(constants["user_agent"], "Vidora/1.0 (+video import)")
        self.assertEqual(constants["redirect_statuses"], [301, 302, 303, 307, 308])
        self.assertIn(".mp4", constants["video_extensions"])
        self.assertIn(".webm", constants["video_extensions"])
        # The three messages are returned to a user verbatim.
        for name in ("blocked_message", "duration_limit_message", "size_limit_message"):
            self.assertTrue(constants[name].endswith("。"), name)


class AddressFixtureTest(unittest.TestCase):
    """The address policy matches CPython's is_global."""

    def setUp(self):
        self.rows = load()["addresses"]

    def test_every_special_range_is_exercised(self):
        self.assertGreaterEqual(len(self.rows), 250)
        public = {row["address"] for row in self.rows if row["public"]}
        private = {row["address"] for row in self.rows if not row["public"]}
        for address in ("93.184.216.34", "1.1.1.1", "2606:4700::1111", "2001:4860:4860::8888"):
            self.assertIn(address, public)
        for address in ("127.0.0.1", "10.0.0.1", "169.254.169.254", "::1", "100.64.0.1"):
            self.assertIn(address, private)

    def test_ipv4_mapped_addresses_take_the_mapped_verdict(self):
        verdicts = {row["address"]: row["public"] for row in self.rows}
        self.assertTrue(verdicts["::ffff:93.184.216.34"])
        self.assertFalse(verdicts["::ffff:127.0.0.1"])


class ValidateFixtureTest(unittest.TestCase):
    """URL validation keeps Python's messages and refusals."""

    def setUp(self):
        self.rows = load()["validate"]

    def outcome(self, raw):
        for row in self.rows:
            if row["url"] == raw:
                return row["outcome"]
        raise AssertionError(f"{raw!r} is not covered by the fixture")

    def test_private_answers_are_blocked(self):
        blocked = "無法匯入本機或內部網路網址。"
        for raw in (
            "http://127.0.0.1/a.mp4",
            "http://[::1]/a.mp4",
            "http://10.0.0.1/a.mp4",
            "http://169.254.169.254/latest/meta-data/",
            "http://2130706433/a.mp4",
            "http://localhost/a.mp4",
            "http://LOCALHOST./a.mp4",
            "http://host.local/a.mp4",
            "http://printer.internal/a.mp4",
        ):
            self.assertEqual(self.outcome(raw)["error"]["message"], blocked, raw)

    def test_mixed_answers_are_blocked(self):
        row = next(row for row in self.rows if row["addresses"] and len(row["addresses"]) > 1)
        self.assertIn("error", row["outcome"])
        self.assertEqual(row["outcome"]["error"]["message"], "無法匯入本機或內部網路網址。")

    def test_dns_failures_are_unreachable_not_blocked(self):
        row = next(row for row in self.rows if row["addresses"] is None and "error" in row["outcome"])
        self.assertEqual(row["outcome"]["error"]["message"], "無法連線到這個影片網址。")

    def test_credentials_and_non_http_are_refused(self):
        # Credential rows keep a masked URL in the fixture so no secret lands in
        # a committed file; they are still checked as scheme refusals.
        for row in self.rows:
            if "******" in row["url"]:
                self.assertIn("error", row["outcome"], row["url"])
                self.assertEqual(
                    row["outcome"]["error"]["message"],
                    "請輸入公開的 HTTP 或 HTTPS 影片網址。",
                    row["url"],
                )
        for raw in ("ftp://example.com/a.mp4", "file:///etc/passwd", "javascript:alert(1)"):
            self.assertEqual(
                self.outcome(raw)["error"]["message"],
                "請輸入公開的 HTTP 或 HTTPS 影片網址。",
            )

    def test_format_and_port_errors_are_distinct(self):
        self.assertEqual(self.outcome("https://example.com:abc/a.mp4")["error"]["message"], "影片網址格式不正確。")
        self.assertEqual(self.outcome("https://example.com:0/a.mp4")["error"]["message"], "影片網址的連接埠不正確。")

    def test_a_public_url_is_normalised(self):
        value = self.outcome("  https://cdn.example.com/a.mp4  ")["value"]
        self.assertTrue(value.startswith("https://cdn.example.com/a.mp4"))


class LocationFixtureTest(unittest.TestCase):
    """Redirect targets are resolved and validated the way urljoin did."""

    def setUp(self):
        self.rows = load()["location"]

    def test_a_missing_target_is_reported(self):
        for row in self.rows:
            if not row["location"]:
                self.assertIn("重新導向缺少目標", row["outcome"]["error"]["message"])

    def test_a_private_redirect_is_blocked(self):
        targets = {
            row["outcome"]["error"]["message"]
            for row in self.rows
            if "error" in row["outcome"] and row["location"]
        }
        self.assertIn("無法匯入本機或內部網路網址。", targets)
        self.assertIn("請輸入公開的 HTTP 或 HTTPS 影片網址。", targets)

    def test_relative_targets_resolve_against_the_current_url(self):
        values = {row["location"]: row["outcome"].get("value") for row in self.rows}
        self.assertEqual(values["../b.mp4"], "https://cdn.example.com/b.mp4")
        self.assertEqual(values["//other.example.com/b.mp4"], "https://other.example.com/b.mp4")
        self.assertEqual(values["   "], "https://cdn.example.com/a.mp4")


class YouTubeFixtureTest(unittest.TestCase):
    """Playlist detection and thumbnail canonicalisation stay restricted."""

    def test_only_youtube_hosts_are_playlists(self):
        for row in load()["youtube"]:
            self.assertIsInstance(row["playlist"], bool)
            if not row["playlist"]:
                continue
            host = row["url"].split("/")[2]
            self.assertTrue(
                host == "youtu.be" or host == "youtube-nocookie.com"
                or host == "youtube.com" or host.endswith(".youtube.com"),
                row["url"],
            )

    def test_single_video_urls_keep_the_id(self):
        singles = [row["single"] for row in load()["youtube"] if row["single"]]
        self.assertTrue(singles)
        for single in singles:
            self.assertTrue(single.startswith("https://www.youtube.com/watch?v="), single)

    def test_thumbnails_stay_on_youtube_image_hosts(self):
        for row in load()["thumbnails"]:
            value = row["outcome"].get("value")
            if not value:
                self.assertIn("error", row["outcome"])
                continue
            host = value.split("/")[2]
            self.assertTrue(host.endswith("ytimg.com") or host.endswith("ggpht.com"), host)
            self.assertTrue(value.startswith("https://"), value)

    def test_the_thumbnail_never_comes_from_an_untrusted_url(self):
        # Only an approved YouTube image host is kept as-is; anything else is
        # rebuilt from the id, so a private or bogus source can never be stored.
        canonical = "https://i.ytimg.com/vi/abcdefghijk/hqdefault.jpg"
        for row in load()["thumbnails"]:
            value = row["outcome"]["value"]
            host = value.split("/")[2]
            self.assertTrue(value.startswith("https://"), value)
            self.assertTrue(host.endswith("ytimg.com") or host.endswith("ggpht.com"), value)
            source_host = (row["value"] or "").split("/")[2] if "//" in (row["value"] or "") else ""
            approved = source_host.endswith("ytimg.com") or source_host.endswith("ggpht.com")
            if not approved:
                self.assertEqual(value, canonical, row["value"])


class LimitFixtureTest(unittest.TestCase):
    """The size and duration filter rejects before anything is downloaded."""

    def test_unknown_values_do_not_reject(self):
        # Missing, negative and unusable values are not a reason to refuse: only
        # a positive number above the limit is.
        values = {json.dumps(row["info"], sort_keys=True): row["outcome"]["value"] for row in load()["limits"]}
        self.assertIsNone(values["{}"])
        self.assertIsNone(values['{"duration": -5, "filesize": -5}'])
        self.assertIsNone(values['{"duration": 99999, "filesize": 1000}'])

    def test_the_limits_are_enforced(self):
        messages = {
            row["outcome"]["value"]
            for row in load()["limits"]
            if "value" in row["outcome"] and row["outcome"]["value"]
        }
        self.assertIn("影片超過匯入上限。", messages)
        self.assertIn("影片片長超過匯入上限。", messages)


class PlaylistFixtureTest(unittest.TestCase):
    """A flat playlist result becomes the preview the API returns."""

    def rows(self):
        return {row["name"]: row for row in load()["playlists"]}

    def test_every_case_is_recorded(self):
        # Each name is a rule the Go builder has to reproduce.
        self.assertEqual(sorted(self.rows()), [
            "availability", "basic", "counts_absent", "counts_below", "counts_negative",
            "counts_none", "counts_text", "counts_truncated", "durations", "empty_entries",
            "entries_none", "missing_entries", "null_entry", "skip_reasons", "titles",
        ])

    def test_positions_are_one_based_and_duplicates_are_skipped(self):
        value = self.rows()["skip_reasons"]["outcome"]["value"]
        self.assertEqual([entry["position"] for entry in value["entries"]], [1])
        self.assertEqual([entry["position"] for entry in value["skipped_entries"]], [2, 3, 4, 5, 6])
        reasons = [entry["reason"] for entry in value["skipped_entries"]]
        self.assertEqual(reasons, [
            "重複的影片，僅保留第一次出現的項目。",
            "YouTube 未提供可匯入的影片識別碼。",
            "YouTube 未提供可匯入的影片識別碼。",
            "私人、已刪除或需要額外授權的影片，無法匯入。",
            "私人、已刪除或需要額外授權的影片，無法匯入。",
        ])

    def test_restricted_availability_is_skipped(self):
        value = self.rows()["availability"]["outcome"]["value"]
        self.assertEqual([entry["id"] for entry in value["entries"]], ["efghijklmno", "fghijklmnop"])
        self.assertEqual(value["skipped_count"], 4)

    def test_titles_are_collapsed_and_capped(self):
        value = self.rows()["titles"]["outcome"]["value"]
        titles = [entry["title"] for entry in value["entries"]]
        self.assertEqual(titles[0], "多個 空白 字元")
        self.assertEqual(len(titles[1]), 160)
        self.assertEqual(len(titles[2]), 160)
        self.assertEqual(titles[3], "YouTube 影片 defghijklmn")
        self.assertEqual(titles[4], "42")

    def test_non_finite_durations_become_unknown(self):
        entries = {entry["id"]: entry["duration_ms"]
                   for entry in self.rows()["durations"]["outcome"]["value"]["entries"]}
        self.assertEqual(entries["abcdefghijk"], 1000)
        self.assertEqual(entries["cdefghijklm"], 12500)
        for unknown in ("bcdefghijkl", "defghijklmn", "efghijklmno", "fghijklmnop", "ghijklmnopq"):
            self.assertIsNone(entries[unknown])

    def test_the_recorded_stdout_uses_python_float_tokens(self):
        # yt-dlp writes NaN and Infinity, which are valid for Python's decoder
        # and invalid JSON for encoding/json. The Go runner rewrites them before
        # decoding, so the fixture has to keep the original tokens.
        recorded = self.rows()["durations"]["stdout"]
        self.assertIn("NaN", recorded)
        self.assertIn("-Infinity", recorded)
        durations = [entry.get("duration") for entry in json.loads(recorded)["entries"]]
        nan = [value for value in durations if isinstance(value, float) and value != value]
        self.assertEqual(len(nan), 1)
        self.assertIn(float("inf"), durations)

    def test_truncation_follows_the_reported_total(self):
        rows = self.rows()
        self.assertEqual(rows["counts_truncated"]["outcome"]["value"]["total_count"], 99)
        self.assertTrue(rows["counts_truncated"]["outcome"]["value"]["truncated"])
        self.assertFalse(rows["counts_below"]["outcome"]["value"]["truncated"])
        self.assertEqual(rows["counts_below"]["outcome"]["value"]["total_count"], 1)
        self.assertEqual(rows["counts_text"]["outcome"]["value"]["total_count"], 7)
        self.assertTrue(rows["counts_text"]["outcome"]["value"]["truncated"])
        self.assertEqual(rows["counts_negative"]["outcome"]["value"]["total_count"], 0)
        self.assertEqual(rows["counts_absent"]["outcome"]["value"]["total_count"], 1)
        self.assertEqual(rows["counts_none"]["outcome"]["value"]["total_count"], 1)

    def test_an_empty_position_is_skipped_not_numbered_away(self):
        value = self.rows()["null_entry"]["outcome"]["value"]
        self.assertEqual(value["entries"][0]["position"], 2)
        self.assertEqual(value["skipped_entries"][0],
                         {"position": 1, "title": "無法提供的影片",
                          "reason": "YouTube 未提供可匯入的影片識別碼。"})

    def test_unusable_results_are_refused(self):
        rows = self.rows()
        self.assertEqual(rows["empty_entries"]["outcome"]["error"]["message"],
                         "播放清單中沒有可匯入的影片。")
        for name in ("entries_none", "missing_entries"):
            self.assertEqual(rows[name]["outcome"]["error"]["message"],
                             "這個網址不是可讀取的 YouTube 播放清單。")


class GoImportRunnerTest(unittest.TestCase):
    """The Go runner keeps every extractor request behind the guard proxy."""

    def test_the_proxy_replaces_the_python_monkey_patch(self):
        # The Go port cannot subclass yt-dlp's request handlers, so the subprocess
        # is pointed at a loopback proxy instead. Both files must agree on that.
        source = (ROOT / "internal" / "downloader" / "ytdlp.go").read_text(encoding="utf-8")
        self.assertIn("--proxy", source)
        self.assertIn("--ignore-config", source)
        proxy = (ROOT / "internal" / "downloader" / "proxy.go").read_text(encoding="utf-8")
        self.assertIn("MethodConnect", proxy)
        self.assertIn("guardedDial", proxy)
        self.assertNotIn("InsecureSkipVerify", proxy)

    def test_the_python_guard_is_still_the_baseline(self):
        source = (ROOT / "vidora" / "downloader.py").read_text(encoding="utf-8")
        self.assertIn("def _guarded_youtube_dl", source)
        self.assertIn("_ValidatingRedirectHandler", source)


class GoDownloaderTest(unittest.TestCase):
    """Run the Go downloader package through the repo toolchain."""

    @classmethod
    def setUpClass(cls):
        cls.go = go_binary()
        if not cls.go:
            raise unittest.SkipTest("go toolchain is not installed")

    def test_go_downloader_package(self):
        result = subprocess.run(
            [self.go, "test", "-tags", BUILD_TAGS, "-count=1", "./internal/downloader/"],
            cwd=ROOT,
            capture_output=True,
            text=True,
            timeout=1800,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)


if __name__ == "__main__":
    unittest.main()
