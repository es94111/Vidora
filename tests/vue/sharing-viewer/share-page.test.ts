/**
 * SharePage DOM behaviour — S04/Q01/V03/S12 (static/share.html markup
 * contract at the mounted level).
 *
 * The unlock form copy is the legacy guest markup verbatim; the four generic
 * starters never call the AI until clicked and each click sends exactly one
 * request (Q01); the waiting bubble is animation-only (V03); opening the page
 * never reports a watch (S12).
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import SharePage from "@/pages/SharePage.vue";
import ShareAskPanel from "@/features/sharing/viewer/ShareAskPanel.vue";
import { createShareAskModel } from "@/features/sharing/viewer/shareAskState";
import { askResultFixture, fakeFrameControl } from "./helpers";
import type { ResponseLike } from "@/api/transport";
import { SHARE_VIEWER_COPY } from "@/features/sharing/viewer/viewerCopy";

function jsonResponse(body: unknown, status = 200): ResponseLike {
  return {
    ok: status < 400,
    status,
    headers: { get: () => "application/json" },
    text: async () => JSON.stringify(body),
    blob: async () => new Blob(),
    json: async () => body,
  };
}

const REQUESTS: { path: string; method: string; body: unknown }[] = [];

function stubFetch(
  info: Record<string, unknown>,
  view: Record<string, unknown> | null,
  folderVideoAccess?: Record<string, boolean>,
): void {
  const viewPayload = view ?? {
    id: "video-a",
    title: "原文標題",
    media_url: "/s/tok-test/media",
    playback: null,
    captions: { enabled: false },
    chapters: { enabled: false },
    watermark: { enabled: false },
    ai: { enabled: true, vision_available: false, messages: [] },
    expires_at: null,
  };
  REQUESTS.length = 0;
  vi.stubGlobal("fetch", (input: string | URL | Request, init?: RequestInit) => {
    const path = new URL(String(input), "http://localhost").pathname;
    const method = init?.method ?? "GET";
    const body = typeof init?.body === "string" ? JSON.parse(init.body) as unknown : null;
    REQUESTS.push({ path, method, body });
    if (path === "/api/app-version") {
      return Promise.resolve(jsonResponse({ revision: "a".repeat(64), version: "test" }));
    }
    if (path === "/s/tok-test/info") {
      return Promise.resolve(jsonResponse({
        password_required: false, google_required: false, google_authorized: true, google_email: "",
        ...info,
      }));
    }
    if (path === "/s/tok-test/viewer") {
      return Promise.resolve(jsonResponse({ authenticated: false, email: null }));
    }
    if (path === "/s/tok-test/open" || (folderVideoAccess && path === "/s/tok-test/videos")) {
      if (!folderVideoAccess) return Promise.resolve(jsonResponse({ view: viewPayload }));
      const videos = Object.entries(folderVideoAccess)
        .filter(([, allowed]) => path.endsWith("/open") || allowed)
        .map(([id]) => ({ id, title: id }));
      return Promise.resolve(jsonResponse({
        folder: {
          title: "分享資料夾",
          videos,
        },
      }));
    }
    const videoId = /^\/s\/tok-test\/videos\/([^/]+)$/.exec(path)?.[1];
    if (folderVideoAccess && videoId) {
      if (!folderVideoAccess[videoId]) return Promise.resolve(jsonResponse({ error: "影片已移出分享" }, 410));
      return Promise.resolve(jsonResponse({ view: { ...viewPayload, id: videoId, title: videoId, media_url: `${path}/media` } }));
    }
    if (/^\/s\/tok-test\/ai$/.test(path) && method === "POST") {
      return Promise.resolve(jsonResponse({
        answer: "回答內容。",
        sources: [],
        web_sources: [],
        cancelled: false,
        messages: [],
        metadata: { model: { model_id: "model-x" } },
      }));
    }
    return Promise.resolve(jsonResponse({ active: true, expires_at: null }));
  });
}

let wrappers: VueWrapper[] = [];

async function settle(): Promise<void> {
  await flushPromises();
  await new Promise((resolve) => setTimeout(resolve, 700));
  await flushPromises();
}

beforeEach(() => {
  window.history.replaceState({}, "", "/s/tok-test/");
  document.body.innerHTML = "";
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

describe("S04 unlock form markup (share.html:97-116)", () => {
  it("renders the legacy unlock copy verbatim before the share opens", async () => {
    stubFetch({
      password_required: true,
      google_required: true,
      google_authorized: false,
      google_email: "",
    }, null);
    const wrapper = mount(SharePage, { attachTo: document.body, global: { stubs: { teleport: true } } });
    wrappers.push(wrapper);
    await settle();

    const unlock = wrapper.get('[data-testid="share-unlock"]');
    expect(unlock.isVisible()).toBe(true);
    const text = unlock.text();
    expect(text).toContain(SHARE_VIEWER_COPY.unlockTitle);
    expect(text).toContain(SHARE_VIEWER_COPY.passwordLabel);
    expect(text).toContain("此分享僅供指定 Google 帳號觀看。使用 Google 驗證電子郵件，不會寄送驗證碼。");
    expect(text).toContain("觀看密碼不會放入網址或瀏覽器儲存空間。");
    expect(text).toContain(SHARE_VIEWER_COPY.unlockSubmit);
    expect(wrapper.get('[data-testid="share-status"]').text()).toBe("請完成驗證以觀看影片。");
  });
});

describe("Q01/V03 — the viewer Ask panel DOM", () => {
  async function mountAsk(): Promise<{ wrapper: VueWrapper; asks: () => number }> {
    stubFetch({}, null);
    const wrapper = mount(SharePage, { attachTo: document.body, global: { stubs: { teleport: true } } });
    wrappers.push(wrapper);
    await settle();
    expect(wrapper.findComponent(ShareAskPanel).exists()).toBe(false);
    await wrapper.get('[data-testid="share-tool-ask"]').trigger("click");
    await vi.waitFor(() => expect(wrapper.findComponent(ShareAskPanel).exists()).toBe(true));
    return {
      wrapper,
      asks: () => REQUESTS.filter((entry) => entry.path === "/s/tok-test/ai" && entry.method === "POST").length,
    };
  }

  it("shows the four generic starters without calling the AI, and sends once per click", async () => {
    const { wrapper, asks } = await mountAsk();
    expect(asks()).toBe(0);
    const chips = wrapper.findAll('[data-testid="share-ask-suggestion"]');
    expect(chips.map((chip) => chip.text())).toEqual(["核心內容", "目前畫面", "關鍵步驟", "常見問題"]);

    await chips[0].trigger("click");
    await new Promise((resolve) => setTimeout(resolve, 50));
    await flushPromises();
    expect(asks()).toBe(1);
    const body = REQUESTS.find((entry) => entry.path === "/s/tok-test/ai")?.body as {
      question?: string;
      request_id?: string;
    };
    expect(body.question).toBe("請簡介這部影片的核心內容與重點");
    expect(body.request_id).toBeTruthy();
  });

  it("keeps the waiting bubble text-free (V03) and the model name without usage (Q02)", async () => {
    stubFetch({}, null);
    // Slow answer: keep the pending bubble on screen first.
    let release: (() => void) | null = null;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    vi.stubGlobal("fetch", async (input: string | URL | Request, init?: RequestInit) => {
      const path = new URL(String(input), "http://localhost").pathname;
      const method = init?.method ?? "GET";
      if (path === "/s/tok-test/ai" && method === "POST") {
        await gate;
        return jsonResponse({
          answer: "回答內容。",
          sources: [],
          web_sources: [],
          cancelled: false,
          messages: [],
          metadata: { model: { model_id: "model-x" } },
        });
      }
      const again = await fetch as unknown as never;
      void again;
      if (path === "/api/app-version") return jsonResponse({ revision: "a".repeat(64), version: "test" });
      if (path === "/s/tok-test/viewer") return jsonResponse({ authenticated: false, email: null });
      if (path === "/s/tok-test/info") {
        return jsonResponse({ password_required: false, google_required: false, google_authorized: true, google_email: "" });
      }
      if (path === "/s/tok-test/open") {
        return jsonResponse({
          view: {
            id: "video-a", title: "T", media_url: "/s/tok-test/media", playback: null,
            captions: { enabled: false }, chapters: { enabled: false }, watermark: { enabled: false },
            ai: { enabled: true, vision_available: false, messages: [] },
            expires_at: null,
          },
        });
      }
      return jsonResponse({ active: true, expires_at: null });
    });
    const wrapper = mount(SharePage, { attachTo: document.body, global: { stubs: { teleport: true } } });
    wrappers.push(wrapper);
    await settle();
    await wrapper.get('[data-testid="share-tool-ask"]').trigger("click");
    await flushPromises();
    await wrapper.get('[data-testid="share-ask-suggestion"]').trigger("click");
    await flushPromises();

    const pending = wrapper.find('[data-testid="share-ask-typing"]');
    expect(pending.exists()).toBe(true);
    // V03 — the waiting row renders the dot animation and only the legacy
    // sr-only role label (share.ts:1794-1796): no waiting prompt text at all.
    const pendingRow = wrapper.findAll('[data-testid="share-chat-message"]').pop();
    expect(pendingRow?.text().trim()).toBe(SHARE_VIEWER_COPY.askRolePending);
    expect(pendingRow?.find('[data-testid="share-ask-typing"]').exists()).toBe(true);
    expect(pendingRow?.find(".sr-only").exists()).toBe(true);

    if (release) (release as unknown as () => void)();
    await flushPromises();
    await flushPromises();
    expect(wrapper.find('[data-testid="share-ask-model"]').text()).toBe("model-x");
    expect(wrapper.text()).not.toMatch(/token|tokens|用量/i);
  });
});

describe("S12 — opening the page is not a watch", () => {
  it("never posts to a watch endpoint before playback starts", async () => {
    stubFetch({}, null);
    const wrapper = mount(SharePage, { attachTo: document.body, global: { stubs: { teleport: true } } });
    wrappers.push(wrapper);
    await settle();
    expect(REQUESTS.some((entry) => entry.path.includes("/watch"))).toBe(false);
    expect(REQUESTS.every((entry) => !entry.path.startsWith("/api/session"))).toBe(true);
    expect(window.location.pathname + window.location.search).toBe("/s/tok-test/");
  });
});

describe("folder share video URL", () => {
  it("replaces the current URL after successful selections and reopens the chosen video", async () => {
    stubFetch({}, null, { "video-a": true, "video-b": true, "video-broken": true, "video-removed": false });
    const mountViewer = () => {
      const wrapper = mount(SharePage, { attachTo: document.body, global: { stubs: { teleport: true } } });
      wrappers.push(wrapper);
      return wrapper;
    };
    const first = mountViewer();
    await vi.waitFor(() => expect(first.findAll('[data-testid="share-video-row"]')).toHaveLength(4));
    expect(window.location.search).toBe("");
    const historyLength = window.history.length;
    const video = first.get<HTMLVideoElement>("video");
    let previousSearch = "";
    for (const id of ["video-a", "video-b"]) {
      const row = first.get(`[data-shared-video="${id}"]`);
      await row.trigger("click");
      await vi.waitFor(() => expect(first.get("#shareTitle").text()).toBe(id));
      await vi.waitFor(() => expect(video.element.src).toBe(new URL(`/s/tok-test/videos/${id}/media`, window.location.origin).href));
      expect(row.attributes("aria-current")).toBe("true");
      expect(window.location.search).toBe(previousSearch);
      if (id === "video-b") {
        await video.trigger("loadeddata");
        expect(window.location.search).toBe(previousSearch);
      }
      Object.defineProperties(video.element, {
        currentSrc: { configurable: true, value: video.element.src },
        readyState: { configurable: true, value: HTMLMediaElement.HAVE_METADATA },
      });
      await video.trigger("loadedmetadata");
      expect(window.location.search).toBe(previousSearch);
      Object.defineProperty(video.element, "readyState", { configurable: true, value: HTMLMediaElement.HAVE_CURRENT_DATA });
      await video.trigger("loadeddata");
      previousSearch = `?resume=${id}`;
      expect(window.location.search).toBe(previousSearch);
      expect(window.location.pathname).toBe("/s/tok-test/");
      expect(window.history.length).toBe(historyLength);
    }

    first.unmount();
    wrappers.pop();
    const reopened = mountViewer();
    await vi.waitFor(() => expect(reopened.get("#shareTitle").text()).toBe("video-b"));
    expect(reopened.get('[data-shared-video="video-b"]').attributes("aria-current")).toBe("true");

    await reopened.get('[data-shared-video="video-broken"]').trigger("click");
    await vi.waitFor(() => expect(reopened.get("#shareTitle").text()).toBe("video-broken"));
    const broken = reopened.get<HTMLVideoElement>("video");
    Object.defineProperties(broken.element, {
      currentSrc: { configurable: true, value: broken.element.src },
      readyState: { configurable: true, value: HTMLMediaElement.HAVE_METADATA },
    });
    await broken.trigger("loadedmetadata");
    await broken.trigger("error");
    expect(window.location.search).toBe("?resume=video-b");

    await reopened.get('[data-shared-video="video-removed"]').trigger("click");
    await vi.waitFor(() => expect(reopened.get('[data-testid="share-error"]').text()).toBe("影片已移出分享"));
    expect(window.location.search).toBe("?resume=video-b");
    expect(window.history.length).toBe(historyLength);
  });

  it("shows the current folder when a resume target is removed during opening", async () => {
    window.history.replaceState(null, "", "/s/tok-test/?resume=video-removed");
    stubFetch({}, null, { "video-a": true, "video-removed": false });
    const wrapper = mount(SharePage, { attachTo: document.body, global: { stubs: { teleport: true } } });
    wrappers.push(wrapper);
    await vi.waitFor(() => expect(wrapper.findAll('[data-testid="share-video-row"]').map((row) => row.attributes("data-shared-video"))).toEqual(["video-a"]));
    expect(REQUESTS.some((entry) => entry.path === "/s/tok-test/videos")).toBe(true);
    expect(wrapper.get('[data-testid="share-selection-hint"]').isVisible()).toBe(true);
    expect(wrapper.get('[data-testid="share-playback"]').isVisible()).toBe(false);
  });
});

describe("share page chapters host", () => {
  it("mounts exactly one classic chapters host, inside the dock panel", async () => {
    stubFetch({}, null);
    const wrapper = mount(SharePage, { attachTo: document.body, global: { stubs: { teleport: true } } });
    wrappers.push(wrapper);
    await settle();
    const roots = document.querySelectorAll('[data-testid="player-chapters-root"]');
    expect(roots.length).toBe(1);
    expect(roots[0]?.closest('[data-testid="share-chapters-panel"]')).not.toBeNull();
  });
});

describe("ShareAskPanel standalone rendering", () => {
  function mountPanel() {
    const frame = fakeFrameControl();
    const model = createShareAskModel({
      client: {
        ask: () => Promise.reject(new Error("unused")),
        stopAsk: () => Promise.resolve({ cancelled: false }),
        clearConversation: () => Promise.resolve(),
      },
      scope: () => ({ generation: 1, active: true, folderMode: false, selectedVideo: null, videoId: undefined }),
      frame,
      playheadMs: () => 0,
      frameReady: () => true,
      stopShare: () => undefined,
      newRequestId: () => "req",
    });
    const wrapper = mount(ShareAskPanel, {
      props: { model, durationMs: 60_000 },
      attachTo: document.body,
      global: { stubs: { teleport: true } },
    });
    wrappers.push(wrapper);
    return { model, wrapper };
  }

  it("renders the legacy form copy verbatim", () => {
    const { wrapper } = mountPanel();
    const text = wrapper.text();
    expect(text).toContain(SHARE_VIEWER_COPY.askHeading);
    expect(text).toContain(SHARE_VIEWER_COPY.askClear);
    expect(text).toContain(SHARE_VIEWER_COPY.askIncludeFrame);
    expect(text).toContain(SHARE_VIEWER_COPY.askCapture);
    expect(text).toContain(SHARE_VIEWER_COPY.askStop.trim());
    expect(wrapper.get('[data-testid="share-ask-input"]').attributes("placeholder"))
      .toBe(SHARE_VIEWER_COPY.askQuestionPlaceholder);
  });

  it("keeps answer links and both source lists consistent for readers and screen readers", async () => {
    const { model, wrapper } = mountPanel();
    const url = "https://example.test/notes?a=1&b=2";
    const draft = "https://example.test:port/notes";
    model.turns.value = [{
      role: "assistant", content: `[A & B](${url}) 與 [草稿](${draft})`, frameDataUrl: null,
      sources: [], metadata: { model: null }, pending: false, local: false,
      webSources: [{ title: "A & B", url }, { title: "草稿", url: draft }],
    }];
    await wrapper.vm.$nextTick();
    expect(wrapper.get(".chat-answer").text()).toContain(`[草稿](${draft})`);
    for (const selector of [".chat-answer a", ".web-source-list a", ".share-ask-web-sources a"]) {
      const links = wrapper.findAll(selector);
      expect(links).toHaveLength(1);
      expect(links[0].text()).toBe("A & B");
      expect(links[0].attributes()).toMatchObject({ href: url, target: "_blank", rel: "noopener noreferrer" });
    }
  });

  it("shows the captured frame in the composer and submitted question", async () => {
    const frame = fakeFrameControl();
    frame.preview = "data:image/jpeg;base64,preview";
    const model = createShareAskModel({
      client: {
        ask: () => Promise.resolve(askResultFixture({
          messages: [{
            role: "assistant", content: "回答", sources: [], webSources: [], context: {}, metadata: { model: null },
          }],
        })),
        stopAsk: () => Promise.resolve({ cancelled: false }),
        clearConversation: () => Promise.resolve(),
      },
      scope: () => ({ generation: 1, active: true, folderMode: false, selectedVideo: null, videoId: undefined }),
      frame,
      playheadMs: () => 0,
      frameReady: () => true,
      stopShare: () => undefined,
      newRequestId: () => "req",
    });
    model.applyAi({
      enabled: true,
      visionAvailable: true,
      notice: null,
      webSearch: { available: false, label: null },
      anonymous: null,
      memory: null,
      messages: null,
    });
    const wrapper = mount(ShareAskPanel, {
      props: { model, durationMs: 60_000 },
      attachTo: document.body,
      global: { stubs: { teleport: true } },
    });
    wrappers.push(wrapper);

    const composerFrame = wrapper.get('[data-testid="share-ask-frame"]');
    expect(model.framePreview.value).toBe(frame.preview);
    expect(composerFrame.attributes("hidden")).toBeUndefined();
    expect(composerFrame.find(".ask-frame-caption").text()).toBe(SHARE_VIEWER_COPY.askFramePreviewAria);
    expect(composerFrame.find("img").attributes("src")).toBe(frame.preview);

    await model.submit("請看這個畫面");
    await flushPromises();
    const question = wrapper.findAll(".chat-message.user").at(-1);
    expect(question?.find("img").attributes("src")).toBe("data:image/jpeg;base64,live");
    expect(question?.find(".ask-frame-caption").text()).toBe(SHARE_VIEWER_COPY.askFramePreviewAria);
    expect(question?.text()).toContain("請看這個畫面");
  });
});
