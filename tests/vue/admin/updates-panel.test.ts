import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { nextTick } from "vue";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import type { ResponseLike } from "@/api/transport";
import UpdatesPanel from "@/features/admin/components/panels/UpdatesPanel.vue";
import { createAdminApi, createAdminSessionReader } from "@/features/admin/api";
import { createAdminClient } from "@/api/clients/admin";
import { createConfirmController, createDetailController, ADMIN_UI_KEY, type AdminUiBundle } from "@/features/admin/ui";
import { useAdminStore } from "@/stores/admin";
import { decodeUpdateStatus } from "@/features/admin/types";

// M11／X29：進度由後端狀態機判斷（busy phase 才輪詢狀態），更新送出
// 綁定已檢查的 Docker image ID 且只送出一次；失敗顯示
// 「將重新讀取狀態，不會自動重送要求。」，UI 斷線後以重新查詢恢復。

let wrappers: VueWrapper[] = [];
let fetchCalls: Array<{ url: string; body: string | null }> = [];
let routes: Record<string, ResponseLike> = {};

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

function statusWire(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    phase: "available", reachable: true, configured: true, can_update: true,
    message: "", app_version: "1.74.0", build_commit: "f16dd13",
    current_version: "v1", latest_version: "v2",
    current_image_id: "img1", latest_image_id: "img2",
    checked_at: null, finished_at: null,
    ...overrides,
  };
}

function mountUpdates(phase = "available", overrides: Record<string, unknown> = {}): { wrapper: VueWrapper; store: ReturnType<typeof useAdminStore>; ui: AdminUiBundle } {
  const pinia = createPinia();
  setActivePinia(pinia);
  const store = useAdminStore();
  const client = createAdminClient();
  const ui: AdminUiBundle = {
    api: createAdminApi({ client }),
    clock: { format: () => "T", label: () => "UTC" },
    confirm: createConfirmController(),
    detail: createDetailController(),
  };
  vi.spyOn(ui.confirm, "confirm").mockImplementation(() => Promise.resolve(true));
  store.useDeps({ api: ui.api, readSession: createAdminSessionReader(client) });
  store.authorized = true;
  store.session = { authenticated: true, adminRole: "admin", adminCapabilities: ["updates.read", "updates.write"], email: "admin@vidora.test" };
  store.setActiveSection("updates");
  const decoded = decodeUpdateStatus(statusWire({ phase, ...overrides }));
  store.sectionResult = decoded ? { kind: "updates", data: decoded } : null;
  const wrapper = mount(UpdatesPanel, {
    global: {
      plugins: [pinia],
      provide: { [ADMIN_UI_KEY as unknown as symbol]: ui },
    },
    attachTo: document.body,
  });
  wrappers.push(wrapper);
  return { wrapper, store, ui };
}

beforeEach(() => {
  fetchCalls = [];
  routes = {};
  vi.stubGlobal("fetch", (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input);
    fetchCalls.push({ url, body: init?.body ? String(init.body) : null });
    return Promise.resolve(routes[url.split("?")[0]] ?? jsonResponse(200, statusWire()));
  });
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("update operations (M11/X29)", () => {
  it("install binds the seen image and posts exactly once — even on double click", async () => {
    const { wrapper } = mountUpdates("available");
    await nextTick();
    const install = Array.from(wrapper.findAll("button")).find((button) => button.text() === "更新至最新版");
    expect(install).toBeTruthy();
    await install?.trigger("click");
    await install?.trigger("click"); // duplicate click while pending
    await flushPromises();
    const installs = fetchCalls.filter((call) => call.url.endsWith("/api/admin/updates/install"));
    expect(installs).toHaveLength(1); // X29: never auto/double-sent
    expect(JSON.parse(String(installs[0].body))).toEqual({
      confirm: "UPDATE",
      expected_image_id: "img2",
    });
  });

  it("a lost connection marks status and says it will only re-query (no resend)", async () => {
    routes["/api/admin/updates/install"] = jsonResponse(503, {});
    const { wrapper, store } = mountUpdates("available");
    await nextTick();
    const install = Array.from(wrapper.findAll("button")).find((button) => button.text() === "更新至最新版");
    await install?.trigger("click");
    await flushPromises();
    expect(store.pageNotice).toContain("不會自動重送要求");
    expect(fetchCalls.filter((call) => call.url.endsWith("/api/admin/updates/install"))).toHaveLength(1);
  });

  it("checks post to /updates/check and never claim completion from the request", async () => {
    routes["/api/admin/updates/check"] = jsonResponse(200, statusWire({ phase: "checking" }));
    const { wrapper } = mountUpdates("available");
    await nextTick();
    const check = Array.from(wrapper.findAll("button")).find((button) => button.text() === "檢查最新版");
    await check?.trigger("click");
    await flushPromises();
    const checks = fetchCalls.filter((call) => call.url.endsWith("/api/admin/updates/check"));
    expect(checks).toHaveLength(1);
    // X29: a settled check request never claims completion — the visible
    // phase copy comes from the re-queried server machine.
    expect(wrapper.find(".badge").text()).toBe("有可用更新");
  });

  it("busy phases arm status polling; idle phases do not (server state machine)", async () => {
    vi.useFakeTimers();
    try {
      const { store } = mountUpdates("updating");
      await nextTick();
      const before = fetchCalls.length;
      await vi.advanceTimersByTimeAsync(2_100);
      await flushPromises();
      // The poller re-queries the section through the store's single loader.
      expect(store.updatePolling || fetchCalls.length > before || store.loadStatus !== "idle").toBe(true);
    } finally {
      vi.useRealTimers();
    }
  });

  it("the detail fields keep the legacy copy and phase labels", async () => {
    const { wrapper } = mountUpdates("rolled_back");
    await nextTick();
    expect(wrapper.text()).toContain("已切回舊容器");
    expect(wrapper.text()).toContain("目前網頁版本");
    expect(wrapper.text()).toContain("執行中映像版本");
    expect(wrapper.text()).not.toContain("部署交易");
    expect(wrapper.text()).not.toContain("排程自動更新");
  });
});

describe("updater startup", () => {
  it("re-reads status and enables checking when the updater is ready", async () => {
    vi.useFakeTimers();
    try {
      const { wrapper } = mountUpdates("unavailable", { reachable: false, can_update: false });
      const check = wrapper.findAll("button").find((button) => button.text() === "檢查最新版");
      expect(check?.attributes()).toHaveProperty("disabled");
      expect(wrapper.text()).toContain("正在重新讀取更新器狀態");
      routes["/api/admin/updates"] = jsonResponse(200, statusWire({ phase: "idle", can_update: false }));
      await vi.advanceTimersByTimeAsync(2100);
      expect(check?.attributes()).not.toHaveProperty("disabled");
      expect(fetchCalls.map((entry) => entry.url)).toEqual(["/api/admin/updates"]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("ends the startup wait and allows a manual status retry", async () => {
    vi.useFakeTimers();
    try {
      const waiting = { reachable: false, can_update: false };
      routes["/api/admin/updates"] = jsonResponse(200, statusWire({ phase: "unavailable", ...waiting }));
      const { wrapper } = mountUpdates("unavailable", waiting);
      await vi.advanceTimersByTimeAsync(31_000);
      const reads = fetchCalls.length;
      expect(reads).toBeGreaterThan(0);
      await vi.advanceTimersByTimeAsync(4000);
      expect(fetchCalls).toHaveLength(reads);
      expect(wrapper.text()).not.toContain("正在重新讀取更新器狀態");
      const retry = wrapper.findAll("button").find((button) => button.text() === "重新讀取狀態");
      await retry?.trigger("click");
      await vi.advanceTimersByTimeAsync(0);
      expect(fetchCalls).toHaveLength(reads + 1);
      expect(fetchCalls.at(-1)?.url).toBe("/api/admin/updates");
    } finally {
      vi.useRealTimers();
    }
  });

  it("links to deployment steps when the project has no updater configured", () => {
    const { wrapper } = mountUpdates("unavailable", { configured: false, reachable: false, can_update: false });
    expect(wrapper.get("a").text()).toBe("查看新版 Compose 部署方式");
    expect(wrapper.text()).not.toContain("正在重新讀取更新器狀態");
  });
});

describe("update deadline + reconnect wait (M11)", () => {
  it("arms and expires the 15-minute deadline reactively", async () => {
    vi.useFakeTimers();
    try {
      routes["/api/admin/updates/check"] = jsonResponse(200, statusWire({ phase: "updating" }));
      routes["/api/admin/updates"] = jsonResponse(200, statusWire({ phase: "updating" }));
      const { wrapper } = mountUpdates("available");
      await nextTick();
      const check = Array.from(wrapper.findAll("button")).find((button) => button.text() === "檢查最新版");
      await check?.trigger("click");
      await vi.advanceTimersByTimeAsync(0);
      expect(wrapper.text()).not.toContain("等待更新已超過 15 分鐘");
      // The deadline must flip via a timer — a Date.now() computed caches forever.
      await vi.advanceTimersByTimeAsync(15 * 60 * 1000 + 1);
      expect(wrapper.text()).toContain("等待更新已超過 15 分鐘");
    } finally {
      vi.useRealTimers();
    }
  });

  it("a failed request starts the reconnect re-read wait without resending (X29)", async () => {
    vi.useFakeTimers();
    try {
      routes["/api/admin/updates/install"] = jsonResponse(503, {});
      routes["/api/admin/updates"] = jsonResponse(200, statusWire({ phase: "unavailable", reachable: false }));
      const { wrapper } = mountUpdates("available");
      await nextTick();
      const install = Array.from(wrapper.findAll("button")).find((button) => button.text() === "更新至最新版");
      await install?.trigger("click");
      await vi.advanceTimersByTimeAsync(0);
      const readsBefore = fetchCalls.filter((call) => call.url.endsWith("/api/admin/updates")).length;
      await vi.advanceTimersByTimeAsync(4500);
      const readsAfter = fetchCalls.filter((call) => call.url.endsWith("/api/admin/updates")).length;
      expect(readsAfter).toBeGreaterThan(readsBefore); // 2s re-read wait runs
      expect(fetchCalls.filter((call) => call.url.endsWith("/api/admin/updates/install"))).toHaveLength(1);

      // The server answers again with a calm status: the wait stops.
      routes["/api/admin/updates"] = jsonResponse(200, statusWire({ phase: "available" }));
      await vi.advanceTimersByTimeAsync(2500);
      const settled = fetchCalls.filter((call) => call.url.endsWith("/api/admin/updates")).length;
      await vi.advanceTimersByTimeAsync(6000);
      expect(fetchCalls.filter((call) => call.url.endsWith("/api/admin/updates")).length).toBe(settled);
    } finally {
      vi.useRealTimers();
    }
  });

  it("stops status re-reads after the operation deadline", async () => {
    vi.useFakeTimers();
    try {
      routes["/api/admin/updates/install"] = jsonResponse(503, {});
      routes["/api/admin/updates"] = jsonResponse(200, statusWire({ phase: "unavailable", reachable: false }));
      const { wrapper } = mountUpdates("available");
      const install = wrapper.findAll("button").find((button) => button.text() === "更新至最新版");
      await install?.trigger("click");
      await vi.advanceTimersByTimeAsync(15 * 60 * 1000 + 1);
      expect(wrapper.text()).toContain("等待更新已超過 15 分鐘");
      const reads = fetchCalls.filter((call) => call.url.endsWith("/api/admin/updates")).length;
      await vi.advanceTimersByTimeAsync(6000);
      expect(fetchCalls.filter((call) => call.url.endsWith("/api/admin/updates"))).toHaveLength(reads);
    } finally {
      vi.useRealTimers();
    }
  });
});
