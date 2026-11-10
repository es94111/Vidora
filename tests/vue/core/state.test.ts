import { describe, expect, it } from "vitest";
import {
  isActiveJobStatus,
  isTerminalJobStatus,
  jobElapsedMs,
  jobElapsedText,
  jobKindLabel,
  jobStatusLabel,
  playbackCompleted,
} from "@/core/state";
import type { JobInfo } from "@/core/dto";

// Parity with frontend/src/app.ts: playbackCompleted (1716-1722), the job
// status machine (4689, 5300), labels (5265-5290) and jobElapsedText (5292-5307).

function job(overrides: Partial<JobInfo> = {}): JobInfo {
  return {
    id: "job-1",
    kind: "transcribe",
    status: "running",
    videoId: "vid-1",
    videoTitle: null,
    step: null,
    progress: 10,
    attempt: 0,
    error: null,
    createdAt: "2026-01-01T00:00:00Z",
    startedAt: "2026-01-01T00:00:10Z",
    finishedAt: null,
    resultAssetId: null,
    ...overrides,
  };
}

describe("core/state playback completion (L04/N01 semantics)", () => {
  it("treats a position inside the final 1.5 s as finished", () => {
    expect(playbackCompleted(18_500, 20_000)).toBe(true);
    expect(playbackCompleted(20_000, 20_000)).toBe(true);
    expect(playbackCompleted(18_499, 20_000)).toBe(false);
    expect(playbackCompleted(200, 1_800)).toBe(false); // 200 < 1800-1500
    expect(playbackCompleted(300, 1_800)).toBe(true); // boundary: 300 >= 300
  });

  it("never marks missing or zero positions as finished", () => {
    expect(playbackCompleted(0, 20_000)).toBe(false);
    expect(playbackCompleted(null, 20_000)).toBe(false);
    expect(playbackCompleted(undefined, 20_000)).toBe(false);
    expect(playbackCompleted(10_000, 0)).toBe(false);
    expect(playbackCompleted(Number.NaN, 20_000)).toBe(false);
    expect(playbackCompleted(10_000, Number.NaN)).toBe(false);
  });
});

describe("core/state job status machine", () => {
  it("classifies active and terminal statuses (queued/running vs completed/failed/cancelled)", () => {
    expect(isActiveJobStatus("queued")).toBe(true);
    expect(isActiveJobStatus("running")).toBe(true);
    expect(isActiveJobStatus("completed")).toBe(false);
    expect(isActiveJobStatus("failed")).toBe(false);
    expect(isActiveJobStatus("cancelled")).toBe(false);
    expect(isActiveJobStatus("mystery")).toBe(false);
    expect(isTerminalJobStatus("completed")).toBe(true);
    expect(isTerminalJobStatus("failed")).toBe(true);
    expect(isTerminalJobStatus("cancelled")).toBe(true);
    expect(isTerminalJobStatus("queued")).toBe(false);
    expect(isTerminalJobStatus(undefined)).toBe(false);
  });

  it("keeps legacy labels with open-string fallbacks", () => {
    expect(jobKindLabel("transcribe")).toBe("轉錄");
    expect(jobKindLabel("pipeline")).toBe("匯入與處理");
    expect(jobKindLabel("mystery")).toBe("mystery");
    expect(jobKindLabel("")).toBe("工作");
    expect(jobStatusLabel("queued")).toBe("排隊中");
    expect(jobStatusLabel("mystery")).toBe("mystery");
    expect(jobStatusLabel("")).toBe("未知");
  });
});

describe("core/state job elapsed labels", () => {
  const now = Date.parse("2026-01-01T00:02:00Z");

  it("counts queued jobs from creation (已等待)", () => {
    expect(jobElapsedText(job({ status: "queued", startedAt: null }), now)).toBe("已等待 02:00");
  });

  it("counts running jobs from pickup (已執行)", () => {
    expect(jobElapsedText(job(), now)).toBe("已執行 01:50");
  });

  it("freezes terminal jobs at finished_at (耗時)", () => {
    const done = job({ status: "completed", finishedAt: "2026-01-01T00:00:40Z" });
    expect(jobElapsedText(done, now)).toBe("耗時 00:30");
    expect(jobElapsedMs(done, now)).toBe(30_000);
  });

  it("returns empty for missing jobs or unusable timestamps", () => {
    expect(jobElapsedText(null, now)).toBe("");
    const broken = job({ createdAt: "garbage", startedAt: "garbage" });
    expect(jobElapsedText(broken, now)).toBe("");
    expect(jobElapsedMs(broken, now)).toBeNull();
  });
});
