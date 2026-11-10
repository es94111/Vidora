/**
 * Media source selection / generation / error-recovery pure logic (計畫 P4
 * items 1+4, P01/P12/P14, X10, G23).
 *
 * Ported from the legacy workspace player pipeline (frontend/src/app.ts):
 * - supported probe + WebM-first selection: app.ts:1918-1976 — WebM (VP9/Opus)
 *   is preferred only when the browser reports it `canPlayType`-able *and* the
 *   server says the transcode is `ready`; a still-pending transcode plays the
 *   original format while a status poll waits (ready/pending/failed, P01).
 * - source switch with position preservation: app.ts:1928-1952 (Range resumes
 *   must not reset the play head; the restore re-applies position/rate/paused
 *   after `loadedmetadata`).
 * - error recovery: app.ts:1954-1969 — network loss (error code 2) keeps the
 *   frame and lets the update-notice reconnect flow retry; a WebM failure
 *   falls back to the original format once; anything else classifies into the
 *   transient vs. terminal notice (P14).
 * - playback status polling: app.ts:1994-2025 — `source_id` mismatch is a
 *   stale/foreign descriptor (P12/X10) and must never touch the new media.
 *
 * Units: millisecond fields stay milliseconds (1.4.4); poll delays stay in
 * seconds exactly like the legacy `retry_after` contract.
 */

import { isFiniteNumber, isRecord, readOptionalString, readString } from "./validate";

/** Source generation counter: every deliberate media switch advances it (X10). */
export type SourceGeneration = number;

export function advanceSourceGeneration(current: SourceGeneration): SourceGeneration {
  return current + 1;
}

/** A result may only be written back while its generation is still live (X10). */
export function isLiveGeneration(current: SourceGeneration, captured: SourceGeneration): boolean {
  return current === captured;
}

/** HTMLMediaElement.error codes (MediaError.code) → stable categories (P14). */
export type MediaErrorKind = "aborted" | "network" | "decode" | "unsupported" | "unknown";

export function classifyMediaErrorCode(code: number | null | undefined): MediaErrorKind {
  switch (code) {
    case 1: return "aborted";
    case 2: return "network";
    case 3: return "decode";
    case 4: return "unsupported";
    default: return "unknown";
  }
}

/** WebM preference state machine (P01): ready → WebM, pending → wait+fallback, failed → original. */
export type WebmPhase = "ready" | "pending" | "failed";
export type ActiveFormat = "webm" | "original";

export interface PlaybackDescriptor {
  /** Legacy AppPlaybackInfo.state — "ready" when the WebM transcode finished. */
  state: string;
  webmUrl: string;
  originalUrl: string;
  mimeType: string | null;
  sourceId: string | null;
  statusUrl: string;
  retryAfterSeconds: number | null;
}

export interface SourceSelection {
  url: string;
  active: ActiveFormat;
  webm: WebmPhase;
  /** Keep polling the playback status endpoint until the WebM turns ready. */
  poll: boolean;
}

/**
 * Legacy `ready`/`url` decision (app.ts:1972-1976): WebM only when supported
 * and ready, otherwise the original URL while pending (or permanently when the
 * browser cannot play WebM at all).
 */
export function selectInitialSource(playback: PlaybackDescriptor, supported: boolean): SourceSelection {
  const ready = supported && playback.state === "ready";
  if (ready) return { url: playback.webmUrl, active: "webm", webm: "ready", poll: false };
  if (supported) return { url: playback.originalUrl, active: "original", webm: "pending", poll: true };
  return { url: playback.originalUrl, active: "original", webm: "failed", poll: false };
}

/**
 * Legacy app.ts:1973-1975: a re-configure of the *same* media that resolves to
 * the same `src` must not touch the element at all (Range resume keeps the
 * play head); switching media always switches.
 */
export function shouldSwitchSource(sameMedia: boolean, srcMatchesSelected: boolean): boolean {
  return !sameMedia || !srcMatchesSelected;
}

/** Position/rate/pause survive a source switch only within one media identity (app.ts:1940). */
export function preservesPositionOnSwitch(sameMedia: boolean, hadMetadata: boolean, positionSeconds: number): boolean {
  return sameMedia && (hadMetadata || positionSeconds > 0);
}

export interface SourceRuntimeState {
  webm: WebmPhase;
  supported: boolean;
  active: ActiveFormat;
}

export type ErrorRecovery =
  | { action: "reconnect"; message: string }
  | { action: "fallback-original"; message: string; webm: WebmPhase }
  | { action: "terminal"; message: string; transient: boolean };

/**
 * Legacy context.onError (app.ts:1954-1969) as a pure decision. `kind` comes
 * from classifyMediaErrorCode on `player.error?.code`.
 */
export function planErrorRecovery(
  state: SourceRuntimeState,
  kind: MediaErrorKind,
  hasUpdateNotice: boolean,
): ErrorRecovery {
  // app.ts:1955-1959: a network loss keeps the frame and the play head; the
  // update-notice reconnect flow retries on its own.
  if (kind === "network" && hasUpdateNotice) {
    return { action: "reconnect", message: "影片連線暫時中斷，正在重試；播放位置會保留。" };
  }
  // app.ts:1960-1965: a WebM failure falls back to the original format once,
  // preserving position/rate/paused.
  if (state.active === "webm") {
    return { action: "fallback-original", message: "正在重試播放…", webm: "failed" };
  }
  // app.ts:1966-1968: transient while a WebM transcode is still pending;
  // terminal once WebM failed or the browser cannot play it (P14).
  const transient = state.supported && state.webm !== "failed";
  return {
    action: "terminal",
    transient,
    message: transient ? "影片暫時無法播放，準備完成後會自動重試。" : "影片無法播放，請下載影片或使用其他瀏覽器。",
  };
}

/** One decoded `GET {status_url}` result (legacy AppVideoPlaybackStatus.playback). */
export interface PlaybackPollInfo {
  state: string;
  sourceId: string | null;
  webmUrl: string | null;
  retryAfterSeconds: number | null;
  /** Raw `playback.storyboard` payload; decoded by the player layer (app.ts:1995). */
  storyboard: unknown;
}

/** Loose decode of the poll envelope (app.ts:2001-2005 shape). */
export function decodePlaybackPollInfo(value: unknown): PlaybackPollInfo | null {
  if (!isRecord(value)) return null;
  const playback = isRecord(value.playback) ? value.playback : null;
  if (!playback) return null;
  const webmUrl = readOptionalString(playback.webm_url);
  const retryAfter = playback.retry_after;
  return {
    state: readString(playback.state),
    sourceId: readOptionalString(playback.source_id),
    webmUrl,
    retryAfterSeconds: isFiniteNumber(retryAfter) && retryAfter >= 0 ? retryAfter : null,
    storyboard: playback.storyboard ?? null,
  };
}

export type PollOutcome =
  | { action: "source-changed"; message: string }
  | { action: "switch-webm"; url: string }
  | { action: "continue"; delaySeconds: number };

/**
 * Legacy poll body (app.ts:1999-2020): a missing payload or `source_id`
 * mismatch means the descriptor belongs to another media identity (P12/X10)
 * and the poll stops with a notice; `ready` switches to the WebM URL while
 * preserving the play head; otherwise keep polling.
 */
export function planPollOutcome(currentSourceId: string | null, info: PlaybackPollInfo | null): PollOutcome {
  if (!info || info.sourceId !== currentSourceId) {
    return { action: "source-changed", message: "影片來源已變更，請重新開啟影片。" };
  }
  if (info.state === "ready" && info.webmUrl) return { action: "switch-webm", url: info.webmUrl };
  return { action: "continue", delaySeconds: nextPollDelaySeconds(info.retryAfterSeconds) };
}

/** Legacy delay clamp (app.ts:2014): 2–300 s, default 5 s; failures retry in 30 s. */
export function nextPollDelaySeconds(retryAfterSeconds: number | null | undefined, failed = false): number {
  if (failed) return 30;
  return Math.max(2, Math.min(300, Number(retryAfterSeconds) || 5));
}
