import concurrent.futures
import contextvars
import os
import re
import shutil
import subprocess
import tempfile
import time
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


def _silence_ranges(log, duration):
    """The silent spans FFmpeg's silencedetect filter reported, in order."""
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
    return silence_ranges


def _speech_spans(silence_ranges, duration):
    """The spans that carry speech, cutting the silences out of the recording."""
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
    return speech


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
    silence_ranges = _silence_ranges(log, duration)
    if process.returncode and not silence_ranges:
        detail = log[-700:].strip()
        raise RuntimeError(f"FFmpeg 無法讀取影片音訊。{detail}")

    return _clip_ranges(_speech_spans(silence_ranges, duration), _clip_seconds())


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
    return _normalize_clip(start, end, transcribe_audio(audio_path, language))


def _normalize_clip(start, end, transcription):
    """Place one clip transcription on the video clock.

    The provider reports timings relative to the clip; ``start`` is where the
    clip begins in the video, so every value shifts by it.
    """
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
        speaker = item.get("speaker")
        if isinstance(speaker, dict):
            speaker = speaker.get("label") or speaker.get("id") or speaker.get("name")
        speaker = str(speaker or "").strip()
        if speaker:
            segment["speaker"] = speaker[:40]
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


class TranscriptionClipError(RuntimeError):
    def __init__(self, index, start, end, attempts, error):
        self.index = index
        self.start = start
        self.end = end
        self.attempts = attempts
        self.original_error = error
        super().__init__(
            f"第 {index + 1} 段音訊（{start:.1f}–{end:.1f} 秒）在 {attempts} 次嘗試後仍失敗："
            f"{type(error).__name__}: {error}"
        )


def _transcribe_clip_with_retries(
    video_path, temp_dir, index, start, end, language, ffmpeg,
    max_retries, retry_delay_seconds, on_clip_retry, on_clip_complete, check_cancelled,
):
    for attempt in range(max_retries + 1):
        if check_cancelled:
            check_cancelled()
        try:
            result = _transcribe_clip(video_path, temp_dir, index, start, end, language, ffmpeg)
        except Exception as error:
            if check_cancelled:
                check_cancelled()
            if attempt >= max_retries:
                raise TranscriptionClipError(index, start, end, attempt + 1, error) from error
            retry_number = attempt + 1
            if on_clip_retry:
                on_clip_retry(index, start, end, retry_number, error, retry_delay_seconds)
            deadline = time.monotonic() + retry_delay_seconds
            while True:
                if check_cancelled:
                    check_cancelled()
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    break
                time.sleep(min(0.5, remaining))
            continue
        if on_clip_complete:
            on_clip_complete(index, start, end, *result)
        return result


def transcribe_video(
    video_path, duration_ms=0, language="", candidates=None, on_progress=None, *,
    max_retries=0, retry_delay_seconds=30, completed_clips=None,
    on_clip_complete=None, on_clip_retry=None, check_cancelled=None,
):
    """Transcribe speech clips concurrently, retrying failures and resuming completed clips.

    ``language`` forces one provider language; ``candidates`` instead asks the
    provider to detect and report the language. Completed clip values use the
    shape ``{index: {"segments": [...], "detected": "..."}}`` and are supplied
    only when the caller has verified that their source and settings still match.
    ``on_clip_complete`` persists each result as it arrives, before another clip
    can fail. Returns ``(segments, detected_language)``.
    """
    duration = _duration_seconds(video_path, duration_ms)
    ranges = _speech_ranges(video_path, duration)
    if not ranges:
        return [], ""
    max_retries = max(0, int(max_retries))
    retry_delay_seconds = max(0.0, float(retry_delay_seconds))
    ffmpeg = shutil.which("ffmpeg")
    clip_language = language if not candidates else ""
    workers = _clip_workers(len(ranges))
    results = {}
    for raw_index, value in (completed_clips or {}).items():
        try:
            index = int(raw_index)
            clip_segments = value["segments"]
            detected = str(value.get("detected") or "")
            if 0 <= index < len(ranges) and isinstance(clip_segments, list):
                results[index] = (clip_segments, detected)
        except (AttributeError, KeyError, TypeError, ValueError):
            continue
    if on_progress:
        on_progress(len(results), len(ranges))
    with tempfile.TemporaryDirectory(prefix="vidora-speech-") as temp_dir:
        with concurrent.futures.ThreadPoolExecutor(
            max_workers=workers, thread_name_prefix="vidora-speech",
        ) as executor:
            futures = {}
            for index, (start, end) in enumerate(ranges):
                if index in results:
                    continue
                task = contextvars.copy_context()
                futures[executor.submit(
                    task.run, _transcribe_clip_with_retries,
                    video_path, temp_dir, index, start, end, clip_language, ffmpeg,
                    max_retries, retry_delay_seconds, on_clip_retry, on_clip_complete, check_cancelled,
                )] = index
            try:
                for future in concurrent.futures.as_completed(futures):
                    index = futures[future]
                    results[index] = future.result()
                    if on_progress:
                        on_progress(len(results), len(ranges))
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
