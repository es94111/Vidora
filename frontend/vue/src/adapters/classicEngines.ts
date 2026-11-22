/**
 * Structural typing + runtime validation for the classic `Vidora*` engine
 * globals (計畫 5.4 items 1–4, X30).
 *
 * The engines stay classic same-origin scripts publishing globals
 * (`/static/captions.js` → `VidoraCaptions`, `/static/player-controls.js` →
 * `VidoraPlayerControls`, `/static/chapters.js` → `VidoraChapters`,
 * `/static/watch-activity.js` → `VidoraWatch`; loaders in
 * adapters/engineLoader.ts). This module only *wraps* them: the rendering /
 * measurement / scheduling algorithms are never re-implemented here (P4
 * rule 2). The interfaces below mirror the consumed surface of the legacy
 * declarations (frontend/src/captions.ts, player-controls.ts, chapters.ts,
 * watch-activity.ts) with `unknown` in place of unchecked shapes; every
 * global and every created handle is structurally validated at runtime before
 * use — no `any`, no blind casts (§5.3).
 *
 * Engine payloads (chapter entries, storyboard descriptors, caption segments)
 * keep their legacy snake_case field names and millisecond units verbatim so
 * the engines see exactly what the legacy pages passed them (1.4.4).
 */
import { isRecord } from "../core/validate";

// ────────────────────────────── captions ──────────────────────────────

export type CaptionsFieldValue = string | number | boolean;
export type CaptionsFieldKind = "int" | "bool" | "choice" | "colour" | "text";
export type CaptionsLanguageMode = "original" | "translated" | "bilingual";
export type CaptionsDisplayMode = CaptionsLanguageMode | "none";
export type CaptionsPlaybackMode = "none" | "translated" | "bilingual";
export type CaptionsFormat = "vtt" | "ass";
export type CaptionsPosition = "top" | "middle" | "bottom";
export type CaptionsCaptionLine = "source" | "translated";
export type CaptionsLanguageValue = string | number | boolean | CaptionsLayoutItem | null | undefined;
export type CaptionsLayoutValue = CaptionsLayoutItem | CaptionsLayoutItem[] | null | undefined;

/** Open record: the server-owned bilingual schema stays authoritative (X19/C02). */
export type CaptionsValues = Record<string, CaptionsFieldValue>;
export type CaptionsSettings = Record<string, string | number | boolean | null | undefined>;

export interface CaptionsStyleFieldInput {
  key: string;
  type: string;
  group: string;
  label: string;
  default: CaptionsFieldValue | null;
  min?: number | null;
  max?: number | null;
  max_length?: number | null;
  suffix?: string | null;
  safe_name?: boolean | null;
  choices?: [string, string][] | null;
}

export interface CaptionsStyleField extends CaptionsStyleFieldInput {
  type: CaptionsFieldKind;
  default: CaptionsFieldValue;
}

export interface CaptionsStyleSchemaSource {
  fields?: CaptionsStyleFieldInput[] | null;
  groups?: string[] | null;
}

export interface CaptionsStyleSchema {
  groups: string[];
  fields: CaptionsStyleField[];
}

export interface CaptionsStyle {
  values: CaptionsValues;
  alignment: number;
  fontSize: number;
  fontColor: string;
  background: string;
  position: CaptionsPosition;
  horizontal: number;
  borderStyle: string;
  outline: number;
  shadow: number;
  marginLeft: number;
  marginRight: number;
  marginVertical: number;
  format: CaptionsFormat;
  /** Character units one line may hold: full-width characters count two. */
  lineUnits?: number;
  /** Lines one caption page shows at most. */
  maxLines?: number;
}

export interface CaptionsTiming {
  start_ms: number;
  end_ms: number;
}

export interface CaptionsSegment extends CaptionsTiming {
  /** Wire ids pass through verbatim (the permissive wire decode admits any scalar). */
  id?: string | number | boolean | null;
  cue_id?: string | number | null;
  ordinal?: string | number | null;
  source_text?: string | null;
  translated_text?: string | null;
}

export interface CaptionsTranslationCue extends CaptionsTiming {
  text?: string | null;
  source_text?: string | null;
  source_segment_ids?: ReadonlyArray<string | number> | null;
}

export interface CaptionsLayoutItem {
  [key: string]: unknown;
  mode?: CaptionsLanguageValue;
  language_mode?: CaptionsLanguageValue;
  layout_context?: CaptionsLayoutItem | null;
  metadata?: CaptionsLayoutItem | null;
  layout_json?: CaptionsLayoutItem | null;
  layout?: CaptionsLayoutItem | null;
  layout_revision?: unknown;
  cue_id?: string | number | null;
  id?: string | number | null;
  ordinal?: string | number | null;
  source_text?: string | null;
  translated_text?: string | null;
  source?: unknown;
  translated?: unknown;
  source_lines?: unknown;
  translated_lines?: unknown;
}

export interface CaptionsData {
  enabled?: boolean;
  mode?: CaptionsDisplayMode;
  settings?: CaptionsSettings;
  layout?: CaptionsLayoutItem | null;
  segments?: CaptionsSegment[] | null;
  translation_cues?: CaptionsTranslationCue[] | null;
  duration_ms?: number;
  id?: string | number | null;
  revision?: number | null;
  current_subtitle_revision?: number | null;
}

export type CaptionsDataProvider = () => CaptionsData | null | undefined;

export interface CaptionsSnapshot {
  mode: CaptionsDisplayMode;
  segment: CaptionsSegment | null;
  translationCue: CaptionsTranslationCue | null;
  sourceLines: string[];
  translatedLines: string[];
  sourceApproved: boolean;
  translatedApproved: boolean;
  sourceTiming: CaptionsSegment | null;
  translationTiming: CaptionsTranslationCue | CaptionsSegment | null;
}

export interface CaptionsViewport {
  [key: string]: number;
  left: number;
  top: number;
  width: number;
  height: number;
}

export interface CaptionsPicture {
  width: number;
  height: number;
  scale: number;
  viewport?: CaptionsViewport;
}

export interface CaptionsNativeLayout {
  fontSize: number;
  height: number;
  vertical: number;
  viewport: CaptionsViewport;
  maxEm: number;
  maxLines: number;
  maxUnits?: number;
}

export interface CaptionsPresentation {
  format: CaptionsFormat;
  approximate: boolean;
  nativeFullscreen: boolean;
  note: string;
}

export interface CaptionsCreateOptions {
  player: HTMLVideoElement;
  overlay: HTMLElement;
  source: HTMLElement;
  translation: HTMLElement;
  track?: HTMLTrackElement | null;
  panel?: HTMLElement | null;
  container?: HTMLElement | null;
  document?: Document | null;
  data?: CaptionsData | CaptionsDataProvider | null;
  schema?: CaptionsStyleSchemaSource | (() => CaptionsStyleSchemaSource | null | undefined) | null;
  controlPrefix?: string;
  styleSheet?: CSSStyleSheet | null;
  groupLabels?: Record<string, string>;
  onStyleInput?: (values: CaptionsValues, event: Event) => void;
  onPresentationChange?: (info: CaptionsPresentation) => void;
}

export interface CaptionsEngine {
  schema: () => CaptionsStyleSchema;
  style: (settings?: CaptionsSettings) => CaptionsStyle;
  presentation: () => CaptionsPresentation;
  renderControls: () => void;
  syncControls: (settings?: CaptionsSettings) => void;
  readControls: () => CaptionsValues;
  apply: () => void;
  render: () => void;
  clear: () => void;
  defaults: () => Record<string, CaptionsFieldValue>;
  setData: (data: CaptionsData | CaptionsDataProvider | null | undefined) => void;
  invalidate: () => void;
  snapshot: (milliseconds?: number) => CaptionsSnapshot;
  nativePayload: () => string;
  syncNativeTrack: (data?: CaptionsData | null, currentStyle?: CaptionsStyle) => boolean;
  pages: (text: string, element: HTMLElement) => string[];
  destroy: () => void;
}

export interface CaptionsGlobalApi {
  create: (options: CaptionsCreateOptions) => CaptionsEngine;
  styleSchema: (value: CaptionsStyleSchemaSource | null | undefined) => CaptionsStyleSchema;
  normaliseValues: (settings: CaptionsSettings, schema: CaptionsStyleSchemaSource | null | undefined) => CaptionsValues;
  normaliseStyle: (settings: CaptionsSettings | undefined, schema: CaptionsStyleSchemaSource | null | undefined) => CaptionsStyle;
  captionMode: (settings: CaptionsSettings | undefined, layout: CaptionsLayoutItem | null | undefined) => CaptionsDisplayMode;
  playbackMode: (settings: CaptionsSettings | undefined, layout: CaptionsLayoutItem | null | undefined) => CaptionsPlaybackMode;
  canonicalLanguage: (value: CaptionsLanguageValue) => CaptionsLanguageMode | null;
  layoutLanguage: (value: CaptionsLayoutItem | null | undefined) => CaptionsLanguageMode | null;
  layoutItems: (value: CaptionsLayoutValue) => CaptionsLayoutItem[];
  layoutCueFor: (segment: CaptionsSegment | null | undefined, index: number, layout: CaptionsLayoutValue) => CaptionsLayoutItem | null;
  layoutLines: (row: CaptionsLayoutItem | null | undefined, language: CaptionsCaptionLine, fallback?: string) => string[];
  selectCaption: (data: CaptionsData | null | undefined, milliseconds: number) => CaptionsSnapshot;
  nativePayload: (data: CaptionsData | null | undefined, style: CaptionsStyle, layout?: CaptionsNativeLayout) => string;
  SOURCE_FONT_SCALE: number;
  MISSING_TRANSLATION: string;
}

const CAPTIONS_GLOBAL_FUNCTIONS: readonly (keyof CaptionsGlobalApi)[] = [
  "create", "styleSchema", "normaliseValues", "normaliseStyle", "captionMode", "playbackMode",
  "canonicalLanguage", "layoutLanguage", "layoutItems", "layoutCueFor", "layoutLines",
  "selectCaption", "nativePayload",
];

export function isCaptionsGlobalApi(value: unknown): value is CaptionsGlobalApi {
  if (!isRecord(value)) return false;
  return CAPTIONS_GLOBAL_FUNCTIONS.every((key) => typeof value[key] === "function")
    && typeof value.SOURCE_FONT_SCALE === "number"
    && typeof value.MISSING_TRANSLATION === "string";
}

const CAPTIONS_ENGINE_FUNCTIONS: readonly (keyof CaptionsEngine)[] = [
  "schema", "style", "presentation", "renderControls", "syncControls", "readControls", "apply",
  "render", "clear", "defaults", "setData", "invalidate", "snapshot", "nativePayload",
  "syncNativeTrack", "pages", "destroy",
];

export function isCaptionsEngine(value: unknown): value is CaptionsEngine {
  return isRecord(value) && CAPTIONS_ENGINE_FUNCTIONS.every((key) => typeof value[key] === "function");
}

// ─────────────────────────── player controls ───────────────────────────

/** Storyboard descriptor exactly as the engine consumes it (player-controls.ts:1-9). */
export interface ControlsStoryboard {
  status_url: string;
  url: string;
  state: string;
  retry_after?: number;
  frames?: number;
  cols?: number;
  rows?: number;
  duration_ms?: number;
}

export interface ControlsChapter {
  start_ms: number;
  end_ms: number;
  title: string;
}

export type ControlsStoryboardResponse = { storyboard?: ControlsStoryboard } | ControlsStoryboard | null;

export interface PlayerControlsOptions {
  player: HTMLVideoElement;
  container: HTMLElement;
  enabled?: () => boolean;
  canInteract?: () => boolean;
  groupedControls?: boolean;
  onFullscreen?: () => Promise<void> | void;
  canFullscreen?: () => unknown;
  onError?: (message: string) => void;
  storyboards?: () => ControlsStoryboard | null;
  fetchStoryboard?: (url: string) => Promise<ControlsStoryboardResponse>;
}

export interface PlayerControlsHandle {
  sync: () => void;
  toggleFullscreen: () => Promise<void>;
  setChapters: (value: unknown) => void;
}

export interface PlayerControlsGlobalApi {
  create: (options: PlayerControlsOptions) => PlayerControlsHandle;
}

export function isPlayerControlsGlobalApi(value: unknown): value is PlayerControlsGlobalApi {
  return isRecord(value) && typeof value.create === "function";
}

const CONTROLS_HANDLE_FUNCTIONS: readonly (keyof PlayerControlsHandle)[] = ["sync", "toggleFullscreen", "setChapters"];

export function isPlayerControlsHandle(value: unknown): value is PlayerControlsHandle {
  return isRecord(value) && CONTROLS_HANDLE_FUNCTIONS.every((key) => typeof value[key] === "function");
}

// ────────────────────────────── chapters ──────────────────────────────

export interface ChapterEntry {
  id?: string;
  title: string;
  points: string[];
  start_ms: number;
  end_ms: number;
}

export interface ChapterVideo {
  id: string;
  duration_ms?: number;
}

export interface ChapterJob {
  id: string;
  kind?: string;
  video_id?: string;
  status: string;
  message?: string;
  error?: string;
}

export interface ChapterPayload {
  /** Wire revision integer, verbatim (`chapters.Revision` refuses anything else). */
  revision?: number;
  video_id?: string;
  enabled?: boolean;
  needs_update?: boolean;
  chapters?: ChapterEntry[];
}

export interface ChapterRequestResult extends ChapterPayload {
  job?: ChapterJob | null;
  jobs?: ChapterJob[] | null;
  [key: string]: unknown;
}

export type ChapterRequestFn = (url: string, init?: RequestInit) => Promise<ChapterRequestResult>;

export interface ChaptersOptions {
  root: HTMLElement;
  player: HTMLVideoElement;
  request?: ChapterRequestFn;
  canGenerate?: () => boolean;
  onSeek?: (milliseconds: number) => void;
  onChange?: (chapters: ChapterEntry[]) => void;
  readOnly?: boolean;
}

export interface ChaptersHandle {
  setVideo: (value: ChapterVideo | null) => void;
  load: (resume?: boolean) => Promise<void>;
  show: (value: ChapterPayload | null) => void;
  clear: () => void;
  hasDraft: () => boolean;
  updateCurrent: () => void;
}

export interface ChaptersGlobalApi {
  create: (options: ChaptersOptions) => ChaptersHandle;
  time: (milliseconds: number, precise?: boolean) => string;
  parseTime: (value: string) => number;
}

export function isChaptersGlobalApi(value: unknown): value is ChaptersGlobalApi {
  return isRecord(value) && typeof value.create === "function"
    && typeof value.time === "function" && typeof value.parseTime === "function";
}

const CHAPTERS_HANDLE_FUNCTIONS: readonly (keyof ChaptersHandle)[] =
  ["setVideo", "load", "show", "clear", "hasDraft", "updateCurrent"];

export function isChaptersHandle(value: unknown): value is ChaptersHandle {
  return isRecord(value) && CHAPTERS_HANDLE_FUNCTIONS.every((key) => typeof value[key] === "function");
}

// ─────────────────────────── watch activity ───────────────────────────

export interface WatchTracker {
  setSource: (videoId: string | null, url?: string) => void;
  destroy: () => void;
}

export interface WatchOptions {
  player: HTMLVideoElement;
}

export interface WatchGlobalApi {
  create: (options: WatchOptions) => WatchTracker;
}

export function isWatchGlobalApi(value: unknown): value is WatchGlobalApi {
  return isRecord(value) && typeof value.create === "function";
}

export function isWatchTracker(value: unknown): value is WatchTracker {
  return isRecord(value) && typeof value.setSource === "function" && typeof value.destroy === "function";
}

// ───────────────────────────── global lookup ─────────────────────────────

export const CLASSIC_ENGINE_GLOBALS = {
  captions: "VidoraCaptions",
  controls: "VidoraPlayerControls",
  chapters: "VidoraChapters",
  watch: "VidoraWatch",
} as const;

export type ClassicEngineKey = keyof typeof CLASSIC_ENGINE_GLOBALS;

/** Diagnosable wrapper failure (X30/G12): never a bare `undefined is not a function`. */
export class EngineContractError extends Error {
  readonly engine: ClassicEngineKey;
  readonly detail: string;

  constructor(engine: ClassicEngineKey, detail: string) {
    super(`classic 引擎介面不符合契約：${CLASSIC_ENGINE_GLOBALS[engine]}（${detail}）`);
    this.name = "EngineContractError";
    this.engine = engine;
    this.detail = detail;
  }
}

type Guard<T> = (value: unknown) => value is T;

/**
 * Read + structurally validate one engine global. Returns null when absent so
 * callers can distinguish "not loaded yet" from "loaded but broken"; a loaded
 * global with a wrong shape throws EngineContractError.
 */
export function readClassicEngine<T>(engine: ClassicEngineKey, scope: object, guard: Guard<T>): T | null {
  const value: unknown = Reflect.get(scope, CLASSIC_ENGINE_GLOBALS[engine]);
  if (value === undefined || value === null) return null;
  if (!guard(value)) throw new EngineContractError(engine, "global shape");
  return value;
}
