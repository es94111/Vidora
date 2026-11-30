/// <reference types="node" />
import { afterEach, describe, expect, it, vi } from "vitest";
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { h, nextTick } from "vue";
import { mount } from "@vue/test-utils";
import { createPinia } from "pinia";
import BaseDialog from "@/components/BaseDialog.vue";
import BaseEmpty from "@/components/BaseEmpty.vue";
import BaseError from "@/components/BaseError.vue";
import BaseLoading from "@/components/BaseLoading.vue";
import BaseToast from "@/components/BaseToast.vue";
import WorkspacePage from "@/pages/WorkspacePage.vue";
import { useLibraryStore } from "@/stores/library";
import { createHttpError } from "@/api/errors";
import type { ResponseLike } from "@/api/transport";
import { useToast } from "@/composables/useToast";

// AGENTS.md 產品決策 + 計畫 V01/X33/1.4.8: viewer-facing surfaces must never
// disclose watch-event retention, question retention or management records —
// including hidden assistive text (title / aria-label). admin UI is exempt;
// the dynamic checks below cover the shared components every page will render.

const FORBIDDEN = [
  "觀看事件",
  "管理紀錄",
  "保存 90 天",
  "90 天",
  "活動紀錄",
  "提問保存",
  "本次觀看有效至",
  "個人對話與管理提問紀錄分開保存",
];

const SRC_ROOT = [join(process.cwd(), "vue", "src"), join(process.cwd(), "frontend", "vue", "src")]
  .find((candidate) => existsSync(candidate)) ?? "";

function walkFiles(directory: string): string[] {
  const out: string[] = [];
  for (const entry of readdirSync(directory, { withFileTypes: true })) {
    const full = join(directory, entry.name);
    if (entry.isDirectory()) out.push(...walkFiles(full));
    else if (entry.name.endsWith(".ts") || entry.name.endsWith(".vue")) out.push(full);
  }
  return out;
}

// W08 addition (report-noted): the source walk exempts features/admin/** —
// AGENTS.md states the admin (管理員) UI's own management copy is *not* covered
// by the viewer-copy rule (「admin.js 的管理員介面說明…不受此規則影響」), and the
// migrated admin panels legitimately name 觀看事件/活動紀錄 for operators.
// Every viewer-facing surface keeps the full scan below (X33).
const ADMIN_SRC_ROOT = join(SRC_ROOT, "features", "admin");

function collectedText(root: ParentNode): string {
  const parts: string[] = [];
  const walk = (node: ParentNode): void => {
    for (const child of Array.from(node.childNodes)) {
      if (child.nodeType === Node.TEXT_NODE) parts.push(child.textContent ?? "");
      else if (child instanceof HTMLElement) {
        parts.push(child.getAttribute("title") ?? "");
        parts.push(child.getAttribute("aria-label") ?? "");
        walk(child);
      }
    }
  };
  walk(root);
  return parts.join("\n");
}

let mounted: Array<{ unmount(): void }> = [];

afterEach(() => {
  useToast().clear();
  for (const wrapper of mounted) wrapper.unmount();
  mounted = [];
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

describe("viewer copy dynamic check (V01)", () => {
  it("renders every shared component without forbidden disclosure text", async () => {
    useToast().show("success", "已儲存");
    useToast().show("error", "儲存失敗，請重試。");
    mounted = [
      mount(BaseDialog, {
        props: { open: true, label: "字幕設定" },
        slots: {
          default: () => [h("input", { "aria-label": "字幕語言" })],
          footer: () => [h("button", "儲存")],
        },
      }),
      mount(BaseToast),
      mount(BaseLoading, { props: { label: "載入中…" } }),
      mount(BaseEmpty, { props: { title: "目前沒有影片。", description: "" } }),
      mount(BaseError, { props: { error: createHttpError(500, {}) } }),
    ];
    await nextTick();

    const rendered = collectedText(document.body);
    for (const token of FORBIDDEN) {
      expect(rendered).not.toContain(token);
    }
  });

  it("keeps the shared source tree free of the forbidden copy (X33)", () => {
    expect(SRC_ROOT).not.toBe("");
    const offenders: string[] = [];
    for (const file of walkFiles(SRC_ROOT)) {
      if (file.startsWith(ADMIN_SRC_ROOT)) continue; // admin UI exemption (AGENTS.md)
      const content = readFileSync(file, "utf8");
      for (const token of FORBIDDEN) {
        if (content.includes(token)) offenders.push(`${file}: ${token}`);
      }
    }
    expect(offenders).toEqual([]);
  });
});

// W07 addition (report-noted): the workspace page joined the dynamic scan —
// including its open panels (folder dialog, 處理工作 entry, study view) —
// using this file's collectedText/FORBIDDEN scan method.
describe("viewer copy dynamic check — workspace page with open panels (W07)", () => {
  function jsonResponse(body: unknown): ResponseLike {
    return {
      ok: true,
      status: 200,
      headers: { get: () => "application/json" },
      text: async () => JSON.stringify(body),
      blob: async () => new Blob(),
      json: async () => body,
    };
  }

  it("renders the workspace incl. open panels without forbidden disclosure text", async () => {
    vi.stubGlobal("fetch", (input: string | URL | Request) => {
      const path = new URL(String(input), "http://localhost/workspace").pathname;
      if (path === "/api/session") {
        return Promise.resolve(jsonResponse({ authenticated: true, email: "a@b.c", auth_enabled: true }));
      }
      if (/^\/api\/videos\/[^/]+$/.test(path)) {
        return Promise.resolve(jsonResponse({
          video: {
            id: "aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa",
            title: "原文標題",
            folder_id: "f-1",
            has_media: true,
            duration_ms: 600_000,
            media_size_bytes: 2048,
            media_key: "key-a",
            last_played_ms: 0,
            favorite: true,
            tags: ["ml"],
            playback: null,
          },
        }));
      }
      return Promise.resolve(jsonResponse({ videos: [], total: 0, folders: [], undos: [], revision: 1, revision_ok: true }));
    });

    const wrapper = mount(WorkspacePage, {
      attachTo: document.body,
      global: { plugins: [createPinia()], stubs: { teleport: true } },
    });
    mounted.push(wrapper);
    const store = useLibraryStore();
    await vi.waitFor(() => expect(store.status).toBe("ready"), { timeout: 3_000 });
    store.currentVideo = {
      id: "aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa",
      title: "原文標題",
      translatedTitle: "翻譯標題",
      filename: "clip.mp4",
      folderId: "f-1",
      folderArchived: false,
      hasMedia: true,
      durationMs: 600_000,
      mediaSizeBytes: 2048,
      mediaKey: "key-a",
      lastPlayedMs: 60_000,
      favorite: true,
      sourceUrl: null,
      tags: ["ml"],
      currentSubtitleRevision: null,
      segmentCount: 1,
      playerMedia: { videoId: "aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa", mediaKey: "key-a", playback: null },
      segments: [],
      translationCues: [],
      settings: { values: {}, captionFormat: null, captionMode: null, captionLanguageOverride: null, glossary: [] },
      language: { mode: null, ids: [], detected: null, detectedLabel: null, mismatch: false },
    };
    store.activeFolders = [{
      id: "f-1", name: "課程", archived: false, videoCount: 1,
      playableCount: 1, totalDurationMs: 600_000, mediaSizeBytes: 2048, updatedAt: null,
    }];
    await nextTick();

    // Open the folder management dialog and the 處理工作 entry panel.
    const manage = wrapper.get(".folder-actions");
    await manage.trigger("click");
    await vi.waitFor(() => expect(wrapper.find("#folderDialogMeta").exists()).toBe(true));
    const folderCopy = collectedText(document.body);
    await wrapper.get(".vidora-dialog-close").trigger("click");
    await wrapper.get("#moreMenuButton").trigger("click");
    const jobsMenuButton = wrapper.get('[data-panel-id="jobs"]');
    await jobsMenuButton.trigger("click");
    await vi.waitFor(() => expect(wrapper.find('[data-testid="job-center-panel"]').exists()).toBe(true));

    const rendered = folderCopy + collectedText(document.body);
    for (const token of FORBIDDEN) {
      expect(rendered).not.toContain(token);
    }
  });
});

// W08 addition (report-noted): the add-video dialog (UploadDialog + the import
// URL/playlist panels) and the real 處理工作 panel join the dynamic scan —
// including the upload tab and the job rows' legacy copy — using this file's
// collectedText/FORBIDDEN scan method. Workspace copy stays member-facing
// (AGENTS.md only governs viewer-facing surfaces).
describe("viewer copy dynamic check — W08 upload/import/job panels (W08)", () => {
  function jsonResponse(body: unknown): ResponseLike {
    return {
      ok: true,
      status: 200,
      headers: { get: () => "application/json" },
      text: async () => JSON.stringify(body),
      blob: async () => new Blob(),
      json: async () => body,
    };
  }

  it("renders the 新增影片 dialog and job center without forbidden disclosure text", async () => {
    vi.stubGlobal("fetch", (input: string | URL | Request) => {
      const path = new URL(String(input), "http://localhost/workspace").pathname;
      if (path === "/api/session") {
        return Promise.resolve(jsonResponse({ authenticated: true, email: "a@b.c", auth_enabled: true }));
      }
      return Promise.resolve(jsonResponse({ videos: [], total: 0, folders: [], undos: [], jobs: [], revision: 1, revision_ok: true }));
    });

    const wrapper = mount(WorkspacePage, {
      attachTo: document.body,
      global: { plugins: [createPinia()], stubs: { teleport: true } },
    });
    mounted.push(wrapper);
    await vi.waitFor(() => expect(wrapper.find("#newVideoButton").exists()).toBe(true));

    // Open the shared 新增影片 dialog (URL tab + language settings + import).
    await wrapper.get("#newVideoButton").trigger("click");
    await vi.waitFor(() => expect(wrapper.find("#videoUrlInput").exists()).toBe(true));

    // Switch to the upload tab (dropzone, limit note, submit copy).
    await wrapper.get("#fileUploadTab").trigger("click");
    await nextTick();
    expect(wrapper.find("#chooseUploadFileButton").exists()).toBe(true);
    const uploadCopy = collectedText(document.body);
    await wrapper.get(".vidora-dialog-close").trigger("click");

    // And the 處理工作 panel (list/note/empty copy).
    await wrapper.get("#workspaceEmptyMoreButton").trigger("click");
    const jobsMenuButton = wrapper.get('[data-panel-id="jobs"]');
    await jobsMenuButton.trigger("click");
    await vi.waitFor(() => expect(wrapper.find('[data-testid="job-center-panel"]').exists()).toBe(true));

    const rendered = uploadCopy + collectedText(document.body);
    for (const token of FORBIDDEN) {
      expect(rendered).not.toContain(token);
    }
  });
});
