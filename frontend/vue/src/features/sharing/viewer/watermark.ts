/**
 * Viewer watermark (S09 — share.ts:1067-1077 `renderWatermark`, :2283-2294
 * `protectWatermarkFullscreen`, :1079 `scheduleExpiry`).
 *
 * The overlay carries three lines — the owner's text (default 僅供授權觀看),
 * the verified viewer identity, and the current display time including the
 * zone — and rotates through the four legacy corners every 10 seconds
 * (share.ts:1468). Exactly one rotation timer may exist at a time (S09): the
 * model owns it and re-renders on demand (view change, timezone change)
 * instead of stacking intervals.
 */
import type { ShareViewerWatermark } from "../types";

/** share.ts:1074 — the fixed rotation order; `position` cycles 0..3. */
export const WATERMARK_CORNERS = ["top-left", "top-right", "middle-right", "middle-left"] as const;
export type WatermarkCorner = (typeof WATERMARK_CORNERS)[number];

/** share.ts:1071-1072 — text composition verbatim. */
export function watermarkText(
  watermark: ShareViewerWatermark,
  viewer: string | null,
  formattedNow: string,
): string {
  return [watermark.text || "僅供授權觀看", viewer || "", formattedNow].filter(Boolean).join("\n");
}

/** share.ts:1074 — corner for this render, advancing the cycle. */
export function watermarkCorner(position: number): WatermarkCorner {
  const index = ((Math.floor(position) % WATERMARK_CORNERS.length) + WATERMARK_CORNERS.length)
    % WATERMARK_CORNERS.length;
  return WATERMARK_CORNERS[index];
}

export interface NativeFullscreenState {
  /** `event.type === "webkitbeginfullscreen"` (share.ts:2285). */
  beganNative: boolean;
  /** `document.fullscreenElement === video`. */
  documentFullscreenIsVideo: boolean;
  /** `document.webkitFullscreenElement === video`. */
  webkitFullscreenIsVideo: boolean;
  /** `video.webkitPresentationMode === "fullscreen"`. */
  presentationModeFullscreen: boolean;
  /** `video.webkitDisplayingFullscreen`. */
  displayingFullscreen: boolean;
}

/**
 * share.ts:2283-2294: while a watermark is required, native video fullscreen
 * must be exited again — the watermarked wrapper fullscreen (or theater mode)
 * is the only allowed fullscreen presentation. Returns true when the page
 * should show the legacy limitation message.
 */
export function shouldBlockNativeFullscreen(
  watermark: ShareViewerWatermark | null,
  active: boolean,
  state: NativeFullscreenState,
): boolean {
  if (!watermark?.enabled || !active) return false;
  return state.beganNative
    || state.documentFullscreenIsVideo
    || state.webkitFullscreenIsVideo
    || state.presentationModeFullscreen
    || state.displayingFullscreen;
}

/** share.ts:938-940 — the native-video fallback is only offered without a watermark. */
export function nativeVideoFullscreenAllowed(watermark: ShareViewerWatermark | null): boolean {
  return !watermark?.enabled;
}
