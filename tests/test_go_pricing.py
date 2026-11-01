"""Cross-language guards for the pricing catalog and quality report (PR-11b).

The Go port reads the same encrypted database the Python server wrote, so a
green ``go test`` against Go-built fixtures cannot prove the two agree. This
module:

1. checks the generated fixtures are still reproducible from Python
   (``export_pricing.py --check``, ``export_quality.py --check`` and
   ``gen_fold_table.py --check``);
2. runs the Go suites for both packages;
3. writes a catalog with ``vidora.pricing_catalog`` and compares the Go
   service's status, lookup and list results against Python's on the same
   database.
"""

import json
import os
import shutil
import subprocess
import sys
import unittest
from pathlib import Path
from unittest import mock

from vidora import admin, pricing_catalog, store
from tests.helpers import StoreTestCase

ROOT = Path(__file__).resolve().parent.parent
PRICING_FIXTURE = ROOT / "internal" / "pricing" / "testdata" / "pricing.json"
QUALITY_FIXTURE = ROOT / "internal" / "quality" / "testdata" / "quality.json"
EXPORTERS = (
    ROOT / "scripts" / "export_pricing.py",
    ROOT / "scripts" / "export_quality.py",
    ROOT / "scripts" / "gen_fold_table.py",
)
BUILD_TAGS = "sqlite_fts5 sqlite_json1"
SOURCE_URL = "https://prices.example.test/v1/catalog.json"
SYNC_HOURS = 6
CHECKED_AT = "2020-01-01T00:00:00+00:00"
UPDATED_AT = "2026-02-01T00:00:00.000000+00:00"

CATALOG = (
    # model, deployment, key, input, cached, output, batch
    ("gpt-5.4", "acme", None, "2.500000", "0.250000", "15.000000", None),
    # The parenthesised effort is stripped from the key, so name the row explicitly.
    ("gpt-5.4 (high)", "acme", "gpt-5-4-high", "5.000000", None, "22.500000", None),
    ("gemini-3.5-transcribe", "Google", "google-gemini-3-5-transcribe",
     "0.600000", None, "1.200000", "1.000000"),
    ("100% model", "acme_west\\primary", None, "1.000000", None, "2.000000", None),
    ("anthropic/claude-sonnet-4-5", "Anthropic", None, "3.000000", "0.300000", "15.000000", None),
)

LOOKUPS = (
    "gpt-5.4",
    "GPT-5.4 (High)",
    "gpt-5.4-high",
    "gpt-5.4-low",
    "gemini-3.5-transcribe",
    "GEMINI-3.5-TRANSCRIBE",
    "100% model",
    "unknown-model",
    "",
)

FILTERS = (
    {},
    {"limit": 2},
    {"offset": 1, "limit": 2},
    {"offset": "1", "limit": "2"},
    {"q": "GPT"},
    {"q": "  acme  "},
    {"q": "google"},
    {"q": "%"},
    {"q": "_"},
    {"q": "\\"},
    {"limit": 0},
    {"offset": -1},
    {"q": "a" * 161},
    {"q": "bad\x07query"},
)


def go_binary():
    found = shutil.which("go")
    if found:
        return found
    for candidate in ("/opt/homebrew/bin/go", "/usr/local/go/bin/go"):
        if Path(candidate).exists():
            return candidate
    return None


def go_test(packages, test_name=None, env=None, timeout=900):
    """Runs a Go test package with the SQLite build tags and returns the process."""
    go = go_binary()
    if go is None:
        raise unittest.SkipTest("Go toolchain is not installed")
    environment = dict(os.environ)
    environment["PATH"] = "/opt/homebrew/bin:/usr/local/bin:" + environment.get("PATH", "/usr/bin:/bin")
    if env:
        environment.update(env)
    command = [go, "test", "-tags", BUILD_TAGS, "-count=1"]
    if test_name:
        command.extend(["-run", test_name])
    command.extend(["-v", *packages])
    return subprocess.run(
        command, cwd=ROOT, capture_output=True, text=True, timeout=timeout, env=environment,
    )


def dump_json(value):
    """Round-trips a value through JSON so Python rows and Go output match."""
    return json.loads(json.dumps(value, ensure_ascii=False, default=dict))


class PricingFixtureTest(unittest.TestCase):
    """The generated fixtures are current."""

    def test_fixtures_match_python(self):
        for exporter in EXPORTERS:
            with self.subTest(exporter=exporter.name):
                if not exporter.exists():
                    self.fail(f"{exporter.relative_to(ROOT)} 不存在；Go 的 PR-11b fixture 無從產生")
                result = subprocess.run(
                    [sys.executable, str(exporter), "--check"],
                    cwd=ROOT, capture_output=True, text=True, timeout=300,
                )
                self.assertEqual(
                    result.returncode, 0,
                    f"{exporter.name} --check 失敗：{result.stdout}{result.stderr}",
                )

    def test_fixtures_exist(self):
        for fixture in (PRICING_FIXTURE, QUALITY_FIXTURE):
            with self.subTest(fixture=fixture.name):
                self.assertTrue(fixture.exists())
                self.assertIsInstance(json.loads(fixture.read_text(encoding="utf-8")), dict)


class PricingGoSuiteTest(unittest.TestCase):
    """Both Go packages pass under the build tags the server uses."""

    def test_go_suites_pass(self):
        result = go_test(["./internal/pricing/", "./internal/quality/"])
        self.assertNotIn("--- FAIL", result.stdout + result.stderr)
        self.assertEqual(result.returncode, 0, result.stdout[-4000:] + result.stderr[-4000:])


class PricingCrossLanguageTest(StoreTestCase):
    """Python and Go report the same thing for one catalog."""

    def setUp(self):
        super().setUp()
        env = mock.patch.dict(
            os.environ,
            {"VIDORA_PRICING_URL": SOURCE_URL, "VIDORA_PRICING_SYNC_HOURS": str(SYNC_HOURS)},
        )
        env.start()
        self.addCleanup(env.stop)
        with store.connect() as db:
            pricing_catalog.install_schema(db)
            for model, deployment, key, input_price, cached, output, batch in CATALOG:
                db.execute(
                    "INSERT INTO ai_pricing_catalog(model_key, model, deployment, "
                    "input_usd_per_million, cached_input_usd_per_million, output_usd_per_million, "
                    "batch_usd_per_million, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
                    (key or pricing_catalog.model_key(model), model, deployment, input_price,
                     cached, output, batch, UPDATED_AT),
                )
            pricing_catalog._save_state(
                db, SOURCE_URL, CHECKED_AT, status="ok", fetched_at=CHECKED_AT, etag='"abc"',
                last_modified=None, error=None, row_count=len(CATALOG),
            )

    def cases(self):
        return {"lookups": list(LOOKUPS), "filters": list(FILTERS)}

    def go_dump(self):
        output = self.data_dir / "go-pricing.json"
        cases_path = self.data_dir / "pricing-cases.json"
        cases_path.write_text(json.dumps(self.cases(), ensure_ascii=False), encoding="utf-8")
        result = go_test(
            ["./internal/pricing/"],
            test_name="TestCrossLanguageDump",
            env={
                "VIDORA_PRICING_DB": str(store.DB_PATH),
                "VIDORA_PRICING_DB_KEY": "17" * 32,
                "VIDORA_PRICING_CASES": str(cases_path),
                "VIDORA_PRICING_OUT": str(output),
            },
        )
        self.assertNotIn("--- FAIL", result.stdout + result.stderr)
        self.assertEqual(result.returncode, 0, result.stdout[-4000:] + result.stderr[-4000:])
        return json.loads(output.read_text(encoding="utf-8"))

    def python_dump(self):
        with store.connect() as db:
            lookups = [
                {"model": model, "result": dump_json(pricing_catalog.lookup(db, model))}
                for model in LOOKUPS
            ]
        lists = []
        for filters in FILTERS:
            entry = {"filters": filters}
            try:
                entry["result"] = dump_json(pricing_catalog.list_catalog(filters))
            except admin.AdminError as error:
                entry["error"] = str(error)
            lists.append(entry)
        try:
            url = pricing_catalog.source_url()
        except admin.AdminError:
            url = pricing_catalog.DEFAULT_SOURCE_URL
        return {
            "source_url": url,
            "hours": pricing_catalog.sync_hours(),
            "status": dump_json(pricing_catalog.status()),
            "lookups": lookups,
            "lists": lists,
        }

    def test_go_matches_python(self):
        want = self.python_dump()
        got = self.go_dump()
        self.assertEqual(got["source_url"], want["source_url"])
        self.assertEqual(got["hours"], want["hours"])
        self.assertEqual(got["status"], want["status"])
        for index, (go_item, python_item) in enumerate(zip(got["lookups"], want["lookups"])):
            with self.subTest(lookup=LOOKUPS[index]):
                self.assertEqual(go_item, python_item)
        for index, (go_item, python_item) in enumerate(zip(got["lists"], want["lists"])):
            with self.subTest(filters=FILTERS[index]):
                self.assertEqual(go_item, python_item)

    def test_stale_status_agrees(self):
        """checked_at is old enough that both sides call the catalog stale."""
        self.assertTrue(self.python_dump()["status"]["stale"])
        self.assertTrue(self.go_dump()["status"]["stale"])


class PricingInvalidSourceTest(StoreTestCase):
    """An unusable source URL is reported identically, without a state row."""

    def setUp(self):
        super().setUp()
        env = mock.patch.dict(
            os.environ,
            {"VIDORA_PRICING_URL": "ftp://prices.example.test/catalog.json",
             "VIDORA_PRICING_SYNC_HOURS": "0"},
        )
        env.start()
        self.addCleanup(env.stop)
        with store.connect() as db:
            pricing_catalog.install_schema(db)

    def test_go_matches_python(self):
        cases_path = self.data_dir / "pricing-cases.json"
        cases_path.write_text(json.dumps({"lookups": [], "filters": [{}]}), encoding="utf-8")
        output = self.data_dir / "go-pricing.json"
        result = go_test(
            ["./internal/pricing/"],
            test_name="TestCrossLanguageDump",
            env={
                "VIDORA_PRICING_DB": str(store.DB_PATH),
                "VIDORA_PRICING_DB_KEY": "17" * 32,
                "VIDORA_PRICING_CASES": str(cases_path),
                "VIDORA_PRICING_OUT": str(output),
            },
        )
        self.assertNotIn("--- FAIL", result.stdout + result.stderr)
        self.assertEqual(result.returncode, 0, result.stdout[-4000:] + result.stderr[-4000:])
        got = json.loads(output.read_text(encoding="utf-8"))
        want = dump_json(pricing_catalog.status())
        self.assertEqual(got["status"], want)
        self.assertEqual(want["status"], "error")
        self.assertIn("VIDORA_PRICING_URL", want["error"])
        self.assertEqual(got["lists"], [{"filters": {}, "result": dump_json(
            pricing_catalog.list_catalog({}))}])


if __name__ == "__main__":
    unittest.main()
