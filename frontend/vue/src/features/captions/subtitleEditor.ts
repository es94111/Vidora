/**
 * Subtitle editor pure logic (W09, E01/E03/E04/E07, C10).
 *
 * Every function ports a specific app.ts behaviour without touching the DOM:
 * the cue editor's time/inline-edit validation (app.ts:2906-3095), the batch
 * search/replace operation builder (app.ts:4462-4486), the revision labels
 * (app.ts:4448-44460) and the per-video auto-split preference + heuristics
 * (app.ts:4640-4710, storage key `vidora:auto-split:<videoId>`). The replace
 * itself stays server-side (`PUT /subtitles`) so preview and apply can never
 * diverge (E03): this module only builds identical operation payloads and
 * rejects an invalid regex before any request is sent.
 */
import type { SubtitleBatchOperation, SubtitleCueOperation, SubtitleSegmentInfo, TranslationCueInfo } from "../../api/types";
import type { SubtitleOperation } from "../../api/clients/workspace";
import { safeGet, safeRemove, safeSet, windowStorage, type KeyValueStore } from "../../core/storage";

/* ── cue inline/time editing (app.ts:2906-3095) ───────────────────────── */

/** app.ts:2958-2963 `timeInput`: seconds with millisecond precision. */
export function formatCueSeconds(milliseconds: number): string {
  return (Number(milliseconds) / 1000).toFixed(3);
}

/** app.ts:3033 — the editor rounds seconds back to milliseconds. */
export function parseCueSeconds(value: string): number {
  return Math.round(Number(value) * 1000);
}

/** app.ts:3035-3038: empty/NaN times or `end <= start` never save. */
export const CUE_TIME_INVALID = "請輸入有效的譯文起訖時間（秒）。";

export function validateCueTime(startMs: number, endMs: number): string | null {
  if (!Number.isFinite(startMs) || !Number.isFinite(endMs) || endMs <= startMs) return CUE_TIME_INVALID;
  return null;
}

/** app.ts:3070-3073: the split boundary must sit strictly inside the cue. */
export const CUE_SPLIT_TIME_INVALID = "分割時間必須位於譯文片段的起訖時間之間。";

export function validateSplitAt(startMs: number, endMs: number, splitAtMs: number): string | null {
  if (!Number.isFinite(splitAtMs) || splitAtMs <= startMs || splitAtMs >= endMs) return CUE_SPLIT_TIME_INVALID;
  return null;
}

/** app.ts:2891-2904 `translationSplitIndex` verbatim (punctuation-first split). */
export function translationSplitIndex(text: string): number {
  const value = String(text || "");
  const middle = Math.floor(value.length / 2);
  const punctuation = /[，。！？；：、,.!?;:\s]/g;
  let nearest = -1;
  let distance = Infinity;
  for (const match of value.matchAll(punctuation)) {
    const index = match.index + 1;
    if (index <= 0 || index >= value.length) continue;
    const nextDistance = Math.abs(index - middle);
    if (nextDistance < distance) {
      nearest = index;
      distance = nextDistance;
    }
  }
  return nearest > 0 ? nearest : Math.max(1, Math.min(value.length - 1, middle));
}

/** app.ts:2982-2983 `canSplit`: one source mapping, 2+ chars, 2+ ms span. */
export function canSplitCue(cue: TranslationCueInfo): boolean {
  return cue.sourceSegmentIds.length === 1
    && String(cue.text || "").length >= 2
    && cue.endMs - cue.startMs >= 2;
}

/* ── search (app.ts:2908-2919, :3127-3131) ───────────────────────────── */

export function segmentMatchesQuery(
  segment: SubtitleSegmentInfo,
  hasTranslationCues: boolean,
  query: string,
): boolean {
  const needle = query.trim().toLocaleLowerCase();
  if (!needle) return true;
  const haystack = `${segment.speaker || ""} ${segment.sourceText} ${hasTranslationCues ? "" : segment.translatedText}`;
  return haystack.toLocaleLowerCase().includes(needle);
}

export function cueMatchesQuery(
  cue: TranslationCueInfo,
  sourceTextById: ReadonlyMap<string, string>,
  query: string,
): boolean {
  const needle = query.trim().toLocaleLowerCase();
  if (!needle) return true;
  const sourceText = cue.sourceSegmentIds.map((id) => sourceTextById.get(id) || "").join(" ");
  return `${cue.text} ${sourceText}`.toLocaleLowerCase().includes(needle);
}

/* ── batch search/replace (app.ts:4462-4486 batchOperations) ──────────── */

export type BatchField = "both" | "source_text" | "translated_text";

/** index.html:472-480 — the batch form's exact labels/options. */
export const BATCH_FIELD_OPTIONS: ReadonlyArray<{ value: BatchField; label: string }> = [
  { value: "both", label: "原文與翻譯" },
  { value: "source_text", label: "只改原文" },
  { value: "translated_text", label: "只改中文" },
];

export interface BatchFormState {
  find: string;
  replace: string;
  field: BatchField;
  /** `<input type="number">` text; 0 / empty = no limit (app.ts:4476-4477). */
  limit: string;
  caseSensitive: boolean;
  regex: boolean;
  /** Literal two-character `\N` clean-up (app.ts:4479-4485) — never regex. */
  stripLineBreaks: boolean;
}

export function emptyBatchForm(): BatchFormState {
  return {
    find: "",
    replace: "",
    field: "both",
    limit: "0",
    caseSensitive: false,
    regex: false,
    stripLineBreaks: false,
  };
}

/** app.ts:4462-4486 — identical operations for preview and apply (E03). */
export function buildBatchOperations(form: BatchFormState): SubtitleOperation[] {
  const operations: SubtitleOperation[] = [];
  const find = form.find;
  const field = form.field || "both";
  if (find || form.regex) {
    const operation: SubtitleBatchOperation = {
      type: "replace",
      find,
      replace: form.replace,
      field,
      caseSensitive: form.caseSensitive,
      regex: form.regex,
    };
    const limit = Number(form.limit || 0);
    if (limit > 0) operation.limit = limit;
    operations.push(operation);
  }
  if (form.stripLineBreaks) {
    // app.ts:4479-4485: a plain literal replacement, never a regex (E08).
    operations.push({
      type: "replace",
      find: "\\N",
      replace: "",
      field,
      caseSensitive: true,
    });
  }
  return operations;
}

/** app.ts:4538-4543 `batchRequired` copy. */
export const BATCH_REQUIRED_MESSAGE = "請先輸入要搜尋的文字，或勾選「移除字面 \\N」。";

export function batchOperationsOrError(form: BatchFormState): { operations: SubtitleOperation[] } | { error: string } {
  const operations = buildBatchOperations(form);
  if (operations.length) return { operations };
  return { error: BATCH_REQUIRED_MESSAGE };
}

/**
 * Client-side regex gate (E03「非法 regex 有錯誤且不寫入」): an invalid pattern
 * stops preview and apply before any request, so nothing can be written.
 */
export function compileBatchPattern(find: string, regex: boolean): { pattern: RegExp | null } | { error: string } {
  if (!regex) return { pattern: null };
  try {
    return { pattern: new RegExp(find, "g") };
  } catch (cause) {
    return { error: `正規表示式錯誤：${cause instanceof Error ? cause.message : String(cause)}` };
  }
}

/* ── revisions (app.ts:4448-4460 revisionLabel) ───────────────────────── */

export const REVISION_KIND_LABELS: Readonly<Record<string, string>> = {
  legacy: "升級前字幕",
  archived: "被取代的字幕",
  manual_batch: "批次校正前",
  replace: "重新匯入前",
  retranslate: "重新翻譯前",
  edit: "手動修改前",
  "source-switch": "更換來源前",
  transcription_correction: "轉錄校正前",
  ai_correct: "AI 校正前",
  tidy: "字幕整理前（逐字稿）",
  migration: "遷移時保留",
};

/** The reason is more specific than the kind, so it wins when both exist. */
export function revisionLabel(revision: { reason?: string; kind?: string; revision?: number }): string {
  return REVISION_KIND_LABELS[revision?.reason ?? ""]
    || REVISION_KIND_LABELS[revision?.kind ?? ""]
    || revision?.kind || String(revision?.revision ?? "") || "字幕版本";
}

/** app.ts:4524-4526 openBatchEdit status line. */
export function batchBaseStatus(baseRevision: number): string {
  return `目前字幕修訂 r${baseRevision}；套用後會保留舊版本。`;
}

/** app.ts:4592-4594 — the read-only comparison hint (E07). */
export const REVISION_COMPARE_HINT = "這是保留的舊版本內容，僅供對照；要回復請用批次校正重新套用。";

/** app.ts:4591 — read-only revision preview title. */
export function revisionCompareTitle(revision: { reason?: string; kind?: string; revision?: number }): string {
  return `r${revision.revision ?? 0} · ${revisionLabel(revision)}（唯讀）`;
}

/* ── auto-split preference + heuristics (app.ts:4640-4760) ────────────── */

export const AUTO_SPLIT_MARKER_PREFIX = "vidora:auto-split:";
export const AUTO_SPLIT_MAX_MS = 7000;

/**
 * How wide one stored cue may be, in `subtitleVisibleWidth` units (CJK counts
 * double, whitespace not at all) — the client mirror of the server's
 * `captions.BudgetFromSettings`. The translation (primary, Chinese) shows
 * `max_lines` lines of `max_line_chars` full-width characters; the source
 * (secondary, English) `secondary_max_lines` lines of
 * `secondary_max_line_chars` characters, five sixths of them counted because
 * the spaces between words are not.
 */
export interface SubtitleSplitBudget {
  readonly sourceWidth: number;
  readonly translationWidth: number;
}

const SPLIT_WIDTH_MIN = 20;
const SPLIT_WIDTH_MAX = 200;

/** A stored (server-validated) count, or the schema default when absent. */
function settingCount(raw: unknown, fallback: number): number {
  const value = typeof raw === "string" && raw.trim() !== "" ? Number(raw) : raw;
  return typeof value === "number" && Number.isFinite(value) && value >= 1 ? Math.trunc(value) : fallback;
}

function splitWidth(width: number): number {
  return Math.max(SPLIT_WIDTH_MIN, Math.min(SPLIT_WIDTH_MAX, width));
}

export function subtitleSplitBudget(values: Readonly<Record<string, unknown>> | null | undefined): SubtitleSplitBudget {
  const settings = values ?? {};
  const translation = settingCount(settings.max_line_chars, 16) * 2 * settingCount(settings.max_lines, 1);
  const source = Math.floor(settingCount(settings.secondary_max_line_chars, 42)
    * settingCount(settings.secondary_max_lines, 1) * 5 / 6);
  return { sourceWidth: splitWidth(source), translationWidth: splitWidth(translation) };
}

/** The default style's budget: one line of 42 English or 16 Chinese characters. */
export const DEFAULT_SPLIT_BUDGET: SubtitleSplitBudget = Object.freeze(subtitleSplitBudget({}));

/** app.ts:4661-4668 `subtitleVisibleWidth` (CJK counts double). */
export function subtitleVisibleWidth(text: string): number {
  let total = 0;
  for (const char of String(text ?? "")) {
    if (/\s/u.test(char)) continue;
    total += /[\u2e80-\u9fff\uf900-\ufaff\ufe30-\ufe4f\uff00-\uffef]|[\u{20000}-\u{3fffd}]/u.test(char) ? 2 : 1;
  }
  return total;
}

/** app.ts:4670-4675 `hasSentenceBreak`. */
export function hasSentenceBreak(text: string): boolean {
  const value = String(text ?? "").trim();
  return /[。！？!?…；;](?=\s*\S)/u.test(value)
    || /[.!?](?=\s+["“'「『（(]?[A-Z0-9])/u.test(value)
    || /\n\s*\S/u.test(value);
}

/** app.ts:4677-4686 `hasLongSubtitleCue`, measured against the video's budget. */
export function hasLongSubtitleCue(segments: readonly SubtitleSegmentInfo[],
  budget: SubtitleSplitBudget = DEFAULT_SPLIT_BUDGET): boolean {
  return segments.some((segment) => {
    const duration = Number(segment.endMs) - Number(segment.startMs);
    return (Number.isFinite(duration) && duration > AUTO_SPLIT_MAX_MS)
      || subtitleVisibleWidth(segment.sourceText) > budget.sourceWidth
      || subtitleVisibleWidth(segment.translatedText) > budget.translationWidth
      || hasSentenceBreak(segment.sourceText)
      || hasSentenceBreak(segment.translatedText);
  });
}

/**
 * The marker records the budget a video was cut to, so changing the caption
 * style — or the older budget-less `"1"` marker — re-runs the cut once.
 */
export function autoSplitMarker(budget: SubtitleSplitBudget): string {
  return `b:${budget.sourceWidth}:${budget.translationWidth}`;
}

/** Per-video preference `vidora:auto-split:<videoId>` (5.6: each video its own). */
export function autoSplitPreference(store: KeyValueStore | null | undefined, videoId: string,
  budget: SubtitleSplitBudget = DEFAULT_SPLIT_BUDGET): boolean {
  return safeGet(store ?? null, AUTO_SPLIT_MARKER_PREFIX + videoId) === autoSplitMarker(budget);
}

export function markAutoSplitPreference(store: KeyValueStore | null | undefined, videoId: string, handled: boolean,
  budget: SubtitleSplitBudget = DEFAULT_SPLIT_BUDGET): void {
  const key = AUTO_SPLIT_MARKER_PREFIX + videoId;
  if (handled) safeSet(store ?? null, key, autoSplitMarker(budget));
  else safeRemove(store ?? null, key);
}

export function autoSplitPreferenceStore(): KeyValueStore | null {
  return windowStorage("local");
}

/* ── missing translations + automatic fill (`vidora:auto-translate:<videoId>`) ── */

/**
 * The segments that still show「（尚未翻譯）」, in order: a non-blank source
 * with a blank translation, no translation cue naming the segment as its
 * source, and no cue without sources overlapping it in time. The server's
 * `missingTranslationSegments` (internal/web/translate_fill.go) applies the
 * same rule when it fills them.
 */
export function missingTranslationSegments(segments: readonly SubtitleSegmentInfo[],
  cues: readonly TranslationCueInfo[]): SubtitleSegmentInfo[] {
  const covered = new Set<string>();
  const unlinked: Array<{ start: number; end: number }> = [];
  for (const cue of cues) {
    if (!String(cue.text || "").trim()) continue;
    const ids = cue.sourceSegmentIds.map((id) => String(id).trim()).filter(Boolean);
    for (const id of ids) covered.add(id);
    if (!ids.length) unlinked.push({ start: Number(cue.startMs), end: Number(cue.endMs) });
  }
  return segments.filter((segment) => String(segment.sourceText || "").trim() !== ""
    && String(segment.translatedText || "").trim() === ""
    && !covered.has(String(segment.id).trim())
    && !unlinked.some((cue) => cue.start < Number(segment.endMs) && cue.end > Number(segment.startMs)));
}

export const AUTO_TRANSLATE_MARKER_PREFIX = "vidora:auto-translate:";

/**
 * The automatic fill tries each subtitle revision once: the marker holds the
 * revision it last started from, so a cue the model cannot translate is not
 * retried on every visit, while any later edit (a new revision) is.
 */
export function autoTranslateAttempted(store: KeyValueStore | null | undefined, videoId: string,
  revision: number): boolean {
  return safeGet(store ?? null, AUTO_TRANSLATE_MARKER_PREFIX + videoId) === String(revision);
}

export function markAutoTranslateAttempt(store: KeyValueStore | null | undefined, videoId: string,
  revision: number): void {
  safeSet(store ?? null, AUTO_TRANSLATE_MARKER_PREFIX + videoId, String(revision));
}

/** Corrupt/missing values read back as "not handled" (X32). */

/** app.ts:4704-4708 — the manual split confirm copy. */
export function splitLongConfirmMessage(before: number, after: number): string {
  return `要把 ${before} 段字幕切成 ${after} 段短句嗎？\n會保留舊版本，可從「版本」對照或回復。`;
}

/* ── cue merge/delete operation builders (app.ts:3228-3241, :4598) ───── */

export function mergeCueOperation(previousId: string, cueId: string): SubtitleCueOperation {
  return { type: "merge", ids: [previousId, cueId] };
}

export function deleteCueOperation(cueId: string): SubtitleCueOperation {
  return { type: "delete", id: cueId };
}

/** app.ts:3231 window.confirm copy for a cue delete. */
export const CUE_DELETE_CONFIRM = "刪除這一段字幕？會建立新修訂，舊版本仍保留。";

export function splitLongOperation(): { type: "split_long" } {
  return { type: "split_long" };
}
