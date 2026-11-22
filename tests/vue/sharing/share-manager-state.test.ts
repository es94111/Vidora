/**
 * Share manager controller flows — S01 (single-flight create/edit/revoke),
 * S02 (409/network failures keep drafts at the UI level; here: no fake
 * success, refreshed base + comparison + explicit retry outcome), S13 (revoked
 * rows settle into the 已取消 list state) and the legacy scope fences.
 *
 * 留待真實瀏覽器／Go E2E：真實授權矩陣（owner/operator/viewer）、跨分享隔離
 * （SharePage 批次）、已開啟播放頁的 15 秒授權回收。
 */
import { describe, expect, it } from "vitest";
import { createHttpError, createNetworkError } from "@/api/errors";
import {
  createShareManagerController,
  defaultCreateForm,
  type ShareManagerController,
} from "@/features/sharing/shareState";
import { SHARE_COPY } from "@/features/sharing/copy";
import type { ShareCreatePayload, ShareListResult, ShareManagerItem, ShareSettingsPayload } from "@/features/sharing/types";
import { fakeSharingClient, folderShareItem, folderVideo, shareItem, type FakeSharingClient } from "./fixtures";

function makeController(
  client: FakeSharingClient,
  options: { targetId?: () => string | null } = {},
): ShareManagerController {
  return createShareManagerController({
    client,
    getZone: () => "Asia/Taipei",
    now: () => Date.parse("2026-06-01T00:00:00.000Z"),
    getTargetId: options.targetId ?? (() => "v1"),
  });
}

const CREATE_PAYLOAD: ShareCreatePayload = {
  label: "客戶審閱",
  expires_at: null,
  max_views: null,
  allowed_emails: [],
  watermark_enabled: true,
  watermark_text: "僅供授權觀看",
  subtitles_enabled: true,
  allow_chapters: false,
};

const SETTINGS_PAYLOAD: ShareSettingsPayload = {
  expected_settings_revision: 4,
  label: "新名稱",
  max_views: null,
  allowed_emails: [],
  watermark_enabled: true,
  watermark_text: "僅供授權觀看",
  subtitles_enabled: true,
  allow_chapters: true,
};

async function openVideoSession(controller: ShareManagerController, shares: ShareManagerItem[] = []): Promise<void> {
  await controller.openSession("video", { id: "v1", name: "教材" });
  expect(controller.active.value).toBe(true);
  expect(controller.shares.value).toEqual(shares);
}

describe("S01 create/revoke/delete run exactly once (share-manager.ts:951-1011)", () => {
  it("ignores repeated create clicks while one submission is in flight", async () => {
    const deferred: { resolve?: (value: { share: ShareManagerItem | null; deliveries: [] }) => void } = {};
    let reads = 0;
    const client = fakeSharingClient({
      createShare: () => new Promise((resolve) => {
        deferred.resolve = resolve;
      }),
      listShares: () => {
        reads += 1;
        return Promise.resolve({
          shares: reads === 1 ? [] : [shareItem({ id: "s-new" })],
          sharingEnabled: true,
          emailAvailable: true,
        });
      },
    });
    const controller = makeController(client);
    await openVideoSession(controller);

    const first = controller.submitCreate(CREATE_PAYLOAD);
    const second = controller.submitCreate(CREATE_PAYLOAD); // double click
    expect(await second).toEqual({ kind: "stale" });
    expect(client.count("createShare")).toBe(1); // S01: no duplicate link

    deferred.resolve?.({ share: shareItem({ id: "s-new" }), deliveries: [] });
    expect(await first).toEqual({ kind: "created", shareId: "s-new" });
    expect(controller.shares.value[0]?.id).toBe("s-new");
    expect(controller.statusText.value).toBe(SHARE_COPY.createDone);
    // X16: the typed password never survives the submission.
    expect(controller.createDraft.value.password).toBe("");
  });

  it("surfaces create failures without fake success copy", async () => {
    const client = fakeSharingClient({
      createShare: () => Promise.reject(createNetworkError()),
    });
    const controller = makeController(client);
    await openVideoSession(controller);
    const outcome = await controller.submitCreate(CREATE_PAYLOAD);
    expect(outcome.kind).toBe("failed");
    expect(controller.statusText.value).toBe(""); // 不顯示假成功
    expect(controller.errorText.value).toBe(SHARE_COPY.createFailed("目前無法連線或回應逾時，請稍後重試。"));
  });

  it("rejects a create response without a share like :965", async () => {
    const client = fakeSharingClient({
      createShare: () => Promise.resolve({ share: null, deliveries: [] }),
    });
    const controller = makeController(client);
    await openVideoSession(controller);
    const outcome = await controller.submitCreate(CREATE_PAYLOAD);
    expect(outcome).toEqual({
      kind: "failed",
      message: SHARE_COPY.createFailed(SHARE_COPY.createMissingShare),
    });
  });

  it("double-click revoke/delete hit the API once and settle the list (S13)", async () => {
    let revoked = false;
    let deleted = false;
    const client = fakeSharingClient({
      listShares: () => {
        if (deleted) return Promise.resolve({ shares: [], sharingEnabled: true, emailAvailable: true });
        const row = revoked
          ? shareItem({ id: "s1", status: "revoked", revokedAt: "2026-06-01T00:00:00.000Z" })
          : shareItem({ id: "s1" });
        return Promise.resolve({ shares: [row], sharingEnabled: true, emailAvailable: true });
      },
      revokeShare: () => {
        revoked = true;
        return Promise.resolve();
      },
      deleteShare: () => {
        deleted = true;
        return Promise.resolve();
      },
    });
    const controller = makeController(client);
    await openVideoSession(controller, [shareItem({ id: "s1" })]);

    void controller.revokeShare("s1");
    void controller.revokeShare("s1"); // double click
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(client.count("revokeShare")).toBe(1);

    const revokedRow = controller.findShare("s1");
    expect(revokedRow?.status).toBe("revoked");
    expect(revokedRow?.revokedAt).toBe("2026-06-01T00:00:00.000Z"); // optimistic row (:984)
    expect(controller.statusText.value).toBe(SHARE_COPY.revokeDone);

    void controller.deleteShare("s1");
    void controller.deleteShare("s1");
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(client.count("deleteShare")).toBe(1);
    expect(controller.findShare("s1")).toBeNull();
    expect(controller.statusText.value).toBe(SHARE_COPY.deleteDone);
  });
});

describe("S02 conflict + failure outcomes (share-manager.ts:404-501, X12)", () => {
  it("409 refreshes the base, reports the comparison and returns a retry outcome", async () => {
    const remoteAfterConflict = shareItem({
      id: "s1",
      label: "其他視窗的名稱",
      settingsRevision: 9,
    });
    let attempt = 0;
    const client = fakeSharingClient({
      updateSettings: () => {
        attempt += 1;
        return attempt === 1
          ? Promise.reject(createHttpError(409, { error: "衝突" }))
          : Promise.resolve({ share: shareItem({ id: "s1", settingsRevision: 10 }), deliveries: [] });
      },
      listShares: () => Promise.resolve({
        shares: [remoteAfterConflict],
        sharingEnabled: true,
        emailAvailable: true,
      }),
    });
    const controller = makeController(client);
    await controller.openSession("video", { id: "v1", name: "教材" });
    controller.shares.value = [shareItem({ id: "s1", label: "原名稱" })];

    const conflict = await controller.saveSettings("s1", SETTINGS_PAYLOAD);
    expect(conflict.kind).toBe("conflict");
    expect(conflict.kind === "conflict" && conflict.refreshed).toBe(true);
    expect(conflict.kind === "conflict" && conflict.changedFields).toEqual(["label"]);
    // The base is refreshed for the retry — the *draft* lives in the editor.
    expect(controller.findShare("s1")?.settingsRevision).toBe(9);
    expect(controller.errorText.value).toBe(SHARE_COPY.settingsConflict);
    expect(controller.statusText.value).toBe(""); // 不顯示假成功

    // 明確重試: the next save succeeds against the refreshed revision.
    const retry = await controller.saveSettings("s1", { ...SETTINGS_PAYLOAD, expected_settings_revision: 9 });
    expect(retry).toEqual({ kind: "saved" });
    expect(client.lastArgs("updateSettings")[3]).toMatchObject({ expected_settings_revision: 9 });
  });

  it("409 with a failing reload still keeps a retry path (:433)", async () => {
    let reads = 0;
    const client = fakeSharingClient({
      updateSettings: () => Promise.reject(createHttpError(409, { error: "衝突" })),
      listShares: () => {
        reads += 1;
        return reads === 1
          ? Promise.resolve({ shares: [shareItem({ id: "s1" })], sharingEnabled: true, emailAvailable: true })
          : Promise.reject(createNetworkError());
      },
    });
    const controller = makeController(client);
    await controller.openSession("video", { id: "v1", name: "教材" });

    const outcome = await controller.saveSettings("s1", SETTINGS_PAYLOAD);
    expect(outcome.kind).toBe("conflict");
    expect(outcome.kind === "conflict" && outcome.refreshed).toBe(false);
    expect(controller.errorText.value).toBe(SHARE_COPY.settingsConflictReloadFailed);
  });

  it("network failures report 未確認儲存 and never claim success (S02)", async () => {
    const client = fakeSharingClient({
      updateSettings: () => Promise.reject(createNetworkError()),
    });
    const controller = makeController(client);
    await controller.openSession("video", { id: "v1", name: "教材" });
    controller.shares.value = [shareItem({ id: "s1" })];

    const outcome = await controller.saveSettings("s1", SETTINGS_PAYLOAD);
    expect(outcome.kind).toBe("failed");
    if (outcome.kind === "failed") {
      expect(outcome.message).toBe(
        SHARE_COPY.settingsUnconfirmed("目前無法連線或回應逾時，請稍後重試。"),
      );
    }
    expect(controller.statusText.value).toBe("");
  });

  it("410 marks the row revoked and explains the gone state (S13)", async () => {
    const client = fakeSharingClient({
      updateSettings: () => Promise.reject(createHttpError(410, { error: "已取消" })),
      listShares: () => Promise.resolve({
        shares: [shareItem({ id: "s1", status: "revoked", revokedAt: "2026-05-01T00:00:00.000Z" })],
        sharingEnabled: true,
        emailAvailable: true,
      }),
    });
    const controller = makeController(client);
    await controller.openSession("video", { id: "v1", name: "教材" });
    controller.shares.value = [shareItem({ id: "s1" })];

    const outcome = await controller.saveSettings("s1", SETTINGS_PAYLOAD);
    expect(outcome).toEqual({ kind: "gone" });
    expect(controller.errorText.value).toBe(SHARE_COPY.settingsGone);
    expect(controller.findShare("s1")?.status).toBe("revoked");
  });

  it("Ask AI keeps its own revision family and 409/410 copy (:557-603)", async () => {
    let attempt = 0;
    const client = fakeSharingClient({
      updateAi: () => {
        attempt += 1;
        if (attempt === 1) return Promise.reject(createHttpError(409, { error: "衝突" }));
        return Promise.resolve({ share: shareItem({ id: "s1", allowAi: true }), deliveries: [] });
      },
      listShares: () => Promise.resolve({
        shares: [shareItem({ id: "s1", allowAi: true, aiAnonymousLimit: 5 })],
        sharingEnabled: true,
        emailAvailable: true,
      }),
    });
    const controller = makeController(client);
    await controller.openSession("video", { id: "v1", name: "教材" });
    controller.shares.value = [shareItem({ id: "s1", allowAi: false, aiAnonymousLimit: null })];

    const conflict = await controller.saveAi("s1", { allow_ai: true, ai_anonymous_limit: 5, expected_revision: 2 });
    expect(conflict.kind).toBe("conflict");
    expect(conflict.kind === "conflict" && conflict.changedFields).toEqual(["allow_ai", "ai_anonymous_limit"]);
    expect(controller.errorText.value).toBe(SHARE_COPY.aiConflict);

    const saved = await controller.saveAi("s1", { allow_ai: true, ai_anonymous_limit: 5 });
    expect(saved).toEqual({ kind: "saved" });
    expect(controller.statusText.value).toBe(SHARE_COPY.aiSaved);
  });
});

describe("folder share flows (selection delta + notifications, :763-851)", () => {
  it("reports the added/removed delta and refreshes after a selection save", async () => {
    const before = folderShareItem({ id: "s1", changes: { revision: 6, added: 2, removed: 1 } });
    const after = folderShareItem({ id: "s1", changes: { revision: 7, added: 5, removed: 2 } });
    let refreshed = false;
    const client = fakeSharingClient({
      listFolderVideos: () => Promise.resolve([folderVideo({ id: "v-keep" })]),
      listShares: () => {
        if (refreshed) {
          return Promise.resolve({ shares: [after], sharingEnabled: true, emailAvailable: true });
        }
        refreshed = true;
        return Promise.resolve({ shares: [before], sharingEnabled: true, emailAvailable: true });
      },
      updateSelection: () => Promise.resolve({ share: after, deliveries: [] }),
    });
    const controller = makeController(client, { targetId: () => "f1" });
    await controller.openSession("folder", { id: "f1", name: "教材夾" });
    expect(controller.folderVideosLoaded.value).toBe(true);
    expect(controller.createDraft.value.videoIds).toEqual([]); // picker restarts empty (:871)

    const outcome = await controller.saveSelection("s1", { video_ids: ["v-keep"], expected_revision: 6 });
    expect(outcome).toEqual({ kind: "saved", added: 3, removed: 1 });
    expect(controller.statusText.value).toBe(SHARE_COPY.selectionSaved(3, 1));
    expect(client.lastArgs("updateSelection")[3]).toEqual({ video_ids: ["v-keep"], expected_revision: 6 });
  });

  it("keeps the confirmed selection and revision when refreshing the list fails", async () => {
    const before = folderShareItem({ id: "s1", videoIds: ["v-keep"] });
    const updated = folderShareItem({
      id: "s1", videoIds: ["v-keep", "v-added"], changes: { revision: 7, added: 3, removed: 1 },
    });
    let reads = 0;
    const client = fakeSharingClient({
      listShares: () => ++reads === 1
        ? Promise.resolve({ shares: [before], sharingEnabled: true, emailAvailable: true })
        : Promise.reject(createNetworkError()),
      updateSelection: () => Promise.resolve({ share: updated, deliveries: [] }),
    });
    const controller = makeController(client, { targetId: () => "f1" });
    await controller.openSession("folder", { id: "f1", name: "教材夾" });

    const outcome = await controller.saveSelection("s1", { video_ids: ["v-keep", "v-added"], expected_revision: 6 });

    expect(outcome).toEqual({ kind: "saved", added: 1, removed: 0 });
    expect(controller.findShare("s1")).toEqual(updated);
    expect(controller.errorText.value).toContain("無法載入分享清單");
  });

  it("keeps the selection draft and says 尚未寄送通知 on failure (S02)", async () => {
    const client = fakeSharingClient({
      listFolderVideos: () => Promise.resolve([folderVideo()]),
      listShares: () => Promise.resolve({
        shares: [folderShareItem()],
        sharingEnabled: true,
        emailAvailable: true,
      }),
      updateSelection: () => Promise.reject(createNetworkError()),
    });
    const controller = makeController(client, { targetId: () => "f1" });
    await controller.openSession("folder", { id: "f1", name: "教材夾" });
    const outcome = await controller.saveSelection("s1", { video_ids: ["v-keep"], expected_revision: 6 });
    expect(outcome.kind).toBe("failed");
    if (outcome.kind === "failed") {
      expect(outcome.message).toBe(
        SHARE_COPY.selectionFailed("目前無法連線或回應逾時，請稍後重試。"),
      );
    }
    expect(controller.statusText.value).toBe(""); // no fake success
  });

  it("validates notification recipients and never sends without SMTP", async () => {
    const client = fakeSharingClient({
      listShares: () => Promise.resolve({
        shares: [folderShareItem()],
        sharingEnabled: true,
        emailAvailable: false,
      }),
    });
    const controller = makeController(client, { targetId: () => "f1" });
    await controller.openSession("folder", { id: "f1", name: "教材夾" });

    // SMTP unavailable: legacy bails before any request (:828).
    const rejected = await controller.sendNotification("s1", ["chg-1"], "viewer@example.com");
    expect(rejected).toEqual({ kind: "rejected", message: SHARE_COPY.notifyNoEmail });
    expect(client.count("sendNotification")).toBe(0);

    controller.emailAvailable.value = true;
    const invalid = await controller.sendNotification("s1", [], "viewer@example.com");
    expect(invalid).toEqual({ kind: "rejected", message: SHARE_COPY.notifyInvalid });

    const sent = await controller.sendNotification("s1", ["chg-1"], " Viewer@Example.com, viewer@example.com ");
    expect(sent).toEqual({ kind: "sent", uncertain: false });
    expect(client.lastArgs("sendNotification")[3]).toEqual({
      notification: { change_ids: ["chg-1"], recipients: ["viewer@example.com"] },
    });
    expect(controller.statusText.value).toBe(SHARE_COPY.notifySent);
  });

  it("flags uncertain deliveries distinctly (:844)", async () => {
    const client = fakeSharingClient({
      listFolderVideos: () => Promise.resolve([folderVideo()]),
      sendNotification: () => Promise.resolve({
        share: folderShareItem(),
        deliveries: [{ recipient: "a@b.co", status: "attempted" }],
      }),
    });
    const controller = makeController(client, { targetId: () => "f1" });
    await controller.openSession("folder", { id: "f1", name: "教材夾" });
    const outcome = await controller.sendNotification("s1", ["chg-1"], "a@b.co");
    expect(outcome).toEqual({ kind: "sent", uncertain: true });
    expect(controller.statusText.value).toBe(SHARE_COPY.notifyUncertain);
  });
});

describe("session fences (share-manager.ts:233-258, :853-888)", () => {
  it("resets create-form defaults on open and clears secrets on dismiss (X16)", async () => {
    const client = fakeSharingClient();
    const controller = makeController(client);
    await controller.openSession("video", { id: "v1", name: "教材" });
    expect(controller.createDraft.value).toEqual(defaultCreateForm());
    controller.createDraft.value.password = "hunter2hunter2";
    controller.createDraft.value.allowedEmailsInput = "a@b.co";
    controller.dismiss();
    expect(controller.createDraft.value.password).toBe("");
    expect(controller.createDraft.value.allowedEmailsInput).toBe("");
    expect(controller.shares.value).toEqual([]);
  });

  it("discards late list responses after a dismissal (S07 family)", async () => {
    const deferred: {
      resolve?: (value: { shares: ShareManagerItem[]; sharingEnabled: boolean; emailAvailable: boolean }) => void;
    } = {};
    const client = fakeSharingClient({
      listShares: () => new Promise((resolve) => {
        deferred.resolve = resolve;
      }),
    });
    const controller = makeController(client);
    const opening = controller.openSession("video", { id: "v1", name: "教材" });
    controller.dismiss();
    deferred.resolve?.({ shares: [shareItem()], sharingEnabled: true, emailAvailable: true });
    await opening;
    expect(controller.shares.value).toEqual([]); // late response cannot resurrect state
  });

  it("ignores a creation refresh that finishes after the dialog reopens", async () => {
    const pendingRefresh: { resolve?: (value: ShareListResult) => void } = {};
    const empty: ShareListResult = { shares: [], sharingEnabled: true, emailAvailable: true };
    let reads = 0;
    const client = fakeSharingClient({
      listShares: () => {
        if (++reads !== 2) return Promise.resolve(empty);
        return new Promise((resolve) => { pendingRefresh.resolve = resolve; });
      },
    });
    const controller = makeController(client);
    await openVideoSession(controller);
    const creation = controller.submitCreate(CREATE_PAYLOAD);
    await expect.poll(() => pendingRefresh.resolve).toBeTypeOf("function");

    controller.dismiss();
    await openVideoSession(controller);
    controller.createDraft.value.password = "next-session-password";
    pendingRefresh.resolve?.({ ...empty, shares: [shareItem({ id: "old-link" })] });

    expect(await creation).toEqual({ kind: "stale" });
    expect(controller.createDraft.value.password).toBe("next-session-password");
    expect(controller.shares.value).toEqual([]);
  });

  it("auto-dismisses when the library target moves on (:251-258)", async () => {
    let liveTarget: string | null = "v1";
    const client = fakeSharingClient();
    const controller = makeController(client, { targetId: () => liveTarget });
    await controller.openSession("video", { id: "v1", name: "教材" });
    liveTarget = "v2";
    expect(controller.checkTarget("video", "v2")).toBe(false);
    expect(controller.active.value).toBe(false);
    expect(controller.shares.value).toEqual([]);
  });

  it("blocks every mutation while sharing is disabled (:259-267)", async () => {
    const client = fakeSharingClient();
    const controller = makeController(client);
    await controller.openSession("video", { id: "v1", name: "教材" });
    expect(controller.mutationDisabled()).toBe(false);
    controller.sharingEnabled.value = false;
    expect(controller.mutationDisabled()).toBe(true);
    expect(await controller.submitCreate(CREATE_PAYLOAD)).toEqual({ kind: "stale" });
    expect(client.count("createShare")).toBe(0);
  });
});
