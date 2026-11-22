import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, shallowMount, type VueWrapper } from "@vue/test-utils";
import { createPinia } from "pinia";
import type { ResponseLike } from "@/api/transport";
import AdminShell from "@/features/admin/components/AdminShell.vue";

let wrapper: VueWrapper | null = null;
let fetchCalls: string[] = [];
let role = "admin";
let capabilities: string[] = [];

const readCapabilities = ["users.read", "overview.read", "services.read", "usage.read", "errors.read", "audit.read", "health.read", "costs.read", "quality.read", "jobs.read", "alerts.read"];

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

beforeEach(() => {
  fetchCalls = [];
  role = "admin";
  capabilities = [...readCapabilities, "settings.read", "backups.read", "keys.read", "feedback.read", "exports.read"];
  window.localStorage.clear();
  window.history.replaceState(null, "", "/admin");
  vi.stubGlobal("fetch", (input: string | URL | Request, init?: RequestInit) => {
    const url = new URL(String(input), window.location.href);
    fetchCalls.push(`${init?.method ?? "GET"} ${url.pathname}`);
    if (url.pathname === "/api/session") {
      return Promise.resolve(jsonResponse(200, {
        authenticated: true,
        admin_role: role,
        admin_capabilities: capabilities,
        email: "admin@vidora.test",
      }));
    }
    if (url.pathname === "/api/admin/overview") {
      return Promise.resolve(jsonResponse(200, { stats: {}, trend: [], services: [], period_days: 30 }));
    }
    if (["/api/admin/users", "/api/admin/errors", "/api/admin/backups"].includes(url.pathname)) {
      return Promise.resolve(jsonResponse(200, { items: [], total: 0, limit: 25, offset: 0 }));
    }
    if (url.pathname === "/api/admin/membership/settings") {
      return Promise.resolve(jsonResponse(200, { registration_open: true }));
    }
    if (url.pathname === "/api/admin/gdrive") return Promise.resolve(jsonResponse(200, { connected: true }));
    if (url.pathname === "/api/app-version") {
      return Promise.resolve(jsonResponse(200, { revision: "a".repeat(64), version: "2.4.1" }));
    }
    return Promise.resolve(jsonResponse(404, {}));
  });
});

describe("admin grouped navigation", () => {
  it("opens users by default and only loads the view selected within a group", async () => {
    wrapper = shallowMount(AdminShell, { global: { plugins: [createPinia()] } });
    await flushPromises();
    expect(wrapper.findAll(".admin-main-nav a").map((link) => link.text())).toEqual(["使用者", "AI 設定", "錯誤與備份"]);
    expect(wrapper.get("h1").text()).toBe("使用者管理");
    expect(fetchCalls.filter((call) => call.startsWith("GET /api/admin/"))).toEqual([
      "GET /api/admin/users", "GET /api/admin/membership/settings",
    ]);

    await wrapper.get('.admin-main-nav a[href="#errors"]').trigger("click");
    await flushPromises();
    expect(wrapper.get("h1").text()).toBe("服務錯誤紀錄");
    expect(wrapper.get('.admin-topic-nav a[href="#backups"]').text()).toBe("備份與復原");
    expect(fetchCalls).not.toContain("GET /api/admin/backups");

    await wrapper.get('.admin-topic-nav a[href="#backups"]').trigger("click");
    await flushPromises();
    expect(wrapper.findAll(".admin-view-nav a").map((link) => link.attributes("href"))).toEqual(["#backups", "#google-drive"]);
    expect(fetchCalls).toContain("GET /api/admin/backups");
    expect(fetchCalls).not.toContain("GET /api/admin/gdrive");

    window.history.back();
    await vi.waitFor(() => expect(wrapper?.get("h1").text()).toBe("服務錯誤紀錄"));
    window.history.forward();
    await vi.waitFor(() => expect(wrapper?.get("h1").text()).toBe("網站備份與復原"));
  });

  it("loads the Google Drive view directly after authorization returns", async () => {
    window.history.replaceState(null, "", "/admin?gdrive=connected#google-drive");
    wrapper = shallowMount(AdminShell, { global: { plugins: [createPinia()] } });
    await flushPromises();
    expect(wrapper.get("h1").text()).toBe("Google Drive 備份");
    expect(wrapper.get(".page-notice").text()).toContain("Google Drive 已連接");
    expect(fetchCalls.filter((call) => call.startsWith("GET /api/admin/"))).toEqual(["GET /api/admin/gdrive"]);
  });

  it.each(["operator", "viewer"])("uses the first permitted view for a %s with a restricted bookmark", async (adminRole) => {
    role = adminRole;
    capabilities = readCapabilities;
    window.history.replaceState(null, "", "/admin#google-drive");
    wrapper = shallowMount(AdminShell, { global: { plugins: [createPinia()] } });
    await flushPromises();
    expect(wrapper.get("h1").text()).toBe("使用者管理");
    expect(fetchCalls.filter((call) => call.startsWith("GET /api/admin/"))).toEqual(["GET /api/admin/users"]);
    await wrapper.get('.admin-main-nav a[href="#errors"]').trigger("click");
    await flushPromises();
    expect(wrapper.find('a[href="#backups"]').exists()).toBe(false);
    expect(wrapper.find('a[href="#feedback"]').exists()).toBe(false);
  });
});

afterEach(() => {
  wrapper?.unmount();
  wrapper = null;
  document.body.replaceChildren();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("admin app version", () => {
  it("shows the version returned by the app-version endpoint", async () => {
    wrapper = shallowMount(AdminShell, { global: { plugins: [createPinia()] } });
    await flushPromises();

    expect(fetchCalls).toContain("GET /api/app-version");
    expect(wrapper.find(".app-version").text()).toBe("版本 2.4.1");
  });
});
