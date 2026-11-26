import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import WorkspacePage from "@/pages/WorkspacePage.vue";
import { useUploadStore } from "@/stores/upload";
import { useLibraryStore } from "@/stores/library";
import { CHUNK_CANCELLED_MESSAGE, type ChunkSender } from "@/features/upload/chunkSender";
import type { UploadApiClient } from "@/features/upload/service";
import type { ResponseLike } from "@/api/transport";
import { createWorkspaceClient } from "@/api/clients/workspace";

// F10 (app.ts:6771-6775 + the reserved guard seam): while a local transfer is
// unfinished the leave is prompted through the page's beforeunload guard —
// and nothing else claims a reload can restore a `File` (計畫 5.7).

const VIDEO_ID = "aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa";
const OPEN_ID = "bbbbbbbb-1111-4222-8333-bbbbbbbbbbbb";
const NEXT_ID = "cccccccc-1111-4222-8333-cccccccccccc";

let pinia = createPinia();
let wrappers: VueWrapper[] = [];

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

function stubFetch(): void {
  globalThis.fetch = (async (input: string | URL | Request) => {
    const path = new URL(String(input), "http://localhost/workspace").pathname;
    if (path === "/api/session") {
      return jsonResponse({ authenticated: true, email: "a@b.c", auth_enabled: true });
    }
    return jsonResponse({ videos: [], total: 0, folders: [], undos: [], revision: 1, revision_ok: true });
  }) as typeof globalThis.fetch;
}

function uploadDouble(): UploadApiClient {
  return {
    createVideo: async () => ({
      id: VIDEO_ID,
      title: "教材",
      translatedTitle: null,
      filename: "clip.mp4",
      folderId: null,
      hasMedia: false,
      durationMs: 0,
      mediaSizeBytes: 0,
      mediaKey: "",
      lastPlayedMs: 0,
      favorite: false,
      sourceUrl: null,
      tags: [],
      currentSubtitleRevision: null,
      segmentCount: 0,
      folderArchived: false,
      playerMedia: null,
      segments: [],
      translationCues: [],
      settings: { values: {}, captionFormat: null, captionMode: null, captionLanguageOverride: null, glossary: [] },
      language: { mode: null, ids: [], detected: null, detectedLabel: null, mismatch: false },
    }),
    createUpload: async () => ({ uploadId: "up-1", offset: 0, chunkSize: 4, size: 8 }),
    getUpload: async () => ({ uploadId: "up-1", offset: 0, chunkSize: 4, size: 8 }),
    cancelUpload: async () => undefined,
    completeUpload: async () => {
      throw new Error("not needed");
    },
    getVideo: async () => {
      throw new Error("not needed");
    },
    getVideoJob: async () => null,
  };
}

beforeEach(() => {
  pinia = createPinia();
  setActivePinia(pinia);
  window.history.replaceState(null, "", "/workspace");
  stubFetch();
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  document.body.innerHTML = "";
});

async function uploadInWorkspace(visible = true) {
  const client = uploadDouble();
  const created = await client.createVideo("教材", null);
  const openVideo = { ...created, id: OPEN_ID, mediaKey: "open-media" };
  const nextVideo = { ...created, id: NEXT_ID, mediaKey: "next-media" };
  const library = useLibraryStore();
  let target = created;
  library.setClient({
    ...createWorkspaceClient(),
    listFolders: async () => ({ folders: [] }),
    listAllVideos: async () => {
      const videos = visible ? [openVideo, nextVideo, target] : [openVideo, nextVideo];
      return { videos, total: videos.length };
    },
    listMoveUndos: async () => [],
    getVideo: async (id) => id === VIDEO_ID ? target : id === OPEN_ID ? openVideo : nextVideo,
  });
  const confirm = vi.fn(() => false);
  library.setConfirm(confirm);
  await library.openVideo(OPEN_ID);

  let finish = () => {};
  const upload = useUploadStore();
  upload.setDeps({
    client: {
      ...client,
      completeUpload: async () => {
        target = { ...created, hasMedia: true, mediaKey: "uploaded-media" };
        return { video: target, job: null };
      },
    },
    sendChunk: () => new Promise((resolve) => {
      finish = () => resolve({ uploadId: "up-1", offset: 8, chunkSize: 4, size: 8 });
    }),
    onNotify: () => undefined,
  });
  const start = () => upload.enqueue({
    file: new File([new Uint8Array(8)], "lesson.mp4", { type: "video/mp4" }),
    targetVideoId: null,
    folderId: null,
    autoProcess: false,
    languageSelection: null,
    fallbackChunkSize: 4,
  });
  return { library, confirm, start, finish: () => finish() };
}

describe("upload refresh inside the workspace", () => {
  it("opens the visible upload only after it completes", async () => {
    const { library, confirm, start, finish } = await uploadInWorkspace();
    const task = start();
    await flushPromises();
    expect(task.phase).toBe("uploading");
    expect(library.currentVideo?.id).toBe(OPEN_ID);
    expect(library.visibleVideos.some(({ id }) => id === VIDEO_ID)).toBe(true);
    expect(confirm).not.toHaveBeenCalled();

    finish();
    await flushPromises();
    expect(task.phase).toBe("done");
    expect(library.currentVideo?.mediaKey).toBe("uploaded-media");
    expect(window.location.hash).toBe(`#video=${VIDEO_ID}`);
    expect(confirm).not.toHaveBeenCalled();
  });

  it.each([
    { visible: true, draft: true },
    { visible: false, draft: true },
    { visible: false, draft: false },
  ])("keeps the open video when visible=$visible and draft=$draft", async ({ visible, draft }) => {
    const { library, confirm, start, finish } = await uploadInWorkspace(visible);
    library.registerGuardProbe("chapter-editor", () => draft);
    const original = library.currentVideo;
    const task = start();
    await flushPromises();
    finish();
    await flushPromises();

    expect(task.phase).toBe("done");
    expect(library.currentVideo).toBe(original);
    expect(window.location.hash).toBe(`#video=${OPEN_ID}`);
    expect(confirm).not.toHaveBeenCalled();
    if (draft) {
      await library.openVideo(NEXT_ID);
      expect(confirm).toHaveBeenCalledTimes(1);
      expect(library.currentVideo).toBe(original);
      expect(window.location.hash).toBe(`#video=${OPEN_ID}`);
    }
  });

  it("lets the viewer switch videos during transfer and keeps that choice after completion", async () => {
    const { library, confirm, start, finish } = await uploadInWorkspace();
    const task = start();
    await flushPromises();

    await library.openVideo(NEXT_ID);
    expect(library.currentVideo?.id).toBe(NEXT_ID);
    expect(confirm).not.toHaveBeenCalled();
    finish();
    await flushPromises();
    expect(task.phase).toBe("done");
    expect(window.location.hash).toBe(`#video=${NEXT_ID}`);
  });

  it("keeps a browsing choice made while the transfer is running", async () => {
    const { library, confirm, start, finish } = await uploadInWorkspace();
    const task = start();
    await flushPromises();
    library.toggleTagFilter("收藏");
    library.clearTagFilters();
    await flushPromises();
    finish();
    await flushPromises();

    expect(task.phase).toBe("done");
    expect(window.location.hash).toBe(`#video=${OPEN_ID}`);
    expect(confirm).not.toHaveBeenCalled();
  });
});

describe("upload leave guard (F10) — beforeunload protects unfinished transfers", () => {
  it("prompts the leave only while a transfer is unfinished", async () => {
    const wrapper = mount(WorkspacePage, {
      attachTo: document.body,
      global: { plugins: [pinia], stubs: { teleport: true } },
    });
    wrappers.push(wrapper);
    await flushPromises();

    // Idle: leaving is silent.
    const idle = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(idle);
    expect(idle.defaultPrevented).toBe(false);

    // Start a transfer that hangs in its chunk stream.
    const chunk: ChunkSender = (_path, _blob, _onProgress, signal) =>
      new Promise((_resolve, reject) => {
        signal?.addEventListener("abort", () => {
          reject({ kind: "cancelled", message: CHUNK_CANCELLED_MESSAGE });
        });
      });
    const upload = useUploadStore();
    upload.setDeps({
      client: uploadDouble(),
      sendChunk: chunk,
      sleep: async () => undefined,
      captureLibraryRefresh: () => async () => undefined,
      onNotify: () => undefined,
    });
    const task = upload.enqueue({
      file: new File([new Uint8Array(8)], "lesson.mp4", { type: "video/mp4", lastModified: 1 }),
      targetVideoId: null,
      folderId: null,
      autoProcess: false,
      languageSelection: null,
      fallbackChunkSize: 4,
    });
    for (let i = 0; i < 20 && task.phase !== "uploading"; i += 1) await Promise.resolve();

    expect(useLibraryStore().guardActive()).toBe(true);
    const guarded = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(guarded);
    expect(guarded.defaultPrevented).toBe(true);

    // 真正取消 removes the guard again.
    upload.cancelTask(task.id);
    for (let i = 0; i < 20 && task.phase !== "cancelled"; i += 1) await Promise.resolve();
    expect(useLibraryStore().guardActive()).toBe(false);
    const after = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(after);
    expect(after.defaultPrevented).toBe(false);
  });
});
