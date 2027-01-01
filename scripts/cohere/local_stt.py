"""Private, offline Cohere Transcribe 2 endpoint for Vidora. One Metal worker."""
import argparse
import hmac
import io
import ipaddress
import json
import os
import wave
from email import policy
from email.parser import BytesParser
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

from voting import BLACKBEAR, BLACKBEAR_NAME, COHERE_NAME as MODEL, LABELS, QWEN, QWEN_NAME, Ears, chinese, sentences, vote

DEFAULT_PATH = Path(__file__).resolve().parents[2] / "data" / MODEL.split("/")[-1]
LANGUAGES = "ar de el en es fr it ja ko nl pl pt vi zh".split()
MAX_BODY = 8 * 1024 * 1024  # 240 s of mono PCM plus multipart headers


def load_model(path):
    from mlx_audio.stt import load
    path = Path(path).resolve(strict=True)
    config = json.loads((path / "config.json").read_text())
    if (config.get("model_type") != "cohere_asr_v2" or config.get("dtype") != "bfloat16"
            or "quantization" in config):
        raise ValueError("請選擇 Cohere Transcribe 2 MLX BF16 模型目錄")
    return load(str(path))


def audio_samples(data, limit=240):
    import numpy as np
    with wave.open(io.BytesIO(data), "rb") as wav:
        size = wav.getnframes()
        if (wav.getnchannels(), wav.getframerate(), wav.getsampwidth()) != (1, 16000, 2):
            raise ValueError("需要 16 kHz 單聲道 PCM16 WAV")
        if not 0 < size <= limit * 16000:
            raise ValueError("音訊長度不符合限制")
        raw = wav.readframes(size)
        if len(raw) != size * 2:
            raise ValueError("音訊不完整")
    return np.frombuffer(raw, dtype="<i2").astype(np.float32) / 32768


def transcribe(model, data, language, ears=None, names=()):
    """names: the recogniser whose words count, and for a vote the two that check it.

    They only matter for Chinese. Any other language is Cohere's alone.
    """
    language = (language or "auto").lower().replace("_", "-").split("-")[0]
    if language != "auto" and language not in LANGUAGES:
        raise ValueError("不支援此語言")
    samples = audio_samples(data)
    chosen = ears is not None and (len(names) > 1 or names[0] != ears.cohere_name)
    if chosen and language == "zh":
        heard = by_sentence(ears, samples, names)
        if heard:
            return heard | {"language": language}
    result = model.generate(samples, language=language, transcript_mode="verbatim", word_timestamps=True)
    if chosen and language == "auto" and chinese(result.text):
        heard = by_sentence(ears, samples, names)
        if heard:
            return heard | {"language": ""}
    # The decoder's text is authoritative. Alignment can omit words or punctuation.
    segments = []
    for part in result.segments:
        if part["text"].strip():
            segments.append({"text": part["text"], "start": float(part["start"]),
                             "end": float(part["end"]), "words": timed_words(part.get("words", []))})
    return {"text": result.text, "segments": segments,
            "language": "" if language == "auto" else language, "transcript_mode": "verbatim"}


def timed_words(words, offset=0.0):
    return [{"word": w["word"], "start": offset + float(w["start"]), "end": offset + float(w["end"])}
            for w in words if w.get("start") is not None and w.get("end") is not None]


def by_sentence(ears, samples, names):
    """The main recogniser's words sentence by sentence, each with what a vote settled on.

    `text` is always what the main one heard. `vote` holds the other text where the vote differs,
    and in `others` what each of the two that check it heard, for whoever reads all three.
    """
    segments = []
    for first, last in sentences(samples):
        sound, offset = samples[first:last], first / 16000
        raw, words = ears.hear(names[0], sound)
        if not raw:
            continue
        segment = {"text": raw, "start": offset, "end": last / 16000, "words": timed_words(words, offset)}
        if len(names) == 3:
            second, third = (ears.check(name, sound) for name in names[1:])
            voted = vote(raw, second, third)
            segment["vote"] = {"text": voted if voted and voted != raw else "",
                               "complete": second is not None and third is not None,
                               "others": [{"model": name, "text": text or ""} for name, text in zip(names[1:], (second, third))]}
        segments.append(segment)
    if not segments:
        return None
    return {"text": "".join(s["text"] for s in segments), "segments": segments,
            "transcript_mode": "verbatim"}


def chosen_names(fields, ears, voting):
    """What a request asks for: `model` is the main one, `voters` two others or "off".

    Without `voters` this Mac's own setting decides.
    """
    main, voters, installed = fields.get("model"), fields.get("voters", ""), ears.names()
    others = [] if voters == "off" else [name.strip() for name in voters.split(",") if name.strip()]
    if not voters and voting and main == ears.cohere_name:
        others = [QWEN_NAME, BLACKBEAR_NAME]
    names = [main, *others]
    if len(others) not in (0, 2) or len(set(names)) != len(names) or not set(names) <= set(installed):
        raise LookupError
    return names


def multipart(content_type, body):
    if not content_type.lower().startswith("multipart/form-data;"):
        raise ValueError("需要 multipart/form-data")
    message = BytesParser(policy=policy.default).parsebytes(
        b"Content-Type: " + content_type.encode("ascii") + b"\r\n\r\n" + body)
    fields = {}
    for item in message.iter_parts():
        name = item.get_param("name", header="content-disposition")
        if name in ("model", "file", "language", "transcript_mode", "voters"):
            if name in fields:
                raise ValueError("重複欄位")
            data = item.get_payload(decode=True)
            fields[name] = data if name == "file" else data.decode("utf8")
    if not fields.get("file") or fields.get("transcript_mode", "verbatim") != "verbatim":
        raise ValueError("只接受逐字轉錄")
    return fields


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass  # Do not log recordings, transcripts, URLs, or credentials.

    def reply(self, status, payload):
        data = json.dumps(payload, ensure_ascii=False, allow_nan=False).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(data)

    def authorized(self):
        if hmac.compare_digest(self.headers.get("Authorization", "").encode(), self.server.auth):
            return True
        self.reply(401, {"error": "需要本機語音服務授權"})
        return False

    def do_GET(self):
        if self.authorized():
            if self.path == "/v1/models":
                self.reply(200, {"object": "list", "data": [
                    {"id": name, "object": "model", "display_name": LABELS.get(name.split("@")[0], name)}
                    for name in self.server.ears.names()]})
            else:
                self.reply(404, {})

    def do_POST(self):
        if not self.authorized():
            return
        if self.path != "/v1/audio/transcriptions":
            return self.reply(404, {})
        try:
            size = int(self.headers.get("Content-Length", "0"))
            if not 0 < size <= MAX_BODY or self.headers.get("Transfer-Encoding"):
                return self.reply(413, {"error": "音訊過大或長度不明"})
            fields = multipart(self.headers.get("Content-Type", ""), self.rfile.read(size))
            names = chosen_names(fields, self.server.ears, self.server.voting)
            result = transcribe(self.server.ears.cohere, fields["file"], fields.get("language"), self.server.ears, names)
            result["models"] = names
        except LookupError:
            return self.reply(400, {"error": "請確認這台 Mac 裝了所選的模型與調校版本"})
        except (wave.Error, EOFError, ValueError):
            return self.reply(400, {"error": "請檢查逐字模式、語言與 16 kHz 單聲道 PCM WAV"})
        except Exception:
            return self.reply(500, {"error": "MLX 本機推論失敗"})
        self.reply(200, result)


class SpeechServer(HTTPServer):
    request_queue_size = 12

    def get_request(self):
        sock, addr = super().get_request()
        sock.settimeout(20)
        return sock, addr


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--port", default=8766, type=int)
    parser.add_argument("--model", default=DEFAULT_PATH, type=Path)
    parser.add_argument("--adapter", type=Path)
    parser.add_argument("--vote", action="store_true", help="啟動時載入三個模型。Vidora 沒有指定時，中文由 Cohere、Qwen、BlackBear 投票")
    parser.add_argument("--qwen", default=QWEN, type=Path)
    parser.add_argument("--blackbear", default=BLACKBEAR, type=Path)
    args = parser.parse_args()
    ip = ipaddress.IPv4Address(args.host)
    allowed = ["127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10"]
    if not any(ip in ipaddress.ip_network(net) for net in allowed):
        parser.error("僅能綁定位於本機、內網或 Tailscale 的明確位址")
    key = os.environ.get("STT_API_KEY", "").strip()
    if not key:
        parser.error("請先設定 STT_API_KEY")
    with SpeechServer((str(ip), args.port), Handler) as server:
        server.auth = ("Bearer " + key).encode()
        model, name = load_model(args.model), MODEL
        if args.adapter:
            from tune import apply_adapter, check_reports
            version = apply_adapter(model, args.adapter)
            check_reports(args.adapter.parent, version)
            name += "@" + version
        os.environ.setdefault("HF_HUB_OFFLINE", "1")
        server.ears, server.voting = Ears(model, name, args.qwen, args.blackbear), args.vote
        if args.vote:
            import numpy as np
            if any(server.ears.check(other, np.zeros(16000, dtype=np.float32)) is None
                   for other in (QWEN_NAME, BLACKBEAR_NAME)):
                server.ears.close()
                parser.error("Qwen 或 BlackBear 缺少檔案或無法啟動，請依 README 檢查安裝")
        print(f"本機逐字轉錄就緒 {name}{'（三模型投票）' if args.vote else ''}  http://{ip}:{args.port}/v1", flush=True)
        try:
            server.serve_forever()
        except KeyboardInterrupt:
            pass
        finally:
            server.ears.close()


if __name__ == "__main__":
    main()
