import { afterEach, describe, expect, it, vi } from "vitest";
import type { ResponseLike } from "@/api/transport";
import {
  AUTH_ERROR_FALLBACK,
  CHALLENGE_LOAD_ERROR,
  CONFIG_LOAD_ERROR,
  createLoginFlow,
  INVALID_SHARE_ERROR,
  SHARE_URL_ERROR,
  SUBMIT_FALLBACK_ERROR,
  type LoginFlow,
} from "@/features/auth/loginFlow";
import type { TurnstileHandlers } from "@/features/auth/turnstile";

// login.ts 的行為移植證據：A03（challenge 重置／可重試）、A04（429 冷卻、
// 重複按鍵不重發）、A05（OAuth 取消、無 code、state／來源失效、返回入口、
// 不形成導向循環）、A06/X07（分享登入走分享端點、只建立分享身份）。

interface RecordedCall {
  url: string;
  init: RequestInit | undefined;
}

interface Harness {
  flow: LoginFlow;
  calls: RecordedCall[];
  navigate: string[];
  mounts: Array<{ siteKey: string; action: string; handlers: TurnstileHandlers }>;
  fields: Record<string, string>;
  resetCount: () => number;
  push: (response: ResponseLike) => void;
}

function jsonResponse(status: number, body: unknown, headers: Record<string, string> = {}): ResponseLike {
  const lowered: Record<string, string> = {};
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

const CONFIG_ENABLED = { enabled: true, site_key: "site-key", action: "login", share_action: "share_login" };
const CONFIG_DISABLED = { enabled: false, site_key: "", action: "" };
const GOOGLE_URL = "https://accounts.google.com/o/oauth2/auth?x=1";

function harness(
  overrides: Partial<{ pathname: string; search: string; requireShare: boolean }> = {},
): Harness {
  const calls: RecordedCall[] = [];
  const navigate: string[] = [];
  const mounts: Harness["mounts"] = [];
  const fields: Record<string, string> = { "cf-turnstile-response": "token-1" };
  const responses: ResponseLike[] = [];
  let resets = 0;
  const flow = createLoginFlow({
    fetchImpl: async (url, init) => {
      calls.push({ url, init });
      const next = responses.shift();
      if (!next) throw new Error("no stubbed response");
      return next;
    },
    pathname: overrides.pathname ?? "/login",
    search: overrides.search ?? "",
    getFormFields: () => ({ ...fields }),
    requireShare: overrides.requireShare ?? false,
    navigate: (url) => navigate.push(url),
    mountChallenge: (siteKey, action, handlers) => mounts.push({ siteKey, action, handlers }),
    resetChallenge: () => {
      resets += 1;
    },
  });
  return {
    flow,
    calls,
    navigate,
    mounts,
    fields,
    resetCount: () => resets,
    push: (response) => responses.push(response),
  };
}

afterEach(() => {
  vi.useRealTimers();
});

describe("features/auth/loginFlow（login.ts 逐行為移植）", () => {
  it("challenge-on member login POSTs the form to /auth/google and navigates (login.ts:76-101)", async () => {
    const h = harness();
    h.push(jsonResponse(200, CONFIG_ENABLED));
    await h.flow.start();
    expect(h.mounts).toHaveLength(1);
    expect(h.mounts[0].siteKey).toBe("site-key");
    expect(h.mounts[0].action).toBe("login");
    h.mounts[0].handlers.onReady();

    h.push(jsonResponse(200, { authorization_url: GOOGLE_URL }));
    await h.flow.submit();

    const oauth = h.calls[1];
    expect(oauth.url).toBe("/auth/google");
    expect(oauth.init?.method).toBe("POST");
    const headers = (oauth.init?.headers ?? {}) as Record<string, string>;
    expect(headers["Content-Type"]).toBe("application/x-www-form-urlencoded");
    expect(String(oauth.init?.body)).toBe("cf-turnstile-response=token-1");
    expect(h.navigate).toEqual([GOOGLE_URL]);
  });

  it("challenge-off member login falls back to GET /auth/google (login.ts:85)", async () => {
    const h = harness();
    h.push(jsonResponse(200, CONFIG_DISABLED));
    await h.flow.start();
    expect(h.flow.ready.value).toBe(true);

    h.push(jsonResponse(200, { authorization_url: GOOGLE_URL }));
    await h.flow.submit();
    const oauth = h.calls[1];
    expect(oauth.init?.method).toBe("GET");
    expect(oauth.init?.body).toBeUndefined();
    const headers = (oauth.init?.headers ?? {}) as Record<string, string>;
    expect(headers["Content-Type"]).toBeUndefined();
  });

  it("share login POSTs JSON to /s/<token>/google and never the member endpoint (A06/X07)", async () => {
    const h = harness({ pathname: "/s/abc_123/login", requireShare: true });
    expect(h.flow.shareBase).toBe("/s/abc_123/");
    expect(h.flow.endpoint).toBe("/s/abc_123/google");
    h.push(jsonResponse(200, CONFIG_ENABLED));
    await h.flow.start();
    expect(h.mounts[0].action).toBe("share_login");
    expect(h.flow.shareBackHref.value).toBe("/s/abc_123/");
    expect(h.flow.formAction.value).toBe("/s/abc_123/google");
    h.mounts[0].handlers.onReady();

    h.push(jsonResponse(200, { authorization_url: GOOGLE_URL }));
    await h.flow.submit();
    const oauth = h.calls[1];
    expect(oauth.url).toBe("/s/abc_123/google");
    expect(oauth.init?.method).toBe("POST");
    const headers = (oauth.init?.headers ?? {}) as Record<string, string>;
    expect(headers["Content-Type"]).toBe("application/json");
    expect(oauth.init?.body).toBe(JSON.stringify({ "cf-turnstile-response": "token-1" }));
    // 分享成功只把使用者交給 Google／分享流程：從不碰成員登入端點，
    // 也只有設定端點落在 /api/（不建立成員 session）。
    expect(h.calls.map((call) => call.url)).toEqual(["/api/auth/config", "/s/abc_123/google"]);
    expect(h.navigate).toEqual([GOOGLE_URL]);
  });

  it("keeps login disabled on malformed settings or a missing share action", async () => {
    for (const settings of [{}, { enabled: "false" }, { ...CONFIG_ENABLED, share_action: "" }]) {
      const h = harness({ pathname: "/s/abc_123/login", requireShare: true });
      h.push(jsonResponse(200, settings));
      await h.flow.start();
      await h.flow.submit();
      expect(h.flow.errorText.value).toBe(CONFIG_LOAD_ERROR);
      expect(h.flow.buttonDisabled.value).toBe(true);
      expect(h.mounts).toHaveLength(0);
      expect(h.calls).toHaveLength(1);
    }
  });

  it("429 cools down with the legacy countdown copy and blocks repeat submits (A04)", async () => {
    vi.useFakeTimers();
    const h = harness();
    h.push(jsonResponse(200, CONFIG_DISABLED));
    await h.flow.start();
    h.push(jsonResponse(429, {}, { "retry-after": "3" }));
    await h.flow.submit();
    expect(h.flow.errorText.value).toBe("登入嘗試過於頻繁，請等待 3 秒後重試。");
    expect(h.flow.buttonDisabled.value).toBe(true);

    // 重複按鍵／刷新表單：冷卻中不得再送出 OAuth 請求。
    await h.flow.submit();
    await h.flow.submit();
    expect(h.calls.filter((call) => call.url === "/auth/google")).toHaveLength(1);

    await vi.advanceTimersByTimeAsync(1000);
    expect(h.flow.errorText.value).toBe("登入嘗試過於頻繁，請等待 2 秒後重試。");
    await vi.advanceTimersByTimeAsync(2000);
    expect(h.flow.errorText.value).toBe("冷卻已結束，請重新登入。");
    expect(h.flow.buttonDisabled.value).toBe(false);
  });

  it("honours the payload retry_after and resets the challenge after a failed submit (A04/A03)", async () => {
    vi.useFakeTimers();
    const h = harness();
    h.push(jsonResponse(200, CONFIG_ENABLED));
    await h.flow.start();
    h.mounts[0].handlers.onReady();
    h.push(jsonResponse(429, { retry_after: "2" }));
    await h.flow.submit();
    expect(h.flow.errorText.value).toBe("登入嘗試過於頻繁，請等待 2 秒後重試。");
    // 送出未導航 → challenge 重置，可重試（login.ts:98）。
    expect(h.resetCount()).toBe(1);
    await vi.advanceTimersByTimeAsync(2000);
    expect(h.flow.errorText.value).toBe("冷卻已結束，請完成驗證後重新登入。");
  });

  it("restores the auth_error messages with the return entry kept (A05)", async () => {
    for (const [reason, message] of [
      ["cancelled", "已取消 Google 登入，請重新登入。"],
      ["missing_code", "Google 沒有回傳登入碼，請再試一次。"],
      ["state", AUTH_ERROR_FALLBACK],
    ] as const) {
      const h = harness({ search: `?auth_error=${reason}` });
      h.push(jsonResponse(200, CONFIG_DISABLED));
      await h.flow.start();
      expect(h.flow.errorText.value).toBe(message);
      // 錯誤保留於同頁與返回入口，不形成導向循環。
      expect(h.navigate).toEqual([]);
      h.flow.dispose();
    }
  });

  it("starts a cooldown from ?retry_after= like the legacy entry (A04)", async () => {
    vi.useFakeTimers();
    const h = harness({ search: "?retry_after=5" });
    h.push(jsonResponse(200, CONFIG_DISABLED));
    await h.flow.start();
    expect(h.flow.errorText.value).toBe("登入嘗試過於頻繁，請等待 5 秒後重試。");
    expect(h.flow.buttonDisabled.value).toBe(true);
    h.flow.dispose();
  });

  it("rejects a non-Google or credential-bearing authorization URL on share login (A05)", async () => {
    for (const bad of ["https://evil.example/oauth", "https://user:pass@accounts.google.com/x"]) {
      const h = harness({ pathname: "/s/abc/login", requireShare: true });
      h.push(jsonResponse(200, CONFIG_DISABLED));
      await h.flow.start();
      h.push(jsonResponse(200, { authorization_url: bad }));
      await h.flow.submit();
      expect(h.flow.errorText.value).toBe(SHARE_URL_ERROR);
      expect(h.navigate).toEqual([]);
      h.flow.dispose();
    }
    // 空 authorization_url：new URL 抛錯（同 legacy），流程不得導航。
    const empty = harness({ pathname: "/s/abc/login", requireShare: true });
    empty.push(jsonResponse(200, CONFIG_DISABLED));
    await empty.flow.start();
    empty.push(jsonResponse(200, { authorization_url: "" }));
    await empty.flow.submit();
    expect(empty.navigate).toEqual([]);
    expect(empty.flow.errorVisible.value).toBe(true);
  });

  it("shows the legacy error and initializes nothing on an invalid share path (A05)", async () => {
    const h = harness({ pathname: "/login", requireShare: true });
    expect(h.flow.invalidShare).toBe(true);
    await h.flow.start();
    expect(h.flow.errorText.value).toBe(INVALID_SHARE_ERROR);
    expect(h.flow.errorVisible.value).toBe(true);
    expect(h.calls).toEqual([]);
    expect(h.navigate).toEqual([]);
  });

  it("surfaces the legacy error copy for failed bootstrap and failed submits", async () => {
    const config = harness();
    config.push(jsonResponse(500, {}));
    await config.flow.start();
    expect(config.flow.errorText.value).toBe(CONFIG_LOAD_ERROR);

    const rejected = harness();
    rejected.push(jsonResponse(200, CONFIG_DISABLED));
    await rejected.flow.start();
    rejected.push(jsonResponse(400, { error: "Google 狀態驗證失敗。" }));
    await rejected.flow.submit();
    expect(rejected.flow.errorText.value).toBe("Google 狀態驗證失敗。");
    rejected.push(jsonResponse(400, {}));
    await rejected.flow.submit();
    expect(rejected.flow.errorText.value).toBe(SUBMIT_FALLBACK_ERROR);
  });

  it("freezes on dispose so a late response never navigates (pagehide, login.ts:26-30)", async () => {
    let releaseOAuth!: ((response: ResponseLike) => void) | null;
    const calls: string[] = [];
    const navigate: string[] = [];
    const flow = createLoginFlow({
      fetchImpl: (url) => {
        calls.push(url);
        if (url === "/api/auth/config") return Promise.resolve(jsonResponse(200, CONFIG_DISABLED));
        return new Promise<ResponseLike>((resolve) => {
          releaseOAuth = resolve;
        });
      },
      pathname: "/login",
      search: "",
      getFormFields: () => ({}),
      requireShare: false,
      navigate: (url) => navigate.push(url),
      mountChallenge: () => undefined,
      resetChallenge: () => undefined,
    });
    await flow.start();
    const pending = flow.submit();
    flow.dispose();
    releaseOAuth?.(jsonResponse(200, { authorization_url: GOOGLE_URL }));
    await pending;
    expect(navigate).toEqual([]);
    // dispose 之後不得再送出任何請求。
    await flow.submit();
    expect(calls).toEqual(["/api/auth/config", "/auth/google"]);
  });

  it("keeps the challenge error copy for widget/script failures (A03)", async () => {
    const h = harness();
    h.push(jsonResponse(200, CONFIG_ENABLED));
    await h.flow.start();
    h.mounts[0].handlers.onError();
    expect(h.flow.errorText.value).toBe(CHALLENGE_LOAD_ERROR);
    expect(h.flow.buttonDisabled.value).toBe(true);
    h.mounts[0].handlers.onExpired();
    h.mounts[0].handlers.onScriptError();
    expect(h.flow.errorText.value).toBe(CHALLENGE_LOAD_ERROR);
  });
});
