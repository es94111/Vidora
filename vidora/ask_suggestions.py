"""Generate follow-up questions alongside an Ask AI answer."""
import re

from . import ai


RESPONSE_INSTRUCTIONS = (
    '只回傳 JSON 物件，格式為 {"answer":"Markdown 回答",'
    '"suggestions":{"similar":["問題一","問題二","問題三"],'
    '"related":["問題四","問題五","問題六"]}}。'
    "answer 只放回答正文，不要放建議問題。依據這次提問、回答與影片內容，"
    "similar 提供 3 個針對同一主題進一步理解的類似問題，"
    "related 提供 3 個不同角度、相關或延伸主題的問題。"
    "六題皆以觀看者口吻寫成可直接提問的完整問句，使用台灣繁體中文，每題不超過 160 字，"
    "彼此不得重複，也不要重複原問題或先前已問過的問題；不要預設字幕未提及的事實。"
)


def _question_key(text):
    return re.sub(r"[\W_]+", "", text.casefold())


def normalize(value, question):
    value = value if isinstance(value, dict) else {}
    focus = f"「{' '.join(question.split())[:48]}」"
    fallbacks = {
        "similar": [
            f"可以換個方式解釋{focus}嗎？",
            f"能用具體例子說明{focus}嗎？",
            f"關於{focus}，有哪些常見誤解？",
            f"關於{focus}，還有哪些重要細節？",
            f"如何檢查自己是否理解{focus}？",
            f"初學者可以如何理解{focus}？",
            f"關於{focus}，有哪些需要留意的限制？",
        ],
        "related": [
            "這個主題和影片的其他重點有什麼關聯？",
            "如何將影片中的觀念應用到實際情境？",
            "影片還有哪些值得深入了解的觀點？",
            "學習這個主題前，需要哪些基礎知識？",
            "影片中的不同觀念可以如何比較？",
            "看完這部影片後，可以練習哪些內容？",
            "有哪些問題可以幫助我回顧整部影片？",
        ],
    }
    seen = {_question_key(question)}
    result = {}
    for group, defaults in fallbacks.items():
        candidates = value.get(group)
        candidates = candidates[:20] if isinstance(candidates, list) else []
        selected = []
        for candidate in [*candidates, *defaults]:
            if not isinstance(candidate, str):
                continue
            text = " ".join(candidate.split())
            key = _question_key(text)
            if not key or key in seen or len(text) > 160:
                continue
            seen.add(key)
            selected.append(text)
            if len(selected) == 3:
                break
        result[group] = selected
    return result


def parse_reply(raw, question, fallback_answer):
    text = raw.strip().lstrip("\ufeff\u200b\u200c\u200d\u2060").strip() if isinstance(raw, str) else ""
    try:
        payload = ai._parse_json_reply(text)
    except (ValueError, TypeError):
        # Older providers may ignore JSON mode; keep their readable answer.
        answer = text if text and not text.startswith(("{", "```json")) else fallback_answer
        return answer, normalize(None, question)
    if not isinstance(payload, dict):
        return fallback_answer, normalize(None, question)
    answer = payload.get("answer")
    if not isinstance(answer, str) or not answer.strip():
        return fallback_answer, normalize(None, question)
    return answer.strip(), normalize(payload.get("suggestions"), question)
