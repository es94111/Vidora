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


def export_captions(segments, fmt="vtt", language="bilingual"):
    if fmt.lower() == "ass":
        return export_ass(segments, language)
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


def export_ass(segments, language="bilingual"):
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
        "Style: Default,Arial,42,&H00FFFFFF,&H000000FF,&H00000000,&H88000000,0,0,0,0,100,100,0,0,1,2,0,2,60,60,55,1",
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
