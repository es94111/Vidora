/**
 * SharePage capability matrix — S08/S15/X24 (share.ts syncShareTools,
 * public_share capability flags).
 *
 * The share payload's capability flags are the single authorization *display*
 * source: panels and tool entries only exist for what the share publishes.
 * Direct API calls stay backend-authorized regardless (S08 — UI ≠ authorization).
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import SharePage from "@/pages/SharePage.vue";
import type { ResponseLike } from "@/api/transport";

interface WireOverrides {
  captions?: unknown;
  chapters?: unknown;
  ai?: unknown;
  reading?: unknown;
}

function wireView(overrides: WireOverrides = {}): Record<string, unknown> {
  return {
    id: "video-a",
    title: "原文標題",
    translated_title: "翻譯標題",
    duration_ms: 600_000,
    position_ms: null,
    media_url: "/s/tok-test/media",
    playback: {
      webm_url: "/s/tok-test/playback/src.webm",
      mime_type: 'video/webm; codecs="vp9, opus"',
      state: "ready",
      source_id: "src",
      status_url: "/s/tok-test/playback",
      retry_after: null,
      storyboard: null,
    },
    captions: overrides.captions === undefined ? { enabled: false } : overrides.captions,
    chapters: overrides.chapters === undefined ? { enabled: false } : overrides.chapters,
    reading: overrides.reading ?? null,
    ai: overrides.ai === undefined ? { enabled: false } : overrides.ai,
    expires_at: null,
  };
}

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

const REQUESTS: { path: string; method: string }[] = [];

function stubShareFetch(view: Record<string, unknown>, info: Record<string, unknown> = {}): void {
  REQUESTS.length = 0;
  vi.stubGlobal("fetch", (input: string | URL | Request, init?: RequestInit) => {
    const path = new URL(String(input), "http://localhost").pathname;
    const method = init?.method ?? "GET";
    REQUESTS.push({ path, method });
    if (path === "/api/app-version") {
      return Promise.resolve(jsonResponse({ revision: "a".repeat(64), version: "test" }));
    }
    if (path === "/s/tok-test/info") {
      return Promise.resolve(jsonResponse({
        password_required: false,
        google_required: false,
        google_authorized: true,
        google_email: "",
        ...info,
      }));
    }
    if (path === "/s/tok-test/open") return Promise.resolve(jsonResponse({ view }));
    if (path === "/s/tok-test/viewer") {
      return Promise.resolve(jsonResponse({ authenticated: false, email: null }));
    }
    if (/^\/s\/tok-test\/(videos\/[^/]+\/)?status$/.test(path)) {
      return Promise.resolve(jsonResponse({ active: true, expires_at: null }));
    }
    if (/^\/s\/tok-test\/(videos\/[^/]+\/)?progress$/.test(path)) {
      return Promise.resolve(jsonResponse({ position_ms: null }));
    }
    return Promise.resolve(jsonResponse({ error: "not found" }, 404));
  });
}

let wrappers: VueWrapper[] = [];

/**
 * The share client's read gate spaces safe reads by 200ms (api/retry.ts) —
 * let the spaced reads (info/progress/viewer) land before asserting.
 */
async function settle(): Promise<void> {
  await flushPromises();
  await new Promise((resolve) => setTimeout(resolve, 700));
  await flushPromises();
}

async function mountShare(view: Record<string, unknown>, info?: Record<string, unknown>): Promise<VueWrapper> {
  stubShareFetch(view, info);
  const wrapper = mount(SharePage, {
    attachTo: document.body,
    global: { stubs: { teleport: true } },
  });
  wrappers.push(wrapper);
  await settle();
  return wrapper;
}

beforeEach(() => {
  window.history.replaceState({}, "", "/s/tok-test/");
  document.body.innerHTML = "";
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("S08 capability matrix — only published capabilities render", () => {
  it("shows 字幕樣式/小節/Ask AI entries only when the share publishes them", async () => {
    const wrapper = await mountShare(wireView({
      captions: {
        enabled: true,
        id: "video-a",
        revision: 1,
        preference_scope: { share_id: "share-1", video_id: "video-a" },
        schema: { fields: [], groups: [] },
        duration_ms: 600_000,
        settings: { caption_mode: "bilingual" },
        segments: [{ id: 1, start_ms: 0, end_ms: 1000, source_text: "hi", translated_text: "嗨" }],
        translation_cues: [],
        layout: null,
      },
      chapters: { enabled: true, chapters: [{ title: "開場", points: [], start_ms: 0, end_ms: 1000 }] },
      ai: {
        enabled: true,
        vision_available: false,
        anonymous: { configured: true, used: 0, limit: 3, remaining: 3 },
        memory: { enabled: true, authenticated: false, scope: "guest" },
        web_search: { available: false, label: null },
      },
    }));
    expect(wrapper.get('[data-testid="share-caption-bar"] .caption-style-button').isVisible()).toBe(true);
    const menu = wrapper.get('[data-testid="share-actions-menu"]');
    expect(menu.find('[data-testid="share-tool-chapters"]').exists()).toBe(true);
    expect(menu.find('input[type="range"]').exists()).toBe(false);
    expect(wrapper.find('[data-testid="share-tool-ask"]').exists()).toBe(true);
    // Reading stays closed: the share API publishes no reading capability.
    expect(wrapper.find('[data-testid="share-tool-reading"]').exists()).toBe(false);
    expect(wrapper.find('[data-testid="share-reading-panel"]').exists()).toBe(false);

    // Opening the Ask dock shows the quota line and the four generic starters.
    await wrapper.get('[data-testid="share-tool-ask"]').trigger("click");
    await flushPromises();
    expect(wrapper.find('[data-testid="share-ask-panel"]').isVisible()).toBe(true);
    expect(wrapper.get('[data-testid="share-ask-quota"]').text()).toContain("匿名提問剩餘 3 次");
    expect(wrapper.findAll('[data-testid="share-ask-suggestion"]')).toHaveLength(4);
  });

  it("renders no un-authorized panel when every capability is closed", async () => {
    const wrapper = await mountShare(wireView());
    expect(wrapper.find(".caption-style-button").exists()).toBe(false);
    expect(wrapper.find('[data-testid="share-tool-chapters"]').exists()).toBe(false);
    expect(wrapper.find('[data-testid="share-tool-ask"]').exists()).toBe(false);
    expect(wrapper.find('[data-testid="share-tool-reading"]').exists()).toBe(false);
    expect(wrapper.find('[data-testid="share-dock"]').isVisible()).toBe(false);
    // The panels stay mounted like the legacy dock (hidden toggles) — what the
    // capability gates is their visibility, never a late-initialized fetch.
    expect(wrapper.find('[data-testid="share-ask-panel"]').isVisible()).toBe(false);
    expect(wrapper.find('[data-testid="share-chapters-panel"]').isVisible()).toBe(false);
    expect(wrapper.find('[data-testid="share-caption-settings"]').isVisible()).toBe(false);
    expect(wrapper.find('[data-testid="share-caption-bar"]').exists()).toBe(false);
    expect(wrapper.find('[data-testid="share-reading-panel"]').exists()).toBe(false);
  });

  it("gates the reading panel behind its capability payload only", async () => {
    const wrapper = await mountShare(wireView({
      reading: {
        documents: [
          { kind: "summary_zh", title: "繁體摘要", available: true, body: "重點整理", format_error: false },
        ],
        revision: 1,
        needs_update: false,
        stale_kinds: [],
        invalid_format_kinds: [],
      },
    }));
    expect(wrapper.find('[data-testid="share-tool-reading"]').exists()).toBe(true);
    await wrapper.get('[data-testid="share-more-actions"]').trigger("click");
    await wrapper.get('[data-testid="share-tool-reading"]').trigger("click");
    await flushPromises();
    expect(wrapper.find('[data-testid="share-reading-panel"]').isVisible()).toBe(true);
    expect(wrapper.find('[data-testid="share-reading-body"]').text()).toContain("重點整理");
    // Read-only: no generate/edit control exists in the viewer panel.
    expect(wrapper.text()).not.toContain("生成摘要");
    expect(wrapper.text()).not.toContain("下載／匯出字幕");
  });

  it("opens page preferences while the share is locked and restores focus on Escape", async () => {
    const wrapper = await mountShare(wireView(), { password_required: true });
    const more = wrapper.get('[data-testid="share-more-actions"]');
    await more.trigger("click");
    const menu = wrapper.get('[data-testid="share-actions-menu"]');
    expect(menu.findAll("h2").map((heading) => heading.text())).toEqual(["頁面顯示"]);
    expect(menu.get(".timezone-toggle").isVisible()).toBe(true);
    await menu.get(".theme-toggle").trigger("keydown", { key: "Escape" });
    expect(menu.isVisible()).toBe(false);
    expect(document.activeElement).toBe(more.element);
  });

  it("enables Ask AI capture when the video frame is ready and suspends it while seeking", async () => {
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue({ drawImage: vi.fn() } as unknown as CanvasRenderingContext2D);
    vi.spyOn(HTMLCanvasElement.prototype, "toDataURL").mockReturnValue("data:image/jpeg;base64,fixture");
    const wrapper = await mountShare(wireView({ ai: { enabled: true, vision_available: true } }));
    const player = wrapper.get<HTMLVideoElement>('[data-testid="player-video"]');
    const readyState = vi.spyOn(player.element, "readyState", "get").mockReturnValue(1);
    const seeking = vi.spyOn(player.element, "seeking", "get").mockReturnValue(false);
    vi.spyOn(player.element, "videoWidth", "get").mockReturnValue(320);
    vi.spyOn(player.element, "videoHeight", "get").mockReturnValue(180);
    await wrapper.get('[data-testid="share-tool-ask"]').trigger("click");
    const capture = wrapper.get<HTMLButtonElement>('[data-testid="share-ask-capture"]');
    expect(capture.element.disabled).toBe(true);

    readyState.mockReturnValue(2);
    await player.trigger("loadeddata");
    expect(capture.element.disabled).toBe(false);
    await capture.trigger("click");
    expect(wrapper.get('[data-testid="share-ask-time"]').text()).toBe("固定 0:00");

    seeking.mockReturnValue(true);
    await player.trigger("seeking");
    expect(capture.element.disabled).toBe(true);
    seeking.mockReturnValue(false);
    await player.trigger("seeked");
    expect(capture.element.disabled).toBe(false);
  });

  it("shows the snapshot preview after capturing from More and hides it when cleared", async () => {
    const drawImage = vi.fn();
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue({ drawImage } as unknown as CanvasRenderingContext2D);
    const wrapper = await mountShare(wireView());
    const player = wrapper.get<HTMLVideoElement>('[data-testid="player-video"]');
    vi.spyOn(player.element, "readyState", "get").mockReturnValue(2);
    vi.spyOn(player.element, "videoWidth", "get").mockReturnValue(320);
    vi.spyOn(player.element, "videoHeight", "get").mockReturnValue(180);
    await player.trigger("loadeddata");

    const more = wrapper.get('[data-testid="share-more-actions"]');
    await more.trigger("click");
    await wrapper.get('[data-testid="share-snapshot-button"]').trigger("click");

    const snapshot = wrapper.get('[data-testid="share-snapshot"]');
    expect(drawImage).toHaveBeenCalledWith(player.element, 0, 0, 320, 180);
    expect(snapshot.isVisible()).toBe(true);
    expect(snapshot.text()).toContain("保留目前字幕");
    expect(wrapper.get('[data-testid="share-actions-menu"]').isVisible()).toBe(false);
    expect(document.activeElement).toBe(more.element);
    await snapshot.get('[data-testid="share-snapshot-clear"]').trigger("click");
    expect(snapshot.isVisible()).toBe(false);
  });

  it("keeps the mobile list collapsed at playback start and the desktop list independently collapsible", async () => {
    const viewport = new EventTarget();
    let narrow = true;
    vi.stubGlobal("matchMedia", (query: string) => ({
      get matches() { return narrow && query === "(max-width: 860px)"; },
      addEventListener: viewport.addEventListener.bind(viewport),
      removeEventListener: viewport.removeEventListener.bind(viewport),
    }));
    const wrapper = await mountShare(wireView());
    const toggle = wrapper.get('[data-testid="share-list-toggle"]');
    const sidebarToggle = wrapper.get<HTMLButtonElement>('[data-testid="share-sidebar-toggle"]');
    expect(toggle.attributes("aria-expanded")).toBe("false");
    expect(document.body.classList.contains("library-open")).toBe(false);
    await toggle.trigger("click");
    expect(toggle.attributes("aria-expanded")).toBe("true");
    await sidebarToggle.trigger("keydown", { key: "Escape" });
    expect(toggle.attributes("aria-expanded")).toBe("false");
    expect(document.activeElement).toBe(toggle.element);

    await toggle.trigger("click");
    sidebarToggle.element.focus();
    await sidebarToggle.trigger("click");
    expect(toggle.attributes("aria-expanded")).toBe("false");
    expect(document.activeElement).toBe(toggle.element);

    await toggle.trigger("click");
    narrow = false;
    viewport.dispatchEvent(new Event("change"));
    await flushPromises();
    expect(document.body.classList.contains("library-open")).toBe(false);
    await sidebarToggle.trigger("click");
    expect(sidebarToggle.attributes("aria-expanded")).toBe("false");
    expect(document.body.classList.contains("sidebar-collapsed")).toBe(true);
  });

  it("keeps the viewer identity entry member-only (S11) and never creates a session", async () => {
    stubShareFetch(wireView());
    vi.unstubAllGlobals();
    REQUESTS.length = 0;
    vi.stubGlobal("fetch", (input: string | URL | Request, init?: RequestInit) => {
      const path = new URL(String(input), "http://localhost").pathname;
      const method = init?.method ?? "GET";
      REQUESTS.push({ path, method });
      if (path === "/api/app-version") {
        return Promise.resolve(jsonResponse({ revision: "a".repeat(64), version: "test" }));
      }
      if (path === "/s/tok-test/viewer") {
        return Promise.resolve(jsonResponse({ authenticated: true, email: "viewer@x.test" }));
      }
      if (path === "/s/tok-test/info") {
        return Promise.resolve(jsonResponse({
          password_required: false, google_required: false, google_authorized: true, google_email: "",
        }));
      }
      if (path === "/s/tok-test/open") return Promise.resolve(jsonResponse({ view: wireView() }));
      return Promise.resolve(jsonResponse({ active: true, expires_at: null }));
    });
    const wrapper = mount(SharePage, { attachTo: document.body, global: { stubs: { teleport: true } } });
    wrappers.push(wrapper);
    await settle();

    // S11 — the signed-in viewer sees their own history entry (never the owner's).
    const link = wrapper.get('[data-testid="share-history-link"]');
    expect(link.text()).toBe("viewer@x.test：個人觀看紀錄");
    expect(link.attributes("href")).toBe("/history");
    // No application-session call is ever made from the viewer page (A06).
    expect(REQUESTS.every((entry) => !entry.path.startsWith("/api/session"))).toBe(true);
    // S12 — opening the page and loading metadata is not a watch.
    expect(REQUESTS.some((entry) => entry.path.includes("/watch"))).toBe(false);
  });
});
