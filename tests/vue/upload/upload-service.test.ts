import { describe, expect, it } from "vitest";
import { createHttpError, type ApiError } from "@/api/errors";
import type {
  JobInfo,
  UploadInfo,
  VideoDetailInfo,
  VideoListItem,
} from "@/api/types";
import {
  CHUNK_CANCELLED_MESSAGE,
  CHUNK_TIMEOUT_MESSAGE,
  CHUNK_TOO_LARGE_MESSAGE,
  type ChunkSender,
} from "@/features/upload/chunkSender";
import {
  createUploadService,
  DEFAULT_UPLOAD_CHUNK_BYTES,
  UPLOAD_COPY,
  type UploadApiClient,
  type UploadService,
  type UploadServiceDeps,
  type UploadTask,
} from "@/features/upload/service";
import { EMPTY_FILE_MESSAGE, inspectUploadFile, INVALID_NAME_MESSAGE, tooLargeMessage, UNSUPPORTED_TYPE_HINT } from "@/features/upload/fileValidation";

// F01–F06 / X13: the chunk/resume state machine against the legacy contract
// (app.ts:2292-2496). Endpoints, bodies, offset sequences, retry counts and
// copy are asserted verbatim; chunk sizes are byte-scaled except the F01 case
// that pins the real 4 MiB default.

const VIDEO_ID = "aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa";
const MIB = 1024 ** 2;

function listItem(id: string, overrides: Partial<VideoListItem> = {}): VideoListItem {
  return {
    id,
    title: "教材",
    translatedTitle: null,
    filename: "clip.mp4",
    folderId: "f-1",
    hasMedia: true,
    durationMs: 0,
    mediaSizeBytes: 0,
    mediaKey: "",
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
  const base = listItem(id, overrides);
  return {
    ...base,
    folderArchived: false,
    playerMedia: null,
    segments: [],
    translationCues: [],
    settings: { values: {}, captionFormat: null, captionMode: null, captionLanguageOverride: null, glossary: [] },
    language: { mode: null, ids: [], detected: null, detectedLabel: null, mismatch: false },
    ...overrides,
  };
}

function job(overrides: Partial<JobInfo> = {}): JobInfo {
  return {
    id: "job-1",
    kind: "pipeline",
    status: "queued",
    videoId: VIDEO_ID,
    videoTitle: "教材",
    step: null,
    progress: 0,
    attempt: 1,
    error: null,
    createdAt: "2026-11-10T00:00:00Z",
    startedAt: null,
    finishedAt: null,
    resultAssetId: null,
    ...overrides,
  };
}

interface ChunkCall {
  path: string;
  size: number;
  signal: AbortSignal | undefined;
}

interface ClientLog {
  createVideo: Array<{ title: string; folderId: string | null }>;
  createUpload: Array<{ videoId: string; filename: string; contentType: string; size: number }>;
  getUpload: string[];
  cancelUpload: string[];
  completeUpload: Array<{ videoId: string; uploadId: string; query: string }>;
  getVideo: string[];
  getVideoJob: string[];
}

type Responder<T> = () => T | Promise<T>;

function makeClient(overrides: Partial<UploadApiClient> = {}): { client: UploadApiClient; log: ClientLog } {
  const log: ClientLog = {
    createVideo: [],
    createUpload: [],
    getUpload: [],
    cancelUpload: [],
    completeUpload: [],
    getVideo: [],
    getVideoJob: [],
  };
  const client: UploadApiClient = {
    createVideo: async (title, folderId) => {
      log.createVideo.push({ title, folderId });
      return detail(VIDEO_ID);
    },
    createUpload: async (videoId, params) => {
      log.createUpload.push({ videoId, ...params });
      return { uploadId: "up-1", offset: 0, chunkSize: null, size: params.size };
    },
    getUpload: async (videoId) => {
      log.getUpload.push(videoId);
      return { uploadId: "up-1", offset: 0, chunkSize: null, size: 10 };
    },
    cancelUpload: async (videoId, uploadId) => {
      log.cancelUpload.push(`${videoId}/${uploadId}`);
    },
    completeUpload: async (videoId, uploadId, query) => {
      log.completeUpload.push({ videoId, uploadId, query });
      return { video: detail(VIDEO_ID, { mediaKey: "key-1" }), job: null };
    },
    getVideo: async (videoId) => {
      log.getVideo.push(videoId);
      return detail(VIDEO_ID, { mediaKey: "key-1" });
    },
    getVideoJob: async (videoId) => {
      log.getVideoJob.push(videoId);
      return job();
    },
    ...overrides,
  };
  return { client, log };
}

function makeService(
  client: UploadApiClient,
  sendChunk: ChunkSender,
  extra: Partial<UploadServiceDeps> = {},
): { service: UploadService; sleeps: number[]; notices: string[]; refreshes: string[] } {
  const sleeps: number[] = [];
  const notices: string[] = [];
  const refreshes: string[] = [];
  const service = createUploadService({
    client,
    sendChunk,
    sleep: async (ms) => {
      sleeps.push(ms);
    },
    captureLibraryRefresh: () => async (videoId) => {
      refreshes.push(videoId);
    },
    onNotify: (_kind, message) => {
      notices.push(message);
    },
    ...extra,
  });
  return { service, sleeps, notices, refreshes };
}

function fileOf(size: number, name = "lesson.mp4", type = "video/mp4"): File {
  return new File([new Uint8Array(size)], name, { type, lastModified: 1_700_000_000_000 });
}

/** Scripted chunk sender: one responder per call, leftovers reuse the last. */
function scriptedSender(
  responders: Array<Responder<UploadInfo> | ApiError>,
): { sender: ChunkSender; calls: ChunkCall[] } {
  const calls: ChunkCall[] = [];
  let index = 0;
  const sender: ChunkSender = (path, blob, _onProgress, signal) => {
    calls.push({ path, size: blob.size, signal });
    const step = responders[Math.min(index, responders.length - 1)];
    index += 1;
    return typeof step === "function"
      ? Promise.resolve(step())
      : Promise.reject(step);
  };
  return { sender, calls };
}

const okAfter = (offset: number, chunkSize: number | null = null): Responder<UploadInfo> =>
  () => ({ uploadId: "up-1", offset, chunkSize, size: 10 });

async function until(check: () => boolean, steps = 500): Promise<void> {
  for (let i = 0; i < steps && !check(); i += 1) await Promise.resolve();
  if (!check()) throw new Error("condition was not met");
}

function enqueue(service: UploadService, file: File, overrides: Partial<{ autoProcess: boolean; fallbackChunkSize: number; reviewRounds: number; correctionPasses: number }> = {}): UploadTask {
  return service.enqueue({
    file,
    targetVideoId: null,
    folderId: "f-1",
    autoProcess: overrides.autoProcess ?? false,
    reviewRounds: overrides.reviewRounds ?? 0,
    correctionPasses: overrides.correctionPasses,
    languageSelection: overrides.autoProcess
      ? { mode: "fixed", ids: ["en"] }
      : null,
    fallbackChunkSize: overrides.fallbackChunkSize ?? 4,
  });
}

describe("features/upload/service — F01 正常分塊上傳", () => {
  it("keeps the 4 MiB default chunk, offset sequence and one-shot complete", async () => {
    const { client, log } = makeClient({
      createUpload: async (videoId, params) => {
        log.createUpload.push({ videoId, ...params });
        // No server chunk_size: the legacy default applies (app.ts:2352).
        return { uploadId: "up-1", offset: 0, chunkSize: null, size: params.size };
      },
    });
    const { sender, calls } = scriptedSender([okAfter(4 * MIB), okAfter(4 * MIB + 1)]);
    const { service, refreshes, notices } = makeService(client, sender);

    const task = enqueue(service, fileOf(4 * MIB + 1, "lesson.mp4"), {
      fallbackChunkSize: DEFAULT_UPLOAD_CHUNK_BYTES,
    });
    await until(() => task.phase === "done");

    expect(task.chunkSize).toBe(DEFAULT_UPLOAD_CHUNK_BYTES);
    expect(calls.map((call) => call.path)).toEqual([
      `/api/videos/${VIDEO_ID}/uploads/up-1?offset=0`,
      `/api/videos/${VIDEO_ID}/uploads/up-1?offset=${4 * MIB}`,
    ]);
    expect(calls.map((call) => call.size)).toEqual([4 * MIB, 1]);
    // create session body verbatim (app.ts:848-855).
    expect(log.createUpload).toEqual([{
      videoId: VIDEO_ID,
      filename: "lesson.mp4",
      contentType: "video/mp4",
      size: 4 * MIB + 1,
    }]);
    // Title drops the extension (app.ts:2315).
    expect(log.createVideo).toEqual([{ title: "lesson", folderId: "f-1" }]);
    // 完成只生效一次 (F01).
    expect(log.completeUpload).toHaveLength(1);
    expect(log.completeUpload[0].query).toBe(""); // legacy `complete?` suffix
    expect(refreshes).toEqual([VIDEO_ID, VIDEO_ID]);
    expect(notices).toEqual([UPLOAD_COPY.doneWithoutJob]);
    expect(task.result?.video.mediaKey).toBe("key-1");
  });

  it("pins review rounds and correction passes to the selected upload only", async () => {
    const { client, log } = makeClient();
    const { sender } = scriptedSender([okAfter(2)]);
    const { service } = makeService(client, sender);
    const task = enqueue(service, fileOf(2), { autoProcess: true, reviewRounds: 2, correctionPasses: 7 });
    await until(() => task.phase === "done");
    const query = new URLSearchParams(log.completeUpload[0].query);
    expect(query.get("review_rounds")).toBe("2");
    expect(query.get("correction_passes")).toBe("7");
  });

  it("serialises language_selection into the complete query verbatim (app.ts:2374-2379)", async () => {
    const { client, log } = makeClient();
    const { sender } = scriptedSender([okAfter(2)]);
    const { service, notices } = makeService(client, sender);
    const task = enqueue(service, fileOf(2), { autoProcess: true, fallbackChunkSize: 4 });
    await until(() => task.phase === "done");

    expect(log.completeUpload[0].query).toBe(
      "auto_process=1&review_rounds=0&language_selection=%7B%22mode%22%3A%22fixed%22%2C%22ids%22%3A%5B%22en%22%5D%7D",
    );
    expect(notices).toEqual([UPLOAD_COPY.doneWithoutJob]);
  });

  it("reports progress as the legacy `影片上傳中` line and percentage", async () => {
    const { client } = makeClient();
    const { sender } = scriptedSender([okAfter(6), okAfter(10)]);
    const { service } = makeService(client, sender);
    const task = enqueue(service, fileOf(10), { fallbackChunkSize: 4 });
    expect(task.statusText).toBe(UPLOAD_COPY.preparing);
    await until(() => task.phase === "done");
    expect(task.progressPercent).toBe(100);
    // The exact legacy progress sentence (app.ts:2362-2363).
    expect(UPLOAD_COPY.progress(6 * 1024, 10 * 1024, 60)).toBe("影片上傳中：6 KB / 10 KB（60%）");
  });
});

describe("features/upload/service — F02 PUT 成功但回應中斷", () => {
  it("resyncs the server offset first and never re-sends a stored chunk", async () => {
    const { client, log } = makeClient({
      getUpload: async () => {
        log.getUpload.push(VIDEO_ID);
        // The interrupted PUT *was* stored: the server already advanced.
        return { uploadId: "up-1", offset: 8, chunkSize: 4, size: 10 };
      },
    });
    const { sender, calls } = scriptedSender([
      okAfter(4), // chunk 0-4 stored
      { kind: "network", message: "上傳連線中斷，請確認網路後重試。" }, // 4-8 stored, response lost
      okAfter(10),
    ]);
    const { service, sleeps } = makeService(client, sender);
    const task = enqueue(service, fileOf(10));
    await until(() => task.phase === "done");

    // Status consult before any resend (X13), then continue at 8 — no second
    // append for the 4-8 range and no truncation.
    expect(log.getUpload).toHaveLength(1);
    expect(calls.map((call) => call.path)).toEqual([
      "/api/videos/aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa/uploads/up-1?offset=0",
      "/api/videos/aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa/uploads/up-1?offset=4",
      "/api/videos/aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa/uploads/up-1?offset=8",
    ]);
    expect(sleeps).toEqual([1000]); // one bounded backoff (1s)
    expect(log.completeUpload).toHaveLength(1);
  });
});

describe("features/upload/service — F03 409 / 429 / 413 / timeout", () => {
  it("409 corrects to the server offset immediately (no retry burned)", async () => {
    const { client, log } = makeClient();
    const { sender, calls } = scriptedSender([
      createHttpError(409, { error: "offset mismatch", offset: 2 }),
      okAfter(6),
      okAfter(10),
    ]);
    const { service, sleeps } = makeService(client, sender);
    const task = enqueue(service, fileOf(10));
    await until(() => task.phase === "done");

    expect(calls.map((call) => call.path.split("offset=")[1])).toEqual(["0", "2", "6"]);
    expect(sleeps).toEqual([]);
    expect(log.getUpload).toHaveLength(0); // a 409 carries the offset — no GET needed
  });

  it("429 cools down the server retry_after seconds and shows the retry line", async () => {
    const { client } = makeClient();
    const { sender } = scriptedSender([
      createHttpError(429, { retry_after: 7 }),
      okAfter(10),
    ]);
    const { service, sleeps } = makeService(client, sender);
    const task = enqueue(service, fileOf(10));
    await until(() => task.phase === "done");
    expect(sleeps).toEqual([7000]);
    // The exact retry line the dialog/progress show (app.ts:2406-2407).
    expect(UPLOAD_COPY.chunkRetry(7, 1)).toBe("上傳中斷，7 秒後重試（第 1 次）…");
    expect(UPLOAD_COPY.completeRetry(7)).toBe("完成上傳時中斷，7 秒後確認結果…");
  });

  it("429 without retry_after uses the legacy 5s default, clamped 1–60s", async () => {
    const { client } = makeClient();
    const { sender } = scriptedSender([
      createHttpError(429, {}),
      createHttpError(429, { retry_after: 0 }),
      createHttpError(429, { retry_after: 900 }),
      okAfter(10),
    ]);
    const { service, sleeps } = makeService(client, sender);
    const task = enqueue(service, fileOf(10));
    await until(() => task.phase === "done");
    expect(sleeps).toEqual([5000, 5000, 60_000]);
  });

  it("413 explains the chunk-size limit and does not retry", async () => {
    const { client, log } = makeClient();
    // The XHR sender's 413 copy (chunkSender.ts chunkHttpError).
    const tooLarge: ApiError = { ...createHttpError(413, {}), message: CHUNK_TOO_LARGE_MESSAGE };
    const { sender } = scriptedSender([tooLarge]);
    const { service, sleeps, notices } = makeService(client, sender);
    const task = enqueue(service, fileOf(10));
    await until(() => task.phase === "error");

    expect(task.errorMessage).toBe(CHUNK_TOO_LARGE_MESSAGE);
    expect(sleeps).toEqual([]);
    expect(log.completeUpload).toHaveLength(0);
    expect(notices).toEqual([CHUNK_TOO_LARGE_MESSAGE]);
  });

  it("timeouts retry at most five times with 1/2/4/8/8s backoff", async () => {
    const { client, log } = makeClient();
    const timeoutError: ApiError = { kind: "timeout", message: CHUNK_TIMEOUT_MESSAGE, timeoutMs: 300_000 };
    const { sender, calls } = scriptedSender([timeoutError]);
    const { service, sleeps } = makeService(client, sender);
    const task = enqueue(service, fileOf(10));
    await until(() => task.phase === "error");

    // initial attempt + 5 retries (app.ts:2404-2406 `retries > 5`).
    expect(calls).toHaveLength(6);
    expect(sleeps).toEqual([1000, 2000, 4000, 8000, 8000]);
    // Each retry consulted the server offset first (X13).
    expect(log.getUpload).toHaveLength(5);
    expect(task.errorMessage).toBe(CHUNK_TIMEOUT_MESSAGE);
  });
});

describe("features/upload/service — F04 取消、重選檔案", () => {
  it("真正取消 aborts the XHR and DELETEs the server session", async () => {
    const { client, log } = makeClient();
    const signals: Array<AbortSignal | undefined> = [];
    const sender: ChunkSender = (_path, _blob, _onProgress, signal) =>
      new Promise<UploadInfo>((_resolve, reject) => {
        signals.push(signal);
        signal?.addEventListener("abort", () => {
          reject({ kind: "cancelled", message: CHUNK_CANCELLED_MESSAGE });
        });
      });
    const { service } = makeService(client, sender);
    const task = enqueue(service, fileOf(10));
    await until(() => signals.length === 1);
    expect(task.phase).toBe("uploading");

    service.cancelTask(task.id);
    await until(() => task.phase === "cancelled");

    expect(signals[0]?.aborted).toBe(true);
    expect(log.cancelUpload).toEqual([`${VIDEO_ID}/up-1`]);
    expect(task.statusText).toBe(CHUNK_CANCELLED_MESSAGE);
  });

  it("re-selecting a different file deletes the stale session first", async () => {
    const order: string[] = [];
    let attempt = 0;
    const { client, log } = makeClient({
      createUpload: async (videoId, params) => {
        log.createUpload.push({ videoId, ...params });
        order.push(`create:${params.filename}`);
        return { uploadId: `up-${params.filename}`, offset: 0, chunkSize: 4, size: params.size };
      },
      cancelUpload: async (_videoId, uploadId) => {
        log.cancelUpload.push(uploadId);
        order.push(`delete:${uploadId}`);
      },
      completeUpload: async (videoId, uploadId, query) => {
        log.completeUpload.push({ videoId, uploadId, query });
        return { video: detail(VIDEO_ID, { mediaKey: "key-1" }), job: null };
      },
    });
    // Both attempts die on their first chunk; the session records survive.
    const sender: ChunkSender = () => {
      attempt += 1;
      return Promise.reject(createHttpError(413, {}));
    };
    const { service } = makeService(client, sender);

    const taskA = service.enqueue({
      file: fileOf(8, "a.mp4"),
      targetVideoId: VIDEO_ID,
      folderId: "f-1",
      autoProcess: false,
      languageSelection: null,
      fallbackChunkSize: 4,
    });
    await until(() => taskA.phase === "error");

    const taskB = service.enqueue({
      file: fileOf(8, "b.mp4"),
      targetVideoId: VIDEO_ID,
      folderId: "f-1",
      autoProcess: false,
      languageSelection: null,
      fallbackChunkSize: 4,
    });
    await until(() => taskB.phase === "error");

    // The stale session is deleted before the replacement session is created.
    expect(order).toEqual(["create:a.mp4", "delete:up-a.mp4", "create:b.mp4"]);
    expect(attempt).toBe(2);
  });

  it("re-selecting the identical file resumes the server session (GET first)", async () => {
    const { client, log } = makeClient({
      getUpload: async () => {
        log.getUpload.push(VIDEO_ID);
        return { uploadId: "up-1", offset: 4, chunkSize: 4, size: 8 };
      },
    });
    const { sender, calls } = scriptedSender([createHttpError(413, {})]);
    const { service } = makeService(client, sender);
    const file = fileOf(8);
    const first = enqueue(service, file);
    await until(() => first.phase === "error");

    const second = enqueue(service, file);
    await until(() => second.phase === "done" || second.phase === "error");

    // Resume: one create for the first attempt only, then GET resync.
    expect(log.createUpload).toHaveLength(1);
    expect(log.getUpload).toHaveLength(1);
    expect(calls[calls.length - 1].path).toContain("offset=4");
  });
});

describe("features/upload/service — F05 完成回應遺失", () => {
  it.each([false, true])("uses the replacement target's original media key (server applied=%s)", async (applied) => {
    const getVideoIds: string[] = [];
    let mediaKey = "original-media";
    const { client, log } = makeClient({
      getVideo: async (id) => {
        getVideoIds.push(id);
        return detail(id, { mediaKey });
      },
      completeUpload: async () => {
        if (applied) mediaKey = "replaced-media";
        throw createHttpError(404, {});
      },
      getUpload: async () => { throw createHttpError(404, {}); },
    });
    const { sender } = scriptedSender([okAfter(8)]);
    const { service } = makeService(client, sender);
    const task = service.enqueue({
      file: fileOf(8),
      targetVideoId: VIDEO_ID,
      folderId: "f-1",
      autoProcess: false,
      languageSelection: null,
      fallbackChunkSize: 4,
    });
    await until(() => task.phase === "done" || task.phase === "error");

    expect(getVideoIds).toEqual([VIDEO_ID, VIDEO_ID]);
    expect(log.createVideo).toHaveLength(0);
    expect(log.getVideoJob).toEqual(applied ? [VIDEO_ID] : []);
    expect(task.phase).toBe(applied ? "done" : "error");
    expect(task.result?.video.mediaKey).toBe(applied ? "replaced-media" : undefined);
  });

  it("confirms through upload status + media_key change, never rebuilding the video", async () => {
    const { client, log } = makeClient({
      completeUpload: async (videoId, uploadId, query) => {
        log.completeUpload.push({ videoId, uploadId, query });
        // The request succeeded server-side; the response was lost.
        throw { kind: "network", message: "上傳連線中斷，請確認網路後重試。" };
      },
      getUpload: async () => {
        log.getUpload.push(VIDEO_ID);
        throw createHttpError(404, {});
      },
      getVideo: async (videoId) => {
        log.getVideo.push(videoId);
        return detail(VIDEO_ID, { mediaKey: "key-2" }); // media_key changed
      },
      getVideoJob: async (videoId) => {
        log.getVideoJob.push(videoId);
        return job({ id: "job-9" });
      },
    });
    const { sender, calls } = scriptedSender([okAfter(8)]);
    const { service, sleeps, notices } = makeService(client, sender);
    const task = enqueue(service, fileOf(8));
    await until(() => task.phase === "done");

    expect(log.completeUpload).toHaveLength(1); // 完成只生效一次
    expect(log.createVideo).toHaveLength(1);
    expect(log.createUpload).toHaveLength(1);
    expect(log.getUpload).toHaveLength(1);
    expect(log.getVideo).toEqual([VIDEO_ID]);
    expect(log.getVideoJob).toEqual([VIDEO_ID]);
    expect(sleeps).toEqual([1000]);
    expect(calls).toHaveLength(1);
    expect(task.result?.job?.id).toBe("job-9");
    expect(notices).toEqual([UPLOAD_COPY.doneWithJob]);
  });

  it("recovers a 409-complete without offset only when media_key changed", async () => {
    const { client, log } = makeClient({
      completeUpload: async (videoId, uploadId, query) => {
        log.completeUpload.push({ videoId, uploadId, query });
        throw createHttpError(409, { error: "processing already active" }); // no offset
      },
      getVideo: async (videoId) => {
        log.getVideo.push(videoId);
        return detail(VIDEO_ID, { mediaKey: "key-2" });
      },
    });
    const { sender } = scriptedSender([okAfter(8)]);
    const { service } = makeService(client, sender);
    const task = enqueue(service, fileOf(8));
    await until(() => task.phase === "done");
    expect(log.completeUpload).toHaveLength(1);
    expect(log.getVideoJob).toEqual([VIDEO_ID]);
  });

  it.each([404, 409, 503, 507])("waits for a claimed audio upload after HTTP %d", async (status) => {
    let probes = 0;
    const { client, log } = makeClient({
      getUpload: async (_videoId, uploadId, _signal, includeFinalizing) => {
        expect(includeFinalizing).toBe(true);
        probes += 1;
        if (probes === 1 || probes === 3) throw createHttpError(503, {});
        if (probes > 9) throw createHttpError(404, {});
        return { uploadId, offset: 8, chunkSize: 8, size: 8, finalizing: true };
      },
      getVideo: async (videoId) => detail(videoId, { mediaKey: probes > 9 ? "saved-audio" : "" }),
      getVideoJob: async () => probes > 9 ? job() : null,
      completeUpload: async (videoId, uploadId, query) => {
        log.completeUpload.push({ videoId, uploadId, query });
        throw createHttpError(status, {});
      },
    });
    const { sender } = scriptedSender([okAfter(8)]);
    const { service } = makeService(client, sender);
    const task = service.enqueue({
      file: fileOf(8, "recording.wav", "audio/wav"),
      targetVideoId: VIDEO_ID,
      folderId: null,
      autoProcess: true,
      languageSelection: { mode: "auto", ids: [] },
      fallbackChunkSize: 8,
    });
    await until(() => task.phase === "done");
    expect(task.result?.job?.id).toBe("job-1");
    expect(probes).toBe(10);
    expect(log.createUpload).toHaveLength(1);
    expect(log.completeUpload).toHaveLength(1);
  });

  it.each([false, true])("does not report a previous job for a replaced audio upload (AI available: %s)", async (autoProcess) => {
    let saved = false;
    const { client, log } = makeClient({
      getVideo: async () => detail(VIDEO_ID, { mediaKey: saved ? "new-audio" : "old-media" }),
      getVideoJob: async () => job({ id: "old-job", status: "completed" }),
      completeUpload: async (videoId, uploadId, query) => {
        log.completeUpload.push({ videoId, uploadId, query });
        saved = true;
        throw createHttpError(409, { error: "completion response lost" });
      },
    });
    const { sender } = scriptedSender([okAfter(8)]);
    const { service, notices } = makeService(client, sender);
    const task = service.enqueue({
      file: new File([new Uint8Array(8)], "recording.mp3", { type: "audio/mpeg" }),
      targetVideoId: VIDEO_ID,
      folderId: "f-1",
      autoProcess,
      languageSelection: autoProcess ? { mode: "auto", ids: [] } : null,
      fallbackChunkSize: 8,
    });
    await until(() => task.phase === "done");
    expect(task.result?.video.mediaKey).toBe("new-audio");
    expect(task.result?.job).toBeNull();
    expect(log.completeUpload).toHaveLength(1);
    expect(notices[0]).toContain(autoProcess ? "尚未確認排程" : "服務尚未就緒");
  });

  it("fails instead of looping when the session vanished and the media never changed", async () => {
    const { client, log } = makeClient({
      completeUpload: async (videoId, uploadId, query) => {
        log.completeUpload.push({ videoId, uploadId, query });
        throw createHttpError(404, {});
      },
      getUpload: async () => {
        log.getUpload.push(VIDEO_ID);
        throw createHttpError(404, {});
      },
      getVideo: async (videoId) => {
        log.getVideo.push(videoId);
        return detail(VIDEO_ID, { mediaKey: "" }); // unchanged (previous "")
      },
    });
    const { sender } = scriptedSender([okAfter(8)]);
    const { service } = makeService(client, sender);
    const task = enqueue(service, fileOf(8));
    await until(() => task.phase === "error");
    expect(log.completeUpload).toHaveLength(1);
    expect(task.errorMessage).toBe("Request failed (404)");
  });
});

describe("features/upload/fileValidation — F06 檔名、MIME、空檔、格式、大檔", () => {
  it("blocks empty and unnamed files with understandable prompts", () => {
    expect(inspectUploadFile(fileOf(0), 100).error).toBe(EMPTY_FILE_MESSAGE);
    expect(inspectUploadFile(new File([new Uint8Array(1)], " "), 100).error).toBe(INVALID_NAME_MESSAGE);
  });

  it("blocks oversized files with the legacy size copy", () => {
    const check = inspectUploadFile(fileOf(5), 4);
    expect(check.error).toBe(tooLargeMessage(4));
  });

  it("hints on foreign MIME+extension but lets the server decide (not extension-trusted)", () => {
    const check = inspectUploadFile(new File([new Uint8Array(1)], "notes.txt", { type: "text/plain" }), 100);
    expect(check.error).toBeNull();
    expect(check.hint).toBe(UNSUPPORTED_TYPE_HINT);
    // Empty MIME with a known extension is fine (browsers omit it for MKV).
    expect(inspectUploadFile(new File([new Uint8Array(1)], "clip.mkv", { type: "" }), 100).hint).toBeNull();
    // A known MIME distrusting the extension is still accepted.
    expect(inspectUploadFile(new File([new Uint8Array(1)], "clip.bin", { type: "video/webm" }), 100).hint).toBeNull();
  });

  it("falls back to application/octet-stream in the create body (app.ts:853)", async () => {
    const { client, log } = makeClient();
    const { sender } = scriptedSender([okAfter(4)]);
    const { service } = makeService(client, sender);
    const task = enqueue(service, fileOf(4, "clip.weird", ""));
    await until(() => task.phase === "done");
    expect(log.createUpload[0].contentType).toBe("application/octet-stream");
  });
});

describe("features/upload/service — F05 探查暫時失敗", () => {
  it("complete 404 + transient status probe still confirms via media_key change (legacy app.ts:2454-2466)", async () => {
    const { client, log } = makeClient({
      completeUpload: async (videoId, uploadId, query) => {
        log.completeUpload.push({ videoId, uploadId, query });
        throw createHttpError(404, {}); // session consumed: a previous complete landed
      },
      getUpload: async () => {
        log.getUpload.push(VIDEO_ID);
        throw createHttpError(503, {}); // transient probe failure must NOT skip the confirmation
      },
      getVideo: async (videoId) => {
        log.getVideo.push(videoId);
        return detail(VIDEO_ID, { mediaKey: "key-2" }); // media_key changed → success (F05)
      },
      getVideoJob: async (videoId) => {
        log.getVideoJob.push(videoId);
        return job({ id: "job-9" });
      },
    });
    const { sender } = scriptedSender([okAfter(8)]);
    const { service } = makeService(client, sender);
    const task = enqueue(service, fileOf(8));
    await until(() => task.phase === "done");

    expect(log.completeUpload).toHaveLength(1);
    expect(log.createVideo).toHaveLength(1);
    expect(log.createUpload).toHaveLength(1);
  });
});
