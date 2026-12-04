import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import type { ResponseLike } from "@/api/transport";
import TunnelPanel from "@/features/admin/components/panels/TunnelPanel.vue";
import { createAdminApi, createAdminSessionReader } from "@/features/admin/api";
import { createAdminClient } from "@/api/clients/admin";
import { createConfirmController, createDetailController, ADMIN_UI_KEY, type AdminUiBundle } from "@/features/admin/ui";
import { useAdminStore } from "@/stores/admin";
import { decodeTunnelStatus } from "@/features/admin/types";

// Cloudflare Tunnel 面板：token 是 write-only（留空保留、儲存後清除），
// supervisor 的即時狀態要顯示在畫面上，儲存立即生效（不需重啟）。

let wrappers: VueWrapper[] = [];
let fetchCalls: Array<{ url: string; method: string; body: string | null }> = [];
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
    enabled: true, has_token: true, configured: true,
    state: "running", last_error: "", updated_at: "",
    ...overrides,
  };
}

function mountPanel(wire: Record<string, unknown>): { wrapper: VueWrapper; store: ReturnType<typeof useAdminStore> } {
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
  store.useDeps({ api: ui.api, readSession: createAdminSessionReader(client) });
  store.authorized = true;
  store.session = { authenticated: true, adminRole: "admin", adminCapabilities: ["settings.read", "settings.write"], email: "admin@vidora.test" };
  store.setActiveSection("cloudflare-tunnel");
  const decoded = decodeTunnelStatus(wire);
  store.sectionResult = decoded ? { kind: "cloudflare-tunnel", data: decoded } : null;
  const wrapper = mount(TunnelPanel, {
    global: {
      plugins: [pinia],
      provide: { [ADMIN_UI_KEY as unknown as symbol]: ui },
    },
    attachTo: document.body,
  });
  wrappers.push(wrapper);
  return { wrapper, store };
}

beforeEach(() => {
  fetchCalls = [];
  routes = {};
  vi.stubGlobal("fetch", (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input);
    fetchCalls.push({ url, method: init?.method || "GET", body: init?.body ? String(init.body) : null });
    return Promise.resolve(routes[url.split("?")[0]] ?? jsonResponse(200, {}));
  });
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("TunnelPanel", () => {
  it("renders the supervisor state without ever filling the token", () => {
    const { wrapper } = mountPanel(statusWire());
    const token = wrapper.get("#tunnel-token");
    expect((token.element as HTMLInputElement).value).toBe("");
    expect(token.attributes("placeholder")).toContain("留空以保留現有 token");
    expect(wrapper.text()).toContain("已設定（加密保存）");
    expect(wrapper.text()).toContain("運行中（cloudflared 在線）");
  });

  it("shows the suspension and error states verbatim", () => {
    const { wrapper } = mountPanel(statusWire({ state: "suspended-unhealthy", last_error: "本機健康檢查連續 3 次失敗，tunnel 已暫停：本機 /readyz 回應 503" }));
    expect(wrapper.text()).toContain("已暫停（本機健康檢查失敗，tunnel 已中斷）");
    expect(wrapper.text()).toContain("最後錯誤：本機健康檢查連續 3 次失敗");
  });

  it("saves without a token when the field is left blank, and clears a typed one", async () => {
    routes["/api/admin/tunnel"] = jsonResponse(200, statusWire());
    const { wrapper } = mountPanel(statusWire());

    await wrapper.get("form").trigger("submit");
    await flushPromises();
    const put = fetchCalls.find((call) => call.method === "PUT" && call.url.includes("/api/admin/tunnel"));
    expect(put).toBeTruthy();
    expect(JSON.parse(put?.body ?? "{}")).not.toHaveProperty("token");
    expect(JSON.parse(put?.body ?? "{}").enabled).toBe(true);

    await wrapper.get("#tunnel-token").setValue("brand-new-token");
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    const puts = fetchCalls.filter((call) => call.method === "PUT");
    expect(JSON.parse(puts[puts.length - 1]?.body ?? "{}").token).toBe("brand-new-token");
    expect((wrapper.get("#tunnel-token").element as HTMLInputElement).value).toBe("");
  });
});
