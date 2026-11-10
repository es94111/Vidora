import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import WorkspacePage from "@/pages/WorkspacePage.vue";
import { useUploadStore } from "@/stores/upload";
import { useLibraryStore } from "@/stores/library";
import { CHUNK_CANCELLED_MESSAGE, type ChunkSender } from "@/features/upload/chunkSender";
import type { UploadApiClient } from "@/features/upload/service";
import type { ResponseLike } from "@/api/transport";

// F10 (app.ts:6771-6775 + the reserved guard seam): while a local transfer is
// unfinished the leave is prompted through the page's beforeunload guard —
// and nothing else claims a reload can restore a `File` (計畫 5.7).

const VIDEO_ID = "aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa";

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
  stubFetch();
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  document.body.innerHTML = "";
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
      refreshLibrary: async () => undefined,
      videoState: () => ({ isCurrent: true, mediaKey: "" }),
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
