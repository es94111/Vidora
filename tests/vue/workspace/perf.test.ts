import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import VideoList from "@/features/library/VideoList.vue";
import { useLibraryStore } from "@/stores/library";
import type { WorkspaceLibraryClient } from "@/api/clients/workspace";
import type { VideoListItem } from "@/api/types";

// L10 baseline (計畫 10.5/L10、X25): the library renders 1,000 rows as a plain
// list — virtualization is deliberately deferred (its keyboard/selection
// semantics need real-browser verification first). This test measures the
// simple-list numbers so the trade-off stays evidence-based: render, sort and
// batch-selection time are bounded loosely (jsdom ≈ worst case) and the
// measured values go into the W07 report.

const COUNT = 1000;

function row(index: number): VideoListItem {
  return {
    id: `vid-${String(index).padStart(4, "0")}`,
    title: `影片 ${index}`,
    translatedTitle: index % 2 === 0 ? `翻譯 ${index}` : null,
    filename: "clip.mp4",
    folderId: "f-1",
    hasMedia: true,
    durationMs: 600_000,
    mediaSizeBytes: 2048,
    mediaKey: `key-${index}`,
    lastPlayedMs: index % 3 === 0 ? 30_000 : 0,
    favorite: index % 5 === 0,
    sourceUrl: null,
    tags: index % 7 === 0 ? ["ml"] : [],
    currentSubtitleRevision: null,
    segmentCount: 0,
  };
}

function clientDouble(rows: VideoListItem[]): WorkspaceLibraryClient {
  return {
    getSession: async () => ({ authenticated: true, email: "a@b.c", displayName: null, authEnabled: true, adminRole: false }),
    getConfig: async () => ({
      searchLabel: null, webSearchAvailable: false, googleSearchAvailable: false,
      visionAvailable: false, aiAvailable: false, transcriptionAvailable: false,
      maxUploadBytes: null, uploadChunkBytes: null, version: null, buildCommit: null,
    }),
    listVideos: async () => ({ videos: rows, total: rows.length }),
    listFolders: async () => ({ folders: [] }),
    getVideoJob: async () => null,
    logout: async () => undefined,
    getVideo: async () => {
      throw new Error("not used");
    },
    listAllVideos: async () => ({ videos: rows, total: rows.length }),
    createFolder: async () => {
      throw new Error("not used");
    },
    updateFolder: async () => undefined,
    deleteFolder: async () => {
      throw new Error("not used");
    },
    getFolderOrder: async () => ({ videos: rows.map((item) => item.id), revision: 1 }),
    putFolderOrder: async () => undefined,
    listMoveUndos: async () => [],
    undoMove: async () => undefined,
    moveVideos: async () => undefined,
    updateVideo: async () => {
      throw new Error("not used");
    },
    deleteVideo: async () => undefined,
    refetchVideo: async () => {
      throw new Error("not used");
    },
  };
}

let wrappers: VueWrapper[] = [];
let pinia = createPinia();

beforeEach(() => {
  wrappers = [];
  pinia = createPinia();
  setActivePinia(pinia);
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
});

describe("features/library performance (L10 baseline, 1,000 videos)", () => {
  it("renders, re-sorts and batch-selects 1,000 rows within the baseline", async () => {
    const rows = Array.from({ length: COUNT }, (_, index) => row(index));
    const store = useLibraryStore();
    store.setClient(clientDouble(rows));
    store.currentFolderId = "f-1";
    await store.refresh(null);
    expect(store.videos).toHaveLength(COUNT);

    // 1) mount + render every row (plain list, stable keys).
    const startRender = performance.now();
    const wrapper = mount(VideoList, { global: { plugins: [pinia] } });
    wrappers.push(wrapper);
    await flushPromises();
    const renderMs = performance.now() - startRender;
    expect(wrapper.findAll(".library-video-row")).toHaveLength(COUNT);

    // 2) re-sort (folder order reversal) → computed + DOM re-patch.
    const startSort = performance.now();
    store.folderOrder = [...store.folderOrder].reverse();
    await flushPromises();
    const sortMs = performance.now() - startSort;

    // 3) batch selection over every row.
    const startSelect = performance.now();
    for (const video of store.visibleVideos) store.toggleVideoSelection(video.id);
    const selectMs = performance.now() - startSelect;
    expect(store.selectionCount).toBe(COUNT);

    const measurement = `L10 1000-row baseline: render ${renderMs.toFixed(0)}ms, re-sort ${sortMs.toFixed(0)}ms, select ${selectMs.toFixed(0)}ms`;
    // Loose bounds: jsdom is the pessimistic environment and the point of the
    // baseline is to catch regressions of orders of magnitude (L10/X25).
    expect(renderMs, measurement).toBeLessThan(15_000);
    expect(sortMs, measurement).toBeLessThan(3_000);
    expect(selectMs, measurement).toBeLessThan(3_000);
  });
});
