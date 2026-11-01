"""Baseline for the Go port of the subtitle layout and segmentation helpers.

Covers the two text-only modules of PR-10b: ``vidora/subtitle_layout.py`` and
``vidora/segmentation.py``.  Neither touches a provider, a database or a
network socket, so the fixture is deterministic.

    PATH=/opt/homebrew/bin:$PATH .venv/bin/python scripts/export_text.py
"""
import json
import os
import sys
import tempfile

os.environ.setdefault("VIDORA_DATA_DIR", tempfile.mkdtemp(prefix="vidora-text-export-"))
os.environ.setdefault("VIDORA_DATABASE_KEY", "0" * 63 + "1")

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)

from vidora import segmentation, subtitle_layout  # noqa: E402

LAYOUT = os.path.join(ROOT, "internal", "textlayout", "testdata", "layout.json")
SEGMENTS = os.path.join(ROOT, "internal", "segmentation", "testdata", "segmentation.json")


def outcome(call):
    """Either the returned value or the error message; both are the contract."""
    try:
        return {"value": call()}
    except Exception as error:  # noqa: BLE001 - the message is the contract
        return {"error": {"type": type(error).__name__, "message": str(error)}}


def policy_dict(policy):
    return {
        key: getattr(policy, key)
        for key in policy.__dataclass_fields__
        if key != "measure_width"
    }


# ---------------------------------------------------------------- constants


def constants_section():
    return {
        "policy_version": subtitle_layout.POLICY_VERSION,
        "grapheme_index_unit": subtitle_layout.GRAPHEME_INDEX_UNIT,
        "line_start_forbidden": sorted(subtitle_layout.LINE_START_FORBIDDEN),
        "line_end_forbidden": sorted(subtitle_layout.LINE_END_FORBIDDEN),
        "sentence_end": sorted(subtitle_layout.SENTENCE_END),
        "clause_end": sorted(subtitle_layout.CLAUSE_END),
        "dangling_end": sorted(subtitle_layout.DANGLING_END),
        "cjk_phrases": list(subtitle_layout.DEFAULT_CJK_PHRASES),
        "default_policy": policy_dict(subtitle_layout.LayoutPolicy()),
    }


# ------------------------------------------------------------------- policy


POLICY_CASES = [
    {},
    {"width": 320},
    {"available_width": 100.5, "font": 30},
    {"font_size": 18, "spacing": 1.5, "scale_x": 90},
    {"total_max_lines": 3, "height_ratio": 0.25, "video_height": 1080},
    {"max_width": 0},
    {"max_width": -1},
    {"max_lines": 0},
    {"max_total_lines": -2},
    {"max_height_ratio": 0},
    {"min_duration": -1},
    {"terms": "Vidora"},
    {"terms": ["Vidora", 7], "phrases": "人工智慧", "names": ["OpenAI"]},
    {"read_speed": {"zh": 9.5, "en": 17}},
    {"font_px": 40, "spacing_px": 2, "line_height_px": 48},
    {"line_height": 30, "inter_language_gap": 6},
    {"max_height": 200, "max_height_px": 210},
    {"warn_duration": False, "keep_manual_breaks": False},
    {"protect_format_tags": False},
    {"measure": 12.0},
    {"unknown_key": "ignored", "font": 26},
]


def policy_section():
    cases = []
    for mapping in POLICY_CASES:
        cases.append({
            "mapping": mapping,
            "result": outcome(lambda mapping=mapping: policy_dict(
                subtitle_layout.LayoutPolicy.from_mapping(mapping)
            )),
        })
    return cases


# ---------------------------------------------------------------- graphemes


GRAPHEME_CASES = [
    ("", True),
    ("abc", True),
    ("a\u0301bc", True),
    ("\U0001F1F9\U0001F1FC", True),
    ("\U0001F468\u200D\U0001F469\u200D\U0001F467", True),
    ("\U0001F44D\U0001F3FD", True),
    ("\U0001F3F4\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F", True),
    ("\u2764\uFE0F", True),
    ("1\uFE0F\u20E3", True),
    ("\u1100\u1161\u11A8", True),
    ("\u0E01\u0E33", True),
    ("\u0600\u0661", True),
    ("a\r\nb", True),
    ("a\rb", True),
    ("a\nb", True),
    ("abc123", True),
    ("ｱｲｳ", True),
    ("\u3000x\u3000", True),
    ("e\u0301\u0302\u0303", True),
    ("\u200Bx", True),
]


def graphemes_section():
    cases = []
    for text, protect in GRAPHEME_CASES:
        cases.append({
            "text": text,
            "protect_format_tags": protect,
            "clusters": list(subtitle_layout.grapheme_clusters(text, protect)),
            "boundaries": list(subtitle_layout.grapheme_boundaries(text, protect)),
            "width_em": [
                subtitle_layout._cluster_width_em(cluster) for cluster in (
                    subtitle_layout.grapheme_clusters(text, protect)
                )
            ],
            "visible": subtitle_layout.visible_grapheme_count(text, protect),
        })
    return cases


WIDTH_CASES = [
    ("Hello world", 22.0, 0.0, 100.0, True),
    ("你好世界", 22.0, 0.0, 100.0, True),
    ("你好world", 22.0, 1.5, 90.0, True),
    ("ＡＢＣ！", 30.0, 0.0, 100.0, True),
    ("\u2764\uFE0F\U0001F44D\U0001F3FD", 44.0, 2.0, 80.0, True),
    ("a\u0301", 22.0, 0.0, 100.0, True),
    ("", 22.0, 0.0, 100.0, True),
    ("\u3000", 22.0, 0.0, 100.0, True),
    ("{\\pos(1,2)}hi", 22.0, 0.0, 100.0, True),
    ("{\\pos(1,2)}hi", 22.0, 0.0, 100.0, False),
]


def widths_section():
    cases = []
    for text, font, spacing, scale, protect in WIDTH_CASES:
        cases.append({
            "text": text,
            "font_px": font,
            "spacing_px": spacing,
            "scale_x": scale,
            "protect_format_tags": protect,
            "width": subtitle_layout.estimate_text_width(
                text, font, spacing, scale, protect
            ),
        })
    return cases


# --------------------------------------------------------------- layout_text


TEXT_CASES = [
    ("", {}),
    ("你好世界", {}),
    ("這是一段很長的中文句子，用來測試字幕換行的行為是否正確。", {}),
    ("這是一段很長的中文句子，用來測試字幕換行的行為是否正確。", {"policy": {"max_width": 200}}),
    ("The quick brown fox jumps over the lazy dog", {}),
    ("The quick brown fox jumps over the lazy dog", {"policy": {"max_width": 120}}),
    ("Hello, world! This is a test.", {"policy": {"max_width": 100}}),
    ("第一行\n第二行", {}),
    ("第一行\n第二行", {"policy": {"keep_manual_breaks": False}}),
    ("第一行\n第二行", {"manual_breaks": [0]}),
    ("請見 https://example.com/a/b 說明", {"policy": {"max_width": 120}}),
    ("版本 v1.2.3 已發布", {"policy": {"max_width": 90}}),
    ("價格 1,234.50 元", {"policy": {"max_width": 80}}),
    ("OpenAI 與 Anthropic", {"protected_terms": ["OpenAI"]}),
    ("{\\pos(10,20)}測試文字", {}),
    ("{\\pos(10,20)}測試文字", {"policy": {"protect_format_tags": False}}),
    ("（開括號在行首）", {"policy": {"max_width": 60}}),
    ("這是一個測試。", {"locked_ranges": [[0, 2]]}),
    ("這是一個測試。", {"locked_ranges": [{"start": 0, "end": 2, "label": "keep"}]}),
    ("Mixed 中英 文字 with spaces", {"policy": {"max_width": 110}}),
    ("ab", {"policy": {"max_width": 5}}),
    ("supercalifragilisticexpialidocious", {"policy": {"max_width": 40}}),
    ("\u2764\uFE0F\U0001F44D\U0001F3FD 表情符號測試", {}),
    ("a\r\nb\rc\nd", {}),
    ("  前後空白  ", {}),
    ("一。二。三。四。五。", {"policy": {"max_width": 70}}),
    ("這是一個很長的測試句子需要換行處理", {"policy": {"max_width": 300, "max_lines": 1}}),
    ("這是一個很長的測試句子需要換行處理", {"policy": {"max_width": 30}}),
    ("test", {"language": ""}),
    ("test", {"language": "en"}),
    ("測試", {"language": "zh"}),
    ("テスト", {"language": None}),
    ("테스트", {}),
    ("{\\an8}上" + "字" * 40, {}),
    ("A B  C   D", {}),
    ("這是一個測試,帶逗號的句子。", {"policy": {"max_width": 150}}),
    ("word " * 30, {"policy": {"max_width": 200}}),
]


def text_section():
    cases = []
    for text, kwargs in TEXT_CASES:
        cases.append({
            "text": text,
            "kwargs": kwargs,
            "result": outcome(lambda text=text, kwargs=kwargs: subtitle_layout.layout_text(
                text, **kwargs
            ).as_dict()),
        })
    return cases


# ----------------------------------------------------------- layout_subtitle


SUBTITLE_CASES = [
        ("你好", "Hello", {"start_ms": 0, "end_ms": 2000}),
        ("這是一段很長的中文句子，用來測試雙語字幕的排版行為。", "This is a long English sentence used to test bilingual layout.",
         {"start_ms": 1000, "end_ms": 3000}),
        ("你好", "Hello", {"start_ms": 1000, "end_ms": 1000}),
        ("你好", "Hello", {"start_ms": 3000, "end_ms": 1000}),
        ("你好", "Hello", {}),
        ("", "", {}),
        ("你好", "", {"start_ms": 0, "end_ms": 500}),
        ("", "Hello", {"start_ms": 0, "end_ms": 9000}),
        ("你好", "Hello", {"start_ms": 0, "end_ms": 2000, "language_mode": "original"}),
        ("你好", "Hello", {"start_ms": 0, "end_ms": 2000, "language_mode": "translated"}),
        ("你好", "Hello", {"start_ms": 0, "end_ms": 2000, "language_mode": "weird"}),
        ("你好", "Hello", {"start_ms": 0, "end_ms": 2000, "language_mode": None}),
        ("來源一\n來源二", "Line one\nLine two", {"start_ms": 0, "end_ms": 4000}),
        ("來源一\n來源二", "Line one\nLine two",
         {"start_ms": 0, "end_ms": 4000, "source_manual_breaks": [2]}),
        ("來源一\n來源二", "Line one\nLine two",
         {"start_ms": 0, "end_ms": 4000, "manual_breaks": [2], "translated_manual_breaks": [4]}),
        ("這是一段很長的中文句子，用來測試雙語字幕的排版行為。", "This is a long English sentence used to test bilingual layout.",
         {"start_ms": 0, "end_ms": 2000, "policy": {"max_total_lines": 2}}),
        ("這是一段很長的中文句子，用來測試雙語字幕的排版行為。", "This is a long English sentence used to test bilingual layout.",
         {"start_ms": 0, "end_ms": 2000, "policy": {"video_height": 100, "max_height_ratio": 0.1}}),
        ("你好", "Hello", {"start_ms": 0, "end_ms": 2000, "locked_ranges": [[0, 1]]}),
        ("你好", "Hello", {"start_ms": "1000", "end_ms": 2500.5}),
        ("你好", "Hello", {"start_ms": 0, "end_ms": 2000, "source_language": "zh",
                           "translated_language": "en"}),
        ("你好", "Hello", {"start_ms": 0, "end_ms": 2000, "translated_language": ""}),
        ("你好", "Hello", {"start_ms": 0, "end_ms": 2000, "translated_language": "fr"}),
        ("你好", "Hello", {"start_ms": 0, "end_ms": 2000, "source_names": ["Vidora"],
                           "translated_names": ["Vidora"], "protected_terms": ["Vidora"]}),
        ("A" * 200, "B" * 200, {"start_ms": None, "end_ms": None}),
        ("短", "Tiny", {"start_ms": 0, "end_ms": 100}),
        ("你好。世界", "Hello. World", {"start_ms": 0, "end_ms": 5000,
                                       "policy": {"max_width": 150}}),
]


SEGMENT_CASES = [
    {"source_text": "你好", "translated_text": "Hello", "start_ms": 0, "end_ms": 1500},
    {"original_text": "你好", "translated_text": "Hello", "start": 10, "end": 20},
    {"text": "你好", "translated_text": "Hello"},
    {"source_text": "你好", "target_text": "Hello", "start_ms": 0, "end_ms": 1000},
    {},
]


def subtitle_section():
    cases = []
    for source, translated, kwargs in SUBTITLE_CASES:
        cases.append({
            "source": source,
            "translated": translated,
            "kwargs": kwargs,
            "result": outcome(
                lambda source=source, translated=translated, kwargs=kwargs:
                subtitle_layout.layout_subtitle(
                    source, translated, **kwargs
                ).as_dict()
            ),
        })
    return cases


def segments_section():
    cases = []
    for segment in SEGMENT_CASES:
        cases.append({
            "segment": segment,
            "result": outcome(lambda segment=segment: subtitle_layout.layout_segment(
                segment, {"max_width": 200}
            ).as_dict()),
        })
    return cases


# ---------------------------------------------------------------- wrap_lines

WRAP_CASES = [
    ("這是一段很長的中文句子，用來測試字幕換行的行為是否正確。", 200, {}),
    ("The quick brown fox jumps over the lazy dog", 150, {}),
    ("你好", 640, {"font_px": 48, "spacing_px": 2, "scale_x": 80}),
    ("你好，世界", 100, {"protect_format_tags": False}),
    ("第一行\n第二行", 640, {}),
    ("Vidora is great", 120, {"protected_terms": ["Vidora"]}),
]


def wrap_section():
    cases = []
    for text, max_width, kwargs in WRAP_CASES:
        cases.append({
            "text": text,
            "max_width": max_width,
            "kwargs": kwargs,
            "result": outcome(lambda text=text, max_width=max_width, kwargs=kwargs: {
                "lines": list(subtitle_layout.wrap_lines(text, max_width, **kwargs)),
                "text": subtitle_layout.wrap_text(text, max_width, **kwargs),
            }),
        })
    return cases


LANGUAGE_MODE_CASES = ["bilingual", "original", "translated", "BILINGUAL", " Original ",
                       "", None, "auto", 7]


def language_mode_section():
    cases = []
    for value in LANGUAGE_MODE_CASES:
        cases.append({"mode": value, "result": outcome(
            lambda value=value: subtitle_layout.normalize_language_mode(value)
        )})
    return cases


def build_layout():
    return {
        "constants": constants_section(),
        "policy": policy_section(),
        "graphemes": graphemes_section(),
        "widths": widths_section(),
        "text": text_section(),
        "subtitle": subtitle_section(),
        "segments": segments_section(),
        "wrap": wrap_section(),
        "language_mode": language_mode_section(),
    }


# --------------------------------------------------------------- segmentation


def segmentation_constants():
    return {
        "default_max_seconds": segmentation.DEFAULT_MAX_SECONDS,
        "default_max_width": segmentation.DEFAULT_MAX_WIDTH,
        "min_piece_ms": segmentation.MIN_PIECE_MS,
        "max_pieces_per_cue": segmentation.MAX_PIECES_PER_CUE,
        "rank_penalty": {str(key): value for key, value in segmentation._RANK_PENALTY.items()},
    }


SPLIT_TEXT_CASES = [
    ("", 1, None),
    ("", 3, None),
    ("你好世界", 1, None),
    ("這是一段很長的中文句子，用來測試字幕分段的行為是否正確。", 2, None),
    ("這是一段很長的中文句子，用來測試字幕分段的行為是否正確。", 3, None),
    ("The quick brown fox jumps over the lazy dog.", 2, None),
    ("The quick brown fox jumps over the lazy dog.", 4, None),
    ("第一句。第二句！第三句？", 3, None),
    ("第一句。第二句！第三句？", 2, [3, 1]),
    ("Mr. Smith went to Washington.", 2, None),
    ("這是一個沒有標點的很長句子需要被強制切開處理才行", 3, None),
    ("a b c d e f g h", 4, None),
    ("中文English混合測試句子", 3, [1, 2]),
    ("一二三四五六七八九十", 5, None),
    ("Hello, world! How are you?", 3, None),
    ("短", 5, None),
]


def splits_section():
    cases = []
    for text, count, weights in SPLIT_TEXT_CASES:
        cases.append({
            "text": text,
            "count": count,
            "weights": weights,
            "result": outcome(lambda text=text, count=count, weights=weights:
                              segmentation.split_text(text, count, weights)),
        })
    return cases


CUE_CASES = [
    ({"id": 7, "source_text": "這是一段很長的中文句子，用來測試字幕分段的行為是否正確。",
      "translated_text": "This is a long sentence used to test the splitter.",
      "start_ms": 0, "end_ms": 4000}, 7.0, 68),
    ({"id": "x", "source_text": "The quick brown fox jumps over the lazy dog.",
      "translated_text": "敏捷的棕色狐狸跳過懶惰的狗。",
      "start_ms": 1000, "end_ms": 6000}, 7.0, 68),
    ({"source_text": "短句", "translated_text": "", "start_ms": 0, "end_ms": 700}, 7.0, 68),
    ({"source_text": "這是一段很長的中文句子，用來測試字幕分段的行為是否正確。",
      "translated_text": "This is a long sentence.", "start_ms": 0, "end_ms": 4000}, 2.0, 68),
    ({"source_text": "這是一段很長的中文句子，用來測試字幕分段的行為是否正確。",
      "translated_text": "This is a long sentence.", "start_ms": 0, "end_ms": 4000}, 7.0, 12),
    ({"source_text": "", "translated_text": "", "start_ms": 0, "end_ms": 1000}, 7.0, 68),
    ({"source_text": "一二三四五六七八九十", "translated_text": "0123456789",
      "start_ms": 500, "end_ms": 1500}, 7.0, 4),
    ({"source_text": "a b c d e f g h i j", "translated_text": "甲 乙 丙 丁",
      "start_ms": 0, "end_ms": 10000}, 1.0, 68),
    ({"source_text": "這是一個測試。", "translated_text": "This is a test.",
      "start_ms": 0, "end_ms": 600}, -1.0, 1),
    ({"source_text": "第一句。第二句！第三句？",
      "translated_text": "One. Two! Three?", "start_ms": 0, "end_ms": 3000}, 100.0, 1000),
    ({"source_text": "無翻譯的分段測試，需要切成好幾段才行。", "translated_text": "",
      "start_ms": 200, "end_ms": 5000}, 7.0, 20),
    ({"source_text": "", "translated_text": "Only translation here, split it please.",
      "start_ms": 300, "end_ms": 5000}, 7.0, 20),
    ({"source_text": "文字", "translated_text": "text", "start_ms": "1000", "end_ms": "2000"},
     7.0, 68),
    ({"source_text": "文字", "translated_text": "text", "start_ms": 0, "end_ms": 0}, 7.0, 68),
    ({"source_text": "倒轉時間", "translated_text": "reversed", "start_ms": 5000, "end_ms": 1000},
     7.0, 68),
    ({"source_text": "壞時間", "translated_text": "bad", "start_ms": "x", "end_ms": "y"},
     7.0, 68),
    ({"source_text": "帶詞時間的分段測試句子。", "translated_text": "with word timings.",
      "start_ms": 0, "end_ms": 4000,
      "word_timings": [{"word": "帶", "start_ms": 0, "end_ms": 500},
                       {"word": "詞", "start_ms": 500, "end_ms": 900},
                       {"word": "時間", "start_ms": 900, "end_ms": 1500}]}, 7.0, 10),
]


def cues_section():
    cases = []
    for cue, max_seconds, max_width in CUE_CASES:
        cases.append({
            "cue": cue,
            "max_seconds": max_seconds,
            "max_width": max_width,
            "result": outcome(lambda cue=cue, s=max_seconds, w=max_width:
                              segmentation.split_cue(cue, max_seconds=s, max_width=w)),
        })
    return cases


SEGMENT_INPUTS = [
    [{"id": "a", "source_text": "第一句。第二句！", "translated_text": "One. Two!",
      "start_ms": 0, "end_ms": 3000}],
    [{"id": "a", "source_text": "這是一段很長的中文句子，用來測試字幕分段的行為是否正確。",
      "translated_text": "This is a long sentence.", "start_ms": 0, "end_ms": 5000}],
    [{"id": "a", "source_text": "一", "translated_text": "x", "start_ms": 0, "end_ms": 1},
     {"id": "b", "source_text": "", "translated_text": "", "start_ms": 5, "end_ms": 9}],
    [],
]


def segments_split_section():
    cases = []
    for segments in SEGMENT_INPUTS:
        cases.append({
            "segments": segments,
            "result": outcome(lambda segments=segments:
                              segmentation.split_segments(segments)),
        })
    return cases


DISPLAY_WIDTH_CASES = [
    "", "abc", "你好", "你好world", "ＡＢＣ", "ａｂｃ", "\u2764\uFE0F", "\U0001F44D\U0001F3FD",
    "a\u0301", "\u3000", "\uFF01", "\u30A2\u30A4\u30A6", "가", "a b",
    "\U0001F1F9\U0001F1FC", "x\r\ny", "\u3000\u3000",
]


def display_width_section():
    return [
        {"text": text, "width": segmentation.display_width(text)}
        for text in DISPLAY_WIDTH_CASES
    ]


def boundary_ranks_section():
    texts = [
        "第一句。第二句！",
        "The quick brown fox.",
        "Mr. Smith went to Washington.",
        "a,b;c:d",
        "x y  z",
        "沒有標點的句子",
        "3.14 是圓周率",
        "「引號。」後面",
        "a\nb\nc",
        "U.S. Army",
        "e.g. 例子",
        "編號 1. 第二項",
    ]
    return [
        {"text": text, "ranks": {str(key): value for key, value in
                                 segmentation._boundary_ranks(text).items()}}
        for text in texts
    ]


def build_segmentation():
    return {
        "constants": segmentation_constants(),
        "splits": splits_section(),
        "cues": cues_section(),
        "segments": segments_split_section(),
        "display_width": display_width_section(),
        "boundary_ranks": boundary_ranks_section(),
    }


def render(document):
    return json.dumps(document, ensure_ascii=False, indent=1, sort_keys=True) + "\n"


def main(argv):
    check = "--check" in argv
    documents = {
        LAYOUT: build_layout(),
        SEGMENTS: build_segmentation(),
    }
    status = 0
    for path, document in documents.items():
        body = render(document)
        if check:
            try:
                with open(path, encoding="utf-8") as handle:
                    current = handle.read()
            except OSError as error:
                print(f"missing fixture: {error}", file=sys.stderr)
                status = 1
                continue
            if current != body:
                print(f"{path} is stale; rerun scripts/export_text.py", file=sys.stderr)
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
