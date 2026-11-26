import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { nextTick } from "vue";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import type { ResponseLike } from "@/api/transport";
import GoogleDrivePanel from "@/features/admin/components/panels/GoogleDrivePanel.vue";
import { createAdminApi, createAdminSessionReader } from "@/features/admin/api";
import { createAdminClient } from "@/api/clients/admin";
import { createConfirmController, createDetailController, ADMIN_UI_KEY, type AdminUiBundle } from "@/features/admin/ui";
import { useAdminStore } from "@/stores/admin";
import { decodeGDriveStatus } from "@/features/admin/types";

// 授權失效（invalid_grant 等）時面板只給一個「重新授權 Google 帳號」動作：
// 不把「立即備份影片與字幕」留在畫面上誤導，也不要求先中斷連接才知道要重連。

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
    connected: true, reauth_required: false,
    email: "admin@example.test", folder_id: "folder-1", folder_name: "Vidora 影片備份",
    last_sync_at: "", last_sync: "", syncing: false,
    progress: { total: 0, completed: 0, uploaded: 0, skipped: 0, failed: 0, current_file: "", current_bytes: 0, current_file_bytes: 0 },
    file_count: 3,
    ...overrides,
  };
}

function mountPanel(wire: Record<string, unknown>): { wrapper: VueWrapper; store: ReturnType<typeof useAdminStore>; ui: AdminUiBundle } {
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
  store.session = { authenticated: true, adminRole: "admin", adminCapabilities: ["settings.read", "settings.write"], email: "admin@vidora.test" };
  store.setActiveSection("google-drive");
  const decoded = decodeGDriveStatus(wire);
  store.sectionResult = decoded ? { kind: "google-drive", data: decoded } : null;
  const wrapper = mount(GoogleDrivePanel, {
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
    fetchCalls.push({ url, method: init?.method || "GET", body: init?.body ? String(init.body) : null });
    return Promise.resolve(routes[url.split("?")[0]] ?? jsonResponse(200, {}));
  });
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

function button(wrapper: VueWrapper, label: string) {
  return Array.from(wrapper.findAll("button")).find((entry) => entry.text() === label);
}

describe("Google Drive re-authorization", () => {
  it("a dead grant offers one 重新授權 action and hides the backup button", async () => {
    const { wrapper } = mountPanel(statusWire({
      connected: false, reauth_required: true,
      email: "admin@example.test", folder_id: "folder-1",
      last_sync: "備份失敗：Google 授權已失效，請重新授權 Google 帳號。",
    }));
    await nextTick();
    expect(wrapper.text()).toContain("Google 授權已失效");
    expect(wrapper.text()).toContain("Google 授權已過期或被撤銷");
    expect(button(wrapper, "重新授權 Google 帳號")).toBeTruthy();
    expect(button(wrapper, "中斷連接")).toBeTruthy();
    expect(button(wrapper, "立即備份影片與字幕")).toBeUndefined();
    expect(button(wrapper, "連接 Google 帳號")).toBeUndefined();
  });

  it("重新授權 starts the same consent flow as 連接", async () => {
    routes["/api/admin/gdrive/connect"] = jsonResponse(200, { authorize_url: "" });
    const { wrapper } = mountPanel(statusWire({ connected: false, reauth_required: true }));
    await nextTick();
    await button(wrapper, "重新授權 Google 帳號")?.trigger("click");
    await flushPromises();
    const connects = fetchCalls.filter((call) => call.url.endsWith("/api/admin/gdrive/connect"));
    expect(connects).toHaveLength(1);
    expect(connects[0].method).toBe("POST");
  });

  it("重新授權 waits for a running backup to finish", async () => {
    const { wrapper } = mountPanel(statusWire({ connected: false, reauth_required: true, syncing: true }));
    await nextTick();
    expect(button(wrapper, "重新授權 Google 帳號")?.attributes("disabled")).toBeDefined();
    expect(button(wrapper, "中斷連接")?.attributes("disabled")).toBeDefined();
  });

  it("a healthy connection keeps the backup button and no re-auth copy", async () => {
    const { wrapper } = mountPanel(statusWire());
    await nextTick();
    expect(button(wrapper, "立即備份影片與字幕")).toBeTruthy();
    expect(button(wrapper, "重新授權 Google 帳號")).toBeUndefined();
    expect(wrapper.text()).not.toContain("Google 授權已失效");
  });
});
