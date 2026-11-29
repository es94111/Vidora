import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia } from "pinia";
import WorkspacePage from "@/pages/WorkspacePage.vue";
import { WORKSPACE_SIDEBAR_COLLAPSED_KEY } from "@/features/workspace/layoutPreferences";
import { useLibraryStore, LIBRARY_SELECTION_KEY, LIBRARY_COPY } from "@/stores/library";
import { useToast, type ToastKind } from "@/composables/useToast";
import type { ResponseLike } from "@/api/transport";

// W07 page-level integration: the session and library bootstrap,
// the auth gate + no-JS fallback copy (static/index.html), `#video=` /
// `vidora:library-selection` boot restore (L06/5.6) and the window listeners
// (hashchange app.ts:6776-6780, beforeunload app.ts:6771-6775, "/" app.ts:5945).
// The api layer is mocked at the network boundary (fetch double).

const ID_A = "aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa";
const ID_C = "cccccccc-1111-4222-8333-cccccccccccc";

let wrappers: VueWrapper[] = [];
let toastCalls: string[] = [];
let calls: string[] = [];
let sessionBody: Record<string, unknown>;
let videoDetail: Record<string, unknown> | null;
let listRows: Array<Record<string, unknown>>;
let failSession: boolean;
let configResponse: ResponseLike | Promise<ResponseLike>;
let undoResponse: ResponseLike | Promise<ResponseLike>;

function jsonResponse(status: number, body: unknown): ResponseLike {
  return {
    ok: status >= 200 && status < 300,
    status,
    headers: { get: (name: string) => (name.toLowerCase() === "content-type" ? "application/json" : null) },
    text: async () => JSON.stringify(body),
    blob: async () => new Blob(),
    json: async () => body,
  };
}

function route(url: string): ResponseLike | Promise<ResponseLike> {
  calls.push(url);
  const parsed = new URL(url, "http://localhost/workspace");
  const path = parsed.pathname;
  if (failSession && path === "/api/session") throw new Error("network down");
  if (path === "/api/session") return jsonResponse(200, sessionBody);
  if (path === "/api/config") return configResponse;
  if (path === "/api/app-version") return jsonResponse(200, { revision: "a".repeat(64), version: "1.0.0" });
  if (path === "/api/videos/move-undos") return undoResponse;
  if (path === "/api/folders") return jsonResponse(200, { folders: [{ id: "f-1", name: "課程", archived: parsed.searchParams.get("archived") === "1", video_count: 1 }] });
  if (/^\/api\/folders\/[^/]+\/order$/.test(path)) return jsonResponse(200, { videos: [], revision: 1 });
  if (/^\/api\/videos\/[^/]+$/.test(path)) {
    return videoDetail ? jsonResponse(200, { video: videoDetail }) : jsonResponse(404, {});
  }
  if (path === "/api/videos") {
    return jsonResponse(200, { videos: listRows, total: listRows.length });
  }
  return jsonResponse(404, {});
}

/** Wire-shape rows (HTTP fields stay snake_case, 1.4.4). */
function listRow(id: string, overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    id,
    title: `影片 ${id.slice(0, 4)}`,
    translated_title: null,
    filename: "clip.mp4",
    folder_id: "f-1",
    has_media: true,
    duration_ms: 600_000,
    media_size_bytes: 2048,
    media_key: `key-${id.slice(0, 4)}`,
    last_played_ms: 0,
    favorite: false,
    source_url: null,
    tags: [],
    current_subtitle_revision: null,
    segment_count: 0,
    ...overrides,
  };
}

function detailBody(id: string): Record<string, unknown> {
  return { ...listRow(id), folder_archived: false, playback: null };
}

async function flushAll(): Promise<void> {
  // The shared read gate spaces requests ~200ms apart and safe reads back off
  // over seconds (api/retry.ts); advance fake time so bootstrap drains fully.
  for (let round = 0; round < 24; round += 1) {
    await vi.advanceTimersByTimeAsync(250);
    await flushPromises();
  }
}

async function mountPage(): Promise<VueWrapper> {
  const wrapper = mount(WorkspacePage, {
    attachTo: document.body,
    global: { plugins: [createPinia()], stubs: { teleport: true } },
  });
  wrappers.push(wrapper);
  await flushAll();
  return wrapper;
}

beforeEach(() => {
  vi.useFakeTimers();
  wrappers = [];
  calls = [];
  toastCalls = [];
  sessionBody = { authenticated: true, email: "owner@vidora.test", display_name: "Owner", auth_enabled: true };
  videoDetail = detailBody(ID_A);
  listRows = [listRow(ID_A), listRow(ID_C)];
  failSession = false;
  configResponse = jsonResponse(200, {});
  undoResponse = jsonResponse(200, { undos: [] });
  useToast().clear();
  // Toasts auto-dismiss after ~3s, which the fake-time bootstrap advance would
  // swallow — record `show` calls instead of asserting live toast state.
  vi.spyOn(useToast(), "show").mockImplementation(function (this: unknown, kind: ToastKind, message: string) {
    void kind;
    void this;
    toastCalls.push(message);
    return 0;
  });
  window.localStorage.clear();
  window.history.replaceState(null, "", "/workspace");
  vi.stubGlobal("fetch", (input: string | URL | Request, init?: RequestInit) => {
    void init;
    return Promise.resolve(route(String(input)));
  });
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  vi.useRealTimers();
  window.localStorage.clear();
  window.history.replaceState(null, "", "/workspace");
});

describe("pages/WorkspacePage — boot order", () => {
  it("shows library rows while the feature config and move undos are pending", async () => {
    let finishConfig: (value: ResponseLike) => void = () => undefined;
    let finishUndos: (value: ResponseLike) => void = () => undefined;
    configResponse = new Promise((resolve) => { finishConfig = resolve; });
    undoResponse = new Promise((resolve) => { finishUndos = resolve; });
    const wrapper = await mountPage();
    const sessionIndex = calls.findIndex((url) => url === "/api/session");
    const configIndex = calls.findIndex((url) => url === "/api/config");
    const listIndex = calls.findIndex((url) => url.startsWith("/api/videos?"));
    expect(sessionIndex).toBeGreaterThanOrEqual(0);
    expect(configIndex).toBeGreaterThan(sessionIndex);
    expect(listIndex).toBeGreaterThan(sessionIndex);
    expect(wrapper.get("#appShell, [data-testid='workspace-shell']").attributes("hidden")).toBeUndefined();
    expect(wrapper.get("#authGate").attributes("hidden")).toBeDefined();
    expect(wrapper.get(".library-video-row").text()).toContain("影片 aaaa");
    finishConfig(jsonResponse(200, {}));
    finishUndos(jsonResponse(200, { undos: [] }));
  });

  it("opens a direct #video deep link before the plain refresh (L06)", async () => {
    window.history.replaceState(null, "", `/workspace#video=${ID_C}`);
    videoDetail = { ...detailBody(ID_C), folder_id: "f-1" };
    const wrapper = await mountPage();
    const detailIndex = calls.findIndex((url) => url === `/api/videos/${ID_C}`);
    const listIndex = calls.findIndex((url) => url.startsWith("/api/videos?"));
    expect(detailIndex).toBeGreaterThanOrEqual(0);
    expect(calls.filter((url) => url === `/api/videos/${ID_C}`)).toHaveLength(1);
    expect(listIndex).toBeGreaterThan(detailIndex);
    expect(window.location.hash).toBe(`#video=${ID_C}`);
    expect(wrapper.get("#videoTitle").text()).toContain("影片 cccc");
  });

  it("restores the saved folder selection before falling back (5.6)", async () => {
    window.localStorage.setItem(LIBRARY_SELECTION_KEY, JSON.stringify({ folderId: "f-1", archived: false }));
    await mountPage();
    expect(calls.some((url) => url === "/api/folders/f-1/order")).toBe(true);
    expect(window.localStorage.getItem(LIBRARY_SELECTION_KEY)).toBeTruthy();
    // X16: nothing beyond the whitelist key is persisted.
    expect(window.localStorage.length).toBe(1);
  });

  it("reselects on hashchange (back/forward) through the legacy regex (L06)", async () => {
    const wrapper = await mountPage();
    window.history.replaceState(null, "", `/workspace#video=${ID_C}`);
    videoDetail = { ...detailBody(ID_C) };
    window.dispatchEvent(new HashChangeEvent("hashchange"));
    await flushAll();
    expect(calls).toContain(`/api/videos/${ID_C}`);
    expect(wrapper.get("#videoTitle").text()).toContain("影片 cccc");
  });

  it("uses a workspace dialog for a dirty switch and restores the URL on Escape", async () => {
    window.history.replaceState(null, "", `/workspace#video=${ID_A}`);
    const wrapper = await mountPage();
    const unguard = useLibraryStore().registerGuardProbe("test-draft", () => true);
    const nativeConfirm = vi.spyOn(window, "confirm").mockImplementation(() => {
      throw new Error("a workspace action opened a browser dialog");
    });
    window.history.replaceState(null, "", `/workspace#video=${ID_C}`);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
    await flushPromises();

    const confirmation = wrapper.get(".workspace-confirm-dialog");
    expect(confirmation.attributes("aria-label")).toBe("放棄編輯變更？");
    const focusedControl = confirmation.get("[data-dialog-autofocus]").element;
    expect(focusedControl).toBe(document.activeElement);
    focusedControl.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
    await flushPromises();
    expect(window.location.hash).toBe(`#video=${ID_A}`);
    expect(useLibraryStore().currentVideo?.id).toBe(ID_A);
    expect(useLibraryStore().guardActive()).toBe(true);
    expect(calls).not.toContain(`/api/videos/${ID_C}`);
    expect(nativeConfirm).not.toHaveBeenCalled();
    unguard();
  });
});

describe("pages/WorkspacePage — gate, fallback copy and navigation", () => {
  it("shows the legacy auth gate copy for unauthenticated sessions", async () => {
    sessionBody = { authenticated: false };
    const wrapper = await mountPage();
    expect(wrapper.get("#authGate").attributes("hidden")).toBeUndefined();
    expect(wrapper.get("#authMessage").text()).toBe("請使用 Google 帳號登入；新帳號依站台註冊政策加入。");
    expect(wrapper.get("#googleLoginButton").attributes("href")).toBe("/login");
    expect(wrapper.find("[data-testid='workspace-shell']").exists()).toBe(false);
    expect(calls.some((url) => url.startsWith("/api/videos") || url.startsWith("/api/jobs"))).toBe(false);
  });

  it("keeps the connection-failure gate readable (app.ts:6828-6832)", async () => {
    failSession = true;
    const wrapper = await mountPage();
    expect(wrapper.get("#authGate").attributes("hidden")).toBeUndefined();
    expect(wrapper.get("#authMessage").text()).toContain("Vidora 無法連線：");
  });

  it("outputs the no-JS fallback copy verbatim (1.4.11)", async () => {
    const wrapper = await mountPage();
    const fallback = wrapper.get("noscript").text();
    expect(fallback).toContain("Vidora 影片學習工作區需要 JavaScript。");
    expect(fallback).toContain("從影片庫選擇一部影片，或加入新的學習素材。");
    expect(fallback).toContain("不會自動開啟影片，學習步調由你決定。");
  });

  it("announces the legacy auth_error notices (app.ts:6825-6826)", async () => {
    window.history.replaceState(null, "", "/workspace?auth_error=cancelled");
    await mountPage();
    expect(toastCalls).toContain("已取消 Google 登入");
  });

  it('"/" jumps to the library search outside text fields (app.ts:5945)', async () => {
    window.localStorage.setItem(WORKSPACE_SIDEBAR_COLLAPSED_KEY, "1");
    const wrapper = await mountPage();
    const shell = wrapper.get("#appShell");
    expect(shell.classes()).toContain("sidebar-collapsed");
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "/", bubbles: true, cancelable: true }));
    await flushPromises();
    expect(shell.classes()).not.toContain("sidebar-collapsed");
    expect(document.activeElement?.id).toBe("librarySearch");
    // Inside the field the keystroke belongs to the field (G20).
    const input = wrapper.get("#librarySearch").element as HTMLInputElement;
    input.focus();
    const typed = new KeyboardEvent("keydown", { key: "/", bubbles: true, cancelable: true });
    input.dispatchEvent(typed);
    expect(typed.defaultPrevented).toBe(false);
  });

  it("protects the leave only while editor/upload probes report work (L09)", async () => {
    await mountPage();
    const store = useLibraryStore();
    const event = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(event);
    expect(event.defaultPrevented).toBe(false);

    const off = store.registerGuardProbe("editor-draft", () => true);
    const guarded = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(guarded);
    expect(guarded.defaultPrevented).toBe(true);
    off();
  });

  it("reports a missing #video target with the quiet legacy copy (L06)", async () => {
    window.history.replaceState(null, "", `/workspace#video=${ID_A}`);
    videoDetail = null;
    await mountPage();
    expect(window.location.hash).toBe("");
    expect(toastCalls).toContain(LIBRARY_COPY.hashVideoMissing);
  });
});
