import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { mount, flushPromises, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import type { ResponseLike } from "@/api/transport";
import BackupsPanel from "@/features/admin/components/panels/BackupsPanel.vue";
import { createAdminApi, createAdminSessionReader } from "@/features/admin/api";
import { createAdminClient } from "@/api/clients/admin";
import { createConfirmController, createDetailController, ADMIN_UI_KEY, type AdminUiBundle } from "@/features/admin/ui";
import { useAdminStore } from "@/stores/admin";
import type { AdminBackupRow, AdminListPayload } from "@/features/admin/types";

let wrappers: VueWrapper[] = [];
let fetchCalls: string[] = [];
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

function mountBackups(options: { confirmResult?: boolean } = {}): { wrapper: VueWrapper; ui: AdminUiBundle } {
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
  vi.spyOn(ui.confirm, "confirm").mockImplementation(() => Promise.resolve(options.confirmResult ?? true));
  store.useDeps({ api: ui.api, readSession: createAdminSessionReader(client) });
  store.authorized = true;
  store.session = { authenticated: true, adminRole: "admin", adminCapabilities: ["backups.read", "backups.write"], email: "admin@vidora.test" };
  store.setActiveSection("backups");
  const backup: AdminBackupRow = {
    id: "backup-1", createdAt: 1, status: "complete", sizeBytes: 128, sha256: "abc", error: null,
    finishedAt: 2, storageMode: "local",
  };
  const data: AdminListPayload<AdminBackupRow> = { items: [backup], total: 1, limit: 25, offset: 0 };
  store.sectionResult = { kind: "backups", data };
  const wrapper = mount(BackupsPanel, {
    global: {
      plugins: [pinia],
      provide: { [ADMIN_UI_KEY as unknown as symbol]: ui },
    },
    attachTo: document.body,
  });
  wrappers.push(wrapper);
  return { wrapper, ui };
}

function dialog(selector: string): HTMLElement | null {
  return document.querySelector<HTMLElement>(selector);
}

function clickButton(label: string): void {
  const target = Array.from(document.querySelectorAll<HTMLButtonElement>("button"))
    .find((button) => button.textContent === label);
  target?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
}

function panelVm(wrapper: VueWrapper): InstanceType<typeof BackupsPanel> {
  return wrapper.vm as InstanceType<typeof BackupsPanel>;
}

beforeEach(() => {
  fetchCalls = [];
  routes = {
    "/api/admin/backups": jsonResponse(200, {
      items: [{ id: "backup-1", created_at: 1, status: "complete", size_bytes: 128, sha256: "abc", finished_at: 2, storage_mode: "local" }],
      total: 1, limit: 25, offset: 0,
    }),
    "/api/admin/backups/settings": jsonResponse(200, {
      enabled: false, daily_utc: "03:00", retain_count: 7, max_archive_bytes: 1073741824,
      storage_mode: "local", restore_guidance: "guidance", consistency: "consistent", media_notice: "media",
    }),
  };
  vi.stubGlobal("fetch", (input: string | URL | Request) => {
    const url = String(input);
    fetchCalls.push(url);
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

describe("backup editor discard guard", () => {
  it("keeps changed backup settings when the user declines to discard them", async () => {
    const { wrapper, ui } = mountBackups({ confirmResult: false });
    clickButton("備份設定");
    await flushPromises();
    const retain = dialog("#backup-retain") as HTMLInputElement;
    expect(retain).toBeTruthy();
    retain.value = "9";
    retain.dispatchEvent(new Event("input"));

    expect(await panelVm(wrapper).discardGuard()).toBe(false);
    expect(ui.confirm.confirm).toHaveBeenCalledWith(
      "放棄尚未儲存的變更？",
      "關閉後將捨棄目前輸入的備份設定、已選取的檔案或還原確認。",
      "放棄變更",
    );
    expect((dialog("#backup-retain") as HTMLInputElement).value).toBe("9");
  });

  it("keeps the selected backup file when the user declines to discard it", async () => {
    mountBackups({ confirmResult: false });
    clickButton("上傳備份");
    await flushPromises();
    const input = dialog("#backup-file") as HTMLInputElement;
    const file = new File(["archive"], "restore.vdb", { type: "application/octet-stream" });
    Object.defineProperty(input, "files", { configurable: true, value: [file] });
    input.dispatchEvent(new Event("change"));

    expect(input.files?.[0]?.name).toBe("restore.vdb");
    clickButton("取消");
    await flushPromises();
    expect(dialog("#backup-file")).toBeTruthy();
    expect(input.files?.[0]?.name).toBe("restore.vdb");
    const form = input.closest("form");
    expect(form).toBeTruthy();
    form?.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    await flushPromises();
    expect(fetchCalls).toContain("/api/admin/backups/upload");
  });

  it("keeps the restore phrase and acknowledgement when the user declines to discard them", async () => {
    const { ui } = mountBackups({ confirmResult: false });
    await flushPromises();
    clickButton("還原");
    await flushPromises();
    const phrase = dialog("#restore-confirm") as HTMLInputElement;
    const acknowledgement = Array.from(document.querySelectorAll<HTMLInputElement>("input[type=checkbox]"))
      .find((input) => input.closest("label")?.textContent?.includes("我了解資料庫"));
    expect(phrase).toBeTruthy();
    expect(acknowledgement).toBeTruthy();
    phrase.value = "RESTORE";
    phrase.dispatchEvent(new Event("input", { bubbles: true }));
    if (acknowledgement) {
      acknowledgement.checked = true;
      acknowledgement.dispatchEvent(new Event("change", { bubbles: true }));
    }

    clickButton("取消");
    await flushPromises();
    expect((dialog("#restore-confirm") as HTMLInputElement).value).toBe("RESTORE");
    expect(acknowledgement?.checked).toBe(true);
    const form = phrase.closest("form");
    expect(form).toBeTruthy();
    form?.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    await flushPromises();
    expect(ui.confirm.confirm).toHaveBeenCalledTimes(2);
    expect(fetchCalls).not.toContain("/api/admin/backups/backup-1/restore");
  });
});
