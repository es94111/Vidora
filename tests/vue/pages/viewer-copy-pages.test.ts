import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia } from "pinia";
import HomePage from "@/pages/HomePage.vue";
import LoginPage from "@/pages/LoginPage.vue";
import ShareLoginPage from "@/pages/ShareLoginPage.vue";
import HistoryPage from "@/pages/HistoryPage.vue";
import type { ResponseLike } from "@/api/transport";

// AGENTS.md 產品決策 + 計畫 V01/X33/1.4.8：mount 四個 W05 頁面（含錯誤／空／
// 更新提示等狀態）後動態掃描渲染輸出（含 title / aria-label），不得出現
// 觀看事件、提問保存、管理紀錄之類的揭露字樣。掃描方式沿用
// tests/vue/components/viewer-copy.test.ts。

const FORBIDDEN = [
  "觀看事件",
  "管理紀錄",
  "保存 90 天",
  "90 天",
  "活動紀錄",
  "提問保存",
  "本次觀看有效至",
  "個人對話與管理提問紀錄分開保存",
];

let wrappers: VueWrapper[] = [];
let routes: Record<string, ResponseLike> = {};

function jsonResponse(status: number, body: unknown): ResponseLike {
  return {
    ok: status >= 200 && status < 300,
    status,
    headers: { get: () => "application/json" },
    text: async () => JSON.stringify(body),
    blob: async () => new Blob(),
    json: async () => body,
  };
}

function collectedText(root: ParentNode): string {
  const parts: string[] = [];
  const walk = (node: ParentNode): void => {
    for (const child of Array.from(node.childNodes)) {
      if (child.nodeType === Node.TEXT_NODE) parts.push(child.textContent ?? "");
      else if (child instanceof HTMLElement) {
        parts.push(child.getAttribute("title") ?? "");
        parts.push(child.getAttribute("aria-label") ?? "");
        walk(child);
      }
    }
  };
  walk(root);
  return parts.join("\n");
}

beforeEach(() => {
  wrappers = [];
  routes = {
    "/api/app-version": jsonResponse(200, { revision: "b".repeat(64), version: "2.0.0" }),
    "/api/auth/config": jsonResponse(200, { enabled: false }),
    "/api/session": jsonResponse(200, { authenticated: true, email: "owner@vidora.test" }),
    "/api/config": jsonResponse(200, {}),
    "/api/user/history": jsonResponse(200, {
      items: [{ path: "/s/tok/?resume=abc", label: "單部影片名稱", updated_at: "2024-01-01T00:00:00Z" }],
    }),
  };
  vi.stubGlobal("fetch", (input: string | URL | Request) => {
    const url = String(input);
    return Promise.resolve(routes[url] ?? jsonResponse(404, {}));
  });
  vi.spyOn(console, "error").mockImplementation(() => undefined);
  // 讓 useUpdateNotice 進入「新版已就緒」狀態，掃描可見提示文案。
  const meta = document.createElement("meta");
  meta.setAttribute("name", "vidora-app-revision");
  meta.setAttribute("content", "a".repeat(64));
  meta.setAttribute("data-test", "page-revision");
  document.head.append(meta);
  window.localStorage.clear();
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.head.querySelectorAll('[data-test="page-revision"]').forEach((node) => node.remove());
  document.body.innerHTML = "";
});

function attach(component: typeof HomePage | typeof LoginPage | typeof ShareLoginPage | typeof HistoryPage, pinia = false): VueWrapper {
  const wrapper = mount(component, {
    attachTo: document.body,
    global: pinia ? { plugins: [createPinia()] } : {},
  });
  wrappers.push(wrapper);
  return wrapper;
}

describe("viewer copy dynamic check（V01，W05 四頁）", () => {
  it("renders all four pages with panels and states free of forbidden disclosure text", async () => {
    // 首頁（含新版更新提示狀態）。
    attach(HomePage);
    // 登入（auth_error 錯誤狀態）。
    window.history.replaceState(null, "", "/login?auth_error=missing_code");
    attach(LoginPage);
    // 分享登入（無效來源錯誤狀態）。
    window.history.replaceState(null, "", "/s/tok77/not-login");
    attach(ShareLoginPage);
    // 觀看紀錄（列表＋登出列）。
    window.history.replaceState(null, "", "/history");
    attach(HistoryPage, true);
    await flushPromises();

    const rendered = collectedText(document.body);
    // 各狀態真的有渲染出來，掃描才有意義。
    expect(rendered).toContain("新版已就緒");
    expect(rendered).toContain("Google 沒有回傳登入碼，請再試一次。");
    expect(rendered).toContain("分享連結無效，請從原分享頁重新開啟。");
    expect(rendered).toContain("單部影片名稱");
    for (const token of FORBIDDEN) {
      expect(rendered).not.toContain(token);
    }
  });

  it("keeps the empty and error history states free of forbidden disclosure text", async () => {
    routes["/api/user/history"] = jsonResponse(500, { error: "資料庫忙碌。" });
    window.history.replaceState(null, "", "/history");
    attach(HistoryPage, true);
    await flushPromises();
    const rendered = collectedText(document.body);
    expect(rendered).toContain("無法載入觀看紀錄。");
    for (const token of FORBIDDEN) {
      expect(rendered).not.toContain(token);
    }
  });
});
