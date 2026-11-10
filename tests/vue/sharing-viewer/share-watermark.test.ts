/**
 * Viewer watermark — S09 (share.ts:1067-1077, :2283-2294).
 *
 * Content composition, the four-corner rotation and the native-fullscreen
 * guard: exactly one rotation timer drives the overlay, and a watermarked
 * share never keeps native video fullscreen (the wrapper fullscreen keeps the
 * watermark visible).
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  shouldBlockNativeFullscreen,
  watermarkCorner,
  watermarkText,
  WATERMARK_CORNERS,
  type NativeFullscreenState,
} from "@/features/sharing/viewer/watermark";
import { createHarness, viewFixture } from "./helpers";
import { SHARE_VIEWER_COPY } from "@/features/sharing/viewer/viewerCopy";

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

const noNative: NativeFullscreenState = {
  beganNative: false,
  documentFullscreenIsVideo: false,
  webkitFullscreenIsVideo: false,
  presentationModeFullscreen: false,
  displayingFullscreen: false,
};

describe("watermark rendering (share.ts:1071-1074)", () => {
  it("composes the three legacy lines with the default text", () => {
    expect(watermarkText(
      { enabled: true, text: null, viewer: null },
      null,
      "2026/01/02 03:04:05 UTC+8",
    )).toBe(["僅供授權觀看", "2026/01/02 03:04:05 UTC+8"].join("\n"));
    expect(watermarkText(
      { enabled: true, text: "僅供 A 使用", viewer: "a@b.c" },
      "a@b.c",
      "2026/01/02 03:04:05 UTC+8",
    )).toBe(["僅供 A 使用", "a@b.c", "2026/01/02 03:04:05 UTC+8"].join("\n"));
  });

  it("rotates through the four legacy corners in order", () => {
    expect([0, 1, 2, 3, 4].map((position) => watermarkCorner(position))).toEqual([
      "top-left", "top-right", "middle-right", "middle-left", "top-left",
    ]);
    expect(WATERMARK_CORNERS).toHaveLength(4);
  });
});

describe("S09 native fullscreen guard", () => {
  it("blocks every native-video fullscreen flavor while the watermark is on", () => {
    const watermark = { enabled: true, text: null, viewer: null };
    expect(shouldBlockNativeFullscreen(watermark, true, { ...noNative, beganNative: true })).toBe(true);
    expect(shouldBlockNativeFullscreen(watermark, true, { ...noNative, documentFullscreenIsVideo: true })).toBe(true);
    expect(shouldBlockNativeFullscreen(watermark, true, { ...noNative, webkitFullscreenIsVideo: true })).toBe(true);
    expect(shouldBlockNativeFullscreen(watermark, true, { ...noNative, presentationModeFullscreen: true })).toBe(true);
    expect(shouldBlockNativeFullscreen(watermark, true, { ...noNative, displayingFullscreen: true })).toBe(true);
  });

  it("allows native fullscreen without a watermark and never guards an inactive page", () => {
    expect(shouldBlockNativeFullscreen({ enabled: false, text: null, viewer: null }, true, { ...noNative, beganNative: true })).toBe(false);
    expect(shouldBlockNativeFullscreen({ enabled: true, text: null, viewer: null }, false, { ...noNative, beganNative: true })).toBe(false);
    expect(shouldBlockNativeFullscreen(null, true, { ...noNative, beganNative: true })).toBe(false);
    expect(shouldBlockNativeFullscreen({ enabled: true, text: null, viewer: null }, true, noNative)).toBe(false);
  });
});

describe("S09 watermark lifecycle in the view state", () => {
  it("renders the grant's viewer + display time and rotates without stacking timers", async () => {
    const harness = createHarness({
      handlers: {
        open: () => Promise.resolve({
          folderSelected: false,
          folder: null,
          view: viewFixture("video-a", {
            watermark: { enabled: true, text: "僅供授權觀看", viewer: "viewer@x.test" },
          }),
        }),
      },
    });
    await harness.state.initialize();
    expect(harness.state.watermarkVisible.value).toBe(true);
    expect(harness.state.watermarkLine.value).toBe([
      "僅供授權觀看", "viewer@x.test", "2026/01/02 03:04:05 UTC+8",
    ].join("\n"));
    expect(harness.state.watermarkCornerName.value).toBe("top-left");

    // One 10s tick = exactly one rotation step (the single interval).
    await vi.advanceTimersByTimeAsync(10_000);
    expect(harness.state.watermarkCornerName.value).toBe("top-right");
    await vi.advanceTimersByTimeAsync(10_000);
    expect(harness.state.watermarkCornerName.value).toBe("middle-right");
  });

  it("keeps the overlay hidden for shares without a watermark", async () => {
    const harness = createHarness();
    await harness.state.initialize();
    expect(harness.state.watermarkVisible.value).toBe(false);
    expect(harness.state.watermarkLine.value).toBe("");
  });

  it("re-renders the zone immediately on the timezone-aware line", async () => {
    const harness = createHarness({
      handlers: {
        open: () => Promise.resolve({
          folderSelected: false,
          folder: null,
          view: viewFixture("video-a", {
            watermark: { enabled: true, text: "僅供授權觀看", viewer: null },
          }),
        }),
      },
    });
    await harness.state.initialize();
    // The page formats `now` through the timezone service; re-render on demand
    // keeps the line correct after a zone switch (S09 時區切換).
    harness.state.renderWatermark();
    expect(harness.state.watermarkLine.value).toContain("UTC+8");
    expect(harness.state.watermarkLine.value).not.toContain(SHARE_VIEWER_COPY.durationMissing);
  });
});
