/**
 * Ask store — Q01–Q12 scope/generation behavior (jsdom), including X11
 * (server-side cancel + late-answer discard), X22/Q06 (fixed snapshot
 * context), Q04 (A→B→A isolation), Q05 (clear must not resurrect) and Q12
 * (identity boundary cleanup).
 *
 * The wire assertions pin the legacy HTTP contract: POST /ask keys
 * (`question`, `frame_data_url`, `google_search`, `snapshot_time_ms`,
 * `history`, `generation_id`), GET/DELETE …/chat and POST
 * /api/chat/generations/{id}/cancel (app.ts call sites per store method).
 */
import { afterEach, describe, expect, it } from "vitest";
import { flushPromises } from "@vue/test-utils";
import { createPinia, setActivePinia, type Pinia } from "pinia";
import { useAskStore , askHistoryWithinBodyLimit } from "@/stores/ask";
import { useCaptionsStore } from "@/stores/captions";
import { useSessionStore } from "@/stores/session";
import type { AskResponseInfo, AppConfigInfo } from "@/api/types";
import { httpFailure } from "../captions/helpers";
import {
  answerResponse,
  appConfig,
  askRequests,
  cancelRequests,
  deferred,
  fakeAskClient,
  fakeFrameSource,
  frameDataUrl,
  historyOf,
  videoDetail,
  type Deferred,
  type FakeAskOptions,
  type FakeFrameControl,
  type RecordedAskRequest,
} from "./helpers";

let pinia: Pinia;
let notices: Array<{ kind: string; message: string }>;

interface Ctx {
  ask: ReturnType<typeof useAskStore>;
  captions: ReturnType<typeof useCaptionsStore>;
  session: ReturnType<typeof useSessionStore>;
  requests: RecordedAskRequest[];
  frame: FakeFrameControl;
}

function setup(options: {
  config?: Partial<AppConfigInfo>;
  withSegments?: boolean;
  client?: FakeAskOptions;
} = {}): Ctx {
  pinia = createPinia();
  setActivePinia(pinia);
  notices = [];
  const session = useSessionStore(pinia);
  session.info = {
    authenticated: true,
    email: "owner@vidora.test",
    displayName: null,
    authEnabled: true,
    adminRole: false,
  };
  session.capabilities = appConfig(options.config ?? {});
  const captions = useCaptionsStore(pinia);
  captions.attach(videoDetail("A", options.withSegments === false ? { segments: [] } : {}));
  const ask = useAskStore(pinia);
  ask.setNotifier((kind, message) => notices.push({ kind, message }));
  const fake = fakeAskClient(options.client ?? {});
  ask.setClient(fake.client);
  const frame = fakeFrameSource("A");
  ask.setFrameSource(frame);
  ask.attach({ id: "A", hasMedia: true, durationMs: 600_000 });
  return { ask, captions, session, requests: fake.requests, frame };
}

afterEach(() => {
  document.body.innerHTML = "";
});

describe("Q08 — 送出只一次；request id 的去重契約", () => {
  it("refuses a second question while one runs; each send carries one generation_id", async () => {
    const gates: Array<Deferred<AskResponseInfo>> = [];
    const { ask, requests } = setup({
      client: {
        answer: () => {
          const gate = deferred<AskResponseInfo>();
          gates.push(gate);
          return gate.promise;
        },
      },
    });
    const first = ask.ask("第一個問題");
    await flushPromises();
    expect(ask.generating).toBe(true);
    const second = await ask.ask("第二個問題");
    expect(second).toBe(false);
    expect(notices.some((item) => item.message.includes("上一個問題還在生成中"))).toBe(true);
    expect(askRequests(requests)).toHaveLength(1);
    gates[0].resolve(answerResponse({ answer: "第一答", messages: [] }));
    expect(await first).toBe(true);
    expect(ask.generating).toBe(false);

    const third = ask.ask("第三個問題");
    await flushPromises();
    const sent = askRequests(requests);
    expect(sent).toHaveLength(2);
    expect(sent[0].body.question).toBe("第一個問題");
    expect(sent[1].body.question).toBe("第三個問題");
    // Every generation id is its own request identity (app.ts:3856-3862).
    expect(typeof sent[0].body.generationId).toBe("string");
    expect(sent[0].body.generationId.length).toBeGreaterThan(0);
    expect(sent[1].body.generationId).not.toBe(sent[0].body.generationId);
    gates[1].resolve(answerResponse({ answer: "第三答", messages: [] }));
    await third;
  });

  it("the ask body keeps the legacy input fields and never sends a live playhead alias", async () => {
    const { ask, requests, frame } = setup();
    frame.setTimeMs(12_000);
    const done = ask.ask("契約檢查");
    await flushPromises();
    const body = askRequests(requests)[0].body as unknown as Record<string, unknown>;
    expect(Object.keys(body).sort()).toEqual(
      ["frameDataUrl", "generationId", "googleSearch", "history", "question", "snapshotTimeMs"].sort(),
    );
    expect(body.snapshotTimeMs).toBe(12_000);
    expect("current_time_ms" in body).toBe(false);
    expect("currentTimeMs" in body).toBe(false);
    await done;
  });

  it("a failed turn can be re-sent with a fresh generation id (重送契約)", async () => {
    let attempt = 0;
    const { ask, requests } = setup({
      client: {
        answer: () => {
          attempt += 1;
          return attempt === 1
            ? Promise.reject(httpFailure(500, "問答服務暫時無法使用"))
            : Promise.resolve(answerResponse({ answer: "第二次成功", messages: [] }));
        },
      },
    });
    expect(await ask.ask("會失敗的問題")).toBe(false);
    expect(await ask.ask("會失敗的問題")).toBe(true);
    const sent = askRequests(requests);
    expect(sent).toHaveLength(2);
    expect(sent[1].body.generationId).not.toBe(sent[0].body.generationId);
  });
});

describe("Q02 — 回答、模型名稱與來源；V03 — 無 token 明細", () => {
  it("keeps the model name, the sources and never a usage count", async () => {
    const { ask, requests } = setup({
      client: {
        answer: () => Promise.resolve(answerResponse({
          answer: "## 重點\n\n在 01:14 出現。",
          sources: [{ start_ms: 74_000, source_text: "原文片段", translated_text: "譯文片段" }],
          web_sources: [{ url: "https://example.test/a", title: "外部資料" }],
          model: { provider: "測試服務", model_id: "test-model-1" },
          usage: { input_tokens: 14_019, output_tokens: 1_089, total_tokens: 15_108 },
          messages: [],
        })),
      },
    });
    await ask.ask("這一段在說什麼？");
    const answer = ask.messages.find((item) => item.role === "assistant");
    expect(answer?.content).toContain("重點");
    expect(answer?.modelId).toBe("test-model-1");
    expect(answer?.sources).toEqual([{ startMs: 74_000, sourceText: "原文片段", translatedText: "譯文片段" }]);
    expect(answer?.webSources).toEqual([{ url: "https://example.test/a", title: "外部資料" }]);
    // The view layer carries no usage numbers at all (V03).
    expect(answer).not.toHaveProperty("usage");
    const rendered = JSON.stringify(ask.messages);
    expect(rendered).not.toMatch(/14019|15108|token/i);
    // The synthesised history keeps the wire metadata for round-trip only.
    const wire = ask.history[1].wire as { metadata?: { usage?: unknown } };
    expect(wire.metadata?.usage).toEqual({ input_tokens: 14_019, output_tokens: 1_089, total_tokens: 15_108 });
    expect(askRequests(requests)).toHaveLength(1);
  });

  it("a missing model renders no model line and invents nothing (Q10)", async () => {
    const { ask } = setup({
      client: {
        answer: () => Promise.resolve(answerResponse({ answer: "回答內容。", messages: [] })),
      },
    });
    await ask.ask("沒有模型資訊的問題");
    const answer = ask.messages.find((item) => item.role === "assistant");
    expect(answer?.modelId).toBe("");
  });

  it("sources and timestamps seek through the player seam (app.ts:3256)", () => {
    const { ask } = setup();
    const seeks: number[] = [];
    ask.setSeekHandler((milliseconds) => seeks.push(milliseconds));
    ask.seekToMs(74_000);
    expect(seeks).toEqual([74_000]);
    ask.setSeekHandler(null);
    ask.seekToMs(1_000); // a detached seam must not throw
    expect(seeks).toEqual([74_000]);
  });
});

describe("Q03/X11 — 停止呼叫伺服器取消，晚到回應不寫入", () => {
  it("stop POSTs /api/chat/generations/{id}/cancel and the late answer lands nowhere", async () => {
    const gate = deferred<AskResponseInfo>();
    const { ask, requests } = setup({ client: { answer: () => gate.promise } });
    const asking = ask.ask("還在生成嗎？");
    await flushPromises();
    const sent = askRequests(requests);
    expect(sent).toHaveLength(1);
    await ask.stopGeneration();
    const cancels = cancelRequests(requests);
    expect(cancels).toHaveLength(1); // X11: the server-side endpoint, not just fetch.abort
    expect(cancels[0].path).toBe(`/api/chat/generations/${sent[0].body.generationId}/cancel`);
    expect(notices.some((item) => item.message.includes("已停止生成"))).toBe(true);
    // The waiting bubble is gone; only the staged question remains.
    expect(ask.messages.some((item) => item.pending)).toBe(false);
    expect(ask.messages).toHaveLength(1);
    expect(ask.messages[0].role).toBe("user");

    gate.resolve(answerResponse({ answer: "遲到的回答", messages: [] }));
    expect(await asking).toBe(false);
    expect(ask.messages.some((item) => item.content === "遲到的回答")).toBe(false);
    expect(ask.history).toHaveLength(0); // a stopped answer is never saved
  });

  it("stopping during frame capture cancels locally and never calls the server", async () => {
    const { ask, requests, frame } = setup({ config: { visionAvailable: true } });
    frame.setReady(false);
    const asking = ask.ask("附圖問題");
    await flushPromises();
    expect(frame.waits).toBe(1);
    await ask.stopGeneration();
    expect(cancelRequests(requests)).toHaveLength(0); // the question was never sent
    expect(notices.some((item) => item.message.includes("已取消擷取畫面"))).toBe(true);
    frame.setReady(true);
    expect(await asking).toBe(false);
    expect(askRequests(requests)).toHaveLength(0);
    // The staged frame is marked, without claiming anything was sent.
    expect(ask.messages[0].context.frameStatus).toBe("capture_cancelled");
  });
});

describe("Q04 — A→B→A 資料 scope 隔離", () => {
  it("B never sees A's answer, sources or frame; returning to A starts clean", async () => {
    const gates = new Map<string, Deferred<AskResponseInfo>>();
    const { ask, requests } = setup({
      client: {
        answer: (videoId) => {
          const gate = deferred<AskResponseInfo>();
          gates.set(videoId, gate);
          return gate.promise;
        },
      },
    });
    ask.attach({ id: "A", hasMedia: true, durationMs: 600_000 });
    const askingA = ask.ask("A 的問題");
    await flushPromises();

    ask.attach({ id: "B", hasMedia: true, durationMs: 600_000 });
    await flushPromises();
    expect(cancelRequests(requests).length).toBe(1); // switching away stops A's run
    const askingB = ask.ask("B 的問題");
    await flushPromises();

    gates.get("A")?.resolve(answerResponse({
      answer: "A 的回答",
      sources: [{ start_ms: 1000, source_text: "A 來源" }],
      context: { snapshot_time_ms: 1000, frame_attachment: true, frame_thumbnail: frameDataUrl(1000), frame_status: "sent" },
      messages: [],
    }));
    expect(await askingA).toBe(false);
    expect(JSON.stringify(ask.messages)).not.toContain("A 的回答");
    expect(JSON.stringify(ask.messages)).not.toContain("A 來源");

    gates.get("B")?.resolve(answerResponse({ answer: "B 的回答", messages: [] }));
    expect(await askingB).toBe(true);
    expect(ask.messages.map((item) => item.content)).toContain("B 的回答");
    expect(JSON.stringify(ask.messages)).not.toContain("A 的回答");

    // A→B→A: returning to A must not replay anything old.
    ask.attach({ id: "A", hasMedia: true, durationMs: 600_000 });
    expect(ask.messages).toHaveLength(0);
    expect(JSON.stringify(ask.history)).not.toContain("B 的回答");
  });
});

describe("Q05 — 清除後晚到回應不復活訊息", () => {
  it("clearing stops the run, deletes server-side and drops the late answer", async () => {
    const gates: Array<Deferred<AskResponseInfo>> = [];
    const { ask, requests } = setup({
      client: {
        answer: () => {
          const gate = deferred<AskResponseInfo>();
          gates.push(gate);
          return gate.promise;
        },
      },
    });
    const asking = ask.ask("會被清除的問題");
    await flushPromises();
    expect(await ask.clearConversation()).toBe(true);
    // Server first: DELETE …/chat, plus the generation cancel of the stopped run.
    expect(requests.some((entry) => entry.path.endsWith("/chat") && entry.method === "DELETE")).toBe(true);
    expect(cancelRequests(requests)).toHaveLength(1);

    gates[0].resolve(answerResponse({ answer: "舊回應", messages: [{ role: "user", content: "舊問題" }] }));
    expect(await asking).toBe(false);
    expect(ask.messages).toHaveLength(0);
    expect(ask.history).toHaveLength(0);

    // The next question starts a clean history (不把舊內容帶入下一題).
    const next = ask.ask("下一題");
    await flushPromises();
    expect(askRequests(requests)[1].body.history).toEqual([]);
    gates[1].resolve(answerResponse({ answer: "新回答", messages: [] }));
    expect(await next).toBe(true);
    expect(JSON.stringify(ask.messages)).not.toContain("舊回應");
  });

  it("a failed delete keeps the conversation (app.ts:5835-5839)", async () => {
    const { ask, requests } = setup({
      client: { deleteChat: () => Promise.reject(httpFailure(500, "清除失敗")) },
    });
    await ask.ask("還在的問題");
    expect(await ask.clearConversation()).toBe(false);
    expect(notices.some((item) => item.kind === "error" && item.message.includes("清除失敗，這些對話仍然存在"))).toBe(true);
    expect(ask.messages.map((item) => item.content)).toContain("還在的問題");
    expect(requests.some((entry) => entry.path.endsWith("/chat") && entry.method === "DELETE")).toBe(true);
  });
});

describe("Q06/X22 — 快照時點固定；移除圖片不移動時點", () => {
  it("capture pins the atomic triple; playback cannot move it; remove keeps the moment", async () => {
    const { ask, requests, frame } = setup({ config: { visionAvailable: true } });
    frame.setTimeMs(30_000);
    ask.capturePinnedFrame();
    expect(ask.snapshot).toEqual({ videoId: "A", timeMs: 30_000, dataUrl: frameDataUrl(30_000) });
    expect(ask.timeBadge.text).toBe("固定 00:00:30");
    expect(notices.some((item) => item.message === "已擷取 固定 00:00:30 的畫面")).toBe(true);

    // Playback moves on, but the context must not.
    frame.setTimeMs(45_000);
    ask.setPlayheadMs(45_000);
    expect(ask.timeBadge.text).toBe("固定 00:00:30");
    expect(ask.snapshotTimeMs()).toBe(30_000);

    const first = ask.ask("這一段在說什麼？");
    await flushPromises();
    const body = askRequests(requests)[0].body;
    expect(body.snapshotTimeMs).toBe(30_000);
    expect(body.frameDataUrl).toBe(frameDataUrl(30_000));
    await first;

    // Removing the picture drops the image but preserves the fixed moment
    // (app.ts:4343-4348 — "the fixed moment survives the frame").
    ask.clearSnapshot();
    expect(ask.snapshot).toBeNull();
    expect(ask.includeFrame).toBe(false);
    expect(ask.timeBadge.text).toBe("固定 00:00:30");
    const second = ask.ask("不看畫面，只問字幕？");
    await flushPromises();
    expect(askRequests(requests)[1].body.frameDataUrl).toBe("");
    expect(askRequests(requests)[1].body.snapshotTimeMs).toBe(30_000);
    await second;

    // 「跟隨播放」 releases the moment: back to live mode (app.ts:4365-4371).
    ask.clearFixedTime();
    expect(ask.timeBadge.text).toBe("00:00:45");
    const third = ask.ask("回到目前時間？");
    await flushPromises();
    expect(askRequests(requests)[2].body.snapshotTimeMs).toBe(45_000);
    await third;
  });

  it("an auto frame is request-local and never pins (app.ts:4318)", async () => {
    const { ask, requests, frame } = setup({ config: { visionAvailable: true } });
    frame.setTimeMs(42_000);
    ask.setPlayheadMs(42_000);
    ask.includeFrame = true;
    const asking = ask.ask("自動附圖");
    await flushPromises();
    const body = askRequests(requests)[0].body;
    expect(body.snapshotTimeMs).toBe(42_000);
    expect(body.frameDataUrl).toBe(frameDataUrl(42_000));
    expect(ask.snapshot).toBeNull(); // the automatic frame does not pin
    expect(ask.timeBadge.text).toBe("00:00:42");
    await asking;
    // The question previews its exact frame, image-only (X22).
    const question = ask.messages.find((item) => item.role === "user");
    expect(question?.context.frameThumbnail).toBe(frameDataUrl(42_000));
    expect(question?.context.frameStatus).toBe("unconfirmed");
  });

  it("a snapshot belongs to its video and is dropped on switch (app.ts:2074-2076)", () => {
    const { ask, frame } = setup({ config: { visionAvailable: true } });
    frame.setTimeMs(30_000);
    ask.capturePinnedFrame();
    ask.attach({ id: "B", hasMedia: true, durationMs: 100 });
    expect(ask.snapshot).toBeNull();
    expect(ask.fixedTime()).toBeNull();
    expect(ask.timeBadge.text).toBe("00:00:00");
  });
});

describe("Q07 — 額度／權限依後端結果呈現，不自動重推論", () => {
  it("429 and 403 surface the server message with one retryable turn and no auto re-run", async () => {
    let attempt = 0;
    const { ask, requests } = setup({
      client: {
        answer: () => {
          attempt += 1;
          return Promise.reject(attempt === 1
            ? httpFailure(429, "額度已用盡")
            : httpFailure(403, "沒有使用 AI 的權限"));
        },
      },
    });
    expect(await ask.ask("第一問")).toBe(false);
    expect(await ask.ask("第二問")).toBe(false);
    expect(askRequests(requests)).toHaveLength(2); // one send each, never auto-retried
    const failures = ask.messages.filter((item) => item.role === "assistant");
    expect(failures[0].content).toBe("額度已用盡");
    expect(failures[0].notice).toBe("這次詢問沒有完成，請再試一次。");
    expect(failures[0].retryQuestion).toBe("第一問");
    expect(failures[1].content).toBe("沒有使用 AI 的權限");
  });
});

describe("Q09 — 個人對話歷史的載入／清除", () => {
  it("loads saved turns and round-trips their wire records in `history`", async () => {
    const saved: Record<string, unknown>[] = [
      {
        id: "m1", role: "user", content: "舊問題", sources: [], web_sources: [],
        context: { snapshot_time_ms: 20_000, frame_attachment: true, frame_thumbnail: frameDataUrl(20_000), frame_status: "sent" },
        created_at: "2024-01-01T00:00:00Z",
      },
      {
        id: "m2", role: "assistant", content: "舊答案", sources: [], web_sources: [],
        metadata: { model: { model_id: "old-model" }, usage: { total_tokens: 3 } },
        created_at: "2024-01-01T00:00:01Z",
      },
    ];
    const { ask, requests } = setup({
      client: {
        history: () => Promise.resolve(historyOf(saved)),
        answer: () => Promise.resolve(answerResponse({ answer: "新答案", messages: [] })),
      },
    });
    await ask.loadHistory();
    expect(ask.messages.map((item) => item.content)).toEqual(["舊問題", "舊答案"]);
    expect(ask.messages[0].context.frameThumbnail).toBe(frameDataUrl(20_000));
    expect(ask.messages[1].modelId).toBe("old-model");
    expect(requests[0]).toMatchObject({ path: "/api/videos/A/chat", method: "GET" });

    // Prompt recall walks the saved questions, oldest first (app.ts:3840-3855).
    ask.recallPrompt(-1);
    expect(ask.compose).toBe("舊問題");
    ask.compose = "打到一半的草稿";
    ask.resetPromptWalk();
    ask.recallPrompt(1); // nothing newer than the draft
    expect(ask.compose).toBe("打到一半的草稿");

    const asking = ask.ask("新問題");
    await flushPromises();
    expect(askRequests(requests)[0].body.history).toEqual(saved);
    await asking;
    expect(await ask.clearConversation()).toBe(true);
    expect(requests.some((entry) => entry.path.endsWith("/chat") && entry.method === "DELETE")).toBe(true);
    expect(ask.messages).toHaveLength(0);
  });

  it("a failed load is not an empty conversation (app.ts:5812-5817)", async () => {
    const { ask } = setup({
      client: { history: () => Promise.reject(httpFailure(500, "無法載入對話")) },
    });
    await ask.loadHistory();
    expect(ask.historyState).toBe("failed");
    expect(ask.messages).toHaveLength(0);
    // Retrying reloads through the same legacy endpoint.
    await ask.loadHistory();
    expect(ask.historyState).toBe("failed");
  });
});

describe("Q10 — 缺能力時降級如舊，不虛構模型與用量", () => {
  it("vision/web-search capability gates the toggles (app.ts:2109-2123)", () => {
    const { ask } = setup({ config: { visionAvailable: false, webSearchAvailable: false, googleSearchAvailable: false } });
    expect(ask.visionAvailable).toBe(false);
    expect(ask.frameControlDisabled).toBe(true);
    expect(ask.includeFrame).toBe(false);
    expect(ask.webSearchAvailable).toBe(false);
    const capable = setup({ config: { visionAvailable: true, webSearchAvailable: true, searchLabel: "站內" } });
    expect(capable.ask.frameControlDisabled).toBe(false);
    expect(capable.ask.includeFrame).toBe(true); // auto-frame arms per video (app.ts:2121)
    expect(capable.ask.webSearchAvailable).toBe(true);
    expect(capable.ask.webSearchLabel).toBe("站內");
  });

  it("arms automatic frames after delayed config and preserves an explicit choice for the current video", () => {
    const { ask, session } = setup();
    session.capabilities = null;
    ask.attach({ id: "B", hasMedia: true, durationMs: 600_000 });
    expect(ask.frameControlDisabled).toBe(true);
    expect(ask.includeFrame).toBe(false);

    session.capabilities = appConfig({ visionAvailable: true });
    expect(ask.frameControlDisabled).toBe(false);
    expect(ask.includeFrame).toBe(true);

    ask.includeFrame = false;
    session.capabilities = null;
    session.capabilities = appConfig({ visionAvailable: true });
    expect(ask.includeFrame).toBe(false);
    ask.attach({ id: "C", hasMedia: true, durationMs: 600_000 });
    expect(ask.includeFrame).toBe(true);
  });

  it("without subtitles only a frame/search question may go out (app.ts:3715)", async () => {
    const { ask, requests } = setup({ withSegments: false });
    expect(await ask.ask("沒有字幕的問題")).toBe(false);
    expect(notices.some((item) => item.message === "請先匯入字幕或完成語音轉錄")).toBe(true);
    expect(askRequests(requests)).toHaveLength(0);
  });
});

describe("Q12 — 身份失效清理，不洩漏到下一個身份", () => {
  it("logout/401 mid-generation wipes the conversation and drops the late answer", async () => {
    const gate = deferred<AskResponseInfo>();
    const { ask, session } = setup({ client: { answer: () => gate.promise } });
    const asking = ask.ask("身份切換前的問題");
    await flushPromises();
    expect(ask.activeGenerationId).not.toBeNull();
    session.markUnauthorized();
    await flushPromises();
    expect(ask.messages).toHaveLength(0);
    expect(ask.history).toHaveLength(0);
    expect(ask.activeGenerationId).toBeNull();
    expect(ask.videoId).toBe("");
    gate.resolve(answerResponse({ answer: "不該出現", messages: [] }));
    expect(await asking).toBe(false);
    expect(JSON.stringify(ask.messages)).not.toContain("不該出現");
  });
});

describe("V03 — 等待只有動畫、回答保留模型名稱", () => {
  it("the pending row carries the animation and no text", async () => {
    const gate = deferred<AskResponseInfo>();
    const { ask } = setup({ client: { answer: () => gate.promise } });
    const asking = ask.ask("等待中的問題");
    await flushPromises();
    const pending = ask.messages.find((item) => item.pending);
    expect(pending).toBeDefined();
    expect(pending?.content).toBe(""); // no waiting text of any kind
    expect(pending?.notice).toBe("");
    gate.resolve(answerResponse({
      answer: "完成的回答",
      model: { model_id: "test-model-1" },
      usage: { total_tokens: 8000 },
      messages: [],
    }));
    await asking;
    expect(ask.messages.some((item) => item.pending)).toBe(false);
    const answer = ask.messages.find((item) => item.role === "assistant");
    expect(answer?.modelId).toBe("test-model-1");
    expect(JSON.stringify(ask.messages)).not.toMatch(/8000|token/i);
  });
});

describe("上下文包含完整對話", () => {
  it("sends every saved turn as context instead of only the newest few", async () => {
    const saved: Record<string, unknown>[] = Array.from({ length: 12 }, (_, index) => ({
      id: `m${index + 1}`,
      role: index % 2 === 0 ? "user" : "assistant",
      content: `第 ${index + 1} 則`,
      sources: [],
      web_sources: [],
      created_at: "2024-01-01T00:00:00Z",
    }));
    const { ask, requests } = setup({
      client: {
        history: () => Promise.resolve(historyOf(saved)),
        answer: () => Promise.resolve(answerResponse({ answer: "新答案", messages: [] })),
      },
    });
    await ask.loadHistory();
    const asking = ask.ask("追問");
    await flushPromises();
    expect(askRequests(requests)[0].body.history).toEqual(saved);
    await asking;
  });
});

describe("對話脈絡的請求上限裁剪", () => {
  it("drops oldest turns whole and keeps the newest context", () => {
    const turns = Array.from({ length: 5 }, (_, index) => ({
      role: "user",
      content: `第 ${index + 1} 則`,
      pad: "x".repeat(100),
    }));
    const kept = askHistoryWithinBodyLimit(turns, 350);
    expect(kept.length).toBeLessThan(5);
    expect(kept.length).toBeGreaterThan(0);
    expect(kept[kept.length - 1].content).toBe("第 5 則");
    expect(kept.map((turn) => turn.content)).not.toContain("第 1 則");
    // A single oversized turn still travels (the server normalises it).
    expect(askHistoryWithinBodyLimit([turns[0]], 10)).toHaveLength(1);
  });
});
