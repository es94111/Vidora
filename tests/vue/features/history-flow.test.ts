import { beforeEach, describe, expect, it } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import type { ResponseLike } from "@/api/transport";
import { createHttpError, createNetworkError, isApiError, type ApiError } from "@/api/errors";
import type { WorkspaceClient } from "@/api/clients/workspace";
import type { SessionInfo } from "@/api/types";
import { createHistoryFlow, type SessionStoreLike } from "@/features/history/flow";
import { useSessionStore } from "@/stores/session";

// A01/A02（未登入／guest／member 轉址語意、呼叫點斷言）、A09（登出清理授權狀態、
// 遲到回應不得回填）、U05（載入／空／錯誤／取消狀態）。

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

function sessionInfo(overrides: Partial<SessionInfo> = {}): SessionInfo {
  return {
    authenticated: true,
    email: "owner@vidora.test",
    displayName: "Owner",
    authEnabled: true,
    adminRole: false,
    ...overrides,
  };
}

interface FlowHarness {
  session: SessionStoreLike;
  calls: Array<{ url: string; init: RequestInit | undefined }>;
  navigate: string[];
  flow: ReturnType<typeof createHistoryFlow>;
  formatTime: (value: unknown) => string;
}

function flowHarness(
  respond: (url: string) => ResponseLike,
  overrides: Partial<{ clientFactory: (onUnauthorized: () => void) => WorkspaceClient }> = {},
): FlowHarness {
  const calls: Array<{ url: string; init: RequestInit | undefined }> = [];
  const navigate: string[] = [];
  const session = useSessionStore();
  const flow = createHistoryFlow({
    session,
    fetchImpl: async (url, init) => {
      calls.push({ url, init });
      return respond(url);
    },
    navigate: (url) => navigate.push(url),
    formatTime: (value) => `T(${String(value)})`,
    ...overrides,
  });
  return { session, calls, navigate, flow, formatTime: (value) => `T(${String(value)})` };
}

function clientDouble(
  sessionValue: SessionInfo | ApiError,
  overrides: Partial<WorkspaceClient> = {},
): (onUnauthorized: () => void) => WorkspaceClient {
  return () => ({
    getSession: async () => {
      if (isApiError(sessionValue)) throw sessionValue;
      return sessionValue;
    },
    getConfig: async () => ({
      searchLabel: null,
      webSearchAvailable: false,
      googleSearchAvailable: false,
      visionAvailable: false,
      aiAvailable: false,
      transcriptionAvailable: false,
      maxUploadBytes: null,
      uploadChunkBytes: null,
      version: null,
      buildCommit: null,
    }),
    listVideos: async () => ({ videos: [], total: 0 }),
    listFolders: async () => ({ folders: [] }),
    getVideoJob: async () => null,
    logout: async () => undefined,
    ...overrides,
  });
}

beforeEach(() => {
  setActivePinia(createPinia());
});

describe("features/history/flow（history.ts 逐行為移植）", () => {
  it("A01 未登入：session 呼叫點後轉 /login，且不請求觀看紀錄", async () => {
    const h = flowHarness((url) =>
      jsonResponse(200, url === "/api/session" ? { authenticated: false } : {}),
    );
    await h.flow.load();
    expect(h.calls.map((call) => call.url)).toEqual(["/api/session", "/api/config"]);
    expect(h.navigate).toEqual(["/login"]);
  });

  it("A02 member（與 guest，同為已登入 email）：載入列表並保留呼叫點", async () => {
    const h = flowHarness((url) => {
      if (url === "/api/session") {
        return jsonResponse(200, {
          authenticated: true,
          email: "owner@vidora.test",
          display_name: "Owner",
        });
      }
      if (url === "/api/config") return jsonResponse(200, {});
      return jsonResponse(200, {
        items: [
          { path: "/s/tok/?resume=abc", label: "資料夾名稱", updated_at: "2024-01-01T00:00:00Z" },
          { path: "https://evil.example/s/x/?resume=1", updated_at: "2024-01-02T00:00:00Z" },
        ],
      });
    });
    await h.flow.load();
    expect(h.calls.map((call) => call.url)).toEqual(["/api/session", "/api/config", "/api/user/history"]);
    expect(h.flow.accountVisible.value).toBe(true);
    expect(h.flow.accountLabel.value).toBe("Owner (owner@vidora.test)");
    expect(h.flow.statusText.value).toBe("以下紀錄只屬於目前登入帳號。");
    expect(h.flow.rows.value).toEqual([
      {
        key: "/s/tok/?resume=abc|2024-01-01T00:00:00Z",
        href: "/s/tok/?resume=abc",
        label: "資料夾名稱",
        datetime: "2024-01-01T00:00:00Z",
        timeText: "T(2024-01-01T00:00:00Z)",
      },
    ]);
  });

  it("U05 空列表與首次載入狀態各有可理解文案", async () => {
    const h = flowHarness((url) => {
      if (url === "/api/session") {
        return jsonResponse(200, { authenticated: true, email: "a@b.test" });
      }
      if (url === "/api/config") return jsonResponse(200, {});
      return jsonResponse(200, { items: [] });
    });
    expect(h.flow.statusText.value).toBe("正在載入紀錄…");
    await h.flow.load();
    expect(h.flow.statusText.value).toBe("目前沒有仍有效的分享觀看紀錄。");
    expect(h.flow.errorVisible.value).toBe(false);
  });

  it("U05 錯誤狀態保留 history.ts 的兩段文案", async () => {
    const withCopy = flowHarness((url) => {
      if (url === "/api/session") {
        return jsonResponse(200, { authenticated: true, email: "a@b.test" });
      }
      if (url === "/api/config") return jsonResponse(200, {});
      return jsonResponse(500, { error: "資料庫忙碌。" });
    });
    await withCopy.flow.load();
    expect(withCopy.flow.statusText.value).toBe("無法載入觀看紀錄。");
    expect(withCopy.flow.errorText.value).toBe("資料庫忙碌。");
    expect(withCopy.flow.errorVisible.value).toBe(true);

    const fallback = flowHarness((url) => {
      if (url === "/api/session") {
        return jsonResponse(200, { authenticated: true, email: "a@b.test" });
      }
      if (url === "/api/config") return jsonResponse(200, {});
      return jsonResponse(500, {});
    });
    await fallback.flow.load();
    expect(fallback.flow.errorText.value).toBe("無法載入個人觀看紀錄。");
  });

  it("U05 取消不被當成失敗告警", async () => {
    const abort = Object.assign(new Error("aborted"), { name: "AbortError" });
    const h = flowHarness((url) => {
      if (url === "/api/session") {
        return jsonResponse(200, { authenticated: true, email: "a@b.test" });
      }
      if (url === "/api/config") return jsonResponse(200, {});
      throw abort;
    });
    await h.flow.load();
    expect(h.flow.errorVisible.value).toBe(false);
    expect(h.flow.statusText.value).toBe("正在載入紀錄…");
  });

  it("A01 session HTTP 失敗依 history.ts:702-707 轉 /login（單一轉址）", async () => {
    const h = flowHarness(() => jsonResponse(200, {}), {
      clientFactory: clientDouble(createHttpError(503, {})),
    });
    await h.flow.load();
    expect(h.navigate).toEqual(["/login"]);
    expect(h.calls).toEqual([]);
  });

  it("session 連線級失敗留在頁面顯示錯誤（history.ts catch 分支）", async () => {
    const h = flowHarness(() => jsonResponse(200, {}), {
      clientFactory: clientDouble(createNetworkError()),
    });
    await h.flow.load();
    expect(h.navigate).toEqual([]);
    expect(h.flow.statusText.value).toBe("無法載入觀看紀錄。");
    expect(h.flow.errorVisible.value).toBe(true);
  });

  it("A09 登出：POST /auth/logout 清理授權狀態並轉 /login，遲到回應不得回填", async () => {
    let releaseList!: ((response: ResponseLike) => void) | null;
    let markListCalled: () => void = () => undefined;
    const listCalled = new Promise<void>((resolve) => {
      markListCalled = resolve;
    });
    const calls: Array<{ url: string; init: RequestInit | undefined }> = [];
    const navigate: string[] = [];
    const session = useSessionStore();
    const flow = createHistoryFlow({
      session,
      fetchImpl: (url, init) => {
        calls.push({ url, init });
        if (url === "/api/session") {
          return Promise.resolve(jsonResponse(200, { authenticated: true, email: "a@b.test" }));
        }
        if (url === "/api/config") return Promise.resolve(jsonResponse(200, {}));
        if (url === "/auth/logout") return Promise.resolve(jsonResponse(200, {}));
        markListCalled();
        return new Promise<ResponseLike>((resolve) => {
          releaseList = resolve;
        });
      },
      navigate: (url) => navigate.push(url),
      formatTime: (value) => String(value),
    });
    const loading = flow.load();
    await listCalled;
    expect(session.isAuthenticated).toBe(true);

    await flow.logout();
    expect(calls[3].url).toBe("/auth/logout");
    expect(calls[3].init?.method).toBe("POST");
    expect(calls[3].init?.body).toBe("{}");
    // A09：授權狀態清除、單一轉址。
    expect(session.info).toBeNull();
    expect(session.isAuthenticated).toBe(false);
    expect(navigate).toEqual(["/login"]);

    // 遲到的列表回應不得重新填回（A09）。
    const late = calls[2].init?.signal;
    expect(late?.aborted).toBe(true);
    releaseList?.(jsonResponse(200, { items: [{ path: "/s/tok/?resume=1", updated_at: "1" }] }));
    await loading;
    expect(flow.rows.value).toEqual([]);
  });

  it("A09 登出失敗：保留 legacy 錯誤文案且按鈕可重試", async () => {
    const h = flowHarness((url) => {
      if (url === "/api/session") {
        return jsonResponse(200, { authenticated: true, email: "a@b.test" });
      }
      if (url === "/api/config") return jsonResponse(200, {});
      return jsonResponse(200, { items: [] });
    }, {
      clientFactory: clientDouble(sessionInfo(), {
        logout: async () => {
          throw createHttpError(500, {});
        },
      }),
    });
    await h.flow.load();
    await h.flow.logout();
    expect(h.flow.errorText.value).toBe("登出失敗，請重試。");
    expect(h.flow.loggingOut.value).toBe(false);
    expect(h.navigate).toEqual([]);
    expect(h.session.isAuthenticated).toBe(true);
  });
});

describe("features/history/flow origin binding", () => {
  it("formats same-origin rows and keeps the legacy 時間未知 fallback", async () => {
    const session = useSessionStore();
    const flow = createHistoryFlow({
      session,
      fetchImpl: async (url) => {
        if (url === "/api/session") {
          return jsonResponse(200, { authenticated: true, email: "a@b.test" });
        }
        if (url === "/api/config") return jsonResponse(200, {});
        return jsonResponse(200, {
          items: [{ path: `${window.location.origin}/s/tok/?resume=1`, updated_at: "" }],
        });
      },
      navigate: () => undefined,
      formatTime: () => "時間未知",
    });
    await flow.load();
    expect(flow.rows.value.map((row) => row.timeText)).toEqual(["時間未知"]);
  });
});

describe("features/history/flow session-gate scope（A01）", () => {
  it("config 失敗不是驗證失敗：session 正常仍載入列表、不轉 /login", async () => {
    const h = flowHarness((url) => {
      if (url === "/api/session") {
        return jsonResponse(200, {
          authenticated: true,
          email: "owner@vidora.test",
          display_name: "Owner",
        });
      }
      // history.ts:41-52 只以 /api/session 判定；config 是輔助資料（404 不重試）。
      if (url === "/api/config") return jsonResponse(404, {});
      return jsonResponse(200, {
        items: [{ path: "/s/tok/?resume=abc", updated_at: "2024-01-01T00:00:00Z" }],
      });
    });
    await h.flow.load();
    expect(h.navigate).toEqual([]); // 未誤導 /login
    expect(h.calls.map((call) => call.url)).toContain("/api/user/history");
    expect(h.flow.rows.value).toHaveLength(1);
  });
});
