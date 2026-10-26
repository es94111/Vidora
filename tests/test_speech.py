import os
import threading
import time
import unittest
from pathlib import Path
from unittest import mock

from vidora import speech


class TranscriptionProgressTests(unittest.TestCase):
    def test_on_progress_reports_analysis_and_every_clip(self):
        seen = []
        transcription = {
            "segments": [{"start": 0, "end": 1, "text": "hello"}],
            "language": "en",
        }
        with mock.patch.object(speech, "_duration_seconds", return_value=105.0), \
                mock.patch.object(speech, "_speech_ranges", return_value=[(0.0, 45.0), (60.0, 105.0)]), \
                mock.patch.object(speech.shutil, "which", return_value="/usr/bin/ffmpeg"), \
                mock.patch.object(speech.subprocess, "run", return_value=mock.Mock(returncode=0, stderr="")), \
                mock.patch.object(speech, "transcribe_audio", return_value=transcription):
            segments, detected = speech.transcribe_video(
                "video.mp4", 105000, "en",
                on_progress=lambda done, total: seen.append((done, total)),
            )
        self.assertEqual(seen, [(0, 2), (1, 2), (2, 2)])
        self.assertEqual(len(segments), 2)
        self.assertEqual(detected, "en")

    def test_speaker_labels_travel_from_the_provider_to_the_segments(self):
        transcription = {
            "segments": [
                {"start": 0, "end": 1, "text": "hello", "speaker": "A"},
                {"start": 1, "end": 2, "text": "hi", "speaker": {"label": "B"}},
                {"start": 2, "end": 3, "text": "no label"},
            ],
            "language": "",
        }
        with mock.patch.object(speech, "_duration_seconds", return_value=45.0), \
                mock.patch.object(speech, "_speech_ranges", return_value=[(0.0, 45.0)]), \
                mock.patch.object(speech.shutil, "which", return_value="/usr/bin/ffmpeg"), \
                mock.patch.object(speech.subprocess, "run", return_value=mock.Mock(returncode=0, stderr="")), \
                mock.patch.object(speech, "transcribe_audio", return_value=transcription):
            segments, _ = speech.transcribe_video("video.mp4", 45000, "")
        self.assertEqual([item.get("speaker") for item in segments], ["A", "B", None])
        self.assertEqual([item["source_text"] for item in segments], ["hello", "hi", "no label"])

    def test_the_callback_is_optional(self):
        transcription = {
            "segments": [{"start": 0, "end": 1, "text": "hello"}],
            "language": "en",
        }
        with mock.patch.object(speech, "_duration_seconds", return_value=45.0), \
                mock.patch.object(speech, "_speech_ranges", return_value=[(0.0, 45.0)]), \
                mock.patch.object(speech.shutil, "which", return_value="/usr/bin/ffmpeg"), \
                mock.patch.object(speech.subprocess, "run", return_value=mock.Mock(returncode=0, stderr="")), \
                mock.patch.object(speech, "transcribe_audio", return_value=transcription):
            segments, detected = speech.transcribe_video("video.mp4", 45000, "en")
        self.assertEqual(len(segments), 1)
        self.assertEqual(detected, "en")


class TranscriptionConcurrencyTests(unittest.TestCase):
    def _transcribe(self, clip_count, concurrency, transcribe, **options):
        ranges = [(index * 60.0, index * 60.0 + 30.0) for index in range(clip_count)]
        with mock.patch.dict(os.environ, {"VIDORA_TRANSCRIPTION_CONCURRENCY": str(concurrency)}), \
                mock.patch.object(speech, "_duration_seconds", return_value=clip_count * 60.0), \
                mock.patch.object(speech, "_speech_ranges", return_value=ranges), \
                mock.patch.object(speech.shutil, "which", return_value="/usr/bin/ffmpeg"), \
                mock.patch.object(speech.subprocess, "run", return_value=mock.Mock(returncode=0, stderr="")), \
                mock.patch.object(speech, "transcribe_audio", side_effect=transcribe):
            return speech.transcribe_video("video.mp4", clip_count * 60000, "en", **options)

    def test_clips_are_sent_to_the_provider_in_parallel(self):
        barrier = threading.Barrier(4, timeout=5)

        def transcribe(path, language):
            barrier.wait()
            return {"segments": [{"start": 0, "end": 1, "text": "hello"}], "language": "en"}

        segments, detected = self._transcribe(4, 4, transcribe)
        self.assertEqual(len(segments), 4)
        self.assertEqual(detected, "en")

    def test_the_detected_language_comes_from_the_earliest_clip(self):
        def transcribe(path, language):
            index = int(Path(path).stem.split("-")[1])
            if index == 0:
                time.sleep(0.2)  # finish last, so completion order must not decide
            return {
                "segments": [{"start": 0, "end": 1, "text": f"clip {index}"}],
                "language": "en" if index == 0 else "ja",
            }

        segments, detected = self._transcribe(3, 3, transcribe)
        self.assertEqual(detected, "en")
        self.assertEqual([item["source_text"] for item in segments], ["clip 0", "clip 1", "clip 2"])

    def test_failed_clip_retries_and_persists_its_success(self):
        calls = []
        retries = []
        completed = []

        def transcribe(path, language):
            calls.append(path)
            if len(calls) == 1:
                raise RuntimeError("temporary provider failure")
            return {"segments": [{"start": 0, "end": 1, "text": "hello"}], "language": "en"}

        segments, detected = self._transcribe(
            1, 1, transcribe, max_retries=2, retry_delay_seconds=0,
            on_clip_retry=lambda *args: retries.append(args),
            on_clip_complete=lambda *args: completed.append(args),
        )
        self.assertEqual(len(calls), 2)
        self.assertEqual(retries[0][3], 1)
        self.assertIsInstance(retries[0][4], RuntimeError)
        self.assertEqual(completed[0][0], 0)
        self.assertEqual(segments[0]["source_text"], "hello")
        self.assertEqual(detected, "en")

    def test_completed_clips_are_reused_without_another_provider_request(self):
        calls = []
        progress = []
        saved_segment = {"start_ms": 0, "end_ms": 500, "source_text": "saved", "translated_text": ""}

        def transcribe(path, language):
            calls.append(path)
            return {"segments": [{"start": 0, "end": 1, "text": "fresh"}], "language": "en"}

        segments, detected = self._transcribe(
            2, 2, transcribe,
            completed_clips={"0": {"segments": [saved_segment], "detected": "en"}},
            on_progress=lambda done, total: progress.append((done, total)),
        )
        self.assertEqual(len(calls), 1)
        self.assertEqual([item["source_text"] for item in segments], ["saved", "fresh"])
        self.assertEqual(detected, "en")
        self.assertEqual(progress[0], (1, 2))

    def test_successful_parallel_clips_are_persisted_even_if_another_clip_fails(self):
        completed = []

        def transcribe(path, language):
            index = int(Path(path).stem.split("-")[1])
            if index == 0:
                time.sleep(0.05)
                return {"segments": [{"start": 0, "end": 1, "text": "saved"}], "language": "en"}
            raise RuntimeError("provider failed")

        with self.assertRaises(speech.TranscriptionClipError):
            self._transcribe(
                2, 2, transcribe, max_retries=0,
                on_clip_complete=lambda *args: completed.append(args),
            )
        self.assertEqual([item[0] for item in completed], [0])

    def test_clip_extraction_seeks_before_opening_the_input(self):
        commands = []

        def run(command, **kwargs):
            commands.append(command)
            return mock.Mock(returncode=0, stderr="")

        ranges = [(0.0, 45.0)]
        with mock.patch.object(speech, "_duration_seconds", return_value=45.0), \
                mock.patch.object(speech, "_speech_ranges", return_value=ranges), \
                mock.patch.object(speech.shutil, "which", return_value="/usr/bin/ffmpeg"), \
                mock.patch.object(speech.subprocess, "run", side_effect=run), \
                mock.patch.object(speech, "transcribe_audio", return_value={"segments": [], "language": ""}):
            speech.transcribe_video("video.mp4", 45000, "en")
        command = commands[0]
        self.assertLess(command.index("-ss"), command.index("-i"))
        self.assertLess(command.index("-i"), command.index("-t"))

    def test_parallel_clips_keep_the_callers_usage_context(self):
        from vidora import usage

        seen = []

        def transcribe(path, language):
            seen.append(usage._context.get())
            return {"segments": [{"start": 0, "end": 1, "text": "hello"}], "language": "en"}

        with usage.context("owner@example.com", "transcription", job_id="job-1"):
            self._transcribe(4, 4, transcribe)
        self.assertEqual(len(seen), 4)
        for context in seen:
            self.assertEqual(context["owner"], "owner@example.com")
            self.assertEqual(context["job_id"], "job-1")

    def test_the_concurrency_setting_falls_back_and_clamps(self):
        with mock.patch.dict(os.environ):
            os.environ.pop("VIDORA_TRANSCRIPTION_CONCURRENCY", None)
            self.assertEqual(speech._clip_workers(10), speech.DEFAULT_CLIP_WORKERS)
        with mock.patch.dict(os.environ, {"VIDORA_TRANSCRIPTION_CONCURRENCY": "not-a-number"}):
            self.assertEqual(speech._clip_workers(10), speech.DEFAULT_CLIP_WORKERS)
        with mock.patch.dict(os.environ, {"VIDORA_TRANSCRIPTION_CONCURRENCY": "99"}):
            self.assertEqual(speech._clip_workers(3), 3)
        with mock.patch.dict(os.environ, {"VIDORA_TRANSCRIPTION_CONCURRENCY": "0"}):
            self.assertEqual(speech._clip_workers(3), 1)



class ClipPackingTests(unittest.TestCase):
    def test_pauses_shorter_than_the_bridge_stay_in_one_request(self):
        clips = speech._clip_ranges([(0.0, 10.0), (11.0, 20.0), (21.0, 30.0)], 120)
        self.assertEqual(clips, [(0.0, 30.0)])

    def test_long_pauses_start_a_new_request(self):
        clips = speech._clip_ranges([(0.0, 10.0), (11.0, 20.0), (23.0, 30.0)], 120)
        self.assertEqual(clips, [(0.0, 20.0), (23.0, 30.0)])

    def test_a_long_run_is_split_at_the_limit(self):
        clips = speech._clip_ranges([(0.0, 300.0)], 120)
        self.assertEqual(clips, [(0.0, 120.0), (120.0, 240.0), (240.0, 300.0)])

    def test_conversational_pauses_no_longer_cost_one_request_each(self):
        runs = []
        cursor = 0.0
        while cursor < 1800:
            runs.append((cursor, cursor + 8.0))
            cursor += 8.8
        clips = speech._clip_ranges(runs, 120)
        self.assertLessEqual(len(clips), 16)
        self.assertGreater(len(runs), 180)

    def test_the_clip_length_is_configurable_and_clamped(self):
        with mock.patch.dict(os.environ):
            os.environ.pop("VIDORA_TRANSCRIPTION_CLIP_SECONDS", None)
            self.assertEqual(speech._clip_seconds(), 240)
        with mock.patch.dict(os.environ, {"VIDORA_TRANSCRIPTION_CLIP_SECONDS": "not-a-number"}):
            self.assertEqual(speech._clip_seconds(), speech.DEFAULT_CLIP_SECONDS)
        with mock.patch.dict(os.environ, {"VIDORA_TRANSCRIPTION_CLIP_SECONDS": "45"}):
            self.assertEqual(speech._clip_seconds(), 45)
        with mock.patch.dict(os.environ, {"VIDORA_TRANSCRIPTION_CLIP_SECONDS": "1"}):
            self.assertEqual(speech._clip_seconds(), speech.MIN_CLIP_SECONDS)
        with mock.patch.dict(os.environ, {"VIDORA_TRANSCRIPTION_CLIP_SECONDS": "9999"}):
            self.assertEqual(speech._clip_seconds(), speech.MAX_CLIP_SECONDS)


if __name__ == "__main__":
    unittest.main()
