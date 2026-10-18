"""Deterministic, content-preserving subtitle line layout.

The first-phase layout engine deliberately operates on one cue at a time.  It
only chooses display line breaks; it never edits cue text or timing.  The
public indexes used by this module are grapheme-cluster indexes, not UTF-16
indexes and not byte offsets.

This module uses a conservative standard-library-only approximation of Unicode
extended grapheme clusters.  It covers combining marks, variation selectors,
emoji modifiers, regional-indicator flags, keycaps, Hangul jamo composition and
ZWJ emoji sequences.  The implementation is intentionally deterministic and
keeps the original text available on every result so a renderer can choose the
appropriate display representation without losing the source.
"""

from __future__ import annotations

from dataclasses import dataclass, field
import math
import re
import unicodedata
from typing import Any, Callable, Iterable, Mapping, Optional, Sequence


POLICY_VERSION = "subtitle-layout-v1"
GRAPHEME_INDEX_UNIT = "grapheme-cluster"

# Traditional Chinese line-head/line-tail punctuation rules.  The sets are
# intentionally conservative: a manual break is retained even when it breaks
# one of these rules, but the result reports the conflict.
LINE_START_FORBIDDEN = frozenset(
    "，。、．；：？！、）》」』】〕〉》〙〗〞’”’…‥・ーゝゞ々,.;:?!)]}%›»"
)
LINE_END_FORBIDDEN = frozenset("（［｛〔〈《「『【〘〖‘“([{‹«")
SENTENCE_END = frozenset("。！？!?．…")
CLAUSE_END = frozenset("，、；：,;:")
DANGLING_END = frozenset("的地得了著過過嗎吗呢吧啊哦就而和或與与但及在是能會会要應应可")

# These are common short phrases where a character boundary is legal under a
# purely CJK rule but is usually a poor subtitle break. User-supplied terms
# always take precedence and can add project-specific vocabulary.
DEFAULT_CJK_PHRASES = (
    "不能",
    "不要",
    "沒有",
    "没有",
    "無法",
    "不会",
    "不會",
    "如果",
    "因為",
    "因为",
    "所以",
    "不但",
    "而且",
    "自然語言處理",
    "資料庫交易",
    "台灣大學",
)

_ASS_TAG = re.compile(r"\{[^{}\r\n]*\}")
_URL = re.compile(
    r"(?i)(?<![\w@])(?:https?://|ftp://|www\.)[^\s<>\[\]{}「」『』，。！？；：、]+"
)
_EMAIL = re.compile(r"(?i)(?<![\w.+-])[\w.+-]+@[\w-]+(?:\.[\w-]+)+(?![\w.-])")
_NUMBER_UNIT = re.compile(
    r"(?<![\w])(?:[$€£¥₤₩元NT$]{0,2}\s*)?"
    r"(?:\d{1,3}(?:,\d{3})+|\d+)(?:[.]\d+)?"
    r"(?:\s*(?:%|％|[A-Za-z°℃℉µμ]+(?:/[A-Za-z]+)?|[萬亿億千百十]))?"
    r"(?![\w])"
)
_VERSION = re.compile(r"(?<![\w])v?\d+(?:\.\d+)+(?:[-+][0-9A-Za-z.-]+)?(?![\w])")
# An identifier is protected when its spelling supplies a non-word separator;
# ordinary prose words are protected separately by the Latin-word rule.
_IDENTIFIER = re.compile(
    r"(?<![\w])(?:[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)+|"
    r"[A-Za-z0-9_]+(?:[/\\:][A-Za-z0-9_.-]+)+|[A-Za-z_][A-Za-z0-9_]*_[A-Za-z0-9_]*)(?![\w])"
)
_LATIN_WORD = re.compile(r"(?<![\w])[A-Za-zÀ-ÖØ-öø-ÿ]+(?:['’][A-Za-zÀ-ÖØ-öø-ÿ]+)*(?:-[A-Za-zÀ-ÖØ-öø-ÿ]+)*(?![\w])")

# Unicode ranges used by the small grapheme segmenter.
_ZWJ = "\u200d"
_VARIATION_SELECTOR_RANGES = ((0xFE00, 0xFE0F), (0xE0100, 0xE01EF))
_EMOJI_MODIFIER_RANGE = (0x1F3FB, 0x1F3FF)
_REGIONAL_INDICATOR_RANGE = (0x1F1E6, 0x1F1FF)
_EMOJI_TAG_RANGE = (0xE0020, 0xE007F)
_PREPEND_RANGES = (
    (0x0600, 0x0605),
    (0x06DD, 0x06DD),
    (0x070F, 0x070F),
    (0x0890, 0x0891),
    (0x08E2, 0x08E2),
    (0x110BD, 0x110BD),
    (0x110CD, 0x110CD),
)


# ---------------------------------------------------------------------------
# Public data contracts


@dataclass(frozen=True)
class LockedRange:
    """A no-break interval expressed as grapheme indexes, end-exclusive."""

    start: int
    end: int
    label: str = ""

    def __post_init__(self) -> None:
        if self.start < 0 or self.end <= self.start:
            raise ValueError("locked range must satisfy 0 <= start < end")


@dataclass(frozen=True)
class LayoutWarning:
    """A non-fatal layout problem; text and timing are never removed."""

    code: str
    message: str
    severity: str = "warning"
    language: Optional[str] = None
    details: Mapping[str, Any] = field(default_factory=dict)

    def as_dict(self) -> dict[str, Any]:
        return {
            "code": self.code,
            "message": self.message,
            "severity": self.severity,
            "language": self.language,
            "details": dict(self.details),
        }


@dataclass(frozen=True)
class LayoutPolicy:
    """Width, style and quality limits for one deterministic layout pass.

    ``max_width`` is in the same abstract pixel/em space as the existing ASS
    style calculations.  Pass ``measure_width`` for a browser/libass-compatible
    measurement; otherwise the deterministic East-Asian-width estimator is
    used.  ``max_lines`` applies to each language, while ``max_total_lines``
    applies to both languages together.
    """

    max_width: Optional[float] = 640.0
    font_size: float = 22.0
    font_px: Optional[float] = None
    spacing: float = 0.0
    spacing_px: Optional[float] = None
    scale_x: float = 100.0
    line_height: Optional[float] = None
    line_height_px: Optional[float] = None
    line_spacing: float = 0.0
    inter_language_gap: float = 0.0
    inter_language_gap_px: Optional[float] = None
    max_lines: Optional[int] = 2
    max_total_lines: Optional[int] = 4
    max_height: Optional[float] = None
    max_height_px: Optional[float] = None
    max_height_ratio: Optional[float] = 0.30
    video_height: Optional[float] = None
    video_height_px: Optional[float] = None
    protect_format_tags: bool = True
    keep_manual_breaks: bool = True
    terms: tuple[str, ...] = ()
    phrases: tuple[str, ...] = ()
    names: tuple[str, ...] = ()
    read_speed_limits: Mapping[str, float] = field(
        default_factory=lambda: {"zh": 12.0, "zh-hant": 12.0, "en": 20.0}
    )
    warn_duration: bool = True
    min_duration: float = 1.0
    max_duration: float = 7.0
    measure_width: Optional[Callable[[str], float]] = None

    def __post_init__(self) -> None:
        width = self.max_width
        if width is not None and float(width) <= 0:
            raise ValueError("max_width must be positive or None")
        for name in ("max_lines", "max_total_lines"):
            value = getattr(self, name)
            if value is not None and int(value) <= 0:
                raise ValueError(f"{name} must be positive or None")
        for name in ("max_height_ratio",):
            value = getattr(self, name)
            if value is not None and float(value) <= 0:
                raise ValueError(f"{name} must be positive or None")
        if self.min_duration < 0 or self.max_duration < 0:
            raise ValueError("duration limits must not be negative")

    @property
    def effective_font_px(self) -> float:
        return max(0.1, float(self.font_px if self.font_px is not None else self.font_size))

    @property
    def effective_spacing_px(self) -> float:
        return float(self.spacing_px if self.spacing_px is not None else self.spacing)

    @property
    def effective_line_height(self) -> float:
        value = self.line_height_px if self.line_height_px is not None else self.line_height
        return max(0.1, float(value if value is not None else self.effective_font_px * 1.2))

    @property
    def effective_inter_language_gap(self) -> float:
        value = self.inter_language_gap_px
        return float(value if value is not None else self.inter_language_gap)

    @property
    def effective_video_height(self) -> Optional[float]:
        value = self.video_height_px if self.video_height_px is not None else self.video_height
        return None if value is None else float(value)

    @property
    def effective_max_height(self) -> Optional[float]:
        explicit = self.max_height_px if self.max_height_px is not None else self.max_height
        if explicit is not None:
            return float(explicit)
        height = self.effective_video_height
        if height is not None and self.max_height_ratio is not None:
            return height * float(self.max_height_ratio)
        return None

    @classmethod
    def from_mapping(cls, value: Mapping[str, Any] | None = None, **overrides: Any) -> "LayoutPolicy":
        """Build a policy from a style-like mapping without mutating it."""
        values: dict[str, Any] = dict(value or {})
        values.update(overrides)
        aliases = {
            "width": "max_width",
            "available_width": "max_width",
            "font": "font_size",
            "line_height_px": "line_height_px",
            "height": "max_height",
            "height_ratio": "max_height_ratio",
            "total_max_lines": "max_total_lines",
            "max_height_ratio": "max_height_ratio",
            "read_speed": "read_speed_limits",
            "measure": "measure_width",
        }
        for old, new in aliases.items():
            if old in values and new not in values:
                values[new] = values[old]
        # Existing caption styles call these fields ``spacing`` and ``font_size``;
        # accept their ASS-style values directly.
        accepted = {
            name for name in cls.__dataclass_fields__  # type: ignore[attr-defined]
        }
        filtered = {key: val for key, val in values.items() if key in accepted}
        for key in ("terms", "phrases", "names"):
            if key not in filtered or filtered[key] is None:
                continue
            if isinstance(filtered[key], str):
                filtered[key] = (filtered[key],)
            else:
                filtered[key] = tuple(str(item) for item in filtered[key])
        return cls(**filtered)


def _empty_layout(language: Optional[str] = None, max_width: Optional[float] = None) -> "TextLayout":
    return TextLayout(
        text="",
        language=language,
        lines=(),
        raw_lines=(),
        grapheme_breaks=(),
        widths=(),
        visible_graphemes=0,
        reading_speed=None,
        warnings=(),
        max_width=max_width,
    )


@dataclass(frozen=True)
class TextLayout:
    """Layout for one source or translated text field.

    ``lines`` are display lines with leading/trailing layout whitespace hidden;
    ``raw_lines`` retain the exact slices used by the layout, including that
    whitespace.  ``text`` is always the untouched input.  Break positions are
    grapheme indexes in the input's complete grapheme stream, with an explicit
    newline represented by the position immediately before that newline.
    """

    text: str
    language: Optional[str]
    lines: tuple[str, ...]
    raw_lines: tuple[str, ...]
    grapheme_breaks: tuple[int, ...]
    widths: tuple[float, ...]
    visible_graphemes: int
    reading_speed: Optional[float]
    warnings: tuple[LayoutWarning, ...]
    max_width: Optional[float]

    @property
    def display_text(self) -> str:
        return "\n".join(self.lines)

    @property
    def breaks(self) -> tuple[int, ...]:
        return self.grapheme_breaks

    @property
    def line_count(self) -> int:
        return len(self.lines)

    @property
    def max_line_width(self) -> float:
        return max(self.widths, default=0.0)

    @property
    def content_preserved(self) -> bool:
        raw = "".join(self.raw_lines)
        source_without_breaks = re.sub(r"\r\n|\r|\n", "", self.text)
        source_with_spaces = re.sub(r"\r\n|\r|\n", " ", self.text)
        return raw in (source_without_breaks, source_with_spaces)

    @property
    def has_no_legal_fit(self) -> bool:
        return any(item.code == "no_legal_fit" for item in self.warnings)

    def as_dict(self) -> dict[str, Any]:
        return {
            "text": self.text,
            "language": self.language,
            "lines": list(self.lines),
            "raw_lines": list(self.raw_lines),
            "grapheme_breaks": list(self.grapheme_breaks),
            "grapheme_index_unit": GRAPHEME_INDEX_UNIT,
            "python_offsets": list(grapheme_boundaries(self.text)),
            "widths": list(self.widths),
            "visible_graphemes": self.visible_graphemes,
            "reading_speed": self.reading_speed,
            "warnings": [item.as_dict() for item in self.warnings],
            "content_preserved": self.content_preserved,
        }


@dataclass(frozen=True)
class SubtitleLayoutResult:
    """Content-preserving layout result for one cue."""

    source_text: str
    translated_text: str
    start_ms: Any
    end_ms: Any
    source: TextLayout
    translated: TextLayout
    total_height: float
    total_lines: int
    warnings: tuple[LayoutWarning, ...]
    policy_version: str = POLICY_VERSION
    cue_id: Any = None
    language_mode: str = "bilingual"
    layout_policy: Mapping[str, Any] = field(default_factory=dict)
    layout_options: Mapping[str, Any] = field(default_factory=dict)
    manual_breaks: Any = None
    locked_ranges: Any = None

    @property
    def source_lines(self) -> tuple[str, ...]:
        return self.source.lines

    @property
    def translated_lines(self) -> tuple[str, ...]:
        return self.translated.lines

    @property
    def display_lines(self) -> tuple[str, ...]:
        return self.source.lines + self.translated.lines

    @property
    def source_breaks(self) -> tuple[int, ...]:
        return self.source.grapheme_breaks

    @property
    def translated_breaks(self) -> tuple[int, ...]:
        return self.translated.grapheme_breaks

    @property
    def display_text(self) -> str:
        return "\n".join(self.display_lines)

    @property
    def timing_preserved(self) -> bool:
        return True

    @property
    def legal_fit(self) -> bool:
        return not any(item.code in {
            "no_legal_fit",
            "max_lines_exceeded",
            "max_total_lines_exceeded",
            "max_height_exceeded",
        } for item in self.warnings)

    @property
    def content_preserved(self) -> bool:
        source_preserved = self.language_mode == "translated" or self.source.text == self.source_text
        translated_preserved = self.language_mode == "original" or self.translated.text == self.translated_text
        return source_preserved and translated_preserved

    def as_dict(self) -> dict[str, Any]:
        return {
            "cue_id": self.cue_id,
            "layout_policy": dict(self.layout_policy),
            "layout_options": dict(self.layout_options),
            "manual_breaks": self.manual_breaks or [],
            "locked_ranges": self.locked_ranges or [],
            "source_text": self.source_text,
            "translated_text": self.translated_text,
            "start_ms": self.start_ms,
            "end_ms": self.end_ms,
            "source": self.source.as_dict(),
            "translated": self.translated.as_dict(),
            "source_lines": list(self.source_lines),
            "translated_lines": list(self.translated_lines),
            "source_breaks": list(self.source_breaks),
            "translated_breaks": list(self.translated_breaks),
            "grapheme_index_unit": GRAPHEME_INDEX_UNIT,
            "total_height": self.total_height,
            "total_lines": self.total_lines,
            "warnings": [item.as_dict() for item in self.warnings],
            "policy_version": self.policy_version,
            "language_mode": self.language_mode,
            "timing_preserved": self.timing_preserved,
            "content_preserved": self.content_preserved,
        }


# ---------------------------------------------------------------------------
# Unicode and width helpers


def _in_range(value: int, ranges: Sequence[tuple[int, int]]) -> bool:
    return any(start <= value <= end for start, end in ranges)


def _is_variation_selector(char: str) -> bool:
    return _in_range(ord(char), _VARIATION_SELECTOR_RANGES)


def _is_emoji_modifier(char: str) -> bool:
    return _EMOJI_MODIFIER_RANGE[0] <= ord(char) <= _EMOJI_MODIFIER_RANGE[1]


def _is_regional_indicator(char: str) -> bool:
    return _REGIONAL_INDICATOR_RANGE[0] <= ord(char) <= _REGIONAL_INDICATOR_RANGE[1]


def _is_emoji_tag(char: str) -> bool:
    return _EMOJI_TAG_RANGE[0] <= ord(char) <= _EMOJI_TAG_RANGE[1]


def _is_prepend(char: str) -> bool:
    return _in_range(ord(char), _PREPEND_RANGES)


def _is_extend(char: str) -> bool:
    category = unicodedata.category(char)
    return (
        category.startswith("M")
        or _is_variation_selector(char)
        or _is_emoji_modifier(char)
        or _is_emoji_tag(char)
        or char == "\u20e3"
    )


def _is_hangul_l(char: str) -> bool:
    value = ord(char)
    return 0x1100 <= value <= 0x115F or 0xA960 <= value <= 0xA97C


def _is_hangul_v(char: str) -> bool:
    value = ord(char)
    return 0x1160 <= value <= 0x11A7 or 0xD7B0 <= value <= 0xD7C6


def _is_hangul_t(char: str) -> bool:
    value = ord(char)
    return 0x11A8 <= value <= 0x11FF or 0xD7CB <= value <= 0xD7FB


def _is_hangul_syllable(char: str) -> bool:
    value = ord(char)
    return 0xAC00 <= value <= 0xD7A3


def _hangul_can_join(cluster: str, char: str) -> bool:
    if not cluster:
        return False
    previous = cluster[-1]
    if _is_hangul_l(previous) and _is_hangul_v(char):
        return True
    if (_is_hangul_l(previous) or _is_hangul_syllable(previous)) and _is_hangul_t(char):
        return True
    if _is_hangul_v(previous) and _is_hangul_t(char):
        return True
    return False


def grapheme_clusters(text: str, protect_format_tags: bool = True) -> tuple[str, ...]:
    """Return conservative Unicode grapheme clusters using only the stdlib.

    The optional tag flag is part of the index contract: when disabled,
    literal ``{...}`` text is clustered as ordinary Unicode rather than as an
    atomic ASS override block.
    """
    value = str(text)
    if not value:
        return ()
    clusters: list[str] = []
    current = ""
    regional_count = 0
    index = 0
    while index < len(value):
        # ASS override blocks are layout metadata rather than visible text.
        # Treat each block as one atomic unit so neither wrapping nor index
        # conversion can expose a partial tag.  Recognise a tag at any
        # boundary, not only when no preceding grapheme is pending.
        tag = _ASS_TAG.match(value, index) if protect_format_tags else None
        if tag:
            if current:
                clusters.append(current)
                current = ""
                regional_count = 0
            clusters.append(tag.group(0))
            index = tag.end()
            continue
        char = value[index]
        if not current:
            current = char
            regional_count = 1 if _is_regional_indicator(char) else 0
            index += 1
            continue
        previous = current[-1]
        join = False
        if previous == "\r" and char == "\n":
            join = True
        elif char == _ZWJ or previous == _ZWJ:
            # Keep the joiner attached to the preceding base and the following
            # base attached to that same cluster (for example, family emoji).
            join = True
        elif _is_extend(char) or _is_prepend(char) or _is_prepend(previous):
            join = True
        elif _hangul_can_join(current, char):
            join = True
        elif _is_regional_indicator(char) and regional_count == 1:
            # Regional indicators form flag pairs, but a third indicator starts
            # the next flag rather than joining a three-letter sequence.
            join = True
        if join:
            current += char
            if _is_regional_indicator(char):
                regional_count += 1
        else:
            clusters.append(current)
            current = char
            regional_count = 1 if _is_regional_indicator(char) else 0
        index += 1
    if current:
        clusters.append(current)
    return tuple(clusters)


def grapheme_boundaries(text: str, protect_format_tags: bool = True) -> tuple[int, ...]:
    """Return Python code-point offsets at grapheme boundaries.

    The first and last offsets are always included.  These offsets are useful
    when an editor needs to map a grapheme-safe result back to the original
    Python string; they are deliberately not JavaScript UTF-16 indexes.
    """
    boundaries = [0]
    position = 0
    for cluster in grapheme_clusters(text, protect_format_tags):
        position += len(cluster)
        boundaries.append(position)
    return tuple(boundaries)


def _is_format_tag(cluster: str) -> bool:
    return bool(_ASS_TAG.fullmatch(cluster))


def _visible_clusters(text: str, protect_format_tags: bool = True) -> tuple[str, ...]:
    result: list[str] = []
    for cluster in grapheme_clusters(text, protect_format_tags):
        if cluster in ("\n", "\r", "\r\n"):
            continue
        if cluster.isspace():
            continue
        if protect_format_tags and _is_format_tag(cluster):
            continue
        result.append(cluster)
    return tuple(result)


def visible_grapheme_count(text: str, protect_format_tags: bool = True) -> int:
    """Count visible graphemes, excluding whitespace and ASS-style tags."""
    return len(_visible_clusters(str(text), protect_format_tags))


def _cluster_width_em(cluster: str, protect_format_tags: bool = True) -> float:
    if not cluster or cluster in ("\n", "\r", "\r\n"):
        return 0.0
    if protect_format_tags and _is_format_tag(cluster):
        return 0.0
    if cluster.isspace():
        return 0.30 * max(1, len(cluster))
    base = next((char for char in cluster if not _is_extend(char) and char != _ZWJ), cluster[0])
    if _in_range(ord(base), ((0x1F000, 0x1FAFF), (0x2600, 0x27BF))):
        return 1.0
    if unicodedata.east_asian_width(base) in ("W", "F"):
        return 1.0
    if base in ".,:;!?'`|" or unicodedata.category(base).startswith("P"):
        return 0.35
    return 0.55


def estimate_text_width(
    text: str,
    font_px: float = 22.0,
    spacing_px: float = 0.0,
    scale_x: float = 100.0,
    protect_format_tags: bool = True,
) -> float:
    """Estimate display width using the same style concepts as ASS output."""
    clusters = _visible_or_layout_clusters(str(text), protect_format_tags)
    scale = max(0.0, float(scale_x)) / 100.0
    visible = [
        cluster
        for cluster in clusters
        if cluster not in ("\n", "\r", "\r\n")
        and (not protect_format_tags or not _is_format_tag(cluster))
    ]
    width = sum(
        _cluster_width_em(cluster, protect_format_tags) * float(font_px) * scale
        for cluster in visible
    )
    if visible:
        width += max(0, len(visible) - 1) * float(spacing_px)
    return width


def _visible_or_layout_clusters(text: str, protect_format_tags: bool) -> tuple[str, ...]:
    # Tags may contain combining-looking characters but are an atomic zero
    # width unit for the layout only when tag protection is enabled.
    if protect_format_tags:
        return grapheme_clusters(text)
    return grapheme_clusters(text, protect_format_tags=False)


# ---------------------------------------------------------------------------
# Range and candidate construction


def _cluster_spans(text: str, protect_format_tags: bool = True) -> tuple[tuple[str, int, int], ...]:
    result = []
    position = 0
    for cluster in grapheme_clusters(text, protect_format_tags):
        end = position + len(cluster)
        result.append((cluster, position, end))
        position = end
    return tuple(result)


def _codepoint_to_cluster_index(spans: Sequence[tuple[str, int, int]], offset: int, right: bool = False) -> int:
    """Convert a code-point offset to a containing grapheme boundary.

    ``right`` returns the boundary after the cluster containing ``offset``;
    the other direction returns the boundary before it.  This also makes
    ranges that begin or end inside a multi-code-point grapheme safe.
    """
    if offset <= 0 or not spans:
        return 0
    if right:
        for index, (_cluster, _start, end) in enumerate(spans):
            if offset <= end:
                return index + 1
        return len(spans)
    for index, (_cluster, start, end) in enumerate(spans):
        if offset < end:
            return index
        if offset == start:
            return index
    return len(spans)


def _match_to_range(spans: Sequence[tuple[str, int, int]], start: int, end: int) -> Optional[tuple[int, int]]:
    if end <= start or not spans:
        return None
    left = _codepoint_to_cluster_index(spans, start)
    right = _codepoint_to_cluster_index(spans, end, right=True)
    if right <= left:
        right = min(len(spans), left + 1)
    return left, right


def _find_literal_ranges(text: str, terms: Iterable[str], spans: Sequence[tuple[str, int, int]]) -> list[tuple[int, int, str]]:
    found: list[tuple[int, int, str]] = []
    unique = sorted({str(term) for term in terms if str(term)}, key=lambda item: (-len(item), item))
    for term in unique:
        start = 0
        while True:
            index = text.find(term, start)
            if index < 0:
                break
            converted = _match_to_range(spans, index, index + len(term))
            if converted:
                found.append((converted[0], converted[1], term))
            start = index + max(1, len(term))
    return found


def _find_regex_ranges(text: str, pattern: re.Pattern[str], spans: Sequence[tuple[str, int, int]]) -> list[tuple[int, int, str]]:
    result = []
    for match in pattern.finditer(text):
        raw = match.group(0)
        # A closing sentence mark is normally punctuation outside a URL or
        # identifier.  Keep balanced URL punctuation but remove obvious prose
        # delimiters from the protected match.
        cleaned = raw.rstrip(".,!?;:，。！？；：、)]}」』】")
        if not cleaned:
            continue
        start = match.start()
        end = start + len(cleaned)
        converted = _match_to_range(spans, start, end)
        if converted:
            result.append((converted[0], converted[1], cleaned))
    return result


def _coerce_ranges(value: Iterable[Any] | None, length: int) -> list[tuple[int, int, str]]:
    result: list[tuple[int, int, str]] = []
    if value is None:
        items: Iterable[Any] = ()
    elif isinstance(value, (LockedRange, Mapping)):
        items = (value,)
    elif isinstance(value, (tuple, list)) and len(value) in (2, 3) and all(
        not isinstance(item, (LockedRange, Mapping, tuple, list)) for item in value
    ):
        items = (value,)
    else:
        items = value
    for item in items:
        label = ""
        if isinstance(item, LockedRange):
            start, end, label = item.start, item.end, item.label
        elif isinstance(item, Mapping):
            start = item.get("start", item.get("from", 0))
            end = item.get("end", item.get("to", 0))
            label = str(item.get("label", item.get("term", "")) or "")
        else:
            try:
                start, end = item[0], item[1]
                if len(item) > 2:
                    label = str(item[2])
            except (IndexError, TypeError):
                raise TypeError("locked ranges must be (start, end) pairs or LockedRange values")
        try:
            start_i, end_i = int(start), int(end)
        except (TypeError, ValueError) as error:
            raise TypeError("locked range indexes must be integers") from error
        if start_i < 0 or end_i <= start_i:
            raise ValueError("locked range must satisfy 0 <= start < end")
        result.append((max(0, min(length, start_i)), max(0, min(length, end_i)), label))
    return [item for item in result if item[1] > item[0]]


def _merge_intervals(ranges: Iterable[tuple[int, int, str]]) -> list[tuple[int, int, tuple[str, ...]]]:
    ordered = sorted((start, end, label) for start, end, label in ranges if end > start)
    merged: list[tuple[int, int, tuple[str, ...]]] = []
    for start, end, label in ordered:
        if not merged or start > merged[-1][1]:
            merged.append((start, end, (label,) if label else ()))
            continue
        old_start, old_end, labels = merged[-1]
        merged[-1] = (
            old_start,
            max(old_end, end),
            tuple(sorted(set(labels + ((label,) if label else ())))),
        )
    return merged


def _inside_range(boundary: int, ranges: Sequence[tuple[int, int, tuple[str, ...]]]) -> bool:
    return any(start < boundary < end for start, end, _ in ranges)


def _range_crosses(boundary: int, ranges: Sequence[tuple[int, int, tuple[str, ...]]]) -> bool:
    return any(start < boundary < end for start, end, _ in ranges)


def _base_char(cluster: str, first: bool = True) -> str:
    if not cluster:
        return ""
    chars = [char for char in cluster if not _is_extend(char) and char != _ZWJ]
    return (chars[0] if first else chars[-1]) if chars else cluster[0]


def _is_cjk(cluster: str) -> bool:
    if not cluster:
        return False
    char = _base_char(cluster)
    value = ord(char)
    return (
        0x3400 <= value <= 0x4DBF
        or 0x4E00 <= value <= 0x9FFF
        or 0xF900 <= value <= 0xFAFF
        or 0x3040 <= value <= 0x30FF
        or 0xAC00 <= value <= 0xD7A3
        or unicodedata.east_asian_width(char) in ("W", "F")
    )


def _is_latin_or_digit(cluster: str) -> bool:
    char = _base_char(cluster)
    return bool(char) and (char.isalnum() or "A" <= char <= "z") and not _is_cjk(cluster)


def _trim_display(value: str) -> str:
    return value.strip(" \t\u00a0")


def _display_slice(clusters: Sequence[str], start: int, end: int) -> str:
    return _trim_display("".join(clusters[start:end]))


def _first_nonspace(clusters: Sequence[str], start: int, end: int) -> Optional[str]:
    for cluster in clusters[start:end]:
        if not cluster.isspace():
            return cluster
    return None


def _last_nonspace(clusters: Sequence[str], start: int, end: int) -> Optional[str]:
    for cluster in reversed(clusters[start:end]):
        if not cluster.isspace():
            return cluster
    return None


def _line_break_allowed(
    clusters: Sequence[str],
    boundary: int,
    protected: Sequence[tuple[int, int, tuple[str, ...]]],
    start: int,
    end: int,
) -> bool:
    if boundary <= start or boundary >= end or _inside_range(boundary, protected):
        return False
    left = _last_nonspace(clusters, start, boundary)
    right = _first_nonspace(clusters, boundary, end)
    if left is None or right is None:
        # A boundary after trailing whitespace is still useful; the right side
        # can be empty only at the end, which is handled by the caller.
        return bool(left and any(cluster.isspace() for cluster in clusters[boundary - 1:boundary]))
    left_char = _base_char(left, first=False)
    right_char = _base_char(right, first=True)
    if right_char in LINE_START_FORBIDDEN or left_char in LINE_END_FORBIDDEN:
        return False
    # Do not create a line ending immediately before a space.  A break after
    # whitespace is legal and the display layer hides that trailing space.
    if clusters[boundary - 1].isspace():
        return True
    if clusters[boundary].isspace():
        return False
    # Latin words, numeric strings and identifiers are kept intact by their
    # protected ranges.  This catches an unrecognised ASCII word as a fallback.
    if _is_latin_or_digit(left) and _is_latin_or_digit(right):
        return False
    # A few high-frequency CJK function phrases should not be split even if a
    # caller did not provide a glossary.
    left_text = "".join(clusters[max(start, boundary - 3):boundary])
    right_text = "".join(clusters[boundary:min(end, boundary + 3)])
    if any(left_text.endswith(phrase) and right_text for phrase in DEFAULT_CJK_PHRASES):
        return False
    if left_char in DANGLING_END and _is_cjk(right):
        return False
    return True


def _break_quality(clusters: Sequence[str], boundary: int, start: int, end: int) -> float:
    left = _last_nonspace(clusters, start, boundary)
    right = _first_nonspace(clusters, boundary, end)
    if left is None or right is None:
        return 0.0
    left_char = _base_char(left, first=False)
    right_char = _base_char(right, first=True)
    score = 100.0
    if left_char in SENTENCE_END:
        score += 900.0
    elif left_char in CLAUSE_END:
        score += 520.0
    if clusters[boundary - 1].isspace():
        score += 300.0
    if _is_cjk(left) != _is_cjk(right):
        score += 80.0
    if left_char in DANGLING_END:
        score -= 450.0
    if right_char in LINE_START_FORBIDDEN or left_char in LINE_END_FORBIDDEN:
        score -= 1000.0
    return score


def _line_penalty(clusters: Sequence[str], start: int, end: int) -> float:
    visible = [cluster for cluster in clusters[start:end] if not cluster.isspace() and not _is_format_tag(cluster)]
    penalty = 0.0
    if len(visible) == 1 and _base_char(visible[0]) not in SENTENCE_END:
        penalty += 250.0
    if visible and _base_char(visible[-1], first=False) in DANGLING_END:
        penalty += 220.0
    return penalty


@dataclass(frozen=True)
class _Choice:
    key: tuple[Any, ...]
    cuts: tuple[int, ...]


def _choose_interval_cuts(
    clusters: Sequence[str],
    start: int,
    end: int,
    max_width: Optional[float],
    measure: Callable[[str], float],
    protected: Sequence[tuple[int, int, tuple[str, ...]]],
) -> tuple[tuple[int, ...], tuple[LayoutWarning, ...]]:
    if end <= start:
        return (), ()
    # Every candidate emitted by this function is a grapheme boundary.  A
    # protected interval can be wider than the frame, but its endpoints remain
    # legal so the complete unit can be retained without truncation.
    legal = [
        boundary for boundary in range(start + 1, end)
        if _line_break_allowed(clusters, boundary, protected, start, end)
    ]
    legal.append(end)
    legal = sorted(set(legal))
    positions = [start] + legal
    best: dict[int, _Choice] = {end: _Choice((0, 0, 0.0, 0.0, ()), ())}
    overflow_starts: set[int] = set()

    for position in reversed(positions[:-1]):
        candidates = [boundary for boundary in legal if boundary > position]
        fitting = candidates
        if max_width is not None:
            fitting = [
                boundary for boundary in candidates
                if measure(_display_slice(clusters, position, boundary)) <= max_width + 1e-7
            ]
        if not fitting:
            # A protected unit or a manual section can itself be wider than the
            # frame.  Keep the earliest legal end rather than cutting it.
            fitting = candidates[:1] or [end]
            overflow_starts.add(position)
        choices: list[_Choice] = []
        for boundary in fitting:
            tail = best.get(boundary)
            if tail is None:
                continue
            width = measure(_display_slice(clusters, position, boundary))
            overflow = 1 if max_width is not None and width > max_width + 1e-7 else 0
            quality = _break_quality(clusters, boundary, position, end) if boundary < end else 0.0
            quality -= _line_penalty(clusters, position, boundary)
            deficit = 0.0
            if max_width is not None:
                deficit = max(0.0, max_width - width) ** 2
            key = (
                overflow + int(tail.key[0]),
                1 + int(tail.key[1]),
                -quality + float(tail.key[2]),
                deficit + float(tail.key[3]),
                (boundary,) + tuple(tail.key[4]),
            )
            choices.append(_Choice(key, (boundary,) + tail.cuts))
        if choices:
            best[position] = min(choices, key=lambda item: item.key)

    choice = best.get(start)
    if choice is None:
        return (end,), (
            LayoutWarning(
                "no_legal_fit",
                "No legal line break can preserve the complete subtitle text; the overflowing text was retained.",
                details={"reason": "no_boundary"},
            ),
        )
    warnings: list[LayoutWarning] = []
    if overflow_starts or choice.key[0]:
        warnings.append(
            LayoutWarning(
                "no_legal_fit",
                "No legal width-constrained fit exists for at least one protected subtitle unit; no text was truncated.",
                details={"reason": "protected_or_unbreakable_content"},
            )
        )
    return choice.cuts, tuple(warnings)


def _normalise_terms(*groups: Iterable[str] | None) -> tuple[str, ...]:
    values: set[str] = set()
    for group in groups:
        if group is None:
            items: Iterable[Any] = ()
        elif isinstance(group, str):
            items = (group,)
        else:
            items = group
        values.update(str(value) for value in items if str(value))
    return tuple(sorted(values, key=lambda item: (-len(item), item)))


def _normalise_manual_breaks(value: Iterable[int] | None) -> tuple[int, ...]:
    if value is None:
        items: Iterable[Any] = ()
    elif isinstance(value, (str, bytes, int)):
        items = (value,)
    else:
        items = value
    result = []
    for item in items:
        try:
            result.append(int(item))
        except (TypeError, ValueError) as error:
            raise TypeError("manual break indexes must be integers") from error
    return tuple(sorted(set(item for item in result if item >= 0)))


def _build_protected_ranges(
    text: str,
    clusters: Sequence[str],
    policy: LayoutPolicy,
    protected_terms: Iterable[str] | None,
    names: Iterable[str] | None,
    phrases: Iterable[str] | None,
    locked_ranges: Iterable[Any] | None,
) -> list[tuple[int, int, tuple[str, ...]]]:
    spans = _cluster_spans(text, policy.protect_format_tags)
    found: list[tuple[int, int, str]] = []
    terms = _normalise_terms(
        DEFAULT_CJK_PHRASES,
        policy.terms,
        policy.phrases,
        policy.names,
        protected_terms,
        names,
        phrases,
    )
    found.extend(_find_literal_ranges(text, terms, spans))
    if policy.protect_format_tags:
        for match in _ASS_TAG.finditer(text):
            converted = _match_to_range(spans, match.start(), match.end())
            if converted:
                found.append((converted[0], converted[1], "format-tag"))
    for pattern in (_URL, _EMAIL, _NUMBER_UNIT, _VERSION, _IDENTIFIER, _LATIN_WORD):
        found.extend(_find_regex_ranges(text, pattern, spans))
    for start, end, label in _coerce_ranges(locked_ranges, len(clusters)):
        found.append((start, end, label or "locked-range"))
    return _merge_intervals(found)


def _paragraphs(text: str, protect_format_tags: bool = True) -> list[tuple[str, int, int, Optional[int]]]:
    """Return (paragraph, global_start, global_end, newline_index)."""
    clusters = grapheme_clusters(text, protect_format_tags)
    result: list[tuple[str, int, int, Optional[int]]] = []
    start = 0
    for index, cluster in enumerate(clusters):
        if cluster in ("\n", "\r", "\r\n"):
            result.append(("".join(clusters[start:index]), start, index, index))
            start = index + 1
    result.append(("".join(clusters[start:]), start, len(clusters), None))
    return result


def _language_name(language: Optional[str], text: str, protect_format_tags: bool = True) -> str:
    if language:
        return str(language).strip().lower()
    clusters = _visible_clusters(text, protect_format_tags)
    if not clusters:
        return "unknown"
    cjk = sum(1 for cluster in clusters if _is_cjk(cluster))
    latin = sum(1 for cluster in clusters if _is_latin_or_digit(cluster))
    if cjk and latin:
        return "mixed"
    if cjk:
        return "zh"
    if latin:
        return "en"
    return "unknown"


def _coerce_policy(policy: LayoutPolicy | Mapping[str, Any] | None, **overrides: Any) -> LayoutPolicy:
    if isinstance(policy, LayoutPolicy):
        if not overrides:
            return policy
        return LayoutPolicy.from_mapping({**policy.__dict__, **overrides})
    return LayoutPolicy.from_mapping(policy, **overrides)


def _coerce_text(value: Any) -> str:
    return "" if value is None else str(value)


def normalize_language_mode(value: Any) -> dict[str, Any]:
    """Normalize scalar or legacy mapping language selections."""
    mode = value
    if isinstance(value, Mapping):
        mode = value.get("mode", value.get("language_mode", "bilingual"))
    mode = str(mode or "bilingual").strip().lower()
    if mode not in {"bilingual", "original", "translated"}:
        mode = "bilingual"
    return {
        "mode": mode,
        "source_enabled": mode in {"bilingual", "original"},
        "translated_enabled": mode in {"bilingual", "translated"},
    }


# ---------------------------------------------------------------------------
# Public layout functions


def layout_text(
    text: str,
    *,
    policy: LayoutPolicy | Mapping[str, Any] | None = None,
    language: Optional[str] = None,
    protected_terms: Iterable[str] | None = None,
    terms: Iterable[str] | None = None,
    phrases: Iterable[str] | None = None,
    names: Iterable[str] | None = None,
    locked_ranges: Iterable[Any] | None = None,
    manual_breaks: Iterable[int] | None = None,
) -> TextLayout:
    """Lay out one text field without changing its source string."""
    original = _coerce_text(text)
    chosen = _coerce_policy(policy)
    resolved_language = _language_name(language, original, chosen.protect_format_tags)
    if not original:
        return _empty_layout(resolved_language if language else None, chosen.max_width)

    # Existing explicit newlines are hard boundaries by default.  When the
    # caller explicitly opts out, flatten them to one layout whitespace while
    # retaining ``TextLayout.text`` unchanged.
    layout_text_value = original
    if not chosen.keep_manual_breaks:
        layout_text_value = re.sub(r"\r\n|\r|\n", " ", original)
    full_clusters = grapheme_clusters(layout_text_value, chosen.protect_format_tags)
    protected = _build_protected_ranges(
        layout_text_value,
        full_clusters,
        chosen,
        protected_terms,
        names,
        phrases,
        locked_ranges,
    )
    explicit_breaks = _normalise_manual_breaks(manual_breaks)
    paragraphs = _paragraphs(layout_text_value, chosen.protect_format_tags) if chosen.keep_manual_breaks else [(layout_text_value, 0, len(full_clusters), None)]
    measure = chosen.measure_width or (
        lambda value: estimate_text_width(
            value,
            chosen.effective_font_px,
            chosen.effective_spacing_px,
            chosen.scale_x,
            chosen.protect_format_tags,
        )
    )
    lines: list[str] = []
    raw_lines: list[str] = []
    breaks: list[int] = []
    widths: list[float] = []
    warnings: list[LayoutWarning] = []

    for paragraph, global_start, global_end, newline_index in paragraphs:
        local_clusters = grapheme_clusters(paragraph, chosen.protect_format_tags)
        local_protected = [
            (max(global_start, start) - global_start, min(global_end, end) - global_start, labels)
            for start, end, labels in protected
            if end > global_start and start < global_end
        ]
        local_protected = [item for item in local_protected if item[1] > item[0]]
        forced = [0, len(local_clusters)]
        for manual in explicit_breaks:
            if global_start < manual < global_end:
                forced.append(manual - global_start)
        forced = sorted(set(forced))

        # A lock crossing an explicit or user-requested hard break cannot be
        # both preserved; keep the manual break and report the contradiction.
        for boundary in forced[1:-1]:
            if any(start < boundary < end for start, end, _ in local_protected):
                warnings.append(LayoutWarning(
                    "manual_break_conflict",
                    "A manual line break crosses a locked or protected range; the manual break was retained and the conflict was reported.",
                    language=resolved_language,
                    details={"boundary": global_start + boundary},
                ))
        if newline_index is not None and any(start < global_end < end for start, end, _ in protected):
            warnings.append(LayoutWarning(
                "manual_break_conflict",
                "An existing manual line break crosses a locked or protected range; the line break was retained and the conflict was reported.",
                language=resolved_language,
                details={"boundary": global_end},
            ))

        if not local_clusters:
            raw_lines.append("")
            lines.append("")
            widths.append(0.0)
            if newline_index is not None:
                breaks.append(global_end)
            continue

        paragraph_line_start = len(lines)
        for section_start, section_end in zip(forced, forced[1:]):
            cuts, section_warnings = _choose_interval_cuts(
                local_clusters,
                section_start,
                section_end,
                chosen.max_width,
                measure,
                local_protected,
            )
            warnings.extend(
                LayoutWarning(item.code, item.message, item.severity, resolved_language, item.details)
                for item in section_warnings
            )
            bounds = (section_start,) + cuts
            for line_start, line_end in zip(bounds, cuts):
                raw = "".join(local_clusters[line_start:line_end])
                raw_lines.append(raw)
                lines.append(_trim_display(raw))
                widths.append(float(measure(_trim_display(raw))))
                if line_end < section_end or section_end < len(local_clusters) or newline_index is not None:
                    breaks.append(global_start + line_end)
            if section_end == len(local_clusters) and section_end > section_start:
                # The final section's line is already represented.  Nothing is
                # added here; an explicit paragraph newline is recorded below.
                pass

        if newline_index is not None:
            # The line break occurs before the newline grapheme.  Avoid adding
            # a duplicate when a user manual break is at the same boundary.
            boundary = global_end
            if not breaks or breaks[-1] != boundary:
                breaks.append(boundary)

        # A manual hard break can make a line too wide even when reflow would
        # have found a legal fit.  Surface an explicit reason in addition to
        # the generic no-fit warning.
        for index in range(paragraph_line_start, len(raw_lines)):
            if chosen.max_width is not None and widths[index] > chosen.max_width + 1e-7:
                reason = "manual_break_or_locked_range"
                warnings.append(LayoutWarning(
                    "no_legal_fit",
                    "The preserved manual/locked layout is wider than the available width; the complete line was retained.",
                    language=resolved_language,
                    details={"reason": reason, "width": widths[index], "max_width": chosen.max_width},
                ))

    # Explicit source line breaks are represented in the original text but do
    # not contribute to visible grapheme count or width.
    visible = visible_grapheme_count(original, chosen.protect_format_tags)
    return TextLayout(
        text=original,
        language=resolved_language,
        lines=tuple(lines),
        raw_lines=tuple(raw_lines),
        grapheme_breaks=tuple(sorted(set(breaks))),
        widths=tuple(widths),
        visible_graphemes=visible,
        reading_speed=None,
        warnings=tuple(_dedupe_warnings(warnings)),
        max_width=chosen.max_width,
    )


def _dedupe_warnings(warnings: Iterable[LayoutWarning]) -> list[LayoutWarning]:
    result: list[LayoutWarning] = []
    seen: set[tuple[Any, ...]] = set()
    for item in warnings:
        key = (item.code, item.language, item.message, tuple(sorted(item.details.items())))
        if key in seen:
            continue
        seen.add(key)
        result.append(item)
    return result


def _reading_speed(text_layout: TextLayout, duration_seconds: Optional[float]) -> Optional[float]:
    if duration_seconds is None or duration_seconds <= 0:
        return None
    return text_layout.visible_graphemes / duration_seconds


def _limit_for_language(policy: LayoutPolicy, language: Optional[str]) -> Optional[float]:
    if not language:
        return None
    configured = policy.read_speed_limits
    if isinstance(configured, Mapping):
        limits = {str(key).lower(): float(value) for key, value in configured.items()}
    elif configured is None:
        return None
    else:
        # A scalar ``read_speed`` style value is a convenient universal limit.
        return float(configured)
    resolved = language.lower()
    if resolved in limits:
        return limits[resolved]
    base = resolved.split("-", 1)[0]
    return limits.get(base)


def _language_quality_warnings(
    layout: TextLayout,
    policy: LayoutPolicy,
    duration_seconds: Optional[float],
) -> list[LayoutWarning]:
    warnings = list(layout.warnings)
    if not layout.text:
        return _dedupe_warnings(warnings)
    if policy.max_lines is not None and layout.line_count > int(policy.max_lines):
        warnings.append(LayoutWarning(
            "max_lines_exceeded",
            f"This {layout.language or 'subtitle'} field uses {layout.line_count} lines; the configured maximum is {policy.max_lines}.",
            language=layout.language,
            details={"actual": layout.line_count, "maximum": int(policy.max_lines)},
        ))
    speed = _reading_speed(layout, duration_seconds)
    limit = _limit_for_language(policy, layout.language)
    if speed is not None and limit is not None and speed > limit:
        warnings.append(LayoutWarning(
            "reading_speed_exceeded",
            f"This {layout.language or 'subtitle'} field is approximately {speed:.2f} visible graphemes/second, above the configured limit of {limit:.2f}.",
            language=layout.language,
            details={"speed": speed, "limit": limit, "duration_seconds": duration_seconds},
        ))
    if policy.warn_duration and duration_seconds is not None and duration_seconds > 0:
        if policy.min_duration and duration_seconds < policy.min_duration:
            warnings.append(LayoutWarning(
                "duration_too_short",
                f"The subtitle is displayed for {duration_seconds:.2f} seconds, shorter than the {policy.min_duration:.2f}-second quality-check threshold.",
                language=layout.language,
                details={"duration_seconds": duration_seconds, "minimum": policy.min_duration},
            ))
        elif policy.max_duration and duration_seconds > policy.max_duration:
            warnings.append(LayoutWarning(
                "duration_too_long",
                f"The subtitle is displayed for {duration_seconds:.2f} seconds, longer than the {policy.max_duration:.2f}-second quality-check threshold.",
                language=layout.language,
                details={"duration_seconds": duration_seconds, "maximum": policy.max_duration},
            ))
    return _dedupe_warnings(warnings)


def layout_subtitle(
    source_text: str | Mapping[str, Any] = "",
    translated_text: str = "",
    *positional: Any,
    start_ms: Any = None,
    end_ms: Any = None,
    policy: LayoutPolicy | Mapping[str, Any] | None = None,
    source_language: Optional[str] = None,
    translated_language: Optional[str] = None,
    protected_terms: Iterable[str] | None = None,
    source_protected_terms: Iterable[str] | None = None,
    translated_protected_terms: Iterable[str] | None = None,
    terms: Iterable[str] | None = None,
    phrases: Iterable[str] | None = None,
    names: Iterable[str] | None = None,
    source_names: Iterable[str] | None = None,
    translated_names: Iterable[str] | None = None,
    locked_ranges: Iterable[Any] | None = None,
    source_locked_ranges: Iterable[Any] | None = None,
    translated_locked_ranges: Iterable[Any] | None = None,
    manual_breaks: Iterable[int] | None = None,
    language_mode: Any = "bilingual",
    source_manual_breaks: Iterable[int] | None = None,
    translated_manual_breaks: Iterable[int] | None = None,
) -> SubtitleLayoutResult:
    """Lay out a bilingual cue while preserving both fields and its timing.

    A mapping as the first argument is accepted as a convenience for existing
    Vidora segment dictionaries.  It is copied only for reading; the mapping is
    never changed.
    """
    if positional and policy is None:
        policy = positional[0]
    if policy is None and isinstance(translated_text, (LayoutPolicy, Mapping)):
        policy = translated_text
        translated_text = ""
    if policy is None and positional and isinstance(positional[0], (LayoutPolicy, Mapping)):
        policy = positional[0]
    if isinstance(source_text, Mapping):
        segment = source_text
        source_value = _coerce_text(segment.get("source_text", segment.get("original_text", segment.get("source", segment.get("text", "")))))
        translated_value = _coerce_text(segment.get("translated_text", segment.get("translation", segment.get("translated", translated_text or ""))))
        if start_ms is None:
            start_ms = segment.get("start_ms", segment.get("start"))
        if end_ms is None:
            end_ms = segment.get("end_ms", segment.get("end"))
    else:
        source_value = _coerce_text(source_text)
        translated_value = _coerce_text(translated_text)
    chosen = _coerce_policy(policy)
    protection_options = {
        "source_protected_terms": source_protected_terms or protected_terms,
        "translated_protected_terms": translated_protected_terms or protected_terms,
        "terms": terms, "phrases": phrases,
        "source_names": source_names or names,
        "translated_names": translated_names or names,
    }
    protection_options = {key: _normalise_terms(value)
                          for key, value in protection_options.items() if value}
    language = normalize_language_mode(language_mode)
    cue_id = segment.get("id", segment.get("cue_id")) if isinstance(source_text, Mapping) else None
    source_layout = layout_text(
        source_value if language["source_enabled"] else "",
        policy=chosen,
        language=source_language,
        protected_terms=protection_options.get("source_protected_terms"),
        terms=protection_options.get("terms"),
        phrases=protection_options.get("phrases"),
        names=protection_options.get("source_names"),
        locked_ranges=source_locked_ranges or locked_ranges,
        manual_breaks=source_manual_breaks or manual_breaks,
    )
    translated_layout = layout_text(
        translated_value if language["translated_enabled"] else "",
        policy=chosen,
        language=translated_language or (_language_name(None, translated_value, chosen.protect_format_tags) if translated_value else None),
        protected_terms=protection_options.get("translated_protected_terms"),
        terms=protection_options.get("terms"),
        phrases=protection_options.get("phrases"),
        names=protection_options.get("translated_names"),
        locked_ranges=translated_locked_ranges,
        manual_breaks=translated_manual_breaks,
    )
    duration_seconds: Optional[float] = None
    try:
        if start_ms is not None and end_ms is not None:
            duration_seconds = (float(end_ms) - float(start_ms)) / 1000.0
    except (TypeError, ValueError):
        duration_seconds = None
    source_speed = _reading_speed(source_layout, duration_seconds)
    translated_speed = _reading_speed(translated_layout, duration_seconds)
    source_layout = TextLayout(**{**source_layout.__dict__, "reading_speed": source_speed, "warnings": tuple(_language_quality_warnings(source_layout, chosen, duration_seconds))})
    translated_layout = TextLayout(**{**translated_layout.__dict__, "reading_speed": translated_speed, "warnings": tuple(_language_quality_warnings(translated_layout, chosen, duration_seconds))})
    total_lines = source_layout.line_count + translated_layout.line_count
    total_height = 0.0
    if total_lines:
        total_height = total_lines * chosen.effective_line_height
        total_height += max(0, total_lines - 1) * float(chosen.line_spacing)
        if source_layout.line_count and translated_layout.line_count:
            total_height += chosen.effective_inter_language_gap
    warnings = list(source_layout.warnings) + list(translated_layout.warnings)
    if chosen.max_total_lines is not None and total_lines > int(chosen.max_total_lines):
        warnings.append(LayoutWarning(
            "max_total_lines_exceeded",
            f"The bilingual cue uses {total_lines} lines; the configured total maximum is {chosen.max_total_lines}.",
            details={"actual": total_lines, "maximum": int(chosen.max_total_lines)},
        ))
    max_height = chosen.effective_max_height
    if max_height is not None and total_height > max_height + 1e-7:
        warnings.append(LayoutWarning(
            "max_height_exceeded",
            f"The bilingual cue is approximately {total_height:.2f} px high, above the configured maximum of {max_height:.2f} px.",
            details={"actual": total_height, "maximum": max_height},
        ))
    if start_ms is not None and end_ms is not None and (
        duration_seconds is None or duration_seconds <= 0
    ):
        warnings.append(LayoutWarning(
            "invalid_timing",
            "Cue timing must have a positive duration for reading-speed checks; the original timing values were preserved.",
            details={
                "start_ms": start_ms,
                "end_ms": end_ms,
                "duration_seconds": duration_seconds,
            },
        ))
    warnings = _dedupe_warnings(warnings)
    return SubtitleLayoutResult(
        source_text=source_value,
        translated_text=translated_value,
        start_ms=start_ms,
        end_ms=end_ms,
        source=source_layout,
        translated=translated_layout,
        total_height=total_height,
        total_lines=total_lines,
        warnings=tuple(warnings),
        cue_id=cue_id,
        language_mode=language["mode"],
        layout_policy={key: getattr(chosen, key) for key in chosen.__dataclass_fields__
                       if key != "measure_width"},
        layout_options=protection_options,
        manual_breaks=({"source": source_manual_breaks or manual_breaks,
                        "translated": translated_manual_breaks}
                       if source_manual_breaks or manual_breaks or translated_manual_breaks else None),
        locked_ranges=({"source": source_locked_ranges or locked_ranges,
                        "translated": translated_locked_ranges}
                       if source_locked_ranges or locked_ranges or translated_locked_ranges else None),
    )


def layout_segment(
    segment: Mapping[str, Any],
    policy: LayoutPolicy | Mapping[str, Any] | None = None,
    **options: Any,
) -> SubtitleLayoutResult:
    """Layout an existing Vidora segment mapping without mutating it."""
    return layout_subtitle(segment, policy=policy, **options)


def layout_segments(
    segments: Iterable[Mapping[str, Any]],
    policy: LayoutPolicy | Mapping[str, Any] | None = None,
    **options: Any,
) -> tuple[SubtitleLayoutResult, ...]:
    """Apply the same policy independently and deterministically to each cue."""
    chosen = _coerce_policy(policy)
    return tuple(layout_segment(segment, chosen, **options) for segment in segments)


def wrap_lines(
    text: str,
    max_width: float,
    *,
    font_px: float = 22.0,
    spacing_px: float = 0.0,
    scale_x: float = 100.0,
    protect_format_tags: bool = True,
    language: Optional[str] = None,
    protected_terms: Iterable[str] | None = None,
    locked_ranges: Iterable[Any] | None = None,
    manual_breaks: Iterable[int] | None = None,
) -> tuple[str, ...]:
    """Convenience wrapper returning display lines for one language."""
    result = layout_text(
        text,
        policy=LayoutPolicy(
            max_width=max_width,
            font_px=font_px,
            spacing_px=spacing_px,
            scale_x=scale_x,
            max_lines=None,
            max_total_lines=None,
            protect_format_tags=protect_format_tags,
        ),
        language=language,
        protected_terms=protected_terms,
        locked_ranges=locked_ranges,
        manual_breaks=manual_breaks,
    )
    return result.lines


def wrap_text(text: str, max_width: float, **options: Any) -> str:
    """Convenience wrapper returning display lines joined by ``\\n``."""
    return "\n".join(wrap_lines(text, max_width, **options))


# Names parallel to the existing captions module are useful to callers that
# keep a format-specific wrapper but want the first-phase semantic engine.
wrap_caption_text = wrap_text
layout_caption = layout_subtitle
layout_cue = layout_segment


__all__ = [
    "POLICY_VERSION",
    "GRAPHEME_INDEX_UNIT",
    "LayoutPolicy",
    "LayoutWarning",
    "LockedRange",
    "TextLayout",
    "SubtitleLayoutResult",
    "grapheme_clusters",
    "grapheme_boundaries",
    "visible_grapheme_count",
    "estimate_text_width",
    "layout_text",
    "layout_subtitle",
    "layout_segment",
    "layout_segments",
    "wrap_lines",
    "wrap_text",
    "wrap_caption_text",
    "layout_caption",
    "layout_cue",
]
