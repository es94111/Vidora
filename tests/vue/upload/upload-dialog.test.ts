import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { DOMWrapper, flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import { createHttpError } from "@/api/errors";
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

function pickFile(wrapper: VueWrapper | DOMWrapper<Element>, file: File): void {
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
  vi.unstubAllGlobals();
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
    expect(queries[0].get("correction_passes")).toBe("7");
    expect(JSON.parse(queries[0].get("language_selection") ?? "null")).toEqual({ mode: "fixed", ids: ["ja"] });
  });
});

describe("features/upload/UploadDialog — 處理設定", () => {
  function enableAi(correctionPasses: number | null = null): void {
    const session = useSessionStore();
    session.capabilities = { ...session.capabilities!, aiAvailable: true, transcriptionAvailable: true, correctionPasses };
  }
  const passes = (wrapper: VueWrapper | DOMWrapper<Element>): HTMLSelectElement =>
    wrapper.get<HTMLSelectElement>("#fileUploadForm [data-testid=correction-passes]").element;

  it("本機查詢只傳影片 ID，選取畫質後等待確認上傳，預設不呼叫 AI", async () => {
    enableAi();
    const request = vi.fn()
      .mockResolvedValueOnce(Response.json({ resolutions: [360, 1080, 360] }))
      .mockResolvedValueOnce(new Response(new Uint8Array(8), { headers: {
        "Content-Type": "video/mp4", "Content-Length": "8", "X-Vidora-Filename": "lesson.mp4",
      } }));
    vi.stubGlobal("fetch", request);
    const upload = useUploadStore();
    const complete = vi.fn(async () => ({ video: detail(VIDEO_ID), job: null }));
    upload.setDeps({
      client: uploadDouble({ complete }),
      sendChunk: async () => ({ uploadId: "up-1", offset: 8, chunkSize: 4, size: 8 }),
      sleep: async () => undefined,
      captureLibraryRefresh: () => async () => undefined,
      onNotify: () => undefined,
    });
    const dialog = mount(UploadDialog, {
      props: { open: true, client: importDouble() }, global: { plugins: [pinia] }, attachTo: document.body,
    });
    wrappers.push(dialog);
    const page = new DOMWrapper(document.body);
    await flushPromises();
    await page.get("#videoUrlInput").setValue("https://youtu.be/abcdefghijk?si=private");
    expect(request).not.toHaveBeenCalled();
    await page.get("#localYouTubeButton").trigger("click");
    await flushPromises();
    expect(request).toHaveBeenCalledWith("http://127.0.0.1:17643/v1/resolutions",
      expect.objectContaining({ credentials: "omit", redirect: "error" }));
    expect(JSON.parse(request.mock.calls[0][1].body).url).toBe("https://www.youtube.com/watch?v=abcdefghijk");
    expect(page.find('[role="timer"]').exists()).toBe(false);
    expect(page.findAll("[data-resolution]").map(button => button.text())).toEqual(["1080p", "360p"]);
    await page.get('[data-resolution="1080p"]').trigger("click");
    await flushPromises();
    expect(JSON.parse(request.mock.calls[1][1].body).edge).toBe(1080);
    expect(page.get("#selectedFileName").text()).toContain("lesson.mp4");
    expect(page.get("#uploadVideoButton").text()).toBe("只上傳影片");
    expect(upload.tasks).toHaveLength(0);
    await page.get("#fileUploadForm").trigger("submit");
    await until(() => upload.tasks[0]?.phase === "done");
    expect(upload.tasks[0]?.autoProcess).toBe(false);
    expect(complete).toHaveBeenCalledOnce();
    expect(request).toHaveBeenCalledTimes(2);
  });

  it.each(["", VIDEO_ID])("YouTube 要求驗證時只在新增影片提供檔案上傳，保留設定且不自動處理 (目標 %s)", async (targetVideoId) => {
    enableAi();
    const first = await libraryDouble().createFolder("first");
    useLibraryStore().activeFolders = [first, { ...first, id: "f-2", name: "課程" }];
    const dialog = mount(UploadDialog, {
      props: { open: true, targetVideoId, client: importDouble({
        getSourceResolutions: async () => {
          throw createHttpError(422, { error: "YouTube 要求人機驗證。", code: "youtube_verification_required" });
        },
      }) },
      global: { plugins: [pinia] },
      attachTo: document.body,
    });
    wrappers.push(dialog);
    const wrapper = new DOMWrapper(document.body);
    await flushPromises();
    const url = "https://youtu.be/abcdefghijk";
    await wrapper.get("#videoUrlInput").setValue(url);
    await wrapper.get("#urlImportFolderSelect").setValue("f-2");
    await wrapper.get("#processServerYouTube").setValue(true);
    await wrapper.get("#importLanguageMode").setValue("fixed");
    await wrapper.get("#transcriptionLanguageSelect").setValue("ja");
    await wrapper.get("#videoUrlForm [data-testid=correction-passes]").setValue("0");
    await wrapper.get("#videoUrlForm [data-testid=review-rounds]").setValue("1");
    await wrapper.get("#videoUrlForm").trigger("submit");
    await flushPromises();
    expect(wrapper.get("#urlImportStatus").text()).toContain("YouTube");
    expect(wrapper.find('[role="timer"]').exists()).toBe(false);
    if (targetVideoId) {
      expect(wrapper.find("#useImportFileButton").exists()).toBe(false);
      expect(wrapper.get("#submitUrlImportButton").text()).toBe("重試讀取解析度");
      return;
    }
    await wrapper.get("#useImportFileButton").trigger("click");
    expect(wrapper.get("#fileUploadTab").attributes("aria-selected")).toBe("true");
    expect(wrapper.get<HTMLSelectElement>("#uploadFolderSelect").element.value).toBe("f-2");
    expect(wrapper.get<HTMLSelectElement>("#fileUploadForm #transcriptionLanguageSelect").element.value).toBe("ja");
    expect(passes(wrapper).value).toBe("0");
    expect(wrapper.get<HTMLSelectElement>("#fileUploadForm [data-testid=review-rounds]").element.value).toBe("1");
    pickFile(wrapper, fileOf(8));
    await flushPromises();
    expect(useUploadStore().tasks).toHaveLength(0);
    await wrapper.get("#urlImportTab").trigger("click");
    expect(wrapper.get<HTMLInputElement>("#videoUrlInput").element.value).toBe(url);
    await wrapper.get("#videoUrlInput").setValue("https://example.org/lesson.mp4");
    expect(wrapper.find("#useImportFileButton").exists()).toBe(false);
    expect(wrapper.get("#urlImportStatus").text()).toBe("");
  });

  it("校正輪數跟著網站設定，即使設定比對話框晚讀到；選過就不再跟著變", async () => {
    enableAi();
    const { wrapper } = mountDialog();
    await flushPromises();
    expect(passes(wrapper).value).toBe("7");

    enableAi(3);
    await flushPromises();
    expect(passes(wrapper).value).toBe("3");

    await wrapper.get("#fileUploadForm [data-testid=correction-passes]").setValue("0");
    enableAi(5);
    await flushPromises();
    expect(passes(wrapper).value).toBe("0");
  });

  it("網站設定的輪數不在四個選項裡時也選得到", async () => {
    enableAi(2);
    const { wrapper } = mountDialog();
    await flushPromises();
    expect(passes(wrapper).value).toBe("2");
    expect(passes(wrapper).selectedOptions[0].textContent).toBe("2 輪（網站預設）");
  });

  it("沒有 AI 服務時不顯示用不到的設定，並說明只會儲存影片", async () => {
    const { wrapper } = mountDialog();
    await flushPromises();
    expect(wrapper.find(".processing-settings").exists()).toBe(false);
    expect(wrapper.get(".upload-limit-note").text()).toContain("上傳後只會儲存影片");
  });

  it("切換分頁時沿用同一份語言選擇，畫面上只有一個語言欄位", async () => {
    enableAi();
    const { wrapper } = mountDialog();
    await flushPromises();
    await wrapper.get("#importLanguageMode").setValue("fixed");
    await wrapper.get("#transcriptionLanguageSelect").setValue("zh");
    await wrapper.get("#urlImportTab").trigger("click");

    expect(wrapper.findAll("#importLanguageMode")).toHaveLength(1);
    expect(wrapper.get("#urlImportPanel").find("#importLanguageMode").exists()).toBe(true);
    expect(wrapper.get<HTMLSelectElement>("#transcriptionLanguageSelect").element.value).toBe("zh");
  });
});

describe("features/upload/UploadDialog — 拖曳檔案", () => {
  /** jsdom 沒有 DataTransfer，用同樣形狀的物件代替。 */
  function drag(target: Element, type: "dragover" | "drop", files: File[]): Event {
    const event = new Event(type, { bubbles: true, cancelable: true });
    Object.defineProperty(event, "dataTransfer", { value: { types: files.length ? ["Files"] : ["text/plain"], files } });
    target.dispatchEvent(event);
    return event;
  }

  it("在影片網址分頁放下檔案，會切到上傳檔案並選好", async () => {
    const { wrapper } = mountDialog();
    await flushPromises();
    await wrapper.get("#urlImportTab").trigger("click");
    const dialog = wrapper.get(".add-video").element;

    expect(drag(dialog, "dragover", [fileOf(8)]).defaultPrevented).toBe(true);
    await flushPromises();
    expect(wrapper.get("#chooseUploadFileButton").text()).toContain("放開就會選擇這個檔案");

    expect(drag(dialog, "drop", [fileOf(8, "課程.mp4")]).defaultPrevented).toBe(true);
    await flushPromises();
    expect(wrapper.get("#fileUploadTab").attributes("aria-selected")).toBe("true");
    expect(wrapper.get("#selectedFileName").text()).toContain("課程.mp4");
  });

  it("拖曳文字（例如把網址拖進欄位）不攔截", async () => {
    const { wrapper } = mountDialog();
    await flushPromises();
    const field = wrapper.get("#videoUrlInput").element;
    expect(drag(field, "dragover", []).defaultPrevented).toBe(false);
    expect(drag(field, "drop", []).defaultPrevented).toBe(false);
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
