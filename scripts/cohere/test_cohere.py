"""Contract checks that run without loading weights or sending audio anywhere."""
import contextlib
import io
import json
import tempfile
from pathlib import Path
import unittest
from types import SimpleNamespace
import wave
import zipfile

from local_stt import MODEL, audio_samples, chosen_names, transcribe
from voting import BLACKBEAR_NAME, QWEN_NAME, Ears, chinese, sentences, vote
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

    def test_only_what_two_others_agree_on_changes_the_transcript(self):
        raw = "我們用公寓流量，賣了三十五份。"
        self.assertEqual(vote(raw, "我们用公域流量，卖了35份", "我們用公域流量賣了三十五份"), "我們用公域流量，賣了三十五份。")
        self.assertEqual(vote(raw, "我们用公域流量，卖了35份", "我們用工具流量賣了三十五份"), raw)
        self.assertIsNone(vote(raw, "我们用公域流量，卖了35份", None))
        self.assertEqual(vote("打開 Cloud Code", "打开 Claude Code", "打開Claude Code"), "打開 Claude Code")
        loop = "對" * 40
        self.assertEqual(vote(loop, "對，沒錯", "對沒錯"), "對，沒錯")
        self.assertEqual(vote(loop, loop, loop), loop)

    def test_sentences_are_short_and_leave_out_no_speech(self):
        import numpy as np
        rng = np.random.default_rng(3)
        loud = np.repeat(np.tile([.2] * 14 + [.0001], 12), 8000)  # half a second of pause every 7
        sound = (rng.normal(size=len(loud)) * loud * .3).clip(-1, 1).astype(np.float32)
        cuts = sentences(sound)
        self.assertTrue(all(8000 <= b - a <= 20 * 16000 for a, b in cuts))
        spoken = np.zeros(len(sound), bool)
        for a, b in cuts:
            spoken[a:b] = True
        self.assertGreater(spoken[loud > .01].mean(), .999)
        self.assertEqual(sentences(np.zeros(16000 * 5, np.float32)), [])

    def test_a_vote_keeps_the_original_beside_it_and_survives_a_missing_answer(self):
        import numpy as np
        sound = io.BytesIO()
        with wave.open(sound, "wb") as f:
            f.setparams((1, 2, 16000, 0, "NONE", "NONE"))
            f.writeframes((np.random.default_rng(1).normal(size=64000) * 3000).astype("<i2").tobytes())

        def generate(samples, language, **_):
            return SimpleNamespace(text="公寓流量", segments=[dict(text="公寓流量", start=0, end=3, words=[dict(word="公", start=1, end=2)])])

        class Fake(Ears):
            answers = {QWEN_NAME: "公域流量", BLACKBEAR_NAME: "公域流量。"}

            def hear(self, name, samples):
                return super().hear(name, samples) if name == MODEL else (self.answers[name], [])

        model = SimpleNamespace(generate=generate)
        ears, three = Fake(model), [MODEL, QWEN_NAME, BLACKBEAR_NAME]
        for language in ("zh-TW", "auto"):
            reply = transcribe(model, sound.getvalue(), language, ears, three)
            self.assertEqual([s["text"] for s in reply["segments"]], ["公寓流量"])
            self.assertEqual(reply["segments"][0]["vote"], {"text": "公域流量", "complete": True, "others": [
                {"model": QWEN_NAME, "text": "公域流量"}, {"model": BLACKBEAR_NAME, "text": "公域流量。"}]})
            self.assertEqual(len(reply["segments"][0]["words"]), 1)
        # Another main recogniser: its words are the original, alone or checked by the others.
        reply = transcribe(model, sound.getvalue(), "zh", ears, [QWEN_NAME, MODEL, BLACKBEAR_NAME])
        self.assertEqual((reply["text"], reply["segments"][0]["vote"]["text"]), ("公域流量", ""))
        reply = transcribe(model, sound.getvalue(), "zh", ears, [QWEN_NAME])
        self.assertEqual((reply["text"], "vote" in reply["segments"][0]), ("公域流量", False))
        ears.answers = {QWEN_NAME: "公域流量"}
        with contextlib.redirect_stderr(io.StringIO()):
            reply = transcribe(model, sound.getvalue(), "zh", ears, three)
        self.assertEqual(reply["segments"][0]["vote"], {"text": "", "complete": False, "others": [
            {"model": QWEN_NAME, "text": "公域流量"}, {"model": BLACKBEAR_NAME, "text": ""}]})
        for language in ("en", "ja"):  # only measured for Chinese
            self.assertNotIn("vote", transcribe(model, sound.getvalue(), language, ears, three)["segments"][0])
        self.assertTrue(chinese("我用 Claude Code 寫程式"))
        self.assertFalse(chinese("今日は会議です") or chinese("Hello there"))

    def test_the_request_chooses_among_the_installed_models(self):
        with tempfile.TemporaryDirectory() as folder:
            ears = Ears(None, MODEL, Path(folder) / "qwen", Path(folder) / "blackbear")
            self.assertEqual(ears.names(), [MODEL])
            self.assertEqual(chosen_names({"model": MODEL}, ears, False), [MODEL])
            with self.assertRaises(LookupError):
                chosen_names({"model": MODEL}, ears, True)
            for name in ("qwen/config.json", "blackbear/venv/bin/python", "blackbear/model/config.json"):
                (Path(folder) / name).parent.mkdir(parents=True, exist_ok=True)
                (Path(folder) / name).touch()
            three = [MODEL, QWEN_NAME, BLACKBEAR_NAME]
            self.assertEqual(ears.names(), three)
            self.assertEqual(chosen_names({"model": MODEL}, ears, True), three)
            self.assertEqual(chosen_names({"model": MODEL, "voters": "off"}, ears, True), [MODEL])
            self.assertEqual(chosen_names({"model": QWEN_NAME}, ears, True), [QWEN_NAME])
            self.assertEqual(chosen_names({"model": QWEN_NAME, "voters": f"{BLACKBEAR_NAME},{MODEL}"}, ears, False),
                             [QWEN_NAME, BLACKBEAR_NAME, MODEL])
            for wrong in ({"model": "whisper-1"}, {"model": MODEL, "voters": QWEN_NAME},
                          {"model": MODEL, "voters": f"{MODEL},{QWEN_NAME}"}, {"model": MODEL + "@other"}):
                with self.assertRaises(LookupError):
                    chosen_names(wrong, ears, False)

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
