"""Speech-to-text and the chat features may run on different services.

The chat provider answers questions, translates and summarises; the
transcription provider turns audio into subtitles. Each one resolves its own
key and base URL, and transcription keeps reusing the chat settings until it
is given credentials of its own, so a single key still configures both.
"""
import json
import os
import tempfile
import unittest
from unittest import mock

from vidora import ai

CHAT_ENV = {
    "VIDORA_CHAT_API_KEY": "chat-key",
    "VIDORA_CHAT_BASE_URL": "https://chat.example/v1",
    "VIDORA_CHAT_MODEL": "chat-model",
}
SPEECH_ENV = {
    "VIDORA_TRANSCRIPTION_API_KEY": "speech-key",
    "VIDORA_TRANSCRIPTION_BASE_URL": "https://speech.example/v1/",
    "VIDORA_TRANSCRIPTION_MODEL": "speech-model",
}


def chat_response(content="ok"):
    return {"choices": [{"message": {"content": content}}]}


class ProviderResolutionTests(unittest.TestCase):
    def test_one_legacy_key_still_configures_both_providers(self):
        with mock.patch.dict(os.environ, {"OPENAI_API_KEY": "legacy-key"}, clear=True):
            self.assertTrue(ai.has_api_key())
            self.assertTrue(ai.has_transcription_key())
            self.assertEqual(ai.chat_provider(), {
                "api_key": "legacy-key",
                "base_url": ai.DEFAULT_BASE_URL,
                "model": ai.DEFAULT_CHAT_MODEL,
            })
            self.assertEqual(ai.transcription_provider(), {
                "api_key": "legacy-key",
                "base_url": ai.DEFAULT_BASE_URL,
                "model": ai.DEFAULT_TRANSCRIPTION_MODEL,
            })

    def test_transcription_reuses_the_chat_provider_until_it_has_its_own_key(self):
        with mock.patch.dict(os.environ, dict(CHAT_ENV, OPENAI_API_KEY="legacy-key"), clear=True):
            provider = ai.transcription_provider()
        self.assertEqual(provider["api_key"], "chat-key")
        self.assertEqual(provider["base_url"], "https://chat.example/v1")
        self.assertEqual(provider["model"], ai.DEFAULT_TRANSCRIPTION_MODEL)

    def test_a_second_provider_leaves_the_chat_settings_alone(self):
        with mock.patch.dict(os.environ, dict(CHAT_ENV, **SPEECH_ENV), clear=True):
            chat = ai.chat_provider()
            speech = ai.transcription_provider()
        self.assertEqual(chat, {"api_key": "chat-key", "base_url": "https://chat.example/v1",
                                "model": "chat-model"})
        self.assertEqual(speech, {"api_key": "speech-key", "base_url": "https://speech.example/v1",
                                  "model": "speech-model"})

    def test_transcription_alone_is_enough_for_speech_to_text(self):
        with mock.patch.dict(os.environ, SPEECH_ENV, clear=True):
            self.assertTrue(ai.has_transcription_key())
            self.assertFalse(ai.has_api_key(), "chat features need their own key")
        self.assertFalse(ai.vision_available(), "no chat model can look at a frame")

    def test_blank_values_fall_back_to_the_defaults(self):
        with mock.patch.dict(os.environ, {
            "VIDORA_CHAT_API_KEY": "  chat-key  ",
            "VIDORA_CHAT_BASE_URL": "https://chat.example/v1///",
            "VIDORA_CHAT_MODEL": " ",
        }, clear=True):
            provider = ai.chat_provider()
        self.assertEqual(provider["api_key"], "chat-key")
        self.assertEqual(provider["base_url"], "https://chat.example/v1")
        self.assertEqual(provider["model"], ai.DEFAULT_CHAT_MODEL)


class RequestRoutingTests(unittest.TestCase):
    def test_completion_goes_to_the_chat_provider(self):
        with mock.patch.dict(os.environ, dict(CHAT_ENV, **SPEECH_ENV), clear=True), \
                mock.patch.object(ai, "_request", return_value=chat_response("你好")) as request:
            self.assertEqual(ai.complete([{"role": "user", "content": "hi"}]), "你好")
        args, kwargs = request.call_args
        self.assertEqual(args[0], "https://chat.example/v1/chat/completions")
        self.assertEqual(args[2], "chat-key")
        self.assertEqual(json.loads(args[1])["model"], "chat-model")
        self.assertEqual(kwargs, {})

    def test_transcription_goes_to_the_speech_provider(self):
        with tempfile.NamedTemporaryFile(suffix=".wav") as audio, \
                mock.patch.dict(os.environ, dict(CHAT_ENV, **SPEECH_ENV), clear=True), \
                mock.patch.object(ai, "_request", return_value={"segments": []}) as request:
            ai.transcribe_audio(audio.name, "zh")
        args, kwargs = request.call_args
        self.assertEqual(args[0], "https://speech.example/v1/audio/transcriptions")
        self.assertEqual(args[2], "speech-key")
        self.assertIn('name="model"', args[1].decode("utf-8", "replace"))
        self.assertIn("speech-model", args[1].decode("utf-8", "replace"))
        self.assertIn("multipart/form-data", kwargs["content_type"])

    def test_a_missing_key_names_the_provider_that_is_missing_it(self):
        with tempfile.NamedTemporaryFile(suffix=".wav") as audio, \
                mock.patch.dict(os.environ, {}, clear=True):
            with self.assertRaises(RuntimeError) as error:
                ai.transcribe_audio(audio.name)
            self.assertIn("VIDORA_TRANSCRIPTION_API_KEY", str(error.exception))
            with self.assertRaises(RuntimeError) as chat_error:
                ai.complete([{"role": "user", "content": "hi"}])
            self.assertIn("VIDORA_CHAT_API_KEY", str(chat_error.exception))


if __name__ == "__main__":
    unittest.main()
