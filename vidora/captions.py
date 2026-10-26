import json
import re
import unicodedata
from collections.abc import Mapping


TIMECODE = re.compile(
    r"(?:(\d{1,2}):)?(\d{1,2}):(\d{2})[,.](\d{1,3})\s*-->\s*"
    r"(?:(\d{1,2}):)?(\d{1,2}):(\d{2})[,.](\d{1,3})"
)

# Shown wherever Chinese is requested but no translation exists. The source
# text is never substituted for it, so a translated file cannot look complete
# while it still contains untranslated cues.
MISSING_TRANSLATION = "（尚未翻譯）"
_SOURCE_CJK_CHAR = re.compile(r"[\u3000-\u30ff\u3400-\u9fff\uf900-\ufaff\uff00-\uffef\uac00-\ud7af]")
_SOURCE_PUNCTUATION_BEFORE = re.compile(r"^[,.;:!?%…—–、。，；：！？）】」』)\]}]")
_SOURCE_PUNCTUATION_AFTER = re.compile(r"[(\[{（「『【]$")


def _time_ms(hours, minutes, seconds, fraction):
    millis = int((fraction + "000")[:3])
    return ((int(hours or 0) * 60 + int(minutes)) * 60 + int(seconds)) * 1000 + millis


def parse_transcript(text, media_format="", duration_ms=0):
    """Parse Vidora JSON segments, WebVTT, SRT, or plain transcript text."""
    extension = media_format.lower().rsplit(".", 1)[-1]
    stripped = text.lstrip("\ufeff\n\r \t")
    if extension == "json" or stripped.startswith(("[", "{")):
        payload = json.loads(stripped)
        if isinstance(payload, dict):
            payload = payload.get("segments", payload.get("transcript", []))
        if not isinstance(payload, list):
            raise ValueError("JSON 字幕必須是 segments 陣列。")
        segments = []
        for item in payload:
            if not isinstance(item, dict):
                continue
            start = item.get("start_ms")
            end = item.get("end_ms")
            if start is None:
                start = int(float(item.get("start", 0)) * 1000)
            if end is None:
                end = int(float(item.get("end", float(start) / 1000 + 2)) * 1000)
            segment = {
                "start_ms": int(start),
                "end_ms": int(end),
                "source_text": str(item.get("source_text", item.get("original_text", item.get("text", "")))),
                "translated_text": str(item.get("translated_text", item.get("translation", ""))),
            }
            for key in ("id", "ordinal", "word_timings", "speaker"):
                if key in item:
                    segment[key] = item[key]
            segments.append(segment)
        return _normalize(segments)

    cues = []
    current = None
    for line in stripped.replace("\r\n", "\n").replace("\r", "\n").split("\n"):
        match = TIMECODE.search(line)
        if match:
            if current and current["text"]:
                cues.append(current)
            groups = match.groups()
            current = {
                "start_ms": _time_ms(*groups[:4]),
                "end_ms": _time_ms(*groups[4:]),
                "text": [],
            }
        elif current is not None:
            value = line.strip()
            if value and not value.isdigit() and not value.startswith(("NOTE", "STYLE")):
                current["text"].append(value)
            elif not value and current["text"]:
                cues.append(current)
                current = None
    if current and current["text"]:
        cues.append(current)
    if cues:
        return _normalize([
            {"start_ms": cue["start_ms"], "end_ms": cue["end_ms"], "source_text": "\n".join(cue["text"])}
            for cue in cues
        ])

    paragraphs = [part.strip() for part in re.split(r"\n\s*\n", stripped) if part.strip()]
    if not paragraphs and stripped.strip():
        paragraphs = [stripped.strip()]
    if not paragraphs:
        raise ValueError("找不到字幕內容。請使用 SRT、VTT、JSON 或文字檔。")
    end = max(1000, int(duration_ms) or 60000)
    return _normalize([
        {"start_ms": 0, "end_ms": end, "source_text": "\n".join(paragraphs)}
    ])


def _normalize(segments):
    result = []
    for item in segments[:20000]:
        start = max(0, int(item.get("start_ms", 0)))
        end = max(start + 1, int(item.get("end_ms", start + 2000)))
        source = str(item.get("source_text", "")).strip()
        translated = str(item.get("translated_text", "")).strip()
        speaker = str(item.get("speaker") or "").strip()
        if source or translated:
            segment = {
                "start_ms": start,
                "end_ms": end,
                "source_text": source,
                "translated_text": translated,
            }
            if speaker:
                segment["speaker"] = speaker[:40]
            if item.get("id") is not None:
                segment["id"] = item["id"]
            if item.get("ordinal") is not None:
                try:
                    segment["ordinal"] = int(item["ordinal"])
                except (TypeError, ValueError):
                    pass
            if isinstance(item.get("word_timings"), list):
                segment["word_timings"] = item["word_timings"]
            result.append(segment)
    if not result:
        raise ValueError("字幕檔沒有可匯入的文字片段。")
    return result


def _speaker_prefix(text, speaker):
    """Prefix a cue's first line with its diarized speaker label."""
    label = str(speaker or "").strip()
    value = str(text or "")
    if not label or not value.strip():
        return value
    return f"{label}: {value}"


def format_timestamp(ms, srt=False):
    ms = max(0, int(ms))
    hours, remainder = divmod(ms, 3_600_000)
    minutes, remainder = divmod(remainder, 60_000)
    seconds, millis = divmod(remainder, 1000)
    separator = "," if srt else "."
    return f"{hours:02}:{minutes:02}:{seconds:02}{separator}{millis:03}"


ASS_FONT_SCALE = 1.9
ASS_POSITION_ALIGNMENT = {"bottom": 2, "middle": 5, "top": 8}


def _ass_color(value, fallback="#ffffff"):
    """``#rrggbb`` to ASS ``&HAABBGGRR`` (fully opaque)."""
    text = str(value or "").strip()
    if len(text) == 4 and text.startswith("#"):
        text = "#" + "".join(character * 2 for character in text[1:])
    if len(text) != 7 or not text.startswith("#"):
        text = fallback
    try:
        red, green, blue = (int(text[index:index + 2], 16) for index in (1, 3, 5))
    except ValueError:
        text = fallback
        red, green, blue = (int(text[index:index + 2], 16) for index in (1, 3, 5))
    return f"&H00{blue:02X}{green:02X}{red:02X}"


def _ass_background(value, opacity):
    """The caption box as ``&HAABBGGRR``; ASS alpha 00 is opaque."""
    base = _ass_color(value, "#111827")
    try:
        percent = min(100.0, max(0.0, float(opacity)))
    except (TypeError, ValueError):
        percent = 78.0
    alpha = int(round((100.0 - percent) / 100.0 * 255))
    return "&H" + f"{alpha:02X}" + base[4:]


# The outline/shadow group is bounded on both sides so a stored value can never
# produce a file the player refuses to draw (G07).
MAX_OUTLINE = 6
MAX_SHADOW = 6
DEFAULT_OUTLINE = 1
DEFAULT_SHADOW = 0
BORDER_STYLES = {"outline": 1, "box": 3}

# One validated style schema, shared by the stored settings, the ASS export and
# the interface. Every field names the ASS column it feeds so a value can never
# be accepted in one place and ignored in another (G07).
#   group: the six parameter groups the plan lists
#   key:   the settings key, and the id suffix of the control that edits it
#   ass:   the ASS style column, or "" when the field shapes another column
CAPTION_STYLE_SCHEMA = (
    {"group": "text", "key": "font_family", "type": "text", "default": "Arial",
     "max_length": 64, "ass": "Fontname", "safe_name": True, "label": "字型"},
    # 12-48 keeps the previously stored range, and scales to 23-91 in ASS.
    {"group": "text", "key": "font_size", "type": "int", "default": 22, "min": 12, "max": 48,
     "ass": "Fontsize", "label": "字級", "scale": ASS_FONT_SCALE},
    {"group": "text", "key": "bold", "type": "bool", "default": False, "ass": "Bold", "label": "粗體"},
    {"group": "text", "key": "italic", "type": "bool", "default": False, "ass": "Italic", "label": "斜體"},
    {"group": "text", "key": "underline", "type": "bool", "default": False, "ass": "Underline", "label": "底線"},
    {"group": "text", "key": "strikeout", "type": "bool", "default": False, "ass": "StrikeOut", "label": "刪除線"},
    {"group": "colour", "key": "font_color", "type": "colour", "default": "#ffffff",
     "ass": "PrimaryColour", "label": "主要顏色"},
    {"group": "colour", "key": "secondary_color", "type": "colour", "default": "#0000ff",
     "ass": "SecondaryColour", "label": "次要顏色"},
    {"group": "colour", "key": "outline_color", "type": "colour", "default": "#000000",
     "ass": "OutlineColour", "label": "描邊顏色"},
    {"group": "colour", "key": "background_color", "type": "colour", "default": "#111827",
     "ass": "BackColour", "label": "背景顏色"},
    {"group": "colour", "key": "background_opacity", "type": "int", "default": 78, "min": 0, "max": 100,
     "ass": "BackColour", "label": "背景透明度", "suffix": "%"},
    {"group": "outline", "key": "border_style", "type": "choice", "default": "box",
     "choices": [("box", "背景方框"), ("outline", "文字描邊")], "ass": "BorderStyle", "label": "邊框樣式"},
    {"group": "outline", "key": "outline_width", "type": "int", "default": DEFAULT_OUTLINE,
     "min": 0, "max": MAX_OUTLINE, "ass": "Outline", "label": "描邊寬度"},
    {"group": "outline", "key": "shadow_depth", "type": "int", "default": DEFAULT_SHADOW,
     "min": 0, "max": MAX_SHADOW, "ass": "Shadow", "label": "陰影深度"},
    {"group": "placement", "key": "caption_alignment", "type": "int", "default": 2, "min": 1, "max": 9,
     "ass": "Alignment", "label": "九宮格位置"},
    {"group": "placement", "key": "margin_l", "type": "int", "default": 60, "min": 0, "max": 400,
     "ass": "MarginL", "label": "左邊距"},
    {"group": "placement", "key": "margin_r", "type": "int", "default": 60, "min": 0, "max": 400,
     "ass": "MarginR", "label": "右邊距"},
    {"group": "placement", "key": "margin_v", "type": "int", "default": 55, "min": 0, "max": 400,
     "ass": "MarginV", "label": "垂直邊距"},
    {"group": "scale", "key": "scale_x", "type": "int", "default": 100, "min": 10, "max": 200,
     "ass": "ScaleX", "label": "水平縮放", "suffix": "%"},
    {"group": "scale", "key": "scale_y", "type": "int", "default": 100, "min": 10, "max": 200,
     "ass": "ScaleY", "label": "垂直縮放", "suffix": "%"},
    {"group": "scale", "key": "spacing", "type": "int", "default": 0, "min": -20, "max": 40,
     "ass": "Spacing", "label": "字元間距"},
    {"group": "scale", "key": "rotation", "type": "int", "default": 0, "min": -180, "max": 180,
     "ass": "Angle", "label": "旋轉"},
    {"group": "advanced", "key": "style_name", "type": "text", "default": "Default", "max_length": 32,
     "ass": "Name", "safe_name": True, "label": "樣式名稱"},
    {"group": "advanced", "key": "encoding", "type": "int", "default": 1, "min": 0, "max": 255,
     "ass": "Encoding", "label": "編碼"},
    {"group": "advanced", "key": "inline_font_scale", "type": "bool", "default": False, "ass": "",
     "label": "允許文字內的 {\\fs} 覆寫字級"},
)
CAPTION_STYLE_GROUPS = ("text", "colour", "outline", "placement", "scale", "advanced")
# Braces start an ASS override block, so an authored "{" must not become one.
# A lone backslash is harmless outside those blocks and is left as written.
ASS_CHARACTER_ESCAPES = str.maketrans({"{": "\\{", "}": "\\}"})


def style_schema():
    """The style schema for the interface, so its controls match this server."""
    return {
        "groups": list(CAPTION_STYLE_GROUPS),
        "fields": [
            {key: value for key, value in field.items() if key != "scale"}
            for field in CAPTION_STYLE_SCHEMA
        ],
    }


def bounded_int(value, default, low, high):
    try:
        return max(low, min(high, int(float(value))))
    except (TypeError, ValueError):
        return default


def bounded_bool(value):
    if isinstance(value, str):
        return value.strip().lower() in {"1", "true", "yes", "on"}
    return bool(value)


_COLOUR = re.compile(r"^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$")


def bounded_colour(value, default):
    text = str(value or "").strip()
    return text.lower() if _COLOUR.fullmatch(text) else default


def bounded_text(value, default, limit):
    text = " ".join(str(value if value is not None else "").split())[:limit]
    return text or default


# A comma would add a column to the ASS style line, and braces would open an
# override block, so the two name fields cannot contain them.
ASS_NAME_FORBIDDEN = str.maketrans({",": "", "{": "", "}": "", "\\": ""})


def bounded_name(value, default, limit):
    text = bounded_text(value, default, limit).translate(ASS_NAME_FORBIDDEN)
    return text.strip() or default


def clean_caption_style(settings):
    """Validate every style field, in the order the schema lists them.

    Bounds are enforced here rather than in the interface, so a value that the
    server accepted is exactly the value the ASS file receives.
    """
    settings = settings or {}
    style = {}
    for field in CAPTION_STYLE_SCHEMA:
        key, default = field["key"], field["default"]
        if field["type"] == "int":
            style[key] = bounded_int(settings.get(key), default, field["min"], field["max"])
        elif field["type"] == "bool":
            style[key] = bounded_bool(settings.get(key, default))
        elif field["type"] == "colour":
            style[key] = bounded_colour(settings.get(key), default)
        elif field["type"] == "choice":
            choices = [value for value, _ in field["choices"]]
            chosen = str(settings.get(key) or "").strip().lower()
            style[key] = chosen if chosen in choices else default
        elif field.get("safe_name"):
            style[key] = bounded_name(settings.get(key), default, field.get("max_length", 64))
        else:
            style[key] = bounded_text(settings.get(key), default, field.get("max_length", 64))
    # A video saved before the nine-grid existed keeps its top/middle/bottom
    # choice; from then on the alignment is the value that is stored.
    style["caption_alignment"] = alignment_from_settings(settings)
    style["position"] = alignment_position(style["caption_alignment"])
    return style


POSITION_ALIGNMENT_DEFAULT = {"bottom": 2, "middle": 5, "top": 8}


def alignment_from_settings(settings):
    """The stored nine-grid alignment, or the legacy position choice."""
    settings = settings or {}
    fallback = POSITION_ALIGNMENT_DEFAULT.get(
        str(settings.get("position") or "").strip().lower(), 2,
    )
    raw = settings.get("caption_alignment")
    if raw in (None, ""):
        return fallback
    return bounded_int(raw, fallback, 1, 9)


def border_style_value(value):
    """``1`` (outline and shadow) or ``3`` (opaque box); ``3`` is the default."""
    return BORDER_STYLES.get(str(value or "").strip().lower(), 3)


# ASS alignment 1-3 sit at the bottom, 4-6 in the middle and 7-9 at the top.
CAPTION_ALIGNMENT_POSITION = {
    1: "bottom", 2: "bottom", 3: "bottom",
    4: "middle", 5: "middle", 6: "middle",
    7: "top", 8: "top", 9: "top",
}


def alignment_position(alignment):
    return CAPTION_ALIGNMENT_POSITION.get(bounded_int(alignment, 2, 1, 9), "bottom")


def ass_style(settings=None):
    """Map the stored caption style onto the ASS style columns.

    Every field of :data:`CAPTION_STYLE_SCHEMA` that names an ASS column is
    taken from the validated value, so the exported file, a burned-in copy and
    the on-screen presentation all start from the same numbers (G07).
    """
    style = clean_caption_style(settings)
    result = {}
    for field in CAPTION_STYLE_SCHEMA:
        column = field.get("ass")
        if not column:
            continue
        value = style[field["key"]]
        if field["type"] == "bool":
            # ASS uses -1 for "on" and 0 for "off".
            result[column] = -1 if value else 0
        elif field["type"] == "colour":
            result[column] = _ass_color(value, field["default"])
        elif field["key"] == "border_style":
            result[column] = border_style_value(value)
        elif field["key"] == "background_opacity":
            continue  # applied with the background colour below
        elif field.get("scale"):
            result[column] = int(round(value * field["scale"]))
        else:
            result[column] = value
    # The background box is the one column that needs two settings at once.
    result["BackColour"] = _ass_background(style["background_color"], style["background_opacity"])
    return result


_MISSING_LAYOUT_VALUE = object()


def _layout_value(value, key, default=None):
    if isinstance(value, Mapping):
        return value.get(key, default)
    return getattr(value, key, default)


def _layout_lines(value):
    if value is None:
        return None
    if isinstance(value, str):
        return [value]
    if isinstance(value, (list, tuple)):
        return [str(item) for item in value]
    return None


def _layout_candidates(layout):
    """Normalise one approved result, a stored row, or an ordered collection."""
    if layout is None:
        return []
    if isinstance(layout, Mapping):
        nested = layout.get("layout_json")
        if isinstance(nested, Mapping):
            nested_candidates = _layout_candidates(nested)
            if nested_candidates:
                return nested_candidates
        for key in ("layouts", "layout_results", "results", "cues", "segments", "items"):
            value = layout.get(key)
            if isinstance(value, (list, tuple)):
                return list(value)
        # A mapping keyed by cue id is a convenient persisted/JSON form.  Do
        # not mistake the nested ``source``/``translated`` mappings for it.
        if not any(key in layout for key in (
            "source_lines", "translated_lines", "source", "translated",
            "layout_json", "source_text", "translated_text",
        )):
            values = [value for value in layout.values() if isinstance(value, Mapping)]
            if values and len(values) == len(layout):
                return values
        return [layout]
    if isinstance(layout, (list, tuple)):
        return list(layout)
    return [layout]


def _layout_lines_for(value, language):
    """Return exact approved fragments, never rebuilding them from grapheme indexes."""
    detail = _layout_value(value, language, _MISSING_LAYOUT_VALUE)
    raw = _MISSING_LAYOUT_VALUE
    lines = _MISSING_LAYOUT_VALUE
    if detail is not _MISSING_LAYOUT_VALUE:
        raw = _layout_value(detail, "raw_lines", _MISSING_LAYOUT_VALUE)
        lines = _layout_value(detail, "lines", _MISSING_LAYOUT_VALUE)
    # Persisted rows retain exact fragments inside layout_json; prefer those
    # over trimmed denormalized display lines after a database round-trip.
    if raw is _MISSING_LAYOUT_VALUE:
        nested = _layout_value(value, "layout_json", _MISSING_LAYOUT_VALUE)
        if isinstance(nested, Mapping) and nested is not value:
            nested_detail = _layout_value(nested, language, _MISSING_LAYOUT_VALUE)
            if nested_detail is not _MISSING_LAYOUT_VALUE:
                raw = _layout_value(nested_detail, "raw_lines", _MISSING_LAYOUT_VALUE)
                if lines is _MISSING_LAYOUT_VALUE:
                    lines = _layout_value(nested_detail, "lines", _MISSING_LAYOUT_VALUE)
    if raw is _MISSING_LAYOUT_VALUE:
        raw = _layout_value(value, f"{language}_raw_lines", _MISSING_LAYOUT_VALUE)
    if lines is _MISSING_LAYOUT_VALUE:
        lines = _layout_value(value, f"{language}_lines", _MISSING_LAYOUT_VALUE)
    if raw is not _MISSING_LAYOUT_VALUE:
        raw_lines = _layout_lines(raw)
        if raw_lines is not None and (raw_lines or lines is _MISSING_LAYOUT_VALUE):
            return raw_lines
    if lines is not _MISSING_LAYOUT_VALUE:
        return _layout_lines(lines)
    nested = _layout_value(value, "layout_json", _MISSING_LAYOUT_VALUE)
    if isinstance(nested, Mapping) and nested is not value:
        return _layout_lines_for(nested, language)
    return None


def _layout_identity(value):
    cue_id = _layout_value(value, "cue_id")
    if cue_id is None:
        cue_id = _layout_value(value, "id")
    ordinal = _layout_value(value, "ordinal")
    return cue_id, ordinal


def _select_layout_for_segment(layout, segment, index):
    candidates = _layout_candidates(layout)
    if not candidates:
        return None
    segment_id = _layout_value(segment, "id")
    if segment_id is None:
        segment_id = _layout_value(segment, "cue_id")
    segment_ordinal = _layout_value(segment, "ordinal")
    if segment_id is not None:
        for candidate in candidates:
            candidate_id, _ = _layout_identity(candidate)
            if candidate_id is not None and str(candidate_id) == str(segment_id):
                return candidate
    if segment_ordinal is not None:
        for candidate in candidates:
            _, candidate_ordinal = _layout_identity(candidate)
            if candidate_ordinal is not None and str(candidate_ordinal) == str(segment_ordinal):
                return candidate
    unkeyed = [candidate for candidate in candidates if _layout_identity(candidate) == (None, None)]
    if len(candidates) == 1 and index == 0 and segment_id is None and segment_ordinal is None:
        return candidates[0]
    if len(unkeyed) == len(candidates) and index < len(candidates):
        return candidates[index]
    return None


def _approved_segment_texts(segment, layout, index):
    """Return ``(source, translated, matched)`` for an approved cue layout."""
    candidate = _select_layout_for_segment(layout, segment, index)
    if candidate is None:
        return None, None, False
    values = {}
    for language in ("source", "translated"):
        lines = _layout_lines_for(candidate, language)
        if not lines:
            # A single-language layout has no approved lines for the other
            # field. Explicit overrides must still retain that live cue text.
            original_key = f"{language}_text"
            values[language] = str(_layout_value(segment, original_key, "") or "").strip()
        else:
            values[language] = "\n".join(lines)
    return values["source"], values["translated"], True


def _coalesce_layout(layout=None, approved_layout=None, layout_result=None):
    return layout if layout is not None else (
        approved_layout if approved_layout is not None else layout_result
    )


def _source_ends_with_cjk(text):
    for character in reversed(text):
        if _SOURCE_CJK_CHAR.search(character):
            return True
        if not _SOURCE_PUNCTUATION_BEFORE.match(character):
            return False
    return False


def _join_source_words(words):
    text = ""
    for word in words:
        if text and not (
            _SOURCE_PUNCTUATION_AFTER.search(text)
            or _SOURCE_PUNCTUATION_BEFORE.match(word)
            or (_source_ends_with_cjk(text) and _SOURCE_CJK_CHAR.search(word[0]))
        ):
            text += " "
        text += word
    return text


def _source_text_for_word_ranges(segment, ranges):
    word_timings = segment.get("word_timings")
    if not ranges or not isinstance(word_timings, list):
        return None
    intervals = []
    for item in ranges:
        try:
            word_start = int(item["word_start"])
            word_end = int(item["word_end"])
        except (KeyError, TypeError, ValueError):
            return None
        if word_start < 0 or word_end < word_start or word_end >= len(word_timings):
            return None
        intervals.append((word_start, word_end))
    intervals.sort()
    merged = []
    for word_start, word_end in intervals:
        if merged and word_start <= merged[-1][1] + 1:
            merged[-1] = (merged[-1][0], max(merged[-1][1], word_end))
        else:
            merged.append((word_start, word_end))
    words = []
    for word_start, word_end in merged:
        for item in word_timings[word_start:word_end + 1]:
            if not isinstance(item, dict):
                return None
            word = str(item.get("text") or "").strip()
            if not word:
                return None
            words.append(word)
    text = _join_source_words(words)
    return text or None


def _independent_translation_records(segments, translation_cues, language):
    if not translation_cues:
        return None
    by_id = {str(segment.get("id")): segment for segment in segments if segment.get("id") is not None}
    represented = set()
    cue_sources = []
    fallback_source_keys = set()
    for cue in translation_cues:
        raw_source_ids = cue.get("source_segment_ids")
        source_ids = [str(value) for value in raw_source_ids] if isinstance(raw_source_ids, list) else []
        sources = [by_id[source_id] for source_id in source_ids if source_id in by_id]
        if not sources:
            sources = [segment for segment in segments
                       if int(segment.get("start_ms", 0)) < int(cue["end_ms"])
                       and int(segment.get("end_ms", 0)) > int(cue["start_ms"])]
        represented.update(str(source.get("id")) for source in sources if source.get("id") is not None)
        ranges_by_id = {}
        raw_ranges = cue.get("source_word_ranges")
        if isinstance(raw_ranges, list):
            for item in raw_ranges:
                if isinstance(item, dict) and item.get("segment_id") is not None:
                    ranges_by_id.setdefault(str(item["segment_id"]), []).append(item)
        resolved_sources = []
        for source in sources:
            source_id = source.get("id")
            key = ("segment", str(source_id)) if source_id is not None else ("object", id(source))
            source_text = str(source.get("source_text", "")).strip()
            matched_text = _source_text_for_word_ranges(
                source, ranges_by_id.get(str(source_id), []) if source_id is not None else [],
            )
            if not matched_text:
                fallback_source_keys.add(key)
            resolved_sources.append((
                key, source_text, matched_text, str(source.get("speaker") or "").strip(),
            ))
        cue_sources.append((cue, resolved_sources))

    fallback_sources_emitted = set()
    records = []
    for cue, sources in cue_sources:
        translated_text = str(cue.get("text", "")).strip()
        labels = {item[3] for item in sources if item[3]}
        cue_speaker = labels.pop() if len(labels) == 1 else ""
        if language == "translated":
            text = _speaker_prefix(translated_text, cue_speaker)
        else:
            source_parts = []
            for key, source_text, matched_text, source_speaker in sources:
                if key in fallback_source_keys:
                    if key not in fallback_sources_emitted:
                        if source_text:
                            source_parts.append(_speaker_prefix(source_text, source_speaker))
                        fallback_sources_emitted.add(key)
                elif matched_text:
                    source_parts.append(_speaker_prefix(matched_text, source_speaker))
            source_text = "\n".join(source_parts)
            translated = _speaker_prefix(translated_text, cue_speaker) if translated_text else ""
            text = "\n".join(part for part in (source_text, translated) if part)
        if text:
            records.append((int(cue["start_ms"]), int(cue["end_ms"]), text))
    if language != "translated":
        for segment in segments:
            segment_id = str(segment.get("id")) if segment.get("id") is not None else None
            if segment_id not in represented:
                speaker = str(segment.get("speaker") or "").strip()
                source = _speaker_prefix(segment.get("source_text", ""), speaker)
                translated = _speaker_prefix(
                    str(segment.get("translated_text", "")).strip() or MISSING_TRANSLATION,
                    speaker,
                )
                text = source if language == "original" else "\n".join(part for part in (source, translated) if part)
                if text:
                    records.append((int(segment["start_ms"]), int(segment["end_ms"]), text))
    elif len(represented) < len(segments):
        for segment in segments:
            segment_id = str(segment.get("id")) if segment.get("id") is not None else None
            if segment_id is not None and segment_id not in represented:
                source = str(segment.get("source_text", "")).strip()
                if source:
                    speaker = str(segment.get("speaker") or "").strip()
                    records.append((
                        int(segment["start_ms"]), int(segment["end_ms"]),
                        _speaker_prefix(MISSING_TRANSLATION, speaker),
                    ))
    return sorted(records, key=lambda record: (record[0], record[1]))


def export_captions(segments, fmt="vtt", language="bilingual", style=None,
                    layout=None, approved_layout=None, layout_result=None, translation_cues=None):
    approved = _coalesce_layout(layout, approved_layout, layout_result)
    if fmt.lower() == "ass":
        return export_ass(
            segments, language, style, layout=approved, translation_cues=translation_cues,
        )
    srt = fmt.lower() == "srt"
    separator = " --> "
    independent = _independent_translation_records(segments, translation_cues, language)
    cues = []
    if independent is not None and language != "original" and approved is None:
        records = independent
    else:
        records = []
        for index, segment in enumerate(segments):
            if approved is None:
                source = str(segment.get("source_text", "")).strip()
                translated = str(segment.get("translated_text", "")).strip()
            else:
                source, translated, matched = _approved_segment_texts(segment, approved, index)
                if not matched:
                    source = str(segment.get("source_text", "")).strip()
                    translated = str(segment.get("translated_text", "")).strip()
            speaker = str(segment.get("speaker") or "").strip()
            if language == "original":
                content = source
            elif language == "translated":
                content = translated or (MISSING_TRANSLATION if source else "")
            else:
                content = "\n".join(text for text in (
                    source, translated or (MISSING_TRANSLATION if source else ""),
                ) if text)
            if content:
                content = _speaker_prefix(content, speaker)
                records.append((int(segment["start_ms"]), int(segment["end_ms"]), content))
    for index, (start_ms, end_ms, content) in enumerate(records, start=1):
        times = f"{format_timestamp(start_ms, srt)}{separator}{format_timestamp(end_ms, srt)}"
        cues.append(f"{index if srt else ''}\n{times}\n{content}".strip())
    if srt:
        return "\n\n".join(cues) + "\n"
    return "WEBVTT\n\n" + "\n\n".join(cues) + "\n"


def _ass_style_line(style):
    return ",".join(str(style[key]) for key in (
        "Name", "Fontname", "Fontsize", "PrimaryColour", "SecondaryColour", "OutlineColour",
        "BackColour", "Bold", "Italic", "Underline", "StrikeOut", "ScaleX", "ScaleY", "Spacing",
        "Angle", "BorderStyle", "Outline", "Shadow", "Alignment", "MarginL", "MarginR", "MarginV",
        "Encoding",
    ))


def _style_defaults(style):
    defaults = {
        "Name": "Default",
        "SecondaryColour": "&H000000FF",
        "OutlineColour": "&H00000000",
        "Bold": 0, "Italic": 0, "Underline": 0, "StrikeOut": 0,
        "ScaleX": 100, "ScaleY": 100, "Spacing": 0, "Angle": 0,
        "MarginL": 60, "MarginR": 60, "MarginV": 55, "Encoding": 1,
    }
    defaults.update(style or {})
    return defaults


ASS_PLAY_RES_X = 1920
LINE_START_FORBIDDEN = frozenset(
    "，。、．；：？！）］｝〕〉》」』】〙〗〞’”…‥・ーゝゞ々"
    "ぁぃぅぇぉっゃゅょゎァィゥェォッャュョヮ,.;:?!)]}%›»"
)
LINE_END_FORBIDDEN = frozenset("（［｛〔〈《「『【〘〖‘“([{‹«")
_ASS_TAG = re.compile(r"\{[^}]*\}")


class _Token:
    """An unbreakable run: one CJK character, or a word with its trailing space."""

    __slots__ = ("text", "width", "wide", "space", "space_width", "first", "last", "split")

    def __init__(self, wide):
        self.text = ""
        self.width = 0.0
        self.wide = wide
        self.space = ""
        self.space_width = 0.0
        self.first = ""
        self.last = ""
        self.split = False


def _is_wide(char):
    return unicodedata.east_asian_width(char) in ("W", "F")


def _breaks_by_character(char):
    # Hangul is full width but, like Latin text, is wrapped between words.
    return _is_wide(char) and not "\uac00" <= char <= "\ud7a3"


def _glyph_em(char):
    if unicodedata.combining(char):
        return 0.0
    if _is_wide(char):
        return 1.0
    if char.isspace() or char in ".,:;!|'`":
        return 0.3
    return 0.55


def _tokenize(text, font_px, spacing_px, max_width, protect_tags):
    tokens = []
    pending = ""
    index = 0
    while index < len(text):
        char = text[index]
        if protect_tags and char == "{":
            match = _ASS_TAG.match(text, index)
            if match:
                index = match.end()
                if tokens and not tokens[-1].wide and not tokens[-1].space:
                    tokens[-1].text += match.group()
                else:
                    pending += match.group()
                continue
        index += 1
        advance = _glyph_em(char) * font_px + spacing_px
        if char.isspace():
            if not tokens:
                tokens.append(_Token(False))
                tokens[0].text, pending = pending, ""
            tokens[-1].space += char
            tokens[-1].space_width += advance
            continue
        wide = _breaks_by_character(char)
        joins = bool(tokens) and not wide and not tokens[-1].wide and not tokens[-1].space
        if joins and tokens[-1].width + advance > max_width:
            # A single word wider than a line has to be cut somewhere.
            tokens[-1].split = True
            joins = False
        if not joins:
            tokens.append(_Token(wide))
            tokens[-1].text, pending = pending, ""
        token = tokens[-1]
        token.text += char
        token.width += advance
        token.first = token.first or char
        token.last = char
    if pending:
        if tokens:
            tokens[-1].text += pending
        else:
            tokens.append(_Token(False))
            tokens[0].text = pending
    return tokens


def _line_width(tokens):
    return sum(token.width for token in tokens) + sum(token.space_width for token in tokens[:-1])


def _break_allowed(left, right):
    if left.split:
        return True
    if right.first in LINE_START_FORBIDDEN or left.last in LINE_END_FORBIDDEN:
        return False
    return bool(left.space) or left.wide or right.wide


def _fill(tokens, limit):
    """Greedy fill; returns the token indexes at which a new line starts."""
    cuts = []
    start = 0
    while start < len(tokens):
        width = tokens[start].width
        end = start + 1
        while end < len(tokens):
            extended = width + tokens[end - 1].space_width + tokens[end].width
            if extended > limit:
                break
            width = extended
            end += 1
        if end >= len(tokens):
            break
        cut = next(
            (c for c in range(end, start, -1) if _break_allowed(tokens[c - 1], tokens[c])),
            end,
        )
        cuts.append(cut)
        start = cut
    return cuts


def _balanced_cuts(tokens, max_width):
    """Fewest lines first, then the narrowest width that still gives that many."""
    best = _fill(tokens, max_width)
    if not best:
        return best
    low = max(token.width for token in tokens)
    high = max_width
    for _ in range(20):
        if high - low < 1:
            break
        middle = (low + high) / 2
        trial = _fill(tokens, middle)
        legal = all(_break_allowed(tokens[c - 1], tokens[c]) for c in trial)
        if len(trial) <= len(best) and legal:
            best, high = trial, middle
        else:
            low = middle
    return best


def _join_tokens(tokens):
    return "".join(token.text + token.space for token in tokens[:-1]) + tokens[-1].text


def _wrap_paragraph(paragraph, max_width, font_px, spacing_px, protect_tags):
    tokens = _tokenize(paragraph.strip(), font_px, spacing_px, max_width, protect_tags)
    if not tokens or _line_width(tokens) <= max_width:
        return [paragraph]
    bounds = [0, *_balanced_cuts(tokens, max_width), len(tokens)]
    return [_join_tokens(tokens[a:b]) for a, b in zip(bounds, bounds[1:])]


def wrap_caption_text(text, max_width, font_px, spacing_px=0, protect_tags=False):
    """Break ``text`` into lines no wider than ``max_width`` pixels.

    ASS is exported with ``WrapStyle: 2`` so the player never wraps for us; the
    breaks are chosen here instead. Text that already fits, and any line break
    the author typed, is left untouched. CJK text breaks between characters but
    never before closing punctuation or after opening brackets, Latin text
    breaks at spaces, and the lines of a long caption are evened out. With
    ``protect_tags`` the ``{...}`` override blocks count as zero width and are
    never split.
    """
    paragraphs = str(text).replace("\r\n", "\n").replace("\r", "\n").split("\n")
    lines = []
    for paragraph in paragraphs:
        lines.extend(_wrap_paragraph(paragraph, max_width, font_px, spacing_px, protect_tags))
    return "\n".join(lines)


def export_ass(segments, language="bilingual", style=None,
               layout=None, approved_layout=None, layout_result=None, translation_cues=None):
    approved = _coalesce_layout(layout, approved_layout, layout_result)
    def ass_time(milliseconds):
        centiseconds = max(0, int(milliseconds)) // 10
        hours, remainder = divmod(centiseconds, 360_000)
        minutes, remainder = divmod(remainder, 6_000)
        seconds, centiseconds = divmod(remainder, 100)
        return f"{hours}:{minutes:02}:{seconds:02}.{centiseconds:02}"

    style_settings = clean_caption_style(style)
    style_columns = {**_style_defaults(None), **ass_style(style_settings)}
    inline_tags = bool(style_settings.get("inline_font_scale"))
    # WrapStyle 2 never wraps on its own, so the lines are broken here to fit
    # the frame width left between the margins.
    wrap_width = max(1, ASS_PLAY_RES_X - int(style_columns["MarginL"]) - int(style_columns["MarginR"]))
    wrap_font_px = max(1.0, int(style_columns["Fontsize"]) * int(style_columns["ScaleX"]) / 100)
    wrap_spacing_px = int(style_columns["Spacing"])

    def wrapped(text):
        text = text.replace("\r\n", "\n").replace("\r", "\n")
        return wrap_caption_text(text, wrap_width, wrap_font_px, wrap_spacing_px, protect_tags=inline_tags)

    lines = [
        "[Script Info]",
        "ScriptType: v4.00+",
        "WrapStyle: 2",
        "ScaledBorderAndShadow: yes",
        f"PlayResX: {ASS_PLAY_RES_X}",
        "PlayResY: 1080",
        "",
        "[V4+ Styles]",
        "Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding",
        "Style: " + _ass_style_line(style_columns),
        "",
        "[Events]",
        "Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text",
    ]
    independent = _independent_translation_records(segments, translation_cues, language)
    if independent is not None and language != "original" and approved is None:
        records = independent
    else:
        records = []
        for index, segment in enumerate(segments):
            if approved is None:
                source = str(segment.get("source_text", "")).strip()
                translated = str(segment.get("translated_text", "")).strip()
            else:
                source, translated, matched = _approved_segment_texts(segment, approved, index)
                if not matched:
                    source = str(segment.get("source_text", "")).strip()
                    translated = str(segment.get("translated_text", "")).strip()
            speaker = str(segment.get("speaker") or "").strip()
            missing = MISSING_TRANSLATION if source else ""
            if language == "original":
                parts = [source]
            elif language == "translated":
                parts = [translated or missing]
            else:
                parts = [source, translated or missing]
            content = "\n".join(text for text in parts if text)
            if content:
                content = _speaker_prefix(content, speaker)
                records.append((int(segment.get("start_ms", 0)), int(segment.get("end_ms", 0)), content))
    for start_ms, end_ms, raw_content in records:
        if approved is None:
            content = "\n".join(wrapped(text) for text in raw_content.split("\n") if text)
        else:
            content = raw_content
        if not inline_tags:
            # With inline sizes on, the author's {\fs} tags stay live.
            content = content.translate(ASS_CHARACTER_ESCAPES)
        content = content.replace("\n", "\\N")
        if not content:
            continue
        start = ass_time(start_ms)
        end = ass_time(end_ms)
        lines.append(
            f"Dialogue: 0,{start},{end},{style_settings['style_name']},,0,0,0,,{content}"
        )
    return "\n".join(lines) + "\n"
