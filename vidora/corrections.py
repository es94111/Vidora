"""轉錄校正詞庫的規則引擎（G05）。

這與既有的翻譯術語詞庫（``vidora.store`` 的 ``lexicon``）不同：翻譯術語是
「原文 → 譯名」的對照，這裡是「辨識錯字 → 正確寫法」的確定性字串替換，在
轉錄原文產出之後、翻譯與摘要之前套用。

依 TT 可見規則實作：

* **字面比對**：不接受正規表示式，規則內容一律視為普通文字。
* **英文區分大小寫**：``Cat`` 不會取代 ``cat``。
* **英數與底線詞界**：規則的開頭或結尾是 ``[A-Za-z0-9_]`` 時，該側前後字元
  不得也是 ``[A-Za-z0-9_]``，因此 ``cat`` 不會命中 ``concatenate`` 或
  ``cat_1``。中日韓文字不算詞界字元，``台積電`` 這類規則不受影響。
* **同位置長詞優先**：同一位置有多條規則命中時，取最長的一條，所以
  ``台北市`` 不會先被 ``台北`` 吃掉；不同位置則以最左邊優先。
* **單次非連鎖替換**：只掃描原始文字一次，取代結果不再進入後續比對，
  因此 ``A → B`` 與 ``B → C`` 不會把同一處連鎖變成 ``C``。
* **上限**：最多 :data:`MAX_RULES` 組，每個欄位最多 :data:`MAX_FIELD_LENGTH`
  個字元，計數方式與前端一致（見 :func:`field_length`）。
"""

import re

MAX_RULES = 200
MAX_FIELD_LENGTH = 120
MAX_NOTE_LENGTH = 160

# One ASCII letter, digit or underscore. CJK characters are deliberately not
# word characters, so a Chinese rule keeps matching inside a Chinese sentence.
WORD_CHARACTER = re.compile(r"[A-Za-z0-9_]")


class CorrectionRuleError(ValueError):
    """The requested correction rule cannot be used."""


def field_length(value):
    """Count the characters of one field the same way the client does.

    JavaScript's ``String.length`` counts UTF-16 code units, so an emoji or a
    rare Han character outside the BMP counts as two. The limit is enforced on
    the same number on both sides so the interface never claims a rule was kept
    when the server dropped it.
    """
    text = str(value if value is not None else "")
    return len(text.encode("utf-16-le")) // 2


def _trim(value):
    """Collapse whitespace so a pasted value matches what the user sees."""
    return " ".join(str(value if value is not None else "").split())


def clean_rules(entries):
    """Normalise rules: trimmed, length-limited, duplicates dropped.

    Two rules with the same source are duplicates even when they differ in case,
    because the engine is case-sensitive: ``cat`` and ``Cat`` may coexist. Text
    that is longer than the field limit is refused instead of truncated, so the
    interface can tell the user a rule was not accepted.
    """
    cleaned = []
    seen = set()
    for item in entries if isinstance(entries, (list, tuple)) else []:
        if not isinstance(item, dict):
            continue
        source = _trim(item.get("source"))
        target = _trim(item.get("target"))
        note = _trim(item.get("note"))[:MAX_NOTE_LENGTH]
        if not source or not target:
            continue
        if field_length(source) > MAX_FIELD_LENGTH:
            raise CorrectionRuleError(
                f"「{source[:20]}…」超過每個欄位 {MAX_FIELD_LENGTH} 個字元的上限。"
            )
        if field_length(target) > MAX_FIELD_LENGTH:
            raise CorrectionRuleError(
                f"「{target[:20]}…」的校正結果超過 {MAX_FIELD_LENGTH} 個字元的上限。"
            )
        if source in seen:
            continue
        seen.add(source)
        cleaned.append({"source": source, "target": target, "note": note})
        if len(cleaned) >= MAX_RULES:
            break
    return cleaned


def _is_word_character(character):
    return bool(character) and WORD_CHARACTER.fullmatch(character) is not None


def _has_word_boundary(text, start, length):
    """True when both ends of the match sit on a usable word boundary."""
    end = start + length
    if _is_word_character(text[start]) and start > 0 and _is_word_character(text[start - 1]):
        return False
    if _is_word_character(text[end - 1]) and end < len(text) and _is_word_character(text[end]):
        return False
    return True


def _match_length(text, position, source):
    if not text.startswith(source, position):
        return 0
    if not _has_word_boundary(text, position, len(source)):
        return 0
    return len(source)


def apply_text(text, rules):
    """Return ``(new_text, matches)`` for one string.

    ``matches`` counts how often each rule fired, so the caller can report what
    a correction pass actually changed.
    """
    if not text or not rules:
        return text, {}
    by_length = sorted(rules, key=lambda rule: len(rule["source"]), reverse=True)
    counts = {}
    pieces = []
    cursor = 0
    length = len(text)
    while cursor < length:
        matched = None
        for rule in by_length:
            source = rule["source"]
            if len(source) > length - cursor:
                continue
            if _match_length(text, cursor, source):
                matched = rule
                break
        if matched is None:
            pieces.append(text[cursor])
            cursor += 1
            continue
        # The replacement is never rescanned, so rules cannot chain.
        pieces.append(matched["target"])
        counts[matched["source"]] = counts.get(matched["source"], 0) + 1
        cursor += len(matched["source"])
    return "".join(pieces), counts


def apply_to_segments(segments, rules):
    """Correct the original text of every cue.

    Only ``source_text`` is corrected. A translation that already exists is
    cleared when its cue changes, because it no longer describes the corrected
    source and must be produced again.
    """
    normalised = clean_rules(rules)
    if not normalised:
        return [dict(segment) for segment in segments], {}, 0
    corrected = []
    totals = {}
    changed_cues = 0
    for segment in segments:
        updated = dict(segment)
        original = updated.get("source_text", "") or ""
        text, counts = apply_text(original, normalised)
        if text != original:
            updated["source_text"] = text
            updated["translated_text"] = ""
            changed_cues += 1
            for key, value in counts.items():
                totals[key] = totals.get(key, 0) + value
        corrected.append(updated)
    return corrected, totals, changed_cues


def summarise(counts, changed_cues):
    """A short Traditional Chinese description of a correction pass."""
    if not changed_cues:
        return "沒有符合校正規則的原文。"
    occurrences = sum(counts.values())
    return f"校正 {changed_cues} 段、共 {occurrences} 處。"
