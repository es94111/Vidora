"""Explicit folder membership, admission counting and guest-only resource boundaries."""
import json
import os
from unittest import mock

from vidora import admin, auth, sharing, store
from .helpers import ApiTestCase, StoreTestCase
from . import test_sharing as fixtures

OWNER, OTHER = fixtures.OWNER, fixtures.OTHER


class FolderSharingTests(StoreTestCase):
    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, fixtures.AUTH_ENV)
        patcher.start()
        self.addCleanup(patcher.stop)
        self.first = fixtures.seed_video()
        self.folder = self.first['folder_id']
        self.second = fixtures.seed_video()
        self.foreign = fixtures.seed_video(OTHER)

    def create(self, ids=None, **options):
        return sharing.create_share(None, OWNER, {'video_ids': ids if ids is not None else [self.first['id']], **options}, folder_id=self.folder)

    def open(self, created):
        token = fixtures.token_of(created)
        access = sharing.open_view(token, {}, 'client')
        return token, access['session']

    def ids(self, token, session):
        return [video['id'] for video in sharing.folder_view(token, session)['videos']]

    def test_explicit_selection_new_videos_private_and_order_persistent(self):
        created = self.create([self.first['id'], self.second['id']])
        token, session = self.open(created)
        new = fixtures.seed_video()
        store.reorder_folder_videos(
            self.folder, [new['id'], self.second['id'], self.first['id']], OWNER,
            expected_revision=store.folder_order_snapshot(self.folder, OWNER)['revision'],
        )
        self.assertEqual(self.ids(token, session), [self.second['id'], self.first['id']])
        listed = sharing.list_shares(None, OWNER, folder_id=self.folder)[0]
        self.assertEqual(listed['path'], created['path'])
        self.assertEqual(listed['video_ids'], [self.second['id'], self.first['id']])
        sharing.update_folder_selection(self.folder, created['id'], OWNER, [new['id']])
        self.assertEqual(self.ids(token, session), [new['id']])
        with self.assertRaises(sharing.ShareError):
            sharing.authorized_video(token, session, self.first['id'])

    def test_invalid_selection_is_atomic_and_owner_scoped(self):
        created = self.create()
        token, session = self.open(created)
        for ids in ([self.first['id'], self.foreign['id']], [self.first['id']] * 2, [None], 'bad'):
            with self.assertRaises(sharing.ShareError):
                sharing.update_folder_selection(self.folder, created['id'], OWNER, ids)
            self.assertEqual(self.ids(token, session), [self.first['id']])
        with self.assertRaises(sharing.ShareError):
            sharing.update_folder_selection(self.folder, created['id'], OTHER, [])
        self.assertEqual(sharing.list_shares(None, OTHER, folder_id=self.folder), [])

    def test_empty_selection_and_multiple_links_are_independent(self):
        first, second = self.create(), self.create([self.second['id']])
        token, session = self.open(first)
        other_token, other_session = self.open(second)
        sharing.update_folder_selection(self.folder, first['id'], OWNER, [])
        self.assertEqual(self.ids(token, session), [])
        self.assertEqual(self.ids(other_token, other_session), [self.second['id']])
        sharing.revoke_share(None, first['id'], OWNER, folder_id=self.folder)
        with self.assertRaises(sharing.ShareError):
            sharing.folder_view(token, session)
        self.assertEqual(self.ids(other_token, other_session), [self.second['id']])

    def test_move_out_and_back_requires_explicit_reinclusion(self):
        created = self.create()
        token, session = self.open(created)
        target = store.create_folder('Target', owner=OWNER)['id']
        store.move_videos([self.first['id']], target, OWNER)
        store.move_videos([self.first['id']], self.folder, OWNER)
        self.assertEqual(self.ids(token, session), [])
        with self.assertRaises(sharing.ShareError):
            sharing.authorized_video(token, session, self.first['id'])
        sharing.update_folder_selection(self.folder, created['id'], OWNER, [self.first['id']])
        self.assertEqual(self.ids(token, session), [self.first['id']])

    def test_source_replace_delete_and_archive_remove_membership(self):
        created = self.create([self.first['id'], self.second['id']])
        token, session = self.open(created)
        store.replace_media(self.first['id'], 'new.mp4', 'new.mp4', 'video/mp4')
        self.assertEqual(self.ids(token, session), [self.second['id']])
        store.delete_video(self.second['id'], owner=OWNER)
        self.assertEqual(self.ids(token, session), [])
        store.update_folder(self.folder, {'archived': True}, OWNER)
        with self.assertRaises(sharing.ShareError):
            sharing.authorized_view(token, session)

    def test_entry_cap_not_resource_count_and_owner_disable_expiry(self):
        created = self.create(max_views=1)
        token, session = self.open(created)
        for _ in range(3):
            sharing.authorized_video(token, session, self.first['id'])
            sharing.folder_view(token, session)
        self.assertEqual(sharing.list_shares(None, OWNER, folder_id=self.folder)[0]['view_count'], 1)
        with self.assertRaises(sharing.ShareError):
            sharing.open_view(token, {}, 'another')
        with mock.patch.object(sharing, '_owner_allowed', return_value=False):
            with self.assertRaises(sharing.ShareError):
                sharing.authorized_video(token, session, self.first['id'])
        with store.connect() as db:
            db.execute('UPDATE video_shares SET expires_at = ? WHERE id = ?', (sharing._now() - 1, created['id']))
        with self.assertRaises(sharing.ShareError):
            sharing.authorized_video(token, session, self.first['id'])

    def test_folder_reuses_password_otp_and_stats(self):
        with mock.patch.object(sharing, 'send_code') as sent:
            created = self.create(password='correct password', allowed_emails=[fixtures.RECIPIENT])
            token = fixtures.token_of(created)
            with self.assertRaises(sharing.ShareError):
                sharing.open_view(token, {}, 'client')
            credentials = {'password': 'correct password', 'email': fixtures.RECIPIENT}
            challenge = sharing.request_code(token, credentials, 'client')['challenge']
            access = sharing.open_view(token, {**credentials, 'challenge': challenge, 'code': sent.call_args.args[1]}, 'client')
        self.assertEqual(self.ids(token, access['session']), [self.first['id']])
        row = sharing.list_shares(None, OWNER, folder_id=self.folder)[0]
        self.assertEqual(row['view_count'], 1)
        self.assertEqual(sum(day['views'] for day in row['daily_views']), 1)
        self.assertIn('***', row['recent_views'][0]['email'])


class FolderSharingRoutes(ApiTestCase):
    http = fixtures.SharingRouteTests.http

    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, fixtures.AUTH_ENV)
        patcher.start()
        self.addCleanup(patcher.stop)
        self.video = fixtures.seed_video()
        self.unselected = fixtures.seed_video()
        self.storage.objects[self.video['media_key']] = b'0123456789abcdef'
        self.cookie = f'{auth.COOKIE_NAME}={auth.create_session(OWNER, "owner")}'
        self.path = f'/api/folders/{self.video["folder_id"]}/shares'

    def create_open(self):
        status, _, body = self.http('POST', self.path, {'video_ids': [self.video['id']], 'max_views': 1}, self.cookie)
        self.assertEqual(status, 201, body)
        created = json.loads(body)['share']
        status, headers, body = self.http('POST', created['path'] + 'open', {})
        self.assertEqual(status, 200, body)
        self.assertEqual([row['id'] for row in json.loads(body)['folder']['videos']], [self.video['id']])
        return created, headers['Set-Cookie'].split(';')[0]

    def test_guest_resources_are_scoped_and_ranges_never_recount(self):
        created, cookie = self.create_open()
        base = created['path']
        video_path = base + f'videos/{self.video["id"]}'
        for suffix in ('', '/media', '/captions/bilingual.vtt', '/status'):
            self.assertEqual(self.http('GET', video_path + suffix)[0], 401)
            status, _, body = self.http('GET', video_path + suffix, cookie=cookie)
            self.assertEqual(status, 200, body)
        status, _, body = self.http('GET', video_path + '/media', cookie=cookie, headers={'Range': 'bytes=2-5'})
        self.assertEqual((status, body), (206, b'2345'))
        for suffix in ('', '/media', '/captions/bilingual.vtt', '/status'):
            self.assertEqual(self.http('GET', base + f'videos/{self.unselected["id"]}' + suffix, cookie=cookie)[0], 410)
        self.assertEqual(self.http('GET', base + 'media', cookie=cookie)[0], 404)
        for method, path, body in [('GET', '/api/videos', None), ('POST', '/api/videos/move', {'video_ids': [self.video['id']], 'folder_id': self.video['folder_id']}), ('PUT', self.path + '/' + created['id'], {'video_ids': []})]:
            self.assertEqual(self.http(method, path, body, cookie)[0], 401)
        row = sharing.list_shares(None, OWNER, folder_id=self.video['folder_id'])[0]
        self.assertEqual(row['view_count'], 1)
        self.assertEqual(self.http('POST', base + 'open', {})[0], 410)

    def test_granted_folder_video_has_scoped_caption_defaults_not_folder_caption_content(self):
        store.update_settings(self.video['id'], {'caption_mode': 'original', 'caption_format': 'ass',
            'font_size': 31, 'rotation': 17, 'private_note': 'owner-only'}, owner=OWNER)
        created, cookie = self.create_open()
        status, _, body = self.http('GET', created['path'] + 'videos', cookie=cookie)
        self.assertEqual(status, 200, body)
        for private in ('captions', 'segments', 'settings', 'Hello'):
            self.assertNotIn(private, body.decode())
        path = created['path'] + f'videos/{self.video["id"]}'
        status, _, body = self.http('GET', path, cookie=cookie)
        self.assertEqual(status, 200, body)
        data = json.loads(body)['view']['captions']
        self.assertEqual(data['preference_scope'], {'share_id': created['id'], 'video_id': self.video['id']})
        self.assertEqual((data['settings']['caption_language_override'], data['settings']['caption_format'],
                          data['settings']['font_size'], data['settings']['rotation']), ('original', 'ass', 31, 17))
        self.assertEqual(len(data['schema']['fields']), 25)
        self.assertEqual(data['segments'][0]['source_text'], 'Hello')
        for private in (OWNER, self.unselected['id'], 'private_note', 'owner-only', 'speaker', 'word_timings', 'glossary'):
            self.assertNotIn(private, body.decode())
        foreign = fixtures.seed_video(OTHER)
        self.assertEqual(self.http('GET', created['path'] + f'videos/{foreign["id"]}', cookie=cookie)[0], 410)
        store.replace_media(self.video['id'], 'new.mp4', 'new.mp4', 'video/mp4')
        status, _, body = self.http('GET', path, cookie=cookie)
        self.assertEqual(status, 410)
        self.assertNotIn(b'Hello', body)

    def test_disabled_folder_captions_never_expose_content_or_downloads(self):
        status, _, body = self.http('POST', self.path, {'video_ids': [self.video['id']],
            'subtitles_enabled': False}, self.cookie)
        self.assertEqual(status, 201, body)
        created = json.loads(body)['share']
        status, headers, body = self.http('POST', created['path'] + 'open', {})
        self.assertEqual(status, 200, body)
        cookie = headers['Set-Cookie'].split(';')[0]
        path = created['path'] + f'videos/{self.video["id"]}'
        status, _, body = self.http('GET', path, cookie=cookie)
        self.assertEqual(status, 200, body)
        view = json.loads(body)['view']
        self.assertEqual(view['captions'], {'enabled': False})
        self.assertEqual(view['caption_tracks'], [])
        self.assertNotIn('Hello', body.decode())
        for mode in ('original', 'translated', 'bilingual'):
            self.assertEqual(self.http('GET', path + f'/captions/{mode}.vtt', cookie=cookie)[0], 403)

    def test_selection_removal_and_revocation_recheck_all_resources(self):
        created, cookie = self.create_open()
        status, _, body = self.http('PUT', self.path + '/' + created['id'], {'video_ids': []}, self.cookie)
        self.assertEqual(status, 200, body)
        for suffix in ('', '/media', '/captions/bilingual.vtt', '/status'):
            self.assertEqual(self.http('GET', created['path'] + f'videos/{self.video["id"]}' + suffix, cookie=cookie)[0], 410)
        self.assertEqual(self.http('DELETE', self.path + '/' + created['id'], cookie=self.cookie)[0], 200)
        self.assertEqual(self.http('GET', created['path'] + 'videos', cookie=cookie)[0], 410)

    def test_owner_order_and_bulk_move_routes(self):
        ids = [self.unselected['id'], self.video['id']]
        folder = self.video['folder_id']
        revision = store.folder_order_snapshot(folder, OWNER)['revision']
        status, _, body = self.http('PUT', f'/api/folders/{folder}/order',
                                    {'video_ids': ids, 'expected_revision': revision}, self.cookie)
        self.assertEqual(status, 200, body)
        self.assertEqual([row['id'] for row in json.loads(body)['videos']], ids)
        target = store.create_folder('Target', owner=OWNER)['id']
        status, _, body = self.http('POST', '/api/videos/move', {'video_ids': ids, 'folder_id': target}, self.cookie)
        self.assertEqual(status, 200, body)
        self.assertEqual([row['folder_id'] for row in json.loads(body)['videos']], [target, target])
        status, _, _ = self.http('POST', '/api/videos/move', {'video_ids': [ids[0], 'missing'], 'folder_id': folder}, self.cookie)
        self.assertEqual(status, 400)
        self.assertEqual(store.get_video(ids[0], owner=OWNER)['folder_id'], target)

    def test_order_snapshot_conflict_and_required_revision(self):
        folder = self.video['folder_id']
        path = f'/api/folders/{folder}/order'
        status, _, body = self.http('GET', path, cookie=self.cookie)
        self.assertEqual(status, 200, body)
        snapshot = json.loads(body)
        ids = [row['id'] for row in snapshot['videos']]
        self.assertEqual(set(ids), {self.video['id'], self.unselected['id']})
        self.assertEqual(self.http('PUT', path, {'video_ids': ids}, self.cookie)[0], 400)
        new_order = list(reversed(ids))
        payload = {'video_ids': new_order, 'expected_revision': snapshot['revision']}
        self.assertEqual(self.http('PUT', path, payload, self.cookie)[0], 200)
        stale = {'video_ids': ids, 'expected_revision': snapshot['revision']}
        status, _, body = self.http('PUT', path, stale, self.cookie)
        self.assertEqual(status, 409, body)
        self.assertIn('衝突', json.loads(body)['error'])
        self.assertEqual([v['id'] for v in store.folder_order_snapshot(folder, OWNER)['videos']], new_order)
        foreign = store.create_folder('Foreign', owner=OTHER)['id']
        self.assertEqual(self.http('GET', f'/api/folders/{foreign}/order', cookie=self.cookie)[0], 404)
        self.assertEqual(self.http('GET', path)[0], 401)

    def test_undo_routes_are_durable_owner_scoped_and_single_use(self):
        folder = self.video['folder_id']
        target = store.create_folder('Target', owner=OWNER)['id']
        status, _, body = self.http('POST', '/api/videos/move',
                                    {'video_ids': [self.video['id']], 'folder_id': target}, self.cookie)
        self.assertEqual(status, 200, body)
        undo = json.loads(body)['undo']
        path = f'/api/videos/move-undos/{undo["id"]}/undo'
        status, _, body = self.http('GET', '/api/videos/move-undos', cookie=self.cookie)
        self.assertEqual((status, json.loads(body)['undos']), (200, [undo]))
        other_cookie = f'{auth.COOKIE_NAME}={auth.create_session(OTHER, "other")}'
        self.assertEqual(self.http('POST', path, cookie=other_cookie)[0], 404)
        self.assertEqual(json.loads(self.http('GET', '/api/videos/move-undos', cookie=other_cookie)[2])['undos'], [])
        self.assertEqual(self.http('POST', path)[0], 401)
        self.assertEqual(self.http('POST', path, cookie=self.cookie)[0], 200)
        self.assertEqual(store.get_video(self.video['id'])['folder_id'], folder)
        self.assertEqual(self.http('POST', path, cookie=self.cookie)[0], 409)
        self.assertEqual(json.loads(self.http('GET', '/api/videos/move-undos', cookie=self.cookie)[2])['undos'], [])

    def test_undo_route_conflicts_without_partial_restore(self):
        target = store.create_folder('Target', owner=OWNER)['id']
        ids = [self.video['id'], self.unselected['id']]
        status, _, body = self.http('POST', '/api/videos/move',
                                    {'video_ids': ids, 'folder_id': target}, self.cookie)
        self.assertEqual(status, 200, body)
        undo = json.loads(body)['undo']
        store.create_video('Later member', target, owner=OWNER)
        path = f'/api/videos/move-undos/{undo["id"]}/undo'
        status, _, body = self.http('POST', path, cookie=self.cookie)
        self.assertEqual(status, 409, body)
        self.assertEqual([store.get_video(vid)['folder_id'] for vid in ids], [target, target])
