import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { WORKSPACE_CONFIRM, type WorkspaceConfirm } from "@/features/workspace/confirmation";
import { DOMWrapper, flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import VideoList from "@/features/library/VideoList.vue";
import FolderList from "@/features/library/FolderList.vue";
import LibraryToolbar from "@/features/library/LibraryToolbar.vue";
import LibrarySidebar from "@/features/library/LibrarySidebar.vue";
import FolderDialog from "@/features/library/FolderDialog.vue";
import VideoTagsDialog from "@/features/library/VideoTagsDialog.vue";
import { LIBRARY_COPY, useLibraryStore } from "@/stores/library";
import { useToast } from "@/composables/useToast";
import type { WorkspaceLibraryClient } from "@/api/clients/workspace";
import { createHttpError } from "@/api/errors";
import type { FolderListItem, MoveUndoInfo, VideoDetailInfo, VideoListItem } from "@/api/types";

// W07 library components (L01 empty/error rows, L03 folder dialog, L04 marker
// labels, L05 select/order/move/undo UI, L08/G11 stable row identity). The api
// layer is replaced by WorkspaceLibraryClient doubles; components only emit
// intents into the store and never touch the media element (§5.1).

const ID_A = "aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa";
const ID_B = "bbbbbbbb-1111-4222-8333-bbbbbbbbbbbb";
const ID_C = "cccccccc-1111-4222-8333-cccccccccccc";

let wrappers: VueWrapper[] = [];
let pinia = createPinia();

function listItem(id: string, overrides: Partial<VideoListItem> = {}): VideoListItem {
  return {
    id,
    title: `影片 ${id.slice(0, 4)}`,
    translatedTitle: null,
    filename: "clip.mp4",
    folderId: "f-1",
    hasMedia: true,
    durationMs: 600_000,
    mediaSizeBytes: 2048,
    mediaKey: `key-${id.slice(0, 4)}`,
    lastPlayedMs: 0,
    favorite: false,
    sourceUrl: null,
    tags: [],
    currentSubtitleRevision: null,
    segmentCount: 0,
    ...overrides,
  };
}

function detail(id: string, overrides: Partial<VideoDetailInfo> = {}): VideoDetailInfo {
  const merged = { ...listItem(id), ...overrides };
  return {
    ...merged,
    folderArchived: overrides.folderArchived ?? false,
    playerMedia: overrides.playerMedia !== undefined
      ? overrides.playerMedia
      : merged.hasMedia
        ? { videoId: id, mediaKey: merged.mediaKey, playback: null }
        : null,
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

function folder(id: string, overrides: Partial<FolderListItem> = {}): FolderListItem {
  return {
    id,
    name: `資料夾 ${id}`,
    archived: false,
    videoCount: 0,
    playableCount: null,
    totalDurationMs: null,
    mediaSizeBytes: null,
    updatedAt: null,
    ...overrides,
  };
}

function clientDouble(overrides: Partial<WorkspaceLibraryClient> = {}): WorkspaceLibraryClient {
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
    getVideo: async (id) => detail(id),
    listAllVideos: async () => ({ videos: [], total: 0 }),
    createFolder: async (name) => folder("f-new", { name }),
    updateFolder: async () => undefined,
    deleteFolder: async () => ({ name: "課程", videoCount: 2 }),
    getFolderOrder: async () => ({ videos: [], revision: 1 }),
    putFolderOrder: async () => undefined,
    listMoveUndos: async () => [],
    undoMove: async () => undefined,
    moveVideos: async () => undefined,
    updateVideo: async (id) => detail(id),
    deleteVideo: async () => undefined,
    refetchVideo: async (id) => detail(id),
    ...overrides,
  };
}

function mountWith(
  component: typeof VideoList | typeof FolderList | typeof LibraryToolbar | typeof LibrarySidebar | typeof FolderDialog | typeof VideoTagsDialog,
  props: Record<string, unknown> = {},
  confirm: WorkspaceConfirm = () => false,
): VueWrapper {
  // BaseDialog teleports to body (G19); inline stubbing keeps its subtree
  // queryable through the wrapper in unit tests.
  const wrapper = mount(component, {
    props,
    global: { plugins: [pinia], stubs: { teleport: true }, provide: { [WORKSPACE_CONFIRM]: confirm } },
  });
  wrappers.push(wrapper);
  return wrapper;
}

beforeEach(() => {
  wrappers = [];
  pinia = createPinia();
  setActivePinia(pinia);
  useToast().clear();
  window.localStorage.clear();
});

it("keeps a failed folder name in the workspace form and submits pending requests once", async () => {
  const createFolder = vi.fn<WorkspaceLibraryClient["createFolder"]>()
    .mockRejectedValueOnce(createHttpError(409, { message: "名稱重複" }))
    .mockResolvedValueOnce(folder("f-created", { name: "新課程" }));
  useLibraryStore().setClient(clientDouble({ createFolder }));
  const wrapper = mount(FolderList, { attachTo: document.body, global: { plugins: [pinia] } });
  wrappers.push(wrapper);
  const page = new DOMWrapper(document.body);
  await wrapper.get("#newFolderButton").trigger("click");
  const input = page.get("#newFolderName");
  const form = page.get(".workspace-dialog-form");

  await input.setValue("   ");
  await form.trigger("submit");
  await flushPromises();
  expect(createFolder).not.toHaveBeenCalled();
  expect(form.get("[role='alert']").text()).toBe(LIBRARY_COPY.folderNameRequired);

  await input.setValue("新課程");
  await form.trigger("submit");
  await flushPromises();
  expect(form.get("[role='alert']").text()).toBe("名稱重複");
  expect((input.element as HTMLInputElement).value).toBe("新課程");

  await Promise.all([form.trigger("submit"), form.trigger("submit")]);
  await flushPromises();
  expect(createFolder.mock.calls).toEqual([["新課程"], ["新課程"]]);
  expect(page.find("#newFolderName").exists()).toBe(false);
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  vi.useRealTimers();
  document.body.innerHTML = "";
});

describe("features/library/VideoList", () => {
  it("keeps row DOM identity across reorders (G11/L08) and says where each video stands", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentFolderId = "f-1";
    store.folderOrder = [ID_A, ID_B, ID_C];
    store.folderOrderFolderId = "f-1";
    store.folderOrderRevision = 1;
    store.videos = [
      listItem(ID_A, { lastPlayedMs: 5_000, durationMs: 600_000 }),
      listItem(ID_B, { lastPlayedMs: 599_000, durationMs: 600_000, favorite: true }),
      listItem(ID_C, { lastPlayedMs: 0, filename: "a.mkv" }),
    ];
    const wrapper = mountWith(VideoList);
    const before = wrapper.get(`[data-library-video="${ID_A}"]`).element;

    // Marker semantics (app.ts:1750-1755, X31): position vs finished stay apart.
    const rows = wrapper.findAll(".nav-video");
    expect(rows[0].text()).toContain("看到 0:05");
    expect(rows[1].text()).toContain("我的最愛");
    expect(rows[1].text()).toContain("已看完");
    expect(rows[1].text()).not.toContain("看到 ");
    expect(rows[2].get(".nav-video-details").attributes("title")).toContain("MKV");

    // Reordering only re-patches rows — the same DOM nodes survive (stable keys).
    store.folderOrder = [ID_C, ID_B, ID_A];
    await flushPromises();
    const after = wrapper.get(`[data-library-video="${ID_A}"]`).element;
    expect(after).toBe(before);
  });

  it("selects rows, reorders via ↑/↓ and drag with the store intents (L05)", async () => {
    const reorder = vi.fn(async () => undefined);
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentFolderId = "f-1";
    store.folderOrder = [ID_A, ID_B];
    store.folderOrderFolderId = "f-1";
    store.folderOrderRevision = 1;
    store.videos = [listItem(ID_A, { folderId: "f-1" }), listItem(ID_B, { folderId: "f-1" })];
    const wrapper = mountWith(VideoList);
    // 平常只負責挑影片，按「管理」之後才有勾選與排序。
    expect(wrapper.find('input[type="checkbox"]').exists()).toBe(false);
    expect(wrapper.find(".library-order-controls").exists()).toBe(false);
    expect(wrapper.get(".library-video-row").attributes("draggable")).toBe("false");
    await wrapper.setProps({ managing: true });
    const checkbox = wrapper.findAll('input[type="checkbox"]')[0];
    await checkbox.setValue(true);
    expect([...store.selectedIds]).toEqual([ID_A]);
    expect(checkbox.attributes("aria-label")).toContain("選取影片");

    store.reorderVideo = reorder;
    const rowTitle = store.visibleVideos[0].title;
    const down = wrapper.get(`button[aria-label="下移影片：${rowTitle}"]`);
    expect(down.attributes("disabled")).toBeUndefined();
    await down.trigger("click");
    expect(reorder).toHaveBeenCalledWith(ID_A, ID_B);
    // The far edge has no neighbour in that direction (app.ts:1788-1790).
    const up = wrapper.get(`button[aria-label="上移影片：${rowTitle}"]`);
    expect(up.attributes("disabled")).toBeDefined();

    const row = wrapper.get(".library-video-row");
    await row.trigger("dragstart", { dataTransfer: { setData: () => undefined, effectAllowed: "" } });
    await row.trigger("drop", { dataTransfer: {} });
    expect(reorder).toHaveBeenCalledWith(ID_A, ID_A); // same-id drop is a no-op target
  });

  it("renders the L01 empty states and the load-failure line", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    const wrapper = mountWith(VideoList);
    expect(wrapper.text()).toContain("資料夾內沒有影片");
    await wrapper.get("#addLibraryVideoButton").trigger("click");
    expect(wrapper.emitted("add-video")).toHaveLength(1);
    store.search = "zzz";
    store.videos = [];
    await flushPromises();
    expect(wrapper.text()).toContain("沒有符合的影片");
    store.status = "error";
    store.errorMessage = "Request failed (503)";
    await flushPromises();
    const alert = wrapper.get('[role="alert"]');
    expect(alert.text()).toBe("Request failed (503)");
  });
});

describe("features/library/FolderList", () => {
  it("renders tabs, counts, meta and emits manage events (L03)", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.activeFolders = [folder("f-1", { name: "課程", videoCount: 2, playableCount: 1, totalDurationMs: 90_000, mediaSizeBytes: 2048 })];
    store.archivedFolders = [folder("f-2", { name: "舊的", archived: true })];
    store.currentFolderId = "f-1";
    const wrapper = mountWith(FolderList);

    expect(wrapper.get("#activeFolderCount").text()).toBe("1");
    expect(wrapper.get("#archivedFolderCount").text()).toBe("1");
    expect(wrapper.get(".folder-count").text().replace(/\s+/g, " ")).toBe("共 2 部");
    expect(wrapper.get(".folder-select").attributes("title")).toContain("可播放");
    const actions = wrapper.get(".folder-actions");
    expect(actions.attributes("aria-label")).toBe("管理資料夾：課程");
    expect(actions.attributes("title")).toBe("重新命名或封存資料夾");
    await actions.trigger("click");
    expect(wrapper.emitted("manage-folder")?.[0]).toEqual([store.activeFolders[0]]);

    // Local folder-name filter (app.ts:1649-1650) — the active tab only.
    store.search = "課";
    await flushPromises();
    expect(wrapper.findAll(".folder-row")).toHaveLength(1);
    store.search = "zzz";
    await flushPromises();
    expect(wrapper.text()).toContain("沒有符合的資料夾");
  });

  it("sorts folder names locally while preserving the default order and tab contents", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.activeFolders = [folder("f-z", { name: "Zulu" }), folder("f-a", { name: "Alpha" })];
    store.archivedFolders = [folder("f-z-old", { name: "Zulu old", archived: true }), folder("f-a-old", { name: "Alpha old", archived: true })];
    const wrapper = mountWith(FolderList);

    expect(wrapper.findAll(".folder-name").map((item) => item.text())).toEqual(["Zulu", "Alpha"]);
    await wrapper.get("#folderSortSelect").setValue("name");
    expect(wrapper.findAll(".folder-name").map((item) => item.text())).toEqual(["Alpha", "Zulu"]);

    store.archived = true;
    await flushPromises();
    expect(wrapper.findAll(".folder-name").map((item) => item.text())).toEqual(["Alpha old", "Zulu old"]);
  });
});

describe("features/library/LibraryToolbar", () => {
  it("debounces input to the server and clears instantly (L01/L02)", async () => {
    vi.useFakeTimers();
    const searches: string[] = [];
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listAllVideos: async (query) => {
        searches.push(query.search ?? "");
        return { videos: [], total: 0 };
      },
    }));
    await store.refresh(null);
    const wrapper = mountWith(LibraryToolbar);
    const input = wrapper.get("#librarySearch");
    await input.setValue("深度");
    await vi.advanceTimersByTimeAsync(220);
    expect(searches).toEqual(["", "深度"]);

    await input.setValue("");
    await input.trigger("search"); // the native clear event (app.ts:6290-6292)
    await vi.advanceTimersByTimeAsync(0);
    expect(searches).toEqual(["", "深度", ""]);
  });

  it("shows and clears tag-filter chips", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.tags = ["ml", "go"];
    const wrapper = mountWith(LibraryToolbar);
    expect(wrapper.get(".tag-filter-bar").attributes("hidden")).toBeUndefined();
    await wrapper.get('button[aria-label="取消標籤篩選 ml"]').trigger("click");
    expect(store.tags).toEqual(["go"]);
    await wrapper.get(".tag-filter-bar button.text-button").trigger("click");
    expect(store.tags).toEqual([]);
  });

  it("collapses selected tag chips behind an accessible +N disclosure", async () => {
    const tags = ["one", "two", "three", "four", "five"];
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listAllVideos: async () => ({ videos: [listItem(ID_A, { tags })], total: 1 }),
    }));
    await store.refresh(null);
    store.tags = tags;
    const wrapper = mountWith(LibraryToolbar);

    expect(wrapper.findAll(".tag-filter-chips > button")).toHaveLength(3);
    expect(wrapper.get(".tag-filter-overflow summary").text()).toBe("+2");
    expect(wrapper.findAll("#availableTagFilter option").slice(1).map((option) => option.text()).sort()).toEqual([...tags].sort());
    expect(wrapper.get(".tag-filter-overflow").attributes("open")).toBeUndefined();

    await wrapper.get(".tag-filter-overflow summary").trigger("click");
    expect(wrapper.get(".tag-filter-overflow summary").attributes("aria-label")).toContain("另外 2 個");
    expect(wrapper.find('button[aria-label="取消標籤篩選 four"]').exists()).toBe(true);
    await wrapper.get('button[aria-label="取消標籤篩選 five"]').trigger("click");
    expect(store.tags).toEqual(["one", "two", "three", "four"]);
  });

  it("offers available tags and searches URLs", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listAllVideos: async () => ({ videos: [listItem(ID_A, { tags: ["ml", "go"] })], total: 1 }),
    }));
    await store.refresh(null);
    const wrapper = mountWith(LibraryToolbar);
    expect(wrapper.get("#librarySearch").attributes("placeholder")).toContain("網址");
    expect(wrapper.findAll("#availableTagFilter option").map((option) => option.text())).toEqual(["選擇標籤", "go", "ml"]);
    await wrapper.get("#availableTagFilter").setValue("ml");
    await flushPromises();
    expect(store.tags).toEqual(["ml"]);
  });
});

describe("features/library/LibrarySidebar", () => {
  it("does not call the library empty before it is there", async () => {
    const answers = [
      () => Promise.reject(createHttpError(503, { message: "忙碌中" })),
      () => Promise.resolve({ folders: [] }),
    ];
    const store = useLibraryStore();
    store.setClient(clientDouble({ listFolders: (archived) => (archived ? Promise.resolve({ folders: [] }) : answers.shift()!()) }));
    const wrapper = mountWith(LibrarySidebar);
    expect(wrapper.get(".library-empty-note").text()).toBe("載入中…");
    expect(wrapper.get("#videoCount").text()).toBe("");

    await store.refresh(null).catch(() => undefined);
    await flushPromises();
    expect(wrapper.get(".library-empty-note").text()).toBe("無法載入");

    await store.refresh(null);
    await flushPromises();
    expect(wrapper.get(".library-empty-note").text()).toBe("目前沒有資料夾");
    expect(wrapper.get("#videoCount").text()).toBe("0");
  });

  it("renders the bulk-move bar, undo strip and reorder hint (L05)", async () => {
    const moves: string[][] = [];
    const undos: MoveUndoInfo[] = [{
      id: "u-1",
      videoCount: 3,
      createdAt: new Date().toISOString(),
      expiresAt: new Date(Date.now() + 60_000).toISOString(),
    }];
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listFolders: async () => ({ folders: [folder("f-1"), folder("f-2", { name: "目標" })] }),
      listAllVideos: async () => ({ videos: [listItem(ID_A)], total: 1 }),
      moveVideos: async (ids) => {
        moves.push([...ids]);
      },
    }));
    await store.refresh(null);
    store.toggleVideoSelection(ID_A);
    const wrapper = mountWith(LibrarySidebar);

    // 批次工具收在「管理」裡。
    expect(wrapper.find("#libraryBulkActions").exists()).toBe(false);
    await wrapper.get("#manageVideosButton").trigger("click");
    expect(wrapper.get("#manageVideosButton").text()).toBe("完成");
    expect(wrapper.get("#librarySelectionCount").text()).toBe("已選 1 部");
    expect(wrapper.get("#bulkMoveButton").attributes("disabled")).toBeUndefined();
    await wrapper.get("#bulkMoveButton").trigger("click");
    await flushPromises();
    expect(moves).toEqual([[ID_A]]);
    expect(useToast().toasts.value.map((item) => item.message)).toContain(LIBRARY_COPY.videoMoved);

    store.moveUndos = undos;
    await flushPromises();
    const undoButton = wrapper.get("#moveUndoList button");
    expect(undoButton.text()).toContain("復原 3 部移動（");
    expect(undoButton.attributes("title")).toContain("不恢復分享授權");

    expect(wrapper.get("#folderOrderHelp").text()).toContain("拖曳或用上下箭頭調整順序");
    store.search = "x";
    await flushPromises();
    expect(wrapper.get("#folderOrderHelp").text()).toBe("清除搜尋與標籤篩選後可調整順序。");
  });

  it("leaves management with nothing still selected", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.videos = [listItem(ID_A), listItem(ID_B)];
    const wrapper = mountWith(LibrarySidebar);

    await wrapper.get("#manageVideosButton").trigger("click");
    await wrapper.get('input[type="checkbox"]').setValue(true);
    expect(store.selectionCount).toBe(1);
    await wrapper.get("#manageVideosButton").trigger("click");
    expect(store.selectionCount).toBe(0);
    expect(wrapper.find('input[type="checkbox"]').exists()).toBe(false);
  });

  it("forwards add-video from an empty folder", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    const wrapper = mountWith(LibrarySidebar);

    await wrapper.get("#addLibraryVideoButton").trigger("click");
    expect(wrapper.emitted("add-video")).toHaveLength(1);
  });
});

describe("features/library/VideoTagsDialog", () => {
  it("adds normalized unique tags and saves through the video update API", async () => {
    const updateVideo = vi.fn<WorkspaceLibraryClient["updateVideo"]>(async (id, values) => detail(id, { tags: values.tags }));
    const store = useLibraryStore();
    store.setClient(clientDouble({ updateVideo }));
    store.videos = [listItem(ID_A, { tags: ["Old"] })];
    store.currentVideo = detail(ID_A, { tags: ["Old"] });
    const wrapper = mountWith(VideoTagsDialog, { open: true, videoId: ID_A });
    await flushPromises();

    await wrapper.get("#videoTagInput").setValue(" New, OLD , two   words ");
    await wrapper.get("#videoTagsForm .small-primary[type=button]").trigger("click");
    expect(wrapper.findAll(".video-tags-chip").map((chip) => chip.text().replace("×", "").trim())).toEqual(["Old", "New", "two words"]);

    await wrapper.get("#videoTagsForm").trigger("submit");
    await flushPromises();
    expect(updateVideo).toHaveBeenCalledWith(ID_A, { tags: ["Old", "New", "two words"] });
    expect(store.videos[0].tags).toEqual(["Old", "New", "two words"]);
    expect(store.currentVideo?.tags).toEqual(["Old", "New", "two words"]);
    expect(wrapper.emitted("request-close")?.at(-1)).toEqual(["saved"]);
  });

  it("saves a valid tag still pending in the input and rejects an invalid pending tag", async () => {
    const updateVideo = vi.fn<WorkspaceLibraryClient["updateVideo"]>(async (id, values) => detail(id, { tags: values.tags }));
    const store = useLibraryStore();
    store.setClient(clientDouble({ updateVideo }));
    store.videos = [listItem(ID_A, { tags: ["existing"] })];
    const wrapper = mountWith(VideoTagsDialog, { open: true, videoId: ID_A });

    await wrapper.get("#videoTagInput").setValue("pending tag");
    await wrapper.get("#videoTagsForm").trigger("submit");
    await flushPromises();
    expect(updateVideo).toHaveBeenCalledWith(ID_A, { tags: ["existing", "pending tag"] });

    const invalidWrapper = mountWith(VideoTagsDialog, { open: true, videoId: ID_A });
    await invalidWrapper.get("#videoTagInput").setValue("x".repeat(41));
    await invalidWrapper.get("#videoTagsForm").trigger("submit");
    await flushPromises();
    expect(updateVideo).toHaveBeenCalledTimes(1);
    expect(invalidWrapper.get("#videoTagsError").text()).toContain("最多 40");
  });

  it("does not intercept Enter used to complete an IME composition", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.videos = [listItem(ID_A)];
    const wrapper = mountWith(VideoTagsDialog, { open: true, videoId: ID_A });
    const input = wrapper.get<HTMLInputElement>("#videoTagInput").element;
    input.value = "輸入中";
    input.dispatchEvent(new Event("input", { bubbles: true }));

    const composing = new KeyboardEvent("keydown", {
      key: "Enter", bubbles: true, cancelable: true, isComposing: true,
    });
    input.dispatchEvent(composing);
    expect(composing.defaultPrevented).toBe(false);
    expect(wrapper.findAll(".video-tags-chip")).toHaveLength(0);

    const legacyComposing = new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true });
    Object.defineProperty(legacyComposing, "keyCode", { value: 229 });
    input.dispatchEvent(legacyComposing);
    expect(legacyComposing.defaultPrevented).toBe(false);
    expect(wrapper.findAll(".video-tags-chip")).toHaveLength(0);

    const enter = new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true });
    input.dispatchEvent(enter);
    await flushPromises();
    expect(enter.defaultPrevented).toBe(true);
    expect(wrapper.findAll(".video-tags-chip").map((chip) => chip.text().replace("×", "").trim())).toEqual(["輸入中"]);
  });

  it("validates tag count and length without partially changing the draft", async () => {
    const original = Array.from({ length: 20 }, (_, index) => `tag-${index}`);
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.videos = [listItem(ID_A, { tags: original })];
    const wrapper = mountWith(VideoTagsDialog, { open: true, videoId: ID_A });

    await wrapper.get("#videoTagInput").setValue("new-tag");
    await wrapper.get("#videoTagsForm .small-primary[type=button]").trigger("click");
    expect(wrapper.get("#videoTagsError").text()).toContain("最多設定 20");
    expect(wrapper.findAll(".video-tags-chip")).toHaveLength(20);

    await wrapper.get("#videoTagInput").setValue("x".repeat(41));
    await wrapper.get("#videoTagsForm .small-primary[type=button]").trigger("click");
    expect(wrapper.get("#videoTagsError").text()).toContain("最多 40");
    expect(wrapper.emitted("request-close")).toBeUndefined();
  });

  it("keeps API failures open and allows cancellation", async () => {
    const updateVideo = vi.fn<WorkspaceLibraryClient["updateVideo"]>(async () => {
      throw createHttpError(503, { message: "稍後再試" });
    });
    const store = useLibraryStore();
    store.setClient(clientDouble({ updateVideo }));
    store.videos = [listItem(ID_A)];
    const confirm = vi.fn(async () => true);
    const wrapper = mountWith(VideoTagsDialog, { open: true, videoId: ID_A }, confirm);
    await wrapper.get("#videoTagInput").setValue("tag");
    await wrapper.get("#videoTagsForm .small-primary[type=button]").trigger("click");
    await wrapper.get("#videoTagsForm").trigger("submit");
    await flushPromises();

    expect(wrapper.get("#videoTagsError").text()).toBe("稍後再試");
    expect(wrapper.emitted("request-close")).toBeUndefined();
    await wrapper.get("#videoTagsForm .text-button").trigger("click");
    await flushPromises();
    expect(confirm).toHaveBeenCalled();
    expect(wrapper.emitted("request-close")?.[0]).toEqual(["button"]);
  });

  it("keeps an edited dialog open when the user declines to discard changes", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.videos = [listItem(ID_A, { tags: ["original"] })];
    const confirm = vi.fn(async () => false);
    const wrapper = mountWith(VideoTagsDialog, { open: true, videoId: ID_A }, confirm);
    const otherEntry = mountWith(VideoTagsDialog, { open: false, videoId: ID_A });
    expect(store.guardActive()).toBe(false);
    await wrapper.get("#videoTagInput").setValue("draft");
    expect(store.guardActive("draft")).toBe(true);

    await wrapper.get("#videoTagsForm .text-button").trigger("click");
    expect(confirm).toHaveBeenCalledWith("標籤尚未儲存。", expect.objectContaining({ label: "放棄變更" }));
    expect(wrapper.emitted("request-close")).toBeUndefined();

    confirm.mockResolvedValue(true);
    await wrapper.get("#videoTagsForm .text-button").trigger("click");
    await flushPromises();
    expect(wrapper.emitted("request-close")?.[0]).toEqual(["button"]);
    await wrapper.setProps({ open: false });
    expect(store.guardActive()).toBe(false);
    await otherEntry.setProps({ open: true });
    await otherEntry.get("#videoTagInput").setValue("other draft");
    expect(store.guardActive("draft")).toBe(true);
  });

  it("keeps errors open and ignores a stale save after the target video changes", async () => {
    let resolvePending!: (video: VideoDetailInfo) => void;
    const pending = new Promise<VideoDetailInfo>((resolve) => { resolvePending = resolve; });
    const updateVideo = vi.fn<WorkspaceLibraryClient["updateVideo"]>(async (id) => id === ID_A ? pending : detail(id));
    const store = useLibraryStore();
    store.setClient(clientDouble({ updateVideo }));
    store.videos = [listItem(ID_A, { tags: ["A"] }), listItem(ID_B, { tags: ["B"] })];
    store.currentVideo = detail(ID_B, { tags: ["B"] });
    const wrapper = mountWith(VideoTagsDialog, { open: true, videoId: ID_A });

    await wrapper.get("#videoTagInput").setValue("new-a");
    await wrapper.get("#videoTagsForm .small-primary[type=button]").trigger("click");
    await wrapper.get("#videoTagsForm").trigger("submit");
    await flushPromises();
    await wrapper.setProps({ videoId: ID_B });
    expect(wrapper.findAll(".video-tags-chip").map((chip) => chip.text().replace("×", "").trim())).toEqual(["B"]);

    resolvePending(detail(ID_A, { tags: ["new-a"] }));
    await flushPromises();
    expect(wrapper.emitted("request-close")).toBeUndefined();
    expect(store.videos.find((video) => video.id === ID_A)?.tags).toEqual(["new-a"]);
    expect(wrapper.findAll(".video-tags-chip").map((chip) => chip.text().replace("×", "").trim())).toEqual(["B"]);
  });
});

describe("features/library/FolderDialog", () => {
  const course = folder("f-1", { name: "課程" });

  it("validates names locally and closes without a request on no change (app.ts:6388-6395)", async () => {
    const updateFolder = vi.fn(async () => undefined);
    const store = useLibraryStore();
    store.setClient(clientDouble({ updateFolder }));
    const wrapper = mountWith(FolderDialog, { open: true, folder: course });
    await flushPromises();

    const input = wrapper.get("#folderNameInput");
    await input.setValue("   ");
    await wrapper.get(".folder-dialog-form").trigger("submit");
    expect(wrapper.get("#folderDialogError").text()).toBe(LIBRARY_COPY.folderNameRequired);
    expect(updateFolder).not.toHaveBeenCalled();

    await input.setValue("課程");
    await wrapper.get(".folder-dialog-form").trigger("submit");
    expect(updateFolder).not.toHaveBeenCalled();
    expect(wrapper.emitted("close")).toHaveLength(1);
  });

  it("renames, archives (with confirmation) and reports failures inline (L03)", async () => {
    const values: unknown[] = [];
    let fail = false;
    const store = useLibraryStore();
    store.setClient(clientDouble({
      updateFolder: async (_id, payload) => {
        values.push(payload);
        if (fail) throw createHttpError(500, { message: "稍後再試" });
      },
    }));
    const confirms: string[] = [];
    store.setConfirm((message) => {
      confirms.push(message);
      return true;
    });
    const wrapper = mountWith(FolderDialog, { open: true, folder: course });

    await wrapper.get("#folderNameInput").setValue("新名稱");
    await wrapper.get(".folder-dialog-form").trigger("submit");
    await flushPromises();
    expect(values).toEqual([{ name: "新名稱" }]);
    expect(wrapper.emitted("close")).toHaveLength(1);
    expect(useToast().toasts.value.map((item) => item.message)).toContain(LIBRARY_COPY.folderNameUpdated);

    fail = true;
    await wrapper.get("#folderNameInput").setValue("再改");
    await wrapper.get(".folder-dialog-form").trigger("submit");
    await flushPromises();
    expect(wrapper.get("#folderDialogError").text()).toBe("稍後再試");
    expect(wrapper.emitted("close")).toHaveLength(1); // failure keeps the dialog open (L03)

    fail = false;
    await wrapper.get("#folderArchiveButton").trigger("click");
    await flushPromises();
    expect(confirms).toEqual([LIBRARY_COPY.archiveFolderConfirm("課程")]);
    expect(values[values.length - 1]).toEqual({ archived: true });
  });

  it("hides destructive actions until the folder is archived (app.ts:1471-1474)", () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    const wrapper = mountWith(FolderDialog, { open: true, folder: course });
    expect(wrapper.find("#folderDeleteButton").exists()).toBe(false);
    expect(wrapper.find("#folderArchiveButton").exists()).toBe(true);
    wrapper.unmount();
    wrappers.pop();

    const archivedWrapper = mountWith(FolderDialog, { open: true, folder: { ...course, archived: true } });
    expect(archivedWrapper.find("#folderDeleteButton").exists()).toBe(true);
    expect(archivedWrapper.find("#folderRestoreButton").exists()).toBe(true);
    expect(archivedWrapper.get("#folderNameInput").attributes("disabled")).toBeDefined();
  });
});
