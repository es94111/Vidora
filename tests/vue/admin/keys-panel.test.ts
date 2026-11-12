import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { mount, flushPromises, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import type { ResponseLike } from "@/api/transport";
import KeysPanel from "@/features/admin/components/panels/KeysPanel.vue";
import { createAdminApi, createAdminSessionReader } from "@/features/admin/api";
import { createAdminClient } from "@/api/clients/admin";
import { createConfirmController, createDetailController, ADMIN_UI_KEY, type AdminUiBundle } from "@/features/admin/ui";
import { useAdminStore } from "@/stores/admin";
import { decodeKeyRow, type AdminListPayload, type AdminKeyRow } from "@/features/admin/types";

// M03／X16：金鑰明文只活在編輯器的短期記憶體——儲存、取消、關閉、卸載都
// 必須清除；絕不持久化、不寫 log、不讀回（列表只有遮罩／指紋）。

let wrappers: VueWrapper[] = [];
let fetchCalls: string[] = [];
let routes: Record<string, ResponseLike> = {};
let bodies: string[] = [];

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

const KEY_ROW_WIRE = {
  id: "k1", name: "團隊對話服務", read_only: false, enabled: true,
  masked: "sk-…ab", fingerprint: "f9e2", service_count: 1, last_used_at: null,
};

function keysPayload(): AdminListPayload<AdminKeyRow> {
  const row = decodeKeyRow(KEY_ROW_WIRE);
  return { items: row ? [row] : [], total: 1, limit: 25, offset: 0 };
}

function dialog(selector: string): HTMLElement | null {
  // BaseDialog teleports to body — query the document, not the wrapper tree.
  return document.querySelector<HTMLElement>(selector);
}

function mountKeys(options: { confirmResult?: boolean } = {}): { wrapper: VueWrapper; store: ReturnType<typeof useAdminStore>; ui: AdminUiBundle } {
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
  // Auto-accept (or decline) every confirmation without driving the dialog.
  vi.spyOn(ui.confirm, "confirm").mockImplementation(() => Promise.resolve(options.confirmResult ?? true));
  store.useDeps({ api: ui.api, readSession: createAdminSessionReader(client) });
  store.authorized = true;
  store.session = { authenticated: true, adminRole: "admin", adminCapabilities: ["keys.read", "keys.write"], email: "admin@vidora.test" };
  store.setActiveSection("keys");
  store.sectionResult = { kind: "keys", data: keysPayload() };
  const wrapper = mount(KeysPanel, {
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
  bodies = [];
  routes = {
    "/api/admin/keys": jsonResponse(200, { items: [KEY_ROW_WIRE], total: 1, limit: 25, offset: 0 }),
  };
  window.localStorage.clear();
  vi.stubGlobal("fetch", (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input);
    fetchCalls.push(url);
    if (init?.body) bodies.push(String(init.body));
    return Promise.resolve(routes[url.split("?")[0]] ?? jsonResponse(404, {}));
  });
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  document.body.replaceChildren();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

async function openEditor(wrapper: VueWrapper): Promise<void> {
  panelVm(wrapper).create();
  await flushPromises();
}

/** VTU's mount generics drop `defineExpose` members — read them typed. */
function panelVm(wrapper: VueWrapper): InstanceType<typeof KeysPanel> {
  return wrapper.vm as InstanceType<typeof KeysPanel>;
}

function clickButton(label: string): void {
  const target = Array.from(document.querySelectorAll<HTMLButtonElement>("button"))
    .find((button) => button.textContent === label);
  target?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
}

describe("key secret lifecycle (M03/X16/M12)", () => {
  it("the editor sends the secret exactly once and closes after save", async () => {
    const { wrapper, store } = mountKeys();
    await openEditor(wrapper);
    const secret = dialog("#key-secret") as HTMLInputElement;
    expect(secret).toBeTruthy();
    secret.value = "sk-live-NEWSECRET";
    secret.dispatchEvent(new Event("input"));
    dialog("form")?.dispatchEvent(new Event("submit", { cancelable: true }));
    await flushPromises();
    const save = bodies.find((body) => body.includes("sk-live-NEWSECRET"));
    expect(save).toBeTruthy();
    expect(JSON.parse(String(save))).toMatchObject({ secret: "sk-live-NEWSECRET" });
    expect(bodies.filter((body) => body.includes("NEWSECRET"))).toHaveLength(1);
    expect(dialog("#key-secret")).toBeNull();
    expect(store.guards.editorOpen).toBe(false);
  });

  it("cancel clears the typed secret and reopening shows an empty field", async () => {
    const { wrapper } = mountKeys();
    await openEditor(wrapper);
    const secret = dialog("#key-secret") as HTMLInputElement;
    secret.value = "sk-live-LEAK";
    secret.dispatchEvent(new Event("input"));
    expect(window.localStorage.length).toBe(0); // X16: never persisted
    clickButton("取消");
    await flushPromises();
    expect(dialog("#key-secret")).toBeNull();
    expect(bodies.some((body) => body.includes("LEAK"))).toBe(false);

    // Reopening proves the secret left the component state, not just the DOM.
    await openEditor(wrapper);
    const fresh = dialog("#key-secret") as HTMLInputElement;
    expect(fresh.value).toBe("");
    clickButton("取消");
    await flushPromises();
  });

  it("unmount (leave / logout / 降權) purges the secret entirely (M12)", async () => {
    const { wrapper } = mountKeys();
    await openEditor(wrapper);
    const secret = dialog("#key-secret") as HTMLInputElement;
    secret.value = "sk-live-BYE";
    secret.dispatchEvent(new Event("input"));
    await flushPromises();
    wrapper.unmount();
    wrappers = [];
    document.body.replaceChildren();
    expect(document.body.innerHTML).not.toContain("sk-live-BYE");
    expect(bodies.some((body) => body.includes("BYE"))).toBe(false);
    expect(window.localStorage.length).toBe(0);
  });

  it("a declined dirty-confirm keeps the editor and all input, including the secret (dirty guard, G10/X12)", async () => {
    const { wrapper } = mountKeys({ confirmResult: false });
    await openEditor(wrapper);
    const name = dialog("#key-name") as HTMLInputElement;
    name.value = "改過的名字";
    name.dispatchEvent(new Event("input"));
    const secret = dialog("#key-secret") as HTMLInputElement;
    secret.value = "sk-live-KEEP";
    secret.dispatchEvent(new Event("input"));
    clickButton("取消");
    await flushPromises();
    expect(dialog("#key-name")).toBeTruthy();
    expect((dialog("#key-name") as HTMLInputElement).value).toBe("改過的名字");
    expect((dialog("#key-secret") as HTMLInputElement).value).toBe("sk-live-KEEP");
  });

  it("rotating a key asks for the service-binding confirmation first (M03)", async () => {
    const { wrapper, ui } = mountKeys();
    await flushPromises();
    const editButton = wrapper.findAll("button").find((button) => button.text() === "編輯 / 輪替");
    expect(editButton).toBeTruthy();
    await editButton?.trigger("click");
    await flushPromises();
    const secret = dialog("#key-secret") as HTMLInputElement;
    secret.value = "sk-rotated";
    secret.dispatchEvent(new Event("input"));
    dialog("form")?.dispatchEvent(new Event("submit", { cancelable: true }));
    await flushPromises();
    expect(ui.confirm.confirm).toHaveBeenCalledWith(
      "變更服務使用中的金鑰？",
      "「團隊對話服務」目前綁定 1 個服務。輪替或停用後，這些服務的後續請求將立即受到影響。",
      "確認變更",
      false,
    );
  });

  it("the list shows only mask + fingerprint — never a readable key (M03)", async () => {
    const { wrapper } = mountKeys();
    await flushPromises();
    const text = wrapper.text();
    expect(text).toContain("sk-…ab");
    expect(text).toContain("指紋 f9e2");
    expect(text).toContain("AES-GCM 加密儲存");
  });
});

describe("discardGuard leave gate（AdminShell 換頁/刷新契約）", () => {
  it("resolves true only when the editor actually closes", async () => {
    // Clean/no editor: leaving is allowed (was broken — Promise<void> read as decline).
    const accepted = mountKeys({ confirmResult: true });
    expect(await panelVm(accepted.wrapper).discardGuard()).toBe(true);

    // Dirty editor + confirmed discard: closes AND the leave proceeds.
    await openEditor(accepted.wrapper);
    const name = dialog("#key-name") as HTMLInputElement;
    name.value = "改過的名稱";
    name.dispatchEvent(new Event("input"));
    expect(await panelVm(accepted.wrapper).discardGuard()).toBe(true);
    expect(dialog("#key-name")).toBeNull();

    // Dirty editor + declined discard: the leave is refused and input kept.
    const declined = mountKeys({ confirmResult: false });
    await openEditor(declined.wrapper);
    const kept = dialog("#key-name") as HTMLInputElement;
    kept.value = "保留的輸入";
    kept.dispatchEvent(new Event("input"));
    expect(await panelVm(declined.wrapper).discardGuard()).toBe(false);
    expect((dialog("#key-name") as HTMLInputElement).value).toBe("保留的輸入");
  });
});
