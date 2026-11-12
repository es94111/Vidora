import { afterEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import AudioExportDialog from "@/features/audio/AudioExportDialog.vue";
import {
  audioExportAssetPath,
  createAudioExportClient,
  type AudioExportClient,
  type AudioExportFormat,
} from "@/features/audio/audioExport";
import type { WorkspaceTransferClient } from "@/api/clients/workspace";
import type { JobDetailInfo, JobInfo } from "@/api/types";

const VIDEO_ID = "video-7";
const ASSET_ID = "asset-8";
let wrappers: VueWrapper[] = [];

function job(overrides: Partial<JobInfo> = {}): JobInfo {
  return {
    id: "job-1",
    kind: "audio-export",
    status: "queued",
    videoId: VIDEO_ID,
    videoTitle: "測試影片",
    step: "排隊中",
    progress: 0,
    attempt: 1,
    error: null,
    createdAt: "2026-05-04T12:00:00Z",
    startedAt: null,
    finishedAt: null,
    resultAssetId: null,
    ...overrides,
  };
}

function detailedJob(overrides: Partial<JobInfo> = {}): JobDetailInfo {
  return {
    ...job(overrides),
    checkpoint: { embedVideo: null, translationPreviewId: null },
  };
}

function mountDialog(client: AudioExportClient): VueWrapper {
  const wrapper = mount(AudioExportDialog, {
    props: { open: true, videoId: VIDEO_ID, client },
    global: { stubs: { teleport: true } },
    attachTo: document.body,
  });
  wrappers.push(wrapper);
  return wrapper;
}

function fakeAudioClient(options: {
  start?: (format: AudioExportFormat) => Promise<JobDetailInfo>;
  latestJobs?: Array<JobInfo | null>;
  jobs?: Array<JobInfo | null>;
} = {}): AudioExportClient & {
  starts: AudioExportFormat[];
  polls: number;
  latestLookups: number;
  jobIds: string[];
} {
  const state = { starts: [] as AudioExportFormat[], polls: 0, latestLookups: 0, jobIds: [] as string[] };
  const latestJobs = [...(options.latestJobs ?? [null])];
  const pendingJobs = [...(options.jobs ?? [null])];
  const nextJob = (queue: Array<JobInfo | null>): JobInfo | null =>
    queue.length > 1 ? queue.shift() ?? null : queue[0] ?? null;
  return {
    ...state,
    async start(_videoId, format) {
      state.starts.push(format);
      return options.start ? options.start(format) : detailedJob({ status: "completed", resultAssetId: ASSET_ID });
    },
    async getLatestVideoJob() {
      state.latestLookups += 1;
      return nextJob(latestJobs);
    },
    async getJob(jobId) {
      state.polls += 1;
      state.jobIds.push(jobId);
      return nextJob(pendingJobs);
    },
    get starts() { return state.starts; },
    get polls() { return state.polls; },
    get latestLookups() { return state.latestLookups; },
    get jobIds() { return state.jobIds; },
  };
}

afterEach(() => {
  for (const wrapper of wrappers) {
    if (!wrapper.vm.$.isUnmounted) wrapper.unmount();
  }
  wrappers = [];
  document.body.innerHTML = "";
  vi.useRealTimers();
});

describe("audio export client", () => {
  it("uses the owned video job contract and fetches tracked work by immutable ID", async () => {
    const startVideoJob = vi.fn(async () => detailedJob());
    const getVideoJob = vi.fn(async () => job());
    const transport = { send: vi.fn(async () => ({ status: 200, body: { job: detailedJob({ id: "job/2" }) } })) };
    const client = createAudioExportClient({ startVideoJob, getVideoJob } as unknown as Pick<
      WorkspaceTransferClient,
      "startVideoJob" | "getVideoJob"
    >, transport);

    await client.start(VIDEO_ID, "m4a");
    expect(startVideoJob).toHaveBeenCalledWith(VIDEO_ID, "audio-export", { format: "m4a" }, "", undefined);
    expect(await client.getLatestVideoJob(VIDEO_ID)).toEqual(job());
    expect(getVideoJob).toHaveBeenCalledWith(VIDEO_ID, undefined);
    expect(await client.getJob("job/2")).toMatchObject({ id: "job/2", kind: "audio-export" });
    expect(transport.send).toHaveBeenCalledWith("/api/jobs/job%2F2", { signal: undefined });
  });

  it("builds an encoded private export download path", () => {
    expect(audioExportAssetPath("video/a", "asset b")).toBe("/api/videos/video%2Fa/exports/asset%20b");
  });
});

describe("AudioExportDialog", () => {
  it("submits M4A as AAC and exposes the completed export download", async () => {
    const client = fakeAudioClient();
    const wrapper = mountDialog(client);
    await flushPromises();

    expect(wrapper.text()).toContain("M4A（AAC 音訊）");
    expect(wrapper.text()).toContain("不是原始或無損輸出");
    await wrapper.get('input[value="m4a"]').setValue();
    await wrapper.get('[data-testid="audio-export-start"]').trigger("click");
    await flushPromises();

    expect(client.starts).toEqual(["m4a"]);
    expect(wrapper.get('[data-testid="audio-export-status"]').text()).toBe("音訊匯出完成");
    expect(wrapper.get('[data-testid="audio-export-download"]').attributes("href"))
      .toBe(`/api/videos/${VIDEO_ID}/exports/${ASSET_ID}`);
    expect(wrapper.get('[data-testid="audio-export-start"]').classes()).toContain("primary-button");
    expect(wrapper.get('[data-testid="audio-export-download"]').classes()).toContain("primary-button");
    expect(wrapper.find(".audio-export-close").exists()).toBe(false);
    expect(wrapper.find(".outline-button").exists()).toBe(true);
  });

  it.each([
    { status: "completed", error: null, assetId: ASSET_ID, label: "completed output" },
    { status: "failed", error: "FFmpeg 轉碼失敗", assetId: null, label: "failed status" },
  ] as const)("restores $label when reopened", async ({ status, error, assetId }) => {
    const client = fakeAudioClient({
      start: async () => detailedJob({ status: "running", progress: 32 }),
      latestJobs: [null, job({ status, error, resultAssetId: assetId })],
    });
    const wrapper = mountDialog(client);
    await flushPromises();

    await wrapper.get('[data-testid="audio-export-start"]').trigger("click");
    await flushPromises();
    await wrapper.setProps({ open: false });
    await wrapper.setProps({ open: true });
    await flushPromises();

    expect(wrapper.get('[data-testid="audio-export-status"]').text()).toContain(status === "completed" ? "音訊匯出完成" : error);
    if (assetId) {
      expect(wrapper.get('[data-testid="audio-export-download"]').attributes("href"))
        .toBe(`/api/videos/${VIDEO_ID}/exports/${assetId}`);
    } else {
      expect(wrapper.find('[data-testid="audio-export-download"]').exists()).toBe(false);
      expect(wrapper.get('[role="alert"]').text()).toContain(error);
    }
  });

  it("polls a running job until its output is ready", async () => {
    vi.useFakeTimers();
    const client = fakeAudioClient({
      start: async () => detailedJob({ status: "running", progress: 34, step: "轉碼音訊" }),
      latestJobs: [null, job({ id: "newer-unrelated-job", kind: "pipeline" })],
      jobs: [job({ status: "completed", progress: 100, resultAssetId: ASSET_ID })],
    });
    const wrapper = mountDialog(client);
    await flushPromises();

    await wrapper.get('[data-testid="audio-export-start"]').trigger("click");
    await flushPromises();
    expect(wrapper.get('[data-testid="audio-export-progress"]').attributes("value")).toBe("34");

    await vi.advanceTimersByTimeAsync(1200);
    await flushPromises();
    expect(wrapper.find('[data-testid="audio-export-download"]').exists()).toBe(true);
    expect(client.polls).toBe(1);
    expect(client.jobIds).toEqual(["job-1"]);
    expect(client.latestLookups).toBe(1);
  });

  it("ignores initial job discovery that resolves after a new export starts", async () => {
    let resolveDiscovery!: (current: JobInfo | null) => void;
    const discovery = new Promise<JobInfo | null>((resolve) => { resolveDiscovery = resolve; });
    const client: AudioExportClient = {
      start: async () => detailedJob({ id: "new-audio-job", status: "completed", resultAssetId: ASSET_ID }),
      getLatestVideoJob: () => discovery,
      getJob: async () => null,
    };
    const wrapper = mountDialog(client);

    await wrapper.get('[data-testid="audio-export-start"]').trigger("click");
    await flushPromises();
    expect(wrapper.get('[data-testid="audio-export-status"]').text()).toBe("音訊匯出完成");
    resolveDiscovery(job({ id: "old-job", status: "failed", error: "舊工作錯誤" }));
    await flushPromises();

    expect(wrapper.get('[data-testid="audio-export-status"]').text()).toBe("音訊匯出完成");
    expect(wrapper.get('[data-testid="audio-export-download"]').attributes("href"))
      .toBe(`/api/videos/${VIDEO_ID}/exports/${ASSET_ID}`);
  });

  it("renders server errors and leaves retry available", async () => {
    const client = fakeAudioClient({ start: async () => { throw new Error("影片沒有可匯出的音訊軌"); } });
    const wrapper = mountDialog(client);
    await flushPromises();
    await wrapper.get('[data-testid="audio-export-start"]').trigger("click");
    await flushPromises();

    expect(wrapper.get('[role="alert"]').text()).toBe("影片沒有可匯出的音訊軌");
    expect(wrapper.get('[data-testid="audio-export-start"]').text()).toBe("開始匯出");
  });
});
