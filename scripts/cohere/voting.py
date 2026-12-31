"""Three recognisers hear the same short sentence; what two of them agree on wins."""
import difflib
import json
import os
import re
import subprocess
import sys
import threading
from functools import lru_cache
from pathlib import Path

RATE = 16000
DATA = Path(__file__).resolve().parents[2] / "data"
QWEN = DATA / "Qwen3-ASR-1.7B"
BLACKBEAR = DATA / "blackbear"  # venv/ with its own packages, model/ with the weights
PATIENCE = 120  # seconds BlackBear gets for one sentence

# Spellings that count as the same when the three are compared: variants and
# particles that sound alike. Only the comparison uses them, never the transcript.
SAME = str.maketrans({"划": "画", "象": "像", "络": "路", "账": "帐", "他": "它", "她": "它", "牠": "它", "复": "覆",
                      "哎": "欸", "板": "版", "齁": "哈", "吼": "哈", "得": "的", "地": "的", "哦": "喔", "啦": "啊",
                      "嘛": "吗", "录": "入", "做": "作"})
DIGITS = "零一二三四五六七八九"


@lru_cache(maxsize=1)
def simplifier():
    from opencc import OpenCC
    return OpenCC("t2s")


@lru_cache(maxsize=20000)
def fold(char):
    return {"著": "着", "妳": "你"}.get(char) or simplifier().convert(char).casefold()


def plain_number(run):
    """三十五, 三五 and 35 are the same number."""
    if not re.search("[十百]", run):
        return "".join(str(DIGITS.index(c)) for c in run)
    total = held = 0
    for c in run:
        if c in DIGITS:
            held = DIGITS.index(c)
        else:
            total, held = total + (held or 1) * (10 if c == "十" else 100), 0
    return str(total + held)


def sounds(text):
    """(what is compared, where it starts, where it ends) for each character spoken."""
    out = []
    for m in re.finditer(f"[{DIGITS}十百]+|.", text, re.S):
        run = m[0]
        chars = plain_number(run) if run[0] in DIGITS + "十百" else "".join(
            fold(c) for c in run if c.isalnum()).translate(SAME)
        out += [(c, m.start(), m.end()) for c in chars]
    return out


def words(text):
    """sounds() with a number or a Latin word as one unit, never cut in the middle."""
    out = []
    for sound, start, end in sounds(text):
        if out:
            last, began, ended = out[-1]
            if ended == end or ended == start and (last + sound).isascii() and last.isdecimal() == sound.isdecimal():
                out[-1] = (last + sound, began, end)
                continue
        out.append((sound, start, end))
    return out


def stuck(raw, *others):
    """The recogniser repeats itself. Not so when another one heard the repetition too."""
    def looped(text):
        return bool(re.search(r"(.{1,12}?)\1{9,}", "".join(c for c in text if c.isalnum())))
    others = [text for text in others if text]
    if not others:
        return looped(raw)
    longest = max(len(sounds(text)) for text in others)
    return len(sounds(raw)) > 2 * longest + 15 or looped(raw) and not any(map(looped, others))


def vote(raw, second, third):
    """raw, changed only where the other two agree with each other against it.

    None when there is nothing to decide with. A sentence on which raw got stuck is
    taken whole from another recogniser.
    """
    if stuck(raw, second, third):
        return next((text for text in (second, third) if text and not stuck(text)), None)
    if not second or not third:
        return None
    left = words(raw)

    def changes(text):
        right, out = words(text), {}
        for op, i1, i2, j1, j2 in difflib.SequenceMatcher(
                None, [u[0] for u in left], [u[0] for u in right], autojunk=False).get_opcodes():
            if op != "equal":
                out[i1, i2] = ("".join(u[0] for u in right[j1:j2]), text[right[j1][1]:right[j2 - 1][2]] if j1 < j2 else "")
        return out

    def latin(char):
        return char.isascii() and char.isalnum()

    ours, theirs = changes(second), changes(third)
    out, at = "", 0
    for (i, j), (heard, said) in sorted(ours.items()):
        if (i, j) not in theirs or theirs[i, j][0] != heard:
            continue
        start = left[i][1] if i < j else left[i - 1][2] if i else 0
        end = left[j - 1][2] if i < j else start
        out += raw[at:start]
        if i == j:  # an added Latin word keeps its distance from its neighbours
            if latin(said[:1]) and latin(out[-1:]):
                said = " " + said
            if latin(said[-1:]) and latin(raw[end:end + 1]):
                said += " "
        out, at = out + said, end
    return out + raw[at:]


def sentences(samples):
    """Cuts of 4 to 20 seconds at the quietest places, as (start, end) in samples."""
    import numpy as np
    hop = RATE // 50
    n = len(samples) // hop
    if n < 25:
        return []
    frames = samples[:n * hop].reshape(n, hop)
    level = 10 * np.log10(np.mean(frames ** 2, axis=1) + 1e-10)
    smooth = np.convolve(level, np.ones(11) / 11, mode="same")
    loud = float(np.percentile(level, 90))
    if loud < -55:
        return []
    voiced = level > max(loud - 30, -60)
    out, start = [], 0
    while start < n:
        end = n
        if n - start > 20 * 50:
            low, high = start + 6 * 50, min(start + 20 * 50, n - 4 * 50)
            end = low + int(np.argmin(smooth[low:high]))
        talk = np.flatnonzero(voiced[start:end])
        if len(talk) >= 15:
            first, last = max(start, start + talk[0] - 10), min(end, start + talk[-1] + 11)
            out.append((int(first) * hop, min(int(last) * hop, len(samples))))
        start = end
    return out


def chinese(text):
    """Mostly Chinese, where a Latin word counts as much as one character. No Japanese."""
    parts = re.findall(r"[a-zA-Z]+|[^\W\d_]", text)
    kana = sum("\u3040" <= p <= "\u30ff" for p in parts)
    return sum("\u4e00" <= p <= "\u9fff" for p in parts) * 2 > len(parts) and kana * 20 < len(parts)


class Voters:
    """The two recognisers that check Cohere. Both stay on this Mac."""

    def __init__(self, qwen=QWEN, blackbear=BLACKBEAR):
        self.folder, self.child = Path(blackbear), None
        self.python = self.folder / "venv" / "bin" / "python"
        for needed in (Path(qwen) / "config.json", self.python, self.folder / "model" / "config.json"):
            if not needed.exists():
                raise FileNotFoundError(f"三模型投票缺少檔案：{needed}")
        from mlx_audio.stt import load
        self.qwen = load(str(qwen))

    def second(self, samples):
        return self.qwen.generate(samples, language="Chinese").text.strip()

    def third(self, samples):
        """BlackBear needs packages of its own, so it runs in its own Python."""
        if self.child is None or self.child.poll() is not None:
            self.child = subprocess.Popen(
                [str(self.python), "-B", str(Path(__file__).with_name("blackbear_ear.py")), str(self.folder / "model")],
                stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                env={k: v for k, v in os.environ.items() if k != "STT_API_KEY"})
        sound = samples.astype("<f4").tobytes()
        watch = threading.Timer(PATIENCE, self.child.kill)
        watch.start()
        try:
            self.child.stdin.write(json.dumps({"bytes": len(sound)}).encode() + b"\n" + sound)
            self.child.stdin.flush()
            reply = json.loads(self.child.stdout.readline() or b"{}")
        finally:
            watch.cancel()
        if "text" not in reply:
            raise RuntimeError("BlackBear 沒有回應")
        return reply["text"]

    def hear(self, samples):
        """Both answers. One that fails is None, and Cohere's text stands."""
        heard = []
        for listen in (self.second, self.third):
            try:
                heard.append(listen(samples))
            except Exception as failure:
                print(f"第二意見失敗：{type(failure).__name__}", file=sys.stderr, flush=True)  # never the text
                heard.append(None)
        return heard

    def close(self):
        if self.child is not None and self.child.poll() is None:
            self.child.stdin.close()
            try:
                self.child.wait(timeout=10)
            except subprocess.TimeoutExpired:
                self.child.kill()
