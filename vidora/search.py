import json
import os
import urllib.parse
import urllib.request


def available():
    return bool(
        os.environ.get("GOOGLE_SEARCH_API_KEY", "").strip()
        and os.environ.get("GOOGLE_SEARCH_ENGINE_ID", "").strip()
    )


def search(query, limit=5):
    key = os.environ.get("GOOGLE_SEARCH_API_KEY", "").strip()
    engine = os.environ.get("GOOGLE_SEARCH_ENGINE_ID", "").strip()
    if not key or not engine:
        raise RuntimeError("Google 搜尋尚未設定 API 金鑰及搜尋引擎 ID。")
    params = urllib.parse.urlencode({"key": key, "cx": engine, "q": query[:500], "num": min(10, max(1, limit))})
    request = urllib.request.Request(
        f"https://www.googleapis.com/customsearch/v1?{params}",
        headers={"Accept": "application/json", "User-Agent": "Vidora/1.0"},
    )
    try:
        with urllib.request.urlopen(request, timeout=12) as response:
            payload = json.loads(response.read().decode("utf-8"))
    except Exception as error:
        raise RuntimeError(f"Google 搜尋失敗：{error}") from error
    results = []
    for item in payload.get("items", [])[:limit]:
        link = str(item.get("link", ""))
        if not link.startswith(("https://", "http://")):
            continue
        results.append({
            "title": str(item.get("title", ""))[:300],
            "link": link[:2048],
            "snippet": str(item.get("snippet", ""))[:1200],
        })
    return results
