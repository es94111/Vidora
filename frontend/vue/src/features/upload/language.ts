/**
 * 語音語言選擇 (legacy `LANGUAGE_PICKERS.import` half, app.ts:4835-5005).
 *
 * The `{ mode, ids }` wire contract (AppLanguageChoice, app.ts:118-121) is
 * shared by the upload complete query and both import endpoints; validation
 * repeats the server rules so a bad selection never leaves the page
 * (app.ts:4979-4997). The catalogue falls back to the legacy built-in short
 * list when `/api/languages` is unavailable (app.ts:4828-4836, :6818-6820).
 */
import type { LanguageChoice, LanguageCatalogueInfo, LanguageInfo } from "../../api/types";

/** app.ts:4828-4833 FALLBACK_LANGUAGES. */
export const FALLBACK_LANGUAGES: readonly LanguageInfo[] = [
  { id: "en", code: "en", label: "英文" },
  { id: "zh", code: "zh", label: "中文" },
  { id: "ja", code: "ja", label: "日文" },
  { id: "ko", code: "ko", label: "韓文" },
];

export const DEFAULT_MAX_CANDIDATES = 4;

export type LanguageMode = "auto" | "fixed" | "candidates";

/** app.ts:4835-4836 languageCatalogue. */
export function languageCatalogue(catalogue: LanguageCatalogueInfo | null): readonly LanguageInfo[] {
  return catalogue && catalogue.languages.length ? catalogue.languages : FALLBACK_LANGUAGES;
}

export function maxLanguageCandidates(catalogue: LanguageCatalogueInfo | null): number {
  return catalogue?.maxCandidates && catalogue.maxCandidates > 0
    ? catalogue.maxCandidates
    : DEFAULT_MAX_CANDIDATES;
}

/** app.ts:4838-4846 languageEntry / languageLabel. */
export function languageLabel(
  catalogue: LanguageCatalogueInfo | null,
  languageId: string | null | undefined,
): string {
  const wanted = String(languageId || "").toLocaleLowerCase();
  const entry = languageCatalogue(catalogue).find((item) => item.id.toLocaleLowerCase() === wanted);
  return entry?.label || String(languageId || "");
}

/** Select-option label (app.ts:4876). */
export function languageOptionLabel(entry: LanguageInfo): string {
  return entry.code === entry.id ? entry.label : `${entry.label} · ${entry.code}`;
}

/** The wire value is always a fresh `{ mode, ids }` (app.ts:4932-4943). */
export function languageChoiceOf(mode: string, ids: readonly string[]): LanguageChoice {
  if (mode === "fixed") {
    return { mode: "fixed", ids: ids.length ? [ids[0]] : [] };
  }
  if (mode === "candidates") return { mode: "candidates", ids: [...ids] };
  return { mode: "auto", ids: [] };
}

/** The same rules the server applies (app.ts:4979-4990 validateLanguageSelection). */
export function validateLanguageSelection(
  selection: LanguageChoice,
  maxCandidates: number = DEFAULT_MAX_CANDIDATES,
): LanguageChoice {
  const limit = maxCandidates > 0 ? maxCandidates : DEFAULT_MAX_CANDIDATES;
  if (selection.mode === "auto") return { mode: "auto", ids: [] };
  if (selection.mode === "fixed") {
    if (selection.ids.length !== 1) throw new Error("指定單一語言時必須選擇一種語言。");
    return selection;
  }
  if (selection.ids.length < 2) throw new Error("候選語言至少需要兩種。");
  if (selection.ids.length > limit) throw new Error(`候選語言最多 ${limit} 種。`);
  return selection;
}

/** Human summary for the playlist confirmation line (app.ts:2552-2553). */
export function languageChoiceSummary(
  catalogue: LanguageCatalogueInfo | null,
  selection: LanguageChoice,
): string {
  return selection.mode === "auto"
    ? "自動偵測"
    : selection.ids.map((id) => languageLabel(catalogue, id)).join("、");
}
