import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import VoteReaderPanel from "@/features/admin/components/panels/VoteReaderPanel.vue";
import { createAdminApi, createAdminSessionReader } from "@/features/admin/api";
import { createAdminClient } from "@/api/clients/admin";
import { decodeVoteReaderData } from "@/features/admin/types";
import { ADMIN_UI_KEY, createConfirmController, createDetailController, type AdminUiBundle } from "@/features/admin/ui";
import { useAdminStore } from "@/stores/admin";

const saved = {
  enabled: false, service_id: "", model: "gpt-6.1-terra", effort: "high", prompt: "內建提示詞", prompt_default: "內建提示詞",
  terms: "內建詞", terms_default: "內建詞", format: "固定格式", updated_at: "",
  services: [{ id: "s1", name: "OpenAI", model: "gpt-6-luna", is_default: true }, { id: "s2", name: "另一個", model: "m", is_default: false }],
};
let bodies: Record<string, unknown>[] = [];
let refuse = false;
let wrapper: VueWrapper | undefined;

function open(data: Record<string, unknown> = {}, capabilities = ["settings.read", "settings.write"]): ReturnType<typeof useAdminStore> {
  const pinia = createPinia();
  setActivePinia(pinia);
  const store = useAdminStore();
  const client = createAdminClient();
  const ui: AdminUiBundle = {
    api: createAdminApi({ client }), clock: { format: () => "T", label: () => "UTC" },
    confirm: createConfirmController(), detail: createDetailController(),
  };
  store.useDeps({ api: ui.api, readSession: createAdminSessionReader(client) });
  store.authorized = true;
  store.session = { authenticated: true, adminRole: "admin", adminCapabilities: capabilities, email: "admin@vidora.test" };
  store.setActiveSection("vote-reader");
  store.sectionResult = { kind: "vote-reader", data: decodeVoteReaderData({ ...saved, ...data })! };
  wrapper = mount(VoteReaderPanel, { global: { plugins: [pinia], provide: { [ADMIN_UI_KEY as unknown as symbol]: ui } } });
  return store;
}

const button = (label: string) => wrapper!.findAll("button").find((item) => item.text() === label)!;

beforeEach(() => {
  bodies = [];
  refuse = false;
  vi.stubGlobal("fetch", async (_path: string, init?: RequestInit) => {
    if (init?.method === "PUT") bodies.push(JSON.parse(String(init.body)) as Record<string, unknown>);
    const body = refuse ? { error: "請選擇已啟用的對話服務。" } : { ...saved, ...bodies.at(-1) };
    return {
      ok: !refuse, status: refuse ? 400 : 200, headers: { get: () => "application/json" },
      text: async () => JSON.stringify(body), json: async () => body,
    };
  });
});

afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  vi.unstubAllGlobals();
});

describe("三份文字判讀", () => {
  it("saves the model, its tested effort and the edited prompt", async () => {
    const store = open();
    expect(button("儲存判讀設定").attributes("disabled")).toBeDefined();
    await wrapper!.get("#vote-reader-enabled").setValue(true);
    await wrapper!.get("#vote-reader-service").setValue("s2");
    await wrapper!.get("#vote-reader-model").setValue("gpt-6.2-sol");
    await wrapper!.get("#vote-reader-prompt").setValue("自己寫的規則");
    expect(store.guards.formDirty).toBe(true); // auto refresh must not overwrite it
    await wrapper!.get("form").trigger("submit");
    await flushPromises();
    expect(bodies).toEqual([{ enabled: true, service_id: "s2", model: "gpt-6.2-sol", effort: "medium", prompt: "自己寫的規則", terms: "內建詞" }]);
    expect(store.guards.formDirty).toBe(false);
    expect(store.pageNotice).toContain("判讀設定已儲存"); // reloading the section clears earlier notices
  });

  it("restores the built-in prompt, takes another model and refuses a text that is too long", async () => {
    open({ prompt: "改過的", model: "my-model", effort: "" });
    expect((wrapper!.get("#vote-reader-custom-model").element as HTMLInputElement).value).toBe("my-model");
    await wrapper!.get("#vote-reader-prompt-reset").trigger("click");
    expect((wrapper!.get("#vote-reader-prompt").element as HTMLTextAreaElement).value).toBe("內建提示詞");
    await wrapper!.get("#vote-reader-prompt").setValue("字".repeat(8001));
    expect(button("儲存判讀設定").attributes("disabled")).toBeDefined();
  });

  it("keeps what was typed when saving fails, and is read-only without the permission", async () => {
    open();
    refuse = true;
    await wrapper!.get("#vote-reader-prompt").setValue("自己寫的規則");
    await wrapper!.get("form").trigger("submit");
    await flushPromises();
    expect(wrapper!.get("[role=alert]").text()).toContain("請選擇已啟用的對話服務");
    expect((wrapper!.get("#vote-reader-prompt").element as HTMLTextAreaElement).value).toBe("自己寫的規則");
    wrapper!.unmount();
    open({ service_id: "gone" }, ["settings.read"]);
    expect(wrapper!.get("#vote-reader-prompt").attributes("disabled")).toBeDefined();
    expect(wrapper!.get("#vote-reader-service").text()).toContain("已停用或刪除");
  });
});
