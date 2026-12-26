/**
 * Workspace (member) API client (計畫 5.3, §2.3).
 *
 * Authorization context: the logged-in member workspace (`/api/*`,
 * `/auth/*`). 401 follows the existing workspace flow — hand control to the
 * login flow exactly once (app.ts:786 `window.location.assign("/login")`),
 * never loop, and never let this handler touch share (`/s/<token>/…`) calls:
 * each client owns its own requests, so a share 401 cannot be swallowed here
 * (X07). Safe reads use the bounded read retryer; mutations never do.
 */
import {
  decodeAppConfigInfo,
  decodeAskHistory,
  decodeAskResponse,
  decodeChapterInfo,
  decodeCorrectionLexiconInfo,
  decodeProofreadingDictionary,
  decodeFolderDeleteResult,
  decodeFolderListResult,
  decodeFolderOrder,
  decodeFolderResponse,
  decodeImportConfirmResult,
  decodeJobDetailResponse,
  decodeJobListResult,
  decodeJobResponse,
  decodeLanguageCatalogue,
  decodeLexiconInfo,
  decodeMoveUndoList,
  decodeReadingInfo,
  decodeSessionInfo,
  decodeSourceResolutions,
  decodeSubtitleBatchPreview,
  decodeSubtitleBatchResult,
  decodeSubtitleLayoutPair,
  decodeSubtitleLayoutPayload,
  decodeSubtitleRevisionDetailResponse,
  decodeSubtitleRevisionList,
  decodeTranscriptImportResult,
  decodeTranscriptSaveResult,
  decodeTranslationCueResult,
  decodeTranslationPreview,
  decodeUploadCompleteResult,
  decodeUploadStatus,
  decodeUrlImportResult,
  decodeVideoDetailResponse,
  decodeVideoListPage,
  decodeWorkspaceConfigInfo,
  encodeVideoSettings,
  type AppConfigInfo,
  type AskHistoryInfo,
  type AskResponseInfo,
  type ChapterInfo,
  type CorrectionLexiconInfo,
  type DownloadResolution,
  type FolderDeleteResultInfo,
  type FolderListItem,
  type FolderListResult,
  type FolderOrderInfo,
  type FolderUpdateValues,
  type ImportConfirmResultInfo,
  type JobDetailInfo,
  type JobInfo,
  type LanguageCatalogueInfo,
  type LanguageChoice,
  type LanguageSelectionInfo,
  type LexiconEntryInfo,
  type LexiconInfo,
  type MoveUndoInfo,
  type ReadingInfo,
  type SessionInfo,
  type SubtitleBatchOperation,
  type SubtitleBatchPreviewInfo,
  type SubtitleBatchResultInfo,
  type SubtitleCueOperation,
  type SubtitleLayoutNormalisedInfo,
  type SubtitleLayoutPayloadInfo,
  type SubtitleLayoutPolicyInfo,
  type SubtitleRevisionDetailInfo,
  type SubtitleRevisionListInfo,
  type TranscriptImportResultInfo,
  type TranscriptSaveResultInfo,
  type TranslationCueResultInfo,
  type TranslationPreviewInfo,
  type UploadCompleteInfo,
  type UploadInfo,
  type UrlImportResultInfo,
  type VideoDetailInfo,
  type VideoListItem,
  type VideoListPage,
  type VideoUpdateValues,
  type WorkspaceConfigInfo,
} from "../types";
import {
  decodeProofreadingDecision,
  decodeProofreadingState,
  proofreadingDecisionBody,
  type ProofreadingDecisionInfo,
  type ProofreadingDecisionInput,
  type ProofreadingStateInfo,
} from "../proofreading";
import { createInvalidResponseError, isApiError } from "../errors";
import { createRetryGate, runOnce, runSafeRead, type RetryGate } from "../retry";
import { createTransport, type Transport } from "../transport";

export interface VideoListQuery {
  archived?: boolean;
  search?: string;
  tags?: readonly string[];
  /** Pagination follows the legacy paged fetch (app.ts:1234-1246: limit/offset). */
  limit?: number;
  offset?: number;
}

export interface WorkspaceClientOptions {
  transport?: Transport;
  /** Defaults to the legacy workspace flow: assign /login (app.ts:786). */
  onUnauthorized?: () => void;
  gate?: RetryGate;
}

export interface WorkspaceClient {
  getSession(signal?: AbortSignal): Promise<SessionInfo>;
  getConfig(signal?: AbortSignal): Promise<AppConfigInfo>;
  listVideos(query: VideoListQuery, signal?: AbortSignal): Promise<VideoListPage>;
  listFolders(archived: boolean, signal?: AbortSignal): Promise<FolderListResult>;
  getVideoJob(videoId: string, signal?: AbortSignal): Promise<JobInfo | null>;
  logout(everywhere?: boolean): Promise<void>;
}

/**
 * W07 library surface (計畫 P5 影片庫). Kept as a widening interface so
 * existing `WorkspaceClient` consumers and their test doubles remain valid
 * while the library store receives the full contract. Every method preserves
 * the legacy URL/body shapes exactly (app.ts call sites noted per method);
 * mutations never retry (計畫 5.3) and keep the one-shot 401 handling above.
 */
export interface WorkspaceLibraryClient extends WorkspaceClient {
  /** GET /api/videos/{id} (app.ts:2021 openVideo, :6748 openVideoFromHash). */
  getVideo(videoId: string, signal?: AbortSignal): Promise<VideoDetailInfo>;
  /**
   * The legacy paged full fetch (app.ts:1233-1247 fetchLibraryVideos): walks
   * limit/offset pages and refuses to return a partial list silently.
   */
  listAllVideos(query: VideoListQuery, signal?: AbortSignal): Promise<VideoListPage>;
  /** POST /api/folders `{ name }` (app.ts:1350-1354 createFolder). */
  createFolder(name: string, signal?: AbortSignal): Promise<FolderListItem>;
  /** PUT /api/folders/{id} `{ name?, archived? }` (app.ts:1493-1496 updateFolder). */
  updateFolder(folderId: string, values: FolderUpdateValues, signal?: AbortSignal): Promise<FolderListItem | void>;
  /** DELETE /api/folders/{id} (app.ts:1512 deleteFolder). */
  deleteFolder(folderId: string, expectedRevision: number, signal?: AbortSignal): Promise<FolderDeleteResultInfo>;
  /** GET /api/folders/{id}/order (app.ts:1265, :1843). */
  getFolderOrder(folderId: string, signal?: AbortSignal): Promise<FolderOrderInfo>;
  /** PUT /api/folders/{id}/order `{ video_ids, expected_revision }` (app.ts:1609-1612). */
  putFolderOrder(
    folderId: string,
    videoIds: readonly string[],
    expectedRevision: number | null,
    signal?: AbortSignal,
  ): Promise<string[] | void>;
  /** GET /api/videos/move-undos (app.ts:1257). */
  listMoveUndos(signal?: AbortSignal): Promise<MoveUndoInfo[]>;
  /** POST /api/videos/move-undos/{id}/undo (app.ts:1585). */
  undoMove(undoId: string, signal?: AbortSignal): Promise<void>;
  /** POST /api/videos/move `{ video_ids, folder_id }` (app.ts:1634-1637). */
  moveVideos(videoIds: readonly string[], folderId: string, signal?: AbortSignal): Promise<void>;
  /** PUT /api/videos/{id} (app.ts:4398-4400 updateVideo). */
  updateVideo(videoId: string, values: VideoUpdateValues, signal?: AbortSignal): Promise<VideoDetailInfo>;
  /** DELETE /api/videos/{id} (app.ts:6541 deleteVideoButton). */
  deleteVideo(videoId: string, signal?: AbortSignal): Promise<void>;
  /** POST /api/videos/{id}/refetch (app.ts:6252 refetchVideoButton). */
  refetchVideo(videoId: string, signal?: AbortSignal): Promise<VideoDetailInfo>;
}

/**
 * W08 upload surface (計畫 5.7 upload-protection table). Wire shapes stay the
 * legacy HTTP contract verbatim; the chunk stream itself stays on
 * XMLHttpRequest (features/upload/chunkSender.ts) and never flows through
 * this fetch client. Mutations never retry (X13): the upload engine resyncs
 * the server offset first.
 */
export interface WorkspaceUploadApi {
  /** POST /api/videos `{ title, folder_id }` (app.ts:2283-2289 createVideo). */
  createVideo(title: string, folderId: string | null, signal?: AbortSignal): Promise<VideoDetailInfo>;
  /** POST /api/videos/{id}/uploads `{ filename, content_type, size }` (app.ts:846-856). */
  createUpload(
    videoId: string,
    params: { filename: string; contentType: string; size: number },
    signal?: AbortSignal,
  ): Promise<UploadInfo>;
  /** GET /api/videos/{id}/uploads/{upload_id} (app.ts:859-861 getUpload). */
  getUpload(videoId: string, uploadId: string, signal?: AbortSignal, includeFinalizing?: boolean): Promise<UploadInfo>;
  /** DELETE /api/videos/{id}/uploads/{upload_id} (app.ts:863-868 cancelUpload). */
  cancelUpload(videoId: string, uploadId: string, signal?: AbortSignal): Promise<void>;
  /**
   * POST /api/videos/{id}/uploads/{upload_id}/complete?{query} (app.ts:870-875).
   * `query` is the legacy URLSearchParams serialization passed through
   * verbatim (an empty query keeps the trailing `?`).
   */
  completeUpload(videoId: string, uploadId: string, query: string, signal?: AbortSignal): Promise<UploadCompleteInfo>;
}

export interface UrlImportInput {
  url: string;
  folderId: string | null;
  languageSelection: LanguageChoice;
  importMode?: "playlist" | "single";
  downloadResolution?: DownloadResolution;
  reviewRounds?: number;
  correctionPasses?: number;
  downloadShortEdge?: number;
  autoProcess?: boolean;
}

export interface PlaylistImportInput {
  previewId: string;
  selectedIds: readonly string[];
  folderId: string | null;
  languageSelection: LanguageChoice;
  downloadResolution?: DownloadResolution;
  reviewRounds?: number;
  correctionPasses?: number;
}

/** W08 URL / playlist import surface (app.ts:2596-2606, 2757-2765, 2808-2815). */
export interface WorkspaceImportApi {
  getSourceResolutions(url: string, single: boolean, signal?: AbortSignal): Promise<number[]>;
  /** POST /api/videos/import-url (app.ts:2758 importVideoFromUrl). */
  importUrl(
    input: UrlImportInput,
    signal?: AbortSignal,
  ): Promise<UrlImportResultInfo>;
  /** POST /api/videos/import-url/confirm (app.ts:2809 importSelectedPlaylistVideos). */
  confirmImportPreview(
    input: PlaylistImportInput,
    signal?: AbortSignal,
  ): Promise<ImportConfirmResultInfo>;
  /** POST /api/videos/import-url/cancel `{ preview_id }` (app.ts:2597, :2701, :2698). */
  cancelImportPreview(previewId: string, signal?: AbortSignal): Promise<void>;
  /** GET /api/languages (app.ts:6817; the built-in short list is the fallback). */
  getLanguages(signal?: AbortSignal): Promise<LanguageCatalogueInfo>;
}

/** W08 background-job surface (app.ts:5353, :5366, :5497). */
export interface WorkspaceJobsApi {
  /** GET /api/jobs[?active=1] (app.ts:5354 refreshJobs / :5366 refreshJobBadge). */
  listJobs(activeOnly: boolean, signal?: AbortSignal): Promise<JobDetailInfo[]>;
  /** POST /api/jobs/{id}/cancel|retry (app.ts:5497 jobAction). */
  runJobAction(jobId: string, action: "cancel" | "retry", signal?: AbortSignal): Promise<void>;
}

/* ── W09 (字幕編輯、閱讀、小節、詞庫) ──────────────────────────────────── */

/** One batch edit op. Wire keys follow app.ts:4462-4486 `batchOperations()`. */
export type SubtitleOperation = SubtitleBatchOperation | SubtitleCueOperation | { type: "split_long" };

/** The legacy batch/cue request envelope (app.ts:4550-4552, :4602-4605). */
export interface SubtitlesBatchRequest {
  operations: readonly SubtitleOperation[];
  baseRevision: number;
}

/** app.ts:2152-2171 `subtitleLayoutFormPayload` + `subtitleLayoutBaseBody`. */
export interface SubtitleLayoutDraftBody {
  policy: SubtitleLayoutPolicyInfo;
  languageMode: string;
  baseSubtitleRevision: number;
  contentHash?: string;
}

export interface SubtitleLayoutApplyBody extends SubtitleLayoutDraftBody {
  /** The preview response verbatim (app.ts:2205 `layout: preview`). */
  layout: unknown;
}

export interface SubtitleLayoutRestoreBody {
  baseSubtitleRevision: number;
  contentHash?: string;
  /** History row ids replayed verbatim (app.ts:2243-2245). */
  layoutId: unknown;
  layoutRevision: unknown;
}

/** Decoded layout payload + the raw body apply/restore replay (C09). */
export interface SubtitleLayoutResult {
  raw: unknown;
  layout: SubtitleLayoutPayloadInfo;
}

export interface ChapterEntryInput {
  id?: string | null;
  title: string;
  points: readonly string[];
  startMs: number;
  endMs: number;
}

/**
 * W09 subtitle/reading/glossary surface. URLs and bodies keep the legacy HTTP
 * contract verbatim (app.ts call sites noted per method). The editors' base
 * revisions ride in the request bodies exactly as legacy `base_revision` /
 * `expected_revision` (X12/E02/E10: never merged across editors).
 */
export interface WorkspaceSubtitleApi {
  /** GET /api/config with the server-owned `caption_style` schema (X19, app.ts:6810). */
  getWorkspaceConfig(signal?: AbortSignal): Promise<WorkspaceConfigInfo>;
  /** GET /subtitle-layouts + /active in parallel (app.ts:1191-1200). */
  getSubtitleLayouts(
    videoId: string,
    signal?: AbortSignal,
  ): Promise<{ collection: SubtitleLayoutNormalisedInfo; active: SubtitleLayoutNormalisedInfo }>;
  /** POST /subtitle-layouts/preview (app.ts:2178). Preview never writes (C09). */
  previewSubtitleLayout(videoId: string, body: SubtitleLayoutDraftBody, signal?: AbortSignal): Promise<SubtitleLayoutResult>;
  /** POST /subtitle-layouts/apply (app.ts:2208) — the only writing path (C09). */
  applySubtitleLayout(videoId: string, body: SubtitleLayoutApplyBody, signal?: AbortSignal): Promise<SubtitleLayoutResult>;
  /** POST /subtitle-layouts/restore (app.ts:2244). */
  restoreSubtitleLayout(videoId: string, body: SubtitleLayoutRestoreBody, signal?: AbortSignal): Promise<SubtitleLayoutResult>;
  /** POST /transcript `{ text, format }` (app.ts:2845) — ASS/SRT/VTT/JSON/plain. */
  importTranscript(
    videoId: string,
    input: { text: string; format: string },
    signal?: AbortSignal,
  ): Promise<TranscriptImportResultInfo>;
  /** PUT /transcript/{segment_id} (app.ts:3211) — inline source/translation edit. */
  saveTranscriptSegment(
    videoId: string,
    segmentId: string,
    input: { sourceText: string; translatedText?: string },
    signal?: AbortSignal,
  ): Promise<TranscriptSaveResultInfo>;
  /** POST /translation-cues/merge `{ cue_ids }` (app.ts:2895). */
  mergeTranslationCues(videoId: string, cueIds: readonly string[], signal?: AbortSignal): Promise<TranslationCueResultInfo>;
  /** PUT /translation-cues/{cue_id} (app.ts:3047) — text + time edit. */
  updateTranslationCue(
    videoId: string,
    cueId: string,
    input: { startMs: number; endMs: number; text: string },
    signal?: AbortSignal,
  ): Promise<TranslationCueResultInfo>;
  /** POST /translation-cues/{cue_id}/split (app.ts:3083). */
  splitTranslationCue(
    videoId: string,
    cueId: string,
    input: { firstText: string; secondText: string; splitAtMs: number },
    signal?: AbortSignal,
  ): Promise<TranslationCueResultInfo>;
  /** POST /subtitles/preview (app.ts:4550) — dry run, never writes. */
  previewSubtitles(videoId: string, body: SubtitlesBatchRequest, signal?: AbortSignal): Promise<SubtitleBatchPreviewInfo>;
  /** PUT /subtitles (app.ts:4568, :4602) — one new revision per call. */
  putSubtitles(videoId: string, body: SubtitlesBatchRequest, signal?: AbortSignal): Promise<SubtitleBatchResultInfo>;
  /** GET /subtitle-revisions (app.ts:4767). */
  listSubtitleRevisions(videoId: string, signal?: AbortSignal): Promise<SubtitleRevisionListInfo>;
  /** GET /subtitle-revisions/{revision_id} (app.ts:4815) — compare-only data (E07). */
  getSubtitleRevision(
    videoId: string,
    revisionId: string,
    signal?: AbortSignal,
  ): Promise<SubtitleRevisionDetailInfo | null>;
  /** GET /reading (app.ts:4196). */
  getReading(videoId: string, signal?: AbortSignal): Promise<ReadingInfo>;
  /** GET /api/lexicon (app.ts:5041). */
  getLexicon(signal?: AbortSignal): Promise<LexiconInfo>;
  /** PUT /api/lexicon `{ entries, revision }` (app.ts:5106) — own base revision. */
  saveLexicon(input: { entries: readonly LexiconEntryInfo[]; revision: number }, signal?: AbortSignal): Promise<LexiconInfo>;
  /** GET /api/correction-lexicon (app.ts:5137). */
  getCorrectionLexicon(signal?: AbortSignal): Promise<CorrectionLexiconInfo>;
  /** PUT /api/correction-lexicon `{ entries, revision }` (app.ts:5226) — literal rules only (E08). */
  saveCorrectionLexicon(
    input: { entries: readonly LexiconEntryInfo[]; revision: number },
    signal?: AbortSignal,
  ): Promise<CorrectionLexiconInfo>;
  /** PUT /api/videos/{id}/language `{ mode, ids }` (app.ts:5005). */
  updateVideoLanguage(
    videoId: string,
    input: { mode: string; ids: readonly string[] },
    signal?: AbortSignal,
  ): Promise<LanguageSelectionInfo>;
  /** POST /api/videos/{id}/jobs?kind=… (app.ts:3422) — `query` keeps its legacy `&…` form. */
  startVideoJob(
    videoId: string,
    kind: string,
    body: Record<string, unknown>,
    query: string,
    signal?: AbortSignal,
  ): Promise<JobDetailInfo | null>;
  /** GET /api/videos/{id}/translation-previews/{previewId} (app.ts:3498). */
  getTranslationPreview(videoId: string, previewId: string, signal?: AbortSignal): Promise<TranslationPreviewInfo>;
  /** POST /api/videos/{id}/translation-previews/{previewId}/apply (app.ts:3515). */
  applyTranslationPreview(videoId: string, previewId: string, signal?: AbortSignal): Promise<void>;
  /**
   * POST /api/videos/{id}/process `{ language_selection }` (app.ts:5670-5683
   * `startVideoProcessing`) — the full 轉錄／翻譯／摘要／小節 pipeline.
   */
  startVideoProcessing(
    videoId: string,
    input: {
      languageSelection: { mode: string; ids: readonly string[] };
      reviewRounds?: number;
      correctionPasses?: number;
    },
    signal?: AbortSignal,
  ): Promise<JobDetailInfo | null>;
}

/** AI 校正報告與逐項處理。 */
export interface WorkspaceProofreadingApi {
  getProofreadingDictionary(signal?: AbortSignal): Promise<CorrectionLexiconInfo>;
  saveProofreadingDictionary(input: { entries: readonly LexiconEntryInfo[]; revision: number }, signal?: AbortSignal): Promise<CorrectionLexiconInfo>;
  /** GET /api/videos/{id}/proofreading — `report: null` 代表目前字幕沒有校正紀錄。 */
  getProofreading(videoId: string, signal?: AbortSignal): Promise<ProofreadingStateInfo>;
  /** POST /api/videos/{id}/proofreading/{item} — 採用、改回、保留、改寫或重新打開。 */
  decideProofreading(
    videoId: string,
    itemId: string,
    input: ProofreadingDecisionInput,
    signal?: AbortSignal,
  ): Promise<ProofreadingDecisionInfo>;
}

/** W09 chapters surface (chapters.ts:65-370 endpoint calls). */
export interface WorkspaceChaptersApi {
  /** GET /api/videos/{id}/chapters (chapters.ts load). */
  getChapters(videoId: string, signal?: AbortSignal): Promise<ChapterInfo>;
  /**
   * PUT /api/videos/{id}/chapters `{ expected_revision, chapters }`
   * (chapters.ts saveDraft). `expectedRevision` is the decoded revision token
   * carried verbatim — a non-negative integer (`chapters.Revision` refuses
   * anything else); the body mapper never rewrites it (E10).
   */
  saveChapters(
    videoId: string,
    input: { expectedRevision: number; chapters: readonly ChapterEntryInput[] },
    signal?: AbortSignal,
  ): Promise<ChapterInfo>;
  /** POST /api/videos/{id}/chapters/generate (chapters.ts generate) — same `expectedRevision` token contract as saveChapters. */
  generateChapters(
    videoId: string,
    input: { expectedRevision: number; overwriteConfirmed: boolean },
    signal?: AbortSignal,
  ): Promise<{ job: JobDetailInfo | null }>;
}

/* ── W10 Ask AI ─────────────────────────────────────────────────────────── */

/** POST /api/videos/{id}/ask body, keys verbatim (app.ts:3760-3769). */
export interface AskQuestionInput {
  question: string;
  frameDataUrl: string;
  googleSearch: boolean;
  /** The moment the question refers to — fixed snapshot or live playhead. */
  snapshotTimeMs: number;
  /** `chatHistory.slice(-10)` round-tripped as the legacy wire records. */
  history: readonly Record<string, unknown>[];
  /** `newGenerationId()` (app.ts:3856-3862) — the dedupe/cancel identity (Q08). */
  generationId: string;
}

/**
 * W10 Ask AI surface. URLs/bodies keep the legacy HTTP contract verbatim
 * (app.ts call sites per method). Inference and cancellation are one-shot
 * (`runOnce`, never a blind retry — Q08/計畫 5.3) and cancellation goes to the
 * server-side generation cancel endpoint (X11: aborting fetch is not a stop).
 */
export interface WorkspaceAskApi {
  /** GET /api/videos/{id}/chat (app.ts:5799 loadChatHistory). */
  getChat(videoId: string, signal?: AbortSignal): Promise<AskHistoryInfo>;
  /** DELETE /api/videos/{id}/chat (app.ts:5831 clearChatHistory). */
  deleteChat(videoId: string, signal?: AbortSignal): Promise<void>;
  /** POST /api/videos/{id}/ask (app.ts:3760 askQuestion). */
  askVideo(videoId: string, input: AskQuestionInput, signal?: AbortSignal): Promise<AskResponseInfo>;
  /** POST /api/chat/generations/{id}/cancel (app.ts:3926 stopGeneration). */
  cancelGeneration(generationId: string, signal?: AbortSignal): Promise<void>;
}

/** The full workspace client returned by `createWorkspaceClient`. */
export type WorkspaceTransferClient = WorkspaceLibraryClient &
  WorkspaceUploadApi &
  WorkspaceImportApi &
  WorkspaceJobsApi &
  WorkspaceSubtitleApi &
  WorkspaceProofreadingApi &
  WorkspaceChaptersApi &
  WorkspaceAskApi;

/** Query names keep the legacy contract (app.ts libraryRequestParams:997-1003). */
function videoListQueryString(query: VideoListQuery): string {
  const params = new URLSearchParams({ archived: query.archived ? "1" : "0" });
  const search = (query.search ?? "").trim();
  if (search) params.set("q", search);
  if (query.tags && query.tags.length) params.set("tags", query.tags.join(","));
  if (query.limit !== undefined) params.set("limit", String(query.limit));
  if (query.offset !== undefined) params.set("offset", String(query.offset));
  return params.toString();
}

/** Legacy fetchLibraryVideos page size (app.ts:1235). */
export const LIBRARY_PAGE_LIMIT = 200;
/** Legacy fetchLibraryVideos incomplete-list error (app.ts:1244). */
export const LIBRARY_INCOMPLETE_MESSAGE = "影片清單載入不完整，請重新整理。";

/** Wire bodies keep the exact legacy JSON keys (1.4: HTTP API 欄位不變). */
function videoUpdateBody(values: VideoUpdateValues): Record<string, unknown> {
  const body: Record<string, unknown> = {};
  if (values.title !== undefined) body.title = values.title;
  if (values.favorite !== undefined) body.favorite = values.favorite;
  if (values.folderId !== undefined) body.folder_id = values.folderId;
  if (values.settings !== undefined) body.settings = encodeVideoSettings(values.settings);
  if (values.lastPlayedMs !== undefined) body.last_played_ms = values.lastPlayedMs;
  if (values.durationMs !== undefined) body.duration_ms = values.durationMs;
  if (values.tags !== undefined) body.tags = [...values.tags];
  return body;
}

function folderUpdateBody(values: FolderUpdateValues): Record<string, unknown> {
  const body: Record<string, unknown> = {};
  if (values.name !== undefined) body.name = values.name;
  if (values.archived !== undefined) body.archived = values.archived;
  return body;
}

function jsonBody(payload: unknown): string {
  return JSON.stringify(payload);
}

/* ── W09 wire bodies: the exact legacy JSON keys (app.ts call sites) ───── */

/** app.ts:4462-4486 `batchOperations` + 4598-4607 `applyCueOperations` shapes. */
function subtitleOperationBody(operation: SubtitleOperation): Record<string, unknown> {
  if (operation.type === "replace") {
    const wire: Record<string, unknown> = {
      type: "replace",
      find: operation.find ?? "",
      replace: operation.replace ?? "",
      field: operation.field ?? "both",
      case_sensitive: operation.caseSensitive ?? false,
    };
    // app.ts:4470-4484: the search-form op always carries `regex`; the literal
    // "\N" clean-up omits it (a literal rule is never a regex — E08).
    if (operation.regex !== undefined) wire.regex = operation.regex;
    if (operation.limit !== undefined) wire.limit = operation.limit;
    return wire;
  }
  if (operation.type === "merge") return { type: "merge", ids: [...(operation.ids ?? [])] };
  if (operation.type === "delete") return { type: "delete", id: operation.id ?? "" };
  if (operation.type === "set_text") return { type: "set_text", id: operation.id, source_text: operation.sourceText };
  return { type: "split_long" };
}

function subtitlesBatchBody(body: SubtitlesBatchRequest): Record<string, unknown> {
  return {
    operations: body.operations.map(subtitleOperationBody),
    base_revision: body.baseRevision,
  };
}

function layoutPolicyBody(policy: SubtitleLayoutPolicyInfo): Record<string, unknown> {
  return {
    max_width: policy.maxWidth,
    max_lines: policy.maxLines,
    max_total_lines: policy.maxTotalLines,
    keep_manual_breaks: policy.keepManualBreaks,
    protect_format_tags: policy.protectFormatTags,
  };
}

/** app.ts:2152-2171 `subtitleLayoutFormPayload` (policy + language + base). */
function layoutDraftBody(body: SubtitleLayoutDraftBody): Record<string, unknown> {
  const wire: Record<string, unknown> = {
    policy: layoutPolicyBody(body.policy),
    language_mode: body.languageMode,
    base_subtitle_revision: body.baseSubtitleRevision,
  };
  if (body.contentHash) wire.content_hash = body.contentHash;
  return wire;
}

function chapterEntryBody(entry: ChapterEntryInput): Record<string, unknown> {
  return {
    ...(entry.id ? { id: entry.id } : {}),
    title: entry.title,
    points: [...entry.points],
    start_ms: entry.startMs,
    end_ms: entry.endMs,
  };
}

function lexiconEntriesBody(entries: readonly LexiconEntryInfo[]): Record<string, unknown>[] {
  return entries.map((entry) => ({
    source: entry.source,
    target: entry.target,
    ...(entry.note !== undefined ? { note: entry.note } : {}),
  }));
}

function lexiconBody(input: { entries: readonly LexiconEntryInfo[]; revision: number }): Record<string, unknown> {
  return { entries: lexiconEntriesBody(input.entries), revision: input.revision };
}

/** POST /ask body — the exact legacy JSON keys (app.ts:3760-3769). */
function askQuestionBody(input: AskQuestionInput): Record<string, unknown> {
  return {
    question: input.question,
    frame_data_url: input.frameDataUrl,
    google_search: input.googleSearch,
    // The moment the context belongs to, not wherever playback reached.
    snapshot_time_ms: input.snapshotTimeMs,
    history: [...input.history],
    generation_id: input.generationId,
  };
}

/** Generations can outlive the shared 30s read timeout by minutes (app.ts had none). */
const ASK_TIMEOUT_MS = 300_000;

export function createWorkspaceClient(options: WorkspaceClientOptions = {}): WorkspaceTransferClient {
  const transport = options.transport ?? createTransport();
  const gate = options.gate ?? createRetryGate();
  let unauthorizedHandled = false;

  function notifyUnauthorized(cause: unknown): void {
    if (!isApiError(cause) || cause.kind !== "http" || cause.status !== 401) return;
    if (unauthorizedHandled) return;
    unauthorizedHandled = true;
    if (options.onUnauthorized) options.onUnauthorized();
    else window.location.assign("/login");
  }

  async function read<T>(path: string, decode: (value: unknown) => T | null, signal?: AbortSignal): Promise<T> {
    try {
      return await runSafeRead(async (inner) => {
        const result = await transport.send(path, { signal: inner, responseKind: "json" });
        const decoded = decode(result.body);
        if (decoded === null) {
          // Preserve the invalid-response classification (G21) instead of
          // pretending an HTTP error happened.
          throw createInvalidResponseError(
            result.body === null ? "empty" : "unexpected-content-type",
            "",
            result.status,
          );
        }
        return decoded;
      }, { signal, gate });
    } catch (cause) {
      notifyUnauthorized(cause);
      throw cause;
    }
  }

  /** One-shot mutation: no read-retry, legacy body/URL verbatim (計畫 5.3). */
  async function write<T>(
    path: string,
    init: {
      method: string;
      body?: unknown;
      decode?: (value: unknown) => T | null;
      signal?: AbortSignal;
      timeoutMs?: number;
    },
  ): Promise<T | null> {
    try {
      return await runOnce(async (inner) => {
        const result = await transport.send(path, {
          method: init.method,
          headers: init.body === undefined ? undefined : { "Content-Type": "application/json" },
          body: init.body === undefined ? null : jsonBody(init.body),
          signal: inner,
          timeoutMs: init.timeoutMs,
          responseKind: init.decode ? "json" : "auto",
        });
        return init.decode ? init.decode(result.body) : null;
      }, { signal: init.signal });
    } catch (cause) {
      notifyUnauthorized(cause);
      throw cause;
    }
  }

  return {
    getSession: (signal) => read("/api/session", decodeSessionInfo, signal),
    getConfig: (signal) => read("/api/config", decodeAppConfigInfo, signal),
    listVideos: (query, signal) =>
      read(`/api/videos?${videoListQueryString(query)}`, decodeVideoListPage, signal),
    listFolders: (archived, signal) =>
      read(`/api/folders?archived=${archived ? "1" : "0"}`, decodeFolderListResult, signal),
    getVideoJob: (videoId, signal) =>
      read(
        `/api/videos/${encodeURIComponent(videoId)}/job`,
        (value) => decodeJobResponse(value),
        signal,
      ).then((result) => result.job),
    logout: (everywhere = false) =>
      // POST /auth/logout[?all=1] with a JSON body (history.ts:85-92, app.ts:6742).
      runOnce(async (inner) => {
        await transport.send(`/auth/logout${everywhere ? "?all=1" : ""}`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: "{}",
          signal: inner,
          responseKind: "json",
        });
      }).catch((cause: unknown) => {
        notifyUnauthorized(cause);
        throw cause;
      }),

    getVideo: (videoId, signal) =>
      read(
        `/api/videos/${encodeURIComponent(videoId)}`,
        decodeVideoDetailResponse,
        signal,
      ).then((result) => result.video),

    listAllVideos: async (query, signal) => {
      // app.ts:1233-1247 fetchLibraryVideos: paged walk, and an empty page
      // short of the reported total is an error — never a silent partial list.
      const videos: VideoListItem[] = [];
      let total: number;
      do {
        const page = await read(
          `/api/videos?${videoListQueryString({
            ...query,
            limit: query.limit ?? LIBRARY_PAGE_LIMIT,
            offset: videos.length,
          })}`,
          decodeVideoListPage,
          signal,
        );
        videos.push(...page.videos);
        total = page.total ?? videos.length;
        if (!page.videos.length && videos.length < total) throw new Error(LIBRARY_INCOMPLETE_MESSAGE);
      } while (videos.length < total);
      return { videos, total };
    },

    createFolder: async (name, signal) => {
      const result = await write(`/api/folders`, {
        method: "POST",
        body: { name },
        decode: decodeFolderResponse,
        signal,
      });
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result.folder;
    },

    updateFolder: async (folderId, values, signal) => {
      const result = await write(`/api/folders/${encodeURIComponent(folderId)}`, {
        method: "PUT",
        body: folderUpdateBody(values),
        decode: decodeFolderResponse,
        signal,
      });
      return result?.folder;
    },

    deleteFolder: async (folderId, expectedRevision, signal) => {
      const result = await write(`/api/folders/${encodeURIComponent(folderId)}?expected_revision=${expectedRevision}`, {
        method: "DELETE",
        decode: decodeFolderDeleteResult,
        signal,
      });
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result;
    },

    getFolderOrder: (folderId, signal) =>
      read(`/api/folders/${encodeURIComponent(folderId)}/order`, decodeFolderOrder, signal),

    putFolderOrder: async (folderId, videoIds, expectedRevision, signal) => {
      const result = await write(`/api/folders/${encodeURIComponent(folderId)}/order`, {
        method: "PUT",
        body: { video_ids: [...videoIds], expected_revision: expectedRevision },
        decode: decodeFolderOrder,
        signal,
      });
      return result?.videos;
    },

    listMoveUndos: (signal) =>
      read("/api/videos/move-undos", (value) => decodeMoveUndoList(value), signal),

    undoMove: async (undoId, signal) => {
      void await write(`/api/videos/move-undos/${encodeURIComponent(undoId)}/undo`, {
        method: "POST",
        signal,
      });
    },

    moveVideos: async (videoIds, folderId, signal) => {
      void await write("/api/videos/move", {
        method: "POST",
        body: { video_ids: [...videoIds], folder_id: folderId },
        signal,
      });
    },

    updateVideo: async (videoId, values, signal) => {
      const result = await write(`/api/videos/${encodeURIComponent(videoId)}`, {
        method: "PUT",
        body: videoUpdateBody(values),
        decode: decodeVideoDetailResponse,
        signal,
      });
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result.video;
    },

    deleteVideo: async (videoId, signal) => {
      void await write(`/api/videos/${encodeURIComponent(videoId)}`, {
        method: "DELETE",
        signal,
      });
    },

    refetchVideo: async (videoId, signal) => {
      const result = await write(`/api/videos/${encodeURIComponent(videoId)}/refetch`, {
        method: "POST",
        decode: decodeVideoDetailResponse,
        signal,
      });
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result.video;
    },

    /* ── W08 上傳（計畫 5.7）：URL/body 逐字沿用 app.ts:846-875 ────────── */

    createVideo: async (title, folderId, signal) => {
      const result = await write(`/api/videos`, {
        method: "POST",
        // app.ts:2285-2288: `folder_id` stays in the body even when null.
        body: { title, folder_id: folderId },
        decode: decodeVideoDetailResponse,
        signal,
      });
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result.video;
    },

    createUpload: async (videoId, params, signal) => {
      const upload = await write(`/api/videos/${encodeURIComponent(videoId)}/uploads`, {
        method: "POST",
        body: {
          filename: params.filename,
          content_type: params.contentType,
          size: params.size,
        },
        decode: decodeUploadStatus,
        signal,
      });
      if (!upload) throw createInvalidResponseError("empty", "", 200);
      return upload;
    },

    getUpload: (videoId, uploadId, signal, includeFinalizing) =>
      read(
        `/api/videos/${encodeURIComponent(videoId)}/uploads/${encodeURIComponent(uploadId)}${includeFinalizing ? "?include_finalizing=1" : ""}`,
        decodeUploadStatus,
        signal,
      ),

    cancelUpload: async (videoId, uploadId, signal) => {
      void await write(
        `/api/videos/${encodeURIComponent(videoId)}/uploads/${encodeURIComponent(uploadId)}`,
        { method: "DELETE", signal },
      );
    },

    completeUpload: async (videoId, uploadId, query, signal) => {
      // app.ts:872 keeps the legacy `?${query}` suffix verbatim (trailing `?`
      // when the query is empty).
      const result = await write(
        `/api/videos/${encodeURIComponent(videoId)}/uploads/${encodeURIComponent(uploadId)}/complete?${query}`,
        { method: "POST", decode: decodeUploadCompleteResult, signal },
      );
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result;
    },

    /* ── W08 匯入（app.ts:2596-2606, 2757-2765, 2808-2815） ───────────── */

    getSourceResolutions: async (url, single, signal) => {
      const result = await write(`/api/videos/import-url/resolutions`, {
        method: "POST",
        body: { url, ...(single ? { import_mode: "single" } : {}) },
        decode: decodeSourceResolutions,
        signal,
      });
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result;
    },

    importUrl: async (input, signal) => {
      const body: Record<string, unknown> = {
        url: input.url,
        folder_id: input.folderId,
        language_selection: input.languageSelection,
      };
      // app.ts:2763: `import_mode` rides along only for YouTube playlist URLs.
      if (input.autoProcess !== undefined) body.auto_process = input.autoProcess;
      if (input.importMode) body.import_mode = input.importMode;
      if (input.reviewRounds !== undefined) body.review_rounds = input.reviewRounds;
      if (input.correctionPasses !== undefined) body.correction_passes = input.correctionPasses;
      if (input.downloadResolution) body.download_resolution = input.downloadResolution;
      if (input.downloadShortEdge !== undefined) body.download_short_edge = input.downloadShortEdge;
      const result = await write(`/api/videos/import-url`, {
        method: "POST",
        body,
        decode: decodeUrlImportResult,
        signal,
      });
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result;
    },

    confirmImportPreview: async (input, signal) => {
      const result = await write(`/api/videos/import-url/confirm`, {
        method: "POST",
        body: {
          preview_id: input.previewId,
          selected_ids: [...input.selectedIds],
          folder_id: input.folderId,
          language_selection: input.languageSelection,
          ...(input.reviewRounds !== undefined ? { review_rounds: input.reviewRounds } : {}),
          ...(input.correctionPasses !== undefined ? { correction_passes: input.correctionPasses } : {}),
          ...(input.downloadResolution ? { download_resolution: input.downloadResolution } : {}),
        },
        decode: decodeImportConfirmResult,
        signal,
      });
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result;
    },

    cancelImportPreview: async (previewId, signal) => {
      void await write(`/api/videos/import-url/cancel`, {
        method: "POST",
        body: { preview_id: previewId },
        signal,
      });
    },

    getLanguages: (signal) => read(`/api/languages`, decodeLanguageCatalogue, signal),

    /* ── W08 處理工作（app.ts:5354, :5366, :5497） ───────────────────── */

    listJobs: (activeOnly, signal) =>
      read(
        `/api/jobs${activeOnly ? "?active=1" : ""}`,
        (value) => decodeJobListResult(value),
        signal,
      ).then((result) => result.jobs),

    runJobAction: async (jobId, action, signal) => {
      void await write(`/api/jobs/${encodeURIComponent(jobId)}/${action}`, {
        method: "POST",
        signal,
      });
    },

    /* ── W09 字幕、版面、閱讀、詞庫（app.ts call sites per interface） ──── */

    getWorkspaceConfig: (signal) => read("/api/config", decodeWorkspaceConfigInfo, signal),

    getSubtitleLayouts: async (videoId, signal) => {
      // app.ts:1191-1200: the collection + active fetches run in parallel and
      // are normalised together; late results are dropped by the caller's
      // token (X10), never reordered here.
      const base = `/api/videos/${encodeURIComponent(videoId)}/subtitle-layouts`;
      const [collectionPayload, activePayload] = await Promise.all([
        read(base, (value) => value, signal),
        read(`${base}/active`, (value) => value, signal),
      ]);
      return decodeSubtitleLayoutPair(collectionPayload, activePayload);
    },

    previewSubtitleLayout: async (videoId, body, signal) => {
      const raw = await write(`/api/videos/${encodeURIComponent(videoId)}/subtitle-layouts/preview`, {
        method: "POST",
        body: layoutDraftBody(body),
        decode: (value) => value,
        signal,
      });
      return { raw, layout: decodeSubtitleLayoutPayload(raw) };
    },

    applySubtitleLayout: async (videoId, body, signal) => {
      // app.ts:2205-2212: the preview payload rides back verbatim as `layout`.
      const raw = await write(`/api/videos/${encodeURIComponent(videoId)}/subtitle-layouts/apply`, {
        method: "POST",
        body: { ...layoutDraftBody(body), layout: body.layout },
        decode: (value) => value,
        signal,
      });
      return { raw, layout: decodeSubtitleLayoutPayload(raw) };
    },

    restoreSubtitleLayout: async (videoId, body, signal) => {
      // app.ts:2240-2249: restore sends only the base body + history ids.
      const wire: Record<string, unknown> = {
        base_subtitle_revision: body.baseSubtitleRevision,
        layout_id: body.layoutId,
        layout_revision: body.layoutRevision,
      };
      if (body.contentHash) wire.content_hash = body.contentHash;
      const raw = await write(`/api/videos/${encodeURIComponent(videoId)}/subtitle-layouts/restore`, {
        method: "POST",
        body: wire,
        decode: (value) => value,
        signal,
      });
      return { raw, layout: decodeSubtitleLayoutPayload(raw) };
    },

    importTranscript: async (videoId, input, signal) => {
      const result = await write(`/api/videos/${encodeURIComponent(videoId)}/transcript`, {
        method: "POST",
        body: { text: input.text, format: input.format },
        decode: decodeTranscriptImportResult,
        signal,
      });
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result;
    },

    saveTranscriptSegment: async (videoId, segmentId, input, signal) => {
      // app.ts:3211-3213: `translated_text` rides only when the editor showed
      // a translation field (no translation cues for the video).
      const body: Record<string, unknown> = { source_text: input.sourceText };
      if (input.translatedText !== undefined) body.translated_text = input.translatedText;
      const result = await write(
        `/api/videos/${encodeURIComponent(videoId)}/transcript/${encodeURIComponent(segmentId)}`,
        { method: "PUT", body, decode: decodeTranscriptSaveResult, signal },
      );
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result;
    },

    mergeTranslationCues: async (videoId, cueIds, signal) => {
      const result = await write(`/api/videos/${encodeURIComponent(videoId)}/translation-cues/merge`, {
        method: "POST",
        body: { cue_ids: [...cueIds] },
        decode: decodeTranslationCueResult,
        signal,
      });
      return result ?? { translationCues: null, revision: null };
    },

    updateTranslationCue: async (videoId, cueId, input, signal) => {
      const result = await write(
        `/api/videos/${encodeURIComponent(videoId)}/translation-cues/${encodeURIComponent(cueId)}`,
        {
          method: "PUT",
          body: { start_ms: input.startMs, end_ms: input.endMs, text: input.text },
          decode: decodeTranslationCueResult,
          signal,
        },
      );
      return result ?? { translationCues: null, revision: null };
    },

    splitTranslationCue: async (videoId, cueId, input, signal) => {
      const result = await write(
        `/api/videos/${encodeURIComponent(videoId)}/translation-cues/${encodeURIComponent(cueId)}/split`,
        {
          method: "POST",
          body: { first_text: input.firstText, second_text: input.secondText, split_at_ms: input.splitAtMs },
          decode: decodeTranslationCueResult,
          signal,
        },
      );
      return result ?? { translationCues: null, revision: null };
    },

    previewSubtitles: async (videoId, body, signal) => {
      const result = await write(`/api/videos/${encodeURIComponent(videoId)}/subtitles/preview`, {
        method: "POST",
        body: subtitlesBatchBody(body),
        decode: decodeSubtitleBatchPreview,
        signal,
      });
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result;
    },

    putSubtitles: async (videoId, body, signal) => {
      const result = await write(`/api/videos/${encodeURIComponent(videoId)}/subtitles`, {
        method: "PUT",
        body: subtitlesBatchBody(body),
        decode: decodeSubtitleBatchResult,
        signal,
      });
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result;
    },

    listSubtitleRevisions: (videoId, signal) =>
      read(`/api/videos/${encodeURIComponent(videoId)}/subtitle-revisions`, decodeSubtitleRevisionList, signal),

    getSubtitleRevision: (videoId, revisionId, signal) =>
      read(
        `/api/videos/${encodeURIComponent(videoId)}/subtitle-revisions/${encodeURIComponent(revisionId)}`,
        decodeSubtitleRevisionDetailResponse,
        signal,
      ).then((result) => result.revision),

    getReading: (videoId, signal) =>
      read(`/api/videos/${encodeURIComponent(videoId)}/reading`, decodeReadingInfo, signal),

    getLexicon: (signal) => read("/api/lexicon", decodeLexiconInfo, signal),

    saveLexicon: async (input, signal) => {
      const result = await write("/api/lexicon", {
        method: "PUT",
        body: lexiconBody(input),
        decode: decodeLexiconInfo,
        signal,
      });
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result;
    },

    getCorrectionLexicon: (signal) => read("/api/correction-lexicon", decodeCorrectionLexiconInfo, signal),

    saveCorrectionLexicon: async (input, signal) => {
      const result = await write("/api/correction-lexicon", {
        method: "PUT",
        body: lexiconBody(input),
        decode: decodeCorrectionLexiconInfo,
        signal,
      });
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result;
    },

    updateVideoLanguage: async (videoId, input, signal) => {
      const result = await write(`/api/videos/${encodeURIComponent(videoId)}/language`, {
        method: "PUT",
        body: { mode: input.mode, ids: [...input.ids] },
        decode: decodeVideoDetailResponse,
        signal,
      });
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result.video.language;
    },

    startVideoJob: async (videoId, kind, body, query, signal) => {
      // app.ts:3422-3428: `?kind=${kind}${query}` verbatim (query keeps its
      // legacy leading `&…` or empty string).
      const result = await write(`/api/videos/${encodeURIComponent(videoId)}/jobs?kind=${kind}${query}`, {
        method: "POST",
        body,
        decode: decodeJobDetailResponse,
        signal,
      });
      return result ? result.job : null;
    },

    getTranslationPreview: (videoId, previewId, signal) =>
      read(
        `/api/videos/${encodeURIComponent(videoId)}/translation-previews/${encodeURIComponent(previewId)}`,
        (value) => decodeTranslationPreview(value),
        signal,
      ),

    applyTranslationPreview: async (videoId, previewId, signal) => {
      void await write(
        `/api/videos/${encodeURIComponent(videoId)}/translation-previews/${encodeURIComponent(previewId)}/apply`,
        { method: "POST", signal },
      );
    },

    startVideoProcessing: async (videoId, input, signal) => {
      const result = await write(`/api/videos/${encodeURIComponent(videoId)}/process`, {
        method: "POST",
        body: {
          ...(input.reviewRounds !== undefined ? { review_rounds: input.reviewRounds } : {}),
          ...(input.correctionPasses !== undefined ? { correction_passes: input.correctionPasses } : {}),
          language_selection: {
            mode: input.languageSelection.mode,
            ids: [...input.languageSelection.ids],
          },
        },
        decode: decodeJobDetailResponse,
        signal,
      });
      return result ? result.job : null;
    },

    getProofreadingDictionary: (signal) => read("/api/dictionaries/proofreading", decodeProofreadingDictionary, signal),

    saveProofreadingDictionary: async ({ entries, revision }, signal) => {
      const text = entries.map(({ source, target }) => ({ wrong: source === target ? [] : [source], right: target }));
      const result = await write("/api/dictionaries/proofreading", {
        method: "PUT", body: { text, revision }, decode: decodeProofreadingDictionary, signal,
      });
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result;
    },

    getProofreading: (videoId, signal) =>
      read(`/api/videos/${encodeURIComponent(videoId)}/proofreading`, decodeProofreadingState, signal),

    decideProofreading: async (videoId, itemId, input, signal) => {
      const result = await write(
        `/api/videos/${encodeURIComponent(videoId)}/proofreading/${encodeURIComponent(itemId)}`,
        {
          method: "POST",
          body: proofreadingDecisionBody(input),
          decode: decodeProofreadingDecision,
          signal,
        },
      );
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result;
    },

    /* ── W09 小節（chapters.ts:65-370 endpoint calls） ─────────────────── */

    getChapters: async (videoId, signal) => {
      const result = await read(`/api/videos/${encodeURIComponent(videoId)}/chapters`, decodeChapterInfo, signal);
      return result;
    },

    saveChapters: async (videoId, input, signal) => {
      const result = await write(`/api/videos/${encodeURIComponent(videoId)}/chapters`, {
        method: "PUT",
        body: {
          expected_revision: input.expectedRevision,
          chapters: input.chapters.map(chapterEntryBody),
        },
        decode: decodeChapterInfo,
        signal,
      });
      if (!result) throw createInvalidResponseError("empty", "", 200);
      return result;
    },

    generateChapters: async (videoId, input, signal) => {
      // chapters.ts generate(): `{ expected_revision, overwrite_confirmed }`.
      const result = await write(`/api/videos/${encodeURIComponent(videoId)}/chapters/generate`, {
        method: "POST",
        body: {
          expected_revision: input.expectedRevision,
          overwrite_confirmed: input.overwriteConfirmed,
        },
        decode: decodeJobDetailResponse,
        signal,
      });
      return { job: result ? result.job : null };
    },

    /* ── W10 Ask AI（app.ts:3760, :3926, :5799, :5831） ─────────────────── */

    getChat: (videoId, signal) =>
      read(`/api/videos/${encodeURIComponent(videoId)}/chat`, (value) => decodeAskHistory(value), signal),
    deleteChat: async (videoId, signal) => {
      await write(`/api/videos/${encodeURIComponent(videoId)}/chat`, {
        method: "DELETE",
        signal,
      });
    },
    askVideo: async (videoId, input, signal) => {
      const result = await write(`/api/videos/${encodeURIComponent(videoId)}/ask`, {
        method: "POST",
        body: askQuestionBody(input),
        decode: (value) => decodeAskResponse(value),
        signal,
        timeoutMs: ASK_TIMEOUT_MS,
      });
      if (result === null) {
        // G21: an unparseable 200 is an invalid response, never a silent turn.
        throw createInvalidResponseError("unexpected-content-type", "", 200);
      }
      return result;
    },
    cancelGeneration: async (generationId, signal) => {
      await write(`/api/chat/generations/${encodeURIComponent(generationId)}/cancel`, {
        method: "POST",
        signal,
      });
    },
  };
}
