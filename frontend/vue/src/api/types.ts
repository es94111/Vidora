/**
 * Stable DTO/type entry point for feature tasks (計畫 5.3). The decoders and
 * types live in core/dto.ts so pure validation stays testable without fetch;
 * this module re-exports them as the API-layer vocabulary.
 *
 * W07 (工作區影片庫) extends this vocabulary with the workspace library
 * payloads the core set does not cover. Wire shapes stay the legacy HTTP
 * contract verbatim (app.ts AppVideo/AppFolderOrder/AppMoveUndo…); only the
 * in-memory names are camelCased. Decoders keep the guard vocabulary of
 * core/validate — external data is never asserted with `as T` (計畫 5.3).
 */
import {
  decodeAppConfigInfo,
  decodeFolderListItem,
  decodeJobInfo,
  decodeSubtitleRevision,
  decodeUploadInfo,
  decodeVideoListItem,
  type AppConfigInfo,
  type FolderListItem,
  type JobInfo,
  type SubtitleRevisionInfo,
  type UploadInfo,
  type VideoListItem,
} from "../core/dto";
import type {
  CaptionsLayoutItem,
  CaptionsStyleFieldInput,
  CaptionsStyleSchemaSource,
} from "../adapters/classicEngines";
import {
  isBoolean,
  isFiniteNumber,
  isRecord,
  isString,
  readBoolean,
  readCount,
  readFiniteNumber,
  readMillis,
  readNonEmptyString,
  readOptionalString,
  readRevision,
  readString,
  readStringList,
} from "../core/validate";
import {
  decodePlayerMedia,
  type PlayerMedia,
} from "../features/player/playback";

/**
 * One video's full workspace detail (legacy GET /api/videos/{id} AppVideo,
 * app.ts:113-132): the list fields plus the folder-archive flag used by
 * `#video=` deep links (app.ts:6751), the validated playback identity the
 * player consumes (X10 media identity = id + media_key) and the subtitle
 * payload the W09 editors read (segments / translation_cues / settings /
 * language stay the server's strings and ms values verbatim).
 */
export interface VideoDetailInfo extends VideoListItem {
  folderArchived: boolean;
  /** Null when the video has no media yet (AppVideo.media_key empty). */
  playerMedia: PlayerMedia | null;
  segments: SubtitleSegmentInfo[];
  translationCues: TranslationCueInfo[];
  /** 影片說的是中文：只有繁體中文一種版本，不分原文與譯文。 */
  chineseOnly?: boolean;
  captionTimeline?: {
    segments: SubtitleSegmentInfo[];
    translationCues: TranslationCueInfo[];
    repaired?: boolean;
    seekCues?: TranslationCueInfo[];
  };
  settings: VideoSettingsInfo;
  language: LanguageSelectionInfo;
}

/** Legacy AppFolderOrder (app.ts:202-205): ordered ids + optimistic-lock revision. */
export interface FolderOrderInfo {
  videos: string[];
  revision: number | null;
}

/** Legacy AppMoveUndo (app.ts:207-212). Times stay the server's strings (1.4.4). */
export interface MoveUndoInfo {
  id: string;
  videoCount: number;
  createdAt: string;
  expiresAt: string;
}

/** Legacy AppFolderDeleteResult (app.ts:192-195). */
export interface FolderDeleteResultInfo {
  name: string;
  videoCount: number;
}

/** Legacy AppVideoUpdate (app.ts:246-253) used by the library + W09 batches. */
export interface VideoUpdateValues {
  title?: string;
  favorite?: boolean;
  folderId?: string;
  settings?: VideoSettingsInfo;
  lastPlayedMs?: number;
  durationMs?: number;
  tags?: string[];
}

/** Legacy AppFolderUpdate (app.ts:154-157). */
export interface FolderUpdateValues {
  name?: string;
  archived?: boolean;
}

export function decodeCaptionTimeline(value: unknown): Pick<VideoDetailInfo, "captionTimeline"> {
  if (!isRecord(value) || !Array.isArray(value.segments) || !Array.isArray(value.translation_cues)) return {};
  return {
    captionTimeline: {
      // Older servers only sent a timeline for repaired subtitles.
      repaired: value.repaired !== false,
      ...(Array.isArray(value.seek_cues) ? { seekCues: decodeTranslationCues(value.seek_cues) } : {}),
      segments: decodeSubtitleSegments(value.segments),
      translationCues: decodeTranslationCues(value.translation_cues),
    },
  };
}

export function decodeVideoDetail(value: unknown): VideoDetailInfo | null {
  const base = decodeVideoListItem(value);
  if (!base) return null;
  const segments = decodeSubtitleSegments(isRecord(value) ? value.segments : null);
  return {
    ...base,
    // Only the list of videos counts the lines; the detail carries them all.
    segmentCount: segments.length,
    ...decodeCaptionTimeline(isRecord(value) ? value.caption_timeline : null),
    folderArchived: isRecord(value) ? readBoolean(value.folder_archived) : false,
    playerMedia: decodePlayerMedia(value),
    segments,
    translationCues: decodeTranslationCues(isRecord(value) ? value.translation_cues : null),
    chineseOnly: isRecord(value) && value.chinese_only === true,
    settings: decodeVideoSettings(isRecord(value) ? value.settings : null),
    language: decodeLanguageSelection(isRecord(value) ? value.language : null),
  };
}

export function decodeVideoDetailResponse(value: unknown): { video: VideoDetailInfo } | null {
  if (!isRecord(value)) return null;
  const video = decodeVideoDetail(value.video);
  return video ? { video } : null;
}

export function decodeFolderOrder(value: unknown): FolderOrderInfo | null {
  if (!isRecord(value)) return null;
  const videos: string[] = [];
  if (Array.isArray(value.videos)) {
    for (const entry of value.videos) {
      const id = isRecord(entry) ? readNonEmptyString(entry.id) : null;
      if (id) videos.push(id);
    }
  }
  return { videos, revision: isFiniteNumber(value.revision) ? value.revision : null };
}

export function decodeMoveUndoList(value: unknown): MoveUndoInfo[] | null {
  if (!isRecord(value)) return null;
  const undos: MoveUndoInfo[] = [];
  const rawList = Array.isArray(value.undos) ? value.undos : [];
  for (const entry of rawList) {
    if (!isRecord(entry)) continue;
    const id = readNonEmptyString(entry.id);
    if (!id) continue;
    undos.push({
      id,
      videoCount: readCount(entry.video_count),
      createdAt: readString(entry.created_at),
      expiresAt: readString(entry.expires_at),
    });
  }
  return undos;
}

export function decodeFolderDeleteResult(value: unknown): FolderDeleteResultInfo | null {
  if (!isRecord(value)) return null;
  return {
    name: readString(value.name),
    videoCount: readCount(value.video_count),
  };
}

/** Legacy AppFolderResponse (app.ts:187-189): `{ folder }` mutation replies. */
export function decodeFolderResponse(value: unknown): { folder: FolderListItem } | null {
  if (!isRecord(value)) return null;
  const folder = decodeFolderListItem(value.folder);
  return folder ? { folder } : null;
}

/* ── W08 (上傳、匯入、處理工作) — wire shapes verbatim from app.ts ──────── */

/** Legacy `{ upload: AppUploadInfo }` replies (app.ts:26-28 AppUploadStatus). */
export function decodeUploadStatus(value: unknown): UploadInfo | null {
  if (!isRecord(value)) return null;
  return decodeUploadInfo(value.upload);
}

/** Legacy AppJobCheckpoint (app.ts:211-214). */
export interface JobCheckpointInfo {
  embedVideo: string | null;
  translationPreviewId: string | null;
}

/** AppJob (app.ts:216-233) plus the checkpoint fields the job rows read. */
export interface JobDetailInfo extends JobInfo {
  checkpoint: JobCheckpointInfo | null;
}

export function decodeJobDetail(value: unknown): JobDetailInfo | null {
  const base = decodeJobInfo(value);
  if (!base) return null;
  const raw = isRecord(value) && isRecord(value.checkpoint) ? value.checkpoint : null;
  return {
    ...base,
    checkpoint: raw
      ? {
          embedVideo: readNonEmptyString(raw.embed_video),
          translationPreviewId: readNonEmptyString(raw.translation_preview_id),
        }
      : null,
  };
}

/** Legacy AppJobList (app.ts:178-180): a missing `jobs` list reads as empty. */
export function decodeJobListResult(value: unknown): { jobs: JobDetailInfo[] } | null {
  if (!isRecord(value)) return null;
  const jobs = Array.isArray(value.jobs)
    ? value.jobs.map(decodeJobDetail).filter((item): item is JobDetailInfo => item !== null)
    : [];
  return { jobs };
}

/** Legacy `{ job: AppJob | null }` replies decoded with full job detail (W09). */
export function decodeJobDetailResponse(value: unknown): { job: JobDetailInfo | null } | null {
  if (!isRecord(value)) return null;
  return { job: value.job === null || value.job === undefined ? null : decodeJobDetail(value.job) };
}

/** Legacy AppTranslationPreviewItem (app.ts:322-328) — wire keys verbatim. */
export interface TranslationPreviewItemInfo {
  startMs: number;
  endMs: number;
  sourceText: string;
  currentText: string | null;
  candidateText: string;
}

/** Legacy AppTranslationPreview (app.ts:330-336). */
export interface TranslationPreviewInfo {
  id: string;
  videoId: string;
  baseRevision: number;
  stale: boolean;
  items: TranslationPreviewItemInfo[];
}

function decodeTranslationPreviewItem(value: unknown): TranslationPreviewItemInfo | null {
  if (!isRecord(value)) return null;
  return {
    startMs: readMillis(value.start_ms),
    endMs: readMillis(value.end_ms),
    sourceText: readString(value.source_text),
    currentText: readOptionalString(value.current_text),
    candidateText: readString(value.candidate_text),
  };
}

/** Legacy AppTranslationPreviewResponse `{ preview }` (app.ts:338-340). */
export function decodeTranslationPreview(value: unknown): TranslationPreviewInfo | null {
  if (!isRecord(value) || !isRecord(value.preview)) return null;
  const raw = value.preview;
  const id = readNonEmptyString(raw.id);
  const videoId = readNonEmptyString(raw.video_id);
  if (!id || !videoId) return null;
  const rows = Array.isArray(value.comparison_items) ? value.comparison_items : raw.items;
  const items = Array.isArray(rows)
    ? rows.map(decodeTranslationPreviewItem).filter((item): item is TranslationPreviewItemInfo => item !== null)
    : [];
  return {
    id,
    videoId,
    baseRevision: readFiniteNumber(raw.base_revision) ?? 0,
    stale: readBoolean(raw.stale),
    items,
  };
}

/** Legacy AppUploadResult (app.ts:39-42): `{ video, job }` from the complete endpoint. */
export interface UploadCompleteInfo {
  video: VideoDetailInfo;
  job: JobDetailInfo | null;
}

export function decodeUploadCompleteResult(value: unknown): UploadCompleteInfo | null {
  if (!isRecord(value)) return null;
  const video = decodeVideoDetail(value.video);
  if (!video) return null;
  const job = value.job === null || value.job === undefined ? null : decodeJobDetail(value.job);
  return { video, job };
}

/** Legacy AppPlaylistEntry (app.ts:536-543). `id` keeps the server's string form. */
export interface PlaylistEntryInfo {
  id: string;
  title: string;
  thumbnailUrl: string | null;
  durationMs: number | null;
  position: number | null;
  reason: string | null;
}

/** Legacy AppPlaylistPreview (app.ts:545-552). */
export interface PlaylistPreviewInfo {
  previewId: string | null;
  playlistTitle: string | null;
  entries: PlaylistEntryInfo[];
  skippedEntries: PlaylistEntryInfo[];
  skippedCount: number;
  totalCount: number | null;
  truncated: boolean;
  expiresAt: string | null;
}

/** Legacy AppUrlImportResult (app.ts:564-566): preview fields + optional video. */
export interface UrlImportResultInfo extends PlaylistPreviewInfo {
  video: VideoListItem | null;
}

export type DownloadResolution = "highest" | "2160p" | "1440p" | "1080p" | "720p" | "480p" | "360p";
export type ImportResolutionChoice = DownloadResolution | number;

export function decodeSourceResolutions(value: unknown): number[] | null {
  if (!isRecord(value) || !Array.isArray(value.resolutions)) return null;
  const resolutions: number[] = [];
  for (const edge of value.resolutions as unknown[]) {
    if (typeof edge !== "number" || !Number.isSafeInteger(edge) || edge <= 0) return null;
    resolutions.push(edge);
  }
  return [...new Set(resolutions)].sort((a, b) => b - a);
}

/** Legacy AppPlaylistConfirmResult (app.ts:568-571). */
export interface ImportConfirmResultInfo {
  videos: VideoListItem[];
  importedCount: number | null;
  skippedCount: number | null;
}

/** Legacy AppLanguageChoice (app.ts:118-121): the `{ mode, ids }` wire contract. */
export interface LanguageChoice {
  mode: "auto" | "fixed" | "candidates";
  ids: string[];
}

/** Legacy AppLanguage (app.ts:468-472). */
export interface LanguageInfo {
  id: string;
  code: string;
  label: string;
}

/** Legacy AppLanguageCatalogue (app.ts:474-477). */
export interface LanguageCatalogueInfo {
  languages: LanguageInfo[];
  maxCandidates: number | null;
}

function decodePlaylistEntry(value: unknown): PlaylistEntryInfo | null {
  if (!isRecord(value)) return null;
  const rawId = value.id;
  const id = isString(rawId) ? rawId : isFiniteNumber(rawId) ? String(rawId) : "";
  return {
    id,
    title: readString(value.title),
    thumbnailUrl: readOptionalString(value.thumbnail_url),
    durationMs: readFiniteNumber(value.duration_ms),
    position: readFiniteNumber(value.position),
    reason: readOptionalString(value.reason),
  };
}

function decodePlaylistEntryList(value: unknown): PlaylistEntryInfo[] {
  return Array.isArray(value)
    ? value.map(decodePlaylistEntry).filter((item): item is PlaylistEntryInfo => item !== null)
    : [];
}

function readPlaylistPreviewFields(value: Record<string, unknown>): PlaylistPreviewInfo {
  return {
    previewId: readNonEmptyString(value.preview_id),
    playlistTitle: readOptionalString(value.playlist_title),
    entries: decodePlaylistEntryList(value.entries),
    skippedEntries: decodePlaylistEntryList(value.skipped_entries),
    skippedCount: readCount(value.skipped_count),
    totalCount: readFiniteNumber(value.total_count),
    truncated: readBoolean(value.truncated),
    expiresAt: readOptionalString(value.expires_at),
  };
}

export function decodePlaylistPreview(value: unknown): PlaylistPreviewInfo | null {
  if (!isRecord(value)) return null;
  return readPlaylistPreviewFields(value);
}

export function decodeUrlImportResult(value: unknown): UrlImportResultInfo | null {
  if (!isRecord(value)) return null;
  return {
    ...readPlaylistPreviewFields(value),
    video: decodeVideoListItem(value.video),
  };
}

export function decodeImportConfirmResult(value: unknown): ImportConfirmResultInfo | null {
  if (!isRecord(value)) return null;
  const videos = Array.isArray(value.videos)
    ? value.videos.map(decodeVideoListItem).filter((item): item is VideoListItem => item !== null)
    : [];
  const importedCount = readFiniteNumber(value.imported_count);
  if (videos.length === 0 && !(importedCount && importedCount > 0)) return null;
  return {
    videos,
    importedCount,
    skippedCount: readFiniteNumber(value.skipped_count),
  };
}

export function decodeLanguageCatalogue(value: unknown): LanguageCatalogueInfo | null {
  if (!isRecord(value)) return null;
  const languages = Array.isArray(value.languages)
    ? value.languages
        .map((entry): LanguageInfo | null => {
          if (!isRecord(entry)) return null;
          const id = readNonEmptyString(entry.id);
          if (!id) return null;
          return { id, code: readString(entry.code, id), label: readString(entry.label, id) };
        })
        .filter((item): item is LanguageInfo => item !== null)
    : [];
  return { languages, maxCandidates: readFiniteNumber(value.max_candidates) };
}

/* ── W09 (字幕編輯、閱讀、小節、詞庫) — wire shapes verbatim from app.ts ── */

/**
 * AppSegment (app.ts:92-99). Ids keep the server's string form; a numeric id
 * is stringified only for keys/labels and never renumbered (1.4.4).
 */
export interface SubtitleSegmentInfo {
  id: string;
  startMs: number;
  endMs: number;
  sourceText: string;
  translatedText: string;
  speaker: string | null;
}

/** AppWordRange (app.ts:86-90). */
export interface WordRangeInfo {
  segmentId: string;
  wordStart: number;
  wordEnd: number;
}

/** AppTranslationCue (app.ts:101-108). */
export interface TranslationCueInfo {
  id: string;
  startMs: number;
  endMs: number;
  text: string;
  sourceText?: string;
  sourceSegmentIds: string[];
  sourceWordRanges: WordRangeInfo[];
}

/** AppGlossaryTerm (app.ts:74-77) — literal terms, never regex (E08). */
export interface GlossaryTermInfo {
  source: string;
  target: string;
}

/**
 * AppVideoSettings (app.ts:79-84): one flat wire object mixing the four
 * behaviour keys with the server-schema style values. The flat `values` record
 * is passed to the captions engine verbatim (engine `CaptionsSettings` shape);
 * `glossary` is the per-video term list.
 */
export interface VideoSettingsInfo {
  values: Record<string, string | number | boolean | null | undefined>;
  captionFormat: string | null;
  captionMode: string | null;
  captionLanguageOverride: string | null;
  glossary: GlossaryTermInfo[];
}

/** AppLanguageSelection (app.ts:110-116) — display-side detection info. */
export interface LanguageSelectionInfo {
  mode: string | null;
  ids: string[];
  detected: string | null;
  detectedLabel: string | null;
  mismatch: boolean;
}

/** AppSubtitleRevisionDetail (app.ts:264-266) — revision content for compare. */
export interface SubtitleRevisionDetailInfo extends SubtitleRevisionInfo {
  segments: SubtitleSegmentInfo[];
}

/** AppSubtitleRevisionList (app.ts:268-271). */
export interface SubtitleRevisionListInfo {
  revisions: SubtitleRevisionInfo[];
  currentRevision: number | null;
}

/** AppBatchOperation (app.ts:574-582) input (wire keys built by the client). */
export interface SubtitleBatchOperation {
  type: "replace";
  find: string;
  replace: string;
  field: string;
  caseSensitive: boolean;
  /** Sent exactly like legacy: the search op carries it; literal ops omit it. */
  regex?: boolean;
  limit?: number;
}

/** AppCueOperation (app.ts:584-588) input: merge/delete one cue per revision. */
export type SubtitleCueOperation =
  | { type: "merge"; ids: string[] }
  | { type: "delete"; id: string }
  | { type: "set_text"; id: string; sourceText: string };

/** AppSubtitleBatchChange (app.ts:277-282). */
export interface SubtitleBatchChangeInfo {
  type: string;
  pieces: boolean;
  before: number | null;
  after: number | null;
}

/** AppSubtitleBatchPreview (app.ts:284-290). */
export interface SubtitleBatchPreviewInfo {
  segments: SubtitleSegmentInfo[];
  summary: string;
  conflict: boolean;
  revision: number | null;
  changes: SubtitleBatchChangeInfo[];
}

/** AppSubtitleBatchResult (app.ts:292-298). */
export interface SubtitleBatchResultInfo {
  captionTimeline?: VideoDetailInfo["captionTimeline"];
  applied: boolean;
  segments: SubtitleSegmentInfo[];
  translationCues: TranslationCueInfo[] | null;
  summary: string;
  revision: number;
}

/** AppTranscriptImportResult (app.ts:312-314). */
export interface TranscriptImportResultInfo {
  count: number;
}

/** AppTranscriptSaveResponse (app.ts:316-320). */
export interface TranscriptSaveResultInfo {
  segment: SubtitleSegmentInfo;
  segments?: SubtitleSegmentInfo[];
  translationCues: TranslationCueInfo[] | null;
  captionTimeline?: VideoDetailInfo["captionTimeline"];
  revision: number | null;
}

/** AppTranslationCueMutation (app.ts:300-305) input. */
export interface TranslationCueMutation {
  cueIds?: Array<string>;
  firstText?: string;
  secondText?: string;
  splitAtMs?: number;
}

/** AppTranslationCueResponse (app.ts:307-310). */
export interface TranslationCueResultInfo {
  segments?: SubtitleSegmentInfo[];
  translationCues: TranslationCueInfo[] | null;
  captionTimeline?: VideoDetailInfo["captionTimeline"];
  revision: number | null;
}

/** AppSubtitleLayoutPolicy (app.ts:619-625). */
export interface SubtitleLayoutPolicyInfo {
  maxWidth: number;
  maxLines: number;
  maxTotalLines: number;
  keepManualBreaks: boolean;
  protectFormatTags: boolean;
}

/** AppSubtitleLayoutDraft (app.ts:627-632) — the preview/apply request body. */
export interface SubtitleLayoutDraftInfo {
  policy: SubtitleLayoutPolicyInfo;
  languageMode: string;
  baseSubtitleRevision: number;
  contentHash?: string;
}

/**
 * AppSubtitleLayoutPayload (app.ts:596-607). Layout rows keep the engine's
 * `CaptionsLayoutItem` shape verbatim (snake_case, engine-owned normalisation).
 */
export interface SubtitleLayoutPayloadInfo {
  preview: SubtitleLayoutPayloadInfo | null;
  active: CaptionsLayoutItem | null;
  layouts: CaptionsLayoutItem[];
  currentRevision: number | null;
  contentHash: string;
  warnings: string[];
  reasons: string[];
  languageMode: string | null;
}

/** AppSubtitleLayoutNormalised (app.ts:609-617). */
export interface SubtitleLayoutNormalisedInfo {
  currentRevision: number | null;
  contentHash: string;
  active: CaptionsLayoutItem | null;
  layouts: CaptionsLayoutItem[];
  warnings: string[];
  reasons: string[];
  preview: SubtitleLayoutPayloadInfo | null;
}

/** AppReadingDocument (app.ts:420-426). */
export interface ReadingDocumentInfo {
  kind: string;
  title: string;
  available: boolean;
  body: string;
  formatError: boolean;
  speechRevision?: string;
}

/** AppReadingResponse (app.ts:435-440) + AppReadingStatus (app.ts:428-433). */
export interface ReadingInfo {
  documents: ReadingDocumentInfo[];
  revision: number;
  needsUpdate: boolean;
  staleKinds: string[];
  invalidFormatKinds: string[];
  speechProviders?: string[];
  speechVoiceChoices?: boolean;
  savedSpeech?: boolean;
}

/** AppLexiconEntry / AppCorrectionRule (app.ts:443-460) — literal text only. */
export interface LexiconEntryInfo {
  source: string;
  target: string;
  note?: string;
}

/** AppLexicon (app.ts:449-454). */
export interface LexiconInfo {
  entries: LexiconEntryInfo[];
  revision: number;
  limit: number;
  maxSourceLength: number;
}

/** AppCorrectionLexiconPayload (app.ts:462-467). */
export interface CorrectionLexiconInfo {
  entries: LexiconEntryInfo[];
  revision: number;
  limit: number;
  maxFieldLength: number;
}

/** chapters.ts ChapterPayload/ChapterEntry (chapters.ts:6-25) — ms keys verbatim. */
export interface ChapterEntryInfo {
  id: string | null;
  title: string;
  points: string[];
  startMs: number;
  endMs: number;
}

export interface ChapterInfo {
  /**
   * Optimistic-lock token — the server's non-negative revision integer
   * (`chapters.Revision` refuses anything else), passed back verbatim as
   * `expected_revision` (never reinterpreted).
   */
  revision: number;
  videoId: string | null;
  enabled: boolean;
  needsUpdate: boolean;
  chapters: ChapterEntryInfo[];
}

/** Extra `/api/config` fields the study panels consume (app.ts:60-72). */
export interface WorkspaceConfigInfo extends AppConfigInfo {
  captionStyle: CaptionsStyleSchemaSource | null;
}

/* ── W10 Ask AI (app.ts AppChatSource…AppAskResponse, :342-426) ──────────── */

/** AppChatSource (app.ts:342-347) — a cited transcript moment (ms verbatim). */
export interface AskChatSourceInfo {
  startMs: number;
  sourceText: string;
  translatedText: string;
}

/** AppChatWebSource (app.ts:348-352) — legacy `url || link` + `title` fallback. */
export interface AskChatWebSourceInfo {
  url: string | null;
  title: string;
}

/** AppChatContext (app.ts:354-359) — the question's fixed moment + frame. */
export interface AskChatContextInfo {
  snapshotTimeMs: number | null;
  frameStatus: string;
  frameAttachment: boolean;
  /** Validated captured data-URL only (app.ts:3586); "" renders no thumbnail. */
  frameThumbnail: string;
}

/** AppChatModelInfo (app.ts:361-363) — the model name is kept (V03). */
export interface AskChatModelInfo {
  modelId: string;
}

/**
 * AppChatUsage (app.ts:365-367) — carried for history round-trip only; the
 * viewer UI never renders usage/token numbers (V03, app.ts:3384-3396).
 */
export type AskChatUsageInfo = Record<string, unknown>;

/** AppChatMetadata (app.ts:369-372). */
export interface AskChatMetadataInfo {
  model: AskChatModelInfo | null;
  usage: AskChatUsageInfo | null;
}

/** AppChatMessage (app.ts:374-381) + the raw record kept for `history` (Q08). */
export interface AskChatMessageInfo {
  role: string;
  content: string;
  sources: AskChatSourceInfo[];
  webSources: AskChatWebSourceInfo[];
  context: AskChatContextInfo;
  metadata: AskChatMetadataInfo;
  /** The wire object echoed into `history` verbatim (app.ts:3767 `slice(-10)`). */
  wire: Record<string, unknown>;
}

/** Raw wire pieces kept so synthesised turns round-trip like legacy (:3788-3794). */
export interface AskResponseRawPieces {
  sources: readonly unknown[];
  webSources: readonly unknown[];
  context: Record<string, unknown> | null;
  model: Record<string, unknown> | null;
  usage: Record<string, unknown> | null;
}

/** AppAskResponse (app.ts:392-402). */
export interface AskResponseInfo {
  cancelled: boolean;
  answer: string;
  notice: string;
  sources: AskChatSourceInfo[];
  webSources: AskChatWebSourceInfo[];
  context: AskChatContextInfo;
  model: AskChatModelInfo | null;
  usage: AskChatUsageInfo | null;
  messages: AskChatMessageInfo[];
  raw: AskResponseRawPieces;
}

/** AppChatHistoryResponse (app.ts:404-406). */
export interface AskHistoryInfo {
  messages: AskChatMessageInfo[];
}

/**
 * app.ts:3586 / :4329 — only a captured jpeg/png base64 data URL may render as
 * a frame thumbnail; any remote/odd URL stays out of the DOM (Q11).
 */
export const ASK_FRAME_THUMBNAIL_PATTERN = /^data:image\/(?:jpeg|png);base64,[A-Za-z0-9+/]+={0,2}$/;

export function askFrameThumbnail(value: unknown): string {
  return isString(value) && ASK_FRAME_THUMBNAIL_PATTERN.test(value) ? value : "";
}

/** AppChatContext decode (app.ts:354-359); the thumbnail is validated (Q11). */
export function decodeAskChatContext(value: unknown): AskChatContextInfo {
  const record = isRecord(value) ? value : {};
  return {
    snapshotTimeMs: readFiniteNumber(record.snapshot_time_ms),
    frameStatus: readString(record.frame_status),
    frameAttachment: readBoolean(record.frame_attachment),
    frameThumbnail: askFrameThumbnail(record.frame_thumbnail),
  };
}

/** AppChatSource decode (app.ts:342-347). */
export function decodeAskChatSource(value: unknown): AskChatSourceInfo | null {
  if (!isRecord(value)) return null;
  const startMs = readFiniteNumber(value.start_ms);
  if (startMs === null) return null;
  return {
    startMs,
    sourceText: readString(value.source_text),
    translatedText: readString(value.translated_text),
  };
}

/** AppChatWebSource decode (app.ts:348-352): `url || link`, `title` fallback. */
export function decodeAskChatWebSource(value: unknown): AskChatWebSourceInfo | null {
  if (!isRecord(value)) return null;
  const url = readOptionalString(value.url) ?? readOptionalString(value.link);
  const title = readOptionalString(value.title) ?? url;
  // `title` falls back to `url`, so it is null only when both are null — the
  // legacy `url === null && title === null` guard is this check verbatim.
  if (title === null) return null;
  return { url, title };
}

function decodeAskChatSources(value: unknown): AskChatSourceInfo[] {
  return Array.isArray(value)
    ? value.map(decodeAskChatSource).filter((item): item is AskChatSourceInfo => item !== null)
    : [];
}

function decodeAskChatWebSources(value: unknown): AskChatWebSourceInfo[] {
  return Array.isArray(value)
    ? value.map(decodeAskChatWebSource).filter((item): item is AskChatWebSourceInfo => item !== null)
    : [];
}

/** AppChatModelInfo + AppChatUsage (app.ts:361-367) — names kept, counts hidden. */
export function decodeAskChatMetadata(value: unknown): AskChatMetadataInfo {
  const record = isRecord(value) ? value : {};
  const model = isRecord(record.model) ? record.model : null;
  const usage = isRecord(record.usage) ? record.usage : null;
  return {
    model: model ? { modelId: readString(model.model_id) } : null,
    usage,
  };
}

/** AppChatMessage decode; `wire` keeps the original record for `history`. */
export function decodeAskChatMessage(value: unknown): AskChatMessageInfo | null {
  if (!isRecord(value)) return null;
  return {
    role: readString(value.role),
    content: readString(value.content),
    sources: decodeAskChatSources(value.sources),
    webSources: decodeAskChatWebSources(value.web_sources),
    context: decodeAskChatContext(value.context),
    metadata: decodeAskChatMetadata(value.metadata),
    wire: value,
  };
}

export function decodeAskChatMessages(value: unknown): AskChatMessageInfo[] {
  return Array.isArray(value)
    ? value.map(decodeAskChatMessage).filter((item): item is AskChatMessageInfo => item !== null)
    : [];
}

/** AppAskResponse decode (app.ts:392-402) with raw pieces for history. */
export function decodeAskResponse(value: unknown): AskResponseInfo | null {
  if (!isRecord(value)) return null;
  return {
    cancelled: readBoolean(value.cancelled),
    answer: readString(value.answer),
    notice: readString(value.notice),
    sources: decodeAskChatSources(value.sources),
    webSources: decodeAskChatWebSources(value.web_sources),
    context: decodeAskChatContext(value.context),
    model: isRecord(value.model) ? { modelId: readString(value.model.model_id) } : null,
    usage: isRecord(value.usage) ? value.usage : null,
    messages: decodeAskChatMessages(value.messages),
    raw: {
      sources: Array.isArray(value.sources) ? value.sources : [],
      webSources: Array.isArray(value.web_sources) ? value.web_sources : [],
      context: isRecord(value.context) ? value.context : null,
      model: isRecord(value.model) ? value.model : null,
      usage: isRecord(value.usage) ? value.usage : null,
    },
  };
}

/** AppChatHistoryResponse decode (app.ts:404-406). */
export function decodeAskHistory(value: unknown): AskHistoryInfo | null {
  if (!isRecord(value)) return null;
  return { messages: decodeAskChatMessages(value.messages) };
}

/** 段落與字幕的編號在 API 裡是數字，前端一律當字串比對。 */
export function readIdString(value: unknown): string | null {
  if (isString(value) && value.length > 0) return value;
  return isFiniteNumber(value) ? String(value) : null;
}

export function decodeSubtitleSegment(value: unknown): SubtitleSegmentInfo | null {
  if (!isRecord(value)) return null;
  const id = readIdString(value.id);
  if (id === null) return null;
  return {
    id,
    startMs: readMillis(value.start_ms),
    endMs: readMillis(value.end_ms),
    sourceText: readString(value.source_text),
    translatedText: readString(value.translated_text),
    speaker: readOptionalString(value.speaker),
  };
}

export function decodeSubtitleSegments(value: unknown): SubtitleSegmentInfo[] {
  return Array.isArray(value)
    ? value.map(decodeSubtitleSegment).filter((item): item is SubtitleSegmentInfo => item !== null)
    : [];
}

export function decodeTranslationCue(value: unknown): TranslationCueInfo | null {
  if (!isRecord(value)) return null;
  const id = readIdString(value.id);
  if (id === null) return null;
  const sourceSegmentIds: string[] = [];
  const sourceWordRanges: WordRangeInfo[] = [];
  if (Array.isArray(value.source_segment_ids)) {
    for (const entry of value.source_segment_ids) {
      const sourceId = readIdString(entry);
      if (sourceId !== null) sourceSegmentIds.push(sourceId);
    }
  }
  if (Array.isArray(value.source_word_ranges)) {
    for (const entry of value.source_word_ranges) {
      if (!isRecord(entry)) continue;
      const segmentId = readIdString(entry.segment_id);
      if (segmentId === null) continue;
      sourceWordRanges.push({
        segmentId,
        wordStart: readCount(entry.word_start),
        wordEnd: readCount(entry.word_end),
      });
    }
  }
  const sourceText = readOptionalString(value.source_text);
  return {
    id,
    startMs: readMillis(value.start_ms),
    endMs: readMillis(value.end_ms),
    text: readString(value.text),
    ...(sourceText ? { sourceText } : {}),
    sourceSegmentIds,
    sourceWordRanges,
  };
}

export function decodeTranslationCues(value: unknown): TranslationCueInfo[] {
  return Array.isArray(value)
    ? value.map(decodeTranslationCue).filter((item): item is TranslationCueInfo => item !== null)
    : [];
}

export function decodeGlossaryTerms(value: unknown): GlossaryTermInfo[] {
  if (!Array.isArray(value)) return [];
  const terms: GlossaryTermInfo[] = [];
  for (const entry of value) {
    if (!isRecord(entry)) continue;
    const source = readString(entry.source).trim();
    const target = readString(entry.target).trim();
    if (source && target) terms.push({ source, target });
  }
  return terms;
}

const SETTINGS_STYLE_KEYS_SKIP = new Set(["caption_format", "caption_mode", "caption_language_override", "glossary"]);

export function decodeVideoSettings(value: unknown): VideoSettingsInfo {
  const values: Record<string, string | number | boolean | null | undefined> = {};
  if (isRecord(value)) {
    for (const [key, raw] of Object.entries(value)) {
      if (SETTINGS_STYLE_KEYS_SKIP.has(key)) continue;
      if (isString(raw) || isBoolean(raw) || isFiniteNumber(raw) || raw === null) values[key] = raw;
    }
  }
  const record = isRecord(value) ? value : {};
  return {
    values,
    captionFormat: readOptionalString(record.caption_format),
    captionMode: readOptionalString(record.caption_mode),
    captionLanguageOverride: readOptionalString(record.caption_language_override),
    glossary: decodeGlossaryTerms(record.glossary),
  };
}

/** Wire round-trip: the flat legacy settings object (app.ts settingsFromForm). */
export function encodeVideoSettings(settings: VideoSettingsInfo): Record<string, unknown> {
  const body: Record<string, unknown> = { ...settings.values };
  if (settings.captionFormat !== null) body.caption_format = settings.captionFormat;
  if (settings.captionMode !== null) body.caption_mode = settings.captionMode;
  if (settings.captionLanguageOverride !== null) body.caption_language_override = settings.captionLanguageOverride;
  body.glossary = settings.glossary.map((term) => ({ source: term.source, target: term.target }));
  return body;
}

/** The engine's open settings view (snake_case keys, glossary kept out). */
export function settingsForEngine(settings: VideoSettingsInfo): Record<string, string | number | boolean | null | undefined> {
  const flat: Record<string, string | number | boolean | null | undefined> = { ...settings.values };
  if (settings.captionFormat !== null) flat.caption_format = settings.captionFormat;
  if (settings.captionMode !== null) flat.caption_mode = settings.captionMode;
  if (settings.captionLanguageOverride !== null) flat.caption_language_override = settings.captionLanguageOverride;
  return flat;
}

export function decodeLanguageSelection(value: unknown): LanguageSelectionInfo {
  const record = isRecord(value) ? value : {};
  return {
    mode: readOptionalString(record.mode),
    ids: readStringList(record.ids),
    detected: readOptionalString(record.detected),
    detectedLabel: readOptionalString(record.detected_label),
    mismatch: readBoolean(record.mismatch),
  };
}

export function decodeSubtitleRevisionDetail(value: unknown): SubtitleRevisionDetailInfo | null {
  const base = decodeSubtitleRevision(value);
  if (!base) return null;
  return { ...base, segments: decodeSubtitleSegments(isRecord(value) ? value.segments : null) };
}

export function decodeSubtitleRevisionDetailResponse(value: unknown): { revision: SubtitleRevisionDetailInfo | null } | null {
  if (!isRecord(value)) return null;
  return { revision: decodeSubtitleRevisionDetail(value.revision) };
}

export function decodeSubtitleRevisionList(value: unknown): SubtitleRevisionListInfo | null {
  if (!isRecord(value)) return null;
  const revisions = Array.isArray(value.revisions)
    ? value.revisions.map(decodeSubtitleRevision).filter((item): item is SubtitleRevisionInfo => item !== null)
    : [];
  return { revisions, currentRevision: readFiniteNumber(value.current_revision) };
}

function decodeBatchChange(value: unknown): SubtitleBatchChangeInfo | null {
  if (!isRecord(value)) return null;
  return {
    type: readString(value.type),
    pieces: readBoolean(value.pieces),
    before: readFiniteNumber(value.before),
    after: readFiniteNumber(value.after),
  };
}

export function decodeSubtitleBatchPreview(value: unknown): SubtitleBatchPreviewInfo | null {
  if (!isRecord(value)) return null;
  return {
    segments: decodeSubtitleSegments(value.segments),
    summary: readString(value.summary),
    conflict: readBoolean(value.conflict),
    revision: readFiniteNumber(value.revision),
    changes: Array.isArray(value.changes)
      ? value.changes.map(decodeBatchChange).filter((item): item is SubtitleBatchChangeInfo => item !== null)
      : [],
  };
}

export function decodeSubtitleBatchResult(value: unknown): SubtitleBatchResultInfo | null {
  if (!isRecord(value)) return null;
  const revision = readFiniteNumber(value.revision);
  if (revision === null) return null;
  return {
    applied: readBoolean(value.applied),
    ...decodeCaptionTimeline(value.caption_timeline),
    segments: decodeSubtitleSegments(value.segments),
    translationCues: Array.isArray(value.translation_cues) ? decodeTranslationCues(value.translation_cues) : null,
    summary: readString(value.summary),
    revision,
  };
}

export function decodeTranscriptImportResult(value: unknown): TranscriptImportResultInfo | null {
  if (!isRecord(value)) return null;
  return { count: readCount(value.count) };
}

export function decodeTranscriptSaveResult(value: unknown): TranscriptSaveResultInfo | null {
  if (!isRecord(value)) return null;
  const segment = decodeSubtitleSegment(value.segment);
  if (!segment) return null;
  return {
    segment,
    ...decodeCaptionTimeline(value.caption_timeline),
    ...(Array.isArray(value.segments) ? { segments: decodeSubtitleSegments(value.segments) } : {}),
    translationCues: Array.isArray(value.translation_cues) ? decodeTranslationCues(value.translation_cues) : null,
    revision: readFiniteNumber(value.revision),
  };
}

export function decodeTranslationCueResult(value: unknown): TranslationCueResultInfo | null {
  if (!isRecord(value)) return null;
  return {
    ...decodeCaptionTimeline(value.caption_timeline),
    ...(Array.isArray(value.segments) ? { segments: decodeSubtitleSegments(value.segments) } : {}),
    translationCues: Array.isArray(value.translation_cues) ? decodeTranslationCues(value.translation_cues) : null,
    revision: readFiniteNumber(value.revision),
  };
}

/** Copy an open layout row without asserting its shape (index signature only). */
function asLayoutItem(value: Record<string, unknown>): CaptionsLayoutItem {
  const item: CaptionsLayoutItem = {};
  for (const [key, raw] of Object.entries(value)) item[key] = raw;
  return item;
}

export function decodeSubtitleLayoutPayload(value: unknown): SubtitleLayoutPayloadInfo {
  const record = isRecord(value) ? value : {};
  const nested = isRecord(record.preview) ? record.preview : null;
  const activeRaw = record.active ?? (isRecord(record.layout) ? record.layout.active : undefined) ?? nested?.active;
  const layoutsRaw = Array.isArray(record.layouts) ? record.layouts
    : nested && Array.isArray(nested.layouts) ? nested.layouts
      : layoutItemsOf(record);
  const currentRevision = readFiniteNumber(record.current_revision)
    ?? readFiniteNumber(nested?.current_revision)
    ?? readFiniteNumber(record.base_subtitle_revision);
  return {
    preview: nested ? decodeSubtitleLayoutPayload(nested) : null,
    active: isRecord(activeRaw) ? asLayoutItem(activeRaw) : null,
    layouts: layoutsRaw.filter(isRecord).map(asLayoutItem),
    currentRevision,
    contentHash: readString(record.content_hash ?? nested?.content_hash),
    warnings: readStringList(record.warnings ?? nested?.warnings),
    reasons: readStringList(record.reasons ?? nested?.reasons),
    languageMode: readOptionalString(record.language_mode),
  };
}

/**
 * Legacy `subtitleLayoutItems` (app.ts:1075-1077) delegates the tolerant row
 * extraction to `VidoraCaptions.layoutItems`; the raw arrays are all this
 * decoder needs, and the engine helper stays the fallback at the store layer.
 */
function layoutItemsOf(record: Record<string, unknown>): unknown[] {
  for (const key of ["layouts", "layout_results", "results", "cues", "segments", "items"]) {
    if (Array.isArray(record[key])) return record[key] as unknown[];
  }
  return [];
}

export function decodeSubtitleLayoutPair(
  collectionPayload: unknown,
  activePayload: unknown,
): { collection: SubtitleLayoutNormalisedInfo; active: SubtitleLayoutNormalisedInfo } {
  return {
    collection: normaliseSubtitleLayoutPayload(collectionPayload),
    active: normaliseSubtitleLayoutPayload(activePayload),
  };
}

/** Legacy normaliseSubtitleLayoutPayload (app.ts:1079-1095) minus the engine fallback. */
export function normaliseSubtitleLayoutPayload(payload: unknown): SubtitleLayoutNormalisedInfo {
  const decoded = decodeSubtitleLayoutPayload(payload);
  const layouts = decoded.layouts.length
    ? decoded.layouts
    : layoutItemsOf(isRecord(payload) ? payload : {}).filter(isRecord).map(asLayoutItem);
  return {
    currentRevision: decoded.currentRevision,
    contentHash: decoded.contentHash,
    active: decoded.active,
    layouts,
    warnings: decoded.warnings,
    reasons: decoded.reasons,
    preview: decoded.preview ?? (layouts.length ? decoded : null),
  };
}

export function decodeReadingInfo(value: unknown): ReadingInfo | null {
  if (!isRecord(value)) return null;
  const documents = Array.isArray(value.documents)
    ? value.documents
        .map((entry): ReadingDocumentInfo | null => {
          if (!isRecord(entry)) return null;
          const kind = readNonEmptyString(entry.kind);
          if (!kind) return null;
          const speechRevision = readNonEmptyString(entry.speech_revision);
          return {
            kind,
            title: readString(entry.title, kind),
            available: readBoolean(entry.available),
            body: readString(entry.body),
            formatError: readBoolean(entry.format_error),
            ...(speechRevision ? { speechRevision } : {}),
          };
        })
        .filter((item): item is ReadingDocumentInfo => item !== null)
    : [];
  return {
    documents,
    revision: readCount(value.revision),
    needsUpdate: readBoolean(value.needs_update),
    staleKinds: readStringList(value.stale_kinds),
    invalidFormatKinds: readStringList(value.invalid_format_kinds),
    ...(Array.isArray(value.speech_providers) ? { speechProviders: readStringList(value.speech_providers) } : {}),
    ...(value.speech_voice_choices === true ? { speechVoiceChoices: true } : {}),
    ...(value.saved_speech === true ? { savedSpeech: true } : {}),
  };
}

function decodeLexiconEntries(value: unknown): LexiconEntryInfo[] {
  if (!Array.isArray(value)) return [];
  const entries: LexiconEntryInfo[] = [];
  for (const entry of value) {
    if (!isRecord(entry)) continue;
    const source = readString(entry.source);
    const target = readString(entry.target);
    const note = readOptionalString(entry.note);
    entries.push(note === null ? { source, target } : { source, target, note });
  }
  return entries;
}

export function decodeLexiconInfo(value: unknown): LexiconInfo | null {
  if (!isRecord(value)) return null;
  return {
    entries: decodeLexiconEntries(value.entries),
    revision: readCount(value.revision),
    limit: readCount(value.limit),
    maxSourceLength: readCount(value.max_source_length),
  };
}

/** Flatten grouped spelling variants for the review wizard's undo record. */
export function decodeProofreadingDictionary(value: unknown): CorrectionLexiconInfo | null {
  if (!isRecord(value) || value.kind !== "proofreading" || !Array.isArray(value.entries) ||
      typeof value.revision !== "number" || !Number.isSafeInteger(value.revision)) return null;
  const entries: LexiconEntryInfo[] = [];
  for (const item of value.entries) {
    if (!isRecord(item) || typeof item.right !== "string" || !Array.isArray(item.wrong)) return null;
    for (const source of item.wrong.length ? item.wrong : [item.right]) {
      if (typeof source !== "string" || !source) return null;
      entries.push({ source, target: item.right });
    }
  }
  return { entries, revision: value.revision, limit: readCount(value.limit), maxFieldLength: readCount(value.max_field_length) };
}

export function decodeCorrectionLexiconInfo(value: unknown): CorrectionLexiconInfo | null {
  if (!isRecord(value)) return null;
  return {
    entries: decodeLexiconEntries(value.entries),
    revision: readCount(value.revision),
    limit: readCount(value.limit),
    maxFieldLength: readCount(value.max_field_length),
  };
}

export function decodeChapterEntry(value: unknown): ChapterEntryInfo | null {
  if (!isRecord(value)) return null;
  const title = readString(value.title);
  return {
    id: readIdString(value.id),
    title,
    points: readStringList(value.points),
    startMs: readMillis(value.start_ms),
    endMs: readMillis(value.end_ms),
  };
}

/**
 * chapters.ts ChapterPayload (chapters.ts:25-31). The optimistic-lock
 * `revision` must be a valid non-negative integer (`chapters.Revision` refuses
 * anything else) or the whole payload is refused (G21, like decodeUploadInfo):
 * a broken token must never reach the wire as `expected_revision`.
 */
export function decodeChapterInfo(value: unknown): ChapterInfo | null {
  if (!isRecord(value)) return null;
  const revision = readRevision(value.revision);
  if (revision === null) return null;
  return {
    revision,
    videoId: readOptionalString(value.video_id),
    enabled: readBoolean(value.enabled),
    needsUpdate: readBoolean(value.needs_update),
    chapters: Array.isArray(value.chapters)
      ? value.chapters.map(decodeChapterEntry).filter((item): item is ChapterEntryInfo => item !== null)
      : [],
  };
}

export function isWorkspaceConfigInfo(value: AppConfigInfo | null): value is WorkspaceConfigInfo {
  return value !== null && "captionStyle" in value && typeof value.captionStyle === "object";
}

/**
 * One server style-schema field (captions.ts CaptionsStyleFieldInput). Only
 * well-typed fields survive; the engine's `styleSchema()` re-validates them
 * anyway (X19: the server schema stays authoritative).
 */
function decodeCaptionStyleField(value: unknown): CaptionsStyleFieldInput | null {
  if (!isRecord(value)) return null;
  const key = readNonEmptyString(value.key);
  const type = readNonEmptyString(value.type);
  if (!key || !type) return null;
  const rawDefault = value.default;
  const choices: [string, string][] = [];
  if (Array.isArray(value.choices)) {
    for (const entry of value.choices) {
      if (Array.isArray(entry) && isString(entry[0]) && isString(entry[1])) choices.push([entry[0], entry[1]]);
    }
  }
  return {
    key,
    type,
    group: readString(value.group),
    label: readString(value.label, key),
    default: isString(rawDefault) || isBoolean(rawDefault) || isFiniteNumber(rawDefault) ? rawDefault : null,
    min: readFiniteNumber(value.min),
    max: readFiniteNumber(value.max),
    max_length: readFiniteNumber(value.max_length),
    suffix: readOptionalString(value.suffix),
    safe_name: readBoolean(value.safe_name, false) || null,
    choices,
  };
}

export function decodeWorkspaceConfigInfo(value: unknown): WorkspaceConfigInfo | null {
  const base = decodeAppConfigInfo(value);
  if (!base) return null;
  const captionStyle = isRecord(value) && isRecord(value.caption_style) ? value.caption_style : null;
  return {
    ...base,
    captionStyle: captionStyle
      ? {
          fields: Array.isArray(captionStyle.fields)
            ? captionStyle.fields.map(decodeCaptionStyleField).filter((item): item is CaptionsStyleFieldInput => item !== null)
            : null,
          groups: Array.isArray(captionStyle.groups) ? readStringList(captionStyle.groups) : null,
        }
      : null,
  };
}

export {
  APP_REVISION_PATTERN,
  decodeAppConfigInfo,
  decodeAppVersionInfo,
  decodeErrorEnvelope,
  decodeFolderListItem,
  decodeFolderListResult,
  decodeJobInfo,
  decodeJobResponse,
  decodeSessionInfo,
  decodeShareCapabilities,
  decodeShareStatusInfo,
  decodeShareViewerInfo,
  decodeSubtitleRevision,
  decodeUploadInfo,
  decodeVideoListItem,
  decodeVideoListPage,
} from "../core/dto";
export type {
  AppConfigInfo,
  AppVersionInfo,
  ErrorEnvelope,
  FolderListItem,
  FolderListResult,
  JobInfo,
  SessionInfo,
  ShareCapabilities,
  ShareStatusInfo,
  ShareViewerInfo,
  SubtitleRevisionInfo,
  UploadInfo,
  VideoListItem,
  VideoListPage,
} from "../core/dto";
