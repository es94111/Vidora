import concurrent.futures
import contextvars
import os
import re
import shutil
import subprocess
import tempfile
from pathlib import Path

from .ai import transcribe_audio


SILENCE_START = re.compile(r"silence_start:\s*([0-9.]+)")
SILENCE_END = re.compile(r"silence_end:\s*([0-9.]+)")
DEFAULT_CLIP_WORKERS = 4
DEFAULT_CLIP_SECONDS = 240
MIN_CLIP_SECONDS = 10
MAX_CLIP_SECONDS = 240
# A pause shorter than this is cheaper to send than to spend another request on.
BRIDGE_SECONDS = 1.5
MIN_SPEECH_SECONDS = 0.28


def _duration_seconds(path, fallback_ms=0):
    ffprobe = shutil.which("ffprobe")
    if ffprobe:
        result = subprocess.run(
            [ffprobe, "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", str(path)],
            capture_output=True,
            text=True,
            timeout=60,
            check=False,
        )
        if result.returncode == 0:
            try:
                return max(0.0, float(result.stdout.strip()))
            except ValueError:
                pass
    return max(1.0, int(fallback_ms) / 1000)


def _speech_ranges(path, duration):
    ffmpeg = shutil.which("ffmpeg")
    if not ffmpeg:
        raise RuntimeError("自動轉錄需要安裝 FFmpeg，並將 ffmpeg 與 ffprobe 加入 PATH。")
    process = subprocess.run(
        [ffmpeg, "-hide_banner", "-nostats", "-i", str(path), "-vn", "-af", "silencedetect=noise=-36dB:d=0.45", "-f", "null", "-"],
        capture_output=True,
        text=True,
        timeout=max(120, int(duration * 4)),
        check=False,
    )
    log = process.stderr or ""
    silence_ranges = []
    open_silence = None
    for line in log.splitlines():
        start_match = SILENCE_START.search(line)
        if start_match:
            open_silence = float(start_match.group(1))
        end_match = SILENCE_END.search(line)
        if end_match and open_silence is not None:
            end = float(end_match.group(1))
            if end > open_silence:
                silence_ranges.append((open_silence, end))
            open_silence = None
    if open_silence is not None:
        silence_ranges.append((open_silence, duration))
    if process.returncode and not silence_ranges:
        detail = log[-700:].strip()
        raise RuntimeError(f"FFmpeg 無法讀取影片音訊。{detail}")

    speech = []
    cursor = 0.0
    for silence_start, silence_end in silence_ranges:
        silence_start = min(duration, max(cursor, silence_start))
        silence_end = min(duration, max(silence_start, silence_end))
        if silence_start - cursor >= MIN_SPEECH_SECONDS:
            speech.append((cursor, silence_start))
        cursor = silence_end
    if duration - cursor >= MIN_SPEECH_SECONDS:
        speech.append((cursor, duration))

    return _clip_ranges(speech, _clip_seconds())


def _clip_ranges(speech, limit):
    """Group speech runs into provider requests of at most ``limit`` seconds.

    Long pauses are dropped, but short ones stay inside the clip: every extra
    boundary costs a whole provider round trip for only a second of audio.
    """
    grouped = []
    for start, end in speech:
        if grouped and start - grouped[-1][1] <= BRIDGE_SECONDS:
            grouped[-1][1] = max(grouped[-1][1], end)
        else:
            grouped.append([start, end])

    # Keep each API request small and carry the exact source offset forward.
    chunks = []
    for start, end in grouped:
        while end - start > limit:
            chunks.append((start, start + limit))
            start += limit
        if end - start >= MIN_SPEECH_SECONDS:
            chunks.append((start, end))
    return chunks


def _clip_seconds():
    """How much speech one provider request may carry.

    Longer clips mean fewer requests, which is most of a long transcription's
    wall time, but the request also has to stay inside the provider's upload and
    output limits, so this is capped and can be lowered for a strict service.
    """
    raw = os.environ.get("VIDORA_TRANSCRIPTION_CLIP_SECONDS", "").strip()
    try:
        requested = int(raw)
    except ValueError:
        requested = DEFAULT_CLIP_SECONDS
    return max(MIN_CLIP_SECONDS, min(requested, MAX_CLIP_SECONDS))


def _clip_workers(clip_count):
    """How many clips of one recording may be transcribed at once.

    Rate limits count parallel requests, so the default stays modest and
    ``VIDORA_TRANSCRIPTION_CONCURRENCY=1`` restores one clip at a time for a
    provider that rejects concurrency.
    """
    raw = os.environ.get("VIDORA_TRANSCRIPTION_CONCURRENCY", "").strip()
    try:
        requested = int(raw)
    except ValueError:
        requested = DEFAULT_CLIP_WORKERS
    return max(1, min(requested, max(1, clip_count)))


def _extract_clip(video_path, audio_path, start, end, ffmpeg):
    """Cut one speech range with an input-side seek.

    ``-ss`` before ``-i`` seeks through the container index; placing it after
    the input decodes and discards the whole recording again for every clip,
    which is what makes hour-long videos crawl.
    """
    result = subprocess.run(
        [
            ffmpeg, "-hide_banner", "-loglevel", "error", "-y",
            "-ss", f"{start:.3f}", "-i", str(video_path),
            "-t", f"{end - start:.3f}",
            "-vn", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", str(audio_path),
        ],
        capture_output=True,
        text=True,
        timeout=120,
        check=False,
    )
    if result.returncode:
        raise RuntimeError(f"FFmpeg 音訊切片失敗：{result.stderr[-500:]}")


def _transcribe_clip(video_path, temp_dir, index, start, end, language, ffmpeg):
    """Transcribe one speech range and place its timings on the video clock."""
    audio_path = Path(temp_dir) / f"speech-{index:05}.wav"
    _extract_clip(video_path, audio_path, start, end, ffmpeg)
    transcription = transcribe_audio(audio_path, language)
    detected = str(transcription.get("language") or "").strip().lower()
    clip_segments = transcription.get("segments") or []
    if not clip_segments and transcription.get("text", "").strip():
        clip_segments = [{"start": 0, "end": end - start, "text": transcription["text"]}]
    segments = []
    for item in clip_segments:
        text = str(item.get("text", "")).strip()
        if not text:
            continue
        clip_duration = end - start
        relative_start = min(clip_duration, max(0.0, float(item.get("start", 0))))
        relative_end = min(
            clip_duration,
            max(relative_start + 0.05, float(item.get("end", relative_start + 1))),
        )
        if relative_end <= relative_start:
            continue
        segment = {
            "start_ms": int((start + relative_start) * 1000),
            "end_ms": int((start + relative_end) * 1000),
            "source_text": text,
            "translated_text": "",
        }
        word_timings = item.get("words")
        if not word_timings and transcription.get("words"):
            word_timings = []
            for word in transcription["words"]:
                try:
                    word_start = float(word["start"])
                    word_end = float(word["end"])
                except (KeyError, TypeError, ValueError):
                    continue
                if word_start < relative_end and word_end > relative_start:
                    word_timings.append(word)
        normalized_words = []
        for word in word_timings or []:
            word_text = str(word.get("text") or "").strip()
            try:
                word_start = min(clip_duration, max(0.0, float(word["start"])))
                word_end = min(clip_duration, max(word_start, float(word["end"])))
            except (KeyError, TypeError, ValueError):
                continue
            if word_text and word_end > word_start:
                normalized_words.append({
                    "text": word_text,
                    "start_ms": int((start + word_start) * 1000),
                    "end_ms": int((start + word_end) * 1000),
                })
        if normalized_words:
            segment["word_timings"] = normalized_words
        segments.append(segment)
    return segments, detected


def transcribe_video(video_path, duration_ms=0, language="", candidates=None, on_progress=None):
    """Transcribe speech clips, several at a time for long recordings.

    ``language`` forces one provider language; ``candidates`` instead asks the
    provider to detect the language and reports what it detected, so the caller
    can verify it against the candidate list instead of assuming it was honoured.
    ``on_progress(done, total)`` is called once the clips are known and after
    every clip, so a long recording shows real movement instead of a frozen
    stage percentage. Returns ``(segments, detected_language)``.

    A one-hour conversation used to become hundreds of clips, one per pause;
    short pauses now stay inside a clip, so an hour is nearer thirty requests
    and the provider spends its time on speech instead of round trips. Each
    task runs on its own copy of the caller's context, keeping provider usage
    attributed to the owner and job while the clips overlap.
    """
    duration = _duration_seconds(video_path, duration_ms)
    ranges = _speech_ranges(video_path, duration)
    if not ranges:
        return [], ""
    if on_progress:
        on_progress(0, len(ranges))
    ffmpeg = shutil.which("ffmpeg")
    clip_language = language if not candidates else ""
    workers = _clip_workers(len(ranges))
    results = {}
    with tempfile.TemporaryDirectory(prefix="vidora-speech-") as temp_dir:
        with concurrent.futures.ThreadPoolExecutor(
            max_workers=workers, thread_name_prefix="vidora-speech",
        ) as executor:
            futures = {}
            for index, (start, end) in enumerate(ranges):
                task = contextvars.copy_context()
                futures[executor.submit(
                    task.run, _transcribe_clip,
                    video_path, temp_dir, index, start, end, clip_language, ffmpeg,
                )] = index
            try:
                for done, future in enumerate(concurrent.futures.as_completed(futures), start=1):
                    results[futures[future]] = future.result()
                    if on_progress:
                        on_progress(done, len(ranges))
            except BaseException:
                for future in futures:
                    future.cancel()
                raise
    segments = []
    detections = []
    for index in range(len(ranges)):
        clip_segments, detected = results[index]
        segments.extend(clip_segments)
        if detected and detected not in detections:
            detections.append(detected)
    segments.sort(key=lambda item: item["start_ms"])
    return segments, (detections[0] if detections else "")
