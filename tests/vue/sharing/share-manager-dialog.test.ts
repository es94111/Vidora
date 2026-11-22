/**
 * ShareManagerDialog + ShareEditor DOM behaviour: S01 (single submit through
 * the real form), S02 (409/network failures keep the typed draft, comparison +
 * explicit retry — the X12 delta over legacy `renderList`), S13 (revoked cards
 * settle read-only), S14 (expiry display per selected zone + the edit guard),
 * share-URL shape/copy and X16 (password fields cleared on success/failure/
 * close; no share identifiers in storage).
 *
 * BaseDialog teleports to `body`, so lookups go through document-level helpers
 * (VTU wrappers only see the teleport anchor).
 *
 * 留待真實瀏覽器／Go E2E：真實授權矩陣、跨分享隔離（SharePage 批次）、浮水印實機
 * 呈現、剪貼簿權限矩陣、已開啟播放頁的授權回收時序。
 */
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import ShareManagerDialog from "@/features/sharing/ShareManagerDialog.vue";
import { SHARE_COPY } from "@/features/sharing/copy";
import type { ShareManagerTarget } from "@/features/sharing/shareState";
import type { ShareTargetKind } from "@/api/clients/sharing";
import type { ShareManagerItem, ShareSettingsPayload } from "@/features/sharing/types";
import { createHttpError, createNetworkError } from "@/api/errors";
import { formatTimestamp } from "@/core/time";
import { useTimezone } from "@/composables/useTimezone";
import { fakeSharingClient, folderShareItem, folderVideo, shareItem, type FakeSharingClient } from "./fixtures";

const TARGET: ShareManagerTarget = { id: "v1", name: "教材" };
const FOLDER_TARGET: ShareManagerTarget = { id: "f1", name: "教材夾" };
const EXPIRES_AT = "2026-07-01T04:00:00.000Z";
const originalClipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");

let wrappers: VueWrapper[] = [];

interface DialogProps {
  open: boolean;
  mode: ShareTargetKind;
  target: ShareManagerTarget | null;
  client: FakeSharingClient;
}

function mountDialog(props: DialogProps): VueWrapper {
  const wrapper = mount(ShareManagerDialog, { props, attachTo: document.body });
  wrappers.push(wrapper);
  return wrapper;
}

function videoDialog(client: FakeSharingClient, target: ShareManagerTarget = TARGET): VueWrapper {
  return mountDialog({ open: true, mode: "video", target, client });
}

function folderDialog(client: FakeSharingClient): VueWrapper {
  return mountDialog({ open: true, mode: "folder", target: FOLDER_TARGET, client });
}

function listResult(shares: ShareManagerItem[], overrides: { sharingEnabled?: boolean; emailAvailable?: boolean } = {}) {
  return Promise.resolve({
    shares,
    sharingEnabled: overrides.sharingEnabled ?? true,
    emailAvailable: overrides.emailAvailable ?? true,
  });
}

/* ── document-level helpers (teleport-aware) ──────────────────────────────── */

function q(selector: string): HTMLElement {
  const element = document.body.querySelector(selector);
  if (!(element instanceof HTMLElement)) throw new Error(`找不到測試元素：${selector}`);
  return element;
}

function qAll(selector: string): HTMLElement[] {
  return Array.from(document.body.querySelectorAll<HTMLElement>(selector));
}

function text(selector: string): string {
  return q(selector).textContent ?? "";
}

function bodyText(): string {
  return document.body.textContent ?? "";
}

function inputValue(selector: string): string {
  return (q(selector) as HTMLInputElement).value;
}

function buttonByText(label: string): HTMLElement {
  const button = qAll("button").find((element) => (element.textContent ?? "").trim() === label);
  if (!button) throw new Error(`找不到按鈕：${label}`);
  return button;
}

async function setValue(selector: string, value: string): Promise<void> {
  const field = q(selector) as HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement;
  field.value = value;
  field.dispatchEvent(new Event(field instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
  await flushPromises();
}

async function setChecked(element: HTMLElement, checked: boolean): Promise<void> {
  const input = element as HTMLInputElement;
  input.checked = checked;
  input.dispatchEvent(new Event("change", { bubbles: true }));
  await flushPromises();
}

async function click(element: HTMLElement): Promise<void> {
  element.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
  await flushPromises();
}

async function submitCreateForm(): Promise<void> {
  const form = (q("#shareCreateButton") as HTMLButtonElement).form;
  if (!form) throw new Error("找不到建立連結表單");
  form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  await flushPromises();
}

function openSettings(): void {
  (q(".share-general-settings") as HTMLDetailsElement).open = true;
}

beforeEach(() => {
  document.body.innerHTML = "";
  window.localStorage.clear();
  window.sessionStorage.clear();
  useTimezone().set("Asia/Taipei", false);
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  document.body.innerHTML = "";
  if (originalClipboard) Object.defineProperty(navigator, "clipboard", originalClipboard);
  else Reflect.deleteProperty(navigator, "clipboard");
});

describe("S01 through the real form (share-manager.ts:951-974)", () => {
  it("double submit creates exactly one link and shows the legacy status", async () => {
    let reads = 0;
    const client = fakeSharingClient({
      listShares: () => {
        reads += 1;
        return listResult(reads === 1 ? [] : [shareItem({ id: "s-new" })]);
      },
    });
    videoDialog(client);
    await flushPromises();

    const form = q("#shareCreateForm");
    form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })); // double click
    await flushPromises();

    expect(client.count("createShare")).toBe(1); // S01: 契約不變、不重複建立
    expect(text(".share-manager-status")).toBe(SHARE_COPY.createDone);
  });

  it("validates the create form with the legacy copy before any request", async () => {
    const client = fakeSharingClient();
    videoDialog(client);
    await flushPromises();

    await setValue("#sharePassword", "short");
    await submitCreateForm();

    expect(client.count("createShare")).toBe(0);
    expect(text(".share-manager-error")).toBe(SHARE_COPY.passwordInvalid);
  });
});

describe("X16 password fields clear on success/failure/close", () => {
  it("clears the create password after a failed submission and a close", async () => {
    const client = fakeSharingClient({
      createShare: () => Promise.reject(createNetworkError()),
    });
    const wrapper = videoDialog(client);
    await flushPromises();

    await setValue("#sharePassword", "hunter2hunter2");
    await submitCreateForm();
    // Legacy `finally` clears it whatever the outcome (:972).
    expect(inputValue("#sharePassword")).toBe("");

    await setValue("#sharePassword", "hunter2hunter2");
    await wrapper.setProps({ open: false });
    await wrapper.setProps({ open: true });
    await flushPromises();
    expect(inputValue("#sharePassword")).toBe("");
    // X16: nothing share-related ever lands in storage.
    expect(window.localStorage.length).toBe(0);
    expect(window.sessionStorage.length).toBe(0);
  });

  it("clears the settings password after save and on collapse (:448/:552-553)", async () => {
    const client = fakeSharingClient({
      listShares: () => listResult([shareItem({ id: "s1", passwordProtected: true })]),
    });
    videoDialog(client);
    await flushPromises();
    openSettings();

    await setValue(".share-settings-password-mode select", "change");
    await setValue(".share-settings-password input", "new-password-1");
    await click(q(".share-settings-actions .share-primary"));
    expect(inputValue(".share-settings-password input")).toBe("");
    expect(inputValue(".share-settings-password-mode select")).toBe("keep");

    await setValue(".share-settings-password-mode select", "change");
    await setValue(".share-settings-password input", "new-password-1");
    (q(".share-general-settings") as HTMLDetailsElement).open = false;
    q(".share-general-settings").dispatchEvent(new Event("toggle"));
    await flushPromises();
    expect(inputValue(".share-settings-password input")).toBe("");
  });
});

describe("S02 through the editor (X12 draft preservation)", () => {
  function conflictFixture(): { client: FakeSharingClient; saved: ShareSettingsPayload[] } {
    const saved: ShareSettingsPayload[] = [];
    let attempt = 0;
    let reads = 0;
    const client = fakeSharingClient({
      listShares: () => {
        reads += 1;
        return listResult(reads === 1
          ? [shareItem({ id: "s1", label: "原名稱", settingsRevision: 4 })]
          : [shareItem({ id: "s1", label: "其他視窗的名稱", settingsRevision: 9 })]);
      },
      updateSettings: (_kind, _targetId, _shareId, payload) => {
        saved.push(payload);
        attempt += 1;
        return attempt === 1
          ? Promise.reject(createHttpError(409, { error: "衝突" }))
          : Promise.resolve({
            share: shareItem({ id: "s1", label: payload.label, settingsRevision: 10 }),
            deliveries: [],
          });
      },
    });
    return { client, saved };
  }

  it("keeps the typed draft on 409, compares and retries with the refreshed base", async () => {
    const { client, saved } = conflictFixture();
    videoDialog(client);
    await flushPromises();
    openSettings();

    await setValue(".share-settings-label input", "我的草稿");
    await click(q(".share-settings-actions .share-primary"));

    // S02/X12: the draft survives the conflict (legacy renderList dropped it).
    expect(inputValue(".share-settings-label input")).toBe("我的草稿");
    expect(text(".share-manager-error")).toBe(SHARE_COPY.settingsConflict);
    expect(text(".share-settings-comparison")).toBe(SHARE_COPY.settingsChangedElsewhere("連結名稱"));
    // 明確重試: the second save uses the refreshed expected_settings_revision.
    await click(q(".share-settings-actions .share-primary"));
    expect(saved).toHaveLength(2);
    expect(saved[1]?.expected_settings_revision).toBe(9);
    expect(saved[1]?.label).toBe("我的草稿");
    expect(text(".share-manager-status")).toBe(SHARE_COPY.settingsSaved);
    // Success collapses the section like legacy renderList + focusSettings.
    expect((q(".share-general-settings") as HTMLDetailsElement).open).toBe(false);
  });

  it("offers 放棄草稿並重新載入 to re-sync a conflicted draft", async () => {
    const { client } = conflictFixture();
    videoDialog(client);
    await flushPromises();
    openSettings();
    await setValue(".share-settings-label input", "我的草稿");
    await click(q(".share-settings-actions .share-primary"));

    await click(buttonByText(SHARE_COPY.settingsResetDraft));
    expect(inputValue(".share-settings-label input")).toBe("其他視窗的名稱"); // server state on request
  });

  it("shows 未確認儲存 on network failure and never fakes success (S02)", async () => {
    const client = fakeSharingClient({
      listShares: () => listResult([shareItem({ id: "s1", settingsRevision: 4 })]),
      updateSettings: () => Promise.reject(createNetworkError()),
    });
    videoDialog(client);
    await flushPromises();
    openSettings();

    await setValue(".share-settings-label input", "我的草稿");
    await click(q(".share-settings-actions .share-primary"));

    expect(text(".share-settings-status"))
      .toBe(SHARE_COPY.settingsUnconfirmed("目前無法連線或回應逾時，請稍後重試。"));
    expect(bodyText()).not.toContain(SHARE_COPY.settingsSaved); // 不顯示假成功
    expect(inputValue(".share-settings-label input")).toBe("我的草稿");
  });
});

describe("S13 list state after revocation", () => {
  it("renders revoked links read-only with the legacy copy", async () => {
    const client = fakeSharingClient({
      listShares: () => listResult([
        shareItem({ id: "s1", status: "revoked", revokedAt: "2026-05-01T00:00:00.000Z" }),
      ]),
    });
    videoDialog(client);
    await flushPromises();

    expect(text(".share-link-status")).toBe("已取消");
    expect(bodyText()).toContain(SHARE_COPY.revokedNotice);
    expect(bodyText()).toContain(SHARE_COPY.aiInvalidNotice);
    // No revive path: the 取消分享 action is gone (help copy may still name it).
    expect(qAll("button").some((button) => (button.textContent ?? "").trim() === SHARE_COPY.revokeButton)).toBe(false);
    expect(bodyText()).toContain(SHARE_COPY.linkInactive);
  });

  it("revokes through the inline confirmation exactly once", async () => {
    const client = fakeSharingClient({
      listShares: () => listResult([shareItem({ id: "s1" })]),
    });
    videoDialog(client);
    await flushPromises();

    await click(buttonByText(SHARE_COPY.revokeButton));
    const confirm = buttonByText(SHARE_COPY.revokeConfirmButton);
    confirm.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
    confirm.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true })); // double click
    await flushPromises();

    expect(client.count("revokeShare")).toBe(1);
  });
});

describe("share URL presentation (share-manager.ts:907-949, S03)", () => {
  it("renders and copies the /s/<token>/ URL and guards malformed paths", async () => {
    let copied = "";
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText: async (dropped: string) => { copied = dropped; } },
    });
    const client = fakeSharingClient({
      listShares: () => listResult([
        shareItem({ id: "s1", path: "/s/token_ABC-123_/" }),
        shareItem({ id: "s2", path: "/broken/path" }),
      ]),
    });
    videoDialog(client);
    await flushPromises();

    const expected = `${window.location.origin}/s/token_ABC-123_/`;
    expect(inputValue(".share-url-field input")).toBe(expected);
    await click(buttonByText(SHARE_COPY.copyButton));
    expect(copied).toBe(expected);
    expect(text(".share-manager-status")).toBe(SHARE_COPY.copyDone);

    // The malformed path surfaces the legacy copy without echoing the path.
    expect(bodyText()).toContain(SHARE_COPY.linkInvalid);
  });
});

describe("sharing capabilities are fixed through the editor", () => {
  it("does not render removed options and always saves public captions and chapters without a watermark", async () => {
    const saved: ShareSettingsPayload[] = [];
    const client = fakeSharingClient({
      listShares: () => listResult([shareItem({
        id: "s1",
        settingsRevision: 4,
        watermarkEnabled: true,
        watermarkText: "舊浮水印",
        subtitlesEnabled: false,
        allowChapters: false,
      })]),
      updateSettings: (_kind, _targetId, _shareId, payload) => {
        saved.push(payload);
        return Promise.resolve({ share: shareItem({ id: "s1", settingsRevision: 5 }), deliveries: [] });
      },
    });
    videoDialog(client);
    await flushPromises();
    openSettings();

    expect(qAll(".share-settings-fields .share-check input")).toHaveLength(0);
    expect(bodyText()).not.toMatch(/視覺浮水印|允許觀看現有字幕|公開影片小節/);
    await click(q(".share-settings-actions .share-primary"));

    expect(saved[0]).toMatchObject({
      expected_settings_revision: 4,
      watermark_enabled: false,
      watermark_text: "",
      subtitles_enabled: true,
      allow_chapters: true,
    });
  });
});

describe("folder shares (S01 create/edit/撤銷 + selection serialization)", () => {
  it("shows existing links as summaries and restores the originating management button", async () => {
    const client = fakeSharingClient({
      listFolderVideos: () => Promise.resolve([folderVideo()]),
      listShares: () => listResult([
        folderShareItem({ id: "first", label: "講師協作", viewCount: 8 }),
        folderShareItem({ id: "second", label: "客戶審閱", status: "expired" }),
      ]),
    });
    folderDialog(client);
    await flushPromises();

    expect(text("#folderShareListTitle")).toBe(SHARE_COPY.folderListTitle);
    expect(qAll(".folder-share-summary")).toHaveLength(2);
    expect(text('[data-share-id="first"] .folder-share-link-meta')).toContain("2 部影片");
    expect(text('[data-share-id="first"] .folder-share-link-meta')).toContain("觀看 8 次");
    expect(text('[data-share-id="second"] .share-link-status')).toBe("已到期");
    expect(qAll(".folder-share-create, .folder-share-picker, .share-url-field")).toHaveLength(0);
    await click(q('[data-share-id="first"] .folder-share-manage-button'));

    expect(qAll(".share-link-card:not([hidden])")).toHaveLength(1);
    expect(text(".folder-share-detail h3")).toBe("講師協作");
    expect(document.activeElement).toBe(q(".folder-share-detail h3"));
    expect(qAll(".folder-share-detail > details[open]")).toEqual([q(".folder-share-selection")]);

    await click(buttonByText(SHARE_COPY.folderBackToList));
    expect(document.activeElement).toBe(q('[data-share-id="first"] .folder-share-manage-button'));
    expect(qAll(".folder-share-summary:not([hidden])")).toHaveLength(2);
  });

  it("distinguishes loading, failure, and an empty list on a successful retry", async () => {
    let reads = 0;
    const client = fakeSharingClient({
      listShares: () => ++reads === 1 ? Promise.reject(createNetworkError()) : listResult([]),
    });
    folderDialog(client);
    expect(text(".share-manager-status")).toBe(SHARE_COPY.loading);
    expect(qAll(".share-list-empty, .folder-share-create")).toHaveLength(0);

    await flushPromises();
    expect(text(".share-manager-error")).toContain("無法載入分享清單");
    expect(qAll(".share-list-empty, .folder-share-create")).toHaveLength(0);

    await click(q("#shareRefreshButton"));
    expect(document.activeElement).toBe(q("#folderShareCreateTitle"));
    await click(buttonByText(SHARE_COPY.folderCreateCancel));
    expect(text(".share-list-empty")).toBe(SHARE_COPY.listEmpty);
    expect(document.activeElement).toBe(buttonByText(SHARE_COPY.folderCreateTitle));
  });

  it("stays on the list when sharing is unavailable", async () => {
    const client = fakeSharingClient({ listShares: () => listResult([], { sharingEnabled: false }) });
    folderDialog(client);
    await flushPromises();

    expect(qAll(".folder-share-create")).toHaveLength(0);
    expect(text("#shareUnavailableTitle")).toBe(SHARE_COPY.unavailableTitle);
    expect(buttonByText(SHARE_COPY.folderCreateTitle).hasAttribute("disabled")).toBe(true);
  });

  it("creates from the empty list using the filtered selection and focuses the new link", async () => {
    let reads = 0;
    const created = folderShareItem({ id: "new-folder-link", label: "新連結" });
    const client = fakeSharingClient({
      listFolderVideos: () => Promise.resolve([
        folderVideo({ id: "v-keep", title: "甲" }),
        folderVideo({ id: "v-2", title: "乙" }),
        folderVideo({ id: "v-3", title: "乙的續集" }),
      ]),
      listShares: () => {
        reads += 1;
        return listResult(reads === 1 ? [] : [folderShareItem(), created]);
      },
      createShare: () => Promise.resolve({ share: created, deliveries: [] }),
    });
    folderDialog(client);
    await flushPromises();

    expect(q(".share-create-options").hasAttribute("open")).toBe(false);
    await setValue(".folder-share-search", "乙");
    expect(qAll(".folder-share-video")).toHaveLength(2);
    await setChecked(q(".folder-share-select-all-input"), true);
    (q("#shareCreateButton") as HTMLButtonElement).click();
    await flushPromises();

    expect(client.count("createShare")).toBe(1);
    const payload = client.lastArgs("createShare")[2] as { video_ids?: string[] };
    expect(payload.video_ids).toEqual(["v-2", "v-3"]);
    expect(qAll(".folder-share-create")).toHaveLength(0);
    expect(document.activeElement).toBe(q('[data-share-id="new-folder-link"] .folder-share-copy-button'));
  });

  it("keeps the failed creation draft until cancellation and clears its password", async () => {
    const client = fakeSharingClient({
      listFolderVideos: () => Promise.resolve([folderVideo()]),
      createShare: () => Promise.reject(createNetworkError()),
    });
    folderDialog(client);
    await flushPromises();

    await setValue("#shareLabel", "建立草稿");
    await setValue("#sharePassword", "draft-password");
    await setChecked(q(".folder-share-video input"), true);
    await submitCreateForm();

    expect(inputValue("#shareLabel")).toBe("建立草稿");
    expect(inputValue("#sharePassword")).toBe("");
    expect((q(".folder-share-video input") as HTMLInputElement).checked).toBe(true);
    expect(document.activeElement).toBe(q(".share-manager-error"));
    await click(buttonByText(SHARE_COPY.folderCreateCancel));
    await click(buttonByText(SHARE_COPY.folderCreateTitle));
    expect(inputValue("#shareLabel")).toBe("");
    expect((q(".folder-share-video input") as HTMLInputElement).checked).toBe(false);
  });

  it("reveals and selects only the copied row's URL when clipboard access fails", async () => {
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText: async () => { throw new DOMException("Clipboard denied", "NotAllowedError"); } },
    });
    const client = fakeSharingClient({
      listShares: () => listResult([folderShareItem({ id: "first" }), folderShareItem({ id: "second" })]),
    });
    folderDialog(client);
    await flushPromises();
    await click(q('[data-share-id="second"] .folder-share-copy-button'));

    const input = q('[data-share-id="second"] .share-url-field input') as HTMLInputElement;
    expect(input.readOnly).toBe(true);
    expect(input.value).toBe(`${window.location.origin}/s/token_ABC-123_/`);
    expect([input.selectionStart, input.selectionEnd]).toEqual([0, input.value.length]);
    expect(document.activeElement).toBe(input);
    expect(qAll(".share-url-field")).toHaveLength(1);
    expect(text(".share-manager-status")).toBe(SHARE_COPY.copyFailed);
  });

  it("remembers non-password editor drafts only for the open dialog", async () => {
    const client = fakeSharingClient({
      listFolderVideos: () => Promise.resolve([folderVideo({ id: "v-keep" }), folderVideo({ id: "v-2" })]),
      listShares: () => listResult([folderShareItem()]),
    });
    const wrapper = folderDialog(client);
    await flushPromises();
    await click(q(".folder-share-manage-button"));
    openSettings();
    await setValue(".share-settings-label input", "連結草稿");
    await setValue(".share-settings-password-mode select", "change");
    await setValue(".share-settings-password input", "draft-password");
    await setChecked(q('.folder-share-editor input[value="v-2"]'), true);

    await click(buttonByText(SHARE_COPY.folderBackToList));
    await click(q(".folder-share-manage-button"));
    openSettings();
    expect(inputValue(".share-settings-label input")).toBe("連結草稿");
    expect(inputValue(".share-settings-password input")).toBe("");
    expect(inputValue(".share-settings-password-mode select")).toBe("keep");
    expect((q('.folder-share-editor input[value="v-2"]') as HTMLInputElement).checked).toBe(true);

    await wrapper.setProps({ open: false });
    await wrapper.setProps({ open: true });
    await flushPromises();
    await click(q(".folder-share-manage-button"));
    expect(inputValue(".share-settings-label input")).toBe(folderShareItem().label);
    expect((q('.folder-share-editor input[value="v-2"]') as HTMLInputElement).checked).toBe(false);
  });

  it("returns to the list after confirming deletion of the managed link", async () => {
    let deleted = false;
    const client = fakeSharingClient({
      listShares: () => listResult(deleted ? [] : [folderShareItem()]),
      deleteShare: () => { deleted = true; return Promise.resolve(); },
    });
    folderDialog(client);
    await flushPromises();
    await click(q(".folder-share-manage-button"));
    (q(".share-danger-zone") as HTMLDetailsElement).open = true;
    await click(buttonByText(SHARE_COPY.deleteButton));
    expect(document.activeElement).toBe(buttonByText(SHARE_COPY.keepLink));
    expect(client.count("deleteShare")).toBe(0);
    await click(buttonByText(SHARE_COPY.deleteConfirmButton));

    expect(client.count("deleteShare")).toBe(1);
    expect(qAll(".folder-share-detail, .folder-share-create")).toHaveLength(0);
    expect(document.activeElement).toBe(q("#folderShareListTitle"));
    expect(text(".share-manager-status")).toBe(SHARE_COPY.deleteDone);
  });

  it("saves the selection with content revision and preserves missing ids", async () => {
    const client = fakeSharingClient({
      listFolderVideos: () => Promise.resolve([
        folderVideo({ id: "v-keep", title: "甲" }),
        folderVideo({ id: "v-2", title: "乙" }),
      ]),
      listShares: () => listResult([folderShareItem()], { emailAvailable: false }),
      updateSelection: () => Promise.resolve({
        share: folderShareItem({ changes: { revision: 7, added: 5, removed: 2 } }),
        deliveries: [],
      }),
    });
    folderDialog(client);
    await flushPromises();
    await click(q(".folder-share-manage-button"));

    // The editor picker keeps `v-gone` (it left the folder) and adds 乙.
    const editorPicker = qAll(".folder-share-editor .folder-share-video input");
    await setChecked(editorPicker[1] as HTMLElement, true);
    await click(buttonByText(SHARE_COPY.selectionSave));

    expect(client.lastArgs("updateSelection")[3]).toEqual({
      video_ids: ["v-keep", "v-2", "v-gone"], // folder order + preserved missing (:727-733)
      expected_revision: 6,
    });
    expect(text(".share-manager-status")).toBe(SHARE_COPY.selectionSaved(3, 1));
    expect(client.count("sendNotification")).toBe(0);
  });

  it("rejects notification sends without selections/recipients (legacy copy)", async () => {
    const client = fakeSharingClient({
      listFolderVideos: () => Promise.resolve([folderVideo()]),
      listShares: () => listResult([folderShareItem()]),
    });
    folderDialog(client);
    await flushPromises();
    await click(q(".folder-share-manage-button"));
    (q(".folder-share-changes") as HTMLDetailsElement).open = true;

    await click(buttonByText(SHARE_COPY.notifySend));
    expect(client.count("sendNotification")).toBe(0);
    expect(text(".share-manager-error")).toBe(SHARE_COPY.notifyInvalid);

    await setChecked(q('.folder-share-changes input[type="checkbox"]'), true);
    await setValue('.folder-share-changes input[type="text"]', "viewer@example.com");
    await click(buttonByText(SHARE_COPY.notifySend));
    expect(client.lastArgs("sendNotification")[3]).toEqual({
      notification: { change_ids: ["chg-1"], recipients: ["viewer@example.com"] },
    });
    expect(client.count("updateSelection")).toBe(0);
  });
});

describe("S14 expiry display + edit guard (owner × 台灣/紐約)", () => {
  it("shows the expiry in the selected display zone only", async () => {
    const client = fakeSharingClient({
      listShares: () => listResult([shareItem({ expiresAt: EXPIRES_AT })]),
    });
    const wrapper = videoDialog(client);
    await flushPromises();
    expect(bodyText()).toContain(formatTimestamp(EXPIRES_AT, { withZone: true, zone: "Asia/Taipei" }));

    wrapper.unmount();
    wrappers = [];
    useTimezone().set("UTC", false);
    videoDialog(client);
    await flushPromises();
    expect(bodyText()).toContain(formatTimestamp(EXPIRES_AT, { withZone: true, zone: "UTC" }));
    expect(bodyText()).toContain("04:00:00");
  });

  it("blocks display-zone edits while the dialog is open (編輯保護)", async () => {
    const client = fakeSharingClient();
    videoDialog(client);
    await flushPromises();

    const time = useTimezone();
    expect(time.set("UTC", false)).toBe(false);
    await flushPromises();
    expect(text(".share-manager-error")).toBe(SHARE_COPY.timezoneGuardMessage);
    expect(time.zone.value).toBe("Asia/Taipei");
  });
});
