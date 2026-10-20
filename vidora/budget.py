"""One budget for a whole Ask AI request.

The old code limited the retrieved subtitles on their own, so a long summary,
a long history and a web search could each add on top of it and the request
grew past what the model was meant to see. A question now shares one budget:
the current moment and the cues that support the answer come first, and the
rest is given up in a fixed order until the request fits.

Nothing is cut silently. Every shortened or omitted part is reported, so the
viewer can be told that the answer saw less than the whole conversation.
"""
import os


# Roughly four characters per token for Chinese and English prose, which is
# close enough to keep a request inside a provider's window without pretending
# to be an exact tokenizer.
CHARS_PER_TOKEN = 4

DEFAULT_BUDGET_TOKENS = 8000
# The answer itself needs room; the context may never take the whole window.
RESERVED_OUTPUT_TOKENS = 1500

# A part shorter than this is not worth reading, so it is left out whole
# instead of being cut to a stub.
MIN_USEFUL_TOKENS = 200

# The order the parts are kept in. The cues that support the answer are what
# the question is about, so they come first; the web results are the least
# tied to this video, so they come last and are the first to be given up.
KEEP_ORDER = ("cues", "summary", "history", "web")

# The order the parts are given up in, which is the reverse of the keeping
# order: the web results go first, then the older turns, then the summary.
PART_ORDER = tuple(reversed(KEEP_ORDER))

PART_LABELS = {
    "web": "網路搜尋結果",
    "history": "先前的對話",
    "summary": "影片摘要",
    "cues": "字幕片段",
}


def estimate_tokens(text):
    """How many tokens a piece of text is likely to be."""
    return max(0, (len(str(text or "")) + CHARS_PER_TOKEN - 1) // CHARS_PER_TOKEN)


def budget_tokens(total=None):
    """The token budget of one request, read from the environment."""
    if total is None:
        raw = str(os.environ.get("VIDORA_ASK_BUDGET_TOKENS", "")).strip()
        total = int(raw) if raw.isdigit() and int(raw) > 0 else DEFAULT_BUDGET_TOKENS
    return max(RESERVED_OUTPUT_TOKENS + 500, int(total))


class Budget:
    """The shared allowance of one request.

    ``add`` puts a part in, ``allocate`` decides what fits, and ``report``
    explains what did not.
    """

    def __init__(self, total=None):
        self.total = budget_tokens(total)
        self.context_limit = max(0, self.total - RESERVED_OUTPUT_TOKENS)
        self.parts = {}
        self.kept = {}
        self.dropped = []

    def add(self, name, text, required=False):
        """Put one part into the budget, replacing an earlier text of that name."""
        value = str(text or "")
        self.parts[name] = {
            "text": value,
            "tokens": estimate_tokens(value),
            "required": required,
        }
        return self

    def allocate(self):
        """Fit the parts into the budget and report what was left out.

        The required parts are always kept, and are trimmed only when they
        alone are larger than the whole request. The optional ones are kept
        in ``KEEP_ORDER``: a part that fits whole is kept, a part that is too
        large is shortened to what is left, and a part with no room at all is
        left out. Because the order is fixed, the web results are always the
        first thing to go.
        """
        self.kept = {}
        self.dropped = []
        room = self.context_limit
        for name, part in self.parts.items():
            if not part["required"]:
                continue
            if part["tokens"] <= room:
                self.kept[name] = part["text"]
                room -= part["tokens"]
                continue
            # The required part is larger than the whole request, so it is
            # trimmed to what fits and the trimming is reported.
            if room > 0:
                self.kept[name] = part["text"][:room * CHARS_PER_TOKEN]
                self.dropped.append({"part": name, "reason": "shortened"})
            room = 0
        for name in KEEP_ORDER:
            part = self.parts.get(name)
            if part is None or part["required"]:
                continue
            if room <= 0:
                self.dropped.append({"part": name, "reason": "omitted"})
                continue
            if part["tokens"] <= room:
                self.kept[name] = part["text"]
                room -= part["tokens"]
                continue
            if room >= MIN_USEFUL_TOKENS:
                # The part is too large for the room that is left, but a
                # prefix still teaches the model something.
                self.kept[name] = part["text"][:room * CHARS_PER_TOKEN]
                room = 0
                self.dropped.append({"part": name, "reason": "shortened"})
            else:
                self.dropped.append({"part": name, "reason": "omitted"})
        self.dropped.sort(key=lambda entry: PART_ORDER.index(entry["part"])
                          if entry["part"] in PART_ORDER else 0)
        return self.kept

    def report(self):
        """A readable line about what did not fit into the request."""
        if not self.dropped:
            return ""
        parts = []
        for item in self.dropped:
            label = PART_LABELS.get(item["part"], item["part"])
            parts.append(f"{label}（{'縮短' if item['reason'] == 'shortened' else '略過'}）")
        return "這次送出的內容超過長度上限，" + "、".join(parts) + "已被縮短或略過。"

    def used_tokens(self):
        return sum(estimate_tokens(text) for text in self.kept.values())
