/**
 * Reading/summary document model (W09, E09/C11) — ports app.ts:3948-4275.
 *
 * The reading kind order and the Markdown subset are the legacy ones; the
 * staleness logic (`renderReadingStatus`, app.ts:4208-4233) decides purely
 * from the server's `needs_update` / `stale_kinds` / `invalid_format_kinds`
 * (E09: a reading produced on an older subtitle revision is always labelled
 * as such — never presented as current to the user or the AI).
 */
import type { ReadingInfo } from "../../api/types";

/** app.ts:3948-3951 `READING_KINDS` (order = tab order). */
export const READING_KINDS = [
  "intro_original", "intro_zh", "summary_original", "summary_zh",
  "summary_full_original", "summary_full_zh", "transcript_original", "transcript_zh", "transcript_bilingual",
] as const;

/** app.ts:3953-3956 — only the model-written products carry Markdown. */
export const MARKDOWN_READING_KINDS: ReadonlySet<string> = new Set([
  "intro_original", "intro_zh", "summary_original", "summary_zh",
  "summary_full_original", "summary_full_zh",
]);

export function readingKindUsesMarkdown(kind: string): boolean {
  return MARKDOWN_READING_KINDS.has(kind);
}

/** index.html:423-431 + app.ts:4189-4275 copy. */
export const READING_COPY = {
  titleSuffix: "摘要與逐字稿",
  loading: "載入中…",
  emptyBody: "目前沒有可顯示的內容。請先匯入字幕，或使用「生成摘要」。",
  copy: "複製內容",
  copyDone: "已複製原始內容",
  copyDenied: "瀏覽器未授權剪貼簿存取",
  generate: "生成摘要",
  generateTitle: "依字幕生成六種簡介與摘要",
  generateNeedsSubtitles: "請先匯入或轉錄字幕",
  generateStarted: "已在背景生成簡介與摘要；完成後「閱讀」會顯示最新內容",
} as const;

export function readingTitle(videoTitle: string): string {
  return `${videoTitle}｜${READING_COPY.titleSuffix}`;
}

export function documentTitle(reading: ReadingInfo, kind: string): string {
  return reading.documents.find((item) => item.kind === kind)?.title || kind;
}

/**
 * app.ts:4208-4233 `renderReadingStatus` verbatim: staleness names come from
 * the document titles, and invalid 完整總結 formats are excluded from reading
 * and export with their own message. Returns "" to hide the note.
 */
export function readingStatusText(reading: ReadingInfo | null): string {
  if (!reading) return "";
  const invalidKinds = reading.invalidFormatKinds.length
    ? reading.invalidFormatKinds
    : reading.documents.filter((item) => item.formatError).map((item) => item.kind);
  if (!reading.needsUpdate && !invalidKinds.length) return "";
  const names = reading.staleKinds.map((kind) => documentTitle(reading, kind));
  const invalidNames = invalidKinds.map((kind) => documentTitle(reading, kind));
  const messages: string[] = [];
  if (reading.needsUpdate) {
    messages.push(`目前字幕修訂 r${reading.revision}，以下內容是在較舊字幕上產生的，建議重新生成：${names.join("、")}`);
  }
  if (invalidNames.length) {
    messages.push(`以下完整總結格式不正確，已從閱讀與匯出中排除；請重新生成：${invalidNames.join("、")}`);
  }
  return messages.join(" ");
}

/** app.ts:4235-4240 — the active tab falls back to the first available one. */
export function firstAvailableKind(reading: ReadingInfo, preferred: string): string {
  const byKind = new Map(reading.documents.map((item) => [item.kind, item]));
  if (byKind.get(preferred)?.available) return preferred;
  return READING_KINDS.find((kind) => byKind.get(kind)?.available) ?? "";
}

/* ── caption output (app.ts:5563-5669, C11) ───────────────────────────── */

export const CAPTION_FORMAT_LABELS: Readonly<Record<string, string>> = { srt: "SRT", vtt: "WebVTT", ass: "ASS" };
export const CAPTION_LANGUAGE_LABELS: Readonly<Record<string, string>> = { original: "原文", translated: "中文", bilingual: "雙語" };

/** app.ts:5566-5568 `CAPTION_CONTAINER_FORMATS`. */
export const CAPTION_CONTAINER_FORMATS: Readonly<Record<string, readonly string[]>> = {
  ".mp4": ["srt"], ".m4v": ["srt"], ".mov": ["srt"], ".mkv": ["srt", "vtt", "ass"],
};

/** app.ts:5569-5580 `CAPTION_OUTPUT_MODES` (verbatim copy). */
export interface CaptionOutputModeCopy {
  title: string;
  subtitle: string;
  submit: string;
}

export const CAPTION_OUTPUT_MODES: Readonly<Record<"embed" | "export", CaptionOutputModeCopy>> = {
  embed: {
    title: "建立內嵌字幕副本",
    subtitle: "輸出成一部新的字幕影片，原影片不會被修改。",
    submit: "建立副本",
  },
  export: {
    title: "背景輸出字幕影片",
    subtitle: "把字幕寫進影片副本並在背景處理，成品可在「處理工作」下載。",
    submit: "開始輸出",
  },
};

/** app.ts:5582-5586 `captionFormatSupport` (extension → formats). */
export function captionFormatSupport(filename: string | null | undefined): { extension: string; formats: readonly string[] } {
  const extension = `.${String(filename || "").split(".").pop()?.toLowerCase() ?? ""}`;
  return { extension, formats: CAPTION_CONTAINER_FORMATS[extension] ?? [] };
}

/** app.ts:5618-5639 `renderCaptionOutputNote` (verbatim parts). */
export function captionOutputNote(
  filename: string | null | undefined,
  chosenFormat: string,
  captionMode: string | null,
  mode: "embed" | "export",
): string {
  const support = captionFormatSupport(filename);
  const parts: string[] = [];
  if (!support.formats.length) {
    parts.push(`目前容器（${support.extension || "未知"}）不支援寫入字幕，支援 MP4、M4V、MOV 與 MKV。`);
  } else {
    parts.push("支援容器：MKV 可選 SRT、WebVTT、ASS；MP4、M4V 與 MOV 只支援 SRT。");
    if (chosenFormat && !support.formats.includes(chosenFormat)) {
      parts.push(`${CAPTION_FORMAT_LABELS[chosenFormat] || chosenFormat} 不適用於這個容器，會改用 ${CAPTION_FORMAT_LABELS[support.formats[0]]}。`);
    } else if (support.formats.length === 1) {
      parts.push("這個容器只能輸出 SRT，ASS 樣式不會保留。");
    }
  }
  if (captionMode === "none") {
    parts.push("畫面字幕目前設為「無」，這裡的語言選擇只影響輸出檔。");
  }
  parts.push(mode === "export"
    ? "影片本身不會被修改。"
    : "原影片會保留，副本是媒體庫中的另一部影片。");
  return parts.join(" ");
}

/** app.ts:5641-5661 `queueCaptionOutput` success notices (verbatim). */
export function captionOutputQueuedNotice(mode: "embed" | "export", language: string, format: string): string {
  const label = CAPTION_LANGUAGE_LABELS[language] || language;
  return mode === "export"
    ? `已排入背景輸出（${label}${CAPTION_FORMAT_LABELS[format]}）；可在「處理工作」下載成品`
    : `已在背景建立${label}字幕副本；完成後可在「處理工作」開啟`;
}

export function captionOutputUnsupportedNotice(formats: readonly string[]): string {
  return `這個影片容器只能輸出 ${formats.map((item) => CAPTION_FORMAT_LABELS[item] || item).join("、") || "不支援寫入字幕"}`;
}

export function defaultOutputFormat(filename: string | null | undefined, preferred: string | null): string {
  const support = captionFormatSupport(filename);
  const wanted = preferred === "ass" ? "ass" : "srt";
  return support.formats.includes(wanted) ? wanted : (support.formats[0] || "");
}

/** app.ts:3915-3923 `downloadExport` — the layout language default (C11). */
export const EXPORT_MENU_COPY = {
  title: "匯出字幕",
} as const;
