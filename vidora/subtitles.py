"""Batch subtitle editing operations (SUB-04／SUB-05).

Operations are applied to an in-memory cue list, so a preview and the saved
result always agree: the preview runs the very same function and simply skips
the write. Every operation is validated up front and reports what it changed.

Supported operations:

* ``set_text``  - replace the fields of one cue (stable cue id).
* ``replace``   - literal or regular-expression search and replace across the
  original text, the translation or both; U05 is not settled, so the default is
  a literal, case-insensitive search and ``regex`` must be asked for. An empty
  search is refused rather than matching everything, ``limit`` caps the number of
  replacements for the whole operation, and a search that matches nothing is not
  recorded as a change.
* ``delete``    - drop one cue (including the last one).
* ``merge``     - join a cue with the ones that follow it.
* ``retime``    - move one cue's start and end.
"""

import re

FIELDS = ("source_text", "translated_text")
FIELD_ALIASES = {
    "source": "source_text",
    "original": "source_text",
    "source_text": "source_text",
    "translated": "translated_text",
    "translation": "translated_text",
    "translated_text": "translated_text",
    "both": "both",
    "all": "both",
}
OPERATIONS = ("set_text", "replace", "delete", "merge", "retime")
MAX_OPERATIONS = 200
MAX_MATCHES = 5000


class SubtitleOperationError(ValueError):
    """The requested operation cannot be applied."""


def _cue_index(segments, cue_id):
    for index, segment in enumerate(segments):
        if segment.get("id") == cue_id:
            return index
    raise SubtitleOperationError(f"找不到字幕片段 {cue_id}。")


def _clean_text(value, limit=10000):
    return str(value if value is not None else "").replace("\r\n", "\n").replace("\r", "\n").strip()[:limit]


def _target_fields(operation):
    field = str(operation.get("field", "both")).strip().lower()
    if field not in FIELD_ALIASES:
        raise SubtitleOperationError("字幕欄位只支援 source_text、translated_text 或 both。")
    resolved = FIELD_ALIASES[field]
    return FIELDS if resolved == "both" else (resolved,)


def _replace_one(text, operation, pattern, remaining=None):
    """Replace inside one field, honouring the remaining global budget."""
    replacement = str(operation.get("replace", ""))
    if not pattern or not text or remaining == 0:
        return text, 0
    if operation.get("regex"):
        return pattern.subn(replacement, text, count=0 if remaining is None else remaining)
    if operation.get("case_sensitive"):
        matches = text.count(pattern)
        if not matches:
            return text, 0
        if remaining is not None and matches > remaining:
            return text.replace(pattern, replacement, remaining), remaining
        return text.replace(pattern, replacement), matches
    lowered = text.lower()
    needle = pattern.lower()
    if needle not in lowered:
        return text, 0
    pieces = []
    count = 0
    cursor = 0
    while True:
        found = lowered.find(needle, cursor)
        if found < 0:
            pieces.append(text[cursor:])
            break
        pieces.append(text[cursor:found])
        pieces.append(replacement)
        cursor = found + len(needle)
        count += 1
        if remaining is not None and count >= remaining:
            pieces.append(text[cursor:])
            break
    return "".join(pieces), count


def apply_operations(segments, operations):
    """Return ``(new_segments, changes)`` for a validated operation list."""
    if not isinstance(operations, (list, tuple)):
        raise SubtitleOperationError("操作必須是清單。")
    if len(operations) > MAX_OPERATIONS:
        raise SubtitleOperationError(f"一次最多套用 {MAX_OPERATIONS} 個操作。")
    cues = [dict(segment) for segment in segments]
    changes = []
    for operation in operations:
        if not isinstance(operation, dict):
            raise SubtitleOperationError("操作必須是物件。")
        kind = str(operation.get("type", "")).strip().lower()
        if kind not in OPERATIONS:
            raise SubtitleOperationError(f"不支援的操作類型：{operation.get('type')}")

        if kind == "set_text":
            index = _cue_index(cues, operation.get("id"))
            before = cues[index]
            updated = dict(before)
            changed_fields = []
            for field in FIELDS:
                if field in operation:
                    value = _clean_text(operation[field])
                    if value != before.get(field, ""):
                        updated[field] = value
                        changed_fields.append(field)
            if not changed_fields and "start_ms" not in operation and "end_ms" not in operation:
                continue
            for field in ("start_ms", "end_ms"):
                if field in operation:
                    value = max(0, int(operation[field]))
                    if value != before.get(field, 0):
                        updated[field] = value
                        changed_fields.append(field)
            if updated.get("end_ms", 0) <= updated.get("start_ms", 0):
                raise SubtitleOperationError("字幕片段的結束時間必須大於開始時間。")
            cues[index] = updated
            changes.append({"type": kind, "id": before.get("id"), "fields": changed_fields})
            continue

        if kind == "replace":
            pattern = str(operation.get("find", ""))
            if operation.get("regex"):
                try:
                    pattern = re.compile(pattern, 0 if operation.get("case_sensitive") else re.IGNORECASE)
                except re.error as error:
                    raise SubtitleOperationError(f"正規表示式不正確：{error}") from error
            elif not pattern:
                raise SubtitleOperationError("請輸入要取代的文字。")
            fields = _target_fields(operation)
            try:
                requested = int(operation.get("limit") or 0)
            except (TypeError, ValueError):
                raise SubtitleOperationError("取代次數上限必須是數字。") from None
            if requested < 0:
                raise SubtitleOperationError("取代次數上限不能是負數。")
            remaining = min(requested, MAX_MATCHES) if requested else MAX_MATCHES
            replacement_count = 0
            touched = []
            for index, cue in enumerate(cues):
                updated = dict(cue)
                cue_touched = False
                for field in fields:
                    if remaining <= 0:
                        break
                    text, count = _replace_one(cue.get(field, ""), operation, pattern, remaining)
                    if count:
                        updated[field] = text[:10000]
                        replacement_count += count
                        remaining -= count
                        cue_touched = True
                if cue_touched:
                    cues[index] = updated
                    touched.append(cue.get("id"))
                if remaining <= 0:
                    break
            if not replacement_count:
                continue  # nothing matched: an empty edit must not create a revision
            changes.append({
                "type": kind, "fields": list(fields),
                "replacements": replacement_count, "cues": len(touched),
            })
            continue

        if kind == "delete":
            index = _cue_index(cues, operation.get("id"))
            removed = cues.pop(index)
            changes.append({"type": kind, "id": removed.get("id")})
            continue

        if kind == "merge":
            raw_ids = operation.get("ids")
            if not isinstance(raw_ids, (list, tuple)) or len(raw_ids) < 2:
                raise SubtitleOperationError("合併需要至少兩個字幕片段。")
            positions = [_cue_index(cues, cue_id) for cue_id in raw_ids]
            if len(set(positions)) != len(positions):
                raise SubtitleOperationError("合併的字幕片段必須不同。")
            positions.sort()
            if positions != list(range(positions[0], positions[0] + len(positions))):
                raise SubtitleOperationError("合併的字幕片段必須相鄰。")
            first = positions[0]
            group = [cues[index] for index in positions]
            merged = dict(group[0])
            merged["start_ms"] = min(cue.get("start_ms", 0) for cue in group)
            merged["end_ms"] = max(cue.get("end_ms", merged["start_ms"]) for cue in group)
            separator = "\n"
            for field in FIELDS:
                texts = [cue.get(field, "").strip() for cue in group if cue.get(field, "").strip()]
                merged[field] = separator.join(texts)[:10000]
            cues[first] = merged
            for index in reversed(positions[1:]):
                cues.pop(index)
            changes.append({"type": kind, "id": merged.get("id"), "merged": [cue.get("id") for cue in group]})
            continue

        # retime
        index = _cue_index(cues, operation.get("id"))
        before = cues[index]
        updated = dict(before)
        start = max(0, int(operation.get("start_ms", before.get("start_ms", 0))))
        end = max(0, int(operation.get("end_ms", before.get("end_ms", 0))))
        if end <= start:
            raise SubtitleOperationError("字幕片段的結束時間必須大於開始時間。")
        updated["start_ms"], updated["end_ms"] = start, end
        cues[index] = updated
        changes.append({"type": kind, "id": before.get("id")})

    for ordinal, cue in enumerate(cues):
        cue["ordinal"] = ordinal
    return cues, changes


def summarise(changes):
    """A short Traditional Chinese description of the applied operations."""
    counts = {}
    for change in changes:
        counts[change["type"]] = counts.get(change["type"], 0) + 1
    labels = {
        "set_text": "修改片段", "replace": "取代文字", "delete": "刪除片段",
        "merge": "合併片段", "retime": "調整時間",
    }
    parts = [f"{labels[key]} {counts[key]} 次" for key in counts]
    replacements = sum(change.get("replacements", 0) for change in changes)
    if replacements:
        parts.append(f"共取代 {replacements} 處")
    return "、".join(parts)
