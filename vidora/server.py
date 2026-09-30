import json
import mimetypes
import os
import re
import tempfile
import threading
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

from . import ai, captions, rag, speech, store
from .downloader import DownloadSizeLimitError, download_video
from .storage import build_storage, content_type_for


STATIC_DIR = Path(__file__).resolve().parent.parent / "static"
MAX_JSON_BYTES = 8 * 1024 * 1024
VIDEO_ID = re.compile(r"^[0-9a-fA-F-]{36}$")
UPLOAD_EXTENSIONS = {".mp4", ".m4v", ".mov", ".webm", ".mkv", ".avi", ".mpg", ".mpeg"}
storage_lock = threading.Lock()
storage_instance = None


def media_storage():
    global storage_instance
    with storage_lock:
        if storage_instance is None:
            storage_instance = build_storage()
        return storage_instance


def _safe_filename(value):
    filename = re.sub(r"[^\w.-]+", "_", str(value), flags=re.UNICODE).strip("._")[:120]
    return filename or "video"


class VidoraHandler(BaseHTTPRequestHandler):
    server_version = "Vidora/1.0"

    def log_message(self, format_string, *args):
        print(f"[{self.log_date_time_string()}] {format_string % args}")

    def _json(self, status, payload):
        body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(body)

    def _error(self, status, message):
        self._json(status, {"error": str(message)})

    def _body(self, limit=MAX_JSON_BYTES):
        length = int(self.headers.get("Content-Length", "0"))
        if length < 0 or length > limit:
            raise ValueError("Request body is too large.")
        raw = self.rfile.read(length)
        payload = json.loads(raw.decode("utf-8")) if raw else {}
        if not isinstance(payload, dict):
            raise ValueError("JSON request body must be an object.")
        return payload

    def _video(self, video_id, with_segments=False):
        if not VIDEO_ID.fullmatch(video_id):
            return None
        return store.get_video(video_id, with_segments)

    def _api_path(self):
        parsed = urllib.parse.urlsplit(self.path)
        return parsed.path, urllib.parse.parse_qs(parsed.query)

    def do_GET(self):
        path, query = self._api_path()
        if path == "/":
            return self._static("index.html")
        if path.startswith("/static/"):
            return self._static(path[len("/static/"):])
        if path == "/api/videos":
            return self._json(200, {"videos": store.list_videos()})
        match = re.fullmatch(r"/api/videos/([^/]+)", path)
        if match:
            video = self._video(match.group(1), with_segments=True)
            return self._json(200, {"video": video}) if video else self._error(404, "找不到這部影片。")
        match = re.fullmatch(r"/api/videos/([^/]+)/captions", path)
        if match:
            video = self._video(match.group(1), with_segments=True)
            if not video:
                return self._error(404, "找不到這部影片。")
            fmt = query.get("format", ["vtt"])[0].lower()
            if fmt not in {"vtt", "srt", "json"}:
                return self._error(400, "支援的字幕格式為 VTT、SRT 或 JSON。")
            language = query.get("language", ["bilingual"])[0]
            if language not in {"bilingual", "original", "translated"}:
                language = "bilingual"
            if fmt == "json":
                body = json.dumps(video["segments"], ensure_ascii=False, indent=2).encode("utf-8")
                mime = "application/json; charset=utf-8"
            else:
                body = captions.export_captions(video["segments"], fmt, language).encode("utf-8")
                mime = "text/vtt; charset=utf-8" if fmt == "vtt" else "application/x-subrip; charset=utf-8"
            self.send_response(200)
            self.send_header("Content-Type", mime)
            self.send_header("Content-Disposition", f'attachment; filename="vidora-{language}.{fmt}"')
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        match = re.fullmatch(r"/media/([^/]+)", path)
        if match:
            return self._serve_media(match.group(1))
        return self._error(404, "找不到這個路徑。")

    def do_POST(self):
        path, query = self._api_path()
        try:
            if path == "/api/videos":
                body = self._body()
                video = store.create_video(body.get("title", ""))
                return self._json(201, {"video": video})
            if path == "/api/videos/import-url":
                return self._import_video_url()
            match = re.fullmatch(r"/api/videos/([^/]+)/transcript", path)
            if match:
                video = self._video(match.group(1))
                if not video:
                    return self._error(404, "找不到這部影片。")
                body = self._body()
                if "segments" in body:
                    segments = body["segments"]
                else:
                    segments = captions.parse_transcript(
                        body.get("text", ""), body.get("format", ""), video["duration_ms"]
                    )
                saved = store.replace_segments(video["id"], segments)
                return self._json(200, {"segments": saved, "count": len(saved)})
            match = re.fullmatch(r"/api/videos/([^/]+)/transcribe", path)
            if match:
                return self._transcribe(match.group(1), query)
            match = re.fullmatch(r"/api/videos/([^/]+)/translate", path)
            if match:
                return self._translate(match.group(1))
            match = re.fullmatch(r"/api/videos/([^/]+)/ask", path)
            if match:
                return self._ask(match.group(1))
            return self._error(404, "找不到這個路徑。")
        except (ValueError, json.JSONDecodeError) as error:
            return self._error(400, error)
        except Exception as error:
            return self._error(500, error)

    def do_PUT(self):
        path, query = self._api_path()
        match = re.fullmatch(r"/api/videos/([^/]+)/media", path)
        if match:
            return self._upload_media(match.group(1), query)
        match = re.fullmatch(r"/api/videos/([^/]+)", path)
        if match:
            video_id = match.group(1)
            video = self._video(video_id)
            if not video:
                return self._error(404, "找不到這部影片。")
            try:
                body = self._body()
                if isinstance(body.get("settings"), dict):
                    video = store.update_settings(video_id, body["settings"])
                values = {key: body[key] for key in ("title", "duration_ms") if key in body}
                if values:
                    video = store.update_video(video_id, values)
                return self._json(200, {"video": video})
            except (ValueError, TypeError, json.JSONDecodeError) as error:
                return self._error(400, error)
        return self._error(404, "找不到這個路徑。")

    def do_DELETE(self):
        path, _ = self._api_path()
        match = re.fullmatch(r"/api/videos/([^/]+)", path)
        if not match:
            return self._error(404, "找不到這個路徑。")
        video_id = match.group(1)
        if not self._video(video_id):
            return self._error(404, "找不到這部影片。")
        media_key = store.delete_video(video_id)
        if media_key:
            try:
                media_storage().delete(media_key)
            except Exception as error:
                print(f"Unable to delete media object: {error}")
        return self._json(200, {"deleted": True})

    def _static(self, relative_path):
        candidate = (STATIC_DIR / relative_path).resolve()
        if not candidate.is_relative_to(STATIC_DIR.resolve()) or not candidate.is_file():
            return self._error(404, "找不到這個檔案。")
        body = candidate.read_bytes()
        mime = mimetypes.guess_type(candidate.name)[0] or "application/octet-stream"
        if mime.startswith("text/") or mime in {"application/javascript", "application/json"}:
            mime += "; charset=utf-8"
        self.send_response(200)
        self.send_header("Content-Type", mime)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def _upload_media(self, video_id, query):
        video = self._video(video_id)
        if not video:
            return self._error(404, "找不到這部影片。")
        try:
            length = int(self.headers.get("Content-Length", "0"))
        except ValueError:
            return self._error(400, "上傳要求缺少有效的 Content-Length。")
        max_upload = int(os.environ.get("VIDORA_MAX_UPLOAD_BYTES", str(4 * 1024**3)))
        if length <= 0:
            return self._error(400, "影片檔案是空的。")
        if length > max_upload:
            return self._error(413, f"檔案超過上傳上限（{max_upload // 1024**3} GB）。")
        filename = Path(query.get("filename", ["video.mp4"])[0]).name[:180]
        extension = Path(filename).suffix.lower()
        if extension not in UPLOAD_EXTENSIONS:
            return self._error(415, "支援 MP4、MOV、WebM、MKV、AVI、MPG 格式。")
        content_type = self.headers.get("Content-Type", "")
        if not content_type.startswith(("video/", "application/octet-stream")):
            return self._error(415, "請上傳影片檔案。")
        store.DATA_DIR.mkdir(parents=True, exist_ok=True)
        fd, temporary_path = tempfile.mkstemp(prefix="vidora-upload-", dir=store.DATA_DIR)
        received = 0
        try:
            with os.fdopen(fd, "wb") as target:
                while received < length:
                    chunk = self.rfile.read(min(1024 * 1024, length - received))
                    if not chunk:
                        raise ConnectionError("上傳中斷。")
                    target.write(chunk)
                    received += len(chunk)
            key = f"{video_id}/{os.urandom(8).hex()}{extension}"
            media_key = media_storage().save(key, temporary_path, content_type_for(filename))
            try:
                updated, old_media_key = store.replace_media(
                    video_id, filename, media_key, content_type_for(filename)
                )
            except Exception:
                media_storage().delete(media_key)
                raise
            if updated is None:
                media_storage().delete(media_key)
                return self._error(404, "找不到這部影片。")
            if old_media_key and old_media_key != media_key:
                try:
                    media_storage().delete(old_media_key)
                except Exception as error:
                    print(f"Unable to remove replaced media object: {error}")
            return self._json(201, {"video": updated})
        except Exception as error:
            try:
                os.unlink(temporary_path)
            except OSError:
                pass
            return self._error(500, error)

    def _import_video_url(self):
        body = self._body()
        url = str(body.get("url", "")).strip()
        if not url:
            return self._error(400, "請貼上影片網址。")
        if len(url) > 2048:
            return self._error(400, "影片網址不能超過 2048 個字元。")
        max_upload = int(os.environ.get("VIDORA_MAX_UPLOAD_BYTES", str(4 * 1024**3)))
        store.DATA_DIR.mkdir(parents=True, exist_ok=True)
        try:
            with tempfile.TemporaryDirectory(prefix="vidora-url-", dir=store.DATA_DIR) as temp_dir:
                title, duration_ms, media_path = download_video(url, temp_dir, max_upload)
                filename = f"{_safe_filename(title)}{media_path.suffix.lower()}"
                media_type = content_type_for(filename)
                video = store.create_video(title or "網路影片")
                key = f"{video['id']}/{os.urandom(8).hex()}{media_path.suffix.lower()}"
                saved_key = None
                try:
                    saved_key = media_storage().save(key, str(media_path), media_type)
                    updated, _ = store.replace_media(video["id"], filename, saved_key, media_type)
                    if updated is None:
                        raise RuntimeError("無法建立影片資料。")
                    updated = store.update_video(video["id"], {"duration_ms": duration_ms})
                    return self._json(201, {"video": updated})
                except Exception:
                    if saved_key:
                        try:
                            media_storage().delete(saved_key)
                        except Exception as cleanup_error:
                            print(f"Unable to remove failed URL import: {cleanup_error}")
                    store.delete_video(video["id"])
                    raise
        except ValueError as error:
            return self._error(400, error)
        except DownloadSizeLimitError as error:
            return self._error(413, error)
        except ImportError as error:
            return self._error(503, error)
        except Exception as error:
            return self._error(422, f"無法下載這部影片：{error}")

    def _serve_media(self, video_id):
        video = self._video(video_id)
        if not video or not video.get("media_key"):
            return self._error(404, "找不到影片檔案。")
        range_header = self.headers.get("Range", "")
        stream = None
        headers_sent = False
        try:
            storage = media_storage()
            size = storage.size(video["media_key"])
            start, end = 0, None
            partial = bool(range_header)
            if range_header:
                match = re.fullmatch(r"bytes=(\d*)-(\d*)", range_header)
                if not match or (not match.group(1) and not match.group(2)):
                    self._range_not_satisfiable(size)
                    return
                first, last = match.groups()
                if not first:
                    suffix_length = int(last)
                    if suffix_length <= 0 or size <= 0:
                        self._range_not_satisfiable(size)
                        return
                    start = max(0, size - suffix_length)
                    end = size - 1
                else:
                    start = int(first)
                    end = int(last) if last else size - 1
                if size <= 0 or start >= size or end < start:
                    self._range_not_satisfiable(size)
                    return
                end = min(end, size - 1)
            stream, size = storage.open_range(video["media_key"], start, end, size)
            if start >= size:
                self._range_not_satisfiable(size)
                return
            actual_end = min(end if end is not None else size - 1, size - 1)
            length = actual_end - start + 1
            self.send_response(206 if partial else 200)
            self.send_header("Content-Type", video.get("media_type") or "application/octet-stream")
            self.send_header("Accept-Ranges", "bytes")
            self.send_header("Content-Length", str(length))
            if partial:
                self.send_header("Content-Range", f"bytes {start}-{actual_end}/{size}")
            self.end_headers()
            headers_sent = True
            remaining = length
            while remaining:
                chunk = stream.read(min(1024 * 1024, remaining))
                if not chunk:
                    break
                self.wfile.write(chunk)
                remaining -= len(chunk)
        except (BrokenPipeError, ConnectionResetError):
            return
        except Exception as error:
            print(f"Unable to stream media: {error}")
            if not headers_sent and not self.wfile.closed:
                self._error(500, "無法讀取影片檔案。")
        finally:
            if stream is not None:
                try:
                    stream.close()
                except Exception as error:
                    print(f"Unable to close media stream: {error}")

    def _range_not_satisfiable(self, size):
        self.send_response(416)
        self.send_header("Content-Range", f"bytes */{size}")
        self.send_header("Content-Length", "0")
        self.end_headers()

    def _transcribe(self, video_id, query):
        video = self._video(video_id)
        if not video or not video.get("media_key"):
            return self._error(404, "請先上傳影片檔案。")
        store.DATA_DIR.mkdir(parents=True, exist_ok=True)
        fd, media_path = tempfile.mkstemp(suffix=Path(video["filename"] or "video.mp4").suffix, dir=store.DATA_DIR)
        os.close(fd)
        try:
            media_storage().download_to(video["media_key"], media_path)
            language = query.get("language", [""])[0][:20]
            segments = speech.transcribe_video(media_path, video["duration_ms"], language)
            if not segments:
                return self._error(422, "沒有偵測到可轉錄的語音；現有字幕保持不變。")
            saved = store.replace_segments(video_id, segments)
            return self._json(200, {"count": len(saved), "segments": saved})
        except Exception as error:
            return self._error(502, error)
        finally:
            try:
                os.unlink(media_path)
            except OSError:
                pass

    def _translate(self, video_id):
        video = self._video(video_id, with_segments=True)
        if not video:
            return self._error(404, "找不到這部影片。")
        if not video["segments"]:
            return self._error(400, "請先匯入或轉錄字幕。")
        try:
            updates = []
            segments = video["segments"]
            for offset in range(0, len(segments), 20):
                batch = segments[offset:offset + 20]
                context = " ".join(item["source_text"] for item in segments[max(0, offset - 4):offset])
                translated = ai.translate_batch(batch, video["settings"].get("glossary", []), context)
                updates.extend((item["id"], text) for item, text in zip(batch, translated))
            saved = store.update_translations(video_id, updates)
            return self._json(200, {"segments": saved, "count": len(saved)})
        except Exception as error:
            return self._error(502, error)

    def _ask(self, video_id):
        video = self._video(video_id, with_segments=True)
        if not video:
            return self._error(404, "找不到這部影片。")
        try:
            body = self._body()
            question = " ".join(str(body.get("question", "")).split())[:1000]
            if not question:
                return self._error(400, "請輸入問題。")
            matches = rag.retrieve(question, video["segments"])
            def generate(prompt, context):
                return ai.complete([
                    {"role": "system", "content": "你是 Vidora 的影片學習助理。只根據提供的字幕內容回答；若字幕不足以回答，明確說明。使用台灣繁體中文，回答精簡。不要捏造時間戳。"},
                    {"role": "user", "content": f"問題：{prompt}\n\n影片字幕依時間排序如下：\n{context}"},
                ])
            try:
                answer = rag.answer_from_context(question, matches, generate if os.environ.get("OPENAI_API_KEY") else None)
            except Exception as error:
                answer = rag.answer_from_context(question, matches)
                ai_notice = f"AI 摘要暫時不可用：{error}"
            else:
                ai_notice = "" if os.environ.get("OPENAI_API_KEY") else "未設定 AI 金鑰，目前顯示字幕檢索結果。"
            sources = [{
                "id": item["id"], "start_ms": item["start_ms"], "end_ms": item["end_ms"],
                "source_text": item["source_text"], "translated_text": item["translated_text"],
            } for item in matches]
            return self._json(200, {"answer": answer, "sources": sources, "notice": ai_notice})
        except (ValueError, json.JSONDecodeError) as error:
            return self._error(400, error)


def main():
    store.initialize()
    host = os.environ.get("VIDORA_HOST", "127.0.0.1")
    port = int(os.environ.get("VIDORA_PORT", "8000"))
    server = ThreadingHTTPServer((host, port), VidoraHandler)
    print(f"Vidora is running at http://{host}:{port}")
    print("For private, trusted use only. Set OPENAI_API_KEY to enable transcription and translation.")
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        print("\nStopping Vidora.")
    finally:
        server.server_close()


if __name__ == "__main__":
    main()
