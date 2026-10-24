"""Synchronized model-price catalog from TokenUsageInsights ``pricing.csv``.

The catalog is only a fallback: an exact ``ai_pricing`` row for a service and
model always wins. Rows are keyed by a normalized model name so provider IDs
(``gpt-5.4``) and display names (``GPT-5.4``) resolve to the same entry.

Every update is an atomic full replacement. A failed download or an invalid
file leaves the previous catalog and its ETag in place, and the sync reports
the error instead of silently pricing requests with zero.
"""
import csv
import io
import os
import re
from .database import sqlite3
import threading
import unicodedata
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timedelta, timezone
from decimal import Decimal, InvalidOperation

from . import admin, store


DEFAULT_SOURCE_URL = 'https://raw.githubusercontent.com/doggy8088/TokenUsageInsights/main/pricing.csv'
DEFAULT_SYNC_HOURS = 24
MAX_SYNC_HOURS = 168
MAX_URL_LENGTH = 2048
MAX_BYTES = 2_000_000
MAX_PRICE = Decimal('1000000000')
MIN_ROWS = 20
FETCH_TIMEOUT = 10
RETRY_AFTER_ERROR = timedelta(hours=1)
MAX_ERROR_LENGTH = 300
UNIT = '1M Tokens'

# Manual pricing wins, so deployments such as Cursor or Ollama are ranked last.
_DEPLOYMENT_PRIORITY = {
    'global': 0,
    'xai api': 1,
    'google ai': 2,
    'cloud': 3,
    'meta': 4,
    'cursor': 5,
    'local/oss': 6,
    'ollama': 7,
}
_THRESHOLD = re.compile(r'\(\s*[<>]\s*\d+(?:\.\d+)?\s*k\s*\)', re.IGNORECASE)
_EFFORT = re.compile(r'\((?:extra[\s-]*high|high|medium|low|thinking)\)', re.IGNORECASE)
# Provider IDs also append the effort as a suffix: gemini-3.8-flash-high.
_EFFORT_SUFFIX = re.compile(r'-(?:extra-high|high|medium|low|thinking)$')
_NUMBER = re.compile(r'\d+(?:\.\d+)?')
_CONTROL = re.compile(r'[\x00-\x1f\x7f]')
_sync_lock = threading.Lock()


def install_schema(db):
    statements = (
        'CREATE TABLE IF NOT EXISTS ai_pricing_catalog (model_key TEXT PRIMARY KEY, model TEXT NOT NULL, deployment TEXT NOT NULL, input_usd_per_million TEXT NOT NULL, cached_input_usd_per_million TEXT, output_usd_per_million TEXT NOT NULL, batch_usd_per_million TEXT, updated_at TEXT NOT NULL)',
        'CREATE INDEX IF NOT EXISTS idx_ai_pricing_catalog_model ON ai_pricing_catalog(model)',
        'CREATE TABLE IF NOT EXISTS ai_pricing_catalog_state (id INTEGER PRIMARY KEY CHECK(id = 1), source_url TEXT NOT NULL, etag TEXT, last_modified TEXT, fetched_at TEXT, checked_at TEXT, status TEXT NOT NULL, error TEXT, row_count INTEGER NOT NULL DEFAULT 0)',
    )
    for statement in statements:
        db.execute(statement)


def source_url():
    value = (os.environ.get('VIDORA_PRICING_URL') or '').strip() or DEFAULT_SOURCE_URL
    if len(value) > MAX_URL_LENGTH:
        raise admin.AdminError(502, 'VIDORA_PRICING_URL 過長。')
    parsed = urllib.parse.urlsplit(value)
    if parsed.scheme not in ('http', 'https') or not parsed.hostname or parsed.username or parsed.password:
        raise admin.AdminError(502, 'VIDORA_PRICING_URL 必須是沒有帳密的 HTTP(S) 網址。')
    return value


def sync_hours():
    raw = (os.environ.get('VIDORA_PRICING_SYNC_HOURS') or '').strip() or str(DEFAULT_SYNC_HOURS)
    try:
        hours = int(raw)
    except (TypeError, ValueError):
        return DEFAULT_SYNC_HOURS
    return hours if 0 <= hours <= MAX_SYNC_HOURS else DEFAULT_SYNC_HOURS


def model_key(value):
    """Fold display names and API IDs into one key used by the catalog."""
    if not isinstance(value, str):
        return ''
    text = unicodedata.normalize('NFKC', value).strip().casefold()
    text = _THRESHOLD.sub(' ', text)
    text = _EFFORT.sub(' ', text)
    text = re.sub(r'[\s_/.:]+', '-', text)
    text = re.sub(r'[^0-9a-z-]+', '-', text)
    return re.sub(r'-{2,}', '-', text).strip('-')[:160]


def _invalid(message):
    raise admin.AdminError(502, message)


def _header(value):
    return re.sub(r'\s+', '', unicodedata.normalize('NFKC', value or '')).casefold()


_HEADERS = {
    'model': '模型名稱',
    'deployment': '部署類型',
    'unit': '單位',
    'input': '輸入價格(美金)',
    'cached': '快取輸入價格(美金)',
    'output': '輸出價格(美金)',
    'batch': '批次 API 價格(美金)',
}


def _label(value, label, maximum=160, required=True):
    value = (value or '').strip()
    if (_CONTROL.search(value) or (required and not value) or len(value) > maximum):
        _invalid(f'價格來源的{label}格式不正確。')
    return value


def _price(value, label, required=True):
    value = (value or '').strip()
    if not value or value.upper() in ('N/A', 'NA', '-'):
        if required:
            _invalid(f'價格來源缺少{label}。')
        return None
    if not _NUMBER.fullmatch(value):
        _invalid(f'價格來源的{label}不是有效數字。')
    try:
        number = Decimal(value)
        if not number.is_finite() or number < 0 or number > MAX_PRICE or -6 > number.as_tuple().exponent:
            raise InvalidOperation
    except (InvalidOperation, ValueError):
        _invalid(f'價格來源的{label}不是有效的非負數（最多六位小數）。')
    return format(number.quantize(Decimal('0.000001')), 'f')


def _batch(value):
    value = (value or '').strip()
    if not value or value.upper() in ('N/A', 'NA', '-'):
        return None
    if _CONTROL.search(value) or len(value) > 120:
        _invalid('價格來源的批次價格格式不正確。')
    return value


def _rank(row):
    name = row['model']
    threshold_match = _THRESHOLD.search(name)
    threshold = 2 if threshold_match and '>' in threshold_match.group() else 1 if threshold_match else 0
    effort = 1 if re.search(r'\((?:extra[\s-]*high|high|medium|low|thinking)\)', name, re.IGNORECASE) else 0
    deployment = _DEPLOYMENT_PRIORITY.get(row['deployment'].casefold(), len(_DEPLOYMENT_PRIORITY))
    return threshold, effort, deployment, name.casefold()


def parse(text):
    """Validate the upstream CSV and return one row per normalized model key."""
    reader = csv.DictReader(io.StringIO(text))
    if not reader.fieldnames:
        _invalid('價格來源沒有 CSV 標題列。')
    headers = {}
    for raw in reader.fieldnames:
        key = _header(raw)
        if key:
            headers.setdefault(key, raw)
    missing = [label for field, label in _HEADERS.items()
               if field not in ('cached', 'batch') and _header(label) not in headers]
    if missing:
        _invalid('價格來源缺少欄位：' + '、'.join(missing))
    rows = {}
    for raw in reader:
        values = {field: (raw.get(headers.get(_header(label), '')) or '')
                  for field, label in _HEADERS.items()}
        if not any(value.strip() for value in values.values()):
            continue
        if _header(values['unit']) != _header(UNIT):
            _invalid(f'價格來源使用未支援的單位：{values["unit"].strip() or "空白"}。')
        name = _label(values['model'], '模型名稱')
        deployment = _label(values['deployment'], '部署類型', 80)
        key = model_key(name)
        if not key:
            _invalid('價格來源有無法識別的模型名稱。')
        candidate = {
            'model_key': key,
            'model': name,
            'deployment': deployment,
            'input_usd_per_million': _price(values['input'], f'{name} 的輸入價格'),
            'cached_input_usd_per_million': _price(values['cached'], f'{name} 的快取輸入價格', required=False),
            'output_usd_per_million': _price(values['output'], f'{name} 的輸出價格'),
            'batch_usd_per_million': _batch(values['batch']),
        }
        current = rows.get(key)
        if current is None or _rank(candidate) < _rank(current):
            rows[key] = candidate
    if len(rows) < MIN_ROWS:
        _invalid(f'價格來源只有 {len(rows)} 筆可用模型，為避免覆蓋既有價格已取消更新。')
    return sorted(rows.values(), key=lambda row: row['model_key'])


def fetch(url, etag=None, last_modified=None):
    """Return ``(text, etag, last_modified, not_modified)``; errors stay generic."""
    headers = {'User-Agent': 'Vidora-pricing-catalog/1.0', 'Accept': 'text/csv,text/plain;q=0.9,*/*;q=0.1'}
    if etag:
        headers['If-None-Match'] = etag
    if last_modified:
        headers['If-Modified-Since'] = last_modified
    request = urllib.request.Request(url, headers=headers)
    try:
        with urllib.request.urlopen(request, timeout=FETCH_TIMEOUT) as response:
            data = response.read(MAX_BYTES + 1)
            if len(data) > MAX_BYTES:
                _invalid('價格來源檔案過大，已取消更新。')
            try:
                text = data.decode('utf-8-sig')
            except UnicodeDecodeError:
                _invalid('價格來源不是 UTF-8 文字。')
            return text, response.headers.get('ETag'), response.headers.get('Last-Modified'), False
    except urllib.error.HTTPError as error:
        if error.code == 304:
            return None, etag, last_modified, True
        _invalid(f'價格來源回應 HTTP {error.code}。')
    except admin.AdminError:
        raise
    except (urllib.error.URLError, TimeoutError, OSError, ValueError):
        _invalid('無法連線價格來源，請確認網路後重試。')


def _now():
    return datetime.now(timezone.utc).isoformat()


def _parse_time(value):
    try:
        parsed = datetime.fromisoformat(value)
    except (TypeError, ValueError):
        return None
    return parsed if parsed.tzinfo else parsed.replace(tzinfo=timezone.utc)


def _due(state, now, url):
    hours = sync_hours()
    if hours == 0:
        return False
    if state is None or state['source_url'] != url or not state['fetched_at']:
        return True
    if state['status'] == 'error':
        checked = _parse_time(state['checked_at'])
        return checked is None or now - checked >= RETRY_AFTER_ERROR
    checked = _parse_time(state['checked_at']) or _parse_time(state['fetched_at'])
    return checked is None or now - checked >= timedelta(hours=hours)


def _save_state(db, url, now, *, status, fetched_at, etag, last_modified, error, row_count):
    db.execute(
        'INSERT OR REPLACE INTO ai_pricing_catalog_state'
        '(id, source_url, etag, last_modified, fetched_at, checked_at, status, error, row_count) '
        'VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?)',
        (url, etag, last_modified, fetched_at, now, status, error, row_count),
    )


def _record_failure(url, now, message):
    safe = _CONTROL.sub(' ', str(message))[:MAX_ERROR_LENGTH]
    try:
        with store.connect() as db:
            db.execute('BEGIN IMMEDIATE')
            state = db.execute('SELECT * FROM ai_pricing_catalog_state WHERE id=1').fetchone()
            _save_state(
                db, url, now, status='error', fetched_at=state['fetched_at'] if state else None,
                etag=state['etag'] if state else None,
                last_modified=state['last_modified'] if state else None,
                error=safe, row_count=state['row_count'] if state else 0,
            )
    except sqlite3.Error:
        pass


def _backfill():
    """Estimate recorded requests that had no price before this catalog arrived."""
    from . import costs

    return costs.backfill()


def _replace(url, rows, now, etag, last_modified):
    with store.connect() as db:
        db.execute('BEGIN IMMEDIATE')
        old = {row['model_key']: row for row in db.execute('SELECT * FROM ai_pricing_catalog')}
        added = updated = unchanged = 0
        for row in rows:
            previous = old.get(row['model_key'])
            if previous is None:
                added += 1
            elif any(previous[field] != row[field] for field in row):
                updated += 1
            else:
                unchanged += 1
        removed = len(old.keys() - {row['model_key'] for row in rows})
        db.execute('DELETE FROM ai_pricing_catalog')
        db.executemany(
            'INSERT INTO ai_pricing_catalog(model_key, model, deployment, input_usd_per_million, '
            'cached_input_usd_per_million, output_usd_per_million, batch_usd_per_million, updated_at) '
            'VALUES (?, ?, ?, ?, ?, ?, ?, ?)',
            [(row['model_key'], row['model'], row['deployment'], row['input_usd_per_million'],
              row['cached_input_usd_per_million'], row['output_usd_per_million'],
              row['batch_usd_per_million'], now) for row in rows],
        )
        _save_state(db, url, now, status='current', fetched_at=now, etag=etag,
                    last_modified=last_modified, error=None, row_count=len(rows))
    backfilled = _backfill()
    return {
        'status': 'updated' if added or updated or removed else 'unchanged',
        'source_url': url,
        'row_count': len(rows),
        'added': added,
        'updated': updated,
        'removed': removed,
        'unchanged': unchanged,
        'backfilled': backfilled,
        'fetched_at': now,
        'checked_at': now,
        'error': None,
    }


def sync(force=False):
    """Check the source and replace the catalog when it changed.

    ``force`` only bypasses the interval check; conditional headers still avoid
    downloading an unchanged file. Manual callers see failures as AdminError.
    """
    url = source_url()
    now = datetime.now(timezone.utc)
    with _sync_lock:
        with store.connect() as db:
            state = db.execute('SELECT * FROM ai_pricing_catalog_state WHERE id=1').fetchone()
            row_count = db.execute('SELECT COUNT(*) FROM ai_pricing_catalog').fetchone()[0]
        if not force and not _due(state, now, url):
            return {
                'status': 'skipped', 'source_url': url, 'row_count': row_count, 'backfilled': 0,
                'fetched_at': state['fetched_at'] if state else None,
                'checked_at': state['checked_at'] if state else None,
                'error': state['error'] if state else None,
            }
        etag = state['etag'] if state and state['source_url'] == url else None
        last_modified = state['last_modified'] if state and state['source_url'] == url else None
        try:
            text, new_etag, new_last_modified, not_modified = fetch(url, etag, last_modified)
            if not_modified:
                fetched_at = state['fetched_at'] if state else now.isoformat()
                with store.connect() as db:
                    db.execute('BEGIN IMMEDIATE')
                    _save_state(db, url, now.isoformat(), status='current', fetched_at=fetched_at,
                                etag=new_etag, last_modified=new_last_modified, error=None,
                                row_count=row_count)
                return {
                    'status': 'not_modified', 'source_url': url, 'row_count': row_count, 'backfilled': 0,
                    'added': 0, 'updated': 0, 'removed': 0, 'unchanged': row_count,
                    'fetched_at': fetched_at, 'checked_at': now.isoformat(), 'error': None,
                }
            rows = parse(text)
            return _replace(url, rows, now.isoformat(), new_etag, new_last_modified)
        except admin.AdminError as error:
            _record_failure(url, now.isoformat(), str(error))
            raise
        except Exception:
            message = '價格目錄同步失敗，既有價格保持不變。'
            _record_failure(url, now.isoformat(), message)
            raise admin.AdminError(502, message) from None


def tick():
    """Maintenance entry point; auto sync is disabled when the interval is 0."""
    try:
        return sync(force=False)
    except Exception:
        print('Vidora pricing catalog sync failed; it will retry on a later maintenance tick.')
        return None


def _state():
    try:
        with store.connect() as db:
            row = db.execute('SELECT * FROM ai_pricing_catalog_state WHERE id=1').fetchone()
            count = db.execute('SELECT COUNT(*) FROM ai_pricing_catalog').fetchone()[0]
            return dict(row) if row else None, count
    except sqlite3.Error:
        return None, 0


def status():
    try:
        url = source_url()
        config_error = None
    except admin.AdminError as error:
        url = DEFAULT_SOURCE_URL
        config_error = str(error)
    state, count = _state()
    result = {
        'source_url': url,
        'auto_sync_hours': sync_hours(),
        'status': 'error' if config_error else 'never',
        'row_count': count,
        'fetched_at': None,
        'checked_at': None,
        'error': config_error,
        'last_source_url': None,
    }
    if state:
        result.update({
            'status': state['status'], 'fetched_at': state['fetched_at'],
            'checked_at': state['checked_at'], 'error': state['error'] or config_error,
            'last_source_url': state['source_url'],
        })
    if result['status'] != 'error' and count == 0:
        result['status'] = 'never'
    fetched = _parse_time(result['fetched_at'])
    checked = _parse_time(result['checked_at']) or fetched
    hours = result['auto_sync_hours']
    result['stale'] = bool(hours and checked and datetime.now(timezone.utc) - checked >= timedelta(hours=hours))
    return result


def list_catalog(filters=None):
    filters = filters or {}
    try:
        offset, size = int(filters.get('offset', 0)), int(filters.get('limit', 50))
    except (TypeError, ValueError):
        raise admin.AdminError(400, 'offset 必須是 0–1000000000，limit 必須是 1–200。') from None
    if not 0 <= offset <= 1000000000 or not 1 <= size <= 200:
        raise admin.AdminError(400, 'offset 必須是 0–1000000000，limit 必須是 1–200。')
    where, args = [], []
    search = (filters.get('q') or '').strip()
    if search:
        if len(search) > 160 or _CONTROL.search(search):
            raise admin.AdminError(400, 'q 格式不正確。')
        where.append("(model_key LIKE ? ESCAPE '\\' OR model LIKE ? ESCAPE '\\' OR deployment LIKE ? ESCAPE '\\')")
        pattern = '%' + search.replace('\\', '\\\\').replace('%', '\\%').replace('_', '\\_') + '%'
        args.extend((pattern, pattern, pattern))
    clause = ' WHERE ' + ' AND '.join(where) if where else ''
    with store.connect() as db:
        total = db.execute('SELECT COUNT(*) FROM ai_pricing_catalog' + clause, args).fetchone()[0]
        items = [dict(row) for row in db.execute(
            'SELECT * FROM ai_pricing_catalog' + clause + ' ORDER BY deployment, model LIMIT ? OFFSET ?',
            (*args, size, offset),
        )]
    return {'items': items, 'total': total, 'limit': size, 'offset': offset,
            'currency': 'USD', 'unit': 'per_million_tokens'}


def lookup(db, model):
    """Return the catalog fallback for a model, if one is installed.

    The source lists the reasoning effort in parentheses while provider IDs
    append it (``gemini-3.8-flash-high``), so a miss retries without the suffix.
    An exact row always wins over its base model.
    """
    key = model_key(model)
    while True:
        if not key:
            return None
        row = db.execute(
            'SELECT input_usd_per_million, output_usd_per_million FROM ai_pricing_catalog WHERE model_key=?',
            (key,),
        ).fetchone()
        if row is not None:
            return row
        base = _EFFORT_SUFFIX.sub('', key)
        if base == key:
            return None
        key = base
