"""Immutable estimates, budget warnings and retention durability."""
import json
from concurrent.futures import ThreadPoolExecutor
from unittest import mock

from vidora import costs, store, usage
from .test_admin import ADMIN, OWNER, OTHER, AdminStoreTestCase
from .test_admin_usage import PROVIDER


class CostsTests(AdminStoreTestCase):
    def setUp(self):
        super().setUp()
        with store.connect() as db:
            costs.install_schema(db)

    def price(self, **values):
        payload = {'service_id': PROVIDER['service_id'], 'model': PROVIDER['model'],
                   'input_usd_per_million': '1', 'output_usd_per_million': '2'}
        payload.update(values)
        return costs.save_pricing(ADMIN, payload)

    def infer(self, tokens=None):
        with usage.context(OWNER):
            return usage.call(PROVIDER, 'chat', lambda: {'usage': tokens} if tokens is not None else {})

    def totals(self):
        return costs.report()['totals']

    def test_rounding_and_zero_and_missing_tokens(self):
        self.price(input_usd_per_million='0.5', output_usd_per_million='0')
        self.infer({'input_tokens': 1, 'output_tokens': 0})
        self.infer({'input_tokens': 0, 'output_tokens': 0})
        self.infer({'input_tokens': 1})
        self.assertEqual(self.totals()['estimated_usd'], '0.000001')
        self.assertEqual((self.totals()['known'], self.totals()['unknown']), (2, 1))

    def test_missing_pricing_even_zero_tokens_is_unknown(self):
        self.infer({'input_tokens': 0, 'output_tokens': 0})
        self.assertEqual(self.totals()['unknown'], 1)
        self.assertFalse(self.totals()['estimate_complete'])

    def test_exact_service_model_match(self):
        self.price(model='different')
        self.infer({'input_tokens': 1, 'output_tokens': 1})
        self.assertEqual(self.totals()['unknown'], 1)

    def test_snapshot_is_immutable_after_update_and_delete(self):
        price = self.price()
        def response():
            self.assertEqual(self.totals()['pending'], 1)
            costs.save_pricing(ADMIN, {'input_usd_per_million': '999'}, price['id'])
            costs.delete_pricing(ADMIN, price['id'])
            return {'usage': {'input_tokens': 1000000, 'output_tokens': 1000000}}
        with usage.context(OWNER):
            usage.call(PROVIDER, 'chat', response)
        self.assertEqual(self.totals()['estimated_usd'], '3.000000')

    def test_retention_and_concurrent_finalization(self):
        self.price()
        self.infer({'input_tokens': 1000000, 'output_tokens': 0})
        identifier = self.db_rows('SELECT id FROM ai_usage')[0]['id']
        with store.connect() as db:
            db.execute('DELETE FROM ai_usage')
        def finish(_):
            with store.connect() as db:
                db.execute('BEGIN IMMEDIATE')
                costs.finalize(db, identifier, 999999999, 999999999)
        with ThreadPoolExecutor(max_workers=4) as pool:
            list(pool.map(finish, range(12)))
        self.assertEqual(self.totals()['known'], 1)
        self.assertEqual(self.totals()['estimated_usd'], '1.000000')
        with store.connect() as db:
            costs.install_schema(db)
        self.assertEqual(self.totals()['known'], 1)

    def test_concurrent_pending_finalization(self):
        self.price()
        identifier = usage._reserve(PROVIDER, 'chat', {'owner': OWNER, 'operation': '', 'video_id': '', 'job_id': ''})
        def finish(_):
            with store.connect() as db:
                db.execute('BEGIN IMMEDIATE')
                costs.finalize(db, identifier, 1, 1)
        with ThreadPoolExecutor(max_workers=4) as pool:
            list(pool.map(finish, range(12)))
        self.assertEqual((self.totals()['known'], self.totals()['pending']), (1, 0))
        self.assertEqual(self.totals()['estimated_usd'], '0.000003')

    def test_large_values_do_not_overflow_sqlite_or_decimal_context(self):
        self.price(input_usd_per_million='1000000000', output_usd_per_million='1000000000')
        self.infer({'input_tokens': 9223372036854775807, 'output_tokens': 9223372036854775807})
        self.assertEqual(self.totals()['estimated_usd'], '18446744073709551614000.000000')

    def test_validation_is_atomic_and_audit_contains_no_payload(self):
        price = self.price()
        for value in (True, '-1', 'NaN', 'Infinity', '1e10000', '0.0000001', {}, None):
            self.assert_admin_error(400, costs.save_pricing, ADMIN, {'input_usd_per_million': value}, price['id'])
        self.assertEqual(costs.list_pricing()['items'][0]['input_usd_per_million'], '1')
        self.assert_admin_error(409, self.price)
        self.assertEqual(len(self.db_rows('SELECT * FROM admin_audit')), 1)
        self.assertNotIn('input_usd_per_million', json.dumps(self.db_rows('SELECT * FROM admin_audit')))
        for value in (True, -1, 'NaN', 'Infinity'):
            self.assert_admin_error(400, costs.save_budgets, ADMIN, {'global_usd': '1', 'per_owner_usd': {OWNER: value}})
        self.assertIsNone(costs.get_budgets()['global_usd'])

    def test_budgets_alert_only_and_unknown_coverage(self):
        self.price()
        costs.save_budgets(ADMIN, {'global_usd': '1', 'per_owner_usd': {OWNER: '1', OTHER: '2'}, 'warn_percent': '80'})
        self.infer({'input_tokens': 800000, 'output_tokens': 0})
        self.infer()
        alerts = costs.budget_alerts()
        self.assertEqual(len(alerts), 2)
        self.assertTrue(all(a['metadata']['coverage_incomplete'] for a in alerts))
        self.assertEqual(len({a['key'] for a in alerts}), 2)
        self.infer({'input_tokens': 2000000, 'output_tokens': 0})
        self.assertEqual(self.totals()['requests'], 3)
        self.assertEqual(costs.get_budgets()['enforcement'], 'warn_only')

    def test_installed_history_waits_for_a_matching_price(self):
        self.price()
        self.seed_usage(input_tokens=10, output_tokens=10)
        self.seed_usage(status='running')
        self.seed_usage(status='blocked')
        with store.connect() as db:
            costs.install_schema(db)
            costs.install_schema(db)
        self.assertEqual((self.totals()['unknown'], self.totals()['pending']), (1, 1))
        costs.reconcile()
        self.assertEqual((self.totals()['unknown'], self.totals()['pending']), (2, 0))
        self.assertEqual(self.totals()['estimated_usd'], '0.000000')

    def test_month_and_pagination_validation(self):
        self.price()
        self.assertEqual(costs.list_pricing({'limit': 1, 'offset': 1})['items'], [])
        self.assertEqual(costs.report({'month': '9999-12'})['totals']['requests'], 0)
        for value in ('2026-1', '0000-01', '2026-13', '2026-01-01', True):
            self.assert_admin_error(400, costs.report, {'month': value})
        self.assert_admin_error(400, costs.list_pricing, {'limit': True})

    def test_invalid_token_values_are_unknown_and_do_not_break_finalization(self):
        self.price()
        for value in (True, -1, 9223372036854775808, '10', 1.5):
            self.infer({'input_tokens': value, 'output_tokens': 0})
        self.assertEqual((self.totals()['unknown'], self.totals()['pending']), (5, 0))
        self.assertTrue(all(r['status'] == 'success' for r in self.db_rows('SELECT status FROM ai_usage')))

    def test_combined_cost_rounds_once_per_request(self):
        self.price(input_usd_per_million='0.3', output_usd_per_million='0.3')
        self.infer({'input_tokens': 1, 'output_tokens': 1})
        self.assertEqual(self.totals()['estimated_usd'], '0.000001')

    def test_blocked_quota_has_no_cost_and_budget_never_changes_quota(self):
        costs.save_budgets(ADMIN, {'global_usd': '0'})
        from vidora import admin
        admin.sync_users()
        admin.save_user(ADMIN, {'monthly_limit': 1}, OWNER)
        self.infer()
        self.assert_admin_error(429, self.infer)
        self.assertEqual(self.totals()['requests'], 1)
        self.assertEqual(len(costs.budget_alerts()), 1)

    def test_provider_failure_is_unknown_and_does_not_leak(self):
        self.price()
        with usage.context(OWNER), self.assertRaisesRegex(RuntimeError, 'private secret'):
            usage.call(PROVIDER, 'chat', mock.Mock(side_effect=RuntimeError('private secret')))
        self.assertEqual(self.totals()['unknown'], 1)
        self.assertNotIn('private secret', json.dumps(costs.report()))

    def test_price_added_later_estimates_the_recorded_request(self):
        self.infer({'input_tokens': 1000000, 'output_tokens': 0})
        self.assertEqual((self.totals()['unknown'], self.totals()['estimated_usd']), (1, '0.000000'))
        self.assertEqual(costs.report()['unpriced'], [{'service_id': PROVIDER['service_id'], 'model': PROVIDER['model'], 'requests': 1}])
        self.price(input_usd_per_million='1', output_usd_per_million='2')
        self.assertEqual((self.totals()['known'], self.totals()['unknown']), (1, 0))
        self.assertEqual(self.totals()['estimated_usd'], '1.000000')
        self.assertEqual(costs.report()['unpriced'], [])

    def test_catalog_price_estimates_recorded_requests_once(self):
        self.infer({'input_tokens': 1000000, 'output_tokens': 1000000})
        with store.connect() as db:
            db.execute(
                "INSERT INTO ai_pricing_catalog (model_key, model, deployment, input_usd_per_million,"
                " cached_input_usd_per_million, output_usd_per_million, batch_usd_per_million, updated_at)"
                " VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
                (PROVIDER['model'], PROVIDER['model'], 'Global', '1', '1', '2', None, store._now()),
            )
        self.assertEqual(costs.reprice_missing(), {'repriced': 1, 'estimated': 1})
        self.assertEqual(self.totals()['estimated_usd'], '3.000000')
        self.assertEqual(costs.reprice_missing(), {'repriced': 0, 'estimated': 0})
        self.assertEqual(self.totals()['estimated_usd'], '3.000000')

    def test_startup_settles_interrupted_requests_and_estimates_installed_history(self):
        self.price()
        self.seed_usage(model=PROVIDER['model'], service_id=PROVIDER['service_id'], input_tokens=1000000, output_tokens=0)
        self.seed_usage(model=PROVIDER['model'], service_id=PROVIDER['service_id'], status='running')
        with store.connect() as db:
            costs.install_schema(db)
        self.assertEqual((self.totals()['unknown'], self.totals()['pending']), (1, 1))
        store.initialize()
        self.assertEqual((self.totals()['known'], self.totals()['unknown'], self.totals()['pending']), (1, 1, 0))
        self.assertEqual(self.totals()['estimated_usd'], '1.000000')

    def test_requests_without_token_counts_stay_unknown_and_leave_the_unpriced_list(self):
        self.infer()
        self.assertEqual(self.totals()['unknown'], 1)
        self.price()
        self.assertEqual(self.totals()['unknown'], 1)
        self.assertEqual(self.totals()['estimated_usd'], '0.000000')
        self.assertEqual(costs.report()['unpriced'], [])
