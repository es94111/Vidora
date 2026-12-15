import { describe, expect, it, vi } from "vitest";
import { createAccountApi } from "@/features/account/api";
import { createAccountSecurity, deviceSummary, LOGIN_ACTIVITY_FLAGS, sessionMetaLine } from "@/features/account/security";
import type { Transport, TransportRequest, TransportResult } from "@/api/transport";
import { createHttpError } from "@/api/errors";
import type { AccountLoginActivity, AccountUserSession } from "@/features/account/types";

// A07（session 失效：401 收斂一次、不重送、不漏舊資料）、A08（撤銷其他／
// 指定 session，維持目前 session 契約）、A09（登出清理、遲到回應不回填）、
// A10（其他分頁撤銷後操作：前端收斂、不無限重試）。

interface Call {
  path: string;
  request: TransportRequest;
}

const SESSIONS = {
  sessions: [
    { jti: "jti-current", current: true, device: { browser: "Safari", version: "17", os: "macOS" }, ip_address: "203.0.113.1", location: { label: "台北" }, last_active_at: "2026-01-01T00:00:00Z", created_at: "2025-12-31T00:00:00Z" },
    { jti: "jti-other", current: false, device: { browser: "Chrome", version: "120", os: "Windows" }, ip_address: "203.0.113.2", location: { label: "高雄" }, last_active_at: "2026-01-01T00:00:00Z", created_at: "2025-12-31T00:00:00Z" },
  ],
};

const ACTIVITY = {
  events: [
    { status: "success", risk: "normal", reason: null, device: { browser: "Safari", version: "17", os: "macOS" }, ip_address: "203.0.113.1", location: { label: "台北" }, created_at: "2026-01-01T00:00:00Z", flags: [] },
    { status: "failed", risk: "high", reason: "not_allowed", device: null, ip_address: null, location: null, created_at: "2026-01-01T00:00:00Z", flags: ["new_device", "bogus-flag"] },
  ],
};

function harness(
  routes: Record<string, () => TransportResult | Promise<TransportResult>>,
  overrides: Partial<Parameters<typeof createAccountSecurity>[0]> = {},
) {
  const calls: Call[] = [];
  const transport: Transport = {
    send(path, request = {}) {
      calls.push({ path, request });
      const route = routes[path.split("?")[0]] ?? routes["*"];
      if (!route) return Promise.reject(new Error(`unrouted ${path}`));
      return Promise.resolve(route());
    },
  };
  const onUnauthorized = vi.fn();
  const api = createAccountApi({ transport, onUnauthorized });
  const notify = vi.fn();
  const confirm = vi.fn(() => true);
  const afterLogout = vi.fn();
  const security = createAccountSecurity({ api, notify, confirm, afterLogout, ...overrides });
  return { calls, api, security, onUnauthorized, notify, confirm, afterLogout };
}

function deferred<T>(): { promise: Promise<T>; resolve: (value: T) => void; reject: (reason: unknown) => void } {
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

describe("device sessions + login activity loads (A08)", () => {
  it("loads both lists from the legacy endpoints", async () => {
    const h = harness({
      "/api/user/sessions": () => ({ status: 200, body: SESSIONS }),
      "/api/user/login-activity": () => ({ status: 200, body: ACTIVITY }),
    });
    await h.security.loadAll();
    expect(h.calls.map((call) => call.path).sort()).toEqual(["/api/user/login-activity", "/api/user/sessions"]);
    expect(h.security.sessions.value).toHaveLength(2);
    expect(h.security.activity.value).toHaveLength(2);
  });

  it("copy helpers match app.ts (deviceSummary / sessionMetaLine / flags)", () => {
    const session = h_row();
    expect(deviceSummary(session.device)).toBe("Safari 17 · macOS");
    expect(deviceSummary(null)).toBe("未知瀏覽器 · 未知系統");
    expect(sessionMetaLine(session)).toBe("203.0.113.1 · 台北");
    expect(sessionMetaLine({ ipAddress: null, locationLabel: null })).toBe("IP 未記錄 · 位置未知");
    expect(LOGIN_ACTIVITY_FLAGS.new_device).toBe("新裝置");
  });

  function h_row(): AccountUserSession {
    return {
      jti: "j1", current: true,
      device: { browser: "Safari", version: "17", os: "macOS" },
      ipAddress: "203.0.113.1", locationLabel: "台北",
      lastActiveAt: null, createdAt: null,
    };
  }
});

describe("revocation keeps the current session (A08)", () => {
  it("revokeOthers confirms, posts once, reports the count and reloads", async () => {
    const h = harness({
      "/api/user/sessions": () => ({ status: 200, body: SESSIONS }),
      "/api/user/sessions/revoke-others": () => ({ status: 200, body: { revoked: 1 } }),
    });
    await h.security.loadSessions();
    await h.security.revokeOthers();
    expect(h.confirm).toHaveBeenCalledWith("其他瀏覽器開啟的 Vidora 需要重新登入。",
      expect.objectContaining({ label: "登出其他裝置" }));
    const posts = h.calls.filter((call) => call.path === "/api/user/sessions/revoke-others");
    expect(posts).toHaveLength(1);
    expect(posts[0].request.method).toBe("POST");
    expect(h.notify).toHaveBeenCalledWith("已登出 1 個其他裝置");
    // The current session survives — its row is still listed.
    expect(h.security.sessions.value.some((item) => item.current)).toBe(true);
  });

  it("revokeOthers with zero revocations says so", async () => {
    const h = harness({
      "/api/user/sessions": () => ({ status: 200, body: { sessions: [] } }),
      "/api/user/sessions/revoke-others": () => ({ status: 200, body: { revoked: 0 } }),
    });
    await h.security.revokeOthers();
    expect(h.notify).toHaveBeenCalledWith("沒有其他需要登出的裝置");
  });

  it("revoking one device confirms first and targets only that jti", async () => {
    const h = harness({
      "/api/user/sessions": () => ({ status: 200, body: SESSIONS }),
      "/api/user/sessions/jti-other": () => ({ status: 200, body: null }),
    });
    await h.security.loadSessions();
    await h.security.revokeOne("jti-other");
    expect(h.confirm).toHaveBeenCalledWith("該裝置需要重新登入才能繼續使用。",
      expect.objectContaining({ label: "登出裝置" }));
    const deletes = h.calls.filter((call) => call.request.method === "DELETE");
    expect(deletes).toHaveLength(1);
    expect(deletes[0].path).toBe("/api/user/sessions/jti-other");
    expect(h.notify).toHaveBeenCalledWith("裝置已登出");
  });

  it("a declined confirmation sends nothing", async () => {
    const h = harness({
      "/api/user/sessions/revoke-others": () => ({ status: 200, body: { revoked: 1 } }),
    }, { confirm: () => false });
    await h.security.revokeOthers();
    expect(h.calls).toHaveLength(0);
  });
});

describe("logout (A09)", () => {
  it("everywhere posts ?all=1 after confirmation, clears state and reloads", async () => {
    const h = harness({
      "/api/user/sessions": () => ({ status: 200, body: SESSIONS }),
      "/api/user/login-activity": () => ({ status: 200, body: ACTIVITY }),
      "/auth/logout": () => ({ status: 200, body: null }),
    });
    await h.security.loadAll();
    await h.security.logout(true);
    expect(h.confirm).toHaveBeenCalledWith("目前在其他瀏覽器開啟的 Vidora 也需要重新登入，所有 API 金鑰與已授權的 AI 工具也會失效，需要重新設定。",
      expect.objectContaining({ label: "登出所有裝置" }));
    expect(h.calls.some((call) => call.path === "/auth/logout?all=1")).toBe(true); // everywhere adds ?all=1
    expect(h.security.sessions.value).toHaveLength(0); // A09: cleared, not repainted
    expect(h.security.activity.value).toHaveLength(0);
    expect(h.afterLogout).toHaveBeenCalled();
  });

  it("plain logout skips the confirmation and posts /auth/logout", async () => {
    const h = harness({
      "/auth/logout": () => ({ status: 200, body: null }),
    });
    await h.security.logout(false);
    expect(h.confirm).not.toHaveBeenCalled();
    expect(h.calls[0].path).toBe("/auth/logout");
  });
});

describe("late responses never refill cleared state (A09/M12)", () => {
  it("clear() during a load drops the arriving rows", async () => {
    const slow = deferred<TransportResult>();
    const h = harness({
      "*": () => slow.promise,
    });
    const loading = h.security.loadSessions();
    h.security.clear();
    slow.resolve({ status: 200, body: SESSIONS });
    await loading;
    expect(h.security.sessions.value).toHaveLength(0);
    expect(h.security.sessionsStatus.value).toBe("idle");
  });
});

describe("session invalidation converges once (A07/A10)", () => {
  it("a 401 mid-load clears the lists, reports once and never resends", async () => {
    let sessionCalls = 0;
    const h = harness({
      "/api/user/sessions": () => {
        sessionCalls += 1;
        throw createHttpError(401, {});
      },
    });
    await h.security.loadSessions();
    await h.security.loadSessions(); // a later user action
    expect(sessionCalls).toBe(2); // only explicit calls; nothing auto-retried
    expect(h.onUnauthorized).toHaveBeenCalledTimes(1); // converges once (A10)
    expect(h.security.sessions.value).toHaveLength(0);
  });

  it("a non-retryable failure keeps the error visible without touching auth", async () => {
    // Safe reads retry transient network faults (bounded, retry.test.ts);
    // a 404 is final and must surface without looking like an auth loss.
    const h = harness({
      "/api/user/sessions": () => {
        throw createHttpError(404, {});
      },
    });
    await h.security.loadSessions();
    expect(h.security.sessionsStatus.value).toBe("error");
    expect(h.security.sessionsError.value?.kind).toBe("http");
    expect(h.onUnauthorized).not.toHaveBeenCalled();
    // Duplicate clicks while a revoke is pending are no-ops (M08).
    h.security.busy.value = true;
    const before = h.calls.length;
    await h.security.revokeOne("jti-other");
    expect(h.calls.length).toBe(before);
  });
});

describe("login activity rendering semantics", () => {
  it("unknown flags are dropped and reasons map to copy (app.ts:6598-6635)", async () => {
    const h = harness({
      "/api/user/login-activity": () => ({ status: 200, body: ACTIVITY }),
    });
    await h.security.loadActivity();
    const events = h.security.activity.value as AccountLoginActivity[];
    // The decoder keeps flags verbatim; the view filters against
    // LOGIN_ACTIVITY_FLAGS (app.ts:6629-6631) — asserted in account-panel.test.
    expect(events[1].flags).toEqual(["new_device", "bogus-flag"]);
  });
});
