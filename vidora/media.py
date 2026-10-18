import os
from pathlib import Path

from . import backups, store


class VideoMissingError(LookupError):
    pass


def _discard(storage, key):
    try:
        storage.delete(key)
    except Exception as error:
        print(f"Unable to remove media object {key}: {error}")


@backups.mutation_guard()
def switch_media(storage, video_id, source_path, filename, media_type, values=None):
    """Save a new media file for a video and switch the record over to it.

    Storage backends consume the source file when saving, so its size is read
    first. The old object is only removed once the record points at the new one,
    and the new object is removed again if the record could not be switched.
    """
    source = Path(source_path)
    size = source.stat().st_size
    key = f"{video_id}/{os.urandom(8).hex()}{Path(filename).suffix.lower()}"
    saved_key = storage.save(key, str(source), media_type)
    try:
        updated, old_key = store.replace_media(video_id, filename, saved_key, media_type)
        if updated is None:
            raise VideoMissingError("無法建立影片資料。")
    except Exception:
        _discard(storage, saved_key)
        raise
    if old_key and old_key != saved_key:
        _discard(storage, old_key)
    return store.update_video(video_id, {**(values or {}), "media_size_bytes": size})
