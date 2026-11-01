"""Baseline for the Go port of vidora/transport.py.

Emits one JSON document describing how the Python policy answers a table of
cases; internal/transport/golden_test.go replays the same table through the Go
implementation. Run it with:

    PATH=/opt/homebrew/bin:$PATH .venv/bin/python scripts/export_transport.py
"""
import json
import os
import sys
from unittest import mock

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)

from vidora import transport  # noqa: E402


def headers(pairs):
    """A minimal case-insensitive multi-value header bag with get/get_all."""
    class Bag:
        def __init__(self):
            self._items = {}

        def add(self, name, value):
            self._items.setdefault(name.lower(), []).append(value)

        def get(self, name, default=None):
            values = self._items.get(name.lower())
            return values[-1] if values else default

        def get_all(self, name, default=None):
            values = self._items.get(name.lower())
            return list(values) if values else (default if default is not None else [])

    bag = Bag()
    for name, value in pairs:
        bag.add(name, value)
    return bag


def attempt(origin, proxy_values, cases):
    networks = tuple(
        transport.ipaddress.ip_network(value, strict=True)
        for value in proxy_values.split(",")
        if value.strip()
    )
    policy = transport.Policy(transport._origin(origin) if origin else "", networks)
    results = []
    for peer, pairs in cases:
        try:
            results.append({"ok": True, "origin": policy.request_origin(headers(pairs), peer)})
        except ValueError as error:
            results.append({"ok": False, "error": str(error)})
    return results


ORIGIN_CASES = [
    "http://localhost", "http://localhost/", "http://localhost:80", "http://localhost:8080",
    "https://example.com", "https://example.com/", "https://example.com:443",
    "https://example.com:8443", "HTTPS://Example.COM", "http://[::1]:8080", "http://[::1]",
    "http://example.com:0", "ftp://example.com", "https://example.com/path",
    "https://user@example.com", "https://example.com?x=1", "https://example.com#f",
    "https://", "example.com", "https://exam ple.com", "https://example.com\\x",
    "https://example.com:bad",
]

REQUEST_CASES = [
    ("http://localhost", "", "127.0.0.1", [("Host", "localhost:8080")]),
    ("http://localhost", "", "127.0.0.1", [("Host", "localhost")]),
    ("http://localhost", "", "127.0.0.1", [("Host", "example.com")]),
    ("http://localhost", "", "203.0.113.5", [("Host", "localhost")]),
    ("http://localhost", "", "127.0.0.1", [("Host", "localhost"), ("X-Forwarded-Proto", "https")]),
    ("http://localhost", "", "127.0.0.1", [("Host", "localhost"), ("Host", "localhost")]),
    ("", "", "127.0.0.1", [("Host", "localhost")]),
    ("", "", "127.0.0.1", [("Host", "127.0.0.1:9000")]),
    ("", "", "127.0.0.1", [("Host", "localhost/path")]),
    ("https://app.example.com", "10.0.0.0/8", "10.1.2.3", [
        ("Host", "app.example.com"), ("X-Forwarded-Proto", "https"),
        ("X-Forwarded-For", "203.0.113.9")]),
    ("https://app.example.com", "10.0.0.0/8", "10.1.2.3", [
        ("Host", "app.example.com"), ("X-Forwarded-Proto", "http"),
        ("X-Forwarded-For", "203.0.113.9")]),
    ("https://app.example.com", "10.0.0.0/8", "10.1.2.3", [
        ("Host", "app.example.com"), ("X-Forwarded-Proto", "https"),
        ("X-Forwarded-For", "203.0.113.9, 10.1.2.3")]),
    ("https://app.example.com", "10.0.0.0/8", "10.1.2.3", [
        ("Host", "app.example.com"), ("X-Forwarded-Proto", "https"),
        ("X-Forwarded-For", " 203.0.113.9")]),
    ("https://app.example.com", "10.0.0.0/8", "10.1.2.3", [
        ("Host", "app.example.com"), ("X-Forwarded-Proto", "https"),
        ("X-Forwarded-For", "203.0.113.9"), ("Forwarded", "for=203.0.113.9")]),
    ("https://app.example.com", "10.0.0.0/8", "10.1.2.3", [
        ("Host", "app.example.com"), ("X-Forwarded-Proto", "https"),
        ("X-Forwarded-For", "203.0.113.9"), ("X-Forwarded-Host", "other.example.com")]),
    ("https://app.example.com", "10.0.0.0/8", "10.1.2.3", [
        ("Host", "app.example.com"), ("X-Forwarded-Proto", "https"),
        ("X-Forwarded-For", "203.0.113.9"), ("X-Forwarded-Host", "app.example.com")]),
    ("https://app.example.com", "10.0.0.0/8", "198.51.100.7", [
        ("Host", "app.example.com"), ("X-Forwarded-Proto", "https"),
        ("X-Forwarded-For", "203.0.113.9")]),
    ("https://app.example.com", "10.0.0.0/8", "10.1.2.3", [
        ("Host", "app.example.com"), ("X-Forwarded-Proto", "https")]),
    ("https://app.example.com", "10.0.0.0/8", "10.1.2.3", [
        ("Host", "app.example.com"), ("X-Forwarded-Proto", "https"),
        ("X-Forwarded-For", "::ffff:203.0.113.9")]),
    ("https://app.example.com", "0.0.0.0/0", "10.1.2.3", [
        ("Host", "app.example.com"), ("X-Forwarded-Proto", "https"),
        ("X-Forwarded-For", "203.0.113.9")]),
]

PROXY_ENV = [
    {},
    {"VIDORA_PUBLIC_ORIGIN": "https://app.example.com"},
    {"VIDORA_TRUSTED_PROXIES": "10.0.0.0/8"},
    {"VIDORA_PUBLIC_ORIGIN": "https://app.example.com", "VIDORA_TRUSTED_PROXIES": "10.0.0.0/8"},
    {"VIDORA_PUBLIC_ORIGIN": "http://app.example.com", "VIDORA_TRUSTED_PROXIES": "10.0.0.0/8"},
    {"VIDORA_PUBLIC_ORIGIN": "https://app.example.com", "VIDORA_TRUSTED_PROXIES": "0.0.0.0/0"},
    {"VIDORA_PUBLIC_ORIGIN": "https://app.example.com", "VIDORA_TRUSTED_PROXIES": "10.0.0.0/8",
     "VIDORA_TRUST_PROXY_CLIENT_IP": "1"},
    {"VIDORA_TRUST_PROXY_CLIENT_IP": "1"},
    {"VIDORA_TRUST_PROXY_CLIENT_IP": "2"},
    {"VIDORA_TRUST_PROXY_CLIENT_IP": ""},
    {"VIDORA_PUBLIC_ORIGIN": "https://app.example.com", "VIDORA_TRUSTED_PROXIES": "10.0.0.0/8",
     "VIDORA_TRUST_PROXY_CLIENT_IP": "1", "VIDORA_GOOGLE_REDIRECT_URI": "https://app.example.com/auth/callback"},
    {"VIDORA_PUBLIC_ORIGIN": "https://app.example.com", "VIDORA_TRUSTED_PROXIES": "10.0.0.0/8",
     "VIDORA_GOOGLE_REDIRECT_URI": "https://app.example.com/auth/other"},
]

SAME_ORIGIN_CASES = [
    ([], "https://app.example.com"),
    ([("Origin", "https://app.example.com")], "https://app.example.com"),
    ([("Origin", "https://app.example.com/")], "https://app.example.com"),
    ([("Origin", "https://evil.example.com")], "https://app.example.com"),
    ([("Origin", "https://app.example.com"), ("Origin", "https://app.example.com")],
     "https://app.example.com"),
    ([("Sec-Fetch-Site", "cross-site"), ("Origin", "https://app.example.com")],
     "https://app.example.com"),
    ([("Sec-Fetch-Site", "same-site")], "https://app.example.com"),
    ([("Sec-Fetch-Site", "none")], "https://app.example.com"),
    ([("Origin", "null")], "https://app.example.com"),
    ([("Origin", "https://app.example.com:443")], "https://app.example.com"),
]

CLIENT_IP_CASES = [
    ("https://app.example.com", "10.0.0.0/8", True, "10.1.2.3", [("X-Forwarded-For", "203.0.113.9")]),
    ("https://app.example.com", "10.0.0.0/8", True, "10.1.2.3", [("X-Forwarded-For", "::ffff:203.0.113.9")]),
    ("https://app.example.com", "10.0.0.0/8", True, "198.51.100.7", [("X-Forwarded-For", "203.0.113.9")]),
    ("https://app.example.com", "10.0.0.0/8", False, "10.1.2.3", [("X-Forwarded-For", "203.0.113.9")]),
    ("", "", False, "127.0.0.1", []),
    ("", "", False, "::1", []),
]


RESERVED_ENV = (
    "VIDORA_PUBLIC_ORIGIN", "VIDORA_TRUSTED_PROXIES",
    "VIDORA_TRUST_PROXY_CLIENT_IP", "VIDORA_GOOGLE_REDIRECT_URI",
)


def with_env(values):
    """The process environment with the transport keys removed, then overlaid.

    Removing instead of blanking matters: transport.policy() defaults an *unset*
    VIDORA_TRUST_PROXY_CLIENT_IP to "0" but rejects a blank one, and the Go port
    has to reproduce both.
    """
    environment = {key: value for key, value in os.environ.items() if key not in RESERVED_ENV}
    environment.update(values)
    return environment


def build():
    payload = {
        "origin": [],
        "request_origin": [],
        "policy": [],
        "same_origin": [],
        "client_ip": [],
        "activity_ip": [],
        "validate": [],
    }
    for value in ORIGIN_CASES:
        try:
            payload["origin"].append({"input": value, "ok": True, "origin": transport._origin(value)})
        except ValueError as error:
            payload["origin"].append({"input": value, "ok": False, "error": str(error)})

    grouped = {}
    for origin, proxies, peer, pairs in REQUEST_CASES:
        grouped.setdefault((origin, proxies), []).append((peer, pairs))
    for (origin, proxies), cases in grouped.items():
        payload["request_origin"].append({
            "origin": origin, "proxies": proxies, "results": attempt(origin, proxies, cases),
            "cases": [{"peer": peer, "headers": pairs} for peer, pairs in cases],
        })

    for env in PROXY_ENV:
        with mock.patch.dict(os.environ, with_env(env), clear=True):
            try:
                configured = transport.policy()
                payload["policy"].append({
                    "env": env, "ok": True, "origin": configured.origin,
                    "proxies": [str(network) for network in configured.proxies],
                    "trust_client_ip": configured.trust_client_ip,
                })
            except ValueError as error:
                payload["policy"].append({"env": env, "ok": False, "error": str(error)})
            for host, auth_enabled in (("localhost", False), ("0.0.0.0", True),
                                       ("localhost", True)):
                try:
                    transport.validate_config(host, auth_enabled, False)
                    payload["validate"].append({"env": env, "host": host,
                                                "auth": auth_enabled, "ok": True})
                except ValueError as error:
                    payload["validate"].append({"env": env, "host": host,
                                                "auth": auth_enabled, "ok": False,
                                                "error": str(error)})

    for pairs, origin in SAME_ORIGIN_CASES:
        payload["same_origin"].append({
            "headers": pairs, "origin": origin,
            "allowed": transport.same_origin(headers(pairs), origin),
        })

    for origin, proxies, trust, peer, pairs in CLIENT_IP_CASES:
        networks = tuple(
            transport.ipaddress.ip_network(value, strict=True)
            for value in proxies.split(",") if value.strip()
        )
        policy = transport.Policy(transport._origin(origin) if origin else "", networks, trust)
        for key, method in (("client_ip", policy.client_ip), ("activity_ip", policy.activity_ip)):
            try:
                payload[key].append({"origin": origin, "proxies": proxies, "trust": trust,
                                     "peer": peer, "headers": pairs, "ok": True,
                                     "value": method(headers(pairs), peer)})
            except ValueError as error:
                payload[key].append({"origin": origin, "proxies": proxies, "trust": trust,
                                     "peer": peer, "headers": pairs, "ok": False,
                                     "error": str(error)})

    return payload


FIXTURE = os.path.join(ROOT, "internal", "transport", "testdata", "transport.json")


def render():
    return json.dumps(build(), ensure_ascii=False, indent=1, sort_keys=True) + "\n"


def main(argv):
    document = render()
    if "--check" in argv:
        try:
            with open(FIXTURE, encoding="utf-8") as handle:
                current = handle.read()
        except OSError as error:
            print(f"missing fixture: {error}", file=sys.stderr)
            return 1
        if current != document:
            print(f"{FIXTURE} is stale; rerun scripts/export_transport.py", file=sys.stderr)
            return 1
        print(f"{FIXTURE} is current")
        return 0
    os.makedirs(os.path.dirname(FIXTURE), exist_ok=True)
    with open(FIXTURE, "w", encoding="utf-8") as handle:
        handle.write(document)
    print(f"wrote {FIXTURE} ({len(document)} bytes)")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
