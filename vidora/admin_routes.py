"""HTTP adapter for the administrator API; every endpoint checks the signed session."""
import json
import re
import urllib.parse

from . import admin, auth, store


class AdminRoutes:
    def _admin_api(self, method, path, raw_query):
        user = auth.read_session(self._cookie(auth.COOKIE_NAME)) if auth.enabled() else None
        if not user:
            return self._error(401, "管理後台需要使用已授權的 Google 帳號登入；本機免登入模式不開放後台。")
        if not admin.is_admin(user["email"]):
            return self._error(403, "此帳號不是管理員。請由部署者設定 VIDORA_ADMIN_EMAILS。")
        if method != "GET":
            if not self._require_same_origin():
                return
            if self.headers.get("Sec-Fetch-Site", "") not in {"", "same-origin", "none"}:
                return self._error(403, "跨來源修改要求已拒絕。")
            if self.headers.get("Content-Type", "").split(";", 1)[0].strip().lower() != "application/json":
                return self._error(415, "後台修改操作只接受 application/json。")
        query = {key: values[0] for key, values in raw_query.items()}
        actor = user["email"]
        suffix = path[len("/api/admin/"):].rstrip("/")
        try:
            if method == "GET":
                return self._admin_get(suffix, query, actor)
            payload = self._body(limit=65536)
            return self._admin_write(method, suffix, payload, actor)
        except admin.AdminError as error:
            return self._error(error.status, error)
        except (ValueError, TypeError, json.JSONDecodeError):
            return self._error(400, "後台要求格式不正確。")
        except Exception:
            return self._error(500, "後台操作失敗，請檢查服務錯誤紀錄與伺服器狀態。")

    def _admin_get(self, suffix, query, actor):
        single = {"overview": admin.overview, "health": admin.health, "retention": admin.retention}
        lists = {"users": admin.list_users, "services": admin.list_services, "keys": admin.list_keys}
        if suffix in single:
            return self._json(200, single[suffix]())
        if suffix in lists:
            return self._json(200, lists[suffix](query))
        if suffix in {"usage", "errors", "audit", "jobs"}:
            return self._json(200, admin.list_records(suffix, query))
        match = re.fullmatch(r"jobs/([^/]+)/logs", suffix)
        if match:
            return self._json(200, admin.job_logs(match[1], query))
        match = re.fullmatch(r"export/(usage|errors|audit)", suffix)
        if match:
            body, total = admin.export_csv(actor, match[1], query)
            self.send_response(200)
            self.send_header("Content-Type", "text/csv; charset=utf-8")
            self.send_header("Content-Disposition", f'attachment; filename="vidora-{match[1]}.csv"')
            self.send_header("Cache-Control", "no-store")
            self.send_header("X-Content-Type-Options", "nosniff")
            self.send_header("X-Total-Count", str(total))
            self.send_header("X-Export-Limit", "10000")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        raise admin.AdminError(404, "找不到後台路徑。")

    def _admin_write(self, method, suffix, payload, actor):
        if method == "POST" and suffix in {"users", "services", "keys"}:
            singular, function = {"users": ("user", admin.save_user), "services": ("service", admin.save_service), "keys": ("key", admin.save_key)}[suffix]
            return self._json(201, {singular: function(actor, payload)})
        if method == "PUT" and suffix == "retention":
            return self._json(200, admin.save_retention(actor, payload))
        if method == "POST" and suffix == "retention/cleanup":
            return self._json(200, admin.cleanup(actor))
        match = re.fullmatch(r"(users|services|keys|errors)/([^/]+)", suffix)
        if method == "PUT" and match:
            resource, identifier = match.groups()
            identifier = urllib.parse.unquote(identifier)
            if resource == "errors":
                return self._json(200, admin.resolve_error(actor, identifier, payload.get("resolved")))
            singular, function = {"users": ("user", admin.save_user), "services": ("service", admin.save_service), "keys": ("key", admin.save_key)}[resource]
            return self._json(200, {singular: function(actor, payload, identifier)})
        if method == "DELETE" and match and match[1] in {"services", "keys"}:
            function = admin.delete_service if match[1] == "services" else admin.delete_key
            return self._json(200, function(actor, urllib.parse.unquote(match[2])))
        match = re.fullmatch(r"users/([^/]+)/revoke-sessions", suffix)
        if method == "POST" and match:
            return self._json(200, admin.revoke_user(actor, urllib.parse.unquote(match[1])))
        match = re.fullmatch(r"services/([^/]+)/test", suffix)
        if method == "POST" and match:
            return self._json(200, admin.test_service(actor, match[1]))
        match = re.fullmatch(r"jobs/([^/]+)/(retry|cancel)", suffix)
        if method == "POST" and match:
            job_id, action = match.groups()
            job = store.get_processing_job(job_id)
            if not job:
                raise admin.AdminError(404, "找不到工作。")
            try:
                if action == "cancel":
                    if job["status"] not in {"queued", "running"}:
                        raise admin.AdminError(409, "只有等待或執行中的工作可取消。")
                    updated = store.request_job_cancel(job_id, owner=job["owner"])
                else:
                    updated = store.retry_processing_job(job_id, owner=job["owner"])
            except admin.AdminError:
                raise
            except ValueError as error:
                raise admin.AdminError(409, str(error)) from None
            admin.audit(actor, "job." + action, job_id, "owner=" + job["owner"])
            if action == "retry":
                from .server import _start_processing_job
                _start_processing_job(updated)
            # Never return params, checkpoints or a glossary from a different user's job.
            safe = {key: updated.get(key) for key in ("id", "owner", "video_id", "kind", "status", "step", "progress", "attempt")}
            return self._json(202 if action == "retry" else 200, {"job": safe})
        raise admin.AdminError(404, "找不到後台路徑。")
