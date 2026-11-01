#!/usr/bin/env python3
"""Export the quality report's expected values for the Go port.

`internal/quality` reimplements `vidora/quality.py`, which answers the operator
quality screen. The vectors below come from the real Python implementation:
date parsing, the default window, the SQL filter, the exclusion counters, the
nearest-rank p95 and the group/sample limits.

    .venv/bin/python scripts/export_quality.py           # write
    .venv/bin/python scripts/export_quality.py --check    # fail if stale
"""

from __future__ import annotations

import argparse
import json
import math
import os
import sys
import tempfile
from datetime import date, datetime, timedelta, timezone
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))
os.environ["VIDORA_DATA_DIR"] = tempfile.mkdtemp(prefix="vidora-quality-fixture-")
os.environ["VIDORA_DATABASE_KEY"] = "11" * 32

from vidora import admin, quality, store  # noqa: E402

OUTPUT = ROOT / "internal" / "quality" / "testdata" / "quality.json"
NOW = datetime(2026, 2, 1, 12, 0, tzinfo=timezone.utc)


class FrozenDatetime(datetime):
    @classmethod
    def now(cls, tz=None):
        return NOW


def reset(rows):
    with store.connect() as db:
        db.execute("DELETE FROM ai_usage")
        db.executemany(
            "INSERT INTO ai_usage(id, owner, service_id, service_name, kind, model, status, "
            "duration_ms, created_at, finished_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
            [
                (row["id"], "owner", row["service_id"], row["service_name"], row["kind"],
                 row["model"], row["status"], row["duration_ms"], row["created_at"],
                 row["created_at"])
                for row in rows
            ],
        )


def row(index, **overrides):
    base = {
        "id": f"r{index:06d}",
        "service_id": "svc-openai",
        "service_name": "OpenAI",
        "kind": "chat",
        "model": "gpt-5.4",
        "status": "success",
        "duration_ms": 100 + index,
        "created_at": f"2026-01-{(index % 28) + 1:02d}T10:00:00.000000+00:00",
    }
    base.update(overrides)
    return base


def dates_section():
    cases = []
    for value, label in [
        ("2026-02-01", "start"),
        ("2026-02-30", "start"),
        ("2026-2-1", "start"),
        ("20260201", "start"),
        ("2026-W05-1", "start"),
        ("2026-02-01T00:00:00", "end"),
        ("", "end"),
        (None, "end"),
        (2026, "end"),
        ("0001-01-01", "start"),
    ]:
        try:
            cases.append({"value": value, "label": label,
                          "result": quality._date(value, label).isoformat(), "error": None})
        except admin.AdminError as error:
            cases.append({"value": value, "label": label, "result": None, "error": str(error)})
    return cases


def report_cases():
    varied = [
        row(0, status="success", duration_ms=0),
        row(1, status="success", duration_ms=100),
        row(2, status="success", duration_ms=200),
        row(3, status="error", duration_ms=300),
        row(4, status="error", duration_ms=400),
        row(5, service_id="svc-google", service_name="Google", model="gemini-3.5", duration_ms=50),
        row(6, service_id="svc-google", service_name="Google", model="gemini-3.5", kind="transcription",
            duration_ms=60),
        row(7, status="running", duration_ms=70),
        row(8, status="blocked", duration_ms=80),
        row(9, status="timeout", duration_ms=90),
        row(10, status="success", duration_ms=-1),
        row(11, status="success", duration_ms="abc"),
        row(12, status="error", duration_ms=-5),
        row(13, model="gpt-5.4-mini", status="success", duration_ms=250),
        row(14, model="gpt-5.4-mini", status="error", duration_ms=0),
    ]
    cases = [
        ("varied", varied, {"start": "2026-01-01", "end": "2026-02-01"}, None),
        ("varied-default-now", varied, {}, NOW),
        ("explicit-window", varied, {"start": "2026-01-02", "end": "2026-01-03"}, None),
        ("empty-range", varied, {"start": "2025-01-01", "end": "2025-01-02"}, None),
        ("service-filter", varied, {"start": "2026-01-01", "end": "2026-02-01", "service_id": "svc-google"}, None),
        ("model-filter", varied, {"start": "2026-01-01", "end": "2026-02-01", "model": "gpt-5.4-mini"}, None),
        ("kind-filter", varied, {"start": "2026-01-01", "end": "2026-02-01", "kind": "transcription"}, None),
    ]
    groups = [row(index, model=f"model-{index:03d}", created_at=f"2026-01-{index:02d}T10:00:00.000000+00:00")
              for index in range(1, 502)]
    cases.append(("group-limit", groups, {"start": "2026-01-01", "end": "2026-02-01"}, None))
    many = [row(index, service_id="svc-bulk", created_at="2026-01-15T10:00:00.000000+00:00")
            for index in range(1, 100002)]
    cases.append(("sample-limit", many, {"start": "2026-01-01", "end": "2026-02-01"}, None))
    errors = [
        ("range-zero", {"start": "2026-01-01", "end": "2026-01-01"}),
        ("range-94", {"start": "2026-01-01", "end": "2026-04-05"}),
        ("range-reversed", {"start": "2026-02-01", "end": "2026-01-01"}),
        ("range-93", {"start": "2026-01-01", "end": "2026-04-04"}),
        ("bad-date", {"start": "2026-13-01", "end": "2026-02-01"}),
        ("bad-end-type", {"start": "2026-01-01", "end": 20260201}),
        ("kind", {"start": "2026-01-01", "end": "2026-02-01", "kind": "image"}),
        ("model-control", {"start": "2026-01-01", "end": "2026-02-01", "model": "bad\x07model"}),
        ("model-blank", {"start": "2026-01-01", "end": "2026-02-01", "model": "   "}),
        ("service-too-long", {"start": "2026-01-01", "end": "2026-02-01", "service_id": "a" * 161}),
        ("service-type", {"start": "2026-01-01", "end": "2026-02-01", "service_id": 7}),
    ]
    cases.extend((name, varied, filters, None) for name, filters in errors)
    return dates_section(), cases


def build():
    store.initialize()
    quality.datetime = FrozenDatetime
    try:
        dates, cases = report_cases()
        reports = []
        for name, rows, filters, frozen in cases:
            reset(rows)
            quality.datetime = FrozenDatetime if frozen else datetime
            try:
                result = quality.report(filters)
                reports.append({"name": name, "filters": filters, "rows": rows,
                                "frozen_now": frozen is not None,
                                "result": result, "error": None})
            except admin.AdminError as error:
                reports.append({"name": name, "filters": filters, "rows": rows,
                                "frozen_now": False, "result": None, "error": str(error)})
    finally:
        quality.datetime = datetime
    return {
        "constants": {"max_records": quality.MAX_RECORDS, "max_groups": quality.MAX_GROUPS},
        "coverage": quality.report.__doc__ and None,
        "dates": dates,
        "reports": reports,
    }


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    data = build()
    data.pop("coverage", None)
    serialized = json.dumps(data, ensure_ascii=False, sort_keys=True, indent=1) + "\n"
    if args.check:
        if not OUTPUT.exists() or OUTPUT.read_text(encoding="utf-8") != serialized:
            print(f"{OUTPUT} is stale; rerun scripts/export_quality.py")
            return 1
        print(f"{OUTPUT} is current")
        return 0
    OUTPUT.parent.mkdir(parents=True, exist_ok=True)
    OUTPUT.write_text(serialized, encoding="utf-8")
    print(f"wrote {OUTPUT}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
