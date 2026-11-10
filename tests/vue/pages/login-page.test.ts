import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import LoginPage from "@/pages/LoginPage.vue";
import type { ResponseLike } from "@/api/transport";
import type { TurnstileHost, TurnstileOptions, TurnstileWidget } from "@/features/auth/turnstile";

// A03（Turnstile 單一 widget／成功・失敗・過期）、A04（429 冷卻與 disabled）、
// A05（auth_error 錯誤與返回流程）在頁面層的驗證；呼叫點細節見
// tests/vue/features/login-flow.test.ts。

interface FakeTurnstile extends TurnstileWidget {
  renders: TurnstileOptions[];
  resets: number;
  removed: number;
}

function fakeTurnstile(): FakeTurnstile {
  const api: FakeTurnstile = {
    renders: [],
    resets: 0,
    removed: 0,
    render(_target, options) {
      api.renders.push(options);
      return "widget-1";
    },
    reset() {
      api.resets += 1;
    },
    remove() {
      api.removed += 1;
    },
  };
  return api;
}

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
  window.history.replaceState(null, "", "/login");
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  delete (window as unknown as TurnstileHost).turnstile;
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.head.querySelectorAll('script[src*="challenges.cloudflare.com"]').forEach((node) => node.remove());
  document.body.innerHTML = "";
});

function mountLogin(): VueWrapper {
  const wrapper = mount(LoginPage);
  wrappers.push(wrapper);
  return wrapper;
}

describe("pages/LoginPage（static/login.html 結構與文案）", () => {
  it("renders the legacy auth card copy and markup verbatim", async () => {
    push(jsonResponse(200, { enabled: false }));
    const wrapper = mountLogin();
    await flushPromises();
    const main = wrapper.find('main[data-vidora-page="login"]');
    expect(main.exists()).toBe(true);
    expect(main.attributes("aria-labelledby")).toBe("loginTitle");
    expect(wrapper.find("p.eyebrow").text()).toBe("VIDORA 私人影片庫");
    expect(wrapper.find("h1#loginTitle").text()).toBe("登入你的影片庫");
    expect(wrapper.find("p.login-copy").text()).toBe("請使用 Google 帳號登入。");
    const error = wrapper.find("p#loginError");
    expect(error.attributes("role")).toBe("alert");
    expect(error.attributes("hidden")).toBeDefined();
    const form = wrapper.find("form#loginForm");
    expect(form.attributes("method")).toBe("post");
    expect(form.attributes("action")).toBe("/auth/google");
    expect(wrapper.find("#loginChallenge").attributes("aria-label")).toBe("登入安全驗證");
    const button = wrapper.find("button#googleLoginButton");
    expect(button.text()).toContain("使用 Google 登入");
    expect(button.attributes("type")).toBe("submit");
    expect(wrapper.html()).toContain("登入需要 JavaScript 才能完成安全驗證。");
    expect(wrapper.find("p.login-note").text()).toBe(
      "還沒有授權嗎？請聯絡管理員，將你的 Google 電子郵件加入允許名單。",
    );
    expect(wrapper.find("button.theme-toggle").exists()).toBe(true);
  });

  it("shows the auth_error copy with the page kept (A05)", async () => {
    window.history.replaceState(null, "", "/login?auth_error=cancelled");
    push(jsonResponse(200, { enabled: false }));
    const wrapper = mountLogin();
    await flushPromises();
    const error = wrapper.find("p#loginError");
    expect(error.text()).toBe("已取消 Google 登入，請重新登入。");
    expect(error.attributes("hidden")).toBeUndefined();
    expect(fetchCalls.map((call) => call.url)).toEqual(["/api/auth/config"]);
  });
});

describe("pages/LoginPage challenge 生命週期（A03）", () => {
  it("renders one widget and drives the button from the callbacks", async () => {
    const api = fakeTurnstile();
    (window as unknown as TurnstileHost).turnstile = api;
    push(jsonResponse(200, { enabled: true, site_key: "site-key", action: "login" }));
    const wrapper = mountLogin();
    await flushPromises();

    expect(api.renders).toHaveLength(1);
    expect(api.renders[0].sitekey).toBe("site-key");
    expect(api.renders[0].action).toBe("login");
    const button = wrapper.find("button#googleLoginButton");
    expect(button.attributes("disabled")).toBeDefined();
    expect(button.attributes("aria-disabled")).toBe("true");

    api.renders[0].callback();
    await flushPromises();
    expect(button.attributes("disabled")).toBeUndefined();
    expect(button.attributes("aria-disabled")).toBe("false");

    api.renders[0]["expired-callback"]();
    await flushPromises();
    expect(button.attributes("disabled")).toBeDefined();

    api.renders[0]["error-callback"]();
    await flushPromises();
    expect(wrapper.find("p#loginError").text()).toBe("登入驗證無法載入，請重新整理後再試。");

    // Vue 重繪不重複 render；卸載清理 widget（掛載/卸載清理完整）。
    wrapper.vm.$forceUpdate();
    await flushPromises();
    expect(api.renders).toHaveLength(1);
    wrapper.unmount();
    expect(api.removed).toBe(1);
  });
});

describe("pages/LoginPage 送出與冷卻（A04）", () => {
  it("blocks repeat submits during the 429 cooldown with the legacy copy", async () => {
    push(jsonResponse(200, { enabled: false }));
    const wrapper = mountLogin();
    await flushPromises();
    push(jsonResponse(429, { retry_after: "5" }, { "retry-after": "5" }));

    const button = wrapper.find("button#googleLoginButton");
    await button.trigger("click");
    await flushPromises();
    expect(wrapper.find("p#loginError").text()).toBe("登入嘗試過於頻繁，請等待 5 秒後重試。");
    expect(button.attributes("disabled")).toBeDefined();

    await button.trigger("click");
    await button.trigger("click");
    await flushPromises();
    const oauthCalls = fetchCalls.filter((call) => call.url === "/auth/google");
    expect(oauthCalls).toHaveLength(1);
    // challenge-off 的成員登入走 GET（login.ts:85 的 post 判斷）。
    expect(oauthCalls[0].init?.method).toBe("GET");
  });
});
