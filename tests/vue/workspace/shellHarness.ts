/**
 * Shared WorkspaceShell jsdom harness for the 最終整合接線 tests
 * (帳號能力入口 / activeJobBadge / 媒體替換入口 / downloadExport 版面語言選單).
 *
 * Fixture and double shapes follow tests/vue/workspace/workspace-shell.test.ts
 * exactly so the new cases assert against the same shell behaviour contract.
 */
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia, type Pinia } from "pinia";
import WorkspaceShell from "@/features/workspace/WorkspaceShell.vue";
import { useLibraryStore } from "@/stores/library";
import { useSessionStore } from "@/stores/session";
import { useToast } from "@/composables/useToast";
import type { WorkspaceLibraryClient } from "@/api/clients/workspace";
import type { FolderListItem, VideoDetailInfo, VideoListItem } from "@/api/types";
import { installMediaStubEnv, type MediaStubEnv } from "../player/helpers";

export const ID_A = "aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa";
export const ID_B = "bbbbbbbb-1111-4222-8333-bbbbbbbbbbbb";

export function listItem(id: string, overrides: Partial<VideoListItem> = {}): VideoListItem {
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

export function detail(id: string, overrides: Partial<VideoDetailInfo> = {}): VideoDetailInfo {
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

export function folder(id: string, overrides: Partial<FolderListItem> = {}): FolderListItem {
  return {
    id, name: `資料夾 ${id}`, archived: false, videoCount: 0,
    playableCount: null, totalDurationMs: null, mediaSizeBytes: null, updatedAt: null,
    ...overrides,
  };
}

export function clientDouble(overrides: Partial<WorkspaceLibraryClient> = {}): WorkspaceLibraryClient {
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

export interface ShellHarness {
  readonly pinia: Pinia;
  readonly media: MediaStubEnv;
  readonly wrappers: VueWrapper[];
  mountShell(): VueWrapper;
  /** afterEach-style cleanup plus a fresh beforeEach state (one call each). */
  reset(): void;
  restore(): void;
}

/** beforeEach/afterEach pair shared by the shell-level integration cases. */
export function createShellHarness(): ShellHarness {
  let pinia = createPinia();
  let media = installMediaStubEnv();
  const wrappers: VueWrapper[] = [];

  function mountShell(): VueWrapper {
    const wrapper = mount(WorkspaceShell, {
      props: { loadEngine: () => Promise.resolve() },
      global: { plugins: [pinia], stubs: { teleport: true } },
    });
    wrappers.push(wrapper);
    return wrapper;
  }

  function unmountAll(): void {
    for (const wrapper of wrappers) {
      if (!wrapper.vm.$.isUnmounted) wrapper.unmount();
    }
    wrappers.length = 0;
    media.restore();
    document.body.innerHTML = "";
  }

  return {
    get pinia(): Pinia {
      return pinia;
    },
    get media(): MediaStubEnv {
      return media;
    },
    wrappers,
    mountShell,
    reset(): void {
      unmountAll();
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
      useLibraryStore().setClient(clientDouble());
    },
    restore(): void {
      unmountAll();
    },
  };
}

export { flushPromises };
