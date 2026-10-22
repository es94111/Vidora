"""Upstream model prices are a normalized fallback behind manual overrides."""
import os
from unittest import mock

from vidora import admin, costs, pricing_catalog, store, usage

from .test_admin import ADMIN, OWNER, AdminApiTestCase, AdminStoreTestCase
from .test_admin_usage import PROVIDER

HEADER = '模型名稱,部署類型,單位,輸入價格(美金),快取輸入價格(美金),輸出價格(美金),批次 API 價格(美金)'
ROWS = (
    'GPT-5.4,Global,1M Tokens,2.50,0.25,15.00,1.25/0.10/7.50',
    'gpt-5.4,Cursor,1M Tokens,2.50,0.25,15.00,2.00/0.10/10.00',
    'Gemini 3.1 Pro (Low) (<200k),Google AI,1M Tokens,2.00,0.20,12.00,N/A',
    'Gemini 3.1 Pro (Low) (>200k),Google AI,1M Tokens,4.00,0.40,18.00,N/A',
    'Claude Opus 4.6 (Thinking) (<200k),Global,1M Tokens,5.00,0.50,25.00,N/A',
    'Claude Opus 4.6,Global,1M Tokens,5.00,0.50,25.00,N/A',
    'GLM 5.2 (Cloud),Global,1M Tokens,0.9086,0.10,3.20,N/A',
    'GLM 5.2,Global,1M Tokens,1.12,0.10,4.10,N/A',
)


def catalog_csv(*rows):
    return '\n'.join((HEADER,) + rows) + '\n'


class PricingCatalogTests(AdminStoreTestCase):
    def setUp(self):
        super().setUp()
        patcher = mock.patch.object(pricing_catalog, 'MIN_ROWS', 1)
        patcher.start()
        self.addCleanup(patcher.stop)
        with store.connect() as db:
            costs.install_schema(db)

    def sync(self, text, etag=None, not_modified=False):
        with mock.patch.object(pricing_catalog, 'fetch',
                               return_value=(text, etag, None, not_modified)):
            return pricing_catalog.sync(force=True)

    def infer(self, model='gpt-5.4', tokens=None):
        provider = dict(PROVIDER, model=model)
        with usage.context(OWNER):
            return usage.call(provider, 'chat', lambda: {'usage': tokens} if tokens is not None else {})

    def test_display_names_and_api_ids_share_a_key(self):
        self.assertEqual(pricing_catalog.model_key('GPT-5.4'), 'gpt-5-4')
        self.assertEqual(pricing_catalog.model_key('gpt-5.4'), 'gpt-5-4')
        self.assertEqual(pricing_catalog.model_key('Gemini 3.1 Pro (Low) (>200k)'), 'gemini-3-1-pro')
        self.assertEqual(pricing_catalog.model_key('Claude Opus 4.6 (Thinking)'), 'claude-opus-4-6')
        self.assertEqual(pricing_catalog.model_key('GLM 5.2 (Cloud)'), 'glm-5-2-cloud')
        self.assertNotEqual(pricing_catalog.model_key('GLM 5.2 (Cloud)'), pricing_catalog.model_key('GLM 5.2'))
        self.assertEqual(pricing_catalog.model_key(''), '')
        self.assertEqual(pricing_catalog.model_key(None), '')

    def test_parse_chooses_base_context_and_global_deployment(self):
        rows = {row['model_key']: row for row in pricing_catalog.parse(catalog_csv(*ROWS))}
        self.assertEqual(rows['gpt-5-4']['deployment'], 'Global')
        self.assertEqual(rows['gpt-5-4']['batch_usd_per_million'], '1.25/0.10/7.50')
        self.assertEqual(rows['gpt-5-4']['input_usd_per_million'], '2.500000')
        self.assertEqual(rows['gemini-3-1-pro']['input_usd_per_million'], '2.000000')
        self.assertEqual(rows['claude-opus-4-6']['model'], 'Claude Opus 4.6')
        self.assertEqual(rows['claude-opus-4-6']['cached_input_usd_per_million'], '0.500000')
        self.assertEqual(rows['glm-5-2-cloud']['input_usd_per_million'], '0.908600')
        self.assertEqual(rows['glm-5-2']['input_usd_per_million'], '1.120000')
        self.assertEqual(len(rows), 5)

    def test_sync_installs_rows_and_updates_changed_prices(self):
        first = self.sync(catalog_csv(*ROWS), etag='"one"')
        self.assertEqual((first['status'], first['row_count'], first['added']), ('updated', 5, 5))
        status = pricing_catalog.status()
        self.assertEqual((status['status'], status['row_count']), ('current', 5))
        self.assertEqual(status['source_url'], pricing_catalog.DEFAULT_SOURCE_URL)

        changed = tuple(row.replace('GPT-5.4,Global,1M Tokens,2.50', 'GPT-5.4,Global,1M Tokens,3.00')
                        if row.startswith('GPT-5.4') else row for row in ROWS)
        second = self.sync(catalog_csv(*changed), etag='"two"')
        self.assertEqual((second['status'], second['added'], second['updated'], second['removed']),
                         ('updated', 0, 1, 0))
        with store.connect() as db:
            price = pricing_catalog.lookup(db, 'gpt-5.4')
        self.assertEqual((price['input_usd_per_million'], price['output_usd_per_million']),
                         ('3.000000', '15.000000'))
        self.assertEqual(pricing_catalog.list_catalog({'q': 'gpt-5.4'})['total'], 1)
        self.assertEqual(pricing_catalog.list_catalog({'q': '%'})['total'], 0)

    def test_manual_price_wins_and_catalog_is_the_fallback(self):
        self.sync(catalog_csv(*ROWS))
        self.infer(tokens={'input_tokens': 1000000, 'output_tokens': 1000000})
        self.assertEqual(costs.report()['totals']['estimated_usd'], '17.500000')

        costs.save_pricing(ADMIN, {
            'service_id': PROVIDER['service_id'], 'model': 'gpt-5.4',
            'input_usd_per_million': '0', 'output_usd_per_million': '0',
        })
        self.infer(tokens={'input_tokens': 1000000, 'output_tokens': 1000000})
        self.assertEqual(costs.report()['totals']['estimated_usd'], '17.500000')
        self.assertTrue(costs.report()['totals']['estimate_complete'])
        self.assertEqual(costs.report()['totals']['known'], 2)

    def test_snapshot_keeps_the_rate_used_at_reservation(self):
        self.sync(catalog_csv(*ROWS))

        def response():
            pricing_catalog._replace(
                pricing_catalog.DEFAULT_SOURCE_URL,
                pricing_catalog.parse(catalog_csv(*ROWS[:1])),
                '2099-01-01T00:00:00+00:00', '"later"', None,
            )
            return {'usage': {'input_tokens': 1000000, 'output_tokens': 1000000}}

        with usage.context(OWNER):
            usage.call(dict(PROVIDER, model='gpt-5.4'), 'chat', response)
        self.assertEqual(costs.report()['totals']['estimated_usd'], '17.500000')

    def test_catalog_sync_estimates_requests_recorded_without_a_price(self):
        self.infer(tokens={'input_tokens': 1000000, 'output_tokens': 1000000})
        self.assertEqual(costs.report()['totals']['unknown'], 1)
        self.assertEqual(costs.report()['unpriced'], [{'service_id': PROVIDER['service_id'], 'model': 'gpt-5.4', 'requests': 1}])

        first = self.sync(catalog_csv(*ROWS))
        self.assertEqual(first['backfilled'], 1)
        self.assertEqual(costs.report()['totals']['estimated_usd'], '17.500000')
        self.assertEqual(costs.report()['unpriced'], [])

        again = self.sync(catalog_csv(*ROWS))
        self.assertEqual((again['status'], again['backfilled']), ('unchanged', 0))
        self.assertEqual(costs.report()['totals']['estimated_usd'], '17.500000')

    def test_provider_effort_suffix_uses_the_base_catalog_price(self):
        self.infer(model='gemini-3.8-flash-high', tokens={'input_tokens': 1000000, 'output_tokens': 1000000})
        self.assertEqual(costs.report()['totals']['unknown'], 1)

        self.sync(catalog_csv('Gemini 3.8 Flash (High),Google AI,1M Tokens,1.50,0.15,7.50,N/A', *ROWS))
        self.assertEqual(costs.report()['totals']['estimated_usd'], '9.000000')
        self.assertTrue(costs.report()['totals']['estimate_complete'])
        self.assertEqual(costs.report()['unpriced'], [])

    def test_exact_model_row_wins_over_its_base_model(self):
        self.sync(catalog_csv('Gemini 3.8 Flash (High),Google AI,1M Tokens,1.50,0.15,7.50,N/A',
                              'Gemini 3.8 Flash High,Google AI,1M Tokens,9.00,0.90,90.00,N/A', *ROWS))
        self.infer(model='gemini-3.8-flash-high', tokens={'input_tokens': 1000000, 'output_tokens': 1000000})
        self.assertEqual(costs.report()['totals']['estimated_usd'], '99.000000')

    def test_failed_sync_keeps_previous_catalog_and_backs_off(self):
        self.sync(catalog_csv(*ROWS))
        with mock.patch.object(pricing_catalog, 'fetch',
                               side_effect=admin.AdminError(502, '無法連線價格來源，請確認網路後重試。')):
            with self.assertRaises(admin.AdminError) as caught:
                pricing_catalog.sync(force=True)
        self.assertEqual(caught.exception.status, 502)
        status = pricing_catalog.status()
        self.assertEqual((status['status'], status['row_count']), ('error', 5))
        self.assertIn('無法連線', status['error'])
        with store.connect() as db:
            self.assertIsNotNone(pricing_catalog.lookup(db, 'gpt-5.4'))
        with mock.patch.object(pricing_catalog, 'fetch') as fetch:
            self.assertEqual(pricing_catalog.sync(force=False)['status'], 'skipped')
            fetch.assert_not_called()
        with store.connect() as db:
            db.execute("UPDATE ai_pricing_catalog_state SET checked_at=? WHERE id=1",
                       ('2000-01-01T00:00:00+00:00',))
        with mock.patch.object(pricing_catalog, 'fetch',
                               return_value=(None, '"one"', None, True)):
            self.assertEqual(pricing_catalog.sync(force=False)['status'], 'not_modified')

    def test_not_modified_keeps_fetched_time(self):
        first = self.sync(catalog_csv(*ROWS), etag='"one"')
        second = self.sync(None, etag='"one"', not_modified=True)
        self.assertEqual((second['status'], second['row_count']), ('not_modified', 5))
        self.assertEqual(second['fetched_at'], first['fetched_at'])
        self.assertEqual(pricing_catalog.status()['fetched_at'], first['fetched_at'])
        self.assertFalse(pricing_catalog.status()['stale'])
        with mock.patch.object(pricing_catalog, 'fetch') as fetch:
            self.assertEqual(pricing_catalog.sync(force=False)['status'], 'skipped')
            fetch.assert_not_called()

    def test_invalid_files_are_rejected_without_replacing_the_catalog(self):
        self.sync(catalog_csv(*ROWS))
        for text in (
            '模型名稱,部署類型\nGPT-5.4,Global\n',
            catalog_csv('GPT-5.4,Global,1K Tokens,2.50,0.25,15.00,N/A'),
            catalog_csv('GPT-5.4,Global,1M Tokens,N/A,0.25,15.00,N/A'),
        ):
            with self.subTest(text=text[:40]):
                with mock.patch.object(pricing_catalog, 'fetch', return_value=(text, None, None, False)):
                    with self.assertRaises(admin.AdminError):
                        pricing_catalog.sync(force=True)
                self.assertEqual(pricing_catalog.status()['row_count'], 5)

    def test_minimum_row_count_guards_against_truncated_files(self):
        with mock.patch.object(pricing_catalog, 'MIN_ROWS', 20):
            with mock.patch.object(pricing_catalog, 'fetch',
                                   return_value=(catalog_csv(ROWS[0]), None, None, False)):
                with self.assertRaises(admin.AdminError):
                    pricing_catalog.sync(force=True)
        self.assertEqual(pricing_catalog.status()['row_count'], 0)

    def test_auto_sync_can_be_disabled_and_rejects_unsafe_urls(self):
        with mock.patch.dict(os.environ, {'VIDORA_PRICING_SYNC_HOURS': '0'}):
            self.assertEqual(pricing_catalog.sync_hours(), 0)
            self.sync(catalog_csv(*ROWS))
            with mock.patch.object(pricing_catalog, 'fetch') as fetch:
                self.assertEqual(pricing_catalog.sync(force=False)['status'], 'skipped')
                fetch.assert_not_called()
        with mock.patch.dict(os.environ, {'VIDORA_PRICING_URL': 'file:///etc/passwd'}):
            with self.assertRaises(admin.AdminError):
                pricing_catalog.sync(force=True)
        with mock.patch.dict(os.environ, {'VIDORA_PRICING_URL': 'https://user:pass@example.com/pricing.csv'}):
            with self.assertRaises(admin.AdminError):
                pricing_catalog.sync(force=True)


class PricingCatalogApiTests(AdminApiTestCase):
    def test_catalog_endpoints_use_pricing_capabilities(self):
        status, body = self.api('GET', '/api/admin/pricing/catalog', email=ADMIN)
        self.assertEqual(status, 200, body)
        self.assertEqual((body['total'], body['items']), (0, []))
        status, body = self.api('GET', '/api/admin/pricing/catalog', email=OWNER)
        self.assertEqual(status, 403, body)

        status, body = self.api('POST', '/api/admin/pricing/sync', {}, email=OWNER)
        self.assertEqual(status, 403, body)
        with mock.patch.object(pricing_catalog, 'MIN_ROWS', 1), \
                mock.patch.object(pricing_catalog, 'fetch',
                                  return_value=(catalog_csv(*ROWS), '"etag"', None, False)):
            status, body = self.api('POST', '/api/admin/pricing/sync', {}, email=ADMIN)
        self.assertEqual(status, 200, body)
        self.assertEqual((body['sync']['status'], body['sync']['row_count']), ('updated', 5))
        status, body = self.api('GET', '/api/admin/pricing', email=ADMIN)
        self.assertEqual(status, 200, body)
        self.assertEqual(body['catalog']['row_count'], 5)
        audit = self.db_rows("SELECT action, target FROM admin_audit WHERE action='pricing.sync'")
        self.assertEqual(audit, [{'action': 'pricing.sync', 'target': 'catalog'}])

    def test_sync_failure_is_reported_without_clearing_prices(self):
        with mock.patch.object(pricing_catalog, 'fetch',
                               side_effect=admin.AdminError(502, '無法連線價格來源，請確認網路後重試。')):
            status, body = self.api('POST', '/api/admin/pricing/sync', {}, email=ADMIN)
        self.assertEqual(status, 502, body)
        self.assertIn('無法連線', body['error'])
        status, body = self.api('GET', '/api/admin/pricing', email=ADMIN)
        self.assertEqual(status, 200)
        self.assertEqual(body['catalog']['status'], 'error')
