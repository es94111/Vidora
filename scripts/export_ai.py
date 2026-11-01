"""Baseline for the Go port of the Ask AI text helpers (PR-10b).

Covers the parts of vidora/ai.py and its neighbours that are pure text handling:
the language selection summary, the correction-rule engine, the one-request
context budget, transcript retrieval, and the follow-up question normaliser.
None of them touch a provider, so the fixture is deterministic without a mock
server.

    PATH=/opt/homebrew/bin:$PATH .venv/bin/python scripts/export_ai.py
"""
import json
import os
import sys
import tempfile

os.environ.setdefault("VIDORA_DATA_DIR", tempfile.mkdtemp(prefix="vidora-ai-export-"))
os.environ.setdefault("VIDORA_DATABASE_KEY", "0" * 63 + "1")
os.environ.pop("VIDORA_ASK_BUDGET_TOKENS", None)

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)

from vidora import ai, ask_suggestions, budget, corrections, languages, rag  # noqa: E402

FIXTURES = (
    (os.path.join(ROOT, "internal", "ai", "testdata", "ai.json"),
     ("corrections", "budget", "rag", "suggestions")),
    (os.path.join(ROOT, "internal", "store", "testdata", "language.json"), ("language",)),
)


def outcome(call):
    """Either the returned value or the error message; both are the contract."""
    try:
        return {"value": call()}
    except Exception as error:  # noqa: BLE001 - the message is the contract
        return {"error": {"type": type(error).__name__, "message": str(error)}}


# ---------------------------------------------------------------- language


def language_section():
    selections = [
        {},
        {"mode": "AUTO", "ids": ["zh", "en"]},
        {"mode": "fixed", "ids": ["zh"]},
        {"mode": "fixed", "ids": ["zh", "en"]},
        {"mode": "fixed", "ids": []},
        {"mode": "candidates", "ids": ["zh", "en"]},
        {"mode": "candidates", "ids": ["zh"]},
        {"mode": "candidates", "ids": ["zh", "en", "ja", "ko", "fr"]},
        {"mode": "candidates", "ids": ["zh", "zh", "en"]},
        {"mode": "candidates", "ids": ["es-ES", "es-MX"]},
        {"mode": "weird", "ids": []},
        {"mode": "fixed", "ids": ["xx"]},
        {"mode": "fixed", "ids": "zh"},
        {"mode": "fixed", "ids": {"zh": True}},
    ]
    summaries = []
    resolved = []
    described = []
    for selection in selections:
        summaries.append({
            "selection": selection,
            "outcome": outcome(lambda s=selection: languages.summary(s)),
        })
        resolved.append({
            "selection": selection,
            "outcome": outcome(lambda s=selection: languages.resolve(s)),
        })
    for selection, detected in (("candidates", "ja"), ("candidates", "es"), ("fixed", "zh")):
        for detected_code in ("", "es", "ja"):
            described.append({
                "selection": selection,
                "detected": detected_code,
                "outcome": outcome(
                    lambda s=selection, d=detected_code: languages.describe(
                        {"mode": s, "ids": ["es-ES", "es-MX"]}, detected=d
                    )
                ),
            })
    return {
        "constants": {
            "modes": list(languages.MODES),
            "max_candidates": languages.MAX_CANDIDATES,
            "default_mode": languages.DEFAULT_MODE,
        },
        "catalogue": languages.catalogue(),
        "summaries": summaries,
        "resolved": resolved,
        "described": described,
        "labels": {
            "by_id": [languages.label_of(value) for value in ("zh", "es-MX", "", None, "xx")],
            "for_code": [languages.label_for_code(value) for value in ("es", "ES", "ja", "", None)],
            "code_of": [languages.code_of(value) for value in ("es-MX", "pt-PT", "xx", None)],
        },
    }


# ------------------------------------------------------------- corrections


def corrections_section():
    rules = [
        "not a rule",
        {"source": " 台北 ", "target": " 臺北 ", "note": "  地名  "},
        {"source": "台北", "target": "臺北市", "note": ""},
        {"source": "cat", "target": "貓"},
        {"source": "Cat", "target": "貓咪"},
        {"source": "", "target": "空白"},
        {"source": "沒有目標", "target": ""},
        {"source": "n" * (corrections.MAX_FIELD_LENGTH + 1), "target": "長"},
        {"source": "長目標", "target": "t" * (corrections.MAX_FIELD_LENGTH + 1)},
        {"source": "note", "target": "註記", "note": "n" * (corrections.MAX_NOTE_LENGTH + 50)},
    ]
    cleaned = errors = None
    try:
        cleaned = corrections.clean_rules(rules)
    except corrections.CorrectionRuleError as error:
        errors = str(error)

    texts = [
        ("cat concatenate cat_1 Cat", [{"source": "cat", "target": "貓"}, {"source": "Cat", "target": "貓咪"}]),
        ("台北市與台北", [{"source": "台北", "target": "臺北"}, {"source": "台北市", "target": "臺北市"}]),
        ("A B C", [{"source": "A", "target": "B"}, {"source": "B", "target": "C"}]),
        ("台積電很高", [{"source": "台積電", "target": "TSMC"}]),
        ("", [{"source": "a", "target": "b"}]),
        ("nothing", []),
        ("aaa", [{"source": "aa", "target": "X"}]),
        ("x", [{"source": "abc", "target": "y"}]),
        ("Cafe\u0301 cat", [{"source": "cat", "target": "貓"}]),
    ]
    applied = []
    for text, ruleset in texts:
        new_text, counts = corrections.apply_text(text, ruleset)
        applied.append({"text": text, "rules": ruleset, "result": new_text, "counts": counts})

    segments = [
        {"id": "a", "source_text": "cat is here", "translated_text": "貓在這裡", "start_ms": 0},
        {"id": "b", "source_text": "no match", "translated_text": "沒有", "start_ms": 1000},
        {"id": "c", "source_text": "Cat", "translated_text": "", "start_ms": 2000},
        {"id": "d", "start_ms": 3000},
    ]
    ruleset = [{"source": "cat", "target": "貓"}, {"source": "Cat", "target": "貓咪"}]
    corrected, totals, changed = corrections.apply_to_segments(segments, ruleset)
    untouched, empty_totals, empty_changed = corrections.apply_to_segments(segments, [])
    return {
        "constants": {
            "max_rules": corrections.MAX_RULES,
            "max_field_length": corrections.MAX_FIELD_LENGTH,
            "max_note_length": corrections.MAX_NOTE_LENGTH,
        },
        "field_lengths": [
            {"text": value, "length": corrections.field_length(value)}
            for value in ("", "abc", "中文", "😀", "𠀋", "a😀b", None)
        ],
        "clean": {"rules": cleaned, "error": errors},
        "clean_many": len(corrections.clean_rules([
            {"source": f"s{index}", "target": f"t{index}"}
            for index in range(corrections.MAX_RULES + 5)
        ])),
        "clean_duplicate": corrections.clean_rules([
            {"source": "cat", "target": "貓"}, {"source": "cat", "target": "貓咪"},
            {"source": "Cat", "target": "貓"},
        ]),
        "apply": applied,
        "segments": {
            "corrected": corrected,
            "totals": totals,
            "changed": changed,
            "summary": corrections.summarise(totals, changed),
            "untouched": untouched,
            "untouched_totals": empty_totals,
            "untouched_changed": empty_changed,
            "untouched_summary": corrections.summarise(empty_totals, empty_changed),
        },
    }


# ------------------------------------------------------------------ budget


def budget_section():
    cases = []

    def run(total, parts, env=None):
        if env is None:
            os.environ.pop("VIDORA_ASK_BUDGET_TOKENS", None)
        else:
            os.environ["VIDORA_ASK_BUDGET_TOKENS"] = env
        allowance = budget.Budget(total)
        for name, text, required in parts:
            allowance.add(name, text, required)
        kept = allowance.allocate()
        cases.append({
            "total": total,
            "env": env,
            "parts": [{"name": name, "text": text, "required": required} for name, text, required in parts],
            "budget_tokens": allowance.total,
            "context_limit": allowance.context_limit,
            "kept": kept,
            "dropped": allowance.dropped,
            "report": allowance.report(),
            "used_tokens": allowance.used_tokens(),
        })

    run(None, [])
    run(8000, [])
    run(0, [])
    run(500, [])
    run(100000, [])
    run(None, [("cues", "字" * 40, False)], env="1234")
    run(None, [("cues", "字" * 40, False)], env="not-a-number")
    run(None, [("cues", "字" * 400, False)], env="0")
    run(3000, [
        ("transcript", "t" * 4000, True),
        ("summary", "s" * 400, False),
        ("cues", "c" * 400, False),
        ("history", "h" * 400, False),
        ("web", "w" * 400, False),
    ])
    run(2100, [
        ("cues", "c" * 4000, True),
        ("transcript", "t" * 800, False),
        ("summary", "s" * 800, False),
    ])
    run(9000, [
        ("web", "w" * 4000, False),
        ("history", "h" * 4000, False),
        ("summary", "s" * 4000, False),
        ("transcript", "t" * 4000, False),
        ("cues", "c" * 400, False),
    ])
    run(8000, [
        ("cues", "", False),
        ("web", "w" * 40, False),
    ])
    run(8000, [
        ("cues", "c" * 4000, False),
        ("web", "w" * 40, False),
        ("history", "h" * 4, False),
        ("summary", "s" * 4000, False),
    ])
    os.environ.pop("VIDORA_ASK_BUDGET_TOKENS", None)
    return {
        "constants": {
            "chars_per_token": budget.CHARS_PER_TOKEN,
            "default_budget_tokens": budget.DEFAULT_BUDGET_TOKENS,
            "reserved_output_tokens": budget.RESERVED_OUTPUT_TOKENS,
            "min_useful_tokens": budget.MIN_USEFUL_TOKENS,
            "keep_order": list(budget.KEEP_ORDER),
            "part_order": list(budget.PART_ORDER),
            "part_labels": budget.PART_LABELS,
        },
        "estimates": [
            {"text": value, "tokens": budget.estimate_tokens(value)}
            for value in ("", "a", "abcd", "abcde", "中" * 9, None)
        ],
        "cases": cases,
    }


# --------------------------------------------------------------------- rag

SEGMENTS = [
    {"id": "s1", "start_ms": 0, "end_ms": 4000, "source_text": "Welcome to the show",
     "translated_text": "歡迎收看這個節目"},
    {"id": "s2", "start_ms": 4000, "end_ms": 9000, "source_text": "Today we discuss GPUs and tensor cores",
     "translated_text": "今天我們討論 GPU 與張量核心"},
    {"id": "s3", "start_ms": 9000, "end_ms": 15000, "source_text": "The memory bandwidth matters",
     "translated_text": "記憶體頻寬很重要"},
    {"id": "s4", "start_ms": 40000, "end_ms": 45000, "source_text": "Thanks for watching",
     "translated_text": "感謝觀看"},
    {"id": "s5", "start_ms": 50000, "end_ms": 51000, "source_text": "GPU GPU GPU",
     "translated_text": "顯示卡"},
]


def rag_section():
    questions = [
        "what is a GPU?",
        "GPU 是什麼",
        "記憶體頻寬",
        "",
        "the and for",
        "memory bandwidth",
        "今天我們討論 GPU 與張量核心",
    ]
    retrieved = []
    for question in questions:
        for limit in (2, 6):
            retrieved.append({
                "question": question,
                "limit": limit,
                "matches": [segment["id"] for segment in rag.retrieve(question, SEGMENTS, limit)],
            })
    nearby = []
    for moment in (0, 4000, 6000, 20000, 49500, 60000, -5, None, "9000"):
        for radius in (20000, 3000):
            nearby.append({
                "time_ms": moment,
                "radius_ms": radius,
                "matches": [segment["id"] for segment in rag.nearby(
                    SEGMENTS, moment, limit=3, radius_ms=radius)],
            })
    primary = rag.retrieve("GPU", SEGMENTS, 2)
    extra = rag.nearby(SEGMENTS, 9000, limit=2)
    merged = rag.merge_context(primary, extra)
    return {
        "stop_words": sorted(rag.STOP_WORDS),
        "segments": SEGMENTS,
        "retrieved": retrieved,
        "nearby": nearby,
        "merged": [segment["id"] for segment in merged],
        "timestamps": [rag.timestamp(value) for value in (0, 999, 1000, 61000, 3661000, -5)],
        "answers": {
            "empty": rag.answer_from_context("q", []),
            "matches": rag.answer_from_context("q", rag.retrieve("GPU", SEGMENTS, 6)),
            "generated": rag.answer_from_context("q", rag.retrieve("GPU", SEGMENTS, 6),
                                                 generate=lambda question, context: f"{question}|{context}"),
        },
    }


# ------------------------------------------------------------- suggestions


def suggestions_section():
    question = "  這段影片 在 講 什麼？ "
    payloads = [
        None,
        {"similar": ["問題一", "問題一", " 問題 二 ", 3, "x" * 200], "related": ["延伸一"]},
        {"similar": "not a list", "related": []},
        {"similar": ["這段影片在講什麼？"], "related": ["這段影片在講什麼"]},
        {"similar": ["a", "b", "c", "d", "e"], "related": ["f", "g", "h", "i"]},
        {"similar": [None, "", "   ", "問題三"], "related": ["延伸二", "延伸三"]},
    ]
    normalized = [
        {"payload": value, "result": ask_suggestions.normalize(value, question)}
        for value in payloads
    ]
    replies = [
        '{"answer":"答案","suggestions":{"similar":["甲","乙","丙"],"related":["丁","戊","己"]}}',
        '```json\n{"answer":"圍欄答案","suggestions":{"similar":["甲","乙","丙"],"related":[]}}\n```',
        '{"suggestions":{}}',
        '{"answer":"   "}',
        "不是 JSON 的純文字回答",
        "",
        '["陣列"]',
        '\ufeff{"answer":"BOM 答案","suggestions":{"similar":["甲"],"related":["乙"]}}',
    ]
    parsed = [
        {"reply": reply, "result": ask_suggestions.parse_reply(reply, question, "預設回答")}
        for reply in replies
    ]
    return {
        "instructions": ask_suggestions.RESPONSE_INSTRUCTIONS,
        "question": question,
        "normalized": normalized,
        "parsed": parsed,
        "keys_collapse": ask_suggestions._question_key("ＧＰＵ 是什麼？! "),
    }


def build():
    return {
        "language": language_section(),
        "corrections": corrections_section(),
        "budget": budget_section(),
        "rag": rag_section(),
        "suggestions": suggestions_section(),
    }


def render(document):
    return json.dumps(document, ensure_ascii=False, indent=1, sort_keys=True) + "\n"


def main(argv):
    document = build()
    check = "--check" in argv
    status = 0
    for path, keys in FIXTURES:
        body = render({key: document[key] for key in keys})
        if check:
            try:
                with open(path, encoding="utf-8") as handle:
                    current = handle.read()
            except OSError as error:
                print(f"missing fixture: {error}", file=sys.stderr)
                status = 1
                continue
            if current != body:
                print(f"{path} is stale; rerun scripts/export_ai.py", file=sys.stderr)
                status = 1
                continue
            print(f"{path} is current")
            continue
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w", encoding="utf-8") as handle:
            handle.write(body)
        print(f"wrote {path} ({len(body)} bytes)")
    return status


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
