"""Upstream model prices are a normalized fallback behind manual overrides."""
import json
import os
from unittest import mock

from vidora import admin, costs, pricing_catalog, store, usage

from .test_admin import ADMIN, OWNER, AdminApiTestCase, AdminStoreTestCase
from .test_admin_usage import PROVIDER


def model(model_id, name, input_price, output_price, cached=None, **extra):
    cost = {"input": input_price, "output": output_price}
    if cached is not None:
        cost["cache_read"] = cached
    cost.update(extra)
    return {"id": model_id, "name": name, "cost": cost}


def provider(provider_id, name, models):
    return {
        "id": provider_id,
        "name": name,
        "models": {entry["id"]: entry for entry in models},
    }


def catalog_json(*providers, wrapper=False):
    entries = {entry["id"]: entry for entry in providers}
    payload = {"providers": entries} if wrapper else entries
    return json.dumps(payload)


MODELS = (
    provider("openai", "OpenAI", [
        model("gpt-5.4", "GPT-5.4", 2.5, 15, 0.25,
              tiers=[{"input": 5, "output": 22.5, "tier": {"type": "context", "size": 272000}}],
              context_over_200k={"input": 5, "output": 22.5}),
    ]),
    provider("azure", "Azure", [model("gpt-5.4", "GPT-5.4", 3, 18, 0.3)]),
    provider("google", "Google", [
        model("gemini-3.1-pro", "Gemini 3.1 Pro (Low) (<200k)", 2, 12, 0.2),
        {"id": "image-only", "name": "Image Only"},
    ]),
    provider("anthropic", "Anthropic", [
        model("claude-opus-4-6", "Claude Opus 4.6 (Thinking)", 5, 25, 0.5),
    ]),
    provider("z-ai", "Z.ai", [
        model("glm-5.2-cloud", "GLM 5.2 (Cloud)", 0.9086, 3.2, 0.1),
        model("glm-5.2", "GLM 5.2", 1.12, 4.1, 0.1),
    ]),
)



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
        self.assertEqual(pricing_catalog.model_key('google/gemini-3.5-transcribe'), 'gemini-3-5-transcribe')
        self.assertEqual(
            pricing_catalog.model_key('accounts/fireworks/models/llama-v3p1-70b'),
            'llama-v3p1-70b',
        )
        self.assertEqual(pricing_catalog.model_key(''), '')
        self.assertEqual(pricing_catalog.model_key(None), '')

    def test_parse_uses_models_dev_prices_and_first_party_provider(self):
        rows = {row['model_key']: row for row in pricing_catalog.parse(catalog_json(*MODELS))}
        self.assertEqual(rows['gpt-5-4']['deployment'], 'OpenAI')
        self.assertIsNone(rows['gpt-5-4']['batch_usd_per_million'])
        self.assertEqual(rows['gpt-5-4']['input_usd_per_million'], '2.500000')
        self.assertEqual(rows['gpt-5-4']['cached_input_usd_per_million'], '0.250000')
        self.assertEqual(rows['gemini-3-1-pro']['input_usd_per_million'], '2.000000')
        self.assertEqual(rows['claude-opus-4-6']['model'], 'Claude Opus 4.6 (Thinking)')
        self.assertEqual(rows['claude-opus-4-6']['cached_input_usd_per_million'], '0.500000')
        self.assertEqual(rows['glm-5-2-cloud']['input_usd_per_million'], '0.908600')
        self.assertEqual(rows['glm-5-2']['input_usd_per_million'], '1.120000')
        self.assertNotIn('image-only', rows)
        self.assertEqual(len(rows), 5)

    def test_provider_prefixed_ids_use_the_bare_model_name(self):
        extra = provider('vercel', 'Vercel', [
            model('google/gemini-3.5-transcribe', 'Gemini 3.5 Transcribe', 2, 12),
            model('openai/gpt-5.4', 'GPT-5.4', 9, 90),
        ])
        rows = {row['model_key']: row for row in pricing_catalog.parse(catalog_json(*(MODELS + (extra,))))}
        self.assertEqual(rows['gemini-3-5-transcribe']['deployment'], 'Vercel')
        self.assertEqual(rows['gemini-3-5-transcribe']['input_usd_per_million'], '2.000000')
        self.assertEqual(rows['gemini-3-5-transcribe']['output_usd_per_million'], '12.000000')
        self.assertEqual(rows['gpt-5-4']['deployment'], 'OpenAI')

    def test_lookup_reads_legacy_prefixed_catalog_rows(self):
        with store.connect() as db:
            db.execute(
                "INSERT INTO ai_pricing_catalog (model_key, model, deployment, input_usd_per_million,"
                " cached_input_usd_per_million, output_usd_per_million, batch_usd_per_million, updated_at)"
                " VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
                ('google-gemini-3-5-transcribe', 'Gemini 3.5 Transcribe', 'Vercel',
                 '2.000000', None, '12.000000', None, store._now()),
            )
            db.execute(
                "INSERT INTO ai_pricing_catalog (model_key, model, deployment, input_usd_per_million,"
                " cached_input_usd_per_million, output_usd_per_million, batch_usd_per_million, updated_at)"
                " VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
                ('my-gpt-5-4', 'My GPT 5.4', 'Custom', '9.000000', None, '90.000000', None, store._now()),
            )
        with store.connect() as db:
            price = pricing_catalog.lookup(db, 'gemini-3.5-transcribe')
            namespaced = pricing_catalog.lookup(db, 'google/gemini-3.5-transcribe')
            unrelated = pricing_catalog.lookup(db, 'gpt-5.4')
        for row in (price, namespaced):
            self.assertEqual((row['input_usd_per_million'], row['output_usd_per_million']),
                             ('2.000000', '12.000000'))
        self.assertIsNone(unrelated)

    def test_prefixed_catalog_model_prices_recorded_requests_after_sync(self):
        self.infer(model='gemini-3.5-transcribe', tokens={'input_tokens': 1000000, 'output_tokens': 0})
        self.assertEqual(costs.report()['totals']['unknown'], 1)
        extra = provider('vercel', 'Vercel', [
            model('google/gemini-3.5-transcribe', 'Gemini 3.5 Transcribe', 2, 12),
        ])
        result = self.sync(catalog_json(*(MODELS + (extra,))))
        self.assertEqual(result['backfilled'], 1)
        self.assertEqual(costs.report()['totals']['estimated_usd'], '2.000000')
        self.assertEqual(costs.report()['unpriced'], [])

    def test_parse_accepts_the_catalog_wrapper_and_rounds_float_noise(self):
        rows = {row['model_key']: row for row in pricing_catalog.parse(
            catalog_json(*MODELS, wrapper=True))}
        self.assertEqual(rows['gpt-5-4']['deployment'], 'OpenAI')
        noisy = catalog_json(provider('venice', 'Venice', [
            model('kimi-k3-1-pro', 'Kimi K3.1 Pro', 0.3, 0.30000000000000004),
        ]))
        rows = pricing_catalog.parse(noisy)
        self.assertEqual(rows[0]['input_usd_per_million'], '0.300000')
        self.assertEqual(rows[0]['output_usd_per_million'], '0.300000')

    def test_sync_installs_rows_and_updates_changed_prices(self):
        first = self.sync(catalog_json(*MODELS), etag='"one"')
        self.assertEqual((first['status'], first['row_count'], first['added']), ('updated', 5, 5))
        status = pricing_catalog.status()
        self.assertEqual((status['status'], status['row_count']), ('current', 5))
        self.assertEqual(status['source_url'], pricing_catalog.DEFAULT_SOURCE_URL)

        changed = tuple(
            provider(entry['id'], entry['name'], [
                dict(model, cost=dict(model['cost'], input=3))
                if model['id'] == 'gpt-5.4' else model
                for model in entry['models'].values()
            ]) if entry['id'] == 'openai' else entry
            for entry in MODELS
        )
        second = self.sync(catalog_json(*changed), etag='"two"')
        self.assertEqual((second['status'], second['added'], second['updated'], second['removed']),
                         ('updated', 0, 1, 0))
        with store.connect() as db:
            price = pricing_catalog.lookup(db, 'gpt-5.4')
        self.assertEqual((price['input_usd_per_million'], price['output_usd_per_million']),
                         ('3.000000', '15.000000'))
        self.assertEqual(pricing_catalog.list_catalog({'q': 'gpt-5.4'})['total'], 1)
        self.assertEqual(pricing_catalog.list_catalog({'q': '%'})['total'], 0)

    def test_manual_price_wins_and_catalog_is_the_fallback(self):
        self.sync(catalog_json(*MODELS))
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
        self.sync(catalog_json(*MODELS))

        def response():
            pricing_catalog._replace(
                pricing_catalog.DEFAULT_SOURCE_URL,
                pricing_catalog.parse(catalog_json(MODELS[0])),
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

        first = self.sync(catalog_json(*MODELS))
        self.assertEqual(first['backfilled'], 1)
        self.assertEqual(costs.report()['totals']['estimated_usd'], '17.500000')
        self.assertEqual(costs.report()['unpriced'], [])

        again = self.sync(catalog_json(*MODELS))
        self.assertEqual((again['status'], again['backfilled']), ('unchanged', 0))
        self.assertEqual(costs.report()['totals']['estimated_usd'], '17.500000')

    def test_provider_effort_suffix_uses_the_base_catalog_price(self):
        self.infer(model='gemini-3.8-flash-high', tokens={'input_tokens': 1000000, 'output_tokens': 1000000})
        self.assertEqual(costs.report()['totals']['unknown'], 1)

        extra = provider('google-extra', 'Google', [
            model('gemini-3.8-flash', 'Gemini 3.8 Flash', 1.5, 7.5, 0.15),
        ])
        self.sync(catalog_json(*(MODELS + (extra,))))
        self.assertEqual(costs.report()['totals']['estimated_usd'], '9.000000')
        self.assertTrue(costs.report()['totals']['estimate_complete'])
        self.assertEqual(costs.report()['unpriced'], [])

    def test_exact_model_row_wins_over_its_base_model(self):
        extra = provider('google', 'Google', [
            model('gemini-3.8-flash', 'Gemini 3.8 Flash', 1.5, 7.5, 0.15),
            model('gemini-3.8-flash-high', 'Gemini 3.8 Flash High', 9, 90, 0.9),
        ])
        self.sync(catalog_json(*(MODELS + (extra,))))
        self.infer(model='gemini-3.8-flash-high', tokens={'input_tokens': 1000000, 'output_tokens': 1000000})
        self.assertEqual(costs.report()['totals']['estimated_usd'], '99.000000')

    def test_failed_sync_keeps_previous_catalog_and_backs_off(self):
        self.sync(catalog_json(*MODELS))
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
        first = self.sync(catalog_json(*MODELS), etag='"one"')
        second = self.sync(None, etag='"one"', not_modified=True)
        self.assertEqual((second['status'], second['row_count']), ('not_modified', 5))
        self.assertEqual(second['fetched_at'], first['fetched_at'])
        self.assertEqual(pricing_catalog.status()['fetched_at'], first['fetched_at'])
        self.assertFalse(pricing_catalog.status()['stale'])
        with mock.patch.object(pricing_catalog, 'fetch') as fetch:
            self.assertEqual(pricing_catalog.sync(force=False)['status'], 'skipped')
            fetch.assert_not_called()

    def test_invalid_files_are_rejected_without_replacing_the_catalog(self):
        self.sync(catalog_json(*MODELS))
        for text in (
            'not json',
            '{}',
            catalog_json(provider('broken', 'Broken', [
                model('broken-1', 'Broken', -1, 1),
            ])),
            catalog_json(provider('broken', 'Broken', [
                {"id": "broken-1", "name": "Broken", "cost": {"input": "n/a", "output": 1}},
            ])),
            catalog_json(provider('broken', 'Broken', [
                {"id": "broken-1", "name": "Broken", "cost": {"cache_read": 0.1}},
            ])),
        ):
            with self.subTest(text=text[:40]):
                with mock.patch.object(pricing_catalog, 'fetch', return_value=(text, None, None, False)):
                    with self.assertRaises(admin.AdminError):
                        pricing_catalog.sync(force=True)
                self.assertEqual(pricing_catalog.status()['row_count'], 5)

    def test_minimum_row_count_guards_against_truncated_files(self):
        with mock.patch.object(pricing_catalog, 'MIN_ROWS', 20):
            with mock.patch.object(pricing_catalog, 'fetch',
                                   return_value=(catalog_json(MODELS[0]), None, None, False)):
                with self.assertRaises(admin.AdminError):
                    pricing_catalog.sync(force=True)
        self.assertEqual(pricing_catalog.status()['row_count'], 0)

    def test_auto_sync_can_be_disabled_and_rejects_unsafe_urls(self):
        with mock.patch.dict(os.environ, {'VIDORA_PRICING_SYNC_HOURS': '0'}):
            self.assertEqual(pricing_catalog.sync_hours(), 0)
            self.sync(catalog_json(*MODELS))
            with mock.patch.object(pricing_catalog, 'fetch') as fetch:
                self.assertEqual(pricing_catalog.sync(force=False)['status'], 'skipped')
                fetch.assert_not_called()
        with mock.patch.dict(os.environ, {'VIDORA_PRICING_URL': 'file:///etc/passwd'}):
            with self.assertRaises(admin.AdminError):
                pricing_catalog.sync(force=True)
        with mock.patch.dict(os.environ, {'VIDORA_PRICING_URL': 'https://user:pass@example.com/api.json'}):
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
                                  return_value=(catalog_json(*MODELS), '"etag"', None, False)):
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
