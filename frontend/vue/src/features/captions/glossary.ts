/**
 * Glossary / lexicon / language pure logic (W09, E08).
 *
 * Ports app.ts:3383-3419 (影片術語), :5033-5120 (翻譯術語 / `AppLexicon`),
 * :5122-5282 (轉錄校正詞庫 / `AppCorrectionLexicon`) and :4835-5023 (語音
 *語言選擇). All rules stay **literal text** — a correction rule is never
 * compiled into a regex and the matching semantics documented in the panel
 * copy (大小寫分辨、完整符合、長詞優先、只替換一次) are server-side facts this
 * UI merely records (E08).
 *
 * Sort orders match the servers' (app.ts:5100 localeCompare "zh-Hant" for the
 * translation lexicon; app.ts:5126-5132 binary order for correction rules) so
 * a draft and a reloaded copy always read in the same order.
 */
import { collapseSpaces } from "../library/labels";
import type { GlossaryTermInfo, LanguageInfo, LanguageSelectionInfo, LexiconEntryInfo } from "../../api/types";

/** app.ts:773-774 — the key-hint copy for the AI/transcription actions. */
export const AI_KEY_HINT = "請先設定 AI 服務金鑰（VIDORA_CHAT_API_KEY 或 OPENAI_API_KEY）";
export const TRANSCRIPTION_KEY_HINT = "請先設定轉錄服務金鑰（VIDORA_TRANSCRIPTION_API_KEY 或 OPENAI_API_KEY）";

/** app.ts:4414-4419 `LEXICON_SOURCE_LIMIT` / :5122 `CORRECTION_FIELD_LIMIT`. */
export const LEXICON_SOURCE_LIMIT = 120;
export const CORRECTION_FIELD_LIMIT = 120;

/** The note a keep-original row (empty CSV target) carries. */
export const KEEP_ORIGINAL_NOTE = "保留原文";

/** One lexicon field: collapsed spaces, bounded by the source limit. */
function lexiconField(value: string): string {
  return collapseSpaces(value).slice(0, LEXICON_SOURCE_LIMIT);
}

/** The entry ceiling, matching the server's `limit` fallback. */
function lexiconCeiling(limit: number): number {
  return limit || 500;
}

/** app.ts:4835-4838 `FALLBACK_LANGUAGES` (keeps pickers usable offline). */
export const FALLBACK_LANGUAGES: readonly LanguageInfo[] = [
  { id: "en", code: "en", label: "英文" },
  { id: "zh", code: "zh", label: "中文" },
  { id: "ja", code: "ja", label: "日文" },
  { id: "ko", code: "ko", label: "韓文" },
];

export function languageCatalogue(languages: readonly LanguageInfo[]): readonly LanguageInfo[] {
  return languages.length ? languages : FALLBACK_LANGUAGES;
}

export function languageEntry(languages: readonly LanguageInfo[], languageId: string | null | undefined): LanguageInfo | null {
  const wanted = String(languageId || "").toLocaleLowerCase();
  return languageCatalogue(languages).find((entry) => entry.id.toLocaleLowerCase() === wanted) || null;
}

export function languageLabel(languages: readonly LanguageInfo[], languageId: string | null | undefined): string {
  return languageEntry(languages, languageId)?.label || String(languageId || "");
}

/** app.ts:4868-4873 — option text `label` or `label · code`. */
export function languageOptionLabel(entry: LanguageInfo): string {
  return entry.code === entry.id ? entry.label : `${entry.label} · ${entry.code}`;
}

/* ── 影片術語 (app.ts:3383-3419) ─────────────────────────────────────── */

export const GLOSSARY_COPY = {
  /** index.html:270-273. */
  toggleLabel: "管理術語 ＋",
  sourcePlaceholder: "原文，例如 transformer",
  targetPlaceholder: "繁中，例如 轉換器",
  /** app.ts:3417 / :6451. */
  saved: "術語對照已儲存",
  required: "請輸入原文與對應譯名",
} as const;

/** app.ts:6447-6455 `addGlossaryButton` handler (trimmed literals). */
export function buildGlossaryTerm(sourceInput: string, targetInput: string): GlossaryTermInfo | { error: string } {
  const source = sourceInput.trim();
  const target = targetInput.trim();
  if (!source || !target) return { error: GLOSSARY_COPY.required };
  return { source, target };
}

export function glossaryRemoveLabel(source: string): string {
  return `移除 ${source}`;
}

/* ── 翻譯術語 / 轉錄校正詞庫 shared row logic ─────────────────────────── */

export type LexiconAddOutcome =
  | { kind: "added"; message: string }
  | { kind: "updated"; message: string }
  | { kind: "error"; message: string };

/** app.ts:5084-5102 `addLexiconEntry` (case-insensitive source, zh-Hant sort). */
export function addLexiconEntry(
  entries: LexiconEntryInfo[],
  sourceInput: string,
  targetInput: string,
  limit: number,
): LexiconAddOutcome {
  const source = lexiconField(sourceInput);
  const target = lexiconField(targetInput);
  if (!source || !target) return { kind: "error", message: "請輸入原文與對應譯名" };
  // app.ts:5089: the limit blocks every add/update once reached.
  if (entries.length >= lexiconCeiling(limit)) return { kind: "error", message: "詞庫已達數量上限" };
  const existing = entries.findIndex((entry) => entry.source.toLocaleLowerCase() === source.toLocaleLowerCase());
  if (existing >= 0) {
    // Keep the wording the account already uses and only change the translation.
    entries[existing] = { ...entries[existing], target };
  } else {
    entries.push({ source, target, note: "" });
  }
  entries.sort((left, right) => left.source.localeCompare(right.source, "zh-Hant"));
  return {
    kind: existing >= 0 ? "updated" : "added",
    message: `${existing >= 0 ? "已更新" : "已新增"}「${source}」，記得儲存。`,
  };
}

/* ── CSV 匯入（術語庫） ───────────────────────────────────────────────── */

/** One parsed glossary CSV row. An empty CSV `target` means 保留原文. */
export interface GlossaryCSVRow {
  source: string;
  target: string;
  keepOriginal: boolean;
}

export interface GlossaryCSVResult {
  rows: GlossaryCSVRow[];
  /** Rows dropped: empty source (or an all-empty line inside a record). */
  skipped: number;
}

/** Split CSV text into records of fields (RFC 4180 quoting, BOM/CRLF tolerant). */
function csvRecords(text: string): string[][] {
  const records: string[][] = [];
  let record: string[] = [];
  let field = "";
  let quoted = false;
  const source = text.replace(/^\uFEFF/, "");
  for (let index = 0; index < source.length; index++) {
    const char = source[index];
    if (quoted) {
      if (char === '"') {
        if (source[index + 1] === '"') {
          field += '"';
          index++;
        } else {
          quoted = false;
        }
      } else {
        field += char;
      }
      continue;
    }
    if (char === '"' && field === "") {
      quoted = true;
      continue;
    }
    if (char === ",") {
      record.push(field);
      field = "";
      continue;
    }
    if (char === "\n" || char === "\r") {
      if (char === "\r" && source[index + 1] === "\n") index++;
      record.push(field);
      field = "";
      records.push(record);
      record = [];
      continue;
    }
    field += char;
  }
  if (field !== "" || record.length > 0) {
    record.push(field);
    records.push(record);
  }
  return records;
}

/**
 * Parse a glossary CSV (`source,target,tgt_lng`, optional header row). An
 * empty `target` becomes a keep-original entry (the term stays in its source
 * spelling), represented as `target === source` — the wire shape the lexicon
 * already stores.
 */
export function parseGlossaryCSV(text: string): GlossaryCSVResult {
  const rows: GlossaryCSVRow[] = [];
  let skipped = 0;
  let headerChecked = false;
  for (const fields of csvRecords(text)) {
    if (fields.every((field) => field.trim() === "")) continue;
    const rawSource = fields[0] ?? "";
    const rawTarget = fields[1] ?? "";
    if (!headerChecked) {
      headerChecked = true;
      if (rawSource.trim().toLocaleLowerCase() === "source") continue;
    }
    const source = lexiconField(rawSource);
    const target = lexiconField(rawTarget);
    if (!source) {
      skipped++;
      continue;
    }
    if (!target) rows.push({ source, target: source, keepOriginal: true });
    else rows.push({ source, target, keepOriginal: false });
  }
  return { rows, skipped };
}

export interface LexiconMergeResult {
  entries: LexiconEntryInfo[];
  added: number;
  updated: number;
  skipped: number;
  keepOriginal: number;
}

/**
 * Merge parsed CSV rows into a lexicon draft: the import wins on a matching
 * source (case-insensitive, keeping the account's wording), a source repeated
 * later in the batch is skipped (first spelling wins, like cleanLexicon), and
 * the zh-Hant sort order matches addLexiconEntry.
 */
export function mergeLexiconEntries(
  existing: readonly LexiconEntryInfo[],
  imported: readonly GlossaryCSVRow[],
  limit: number,
): LexiconMergeResult {
  const entries = existing.map((entry) => ({ ...entry }));
  const result: LexiconMergeResult = { entries, added: 0, updated: 0, skipped: 0, keepOriginal: 0 };
  const batchSeen = new Set<string>();
  const ceiling = lexiconCeiling(limit);
  for (const row of imported) {
    const key = row.source.toLocaleLowerCase();
    if (batchSeen.has(key)) {
      result.skipped++;
      continue;
    }
    batchSeen.add(key);
    const note = row.keepOriginal ? KEEP_ORIGINAL_NOTE : "";
    const index = entries.findIndex((entry) => entry.source.toLocaleLowerCase() === key);
    if (index >= 0) {
      // A keep-original row keeps the account's own spelling: the CSV's
      // casing must not turn into a prescribed target (GPT + gpt,,auto).
      entries[index] = {
        ...entries[index],
        target: row.keepOriginal ? entries[index].source : row.target,
        note,
      };
      result.updated++;
    } else {
      if (entries.length >= ceiling) {
        result.skipped++;
        continue;
      }
      entries.push({ source: row.source, target: row.target, note });
      result.added++;
    }
    if (row.keepOriginal) result.keepOriginal++;
  }
  entries.sort((left, right) => left.source.localeCompare(right.source, "zh-Hant"));
  return result;
}

export function lexiconImportSummary(result: LexiconMergeResult): string {
  const parts = [`新增 ${result.added} 筆`, `更新 ${result.updated} 筆`];
  if (result.keepOriginal) parts.push(`保留原文 ${result.keepOriginal} 筆`);
  parts.push(`略過 ${result.skipped} 筆`);
  return `CSV 匯入完成：${parts.join("、")}，記得儲存。`;
}

/** app.ts:5126-5132 `sortCorrectionRules` (server's SQLite binary collation). */
export function sortCorrectionRules(entries: LexiconEntryInfo[]): void {
  entries.sort((left, right) => (left.source < right.source ? -1 : left.source > right.source ? 1 : 0));
}

/**
 * app.ts:5200-5221 `addCorrectionRule`. Case matters, so only an identical
 * source replaces an existing rule — the rule text itself stays literal (E08).
 */
export function addCorrectionRule(
  entries: LexiconEntryInfo[],
  sourceInput: string,
  targetInput: string,
  limit: number,
): LexiconAddOutcome {
  const source = collapseSpaces(sourceInput).slice(0, CORRECTION_FIELD_LIMIT);
  const target = collapseSpaces(targetInput).slice(0, CORRECTION_FIELD_LIMIT);
  if (!source || !target) return { kind: "error", message: "請輸入辨識原文與校正後的寫法" };
  const existing = entries.findIndex((rule) => rule.source === source);
  if (existing < 0 && entries.length >= (limit || 200)) {
    return { kind: "error", message: "校正詞庫已達數量上限" };
  }
  if (existing >= 0) {
    entries[existing] = { ...entries[existing], target };
  } else {
    entries.push({ source, target, note: "" });
  }
  sortCorrectionRules(entries);
  return {
    kind: existing >= 0 ? "updated" : "added",
    message: `${existing >= 0 ? "已更新" : "已新增"}「${source}」，記得儲存。`,
  };
}

/** app.ts:5076-5079 / :5189-5192 status + empty copy. */
export function lexiconStatus(entries: readonly LexiconEntryInfo[], limit: number, maxSourceLength: number): string {
  return `共 ${entries.length}／${limit || 500} 筆，原文最多 ${maxSourceLength || LEXICON_SOURCE_LIMIT} 個字元。`;
}

export const LEXICON_EMPTY = "詞庫還是空的，新增術語後翻譯會優先採用。";

export function correctionStatus(entries: readonly LexiconEntryInfo[], limit: number, maxFieldLength: number): string {
  return `共 ${entries.length}／${limit || 200} 組，每個欄位最多 ${maxFieldLength || CORRECTION_FIELD_LIMIT} 個字元。`
    + "比對分辨英文大小寫、英數底線需完整符合、長詞優先，且只替換一次不連鎖。";
}

export const CORRECTION_EMPTY = "還沒有校正規則；新增後只影響之後的轉錄工作。";

export function removedEntryMessage(source: string): string {
  return `已移除「${source}」，記得儲存。`;
}

/** index.html:561-581 dialog copy (verbatim). */
export const LEXICON_COPY = {
  title: "翻譯術語",
  subtitle: "帳號共用的術語對照，翻譯時優先採用這裡的譯名",
  sourceLabel: "原文",
  targetLabel: "譯名",
  add: "新增",
  importCsv: "匯入 CSV",
  importCsvAria: "匯入術語表 CSV",
  importFailed: "無法匯入 CSV：",
  save: "儲存詞庫",
  discard: "放棄未儲存的變更",
  loadDone: "詞庫載入完成。",
  loadFailed: "無法載入詞庫：",
  saved: (count: number): string => `詞庫已儲存，共 ${count} 筆。`,
  savedNotice: "翻譯術語已儲存",
  /** E08 未存保護 — 翻譯術語專屬文案（不得共用轉錄校正詞庫的確認語）。 */
  dirtyConfirm: "翻譯術語詞庫有未儲存的變更，要放棄嗎？",
  reloaded: "已重新載入遠端版本。",
} as const;

export const CORRECTION_COPY = {
  title: "轉錄校正詞庫",
  subtitle: "修正辨識出的原文錯字，轉錄完成後、翻譯之前套用；只影響之後的新工作",
  sourceLabel: "辨識原文",
  targetLabel: "校正為",
  add: "新增",
  save: "儲存規則",
  discard: "放棄未儲存的變更",
  loadDone: "詞庫載入完成。",
  loadFailed: "無法載入轉錄校正詞庫：",
  saved: (count: number): string => `規則已儲存，共 ${count} 組；之後開始的轉錄工作會使用這個版本。`,
  savedNotice: "轉錄校正詞庫已儲存",
  /** app.ts:5257-5259 `closeCorrectionLexicon` confirm (E08 未存保護). */
  dirtyConfirm: "轉錄校正詞庫有未儲存的變更，要放棄嗎？",
  reloaded: "已重新載入遠端版本。",
  /** app.ts:5238-5239 — 409 keeps the draft (E08/E10). */
  saveFailedPrefix: "儲存失敗：",
} as const;

/* ── 語音語言選擇 (app.ts:4835-5023, E08) ─────────────────────────────── */

export const LANGUAGE_MODE_OPTIONS: ReadonlyArray<{ value: string; label: string }> = [
  { value: "auto", label: "自動偵測" },
  { value: "fixed", label: "指定單一語言" },
  { value: "candidates", label: "候選語言" },
];

/** app.ts:4884-4890 — the selection's normalised `{mode, ids}`. */
export function normaliseLanguageSelection(selection: LanguageSelectionInfo): { mode: string; ids: string[] } {
  const ids = Array.isArray(selection.ids) ? selection.ids : [];
  const mode = ["auto", "fixed", "candidates"].includes(selection.mode ?? "") ? (selection.mode ?? "auto") : "auto";
  return { mode, ids };
}

/** app.ts:4979-4990 `validateLanguageSelection` — the server's rules first. */
export function validateLanguageSelection(
  selection: { mode: string; ids: readonly string[] },
  maxCandidates: number | null = null,
): { mode: string; ids: string[] } | { error: string } {
  const limit = maxCandidates || 4;
  if (selection.mode === "auto") return { mode: "auto", ids: [] };
  if (selection.mode === "fixed") {
    if (selection.ids.length !== 1) return { error: "指定單一語言時必須選擇一種語言。" };
    return { mode: "fixed", ids: [...selection.ids] };
  }
  if (selection.ids.length < 2) return { error: "候選語言至少需要兩種。" };
  if (selection.ids.length > limit) return { error: `候選語言最多 ${limit} 種。` };
  return { mode: selection.mode, ids: [...selection.ids] };
}

/** app.ts:4914-4918 — the detection note under the picker. */
export function languageDetectionNote(selection: LanguageSelectionInfo, hint: string): string {
  const parts: string[] = [];
  if (selection.detected) parts.push(`上次偵測結果：${selection.detectedLabel || selection.detected}`);
  if (selection.mismatch) parts.push("偵測結果不在候選語言內，字幕以實際偵測結果為準。");
  if (normaliseLanguageSelection(selection).mode === "candidates") parts.push(hint);
  return parts.filter(Boolean).join(" · ");
}

/** index.html:369 — the candidates-mode hint (video picker uses ""). */
export const LANGUAGE_CANDIDATE_HINT = "候選模式會請供應商自動偵測，再核對結果是否落在候選清單內。";

/** app.ts:5005-5020 `saveLanguageSelection` notices. */
export function languageSavedNotice(mode: string, languages: readonly LanguageInfo[], ids: readonly string[]): string {
  if (mode === "auto") return "已改為自動偵測語言";
  if (mode === "fixed") return `已指定${languageLabel(languages, ids[0])}`;
  return `已設定 ${ids.length} 種候選語言`;
}

/** app.ts:5023-5031 `addLanguageCandidate` notices/limits. */
export function addLanguageCandidateOutcome(
  selection: { mode: string; ids: readonly string[] },
  chosen: string,
  languages: readonly LanguageInfo[],
  maxCandidates: number | null,
): { ids: string[]; message?: string } {
  const current = [...selection.ids];
  const limit = maxCandidates || 4;
  if (current.includes(chosen)) return { ids: current, message: `${languageLabel(languages, chosen)}已在候選清單中` };
  if (current.length >= limit) return { ids: current, message: `候選語言最多 ${limit} 種` };
  current.push(chosen);
  return { ids: current };
}

/** app.ts:4878-4879 — removing the only candidate falls back to auto. */
export function removeLanguageCandidate(selection: { ids: readonly string[] }, languageId: string): string[] {
  return selection.ids.filter((item) => item !== languageId);
}

export function candidateRemoveLabel(languages: readonly LanguageInfo[], languageId: string): string {
  return `移除候選語言 ${languageLabel(languages, languageId)}`;
}

export function lexiconRemoveLabel(source: string): string {
  return `移除詞彙 ${source}`;
}

export function correctionRemoveLabel(source: string): string {
  return `移除規則 ${source}`;
}
