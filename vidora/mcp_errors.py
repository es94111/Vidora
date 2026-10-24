"""Read-only access to Vidora's stored service-error records for MCP tools."""

from __future__ import annotations

from .database import sqlite3
from contextlib import contextmanager
from pathlib import Path
from typing import Iterator, TypedDict

from . import database, store

MAX_QUERY_LENGTH = 200
MAX_SOURCE_LENGTH = 100
MAX_ERROR_ID_LENGTH = 128
MAX_RESULTS = 100
DEFAULT_RESULTS = 20


class MCPDataError(RuntimeError):
    """A safe-to-display MCP error for unavailable local Vidora data."""


class ErrorRecord(TypedDict):
    id: str
    source: str
    operation: str
    service_id: str
    job_id: str
    video_id: str
    message: str
    resolved: bool
    created_at: str


class SearchErrorsResult(TypedDict):
    items: list[ErrorRecord]
    returned_count: int
    limit: int
    has_more: bool


class GetErrorResult(TypedDict):
    error: ErrorRecord | None


@contextmanager
def _readonly_connection(db_path: str | Path | None = None) -> Iterator[sqlite3.Connection]:
    path = Path(db_path if db_path is not None else store.DB_PATH).expanduser().resolve()
    try:
        connection = database.connect(path, readonly=True, timeout=5)
        connection.row_factory = sqlite3.Row
        connection.execute("PRAGMA query_only = ON")
    except (OSError, sqlite3.Error, ValueError, database.StorageEncryptionError):
        raise MCPDataError(
            "Vidora's database is unavailable. Set VIDORA_DATA_DIR and supply the original VIDORA_DATABASE_KEY."
        ) from None
    try:
        yield connection
    finally:
        connection.close()


def _require_error_table(db: sqlite3.Connection) -> None:
    if db.execute(
        "SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'service_errors'"
    ).fetchone() is None:
        raise MCPDataError(
            "Vidora error records are not initialized. Start Vidora once to create or upgrade its database."
        )


def _validate_query(query: str) -> str:
    if not isinstance(query, str) or len(query) > MAX_QUERY_LENGTH:
        raise ValueError(f"query must be a string of at most {MAX_QUERY_LENGTH} characters")
    return query.strip()


def _validate_source(source: str | None) -> str | None:
    if source is None:
        return None
    if not isinstance(source, str) or len(source) > MAX_SOURCE_LENGTH:
        raise ValueError(f"source must be a string of at most {MAX_SOURCE_LENGTH} characters")
    return source.strip() or None


def _validate_limit(limit: int) -> int:
    if isinstance(limit, bool) or not isinstance(limit, int) or not 1 <= limit <= MAX_RESULTS:
        raise ValueError(f"limit must be an integer between 1 and {MAX_RESULTS}")
    return limit


def _like_pattern(value: str) -> str:
    escaped = value.replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_")
    return f"%{escaped}%"


def _record(row: sqlite3.Row) -> ErrorRecord:
    def safe_text(field: str, maximum: int) -> str:
        return store.redact(row[field] or "")[:maximum]

    return {
        "id": safe_text("id", MAX_ERROR_ID_LENGTH),
        "source": safe_text("source", MAX_SOURCE_LENGTH),
        "operation": safe_text("operation", 200),
        "service_id": safe_text("service_id", 254),
        "job_id": safe_text("job_id", 254),
        "video_id": safe_text("video_id", 254),
        "message": safe_text("message", 2000),
        "resolved": bool(row["resolved"]),
        "created_at": safe_text("created_at", 64),
    }


def search_errors(
    query: str = "",
    source: str | None = None,
    resolved: bool | None = None,
    limit: int = DEFAULT_RESULTS,
    *,
    db_path: str | Path | None = None,
) -> SearchErrorsResult:
    """Search redacted service errors, newest first; a blank query returns recent errors."""
    query = _validate_query(query)
    source = _validate_source(source)
    limit = _validate_limit(limit)
    if resolved is not None and not isinstance(resolved, bool):
        raise ValueError("resolved must be a boolean or null")

    clauses: list[str] = []
    values: list[object] = []
    if query:
        fields = ("message", "operation", "source", "service_id", "job_id", "video_id", "id")
        clauses.append("(" + " OR ".join(f"{field} LIKE ? ESCAPE '\\'" for field in fields) + ")")
        values.extend([_like_pattern(query)] * len(fields))
    if source is not None:
        clauses.append("source = ?")
        values.append(source)
    if resolved is not None:
        clauses.append("resolved = ?")
        values.append(int(resolved))

    where = " WHERE " + " AND ".join(clauses) if clauses else ""
    columns = "id, source, operation, service_id, job_id, video_id, message, resolved, created_at"
    with _readonly_connection(db_path) as db:
        _require_error_table(db)
        rows = db.execute(
            f"SELECT {columns} FROM service_errors{where} ORDER BY created_at DESC, id DESC LIMIT ?",
            (*values, limit + 1),
        ).fetchall()

    has_more = len(rows) > limit
    items = [_record(row) for row in rows[:limit]]
    return {"items": items, "returned_count": len(items), "limit": limit, "has_more": has_more}


def get_error(error_id: str, *, db_path: str | Path | None = None) -> GetErrorResult:
    """Return one redacted error by exact ID, without exposing its owner field."""
    if not isinstance(error_id, str) or not error_id.strip() or len(error_id) > MAX_ERROR_ID_LENGTH:
        raise ValueError(f"error_id must be a non-empty string of at most {MAX_ERROR_ID_LENGTH} characters")

    columns = "id, source, operation, service_id, job_id, video_id, message, resolved, created_at"
    with _readonly_connection(db_path) as db:
        _require_error_table(db)
        row = db.execute(
            f"SELECT {columns} FROM service_errors WHERE id = ?",
            (error_id.strip(),),
        ).fetchone()
    return {"error": _record(row) if row is not None else None}
