import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import JobCenterPanel from "@/features/workspace/JobCenterPanel.vue";
import { useJobsStore, JOB_ACTION_NOTICES } from "@/stores/jobs";
import { useLibraryStore } from "@/stores/library";
import { useToast } from "@/composables/useToast";
import type { WorkspaceJobsApi, WorkspaceLibraryClient } from "@/api/clients/workspace";
import type { AppConfigInfo, JobDetailInfo, VideoDetailInfo } from "@/api/types";
import {
  jobCenterNote,
  jobDetailText,
  jobElapsedText,
  jobStatusText,
  jobTitleText,
} from "@/features/jobs/jobText";

// J01–J05 (X29): the job center against the legacy contract
// (app.ts:5339-5504). One polling owner, hidden-tab pausing with flush-on-
// return, unmount silence, transient-load resilience and out-of-order reply
// protection are asserted directly.

const VIDEO_ID = "aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa";

let pinia = createPinia();
let wrappers: VueWrapper[] = [];
let jobCalls = 0;
let listQueue: Array<() => Promise<JobDetailInfo[]>> = [];
let actionCalls: string[] = [];
let notices: string[] = [];
let hidden = false;

const CONFIG_OK: AppConfigInfo = {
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

function jobFixture(overrides: Partial<JobDetailInfo> = {}): JobDetailInfo {
  return {
    id: "job-1",
    kind: "pipeline",
    status: "running",
    videoId: VIDEO_ID,
    videoTitle: "教材",
    step: "轉錄中",
    progress: 40,
    attempt: 2,
    error: null,
    createdAt: "2026-11-10T00:00:00.000Z",
    startedAt: "2026-11-10T00:00:01.000Z",
    finishedAt: null,
    resultAssetId: null,
    checkpoint: null,
    ...overrides,
  };
}

function detailFixture(id: string): VideoDetailInfo {
  return {
    id,
    title: "教材",
    translatedTitle: null,
    filename: "clip.mp4",
    folderId: null,
    hasMedia: true,
    durationMs: 0,
    mediaSizeBytes: 0,
    mediaKey: "key-1",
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
  };
}

function jobsDouble(overrides: Partial<WorkspaceJobsApi> = {}): WorkspaceJobsApi {
  return {
    listJobs: async () => {
      jobCalls += 1;
      const next = listQueue.shift();
      if (next) return next();
      return [];
    },
    runJobAction: async (jobId, action) => {
      actionCalls.push(`${jobId}/${action}`);
    },
    ...overrides,
  };
}

function libraryDouble(): WorkspaceLibraryClient {
  return {
    getSession: async () => ({ authenticated: true, email: "a@b.c", displayName: null, authEnabled: true, adminRole: false }),
    getConfig: async () => CONFIG_OK,
    listVideos: async () => ({ videos: [], total: 0 }),
    listFolders: async () => ({ folders: [] }),
    getVideoJob: async () => null,
    logout: async () => undefined,
    getVideo: async (id) => detailFixture(id),
    listAllVideos: async () => ({ videos: [], total: 0 }),
    createFolder: async () => ({ id: "f-1", name: "x", archived: false, videoCount: 0, playableCount: null, totalDurationMs: null, mediaSizeBytes: null, updatedAt: null }),
    updateFolder: async () => undefined,
    deleteFolder: async () => ({ name: "x", videoCount: 0 }),
    getFolderOrder: async () => ({ videos: [], revision: 1 }),
    putFolderOrder: async () => undefined,
    listMoveUndos: async () => [],
    undoMove: async () => undefined,
    moveVideos: async () => undefined,
    updateVideo: async (id) => detailFixture(id),
    deleteVideo: async () => undefined,
    refetchVideo: async (id) => detailFixture(id),
  };
}

function mountPanel(): VueWrapper {
  const wrapper = mount(JobCenterPanel, {
    global: { plugins: [pinia], stubs: { teleport: true } },
    attachTo: document.body,
  });
  wrappers.push(wrapper);
  return wrapper;
}

beforeEach(() => {
  pinia = createPinia();
  setActivePinia(pinia);
  vi.useFakeTimers();
  jobCalls = 0;
  listQueue = [];
  actionCalls = [];
  notices = [];
  hidden = false;
  Object.defineProperty(document, "hidden", { configurable: true, get: () => hidden });
  useToast().clear();
  useLibraryStore().setClient(libraryDouble());
  useJobsStore().setDeps({
    client: jobsDouble(),
    config: () => CONFIG_OK,
    onTerminal: () => undefined,
    onNotice: (kind, message) => {
      notices.push(`${kind}:${message}`);
    },
  });
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  vi.useRealTimers();
  Reflect.deleteProperty(document, "hidden");
  document.body.innerHTML = "";
});

describe("features/workspace/JobCenterPanel — J01 job list / logs / retry", () => {
  it("polls with exactly one owner and renders the legacy rows", async () => {
    listQueue.push(async () => [jobFixture()]);
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    await flushPromises();
    expect(jobCalls).toBe(1);

    const row = wrapper.get(".job-row");
    expect(row.get(".job-row-title").text()).toBe(jobTitleText(jobFixture()));
    expect(row.get(".job-row-status").text()).toBe(jobStatusText(jobFixture()));
    const detail = row.get(".job-row-detail").text();
    expect(detail.startsWith("轉錄中 · 40% · 第 2 次執行 · 已執行 ")).toBe(true);
    expect(row.get('a[href="/api/jobs/job-1/logs?download=1"]').text()).toBe("下載日誌");
    // 開啟影片 + 取消 for running work; no retry yet.
    expect(row.findAll("button").map((button) => button.text())).toContain("開啟影片");
    expect(row.findAll("button").map((button) => button.text())).toContain("取消");
    expect(row.findAll("button").map((button) => button.text())).not.toContain("重試");

    // The 3s cadence is served by the single poller — one request per tick.
    listQueue.push(async () => [jobFixture()]);
    await vi.advanceTimersByTimeAsync(3000);
    await flushPromises();
    expect(jobCalls).toBe(2);
  });

  it("keeps 日誌/輸出/取消/重試 entries per the legacy status matrix", async () => {
    listQueue.push(async () => [
      jobFixture({
        id: "job-out",
        status: "completed",
        kind: "audio-export",
        resultAssetId: "asset-9",
        finishedAt: "2026-11-10T00:02:00.000Z",
      }),
      jobFixture({ id: "job-failed", status: "failed", kind: "transcribe", error: "轉錄服務回應逾時。" }),
    ]);
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    await flushPromises();

    const out = wrapper.get('[data-job-id="job-out"]');
    expect(out.get(`a[href="/api/videos/${VIDEO_ID}/exports/asset-9"]`).text()).toBe("下載輸出檔");
    expect(out.findAll("button").map((button) => button.text())).not.toContain("重試");
    expect(out.get(".job-row-detail").text()).toContain("耗時 ");

    const failed = wrapper.get('[data-job-id="job-failed"]');
    expect(failed.get(".job-row-detail").text()).toContain("轉錄服務回應逾時。");
    const retry = failed.findAll("button").find((button) => button.text() === "重試");
    expect(retry).toBeTruthy();

    await retry?.trigger("click");
    await flushPromises();
    expect(actionCalls).toEqual(["job-failed/retry"]);
    expect(notices).toContain(`success:${JOB_ACTION_NOTICES.retry}`);
  });

  it("shows the stage a queued video is waiting for", async () => {
    listQueue.push(async () => [
      jobFixture({ id: "speech", status: "queued", step: "等待轉錄", progress: 0, startedAt: null }),
      jobFixture({ id: "correction", status: "queued", step: "等待 AI 校正", progress: 48 }),
    ]);
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    await flushPromises();

    expect(wrapper.get('[data-job-id="speech"] .job-row-detail').text()).toContain("等待轉錄 · 0%");
    const correction = wrapper.get('[data-job-id="correction"]');
    expect(correction.get(".job-row-detail").text()).toContain("等待 AI 校正 · 48%");
    expect(correction.findAll("button").map((button) => button.text())).toContain("取消");
  });

  it("keeps running work on top and folds away older finished jobs", async () => {
    const finished = Array.from({ length: 13 }, (_, index) => jobFixture({
      id: `done-${index}`, status: "completed", progress: 100, attempt: 1, finishedAt: "2026-11-10T00:02:01.000Z",
    }));
    listQueue.push(async () => [finished[0], jobFixture({ id: "live", progress: 46 }), ...finished.slice(1)]);
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    await flushPromises();

    const active = wrapper.get("[data-testid='jobs-active']");
    expect(active.get("h3").text()).toBe("進行中1");
    expect(active.findAll(".job-row").map((row) => row.attributes("data-job-id"))).toEqual(["live"]);
    const bar = active.get("[role='progressbar']");
    expect(bar.attributes("aria-valuenow")).toBe("46");
    expect(bar.attributes("aria-label")).toBe("「教材」的進度");

    const done = wrapper.get("[data-testid='jobs-finished']");
    expect(done.get("h3").text()).toBe("已結束13");
    expect(done.findAll(".job-row")).toHaveLength(10);
    expect(done.find("[role='progressbar']").exists()).toBe(false);
    // A finished job says how long it took and when it ended, not "100%".
    expect(done.get(".job-row-detail").text()).toMatch(/^耗時 02:00 · /);
    const more = done.findAll("button").find((button) => button.text() === "顯示更早的 3 筆");
    await more?.trigger("click");
    expect(done.findAll(".job-row")).toHaveLength(13);
    expect(done.text()).not.toContain("顯示更早的");
  });

  it("shows the empty copy and the key-missing note (app.ts:5384-5388)", async () => {
    useJobsStore().setDeps({ config: () => ({ ...CONFIG_OK, aiAvailable: false }) });
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    await flushPromises();
    expect(wrapper.get("#jobCenterNote").text()).toBe(
      "尚未設定 翻譯、摘要與小節所需的服務金鑰，這些工作不會啟動；網址匯入仍可在背景下載。",
    );
    expect(wrapper.get(".job-center-empty").text()).toBe("目前沒有工作紀錄。");
    expect(jobCenterNote(null)).toBe(
      "尚未設定 轉錄、翻譯、摘要與小節所需的服務金鑰，這些工作不會啟動；網址匯入仍可在背景下載。",
    );
  });
});

describe("features/workspace/JobCenterPanel — J02 cancel/retry without duplicates", () => {
  it("ignores repeat clicks while the action POST is in flight", async () => {
    listQueue.push(async () => [jobFixture({ kind: "audio-export" })]);
    let releaseAction!: (() => void) | null;
    useJobsStore().setDeps({
      client: jobsDouble({
        runJobAction: async (jobId, action) => {
          actionCalls.push(`${jobId}/${action}`);
          await new Promise<void>((resolve) => {
            releaseAction = resolve;
          });
        },
      }),
    });
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    await flushPromises();

    const cancel = wrapper.findAll("button").find((button) => button.text() === "取消");
    await cancel?.trigger("click");
    await cancel?.trigger("click");
    await cancel?.trigger("click");
    await flushPromises();
    expect(actionCalls).toEqual(["job-1/cancel"]);
    expect(cancel?.attributes("disabled")).toBeDefined();

    listQueue.push(async () => [jobFixture({ status: "cancelled" })]);
    releaseAction?.();
    await flushPromises();
    // X29: accepted ≠ finished — the legacy copy says so, then the row is
    // restored from the server state machine.
    expect(notices).toContain(`success:${JOB_ACTION_NOTICES.cancel}`);
    await vi.advanceTimersByTimeAsync(0);
    await flushPromises();
    expect(jobCalls).toBeGreaterThanOrEqual(2);
    expect(wrapper.get(".job-row-status").text()).toContain("已取消");
  });
});

describe("features/workspace/JobCenterPanel — J03 polling lifecycle", () => {
  it("skips hidden tabs, flushes on return and dies with the panel", async () => {
    listQueue.push(async () => [jobFixture()]);
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    await flushPromises();
    expect(jobCalls).toBe(1);

    // Hidden: ticks keep their cadence but never fetch (legacy setVisibleInterval).
    hidden = true;
    await vi.advanceTimersByTimeAsync(9000);
    await flushPromises();
    expect(jobCalls).toBe(1);

    // Returning to the tab flushes one refresh at once.
    hidden = false;
    listQueue.push(async () => [jobFixture()]);
    document.dispatchEvent(new Event("visibilitychange"));
    await flushPromises();
    expect(jobCalls).toBe(2);

    // Unmount: no request ever again, no timer accumulation.
    wrapper.unmount();
    wrappers = [];
    await vi.advanceTimersByTimeAsync(30_000);
    await flushPromises();
    expect(jobCalls).toBe(2);

    // A remount gets its own single owner again (fresh immediate tick).
    listQueue.push(async () => []);
    const again = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    await flushPromises();
    expect(jobCalls).toBe(3);
    again.unmount();
    wrappers = [];
  });
});

describe("features/workspace/JobCenterPanel — J04 transient failures keep the screen", () => {
  it("keeps rows and never marks a job failed on a load error", async () => {
    listQueue.push(async () => [jobFixture()]);
    listQueue.push(async () => {
      throw new Error("連線中斷。");
    });
    listQueue.push(async () => [jobFixture()]);
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    await flushPromises();
    expect(wrapper.get(".job-row-status").text()).toContain("處理中");

    await vi.advanceTimersByTimeAsync(3000);
    await flushPromises();
    // Rows stay; the note explains the load failure — the job is NOT 失敗.
    expect(wrapper.findAll(".job-row")).toHaveLength(1);
    expect(wrapper.get("#jobCenterNote").text()).toBe("無法載入工作：連線中斷。");
    expect(wrapper.get(".job-row-status").text()).toContain("處理中");
    expect(wrapper.get(".job-row-status").text()).not.toContain("失敗");

    // Recovery restores the standing note.
    await vi.advanceTimersByTimeAsync(3000);
    await flushPromises();
    expect(wrapper.get("#jobCenterNote").text()).toBe("關閉頁面後，工作仍會繼續執行。");
  });
});

describe("stores/jobs — J05 stale replies never overwrite newer ones", () => {
  it("applies results in request order, not reply order", async () => {
    const store = useJobsStore();
    let releaseFirst!: ((value: JobDetailInfo[]) => void) | null;
    let releaseSecond!: ((value: JobDetailInfo[]) => void) | null;
    let order = 0;
    useJobsStore().setDeps({
      client: jobsDouble({
        listJobs: async () => {
          order += 1;
          return new Promise((resolve) => {
            if (order === 1) releaseFirst = resolve;
            else releaseSecond = resolve;
          });
        },
      }),
    });

    const first = store.refresh();
    const second = store.refresh();
    // The NEWER reply lands first…
    releaseSecond?.([jobFixture({ id: "job-new" })]);
    await second;
    expect(store.jobs.map((item) => item.id)).toEqual(["job-new"]);
    // …then the older one — it must not clobber the list (J05).
    releaseFirst?.([jobFixture({ id: "job-old" }), jobFixture({ id: "job-old-2" })]);
    await first;
    expect(store.jobs.map((item) => item.id)).toEqual(["job-new"]);
  });

  it("keeps the legacy job text rules (app.ts:5298-5312, 5402-5421)", () => {
    const running = jobFixture();
    const now = Date.parse("2026-11-10T00:00:11.000Z");
    expect(jobElapsedText(running, now)).toBe("已執行 00:10");
    expect(jobElapsedText(jobFixture({ status: "queued", startedAt: null }), now)).toBe("已等待 00:11");
    expect(jobElapsedText(jobFixture({ status: "completed", finishedAt: "2026-11-10T00:00:06.000Z" }), now)).toBe("耗時 00:05");
    expect(jobDetailText(jobFixture({ step: null }), now)).toBe("40% · 第 2 次執行 · 已執行 00:10");
    expect(jobDetailText(jobFixture({ attempt: 1, step: null, error: "boom" }), now)).toBe("40% · 已執行 00:10 · boom");
  });
});
