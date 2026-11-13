import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { mount, flushPromises, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import type { ResponseLike } from "@/api/transport";
import ServicesPanel from "@/features/admin/components/panels/ServicesPanel.vue";
import AdminConfirmHost from "@/features/admin/components/AdminConfirmHost.vue";
import { createAdminApi, createAdminSessionReader } from "@/features/admin/api";
import { createAdminClient } from "@/api/clients/admin";
import { createConfirmController, createDetailController, ADMIN_UI_KEY, type AdminUiBundle } from "@/features/admin/ui";
import { useAdminStore } from "@/stores/admin";

let wrappers: VueWrapper[] = [];
let fetchCalls: string[] = [];
let savedBodies: Record<string, unknown>[] = [];
let releaseServiceSave: ((response: ResponseLike) => void) | null = null;
let serviceSaveResponse: Promise<ResponseLike>;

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

function dialog(selector: string): HTMLElement | null {
  return document.querySelector<HTMLElement>(selector);
}

function clickButton(label: string): void {
  const target = Array.from(document.querySelectorAll<HTMLButtonElement>("button"))
    .find((button) => button.textContent?.trim() === label);
  target?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
}

function setInput(id: string, value: string): void {
  const input = dialog(`#${id}`) as HTMLInputElement;
  input.value = value;
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

function setSelect(id: string, value: string): void {
  const select = dialog(`#${id}`) as HTMLSelectElement;
  select.value = value;
  select.dispatchEvent(new Event("change", { bubbles: true }));
}

function panelVm(wrapper: VueWrapper): InstanceType<typeof ServicesPanel> {
  return wrapper.vm as InstanceType<typeof ServicesPanel>;
}

function mountServices(): { wrapper: VueWrapper; store: ReturnType<typeof useAdminStore>; ui: AdminUiBundle } {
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
  store.session = {
    authenticated: true,
    adminRole: "admin",
    adminCapabilities: ["services.read", "services.write"],
    email: "admin@vidora.test",
  };
  store.setActiveSection("services");
  store.sectionResult = { kind: "services", data: { items: [], total: 0, limit: 25, offset: 0 } };
  const confirmWrapper = mount(AdminConfirmHost, {
    props: { controller: ui.confirm },
    attachTo: document.body,
  });
  const wrapper = mount(ServicesPanel, {
    global: {
      plugins: [pinia],
      provide: { [ADMIN_UI_KEY as unknown as symbol]: ui },
    },
    attachTo: document.body,
  });
  wrappers.push(confirmWrapper, wrapper);
  return { wrapper, store, ui };
}

beforeEach(() => {
  fetchCalls = [];
  savedBodies = [];
  releaseServiceSave = null;
  serviceSaveResponse = new Promise((resolve) => {
    releaseServiceSave = resolve;
  });
  window.localStorage.clear();
  vi.stubGlobal("fetch", (input: string | URL | Request, init?: RequestInit) => {
    const url = new URL(String(input), window.location.href);
    fetchCalls.push(`${init?.method ?? "GET"} ${url.pathname}`);
    if (url.pathname === "/api/admin/keys") {
      return Promise.resolve(jsonResponse(200, {
        items: [{ id: "k1", name: "API 金鑰", read_only: false, enabled: true }], total: 1, limit: 100, offset: 0,
      }));
    }
    if (url.pathname === "/api/admin/services/models") {
      return Promise.resolve(jsonResponse(200, { models: [{ id: "model-v1", label: "Model v1" }] }));
    }
    if (url.pathname === "/api/admin/model-limits") {
      return Promise.resolve(jsonResponse(200, { path: "" }));
    }
    if (url.pathname === "/api/admin/services" && init?.method === "POST") {
      savedBodies.push(JSON.parse(String(init.body)) as Record<string, unknown>);
      return serviceSaveResponse;
    }
    if (url.pathname === "/api/admin/services") {
      return Promise.resolve(jsonResponse(200, { items: [], total: 0, limit: 25, offset: 0 }));
    }
    return Promise.resolve(jsonResponse(404, {}));
  });
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  document.body.replaceChildren();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("AI service model save confirmation", () => {
  it("shows confirmation without a saving spinner, then saves once after acceptance", async () => {
    const { wrapper, store } = mountServices();
    panelVm(wrapper).create();
    await flushPromises();

    setInput("service-name", "主要對話服務");
    setInput("service-url", "https://api.example.com/v1");
    setSelect("service-key", "k1");
    clickButton("讀取可用模型");
    await flushPromises();
    setSelect("service-model-options", "model-v1");
    await flushPromises();
    expect((dialog("#service-model") as HTMLInputElement).value).toBe("model-v1");

    dialog("form")?.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    await flushPromises();

    const backdrops = Array.from(document.querySelectorAll<HTMLElement>(".vidora-dialog-backdrop"));
    expect(backdrops).toHaveLength(2);
    const topBackdrop = document.querySelector<HTMLElement>(".vidora-dialog-backdrop--top");
    expect(topBackdrop?.querySelector('[role="dialog"]')?.getAttribute("aria-label")).toBe("確認 AI 服務設定？");
    expect(Array.from(document.querySelectorAll("button")).some((button) => button.textContent?.trim() === "正在儲存…")).toBe(false);
    expect(savedBodies).toHaveLength(0);

    clickButton("確認儲存");
    await flushPromises();
    expect(document.querySelector('[role="dialog"][aria-label="確認 AI 服務設定？"]')).toBeNull();
    expect(savedBodies).toHaveLength(1);
    expect(savedBodies[0]).toMatchObject({ model: "model-v1", key_id: "k1" });
    expect(Array.from(document.querySelectorAll("button")).some((button) => button.textContent?.trim() === "正在儲存…")).toBe(true);

    releaseServiceSave?.(jsonResponse(201, { service: { id: "service-new", model: "model-v1" } }));
    await flushPromises();
    expect(fetchCalls).toContain("GET /api/admin/model-limits");
    expect(dialog("#service-model")).toBeNull();
    expect(store.guards.editorOpen).toBe(false);
    expect(store.guards.editorBusy).toBe(false);
  });
});
