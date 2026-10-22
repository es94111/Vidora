"""USD estimates, immutable reservation prices and retention-independent monthly totals.

Install through a migration, never at runtime. Monetary API values are decimal strings;
prices are USD / million tokens (six decimals, maximum one billion). Each request's
combined estimate rounds half-up to one microdollar. Provider bills are not represented.
The compact ledger is intentionally retained after ai_usage pruning: do not delete it,
as its IDs also guarantee idempotency. Budget settings only produce warnings.
"""
import json
import re
import sqlite3
import uuid
from datetime import datetime, timezone
from decimal import Decimal, InvalidOperation, ROUND_HALF_UP, localcontext

from . import admin, pricing_catalog, store


MAX_VALUE = Decimal('1000000000')


def _decimal(value, label, maximum=MAX_VALUE):
    if isinstance(value, bool) or not isinstance(value, (str, int, float, Decimal)) or len(str(value)) > 80:
        raise admin.AdminError(400, f'{label}: invalid decimal')
    try:
        number = Decimal(str(value))
        if not number.is_finite() or number < 0 or number > maximum or not -6 <= number.as_tuple().exponent <= 9:
            raise InvalidOperation
    except (InvalidOperation, ValueError):
        raise admin.AdminError(400, f'{label}: expected finite nonnegative decimal, at most six decimal places') from None
    return format(number, 'f')


def _month(value=None):
    value = value if value is not None else datetime.now(timezone.utc).strftime('%Y-%m')
    if not isinstance(value, str) or not re.fullmatch(r'[0-9]{4}-(0[1-9]|1[0-2])', value) or value[:4] == '0000':
        raise admin.AdminError(400, 'month must be YYYY-MM')
    return value  # Future months are allowed and return empty totals.


def _usd(micro):
    micro = int(micro)
    return f'{micro // 1000000}.{micro % 1000000:06d}'


def install_schema(db):
    """Idempotent migration; pre-install history has unknown prices, not today's prices."""
    statements = (
        'CREATE TABLE IF NOT EXISTS ai_pricing (id TEXT PRIMARY KEY, service_id TEXT NOT NULL, model TEXT NOT NULL, input_usd_per_million TEXT NOT NULL, output_usd_per_million TEXT NOT NULL, updated_at TEXT NOT NULL, UNIQUE(service_id, model))',
        'CREATE TABLE IF NOT EXISTS ai_cost_ledger (usage_id TEXT PRIMARY KEY, owner TEXT NOT NULL, month TEXT NOT NULL, input_rate TEXT, output_rate TEXT, state TEXT NOT NULL, cost_micro TEXT)',
        'CREATE TABLE IF NOT EXISTS ai_cost_monthly (owner TEXT NOT NULL, month TEXT NOT NULL, known INTEGER NOT NULL DEFAULT 0, unknown INTEGER NOT NULL DEFAULT 0, pending INTEGER NOT NULL DEFAULT 0, cost_micro TEXT NOT NULL DEFAULT \'0\', PRIMARY KEY(owner, month))',
        'CREATE TABLE IF NOT EXISTS ai_cost_settings (id INTEGER PRIMARY KEY CHECK(id = 1), payload TEXT NOT NULL)',
        'CREATE INDEX IF NOT EXISTS idx_ai_cost_month ON ai_cost_monthly(month)',
    )
    for statement in statements:
        db.execute(statement)
    pricing_catalog.install_schema(db)
    rows = db.execute("SELECT id, owner, created_at, status FROM ai_usage WHERE status != 'blocked'")
    for row in rows:
        state = 'pending' if row['status'] == 'running' else 'unknown'
        month = datetime.fromisoformat(row['created_at']).astimezone(timezone.utc).strftime('%Y-%m')
        inserted = db.execute('INSERT OR IGNORE INTO ai_cost_ledger VALUES (?, ?, ?, NULL, NULL, ?, NULL)',
                              (row['id'], row['owner'], month, state)).rowcount
        if inserted:
            _adjust(db, row['owner'], month, **{state: 1})


def _adjust(db, owner, month, known=0, unknown=0, pending=0, micro=0):
    db.execute('INSERT OR IGNORE INTO ai_cost_monthly(owner, month) VALUES (?, ?)', (owner, month))
    old = db.execute('SELECT cost_micro FROM ai_cost_monthly WHERE owner=? AND month=?', (owner, month)).fetchone()
    db.execute('UPDATE ai_cost_monthly SET known=known+?, unknown=unknown+?, pending=pending+?, cost_micro=? WHERE owner=? AND month=?',
               (known, unknown, pending, str(int(old['cost_micro']) + micro), owner, month))


def reserve(db, usage_id, owner, month, service_id, model):
    """Called inside usage's BEGIN IMMEDIATE transaction, only for admitted requests."""
    price = db.execute('SELECT input_usd_per_million, output_usd_per_million FROM ai_pricing WHERE service_id=? AND model=?',
                       (service_id, model)).fetchone()
    if price is None:
        price = pricing_catalog.lookup(db, model)
    inserted = db.execute('INSERT OR IGNORE INTO ai_cost_ledger VALUES (?, ?, ?, ?, ?, \'pending\', NULL)',
                          (usage_id, owner, month, price['input_usd_per_million'] if price else None,
                           price['output_usd_per_million'] if price else None)).rowcount
    if inserted:
        _adjust(db, owner, month, pending=1)


def finalize(db, usage_id, input_tokens, output_tokens):
    """Use an IMMEDIATE transaction. Repeated finalization is a no-op, even after retention."""
    row = db.execute('SELECT * FROM ai_cost_ledger WHERE usage_id=?', (usage_id,)).fetchone()
    if not row or row['state'] != 'pending':
        return
    valid = all(isinstance(v, int) and not isinstance(v, bool) and 0 <= v <= 9223372036854775807
                for v in (input_tokens, output_tokens))
    micro = None
    if valid and row['input_rate'] is not None and row['output_rate'] is not None:
        with localcontext() as ctx:
            ctx.prec = 80
            micro = int((Decimal(row['input_rate']) * input_tokens + Decimal(row['output_rate']) * output_tokens).quantize(Decimal(1), rounding=ROUND_HALF_UP))
    state = 'known' if micro is not None else 'unknown'
    db.execute('UPDATE ai_cost_ledger SET state=?, cost_micro=? WHERE usage_id=?', (state, str(micro) if micro is not None else None, usage_id))
    _adjust(db, row['owner'], row['month'], pending=-1, micro=micro or 0, **{state: 1})


def _paging(filters):
    try:
        raw_offset, raw_size = filters.get('offset', 0), filters.get('limit', 50)
        if isinstance(raw_offset, bool) or isinstance(raw_size, bool):
            raise ValueError
        offset, size = int(raw_offset), int(raw_size)
    except (TypeError, ValueError):
        raise admin.AdminError(400, 'offset must be 0–1000000000 and limit 1–200') from None
    if not 0 <= offset <= 1000000000 or not 1 <= size <= 200:
        raise admin.AdminError(400, 'offset must be 0–1000000000 and limit 1–200')
    return size, offset


def list_pricing(filters=None):
    filters = filters or {}
    size, offset = _paging(filters)
    where, args = [], []
    for key in ('service_id', 'model'):
        if key in filters:
            where.append(key + '=?')
            args.append(admin._text(filters[key], key, 160))
    clause = ' WHERE ' + ' AND '.join(where) if where else ''
    with store.connect() as db:
        total = db.execute('SELECT COUNT(*) FROM ai_pricing' + clause, args).fetchone()[0]
        items = [dict(r) for r in db.execute('SELECT * FROM ai_pricing' + clause + ' ORDER BY service_id, model LIMIT ? OFFSET ?', (*args, size, offset))]
    return {'items': items, 'total': total, 'limit': size, 'offset': offset, 'currency': 'USD',
            'unit': 'per_million_tokens', 'catalog': pricing_catalog.status()}


def save_pricing(actor, payload, price_id=None):
    if not isinstance(payload, dict) or payload.get('currency', 'USD') != 'USD':
        raise admin.AdminError(400, 'Expected USD pricing object')
    with store.connect() as db:
        db.execute('BEGIN IMMEDIATE')
        old = db.execute('SELECT * FROM ai_pricing WHERE id=?', (price_id,)).fetchone() if price_id else None
        if price_id and old is None:
            raise admin.AdminError(404, 'Pricing not found')
        values = dict(old or {})
        values.update(payload)
        service_id = admin._text(values.get('service_id'), 'service_id', 160)
        model = admin._text(values.get('model'), 'model', 160)
        rates = [_decimal(values.get(k), k) for k in ('input_usd_per_million', 'output_usd_per_million')]
        price_id = price_id or str(uuid.uuid4())
        try:
            db.execute('INSERT INTO ai_pricing VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET service_id=excluded.service_id, model=excluded.model, input_usd_per_million=excluded.input_usd_per_million, output_usd_per_million=excluded.output_usd_per_million, updated_at=excluded.updated_at',
                       (price_id, service_id, model, *rates, store._now()))
        except sqlite3.IntegrityError:
            raise admin.AdminError(409, 'Exact service/model pricing already exists') from None
        admin._audit(db, actor, 'pricing.save', price_id)
        return dict(db.execute('SELECT * FROM ai_pricing WHERE id=?', (price_id,)).fetchone())


def delete_pricing(actor, price_id):
    with store.connect() as db:
        if not db.execute('DELETE FROM ai_pricing WHERE id=?', (price_id,)).rowcount:
            raise admin.AdminError(404, 'Pricing not found')
        admin._audit(db, actor, 'pricing.delete', price_id)
    return {'deleted': True}


def get_budgets():
    with store.connect() as db:
        row = db.execute('SELECT payload FROM ai_cost_settings WHERE id=1').fetchone()
    return json.loads(row[0]) if row else {'currency': 'USD', 'global_usd': None, 'per_owner_usd': {}, 'warn_percent': '80', 'enforcement': 'warn_only'}


def save_budgets(actor, payload):
    if (not isinstance(payload, dict) or not isinstance(payload.get('per_owner_usd', {}), dict)
            or payload.get('currency', 'USD') != 'USD' or payload.get('enforcement', 'warn_only') != 'warn_only'):
        raise admin.AdminError(400, 'Expected USD warn-only budget object')
    owners = payload.get('per_owner_usd', {})
    if len(owners) > 10000:
        raise admin.AdminError(400, 'Too many owner budgets')
    result = {'currency': 'USD', 'global_usd': None if payload.get('global_usd') is None else _decimal(payload['global_usd'], 'global_usd'),
              'per_owner_usd': {admin._text(k, 'owner', 320): _decimal(v, 'budget') for k, v in owners.items()},
              'warn_percent': _decimal(payload.get('warn_percent', '80'), 'warn_percent', Decimal(100)), 'enforcement': 'warn_only'}
    with store.connect() as db:
        db.execute('INSERT INTO ai_cost_settings VALUES (1, ?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload', (json.dumps(result),))
        admin._audit(db, actor, 'budgets.save', 'monthly')
    return result


def _coverage(known, unknown, pending, micro):
    return {'known': known, 'unknown': unknown, 'pending': pending, 'requests': known + unknown + pending,
            'estimated_usd': _usd(micro), 'estimate_complete': unknown == 0 and pending == 0}


def _warning(coverage, budget, percent):
    if budget is None:
        return {'budget_usd': None, 'threshold_usd': None, 'reached': False, 'exceeded': False,
                'enforcement': 'warn_only', 'coverage_incomplete': not coverage['estimate_complete']}
    with localcontext() as ctx:
        ctx.prec = 80
        threshold = Decimal(budget) * Decimal(percent) / 100
        reached = Decimal(coverage['estimated_usd']) >= threshold
    return {'budget_usd': budget, 'threshold_usd': format(threshold, 'f'), 'reached': reached,
            'exceeded': Decimal(coverage['estimated_usd']) >= Decimal(budget), 'enforcement': 'warn_only',
            'coverage_incomplete': not coverage['estimate_complete']}


def report(filters=None):
    month = _month((filters or {}).get('month'))
    budgets = get_budgets()
    with store.connect() as db:
        rows = db.execute('SELECT * FROM ai_cost_monthly WHERE month=? ORDER BY owner', (month,)).fetchall()
    owners, totals = [], [0, 0, 0, 0]
    by_owner = {r['owner']: r for r in rows}
    for owner in sorted(set(by_owner) | set(budgets['per_owner_usd'])):
        row = by_owner.get(owner)
        values = [row['known'], row['unknown'], row['pending'], int(row['cost_micro'])] if row else [0, 0, 0, 0]
        totals = [a + b for a, b in zip(totals, values)]
        coverage = _coverage(*values)
        owners.append({'owner': owner, **coverage, 'budget': _warning(coverage, budgets['per_owner_usd'].get(owner), budgets['warn_percent'])})
    total = _coverage(*totals)
    total['budget'] = _warning(total, budgets['global_usd'], budgets['warn_percent'])
    return {'month': month, 'currency': 'USD', 'source': 'estimate_not_provider_bill', 'rounding': 'half_up_per_request_microdollar',
            'totals': total, 'owners': owners, 'budgets': budgets, 'coverage': 'Durable since cost schema installation; retained pre-install usage has unknown pricing. Earlier pruned usage is not recoverable.'}


def budget_alerts():
    result = report()
    alerts = []
    for scope, owner, coverage in [('global', None, result['totals'])] + [('owner', r['owner'], r) for r in result['owners']]:
        if coverage['budget']['reached']:
            alerts.append({'key': f'ai-budget:{result["month"]}:{scope}:{owner or "site"}', 'title': 'AI budget warning',
                           'message': 'Estimated AI spending reached the configured monthly warning threshold; inference remains enabled.',
                           'severity': 'warning', 'metadata': {'month': result['month'], 'scope': scope, 'owner': owner,
                           'estimated_usd': coverage['estimated_usd'], **coverage['budget']}})
    return alerts
