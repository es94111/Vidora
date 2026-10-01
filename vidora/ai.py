import json
import os
import urllib.error
import urllib.request
import uuid


def _api_key():
    key = os.environ.get("OPENAI_API_KEY", "").strip()
    if not key:
        raise RuntimeError("尚未設定 OPENAI_API_KEY。")
    return key


def has_api_key():
    return bool(os.environ.get("OPENAI_API_KEY", "").strip())


def _base_url():
    return os.environ.get("OPENAI_BASE_URL", "https://api.openai.com/v1").rstrip("/")


def _request(url, data, content_type="application/json", timeout=120):
    request = urllib.request.Request(
        url,
        data=data,
        headers={"Authorization": f"Bearer {_api_key()}", "Content-Type": content_type},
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
    payload = {
        "model": os.environ.get("VIDORA_CHAT_MODEL", "gpt-4o-mini"),
        "messages": messages,
        "temperature": 0.2,
    }
    if json_mode:
        payload["response_format"] = {"type": "json_object"}
    response = _request(
        f"{_base_url()}/chat/completions",
        json.dumps(payload, ensure_ascii=False).encode("utf-8"),
    )
    return response["choices"][0]["message"]["content"]


def transcribe_audio(audio_path, language=""):
    boundary = "----Vidora" + uuid.uuid4().hex
    fields = {
        "model": os.environ.get("VIDORA_TRANSCRIPTION_MODEL", "whisper-1"),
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
        f"{_base_url()}/audio/transcriptions",
        bytes(body),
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


def generate_reading_assets(segments):
    if not segments:
        raise ValueError("請先匯入或轉錄字幕，再產生閱讀內容。")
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
    transcript = "\n".join(lines)
    if len(transcript) > 72000:
        transcript = transcript[:52000] + "\n[中段字幕略]...\n" + transcript[-20000:]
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
                "每個欄位都必須有內容。\n\n逐字稿：\n" + transcript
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
