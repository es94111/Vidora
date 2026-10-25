"""Sentence-level subtitle segmentation.

A provider's natural unit is a speech segment, which is often a whole
paragraph.  The player reads best one short cue at a time, so a long cue is
first cut at sentence punctuation and then, when a single sentence still
exceeds the duration or width budget, at clause punctuation, whitespace or a
grapheme boundary.

When the provider supplied word timings, each boundary is placed at the first
word of the next piece.  Otherwise the parent duration is distributed by
visible width; that is a readable estimate, not proof of the exact spoken
alignment.  Existing subtitles can use the same splitter through the
``split_long`` batch operation.
"""

from __future__ import annotations

import bisect
import unicodedata
from typing import Any, Iterable, Mapping, Sequence

from .subtitle_layout import grapheme_boundaries, grapheme_clusters

DEFAULT_MAX_SECONDS = 7.0
DEFAULT_MAX_WIDTH = 68
MIN_PIECE_MS = 200
MAX_PIECES_PER_CUE = 200

_SENTENCE_MARKS = frozenset("。！？!?…；;．")
_CLAUSE_MARKS = frozenset("，,、：:—–")
_CLOSERS = frozenset("”’」』】〕〉》〗〙〞\"')]}）］｝")
_ABBREVIATIONS = frozenset({
    "mr", "mrs", "ms", "dr", "prof", "sr", "jr", "st", "mt", "vs", "etc",
    "e.g", "i.e", "a.m", "p.m", "no", "fig", "al", "inc", "ltd", "co",
    "dept", "est", "approx", "jan", "feb", "mar", "apr", "jun", "jul",
    "aug", "sep", "sept", "oct", "nov", "dec",
})
_RANK_PENALTY = {0: 0, 1: 18, 2: 26, 3: 40}


def display_width(text: Any) -> int:
    """Estimate visible width with full-width characters counting as two."""
    total = 0
    for cluster in grapheme_clusters(str(text if text is not None else "")):
        if cluster in ("\n", "\r", "\r\n") or cluster.isspace():
            continue
        base = next(
            (char for char in cluster if not _is_extend(char) and char != "\u200d"),
            cluster[0],
        )
        total += 2 if unicodedata.east_asian_width(base) in {"W", "F"} else 1
    return total


def _is_extend(char: str) -> bool:
    return unicodedata.combining(char) or unicodedata.category(char) in {"Mn", "Me", "Cf"}


def _is_wide(char: str) -> bool:
    code = ord(char)
    return (
        0x2E80 <= code <= 0x9FFF
        or 0xF900 <= code <= 0xFAFF
        or 0xFE30 <= code <= 0xFE4F
        or 0xFF00 <= code <= 0xFFEF
        or code >= 0x20000
    )


def _is_period_boundary(text: str, index: int) -> bool:
    """Whether the ASCII period at ``index`` ends a sentence rather than a number or title."""
    previous = text[index - 1] if index else ""
    following = text[index + 1] if index + 1 < len(text) else ""
    if previous.isdigit() and following.isdigit():
        return False
    if following and not following.isspace() and following not in _CLOSERS \
            and following not in _SENTENCE_MARKS and not _is_wide(following):
        return False
    start = index
    while start > 0 and (text[start - 1].isalpha() or text[start - 1] in ".'’-"):
        start -= 1
    token = text[start:index].strip(".").lower()
    if token:
        last = token.rsplit(".", 1)[-1]
        if token in _ABBREVIATIONS or (last.isalpha() and len(last) == 1):
            return False
    return True


def _boundary_ranks(text: str) -> dict[int, int]:
    """Map a codepoint offset to 0 (sentence), 1 (clause) or 2 (whitespace)."""
    ranks: dict[int, int] = {}
    length = len(text)
    index = 0
    while index < length:
        char = text[index]
        if char == "\n":
            ranks[index + 1] = 0
            index += 1
            continue
        if char in _SENTENCE_MARKS:
            end = index + 1
            while end < length and text[end] in _SENTENCE_MARKS:
                end += 1
            while end < length and text[end] in _CLOSERS:
                end += 1
            ranks[end] = 0
            index = end
            continue
        if char == ".":
            if _is_period_boundary(text, index):
                end = index + 1
                while end < length and text[end] == ".":
                    end += 1
                while end < length and text[end] in _CLOSERS:
                    end += 1
                ranks[end] = 0
                index = end
                continue
            index += 1
            continue
        if char in _CLAUSE_MARKS:
            end = index + 1
            while end < length and text[end] in _CLAUSE_MARKS:
                end += 1
            while end < length and text[end] in _CLOSERS:
                end += 1
            if end not in ranks or ranks[end] > 1:
                ranks[end] = 1
            index = end
            continue
        if char.isspace():
            end = index + 1
            while end < length and text[end].isspace() and text[end] != "\n":
                end += 1
            ranks.setdefault(end, 2)
            index = end
            continue
        index += 1
    return ranks


class _TextLayout:
    """Grapheme boundaries, widths and split candidates for one text field."""

    def __init__(self, text: str):
        self.text = text
        self.bounds = grapheme_boundaries(text)
        self.widths = [0]
        for cluster in grapheme_clusters(text):
            self.widths.append(self.widths[-1] + display_width(cluster))
        self.ranks = _boundary_ranks(text)
        self._positions = {offset: index for index, offset in enumerate(self.bounds)}

    def index(self, offset: int) -> int:
        found = self._positions.get(offset)
        if found is not None:
            return found
        return bisect.bisect_left(self.bounds, offset)

    def width(self, start: int, end: int) -> int:
        return self.widths[self.index(end)] - self.widths[self.index(start)]

    def trim(self, start: int, end: int) -> tuple[int, int]:
        while start < end and self.text[start].isspace():
            start += 1
        while end > start and self.text[end - 1].isspace():
            end -= 1
        return start, end


def _trimmed_text(layout: _TextLayout, span: tuple[int, int]) -> str:
    return layout.text[span[0]:span[1]].strip()


def _sentence_spans(layout: _TextLayout) -> list[tuple[int, int]]:
    text = layout.text
    cuts = sorted(
        offset for offset, rank in layout.ranks.items()
        if rank == 0 and 0 < offset < len(text)
    )
    spans: list[tuple[int, int]] = []
    start = 0
    for cut in cuts:
        if cut <= start:
            continue
        trimmed = layout.trim(start, cut)
        if trimmed[0] < trimmed[1]:
            spans.append(trimmed)
        start = cut
    trimmed = layout.trim(start, len(text))
    if trimmed[0] < trimmed[1]:
        spans.append(trimmed)
    return spans or [layout.trim(0, len(text))]


def _width_limit(layout: _TextLayout, span: tuple[int, int], start_ms: int, end_ms: int,
                 max_seconds: float, max_width: int) -> int:
    total_width = layout.width(*span)
    duration = max(1, end_ms - start_ms)
    if total_width <= 0:
        return max_width
    proportional = int(round(total_width * max_seconds * 1000.0 / duration))
    # A sparse cue (long silent gaps between few words) must not be sliced into
    # two-character pieces just because its duration is long.  Keep at least
    # half a readable line in every piece.
    minimum = min(max_width, max(16, max_width // 2))
    return max(minimum, min(max_width, proportional))


def _split_span(layout: _TextLayout, span: tuple[int, int], limit: int) -> list[tuple[int, int]]:
    start, end = span
    if limit <= 0 or layout.width(start, end) <= limit:
        return [span]
    pieces: list[tuple[int, int]] = []
    while layout.width(start, end) > limit:
        if len(pieces) >= MAX_PIECES_PER_CUE:
            break
        start_index = layout.index(start)
        end_index = layout.index(end)
        allowed = layout.widths[start_index] + limit
        max_index = bisect.bisect_right(
            layout.widths, allowed, start_index + 1, end_index + 1,
        ) - 1
        max_index = max(start_index + 1, min(max_index, end_index - 1))
        max_offset = layout.bounds[max_index]
        min_width = max(1, int(limit * 0.35))
        candidates = [
            offset for offset, _rank in layout.ranks.items()
            if start < offset <= max_offset and layout.width(start, offset) >= min_width
        ]
        if candidates:
            best_rank = min(layout.ranks[offset] for offset in candidates)
            cut = max(offset for offset in candidates if layout.ranks[offset] == best_rank)
        else:
            cut = max_offset
        if layout.width(cut, end) < min_width and layout.width(start, end) <= int(limit * 1.35):
            cut = end
        cut = max(cut, layout.bounds[start_index + 1])
        trimmed = layout.trim(start, cut)
        if trimmed[0] < trimmed[1]:
            pieces.append(trimmed)
        start = cut
    trimmed = layout.trim(start, end)
    if trimmed[0] < trimmed[1]:
        pieces.append(trimmed)
    return pieces or [span]


def _cap_spans(spans: list[tuple[int, int]], duration_ms: int) -> list[tuple[int, int]]:
    maximum = max(1, min(MAX_PIECES_PER_CUE, max(1, duration_ms) // MIN_PIECE_MS))
    if len(spans) <= maximum:
        return spans
    merged = spans[:maximum - 1]
    merged.append((spans[maximum - 1][0], spans[-1][1]))
    return merged


def _proportional_times(layout: _TextLayout, spans: Sequence[tuple[int, int]],
                        start_ms: int, end_ms: int) -> list[tuple[int, int]]:
    count = len(spans)
    if count <= 1:
        return [(start_ms, end_ms)]
    widths = [max(1, layout.width(*span)) for span in spans]
    total = sum(widths)
    times: list[tuple[int, int]] = []
    previous = start_ms
    cumulative = 0
    for index, width in enumerate(widths):
        cumulative += width
        if index == count - 1:
            boundary = end_ms
        else:
            boundary = start_ms + int(round((end_ms - start_ms) * cumulative / total))
            boundary = max(previous + 1, min(boundary, end_ms - (count - index - 1)))
        times.append((previous, boundary))
        previous = boundary
    times[-1] = (times[-1][0], end_ms)
    return times


def _word_char(char: str) -> bool:
    return char.isalnum()


def _find_word(text: str, needle: str, cursor: int) -> int:
    lowered = text.lower()
    target = needle.lower()
    position = lowered.find(target, cursor)
    if not needle or not all(ord(char) < 128 for char in needle):
        return position
    while position >= 0:
        before = text[position - 1] if position > 0 else " "
        after = text[position + len(needle)] if position + len(needle) < len(text) else " "
        if not (_word_char(before) and needle[0].isalnum()) \
                and not (_word_char(after) and needle[-1].isalnum()):
            return position
        position = lowered.find(target, position + 1)
    return -1


def _partition_words(cue: Mapping[str, Any], layout: _TextLayout,
                     spans: Sequence[tuple[int, int]]) -> list[list[dict[str, Any]]]:
    words: list[dict[str, Any]] = []
    raw = cue.get("word_timings")
    if isinstance(raw, list):
        for item in raw:
            if not isinstance(item, dict):
                continue
            text = str(item.get("text") or "").strip()
            try:
                start = int(item["start_ms"])
                end = int(item["end_ms"])
            except (KeyError, TypeError, ValueError):
                continue
            if text and end > start:
                words.append({"text": text, "start_ms": start, "end_ms": end})
    words.sort(key=lambda word: (word["start_ms"], word["end_ms"]))
    groups: list[list[dict[str, Any]]] = [[] for _ in spans]
    cursor = 0
    for word in words:
        position = _find_word(layout.text, word["text"], cursor)
        if position < 0:
            continue
        cursor = position + len(word["text"])
        for index, (start, end) in enumerate(spans):
            if start <= position < end:
                groups[index].append(word)
                break
        else:
            for index, (start, _end) in enumerate(spans):
                if position < start:
                    groups[index].append(word)
                    break
    return groups


def _piece_times(layout: _TextLayout, spans: Sequence[tuple[int, int]],
                 word_groups: Sequence[Sequence[Mapping[str, Any]]],
                 start_ms: int, end_ms: int) -> list[tuple[int, int]]:
    count = len(spans)
    if count <= 1:
        return [(start_ms, end_ms)]
    fallback = _proportional_times(layout, spans, start_ms, end_ms)
    if not any(word_groups):
        return fallback
    boundaries = [start_ms]
    for index in range(1, count):
        candidate = None
        for later in range(index, count):
            if word_groups[later]:
                candidate = min(word["start_ms"] for word in word_groups[later])
                break
        if candidate is None:
            for earlier in range(index - 1, -1, -1):
                if word_groups[earlier]:
                    candidate = max(word["end_ms"] for word in word_groups[earlier])
                    break
        if candidate is None:
            return fallback
        candidate = max(candidate, boundaries[-1] + 1)
        candidate = min(candidate, end_ms - (count - index))
        if candidate <= boundaries[-1]:
            return fallback
        boundaries.append(candidate)
    boundaries.append(end_ms)
    if any(right <= left for left, right in zip(boundaries, boundaries[1:])):
        return fallback
    times = list(zip(boundaries, boundaries[1:]))
    times[0] = (start_ms, times[0][1])
    times[-1] = (times[-1][0], end_ms)
    return times


def _segment(layout: _TextLayout, words: Any, start_ms: int, end_ms: int,
             max_seconds: float, max_width: int):
    limit = _width_limit(layout, (0, len(layout.text)), start_ms, end_ms, max_seconds, max_width)
    spans: list[tuple[int, int]] = []
    for span in _sentence_spans(layout):
        spans.extend(_split_span(layout, span, limit))
    spans = _cap_spans(spans, end_ms - start_ms)
    groups = _partition_words({"word_timings": words}, layout, spans)
    times = _piece_times(layout, spans, groups, start_ms, end_ms)
    return spans, times, groups


def _split_to_count(layout: _TextLayout, count: int, weights: Sequence[int]) -> list[str]:
    """Cut text into exactly ``count`` pieces, preferring sentence boundaries."""
    text = layout.text
    if count <= 1:
        return [text.strip()]
    if not text.strip():
        return [""] * count
    bounds = layout.bounds
    total_width = layout.widths[-1]
    if total_width <= 0 or len(bounds) - 1 < count:
        pieces = [text.strip()] + [""] * (count - 1)
        return pieces
    normalized = [max(1, int(weight)) for weight in weights[:count]]
    if len(normalized) < count:
        normalized.extend([1] * (count - len(normalized)))
    weight_total = sum(normalized)
    cuts = [0]
    previous_index = 0
    cumulative = 0
    for piece in range(1, count):
        cumulative += normalized[piece - 1]
        target = total_width * cumulative / weight_total
        min_index = previous_index + 1
        max_index = len(bounds) - 1 - (count - piece)
        if min_index > max_index:
            return [text.strip()] + [""] * (count - 1)
        best_index = min_index
        best_score = None
        for index in range(min_index, max_index + 1):
            if not text[bounds[previous_index]:bounds[index]].strip():
                continue
            rank = layout.ranks.get(bounds[index], 3)
            score = abs(layout.widths[index] - target) + _RANK_PENALTY[rank]
            if best_score is None or score < best_score \
                    or (score == best_score and index > best_index):
                best_index, best_score = index, score
        cuts.append(best_index)
        previous_index = best_index
    cuts.append(len(bounds) - 1)
    return [text[bounds[start]:bounds[end]].strip() for start, end in zip(cuts, cuts[1:])]


def split_text(text: str, count: int, weights: Sequence[int] | None = None) -> list[str]:
    """Split already translated text into ``count`` pieces of similar width."""
    value = str(text or "").strip()
    count = max(1, int(count))
    if count == 1 or not value:
        return [value] + [""] * (count - 1)
    layout = _TextLayout(value)
    return _split_to_count(layout, count, list(weights or []))


def split_cue(cue: Mapping[str, Any], max_seconds: float = DEFAULT_MAX_SECONDS,
              max_width: int = DEFAULT_MAX_WIDTH) -> list[dict[str, Any]]:
    """Return one or more cues with sentence-sized text and monotonic timing.

    The first returned cue keeps the original id; later cues have ``id=None``
    so a caller that writes them can assign fresh ids.
    """
    if not isinstance(cue, Mapping):
        raise TypeError("cue must be a mapping")
    original = dict(cue)
    source = str(cue.get("source_text") or "").strip()
    translated = str(cue.get("translated_text") or "").strip()
    if not source and not translated:
        return [original]
    try:
        start_ms = max(0, int(cue.get("start_ms") or 0))
        end_ms = int(cue.get("end_ms") or 0)
    except (TypeError, ValueError, OverflowError):
        start_ms, end_ms = 0, 1
    if end_ms <= start_ms:
        end_ms = start_ms + 1
    max_seconds = max(1.0, min(float(max_seconds or DEFAULT_MAX_SECONDS), 30.0))
    max_width = max(8, min(int(max_width or DEFAULT_MAX_WIDTH), 200))

    source_layout = _TextLayout(source)
    if source:
        source_spans, source_times, word_groups = _segment(
            source_layout, cue.get("word_timings"), start_ms, end_ms,
            max_seconds, max_width,
        )
        source_texts = [_trimmed_text(source_layout, span) for span in source_spans]
    else:
        source_spans, source_times, word_groups = [], [], []
        source_texts = []

    translation_layout = _TextLayout(translated)
    if not translated:
        translation_texts = [""] * max(1, len(source_texts))
        translation_times = source_times or [(start_ms, end_ms)]
    elif source_texts:
        if len(source_texts) == 1:
            translation_texts = [translated]
        else:
            weights = [max(1, source_layout.width(*span)) for span in source_spans]
            translation_texts = _split_to_count(translation_layout, len(source_texts), weights)
        translation_times = source_times
    else:
        translation_spans, translation_times, _groups = _segment(
            translation_layout, [], start_ms, end_ms, max_seconds, max_width,
        )
        translation_texts = [_trimmed_text(translation_layout, span) for span in translation_spans]
        source_texts = [""] * len(translation_texts)
        source_times = translation_times
        word_groups = [[] for _ in translation_texts]

    count = max(len(source_texts), len(translation_texts))
    if count <= 1:
        return [original]
    source_texts.extend([""] * (count - len(source_texts)))
    translation_texts.extend([""] * (count - len(translation_texts)))
    while len(source_times) < count:
        source_times.append((start_ms, end_ms))
    source_times = source_times[:count]
    word_groups = list(word_groups) + [[] for _ in range(count - len(word_groups))]

    pieces: list[dict[str, Any]] = []
    for index in range(count):
        piece = dict(original)
        piece["start_ms"], piece["end_ms"] = source_times[index]
        piece["source_text"] = source_texts[index]
        piece["translated_text"] = translation_texts[index]
        piece["word_timings"] = list(word_groups[index]) if index < len(word_groups) else []
        if index:
            piece["id"] = None
        pieces.append(piece)
    return pieces


def split_segments(segments: Iterable[Mapping[str, Any]], max_seconds: float = DEFAULT_MAX_SECONDS,
                   max_width: int = DEFAULT_MAX_WIDTH) -> list[dict[str, Any]]:
    """Split every cue and renumber the result, preserving the original ids."""
    result: list[dict[str, Any]] = []
    for segment in segments:
        result.extend(split_cue(segment, max_seconds=max_seconds, max_width=max_width))
    for ordinal, cue in enumerate(result):
        cue["ordinal"] = ordinal
    return result
