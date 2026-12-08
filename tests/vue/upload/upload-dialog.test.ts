import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import UploadDialog from "@/features/upload/UploadDialog.vue";
import UploadProgress from "@/features/upload/UploadProgress.vue";
import WorkspaceShell from "@/features/workspace/WorkspaceShell.vue";
import { CHUNK_CANCELLED_MESSAGE, type ChunkSender } from "@/features/upload/chunkSender";
import type { UploadApiClient, UploadTask } from "@/features/upload/service";
import { useUploadStore } from "@/stores/upload";
import { useLibraryStore } from "@/stores/library";
import { useSessionStore } from "@/stores/session";
import { useToast } from "@/composables/useToast";
import type { WorkspaceImportApi, WorkspaceLibraryClient } from "@/api/clients/workspace";
import type {
  LanguageCatalogueInfo,
  UploadInfo,
  VideoDetailInfo,
  VideoListItem,
} from "@/api/types";
import { EMPTY_FILE_MESSAGE, UNSUPPORTED_TYPE_HINT } from "@/features/upload/fileValidation";
import { installMediaStubEnv, type MediaStubEnv } from "../player/helpers";

// F04/F06 wiring: the dialog is a viewport onto the app-level upload service —
// closing or unmounting it never touches a transfer (§5.1); the submit gates
// and prompts keep the legacy copy while the server stays authoritative (F06).

const VIDEO_ID = "aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa";

let pinia = createPinia();
let media: MediaStubEnv | null = null;
let wrappers: VueWrapper[] = [];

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

function detail(id: string, overrides: Partial<VideoDetailInfo> = {}): VideoDetailInfo {
  return {
    ...listItem(id),
    ...overrides,
    folderArchived: false,
    playerMedia: null,
    segments: overrides.segments ?? [],
    translationCues: overrides.translationCues ?? [],
    settings: overrides.settings ?? {
      values: {}, captionFormat: null, captionMode: null, captionLanguageOverride: null, glossary: [],
    },
    language: overrides.language ?? {
      mode: null, ids: [], detected: null, detectedLabel: null, mismatch: false,
    },
  };
}

function importDouble(overrides: Partial<WorkspaceImportApi> = {}): WorkspaceImportApi {
  return {
    getSourceResolutions: async () => [],
    importUrl: async () => ({
      previewId: null,
      playlistTitle: null,
      entries: [],
      skippedEntries: [],
      skippedCount: 0,
      totalCount: null,
      truncated: false,
      expiresAt: null,
      video: null,
    }),
    confirmImportPreview: async () => ({ videos: [], importedCount: null, skippedCount: null }),
    cancelImportPreview: async () => undefined,
    getLanguages: async (): Promise<LanguageCatalogueInfo> => ({
      languages: [
        { id: "en", code: "en", label: "英文" },
        { id: "zh", code: "zh", label: "中文" },
        { id: "ja", code: "ja", label: "日文" },
      ],
      maxCandidates: 4,
    }),
    ...overrides,
  };
}

interface UploadDoubleOptions {
  chunk?: ChunkSender;
  complete?: UploadApiClient["completeUpload"];
}

function uploadDouble(options: UploadDoubleOptions = {}): UploadApiClient {
  return {
    createVideo: async () => detail(VIDEO_ID, { mediaKey: "" }),
    createUpload: async (_videoId, params): Promise<UploadInfo> => ({
      uploadId: "up-1",
      offset: 0,
      chunkSize: 4,
      size: params.size,
    }),
    getUpload: async (): Promise<UploadInfo> => ({ uploadId: "up-1", offset: 4, chunkSize: 4, size: 8 }),
    cancelUpload: async () => undefined,
    completeUpload: options.complete ?? (async () => ({
      video: detail(VIDEO_ID, { mediaKey: "key-1" }),
      job: null,
    })),
    getVideo: async () => detail(VIDEO_ID, { mediaKey: "key-1" }),
    getVideoJob: async () => null,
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
    getVideo: async (id) => detail(id, { mediaKey: "key-1" }),
    listAllVideos: async () => ({ videos: [listItem(VIDEO_ID)], total: 1 }),
    createFolder: async () => ({ id: "f-1", name: "x", archived: false, videoCount: 0, playableCount: null, totalDurationMs: null, mediaSizeBytes: null, updatedAt: null }),
    updateFolder: async () => undefined,
    deleteFolder: async () => ({ name: "x", videoCount: 0 }),
    getFolderOrder: async () => ({ videos: [], revision: 1 }),
    putFolderOrder: async () => undefined,
    listMoveUndos: async () => [],
    undoMove: async () => undefined,
    moveVideos: async () => undefined,
    updateVideo: async (id) => detail(id),
    deleteVideo: async () => undefined,
    refetchVideo: async (id) => detail(id),
  };
}

async function until(check: () => boolean, steps = 500): Promise<void> {
  for (let i = 0; i < steps && !check(); i += 1) await Promise.resolve();
  if (!check()) throw new Error("condition was not met");
}

function pickFile(wrapper: VueWrapper, file: File): void {
  const input = wrapper.get("#videoFileInput").element as HTMLInputElement;
  Object.defineProperty(input, "files", { value: [file], configurable: true });
  input.dispatchEvent(new Event("change"));
}

function fileOf(size: number, name = "lesson.mp4", type = "video/mp4"): File {
  return new File([new Uint8Array(size)], name, { type, lastModified: 1 });
}

function mountDialog(options: UploadDoubleOptions = {}): { wrapper: VueWrapper; tasks: UploadTask[]; cancelled: string[] } {
  const upload = useUploadStore();
  const cancelled: string[] = [];
  const client = uploadDouble(options);
  upload.setDeps({
    client: {
      ...client,
      cancelUpload: async (videoId, uploadId) => {
        cancelled.push(`${videoId}/${uploadId}`);
      },
    },
    sendChunk: options.chunk ?? (async () => ({ uploadId: "up-1", offset: 8, chunkSize: 4, size: 8 })),
    sleep: async () => undefined,
    captureLibraryRefresh: () => async () => undefined,
    onNotify: () => undefined,
  });
  const wrapper = mount(UploadDialog, {
    props: { open: true, tab: "file", client: importDouble() },
    global: { plugins: [pinia], stubs: { teleport: true } },
    attachTo: document.body,
  });
  wrappers.push(wrapper);
  return { wrapper, tasks: upload.tasks, cancelled };
}

beforeEach(() => {
  pinia = createPinia();
  setActivePinia(pinia);
  useToast().clear();
  useLibraryStore().setClient(libraryDouble());
  useSessionStore().capabilities = {
    searchLabel: null,
    webSearchAvailable: false,
    googleSearchAvailable: false,
    visionAvailable: false,
    aiAvailable: false,
    transcriptionAvailable: false,
    maxUploadBytes: null,
    uploadChunkBytes: null,
    version: null,
    buildCommit: null,
  };
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  media?.restore();
  media = null;
  document.body.innerHTML = "";
});

describe("features/upload/UploadDialog — legacy dialog copy and gates (F06)", () => {
  it("keeps the deep-linked folder selected when folder options arrive", async () => {
    const library = useLibraryStore();
    library.status = "loading";
    library.currentFolderId = "f-2";
    const { wrapper } = mountDialog();
    expect(wrapper.get("#submitUrlImportButton").attributes("disabled")).toBeDefined();

    const first = await libraryDouble().createFolder("first");
    library.activeFolders = [first, { ...first, id: "f-2", name: "目前資料夾" }];
    await flushPromises();
    expect((wrapper.get("#uploadFolderSelect").element as HTMLSelectElement).value).toBe("f-2");
    expect((wrapper.get("#urlImportFolderSelect").element as HTMLSelectElement).value).toBe("f-2");
    expect(wrapper.get("#submitUrlImportButton").attributes("disabled")).toBeUndefined();
  });

  it("renders the legacy add-video dialog chrome verbatim", async () => {
    const { wrapper } = mountDialog();
    await flushPromises();
    expect(wrapper.get("#urlImportTab").text()).toBe("影片網址");
    expect(wrapper.get("#fileUploadTab").text()).toBe("上傳檔案");
    expect(wrapper.get("#selectedFileName").text()).toBe("MP4、MOV、WebM 等格式");
    expect(wrapper.get(".upload-limit-note").text()).toContain("檔案上限 2 GB，影片長度不設上限。");
    expect(wrapper.get("#uploadVideoButton").text().trim()).toBe("上傳並開始處理");
    expect(wrapper.get("#cancelUrlImportButton").text()).toBe("取消");
  });

  it("prompts for empty, oversized and foreign-type files (server stays final)", async () => {
    const session = useSessionStore();
    session.capabilities = { ...session.capabilities!, maxUploadBytes: 1000 };
    const { wrapper } = mountDialog();
    await flushPromises();

    pickFile(wrapper, fileOf(0));
    await flushPromises();
    expect(wrapper.get("#uploadStatus").text()).toBe(EMPTY_FILE_MESSAGE);
    expect(wrapper.get("#uploadVideoButton").attributes("disabled")).toBeDefined();

    pickFile(wrapper, fileOf(2000));
    await flushPromises();
    expect(wrapper.get("#uploadStatus").text()).toBe("檔案超過上傳上限（0 GB），請選擇較小的影片。");
    expect(wrapper.get("#uploadVideoButton").attributes("disabled")).toBeDefined();

    // Hint only — submission stays possible, the server validates (F06).
    pickFile(wrapper, new File([new Uint8Array(4)], "notes.txt", { type: "text/plain" }));
    await flushPromises();
    expect(wrapper.get("#uploadStatus").text()).toBe(UNSUPPORTED_TYPE_HINT);
    expect(wrapper.get("#uploadVideoButton").attributes("disabled")).toBeUndefined();
  });

  it("blocks submit on an invalid language choice before anything is created", async () => {
    const session = useSessionStore();
    session.capabilities = { ...session.capabilities!, aiAvailable: true, transcriptionAvailable: true };
    const { wrapper, tasks } = mountDialog();
    await flushPromises();
    // Candidates with a single language fail the legacy validation.
    await wrapper.get("#importLanguageMode").setValue("candidates");
    await wrapper.get("#addImportLanguageCandidateButton").trigger("click");
    pickFile(wrapper, fileOf(8));
    await flushPromises();
    await wrapper.get("#fileUploadForm").trigger("submit");
    await flushPromises();

    expect(tasks).toHaveLength(0);
    expect(useToast().toasts.value.map((item) => item.message)).toContain("候選語言至少需要兩種。");
  });

  it.each(["mp3", "m4a", "wav"])("requests the full pipeline for %s with the selected language", async (extension) => {
    const session = useSessionStore();
    session.capabilities = { ...session.capabilities!, aiAvailable: true, transcriptionAvailable: true };
    const queries: URLSearchParams[] = [];
    const { wrapper, tasks } = mountDialog({
      complete: async (_videoId, _uploadId, query) => {
        queries.push(new URLSearchParams(query));
        return { video: detail(VIDEO_ID, { mediaKey: "audio-key" }), job: null };
      },
    });
    await flushPromises();
    await wrapper.get("#importLanguageMode").setValue("fixed");
    await wrapper.get("#transcriptionLanguageSelect").setValue("ja");
    pickFile(wrapper, fileOf(8, `recording.${extension}`, "application/octet-stream"));
    await flushPromises();
    await wrapper.get("#fileUploadForm").trigger("submit");
    await until(() => tasks[0]?.phase === "done");

    expect(queries).toHaveLength(1);
    expect(queries[0].get("auto_process")).toBe("1");
    expect(JSON.parse(queries[0].get("language_selection") ?? "null")).toEqual({ mode: "fixed", ids: ["ja"] });
  });
});

describe("features/upload/UploadDialog + UploadProgress — F04 transfer lifetime", () => {
  it("keeps transferring after the dialog closes and only 取消上傳 aborts", async () => {
    let releaseChunk!: ((offset: number) => void) | null;
    const chunk: ChunkSender = (_path, _blob, onProgress, signal) =>
      new Promise((resolve, reject) => {
        onProgress(4);
        releaseChunk = (offset) => resolve({ uploadId: "up-1", offset, chunkSize: 4, size: 8 });
        signal?.addEventListener("abort", () => {
          reject({ kind: "cancelled", message: CHUNK_CANCELLED_MESSAGE });
        });
      });
    const { wrapper, tasks } = mountDialog({ chunk });
    await flushPromises();
    pickFile(wrapper, fileOf(8));
    await flushPromises();
    await wrapper.get("#fileUploadForm").trigger("submit");
    await until(() => tasks.length === 1 && tasks[0].phase === "uploading");

    // Closing the dialog is NOT cancelling (§5.1) — the transfer continues.
    await wrapper.setProps({ open: false });
    await flushPromises();
    expect(tasks[0].phase).toBe("uploading");

    releaseChunk?.(8);
    await until(() => tasks[0].phase === "done");
    expect(tasks[0].progressPercent).toBe(100);
  });

  it("survives dialog unmount mid-transfer (app-level service)", async () => {
    let releaseChunk!: (() => void) | null;
    const chunk: ChunkSender = () =>
      new Promise((resolve) => {
        releaseChunk = () => resolve({ uploadId: "up-1", offset: 8, chunkSize: 4, size: 8 });
      });
    const { wrapper, tasks } = mountDialog({ chunk });
    await flushPromises();
    pickFile(wrapper, fileOf(8));
    await flushPromises();
    await wrapper.get("#fileUploadForm").trigger("submit");
    await until(() => tasks.length === 1);

    wrapper.unmount(); // F04: unmount ≠ cancel
    await flushPromises();
    releaseChunk?.();
    await until(() => tasks[0].phase === "done");
  });

  it("lists the queue and 取消上傳 aborts + DELETEs the server session", async () => {
    const chunk: ChunkSender = (_path, _blob, _onProgress, signal) =>
      new Promise<UploadInfo>((_resolve, reject) => {
        signal?.addEventListener("abort", () => {
          reject({ kind: "cancelled", message: CHUNK_CANCELLED_MESSAGE });
        });
      });
    const { wrapper, tasks, cancelled } = mountDialog({ chunk });
    await flushPromises();
    pickFile(wrapper, fileOf(8));
    await flushPromises();
    await wrapper.get("#fileUploadForm").trigger("submit");
    await until(() => tasks.length === 1 && tasks[0].phase === "uploading");

    const progress = mount(UploadProgress, {
      global: { plugins: [pinia] },
      attachTo: document.body,
    });
    wrappers.push(progress);
    await flushPromises();
    expect(progress.get('[data-testid="upload-progress"]').text()).toContain("lesson.mp4");
    expect(progress.get(".upload-progress-note").text()).toBe("關閉新增影片視窗不會中斷上傳。");

    await progress.get(`[data-testid="cancel-upload-${tasks[0].id}"]`).trigger("click");
    await until(() => tasks[0].phase === "cancelled");
    expect(cancelled).toEqual([`${VIDEO_ID}/up-1`]);
  });
});

describe("features/workspace/WorkspaceShell — W08 entry wiring", () => {
  it("opens the 新增影片 dialog from every legacy entry", async () => {
    media = installMediaStubEnv();
    const store = useLibraryStore();
    const wrapper = mount(WorkspaceShell, {
      global: { plugins: [pinia], stubs: { teleport: true } },
      attachTo: document.body,
    });
    wrappers.push(wrapper);
    await flushPromises();
    void store;

    // Entries are live buttons now (the W07 disabled placeholder is gone).
    const newVideo = wrapper.get("#newVideoButton");
    expect(newVideo.attributes("disabled")).toBeUndefined();
    expect(wrapper.find("#videoUrlInput").exists()).toBe(false);

    await newVideo.trigger("click");
    await flushPromises();
    expect(wrapper.find("#videoUrlInput").exists()).toBe(true);

    await wrapper.get("#cancelUrlImportButton").trigger("click");
    await flushPromises();
    expect(wrapper.find("#videoUrlInput").exists()).toBe(false);

    await wrapper.findAll(".empty-actions-row button")[1].trigger("click");
    await flushPromises();
    expect(wrapper.find("#videoUrlInput").exists()).toBe(true);
  });
});
