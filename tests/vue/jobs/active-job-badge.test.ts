import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises } from "@vue/test-utils";
import { useJobsStore } from "@/stores/jobs";
import type { JobDetailInfo } from "@/api/types";
import { createShellHarness, type ShellHarness } from "../workspace/shellHarness";

// W08 留白①：處理工作 tile 的 activeJobBadge（app.ts:5364-5377 updateJobBadge、
// :6831-6833 `setVisibleInterval(refreshJobBadge, 10000)`、:3096-3110 可見性
// 語意）。資料由 stores/jobs 提供（refreshActive → GET /api/jobs?active=1）；
// badge 只讀不寫，不影響 JobCenterPanel 既有面板行為。

const VIDEO_ID = "video-badge-1";

let harness: ShellHarness;
let activeOnlyFlags: boolean[] = [];
let queue: Array<() => Promise<JobDetailInfo[]>> = [];
let hidden = false;

function jobFixture(overrides: Partial<JobDetailInfo> = {}): JobDetailInfo {
  return {
    id: `job-${activeOnlyFlags.length}-${Math.random().toString(16).slice(2)}`,
    kind: "pipeline",
    status: "running",
    videoId: VIDEO_ID,
    videoTitle: "教材",
    step: "翻譯中",
    progress: 40,
    attempt: 1,
    error: null,
    createdAt: "2026-11-10T00:00:00.000Z",
    startedAt: "2026-11-10T00:00:01.000Z",
    finishedAt: null,
    resultAssetId: null,
    checkpoint: null,
    ...overrides,
  };
}

beforeEach(() => {
  harness = createShellHarness();
  harness.reset();
  vi.useFakeTimers();
  activeOnlyFlags = [];
  queue = [];
  hidden = false;
  Object.defineProperty(document, "hidden", { configurable: true, get: () => hidden });
  useJobsStore().setDeps({
    client: {
      listJobs: async (activeOnly) => {
        activeOnlyFlags.push(activeOnly);
        const next = queue.shift();
        return next ? next() : [];
      },
      runJobAction: async () => undefined,
    },
    onTerminal: () => undefined,
  });
});

afterEach(() => {
  vi.useRealTimers();
  Reflect.deleteProperty(document, "hidden");
  harness.restore();
});

describe("features/workspace — W08 留白① activeJobBadge", () => {
  it("counts queued/running jobs from ?active=1 and hides at zero", async () => {
    queue.push(async () => [jobFixture({ status: "running" }), jobFixture({ status: "queued" }), jobFixture({ status: "completed" })]);
    const wrapper = harness.mountShell();
    await vi.advanceTimersByTimeAsync(0);
    await flushPromises();

    // ?active=1 契約 + updateJobBadge 只算 queued/running（app.ts:5372）。
    expect(activeOnlyFlags).toEqual([true]);
    const badge = wrapper.get("[data-testid='active-job-badge']");
    expect(badge.text()).toBe("2 進行中");
    expect(badge.attributes("hidden")).toBeUndefined();

    // 0 進行中 → 徽章隱藏且無文字（app.ts:5374-5376）。
    queue.push(async () => []);
    await vi.advanceTimersByTimeAsync(10_000);
    await flushPromises();
    expect(badge.text()).toBe("");
    expect(badge.attributes("hidden")).toBeDefined();
  });

  it("polls on the 10s cadence, pauses on hidden tabs and stops with the shell", async () => {
    const wrapper = harness.mountShell();
    await vi.advanceTimersByTimeAsync(0);
    await flushPromises();
    expect(activeOnlyFlags).toHaveLength(1);

    // 10 秒一輪、單一負責者：每 tick 恰好一個 ?active=1 請求。
    await vi.advanceTimersByTimeAsync(10_000);
    await flushPromises();
    await vi.advanceTimersByTimeAsync(10_000);
    await flushPromises();
    expect(activeOnlyFlags).toHaveLength(3);
    expect(activeOnlyFlags.every((flag) => flag === true)).toBe(true);

    // 隱藏分頁暫停（app.ts:3097 `if (!document.hidden) fn()`）。
    hidden = true;
    await vi.advanceTimersByTimeAsync(30_000);
    await flushPromises();
    expect(activeOnlyFlags).toHaveLength(3);

    // 返回分頁立刻補一次（app.ts:3104-3106 visibilitychange flush）。
    hidden = false;
    document.dispatchEvent(new Event("visibilitychange"));
    await flushPromises();
    expect(activeOnlyFlags).toHaveLength(4);

    // unmount 停止：timer 不殘留、不再發請求（J03）。
    wrapper.unmount();
    await vi.advanceTimersByTimeAsync(60_000);
    await flushPromises();
    expect(activeOnlyFlags).toHaveLength(4);
  });
});
