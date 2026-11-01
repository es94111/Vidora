#!/usr/bin/env python3
"""Export the cost ledger's expected values for the Go port.

`internal/costs` reimplements `vidora/costs.py`. The vectors below come from
the real Python implementation: the decimal validator, the microdollar
rounding step, the USD formatter, the month and paging validators, and the
budget warning thresholds.

    .venv/bin/python scripts/export_costs.py           # write
    .venv/bin/python scripts/export_costs.py --check    # fail if stale
"""

from __future__ import annotations

import argparse
import json
import os
import sys
import tempfile
from datetime import datetime, timezone
from decimal import Decimal
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))
os.environ["VIDORA_DATA_DIR"] = tempfile.mkdtemp(prefix="vidora-costs-fixture-")
os.environ["VIDORA_DATABASE_KEY"] = "12" * 32

from vidora import admin, costs, store  # noqa: E402

OUTPUT = ROOT / "internal" / "costs" / "testdata" / "costs.json"
NOW = datetime(2026, 2, 1, 12, 0, tzinfo=timezone.utc)


class FrozenDatetime(datetime):
    @classmethod
    def now(cls, tz=None):
        return NOW


def describe(value):
    """Tag a Python value so the Go fixture builds the same dynamic type."""
    if isinstance(value, bool):
        return "bool", value
    if isinstance(value, Decimal):
        return "decimal", str(value)
    if isinstance(value, int):
        return "int", value
    if isinstance(value, float):
        return "float", value
    if isinstance(value, str):
        return "str", value
    if value is None:
        return "none", None
    raise TypeError(f"unsupported fixture value {value!r}")


def outcome(function):
    try:
        return function(), None
    except admin.AdminError as error:
        return None, str(error)


def decimal_cases():
    values = [
        ("string-integer", "5"),
        ("string-trailing-zero", "1.50"),
        ("string-six-places", "0.000001"),
        ("string-seven-places", "1.0000000"),
        ("string-exponent", "1e3"),
        ("string-exponent-too-large", "1e10"),
        ("string-exponent-too-small", "1e-7"),
        ("int", 5),
        ("float", 1.5),
        ("float-zero", 0.0),
        ("float-whole", 2.0),
        ("bool", True),
        ("none", None),
        ("empty", ""),
        ("negative", "-1"),
        ("over-maximum", "1000000001"),
        ("nan", "nan"),
        ("infinity", "Infinity"),
        ("too-long", "1" * 80 + ".0"),
        ("maximum", "1000000000"),
        ("underscores", "1_0"),
        ("plus-sign", "+2.5"),
        ("seven-places", "0.0000001"),
        ("zero", "0"),
        ("zero-padded", "0007.25"),
    ]
    cases = []
    for name, value in values:
        kind, raw = describe(value)
        result, error = outcome(lambda value=value: costs._decimal(value, "rate"))
        cases.append({"name": name, "kind": kind, "value": raw, "result": result, "error": error})
    return cases


def usd_cases():
    cases = []
    for micro in (0, 1, 999999, 1000000, 1234567, 1000000000000, -1, -1234567):
        cases.append({"micro": micro, "result": costs._usd(micro)})
    return cases


def month_cases():
    values = [
        ("month", "2026-02", False),
        ("december", "2026-12", False),
        ("january", "1999-01", False),
        ("bad-month", "2026-13", False),
        ("bad-month-zero", "2026-00", False),
        ("year-zero", "0000-01", False),
        ("short-month", "2026-1", False),
        ("int", 202602, False),
        ("bool", True, False),
        ("blank", "", False),
        ("default", None, True),
        ("future", "2999-01", False),
    ]
    cases = []
    for name, value, frozen in values:
        costs.datetime = FrozenDatetime if frozen else datetime
        try:
            result, error = outcome(lambda value=value: costs._month(value))
        finally:
            costs.datetime = datetime
        kind, raw = describe(value)
        cases.append({"name": name, "kind": kind, "value": raw, "frozen_now": frozen,
                      "result": result, "error": error})
    return cases


def paging_cases():
    values = [
        ("defaults", {}, 50, 0),
        ("both", {"offset": 5, "limit": 10}, 10, 5),
        ("limit-maximum", {"limit": 200}, 200, 0),
        ("limit-too-large", {"limit": 201}, None, None),
        ("limit-zero", {"limit": 0}, None, None),
        ("offset-negative", {"offset": -1}, None, None),
        ("offset-maximum", {"offset": 1000000000}, 50, 1000000000),
        ("offset-too-large", {"offset": 1000000001}, None, None),
        ("string-limit", {"limit": "7"}, 7, 0),
        ("float-offset", {"offset": 2.9}, 50, 2),
        ("bool-offset", {"offset": True}, None, None),
        ("bool-limit", {"limit": False}, None, None),
        ("blank-limit", {"limit": ""}, None, None),
        ("decimal-string", {"limit": "2.0"}, None, None),
        ("none-offset", {"offset": None}, None, None),
    ]
    cases = []
    for name, filters, size, offset in values:
        try:
            result = list(costs._paging(filters))
            error = None
        except admin.AdminError as caught:
            result, error = None, str(caught)
        cases.append({"name": name, "filters": filters, "frozen_size": size,
                      "frozen_offset": offset, "result": result, "error": error})
    return cases


def micro_cases():
    values = [
        ("zero", "0", "0", 0, 0),
        ("single-micro", "0.000001", "0", 1, 0),
        ("half-up", "1.5", "0", 1, 0),
        ("half-up-two", "2.5", "0", 1, 0),
        ("below-half", "1.499999", "0", 1, 0),
        ("both-rates", "1", "1", 1, 1),
        ("millions", "0.15", "0.6", 1000000, 1000000),
        ("trailing-zeros", "3.000000", "0.000000", 7, 0),
        ("output-only", "0", "2.000000", 0, 3),
        ("maximum-tokens", "1000000000", "1000000000", 9223372036854775807, 9223372036854775807),
        ("carry", "0.999999", "0.000001", 1, 1),
    ]
    cases = []
    for name, input_rate, output_rate, input_tokens, output_tokens in values:
        result = str(costs._micro(input_rate, output_rate, input_tokens, output_tokens))
        cases.append({"name": name, "input_rate": input_rate, "output_rate": output_rate,
                      "input_tokens": input_tokens, "output_tokens": output_tokens, "result": result})
    return cases


def coverage_cases():
    values = [
        ("empty", 0, 0, 0, 0),
        ("complete", 3, 0, 0, 1234567),
        ("unknown", 2, 1, 0, 2000000),
        ("pending", 2, 0, 1, 2000000),
        ("both", 1, 2, 3, 500000),
    ]
    cases = []
    for name, known, unknown, pending, micro in values:
        covered = costs._coverage(known, unknown, pending, micro)
        cases.append({"name": name, "known": known, "unknown": unknown, "pending": pending,
                      "micro": micro, "result": covered})
    return cases


def warning_cases():
    values = [
        ("no-budget", 1000000, None, "80"),
        ("below", 1000000, "10", "80"),
        ("reached", 8000000, "10", "80"),
        ("exceeded", 12000000, "10", "80"),
        ("exact", 10000000, "10", "80"),
        ("fractional", 1, "1", "80"),
        ("trailing-zero-budget", 1, "1.000", "80"),
        ("percent-100", 999999, "1", "100"),
        ("zero-budget", 0, "0", "80"),
        ("zero-percent", 1, "5", "0"),
    ]
    cases = []
    for name, micro, budget, percent in values:
        covered = costs._coverage(1, 0, 0, micro)
        cases.append({"name": name, "micro": micro, "budget": budget, "percent": percent,
                      "coverage": covered,
                      "result": costs._warning(covered, budget, percent)})
    return cases


def build():
    store.initialize()
    return {
        "constants": {"max_value": str(costs.MAX_VALUE)},
        "decimals": decimal_cases(),
        "usd": usd_cases(),
        "months": month_cases(),
        "paging": paging_cases(),
        "micro": micro_cases(),
        "coverage": coverage_cases(),
        "warnings": warning_cases(),
    }


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    data = build()
    serialized = json.dumps(data, ensure_ascii=False, sort_keys=True, indent=1) + "\n"
    if args.check:
        if not OUTPUT.exists() or OUTPUT.read_text(encoding="utf-8") != serialized:
            print(f"{OUTPUT} is stale; rerun scripts/export_costs.py")
            return 1
        print(f"{OUTPUT} is current")
        return 0
    OUTPUT.parent.mkdir(parents=True, exist_ok=True)
    OUTPUT.write_text(serialized, encoding="utf-8")
    print(f"wrote {OUTPUT}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
