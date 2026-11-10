/**
 * Chapter draft editing logic (W09, C13) — a 1:1 port of the classic
 * chapters engine's draft helpers (chapters.ts:56-195) as pure functions.
 *
 * Boundary continuity is validated exactly like the engine/backend did:
 * times are continuous and non-overlapping, the first chapter starts at 0 and
 * the last ends at the video duration (`valid()`, chapters.ts:151-170) —
 * a legal hand-edited short chapter is never rewritten, only an invalid one
 * is rejected with the legacy message (C13). Split/merge create draft-only
 * previews with the legacy （上）／（下）／／ title conventions; saving is what
 * creates a revision.
 */
import type { ChapterEntryInfo } from "../../api/types";

/** chapters.ts:57-64 `time` — HH:MM:SS with optional .mmm. */
export function chapterTime(milliseconds: number, precise = false): string {
  const value = Math.max(0, Math.round(Number(milliseconds) || 0));
  const seconds = Math.floor(value / 1000);
  const result = [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
    .map((part) => String(part).padStart(2, "0")).join(":");
  return result + (precise ? `.${String(value % 1000).padStart(3, "0")}` : "");
}

/** chapters.ts:65-70 `parseTime` — NaN for anything malformed. */
export function parseChapterTime(value: string): number {
  const match = /^(\d+):(\d{2}):(\d{2})(?:\.(\d{1,3}))?$/.exec(String(value).trim());
  if (!match || Number(match[2]) > 59 || Number(match[3]) > 59) return NaN;
  const result = (Number(match[1]) * 3600 + Number(match[2]) * 60 + Number(match[3])) * 1000
    + Number((match[4] || "").padEnd(3, "0"));
  return Number.isSafeInteger(result) ? result : NaN;
}

export interface ChapterDraftEntry {
  id: string | null;
  title: string;
  points: string[];
  startMs: number;
  endMs: number;
}

/** chapters.ts:62 `clone` — a draft never aliases the loaded chapters. */
export function cloneChapterDraft(list: readonly ChapterEntryInfo[]): ChapterDraftEntry[] {
  return JSON.parse(JSON.stringify(list)) as ChapterDraftEntry[];
}

let splitSequence = 0;

/** chapters.ts:172-173 — ids come from crypto when available. */
export function newChapterId(): string {
  return globalThis.crypto?.randomUUID?.() || `chapter-${Date.now()}-${++splitSequence}`;
}

/**
 * chapters.ts:151-170 `valid` verbatim: 1–200 chapters, 1–160 char titles,
 * ≤5 points of ≤500 chars, continuous non-overlapping times from 0 to the
 * video duration. Returns the error message or null.
 */
export function validateChapterDraft(
  list: readonly ChapterDraftEntry[],
  durationMs: number,
  fallbackEndMs?: number,
): string | null {
  const listedEnd = list.length ? list[list.length - 1].endMs : undefined;
  const duration = Number(durationMs) || fallbackEndMs || listedEnd || 0;
  if (!list.length || list.length > 200) return "小節數需為 1–200 節。";
  for (const [index, item] of list.entries()) {
    if (!item.title || item.title.length > 160) return `小節 ${index + 1} 的名稱需為 1–160 字。`;
    if (item.points.length > 5 || item.points.some((point) => point.length > 500)) {
      return `小節 ${index + 1} 最多 5 個重點，每點 500 字。`;
    }
    if (!Number.isSafeInteger(item.startMs) || !Number.isSafeInteger(item.endMs)
      || item.startMs < 0 || item.endMs <= item.startMs || item.endMs > duration
      || item.startMs !== (index ? list[index - 1].endMs : 0)) {
      return "小節時間必須連續、不重疊，且結束晚於開始。";
    }
  }
  if (list[list.length - 1].endMs !== duration) return "最後一節需涵蓋至影片結束。";
  return null;
}

/** chapters.ts:171-187 `split` — draft-only, boundary strictly inside. */
export function splitChapterDraft(
  list: readonly ChapterDraftEntry[],
  index: number,
  boundaryMs: number,
): ChapterDraftEntry[] | { error: string } {
  const next = [...list];
  const item = next[index];
  if (!item) return { error: "請先修正時間格式。" };
  if (next.some((entry) => !Number.isSafeInteger(entry.startMs) || !Number.isSafeInteger(entry.endMs))) {
    return { error: "請先修正時間格式。" };
  }
  if (boundaryMs <= item.startMs || boundaryMs >= item.endMs) return { error: "請先修正時間格式。" };
  next.splice(index, 1,
    { ...item, title: `${item.title}（上）`, endMs: boundaryMs },
    { ...item, id: newChapterId(), title: `${item.title}（下）`, startMs: boundaryMs });
  return next;
}

/** chapters.ts:183 — split at the playhead when it is inside, else midpoint. */
export function splitBoundaryFor(item: ChapterDraftEntry, playheadMs: number): number {
  return playheadMs > item.startMs && playheadMs < item.endMs
    ? playheadMs
    : Math.floor((item.startMs + item.endMs) / 2);
}

/** chapters.ts:188-195 `merge` — title `／`, deduped points, next end. */
export function mergeChapterDraft(list: readonly ChapterDraftEntry[], index: number): ChapterDraftEntry[] | { error: string } {
  const next = [...list];
  const first = next[index];
  const following = next[index + 1];
  if (!first || !following) return { error: "請先修正時間格式。" };
  if (next.some((entry) => !Number.isSafeInteger(entry.startMs) || !Number.isSafeInteger(entry.endMs))) {
    return { error: "請先修正時間格式。" };
  }
  next.splice(index, 2, {
    ...first,
    title: `${first.title}／${following.title}`,
    endMs: following.endMs,
    points: [...new Set([...first.points, ...following.points])],
  });
  return next;
}

/** chapters.ts:162-163 — points parse from one line per point. */
export function parsePoints(value: string): string[] {
  return value.split(/\r?\n/).map((point) => point.trim()).filter(Boolean);
}

/** chapters.ts:185/193 notice copy for the draft-only previews. */
export const SPLIT_DRAFT_NOTICE = "已建立拆分預覽，請分配兩節的重點並儲存。";
export const MERGE_DRAFT_NOTICE = "已建立合併預覽，請確認名稱、保留最多 5 個重點後儲存。";
export const TIME_FORMAT_ERROR = "請先修正時間格式。";

/** chapters.ts:135 editor help line (verbatim). */
export const CHAPTER_EDITOR_HELP = "調整時間會同步更新相鄰小節。合併、拆分後，請確認名稱與重點再儲存。";

/** chapters.ts:140-144 field labels (verbatim). */
export const CHAPTER_FIELD_LABELS = {
  title: "名稱",
  points: "重點（每行一點，最多 5 點，每點 500 字）",
  start: "開始（時:分:秒.毫秒）",
  end: "結束（時:分:秒.毫秒）",
} as const;

export const CHAPTER_ACTION_LABELS = {
  split: "在目前位置拆分",
  merge: "與下一節合併",
  save: "儲存變更",
  saving: "儲存中…",
  discard: "取消編修",
} as const;

/** chapters.ts:213-235 render() copy (panel). */
export const CHAPTER_PANEL_COPY = {
  heading: "影片小節",
  generate: "AI 生成小節",
  regenerate: "重新生成",
  /** chapters.ts:228 — success first keeps the current chapters (C12). */
  regenerateConfirm: "重新生成會取代目前的小節與人工編修；成功前保留現有內容。",
  confirmGenerate: "確認重新生成",
  keep: "保留現有小節",
  stale: "字幕或影片來源已變更，小節需重新生成。",
  needsPreparation: "請先準備字幕並設定 AI 服務。",
  empty: "尚無小節。",
  loading: "正在載入小節…",
  previous: "上一節",
  next: "下一節",
  edit: "編修小節",
  reload: "重新載入",
  queued: "小節生成排隊中…",
  running: "正在分析影片小節…",
  cancelJob: "停止生成",
} as const;

/** chapters.ts:243-252 poll() status copy. */
export const CHAPTER_JOB_COPY = {
  generated: "小節已生成。",
  cancelled: "已停止生成，原有小節保留。",
  failed: (detail: string): string => `生成失敗，原有小節保留。${detail || "可重新嘗試。"}`,
  missing: "工作紀錄已不在列表，已重新載入小節。",
  reconnecting: "暫時無法取得進度，正在重新連線。",
} as const;

/** chapters.ts:224/:226-232 save/generate/cancel notices. */
export const CHAPTER_SAVE_COPY = {
  saved: "小節已儲存。",
  unsaved: (message: string): string => `未儲存：${message}`,
  generateFailed: (message: string): string => `無法生成：${message}`,
  jobMissing: "伺服器未回傳生成工作，請重新載入確認。",
  cancelRequested: "已要求停止生成，正在確認狀態。",
  cancelFailed: (message: string): string => `無法停止：${message}`,
} as const;

/** chapters.ts:288 row copy. */
export function chapterRowTitle(index: number, title: string): string {
  return `${index + 1}. ${title}`;
}

export function chapterRowTime(startMs: number, endMs: number): string {
  return `${chapterTime(startMs)} – ${chapterTime(endMs)} · ${chapterTime(endMs - startMs)}`;
}
