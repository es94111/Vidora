"""Share-scoped Ask AI policy, cumulative anonymous allowance and per-request charging."""
import os
import unittest
from unittest import mock

from vidora import admin, membership, share_ai, sharing, store, usage

from .helpers import StoreTestCase
from .test_sharing import AUTH_ENV, OTHER, OWNER, seed_video, token_of


PROVIDER = {
    "api_key": "mock-provider-key-0123456789", "base_url": "https://provider.example/v1",
    "model": "mock-model", "service_id": "service-one", "service_name": "測試供應商",
}
GUEST = "visitor@example.net"


class ShareAITestCase(StoreTestCase):
    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, AUTH_ENV)
        patcher.start()
        self.addCleanup(patcher.stop)
        self.video = seed_video()
        self.shared = sharing.create_share(self.video["id"], OWNER, {"label": "AI"})
        self.share_id = self.shared["id"]
        self.token = token_of(self.shared)

    def query(self, sql, parameters=()):
        with store.connect() as db:
            return [dict(row) for row in db.execute(sql, parameters)]

    def policy(self):
        return sharing.list_shares(self.video["id"], OWNER)[0]

    def enable(self, limit, expected_revision=0):
        return share_ai.update(self.share_id, OWNER, {
            "allow_ai": True, "ai_anonymous_limit": limit, "expected_revision": expected_revision,
        })

    def call(self, owner=OWNER, callback=None, request_id="request-0001", anonymous=False, provider=None):
        with usage.context(owner, "分享連結提問", "video-one", share_id=self.share_id,
                           request_id=request_id, anonymous=anonymous):
            return usage.call(provider or PROVIDER, "chat", callback or (lambda: "answer"))

    def counts(self):
        return {
            "usage": self.query("SELECT COUNT(*) AS total FROM ai_usage")[0]["total"],
            "ledger": self.query("SELECT COUNT(*) AS total FROM share_ai_requests")[0]["total"],
            "cost": self.query("SELECT COUNT(*) AS total FROM ai_cost_ledger")[0]["total"],
        }

    def monthly(self, owner):
        rows = self.query("SELECT requests FROM ai_monthly_usage WHERE owner = ?", (owner,))
        return rows[0]["requests"] if rows else 0

    def add_account(self, email, role="user", limit=None, quota_mode="inherit", guest_limit=None):
        now = store._now()
        with store.connect() as db:
            db.execute(
                "INSERT INTO admin_users(email, enabled, source, membership_role, monthly_limit, guest_quota_mode, "
                "guest_monthly_limit, created_at, updated_at) VALUES (?, 1, 'database', ?, ?, ?, ?, ?, ?)",
                (email, role, limit, quota_mode, guest_limit, now, now),
            )
            if guest_limit is not None:
                db.execute("UPDATE membership_settings SET guest_monthly_limit = ? WHERE id = 1", (guest_limit,))


class ShareAIPolicyTests(ShareAITestCase):
    def test_new_links_keep_ask_ai_off_and_carry_no_prefilled_anonymous_allowance(self):
        policy = self.policy()
        self.assertFalse(policy["allow_ai"])
        self.assertIsNone(policy["ai_anonymous_limit"])
        self.assertIsNone(policy["ai_anonymous_remaining"])
        self.assertEqual((policy["ai_anonymous_used"], policy["ai_revision"]), (0, 0))
        self.assertEqual(share_ai.viewer_payload(policy), {
            "enabled": False, "anonymous": {"configured": False, "limit": None, "remaining": None}, "revision": 0,
        })

    def test_owner_switch_and_allowance_are_validated_and_audited(self):
        for payload, status in (
            ({"allow_ai": "yes"}, 400),
            ({"allow_ai": True, "ai_anonymous_limit": -1}, 400),
            ({"allow_ai": True, "ai_anonymous_limit": 1_000_001}, 400),
            ({"allow_ai": True, "ai_anonymous_limit": True}, 400),
        ):
            with self.subTest(payload=payload):
                with self.assertRaises(sharing.ShareError) as caught:
                    share_ai.update(self.share_id, OWNER, payload)
                self.assertEqual(caught.exception.status, status)
        updated = self.enable(3)
        self.assertEqual((updated["allow_ai"], updated["ai_anonymous_limit"], updated["ai_revision"]), (True, 3, 1))
        audit = self.query("SELECT actor, action, target FROM admin_audit WHERE action = 'share.ai.policy'")
        self.assertEqual(audit, [{"actor": OWNER, "action": "share.ai.policy", "target": self.share_id}])

    def test_a_stale_revision_is_rejected_and_a_stranger_cannot_change_the_policy(self):
        self.enable(2)
        with self.assertRaises(sharing.ShareError) as caught:
            share_ai.update(self.share_id, OWNER, {"allow_ai": True, "ai_anonymous_limit": 9, "expected_revision": 0})
        self.assertEqual(caught.exception.status, 409)
        self.assertEqual(self.policy()["ai_anonymous_limit"], 2)
        for payload in ({"allow_ai": True}, {"ai_anonymous_limit": 4}):
            with self.assertRaises(sharing.ShareError) as caught:
                share_ai.update(self.share_id, OTHER, payload)
            self.assertEqual(caught.exception.status, 404)
        self.assertEqual(self.policy()["ai_anonymous_limit"], 2)
        self.assertEqual(self.policy()["ai_revision"], 1)

    def test_disabling_ai_keeps_the_configured_allowance_and_the_used_count(self):
        self.enable(4)
        self.call(anonymous=True)
        closed = share_ai.update(self.share_id, OWNER, {"allow_ai": False, "expected_revision": 1})
        self.assertFalse(closed["allow_ai"])
        self.assertEqual((closed["ai_anonymous_limit"], closed["ai_anonymous_used"]), (4, 1))
        reopened = share_ai.update(self.share_id, OWNER, {"allow_ai": True, "expected_revision": 2})
        self.assertEqual(reopened["ai_anonymous_remaining"], 3)

    def test_utc_month_boundaries_follow_the_instant_not_the_zone_offset(self):
        cases = {
            "2026-01-01T00:00:00+00:00": "2026-01",
            "2025-12-31T23:59:59+00:00": "2025-12",
            "2026-01-01T08:00:00+08:00": "2026-01",
            "2026-01-01T00:30:00-05:00": "2026-01",
            "2026-01-01T00:30:00+09:00": "2025-12",
        }
        for moment, expected in cases.items():
            self.assertEqual(share_ai.utc_month(moment), expected, moment)


class ShareAIChargingTests(ShareAITestCase):
    def test_ai_closed_by_default_refuses_anonymous_and_personal_viewers_before_charging(self):
        for owner, anonymous in ((OWNER, True), (OTHER, False)):
            with self.subTest(owner=owner, anonymous=anonymous):
                with self.assertRaises(sharing.ShareError) as caught:
                    self.call(owner=owner, anonymous=anonymous)
                self.assertEqual(caught.exception.status, 403)
        self.assertEqual(self.counts(), {"usage": 0, "ledger": 0, "cost": 0})
        self.assertEqual(self.monthly(OWNER), 0)

    def test_enabling_ai_without_an_allowance_only_serves_signed_in_viewers(self):
        share_ai.update(self.share_id, OWNER, {"allow_ai": True})
        with self.assertRaises(sharing.ShareError) as caught:
            self.call(anonymous=True)
        self.assertEqual(caught.exception.status, 403)
        self.call(owner=OTHER, request_id="personal-0001")
        self.assertEqual(self.policy()["ai_anonymous_used"], 0)
        self.assertEqual(self.monthly(OTHER), 1)

    def test_anonymous_allowance_is_cumulative_and_raising_it_never_resets_usage(self):
        self.enable(2)
        self.call(anonymous=True, request_id="anonymous-0001")
        self.call(anonymous=True, request_id="anonymous-0002")
        policy = self.policy()
        self.assertEqual((policy["ai_anonymous_used"], policy["ai_anonymous_remaining"]), (2, 0))
        self.assertEqual(self.counts(), {"usage": 2, "ledger": 2, "cost": 2})
        self.assertEqual(self.monthly(OWNER), 0)
        with self.assertRaises(sharing.ShareError) as caught:
            self.call(anonymous=True, request_id="anonymous-0003")
        self.assertEqual(caught.exception.status, 429)
        self.assertEqual(self.counts(), {"usage": 2, "ledger": 2, "cost": 2})
        raised = self.enable(5, expected_revision=policy["ai_revision"])
        self.assertEqual((raised["ai_anonymous_used"], raised["ai_anonymous_remaining"]), (2, 3))
        self.call(anonymous=True, request_id="anonymous-0003")
        self.assertEqual(self.policy()["ai_anonymous_used"], 3)

    def test_anonymous_cost_belongs_to_the_share_owner_without_using_their_monthly_requests(self):
        self.enable(3)
        self.call(anonymous=True, request_id="anonymous-0001")
        rows = self.query("SELECT owner, kind, status FROM ai_usage")
        self.assertEqual(rows, [{"owner": OWNER, "kind": "chat", "status": "success"}])
        ledger = self.query("SELECT owner, month, state FROM ai_cost_ledger")
        self.assertEqual(len(ledger), 1)
        self.assertEqual(ledger[0]["owner"], OWNER)
        self.assertEqual(ledger[0]["state"], "unknown")
        self.assertEqual(self.monthly(OWNER), 0)
        self.assertEqual(self.monthly(OTHER), 0)

    def test_a_resent_request_id_is_charged_and_invoked_once(self):
        self.enable(5)
        callback = mock.Mock(return_value="answer")
        self.call(anonymous=True, request_id="same-request-1", callback=callback)
        with self.assertRaises(sharing.ShareError) as caught:
            self.call(anonymous=True, request_id="same-request-1", callback=callback)
        self.assertEqual(caught.exception.status, 409)
        self.assertEqual(callback.call_count, 1)
        self.assertEqual(self.policy()["ai_anonymous_used"], 1)
        self.assertEqual(self.counts(), {"usage": 1, "ledger": 1, "cost": 1})
        self.call(anonymous=True, request_id="other-request-2")
        self.assertEqual(self.policy()["ai_anonymous_used"], 2)

    def test_personal_requests_spend_the_viewers_quota_and_never_fall_back_to_the_anonymous_pool(self):
        self.add_account(OTHER, limit=1)
        self.enable(1)
        self.call(owner=OTHER, request_id="personal-0001")
        self.assertEqual((self.monthly(OTHER), self.policy()["ai_anonymous_used"]), (1, 0))
        with self.assertRaises(admin.AdminError) as caught:
            self.call(owner=OTHER, request_id="personal-0002")
        self.assertEqual(caught.exception.status, 429)
        self.assertEqual((self.monthly(OTHER), self.policy()["ai_anonymous_used"]), (1, 0))
        blocked = self.query("SELECT status FROM ai_usage ORDER BY rowid DESC LIMIT 1")[0]
        self.assertEqual(blocked["status"], "blocked")

    def test_closing_ai_or_revoking_the_link_blocks_the_next_charge(self):
        self.enable(5)
        self.call(anonymous=True, request_id="anonymous-0001")
        share_ai.update(self.share_id, OWNER, {"allow_ai": False, "expected_revision": 1})
        with self.assertRaises(sharing.ShareError) as caught:
            self.call(anonymous=True, request_id="anonymous-0002")
        self.assertEqual(caught.exception.status, 403)
        self.assertEqual(self.policy()["ai_anonymous_used"], 1)
        share_ai.update(self.share_id, OWNER, {"allow_ai": True, "expected_revision": 2})
        sharing.revoke_share(self.video["id"], self.share_id, OWNER)
        with self.assertRaises(sharing.ShareError) as caught:
            self.call(anonymous=True, request_id="anonymous-0003")
        self.assertEqual(caught.exception.status, 410)
        self.assertEqual(self.policy()["ai_anonymous_used"], 1)
        self.assertEqual(self.counts(), {"usage": 1, "ledger": 1, "cost": 1})


class ShareAIGuestQuotaTests(ShareAITestCase):
    def test_guests_cannot_use_private_ai_and_spend_their_shared_allowance_on_shared_links(self):
        self.add_account(GUEST, role="guest", guest_limit=1)
        self.enable(5)
        with usage.context(GUEST, "私人提問", "video-one"):
            with self.assertRaises(admin.AdminError) as caught:
                usage.call(PROVIDER, "chat", lambda: "answer")
        self.assertEqual(caught.exception.status, 403)
        self.call(owner=GUEST, request_id="guest-request-1")
        self.assertEqual((self.monthly(GUEST), self.policy()["ai_anonymous_used"]), (1, 0))
        with self.assertRaises(admin.AdminError) as caught:
            self.call(owner=GUEST, request_id="guest-request-2")
        self.assertEqual(caught.exception.status, 429)
        self.assertEqual(self.monthly(GUEST), 1)

    def test_a_guest_with_an_unlimited_override_is_not_stopped_by_the_global_guest_limit(self):
        self.add_account(GUEST, role="guest", quota_mode="unlimited", guest_limit=0)
        self.enable(5)
        for index in range(3):
            self.call(owner=GUEST, request_id=f"guest-request-{index}")
        self.assertEqual(self.monthly(GUEST), 3)
        self.assertEqual(membership.effective_guest_limit(GUEST), None)

    def test_guests_are_counted_against_the_limit_resolved_inside_the_charging_transaction(self):
        self.add_account(GUEST, role="guest", quota_mode="limited", guest_limit=2)
        self.enable(5)
        for index in range(2):
            self.call(owner=GUEST, request_id=f"guest-request-{index}")
        self.assertEqual(self.monthly(GUEST), 2)


if __name__ == "__main__":
    unittest.main()
