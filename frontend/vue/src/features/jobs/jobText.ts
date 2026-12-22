/**
 * Job-center display text (legacy job row rendering, app.ts:5258-5320, 5378-5495).
 *
 * All labels and sentences are copied verbatim from the legacy job center;
 * times stay the server's millisecond/UTC contract and only the display
 * math is local (1.4.4). `jobElapsedText` keeps the legacy clock rules:
 * queued jobs count from `created_at`, running/finished jobs from
 * `started_at`, terminal jobs freeze at `finished_at` (app.ts:5298-5312).
 */
import { formatElapsed } from "../../core/format";
import type { AppConfigInfo, JobDetailInfo } from "../../api/types";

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
  "audio-export": "匯出音訊",
};

export const JOB_STATUS_LABELS: Readonly<Record<string, string>> = {
  queued: "排隊中",
  running: "處理中",
  completed: "已完成",
  failed: "失敗",
  cancelled: "已取消",
};

export const JOB_TERMINAL_STATUSES: readonly string[] = ["completed", "failed", "cancelled"];

export function jobKindLabel(kind: string): string {
  return JOB_KIND_LABELS[kind] || kind || "工作";
}

export function jobStatusLabel(status: string): string {
  return JOB_STATUS_LABELS[status] || status || "未知";
}

export function isJobTerminal(status: string): boolean {
  return JOB_TERMINAL_STATUSES.includes(status);
}

/** app.ts:5298-5312 jobElapsedText (returns "" without parseable times). */
export function jobElapsedText(job: JobDetailInfo | null | undefined, now: number = Date.now()): string {
  if (!job) return "";
  const started = Date.parse(job.startedAt || job.createdAt || "");
  if (Number.isNaN(started)) return "";
  const terminal = isJobTerminal(job.status);
  const finished = terminal ? Date.parse(job.finishedAt || "") : Number.NaN;
  const end = Number.isNaN(finished) ? now : finished;
  const label = terminal
    ? "耗時"
    : job.status === "queued" && !job.startedAt ? "已等待" : "已執行";
  return `${label} ${formatElapsed(Math.max(0, end - started))}`;
}

/**
 * The row detail line (app.ts:5413-5421): `step · progress% · 第 N 次執行`,
 * then ` · ` + elapsed, then ` · ` + error — separators only where the legacy
 * `detail.textContent ? " · " : ""` rule adds them.
 */
export function jobDetailText(job: JobDetailInfo, now: number = Date.now()): string {
  const parts = [
    job.step,
    `${job.progress}%`,
    job.attempt > 1 ? `第 ${job.attempt} 次執行` : "",
  ].filter(Boolean);
  let text = parts.join(" · ");
  const elapsed = jobElapsedText(job, now);
  if (elapsed) text += `${text ? " · " : ""}${elapsed}`;
  if (job.error) text += `${text ? " · " : ""}${job.error}`;
  return text;
}

/** 已結束的工作：失敗原因、花了多久、什麼時候結束；進度已經沒有意義。 */
export function jobSummaryText(job: JobDetailInfo, finished = ""): string {
  return [
    job.error,
    job.attempt > 1 ? `第 ${job.attempt} 次執行` : "",
    jobElapsedText(job),
    finished,
  ].filter(Boolean).join(" · ");
}

/** Status cell (app.ts:5408-5409). */
export function jobStatusText(job: JobDetailInfo): string {
  return `${jobStatusLabel(job.status)} · ${jobKindLabel(job.kind)}`;
}

/**
 * 工作結束時的提示。取消是使用者自己按的，不必再說一次，回傳空字串。
 */
export function jobFinishedText(job: JobDetailInfo): string {
  const subject = `${job.videoTitle ? `「${job.videoTitle}」的` : ""}${jobKindLabel(job.kind)}`;
  if (job.status === "completed") return `${subject}完成了`;
  if (job.status === "failed") return `${subject}失敗${job.error ? `：${job.error}` : "，請到「處理工作」查看原因"}`;
  return "";
}

/** Row title (app.ts:5402-5404). */
export function jobTitleText(job: JobDetailInfo): string {
  return job.videoTitle || "（影片已刪除）";
}

/**
 * The job-center note (app.ts:5384-5388): missing service keys are named,
 * otherwise the standing notice. Load failures use `jobLoadErrorText`.
 */
export function jobCenterNote(config: AppConfigInfo | null): string {
  const missing: string[] = [];
  if (!config?.transcriptionAvailable) missing.push("轉錄");
  if (!config?.aiAvailable) missing.push("翻譯、摘要與小節");
  return missing.length
    ? `尚未設定 ${missing.join("、")}所需的服務金鑰，這些工作不會啟動；網址匯入仍可在背景下載。`
    : "關閉頁面後，工作仍會繼續執行。";
}

/** app.ts:5357 — a load failure is a note, never a job marked failed (J04). */
export function jobLoadErrorText(message: string): string {
  return `無法載入工作：${message}`;
}
