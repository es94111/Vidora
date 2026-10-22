import unittest
from unittest import mock

from vidora import speech


class TranscriptionProgressTests(unittest.TestCase):
    def test_on_progress_reports_analysis_and_every_clip(self):
        seen = []
        transcription = {
            "segments": [{"start": 0, "end": 1, "text": "hello"}],
            "language": "en",
        }
        with mock.patch.object(speech, "_duration_seconds", return_value=90.0), \
                mock.patch.object(speech, "_speech_ranges", return_value=[(0.0, 45.0), (45.0, 90.0)]), \
                mock.patch.object(speech.shutil, "which", return_value="/usr/bin/ffmpeg"), \
                mock.patch.object(speech.subprocess, "run", return_value=mock.Mock(returncode=0, stderr="")), \
                mock.patch.object(speech, "transcribe_audio", return_value=transcription):
            segments, detected = speech.transcribe_video(
                "video.mp4", 90000, "en",
                on_progress=lambda done, total: seen.append((done, total)),
            )
        self.assertEqual(seen, [(0, 2), (1, 2), (2, 2)])
        self.assertEqual(len(segments), 2)
        self.assertEqual(detected, "en")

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


if __name__ == "__main__":
    unittest.main()
