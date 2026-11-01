"""Guards for the Go text layer of Ask AI (PR-10b).

``internal/ai/testdata/ai.json`` and ``internal/store/testdata/language.json``
are generated from Python, so this module protects two things a green Go suite
alone cannot:

1. The fixtures are still reproducible. A change to the correction rules, the
   context budget, retrieval ranking, the follow-up normaliser or the language
   selection that is not regenerated fails ``--check`` instead of letting the Go
   server answer differently.
2. The Go tests actually ran. They skip without a Go toolchain, so this module
   reports a skip (never a pass) when Go is missing, matching
   ``tests/test_go_store.py`` and ``tests/test_go_media.py``.
"""

import json
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
AI_FIXTURE = ROOT / "internal" / "ai" / "testdata" / "ai.json"
LANGUAGE_FIXTURE = ROOT / "internal" / "store" / "testdata" / "language.json"
EXPORTER = ROOT / "scripts" / "export_ai.py"
BUILD_TAGS = "sqlite_fts5 sqlite_json1"
AI_SECTIONS = ["budget", "corrections", "rag", "suggestions"]
LANGUAGE_SECTIONS = ["catalogue", "constants", "described", "labels", "resolved", "summaries"]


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


class AIFixtureTest(unittest.TestCase):
    """The generated fixtures are present, current and cover every rule."""

    def test_fixtures_match_python(self):
        if not EXPORTER.exists():
            self.fail("scripts/export_ai.py 不存在；Go 的 AI fixture 無從產生")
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
            "internal/ai/testdata/ai.json 或 internal/store/testdata/language.json "
            "與 Python 實作不一致，請執行 .venv/bin/python scripts/export_ai.py\n"
            + result.stdout
            + result.stderr,
        )

    def test_fixtures_cover_every_section(self):
        self.assertEqual(sorted(load(AI_FIXTURE)), AI_SECTIONS)
        self.assertEqual(sorted(load(LANGUAGE_FIXTURE)["language"]), LANGUAGE_SECTIONS)

    def test_corrections_keep_the_field_limits(self):
        corrections = load(AI_FIXTURE)["corrections"]
        # These three numbers are what the admin form validates against; a silent
        # change would reject rules the interface still offers.
        self.assertEqual(
            corrections["constants"],
            {"max_rules": 200, "max_field_length": 120, "max_note_length": 160},
        )
        # Lengths count UTF-16 code units, the way the browser's maxlength does.
        lengths = {case["text"]: case["length"] for case in corrections["field_lengths"]}
        self.assertEqual(lengths["中文"], 2)
        self.assertEqual(lengths["😀"], 2)
        self.assertEqual(lengths["𠀋"], 2)
        self.assertEqual(corrections["clean_many"], 200)
        self.assertIn("超過每個欄位 120 個字元的上限", corrections["clean"]["error"])
        self.assertEqual(corrections["clean_duplicate"][0]["source"], "cat")
        self.assertEqual(corrections["clean_duplicate"][1]["source"], "Cat")

    def test_corrections_are_literal_and_single_pass(self):
        cases = load(AI_FIXTURE)["corrections"]["apply"]
        by_text = {case["text"]: case for case in cases}
        # "concatenate" contains "cat" but not on a word boundary, so it survives,
        # while "cat_1" is a whole word and is replaced.
        case = by_text["cat concatenate cat_1 Cat"]
        self.assertEqual(case["result"], "貓 concatenate cat_1 貓咪")
        self.assertEqual(case["counts"], {"cat": 1, "Cat": 1})
        # Matching is case sensitive, so "Cat" only gets the rule written for it.
        self.assertEqual(case["counts"]["Cat"], 1)
        # The longest source at a position wins instead of stacking.
        self.assertEqual(by_text["台北市與台北"]["result"], "臺北市與臺北")

    def test_budget_constants_pin_the_one_request_limit(self):
        budget = load(AI_FIXTURE)["budget"]
        constants = budget["constants"]
        self.assertEqual(constants["chars_per_token"], 4)
        self.assertEqual(constants["default_budget_tokens"], 8000)
        self.assertEqual(constants["min_useful_tokens"], 200)
        self.assertEqual(
            constants["keep_order"], ["cues", "transcript", "summary", "history", "web"]
        )
        # An empty part costs nothing, and a partial token still costs one.
        estimates = {case["text"]: case["tokens"] for case in budget["estimates"]}
        self.assertEqual(estimates[""], 0)
        self.assertEqual(estimates["abcd"], 1)
        self.assertEqual(estimates["abcde"], 2)
        # A zero budget means "unset", not "no context at all".
        by_env = {case["env"]: case for case in budget["cases"]}
        self.assertEqual(by_env[None]["budget_tokens"], 8000)
        self.assertEqual(by_env["0"]["budget_tokens"], 8000)
        self.assertEqual(by_env["not-a-number"]["budget_tokens"], 8000)
        self.assertEqual(by_env["1234"]["budget_tokens"], 2000)
        self.assertEqual(by_env["1234"]["context_limit"], 500)

    def test_budget_shortens_before_it_skips(self):
        cases = load(AI_FIXTURE)["budget"]["cases"]
        reported = [case for case in cases if case["report"]]
        self.assertTrue(reported)
        for case in reported:
            self.assertTrue(case["report"].startswith("這次送出的內容超過長度上限，"))
            for part in case["dropped"]:
                self.assertIn(part["reason"], ("shortened", "omitted"))
                self.assertEqual(sorted(part), ["part", "reason"])

    def test_retrieval_ranks_ties_by_position(self):
        rag = load(AI_FIXTURE)["rag"]
        self.assertGreaterEqual(len(rag["stop_words"]), 30)
        self.assertEqual(rag["stop_words"], sorted(rag["stop_words"]))
        # A question that matches two segments equally well keeps broadcast order.
        first = rag["retrieved"][0]
        self.assertEqual(first["question"], "what is a GPU?")
        self.assertEqual(first["matches"], ["s5", "s2"])
        # Asking for more results only extends the same ranking.
        ranked = {(case["question"], case["limit"]): case["matches"] for case in rag["retrieved"]}
        self.assertEqual(ranked[("what is a GPU?", 2)], ranked[("what is a GPU?", 6)])
        # A stop-word-only question has no terms left, so it matches nothing.
        self.assertEqual(ranked[("the and for", 6)], [])
        self.assertEqual(rag["timestamps"][0], "00:00:00")
        self.assertEqual(rag["timestamps"][4], "01:01:01")

    def test_nearby_widens_until_the_radius(self):
        cases = load(AI_FIXTURE)["rag"]["nearby"]
        tight = [case for case in cases if case["radius_ms"] == 3000]
        wide = [case for case in cases if case["radius_ms"] == 20000]
        center = next(case for case in tight if case["time_ms"] == 0)
        self.assertEqual(center["matches"], ["s1"])
        wider = next(case for case in wide if case["time_ms"] == 0)
        self.assertEqual(wider["matches"], ["s1", "s2", "s3"])
        # An unparseable moment is an empty answer rather than an error.
        missing = [case for case in cases if case["time_ms"] is None]
        self.assertEqual([case["matches"] for case in missing], [[], []])

    def test_answers_fall_back_to_a_bullet_list(self):
        answers = load(AI_FIXTURE)["rag"]["answers"]
        self.assertEqual(
            answers["empty"], "我在目前匯入的字幕中找不到與這個問題相關的內容。"
        )
        self.assertTrue(answers["generated"].startswith("q|"))
        self.assertTrue(answers["matches"].startswith("根據影片字幕，相關片段如下：\n• ["))

    def test_suggestions_are_capped_and_deduplicated(self):
        suggestions = load(AI_FIXTURE)["suggestions"]
        self.assertIn("只回傳 JSON 物件", suggestions["instructions"])
        # Python's \\W keeps full-width letters, so casefold is the only change.
        self.assertEqual(suggestions["keys_collapse"], "ｇｐｕ是什麼")
        for case in suggestions["normalized"]:
            similar = case["result"]["similar"]
            related = case["result"]["related"]
            self.assertLessEqual(len(similar), 3)
            self.assertLessEqual(len(related), 3)
            for question in similar + related:
                self.assertLessEqual(len(question), 160)
            self.assertFalse(set(similar) & set(related))
        answers = [case["result"][0] for case in suggestions["parsed"]]
        self.assertTrue(all(isinstance(answer, str) for answer in answers))

    def test_language_selection_rejects_what_it_cannot_honour(self):
        language = load(LANGUAGE_FIXTURE)["language"]
        self.assertEqual(
            language["constants"],
            {"modes": ["auto", "fixed", "candidates"], "max_candidates": 4, "default_mode": "auto"},
        )
        self.assertEqual(len(language["catalogue"]), 32)
        self.assertEqual(language["catalogue"][0]["id"], "en")
        errors = [row["outcome"]["error"]["message"] for row in language["resolved"] if "error" in row["outcome"]]
        self.assertIn("指定單一語言時必須選擇一種語言。", errors)
        self.assertIn("候選語言至少需要兩種。", errors)
        self.assertIn("候選語言最多 4 種。", errors)
        self.assertIn("語言清單必須是陣列。", errors)
        # Region variants share one provider code, so the candidate list collapses.
        collapsed = [
            row["outcome"]["value"] for row in language["resolved"]
            if "value" in row["outcome"] and row["outcome"]["value"]["ids"] == ["es-ES", "es-MX"]
        ]
        self.assertEqual(collapsed[0]["candidate_codes"], ["es"])
        # A detected language outside the candidates is reported, not hidden.
        mismatches = [
            row for row in language["described"]
            if row["outcome"].get("value", {}).get("mismatch")
        ]
        self.assertTrue(mismatches)
        self.assertEqual({row["detected"] for row in mismatches}, {"ja"})
        self.assertEqual(
            language["labels"]["for_code"][1], "西班牙文（西班牙）", "a provider code is case-insensitive"
        )


class GoAITest(unittest.TestCase):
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

    def test_go_ai_packages(self):
        self.run_go_test("./internal/ai/", "./internal/corrections/", "./internal/store/")


if __name__ == "__main__":
    unittest.main()
