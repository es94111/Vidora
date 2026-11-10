/**
 * App-level upload store (計畫 5.2「上傳」唯一擁有者, F04/F10).
 *
 * One `UploadService` per Pinia instance — a module-app singleton for every
 * component: dialogs and progress widgets subscribe to it, and closing or
 * unmounting either never touches a transfer (§5.1: 上傳不依賴對話框是否
 * 顯示). 真正取消 aborts the XHR and sends the legacy DELETE (§5.2).
 *
 * F10 leave protection plugs into the page's reserved guard seam
 * (stores/library.ts registerGuardProbe, WorkspacePage beforeunload
 * app.ts:6771-6775): while any transfer is unfinished the leave is prompted.
 * Nothing here claims a `File` can survive a reload — after leaving, the user
 * re-selects the file and the server session is re-matched (計畫 5.7).
 */
import { defineStore } from "pinia";
import { createWorkspaceClient } from "../api/clients/workspace";
import { useToast } from "../composables/useToast";
import { createXhrChunkSender } from "../features/upload/chunkSender";
import {
  createUploadService,
  DEFAULT_UPLOAD_CHUNK_BYTES,
  type EnqueueOptions,
  type UploadService,
  type UploadServiceDeps,
  type UploadTask,
} from "../features/upload/service";
import { useLibraryStore } from "./library";

/** Legacy `Number(state.config.upload_chunk_bytes) || 4 MiB` (app.ts:2352). */
export function resolveFallbackChunkSize(uploadChunkBytes: number | null | undefined): number {
  return uploadChunkBytes && uploadChunkBytes > 0 ? uploadChunkBytes : DEFAULT_UPLOAD_CHUNK_BYTES;
}

export const useUploadStore = defineStore("upload", () => {
  const library = useLibraryStore();

  let active: UploadServiceDeps = {
    client: createWorkspaceClient(),
    sendChunk: createXhrChunkSender(),
    refreshLibrary: (videoId) => library.refresh(videoId, { saveProgress: false }),
    videoState: (videoId) => {
      const current = library.currentVideo;
      const isCurrent = current?.id === videoId;
      return { isCurrent, mediaKey: isCurrent ? current.mediaKey : "" };
    },
    onNotify: (kind, message) => {
      useToast().show(kind, message);
    },
  };

  // The engine reads deps per call through these getters, so tests (and
  // future seams) can replace any part without rebuilding live transfers.
  const service: UploadService = createUploadService({
    get client() {
      return active.client;
    },
    get sendChunk() {
      return active.sendChunk;
    },
    get sleep() {
      return active.sleep;
    },
    get refreshLibrary() {
      return active.refreshLibrary;
    },
    get videoState() {
      return active.videoState;
    },
    get onNotify() {
      return active.onNotify;
    },
  });

  // F10: unfinished local transfers protect the leave through the existing
  // page-level beforeunload guard (WorkspacePage + library guard probes).
  library.registerGuardProbe("upload-transfers", () => service.hasActiveTasks());

  function setDeps(next: Partial<UploadServiceDeps>): void {
    active = { ...active, ...next };
  }

  function enqueue(options: EnqueueOptions): UploadTask {
    return service.enqueue(options);
  }

  function cancelTask(taskId: string): void {
    service.cancelTask(taskId);
  }

  function dismissTask(taskId: string): void {
    service.dismissTask(taskId);
  }

  return {
    tasks: service.tasks,
    enqueue,
    cancelTask,
    dismissTask,
    hasActiveTasks: service.hasActiveTasks,
    setDeps,
  };
});
