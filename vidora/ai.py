import json
import os
import urllib.error
import urllib.request
import uuid


DEFAULT_BASE_URL = "https://api.openai.com/v1"
DEFAULT_CHAT_MODEL = "gpt-4o-mini"
DEFAULT_TRANSCRIPTION_MODEL = "whisper-1"

CHAT_KEY_HINT = "VIDORA_CHAT_API_KEY 或 OPENAI_API_KEY"
TRANSCRIPTION_KEY_HINT = "VIDORA_TRANSCRIPTION_API_KEY 或 OPENAI_API_KEY"


def _setting(name, *fallbacks):
    """First non-empty value among the names, so the legacy keys keep working."""
    for candidate in (name, *fallbacks):
        value = os.environ.get(candidate, "").strip()
        if value:
            return value
    return ""


def chat_provider():
    """Endpoint, key and model used to translate, summarise and answer questions."""
    return {
        "api_key": _setting("VIDORA_CHAT_API_KEY", "OPENAI_API_KEY"),
        "base_url": _setting("VIDORA_CHAT_BASE_URL", "OPENAI_BASE_URL").rstrip("/") or DEFAULT_BASE_URL,
        "model": _setting("VIDORA_CHAT_MODEL") or DEFAULT_CHAT_MODEL,
    }


def transcription_provider():
    """Endpoint, key and model used for speech-to-text.

    Transcription follows the chat provider until it is pointed somewhere else:
    give it its own key or base URL to send audio to a second service.
    """
    chat = chat_provider()
    return {
        "api_key": _setting("VIDORA_TRANSCRIPTION_API_KEY") or chat["api_key"],
        "base_url": _setting("VIDORA_TRANSCRIPTION_BASE_URL").rstrip("/") or chat["base_url"],
        "model": _setting("VIDORA_TRANSCRIPTION_MODEL") or DEFAULT_TRANSCRIPTION_MODEL,
    }


def chat_model():
    return chat_provider()["model"]


VISION_DISABLED_VALUES = {"none", "off", "false", "0", "no"}


def vision_available():
    """Whether the configured provider can look at a frame at all.

    A deployment that only has a text model can say so, so the viewer is told
    before sending instead of paying for a request that ignores the image.
    """
    if not has_api_key():
        return False
    return os.environ.get("VIDORA_VISION_MODEL", "").strip().lower() not in VISION_DISABLED_VALUES


def has_api_key():
    """Whether translation, summaries and Ask AI have a provider key."""
    return bool(chat_provider()["api_key"])


def has_transcription_key():
    """Whether speech-to-text has a key of its own or through the chat provider."""
    return bool(transcription_provider()["api_key"])


def _key_for(provider, hint):
    if not provider["api_key"]:
        raise RuntimeError(f"尚未設定 {hint}。")
    return provider["api_key"]


def _request(url, data, api_key, content_type="application/json", timeout=120):
    request = urllib.request.Request(
        url,
        data=data,
        headers={"Authorization": f"Bearer {api_key}", "Content-Type": content_type},
        method="POST",
    )
    try:
        with urllib.request.urlopen(request, timeout=timeout) as response:
            return json.loads(response.read().decode("utf-8"))
    except urllib.error.HTTPError as error:
        detail = error.read().decode("utf-8", "replace")[:800]
        raise RuntimeError(f"AI 服務回應 {error.code}: {detail}") from error
    except urllib.error.URLError as error:
        raise RuntimeError(f"無法連線至 AI 服務：{error.reason}") from error


def complete(messages, json_mode=False):
    provider = chat_provider()
    payload = {
        "model": provider["model"],
        "messages": messages,
        "temperature": 0.2,
    }
    if json_mode:
        payload["response_format"] = {"type": "json_object"}
    response = _request(
        f"{provider['base_url']}/chat/completions",
        json.dumps(payload, ensure_ascii=False).encode("utf-8"),
        _key_for(provider, CHAT_KEY_HINT),
    )
    return response["choices"][0]["message"]["content"]


def transcribe_audio(audio_path, language=""):
    provider = transcription_provider()
    boundary = "----Vidora" + uuid.uuid4().hex
    fields = {
        "model": provider["model"],
        "response_format": "verbose_json",
        "timestamp_granularities[]": "segment",
    }
    if language:
        fields["language"] = language
    body = bytearray()
    for name, value in fields.items():
        body.extend(f"--{boundary}\r\nContent-Disposition: form-data; name=\"{name}\"\r\n\r\n{value}\r\n".encode())
    with open(audio_path, "rb") as audio_file:
        body.extend(
            f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"speech.wav\"\r\n"
            "Content-Type: audio/wav\r\n\r\n".encode()
        )
        body.extend(audio_file.read())
    body.extend(f"\r\n--{boundary}--\r\n".encode())
    return _request(
        f"{provider['base_url']}/audio/transcriptions",
        bytes(body),
        _key_for(provider, TRANSCRIPTION_KEY_HINT),
        content_type=f"multipart/form-data; boundary={boundary}",
    )


def translate_batch(segments, glossary, preceding_context=""):
    dictionary = "\n".join(
        f"- {term['source']} → {term['target']}" for term in glossary if term.get("source") and term.get("target")
    ) or "（未提供）"
    items = [{"id": index, "text": segment["source_text"]} for index, segment in enumerate(segments)]
    prompt = (
        "將影片逐字稿翻譯成台灣繁體中文。保留人名、產品名、程式碼和語氣；依術語表統一用詞。"
        "只回傳 JSON：{\"translations\":[{\"id\":0,\"text\":\"...\"}]}。"
        "每一個輸入 id 必須剛好回傳一次，不要合併字幕。\n"
        f"術語表：\n{dictionary}\n"
        f"前文（用於語境）：\n{preceding_context[-1200:]}\n"
        f"待翻譯片段：\n{json.dumps(items, ensure_ascii=False)}"
    )
    raw = complete([
        {"role": "system", "content": "你是熟悉台灣用語的專業影片字幕譯者。"},
        {"role": "user", "content": prompt},
    ], json_mode=True)
    payload = json.loads(raw)
    translated = payload.get("translations", [])
    by_id = {int(item["id"]): str(item["text"]).strip() for item in translated if "id" in item and "text" in item}
    if len(by_id) != len(segments) or any(index not in by_id for index in range(len(segments))):
        raise RuntimeError("翻譯服務未依序回傳所有字幕，請稍後重試。")
    return [by_id[index] for index in range(len(segments))]


TRANSCRIPT_BUDGET = 60000
CHUNK_BUDGET = 48000
CHUNK_MIN_SHARE = 0.25


def transcript_lines(segments):
    """Turn segments into ``[hh:mm:ss] original / translation`` lines."""
    lines = []
    for item in segments:
        start = max(0, int(item.get("start_ms", 0))) // 1000
        minutes, seconds = divmod(start, 60)
        hours, minutes = divmod(minutes, 60)
        timestamp = f"{hours:02}:{minutes:02}:{seconds:02}"
        original = str(item.get("source_text", "")).strip()
        translated = str(item.get("translated_text", "")).strip()
        if original or translated:
            lines.append(f"[{timestamp}] {original}" + (f" / {translated}" if translated else ""))
    return lines


def split_transcript(lines, budget=CHUNK_BUDGET):
    """Split transcript lines on boundaries so no chunk exceeds the budget.

    Every line ends up in exactly one chunk: long transcripts are summarised in
    parts instead of being cut, and the last part is folded into the previous one
    when it would only carry a sliver of the recording.
    """
    chunks = []
    current = []
    current_size = 0
    for line in lines:
        size = len(line) + 1
        if current and current_size + size > budget:
            chunks.append(current)
            current = []
            current_size = 0
        current.append(line)
        current_size += size
    if current:
        chunks.append(current)
    if len(chunks) > 1:
        tail_size = sum(len(line) + 1 for line in chunks[-1])
        previous_size = sum(len(line) + 1 for line in chunks[-2])
        if tail_size < budget * CHUNK_MIN_SHARE and previous_size + tail_size <= budget:
            chunks[-2].extend(chunks.pop())
    return chunks


def summarise_chunks(chunks, on_progress=None):
    """Reduce each part to its key points and quotes so the final pass sees all of it."""
    summaries = []
    total = len(chunks)
    for index, chunk in enumerate(chunks, start=1):
        if on_progress:
            on_progress(index, total)
        try:
            raw = complete([
                {
                    "role": "system",
                    "content": (
                        "你是影片學習編輯。以下是一段逐字稿分段，請只根據內容整理重點。"
                        "不可補造沒有出現的事實，並保留可回查的時間標記。只回傳 JSON 物件。"
                    ),
                },
                {
                    "role": "user",
                    "content": (
                        "回傳兩個欄位：points（3 到 8 條重點字串，每條含時間標記）與 "
                        "quotes（最多 5 條，物件陣列，欄位 time 與 text，text 須為逐字稿原文）。"
                        f"\n\n分段 {index}／{total}：\n" + "\n".join(chunk)
                    ),
                },
            ], json_mode=True)
            payload = json.loads(raw)
        except Exception as error:
            raise RuntimeError(f"第 {index}／{total} 段摘要失敗：{error}") from error
        points = [str(item).strip() for item in payload.get("points") or [] if str(item).strip()]
        quotes = []
        for item in payload.get("quotes") or []:
            if not isinstance(item, dict):
                continue
            text = str(item.get("text", "")).strip()
            if text:
                quotes.append({"time": str(item.get("time", "")).strip(), "text": text})
        if not points and not quotes:
            raise RuntimeError(f"第 {index}／{total} 段摘要沒有回傳可用的重點。")
        summaries.append({"index": index, "points": points, "quotes": quotes})
    return summaries


def render_chunk_summaries(summaries):
    blocks = []
    for summary in summaries:
        lines = [f"[分段 {summary['index']}／{len(summaries)}]"]
        lines.extend(f"- {point}" for point in summary["points"])
        lines.extend(
            f"- 引述 {quote['time']}：{quote['text']}" for quote in summary["quotes"]
        )
        blocks.append("\n".join(lines))
    return "\n\n".join(blocks)


def generate_reading_assets(segments, on_progress=None):
    if not segments:
        raise ValueError("請先匯入或轉錄字幕，再產生閱讀內容。")
    lines = transcript_lines(segments)
    transcript = "\n".join(lines)
    if len(transcript) > TRANSCRIPT_BUDGET:
        # Long recordings are summarised part by part and then merged, so every
        # minute of the transcript contributes instead of being cut off.
        chunks = split_transcript(lines)
        summaries = summarise_chunks(chunks, on_progress=on_progress)
        transcript = render_chunk_summaries(summaries)
    raw = complete([
        {
            "role": "system",
            "content": (
                "你是影片學習編輯。根據提供的逐字稿產生可讀、忠於原文的閱讀材料。"
                "不可補造逐字稿沒有支持的事實。完整總結須有核心結論、章節重點、"
                "關鍵引述與行動項目。原文版本使用逐字稿主要語言，中文版本使用台灣繁體中文。"
                "只回傳 JSON 物件。"
            ),
        },
        {
            "role": "user",
            "content": (
                "產生以下六個字串欄位：intro_original（一段原文簡介）、"
                "intro_zh（一段繁中簡介）、summary_original（原文精簡總結）、"
                "summary_zh（繁中精簡總結）、summary_full_original（含核心結論、章節重點、"
                "關鍵引述、行動項目的原文完整總結）、summary_full_zh（相同結構的繁中完整總結）。"
                "每個欄位都必須有內容。\n\n逐字稿或分段摘要：\n" + transcript
            ),
        },
    ], json_mode=True)
    payload = json.loads(raw)
    required = (
        "intro_original", "intro_zh", "summary_original", "summary_zh",
        "summary_full_original", "summary_full_zh",
    )
    result = {key: str(payload.get(key, "")).strip() for key in required}
    if any(not value for value in result.values()):
        raise RuntimeError("摘要服務未回傳完整閱讀內容，請稍後重試。")
    return result
