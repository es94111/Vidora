/**
 * Upload service — the app-level transfer engine (計畫 5.2, 5.7, F01–F06).
 *
 * This module owns the chunk/resume state machine verbatim from
 * app.ts:2292-2496 (`uploadVideo` + helpers). It lives outside any component
 * lifetime (§5.1: 上傳／匯入「不依賴對話框是否顯示來維持傳輸」), so closing
 * or unmounting a dialog never touches a transfer (F04); only an explicit
 * cancel aborts the in-flight XHR **and** sends the legacy DELETE for the
 * server session (§5.2).
 *
 * Failure matrix kept byte-compatible with the legacy loop:
 * - every retry resyncs `session.offset` from `GET …/uploads/{id}` first —
 *   a PUT that succeeded but lost its response is never re-appended (F02/X13);
 * - a chunk `409` carrying `offset` corrects and continues at once, without
 *   burning a retry (F03);
 * - `429` cools down `retry_after` seconds (1–60, default 5 — app.ts:877-881),
 *   other retryable causes back off 1s, 2s, 4s, 8s, 8s with at most 5 retries
 *   (timeout/網路/5xx only; 4xx besides 429 fail at once, app.ts:2403);
 * - a lost complete response is confirmed through upload status + the video's
 *   `media_key` change before touching the endpoint again — the video is
 *   never blindly recreated (F05, app.ts:2435-2481);
 * - re-selecting a different file for the same target deletes the stale
 *   server session first (app.ts:2332-2336); re-selecting the identical file
 *   resumes it (F04).
 *
 * Retries intentionally bypass `api/retry.ts` (5.3 末段): upload retries must
 * consult the server offset, never blind-resend.
 */
import { DEFAULT_REVIEW_ROUNDS } from "../../core/review";
import { reactive } from "vue";
import { isApiError, isCancelled, type ApiError } from "../../api/errors";
import { formatFileSize } from "../../core/format";
import type {
  JobDetailInfo,
  JobInfo,
  LanguageChoice,
  UploadCompleteInfo,
  UploadInfo,
  VideoDetailInfo,
} from "../../api/types";
import type { ChunkSender } from "./chunkSender";
import { CHUNK_CANCELLED_MESSAGE } from "./chunkSender";
import { isSupportedAudioFile } from "./fileValidation";

/** Legacy default chunk size (app.ts:2352): 4 MiB. */
export const DEFAULT_UPLOAD_CHUNK_BYTES = 4 * 1024 ** 2;

/** Legacy copy (app.ts:2299, 2359-2489). */
export const UPLOAD_COPY = {
  preparing: "準備影片…",
  tooLarge: (maxBytes: number): string =>
    `檔案超過上傳上限（${Math.floor(maxBytes / 1024 ** 3)} GB），請選擇較小的影片。`,
  progress: (loaded: number, size: number, percent: number): string =>
    `影片上傳中：${formatFileSize(loaded)} / ${formatFileSize(size)}（${percent}%）`,
  chunkRetry: (delaySeconds: number, retries: number): string =>
    `上傳中斷，${delaySeconds} 秒後重試（第 ${retries} 次）…`,
  completeRetry: (delaySeconds: number): string =>
    `完成上傳時中斷，${delaySeconds} 秒後確認結果…`,
  doneWithJob: "影片已上傳，背景轉錄／翻譯／摘要／小節生成已開始",
  doneWithoutJob: "影片已上傳；目前只儲存影片，AI 處理尚未啟用",
} as const;

export type UploadPhase = "queued" | "preparing" | "uploading" | "completing" | "done" | "error" | "cancelled";

const ACTIVE_PHASES: ReadonlySet<UploadPhase> = new Set(["queued", "preparing", "uploading", "completing"]);

export interface UploadTask {
  id: string;
  file: File;
  fileName: string;
  fileSize: number;
  fileLastModified: number;
  /** Replace-media target (legacy `showUrlImportDialog(…, targetVideoId)`); null = create a video. */
  requestedTargetId: string | null;
  folderId: string | null;
  autoProcess: boolean;
  reviewRounds?: number;
  /** 逐字稿校正上限；沒有指定時由伺服器的預設決定。 */
  correctionPasses?: number;
  languageSelection: LanguageChoice | null;
  fallbackChunkSize: number;
  videoId: string | null;
  uploadId: string | null;
  phase: UploadPhase;
  offset: number;
  chunkSize: number;
  transferredBytes: number;
  progressPercent: number;
  statusText: string;
  errorMessage: string;
  result: UploadCompleteInfo | null;
  controller: AbortController;
}

export interface EnqueueOptions {
  file: File;
  targetVideoId: string | null;
  folderId: string | null;
  autoProcess: boolean;
  reviewRounds?: number;
  correctionPasses?: number;
  languageSelection: LanguageChoice | null;
  fallbackChunkSize: number;
}

/** Structural API surface (satisfied by `createWorkspaceClient`). */
export interface UploadApiClient {
  createVideo(title: string, folderId: string | null, signal?: AbortSignal): Promise<VideoDetailInfo>;
  createUpload(
    videoId: string,
    params: { filename: string; contentType: string; size: number },
    signal?: AbortSignal,
  ): Promise<UploadInfo>;
  getUpload(videoId: string, uploadId: string, signal?: AbortSignal, includeFinalizing?: boolean): Promise<UploadInfo>;
  cancelUpload(videoId: string, uploadId: string, signal?: AbortSignal): Promise<void>;
  completeUpload(videoId: string, uploadId: string, query: string, signal?: AbortSignal): Promise<UploadCompleteInfo>;
  getVideo(videoId: string, signal?: AbortSignal): Promise<VideoDetailInfo>;
  getVideoJob(videoId: string, signal?: AbortSignal): Promise<JobInfo | null>;
}

export interface UploadServiceDeps {
  client: UploadApiClient;
  /** The XHR chunk transport (5.7: progress events, never fetch). */
  sendChunk: ChunkSender;
  /** Abortable wait; injectable so tests do not live on real timers. */
  sleep?: (ms: number, signal?: AbortSignal) => Promise<void>;
  /** Capture the viewer's selection when this task is queued. */
  captureLibraryRefresh?: () => UploadLibraryRefresh;
  onNotify?: (kind: "success" | "error", message: string) => void;
}

type UploadLibraryRefresh = (videoId: string, phase: "preparing" | "complete") => Promise<unknown>;
type QueuedUploadTask = UploadTask & { refreshLibrary?: UploadLibraryRefresh };

export interface UploadService {
  tasks: UploadTask[];
  enqueue(options: EnqueueOptions): UploadTask;
  /** 真正取消：abort the XHR and DELETE the server session (F04). */
  cancelTask(taskId: string): void;
  /** Drop a finished/failed task from the list. */
  dismissTask(taskId: string): void;
  hasActiveTasks(): boolean;
}

interface UploadSessionRecord {
  videoId: string;
  uploadId: string;
  offset: number;
  chunkSize: number;
  name: string;
  size: number;
  lastModified: number;
  previousMediaKey: string;
  previousJobId?: string | null;
}

/* ── error helpers (legacy AppUploadError semantics) ────────────────────── */

function httpStatusOf(cause: unknown): number | null {
  return isApiError(cause) && cause.kind === "http" ? cause.status : null;
}

/** `Number(payload?.offset)` semantics (app.ts:2400): absent → NaN. */
function errorOffsetOf(cause: unknown): number {
  if (!isApiError(cause) || cause.kind !== "http") return Number.NaN;
  const offset = cause.envelope.offset;
  return offset === null ? Number.NaN : Number(offset);
}

/**
 * app.ts:2403/2454 retry predicate — retried: network, timeout, 429, 5xx and
 * untyped/invalid payloads; everything else (4xx except 429) fails at once.
 */
function isUploadRetryable(cause: unknown): boolean {
  if (isCancelled(cause)) return false;
  if (!isApiError(cause)) return false;
  switch (cause.kind) {
    case "network":
    case "timeout":
    case "invalid-response":
      return true;
    case "http":
      return cause.status === 429 || cause.status >= 500;
    case "cancelled":
      return false;
  }
}

/** app.ts:877-883 retryDelay: 429 keeps `retry_after` seconds (1–60, default 5); else 1s/2s/4s/8s. */
export function uploadRetryDelayMs(cause: unknown, retries: number): number {
  if (isApiError(cause) && cause.kind === "http" && cause.status === 429) {
    const seconds = cause.envelope.retryAfterSeconds;
    const raw = seconds !== null && seconds !== 0 ? seconds : 5;
    return Math.min(60, Math.max(1, raw)) * 1000;
  }
  return Math.min(8, 2 ** Math.max(0, retries - 1)) * 1000;
}

function uploadErrorMessage(cause: unknown): string {
  if (isApiError(cause)) return cause.message;
  if (cause instanceof Error) return cause.message;
  return String(cause);
}

function defaultSleep(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal?.aborted) {
      resolve();
      return;
    }
    const timer = setTimeout(() => {
      signal?.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    function onAbort(): void {
      clearTimeout(timer);
      signal?.removeEventListener("abort", onAbort);
      resolve();
    }
    signal?.addEventListener("abort", onAbort, { once: true });
  });
}

let nextTaskId = 1;

/**
 * F05 recovery probe (app.ts:2454-2466): the job-status endpoint decodes AppJob
 * only, so the detail's checkpoint fields are absent on this path and
 * materialise as `null` (the decoder's "no checkpoint" value).
 */
function probedJobDetail(job: JobInfo | null): JobDetailInfo | null {
  return job ? { ...job, checkpoint: null } : null;
}

export function createUploadService(deps: UploadServiceDeps): UploadService {
  // Resolved per call so a test/store seam can swap the waiter after creation.
  const sleep = (ms: number, signal?: AbortSignal): Promise<void> =>
    (deps.sleep ?? defaultSleep)(ms, signal);
  const tasks = reactive<QueuedUploadTask[]>([]);
  // One server upload session per target video (legacy `state.uploadSession`
  // semantics, extended for the FIFO queue).
  const sessions = new Map<string, UploadSessionRecord>();
  let pumping = false;

  function notify(kind: "success" | "error", message: string): void {
    deps.onNotify?.(kind, message);
  }

  function findTask(taskId: string): UploadTask | null {
    return tasks.find((task) => task.id === taskId) ?? null;
  }

  function deleteSession(videoId: string | null): void {
    if (videoId) sessions.delete(videoId);
  }

  async function runTask(task: QueuedUploadTask): Promise<void> {
    const file = task.file;
    const signal = task.controller.signal;
    const checkAborted = (): void => {
      if (signal.aborted) throw { kind: "cancelled", message: CHUNK_CANCELLED_MESSAGE } satisfies ApiError;
    };
    try {
      if (file.size <= 0) {
        // Defensive: the dialog blocks empty files (F06); a zero-byte slice
        // loop would divide by zero on the progress math below.
        throw new Error("檔案是空的，請選擇有效的影片檔案。");
      }
      task.phase = "preparing";
      task.statusText = UPLOAD_COPY.preparing;

      // Resolve the upload target without opening it in the player.
      let videoId = task.requestedTargetId;
      let createdVideo: VideoDetailInfo | null = null;
      if (!videoId) {
        const title = file.name.replace(/\.[^.]+$/, "").trim() || file.name;
        createdVideo = await deps.client.createVideo(title, task.folderId, signal);
        videoId = createdVideo.id;
      }
      task.videoId = videoId;
      const audio = isSupportedAudioFile(file);
      checkAborted();
      void task.refreshLibrary?.(videoId, "preparing").catch(() => undefined);
      const confirmStatus = async (entry: UploadSessionRecord): Promise<UploadInfo> => {
        const read = () => deps.client.getUpload(entry.videoId, entry.uploadId, signal, audio);
        if (!audio) return read();
        const deadline = Date.now() + 300_000;
        while (Date.now() < deadline) {
          let delay = 3_000;
          try {
            const current = await read();
            if (!current.finalizing) return current;
          } catch (cause) {
            if (!isUploadRetryable(cause)) throw cause;
            if (httpStatusOf(cause) === 429) delay = uploadRetryDelayMs(cause, 1);
          }
          task.statusText = "正在確認音檔儲存與排程…";
          await sleep(delay, signal);
          checkAborted();
        }
        throw new Error("暫時無法確認音檔是否已儲存。請稍後查看媒體庫與處理工作。");
      };
      const recoverJob = async (entry: UploadSessionRecord): Promise<JobDetailInfo | null> => {
        if (audio && (!task.autoProcess || entry.previousJobId === undefined)) return null;
        const latest = await deps.client.getVideoJob(entry.videoId, signal).catch(() => null);
        if (audio && (latest?.kind !== "pipeline" || latest.id === entry.previousJobId)) return null;
        return probedJobDetail(latest);
      };
      const finish = async (result: UploadCompleteInfo): Promise<void> => {
        deleteSession(result.video.id);
        task.result = result;
        task.phase = "done";
        task.progressPercent = 100;
        if (audio) {
          task.statusText = result.job
            ? "音檔已排入背景處理，進度可在「處理工作」查看。"
            : task.autoProcess
              ? "音檔已儲存，尚未確認排程。請查看「處理工作」或從播放器開始處理。"
              : "音檔已儲存。語音轉錄或聊天服務尚未就緒，可稍後開始處理。";
        } else {
          task.statusText = result.job ? UPLOAD_COPY.doneWithJob : UPLOAD_COPY.doneWithoutJob;
        }
        notify("success", task.statusText);
        void await task.refreshLibrary?.(result.video.id, "complete").catch(() => undefined);
      };

      // ── app.ts:2334-2356: resume, replace or create the upload session.
      let session = sessions.get(videoId) ?? null;
      const sameFile = session !== null
        && session.videoId === videoId
        && session.name === file.name
        && session.size === file.size
        && session.lastModified === (file.lastModified || 0);
      if (session && !sameFile) {
        // Re-selected a different file: the stale server session goes first.
        sessions.delete(videoId);
        await deps.client.cancelUpload(session.videoId, session.uploadId).catch(() => undefined);
        session = null;
      }
      if (session) {
        try {
          const current = await confirmStatus(session);
          session.offset = current.offset;
          session.chunkSize = current.chunkSize || session.chunkSize;
          session.size = current.size;
        } catch (cause) {
          if (httpStatusOf(cause) !== 404) throw cause;
          if (audio) {
            const saved = await deps.client.getVideo(videoId, signal).catch(() => null);
            checkAborted();
            if (saved?.mediaKey && saved.mediaKey !== session.previousMediaKey) {
              await finish({ video: saved, job: await recoverJob(session) });
              return;
            }
          }
          sessions.delete(videoId);
          session = null;
        }
      }
      if (!session) {
        const target = createdVideo ?? await deps.client.getVideo(videoId, signal);
        let previousJobId: string | null | undefined;
        if (audio && task.autoProcess) {
          previousJobId = createdVideo ? null : await deps.client.getVideoJob(videoId, signal)
            .then((job) => job?.id ?? null).catch(() => undefined);
        }
        checkAborted();
        const created = await deps.client.createUpload(videoId, {
          filename: file.name,
          contentType: file.type || "application/octet-stream",
          size: file.size,
        }, signal);
        session = {
          videoId,
          uploadId: created.uploadId,
          offset: created.offset,
          chunkSize: created.chunkSize || task.fallbackChunkSize,
          name: file.name,
          size: file.size,
          lastModified: file.lastModified || 0,
          previousMediaKey: target.mediaKey,
          previousJobId,
        };
        sessions.set(videoId, session);
      }
      task.uploadId = session.uploadId;
      task.offset = session.offset;
      task.chunkSize = session.chunkSize;
      // Non-null alias: the loops below run against the resolved record.
      const active: UploadSessionRecord = session;

      // ── app.ts:2374-2379: the complete query rides along verbatim.
      const query = new URLSearchParams();
      if (task.autoProcess && task.languageSelection) {
        query.set("auto_process", "1");
        if (task.reviewRounds !== undefined) query.set("review_rounds", String(task.reviewRounds));
        if (task.correctionPasses !== undefined) query.set("correction_passes", String(task.correctionPasses));
        query.set("language_selection", JSON.stringify(task.languageSelection));
      }

      const reportProgress = (loaded: number): void => {
        const total = Math.min(file.size, active.offset + loaded);
        const progress = Math.min(100, Math.round(total * 100 / file.size));
        task.transferredBytes = total;
        task.progressPercent = progress;
        task.statusText = UPLOAD_COPY.progress(total, file.size, progress);
      };
      reportProgress(0);

      task.phase = "uploading";
      let retries = 0;
      let result: UploadCompleteInfo | null = null;
      // ── app.ts:2381-2480: chunk loop + complete loop, structure verbatim.
      while (!result) {
        while (active.offset < file.size) {
          checkAborted();
          const start = active.offset;
          const end = Math.min(file.size, start + active.chunkSize);
          try {
            const uploaded = await deps.sendChunk(
              `/api/videos/${videoId}/uploads/${active.uploadId}?offset=${start}`,
              file.slice(start, end),
              reportProgress,
              signal,
            );
            active.offset = uploaded.offset;
            active.chunkSize = uploaded.chunkSize || active.chunkSize;
            task.offset = active.offset;
            task.chunkSize = active.chunkSize;
            retries = 0;
          } catch (cause) {
            if (isCancelled(cause)) throw cause;
            const offset = errorOffsetOf(cause);
            if (httpStatusOf(cause) === 409 && Number.isFinite(offset)) {
              // F03: the server offset wins; no retry burned, no re-append.
              active.offset = offset;
              task.offset = offset;
              continue;
            }
            if (httpStatusOf(cause) === 404) {
              deleteSession(videoId);
              throw cause;
            }
            if (!isUploadRetryable(cause)) throw cause;
            retries += 1;
            if (retries > 5) throw cause;
            const delayMs = uploadRetryDelayMs(cause, retries);
            task.statusText = UPLOAD_COPY.chunkRetry(delayMs / 1000, retries);
            void await sleep(delayMs, signal);
            checkAborted();
            try {
              // F02/X13: resync the server offset before any resend.
              const current = await deps.client.getUpload(videoId, active.uploadId, signal);
              active.offset = current.offset;
              task.offset = current.offset;
            } catch (statusCause) {
              if (httpStatusOf(statusCause) === 404) {
                deleteSession(videoId);
                throw statusCause;
              }
            }
          }
        }

        task.phase = "completing";
        try {
          result = await deps.client.completeUpload(videoId, active.uploadId, query.toString(), signal);
        } catch (cause) {
          if (isCancelled(cause)) throw cause;
          const offset = errorOffsetOf(cause);
          const status = httpStatusOf(cause);
          if (status === 409 && Number.isFinite(offset)) {
            active.offset = offset;
            task.offset = offset;
            task.phase = "uploading";
            continue;
          }
          if (status === 404 || status === 409) {
            // An audio finalizer owns the session until saving and queueing
            // reach a result. Poll that claim before looking up its media.
            const current = status === 404 || audio ? await confirmStatus(active).catch((probeError: unknown) => {
              if (audio && httpStatusOf(probeError) !== 404) throw probeError;
              return null;
            }) : null;
            if (current && (status === 404 || (audio && current.offset === file.size && retries < 5))) {
              active.offset = current.offset;
              task.offset = current.offset;
              if (status === 409) {
                retries += 1;
                await sleep(uploadRetryDelayMs(cause, retries), signal);
                checkAborted();
              }
              continue;
            }
            const candidate = await deps.client.getVideo(videoId, signal).catch(() => null);
            if (candidate?.mediaKey && candidate.mediaKey !== active.previousMediaKey) {
              result = {
                video: candidate,
                job: await recoverJob(active),
              };
              break;
            }
            if (status === 404) deleteSession(videoId);
            throw cause;
          }
          if (!isUploadRetryable(cause)) throw cause;
          retries += 1;
          if (retries > 5) throw cause;
          const delayMs = uploadRetryDelayMs(cause, retries);
          task.statusText = UPLOAD_COPY.completeRetry(delayMs / 1000);
          void await sleep(delayMs, signal);
          checkAborted();
          let current: UploadInfo | null = null;
          try {
            current = await confirmStatus(active);
          } catch (statusCause) {
            if (httpStatusOf(statusCause) !== 404) throw statusCause;
          }
          if (current) {
            active.offset = current.offset;
            task.offset = current.offset;
            continue;
          }
          try {
            const video = await deps.client.getVideo(videoId, signal);
            if (video.mediaKey && video.mediaKey !== active.previousMediaKey) {
              result = {
                video,
                job: await recoverJob(active),
              };
              break;
            }
          } catch {
            /* Retry through the complete endpoint. */
          }
        }
      }

      await finish(result);
    } catch (cause) {
      if (isCancelled(cause)) {
        task.phase = "cancelled";
        task.statusText = CHUNK_CANCELLED_MESSAGE;
        task.errorMessage = "";
        return;
      }
      task.phase = "error";
      task.errorMessage = uploadErrorMessage(cause);
      task.statusText = task.errorMessage;
      notify("error", task.errorMessage);
    }
  }

  async function pump(): Promise<void> {
    if (pumping) return;
    pumping = true;
    try {
      for (;;) {
        const next = tasks.find((task) => task.phase === "queued");
        if (!next) return;
        void await runTask(next);
      }
    } finally {
      pumping = false;
    }
  }

  return {
    tasks,
    enqueue(options: EnqueueOptions): UploadTask {
      const task = reactive<QueuedUploadTask>({
        id: `upload-${nextTaskId++}`,
        file: options.file,
        fileName: options.file.name,
        fileSize: options.file.size,
        fileLastModified: options.file.lastModified || 0,
        requestedTargetId: options.targetVideoId,
        folderId: options.folderId,
        autoProcess: options.autoProcess,
        reviewRounds: options.reviewRounds ?? DEFAULT_REVIEW_ROUNDS,
        correctionPasses: options.correctionPasses,
        languageSelection: options.languageSelection,
        fallbackChunkSize: options.fallbackChunkSize > 0
          ? options.fallbackChunkSize
          : DEFAULT_UPLOAD_CHUNK_BYTES,
        videoId: null,
        uploadId: null,
        phase: "queued",
        offset: 0,
        chunkSize: options.fallbackChunkSize > 0
          ? options.fallbackChunkSize
          : DEFAULT_UPLOAD_CHUNK_BYTES,
        transferredBytes: 0,
        progressPercent: 0,
        statusText: UPLOAD_COPY.preparing,
        errorMessage: "",
        result: null,
        controller: new AbortController(),
        refreshLibrary: deps.captureLibraryRefresh?.(),
      });
      tasks.push(task);
      void pump();
      return task;
    },

    cancelTask(taskId: string): void {
      const task = findTask(taskId);
      if (!task || !ACTIVE_PHASES.has(task.phase)) return;
      // 真正取消 (§5.2/F04): abort the transfer and dispose the server
      // session through the legacy DELETE. Errors are swallowed like
      // app.ts:863-868 ("An expired session is already gone.").
      task.controller.abort();
      const videoId = task.videoId;
      const session = videoId ? sessions.get(videoId) : undefined;
      if (videoId && session) {
        sessions.delete(videoId);
        void deps.client.cancelUpload(session.videoId, session.uploadId).catch(() => undefined);
      }
      task.phase = "cancelled";
      task.statusText = CHUNK_CANCELLED_MESSAGE;
    },

    dismissTask(taskId: string): void {
      const index = tasks.findIndex((task) => task.id === taskId);
      if (index >= 0) tasks.splice(index, 1);
    },

    hasActiveTasks(): boolean {
      return tasks.some((task) => ACTIVE_PHASES.has(task.phase));
    },
  };
}
