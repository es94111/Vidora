import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { WORKSPACE_CONFIRM, type WorkspaceConfirm } from "@/features/workspace/confirmation";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import WorkspaceShell from "@/features/workspace/WorkspaceShell.vue";
import { useLibraryStore } from "@/stores/library";
import { useChaptersStore } from "@/stores/chapters";
import ControlsHost from "@/features/player/ControlsHost.vue";
import { useSessionStore } from "@/stores/session";
import { useToast } from "@/composables/useToast";
import VideoTagsDialog from "@/features/library/VideoTagsDialog.vue";
import AudioExportDialog from "@/features/audio/AudioExportDialog.vue";
import StudyNotesShelf from "@/features/notes/StudyNotesShelf.vue";
import ReportProblemDialog from "@/features/feedback/ReportProblemDialog.vue";
import RenameVideoDialog from "@/features/workspace/RenameVideoDialog.vue";
import { useStudyNotesStore } from "@/stores/studyNotes";
import type { StudyNotesClient } from "@/features/notes/client";
import {
  WORKSPACE_ASSISTANT_WIDTH_KEY,
  WORKSPACE_SIDEBAR_COLLAPSED_KEY,
  WORKSPACE_SIDEBAR_WIDTH_KEY,
} from "@/features/workspace/layoutPreferences";
import { createWorkspaceClient, type WorkspaceLibraryClient } from "@/api/clients/workspace";
import { decodeVideoDetail, type FolderListItem, type VideoDetailInfo, type VideoListItem } from "@/api/types";
import { REPROCESS_COPY } from "@/features/captions/reprocess";
import { decodePlayerMedia } from "@/features/player/playback";
import { deferred, installMediaStubEnv, type MediaStubEnv } from "../player/helpers";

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

function studyNotesClientDouble(): StudyNotesClient {
  return {
    list: async () => [],
    create: async (videoId, input) => ({
      id: 1, videoId, ...input, createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z",
    }),
    update: async (videoId, _noteId, input) => ({
      id: 1, videoId, ...input, createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z",
    }),
    delete: async () => undefined,
  };
}

function mountShell(attachToDocument = false, confirm: WorkspaceConfirm = () => false): VueWrapper {
  const wrapper = mount(WorkspaceShell, {
    props: { loadEngine: () => Promise.resolve() },
    global: { plugins: [pinia], stubs: { teleport: true }, provide: { [WORKSPACE_CONFIRM]: confirm } },
    ...(attachToDocument ? { attachTo: document.body } : {}),
  });
  wrappers.push(wrapper);
  return wrapper;
}

beforeEach(() => {
  wrappers = [];
  pinia = createPinia();
  setActivePinia(pinia);
  media = installMediaStubEnv();
  // jsdom evaluates media queries against its own viewport; use the test width.
  vi.stubGlobal("matchMedia", (media: string) => Object.assign(new EventTarget(), {
    media,
    matches: media === "(max-width: 980px)" && window.innerWidth <= 980,
  }));
  useToast().clear();
  useStudyNotesStore().setClient(studyNotesClientDouble());
  Object.defineProperty(window, "innerWidth", { configurable: true, value: 1024 });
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
  vi.unstubAllGlobals();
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

    // 1) open + close a tool panel from More
    await wrapper.get("#moreMenuButton").trigger("click");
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
    await wrapper.get("#moreMenuButton").trigger("click");
    await wrapper.get("#workspaceAppearanceButton").trigger("click");
    await vi.waitFor(() => expect(wrapper.find(".workspace-choice-button").exists()).toBe(true));
    await wrapper.get('.workspace-choice-button[aria-pressed="false"]').trigger("click");
    await wrapper.get(".timezone-toggle select").setValue("UTC");
    await wrapper.get(".vidora-dialog-close").trigger("click");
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
  it("waits for AI capabilities before letting the player process a saved audio file", async () => {
    const library = useLibraryStore();
    const client = clientDouble();
    library.setClient(client);
    const config = await client.getConfig();
    const pending = deferred<typeof config>();
    await useSessionStore().load({
      ...createWorkspaceClient(),
      getSession: client.getSession,
      getConfig: () => pending.promise,
    }, { waitForCapabilities: false });

    const wrapper = mountShell();
    library.currentVideo = detail(ID_A, {
      filename: "recording.m4a",
      playerMedia: decodePlayerMedia({
        id: ID_A, media_key: "key-a", playback: {
          state: "ready", webm_url: "/media/recording",
          background: { image_url: "/static/audio-backgrounds/misty-lake.webp" },
        },
      }),
    });
    await flushPromises();

    const start = wrapper.get(`button[title="${REPROCESS_COPY.readyTitle}"]`).element as HTMLButtonElement;
    expect(start.disabled).toBe(true);
    pending.resolve({ ...config, aiAvailable: true, transcriptionAvailable: true });
    await flushPromises();
    expect(start.disabled).toBe(false);
  });

  it("offers to process an audio file only until it has a transcript", async () => {
    const library = useLibraryStore();
    library.setClient(clientDouble());
    const wrapper = mountShell();
    // The server counts the lines in the list of videos, not in the detail of one.
    const recording = {
      id: ID_A, title: "錄音", has_media: true, media_key: "key-a", media_kind: "audio", segments: [] as unknown[],
      playback: { state: "ready", webm_url: "/media/recording", background: { image_url: "/static/audio-backgrounds/misty-lake.webp" } },
    };
    library.currentVideo = decodeVideoDetail(recording);
    await flushPromises();
    expect(wrapper.find(".processing-settings").exists()).toBe(true);
    recording.segments = [{ id: "s0", start_ms: 0, end_ms: 4_000, source_text: "今天談賽局理論", translated_text: "" }];
    library.currentVideo = decodeVideoDetail(recording);
    await flushPromises();
    expect(wrapper.find(".processing-settings").exists()).toBe(false);
    // On the black frame of the player its label could not be read.
    expect(wrapper.get(".caption-display-actions").text()).toContain("背景圖");
  });

  it("protects the new-folder name while the form is open", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    const wrapper = mountShell();
    await wrapper.get("#newFolderButton").trigger("click");
    expect(store.guardActive()).toBe(false);
    await wrapper.get("#newFolderName").setValue("尚未建立的資料夾");
    expect(store.guardActive("draft")).toBe(true);
    await wrapper.get(".workspace-dialog-form .outline-button").trigger("click");
    expect(store.guardActive()).toBe(false);
  });

  it("opens the 新增影片 dialog from the upload/import entries (W08)", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    const wrapper = mountShell();
    const newVideo = wrapper.get("#newVideoButton");
    // The W07 disabled placeholder is gone — the entry is live.
    expect(newVideo.attributes("disabled")).toBeUndefined();
    expect(newVideo.attributes("title") ?? "").not.toContain("W08");
    const emptyActions = wrapper.findAll(".empty-actions-row > button");
    expect(emptyActions).toHaveLength(2);
    for (const button of emptyActions) {
      expect(button.attributes("disabled")).toBeUndefined();
    }

    await newVideo.trigger("click");
    await vi.waitFor(() => expect(wrapper.find("#videoUrlInput").exists()).toBe(true));
  });

  it("keeps global tools and account actions available without a selected video", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    const wrapper = mountShell();
    const toolIds = ["jobs", "subtitles", "caption-settings", "subtitle-layout", "glossary", "chapters", "reading"];

    for (const id of toolIds) {
      expect(wrapper.find(`.sidebar [data-panel-id="${id}"]`).exists()).toBe(false);
    }
    expect(wrapper.find("#moreMenuButton").exists()).toBe(false);
    expect(wrapper.get(".session-actions").attributes("aria-label")).toBe("帳號選項");
    expect(wrapper.get(".session-actions a[href='/history']").text()).toContain("觀看紀錄");
    expect(wrapper.find("#logoutButton").exists()).toBe(true);
    expect(wrapper.find(".session-actions .session-action-security").text()).toContain("帳號安全");

    await wrapper.get("#workspaceEmptyMoreButton").trigger("click");
    const menu = wrapper.get("#workspaceEmptyMoreMenu");
    expect(menu.attributes("hidden")).toBeUndefined();
    expect(menu.findAll("button[data-panel-id]").map((item) => item.attributes("data-panel-id"))).toEqual(["jobs", "personal-dictionaries"]);
    expect(menu.get('[aria-label="顯示與支援"]').text()).toContain("外觀設定鍵盤快捷鍵回報問題");

    await menu.get('[data-panel-id="jobs"]').trigger("click");
    await flushPromises();
    expect(wrapper.find('[data-testid="job-center-panel"]').exists()).toBe(true);
    expect(wrapper.get("#workspaceEmptyMoreButton").attributes("aria-expanded")).toBe("false");
  });

  it("groups selected-video actions and opens subtitle styling from the caption row", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentVideo = detail(ID_A);
    const wrapper = mountShell();
    await flushPromises();
    await wrapper.get("#moreMenuButton").trigger("click");
    const menu = wrapper.get("#workspaceMoreMenu");
    expect(menu.findAll("h2").map((heading) => heading.text())).toEqual([
      "影片管理", "字幕工具", "學習與處理", "匯出與下載", "顯示與支援",
    ]);
    expect(menu.find('[data-panel-id="caption-settings"]').exists()).toBe(false);
    expect(menu.find("#readingButton").exists()).toBe(false);
    const readingButton = wrapper.get(".workspace-toolbar #readingButton");
    expect(readingButton.text()).toBe("閱讀模式");
    await readingButton.trigger("click");
    await vi.waitFor(() => expect(wrapper.find('[data-testid="reading-panel"]').exists()).toBe(true));
    await wrapper.get('[aria-label="關閉對話框"]').trigger("click");
    const captionBar = wrapper.get('[data-testid="workspace-caption-bar"]');
    expect(captionBar.findAll("[data-caption-mode]").map((button) => button.text())).toEqual(["無", "中文", "雙語"]);
    await captionBar.get(".caption-style-button").trigger("click");
    await vi.waitFor(() => expect(wrapper.find('[data-testid="caption-settings"]').exists()).toBe(true));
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
      await wrapper.get("#workspaceEmptyMoreButton").trigger("click");
      const menuButton = wrapper.get('[data-panel-id="jobs"]');
      expect(menuButton.text()).toBe("處理工作");

      await menuButton.trigger("click");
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

describe("features/workspace/WorkspaceShell — workspace shell integrations", () => {
  it("routes the library add-video event to the existing upload flow", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    const wrapper = mountShell();

    await wrapper.get(".library-add-video").trigger("click");
    await flushPromises();
    expect(wrapper.find("#videoUrlInput").exists()).toBe(true);
  });

  it("provides a compact mobile header with unique library and add-video controls", async () => {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 390 });
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentVideo = detail(ID_A, { title: "手機上的課程" });
    const wrapper = mountShell(true);
    await flushPromises();
    const video = wrapper.get("video[data-testid='player-video']").element;

    expect(wrapper.findAll("#mobileLibraryButton")).toHaveLength(1);
    expect(wrapper.findAll("#mobileAddVideoButton")).toHaveLength(1);
    expect(wrapper.findAll("#newVideoButton")).toHaveLength(1);
    expect(wrapper.get(".workspace-mobile-title").text()).toBe("手機上的課程");
    expect(wrapper.findAll("#shareVideoButton")).toHaveLength(1);

    await wrapper.get("#mobileAddVideoButton").trigger("click");
    await flushPromises();
    expect(wrapper.find("#videoUrlInput").exists()).toBe(true);
    expect(wrapper.get("video[data-testid='player-video']").element).toBe(video);
  });

  it("groups safe source links and tag editing in the More menu", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentVideo = detail(ID_A, { sourceUrl: "https://source.example/watch?v=1" });
    const wrapper = mountShell(true);

    await wrapper.get("#moreMenuButton").trigger("click");
    const menu = wrapper.get("#workspaceMoreMenu");
    expect(menu.attributes("hidden")).toBeUndefined();
    expect(wrapper.findAll("#shareVideoButton")).toHaveLength(1);
    expect(menu.find("#shareCurrentVideoButton").exists()).toBe(true);
    const sourceLink = wrapper.get("#workspaceMoreMenu a[target='_blank']");
    expect(sourceLink.attributes("href")).toBe("https://source.example/watch?v=1");
    expect(sourceLink.attributes("rel")).toBe("noopener noreferrer");

    await wrapper.get("#editVideoTagsButton").trigger("click");
    await flushPromises();
    const openTagsDialog = wrapper.findAllComponents(VideoTagsDialog)
      .find((dialog) => dialog.props("open"));
    expect(openTagsDialog).toBeDefined();
    expect(openTagsDialog?.props("videoId")).toBe(ID_A);
    await openTagsDialog?.get(".video-tags-actions .text-button").trigger("click");
    await flushPromises();
    expect(openTagsDialog?.props("open")).toBe(false);
    expect(document.activeElement).toBe(wrapper.get("#moreMenuButton").element);
  });

  it("opens audio export for the selected video without shell-owned request logic", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentVideo = detail(ID_A);
    const wrapper = mountShell();

    await wrapper.get("#moreMenuButton").trigger("click");
    expect(wrapper.get("#audioExportButton").text()).toContain("MP3/M4A");
    await wrapper.get("#audioExportButton").trigger("click");
    store.currentVideo = detail(ID_B);
    await vi.waitFor(() => expect(wrapper.findComponent(AudioExportDialog).exists()).toBe(true));

    const dialog = wrapper.findComponent(AudioExportDialog);
    expect(dialog.props()).toMatchObject({ open: true, videoId: ID_A });
    expect(dialog.props("client")).toBeDefined();
  });

  it("opens the problem report from More and respects its discard guard", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentVideo = detail(ID_A);
    const confirm = vi.fn(async () => false).mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    const wrapper = mountShell(true, confirm);

    await wrapper.get("#moreMenuButton").trigger("click");
    await wrapper.get("#reportProblemButton").trigger("click");
    await vi.waitFor(() => expect(wrapper.findComponent(ReportProblemDialog).exists()).toBe(true));
    const dialog = wrapper.findComponent(ReportProblemDialog);
    expect(dialog.props("open")).toBe(true);
    expect(wrapper.get("#moreMenuButton").attributes("aria-expanded")).toBe("false");
    await dialog.get(".problem-report__field textarea").setValue("保留這份未送出的問題描述");
    await dialog.get(".problem-report__cancel").trigger("click");
    expect(confirm).toHaveBeenCalledWith("這份問題回報還沒送出。", expect.objectContaining({ label: "放棄回報" }));
    expect(dialog.props("open")).toBe(true);
    expect((dialog.get(".problem-report__field textarea").element as HTMLTextAreaElement).value)
      .toBe("保留這份未送出的問題描述");

    await dialog.get(".problem-report__cancel").trigger("click");
    await flushPromises();
    expect(dialog.props("open")).toBe(false);
    expect(document.activeElement).toBe(wrapper.get("#moreMenuButton").element);

    await wrapper.get("#moreMenuButton").trigger("click");
    await wrapper.get("#reportProblemButton").trigger("click");
    expect(dialog.props("open")).toBe(true);
    expect((dialog.get(".problem-report__field textarea").element as HTMLTextAreaElement).value).toBe("");
  });

  it("syncs study-note playhead and seeks through the persistent player", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentVideo = detail(ID_A);
    const notes = useStudyNotesStore();
    const wrapper = mountShell();
    await flushPromises();

    expect(wrapper.findComponent(StudyNotesShelf).exists()).toBe(true);
    const video = wrapper.get("video[data-testid='player-video']").element as HTMLVideoElement;
    media.configure(video, { currentTime: 12.345, duration: 600 });
    video.dispatchEvent(new Event("timeupdate"));
    expect(notes.playheadMs).toBe(12_345);

    notes.seekToMs(45_000);
    expect(media.state(video).currentTime).toBe(45);
  });

  it("does not expose unsafe or relative source URLs", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentVideo = detail(ID_A, { sourceUrl: "javascript:alert(1)" });
    const wrapper = mountShell();
    await wrapper.get("#moreMenuButton").trigger("click");
    expect(wrapper.find("#workspaceMoreMenu a[target='_blank']").exists()).toBe(false);

    store.currentVideo = detail(ID_B, { sourceUrl: "/watch/relative" });
    await flushPromises();
    await wrapper.get("#moreMenuButton").trigger("click");
    expect(wrapper.find("#workspaceMoreMenu a[target='_blank']").exists()).toBe(false);
  });

  it("renames the captured video even if the selected video changes", async () => {
    const updates: Array<{ id: string; values: unknown }> = [];
    const store = useLibraryStore();
    store.setClient(clientDouble({
      updateVideo: async (id, values) => {
        updates.push({ id, values });
        return detail(id, values);
      },
    }));
    store.currentVideo = detail(ID_A, { title: "原始名稱" });
    const wrapper = mountShell();
    await wrapper.get("#moreMenuButton").trigger("click");
    await wrapper.get("#renameVideoButton").trigger("click");
    await vi.waitFor(() => expect(wrapper.find("#renameVideoTitle").exists()).toBe(true));
    await wrapper.get("#renameVideoTitle").setValue("新名稱");
    store.currentVideo = detail(ID_B, { title: "另一部影片" });

    await wrapper.get(".workspace-dialog-form").trigger("submit");
    await flushPromises();
    expect(updates).toEqual([{ id: ID_A, values: { title: "新名稱" } }]);
    expect(store.currentVideo?.id).toBe(ID_B);
    expect(store.currentVideo?.title).toBe("另一部影片");
  });

  it("keeps a saving rename open and ignores stale saves after changing targets", async () => {
    const store = useLibraryStore();
    let resolveFirst!: () => void;
    let resolveSecond!: () => void;
    const firstSave = new Promise<void>((resolve) => { resolveFirst = resolve; });
    const secondSave = new Promise<void>((resolve) => { resolveSecond = resolve; });
    const update = vi.spyOn(store, "updateVideo")
      .mockReturnValueOnce(firstSave)
      .mockReturnValueOnce(secondSave);
    const wrapper = mount(RenameVideoDialog, {
      props: { open: true, videoId: ID_A, videoTitle: "影片 A" },
      global: { plugins: [pinia], stubs: { teleport: true } },
      attachTo: document.body,
    });
    wrappers.push(wrapper);
    await flushPromises();

    await wrapper.get("#renameVideoTitle").setValue("本機草稿");
    await wrapper.setProps({ videoTitle: "伺服器更新的標題" });
    expect((wrapper.get("#renameVideoTitle").element as HTMLInputElement).value).toBe("本機草稿");
    await wrapper.get(".workspace-dialog-form").trigger("submit");
    await flushPromises();
    await wrapper.get(".workspace-dialog-form").trigger("submit");
    await wrapper.get(".vidora-dialog-close").trigger("click");
    await wrapper.get(".vidora-dialog-backdrop").trigger("keydown", { key: "Escape" });
    expect(update).toHaveBeenCalledTimes(1);
    expect(wrapper.emitted("request-close")).toBeUndefined();
    expect((wrapper.get("#renameVideoTitle").element as HTMLInputElement).disabled).toBe(true);

    await wrapper.setProps({ videoId: ID_B, videoTitle: "影片 B" });
    await flushPromises();
    expect((wrapper.get("#renameVideoTitle").element as HTMLInputElement).value).toBe("影片 B");
    await wrapper.get("#renameVideoTitle").setValue("影片 B 新名稱");
    await wrapper.get(".workspace-dialog-form").trigger("submit");
    await flushPromises();
    expect(update).toHaveBeenCalledTimes(2);

    resolveFirst();
    await flushPromises();
    expect((wrapper.get("#renameVideoTitle").element as HTMLInputElement).disabled).toBe(true);
    expect(wrapper.emitted("saved")).toBeUndefined();

    resolveSecond();
    await flushPromises();
    expect(wrapper.emitted("saved")).toHaveLength(1);
  });

  it("keeps Ask AI mounted with its draft after closing and reopening the dock", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentVideo = detail(ID_A);
    const wrapper = mountShell();

    await wrapper.get("#askAiToggleButton").trigger("click");
    await vi.dynamicImportSettled();
    await flushPromises();
    const input = wrapper.get('[data-testid="ask-input"]');
    const inputNode = input.element;
    await input.setValue("保留這段草稿");
    await wrapper.get('[data-testid="ask-close"]').trigger("click");
    await flushPromises();
    expect(wrapper.get("#workspaceAskDock").attributes("aria-hidden")).toBe("true");
    expect(wrapper.get('[data-testid="ask-input"]').element).toBe(inputNode);

    await wrapper.get("#askAiToggleButton").trigger("click");
    await flushPromises();
    expect(wrapper.get('[data-testid="ask-input"]').element).toBe(inputNode);
    expect((inputNode as HTMLTextAreaElement).value).toBe("保留這段草稿");
  });

  it("clamps and persists keyboard-resized library and Ask AI panels", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentVideo = detail(ID_A);
    const wrapper = mountShell();
    const sidebarHandle = wrapper.get('[data-testid="sidebar-resize-handle"]');

    await sidebarHandle.trigger("keydown", { key: "ArrowRight" });
    expect(sidebarHandle.attributes("aria-valuenow")).toBe("290");
    expect(window.localStorage.getItem(WORKSPACE_SIDEBAR_WIDTH_KEY)).toBe("290");
    await sidebarHandle.trigger("keydown", { key: "Home" });
    expect(sidebarHandle.attributes("aria-valuenow")).toBe("260");
    await sidebarHandle.trigger("keydown", { key: "End" });
    expect(sidebarHandle.attributes("aria-valuenow")).toBe("560");

    await wrapper.get("#askAiToggleButton").trigger("click");
    await flushPromises();
    const askHandle = wrapper.get('[data-testid="assistant-resize-handle"]');
    await askHandle.trigger("keydown", { key: "ArrowLeft" });
    expect(askHandle.attributes("aria-valuenow")).toBe("410");
    expect(window.localStorage.getItem(WORKSPACE_ASSISTANT_WIDTH_KEY)).toBe("410");
    await askHandle.trigger("keydown", { key: "End" });
    expect(askHandle.attributes("aria-valuenow")).toBe("600");
  });

  it("implements the slash search shortcut on desktop and mobile with exclusions", async () => {
    window.localStorage.setItem(WORKSPACE_SIDEBAR_COLLAPSED_KEY, "1");
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentVideo = detail(ID_A);
    const desktop = mountShell(true);

    const input = desktop.get("#librarySearch").element as HTMLInputElement;
    const typedSlash = new KeyboardEvent("keydown", { key: "/", bubbles: true, cancelable: true });
    input.dispatchEvent(typedSlash);
    expect(typedSlash.defaultPrevented).toBe(false);
    expect(desktop.get("#appShell").classes()).toContain("sidebar-collapsed");

    const modifiedSlash = new KeyboardEvent("keydown", {
      key: "/", ctrlKey: true, bubbles: true, cancelable: true,
    });
    document.dispatchEvent(modifiedSlash);
    expect(modifiedSlash.defaultPrevented).toBe(false);
    const composingSlash = new KeyboardEvent("keydown", { key: "/", bubbles: true, cancelable: true });
    Object.defineProperty(composingSlash, "isComposing", { value: true });
    document.dispatchEvent(composingSlash);
    expect(composingSlash.defaultPrevented).toBe(false);

    const desktopSlash = new KeyboardEvent("keydown", { key: "/", bubbles: true, cancelable: true });
    document.dispatchEvent(desktopSlash);
    await flushPromises();
    expect(desktopSlash.defaultPrevented).toBe(true);
    expect(desktop.get("#appShell").classes()).not.toContain("sidebar-collapsed");
    expect(document.activeElement).toBe(input);

    const help = new KeyboardEvent("keydown", { key: "?", bubbles: true, cancelable: true });
    document.dispatchEvent(help);
    await vi.waitFor(() => expect(desktop.find(".vidora-dialog-backdrop").exists()).toBe(true));
    const blockedByDialog = new KeyboardEvent("keydown", { key: "/", bubbles: true, cancelable: true });
    document.dispatchEvent(blockedByDialog);
    expect(blockedByDialog.defaultPrevented).toBe(false);
    await desktop.get(".vidora-dialog-close").trigger("click");
    await flushPromises();
    desktop.unmount();
    wrappers = wrappers.filter((wrapper) => wrapper !== desktop);

    Object.defineProperty(window, "innerWidth", { configurable: true, value: 390 });
    window.localStorage.clear();
    const mobile = mountShell(true);
    const mobileSlash = new KeyboardEvent("keydown", { key: "/", bubbles: true, cancelable: true });
    document.dispatchEvent(mobileSlash);
    await flushPromises();
    expect(mobileSlash.defaultPrevented).toBe(true);
    expect(mobile.get("#workspaceSidebar").attributes("aria-modal")).toBe("true");
    expect(document.activeElement).toBe(mobile.get("#librarySearch").element);

    await mobile.get("#sidebarToggleButton").trigger("click");
    await mobile.get("#askAiToggleButton").trigger("click");
    await vi.dynamicImportSettled();
    await flushPromises();
    const slashWhileAskOpen = new KeyboardEvent("keydown", { key: "/", bubbles: true, cancelable: true });
    document.dispatchEvent(slashWhileAskOpen);
    expect(slashWhileAskOpen.defaultPrevented).toBe(false);
  });

  it("uses accessible mobile library and Ask AI drawers without dropping Ask AI state", async () => {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 390 });
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentVideo = detail(ID_A);
    const wrapper = mountShell(true);

    await wrapper.get("#mobileLibraryButton").trigger("click");
    await flushPromises();
    const sidebar = wrapper.get("#workspaceSidebar");
    expect(sidebar.attributes("role")).toBe("dialog");
    expect(sidebar.attributes("aria-modal")).toBe("true");
    expect(wrapper.get(".main-area").attributes("inert")).toBeDefined();
    expect(sidebar.attributes("inert")).toBeUndefined();
    expect(document.activeElement).toBe(wrapper.get("#librarySearch").element);
    await wrapper.get("#sidebarToggleButton").trigger("click");
    await flushPromises();
    expect(wrapper.get("#workspaceSidebar").attributes("inert")).toBeDefined();
    expect(wrapper.get(".main-area").attributes("inert")).toBeUndefined();
    expect(document.activeElement).toBe(wrapper.get("#mobileLibraryButton").element);

    const askToggle = wrapper.get("#askAiToggleButton");
    (askToggle.element as HTMLButtonElement).focus();
    await askToggle.trigger("click");
    await vi.dynamicImportSettled();
    await flushPromises();
    const askInput = wrapper.get('[data-testid="ask-input"]');
    await askInput.setValue("行動版草稿");
    const askPanel = wrapper.get("#workspaceAskDock");
    expect(askPanel.attributes("role")).toBe("dialog");
    expect(askPanel.attributes("aria-modal")).toBe("true");
    expect(askPanel.attributes("inert")).toBeUndefined();
    expect(wrapper.get(".workspace-mobile-header").attributes("inert")).toBeDefined();
    expect(wrapper.get(".topbar").attributes("inert")).toBeDefined();
    expect(wrapper.get(".study-column").attributes("inert")).toBeDefined();
    expect(wrapper.get(".workspace-ask-scrim").attributes("tabindex")).toBe("-1");
    const backgroundTab = new KeyboardEvent("keydown", { key: "Tab", bubbles: true, cancelable: true });
    wrapper.get(".topbar").element.dispatchEvent(backgroundTab);
    expect(document.activeElement).toBe(askInput.element);
    await askPanel.trigger("keydown", { key: "Escape" });
    await flushPromises();
    expect(wrapper.get("#workspaceAskDock").attributes("aria-hidden")).toBe("true");
    expect(wrapper.get("#workspaceAskDock").attributes("inert")).toBeDefined();
    expect(wrapper.get(".workspace-mobile-header").attributes("inert")).toBeUndefined();
    expect(wrapper.get(".topbar").attributes("inert")).toBeUndefined();
    expect(wrapper.get(".study-column").attributes("inert")).toBeUndefined();
    expect(wrapper.get('[data-testid="ask-input"]').element).toBe(askInput.element);
    expect(document.activeElement).toBe(wrapper.get("#askAiToggleButton").element);
  });

  it("restores focus to the mobile library button when a video is chosen from the open drawer", async () => {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 390 });
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentVideo = detail(ID_A);
    const wrapper = mountShell(true);

    await wrapper.get("#mobileLibraryButton").trigger("click");
    await flushPromises();
    expect(document.activeElement).toBe(wrapper.get("#librarySearch").element);

    store.currentVideo = detail(ID_B);
    await flushPromises();
    expect(wrapper.get("#workspaceSidebar").attributes("inert")).toBeDefined();
    expect(document.activeElement).toBe(wrapper.get("#mobileLibraryButton").element);
  });

  it("does not move focus on a video change when the mobile drawer is closed or on desktop", async () => {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 390 });
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentVideo = detail(ID_A);
    const mobile = mountShell(true);
    const moreButton = mobile.get("#moreMenuButton").element as HTMLButtonElement;
    moreButton.focus();
    store.currentVideo = detail(ID_B);
    await flushPromises();
    expect(document.activeElement).toBe(moreButton);
    mobile.unmount();

    Object.defineProperty(window, "innerWidth", { configurable: true, value: 1024 });
    store.currentVideo = detail(ID_A);
    const desktop = mountShell(true);
    const desktopMore = desktop.get("#moreMenuButton").element as HTMLButtonElement;
    desktopMore.focus();
    store.currentVideo = detail(ID_B);
    await flushPromises();
    expect(document.activeElement).toBe(desktopMore);
    expect(document.activeElement).not.toBe(document.getElementById("mobileLibraryButton"));
  });

  it("shows a success toast when the problem report is submitted", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentVideo = detail(ID_A);
    const wrapper = mountShell(true);

    await wrapper.get("#moreMenuButton").trigger("click");
    await wrapper.get("#reportProblemButton").trigger("click");
    await vi.waitFor(() => expect(wrapper.findComponent(ReportProblemDialog).exists()).toBe(true));
    wrapper.findComponent(ReportProblemDialog).vm.$emit("submitted", { id: "report-1" });
    await flushPromises();
    expect(useToast().toasts.value.map((item) => item.message)).toContain("已收到回報，謝謝你提供資訊。");
  });

  it("loads the selected video's saved chapters into the player before opening the panel", async () => {
    const getChapters = vi.fn(async (videoId: string) => ({
      videoId, revision: 1, enabled: true, needsUpdate: false,
      chapters: [{ id: "intro", title: "開場", startMs: 0, endMs: 45_000, points: [] }],
    }));
    const listJobs = vi.fn(async () => []);
    useChaptersStore().setClient({ ...createWorkspaceClient(), getChapters, listJobs });
    const library = useLibraryStore();
    library.setClient(clientDouble());
    library.currentVideo = detail(ID_A);

    const wrapper = mountShell(true);
    await flushPromises();

    expect(getChapters).toHaveBeenCalledExactlyOnceWith(ID_A);
    expect(listJobs).not.toHaveBeenCalled();
    expect(wrapper.getComponent(ControlsHost).props("chapters")).toEqual([
      { title: "開場", start_ms: 0, end_ms: 45_000 },
    ]);
    expect(wrapper.find('[data-testid="chapters-panel"]').exists()).toBe(false);
  });

  it("does not mount the classic chapters host under the workspace player", async () => {
    const store = useLibraryStore();
    store.setClient(clientDouble());
    store.currentVideo = detail(ID_A);
    const wrapper = mountShell(true);
    await flushPromises();

    expect(wrapper.find('[data-testid="player-chapters-root"]').exists()).toBe(false);
  });
});
