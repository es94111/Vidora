import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import WorkspaceShell from "@/features/workspace/WorkspaceShell.vue";
import { useLibraryStore } from "@/stores/library";
import { useSessionStore } from "@/stores/session";
import { useToast } from "@/composables/useToast";
import type { WorkspaceLibraryClient } from "@/api/clients/workspace";
import type { FolderListItem, VideoDetailInfo, VideoListItem } from "@/api/types";
import { installMediaStubEnv, type MediaStubEnv } from "../player/helpers";

// W07 shell behaviour: P03/X09 (<video> identity across panel toggles, list
// updates and theme changes), L09 (delete/replace release the old source via
// the stage cleanup seam), §1.4.10 (no processing progress above the player),
// the W08 upload placeholders and the 處理工作 entry placeholder.

const ID_A = "aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa";
const ID_B = "bbbbbbbb-1111-4222-8333-bbbbbbbbbbbb";

let wrappers: VueWrapper[] = [];
let pinia = createPinia();
let media: MediaStubEnv;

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
    id, name: `資料夾 ${id}`, archived: false, videoCount: 0,
    playableCount: null, totalDurationMs: null, mediaSizeBytes: null, updatedAt: null,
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
    deleteFolder: async () => ({ name: "x", videoCount: 0 }),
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

function mountShell(): VueWrapper {
  const wrapper = mount(WorkspaceShell, {
    props: { loadEngine: () => Promise.resolve() },
    global: { plugins: [pinia], stubs: { teleport: true } },
  });
  wrappers.push(wrapper);
  return wrapper;
}

beforeEach(() => {
  wrappers = [];
  pinia = createPinia();
  setActivePinia(pinia);
  media = installMediaStubEnv();
  useToast().clear();
  window.localStorage.clear();
  window.history.replaceState(null, "", "/workspace");
  const session = useSessionStore();
  session.info = {
    authenticated: true,
    email: "owner@vidora.test",
    displayName: "Owner",
    authEnabled: true,
    adminRole: false,
  };
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  media.restore();
  document.body.innerHTML = "";
});

describe("features/workspace/WorkspaceShell — player node stability (P03/X09)", () => {
  it("never re-creates the <video> across panel toggles, list updates and theme changes", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    const wrapper = mountShell();
    store.currentVideo = detail(ID_A, {
      playerMedia: { videoId: ID_A, mediaKey: "key-a", playback: null },
    });
    await flushPromises();

    const video = wrapper.get("video[data-testid='player-video']").element as HTMLVideoElement;
    media.configure(video, { currentTime: 42, paused: false, volume: 0.4, playbackRate: 1.5 });
    expect(video.getAttribute("src")).toContain("v=key-a");

    // 1) open + close a tool panel
    await wrapper.get('[data-panel-id="jobs"]').trigger("click");
    await flushPromises();
    await wrapper.get(".vidora-dialog-close").trigger("click");
    await flushPromises();

    // 2) list updates (rows move and re-render)
    store.videos = [listItem(ID_A), listItem(ID_B)];
    await flushPromises();
    store.videos = [listItem(ID_B), listItem(ID_A)];
    await flushPromises();

    // 3) theme change
    await wrapper.get(".theme-toggle").trigger("click");
    await flushPromises();

    const after = wrapper.get("video[data-testid='player-video']").element as HTMLVideoElement;
    expect(after).toBe(video); // same DOM node (X09)
    const state = media.state(video);
    expect(state.currentTime).toBe(42);
    expect(state.paused).toBe(false);
    expect(state.volume).toBe(0.4);
    expect(state.playbackRate).toBe(1.5);
  });

  it("keeps the video node when switching videos and swaps only the source", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    const wrapper = mountShell();
    store.currentVideo = detail(ID_A, {
      playerMedia: { videoId: ID_A, mediaKey: "key-a", playback: null },
    });
    await flushPromises();
    const video = wrapper.get("video[data-testid='player-video']").element as HTMLVideoElement;

    store.currentVideo = detail(ID_B, {
      playerMedia: { videoId: ID_B, mediaKey: "key-b", playback: null },
    });
    await flushPromises();
    expect(wrapper.get("video[data-testid='player-video']").element).toBe(video);
    expect(video.getAttribute("src")).toContain("v=key-b");
  });
});

describe("features/workspace/WorkspaceShell — L09 delete / source replace", () => {
  it("releases the old media source after a successful delete", async () => {
    const deleted: string[] = [];
    const store = useLibraryStore();
    store.setClient(clientDouble({
      deleteVideo: async (id) => {
        deleted.push(id);
      },
    }));
    store.setConfirm(() => true);
    const wrapper = mountShell();
    store.currentVideo = detail(ID_A, { title: "教材" });
    await flushPromises();
    const video = wrapper.get("video[data-testid='player-video']").element as HTMLVideoElement;
    expect(video.getAttribute("src")).not.toBeNull();

    await wrapper.get("#deleteVideoButton").trigger("click");
    await flushPromises();
    expect(deleted).toEqual([ID_A]);
    // Success → stage cleanup seam ran → the old source is gone (L09).
    expect(video.getAttribute("src")).toBeNull();
    expect(useToast().toasts.value.map((item) => item.message)).toContain("影片已刪除");
  });

  it("swaps to the replacement source without rebuilding the media node", async () => {
    let replaced = false;
    const sourceFor = (id: string, mediaKey: string): VideoDetailInfo => ({
      ...detail(id, { sourceUrl: "https://example.test/v", mediaKey }),
      mediaKey,
      playerMedia: { videoId: id, mediaKey, playback: null },
    });
    const store = useLibraryStore();
    store.setClient(clientDouble({
      listFolders: async () => ({ folders: [folder("f-1")] }),
      listAllVideos: async () => ({ videos: [listItem(ID_A)], total: 1 }),
      getVideo: async (id) => sourceFor(id, replaced ? "key-b" : "key-a"),
      refetchVideo: async (id) => {
        replaced = true;
        return sourceFor(id, "key-b");
      },
    }));
    store.setConfirm(() => true);
    const wrapper = mountShell();
    store.currentVideo = sourceFor(ID_A, "key-a");
    await flushPromises();
    const video = wrapper.get("video[data-testid='player-video']").element as HTMLVideoElement;
    expect(video.getAttribute("src")).toContain("v=key-a");

    await wrapper.get("#refetchVideoButton").trigger("click");
    await flushPromises();
    await flushPromises();
    expect(replaced).toBe(true);
    expect(wrapper.get("video[data-testid='player-video']").element).toBe(video);
    expect(video.getAttribute("src")).toContain("v=key-b");
    expect(useToast().toasts.value.map((item) => item.message)).toContain("影片已重新取得");
  });
});

describe("features/workspace/WorkspaceShell — entries and copy", () => {
  it("opens the 新增影片 dialog from the upload/import entries (W08)", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    const wrapper = mountShell();
    const newVideo = wrapper.get("#newVideoButton");
    // The W07 disabled placeholder is gone — the entry is live.
    expect(newVideo.attributes("disabled")).toBeUndefined();
    expect(newVideo.attributes("title") ?? "").not.toContain("W08");
    const emptyActions = wrapper.findAll(".empty-actions-row button");
    expect(emptyActions).toHaveLength(2);
    for (const button of emptyActions) {
      expect(button.attributes("disabled")).toBeUndefined();
    }

    await newVideo.trigger("click");
    await flushPromises();
    expect(wrapper.find("#videoUrlInput").exists()).toBe(true);
  });

  it("opens the 處理工作 entry and keeps progress off the player (§1.4.10)", async () => {
    const originalFetch = globalThis.fetch;
    globalThis.fetch = (async (input: string | URL | Request) => {
      const path = new URL(String(input), "http://localhost/workspace").pathname;
      return {
        ok: true,
        status: 200,
        headers: { get: () => "application/json" },
        text: async () => JSON.stringify(path === "/api/jobs" ? { jobs: [] } : {}),
        blob: async () => new Blob(),
        json: async () => (path === "/api/jobs" ? { jobs: [] } : {}),
      };
    }) as unknown as typeof globalThis.fetch;
    try {
      // Both service keys are configured, so the standing note applies.
      useSessionStore().capabilities = {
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
      const store = useLibraryStore();
      store.setClient(clientDouble());
      const wrapper = mountShell();
      const tile = wrapper.get('[data-panel-id="jobs"]');
      expect(tile.text()).toBe("處理工作");

      await tile.trigger("click");
      await flushPromises();
      expect(wrapper.text()).toContain("關閉頁面後，工作仍會繼續執行。");
      expect(wrapper.text()).toContain("目前沒有工作紀錄。");

      // The study area never grows processing progress copy (§1.4.10).
      const study = wrapper.get(".study-content").text();
      expect(study).not.toMatch(/排隊中|處理中|工作進度|進度/);
    } finally {
      globalThis.fetch = originalFetch;
    }
  });

  it("renders a panel registered by a standalone file (extension proof)", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    const wrapper = mountShell();
    // Importing the standalone panel file is the whole registration step.
    const fixture = await import("./fixtures/fakePanel");
    await flushPromises();
    const tile = wrapper.get('[data-panel-id="fake-tool"]');
    expect(tile.text()).toContain("假工具");
    await tile.trigger("click");
    await flushPromises();
    await flushPromises();
    expect(wrapper.find('[data-testid="fake-panel"]').exists()).toBe(true);
    expect(wrapper.text()).toContain("假面板內容");
    fixture.unregisterFakePanel();
  });

  it("shows the legacy empty-state and title copy verbatim", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    const wrapper = mountShell();
    expect(wrapper.get("#emptyState").text()).toContain("今天，想學點什麼？");
    expect(wrapper.get("#emptyState").text()).toContain("不會自動開啟影片，學習步調由你決定。");
    expect(wrapper.get("#studyView").attributes("hidden")).toBeDefined();

    store.currentVideo = detail(ID_A, {
      title: "原文標題很長",
      translatedTitle: "翻譯標題",
    });
    await flushPromises();
    expect(wrapper.get("#videoTitle").text()).toBe("翻譯標題");
    expect(wrapper.get("#videoOriginalTitle").text()).toBe("原文：原文標題很長");
    expect(wrapper.get("#breadcrumbTitle").text()).toBe("翻譯標題（原文：原文標題很長）");
    expect(wrapper.get("#emptyState").attributes("hidden")).toBeDefined();
    expect(wrapper.get("#studyView").attributes("hidden")).toBeUndefined();
  });
});
