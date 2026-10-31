import collections
import ast
import base64
import http.client
import ipaddress
import json
import os
import queue
import re
import shutil
import socket
import subprocess
import tempfile
import threading
import time
import unicodedata
import urllib.error
import urllib.parse
import urllib.request
import uuid
import wave
from pathlib import Path

from . import admin, usage


DEFAULT_BASE_URL = "https://api.openai.com/v1"
DEFAULT_CHAT_MODEL = "gpt-4o-mini"
DEFAULT_TRANSCRIPTION_MODEL = "whisper-1"

CHAT_KEY_HINT = "VIDORA_CHAT_API_KEY 或 OPENAI_API_KEY"
TRANSCRIPTION_KEY_HINT = "VIDORA_TRANSCRIPTION_API_KEY 或 OPENAI_API_KEY"

# Gemini answers chat on an OpenAI-compatible layer under /openai, but it has no
# /audio/transcriptions endpoint. A Gemini address is therefore split in two: the
# compatible layer keeps serving the chat features, and speech-to-text goes to
# the native API, where one interaction reads the clip inline as base64. That one
# request also works on a proxy that does not implement the Files API.
GEMINI_HOST = "generativelanguage.googleapis.com"
GEMINI_OPENAI_SUFFIX = "/openai"
GEMINI_BASE_VERSION = "v1beta"
GEMINI_CHAT_MODEL = "gemini-3.8-flash"
GEMINI_TRANSCRIPTION_MODEL = "gemini-3.5-transcribe"
# A proxy for Gemini usually keeps /v1 for its OpenAI-compatible layer and serves
# the native API under /v1beta, whatever path the address is configured with.
GEMINI_MODEL_PREFIXES = ("gemini", "gemma", "models/gemini", "models/gemma")
GEMINI_TIMEOUT = 300
# Gemini 3.5 Transcribe has a unary model and a streaming one. The streaming
# model speaks the Live API over a WebSocket, and the clip's 16 kHz mono PCM is
# fed through it in 100 ms chunks. The API reports finalized text per spoken
# turn, not per word, and a session stops accepting audio after ten minutes;
# Vidora's clips are at most four minutes, so one session covers one clip.
GEMINI_LIVE_MODEL_MARKER = "-transcribe-live"
GEMINI_LIVE_PATH = "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"
GEMINI_LIVE_CHUNK_BYTES = 3200
GEMINI_LIVE_SETUP_TIMEOUT = 30
GEMINI_LIVE_IDLE_SECONDS = 5.0
GEMINI_LIVE_COLLECT_SECONDS = GEMINI_TIMEOUT

# Meta's Muse speech-to-text model has its own file API. One multipart request
# returns speaker turns, and DIARIZATION gives both model-side voice activity
# detection and speaker labels. Vidora still cuts the video into WAV clips
# locally; every clip is a fresh session, so speaker labels are clip-scoped.
META_HOST = "api.meta.ai"
META_BASE_VERSION = "v1"
META_ASR_PATH = "/asr/transcribe"
META_TRANSCRIPTION_MODEL = "muse-voice-transcribe-1.0"
META_MODEL_PREFIX = "muse-voice-transcribe"
META_TIMEOUT = 300
# A batch of cues is answered in one reply, and a thinking model can need more
# than the old two minutes for it. The wait is not retried, because a reply that
# timed out may already have been generated and billed.
CHAT_TIMEOUT = 300
NETWORK_RETRY_DELAYS = (2, 5)
# A 429 or 503 means the provider refused the request before doing any work, so
# repeating it cannot duplicate a call. Rate limits clear slowly, so these waits
# are longer than the DNS ones; a Retry-After hint replaces the planned wait.
HTTP_RETRY_CODES = frozenset({429, 503})
HTTP_RETRY_DELAYS = (5, 15, 30, 60)
RETRY_AFTER_LIMIT_SECONDS = 60
GEMINI_SEGMENT_GAP_SECONDS = 0.8
GEMINI_SEGMENT_MAX_SECONDS = 5.0
GEMINI_SEGMENT_TARGET_WIDTH = 52
GEMINI_SEGMENT_MAX_WIDTH = 68
GEMINI_SEGMENT_BREAKS = frozenset(".,;:!?…，、；：？！。")

GEMINI_AUDIO_TYPES = {
    ".wav": "audio/wav",
    ".mp3": "audio/mp3",
    ".aiff": "audio/aiff",
    ".aac": "audio/aac",
    ".ogg": "audio/ogg",
    ".flac": "audio/flac",
    ".m4a": "audio/m4a",
    ".opus": "audio/opus",
    ".webm": "audio/webm",
}

# The catalogue in languages.py hands speech-to-text an ISO 639-1 code, while the
# transcribe model expects BCP-47.
GEMINI_LANGUAGE_CODES = {
    "ar": "ar-EG",
    "cs": "cs-CZ",
    "da": "da-DK",
    "de": "de-DE",
    "el": "el-GR",
    "en": "en-US",
    "es": "es-ES",
    "fi": "fi-FI",
    "fr": "fr-FR",
    "he": "he-IL",
    "hi": "hi-IN",
    "hu": "hu-HU",
    "id": "id-ID",
    "it": "it-IT",
    "ja": "ja-JP",
    "ko": "ko-KR",
    "ms": "ms-MY",
    "nb": "nb-NO",
    "nl": "nl-NL",
    "no": "nb-NO",
    "pl": "pl-PL",
    "pt": "pt-PT",
    "ro": "ro-RO",
    "ru": "ru-RU",
    "sv": "sv-SE",
    "th": "th-TH",
    "tl": "fil-PH",
    "tr": "tr-TR",
    "uk": "uk-UA",
    "vi": "vi-VN",
    "zh": "cmn-Hans-CN",
}

# Muse takes English language names in ``languageBias``. Omitting the field lets
# the model identify the language itself, but Meta does not report which one it
# picked, so Vidora cannot show or verify the detected code.
META_LANGUAGE_NAMES = {
    "ar": "Arabic",
    "bn": "Bengali",
    "de": "German",
    "en": "English",
    "es": "Spanish",
    "fr": "French",
    "he": "Hebrew",
    "hi": "Hindi",
    "id": "Indonesian",
    "it": "Italian",
    "ja": "Japanese",
    "kn": "Kannada",
    "ko": "Korean",
    "mr": "Marathi",
    "ms": "Malay",
    "nl": "Dutch",
    "pl": "Polish",
    "pt": "Portuguese",
    "ta": "Tamil",
    "te": "Telugu",
    "th": "Thai",
    "tl": "Tagalog",
    "tr": "Turkish",
    "vi": "Vietnamese",
    "zh": "Mandarin Chinese",
}

# Word annotations are joined back into subtitle text: CJK words take no space in
# between, and punctuation stays attached to the word it follows or precedes.
_CJK_CHAR = re.compile(r"[\u3000-\u30ff\u3400-\u9fff\uf900-\ufaff\uff00-\uffef]")
_PUNCTUATION_BEFORE = re.compile(r"^[,.;:!?%…—–、。，；：！？）】」』)\]}]")
_PUNCTUATION_AFTER = re.compile(r"[(\[{（「『【]$")
_OFFSET_SECONDS = re.compile(r"\s*([0-9]+(?:\.[0-9]+)?)\s*s?\s*")
# Live transcription reports a whole spoken turn at once. Cutting it into cues
# needs word-like pieces: CJK has no spaces, so each such character is a piece,
# while a run of other non-space characters stays one piece.
_LIVE_TOKEN = re.compile(
    r"[\u3000-\u30ff\u3400-\u9fff\uf900-\ufaff\uff00-\uffef]"
    r"|[^\s\u3000-\u30ff\u3400-\u9fff\uf900-\ufaff\uff00-\uffef]+"
)
_VERSION_SEGMENT = re.compile(r"v[0-9]+[a-z]*")
# Gemini puts the wait for a rate-limited request in the error body.
_RETRY_DELAY_FIELD = re.compile(r'"retryDelay"\s*:\s*"?([0-9]+(?:\.[0-9]+)?)s')
# A request whose audio was dropped leaves only the prompt behind, so the model
# answers by asking for the clip instead of transcribing it.
_MISSING_AUDIO_REPLY = re.compile(
    r"(?:請|请)?\s*(?:提供|上傳|上传|附上|貼上|贴上).{0,12}(?:音訊|音讯|音檔|音档|音频|聲音|声音|錄音|录音|語音|语音)"
    r"|(?:provide|upload|attach|include|send).{0,24}(?:audio|sound|recording|voice)",
    re.IGNORECASE,
)

# How a service is spoken to. ``auto`` guesses from the host; the other values
# are explicit, so a gateway or proxy is not misread because of its address.
PROTOCOLS = ("auto", "openai", "gemini", "openai_compatible")
AUTH_FAILURE_HINT = "請確認 API Key 有效且屬於此端點，並在 AI 服務設定中選擇正確的 API 格式。"
RATE_LIMIT_HINT = "請求速率或配額受限，已自動重試仍失敗；請稍後再試，或降低同時處理的工作數量。"
UNAVAILABLE_HINT = "AI 服務暫時無法處理請求，已自動重試仍失敗；請稍後再試。"
TRANSCRIPTION_NOT_FOUND_HINT = (
    "找不到轉錄端點 /audio/transcriptions；若這是 Gemini 或其代理，"
    "請把 API 格式設為 gemini（Gemini 位址通常以 /v1beta 結尾），"
    "或改用支援 OpenAI 轉錄的服務。"
)
MISSING_AUDIO_HINT = (
    "Gemini 轉錄服務沒有收到音訊，只回覆要求提供音訊；"
    "請確認此端點與模型支援 Interactions API 的內嵌音訊輸入。"
)

# Inside a container loopback is the container itself, so a local AI service on
# the machine that runs Docker is only reachable through the host gateway. The
# deploy scripts map that gateway to this name.
DOCKER_HOST_ALIAS = "host.docker.internal"
_LOCAL_HOST_SUFFIX = ".localhost"
_CONTAINER_MARKERS = ("docker", "containerd", "kubepods", "podman", "lxc")


def _in_container():
    """Whether Vidora itself runs in a container rather than on the host."""
    if Path("/.dockerenv").exists():
        return True
    for name in ("/proc/self/cgroup", "/proc/1/cgroup"):
        try:
            cgroup = Path(name).read_text(encoding="utf-8", errors="ignore")
        except OSError:
            continue
        if any(marker in cgroup for marker in _CONTAINER_MARKERS):
            return True
    return False


def _loopback_host(host):
    """Whether a host name or address resolves to this machine only."""
    host = str(host or "").lower()
    if not host:
        return False
    if host == "localhost" or host.endswith(_LOCAL_HOST_SUFFIX):
        return True
    try:
        address = ipaddress.ip_address(host)
    except ValueError:
        return False
    mapped = getattr(address, "ipv4_mapped", None)
    return address.is_loopback or bool(mapped is not None and mapped.is_loopback)


def reachable_url(value):
    """Send loopback addresses to the Docker host when Vidora is containerised.

    A service configured as ``http://127.0.0.1:<port>/v1`` points at the
    container itself once Vidora is deployed in Docker, which makes every AI
    call fail although the provider runs fine on the host. Rewriting the host
    keeps the saved setting meaningful on the host and in the container.
    """
    text = str(value or "")
    if not text or not _in_container():
        return text
    try:
        parts = urllib.parse.urlsplit(text)
    except ValueError:
        return text
    if not _loopback_host(parts.hostname):
        return text
    netloc = DOCKER_HOST_ALIAS + (f":{parts.port}" if parts.port else "")
    return urllib.parse.urlunsplit((parts.scheme, netloc, parts.path, parts.query, parts.fragment))


def _setting(name, *fallbacks):
    """First non-empty value among the names, so the legacy keys keep working."""
    for candidate in (name, *fallbacks):
        value = os.environ.get(candidate, "").strip()
        if value:
            return value
    return ""


def _is_gemini(base_url):
    """Whether an address points at the Gemini API instead of OpenAI."""
    host = urllib.parse.urlsplit(str(base_url or "")).hostname or ""
    return host == GEMINI_HOST or host.endswith("." + GEMINI_HOST)


def normalize_protocol(value):
    """A known protocol name, with anything else read as ``auto``."""
    value = str(value or "").strip().lower()
    return value if value in PROTOCOLS else "auto"


def resolve_protocol(base_url, protocol="auto"):
    """``gemini`` or ``openai``: the wire format a provider is called with.

    OpenAI and OpenAI-compatible services share one format. Only ``auto`` looks
    at the address.
    """
    protocol = normalize_protocol(protocol)
    if protocol == "gemini":
        return "gemini"
    if protocol in ("openai", "openai_compatible"):
        return "openai"
    return "gemini" if _is_gemini(base_url) else "openai"


def _is_gemini_model(model):
    """Whether a model name is only served by the native Gemini API.

    A proxy address says nothing about its format, so naming a Gemini model is
    the other sign that the native API is wanted.
    """
    name = str(model or "").strip().lower()
    return name.startswith(GEMINI_MODEL_PREFIXES)


def _is_meta(base_url):
    """Whether an address points at Meta's Model API rather than OpenAI."""
    host = urllib.parse.urlsplit(str(base_url or "")).hostname or ""
    return host == META_HOST or host.endswith("." + META_HOST)


def _is_meta_model(model):
    """Whether a model name belongs to Meta's Muse transcription family."""
    name = str(model or "").strip().lower()
    if name.startswith("models/"):
        name = name[len("models/"):]
    return name.startswith(META_MODEL_PREFIX)


def _meta_transcription_url(base_url):
    """The file transcription endpoint behind a Meta (or Meta-proxying) address."""
    base = str(base_url or "").rstrip("/") or f"https://{META_HOST}/{META_BASE_VERSION}"
    if base.endswith(META_ASR_PATH):
        return base
    parts = urllib.parse.urlsplit(base)
    path = parts.path.rstrip("/")
    if not path:
        path = f"/{META_BASE_VERSION}"
    elif path.endswith("/asr"):
        path += "/transcribe"
    elif path.endswith(META_ASR_PATH):
        pass
    elif not path.endswith(f"/{META_BASE_VERSION}"):
        # A proxy may keep the version in front of its own prefix, but a bare
        # origin needs /v1; appending the version is the only unambiguous form.
        path += f"/{META_BASE_VERSION}"
    if path.endswith(META_ASR_PATH):
        return urllib.parse.urlunsplit(
            (parts.scheme, parts.netloc, path, parts.query, "")
        )
    return urllib.parse.urlunsplit(
        (parts.scheme, parts.netloc, path + META_ASR_PATH, parts.query, "")
    )


def meta_language_name(language):
    """The English language name Muse accepts in ``languageBias``.

    An empty result means the catalogue language is not one of Muse's supported
    languages; the caller decides whether that is an error or detection should
    be left on.
    """
    value = str(language or "").strip()
    if not value:
        return ""
    code = value.replace("_", "-").split("-", 1)[0].lower()
    return META_LANGUAGE_NAMES.get(code, "")


def _openai_base_url(base_url, protocol="auto"):
    """The OpenAI-compatible root of a provider.

    Gemini serves one under ``/openai``, so a Gemini service is pointed at that
    layer; without it every chat request would answer 404.
    """
    base = str(base_url or "").rstrip("/")
    if not base or resolve_protocol(base, protocol) != "gemini":
        return base
    parts = urllib.parse.urlsplit(base)
    path = parts.path.rstrip("/")
    if path.endswith(GEMINI_OPENAI_SUFFIX):
        return base
    path = path or f"/{GEMINI_BASE_VERSION}"
    return urllib.parse.urlunsplit(
        (parts.scheme, parts.netloc, path + GEMINI_OPENAI_SUFFIX, parts.query, "")
    )


def _default_transcription_model(base_url, protocol="auto"):
    """Gemini and Meta transcribe with models of their own instead of ``whisper-1``."""
    protocol = normalize_protocol(protocol)
    if protocol == "gemini":
        return GEMINI_TRANSCRIPTION_MODEL
    if protocol in ("openai", "openai_compatible"):
        return DEFAULT_TRANSCRIPTION_MODEL
    if _is_meta(base_url):
        return META_TRANSCRIPTION_MODEL
    if resolve_protocol(base_url, protocol) == "gemini":
        return GEMINI_TRANSCRIPTION_MODEL
    return DEFAULT_TRANSCRIPTION_MODEL


def _default_chat_model(base_url, protocol="auto"):
    """Gemini only answers its own model names on the compatible layer."""
    return GEMINI_CHAT_MODEL if resolve_protocol(base_url, protocol) == "gemini" else DEFAULT_CHAT_MODEL


def environment_chat_provider():
    """Legacy environment settings, without persisted administrator overrides."""
    protocol = normalize_protocol(_setting("VIDORA_CHAT_PROTOCOL"))
    base_url = _openai_base_url(_setting("VIDORA_CHAT_BASE_URL", "OPENAI_BASE_URL"), protocol) or DEFAULT_BASE_URL
    provider = {
        "api_key": _setting("VIDORA_CHAT_API_KEY", "OPENAI_API_KEY"),
        "base_url": base_url,
        "model": _setting("VIDORA_CHAT_MODEL") or _default_chat_model(base_url, protocol),
    }
    if protocol != "auto":
        provider["protocol"] = protocol
    return provider


def environment_transcription_provider():
    """Endpoint, key and model used for speech-to-text.

    Transcription follows the chat provider until it is pointed somewhere else:
    give it its own key or base URL to send audio to a second service. A Gemini
    address is transcribed by ``gemini-3.5-transcribe`` unless a model is chosen.
    """
    chat = environment_chat_provider()
    own_base_url = _setting("VIDORA_TRANSCRIPTION_BASE_URL").rstrip("/")
    base_url = own_base_url or chat["base_url"]
    protocol = normalize_protocol(_setting("VIDORA_TRANSCRIPTION_PROTOCOL"))
    if protocol == "auto" and not own_base_url:
        protocol = chat.get("protocol", "auto")
    provider = {
        "api_key": _setting("VIDORA_TRANSCRIPTION_API_KEY") or chat["api_key"],
        "base_url": base_url,
        "model": _setting("VIDORA_TRANSCRIPTION_MODEL") or _default_transcription_model(base_url, protocol),
    }
    if protocol != "auto":
        provider["protocol"] = protocol
    return provider


def chat_provider():
    provider = admin.managed_provider("chat")
    if provider is None:
        return environment_chat_provider()
    provider["base_url"] = _openai_base_url(provider["base_url"], provider.get("protocol", "auto"))
    return provider


def transcription_provider():
    provider = admin.managed_provider("transcription")
    if provider is not None:
        return provider
    # Preserve the existing environment-only fallback, but never send a managed
    # chat credential to an unrelated environment transcription endpoint.
    return environment_transcription_provider()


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
    try:
        return bool(chat_provider()["api_key"])
    except admin.AdminError:
        return False


def has_transcription_key():
    """Whether speech-to-text has a key of its own or through the chat provider."""
    try:
        return bool(transcription_provider()["api_key"])
    except admin.AdminError:
        return False


def _key_for(provider, hint):
    if not provider["api_key"]:
        raise RuntimeError(f"尚未設定 {hint}。")
    return provider["api_key"]


def _never_sent(reason):
    """True for failures that happen before any byte leaves, so a retry cannot repeat a call."""
    return isinstance(reason, (socket.gaierror, ConnectionRefusedError))


def _connection_message(request, reason):
    message = f"無法連線至 AI 服務：{reason}"
    if isinstance(reason, socket.gaierror):
        host = urllib.parse.urlsplit(request.full_url).hostname
        message += f"（無法解析 {host}，請檢查伺服器或容器的 DNS 與對外網路設定）"
    return message


def _transport_message(request, error, timeout):
    """Explain a failure that urllib did not wrap, without repeating the provider body."""
    if isinstance(error, TimeoutError):
        return f"AI 服務在 {timeout} 秒內未回應；請稍後再試。"
    return _connection_message(request, error)


def _retry_after_seconds(error):
    """The wait the provider asked for, or None when it did not name one.

    Only the duration is read from the response; the provider's message is
    still discarded, as everywhere else.
    """
    seconds = None
    headers = getattr(error, "headers", None)
    hint = headers.get("Retry-After") if headers else None
    if hint:
        try:
            seconds = float(str(hint).strip())
        except ValueError:
            seconds = None  # an HTTP date is not converted; the planned wait applies
    if seconds is None:
        try:
            body = error.read(4096).decode("utf-8", "replace")
        except Exception:
            body = ""
        match = _RETRY_DELAY_FIELD.search(body)
        if match:
            seconds = float(match.group(1))
    if seconds is None or seconds < 0:
        return None
    return min(seconds, RETRY_AFTER_LIMIT_SECONDS)


def _http_error_message(code):
    if code == 429:
        return f"AI 服務回應 429；{RATE_LIMIT_HINT}"
    if code == 503:
        return f"AI 服務回應 503；{UNAVAILABLE_HINT}"
    message = f"AI 服務回應 {code}；供應商回應內容未保存。"
    if code in (401, 403):
        message += AUTH_FAILURE_HINT
    return message


def _open(request, timeout=120, retry=True):
    network_delays = iter(NETWORK_RETRY_DELAYS if retry else ())
    http_delays = iter(HTTP_RETRY_DELAYS if retry else ())
    while True:
        try:
            with urllib.request.urlopen(request, timeout=timeout) as response:
                return response.headers, response.read()
        except urllib.error.HTTPError as error:
            code = error.code
            retryable = retry and code in HTTP_RETRY_CODES
            retry_after = _retry_after_seconds(error) if retryable else None
            error.close()
            delay = next(http_delays, None) if retryable else None
            if delay is None:
                raise RuntimeError(_http_error_message(code)) from error
            time.sleep(delay if retry_after is None else retry_after)
        except urllib.error.URLError as error:
            delay = next(network_delays, None)
            if delay is None or not _never_sent(error.reason):
                raise RuntimeError(_transport_message(request, error.reason, timeout)) from error
            time.sleep(delay)
        except (OSError, http.client.HTTPException) as error:
            # urllib wraps only failures while opening the socket. A timeout or
            # dropped connection while waiting for the answer escapes unwrapped,
            # and would otherwise reach the job as an unexplained "timed out".
            raise RuntimeError(_transport_message(request, error, timeout)) from error


def _request(url, data, api_key, content_type="application/json", timeout=120):
    request = urllib.request.Request(
        reachable_url(url),
        data=data,
        headers={"Authorization": f"Bearer {api_key}", "Content-Type": content_type},
        method="POST",
    )
    _, body = _open(request, timeout=timeout)
    response = json.loads(body.decode("utf-8"))
    usage.capture_tokens(response)
    return response


def _json_body(body, message):
    """Decode a response body, so junk is reported as an error and not a traceback."""
    try:
        return json.loads(body.decode("utf-8") or "{}")
    except ValueError as error:
        raise RuntimeError(f"{message}：{error}") from error


# Chat models sometimes wrap their JSON in a code fence or prefix it with a
# zero-width character; both make ``json.loads`` fail on an otherwise valid reply.
_JSON_INVISIBLE = "\ufeff\u200b\u200c\u200d\u2060"


def _parse_json_reply(raw):
    """Decode a model reply, tolerating code fences, invisible prefixes and surrounding prose."""
    text = str(raw or "").strip(_JSON_INVISIBLE + " \t\r\n")
    if text.startswith("```"):
        newline = text.find("\n")
        text = text[newline + 1:] if newline != -1 else text[3:]
        text = text.rstrip()
        if text.endswith("```"):
            text = text[:-3]
        text = text.strip(_JSON_INVISIBLE + " \t\r\n")
    try:
        return json.loads(text)
    except ValueError:
        start, end = text.find("{"), text.rfind("}")
        if 0 <= start < end:
            try:
                return json.loads(text[start:end + 1])
            except ValueError:
                pass
        raise


def _gemini_request(url, api_key, payload=None, timeout=GEMINI_TIMEOUT):
    """Call the native Gemini API, which authenticates with a key header."""
    headers = {"x-goog-api-key": api_key}
    data = None
    if payload is not None:
        data = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        headers["Content-Type"] = "application/json"
    _, body = _open(urllib.request.Request(url, data=data, headers=headers, method="POST"), timeout=timeout)
    response = _json_body(body, "Gemini API 回應無法解析") if body.strip() else {}
    usage.capture_tokens(response)
    return response


def generate_chapters(segments, duration_ms, check=lambda: None, progress=None, provider=None):
    from . import chapters

    selected = provider if provider is not None else chat_provider()
    return chapters.generate(
        segments, duration_ms,
        lambda messages, json_mode: complete(messages, json_mode=json_mode, provider=selected),
        _parse_json_reply, check=check, progress=progress,
    )


def complete(messages, json_mode=False, provider=None):
    provider = chat_provider() if provider is None else provider
    payload = {
        "model": provider["model"],
        "messages": messages,
        "temperature": 0.2,
    }
    if json_mode:
        payload["response_format"] = {"type": "json_object"}
    def send():
        response = _request(
            f"{provider['base_url']}/chat/completions",
            json.dumps(payload, ensure_ascii=False).encode("utf-8"),
            _key_for(provider, CHAT_KEY_HINT),
            timeout=CHAT_TIMEOUT,
        )
        usage.capture_tokens(response)
        return response["choices"][0]["message"]["content"]

    return usage.call(provider, "chat", send)


def transcribe_audio(audio_path, language="", provider=None):
    provider = transcription_provider() if provider is None else provider
    return usage.call(provider, "transcription", lambda: _transcribe_audio(provider, audio_path, language))


# A service can answer the OpenAI transcription endpoint with 404 while serving
# the native Gemini API. Once that is confirmed the address is remembered, so the
# later clips of the same job skip the endpoint that is not there.
_GEMINI_GATEWAYS = set()


def _transcription_protocol(provider):
    """The format speech is sent in.

    ``auto`` normally reads the address, but naming a Gemini or Muse model is
    the other sign that a proxy wants the native API.
    """
    protocol = normalize_protocol(provider.get("protocol"))
    if protocol in ("openai", "openai_compatible"):
        return "openai"
    if protocol == "gemini":
        return "gemini"
    if _is_meta(provider.get("base_url")):
        return "meta"
    if _is_meta_model(provider.get("model")) and not _is_gemini(provider.get("base_url")):
        return "meta"
    if _is_gemini_model(provider.get("model")):
        return "gemini"
    return resolve_protocol(provider["base_url"], protocol)


def _gemini_transcription_provider(provider):
    """The same service read as Gemini, with a model the native API can run.

    The OpenAI-compatible default is ``whisper-1``, which a Gemini endpoint does
    not know; only the model is replaced, so the address and key stay.
    """
    gemini = dict(provider)
    gemini.pop("protocol", None)
    model_is_explicit = gemini.pop("model_is_explicit", False)
    if not model_is_explicit and not _is_gemini_model(gemini.get("model")):
        gemini["model"] = GEMINI_TRANSCRIPTION_MODEL
    return gemini


def _is_http_error(error, code):
    """Whether an error came from a response with this status code."""
    cause = error.__cause__
    return isinstance(cause, urllib.error.HTTPError) and cause.code == code


def _transcribe_audio(provider, audio_path, language):
    _key_for(provider, TRANSCRIPTION_KEY_HINT)
    base_url = str(provider["base_url"]).rstrip("/")
    if _transcription_protocol(provider) == "meta":
        return _meta_transcribe(provider, audio_path, language)
    if base_url in _GEMINI_GATEWAYS:
        return _gemini_transcribe(
            _gemini_transcription_provider(provider), audio_path, language,
            roots=[_gemini_gateway_root(base_url)],
        )
    if _transcription_protocol(provider) == "gemini":
        roots = None
        if normalize_protocol(provider.get("protocol")) == "auto" and not _is_gemini(base_url):
            # The address is the gateway's OpenAI layer, so the native API is
            # reached through its /v1beta root without trying /v1 first.
            roots = [_gemini_gateway_root(base_url)]
        return _gemini_transcribe(_gemini_transcription_provider(provider), audio_path, language, roots=roots)
    try:
        return _openai_transcribe(provider, audio_path, language)
    except RuntimeError as error:
        if not _is_http_error(error, 404):
            raise
        if normalize_protocol(provider.get("protocol")) == "auto":
            try:
                transcription = _gemini_transcribe(
                    _gemini_transcription_provider(provider), audio_path, language,
                    roots=[_gemini_gateway_root(base_url)],
                )
            except RuntimeError:
                pass  # the OpenAI endpoint is the one missing, so its error is the one reported
            else:
                _GEMINI_GATEWAYS.add(base_url)
                return transcription
        raise RuntimeError(f"{error}{TRANSCRIPTION_NOT_FOUND_HINT}") from error


def _openai_transcribe(provider, audio_path, language):
    """Send the clip to an OpenAI-compatible ``/audio/transcriptions`` endpoint."""
    suffix = Path(audio_path).suffix.lower()
    if suffix not in GEMINI_AUDIO_TYPES:
        suffix = ".wav"
    mime_type = GEMINI_AUDIO_TYPES[suffix]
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
            f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"speech{suffix or '.wav'}\"\r\n"
            f"Content-Type: {mime_type}\r\n\r\n".encode()
        )
        body.extend(audio_file.read())
    body.extend(f"\r\n--{boundary}--\r\n".encode())
    return _request(
        f"{provider['base_url']}/audio/transcriptions",
        bytes(body),
        provider["api_key"],
        content_type=f"multipart/form-data; boundary={boundary}",
    )


def _meta_transcribe(provider, audio_path, language):
    """Send one clip to Meta's Muse file transcription endpoint.

    ``DIARIZATION`` returns both model-side voice activity detection and speaker
    labels. Meta has no word timings, so the turns themselves become cues.
    """
    request_payload = {
        "model": provider["model"],
        "audioEncoding": "WAV",
        "mode": "DIARIZATION",
    }
    if language:
        name = meta_language_name(language)
        if not name:
            raise RuntimeError(
                f"Meta 轉錄模型不支援語言「{language}」；請改用自動偵測，"
                "或選擇模型支援的語言。"
            )
        request_payload["languageBias"] = [name]

    temporary = None
    source = Path(audio_path)
    try:
        if source.suffix.lower() != ".wav":
            ffmpeg = shutil.which("ffmpeg")
            if not ffmpeg:
                raise RuntimeError(
                    "Meta 轉錄服務只接受 WAV 音訊，且找不到 ffmpeg 可轉檔。"
                )
            descriptor, name = tempfile.mkstemp(prefix="vidora-meta-", suffix=".wav")
            os.close(descriptor)
            temporary = Path(name)
            result = subprocess.run(
                [
                    ffmpeg, "-hide_banner", "-loglevel", "error", "-y",
                    "-i", str(source),
                    "-vn", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le",
                    str(temporary),
                ],
                capture_output=True,
                text=True,
                timeout=180,
                check=False,
            )
            if result.returncode:
                raise RuntimeError(f"FFmpeg 無法將音訊轉為 Meta 需要的 WAV：{result.stderr[-500:]}")
            source = temporary

        boundary = "----Vidora" + uuid.uuid4().hex
        body = bytearray()
        body.extend(
            f"--{boundary}\r\n"
            f"Content-Disposition: form-data; name=\"request\"\r\n"
            f"Content-Type: application/json\r\n\r\n"
            f"{json.dumps(request_payload, ensure_ascii=False)}\r\n".encode("utf-8")
        )
        body.extend(
            f"--{boundary}\r\n"
            f"Content-Disposition: form-data; name=\"audio\"; filename=\"speech.wav\"\r\n"
            f"Content-Type: audio/wav\r\n\r\n".encode()
        )
        body.extend(source.read_bytes())
        body.extend(f"\r\n--{boundary}--\r\n".encode())
        response = _request(
            _meta_transcription_url(provider["base_url"]),
            bytes(body),
            provider["api_key"],
            content_type=f"multipart/form-data; boundary={boundary}",
            timeout=META_TIMEOUT,
        )
        return _meta_transcript(response)
    finally:
        if temporary is not None:
            try:
                temporary.unlink()
            except OSError:
                pass


def _meta_turn_seconds(turn, *names):
    """Read a millisecond field from a Muse turn as seconds."""
    for name in names:
        value = turn.get(name)
        if value is None:
            continue
        try:
            return max(0.0, float(value) / 1000.0)
        except (TypeError, ValueError):
            continue
    return None


def _meta_speaker(turn):
    """A turn's speaker label, which is scoped to this one request."""
    speaker = turn.get("speaker")
    if isinstance(speaker, dict):
        speaker = speaker.get("label") or speaker.get("id") or speaker.get("name")
    return str(speaker or "").strip()


def _meta_transcript(response):
    """Shape a Muse response like the verbose JSON an OpenAI endpoint returns."""
    turns = response.get("turns") if isinstance(response.get("turns"), list) else []
    segments = []
    for turn in turns:
        if not isinstance(turn, dict):
            continue
        text = str(turn.get("transcript") or turn.get("text") or "").strip()
        if not text:
            continue
        start = _meta_turn_seconds(turn, "startMs", "start_ms", "startMillis")
        end = _meta_turn_seconds(turn, "endMs", "end_ms", "endMillis")
        if start is None:
            continue
        if end is None or end <= start:
            end = start + 0.05
        segment = {"start": start, "end": end, "text": text}
        speaker = _meta_speaker(turn)
        if speaker:
            segment["speaker"] = speaker
        segments.append(segment)

    text = str(response.get("transcript") or response.get("text") or "").strip()
    if not text and segments:
        text = "\n".join(segment["text"] for segment in segments)
    if not text and not segments:
        raise RuntimeError("Meta 轉錄服務沒有回傳文字，請稍後重試。")

    language = str(
        response.get("language") or response.get("languageCode")
        or response.get("detectedLanguage") or ""
    ).strip()
    if language:
        named = next(
            (code for code, name in META_LANGUAGE_NAMES.items() if name.lower() == language.lower()),
            "",
        )
        language = named or language.replace("_", "-").split("-", 1)[0].lower()
    return {"text": text, "language": language, "segments": segments}


def gemini_language_code(language):
    """The BCP-47 code the transcribe model expects for a provider language code."""
    value = str(language or "").strip()
    if not value:
        return ""
    if "-" in value:
        return value
    return GEMINI_LANGUAGE_CODES.get(value.lower(), value)


def _gemini_audio_type(audio_path):
    """The MIME type of a clip; Vidora prepares WAV unless told otherwise."""
    return GEMINI_AUDIO_TYPES.get(Path(audio_path).suffix.lower(), "audio/wav")


def _gemini_roots(base_url):
    """The native Gemini root behind an address that may carry /openai."""
    parts = urllib.parse.urlsplit(str(reachable_url(base_url)).rstrip("/"))
    path = parts.path.rstrip("/")
    if path.endswith(GEMINI_OPENAI_SUFFIX):
        path = path[: -len(GEMINI_OPENAI_SUFFIX)]
    version = path.rsplit("/", 1)[-1] if path else ""
    if not _VERSION_SEGMENT.fullmatch(version):
        version = GEMINI_BASE_VERSION
    origin = urllib.parse.urlunsplit((parts.scheme, parts.netloc, "", "", ""))
    return {"api": f"{origin}{path or '/' + version}"}


def _gemini_gateway_root(base_url):
    """The native Gemini root of a gateway addressed by its OpenAI layer.

    A gateway keeps ``/v1`` for the compatible layer and serves Gemini under
    ``/v1beta``, so a version segment in the address is replaced, not reused.
    """
    parts = urllib.parse.urlsplit(str(reachable_url(base_url)).rstrip("/"))
    path = parts.path.rstrip("/")
    if path.endswith(GEMINI_OPENAI_SUFFIX):
        path = path[: -len(GEMINI_OPENAI_SUFFIX)]
    head, _, last = path.rpartition("/")
    prefix = head if _VERSION_SEGMENT.fullmatch(last) else path
    origin = urllib.parse.urlunsplit((parts.scheme, parts.netloc, "", "", ""))
    return f"{origin}{prefix.rstrip('/')}/{GEMINI_BASE_VERSION}"


def _gemini_api_roots(base_url):
    """Where a Gemini service may answer, with a gateway root as the second try."""
    roots = [_gemini_roots(base_url)["api"]]
    if not _is_gemini(base_url):
        gateway = _gemini_gateway_root(base_url)
        if gateway.rstrip("/") != roots[0].rstrip("/"):
            roots.append(gateway)
    return roots


def _is_gemini_live_transcription_model(model):
    """Whether a Gemini model is the Live API streaming transcription variant."""
    name = str(model or "").strip().lower()
    if name.startswith("models/"):
        name = name[len("models/"):]
    return GEMINI_LIVE_MODEL_MARKER in name


def _live_field(value, name):
    """A protobuf JSON field, accepting both camelCase and snake_case."""
    if not isinstance(value, dict):
        return None
    if name in value:
        return value[name]
    snake = re.sub(r"(?<!^)(?=[A-Z])", "_", name).lower()
    return value.get(snake)


def _live_message(raw):
    """Decode one server frame; an unknown frame is ignored, not fatal."""
    if isinstance(raw, (bytes, bytearray, memoryview)):
        raw = bytes(raw).decode("utf-8", "replace")
    try:
        message = json.loads(raw)
    except (TypeError, ValueError):
        return {}
    return message if isinstance(message, dict) else {}


def _live_detail(value, api_key):
    """A provider message safe to show: never the key, never the full URL."""
    text = str(value or "")
    if api_key:
        text = text.replace(api_key, "***")
        text = text.replace(urllib.parse.quote(api_key), "***")
    return " ".join(text.split())[:300]


def _live_error_message(value):
    if isinstance(value, dict):
        for key in ("message", "status", "code"):
            if value.get(key):
                return str(value[key])
        return "未知錯誤"
    return str(value or "未知錯誤")


def _live_http_message(status):
    message = f"Gemini Live 轉錄連線失敗（HTTP {status}）；供應商回應內容未保存。"
    if status in (401, 403):
        message += AUTH_FAILURE_HINT
    elif status == 404:
        message += "請確認服務支援 Live API，或改用非串流的 gemini-3.5-transcribe。"
    return message


class _LiveHttpError(RuntimeError):
    """A Live API WebSocket handshake that answered with an HTTP status."""

    def __init__(self, status):
        self.status = status
        super().__init__(_live_http_message(status))


def _live_http_status(error):
    """The HTTP status of a rejected handshake, when the client exposes one."""
    for holder in (error, getattr(error, "response", None)):
        for name in ("status_code", "status"):
            status = getattr(holder, name, None)
            if status is None:
                continue
            try:
                return int(status)
            except (TypeError, ValueError):
                continue
    return None


def _live_close_is_clean(error):
    """Whether a WebSocket close was the normal 1000 completion."""
    close = getattr(error, "rcvd", None) or getattr(error, "sent", None)
    code = getattr(close, "code", None)
    if code is None:
        code = getattr(error, "code", None)
    return code == 1000


def _gemini_live_urls(roots, api_key):
    """WebSocket candidates for the native roots, key kept in the query string.

    The documented endpoint has no /v1beta prefix, but a proxy may mount the
    whole native API under one, so that mount is tried first when there is one.
    """
    urls = []
    for root in roots:
        parts = urllib.parse.urlsplit(str(root).rstrip("/"))
        scheme = "wss" if parts.scheme == "https" else "ws"
        paths = [GEMINI_LIVE_PATH]
        path = parts.path.rstrip("/")
        if path and path != f"/{GEMINI_BASE_VERSION}":
            paths.insert(0, f"{path}{GEMINI_LIVE_PATH}")
        for candidate in paths:
            url = f"{scheme}://{parts.netloc}{candidate}?{urllib.parse.urlencode({'key': api_key})}"
            if url not in urls:
                urls.append(url)
    return urls


def _gemini_live_pcm(audio_path):
    """Raw 16 kHz mono 16-bit PCM for the Live API, converting when needed."""
    try:
        with wave.open(str(audio_path), "rb") as clip:
            if (clip.getnchannels(), clip.getsampwidth(), clip.getframerate()) == (1, 2, 16000):
                frames = clip.getnframes()
                return clip.readframes(frames), frames / 16000
    except (wave.Error, EOFError):
        pass
    ffmpeg = shutil.which("ffmpeg")
    if not ffmpeg:
        raise RuntimeError("Gemini Live 轉錄需要 16 kHz 單聲道 WAV；找不到 FFmpeg 可轉換其他音訊。")
    result = subprocess.run(
        [
            ffmpeg, "-hide_banner", "-loglevel", "error", "-i", str(audio_path),
            "-vn", "-ac", "1", "-ar", "16000", "-f", "s16le", "-acodec", "pcm_s16le", "pipe:1",
        ],
        capture_output=True,
        timeout=120,
        check=False,
    )
    if result.returncode:
        detail = result.stderr.decode("utf-8", "replace")[-500:]
        raise RuntimeError(f"FFmpeg 音訊轉換失敗：{detail}")
    return result.stdout, len(result.stdout) / 32000


def _live_connect(url, **options):
    """Open one Live API WebSocket, with the package imported only on this path."""
    try:
        from websockets.sync.client import connect
    except ImportError as error:
        raise RuntimeError(
            "Gemini Live 轉錄需要 websockets 套件，請安裝 requirements.txt 的相依套件。"
        ) from error
    return connect(url, **options)


def _live_await_setup(connection, api_key):
    """Wait for ``setupComplete``; audio must not be sent before it."""
    deadline = time.monotonic() + GEMINI_LIVE_SETUP_TIMEOUT
    while True:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise RuntimeError(
                f"Gemini Live 轉錄工作階段在 {GEMINI_LIVE_SETUP_TIMEOUT} 秒內未就緒。"
            )
        try:
            raw = connection.recv(timeout=remaining)
        except TimeoutError as error:
            raise RuntimeError(
                f"Gemini Live 轉錄工作階段在 {GEMINI_LIVE_SETUP_TIMEOUT} 秒內未就緒。"
            ) from error
        except Exception as error:
            detail = _live_detail(error, api_key) or type(error).__name__
            raise RuntimeError(f"Gemini Live 轉錄工作階段建立失敗：{detail}") from error
        message = _live_message(raw)
        error = message.get("error")
        if error:
            detail = _live_detail(_live_error_message(error), api_key)
            raise RuntimeError(f"Gemini Live 轉錄工作階段建立失敗：{detail}")
        if _live_field(message, "setupComplete") is not None:
            return


def _live_close_failure(messages, detail, api_key):
    """The most useful message for a connection that ended mid-session."""
    while True:
        try:
            message = messages.get_nowait()
        except queue.Empty:
            break
        error = message.get("error") if isinstance(message, dict) else None
        if error:
            return f"Gemini Live 轉錄失敗：{_live_detail(_live_error_message(error), api_key)}"
    suffix = f"：{detail}" if detail else ""
    return f"Gemini Live 轉錄連線中斷{suffix}"


def _live_send_pcm(connection, pcm, messages, errors, api_key):
    """Stream the clip in 100 ms chunks, stopping as soon as the socket fails."""
    for offset in range(0, len(pcm), GEMINI_LIVE_CHUNK_BYTES):
        if not errors.empty():
            _, detail = errors.get()
            raise RuntimeError(_live_close_failure(messages, detail, api_key))
        chunk = base64.b64encode(pcm[offset:offset + GEMINI_LIVE_CHUNK_BYTES]).decode("ascii")
        try:
            connection.send(json.dumps({"realtimeInput": {"audio": {
                "data": chunk,
                "mimeType": "audio/pcm;rate=16000",
            }}}))
        except Exception as error:
            detail = _live_detail(error, api_key) or type(error).__name__
            raise RuntimeError(_live_close_failure(messages, detail, api_key)) from error


def _live_collect(messages, errors, api_key):
    """Collect finalized utterances until the server goes quiet.

    A finalized transcript is emitted when a spoken turn ends, and the stream
    has no explicit "everything is done" frame, so the end of a batch is the
    connection closing or a few quiet seconds after ``audioStreamEnd``.
    """
    utterances = []
    latest_usage = None
    last_event = time.monotonic()
    deadline = last_event + GEMINI_LIVE_COLLECT_SECONDS
    while True:
        now = time.monotonic()
        idle_left = GEMINI_LIVE_IDLE_SECONDS - (now - last_event)
        total_left = deadline - now
        if idle_left <= 0 or total_left <= 0:
            break
        try:
            message = messages.get(timeout=min(idle_left, total_left, 0.5))
        except queue.Empty:
            continue
        last_event = time.monotonic()
        if message is _LIVE_CLOSED:
            clean, detail = errors.get() if not errors.empty() else (False, "")
            if utterances:
                break
            if clean:
                break
            raise RuntimeError(_live_close_failure(messages, detail, api_key))
        error = message.get("error")
        if error:
            detail = _live_detail(_live_error_message(error), api_key)
            raise RuntimeError(f"Gemini Live 轉錄失敗：{detail}")
        found = _live_field(message, "usageMetadata")
        if isinstance(found, dict):
            latest_usage = found
        content = _live_field(message, "serverContent")
        if not isinstance(content, dict):
            continue
        final = _live_field(content, "inputTranscription")
        if not isinstance(final, dict):
            continue
        text = str(final.get("text") or "").strip()
        if not text:
            continue
        utterances.append({
            "text": text,
            "start": _duration_seconds(_live_field(final, "startOffset")),
            "end": _duration_seconds(_live_field(final, "endOffset")),
            "language": str(_live_field(final, "languageCode") or "").strip(),
        })
    return utterances, latest_usage


def _duration_seconds(value):
    """A protobuf Duration such as ``"1.5s"`` or ``{"seconds": 1, "nanos": 5e8}``."""
    if isinstance(value, dict):
        try:
            return float(value.get("seconds") or 0) + float(value.get("nanos") or 0) / 1e9
        except (TypeError, ValueError):
            return None
    if isinstance(value, (int, float)) and not isinstance(value, bool):
        return float(value)
    return _offset_seconds(value)


def _gemini_language_from_tag(tag):
    """The provider language code behind a BCP-47 tag the Live API reported."""
    value = str(tag or "").strip()
    if not value:
        return ""
    for code, bcp in GEMINI_LANGUAGE_CODES.items():
        if bcp.casefold() == value.casefold():
            return code
    return value.replace("_", "-").split("-", 1)[0].lower()


def _live_tokens(text):
    """Split a finalized utterance into word-like pieces for cue building."""
    tokens = []
    for token in _LIVE_TOKEN.findall(str(text or "")):
        while _display_width(token) > GEMINI_SEGMENT_MAX_WIDTH:
            cut = 1
            for index in range(1, len(token) + 1):
                if _display_width(token[:index]) > GEMINI_SEGMENT_MAX_WIDTH:
                    break
                cut = index
            tokens.append(token[:cut])
            token = token[cut:]
        if token:
            tokens.append(token)
    return tokens


def _live_words(utterance):
    """Interpolate word-like times inside one utterance, for cue cutting only."""
    tokens = _live_tokens(utterance["text"])
    weights = [max(1, _display_width(token)) for token in tokens]
    total = float(sum(weights)) or 1.0
    span = max(0.0, utterance["end"] - utterance["start"])
    cursor = utterance["start"]
    words = []
    for token, weight in zip(tokens, weights):
        end = min(utterance["end"], cursor + span * weight / total)
        words.append({
            "text": token,
            "start_offset": f"{cursor:.3f}s",
            "end_offset": f"{max(cursor, end):.3f}s",
        })
        cursor = end
    return words


def _live_transcript(utterances, duration):
    """Shape collected utterances like the verbose JSON an OpenAI endpoint returns.

    Utterance offsets are used when every one of them has a usable span;
    otherwise each turn gets a share of the clip by its text length. Cues are
    cut for readability, and word timings are dropped because the Live API
    never reported them.
    """
    duration = max(0.0, float(duration))
    exact = all(
        utterance["start"] is not None
        and utterance["end"] is not None
        and utterance["end"] > utterance["start"]
        for utterance in utterances
    )
    if exact:
        for utterance in utterances:
            start = min(max(0.0, utterance["start"]), max(0.0, duration - 0.01))
            utterance["start"] = start
            utterance["end"] = min(duration, max(start + 0.01, utterance["end"]))
    else:
        weights = [max(1, _display_width(utterance["text"])) for utterance in utterances]
        total = float(sum(weights))
        cursor = 0.0
        for utterance, weight in zip(utterances, weights):
            length = duration * weight / total
            utterance["start"] = cursor
            utterance["end"] = min(duration, cursor + length)
            cursor = utterance["end"]
    segments = []
    for utterance in utterances:
        segments.extend(_gemini_segments(_live_words(utterance)))
    for segment in segments:
        segment.pop("words", None)
    reported = next((utterance["language"] for utterance in utterances if utterance["language"]), "")
    return {
        "text": "\n".join(utterance["text"] for utterance in utterances),
        "language": _gemini_language_from_tag(reported),
        "segments": segments,
    }


def _gemini_live_transcribe(provider, audio_path, language="", roots=None):
    """Stream one clip through the Gemini Live API and assemble its transcript."""
    api_key = provider["api_key"]
    model = str(provider["model"]).strip()
    wire_model = model if model.startswith("models/") else f"models/{model}"
    pcm, duration = _gemini_live_pcm(audio_path)
    if not pcm:
        raise RuntimeError("Gemini Live 轉錄沒有收到可傳送的音訊。")
    setup = {
        "setup": {
            "model": wire_model,
            "generationConfig": {"responseModalities": ["TEXT"]},
            "inputAudioTranscription": {},
        },
    }
    code = gemini_language_code(language)
    if code:
        setup["setup"]["inputAudioTranscription"]["languageCodes"] = [code]

    urls = _gemini_live_urls(roots or _gemini_api_roots(provider["base_url"]), api_key)
    failure = None
    for index, url in enumerate(urls):
        try:
            return _gemini_live_session(url, api_key, setup, pcm, duration)
        except _LiveHttpError as error:
            failure = error
            if error.status == 404 and index + 1 < len(urls):
                continue
            raise
    raise failure or RuntimeError("Gemini Live 轉錄連線失敗。")


def _gemini_live_session(url, api_key, setup, pcm, duration):
    """One WebSocket session: setup, the whole clip, then finalized turns."""
    try:
        connection = _live_connect(
            url,
            open_timeout=GEMINI_LIVE_SETUP_TIMEOUT,
            close_timeout=5,
            max_size=8 * 1024 * 1024,
        )
    except _LiveHttpError:
        raise
    except Exception as error:
        status = _live_http_status(error)
        if status is not None:
            raise _LiveHttpError(status) from error
        detail = _live_detail(error, api_key) or type(error).__name__
        raise RuntimeError(f"無法連線 Gemini Live 轉錄服務：{detail}") from error

    messages = queue.Queue()
    errors = queue.Queue()
    stop = threading.Event()

    def read():
        while not stop.is_set():
            try:
                raw = connection.recv(timeout=1)
            except TimeoutError:
                continue
            except Exception as error:
                detail = _live_detail(error, api_key) or type(error).__name__
                errors.put((_live_close_is_clean(error), detail))
                messages.put(_LIVE_CLOSED)
                return
            messages.put(_live_message(raw))

    reader = None
    try:
        connection.send(json.dumps(setup, ensure_ascii=False))
        _live_await_setup(connection, api_key)
        reader = threading.Thread(target=read, name="gemini-live", daemon=True)
        reader.start()
        _live_send_pcm(connection, pcm, messages, errors, api_key)
        connection.send(json.dumps({"realtimeInput": {"audioStreamEnd": True}}))
        utterances, latest_usage = _live_collect(messages, errors, api_key)
        if latest_usage:
            usage.capture_tokens({"usageMetadata": latest_usage})
        if not utterances:
            raise RuntimeError("Gemini Live 轉錄服務沒有回傳文字，請稍後重試。")
        return _live_transcript(utterances, duration)
    finally:
        stop.set()
        if reader is not None:
            reader.join(timeout=2)
        try:
            connection.close()
        except Exception:
            pass


_LIVE_CLOSED = object()


def _gemini_transcribe(provider, audio_path, language="", roots=None):
    """Transcribe one clip with the native Gemini API.

    The clip travels inline as base64, so a single request does the whole job and
    a proxy without the Files API still works. A speech clip is at most
    a few minutes of 16 kHz mono WAV, well below the inline request limit.
    The streaming ``-transcribe-live`` variant speaks the Live API instead.
    """
    if _is_gemini_live_transcription_model(provider["model"]):
        return _gemini_live_transcribe(provider, audio_path, language, roots=roots)
    api_key = provider["api_key"]
    payload = {
        "model": provider["model"],
        # The Interactions API takes a list of steps. A bare content part is
        # legal, but gateways that forward only the step's text then drop the
        # audio, so the clip always travels inside a ``user_input`` step.
        "input": [{"type": "user_input", "content": [{
            "type": "audio",
            "data": base64.b64encode(Path(audio_path).read_bytes()).decode("ascii"),
            "mime_type": _gemini_audio_type(audio_path),
        }]}],
    }
    if "transcribe" in provider["model"].lower():
        transcription = {"mode": {"type": "verbatim", "timestamp_granularities": ["word"]}}
        code = gemini_language_code(language)
        if code:
            transcription["language_codes"] = [code]
        payload["generation_config"] = {"transcription_config": transcription}
    else:
        # A general Gemini model reads audio through a prompt and answers with
        # plain text, so the clip becomes a single subtitle.
        payload["input"][0]["content"].insert(0, {"type": "text", "text": "逐字轉錄這段音訊，只回傳逐字稿文字。"})
    candidates = roots or _gemini_api_roots(provider["base_url"])
    for index, root in enumerate(candidates):
        try:
            response = _gemini_request(f"{root}/interactions", api_key, payload)
        except RuntimeError as error:
            if index + 1 < len(candidates) and _is_http_error(error, 404):
                continue
            raise
        return _gemini_transcript(response)


def _gemini_transcript(response):
    """Shape an interaction like the verbose JSON an OpenAI endpoint returns."""
    blocks = [block for block in response.get("outputs") or [] if isinstance(block, dict)]
    for step in response.get("steps") or []:
        contents = step.get("content") if isinstance(step, dict) else None
        blocks.extend(block for block in contents or [] if isinstance(block, dict))
    text = str(response.get("output_text") or "").strip()
    if not text:
        text = " ".join(
            str(block.get("text") or "").strip()
            for block in blocks
            if str(block.get("type") or "") == "text"
        ).strip()
    words = [
        annotation
        for block in blocks
        for annotation in block.get("annotations") or []
        if isinstance(annotation, dict) and annotation.get("type") == "word_info"
    ]
    segments = _gemini_segments(words)
    if not text and not segments:
        raise RuntimeError("Gemini 轉錄服務沒有回傳文字，請稍後重試。")
    if not segments and len(text) <= 80 and _MISSING_AUDIO_REPLY.search(text):
        raise RuntimeError(MISSING_AUDIO_HINT)
    # The interaction does not report the detected language, so detection is left
    # to the caller instead of being invented here.
    return {"text": text, "language": "", "segments": segments}


def _gemini_segments(words):
    """Group word annotations into readable cues with natural break points."""
    segments = []
    cue = {"parts": [], "words": [], "start": None, "end": None}
    for word in words:
        text = str(word.get("text") or "").strip()
        if not text:
            continue
        start = _offset_seconds(word.get("start_offset"))
        end = _offset_seconds(word.get("end_offset"))
        if cue["parts"] and _cue_is_full(cue, start, end, text):
            segments.append(_cue(cue))
            cue = {"parts": [], "words": [], "start": None, "end": None}
        cue["parts"].append(text)
        if start is not None and end is not None and end >= start:
            cue["words"].append({"text": text, "start": start, "end": end})
        if cue["start"] is None and start is not None:
            cue["start"] = start
        if end is not None:
            cue["end"] = end
    if cue["parts"]:
        segments.append(_cue(cue))
    return segments


def _cue_is_full(cue, start, end, next_text=""):
    """Whether to close the cue before adding the next annotated word."""
    if cue["end"] is not None and start is not None and start - cue["end"] > GEMINI_SEGMENT_GAP_SECONDS:
        return True
    if cue["start"] is not None and end is not None and end - cue["start"] >= GEMINI_SEGMENT_MAX_SECONDS:
        return True
    text = _join_words(cue["parts"])
    width = _display_width(text)
    next_is_punctuation = bool(_PUNCTUATION_BEFORE.match(next_text))
    if width >= GEMINI_SEGMENT_MAX_WIDTH and not next_is_punctuation:
        return True
    if next_text and not next_is_punctuation:
        next_width = _display_width(_join_words(cue["parts"] + [next_text]))
        if next_width > GEMINI_SEGMENT_MAX_WIDTH:
            return True
    return width >= GEMINI_SEGMENT_TARGET_WIDTH and text.rstrip()[-1:] in GEMINI_SEGMENT_BREAKS


def _display_width(text):
    """Estimate subtitle width so full-width scripts get a shorter text budget."""
    return sum(
        2 if unicodedata.east_asian_width(character) in {"F", "W"} else 1
        for character in text
    )


def _cue(cue):
    start = cue["start"] if cue["start"] is not None else 0.0
    end = cue["end"] if cue["end"] is not None else start
    result = {"start": round(start, 3), "end": round(max(end, start), 3), "text": _join_words(cue["parts"])}
    if cue.get("words"):
        result["words"] = [
            {"text": word["text"], "start": round(word["start"], 3), "end": round(word["end"], 3)}
            for word in cue["words"]
        ]
    return result


def _join_words(parts):
    """Join word annotations into one string, without spaces inside CJK text."""
    text = ""
    for part in parts:
        if text and not _takes_no_space(text, part):
            text += " "
        text += part
    return text


def _takes_no_space(text, part):
    if _PUNCTUATION_AFTER.search(text) or _PUNCTUATION_BEFORE.match(part):
        return True
    return bool(_CJK_CHAR.search(text[-1]) and _CJK_CHAR.search(part[0]))


def _offset_seconds(value):
    """An interaction offset such as ``"0.450s"`` as seconds, or None."""
    match = _OFFSET_SECONDS.fullmatch(str(value or ""))
    return float(match.group(1)) if match else None


def translate_batch(segments, glossary, preceding_context=""):
    dictionary = "\n".join(
        f"- {term['source']} → {term['target']}" for term in glossary if term.get("source") and term.get("target")
    ) or "（未提供）"
    items = [{"id": index, "text": segment["source_text"]} for index, segment in enumerate(segments)]
    raw, returned = _request_translations(items, dictionary, preceding_context)
    by_id = dict(returned)
    expected = range(len(segments))
    blank = [index for index in expected if index in by_id and not by_id[index]]
    # A blank translation is as unusable as a missing one; the cue must never
    # be written as if its original were the Chinese result.
    missing = [index for index in expected if not by_id.get(index)]
    unexpected = sorted(set(by_id) - set(expected))
    if missing or unexpected:
        returned_ids = [index for index, _ in returned]
        summary = f"預期 {len(segments)} 筆，收到 {len(returned)} 筆"
        if missing:
            summary += f"；缺少 id：{_id_list(missing)}"
        if blank:
            summary += f"；空白譯文 id：{_id_list(blank)}"
        if unexpected:
            summary += f"；多餘 id：{_id_list(unexpected)}"
        recovered = {}
        if missing and not unexpected and len(by_id) == len(returned):
            recovered = _recover_short_reply(items, returned, missing, dictionary, preceding_context)
        if any(not by_id.get(index) and index not in recovered for index in expected):
            raise TranslationFormatError(
                f"翻譯服務未依序回傳所有字幕（{summary}），請稍後重試。",
                _translation_detail(expected, returned_ids, raw, blank, missing),
            )
        by_id.update(recovered)
    return [by_id[index] for index in expected]


def translate_title(title):
    """Render one source title as a short Traditional Chinese title, or "" when unchanged."""
    source = " ".join(str(title or "").split())[:160]
    if not source:
        return ""
    raw = complete([
        {"role": "system", "content": "你是熟悉台灣用語的專業影片標題譯者。"},
        {"role": "user", "content": (
            "把下面的影片標題翻譯成自然、精簡的台灣繁體中文。"
            "保留人名、品牌、產品名、程式碼、專有名詞與數字；不要加引號、說明或原始標題。"
            "只回傳翻譯後的一行標題。\n"
            f"標題：{source}"
        )},
    ])
    translated = clean_title_translation(raw)
    return "" if translated == source else translated


def clean_title_translation(raw):
    """Keep a title reply to one plain line; models sometimes wrap it in fences or notes."""
    text = str(raw or "").strip()
    if text.startswith("```"):
        lines = text.splitlines()[1:]
        if lines and lines[-1].strip() == "```":
            lines = lines[:-1]
        text = "\n".join(lines)
    lines = [line.strip() for line in text.splitlines() if line.strip()]
    if not lines:
        return ""
    text = lines[0]
    text = re.sub(r"^(?:繁體中文|中文|標題|翻譯)\s*[：:]\s*", "", text)
    text = text.strip("*# \t\"'“”‘’「」『』《》")
    return " ".join(text.split())[:160].strip()


def translate_cue_batch(segments, glossary, preceding_context=""):
    """Translate source cues into target-language cues with validated source-time mappings."""
    dictionary = "\n".join(
        f"- {term['source']} → {term['target']}" for term in glossary if term.get("source") and term.get("target")
    ) or "（未提供）"
    items = []
    source_by_id = {}
    untranslated = set()
    for segment in segments:
        segment_id = int(segment["id"])
        source_by_id[segment_id] = segment
        if not str(segment.get("source_text") or "").strip():
            # Nothing to translate. Asking anyway invites exactly the blank
            # reply that used to fail the whole batch.
            untranslated.add(segment_id)
            continue
        words = segment.get("word_timings") or []
        items.append({
            "id": segment_id,
            "text": segment["source_text"],
            "words": [
                {"index": index, "text": word.get("text", ""),
                 "start_ms": word.get("start_ms"), "end_ms": word.get("end_ms")}
                for index, word in enumerate(words)
            ],
        })
    raw = ""
    by_id = {}
    if items:
        raw, by_id = _request_cue_translations(items, dictionary, preceding_context)
        by_id, raw = _recover_cue_reply(
            source_by_id, by_id, items, dictionary, preceding_context, raw,
        )
    results = []
    blank = []
    missing = []
    for segment_id, segment in source_by_id.items():
        if segment_id in untranslated:
            results.append({"id": segment_id, "text": "", "cues": []})
            continue
        entry = by_id.get(segment_id)
        if entry is None:
            missing.append(segment_id)
            continue
        text, normalized_fragments = _cue_translation(segment, entry)
        if not text:
            blank.append(segment_id)
            continue
        if not normalized_fragments:
            normalized_fragments = [{
                "text": text,
                "start_ms": int(segment["start_ms"]),
                "end_ms": int(segment["end_ms"]),
                "source_segment_ids": [segment_id],
                "source_word_ranges": [],
            }]
        results.append({"id": segment_id, "text": text, "cues": normalized_fragments})
    if missing or blank:
        parts = []
        if missing:
            parts.append(f"缺少字幕 id：{_id_list(sorted(missing))}")
        if blank:
            parts.append(f"空白字幕 id：{_id_list(blank)}")
        raise TranslationFormatError(
            f"翻譯服務回傳不完整的譯文（{'；'.join(parts)}），請稍後重試。",
            _translation_detail(
                sorted(source_by_id),
                [key for key, value in by_id.items() if str(value.get("text") or "").strip()],
                raw, blank, missing,
            ),
        )
    return results


def _request_cue_translations(items, dictionary, preceding_context):
    """Ask the model for cue translations; return its raw reply and the entries keyed by id."""
    prompt = (
        "將影片字幕翻譯成台灣繁體中文。保留人名、產品名、程式碼和語氣；依術語表統一用詞。"
        "只回傳 JSON：{\"translations\":[{\"id\":1,\"text\":\"完整譯文\","
        "\"fragments\":[{\"text\":\"譯文片段\",\"word_start\":0,\"word_end\":3}]}]}。"
        "每個輸入 id 必須剛好回傳一次。只翻譯該 id，不要合併不同 id。"
        "每個 id 都有自己的字幕時間；前文僅用於判斷語境，不是待翻譯內容。"
        "使用簡潔自然的字幕語句，避免解釋或冗詞，通常以約 20 個中文字為目標；仍須保留重要資訊。"
        "只有輸入 words 非空時才可回傳 fragments，且須按原文詞序把整段 words 完整、連續、不重疊地分配到 fragments；"
        "word_start/word_end 是該 cue 的 words 陣列索引，兩端皆包含。每個 fragment 的文字須完整保留對應原文內容。"
        "輸入沒有 words 時，省略 fragments，不得自行估計詞級時間或拆段。\n"
        f"術語表：\n{dictionary}\n"
        f"前文（用於語境）：\n{preceding_context[-1200:]}\n"
        f"待翻譯片段：\n{json.dumps(items, ensure_ascii=False)}"
    )
    raw = complete([
        {"role": "system", "content": "你是熟悉台灣用語的專業影片字幕譯者。"},
        {"role": "user", "content": prompt},
    ], json_mode=True)
    try:
        entries = _parse_json_reply(raw).get("translations", [])
        by_id = {}
        for item in entries:
            if not isinstance(item, dict) or "id" not in item:
                continue
            segment_id = int(item["id"])
            if segment_id in by_id:
                raise ValueError(f"duplicate id {segment_id}")
            by_id[segment_id] = item
    except (ValueError, TypeError, AttributeError) as error:
        raise TranslationFormatError(
            f"翻譯服務回傳的內容無法解析（{type(error).__name__}：{error}），請稍後重試。",
            _translation_detail([item["id"] for item in items], [], raw),
        ) from error
    return raw, by_id


def _cue_translation(segment, entry):
    """Return the translated text and its word-aligned cues for one reply entry."""
    segment_id = int(segment["id"])
    text = str(entry.get("text") or "").strip()
    normalized_fragments = []
    words = segment.get("word_timings") or []
    fragments = entry.get("fragments")
    valid_ranges = []
    if words and isinstance(fragments, list) and fragments:
        for fragment in fragments:
            try:
                fragment_text = str(fragment.get("text") or "").strip()
                word_start = int(fragment["word_start"])
                word_end = int(fragment["word_end"])
            except (AttributeError, KeyError, TypeError, ValueError):
                valid_ranges = []
                break
            if (not fragment_text or word_start < 0 or word_end < word_start
                    or word_end >= len(words)):
                valid_ranges = []
                break
            valid_ranges.append((word_start, word_end, fragment_text))
        if valid_ranges and valid_ranges[0][0] == 0 and valid_ranges[-1][1] == len(words) - 1:
            if all(valid_ranges[index][1] + 1 == valid_ranges[index + 1][0]
                   for index in range(len(valid_ranges) - 1)):
                for word_start, word_end, fragment_text in valid_ranges:
                    first, last = words[word_start], words[word_end]
                    start = max(int(segment["start_ms"]), int(first["start_ms"]))
                    end = min(int(segment["end_ms"]), int(last["end_ms"]))
                    if end <= start:
                        normalized_fragments = []
                        break
                    normalized_fragments.append({
                        "text": fragment_text,
                        "start_ms": start,
                        "end_ms": end,
                        "source_segment_ids": [segment_id],
                        "source_word_ranges": [{
                            "segment_id": segment_id,
                            "word_start": word_start,
                            "word_end": word_end,
                        }],
                    })
    if normalized_fragments:
        text = _join_words([fragment["text"] for fragment in normalized_fragments])
    return text, normalized_fragments


def _recover_cue_reply(source_by_id, by_id, items, dictionary, preceding_context, raw):
    """Ask again for the cues the model left out or answered with an empty translation.

    Only the affected cues are repeated, so the request stays small and the rest of
    the reply is kept. A reply that skipped an id may also have cut off its last cue,
    which is asked for again in the first round. Cues still missing or blank after
    those retries get one simpler text-only request before an error is raised.
    """
    needed = {
        item["id"] for item in items
        if item["id"] not in by_id or not _cue_translation(source_by_id[item["id"]], by_id[item["id"]])[0]
    }
    wanted = set(needed)
    if by_id and len(by_id) < len(items):
        wanted.add(list(by_id)[-1])
    for _ in range(TRANSLATION_RETRY_LIMIT):
        if not needed:
            break
        try:
            retried_raw, extra = _request_cue_translations(
                [item for item in items if item["id"] in wanted], dictionary, preceding_context,
            )
        except TranslationFormatError:
            break
        raw = retried_raw
        for segment_id in wanted:
            entry = extra.get(segment_id)
            if entry is not None and _cue_translation(source_by_id[segment_id], entry)[0]:
                by_id[segment_id] = entry
                needed.discard(segment_id)
        wanted = set(needed)
    if needed:
        fallback_items = [
            {"id": item["id"], "text": item["text"]}
            for item in items if item["id"] in needed
        ]
        try:
            fallback_raw, fallback = _request_translations(
                fallback_items, dictionary, preceding_context,
            )
        except TranslationFormatError:
            return by_id, raw
        raw = fallback_raw
        for segment_id, text in fallback:
            if segment_id in needed and text:
                by_id[segment_id] = {"id": segment_id, "text": text}
                needed.discard(segment_id)
    return by_id, raw


def _request_translations(items, dictionary, preceding_context):
    """Ask the model to translate ``items``; return the raw reply and its ``(id, text)`` pairs."""
    prompt = (
        "將影片逐字稿翻譯成台灣繁體中文。保留人名、產品名、程式碼和語氣；依術語表統一用詞。"
        "只回傳 JSON：{\"translations\":[{\"id\":0,\"text\":\"...\"}]}。"
        "每一個輸入 id 必須剛好回傳一次，不要合併字幕。"
        "每個 id 都有自己的字幕時間，只翻譯該 id 的原文；不得補完原文沒有的後續句子，或把前後 id 的意思挪到這一段。"
        "前文僅供判斷人名、指涉和用詞，不是待翻譯內容。若原文是不完整語句，只翻譯該片段，不自行補完。"
        "使用簡潔自然的字幕語句，避免解釋或冗詞，通常以約 20 個中文字為目標；仍須保留該段的重要資訊。\n"
        f"術語表：\n{dictionary}\n"
        f"前文（用於語境）：\n{preceding_context[-1200:]}\n"
        f"待翻譯片段：\n{json.dumps(items, ensure_ascii=False)}"
    )
    raw = complete([
        {"role": "system", "content": "你是熟悉台灣用語的專業影片字幕譯者。"},
        {"role": "user", "content": prompt},
    ], json_mode=True)
    try:
        translated = _parse_json_reply(raw).get("translations", [])
        returned = [
            (int(item["id"]), str(item["text"]).strip())
            for item in translated if "id" in item and "text" in item
        ]
    except (ValueError, TypeError, AttributeError) as error:
        raise TranslationFormatError(
            f"翻譯服務回傳的內容無法解析（{type(error).__name__}：{error}），請稍後重試。",
            _translation_detail([item["id"] for item in items], [], raw),
        ) from error
    return raw, returned


def _recover_short_reply(items, returned, missing, dictionary, preceding_context):
    """Re-request the subtitles a short reply left out; return whatever was recovered.

    The reply stopped early, so its last item may be cut off as well and is asked for again,
    but only in the first round and only alongside the missing ids. The original ids are kept,
    and ids that were not asked for are ignored.
    """
    needed = set(missing)
    wanted = set(needed)
    if returned:
        wanted.add(returned[-1][0])
    recovered = {}
    for _ in range(TRANSLATION_RETRY_LIMIT):
        pending = [item for item in items if item["id"] in wanted]
        try:
            _, extra = _request_translations(pending, dictionary, preceding_context)
        except TranslationFormatError:
            break
        for index, text in extra:
            if index in wanted and text:
                recovered[index] = text
                needed.discard(index)
        if not needed:
            break
        wanted = set(needed)
    return recovered


class TranslationFormatError(RuntimeError):
    """The translation reply did not cover every subtitle; ``detail`` has the evidence."""

    def __init__(self, message, detail=""):
        super().__init__(message)
        self.detail = detail


TRANSLATION_RAW_LIMIT = 8000
TRANSLATION_ID_LIMIT = 20
TRANSLATION_RETRY_LIMIT = 2


def _id_list(ids):
    shown = ", ".join(str(index) for index in ids[:TRANSLATION_ID_LIMIT])
    return shown + (f" …等共 {len(ids)} 筆" if len(ids) > TRANSLATION_ID_LIMIT else "")


def _translation_detail(expected_ids, returned_ids, raw, blank_ids=(), missing_ids=None):
    text = str(raw or "")
    expected = list(expected_ids)
    counts = collections.Counter(returned_ids)
    duplicated = sorted(index for index, count in counts.items() if count > 1)
    lines = [
        f"預期字幕數：{len(expected)}（id {_id_list(expected)}）" if expected else "預期字幕數：0",
        f"收到的 id（依回傳順序）：{_id_list(returned_ids) or '（無）'}",
        f"重複的 id：{_id_list(duplicated) if duplicated else '（無）'}",
    ]
    if missing_ids is not None:
        lines.append(f"缺少的 id：{_id_list(sorted(missing_ids)) or '（無）'}")
    lines.append(f"空白譯文的 id：{_id_list(blank_ids) if blank_ids else '（無）'}")
    clipped = text[:TRANSLATION_RAW_LIMIT]
    suffix = f"，已截斷，共 {len(text)} 字元" if len(text) > len(clipped) else ""
    lines.append(f"翻譯服務原始回應（{len(clipped)} 字元{suffix}）：")
    lines.append(clipped or "（空白）")
    return "\n".join(lines)


# ---------------------------------------------------------------------------
# AI transcript correction (multi-pass, source-side, before translation)
# ---------------------------------------------------------------------------

CORRECTION_BATCH = 30
CORRECTION_ID_LIMIT = 20
CORRECTION_RETRY_LIMIT = 2
CORRECTION_CONTEXT_CHARS = 1200
CORRECTION_RAW_LIMIT = 8000


def ai_correction_passes(default=None):
    """The number of AI correction passes.

    An explicit job setting (``default``, ``None`` when the job has none) wins;
    otherwise the environment pins the deployment default (built-in 2); every
    value is clamped to 0–4, where 0 disables the stage.
    """
    if default is not None:
        try:
            value = int(default)
        except (TypeError, ValueError):
            value = 2
        return max(0, min(4, value))
    try:
        value = int(os.environ.get("VIDORA_AI_CORRECTION_PASSES", "2"))
    except (TypeError, ValueError):
        value = 2
    return max(0, min(4, value))


class TranscriptCorrectionFormatError(RuntimeError):
    """The correction reply did not cover every cue; ``detail`` has the evidence."""

    def __init__(self, message, detail=""):
        super().__init__(message)
        self.detail = detail


def _correction_detail(expected_ids, returned_ids, raw, missing_ids=(), invalid_ids=()):
    text = str(raw or "")
    counts = collections.Counter(int(index) for index in returned_ids)
    duplicated = sorted(index for index, count in counts.items() if count > 1)
    lines = [
        f"預期字幕數：{len(expected_ids)}（id {_id_list(expected_ids)}）" if expected_ids else "預期字幕數：0",
        f"收到的 id（依回傳順序）：{_id_list(returned_ids) or '（無）'}",
        f"重複的 id：{_id_list(duplicated) if duplicated else '（無）'}",
        f"缺少的 id：{_id_list(sorted(missing_ids)) or '（無）'}",
        f"回覆不可用的 id：{_id_list(sorted(invalid_ids)) or '（無）'}",
    ]
    clipped = text[:CORRECTION_RAW_LIMIT]
    suffix = f"，已截斷，共 {len(text)} 字元" if len(text) > len(clipped) else ""
    lines.append(f"校正服務原始回應（{len(clipped)} 字元{suffix}）：")
    lines.append(clipped or "（空白）")
    return "\n".join(lines)


def _correction_usable(text, corrected):
    """A reply is usable when it is neither blank, a rewrite, nor a deletion.

    A correction is allowed to keep the original text, but a reply that erases
    most of the words or invents a paragraph the transcription never said is a
    broken reply, not a correction.
    """
    text = str(text or "").strip()
    corrected = str(corrected or "")
    if not corrected or not corrected.strip():
        return False
    if len(corrected) * 3 < len(text):
        return False
    if len(corrected) > 2 * len(text) + 40:
        return False
    return True


def _correction_dictionary(rules, terms=()):
    lines = []
    for term in rules:
        source, target = str(term.get("source") or "").strip(), str(term.get("target") or "").strip()
        if source and target:
            lines.append(f"- {source} → {target}")
    if not lines:
        lines.append("（未提供）")
    block = "\n".join(lines)
    extra = []
    for term in (terms or []):
        source, target = str(term.get("source") or "").strip(), str(term.get("target") or "").strip()
        if source and target:
            extra.append(f"- {source} → {target}")
    return block, "\n".join(extra)


def _request_corrections(items, dictionary, terms="", theme="", language="",
                         preceding_context="", originals=None):
    """Ask the model to correct ``items``; return the raw reply and the ``(id, text)`` pairs."""
    rules_block, terms_block = _correction_dictionary(dictionary, terms)
    steps = [
        "校正影片語音轉錄的辨識錯誤。",
        "只修正同音字、近音字、拼寫、標點與專有名詞；不要增刪內容、不要改寫或潤飾語句、"
        "不要合併或拆分字幕、不要翻譯，保留不是錯字的內容。",
        "只回傳 JSON：{\"corrections\":[{\"id\":0,\"text\":\"...\"}]}。"
        "每一個輸入 id 必須剛好回傳一次，即使該段沒有錯誤也要原樣回傳，不要回傳空白文字。",
    ]
    if language:
        steps.append(f"逐字稿語言：{language}。")
    if theme:
        steps.append(f"影片主題（供判斷專有名詞）：{theme}。")
    steps.append(f"專屬校正詞庫（錯字 → 正確寫法，命中一律照改）：\n{rules_block}")
    if terms_block:
        steps.append(f"專有名詞參考（校正時採用這些拼寫）：\n{terms_block}")
    if preceding_context:
        steps.append(f"前文（只供判斷語境，不是待校正內容）：\n{str(preceding_context)[-CORRECTION_CONTEXT_CHARS:]}")
    if originals is not None:
        steps.append(
            "這些片段已經過前一輪 AI 校正。請與原始片段比對後覆核："
            "補上仍殘留的辨識錯字；若前一輪增刪或改寫了原文內容，"
            "請還原成原始片段的意思；已經正確的片段原樣回傳。原始片段：\n"
            + json.dumps(originals, ensure_ascii=False)
        )
    steps.append("待校正片段：\n" + json.dumps(items, ensure_ascii=False))
    raw = complete([
        {"role": "system", "content": "你是熟悉台灣用語的專業語音轉錄校正專家。"},
        {"role": "user", "content": "\n".join(steps)},
    ], json_mode=True)
    try:
        corrected = _parse_json_reply(raw).get("corrections", [])
        returned = [
            (int(item["id"]), str(item["text"]))
            for item in corrected if isinstance(item, dict) and "id" in item and "text" in item
        ]
    except (ValueError, TypeError, AttributeError) as error:
        raise TranscriptCorrectionFormatError(
            f"校正服務回傳的內容無法解析（{type(error).__name__}：{error}），請稍後重試。",
            _correction_detail([item["id"] for item in items], [], raw,
                               missing_ids=[item["id"] for item in items]),
        ) from error
    return raw, returned


def correct_transcript_batch(items, dictionary, terms="", theme="", language="",
                             preceding_context="", originals=None):
    """Correct one batch of transcript cues; every input id is returned exactly once.

    ``items`` are ``{"id", "text"}`` cues whose text is already corrected (or the
    original STT text on the first pass). ``originals`` carries the same ids' texts
    from before earlier correction passes, so a review pass can compare against it.
    The reply is validated per id: a blank, a heavy rewrite or a heavily shortened
    text is re-requested. A persistent failure raises ``TranscriptCorrectionFormatError``.
    """
    requested = [{"id": int(item["id"]), "text": str(item["text"])} for item in items]
    if not requested:
        return []
    expected = [item["id"] for item in requested]
    inputs = {item["id"]: item["text"] for item in requested}
    raw, returned = _request_corrections(
        requested, dictionary, terms, theme, language, preceding_context,
        originals=None if originals is None else [
            {"id": int(item["id"]), "text": str(originals.get(item["id"], ""))} for item in requested
        ],
    )
    returned_ids = [index for index, _ in returned]
    unexpected = sorted(set(returned_ids) - set(expected))
    if unexpected:
        raise TranscriptCorrectionFormatError(
            "校正服務回覆了未要求的字幕，請稍後重試。",
            _correction_detail(expected, returned_ids, raw),
        )
    by_id = {}
    for index, value in returned:
        if index not in by_id and _correction_usable(inputs[index], value):
            by_id[index] = value.strip()
    needed = [index for index in expected if not by_id.get(index)]
    if needed and not unexpected:
        # The reply failed only ids it was actually asked for: request exactly
        # the failing ones again instead of failing the whole batch.
        for _ in range(CORRECTION_RETRY_LIMIT):
            pending = [item for item in requested if item["id"] in needed]
            if not pending:
                break
            try:
                _, extra = _request_corrections(
                    pending, dictionary, terms, theme, language, preceding_context,
                    originals=None if originals is None else [
                        {"id": int(item["id"]), "text": str(originals.get(item["id"], ""))}
                        for item in pending
                    ],
                )
            except TranscriptCorrectionFormatError:
                break
            added = False
            for index, value in extra:
                if index in needed and not by_id.get(index) and _correction_usable(
                    next(item["text"] for item in pending if item["id"] == index), value,
                ):
                    by_id[index] = value.strip()
                    needed.remove(index)
                    added = True
            if not needed or not added:
                break
    if needed:
        returned_set = set(returned_ids)
        raise TranscriptCorrectionFormatError(
            "校正服務未依序回覆所有字幕的可用內容，請稍後重試。",
            _correction_detail(
                expected, returned_ids, raw,
                missing_ids=[index for index in needed if index not in returned_set],
                invalid_ids=[index for index in needed if index in returned_set],
            ),
        )
    return [{"id": index, "text": by_id[index]} for index in expected]


SEARCH_QUERY_LIMIT = 200


def search_keywords(question, cues="", current_time="", frame=None):
    """One short web-search query for the viewer's question, or "" on any failure.

    A question like「這段在講什麼」speaks in pronouns, so a web search made from
    the raw question rarely finds the right evidence. The corrected cues name the
    actual terms, so the query is written from the question, the cues around the
    current moment and, when the model accepts pictures, the frame the viewer
    was looking at. Callers fall back to the raw question when "" comes back.
    """
    if not has_api_key():
        return ""
    prompt = [
        "根據影片逐字稿片段與使用者的問題，擬定一組網路搜尋的查詢關鍵字，用來找出回答所需的權威佐證資料。",
        "1. 抽掉口語與指涉（例如「這段」「它」），寫出問題真正的名詞與技術詞。",
        "2. 以逐字稿實際使用的專有名詞拼寫為準，中英並存時保留原文術語。",
        "3. 查詢字串要精簡但足以定位主題；不要加引號或說明。",
        f"只回傳 JSON：{{\"keywords\":\"...\"}}。",
    ]
    content = (
        "\n".join(prompt)
        + (f"\n\n目前影片時間：{current_time}" if current_time else "")
        + (f"\n影片逐字稿片段：\n{str(cues)[:1600]}" if cues else "")
        + f"\n\n使用者的問題：{question}"
    )
    if frame:
        content = [{"type": "text", "text": content},
                   {"type": "image_url", "image_url": {"url": frame, "detail": "low"}}]
    try:
        raw = complete([
            {"role": "system", "content": "你是協助影片學習的搜尋規劃助理。"},
            {"role": "user", "content": content},
        ], json_mode=True)
        query = str(_parse_json_reply(raw).get("keywords") or "").strip()
    except Exception:
        return ""
    query = " ".join(query.split())
    if not query:
        return ""
    return query[:SEARCH_QUERY_LIMIT]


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
            payload = _parse_json_reply(raw)
        except admin.AdminError:
            raise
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


FULL_SUMMARY_SECTIONS = {
    "conclusion": ("core_conclusion", "core conclusion", "conclusion", "核心結論"),
    "chapters": ("chapter_highlights", "chapter highlights", "chapter points", "章節重點"),
    "quotes": ("key_quotes", "key quotes", "quotes", "關鍵引述"),
    "actions": ("action_items", "action items", "actions", "行動項目"),
}
FULL_SUMMARY_HEADINGS = {
    "conclusion": {"coreconclusion", "conclusion", "核心結論"},
    "chapters": {"chapterhighlights", "chapterpoints", "章節重點"},
    "quotes": {"keyquotes", "quotes", "關鍵引述"},
    "actions": {"actionitems", "actions", "行動項目"},
}
_SUMMARY_HEADING = re.compile(r"(?m)^\s*(?:#{1,6}\s+(.+?)\s*#*|\*\*(.+?)\*\*)\s*$")


def _summary_key(value):
    return re.sub(r"[^a-z0-9\u3400-\u9fff]+", "", str(value).casefold())


def _summary_value(payload, section):
    wanted = {_summary_key(alias) for alias in FULL_SUMMARY_SECTIONS[section]}
    for key, value in payload.items():
        if _summary_key(key) in wanted:
            return value
    return None


def _summary_items(value, section):
    if value is None:
        return []
    if isinstance(value, str):
        return [value.strip()] if value.strip() else []
    if not isinstance(value, list):
        raise ValueError("完整總結的章節內容格式不正確。")
    items = []
    for item in value:
        if isinstance(item, str) and item.strip():
            items.append(item.strip())
        elif section == "quotes" and isinstance(item, dict):
            text = str(item.get("text") or "").strip()
            timecode = str(item.get("time") or "").strip()
            if text:
                items.append(f"{timecode}：{text}" if timecode else text)
        else:
            raise ValueError("完整總結的章節項目格式不正確。")
    return items


def _render_structured_summary(payload, kind):
    values = {section: _summary_value(payload, section)
              for section in FULL_SUMMARY_SECTIONS}
    conclusion = values["conclusion"]
    if not isinstance(conclusion, str) or not conclusion.strip():
        raise ValueError("完整總結缺少核心結論。")
    chapters = _summary_items(values["chapters"], "chapters")
    quotes = _summary_items(values["quotes"], "quotes")
    actions = _summary_items(values["actions"], "actions")
    if not chapters or not actions:
        raise ValueError("完整總結缺少章節重點或行動項目。")
    if kind.endswith("_zh"):
        headings = ("核心結論", "章節重點", "關鍵引述", "行動項目")
        missing_quote = "未提供可核對的直接引述。"
        missing_action = "未提供行動項目。"
    else:
        headings = ("Core conclusion", "Chapter highlights", "Key quotes", "Action items")
        missing_quote = "No verifiable direct quote was provided."
        missing_action = "No action items were provided."
    sections = [
        f"## {headings[0]}\n\n{conclusion.strip()}",
        f"## {headings[1]}\n\n" + "\n".join(f"- {item}" for item in chapters),
        f"## {headings[2]}\n\n" + ("\n".join(f"- {item}" for item in quotes) if quotes else missing_quote),
        f"## {headings[3]}\n\n" + ("\n".join(f"- {item}" for item in actions) if actions else missing_action),
    ]
    return "\n\n".join(sections)


def _complete_summary_markdown(value, kind, allow_legacy=False):
    if isinstance(value, dict):
        value = _render_structured_summary(value, kind)
    elif isinstance(value, str):
        text = value.strip()
        if allow_legacy and text.startswith("{") and len(text) <= 200_000:
            try:
                legacy = ast.literal_eval(text)
            except (SyntaxError, ValueError):
                legacy = None
            if isinstance(legacy, dict):
                text = _render_structured_summary(legacy, kind)
        matches = list(_SUMMARY_HEADING.finditer(text))
        seen = set()
        empty_sections = set()
        for index, match in enumerate(matches):
            heading = _summary_key(match.group(1) or match.group(2))
            section = next((
                name for name, aliases in FULL_SUMMARY_HEADINGS.items()
                if heading in {_summary_key(alias) for alias in aliases}
            ), None)
            if section is None:
                continue
            seen.add(section)
            end = matches[index + 1].start() if index + 1 < len(matches) else len(text)
            if not text[match.end():end].strip():
                empty_sections.add(section)
        if not text or seen != set(FULL_SUMMARY_SECTIONS) or empty_sections:
            raise ValueError("完整總結必須包含核心結論、章節重點、關鍵引述及行動項目。")
        return text
    else:
        raise ValueError("完整總結必須是 Markdown 文字或可辨識的摘要物件。")
    return value


def normalize_reading_asset(kind, value, allow_legacy=False):
    """Return one validated reading asset body, or ``None`` if its shape is invalid.

    Complete summaries accept a documented section object and normalize it to
    Markdown. Legacy Python dictionary representations are parsed as literals
    only when explicitly requested by a read path; they are never evaluated.
    """
    if kind in {"summary_full_original", "summary_full_zh"}:
        try:
            return _complete_summary_markdown(value, kind, allow_legacy=allow_legacy)
        except (ValueError, TypeError):
            return None
    return value.strip() if isinstance(value, str) and value.strip() else None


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
                "產生以下六個欄位：intro_original（一段原文簡介）、intro_zh（一段繁中簡介）、"
                "summary_original（原文精簡總結）、summary_zh（繁中精簡總結），以上四欄必須是非空字串。"
                "summary_full_original 與 summary_full_zh 也必須是 Markdown 字串，並各自以四個二級標題分節："
                "Core conclusion／核心結論、Chapter highlights／章節重點、Key quotes／關鍵引述、"
                "Action items／行動項目；章節重點與行動項目使用清單。不可回傳巢狀 JSON 物件作為完整總結，"
                "不可補造逐字稿沒有支持的事實。若沒有可核對的引述，明確寫出沒有提供引述。"
                "六欄都必須有內容，只回傳 JSON 物件。\n\n逐字稿或分段摘要：\n" + transcript
            ),
        },
    ], json_mode=True)
    payload = _parse_json_reply(raw)
    required = (
        "intro_original", "intro_zh", "summary_original", "summary_zh",
        "summary_full_original", "summary_full_zh",
    )
    result = {}
    for key in required:
        value = normalize_reading_asset(key, payload.get(key))
        if value is None:
            raise RuntimeError(f"摘要服務回傳的「{key}」格式不正確或內容不完整，請稍後重試。")
        result[key] = value
    return result
