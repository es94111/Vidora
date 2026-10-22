import os
import re
import shutil
import subprocess
import tempfile
from pathlib import Path

from .ai import transcribe_audio


SILENCE_START = re.compile(r"silence_start:\s*([0-9.]+)")
SILENCE_END = re.compile(r"silence_end:\s*([0-9.]+)")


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
        if silence_start - cursor >= 0.28:
            speech.append((cursor, silence_start))
        cursor = silence_end
    if duration - cursor >= 0.28:
        speech.append((cursor, duration))

    # Keep each API request small and carry the exact source offset forward.
    chunks = []
    for start, end in speech:
        while end - start > 45:
            chunks.append((start, start + 45))
            start += 45
        if end - start >= 0.28:
            chunks.append((start, end))
    return chunks


def transcribe_video(video_path, duration_ms=0, language="", candidates=None, on_progress=None):
    """Transcribe speech clips.

    ``language`` forces one provider language; ``candidates`` instead asks the
    provider to detect the language and reports what it detected, so the caller
    can verify it against the candidate list instead of assuming it was honoured.
    ``on_progress(done, total)`` is called once the clips are known and after
    every clip, so a long recording shows real movement instead of a frozen
    stage percentage. Returns ``(segments, detected_language)``.
    """
    duration = _duration_seconds(video_path, duration_ms)
    ranges = _speech_ranges(video_path, duration)
    if not ranges:
        return [], ""
    if on_progress:
        on_progress(0, len(ranges))
    ffmpeg = shutil.which("ffmpeg")
    segments = []
    detections = []
    with tempfile.TemporaryDirectory(prefix="vidora-speech-") as temp_dir:
        for index, (start, end) in enumerate(ranges):
            audio_path = Path(temp_dir) / f"speech-{index:05}.wav"
            result = subprocess.run(
                [ffmpeg, "-hide_banner", "-loglevel", "error", "-y", "-i", str(video_path), "-ss", f"{start:.3f}", "-t", f"{end - start:.3f}", "-vn", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", str(audio_path)],
                capture_output=True,
                text=True,
                timeout=120,
                check=False,
            )
            if result.returncode:
                raise RuntimeError(f"FFmpeg 音訊切片失敗：{result.stderr[-500:]}")
            transcription = transcribe_audio(audio_path, language if not candidates else "")
            detected = str(transcription.get("language") or "").strip().lower()
            if detected and detected not in detections:
                detections.append(detected)
            clip_segments = transcription.get("segments") or []
            if not clip_segments and transcription.get("text", "").strip():
                clip_segments = [{"start": 0, "end": end - start, "text": transcription["text"]}]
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
            if on_progress:
                on_progress(index + 1, len(ranges))
    segments.sort(key=lambda item: item["start_ms"])
    return segments, (detections[0] if detections else "")
