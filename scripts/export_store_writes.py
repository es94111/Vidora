"""Export the Vidora write layer's observable effects as JSON.

The Go store has to be more than a lookalike: the same mutations must leave the
database in the same state. This script builds the deterministic fixture from
``export_store_reads``, applies a scripted sequence of writes through
``vidora.store``, and records an id-free snapshot after every step.

Snapshots are deliberately id-free — generated UUIDs differ between the two
implementations — so they compare names, ordering, revisions, versions and
counts instead. That is exactly the part of a write that a reader can observe.

Usage:
    python scripts/export_store_writes.py [--db fixtures.sqlite3] > writes.json
"""

from __future__ import annotations

import argparse
import json
import os
import shutil
import sys
import tempfile
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent
if str(REPO_ROOT) not in sys.path:
    sys.path.insert(0, str(REPO_ROOT))

KEY = "a1" * 32

sys.path.insert(0, str(Path(__file__).resolve().parent))

import export_store_reads  # noqa: E402

OWNER = export_store_reads.OWNER

# Imported lazily in main(): vidora.store reads its configuration at import time.
store = None


def snapshot() -> dict:
    """Describe the library without any generated identifiers."""
    folders = []
    for folder in store.list_folders():
        folders.append({
            "name": folder["name"],
            "archived": folder["archived"],
            "video_count": folder["video_count"],
            "playable_count": folder["playable_count"],
            "revision": folder["revision"],
            "titles": [video["title"] for video in
                   store.list_videos(folder_id=folder["id"], owner=OWNER)],
        })
    videos = []
    # Sorted by title: the unscoped list order depends on creation time, which
    # is the wall clock in both implementations. Folder order is asserted through
    # each folder's "titles" list and each video's "position" instead.
    for video in sorted(store.list_videos(limit=1000), key=lambda item: item["title"]):
        revision = store.subtitle_revision(video["id"])
        videos.append({
            "title": video["title"],
            "translated_title": video["translated_title"],
            "folder": video["folder_name"],
            "position": video["folder_position"],
            "archived": video["folder_archived"],
            "revision": revision,
            "filename": video["filename"],
            "media_type": video["media_type"],
            "source_version": video["current_source_version"],
            "has_media": video["has_media"],
            "favorite": video["favorite"],
            "tags": video["tags"],
            "caption_mode": video["settings"].get("caption_mode"),
            "caption_format": video["settings"].get("caption_format"),
            "font_size": video["settings"].get("font_size"),
            "caption_language_override": video["settings"].get("caption_language_override"),
            "segments": [
                [segment["ordinal"], segment["start_ms"], segment["end_ms"],
                 segment["source_text"], segment["translated_text"],
                 len(segment["word_timings"]), segment["speaker"]]
                for segment in store.list_segments(video["id"])
            ],
            "cues": [
                [cue["ordinal"], cue["start_ms"], cue["end_ms"], cue["text"],
                 len(cue["source_segment_ids"]), cue["source_word_ranges"]]
                for cue in store.list_translation_cues(video["id"])
            ],
            "versions": [
                [version["kind"], version["revision"], version["reason"],
                 version["segment_count"], version["translation_cue_count"]]
                for version in store.list_transcript_versions(video["id"])
            ],
            "reading_assets": [
                [asset["kind"], asset["version"], asset["status"], asset["source_revision"]]
                for asset in store.list_reading_asset_versions(video["id"])
            ],
        })
    return {
        "folders": folders,
        "videos": videos,
        "undos": [undo["video_count"] for undo in
                  store.list_move_undos(OWNER)],
    }


def video_id_by_title(title: str) -> str:
    for video in store.list_videos(limit=1000):
        if video["title"] == title:
            return video["id"]
    raise LookupError(title)


def folder_id_by_name(name: str) -> str:
    for folder in store.list_folders():
        if folder["name"] == name:
            return folder["id"]
    raise LookupError(name)


def steps() -> list[tuple[str, callable]]:
    """The mutation script both implementations replay, in order."""

    def create_folder():
        store.create_folder("  新  資料夾  ", OWNER)

    def rename_folder():
        store.update_folder(folder_id_by_name("新 資料夾"), {"name": "改名後"}, OWNER)

    def archive_folder():
        store.update_folder(folder_id_by_name("改名後"), {"archived": True}, OWNER)

    def unarchive_folder():
        store.update_folder(folder_id_by_name("改名後"), {"archived": False}, OWNER)

    def create_video():
        store.create_video("新影片", folder_id=folder_id_by_name("改名後"), owner=OWNER,
                           source_url="https://example.test/new", translated_title="新譯名")

    def move_one_video():
        store.move_videos([video_id_by_title("Alpha two")], folder_id_by_name("改名後"),
                          OWNER, include_undo=True)

    def reorder_folder():
        folder = folder_id_by_name("改名後")
        order = [video["id"] for video in
                 reversed(store.folder_order_snapshot(folder, OWNER)["videos"])]
        store.reorder_folder_videos(
            folder, order, OWNER, store.folder_order_snapshot(folder, OWNER)["revision"])

    def stale_reorder():
        folder = folder_id_by_name("改名後")
        order = [video["id"] for video in
                 reversed(store.folder_order_snapshot(folder, OWNER)["videos"])]
        store.reorder_folder_videos(folder, order, OWNER, 0)

    def move_again():
        store.move_videos([video_id_by_title("Alpha two")], folder_id_by_name("改名後"),
                          OWNER, include_undo=True)

    def undo_move():
        undo = store.list_move_undos(OWNER)[-1]
        store.undo_move(undo["id"], OWNER)

    def replace_segments():
        target = video_id_by_title("Alpha one")
        store.replace_segments(target, [
            {"start_ms": 0, "end_ms": 900, "source_text": "第一句", "translated_text": "First",
             "word_timings": [{"text": "第一", "start_ms": 0, "end_ms": 400},
                              {"text": "句", "start_ms": 200, "end_ms": 900},
                              {"text": "越界", "start_ms": 800, "end_ms": 4000}]},
            {"start_ms": 900, "end_ms": 1800, "source_text": "第二句"},
            {"start_ms": 1800, "end_ms": 2700, "source_text": "", "translated_text": ""},
        ])

    def update_settings():
        store.update_settings(video_id_by_title("Alpha one"), {
            "caption_mode": "original", "caption_format": "ass", "font_size": 999,
            "font_color": "<script>", "glossary": [{"source": " a ", "target": "b"}],
        })

    def update_video():
        target = video_id_by_title("Alpha one")
        store.update_video(target, {"title": "改名影片", "tags": [" Z ", "z", "a"]}, OWNER)

    def replace_media():
        store.replace_media(video_id_by_title("改名影片"), "renamed.mp4", "media/renamed.mp4",
                            "video/mp4")

    def delete_video():
        store.delete_video(video_id_by_title("Beta one"), OWNER)

    def archive_twice():
        store.update_folder(folder_id_by_name("改名後"), {"archived": True}, OWNER)
        store.delete_folder(folder_id_by_name("改名後"), OWNER)

    calls = [
        ("create-folder", create_folder),
        ("rename-folder", rename_folder),
        ("archive-folder", archive_folder),
        ("unarchive-folder", unarchive_folder),
        ("create-video", create_video),
        ("move-one-video", move_one_video),
        ("undo-move", undo_move),
        ("move-again", move_again),
        ("reorder-folder", reorder_folder),
        ("stale-reorder", stale_reorder),
        ("undo-after-reorder", undo_move),
        ("replace-segments", replace_segments),
        ("update-settings", update_settings),
        ("update-video", update_video),
        ("replace-media", replace_media),
        ("delete-video", delete_video),
        ("archive-and-delete-folder", archive_twice),
    ]
    return calls


def collect() -> dict:
    global store
    # Imported after the fixture exists: vidora.store binds its database path at
    # import time, so importing before build() would point at the real data dir.
    from vidora import store as imported

    store = imported
    payload = {"initial": snapshot(), "steps": []}
    for name, call in steps():
        error = None
        try:
            call()
        except store.LibraryConflict as exception:
            error = {"kind": "conflict", "message": str(exception)}
        except ValueError as exception:
            error = {"kind": "validation", "message": str(exception)}
        payload["steps"].append({"name": name, "error": error, "state": snapshot()})
    return payload


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--db", type=Path, default=None,
                        help="keep the finished (mutated) database at this path")
    parser.add_argument("--fixture", type=Path, default=None,
                        help="keep the pre-mutation fixture database at this path")
    options = parser.parse_args()

    directory = Path(tempfile.mkdtemp(prefix="vidora-store-writes-"))
    try:
        export_store_reads.build(directory)
        if options.fixture is not None:
            options.fixture.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(directory / "vidora.sqlite3", options.fixture)
        payload = collect()
    finally:
        if options.db is not None:
            options.db.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(directory / "vidora.sqlite3", options.db)
        shutil.rmtree(directory, ignore_errors=True)
        export_store_reads.discard_stray_database()

    json.dump(payload, sys.stdout, ensure_ascii=False, indent=2, sort_keys=True)
    sys.stdout.write("\n")
    return 0


if __name__ == "__main__":
    os.environ.setdefault("VIDORA_DATABASE_KEY", KEY)
    raise SystemExit(main())
