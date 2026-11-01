#!/usr/bin/env python3
"""Export the Python read layer's answers for a fixed fixture database.

The Go port is checked by building the *same* database from this script and
comparing every read against the JSON printed here. Without that comparison the
port is only "plausible"; with it, a changed default, a changed ordering or a
dropped column shows up as a diff instead of as a bug reported by a user.

    python scripts/export_store_reads.py            # print the baseline
    python scripts/export_store_reads.py --db FILE  # keep the database behind it

The fixture is written with fixed ids and timestamps so the two runs cannot
disagree about anything except the code under test.
"""

from __future__ import annotations

import argparse
import json
import os
import shutil
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT))

OWNER = "owner-a"
OTHER_OWNER = "owner-b"
STAMP = "2024-05-01T10:00:00.000000+00:00"

FOLDERS = [
    ("folder-alpha", "Alpha", 0, OWNER),
    ("folder-beta", "beta", 0, OWNER),
    ("folder-gamma", "Gamma archived", 1, OWNER),
    ("folder-delta", "Delta Other", 0, OTHER_OWNER),
]

# (id, folder_id, title, translated_title, filename, favorite, last_played_ms,
#  created_at, media_key, media_size_bytes, duration_ms, owner, settings_json,
#  tags_json, language_mode, language_ids_json, detected_language,
#  folder_position, current_subtitle_revision)
VIDEOS = [
    (
        "video-1", "folder-alpha", "Alpha one", "", "alpha1.mp4", 1, 500,
        STAMP, "media/alpha1.mp4", 1000, 60000, OWNER,
        "{}", '["Intro", "demo"]', "auto", "[]", "",
        0, 3,
    ),
    (
        "video-2", "folder-alpha", "Alpha two", "第二支", "alpha2.mp4", 0, 900,
        "2024-05-02T10:00:00.000000+00:00", "", 0, 90000, OWNER,
        json.dumps(
            {
                "font_size": 99,
                "font_color": "#ABCDEF",
                "position": "top",
                "caption_mode": "translated",
                "tags": "ignored",
            }
        ),
        '["Intro"]', "fixed", '["ja"]', "ja",
        1, 0,
    ),
    (
        "video-3", "folder-alpha", "Alpha_under %pct", "", None, 0, 100,
        "2024-05-03T10:00:00.000000+00:00", "media/alpha3.mp4", 3000, 30000, OWNER,
        '{"caption_language_override": "original", "position": "middle"}',
        "[]", "candidates", '["en", "ja", "en"]', "fr",
        2, 7,
    ),
    (
        "video-4", "folder-beta", "Beta one", "", "beta1.m4a", 1, 2000,
        "2024-04-01T10:00:00.000000+00:00", "", 0, 15000, OWNER,
        json.dumps({"caption_alignment": 9, "outline_width": 99, "border_style": "weird"}),
        '["demo", "Deep Dive"]', "auto", "[]", "",
        0, 0,
    ),
    (
        "video-5", "folder-gamma", "Gamma one", "", "gamma1.mp4", 0, 0,
        "2024-03-01T10:00:00.000000+00:00", "media/gamma1.mp4", 42, 5000, OWNER,
        "{}", '["archive"]', "auto", "[]", "",
        0, 1,
    ),
    (
        "video-6", None, "Loose one", "", "loose.mp4", 1, 100,
        "2024-06-01T10:00:00.000000+00:00", "media/loose.mp4", 7, 1000, OWNER,
        '{"font_family": "Noto, Sans", "style_name": "My \\\\ Style"}',
        '["Intro", "intro", "  spaced   tag  "]', "fixed", '["en"]', "en",
        0, 0,
    ),
    (
        "video-7", "folder-delta", "Foreign", "", "foreign.mp4", 0, 0,
        STAMP, "", 0, 0, OTHER_OWNER,
        "{}", "[]", "auto", "[]", "",
        0, 0,
    ),
]

# Both tables use INTEGER PRIMARY KEY AUTOINCREMENT, so the ids are fixed
# integers rather than the uuid strings the other tables use.
SEGMENTS = [
    (1, "video-1", 0, 0, 1000, "第一段", "first", "[]"),
    (2, "video-1", 1, 1000, 2000, "第二段", "second",
     json.dumps([{"text": "第二", "start_ms": 1000, "end_ms": 1500}])),
    (3, "video-2", 0, 0, 500, "だけ", "", "not json"),
]

CUES = [
    (1, "video-1", 0, 0, 1000, "first cue", '["1"]', "[]"),
    (2, "video-1", 1, 1000, 2000, "second cue", "[]",
     json.dumps([{"segment_id": "2", "start": 0, "end": 4}])),
]


DEFAULT_DB = Path(__file__).resolve().parent.parent / "data" / "vidora.sqlite3"


def discard_stray_database() -> None:
    """Delete an empty DB left behind by importing ``vidora.store`` too early.

    ``vidora.store`` binds ``DB_PATH`` at import time. Importing it before the
    fixture exists silently creates an empty file at the repository's default
    data directory, and every test that probes ``admin._available()`` then fails
    with a missing-key error. Cheap insurance against that footgun.
    """
    if DEFAULT_DB.exists() and DEFAULT_DB.stat().st_size == 0:
        DEFAULT_DB.unlink()


def build(directory: Path) -> Path:
    """Create the fixture database under ``directory`` and return the path."""
    os.environ["VIDORA_DATA_DIR"] = str(directory)
    from vidora import database, migrations

    path = directory / "vidora.sqlite3"
    connection = database.connect(path, isolation_level=None)
    try:
        connection.row_factory = database.sqlite3.Row
        connection.execute("PRAGMA foreign_keys = ON")
        migrations.upgrade(connection, directory / "backups", "local")
        for folder_id, name, archived, owner in FOLDERS:
            connection.execute(
                "INSERT INTO folders(id, name, created_at, owner, updated_at, archived) "
                "VALUES (?, ?, ?, ?, ?, ?)",
                (folder_id, name, STAMP, owner, STAMP, archived),
            )
        for video in VIDEOS:
            connection.execute(
                "INSERT INTO videos(id, folder_id, title, translated_title, filename, favorite, "
                "last_played_ms, created_at, media_key, media_size_bytes, duration_ms, owner, "
                "settings_json, tags_json, language_mode, language_ids_json, detected_language, "
                "folder_position, current_subtitle_revision) "
                "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
                video,
            )
        for segment in SEGMENTS:
            connection.execute(
                "INSERT INTO transcript_segments(id, video_id, ordinal, start_ms, end_ms, "
                "source_text, translated_text, word_timings_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
                segment,
            )
        for cue in CUES:
            connection.execute(
                "INSERT INTO translation_cues(id, video_id, ordinal, start_ms, end_ms, text, "
                "source_segment_ids_json, source_word_ranges_json) "
                "VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
                cue,
            )
        connection.commit()
    finally:
        connection.close()
    return path


def collect() -> dict:
    """Read everything through vidora.store, exactly as the handlers do."""
    from vidora import store

    def videos(**kwargs):
        return [video["id"] for video in store.list_videos(**kwargs)]

    def counts(**kwargs):
        return store.count_videos(**kwargs)

    result = {
        "folders": {
            "all": store.list_folders(),
            "active": store.list_folders(archived=False),
            "archived": store.list_folders(archived=True),
            "owned": store.list_folders(owner=OWNER),
            "detail": store.get_folder("folder-alpha"),
            "detail_missing": store.get_folder("folder-missing"),
            "detail_foreign": store.get_folder("folder-delta", owner=OWNER),
        },
        "videos": {
            "scoped_folder": videos(folder_id="folder-alpha"),
            "scoped_folder_archived": videos(folder_id="folder-gamma"),
            "unscoped": videos(),
            "owned": videos(owner=OWNER),
            "other_owner": videos(owner=OTHER_OWNER),
            "archived": videos(archived=True),
            "active": videos(archived=False),
            "search": videos(search="alpha"),
            "search_space": videos(search="  alpha   one  "),
            "search_translated": videos(search="第二"),
            "search_filename": videos(search="beta1"),
            "search_wildcard": videos(search="%pct"),
            "search_underscore": videos(search="alpha_"),
            "tags_and": videos(tags=["intro", "demo"]),
            "tags_and_missing": videos(tags=["intro", "archive"]),
            "tags_or": videos(tags=["intro", "archive"], tag_mode="or"),
            "tags_dedupe": videos(tags=["  INTRO ", "intro"]),
            "limited": videos(limit=2),
            "limited_floor": videos(limit=0),
            "offset": videos(limit=2, offset=2),
            "combined": videos(folder_id="folder-alpha", search="alpha", tags=["intro"]),
        },
        "counts": {
            "unscoped": counts(),
            "owned": counts(owner=OWNER),
            "archived": counts(archived=True),
            "folder": counts(folder_id="folder-alpha"),
            "search": counts(search="alpha"),
            "tags_and": counts(tags=["intro", "demo"]),
            "tags_or": counts(tags=["intro", "archive"], tag_mode="or"),
        },
        "detail": {row[0]: store.get_video(row[0]) for row in VIDEOS},
        "detail_foreign": store.get_video("video-7", owner=OWNER),
        "segments": {video[0]: store.list_segments(video[0]) for video in VIDEOS},
        "cues": {video[0]: store.list_translation_cues(video[0]) for video in VIDEOS},
        "segments_foreign": store.list_segments("video-7", owner=OWNER),
        "revisions": {video[0]: store.subtitle_revision(video[0]) for video in VIDEOS},
        "revision_foreign": store.subtitle_revision("video-7", owner=OWNER),
    }
    return result


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--db", type=Path, default=None,
                        help="keep the fixture database at this path")
    parser.add_argument("--check", action="store_true",
                        help="unused; accepted so the exporters share an interface")
    options = parser.parse_args()

    directory = Path(tempfile.mkdtemp(prefix="vidora-store-reads-"))
    try:
        build(directory)
        payload = collect()
    finally:
        if options.db is not None:
            options.db.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(directory / "vidora.sqlite3", options.db)
        shutil.rmtree(directory, ignore_errors=True)
        discard_stray_database()

    json.dump(payload, sys.stdout, ensure_ascii=False, indent=2, sort_keys=True)
    sys.stdout.write("\n")
    return 0


if __name__ == "__main__":
    # The fixture is throwaway; the real key is only needed to read a real
    # database. Tests export their own key so both sides use the same one.
    os.environ.setdefault("VIDORA_DATABASE_KEY", "a1" * 32)
    raise SystemExit(main())
