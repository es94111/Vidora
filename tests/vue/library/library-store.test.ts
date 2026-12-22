import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import {
  LIBRARY_COPY,
  LIBRARY_SELECTION_KEY,
  useLibraryStore,
  videoLocationHash,
  type LibrarySelectionPreference,
} from "@/stores/library";
import type { WorkspaceLibraryClient } from "@/api/clients/workspace";
import { createHttpError, createNetworkError, createTimeoutError } from "@/api/errors";
import type {
  AppConfigInfo,
  FolderListItem,
  FolderOrderInfo,
  MoveUndoInfo,
  SessionInfo,
  VideoDetailInfo,
  VideoListItem,
} from "@/api/types";
import { newestVideos, resumableVideos, videoDetailsTitle, videoStatusParts, videoTitleText } from "@/features/library/labels";

// W07 library store behaviour, ported 1:1 from app.ts (call-site line refs in
// stores/library.ts): L01 empty/error/large/search-clear, L02 search semantics
// + slow-response races, L03 folder CRUD/archive, L04 favourite/finished
// markers (X31: position ≠ watch time), L05 batch select/sort/move/undo and the
// X16 whitelist persistence. API doubles replace the api layer.

const ID_A = "aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa";
const ID_B = "bbbbbbbb-1111-4222-8333-bbbbbbbbbbbb";
const ID_C = "cccccccc-1111-4222-8333-cccccccccccc";

const SESSION: SessionInfo = {
  authenticated: true,
  email: "owner@vidora.test",
  displayName: "Owner",
  authEnabled: true,
  adminRole: false,
};

const CONFIG: AppConfigInfo = {
  searchLabel: null,
  webSearchAvailable: false,
  googleSearchAvailable: false,
  visionAvailable: false,
  aiAvailable: true,
  transcriptionAvailable: true,
  maxUploadBytes: null,
  uploadChunkBytes: null,
  version: null,
  buildCommit: null,
};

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

function undo(id: string, overrides: Partial<MoveUndoInfo> = {}): MoveUndoInfo {
  return {
    id,
    videoCount: 2,
    createdAt: new Date().toISOString(),
    expiresAt: new Date(Date.now() + 60_000).toISOString(),
    ...overrides,
  };
}

function clientDouble(overrides: Partial<WorkspaceLibraryClient> = {}): WorkspaceLibraryClient {
  return {
    getSession: async () => SESSION,
    getConfig: async () => CONFIG,
    listVideos: async () => ({ videos: [], total: 0 }),
    listFolders: async () => ({ folders: [] }),
    getVideoJob: async () => null,
    logout: async () => undefined,
    getVideo: async (id) => detail(id),
    listAllVideos: async () => ({ videos: [], total: 0 }),
    createFolder: async (name) => folder("f-new", { name }),
    updateFolder: async () => undefined,
    deleteFolder: async () => ({ name: "刪掉的", videoCount: 3 }),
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

interface Deferred<T> {
  promise: Promise<T>;
  resolve: (value: T) => void;
  reject: (cause: unknown) => void;
}

function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void;
  let reject!: (cause: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function flush(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

beforeEach(() => {
  setActivePinia(createPinia());
  window.localStorage.clear();
  window.history.replaceState(null, "", "/workspace");
});

afterEach(() => {
  vi.useRealTimers();
});

describe("stores/library — L01 empty / error / large / search-clear", () => {
  it("renders the empty library state (app.ts:1249-1323)", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    await store.refresh(null);
    expect(store.status).toBe("ready");
    expect(store.visibleVideos).toEqual([]);
    expect(store.folders).toEqual([]);
    expect(store.currentVideo).toBeNull();
  });

  it("surfaces load failures without silently keeping stale query results", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listAllVideos: async () => {
        throw createHttpError(503, {});
      },
    }));
    await expect(store.refresh(null)).rejects.toBeTruthy();
    expect(store.status).toBe("error");
    expect(store.errorMessage).toContain("503");
    // §1.4.6: rows from before the failure stay on screen; the error state is
    // announced alongside (VideoList role=alert) instead of a fake empty list.
    store.videos = [listItem(ID_A)];
    expect(store.visibleVideos.map((video) => video.id)).toEqual([ID_A]);
  });

  it("keeps a large library intact and prunes selection to visible ids", async () => {
    const store = useLibraryStore();
    const many = Array.from({ length: 1000 }, (_, index) =>
      listItem(`vid-${String(index).padStart(4, "0")}`, { folderId: "f-1" }));
    store.setClient(clientDouble({
      listAllVideos: async () => ({ videos: many, total: many.length }),
    }));
    store.selectedIds = new Set(["vid-0001", "gone-id"]);
    await store.refresh(null);
    expect(store.videos).toHaveLength(1000);
    expect(store.visibleVideos).toHaveLength(1000);
    expect([...store.selectedIds]).toEqual(["vid-0001"]);
  });

  it("debounces search to the server and clears back to the full list (L01/L02)", async () => {
    vi.useFakeTimers();
    const queries: string[] = [];
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listAllVideos: async (query) => {
        queries.push(query.search ?? "");
        const rows = query.search ? [listItem(ID_B, { translatedTitle: "深度學習" })] : [listItem(ID_A), listItem(ID_B)];
        return { videos: rows, total: rows.length };
      },
    }));
    await store.refresh(null);
    store.setSearch("深度");
    await vi.advanceTimersByTimeAsync(219);
    expect(queries).toEqual([""]); // legacy 220ms debounce has not fired
    await vi.advanceTimersByTimeAsync(1);
    expect(queries).toEqual(["", "深度"]);
    expect(store.visibleVideos.map((video) => video.id)).toEqual([ID_B]);
    // Clearing runs the legacy native `search` event path (app.ts:6290-6292).
    store.setSearch("");
    store.flushSearch();
    await vi.advanceTimersByTimeAsync(0);
    expect(queries).toEqual(["", "深度", ""]);
    expect(store.visibleVideos.map((video) => video.id)).toEqual([ID_A, ID_B]);
  });

  it("tag filters round-trip through the `tags=` query (app.ts:997-1003)", async () => {
    const queries: Array<readonly string[]> = [];
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listAllVideos: async (query) => {
        queries.push(query.tags ?? []);
        return { videos: [], total: 0 };
      },
    }));
    await store.refresh(null);
    store.toggleTagFilter("ml");
    await flush();
    store.clearTagFilters();
    await flush();
    expect(queries).toEqual([[], ["ml"], []]);
    expect(store.libraryFilterActive).toBe(false);
  });

  it("preserves available tags across filtered refreshes and updates them with saved tags", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listAllVideos: async (query) => query.search
        ? { videos: [listItem(ID_C, { tags: ["SearchOnly"] })], total: 1 }
        : {
            videos: [
              listItem(ID_A, { tags: ["Gamma", "alpha"] }),
              listItem(ID_B, { tags: ["Gamma"] }),
            ],
            total: 2,
          },
      updateVideo: async (id, values) => detail(id, { tags: values.tags }),
    }));
    await store.refresh(null);
    expect(store.availableTags).toEqual(["alpha", "Gamma"]);

    store.search = "needle";
    await store.refresh(null);
    expect(store.availableTags).toEqual(["alpha", "Gamma", "SearchOnly"]);

    store.search = "";
    await store.refresh(null);
    store.currentVideo = detail(ID_A, { tags: ["Gamma", "alpha"] });
    await store.updateVideo({ tags: ["New"] }, ID_A);
    expect(store.videos.find((video) => video.id === ID_A)?.tags).toEqual(["New"]);
    expect(store.currentVideo?.tags).toEqual(["New"]);
    expect(store.availableTags).toEqual(["Gamma", "New"]);
  });

  it("drops a stale slow response instead of overwriting the newer query (L02/G14)", async () => {
    const slow = deferred<{ videos: VideoListItem[]; total: number }>();
    const store = useLibraryStore();
    let call = 0;
    store.setClient(clientDouble({
      listAllVideos: async () => {
        call += 1;
        if (call === 1) return slow.promise; // old query, answers late
        return { videos: [listItem(ID_B)], total: 1 }; // new query, answers now
      },
    }));
    const first = store.refresh(null);
    const second = store.refresh(null);
    await second;
    expect(store.visibleVideos.map((video) => video.id)).toEqual([ID_B]);
    slow.resolve({ videos: [listItem(ID_A)], total: 1 });
    await first;
    // The old response carried generation 1 and must be discarded entirely.
    expect(store.visibleVideos.map((video) => video.id)).toEqual([ID_B]);
  });
});

describe("stores/library — L03 folders", () => {
  it("creates, renames, archives and restores folders with legacy copy", async () => {
    const calls: Array<{ method: string; values: unknown }> = [];
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listFolders: async (isArchived) => ({
        // The double reflects mutations statically: f-old exists on both sides
        // so restore/ archive follow the legacy folder fallbacks.
        folders: isArchived ? [folder("f-old", { archived: true })] : [folder("f-1"), folder("f-new", { name: "新分類" }), folder("f-old")],
      }),
      createFolder: async (name) => folder("f-new", { name }),
      updateFolder: async (_id, values) => {
        calls.push({ method: "updateFolder", values });
      },
    }));
    const confirms: string[] = [];
    store.setConfirm((message) => {
      confirms.push(message);
      return true;
    });
    await store.refresh(null);

    await store.createFolder("  新分類  ");
    expect(calls).toHaveLength(0);
    expect(store.currentFolderId).toBe("f-new");
    expect(store.takeNotice()).toBe(LIBRARY_COPY.folderCreated);

    await store.renameFolder("f-1", "改名");
    expect(calls[0].values).toEqual({ name: "改名" });
    expect(store.takeNotice()).toBe(LIBRARY_COPY.folderNameUpdated);

    await store.archiveFolder(folder("f-1", { name: "課程" }));
    expect(confirms).toEqual([LIBRARY_COPY.archiveFolderConfirm("課程")]);
    expect(calls[1].values).toEqual({ archived: true });
    expect(store.archived).toBe(true);
    // The legacy refresh falls back to the first folder of the new tab
    // (app.ts:1263-1265) — the archive apply cleared the folder first.
    expect(store.currentFolderId).toBe("f-old");
    expect(store.takeNotice()).toBe(LIBRARY_COPY.folderArchived);

    await store.restoreFolder(folder("f-old", { archived: true }));
    expect(calls[2].values).toEqual({ archived: false });
    expect(store.archived).toBe(false);
    expect(store.currentFolderId).toBe("f-old");
    expect(store.takeNotice()).toBe(LIBRARY_COPY.folderRestored);
  });

  it("never fakes success when a folder mutation fails (L03)", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble({
      updateFolder: async () => {
        throw createHttpError(409, { message: "名稱重複" });
      },
    }));
    await expect(store.renameFolder("f-1", "撞名")).rejects.toBeTruthy();
    expect(store.takeNotice()).toBe("");
  });

  it("deletes a folder only behind the scope confirmation (app.ts:1508-1520)", async () => {
    const messages: string[] = [];
    const store = useLibraryStore();
    const deleteFolder = vi.fn(async () => ({ name: "課程", videoCount: 2 }));
    store.setClient(clientDouble({ deleteFolder }));
    store.setConfirm((message) => {
      messages.push(message);
      return true;
    });
    await store.deleteFolder(folder("f-1", {
      name: "課程", archived: true, libraryRevision: 8, videoCount: 2, playableCount: 1,
      totalDurationMs: 90_000, mediaSizeBytes: 2048,
    }));
    expect(messages).toHaveLength(1);
    expect(messages[0]).toContain("永久刪除「課程」？");
    expect(messages[0]).toContain("2 部影片");
    expect(messages[0]).toContain("其中 1 部有媒體檔案");
    expect(deleteFolder).toHaveBeenCalledWith("f-1", 8);
    expect(store.takeNotice()).toBe(LIBRARY_COPY.folderDeleted("課程", 2));
  });
});

describe("stores/library — L04 favourite + finished markers (X31)", () => {
  it("toggles favourite through PUT /api/videos/{id} and reports legacy copy", async () => {
    const updates: unknown[] = [];
    const store = useLibraryStore();
    store.setClient(clientDouble({
      updateVideo: async (id, values) => {
        updates.push(values);
        return detail(id, { favorite: !values.favorite ? true : false });
      },
    }));
    store.currentVideo = detail(ID_A, { favorite: false });
    await store.toggleFavorite();
    expect(updates).toEqual([{ favorite: true }]);
    expect(store.takeNotice()).toBe(LIBRARY_COPY.favoriteAdded);
  });

  it("keeps last position and watch time separate (app.ts:1717-1722/:1750-1755)", () => {
    const finished = listItem(ID_A, { durationMs: 100_000, lastPlayedMs: 99_000 });
    const midway = listItem(ID_B, { durationMs: 100_000, lastPlayedMs: 30_500 });
    const untouched = listItem(ID_C, { durationMs: 100_000, lastPlayedMs: 0, mediaSizeBytes: 2048 });
    expect(useLibraryStore().isCompleted(finished)).toBe(true);
    expect(useLibraryStore().isCompleted(midway)).toBe(false);
    // The marker shows the stored position as a position — never as watched time.
    const texts = (video: VideoListItem): string[] => videoStatusParts(video).map((part) => part.text);
    expect(texts(finished)).toContain("已看完");
    expect(texts(midway)).toContain("看到 0:30");
    expect(texts(midway)).not.toContain("已看完");
    expect(texts(untouched).join()).not.toContain("看到");
    expect(videoDetailsTitle(finished)).toContain("上次播放到 1:39");
    expect(videoDetailsTitle(untouched)).toContain("2 KB");
    expect(videoDetailsTitle(listItem(ID_A, { tags: ["one", "two"] }))).toContain("標籤：one、two");
    expect(videoTitleText({ title: "原文標題", translatedTitle: " 翻譯  標題 " })).toBe("翻譯 標題");
    expect(videoTitleText({ title: "原文標題", translatedTitle: "  " })).toBe("原文標題");
  });

  it("puts what needs attention first in the status line", () => {
    const video = listItem(ID_A, { durationMs: 100_000, lastPlayedMs: 30_000, segmentCount: 4, proofreadingOpen: 2 });
    expect(videoStatusParts(video, { status: "running", progress: 40 })).toEqual([
      { text: "處理中 40%", tone: "busy" },
      { text: "看到 0:30", tone: "" },
      { text: "2 處待確認", tone: "waiting" },
    ]);
    expect(videoStatusParts(listItem(ID_B), { status: "queued", progress: 0 })).toEqual([{ text: "排隊中", tone: "busy" }]);
    expect(videoStatusParts(listItem(ID_B, { segmentCount: 0 }))).toEqual([{ text: "尚無逐字稿", tone: "" }]);
  });

  it("offers only videos worth resuming, most recently played first", () => {
    const at = (id: string, lastPlayedMs: number, lastPlayedAt: string): VideoListItem =>
      listItem(id, { durationMs: 600_000, lastPlayedMs, lastPlayedAt });
    const older = at("older", 60_000, "2026-12-01T00:00:00Z");
    const newer = at("newer", 90_000, "2026-12-03T00:00:00Z");
    const glanced = at("glanced", 2_000, "2026-12-04T00:00:00Z");
    const credits = at("credits", 590_000, "2026-12-04T00:00:00Z");
    expect(resumableVideos([older, glanced, credits, newer]).map((video) => video.id)).toEqual(["newer", "older"]);
    expect(newestVideos([
      listItem("first", { createdAt: "2026-12-01T00:00:00Z" }),
      listItem("second", { createdAt: "2026-12-02T00:00:00Z" }),
    ]).map((video) => video.id)).toEqual(["second", "first"]);
  });
});

describe("stores/library — L05 selection / order / move / undo", () => {
  it("moves only the still visible selection when clearing search", async () => {
    const moveVideos = vi.fn(async () => undefined);
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listFolders: async (archived) => ({ folders: archived ? [] : [folder("f-1"), folder("f-2")] }),
      listAllVideos: async () => ({ videos: [listItem(ID_A), listItem(ID_B, { folderId: "f-2" })], total: 2 }),
      moveVideos,
    }));
    store.search = "both folders";
    await store.refresh(null);
    store.toggleVideoSelection(ID_A);
    store.toggleVideoSelection(ID_B);
    expect(store.selectionCount).toBe(2);

    store.search = "";
    expect(store.selectionCount).toBe(1);
    await store.moveSelectedVideos("f-2");
    expect(moveVideos).toHaveBeenCalledWith([ID_A], "f-2");
  });

  it("drops selections hidden by a search before its move undo request finishes", async () => {
    const pendingUndos = deferred<MoveUndoInfo[]>();
    const moveVideos = vi.fn(async () => undefined);
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listFolders: async (archived) => ({ folders: archived ? [] : [folder("f-1"), folder("f-2")] }),
      listAllVideos: async (query) => ({ videos: query.search ? [listItem(ID_B)] : [listItem(ID_A), listItem(ID_B)], total: 2 }),
      listMoveUndos: () => store.search ? pendingUndos.promise : Promise.resolve([]),
      moveVideos,
    }));
    await store.refresh(null);
    store.toggleVideoSelection(ID_A);
    store.search = "second video";
    const refresh = store.refresh(null);
    await flush();
    const visible = store.visibleVideos.map((video) => video.id);
    const selection = [...store.selectedIds];
    const move = store.moveSelectedVideos("f-2");
    pendingUndos.resolve([]);
    await Promise.all([refresh, move]);
    expect(visible).toEqual([ID_B]);
    expect(selection).toEqual([]);
    expect(moveVideos).not.toHaveBeenCalled();
  });

  it("keeps the selected folder order when an older sidebar refresh finishes", async () => {
    const oldOrder = deferred<FolderOrderInfo>();
    const moveUndos = deferred<MoveUndoInfo[]>();
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listFolders: async (archived) => ({ folders: archived ? [] : [folder("f-1"), folder("f-2")] }),
      listAllVideos: async () => ({ videos: [listItem(ID_A), listItem(ID_B, { folderId: "f-2" })], total: 2 }),
      getVideo: async (id) => detail(id, { folderId: "f-2" }),
      getFolderOrder: async (id) => id === "f-1" ? oldOrder.promise : { videos: [ID_B], revision: 4 },
      listMoveUndos: () => moveUndos.promise,
    }));
    const refresh = store.refresh(null);
    await flush();
    await store.openVideo(ID_B);
    await flush();
    expect(store.folderOrderFolderId).toBe("f-2");

    oldOrder.resolve({ videos: [ID_A], revision: 2 });
    moveUndos.resolve([undo("u-live")]);
    await refresh;
    expect(store.folderOrderFolderId).toBe("f-2");
    expect(store.folderOrder).toEqual([ID_B]);
    expect(store.folderOrderRevision).toBe(4);
    expect(store.canReorder).toBe(true);
    expect(store.activeMoveUndos.map((entry) => entry.id)).toEqual(["u-live"]);
  });

  it("applies the folder order while move undo controls are still loading", async () => {
    const moveUndos = deferred<MoveUndoInfo[]>();
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listFolders: async (archived) => ({ folders: archived ? [] : [folder("f-1")] }),
      listAllVideos: async () => ({ videos: [listItem(ID_A), listItem(ID_B)], total: 2 }),
      getFolderOrder: async () => ({ videos: [ID_B, ID_A], revision: 2 }),
      listMoveUndos: () => moveUndos.promise,
    }));
    const refresh = store.refresh(null);
    await flush();
    const visibleIds = store.visibleVideos.map((video) => video.id);
    moveUndos.resolve([]);
    await refresh;
    expect(visibleIds).toEqual([ID_B, ID_A]);
  });

  it("batch-selects and bulk-moves with the legacy notice (app.ts:1629-1644)", async () => {
    const moves: Array<{ ids: string[]; folderId: string }> = [];
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listFolders: async () => ({ folders: [folder("f-1"), folder("f-2")] }),
      listAllVideos: async () => ({ videos: [listItem(ID_A), listItem(ID_B)], total: 2 }),
      moveVideos: async (ids, folderId) => {
        moves.push({ ids: [...ids], folderId });
      },
    }));
    await store.refresh(null);
    store.toggleVideoSelection(ID_A);
    store.toggleVideoSelection(ID_B);
    store.toggleVideoSelection(ID_A); // toggles back off
    expect([...store.selectedIds]).toEqual([ID_B]);
    await store.moveSelectedVideos("f-2");
    expect(moves).toEqual([{ ids: [ID_B], folderId: "f-2" }]);
    expect(store.selectedIds.size).toBe(0);
    expect(store.takeNotice()).toBe(LIBRARY_COPY.videoMoved);
  });

  it("reorders with the optimistic-lock order API and recovers from 409 (app.ts:1597-1627)", async () => {
    const puts: Array<{ ids: string[]; revision: number | null }> = [];
    let failNext = true;
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listFolders: async () => ({ folders: [folder("f-1")] }),
      listAllVideos: async () => ({
        videos: [listItem(ID_A, { folderId: "f-1" }), listItem(ID_B, { folderId: "f-1" })],
        total: 2,
      }),
      getFolderOrder: async () => ({ videos: [ID_A, ID_B], revision: 4 }),
      putFolderOrder: async (_id, ids, revision) => {
        puts.push({ ids: [...ids], revision });
        if (failNext) {
          failNext = false;
          throw createHttpError(409, { message: "排序已變更" });
        }
      },
    }));
    await store.refresh(null);
    expect(store.canReorder).toBe(true);
    await expect(store.reorderVideo(ID_B, ID_A)).rejects.toBeTruthy();
    expect(puts[0]).toEqual({ ids: [ID_B, ID_A], revision: 4 });
    // app.ts:1616-1618 — a 409 invalidates the revision and refetches the
    // order (the refetch restores the fresh server revision).
    expect(store.folderOrderRevision).toBe(4);
    await store.reorderVideo(ID_B, ID_A);
    expect(puts[1]).toEqual({ ids: [ID_B, ID_A], revision: 4 });
    expect(store.takeNotice()).toBe(LIBRARY_COPY.orderSaved);
  });

  it("undoes a cross-folder move without re-granting sharing (app.ts:1582-1595)", async () => {
    const undone: string[] = [];
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listMoveUndos: async () => [
        undo("u-live"),
        undo("u-expired", { expiresAt: new Date(Date.now() - 1000).toISOString() }),
      ],
      undoMove: async (id) => {
        undone.push(id);
      },
    }));
    await store.refresh(null);
    expect(store.activeMoveUndos.map((item) => item.id)).toEqual(["u-live"]);
    await store.undoMove("u-live");
    expect(undone).toEqual(["u-live"]);
    expect(store.takeNotice()).toBe(LIBRARY_COPY.moveUndone);
  });
});

describe("stores/library — selection persistence (5.6 / X16 / X32)", () => {
  function saved(): LibrarySelectionPreference | null {
    const raw = window.localStorage.getItem(LIBRARY_SELECTION_KEY);
    return raw ? (JSON.parse(raw) as LibrarySelectionPreference) : null;
  }

  it("persists only the whitelisted selection key — never the whole store (X16)", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentFolderId = "f-9";
    store.archived = true;
    store.videos = [listItem(ID_A)];
    store.saveLibrarySelection();
    expect(saved()).toEqual({ folderId: "f-9", archived: true });
    expect(window.localStorage.length).toBe(1);
    expect(window.localStorage.key(0)).toBe(LIBRARY_SELECTION_KEY);
  });

  it("falls back safely on corrupt values and missing folder ids (X32)", async () => {
    window.localStorage.setItem(LIBRARY_SELECTION_KEY, "{corrupt");
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listFolders: async (archived) => ({ folders: archived ? [] : [folder("f-1")] }),
    }));
    expect(store.readLibrarySelection()).toBeNull();

    window.localStorage.setItem(LIBRARY_SELECTION_KEY, JSON.stringify({ folderId: "gone", archived: "yes" }));
    expect(store.readLibrarySelection()).toEqual({ folderId: "gone", archived: false });
    await store.bootstrap();
    // The vanished folder falls back to the first active one (app.ts:1263-1265).
    expect(store.currentFolderId).toBe("f-1");
  });
});

describe("stores/library — hash + open races (L06/L07) and L09 guards", () => {
  beforeEach(() => {
    window.history.replaceState(null, "", "/workspace");
  });

  it("writes #video=<id> with replaceState and reselects on hashchange (L06)", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble({
      getVideo: async (id) => detail(id, { title: `t-${id.slice(0, 4)}` }),
      listFolders: async () => ({ folders: [folder("f-1")] }),
      listAllVideos: async () => ({ videos: [listItem(ID_A), listItem(ID_B)], total: 2 }),
    }));
    await store.refresh(null);
    await store.openVideo(ID_A);
    expect(window.location.hash).toBe(videoLocationHash(ID_A));
    // A→B→A (L07): the last selection always wins, even against a slow
    // response from the first A open (X10/G14 generation fence).
    const slowA = deferred<VideoDetailInfo>();
    let call = 0;
    store.setClient(clientDouble({
      getVideo: async (id) => {
        call += 1;
        if (call === 1) return slowA.promise;
        return detail(id, { title: `fresh-${id.slice(0, 4)}` });
      },
    }));
    const stale = store.openVideo(ID_A);
    const toB = store.openVideo(ID_B);
    await toB;
    expect(store.currentVideo?.id).toBe(ID_B);
    const backToA = store.openVideo(ID_A);
    await backToA;
    expect(store.currentVideo?.title).toBe(`fresh-${ID_A.slice(0, 4)}`);
    slowA.resolve(detail(ID_A, { title: "stale-open" }));
    await stale;
    expect(store.currentVideo?.title).toBe(`fresh-${ID_A.slice(0, 4)}`);
    // Back/forward reselects through the hashchange path (app.ts:6776-6780);
    // pages/WorkspacePage.vue wires the window listener to this handler.
    window.history.replaceState(null, "", `/workspace${videoLocationHash(ID_B)}`);
    store.handleHashChange();
    await flush();
    await flush();
    expect(store.currentVideo?.id).toBe(ID_B);
  });

  it("opens a direct #video deep link with its folder context (app.ts:6744-6768)", async () => {
    window.history.replaceState(null, "", `/workspace${videoLocationHash(ID_C)}`);
    const store = useLibraryStore();
    store.setClient(clientDouble({
      getVideo: async () => detail(ID_C, {
        folderId: "f-arch",
        folderArchived: true,
      }),
      listFolders: async (archived) => ({ folders: archived ? [folder("f-arch", { archived: true })] : [] }),
      listAllVideos: async () => ({ videos: [listItem(ID_C, { folderId: "f-arch" })], total: 1 }),
    }));
    expect(await store.openFromHash()).toBe(true);
    expect(store.archived).toBe(true);
    expect(store.currentFolderId).toBe("f-arch");
    expect(store.currentVideo?.id).toBe(ID_C);
    expect(window.location.hash).toBe(videoLocationHash(ID_C));
  });

  it("loads the new archived folder if the deep link changes during startup", async () => {
    window.history.replaceState(null, "", videoLocationHash(ID_A));
    const firstDetail = deferred<VideoDetailInfo>();
    const archivedVideo = detail(ID_C, { folderId: "f-arch", folderArchived: true });
    const getVideo = vi.fn(async (id: string) => id === ID_A ? firstDetail.promise : archivedVideo);
    const listAllVideos = vi.fn<WorkspaceLibraryClient["listAllVideos"]>(async (query) => query.archived
      ? { videos: [archivedVideo], total: 1 }
      : { videos: [listItem(ID_A)], total: 1 });
    const store = useLibraryStore();
    store.setClient(clientDouble({
      getVideo,
      listAllVideos,
      listFolders: async (archived) => ({ folders: archived ? [folder("f-arch", { archived })] : [folder("f-1")] }),
    }));
    const startup = store.bootstrap();
    window.history.replaceState(null, "", videoLocationHash(ID_C));
    store.handleHashChange();
    await flush();
    firstDetail.resolve(detail(ID_A));
    await startup;

    expect(getVideo.mock.calls.map(([id]) => id)).toEqual([ID_A, ID_C]);
    expect(listAllVideos).toHaveBeenCalledTimes(1);
    expect(listAllVideos.mock.calls[0][0].archived).toBe(true);
    expect(store.currentFolderId).toBe("f-arch");
    expect(store.visibleVideos.map((video) => video.id)).toEqual([ID_C]);
    expect(store.currentVideo?.id).toBe(ID_C);
  });

  it("keeps encoded/foreign hashes out and reports a missing target quietly (L06)", async () => {
    window.history.replaceState(null, "", "/workspace#video=not-a-uuid%2F../x");
    const store = useLibraryStore();
    store.setClient(clientDouble());
    expect(store.currentHashVideoId()).toBeNull();
    expect(await store.openFromHash()).toBe(false);

    window.history.replaceState(null, "", `/workspace${videoLocationHash(ID_A)}`);
    store.setClient(clientDouble({
      getVideo: async () => {
        throw createHttpError(404, {});
      },
    }));
    expect(await store.openFromHash()).toBe(false);
    // "say nothing about which one it is" (app.ts:6762-6765).
    expect(store.takeLastError()).toBe(LIBRARY_COPY.hashVideoMissing);
    expect(window.location.hash).toBe("");
  });

  it("rethrows transient deep-link failures instead of claiming the video is gone", async () => {
    window.history.replaceState(null, "", `/workspace${videoLocationHash(ID_A)}`);
    const store = useLibraryStore();
    store.setClient(clientDouble({
      getVideo: async () => {
        throw createHttpError(503, {});
      },
    }));
    await expect(store.openFromHash()).rejects.toBeTruthy();
    expect(store.takeLastError()).toBe("");
  });

  it("L09: delete/replace confirm against drafts first and release media after success", async () => {
    const messages: string[] = [];
    const store = useLibraryStore();
    const deleted: string[] = [];
    const refetched: string[] = [];
    store.setClient(clientDouble({
      deleteVideo: async (id) => {
        deleted.push(id);
      },
      refetchVideo: async (id) => {
        refetched.push(id);
        return detail(id, { mediaKey: "key-replaced" });
      },
    }));
    store.setConfirm((message) => {
      messages.push(message);
      return true;
    });
    const release = vi.fn();
    const unregister = store.registerGuardProbe("editor-draft", () => true);

    store.currentVideo = detail(ID_A, { title: "教材", sourceUrl: "https://example.test/v" });
    await store.deleteCurrentVideo({ beforeReload: release });
    expect(messages[0]).toBe(LIBRARY_COPY.draftDeleteConfirm); // draft prompt first
    expect(messages[1]).toBe(LIBRARY_COPY.deleteVideoConfirm("教材"));
    expect(deleted).toEqual([ID_A]);
    expect(release).toHaveBeenCalledTimes(1); // old source released on success
    expect(store.takeNotice()).toBe(LIBRARY_COPY.videoDeleted);

    store.currentVideo = detail(ID_A, { title: "教材", sourceUrl: "https://example.test/v" });
    await store.refetchCurrentVideo({ beforeReload: release });
    expect(messages[2]).toBe(LIBRARY_COPY.draftReplaceConfirm);
    expect(messages[3]).toBe(LIBRARY_COPY.refetchConfirm);
    expect(refetched).toEqual([ID_A]);
    expect(release).toHaveBeenCalledTimes(2);
    expect(store.takeNotice()).toBe(LIBRARY_COPY.videoRefetched);

    // Declining the draft prompt stops before the legacy confirm and the API.
    messages.length = 0;
    deleted.length = 0;
    store.setConfirm((message) => {
      messages.push(message);
      return false;
    });
    store.currentVideo = detail(ID_A, { title: "教材" });
    await store.deleteCurrentVideo({ beforeReload: release });
    expect(messages).toEqual([LIBRARY_COPY.draftDeleteConfirm]);
    expect(deleted).toEqual([]);
    unregister();
    expect(store.guardActive()).toBe(false);
  });

  it("only prompts for unsaved work when switching to a *different* video (app.ts:2007)", async () => {
    const messages: string[] = [];
    const store = useLibraryStore();
    store.setClient(clientDouble({
      getVideo: async (id) => detail(id),
    }));
    store.setConfirm((message) => {
      messages.push(message);
      return true;
    });
    store.registerGuardProbe("editor-draft", () => true);
    store.currentVideo = detail(ID_A);
    await store.openVideo(ID_A);
    expect(messages).toEqual([]);
    await store.openVideo(ID_B);
    expect(messages).toEqual([LIBRARY_COPY.draftLeaveConfirm]);
  });

  it("ignores a pending switch confirmation after the browser returns to the open video", async () => {
    const store = useLibraryStore();
    const getVideo = vi.fn(async (id: string) => detail(id));
    store.setClient(clientDouble({ getVideo }));
    await store.openVideo(ID_A);
    store.registerGuardProbe("chapter-editor", () => true);
    const confirmation = deferred<boolean>();
    const confirm = vi.fn(() => confirmation.promise);
    store.setConfirm(confirm);

    window.history.replaceState(null, "", videoLocationHash(ID_B));
    store.handleHashChange();
    expect(confirm).toHaveBeenCalledTimes(1);
    window.history.replaceState(null, "", videoLocationHash(ID_A));
    store.handleHashChange();
    confirmation.resolve(true);
    await flush();

    expect(getVideo).toHaveBeenCalledTimes(1);
    expect(getVideo.mock.calls[0][0]).toBe(ID_A);
    expect(store.currentVideo?.id).toBe(ID_A);
    expect(window.location.hash).toBe(videoLocationHash(ID_A));
    expect(store.guardActive()).toBe(true);
  });

  it.each(["delete", "refetch"] as const)("reconciles the list after %s completes while another video is opening", async (action) => {
    const store = useLibraryStore();
    const changed = deferred<void>();
    const next = deferred<VideoDetailInfo>();
    const previous = detail(ID_A, { sourceUrl: "https://example.test/v" });
    const updated = { ...previous, mediaKey: "new-media" };
    const other = detail(ID_B);
    let entries = [previous, other];
    const change = vi.fn(async () => {
      await changed.promise;
      entries = action === "delete" ? [other] : [updated, other];
    });
    store.setClient(clientDouble({
      listAllVideos: async () => ({ videos: entries, total: entries.length }),
      getVideo: async (id) => id === ID_B ? next.promise : previous,
      deleteVideo: change,
      refetchVideo: async () => {
        await change();
        return updated;
      },
    }));
    store.setConfirm(() => true);
    const release = vi.fn();
    await store.openVideo(ID_A);
    const mutation = action === "delete"
      ? store.deleteCurrentVideo({ beforeReload: release })
      : store.refetchCurrentVideo({ beforeReload: release });
    await flush();
    expect(change).toHaveBeenCalledTimes(1);

    const selecting = store.openVideo(ID_B);
    changed.resolve();
    await mutation;
    expect(release).not.toHaveBeenCalled();
    expect(window.location.hash).toBe(videoLocationHash(ID_B));
    expect(store.videos).toEqual(entries);
    expect(store.takeNotice()).toBe(action === "delete" ? LIBRARY_COPY.videoDeleted : LIBRARY_COPY.videoRefetched);

    next.resolve(other);
    await selecting;
    expect(store.currentVideo?.id).toBe(ID_B);
  });
});


describe("immediate library feedback", () => {
  it("shows a pending video and leaves the newest selection in charge", async () => {
    const slow = deferred<VideoDetailInfo>();
    const store = useLibraryStore();
    const getVideo = vi.fn(async (id: string) => id === ID_B ? slow.promise : detail(id));
    store.setClient(clientDouble({ getVideo }));
    await store.openVideo(ID_A);
    const first = store.openVideo(ID_B);
    expect(store.pendingVideoId).toBe(ID_B);
    expect(store.currentVideo?.id).toBe(ID_A);
    await store.openVideo(ID_B);
    await store.openVideo(ID_C);
    slow.resolve(detail(ID_B));
    await first;
    expect(getVideo.mock.calls.map(([id]) => id)).toEqual([ID_A, ID_B, ID_C]);
    expect(store.currentVideo?.id).toBe(ID_C);
    expect(store.pendingVideoId).toBeNull();
  });

  it("lets the latest selection wait for its own draft confirmation", async () => {
    const secondDetail = deferred<VideoDetailInfo>();
    const lastConfirm = deferred<boolean>();
    const confirm = vi.fn()
      .mockReturnValueOnce(true)
      .mockReturnValueOnce(lastConfirm.promise);
    const store = useLibraryStore();
    store.setClient(clientDouble({
      getVideo: (id) => id === ID_B ? secondDetail.promise : Promise.resolve(detail(id)),
    }));
    store.currentVideo = detail(ID_A);
    store.registerGuardProbe("draft", () => true);
    store.setConfirm(confirm);
    const second = store.openVideo(ID_B);
    await flush();
    expect(store.pendingVideoId).toBe(ID_B);
    const last = store.openVideo(ID_C);
    secondDetail.resolve(detail(ID_B));
    await second;
    expect(store.currentVideo?.id).toBe(ID_A);
    lastConfirm.resolve(true);
    await last;
    expect(store.currentVideo?.id).toBe(ID_C);
  });

  it("rechecks drafts that appeared during video loading", async () => {
    const detailGate = deferred<VideoDetailInfo>();
    const store = useLibraryStore();
    store.setClient(clientDouble({ getVideo: () => detailGate.promise }));
    store.currentVideo = detail(ID_A);
    store.setConfirm(() => false);
    let dirty = false;
    store.registerGuardProbe("late-draft", () => dirty);
    const open = store.openVideo(ID_B);
    dirty = true;
    detailGate.resolve(detail(ID_B));
    await open;
    expect(store.currentVideo?.id).toBe(ID_A);
    expect(store.pendingVideoId).toBeNull();
  });

  it.each([createNetworkError(), createTimeoutError(3000)])(
    "previews favorite once and restores it after a $kind error", async (failure) => {
    const gate = deferred<VideoDetailInfo>();
    const store = useLibraryStore();
    const updateVideo = vi.fn(() => gate.promise);
    store.setClient(clientDouble({ updateVideo }));
    store.currentVideo = detail(ID_A);
    store.videos = [listItem(ID_A)];
    const first = store.toggleFavorite();
    await store.toggleFavorite();
    expect(updateVideo).toHaveBeenCalledTimes(1);
    expect(store.displayedVideo?.favorite).toBe(true);
    expect(store.visibleVideos[0].favorite).toBe(true);
    gate.reject(failure);
    await expect(first).rejects.toBe(failure);
    expect(store.displayedVideo?.favorite).toBe(false);
    expect(store.visibleVideos[0].favorite).toBe(false);
  });

  it("keeps a confirmed rename when an older list request finishes", async () => {
    const list = deferred<{ videos: VideoListItem[]; total: number }>();
    const write = deferred<VideoDetailInfo>();
    const store = useLibraryStore();
    store.setClient(clientDouble({ listAllVideos: () => list.promise, updateVideo: () => write.promise }));
    store.currentVideo = detail(ID_A, { translatedTitle: "舊譯名" });
    store.videos = [listItem(ID_A, { translatedTitle: "舊譯名" })];
    const refresh = store.refresh(undefined, { listOnly: true });
    const edit = store.updateVideo({ title: "暫時名稱" });
    expect(store.displayedVideo?.title).toBe("暫時名稱");
    expect(store.displayedVideo?.translatedTitle).toBeNull();
    expect(store.visibleVideos[0].translatedTitle).toBeNull();
    write.resolve(detail(ID_A, { title: "儲存後名稱" }));
    await edit;
    list.resolve({ videos: [listItem(ID_A)], total: 1 });
    await refresh;
    expect(store.visibleVideos[0].title).toBe("儲存後名稱");
  });

  it("updates folder membership after an ordering conflict", async () => {
    let changedOnServer = false;
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listFolders: async (archived) => ({ folders: archived ? [] : [folder("f-1")] }),
      listAllVideos: async () => ({
        videos: changedOnServer
          ? [listItem(ID_B, { folderId: "f-1" }), listItem(ID_C, { folderId: "f-1" })]
          : [listItem(ID_A, { folderId: "f-1" }), listItem(ID_B, { folderId: "f-1" })],
        total: 2,
      }),
      getFolderOrder: async () => changedOnServer
        ? { videos: [ID_C, ID_B], revision: 7 }
        : { videos: [ID_A, ID_B], revision: 6 },
      putFolderOrder: async () => {
        changedOnServer = true;
        throw createHttpError(409, { message: "資料夾已變更" });
      },
    }));
    await store.refresh(null);
    await expect(store.reorderVideo(ID_B, ID_A)).rejects.toBeTruthy();
    await flush();
    expect(store.visibleVideos.map((video) => video.id)).toEqual([ID_C, ID_B]);
    expect(store.folderOrderRevision).toBe(7);
  });

  it("filters already loaded rows on folder click and reads only its ordering", async () => {
    const order = deferred<FolderOrderInfo>();
    const listAllVideos = vi.fn(async () => ({
      videos: [listItem(ID_A), listItem(ID_B, { folderId: "f-2" })], total: 2,
    }));
    const getFolderOrder = vi.fn(async (id: string) => id === "f-2"
      ? order.promise
      : { videos: [ID_A], revision: 1 });
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listFolders: async (archived) => ({ folders: archived ? [] : [folder("f-1"), folder("f-2")] }),
      listAllVideos,
      getFolderOrder,
    }));
    await store.refresh(null);
    const pending = store.selectFolder("f-2");
    expect(store.visibleVideos.map((video) => video.id)).toEqual([ID_B]);
    expect(listAllVideos).toHaveBeenCalledTimes(1);
    order.resolve({ videos: [ID_B], revision: 2 });
    await pending;
    expect(store.folderOrderRevision).toBe(2);
  });
});
