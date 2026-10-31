"""Speech-to-text and the chat features may run on different services.

The chat provider answers questions, translates and summarises; the
transcription provider turns audio into subtitles. Each one resolves its own
key and base URL, and transcription keeps reusing the chat settings until it
is given credentials of its own, so a single key still configures both. Gemini
answers on two addresses: the chat features use its OpenAI-compatible layer
under /openai, while speech-to-text sends the clip inline to one interaction on
the native API.
"""
import base64
import io
import json
import os
import socket
import tempfile
import types
import unittest
import urllib.error
import urllib.request
import wave
from pathlib import Path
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
GEMINI_ENV = {
    "OPENAI_API_KEY": "gemini-key",
    "OPENAI_BASE_URL": "https://generativelanguage.googleapis.com/v1beta",
}


def chat_response(content="ok"):
    return {"choices": [{"message": {"content": content}}]}


def word(text, start, end):
    return {
        "type": "word_info",
        "text": text,
        "start_offset": f"{start}s",
        "end_offset": f"{end}s",
    }


def interaction_response(text, words=()):
    return {
        "output_text": text,
        "steps": [{
            "type": "model_output",
            "content": [{"type": "text", "text": text, "annotations": list(words)}],
        }],
    }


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
        empty_chat = {"api_key": "", "base_url": ai.DEFAULT_BASE_URL, "model": ai.DEFAULT_CHAT_MODEL}
        with mock.patch.dict(os.environ, SPEECH_ENV, clear=True), \
             mock.patch.object(ai, "chat_provider", return_value=empty_chat):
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
        self.assertEqual(kwargs, {"timeout": ai.CHAT_TIMEOUT})

    def test_completion_preserves_the_current_frame_in_the_provider_payload(self):
        frame = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jL1sAAAAASUVORK5CYII="
        messages = [{"role": "user", "content": [
            {"type": "text", "text": "畫面上有什麼？"},
            {"type": "image_url", "image_url": {"url": frame, "detail": "low"}},
        ]}]
        with mock.patch.dict(os.environ, CHAT_ENV, clear=True), \
                mock.patch.object(ai, "_request", return_value=chat_response("畫面內容")) as request:
            self.assertEqual(ai.complete(messages, json_mode=True), "畫面內容")
        payload = json.loads(request.call_args.args[1])
        self.assertEqual(request.call_args.args[0], "https://chat.example/v1/chat/completions")
        self.assertEqual(payload["messages"], messages)
        self.assertEqual(payload["messages"][-1]["content"][1]["image_url"]["url"], frame)
        self.assertEqual(payload["model"], "chat-model")

    def test_transcription_goes_to_the_speech_provider(self):
        with tempfile.TemporaryDirectory() as directory, \
                mock.patch.dict(os.environ, dict(CHAT_ENV, **SPEECH_ENV), clear=True), \
                mock.patch.object(ai, "_request", return_value={"segments": []}) as request:
            audio = Path(directory) / "speech.wav"
            audio.write_bytes(b"")
            ai.transcribe_audio(str(audio), "zh")
        args, kwargs = request.call_args
        self.assertEqual(args[0], "https://speech.example/v1/audio/transcriptions")
        self.assertEqual(args[2], "speech-key")
        self.assertIn('name="model"', args[1].decode("utf-8", "replace"))
        self.assertIn("speech-model", args[1].decode("utf-8", "replace"))
        self.assertIn("multipart/form-data", kwargs["content_type"])

    def test_transcription_accepts_the_selected_service_and_preserves_sample_format(self):
        provider = {
            "api_key": "selected-service-key", "base_url": "https://selected.example/v1",
            "model": "selected-model", "protocol": "openai_compatible",
        }
        with tempfile.TemporaryDirectory() as directory, \
                mock.patch.dict(os.environ, dict(CHAT_ENV, **SPEECH_ENV), clear=True), \
                mock.patch.object(ai, "_request", return_value={"segments": []}) as request:
            audio = Path(directory) / "sample.m4a"
            audio.write_bytes(b"sample audio")
            ai.transcribe_audio(str(audio), provider=provider)
        args, kwargs = request.call_args
        self.assertEqual(args[0], "https://selected.example/v1/audio/transcriptions")
        self.assertEqual(args[2], "selected-service-key")
        self.assertIn('filename="speech.m4a"', args[1].decode("utf-8", "replace"))
        self.assertIn("Content-Type: audio/m4a", args[1].decode("utf-8", "replace"))
        self.assertIn("selected-model", args[1].decode("utf-8", "replace"))
        self.assertNotIn("speech-key", args[1].decode("utf-8", "replace"))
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


class GeminiProviderTests(unittest.TestCase):
    """Gemini chat runs on the compatible layer, transcription on the native API."""

    def test_a_native_gemini_address_is_pointed_at_the_openai_layer(self):
        with mock.patch.dict(os.environ, GEMINI_ENV, clear=True):
            provider = ai.chat_provider()
        self.assertEqual(
            provider["base_url"], "https://generativelanguage.googleapis.com/v1beta/openai"
        )
        self.assertEqual(
            provider["model"], "gemini-3.8-flash",
            "the compatible layer only answers Gemini model names",
        )

    def test_an_address_that_already_names_the_openai_layer_is_kept(self):
        with mock.patch.dict(os.environ, dict(
            GEMINI_ENV, OPENAI_BASE_URL="https://generativelanguage.googleapis.com/v1beta/openai/",
        ), clear=True):
            self.assertEqual(
                ai.chat_provider()["base_url"],
                "https://generativelanguage.googleapis.com/v1beta/openai",
            )

    def test_a_gemini_address_transcribes_with_the_gemini_model(self):
        with mock.patch.dict(os.environ, GEMINI_ENV, clear=True):
            self.assertEqual(ai.transcription_provider()["model"], "gemini-3.5-transcribe")

    def test_a_second_provider_keeps_gemini_off_the_audio(self):
        with mock.patch.dict(os.environ, dict(
            GEMINI_ENV,
            VIDORA_TRANSCRIPTION_API_KEY="speech-key",
            VIDORA_TRANSCRIPTION_BASE_URL="https://speech.example/v1",
        ), clear=True):
            provider = ai.transcription_provider()
        self.assertEqual(provider["base_url"], "https://speech.example/v1")
        self.assertEqual(provider["model"], ai.DEFAULT_TRANSCRIPTION_MODEL)

    def test_the_language_hint_becomes_a_bcp_47_code(self):
        self.assertEqual(ai.gemini_language_code("zh"), "cmn-Hans-CN")
        self.assertEqual(ai.gemini_language_code("nb"), "nb-NO")
        self.assertEqual(ai.gemini_language_code("pt-BR"), "pt-BR", "a tag is left alone")
        self.assertEqual(ai.gemini_language_code(""), "")


class MetaProviderTests(unittest.TestCase):
    """Meta's Muse model uses its own file endpoint and DIARIZATION mode."""

    AUDIO = b"RIFFmuse-clip"
    ENV = {
        "VIDORA_TRANSCRIPTION_API_KEY": "meta-key",
        "VIDORA_TRANSCRIPTION_BASE_URL": "https://api.meta.ai/v1",
    }

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.audio = Path(directory.name) / "speech.wav"
        self.audio.write_bytes(self.AUDIO)

    def transcribe(self, response, language="", env=None):
        with mock.patch.dict(os.environ, env or self.ENV, clear=True), \
                mock.patch.object(ai, "_request", return_value=response) as request:
            transcript = ai.transcribe_audio(str(self.audio), language)
        return transcript, request

    def test_meta_address_selects_muse_and_the_versioned_file_endpoint(self):
        with mock.patch.dict(os.environ, self.ENV, clear=True):
            provider = ai.transcription_provider()
        self.assertEqual(provider["base_url"], "https://api.meta.ai/v1")
        self.assertEqual(provider["model"], "muse-voice-transcribe-1.0")
        self.assertEqual(provider["api_key"], "meta-key")
        self.assertEqual(
            ai._meta_transcription_url(provider["base_url"]),
            "https://api.meta.ai/v1/asr/transcribe",
        )

    def test_urls_are_built_from_origins_paths_and_existing_endpoints(self):
        cases = {
            "https://api.meta.ai": "https://api.meta.ai/v1/asr/transcribe",
            "https://api.meta.ai/v1/": "https://api.meta.ai/v1/asr/transcribe",
            "https://api.meta.ai/v1/asr": "https://api.meta.ai/v1/asr/transcribe",
            "https://api.meta.ai/v1/asr/transcribe": "https://api.meta.ai/v1/asr/transcribe",
            "https://proxy.example/meta": "https://proxy.example/meta/v1/asr/transcribe",
        }
        for base, expected in cases.items():
            with self.subTest(base=base):
                self.assertEqual(ai._meta_transcription_url(base), expected)

    def test_a_muse_model_name_selects_meta_behind_a_proxy(self):
        provider = {
            "api_key": "proxy-key", "base_url": "https://proxy.example/v1",
            "model": "muse-voice-transcribe-1.0",
        }
        self.assertEqual(ai._transcription_protocol(provider), "meta")
        provider["model"] = "models/muse-voice-transcribe-1.0"
        self.assertEqual(ai._transcription_protocol(provider), "meta")

    def test_an_explicit_openai_format_keeps_the_audio_endpoint(self):
        provider = {
            "api_key": "proxy-key", "base_url": "https://proxy.example/v1",
            "model": "muse-voice-transcribe-1.0", "protocol": "openai_compatible",
        }
        self.assertEqual(ai._transcription_protocol(provider), "openai")
        self.assertEqual(
            ai._default_transcription_model("https://api.meta.ai/v1", "openai_compatible"),
            "whisper-1",
        )

    def test_the_request_is_multipart_diarization_without_word_timings(self):
        transcript, request = self.transcribe({
            "sessionId": "session-1",
            "transcript": "你好。早安。",
            "audioDurationMs": 3200,
            "turns": [
                {"turnId": 1, "startMs": 120, "endMs": 1800,
                 "transcript": "你好。", "speaker": "A"},
                {"turnId": 2, "startMs": 1900, "endMs": 3200,
                 "transcript": "早安。", "speaker": "B"},
            ],
        }, "zh")
        args, kwargs = request.call_args
        self.assertEqual(args[0], "https://api.meta.ai/v1/asr/transcribe")
        self.assertEqual(args[2], "meta-key")
        self.assertIn("multipart/form-data", kwargs["content_type"])
        self.assertEqual(kwargs["timeout"], ai.META_TIMEOUT)
        body = args[1]
        self.assertIn(b'name="request"', body)
        self.assertIn(b'name="audio"; filename="speech.wav"', body)
        self.assertIn(self.AUDIO, body)
        request_json = body.split(b'name="request"', 1)[1].split(b"\r\n\r\n", 1)[1]
        request_json = request_json.split(b"\r\n--", 1)[0]
        payload = json.loads(request_json)
        self.assertEqual(payload, {
            "model": "muse-voice-transcribe-1.0",
            "audioEncoding": "WAV",
            "mode": "DIARIZATION",
            "languageBias": ["Mandarin Chinese"],
        })
        self.assertEqual(transcript["text"], "你好。早安。")
        self.assertEqual(transcript["segments"], [
            {"start": 0.12, "end": 1.8, "text": "你好。", "speaker": "A"},
            {"start": 1.9, "end": 3.2, "text": "早安。", "speaker": "B"},
        ])
        self.assertEqual(transcript["language"], "", "Muse does not report the detected code")

    def test_detection_is_left_on_when_no_language_is_forced(self):
        _, request = self.transcribe({
            "transcript": "hello",
            "turns": [{"startMs": 0, "endMs": 900, "transcript": "hello", "speaker": "A"}],
        })
        body = request.call_args.args[1]
        request_json = body.split(b'name="request"', 1)[1].split(b"\r\n\r\n", 1)[1]
        payload = json.loads(request_json.split(b"\r\n--", 1)[0])
        self.assertNotIn("languageBias", payload)
        self.assertEqual(payload["mode"], "DIARIZATION")

    def test_a_reported_language_name_is_mapped_back_to_a_code(self):
        transcript, _ = self.transcribe({
            "transcript": "hola",
            "language": "Spanish",
            "turns": [{"startMs": 0, "endMs": 500, "transcript": "hola"}],
        })
        self.assertEqual(transcript["language"], "es")

    def test_an_unsupported_fixed_language_is_rejected_before_the_request(self):
        with mock.patch.dict(os.environ, self.ENV, clear=True), \
                mock.patch.object(ai, "_request") as request:
            with self.assertRaises(RuntimeError) as error:
                ai.transcribe_audio(str(self.audio), "yue")
        self.assertIn("Meta", str(error.exception))
        request.assert_not_called()

    def test_an_empty_response_is_an_error(self):
        with self.assertRaises(RuntimeError) as error:
            self.transcribe({"transcript": "", "turns": []})
        self.assertIn("沒有回傳文字", str(error.exception))

    def test_language_biases_use_meta_names(self):
        self.assertEqual(ai.meta_language_name("zh-Hant"), "Mandarin Chinese")
        self.assertEqual(ai.meta_language_name("pt-BR"), "Portuguese")
        self.assertEqual(ai.meta_language_name("en"), "English")
        self.assertEqual(ai.meta_language_name("yue"), "")


class ContainerEndpointTests(unittest.TestCase):
    """A loopback provider is on the Docker host, not inside the container."""

    def test_loopback_endpoints_use_the_docker_host_alias_in_a_container(self):
        with mock.patch.object(ai, "_in_container", return_value=True):
            self.assertEqual(ai.reachable_url("http://127.0.0.1:8317/v1/models"),
                             "http://host.docker.internal:8317/v1/models")
            self.assertEqual(ai.reachable_url("http://localhost:8317/v1"),
                             "http://host.docker.internal:8317/v1")
            self.assertEqual(ai.reachable_url("http://[::1]:8317/v1"),
                             "http://host.docker.internal:8317/v1")
            self.assertEqual(ai.reachable_url("http://api.localhost:8317/v1"),
                             "http://host.docker.internal:8317/v1")
            self.assertEqual(ai.reachable_url("http://127.0.0.1/v1"),
                             "http://host.docker.internal/v1")

    def test_non_loopback_endpoints_are_left_alone_in_a_container(self):
        with mock.patch.object(ai, "_in_container", return_value=True):
            for value in ("https://api.openai.com/v1", "http://host.docker.internal:8317/v1", ""):
                self.assertEqual(ai.reachable_url(value), value)

    def test_endpoints_are_untouched_outside_a_container(self):
        with mock.patch.object(ai, "_in_container", return_value=False):
            self.assertEqual(ai.reachable_url("http://127.0.0.1:8317/v1"), "http://127.0.0.1:8317/v1")

    def test_container_requests_go_to_the_docker_host_alias(self):
        with mock.patch.dict(os.environ, {
            "VIDORA_CHAT_API_KEY": "chat-key",
            "VIDORA_CHAT_BASE_URL": "http://127.0.0.1:8317/v1",
            "VIDORA_CHAT_MODEL": "chat-model",
        }, clear=True), mock.patch.object(ai, "_in_container", return_value=True), \
                mock.patch.object(ai, "_open", return_value=({}, json.dumps(chat_response()).encode())) as opened:
            self.assertEqual(ai.complete([{"role": "user", "content": "hi"}]), "ok")
        self.assertEqual(opened.call_args.args[0].full_url,
                         "http://host.docker.internal:8317/v1/chat/completions")


class ProtocolTests(unittest.TestCase):
    """An explicit API format wins over whatever the host name suggests."""

    def test_unknown_values_fall_back_to_auto(self):
        self.assertEqual(ai.normalize_protocol(" Gemini "), "gemini")
        self.assertEqual(ai.normalize_protocol("OPENAI_COMPATIBLE"), "openai_compatible")
        for value in ("", None, "anthropic", 7):
            self.assertEqual(ai.normalize_protocol(value), "auto")

    def test_auto_follows_the_host_and_explicit_values_ignore_it(self):
        gemini = "https://generativelanguage.googleapis.com/v1beta"
        gateway = "https://gateway.example/v1"
        self.assertEqual(ai.resolve_protocol(gemini), "gemini")
        self.assertEqual(ai.resolve_protocol(gateway), "openai")
        self.assertEqual(ai.resolve_protocol(gemini, "openai_compatible"), "openai")
        self.assertEqual(ai.resolve_protocol(gemini, "openai"), "openai")
        self.assertEqual(ai.resolve_protocol(gateway, "gemini"), "gemini")

    def test_a_gemini_host_can_be_forced_to_stay_openai_style(self):
        env = dict(GEMINI_ENV, VIDORA_CHAT_PROTOCOL="openai_compatible")
        with mock.patch.dict(os.environ, env, clear=True):
            provider = ai.chat_provider()
        self.assertEqual(provider["base_url"], "https://generativelanguage.googleapis.com/v1beta")
        self.assertEqual(provider["protocol"], "openai_compatible")
        self.assertEqual(provider["model"], ai.DEFAULT_CHAT_MODEL)

    def test_a_proxy_can_be_declared_gemini_without_the_google_host(self):
        env = {
            "VIDORA_CHAT_API_KEY": "proxy-key",
            "VIDORA_CHAT_BASE_URL": "https://proxy.example/v1beta",
            "VIDORA_CHAT_PROTOCOL": "gemini",
        }
        with mock.patch.dict(os.environ, env, clear=True):
            chat = ai.chat_provider()
            speech = ai.transcription_provider()
        self.assertEqual(chat["base_url"], "https://proxy.example/v1beta/openai")
        self.assertEqual(speech["protocol"], "gemini", "speech reuses the chat provider's format")
        self.assertEqual(speech["model"], "gemini-3.5-transcribe")

    def test_the_speech_format_is_its_own_once_it_has_its_own_address(self):
        env = dict(
            GEMINI_ENV,
            VIDORA_CHAT_PROTOCOL="gemini",
            VIDORA_TRANSCRIPTION_API_KEY="speech-key",
            VIDORA_TRANSCRIPTION_BASE_URL="https://speech.example/v1",
        )
        with mock.patch.dict(os.environ, env, clear=True):
            speech = ai.transcription_provider()
        self.assertNotIn("protocol", speech)
        self.assertEqual(speech["model"], ai.DEFAULT_TRANSCRIPTION_MODEL)

    def test_the_speech_format_can_be_set_on_its_own(self):
        env = dict(SPEECH_ENV, VIDORA_TRANSCRIPTION_PROTOCOL="gemini")
        with mock.patch.dict(os.environ, env, clear=True):
            speech = ai.transcription_provider()
        self.assertEqual(speech["protocol"], "gemini")
        self.assertEqual(speech["model"], "speech-model")

    def test_auto_is_not_written_into_the_provider(self):
        with mock.patch.dict(os.environ, dict(CHAT_ENV, VIDORA_CHAT_PROTOCOL="auto"), clear=True):
            self.assertNotIn("protocol", ai.chat_provider())

    def test_a_gemini_format_on_an_unknown_host_uses_the_native_interactions(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        audio = Path(directory.name) / "speech.wav"
        audio.write_bytes(b"")
        env = {
            "VIDORA_CHAT_API_KEY": "proxy-key",
            "VIDORA_CHAT_BASE_URL": "https://proxy.example/v1beta",
            "VIDORA_CHAT_PROTOCOL": "gemini",
        }
        with mock.patch.dict(os.environ, env, clear=True), \
                mock.patch.object(ai, "_gemini_request", return_value=interaction_response("hi")) as gemini, \
                mock.patch.object(ai, "_request") as openai:
            ai.transcribe_audio(str(audio))
        self.assertEqual(gemini.call_args.args[0], "https://proxy.example/v1beta/interactions")
        openai.assert_not_called()

    def test_a_gemini_host_forced_to_openai_uses_the_audio_endpoint(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        audio = Path(directory.name) / "speech.wav"
        audio.write_bytes(b"")
        env = dict(GEMINI_ENV, VIDORA_CHAT_PROTOCOL="openai")
        with mock.patch.dict(os.environ, env, clear=True), \
                mock.patch.object(ai, "_gemini_request") as gemini, \
                mock.patch.object(ai, "_request", return_value={"segments": []}) as openai:
            ai.transcribe_audio(str(audio), "zh")
        gemini.assert_not_called()
        self.assertEqual(
            openai.call_args.args[0],
            "https://generativelanguage.googleapis.com/v1beta/audio/transcriptions",
        )


class GeminiTranscriptionTests(unittest.TestCase):
    """One clip travels inline and comes back as a transcript from an interaction."""

    AUDIO = b"RIFFgemini-clip"

    def setUp(self):
        ai._GEMINI_GATEWAYS.clear()
        self.addCleanup(ai._GEMINI_GATEWAYS.clear)
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.audio = Path(directory.name) / "speech.wav"
        self.audio.write_bytes(self.AUDIO)

    def transcribe(self, response, language="", env=None):
        with mock.patch.dict(os.environ, env or GEMINI_ENV, clear=True), \
                mock.patch.object(ai, "_gemini_request", return_value=response) as request:
            transcript = ai.transcribe_audio(str(self.audio), language)
        return transcript, request

    def test_the_clip_is_sent_inline_and_read_back_by_the_transcribe_model(self):
        words = [
            word("你好", 0.1, 0.4), word("世界", 0.5, 0.9),
            word("Hello", 3.1, 3.4), word("there", 3.5, 3.8),
        ]
        transcript, request = self.transcribe(
            interaction_response("你好世界 Hello there", words), "zh",
        )
        url, api_key, payload = request.call_args.args
        self.assertEqual(url, "https://generativelanguage.googleapis.com/v1beta/interactions")
        self.assertEqual(api_key, "gemini-key")
        self.assertEqual(payload["model"], "gemini-3.5-transcribe")
        self.assertEqual(payload["input"], [{
            "type": "user_input",
            "content": [{
                "type": "audio",
                "data": base64.b64encode(self.AUDIO).decode("ascii"),
                "mime_type": "audio/wav",
            }],
        }], "the clip travels inside a step, which every gateway forwards")
        self.assertEqual(payload["generation_config"]["transcription_config"], {
            "mode": {"type": "verbatim", "timestamp_granularities": ["word"]},
            "language_codes": ["cmn-Hans-CN"],
        })
        self.assertEqual(
            [segment["text"] for segment in transcript["segments"]],
            ["你好世界", "Hello there"],
            "a pause starts a new cue and CJK words lose the space between them",
        )
        self.assertEqual(transcript["segments"][0], {
            "start": 0.1, "end": 0.9, "text": "你好世界",
            "words": [
                {"text": "你好", "start": 0.1, "end": 0.4},
                {"text": "世界", "start": 0.5, "end": 0.9},
            ],
        })
        self.assertEqual(transcript["segments"][1]["start"], 3.1)
        self.assertEqual(transcript["text"], "你好世界 Hello there")
        self.assertEqual(transcript["language"], "", "the interaction reports no detection")

    def test_detection_is_asked_for_when_no_language_is_forced(self):
        _, request = self.transcribe(interaction_response("hola"))
        _, _, payload = request.call_args.args
        self.assertEqual(
            payload["generation_config"]["transcription_config"],
            {"mode": {"type": "verbatim", "timestamp_granularities": ["word"]}},
        )

    def test_a_general_gemini_model_is_asked_with_a_prompt(self):
        transcript, request = self.transcribe(
            interaction_response("逐字稿"),
            env=dict(GEMINI_ENV, VIDORA_TRANSCRIPTION_MODEL="gemini-3.1-flash-lite"),
        )
        _, _, payload = request.call_args.args
        self.assertNotIn("generation_config", payload)
        content = payload["input"][0]["content"]
        self.assertEqual(payload["input"][0]["type"], "user_input")
        self.assertEqual(content[0]["type"], "text")
        self.assertEqual(content[1], {
            "type": "audio",
            "data": base64.b64encode(self.AUDIO).decode("ascii"),
            "mime_type": "audio/wav",
        })
        self.assertEqual(transcript["text"], "逐字稿")
        self.assertEqual(transcript["segments"], [], "plain text leaves the clip as one cue")

    def test_an_explicit_custom_admin_model_is_sent_to_gemini_unchanged(self):
        provider = ai._gemini_transcription_provider({
            "api_key": "admin-configured-key",
            "base_url": "https://generativelanguage.googleapis.com/v1beta",
            "model": "admin-entered-proprietary-model-v9",
            "model_is_explicit": True,
        })
        with mock.patch.object(ai, "_gemini_request", return_value=interaction_response("custom model transcript")) as request:
            ai._gemini_transcribe(provider, str(self.audio))
        self.assertEqual(request.call_args.args[2]["model"], "admin-entered-proprietary-model-v9")

    def test_a_reply_that_asks_for_the_clip_is_reported_as_missing_audio(self):
        with self.assertRaises(RuntimeError) as raised:
            self.transcribe(interaction_response("請提供音訊檔案或連結。"))
        self.assertEqual(str(raised.exception), ai.MISSING_AUDIO_HINT)

    def test_a_transcript_mentioning_audio_is_not_mistaken_for_a_refusal(self):
        words = [word("請提供音訊檔案", 0.1, 1.2)]
        transcript = ai._gemini_transcript(interaction_response("請提供音訊檔案", words))
        self.assertEqual(transcript["text"], "請提供音訊檔案")
        self.assertEqual(len(transcript["segments"]), 1, "annotated words are a real transcript")

    def test_a_long_run_of_speech_is_split_into_cue_sized_segments(self):
        words = [word(f"w{index}", index * 0.5, index * 0.5 + 0.4) for index in range(30)]
        transcript = ai._gemini_transcript(interaction_response(" ".join(item["text"] for item in words), words))
        segments = transcript["segments"]
        self.assertGreater(len(segments), 1)
        for segment in segments:
            self.assertLessEqual(segment["end"] - segment["start"], ai.GEMINI_SEGMENT_MAX_SECONDS)
            self.assertLessEqual(ai._display_width(segment["text"]), ai.GEMINI_SEGMENT_MAX_WIDTH)
        self.assertEqual(
            " ".join(segment["text"] for segment in segments),
            " ".join(item["text"] for item in words),
            "no word is dropped when a cue is closed",
        )

    def test_readable_cues_close_at_a_natural_boundary_after_the_target_width(self):
        phrase = "This subtitle should stay readable at the sentence boundary."
        tokens = phrase.split() + ["Another", "sentence", "follows."]
        words = [word(token, index * 0.25, index * 0.25 + 0.2) for index, token in enumerate(tokens)]

        segments = ai._gemini_transcript(interaction_response(" ".join(tokens), words))["segments"]

        self.assertEqual([segment["text"] for segment in segments], [
            phrase,
            "Another sentence follows.",
        ])

    def test_full_width_text_uses_a_shorter_reading_width_budget(self):
        phrase = "字幕需要自然切分以利閱讀" * 2 + "清晰。"
        tokens = list(phrase) + list("後續內容。")
        words = [word(token, index * 0.1, index * 0.1 + 0.08) for index, token in enumerate(tokens)]

        segments = ai._gemini_transcript(interaction_response(phrase + "後續內容。", words))["segments"]

        self.assertEqual([segment["text"] for segment in segments], [phrase, "後續內容。"])

    def test_punctuation_stays_with_the_cue_at_the_width_limit(self):
        phrase = "字幕" * 17
        tokens = list(phrase + "。後續。")
        words = [word(token, index * 0.1, index * 0.1 + 0.08) for index, token in enumerate(tokens)]

        segments = ai._gemini_transcript(interaction_response("".join(tokens), words))["segments"]

        self.assertTrue(segments[0]["text"].endswith("。"))
        self.assertLessEqual(ai._display_width(segments[0]["text"]), ai.GEMINI_SEGMENT_MAX_WIDTH + 2)

    def test_the_outputs_envelope_is_understood_as_well(self):
        transcript = ai._gemini_transcript({
            "outputs": [{"type": "text", "text": "hi", "annotations": [word("hi", 0, 0.5)]}],
        })
        self.assertEqual(transcript["text"], "hi")
        self.assertEqual(transcript["segments"], [{
            "start": 0.0, "end": 0.5, "text": "hi",
            "words": [{"text": "hi", "start": 0.0, "end": 0.5}],
        }])

    def test_an_empty_interaction_is_rejected(self):
        with self.assertRaises(RuntimeError) as error:
            ai._gemini_transcript({"steps": []})
        self.assertIn("沒有回傳文字", str(error.exception))


class FakeLiveClose(Exception):
    """What the websockets client raises once the server closes the session."""

    def __init__(self, code):
        super().__init__(f"closed with {code}")
        self.rcvd = types.SimpleNamespace(code=code)


class FakeLiveConnection:
    """A Live API socket that plays back canned frames and records the request.

    The server only answers once the client sends ``audioStreamEnd``, so until
    then a read simply times out, exactly as an idle real socket would.
    """

    def __init__(self, frames, close_code=1000, setup=None):
        self.frames = list(frames)
        self.setup = {"setupComplete": {}} if setup is None else setup
        self.close_code = close_code
        self.sent = []
        self.closed = False
        self.ended = False

    def recv(self, timeout=None):
        if self.setup is not None:
            frame, self.setup = self.setup, None
            return json.dumps(frame, ensure_ascii=False)
        if not self.ended:
            raise TimeoutError
        if self.frames:
            return json.dumps(self.frames.pop(0), ensure_ascii=False)
        raise FakeLiveClose(self.close_code)

    def send(self, raw):
        message = json.loads(raw)
        self.sent.append(message)
        if message.get("realtimeInput", {}).get("audioStreamEnd"):
            self.ended = True

    def close(self):
        self.closed = True

    def audio(self):
        return [
            base64.b64decode(message["realtimeInput"]["audio"]["data"])
            for message in self.sent
            if isinstance(message.get("realtimeInput", {}).get("audio"), dict)
        ]


def live_wav(seconds, rate=16000):
    buffer = io.BytesIO()
    with wave.open(buffer, "wb") as clip:
        clip.setnchannels(1)
        clip.setsampwidth(2)
        clip.setframerate(rate)
        clip.writeframes(b"\x01\x00" * int(rate * seconds))
    return buffer.getvalue()


def live_transcript(text, start=None, end=None, language=""):
    final = {"text": text}
    if start is not None:
        final["startOffset"] = f"{start}s"
    if end is not None:
        final["endOffset"] = f"{end}s"
    if language:
        final["languageCode"] = language
    return {"serverContent": {"inputTranscription": final}}


class GeminiLiveTranscriptionTests(unittest.TestCase):
    """The ``-transcribe-live`` model streams the clip over the Live API socket."""

    ENV = dict(GEMINI_ENV, VIDORA_TRANSCRIPTION_MODEL="gemini-3.5-transcribe-live")

    def setUp(self):
        ai._GEMINI_GATEWAYS.clear()
        self.addCleanup(ai._GEMINI_GATEWAYS.clear)
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.audio = Path(directory.name) / "speech.wav"
        self.audio.write_bytes(live_wav(0.64))

    def transcribe(self, connection, language="", env=None):
        with mock.patch.dict(os.environ, env or self.ENV, clear=True), \
                mock.patch.object(ai, "_live_connect", return_value=connection) as connect, \
                mock.patch.object(ai, "_gemini_request", side_effect=AssertionError("unary API used")):
            transcript = ai.transcribe_audio(str(self.audio), language)
        return transcript, connect

    def test_a_live_model_streams_the_clip_and_returns_its_turns(self):
        connection = FakeLiveConnection([
            live_transcript("hello world", 0.0, 0.9),
        ])

        transcript, connect = self.transcribe(connection)

        url = connect.call_args.args[0]
        self.assertEqual(
            url,
            "wss://generativelanguage.googleapis.com/ws/"
            "google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"
            "?key=gemini-key",
        )
        self.assertEqual(connection.sent[0], {"setup": {
            "model": "models/gemini-3.5-transcribe-live",
            "generationConfig": {"responseModalities": ["TEXT"]},
            "inputAudioTranscription": {},
        }}, "audio waits for setupComplete")
        chunks = connection.audio()
        self.assertEqual([len(chunk) for chunk in chunks], [3200] * 6 + [1280],
                         "100 ms of 16 kHz mono PCM per chunk")
        self.assertTrue(all(
            message["realtimeInput"]["audio"]["mimeType"] == "audio/pcm;rate=16000"
            for message in connection.sent if isinstance(message.get("realtimeInput", {}).get("audio"), dict)
        ))
        self.assertEqual(connection.sent[-1], {"realtimeInput": {"audioStreamEnd": True}})
        self.assertEqual(transcript["text"], "hello world")
        self.assertEqual(transcript["language"], "")
        self.assertTrue(transcript["segments"], "a transcript with a time span becomes cues")
        self.assertNotIn("words", transcript["segments"][0],
                         "the Live API reports no word timings, so none may be invented")
        self.assertTrue(connection.closed)

    def test_a_forced_language_is_sent_and_reported_back(self):
        self.audio.write_bytes(live_wav(2.0))
        connection = FakeLiveConnection([
            live_transcript("你好世界", 0.0, 2.0, "cmn-Hans-CN"),
        ])

        transcript, _ = self.transcribe(connection, language="zh")

        self.assertEqual(
            connection.sent[0]["setup"]["inputAudioTranscription"],
            {"languageCodes": ["cmn-Hans-CN"]},
        )
        self.assertEqual(transcript["language"], "zh")

    def test_reported_turn_offsets_define_the_cue_times(self):
        self.audio.write_bytes(live_wav(4.0))
        connection = FakeLiveConnection([
            live_transcript("你好世界", 0.0, 2.0),
            live_transcript("Hello there", 2.0, 4.0),
        ])

        transcript, _ = self.transcribe(connection)

        self.assertEqual(
            [(segment["start"], segment["end"], segment["text"]) for segment in transcript["segments"]],
            [(0.0, 2.0, "你好世界"), (2.0, 4.0, "Hello there")],
        )
        self.assertEqual(transcript["text"], "你好世界\nHello there")

    def test_turns_without_offsets_share_the_clip_by_length(self):
        self.audio.write_bytes(live_wav(4.0))
        connection = FakeLiveConnection([
            live_transcript("aa"),
            live_transcript("bbbbbb"),
        ])

        transcript, _ = self.transcribe(connection)

        segments = transcript["segments"]
        self.assertEqual([segment["text"] for segment in segments], ["aa", "bbbbbb"])
        self.assertEqual(segments[0]["start"], 0.0)
        self.assertEqual(segments[0]["end"], 1.0, "two characters of eight take a quarter")
        self.assertEqual(segments[1]["start"], 1.0)
        self.assertEqual(segments[1]["end"], 4.0, "the estimate covers the whole clip")
        spans = [(item["start"], item["end"]) for item in segments]
        self.assertEqual(spans, sorted(spans))

    def test_interim_transcriptions_are_ignored(self):
        connection = FakeLiveConnection([
            {"serverContent": {"interimInputTranscription": {"text": "hel"}}},
            {"serverContent": {"interimInputTranscription": {"text": "hello"}}},
        ])

        with self.assertRaises(RuntimeError) as raised:
            self.transcribe(connection)

        self.assertEqual(str(raised.exception), "Gemini Live 轉錄服務沒有回傳文字，請稍後重試。")

    def test_a_server_error_is_reported_without_the_key(self):
        connection = FakeLiveConnection([
            {"error": {"code": 400, "message": "rejected wss://host/ws?key=gemini-key"}},
        ])

        with self.assertRaises(RuntimeError) as raised:
            self.transcribe(connection)

        message = str(raised.exception)
        self.assertTrue(message.startswith("Gemini Live 轉錄失敗"), message)
        self.assertNotIn("gemini-key", message)
        self.assertIn("***", message)

    def test_a_missing_websocket_path_is_retried_without_the_mount_prefix(self):
        connection = FakeLiveConnection([
            live_transcript("hi", 0.0, 0.5),
        ])
        attempts = []

        def connect(url, **options):
            attempts.append(url)
            if len(attempts) == 1:
                raise ai._LiveHttpError(404)
            return connection

        env = dict(
            self.ENV,
            VIDORA_TRANSCRIPTION_BASE_URL="https://gateway.example/proxy/v1beta",
        )
        with mock.patch.dict(os.environ, env, clear=True), \
                mock.patch.object(ai, "_live_connect", side_effect=connect), \
                mock.patch.object(ai, "_gemini_request", side_effect=AssertionError("unary API used")):
            transcript = ai.transcribe_audio(str(self.audio), "")

        self.assertEqual(len(attempts), 2)
        self.assertTrue(attempts[0].startswith(
            "wss://gateway.example/proxy/v1beta/ws/"
            "google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent",
        ), attempts[0])
        self.assertTrue(attempts[1].startswith(
            "wss://gateway.example/ws/"
            "google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent",
        ), attempts[1])
        self.assertEqual(transcript["text"], "hi")

    def test_a_rejected_handshake_reports_the_auth_hint(self):
        with mock.patch.dict(os.environ, self.ENV, clear=True), \
                mock.patch.object(ai, "_live_connect", side_effect=ai._LiveHttpError(403)), \
                mock.patch.object(ai, "_gemini_request", side_effect=AssertionError("unary API used")):
            with self.assertRaises(RuntimeError) as raised:
                ai.transcribe_audio(str(self.audio), "")

        self.assertIn("HTTP 403", str(raised.exception))
        self.assertIn(ai.AUTH_FAILURE_HINT, str(raised.exception))

    def test_the_endpoint_is_never_used_by_the_unary_payload(self):
        provider = ai._gemini_transcription_provider({
            "api_key": "admin-configured-key",
            "base_url": "https://generativelanguage.googleapis.com/v1beta",
            "model": "gemini-3.5-transcribe-live",
            "model_is_explicit": True,
        })
        connection = FakeLiveConnection([
            live_transcript("hi", 0.0, 0.5),
        ])
        with mock.patch.object(ai, "_live_connect", return_value=connection):
            ai._gemini_transcribe(provider, str(self.audio))

        self.assertEqual(connection.sent[0]["setup"]["model"], "models/gemini-3.5-transcribe-live")

    def test_a_connection_that_ends_without_final_text_is_reported(self):
        with self.assertRaises(RuntimeError) as raised:
            self.transcribe(FakeLiveConnection([]))

        self.assertEqual(str(raised.exception), "Gemini Live 轉錄服務沒有回傳文字，請稍後重試。")

    def test_an_abnormal_close_without_final_text_is_reported(self):
        with self.assertRaises(RuntimeError) as raised:
            self.transcribe(FakeLiveConnection([], close_code=1011))

        self.assertIn("Gemini Live 轉錄連線中斷", str(raised.exception))


class GatewayTranscriptionTests(unittest.TestCase):
    """A proxy may offer only the native Gemini API, not /audio/transcriptions."""

    AUDIO = b"RIFFgateway-clip"

    def setUp(self):
        ai._GEMINI_GATEWAYS.clear()
        self.addCleanup(ai._GEMINI_GATEWAYS.clear)
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.audio = Path(directory.name) / "speech.wav"
        self.audio.write_bytes(self.AUDIO)

    @staticmethod
    def env(**extra):
        return dict(
            {"VIDORA_CHAT_API_KEY": "proxy-key", "VIDORA_CHAT_BASE_URL": "https://proxy.example/v1"},
            **extra,
        )

    @staticmethod
    def not_found(url):
        error = urllib.error.HTTPError(url, 404, "Not Found", {}, io.BytesIO(b""))
        try:
            raise RuntimeError(ai._http_error_message(404)) from error
        except RuntimeError as wrapped:
            return wrapped

    def respond(self, request, timeout=120, retry=True):
        if request.full_url.endswith("/audio/transcriptions"):
            raise self.not_found(request.full_url)
        return {}, json.dumps(interaction_response("代理逐字稿")).encode("utf-8")

    def test_a_missing_endpoint_falls_back_to_the_native_api(self):
        with mock.patch.dict(os.environ, self.env(), clear=True), \
                mock.patch.object(ai, "_open", side_effect=self.respond) as opened:
            transcript = ai.transcribe_audio(str(self.audio), "zh")
        self.assertEqual(transcript["text"], "代理逐字稿")
        self.assertEqual(
            [call.args[0].full_url for call in opened.call_args_list],
            ["https://proxy.example/v1/audio/transcriptions", "https://proxy.example/v1beta/interactions"],
            "the gateway answers /v1beta, not the /v1 its OpenAI layer uses",
        )
        payload = json.loads(opened.call_args_list[1].args[0].data)
        self.assertEqual(payload["model"], ai.GEMINI_TRANSCRIPTION_MODEL)
        self.assertEqual(payload["input"], [{
            "type": "user_input",
            "content": [{
                "type": "audio",
                "data": base64.b64encode(self.AUDIO).decode("ascii"),
                "mime_type": "audio/wav",
            }],
        }])
        self.assertIn("https://proxy.example/v1", ai._GEMINI_GATEWAYS)

    def test_a_remembered_gateway_skips_the_missing_endpoint(self):
        ai._GEMINI_GATEWAYS.add("https://proxy.example/v1")
        with mock.patch.dict(os.environ, self.env(), clear=True), \
                mock.patch.object(ai, "_open", side_effect=self.respond) as opened:
            ai.transcribe_audio(str(self.audio))
        self.assertEqual(
            [call.args[0].full_url for call in opened.call_args_list],
            ["https://proxy.example/v1beta/interactions"],
            "the clip after the first one goes straight to the endpoint that works",
        )

    def test_a_gemini_model_name_selects_the_native_api_behind_a_proxy(self):
        env = self.env(VIDORA_TRANSCRIPTION_MODEL="gemini-3.5-transcribe")
        with mock.patch.dict(os.environ, env, clear=True), \
                mock.patch.object(ai, "_open", side_effect=self.respond) as opened:
            ai.transcribe_audio(str(self.audio))
        self.assertEqual(
            [call.args[0].full_url for call in opened.call_args_list],
            ["https://proxy.example/v1beta/interactions"],
        )
        self.assertNotIn("https://proxy.example/v1", ai._GEMINI_GATEWAYS)

    def test_an_explicit_gemini_format_reaches_the_gateway_root(self):
        env = self.env(VIDORA_TRANSCRIPTION_PROTOCOL="gemini")

        def respond(request, timeout=120, retry=True):
            if request.full_url.endswith("/v1/interactions"):
                raise self.not_found(request.full_url)
            return {}, json.dumps(interaction_response("hi")).encode("utf-8")

        with mock.patch.dict(os.environ, env, clear=True), \
                mock.patch.object(ai, "_open", side_effect=respond) as opened:
            transcript = ai.transcribe_audio(str(self.audio))
        self.assertEqual(transcript["text"], "hi")
        self.assertEqual(
            [call.args[0].full_url for call in opened.call_args_list],
            ["https://proxy.example/v1/interactions", "https://proxy.example/v1beta/interactions"],
        )

    def test_two_missing_endpoints_report_the_missing_transcription_endpoint(self):
        def respond(request, timeout=120, retry=True):
            raise self.not_found(request.full_url)

        with mock.patch.dict(os.environ, self.env(), clear=True), \
                mock.patch.object(ai, "_open", side_effect=respond) as opened:
            with self.assertRaises(RuntimeError) as error:
                ai.transcribe_audio(str(self.audio))
        message = str(error.exception)
        self.assertIn("AI 服務回應 404", message)
        self.assertIn(ai.TRANSCRIPTION_NOT_FOUND_HINT, message)
        self.assertEqual(
            [call.args[0].full_url for call in opened.call_args_list],
            ["https://proxy.example/v1/audio/transcriptions", "https://proxy.example/v1beta/interactions"],
            "the gateway root is tried once, and only after the OpenAI endpoint",
        )

    def test_an_explicit_openai_format_never_falls_back(self):
        env = self.env(VIDORA_TRANSCRIPTION_PROTOCOL="openai")

        def respond(request, timeout=120, retry=True):
            raise self.not_found(request.full_url)

        with mock.patch.dict(os.environ, env, clear=True), \
                mock.patch.object(ai, "_open", side_effect=respond) as opened:
            with self.assertRaises(RuntimeError) as error:
                ai.transcribe_audio(str(self.audio))
        self.assertIn(ai.TRANSCRIPTION_NOT_FOUND_HINT, str(error.exception))
        self.assertEqual(
            [call.args[0].full_url for call in opened.call_args_list],
            ["https://proxy.example/v1/audio/transcriptions"],
            "a format chosen by hand is never second-guessed",
        )

    def test_a_failed_native_retry_keeps_the_missing_endpoint_message(self):
        def respond(request, timeout=120, retry=True):
            if request.full_url.endswith("/audio/transcriptions"):
                raise self.not_found(request.full_url)
            raise RuntimeError("AI 服務回應 500；供應商回應內容未保存。")

        with mock.patch.dict(os.environ, self.env(), clear=True), \
                mock.patch.object(ai, "_open", side_effect=respond):
            with self.assertRaises(RuntimeError) as error:
                ai.transcribe_audio(str(self.audio))
        message = str(error.exception)
        self.assertIn("AI 服務回應 404", message)
        self.assertNotIn("500", message)


class TranslateBatchTests(unittest.TestCase):
    SEGMENTS = [{"source_text": "Hello"}, {"source_text": "World"}]

    def translate(self, reply, segments=None):
        with mock.patch.object(ai, "complete", return_value=reply):
            return ai.translate_batch(segments or self.SEGMENTS, [])

    def test_translations_come_back_in_order_and_stripped(self):
        reply = json.dumps({"translations": [{"id": 1, "text": " 世界 "}, {"id": 0, "text": "你好"}]})
        self.assertEqual(self.translate(reply), ["你好", "世界"])

    def test_a_code_fenced_reply_is_parsed(self):
        reply = "```json\n" + json.dumps(
            {"translations": [{"id": 0, "text": "你好"}, {"id": 1, "text": "世界"}]}
        ) + "\n```"
        self.assertEqual(self.translate(reply), ["你好", "世界"])

    def test_an_invisible_prefix_is_ignored(self):
        payload = json.dumps({"translations": [{"id": 0, "text": "你好"}, {"id": 1, "text": "世界"}]})
        for prefix, suffix in (("\ufeff", ""), ("\u200b", ""), ("\u2060", "\u200b")):
            with self.subTest(prefix=repr(prefix), suffix=repr(suffix)):
                self.assertEqual(self.translate(prefix + payload + suffix), ["你好", "世界"])

    def test_prose_around_the_object_is_ignored(self):
        payload = json.dumps({"translations": [{"id": 0, "text": "你好"}, {"id": 1, "text": "世界"}]})
        self.assertEqual(self.translate(f"以下是翻譯結果：\n{payload}\n希望有幫助。"), ["你好", "世界"])

    def test_prompt_keeps_each_translation_within_its_timed_caption(self):
        reply = json.dumps({"translations": [{"id": 0, "text": "第一段"}, {"id": 1, "text": "第二段"}]})
        segments = [{"source_text": "A sentence fragment"}, {"source_text": "the sentence continues"}]
        with mock.patch.object(ai, "complete", return_value=reply) as complete:
            ai.translate_batch(segments, [], preceding_context="Earlier context")
        prompt = complete.call_args.args[0][1]["content"]
        self.assertIn("每個 id 都有自己的字幕時間，只翻譯該 id 的原文", prompt)
        self.assertIn("前文僅供判斷人名、指涉和用詞", prompt)
        self.assertIn("若原文是不完整語句，只翻譯該片段，不自行補完", prompt)
        self.assertIn("通常以約 20 個中文字為目標", prompt)

    def test_a_missing_id_is_named_with_the_raw_reply(self):
        reply = json.dumps({"translations": [{"id": 0, "text": "你好"}]})
        with self.assertRaises(ai.TranslationFormatError) as error:
            self.translate(reply)
        self.assertIsInstance(error.exception, RuntimeError)
        self.assertIn("未依序回傳所有字幕", str(error.exception))
        self.assertIn("預期 2 筆，收到 1 筆", str(error.exception))
        self.assertIn("缺少 id：1", str(error.exception))
        self.assertIn("預期字幕數：2", error.exception.detail)
        self.assertIn(reply, error.exception.detail)

    def test_unexpected_and_duplicated_ids_are_reported(self):
        reply = json.dumps({"translations": [
            {"id": 0, "text": "你好"}, {"id": 0, "text": "你好嗎"}, {"id": 5, "text": "多餘"},
        ]})
        with self.assertRaises(ai.TranslationFormatError) as error:
            self.translate(reply)
        self.assertIn("缺少 id：1", str(error.exception))
        self.assertIn("多餘 id：5", str(error.exception))
        self.assertIn("重複的 id：0", error.exception.detail)
        self.assertIn("收到的 id（依回傳順序）：0, 0, 5", error.exception.detail)

    def test_a_long_list_of_missing_ids_is_summarised(self):
        segments = [{"source_text": f"line {index}"} for index in range(30)]
        with self.assertRaises(ai.TranslationFormatError) as error:
            self.translate(json.dumps({"translations": []}), segments)
        self.assertIn("等共 30 筆", str(error.exception))
        self.assertIn("收到的 id（依回傳順序）：（無）", error.exception.detail)

    def test_an_unparseable_reply_keeps_the_raw_text(self):
        with self.assertRaises(ai.TranslationFormatError) as error:
            self.translate("not json at all")
        self.assertIn("無法解析", str(error.exception))
        self.assertIn("JSONDecodeError", str(error.exception))
        self.assertIn("not json at all", error.exception.detail)

    def test_a_reply_of_the_wrong_shape_is_not_a_crash(self):
        for reply in ("[1, 2]", json.dumps({"translations": ["a", "b"]}), json.dumps({"translations": [{"id": "x", "text": "y"}]})):
            with self.subTest(reply=reply), self.assertRaises(ai.TranslationFormatError):
                self.translate(reply)

    def test_an_empty_reply_is_marked_blank(self):
        with self.assertRaises(ai.TranslationFormatError) as error:
            self.translate("")
        self.assertIn("（空白）", error.exception.detail)

    def test_the_raw_reply_is_clipped(self):
        reply = json.dumps({"translations": [{"id": 0, "text": "x" * (ai.TRANSLATION_RAW_LIMIT * 2)}]})
        with self.assertRaises(ai.TranslationFormatError) as error:
            self.translate(reply)
        self.assertIn("已截斷", error.exception.detail)
        self.assertIn(f"共 {len(reply)} 字元", error.exception.detail)
        self.assertLess(len(error.exception.detail), ai.TRANSLATION_RAW_LIMIT + 500)


class TranslateCueBatchTests(unittest.TestCase):
    SEGMENTS = [
        {"id": 513, "source_text": "Hello", "start_ms": 0, "end_ms": 1000, "word_timings": []},
        {"id": 514, "source_text": "World", "start_ms": 1000, "end_ms": 2000, "word_timings": []},
    ]

    @staticmethod
    def reply(prefix="", suffix=""):
        payload = json.dumps({"translations": [
            {"id": 513, "text": "你好"}, {"id": 514, "text": "世界"},
        ]})
        return prefix + payload + suffix

    def translate(self, raw, segments=None):
        with mock.patch.object(ai, "complete", return_value=raw):
            return ai.translate_cue_batch(segments or self.SEGMENTS, [])

    @staticmethod
    def requested_ids(call):
        prompt = call.args[0][1]["content"]
        return [item["id"] for item in json.loads(prompt.split("待翻譯片段：\n")[1])]

    def test_a_fenced_reply_is_parsed(self):
        result = self.translate(self.reply("```json\n", "\n```"))
        self.assertEqual([item["text"] for item in result], ["你好", "世界"])

    def test_an_invisible_prefix_is_ignored(self):
        result = self.translate(self.reply("\u200b"))
        self.assertEqual([item["text"] for item in result], ["你好", "世界"])

    def test_the_detail_names_the_actual_cue_ids(self):
        with self.assertRaises(ai.TranslationFormatError) as error:
            self.translate("not json")
        self.assertIn("預期字幕數：2（id 513, 514）", error.exception.detail)

    def test_missing_ids_are_reported_as_missing_not_blank(self):
        reply = json.dumps({"translations": [{"id": 513, "text": "你好"}]})
        with self.assertRaises(ai.TranslationFormatError) as error:
            self.translate(reply)
        self.assertIn("缺少的 id：514", error.exception.detail)
        self.assertIn("空白譯文的 id：（無）", error.exception.detail)

    def test_a_blank_and_a_skipped_cue_are_both_requested_again(self):
        first = json.dumps({"translations": [{"id": 513, "text": ""}]})
        retry = json.dumps({"translations": [
            {"id": 513, "text": "你好"}, {"id": 514, "text": "世界"},
        ]})
        with mock.patch.object(ai, "complete", side_effect=[first, retry]) as complete:
            result = ai.translate_cue_batch(self.SEGMENTS, [])
        self.assertEqual([item["text"] for item in result], ["你好", "世界"])
        self.assertEqual(complete.call_count, 2)
        self.assertEqual(self.requested_ids(complete.call_args_list[1]), [513, 514])

    def test_a_blank_translation_is_requested_again(self):
        first = json.dumps({"translations": [
            {"id": 513, "text": "你好"}, {"id": 514, "text": "  "},
        ]})
        retry = json.dumps({"translations": [{"id": 514, "text": "世界"}]})
        with mock.patch.object(ai, "complete", side_effect=[first, retry]) as complete:
            result = ai.translate_cue_batch(self.SEGMENTS, [])
        self.assertEqual([item["text"] for item in result], ["你好", "世界"])
        self.assertEqual(complete.call_count, 2)
        self.assertEqual(self.requested_ids(complete.call_args_list[1]), [514])

    def test_a_persistently_blank_cue_falls_back_to_plain_translation(self):
        first = json.dumps({"translations": [
            {"id": 513, "text": "你好"}, {"id": 514, "text": ""},
        ]})
        blank_retry = json.dumps({"translations": [{"id": 514, "text": ""}]})
        fallback = json.dumps({"translations": [{"id": 514, "text": "世界"}]})
        with mock.patch.object(
            ai, "complete", side_effect=[first, blank_retry, blank_retry, fallback],
        ) as complete:
            result = ai.translate_cue_batch(self.SEGMENTS, [])
        self.assertEqual([item["text"] for item in result], ["你好", "世界"])
        self.assertEqual(complete.call_count, 2 + ai.TRANSLATION_RETRY_LIMIT)
        fallback_prompt = complete.call_args.args[0][1]["content"]
        self.assertIn("待翻譯片段：", fallback_prompt)
        self.assertIn('"text": "World"', fallback_prompt)
        self.assertEqual(result[1]["cues"], [{
            "text": "世界", "start_ms": 1000, "end_ms": 2000,
            "source_segment_ids": [514], "source_word_ranges": [],
        }])

    def test_reported_blank_from_a_full_batch_is_recovered_with_plain_translation(self):
        segments = [
            {"id": index, "source_text": f"line {index}", "start_ms": index * 1000,
             "end_ms": (index + 1) * 1000, "word_timings": []}
            for index in range(752, 772)
        ]
        first = json.dumps({"translations": [
            {"id": index, "text": "isCompositeError" if index == 759 else f"譯文{index}"}
            for index in range(752, 771)
        ] + [{"id": 771, "text": ""}]})
        failed_retry = json.dumps({"translations": [
            {"id": 759, "text": "isCompositeError"}, {"id": 771, "text": ""},
        ]})
        fallback = json.dumps({"translations": [{"id": 771, "text": "最後一句"}]})
        with mock.patch.object(
            ai, "complete", side_effect=[first, failed_retry, failed_retry, fallback],
        ) as complete:
            result = ai.translate_cue_batch(segments, [])
        self.assertEqual(len(result), 20)
        self.assertEqual(result[7]["text"], "isCompositeError")
        self.assertEqual(result[-1]["text"], "最後一句")
        self.assertEqual(complete.call_count, 2 + ai.TRANSLATION_RETRY_LIMIT)
        fallback_items = json.loads(
            complete.call_args.args[0][1]["content"].split("待翻譯片段：\n")[1]
        )
        self.assertEqual([item["id"] for item in fallback_items], [771])

    def test_blank_translations_that_stay_blank_are_all_reported(self):
        reply = json.dumps({"translations": [
            {"id": 513, "text": " "}, {"id": 514, "text": ""},
        ]})
        with mock.patch.object(ai, "complete", return_value=reply) as complete:
            with self.assertRaises(ai.TranslationFormatError) as error:
                ai.translate_cue_batch(self.SEGMENTS, [])
        self.assertEqual(complete.call_count, 2 + ai.TRANSLATION_RETRY_LIMIT)
        self.assertIn("空白字幕 id：513, 514", str(error.exception))
        self.assertIn("空白譯文的 id：513, 514", error.exception.detail)

    def test_a_retry_cannot_fill_an_id_it_was_not_asked_for(self):
        first = json.dumps({"translations": [
            {"id": 513, "text": "你好"}, {"id": 514, "text": ""},
        ]})
        retry = json.dumps({"translations": [
            {"id": 513, "text": "別人的"}, {"id": 514, "text": "世界"},
        ]})
        with mock.patch.object(ai, "complete", side_effect=[first, retry]):
            result = ai.translate_cue_batch(self.SEGMENTS, [])
        self.assertEqual([item["text"] for item in result], ["你好", "世界"])

    def test_a_cue_without_source_text_is_not_sent_to_the_model(self):
        segments = [
            self.SEGMENTS[0],
            {"id": 514, "source_text": "   ", "start_ms": 1000, "end_ms": 2000, "word_timings": []},
        ]
        reply = json.dumps({"translations": [{"id": 513, "text": "你好"}]})
        with mock.patch.object(ai, "complete", return_value=reply) as complete:
            result = ai.translate_cue_batch(segments, [])
        self.assertEqual([item["text"] for item in result], ["你好", ""])
        self.assertEqual(self.requested_ids(complete.call_args_list[0]), [513])

    def test_word_fragments_map_back_to_source_times(self):
        segments = [{
            "id": 513, "source_text": "Hello world", "start_ms": 100, "end_ms": 1100,
            "word_timings": [
                {"text": "Hello", "start_ms": 100, "end_ms": 500},
                {"text": "world", "start_ms": 500, "end_ms": 1100},
            ],
        }]
        reply = json.dumps({"translations": [{
            "id": 513, "text": "你好 世界",
            "fragments": [
                {"text": "你好", "word_start": 0, "word_end": 0},
                {"text": "世界", "word_start": 1, "word_end": 1},
            ],
        }]})
        result = self.translate(reply, segments)[0]
        self.assertEqual(result["text"], "你好世界")
        self.assertEqual(
            [(cue["start_ms"], cue["end_ms"]) for cue in result["cues"]],
            [(100, 500), (500, 1100)],
        )


class ShortReplyRecoveryTests(unittest.TestCase):
    SEGMENTS = [{"source_text": f"line {index}"} for index in range(4)]

    @staticmethod
    def reply(*pairs):
        return json.dumps({"translations": [{"id": index, "text": text} for index, text in pairs]})

    @staticmethod
    def requested_ids(call):
        prompt = call.args[0][1]["content"]
        return [item["id"] for item in json.loads(prompt.split("待翻譯片段：\n")[1])]

    def translate(self, replies, segments=None):
        with mock.patch.object(ai, "complete", side_effect=replies) as complete:
            result = ai.translate_batch(segments or self.SEGMENTS, [])
        return result, complete

    def test_missing_and_truncated_subtitles_are_requested_again(self):
        first = self.reply((0, "零"), (1, "一"), (2, "二..."))
        retry = self.reply((2, "二"), (3, "三"))
        result, complete = self.translate([first, retry])
        self.assertEqual(result, ["零", "一", "二", "三"])
        self.assertEqual(complete.call_count, 2)
        self.assertEqual(self.requested_ids(complete.call_args_list[1]), [2, 3])

    def test_the_truncated_text_is_kept_when_the_retry_leaves_it_out(self):
        first = self.reply((0, "零"), (1, "一"), (2, "二"))
        retry = self.reply((3, "三"))
        result, complete = self.translate([first, retry])
        self.assertEqual(result, ["零", "一", "二", "三"])
        self.assertEqual(complete.call_count, 2)

    def test_a_blank_initial_translation_is_requested_again(self):
        first = self.reply((0, "零"), (1, "一"), (2, "  "), (3, "三"))
        retry = self.reply((2, "二"))
        result, complete = self.translate([first, retry])
        self.assertEqual(result, ["零", "一", "二", "三"])
        self.assertEqual(complete.call_count, 2)
        self.assertEqual(self.requested_ids(complete.call_args_list[1]), [2, 3])

    def test_a_blank_translation_that_stays_blank_is_reported(self):
        first = self.reply((0, "零"), (1, "一"), (2, "  "), (3, "三"))
        with mock.patch.object(ai, "complete", return_value=first):
            with self.assertRaises(ai.TranslationFormatError) as error:
                ai.translate_batch(self.SEGMENTS, [])
        self.assertIn("空白譯文 id：2", str(error.exception))
        self.assertIn("空白譯文的 id：2", error.exception.detail)

    def test_a_partial_retry_is_followed_by_another_round(self):
        first = self.reply((0, "零"))
        second = self.reply((1, "一"), (2, "二"))
        third = self.reply((3, "三"))
        result, complete = self.translate([first, second, third])
        self.assertEqual(result, ["零", "一", "二", "三"])
        self.assertEqual(complete.call_count, 3)
        self.assertEqual(self.requested_ids(complete.call_args_list[1]), [0, 1, 2, 3])
        self.assertEqual(self.requested_ids(complete.call_args_list[2]), [3])

    def test_a_retry_cannot_fill_ids_it_was_not_asked_for(self):
        first = self.reply((0, "零"), (1, "一"), (2, "二"))
        retry = self.reply((0, "別人的"), (3, "三"))
        result, _ = self.translate([first, retry])
        self.assertEqual(result, ["零", "一", "二", "三"])

    def test_a_blank_retry_text_does_not_count(self):
        first = self.reply((0, "零"), (1, "一"), (2, "二"))
        with mock.patch.object(ai, "complete", side_effect=[first] + [self.reply((3, "  "))] * ai.TRANSLATION_RETRY_LIMIT):
            with self.assertRaises(ai.TranslationFormatError) as error:
                ai.translate_batch(self.SEGMENTS, [])
        self.assertIn("缺少 id：3", str(error.exception))

    def test_giving_up_reports_the_first_reply(self):
        first = self.reply((0, "零"), (1, "一"), (2, "二"))
        with mock.patch.object(ai, "complete", return_value=first) as complete:
            with self.assertRaises(ai.TranslationFormatError) as error:
                ai.translate_batch(self.SEGMENTS, [])
        self.assertEqual(complete.call_count, 1 + ai.TRANSLATION_RETRY_LIMIT)
        self.assertIn("預期 4 筆，收到 3 筆；缺少 id：3", str(error.exception))
        self.assertIn("收到的 id（依回傳順序）：0, 1, 2", error.exception.detail)
        self.assertIn(first, error.exception.detail)

    def test_an_unparseable_retry_stops_retrying_and_reports_the_first_reply(self):
        first = self.reply((0, "零"), (1, "一"), (2, "二"))
        with mock.patch.object(ai, "complete", side_effect=[first, "not json"]) as complete:
            with self.assertRaises(ai.TranslationFormatError) as error:
                ai.translate_batch(self.SEGMENTS, [])
        self.assertEqual(complete.call_count, 2)
        self.assertIn("未依序回傳所有字幕", str(error.exception))
        self.assertIn(first, error.exception.detail)

    def test_duplicated_or_unexpected_ids_are_not_retried(self):
        for reply in (
            self.reply((0, "零"), (0, "零"), (1, "一"), (2, "二")),
            self.reply((0, "零"), (1, "一"), (2, "二"), (9, "多餘")),
        ):
            with self.subTest(reply=reply), mock.patch.object(ai, "complete", return_value=reply) as complete:
                with self.assertRaises(ai.TranslationFormatError):
                    ai.translate_batch(self.SEGMENTS, [])
                self.assertEqual(complete.call_count, 1)

    def test_a_complete_reply_makes_a_single_request(self):
        reply = self.reply((0, "零"), (1, "一"), (2, "二"), (3, "三"))
        result, complete = self.translate([reply])
        self.assertEqual(result, ["零", "一", "二", "三"])
        self.assertEqual(complete.call_count, 1)


class OpenRetryTests(unittest.TestCase):
    """A lookup that failed before any byte left the machine is safe to repeat."""

    URL = "https://generativelanguage.googleapis.com/v1beta/interactions"

    @staticmethod
    def dns_failure():
        return urllib.error.URLError(socket.gaierror(-3, "Temporary failure in name resolution"))

    @staticmethod
    def success():
        response = mock.MagicMock()
        response.headers = {"x-goog-upload-url": "https://upload.example/session"}
        response.read.return_value = b"ok"
        context = mock.MagicMock()
        context.__enter__.return_value = response
        return context

    def open_with(self, outcomes, **kwargs):
        request = urllib.request.Request(self.URL)
        with mock.patch.object(ai.urllib.request, "urlopen", side_effect=outcomes) as urlopen, \
                mock.patch.object(ai.time, "sleep") as sleep:
            try:
                result = ai._open(request, **kwargs)
                error = None
            except RuntimeError as exc:
                result, error = None, exc
        return result, error, urlopen, sleep

    def test_a_transient_dns_failure_is_retried(self):
        result, error, urlopen, sleep = self.open_with([self.dns_failure(), self.success()])
        self.assertIsNone(error)
        self.assertEqual(result[1], b"ok")
        self.assertEqual(urlopen.call_count, 2)
        sleep.assert_called_once_with(ai.NETWORK_RETRY_DELAYS[0])

    def test_a_persistent_dns_failure_gives_up_with_a_hint(self):
        outcomes = [self.dns_failure() for _ in range(len(ai.NETWORK_RETRY_DELAYS) + 1)]
        _, error, urlopen, sleep = self.open_with(outcomes)
        self.assertEqual(urlopen.call_count, len(ai.NETWORK_RETRY_DELAYS) + 1)
        self.assertEqual([call.args[0] for call in sleep.call_args_list], list(ai.NETWORK_RETRY_DELAYS))
        message = str(error)
        self.assertIn("無法連線至 AI 服務", message)
        self.assertIn("generativelanguage.googleapis.com", message)
        self.assertIn("DNS", message)

    def test_a_refused_connection_is_retried(self):
        refused = urllib.error.URLError(ConnectionRefusedError(111, "Connection refused"))
        result, error, urlopen, _ = self.open_with([refused, self.success()])
        self.assertIsNone(error)
        self.assertEqual(urlopen.call_count, 2)

    def http_error(self, code, body=b"{}", headers=None):
        return urllib.error.HTTPError(self.URL, code, "error", headers or {}, io.BytesIO(body))

    def test_an_error_that_may_have_run_the_request_is_not_retried(self):
        _, error, urlopen, sleep = self.open_with([self.http_error(500, b"busy"), self.success()])
        self.assertEqual(urlopen.call_count, 1)
        sleep.assert_not_called()
        self.assertTrue(str(error).startswith("AI 服務回應 500"))
        self.assertNotIn(ai.AUTH_FAILURE_HINT, str(error))
        self.assertNotIn("busy", str(error))

    def test_a_rate_limited_request_is_retried(self):
        result, error, urlopen, sleep = self.open_with([self.http_error(429), self.success()])
        self.assertIsNone(error)
        self.assertEqual(result[1], b"ok")
        self.assertEqual(urlopen.call_count, 2)
        sleep.assert_called_once_with(ai.HTTP_RETRY_DELAYS[0])

    def test_a_service_unavailable_response_is_retried(self):
        result, error, urlopen, sleep = self.open_with([self.http_error(503), self.success()])
        self.assertIsNone(error)
        self.assertEqual(result[1], b"ok")
        self.assertEqual(urlopen.call_count, 2)
        sleep.assert_called_once_with(ai.HTTP_RETRY_DELAYS[0])

    def test_a_retry_after_hint_replaces_the_planned_wait(self):
        failure = self.http_error(429, headers={"Retry-After": "17"})
        _, error, urlopen, sleep = self.open_with([failure, self.success()])
        self.assertIsNone(error)
        self.assertEqual(urlopen.call_count, 2)
        sleep.assert_called_once_with(17.0)

    def test_a_retry_after_hint_is_capped(self):
        failure = self.http_error(429, headers={"Retry-After": "600"})
        _, error, _, sleep = self.open_with([failure, self.success()])
        self.assertIsNone(error)
        sleep.assert_called_once_with(ai.RETRY_AFTER_LIMIT_SECONDS)

    def test_a_provider_retry_delay_is_used_without_the_header(self):
        failure = self.http_error(429, b'{"error": {"details": [{"retryDelay": "23s"}]}}')
        _, error, _, sleep = self.open_with([failure, self.success()])
        self.assertIsNone(error)
        sleep.assert_called_once_with(23.0)

    def test_a_persistent_rate_limit_gives_up_with_a_hint(self):
        outcomes = [self.http_error(429) for _ in range(len(ai.HTTP_RETRY_DELAYS) + 1)]
        _, error, urlopen, sleep = self.open_with(outcomes)
        self.assertEqual(urlopen.call_count, len(ai.HTTP_RETRY_DELAYS) + 1)
        self.assertEqual([call.args[0] for call in sleep.call_args_list], list(ai.HTTP_RETRY_DELAYS))
        self.assertTrue(str(error).startswith("AI 服務回應 429"))
        self.assertIn(ai.RATE_LIMIT_HINT, str(error))
        self.assertNotIn(ai.AUTH_FAILURE_HINT, str(error))

    def test_an_authentication_failure_points_at_the_api_format(self):
        for code in (401, 403):
            with self.subTest(code=code):
                failure = urllib.error.HTTPError(
                    self.URL, code, "denied", {}, io.BytesIO(b"secret-provider-body")
                )
                _, error, urlopen, _ = self.open_with([failure])
                self.assertEqual(urlopen.call_count, 1)
                message = str(error)
                self.assertTrue(message.startswith(f"AI 服務回應 {code}"))
                self.assertIn(ai.AUTH_FAILURE_HINT, message)
                self.assertNotIn("secret-provider-body", message)

    def test_a_timeout_is_not_retried(self):
        timeout = urllib.error.URLError(TimeoutError("timed out"))
        _, error, urlopen, sleep = self.open_with([timeout, self.success()])
        self.assertEqual(urlopen.call_count, 1)
        sleep.assert_not_called()
        self.assertIn("AI 服務在 120 秒內未回應", str(error))
        self.assertNotIn("DNS", str(error))

    def test_a_socket_timeout_while_waiting_for_the_answer_is_explained(self):
        _, error, urlopen, sleep = self.open_with([TimeoutError("timed out")])
        self.assertEqual(urlopen.call_count, 1)
        sleep.assert_not_called()
        message = str(error)
        self.assertIn("AI 服務在 120 秒內未回應", message)
        self.assertNotIn("timed out", message)

    def test_a_connection_dropped_while_waiting_for_the_answer_is_explained(self):
        reset = ConnectionResetError(104, "Connection reset by peer")
        _, error, urlopen, sleep = self.open_with([reset])
        self.assertEqual(urlopen.call_count, 1)
        sleep.assert_not_called()
        self.assertIn("無法連線至 AI 服務", str(error))

    def test_retry_can_be_switched_off(self):
        for failure in (self.dns_failure(), self.http_error(429)):
            with self.subTest(failure=failure):
                _, error, urlopen, sleep = self.open_with([failure, self.success()], retry=False)
                self.assertEqual(urlopen.call_count, 1)
                sleep.assert_not_called()
                self.assertIsNotNone(error)


if __name__ == "__main__":
    unittest.main()
