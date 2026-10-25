"""Alert persistence and mocked HTTPS delivery; never contacts an external endpoint."""
import hashlib
import hmac
import json
import os
import socket
import threading
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timedelta, timezone
from types import SimpleNamespace
from unittest import mock

from vidora import admin, alerts, store
from .helpers import StoreTestCase


class AlertTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        with store.connect() as db:
            alerts.install_schema(db)
            alerts.install_schema(db)
        self.now = datetime(2026, 10, 18, 12, tzinfo=timezone.utc)
        self.budgets = SimpleNamespace(budget_alerts=mock.Mock(return_value=[]))
        patcher = mock.patch.dict('sys.modules', {'vidora.costs': self.budgets})
        patcher.start()
        self.addCleanup(patcher.stop)
        # Import machinery may retain a package attribute after other test modules import costs.
        patcher = mock.patch('vidora.costs', self.budgets, create=True)
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.dict(os.environ, {'VIDORA_ALERT_WEBHOOK_SECRET': 'signing-secret'})
        patcher.start()
        self.addCleanup(patcher.stop)

    def settings(self, **values):
        return alerts.save_settings('admin@example.com', values)

    def usage(self, status, count=1, when=None):
        with store.connect() as db:
            for _ in range(count):
                import uuid
                db.execute("INSERT INTO ai_usage(id,owner,kind,model,status,error,created_at,finished_at) VALUES (?,?,?,?,?,?,?,?)",
                           (uuid.uuid4().hex, 'owner@example.com', 'chat', 'model', status, 'private error secret',
                            (when or self.now).isoformat(), (when or self.now).isoformat()))

    def evaluate_failure(self):
        self.settings(failure_min_samples=2)
        self.usage('error', 2)
        alerts.evaluate(self.now)
        return alerts.list_alerts({'kind': 'failure'})['items'][0]

    def webhook(self):
        self.settings(webhook_enabled=True, webhook_url='https://hooks.example/private-path-secret')
        return self.evaluate_failure()

    def test_settings_defaults_atomic_validation_and_audit(self):
        settings = alerts.get_settings()
        self.assertFalse(settings['webhook_enabled'])
        self.assertTrue(settings['enabled'])
        for payload in ({'enabled': False, 'quota_percent': 101}, {'stuck_minutes': True},
                        {'failure_enabled': 1}, {'secret': 'bad'}, {'webhook_enabled': True}):
            with self.assertRaises(admin.AdminError):
                alerts.save_settings('admin', payload)
            self.assertEqual(alerts.get_settings(), settings)
        self.settings(quota_percent=90)
        with store.connect() as db:
            row = db.execute("SELECT * FROM admin_audit WHERE action='alerts.settings'").fetchone()
        self.assertEqual(row['actor'], 'admin@example.com')

    def test_failure_rate_excludes_unknown_running_blocked(self):
        self.settings(failure_min_samples=3, failure_threshold_percent=50)
        for status in ('running', 'blocked', 'unknown'):
            self.usage(status, 10)
        self.usage('success', 2)
        self.usage('error')
        alerts.evaluate(self.now)
        self.assertEqual(alerts.list_alerts({'kind': 'failure'})['total'], 0)
        self.usage('failed')
        alerts.evaluate(self.now)
        item = alerts.list_alerts({'kind': 'failure'})['items'][0]
        self.assertEqual(item['metadata'], {'samples': 4, 'failures': 2, 'percent': 50.0})
        self.assertNotIn('secret', json.dumps(item))

    def test_old_failures_outside_window(self):
        self.settings(failure_min_samples=1)
        self.usage('error', when=self.now - timedelta(days=1))
        alerts.evaluate(self.now)
        self.assertEqual(alerts.list_alerts()['total'], 0)

    def test_persistence_dedup_recovery_cooldown_and_ack(self):
        item = self.evaluate_failure()
        alerts.evaluate(self.now)
        self.assertEqual(alerts.list_alerts()['total'], 1)
        ack = alerts.acknowledge('operator', item['id'], {})
        alerts.acknowledge('operator', item['id'], {'acknowledged': True})
        self.assertEqual(ack['acknowledged_by'], 'operator')
        with store.connect() as db:
            self.assertEqual(db.execute("SELECT COUNT(*) FROM admin_audit WHERE action='alerts.acknowledge'").fetchone()[0], 1)
        alerts.evaluate(self.now + timedelta(hours=2))
        self.assertFalse(alerts.list_alerts()['items'][0]['active'])
        self.usage('error', 2, self.now + timedelta(hours=3))
        alerts.evaluate(self.now + timedelta(hours=3))
        recovered = alerts.list_alerts()['items'][0]
        self.assertEqual(recovered['id'], item['id'])
        self.assertEqual(recovered['occurrences'], 2)
        self.assertIsNone(recovered['acknowledged_at'])

    def test_rate_limit_blocks_raise_an_alert(self):
        with store.connect() as db:
            for index in range(10):
                db.execute(
                    "INSERT INTO api_rate_limit_events (id, category, actor, peer, path, outcome, created_at) "
                    "VALUES (?, 'ask', ?, '203.0.113.5', '/ask', 'blocked', ?)",
                    (f"block-{index}", f"user{index}@example.com", self.now.isoformat()),
                )
        alerts.evaluate(self.now)
        items = alerts.list_alerts()['items']
        self.assertEqual([item['kind'] for item in items], ['rate_limit'])
        self.assertEqual(items[0]['metadata'], {'blocked': 10, 'actors': 10})

    def test_ack_invalid_and_missing(self):
        with self.assertRaises(admin.AdminError) as caught:
            alerts.acknowledge('operator', 'missing', {})
        self.assertEqual(caught.exception.status, 404)
        for payload in (None, {'acknowledged': False}, {'acknowledged': 1}, {'message': 'secret'}):
            with self.assertRaises(admin.AdminError):
                alerts.acknowledge('operator', 'missing', payload)

    def test_quota_aggregates_accounts_without_disclosing_owners(self):
        with store.connect() as db:
            for email, limit, used in [('near@example.com', 10, 8), ('full@example.com', 0, 0)]:
                db.execute("INSERT INTO admin_users(email,monthly_limit,created_at,updated_at) VALUES (?,?,?,?)",
                           (email, limit, self.now.isoformat(), self.now.isoformat()))
                db.execute('INSERT INTO ai_monthly_usage VALUES (?,?,?)', (email, '2026-10', used))
        alerts.evaluate(self.now)
        item = alerts.list_alerts({'kind': 'quota'})['items'][0]
        self.assertEqual(item['metadata']['count'], 2)
        self.assertEqual(item['severity'], 'critical')
        self.assertNotIn('@', json.dumps(item))

    def test_stuck_jobs_aggregate(self):
        video = store.create_video('source')
        with store.connect() as db:
            db.execute("INSERT INTO processing_jobs(id,video_id,status,step,created_at,updated_at) VALUES (?,?,?,?,?,?)",
                       ('job', video['id'], 'running', 'private content', self.now.isoformat(),
                        (self.now - timedelta(hours=1)).isoformat()))
        alerts.evaluate(self.now)
        item = alerts.list_alerts({'kind': 'stuck'})['items'][0]
        self.assertEqual(item['metadata'], {'count': 1})
        self.assertNotIn('private content', json.dumps(item))
        with store.connect() as db:
            db.execute("UPDATE processing_jobs SET status='failed'")
        alerts.evaluate(self.now)
        self.assertFalse(alerts.list_alerts({'kind': 'stuck'})['items'][0]['active'])

    def test_unavailable_collection_diagnostic_and_recovery(self):
        with store.connect() as db:
            db.execute('ALTER TABLE ai_usage RENAME TO unavailable_usage')
        with self.assertLogs('vidora.alerts', level='WARNING'):
            alerts.evaluate(self.now)
        self.assertEqual(alerts.list_alerts({'kind': 'diagnostic'})['total'], 1)
        with store.connect() as db:
            db.execute('ALTER TABLE unavailable_usage RENAME TO ai_usage')
        alerts.evaluate(self.now)
        self.assertFalse(alerts.list_alerts({'kind': 'diagnostic'})['items'][0]['active'])

    def test_budget_contract_and_generic_failure(self):
        self.budgets.budget_alerts.return_value = [{'key': 'budget-secret-owner', 'title': 'Budget warning',
            'message': 'Estimate only', 'severity': 'warning', 'metadata': {'owner': 'private'}}]
        alerts.evaluate(self.now)
        item = alerts.list_alerts({'kind': 'budget'})['items'][0]
        self.assertNotIn('secret-owner', json.dumps(item))
        self.budgets.budget_alerts.side_effect = RuntimeError('credential-secret')
        with self.assertLogs('vidora.alerts', level='WARNING') as logs:
            alerts.evaluate(self.now)
        self.assertNotIn('credential-secret', str(logs.output))
        self.assertTrue(alerts.list_alerts({'kind': 'budget'})['items'][0]['active'])
        self.budgets.budget_alerts.side_effect = None
        self.budgets.budget_alerts.return_value = []
        alerts.evaluate(self.now)
        self.assertFalse(alerts.list_alerts({'kind': 'budget'})['items'][0]['active'])

    def test_evaluation_concurrency_is_deduplicated(self):
        self.settings(failure_min_samples=1)
        self.usage('error')
        with ThreadPoolExecutor(max_workers=4) as executor:
            list(executor.map(lambda _: alerts.evaluate(self.now), range(8)))
        self.assertEqual(alerts.list_alerts()['total'], 1)
        self.assertEqual(alerts.list_alerts()['items'][0]['occurrences'], 1)

    def test_pagination_and_filters(self):
        self.evaluate_failure()
        result = alerts.list_alerts({'limit': '1', 'offset': '0', 'active': 'true', 'acknowledged': 'false'})
        self.assertEqual((result['total'], result['limit'], result['offset']), (1, 1, 0))
        self.assertEqual(alerts.list_alerts({'page': 2, 'page_size': 1})['items'], [])
        for query in ({'page': 0}, {'page_size': 101}, {'offset': -1}, {'active': 'invalid'}):
            with self.assertRaises(admin.AdminError):
                alerts.list_alerts(query)

    def test_url_validation_and_secret_nondisclosure(self):
        for url in ('http://hooks.example', 'https://a:b@hooks.example', 'https://hooks.example/?secret=x',
                    'https://hooks.example/#secret', 'https://127.0.0.1', 'https://[::1]', 'https://10.0.0.1',
                    'https://169.254.169.254', 'https://localhost', 'https://metadata.google.internal',
                    'https://hooks.example:8443', 'https://hooks.example/\nsecret', 'https://hooks.example/?'):
            with self.subTest(url=url), self.assertRaises(admin.AdminError):
                self.settings(webhook_url=url)
        result = self.settings(webhook_url='https://hooks.example/path-secret')
        self.assertTrue(result['webhook_url_configured'])
        self.assertTrue(result['webhook_secret_ready'])
        self.assertNotIn('path-secret', json.dumps(result))
        with store.connect() as db:
            from sqlite3.dump import _iterdump
            dump = '\n'.join(_iterdump(db))
        self.assertNotIn('signing-secret', dump)
        self.assertNotIn('path-secret', dump.split('INSERT INTO "admin_audit"')[-1].split(';')[0])

    def test_signed_minimal_payload_and_delivery(self):
        item = self.webhook()
        with mock.patch.object(alerts, '_send') as send:
            self.assertEqual(alerts.deliver_due(self.now), {'delivered': 1})
            alerts.deliver_due(self.now)
        send.assert_called_once()
        url, body, headers = send.call_args.args
        self.assertEqual(set(json.loads(body)), {'id', 'kind', 'severity', 'occurred_at', 'occurrence'})
        expected = hmac.new(b'signing-secret', headers['X-Vidora-Timestamp'].encode() + b'.' + body, hashlib.sha256).hexdigest()
        self.assertEqual(headers['X-Vidora-Signature'], 'sha256=' + expected)
        self.assertNotIn('secret', body.decode())
        self.assertEqual(headers['Idempotency-Key'], item['id'] + ':1')
        self.assertEqual(alerts.list_alerts()['items'][0]['webhook_state'], 'delivered')

    def test_retry_backoff_cap_and_sanitized_error(self):
        self.webhook()
        with mock.patch.object(alerts, '_send', side_effect=RuntimeError('private-path-secret')):
            with self.assertLogs('vidora.alerts', level='WARNING') as logs:
                alerts.deliver_due(self.now)
                alerts.deliver_due(self.now + timedelta(seconds=30))
                for minutes in (1, 3, 7, 15, 31):
                    alerts.deliver_due(self.now + timedelta(minutes=minutes))
        item = alerts.list_alerts()['items'][0]
        self.assertEqual(item['attempts'], 5)
        self.assertEqual(item['webhook_state'], 'failed')
        self.assertNotIn('private-path-secret', str(logs.output) + json.dumps(item))

    def test_expired_claim_is_recovered(self):
        item = self.webhook()
        with store.connect() as db:
            db.execute("UPDATE admin_alerts SET webhook_state='sending',claim_token='dead',claim_until=? WHERE id=?",
                       ((self.now - timedelta(seconds=1)).isoformat(), item['id']))
        with mock.patch.object(alerts, '_send') as send:
            alerts.deliver_due(self.now)
        send.assert_called_once()
        self.assertEqual(alerts.list_alerts()['items'][0]['webhook_state'], 'delivered')

    def test_concurrent_delivery_claims_and_no_network_lock(self):
        self.webhook()
        entered, release = threading.Event(), threading.Event()
        def send(*args):
            entered.set()
            self.assertTrue(release.wait(5))
        with mock.patch.object(alerts, '_send', side_effect=send) as sender:
            with ThreadPoolExecutor(max_workers=2) as executor:
                first = executor.submit(alerts.deliver_due, self.now)
                self.assertTrue(entered.wait(5))
                try:
                    self.settings(stuck_minutes=40)
                    self.assertEqual(alerts.deliver_due(self.now), {'delivered': 0})
                finally:
                    release.set()
                self.assertEqual(first.result()['delivered'], 1)
        sender.assert_called_once()

    def test_cooldown_reminds_without_unbounded_rows(self):
        self.settings(failure_min_samples=1, failure_lookback_minutes=240)
        self.usage('error')
        alerts.evaluate(self.now)
        alerts.evaluate(self.now + timedelta(minutes=59))
        self.assertEqual(alerts.list_alerts()['items'][0]['occurrences'], 1)
        alerts.evaluate(self.now + timedelta(minutes=60))
        self.assertEqual(alerts.list_alerts()['total'], 1)
        self.assertEqual(alerts.list_alerts()['items'][0]['occurrences'], 2)

    def test_crash_consumes_attempt_and_resolved_alert_does_not_send(self):
        item = self.webhook()
        with store.connect() as db:
            db.execute("UPDATE admin_alerts SET webhook_state='sending',attempts=5,claim_token='dead',claim_until=? WHERE id=?",
                       ((self.now - timedelta(seconds=1)).isoformat(), item['id']))
        with mock.patch.object(alerts, '_send') as send:
            alerts.deliver_due(self.now)
        send.assert_not_called()
        self.assertEqual(alerts.list_alerts()['items'][0]['webhook_state'], 'failed')
        with store.connect() as db:
            db.execute("UPDATE admin_alerts SET webhook_state='pending',attempts=0,active=0")
        with mock.patch.object(alerts, '_send') as send:
            alerts.deliver_due(self.now)
        send.assert_not_called()

    def test_disabling_prevents_delivery(self):
        self.webhook()
        self.settings(enabled=False)
        with mock.patch.object(alerts, '_send') as send:
            alerts.evaluate(self.now)
            alerts.deliver_due(self.now)
        send.assert_not_called()
        self.assertFalse(alerts.list_alerts()['items'][0]['active'])

    def test_no_redirects_no_response_body_reads_timeout(self):
        for status in (301, 302, 307, 308, 500, 204):
            connection = mock.Mock()
            connection.getresponse.return_value.status = status
            with mock.patch.object(alerts, '_PinnedHTTPS', return_value=connection) as factory:
                if status == 204:
                    alerts._send('https://hooks.example/path-secret', b'{}', {})
                else:
                    with self.assertRaises(ValueError):
                        alerts._send('https://hooks.example/path-secret', b'{}', {})
            self.assertEqual(factory.call_args.kwargs['timeout'], 5)
            connection.request.assert_called_once()
            connection.getresponse.return_value.read.assert_not_called()
            connection.close.assert_called_once()

    def test_dns_rebinding_and_mixed_private_results_rejected(self):
        for ips in (['127.0.0.1'], ['169.254.169.254'], ['10.1.2.3'], ['::1'], ['8.8.8.8', '192.168.1.1']):
            answers = [(socket.AF_INET, socket.SOCK_STREAM, 6, '', (ip, 443)) for ip in ips]
            with mock.patch.object(alerts.socket, 'getaddrinfo', return_value=answers), mock.patch.object(alerts.socket, 'socket') as sock:
                connection = alerts._PinnedHTTPS('hooks.example', timeout=5)
                with self.assertRaises(ValueError):
                    connection.connect()
                sock.assert_not_called()

    def test_public_dns_is_pinned_and_tls_verifies_hostname(self):
        answers = [(socket.AF_INET, socket.SOCK_STREAM, 6, '', ('8.8.8.8', 443))]
        context = mock.Mock()
        with mock.patch.object(alerts.socket, 'getaddrinfo', return_value=answers), mock.patch.object(alerts.socket, 'socket') as factory:
            connection = alerts._PinnedHTTPS('hooks.example', timeout=5, context=context)
            connection.connect()
        factory.return_value.connect.assert_called_once_with(('8.8.8.8', 443))
        context.wrap_socket.assert_called_once_with(factory.return_value, server_hostname='hooks.example')
