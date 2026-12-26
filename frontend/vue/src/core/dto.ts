/**
 * Shared DTO types and their runtime decoders (計畫 5.3 types requirement).
 *
 * Every decoder takes `unknown` and narrows through core/validate.ts checks —
 * never `as T`. Identifiers and numeric contracts are validated strictly
 * (upload offset/ID, subtitle revision, millisecond times stay milliseconds);
 * display-only fields degrade to documented fallbacks like the legacy render
 * code did. Remaining DTOs are added by the feature tasks (P3–P8).
 *
 * Legacy shapes mirrored here (frontend/src/app.ts unless noted):
 * - AppErrorPayload (app.ts:1-6), AppSession (app.ts:48-54), AppConfig (app.ts:56-68)
 * - AppVideo (app.ts:105-123), AppFolder (app.ts:144-152), AppJob (app.ts:216-233)
 * - AppUploadInfo (app.ts:18-23), AppSubtitleRevision (app.ts:247-254)
 * - ShareInfoResponse / ShareStatusResponse / ShareViewerResponse (share.ts:13-31)
 * - AppVersion (update-notice.ts:22-25) with the revision shape check from
 *   update-notice.ts:37 (64-hex) and the version length check at :143.
 */
import {
  isFiniteNumber,
  isRecord,
  readBoolean,
  readCount,
  readFiniteNumber,
  readMillis,
  readNonEmptyString,
  readOptionalString,
  readString,
  readStringList,
} from "./validate";

/** 64-lower-hex app revision (update-notice.ts REVISION pattern). */
export const APP_REVISION_PATTERN = /^[a-f0-9]{64}$/;

export interface ErrorEnvelope {
  code?: string;
  error: string | null;
  message: string | null;
  /** Server contract stays in seconds (legacy retryDelay read it as seconds). */
  retryAfterSeconds: number | null;
  offset: number | null;
  revision: number | null;
  /** Publicly shareable error identifier only (13.1 step 1). */
  errorId: string | null;
}

export interface SessionInfo {
  authenticated: boolean;
  email: string | null;
  displayName: string | null;
  authEnabled: boolean;
  adminRole: boolean;
  askPromptReviewsAvailable?: boolean;
}

export interface AppConfigInfo {
  searchLabel: string | null;
  webSearchAvailable: boolean;
  googleSearchAvailable: boolean;
  visionAvailable: boolean;
  aiAvailable: boolean;
  transcriptionAvailable: boolean;
  maxUploadBytes: number | null;
  uploadChunkBytes: number | null;
  version: string | null;
  buildCommit: string | null;
  /** 部署設定的 AI 校正輪數上限（0–7）；舊伺服器沒有這個欄位。 */
  correctionPasses?: number | null;
}

export interface VideoListItem {
  id: string;
  title: string;
  translatedTitle: string | null;
  filename: string | null;
  folderId: string | null;
  hasMedia: boolean;
  durationMs: number;
  mediaSizeBytes: number;
  mediaKey: string;
  lastPlayedMs: number;
  favorite: boolean;
  sourceUrl: string | null;
  tags: string[];
  currentSubtitleRevision: number | null;
  segmentCount: number;
  /** AI 校正後還有幾處等擁有者確認；只有影片清單會回傳。 */
  proofreadingOpen?: number;
  createdAt?: string | null;
  /** 最近一次記錄播放位置的時間；沒播過是空值。 */
  lastPlayedAt?: string | null;
  mediaKind?: "video" | "audio";
  /** 代表畫面的網址；音檔或還沒準備好的影片沒有。只有影片清單會回傳。 */
  posterUrl?: string | null;
}

export interface VideoListPage {
  videos: VideoListItem[];
  total: number;
}

export interface FolderListItem {
  id: string;
  name: string;
  archived: boolean;
  libraryRevision?: number;
  videoCount: number;
  playableCount: number | null;
  totalDurationMs: number | null;
  mediaSizeBytes: number | null;
  updatedAt: string | null;
}

export interface FolderListResult {
  folders: FolderListItem[];
}

export interface ShareCapabilities {
  passwordRequired: boolean;
  googleRequired: boolean;
  googleAuthorized: boolean;
  googleEmail: string | null;
}

export interface ShareStatusInfo {
  active: boolean;
  expiresAt: string | null;
}

export interface ShareViewerInfo {
  email: string | null;
  authenticated: boolean;
}

export interface JobInfo {
  id: string;
  kind: string;
  status: string;
  videoId: string;
  videoTitle: string | null;
  step: string | null;
  progress: number;
  attempt: number;
  error: string | null;
  createdAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  resultAssetId: string | null;
}

export interface UploadInfo {
  uploadId: string;
  offset: number;
  chunkSize: number | null;
  size: number;
  finalizing?: true;
}

export interface SubtitleRevisionInfo {
  id: string;
  revision: number;
  kind: string;
  reason: string;
  segmentCount: number;
  createdAt: string;
}

export interface AppVersionInfo {
  revision: string;
  version: string;
}

/** Tolerant decode: always yields an envelope (legacy `payload = {}` fallback). */
export function decodeErrorEnvelope(value: unknown): ErrorEnvelope {
  const record = isRecord(value) ? value : {};
  const retryAfter = readFiniteNumber(record.retry_after);
  return {
    ...(typeof record.code === "string" ? { code: record.code } : {}),
    error: readOptionalString(record.error),
    message: readOptionalString(record.message),
    retryAfterSeconds: retryAfter !== null && retryAfter >= 0 ? retryAfter : null,
    offset: readFiniteNumber(record.offset),
    revision: readFiniteNumber(record.revision),
    errorId: readOptionalString(record.error_id),
  };
}

export function decodeSessionInfo(value: unknown): SessionInfo | null {
  if (!isRecord(value)) return null;
  return {
    authenticated: readBoolean(value.authenticated),
    email: readOptionalString(value.email),
    displayName: readOptionalString(value.display_name),
    authEnabled: readBoolean(value.auth_enabled),
    adminRole: readBoolean(value.admin_role),
    ...(value.ask_prompt_reviews_available === true ? { askPromptReviewsAvailable: true } : {}),
  };
}

export function decodeAppConfigInfo(value: unknown): AppConfigInfo | null {
  if (!isRecord(value)) return null;
  const search = isRecord(value.search) ? value.search : null;
  return {
    searchLabel: search ? readOptionalString(search.label) : null,
    webSearchAvailable: readBoolean(value.web_search_available),
    googleSearchAvailable: readBoolean(value.google_search_available),
    visionAvailable: readBoolean(value.vision_available),
    aiAvailable: readBoolean(value.ai_available),
    transcriptionAvailable: readBoolean(value.transcription_available),
    maxUploadBytes: readFiniteNumber(value.max_upload_bytes),
    uploadChunkBytes: readFiniteNumber(value.upload_chunk_bytes),
    version: readOptionalString(value.version),
    buildCommit: readOptionalString(value.build_commit),
    correctionPasses: readFiniteNumber(value.correction_passes),
  };
}

export function decodeVideoListItem(value: unknown): VideoListItem | null {
  if (!isRecord(value)) return null;
  const id = readNonEmptyString(value.id);
  if (!id) return null;
  return {
    id,
    title: readString(value.title),
    translatedTitle: readOptionalString(value.translated_title),
    filename: readOptionalString(value.filename),
    folderId: readOptionalString(value.folder_id),
    hasMedia: readBoolean(value.has_media),
    durationMs: readMillis(value.duration_ms),
    mediaSizeBytes: readMillis(value.media_size_bytes),
    mediaKey: readString(value.media_key),
    lastPlayedMs: readMillis(value.last_played_ms),
    favorite: readBoolean(value.favorite),
    sourceUrl: readOptionalString(value.source_url),
    tags: readStringList(value.tags),
    currentSubtitleRevision: readFiniteNumber(value.current_subtitle_revision),
    segmentCount: readCount(value.segment_count),
    proofreadingOpen: readCount(value.proofreading_open),
    createdAt: readOptionalString(value.created_at),
    lastPlayedAt: readOptionalString(value.last_played_at),
    mediaKind: value.media_kind === "audio" ? "audio" : "video",
    posterUrl: readOptionalString(value.poster_url),
  };
}

export function decodeVideoListPage(value: unknown): VideoListPage | null {
  if (!isRecord(value)) return null;
  const videos = Array.isArray(value.videos)
    ? value.videos.map(decodeVideoListItem).filter((item): item is VideoListItem => item !== null)
    : [];
  return { videos, total: readCount(value.total, videos.length) };
}

export function decodeFolderListItem(value: unknown): FolderListItem | null {
  if (!isRecord(value)) return null;
  const id = readNonEmptyString(value.id);
  if (!id) return null;
  return {
    id,
    name: readString(value.name),
    archived: readBoolean(value.archived),
    libraryRevision: readFiniteNumber(value.library_revision) ?? undefined,
    videoCount: readCount(value.video_count),
    playableCount: readFiniteNumber(value.playable_count),
    totalDurationMs: readFiniteNumber(value.total_duration_ms),
    mediaSizeBytes: readFiniteNumber(value.media_size_bytes),
    updatedAt: readOptionalString(value.updated_at),
  };
}

export function decodeFolderListResult(value: unknown): FolderListResult | null {
  if (!isRecord(value)) return null;
  const folders = Array.isArray(value.folders)
    ? value.folders.map(decodeFolderListItem).filter((item): item is FolderListItem => item !== null)
    : [];
  return { folders };
}

/** 分享能力資料（share.ts ShareInfoResponse，13 行起）。 */
export function decodeShareCapabilities(value: unknown): ShareCapabilities | null {
  if (!isRecord(value)) return null;
  return {
    passwordRequired: readBoolean(value.password_required),
    googleRequired: readBoolean(value.google_required),
    googleAuthorized: readBoolean(value.google_authorized),
    googleEmail: readOptionalString(value.google_email),
  };
}

export function decodeShareStatusInfo(value: unknown): ShareStatusInfo | null {
  if (!isRecord(value)) return null;
  return {
    active: readBoolean(value.active),
    expiresAt: readOptionalString(value.expires_at),
  };
}

export function decodeShareViewerInfo(value: unknown): ShareViewerInfo | null {
  if (!isRecord(value)) return null;
  return {
    email: readOptionalString(value.email),
    authenticated: readBoolean(value.authenticated),
  };
}

export function decodeJobInfo(value: unknown): JobInfo | null {
  if (!isRecord(value)) return null;
  const id = readNonEmptyString(value.id);
  if (!id) return null;
  return {
    id,
    kind: readString(value.kind),
    status: readString(value.status),
    videoId: readString(value.video_id),
    videoTitle: readOptionalString(value.video_title),
    step: readOptionalString(value.step),
    progress: readCount(value.progress),
    attempt: readCount(value.attempt),
    error: readOptionalString(value.error),
    createdAt: readString(value.created_at),
    startedAt: readOptionalString(value.started_at),
    finishedAt: readOptionalString(value.finished_at),
    resultAssetId: readOptionalString(value.result_asset_id),
  };
}

export function decodeJobResponse(value: unknown): { job: JobInfo | null } | null {
  if (!isRecord(value)) return null;
  return { job: value.job === null ? null : decodeJobInfo(value.job) };
}

/** 上傳 offset／ID 契約（5.7）：兩者都必須是有效值，否則整筆拒絕。 */
export function decodeUploadInfo(value: unknown): UploadInfo | null {
  if (!isRecord(value)) return null;
  const uploadId = readNonEmptyString(value.upload_id);
  const offset = readFiniteNumber(value.offset);
  const size = readFiniteNumber(value.size);
  if (!uploadId || offset === null || offset < 0 || size === null || size < 0) return null;
  const chunkSize = readFiniteNumber(value.chunk_size);
  return {
    uploadId,
    offset,
    chunkSize: chunkSize !== null && chunkSize > 0 ? chunkSize : null,
    size,
    ...(value.finalizing === true ? { finalizing: true } : {}),
  };
}

/** 字幕 revision 契約（1.4.4）：id 與 revision 必須有效，語意不轉換。 */
export function decodeSubtitleRevision(value: unknown): SubtitleRevisionInfo | null {
  if (!isRecord(value)) return null;
  const id = readNonEmptyString(value.id);
  const revision = readFiniteNumber(value.revision);
  if (!id || revision === null || revision < 0) return null;
  return {
    id,
    revision,
    kind: readString(value.kind),
    reason: readString(value.reason),
    segmentCount: readCount(value.segment_count),
    createdAt: readString(value.created_at),
  };
}

/** `/api/app-version` payload (update-notice.ts:22-25, :143). */
export function decodeAppVersionInfo(value: unknown): AppVersionInfo | null {
  if (!isRecord(value)) return null;
  const revision = readOptionalString(value.revision);
  const version = readOptionalString(value.version);
  if (!revision || !APP_REVISION_PATTERN.test(revision) || !version || version.length > 128) return null;
  return { revision, version };
}

/** Numeric helper re-export so clients share one guard vocabulary. */
export { isFiniteNumber, isRecord };
