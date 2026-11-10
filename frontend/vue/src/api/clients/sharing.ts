/**
 * Owner share-management API client (W11 owner half; authorization context is
 * the member workspace session — unlike `clients/share.ts`, which is the
 * viewer-side `/s/<token>/` client and must never share state with this one
 * (計畫 5.1「不與觀看者分享 app 共用高權限操作狀態」)).
 *
 * Endpoints, HTTP verbs and request bodies align verbatim with the legacy
 * `fetch` calls in frontend/src/share-manager.ts (the API contract):
 * - GET    `/api/videos|folders/{id}/shares`                    (endpoint(), :269-270, :866)
 * - POST   `/api/videos|folders/{id}/shares`                    (:961)
 * - PUT    `/api/videos|folders/{id}/shares/{share}`            (:417 settings, :581 AI,
 *                                                               :783 selection, :840 notification)
 * - DELETE `/api/videos|folders/{id}/shares/{share}`            (:982 revoke)
 * - DELETE `/api/videos|folders/{id}/shares/{share}?permanent=1` (:1000 delete)
 * - GET    `/api/videos?folder_id={id}&limit=200&offset={n}`    (:864 folder picker paging)
 *
 * Retry policy (計畫 5.3): reads may back off via `runSafeRead` and share one
 * `RetryGate` so a 429 cooldown (payload `retry_after` / Retry-After) is
 * respected without a request burst; mutations are single-shot `runOnce` —
 * creating/deleting shares must never be blindly resent. Errors keep the
 * shared `api/errors` classification (409 conflict / 410 gone / 413 / 429 …).
 *
 * X16: request bodies may carry a share password and list responses carry
 * `path` (which embeds the viewer token). Nothing is written to any storage
 * and nothing is logged; callers must treat `path` as display/copy-only.
 */
import { createInvalidResponseError, isApiError } from "../errors";
import { createRetryGate, runOnce, runSafeRead, type RetryGate, type SleepFn } from "../retry";
import { createTransport, type Transport } from "../transport";
import {
  decodeShareFolderVideoPage,
  decodeShareListResult,
  decodeShareMutationResult,
  type ShareAiPayload,
  type ShareCreatePayload,
  type ShareFolderVideo,
  type ShareListResult,
  type ShareMutationResult,
  type ShareNotificationPayload,
  type ShareSelectionPayload,
  type ShareSettingsPayload,
} from "../../features/sharing/types";
import { isShareableFolderVideo } from "../../features/sharing/form";
import { SHARE_COPY } from "../../features/sharing/copy";

export type ShareTargetKind = "video" | "folder";

export interface SharingClientOptions {
  transport?: Transport;
  gate?: RetryGate;
  /** Defaults to the legacy workspace flow: assign /login (app.ts:788-789). */
  onUnauthorized?: () => void;
  /** Test seams (retry.ts accepts both); production uses the defaults. */
  sleep?: SleepFn;
  random?: () => number;
}

export interface SharingClient {
  listShares(kind: ShareTargetKind, targetId: string, signal?: AbortSignal): Promise<ShareListResult>;
  /** Paged folder listing + the legacy playable filter (share-manager.ts:843-848). */
  listFolderVideos(folderId: string, signal?: AbortSignal): Promise<ShareFolderVideo[]>;
  createShare(kind: ShareTargetKind, targetId: string, payload: ShareCreatePayload, signal?: AbortSignal): Promise<ShareMutationResult>;
  updateSettings(kind: ShareTargetKind, targetId: string, shareId: string, payload: ShareSettingsPayload, signal?: AbortSignal): Promise<ShareMutationResult>;
  updateAi(kind: ShareTargetKind, targetId: string, shareId: string, payload: ShareAiPayload, signal?: AbortSignal): Promise<ShareMutationResult>;
  updateSelection(kind: ShareTargetKind, targetId: string, shareId: string, payload: ShareSelectionPayload, signal?: AbortSignal): Promise<ShareMutationResult>;
  sendNotification(kind: ShareTargetKind, targetId: string, shareId: string, payload: ShareNotificationPayload, signal?: AbortSignal): Promise<ShareMutationResult>;
  revokeShare(kind: ShareTargetKind, targetId: string, shareId: string, signal?: AbortSignal): Promise<void>;
  deleteShare(kind: ShareTargetKind, targetId: string, shareId: string, signal?: AbortSignal): Promise<void>;
}

/** share-manager.ts:269-270 (`endpoint()`). */
export function shareCollectionPath(kind: ShareTargetKind, targetId: string): string {
  return `/api/${kind === "folder" ? "folders" : "videos"}/${encodeURIComponent(targetId)}/shares`;
}

/** share-manager.ts:417/:580/:782/:838/:981/:999 (item URL) + :1000 (`?permanent=1`). */
export function shareItemPath(kind: ShareTargetKind, targetId: string, shareId: string, permanent = false): string {
  return `${shareCollectionPath(kind, targetId)}/${encodeURIComponent(shareId)}${permanent ? "?permanent=1" : ""}`;
}

export function createSharingClient(options: SharingClientOptions = {}): SharingClient {
  const transport = options.transport ?? createTransport();
  const gate = options.gate ?? createRetryGate();
  const sleep = options.sleep;
  const random = options.random;
  let unauthorizedHandled = false;

  function notifyUnauthorized(cause: unknown): void {
    if (!isApiError(cause) || cause.kind !== "http" || cause.status !== 401) return;
    if (unauthorizedHandled) return;
    unauthorizedHandled = true;
    if (options.onUnauthorized) options.onUnauthorized();
    else window.location.assign("/login");
  }

  async function send<T>(
    path: string,
    decode: (value: unknown) => T | null,
    init: { method?: string; body?: unknown; signal?: AbortSignal } = {},
  ): Promise<T> {
    const mutation = init.method !== undefined && init.method !== "GET";
    const call = async (inner: AbortSignal): Promise<T> => {
      const result = await transport.send(path, {
        method: init.method ?? "GET",
        headers: init.body === undefined ? undefined : { "Content-Type": "application/json" },
        // X16: the body may contain a password — it goes to the transport only.
        body: init.body === undefined ? null : JSON.stringify(init.body),
        signal: inner,
        responseKind: "json",
      });
      const decoded = decode(result.body);
      if (decoded === null) {
        throw createInvalidResponseError(
          result.body === null ? "empty" : "unexpected-content-type",
          "",
          result.status,
        );
      }
      return decoded;
    };
    try {
      return mutation
        ? await runOnce(call, { signal: init.signal })
        : await runSafeRead(call, { signal: init.signal, gate, sleep, random });
    } catch (cause) {
      notifyUnauthorized(cause);
      throw cause;
    }
  }

  return {
    listShares: (kind, targetId, signal) =>
      send(shareCollectionPath(kind, targetId), decodeShareListResult, { signal }),

    async listFolderVideos(folderId, signal) {
      // share-manager.ts:862-873: page with limit=200 until `total` is covered;
      // an empty page before the total means the listing is incomplete.
      const videos: ShareFolderVideo[] = [];
      let total: number | null = null;
      do {
        const page = await send(
          `/api/videos?folder_id=${encodeURIComponent(folderId)}&limit=200&offset=${videos.length}`,
          decodeShareFolderVideoPage,
          { signal },
        );
        const batch = page.videos;
        videos.push(...batch);
        total = page.total ?? videos.length;
        if (!batch.length && videos.length < total) throw new Error(SHARE_COPY.folderVideosIncomplete);
      } while (videos.length < total);
      return videos.filter(isShareableFolderVideo);
    },

    createShare: (kind, targetId, payload, signal) =>
      send(shareCollectionPath(kind, targetId), decodeShareMutationResult, { method: "POST", body: payload, signal }),

    updateSettings: (kind, targetId, shareId, payload, signal) =>
      send(shareItemPath(kind, targetId, shareId), decodeShareMutationResult, { method: "PUT", body: payload, signal }),

    updateAi: (kind, targetId, shareId, payload, signal) =>
      send(shareItemPath(kind, targetId, shareId), decodeShareMutationResult, { method: "PUT", body: payload, signal }),

    updateSelection: (kind, targetId, shareId, payload, signal) =>
      send(shareItemPath(kind, targetId, shareId), decodeShareMutationResult, { method: "PUT", body: payload, signal }),

    sendNotification: (kind, targetId, shareId, payload, signal) =>
      send(shareItemPath(kind, targetId, shareId), decodeShareMutationResult, { method: "PUT", body: payload, signal }),

    revokeShare: async (kind, targetId, shareId, signal) => {
      // Legacy treats any non-error DELETE reply as success (share-manager.ts:982).
      await send(shareItemPath(kind, targetId, shareId), () => true, { method: "DELETE", signal });
    },

    deleteShare: async (kind, targetId, shareId, signal) => {
      await send(shareItemPath(kind, targetId, shareId, true), () => true, { method: "DELETE", signal });
    },
  };
}
