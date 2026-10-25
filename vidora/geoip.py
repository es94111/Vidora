"""Approximate IP locations for the account security screens.

Lookups are optional and use a fixed provider chosen with
``VIDORA_GEOIP_PROVIDER``. Private addresses are never sent anywhere and every
answer is cached so a page with several sessions does not hammer the provider.
"""
import ipaddress
import json
import os
import urllib.parse
import urllib.request

from . import store

DEFAULT_PROVIDER = "ipwho.is"
PROVIDERS = ("ipwho.is", "ipinfo.io", "none")
DEFAULT_CACHE_SECONDS = 86400
FAILURE_CACHE_SECONDS = 300
CACHE_BOUNDS = (300, 2592000)
TIMEOUT_SECONDS = 2
MAX_RESPONSE_BYTES = 32 * 1024


def install_schema(db):
    db.execute("""CREATE TABLE IF NOT EXISTS geoip_cache (
        ip TEXT PRIMARY KEY,
        provider TEXT NOT NULL,
        payload TEXT NOT NULL,
        fetched_at TEXT NOT NULL
    )""")


def provider():
    value = os.environ.get("VIDORA_GEOIP_PROVIDER", "").strip().lower()
    value = value or DEFAULT_PROVIDER
    if value not in PROVIDERS:
        raise ValueError("VIDORA_GEOIP_PROVIDER must be ipwho.is, ipinfo.io or none.")
    return value


def cache_seconds():
    raw = os.environ.get("VIDORA_GEOIP_CACHE_SECONDS", "").strip()
    if not raw:
        return DEFAULT_CACHE_SECONDS
    try:
        value = int(raw)
    except ValueError:
        return DEFAULT_CACHE_SECONDS
    low, high = CACHE_BOUNDS
    return value if low <= value <= high else DEFAULT_CACHE_SECONDS


def _empty(source=""):
    return {"label": "", "country": "", "region": "", "city": "", "latitude": None,
            "longitude": None, "source": source}


def _private(address, source=""):
    result = _empty(source)
    result.update({"label": "本機或私人網路", "private": True})
    return result


def _public_address(ip):
    try:
        address = ipaddress.ip_address(str(ip or "").strip())
    except ValueError:
        return None
    if (address.is_private or address.is_loopback or address.is_link_local
            or address.is_reserved or address.is_multicast or address.is_unspecified):
        return None
    return address.compressed


def _float(value, low, high):
    try:
        number = float(value)
    except (TypeError, ValueError):
        return None
    return number if low <= number <= high else None


def _label(country, region, city):
    parts = [part for part in (city, region, country) if part]
    return " · ".join(parts[:2])


def _parse_ipwho(payload):
    result = _empty("ipwho.is")
    if not isinstance(payload, dict) or payload.get("success") is False:
        return result
    country = str(payload.get("country") or "")[:120]
    region = str(payload.get("region") or "")[:120]
    city = str(payload.get("city") or "")[:120]
    result.update({
        "country": country, "region": region, "city": city,
        "latitude": _float(payload.get("latitude"), -90, 90),
        "longitude": _float(payload.get("longitude"), -180, 180),
        "label": _label(country, region, city),
    })
    return result


def _parse_ipinfo(payload):
    result = _empty("ipinfo.io")
    if not isinstance(payload, dict):
        return result
    country = str(payload.get("country") or "")[:120]
    region = str(payload.get("region") or "")[:120]
    city = str(payload.get("city") or "")[:120]
    latitude = longitude = None
    location = str(payload.get("loc") or "").split(",", 1)
    if len(location) == 2:
        latitude = _float(location[0], -90, 90)
        longitude = _float(location[1], -180, 180)
    result.update({
        "country": country, "region": region, "city": city,
        "latitude": latitude, "longitude": longitude,
        "label": _label(country, region, city),
    })
    return result


def _decode(raw):
    try:
        payload = json.loads(raw)
    except (TypeError, ValueError):
        return _empty()
    if not isinstance(payload, dict):
        return _empty()
    return payload


def _fetch(address, name):
    if name == "ipinfo.io":
        url = f"https://ipinfo.io/{urllib.parse.quote(address)}/json"
    else:
        url = f"https://ipwho.is/{urllib.parse.quote(address)}"
    request = urllib.request.Request(url, headers={"User-Agent": "Vidora/1.0", "Accept": "application/json"})
    with urllib.request.urlopen(request, timeout=TIMEOUT_SECONDS) as response:
        raw = response.read(MAX_RESPONSE_BYTES).decode("utf-8", "replace")
    payload = _decode(raw)
    return _parse_ipinfo(payload) if name == "ipinfo.io" else _parse_ipwho(payload)


def _cached(ip, name):
    with store.connect() as db:
        row = db.execute(
            "SELECT payload, fetched_at FROM geoip_cache WHERE ip = ? AND provider = ?",
            (ip, name),
        ).fetchone()
    if row is None:
        return None
    try:
        age = store._now_timestamp() - int(row["fetched_at"])
    except (TypeError, ValueError):
        return None
    if age < 0 or age > cache_seconds():
        return None
    payload = _decode(row["payload"])
    return payload if payload else None


def _remember(ip, name, result):
    with store.connect() as db:
        db.execute(
            "INSERT INTO geoip_cache(ip, provider, payload, fetched_at) VALUES (?, ?, ?, ?) "
            "ON CONFLICT(ip) DO UPDATE SET provider = excluded.provider, "
            "payload = excluded.payload, fetched_at = excluded.fetched_at",
            (ip, name, json.dumps(result, ensure_ascii=False), str(store._now_timestamp())),
        )


def describe(ip):
    """Return a display-safe location; failures simply produce an empty label."""
    try:
        name = provider()
    except ValueError:
        return _empty()
    if name == "none":
        return _empty()
    address = _public_address(ip)
    if address is None:
        return _private(ip, name) if str(ip or "").strip() else _empty()
    cached = _cached(address, name)
    if cached is not None:
        return cached
    try:
        result = _fetch(address, name)
    except Exception:
        result = _empty(name)
        _remember(address, name, result)
        return result
    _remember(address, name, result)
    return result


def prune(days=2):
    """Drop cache rows that have not been refreshed recently."""
    with store.connect() as db:
        return db.execute(
            "DELETE FROM geoip_cache WHERE julianday(fetched_at, 'unixepoch') < julianday('now', ?)",
            (f"-{int(days)} days",),
        ).rowcount
