"""Synchronized model-price catalog from models.dev.

The catalog is only a fallback: an exact ``ai_pricing`` row for a service and
model always wins. Rows are keyed by the model's own normalized ID so provider IDs
(``gpt-5.4``), display names (``GPT-5.4``), and namespaced gateway IDs
(``google/gemini-3.5-transcribe``) resolve to the same entry.

The default source is models.dev's JSON API, whose ``cost`` values are USD per
million tokens. Models without token pricing (for example image-only models)
are skipped, and a model listed by several providers prefers the first-party
provider over resellers and gateways.

Every update is an atomic full replacement. A failed download or an invalid
payload leaves the previous catalog and its ETag in place, and the sync reports
the error instead of silently pricing requests with zero.
"""
import json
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


DEFAULT_SOURCE_URL = 'https://models.dev/api.json?type=all'
DEFAULT_SYNC_HOURS = 24
MAX_SYNC_HOURS = 168
MAX_URL_LENGTH = 2048
MAX_BYTES = 16 * 1024 * 1024
MAX_PRICE = Decimal('1000000000')
MIN_ROWS = 20
FETCH_TIMEOUT = 20
RETRY_AFTER_ERROR = timedelta(hours=1)
MAX_ERROR_LENGTH = 300

# A model can appear under many providers. First-party APIs are authoritative;
# resellers and gateways are only fallbacks for models nobody else lists.
_PROVIDER_PRIORITY = {
    'openai': 0,
    'anthropic': 1,
    'google': 2,
    'google-vertex': 3,
    'deepseek': 4,
    'xai': 5,
    'mistral': 6,
    'cohere': 7,
    'meta': 8,
    'alibaba': 9,
    'minimax': 10,
    'moonshotai': 11,
    'z-ai': 12,
    'amazon-bedrock': 20,
    'azure': 21,
    'github-copilot': 22,
    'groq': 23,
    'togetherai': 24,
    'fireworks-ai': 25,
    'cerebras': 26,
    'openrouter': 40,
    'vercel': 41,
    'llmgateway-providers': 42,
    'nano-gpt': 43,
}
_DEFAULT_PROVIDER_PRIORITY = 30
_THRESHOLD = re.compile(r'\(\s*[<>]\s*\d+(?:\.\d+)?\s*k\s*\)', re.IGNORECASE)
_EFFORT = re.compile(r'\((?:extra[\s-]*high|high|medium|low|thinking)\)', re.IGNORECASE)
# Provider IDs also append the effort as a suffix: gemini-3.8-flash-high.
_EFFORT_SUFFIX = re.compile(r'-(?:extra-high|high|medium|low|thinking)$')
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
    # Gateways namespace models by vendor (google/gemini-3.5-transcribe), but the
    # catalog prices the model itself, not the route that serves it.
    text = text.rsplit('/', 1)[-1].strip()
    text = _THRESHOLD.sub(' ', text)
    text = _EFFORT.sub(' ', text)
    text = re.sub(r'[\s_/.:]+', '-', text)
    text = re.sub(r'[^0-9a-z-]+', '-', text)
    return re.sub(r'-{2,}', '-', text).strip('-')[:160]


def _invalid(message):
    raise admin.AdminError(502, message)


def _label(value, label, maximum=160, required=True):
    value = value.strip() if isinstance(value, str) else ''
    if (_CONTROL.search(value) or (required and not value) or len(value) > maximum):
        _invalid(f'價格來源的{label}格式不正確。')
    return value


def _price(value, label):
    if isinstance(value, bool) or not isinstance(value, (int, float, Decimal, str)):
        _invalid(f'價格來源的{label}不是有效數字。')
    text = str(value).strip()
    if not text:
        _invalid(f'價格來源缺少{label}。')
    try:
        number = Decimal(text)
        if not number.is_finite() or number < 0 or number > MAX_PRICE:
            raise InvalidOperation
        if isinstance(value, str) and -6 > number.as_tuple().exponent:
            raise InvalidOperation
        rounded = number.quantize(Decimal('0.000001'))
        if number > 0 and rounded == 0:
            raise InvalidOperation
    except (InvalidOperation, ValueError):
        _invalid(f'價格來源的{label}不是有效的非負數（最多六位小數）。')
    return format(rounded, 'f')


def _rank(row, provider_id):
    name = row['model']
    threshold_match = _THRESHOLD.search(name)
    threshold = 2 if threshold_match and '>' in threshold_match.group() else 1 if threshold_match else 0
    effort = 1 if _EFFORT.search(name) else 0
    provider = _PROVIDER_PRIORITY.get(provider_id, _DEFAULT_PROVIDER_PRIORITY)
    return provider, threshold, effort, row['deployment'].casefold(), name.casefold(), provider_id


def _providers(payload):
    if not isinstance(payload, dict):
        _invalid('價格來源不是 models.dev 的 JSON 物件。')
    providers = payload.get('providers') if isinstance(payload.get('providers'), dict) else payload
    if not providers:
        _invalid('價格來源沒有可用的供應商資料。')
    return providers


def parse(text):
    """Validate models.dev JSON and return one row per normalized model key."""
    try:
        payload = json.loads((text or '').lstrip('\ufeff'))
    except (TypeError, ValueError):
        _invalid('價格來源不是有效的 JSON。')
    rows = {}
    current_provider = {}
    for raw_id, provider in _providers(payload).items():
        if not isinstance(provider, dict):
            _invalid('價格來源的供應商格式不正確。')
        provider_id = _label(provider.get('id') or raw_id, '供應商 ID', 160)
        deployment = _label(provider.get('name') or provider_id, '供應商名稱', 120)
        models = provider.get('models')
        if models is None:
            continue
        if not isinstance(models, dict):
            _invalid(f'價格來源的 {deployment} 模型清單格式不正確。')
        for raw_model_id, model in models.items():
            if not isinstance(model, dict):
                _invalid(f'價格來源的 {deployment} 模型格式不正確。')
            cost = model.get('cost')
            if not isinstance(cost, dict) or cost.get('input') is None or cost.get('output') is None:
                continue
            model_id = _label(model.get('id') or raw_model_id, '模型 ID')
            name = _label(model.get('name') or model_id, '模型名稱', 200)
            key = model_key(model_id)
            if not key:
                _invalid('價格來源有無法識別的模型 ID。')
            candidate = {
                'model_key': key,
                'model': name,
                'deployment': deployment,
                'input_usd_per_million': _price(cost['input'], f'{name} 的輸入價格'),
                'cached_input_usd_per_million': (
                    _price(cost['cache_read'], f'{name} 的快取輸入價格')
                    if cost.get('cache_read') is not None else None
                ),
                'output_usd_per_million': _price(cost['output'], f'{name} 的輸出價格'),
                'batch_usd_per_million': None,
            }
            current = rows.get(key)
            if current is None or _rank(candidate, provider_id) < _rank(current, current_provider[key]):
                rows[key] = candidate
                current_provider[key] = provider_id
    if len(rows) < MIN_ROWS:
        _invalid(f'價格來源只有 {len(rows)} 筆可用模型，為避免覆蓋既有價格已取消更新。')
    return sorted(rows.values(), key=lambda row: row['model_key'])


def fetch(url, etag=None, last_modified=None):
    """Return ``(text, etag, last_modified, not_modified)``; errors stay generic."""
    headers = {'User-Agent': 'Vidora-pricing-catalog/2.0',
               'Accept': 'application/json,text/json;q=0.9,*/*;q=0.1'}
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
    A catalog written before namespaced IDs were normalized still stores the
    vendor prefix (``google-gemini-3-5-transcribe``), so a miss also checks for
    that legacy key. An exact row always wins over its base model.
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
        legacy_rows = db.execute(
            'SELECT model, input_usd_per_million, output_usd_per_million FROM ai_pricing_catalog '
            'WHERE model_key LIKE ? ORDER BY length(model_key), model_key',
            (f'%-{key}',),
        ).fetchall()
        for legacy in legacy_rows:
            if model_key(legacy['model']) == key:
                return legacy
        base = _EFFORT_SUFFIX.sub('', key)
        if base == key:
            return None
        key = base
