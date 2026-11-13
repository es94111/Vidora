import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia } from "pinia";
import HistoryPage from "@/pages/HistoryPage.vue";
import type { ResponseLike } from "@/api/transport";

// A01/A02（session 檢查與轉址呼叫點）、A09（登出清理）、U02（時區顯示）、
// U05（載入／空／錯誤狀態）在頁面層的驗證；分支細節見
// tests/vue/features/history-flow.test.ts。

let wrappers: VueWrapper[] = [];
let fetchCalls: Array<{ url: string; init: RequestInit | undefined }> = [];
let routes: Record<string, ResponseLike> = {};

function jsonResponse(status: number, body: unknown, headers: Record<string, string> = {}): ResponseLike {
  const lowered: Record<string, string> = { "content-type": "application/json" };
  for (const [key, value] of Object.entries(headers)) lowered[key.toLowerCase()] = value;
  return {
    ok: status >= 200 && status < 300,
    status,
    headers: { get: (name: string) => lowered[name.toLowerCase()] ?? null },
    text: async () => JSON.stringify(body),
    blob: async () => new Blob(),
    json: async () => body,
  };
}

function sessionOk(displayName?: string): Record<string, unknown> {
  return displayName
    ? { authenticated: true, email: "owner@vidora.test", display_name: displayName }
    : { authenticated: true, email: "owner@vidora.test" };
}

beforeEach(() => {
  wrappers = [];
  fetchCalls = [];
  routes = {
    "/api/app-version": jsonResponse(200, { revision: "a".repeat(64), version: "1.0.0" }),
    "/api/session": jsonResponse(200, sessionOk("Owner")),
    "/api/config": jsonResponse(200, {}),
    "/api/user/history": jsonResponse(200, {
      items: [
        { path: "/s/tok/?resume=abc-1", label: "資料夾名稱", updated_at: "2024-01-01T00:00:00Z" },
        { path: "https://evil.example/s/x/?resume=1", updated_at: "2024-01-02T00:00:00Z" },
        { path: "/s/tok/sub/?resume=1", updated_at: "2024-01-03T00:00:00Z" },
      ],
    }),
    "/auth/logout": jsonResponse(200, {}),
  };
  vi.stubGlobal("fetch", (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input);
    fetchCalls.push({ url, init });
    return Promise.resolve(routes[url] ?? jsonResponse(404, {}));
  });
  // 共用偏好 singleton 的跨測試重置（U01/U02）。
  window.localStorage.clear();
  window.dispatchEvent(new StorageEvent("storage", { key: "vidora-theme", newValue: null }));
  window.dispatchEvent(new StorageEvent("storage", { key: "vidora.timezone", newValue: null }));
  window.history.replaceState(null, "", "/history");
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

function mountHistory(): VueWrapper {
  const wrapper = mount(HistoryPage, { global: { plugins: [createPinia()] } });
  wrappers.push(wrapper);
  return wrapper;
}

function calledUrls(): string[] {
  // 更新提示的 /api/app-version 輪詢與本頁流程無關，呼叫點斷言只看頁面流程。
  return fetchCalls.map((call) => call.url).filter((url) => url !== "/api/app-version");
}

describe("pages/HistoryPage（static/history.html 結構與列表）", () => {
  it("renders the legacy page structure and the sanitized list (A02)", async () => {
    const wrapper = mountHistory();
    // 首次載入狀態（U05）。
    expect(wrapper.find("#historyStatus").text()).toBe("正在載入紀錄…");
    await flushPromises();

    expect(wrapper.find('main[data-vidora-page="history"]').exists()).toBe(true);
    expect(wrapper.find("h1#historyTitle").text()).toBe("個人觀看紀錄");
    expect(wrapper.find("a.history-brand").attributes("aria-label")).toBe("Vidora 個人觀看紀錄");
    expect(wrapper.find(".history-header p").text()).toBe(
      "只列出仍有效的分享連結。開啟後仍須通過分享密碼或電子郵件驗證。",
    );
    expect(wrapper.find("#historyStatus").text()).toBe("以下紀錄只屬於目前登入帳號。");
    expect(wrapper.find("#historyAccount").attributes("hidden")).toBeUndefined();
    expect(wrapper.find("#historyEmail").text()).toBe("Owner (owner@vidora.test)");
    expect(wrapper.find("a[href='/']").text()).toBe("返回官網");
    expect(wrapper.find("#historyLogout").text()).toBe("登出");

    // 三筆來源只留合法分享連結（safeSharePath），並顯示 API 提供的分享目標名稱。
    const items = wrapper.findAll("#historyItems li");
    expect(items).toHaveLength(1);
    expect(items[0].find("a").text()).toBe("資料夾名稱");
    expect(items[0].find("a").attributes("href")).toBe("/s/tok/?resume=abc-1");
    const time = items[0].find("time");
    expect(time.attributes("datetime")).toBe("2024-01-01T00:00:00Z");
    expect(time.text()).toContain("UTC+8");
    expect(calledUrls()).toEqual(["/api/session", "/api/config", "/api/user/history"]);
  });

  it("U02 時區切換重算顯示，datetime 與 API 契約不變", async () => {
    const wrapper = mountHistory();
    await flushPromises();
    expect(wrapper.find("#historyItems time").text()).toContain("08:00:00");

    const select = wrapper.find("label.timezone-toggle select");
    expect(select.attributes("aria-label")).toBe("日期時間顯示時區");
    await select.setValue("UTC");
    const time = wrapper.find("#historyItems time");
    expect(time.text()).toContain("00:00:00");
    expect(time.text()).toContain(" UTC");
    expect(time.text()).not.toContain("UTC+8");
    expect(time.attributes("datetime")).toBe("2024-01-01T00:00:00Z");
    expect(window.localStorage.getItem("vidora.timezone")).toBe("UTC");
  });

  it("U05 空列表與錯誤狀態保留 legacy 文案", async () => {
    routes["/api/user/history"] = jsonResponse(200, { items: [] });
    const empty = mountHistory();
    await flushPromises();
    expect(empty.find("#historyStatus").text()).toBe("目前沒有仍有效的分享觀看紀錄。");
    expect(empty.findAll("#historyItems li")).toHaveLength(0);

    routes["/api/user/history"] = jsonResponse(500, { error: "資料庫忙碌。" });
    const failed = mountHistory();
    await flushPromises();
    expect(failed.find("#historyStatus").text()).toBe("無法載入觀看紀錄。");
    const error = failed.find("#historyError");
    expect(error.attributes("role")).toBe("alert");
    expect(error.text()).toBe("資料庫忙碌。");
    expect(error.attributes("hidden")).toBeUndefined();
  });
});

describe("pages/HistoryPage session 與登出（A01/A09）", () => {
  it("A01 未登入：不載入觀看紀錄，交給既有登入流程", async () => {
    routes["/api/session"] = jsonResponse(200, { authenticated: false });
    const wrapper = mountHistory();
    await flushPromises();
    expect(calledUrls()).toEqual(["/api/session", "/api/config"]);
    expect(wrapper.find("#historyAccount").attributes("hidden")).toBeDefined();
  });

  it("A09 登出：POST /auth/logout 並清理授權狀態", async () => {
    const wrapper = mountHistory();
    await flushPromises();
    const logout = wrapper.find("#historyLogout");
    await logout.trigger("click");
    await flushPromises();

    const call = fetchCalls.find((entry) => entry.url === "/auth/logout");
    expect(call?.init?.method).toBe("POST");
    expect(call?.init?.body).toBe("{}");
    expect((call?.init?.headers ?? {}) as Record<string, string>).toMatchObject({
      "Content-Type": "application/json",
    });
    // 授權狀態清除（帳號區隱藏），並走既有 /login 流程。
    expect(wrapper.find("#historyAccount").attributes("hidden")).toBeDefined();
  });

  it("A09 登出失敗：顯示 legacy 錯誤文案並恢復按鈕", async () => {
    routes["/auth/logout"] = jsonResponse(500, {});
    const wrapper = mountHistory();
    await flushPromises();
    const logout = wrapper.find("#historyLogout");
    await logout.trigger("click");
    await flushPromises();
    expect(wrapper.find("#historyError").text()).toBe("登出失敗，請重試。");
    expect(logout.attributes("disabled")).toBeUndefined();
    expect(wrapper.find("#historyAccount").attributes("hidden")).toBeUndefined();
  });
});
