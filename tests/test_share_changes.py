"""Synthetic membership journals and explicit, at-most-once SMTP notifications."""
import json
import os
import smtplib
from concurrent.futures import ThreadPoolExecutor
from unittest import mock

from vidora import database, migrations, sharing, store
from .helpers import StoreTestCase
from . import test_sharing as fixtures
from . import test_folder_sharing as folder_fixtures

OWNER = fixtures.OWNER


class ShareChangeTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, fixtures.AUTH_ENV)
        patcher.start()
        self.addCleanup(patcher.stop)
        self.first = fixtures.seed_video()
        self.second = fixtures.seed_video()
        self.folder = self.first['folder_id']
        self.first['title'] = 'Synthetic removed video'
        self.first['translated_title'] = '合成撤回影片'
        with store.connect() as db:
            db.execute('UPDATE videos SET title = ?, translated_title = ? WHERE id = ?',
                       (self.first['title'], self.first['translated_title'], self.first['id']))
        self.share = sharing.create_share(None, OWNER, {'video_ids': [self.first['id']]}, folder_id=self.folder)

    def listed(self):
        return sharing.list_shares(None, OWNER, folder_id=self.folder)[0]

    def update(self, ids, **kwargs):
        return sharing.update_folder_selection(self.folder, self.share['id'], OWNER, ids, **kwargs)

    def notify(self, ids=None, recipients=None, owner=OWNER):
        return sharing.notify_folder_changes(self.folder, self.share['id'], owner, {
            'change_ids': ids if ids is not None else [row['id'] for row in self.listed()['change_history']],
            'recipients': recipients if recipients is not None else [fixtures.RECIPIENT],
        })

    def test_v24_upgrade_preserves_membership_baseline_and_observes_later_cascades(self):
        db = database.connect(store.DATA_DIR / 'synthetic-v24.sqlite3')
        self.addCleanup(db.close)
        steps = tuple(entry for entry in migrations.MIGRATIONS if entry[0] <= 24)
        with mock.patch.object(migrations, 'MIGRATIONS', steps), mock.patch.object(migrations, 'LATEST_VERSION', 24):
            migrations.upgrade(db, store.DATA_DIR / 'synthetic-backups', OWNER)
        with db:
            db.execute("INSERT INTO folders(id, name, owner, created_at) VALUES ('f', 'Synthetic', ?, '2026-01-01')", (OWNER,))
            db.execute("INSERT INTO videos(id, title, owner, folder_id, media_key, settings_json, created_at) "
                       "VALUES ('v', 'Synthetic title', ?, 'f', 'synthetic-media', '{}', '2026-01-01')", (OWNER,))
            db.execute("INSERT INTO video_shares(id, folder_id, owner, token_hash, source_version, created_at) "
                       "VALUES ('s', 'f', ?, 'synthetic-token-hash', 0, 1)", (OWNER,))
            db.execute("INSERT INTO folder_share_videos(share_id, video_id, source_version) VALUES ('s', 'v', 0)")
        migrations.upgrade(db, store.DATA_DIR / 'synthetic-backups', OWNER)
        self.assertEqual(db.execute("SELECT shared_title FROM folder_share_videos WHERE share_id = 's'").fetchone()[0], 'Synthetic title')
        self.assertEqual(db.execute('SELECT COUNT(*) FROM share_content_changes').fetchone()[0], 0)
        with db:
            db.execute("DELETE FROM videos WHERE id = 'v'")
        self.assertEqual(db.execute("SELECT action FROM share_content_changes WHERE share_id = 's'").fetchone()[0], 'removed')
        self.assertIsNone(db.execute('PRAGMA foreign_key_check').fetchone())

    def test_set_diff_noop_order_and_atomic_invalid_selection(self):
        self.assertEqual(self.listed()['changes']['revision'], 0)
        self.update([self.first['id']])
        self.assertEqual(self.listed()['change_history'], [])
        with mock.patch.object(sharing, '_send_message') as sent:
            updated = self.update([self.second['id']])
            sent.assert_not_called()
        self.assertEqual((updated['changes']['added'], updated['changes']['removed']), (1, 1))
        self.assertEqual({(row['video_id'], row['action']) for row in updated['change_history']},
                         {(self.first['id'], 'removed'), (self.second['id'], 'added')})
        revision = updated['changes']['revision']
        self.update([self.second['id']])
        with self.assertRaises(sharing.ShareError):
            self.update([self.first['id'], 'missing'])
        self.assertEqual(self.listed()['changes']['revision'], revision)
        self.assertEqual(self.listed()['video_ids'], [self.second['id']])
        self.assertEqual(self.listed()['path'], self.share['path'])

    def test_revision_rejects_stale_edit_and_retry_cannot_reapply(self):
        self.update([], expected_revision=0)
        with self.assertRaises(sharing.ShareError) as error:
            self.update([self.first['id']], expected_revision=0)
        self.assertEqual(error.exception.status, 409)
        self.assertEqual(self.listed()['video_ids'], [])

    def test_move_undo_records_both_withdrawals_without_restoring_grants_or_sending_mail(self):
        before = store.folder_order_snapshot(self.folder, OWNER)
        source_token = fixtures.token_of(self.share)
        source_session = sharing.open_view(source_token, {}, 'source-client')['session']
        target = store.create_folder('Undo target', owner=OWNER)['id']
        with mock.patch.object(sharing, '_send_message') as sent:
            moved = store.move_videos([self.first['id']], target, OWNER, include_undo=True)
            target_share = sharing.create_share(
                None, OWNER, {'video_ids': [self.first['id']]}, folder_id=target)
            target_token = fixtures.token_of(target_share)
            target_session = sharing.open_view(target_token, {}, 'target-client')['session']
            self.assertEqual(self.listed()['changes']['removed'], 1)
            self.assertEqual(sharing.folder_view(target_token, target_session)['videos'][0]['id'],
                             self.first['id'])
            store.undo_move(moved['undo']['id'], OWNER)
            sent.assert_not_called()
        for folder, token, session in ((self.folder, source_token, source_session),
                                       (target, target_token, target_session)):
            share = sharing.list_shares(None, OWNER, folder_id=folder)[0]
            self.assertEqual((share['changes']['added'], share['changes']['removed']), (0, 1))
            self.assertEqual(share['video_ids'], [])
            self.assertEqual([row['action'] for row in share['change_history']], ['removed'])
            self.assertEqual(sharing.folder_view(token, session)['videos'], [])
            with self.assertRaises(sharing.ShareError):
                sharing.authorized_video(token, session, self.first['id'])
        restored = store.folder_order_snapshot(self.folder, OWNER)
        self.assertEqual([row['id'] for row in restored['videos']],
                         [row['id'] for row in before['videos']])
        self.assertGreater(restored['revision'], before['revision'])
        with self.assertRaises(store.LibraryConflict):
            store.reorder_folder_videos(self.folder, [self.second['id'], self.first['id']],
                                        OWNER, expected_revision=before['revision'])
        self.assertEqual(store.list_move_undos(OWNER), [])

    def test_automatic_move_source_owner_archive_and_delete_journal(self):
        target = store.create_folder('Synthetic target', owner=OWNER)['id']
        cases = [
            lambda: store.move_videos([self.first['id']], target, OWNER),
            lambda: store.replace_media(self.first['id'], 'synthetic.mp4', 'synthetic.mp4', 'video/mp4'),
            lambda: self.sql('UPDATE videos SET owner = ? WHERE id = ?', (fixtures.OTHER, self.first['id'])),
            lambda: store.update_folder(self.folder, {'archived': True}, OWNER),
            lambda: store.delete_video(self.first['id'], owner=OWNER),
        ]
        # Each independent operation uses a fresh selected video/share in the same synthetic store.
        for operation in cases:
            with self.subTest(operation=operation):
                operation()
                row = self.listed()
                self.assertEqual(row['changes']['removed'], 1)
                self.assertEqual(row['change_history'][0]['video_id'], self.first['id'])
                self.assertEqual(row['change_history'][0]['title'], self.first['translated_title'] or self.first['title'])
                self.assertEqual(row['video_ids'], [])
                self.sql('UPDATE folders SET archived = 0 WHERE id = ?', (self.folder,))
                self.first = fixtures.seed_video()
                self.share = sharing.create_share(None, OWNER, {'video_ids': [self.first['id']]}, folder_id=self.folder)

    def sql(self, statement, values):
        with store.connect() as db:
            db.execute(statement, values)

    def test_guest_summary_has_only_counts_and_time(self):
        token = fixtures.token_of(self.share)
        session = sharing.open_view(token, {}, 'synthetic-client')['session']
        self.update([self.second['id']])
        result = sharing.folder_view(token, session)
        self.assertEqual((result['changes']['added'], result['changes']['removed']), (1, 1))
        self.assertEqual(set(result['changes']), {'revision', 'added', 'removed', 'changed_at'})
        self.assertNotIn(self.first['id'], json.dumps(result))
        self.assertNotIn(self.first['title'], json.dumps(result))
        self.assertNotIn(self.first['translated_title'], json.dumps(result, ensure_ascii=False))
        with self.assertRaises(sharing.ShareError):
            sharing.authorized_video(token, session, self.first['id'])

    def test_explicit_recipients_deduplication_and_private_mail(self):
        self.update([self.second['id']])
        with mock.patch.object(sharing, '_send_message') as sent:
            first = self.notify(recipients=[fixtures.RECIPIENT.upper(), fixtures.RECIPIENT])
            second = self.notify()
        self.assertEqual(sent.call_count, 1)
        self.assertEqual(first, second)
        self.assertTrue(all(row['status'] == 'sent' for row in first['deliveries']))
        mail = sent.call_args.args[0]
        text = mail.get_content()
        self.assertIn('新增 1 部、移除 1 部', text)
        for secret in (self.first['title'], self.first['id'], fixtures.token_of(self.share), 'password_hash', 'OTP'):
            self.assertNotIn(secret, text)
        self.assertEqual(mail['To'], fixtures.RECIPIENT)
        self.assertEqual(len(self.listed()['change_history'][0]['deliveries']), 1)

    def test_failed_smtp_is_persistent_unknown_not_content_failure_or_resend(self):
        self.update([])
        with mock.patch.object(sharing, '_send_message', side_effect=smtplib.SMTPException('synthetic internal secret')) as sent:
            result = self.notify()
            retried = self.notify()
        self.assertEqual(sent.call_count, 1)
        self.assertEqual(result, retried)
        self.assertEqual(result['deliveries'][0]['status'], 'unknown')
        self.assertTrue(result['content_saved'])
        self.assertEqual(self.listed()['video_ids'], [])
        self.assertNotIn('synthetic internal secret', json.dumps(result))

    def test_partial_recipients_and_overlapping_events_do_not_repeat(self):
        self.update([])
        first_id = self.listed()['change_history'][0]['id']
        with mock.patch.object(sharing, '_send_message', side_effect=[None, OSError('synthetic')]) as sent:
            result = self.notify(recipients=['a@example.test', 'b@example.test'])
        self.assertEqual(sent.call_count, 2)
        self.assertEqual({row['status'] for row in result['deliveries']}, {'sent', 'unknown'})
        self.update([self.second['id']])
        with mock.patch.object(sharing, '_send_message') as sent:
            result = self.notify(recipients=['a@example.test'])
        self.assertEqual(sent.call_count, 1)
        self.assertIn('新增 1 部、移除 0 部', sent.call_args.args[0].get_content())
        self.assertTrue(any(row['change_id'] == first_id for row in result['deliveries']))

    def test_invalid_payload_cross_owner_cross_share_and_missing_smtp_are_atomic(self):
        self.update([])
        for ids, recipients in [([], [fixtures.RECIPIENT]), ([True], [fixtures.RECIPIENT]),
                                ([999999], [fixtures.RECIPIENT]), (None, []), (None, ['bad\n@example.test'])]:
            with self.assertRaises(sharing.ShareError):
                self.notify(ids, recipients)
        with self.assertRaises(sharing.ShareError):
            self.notify(owner=fixtures.OTHER)
        with mock.patch.object(sharing, '_smtp_config', side_effect=ValueError('synthetic')):
            with self.assertRaises(sharing.ShareError) as error:
                self.notify()
        self.assertEqual(error.exception.status, 503)
        self.assertEqual(self.listed()['change_history'][0]['deliveries'], [])
        self.assertEqual(self.listed()['video_ids'], [])
        change_id = self.listed()['change_history'][0]['id']
        other = sharing.create_share(None, OWNER, {'video_ids': []}, folder_id=self.folder)
        with self.assertRaises(sharing.ShareError):
            sharing.notify_folder_changes(self.folder, other['id'], OWNER, {
                'change_ids': [change_id], 'recipients': [fixtures.RECIPIENT]})

    def test_retention_preserves_totals_revision_and_rejects_pruned_ids(self):
        self.update([])
        first_id = self.listed()['change_history'][0]['id']
        with mock.patch.object(sharing, '_send_message'):
            self.notify()
        with store.connect() as db:
            db.executemany("INSERT INTO share_content_changes(share_id, video_id, title, action) VALUES (?, ?, ?, 'added')",
                           [(self.share['id'], 'synthetic-id', 'Synthetic retention fixture')] * 1001)
            self.assertEqual(db.execute('SELECT COUNT(*) FROM share_content_changes WHERE share_id = ?', (self.share['id'],)).fetchone()[0], 1000)
            self.assertEqual(db.execute('SELECT COUNT(*) FROM share_change_deliveries WHERE change_id = ?', (first_id,)).fetchone()[0], 0)
        listed = self.listed()
        self.assertEqual((listed['changes']['added'], listed['changes']['removed']), (1001, 1))
        self.assertEqual(len(listed['change_history']), 1000)
        self.assertGreater(listed['changes']['revision'], first_id)
        with mock.patch.object(sharing, '_send_message') as sent:
            with self.assertRaises(sharing.ShareError):
                self.notify([first_id])
            sent.assert_not_called()

    def test_recipient_cap_is_lifetime_per_retained_event(self):
        self.update([])
        ids = [self.listed()['change_history'][0]['id']]
        with mock.patch.object(sharing, '_send_message') as sent:
            self.notify(ids, [f'synthetic-{number}@example.test' for number in range(20)])
            self.assertEqual(sent.call_count, 20)
            with self.assertRaises(sharing.ShareError):
                self.notify(ids, ['extra@example.test'])
            self.assertEqual(sent.call_count, 20)

    def test_share_and_folder_deletion_cascade_without_journal_fk_failure(self):
        self.update([])
        with mock.patch.object(sharing, '_send_message'):
            self.notify()
        self.sql('DELETE FROM video_shares WHERE id = ?', (self.share['id'],))
        with store.connect() as db:
            self.assertEqual(db.execute('SELECT COUNT(*) FROM share_content_changes').fetchone()[0], 0)
            self.assertEqual(db.execute('SELECT COUNT(*) FROM share_change_deliveries').fetchone()[0], 0)
        selected = sharing.create_share(None, OWNER, {'video_ids': [self.second['id']]}, folder_id=self.folder)
        self.sql('DELETE FROM video_shares WHERE id = ?', (selected['id'],))
        sharing.create_share(None, OWNER, {'video_ids': [self.second['id']]}, folder_id=self.folder)
        store.update_folder(self.folder, {'archived': True}, OWNER)
        store.delete_folder(self.folder, owner=OWNER)
        with store.connect() as db:
            self.assertIsNone(db.execute('PRAGMA foreign_key_check').fetchone())

    def test_concurrent_duplicate_requests_send_once(self):
        self.update([])
        ids = [self.listed()['change_history'][0]['id']]
        with mock.patch.object(sharing, '_send_message') as sent:
            with ThreadPoolExecutor(max_workers=2) as pool:
                results = list(pool.map(lambda _: self.notify(ids), range(2)))
        self.assertEqual(sent.call_count, 1)
        self.assertEqual(len(results), 2)


class ShareChangeRoutes(folder_fixtures.FolderSharingRoutes):
    def test_explicit_notify_route_returns_delivery_failure_without_undo(self):
        created, guest_cookie = self.create_open()
        path = self.path + '/' + created['id']
        status, _, body = self.http('PUT', path, {'video_ids': [], 'expected_revision': 0}, self.cookie)
        self.assertEqual(status, 200, body)
        share = json.loads(body)['share']
        payload = {'notification': {'change_ids': [share['change_history'][0]['id']], 'recipients': [fixtures.RECIPIENT]}}
        self.assertEqual(self.http('PUT', path, payload, guest_cookie)[0], 401)
        with mock.patch.object(sharing, '_send_message', side_effect=OSError('synthetic')) as sent:
            status, _, body = self.http('PUT', path, payload, self.cookie)
            self.assertEqual(status, 200, body)
            self.assertEqual(json.loads(body)['deliveries'][0]['status'], 'unknown')
            self.assertEqual(self.http('PUT', path, payload, self.cookie)[0], 200)
        self.assertEqual(sent.call_count, 1)
        self.assertEqual(self.http('PUT', path, {**payload, 'video_ids': []}, self.cookie)[0], 400)
        self.assertEqual(sharing.list_shares(None, OWNER, folder_id=self.video['folder_id'])[0]['video_ids'], [])
