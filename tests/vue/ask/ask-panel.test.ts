/**
 * AskPanel — V02/V03 presentation rules and the Q01/Q02/Q08/Q11/G20 DOM-level
 * behavior: the four generic starters never call the AI (fetch-count
 * assertions), a starter sends exactly one question (app.ts:6519-6521), the
 * waiting bubble is animation-only, the model name survives without usage
 * counts, hostile model text stays text and the Chinese IME keeps Enter.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia, type Pinia } from "pinia";
import AskPanel from "@/features/ask/AskPanel.vue";
import { ASK_COPY, ASK_MESSAGES, ASK_SUGGESTIONS } from "@/features/ask/askCopy";
import { useAskStore } from "@/stores/ask";
import { useCaptionsStore } from "@/stores/captions";
import { useSessionStore } from "@/stores/session";
import { useToast } from "@/composables/useToast";
import { BLOB_URL_RELEASE_MS } from "@/features/jobs/download";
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
  historyOf,
  keydown,
  videoDetail,
  type Deferred,
  type FakeAskOptions,
  type FakeFrameControl,
  type RecordedAskRequest,
} from "./helpers";

let pinia: Pinia;
let wrappers: VueWrapper[] = [];

interface Ctx {
  wrapper: VueWrapper;
  ask: ReturnType<typeof useAskStore>;
  requests: RecordedAskRequest[];
  frame: FakeFrameControl;
}

function mountPanel(
  client: FakeAskOptions = {},
  config: Partial<AppConfigInfo> = {},
): Ctx {
  pinia = createPinia();
  setActivePinia(pinia);
  const session = useSessionStore(pinia);
  session.info = { authenticated: true, email: "owner@vidora.test", displayName: null, authEnabled: true, adminRole: false };
  session.capabilities = appConfig(config);
  useCaptionsStore(pinia).attach(videoDetail("A"));
  const ask = useAskStore(pinia);
  const fake = fakeAskClient(client);
  ask.setClient(fake.client);
  const frame = fakeFrameSource("A");
  ask.setFrameSource(frame);
  ask.attach({ id: "A", hasMedia: true, durationMs: 600_000 });
  const wrapper = mount(AskPanel, {
    attachTo: document.body,
    global: { plugins: [pinia], stubs: { teleport: true } },
  });
  wrappers.push(wrapper);
  return { wrapper, ask, requests: fake.requests, frame };
}

function inputOf(wrapper: VueWrapper): HTMLTextAreaElement {
  return wrapper.get("[data-testid='ask-input']").element as HTMLTextAreaElement;
}

beforeEach(() => {
  useToast().clear();
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  useToast().clear();
  document.body.innerHTML = "";
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("Q01 — 初始四個通用建議不呼叫 AI；送出只一次", () => {
  it("shows the four legacy starters and performs zero API calls", () => {
    const { wrapper, requests } = mountPanel();
    // The fetch-count assertion: suggestions are static copy, never AI-fed.
    expect(requests).toHaveLength(0);
    const chips = wrapper.findAll("[data-testid='ask-suggestion']");
    expect(chips.map((chip) => chip.text())).toEqual(ASK_SUGGESTIONS.map((item) => item.label));
    expect(chips.map((chip) => chip.attributes("data-question"))).toEqual(
      ASK_SUGGESTIONS.map((item) => item.question),
    );
    expect(ASK_SUGGESTIONS.map((item) => item.question)).toEqual([
      "請簡介這部影片的核心內容與重點",
      "請詳細解釋目前時間點與畫面在做什麼？",
      "這部影片有哪些關鍵概念或操作步驟？",
      "根據原文摘要總結這部影片常見問題",
    ]);
  });

  it("a starter sends its question directly, exactly once (app.ts:6519-6521)", async () => {
    const { wrapper, requests } = mountPanel();
    await wrapper.findAll("[data-testid='ask-suggestion']")[0].trigger("click");
    await flushPromises();
    const sent = askRequests(requests);
    expect(sent).toHaveLength(1);
    expect(sent[0].body.question).toBe("請簡介這部影片的核心內容與重點");
    expect(requests.filter((entry) => entry.path.includes("suggest"))).toHaveLength(0);
    await flushPromises();
  });

  it("the manual form sends exactly one request per submit (Q08)", async () => {
    const gate = deferred<AskResponseInfo>();
    const { wrapper, requests } = mountPanel({ answer: () => gate.promise });
    await wrapper.get("[data-testid='ask-input']").setValue("手動問題");
    const submit = wrapper.get("[data-testid='ask-submit']");
    await submit.trigger("click");
    await submit.trigger("click"); // a double click must not double-send
    await flushPromises();
    expect(askRequests(requests)).toHaveLength(1);
    expect(askRequests(requests)[0].body.question).toBe("手動問題");
    expect(inputOf(wrapper).value).toBe(""); // the text cleared on submit
    gate.resolve(answerResponse({ answer: "完成", messages: [] }));
    await flushPromises();
  });
});

describe("V02 — 提問後隱藏建議；回答完成後不重新顯示", () => {
  it("hides the introduction + starters on the first question and never brings them back", async () => {
    const gates: Array<Deferred<AskResponseInfo>> = [];
    const { wrapper, ask } = mountPanel({
      answer: () => {
        const gate = deferred<AskResponseInfo>();
        gates.push(gate);
        return gate.promise;
      },
    });
    expect(wrapper.get("[data-testid='ask-intro']").attributes("hidden")).toBeUndefined();
    await wrapper.findAll("[data-testid='ask-suggestion']")[0].trigger("click");
    await flushPromises();
    expect(wrapper.get("[data-testid='ask-intro']").attributes("hidden")).toBeDefined();
    gates[0].resolve(answerResponse({ answer: "第一答", messages: [] }));
    await flushPromises();
    expect(wrapper.get("[data-testid='ask-intro']").attributes("hidden")).toBeDefined();
    // …even for later turns of the same conversation.
    await wrapper.get("[data-testid='ask-input']").setValue("第二問");
    await wrapper.get("[data-testid='ask-form']").trigger("submit");
    await flushPromises();
    expect(ask.generating).toBe(true);
    expect(wrapper.get("[data-testid='ask-intro']").attributes("hidden")).toBeDefined();
    gates[1].resolve(answerResponse({ answer: "第二答", messages: [] }));
    await flushPromises();
    expect(wrapper.text()).toContain("第二答");
    expect(wrapper.get("[data-testid='ask-intro']").attributes("hidden")).toBeDefined();
  });
});

describe("V03 — 等待只有既有動畫；回答保留模型名稱、無 token 明細", () => {
  it("the waiting bubble is three dots and no text at all", async () => {
    const gate = deferred<AskResponseInfo>();
    const { wrapper } = mountPanel({ answer: () => gate.promise });
    await wrapper.get("[data-testid='ask-input']").setValue("等待中的問題");
    await wrapper.get("[data-testid='ask-form']").trigger("submit");
    await flushPromises();
    const pending = wrapper.get(".chat-message.pending");
    const typing = pending.get("[data-testid='ask-typing']");
    expect(typing.findAll("span")).toHaveLength(3);
    expect(typing.attributes("aria-hidden")).toBe("true");
    expect(pending.text().trim()).toBe(""); // V03: no waiting text of any kind
    expect(wrapper.text()).not.toMatch(/生成中|正在回答|請稍候/);
    gate.resolve(answerResponse({ answer: "完成", messages: [] }));
    await flushPromises();
    expect(wrapper.find(".chat-message.pending").exists()).toBe(false);
  });

  it("keeps the model name and never renders usage counts", async () => {
    const { wrapper } = mountPanel({
      answer: () => Promise.resolve(answerResponse({
        answer: "回答正文。",
        model: { provider: "測試服務", model_id: "test-model-1" },
        usage: { input_tokens: 14_019, output_tokens: 1_089, total_tokens: 15_108, cached_tokens: 8_000 },
        messages: [],
      })),
    });
    await wrapper.get("[data-testid='ask-input']").setValue("問題");
    await wrapper.get("[data-testid='ask-form']").trigger("submit");
    await flushPromises();
    expect(wrapper.get("[data-testid='chat-model']").text()).toBe("test-model-1");
    const answer = wrapper.get("[data-testid='chat-message']:not(.user)");
    expect(answer.text()).not.toMatch(/14019|1089|15108|8000|token|用量未提供|用量/i);
  });
});

describe("Q02 — 回答結構、時間戳跳播與來源", () => {
  it("renders the answer structure and only in-video moments become seek buttons", async () => {
    const seeks: number[] = [];
    const { wrapper, ask } = mountPanel({
      answer: () => Promise.resolve(answerResponse({
        answer: ["# 重點", "", "**重要**的一段說明，在 01:14 出現，程式碼是 `if (x == 1) return;`。", "", "在 99:99 這個時間點。"].join("\n"),
        sources: [{ start_ms: 45_000, source_text: "原文片段", translated_text: "" }],
        web_sources: [{ url: "https://example.test/a", title: "外部資料" }],
        model: { model_id: "test-model-1" },
        messages: [],
      })),
    });
    ask.setSeekHandler((milliseconds) => seeks.push(milliseconds));
    await wrapper.get("[data-testid='ask-input']").setValue("問題");
    await wrapper.get("[data-testid='ask-form']").trigger("submit");
    await flushPromises();

    const answer = wrapper.get("[data-testid='ask-answer']");
    expect(answer.find("h3").text()).toBe("重點");
    expect(answer.find("strong").text()).toBe("重要");
    expect(answer.find("code").text()).toBe("if (x == 1) return;");
    expect(answer.text()).not.toContain("**");

    const stamps = answer.findAll(".inline-timestamp");
    expect(stamps).toHaveLength(1); // 99:99 is beyond the video (600s)
    await stamps[0].trigger("click");
    expect(seeks).toEqual([74_000]);

    const source = wrapper.get("[data-testid='chat-source']");
    expect(source.text()).toBe("00:00:45 · 原文片段"); // translated || source
    await source.trigger("click");
    expect(seeks).toEqual([74_000, 45_000]);

    const web = wrapper.get("[data-testid='chat-web-source']");
    expect(web.attributes("href")).toBe("https://example.test/a");
    expect(web.attributes("rel")).toBe("noopener noreferrer");
  });
});

describe("Q11 — 惡意字串安全渲染、來源 URL 驗證", () => {
  it("hostile HTML stays text and a javascript: source URL is never linked", async () => {
    const hostile = '<img src=x onerror="window.injected=true"> 與 [危險](javascript:alert(1)) 與 <script>alert(2)</script>';
    const { wrapper } = mountPanel({
      answer: () => Promise.resolve(answerResponse({
        answer: hostile,
        web_sources: [{ url: "javascript:alert(3)", title: "危險來源" }],
        messages: [],
      })),
    });
    await wrapper.get("[data-testid='ask-input']").setValue("問題");
    await wrapper.get("[data-testid='ask-form']").trigger("submit");
    await flushPromises();

    // No model text ever becomes markup (no v-html anywhere): the hostile
    // strings stay escaped text and no img/script node is ever created.
    expect(wrapper.find("img.chat-frame-thumbnail").exists()).toBe(false);
    expect(wrapper.findAll("img")).toHaveLength(0);
    expect(wrapper.findAll("script")).toHaveLength(0);
    expect(
      wrapper.findAll("a").every((anchor) => !String(anchor.attributes("href") ?? "").toLowerCase().startsWith("javascript:")),
    ).toBe(true);
    const answer = wrapper.get("[data-testid='ask-answer']");
    expect(answer.text()).toContain('<img src=x onerror="window.injected=true">');
    expect(answer.text()).toContain("javascript:alert(1)");
    // The hostile source URL renders as visible text, not a link (Q11).
    expect(wrapper.get("[data-testid='chat-web-source-unsafe']").text()).toBe("危險來源");
    expect(wrapper.find("[data-testid='chat-web-source']").exists()).toBe(false);
    expect((globalThis as { injected?: boolean }).injected).toBeUndefined();
  });
});

describe("Ask 面板工具列 — 範本、Markdown 匯出與關閉", () => {
  it("renders download and clear icons in a 24px viewBox", () => {
    const { wrapper } = mountPanel();

    for (const testId of ["ask-export", "ask-clear"]) {
      const icon = wrapper.get(`[data-testid='${testId}'] svg`).element;
      expect(icon.getAttribute("viewBox")).toBe("0 0 24 24");
      expect(icon.querySelector("path")).not.toBeNull();
    }
  });

  it("keeps handled template keys from workspace shortcuts but lets other keys bubble", async () => {
    const { wrapper } = mountPanel();
    const panel = wrapper.get("[data-testid='ask-panel']").element;
    const hostKeydown = vi.fn();
    const documentKeydown = vi.fn();
    panel.addEventListener("keydown", hostKeydown);
    document.addEventListener("keydown", documentKeydown);

    try {
      const trigger = wrapper.get("[data-testid='ask-template-trigger']");
      await trigger.trigger("click");
      await flushPromises();
      let item = wrapper.get("[data-testid='ask-template-item']").element;

      const unhandledEvent = keydown(item, { key: "x" });
      expect(unhandledEvent.defaultPrevented).toBe(false);
      expect(hostKeydown).toHaveBeenCalledWith(unhandledEvent);
      expect(documentKeydown).toHaveBeenCalledWith(unhandledEvent);
      hostKeydown.mockClear();
      documentKeydown.mockClear();

      const navigationEvent = keydown(item, { key: "ArrowDown" });
      expect(navigationEvent.defaultPrevented).toBe(true);
      expect(hostKeydown).not.toHaveBeenCalled();
      expect(documentKeydown).not.toHaveBeenCalled();
      const nextItem = wrapper.findAll("[data-testid='ask-template-item']").at(1);
      expect(nextItem).toBeDefined();
      if (!nextItem) throw new Error("The second prompt template should exist");
      item = nextItem.element;
      expect(document.activeElement).toBe(item);

      const homeEvent = keydown(item, { key: "Home" });
      expect(homeEvent.defaultPrevented).toBe(true);
      expect(document.activeElement).toBe(wrapper.get("[data-testid='ask-template-item']").element);
      expect(hostKeydown).not.toHaveBeenCalled();
      expect(documentKeydown).not.toHaveBeenCalled();

      const tabEvent = keydown(document.activeElement as HTMLElement, { key: "Tab", shiftKey: true });
      expect(tabEvent.defaultPrevented).toBe(true);
      await flushPromises();
      expect(wrapper.find("[data-testid='ask-template-menu']").exists()).toBe(false);
      expect(hostKeydown).not.toHaveBeenCalled();
      expect(documentKeydown).not.toHaveBeenCalled();

      await trigger.trigger("click");
      await flushPromises();
      item = wrapper.get("[data-testid='ask-template-item']").element;
      const escapeEvent = keydown(item, { key: "Escape" });
      expect(escapeEvent.defaultPrevented).toBe(true);
      await flushPromises();
      expect(wrapper.find("[data-testid='ask-template-menu']").exists()).toBe(false);
      expect(document.activeElement).toBe(trigger.element);
      expect(hostKeydown).not.toHaveBeenCalled();
      expect(documentKeydown).not.toHaveBeenCalled();
    } finally {
      panel.removeEventListener("keydown", hostKeydown);
      document.removeEventListener("keydown", documentKeydown);
    }
  });

  it("adds a selected prompt template after the unsent draft without submitting", async () => {
    const { wrapper, ask, requests } = mountPanel();
    const input = wrapper.get("[data-testid='ask-input']");
    await input.setValue("先前未送出的草稿");

    const trigger = wrapper.get("[data-testid='ask-template-trigger']");
    await trigger.trigger("click");
    await flushPromises();
    expect(document.activeElement).toBe(wrapper.get("[data-testid='ask-template-item']").element);
    const firstTemplate = wrapper.get("[data-testid='ask-template-item']").text();
    await wrapper.get("[data-testid='ask-template-item']").trigger("click");
    await flushPromises();

    expect(inputOf(wrapper).value).toContain("先前未送出的草稿");
    expect(inputOf(wrapper).value).toContain("請用 3 個重點摘要這部影片");
    expect(ask.compose).toBe(inputOf(wrapper).value);
    expect(document.activeElement).toBe(input.element);
    expect(firstTemplate).toBe("整理核心重點");
    expect(ask.generating).toBe(false);
    expect(askRequests(requests)).toHaveLength(0);

    await trigger.trigger("keydown", { key: "ArrowDown" });
    await flushPromises();
    const menuItems = wrapper.findAll("[data-testid='ask-template-item']");
    expect(document.activeElement).toBe(menuItems[0].element);
    keydown(menuItems[0].element, { key: "ArrowDown" });
    expect(document.activeElement).toBe(menuItems[1].element);
    keydown(menuItems[1].element, { key: "Escape" });
    await flushPromises();
    expect(wrapper.find("[data-testid='ask-template-menu']").exists()).toBe(false);
    expect(document.activeElement).toBe(trigger.element);

    await trigger.trigger("keydown", { key: "ArrowDown" });
    await flushPromises();
    const shiftTabEvent = keydown(wrapper.get("[data-testid='ask-template-item']").element, { key: "Tab", shiftKey: true });
    expect(shiftTabEvent.defaultPrevented).toBe(true);
    await flushPromises();
    expect(wrapper.find("[data-testid='ask-template-menu']").exists()).toBe(false);
    expect(document.activeElement).toBe(input.element);
    expect(askRequests(requests)).toHaveLength(0);
  });

  it("downloads only saved turns as a local Markdown blob and cleans up its URL", async () => {
    const { wrapper, requests } = mountPanel({
      history: () => Promise.resolve(historyOf([
        { role: "user", content: "舊問題", context: { snapshot_time_ms: 12_000 } },
        {
          role: "assistant",
          content: "舊答案",
          metadata: { usage: { input_tokens: 98765 } },
        },
      ])),
    });
    const exportButton = wrapper.get("[data-testid='ask-export']");
    expect((exportButton.element as HTMLButtonElement).disabled).toBe(true);

    const createObjectURL = vi.fn((blob: Blob) => {
      expect(blob.type).toBe("text/markdown;charset=utf-8");
      return "blob:ask-export";
    });
    const revokeObjectURL = vi.fn();
    vi.stubGlobal("URL", { createObjectURL, revokeObjectURL });
    const clicks: Array<{ download: string; href: string; attached: boolean }> = [];
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      clicks.push({ download: this.download, href: this.href, attached: this.isConnected });
    });

    await mountHistory(wrapper, requests);
    expect((exportButton.element as HTMLButtonElement).disabled).toBe(false);
    let blob: Blob | undefined;
    try {
      vi.useFakeTimers();
      await exportButton.trigger("click");
      expect(createObjectURL).toHaveBeenCalledOnce();
      blob = createObjectURL.mock.calls[0][0];
      expect(blob).toBeInstanceOf(Blob);
      expect(clicks).toHaveLength(1);
      expect(clicks[0].download).toMatch(/^vidora-ask-ai-\d{4}-\d{2}-\d{2}\.md$/);
      expect(clicks[0].href).toBe("blob:ask-export");
      expect(clicks[0].attached).toBe(true);
      expect(document.body.querySelector("a[download]")).toBeNull();
      expect(revokeObjectURL).not.toHaveBeenCalled();
      vi.advanceTimersByTime(BLOB_URL_RELEASE_MS - 1);
      expect(revokeObjectURL).not.toHaveBeenCalled();
      vi.advanceTimersByTime(1);
      expect(revokeObjectURL).toHaveBeenCalledTimes(1);
      expect(revokeObjectURL).toHaveBeenCalledWith("blob:ask-export");
    } finally {
      vi.useRealTimers();
    }

    if (!blob) throw new Error("Markdown download blob was not created");
    expect(await blob.text()).toContain("舊答案");
    expect(await blob.text()).not.toContain("98765");
  });

  it("emits close without clearing the draft or stopping a running generation", async () => {
    const gate = deferred<AskResponseInfo>();
    const { wrapper, ask, requests } = mountPanel({ answer: () => gate.promise });
    await wrapper.get("[data-testid='ask-input']").setValue("持續中的問題");
    await wrapper.get("[data-testid='ask-form']").trigger("submit");
    await flushPromises();
    expect(ask.generating).toBe(true);

    await wrapper.get("[data-testid='ask-close']").trigger("click");
    expect(wrapper.emitted("request-close")).toHaveLength(1);
    expect(ask.generating).toBe(true);
    expect(cancelRequests(requests)).toHaveLength(0);
    gate.resolve(answerResponse({ answer: "完成", messages: [] }));
    await flushPromises();
    expect(wrapper.text()).toContain("完成");
  });
});

describe("G20/Q03 — 鍵盤契約（IME、Enter、Esc）", () => {
  it("Enter submits once but a composing IME Enter never submits", async () => {
    const { wrapper, requests } = mountPanel();
    const input = wrapper.get("[data-testid='ask-input']");
    // 中文輸入法 composition 期間 Enter 屬於輸入法（G20, app.ts:6437-6440）。
    keydown(input.element, { key: "Enter", isComposing: true });
    keydown(input.element, { key: "Enter", keyCode: 229 });
    await flushPromises();
    expect(askRequests(requests)).toHaveLength(0);
    expect(inputOf(wrapper).value).toBe("");

    await input.setValue("鍵盤問題");
    keydown(input.element, { key: "Enter", shiftKey: true }); // Shift+Enter = 換行
    await flushPromises();
    expect(askRequests(requests)).toHaveLength(0);

    keydown(input.element, { key: "Enter" });
    await flushPromises();
    expect(askRequests(requests)).toHaveLength(1);
    expect(askRequests(requests)[0].body.question).toBe("鍵盤問題");
  });

  it("Esc stops the generation through the server cancel endpoint, or clears the draft", async () => {
    const gate = deferred<AskResponseInfo>();
    const { wrapper, requests } = mountPanel({ answer: () => gate.promise });
    const input = wrapper.get("[data-testid='ask-input']");
    await input.setValue("生成中的問題");
    keydown(input.element, { key: "Enter" });
    await flushPromises();
    keydown(input.element, { key: "Escape" });
    await flushPromises();
    expect(cancelRequests(requests)).toHaveLength(1); // X11: server-side stop
    expect(cancelRequests(requests)[0].path).toContain(askRequests(requests)[0].body.generationId);
    gate.resolve(answerResponse({ answer: "遲到", messages: [] }));
    await flushPromises();
    expect(wrapper.text()).not.toContain("遲到"); // the late answer lands nowhere

    // With no generation running, Esc clears the draft (app.ts:6444-6448).
    await input.setValue("打到一半的草稿");
    keydown(input.element, { key: "Escape" });
    await flushPromises();
    expect(inputOf(wrapper).value).toBe("");
  });

  it("a failed turn can be retried with a fresh request id (Q08 重送)", async () => {
    let attempt = 0;
    const { wrapper, requests } = mountPanel({
      answer: () => {
        attempt += 1;
        return attempt === 1
          ? Promise.reject(httpFailure(500, "問答服務暫時無法使用"))
          : Promise.resolve(answerResponse({ answer: "第二次成功", messages: [] }));
      },
    });
    await wrapper.get("[data-testid='ask-input']").setValue("會失敗的問題");
    await wrapper.get("[data-testid='ask-form']").trigger("submit");
    await flushPromises();
    expect(wrapper.text()).toContain("問答服務暫時無法使用");
    expect(wrapper.text()).toContain(ASK_MESSAGES.failedNotice);
    await wrapper.get("[data-testid='chat-retry']").trigger("click");
    await flushPromises();
    const sent = askRequests(requests);
    expect(sent).toHaveLength(2);
    expect(sent[1].body.question).toBe("會失敗的問題");
    expect(sent[1].body.generationId).not.toBe(sent[0].body.generationId);
    expect(wrapper.text()).toContain("第二次成功");
  });

  it("clearing the conversation empties the panel through the DELETE endpoint", async () => {
    const saved = [
      { role: "user", content: "舊問題", sources: [], web_sources: [] },
      { role: "assistant", content: "舊答案", sources: [], web_sources: [] },
    ];
    const { wrapper, requests } = mountPanel({ history: () => Promise.resolve(historyOf(saved)) });
    await mountHistory(wrapper, requests);
    await wrapper.get("[data-testid='ask-clear']").trigger("click");
    await flushPromises();
    expect(requests.some((entry) => entry.path.endsWith("/chat") && entry.method === "DELETE")).toBe(true);
    expect(wrapper.text()).not.toContain("舊答案");
  });
});

/** Open the panel against a video whose history loads like app.ts:2147. */
async function mountHistory(wrapper: VueWrapper, requests: RecordedAskRequest[]): Promise<void> {
  const ask = useAskStore(pinia);
  void ask.loadHistory();
  await flushPromises();
  await flushPromises();
  expect(requests.some((entry) => entry.path.endsWith("/chat") && entry.method === "GET")).toBe(true);
  expect(wrapper.text()).toContain("舊答案");
}

describe("Q09 — 對話載入失敗時明確呈現（不是空對話）", () => {
  it("shows the legacy failure placeholder with a reload action", async () => {
    let fail = true;
    const { wrapper, requests } = mountPanel({
      history: () => (fail
        ? Promise.reject(httpFailure(500, "無法載入對話"))
        : Promise.resolve(historyOf([{ role: "assistant", content: "回來的答案", sources: [], web_sources: [] }]))),
    });
    const ask = useAskStore(pinia);
    void ask.loadHistory();
    await flushPromises();
    expect(wrapper.text()).toContain(ASK_MESSAGES.loadFailed);
    fail = false;
    await wrapper.find(".chat-retry-button").trigger("click");
    await flushPromises();
    expect(wrapper.text()).toContain("回來的答案");
    expect(requests.filter((entry) => entry.path.endsWith("/chat") && entry.method === "GET")).toHaveLength(2);
  });
});

describe("Q10 — 能力降級的控制項呈現（app.ts:2109-2123）", () => {
  it("disables the frame/search toggles with the legacy titles and notice", async () => {
    const { wrapper } = mountPanel();
    const include = wrapper.get("[data-testid='include-frame']");
    expect((include.element as HTMLInputElement).disabled).toBe(true);
    expect(include.attributes("title")).toBe("目前設定的模型不支援畫面");
    const search = wrapper.get("[data-testid='web-search']");
    expect((search.element as HTMLInputElement).disabled).toBe(true);
    expect(search.attributes("title")).toBe("目前未啟用網路搜尋");
    expect(wrapper.get("#googleSearchStatus").text()).toBe("網路搜尋尚未開放，請聯絡管理員。");
    expect(wrapper.get("[data-testid='capture-frame']").attributes("title")).toBe("目前設定的模型不支援畫面");

    const capable = mountPanel({}, { visionAvailable: true, webSearchAvailable: true, searchLabel: "站內" });
    const enabled = capable.wrapper.get("[data-testid='web-search']");
    expect((enabled.element as HTMLInputElement).disabled).toBe(false);
    expect(enabled.attributes("title")).toBe("使用站內搜尋");
    expect(capable.wrapper.get("[data-testid='include-frame']").attributes("title"))
      .toBe("每次提問自動擷取目前畫面；手動擷取可固定畫面");
  });
});

describe("Q06 — 快照附件呈現（X22）", () => {
  it("previews the pinned frame image-only and removing it keeps the fixed moment", async () => {
    const { wrapper, ask, frame } = mountPanel({}, { visionAvailable: true });
    frame.setTimeMs(30_000);
    await wrapper.get("[data-testid='capture-frame']").trigger("click");
    await flushPromises();
    const attachment = wrapper.get("[data-testid='ask-frame-attachment']");
    const image = attachment.get("img");
    expect(image.attributes("src")).toContain("data:image/jpeg;base64,");
    expect(image.attributes("alt")).toBe(ASK_COPY.framePreviewAlt);
    expect(attachment.text()).not.toContain("提問時間"); // image-only, no meta text
    expect(wrapper.get("[data-testid='ask-time-badge']").text()).toBe("固定 00:00:30");
    expect(wrapper.get("[data-testid='ask-reset-time']").attributes("hidden")).toBeUndefined();

    await wrapper.get("[data-testid='remove-frame-button']").trigger("click");
    expect(wrapper.find("[data-testid='ask-frame-attachment']").exists()).toBe(false);
    // The fixed moment survives the removed picture (app.ts:4343-4348).
    expect(wrapper.get("[data-testid='ask-time-badge']").text()).toBe("固定 00:00:30");
    expect(ask.includeFrame).toBe(false); // …and no image goes out
  });
});
