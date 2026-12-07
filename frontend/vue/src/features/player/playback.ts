/**
 * Playback payload types for the Vue player (P4). Decoders accept `unknown`
 * and narrow through core/validate.ts — the HTTP field names and millisecond
 * units of the legacy `AppPlaybackInfo`/`PlayerStoryboard` payloads (app.ts:147-158,
 * player-controls.ts:1-9) are preserved verbatim by the API and re-shaped to
 * camelCase only inside this module.
 */
import { isFiniteNumber, isRecord, readNonEmptyString, readOptionalString, readString } from "../../core/validate";
import { decodeAudioBackground, type AudioBackground } from "./audioBackgrounds";
import type { ControlsStoryboard } from "../../adapters/classicEngines";
import type { ResumePosition } from "../../core/updateResume";

/** Storyboard sprite descriptor (legacy PlayerStoryboard, P10). */
export interface StoryboardInfo {
  statusUrl: string;
  url: string;
  state: string;
  retryAfterSeconds: number | null;
  frames: number | null;
  cols: number | null;
  rows: number | null;
  durationMs: number | null;
}

function optionalCount(value: unknown): number | null {
  return isFiniteNumber(value) && value >= 0 ? Math.trunc(value) : null;
}

export function decodeStoryboardInfo(value: unknown): StoryboardInfo | null {
  if (!isRecord(value)) return null;
  const statusUrl = readNonEmptyString(value.status_url);
  const state = readString(value.state);
  if (!statusUrl) return null;
  return {
    statusUrl,
    url: readString(value.url),
    state,
    retryAfterSeconds: optionalCount(value.retry_after),
    frames: optionalCount(value.frames),
    cols: optionalCount(value.cols),
    rows: optionalCount(value.rows),
    durationMs: optionalCount(value.duration_ms),
  };
}

/** Rebuild the legacy snake_case descriptor the controls engine consumes. */
export function toControlsStoryboard(info: StoryboardInfo): ControlsStoryboard {
  const board: ControlsStoryboard = { status_url: info.statusUrl, url: info.url, state: info.state };
  if (info.retryAfterSeconds !== null) board.retry_after = info.retryAfterSeconds;
  if (info.frames !== null) board.frames = info.frames;
  if (info.cols !== null) board.cols = info.cols;
  if (info.rows !== null) board.rows = info.rows;
  if (info.durationMs !== null) board.duration_ms = info.durationMs;
  return board;
}

/** Legacy AppPlaybackInfo (app.ts:147-158) as consumed by the source machine. */
export interface PlayerPlaybackInfo {
  state: string;
  webmUrl: string;
  originalUrl: string | null;
  mimeType: string | null;
  sourceId: string | null;
  statusUrl: string;
  retryAfterSeconds: number | null;
  storyboard: StoryboardInfo | null;
  background?: AudioBackground;
  /** Origin the media route redirects to for direct (presigned) playback; null when the server proxies. */
  streamOrigin: string | null;
}

export function decodePlayerPlaybackInfo(value: unknown): PlayerPlaybackInfo | null {
  if (!isRecord(value)) return null;
  const webmUrl = readNonEmptyString(value.webm_url);
  const statusUrl = readString(value.status_url);
  if (!webmUrl) return null;
  const retryAfter = value.retry_after;
  const background = decodeAudioBackground(value.background);
  return {
    ...(background ? { background } : {}),
    state: readString(value.state),
    webmUrl,
    originalUrl: readOptionalString(value.original_url),
    mimeType: readOptionalString(value.mime_type),
    sourceId: readOptionalString(value.source_id),
    statusUrl,
    retryAfterSeconds: isFiniteNumber(retryAfter) && retryAfter >= 0 ? retryAfter : null,
    storyboard: decodeStoryboardInfo(value.storyboard),
    streamOrigin: readOptionalString(value.stream_origin),
  };
}

let preconnectedStreamOrigin = "";

/**
 * Warm DNS/TCP/TLS to the object-store origin direct playback redirects
 * to. One link element is reused and only moved when the origin changes
 * (the legacy bundles carry the same helper; the Vue bundle shares no
 * code with them).
 */
export function preconnectStreamOrigin(origin: string | null | undefined): void {
  if (!origin || origin === preconnectedStreamOrigin) return;
  preconnectedStreamOrigin = origin;
  let link = document.querySelector<HTMLLinkElement>("link[data-stream-preconnect]");
  if (!link) {
    link = document.createElement("link");
    link.rel = "preconnect";
    link.dataset.streamPreconnect = "";
    document.head.append(link);
  }
  link.href = origin;
}

let prefetchedHeadKey = "";

/**
 * Warm the head of the next video with a detached metadata-only element:
 * the browser fetches just the front of the file (where faststart parks
 * the index) over the same authorized media route used for playback, so
 * switching starts from a warm connection and cache. Only one element
 * ever exists, a data-saver connection is respected, and the same target
 * is never warmed twice.
 */
export function prefetchMediaHead(url: string, key: string): void {
  if (!url || key === prefetchedHeadKey) return;
  const connection = (navigator as Navigator & { connection?: { saveData?: boolean } }).connection;
  if (connection?.saveData) return;
  prefetchedHeadKey = key;
  document.querySelector("#nextVideoPrefetch")?.remove();
  const warm = document.createElement("video");
  warm.id = "nextVideoPrefetch";
  warm.preload = "metadata";
  warm.muted = true;
  warm.hidden = true;
  warm.src = url;
  document.body.append(warm);
}

/** Append the proxy-forcing marker the media routes honour (`?proxy=1`). */
export function proxyForcedUrl(url: string): string {
  return url + (url.includes("?") ? "&" : "?") + "proxy=1";
}

/** One playable media identity (X10): video id + media key + optional playback. */
export interface PlayerMedia {
  videoId: string;
  mediaKey: string;
  playback: PlayerPlaybackInfo | null;
}

/** Decode `{ id, media_key, playback? }` (the AppVideo shape the pages hold). */
export function decodePlayerMedia(value: unknown): PlayerMedia | null {
  if (!isRecord(value)) return null;
  const videoId = readNonEmptyString(value.id);
  const mediaKey = readNonEmptyString(value.media_key);
  if (!videoId || !mediaKey) return null;
  const playback = value.playback === undefined ? null : decodePlayerPlaybackInfo(value.playback);
  return { videoId, mediaKey, playback };
}

/** Media identity comparison for source handling (app.ts:1973, current() at :1926-1927). */
export function sameMediaIdentity(a: PlayerMedia | null | undefined, b: PlayerMedia | null | undefined): boolean {
  return Boolean(a && b && a.videoId === b.videoId && a.mediaKey === b.mediaKey);
}

/** Legacy original-format fallback URL (app.ts:1917). */
export function originalMediaUrl(videoId: string, mediaKey: string): string {
  return `/media/${videoId}?v=${encodeURIComponent(mediaKey)}`;
}

/** Legacy probe mime default (app.ts:1918). */
export const WEBM_PROBE_MIME = 'video/webm; codecs="vp9, opus"';

/**
 * Envelope lookup seam (X27): pages wire this to the update-notice service's
 * non-destructive `restorePosition(playerId, sourceHash)` and hand the
 * service's `consumeResume` to `onResumeApplied`, so an entry is spent only
 * after the seek was actually applied (legacy consume-after-apply ordering).
 * The player still re-verifies id + source + validity through core/playerResume
 * before any seek.
 */
export type ResumeLookup = (playerId: string, sourceHash: string) => Promise<ResumePosition | null>;

/** Minimal update-notice surface used on media network loss (app.ts:1955-1958). */
export interface UnavailableNoticer {
  noteUnavailable(): void;
}

/** Playback lifecycle readback driven purely by media events (§5.2). */
export type PlaybackReadiness = "idle" | "waiting" | "playing" | "paused" | "ended" | "blocked";
