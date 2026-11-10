/**
 * Pure state-transition judgements.
 *
 * Ported from the legacy workspace controller (frontend/src/app.ts):
 * - playbackCompleted: app.ts:1716-1722 — a position inside the final 1.5 s
 *   counts as finished, so the list can mark it and the position is not a
 *   place playback will be restored to.
 * - job status machine: app.ts:4689 (active = queued/running),
 *   app.ts:5300 (terminal = completed/failed/cancelled),
 *   app.ts:5265-5290 (kind/status labels with open-string fallbacks),
 *   jobElapsedText: app.ts:5292-5307.
 */
import { formatElapsed } from "./format";
import type { JobInfo } from "./dto";

export const JOB_KIND_LABELS: Readonly<Record<string, string>> = {
  pipeline: "匯入與處理",
  transcribe: "轉錄",
  ai_correct: "AI 轉錄校正",
  translate: "翻譯",
  translate_preview: "候選翻譯",
  summarize: "簡介與摘要",
  chapters: "影片小節",
  refetch: "重新取得影片",
  export: "輸出字幕影片",
  embed: "字幕副本影片",
};

export const JOB_STATUS_LABELS: Readonly<Record<string, string>> = {
  queued: "排隊中",
  running: "處理中",
  completed: "已完成",
  failed: "失敗",
  cancelled: "已取消",
};

/** Open-string kind label; unknown kinds pass through (legacy jobKindLabel). */
export function jobKindLabel(kind: string | null | undefined): string {
  return (kind && JOB_KIND_LABELS[kind]) || kind || "工作";
}

/** Open-string status label; unknown statuses pass through (legacy jobStatusLabel). */
export function jobStatusLabel(status: string | null | undefined): string {
  return (status && JOB_STATUS_LABELS[status]) || status || "未知";
}

/** queued/running keep the badge and the processing entry visible (app.ts:4689). */
export function isActiveJobStatus(status: string | null | undefined): boolean {
  return status === "queued" || status === "running";
}

/** completed/failed/cancelled stop the elapsed clock (app.ts:5300). */
export function isTerminalJobStatus(status: string | null | undefined): boolean {
  return status === "completed" || status === "failed" || status === "cancelled";
}

/**
 * A position inside the final 1.5 seconds is the end of the video, not a place
 * playback will be restored to, so the list can mark it as finished
 * (app.ts:1716-1722).
 */
export function playbackCompleted(
  positionMs: number | null | undefined,
  durationMs: number | null | undefined,
): boolean {
  const position = Number(positionMs);
  const duration = Number(durationMs);
  return Number.isFinite(position) && position > 0 && Number.isFinite(duration) && duration > 0
    && position >= duration - 1500;
}

/**
 * How long a job has been running (or took, once finished) as MM:SS.
 * Queued jobs count from when they were queued; running and finished jobs
 * count from the moment a worker first picked them up (app.ts:5292-5307).
 */
export function jobElapsedMs(job: JobInfo | null | undefined, now: number = Date.now()): number | null {
  if (!job) return null;
  const started = Date.parse(job.startedAt || job.createdAt || "");
  if (Number.isNaN(started)) return null;
  const terminal = isTerminalJobStatus(job.status);
  const finished = terminal ? Date.parse(job.finishedAt || "") : Number.NaN;
  const end = Number.isNaN(finished) ? now : finished;
  return Math.max(0, end - started);
}

export function jobElapsedText(job: JobInfo | null | undefined, now: number = Date.now()): string {
  if (!job) return "";
  const started = Date.parse(job.startedAt || job.createdAt || "");
  if (Number.isNaN(started)) return "";
  const terminal = isTerminalJobStatus(job.status);
  const label = terminal
    ? "耗時"
    : job.status === "queued" && !job.startedAt ? "已等待" : "已執行";
  return `${label} ${formatElapsed(jobElapsedMs(job, now) ?? 0)}`;
}
