/**
 * Resume-restore decisions for the Vue player (計畫 P4 item 1+4, P04, X27,
 * D04; envelope primitives live in core/updateResume.ts).
 *
 * Ported semantics:
 * - resumeSource (update-notice.ts:108-115): the source *identity* is the
 *   stable `data-playback-source` URL (the WebM URL the media identity maps
 *   to) and falls back to `src`; cross-origin values count as "no identity".
 *   Because the identity does not change between WebM and the original-format
 *   fallback, a preserved Range resume stays inside one identity.
 * - restorePlayer matching (update-notice.ts:128-155): a stored position is
 *   applied only for the exact player id + hashed identity it was captured
 *   for, and never past `duration - 0.1` s.
 * - app.ts:6086-6094: without a stored envelope position the server-side
 *   `last_played_ms` may resume, but only once per media identity, strictly
 *   before the final second (completion is not a resume target — state.ts
 *   playbackCompleted) and never when an envelope restore already applied.
 *
 * planResumeRestore re-verifies the id/source pair at the moment of the seek
 * (X27/P12): a lookup that resolves after the source changed must not move the
 * new media's play head.
 */
import { APP_REVISION_PATTERN } from "./dto";
import {
  clampResumeTime,
  isValidResumePosition,
  type ResumePosition,
} from "./updateResume";
import { isFiniteNumber } from "./validate";

/**
 * Legacy resumeSource (update-notice.ts:108-115) over plain attributes so the
 * decision stays testable without a live media element. Returns "" when there
 * is no `src`, the URL is unparseable, or it is not same-origin.
 */
export function resolveResumeSourceIdentity(
  playbackSourceAttr: string | null | undefined,
  srcAttr: string | null | undefined,
  locationHref: string,
): string {
  const source = srcAttr || "";
  if (!source) return "";
  try {
    const identity = new URL(playbackSourceAttr || source, locationHref);
    return identity.origin === new URL(locationHref).origin ? identity.href : "";
  } catch {
    return "";
  }
}

export interface ResumeRestorePlan {
  /** Player seconds (`currentTime` units), already clamped off the very end. */
  timeSeconds: number;
  rate: number;
  paused: boolean;
}

/**
 * Verify-and-clamp one stored position before seeking (X27). Re-validates the
 * full legacy envelope shape (updateResume.isValidResumePosition), then
 * requires the *current* player id and source hash to match the position's
 * id/source — anything stale, foreign or malformed returns null.
 */
export function planResumeRestore(
  position: ResumePosition | null | undefined,
  playerId: string,
  sourceHash: string,
  durationSeconds: number | null | undefined,
): ResumeRestorePlan | null {
  if (!position || !isValidResumePosition(position)) return null;
  if (!APP_REVISION_PATTERN.test(sourceHash)) return null;
  if (position.id !== playerId || position.source !== sourceHash) return null;
  // Legacy update-notice.ts:128 refuses to seek when the duration is unknown
  // (NaN/Infinity/0): clamping against 0 would silently jump to the start.
  const duration = Number(durationSeconds);
  if (!Number.isFinite(duration) || duration <= 0) return null;
  return {
    timeSeconds: clampResumeTime(position.time, duration),
    rate: position.rate,
    paused: position.paused,
  };
}

/**
 * Position preserved across an in-media source switch (WebM ↔ original,
 * app.ts:1938-1945): clamp off the very end when the duration is known, but
 * keep the captured position untouched when it is not (legacy
 * `Number.isFinite(duration) ? Math.min(position, duration - 0.1) : position`).
 */
export function clampSourceSwitchPosition(positionSeconds: number, durationSeconds: number | null | undefined): number {
  const duration = Number(durationSeconds);
  if (!Number.isFinite(duration)) return Math.max(0, positionSeconds);
  return Math.min(Math.max(0, positionSeconds), Math.max(0, duration - 0.1));
}

/**
 * Legacy `last_played_ms` fallback (app.ts:6091-6094): resume only from a
 * positive position strictly before `duration_ms - 1000` — a position inside
 * the final second is completion, not a resume target. Returns player seconds
 * or null when the fallback must not apply.
 */
export function planLastPlayedRestore(
  lastPlayedMs: number | null | undefined,
  durationMs: number | null | undefined,
): number | null {
  const resumeMs = Number(lastPlayedMs || 0);
  const duration = Number(durationMs);
  if (!isFiniteNumber(resumeMs) || !isFiniteNumber(duration) || duration <= 0) return null;
  if (resumeMs > 0 && resumeMs < duration - 1000) return resumeMs / 1000;
  return null;
}
