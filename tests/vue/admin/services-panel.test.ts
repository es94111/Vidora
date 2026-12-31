import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { mount, flushPromises, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import type { ResponseLike } from "@/api/transport";
import ServicesPanel from "@/features/admin/components/panels/ServicesPanel.vue";
import AdminConfirmHost from "@/features/admin/components/AdminConfirmHost.vue";
import { createAdminApi, createAdminSessionReader } from "@/features/admin/api";
import { createAdminClient } from "@/api/clients/admin";
import { createConfirmController, createDetailController, ADMIN_UI_KEY, type AdminUiBundle } from "@/features/admin/ui";
import { macServiceSummary, readMacChoice, votersOf } from "@/features/admin/macSpeech";
import { useAdminStore } from "@/stores/admin";

let wrappers: VueWrapper[] = [];
let fetchCalls: string[] = [];
let macModels: { id: string; label: string }[] | null = null;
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
  macModels = null;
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
      return Promise.resolve(jsonResponse(200, { models: macModels ?? [{ id: "model-v1", label: "Model v1" }] }));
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

const COHERE = "mlx-community/cohere-transcribe-2.0-bf16";
const QWEN = "mlx-local/qwen3-asr-1.7b";
const BLACKBEAR = "mlx-local/blackbear-asr";

function valueOf(id: string): string | undefined {
  return (dialog(`#${id}`) as HTMLSelectElement | null)?.value;
}

describe("Mac transcription service", () => {
  async function openMacEditor(): Promise<void> {
    const { wrapper } = mountServices();
    panelVm(wrapper).create();
    await flushPromises();
    setSelect("service-kind", "mac");
    await flushPromises();
  }

  async function saveForm(): Promise<void> {
    dialog("form")?.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    await flushPromises();
    clickButton("確認儲存");
    await flushPromises();
  }

  it("names the three models, keeps them different and saves the choice", async () => {
    await openMacEditor();
    expect([valueOf("mac-main"), valueOf("mac-voting"), valueOf("mac-second"), valueOf("mac-third")]).toEqual([COHERE, "on", QWEN, BLACKBEAR]);
    // Cloud-only settings are out of the way.
    for (const id of ["service-protocol", "service-model", "service-tier", "service-backup"]) expect(dialog(`#${id}`)).toBeNull();

    // Whoever held the model takes the place that became free.
    setSelect("mac-main", QWEN);
    await flushPromises();
    expect([valueOf("mac-main"), valueOf("mac-second"), valueOf("mac-third")]).toEqual([QWEN, COHERE, BLACKBEAR]);
    setSelect("mac-second", BLACKBEAR);
    await flushPromises();
    expect([valueOf("mac-second"), valueOf("mac-third")]).toEqual([BLACKBEAR, COHERE]);

    setInput("service-name", "書房的 Mac");
    setInput("service-url", "http://100.64.0.10:8766/v1");
    setSelect("service-key", "k1");
    await saveForm();
    expect(savedBodies[0]).toMatchObject({
      kind: "transcription", protocol: "openai", model: QWEN, voters: `${BLACKBEAR},${COHERE}`, backup_id: "", key_id: "k1",
    });
  });

  it("saves a single model without voters", async () => {
    await openMacEditor();
    setSelect("mac-voting", "off");
    await flushPromises();
    expect(dialog("#mac-second")).toBeNull();
    setInput("service-name", "Mac");
    setInput("service-url", "http://100.64.0.10:8766/v1");
    setSelect("service-key", "k1");
    await saveForm();
    expect(savedBodies[0]).toMatchObject({ model: COHERE, voters: "off" });
  });

  it("marks the models a Mac does not have", async () => {
    macModels = [{ id: COHERE, label: "Cohere Transcribe 2" }];
    await openMacEditor();
    setInput("service-url", "http://100.64.0.10:8766/v1");
    setSelect("service-key", "k1");
    clickButton("檢查這台 Mac 裝了哪些模型");
    await flushPromises();
    expect(document.body.textContent).toContain("這台 Mac 已安裝：Cohere Transcribe 2。");
    const labels = Array.from((dialog("#mac-main") as HTMLSelectElement).options, (option) => option.text);
    expect(labels).toEqual(["Cohere Transcribe 2", "Qwen3-ASR 1.7B（這台 Mac 沒有安裝）", "BlackBear ASR（黑熊）（這台 Mac 沒有安裝）"]);
  });

  it("leaves other services without voters", async () => {
    await openMacEditor();
    setSelect("service-kind", "transcription");
    await flushPromises();
    setInput("service-name", "雲端");
    setInput("service-url", "https://api.example.com/v1");
    setInput("service-model", "whisper-1");
    setSelect("service-key", "k1");
    await saveForm();
    expect(savedBodies[0]).toMatchObject({ kind: "transcription", model: "whisper-1", protocol: "auto" });
    expect(savedBodies[0]).not.toHaveProperty("voters");
  });

  it("says in one line which models a saved service uses", () => {
    expect(macServiceSummary(COHERE, `${QWEN},${BLACKBEAR}`)).toBe("主要 Cohere Transcribe 2 · 投票 Qwen3-ASR 1.7B、BlackBear ASR（黑熊）");
    expect(macServiceSummary(QWEN, "off")).toBe("主要 Qwen3-ASR 1.7B · 不投票");
    // Saved before the choice existed: opening it does not switch voting on or off.
    expect(macServiceSummary(COHERE, "")).toContain("依 Mac 上的設定");
    expect(votersOf(readMacChoice(COHERE, "", false))).toBe("");
    expect(readMacChoice(`${COHERE}@abc`, "off", false)).toMatchObject({ main: `${COHERE}@abc`, voting: "off" });
  });
});
