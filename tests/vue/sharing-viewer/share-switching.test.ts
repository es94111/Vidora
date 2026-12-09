/**
 * Folder selection + per-scope isolation — S07/S13/X10 (share.ts:1247-1300,
 * :371-398 clearMedia, ask guards).
 *
 * Switching videos must clear the previous video's captions, snapshot,
 * chapters and conversation (A→B→A isolation), and a late response from the
 * old video/share must never write into the new scope (X10/Q04/Q12).
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { mount } from "@vue/test-utils";
import ShareFolderSidebar from "@/features/sharing/viewer/ShareFolderSidebar.vue";
import { askResultFixture, createHarness, folderFixture, httpFailure, viewFixture } from "./helpers";
import type { ShareAskResult, ShareViewerCaptions, ShareViewerView } from "@/features/sharing/types";
import { SHARE_VIEWER_COPY } from "@/features/sharing/viewer/viewerCopy";
import type { ChapterPayload } from "@/adapters/classicEngines";

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

function captionsOf(videoId: string): ShareViewerCaptions {
  return {
    enabled: true,
    videoId,
    revision: 1,
    preferenceScope: { share_id: "share-1", video_id: videoId },
    schema: { fields: [], groups: [] },
    durationMs: 60_000,
    settings: { caption_mode: "bilingual" },
    segments: [{ start_ms: 0, end_ms: 1000, source_text: "hello", translated_text: "你好" }],
    translationCues: [],
    layout: null,
  };
}

function chaptersOf(): ChapterPayload {
  return {
    enabled: true,
    chapters: [{ title: "開場", points: [], start_ms: 0, end_ms: 1000 }],
  };
}

function viewWithExtras(id: string): ShareViewerView {
  return viewFixture(id, {
    captions: captionsOf(id),
    chapters: chaptersOf(),
  });
}

interface Deferred<T> {
  promise: Promise<T>;
  resolve: (value: T) => void;
  reject: (cause: unknown) => void;
}

function deferred<T>(): Deferred<T> {
  let resolve: (value: T) => void = () => undefined;
  let reject: (cause: unknown) => void = () => undefined;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

describe("S07 folder selection", () => {
  it("renders guest video titles, durations, and progress without constraining the list row", async () => {
    const harness = createHarness({
      handlers: {
        open: () => Promise.resolve({ folderSelected: true, folder: folderFixture(), view: null }),
      },
    });
    await harness.state.initialize();
    await vi.advanceTimersByTimeAsync(0);
    const wrapper = mount(ShareFolderSidebar, {
      props: { state: harness.state, expanded: true, narrow: false },
    });

    const rows = wrapper.findAll('[data-testid="share-video-row"]');
    expect(rows).toHaveLength(2);
    expect(wrapper.get(".share-video-row-wrap").classes()).not.toContain("nav-video");
    expect(rows[0]?.find(".share-video-title").text()).toBe("影片 A");
    expect(rows[0]?.find(".share-video-duration").text()).toBe("1:00");
    expect(rows[1]?.find(".share-video-duration").text()).toBe("2:00");
    expect(rows[1]?.find(".share-video-progress").text()).toBe("上次 0:20");
    wrapper.unmount();
  });

  it("switches per video with per-video endpoint scoping and list selection", async () => {
    const harness = createHarness({
      handlers: {
        open: () => Promise.resolve({ folderSelected: true, folder: folderFixture(), view: null }),
        view: (videoId) => Promise.resolve(viewWithExtras(videoId)),
      },
    });
    await harness.state.initialize();
    await vi.advanceTimersByTimeAsync(0);
    expect(harness.state.folderMode.value).toBe(true);
    expect(harness.state.videos.value.map((item) => item.id)).toEqual(["video-a", "video-b"]);

    await harness.state.selectFolderVideo("video-b");
    expect(harness.state.view.value?.id).toBe("video-b");
    expect(harness.state.rows.value.find((row) => row.id === "video-b")?.selected).toBe(true);
    expect(harness.state.rows.value.find((row) => row.id === "video-a")?.selected).toBe(false);
    // Watch + progress endpoints scope to the selected video (S07).
    expect(harness.state.watchTarget.value?.videoId).toBe("video-b");
    expect(harness.state.watchTarget.value?.url).toBe("/s/tok-test/videos/video-b/watch");
    expect(harness.calls.some((call) => call.action === "videos/video-b/progress")).toBe(true);
  });

  it("marks a saved position as 已看完 and shows 上次 for partial progress", async () => {
    const harness = createHarness({
      handlers: {
        open: () => Promise.resolve({
          folderSelected: true,
          folder: folderFixture({
            videos: [
              { id: "video-a", title: "A", translatedTitle: null, durationMs: 60_000, positionMs: 59_000 },
              { id: "video-b", title: "B", translatedTitle: null, durationMs: 120_000, positionMs: 20_000 },
              { id: "video-c", title: "C", translatedTitle: null, durationMs: 60_000, positionMs: null },
            ],
          }),
          view: null,
        }),
      },
    });
    await harness.state.initialize();
    await vi.advanceTimersByTimeAsync(0);
    const rows = harness.state.rows.value;
    expect(rows.find((row) => row.id === "video-a")?.progressState).toBe("completed");
    expect(rows.find((row) => row.id === "video-a")?.progressLabel).toBe("✓ 已看完");
    expect(rows.find((row) => row.id === "video-b")?.progressState).toBe("partial");
    expect(rows.find((row) => row.id === "video-b")?.progressLabel).toBe("上次 0:20");
    expect(rows.find((row) => row.id === "video-c")?.progressState).toBe("none");
  });

  it("discards a stale selection response after the scope moved on (X10/S07)", async () => {
    const slow = deferred<ShareViewerView | null>();
    let resolveTarget: Deferred<ShareViewerView | null> | null = slow;
    const harness = createHarness({
      handlers: {
        open: () => Promise.resolve({ folderSelected: true, folder: folderFixture(), view: null }),
        view: () => {
          const target = resolveTarget;
          resolveTarget = null;
          return target ? target.promise : Promise.resolve(viewFixture("video-b"));
        },
      },
    });
    await harness.state.initialize();
    await vi.advanceTimersByTimeAsync(0);

    const pending = harness.state.selectFolderVideo("video-a");
    // The share dies while the selection response is still in flight.
    harness.state.stopPlayback("測試停止");
    slow.resolve(viewWithExtras("video-a"));
    await pending;
    expect(harness.state.view.value).toBeNull();
    expect(harness.state.playbackVisible.value).toBe(false);
    expect(harness.state.statusText.value).toBe("觀看已停止。");
  });

  it("shows pending selection immediately and lets the last click win", async () => {
    const gate = deferred<ShareViewerView | null>();
    const requested: string[] = [];
    const harness = createHarness({
      handlers: {
        open: () => Promise.resolve({ folderSelected: true, folder: folderFixture(), view: null }),
        view: (videoId) => {
          requested.push(videoId);
          return requested.length === 1 ? gate.promise : Promise.resolve(viewFixture(videoId));
        },
      },
    });
    await harness.state.initialize();
    await vi.advanceTimersByTimeAsync(0);

    const first = harness.state.selectFolderVideo("video-a");
    expect(harness.state.pendingVideoId.value).toBe("video-a");
    expect(await harness.state.selectFolderVideo("video-a")).toBe(false);
    const second = harness.state.selectFolderVideo("video-b");
    expect(harness.state.pendingVideoId.value).toBe("video-b");
    await expect(second).resolves.toBe(true);
    gate.resolve(viewWithExtras("video-a"));
    await expect(first).resolves.toBe(false);
    expect(requested).toEqual(["video-a", "video-b"]);
    expect(harness.state.view.value?.id).toBe("video-b");
    expect(harness.state.pendingVideoId.value).toBeNull();
  });
});

describe("S13 per-scope isolation (captions / chapters / conversation)", () => {
  it("clears A's captions, chapters and conversation before B renders", async () => {
    const harness = createHarness({
      handlers: {
        open: () => Promise.resolve({ folderSelected: true, folder: folderFixture(), view: null }),
        view: (videoId) => Promise.resolve(viewWithExtras(videoId)),
      },
    });
    await harness.state.initialize();
    await vi.advanceTimersByTimeAsync(0);
    await harness.state.selectFolderVideo("video-a");
    expect(harness.state.captions.value?.videoId).toBe("video-a");
    expect(harness.state.chapters.value).not.toBeNull();
    // A conversation + a pinned ask frame on video A (Q06/X22's fixed
    // {video, moment, image} triple — the payload's saved turns).
    harness.ask.applyAi({
      enabled: true,
      visionAvailable: true,
      notice: null,
      webSearch: { available: false, label: null },
      anonymous: null,
      memory: { enabled: true, authenticated: false, scope: "guest" },
      messages: [{ role: "assistant", content: "A 的回答", sources: [], webSources: [], context: {}, metadata: { model: null } }],
    });
    expect(harness.ask.turns.value).toHaveLength(1);
    harness.ask.capturePinnedFrame();
    expect(harness.frame.pinned).toBe(12_000);

    await harness.state.selectFolderVideo("video-b");
    // S13/X10: nothing of A survives into B's scope — including the pinned
    // frame: B's question must never carry A's canvas/time (Q06/X22).
    expect(harness.state.captions.value?.videoId).toBe("video-b");
    expect(harness.ask.turns.value).toHaveLength(0);
    expect(harness.frame.pinned).toBeNull();
    expect(harness.frame.captureFrame()).toEqual({ dataUrl: "data:image/jpeg;base64,live", timeMs: 34_000 });
    // share.ts:405-406 + :792 — the page-owned notices clear with the media.
    expect(harness.noticesCleared).toBeGreaterThan(0);
  });

  it("clears the pinned frame and page notices through stopPlayback/reset (share.ts:371-398)", async () => {
    const harness = createHarness({
      handlers: {
        open: () => Promise.resolve({ folderSelected: false, folder: null, view: viewFixture("video-a") }),
      },
    });
    await harness.state.initialize();
    harness.ask.applyAi({
      enabled: true, visionAvailable: true, notice: null, webSearch: null,
      anonymous: null, memory: null, messages: null,
    });
    harness.ask.capturePinnedFrame();
    expect(harness.frame.pinned).toBe(12_000);
    const syncsBefore = harness.frame.syncs;

    harness.state.stopPlayback("測試停止");
    // reset() → clearMedia (share.ts:394-395): the pinned frame dies with the
    // media and the ask preview is re-synced like removeFrame's cleanup.
    expect(harness.frame.pinned).toBeNull();
    expect(harness.frame.captureFrame()).toEqual({ dataUrl: "data:image/jpeg;base64,live", timeMs: 34_000 });
    expect(harness.frame.syncs).toBeGreaterThan(syncsBefore);
    expect(harness.noticesCleared).toBeGreaterThan(0);
  });

  it("drops a late Ask response after the viewer switched videos (Q04/X10)", async () => {
    const slow = deferred<ShareAskResult>();
    let target: Deferred<ShareAskResult> | null = slow;
    const harness = createHarness({
      handlers: {
        open: () => Promise.resolve({ folderSelected: true, folder: folderFixture(), view: null }),
        view: (videoId) => Promise.resolve(viewFixture(videoId)),
        ask: () => {
          const pending = target;
          target = null;
          return pending ? pending.promise : Promise.resolve(askResultFixture({ answer: "B 的回答" }));
        },
      },
    });
    await harness.state.initialize();
    await vi.advanceTimersByTimeAsync(0);
    await harness.state.selectFolderVideo("video-a");
    harness.ask.applyAi({
      enabled: true,
      visionAvailable: false,
      notice: null,
      webSearch: null,
      anonymous: null,
      memory: null,
      messages: null,
    });

    const asking = harness.ask.submit("A 的問題");
    await Promise.resolve();
    await harness.state.selectFolderVideo("video-b");
    slow.resolve(askResultFixture({ answer: "A 的遲到回答" }));
    await asking;
    const texts = harness.ask.turns.value.map((turn) => turn.content);
    expect(texts).not.toContain("A 的遲到回答");
    expect(texts).not.toContain("A 的問題");
  });

  it("keeps A→B→A transcript isolation per video scope", async () => {
    const perVideo: Record<string, ShareAskResult> = {
      "video-a": askResultFixture({
        answer: "A 的回答",
        messages: [
          { role: "user", content: "A 問題", sources: [], webSources: [], context: {}, metadata: { model: null } },
          { role: "assistant", content: "A 的回答", sources: [], webSources: [], context: {}, metadata: { model: null } },
        ],
      }),
      "video-b": askResultFixture({
        answer: "B 的回答",
        messages: [
          { role: "user", content: "B 問題", sources: [], webSources: [], context: {}, metadata: { model: null } },
          { role: "assistant", content: "B 的回答", sources: [], webSources: [], context: {}, metadata: { model: null } },
        ],
      }),
    };
    const ai = {
      enabled: true, visionAvailable: false, notice: null, webSearch: null,
      anonymous: null, memory: null, messages: null,
    };
    const harness = createHarness({
      handlers: {
        open: () => Promise.resolve({ folderSelected: true, folder: folderFixture(), view: null }),
        view: (videoId) => Promise.resolve(viewFixture(videoId)),
        ask: (videoId) => Promise.resolve(perVideo[videoId ?? ""]),
      },
    });
    await harness.state.initialize();
    await vi.advanceTimersByTimeAsync(0);

    await harness.state.selectFolderVideo("video-a");
    harness.ask.applyAi(ai);
    await harness.ask.submit("A 問題");
    const askedA = harness.calls.filter((call) => call.action === "videos/video-a/ai");
    expect(askedA).toHaveLength(1);
    expect(harness.ask.turns.value.map((turn) => turn.content)).toEqual(["A 問題", "A 的回答"]);

    await harness.state.selectFolderVideo("video-b");
    harness.ask.applyAi(ai);
    await harness.ask.submit("B 問題");
    expect(harness.ask.turns.value.map((turn) => turn.content)).toEqual(["B 問題", "B 的回答"]);

    // Back to A: the saved conversation is per share×video — no bleed either way.
    await harness.state.selectFolderVideo("video-a");
    harness.ask.applyAi({
      ...ai,
      messages: [
        { role: "user", content: "A 問題", sources: [], webSources: [], context: {}, metadata: { model: null } },
        { role: "assistant", content: "A 的回答", sources: [], webSources: [], context: {}, metadata: { model: null } },
      ],
    });
    expect(harness.ask.turns.value.map((turn) => turn.content)).toEqual(["A 問題", "A 的回答"]);
    expect(harness.ask.turns.value.map((turn) => turn.content)).not.toContain("B 的回答");
  });

  it("resets every scope when the share dies and the page re-initializes (S13)", async () => {
    let dead = false;
    const harness = createHarness({
      handlers: {
        open: () => (dead
          ? Promise.reject(httpFailure(410, "這個分享連結已無法使用。"))
          : Promise.resolve({ folderSelected: false, folder: null, view: viewFixture("video-a") })),
      },
    });
    await harness.state.initialize();
    harness.ask.applyAi({
      enabled: true, visionAvailable: true, notice: null, webSearch: null,
      anonymous: null,
      memory: { enabled: true, authenticated: true, scope: "viewer" },
      messages: [{ role: "user", content: "舊分享問題", sources: [], webSources: [], context: {}, metadata: { model: null } }],
    });
    expect(harness.ask.turns.value).toHaveLength(1);
    harness.ask.capturePinnedFrame();
    expect(harness.frame.pinned).toBe(12_000);

    // 授權失效後重新開啟（retry 入口）→ 前一個分享的狀態全部清空。
    dead = true;
    await harness.state.initialize();
    expect(harness.ask.turns.value).toHaveLength(0);
    expect(harness.frame.pinned).toBeNull();
    expect(harness.state.view.value).toBeNull();
    expect(harness.state.viewerEmail.value).toBe("");
    expect(harness.state.captions.value).toBeNull();
    expect(harness.state.chapters.value).toBeNull();
    expect(harness.state.playbackVisible.value).toBe(false);
    expect(harness.state.statusText.value).toBe(SHARE_VIEWER_COPY.notUnlocked);
    expect(harness.state.errorText.value).toBe("這個分享連結已無法使用。");
  });
});
