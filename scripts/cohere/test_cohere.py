"""Contract checks that run without loading weights or sending audio anywhere."""
import io
import json
import tempfile
from pathlib import Path
import unittest
from types import SimpleNamespace
import wave
import zipfile

from local_stt import audio_samples, transcribe
from tune import check_reports, distance, ensure_separate, normalized, read_sets, regression


def wav(channels=1):
    data = io.BytesIO()
    with wave.open(data, "wb") as f:
        f.setparams((channels, 2, 16000, 0, "NONE", "NONE"))
        f.writeframes(bytes(16000 * 2 * channels * 4))
    return data.getvalue()


class Contracts(unittest.TestCase):
    def test_raw_text_survives_partial_alignment(self):
        text = "呃，我我先说，等一下。"

        def generate(samples, **kwargs):
            self.assertEqual(len(samples), 64000)
            self.assertEqual(kwargs, dict(language="zh", transcript_mode="verbatim", word_timestamps=True))
            return SimpleNamespace(text=text, segments=[dict(text=text, start=0, end=4,
                                   words=[dict(word="先", start=1, end=2)])])

        result = transcribe(SimpleNamespace(generate=generate), wav(), "zh-TW")
        self.assertEqual(result["segments"][0]["text"], text)
        self.assertEqual(result["transcript_mode"], "verbatim")

    def test_audio_validation(self):
        for data in [wav(2), wav()[:-1]]:
            with self.assertRaises(ValueError):
                audio_samples(data)
        with self.assertRaises(ValueError):
            audio_samples(wav(), 3)

    def test_review_is_required_and_audio_cannot_leak_between_sets(self):
        with tempfile.TemporaryDirectory() as d:
            path = Path(d) / "review.zip"
            for approved in [False, "true", True]:
                item = dict(video_group="one", audio="sample.wav", text="嗯，好。",
                            language="zh", approved=approved, transcript_mode="verbatim")
                with zipfile.ZipFile(path, "w") as z:
                    z.writestr("manifest.jsonl", json.dumps(item))
                    z.writestr("sample.wav", wav())
                if approved is not True:
                    with self.assertRaises(ValueError):
                        read_sets([path])
            rows = read_sets([path])
            self.assertEqual(len(rows[0].audio()), 64000)
            with self.assertRaises(ValueError):
                read_sets([path, path])
            with self.assertRaises(ValueError):
                ensure_separate(rows, set(), {rows[0].digest})
            with self.assertRaises(ValueError):
                ensure_separate(rows, {"one"}, set())

    def test_failed_or_mismatched_reports_cannot_be_served(self):
        with tempfile.TemporaryDirectory() as d:
            path = Path(d)
            for version, failures in [("match", [4]), ("different", [])]:
                (path / "stress.json").write_text(json.dumps(dict(version=version, failed=failures)))
                with self.assertRaises(ValueError):
                    check_reports(path, "match")
            (path / "stress.json").write_text(json.dumps(dict(version="match", failed=[])))
            check_reports(path, "match")

    def test_repetitions_count_and_stress_catches_runaway_decoding(self):
        self.assertEqual(distance(normalized("我，我說。"), normalized("我說")), 1)
        base = dict(audio="a", chars=760, longest=190, unaligned=0)
        self.assertFalse(regression(base, {**base, "chars": 761}))
        self.assertTrue(regression(base, {**base, "longest": 1978}))
        self.assertTrue(regression(base, {**base, "unaligned": 1395}))
        self.assertTrue(regression(base, {**base, "chars": 100}))
        with self.assertRaises(ValueError):
            regression(base, {**base, "audio": "b"})
