"""Web search for Ask AI, behind one small adapter.

The interface has to know three things about every external result: where it
came from, what it says and when it was fetched. The old implementation spoke
Google Custom Search directly, so the caller carried Google-flavoured fields
and the deployment could not use any other provider.

Google has stopped taking new customers for the Custom Search JSON API and
asks the existing ones to move on before 2027-01-01, so the old provider is
kept as one implementation behind this adapter rather than as the contract.
A deployment that still holds a working account keeps working; a new one can
point ``VIDORA_SEARCH_PROVIDER`` at another adapter without touching the
question answering code.
"""
import json
import os
import time
import urllib.error
import urllib.parse
import urllib.request


# Every result carries the same fields, so the interface can present external
# material the same way no matter which provider produced it.
RESULT_FIELDS = ("source_id", "title", "url", "snippet", "provider", "retrieved_at")

# The Custom Search JSON API is closed to new customers and ends for the
# existing ones on 2027-01-01. The date is kept in one place so the status
# shown in the interface can never drift from the code that enforces it.
GOOGLE_CUSTOM_SEARCH_RETIREMENT = "2027-01-01"

TIMEOUT_SECONDS = 12


def _now():
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())


def _clean(value, limit):
    return str(value or "").strip()[:limit]


def _safe_url(value):
    """Only an http(s) address is ever handed back to the interface."""
    text = _clean(value, 2048)
    return text if text.startswith(("https://", "http://")) else ""


class SearchError(RuntimeError):
    """A search that did not produce usable results.

    The message is shown to the viewer, so it must describe what to do next
    rather than leak an internal traceback.
    """


class SearchUnavailable(SearchError):
    """The provider is not configured, so no request was made."""


def _google_provider_configured():
    return bool(
        os.environ.get("GOOGLE_SEARCH_API_KEY", "").strip()
        and os.environ.get("GOOGLE_SEARCH_ENGINE_ID", "").strip()
    )


def _read_json(request, label):
    """Fetch one JSON document, turning every failure into a readable notice."""
    try:
        with urllib.request.urlopen(request, timeout=TIMEOUT_SECONDS) as response:
            return json.loads(response.read().decode("utf-8"))
    except urllib.error.HTTPError as error:
        if error.code == 429:
            raise SearchError("搜尋服務的流量已用完，請稍後再試。") from error
        raise SearchError(f"{label}回應 HTTP {error.code}。") from error
    except urllib.error.URLError as error:
        raise SearchError(f"無法連線至搜尋服務：{error.reason}") from error
    except (TimeoutError, OSError) as error:
        raise SearchError(f"搜尋服務逾時：{error}") from error
    except ValueError as error:
        raise SearchError(f"搜尋服務回應無法解析：{error}") from error


def _google_search(query, limit):
    key = os.environ.get("GOOGLE_SEARCH_API_KEY", "").strip()
    engine = os.environ.get("GOOGLE_SEARCH_ENGINE_ID", "").strip()
    params = urllib.parse.urlencode({
        "key": key, "cx": engine, "q": query[:500], "num": min(10, max(1, limit)),
    })
    request = urllib.request.Request(
        f"https://www.googleapis.com/customsearch/v1?{params}",
        headers={"Accept": "application/json", "User-Agent": "Vidora/1.0"},
    )
    payload = _read_json(request, "搜尋服務")
    results = []
    for item in payload.get("items", [])[:limit]:
        url = _safe_url(item.get("link"))
        if not url:
            continue
        results.append({
            "source_id": f"web-{len(results) + 1}",
            "title": _clean(item.get("title"), 300),
            "url": url,
            "snippet": _clean(item.get("snippet"), 1200),
            "provider": "google_custom_search",
            "retrieved_at": _now(),
        })
    return results


def _brave_search(query, limit):
    """Brave Search, a provider that still takes new accounts."""
    key = os.environ.get("BRAVE_SEARCH_API_KEY", "").strip()
    request = urllib.request.Request(
        "https://api.search.brave.com/res/v1/web/search?" + urllib.parse.urlencode(
            {"q": query[:500], "count": min(20, max(1, limit))}
        ),
        headers={
            "Accept": "application/json",
            "X-Subscription-Token": key,
            "User-Agent": "Vidora/1.0",
        },
    )
    payload = _read_json(request, "搜尋服務")
    results = []
    for item in (payload.get("web", {}) or {}).get("results", [])[:limit]:
        url = _safe_url(item.get("url"))
        if not url:
            continue
        results.append({
            "source_id": f"web-{len(results) + 1}",
            "title": _clean(item.get("title"), 300),
            "url": url,
            "snippet": _clean(item.get("description"), 1200),
            "provider": "brave",
            "retrieved_at": _now(),
        })
    return results


# The adapters, keyed by the name a deployment configures. The first entry is
# the default so an existing deployment keeps its current behaviour.
PROVIDERS = {
    "google": {
        "label": "Google Custom Search",
        "configured": _google_provider_configured,
        "search": _google_search,
    },
    "brave": {
        "label": "Brave Search",
        "configured": lambda: bool(os.environ.get("BRAVE_SEARCH_API_KEY", "").strip()),
        "search": _brave_search,
    },
}


def provider_name():
    """The provider a deployment asks for, or the default one."""
    name = os.environ.get("VIDORA_SEARCH_PROVIDER", "").strip().lower()
    return name if name in PROVIDERS else "google"


def provider_label():
    return PROVIDERS[provider_name()]["label"]


def available():
    """Whether a provider is configured.

    A configured provider is not a healthy one: the key may be exhausted or
    the account closed, so the interface still says the search is available and
    reports the failure when a real query runs.
    """
    try:
        return bool(PROVIDERS[provider_name()]["configured"]())
    except Exception:
        return False


def status():
    """What the interface needs to tell the viewer about web search."""
    name = provider_name()
    provider = PROVIDERS[name]
    try:
        configured = bool(provider["configured"]())
    except Exception:
        configured = False
    notice = ""
    if not configured:
        if name == "google":
            notice = (
                "網路搜尋未啟用。管理員需設定 GOOGLE_SEARCH_API_KEY 與 "
                "GOOGLE_SEARCH_ENGINE_ID，然後重啟服務。"
            )
        else:
            notice = "網路搜尋未啟用。管理員需設定對應的搜尋服務金鑰，然後重啟服務。"
    return {
        "provider": name,
        "label": provider["label"],
        "available": configured,
        "notice": notice,
        # The retirement date is part of the answer, because a deployment that
        # still uses the old provider has to plan the move.
        "retirement": GOOGLE_CUSTOM_SEARCH_RETIREMENT if name == "google" else "",
    }


def search(query, limit=5):
    """Run one query and return the results in the shared shape."""
    provider = PROVIDERS[provider_name()]
    if not provider["configured"]():
        raise SearchUnavailable(f"{provider['label']}尚未設定 API 金鑰。")
    results = provider["search"](str(query or "").strip(), max(1, int(limit or 5)))
    for result in results:
        result.setdefault("provider", provider_name())
        result.setdefault("retrieved_at", _now())
    return results
