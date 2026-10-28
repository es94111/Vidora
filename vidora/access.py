"""Deployment-managed administration roles and default-deny HTTP capabilities."""
import os
import re


ROLE_ENVIRONMENTS = {
    "admin": "VIDORA_ADMIN_EMAILS",
    "operator": "VIDORA_OPERATOR_EMAILS",
    "viewer": "VIDORA_VIEWER_EMAILS",
}
READ_CAPABILITIES = {
    "overview.read", "users.read", "services.read", "usage.read", "errors.read",
    "audit.read", "jobs.read", "health.read", "alerts.read", "costs.read", "quality.read",
}
ROLE_CAPABILITIES = {
    "viewer": READ_CAPABILITIES,
    "operator": READ_CAPABILITIES | {"users.write", "jobs.write", "errors.write", "alerts.ack", "logs.read"},
    "admin": READ_CAPABILITIES | {
        "users.write", "jobs.write", "errors.write", "alerts.ack", "logs.read", "exports.read",
        "services.write", "keys.read", "keys.write", "settings.read", "settings.write",
        "backups.read", "backups.write", "pricing.read", "pricing.write", "budgets.read", "budgets.write",
        "updates.read", "updates.write",
    },
}


def emails(role):
    return {value.strip().lower() for value in os.environ.get(ROLE_ENVIRONMENTS[role], "").split(",") if value.strip()}


def staff_emails():
    return set().union(*(emails(role) for role in ROLE_ENVIRONMENTS))


def role(email):
    email = str(email or "").strip().lower()
    return next((name for name in ROLE_ENVIRONMENTS if email in emails(name)), "")


def capabilities(email):
    return sorted(ROLE_CAPABILITIES.get(role(email), ()))


def can(email, capability):
    return capability in ROLE_CAPABILITIES.get(role(email), ())


def endpoint_capability(method, suffix):
    if method == "GET":
        if suffix == "updates":
            return "updates.read"
        if suffix in {"overview", "users", "services", "usage", "errors", "audit", "jobs", "health", "alerts", "costs", "quality", "keys", "backups", "pricing", "budgets"}:
            return suffix + ".read"
        if suffix == "membership/settings":
            return "users.read"
        if re.fullmatch(r"users/[^/]+/shares", suffix):
            return "users.read"
        if suffix in {"retention", "alerts/settings", "backups/settings", "login-rate-limit", "api-rate-limits", "transcription-retries", "web-search"}:
            return "settings.read"
        if suffix == "pricing/catalog":
            return "pricing.read"
        if re.fullmatch(r"jobs/[^/]+/logs", suffix):
            return "jobs.read"
        if re.fullmatch(r"export/(usage|errors|audit)", suffix):
            return "exports.read"
        if re.fullmatch(r"backups/[^/]+/download", suffix):
            return "backups.read"
    if method == "POST":
        if suffix == "membership/settings":
            return "users.write"
        if re.fullmatch(r"users/[^/]+/shares/[^/]+/revoke", suffix):
            return "users.write"
        if suffix in {"updates/check", "updates/install"}:
            return "updates.write"
        if suffix in {"users", "services", "keys", "backups", "pricing"}:
            return suffix + ".write"
        if suffix == "backups/upload":
            return "backups.write"
        if suffix == "pricing/sync":
            return "pricing.write"
        if suffix == "retention/cleanup":
            return "settings.write"
        if suffix == "services/models":
            return "services.write"
        for resource, pattern in (("users", r"users/[^/]+/revoke-sessions"), ("services", r"services/[^/]+/(test|test-transcription)"), ("jobs", r"jobs/[^/]+/(retry|cancel)"), ("backups", r"backups/[^/]+/(validate|restore)")):
            if re.fullmatch(pattern, suffix):
                return resource + ".write"
    if method == "PUT":
        if suffix in {"retention", "alerts/settings", "backups/settings", "login-rate-limit", "api-rate-limits", "transcription-retries", "web-search"}:
            return "settings.write"
        if suffix == "budgets":
            return "budgets.write"
        if re.fullmatch(r"alerts/[^/]+", suffix):
            return "alerts.ack"
        match = re.fullmatch(r"(users|services|keys|errors|pricing)/[^/]+", suffix)
        if match:
            return match[1] + ".write"
    if method == "DELETE":
        match = re.fullmatch(r"(services|keys|backups|pricing)/[^/]+", suffix)
        if match:
            return match[1] + ".write"
    return None


def masked_email(value):
    value = str(value or "")
    return "•••@" + value.rsplit("@", 1)[1] if "@" in value else ("•••" if value else "")


def redact_records(result, kind, actor):
    if role(actor) != "viewer":
        return result
    for item in result.get("items", []):
        for field in ("owner", "actor", "email", "acknowledged_by"):
            if field in item:
                item[field] = masked_email(item[field])
        for field in ("error", "message", "detail", "display_name", "video_title", "target"):
            if item.get(field):
                item[field] = "（唯讀角色已遮蔽內容）"
        if kind == "alerts":
            item.pop("metadata", None)
            item.pop("dedup_key", None)
            if item.get("title"):
                item["title"] = "（唯讀角色已遮蔽內容）"
    return result


def public_services(result, actor):
    if role(actor) == "admin":
        return result
    fields = {"id", "name", "kind", "model", "enabled", "is_default", "source", "effective", "read_only"}
    return {**result, "items": [{key: value for key, value in item.items() if key in fields} for item in result.get("items", [])]}
