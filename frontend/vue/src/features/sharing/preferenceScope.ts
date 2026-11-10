/**
 * X26 — share caption-preference scope contract, locked against the legacy
 * fixtures. The *viewer* share app derives its localStorage keys from the
 * server-provided `preference_scope` (frontend/src/share.ts:797-800) and the
 * server always emits `{share_id, video_id}` per response
 * (internal/web/public_share.go:684). The owner side never re-derives the
 * scope from a bare video id (the X26 root cause): one share link is one
 * preference namespace, and each video inside a folder share keeps its own
 * namespace with the share-level "last used" as the documented fallback
 * priority (per-video value → share last-used → reset to share defaults).
 *
 * This module is the single owner-side statement of that serialization so the
 * SharePage batch reuses the same shapes instead of inventing new ones. It is
 * pure: keys are only ever computed for display/tests and are never persisted
 * here (X16 forbids storing share identifiers beyond their legacy keys).
 */

export interface SharePreferenceScope {
  share_id: string;
  video_id: string;
}

/** share.ts:798 — scope ids accept `[A-Za-z0-9-]{1,80}` only. */
export const SHARE_PREFERENCE_ID_PATTERN = /^[A-Za-z0-9-]{1,80}$/;

export interface SharePreferenceKeys {
  /** `vidora:share-captions:v1:<share_id>:<video_id>` (share.ts:799). */
  perVideo: string;
  /** `vidora:share-caption-last:v1:<share_id>` (share.ts:800). */
  perShareLastUsed: string;
}

/**
 * share.ts:797-800 — the key derivation, verbatim: both ids must match the
 * pattern, `video_id` must equal the payload's video id, otherwise no key is
 * derived and no preference is read or written.
 */
export function sharePreferenceKeys(
  scope: Partial<SharePreferenceScope> | null | undefined,
  videoId: string,
): SharePreferenceKeys | null {
  const shareId = typeof scope?.share_id === "string" ? scope.share_id : "";
  const scopedVideoId = typeof scope?.video_id === "string" ? scope.video_id : "";
  if (!SHARE_PREFERENCE_ID_PATTERN.test(shareId)) return null;
  if (!SHARE_PREFERENCE_ID_PATTERN.test(scopedVideoId)) return null;
  if (scopedVideoId !== videoId) return null;
  return {
    perVideo: `vidora:share-captions:v1:${shareId}:${scopedVideoId}`,
    perShareLastUsed: `vidora:share-caption-last:v1:${shareId}`,
  };
}
