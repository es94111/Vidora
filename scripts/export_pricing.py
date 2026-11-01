#!/usr/bin/env python3
"""Export the price catalog's expected values for the Go port.

`internal/pricing` reimplements `vidora/pricing_catalog.py`, whose whole point is
agreeing with the Python service about *which* price a model resolves to. The
vectors below therefore come from the real Python implementation:

  * model keys, including full-width, ligature and effort-suffixed names;
  * rounding, which is Decimal quantize with ROUND_HALF_EVEN, not float math;
  * the payload validation messages an operator sees verbatim;
  * the catalog rows `parse`, `lookup`, `status` and `list_catalog` return.

    .venv/bin/python scripts/export_pricing.py           # write
    .venv/bin/python scripts/export_pricing.py --check    # fail if stale
"""

from __future__ import annotations

import argparse
import json
import os
import sys
import tempfile
from datetime import datetime, timedelta, timezone
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))
os.environ["VIDORA_DATA_DIR"] = tempfile.mkdtemp(prefix="vidora-pricing-fixture-")
os.environ.pop("VIDORA_PRICING_URL", None)
os.environ.pop("VIDORA_PRICING_SYNC_HOURS", None)
os.environ["VIDORA_DATABASE_KEY"] = "11" * 32

from vidora import admin, pricing_catalog, store  # noqa: E402

OUTPUT = ROOT / "internal" / "pricing" / "testdata" / "pricing.json"

MODEL_KEYS = [
    "GPT-5.4",
    "gpt-5.4",
    "google/gemini-3.5-transcribe",
    "deepseek-ai/DeepSeek-V3",
    "claude-sonnet-4-5 (high)",
    "claude-sonnet-4-5 (extra-high)",
    "gemini-3.8-flash-high",
    "gemini-3.8-flash-thinking",
    "o3 (<128k)",
    "o3 ( > 32.5k )",
    "Llama 3.1 8B ( < 128k )",
    "  GPT-5.4  ",
    "gpt_5.4",
    "gpt:5.4",
    "gpt..5.4",
    "GPT 5.4",
    "Ｔｅｘｔ－Ｍｏｄｅｌ",
    "ﬁle-model",
    "café/mocha",
    "μ-model²",
    "a/b/c",
    "/leading",
    "trailing/",
    "／fullwidth-solidus",
    "---leading-dashes",
    "UPPER--CASE",
    "a" * 200,
    "model\u00a0name",
    "モ デ ル",
    "",
    "   ",
]
NON_STRING_KEYS = [None]

PRICE_CASES = [
    ["0.000001", "輸入價格"],
    ["0.0000001", "輸入價格"],
    [0, "輸入價格"],
    [0.0000001, "輸入價格"],
    ["1.2345675", "輸入價格"],
    ["1.2345665", "輸入價格"],
    ["1.2345674", "輸入價格"],
    ["1000000000", "輸入價格"],
    ["1000000000.000001", "輸入價格"],
    ["-1", "輸入價格"],
    ["1e-7", "輸入價格"],
    ["1e-6", "輸入價格"],
    ["1E+2", "輸入價格"],
    ["0.100000", "輸入價格"],
    [" 2.5 ", "輸入價格"],
    ["", "輸入價格"],
    ["abc", "輸入價格"],
    [True, "輸入價格"],
    [None, "輸入價格"],
    [2.5, "輸入價格"],
    [1e-07, "輸入價格"],
    ["1_000", "輸入價格"],
    ["NaN", "輸入價格"],
    ["Infinity", "輸入價格"],
    ["+3.5", "輸入價格"],
    [".5", "輸入價格"],
    ["5.", "輸入價格"],
]

LABEL_CASES = [
    ["gpt-5.4", "模型 ID", 160, True],
    ["", "模型 ID", 160, True],
    ["   ", "模型 ID", 160, True],
    ["  padded  ", "模型 ID", 160, True],
    ["bad\x07name", "模型 ID", 160, True],
    ["a" * 160, "模型 ID", 160, True],
    ["a" * 161, "模型 ID", 160, True],
    [None, "模型 ID", 160, True],
    [5, "模型 ID", 160, True],
    ["", "供應商 ID", 160, False],
]


def provider(provider_id, name, models):
    return {"id": provider_id, "name": name, "models": models}


def model(model_id, name, cost):
    entry = {"id": model_id, "name": name}
    if cost is not None:
        entry["cost"] = cost
    return entry


def catalog_payload():
    models = {}
    for index in range(12):
        models[f"model-{index}"] = model(
            f"model-{index}", f"Model {index}", {"input": 0.5 + index, "output": 1.5 + index}
        )
    return {
        "providers": {
            "openai": provider("openai", "OpenAI", models),
            "gateway": provider(
                "openrouter",
                "OpenRouter",
                {
                    "model-0": model("model-0", "Model 0 (>=200k)", {"input": 9, "output": 9, "cache_read": 1}),
                    "namespaced": model("google/gemini-3.5-transcribe", "Gemini 3.5 Transcribe",
                                        {"input": 0.1, "output": 0.2, "cache_read": 0.01}),
                },
            ),
        }
    }


def parse_section():
    base = catalog_payload()
    cases = []

    def add(name, payload):
        text = payload if isinstance(payload, str) else json.dumps(payload, ensure_ascii=False)
        try:
            rows = pricing_catalog.parse(text)
            cases.append({"name": name, "payload": text, "rows": rows, "error": None})
        except admin.AdminError as error:
            cases.append({"name": name, "payload": text, "rows": None, "error": str(error)})

    add("wrapped", base)
    add("bare", base["providers"])
    add("empty-string", "")
    add("not-json", "{")
    add("list-root", "[]")
    add("empty-object", {})
    add("empty-providers", {"providers": {}})
    add("provider-not-object", {"providers": {"a": 1}})
    add("models-not-object", {"providers": {"a": {"id": "a", "name": "A", "models": []}}})
    add("model-not-object", {"providers": {"a": {"id": "a", "name": "A", "models": {"m": 1}}}})
    add(
        "cost-missing",
        {"providers": {
            "a": {"id": "a", "name": "A", "models": {
                f"m{index}": model(f"m{index}", f"M{index}", {"input": 1})
                for index in range(25)
            }},
        }},
    )
    add(
        "no-token-pricing",
        {"providers": {
            "a": {"id": "a", "name": "A", "models": {
                f"m{index}": model(f"m{index}", f"M{index}", None) for index in range(25)
            }},
        }},
    )
    small = {"providers": {"a": {"id": "a", "name": "A", "models": {
        "m0": model("m0", "M0", {"input": 1, "output": 2}),
        "m1": model("m1", "M1", {"input": 1, "output": 2}),
        "m2": model("m2", "M2", {"input": 1, "output": 2}),
    }}}}
    add("too-few-rows", small)
    many = {
        f"m{index}": model(f"m{index}", f"M{index}", {"input": 1, "output": 2})
        for index in range(24)
    }
    many["!!!"] = model("!!!", "Bang", {"input": 1, "output": 2})
    add("unrecognized-id", {"providers": {"a": {"id": "a", "name": "A", "models": many}}})
    fillers = {
        f"filler-{index}": provider(
            f"filler-{index}", f"Filler {index}",
            {f"x-{index}": model(f"x-{index}", f"X {index}", {"input": 1, "output": 2})},
        )
        for index in range(24)
    }
    priority = {
        "reseller": provider("openrouter", "Reseller", {
            "gpt-5.4": model("gpt-5.4", "GPT-5.4", {"input": 9, "output": 9}),
        }),
        "first-party": provider("openai", "OpenAI", {
            "gpt-5.4": model("gpt-5.4", "GPT-5.4", {"input": 1, "output": 2, "cache_read": 0.25}),
        }),
        "blank-id": provider("", "", {
            "m0": model("m0", "M0", {"input": 1, "output": 2}),
        }),
        **fillers,
    }
    add("provider-priority", {"providers": priority})
    thresholds = {
        "o3": model("o3", "o3 (<128k)", {"input": 1, "output": 2}),
        "o3-2": model("o3", "o3 (>128k)", {"input": 3, "output": 4}),
        "o3-high": model("o3", "o3 (high)", {"input": 5, "output": 6}),
    }
    thresholds.update({
        f"filler-{index}": model(f"filler-{index}", f"Filler {index}", {"input": 1, "output": 2})
        for index in range(24)
    })
    add("threshold-and-effort", {"providers": {
        "openai": provider("openai", "OpenAI", thresholds),
    }})
    shared = {
        "zeta": provider("zeta", "Zeta", {
            "shared": model("shared", "Shared", {"input": 1, "output": 2}),
        }),
        "alpha": provider("alpha", "Alpha", {
            "shared": model("shared", "Shared", {"input": 3, "output": 4}),
        }),
        **fillers,
    }
    add("first-wins", {"providers": shared})
    return cases


def source_section():
    cases = []
    for value in [
        None,
        "",
        "   ",
        "https://models.dev/api.json?type=all",
        "http://example.test/catalog.json",
        "ftp://example.test/catalog.json",
        "https://user:pass@example.test/catalog.json",
        "https://user@example.test/catalog.json",
        "https:///missing-host",
        "/relative/path",
        " https://example.test/padded ",
        "https://example.test/" + "a" * 2100,
    ]:
        os.environ.pop("VIDORA_PRICING_URL", None)
        if value is not None:
            os.environ["VIDORA_PRICING_URL"] = value
        try:
            cases.append({"env": value, "url": pricing_catalog.source_url(), "error": None})
        except admin.AdminError as error:
            cases.append({"env": value, "url": None, "error": str(error)})
    os.environ.pop("VIDORA_PRICING_URL", None)
    hours = []
    for value in [None, "", "12", "0", "168", "169", "-1", "abc", " 24 ", "24.0"]:
        os.environ.pop("VIDORA_PRICING_SYNC_HOURS", None)
        if value is not None:
            os.environ["VIDORA_PRICING_SYNC_HOURS"] = value
        hours.append({"env": value, "hours": pricing_catalog.sync_hours()})
    os.environ.pop("VIDORA_PRICING_SYNC_HOURS", None)
    return {"url": cases, "hours": hours}


def parse_iso(text):
    return datetime.fromisoformat(text)


def due_section():
    now = datetime(2026, 2, 1, 12, 0, tzinfo=timezone.utc)
    state = {
        "source_url": "https://models.dev/api.json?type=all",
        "etag": '"abc"',
        "last_modified": "Wed, 21 Oct 2026 07:28:00 GMT",
        "fetched_at": "2026-02-01T00:00:00+00:00",
        "checked_at": "2026-02-01T00:00:00+00:00",
        "status": "current",
        "error": None,
        "row_count": 42,
    }
    cases = []
    for name, candidate, hours in [
        ("never-synced", None, "24"),
        ("fresh", state, "24"),
        ("due", {**state, "checked_at": "2026-01-30T00:00:00+00:00"}, "24"),
        ("disabled", state, "0"),
        ("different-url", {**state, "source_url": "https://elsewhere.test/api.json"}, "24"),
        ("never-fetched", {**state, "fetched_at": None}, "24"),
        ("error-recent", {**state, "status": "error", "checked_at": "2026-02-01T11:30:00+00:00"}, "24"),
        ("error-old", {**state, "status": "error", "checked_at": "2026-02-01T10:00:00+00:00"}, "24"),
        ("error-unchecked", {**state, "status": "error", "checked_at": None}, "24"),
        ("no-checked-at", {**state, "checked_at": None, "fetched_at": "2026-01-01T00:00:00+00:00"}, "24"),
        ("bad-timestamp", {**state, "checked_at": "not-a-time"}, "24"),
    ]:
        os.environ["VIDORA_PRICING_SYNC_HOURS"] = hours
        url = "https://models.dev/api.json?type=all"
        cases.append({
            "name": name,
            "state": candidate,
            "now": now.isoformat(),
            "url": url,
            "hours_env": hours,
            "expected": pricing_catalog._due(candidate, now, url),
        })
    os.environ.pop("VIDORA_PRICING_SYNC_HOURS", None)
    return cases


BASE_ROW = {
    "model_key": "gpt-5-4",
    "model": "GPT-5.4",
    "deployment": "OpenAI",
    "input_usd_per_million": "1.250000",
    "cached_input_usd_per_million": "0.125000",
    "output_usd_per_million": "10.000000",
    "batch_usd_per_million": None,
    "updated_at": "2026-02-01T00:00:00.000000+00:00",
}


def reset(rows, state=None):
    with store.connect() as db:
        db.execute("DELETE FROM ai_pricing_catalog")
        db.execute("DELETE FROM ai_pricing_catalog_state")
        for row in rows:
            db.execute(
                "INSERT INTO ai_pricing_catalog(model_key, model, deployment, input_usd_per_million, "
                "cached_input_usd_per_million, output_usd_per_million, batch_usd_per_million, updated_at) "
                "VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
                (row["model_key"], row["model"], row["deployment"], row["input_usd_per_million"],
                 row["cached_input_usd_per_million"], row["output_usd_per_million"],
                 row["batch_usd_per_million"], row["updated_at"]),
            )
        if state is not None:
            db.execute(
                "INSERT OR REPLACE INTO ai_pricing_catalog_state"
                "(id, source_url, etag, last_modified, fetched_at, checked_at, status, error, row_count) "
                "VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?)",
                (state["source_url"], state["etag"], state["last_modified"], state["fetched_at"],
                 state["checked_at"], state["status"], state["error"], state["row_count"]),
            )


LOOKUP_ROWS = [
    {**BASE_ROW, "model_key": "gpt-5-4", "model": "GPT-5.4", "deployment": "OpenAI"},
    {**BASE_ROW, "model_key": "gpt-5-4-high", "model": "GPT-5.4", "deployment": "OpenAI",
     "input_usd_per_million": "2.000000", "output_usd_per_million": "20.000000"},
    {**BASE_ROW, "model_key": "google-gemini-3-5-transcribe",
     "model": "Gemini 3.5 Transcribe", "deployment": "Google",
     "input_usd_per_million": "0.100000", "output_usd_per_million": "0.200000"},
    {**BASE_ROW, "model_key": "claude-sonnet-4-5", "model": "Claude Sonnet 4.5",
     "deployment": "Anthropic", "cached_input_usd_per_million": None},
]


def lookup_section():
    reset(LOOKUP_ROWS)
    cases = []
    with store.connect() as db:
        for name, model in [
            ("exact", "GPT-5.4"),
            ("namespaced", "google/GPT-5.4"),
            ("effort-suffix", "gpt-5.4-high"),
            ("effort-suffix-base", "gpt-5.4-thinking"),
            ("legacy-prefix", "google/gemini-3.5-transcribe"),
            ("missing", "unknown-model"),
            ("empty", "   "),
        ]:
            row = pricing_catalog.lookup(db, model)
            cases.append({"name": name, "model": model, "row": dict(row) if row else None})
    return cases


LIST_ROWS = [
    {**BASE_ROW, "model_key": "100%-model", "model": "100% Model", "deployment": "Acme"},
    {**BASE_ROW, "model_key": "under_score", "model": "Under_Score", "deployment": "Acme"},
    {**BASE_ROW, "model_key": "back\\slash", "model": "Back\\Slash", "deployment": "Beta"},
    {**BASE_ROW, "model_key": "gpt-5-4", "model": "GPT-5.4", "deployment": "OpenAI"},
    {**BASE_ROW, "model_key": "gpt-5-4", "model": "GPT-5.4", "deployment": "OpenAI"},
]


def list_section():
    unique = []
    for row in LIST_ROWS:
        if row not in unique:
            unique.append(row)
    reset(unique)
    cases = []
    for name, filters in [
        ("default", {}),
        ("paged", {"offset": 1, "limit": 2}),
        ("string-paging", {"offset": "1", "limit": "2"}),
        ("search-model", {"q": "GPT"}),
        ("search-deployment", {"q": "acme"}),
        ("search-percent", {"q": "%"}),
        ("search-underscore", {"q": "_"}),
        ("search-backslash", {"q": "\\"}),
        ("search-missing", {"q": "nothing"}),
        ("padded-search", {"q": "  GPT  "}),
    ]:
        cases.append({"name": name, "filters": filters, "result": pricing_catalog.list_catalog(filters)})
    for name, filters in [
        ("offset-too-big", {"offset": 1000000001}),
        ("limit-too-big", {"limit": 201}),
        ("limit-zero", {"limit": 0}),
        ("offset-not-number", {"offset": "abc"}),
        ("q-too-long", {"q": "a" * 161}),
        ("q-control", {"q": "bad\x07query"}),
    ]:
        try:
            pricing_catalog.list_catalog(filters)
            cases.append({"name": name, "filters": filters, "result": None, "error": None})
        except admin.AdminError as error:
            cases.append({"name": name, "filters": filters, "result": None, "error": str(error)})
    return cases


def status_section():
    # Fixed extremes keep the fixture reproducible: any real "now" is before
    # 2999 and after 2000, so "stale" and "current" never flip.
    recent = "2999-01-01T00:00:00+00:00"
    old = "2000-01-01T00:00:00+00:00"
    state = {
        "source_url": "https://models.dev/api.json?type=all",
        "etag": '"abc"',
        "last_modified": "Wed, 21 Oct 2026 07:28:00 GMT",
        "fetched_at": recent,
        "checked_at": recent,
        "status": "current",
        "error": None,
        "row_count": 4,
    }
    cases = []
    for name, rows, state_row, hours, url in [
        ("never", [], None, None, None),
        ("current", LOOKUP_ROWS, state, None, None),
        ("stale", LOOKUP_ROWS, {**state, "checked_at": old, "fetched_at": old}, "24", None),
        ("error-state", LOOKUP_ROWS, {**state, "status": "error", "error": "boom"}, None, None),
        ("bad-url", LOOKUP_ROWS, state, None, "ftp://example.test/api.json"),
        ("disabled-hours", LOOKUP_ROWS, state, "0", None),
    ]:
        reset(rows, state_row)
        os.environ.pop("VIDORA_PRICING_URL", None)
        os.environ.pop("VIDORA_PRICING_SYNC_HOURS", None)
        if hours is not None:
            os.environ["VIDORA_PRICING_SYNC_HOURS"] = hours
        if url is not None:
            os.environ["VIDORA_PRICING_URL"] = url
        cases.append({
            "name": name,
            "rows": rows,
            "state": state_row,
            "hours_env": hours,
            "url_env": url,
            "result": pricing_catalog.status(),
        })
    os.environ.pop("VIDORA_PRICING_URL", None)
    os.environ.pop("VIDORA_PRICING_SYNC_HOURS", None)
    return cases


def model_key_section():
    return [{"input": value, "key": pricing_catalog.model_key(value)} for value in MODEL_KEYS]


def non_string_section():
    return [{"input": value, "key": pricing_catalog.model_key(value)} for value in NON_STRING_KEYS]


def price_section():
    cases = []
    for value, label in PRICE_CASES:
        try:
            cases.append({"value": value, "label": label, "result": pricing_catalog._price(value, label),
                          "error": None})
        except admin.AdminError as error:
            cases.append({"value": value, "label": label, "result": None, "error": str(error)})
    return cases


def label_section():
    cases = []
    for value, label, maximum, required in LABEL_CASES:
        try:
            cases.append({"value": value, "label": label, "maximum": maximum, "required": required,
                          "result": pricing_catalog._label(value, label, maximum, required),
                          "error": None})
        except admin.AdminError as error:
            cases.append({"value": value, "label": label, "maximum": maximum, "required": required,
                          "result": None, "error": str(error)})
    return cases


def build():
    store.initialize()
    return {
        "constants": {
            "default_source_url": pricing_catalog.DEFAULT_SOURCE_URL,
            "default_sync_hours": pricing_catalog.DEFAULT_SYNC_HOURS,
            "max_sync_hours": pricing_catalog.MAX_SYNC_HOURS,
            "max_url_length": pricing_catalog.MAX_URL_LENGTH,
            "max_bytes": pricing_catalog.MAX_BYTES,
            "min_rows": pricing_catalog.MIN_ROWS,
            "max_error_length": pricing_catalog.MAX_ERROR_LENGTH,
            "user_agent": "Vidora-pricing-catalog/2.0",
        },
        "model_keys": model_key_section(),
        "non_string_keys": non_string_section(),
        "prices": price_section(),
        "labels": label_section(),
        "parse": parse_section(),
        "source": source_section(),
        "due": due_section(),
        "lookup": lookup_section(),
        "list": list_section(),
        "status": status_section(),
    }


def render(payload):
    return json.dumps(payload, ensure_ascii=False, indent=2, sort_keys=True) + "\n"


def main(argv):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="fail instead of writing when stale")
    args = parser.parse_args(argv)
    text = render(build())
    if args.check:
        if not OUTPUT.exists() or OUTPUT.read_text(encoding="utf-8") != text:
            print(f"stale: {OUTPUT.relative_to(ROOT)}")
            return 1
        print(f"fixtures current: {OUTPUT.relative_to(ROOT)}")
        return 0
    OUTPUT.parent.mkdir(parents=True, exist_ok=True)
    OUTPUT.write_text(text, encoding="utf-8")
    print(f"wrote {OUTPUT.relative_to(ROOT)}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
