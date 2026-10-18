"""Bounded, request-weighted quality analytics over retained request telemetry."""
import math
from datetime import date, datetime, timedelta, timezone

from . import admin, store


MAX_RECORDS = 100000
MAX_GROUPS = 500


def _date(value, label):
    if not isinstance(value, str):
        raise admin.AdminError(400, f'{label} must be YYYY-MM-DD')
    try:
        result = date.fromisoformat(value)
        if result.isoformat() != value:
            raise ValueError
        return result
    except ValueError:
        raise admin.AdminError(400, f'{label} must be YYYY-MM-DD') from None


def report(filters=None):
    """UTC start inclusive/end exclusive dates; future dates allowed, at most 93 days.

    Rates use every completed attempt, even those with missing latency. Latency
    metrics use only nonnegative integer milliseconds from completed attempts.
    Large ranges sample the newest 100000 requests, explicitly disclosed below.
    """
    filters = filters or {}
    end = _date(filters.get('end', (datetime.now(timezone.utc).date() + timedelta(days=1)).isoformat()), 'end')
    default_start = date.fromordinal(max(1, end.toordinal() - 30)).isoformat()
    start = _date(filters.get('start', default_start), 'start')
    if not 0 < (end - start).days <= 93:
        raise admin.AdminError(400, 'Date range must be 1–93 days')
    where = ['created_at >= ?', 'created_at < ?']
    args = [start.isoformat() + 'T00:00:00', end.isoformat() + 'T00:00:00']
    for key in ('service_id', 'model', 'kind'):
        if key in filters:
            value = admin._text(filters[key], key, 160)
            if key == 'kind' and value not in ('chat', 'transcription'):
                raise admin.AdminError(400, 'Invalid kind')
            where.append(key + '=?')
            args.append(value)
    clause = ' AND '.join(where)
    with store.connect() as db:
        db.execute('BEGIN')
        matched = db.execute('SELECT COUNT(*) FROM ai_usage WHERE ' + clause, args).fetchone()[0]
        rows = db.execute('SELECT service_id, service_name, model, kind, status, duration_ms FROM ai_usage WHERE ' + clause +
                          ' ORDER BY created_at DESC, id DESC LIMIT ?', (*args, MAX_RECORDS)).fetchall()
        oldest = db.execute('SELECT MIN(created_at) FROM ai_usage').fetchone()[0]
    groups = {}
    excluded = {'running': 0, 'blocked': 0, 'other_status': 0, 'invalid_duration': 0}
    omitted = 0
    for row in rows:
        status = row['status']
        if status not in ('success', 'error'):
            excluded[status if status in ('running', 'blocked') else 'other_status'] += 1
            continue
        key = tuple(row[k] for k in ('service_id', 'service_name', 'model', 'kind'))
        if key not in groups:
            if len(groups) >= MAX_GROUPS:
                omitted += 1
                continue
            groups[key] = {'successes': 0, 'failures': 0, 'durations': [], 'invalid_durations': 0}
        group = groups[key]
        group['successes' if status == 'success' else 'failures'] += 1
        duration = row['duration_ms']
        if isinstance(duration, int) and duration >= 0:
            group['durations'].append(duration)
        else:
            group['invalid_durations'] += 1
            excluded['invalid_duration'] += 1
    items = []
    for key, group in sorted(groups.items()):
        durations = sorted(group.pop('durations'))
        completed = group['successes'] + group['failures']
        items.append({**dict(zip(('service_id', 'service_name', 'model', 'kind'), key)), **group,
                      'completed_attempts': completed, 'success_rate': group['successes'] / completed if completed else None,
                      'latency_samples': len(durations), 'average_ms': sum(durations) / len(durations) if durations else None,
                      'p95_ms': durations[math.ceil(len(durations) * .95) - 1] if durations else None})
    return {'items': items, 'start': start.isoformat(), 'end': end.isoformat(), 'timezone': 'UTC',
            'matched_records': matched, 'sampled_records': len(rows), 'sample_limit': MAX_RECORDS,
            'sampled': matched > len(rows), 'group_limit': MAX_GROUPS, 'omitted_completed_attempts': omitted,
            'excluded': excluded, 'oldest_retained_at': oldest,
            'coverage': 'Retained ai_usage only; deleted telemetry is unavailable. Newest requests selected if sample limit is reached.',
            'p95_method': 'nearest_rank', 'success_rate_unit': 'fraction'}
