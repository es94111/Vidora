import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import ImportDialog from "@/features/import/ImportDialog.vue";
import {
  buildPlaylistRows,
  confirmationOptionsText,
  playlistDescriptionText,
  playlistEntryMetaText,
  playlistSelectionCountText,
  youtubeImportChoices,
} from "@/features/import/playlistPreview";
import { validateLanguageSelection } from "@/features/upload/language";
import type { WorkspaceImportApi, WorkspaceLibraryClient } from "@/api/clients/workspace";
import type {
  ImportConfirmResultInfo,
  DownloadResolution,
  PlaylistPreviewInfo,
  UrlImportResultInfo,
  VideoDetailInfo,
  VideoListItem,
} from "@/api/types";
import { useLibraryStore } from "@/stores/library";
import { useToast } from "@/composables/useToast";
import { createNetworkError } from "@/api/errors";

// F07/F08: single-URL + playlist import against the legacy endpoints
// (app.ts:2739-2830). Selection is explicit — unselected entries never reach
// `selected_ids` and no job exists before 匯入所選影片 confirms (F07); broken
// playlist entries, invalid URLs and failed downloads stay understandable
// (F08) and stale previews are cancelled, never rendered late.

const VIDEO_ID = "aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa";

let pinia = createPinia();
let wrappers: VueWrapper[] = [];
let cancelledPreviews: string[] = [];
let confirmCalls: Array<{
  previewId: string;
  selectedIds: string[];
  folderId: string | null;
  downloadResolution?: DownloadResolution;
}> = [];
let refreshedWith: string[] = [];

function listItem(id: string): VideoListItem {
  return {
    id,
    title: "教材",
    translatedTitle: null,
    filename: "clip.mp4",
    folderId: "f-1",
    hasMedia: true,
    durationMs: 0,
    mediaSizeBytes: 0,
    mediaKey: "",
    lastPlayedMs: 0,
    favorite: false,
    sourceUrl: null,
    tags: [],
    currentSubtitleRevision: null,
    segmentCount: 0,
  };
}

function preview(overrides: Partial<PlaylistPreviewInfo> = {}): PlaylistPreviewInfo {
  return {
    previewId: "pv-1",
    playlistTitle: "課程播放清單",
    entries: [],
    skippedEntries: [],
    skippedCount: 0,
    totalCount: null,
    truncated: false,
    expiresAt: "2026-11-10T05:30:00Z",
    ...overrides,
  };
}

function importResult(overrides: Partial<UrlImportResultInfo> = {}): UrlImportResultInfo {
  return { ...preview(), video: null, ...overrides };
}

function mountImport(client: WorkspaceImportApi): VueWrapper {
  const wrapper = mount(ImportDialog, {
    props: {
      languageMode: "auto",
      languageIds: [],
      catalogue: null,
      maxCandidates: 4,
      initialFolderId: "f-1",
      client,
    },
    global: { plugins: [pinia], stubs: { teleport: true } },
    attachTo: document.body,
  });
  wrappers.push(wrapper);
  return wrapper;
}

function clientDouble(overrides: Partial<WorkspaceImportApi> = {}): WorkspaceImportApi {
  return {
    getSourceResolutions: async () => [1080, 720, 640],
    importUrl: async () => importResult(),
    confirmImportPreview: async (input) => {
      confirmCalls.push({
        previewId: input.previewId, selectedIds: [...input.selectedIds], folderId: input.folderId,
        downloadResolution: input.downloadResolution,
      });
      return { videos: [listItem(VIDEO_ID)], importedCount: 1, skippedCount: 0 };
    },
    cancelImportPreview: async (previewId) => {
      cancelledPreviews.push(previewId);
    },
    getLanguages: async () => ({ languages: [], maxCandidates: null }),
    ...overrides,
  };
}

function videoDetail(id: string): VideoDetailInfo {
  return {
    ...listItem(id),
    folderArchived: false,
    playerMedia: null,
    segments: [],
    translationCues: [],
    settings: { values: {}, captionFormat: null, captionMode: null, captionLanguageOverride: null, glossary: [] },
    language: { mode: null, ids: [], detected: null, detectedLabel: null, mismatch: false },
  };
}

function libraryDouble(): WorkspaceLibraryClient {
  return {
    getSession: async () => ({ authenticated: true, email: "a@b.c", displayName: null, authEnabled: true, adminRole: false }),
    getConfig: async () => ({
      searchLabel: null, webSearchAvailable: false, googleSearchAvailable: false,
      visionAvailable: false, aiAvailable: false, transcriptionAvailable: false,
      maxUploadBytes: null, uploadChunkBytes: null, version: null, buildCommit: null,
    }),
    listVideos: async () => ({ videos: [], total: 0 }),
    listFolders: async () => ({ folders: [] }),
    getVideoJob: async () => null,
    logout: async () => undefined,
    getVideo: async (id) => videoDetail(id),
    listAllVideos: async () => ({ videos: [listItem(VIDEO_ID)], total: 1 }),
    createFolder: async () => ({ id: "f-1", name: "課程", archived: false, videoCount: 0, playableCount: null, totalDurationMs: null, mediaSizeBytes: null, updatedAt: null }),
    updateFolder: async () => undefined,
    deleteFolder: async () => ({ name: "x", videoCount: 0 }),
    getFolderOrder: async () => ({ videos: [], revision: 1 }),
    putFolderOrder: async () => undefined,
    listMoveUndos: async () => [],
    undoMove: async () => undefined,
    moveVideos: async () => undefined,
    updateVideo: async (id) => videoDetail(id),
    deleteVideo: async () => undefined,
    refetchVideo: async (id) => videoDetail(id),
  };
}

beforeEach(() => {
  pinia = createPinia();
  setActivePinia(pinia);
  cancelledPreviews = [];
  confirmCalls = [];
  refreshedWith = [];
  useToast().clear();
  const library = useLibraryStore();
  library.setClient(libraryDouble());
  library.activeFolders = [{
    id: "f-1", name: "課程", archived: false, videoCount: 1,
    playableCount: 1, totalDurationMs: null, mediaSizeBytes: null, updatedAt: null,
  }];
  library.refresh = (async (preferredId?: string | null) => {
    if (preferredId) refreshedWith.push(preferredId);
  }) as typeof library.refresh;
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  document.body.innerHTML = "";
  vi.useRealTimers();
});

describe("features/import/playlistPreview — legacy selection rules", () => {
  it("detects YouTube playlist/single URLs exactly like app.ts:2508-2516", () => {
    expect(youtubeImportChoices("https://www.youtube.com/watch?v=abcdefghijk&list=PL1")).toEqual({
      playlist: true,
      single: true,
    });
    expect(youtubeImportChoices("https://youtu.be/abcdefghijk?list=PL1").single).toBe(true);
    expect(youtubeImportChoices("https://www.youtube.com/playlist?list=PL1")).toEqual({
      playlist: true,
      single: false,
    });
    expect(youtubeImportChoices("https://example.test/video")).toEqual({ playlist: false, single: false });
    expect(youtubeImportChoices("not a url")).toEqual({ playlist: false, single: false });
  });

  it("keeps the description, meta, count and confirmation copy verbatim", () => {
    const data = preview({
      entries: [
        { id: "a", title: "A", thumbnailUrl: null, durationMs: 65_000, position: 1, reason: null },
      ],
      skippedEntries: [
        { id: "b", title: "B", thumbnailUrl: null, durationMs: null, position: 2, reason: "私人影片" },
      ],
      skippedCount: 1,
      totalCount: 3,
      truncated: true,
    });
    expect(playlistDescriptionText(data)).toBe(
      "課程播放清單 · 1 部可選影片；1 個無法提供或重複的項目已略過；YouTube 回報清單內容不完整；僅能選取以下已讀取的項目；預覽有效 30 分鐘（共 3 個項目）",
    );
    const rows = buildPlaylistRows(data);
    expect(rows.map((row) => row.id)).toEqual(["a", "b"]);
    expect(playlistEntryMetaText(rows[0])).toBe("#1 · 00:01:05");
    expect(playlistEntryMetaText(rows[1])).toBe("#2 · 私人影片");
    expect(playlistSelectionCountText(1, 1)).toBe("已選 1 部影片（共 1 部可匯入影片）");
    expect(confirmationOptionsText("課程", "自動偵測")).toBe(
      "確認後才會下載所選影片。資料夾：課程；語音語言：自動偵測。可在上方調整設定。",
    );
    // Legacy validation copy (app.ts:4979-4990).
    expect(() => validateLanguageSelection({ mode: "candidates", ids: ["en"] }, 4)).toThrow("候選語言至少需要兩種。");
    expect(() => validateLanguageSelection({ mode: "fixed", ids: [] }, 4)).toThrow("指定單一語言時必須選擇一種語言。");
    expect(() => validateLanguageSelection({ mode: "candidates", ids: ["a", "b", "c", "d", "e"] }, 4)).toThrow("候選語言最多 4 種。");
  });
});

describe("features/import/ImportDialog — F07 單網址與播放清單匯入", () => {
  it.each([false, true])("YouTube 網頁下載走伺服器，AI 僅在勾選時啟用 (%s)", async (enabled) => {
    const imported = vi.fn(async () => importResult({ previewId: null, video: listItem(VIDEO_ID) }));
    const wrapper = mountImport(clientDouble({ importUrl: imported }));
    await wrapper.get("#videoUrlInput").setValue("https://youtu.be/abcdefghijk");
    expect(wrapper.get("#submitUrlImportButton").text()).toBe("選擇畫質並下載到影片庫");
    const toggle = wrapper.get<HTMLInputElement>("#processServerYouTube");
    expect(toggle.element.checked).toBe(false);
    await toggle.setValue(true);
    await wrapper.get("#videoUrlInput").setValue("https://www.youtube.com/watch?v=DTi8wZ1a1TA");
    expect(toggle.element.checked).toBe(false);
    if (enabled) await toggle.setValue(true);
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();
    expect(imported).not.toHaveBeenCalled();
    await wrapper.get('[data-resolution="720p"]').trigger("click");
    await flushPromises();
    expect(imported).toHaveBeenCalledWith(expect.objectContaining({
      url: "https://www.youtube.com/watch?v=DTi8wZ1a1TA", downloadShortEdge: 720, autoProcess: enabled,
    }));
    expect(refreshedWith).toEqual([VIDEO_ID]);
  });

  it("imports a single URL with the chosen resolution and closes on success", async () => {
    const bodies: unknown[] = [];
    const wrapper = mountImport(clientDouble({
      importUrl: async (input) => {
        bodies.push({
          url: input.url,
          folder_id: input.folderId,
          language_selection: input.languageSelection,
          import_mode: input.importMode ?? null,
          download_short_edge: input.downloadShortEdge,
          review_rounds: input.reviewRounds,
          correction_passes: input.correctionPasses,
        });
        return importResult({ previewId: null, video: listItem(VIDEO_ID) });
      },
    }));
    await flushPromises();

    expect(wrapper.get<HTMLSelectElement>("[data-testid=review-rounds]").element.value).toBe("2");
    await wrapper.get("[data-testid=review-rounds]").setValue("0");
    // 沒有指定網站預設時，校正用最高品質；選過就照使用者的。
    expect(wrapper.get<HTMLSelectElement>("[data-testid=correction-passes]").element.value).toBe("7");
    await wrapper.get("[data-testid=correction-passes]").setValue("3");
    await wrapper.get("#videoUrlInput").setValue("https://example.test/video");
    await flushPromises();
    expect(wrapper.get("#submitUrlImportButton").text()).toBe("匯入影片");

    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();
    expect(bodies).toEqual([]);
    expect(wrapper.get('[role="timer"]').text()).toBe("剩餘 300 秒");
    expect(wrapper.findAll("[data-resolution]").map((button) => button.text())).toEqual(["1080p", "720p", "640p"]);
    await wrapper.get('[data-resolution="720p"]').trigger("click");
    await flushPromises();

    expect(bodies).toEqual([{
      url: "https://example.test/video",
      folder_id: "f-1",
      language_selection: { mode: "auto", ids: [] },
      import_mode: null, // not sent for non-playlist URLs (app.ts:2763)
      download_short_edge: 720,
      review_rounds: 0,
      correction_passes: 3,
    }]);
    expect(refreshedWith).toEqual([VIDEO_ID]);
    expect(useToast().toasts.value.map((item) => item.message)).toContain("影片已加入清單，背景下載與處理已開始");
    expect(wrapper.emitted("close-request")).toBeTruthy();
  });

  it("previews a playlist and confirms ONLY the selected ids (jobs come after)", async () => {
    let importMode: string | null = null;
    const wrapper = mountImport(clientDouble({
      importUrl: async (input) => {
        importMode = input.importMode ?? null;
        return importResult({
          entries: [
            { id: "v1", title: "第一課", thumbnailUrl: null, durationMs: 60_000, position: 1, reason: null },
            { id: "v2", title: "第二課", thumbnailUrl: null, durationMs: null, position: 2, reason: null },
          ],
          skippedEntries: [
            { id: "v0", title: "失效影片", thumbnailUrl: null, durationMs: null, position: null, reason: "影片已刪除" },
          ],
          skippedCount: 1,
          totalCount: 3,
        });
      },
    }));
    await flushPromises();

    await wrapper.get("#videoUrlInput").setValue("https://www.youtube.com/playlist?list=PL1");
    await flushPromises();
    expect(wrapper.get("#submitUrlImportButton").text()).toBe("預覽播放清單");
    expect(wrapper.get("#urlImportModeChoice").attributes("hidden")).toBeDefined(); // no single-video choice

    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();
    expect(importMode).toBe("playlist");
    expect(wrapper.get("#submitUrlImportButton").attributes("hidden")).toBeDefined();
    // Unavailable entries stay visible with their reason (F08), unselectable.
    expect(wrapper.get("#playlistPreviewDescription").text()).toContain("1 個無法提供或重複的項目已略過");
    expect(wrapper.get("#playlistPreviewDescription").text()).toContain("預覽有效 30 分鐘");
    expect(wrapper.findAll(".playlist-entry")).toHaveLength(3);
    expect(wrapper.get(".playlist-entry-unavailable").text()).toContain("影片已刪除");
    expect((wrapper.get(".playlist-entry-unavailable input").element as HTMLInputElement).disabled).toBe(true);
    expect(wrapper.get("#playlistSelectionCount").text()).toBe("已選 0 部影片（共 2 部可匯入影片）");
    expect(wrapper.get("#playlistConfirmationOptions").text()).toContain("資料夾：課程；語音語言：自動偵測");
    expect(wrapper.get("#importSelectedPlaylistButton").attributes("disabled")).toBeDefined();

    // Select only v2 — v1 is never sent, so no job exists for it (F07).
    const boxes = wrapper.findAll("#playlistEntryList input");
    await boxes[1].setValue(true);
    await flushPromises();
    expect(wrapper.get("#playlistSelectionCount").text()).toBe("已選 1 部影片（共 2 部可匯入影片）");

    await wrapper.get("#importSelectedPlaylistButton").trigger("click");
    expect(confirmCalls).toEqual([]);
    await wrapper.get('[data-resolution="1080p"]').trigger("click");
    await flushPromises();

    expect(confirmCalls).toEqual([{ previewId: "pv-1", selectedIds: ["v2"], folderId: "f-1", downloadResolution: "1080p" }]);
    expect(wrapper.emitted("pending-change")?.map((entry) => entry[0])).toEqual([true, false]);
    expect(refreshedWith).toEqual([VIDEO_ID]);
    expect(useToast().toasts.value.map((item) => item.message)).toContain(
      "已加入 1 部所選影片，背景下載與處理已開始",
    );
    expect(wrapper.emitted("close-request")).toBeTruthy();
  });

  it("select-all respects the search filter and deselect clears", async () => {
    const wrapper = mountImport(clientDouble({
      importUrl: async () => importResult({
        entries: [
          { id: "v1", title: "Alpha", thumbnailUrl: null, durationMs: null, position: 1, reason: null },
          { id: "v2", title: "Beta", thumbnailUrl: null, durationMs: null, position: 2, reason: null },
        ],
      }),
    }));
    await flushPromises();
    await wrapper.get("#videoUrlInput").setValue("https://www.youtube.com/playlist?list=PL1");
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();

    await wrapper.get("#playlistSearchInput").setValue("beta");
    await flushPromises();
    expect(wrapper.findAll(".playlist-entry")).toHaveLength(1);
    await wrapper.get("#selectAllPlaylistEntriesButton").trigger("click");
    await flushPromises();
    expect(wrapper.get("#playlistSelectionCount").text()).toBe("已選 1 部影片（共 2 部可匯入影片）");

    await wrapper.get("#playlistSearchInput").setValue("nothing");
    await flushPromises();
    expect(wrapper.get("#playlistNoSearchResults").attributes("hidden")).toBeUndefined();

    await wrapper.get("#deselectAllPlaylistEntriesButton").trigger("click");
    await flushPromises();
    expect(wrapper.get("#playlistSelectionCount").text()).toBe("已選 0 部影片（共 2 部可匯入影片）");
  });

  it("取消選擇 discards with the legacy copy and cancels the server preview", async () => {
    const wrapper = mountImport(clientDouble({
      importUrl: async () => importResult(),
    }));
    await flushPromises();
    await wrapper.get("#videoUrlInput").setValue("https://www.youtube.com/playlist?list=PL1");
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();

    await wrapper.get("#cancelPlaylistPreviewButton").trigger("click");
    await flushPromises();
    expect(cancelledPreviews).toEqual(["pv-1"]);
    expect(wrapper.get("#urlImportStatus").text()).toBe("已取消播放清單匯入；尚未建立影片或背景工作。");
    expect(wrapper.find("#playlistImportPreview").exists()).toBe(false);
    expect(wrapper.get("#submitUrlImportButton").text()).toBe("預覽播放清單");
  });

  it("changing the URL discards the stale preview and cancels it", async () => {
    const wrapper = mountImport(clientDouble({
      importUrl: async () => importResult(),
    }));
    await flushPromises();
    await wrapper.get("#videoUrlInput").setValue("https://www.youtube.com/playlist?list=PL1");
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();

    await wrapper.get("#videoUrlInput").setValue("https://www.youtube.com/playlist?list=PL2");
    await flushPromises();
    expect(cancelledPreviews).toEqual(["pv-1"]);
    expect(wrapper.get("#urlImportStatus").text()).toBe("播放清單網址已變更，舊預覽已取消；請重新預覽。");
  });

  it("a stale preview answer is cancelled instead of rendered late", async () => {
    let resolvePreview!: ((value: UrlImportResultInfo) => void) | null;
    const wrapper = mountImport(clientDouble({
      importUrl: () => new Promise<UrlImportResultInfo>((resolve) => {
        resolvePreview = resolve;
      }),
    }));
    await flushPromises();
    await wrapper.get("#videoUrlInput").setValue("https://www.youtube.com/playlist?list=PL1");
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();

    // The user changes the URL while the preview is still loading.
    await wrapper.get("#videoUrlInput").setValue("https://www.youtube.com/playlist?list=PL2");
    resolvePreview?.(importResult());
    await flushPromises();
    expect(cancelledPreviews).toEqual(["pv-1"]);
    expect(wrapper.find("#playlistImportPreview").exists()).toBe(false);
  });

  it("unmount (dialog close) with a live preview cancels it (app.ts:6029-6032)", async () => {
    const wrapper = mountImport(clientDouble({
      importUrl: async () => importResult(),
    }));
    await flushPromises();
    await wrapper.get("#videoUrlInput").setValue("https://www.youtube.com/playlist?list=PL1");
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();
    wrapper.unmount();
    await flushPromises();
    expect(cancelledPreviews).toEqual(["pv-1"]);
  });

  it("never issues duplicate confirmations on double-click (J02)", async () => {
    let releaseConfirm!: ((value: ImportConfirmResultInfo) => void) | null;
    const wrapper = mountImport(clientDouble({
      importUrl: async () => importResult({ entries: [
        { id: "v1", title: "A", thumbnailUrl: null, durationMs: null, position: 1, reason: null },
      ] }),
      confirmImportPreview: (input) => {
        confirmCalls.push({ previewId: input.previewId, selectedIds: [...input.selectedIds], folderId: input.folderId });
        return new Promise<ImportConfirmResultInfo>((resolve) => {
          releaseConfirm = resolve;
        });
      },
    }));
    await flushPromises();
    await wrapper.get("#videoUrlInput").setValue("https://www.youtube.com/playlist?list=PL1");
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();
    await wrapper.get("#playlistEntryList input").setValue(true);
    await flushPromises();

    const confirm = wrapper.get("#importSelectedPlaylistButton");
    await confirm.trigger("click");
    await confirm.trigger("click");
    await wrapper.get('[data-resolution="highest"]').trigger("click");
    await flushPromises();
    expect(confirmCalls).toHaveLength(1);
    expect(confirm.text()).toBe("正在匯入所選影片…");

    releaseConfirm?.({ videos: [listItem(VIDEO_ID)], importedCount: 1, skippedCount: 0 });
    await flushPromises();
    expect(refreshedWith).toEqual([VIDEO_ID]);
  });
});

describe("download resolution countdown", () => {
  it("submits the highest listed resolution once at 300 seconds, even if a manual click is also delivered", async () => {
    vi.useFakeTimers({ toFake: ["Date", "setInterval", "clearInterval"] });
    const importUrl = vi.fn(async () => importResult({ previewId: null, video: listItem(VIDEO_ID) }));
    const wrapper = mountImport(clientDouble({ importUrl }));
    await wrapper.get("#videoUrlInput").setValue("https://example.test/video");
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();
    const manualChoice = wrapper.get('[data-resolution="720p"]');

    await vi.advanceTimersByTimeAsync(299_000);
    expect(wrapper.get('[role="timer"]').text()).toBe("剩餘 1 秒");
    expect(importUrl).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1000);
    await manualChoice.trigger("click");
    expect(importUrl).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ downloadShortEdge: 1080 }));
  });

  it("closing the picker cancels the countdown and retains the import form", async () => {
    vi.useFakeTimers({ toFake: ["Date", "setInterval", "clearInterval"] });
    const importUrl = vi.fn(async () => importResult());
    const wrapper = mountImport(clientDouble({ importUrl }));
    const input = wrapper.get<HTMLInputElement>("#videoUrlInput");
    await input.setValue("https://example.test/video");
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();
    await wrapper.get('[role="dialog"]').trigger("keydown", { key: "Escape" });
    await vi.advanceTimersByTimeAsync(305_000);
    expect(importUrl).not.toHaveBeenCalled();
    expect(input.element.value).toBe("https://example.test/video");
    expect(wrapper.find('[role="timer"]').exists()).toBe(false);
  });

  it("offers only automatic selection when the source reports no confirmed dimensions", async () => {
    const importUrl = vi.fn(async () => importResult({ previewId: null, video: listItem(VIDEO_ID) }));
    const wrapper = mountImport(clientDouble({ importUrl, getSourceResolutions: async () => [] }));
    await wrapper.get("#videoUrlInput").setValue("https://example.test/video");
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();
    const choices = wrapper.findAll("[data-resolution]");
    expect(choices.map((button) => button.text())).toEqual(["自動選擇解析度"]);
    await choices[0].trigger("click");
    expect(importUrl).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ downloadResolution: "highest" }));
  });

  it("cancels a lookup when the URL changes or the dialog closes and ignores late completions", async () => {
    const lookups: { signal?: AbortSignal; resolve: (value: number[]) => void }[] = [];
    const importUrl = vi.fn(async () => importResult());
    const wrapper = mountImport(clientDouble({
      importUrl,
      getSourceResolutions: (_url, _single, signal) => new Promise((resolve) => { lookups.push({ signal, resolve }); }),
    }));
    const input = wrapper.get("#videoUrlInput");
    const form = wrapper.get("#videoUrlForm");
    await input.setValue("https://example.test/first");
    await form.trigger("submit");
    expect(wrapper.get("#urlImportStatus").text()).toBe("正在讀取可下載的解析度…");
    await input.setValue("https://example.test/second");
    expect(lookups[0].signal?.aborted).toBe(true);
    await form.trigger("submit");
    lookups[0].resolve([1080]);
    await flushPromises();
    expect(wrapper.find('[role="timer"]').exists()).toBe(false);
    wrapper.unmount();
    expect(lookups[1].signal?.aborted).toBe(true);
    lookups[1].resolve([720]);
    await flushPromises();
    expect(importUrl).not.toHaveBeenCalled();
  });
});

describe("import response recovery", () => {
  it("refreshes the library after an already submitted import succeeds with the dialog closed", async () => {
    const refresh = vi.spyOn(useLibraryStore(), "refresh");
    let complete!: (result: UrlImportResultInfo) => void;
    const wrapper = mountImport(clientDouble({
      importUrl: () => new Promise((resolve) => { complete = resolve; }),
    }));
    await wrapper.get("#videoUrlInput").setValue("https://example.test/video");
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();
    await wrapper.get('[data-resolution="720p"]').trigger("click");
    wrapper.unmount();
    complete(importResult({ previewId: null, video: listItem(VIDEO_ID) }));
    await flushPromises();
    expect(refresh).toHaveBeenCalledExactlyOnceWith(undefined, { saveProgress: false });
    expect(useToast().toasts.value.some((item) => item.kind === "success")).toBe(true);
  });

  it("retries an uncertain playlist confirmation with the original resolution", async () => {
    const confirm = vi.fn<WorkspaceImportApi["confirmImportPreview"]>()
      .mockRejectedValueOnce(createNetworkError())
      .mockResolvedValue({ videos: [], importedCount: 1, skippedCount: 0 });
    const wrapper = mountImport(clientDouble({
      importUrl: async () => importResult({ entries: [
        { id: "v1", title: "A", thumbnailUrl: null, durationMs: null, position: 1, reason: null },
      ] }),
      confirmImportPreview: confirm,
    }));
    await wrapper.get("#videoUrlInput").setValue("https://www.youtube.com/playlist?list=PL1");
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();
    await wrapper.get("#playlistEntryList input").setValue(true);
    const submit = wrapper.get("#importSelectedPlaylistButton");
    await submit.trigger("click");
    await wrapper.get('[data-resolution="720p"]').trigger("click");
    await flushPromises();
    await submit.trigger("click");
    expect(wrapper.find('[role="timer"]').exists()).toBe(false);
    expect(confirm).toHaveBeenCalledTimes(2);
    expect(confirm.mock.calls[1]).toEqual(confirm.mock.calls[0]);
  });
});

describe("features/import/ImportDialog — F08 失效與失敗的可理解結果", () => {
  it("shows the server message and offers 重試匯入 on a failed download", async () => {
    let attempt = 0;
    const wrapper = mountImport(clientDouble({
      importUrl: async () => {
        attempt += 1;
        if (attempt === 1) throw new Error("這個網址無法下載影片。");
        return importResult({ previewId: null, video: listItem(VIDEO_ID) });
      },
    }));
    await flushPromises();
    await wrapper.get("#videoUrlInput").setValue("https://example.test/broken");
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();
    await wrapper.get('[data-resolution="1080p"]').trigger("click");
    await flushPromises();

    expect(wrapper.get("#urlImportStatus").text()).toBe("這個網址無法下載影片。");
    const submit = wrapper.get("#submitUrlImportButton");
    expect(submit.text()).toBe("重試匯入");
    expect(submit.attributes("disabled")).toBeUndefined();

    // Retrying goes through the same endpoint and can succeed.
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();
    await wrapper.get('[data-resolution="1080p"]').trigger("click");
    await flushPromises();
    expect(attempt).toBe(2);
    expect(wrapper.emitted("close-request")).toBeTruthy();
  });

  it("shows a lookup error and lets the same URL be retried", async () => {
    const getSourceResolutions = vi.fn<WorkspaceImportApi["getSourceResolutions"]>()
      .mockRejectedValueOnce(new Error("不支援的網址格式。"))
      .mockResolvedValue([720]);
    const importUrl = vi.fn(async () => importResult());
    const wrapper = mountImport(clientDouble({
      getSourceResolutions, importUrl,
    }));
    await flushPromises();
    await wrapper.get("#videoUrlInput").setValue("https://example.test/x");
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();
    expect(wrapper.get("#urlImportStatus").text()).toBe("不支援的網址格式。");
    expect(wrapper.find("#useImportFileButton").exists()).toBe(false);
    expect(wrapper.get("#submitUrlImportButton").text()).toBe("重試讀取解析度");
    expect(wrapper.find('[role="timer"]').exists()).toBe(false);
    expect(importUrl).not.toHaveBeenCalled();
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();
    expect(wrapper.get('[data-resolution="720p"]').text()).toBe("720p");
  });
});
