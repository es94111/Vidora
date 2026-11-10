import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import ShareLoginPage from "@/pages/ShareLoginPage.vue";
import type { ResponseLike } from "@/api/transport";

// A05（無效來源／錯誤與返回入口）、A06/X07（分享登入目的地與身份語意分離）
// 在頁面層的驗證。

let wrappers: VueWrapper[] = [];
let fetchCalls: Array<{ url: string; init: RequestInit | undefined }> = [];
let responses: ResponseLike[] = [];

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

function push(...items: ResponseLike[]): void {
  responses.push(...items);
}

beforeEach(() => {
  wrappers = [];
  fetchCalls = [];
  responses = [];
  vi.stubGlobal("fetch", (input: string | URL | Request, init?: RequestInit) => {
    fetchCalls.push({ url: String(input), init });
    const next = responses.shift();
    return Promise.resolve(next ?? jsonResponse(500, {}));
  });
  window.history.replaceState(null, "", "/s/tok77/login");
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

function mountShareLogin(): VueWrapper {
  const wrapper = mount(ShareLoginPage);
  wrappers.push(wrapper);
  return wrapper;
}

describe("pages/ShareLoginPage（static/share-login.html 結構與文案）", () => {
  it("renders the share verification copy and wires the share entries (A06/X07)", async () => {
    push(jsonResponse(200, { enabled: false }));
    const wrapper = mountShareLogin();
    await flushPromises();
    const main = wrapper.find('main[data-vidora-page="share-login"]');
    expect(main.exists()).toBe(true);
    expect(wrapper.find("p.eyebrow").text()).toBe("VIDORA 分享觀看");
    expect(wrapper.find("h1#loginTitle").text()).toBe("驗證分享觀看權限");
    expect(wrapper.find("p.login-copy").text()).toBe("請使用分享者指定的 Google 帳號。");
    expect(wrapper.find("button#googleLoginButton").text()).toContain("使用 Google 驗證");
    expect(wrapper.html()).toContain("登入需要 JavaScript 才能完成安全驗證。");

    // 分享登入目的地與一般登入分開（X07）：表單與返回入口都指向分享作用域。
    const form = wrapper.find("form#loginForm");
    expect(form.attributes("action")).toBe("/s/tok77/google");
    const back = wrapper.find("a#shareLoginBack");
    expect(back.text()).toBe("返回分享頁");
    expect(back.attributes("href")).toBe("/s/tok77/");
    // 分享登入不載入任何成員 session／工作區端點。
    expect(fetchCalls.map((call) => call.url)).toEqual(["/api/auth/config"]);
  });

  it("shows the legacy invalid-share error and initializes nothing else (A05)", async () => {
    window.history.replaceState(null, "", "/s/tok77/not-login");
    const wrapper = mountShareLogin();
    await flushPromises();
    const error = wrapper.find("p#loginError");
    expect(error.text()).toBe("分享連結無效，請從原分享頁重新開啟。");
    expect(error.attributes("hidden")).toBeUndefined();
    expect(fetchCalls).toEqual([]);
    expect(wrapper.find("button#googleLoginButton").attributes("disabled")).toBeDefined();
    expect(wrapper.find("a#shareLoginBack").attributes("href")).toBe("./");
  });
});

describe("pages/ShareLoginPage 分享身份語意（A06）", () => {
  it("posts to the share-scoped endpoint and rejects a non-Google target", async () => {
    push(jsonResponse(200, { enabled: false }));
    const wrapper = mountShareLogin();
    await flushPromises();
    push(jsonResponse(200, { authorization_url: "https://evil.example/oauth" }));

    await wrapper.find("button#googleLoginButton").trigger("click");
    await flushPromises();

    const oauth = fetchCalls.find((call) => call.url === "/s/tok77/google");
    expect(oauth).toBeDefined();
    expect(oauth?.init?.method).toBe("POST");
    const headers = (oauth?.init?.headers ?? {}) as Record<string, string>;
    expect(headers["Content-Type"]).toBe("application/json");
    // 只建立分享身份：分享登入永遠不碰成員的 /auth/google。
    expect(fetchCalls.map((call) => call.url)).not.toContain("/auth/google");
    expect(wrapper.find("p#loginError").text()).toBe("Google 驗證網址無效，請稍後重試。");
  });
});
