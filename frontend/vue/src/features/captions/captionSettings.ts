/**
 * Caption style form model (W09, C02/C03/C07, X19).
 *
 * The bilingual form is driven entirely by the *server* style schema
 * (`/api/config → caption_style`): field kinds, ranges, max lengths, choice
 * lists and defaults all come from the schema, and every value is validated by
 * the classic engine's `normaliseValues` (captions.ts:283-341) — this module
 * never hard-codes a style limit (計畫 5.1「不另造一份伺服器樣式限制」).
 *
 * The readout/format helpers mirror the engine's `styleReadout`
 * (captions.ts:726-731) and the legacy panel copy (index.html:326-334,
 * app.ts:3333-3382, :6132-6141).
 */
import type {
  CaptionsFieldValue,
  CaptionsGlobalApi,
  CaptionsLayoutItem,
  CaptionsSettings,
  CaptionsStyleField,
  CaptionsStyleSchema,
  CaptionsValues,
} from "../../adapters/classicEngines";

/** Captions schema groups, split by Chinese primary and English secondary styles. */
export const STYLE_GROUP_LABELS: Readonly<Record<string, string>> = {
  primary_text: "中文主要字幕・文字",
  primary_lines: "中文主要字幕・每次顯示字數",
  primary_colour: "中文主要字幕・顏色",
  primary_outline: "中文主要字幕・描邊與陰影",
  primary_placement: "中文主要字幕・位置與邊距",
  primary_scale: "中文主要字幕・縮放與間距",
  primary_advanced: "中文主要字幕・進階",
  secondary_text: "英文次要字幕・文字",
  secondary_lines: "英文次要字幕・每次顯示字數",
  secondary_colour: "英文次要字幕・顏色",
  secondary_outline: "英文次要字幕・描邊與陰影",
  secondary_placement: "英文次要字幕・位置與邊距",
  secondary_scale: "英文次要字幕・縮放與間距",
  secondary_advanced: "英文次要字幕・進階",
};

/** index.html:251 `#captionModeSelect` options + the segment buttons' labels. */
export const CAPTION_MODE_OPTIONS = ["none", "translated", "bilingual"] as const;
export type CaptionModeOption = (typeof CAPTION_MODE_OPTIONS)[number];
export const CAPTION_MODE_LABELS: Readonly<Record<CaptionModeOption, string>> = {
  none: "無",
  translated: "中文",
  bilingual: "雙語",
};

/** app.ts:5564 `CAPTION_FORMAT_LABELS` (the format chip reads `.toUpperCase()`). */
export const CAPTION_FORMAT_LABELS: Readonly<Record<string, string>> = {
  srt: "SRT",
  vtt: "WebVTT",
  ass: "ASS",
};

/** index.html:253 — toggling the format is presentation-only (X21/C01). */
export const CAPTION_FORMAT_BUTTON_TITLE = "切換畫面字幕呈現（不影響下載格式）";

/** app.ts:3358 — reset copy (style only; caption text is never touched). */
export const CAPTION_STYLE_RESET_NOTICE = "字幕樣式已重設為預設值，字幕文字未變更";

/** One schema group's fields in server order (engine renderControls order). */
export interface StyleGroupView {
  group: string;
  label: string;
  fields: CaptionsStyleField[];
}

export function styleGroups(schema: CaptionsStyleSchema): StyleGroupView[] {
  const views: StyleGroupView[] = [];
  for (const group of schema.groups) {
    const fields = schema.fields.filter((field) => field.group === group);
    if (!fields.length) continue;
    views.push({ group, label: STYLE_GROUP_LABELS[group] ?? group, fields });
  }
  return views;
}

/** Engine `styleReadout` (captions.ts:726-731) verbatim. */
export function styleReadout(field: CaptionsStyleField, value: CaptionsFieldValue): string {
  if (field.type === "bool") return value ? "開" : "關";
  if (field.type === "choice") return (field.choices || []).find(([option]) => option === value)?.[1] || "";
  return field.type === "text" ? "" : `${value}${field.suffix || ""}`;
}

/**
 * The live form state: `<input>` values as strings / checkboxes as booleans
 * (engine `readControls`, captions.ts:915-923). Validation/clamping happens
 * through `normaliseValues` — never here.
 */
export type StyleFormState = Record<string, string | boolean>;

export function formStateFromValues(fields: readonly CaptionsStyleField[], values: CaptionsValues): StyleFormState {
  const state: StyleFormState = {};
  for (const field of fields) {
    const value = values[field.key];
    state[field.key] = field.type === "bool" ? Boolean(value) : String(value ?? field.default ?? "");
  }
  return state;
}

/** Engine `readControls` mapping (captions.ts:915-923) before normalisation. */
export function rawValuesFromForm(fields: readonly CaptionsStyleField[], form: StyleFormState): Record<string, CaptionsFieldValue> {
  const values: Record<string, CaptionsFieldValue> = {};
  for (const field of fields) {
    const value = form[field.key];
    if (value === undefined) continue;
    values[field.key] = field.type === "bool" ? Boolean(value) : String(value);
  }
  return values;
}

export function normaliseForm(
  api: CaptionsGlobalApi,
  schema: CaptionsStyleSchema,
  form: StyleFormState,
): CaptionsValues {
  return api.normaliseValues(rawValuesFromForm(schema.fields, form), { fields: schema.fields, groups: schema.groups });
}

/** Schema defaults (engine `defaults()`, captions.ts) rebuilt from the schema. */
export function schemaDefaults(schema: CaptionsStyleSchema): Record<string, CaptionsFieldValue> {
  const defaults: Record<string, CaptionsFieldValue> = {};
  for (const field of schema.fields) defaults[field.key] = field.default;
  return defaults;
}

/**
 * Mode/format views of the legacy selection flow (app.ts:1097-1124,
 * :5587-5589, :5720-5732): the playback selection is `playbackMode`, while the
 * export language default is the *layout* language — a playback preference
 * never changes the output default (C11).
 */
export function playbackSelection(
  api: CaptionsGlobalApi,
  settings: CaptionsSettings,
  layout: CaptionsLayoutItem | null | undefined,
): CaptionModeOption {
  const mode = api.playbackMode(settings, layout);
  return mode === "none" || mode === "translated" || mode === "bilingual" ? mode : "bilingual";
}

export type CaptionLanguageDefault = "original" | "translated" | "bilingual";

/** app.ts:1105-1107 `activeCaptionLanguageDefault() || "bilingual"`. */
export function captionLanguageDefault(
  api: CaptionsGlobalApi,
  layout: CaptionsLayoutItem | null | undefined,
): CaptionLanguageDefault {
  const mode = api.layoutLanguage(layout);
  return mode ?? "bilingual";
}

/** app.ts:1117-1124 `selectPlayerCaptionMode` value mapping. */
export function captionModeSettings(
  api: CaptionsGlobalApi,
  mode: CaptionModeOption,
): { captionMode: string; captionLanguageOverride: string | null } {
  return {
    captionMode: mode,
    captionLanguageOverride: api.canonicalLanguage(mode),
  };
}
