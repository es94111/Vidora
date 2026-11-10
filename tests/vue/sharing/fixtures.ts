/**
 * Shared fixtures for the owner share-manager tests (W11 owner half).
 *
 * The fake client records every call so S01 (single-flight) and S02 (no fake
 * success) assertions can count actual requests. Fixtures mirror the legacy
 * wire shapes of frontend/src/share-manager.ts.
 */
import type { ShareTargetKind, SharingClient } from "@/api/clients/sharing";
import type {
  ShareAiPayload,
  ShareCreatePayload,
  ShareFolderVideo,
  ShareListResult,
  ShareManagerItem,
  ShareMutationResult,
  ShareNotificationPayload,
  ShareSelectionPayload,
  ShareSettingsPayload,
} from "@/features/sharing/types";

export type FakeCallOp =
  | "listShares"
  | "listFolderVideos"
  | "createShare"
  | "updateSettings"
  | "updateAi"
  | "updateSelection"
  | "sendNotification"
  | "revokeShare"
  | "deleteShare";

export interface FakeCall {
  op: FakeCallOp;
  args: unknown[];
}

export interface FakeHandlers {
  listShares?: (kind: ShareTargetKind, targetId: string) => Promise<ShareListResult>;
  listFolderVideos?: (folderId: string) => Promise<ShareFolderVideo[]>;
  createShare?: (kind: ShareTargetKind, targetId: string, payload: ShareCreatePayload) => Promise<ShareMutationResult>;
  updateSettings?: (kind: ShareTargetKind, targetId: string, shareId: string, payload: ShareSettingsPayload) => Promise<ShareMutationResult>;
  updateAi?: (kind: ShareTargetKind, targetId: string, shareId: string, payload: ShareAiPayload) => Promise<ShareMutationResult>;
  updateSelection?: (kind: ShareTargetKind, targetId: string, shareId: string, payload: ShareSelectionPayload) => Promise<ShareMutationResult>;
  sendNotification?: (kind: ShareTargetKind, targetId: string, shareId: string, payload: ShareNotificationPayload) => Promise<ShareMutationResult>;
  revokeShare?: (kind: ShareTargetKind, targetId: string, shareId: string) => Promise<void>;
  deleteShare?: (kind: ShareTargetKind, targetId: string, shareId: string) => Promise<void>;
}

export interface FakeSharingClient extends SharingClient {
  calls: FakeCall[];
  count: (op: FakeCallOp) => number;
  lastArgs: (op: FakeCallOp) => unknown[];
}

export function fakeSharingClient(handlers: FakeHandlers = {}): FakeSharingClient {
  const calls: FakeCall[] = [];
  const record = (op: FakeCallOp, args: unknown[]): void => {
    calls.push({ op, args });
  };
  return {
    calls,
    count: (op) => calls.filter((call) => call.op === op).length,
    lastArgs: (op) => {
      const match = calls.filter((call) => call.op === op).pop();
      return match ? match.args : [];
    },
    listShares: (kind, targetId) => {
      record("listShares", [kind, targetId]);
      return handlers.listShares
        ? handlers.listShares(kind, targetId)
        : Promise.resolve({ shares: [], sharingEnabled: true, emailAvailable: true });
    },
    listFolderVideos: (folderId) => {
      record("listFolderVideos", [folderId]);
      return handlers.listFolderVideos
        ? handlers.listFolderVideos(folderId)
        : Promise.resolve([]);
    },
    createShare: (kind, targetId, payload) => {
      record("createShare", [kind, targetId, payload]);
      return handlers.createShare
        ? handlers.createShare(kind, targetId, payload)
        : Promise.resolve({ share: shareItem({ id: "new-share" }), deliveries: [] });
    },
    updateSettings: (kind, targetId, shareId, payload) => {
      record("updateSettings", [kind, targetId, shareId, payload]);
      return handlers.updateSettings
        ? handlers.updateSettings(kind, targetId, shareId, payload)
        : Promise.resolve({ share: shareItem({ id: shareId }), deliveries: [] });
    },
    updateAi: (kind, targetId, shareId, payload) => {
      record("updateAi", [kind, targetId, shareId, payload]);
      return handlers.updateAi
        ? handlers.updateAi(kind, targetId, shareId, payload)
        : Promise.resolve({ share: shareItem({ id: shareId }), deliveries: [] });
    },
    updateSelection: (kind, targetId, shareId, payload) => {
      record("updateSelection", [kind, targetId, shareId, payload]);
      return handlers.updateSelection
        ? handlers.updateSelection(kind, targetId, shareId, payload)
        : Promise.resolve({ share: shareItem({ id: shareId }), deliveries: [] });
    },
    sendNotification: (kind, targetId, shareId, payload) => {
      record("sendNotification", [kind, targetId, shareId, payload]);
      return handlers.sendNotification
        ? handlers.sendNotification(kind, targetId, shareId, payload)
        : Promise.resolve({ share: shareItem({ id: shareId }), deliveries: [] });
    },
    revokeShare: (kind, targetId, shareId) => {
      record("revokeShare", [kind, targetId, shareId]);
      return handlers.revokeShare ? handlers.revokeShare(kind, targetId, shareId) : Promise.resolve();
    },
    deleteShare: (kind, targetId, shareId) => {
      record("deleteShare", [kind, targetId, shareId]);
      return handlers.deleteShare ? handlers.deleteShare(kind, targetId, shareId) : Promise.resolve();
    },
  };
}

export function shareItem(overrides: Partial<ShareManagerItem> = {}): ShareManagerItem {
  return {
    id: "share-1",
    label: "客戶審閱",
    status: "active",
    path: "/s/token_ABC-123_/",
    viewCount: 3,
    maxViews: 10,
    createdAt: "2026-01-02T03:04:05.000Z",
    expiresAt: null,
    lastViewAt: null,
    revokedAt: null,
    passwordProtected: false,
    allowedEmails: [],
    watermarkEnabled: true,
    watermarkText: "僅供授權觀看",
    subtitlesEnabled: true,
    allowChapters: true,
    allowAi: false,
    aiAnonymousLimit: null,
    aiAnonymousUsed: 0,
    settingsRevision: 4,
    aiRevision: 2,
    videoIds: null,
    dailyViews: [],
    recentViews: [],
    changes: null,
    changeHistory: [],
    ...overrides,
  };
}

export function folderShareItem(overrides: Partial<ShareManagerItem> = {}): ShareManagerItem {
  return shareItem({
    id: "fshare-1",
    videoIds: ["v-keep", "v-gone"],
    changes: { revision: 6, added: 2, removed: 1 },
    changeHistory: [
      { id: "chg-1", createdAt: "2026-01-03T00:00:00.000Z", action: "added", title: "新片", deliveries: [] },
    ],
    ...overrides,
  });
}

export function folderVideo(overrides: Partial<ShareFolderVideo> = {}): ShareFolderVideo {
  return {
    id: "v-1",
    title: "教材一",
    translatedTitle: null,
    durationMs: 65_000,
    favorite: false,
    hasMedia: true,
    archived: false,
    folderArchived: false,
    ...overrides,
  };
}
