/**
 * Share Ask AI — Q01-Q12 (share.ts:1573-2153, S08/S11).
 *
 * Model-level behaviour of the viewer conversation: suggestions never call
 * the AI, one submit = exactly one request with the legacy `request_id`/
 * history contract, stop is a *server-side* cancel (X11/Q03), stale responses
 * are dropped on scope/sequence changes (Q04/Q05/Q12), quota/blocking copy
 * follows the backend result (Q07/Q08), and the pinned frame travels with its
 * fixed moment (Q06/X22).
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  askResultFixture,
  createHarness,
  httpFailure,
  memoryFixture,
  viewFixture,
} from "./helpers";
import { SHARE_VIEWER_COPY } from "@/features/sharing/viewer/viewerCopy";
import type { ShareAskResult, ShareViewerAiInfo } from "@/features/sharing/types";

function aiFixture(overrides: Partial<ShareViewerAiInfo> = {}): ShareViewerAiInfo {
  return {
    enabled: true,
    visionAvailable: false,
    notice: null,
    webSearch: { available: false, label: null },
    anonymous: { configured: true, used: 1, limit: 3, remaining: 2 },
    memory: memoryFixture("guest"),
    messages: null,
    ...overrides,
  };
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

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe("Q01 — starters never call the AI; one submit = one request", () => {
  it("keeps the panel silent until a question is sent and sends exactly once", async () => {
    const harness = createHarness();
    await harness.state.initialize();
    harness.ask.applyAi(aiFixture());
    expect(harness.calls.filter((call) => call.action === "ai")).toEqual([]);

    await harness.ask.submit("請簡介這部影片的核心內容與重點");
    const asks = harness.calls.filter((call) => call.action === "ai");
    expect(asks).toHaveLength(1);
    expect((asks[0].body as { question?: string }).question).toBe("請簡介這部影片的核心內容與重點");
  });

  it("ignores empty and over-long questions without any request (legacy guards)", async () => {
    const harness = createHarness();
    await harness.state.initialize();
    harness.ask.applyAi(aiFixture());
    await harness.ask.submit("   ");
    await harness.ask.submit("x".repeat(2001));
    expect(harness.calls.filter((call) => call.action === "ai")).toEqual([]);
    expect(harness.ask.noticeText.value).toBe(SHARE_VIEWER_COPY.askTooLong);
  });
});

describe("Q08 — request contract and dedup", () => {
  it("carries request_id + the last ten turns and keeps the 409 contract", async () => {
    let duplicate = false;
    const harness = createHarness({
      handlers: {
        ask: () => (duplicate
          ? Promise.reject(httpFailure(409, "這個提問已重複送出。"))
          : Promise.resolve(askResultFixture({ answer: "回答一" }))),
      },
    });
    await harness.state.initialize();
    harness.ask.applyAi(aiFixture({
      messages: Array.from({ length: 12 }, (_, index) => ({
        role: index % 2 === 0 ? "user" : "assistant",
        content: `第 ${index} 則`,
        sources: [], webSources: [], context: {}, metadata: { model: null },
      })),
    }));
    await harness.ask.submit("新問題");
    const body = harness.calls.find((call) => call.action === "ai")?.body as {
      requestId?: string;
      history?: { role: string; content: string }[];
    };
    expect(body.requestId).toBe("req-fixed");
    expect(body.history).toHaveLength(10);
    expect(body.history?.[0].content).toBe("第 2 則");

    duplicate = true;
    await harness.ask.submit("再問一次");
    expect(harness.ask.noticeText.value).toBe(SHARE_VIEWER_COPY.askDuplicate);
    // No automatic re-send (5.3: inference is never blindly retried).
    expect(harness.calls.filter((call) => call.action === "ai")).toHaveLength(2);
  });
});

describe("Q03/X11 — stop is a server-side cancel and late answers stay dead", () => {
  it("posts ai/stop with the request id and drops the late response", async () => {
    const slow = deferred<ShareAskResult>();
    const harness = createHarness({
      handlers: {
        ask: () => slow.promise,
      },
    });
    await harness.state.initialize();
    harness.ask.applyAi(aiFixture());

    const asking = harness.ask.submit("長問題");
    await Promise.resolve();
    expect(harness.ask.busy.value).toBe(true);
    expect(harness.ask.turns.value.some((turn) => turn.pending)).toBe(true);

    await harness.ask.stop();
    expect(harness.ask.busy.value).toBe(false);
    expect(harness.ask.turns.value.some((turn) => turn.pending)).toBe(false);
    const stops = harness.calls.filter((call) => call.action === "ai/stop");
    expect(stops).toHaveLength(1);
    expect(stops[0].body).toEqual({ request_id: "req-fixed", keepalive: false });
    expect(harness.ask.noticeText.value).toBe(SHARE_VIEWER_COPY.askStopRequested);

    slow.resolve(askResultFixture({ answer: "遲到的回答" }));
    await asking;
    expect(harness.ask.turns.value.map((turn) => turn.content)).not.toContain("遲到的回答");
  });

  it("clearing mid-generation fires the keepalive cancel and DELETEs the memory (Q05)", async () => {
    const slow = deferred<ShareAskResult>();
    const harness = createHarness({
      handlers: {
        ask: () => slow.promise,
      },
    });
    await harness.state.initialize();
    harness.ask.applyAi(aiFixture({ memory: memoryFixture("guest") }));

    const asking = harness.ask.submit("長問題");
    await Promise.resolve();
    await harness.ask.clearHistory();
    // share.ts:1914-1915 — clearing mid-generation first runs the awaited
    // server-side stop (exactly once), then wipes the conversation.
    expect(harness.calls.filter((call) => call.action === "ai/stop")).toHaveLength(1);
    expect(harness.calls.filter((call) => call.action === "ai/stop")[0].body).toEqual({
      request_id: "req-fixed",
      keepalive: false,
    });
    expect(harness.calls.some((call) => call.method === "DELETE")).toBe(true);
    expect(harness.ask.turns.value).toEqual([]);
    expect(harness.ask.noticeText.value).toBe(SHARE_VIEWER_COPY.askClearedScoped);

    slow.resolve(askResultFixture({ answer: "遲到的回答", messages: [
      { role: "assistant", content: "遲到的回答", sources: [], webSources: [], context: {}, metadata: { model: null } },
    ] }));
    await asking;
    // Q05 — nothing resurrects into the cleared conversation.
    expect(harness.ask.turns.value).toEqual([]);
  });

  it("fires the fire-and-forget cancel when clearing without a stop step (clearMedia path)", async () => {
    const slow = deferred<ShareAskResult>();
    const harness = createHarness({
      handlers: {
        ask: () => slow.promise,
      },
    });
    await harness.state.initialize();
    harness.ask.applyAi(aiFixture());
    const asking = harness.ask.submit("長問題");
    await Promise.resolve();
    // share.ts:1896-1903 — clearAsk() during a video switch cancels with a
    // keepalive fire-and-forget (the viewer is leaving the page context).
    harness.ask.clear();
    expect(harness.calls.filter((call) => call.action === "ai/stop")[0].body).toEqual({
      request_id: "req-fixed",
      keepalive: true,
    });
    slow.resolve(askResultFixture({ answer: "遲到" }));
    await asking;
    expect(harness.ask.turns.value).toEqual([]);
  });

  it("keeps the anonymous clear copy when no server memory exists (Q09)", async () => {
    const harness = createHarness();
    await harness.state.initialize();
    harness.ask.applyAi(aiFixture({ memory: memoryFixture("anonymous") }));
    await harness.ask.clearHistory();
    expect(harness.calls.some((call) => call.method === "DELETE")).toBe(false);
    expect(harness.ask.noticeText.value).toBe(SHARE_VIEWER_COPY.askCleared);
  });
});

describe("Q12/X10 — scope changes invalidate in-flight answers", () => {
  it("drops a response that arrives after the share was stopped", async () => {
    const slow = deferred<ShareAskResult>();
    const harness = createHarness({
      handlers: {
        ask: () => slow.promise,
      },
    });
    await harness.state.initialize();
    harness.ask.applyAi(aiFixture());
    const asking = harness.ask.submit("問題");
    await Promise.resolve();
    harness.state.stopPlayback("分享已停止");
    slow.resolve(askResultFixture({ answer: "不該出現" }));
    await asking;
    expect(harness.ask.turns.value).toEqual([]);
    expect(harness.ask.busy.value).toBe(false);
  });
});

describe("Q07 — capability and backend outcomes are presented verbatim", () => {
  it("does nothing while the share's AI is disabled (S08: no bypass)", async () => {
    const harness = createHarness();
    await harness.state.initialize();
    harness.ask.applyAi(null);
    await harness.ask.submit("偷偷問");
    expect(harness.calls.filter((call) => call.action === "ai")).toEqual([]);
  });

  it("blocks further questions on 403/429 with the backend message and never retries", async () => {
    let attempts = 0;
    const harness = createHarness({
      handlers: {
        ask: () => {
          attempts += 1;
          return Promise.reject(httpFailure(429, "匿名額度已用完。"));
        },
      },
    });
    await harness.state.initialize();
    harness.ask.applyAi(aiFixture());
    await harness.ask.submit("第一題");
    expect(harness.ask.noticeText.value).toBe("匿名額度已用完。");
    expect(harness.ask.blocked.value).toBe("匿名額度已用完。");
    await harness.ask.submit("第二題");
    expect(attempts).toBe(1);
    expect(harness.ask.noticeText.value).toBe("匿名額度已用完。");
  });

  it("blocks on 401/400 after showing the mapped message", async () => {
    const harness = createHarness({
      handlers: {
        ask: () => Promise.reject(httpFailure(400, "問題格式不正確。")),
      },
    });
    await harness.state.initialize();
    harness.ask.applyAi(aiFixture());
    await harness.ask.submit("第一題");
    expect(harness.ask.noticeText.value).toBe(SHARE_VIEWER_COPY.askIncomplete("問題格式不正確。"));
    expect(harness.ask.blocked.value).toBe("問題格式不正確。");
  });

  it("renders the anonymous quota line with the legacy copy (Q07)", async () => {
    const harness = createHarness();
    await harness.state.initialize();
    harness.ask.applyAi(aiFixture());
    expect(harness.ask.quotaLine.value).toBe(SHARE_VIEWER_COPY.askQuotaAnonymous(2, 3));

    harness.ask.applyAi(aiFixture({
      anonymous: { configured: false, used: null, limit: null, remaining: null },
    }));
    expect(harness.ask.quotaLine.value).toBe(SHARE_VIEWER_COPY.askQuotaClosed);

    harness.ask.applyAi(aiFixture({ memory: memoryFixture("viewer") }));
    expect(harness.ask.quotaLine.value).toBe("");
  });
});

describe("Q06/X22 — the pinned frame travels with its fixed moment", () => {
  it("sends the pinned moment until the attachment is removed", async () => {
    const harness = createHarness();
    await harness.state.initialize();
    harness.ask.applyAi(aiFixture({ visionAvailable: true }));

    harness.ask.capturePinnedFrame();
    expect(harness.frame.pinned).toBe(12_000);
    expect(harness.ask.includeFrame.value).toBe(true);
    expect(harness.ask.timeBadge.value.text).toBe("固定 0:12");
    expect(harness.ask.timeBadge.value.pinned).toBe(true);

    await harness.ask.submit("看看畫面");
    const body = harness.calls.find((call) => call.action === "ai")?.body as {
      snapshotTimeMs?: number;
      frameDataUrl?: string;
    };
    expect(body.snapshotTimeMs).toBe(12_000);
    expect(body.frameDataUrl).toBe("data:image/jpeg;base64,pinned");

    // 移除畫面附件 → live mode, no image, live moment.
    harness.ask.removeFrame();
    expect(harness.frame.pinned).toBeNull();
    expect(harness.ask.timeBadge.value.pinned).toBe(false);
    harness.ask.applyAi(aiFixture({ visionAvailable: true }));
    await harness.ask.submit("再一題");
    const second = harness.calls.filter((call) => call.action === "ai")[1].body as {
      snapshotTimeMs?: number;
      frameDataUrl?: string;
    };
    expect(second.snapshotTimeMs).toBe(34_000);
  });

  it("skips the frame with the legacy notice when capture fails (still asks)", async () => {
    const harness = createHarness();
    await harness.state.initialize();
    harness.ask.applyAi(aiFixture({ visionAvailable: true }));
    harness.frame.failCapture = true;
    await harness.ask.submit("問題");
    const body = harness.calls.find((call) => call.action === "ai")?.body as { frameDataUrl?: string };
    expect(body.frameDataUrl).toBeUndefined();
    expect(harness.ask.turns.value.map((turn) => turn.content)).toContain("問題");
  });

  it("keeps the model name without any usage counts (V03/Q02)", async () => {
    const harness = createHarness({
      handlers: {
        ask: () => Promise.resolve(askResultFixture({
          answer: "回答",
          metadata: { model: { modelId: "model-x", provider: null } },
        })),
      },
    });
    await harness.state.initialize();
    harness.ask.applyAi(aiFixture());
    await harness.ask.submit("問題");
    const answer = harness.ask.turns.value.find((turn) => turn.role === "assistant");
    expect(answer?.metadata.model?.modelId).toBe("model-x");
  });
});

describe("S11 — viewer scoping", () => {
  it("routes folder questions to the selected video's endpoint only", async () => {
    const harness = createHarness({
      handlers: {
        open: () => Promise.resolve({
          folderSelected: true,
          folder: {
            title: "資料夾",
            videos: [{ id: "video-a", title: "A", translatedTitle: null, durationMs: 60_000, positionMs: null }],
            expiresAt: null,
            ai: null,
          },
          view: null,
        }),
        view: (videoId) => Promise.resolve(viewFixture(videoId)),
      },
    });
    await harness.state.initialize();
    await vi.advanceTimersByTimeAsync(0);
    await harness.state.selectFolderVideo("video-a");
    harness.ask.applyAi(aiFixture());
    await harness.ask.submit("問題");
    expect(harness.calls.some((call) => call.action === "videos/video-a/ai")).toBe(true);
    expect(harness.calls.some((call) => call.action === "ai")).toBe(false);
  });

  it("stops the whole share when the ask endpoint reports the link is gone (Q12)", async () => {
    const harness = createHarness({
      handlers: {
        ask: () => Promise.reject(httpFailure(410, "這個分享連結已無法使用。")),
      },
    });
    await harness.state.initialize();
    harness.ask.applyAi(aiFixture());
    await harness.ask.submit("問題");
    expect(harness.stopShareReasons).toEqual(["這個分享連結已無法使用。"]);
    expect(harness.state.statusText.value).toBe(SHARE_VIEWER_COPY.stopped);
    expect(harness.state.view.value).toBeNull();
  });
});
