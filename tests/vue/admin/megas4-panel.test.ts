import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import type { ResponseLike } from "@/api/transport";
import MegaS4Panel from "@/features/admin/components/panels/MegaS4Panel.vue";
import { createAdminApi, createAdminSessionReader } from "@/features/admin/api";
import { createAdminClient } from "@/api/clients/admin";
import { createConfirmController, createDetailController, ADMIN_UI_KEY, type AdminUiBundle } from "@/features/admin/ui";
import { useAdminStore } from "@/stores/admin";
import { decodeMegaS4Status } from "@/features/admin/types";

// MEGA S4 面板：secret key 是 write-only（留空保留、儲存後清除），儲存
// 後端需重啟的提示要在畫面上；測試連線與備份上傳走各自的 POST 路由。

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
    enabled: true, endpoint: "https://ap-tokyo-1.megas4.com", bucket: "vidora-media",
    region: "us-east-1", access_key_id: "AKIA-TEST", has_secret: true, configured: true,
    backup_available: true,
    updated_at: "", last_backup_at: "", last_backup_key: "", last_backup_error: "",
    migrate_status: "", migrate_total: 0, migrate_done: 0, migrate_skipped: 0,
    migrate_missing: 0, migrate_failed: 0, migrate_bytes: 0,
    migrate_started_at: "", migrate_finished_at: "", migrate_error: "", migrate_failed_keys: [],
    migrate_backend_active: true,
    migrate_destination_changed: false,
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
  store.setActiveSection("mega-s4");
  const decoded = decodeMegaS4Status(wire);
  store.sectionResult = decoded ? { kind: "mega-s4", data: decoded } : null;
  const wrapper = mount(MegaS4Panel, {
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

describe("MegaS4Panel", () => {
  it("renders the stored settings without ever filling the secret", () => {
    const { wrapper } = mountPanel(statusWire());
    const secret = wrapper.get("#megas4-secret-key");
    expect((secret.element as HTMLInputElement).value).toBe("");
    expect(secret.attributes("placeholder")).toContain("留空以保留現有金鑰");
    expect(wrapper.text()).toContain("已設定（加密保存）");
    expect(wrapper.text()).toContain("需重啟 Vidora 才會生效");
    expect((wrapper.get("#megas4-endpoint").element as HTMLInputElement).value).toBe("https://ap-tokyo-1.megas4.com");
  });

  it("saves without a secret when the field is left blank, and clears a typed one", async () => {
    routes["/api/admin/megas4"] = jsonResponse(200, statusWire());
    const { wrapper } = mountPanel(statusWire());

    await wrapper.get("form").trigger("submit");
    await flushPromises();
    const put = fetchCalls.find((call) => call.method === "PUT" && call.url.includes("/api/admin/megas4"));
    expect(put).toBeTruthy();
    expect(JSON.parse(put?.body ?? "{}")).not.toHaveProperty("secret_key");

    await wrapper.get("#megas4-secret-key").setValue("brand-new-secret");
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    const puts = fetchCalls.filter((call) => call.method === "PUT");
    expect(JSON.parse(puts[puts.length - 1]?.body ?? "{}").secret_key).toBe("brand-new-secret");
    expect((wrapper.get("#megas4-secret-key").element as HTMLInputElement).value).toBe("");
  });

  it("tests the connection and uploads a backup through their routes", async () => {
    routes["/api/admin/megas4"] = jsonResponse(200, statusWire());
    const { wrapper } = mountPanel(statusWire());
    const buttons = wrapper.findAll("button");
    const testButton = buttons.find((button) => button.text() === "測試連線");
    const backupButton = buttons.find((button) => button.text() === "上傳最新備份");
    expect(testButton).toBeTruthy();
    expect(backupButton).toBeTruthy();

    await testButton?.trigger("click");
    await flushPromises();
    expect(fetchCalls.some((call) => call.method === "POST" && call.url.includes("/api/admin/megas4/test"))).toBe(true);

    await backupButton?.trigger("click");
    await flushPromises();
    expect(fetchCalls.some((call) => call.method === "POST" && call.url.includes("/api/admin/megas4/backup"))).toBe(true);
  });

  it("shows the server's reason when the connection test fails, not an unknown error", async () => {
    routes["/api/admin/megas4/test"] = jsonResponse(400, {
      error: "連線測試失敗：S3 GET 失敗：403（SignatureDoesNotMatch：The request signature we calculated does not match）",
    });
    const { wrapper, store } = mountPanel(statusWire());
    const testButton = wrapper.findAll("button").find((button) => button.text() === "測試連線");
    await testButton?.trigger("click");
    await flushPromises();
    // The API layer throws an ApiError plain object; the notice must
    // carry its message (the S3 cause), never the unknown-error text.
    expect(store.pageNoticeIsError).toBe(true);
    expect(store.pageNotice).toContain("連線測試失敗");
    expect(store.pageNotice).toContain("SignatureDoesNotMatch");
    expect(store.pageNotice).not.toContain("未知錯誤");
  });

  it("keeps a typed secret after testing the connection so the save that follows persists it", async () => {
    routes["/api/admin/megas4"] = jsonResponse(200, statusWire());
    const { wrapper } = mountPanel(statusWire());
    const secret = wrapper.get("#megas4-secret-key");
    await secret.setValue("just-verified-secret");

    const testButton = wrapper.findAll("button").find((button) => button.text() === "測試連線");
    await testButton?.trigger("click");
    await flushPromises();
    const probe = fetchCalls.find((call) => call.method === "POST" && call.url.includes("/api/admin/megas4/test"));
    expect(JSON.parse(probe?.body ?? "{}").secret_key).toBe("just-verified-secret");
    // Test persists nothing: clearing the field here would make the
    // following save drop the key it just verified.
    expect((secret.element as HTMLInputElement).value).toBe("just-verified-secret");

    await wrapper.get("form").trigger("submit");
    await flushPromises();
    const puts = fetchCalls.filter((call) => call.method === "PUT");
    expect(JSON.parse(puts[puts.length - 1]?.body ?? "{}").secret_key).toBe("just-verified-secret");
    expect((secret.element as HTMLInputElement).value).toBe("");
  });

  it("disables the backup upload and explains why when no in-app backup source exists", () => {
    const { wrapper } = mountPanel(statusWire({ backup_available: false }));
    const backupButton = wrapper.findAll("button").find((button) => button.text() === "上傳最新備份");
    expect(backupButton).toBeTruthy();
    expect(backupButton?.attributes("disabled")).toBeDefined();
    expect(wrapper.text()).toContain("PostgreSQL 部署的備份由 Coolify 管理");
    expect(wrapper.text()).not.toContain("串流上傳到 bucket 的 backups/ 資料夾");
  });

  it("starts a migration through its route", async () => {
    routes["/api/admin/megas4"] = jsonResponse(200, statusWire());
    const { wrapper } = mountPanel(statusWire());
    const migrateButton = wrapper.findAll("button").find((button) => button.text() === "開始搬移");
    expect(migrateButton).toBeTruthy();
    expect(migrateButton?.attributes("disabled")).toBeUndefined();
    expect(wrapper.text()).toContain("重新執行即可續傳");

    await migrateButton?.trigger("click");
    await flushPromises();
    expect(fetchCalls.some((call) => call.method === "POST" && call.url.includes("/api/admin/megas4/migrate"))).toBe(true);
  });

  it("disables migration until MEGA S4 is enabled and configured", () => {
    const { wrapper } = mountPanel(statusWire({ enabled: false, configured: false }));
    const migrateButton = wrapper.findAll("button").find((button) => button.text() === "開始搬移");
    expect(migrateButton?.attributes("disabled")).toBeDefined();
    expect(wrapper.text()).toContain("需先啟用 MEGA S4");
  });

  it("disables migration with restart guidance until the backend is active in this process", () => {
    const { wrapper } = mountPanel(statusWire({ migrate_backend_active: false }));
    const migrateButton = wrapper.findAll("button").find((button) => button.text() === "開始搬移");
    expect(migrateButton?.attributes("disabled")).toBeDefined();
    expect(wrapper.text()).toContain("MEGA S4 尚未成為目前啟用中的儲存後端");
    expect(wrapper.text()).toContain("請先儲存設定並重啟服務");
  });

  it("disables migration with restart guidance when the destination changed after boot", () => {
    const { wrapper } = mountPanel(statusWire({ migrate_destination_changed: true }));
    const migrateButton = wrapper.findAll("button").find((button) => button.text() === "開始搬移");
    expect(migrateButton?.attributes("disabled")).toBeDefined();
    expect(wrapper.text()).toContain("MEGA S4 的 endpoint、bucket 或 Access Key 已在啟動後變更");
    expect(wrapper.text()).toContain("請先重啟服務使目前設定生效後再執行搬移");
  });

  it("shows live progress and disables the button while a migration runs", () => {
    const { wrapper } = mountPanel(statusWire({
      migrate_status: "running", migrate_total: 5, migrate_done: 2, migrate_bytes: 4096,
      migrate_started_at: "2026-01-01T00:00:00Z",
    }));
    expect(wrapper.text()).toContain("搬移中：2 / 5");
    const migrateButton = wrapper.findAll("button").find((button) => button.text() === "開始搬移");
    expect(migrateButton?.attributes("disabled")).toBeDefined();
  });

  it("polls migration progress without resetting the form being edited", async () => {
    vi.useFakeTimers();
    routes["/api/admin/megas4"] = jsonResponse(200, statusWire({
      migrate_status: "running", migrate_total: 5, migrate_done: 3, migrate_bytes: 8192,
      migrate_started_at: "2026-01-01T00:00:00Z",
    }));
    const { wrapper } = mountPanel(statusWire({
      migrate_status: "running", migrate_total: 5, migrate_done: 1, migrate_bytes: 1024,
      migrate_started_at: "2026-01-01T00:00:00Z",
    }));
    expect(wrapper.text()).toContain("搬移中：1 / 5");

    // The admin edits settings and types a new secret mid-migration.
    const secret = wrapper.get("#megas4-secret-key");
    await secret.setValue("typed-during-migration");
    await wrapper.get("#megas4-bucket").setValue("edited-bucket");

    // One 3-second poll tick: progress advances, the form must survive.
    await vi.advanceTimersByTimeAsync(3000);
    expect(fetchCalls.some((call) => call.method === "GET" && call.url.includes("/api/admin/megas4"))).toBe(true);
    expect(wrapper.text()).toContain("搬移中：3 / 5");
    expect((secret.element as HTMLInputElement).value).toBe("typed-during-migration");
    expect((wrapper.get("#megas4-bucket").element as HTMLInputElement).value).toBe("edited-bucket");
  });

  it("shows the finished migration result, including failures kept locally", () => {
    const { wrapper } = mountPanel(statusWire({
      migrate_status: "partial", migrate_total: 5, migrate_done: 4, migrate_skipped: 1,
      migrate_missing: 1, migrate_failed: 1, migrate_error: "S3 PUT 失敗：500",
      migrate_failed_keys: ["v-x/original.mp4"], migrate_finished_at: "2026-01-01T00:00:00Z",
    }));
    expect(wrapper.text()).toContain("部分完成");
    expect(wrapper.text()).toContain("完成 4 支");
    expect(wrapper.text()).toContain("搬移失敗：1 支");
    expect(wrapper.text()).toContain("v-x/original.mp4");
    expect(wrapper.text()).toContain("本機檔案不存在而略過：1 支");
  });

  it("shows the last backup outcome from the status", () => {
    const { wrapper } = mountPanel(statusWire({
      last_backup_at: "2026-01-01T00:00:00Z", last_backup_key: "backups/a.vdb", last_backup_error: "S3 PUT 失敗：403",
    }));
    expect(wrapper.text()).toContain("backups/a.vdb");
    expect(wrapper.text()).toContain("上次備份上傳失敗");
  });
});
