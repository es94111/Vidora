"""Guest-only routes and owner-scoped sharing management."""
import json
import os
import re
import urllib.parse

from . import activity, admin, ai, auth, captions, membership, search, share_ai, sharing, store
from . import storyboards


class ShareRoutes:
    def end_headers(self):
        if urllib.parse.urlsplit(self.path).path.startswith("/s/"):
            if b"Cache-Control:" not in b"".join(getattr(self, "_headers_buffer", [])):
                self.send_header("Cache-Control", "no-store")
            self.send_header("Referrer-Policy", "no-referrer")
            self.send_header("X-Robots-Tag", "noindex, nofollow, noarchive")
            self.send_header("X-Content-Type-Options", "nosniff")
            self.send_header("Cross-Origin-Resource-Policy", "same-origin")
            login_page = re.fullmatch(rf"/s/{sharing.TOKEN_PATTERN}/login/?", urllib.parse.urlsplit(self.path).path)
            challenge_source = " https://challenges.cloudflare.com" if login_page else ""
            self.send_header("Content-Security-Policy", (
                f"default-src 'none'; script-src 'self'{challenge_source}; style-src 'self'; img-src 'self'; "
                f"media-src 'self' blob:; connect-src 'self'{challenge_source}; form-action 'self'; "
                "frame-ancestors 'none'; base-uri 'none'; object-src 'none'"
                + (f"; frame-src{challenge_source}" if login_page else "")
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
            if method == "PUT" and share_id:
                payload = self._body(limit=16 * 1024)
                update = sharing.update_share if sharing.SETTINGS_FIELDS.intersection(payload) or "expected_settings_revision" in payload else sharing.update_share_ai
                updated = update(video_id, share_id, self._owner(), payload)
                return self._json(200, {"share": updated})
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
                if sharing.SETTINGS_FIELDS.intersection(payload) or "expected_settings_revision" in payload:
                    updated = sharing.update_share(None, share_id, self._owner(), payload, folder_id=folder_id)
                    return self._json(200, {"share": updated})
                if "notification" in payload:
                    if set(payload) != {"notification"} or not isinstance(payload["notification"], dict):
                        raise sharing.ShareError(400, "請將內容更新與通知分開送出。")
                    return self._json(200, sharing.notify_folder_changes(folder_id, share_id, self._owner(), payload["notification"]))
                if {"allow_ai", "ai_anonymous_limit"} & set(payload):
                    if "video_ids" in payload:
                        raise sharing.ShareError(400, "請將 AI 設定與影片選取分開送出。")
                    updated = sharing.update_share_ai(None, share_id, self._owner(), payload, folder_id=folder_id)
                    return self._json(200, {"share": updated})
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

    def _share_google_identity(self, token):
        identity = sharing.read_google_identity(token, self._cookie(sharing.GOOGLE_COOKIE))
        if identity:
            return identity
        user = auth.read_session(self._cookie(auth.COOKIE_NAME))
        return {**user, "email_verified": True} if user else None

    def _share_google_start(self, token):
        payload = self._body(limit=4096)
        info = sharing.share_info(token)
        if not info["google_required"]:
            raise sharing.ShareError(400, "這個分享連結不需要 Google 驗證。")
        if not self._login_admission("start"):
            return
        try:
            auth.verify_turnstile(payload.get("cf-turnstile-response"))
        except ValueError as error:
            return self._error(403, error)
        state = auth.new_state(share_token=token)
        return self._json(200, {"authorization_url": auth.build_authorization_url(state, select_account=True)},
                          [(auth.STATE_COOKIE_NAME, state, auth.OAUTH_STATE_TTL_SECONDS, self._secure_auth_cookie())])

    def _complete_share_google_login(self, token, query, secure, clear_state):
        path = f"/s/{token}/"
        if query.get("error"):
            return self._redirect(path + "?google=cancelled", [clear_state])
        code = query.get("code", [""])[0]
        if not code:
            return self._redirect(path + "?google=failed", [clear_state])
        identity = None
        user_agent = self.headers.get("User-Agent", "")
        try:
            identity = auth.exchange_identity(code, user_agent=user_agent, ip_address=self._activity_client_ip)
            credential = sharing.create_google_identity(token, identity)
        except sharing.ShareError:
            if identity and identity.get("email_verified") is True:
                auth._record_activity("failure", identity.get("email"), "share_not_allowed",
                                      self._activity_client_ip, user_agent)
            return self._redirect(path + "?google=denied", [clear_state])
        except Exception:
            return self._redirect(path + "?google=failed", [clear_state])
        # Share-only visitors also completed a verified sign-in, without gaining membership.
        auth._record_activity("success", identity["email"], "", self._activity_client_ip, user_agent)
        # Members who proved the same Google identity may keep their session, so
        # verification on a shared link also signs them into Vidora. Guests stay
        # outside the application, exactly as before.
        try:
            member_session = auth.sign_in_member(identity, user_agent=user_agent,
                                                 ip_address=self._activity_client_ip, record_activity=False)
        except Exception as error:
            print(f"Unable to sign the verified share viewer in: {error}")
            member_session = None
        self.send_response(302)
        self.send_header("Location", path)
        self.send_header("Cache-Control", "no-store")
        self.send_header("Referrer-Policy", "no-referrer")
        self._set_cookie(*clear_state)
        if member_session:
            self._set_cookie(auth.COOKIE_NAME, member_session, auth.SESSION_TTL_SECONDS, secure)
        attributes = [f"{sharing.GOOGLE_COOKIE}={credential}", f"Path={path}", "HttpOnly", "SameSite=Lax",
                      f"Max-Age={sharing.VIEW_TTL}"]
        if secure:
            attributes.append("Secure")
        self.send_header("Set-Cookie", "; ".join(attributes))
        self.send_header("Content-Length", "0")
        self.end_headers()

    def _shared_access(self, token, video_id=None):
        session = self._cookie(sharing.VIEW_COOKIE)
        return sharing.authorized_video(token, session, video_id) if video_id else sharing.authorized_view(token, session)

    def _share_caption_payload(self, share):
        if not share["subtitles_enabled"]:
            return {"enabled": False}
        video = store.get_video(share["video_id"], with_segments=True, owner=share["owner"])
        if not video:
            raise sharing.ShareError(410, "這個分享連結已無法使用。")
        schema = captions.style_schema()
        settings = video["settings"]
        style = captions.clean_caption_style(settings)
        defaults = {field["key"]: style[field["key"]] for field in schema["fields"]}
        defaults.update(
            caption_format="ass" if settings.get("caption_format") == "ass" else "vtt",
            caption_mode=settings.get("caption_mode") if settings.get("caption_mode") in {
                "auto", "original", "translated", "bilingual", "none"} else "bilingual",
            caption_language_override=settings.get("caption_language_override")
            if settings.get("caption_language_override") in {"original", "translated", "bilingual"} else None,
        )
        segments = [{key: row[key] for key in (
            "id", "ordinal", "start_ms", "end_ms", "source_text", "translated_text",
        )} for row in video["segments"]]
        translations = [{key: row[key] for key in (
            "id", "ordinal", "start_ms", "end_ms", "text",
        )} for row in video["translation_cues"]]
        revision = video.get("current_subtitle_revision") or 0
        saved = store.get_active_subtitle_layout(video["id"], owner=share["owner"])
        layout = None
        if saved and saved["active"] and saved["base_subtitle_revision"] == revision:
            rows = []
            for index, segment in enumerate(segments):
                row = captions._select_layout_for_segment(saved, segment, index)
                if row is None:
                    continue
                rendered = {"cue_id": segment["id"], "ordinal": segment["ordinal"]}
                for language in ("source", "translated"):
                    lines = captions._layout_lines_for(row, language)
                    if lines is not None:
                        rendered[language] = {"raw_lines": lines}
                rows.append(rendered)
            # Only renderable lines and language context cross the guest boundary;
            # layout history, notes, protection controls and owner metadata do not.
            layout = {"layouts": rows}
            mode = saved.get("layout_context", {}).get("language_mode")
            if mode in {"original", "translated", "bilingual"}:
                layout["language_mode"] = mode
        return {
            "enabled": True, "id": video["id"], "revision": revision,
            "preference_scope": {"share_id": share["id"], "video_id": video["id"]},
            "schema": schema, "duration_ms": video.get("duration_ms") or 0,
            "settings": defaults, "segments": segments, "translation_cues": translations, "layout": layout,
        }

    def _share_view_payload(self, token, access):
        share = access["share"]
        caption_data = self._share_caption_payload(share)
        prefix = f"/s/{token}/"
        if share.get("folder_id") is not None:
            prefix += f"videos/{share['video_id']}/"
        tracks = []
        if caption_data["enabled"] and caption_data["segments"]:
            tracks = [
                {"label": label, "language": language, "url": f"{prefix}captions/{mode}.vtt", "default": mode == "bilingual"}
                for mode, label, language in (("original", "原文", "und"), ("translated", "繁體中文", "zh-Hant"),
                                              ("bilingual", "雙語", "zh-Hant"))
            ]
        session = access.get("session") or self._cookie(sharing.VIEW_COOKIE)
        if share.get("folder_id") is not None:
            sharing.authorized_video(token, session, share["video_id"])
        else:
            sharing.authorized_view(token, session)
        return {
            "id": share["video_id"], "title": share["title"], "translated_title": share["translated_title"],
            "duration_ms": share["duration_ms"], "media_url": prefix + "media", "caption_tracks": tracks,
            "playback": self._playback_payload(self._share_playback_video(share), prefix),
            "captions": caption_data,
            "chapters": sharing.chapter_view_payload(token, session, share["video_id"]),
            "watermark": {"enabled": bool(share["watermark_enabled"]), "text": share["watermark_text"],
                          "viewer": access["viewer_email"]},
            "ai": self._share_ai_payload(share["id"], access),
            "expires_at": sharing._iso(access["expires_at"]),
        }

    def _share_ai_payload(self, share_id, access=None):
        with store.connect() as db:
            payload = share_ai.viewer_payload(share_ai.policy(db, share_id))
        # A guest gets the same switches a signed-in viewer has, so the page asks
        # the server whether web search is usable. Only the provider label
        # travels; configuration details stay inside the administrator page.
        payload["web_search"] = {"available": search.available(), "label": search.provider_label()}
        payload["vision_available"] = ai.vision_available()
        payload["memory"] = self._share_memory_payload(access)
        if access is not None and payload["memory"]["enabled"]:
            share = access["share"]
            if share.get("video_id"):
                payload["messages"] = store.list_share_chat_messages(
                    share["id"], share["video_id"], store.share_viewer_key(self._share_viewer(access)),
                )
        return payload

    def _share_memory_payload(self, access):
        """Whether this visitor's conversation is saved, without exposing an identity."""
        signed_in = bool(access and self._share_viewer(access))
        return {
            "enabled": signed_in,
            "authenticated": signed_in,
            "scope": "viewer" if signed_in else "anonymous",
        }

    def _share_history(self, token, video_id=None, method="GET"):
        if video_id is None and sharing.share_is_folder(token):
            raise sharing.ShareError(404, "請先選取分享影片。")
        access = self._shared_access(token, video_id)
        share = access["share"]
        if not share["allow_ai"]:
            raise sharing.ShareError(403, "分享者未開放這個連結使用 AI。")
        memory = self._share_memory_payload(access)
        if not memory["enabled"]:
            return self._json(200, {"messages": [], "deleted": 0, "memory": memory})
        viewer_key = store.share_viewer_key(self._share_viewer(access))
        if method == "DELETE":
            deleted = store.clear_share_chat_messages(share["id"], share["video_id"], viewer_key)
            return self._json(200, {"messages": [], "deleted": deleted, "memory": memory})
        messages = store.list_share_chat_messages(share["id"], share["video_id"], viewer_key)
        return self._json(200, {"messages": messages, "memory": memory})

    def _share_open(self, token):
        access = sharing.open_view(token, self._body(limit=4096), self.client_address[0],
                                   google_identity=self._share_google_identity(token))
        if access["share"].get("folder_id") is not None:
            folder = sharing.folder_view(token, access["session"])
            folder["ai"] = self._share_ai_payload(access["share"]["id"], access)
            body = {"folder": folder}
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

    def _share_session_viewer(self):
        """Reports whether the visitor's own Vidora cookie is signed in, for this share page only."""
        user = auth.read_session(self._cookie(auth.COOKIE_NAME)) if auth.enabled() else None
        return self._json(200, {"authenticated": bool(user), "email": user["email"] if user else ""})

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

    def _share_playback_video(self, share):
        video = store.get_video(share["video_id"], owner=share["owner"])
        if not video or not video.get("media_key") or video["media_key"] != share["media_key"]:
            raise sharing.ShareError(410, "影片來源已變更，請向分享者索取新連結。")
        return video

    def _share_playback(self, token, video_id=None):
        access = self._shared_access(token, video_id)
        share = access["share"]
        if share.get("folder_id") is not None and video_id is None:
            raise sharing.ShareError(404, "請先選取分享影片。")
        prefix = f"/s/{token}/" + (f"videos/{video_id}/" if video_id else "")
        payload = self._playback_payload(self._share_playback_video(share), prefix, prepare=True)
        self._shared_access(token, video_id)
        return self._json(200, {"playback": payload})

    def _share_media(self, token, video_id=None, source_id=None):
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

        if source_id:
            return self._serve_webm(self._share_playback_video(share), source_id,
                                    cache_control="no-store", access_check=allowed)
        mime_type = share["media_type"] or "video/mp4"
        if not mime_type.startswith("video/"):
            mime_type = "application/octet-stream"
        return self._stream_object(share["media_key"], mime_type, cache_control="no-store", access_check=allowed)

    def _share_storyboards(self, token, video_id=None, source_id=None):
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

        prefix = f"/s/{token}/" + (f"videos/{video_id}/" if video_id else "")
        video = self._share_playback_video(share)
        if source_id:
            # Deferred to keep the share routes free of the server import cycle.
            from .server import media_storage
            cache = storyboards.storyboard_cache(media_storage(), store.DATA_DIR)
            revision = video.get("current_source_version", 0)
            if source_id != cache.source_id(video["media_key"], revision):
                return self._error(409, "影片來源已變更，請重新載入播放器。")
            status = cache.describe(video["media_key"], revision,
                                    (video.get("duration_ms") or 0) / 1000, prepare=True)
            if status["state"] != "ready":
                return self._json(202, {"storyboard": self._storyboard_payload(video, prefix, prepare=True)})
            return self._stream_object(f"{source_id}.jpg", "image/jpeg", storage=cache.storage,
                                       cache_control="no-store", access_check=allowed)
        return self._json(200, {"storyboard": self._storyboard_payload(video, prefix, prepare=True)})

    def _share_watch(self, token, video_id=None):
        if self.headers.get("Content-Type", "").split(";", 1)[0].strip().lower() != "application/json":
            return self._error(415, "觀看事件只接受 application/json。")
        result = activity.record_share_watch(
            token, self._cookie(sharing.VIEW_COOKIE), self._share_viewer({}),
            self._body(limit=4096), video_id=video_id,
        )
        return self._json(200, result)

    def _share_progress(self, token, video_id, method):
        access = self._shared_access(token, video_id)
        share = access["share"]
        if share.get("folder_id") is not None and video_id is None:
            raise sharing.ShareError(404, "請先選取分享影片。")
        video_id = share.get("video_id")
        if not video_id:
            raise sharing.ShareError(404, "找不到分享影片。")
        user = auth.read_session(self._cookie(auth.COOKIE_NAME)) if auth.enabled() else None
        if method == "GET":
            position = membership.history_progress(user["email"], share["id"], video_id) if user else None
            return self._json(200, {"position_ms": position})
        payload = self._body(limit=4096)
        position = payload.get("position_ms")
        if type(position) is not int or position < 0:
            raise sharing.ShareError(400, "觀看位置格式不正確。")
        duration = max(0, int(share.get("duration_ms") or 0))
        if duration:
            if position > duration + 2000:
                raise sharing.ShareError(400, "觀看位置超出影片長度。")
            position = min(position, duration)
        saved = membership.save_history(user["email"], share["id"], video_id, position) if user else False
        return self._json(200, {"saved": saved})

    def _public_share(self, method, path):
        match = re.fullmatch(rf"/s/({sharing.TOKEN_PATTERN})(?:/(.*))?", path)
        if not match:
            return self._json(404, {"error": "找不到這個分享連結。"})
        token, action = match.groups()
        if method == "GET" and action is None:
            return self._redirect(f"/s/{token}/")
        if method == "GET" and action == "":
            return self._static("share.html")
        if method in {"POST", "DELETE"} and not self._require_same_origin():
            return
        try:
            if method == "GET" and action in {"login", "login/"}:
                info = sharing.share_info(token)
                if not info["google_required"]:
                    return self._redirect(f"/s/{token}/")
                if action == "login/":
                    return self._redirect(f"/s/{token}/login")
                return self._static("share-login.html")
            if method == "GET" and action == "info":
                return self._json(200, sharing.share_info(token, self._share_google_identity(token)))
            if method == "GET" and action == "viewer":
                return self._share_session_viewer()
            if method == "POST" and action == "google":
                return self._share_google_start(token)
            if method == "POST" and action == "code":
                result = sharing.request_code(token, self._body(limit=4096), self.client_address[0])
                return self._json(202, result)
            if method == "POST" and action == "open":
                return self._share_open(token)
            if method == "POST" and action == "watch":
                return self._share_watch(token)
            watch = re.fullmatch(r"videos/([A-Za-z0-9-]+)/watch", action or "")
            if method == "POST" and watch:
                return self._share_watch(token, watch[1])
            if method in {"GET", "POST"} and action == "progress":
                return self._share_progress(token, None, method)
            if method == "GET" and action == "status":
                access = self._shared_access(token)
                return self._json(200, {"active": True, "expires_at": sharing._iso(access["expires_at"])})
            if method == "GET" and action == "view":
                access = self._shared_access(token)
                if access["share"].get("folder_id") is not None:
                    raise sharing.ShareError(404, "請先選取分享影片。")
                return self._json(200, {"view": self._share_view_payload(token, access)})
            if method == "GET" and action == "videos":
                return self._json(200, {"folder": sharing.folder_view(token, self._cookie(sharing.VIEW_COOKIE))})
            if method in {"GET", "DELETE"} and action == "ai":
                return self._share_history(token, method=method)
            if method == "POST" and action == "ai":
                return self._share_ask(token)
            if method == "POST" and action == "ai/stop":
                return self._share_ask_stop(token)
            nested = re.fullmatch(r"videos/([A-Za-z0-9-]+)(?:/(media|playback(?:/[0-9a-f]{64}\.webm)?|status|progress|ai|ai/stop|storyboards(?:/[0-9a-f]{64}\.jpg)?|captions/(?:original|translated|bilingual)\.vtt))?", action or "")
            if method == "GET" and nested and nested[2] == "storyboards":
                return self._share_storyboards(token, nested[1])
            if method == "GET" and nested and nested[2] and nested[2].startswith("storyboards/"):
                return self._share_storyboards(token, nested[1], nested[2].split("/")[1][:-4])
            if method in {"GET", "POST"} and nested and nested[2] == "progress":
                return self._share_progress(token, nested[1], method)
            if method in {"GET", "DELETE"} and nested and nested[2] == "ai":
                return self._share_history(token, nested[1], method)
            if method == "POST" and nested and nested[2] == "ai":
                return self._share_ask(token, nested[1])
            if method == "POST" and nested and nested[2] == "ai/stop":
                return self._share_ask_stop(token, nested[1])
            if method == "GET" and nested:
                video_id, resource = nested.groups()
                access = self._shared_access(token, video_id)
                if resource is None:
                    return self._json(200, {"view": self._share_view_payload(token, access)})
                if resource == "media":
                    return self._share_media(token, video_id)
                if resource == "playback":
                    return self._share_playback(token, video_id)
                if resource.startswith("playback/"):
                    return self._share_media(token, video_id, resource.split("/")[1][:-5])
                if resource == "status":
                    return self._json(200, {"active": True, "expires_at": sharing._iso(access["expires_at"])})
                return self._share_captions(token, resource.split("/")[1].split(".")[0], video_id)
            if method == "GET" and action == "playback":
                return self._share_playback(token)
            webm = re.fullmatch(r"playback/([0-9a-f]{64})\.webm", action or "")
            if method == "GET" and webm:
                return self._share_media(token, source_id=webm[1])
            boards = re.fullmatch(r"storyboards(?:/([0-9a-f]{64})\.jpg)?", action or "")
            if method == "GET" and boards:
                return self._share_storyboards(token, source_id=boards[1])
            if method == "GET" and action == "media":
                return self._share_media(token)
            if method == "GET" and action in {"captions/original.vtt", "captions/translated.vtt", "captions/bilingual.vtt"}:
                return self._share_captions(token, action.split("/")[1].split(".")[0])
            return self._json(404, {"error": "找不到這個分享操作。"})
        except (sharing.ShareError, admin.AdminError) as error:
            return self._json(error.status, {"error": str(error)})
        except (ValueError, TypeError):
            return self._json(400, {"error": "分享驗證格式不正確。"})
        except Exception:
            return self._json(500, {"error": "無法讀取影片分享，請稍後再試。"})
