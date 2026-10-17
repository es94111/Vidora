import json
import re


TIMECODE = re.compile(
    r"(?:(\d{1,2}):)?(\d{1,2}):(\d{2})[,.](\d{1,3})\s*-->\s*"
    r"(?:(\d{1,2}):)?(\d{1,2}):(\d{2})[,.](\d{1,3})"
)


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
            segments.append({
                "start_ms": int(start),
                "end_ms": int(end),
                "source_text": str(item.get("source_text", item.get("original_text", item.get("text", "")))),
                "translated_text": str(item.get("translated_text", item.get("translation", ""))),
            })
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
        if source or translated:
            result.append({
                "start_ms": start,
                "end_ms": end,
                "source_text": source,
                "translated_text": translated,
            })
    if not result:
        raise ValueError("字幕檔沒有可匯入的文字片段。")
    return result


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


def bounded_int(value, default, low, high):
    try:
        return max(low, min(high, int(float(value))))
    except (TypeError, ValueError):
        return default


def border_style_value(value):
    """``1`` (outline and shadow) or ``3`` (opaque box); ``3`` is the default."""
    return BORDER_STYLES.get(str(value or "").strip().lower(), 3)


def ass_style(settings=None):
    """Map the player's caption settings onto an ASS style line.

    The exported and burned-in captions use the same size, colours, position and
    background box the viewer picked, instead of one fixed look.
    """
    settings = settings or {}
    try:
        font_size = int(float(settings.get("font_size", 22)))
    except (TypeError, ValueError):
        font_size = 22
    font_size = min(48, max(12, font_size))
    position = str(settings.get("position", "bottom")).lower()
    return {
        "Fontname": "Arial",
        "Fontsize": int(round(font_size * ASS_FONT_SCALE)),
        "PrimaryColour": _ass_color(settings.get("font_color"), "#ffffff"),
        "BackColour": _ass_background(settings.get("background_color"), settings.get("background_opacity", 78)),
        # G07: the outline/shadow group is shared with the on-screen presentation,
        # so a downloaded ASS file matches what the viewer tuned.
        "BorderStyle": border_style_value(settings.get("border_style")),
        "Outline": bounded_int(settings.get("outline_width"), 1, 0, MAX_OUTLINE),
        "Shadow": bounded_int(settings.get("shadow_depth"), 0, 0, MAX_SHADOW),
        "Alignment": ASS_POSITION_ALIGNMENT.get(position, 2),
    }


def export_captions(segments, fmt="vtt", language="bilingual", style=None):
    if fmt.lower() == "ass":
        return export_ass(segments, language, style)
    srt = fmt.lower() == "srt"
    separator = " --> "
    cues = []
    for index, segment in enumerate(segments, start=1):
        source = segment["source_text"].strip()
        translated = segment["translated_text"].strip()
        if language == "original":
            content = source
        elif language == "translated":
            content = translated or source
        else:
            content = "\n".join(text for text in (source, translated) if text)
        if not content:
            continue
        times = f"{format_timestamp(segment['start_ms'], srt)}{separator}{format_timestamp(segment['end_ms'], srt)}"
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


def export_ass(segments, language="bilingual", style=None):
    def ass_time(milliseconds):
        centiseconds = max(0, int(milliseconds)) // 10
        hours, remainder = divmod(centiseconds, 360_000)
        minutes, remainder = divmod(remainder, 6_000)
        seconds, centiseconds = divmod(remainder, 100)
        return f"{hours}:{minutes:02}:{seconds:02}.{centiseconds:02}"

    lines = [
        "[Script Info]",
        "ScriptType: v4.00+",
        "WrapStyle: 2",
        "ScaledBorderAndShadow: yes",
        "PlayResX: 1920",
        "PlayResY: 1080",
        "",
        "[V4+ Styles]",
        "Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding",
        "Style: " + _ass_style_line({**_style_defaults(None), **ass_style(style)}),
        "",
        "[Events]",
        "Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text",
    ]
    for segment in segments:
        source = str(segment.get("source_text", "")).strip()
        translated = str(segment.get("translated_text", "")).strip()
        if language == "original":
            content = source
        elif language == "translated":
            content = translated or source
        else:
            content = "\\N".join(text for text in (source, translated) if text)
        content = content.replace("{", "\\{").replace("}", "\\}").replace("\r\n", "\n").replace("\r", "\n").replace("\n", "\\N")
        if not content:
            continue
        start = ass_time(segment.get("start_ms", 0))
        end = ass_time(segment.get("end_ms", 0))
        lines.append(f"Dialogue: 0,{start},{end},Default,,0,0,0,,{content}")
    return "\n".join(lines) + "\n"
