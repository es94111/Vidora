"""Guest-only routes and owner-scoped sharing management."""
import json
import os
import re
import urllib.parse

from . import captions, sharing, store


class ShareRoutes:
    def end_headers(self):
        if urllib.parse.urlsplit(self.path).path.startswith("/s/"):
            if b"Cache-Control:" not in b"".join(getattr(self, "_headers_buffer", [])):
                self.send_header("Cache-Control", "no-store")
            self.send_header("Referrer-Policy", "no-referrer")
            self.send_header("X-Robots-Tag", "noindex, nofollow, noarchive")
            self.send_header("X-Content-Type-Options", "nosniff")
            self.send_header("Cross-Origin-Resource-Policy", "same-origin")
            self.send_header("Content-Security-Policy", (
                "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; "
                "media-src 'self'; connect-src 'self'; form-action 'self'; "
                "frame-ancestors 'none'; base-uri 'none'; object-src 'none'"
            ))
        super().end_headers()

    def _share_management(self, method, video_id, share_id=None):
        if not self._video(video_id):
            return self._error(404, "找不到這部影片。")
        try:
            if method == "GET" and share_id is None:
                return self._json(200, {"shares": sharing.list_shares(video_id, self._owner()),
                                        "sharing_enabled": sharing.enabled(),
                                        "email_available": sharing.email_available()})
            if method == "POST" and share_id is None:
                created = sharing.create_share(video_id, self._owner(), self._body(limit=16 * 1024))
                return self._json(201, {"share": created})
            if method == "DELETE" and share_id:
                sharing.revoke_share(video_id, share_id, self._owner())
                return self._json(200, {"revoked": True})
            return self._error(404, "找不到這個分享操作。")
        except sharing.ShareError as error:
            return self._json(error.status, {"error": str(error)})
        except (ValueError, TypeError):
            return self._error(400, "分享設定格式不正確。")
        except Exception:
            return self._error(500, "無法更新影片分享，請稍後再試。")

    def _folder_share_management(self, method, folder_id, share_id=None):
        if not store.get_folder(folder_id, owner=self._owner()):
            return self._error(404, "找不到這個資料夾。")
        try:
            if method == "GET" and share_id is None:
                return self._json(200, {"shares": sharing.list_shares(None, self._owner(), folder_id=folder_id),
                                        "sharing_enabled": sharing.enabled(), "email_available": sharing.email_available()})
            if method == "POST" and share_id is None:
                created = sharing.create_share(None, self._owner(), self._body(limit=128 * 1024), folder_id=folder_id)
                return self._json(201, {"share": created})
            if method == "PUT" and share_id:
                payload = self._body(limit=128 * 1024)
                if "notification" in payload:
                    if "video_ids" in payload or not isinstance(payload["notification"], dict):
                        raise sharing.ShareError(400, "請將內容更新與通知分開送出。")
                    return self._json(200, sharing.notify_folder_changes(folder_id, share_id, self._owner(), payload["notification"]))
                updated = sharing.update_folder_selection(folder_id, share_id, self._owner(),
                                                          payload.get("video_ids"), payload.get("expected_revision"))
                return self._json(200, {"share": updated})
            if method == "DELETE" and share_id:
                sharing.revoke_share(None, share_id, self._owner(), folder_id=folder_id)
                return self._json(200, {"revoked": True})
            return self._error(404, "找不到這個分享操作。")
        except sharing.ShareError as error:
            return self._json(error.status, {"error": str(error)})
        except (ValueError, TypeError):
            return self._error(400, "分享設定格式不正確。")

    def _shared_access(self, token, video_id=None):
        session = self._cookie(sharing.VIEW_COOKIE)
        return sharing.authorized_video(token, session, video_id) if video_id else sharing.authorized_view(token, session)

    def _share_view_payload(self, token, access):
        share = access["share"]
        prefix = f"/s/{token}/"
        if share.get("folder_id") is not None:
            prefix += f"videos/{share['video_id']}/"
        tracks = []
        if share["subtitles_enabled"] and store.list_segments(share["video_id"], owner=share["owner"]):
            tracks = [
                {"label": label, "language": language, "url": f"{prefix}captions/{mode}.vtt", "default": mode == "bilingual"}
                for mode, label, language in (("original", "原文", "und"), ("translated", "繁體中文", "zh-Hant"),
                                              ("bilingual", "雙語", "zh-Hant"))
            ]
        return {
            "title": share["title"], "translated_title": share["translated_title"],
            "duration_ms": share["duration_ms"], "media_url": prefix + "media", "caption_tracks": tracks,
            "watermark": {"enabled": bool(share["watermark_enabled"]), "text": share["watermark_text"],
                          "viewer": access["viewer_email"]},
            "expires_at": sharing._iso(access["expires_at"]),
        }

    def _share_open(self, token):
        access = sharing.open_view(token, self._body(limit=4096), self.client_address[0])
        if access["share"].get("folder_id") is not None:
            body = {"folder": sharing.folder_view(token, access["session"])}
        else:
            body = {"view": self._share_view_payload(token, access)}
        payload = json.dumps(body, ensure_ascii=False).encode("utf-8")
        self.send_response(200)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(payload)))
        self.send_header("Cache-Control", "no-store")
        secure = (self._secure_auth_cookie()
                  or urllib.parse.urlsplit(os.environ.get("VIDORA_PUBLIC_ORIGIN", "")).scheme == "https")
        attributes = [f"{sharing.VIEW_COOKIE}={access['session']}", f"Path=/s/{token}/", "HttpOnly", "SameSite=Strict",
                      f"Max-Age={max(0, access['expires_at'] - sharing._now())}"]
        if secure:
            attributes.append("Secure")
        self.send_header("Set-Cookie", "; ".join(attributes))
        self.end_headers()
        self.wfile.write(payload)

    def _share_captions(self, token, mode, video_id=None):
        access = self._shared_access(token, video_id)
        share = access["share"]
        if share.get("folder_id") is not None and video_id is None:
            raise sharing.ShareError(404, "請先選取分享影片。")
        if not share["subtitles_enabled"]:
            raise sharing.ShareError(403, "這個分享連結未開放字幕。")
        video = store.get_video(share["video_id"], with_segments=True, owner=share["owner"])
        if not video:
            raise sharing.ShareError(410, "這個分享連結已無法使用。")
        body = captions.export_captions(video["segments"], "vtt", mode,
                                       translation_cues=video.get("translation_cues")).encode("utf-8")
        self._shared_access(token, video_id)
        self.send_response(200)
        self.send_header("Content-Type", "text/vtt; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(body)

    def _share_media(self, token, video_id=None):
        access = self._shared_access(token, video_id)
        share = access["share"]
        if share.get("folder_id") is not None and video_id is None:
            raise sharing.ShareError(404, "請先選取分享影片。")
        session = self._cookie(sharing.VIEW_COOKIE)

        def allowed():
            try:
                if video_id:
                    sharing.authorized_video(token, session, video_id)
                else:
                    sharing.authorized_view(token, session)
                return True
            except sharing.ShareError:
                return False

        mime_type = share["media_type"] or "video/mp4"
        if not mime_type.startswith("video/"):
            mime_type = "application/octet-stream"
        return self._stream_object(share["media_key"], mime_type, cache_control="no-store", access_check=allowed)

    def _public_share(self, method, path):
        match = re.fullmatch(rf"/s/({sharing.TOKEN_PATTERN})(?:/(.*))?", path)
        if not match:
            return self._json(404, {"error": "找不到這個分享連結。"})
        token, action = match.groups()
        if method == "GET" and action is None:
            return self._redirect(f"/s/{token}/")
        if method == "GET" and action == "":
            return self._static("share.html")
        if method == "POST" and not self._require_same_origin():
            return
        try:
            if method == "GET" and action == "info":
                return self._json(200, sharing.share_info(token))
            if method == "POST" and action == "code":
                result = sharing.request_code(token, self._body(limit=4096), self.client_address[0])
                return self._json(202, result)
            if method == "POST" and action == "open":
                return self._share_open(token)
            if method == "GET" and action == "status":
                access = self._shared_access(token)
                return self._json(200, {"active": True, "expires_at": sharing._iso(access["expires_at"])})
            if method == "GET" and action == "videos":
                return self._json(200, {"folder": sharing.folder_view(token, self._cookie(sharing.VIEW_COOKIE))})
            nested = re.fullmatch(r"videos/([A-Za-z0-9-]+)(?:/(media|status|captions/(?:original|translated|bilingual)\.vtt))?", action or "")
            if method == "GET" and nested:
                video_id, resource = nested.groups()
                access = self._shared_access(token, video_id)
                if resource is None:
                    return self._json(200, {"view": self._share_view_payload(token, access)})
                if resource == "media":
                    return self._share_media(token, video_id)
                if resource == "status":
                    return self._json(200, {"active": True, "expires_at": sharing._iso(access["expires_at"])})
                return self._share_captions(token, resource.split("/")[1].split(".")[0], video_id)
            if method == "GET" and action == "media":
                return self._share_media(token)
            if method == "GET" and action in {"captions/original.vtt", "captions/translated.vtt", "captions/bilingual.vtt"}:
                return self._share_captions(token, action.split("/")[1].split(".")[0])
            return self._json(404, {"error": "找不到這個分享操作。"})
        except sharing.ShareError as error:
            return self._json(error.status, {"error": str(error)})
        except (ValueError, TypeError):
            return self._json(400, {"error": "分享驗證格式不正確。"})
        except Exception:
            return self._json(500, {"error": "無法讀取影片分享，請稍後再試。"})
