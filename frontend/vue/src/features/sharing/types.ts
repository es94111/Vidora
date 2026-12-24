/**
 * Owner-side share management DTOs (W11 owner half; legacy contract is
 * frontend/src/share-manager.ts:23-186 — the `fetch` calls there are the API
 * contract and these shapes mirror them field for field).
 *
 * Ownership note: `api/types.ts` belongs to a parallel workstream, so the
 * sharing DTOs + decoders live here (task file-ownership map) and
 * `api/clients/sharing.ts` imports them. Every decoder takes `unknown` and
 * narrows through core/validate checks — never `as T` (計畫 5.3).
 *
 * X16: these types may describe `share.path` (which embeds the viewer share
 * token) and password fields in *request payloads* only. Nothing here persists
 * them; passwords never appear in decoded data and no value is ever logged.
 */
import { decodeAudioBackground, type AudioBackground } from "../player/audioBackgrounds";
import {
  isBoolean,
  isFiniteNumber,
  isRecord,
  isString,
  readFiniteNumber,
  readNonEmptyString,
  readOptionalString,
  readRevision,
  readString,
  readStringList,
} from "../../core/validate";

/** Owner share link states as rendered by share-manager.ts:187 (`statuses`). */
export type ShareLinkStatus =
  | "active"
  | "expired"
  | "revoked"
  | "exhausted"
  | "source_changed"
  | "unavailable";

export interface ShareDailyView {
  /** UTC day key, `YYYY-MM-DD` (share-manager.ts:39-42). */
  day: string;
  /** X28: `null` = missing; the legacy renderer shows `Number(views || 0)`. */
  views: number | null;
}

export interface ShareRecentView {
  startedAt: string | null;
  /** Already server-masked; null renders 未驗證電子郵件的訪客. */
  email: string | null;
}

export interface ShareDelivery {
  recipient: string;
  /** `sent` | `unknown` | `attempted` (share-manager.ts:795). */
  status: string;
}

export interface ShareChange {
  id: string;
  createdAt: string | null;
  /** `added` | `removed` (share-manager.ts:810). */
  action: string | null;
  title: string | null;
  deliveries: ShareDelivery[];
}

export interface ShareChangeSummary {
  revision: number | null;
  added: number | null;
  removed: number | null;
}

export interface ShareManagerItem {
  id: string;
  label: string | null;
  /** Unknown values fall through to the 狀態不明 label (share-manager.ts:272). */
  status: string;
  /** `/s/<token>/` — embeds the viewer token: display/copy only, never log (X16). */
  path: string | null;
  viewCount: number | null;
  maxViews: number | null;
  createdAt: string | null;
  expiresAt: string | null;
  lastViewAt: string | null;
  revokedAt: string | null;
  passwordProtected: boolean | null;
  allowedEmails: string[] | null;
  watermarkEnabled: boolean | null;
  watermarkText: string | null;
  subtitlesEnabled: boolean | null;
  allowChapters: boolean | null;
  allowAi: boolean | null;
  aiAnonymousLimit: number | null;
  aiAnonymousUsed: number | null;
  settingsRevision: number | null;
  /** Absent vs null stays distinguishable (share-manager.ts saveAi passes it through verbatim). */
  aiRevision?: number | null;
  videoIds: string[] | null;
  dailyViews: ShareDailyView[];
  recentViews: ShareRecentView[];
  changes: ShareChangeSummary | null;
  changeHistory: ShareChange[];
}

/** Folder picker entry (`ShareManagerVideo`, share-manager.ts:84-92). */
export interface ShareFolderVideo {
  id: string;
  title: string | null;
  translatedTitle: string | null;
  durationMs: number | null;
  favorite: boolean | null;
  hasMedia: boolean | null;
  archived: boolean | null;
  folderArchived: boolean | null;
}

export interface ShareListResult {
  shares: ShareManagerItem[];
  /** Strict `=== true` in legacy (share-manager.ts:859). */
  sharingEnabled: boolean;
  emailAvailable: boolean;
}

export interface ShareMutationResult {
  /** Missing `share` is a caller-visible condition (legacy throws its own copy). */
  share: ShareManagerItem | null;
  deliveries: ShareDelivery[];
}

export interface ShareFolderVideoPage {
  videos: ShareFolderVideo[];
  /** Null when the response omitted `total` (legacy counts the loaded pages). */
  total: number | null;
}

/* ── request payloads (share-manager.ts:118-165 — keys verbatim) ─────────── */

export interface ShareCreatePayload {
  /** Folder mode only: the key is omitted entirely for single-video shares. */
  video_ids?: string[];
  label: string;
  /** Omitted unless set (8–128 chars); never retained after the call (X16). */
  password?: string;
  expires_at: string | null;
  max_views: number | null;
  allowed_emails: string[];
  watermark_enabled: boolean;
  watermark_text: string;
  subtitles_enabled: boolean;
  allow_chapters: boolean;
}

export interface ShareSettingsPayload {
  expected_settings_revision: number;
  label: string;
  max_views: number | null;
  allowed_emails: string[];
  watermark_enabled: boolean;
  watermark_text: string;
  subtitles_enabled: boolean;
  allow_chapters: boolean;
  /** Only present when the input differs from its initial value (share-manager.ts:397). */
  expires_at?: string | null;
  /** `"change"` sends the new password, `"remove"` sends `""`; `keep` omits it. */
  password?: string;
}

export interface ShareAiPayload {
  allow_ai: boolean;
  ai_anonymous_limit: number | null;
  /** Legacy sends `share.ai_revision` verbatim (absent stays absent). */
  expected_revision?: number | null;
}

/** PUT body for `{ video_ids, expected_revision }` (share-manager.ts:761). */
export interface ShareSelectionPayload {
  video_ids: string[];
  expected_revision: number;
}

/** PUT body `{ notification: { change_ids, recipients } }` (share-manager.ts:840). */
export interface ShareNotificationPayload {
  notification: {
    change_ids: string[];
    recipients: string[];
  };
}

/* ── decoders ─────────────────────────────────────────────────────────────── */

function decodeDailyView(value: unknown): ShareDailyView | null {
  if (!isRecord(value)) return null;
  return { day: readString(value.day), views: readFiniteNumber(value.views) };
}

function decodeRecentView(value: unknown): ShareRecentView | null {
  if (!isRecord(value)) return null;
  return { startedAt: readOptionalString(value.started_at), email: readOptionalString(value.email) };
}

function decodeDelivery(value: unknown): ShareDelivery | null {
  if (!isRecord(value)) return null;
  return { recipient: readString(value.recipient), status: readString(value.status) };
}

function decodeChange(value: unknown): ShareChange | null {
  if (!isRecord(value)) return null;
  return {
    id: readString(value.id),
    createdAt: readOptionalString(value.created_at),
    action: readOptionalString(value.action),
    title: readOptionalString(value.title),
    deliveries: decodeList(value.deliveries, decodeDelivery),
  };
}

function decodeChangeSummary(value: unknown): ShareChangeSummary | null {
  if (!isRecord(value)) return null;
  return {
    revision: readFiniteNumber(value.revision),
    added: readFiniteNumber(value.added),
    removed: readFiniteNumber(value.removed),
  };
}

function decodeList<T>(value: unknown, decode: (entry: unknown) => T | null): T[] {
  if (!Array.isArray(value)) return [];
  const result: T[] = [];
  for (const entry of value) {
    const decoded = decode(entry);
    if (decoded !== null) result.push(decoded);
  }
  return result;
}

/** Numeric counter keeping `null` for missing values (X28: null ≠ 0). */
function readCounter(value: unknown): number | null {
  const parsed = readFiniteNumber(value);
  return parsed === null ? null : Math.max(0, Math.floor(parsed));
}

export function decodeShareItem(value: unknown): ShareManagerItem | null {
  if (!isRecord(value)) return null;
  const id = readNonEmptyString(value.id);
  if (id === null) return null;
  const item: ShareManagerItem = {
    id,
    label: readOptionalString(value.label),
    status: readString(value.status),
    path: readOptionalString(value.path),
    viewCount: readCounter(value.view_count),
    maxViews: readCounter(value.max_views),
    createdAt: readOptionalString(value.created_at),
    expiresAt: readOptionalString(value.expires_at),
    lastViewAt: readOptionalString(value.last_view_at),
    revokedAt: readOptionalString(value.revoked_at),
    passwordProtected: typeof value.password_protected === "boolean" ? value.password_protected : null,
    allowedEmails: readStringList(value.allowed_emails),
    watermarkEnabled: typeof value.watermark_enabled === "boolean" ? value.watermark_enabled : null,
    watermarkText: readOptionalString(value.watermark_text),
    subtitlesEnabled: typeof value.subtitles_enabled === "boolean" ? value.subtitles_enabled : null,
    allowChapters: typeof value.allow_chapters === "boolean" ? value.allow_chapters : null,
    allowAi: typeof value.allow_ai === "boolean" ? value.allow_ai : null,
    aiAnonymousLimit: readCounter(value.ai_anonymous_limit),
    aiAnonymousUsed: readCounter(value.ai_anonymous_used),
    settingsRevision: readCounter(value.settings_revision),
    videoIds: readStringList(value.video_ids),
    dailyViews: decodeList(value.daily_views, decodeDailyView),
    recentViews: decodeList(value.recent_views, decodeRecentView),
    changes: decodeChangeSummary(value.changes),
    changeHistory: decodeList(value.change_history, decodeChange),
  };
  // Legacy distinguishes "no limit/never set" (null) from `0`; `video_ids`
  // behaves the same — an absent array means "not a folder share".
  if (!Array.isArray(value.video_ids)) item.videoIds = null;
  if (!Array.isArray(value.allowed_emails)) item.allowedEmails = null;
  if ("ai_revision" in value) item.aiRevision = readCounter(value.ai_revision);
  return item;
}

/** Lenient like share-manager.ts:856-861: absent `shares`/flags read as empty/false. */
export function decodeShareListResult(value: unknown): ShareListResult | null {
  if (!isRecord(value)) return null;
  return {
    shares: decodeList(value.shares, decodeShareItem),
    sharingEnabled: value.sharing_enabled === true,
    emailAvailable: value.email_available === true,
  };
}

export function decodeShareMutationResult(value: unknown): ShareMutationResult | null {
  if (!isRecord(value)) return null;
  return {
    share: value.share === null || value.share === undefined ? null : decodeShareItem(value.share),
    deliveries: decodeList(value.deliveries, decodeDelivery),
  };
}

export function decodeShareFolderVideo(value: unknown): ShareFolderVideo | null {
  if (!isRecord(value)) return null;
  const rawId = value.id;
  const id = typeof rawId === "number" && isFiniteNumber(rawId) ? String(rawId) : readNonEmptyString(rawId);
  if (id === null) return null;
  return {
    id,
    title: readOptionalString(value.title),
    translatedTitle: readOptionalString(value.translated_title),
    durationMs: readFiniteNumber(value.duration_ms),
    favorite: typeof value.favorite === "boolean" ? value.favorite : null,
    hasMedia: typeof value.has_media === "boolean" ? value.has_media : null,
    archived: typeof value.archived === "boolean" ? value.archived : null,
    folderArchived: typeof value.folder_archived === "boolean" ? value.folder_archived : null,
  };
}

/** Lenient page decode: absent `videos`/`total` behave like share-manager.ts:838-841. */
export function decodeShareFolderVideoPage(value: unknown): ShareFolderVideoPage | null {
  if (!isRecord(value)) return null;
  return {
    videos: decodeList(value.videos, decodeShareFolderVideo),
    total: readFiniteNumber(value.total),
  };
}

/* ════════════════════════════════════════════════════════════════════════
 * Viewer-side DTOs (W11 viewer half — SharePage). Wire contract is
 * frontend/src/share.ts (interfaces at share.ts:13-144) against
 * internal/web/public_share.go + shareask.go. Snake_case engine payloads
 * (captions/chapters/storyboard) stay verbatim because the classic engines
 * consume them unchanged (1.4.4); display fields follow the legacy read
 * fallbacks one by one.
 *
 * X16: these types describe share-scoped data only. Nothing here persists a
 * token or writes to storage; decoded values are short-lived page state.
 * ════════════════════════════════════════════════════════════════════════ */

import type {
  CaptionsData,
  CaptionsLayoutItem,
  CaptionsSegment,
  CaptionsSettings,
  CaptionsStyleSchemaSource,
  CaptionsTranslationCue,
  ChapterEntry,
  ChapterPayload,
} from "../../adapters/classicEngines";
import { decodeReadingInfo, type ReadingInfo } from "../../api/types";
import { decodeStoryboardInfo, type StoryboardInfo } from "../player/playback";
import type { SharePreferenceScope } from "./preferenceScope";

/** share.ts:31-36 ShareVideoItem. */
export interface ShareViewerVideoItem {
  id: string;
  title: string | null;
  translatedTitle: string | null;
  durationMs: number | null;
  positionMs: number | null;
}

/** share.ts:41-49 SharePlayback (URLs stay share-prefixed; X05). */
export interface ShareViewerPlayback {
  background?: AudioBackground;
  webmUrl: string | null;
  mimeType: string | null;
  state: string;
  sourceId: string | null;
  statusUrl: string | null;
  retryAfterSeconds: number | null;
  storyboard: StoryboardInfo | null;
  /** Origin the share media route redirects to for direct playback; null when proxied. */
  streamOrigin: string | null;
}

/** share.ts:123-128 ShareAiAnonymous (legacy display clamps null → 0). */
export interface ShareViewerAiAnonymous {
  configured: boolean;
  used: number | null;
  limit: number | null;
  remaining: number | null;
}

/** share.ts:118-121 ShareAiWebSearch. */
export interface ShareViewerAiWebSearch {
  available: boolean;
  label: string | null;
}

/** share.ts:110-114 ShareAskMemory (`scope`: anonymous/guest/viewer). */
export interface ShareViewerAskMemory {
  enabled: boolean;
  authenticated: boolean;
  scope: string;
}

/** share.ts:98-101 ShareAskModel — model name only, never token counts (V03). */
export interface ShareViewerAskModel {
  modelId: string | null;
  provider: string | null;
}

export interface ShareViewerAskMetadata {
  model: ShareViewerAskModel | null;
}

/** share.ts:88-92 ShareAskSource. */
export interface ShareViewerAskSource {
  startMs: number | null;
  translatedText: string | null;
  sourceText: string | null;
}

/** share.ts:94-97 ShareAskWebSource. */
export interface ShareViewerAskWebSource {
  url: string | null;
  title: string | null;
}

/** share.ts:103-110 ShareAskMessageRecord narrowed to a saved turn. */
export interface ShareViewerAskMessage {
  role: "user" | "assistant";
  content: string;
  sources: ShareViewerAskSource[];
  webSources: ShareViewerAskWebSource[];
  context: Record<string, unknown>;
  metadata: ShareViewerAskMetadata;
}

/** share.ts:129-138 ShareAiInfo. */
export interface ShareViewerAiInfo {
  enabled: boolean;
  visionAvailable: boolean;
  notice: string | null;
  webSearch: ShareViewerAiWebSearch | null;
  anonymous: ShareViewerAiAnonymous | null;
  memory: ShareViewerAskMemory | null;
  messages: ShareViewerAskMessage[] | null;
}

/**
 * share.ts:203-216 ShareCaptionPayload — the engine-contract payload plus the
 * X26 preference scope. `schema` is the server style schema (X19 stays
 * server-owned); settings/segments/translation_cues/layout are verbatim.
 */
export interface ShareViewerCaptions {
  enabled: boolean;
  /** Payload `id`; must equal `preferenceScope.video_id` to derive keys (X26). */
  videoId: string | null;
  revision: number | null;
  preferenceScope: SharePreferenceScope | null;
  schema: CaptionsStyleSchemaSource | null;
  durationMs: number | null;
  settings: CaptionsSettings | null;
  segments: CaptionsSegment[] | null;
  translationCues: CaptionsTranslationCue[] | null;
  /** 影片說的是中文，只有一種字幕。 */
  chineseOnly?: boolean;
  layout: CaptionsLayoutItem | null;
}

/** share.ts:50-62 ShareView (media_url is share-prefixed, never /media). */
export interface ShareViewerView {
  id: string;
  title: string | null;
  translatedTitle: string | null;
  durationMs: number | null;
  positionMs: number | null;
  mediaUrl: string | null;
  playback: ShareViewerPlayback | null;
  captions: ShareViewerCaptions | null;
  chapters: ChapterPayload | null;
  /** Capability-gated reading products; absent on current share routes. */
  reading: ReadingInfo | null;
  ai: ShareViewerAiInfo | null;
  expiresAt: string | null;
}

/** share.ts:37-40 ShareFolder (the `changes` summary is never viewer-facing). */
export interface ShareViewerFolder {
  title: string | null;
  videos: ShareViewerVideoItem[];
  expiresAt: string | null;
  ai: ShareViewerAiInfo | null;
}

/** share.ts:22-25 ShareOpenResponse. */
export interface ShareViewerOpenResult {
  /** Legacy truthiness of `result.folder` (share.ts:460): a present-but-invalid
   * folder still routes to renderFolder's 「資料夾內容無效。」 path. */
  folderSelected: boolean;
  folder: ShareViewerFolder | null;
  view: ShareViewerView | null;
}

/** share.ts:155-157 ShareAskTurn — one outgoing prompt turn. */
export interface ShareAskPromptTurn {
  role: "user" | "assistant";
  content: string;
}

/** share.ts:146-154 ShareAskRequestPayload — keys sent verbatim. */
export interface ShareAskPrompt {
  question: string;
  requestId: string;
  history: ShareAskPromptTurn[];
  snapshotTimeMs: number;
  frameDataUrl?: string;
  googleSearch?: boolean;
}

/** share.ts:163-173 ShareAskResponse. */
export interface ShareAskResult {
  answer: string | null;
  notice: string | null;
  cancelled: boolean;
  sources: ShareViewerAskSource[];
  webSources: ShareViewerAskWebSource[];
  context: Record<string, unknown>;
  metadata: ShareViewerAskMetadata;
  ai: ShareViewerAiInfo | null;
  memory: ShareViewerAskMemory | null;
  messages: ShareViewerAskMessage[];
}

/* ── decoders ─────────────────────────────────────────────────────────────── */

function decodeCaptionField(value: unknown): string | number | boolean | null {
  return isString(value) || isBoolean(value) || isFiniteNumber(value) ? value : null;
}

function decodeCaptionSettings(value: unknown): CaptionsSettings | null {
  if (!isRecord(value)) return null;
  const settings: CaptionsSettings = {};
  for (const [key, raw] of Object.entries(value)) {
    settings[key] = decodeCaptionField(raw);
  }
  return settings;
}

function decodeCaptionSegment(value: unknown): CaptionsSegment | null {
  if (!isRecord(value)) return null;
  const startMs = readFiniteNumber(value.start_ms);
  const endMs = readFiniteNumber(value.end_ms);
  if (startMs === null || endMs === null) return null;
  const id = decodeCaptionField(value.id);
  const ordinal = decodeCaptionField(value.ordinal);
  const segment: CaptionsSegment = { start_ms: startMs, end_ms: endMs };
  if (id !== null) segment.id = id;
  if (ordinal !== null) segment.ordinal = String(ordinal);
  const sourceText = readOptionalString(value.source_text);
  const translatedText = readOptionalString(value.translated_text);
  if (sourceText !== null) segment.source_text = sourceText;
  if (translatedText !== null) segment.translated_text = translatedText;
  return segment;
}

function decodeTranslationCue(value: unknown): CaptionsTranslationCue | null {
  if (!isRecord(value)) return null;
  const startMs = readFiniteNumber(value.start_ms);
  const endMs = readFiniteNumber(value.end_ms);
  if (startMs === null || endMs === null) return null;
  const cue: CaptionsTranslationCue = { start_ms: startMs, end_ms: endMs };
  const text = readOptionalString(value.text);
  if (text !== null) cue.text = text;
  const source = readOptionalString(value.source_text);
  if (source !== null) cue.source_text = source;
  if (Array.isArray(value.source_segment_ids)) {
    cue.source_segment_ids = value.source_segment_ids
      .filter((id): id is string | number => typeof id === "string" || (typeof id === "number" && Number.isFinite(id)));
  }
  return cue;
}

function decodeLayoutItem(value: unknown): CaptionsLayoutItem | null {
  return isRecord(value) ? (value as CaptionsLayoutItem) : null;
}

function decodePreferenceScope(value: unknown, videoId: string | null): SharePreferenceScope | null {
  if (!isRecord(value) || videoId === null) return null;
  // shape-only read here; sharePreferenceKeys() re-validates the X26 rules.
  return {
    share_id: readString(value.share_id),
    video_id: readString(value.video_id),
  };
}

export function decodeShareViewerCaptions(value: unknown): ShareViewerCaptions | null {
  if (!isRecord(value)) return null;
  const videoId = readOptionalString(value.id);
  const schema = isRecord(value.schema) ? (value.schema as CaptionsStyleSchemaSource) : null;
  return {
    enabled: value.enabled === true,
    videoId,
    revision: readFiniteNumber(value.revision),
    preferenceScope: decodePreferenceScope(value.preference_scope, videoId),
    schema,
    durationMs: readFiniteNumber(value.duration_ms),
    settings: decodeCaptionSettings(value.settings),
    segments: Array.isArray(value.segments)
      ? value.segments.map(decodeCaptionSegment).filter((item): item is CaptionsSegment => item !== null)
      : null,
    translationCues: Array.isArray(value.translation_cues)
      ? value.translation_cues.map(decodeTranslationCue).filter((item): item is CaptionsTranslationCue => item !== null)
      : null,
    chineseOnly: value.chinese_only === true,
    layout: decodeLayoutItem(value.layout),
  };
}

/** Engine-contract datum (snake_case) built from the decoded payload. */
export function shareCaptionsEngineData(
  captions: ShareViewerCaptions,
  settings: CaptionsSettings,
): CaptionsData {
  const data: CaptionsData = {
    enabled: captions.enabled,
    settings,
  };
  if (captions.videoId !== null) data.id = captions.videoId;
  if (captions.revision !== null) data.revision = captions.revision;
  if (captions.durationMs !== null) data.duration_ms = captions.durationMs;
  if (captions.segments !== null) data.segments = captions.segments;
  if (captions.translationCues !== null) data.translation_cues = captions.translationCues;
  data.layout = captions.layout;
  return data;
}

function decodeChapterPoint(value: unknown): string | null {
  return isString(value) ? value : null;
}

function decodeChapterEntryValue(value: unknown): ChapterEntry | null {
  if (!isRecord(value)) return null;
  const startMs = readFiniteNumber(value.start_ms);
  const endMs = readFiniteNumber(value.end_ms);
  if (startMs === null || endMs === null) return null;
  const entry: ChapterEntry = {
    title: readString(value.title),
    points: Array.isArray(value.points)
      ? value.points.map(decodeChapterPoint).filter((item): item is string => item !== null)
      : [],
    start_ms: startMs,
    end_ms: endMs,
  };
  const id = decodeCaptionField(value.id);
  if (id !== null) entry.id = String(id);
  return entry;
}

/**
 * Chapter payload for the chapters engine (classicEngines ChapterPayload,
 * snake_case verbatim). Returns `{"enabled": false}`-style payloads untouched
 * so `chaptersEnabled` keeps the legacy `=== true` test (share.ts:1460).
 */
export function decodeShareViewerChapters(value: unknown): ChapterPayload | null {
  if (!isRecord(value)) return null;
  const payload: ChapterPayload = { enabled: value.enabled === true };
  const revision = readRevision(value.revision);
  const videoId = readOptionalString(value.video_id);
  if (revision !== null) payload.revision = revision;
  if (videoId !== null) payload.video_id = videoId;
  if (typeof value.needs_update === "boolean") payload.needs_update = value.needs_update;
  payload.chapters = Array.isArray(value.chapters)
    ? value.chapters.map(decodeChapterEntryValue).filter((item): item is ChapterEntry => item !== null)
    : [];
  return payload;
}

export function decodeShareViewerPlayback(value: unknown): ShareViewerPlayback | null {
  if (!isRecord(value)) return null;
  const retryAfter = value.retry_after;
  const background = decodeAudioBackground(value.background);
  return {
    ...(background ? { background } : {}),
    webmUrl: readOptionalString(value.webm_url),
    mimeType: readOptionalString(value.mime_type),
    state: readString(value.state),
    sourceId: readOptionalString(value.source_id),
    statusUrl: readOptionalString(value.status_url),
    retryAfterSeconds: isFiniteNumber(retryAfter) && retryAfter >= 0 ? retryAfter : null,
    storyboard: decodeStoryboardInfo(value.storyboard),
    streamOrigin: readOptionalString(value.stream_origin),
  };
}

export function decodeShareViewerAiAnonymous(value: unknown): ShareViewerAiAnonymous | null {
  if (!isRecord(value)) return null;
  return {
    configured: value.configured === true,
    used: readFiniteNumber(value.used),
    limit: readFiniteNumber(value.limit),
    remaining: readFiniteNumber(value.remaining),
  };
}

export function decodeShareViewerAskMemory(value: unknown): ShareViewerAskMemory | null {
  if (!isRecord(value)) return null;
  return {
    enabled: value.enabled === true,
    authenticated: value.authenticated === true,
    scope: readString(value.scope, value.enabled === true ? "viewer" : "anonymous"),
  };
}

function decodeAskSource(value: unknown): ShareViewerAskSource | null {
  if (!isRecord(value)) return null;
  return {
    startMs: readFiniteNumber(value.start_ms),
    translatedText: readOptionalString(value.translated_text),
    sourceText: readOptionalString(value.source_text),
  };
}

function decodeAskWebSource(value: unknown): ShareViewerAskWebSource | null {
  if (!isRecord(value)) return null;
  return { url: readOptionalString(value.url), title: readOptionalString(value.title) };
}

function decodeAskMetadata(value: unknown): ShareViewerAskMetadata {
  if (!isRecord(value)) return { model: null };
  const model = isRecord(value.model) ? value.model : null;
  if (!model) return { model: null };
  return {
    model: {
      modelId: readOptionalString(model.model_id),
      provider: readOptionalString(model.provider),
    },
  };
}

/** share.ts:1664-1675 `normalizeAskMessages` — filter + 200-turn cap. */
export function decodeShareViewerAskMessages(value: unknown): ShareViewerAskMessage[] {
  if (!Array.isArray(value)) return [];
  const messages: ShareViewerAskMessage[] = [];
  for (const entry of value) {
    if (!isRecord(entry)) continue;
    const role = entry.role;
    const content = entry.content;
    if ((role !== "user" && role !== "assistant") || !isString(content)) continue;
    messages.push({
      role,
      content,
      sources: Array.isArray(entry.sources)
        ? entry.sources.map(decodeAskSource).filter((item): item is ShareViewerAskSource => item !== null)
        : [],
      webSources: Array.isArray(entry.web_sources)
        ? entry.web_sources.map(decodeAskWebSource).filter((item): item is ShareViewerAskWebSource => item !== null)
        : [],
      context: isRecord(entry.context) ? entry.context : {},
      metadata: decodeAskMetadata(entry.metadata),
    });
  }
  return messages.slice(-200);
}

export function decodeShareViewerAiInfo(value: unknown): ShareViewerAiInfo | null {
  if (!isRecord(value)) return null;
  const webSearch = isRecord(value.web_search) ? value.web_search : null;
  return {
    enabled: value.enabled === true,
    visionAvailable: value.vision_available === true,
    notice: readOptionalString(value.notice),
    webSearch: webSearch
      ? { available: webSearch.available === true, label: readOptionalString(webSearch.label) }
      : null,
    anonymous: decodeShareViewerAiAnonymous(value.anonymous),
    memory: decodeShareViewerAskMemory(value.memory),
    messages: Array.isArray(value.messages) ? decodeShareViewerAskMessages(value.messages) : null,
  };
}

function decodeShareViewerVideoItem(value: unknown): ShareViewerVideoItem | null {
  if (!isRecord(value)) return null;
  const id = readString(value.id);
  return {
    id,
    title: readOptionalString(value.title),
    translatedTitle: readOptionalString(value.translated_title),
    durationMs: readFiniteNumber(value.duration_ms),
    positionMs: readFiniteNumber(value.position_ms),
  };
}

export function decodeShareViewerView(value: unknown): ShareViewerView | null {
  if (!isRecord(value)) return null;
  return {
    id: readString(value.id),
    title: readOptionalString(value.title),
    translatedTitle: readOptionalString(value.translated_title),
    durationMs: readFiniteNumber(value.duration_ms),
    positionMs: readFiniteNumber(value.position_ms),
    mediaUrl: readNonEmptyString(value.media_url),
    playback: decodeShareViewerPlayback(value.playback),
    captions: decodeShareViewerCaptions(value.captions),
    chapters: decodeShareViewerChapters(value.chapters),
    reading: decodeReadingInfo(value.reading),
    ai: decodeShareViewerAiInfo(value.ai),
    expiresAt: readOptionalString(value.expires_at),
  };
}

export function decodeShareViewerFolder(value: unknown): ShareViewerFolder | null {
  if (!isRecord(value) || !Array.isArray(value.videos)) return null;
  return {
    title: readOptionalString(value.title),
    videos: value.videos
      .map(decodeShareViewerVideoItem)
      .filter((item): item is ShareViewerVideoItem => item !== null),
    expiresAt: readOptionalString(value.expires_at),
    ai: decodeShareViewerAiInfo(value.ai),
  };
}

/** share.ts:460-464 — `result.folder ? … : renderView(result.view)`. */
export function decodeShareViewerOpenResult(value: unknown): ShareViewerOpenResult | null {
  if (!isRecord(value)) return null;
  const folderSelected = Boolean(value.folder);
  return {
    folderSelected,
    folder: decodeShareViewerFolder(value.folder),
    view: folderSelected ? null : decodeShareViewerView(value.view),
  };
}

export function decodeShareViewerVideoResult(value: unknown): ShareViewerView | null {
  return isRecord(value) ? decodeShareViewerView(value.view) : null;
}

export function decodeShareViewerFolderResult(value: unknown): ShareViewerFolder | null {
  return isRecord(value) ? decodeShareViewerFolder(value.folder) : null;
}

/** share.ts:32-34 ShareProgressResponse. */
export function decodeShareProgressResult(value: unknown): number | null {
  if (!isRecord(value)) return null;
  return readFiniteNumber(value.position_ms);
}

/**
 * share.ts:1093-1097 `checkStatus` validation verbatim: `active === true`,
 * the response *owns* `expires_at`, and that value is null or a string —
 * anything else is 「此分享的觀看授權已失效。」 at the call site.
 */
export function decodeShareStatusValid(value: unknown): { expiresAt: string | null } | null {
  if (!isRecord(value)) return null;
  if (value.active !== true) return null;
  if (!Object.hasOwn(value, "expires_at")) return null;
  const expiresAt = value.expires_at;
  if (expiresAt !== null && !isString(expiresAt)) return null;
  return { expiresAt };
}

/** share.ts:1613-1624 ShareAskResponse decode (saved turns included). */
export function decodeShareAskResult(value: unknown): ShareAskResult | null {
  if (!isRecord(value)) return null;
  return {
    answer: readOptionalString(value.answer),
    notice: readOptionalString(value.notice),
    cancelled: value.cancelled === true,
    sources: Array.isArray(value.sources)
      ? value.sources.map(decodeAskSource).filter((item): item is ShareViewerAskSource => item !== null)
      : [],
    webSources: Array.isArray(value.web_sources)
      ? value.web_sources.map(decodeAskWebSource).filter((item): item is ShareViewerAskWebSource => item !== null)
      : [],
    context: isRecord(value.context) ? value.context : {},
    metadata: decodeAskMetadata(value.metadata),
    ai: decodeShareViewerAiInfo(value.ai),
    memory: decodeShareViewerAskMemory(value.memory),
    messages: decodeShareViewerAskMessages(value.messages),
  };
}

/** share.ts:1754-1758 `chatModelLine` — model name only (V03). */
export function shareAskModelLine(metadata: ShareViewerAskMetadata | null): string {
  const model = metadata?.model;
  return String(model?.modelId || model?.provider || "").trim();
}
