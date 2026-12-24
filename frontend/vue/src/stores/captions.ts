/**
 * Captions domain store (W09, 計畫 5.2 — the single owner of subtitle data,
 * style settings, layout state and the caption language assets).
 *
 * Ownership rules kept here:
 * - Scope isolation (L07/X10/C08): every attach bumps a generation and every
 *   async write-back re-checks `videoId` + generation (plus the per-request
 *   layout token) before touching state — an A→B→A switch can never land a
 *   late A response on B, or a stale A response on the new A.
 * - Base revision (X12/E02/E07): `baseRevision` is the ONLY revision edits may
 *   be based on. Comparison data (`comparison`) is read-only and can never
 *   become a save base. 409 handling lives in the editors (conflict.ts) and
 *   never clears a draft.
 * - Large cue arrays are `shallowRef` + immutable replacement (X25/C15): no
 *   deep proxies over thousands of cues, no per-tick re-filtering.
 * - Caption algorithms are NOT reimplemented (X19): style validation, mode
 *   priority and layout row extraction call the classic `VidoraCaptions`
 *   helpers (features/captions/captionsApi.ts).
 * - `vidora:auto-split:<videoId>` (5.6) is a per-video preference; switching
 *   videos can never overwrite another video's marker.
 *
 * Legacy mapping: app.ts:1034-1231 (layout state), :2152-2280 (layout
 * preview/apply/restore + reloadSubtitles), :2879-3095 (cue mutations),
 * :3333-3382 (settings save/reset), :4456-4760 (batch/cue ops + auto-split),
 * :4761-4834 (revisions), :3383-3419 + :5033-5282 (glossary/lexicons),
 * :4835-5023 (language selection).
 */
import { computed, ref, shallowRef, type ComputedRef, type Ref, type ShallowRef } from "vue";
import { defineStore } from "pinia";
import {
  createWorkspaceClient,
  type SubtitleLayoutApplyBody,
  type SubtitleLayoutDraftBody,
  type SubtitleLayoutRestoreBody,
  type SubtitleOperation,
  type WorkspaceTransferClient,
} from "../api/clients/workspace";
import { isApiError } from "../api/errors";
import {
  normaliseSubtitleLayoutPayload,
  settingsForEngine,
  type GlossaryTermInfo,
  type JobDetailInfo,
  type LanguageInfo,
  type LanguageSelectionInfo,
  type CorrectionLexiconInfo,
  type LexiconEntryInfo,
  type LexiconInfo,
  type SubtitleBatchPreviewInfo,
  type SubtitleBatchResultInfo,
  type SubtitleLayoutNormalisedInfo,
  type SubtitleLayoutPayloadInfo,
  type SubtitleRevisionDetailInfo,
  type SubtitleRevisionInfo,
  type SubtitleSegmentInfo,
  type TranslationCueInfo,
  type TranslationCueResultInfo,
  type VideoDetailInfo,
  type VideoSettingsInfo,
} from "../api/types";
import type {
  CaptionsData,
  CaptionsLayoutItem,
  CaptionsSegment,
  CaptionsSettings,
  CaptionsStyleSchemaSource,
  CaptionsTranslationCue,
  CaptionsValues,
} from "../adapters/classicEngines";
import { captionsApi, loadCaptionsApi } from "../features/captions/captionsApi";
import { schemaDefaults } from "../features/captions/captionSettings";
import {
  autoSplitPreference,
  autoSplitPreferenceStore,
  autoTranslateAttempted,
  hasLongSubtitleCue,
  markAutoSplitPreference,
  markAutoTranslateAttempt,
  missingTranslationSegments,
  splitLongOperation,
  subtitleSplitBudget,
  type SubtitleSplitBudget,
} from "../features/captions/subtitleEditor";
import type { KeyValueStore } from "../core/storage";
import { useSessionStore } from "./session";
import { useToast } from "../composables/useToast";

/** Legacy `notify()` (app.ts:919-925) — one neutral toast per outcome. */
export type CaptionsNotifier = (kind: "success" | "error", message: string) => void;

function emptySettings(): VideoSettingsInfo {
  return { values: {}, captionFormat: null, captionMode: null, captionLanguageOverride: null, glossary: [] };
}

function engineSegment(segment: SubtitleSegmentInfo): CaptionsSegment {
  return {
    id: segment.id,
    start_ms: segment.startMs,
    end_ms: segment.endMs,
    source_text: segment.sourceText,
    translated_text: segment.translatedText,
  };
}

function engineCue(cue: TranslationCueInfo): CaptionsTranslationCue {
  return {
    start_ms: cue.startMs, end_ms: cue.endMs, text: cue.text, source_segment_ids: cue.sourceSegmentIds,
    ...(cue.sourceText ? { source_text: cue.sourceText } : {}),
  };
}

export const useCaptionsStore = defineStore("captions", () => {
  /* ── seams ─────────────────────────────────────────────────────────── */
  let client: WorkspaceTransferClient | null = null;
  let notifier: CaptionsNotifier | null = null;
  let storage: KeyValueStore | null | undefined;
  let seekHandler: ((milliseconds: number) => void) | null = null;
  let clipHandler: ((startMs: number, endMs: number) => void) | null = null;

  function api(): WorkspaceTransferClient {
    return (client ??= createWorkspaceClient());
  }

  function setClient(next: WorkspaceTransferClient | null): void {
    client = next;
  }

  function setNotifier(next: CaptionsNotifier | null): void {
    notifier = next;
  }

  function notify(kind: "success" | "error", message: string): void {
    if (notifier) notifier(kind, message);
  }

  function localStore(): KeyValueStore | null {
    if (storage === undefined) storage = autoSplitPreferenceStore();
    return storage;
  }

  function setSeekHandler(next: ((milliseconds: number) => void) | null): void {
    seekHandler = next;
  }

  /** app.ts:3256-3265 seekTo — the player notice copy lives behind the shell. */
  function requestSeek(milliseconds: number): void {
    seekHandler?.(milliseconds);
  }

  function setClipHandler(next: ((startMs: number, endMs: number) => void) | null): void {
    clipHandler = next;
  }

  /** 只播放這一小段就停下來，用來逐句核對字幕。 */
  function requestClip(startMs: number, endMs: number): void {
    clipHandler?.(startMs, endMs);
  }

  /** 播放器目前的位置，讓逐字稿標示正在說的那一句。 */
  const playheadMs = ref(0);
  function setPlayheadMs(milliseconds: number): void {
    playheadMs.value = milliseconds;
  }

  /* ── scope (L07/X10) ───────────────────────────────────────────────── */
  const videoId = ref("");
  let generation = 0;
  let layoutToken = 0;
  let saveTimer: ReturnType<typeof setTimeout> | null = null;

  function isCurrent(token: number, forVideoId: string): boolean {
    return token === generation && videoId.value === forVideoId;
  }

  /* ── subtitle payload (X25: shallow + immutable replacement) ───────── */
  const segments: ShallowRef<readonly SubtitleSegmentInfo[]> = shallowRef([]);
  const translationCues: ShallowRef<readonly TranslationCueInfo[]> = shallowRef([]);
  const settings: Ref<VideoSettingsInfo> = ref(emptySettings());
  /** X12/E07: the only revision an edit may be based on. */
  const baseRevision = ref(0);
  const durationMs = ref(0);
  const language: Ref<LanguageSelectionInfo | null> = ref(null);
  /** Background jobs (the translation fill among them) need the media file. */
  const hasMedia = ref(false);
  /** 中文影片只有繁體中文一種字幕，畫面上不出現「原文」與「雙語」。 */
  const chineseOnly = ref(false);

  const segmentById: ComputedRef<Map<string, SubtitleSegmentInfo>> = computed(() => {
    const map = new Map<string, SubtitleSegmentInfo>();
    for (const segment of segments.value) map.set(segment.id, segment);
    return map;
  });

  const sourceTextById: ComputedRef<Map<string, string>> = computed(() => {
    const map = new Map<string, string>();
    for (const segment of segments.value) map.set(segment.id, segment.sourceText);
    return map;
  });

  /** The segments a viewer still sees as「（尚未翻譯）」. */
  const missingTranslations: ComputedRef<SubtitleSegmentInfo[]> = computed(() =>
    missingTranslationSegments(segments.value, translationCues.value));
  const missingTranslationCount: ComputedRef<number> = computed(() => missingTranslations.value.length);

  /** Wire-shaped views for the classic engine (rebuilt only on replacement). */
  // A projection belongs only to the exact immutable arrays it came with.
  // Any edit or track replacement immediately invalidates it.
  type CaptionTracks = {
    segments: readonly SubtitleSegmentInfo[];
    translationCues: readonly TranslationCueInfo[];
    captionTimeline?: VideoDetailInfo["captionTimeline"];
  };
  const projection = shallowRef<CaptionTracks | null>(null);
  function loadCaptionTracks(detail: CaptionTracks): void {
    segments.value = detail.segments ?? [];
    translationCues.value = detail.translationCues ?? [];
    projection.value = detail.captionTimeline ? {
      segments: detail.segments, translationCues: detail.translationCues, captionTimeline: detail.captionTimeline,
    } : null;
  }

  const timeline = computed(() => projection.value?.segments === segments.value
    && projection.value.translationCues === translationCues.value ? projection.value.captionTimeline : undefined);
  // 中文影片沒有另外的譯文時，伺服器會把逐字稿切成短句給 iPhone 用。
  // 播放器自己分頁不會把詞拆開，所以仍用整句。
  const pagedForApp = computed(() => chineseOnly.value && translationCues.value.length === 0 && timeline.value?.repaired === false);
  const engineSegments = computed(() => (pagedForApp.value ? segments.value : timeline.value?.segments ?? segments.value).map(engineSegment));
  const engineCues = computed(() => (timeline.value?.translationCues ?? translationCues.value).map(engineCue));

  // Editor controls use the same clock as the player. Keep all mutations
  // and draft fields on the original arrays, including after a projection expires.
  const repairedTimeline = computed(() => timeline.value?.repaired === false ? undefined : timeline.value);
  const playbackIndex = computed(() => {
    const track = repairedTimeline.value;
    if (!track) return null;
    const segmentById = new Map(track.segments.map((row) => [row.id, row]));
    const playbackByOriginalId = new Map((track.seekCues ?? track.translationCues).map((cue) => [cue.id, cue]));
    // Both timeline joins preserve order and keep the first cue's id.
    // Bind absorbed rows to that cue only until the next retained id,
    // since independent cues can share the very same source.
    let retained: TranslationCueInfo | undefined;
    for (const original of translationCues.value) {
      const exact = playbackByOriginalId.get(original.id);
      if (exact) {
        retained = exact;
      } else if (original.sourceSegmentIds.length === 1 && retained?.sourceSegmentIds.includes(original.sourceSegmentIds[0])) {
        playbackByOriginalId.set(original.id, retained);
      } else {
        retained = undefined;
      }
    }
    return { segmentById, playbackByOriginalId };
  });

  /** The segment as the player times it. */
  function playbackSegment(segment: SubtitleSegmentInfo): SubtitleSegmentInfo {
    return playbackIndex.value?.segmentById.get(segment.id) ?? segment;
  }

  function playbackStart(segment: SubtitleSegmentInfo): number {
    return playbackSegment(segment).startMs;
  }

  function playbackCue(cue: TranslationCueInfo): TranslationCueInfo {
    return playbackIndex.value?.playbackByOriginalId.get(cue.id) ?? cue;
  }

  /* ── style schema (X19: server-owned) ──────────────────────────────── */
  const styleSchemaSource: Ref<CaptionsStyleSchemaSource | null> = ref(null);
  let schemaLoaded = false;

  async function ensureStyleSchema(): Promise<void> {
    // The style normalisers/mode helpers come from the classic engine; make
    // sure it is installed before any form reads them (X30).
    await loadCaptionsApi();
    if (schemaLoaded) return;
    const config = await api().getWorkspaceConfig();
    if (config.captionStyle) styleSchemaSource.value = config.captionStyle;
    schemaLoaded = true;
  }

  /* ── layout state (app.ts:1053-1231) ───────────────────────────────── */
  const activeLayout: Ref<CaptionsLayoutItem | null> = ref(null);
  const layoutHistory: ShallowRef<readonly CaptionsLayoutItem[]> = shallowRef([]);
  const layoutContentHash = ref("");
  const layoutBaseRevision = ref<number | null>(null);
  const layoutActiveRevision = ref<unknown>(null);

  interface LayoutPreviewState {
    /** The preview response verbatim — replayed by apply (C09, app.ts:2205). */
    raw: unknown;
    view: SubtitleLayoutPayloadInfo;
  }

  const layoutPreview: Ref<LayoutPreviewState | null> = ref(null);
  /**
   * The preview payload verbatim for the apply replay (app.ts:2205). It lives
   * outside reactive state so the object identity survives untouched — apply
   * must send exactly what preview returned, proxy-free.
   */
  let layoutPreviewRaw: unknown = null;

  /** app.ts:1138-1148 `currentSubtitleLayoutRevision` + `subtitleLayoutBaseBody`. */
  function layoutRequestBodyBase(): { baseSubtitleRevision: number; contentHash?: string } {
    const base = baseRevision.value ?? layoutBaseRevision.value ?? 0;
    return layoutContentHash.value ? { baseSubtitleRevision: base, contentHash: layoutContentHash.value } : { baseSubtitleRevision: base };
  }

  /** app.ts:1150-1158 `subtitleLayoutIsCurrent` (過期 revision/hash 淘汰). */
  function layoutIsCurrent(layout: CaptionsLayoutItem | null | undefined): boolean {
    if (!layout) return false;
    const revision = Number(layout.base_subtitle_revision);
    if (Number.isFinite(revision) && layoutBaseRevision.value != null
      && revision !== Number(layoutBaseRevision.value)) return false;
    if (layout.content_hash && layoutContentHash.value
      && layout.content_hash !== layoutContentHash.value) return false;
    return true;
  }

  /** C09: a preview dies with its source/subtitles — never reused across them. */
  function clearLayoutPreview(): void {
    layoutPreview.value = null;
    layoutPreviewRaw = null;
  }

  /** app.ts:1065-1073 `clearSubtitleLayoutState` (video switch). */
  function clearLayoutState(): void {
    activeLayout.value = null;
    layoutHistory.value = [];
    layoutContentHash.value = "";
    layoutBaseRevision.value = null;
    layoutActiveRevision.value = null;
    clearLayoutPreview();
  }

  async function loadLayouts(): Promise<void> {
    const forVideoId = videoId.value;
    if (!forVideoId) return;
    const token = ++layoutToken;
    const gen = generation;
    try {
      const result = await api().getSubtitleLayouts(forVideoId);
      if (token !== layoutToken || gen !== generation || videoId.value !== forVideoId) return;
      applyLayoutCollection(result.collection, result.active);
    } catch (cause) {
      if (token !== layoutToken || gen !== generation || videoId.value !== forVideoId) return;
      // Layout support is additive (app.ts:1210-1224): a legacy server without
      // the endpoint must not make the player unusable.
      clearLayoutState();
      layoutBaseRevision.value = baseRevision.value ?? 0;
      if (isApiError(cause) && !(cause.kind === "http" && cause.status === 404)) {
        notify("error", `字幕排版載入失敗：${isApiError(cause) ? cause.message : String(cause)}`);
      }
    }
  }

  /** app.ts:1198-1208 — collection + active normalised into one state write. */
  function applyLayoutCollection(
    collection: SubtitleLayoutNormalisedInfo,
    active: SubtitleLayoutNormalisedInfo,
  ): void {
    layoutBaseRevision.value = collection.currentRevision ?? active.currentRevision ?? baseRevision.value ?? 0;
    layoutContentHash.value = collection.contentHash || active.contentHash || "";
    layoutHistory.value = collection.layouts || [];
    const candidate = active.active || collection.active;
    activeLayout.value = layoutIsCurrent(candidate) ? candidate : null;
    layoutActiveRevision.value = activeLayout.value ? activeLayout.value.layout_revision : null;
  }

  /** app.ts:1226-1231 `refreshSubtitleLayoutsAfterMutation` (post apply/restore). */
  async function refreshLayoutsAfterMutation(forVideoId: string): Promise<void> {
    if (videoId.value !== forVideoId) return;
    layoutToken += 1;
    clearLayoutState();
    await loadLayouts();
  }

  /* ── layout preview / apply / restore (app.ts:2152-2263, C09) ──────── */

  interface LayoutFormInput {
    policy: SubtitleLayoutDraftBody["policy"];
    languageMode: string;
  }

  function layoutDraftBody(form: LayoutFormInput): SubtitleLayoutDraftBody {
    return { policy: form.policy, languageMode: form.languageMode, ...layoutRequestBodyBase() };
  }

  async function previewLayout(form: LayoutFormInput): Promise<SubtitleLayoutNormalisedInfo> {
    const forVideoId = videoId.value;
    const token = generation;
    const result = await api().previewSubtitleLayout(forVideoId, layoutDraftBody(form));
    if (!isCurrent(token, forVideoId)) return normaliseSubtitleLayoutPayload(result.raw);
    const normalised = normaliseSubtitleLayoutPayload(result.raw);
    layoutPreviewRaw = result.raw;
    layoutPreview.value = { raw: result.raw, view: result.layout };
    if (normalised.contentHash) layoutContentHash.value = normalised.contentHash;
    if (normalised.currentRevision != null) layoutBaseRevision.value = normalised.currentRevision;
    return normalised;
  }

  /** app.ts:2196-2221 — apply is the ONLY writing path (C09). */
  async function applyLayout(form: LayoutFormInput): Promise<SubtitleLayoutNormalisedInfo> {
    const forVideoId = videoId.value;
    const token = generation;
    const preview = layoutPreview.value;
    const meta = preview ? normaliseSubtitleLayoutPayload(preview.raw) : null;
    const body: SubtitleLayoutApplyBody = {
      ...layoutDraftBody(form),
      ...(meta && meta.currentRevision != null ? { baseSubtitleRevision: meta.currentRevision } : {}),
      ...(meta && meta.contentHash ? { contentHash: meta.contentHash } : {}),
      layout: layoutPreviewRaw,
    };
    const result = await api().applySubtitleLayout(forVideoId, body);
    if (!isCurrent(token, forVideoId)) return normaliseSubtitleLayoutPayload(result.raw);
    await refreshLayoutsAfterMutation(forVideoId);
    return normaliseSubtitleLayoutPayload(result.raw);
  }

  /** app.ts:2232-2255 `restoreSubtitleLayout` — a new version, never in-place. */
  async function restoreLayout(layout: CaptionsLayoutItem | null): Promise<SubtitleLayoutNormalisedInfo | null> {
    if (!layout) return null;
    const forVideoId = videoId.value;
    const token = generation;
    const body: SubtitleLayoutRestoreBody = {
      ...layoutRequestBodyBase(),
      layoutId: layout.id ?? null,
      layoutRevision: layout.layout_revision,
    };
    const result = await api().restoreSubtitleLayout(forVideoId, body);
    if (!isCurrent(token, forVideoId)) return normaliseSubtitleLayoutPayload(result.raw);
    await refreshLayoutsAfterMutation(forVideoId);
    return normaliseSubtitleLayoutPayload(result.raw);
  }

  /** app.ts:2223-2230 `previousSubtitleLayout` (the newest current one below active). */
  function previousLayout(): CaptionsLayoutItem | null {
    const activeRevision = Number(activeLayout.value?.layout_revision);
    const candidates = layoutHistory.value
      .filter((item) => item && layoutIsCurrent(item)
        && Number.isFinite(Number(item.layout_revision))
        && (!Number.isFinite(activeRevision) || Number(item.layout_revision) < activeRevision))
      .sort((left, right) => Number(right.layout_revision) - Number(left.layout_revision));
    return candidates[0] ?? null;
  }

  /* ── settings (app.ts:3333-3382, C01/C07/X21) ──────────────────────── */

  const presentationNote = ref("");

  function engineSettings(): CaptionsSettings {
    return settingsForEngine(settings.value);
  }

  function selection(): "none" | "translated" | "bilingual" {
    const mode = captionsApi().playbackMode(engineSettings(), activeLayout.value);
    return chineseOnly.value && mode === "bilingual" ? "translated" : mode;
  }

  /** app.ts:1105-1107 — export/output default; playback prefs never win (C11). */
  function exportLanguageDefault(): "original" | "translated" | "bilingual" {
    if (chineseOnly.value) return "translated";
    try {
      return captionsApi().layoutLanguage(activeLayout.value) ?? "bilingual";
    } catch {
      return "bilingual";
    }
  }

  /** Engine data provider (app.ts:3293-3300) rebuilt from store state. */
  function captionData(): CaptionsData | null {
    if (!videoId.value) return null;
    let mode: "none" | "translated" | "bilingual" | "original";
    try {
      mode = selection();
    } catch {
      mode = "bilingual";
    }
    return {
      id: videoId.value,
      revision: baseRevision.value || 0,
      duration_ms: durationMs.value,
      settings: engineSettings(),
      mode,
      segments: engineSegments.value,
      translation_cues: engineCues.value,
      layout: activeLayout.value,
    };
  }

  /** app.ts:3363-3381 `saveSettings` — snapshot + 350 ms debounce. */
  function scheduleSettingsSave(): void {
    const forVideoId = videoId.value;
    const snapshot: VideoSettingsInfo = {
      values: { ...settings.value.values },
      captionFormat: settings.value.captionFormat || "vtt",
      captionMode: settings.value.captionMode,
      captionLanguageOverride: settings.value.captionLanguageOverride,
      glossary: settings.value.glossary.map((term) => ({ ...term })),
    };
    if (saveTimer !== null) clearTimeout(saveTimer);
    saveTimer = setTimeout(() => {
      saveTimer = null;
      void persistSettings(forVideoId, snapshot);
    }, 350);
  }

  async function persistSettings(forVideoId: string, snapshot: VideoSettingsInfo): Promise<void> {
    try {
      await api().updateVideo(forVideoId, { settings: snapshot });
    } catch (cause) {
      if (videoId.value === forVideoId) notify("error", isApiError(cause) ? cause.message : String(cause));
    }
  }

  /** Test seam / shutdown: run the debounced settings save immediately. */
  async function flushSettingsSave(): Promise<void> {
    if (saveTimer === null) return;
    clearTimeout(saveTimer);
    saveTimer = null;
    await persistSettings(videoId.value, settings.value);
  }

  /** app.ts:3333-3341 `settingsFromForm` + `applySettings` value merge. */
  function applyStyleValues(values: CaptionsValues): void {
    settings.value = {
      ...settings.value,
      values: { ...settings.value.values, ...values },
      captionFormat: settings.value.captionFormat || "vtt",
      captionMode: selection(),
    };
    scheduleSettingsSave();
  }

  /** app.ts:1117-1124 `selectPlayerCaptionMode` (X21: presentation only). */
  function selectCaptionMode(mode: "none" | "translated" | "bilingual"): void {
    settings.value = {
      ...settings.value,
      captionMode: mode,
      captionLanguageOverride: captionsApi().canonicalLanguage(mode),
    };
    scheduleSettingsSave();
  }

  /** app.ts:6132-6141 `#captionFormatButton` — toggles display, never downloads. */
  function toggleCaptionFormat(): void {
    const next = settings.value.captionFormat === "ass" ? "vtt" : "ass";
    settings.value = { ...settings.value, captionFormat: next };
    scheduleSettingsSave();
  }

  /** app.ts:3356-3361 `resetCaptionStyle` — schema defaults only (C07). */
  async function resetCaptionStyle(): Promise<void> {
    const forVideoId = videoId.value;
    if (!forVideoId) return;
    await ensureStyleSchema();
    const defaults = schemaDefaults(captionsApi().styleSchema(styleSchemaSource.value ?? undefined));
    settings.value = {
      ...settings.value,
      values: { ...settings.value.values, ...defaults },
    };
    await persistSettings(forVideoId, settings.value);
    notify("success", "字幕樣式已重設為預設值，字幕文字未變更");
  }

  /* ── subtitle mutations (app.ts:2879-3095, :4598-4638) ─────────────── */

  /** app.ts:1042-1052 `setTranslationCues`. */
  function setTranslationCues(result: TranslationCueResultInfo): void {
    loadCaptionTracks({
      segments: result.segments ?? segments.value,
      translationCues: result.translationCues ?? [],
      captionTimeline: result.captionTimeline,
    });
    if (typeof result.revision === "number") baseRevision.value = result.revision;
    clearLayoutPreview();
  }

  /** app.ts:4612-4628 — batch/cue result write-back (revision becomes the base). */
  function applyBatchResult(result: SubtitleBatchResultInfo): void {
    loadCaptionTracks({
      segments: result.segments,
      translationCues: result.translationCues ?? translationCues.value,
      captionTimeline: result.captionTimeline,
    });
    baseRevision.value = result.revision;
    clearLayoutPreview();
  }

  /**
   * app.ts:4598-4638 `applyCueOperations` / :4564-4596 `applyBatchEdit`.
   * The caller keeps its draft; a 409 surfaces with the remote revision and
   * nothing here clears user input (X12/E02).
   */
  async function putSubtitles(operations: readonly SubtitleOperation[]): Promise<SubtitleBatchResultInfo> {
    const forVideoId = videoId.value;
    const token = generation;
    const base = baseRevision.value ?? 0;
    const result = await api().putSubtitles(forVideoId, { operations, baseRevision: base });
    if (!isCurrent(token, forVideoId)) return result;
    if (result.applied) applyBatchResult(result);
    return result;
  }

  async function previewSubtitles(operations: readonly SubtitleOperation[]): Promise<SubtitleBatchPreviewInfo> {
    const forVideoId = videoId.value;
    return api().previewSubtitles(forVideoId, { operations, baseRevision: baseRevision.value ?? 0 });
  }

  /** app.ts:3185-3235 — inline segment save; scope-checked write-back (E01). */
  async function saveSegment(
    segmentId: string,
    input: { sourceText: string; translatedText?: string },
  ): Promise<{ translationCleared: boolean }> {
    const forVideoId = videoId.value;
    const token = generation;
    const previous = segmentById.value.get(segmentId) ?? null;
    const hadTranslation = Boolean(previous?.translatedText)
      || translationCues.value.some((cue) => cue.sourceSegmentIds.some((id) => id === segmentId));
    const result = await api().saveTranscriptSegment(forVideoId, segmentId, input);
    if (!isCurrent(token, forVideoId)) return { translationCleared: false };
    loadCaptionTracks({
      segments: result.segments ?? segments.value.map((item) => item.id === segmentId ? result.segment : item),
      translationCues: result.translationCues ?? translationCues.value,
      captionTimeline: result.captionTimeline,
    });
    if (typeof result.revision === "number") baseRevision.value = result.revision;
    clearLayoutPreview();
    return { translationCleared: hadTranslation && !result.segment.translatedText };
  }

  /** app.ts:2879-2889 `subtitleCueMutation` for translation cues. */
  async function mergeTranslationCues(cueIds: readonly string[]): Promise<void> {
    const forVideoId = videoId.value;
    const token = generation;
    const result = await api().mergeTranslationCues(forVideoId, cueIds);
    if (!isCurrent(token, forVideoId)) return;
    setTranslationCues(result);
  }

  async function updateTranslationCue(
    cueId: string,
    input: { startMs: number; endMs: number; text: string },
  ): Promise<void> {
    const forVideoId = videoId.value;
    const token = generation;
    const result = await api().updateTranslationCue(forVideoId, cueId, input);
    if (!isCurrent(token, forVideoId)) return;
    setTranslationCues(result);
  }

  async function splitTranslationCue(
    cueId: string,
    input: { firstText: string; secondText: string; splitAtMs: number },
  ): Promise<void> {
    const forVideoId = videoId.value;
    const token = generation;
    const result = await api().splitTranslationCue(forVideoId, cueId, input);
    if (!isCurrent(token, forVideoId)) return;
    setTranslationCues(result);
  }

  /** app.ts:2838-2855 `importTranscript` (C10: errors never break subtitles). */
  async function importTranscript(text: string, format: string): Promise<number> {
    const forVideoId = videoId.value;
    const result = await api().importTranscript(forVideoId, { text, format });
    markAutoSplitPreference(localStore(), forVideoId, false);
    return result.count;
  }

  /* ── revisions + comparison (app.ts:4761-4834, E04/E07) ─────────────── */
  const revisions: Ref<SubtitleRevisionInfo[]> = ref([]);
  const revisionsCurrent = ref<number | null>(null);

  /**
   * E07: comparison data is strictly read-only — it never enters
   * `baseRevision` and can never be saved over (X12).
   */
  const comparison: Ref<{ base: SubtitleRevisionDetailInfo | null; remote: SubtitleRevisionDetailInfo | null } | null> = ref(null);

  async function loadRevisions(): Promise<void> {
    const forVideoId = videoId.value;
    const token = generation;
    const result = await api().listSubtitleRevisions(forVideoId);
    if (!isCurrent(token, forVideoId)) return;
    revisions.value = result.revisions;
    revisionsCurrent.value = result.currentRevision;
  }

  /** app.ts:4812-4834 `viewRevision` — read-only content for 对照 (E07). */
  async function loadRevisionDetail(revisionId: string): Promise<SubtitleRevisionDetailInfo | null> {
    const forVideoId = videoId.value;
    return api().getSubtitleRevision(forVideoId, revisionId);
  }

  /** 409「比較」: the draft's base revision vs the server's current one. */
  async function loadComparison(): Promise<void> {
    const forVideoId = videoId.value;
    const token = generation;
    const list = await api().listSubtitleRevisions(forVideoId);
    const baseNumber = baseRevision.value ?? 0;
    const baseRow = list.revisions.find((item) => item.revision === baseNumber) ?? null;
    const currentRow = list.revisions.find((item) => item.revision === list.currentRevision) ?? null;
    const [base, remote] = await Promise.all([
      baseRow ? api().getSubtitleRevision(forVideoId, baseRow.id) : Promise.resolve(null),
      currentRow ? api().getSubtitleRevision(forVideoId, currentRow.id) : Promise.resolve(null),
    ]);
    if (!isCurrent(token, forVideoId)) return;
    comparison.value = { base, remote };
  }

  function clearComparison(): void {
    comparison.value = null;
  }

  /* ── auto-split (app.ts:4640-4760 + `vidora:auto-split:<videoId>`) ──── */

  /** The video's stored-cue budget; the server cuts split_long to the same one. */
  function splitBudget(): SubtitleSplitBudget {
    return subtitleSplitBudget(settings.value.values);
  }

  async function runSplitLong(confirmSplit: (message: string) => boolean | Promise<boolean>): Promise<void> {
    const forVideoId = videoId.value;
    const token = generation;
    const revision = baseRevision.value ?? 0;
    const budget = splitBudget();
    const operations: SubtitleOperation[] = [splitLongOperation()];
    const preview = await api().previewSubtitles(forVideoId, { operations, baseRevision: revision });
    if (!isCurrent(token, forVideoId)) return;
    if (preview.conflict) {
      notify("error", `字幕已被其他分頁更新（目前 r${preview.revision ?? 0}），請重新載入後再試`);
      return;
    }
    const change = preview.changes.find((item) => item.type === "split_long");
    if (!change || !change.pieces) {
      markAutoSplitPreference(localStore(), forVideoId, true, budget);
      notify("success", "目前字幕都已是短句");
      return;
    }
    const message = `要把 ${change.before ?? 0} 段字幕切成 ${change.after ?? 0} 段短句嗎？\n會保留舊版本，可從「版本」對照或回復。`;
    if (!await confirmSplit(message)) return;
    if (!isCurrent(token, forVideoId) || (baseRevision.value ?? 0) !== revision) return;
    const result = await api().putSubtitles(forVideoId, { operations, baseRevision: revision });
    if (!isCurrent(token, forVideoId)) return;
    if (result.applied) {
      applyBatchResult(result);
      markAutoSplitPreference(localStore(), forVideoId, true, budget);
    }
  }

  /**
   * app.ts:4730-4760 `autoSplitExistingSubtitles`: a background convenience
   * that must never block opening a video, never re-run per video (preference
   * key), and never fire while a subtitle job is running.
   */
  async function autoSplitExistingSubtitles(): Promise<void> {
    const forVideoId = videoId.value;
    if (!forVideoId) return;
    const budget = splitBudget();
    if (repairedTimeline.value || autoSplitPreference(localStore(), forVideoId, budget)) return;
    if (!hasLongSubtitleCue(segments.value, budget)) return;
    const token = generation;
    try {
      const job = await api().getVideoJob(forVideoId);
      if (!isCurrent(token, forVideoId)) return;
      if (job && ["queued", "running"].includes(job.status)) return;
      const operations: SubtitleOperation[] = [splitLongOperation()];
      const preview = await api().previewSubtitles(forVideoId, { operations, baseRevision: baseRevision.value ?? 0 });
      if (!isCurrent(token, forVideoId)) return;
      if (preview.conflict) return;
      const change = preview.changes.find((item) => item.type === "split_long");
      if (!change || !change.pieces) {
        markAutoSplitPreference(localStore(), forVideoId, true, budget);
        return;
      }
      const activeJob = await api().getVideoJob(forVideoId);
      if (!isCurrent(token, forVideoId)) return;
      if (activeJob && ["queued", "running"].includes(activeJob.status)) return;
      const result = await api().putSubtitles(forVideoId, { operations, baseRevision: baseRevision.value ?? 0 });
      if (!isCurrent(token, forVideoId)) return;
      if (result.applied) {
        applyBatchResult(result);
        markAutoSplitPreference(localStore(), forVideoId, true, budget);
      }
    } catch {
      // A background convenience must never prevent a video from opening.
    }
  }

  /* ── missing translations: background fill (`vidora:auto-translate:<id>`) ── */

  /**
   * Queues a `translate` job with `scope: "missing"`, which only translates
   * the segments without a translation and keeps every existing one. It needs
   * missing segments, a media file, a chat AI and no queued/running job.
   *
   * The automatic call (opening a video, after an import) is a silent
   * background convenience: it also stays away from a video whose latest job
   * was cancelled, and tries each subtitle revision once — the marker is
   * written before the job starts. A manual call (the editor's 補翻缺漏
   * button) skips both checks and throws its failure for the caller to show.
   * Resolves true when a job was queued.
   */
  async function autoFillMissingTranslations(options: { manual?: boolean } = {}): Promise<boolean> {
    const manual = options.manual === true;
    const forVideoId = videoId.value;
    const count = missingTranslationCount.value;
    if (!forVideoId || !count || !hasMedia.value || !useSessionStore().capabilities?.aiAvailable) return false;
    const revision = baseRevision.value;
    if (!manual && autoTranslateAttempted(localStore(), forVideoId, revision)) return false;
    const token = generation;
    try {
      const job = await api().getVideoJob(forVideoId);
      if (!isCurrent(token, forVideoId)) return false;
      if (job && (job.status === "queued" || job.status === "running")) {
        if (manual) throw new Error("影片正在背景處理，請完成後再補翻缺漏。");
        return false;
      }
      if (!manual && job?.status === "cancelled") return false;
      if (!manual) markAutoTranslateAttempt(localStore(), forVideoId, revision);
      await api().startVideoJob(forVideoId, "translate", { scope: "missing" }, "");
      if (!manual && isCurrent(token, forVideoId)) {
        const message = `偵測到 ${count} 段字幕尚未翻譯，已在背景自動補翻。`;
        // The workspace wires no captions notifier, so the shared toast says it.
        if (notifier) notify("success", message);
        else useToast().show("success", message);
      }
      return true;
    } catch (cause) {
      if (manual) throw cause;
      // A background convenience must never disturb the editor.
      return false;
    }
  }

  /** Opening a video: the automatic cut runs first, then the fill reads its result. */
  async function runAutomaticSubtitleWork(): Promise<void> {
    const forVideoId = videoId.value;
    const token = generation;
    const configuration = useSessionStore().whenCapabilitiesReady();
    await autoSplitExistingSubtitles();
    await configuration;
    if (!isCurrent(token, forVideoId)) return;
    await autoFillMissingTranslations();
  }

  /* ── reload after 409「讀取遠端」/ app.ts:2264-2280 reloadSubtitles ───── */

  async function reloadSubtitles(): Promise<void> {
    const forVideoId = videoId.value;
    const token = generation;
    const detail = await api().getVideo(forVideoId);
    if (!isCurrent(token, forVideoId)) return;
    loadCaptionTracks(detail);
    settings.value = detail.settings ?? emptySettings();
    baseRevision.value = detail.currentSubtitleRevision ?? 0;
    language.value = detail.language ?? null;
    hasMedia.value = detail.hasMedia === true;
    chineseOnly.value = detail.chineseOnly === true;
    clearLayoutPreview();
  }

  /** app.ts:3420-3428 `startVideoJob` — queue one background job. */
  async function startVideoJob(
    kind: string,
    body: Record<string, unknown>,
    query: string,
  ): Promise<JobDetailInfo | null> {
    const forVideoId = videoId.value;
    return api().startVideoJob(forVideoId, kind, body, query);
  }

  /**
   * app.ts:5670-5683 `startVideoProcessing` — POST /process with the validated
   * `{ language_selection }`; the full 轉錄／翻譯／摘要／小節 pipeline.
   */
  async function startVideoProcessing(
    selection: { mode: string; ids: readonly string[] },
    reviewRounds?: number,
    correctionPasses?: number,
  ): Promise<JobDetailInfo | null> {
    const forVideoId = videoId.value;
    return api().startVideoProcessing(forVideoId, {
      languageSelection: selection,
      ...(reviewRounds !== undefined ? { reviewRounds } : {}),
      ...(correctionPasses !== undefined ? { correctionPasses } : {}),
    });
  }

  /* ── glossary / lexicons / language (app.ts:3383-3419, :5033-5282) ─── */

  /** app.ts:3400-3418 `updateGlossary` — one PUT of the whole settings block. */
  async function updateGlossary(terms: readonly GlossaryTermInfo[]): Promise<void> {
    const forVideoId = videoId.value;
    const token = generation;
    const snapshot: VideoSettingsInfo = { ...settings.value, glossary: [...terms] };
    const detail = await api().updateVideo(forVideoId, { settings: snapshot });
    if (!isCurrent(token, forVideoId)) return;
    settings.value = detail.settings;
  }

  const lexicon: Ref<LexiconInfo> = ref({ entries: [], revision: 0, limit: 0, maxSourceLength: 0 });
  const lexiconDraft: Ref<LexiconEntryInfo[]> = ref([]);
  const lexiconDirty = ref(false);

  async function loadLexicon(): Promise<void> {
    lexicon.value = await api().getLexicon();
    lexiconDraft.value = lexicon.value.entries.map((entry) => ({ ...entry }));
    lexiconDirty.value = false;
  }

  /** E08/E10: the lexicon keeps its own base revision and draft on 409. */
  async function saveLexicon(): Promise<void> {
    const saved = await api().saveLexicon({ entries: lexiconDraft.value, revision: lexicon.value.revision ?? 0 });
    lexicon.value = saved;
    lexiconDraft.value = saved.entries.map((entry) => ({ ...entry }));
    lexiconDirty.value = false;
  }

  const correctionLexicon: Ref<CorrectionLexiconInfo> = ref({ entries: [], revision: 0, limit: 0, maxFieldLength: 0 });
  const correctionDraft: Ref<LexiconEntryInfo[]> = ref([]);
  const correctionDirty = ref(false);

  async function loadCorrectionLexicon(): Promise<void> {
    correctionLexicon.value = await api().getCorrectionLexicon();
    correctionDraft.value = correctionLexicon.value.entries.map((entry) => ({ ...entry }));
    correctionDirty.value = false;
  }

  async function saveCorrectionLexicon(): Promise<void> {
    const saved = await api().saveCorrectionLexicon({
      entries: correctionDraft.value,
      revision: correctionLexicon.value.revision ?? 0,
    });
    correctionLexicon.value = saved;
    correctionDraft.value = saved.entries.map((entry) => ({ ...entry }));
    correctionDirty.value = false;
  }

  /** app.ts:5244-5255 `discardCorrectionDraft` — only on explicit discard. */
  async function discardCorrectionDraft(): Promise<void> {
    await loadCorrectionLexicon();
  }

  /** app.ts:5033-5039 `openLexicon` — read-only remote peek for 比較 (E10). */
  async function peekLexicon(): Promise<LexiconInfo> {
    return api().getLexicon();
  }

  async function peekCorrectionLexicon(): Promise<CorrectionLexiconInfo> {
    return api().getCorrectionLexicon();
  }

  /** E10 讀取遠端: refresh the base/remote copy only — drafts survive (X12). */
  async function refreshLexiconBase(): Promise<void> {
    lexicon.value = await api().getLexicon();
  }

  async function refreshCorrectionBase(): Promise<void> {
    correctionLexicon.value = await api().getCorrectionLexicon();
  }

  /* ── language catalogue (app.ts:6817, :4835-4866) ───────────────────── */

  const languages: Ref<LanguageInfo[]> = ref([]);
  const languageMaxCandidates = ref(4);

  async function loadLanguages(): Promise<LanguageInfo[]> {
    try {
      const catalogue = await api().getLanguages();
      languages.value = catalogue.languages;
      languageMaxCandidates.value = catalogue.maxCandidates || 4;
    } catch {
      // The built-in short list keeps the pickers usable (app.ts:6818-6821).
    }
    return languages.value;
  }

  /** app.ts:5001-5021 `saveLanguageSelection` (PUT /api/videos/{id}/language). */
  async function saveLanguageSelection(mode: string, ids: readonly string[]): Promise<void> {
    const forVideoId = videoId.value;
    const token = generation;
    const saved = await api().updateVideoLanguage(forVideoId, { mode, ids });
    if (!isCurrent(token, forVideoId)) return;
    language.value = saved;
  }

  /* ── attach / detach (openVideo state reset, app.ts:2032-2045) ──────── */

  function attach(detail: VideoDetailInfo | null): void {
    generation += 1;
    layoutToken += 1;
    clearLayoutState();
    revisions.value = [];
    revisionsCurrent.value = null;
    comparison.value = null;
    playheadMs.value = 0;
    if (!detail) {
      videoId.value = "";
      segments.value = [];
      translationCues.value = [];
      projection.value = null;
      settings.value = emptySettings();
      baseRevision.value = 0;
      durationMs.value = 0;
      language.value = null;
      hasMedia.value = false;
      chineseOnly.value = false;
      return;
    }
    videoId.value = detail.id;
    loadCaptionTracks(detail);
    settings.value = detail.settings ?? emptySettings();
    baseRevision.value = detail.currentSubtitleRevision ?? 0;
    durationMs.value = detail.durationMs ?? 0;
    language.value = detail.language ?? null;
    hasMedia.value = detail.hasMedia === true;
    chineseOnly.value = detail.chineseOnly === true;
    // Optional detail loads beside the player (app.ts:2146, :2149).
    void loadLayouts();
    void runAutomaticSubtitleWork();
  }

  function detach(): void {
    attach(null);
  }

  return {
    // seams
    setClient,
    setNotifier,
    setSeekHandler,
    requestSeek,
    setClipHandler,
    requestClip,
    playheadMs,
    setPlayheadMs,
    playbackSegment,
    playbackStart,
    playbackCue,
    // scope
    videoId,
    // subtitle payload
    segments,
    translationCues,
    settings,
    baseRevision,
    durationMs,
    language,
    hasMedia,
    chineseOnly,
    segmentById,
    sourceTextById,
    captionData,
    // schema
    styleSchemaSource,
    ensureStyleSchema,
    // layout
    activeLayout,
    layoutHistory,
    layoutContentHash,
    layoutBaseRevision,
    layoutActiveRevision,
    layoutPreview,
    layoutIsCurrent,
    clearLayoutPreview,
    loadLayouts,
    previewLayout,
    applyLayout,
    restoreLayout,
    previousLayout,
    layoutRequestBodyBase,
    // settings
    presentationNote,
    engineSettings,
    selection,
    exportLanguageDefault,
    applyStyleValues,
    selectCaptionMode,
    toggleCaptionFormat,
    resetCaptionStyle,
    scheduleSettingsSave,
    flushSettingsSave,
    // mutations
    setTranslationCues,
    applyBatchResult,
    putSubtitles,
    previewSubtitles,
    saveSegment,
    mergeTranslationCues,
    updateTranslationCue,
    splitTranslationCue,
    importTranscript,
    runSplitLong,
    autoSplitExistingSubtitles,
    missingTranslationCount,
    autoFillMissingTranslations,
    reloadSubtitles,
    startVideoJob,
    startVideoProcessing,
    // revisions
    revisions,
    revisionsCurrent,
    comparison,
    loadRevisions,
    loadRevisionDetail,
    loadComparison,
    clearComparison,
    // glossary / lexicons / language
    updateGlossary,
    lexicon,
    lexiconDraft,
    lexiconDirty,
    loadLexicon,
    saveLexicon,
    correctionLexicon,
    correctionDraft,
    correctionDirty,
    loadCorrectionLexicon,
    saveCorrectionLexicon,
    discardCorrectionDraft,
    peekLexicon,
    peekCorrectionLexicon,
    refreshLexiconBase,
    refreshCorrectionBase,
    languages,
    languageMaxCandidates,
    loadLanguages,
    saveLanguageSelection,
    // lifecycle
    attach,
    detach,
  };
});
