"""Language catalogue and transcription selection (IN-03／IN-04).

A selection has a mode:

* ``auto``       - let the provider detect the language.
* ``fixed``      - force exactly one catalogue entry.
* ``candidates`` - at least two entries; the provider still detects, and the
  caller must verify the detected language is one of the candidates instead of
  pretending the provider honoured a restriction it does not support.
"""

AUTO = "auto"
FIXED = "fixed"
CANDIDATES = "candidates"
MODES = (AUTO, FIXED, CANDIDATES)
MAX_CANDIDATES = 4
DEFAULT_MODE = AUTO

# id -> Traditional Chinese and English labels, plus the provider language code.
# Region variants share a code because the transcription API only accepts one.
LANGUAGES = (
    ("en", "en", "英文", "English"),
    ("zh", "zh", "中文", "Chinese"),
    ("ja", "ja", "日文", "Japanese"),
    ("ko", "ko", "韓文", "Korean"),
    ("fr", "fr", "法文", "French"),
    ("de", "de", "德文", "German"),
    ("es-ES", "es", "西班牙文（西班牙）", "Spanish (Spain)"),
    ("es-MX", "es", "西班牙文（墨西哥）", "Spanish (Mexico)"),
    ("pt-BR", "pt", "葡萄牙文（巴西）", "Portuguese (Brazil)"),
    ("pt-PT", "pt", "葡萄牙文（葡萄牙）", "Portuguese (Portugal)"),
    ("it", "it", "義大利文", "Italian"),
    ("ru", "ru", "俄文", "Russian"),
    ("vi", "vi", "越南文", "Vietnamese"),
    ("th", "th", "泰文", "Thai"),
    ("id", "id", "印尼文", "Indonesian"),
    ("ms", "ms", "馬來文", "Malay"),
    ("tl", "tl", "菲律賓文", "Filipino"),
    ("hi", "hi", "印地文", "Hindi"),
    ("ar", "ar", "阿拉伯文", "Arabic"),
    ("tr", "tr", "土耳其文", "Turkish"),
    ("nl", "nl", "荷蘭文", "Dutch"),
    ("pl", "pl", "波蘭文", "Polish"),
    ("sv", "sv", "瑞典文", "Swedish"),
    ("da", "da", "丹麥文", "Danish"),
    ("nb", "no", "挪威文", "Norwegian"),
    ("fi", "fi", "芬蘭文", "Finnish"),
    ("uk", "uk", "烏克蘭文", "Ukrainian"),
    ("cs", "cs", "捷克文", "Czech"),
    ("el", "el", "希臘文", "Greek"),
    ("he", "he", "希伯來文", "Hebrew"),
    ("hu", "hu", "匈牙利文", "Hungarian"),
    ("ro", "ro", "羅馬尼亞文", "Romanian"),
)

BY_ID = {item[0]: item for item in LANGUAGES}
# A provider code can label more than one entry, so it maps to the first one.
BY_CODE = {}
for _entry in LANGUAGES:
    BY_CODE.setdefault(_entry[1], _entry)


class LanguageSelectionError(ValueError):
    """The requested language selection cannot be honoured."""


def catalogue():
    return [
        {"id": language_id, "code": code, "label": label, "label_en": label_en}
        for language_id, code, label, label_en in LANGUAGES
    ]


def label_of(language_id):
    entry = BY_ID.get(str(language_id or ""))
    return entry[2] if entry else ""


def label_for_code(code):
    """The label of the first catalogue entry that uses a provider code."""
    entry = BY_CODE.get(str(code or "").strip().lower())
    return entry[2] if entry else ""


def code_of(language_id):
    entry = BY_ID.get(str(language_id or ""))
    return entry[1] if entry else ""


def is_known(language_id):
    return str(language_id or "") in BY_ID


def normalise(selection=None, mode=None, ids=None):
    """Validate a selection and return ``{"mode", "ids"}``.

    Accepts either a mapping (as stored in the video row or sent by a client) or
    separate ``mode``/``ids`` arguments.
    """
    if isinstance(selection, dict):
        mode = selection.get("mode", mode)
        ids = selection.get("ids", selection.get("languages", ids))
    mode = str(mode or DEFAULT_MODE).strip().lower()
    if mode not in MODES:
        raise LanguageSelectionError("語言模式不正確。")
    raw = [] if ids is None else ids
    if isinstance(raw, str):
        raw = [raw]
    if not isinstance(raw, (list, tuple)):
        raise LanguageSelectionError("語言清單必須是陣列。")
    cleaned = []
    for item in raw:
        value = str(item or "").strip()
        if not value:
            continue
        if not is_known(value):
            raise LanguageSelectionError(f"不支援的語言代碼：{value}")
        if value not in cleaned:
            cleaned.append(value)
    if mode == AUTO:
        return {"mode": AUTO, "ids": []}
    if mode == FIXED:
        if len(cleaned) != 1:
            raise LanguageSelectionError("指定單一語言時必須選擇一種語言。")
        return {"mode": FIXED, "ids": cleaned}
    if len(cleaned) < 2:
        raise LanguageSelectionError("候選語言至少需要兩種。")
    if len(cleaned) > MAX_CANDIDATES:
        raise LanguageSelectionError(f"候選語言最多 {MAX_CANDIDATES} 種。")
    return {"mode": CANDIDATES, "ids": cleaned}


def resolve(selection=None, mode=None, ids=None):
    """Turn a selection into the provider request and the verification rules."""
    normalised = normalise(selection, mode, ids)
    if normalised["mode"] == FIXED:
        return {
            "mode": FIXED,
            "ids": normalised["ids"],
            "code": code_of(normalised["ids"][0]),
            "candidate_codes": [],
            "verify": False,
        }
    if normalised["mode"] == CANDIDATES:
        codes = []
        for language_id in normalised["ids"]:
            code = code_of(language_id)
            if code and code not in codes:
                codes.append(code)
        return {"mode": CANDIDATES, "ids": normalised["ids"], "code": "",
                "candidate_codes": codes, "verify": True}
    return {"mode": AUTO, "ids": [], "code": "", "candidate_codes": [], "verify": False}


def summary(selection=None, mode=None, ids=None):
    """A short human string for the job record and listings."""
    normalised = normalise(selection, mode, ids)
    if normalised["mode"] == FIXED:
        return normalised["ids"][0][:20]
    if normalised["mode"] == CANDIDATES:
        return ",".join(normalised["ids"])[:20]
    return AUTO


def describe(selection=None, detected="", mode=None, ids=None):
    """The selection as the UI needs it, including a candidate mismatch."""
    normalised = normalise(selection, mode, ids)
    detected_code = str(detected or "").strip().lower()
    candidate_codes = resolve(normalised)["candidate_codes"]
    mismatch = bool(
        detected_code and candidate_codes and detected_code not in candidate_codes
    )
    return {
        "mode": normalised["mode"],
        "ids": normalised["ids"],
        "labels": [label_of(language_id) for language_id in normalised["ids"]],
        "code": resolve(normalised)["code"],
        "candidate_codes": candidate_codes,
        "detected": detected_code,
        "detected_label": label_for_code(detected_code),
        "mismatch": mismatch,
    }
