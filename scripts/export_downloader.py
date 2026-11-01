#!/usr/bin/env python3
"""Export the downloader layer's expected values for the Go port.

The Go package `internal/downloader` reimplements URL validation, the address
policy and the yt-dlp helpers from `vidora/downloader.py`. This script records
what Python does so the Go tests can compare rather than guess.

Addresses are swept from CPython's own `ipaddress` tables instead of a hand
written list: the boundary of every private/reserved/exception range plus the
neighbours, so a Python upgrade that changes a range shows up as a diff.

    .venv/bin/python scripts/export_downloader.py           # write
    .venv/bin/python scripts/export_downloader.py --check    # fail if stale
"""

from __future__ import annotations

import argparse
import contextlib
import ipaddress
import json
import socket
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

from vidora import downloader  # noqa: E402


OUTPUT = ROOT / "internal" / "downloader" / "testdata" / "downloader.json"


def outcome(call):
    try:
        return {"value": call()}
    except Exception as error:  # noqa: BLE001 - the message is the contract
        return {"error": {"type": type(error).__name__, "message": str(error)}}


def address_candidates():
    seen = set()

    def add(address):
        if address not in seen:
            seen.add(address)
            yield address

    constants = [
        ipaddress.IPv4Address._constants,
        ipaddress.IPv6Address._constants,
    ]
    for table in constants:
        networks = []
        for name in ("_private_networks", "_private_networks_exceptions", "_reserved_networks",
                     "_linklocal_network", "_loopback_network", "_multicast_network",
                     "_public_network", "_reserved_network"):
            value = getattr(table, name, None)
            if value is None:
                continue
            networks.extend(value if isinstance(value, list) else [value])
        for network in networks:
            cls = ipaddress.IPv4Address if network.version == 4 else ipaddress.IPv6Address
            first = int(network.network_address)
            last = int(network.broadcast_address)
            for raw in (first - 1, first, first + 1, (first + last) // 2, last - 1, last, last + 1):
                if raw < 0 or raw > (1 << network.max_prefixlen) - 1:
                    continue
                yield from add(str(cls(raw)))

    for address in (
        "8.8.8.8", "1.1.1.1", "93.184.216.34", "142.250.72.14",
        "2606:4700::1111", "2001:4860:4860::8888", "2001:1::1", "2001:3::1",
        "::ffff:93.184.216.34", "::ffff:127.0.0.1", "::ffff:10.0.0.1",
        "0.0.0.0", "255.255.255.255", "100.64.0.0", "100.127.255.255",
        "192.0.0.9", "192.0.0.10", "192.0.0.8", "192.0.0.170", "192.0.0.171",
        "169.254.169.254", "fd00::1", "fe80::1%en0", "127.0.0.1.5",
        "", " ", "not-an-address", "256.1.1.1", "1.2.3", "::", "::1",
        "2002::1", "3fff::1", "64:ff9b:1::1", "::ffff:0:0",
    ):
        yield from add(address)


def addresses_section():
    rows = []
    for address in address_candidates():
        rows.append({"address": address, "public": downloader._is_public_address(address)})
    return rows


def fake_getaddrinfo(entries):
    """A deterministic stand-in for socket.getaddrinfo.

    The patch sits below `_resolve_host` so the real wrapper still decides how a
    lookup failure is reported.
    """

    def getaddrinfo(hostname, port, *args, **kwargs):
        value = entries.get(hostname)
        if value is None:
            raise OSError("no dns")
        return [(socket.AF_INET, socket.SOCK_STREAM, 6, "", (address, port or 443)) for address in value]

    return getaddrinfo


VALIDATE_CASES = [
    ("https://cdn.example.com/v.mp4", ["93.184.216.34"]),
    ("https://cdn.example.com/a.mp4?x=1#frag", ["93.184.216.34"]),
    ("http://cdn.example.com/a.mp4", ["93.184.216.34"]),
    ("https://cdn.example.com:8443/a.mp4", ["93.184.216.34"]),
    ("https://cdn.example.com.:8443/a.mp4", ["93.184.216.34"]),
    ("https://CDN.Example.COM/A.MP4", ["93.184.216.34"]),
    ("https://cdn.example.com/v.mp4?", ["93.184.216.34"]),
    ("https://cdn.example.com/v.mp4#", ["93.184.216.34"]),
    ("https://cdn.example.com/v.mp4?#", ["93.184.216.34"]),
    ("https://[2606:4700::1111]/v.mp4", ["2606:4700::1111"]),
    ("https://cdn.example.com/v.mp4", ["93.184.216.34", "10.1.2.3"]),
    ("https://cdn.example.com/v.mp4", ["10.1.2.3"]),
    ("https://cdn.example.com/v.mp4", []),
    ("file:///etc/passwd", ["93.184.216.34"]),
    ("ftp://example.com/a.mp4", ["93.184.216.34"]),
    ("https://user:secret@cdn.example.com/a.mp4", ["93.184.216.34"]),
    ("https://", ["93.184.216.34"]),
    ("example.com/a.mp4", ["93.184.216.34"]),
    ("javascript:alert(1)", ["93.184.216.34"]),
    ("http://localhost/a.mp4", ["127.0.0.1"]),
    ("http://LOCALHOST./a.mp4", ["127.0.0.1"]),
    ("http://host.local/a.mp4", ["127.0.0.1"]),
    ("http://printer.internal/a.mp4", ["127.0.0.1"]),
    ("http://127.0.0.1/a.mp4", ["127.0.0.1"]),
    ("http://[::1]/a.mp4", ["::1"]),
    ("http://10.0.0.1/a.mp4", ["10.0.0.1"]),
    ("http://169.254.169.254/latest/meta-data/", ["169.254.169.254"]),
    ("http://2130706433/a.mp4", ["127.0.0.1"]),
    ("https://example.com:0/a.mp4", ["93.184.216.34"]),
    ("https://example.com:65535/a.mp4", ["93.184.216.34"]),
    ("https://example.com:65536/a.mp4", ["93.184.216.34"]),
    ("https://example.com:99999/a.mp4", ["93.184.216.34"]),
    ("https://example.com:abc/a.mp4", ["93.184.216.34"]),
    ("https://no-such-host.invalid/a.mp4", None),
    ("https://cdn.example.com/%2e%2e/a.mp4", ["93.184.216.34"]),
    ("https://cdn.example.com/a b.mp4", ["93.184.216.34"]),
    ("HTTPS://cdn.example.com/a.mp4", ["93.184.216.34"]),
    ("  https://cdn.example.com/a.mp4  ", ["93.184.216.34"]),
    ("https://cdn.example.com/a\n.mp4", ["93.184.216.34"]),
    ("https://cdn.example.com/a\t.mp4", ["93.184.216.34"]),
    ("https://cdn.example.com/v.mp4?a=1&b=2", ["93.184.216.34"]),
    ("https://cdn.example.com/v.mp4#a#b", ["93.184.216.34"]),
    ("https://cdn.example.com/v.mp4?x=%20", ["93.184.216.34"]),
    ("https://user@cdn.example.com/a.mp4", ["93.184.216.34"]),
    ("https://cdn.example.com:443@evil.example/a.mp4", ["93.184.216.34"]),
    ("https://cdn.example.com./a.mp4", ["93.184.216.34"]),
    ("https://.example.com/a.mp4", ["93.184.216.34"]),
]


@contextlib.contextmanager
def resolving(entries):
    original = downloader.socket.getaddrinfo
    downloader.socket.getaddrinfo = fake_getaddrinfo(entries)
    try:
        yield
    finally:
        downloader.socket.getaddrinfo = original


def validate_section():
    rows = []
    for url, addresses in VALIDATE_CASES:
        entries = {} if addresses is None else {hostname_of(url): addresses}
        with resolving(entries):
            result = outcome(lambda: downloader._validate_public_url(url))
        rows.append({"url": url, "addresses": addresses, "outcome": result})
    return rows


def hostname_of(url):
    try:
        return (downloader.urllib.parse.urlsplit(url).hostname or "").rstrip(".").lower()
    except ValueError:
        return ""


LOCATION_CASES = [
    ("https://cdn.example.com/a.mp4", "/b.mp4"),
    ("https://cdn.example.com/dir/a.mp4", "b.mp4"),
    ("https://cdn.example.com/dir/a.mp4", "../b.mp4"),
    ("https://cdn.example.com/a.mp4", "https://other.example.com/b.mp4"),
    ("https://cdn.example.com/a.mp4", "//other.example.com/b.mp4"),
    ("https://cdn.example.com/a.mp4", "http://127.0.0.1/b.mp4"),
    ("https://cdn.example.com/a.mp4", ""),
    ("https://cdn.example.com/a.mp4", None),
    ("https://cdn.example.com/a.mp4", "   "),
    ("https://cdn.example.com/a.mp4", "ftp://other.example.com/b.mp4"),
    ("https://cdn.example.com/a.mp4", "http://localhost/b.mp4"),
    ("https://cdn.example.com/a.mp4", "http://169.254.169.254/latest/meta-data/"),
    ("https://cdn.example.com/dir/a.mp4", "./b.mp4"),
    ("https://cdn.example.com/dir/a.mp4", "../../../b.mp4"),
    ("https://cdn.example.com/a.mp4?x=1", "?y=2"),
    ("https://cdn.example.com/a.mp4?x=1", "#frag"),
    ("https://cdn.example.com/a.mp4", "HTTPS://other.example.com/b.mp4"),
    ("https://cdn.example.com:8443/a.mp4", "/b.mp4"),
]

# The hosts the redirect cases may resolve; anything else fails to look up, which
# Python reported as "cannot reach".
LOCATION_ENTRIES = {
    "cdn.example.com": ["93.184.216.34"],
    "other.example.com": ["93.184.216.34"],
    "localhost": ["127.0.0.1"],
    "127.0.0.1": ["127.0.0.1"],
    "169.254.169.254": ["169.254.169.254"],
}


def location_section():
    rows = []
    with resolving(LOCATION_ENTRIES):
        for current, location in LOCATION_CASES:
            headers = {"Location": location} if location is not None else {}
            rows.append({
                "current": current,
                "location": location,
                "outcome": outcome(lambda: downloader._location_target(current, headers)),
            })
    return rows


YOUTUBE_URLS = [
    "https://www.youtube.com/playlist?list=PL123",
    "https://music.youtube.com/watch?v=abcdefghijk&list=PL123",
    "https://youtu.be/abcdefghijk?list=PL123",
    "https://youtu.be/abcdefghijk?list=PL123&t=10",
    "https://www.youtube.com/watch?v=abcdefghijk&list=PL123&index=2",
    "https://www.youtube.com/watch?v=short&list=PL123",
    "https://www.youtube.com/watch?v=abcdefghijk",
    "https://example.com/playlist?list=PL123",
    "https://youtube.com.evil.example/playlist?list=PL123",
    "https://www.youtube.com/playlist",
    "https://www.youtube.com/playlist?list=",
    "https://youtube-nocookie.com/embed/abcdefghijk?list=PL123",
    "https://youtu.be/?list=PL123",
    "not a url",
    "",
]


def youtube_section():
    rows = []
    for url in YOUTUBE_URLS:
        rows.append({
            "url": url,
            "playlist": downloader.is_youtube_playlist_url(url),
            "single": downloader.youtube_single_video_url(url),
            "thumbnail": downloader.youtube_thumbnail_url(url, "abcdefghijk"),
        })
    return rows


THUMBNAIL_CASES = [
    ("https://i.ytimg.com/vi/abcdefghijk/hqdefault.jpg", "abcdefghijk"),
    ("https://ytimg.com/vi/abcdefghijk/hqdefault.jpg", "abcdefghijk"),
    ("https://i9.ytimg.com/vi/abcdefghijk/maxres.jpg", "abcdefghijk"),
    ("https://lh3.ggpht.com/abc", "abcdefghijk"),
    ("http://i.ytimg.com/vi/abcdefghijk/hqdefault.jpg", "abcdefghijk"),
    ("https://i.ytimg.com:8443/vi/abcdefghijk/hqdefault.jpg", "abcdefghijk"),
    ("https://user:pw@i.ytimg.com/vi/abcdefghijk/hqdefault.jpg", "abcdefghijk"),
    ("https://evil.example.com/vi/abcdefghijk/hqdefault.jpg", "abcdefghijk"),
    ("https://i.ytimg.com.evil.example/vi/abcdefghijk/hqdefault.jpg", "abcdefghijk"),
    ("http://169.254.169.254/latest/meta-data/", "abcdefghijk"),
    ("", "abcdefghijk"),
    (None, "abcdefghijk"),
    ("https://i.ytimg.com/vi/abcdefghijk/hqdefault.jpg", ""),
]


def thumbnail_section():
    rows = []
    for value, video_id in THUMBNAIL_CASES:
        rows.append({
            "value": value,
            "video_id": video_id,
            "outcome": outcome(lambda: downloader.youtube_thumbnail_url(value, video_id)),
        })
    return rows


LIMIT_CASES = [
    (10_000_000, 600_000, {"duration": 10, "filesize": 1_000}),
    (10_000_000, 600_000, {"duration": 601, "filesize": 1_000}),
    (10_000_000, 600_000, {"duration": 600, "filesize": 1_000}),
    (10_000_000, None, {"duration": 99_999, "filesize": 1_000}),
    (1_000, None, {"filesize": 1_001}),
    (1_000, None, {"filesize": 1_000}),
    (1_000, None, {"filesize_approx": 2_000}),
    (1_000, None, {"filesize": 0, "filesize_approx": 2_000}),
    (1_000, None, {"duration": "not a number", "filesize": "3_000"}),
    (1_000, None, {}),
    (0, 0, {"duration": 99_999, "filesize": 10**12}),
    (1_000, None, {"duration": -5, "filesize": -5}),
    (1_000, 1_000, {"duration": 1.0005, "filesize": 1}),
]


def limits_section():
    rows = []
    for max_bytes, max_duration_ms, info in LIMIT_CASES:
        check = downloader._limit_filter(max_bytes, max_duration_ms)
        rows.append({
            "max_bytes": max_bytes,
            "max_duration_ms": max_duration_ms,
            "info": info,
            "outcome": outcome(lambda: check(info)),
        })
    return rows


def build():
    return {
        "downloader": {
            "constants": {
                "video_extensions": sorted(downloader.VIDEO_EXTENSIONS),
                "redirect_statuses": sorted(downloader.REDIRECT_STATUSES),
                "max_redirects": downloader.MAX_REDIRECTS,
                "user_agent": downloader.USER_AGENT,
                "blocked_message": downloader.BLOCKED_MESSAGE,
                "size_limit_message": downloader.SIZE_LIMIT_MESSAGE,
                "duration_limit_message": downloader.DURATION_LIMIT_MESSAGE,
            },
            "addresses": addresses_section(),
            "validate": validate_section(),
            "location": location_section(),
            "youtube": youtube_section(),
            "thumbnails": thumbnail_section(),
            "limits": limits_section(),
        }
    }


def render(payload):
    return json.dumps(payload, ensure_ascii=False, indent=2, sort_keys=True) + "\n"


def main(argv):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="fail instead of writing when stale")
    args = parser.parse_args(argv)
    text = render(build())
    if args.check:
        if not OUTPUT.exists() or OUTPUT.read_text(encoding="utf-8") != text:
            print(f"stale: {OUTPUT.relative_to(ROOT)}")
            return 1
        print(f"fixtures current: {OUTPUT.relative_to(ROOT)}")
        return 0
    OUTPUT.parent.mkdir(parents=True, exist_ok=True)
    OUTPUT.write_text(text, encoding="utf-8")
    print(f"wrote {OUTPUT.relative_to(ROOT)}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
