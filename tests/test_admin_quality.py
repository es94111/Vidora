"""Retained telemetry quality metrics and explicit exclusion accounting."""
from unittest import mock

from vidora import quality
from .test_admin import AdminStoreTestCase


class QualityTests(AdminStoreTestCase):
    def test_weighted_success_rate_nearest_rank_and_invalid_latency(self):
        for duration in range(1, 21):
            self.seed_usage(status='success' if duration <= 15 else 'error', duration_ms=duration)
        for duration in ('', -1, 'bad', 1.5):
            self.seed_usage(status='error', duration_ms=duration)
        self.seed_usage(status='running', duration_ms=999)
        self.seed_usage(status='blocked', duration_ms=999)
        result = quality.report()
        item = result['items'][0]
        self.assertEqual(item['completed_attempts'], 24)
        self.assertEqual((item['successes'], item['failures'], item['success_rate']), (15, 9, 15 / 24))
        self.assertEqual((item['average_ms'], item['p95_ms'], item['latency_samples']), (10.5, 19, 20))
        self.assertEqual(result['excluded'], {'running': 1, 'blocked': 1, 'other_status': 0, 'invalid_duration': 4})

    def test_missing_latency_is_null_not_zero(self):
        self.seed_usage(duration_ms='')
        item = quality.report()['items'][0]
        self.assertIsNone(item['average_ms'])
        self.assertIsNone(item['p95_ms'])
        self.assertEqual(item['success_rate'], 1)

    def test_no_completed_observations_has_no_fabricated_rates(self):
        self.seed_usage(status='blocked')
        self.assertEqual(quality.report()['items'], [])

    def test_exclusive_dates_exact_filters_deleted_service_history(self):
        self.seed_usage(service_id='deleted-service', model='one', created_at='2026-01-01T00:00:00+00:00')
        self.seed_usage(service_id='deleted-service', model='two', created_at='2026-01-02T00:00:00+00:00')
        self.seed_usage(service_id='deleted-service', model='one', created_at='2026-01-03T00:00:00+00:00')
        result = quality.report({'start': '2026-01-01', 'end': '2026-01-03', 'service_id': 'deleted-service', 'model': 'one', 'kind': 'chat'})
        self.assertEqual(result['matched_records'], 1)
        self.assertEqual(result['items'][0]['service_id'], 'deleted-service')
        for filters in ({'start': '2026-01-1'}, {'start': '2026-01-01', 'end': '2026-05-01'},
                        {'start': '2026-01-01', 'end': '2026-01-01'}, {'kind': 'unknown'}, {'end': True}):
            self.assert_admin_error(400, quality.report, filters)

    def test_sampling_and_group_limits_are_disclosed(self):
        self.seed_usage(model='one', created_at='2026-01-01T00:00:00+00:00')
        self.seed_usage(model='two', created_at='2026-01-02T00:00:00+00:00')
        self.seed_usage(model='three', created_at='2026-01-03T00:00:00+00:00')
        with mock.patch.object(quality, 'MAX_RECORDS', 2), mock.patch.object(quality, 'MAX_GROUPS', 1):
            result = quality.report({'start': '2026-01-01', 'end': '2026-01-04'})
        self.assertTrue(result['sampled'])
        self.assertEqual(result['sampled_records'], 2)
        self.assertEqual(result['omitted_completed_attempts'], 1)
        self.assertEqual(result['items'][0]['model'], 'three')
        self.assertTrue(result['oldest_retained_at'].startswith('2026-01-01'))
