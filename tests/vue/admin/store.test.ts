import { beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import { createAdminClient } from "@/api/clients/admin";
import type { Transport, TransportRequest, TransportResult } from "@/api/transport";
import { createAdminApi, createAdminSessionReader } from "@/features/admin/api";
import { useAdminStore } from "@/stores/admin";

// M06（舊查詢不覆蓋新查詢）、M12（清除敏感值與快取、禁止晚回應復活）、
// X24（能力延遲載入：不可見分頁絕不先下載再隱藏）、M01（呼叫點斷言）。

interface Call {
  path: string;
  request: TransportRequest;
}

function sessionPayload(role: string, capabilities: string[]): unknown {
  return { authenticated: true, admin_role: role, admin_capabilities: capabilities, email: "admin@vidora.test" };
}

const USER_ROW = {
  id: "1", email: "a@vidora.test", display_name: null, source: "database", enabled: true,
  admin_role: "", is_admin: false, membership_role: "user", monthly_limit: null,
  month_used: 1, video_count: 0, last_login_at: null,
};

const KEY_ROW = {
  id: "k1", name: "k", read_only: false, enabled: true, masked: "sk-…ab", fingerprint: "fp",
  service_count: 1, last_used_at: null,
};

function harness(routes: Record<string, () => TransportResult | Promise<TransportResult>>) {
  const calls: Call[] = [];
  const transport: Transport = {
    send(path, request = {}) {
      calls.push({ path, request });
      const route = routes[path.split("?")[0]] ?? routes["*"];
      if (!route) return Promise.reject(new Error(`unrouted ${path}`));
      return Promise.resolve(route());
    },
  };
  const client = createAdminClient({ transport });
  setActivePinia(createPinia());
  const store = useAdminStore();
  store.useDeps({
    api: createAdminApi({ client }),
    readSession: createAdminSessionReader(client),
  });
  return { store, calls };
}

function deferred<T>(): { promise: Promise<T>; resolve: (value: T) => void } {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((r) => {
    resolve = r;
  });
  return { promise, resolve };
}

beforeEach(() => {
  window.localStorage.clear();
  window.history.replaceState(null, "", "/admin");
});

describe("boot + capability gating (M01/X24)", () => {
  it("admin boot loads only the active section", async () => {
    const h = harness({
      "/api/session": () => ({ status: 200, body: sessionPayload("admin", ["users.read", "keys.read", "overview.read"]) }),
      "/api/admin/users": () => ({ status: 200, body: { items: [USER_ROW], total: 1, limit: 25, offset: 0 } }),
      "/api/admin/membership/settings": () => ({ status: 200, body: { registration_open: true } }),
    });
    await h.store.boot();
    await h.store.loadSection();
    const paths = h.calls.map((call) => call.path);
    expect(paths).toContain("/api/session");
    expect(paths.some((path) => path.startsWith("/api/admin/users?"))).toBe(true);
    expect(paths).not.toContain("/api/admin/overview");
    expect(paths.some((path) => path.startsWith("/api/admin/keys"))).toBe(false);
  });

  it("loadSection refuses to fetch a section the role cannot view (X24)", async () => {
    const h = harness({
      "/api/session": () => ({ status: 200, body: sessionPayload("viewer", ["keys.read", "usage.read"]) }),
    });
    await h.store.boot();
    await h.store.loadSection("users");
    await h.store.loadSection("activity");
    expect(h.calls.map((call) => call.path)).toEqual(["/api/session"]);
  });

  it("users loads membership settings only for full admins; services loads the catalog", async () => {
    const h = harness({
      "/api/session": () => ({ status: 200, body: sessionPayload("operator", ["users.read", "services.read"]) }),
      "/api/admin/users": () => ({ status: 200, body: { items: [USER_ROW], total: 1, limit: 25, offset: 0 } }),
      "/api/admin/services": () => ({ status: 200, body: { items: [], total: 0, limit: 25, offset: 0 } }),
      "/api/admin/model-limits": () => ({ status: 200, body: { path: "/limits.json" } }),
    });
    await h.store.boot();
    await h.store.loadSection("users");
    expect(h.calls.some((call) => call.path === "/api/admin/membership/settings")).toBe(false);
    await h.store.loadSection("services");
    expect(h.calls.some((call) => call.path === "/api/admin/model-limits")).toBe(true);
  });

  it("unauthenticated boot shows the login gate and fetches no admin data", async () => {
    const h = harness({
      "/api/session": () => ({ status: 200, body: { authenticated: false, admin_role: "", admin_capabilities: [], email: null } }),
    });
    const ok = await h.store.boot();
    expect(ok).toBe(false);
    expect(h.store.gate?.title).toBe("請先登入");
    expect(h.calls.map((call) => call.path)).toEqual(["/api/session"]);
  });
});

describe("query races (M06)", () => {
  it("an older query never overwrites a newer one", async () => {
    const first = deferred<TransportResult>();
    let firstCalls = 0;
    const h = harness({
      "/api/session": () => ({ status: 200, body: sessionPayload("admin", ["keys.read", "overview.read"]) }),
      "/api/admin/keys": () => {
        firstCalls += 1;
        return firstCalls === 1 ? first.promise : { status: 200, body: { items: [KEY_ROW], total: 1, limit: 25, offset: 0 } };
      },
    });
    await h.store.boot();
    h.store.setActiveSection("keys");
    const stale = h.store.loadSection("keys"); // slow first query
    const fresh = h.store.loadSection("keys"); // supersedes it
    await fresh;
    expect(h.store.sectionResult?.kind).toBe("keys");
    first.resolve({ status: 200, body: { items: [], total: 0, limit: 25, offset: 0 } });
    await stale;
    // The stale empty page did not overwrite the fresh page.
    if (h.store.sectionResult?.kind === "keys") {
      expect(h.store.sectionResult.data.items).toHaveLength(1);
    }
  });

  it("filter changes reset pagination and mark the new query only", async () => {
    const h = harness({
      "/api/session": () => ({ status: 200, body: sessionPayload("admin", ["usage.read"]) }),
      "/api/admin/usage": () => ({ status: 200, body: { items: [], total: 0, limit: 25, offset: 0, grouped_by: "video", events: 0 } }),
    });
    await h.store.boot();
    h.store.setActiveSection("usage");
    h.store.setOffset("usage", 50);
    h.store.setFilters("usage", { owner: "a@vidora.test" });
    expect(h.store.pageState("usage").offset).toBe(0);
    await h.store.loadSection("usage");
    const last = h.calls[h.calls.length - 1];
    expect(last.path).toContain("owner=a%40vidora.test");
    expect(last.path).toContain("group=video");
    expect(last.path).toContain("offset=0");
  });
});

describe("sensitive state clearing (M12)", () => {
  it("clearSensitiveState drops caches and late responses cannot revive them", async () => {
    const slow = deferred<TransportResult>();
    const h = harness({
      "/api/session": () => ({ status: 200, body: sessionPayload("admin", ["keys.read"]) }),
      "/api/admin/keys": () => slow.promise,
    });
    await h.store.boot();
    h.store.setActiveSection("keys");
    const loading = h.store.loadSection("keys");
    h.store.clearSensitiveState(); // logout / 降權 / leave
    slow.resolve({ status: 200, body: { items: [KEY_ROW], total: 1, limit: 25, offset: 0 } });
    await loading;
    expect(h.store.sectionResult).toBeNull(); // no resurrection
  });

  it("401 converges to the login gate once; 403 reports the permission gate (A07/A10)", async () => {
    const h = harness({
      "/api/session": () => ({ status: 200, body: sessionPayload("admin", ["keys.read"]) }),
    });
    await h.store.boot();
    h.store.markUnauthorized(401);
    expect(h.store.gate?.title).toBe("請先登入");
    expect(h.store.session).toBeNull();
    expect(h.store.sectionResult).toBeNull();

    await h.store.boot();
    h.store.markUnauthorized(403);
    expect(h.store.gate?.title).toBe("需要管理員權限");
    expect(h.store.gate?.message).toContain("無法在前台自行提升權限");
  });

  it("beginAction blocks duplicate clicks until the op settles (M08)", () => {
    const h = harness({
      "/api/session": () => ({ status: 200, body: sessionPayload("admin", ["keys.read"]) }),
    });
    void h.store.boot();
    return Promise.resolve().then(async () => {
      await Promise.resolve();
      h.store.authorized = true;
      expect(h.store.beginAction("key:1")).toBe(true);
      expect(h.store.beginAction("key:1")).toBe(false); // duplicate click = no-op
      h.store.endAction("key:1");
      expect(h.store.beginAction("key:1")).toBe(true);
    });
  });
});

describe("pending/notice state", () => {
  it("page notices carry the legacy error text for the UI layer", async () => {
    const h = harness({
      "/api/session": () => ({ status: 200, body: sessionPayload("admin", ["keys.read"]) }),
    });
    await h.store.boot();
    h.store.showNotice("已刪除 AI 金鑰。");
    expect(h.store.pageNotice).toBe("已刪除 AI 金鑰。");
    expect(h.store.pageNoticeIsError).toBe(false);
    vi.stubGlobal("document", document); // no-op guard for environments without jsdom
  });
});
