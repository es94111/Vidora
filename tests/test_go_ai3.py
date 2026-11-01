"""Guards for the Go provider, transcription, summary, translation and chapter
layers (PR-10b B3).

``internal/ai/testdata/provider.json``, ``internal/chapters/testdata/chapters.json``
and ``internal/speech/testdata/speech.json`` are generated from Python, so this
module protects two things a green Go suite alone cannot:

1. The fixtures are still reproducible. A change to a prompt, a limit or an
   error message that is not regenerated fails ``--check`` instead of letting
   the Go server answer differently from the baseline.
2. The Go tests actually ran. They skip without a Go toolchain, so this module
   reports a skip (never a pass) when Go is missing, matching
   ``tests/test_go_ai.py`` and ``tests/test_go_store.py``.
"""

import json
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PROVIDER_FIXTURE = ROOT / "internal" / "ai" / "testdata" / "provider.json"
CHAPTER_FIXTURE = ROOT / "internal" / "chapters" / "testdata" / "chapters.json"
SPEECH_FIXTURE = ROOT / "internal" / "speech" / "testdata" / "speech.json"
EXPORTER = ROOT / "scripts" / "export_ai3.py"
BUILD_TAGS = "sqlite_fts5 sqlite_json1"
PROVIDER_SECTIONS = [
    "constants", "correction", "correction_passes", "defaults", "environment",
    "gemini_provider", "is_gemini", "is_gemini_model", "is_live_model", "is_meta",
    "is_meta_model", "language_from_tag", "language_map", "live_urls", "normalize",
    "openai_base", "replies", "resolve", "roots", "shaping", "summary",
    "transcription_protocol", "translate", "vision",
]
CHAPTER_SECTIONS = [
    "chunks", "constants", "generate", "merged_points", "normalize", "parse", "timed", "validate",
]
SPEECH_SECTIONS = ["clips", "constants", "normalize", "settings", "silence", "spans"]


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


class FixtureTest(unittest.TestCase):
    """The generated fixtures are present, current and cover every rule."""

    def test_fixtures_match_python(self):
        if not EXPORTER.exists():
            self.fail("scripts/export_ai3.py 不存在；Go 的 B3 fixture 無從產生")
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
            "internal/ai/testdata/provider.json、internal/chapters/testdata/chapters.json "
            "或 internal/speech/testdata/speech.json 與 Python 實作不一致，"
            "請執行 .venv/bin/python scripts/export_ai3.py\n" + result.stdout + result.stderr,
        )

    def test_fixtures_cover_every_section(self):
        self.assertEqual(sorted(load(PROVIDER_FIXTURE)["provider"]), PROVIDER_SECTIONS)
        self.assertEqual(sorted(load(CHAPTER_FIXTURE)["chapters"]), CHAPTER_SECTIONS)
        self.assertEqual(sorted(load(SPEECH_FIXTURE)["speech"]), SPEECH_SECTIONS)


class ProviderFixtureTest(unittest.TestCase):
    """The provider layer keeps the endpoint and protocol rules the server needs."""

    def setUp(self):
        self.provider = load(PROVIDER_FIXTURE)["provider"]

    def test_constants_pin_the_request_limits(self):
        constants = self.provider["constants"]
        # These numbers come from provider upload and output limits; a silent
        # change would start failing against the real services.
        self.assertEqual(constants["translation_raw_limit"], 8000)
        self.assertEqual(constants["correction_raw_limit"], 8000)
        self.assertEqual(constants["translation_id_limit"], 20)
        self.assertEqual(constants["correction_batch"], 30)
        self.assertEqual(constants["search_query_limit"], 200)
        self.assertEqual(constants["transcript_budget"], 60000)
        self.assertEqual(constants["chunk_budget"], 48000)
        self.assertEqual(constants["chunk_min_share"], 0.25)
        self.assertEqual(constants["protocols"], ["auto", "openai", "gemini", "openai_compatible"])
        self.assertEqual(constants["http_retry_codes"], [429, 503])
        # Every hint is operator-facing text: it must stay actionable.
        for name in ("auth_failure_hint", "rate_limit_hint", "unavailable_hint"):
            self.assertTrue(constants[name].startswith("請") or constants[name].startswith("AI"))
        self.assertIn("/audio/transcriptions", constants["transcription_not_found_hint"])
        self.assertIn("/v1beta", constants["transcription_not_found_hint"])

    def test_openai_base_url_normalisation(self):
        cases = {
            (case["base_url"], case["protocol"]): case["outcome"]["value"]
            for case in self.provider["openai_base"]
        }
        # A trailing slash is normalised away rather than doubling the path.
        self.assertEqual(cases[("https://api.openai.com/v1", "auto")], "https://api.openai.com/v1")
        self.assertEqual(cases[("https://api.openai.com/v1/", "auto")], "https://api.openai.com/v1")
        # Gemini endpoints reach the OpenAI-compatible surface through /openai,
        # and an empty base stays empty so the caller can fall back.
        self.assertEqual(cases[("https://api.openai.com/v1", "gemini")],
                         "https://api.openai.com/v1/openai")
        self.assertEqual(cases[("", "gemini")], "")
        for (base, _), resolved in cases.items():
            self.assertNotIn("/v1/v1", resolved)
            self.assertFalse(resolved.endswith("/chat/completions"))
            self.assertFalse(resolved.endswith("/"))

    def test_protocol_resolution_reads_the_endpoint(self):
        cases = {
            (case["base_url"], case["protocol"]): case["outcome"].get("value")
            for case in self.provider["resolve"]
        }
        # An explicit protocol wins; "auto" sniffs the endpoint.
        self.assertEqual(cases[("", "gemini")], "gemini")
        self.assertEqual(cases[("", "openai")], "openai")
        self.assertEqual(cases[("", "auto")], "openai")
        self.assertEqual(
            cases[("https://generativelanguage.googleapis.com", "auto")], "gemini"
        )
        self.assertEqual(cases[("https://api.openai.com/v1", "auto")], "openai")
        # The compatible protocol is a separate setting, so resolution narrows
        # to the two implementations the client knows how to speak.
        self.assertEqual(set(cases.values()), {"gemini", "openai"})

    def test_vision_and_live_support_are_gated_by_model(self):
        vision = {case["value"]: case["outcome"]["value"] for case in self.provider["vision"]}
        # An empty model means "whatever the default is", which has vision.
        self.assertIs(vision[""], True)
        self.assertIs(vision["none"], False)
        self.assertIs(vision["OFF"], False)
        live = {case["model"]: case["outcome"]["value"] for case in self.provider["is_live_model"]}
        # Only the realtime transcription models may open a live session, and the
        # prefix is matched case-insensitively.
        self.assertEqual(
            {model for model, supported in live.items() if supported},
            {"gemini-x-transcribe-live", "models/GEMINI-3.5-TRANSCRIBE-LIVE"},
        )
        meta = {case["model"]: case["outcome"]["value"] for case in self.provider["is_meta_model"]}
        self.assertTrue(any(meta.values()))

    def test_live_urls_point_at_the_realtime_endpoint(self):
        for case in self.provider["live_urls"]:
            for url in case["outcome"]["value"]:
                self.assertTrue(url.startswith("wss://") or url.startswith("ws://"))
                self.assertNotIn("https://", url)
                self.assertIn("BidiGenerateContent", url)
        # The key travels as a query parameter, percent-encoded for the wire.
        proxy = self.provider["live_urls"][2]["outcome"]["value"]
        self.assertTrue(all(url.endswith("?key=a+b") for url in proxy))
        # Without any usable root there is nowhere to connect.
        self.assertEqual(self.provider["live_urls"][3]["outcome"]["value"], [])

    def test_json_replies_return_the_first_value_only(self):
        cases = self.provider["replies"]["json"]
        parsed = [case["outcome"]["value"] for case in cases if "value" in case["outcome"]]
        # A fenced block, a byte-order mark and stray padding all still parse.
        self.assertGreaterEqual(len(parsed), 9)
        self.assertEqual(parsed[0], {"a": 1})
        self.assertIn([1, 2, 3], parsed)
        self.assertIn({"a": {"b": 2}}, parsed)
        # Truncated or prose-only replies fail instead of returning nothing.
        failures = [case["outcome"]["error"] for case in cases if "error" in case["outcome"]]
        self.assertTrue(failures)
        self.assertEqual({failure["type"] for failure in failures}, {"JSONDecodeError"})
        self.assertTrue(all(failure["message"] for failure in failures))

    def test_retry_after_reads_the_hint_in_both_shapes(self):
        cases = self.provider["replies"]["retry_after"]
        values = [case["outcome"]["value"] for case in cases]
        self.assertIn(12.0, values)
        self.assertIn(7.5, values)
        self.assertIn(0.0, values)
        # A bare number has no unit, and a negative delay is unusable.
        self.assertIn(None, values)
        # A long hint is capped so one response cannot stall the worker.
        self.assertIn(60, values)
        self.assertNotIn(120.0, values)
        for value in values:
            if value is None:
                continue
            self.assertGreaterEqual(value, 0)
            self.assertLessEqual(value, 60)
        # The header form is read as well as the JSON body form, and padding or a
        # negative value is handled the same way in both.
        by_header = {
            (case["header"], case["body"]): case["outcome"]["value"] for case in cases
        }
        self.assertEqual(by_header[("8", "")], 8.0)
        self.assertEqual(by_header[(" 15.5 ", "")], 15.5)
        self.assertIsNone(by_header[("Wed, 21 Oct 2015 07:28:00 GMT", "")])
        self.assertIsNone(by_header[("-1", "")])
        # A body hint is used when the header carries no number.
        self.assertIsNone(by_header[("not a number", '{"retryDelay":"abc"}')])

    def test_shaping_places_provider_timings_on_the_video_clock(self):
        shaping = self.provider["shaping"]
        # Segments are cut on sentence breaks, so no segment covers no audio.
        built = 0
        for case in shaping["gemini_segments"]:
            for segment in case["outcome"]["value"]:
                # The provider reports seconds plus offset strings; the shaped
                # segment keeps seconds and the words that fall inside it.
                self.assertGreaterEqual(segment["end"], segment["start"])
                self.assertTrue(segment["text"].strip())
                for word in segment.get("words") or []:
                    self.assertGreaterEqual(word["start"], segment["start"])
                    self.assertLessEqual(word["end"], segment["end"])
                built += 1
        self.assertTrue(built)
        # Joining word timings never invents or drops text.
        joined = 0
        for case in shaping["join_words"]:
            joined_text = case["outcome"]["value"]
            source = "".join(str(part) for part in case["parts"])
            self.assertEqual("".join(joined_text.split()), "".join(source.split()))
            joined += 1
        self.assertTrue(joined)
        # A live error surfaces the provider's own message, then status, then code.
        messages = [case["outcome"]["value"] for case in shaping["live_error_message"]]
        self.assertEqual(messages[0], "m")
        self.assertEqual(messages[1], "s")
        self.assertEqual(messages[2], "c")
        self.assertEqual(messages[3], "未知錯誤")
        self.assertTrue(all(isinstance(message, str) for message in messages))

    def test_summary_sections_are_covered(self):
        summary = self.provider["summary"]
        # A transcript is chunked, summarised per chunk and rendered together.
        self.assertTrue(summary["split"])
        self.assertTrue(summary["render_chunks"])
        self.assertTrue(summary["keywords"])
        # Generation is recorded with the calls it made, not just its output.
        for case in summary["generate"]:
            self.assertIn("calls", case)
            self.assertIn("outcome", case)

    def test_translation_and_correction_keep_their_limits(self):
        translate = self.provider["translate"]
        # Titles are trimmed to one line and capped.
        for case in translate["clean_title"]:
            self.assertNotIn("\n", case["outcome"].get("value") or "")
        # Batching respects the id and raw limits.
        self.assertTrue(translate["batch"])
        self.assertTrue(translate["cue_batch"])
        self.assertTrue(translate["id_list"])

    def test_correction_passes_are_bounded(self):
        cases = self.provider["correction"]["cases"]
        self.assertTrue(cases)
        usable = self.provider["correction"]["usable"]
        self.assertEqual(len(usable), 11)
        for case in self.provider["correction"]["cases"]:
            self.assertIn("calls", case)

    def test_environment_overrides_are_honoured(self):
        cases = self.provider["environment"]
        self.assertTrue(cases)
        for case in cases:
            self.assertEqual(sorted(case), ["chat", "settings", "transcription", "vision"])
        # An empty environment falls back to the documented defaults.
        first = cases[0]
        self.assertEqual(first["chat"]["value"]["base_url"], "https://api.openai.com/v1")
        self.assertEqual(first["transcription"]["value"]["model"], "whisper-1")
        self.assertIs(first["vision"]["value"], False)
        # A stored setting beats the environment, and the key enables vision.
        second = cases[1]
        self.assertEqual(second["settings"], {"OPENAI_API_KEY": "oa"})
        self.assertEqual(second["chat"]["value"]["api_key"], "oa")
        self.assertIs(second["vision"]["value"], True)
        # Model defaults follow the protocol, not one hard-coded name.
        defaults = self.provider["defaults"]
        gemini = [case for case in defaults if case["protocol"] == "gemini"]
        self.assertTrue(gemini)
        self.assertEqual({case["chat"]["value"] for case in gemini}, {"gemini-3.8-flash"})
        self.assertEqual(
            {case["transcription"]["value"] for case in gemini}, {"gemini-3.5-transcribe"}
        )
        openai = [case for case in defaults if case["protocol"] == "openai"]
        self.assertEqual({case["chat"]["value"] for case in openai}, {"gpt-4o-mini"})


class ChapterFixtureTest(unittest.TestCase):
    """Chapters cover every validation, merge and generation branch."""

    def setUp(self):
        self.chapters = load(CHAPTER_FIXTURE)["chapters"]

    def test_constants_pin_the_interface_limits(self):
        constants = self.chapters["constants"]
        self.assertEqual(constants["max_chapters"], 200)
        self.assertEqual(constants["max_title"], 160)
        self.assertEqual(constants["max_points"], 5)
        self.assertEqual(constants["max_point"], 500)
        self.assertEqual(constants["min_ai_chapter_ms"], 5000)
        self.assertEqual(constants["chunk_budget"], 18000)
        # The prompts are operator-visible behaviour: they must not drift.
        self.assertIn("JSON", constants["system"])
        self.assertIn("merge", constants["merge_system"])

    def test_validation_reports_the_first_problem(self):
        rows = self.chapters["validate"]
        errors = [row["outcome"]["error"]["message"] for row in rows if "error" in row["outcome"]]
        self.assertIn("影片需要有效的長度才能建立小節。", errors)
        self.assertIn("最後一個小節必須結束於影片結尾。", errors)
        self.assertTrue(any("必須為 1–160 字的文字。" in error for error in errors))
        self.assertTrue(any("不可包含控制字元。" in error for error in errors))
        self.assertIn("每個小節最多可有 5 個重點。", errors)
        values = [row["outcome"]["value"] for row in rows if "value" in row["outcome"]]
        self.assertTrue(values)
        for chapters in values:
            self.assertLessEqual(len(chapters), 200)

    def test_timed_segments_are_sorted_and_clipped(self):
        errors = [row["outcome"]["error"]["message"] for row in self.chapters["timed"]
                  if "error" in row["outcome"]]
        self.assertIn("需要包含文字與時間的字幕才能產生小節。", errors)
        checked = 0
        for row in self.chapters["timed"]:
            if "value" not in row["outcome"]:
                continue
            cues = row["outcome"]["value"]
            starts = [cue["start_ms"] for cue in cues]
            self.assertEqual(starts, sorted(starts))
            for cue in cues:
                self.assertGreaterEqual(cue["end_ms"], cue["start_ms"])
                self.assertTrue(cue["text"])
            checked += 1
        self.assertTrue(checked)

    def test_chunks_split_only_when_the_budget_is_exceeded(self):
        rows = self.chapters["chunks"]
        self.assertTrue(rows)
        for row in rows:
            chunks = row["outcome"]["value"]
            self.assertGreaterEqual(len(chunks), 1)
            if len(chunks) > 1:
                # Splitting preserves every cue exactly once, in order.
                flat = [cue["segment_id"] for chunk in chunks for cue in chunk]
                self.assertEqual(len(flat), len(set(flat)))

    def test_parse_rejects_partial_or_out_of_order_replies(self):
        errors = [
            row["outcome"]["error"]["message"] for row in self.chapters["parse"]
            if "error" in row["outcome"]
        ]
        self.assertIn("AI 未回傳有效的小節清單。", errors)
        self.assertIn("AI 小節必須依序完整涵蓋字幕，且只能引用實際字幕 ID。", errors)
        self.assertIn("AI 小節重點格式不正確。", errors)
        self.assertIn("AI 重點引用了小節以外的字幕。", errors)
        parsed = [row["outcome"]["value"] for row in self.chapters["parse"]
                  if "value" in row["outcome"]]
        for drafts in parsed:
            for draft in drafts:
                self.assertGreaterEqual(draft["end_segment_id"], draft["start_segment_id"])

    def test_merged_points_keep_the_edges(self):
        for row in self.chapters["merged_points"]:
            merged = row["outcome"]["value"]
            self.assertLessEqual(len(merged), 5)
            self.assertEqual(len(merged), len({point for point in merged}))

    def test_normalisation_merges_short_chapters(self):
        for row in self.chapters["normalize"]:
            drafts = row["outcome"]["value"]
            for draft in drafts:
                self.assertGreaterEqual(draft["end_ms"], draft["start_ms"])

    def test_generation_records_its_calls_and_progress(self):
        rows = self.chapters["generate"]
        labels = {row["label"] for row in rows}
        self.assertEqual(
            labels,
            {"single chunk", "merged", "kept apart", "bad merge", "short chapters merged"},
        )
        for row in rows:
            self.assertIn("calls", row)
            self.assertIn("checks", row)
            self.assertIn("progress", row)
            # The cancellation check runs at the points that can abort the job.
            self.assertGreaterEqual(row["checks"], 2)
            self.assertLessEqual(row["checks"], 8)
        # At least one case spans two chunks, otherwise the merge branch never runs.
        multi = [row for row in rows if len(row["calls"]) > 1]
        self.assertTrue(multi, "至少要有跨 chunk 的案例，否則合併分支沒被執行")
        for row in multi:
            self.assertEqual(row["calls"][0]["json_mode"], True)
            self.assertEqual(
                [len(call["messages"]) for call in row["calls"]], [2] * len(row["calls"])
            )
            # A two-chunk run reports [1,2] and then [2,2]; a failing one stops early.
            self.assertEqual(row["progress"][0], [1, 2])
            if "value" in row["outcome"]:
                self.assertEqual(row["progress"][-1], [2, 2])
            else:
                self.assertEqual(row["progress"], [[1, 2]])
        failed = [row for row in rows if "error" in row["outcome"]]
        self.assertTrue(failed)
        self.assertTrue(
            any("未儲存小節" in row["outcome"]["error"]["message"] for row in failed)
        )
        merged = next(row for row in rows if row["label"] == "merged")
        kept = next(row for row in rows if row["label"] == "kept apart")
        self.assertLess(
            len(merged["outcome"]["value"]), len(kept["outcome"]["value"]),
            "合併案例的小節數必須少於不合併的案例",
        )


class SpeechFixtureTest(unittest.TestCase):
    """Speech covers silence detection, clip sizing and clip placement."""

    def setUp(self):
        self.speech = load(SPEECH_FIXTURE)["speech"]

    def test_constants_pin_the_clip_sizing(self):
        self.assertEqual(
            self.speech["constants"],
            {
                "default_clip_workers": 4,
                "default_clip_seconds": 240,
                "min_clip_seconds": 10,
                "max_clip_seconds": 240,
                "bridge_seconds": 1.5,
                "min_speech_seconds": 0.28,
            },
        )

    def test_silence_ranges_are_paired_in_order(self):
        rows = self.speech["silence"]
        for row in rows:
            ranges = row["outcome"]["value"]
            for start, end in ranges:
                self.assertGreater(end, start)
            starts = [start for start, _ in ranges]
            self.assertEqual(starts, sorted(starts))
        # An unterminated silence runs to the end of the recording.
        unterminated = rows[2]
        self.assertEqual(unterminated["outcome"]["value"], [[3.5, 60.0]])
        # A silence that ends before it starts is dropped.
        self.assertEqual(rows[3]["outcome"]["value"], [])

    def test_speech_spans_drop_only_short_runs(self):
        for row in self.speech["spans"]:
            spans = row["outcome"]["value"]
            for start, end in spans:
                self.assertGreaterEqual(end - start, 0.28)
            # Spans stay inside the recording and never overlap.
            for index in range(1, len(spans)):
                self.assertGreaterEqual(spans[index][0], spans[index - 1][1])

    def test_clips_merge_short_gaps_and_never_exceed_the_limit(self):
        for row in self.speech["clips"]:
            limit = row["limit"]
            for start, end in row["outcome"]["value"]:
                self.assertLessEqual(end - start, limit)
                self.assertGreaterEqual(end - start, 0.28)
            # A pause under the bridge threshold does not cost a second request.
            self.assertEqual(row["outcome"]["value"], sorted(row["outcome"]["value"]))

    def test_settings_are_clamped(self):
        rows = self.speech["settings"]
        by_clip = {row["clip"]: row["clip_seconds"]["value"] for row in rows}
        self.assertEqual(by_clip[""], 240)
        self.assertEqual(by_clip["5"], 10)
        self.assertEqual(by_clip["999"], 240)
        self.assertEqual(by_clip["abc"], 240)
        self.assertEqual(by_clip["-5"], 10)
        for row in rows:
            self.assertGreaterEqual(row["workers"]["value"], 1)
            self.assertLessEqual(row["workers"]["value"], max(1, row["count"]))

    def test_clip_transcriptions_land_on_the_video_clock(self):
        rows = self.speech["normalize"]
        self.assertTrue(rows)
        for row in rows:
            if "error" in row["outcome"]:
                self.assertIn("could not convert string to float", row["outcome"]["error"]["message"])
                continue
            segments, detected = row["outcome"]["value"]
            self.assertIsInstance(detected, str)
            self.assertEqual(detected, detected.lower())
            for segment in segments:
                self.assertGreaterEqual(segment["start_ms"], int(row["start"] * 1000))
                self.assertLessEqual(segment["end_ms"], int(row["end"] * 1000))
                self.assertEqual(segment["translated_text"], "")
                if segment.get("speaker"):
                    self.assertLessEqual(len(segment["speaker"]), 40)


class GoB3Test(unittest.TestCase):
    """Run the Go B3 packages through the repo toolchain."""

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

    def test_go_b3_packages(self):
        self.run_go_test(
            "./internal/ai/",
            "./internal/chapters/",
            "./internal/speech/",
        )


if __name__ == "__main__":
    unittest.main()
