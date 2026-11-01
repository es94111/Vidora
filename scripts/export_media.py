"""Baseline for the Go port of the media layer (PR-09).

Emits one JSON document describing how Python serves media: the content types it
guesses for a filename, the cache identities the derived-media stores derive, the
range responses the HTTP handler produces, and the upload-session rules.

The Go golden tests replay the same inputs through internal/media, so a
divergence in range handling, cache identity or upload accounting fails before
it can reach a viewer.

    PATH=/opt/homebrew/bin:$PATH .venv/bin/python scripts/export_media.py
"""
import json
import os
import sys
import tempfile

os.environ.setdefault("VIDORA_DATA_DIR", tempfile.mkdtemp(prefix="vidora-media-export-"))
os.environ.setdefault("VIDORA_DATABASE_KEY", "0" * 63 + "1")

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)

from unittest import mock  # noqa: E402

from vidora import storage, storyboards, streaming, uploads  # noqa: E402

NOW = 1700000000

CONTENT_TYPE_CASES = [
    "clip.mp4", "clip.webm", "clip.m4a", "clip.MP4", "clip.ass", "clip.srt", "clip.vtt",
    "clip.mkv", "clip.mov", "clip.mp3", "clip.wav", "clip.flac", "clip.ogg", "clip.opus",
    "clip.aac", "clip.m4v", "clip.mpg", "clip.mpeg", "clip.avi", "clip.ts", "clip.webp",
    "clip.jpg", "clip.jpeg", "clip.png", "clip.gif", "clip.gifv", "clip.avif", "clip.svg",
    "clip.json", "clip.txt", "clip.pdf", "clip.zip", "clip.srt.bak", "clip", "clip.",
    "clip.M4A", "clip.ASS", "trailer.final.mp4",
]

RANGE_HEADERS = [
    ("whole", None),
    ("first_bytes", "bytes=0-3"),
    ("middle", "bytes=2-6"),
    ("single", "bytes=5-5"),
    ("suffix", "bytes=-4"),
    ("suffix_too_long", "bytes=-99"),
    ("open_ended", "bytes=5-"),
    ("clamped_end", "bytes=0-9999"),
    ("start_beyond_size", "bytes=10-"),
    ("start_equals_size", "bytes=9-"),
    ("reversed", "bytes=6-2"),
    ("empty_suffix", "bytes=-0"),
    ("two_ranges", "bytes=0-1,3-4"),
    ("no_dash", "bytes=5"),
    ("wrong_unit", "items=0-3"),
    ("not_a_range", "nonsense"),
    ("blank", ""),
]

RANGE_SUBSET = (
    "Content-Type", "Content-Range", "Content-Length", "Accept-Ranges",
    "Content-Disposition", "Cache-Control",
)

UPLOAD_ID_CASES = [
    "a" * 16, "a" * 64, "a" * 15, "a" * 65, "short", "", "a" * 15 + "!",
    "A-Z_09" * 3, "a" * 63 + "/",
]


def constants():
    return {
        "playback_profile": streaming.PROFILE,
        "playback_mime_type": streaming.WEBM_TYPE,
        "playback_retry_seconds": streaming.RETRY_SECONDS,
        "playback_cache_bytes": streaming.CACHE_BYTES,
        "playback_cache_seconds": streaming.CACHE_SECONDS,
        "storyboard_profile": storyboards.PROFILE,
        "storyboard_columns": storyboards.COLS,
        "storyboard_rows": storyboards.ROWS,
        "storyboard_frames": storyboards.FRAMES,
        "storyboard_tile_width": storyboards.TILE_WIDTH,
        "storyboard_tile_height": storyboards.TILE_HEIGHT,
        "storyboard_retry_seconds": storyboards.RETRY_SECONDS,
        "storyboard_cache_bytes": storyboards.CACHE_BYTES,
        "storyboard_cache_seconds": storyboards.CACHE_SECONDS,
        "storyboard_jpeg_header": storyboards.JPEG_HEADER.hex(),
        "upload_session_pattern": uploads.SESSION_ID.pattern,
        "upload_default_chunk_bytes": uploads.DEFAULT_CHUNK_BYTES,
        "upload_min_chunk_bytes": uploads.MIN_CHUNK_BYTES,
        "upload_max_chunk_bytes": uploads.MAX_CHUNK_BYTES,
        "upload_default_ttl_seconds": uploads.DEFAULT_TTL_SECONDS,
        "upload_max_sessions": uploads.MAX_SESSIONS,
        "upload_max_owner_sessions": uploads.MAX_OWNER_SESSIONS,
        "upload_max_total_bytes": uploads.MAX_TOTAL_BYTES,
        "upload_disk_reserve_bytes": uploads.DISK_RESERVE_BYTES,
        "upload_read_bytes": uploads.READ_BYTES,
    }


def content_types():
    return [
        {"filename": name, "type": storage.content_type_for(name)}
        for name in CONTENT_TYPE_CASES
    ]


class FakeStorage:
    """Stand-in that only carries the namespace attributes the caches read."""

    def __init__(self, root=None, bucket=None):
        self.root = root
        self.bucket = bucket


def derived():
    """Cache identities for a fixed namespace, key and revision."""
    cases = []
    local = FakeStorage(root="/srv/vidora/media")
    remote = FakeStorage(bucket="vidora-media")
    with tempfile.TemporaryDirectory() as directory:
        for name, backend in (("local", local), ("s3", remote)):
            for cache, profile in (
                (streaming.PlaybackCache(backend, os.path.join(directory, name + "-playback")), streaming.PROFILE),
                (storyboards.StoryboardCache(backend, os.path.join(directory, name + "-storyboard")), storyboards.PROFILE),
            ):
                try:
                    for key, revision in (
                        ("video-1/abc.mp4", 0),
                        ("video-1/abc.mp4", 3),
                        ("video-2/def.webm", 1),
                    ):
                        cases.append({
                            "profile": profile,
                            "namespace": cache.namespace,
                            "key": key,
                            "revision": revision,
                            "source_id": cache.source_id(key, revision),
                        })
                finally:
                    cache.close()
    return cases


def ranges():
    """Range responses from the real handler, over a real loopback socket."""
    from tests.test_streaming import PlaybackRouteTests

    payload = b"0123456789"
    case = PlaybackRouteTests(methodName="runTest")
    case.setUp()
    cases = []
    try:
        video = case.video
        case.storage.objects[video["media_key"]] = payload
        # The seeded video id is a fresh UUID each run, so the exported path is
        # normalised while the request uses the real one.
        paths = [
            ("media", f"/media/{video['id']}", "/media/video-1"),
            ("download", f"/api/videos/{video['id']}/download", "/api/videos/video-1/download"),
        ]
        for label, request_path, exported_path in paths:
            for name, header in RANGE_HEADERS:
                extra = {} if header is None else {"Range": header}
                status, headers, body = case.http("GET", request_path, cookie=case.cookie, headers=extra)
                cases.append({
                    "name": f"{label}:{name}",
                    "path": exported_path,
                    "method": "GET",
                    "range": header,
                    "status": status,
                    "headers": {key: headers[key] for key in RANGE_SUBSET if key in headers},
                    "body": body.decode("latin-1"),
                })
        status, headers, body = case.http("HEAD", f"/media/{video['id']}", cookie=case.cookie)
        cases.append({
            "name": "media:head",
            "path": "/media/video-1",
            "method": "HEAD",
            "range": None,
            "status": status,
            "headers": {key: headers[key] for key in RANGE_SUBSET if key in headers},
            "body": body.decode("latin-1"),
        })
        # A video row whose object is gone is a server fault, not a 404.
        missing = "/media/does-not-exist"
        status, headers, body = case.http("GET", missing, cookie=case.cookie)
        cases.append({
            "name": "media:unknown_video",
            "path": missing,
            "method": "GET",
            "range": None,
            "status": status,
            "headers": {key: headers[key] for key in RANGE_SUBSET if key in headers},
            "body": body.decode("latin-1", "replace"),
        })
    finally:
        case.doCleanups()
    return cases


def upload_cases():
    """Upload session rules, driven directly with a frozen clock."""
    directory = tempfile.mkdtemp(prefix="vidora-upload-export-")
    cases = {}
    huge = 1 << 50
    clock = mock.patch.object(uploads.time, "time", return_value=NOW)
    disk = mock.patch.object(uploads.shutil, "disk_usage", return_value=mock.Mock(free=huge))
    clock.start()
    disk.start()
    try:
        def attempt(name, video_id="video-1", owner="owner-1", size=1024, filename="clip.mp4", reset=True):
            if reset:
                uploads.reset()
            try:
                session = uploads.create(video_id, owner, filename, "video/mp4", size, directory)
            except uploads.UploadError as error:
                return {"name": name, "status": error.status, "message": str(error)}
            return {
                "name": name,
                "status": 0,
                "message": "",
                "payload": {key: value for key, value in session.payload().items() if key != "upload_id"},
                "upload_id_length": len(session.id),
            }

        cases["empty"] = attempt("empty", size=0)
        cases["first"] = attempt("first", size=4096, filename="my clip.mp4")

        uploads.reset()
        first = uploads.create("video-1", "owner-1", "clip.mp4", "video/mp4", 1024, directory)
        first_path = first.path
        second = uploads.create("video-1", "owner-1", "clip.mp4", "video/mp4", 1024, directory)
        cases["replace"] = {
            "name": "replace",
            "replaced_temp_removed": not os.path.exists(first_path),
            "new_id": second.id != first.id,
            "active_sessions": len(uploads._sessions),
        }

        uploads.reset()
        uploads.create("video-1", "owner-1", "a.mp4", "video/mp4", 1, directory)
        uploads.create("video-2", "owner-1", "b.mp4", "video/mp4", 1, directory)
        cases["owner_cap"] = attempt("owner_cap", video_id="video-3", owner="owner-1", reset=False)

        uploads.reset()
        for index in range(uploads.MAX_SESSIONS):
            uploads.create(f"video-{index}", f"owner-{index}", "a.mp4", "video/mp4", 1, directory)
        cases["global_cap"] = attempt("global_cap", video_id="overflow", owner="overflow", reset=False)

        uploads.reset()
        uploads.create("video-1", "owner-1", "a.mp4", "video/mp4", uploads.MAX_TOTAL_BYTES, directory)
        cases["total_bytes"] = attempt("total_bytes", video_id="video-2", owner="owner-2", size=1, reset=False)
    finally:
        clock.stop()
        disk.stop()
        uploads.reset()
    return [cases[name] for name in ("empty", "first", "replace", "owner_cap", "global_cap", "total_bytes")]


def upload_ids():
    return [
        {"value": value, "valid": uploads._valid_id(value)}
        for value in UPLOAD_ID_CASES
    ]


def build():
    return {
        "constants": constants(),
        "content_types": content_types(),
        "derived": derived(),
        "ranges": ranges(),
        "upload_ids": upload_ids(),
        "uploads": upload_cases(),
    }


FIXTURE = os.path.join(ROOT, "internal", "media", "testdata", "media.json")


def render():
    return json.dumps(build(), ensure_ascii=False, indent=1, sort_keys=True) + "\n"


def main(argv):
    from vidora import store

    store.initialize()
    document = render()
    if "--check" in argv:
        try:
            with open(FIXTURE, encoding="utf-8") as handle:
                current = handle.read()
        except OSError as error:
            print(f"missing fixture: {error}", file=sys.stderr)
            return 1
        if current != document:
            print(f"{FIXTURE} is stale; rerun scripts/export_media.py", file=sys.stderr)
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
