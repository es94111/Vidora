"""Web search for Ask AI, using SerpKite or Exa behind one adapter.

Both providers return the same result shape, and both keys can be stored
encrypted from the administrator page. Environment variables remain a
deployment fallback for installations that prefer to manage secrets outside
Vidora; a key saved in the database wins over the environment.
"""
import hashlib
import json
import os
import time
import urllib.error
import urllib.request
from pathlib import Path


# Every result carries the same fields, so the interface can present external
# material the same way no matter which provider produced it.
RESULT_FIELDS = ("source_id", "title", "url", "snippet", "provider", "retrieved_at")

DEFAULT_PROVIDER = "serpkite"

TIMEOUT_SECONDS = 12


def _now():
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())


def _clean(value, limit):
    return str(value or "").strip()[:limit]


def _safe_url(value):
    """Only an http(s) address is ever handed back to the interface."""
    text = _clean(value, 2048)
    return text if text.lower().startswith(("https://", "http://")) else ""


class SearchError(RuntimeError):
    """A search that did not produce usable results.

    The message is shown to the viewer, so it must describe what to do next
    rather than leak an internal traceback.
    """


class SearchUnavailable(SearchError):
    """The provider is not configured, so no request was made."""


def _read_json(request, label):
    """Fetch one JSON document, turning every failure into a readable notice."""
    try:
        with urllib.request.urlopen(request, timeout=TIMEOUT_SECONDS) as response:
            return json.loads(response.read().decode("utf-8"))
    except urllib.error.HTTPError as error:
        if error.code in (401, 403):
            raise SearchError(f"{label} API 金鑰無效或權限不足，請管理員在後台「網路搜尋」更新金鑰。") from error
        if error.code == 402:
            raise SearchError(f"{label} 帳戶額度不足，請儲值或改用其他搜尋供應商。") from error
        if error.code == 429:
            raise SearchError(f"{label} 的流量已用完，請稍後再試。") from error
        if error.code == 503:
            raise SearchError(f"{label} 暫時無法使用（HTTP 503），請稍後再試。") from error
        raise SearchError(f"{label} 回應 HTTP {error.code}。") from error
    except urllib.error.URLError as error:
        raise SearchError(f"無法連線至搜尋服務：{error.reason}") from error
    except (TimeoutError, OSError) as error:
        raise SearchError(f"搜尋服務逾時：{error}") from error
    except ValueError as error:
        raise SearchError(f"搜尋服務回應無法解析：{error}") from error


def _json_request(url, body, headers):
    return urllib.request.Request(
        url,
        data=json.dumps(body).encode("utf-8"),
        method="POST",
        headers={
            "Accept": "application/json",
            "Content-Type": "application/json",
            "User-Agent": "Vidora/1.0",
            **headers,
        },
    )


def _serpkite_search(query, limit, key):
    request = _json_request(
        "https://api.serpkite.com/v1/search",
        {"q": query[:500], "num": min(10, max(1, limit))},
        {"Authorization": "Bearer " + key},
    )
    payload = _read_json(request, "SerpKite")
    items = payload.get("results")
    items = items if isinstance(items, list) else []
    results = []
    for item in items[:limit]:
        url = _safe_url(item.get("link") or item.get("url"))
        if not url:
            continue
        results.append({
            "source_id": f"web-{len(results) + 1}",
            "title": _clean(item.get("title"), 300) or url,
            "url": url,
            "snippet": _clean(item.get("snippet") or item.get("description"), 1200),
            "provider": "serpkite",
            "retrieved_at": _now(),
        })
    return results


def _exa_search(query, limit, key):
    request = _json_request(
        "https://api.exa.ai/search",
        {
            "query": query[:500],
            "type": "auto",
            "numResults": min(20, max(1, limit)),
            "contents": {"highlights": True},
        },
        {"x-api-key": key},
    )
    payload = _read_json(request, "Exa")
    items = payload.get("results")
    items = items if isinstance(items, list) else []
    results = []
    for item in items[:limit]:
        url = _safe_url(item.get("url"))
        if not url:
            continue
        highlights = item.get("highlights")
        snippet = " ".join(str(value) for value in highlights if value) if isinstance(highlights, list) else highlights
        results.append({
            "source_id": f"web-{len(results) + 1}",
            "title": _clean(item.get("title"), 300) or url,
            "url": url,
            "snippet": _clean(snippet or item.get("summary") or item.get("text"), 1200),
            "provider": "exa",
            "retrieved_at": _now(),
        })
    return results


# The adapters, keyed by the name a deployment configures. SerpKite is the
# default; Exa can be selected from the administrator page or the environment.
PROVIDERS = {
    "serpkite": {
        "label": "SerpKite",
        "env": "SERPKITE_API_KEY",
        "search": _serpkite_search,
    },
    "exa": {
        "label": "Exa",
        "env": "EXA_API_KEY",
        "search": _exa_search,
    },
}

SAVE_FIELDS = {
    "provider", "fallback_enabled",
    "serpkite_key", "exa_key", "clear_serpkite", "clear_exa",
}


def _stored_row():
    """Read the saved settings, or an empty mapping before migration/DB setup."""
    from . import store
    try:
        if not Path(store.DB_PATH).is_file():
            return {}
        with store.connect() as db:
            row = db.execute("SELECT * FROM web_search_settings WHERE id = 1").fetchone()
        return dict(row) if row else {}
    except Exception:
        return {}


def _provider_name(row=None):
    row = _stored_row() if row is None else row
    stored = str(row.get("provider") or "").strip().lower()
    if stored in PROVIDERS:
        return stored
    requested = os.environ.get("VIDORA_SEARCH_PROVIDER", "").strip().lower()
    return requested if requested in PROVIDERS else DEFAULT_PROVIDER


def _fallback_enabled(row):
    if "fallback_enabled" not in row:
        return True
    try:
        return bool(int(row["fallback_enabled"]))
    except (TypeError, ValueError):
        return True


def _key_info(name, row):
    from . import admin
    label = PROVIDERS[name]["label"]
    env_secret = os.environ.get(PROVIDERS[name]["env"], "").strip()
    ciphertext = str(row.get(f"{name}_ciphertext") or "")
    fingerprint = str(row.get(f"{name}_fingerprint") or "")
    error = ""
    if ciphertext:
        try:
            secret = admin._decrypt(ciphertext, f"web-search:{name}", f"{label} 搜尋金鑰")
            return {"secret": secret, "source": "database", "fingerprint": fingerprint,
                    "stored": True, "environment_configured": bool(env_secret), "error": ""}
        except Exception:
            error = f"已儲存的 {label} 金鑰無法解密，請確認 VIDORA_KEY_ENCRYPTION_KEY 未變更，或重新設定金鑰。"
    if env_secret:
        return {"secret": env_secret, "source": "environment", "fingerprint": "",
                "stored": bool(ciphertext), "environment_configured": True, "error": error}
    return {"secret": "", "source": "", "fingerprint": fingerprint if ciphertext else "",
            "stored": bool(ciphertext), "environment_configured": False, "error": error}


def _state():
    row = _stored_row()
    primary = _provider_name(row)
    return {
        "row": row,
        "provider": primary,
        "fallback": _fallback_enabled(row),
        "keys": {name: _key_info(name, row) for name in PROVIDERS},
    }


def _other_providers(state):
    return [name for name in PROVIDERS if name != state["provider"]]


def _available_from_state(state):
    if state["keys"][state["provider"]]["secret"]:
        return True
    if not state["fallback"]:
        return False
    return any(state["keys"][name]["secret"] for name in _other_providers(state))


def _notice(state):
    primary = state["provider"]
    info = state["keys"][primary]
    others = [name for name in _other_providers(state) if state["keys"][name]["secret"]]
    if info["secret"]:
        if info["error"]:
            return info["error"] + "目前改用環境變數中的金鑰。"
        return ""
    if state["fallback"] and others:
        prefix = info["error"] + " " if info["error"] else ""
        return (prefix + f"主要供應商 {PROVIDERS[primary]['label']} 尚未設定金鑰，"
                f"將使用 {PROVIDERS[others[0]]['label']} 備援。")
    if info["error"]:
        return info["error"]
    if others:
        return (f"主要供應商 {PROVIDERS[primary]['label']} 尚未設定金鑰，"
                "且備援已停用；請在後台設定或啟用備援。")
    return "網路搜尋未啟用。管理員可在後台「網路搜尋」設定 SerpKite 或 Exa 的 API 金鑰。"


def provider_name():
    """The provider a deployment asks for, or the default one."""
    return _provider_name()


def _label_from_state(state):
    order = [state["provider"]]
    if state["fallback"]:
        order.extend(_other_providers(state))
    for name in order:
        if state["keys"][name]["secret"]:
            return PROVIDERS[name]["label"]
    return PROVIDERS[state["provider"]]["label"]


def provider_label():
    """The provider that would answer a query, including fallback."""
    return _label_from_state(_state())


def available():
    """Whether at least one configured provider can run a query."""
    try:
        return _available_from_state(_state())
    except Exception:
        return False


def status():
    """What the public interface needs to tell the viewer about web search."""
    state = _state()
    return {
        "provider": state["provider"],
        "label": _label_from_state(state),
        "available": _available_from_state(state),
        "notice": _notice(state),
        "fallback_enabled": state["fallback"],
        "providers": [
            {"id": name, "label": provider["label"],
             "configured": bool(state["keys"][name]["secret"])}
            for name, provider in PROVIDERS.items()
        ],
    }


def settings():
    """Administrator view: key sources and fingerprints, never the secrets."""
    from . import admin
    state = _state()
    try:
        admin._cipher()
        encryption_ready = True
    except Exception:
        encryption_ready = False
    return {
        "provider": state["provider"],
        "provider_saved": str(state["row"].get("provider") or ""),
        "label": PROVIDERS[state["provider"]]["label"],
        "fallback_enabled": state["fallback"],
        "available": _available_from_state(state),
        "notice": _notice(state),
        "encryption_ready": encryption_ready,
        "providers": [
            {
                "id": name,
                "label": provider["label"],
                "configured": bool(state["keys"][name]["secret"]),
                "source": state["keys"][name]["source"],
                "fingerprint": state["keys"][name]["fingerprint"],
                "stored": state["keys"][name]["stored"],
                "environment_configured": state["keys"][name]["environment_configured"],
                "error": state["keys"][name]["error"],
                "env": provider["env"],
            }
            for name, provider in PROVIDERS.items()
        ],
    }


def save_settings(actor, payload):
    """Validate and store providers and encrypted keys, then return the view."""
    from . import admin, store
    if not isinstance(payload, dict):
        raise admin.AdminError(400, "搜尋設定格式不正確。")
    if set(payload) - SAVE_FIELDS:
        raise admin.AdminError(400, "搜尋設定包含不支援的欄位。")
    provider = payload.get("provider")
    provider = provider.strip().lower() if isinstance(provider, str) else ""
    if provider not in PROVIDERS:
        raise admin.AdminError(400, "請選擇 SerpKite 或 Exa 作為搜尋供應商。")
    fallback = payload.get("fallback_enabled", True)
    if not isinstance(fallback, bool):
        raise admin.AdminError(400, "備援設定必須是開或關。")

    changes = {}
    updates = {}
    for name, definition in PROVIDERS.items():
        raw_key = payload.get(f"{name}_key", "")
        if raw_key is None:
            raw_key = ""
        if not isinstance(raw_key, str):
            raise admin.AdminError(400, f"{definition['label']} API 金鑰格式不正確。")
        secret = raw_key.strip()
        clear = payload.get(f"clear_{name}", False)
        if not isinstance(clear, bool):
            raise admin.AdminError(400, f"清除 {definition['label']} 金鑰的設定格式不正確。")
        if secret and clear:
            raise admin.AdminError(400, f"不可同時輸入並清除 {definition['label']} 金鑰。")
        if len(secret) > 512:
            raise admin.AdminError(400, f"{definition['label']} API 金鑰過長。")
        if secret and any(character.isspace() for character in secret):
            raise admin.AdminError(400, f"{definition['label']} API 金鑰不可包含空白。")
        if secret:
            updates[f"{name}_ciphertext"] = admin._encrypt(secret, f"web-search:{name}")
            updates[f"{name}_fingerprint"] = hashlib.sha256(secret.encode()).hexdigest()[:16]
            changes[name] = "updated"
        elif clear:
            updates[f"{name}_ciphertext"] = ""
            updates[f"{name}_fingerprint"] = ""
            changes[name] = "cleared"

    values = [provider, int(fallback), _now()]
    columns = ["provider = ?", "fallback_enabled = ?", "updated_at = ?"]
    for column in ("serpkite_ciphertext", "serpkite_fingerprint", "exa_ciphertext", "exa_fingerprint"):
        if column in updates:
            columns.append(f"{column} = ?")
            values.append(updates[column])
    with store.connect() as db:
        db.execute("BEGIN IMMEDIATE")
        db.execute("INSERT OR IGNORE INTO web_search_settings(id, updated_at) VALUES (1, ?)", (_now(),))
        db.execute(f"UPDATE web_search_settings SET {', '.join(columns)} WHERE id = 1", values)
        admin._audit(db, actor, "web_search.update", "settings",
                     json.dumps({"provider": provider, "fallback_enabled": fallback, "keys": changes}))
    return settings()


def search(query, limit=5):
    """Run one query, using the other provider only when backup is enabled."""
    text = str(query or "").strip()
    if not text:
        raise SearchError("搜尋關鍵字不可為空。")
    try:
        amount = int(limit or 5)
    except (TypeError, ValueError):
        amount = 5
    amount = max(1, amount)

    state = _state()
    order = [state["provider"]]
    if state["fallback"]:
        order.extend(_other_providers(state))
    usable = [(name, state["keys"][name]["secret"]) for name in order if state["keys"][name]["secret"]]
    if not usable:
        raise SearchUnavailable(_notice(state))

    errors = []
    for name, key in usable:
        try:
            results = PROVIDERS[name]["search"](text, amount, key)
            for result in results:
                result.setdefault("provider", name)
                result.setdefault("retrieved_at", _now())
            return results
        except SearchError as error:
            errors.append((name, error))
        except Exception:
            errors.append((name, SearchError(f"{PROVIDERS[name]['label']} 搜尋暫時無法使用，請稍後再試。")))
    _, first_error = errors[0]
    if len(errors) == 1:
        raise first_error
    _, second_error = errors[1]
    raise SearchError(f"主要搜尋與備援都無法使用：{first_error}（備援：{second_error}）")
