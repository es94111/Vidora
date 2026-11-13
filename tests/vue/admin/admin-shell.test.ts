import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, shallowMount, type VueWrapper } from "@vue/test-utils";
import { createPinia } from "pinia";
import type { ResponseLike } from "@/api/transport";
import AdminShell from "@/features/admin/components/AdminShell.vue";

let wrapper: VueWrapper | null = null;
let fetchCalls: string[] = [];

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
  window.localStorage.clear();
  window.history.replaceState(null, "", "/admin");
  vi.stubGlobal("fetch", (input: string | URL | Request, init?: RequestInit) => {
    const url = new URL(String(input), window.location.href);
    fetchCalls.push(`${init?.method ?? "GET"} ${url.pathname}`);
    if (url.pathname === "/api/session") {
      return Promise.resolve(jsonResponse(200, {
        authenticated: true,
        admin_role: "admin",
        admin_capabilities: ["overview.read"],
        email: "admin@vidora.test",
      }));
    }
    if (url.pathname === "/api/admin/overview") {
      return Promise.resolve(jsonResponse(200, { stats: {}, trend: [], services: [], period_days: 30 }));
    }
    if (url.pathname === "/api/app-version") {
      return Promise.resolve(jsonResponse(200, { revision: "a".repeat(64), version: "2.4.1" }));
    }
    return Promise.resolve(jsonResponse(404, {}));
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
