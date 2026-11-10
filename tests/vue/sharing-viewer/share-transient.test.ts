/**
 * Transient-failure matrix — S06/X15 (share.ts:1078-1089 retainDuringReconnect).
 *
 * X15: a temporary deployment blip (5xx / 408 / timeout / offline) must never
 * be treated as a revoked share — the playable content, the view and the play
 * head survive with bounded reconnect copy — while definite refusals stop
 * access and clear the previous content. This is the regression matrix for
 * "all errors funnel into one clearPlayer branch".
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createHarness, createNetworkError, createTimeoutError, httpFailure, viewFixture } from "./helpers";
import { SHARE_VIEWER_COPY } from "@/features/sharing/viewer/viewerCopy";

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

const TRANSIENT_MATRIX: readonly { name: string; failure: () => unknown }[] = [
  { name: "500", failure: () => httpFailure(500, "此分享目前無法觀看，請聯絡影片擁有者。") },
  { name: "502", failure: () => httpFailure(502, "此分享目前無法觀看，請聯絡影片擁有者。") },
  { name: "503", failure: () => httpFailure(503, "此分享目前無法觀看，請聯絡影片擁有者。") },
  { name: "408", failure: () => httpFailure(408, "此分享目前無法觀看，請聯絡影片擁有者。") },
  { name: "timeout", failure: () => createTimeoutError(30_000) },
  { name: "offline", failure: () => createNetworkError() },
];

const PERMANENT_MATRIX: readonly { name: string; failure: () => unknown }[] = [
  { name: "401", failure: () => httpFailure(401, "觀看授權已到期或分享設定已變更，請重新開啟分享連結。") },
  { name: "403", failure: () => httpFailure(403, "目前的 Google 帳號已不在獲准觀看名單。") },
  { name: "404", failure: () => httpFailure(404, "找不到這部分享影片。") },
  { name: "410", failure: () => httpFailure(410, "這個分享連結已無法使用。") },
];

describe("S06/X15 transient failures keep the player and the play head", () => {
  for (const entry of TRANSIENT_MATRIX) {
    it(`status poll ${entry.name}: keeps content + reconnect copy, then recovers`, async () => {
      let fail = true;
      const harness = createHarness({
        handlers: {
          status: () => (fail
            ? Promise.reject(entry.failure())
            : Promise.resolve({ active: true, expires_at: null })),
        },
      });
      await harness.state.initialize();
      expect(harness.state.playbackVisible.value).toBe(true);
      const viewBefore = harness.state.view.value;

      await harness.state.checkStatus();
      // X15: nothing is cleared — the exact legacy reconnect line shows.
      expect(harness.state.statusText.value).toBe(SHARE_VIEWER_COPY.reconnecting);
      expect(harness.state.playbackVisible.value).toBe(true);
      expect(harness.state.view.value).toBe(viewBefore);
      expect(harness.state.active.value).toBe(true);
      expect(harness.unavailable).toBe(1);

      fail = false;
      await harness.state.checkStatus();
      expect(harness.state.statusText.value).toBe(SHARE_VIEWER_COPY.reconnected);
      expect(harness.state.playbackVisible.value).toBe(true);
    });

    it(`folder selection ${entry.name}: keeps the current video playing`, async () => {
      let fail = true;
      const harness = createHarness({
        handlers: {
          open: () => Promise.resolve({ folderSelected: true, folder: folderOf(), view: null }),
          view: (videoId) => (fail && videoId === "video-b"
            ? Promise.reject(entry.failure())
            : Promise.resolve(viewFixture(videoId))),
        },
      });
      await harness.state.initialize();
      await vi.advanceTimersByTimeAsync(0);
      expect(harness.state.playbackVisible.value).toBe(false);

      await harness.state.selectFolderVideo("video-a");
      expect(harness.state.playbackVisible.value).toBe(true);
      const viewBefore = harness.state.view.value;

      fail = true;
      await harness.state.selectFolderVideo("video-b");
      // S06: the failure leaves video A on screen instead of clearing it.
      expect(harness.state.view.value).toBe(viewBefore);
      expect(harness.state.playbackVisible.value).toBe(true);
      expect(harness.state.statusText.value).toBe(SHARE_VIEWER_COPY.reconnecting);
    });
  }
});

describe("S05/X15 permanent refusals stop access and clear content", () => {
  for (const entry of PERMANENT_MATRIX) {
    it(`status poll ${entry.name}: stops polling and drops the old view`, async () => {
      let fail = false;
      const harness = createHarness({
        handlers: {
          status: () => (fail
            ? Promise.reject(entry.failure())
            : Promise.resolve({ active: true, expires_at: null })),
        },
      });
      await harness.state.initialize();
      fail = true;
      await harness.state.checkStatus();
      expect(harness.state.statusText.value).toBe(SHARE_VIEWER_COPY.stopped);
      expect(harness.state.playbackVisible.value).toBe(false);
      expect(harness.state.view.value).toBeNull();
      expect(harness.state.active.value).toBe(false);
      const before = harness.calls.length;
      await vi.advanceTimersByTimeAsync(60_000);
      expect(harness.calls.length).toBe(before);
    });

    it(`folder selection ${entry.name}: stops the share instead of switching`, async () => {
      const harness = createHarness({
        handlers: {
          open: () => Promise.resolve({
            folderSelected: true,
            folder: {
              title: "資料夾",
              videos: [
                { id: "video-a", title: "A", translatedTitle: null, durationMs: 60_000, positionMs: null },
                { id: "video-b", title: "B", translatedTitle: null, durationMs: 60_000, positionMs: null },
              ],
              expiresAt: null,
              ai: null,
            },
            view: null,
          }),
          view: (videoId) => (videoId === "video-b"
            ? Promise.reject(entry.failure())
            : Promise.resolve(viewFixture(videoId))),
        },
      });
      await harness.state.initialize();
      await vi.advanceTimersByTimeAsync(0);
      await harness.state.selectFolderVideo("video-a");
      expect(harness.state.playbackVisible.value).toBe(true);
      await harness.state.selectFolderVideo("video-b");
      expect(harness.state.statusText.value).toBe(SHARE_VIEWER_COPY.stopped);
      expect(harness.state.view.value).toBeNull();
      expect(harness.state.playbackVisible.value).toBe(false);
    });
  }
});

function folderOf(): {
  title: string;
  videos: { id: string; title: string; translatedTitle: null; durationMs: number; positionMs: null }[];
  expiresAt: null;
  ai: null;
} {
  return {
    title: "資料夾",
    videos: [
      { id: "video-a", title: "A", translatedTitle: null, durationMs: 60_000, positionMs: null },
      { id: "video-b", title: "B", translatedTitle: null, durationMs: 60_000, positionMs: null },
    ],
    expiresAt: null,
    ai: null,
  };
}
