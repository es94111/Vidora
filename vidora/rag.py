import re
from collections import Counter


STOP_WORDS = {
    "what", "when", "where", "which", "who", "why", "how", "does", "did", "are", "is", "the",
    "and", "for", "from", "with", "that", "this", "about", "please", "tell", "me", "can", "you",
    "什麼", "如何", "怎麼", "為什麼", "哪裡", "哪些", "這個", "那個", "影片", "請問", "告訴", "我", "有什麼",
}


def _tokens(text):
    text = str(text).lower()
    words = re.findall(r"[a-z0-9_+#.-]+", text)
    cjk = "".join(re.findall(r"[\u3400-\u9fff]", text))
    cjk_terms = [cjk[index:index + 2] for index in range(max(0, len(cjk) - 1))]
    if len(cjk) == 1:
        cjk_terms.append(cjk)
    return [token for token in words + cjk_terms if token not in STOP_WORDS and len(token) > 1]


def retrieve(question, segments, limit=6):
    query = _tokens(question)
    if not query:
        return []
    query_set = set(query)
    scored = []
    for segment in segments:
        content = f"{segment['source_text']} {segment['translated_text']}"
        tokens = _tokens(content)
        if not tokens:
            continue
        frequencies = Counter(tokens)
        overlap = sum(min(3, frequencies.get(token, 0)) for token in query_set)
        phrase_bonus = 2 if question.strip().lower() in content.lower() else 0
        score = (overlap / (len(query_set) ** 0.55)) + phrase_bonus
        if score > 0:
            scored.append((score, segment))
    scored.sort(key=lambda item: (item[0], -item[1]["start_ms"]), reverse=True)
    return [segment for _, segment in scored[:limit]]


def nearby(segments, time_ms, limit=3, radius_ms=20000):
    """The cues around one playback moment, nearest first (G10).

    A question is usually about what is on screen, which a keyword search alone
    cannot express, so the surrounding cues are added to the context too.
    """
    try:
        moment = max(0, int(time_ms))
    except (TypeError, ValueError):
        return []
    if not segments or limit <= 0:
        return []
    scored = []
    for segment in segments:
        start = int(segment.get("start_ms") or 0)
        end = int(segment.get("end_ms") or start)
        if start <= moment <= end:
            distance = 0
        elif start > moment:
            distance = start - moment
        else:
            distance = moment - end
        if distance <= radius_ms:
            scored.append((distance, start, segment))
    scored.sort(key=lambda item: (item[0], item[1]))
    return [segment for _, _, segment in scored[:limit]]


def merge_context(primary, extra):
    """Retrieved cues first, then the nearby ones, each cue appearing once."""
    merged = []
    seen = set()
    for segment in list(primary) + list(extra):
        key = segment.get("id", id(segment))
        if key in seen:
            continue
        seen.add(key)
        merged.append(segment)
    return merged


def timestamp(ms):
    seconds = max(0, int(ms)) // 1000
    hours, seconds = divmod(seconds, 3600)
    minutes, seconds = divmod(seconds, 60)
    return f"{hours:02}:{minutes:02}:{seconds:02}"


def answer_from_context(question, matches, generate=None):
    if not matches:
        return "我在目前匯入的字幕中找不到與這個問題相關的內容。"
    context = "\n".join(
        f"[{timestamp(item['start_ms'])}–{timestamp(item['end_ms'])}] "
        f"原文：{item['source_text']}\n繁中：{item['translated_text']}"
        for item in matches
    )
    if generate:
        return generate(question, context)
    excerpts = [
        f"[{timestamp(item['start_ms'])}] {item['translated_text'] or item['source_text']}"
        for item in matches[:4]
    ]
    return "根據影片字幕，相關片段如下：\n" + "\n".join(f"• {excerpt}" for excerpt in excerpts)
