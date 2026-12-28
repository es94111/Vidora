interface AppErrorPayload {
  code?: string;
  error?: string;
  message?: string;
  retry_after?: number;
  offset?: number;
}

interface AppRequestError extends Error {
  status: number;
  payload: AppErrorPayload;
  response: Response;
}

interface AppUploadError extends Error {
  status?: number;
  payload?: AppErrorPayload;
  response?: Response;
  network?: boolean;
}

interface AppUploadInfo {
  upload_id: string;
  offset: number;
  chunk_size?: number;
  size: number;
  finalizing?: true;
}

interface AppUploadStatus {
  upload: AppUploadInfo;
}

interface AppUploadSession {
  videoId: string;
  uploadId: string;
  offset: number;
  chunkSize: number;
  name: string;
  size: number;
  lastModified: number;
  previousMediaKey: string;
  previousJobId?: string | null;
}

interface AppUploadResult {
  video: AppVideo;
  job: AppJob | null;
}

interface AppSession {
  email?: string;
  display_name?: string;
  auth_enabled?: boolean;
  authenticated?: boolean;
  admin_role?: boolean;
}

interface AppSearchStatus {
  label?: string;
}

interface AppConfig {
  search?: AppSearchStatus;
  web_search_available?: boolean;
  google_search_available?: boolean;
  vision_available?: boolean;
  max_upload_bytes?: number;
  upload_chunk_bytes?: number;
  ai_available?: boolean;
  transcription_available?: boolean;
  caption_style?: CaptionsStyleSchemaSource;
  version?: string;
  build_commit?: string;
}

interface AppGlossaryTerm {
  source: string;
  target: string;
}

interface AppVideoSettings {
  caption_format?: string;
  caption_mode?: string;
  caption_language_override?: string | null;
  glossary?: AppGlossaryTerm[];
}

interface AppWordRange {
  segment_id: string | number;
  word_start: number;
  word_end: number;
}

interface AppSegment {
  id: string;
  start_ms: number;
  end_ms: number;
  source_text: string;
  translated_text: string;
  speaker?: string;
}

interface AppTranslationCue {
  id: string;
  start_ms: number;
  end_ms: number;
  text: string;
  source_text?: string;
  source_segment_ids?: Array<string | number>;
  source_word_ranges?: AppWordRange[];
}

interface AppLanguageSelection {
  mode?: string;
  ids?: string[];
  detected?: string;
  detected_label?: string;
  mismatch?: boolean;
}

interface AppLanguageChoice {
  mode: string;
  ids: string[];
}

interface AppVideo {
  id: string;
  title: string;
  translated_title?: string;
  filename?: string;
  folder_id: string | null;
  folder_archived?: boolean;
  has_media: boolean;
  duration_ms: number;
  media_size_bytes: number;
  media_key: string;
  last_played_ms: number;
  favorite: boolean;
  source_url: string | null;
  tags: string[];
  segments: AppSegment[];
  translation_cues: AppTranslationCue[];
  caption_timeline?: {
    segments: AppSegment[];
    translation_cues: AppTranslationCue[];
    repaired?: boolean;
    seek_cues?: AppTranslationCue[];
  };
  settings: AppVideoSettings;
  current_subtitle_revision: number | null;
  segment_count: number;
  language: AppLanguageSelection;
  playback?: AppPlaybackInfo;
}

interface AppAudioBackground {
  id: string;
  category: string;
  name: string;
  image_url: string;
  thumbnail_url: string;
}
interface AppPlaybackInfo {
  state: string;
  webm_url: string;
  original_url?: string;
  mime_type?: string;
  source_id?: string;
  status_url: string;
  retry_after?: number;
  storyboard?: PlayerStoryboard | null;
  background?: AppAudioBackground;
  /** Origin the media route redirects to for direct (presigned) playback; empty when the server proxies. */
  stream_origin?: string;
}

interface AppFolder {
  id: string;
  name: string;
  archived: boolean;
  library_revision?: number;
  video_count: number;
  playable_count?: number;
  total_duration_ms?: number;
  media_size_bytes?: number;
  updated_at?: string;
}

interface AppFolderUpdate {
  name?: string;
  archived?: boolean;
}

interface AppVideoJobRequest {
  review_rounds?: number;
  language_selection?: AppLanguageChoice;
}

interface AppJobList {
  jobs: AppJob[];
}

interface AppFolderList {
  folders: AppFolder[];
}

interface AppFolderResponse {
  folder: AppFolder;
}

interface AppFolderDeleteResult {
  name: string;
  video_count: number;
}

interface AppMoveUndoList {
  undos: AppMoveUndo[];
}

interface AppFolderOrder {
  videos: Array<{ id: string }>;
  revision: number | null;
}

interface AppMoveUndo {
  id: string;
  video_count: number;
  created_at: string;
  expires_at: string;
}

interface AppJobCheckpoint {
  embed_video?: string;
  translation_preview_id?: string;
}

interface AppJob {
  id: string;
  kind: string;
  status: string;
  video_id: string;
  video_title?: string;
  step?: string;
  progress: number;
  attempt: number;
  error?: string;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  result_asset_id?: string;
  checkpoint?: AppJobCheckpoint;
}

interface AppVideoPage {
  videos: AppVideo[];
  total: number;
}

interface AppVideoResponse {
  video: AppVideo;
}

interface AppJobResponse {
  job: AppJob | null;
}

interface AppVideoUpdate {
  title?: string;
  favorite?: boolean;
  folder_id?: string;
  last_played_ms?: number;
  duration_ms?: number;
  settings?: AppVideoSettings;
}

interface AppSubtitleRevision {
  id: string;
  revision: number;
  kind: string;
  reason: string;
  segment_count: number;
  created_at: string;
}

interface AppSubtitleRevisionDetail extends AppSubtitleRevision {
  segments: AppSegment[];
}

interface AppSubtitleRevisionList {
  revisions: AppSubtitleRevision[];
  current_revision?: number;
}

interface AppSubtitleRevisionDetailResponse {
  revision: AppSubtitleRevisionDetail | null;
}

interface AppSubtitleBatchChange {
  type: string;
  pieces?: boolean;
  before?: number;
  after?: number;
}

interface AppSubtitleBatchPreview {
  segments?: AppSegment[];
  summary?: string;
  conflict?: boolean;
  revision?: number;
  changes?: AppSubtitleBatchChange[];
}

interface AppSubtitleBatchResult {
  caption_timeline?: AppVideo["caption_timeline"];
  applied: boolean;
  segments: AppSegment[];
  translation_cues?: AppTranslationCue[];
  summary: string;
  revision: number;
}

interface AppTranslationCueMutation {
  cue_ids?: Array<string | number>;
  first_text?: string;
  second_text?: string;
  split_at_ms?: number;
}

interface AppTranslationCueResponse {
  segments?: AppSegment[];
  translation_cues?: AppTranslationCue[];
  caption_timeline?: AppVideo["caption_timeline"];
  revision?: number;
}

interface AppTranscriptImportResult {
  count: number;
}

interface AppTranscriptSaveResponse {
  segment: AppSegment;
  segments?: AppSegment[];
  translation_cues?: AppTranslationCue[];
  caption_timeline?: AppVideo["caption_timeline"];
  revision?: number;
}

interface AppTranslationPreviewItem {
  start_ms: number;
  end_ms: number;
  source_text: string;
  current_text?: string;
  candidate_text: string;
}

interface AppTranslationPreview {
  id: string;
  video_id: string;
  base_revision: number;
  stale: boolean;
  items: AppTranslationPreviewItem[];
}

interface AppTranslationPreviewResponse {
  preview: AppTranslationPreview;
  comparison_items?: AppTranslationPreviewItem[];
}

interface AppChatSource {
  start_ms: number;
  source_text: string;
  translated_text?: string;
}

interface AppChatWebSource {
  url?: string;
  link?: string;
  title?: string;
}

interface AppChatContext {
  snapshot_time_ms?: number;
  frame_status?: string;
  frame_attachment?: boolean;
  frame_thumbnail?: string;
}

interface AppChatModelInfo {
  model_id?: string;
}

interface AppChatUsage {
  [key: string]: unknown;
}

interface AppChatMetadata {
  model?: AppChatModelInfo;
  usage?: AppChatUsage;
}

interface AppChatMessage {
  role: string;
  content: string;
  sources?: AppChatSource[];
  web_sources?: AppChatWebSource[];
  context?: AppChatContext;
  metadata?: AppChatMetadata;
}

interface AppChatMessageOptions {
  context?: AppChatContext;
  notice?: string;
  retry?: string;
  sources?: AppChatSource[];
  webSources?: AppChatWebSource[];
  metadata?: AppChatMetadata;
}

interface AppAskResponse {
  cancelled?: boolean;
  answer?: string;
  notice?: string;
  sources?: AppChatSource[];
  web_sources?: AppChatWebSource[];
  context?: AppChatContext;
  model?: AppChatModelInfo;
  usage?: AppChatUsage;
  messages?: AppChatMessage[];
}

interface AppChatHistoryResponse {
  messages: AppChatMessage[];
}

interface AppFramePreview {
  message: HTMLElement;
  context: AppChatContext;
  controller: AbortController | null;
}

interface AppAskSnapshot {
  videoId: string;
  timeMs: number;
  dataUrl: string;
}

interface AppReadingDocument {
  kind: string;
  title: string;
  available: boolean;
  body: string;
  format_error?: boolean;
  speech_revision?: string;
}

interface AppReadingStatus {
  revision?: number;
  needs_update?: boolean;
  stale_kinds?: string[];
  invalid_format_kinds?: string[];
}

interface AppReadingResponse {
  documents: AppReadingDocument[];
  revision?: number;
  needs_update?: boolean;
  stale_kinds?: string[];
  invalid_format_kinds?: string[];
  speech_providers?: string[];
  speech_voice_choices?: boolean;
  saved_speech?: boolean;
}

interface AppLexiconEntry {
  source: string;
  target: string;
  note?: string;
}

interface AppLexicon {
  entries: AppLexiconEntry[];
  revision: number;
  limit: number;
  max_source_length: number;
}

interface AppCorrectionRule {
  source: string;
  target: string;
  note?: string;
}

interface AppCorrectionLexiconPayload {
  entries: AppCorrectionRule[];
  revision: number;
  limit: number;
  max_field_length: number;
}

interface AppCorrectionLexicon extends AppCorrectionLexiconPayload {
  dirty: boolean;
}

interface AppLanguage {
  id: string;
  code: string;
  label: string;
}

interface AppLanguageCatalogue {
  languages: AppLanguage[];
  max_candidates?: number;
}

interface AppLanguagePicker {
  mode: string;
  select: string;
  candidateRow: string;
  candidateList: string;
  note: string;
  hint: string;
}

interface AppDeviceSummary {
  browser?: string;
  version?: string;
  os?: string;
}

interface AppGeoLocation {
  label?: string;
}

interface AppUserSession {
  jti: string;
  current: boolean;
  device?: AppDeviceSummary;
  ip_address?: string;
  location?: AppGeoLocation;
  last_active_at?: string;
  created_at?: string;
}

interface AppUserSessionList {
  sessions: AppUserSession[];
}

interface AppLoginActivity {
  status?: string;
  risk?: string;
  reason?: string;
  device?: AppDeviceSummary;
  ip_address?: string;
  location?: AppGeoLocation;
  created_at?: string;
  flags?: string[];
}

interface AppLoginActivityList {
  events: AppLoginActivity[];
}

interface AppRevokeResult {
  revoked: number;
}

interface AppPlaylistEntry {
  id?: string | number;
  title?: string;
  thumbnail_url?: string;
  duration_ms?: number | null;
  position?: number | null;
  reason?: string;
}

interface AppPlaylistPreview {
  preview_id?: string;
  playlist_title?: string;
  entries?: AppPlaylistEntry[];
  skipped_entries?: AppPlaylistEntry[];
  skipped_count?: number;
  total_count?: number;
  truncated?: boolean;
  expires_at?: string;
}

interface AppPlaylistEntryNode {
  id: string;
  title: string;
  node: HTMLElement;
  checkbox: HTMLInputElement;
  selectable: boolean;
}

interface AppUrlImportResult extends AppPlaylistPreview {
  video?: AppVideo;
}

interface AppPlaylistConfirmResult {
  videos: AppVideo[];
  imported_count?: number;
  skipped_count?: number;
}

interface AppBatchOperation {
  type: string;
  find?: string;
  replace?: string;
  field?: string;
  case_sensitive?: boolean;
  regex?: boolean;
  limit?: number;
}

interface AppCueOperation {
  type: string;
  id?: string;
  ids?: Array<string | number>;
}

interface AppCaptionOutputMode {
  title: string;
  subtitle: string;
  submit: string;
}

interface AppSubtitleLayoutPayload {
  preview?: AppSubtitleLayoutPayload | null;
  active?: CaptionsLayoutItem | null;
  layout?: { active?: CaptionsLayoutItem | null } | null;
  layouts?: CaptionsLayoutItem[] | null;
  current_revision?: number | null;
  base_subtitle_revision?: number | null;
  content_hash?: string | null;
  warnings?: string[] | null;
  reasons?: string[] | null;
  language_mode?: string | null;
}

interface AppSubtitleLayoutNormalised {
  currentRevision: number | null;
  contentHash: string;
  active: CaptionsLayoutItem | null;
  layouts: CaptionsLayoutItem[];
  warnings: string[];
  reasons: string[];
  preview: AppSubtitleLayoutPayload | null;
}

interface AppSubtitleLayoutPolicy {
  max_width: number;
  max_lines: number;
  max_total_lines: number;
  keep_manual_breaks: boolean;
  protect_format_tags: boolean;
}

interface AppSubtitleLayoutDraft {
  policy: AppSubtitleLayoutPolicy;
  language_mode: string;
  base_subtitle_revision: number;
  content_hash?: string;
}

interface AppHtmlNode {
  nodeType?: number;
  tagName?: string;
  textContent?: string | null;
  children?: AppHtmlNode[];
  getAttribute(name: string): string | null;
}

interface AppSharingInitOptions {
  request: typeof request;
  getVideo: () => AppVideo | null;
  openDialog: typeof openDialog;
  closeDialog: typeof closeDialog;
  dialog: HTMLDialogElement;
  getFolder: () => AppFolder | null | undefined;
}

interface AppSharingApi {
  init: (options: AppSharingInitOptions) => void;
}

interface AppSharingWindow {
  VidoraSharing?: AppSharingApi;
}

interface AppState {
  videos: AppVideo[];
  folders: AppFolder[];
  activeFolders: AppFolder[];
  archivedFolders: AppFolder[];
  video: AppVideo | null;
  currentFolderId: string | null;
  archived: boolean;
  search: string;
  tags: string[];
  libraryTotal: number;
  refreshToken: number;
  videoOpenToken: number;
  searchTimer: number | null;
  selectedVideoIds: Set<string>;
  folderOrder: string[];
  folderOrderRevision: number | null;
  folderOrderFolderId: string | null;
  moveUndos: AppMoveUndo[];
  libraryMutating: boolean;
  draggedVideoId: string | null;
  config: AppConfig;
  session: AppSession;
  toastTimer: number | null;
  saveTimer: number | null;
  currentJob: AppJob | null;
  jobPolling: boolean;
  refreshedJobIds: Set<string>;
  openedTranslationPreviewIds: Set<string>;
  translationPreview: AppTranslationPreview | null;
  translationPreviewOpener: Event | EventTarget | null;
  jobs: AppJob[];
  jobCenterTimer: number | null;
  jobBadgeTimer: number | null;
  elapsedTimer: number | null;
  processingTimer?: number | null;
  folderDialogId: string | null;
  lexicon: AppLexicon;
  correctionLexicon: AppCorrectionLexicon;
  importLanguage: AppLanguageChoice;
  playlistPreviewRequestToken: number;
  playlistPreviewRequestUrl: string;
  playlistImportPreview: AppPlaylistPreview | null;
  playlistSelectedIds: Set<string>;
  playlistEntryNodes: AppPlaylistEntryNode[];
  playlistImportSubmitting: boolean;
  readingStatus: AppReadingStatus;
  languages: AppLanguage[];
  languageMaxCandidates: number;
  subtitleRevisions: AppSubtitleRevision[];
  chatHistory: AppChatMessage[];
  chatToken: number;
  activeGenerationId: string | null;
  activeFramePreview: AppFramePreview | null;
  askSnapshot: AppAskSnapshot | null;
  askFixedTimeMs: number | null;
  askFixedTimeVideoId: string;
  promptHistory: string[];
  promptIndex: number;
  promptDraft: string;
  readingDocuments: AppReadingDocument[];
  activeReadingKind: string;
  activeReadingBody: string;
  editingSegmentId: string | null;
  editingTranslationCueId: string | null;
  splittingTranslationCueId: string | null;
  uploadTargetId: string | null;
  uploadSession: AppUploadSession | null;
  captionOutputMode: string;
  activeSubtitleLayout: CaptionsLayoutItem | null;
  subtitleLayoutHistory: CaptionsLayoutItem[];
  subtitleLayoutDraft: AppSubtitleLayoutDraft | null;
  subtitleLayoutPreview: AppSubtitleLayoutPayload | null;
  subtitleLayoutContentHash: string;
  subtitleLayoutBaseRevision: number | null;
  subtitleLayoutActiveRevision: unknown;
  subtitleLayoutRequestToken: number;
  subtitleLayoutSelectedCue: CaptionsLayoutItem | null;
  subtitleLayoutDialogVideoId: string | null;
}

// 由 frontend/src/app.ts 編譯產生 static/app.js；請勿手動編輯 static/app.js。
const $ = <T extends Element = HTMLElement>(selector: string): T => document.querySelector(selector) as T;
const state: AppState = {
  videos: [], folders: [], activeFolders: [], archivedFolders: [], video: null, currentFolderId: null, archived: false, search: "",
  tags: [], libraryTotal: 0, refreshToken: 0, videoOpenToken: 0, searchTimer: null,
  selectedVideoIds: new Set(), folderOrder: [], folderOrderRevision: null, folderOrderFolderId: null,
  moveUndos: [], libraryMutating: false, draggedVideoId: null,
  config: {}, session: {}, toastTimer: null, saveTimer: null,
  currentJob: null, jobPolling: false, refreshedJobIds: new Set(), openedTranslationPreviewIds: new Set(),
  translationPreview: null, translationPreviewOpener: null,
  jobs: [], jobCenterTimer: null, jobBadgeTimer: null, elapsedTimer: null, folderDialogId: null,
  lexicon: { entries: [], revision: 0, limit: 0, max_source_length: 0},
  correctionLexicon: { entries: [], revision: 0, limit: 0, max_field_length: 0, dirty: false},
  importLanguage: { mode: "auto", ids: [] },
  playlistPreviewRequestToken: 0, playlistPreviewRequestUrl: "",
  playlistImportPreview: null, playlistSelectedIds: new Set(), playlistEntryNodes: [], playlistImportSubmitting: false,
  readingStatus: { revision: 0, needs_update: false, stale_kinds: []},
  languages: [], languageMaxCandidates: 4, subtitleRevisions: [],
  chatHistory: [], chatToken: 0, activeGenerationId: null, activeFramePreview: null, askSnapshot: null,
  askFixedTimeMs: null, askFixedTimeVideoId: "",
  promptHistory: [], promptIndex: -1, promptDraft: "",
  readingDocuments: [], activeReadingKind: "", activeReadingBody: "", editingSegmentId: null,
  editingTranslationCueId: null, splittingTranslationCueId: null, uploadTargetId: null, uploadSession: null,
  captionOutputMode: "embed",
  activeSubtitleLayout: null, subtitleLayoutHistory: [], subtitleLayoutDraft: null,
  subtitleLayoutPreview: null, subtitleLayoutContentHash: "", subtitleLayoutBaseRevision: null,
  subtitleLayoutActiveRevision: null, subtitleLayoutRequestToken: 0,
  subtitleLayoutSelectedCue: null, subtitleLayoutDialogVideoId: null,
};
const libraryVideoButtons = new Map<string, HTMLButtonElement>();
const watchActivity = window.VidoraWatch.create({ player: $<HTMLVideoElement>("#videoPlayer") });
const progressWriter = window.VidoraPlaybackProgress.createWriter(({ videoId, mediaKey }, position) => {
  const video = state.video;
  if (video?.id === videoId && video.media_key === mediaKey) video.last_played_ms = position;
  const listed = state.videos.find((item) => item.id === videoId && item.media_key === mediaKey);
  if (listed) {
    listed.last_played_ms = position;
    const details = libraryVideoButtons.get(videoId)?.querySelector<HTMLSpanElement>(".nav-video-details");
    if (details) renderVideoNavDetails(listed, details);
  }
});
const playbackProgress = window.VidoraPlaybackProgress.track($<HTMLVideoElement>("#videoPlayer"), progressWriter.save);

const AI_KEY_HINT = "請先設定 AI 服務金鑰（VIDORA_CHAT_API_KEY 或 OPENAI_API_KEY）";
const TRANSCRIPTION_KEY_HINT = "請先設定轉錄服務金鑰（VIDORA_TRANSCRIPTION_API_KEY 或 OPENAI_API_KEY）";
declare const VidoraCaptions: CaptionsGlobalApi;
const MISSING_TRANSLATION = VidoraCaptions.MISSING_TRANSLATION;

async function request<T>(path: string, options: RequestInit = {}): Promise<T> {
  const response = await fetch(path, options);
  const type = response.headers.get("content-type") || "";
  let payload: AppErrorPayload = {};
  if (type.includes("application/json")) {
    try { payload = (await response.json()) as AppErrorPayload; } catch { payload = {}; }
  }
  if (!response.ok) {
    if (response.status === 401) window.location.assign("/login");
    const error = new Error(payload.error || payload.message || `Request failed (${response.status})`) as AppRequestError;
    error.status = response.status;
    error.payload = payload;
    error.response = response;
    throw error;
  }
  return payload as unknown as T;
}

function renderSession() {
  const email = state.session.email || "";
  const name = state.session.display_name || "";
  $<HTMLSpanElement>("#sessionName").textContent = name;
  $<HTMLSpanElement>("#sessionName").hidden = !name;
  $<HTMLSpanElement>("#sessionEmail").textContent = email;
  $<HTMLDivElement>("#globalSession").title = email ? `已登入：${email}` : "";
  $<HTMLDivElement>("#globalSession").hidden = !state.session.auth_enabled;
  $<HTMLButtonElement>("#readingVoiceSettingsButton").hidden = !state.session.authenticated;
  $<HTMLDivElement>("#appShell").classList.toggle("authenticated", Boolean(state.session.auth_enabled));
}

function uploadChunk(path: string, blob: Blob, onProgress: (loaded: number) => void) {
  return new Promise<AppUploadStatus>((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("PUT", path);
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    // Bound a stalled chunk so the retry loop can resync instead of hanging forever.
    xhr.timeout = 300000;
    xhr.upload.addEventListener("progress", (event) => {
      if (event.lengthComputable) onProgress(event.loaded);
    });
    xhr.addEventListener("load", () => {
      let payload: AppUploadStatus & AppErrorPayload = {} as AppUploadStatus & AppErrorPayload;
      try { payload = JSON.parse(xhr.responseText || "{}") as AppUploadStatus & AppErrorPayload; } catch { /* Keep the HTTP fallback message. */ }
      if (xhr.status < 200 || xhr.status >= 300) {
        const fallback = xhr.status === 413
          ? "上傳區塊超過伺服器或代理限制，請降低 VIDORA_UPLOAD_CHUNK_BYTES 後重試。"
          : `Request failed (${xhr.status})`;
        const error = new Error(payload.error || fallback) as AppUploadError;
        error.status = xhr.status;
        error.payload = payload;
        reject(error);
      } else {
        resolve(payload);
      }
    });
    xhr.addEventListener("error", () => {
      const error = new Error("上傳連線中斷，請確認網路後重試。") as AppUploadError;
      error.network = true;
      reject(error);
    });
    xhr.addEventListener("timeout", () => {
      const error = new Error("上傳區塊逾時，正在重試。") as AppUploadError;
      error.network = true;
      reject(error);
    });
    xhr.addEventListener("abort", () => reject(new Error("上傳已取消。")));
    xhr.send(blob);
  });
}

async function createUpload(videoId: string, file: File) {
  return request<AppUploadStatus>(`/api/videos/${videoId}/uploads`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      filename: file.name,
      content_type: file.type || "application/octet-stream",
      size: file.size,
    }),
  });
}

async function getUpload(videoId: string, uploadId: string, includeFinalizing = false) {
  const query = includeFinalizing ? "?include_finalizing=1" : "";
  return request<AppUploadStatus>(`/api/videos/${videoId}/uploads/${uploadId}${query}`);
}

async function cancelUpload(session: AppUploadSession | null) {
  if (!session) return;
  try {
    await request<void>(`/api/videos/${session.videoId}/uploads/${session.uploadId}`, { method: "DELETE" });
  } catch { /* An expired session is already gone. */ }
}

async function completeUpload(session: AppUploadSession, query: URLSearchParams) {
  return request<AppUploadResult>(
    `/api/videos/${session.videoId}/uploads/${session.uploadId}/complete?${query.toString()}`,
    { method: "POST" },
  );
}

function retryDelay(error: AppUploadError, retries: number) {
  if (error.status === 429) {
    return Math.min(60, Math.max(1, Number(error.payload?.retry_after) || 5));
  }
  return Math.min(8, 2 ** Math.max(0, retries - 1));
}

function wait(seconds: number) {
  return new Promise<void>((resolve) => setTimeout(resolve, seconds * 1000));
}

/** Open a dialog and remember what to focus when it closes (G13). */
const DIALOG_OPENERS = new Map<HTMLDialogElement, Event | EventTarget | null>();

function openDialog(dialog: HTMLDialogElement | null, opener?: Event | EventTarget | null) {
  if (!dialog) return;
  DIALOG_OPENERS.set(dialog, opener || (typeof document.activeElement !== "undefined" ? document.activeElement as HTMLElement : null));
  if (!dialog.open) dialog.showModal();
}

function closeDialog(dialog: HTMLDialogElement | null) {
  if (!dialog) return;
  const opener = DIALOG_OPENERS.get(dialog) as HTMLElement | null | undefined;
  DIALOG_OPENERS.delete(dialog);
  if (dialog.open) dialog.close();
  // A menu item closes its menu, so the focus goes back to the button that opened that menu.
  const target: HTMLElement | null | undefined = opener?.closest?.("#videoActionsMenu") ? $<HTMLButtonElement>("#moreActionsButton") : opener;
  if (target && typeof target.focus === "function") target.focus();
}

function openDialogById(id: string, opener?: Event | EventTarget | null) {
  return openDialog($<HTMLDialogElement>(id), opener);
}

function closeDialogById(id: string) {
  return closeDialog($<HTMLDialogElement>(id));
}

function anyDialogOpen() {
  return typeof document.querySelector === "function" && document.querySelector("dialog[open]") !== null;
}

let pendingWorkspaceConfirmation: ((accepted: boolean) => void) | null = null;

function confirmWorkspaceAction(title: string, message: string, label: string, destructive = false) {
  if (pendingWorkspaceConfirmation) return Promise.resolve(false);
  const proceed = $("#workspaceConfirmProceed");
  $("#workspaceConfirmTitle").textContent = title;
  $("#workspaceConfirmMessage").textContent = message;
  proceed.textContent = label;
  proceed.classList.toggle("workspace-danger-action", destructive);
  return new Promise<boolean>((resolve) => {
    pendingWorkspaceConfirmation = resolve;
    openDialogById("#workspaceConfirmDialog");
    $("#workspaceConfirmCancel").focus();
  });
}

function settleWorkspaceConfirmation(accepted: boolean) {
  const resolve = pendingWorkspaceConfirmation;
  if (!resolve) return;
  pendingWorkspaceConfirmation = null;
  closeDialogById("#workspaceConfirmDialog");
  resolve(accepted);
}

interface WorkspaceNameAction {
  title: string;
  label: string;
  initialValue: string;
  maxLength: number;
  submitLabel: string;
  isCurrent?: () => boolean;
  save(name: string): Promise<void>;
}

let workspaceNameAction: WorkspaceNameAction | null = null;
let workspaceNameSaving = false;

function openWorkspaceName(action: WorkspaceNameAction) {
  const dialog = $<HTMLDialogElement>("#workspaceNameDialog");
  if (dialog.open || workspaceNameSaving) return;
  workspaceNameAction = action;
  $("#workspaceNameTitle").textContent = action.title;
  $("#workspaceNameLabel").textContent = action.label;
  $("#workspaceNameSubmit").textContent = action.submitLabel;
  const input = $<HTMLInputElement>("#workspaceNameInput");
  input.value = action.initialValue;
  input.maxLength = action.maxLength;
  setWorkspaceNameError("");
  openDialog(dialog);
  input.focus();
}

function setWorkspaceNameError(message: string) {
  const error = $("#workspaceNameError");
  error.textContent = message;
  error.hidden = !message;
}

function closeWorkspaceName() {
  if (workspaceNameSaving) return;
  workspaceNameAction = null;
  closeDialogById("#workspaceNameDialog");
}

function hasWorkspaceNameDraft(): boolean {
  return Boolean(workspaceNameAction && $<HTMLDialogElement>("#workspaceNameDialog").open
    && $<HTMLInputElement>("#workspaceNameInput").value.trim() !== workspaceNameAction.initialValue.trim());
}

async function submitWorkspaceName() {
  const action = workspaceNameAction;
  if (!action || workspaceNameSaving) return;
  const dialog = $<HTMLDialogElement>("#workspaceNameDialog");
  if (!dialog.open) return;
  if (action.isCurrent && !action.isCurrent()) {
    closeWorkspaceName();
    return;
  }
  const input = $<HTMLInputElement>("#workspaceNameInput");
  const name = input.value.trim();
  if (!name) {
    setWorkspaceNameError(`請輸入${action.label}。`);
    input.focus();
    return;
  }
  const cancel = $<HTMLButtonElement>("#workspaceNameCancel");
  const submit = $<HTMLButtonElement>("#workspaceNameSubmit");
  workspaceNameSaving = true;
  input.disabled = cancel.disabled = submit.disabled = true;
  submit.textContent = "儲存中…";
  setWorkspaceNameError("");
  let saved = false;
  try {
    await action.save(name);
    saved = true;
  } catch (error: unknown) {
    setWorkspaceNameError((error as Error).message);
  } finally {
    workspaceNameSaving = false;
    input.disabled = cancel.disabled = submit.disabled = false;
    submit.textContent = action.submitLabel;
    if (saved) closeWorkspaceName();
    else input.focus();
  }
}

function notify(message: string) {
  const toast = $<HTMLDivElement>("#toast");
  toast.textContent = message;
  toast.classList.add("show");
  clearTimeout(state.toastTimer!);
  state.toastTimer = setTimeout(() => toast.classList.remove("show"), 3000);
}

function escapeText(value: string) {
  return String(value || "");
}

function formatTime(milliseconds: number | null | undefined) {
  const total = Math.max(0, Math.floor(Number(milliseconds || 0) / 1000));
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const seconds = total % 60;
  return [hours, minutes, seconds].map((part) => String(part).padStart(2, "0")).join(":");
}

/** Elapsed run time as MM:SS; minutes keep counting past 59 for long jobs. */
function formatElapsed(milliseconds: number | null | undefined) {
  const total = Math.max(0, Math.floor(Number(milliseconds || 0) / 1000));
  const minutes = Math.floor(total / 60);
  const seconds = total % 60;
  return `${String(minutes).padStart(2, "0")}:${String(seconds).padStart(2, "0")}`;
}

function formatDuration(milliseconds: number | null | undefined) {
  if (!milliseconds) return "時間長將在影片載入後更新";
  const total = Math.floor(milliseconds / 1000);
  const minutes = Math.floor(total / 60);
  const seconds = total % 60;
  return `${minutes} 分 ${String(seconds).padStart(2, "0")} 秒`;
}

function formatFileSize(bytes: number | null | undefined) {
  const value = Number(bytes || 0);
  if (value <= 0) return "大小未提供";
  if (value >= 1024 ** 3) return `${(value / 1024 ** 3).toFixed(2)} GB`;
  if (value >= 1024 ** 2) return `${(value / 1024 ** 2).toFixed(1)} MB`;
  return `${Math.max(1, Math.round(value / 1024))} KB`;
}

function formatRelativeDate(value: string | null | undefined) {
  if (!value) return "";
  const then = window.VidoraTime.parse(value);
  if (!then) return "";
  if (Number.isNaN(then.getTime())) return "";
  const minutes = Math.round((Date.now() - then.getTime()) / 60000);
  if (minutes < 1) return "剛剛";
  if (minutes < 60) return `${minutes} 分鐘前`;
  const hours = Math.round(minutes / 60);
  if (hours < 24) return `${hours} 小時前`;
  const days = Math.round(hours / 24);
  if (days < 30) return `${days} 天前`;
  return window.VidoraTime.format(then, { dateOnly: true });
}

function videoTags(video: AppVideo | null | undefined) {
  return Array.isArray(video?.tags) ? video.tags : [];
}

function allKnownTags() {
  const seen = new Map<string, string>();
  state.videos.forEach((video: AppVideo) => {
    videoTags(video).forEach((tag: string) => {
      const key = tag.toLocaleLowerCase();
      if (!seen.has(key)) seen.set(key, tag);
    });
  });
  return [...seen.values()].sort((left, right) => left.localeCompare(right, "zh-Hant"));
}

function libraryFilterActive() {
  return Boolean(state.search.trim()) || state.tags.length > 0;
}

function libraryRequestParams() {
  const params = new URLSearchParams({ archived: state.archived ? "1" : "0" });
  const search = state.search.trim();
  if (search) params.set("q", search);
  if (state.tags.length) params.set("tags", state.tags.join(","));
  return params;
}

function collapseSpaces(value: string | null | undefined) {
  return String(value ?? "").trim().replace(/\s+/g, " ");
}

function videoTitleText(video: AppVideo | null = state.video) {
  return collapseSpaces(video?.translated_title) || collapseSpaces(video?.title) || "影片標題";
}

function renderVideoTitle() {
  if (!state.video) return;
  const original = collapseSpaces(state.video.title);
  const shown = videoTitleText();
  const differs = Boolean(original) && original !== shown;
  const heading = $<HTMLHeadingElement>("#videoTitle");
  if (heading) {
    heading.textContent = shown;
    heading.title = differs ? `原文：${original}` : "";
  }
  const breadcrumb = $<HTMLSpanElement>("#breadcrumbTitle");
  if (breadcrumb) breadcrumb.textContent = differs ? `${shown}（原文：${original}）` : shown;
  const originalLine = $<HTMLParagraphElement>("#videoOriginalTitle");
  if (originalLine) {
    originalLine.hidden = !differs;
    originalLine.textContent = differs ? `原文：${original}` : "";
  }
  const readingTitle = $<HTMLHeadingElement>("#readingTitle");
  if (readingTitle) readingTitle.textContent = `${shown}｜摘要與逐字稿`;
}

function activeSegments() {
  return state.video?.segments || [];
}

function activeTranslationCues() {
  return Array.isArray(state.video?.translation_cues) ? state.video.translation_cues : [];
}

// Editor writes replace the tracks and invalidate their previous playback copy.
function replaceSubtitleTracks(video: AppVideo, segments: AppSegment[], cues?: AppTranslationCue[], revision?: number | null, timeline?: AppVideo["caption_timeline"]) {
  if (timeline) video.caption_timeline = timeline;
  else delete video.caption_timeline;
  video.segments = segments;
  video.segment_count = segments.length;
  if (Array.isArray(cues)) video.translation_cues = cues;
  if (typeof revision === "number") video.current_subtitle_revision = revision;
}

// Before v1.125, a timeline was only sent for repaired timestamps.
function repairedCaptionTimeline(video: AppVideo | null) {
  const timeline = video?.caption_timeline;
  return timeline?.repaired === false ? undefined : timeline;
}

// The server combines adjacent rows and keeps the first id. Resolve
// against the unfiltered original order before applying the editor search.
function playbackCueLookup(video: AppVideo | null) {
  const timeline = repairedCaptionTimeline(video);
  const playback = timeline?.seek_cues ?? timeline?.translation_cues;
  if (!playback?.length) return (cue: AppTranslationCue) => cue;
  const playbackByOriginalId = new Map(playback.map((cue) => [String(cue.id), cue]));
  let retained: AppTranslationCue | undefined;
  for (const original of video?.translation_cues ?? []) {
    const id = String(original.id);
    const exact = playbackByOriginalId.get(id);
    if (exact) {
      retained = exact;
    } else if (original.source_segment_ids?.length === 1 &&
        retained?.source_segment_ids?.some((source) => String(source) === String(original.source_segment_ids?.[0]))) {
      playbackByOriginalId.set(id, retained);
    } else {
      retained = undefined;
    }
  }
  return (cue: AppTranslationCue) => playbackByOriginalId.get(String(cue.id)) ?? cue;
}

function setTranslationCues(result: AppTranslationCueResponse) {
  if (!state.video) return;
  replaceSubtitleTracks(state.video, result.segments ?? state.video.segments, result.translation_cues ?? [], result.revision, result.caption_timeline);
  renderTranscript();
  renderCurrentCaption();
}

function clearSubtitleLayoutPreview() {
  state.subtitleLayoutDraft = null;
  state.subtitleLayoutPreview = null;
  const preview = $<HTMLDivElement>("#subtitleLayoutPreview");
  const summary = $<HTMLDivElement>("#subtitleLayoutSummary");
  if (preview) preview.replaceChildren();
  if (summary) {
    summary.hidden = true;
    summary.textContent = "";
  }
}

function clearSubtitleLayoutState() {
  state.activeSubtitleLayout = null;
  state.subtitleLayoutHistory = [];
  state.subtitleLayoutContentHash = "";
  state.subtitleLayoutBaseRevision = null;
  state.subtitleLayoutActiveRevision = null;
  state.subtitleLayoutSelectedCue = null;
  clearSubtitleLayoutPreview();
}

function subtitleLayoutItems(value: unknown) {
  return VidoraCaptions.layoutItems(value as CaptionsLayoutValue);
}

function normaliseSubtitleLayoutPayload(payload: unknown): AppSubtitleLayoutNormalised {
  const source = (payload && typeof payload === "object" ? payload : {}) as AppSubtitleLayoutPayload;
  const nested = source.preview && typeof source.preview === "object" ? source.preview : null;
  const active = source.active || source.layout?.active || nested?.active || null;
  const layouts = Array.isArray(source.layouts) ? source.layouts
    : Array.isArray(nested?.layouts) ? nested.layouts
      : subtitleLayoutItems(source);
  return {
    currentRevision: source.current_revision ?? nested?.current_revision ?? source.base_subtitle_revision ?? null,
    contentHash: source.content_hash || nested?.content_hash || "",
    active,
    layouts,
    warnings: source.warnings || nested?.warnings || [],
    reasons: source.reasons || nested?.reasons || [],
    preview: source.preview || (Array.isArray(layouts) ? { ...source, layouts } : null),
  };
}

function canonicalCaptionLanguage(value: unknown) {
  return VidoraCaptions.canonicalLanguage(value as CaptionsLanguageValue);
}

function subtitleLayoutLanguageMode(value: unknown) {
  return VidoraCaptions.layoutLanguage(value as CaptionsLayoutItem | null | undefined);
}

function activeCaptionLanguageDefault() {
  return subtitleLayoutLanguageMode(state.activeSubtitleLayout) || "bilingual";
}

function playerCaptionMode() {
  return VidoraCaptions.playbackMode(state.video?.settings as unknown as CaptionsSettings, state.activeSubtitleLayout);
}

function playerCaptionSelection() {
  return playerCaptionMode();
}

function selectPlayerCaptionMode(mode: string) {
  if (!state.video || !["none", "translated", "bilingual"].includes(mode)) return;
  state.video.settings = { ...state.video.settings,
    caption_language_override: canonicalCaptionLanguage(mode) };
  $<HTMLSelectElement>("#captionModeSelect").value = mode;
  saveSettings();
  syncCaptionModeButtons();
}

function subtitleLayoutCueFor(segment: unknown, index: number, layout: CaptionsLayoutValue = state.activeSubtitleLayout) {
  return VidoraCaptions.layoutCueFor(segment as CaptionsSegment | null | undefined, index, layout);
}

function explicitSubtitleLines(cue: CaptionsLayoutItem, language: "source" | "translated") {
  if (!cue || typeof cue !== "object") return [];
  const direct = language === "source" ? cue.source_lines : cue.translated_lines;
  const nested = (cue[language] as CaptionsLayoutLineDetail | undefined)?.lines;
  const lines = Array.isArray(direct) ? direct as string[] : nested;
  return Array.isArray(lines) ? lines.map((line) => String(line ?? "")) : [];
}

function currentSubtitleLayoutRevision() {
  return state.video?.current_subtitle_revision ?? state.subtitleLayoutBaseRevision ?? 0;
}

function subtitleLayoutBaseBody() {
  const body: { base_subtitle_revision: number; content_hash?: string } = {
    base_subtitle_revision: currentSubtitleLayoutRevision(),
  };
  if (state.subtitleLayoutContentHash) body.content_hash = state.subtitleLayoutContentHash;
  return body;
}

function subtitleLayoutIsCurrent(layout: CaptionsLayoutItem | null | undefined) {
  if (!layout) return false;
  const revision = Number(layout.base_subtitle_revision);
  if (Number.isFinite(revision) && state.subtitleLayoutBaseRevision != null
      && revision !== Number(state.subtitleLayoutBaseRevision)) return false;
  if (layout.content_hash && state.subtitleLayoutContentHash
      && layout.content_hash !== state.subtitleLayoutContentHash) return false;
  return true;
}

function renderSubtitleLayoutPreview(payload: AppSubtitleLayoutPayload | null | undefined) {
  const preview = $<HTMLDivElement>("#subtitleLayoutPreview");
  const summary = $<HTMLDivElement>("#subtitleLayoutSummary");
  if (!preview || !summary) return;
  preview.replaceChildren();
  const normalised = normaliseSubtitleLayoutPayload(payload);
  const rows = subtitleLayoutItems(normalised.preview || payload);
  const warnings = [...normalised.warnings, ...normalised.reasons];
  const languageMode = normalised.preview?.language_mode || payload?.language_mode || "bilingual";
  summary.hidden = false;
  summary.textContent = `${rows.length} 個字幕片段 · ${languageMode === "original" ? "原文" : languageMode === "translated" ? "繁中" : "雙語"} · ${warnings.length ? `有 ${warnings.length} 個閱讀提示，仍保留完整內容` : "未發現排版警告"}`;
  rows.forEach((cue: CaptionsLayoutItem, index: number) => {
    const item = document.createElement("div");
    item.className = "subtitle-layout-preview-item";
    item.setAttribute("role", "listitem");
    const title = document.createElement("strong");
    title.textContent = `字幕 ${cue.ordinal ?? index + 1}`;
    item.append(title);
    const languageMode = normalised.preview?.language_mode || payload?.language_mode || "bilingual";
    const sections: Array<[string, string[]]> = [];
    if (languageMode !== "translated") sections.push(["原文", explicitSubtitleLines(cue, "source")]);
    if (languageMode !== "original") sections.push(["繁中", explicitSubtitleLines(cue, "translated")]);
    sections.forEach(([label, lines]) => {
      if (!lines.length) return;
      const text = document.createElement("pre");
      text.textContent = `${label}：${lines.join("\n")}`;
      item.append(text);
    });
    preview.append(item);
  });
}
async function loadSubtitleLayouts(videoId: string, token: number = state.subtitleLayoutRequestToken) {
  const base = `/api/videos/${videoId}/subtitle-layouts`;
  try {
    const [collectionPayload, activePayload] = await Promise.all([
      request<AppSubtitleLayoutPayload>(base),
      request<AppSubtitleLayoutPayload>(`${base}/active`),
    ]);
    if (token !== state.subtitleLayoutRequestToken || state.video?.id !== videoId) return;
    const collection = normaliseSubtitleLayoutPayload(collectionPayload);
    const activeResult = normaliseSubtitleLayoutPayload(activePayload);
    state.subtitleLayoutBaseRevision = collection.currentRevision ?? activeResult.currentRevision
      ?? state.video?.current_subtitle_revision ?? 0;
    state.subtitleLayoutContentHash = collection.contentHash || activeResult.contentHash || "";
    state.subtitleLayoutHistory = collection.layouts || [];
    const candidate = activeResult.active || collection.active;
    state.activeSubtitleLayout = subtitleLayoutIsCurrent(candidate) ? candidate : null;
    state.subtitleLayoutActiveRevision = state.activeSubtitleLayout?.layout_revision ?? null;
    $<HTMLSelectElement>("#captionModeSelect").value = playerCaptionSelection();
    syncCaptionModeButtons();
    renderCurrentCaption();
  } catch (error: unknown) {
    if (token !== state.subtitleLayoutRequestToken || state.video?.id !== videoId) return;
    // Layout support is additive; a legacy server must not make the player unusable.
    state.activeSubtitleLayout = null;
    state.subtitleLayoutHistory = [];
    state.subtitleLayoutContentHash = "";
    state.subtitleLayoutBaseRevision = state.video?.current_subtitle_revision ?? 0;
    state.subtitleLayoutActiveRevision = null;
    $<HTMLSelectElement>("#captionModeSelect").value = playerCaptionSelection();
    syncCaptionModeButtons();
    renderCurrentCaption();
    if ((error as AppRequestError).status !== 404) notify(`字幕排版載入失敗：${(error as Error).message}`);
  }
}

async function refreshSubtitleLayoutsAfterMutation(videoId: string) {
  if (!state.video || state.video.id !== videoId) return;
  state.subtitleLayoutRequestToken += 1;
  clearSubtitleLayoutState();
  await loadSubtitleLayouts(videoId, state.subtitleLayoutRequestToken);
}

async function fetchLibraryVideos(params: URLSearchParams) {
  const query = new URLSearchParams(params);
  query.set("limit", "200");
  const videos: AppVideo[] = [];
  let total;
  do {
    query.set("offset", String(videos.length));
    const page = await request<AppVideoPage>(`/api/videos?${query}`);
    const batch = page.videos || [];
    videos.push(...batch);
    total = page.total ?? videos.length;
    if (!batch.length && videos.length < total) throw new Error("影片清單載入不完整，請重新整理。");
  } while (videos.length < total);
  return { videos, total };
}

interface AppLibraryRefreshOptions {
  saveProgress?: boolean;
  listOnly?: boolean;
  canAutoSelect?: () => boolean;
}

let activeLibraryRefresh: Promise<void> | null = null;
let libraryBrowsingRevision = 0;

function refreshVideos(preferredId?: string | null, options: AppLibraryRefreshOptions = {}): Promise<void> {
  const refresh = loadLibraryVideos(preferredId, options);
  activeLibraryRefresh = refresh;
  return refresh.finally(() => {
    if (activeLibraryRefresh === refresh) activeLibraryRefresh = null;
  });
}

async function refreshLibraryInBackground(videoId?: string, canAutoSelect?: () => boolean): Promise<void> {
  // Let a folder or filter change already in flight finish first.
  while (activeLibraryRefresh) await activeLibraryRefresh.catch(() => {});
  await refreshVideos(videoId, { saveProgress: false, listOnly: !canAutoSelect, canAutoSelect });
}

async function loadLibraryVideos(
  preferredId: string | null | undefined = state.video?.id,
  options: AppLibraryRefreshOptions = {},
) {
  if (options.saveProgress !== false) playbackProgress.flush();
  const token = ++state.refreshToken;
  const openToken = state.videoOpenToken;
  const [activeFolderPayload, archivedFolderPayload, videoPayload, undoPayload] = await Promise.all([
    request<AppFolderList>("/api/folders?archived=0"),
    request<AppFolderList>("/api/folders?archived=1"),
    fetchLibraryVideos(libraryRequestParams()),
    request<AppMoveUndoList>("/api/videos/move-undos"),
  ]);
  if (token !== state.refreshToken) return;  // a newer refresh already rendered
  state.activeFolders = activeFolderPayload.folders || [];
  state.archivedFolders = archivedFolderPayload.folders || [];
  state.folders = state.archived ? state.archivedFolders : state.activeFolders;
  state.videos = videoPayload.videos || [];
  state.libraryTotal = videoPayload.total ?? state.videos.length;
  if (!state.folders.some((folder: AppFolder) => folder.id === state.currentFolderId)) {
    state.currentFolderId = state.folders[0]?.id || null;
  }
  const folderId = state.currentFolderId;
  const ordered: AppFolderOrder = folderId ? await request<AppFolderOrder>(`/api/folders/${encodeURIComponent(folderId)}/order`) : { videos: [], revision: null };
  if (token !== state.refreshToken) return;
  state.folderOrder = ordered.videos.map((video) => video.id);
  state.folderOrderRevision = ordered.revision;
  state.folderOrderFolderId = folderId;
  state.moveUndos = undoPayload.undos || [];
  const visibleIds = new Set(visibleLibraryVideos().map((video) => video.id));
  state.selectedVideoIds = new Set([...state.selectedVideoIds].filter((id) => visibleIds.has(id)));
  populateFolderSelect();
  renderFolderNav();
  renderVideoNav();
  renderTagFilter();
  const visibleVideos = visibleLibraryVideos();
  // The viewer may have switched videos while this refresh was in flight; their
  // choice wins over the video that was open when the refresh started.
  if (options.listOnly || openToken !== state.videoOpenToken) return;
  const canAutoSelect = options.canAutoSelect;
  if (canAutoSelect && preferredId) {
    await openVideo(preferredId, () => {
      const currentId = state.video?.id || "";
      if (token !== state.refreshToken) return false;
      if (currentId === preferredId) return isViewingVideo(preferredId);
      if ((currentHashVideoId() || "") !== currentId) return false;
      return canAutoSelect() && !chapterController.hasDraft() && !hasWorkspaceNameDraft()
        && visibleLibraryVideos().some((video) => video.id === preferredId);
    });
    return;
  }
  const nextId = preferredId && visibleVideos.some((video) => video.id === preferredId)
    ? preferredId
    : null;
  if (nextId) await openVideo(nextId);
  else clearOpenVideo();
}

function clearOpenVideo() {
  closeDialogById("#readingDialog");
  readingCloudAudio?.stop();
  if (state.video) libraryBrowsingRevision += 1;
  playbackProgress.setTarget(null);
  watchActivity.setSource(null);
  if (state.activeGenerationId) void stopGeneration();
  state.videoOpenToken += 1;
  state.subtitleLayoutRequestToken += 1;
  state.chatToken += 1;
  state.video = null;
  showAudioBackground(null);
  state.currentJob = null;
  state.askSnapshot = null;
  state.askFixedTimeMs = null;
  state.askFixedTimeVideoId = "";
  clearVideoPlayback();
  const player = $<HTMLVideoElement>("#videoPlayer");
  player.pause();
  player.removeAttribute("src");
  delete player.dataset.mediaKey;
  delete player.dataset.resumeApplied;
  player.load();
  player.hidden = true;
  playbackNotice("");
  clearSubtitleLayoutState();
  captionEngine.clear();
  chapterController.clear();
  renderProcessingStatus(null);
  showVideoInAddressBar("");
  highlightLibraryVideo(null);
  saveLibrarySelection();
  $<HTMLDivElement>("#emptyState").hidden = false;
  $("#studyView").hidden = true;
  $<HTMLHeadingElement>("#videoTitle").textContent = "影片標題";
  $<HTMLSpanElement>("#videoCount").textContent = String(visibleLibraryVideos().length);
}

function populateFolderSelect() {
  const selects = [$<HTMLSelectElement>("#urlImportFolderSelect"), $<HTMLSelectElement>("#uploadFolderSelect"), $<HTMLSelectElement>("#moveVideoFolderSelect")].filter(Boolean);
  selects.forEach((target) => {
    target.replaceChildren();
    state.activeFolders.filter((folder: AppFolder) => !folder.archived).forEach((folder: AppFolder) => {
      const option = document.createElement("option");
      option.value = folder.id;
      option.textContent = folder.name;
      target.append(option);
    });
  });
  $<HTMLSelectElement>("#urlImportFolderSelect").value = activeFolderId(state.currentFolderId) || "";
  $<HTMLSelectElement>("#uploadFolderSelect").value = activeFolderId(state.currentFolderId) || "";
  if (state.video?.folder_id) $<HTMLSelectElement>("#moveVideoFolderSelect").value = state.video.folder_id;
  $(".move-video-action").hidden = state.archived || !state.activeFolders.length;
}

function activeFolderId(preferredId: string | null = state.currentFolderId) {
  return state.activeFolders.find((folder: AppFolder) => folder.id === preferredId)?.id
    || state.activeFolders[0]?.id
    || null;
}

function createFolder() {
  openWorkspaceName({
    title: "新增資料夾", label: "資料夾名稱", initialValue: "", maxLength: 120, submitLabel: "建立資料夾",
    async save(name) {
      const result = await request<AppFolderResponse>("/api/folders", {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name }),
      });
      state.currentFolderId = result.folder.id;
      try {
        await refreshVideos();
        notify("資料夾已建立");
      } catch (error: unknown) {
        notify(`資料夾已建立。無法更新清單：${(error as Error).message}`);
      }
    },
  });
}

function renderVideoTags() {
  const editor = $<HTMLDivElement>("#tagEditor");
  const list = $<HTMLSpanElement>("#videoTagList");
  const tags = videoTags(state.video);
  editor.hidden = !state.video;
  list.replaceChildren();
  tags.forEach((tag: string) => {
    const chip = document.createElement("span");
    chip.className = "tag-chip";
    const label = document.createElement("button");
    label.type = "button";
    label.className = "tag-label";
    label.textContent = tag;
    label.title = "以此標籤篩選媒體庫";
    label.addEventListener("click", () => toggleTagFilter(tag));
    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "tag-remove";
    remove.textContent = "×";
    remove.setAttribute("aria-label", `移除標籤 ${tag}`);
    remove.addEventListener("click", () => saveVideoTags(tags.filter((item: string) => item !== tag)));
    chip.append(label, remove);
    list.append(chip);
  });
  const suggestions = $<HTMLDataListElement>("#tagSuggestions");
  suggestions.replaceChildren();
  allKnownTags()
    .filter((tag) => !tags.includes(tag))
    .forEach((tag) => {
      const option = document.createElement("option");
      option.value = tag;
      suggestions.append(option);
    });
}

function renderTagFilter() {
  const bar = $<HTMLDivElement>("#tagFilterBar");
  const list = $<HTMLSpanElement>("#activeTagList");
  bar.hidden = !state.tags.length;
  list.replaceChildren();
  state.tags.forEach((tag: string) => {
    const chip = document.createElement("button");
    chip.type = "button";
    chip.className = "tag-chip active";
    chip.textContent = `${tag} ×`;
    chip.setAttribute("aria-label", `取消標籤篩選 ${tag}`);
    chip.addEventListener("click", () => toggleTagFilter(tag));
    list.append(chip);
  });
}

async function toggleTagFilter(tag: string) {
  libraryBrowsingRevision += 1;
  const key = tag.toLocaleLowerCase();
  const existing = state.tags.some((item: string) => item.toLocaleLowerCase() === key);
  state.tags = existing
    ? state.tags.filter((item: string) => item.toLocaleLowerCase() !== key)
    : [...state.tags, tag];
  await refreshVideos(undefined, { saveProgress: false });
}

async function saveVideoTags(tags: string[]) {
  if (!state.video) return;
  try {
    const payload = await request<AppVideoResponse>(`/api/videos/${state.video.id}`, {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ tags }),
    });
    const index = state.videos.findIndex((video: AppVideo) => video.id === state.video!.id);
    if (index >= 0) state.videos[index] = { ...state.videos[index], tags: payload.video.tags };
    state.video = { ...state.video, tags: payload.video.tags };
    renderVideoTags();
    renderVideoNav();
    if (libraryFilterActive()) {
      // A tag edit can move the video in or out of the active filter.
      await refreshVideos(state.video.id, { saveProgress: false });
    }
  } catch (error: unknown) { notify((error as Error).message); }
}

async function commitTagInput() {
  const input = $<HTMLInputElement>("#tagInput");
  const value = collapseSpaces(input.value).slice(0, 40);
  input.value = "";
  if (!value || !state.video) return;
  const tags = videoTags(state.video);
  if (tags.some((tag: string) => tag.toLocaleLowerCase() === value.toLocaleLowerCase())) return;
  await saveVideoTags([...tags, value]);
}

function folderScopeText(folder: AppFolder) {
  const playable = folder.playable_count;
  return [
    `${folder.video_count} 部影片`,
    playable ? `其中 ${playable} 部有媒體檔案` : playable === 0 ? "沒有媒體檔案" : "",
    folder.total_duration_ms ? `總時長 ${formatDuration(folder.total_duration_ms)}` : "",
    folder.media_size_bytes ? `媒體大小 ${formatFileSize(folder.media_size_bytes)}` : "",
  ].filter(Boolean).join(" · ");
}

function openFolderDialog(folder: AppFolder) {
  state.folderDialogId = folder.id;
  const dialog = $<HTMLDialogElement>("#folderDialog");
  const archived = Boolean(folder.archived);
  $<HTMLHeadingElement>("#folderDialogTitle").textContent = folder.name;
  $<HTMLParagraphElement>("#folderDialogMeta").textContent = archived ? "已封存資料夾" : "使用中的資料夾";
  $<HTMLInputElement>("#folderNameInput").value = folder.name;
  $<HTMLParagraphElement>("#folderDialogScope").textContent = folderScopeText(folder);
  $<HTMLParagraphElement>("#folderDialogError").hidden = true;
  $<HTMLButtonElement>("#folderRestoreButton").hidden = !archived;
  $<HTMLButtonElement>("#folderArchiveButton").hidden = archived;
  $<HTMLButtonElement>("#folderDeleteButton").hidden = !archived;
  $<HTMLButtonElement>("#folderSaveButton").hidden = archived;
  $<HTMLInputElement>("#folderNameInput").disabled = archived;
  dialog.showModal();
  if (!archived) $<HTMLInputElement>("#folderNameInput").select();
}

function folderDialogError(message: string) {
  const box = $<HTMLParagraphElement>("#folderDialogError");
  box.textContent = message;
  box.hidden = !message;
}

function currentFolderDialogFolder() {
  if (!$<HTMLDialogElement>("#folderDialog").open) return null;
  return [...state.activeFolders, ...state.archivedFolders]
    .find((folder) => folder.id === state.folderDialogId) || null;
}

async function updateFolder(folderId: string, values: AppFolderUpdate, message: string, apply?: () => void) {
  try {
    await request(`/api/folders/${folderId}`, {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify(values),
    });
    if (apply) apply();
    $<HTMLDialogElement>("#folderDialog").close();
    await refreshVideos();
    notify(message);
    return true;
  } catch (error: unknown) {
    folderDialogError((error as Error).message);
    return false;
  }
}

async function deleteFolder(folder: AppFolder) {
  const { id, archived, library_revision: revision } = folder;
  if (!archived || revision === undefined) {
    folderDialogError("無法確認資料夾版本，請重新整理影片庫。");
    return;
  }
  const scope = folderScopeText(folder);
  if (!await confirmWorkspaceAction(
    `永久刪除「${folder.name}」？`,
    `刪除範圍：${scope}，以及這些影片的字幕版本、閱讀素材與工作紀錄。磁碟或 S3 中的媒體檔案會一併清除，無法復原。`,
    "永久刪除", true,
  ) || currentFolderDialogFolder()?.id !== id) return;
  try {
    const result = await request<AppFolderDeleteResult>(`/api/folders/${id}?expected_revision=${revision}`, { method: "DELETE" });
    $<HTMLDialogElement>("#folderDialog").close();
    if (state.currentFolderId === id) state.currentFolderId = null;
    await refreshVideos();
    notify(`已刪除「${result.name}」與 ${result.video_count} 部影片`);
  } catch (error: unknown) {
    folderDialogError((error as Error).message);
  }
}

function visibleLibraryVideos() {
  // Searching and tag filtering happen on the server, which matches a video's own
  // title and file name; a parent folder name never makes a video match.
  if (libraryFilterActive()) return state.videos;
  const videos = state.videos.filter((video: AppVideo) => !state.currentFolderId || video.folder_id === state.currentFolderId);
  if (!state.currentFolderId) return videos;
  const positions = new Map<string, number>(state.folderOrder.map((id, index) => [id, index] as [string, number]));
  return videos.sort((a, b) => (positions.get(a.id) ?? Infinity) - (positions.get(b.id) ?? Infinity));
}

function canReorderLibrary() {
  return Boolean(state.currentFolderId) && state.folderOrderFolderId === state.currentFolderId
    && Number.isInteger(state.folderOrderRevision) && state.folderOrder.length <= 1000
    && !state.archived && !libraryFilterActive() && !state.libraryMutating;
}

function renderLibraryActions() {
  const select = $<HTMLSelectElement>("#bulkMoveFolderSelect");
  if (!select) return;
  const previous = select.value;
  select.replaceChildren();
  state.activeFolders.filter((folder: AppFolder) => !folder.archived).forEach((folder: AppFolder) => {
    const option = document.createElement("option");
    option.value = folder.id;
    option.textContent = folder.name;
    select.append(option);
  });
  if (state.activeFolders.some((folder: AppFolder) => folder.id === previous)) select.value = previous;
  $<HTMLSpanElement>("#librarySelectionCount").textContent = `已選 ${state.selectedVideoIds.size} 部`;
  $<HTMLDivElement>("#libraryBulkActions").dataset.count = String(state.selectedVideoIds.size);
  $<HTMLDivElement>("#libraryBulkActions").hidden = state.archived;
  select.disabled = state.libraryMutating;
  $<HTMLButtonElement>("#bulkMoveButton").disabled = state.libraryMutating || !state.selectedVideoIds.size || !state.activeFolders.length;
  $<HTMLButtonElement>("#clearVideoSelection").disabled = state.libraryMutating || !state.selectedVideoIds.size;
  $<HTMLButtonElement>("#shareFolderButton").hidden = state.archived || !state.currentFolderId;
  $<HTMLButtonElement>("#shareFolderButton").disabled = state.libraryMutating;
  $<HTMLParagraphElement>("#folderOrderHelp").hidden = !state.currentFolderId || state.archived;
  $<HTMLParagraphElement>("#folderOrderHelp").textContent = libraryFilterActive() ? "清除搜尋與標籤篩選後可調整順序。" : state.folderOrder.length > 1000 ? "資料夾超過 1,000 部影片，無法一次調整完整排序。" : "拖曳或用 ↑ ↓ 調整順序（自動儲存）";
  renderMoveUndos();
}

function renderMoveUndos() {
  const list = $<HTMLDivElement>("#moveUndoList");
  list.replaceChildren();
  const undos = state.moveUndos.filter((undo: AppMoveUndo) => Date.parse(undo.expires_at) > Date.now());
  $("#moveUndoSection").hidden = !undos.length;
  undos.forEach((undo: AppMoveUndo) => {
    const button = document.createElement("button");
    button.type = "button";
    button.className = "text-button";
    window.VidoraTime.watch(button, () => {
      button.textContent = `復原 ${undo.video_count} 部移動（${window.VidoraTime.format(undo.created_at)}）`;
      button.title = `到期：${window.VidoraTime.format(undo.expires_at, { withZone: true })}；不恢復分享授權`;
    });
    button.disabled = state.libraryMutating;
    button.addEventListener("click", () => undoLibraryMove(undo.id));
    list.append(button);
  });
}

async function undoLibraryMove(undoId: string) {
  if (state.libraryMutating) return;
  state.libraryMutating = true;
  renderVideoNav();
  try {
    await request(`/api/videos/move-undos/${encodeURIComponent(undoId)}/undo`, { method: "POST" });
    state.selectedVideoIds.clear();
    await refreshVideos(undefined, { saveProgress: false });
    notify("已還原原資料夾與排序；分享授權不會自動恢復");
  } catch (error: unknown) {
    if ((error as AppRequestError).status === 409) await refreshVideos(undefined, { saveProgress: false }).catch(() => {});
    notify((error as Error).message);
  } finally { state.libraryMutating = false; renderVideoNav(); }
}

async function reorderFolderVideo(videoId: string, targetId: string) {
  if (!canReorderLibrary() || videoId === targetId) return;
  const folderId = state.currentFolderId;
  const order = [...state.folderOrder];
  const from = order.indexOf(videoId);
  const to = order.indexOf(targetId);
  if (from < 0 || to < 0) return;
  order.splice(from, 1);
  order.splice(to, 0, videoId);
  state.libraryMutating = true;
  renderVideoNav();
  try {
    await request<void>(`/api/folders/${encodeURIComponent(folderId!)}/order`, {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ video_ids: order, expected_revision: state.folderOrderRevision }),
    });
    await refreshVideos(state.video?.id, { saveProgress: false });
    notify("影片順序已儲存");
  } catch (error: unknown) {
    if ((error as AppRequestError).status === 409) {
      state.folderOrderRevision = null;
      await refreshVideos(state.video?.id, { saveProgress: false }).catch(() => {});
    }
    notify((error as Error).message);
  }
  finally {
    state.libraryMutating = false;
    renderVideoNav();
    document.querySelector<HTMLElement>(`[data-library-video="${videoId}"]`)?.focus();
  }
}

async function moveSelectedVideos() {
  const folderId = $<HTMLSelectElement>("#bulkMoveFolderSelect").value;
  if (state.libraryMutating || !state.selectedVideoIds.size || !state.activeFolders.some((folder: AppFolder) => folder.id === folderId && !folder.archived)) return;
  state.libraryMutating = true;
  renderVideoNav();
  try {
    await request<void>("/api/videos/move", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ video_ids: [...state.selectedVideoIds], folder_id: folderId }),
    });
    state.selectedVideoIds.clear();
    await refreshVideos(undefined, { saveProgress: false });
    notify("已移動所選影片，24 小時內可復原；不自動恢復分享授權");
  } catch (error: unknown) { notify((error as Error).message); }
  finally { state.libraryMutating = false; renderVideoNav(); }
}

function renderFolderNav() {
  const nav = $("#folderList");
  nav.replaceChildren();
  const query = state.search.trim().toLocaleLowerCase();
  const folders = state.folders.filter((folder: AppFolder) => !query || folder.name.toLocaleLowerCase().includes(query));
  folders.forEach((folder: AppFolder) => {
    const row = document.createElement("div");
    row.className = `folder-row${state.currentFolderId === folder.id ? " active" : ""}`;
    const select = document.createElement("button");
    select.className = "folder-select";
    select.type = "button";
    select.setAttribute("aria-current", String(state.currentFolderId === folder.id));
    const name = document.createElement("span");
    name.className = "folder-name";
    name.textContent = folder.name;
    const count = document.createElement("span");
    count.className = "folder-count";
    count.textContent = String(folder.video_count || 0);
    const summary = document.createElement("span");
    summary.className = "folder-meta";
    const parts = [`${folder.video_count || 0} 部`];
    if (folder.total_duration_ms) parts.push(formatDuration(folder.total_duration_ms));
    if (folder.media_size_bytes) parts.push(formatFileSize(folder.media_size_bytes));
    window.VidoraTime.watch(summary, () => {
      const updated = formatRelativeDate(folder.updated_at);
      summary.textContent = [...parts, ...(updated ? [`更新 ${updated}`] : [])].join(" · ");
      summary.title = [
        `${folder.video_count || 0} 部影片`,
        folder.playable_count ? `可播放 ${folder.playable_count} 部` : "",
        folder.total_duration_ms ? `總時長 ${formatDuration(folder.total_duration_ms)}` : "",
        folder.media_size_bytes ? `媒體大小 ${formatFileSize(folder.media_size_bytes)}` : "",
        folder.updated_at ? `更新時間 ${window.VidoraTime.format(folder.updated_at, { withZone: true })}` : "",
      ].filter(Boolean).join(" · ");
    });
    select.append(name, count, summary);
    select.addEventListener("click", () => {
      libraryBrowsingRevision += 1;
      state.currentFolderId = folder.id;
      state.selectedVideoIds.clear();
      state.folderOrder = [];
      saveLibrarySelection();
      refreshVideos(null).catch((error: unknown) => notify((error as Error).message));
    });
    const actions = document.createElement("button");
    actions.type = "button";
    actions.className = "folder-actions";
    actions.textContent = "⋯";
    actions.setAttribute("aria-label", `管理資料夾：${folder.name}`);
    actions.title = state.archived ? "還原資料夾" : "重新命名或封存資料夾";
    actions.addEventListener("click", (event) => {
      event.stopPropagation();
      openFolderDialog(folder);
    });
    row.append(select, actions);
    nav.append(row);
  });
  if (!folders.length) {
    const empty = document.createElement("p");
    empty.className = "library-empty-note";
    empty.textContent = query ? "沒有符合的資料夾" : "目前沒有資料夾";
    nav.append(empty);
  }
  $<HTMLButtonElement>("#activeFolderTab").classList.toggle("active", !state.archived);
  $<HTMLButtonElement>("#activeFolderTab").setAttribute("aria-selected", String(!state.archived));
  $<HTMLButtonElement>("#archivedFolderTab").classList.toggle("active", state.archived);
  $<HTMLButtonElement>("#archivedFolderTab").setAttribute("aria-selected", String(state.archived));
  $<HTMLSpanElement>("#activeFolderCount").textContent = String(state.activeFolders.length);
  $<HTMLSpanElement>("#archivedFolderCount").textContent = String(state.archivedFolders.length);
  $<HTMLButtonElement>("#newFolderButton").hidden = state.archived;
}

// A position inside the final 1.5 seconds is the end of the video, not a place
// playback will be restored to, so the list can mark it as finished.
function playbackCompleted(positionMs: number | null | undefined, durationMs: number | null | undefined) {
  const position = Number(positionMs), duration = Number(durationMs);
  return Number.isFinite(position) && position > 0 && Number.isFinite(duration) && duration > 0 &&
    position >= duration - 1500;
}

function renderVideoNavDetails(video: AppVideo, details: HTMLSpanElement) {
  const extension = video.filename?.includes(".") ? video.filename.split(".").pop()!.toUpperCase() : "";
  const completed = playbackCompleted(video.last_played_ms, video.duration_ms);
  const lastPlayed = completed ? "✓ 已看完"
    : video.last_played_ms > 0 ? `上次 ${formatTime(video.last_played_ms)}` : formatFileSize(video.media_size_bytes);
  const tags = videoTags(video);
  const tagHint = tags.length ? `#${tags.slice(0, 2).join(" #")}${tags.length > 2 ? ` +${tags.length - 2}` : ""}` : "";
  details.textContent = `${video.favorite ? "★ · " : ""}${lastPlayed}${extension ? ` · ${extension}` : ""}${tagHint ? ` · ${tagHint}` : ""}`;
  details.title = [
    formatDuration(video.duration_ms),
    formatFileSize(video.media_size_bytes),
    video.last_played_ms > 0
      ? (completed ? `已看完（上次播放 ${formatTime(video.last_played_ms)}）` : `上次播放 ${formatTime(video.last_played_ms)}`)
      : "",
    tags.length ? `標籤：${tags.join("、")}` : "",
  ].filter(Boolean).join(" · ");
}

function renderVideoNav() {
  const nav = $("#videoList");
  nav.replaceChildren();
  libraryVideoButtons.clear();
  const videos = visibleLibraryVideos();
  renderLibraryActions();
  $<HTMLSpanElement>("#videoCount").textContent = videos.length as unknown as string;
  videos.forEach((video: AppVideo, index: number) => {
    const button = document.createElement("button");
    button.className = `nav-video${state.video?.id === video.id ? " active" : ""}`;
    button.type = "button";
    button.dataset.libraryVideo = video.id;
    libraryVideoButtons.set(video.id, button);
    const thumb = document.createElement("span");
    thumb.className = "nav-thumb";
    thumb.textContent = video.has_media ? "▶" : "▤";
    const title = document.createElement("span");
    title.className = "nav-video-title";
    const shownTitle = videoTitleText(video);
    title.textContent = shownTitle;
    button.title = shownTitle !== collapseSpaces(video.title)
      ? `${shownTitle}\n原文：${video.title}`
      : video.title;
    const details = document.createElement("span");
    details.className = "nav-video-details";
    renderVideoNavDetails(video, details);
    button.append(thumb, title, details);
    button.addEventListener("click", () => openVideo(video.id).catch((error: unknown) => notify((error as Error).message)));
    const row = document.createElement("div");
    row.className = "library-video-row";
    if (!state.archived) {
      const selection = document.createElement("input");
      selection.type = "checkbox";
      selection.checked = state.selectedVideoIds.has(video.id);
      selection.disabled = state.libraryMutating;
      selection.setAttribute("aria-label", `選取影片：${shownTitle}`);
      selection.addEventListener("change", () => {
        if (selection.checked) state.selectedVideoIds.add(video.id);
        else state.selectedVideoIds.delete(video.id);
        renderLibraryActions();
      });
      row.append(selection);
    }
    row.append(button);
    if (state.currentFolderId && !state.archived && !libraryFilterActive()) {
      const controls = document.createElement("div");
      controls.className = "library-order-controls";
      [-1, 1].forEach((direction) => {
        const move = document.createElement("button");
        move.type = "button";
        move.textContent = direction < 0 ? "↑" : "↓";
        move.setAttribute("aria-label", `${direction < 0 ? "上移" : "下移"}影片：${shownTitle}`);
        move.disabled = state.libraryMutating || !videos[index + direction];
        if (direction < 0) move.dataset.reorderVideo = video.id;
        move.addEventListener("click", () => reorderFolderVideo(video.id, videos[index + direction]?.id));
        controls.append(move);
      });
      row.append(controls);
      row.draggable = !state.libraryMutating;
      row.addEventListener("dragstart", (event) => {
        if (!canReorderLibrary()) { event.preventDefault(); return; }
        state.draggedVideoId = video.id;
        event.dataTransfer!.setData("text/plain", video.id);
        event.dataTransfer!.effectAllowed = "move";
      });
      row.addEventListener("dragover", (event) => { if (canReorderLibrary() && state.draggedVideoId) event.preventDefault(); });
      row.addEventListener("drop", (event) => {
        event.preventDefault();
        const source = state.draggedVideoId;
        state.draggedVideoId = null;
        if (source) reorderFolderVideo(source, video.id);
      });
      row.addEventListener("dragend", () => { state.draggedVideoId = null; });
    }
    nav.append(row);
  });
  if (!videos.length) {
    const empty = document.createElement("p");
    empty.className = "library-empty-note";
    empty.textContent = libraryFilterActive() ? "沒有符合的影片" : "資料夾內沒有影片";
    nav.append(empty);
  }
}

function videoLocationHash(videoId: string) {
  return `#video=${videoId}`;
}

function currentHashVideoId() {
  return /^#video=([0-9a-fA-F-]{36})$/.exec(window.location.hash)?.[1];
}

function isViewingVideo(videoId: string): boolean {
  const linkedVideoId = currentHashVideoId();
  return state.video?.id === videoId && (!linkedVideoId || linkedVideoId === videoId);
}

/** The address bar follows the click, not the network. */
function showVideoInAddressBar(videoId: string) {
  const hash = videoId ? videoLocationHash(videoId) : "";
  if (window.location.hash === hash) return;
  window.history.replaceState(null, "", hash || window.location.pathname + window.location.search);
}

/** Move the highlight without waiting for the sidebar to be re-rendered. */
function highlightLibraryVideo(videoId: string | null | undefined) {
  libraryVideoButtons.forEach((button, id) => button.classList.toggle("active", id === videoId));
}

/** Load the folder order in the background; it only re-sorts the sidebar. */
function refreshFolderOrderInBackground(folderId: string | null, token: number) {
  if (!folderId) return;
  void (async () => {
    try {
      const ordered = await request<AppFolderOrder>(`/api/folders/${encodeURIComponent(folderId!)}/order`);
      if (token !== state.videoOpenToken || state.currentFolderId !== folderId) return;
      state.folderOrder = ordered.videos.map((video: { id: string }) => video.id);
      state.folderOrderRevision = ordered.revision;
      state.folderOrderFolderId = folderId;
      renderVideoNav();
    } catch { /* the videos already rendered, in whatever order they arrived */ }
  })();
}

function loadVideoJobInBackground(videoId: string, token: number) {
  void (async () => {
    try {
      const jobPayload = await request<AppJobResponse>(`/api/videos/${videoId}/job`);
      if (token !== state.videoOpenToken) return;
      state.currentJob = jobPayload.job;
      renderProcessingStatus(state.currentJob);
    } catch { /* Video viewing remains available if job status cannot be loaded. */ }
  })();
}

interface AppVideoPlaybackContext {
  videoId: string;
  mediaKey: string;
  sourceId?: string;
  scope: number;
  timer: number | null;
  restore: (() => void) | null;
  pendingPosition: { time: number; rate: number; paused: boolean } | null;
  webm: boolean;
  disabled: boolean;
  /** True while the original is loading cross-origin (presigned direct): the element carries crossOrigin="anonymous" so frame capture stays usable. */
  corsDirect: boolean;
  /** Set once the CORS load fell back to the same-origin proxy path. */
  corsProxyFallback: boolean;
  onCanPlay?: () => void;
  onError?: () => void;
}

interface AppVideoPlaybackStatus {
  playback?: AppPlaybackInfo;
}

let videoPlayback: AppVideoPlaybackContext | null = null;
let videoStoryboard: PlayerStoryboard | null = null;

function clearVideoPlayback() {
  if (!videoPlayback) return;
  clearTimeout(videoPlayback.timer!);
  const player = $<HTMLVideoElement>("#videoPlayer");
  delete player.dataset.playbackSource;
  player.removeEventListener("error", videoPlayback.onError!);
  player.removeEventListener("canplay", videoPlayback.onCanPlay!);
  if (videoPlayback.restore) player.removeEventListener("loadedmetadata", videoPlayback.restore);
  videoPlayback = null;
}

function playbackNotice(text: string) {
  let notice = document.querySelector("#playbackStatus") as HTMLParagraphElement | null;
  if (!notice) {
    if (!text) return;
    notice = document.createElement("p");
    notice.id = "playbackStatus";
    notice.className = "video-meta";
    notice.setAttribute("role", "status");
    notice.setAttribute("aria-live", "polite");
    $<HTMLVideoElement>("#videoPlayer").parentElement?.parentElement?.append(notice);
  }
  notice.textContent = text;
  notice.hidden = !text;
}

let streamPreconnectOrigin = "";

// preconnectStreamOrigin warms DNS/TCP/TLS to the object-store origin the
// media route redirects to, so the first direct fetch of a video does not
// pay connection setup on the critical path. One link element is reused
// and only moved when the origin actually changes.
function preconnectStreamOrigin(origin?: string) {
  if (!origin || origin === streamPreconnectOrigin) return;
  streamPreconnectOrigin = origin;
  let link = document.querySelector<HTMLLinkElement>("link[data-stream-preconnect]");
  if (!link) {
    link = document.createElement("link");
    link.rel = "preconnect";
    link.dataset.streamPreconnect = "";
    document.head.append(link);
  }
  link.href = origin;
}

let nextPrefetchKey = "";

// prefetchNextVideo warms the next video in the visible library order
// with a detached metadata-only element: the browser fetches just the
// head of the file (where faststart parks the index), so switching to it
// starts from a warm connection and a warm cache. It only runs for
// direct (presigned) playback — the deployment where the head fetch is
// also cheap for the server — only ever targets the single next video,
// and never on a data-saver connection.
function prefetchNextVideo(current: AppVideo, info?: AppPlaybackInfo) {
  if (!info?.stream_origin) return;
  const connection = (navigator as Navigator & { connection?: { saveData?: boolean } }).connection;
  if (connection?.saveData) return;
  const list = visibleLibraryVideos();
  const index = list.findIndex((item) => item.id === current.id);
  const next = index >= 0 ? list[index + 1] : undefined;
  if (!next?.media_key || next.id === current.id) return;
  const key = `${current.id}->${next.id}:${next.media_key}`;
  if (key === nextPrefetchKey) return;
  nextPrefetchKey = key;
  document.querySelector("#nextVideoPrefetch")?.remove();
  const warm = document.createElement("video");
  warm.id = "nextVideoPrefetch";
  warm.preload = "metadata";
  warm.muted = true;
  warm.hidden = true;
  warm.src = `/media/${next.id}?v=${encodeURIComponent(next.media_key)}`;
  document.body.append(warm);
}

let audioBackgroundPicker: { videoId: string; imageUrl: string; controller: AbortController } | null = null;

function showAudioBackground(video: AppVideo | null) {
  const artwork = document.querySelector<HTMLImageElement>("#audioBackgroundArtwork");
  const host = document.querySelector<HTMLElement>("#audioBackgroundPicker");
  const background = video?.playback?.background;
  const media = document.querySelector<HTMLVideoElement>("#videoPlayer");
  if (media && background) media.dataset.mediaKind = "audio";
  else if (media) delete media.dataset.mediaKind;
  if (!artwork || !host) return;
  artwork.hidden = host.hidden = !background;
  if (background) artwork.src = background.image_url;
  else artwork.removeAttribute("src");
  if (audioBackgroundPicker && audioBackgroundPicker.videoId === video?.id && audioBackgroundPicker.imageUrl === background?.image_url) return;
  audioBackgroundPicker?.controller.abort();
  audioBackgroundPicker = null;
  if (!video || !background) return;

  const picker = { videoId: video.id, imageUrl: background.image_url, controller: new AbortController() };
  audioBackgroundPicker = picker;
  const moduleUrl = "/static/vue/assets/audio-picker.js";
  void import(moduleUrl).then(({ mountAudioBackgroundPicker }) => mountAudioBackgroundPicker(
    host, video.id, background, picker.controller.signal, (applied: AppAudioBackground) => {
      if (state.video?.id !== video.id || !state.video.playback) return;
      picker.imageUrl = applied.image_url;
      artwork.src = applied.image_url;
      state.video.playback.background = applied;
    },
  )).catch(() => {
    if (audioBackgroundPicker !== picker) return;
    audioBackgroundPicker = null;
    notify("背景圖選擇器無法載入，請重新整理後再試。");
  });
}

function configureVideoPlayback(video: AppVideo) {
  showAudioBackground(video);
  const player = $<HTMLVideoElement>("#videoPlayer");
  playbackProgress.setTarget(video.media_key ? { videoId: video.id, mediaKey: video.media_key } : null);
  videoStoryboard = video.playback?.storyboard || null;
  watchActivity.setSource(state.session?.authenticated ? video.id : null, `/api/videos/${encodeURIComponent(video.id)}/watch`);
  const info = video.playback;
  preconnectStreamOrigin(info?.stream_origin);
  prefetchNextVideo(video, info);
  const previous = videoPlayback;
  const sameMedia = previous?.videoId === video.id && previous.mediaKey === video.media_key;
  clearVideoPlayback();
  playbackNotice("");
  const original = info?.original_url || `/media/${video.id}?v=${encodeURIComponent(video.media_key)}`;
  const supported = Boolean(info && player.canPlayType?.(info.mime_type || 'video/webm; codecs="vp9, opus"'));
  if (info) player.dataset.playbackSource = new URL(info.webm_url, window.location.href).href;
  const context: AppVideoPlaybackContext = {
    videoId: video.id, mediaKey: video.media_key, sourceId: info?.source_id,
    scope: state.videoOpenToken, timer: null, restore: null, pendingPosition: sameMedia ? previous.pendingPosition : null,
    webm: false, disabled: false,
    corsDirect: Boolean(info?.stream_origin), corsProxyFallback: sameMedia ? Boolean(previous?.corsProxyFallback) : false,
  };
  // Direct (presigned) playback loads the original cross-origin. Asking
  // for anonymous CORS up front keeps the canvas usable for frame
  // capture (a no-CORS cross-origin load taints it), provided the bucket
  // allows the viewer origin; when it does not, the load errors and
  // onError falls back to the same-origin proxy path below. The flag
  // must be set before any source is assigned.
  player.crossOrigin = context.corsDirect && !context.corsProxyFallback ? "anonymous" : null;
  // The original URL is resolved through this at every switch: once the
  // CORS fallback has fired — possibly mid-poll, after this configurator
  // ran — every later return to the original (a reconfigure of the same
  // media, a WebM copy erroring after it became ready) must keep the
  // proxy marker. The bare URL would redirect cross-origin again
  // without CORS, and the spent one-shot fallback could not recover.
  // switchSource applies the same marker to the copy URL.
  const withProxyMarker = (url: string) => /[?&]proxy=1(?:&|$)/.test(url)
    ? url
    : url + (url.includes("?") ? "&" : "?") + "proxy=1";
  const effectiveOriginal = () => context.corsProxyFallback
    ? withProxyMarker(original)
    : original;
  videoPlayback = context;
  const current = () => videoPlayback === context && context.scope === state.videoOpenToken &&
    state.video?.id === video.id && state.video?.media_key === video.media_key;
  context.onCanPlay = () => { if (current()) playbackNotice(""); };
  const restoreOnMetadata = (url: string, saved: NonNullable<AppVideoPlaybackContext["pendingPosition"]>) => {
    player.dataset.resumeApplied = video.id;
    context.pendingPosition = saved;
    context.restore = () => {
      if (!current() || player.src !== new URL(url, window.location.href).href) return;
      player.currentTime = Number.isFinite(player.duration) ? Math.min(saved.time, Math.max(0, player.duration - 0.1)) : saved.time;
      playbackProgress.ready();
      player.playbackRate = saved.rate;
      if (!saved.paused) player.play().catch(() => {});
      context.restore = null;
      context.pendingPosition = null;
    };
    player.addEventListener("loadedmetadata", context.restore, { once: true });
  };
  const switchSource = (url: string, webm: boolean, preserve = false) => {
    if (!current()) return;
    // Once the CORS fallback has fired, a copy switched to later (the
    // poll reporting it ready, a reconfigure of the same media) must keep
    // the proxy marker, exactly like the original does through
    // effectiveOriginal: the bare copy URL would redirect cross-origin
    // again without CORS, and the spent one-shot fallback could not
    // recover it.
    if (webm && context.corsProxyFallback) url = withProxyMarker(url);
    playbackProgress.loading();
    if (context.restore) player.removeEventListener("loadedmetadata", context.restore);
    const time = Number(player.currentTime) || 0;
    const pending = preserve ? context.pendingPosition : null;
    context.restore = null;
    context.pendingPosition = null;
    context.webm = webm;
    if (pending || (preserve && (player.readyState >= 1 || time > 0))) {
      restoreOnMetadata(url, pending ?? { time, rate: player.playbackRate, paused: player.paused });
    }
    player.src = url;
    player.load();
  };
  context.onError = () => {
    if (!current()) return;
    if (context.corsDirect && !context.corsProxyFallback && player.crossOrigin) {
      // The anonymous-CORS load was refused (the bucket does not allow
      // this origin): drop CORS and reload the active source — original
      // or copy — through the same-origin proxy path (?proxy=1 skips
      // the redirect). Playback and frame capture both work there; only
      // the direct-path speed is given up, for this video only. A failed
      // copy retries as the copy: falling back to the original instead
      // could strand the viewer on a source no browser can play (the
      // file the copy was made from).
      context.corsProxyFallback = true;
      player.crossOrigin = null;
      playbackNotice("正在重試播放…");
      const activeURL = context.webm ? player.getAttribute("src") || info?.webm_url : null;
      if (activeURL) {
        switchSource(activeURL, true, true);
      } else {
        switchSource(effectiveOriginal(), false, true);
      }
      return;
    }
    if (player.error?.code === 2 && window.VidoraUpdates?.noteUnavailable) {
      window.VidoraUpdates.noteUnavailable();
      playbackNotice("影片連線暫時中斷，正在重試；播放位置會保留。");
      return;
    }
    if (context.webm) {
      context.disabled = true;
      clearTimeout(context.timer!);
      playbackNotice("正在重試播放…");
      switchSource(effectiveOriginal(), false, true);
    } else {
      playbackNotice(supported && !context.disabled
        ? "影片暫時無法播放，準備完成後會自動重試。"
        : "影片無法播放，請下載影片或使用其他瀏覽器。");
    }
  };
  player.addEventListener("error", context.onError);
  player.addEventListener("canplay", context.onCanPlay);
  if (!sameMedia) player.dataset.resumeApplied = "";
  const ready = supported && info!.state === "ready";
  const url = ready ? info!.webm_url : effectiveOriginal();
  // The viewer deliberately opened this video: load eagerly instead of
  // the element's metadata-only default, which would delay the first
  // frame until the browser decides it is needed.
  player.preload = "auto";
  if (!sameMedia || player.getAttribute("src") !== url) {
    switchSource(url, ready, sameMedia);
  } else {
    context.webm = ready;
    if (context.pendingPosition) restoreOnMetadata(url, context.pendingPosition);
  }
  player.dataset.mediaKey = video.media_key;
  if (!supported || ready) return;
  const poll = async () => {
    if (!current() || context.disabled) return;
    let delay = 5;
    try {
      const result = await request<AppVideoPlaybackStatus>(info!.status_url, { cache: "no-store" });
      if (!current() || context.disabled) return;
      const playback = result.playback;
      if (!playback || playback.source_id !== context.sourceId) {
        player.removeEventListener("canplay", context.onCanPlay!);
        playbackNotice("影片來源已變更，請重新開啟影片。");
        return;
      }
      if (playback.state === "ready") {
        switchSource(playback.webm_url, true, true);
        return;
      }
      if (playback.storyboard && playback.storyboard.state !== videoStoryboard?.state) videoStoryboard = playback.storyboard;
      delay = Math.max(2, Math.min(300, Number(playback.retry_after) || 5));
    } catch {
      if (!current()) return;
      delay = 30;
    }
    if (current() && !context.disabled) context.timer = setTimeout(poll, delay * 1000);
  };
  void poll();
}

async function openVideo(videoId: string, allowAutomaticOpen?: () => boolean) {
  const previousVideoId = state.video?.id || "";
  if (allowAutomaticOpen && !allowAutomaticOpen()) return;
  const switching = previousVideoId !== videoId;
  if (!allowAutomaticOpen && switching && chapterController.hasDraft()) {
    const pendingToken = state.videoOpenToken;
    const pendingHash = window.location.hash;
    const accepted = await confirmWorkspaceAction(
      "放棄小節編修？", "小節編修尚未儲存。切換影片會放棄這些變更。", "放棄並切換", true,
    );
    if (pendingToken !== state.videoOpenToken || pendingHash !== window.location.hash) return;
    if (!accepted) {
      showVideoInAddressBar(previousVideoId);
      highlightLibraryVideo(previousVideoId);
      return;
    }
  }
  const beginOpen = () => {
    if (switching) {
      closeDialogById("#readingDialog");
      readingCloudAudio?.stop();
    }
    const token = ++state.videoOpenToken;
    if (previousVideoId && switching) playbackProgress.flush();
    if (state.activeGenerationId && switching) void stopGeneration();
    seekAcceleration.key = "";
    seekAcceleration.count = 0;
    showVideoInAddressBar(videoId);
    highlightLibraryVideo(videoId);
    return token;
  };
  if (!allowAutomaticOpen && switching) libraryBrowsingRevision += 1;
  // Deliberate clicks update selection immediately. An upload can take over
  // only once its detail is ready and the user's view and draft still allow it.
  let token = allowAutomaticOpen ? state.videoOpenToken : beginOpen();
  let payload: AppVideoResponse;
  try {
    const saving = progressWriter.waitFor(videoId);
    if (saving) {
      await saving;
      if (token !== state.videoOpenToken) return;
    }
    payload = await request<AppVideoResponse>(`/api/videos/${videoId}`);
  } catch (error: unknown) {
    if (!allowAutomaticOpen && token === state.videoOpenToken) {
      showVideoInAddressBar(previousVideoId);
      highlightLibraryVideo(previousVideoId);
    }
    throw error;
  }
  if (token !== state.videoOpenToken || (allowAutomaticOpen && !allowAutomaticOpen())) return;
  if (allowAutomaticOpen) token = beginOpen();
  // A layout belongs to one video: a late load for the old one must not draw
  // its lines over the new subtitles, so the state starts empty here.
  state.subtitleLayoutRequestToken += 1;
  clearSubtitleLayoutState();
  const keepChapterDock = previousVideoId === videoId && !$("#chaptersCard").hidden
    && !$("#studyView").classList.contains("assistant-collapsed");
  if (previousVideoId !== videoId) {
    const rounds = document.querySelector<HTMLSelectElement>("#jobReviewRounds");
    if (rounds) rounds.value = "2";
  }
  state.video = payload.video;
  chapterController.setVideo(state.video);
  captionEngine.clear();
  document.body.classList.remove("library-open");
  $<HTMLButtonElement>("#mobileLibraryButton").setAttribute("aria-expanded", "false");
  if (!keepChapterDock) {
    $<HTMLButtonElement>("#chaptersButton").setAttribute("aria-expanded", "false");
    $("#studyView").classList.add("assistant-collapsed");
    document.body.classList.remove("ask-ai-open");
    $<HTMLButtonElement>("#askAiToggleButton").setAttribute("aria-expanded", "false");
    $<HTMLButtonElement>("#askAiToggleButton").title = "開啟 Ask AI";
  }
  $<HTMLDivElement>("#videoActionsMenu").hidden = true;
  $<HTMLButtonElement>("#moreActionsButton").setAttribute("aria-expanded", "false");
  $<HTMLDivElement>("#exportMenu").hidden = true;
  $<HTMLButtonElement>("#exportMenuButton").setAttribute("aria-expanded", "false");
  state.chatHistory = [];
  renderChatPlaceholder("");
  state.chatToken += 1;  // a late answer must never land in another video's panel
  state.currentJob = null;
  renderProcessingStatus(null);
  const folderId = state.video.folder_id;
  if (!allowAutomaticOpen || switching) {
    state.currentFolderId = folderId || state.currentFolderId;
    saveLibrarySelection();
    if (folderId && state.folderOrderFolderId !== folderId) {
      refreshFolderOrderInBackground(folderId, token);
    }
  }
  state.editingSegmentId = null;
  state.editingTranslationCueId = null;
  state.splittingTranslationCueId = null;
  state.askSnapshot = null;  // a snapshot belongs to the video it was taken on
  state.askFixedTimeMs = null;  // and so does the moment it fixed
  state.askFixedTimeVideoId = "";
  $<HTMLDivElement>("#emptyState").hidden = true;
  $("#studyView").hidden = false;
  renderVideoTitle();
  $<HTMLAnchorElement>("#sourceLink").hidden = !state.video.source_url;
  $<HTMLAnchorElement>("#sourceLink").href = state.video.source_url || "#";
  renderVideoTags();
  renderLanguageSelection();
  showVideoInAddressBar(state.video.id);
  $<HTMLButtonElement>("#favoriteButton").textContent = state.video.favorite ? "★" : "☆";
  $<HTMLButtonElement>("#favoriteButton").setAttribute("aria-pressed", String(state.video.favorite));
  $<HTMLButtonElement>("#favoriteButton").title = state.video.favorite ? "移除我的最愛" : "加入我的最愛";
  $<HTMLAnchorElement>("#downloadVideoLink").href = `/api/videos/${state.video.id}/download`;
  $<HTMLAnchorElement>("#downloadVideoLink").hidden = !state.video.has_media;
  $<HTMLAnchorElement>("#downloadBundleLink").href = `/api/videos/${state.video.id}/bundle?kind=all`;
  $<HTMLAnchorElement>("#downloadTextBundleLink").href = `/api/videos/${state.video.id}/bundle?kind=text`;
  $<HTMLAnchorElement>("#downloadCaptionsBundleLink").href = `/api/videos/${state.video.id}/bundle?kind=captions`;
  $<HTMLAnchorElement>("#openSourceLink").hidden = !state.video.source_url;
  $<HTMLAnchorElement>("#openSourceLink").href = state.video.source_url || "#";
  $<HTMLButtonElement>("#refetchVideoButton").disabled = !state.video.source_url;
  $<HTMLButtonElement>("#refetchVideoButton").title = state.video.source_url ? "重新下載原始網址影片" : "只有網址匯入的影片可以重新取得";
  $<HTMLButtonElement>("#embedCaptionsButton").disabled = !state.video.has_media || !state.video.segments.length;
  $<HTMLSelectElement>("#moveVideoFolderSelect").value = state.video.folder_id || "";
  renderSession();
  renderFolderNav();
  renderVideoNav();
  renderTranscript();
  renderGlossary();
  $<HTMLInputElement>("#transcriptSearch").value = "";
  $<HTMLDivElement>("#askFrameAttachment").hidden = true;
  state.promptIndex = -1;
  state.promptDraft = "";
  const searchStatus: AppSearchStatus = state.config.search || {};
  const googleSearchAvailable = Boolean(state.config.web_search_available ?? state.config.google_search_available);
  $<HTMLInputElement>("#googleSearchInput").disabled = !googleSearchAvailable;
  $<HTMLInputElement>("#googleSearchInput").title = googleSearchAvailable
    ? `使用${searchStatus.label || "網路"}搜尋`
    : "目前未啟用網路搜尋";
  const googleSearchStatus = $<HTMLParagraphElement>("#googleSearchStatus");
  googleSearchStatus.hidden = googleSearchAvailable;
  googleSearchStatus.textContent = googleSearchAvailable ? "" : "網路搜尋尚未開放，請聯絡管理員。";
  googleSearchStatus.title = googleSearchStatus.textContent;  // the row is one line; the full notice stays one hover away
  const vision = Boolean(state.config.vision_available);
  $<HTMLInputElement>("#includeFrameInput").disabled = !vision || !state.video.has_media;
  $<HTMLInputElement>("#includeFrameInput").title = vision ? "每次提問自動擷取目前畫面；手動擷取可固定畫面" : "目前設定的模型不支援畫面";
  $<HTMLInputElement>("#includeFrameInput").checked = vision && Boolean(state.video.has_media);
  $<HTMLButtonElement>("#refreshFrameButton").disabled = !vision || !state.video.has_media;
  $<HTMLButtonElement>("#refreshFrameButton").title = vision ? "手動擷取並固定畫面與時間；未固定時，每次提問會自動擷取目前畫面" : "目前設定的模型不支援畫面";
  updateAskTimeBadge();
  const player = $<HTMLVideoElement>("#videoPlayer");
  if (state.video.has_media) {
    configureVideoPlayback(state.video);
    player.hidden = false;
    $<HTMLDivElement>("#playerPlaceholder").hidden = true;
  } else {
    showAudioBackground(null);
    playbackProgress.setTarget(null);
    watchActivity.setSource(null);
    clearVideoPlayback();
    playbackNotice("");
    player.pause();
    player.removeAttribute("src");
    delete player.dataset.mediaKey;
    player.load();
    player.hidden = true;
    $<HTMLDivElement>("#playerPlaceholder").hidden = false;
  }
  applySettings();
  playerControls.sync();
  // Everything below is optional detail: it loads beside the player instead of
  // holding the switch up.
  void chapterController.load();
  void loadSubtitleLayouts(videoId, state.subtitleLayoutRequestToken);
  void loadChatHistory(videoId);
  loadVideoJobInBackground(videoId, token);
  void autoSplitExistingSubtitles(videoId);
}

function subtitleLayoutFormPayload(): AppSubtitleLayoutDraft {
  const value = (id: string, fallback: number) => {
    const input = $<HTMLInputElement>(id);
    return input?.value === "" ? fallback : input?.value;
  };
  const maxWidth = Number(value("#subtitleLayoutMaxWidth", 640));
  const maxLines = Number(value("#subtitleLayoutMaxLines", 2));
  const maxTotalLines = Number(value("#subtitleLayoutMaxTotalLines", 4));
  return {
    policy: {
      max_width: Number.isFinite(maxWidth) ? maxWidth : 640,
      max_lines: Number.isFinite(maxLines) ? maxLines : 2,
      max_total_lines: Number.isFinite(maxTotalLines) ? maxTotalLines : 4,
      keep_manual_breaks: Boolean($<HTMLInputElement>("#subtitleLayoutKeepManual")?.checked),
      protect_format_tags: Boolean($<HTMLInputElement>("#subtitleLayoutProtectTags")?.checked),
    },
    language_mode: $<HTMLSelectElement>("#subtitleLayoutMode")?.value || "bilingual",
    ...subtitleLayoutBaseBody(),
  };
}

async function previewSubtitleLayout() {
  if (!state.video) return;
  const status = $<HTMLParagraphElement>("#subtitleLayoutStatus");
  try {
    if (status) status.textContent = "正在計算符合閱讀習慣的換行…";
    const payload = await request<AppSubtitleLayoutPayload>(`/api/videos/${state.video.id}/subtitle-layouts/preview`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(subtitleLayoutFormPayload()),
    });
    const normalised = normaliseSubtitleLayoutPayload(payload);
    state.subtitleLayoutPreview = payload;
    state.subtitleLayoutDraft = subtitleLayoutFormPayload();
    state.subtitleLayoutContentHash = normalised.contentHash || state.subtitleLayoutContentHash;
    state.subtitleLayoutBaseRevision = normalised.currentRevision ?? state.subtitleLayoutBaseRevision;
    renderSubtitleLayoutPreview(payload);
    if (status) status.textContent = "預覽完成；確認後按「套用排版」。";
  } catch (error: unknown) {
    if (status) status.textContent = (error as Error).message;
    notify((error as Error).message);
  }
}

async function applySubtitleLayout(event?: Event) {
  event?.preventDefault();
  if (!state.video) return;
  if (!state.subtitleLayoutPreview) return notify("請先預覽字幕排版。");
  const status = $<HTMLParagraphElement>("#subtitleLayoutStatus");
  try {
    if (status) status.textContent = "正在套用排版…";
    const preview = state.subtitleLayoutPreview;
    const previewMeta = normaliseSubtitleLayoutPayload(preview);
    const body: AppSubtitleLayoutDraft & { layout: AppSubtitleLayoutPayload | null; base_subtitle_revision?: number; content_hash?: string } = { ...subtitleLayoutFormPayload(), layout: preview };
    if (previewMeta.currentRevision != null) body.base_subtitle_revision = previewMeta.currentRevision;
    if (previewMeta.contentHash) body.content_hash = previewMeta.contentHash;
    const payload = await request<AppSubtitleLayoutPayload>(`/api/videos/${state.video.id}/subtitle-layouts/apply`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
    await refreshSubtitleLayoutsAfterMutation(state.video.id);
    renderSubtitleLayoutPreview(payload);
    if (status) status.textContent = "已套用；字幕文字與時間軸未變更。";
    notify("智慧換行已套用");
  } catch (error: unknown) {
    if (status) status.textContent = (error as Error).message;
    notify((error as Error).message);
  }
}

function previousSubtitleLayout() {
  const activeRevision = Number(state.activeSubtitleLayout?.layout_revision);
  return state.subtitleLayoutHistory
    .filter((item: CaptionsLayoutItem) => item && subtitleLayoutIsCurrent(item)
      && Number.isFinite(Number(item.layout_revision))
      && (!Number.isFinite(activeRevision) || Number(item.layout_revision) < activeRevision))
    .sort((left, right) => Number(right.layout_revision) - Number(left.layout_revision))[0] || null;
}

async function restoreSubtitleLayout(layout = previousSubtitleLayout()) {
  if (!state.video || !layout) return notify("目前沒有可回復的字幕排版");
  const status = $<HTMLParagraphElement>("#subtitleLayoutStatus");
  try {
    if (status) status.textContent = "正在回復字幕排版…";
    const body: { base_subtitle_revision: number; content_hash?: string; layout_id: string | number | null | undefined; layout_revision: unknown } = {
      ...subtitleLayoutBaseBody(),
      layout_id: layout.id,
      layout_revision: layout.layout_revision,
    };
    const payload = await request<AppSubtitleLayoutPayload>(`/api/videos/${state.video.id}/subtitle-layouts/restore`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
    await refreshSubtitleLayoutsAfterMutation(state.video.id);
    renderSubtitleLayoutPreview(payload);
    if (status) status.textContent = "已建立回復排版的新版本。";
    notify("已回復上一個字幕排版版本");
  } catch (error: unknown) {
    if (status) status.textContent = (error as Error).message;
    notify((error as Error).message);
  }
}

function openSubtitleLayoutDialog() {
  if (!state.video) return notify("請先選擇影片");
  state.subtitleLayoutDialogVideoId = state.video.id;
  clearSubtitleLayoutPreview();
  $<HTMLParagraphElement>("#subtitleLayoutStatus").textContent = "先按預覽，系統不會修改字幕原文或時間。";
  openDialogById("#subtitleLayoutDialog", $<HTMLButtonElement>("#subtitleLayoutButton"));
}
async function reloadSubtitles() {
  if (!state.video) return;
  const videoId = state.video.id;
  try {
    const payload = await request<AppVideoResponse>(`/api/videos/${videoId}`);
    if (state.video?.id !== videoId) return;
    state.video = { ...state.video, ...payload.video, caption_timeline: payload.video.caption_timeline, translation_cues: payload.video.translation_cues ?? [] };
    renderTranscript();
    renderGlossary();
    applySettings();
    renderLanguageSelection();
    $<HTMLButtonElement>("#favoriteButton").textContent = state.video.favorite ? "★" : "☆";
    $<HTMLButtonElement>("#favoriteButton").setAttribute("aria-pressed", String(state.video.favorite));
    notify(`已重新載入字幕（修訂 r${state.video.current_subtitle_revision ?? 0}），播放與對話不會被重設`);
  } catch (error: unknown) {
    notify((error as Error).message);
  }
}

async function createVideo(title: string, folderId: string | null = state.currentFolderId) {
  const result = await request<AppVideoResponse>("/api/videos", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ title, folder_id: folderId }),
  });
  return result.video;
}

async function uploadVideo(file: File | null | undefined) {
  if (!file) return;
  const maxBytes = Number(state.config.max_upload_bytes || 2 * 1024 ** 3);
  if (file.size > maxBytes) {
    $<HTMLDivElement>("#uploadStatus").hidden = false;
    $<HTMLDivElement>("#uploadStatus").textContent = `檔案超過上傳上限（${Math.floor(maxBytes / 1024 ** 3)} GB），請選擇較小的影片。`;
    $<HTMLButtonElement>("#uploadVideoButton").disabled = true;
    return;
  }
  const button = $<HTMLButtonElement>("#uploadVideoButton");
  const audio = /\.(mp3|m4a|wav)$/i.test(file.name);
  const autoProcess = Boolean(state.config.ai_available && state.config.transcription_available)
    && (file !== localYouTubeFile || $<HTMLInputElement>("#processLocalYouTube").checked);
  // Validate before the target video is created so a bad selection leaves no trace.
  const selection = autoProcess ? checkedLanguageSelection("import") : null;
  const review = reviewOptions("#uploadReviewRounds");
  if (autoProcess && !selection) return;
  button.disabled = true;
  $<HTMLButtonElement>("#cancelUrlImportButton").disabled = true;
  $<HTMLButtonElement>("#closeAddVideoButton").disabled = true;
  $<HTMLDivElement>("#uploadStatus").hidden = false;
  clearImportFileOffer();
  $<HTMLDivElement>("#uploadStatus").textContent = "準備影片…";
  const browsingRevision = libraryBrowsingRevision;
  try {
    let videoId = state.uploadTargetId;
    let createdVideo: AppVideo | null = null;
    if (!videoId) {
      const title = file.name.replace(/\.[^.]+$/, "").trim() || file.name;
      createdVideo = await createVideo(title, activeFolderId($<HTMLSelectElement>("#uploadFolderSelect").value));
      videoId = createdVideo.id;
      state.uploadTargetId = videoId;
    }
    void refreshLibraryInBackground(videoId).catch(() => {});
    const confirmStatus = async (entry: AppUploadSession): Promise<AppUploadStatus> => {
      const read = () => getUpload(entry.videoId, entry.uploadId, audio);
      if (!audio) return read();
      const deadline = Date.now() + 300_000;
      while (Date.now() < deadline) {
        let delay = 3;
        try {
          const current = await read();
          if (!current.upload.finalizing) return current;
        } catch (cause: unknown) {
          const status = (cause as AppUploadError).status;
          if (status === 429) delay = retryDelay(cause as AppUploadError, 1);
          else if (status && status < 500) throw cause;
        }
        $<HTMLDivElement>("#uploadStatus").textContent = "正在確認音檔儲存與排程…";
        await wait(delay);
      }
      throw new Error("暫時無法確認音檔是否已儲存。請稍後查看媒體庫與處理工作。");
    };
    const recoverJob = async (entry: AppUploadSession): Promise<AppJob | null> => {
      if (audio && (!autoProcess || entry.previousJobId === undefined)) return null;
      const latest = await request<AppJobResponse>(`/api/videos/${entry.videoId}/job`).then(({ job }) => job).catch(() => null);
      if (audio && (latest?.kind !== "pipeline" || latest.id === entry.previousJobId)) return null;
      return latest || null;
    };
    let result: AppUploadResult | null = null;
    let session = state.uploadSession;
    const sameFile = session
      && session.videoId === videoId
      && session.name === file.name
      && session.size === file.size
      && session.lastModified === (file.lastModified || 0);
    if (session && !sameFile) {
      await cancelUpload(session);
      state.uploadSession = null;
      session = null;
    }
    if (session) {
      try {
        const current = await confirmStatus(session);
        session.offset = current.upload.offset;
        session.chunkSize = current.upload.chunk_size || session.chunkSize;
        session.size = current.upload.size;
      } catch (error: unknown) {
        if ((error as AppRequestError).status !== 404) throw error;
        if (audio) {
          const saved = await request<AppVideoResponse>(`/api/videos/${videoId}`).catch(() => null);
          if (saved?.video?.media_key && saved.video.media_key !== session.previousMediaKey) {
            result = { video: saved.video, job: await recoverJob(session) };
          }
        }
        if (!result) {
          state.uploadSession = null;
          session = null;
        }
      }
    }
    if (!session) {
      const target = createdVideo ?? (await request<AppVideoResponse>(`/api/videos/${videoId}`)).video;
      let previousJobId: string | null | undefined;
      if (audio && autoProcess) {
        previousJobId = createdVideo ? null : await request<AppJobResponse>(`/api/videos/${videoId}/job`)
          .then(({ job }) => job?.id ?? null).catch(() => undefined);
      }
      const created = await createUpload(videoId, file!);
      session = {
        videoId,
        uploadId: created.upload.upload_id,
        offset: created.upload.offset,
        chunkSize: created.upload.chunk_size || Number(state.config.upload_chunk_bytes) || 4 * 1024 ** 2,
        name: file.name,
        size: file.size,
        lastModified: file.lastModified || 0,
        previousMediaKey: target.media_key || "",
        previousJobId,
      };
      state.uploadSession = session;
    }

    const reportProgress = (loaded: number) => {
      const total = Math.min(file.size, session.offset + loaded);
      const progress = Math.min(100, Math.round(total * 100 / file.size));
      button.textContent = `正在上傳 ${progress}%…`;
      $<HTMLDivElement>("#uploadStatus").textContent =
        `影片上傳中：${formatFileSize(total)} / ${formatFileSize(file.size)}（${progress}%）`;
    };
    const query = new URLSearchParams();
    if (autoProcess) {
      query.set("auto_process", "1");
      if (review.review_rounds !== undefined) query.set("review_rounds", String(review.review_rounds));
      query.set("language_selection", JSON.stringify(selection));
    }
    reportProgress(0);

    let retries = 0;
    while (!result) {
      while (session.offset < file.size) {
        const start = session.offset;
        const end = Math.min(file.size, start + session.chunkSize);
        try {
          const uploaded = await uploadChunk(
            `/api/videos/${videoId}/uploads/${session.uploadId}?offset=${start}`,
            file.slice(start, end),
            reportProgress,
          );
          session.offset = uploaded.upload.offset;
          session.chunkSize = uploaded.upload.chunk_size || session.chunkSize;
          retries = 0;
        } catch (error: unknown) {
          const offset = Number((error as AppUploadError).payload?.offset);
          if ((error as AppUploadError).status === 409 && Number.isFinite(offset)) {
            session.offset = offset;
            continue;
          }
          if ((error as AppUploadError).status === 404) {
            state.uploadSession = null;
            throw error;
          }
          if (!(error as AppUploadError).network && (error as AppUploadError).status && (error as AppUploadError).status !== 429 && (error as AppUploadError).status! < 500) throw error;
          retries += 1;
          if (retries > 5) throw error;
          const delay = retryDelay(error as AppUploadError, retries);
          $<HTMLDivElement>("#uploadStatus").textContent = `上傳中斷，${delay} 秒後重試（第 ${retries} 次）…`;
          await wait(delay);
          try {
            const current = await getUpload(videoId, session.uploadId);
            session.offset = current.upload.offset;
          } catch (statusError: unknown) {
            if ((statusError as AppRequestError).status === 404) {
              state.uploadSession = null;
              throw statusError;
            }
          }
        }
      }

      try {
        result = await completeUpload(session, query);
      } catch (error: unknown) {
        const offset = Number((error as AppUploadError).payload?.offset);
        const status = (error as AppUploadError).status;
        if (status === 409 && Number.isFinite(offset)) {
          session.offset = offset;
          continue;
        }
        if (status === 404 || status === 409) {
          const current = status === 404 || audio ? await confirmStatus(session).catch((probeError: unknown) => {
            if (audio && (probeError as AppRequestError).status !== 404) throw probeError;
            return null;
          }) : null;
          if (current && (status === 404 || (audio && current.upload.offset === file.size && retries < 5))) {
            session.offset = current.upload.offset;
            if (status === 409) {
              retries += 1;
              await wait(retryDelay(error as AppUploadError, retries));
            }
            continue;
          }
          const candidate = await request<AppVideoResponse>(`/api/videos/${videoId}`).catch(() => null);
          if (candidate?.video?.media_key && candidate.video.media_key !== session.previousMediaKey) {
            result = { video: candidate.video, job: await recoverJob(session) };
            break;
          }
          if (status === 404) state.uploadSession = null;
          throw error;
        }
        if (!(error as AppUploadError).network && (error as AppUploadError).status && (error as AppUploadError).status !== 429 && (error as AppUploadError).status! < 500) throw error;
        retries += 1;
        if (retries > 5) throw error;
        const delay = retryDelay(error as AppUploadError, retries);
        $<HTMLDivElement>("#uploadStatus").textContent = `完成上傳時中斷，${delay} 秒後確認結果…`;
        await wait(delay);
        let current: AppUploadStatus | null = null;
        try {
          current = await confirmStatus(session);
        } catch (statusError: unknown) {
          if ((statusError as AppRequestError).status !== 404) throw statusError;
        }
        if (current) {
          session.offset = current.upload.offset;
          continue;
        }
        try {
          const video = await request<AppVideoResponse>(`/api/videos/${videoId}`);
          if (video.video?.media_key && video.video.media_key !== session.previousMediaKey) {
            result = { video: video.video, job: await recoverJob(session) };
            break;
          }
        } catch { /* Retry through the complete endpoint. */ }
      }
    }

    $<HTMLDialogElement>("#videoUrlDialog").close();
    state.uploadTargetId = null;
    state.uploadSession = null;
    if (audio) {
      notify(result.job
        ? "音檔已排入背景處理，進度可在「處理工作」查看。"
        : autoProcess
          ? "音檔已儲存，尚未確認排程。請查看「處理工作」或從播放器開始處理。"
          : "音檔已儲存。語音轉錄或聊天服務尚未就緒，可稍後開始處理。");
    } else {
      notify(result.job ? "影片已上傳，背景轉錄／翻譯／摘要／小節生成已開始" : "影片已上傳；目前只儲存影片，AI 處理尚未啟用");
    }
    await refreshLibraryInBackground(videoId, () => browsingRevision === libraryBrowsingRevision).catch(() => {});
  } catch (error: unknown) {
    $<HTMLDivElement>("#uploadStatus").textContent = (error as Error).message;
    $<HTMLDivElement>("#uploadStatus").hidden = false;
  } finally {
    button.disabled = false;
    updateLocalUploadLabel();
    $<HTMLButtonElement>("#cancelUrlImportButton").disabled = false;
    $<HTMLButtonElement>("#closeAddVideoButton").disabled = false;
    renderProcessingStatus(state.currentJob);
  }
}

function switchAddVideoTab(tab: string) {
  const onUrl = tab === "url";
  if (!onUrl) cancelImportResolution();
  $<HTMLButtonElement>("#urlImportTab").setAttribute("aria-selected", String(onUrl));
  $<HTMLButtonElement>("#fileUploadTab").setAttribute("aria-selected", String(!onUrl));
  $("#urlImportPanel").hidden = !onUrl;
  $("#fileUploadPanel").hidden = onUrl;
  if (onUrl) $<HTMLInputElement>("#videoUrlInput").focus();
  else $<HTMLButtonElement>("#chooseUploadFileButton").focus();
}

function youtubeImportChoices(url: string) {
  try {
    const parsed = new URL(url);
    const host = parsed.hostname.toLowerCase().replace(/\.$/, "");
    const youtube = /(^|\.)youtube(-nocookie)?\.com$/.test(host) || host === "youtu.be";
    const playlist = youtube && !!parsed.searchParams.get("list");
    const videoId = host === "youtu.be" ? parsed.pathname.split("/")[1] : parsed.searchParams.get("v");
    return { playlist, single: playlist && /^[A-Za-z0-9_-]{11}$/.test(videoId || "") };
  } catch { return { playlist: false, single: false }; }
}

function updateUrlImportModeChoice() {
  const raw = $<HTMLInputElement>("#videoUrlInput").value.trim();
  const choices = youtubeImportChoices(raw);
  const single = !choices.playlist || (choices.single && $<HTMLSelectElement>("#urlImportModeSelect").value === "single");
  $("#localYouTubeButton").hidden = Boolean(state.uploadTargetId) || !single
    || !/^https?:\/\/(?:(?:www\.|m\.|music\.)?youtube(?:-nocookie)?\.com|youtu\.be)\//i.test(raw);
  const youtube = !$("#localYouTubeButton").hidden;
  $("#localYouTubeDetails").hidden = !youtube;
  $("#serverYouTubeHint").hidden = !youtube;
  $("#serverYouTubeOptions").hidden = !youtube || !state.config.ai_available || !state.config.transcription_available;
  $<HTMLDivElement>("#urlImportModeChoice").hidden = !choices.single;
  if (!choices.single) $<HTMLSelectElement>("#urlImportModeSelect").value = "playlist";
  if (!state.playlistImportPreview) {
    $<HTMLButtonElement>("#submitUrlImportButton").textContent = choices.playlist && $<HTMLSelectElement>("#urlImportModeSelect").value !== "single"
      ? "預覽播放清單" : youtube ? "選擇畫質並下載到影片庫" : "匯入此影片";
  }
}

function setPlaylistImportOptionsDisabled(disabled: boolean) {
  ["#urlImportFolderSelect", "#importLanguageMode", "#addImportLanguageCandidateButton"]
    .forEach((selector) => { const control = $<HTMLSelectElement | HTMLButtonElement>(selector); if (control) control.disabled = disabled; });
  const language = $<HTMLSelectElement>("#transcriptionLanguageSelect");
  if (language) language.disabled = disabled || $<HTMLSelectElement>("#importLanguageMode").value === "auto";
  $<HTMLSpanElement>("#importLanguageCandidateList")?.querySelectorAll<HTMLButtonElement>("button").forEach((button) => { button.disabled = disabled; });
}

function setPlaylistConfirmationPending(pending: boolean) {
  state.playlistImportSubmitting = pending;
  ["#videoUrlInput", "#urlImportModeSelect", "#playlistSearchInput", "#selectAllPlaylistEntriesButton",
    "#deselectAllPlaylistEntriesButton", "#cancelPlaylistPreviewButton", "#cancelUrlImportButton",
    "#closeAddVideoButton", "#urlImportTab", "#fileUploadTab"]
    .forEach((selector) => { $<HTMLInputElement | HTMLSelectElement | HTMLButtonElement>(selector).disabled = pending; });
  state.playlistEntryNodes.forEach(({ checkbox, selectable }) => { checkbox.disabled = pending || !selectable; });
  setPlaylistImportOptionsDisabled(pending);
  updatePlaylistSelectionCount();
}

function updatePlaylistConfirmationOptions() {
  if (!state.playlistImportPreview) return;
  const folderId = activeFolderId($<HTMLSelectElement>("#urlImportFolderSelect").value);
  const folder = state.activeFolders.find((item: AppFolder) => item.id === folderId);
  const selection = languageSelectionFrom("import");
  const language = selection.mode === "auto" ? "自動偵測" : selection.ids.map(languageLabel).join("、");
  $<HTMLParagraphElement>("#playlistConfirmationOptions").textContent = `確認後才會下載所選影片。資料夾：${folder?.name || "預設資料夾"}；語音語言：${language || "請選擇語言"}。可在上方調整設定。`;
}

function resetPlaylistImportPanel() {
  const panel = $("#playlistImportPreview");
  if (panel) panel.hidden = true;
  const list = $<HTMLDivElement>("#playlistEntryList");
  if (list) list.replaceChildren();
  const description = $<HTMLParagraphElement>("#playlistPreviewDescription");
  if (description) description.textContent = "";
  const count = $<HTMLSpanElement>("#playlistSelectionCount");
  if (count) count.textContent = "";
  const search = $<HTMLInputElement>("#playlistSearchInput");
  if (search) search.value = "";
  const submit = $<HTMLButtonElement>("#submitUrlImportButton");
  if (submit) {
    submit.hidden = false;
    submit.disabled = false;
    submit.textContent = "預覽播放清單／開始處理";
  }
  const confirm = $<HTMLButtonElement>("#importSelectedPlaylistButton");
  if (confirm) {
    confirm.disabled = true;
    confirm.textContent = "匯入所選影片";
  }
  const cancel = $<HTMLButtonElement>("#cancelUrlImportButton");
  if (cancel) cancel.disabled = false;
  const close = $<HTMLButtonElement>("#closeAddVideoButton");
  if (close) close.disabled = false;
  state.playlistEntryNodes = [];
  state.playlistSelectedIds = new Set();
  setPlaylistConfirmationPending(false);
  const options = $<HTMLParagraphElement>("#playlistConfirmationOptions");
  if (options) options.textContent = "";
}

function discardPlaylistImportPreview(message = "") {
  const preview = state.playlistImportPreview;
  state.playlistPreviewRequestToken += 1;
  state.playlistPreviewRequestUrl = "";
  state.playlistImportPreview = null;
  resetPlaylistImportPanel();
  if (preview?.preview_id) {
    request("/api/videos/import-url/cancel", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ preview_id: preview.preview_id }),
    }).catch(() => {});
  }
  if (message) {
    const status = $<HTMLDivElement>("#urlImportStatus");
    status.textContent = message;
    status.hidden = false;
  }
}

function updatePlaylistSelectionCount() {
  const count = $<HTMLSpanElement>("#playlistSelectionCount");
  const confirm = $<HTMLButtonElement>("#importSelectedPlaylistButton");
  const selected = state.playlistSelectedIds.size;
  const available = state.playlistEntryNodes.filter((entry: AppPlaylistEntryNode) => entry.selectable).length;
  if (count) count.textContent = `已選 ${selected} 部影片（共 ${available} 部可匯入影片）`;
  if (confirm) confirm.disabled = selected === 0 || state.playlistImportSubmitting;
  updatePlaylistConfirmationOptions();
}

function filterPlaylistEntries() {
  const query = String($<HTMLInputElement>("#playlistSearchInput")?.value || "").trim().toLocaleLowerCase();
  let visible = 0;
  state.playlistEntryNodes.forEach(({ node, title, id }: AppPlaylistEntryNode) => {
    node.hidden = !!query && !`${title} ${id}`.toLocaleLowerCase().includes(query);
    if (!node.hidden) visible += 1;
  });
  const noResults = $<HTMLParagraphElement>("#playlistNoSearchResults");
  if (noResults) noResults.hidden = visible > 0 || !query;
}

function renderPlaylistImportPreview(preview: AppPlaylistPreview) {
  state.playlistImportPreview = preview;
  state.playlistSelectedIds = new Set();
  state.playlistEntryNodes = [];
  const panel = $("#playlistImportPreview");
  const list = $<HTMLDivElement>("#playlistEntryList");
  list.replaceChildren();
  const entries = Array.isArray(preview.entries) ? preview.entries : [];
  const skipped = Number(preview.skipped_count) || 0;
  const total = preview.total_count != null && Number.isFinite(Number(preview.total_count))
    ? Number(preview.total_count) : entries.length + skipped;
  const notes = [`${entries.length} 部可選影片`];
  if (skipped) notes.push(`${skipped} 個無法提供或重複的項目已略過`);
  if (preview.truncated) notes.push("YouTube 回報清單內容不完整；僅能選取以下已讀取的項目");
  if (preview.expires_at) notes.push("預覽有效 30 分鐘");
  $<HTMLParagraphElement>("#playlistPreviewDescription").textContent = `${preview.playlist_title || "YouTube 播放清單"} · ${notes.join("；")}（共 ${total} 個項目）`;
  const rows = [
    ...entries.map((entry: AppPlaylistEntry, index: number) => ({ ...entry, position: entry.position || index + 1, selectable: true })),
    ...(Array.isArray(preview.skipped_entries) ? preview.skipped_entries : []).map((entry: AppPlaylistEntry) => ({ ...entry, selectable: false })),
  ].sort((a, b) => (a.position || Infinity) - (b.position || Infinity));
  rows.forEach((entry) => {
    const id = entry.selectable ? String(entry.id || "") : "";
    const title = String(entry.title || "YouTube 影片");
    const label = document.createElement("label");
    label.className = `playlist-entry${entry.selectable ? "" : " playlist-entry-unavailable"}`;
    const checkbox = document.createElement("input");
    checkbox.type = "checkbox";
    checkbox.value = id;
    checkbox.disabled = !entry.selectable;
    checkbox.setAttribute("aria-label", entry.selectable ? `選取 ${title}` : `${title}（已略過）`);
    checkbox.addEventListener("change", () => {
      if (!entry.selectable || state.playlistImportSubmitting) return;
      if (checkbox.checked) state.playlistSelectedIds.add(id);
      else state.playlistSelectedIds.delete(id);
      updatePlaylistSelectionCount();
    });
    label.append(checkbox);
    if (entry.thumbnail_url) {
      const image = document.createElement("img");
      image.className = "playlist-entry-thumbnail";
      image.src = entry.thumbnail_url;
      image.alt = "";
      image.loading = "lazy";
      image.referrerPolicy = "no-referrer";
      image.addEventListener("error", () => { image.hidden = true; });
      label.append(image);
    }
    const copy = document.createElement("span");
    copy.className = "playlist-entry-copy";
    const titleNode = document.createElement("span");
    titleNode.textContent = title;
    const metadata = document.createElement("span");
    metadata.className = "playlist-entry-meta";
    const duration = entry.duration_ms != null ? formatTime(entry.duration_ms) : "片長未提供";
    metadata.textContent = `#${entry.position || "?"} · ${entry.selectable ? duration : entry.reason || "無法匯入，已略過"}`;
    copy.append(titleNode, metadata);
    label.append(copy);
    list.append(label);
    state.playlistEntryNodes.push({ id, title, node: label, checkbox, selectable: entry.selectable });
  });
  panel.hidden = false;
  $<HTMLButtonElement>("#submitUrlImportButton").hidden = true;
  $<HTMLDivElement>("#urlImportStatus").hidden = true;
  $<HTMLDivElement>("#urlImportStatus").textContent = "";
  setPlaylistConfirmationPending(false);
  filterPlaylistEntries();
}

async function cancelStalePlaylistPreview(previewId: string) {
  if (!previewId) return;
  try {
    await request<void>("/api/videos/import-url/cancel", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ preview_id: previewId }),
    });
  } catch {}
}

function showUrlImportDialog(initialTab: string = "url", targetVideoId: string | null = null) {
  discardPlaylistImportPreview();
  const dialog = $<HTMLDialogElement>("#videoUrlDialog");
  state.uploadTargetId = targetVideoId;
  clearImportFileOffer();
  $<HTMLFormElement>("#videoUrlForm").reset();
  $<HTMLFormElement>("#fileUploadForm").reset();
  localYouTubeFile = null;
  $<HTMLInputElement>("#processServerYouTube").checked = false;
  updateLocalUploadLabel();
  const destinationFolderId = activeFolderId(state.currentFolderId) || "";
  $<HTMLSelectElement>("#urlImportFolderSelect").value = destinationFolderId;
  $<HTMLSelectElement>("#uploadFolderSelect").value = destinationFolderId;
  const urlRounds = document.querySelector<HTMLSelectElement>("#urlReviewRounds");
  if (urlRounds) urlRounds.value = "2";
  const rounds = document.querySelector<HTMLSelectElement>("#uploadReviewRounds");
  if (rounds) rounds.value = "2";
  $("#selectedFileName").textContent = "MP4、MOV、WebM 等格式";
  $<HTMLDivElement>("#uploadStatus").hidden = true;
  $<HTMLDivElement>("#uploadStatus").textContent = "";
  $<HTMLButtonElement>("#uploadVideoButton").disabled = true;
  $<HTMLInputElement>("#videoUrlInput").value = "";
  $<HTMLSelectElement>("#urlImportModeSelect").value = "playlist";
  updateUrlImportModeChoice();
  $<HTMLDivElement>("#urlImportStatus").hidden = true;
  $<HTMLDivElement>("#urlImportStatus").textContent = "";
  $<HTMLButtonElement>("#submitUrlImportButton").disabled = false;
  $<HTMLButtonElement>("#submitUrlImportButton").textContent = "預覽播放清單／開始處理";
  $<HTMLButtonElement>("#cancelUrlImportButton").disabled = false;
  $<HTMLButtonElement>("#closeAddVideoButton").disabled = false;
  resetPlaylistImportPanel();
  // A new import starts from automatic detection, not from the last video.
  state.importLanguage = { mode: "auto", ids: [] };
  renderLanguagePicker("import", state.importLanguage);
  dialog.showModal();
  switchAddVideoTab(initialTab);
}

const importResolutions = ["highest", "2160p", "1440p", "1080p", "720p", "480p", "360p"] as const;
type AppImportResolution = (typeof importResolutions)[number];
type AppResolutionChoice = AppImportResolution | number;
let failedPlaylistConfirmation: { key: string; resolution: AppImportResolution } | null = null;
let importResolutionLookup: AbortController | null = null;
let dismissImportResolutionPicker: (() => void) | null = null;

function cancelImportResolution() {
  dismissImportResolutionPicker?.();
  if (!importResolutionLookup) return;
  importResolutionLookup.abort();
  importResolutionLookup = null;
  $<HTMLButtonElement>("#submitUrlImportButton").disabled = false;
  $("#urlImportStatus").hidden = true;
}

function askImportResolution(shortEdges: number[] | null = null, local = false): Promise<AppResolutionChoice | null> {
  const dialog = $<HTMLDialogElement>("#importResolutionDialog");
  const parent = $<HTMLDialogElement>("#videoUrlDialog");
  if (!parent.open || dialog.open) return Promise.resolve(null);
  const resolutions: readonly AppResolutionChoice[] = shortEdges === null
    ? importResolutions : (shortEdges.length ? shortEdges : ["highest"]);
  $("#importResolutionNote").textContent = local ? "選擇畫質後會在這台電腦下載，請再確認上傳。" : shortEdges?.length === 0
    ? "來源未提供可確認的解析度。倒數結束時會自動開始匯入。" : "倒數結束時會自動以最高解析度開始匯入。";
  const group = $("#importResolutionOptions");
  group.replaceChildren();
  return new Promise((resolve) => {
    const deadline = Date.now() + 300_000;
    const countdown = $("#importResolutionCountdown");
    countdown.hidden = local;
    const stop = new AbortController();
    const timer = setInterval(tick, 1000);
    function finish(resolution: AppResolutionChoice | null) {
      if (stop.signal.aborted) return;
      clearInterval(timer);
      stop.abort();
      dismissImportResolutionPicker = null;
      if (dialog.open) dialog.close();
      resolve(resolution);
    }
    function tick() {
      if (!parent.open || !dialog.open) {
        finish(null);
        return;
      }
      if (local) return;
      const remaining = Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
      countdown.textContent = `剩餘 ${remaining} 秒`;
      if (remaining === 0) finish(resolutions[0]);
    }
    const options = { signal: stop.signal };
    parent.addEventListener("close", () => finish(null), options);
    dialog.addEventListener("close", () => finish(null), options);
    document.addEventListener("visibilitychange", tick, options);
    dismissImportResolutionPicker = () => finish(null);
    $("#cancelImportResolution").addEventListener("click", dismissImportResolutionPicker, options);
    for (const [index, resolution] of resolutions.entries()) {
      const button = document.createElement("button");
      button.type = "button";
      button.className = index === 0 ? "small-primary" : "outline-button";
      if (index === 0) button.setAttribute("autofocus", "");
      button.dataset.resolution = typeof resolution === "number" ? `${resolution}p` : resolution;
      button.textContent = typeof resolution === "number" ? `${resolution}p`
        : (resolution === "highest" ? (shortEdges === null ? "最高解析度" : "自動選擇解析度") : `最高 ${resolution}`);
      button.addEventListener("click", () => finish(!local && Date.now() >= deadline ? resolutions[0] : resolution), options);
      group.append(button);
    }
    dialog.showModal();
    tick();
  });
}

let localYouTubeFile: File | null = null;

function updateLocalUploadLabel() {
  const canProcess = Boolean(state.config.ai_available && state.config.transcription_available);
  $("#localYouTubeOptions").hidden = !localYouTubeFile || !canProcess;
  $("#uploadLimitNote").hidden = Boolean(localYouTubeFile);
  $("#uploadVideoButton").textContent = localYouTubeFile && (!canProcess || !$<HTMLInputElement>("#processLocalYouTube").checked)
    ? "只上傳影片" : "上傳並開始處理";
}

function useImportFile() {
  if (state.uploadTargetId) return;
  $<HTMLSelectElement>("#uploadFolderSelect").value = $<HTMLSelectElement>("#urlImportFolderSelect").value;
  const source = document.querySelector<HTMLSelectElement>("#urlReviewRounds");
  const destination = document.querySelector<HTMLSelectElement>("#uploadReviewRounds");
  if (source && destination) destination.value = source.value;
  switchAddVideoTab("file");
}

async function importLocalYouTube(load = () => import("./local-youtube.js")) {
  const submit = $<HTMLButtonElement>("#submitUrlImportButton");
  if (submit.disabled || state.uploadTargetId || state.playlistImportPreview || importResolutionLookup || dismissImportResolutionPicker) return;
  const raw = $<HTMLInputElement>("#videoUrlInput").value.trim();
  const status = $("#urlImportStatus");
  const lookup = new AbortController();
  importResolutionLookup = lookup;
  clearImportFileOffer();
  submit.disabled = true;
  status.hidden = false;
  status.textContent = "正在使用這台電腦讀取解析度…";
  try {
    const client = await load();
    if (lookup.signal.aborted) return;
    const edges = await client.localResolutions(raw, lookup.signal);
    if (lookup.signal.aborted) return;
    const resolution = await askImportResolution(edges, true);
    if (lookup.signal.aborted) return;
    if (resolution === null) { status.hidden = true; return; }
    status.textContent = "正在下載，完成後請確認上傳。";
    const file = await client.localDownload(raw, typeof resolution === "number" ? resolution : 0,
      Number(state.config.max_upload_bytes || 0), lookup.signal);
    if (lookup.signal.aborted || state.uploadTargetId || !$<HTMLDialogElement>("#videoUrlDialog").open) return;
    localYouTubeFile = file;
    $<HTMLInputElement>("#processLocalYouTube").checked = false;
    $("#selectedFileName").textContent = file.name + " · " + formatFileSize(file.size);
    $<HTMLButtonElement>("#uploadVideoButton").disabled = false;
    $("#uploadStatus").hidden = true;
    updateLocalUploadLabel();
    useImportFile();
  } catch (error: unknown) {
    if (!lookup.signal.aborted) status.textContent = (error as Error).message;
  } finally {
    if (importResolutionLookup === lookup) {
      importResolutionLookup = null;
      submit.disabled = false;
    }
  }
}

function clearImportFileOffer() {
  const button = $("#useImportFileButton");
  if (!button.hidden) $("#urlImportStatus").hidden = true;
  button.hidden = true;
}

function showImportSourceError(error: unknown) {
  const failure = error as AppRequestError;
  const status = $("#urlImportStatus");
  status.textContent = failure.message;
  status.hidden = false;
  $("#useImportFileButton").hidden = Boolean(state.uploadTargetId)
    || failure.status !== 422 || failure.payload?.code !== "youtube_verification_required";
}

async function readImportSourceResolutions(url: string, single: boolean): Promise<number[] | null> {
  const lookup = new AbortController();
  importResolutionLookup = lookup;
  const submit = $<HTMLButtonElement>("#submitUrlImportButton");
  const status = $("#urlImportStatus");
  submit.disabled = true;
  status.textContent = "正在讀取可下載的解析度…";
  status.hidden = false;
  try {
    const result = await request<{ resolutions?: unknown }>("/api/videos/import-url/resolutions", {
      method: "POST", headers: { "Content-Type": "application/json" }, signal: lookup.signal,
      body: JSON.stringify({ url, ...(single ? { import_mode: "single" } : {}) }),
    });
    if (importResolutionLookup !== lookup) return null;
    const edges: unknown = result.resolutions;
    if (!Array.isArray(edges) || !edges.every((edge: unknown): edge is number =>
      typeof edge === "number" && Number.isSafeInteger(edge) && edge > 0)) {
      throw new Error("伺服器回應格式不正確，請重試。");
    }
    status.hidden = true;
    return [...new Set(edges)].sort((a, b) => b - a);
  } catch (error: unknown) {
    if (importResolutionLookup === lookup) {
      showImportSourceError(error);
      submit.textContent = "重試讀取解析度";
    }
    return null;
  } finally {
    if (importResolutionLookup === lookup) {
      importResolutionLookup = null;
      submit.disabled = false;
    }
  }
}

async function importVideoFromUrl(url: string) {
  if (state.playlistImportSubmitting || state.playlistImportPreview || importResolutionLookup || dismissImportResolutionPicker) return;
  const submit = $<HTMLButtonElement>("#submitUrlImportButton");
  const cancel = $<HTMLButtonElement>("#cancelUrlImportButton");
  const status = $<HTMLDivElement>("#urlImportStatus");
  const youtube = !$("#serverYouTubeHint").hidden;
  const downloadOnly = youtube && ($("#serverYouTubeOptions").hidden || !$<HTMLInputElement>("#processServerYouTube").checked);
  if (!downloadOnly && !checkedLanguageSelection("import")) return;
  clearImportFileOffer();
  const choices = youtubeImportChoices(url);
  const importMode = choices.single && $<HTMLSelectElement>("#urlImportModeSelect").value === "single" ? "single" : "playlist";
  const potentialPlaylist = choices.playlist && importMode === "playlist";
  let resolution: AppResolutionChoice | null = null;
  if (!potentialPlaylist) {
    const shortEdges = await readImportSourceResolutions(url, choices.playlist && importMode === "single");
    if (shortEdges === null) return;
    resolution = await askImportResolution(shortEdges);
    if (resolution === null || !$<HTMLDialogElement>("#videoUrlDialog").open) return;
  }
  const selection = downloadOnly ? { mode: "auto", ids: [] } : checkedLanguageSelection("import");
  if (!selection) return;
  const folderId = activeFolderId($<HTMLSelectElement>("#urlImportFolderSelect").value);
  const requestToken = ++state.playlistPreviewRequestToken;
  state.playlistPreviewRequestUrl = potentialPlaylist ? url : "";
  submit.disabled = true;
  cancel.disabled = false;
  submit.textContent = potentialPlaylist ? "正在讀取播放清單…" : "正在加入…";
  status.textContent = potentialPlaylist
    ? "正在讀取播放清單項目；此步驟不會建立影片或背景工作。"
    : downloadOnly ? "正在加入影片庫，下載會在背景執行。" : "正在加入影片；下載與後續處理會在背景執行。";
  status.hidden = false;
  try {
    const result = await request<AppUrlImportResult>("/api/videos/import-url", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        url, folder_id: folderId,
        ...(youtube ? { auto_process: !downloadOnly } : {}),
        ...reviewOptions("#urlReviewRounds"),
        language_selection: selection, ...(choices.playlist ? { import_mode: importMode } : {}),
        ...(typeof resolution === "number" ? { download_short_edge: resolution }
          : (resolution ? { download_resolution: resolution } : {})),
      }),
    });
    if (result.preview_id) {
      if (requestToken !== state.playlistPreviewRequestToken
          || state.playlistPreviewRequestUrl !== url
          || !$<HTMLDialogElement>("#videoUrlDialog").open
          || $<HTMLInputElement>("#videoUrlInput").value.trim() !== url) {
        await cancelStalePlaylistPreview(result.preview_id);
        return;
      }
      renderPlaylistImportPreview(result);
      return;
    }
    if (!result.video?.id) throw new Error("伺服器沒有確認影片匯入，請先重新整理影片庫。");
    const dialog = $<HTMLDialogElement>("#videoUrlDialog");
    const isCurrent = dialog.open && state.playlistPreviewRequestToken === requestToken;
    if (isCurrent) dialog.close();
    await refreshVideos(isCurrent ? result.video.id : state.video?.id);
    notify(downloadOnly ? "已開始下載到影片庫，不會啟動 AI。" : "影片已加入清單，背景下載與處理已開始");
  } catch (error: unknown) {
    if (requestToken !== state.playlistPreviewRequestToken) return;
    showImportSourceError(error);
    submit.disabled = false;
    cancel.disabled = false;
    submit.textContent = "重試匯入";
  }
}

async function importSelectedPlaylistVideos() {
  const preview = state.playlistImportPreview;
  if (!preview?.preview_id || state.playlistSelectedIds.size === 0 || state.playlistImportSubmitting) return;
  const selection = checkedLanguageSelection("import");
  if (!selection) return;
  const requestToken = state.playlistPreviewRequestToken;
  const selectedIds = [...state.playlistSelectedIds];
  const folderId = activeFolderId($<HTMLSelectElement>("#urlImportFolderSelect").value);
  const attemptKey = JSON.stringify([preview.preview_id, [...selectedIds].sort(), folderId, selection]);
  const retry = failedPlaylistConfirmation;
  const resolution = retry?.key === attemptKey ? retry.resolution : await askImportResolution();
  if (typeof resolution !== "string" || requestToken !== state.playlistPreviewRequestToken) return;
  failedPlaylistConfirmation = null;
  setPlaylistConfirmationPending(true);
  const status = $<HTMLDivElement>("#urlImportStatus");
  const confirm = $<HTMLButtonElement>("#importSelectedPlaylistButton");
  confirm.disabled = true;
  confirm.textContent = "正在匯入所選影片…";
  $<HTMLButtonElement>("#cancelUrlImportButton").disabled = true;
  $<HTMLButtonElement>("#closeAddVideoButton").disabled = true;
  status.textContent = `正在建立 ${selectedIds.length} 部所選影片的背景工作…`;
  status.hidden = false;
  try {
    const result = await request<AppPlaylistConfirmResult>("/api/videos/import-url/confirm", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        preview_id: preview.preview_id, selected_ids: selectedIds,
        ...reviewOptions("#urlReviewRounds"),
        folder_id: folderId, language_selection: selection, download_resolution: resolution,
      }),
    });
    if (requestToken !== state.playlistPreviewRequestToken || state.playlistImportPreview?.preview_id !== preview.preview_id) return;
    const importedVideos = Array.isArray(result.videos)
      ? result.videos.filter((video) => typeof video?.id === "string" && video.id !== "")
      : [];
    if (importedVideos.length === 0) throw new Error("伺服器回應格式不正確，請稍後再試。");
    state.playlistImportPreview = null;
    state.playlistPreviewRequestUrl = "";
    state.playlistPreviewRequestToken += 1;
    resetPlaylistImportPanel();
    $<HTMLDialogElement>("#videoUrlDialog").close();
    if (importedVideos.length) await refreshVideos(importedVideos[0].id);
    const count = Number(result.imported_count) || importedVideos.length;
    const skipped = Number(result.skipped_count) || 0;
    const message = [`已加入 ${count} 部所選影片，背景下載與處理已開始`];
    if (skipped) message.push(`${skipped} 個無法提供的播放清單項目已略過`);
    notify(message.join("；"));
  } catch (error: unknown) {
    if (requestToken !== state.playlistPreviewRequestToken || state.playlistImportPreview?.preview_id !== preview.preview_id) return;
    status.textContent = (error as Error).message;
    const httpStatus = (error as AppRequestError).status;
    if (!httpStatus || httpStatus >= 500) {
      failedPlaylistConfirmation = { key: attemptKey, resolution };
      status.textContent += "。重試時會保留這次選擇的解析度。";
    }
    status.hidden = false;
    confirm.textContent = "匯入所選影片";
    setPlaylistConfirmationPending(false);
  }
}

async function importTranscript(file: File | null | undefined) {
  if (!state.video || !file) return;
  const videoId = state.video.id;
  try {
    const text = await file.text();
    const result = await request<AppTranscriptImportResult>(`/api/videos/${videoId}/transcript`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ text, format: file.name }),
    });
    notify(`已匯入 ${result.count} 個字幕片段`);
    clearAutoSplitHandled(videoId);
    await refreshVideos(videoId);
  } catch (error: unknown) {
    notify((error as Error).message);
  } finally {
    $<HTMLInputElement>("#transcriptFileInput").value = "";
  }
}

function appendHighlighted(parent: HTMLElement, text: string, query: string) {
  const source = escapeText(text);
  if (!query) {
    parent.textContent = source;
    return;
  }
  const lower = source.toLocaleLowerCase();
  const needle = query.toLocaleLowerCase();
  let cursor = 0;
  let at = lower.indexOf(needle);
  while (at >= 0) {
    parent.append(document.createTextNode(source.slice(cursor, at)));
    const mark = document.createElement("mark");
    mark.textContent = source.slice(at, at + query.length);
    parent.append(mark);
    cursor = at + query.length;
    at = lower.indexOf(needle, cursor);
  }
  parent.append(document.createTextNode(source.slice(cursor)));
}

function subtitleCueMutation(path: string, body: AppTranslationCueMutation, message: string) {
  const videoId = state.video?.id;
  if (!videoId) return Promise.resolve();
  return request<AppTranslationCueResponse>(path.replace(":videoId", encodeURIComponent(videoId)), {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  }).then((result) => {
    if (state.video?.id !== videoId) return;
    setTranslationCues(result);
    notify(message);
  }).catch((error: unknown) => notify((error as Error).message));
}

function translationSplitIndex(text: string) {
  const value = String(text || "");
  const middle = Math.floor(value.length / 2);
  const punctuation = /[，。！？；：、,.!?;:\s]/g;
  let nearest = -1;
  let distance = Infinity;
  for (const match of value.matchAll(punctuation)) {
    const index = match.index + 1;
    if (index <= 0 || index >= value.length) continue;
    const nextDistance = Math.abs(index - middle);
    if (nextDistance < distance) { nearest = index; distance = nextDistance; }
  }
  return nearest > 0 ? nearest : Math.max(1, Math.min(value.length - 1, middle));
}

function renderTranslationCues(query = "") {
  const section = $("#translationCuesSection");
  const list = $<HTMLDivElement>("#translationCueList");
  const cues = activeTranslationCues();
  const playbackCue = playbackCueLookup(state.video);
  const segments = state.video?.caption_timeline?.segments ?? activeSegments();
  const sourceById = new Map<string, AppSegment>(segments.map((segment: AppSegment) => [String(segment.id), segment] as [string, AppSegment]));
  const needle = query.toLocaleLowerCase();
  const matches = cues.filter((cue: AppTranslationCue) => {
    if (!needle) return true;
    const sourceText = (cue.source_segment_ids || []).map((id: string | number) => sourceById.get(String(id))?.source_text || "").join(" ");
    return `${cue.text} ${sourceText}`.toLocaleLowerCase().includes(needle);
  });
  section.hidden = cues.length === 0;
  $<HTMLSpanElement>("#translationCueCount").textContent = cues.length as unknown as string;
  list.replaceChildren();
  matches.forEach((cue: AppTranslationCue, cueIndex: number) => {
    const row = document.createElement("article");
    row.className = "translation-cue-row";
    const seek = document.createElement("button");
    seek.type = "button";
    seek.className = "translation-cue-time";
    const playing = playbackCue(cue);
    seek.textContent = `${formatTime(playing.start_ms)}–${formatTime(playing.end_ms)}`;
    seek.title = playing.text === cue.text ? "跳到譯文字幕起始時間" : `播放整句：${playing.text}`;
    seek.addEventListener("click", () => seekTo(playing.start_ms));
    const copy = document.createElement("div");
    copy.className = "translation-cue-copy";
    appendHighlighted(copy, cue.text, query);

    const sources = document.createElement("div");
    sources.className = "translation-cue-sources";
    (cue.source_segment_ids || []).forEach((sourceId: string | number) => {
      const source = sourceById.get(String(sourceId));
      const link = document.createElement("button");
      link.type = "button";
      link.className = "translation-cue-source";
      const excerpt = source?.source_text || `原文片段 ${sourceId}`;
      const range = (cue.source_word_ranges || []).find((item: AppWordRange) => String(item.segment_id) === String(sourceId));
      link.textContent = `${formatTime(source?.start_ms ?? playing.start_ms)} · ${excerpt.slice(0, 26)}${excerpt.length > 26 ? "…" : ""}${range ? `（詞 ${range.word_start + 1}–${range.word_end + 1}）` : ""}`;
      link.title = source?.source_text || "來源字幕已不存在";
      link.disabled = !source;
      if (source) link.addEventListener("click", () => seekTo(source.start_ms));
      sources.append(link);
    });
    if (!sources.childElementCount) {
      const unmapped = document.createElement("span");
      unmapped.textContent = "無來源映射";
      sources.append(unmapped);
    }
    copy.append(sources);

    const actions = document.createElement("div");
    actions.className = "translation-cue-actions";
    const addAction = (label: string, handler: () => void, disabled = false) => {
      const button = document.createElement("button");
      button.type = "button";
      button.className = "text-button";
      button.textContent = label;
      button.disabled = disabled;
      button.addEventListener("click", handler);
      actions.append(button);
      return button;
    };
    const editing = state.editingTranslationCueId === cue.id;
    addAction(editing ? "取消編輯" : "編輯譯文／時間", () => {
      state.editingTranslationCueId = editing ? null : cue.id;
      state.splittingTranslationCueId = null;
      renderTranscript();
    });
    const previous = cueIndex > 0 ? matches[cueIndex - 1] : null;
    const following = cueIndex + 1 < matches.length ? matches[cueIndex + 1] : null;
    addAction("合併上一段", () => subtitleCueMutation(
      "/api/videos/:videoId/translation-cues/merge", { cue_ids: [previous!.id, cue.id] }, "已合併譯文字幕",
    ), !previous || Boolean(query));
    addAction("合併下一段", () => subtitleCueMutation(
      "/api/videos/:videoId/translation-cues/merge", { cue_ids: [cue.id, following!.id] }, "已合併譯文字幕",
    ), !following || Boolean(query));
    const canSplit = (cue.source_segment_ids || []).length === 1
      && String(cue.text || "").length >= 2 && cue.end_ms - cue.start_ms >= 2;
    const splitting = state.splittingTranslationCueId === cue.id;
    addAction(splitting ? "取消拆分" : "拆分譯文", () => {
      state.splittingTranslationCueId = splitting ? null : cue.id;
      state.editingTranslationCueId = null;
      renderTranscript();
    }, !canSplit || Boolean(query));
    copy.append(actions);

    if (editing) {
      const form = document.createElement("form");
      form.className = "translation-cue-editor";
      const timeInput = (labelText: string, value: number) => {
        const label = document.createElement("label");
        label.textContent = labelText;
        const input = document.createElement("input");
        input.type = "number";
        input.min = "0";
        input.step = "0.001";
        input.value = (Number(value) / 1000).toFixed(3);
        label.append(input);
        return { label, input };
      };
      const start = timeInput("開始時間（秒）", cue.start_ms);
      const end = timeInput("結束時間（秒）", cue.end_ms);
      const textLabel = document.createElement("label");
      textLabel.textContent = "譯文內容";
      const text = document.createElement("textarea");
      text.required = true;
      text.value = cue.text;
      textLabel.append(text);
      const formActions = document.createElement("div");
      formActions.className = "translation-cue-editor-actions";
      const save = document.createElement("button");
      save.type = "submit";
      save.className = "small-primary";
      save.textContent = "儲存譯文";
      formActions.append(save);
      form.append(start.label, end.label, textLabel, formActions);
      form.addEventListener("submit", async (event) => {
        event.preventDefault();
        const startMs = Math.round(Number(start.input.value) * 1000);
        const endMs = Math.round(Number(end.input.value) * 1000);
        if (!Number.isFinite(startMs) || !Number.isFinite(endMs) || endMs <= startMs) {
          notify("請輸入有效的譯文起訖時間（秒）。");
          return;
        }
        save.disabled = true;
        const videoId = state.video?.id;
        try {
          const result = await request<AppTranslationCueResponse>(`/api/videos/${videoId}/translation-cues/${cue.id}`, {
            method: "PUT", headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ start_ms: startMs, end_ms: endMs, text: text.value }),
          });
          if (state.video?.id !== videoId) return;
          state.editingTranslationCueId = null;
          setTranslationCues(result);
          notify("譯文字幕已儲存");
        } catch (error: unknown) { notify((error as Error).message); save.disabled = false; }
      });
      copy.append(form);
    }

    if (splitting) {
      const form = document.createElement("form");
      form.className = "translation-cue-editor translation-cue-split-editor";
      const splitIndex = translationSplitIndex(cue.text);
      const first = document.createElement("textarea");
      first.required = true;
      first.setAttribute("aria-label", "拆分後第一段譯文");
      first.value = cue.text.slice(0, splitIndex);
      const second = document.createElement("textarea");
      second.required = true;
      second.setAttribute("aria-label", "拆分後第二段譯文");
      second.value = cue.text.slice(splitIndex);
      const boundary = document.createElement("input");
      boundary.type = "number";
      boundary.min = String((cue.start_ms + 1) / 1000);
      boundary.max = String((cue.end_ms - 1) / 1000);
      boundary.step = "0.001";
      boundary.value = ((cue.start_ms + cue.end_ms) / 2000).toFixed(3);
      boundary.setAttribute("aria-label", "兩段譯文的時間分界（秒）");
      const formActions = document.createElement("div");
      formActions.className = "translation-cue-editor-actions";
      const submit = document.createElement("button");
      submit.type = "submit";
      submit.className = "small-primary";
      submit.textContent = "確認拆分";
      formActions.append(submit);
      form.append(first, second, boundary, formActions);
      form.addEventListener("submit", (event) => {
        event.preventDefault();
        const splitAt = Math.round(Number(boundary.value) * 1000);
        if (!Number.isFinite(splitAt) || splitAt <= cue.start_ms || splitAt >= cue.end_ms) {
          notify("分割時間必須位於譯文片段的起訖時間之間。");
          return;
        }
        submit.disabled = true;
        subtitleCueMutation(`/api/videos/:videoId/translation-cues/${cue.id}/split`, {
          first_text: first.value, second_text: second.value, split_at_ms: splitAt,
        }, "已拆分譯文字幕").finally(() => { submit.disabled = false; });
        state.splittingTranslationCueId = null;
      });
      copy.append(form);
    }
    row.append(seek, copy);
    list.append(row);
  });
  return matches.length;
}

const visibleIntervals = new Map<number, () => void>();

function setVisibleInterval(fn: () => void, ms: number): number {
  const id = setInterval(() => { if (!document.hidden) fn(); }, ms) as unknown as number;
  visibleIntervals.set(id, fn);
  return id;
}

function clearVisibleInterval(id: number | null | undefined) {
  if (id == null) return;
  visibleIntervals.delete(id);
  clearInterval(id);
}

document.addEventListener("visibilitychange", () => {
  if (document.hidden) return;
  visibleIntervals.forEach((fn) => fn());
});

function debounced(fn: () => void, ms: number): () => void {
  let timer: number | undefined;
  return () => {
    clearTimeout(timer);
    timer = setTimeout(fn, ms) as unknown as number;
  };
}

function renderTranscript() {
  const segments = activeSegments();
  const translationCues = activeTranslationCues();
  // Seek with the playback clock, but keep edits tied to the original ids and text.
  const playbackStarts = new Map(state.video?.caption_timeline?.segments.map((row) => [row.id, row.start_ms]));
  const query = $<HTMLInputElement>("#transcriptSearch").value.trim();
  const lowerQuery = query.toLocaleLowerCase();
  const filtered = query
    ? segments.filter((item: AppSegment) => `${item.speaker || ""} ${item.source_text} ${translationCues.length ? "" : item.translated_text}`.toLocaleLowerCase().includes(lowerQuery))
    : segments;
  $<HTMLSpanElement>("#segmentCount").textContent = segments.length as unknown as string;
  $<HTMLDivElement>("#transcriptEmpty").hidden = segments.length > 0;
  $<HTMLDivElement>("#transcriptFooter").hidden = segments.length === 0;
  const list = $<HTMLDivElement>("#transcriptList");
  list.replaceChildren();
  filtered.forEach((segment: AppSegment) => {
    const row = document.createElement("article");
    row.className = "transcript-row";
    const seek = document.createElement("button");
    seek.className = "transcript-time";
    seek.type = "button";
    const seekMS = playbackStarts.get(segment.id) ?? segment.start_ms;
    seek.textContent = formatTime(seekMS);
    seek.addEventListener("click", () => seekTo(seekMS));
    const copy = document.createElement("div");
    copy.className = "transcript-copy";
    const original = document.createElement("p");
    appendHighlighted(original, segment.source_text, query);
    copy.append(original);
    const translationText = translationCues.length
      ? ""
      : segment.translated_text || (segment.source_text ? MISSING_TRANSLATION : "");
    if (translationText) {
      const translation = document.createElement("p");
      translation.className = segment.translated_text ? "translation" : "translation missing-translation";
      appendHighlighted(translation, translationText, query);
      copy.append(translation);
    }
    const edit = document.createElement("button");
    edit.type = "button";
    edit.className = "transcript-edit-button";
    edit.textContent = state.editingSegmentId === segment.id ? "取消校正" : "校正";
    edit.addEventListener("click", () => {
      state.editingSegmentId = state.editingSegmentId === segment.id ? null : segment.id;
      renderTranscript();
    });
    copy.append(edit);
    if (state.editingSegmentId === segment.id) {
      const editor = document.createElement("form");
      editor.className = "transcript-editor";
      const sourceInput = document.createElement("textarea");
      sourceInput.value = segment.source_text;
      sourceInput.setAttribute("aria-label", "原文字幕");
      const translationInput = translationCues.length ? null : document.createElement("textarea");
      if (translationInput) {
        translationInput.value = segment.translated_text;
        translationInput.setAttribute("aria-label", "繁體中文翻譯");
        translationInput.placeholder = "繁體中文翻譯（選填）";
      }
      const actions = document.createElement("div");
      actions.className = "transcript-editor-actions";
      const save = document.createElement("button");
      save.type = "submit";
      save.className = "small-primary";
      save.textContent = "儲存校正";
      actions.append(save);
      // Merging and deleting reuse the existing batch endpoint: the cue ids and
      // the source cue of a merge stay attached, and the edit creates one revision.
      const position = segments.findIndex((item: AppSegment) => item.id === segment.id);
      const previous = position > 0 ? segments[position - 1] : null;
      const following = position >= 0 && position + 1 < segments.length ? segments[position + 1] : null;
      const cueAction = (label: string, handler: () => void, enabled = true) => {
        const button = document.createElement("button");
        button.type = "button";
        button.className = "text-button";
        button.textContent = label;
        button.disabled = !enabled;
        button.addEventListener("click", handler);
        actions.append(button);
        return button;
      };
      cueAction("合併上一段", () => {
        if (!previous) return;
        applyCueOperations([{ type: "merge", ids: [previous.id, segment.id] }], "已合併上一段");
      }, Boolean(previous));
      cueAction("合併下一段", () => {
        if (!following) return;
        applyCueOperations([{ type: "merge", ids: [segment.id, following.id] }], "已合併下一段");
      }, Boolean(following));
      cueAction("刪除本段", async () => {
        const video = state.video;
        if (!video) return;
        const revision = video.current_subtitle_revision;
        if (!await confirmWorkspaceAction(
          "刪除這段字幕？", "這個操作會建立新修訂，舊版本仍保留。", "刪除字幕", true,
        )) return;
        if (!isViewingVideo(video.id) || state.video?.current_subtitle_revision !== revision) return;
        await applyCueOperations([{ type: "delete", id: segment.id }], "已刪除本段", video.id);
      });
      editor.append(sourceInput);
      if (translationInput) editor.append(translationInput);
      editor.append(actions);
      editor.addEventListener("submit", async (event) => {
        event.preventDefault();
        save.disabled = true;
        const sourceWasEdited = sourceInput.value !== segment.source_text;
        const hadTranslation = Boolean(segment.translated_text)
          || translationCues.some((cue: AppTranslationCue) => (cue.source_segment_ids || []).some((id: string | number) => String(id) === String(segment.id)));
        const body: { source_text: string; translated_text?: string } = { source_text: sourceInput.value };
        if (translationInput) body.translated_text = translationInput.value;
        const videoId = state.video!.id;
        try {
          const result = await request<AppTranscriptSaveResponse>(`/api/videos/${videoId}/transcript/${segment.id}`, {
            method: "PUT", headers: { "Content-Type": "application/json" },
            body: JSON.stringify(body),
          });
          if (state.video?.id !== videoId) return;
          const updated = result.segments ?? state.video.segments.map((item) => item.id === segment.id ? result.segment : item);
          replaceSubtitleTracks(state.video, updated, result.translation_cues, result.revision, result.caption_timeline);
          state.editingSegmentId = null;
          renderTranscript();
          renderCurrentCaption();
          const translationCleared = hadTranslation && !result.segment.translated_text;
          notify(sourceWasEdited && translationCleared
            ? "字幕校正已儲存；原文已變更，舊譯文已清除，請重新翻譯"
            : "字幕校正已儲存");
        } catch (error: unknown) { notify((error as Error).message); save.disabled = false; }
      });
      copy.append(editor);
    }
    row.append(seek, copy);
    list.append(row);
  });
  const matchingCueCount = renderTranslationCues(query);
  if (query && !filtered.length && !matchingCueCount) {
    const empty = document.createElement("div");
    empty.className = "transcript-empty";
    empty.textContent = "沒有符合的字幕";
    list.append(empty);
  }
}

function seekTo(milliseconds: number) {
  const player = $<HTMLVideoElement>("#videoPlayer");
  if (player.hidden || !Number.isFinite(player.duration)) {
    notify("請先上傳並載入影片");
    return;
  }
  player.currentTime = Math.max(0, milliseconds / 1000);
  player.play().catch(() => {});
}

interface WorkspaceWebkitVideo {
  webkitEnterFullscreen?: () => void;
  webkitExitFullscreen?: () => void;
  webkitDisplayingFullscreen?: boolean;
}

/* iPhone Safari has no element fullscreen: fall back to the video's native
   fullscreen so the F key and the control bar always do something useful. */
async function toggleWorkspaceFullscreen() {
  const wrap = $<HTMLDivElement>("#playerWrap");
  const player = $<HTMLVideoElement & WorkspaceWebkitVideo>("#videoPlayer");
  try {
    if (document.fullscreenElement === wrap) await document.exitFullscreen();
    else if (document.webkitFullscreenElement === wrap && document.webkitExitFullscreen) await document.webkitExitFullscreen();
    else if (player.webkitDisplayingFullscreen) player.webkitExitFullscreen?.();
    else if (wrap.requestFullscreen) await wrap.requestFullscreen();
    else if (wrap.webkitRequestFullscreen) await wrap.webkitRequestFullscreen();
    else if (player.webkitEnterFullscreen) player.webkitEnterFullscreen();
    else notify("此瀏覽器不支援全螢幕播放。");
  } catch (_) { notify("無法開啟全螢幕，請繼續使用頁內播放器。"); }
}

const playerControls = window.VidoraPlayerControls.create({
  player: $<HTMLVideoElement>("#videoPlayer"), container: $<HTMLDivElement>("#playerWrap"), onError: notify,
  onFullscreen: toggleWorkspaceFullscreen,
  // Stay tappable where element fullscreen is missing (iPhone Safari): the tap
  // then explains itself instead of a dead disabled button no tooltip can reach.
  canFullscreen: () => true,
  storyboards: () => videoStoryboard,
  fetchStoryboard: (url) => request(url, { cache: "no-store" }),
});
const chapterController = window.VidoraChapters.create({
  root: $<HTMLDivElement>("#chaptersContent"), player: $<HTMLVideoElement>("#videoPlayer"), request,
  canGenerate: () => Boolean(state.config.ai_available && activeSegments().length),
  onSeek: seekTo,
  onChange: (chapters) => playerControls.setChapters(chapters),
});

const captionEngine = VidoraCaptions.create({
  player: $<HTMLVideoElement>("#videoPlayer"), container: $<HTMLDivElement>("#playerWrap"),
  overlay: $<HTMLDivElement>("#captionOverlay"), source: $<HTMLSpanElement>("#captionSource"), translation: $<HTMLSpanElement>("#captionTranslation"),
  track: $<HTMLTrackElement>("#nativeCaptionTrack"), panel: $<HTMLDivElement>("#captionStylePanel"), controlPrefix: "captionStyle_",
  schema: () => state.config.caption_style,
  data: () => state.video ? {
    id: state.video.id, revision: state.video.current_subtitle_revision || 0,
    duration_ms: state.video.duration_ms, settings: state.video.settings as unknown as CaptionsSettings, mode: playerCaptionMode(),
    segments: state.video.caption_timeline?.segments ?? activeSegments(),
    translation_cues: state.video.caption_timeline?.translation_cues ?? activeTranslationCues(),
    layout: state.activeSubtitleLayout,
  } : null,
  onStyleInput: () => saveSettings(),
  onPresentationChange: (presentation: CaptionsPresentation) => {
    $<HTMLParagraphElement>("#captionFormatNote").textContent = presentation.note;
    $<HTMLParagraphElement>("#captionFormatNote").hidden = !presentation.note;
  },
} satisfies CaptionsCreateOptions);

function captionStyleSchema() {
  return captionEngine.schema();
}

function renderCaptionStylePanel() {
  captionEngine.renderControls();
}

function captionPresentation() {
  return captionEngine.presentation();
}

function applySettings() {
  captionEngine.apply();
  $<HTMLSelectElement>("#captionModeSelect").value = playerCaptionSelection();
  $<HTMLButtonElement>("#captionFormatButton").textContent = captionEngine.style().format.toUpperCase();
  syncCaptionModeButtons();
  const note = captionPresentation().note;
  $<HTMLParagraphElement>("#captionFormatNote").textContent = note;
  $<HTMLParagraphElement>("#captionFormatNote").hidden = !note;
}

function renderCurrentCaption() {
  captionEngine.render();
}

function settingsFromForm() {
  return {
    ...captionEngine.readControls(),
    caption_mode: $<HTMLSelectElement>("#captionModeSelect").value,
    caption_format: state.video?.settings?.caption_format || "vtt",
  };
}

/** Back to the schema defaults without touching anything else (G07). One click: */
async function resetCaptionStyle() {
  if (!state.video) return;
  const defaults = captionEngine.defaults();
  await updateVideo({ settings: { ...state.video.settings, ...defaults } }, "字幕樣式已重設為預設值，字幕文字未變更");
  applySettings();
}

function saveSettings() {
  if (!state.video) return;
  state.video.settings = { ...state.video.settings, ...settingsFromForm() };
  const videoId = state.video.id;
  const settings = { ...state.video.settings };
  applySettings();
  clearTimeout(state.saveTimer!);
  state.saveTimer = setTimeout(async () => {
    try {
      await request(`/api/videos/${videoId}`, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ settings }),
      });
    } catch (error: unknown) {
      notify((error as Error).message);
    }
  }, 350);
}

function renderGlossary() {
  const list = $<HTMLDivElement>("#glossaryList");
  list.replaceChildren();
  (state.video?.settings?.glossary || []).forEach((term: AppGlossaryTerm, index: number) => {
    const chip = document.createElement("span");
    chip.className = "glossary-term";
    chip.append(document.createTextNode(`${term.source} → ${term.target}`));
    const remove = document.createElement("button");
    remove.type = "button";
    remove.textContent = "×";
    remove.setAttribute("aria-label", `移除 ${term.source}`);
    remove.addEventListener("click", () => updateGlossary(index));
    chip.append(remove);
    list.append(chip);
  });
}

async function updateGlossary(removeIndex = -1, addTerm: AppGlossaryTerm | null = null) {
  const glossary = [...(state.video?.settings?.glossary || [])];
  if (removeIndex >= 0) glossary.splice(removeIndex, 1);
  if (addTerm) glossary.push(addTerm);
  state.video!.settings = { ...state.video!.settings, glossary };
  try {
    const result = await request<AppVideoResponse>(`/api/videos/${state.video!.id}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ settings: state.video!.settings }),
    });
    state.video = result.video;
    renderGlossary();
    notify("術語對照已儲存");
  } catch (error: unknown) {
    notify((error as Error).message);
  }
}

function reviewOptions(selector: string): { review_rounds?: number } {
  const value = document.querySelector<HTMLSelectElement>(selector)?.value;
  if (!value) return {};
  const rounds = Number(value);
  return rounds === 0 || rounds === 1 || rounds === 2 ? { review_rounds: rounds } : {};
}

/** Queue one background job through the shared job service (G09). */
async function startVideoJob(kind: string, body: AppVideoJobRequest = {}, query = "") {
  const result = await request<AppJobResponse>(`/api/videos/${state.video!.id}/jobs?kind=${kind}${query}`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  });
  state.currentJob = result.job;
  renderProcessingStatus(state.currentJob);
  refreshJobBadge();
  return result.job;
}

async function runTranscription(button: Event | EventTarget | null = $<HTMLButtonElement>("#transcribeButton")) {
  void button; // 選單呼叫端會傳入觸發元素；目前流程不需要它，保留參數以免改動呼叫端。
  if (!state.video?.has_media) return notify("請先上傳影片");
  if (!state.config.transcription_available) return notify(TRANSCRIPTION_KEY_HINT);
  const selection = checkedLanguageSelection("video");
  if (!selection) return;
  try {
    await startVideoJob("transcribe", { language_selection: selection, ...reviewOptions("#jobReviewRounds") });
    notify(state.config.ai_available
      ? "已排入背景轉錄；轉錄、AI 校正與後續處理的進度可在「處理工作」查看"
      : "已排入背景轉錄；完成後字幕會自動更新，可關閉頁面稍後回來");
  } catch (error: unknown) {
    notify((error as Error).message);
  }
}

async function runTranslation(opener: Event | EventTarget | null = $<HTMLButtonElement>("#translateButton")) {
  if (!state.video || !activeSegments().length) return;
  if (!state.config.ai_available) return notify(AI_KEY_HINT);
  try {
    await startVideoJob("translate_preview", reviewOptions("#jobReviewRounds"));
    state.translationPreviewOpener = opener;
    notify("已在背景產生候選翻譯；完成後可逐段比較，再選擇是否套用");
  } catch (error: unknown) {
    notify((error as Error).message);
  }
}

function renderTranslationPreview(preview: AppTranslationPreview, comparisonItems?: AppTranslationPreviewItem[]) {
  const items = comparisonItems ?? preview.items ?? [];
  state.translationPreview = preview;
  const list = $<HTMLDivElement>("#translationPreviewList");
  list.replaceChildren();
  items.forEach((item) => {
    const row = document.createElement("div");
    row.className = "translation-preview-row";
    row.setAttribute("role", "listitem");
    const time = document.createElement("div");
    time.className = "translation-preview-time";
    time.textContent = `${formatTime(item.start_ms)} – ${formatTime(item.end_ms)}`;
    row.append(time);
    const columns = document.createElement("div");
    columns.className = "translation-preview-columns";
    [
      ["原文", item.source_text],
      ["目前譯文", item.current_text || "（目前沒有譯文）"],
      ["候選譯文", item.candidate_text],
    ].forEach(([label, text]) => {
      const column = document.createElement("div");
      column.className = "translation-preview-column";
      const heading = document.createElement("strong");
      heading.textContent = label;
      const content = document.createElement("p");
      content.textContent = text || "（空白）";
      column.append(heading, content);
      columns.append(column);
    });
    row.append(columns);
    list.append(row);
  });
  const status = $<HTMLParagraphElement>("#translationPreviewStatus");
  status.textContent = preview.stale
    ? `這份候選是根據字幕修訂 r${preview.base_revision} 產生；目前字幕已更新，為保護新修改，不能套用。`
    : `候選根據字幕修訂 r${preview.base_revision} 產生，共 ${items.length} 段。檢視完成後可套用，套用會保留目前字幕版本。`;
  $<HTMLButtonElement>("#applyTranslationPreviewButton").disabled = Boolean(preview.stale) || !items.length;
  openDialogById("#translationPreviewDialog", state.translationPreviewOpener || $<HTMLButtonElement>("#translateButton"));
}

async function openTranslationPreview(videoId: string, previewId: string, force = false) {
  const key = `${videoId}:${previewId}`;
  if ((!force && state.openedTranslationPreviewIds.has(key)) || state.video?.id !== videoId) return;
  state.openedTranslationPreviewIds.add(key);
  try {
    const result = await request<AppTranslationPreviewResponse>(`/api/videos/${videoId}/translation-previews/${previewId}`);
    if (state.video?.id !== videoId) return;
    renderTranslationPreview(result.preview, result.comparison_items);
  } catch (error: unknown) {
    state.openedTranslationPreviewIds.delete(key);
    notify(`候選翻譯無法載入：${(error as Error).message}`);
  }
}

async function applyTranslationPreview() {
  const preview = state.translationPreview;
  if (!preview || preview.stale || state.video?.id !== preview.video_id) return;
  const button = $<HTMLButtonElement>("#applyTranslationPreviewButton");
  button.disabled = true;
  $<HTMLParagraphElement>("#translationPreviewStatus").textContent = "正在檢查字幕修訂並套用候選譯文…";
  try {
    await request(`/api/videos/${preview.video_id}/translation-previews/${preview.id}/apply`, { method: "POST" });
    closeDialogById("#translationPreviewDialog");
    state.translationPreview = null;
    await refreshVideos(preview.video_id, { saveProgress: false });
    notify("候選譯文已套用，原字幕已保留為可回復版本");
  } catch (error: unknown) {
    $<HTMLParagraphElement>("#translationPreviewStatus").textContent = (error as Error).message;
    try {
      const result = await request<AppTranslationPreviewResponse>(`/api/videos/${preview.video_id}/translation-previews/${preview.id}`);
      renderTranslationPreview(result.preview, result.comparison_items);
    } catch { /* Keep the actionable apply error in the open dialog. */ }
  } finally {
    if (state.translationPreview && !state.translationPreview.stale) button.disabled = false;
  }
}

function chatModelLine(metadata: AppChatMetadata | undefined = {}) {
  return String(metadata?.model?.model_id || "").trim();
}

/** Copy one answer, as plain text and as rich text when the browser allows it. */
async function copyChatMessage(message: HTMLElement) {
  const source = message?.dataset?.markdown ?? "";
  const body = message?.querySelector(".chat-answer") || message;
  const plain = source || body?.textContent || "";
  const rich = htmlOf(body);
  try {
    if (rich && navigator.clipboard?.write && window.ClipboardItem) {
      await navigator.clipboard.write([
        new window.ClipboardItem({
          "text/plain": new Blob([plain], { type: "text/plain" }),
          "text/html": new Blob([rich], { type: "text/html" }),
        }),
      ]);
    } else if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(plain);
    } else {
      throw new Error("no clipboard");
    }
    const button = message?.querySelector<HTMLButtonElement>(".chat-copy-button");
    if (button) {
      button.textContent = "已複製";
      setTimeout(() => { button.textContent = "複製"; }, 1500);
    }
    notify("已複製這則回答");
  } catch {
    // A browser that refuses the clipboard, or a target without a rich text
    // editor, still gets the plain text.
    try {
      await navigator.clipboard.writeText(plain);
      notify("已複製這則回答（純文字）");
    } catch {
      notify("瀏覽器未授權剪貼簿存取，請手動選取文字複製");
    }
  }
}

function updateAskPanelDensity() {
  // A long conversation needs the room more than the introduction does, so
  // the introduction and the suggestions step aside once there is a real
  // exchange to read.
  const hasExchange = Boolean($<HTMLDivElement>("#chatMessages").querySelector(".chat-message"));
  document.body.classList.toggle("ask-ai-compact", hasExchange);
}

function updateChatContext(message: HTMLElement, context: AppChatContext = {}) {
  // A turn shows the frame it carried and nothing else; times, transcript
  // modes and revisions stay in the saved metadata instead of the answer.
  const thumbnail = context.frame_thumbnail;
  if (!/^data:image\/(?:jpeg|png);base64,[A-Za-z0-9+/]+={0,2}$/.test(thumbnail || "")) {
    message.querySelector(".chat-context-content")?.remove();
    return;
  }
  let container = message.querySelector<HTMLDivElement>(".chat-context-content");
  if (!container) {
    container = document.createElement("div");
    container.className = "chat-context-content";
    message.append(container);
  }
  const thumb = document.createElement("img");
  thumb.className = "chat-frame-thumbnail";
  thumb.src = thumbnail!;
  thumb.alt = "提問當下的影片畫面";
  container.replaceChildren(thumb);
}

function addChatMessage(role: string, content: string, options: AppChatMessageOptions = {}) {
  const message = document.createElement("div");
  message.className = `chat-message ${role}`;
  if (role === "assistant") {
    // The answer keeps its Markdown, so a copy leaves with the same structure.
    message.dataset.markdown = String(content ?? "");
    const body = document.createElement("div");
    body.className = "chat-answer";
    renderReadingInto(body, content, true, { timestamps: true });
    message.append(body);
    const copy = document.createElement("button");
    copy.type = "button";
    copy.className = "chat-copy-button";
    copy.textContent = "複製";
    copy.setAttribute("aria-label", "複製這則回答");
    copy.addEventListener("click", () => copyChatMessage(message));
    message.append(copy);
  } else {
    message.textContent = content;
  }
  $<HTMLDivElement>("#chatMessages").append(message);
  updateChatContext(message, options.context || {});
  if (options.notice) {
    const notice = document.createElement("div");
    notice.className = "chat-notice";
    notice.textContent = options.notice;
    message.append(notice);
  }
  if (options.retry) {
    const retry = document.createElement("button");
    retry.type = "button";
    retry.className = "chat-retry-button";
    retry.textContent = "重試這個問題";
    retry.addEventListener("click", () => askQuestion(options.retry));
    message.append(retry);
  }
  if (options.sources?.length) {
    const sources = document.createElement("div");
    sources.className = "source-list";
    const label = document.createElement("span");
    label.textContent = "參考片段";
    label.className = "source-list-label";
    sources.append(label);
    options.sources.forEach((source: AppChatSource) => {
      const link = document.createElement("button");
      link.type = "button";
      link.className = "source-link";
      link.textContent = `${formatTime(source.start_ms)} · ${source.translated_text || source.source_text}`;
      link.addEventListener("click", () => seekTo(source.start_ms));
      sources.append(link);
    });
    message.append(sources);
  }
  if (options.webSources?.length) {
    const sources = document.createElement("div");
    sources.className = "source-list web-source-list";
    const label = document.createElement("span");
    label.textContent = "外部搜尋資料";
    sources.append(label);
    options.webSources.forEach((source: AppChatWebSource) => {
      const link = document.createElement("a");
      link.className = "source-link";
      link.href = (source.url || source.link)!;
      link.target = "_blank";
      link.rel = "noopener noreferrer";
      link.textContent = (source.title || source.url || source.link)!;
      sources.append(link);
    });
    message.append(sources);
  }
  const modelText = chatModelLine(options.metadata);
  if (modelText) {
    const model = document.createElement("div");
    model.className = "chat-usage";
    model.textContent = modelText;
    message.append(model);
  }
  $<HTMLDivElement>("#chatMessages").scrollTop = $<HTMLDivElement>("#chatMessages").scrollHeight;
  updateAskPanelDensity();
  return message;
}

function addPendingMessage() {
  const message = document.createElement("div");
  message.className = "chat-message assistant";
  message.classList.add("pending");
  const typing = document.createElement("span");
  typing.className = "ask-typing";
  typing.setAttribute("aria-hidden", "true");
  typing.append(...Array.from({ length: 3 }, () => document.createElement("span")));
  const label = document.createElement("span");
  label.className = "sr-only";
  label.textContent = "AI 正在回答";
  message.append(typing, label);
  $<HTMLDivElement>("#chatMessages").append(message);
  $<HTMLDivElement>("#chatMessages").scrollTop = $<HTMLDivElement>("#chatMessages").scrollHeight;
  updateAskPanelDensity();
  return message;
}

// The frozen 8 MiB request cap (contract.md §1.1) bounds how much history one
// question may carry; when the conversation plus a captured frame would not
// fit, the OLDEST turns drop whole — the newest context always travels.
function askHistoryWithinBodyLimit(turns: AppChatMessage[], budgetChars: number): AppChatMessage[] {
  let total = 0;
  let start = turns.length;
  while (start > 0) {
    const size = JSON.stringify(turns[start - 1]).length;
    if (total + size > budgetChars && start < turns.length) break;
    total += size;
    start -= 1;
  }
  return turns.slice(start);
}

async function askQuestion(question: string | undefined) {
  const normalized = String(question ?? "").trim();
  if (!normalized || !state.video) return;
  // One generation per video at a time. A second question waits instead of
  // overwriting the running one, so two answers never race for the same slot.
  if (state.activeGenerationId) {
    notify("上一個問題還在生成中，請先等待或按「停止」。");
    return false;
  }
  const includeFrame = $<HTMLInputElement>("#includeFrameInput").checked && !$<HTMLInputElement>("#includeFrameInput").disabled;
  const googleSearch = $<HTMLInputElement>("#googleSearchInput").checked && !$<HTMLInputElement>("#googleSearchInput").disabled;
  if (!activeSegments().length && !includeFrame && !googleSearch) return notify("請先匯入字幕或完成語音轉錄");
  const videoId = state.video.id;
  const token = ++state.chatToken;
  const generationId = newGenerationId();
  state.activeGenerationId = generationId;
  setGenerating(true);
  const questionMessage = addChatMessage("user", normalized);
  const pending = addPendingMessage();
  let frameDataUrl = "";
  let snapshotTimeMs = askSnapshotTimeMs();
  const frameController = includeFrame ? new AbortController() : null;
  let questionContext: AppChatContext = {
    snapshot_time_ms: snapshotTimeMs,
    frame_status: includeFrame ? "capturing" : "",
  };
  updateChatContext(questionMessage, questionContext);
  state.activeFramePreview = includeFrame
    ? { message: questionMessage, context: questionContext, controller: frameController } : null;
  try {
    if (includeFrame) {
      try {
        let snapshot = currentAskSnapshot();
        if (!snapshot) {
          if (!askFrameReady($<HTMLVideoElement>("#videoPlayer"))) await waitForAskFrame(frameController!.signal);
          if (token !== state.chatToken || state.video?.id !== videoId) return false;
          snapshot = captureFrame({ pin: false });
        }
        frameDataUrl = snapshot.dataUrl;
        snapshotTimeMs = snapshot.timeMs;
      } catch {
        if (token !== state.chatToken || state.video?.id !== videoId) return false;
        questionContext.frame_status = "capture_failed";
        updateChatContext(questionMessage, questionContext);
        throw new Error("無法擷取目前畫面，問題尚未送出。請等影片載入完成後重試，或取消勾選「附上目前畫面」。");
      }
    }
    questionContext = {
      snapshot_time_ms: snapshotTimeMs,
      frame_attachment: Boolean(frameDataUrl),
      frame_thumbnail: frameDataUrl,
      frame_status: frameDataUrl ? "pending" : "",
    };
    updateChatContext(questionMessage, questionContext);
    state.activeFramePreview = frameDataUrl
      ? { message: questionMessage, context: questionContext, controller: frameController } : null;
    const result = await request<AppAskResponse>(`/api/videos/${videoId}/ask`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        question: normalized, frame_data_url: frameDataUrl, google_search: googleSearch,
        // The moment the context belongs to, not wherever playback reached.
        snapshot_time_ms: snapshotTimeMs,
        history: askHistoryWithinBodyLimit(state.chatHistory, frameDataUrl ? 300_000 : 1_200_000),
        generation_id: generationId,
      }),
    });
    pending.remove();
    if (token !== state.chatToken || state.video?.id !== videoId || result.cancelled) return false;
    const metadata = { model: result.model, usage: result.usage };
    const saved = result.messages || [];
    const confirmedContext: AppChatContext = saved.find((message: AppChatMessage) => message.role === "user")?.context || result.context || {};
    questionContext = {
      ...questionContext, ...confirmedContext,
      frame_thumbnail: confirmedContext.frame_thumbnail || frameDataUrl,
      frame_status: confirmedContext.frame_status || (frameDataUrl ? "unconfirmed" : questionContext.frame_status),
    };
    updateChatContext(questionMessage, questionContext);
    addChatMessage("assistant", result.answer || "（沒有內容）", {
      notice: result.notice, sources: result.sources, webSources: result.web_sources, metadata,
      context: result.context,
    });
    if (saved.length) {
      (state.chatHistory || []).push(...saved);
    } else {
      (state.chatHistory || []).push(
        { role: "user", content: normalized, sources: [], web_sources: [], context: questionContext },
        { role: "assistant", content: result.answer!, sources: result.sources || [], web_sources: result.web_sources || [], context: result.context, metadata },
      );
    }
    return true;
  } catch (error: unknown) {
    pending.remove();
    if (token !== state.chatToken || state.video?.id !== videoId) return false;
    // The question stays on screen, so a failure can be tried again without
    // typing it a second time.
    addChatMessage("assistant", (error as Error).message, {
      notice: "這次詢問沒有完成，請再試一次。",
      retry: normalized,
    });
    return false;
  } finally {
    frameController?.abort();
    if (questionContext.frame_status === "pending") {
      updateChatContext(questionMessage, { ...questionContext, frame_status: "unconfirmed" });
    }
    if (state.activeGenerationId === generationId) {
      state.activeGenerationId = null;
      state.activeFramePreview = null;
      setGenerating(false);
    }
  }
}

function promptHistory() {
  return (state.chatHistory || [])
    .filter((message: AppChatMessage) => message.role === "user" && message.content)
    .map((message: AppChatMessage) => message.content);
}

/** Whether an arrow key may walk through the question history.

 * A question that is several lines long keeps the arrow keys for the caret:
 * the history is only reached when the caret sits on the first or the last
 * line, which is where a walk through the questions belongs.
 */
function caretCanMove(input: HTMLTextAreaElement) {
  const text = String(input?.value ?? "");
  if (!text.includes("\n")) return true;
  const caret = Number.isInteger(input.selectionStart) ? input.selectionStart : text.length;
  const before = text.slice(0, caret);
  const lines = before.split("\n");
  if (lines.length <= 1) return true;
  return false;
}

function recallPrompt(direction: number) {
  const input = $<HTMLTextAreaElement>("#questionInput");
  const history = promptHistory();
  if (!history.length) return;
  if (state.promptIndex === -1) state.promptDraft = input.value;
  let index = state.promptIndex === -1
    ? (direction < 0 ? history.length - 1 : history.length)
    : state.promptIndex + direction;
  if (index < 0) index = 0;
  if (index >= history.length) {
    state.promptIndex = -1;
    input.value = state.promptDraft;
    return;
  }
  state.promptIndex = index;
  input.value = history[index];
  if (input.setSelectionRange) input.setSelectionRange(input.value.length, input.value.length);
}

function newGenerationId() {
  try {
    if (window.crypto?.randomUUID) return window.crypto.randomUUID();
  } catch { /* fall through to a manual identifier */ }
  const hex = () => Math.floor(Math.random() * 0x10000).toString(16).padStart(4, "0");
  return `${hex()}${hex()}-${hex()}-4${hex().slice(1)}-a${hex().slice(1)}-${hex()}${hex()}${hex()}`;
}

function setGenerating(active: boolean) {
  const button = $<HTMLButtonElement>("#stopGenerationButton");
  if (button) button.hidden = !active;
  // The form, the enter key and the suggestion chips share one guard, so a
  // second question cannot be started while one is running.
  const input = $<HTMLTextAreaElement>("#questionInput");
  if (input) input.disabled = Boolean(active);
  const submit = $<HTMLButtonElement>("#askForm button[type=submit]");
  if (submit) submit.disabled = Boolean(active);
  document.querySelectorAll<HTMLButtonElement>("[data-question]").forEach((chip) => {
    chip.disabled = Boolean(active);
  });
}

async function stopGeneration() {
  const generationId = state.activeGenerationId;
  if (!generationId) return;
  const capturing = state.activeFramePreview?.context.frame_status === "capturing";
  if (state.activeFramePreview) {
    const { message, context, controller } = state.activeFramePreview;
    controller?.abort();
    updateChatContext(message, {
      ...context,
      frame_status: context.frame_status === "capturing" ? "capture_cancelled" : "unconfirmed",
    });
    state.activeFramePreview = null;
  }
  state.activeGenerationId = null;
  setGenerating(false);
  state.chatToken += 1;  // the running answer must not be rendered any more
  // The pending answer leaves the panel at once, so the panel is usable again
  // without waiting for the server.
  const pending = $<HTMLDivElement>("#chatMessages").querySelector(".chat-message.pending");
  if (pending) pending.remove();
  if (capturing) {
    notify("已取消擷取畫面，問題尚未送出。");
    return;
  }
  try {
    await request(`/api/chat/generations/${generationId}/cancel`, { method: "POST" });
    // The stop ends what this panel shows and saves; the provider may still be
    // working, so the note says so instead of claiming the cost was avoided.
    notify("已停止生成，這次的內容不會保存。供應商可能仍在處理這次請求。");
  } catch (error: unknown) {
    notify((error as Error).message);
  }
}

function downloadExport(format: string) {
  if (!state.video) return;
  const link = document.createElement("a");
  const language = activeCaptionLanguageDefault();
  link.href = `/api/videos/${state.video.id}/captions?format=${encodeURIComponent(format)}&language=${language}`;
  link.download = `vidora-${language}.${format}`;
  document.body.append(link);
  link.click();
  link.remove();
}

const READING_KINDS = [
  "intro_original", "intro_zh", "summary_original", "summary_zh",
  "summary_full_original", "summary_full_zh", "transcript_original", "transcript_zh", "transcript_bilingual",
];
/* Only the model-written products carry Markdown; the transcript views keep
   their own line breaks so a cue never turns into a list item (G08). */
const MARKDOWN_READING_KINDS = new Set([
  "intro_original", "intro_zh", "summary_original", "summary_zh",
  "summary_full_original", "summary_full_zh",
]);

/** Only an absolute http(s) address becomes a link; anything else stays text. */
function safeLinkTarget(value: string | null | undefined) {
  const text = String(value ?? "").trim();
  return /^https?:\/\/[^\s]+$/i.test(text) ? text : null;
}

/* --- Ask AI answers ------------------------------------------------------- */

/* A moment in the answer text becomes a button that seeks the video. The
   pattern refuses a number that is part of a larger one, so "1.20" or a
   "12:34:56" inside a code block is never mistaken for a timestamp. */
const INLINE_TIMESTAMP = /(?<![\d:.])((?:\d{1,2}:)?\d{1,2}:\d{2})(?![\d:])/g;

/** Whether a moment is inside the video, so a button never seeks nowhere. */
function timestampWithinVideo(milliseconds: number) {
  const duration = Number(state.video?.duration_ms || 0);
  if (!duration) return true;
  return milliseconds >= 0 && milliseconds <= duration;
}

/** Turn "01:14" or "1:02:03" into the milliseconds it names. */
function parseTimestamp(text: string) {
  const parts = String(text ?? "").split(":").map((part) => Number(part));
  if (parts.some((part) => !Number.isInteger(part) || part < 0)) return null;
  if (parts.length === 2) return (parts[0] * 60 + parts[1]) * 1000;
  if (parts.length === 3) return (parts[0] * 3600 + parts[1] * 60 + parts[2]) * 1000;
  return null;
}

/** Add a seek button for a moment written in the text of an answer. */
function appendTimestampNode(parent: HTMLElement, text: string) {
  const milliseconds = parseTimestamp(text);
  if (milliseconds === null || !timestampWithinVideo(milliseconds)) {
    parent.append(document.createTextNode(text));
    return;
  }
  const button = document.createElement("button");
  button.type = "button";
  button.className = "inline-timestamp";
  button.textContent = text;
  button.title = `跳到 ${formatTime(milliseconds)}`;
  button.setAttribute("aria-label", `跳到影片的 ${text}`);
  button.addEventListener("click", () => seekTo(milliseconds));
  parent.append(button);
}

/** Write text into a node, turning the moments in it into seek buttons. */
function appendTextWithTimestamps(parent: HTMLElement, text: string) {
  const source = String(text ?? "");
  let index = 0;
  INLINE_TIMESTAMP.lastIndex = 0;
  let match = INLINE_TIMESTAMP.exec(source);
  while (match) {
    if (match.index > index) parent.append(document.createTextNode(source.slice(index, match.index)));
    appendTimestampNode(parent, match[1]);
    index = match.index + match[1].length;
    match = INLINE_TIMESTAMP.exec(source);
  }
  if (index < source.length) parent.append(document.createTextNode(source.slice(index)));
}

/** The HTML of an answer, for a rich text target.

 * The nodes are walked and written out by hand: the answer is never read back
 * as markup, so nothing the model wrote can become executable on the way to
 * the clipboard.
 */
function htmlOf(container: Element | null) {
  if (!container) return "";
  const escape = (text: string | null | undefined) => String(text ?? "")
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  const walk = (node: AppHtmlNode): string => {
    if (!node) return "";
    if (node.nodeType === 3) return escape(node.textContent);
    const tag = String(node.tagName || "").toLowerCase();
    if (!tag) return escape(node.textContent);
    if (tag === "button") {
      // A seek button becomes a plain piece of text: the moment it names is
      // still readable, but it does not act like a control in the target.
      return escape(node.textContent);
    }
    const inner = (node.children || []).map(walk).join("");
    if (tag === "br") return "<br>";
    if (tag === "hr") return "<hr>";
    if (tag === "a") {
      const href = safeLinkTarget(node.getAttribute("href"));
      return href ? `<a href="${escape(href)}">${inner}</a>` : inner;
    }
    return `<${tag}>${inner}</${tag}>`;
  };
  return ((container.children || []) as unknown as AppHtmlNode[]).map(walk).join("");
}

const INLINE_MARKDOWN = /(\*\*[^*\n]+\*\*|__[^_\n]+__|`[^`\n]+`|\*[^*\n]+\*|_[^_\n]+_|\[[^\]\n]+\]\([^)\s]+\))/g;

/** Render one line of inline Markdown as DOM nodes, never as markup. */
function appendInlineMarkdown(parent: HTMLElement, text: string | null | undefined, options: { timestamps?: boolean } = {}) {
  const timestamps = Boolean(options.timestamps);
  String(text ?? "").split(INLINE_MARKDOWN).forEach((piece) => {
    if (!piece) return;
    const link = /^\[([^\]\n]+)\]\(([^)\s]+)\)$/.exec(piece);
    const wrapped = /^(\*\*|__|`|\*|_)([\s\S]+)\1$/.exec(piece);
    if (link) {
      const target = safeLinkTarget(link[2]);
      if (!target) {
        // A javascript: or data: address must never become a clickable link.
        parent.append(document.createTextNode(piece));
        return;
      }
      const anchor = document.createElement("a");
      anchor.href = target;
      anchor.target = "_blank";
      anchor.rel = "noopener noreferrer";
      anchor.textContent = link[1];
      parent.append(anchor);
      return;
    }
    if (wrapped) {
      const marker = wrapped[1];
      const element = document.createElement(
        marker === "`" ? "code" : marker.startsWith("*") || marker.startsWith("_") ? "strong" : "span",
      );
      if (marker === "*" || marker === "_") {
        // Single markers are emphasis, not strong emphasis.
        const node = document.createElement("em");
        node.textContent = wrapped[2];
        parent.append(node);
        return;
      }
      // Code keeps its text as it is: a timestamp inside code is not a moment.
      element.textContent = wrapped[2];
      parent.append(element);
      return;
    }
    // A single newline inside a paragraph is a line break, not a new paragraph.
    String(piece).split("\n").forEach((line, position) => {
      if (position) parent.append(document.createElement("br"));
      if (!line) return;
      if (timestamps) appendTextWithTimestamps(parent, line);
      else parent.append(document.createTextNode(line));
    });
  });
}

function appendParagraph(parent: HTMLElement, lines: string[], options: { timestamps?: boolean } = {}) {
  const paragraph = document.createElement("p");
  appendInlineMarkdown(paragraph, lines.join("\n"), { timestamps: Boolean(options.timestamps) });
  parent.append(paragraph);
  return paragraph;
}

const LIST_ITEM = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/;
const HEADING = /^(#{1,6})\s+(.*)$/;
const RULE = /^\s*((?:-\s*){3,}|(?:\*\s*){3,}|(?:_\s*){3,})$/;
const FENCE = /^\s*```\s*([A-Za-z0-9_+-]*)\s*$/;

/** Build a controlled reading view. `markdown: false` keeps plain text lines. */
function renderReadingInto(parent: HTMLElement, text: string | null | undefined, markdown: boolean = true, options: { timestamps?: boolean } = {}) {
  const timestamps = Boolean(options.timestamps);
  const inline = (target: HTMLElement, value: string) => appendInlineMarkdown(target, value, { timestamps });
  const lines = String(text ?? "").replace(/\r\n?/g, "\n").split("\n");
  let index = 0;
  while (index < lines.length) {
    const line = lines[index];
    if (!line.trim()) {
      index += 1;
      continue;
    }
    const fence = markdown ? FENCE.exec(line) : null;
    if (fence) {
      const body: string[] = [];
      index += 1;
      while (index < lines.length && !/^\s*```\s*$/.test(lines[index])) {
        body.push(lines[index]);
        index += 1;
      }
      index += 1;  // the closing fence
      const pre = document.createElement("pre");
      const code = document.createElement("code");
      if (fence[1]) code.className = `language-${fence[1]}`;
      code.textContent = body.join("\n");
      pre.append(code);
      parent.append(pre);
      continue;
    }
    const heading = markdown ? HEADING.exec(line) : null;
    if (heading) {
      // The dialog already owns h2, so a level-1 title renders as h3 and below.
      const level = Math.min(6, heading[1].length + 2);
      const element = document.createElement(`h${level}`);
      inline(element, heading[2]);
      parent.append(element);
      index += 1;
      continue;
    }
    if (markdown && RULE.test(line)) {
      parent.append(document.createElement("hr"));
      index += 1;
      continue;
    }
    if (markdown && /^\s*>/.test(line)) {
      const body: string[] = [];
      while (index < lines.length && /^\s*>/.test(lines[index])) {
        body.push(lines[index].replace(/^\s*>\s?/, ""));
        index += 1;
      }
      const quote = document.createElement("blockquote");
      inline(quote, body.join("\n"));
      parent.append(quote);
      continue;
    }
    const item = markdown ? LIST_ITEM.exec(line) : null;
    if (item) {
      const ordered = item[2].endsWith(".") || item[2].endsWith(")");
      const list = document.createElement(ordered ? "ol" : "ul");
      while (index < lines.length) {
        const next = LIST_ITEM.exec(lines[index]);
        if (!next || (next[2].endsWith(".") || next[2].endsWith(")")) !== ordered) break;
        const entry = document.createElement("li");
        entry.style.setProperty("--list-indent", String(Math.min(3, Math.floor(next[1].length / 2))));
        inline(entry, next[3]);
        list.append(entry);
        index += 1;
      }
      parent.append(list);
      continue;
    }
    const paragraph: string[] = [];
    while (index < lines.length && lines[index].trim()) {
      const candidate = lines[index];
      if (markdown && (HEADING.test(candidate) || RULE.test(candidate) || FENCE.test(candidate)
        || /^\s*>/.test(candidate) || LIST_ITEM.test(candidate))) break;
      paragraph.push(candidate);
      index += 1;
    }
    if (!paragraph.length) {
      paragraph.push(lines[index]);
      index += 1;
    }
    appendParagraph(parent, paragraph, { timestamps });
  }
}

function renderReadingBody(parent: HTMLElement, text: string | null | undefined, kind: string = state.activeReadingKind) {
  parent.replaceChildren();
  if (!String(text ?? "").trim()) {
    parent.textContent = "目前沒有可顯示的內容。請先匯入字幕，或使用「生成摘要」。";
    return;
  }
  renderReadingInto(parent, text, MARKDOWN_READING_KINDS.has(kind));
}

type ReadingAudioModule = typeof import("./reading-audio.js");
let readingAudioModule: ReadingAudioModule | undefined;
type SavedReadingModule = typeof import("./reading-saved-audio.js");
let readingSavedModule: SavedReadingModule | undefined;
let readingSavedSession: ReturnType<SavedReadingModule["createSavedSpeechSession"]> | undefined;
let readingSavedEnabled = false;
let readingSavedState: import("./reading-saved-audio.js").SavedSpeechState = { busy: false, error: "" };
let readingCloudAudio: ReturnType<ReadingAudioModule["createReadingAudio"]> | undefined;
let readingCloudStatus: import("./reading-audio.js").CloudReadingStatus = { state: "idle", message: "" };
let readingRequest = 0;
let readingVoiceChoices = false;
let readingVoiceRequest: AbortController | undefined;
let readingVoiceSettingsRequest: AbortController | undefined;
let readingElevenLabsVoice = "";

function readingSelectOption(label: string, value: string): HTMLOptionElement {
  const option = document.createElement("option");
  option.textContent = label;
  option.value = value;
  return option;
}

function readingVoiceNotice(message: string): void {
  const notice = $("#readingCloudVoiceNotice");
  notice.textContent = message;
  notice.hidden = !message;
}

function resetReadingCloudVoices(): void {
  readingVoiceRequest?.abort();
  readingVoiceRequest = undefined;
  $("#readingCloudVoiceField").hidden = true;
  $("#readingCloudVoice").replaceChildren(readingSelectOption("預設音色", ""));
  readingVoiceNotice("");
}

async function changeReadingCloudProvider(): Promise<void> {
  resetReadingCloudVoices();
  renderReadingCloud();
  const provider = $<HTMLSelectElement>("#readingCloudProvider").value;
  const videoId = state.video?.id;
  const module = readingAudioModule;
  if (!readingVoiceChoices || !videoId || !module?.isCloudReadingVoice(provider)) return;
  $("#readingCloudVoiceField").hidden = false;
  readingVoiceNotice("載入音色…");
  const controller = readingVoiceRequest = new AbortController();
  renderReadingCloud();
  try {
    const { voices, notice, defaultVoiceId } = await module.loadReadingVoices(videoId, provider, controller.signal);
    if (controller.signal.aborted) return;
    const select = $<HTMLSelectElement>("#readingCloudVoice");
    select.append(...voices.map(({ id, name }) => readingSelectOption(name, id)));
    if (provider === "elevenlabs") {
      select.options[0].text = module.elevenLabsDefaultLabel(voices, defaultVoiceId);
      readingElevenLabsVoice = module.availableReadingVoice(voices, readingElevenLabsVoice);
      select.value = readingElevenLabsVoice;
    }
    readingVoiceNotice(notice);
  } catch {
    if (controller.signal.aborted) return;
    readingVoiceNotice(provider === "elevenlabs" ? module.ELEVENLABS_VOICE_LOAD_ERROR : module.READING_VOICE_LOAD_ERROR);
  } finally {
    if (readingVoiceRequest === controller) {
      readingVoiceRequest = undefined;
      renderReadingCloud();
    }
  }
}

function renderReadingSavedSpeech(): void {
  const panel = $("#readingSavedSpeech");
  panel.hidden = !readingSavedEnabled;
  if (!readingSavedEnabled || !readingSavedModule) return;
  const presentation = readingSavedModule.savedSpeechPresentation(readingSavedState);
  $("#readingSavedSpeechStatus").textContent = presentation.message;
  $("#readingSavedSpeechActions").replaceChildren(...presentation.actions.map((action) => {
    const button = document.createElement("button");
    button.type = "button";
    button.className = action.kind === "play" || action.kind === "start" ? "small-primary" : "outline-button";
    button.disabled = readingSavedState.busy || (readingVoiceRequest !== undefined && action.kind !== "play");
    button.textContent = action.label;
    button.addEventListener("click", () => { void readingSavedSession?.dispatch(action); });
    return button;
  }));
}

function syncReadingSavedSpeech(): void {
  const item = state.readingDocuments.find((documentItem) => documentItem.kind === state.activeReadingKind);
  const provider = $<HTMLSelectElement>("#readingCloudProvider").value;
  readingSavedSession?.setTarget(readingSavedEnabled && state.video && item ? {
    videoId: state.video.id, kind: item.kind, revision: item.speech_revision || "",
    provider: readingAudioModule?.isCloudReadingVoice(provider) ? provider : undefined,
    voice: readingVoiceChoices ? $<HTMLSelectElement>("#readingCloudVoice").value : undefined,
  } : undefined);
  renderReadingSavedSpeech();
}

function renderReadingCloud(): void {
  if (!readingAudioModule) return;
  const provider = $<HTMLSelectElement>("#readingCloudProvider");
  const status = $<HTMLParagraphElement>("#readingCloudStatus");
  const notice = $<HTMLParagraphElement>("#readingCloudNotice");
  const toggle = $<HTMLButtonElement>("#readingCloudToggle");
  const activity = readingCloudStatus.state;
  const active = readingAudioModule.readingAudioActive(activity);
  const documentItem = state.readingDocuments.find((item) => item.kind === state.activeReadingKind);
  provider.disabled = active;
  const voice = $<HTMLSelectElement>("#readingCloudVoice");
  voice.disabled = active || readingVoiceRequest !== undefined;
  const loadingVoices = provider.value === "elevenlabs" && readingVoiceRequest !== undefined && !active;
  toggle.disabled = !provider.value || !documentItem?.speech_revision || loadingVoices || readingAudioModule.readingAudioBusy(activity);
  toggle.textContent = readingAudioModule.readingAudioLabel(activity);
  toggle.hidden = readingSavedEnabled && !active;
  $<HTMLButtonElement>("#readingCloudStop").disabled = !active;
  const providerField = provider.closest("label");
  if (providerField) providerField.hidden = provider.options.length <= 1;
  if (readingSavedEnabled && active && !readingAudioModule.readingAudioBusy(activity)) toggle.disabled = false;
  const label = provider.selectedOptions.item(0)?.textContent;
  notice.hidden = !provider.value;
  notice.textContent = provider.value ? (readingSavedEnabled ? `生成時才會將此文件送至 ${label}。` : `朗讀時會將此文件逐段送至 ${label}。語音由 AI 生成。`) : "";
  const message = readingCloudStatus.message || (documentItem?.speech_revision ? "" : "目前文件沒有可朗讀的文字。");
  status.textContent = message;
  status.hidden = !message;
  syncReadingSavedSpeech();
}

function toggleReadingCloud(): void {
  const provider = $<HTMLSelectElement>("#readingCloudProvider").value;
  const documentItem = state.readingDocuments.find((item) => item.kind === state.activeReadingKind);
  if (!readingCloudAudio) return;
  switch (readingCloudStatus.state) {
    case "loading":
    case "waiting": return;
    case "speaking": readingCloudAudio.pause(); return;
    case "paused":
    case "retry":
    case "ready": readingCloudAudio.resume(); return;
    default:
      if (readingSavedEnabled || !readingAudioModule?.isCloudReadingVoice(provider) || !state.video || !documentItem?.speech_revision) return;
      $<HTMLVideoElement>("#videoPlayer").pause();
      readingCloudAudio.start({
        videoId: state.video.id, kind: documentItem.kind, provider, revision: documentItem.speech_revision,
        voice: readingVoiceChoices ? $<HTMLSelectElement>("#readingCloudVoice").value : undefined,
      });
  }
}

async function openReadingVoiceSettings(opener: HTMLButtonElement): Promise<void> {
  if (!state.session.authenticated) return;
  readingVoiceSettingsRequest?.abort();
  const controller = readingVoiceSettingsRequest = new AbortController();
  const dialog = $<HTMLDialogElement>("#readingVoiceSettingsDialog");
  const content = $<HTMLDivElement>("#readingVoiceSettingsContent");
  content.textContent = "載入中…";
  openDialog(dialog, opener);
  try {
    const module = await import("./reading-voice-settings.js");
    if (!controller.signal.aborted && dialog.open) module.mountReadingVoiceSettings(content, controller.signal);
  } catch {
    if (!controller.signal.aborted && dialog.open) content.textContent = "無法載入朗讀語音設定，請重新開啟。";
  }
}

async function openReading() {
  if (!state.video) return;
  const videoId = state.video.id;
  const token = ++readingRequest;
  const current = () => readingRequest === token && state.video?.id === videoId && $<HTMLDialogElement>("#readingDialog").open;
  readingCloudAudio?.stop();
  readingSavedEnabled = false;
  readingSavedSession?.setTarget(undefined);
  readingVoiceChoices = false;
  resetReadingCloudVoices();
  $("#readingCloud").hidden = true;
  $("#readingTabs").replaceChildren();
  $<HTMLHeadingElement>("#readingTitle").textContent = `${videoTitleText()}｜摘要與逐字稿`;
  $("#readingContent").textContent = "載入中…";
  if (!$<HTMLDialogElement>("#readingDialog").open) {
    const selector = document.querySelector<HTMLSelectElement>("#readingReviewRounds");
    if (selector) selector.value = String(reviewOptions("#jobReviewRounds").review_rounds ?? 2);
  }
  openDialogById("#readingDialog", $<HTMLButtonElement>("#readingButton"));
  try {
    const result = await request<AppReadingResponse>(`/api/videos/${videoId}/reading`);
    if (!current()) return;
    state.readingDocuments = result.documents || [];
    state.readingStatus = {
      revision: result.revision ?? 0,
      needs_update: Boolean(result.needs_update),
      stale_kinds: result.stale_kinds || [],
      invalid_format_kinds: result.invalid_format_kinds || [],
    };
    renderReading();
    if (result.speech_providers?.length || result.saved_speech) {
      try {
        const module = readingAudioModule ?? await import("./reading-audio.js");
        if (!current()) return;
        if (!readingAudioModule) {
          window.addEventListener(module.READING_VOICE_SETTINGS_CHANGED, () => {
            if ($<HTMLDialogElement>("#readingDialog").open) {
              if ($<HTMLSelectElement>("#readingCloudProvider").value === "elevenlabs") void changeReadingCloudProvider();
              void readingSavedSession?.refresh();
            }
          });
        }
        readingAudioModule = module;
        readingVoiceChoices = result.speech_voice_choices === true;
        const providers = (result.speech_providers ?? []).filter(module.isCloudReadingVoice);
        const select = $<HTMLSelectElement>("#readingCloudProvider");
        select.replaceChildren(readingSelectOption("選擇語音服務", ""), ...providers.map(
          (provider) => readingSelectOption(module.CLOUD_READING_VOICES[provider], provider),
        ));
        readingCloudAudio ??= module.createReadingAudio((status) => {
          readingCloudStatus = status;
          renderReadingCloud();
          if (status.state === "error" || status.state === "retry") void readingSavedSession?.refresh();
        });
        if (result.saved_speech) {
          readingSavedModule ??= await import("./reading-saved-audio.js");
          if (!current()) return;
          readingSavedEnabled = true;
          readingSavedSession ??= readingSavedModule.createSavedSpeechSession((status) => {
            readingSavedState = status;
            renderReadingSavedSpeech();
          }, (target, id) => {
            $<HTMLVideoElement>("#videoPlayer").pause();
            readingCloudAudio?.start(target, 1, id);
          });
        }
        $("#readingCloud").hidden = false;
        renderReadingCloud();
      } catch {
        if (current()) notify("無法載入語音播放器，請重新整理後再試。");
      }
    }
  } catch (error: unknown) {
    if (current()) $("#readingContent").textContent = (error as Error).message;
  }
}

function renderReadingStatus() {
  const note = $<HTMLParagraphElement>("#readingStatus");
  if (!note) return;
  const status = state.readingStatus || {};
  const invalidKinds = status.invalid_format_kinds?.length
    ? status.invalid_format_kinds
    : (state.readingDocuments || []).filter((item: AppReadingDocument) => item.format_error).map((item: AppReadingDocument) => item.kind);
  if (!status.needs_update && !invalidKinds.length) {
    note.hidden = true;
    note.textContent = "";
    return;
  }
  const names = (status.stale_kinds || [])
    .map((kind: string) => state.readingDocuments.find((item: AppReadingDocument) => item.kind === kind)?.title || kind);
  const invalidNames = invalidKinds
    .map((kind: string) => state.readingDocuments.find((item: AppReadingDocument) => item.kind === kind)?.title || kind);
  const messages: string[] = [];
  if (status.needs_update) {
    messages.push(`目前字幕修訂 r${status.revision}，以下內容是在較舊字幕上產生的，建議重新生成：${names.join("、")}`);
  }
  if (invalidNames.length) {
    messages.push(`以下完整總結格式不正確，已從閱讀與匯出中排除；請重新生成：${invalidNames.join("、")}`);
  }
  note.hidden = false;
  note.textContent = messages.join(" ");
}

function renderReading(overrideBody: string | null = null) {
  const nav = $("#readingTabs");
  nav.replaceChildren();
  const documents = new Map<string, AppReadingDocument>(state.readingDocuments.map((item: AppReadingDocument) => [item.kind, item] as [string, AppReadingDocument]));
  if (!documents.get(state.activeReadingKind)?.available) {
    state.activeReadingKind = READING_KINDS.find((kind) => documents.get(kind)?.available) || "";
  }
  READING_KINDS.forEach((kind) => {
    const documentItem = documents.get(kind);
    if (!documentItem) return;
    const tab = document.createElement("button");
    tab.type = "button";
    tab.className = `reading-tab${state.activeReadingKind === kind ? " active" : ""}`;
    tab.textContent = documentItem.title;
    tab.setAttribute("role", "tab");
    tab.setAttribute("aria-selected", String(state.activeReadingKind === kind));
    tab.disabled = !documentItem.available;
    tab.addEventListener("click", () => {
      if (state.activeReadingKind !== kind) readingCloudAudio?.stop();
      state.activeReadingKind = kind;
      renderReading();
    });
    nav.append(tab);
  });
  const active = documents.get(state.activeReadingKind);
  const body = overrideBody ?? active?.body ?? "";
  // The rendered view is layout; the copy must round-trip the original text.
  state.activeReadingBody = body;
  renderReadingBody($("#readingContent"), body, state.activeReadingKind);
  $<HTMLButtonElement>("#copyReadingButton").disabled = !active?.available && !overrideBody;
  $<HTMLButtonElement>("#readingGenerateButton").disabled = !activeSegments().length || !state.config.ai_available;
  $<HTMLButtonElement>("#readingGenerateButton").title = state.config.ai_available ? "依字幕生成六種簡介與摘要" : AI_KEY_HINT;
  renderReadingStatus();
  if (!$("#readingCloud").hidden) renderReadingCloud();
}

async function generateReading() {
  if (!state.video) return;
  if (!activeSegments().length) return notify("請先匯入或轉錄字幕");
  if (!state.config.ai_available) return notify(AI_KEY_HINT);
  try {
    await startVideoJob("summarize", reviewOptions("#readingReviewRounds"));
    notify("已在背景生成簡介與摘要；完成後「閱讀」會顯示最新內容");
  } catch (error: unknown) { notify((error as Error).message); }
}

function askFrameReady(player: HTMLVideoElement) {
  return !player.hidden && !player.error && !player.seeking &&
    player.videoWidth > 0 && player.videoHeight > 0 && player.readyState >= 2;
}

function waitForAskFrame(signal: AbortSignal) {
  const player = $<HTMLVideoElement>("#videoPlayer");
  const preload = player.preload;
  return new Promise<void>((resolve, reject) => {
    let settled = false;
    const events = ["loadeddata", "canplay", "seeked", "resize"];
    const finish = (error?: Error) => {
      if (settled) return;
      settled = true;
      clearTimeout(timeout);
      events.forEach((event) => player.removeEventListener(event, check));
      player.removeEventListener("error", fail);
      signal.removeEventListener("abort", cancel);
      if (player.preload === "auto") player.preload = preload;
      if (error) reject(error); else resolve();
    };
    const fail = () => finish(new Error("影片畫面無法載入"));
    const cancel = () => finish(new Error("已取消擷取畫面"));
    const check = () => {
      if (signal.aborted) cancel();
      else if (player.hidden || player.error) fail();
      else if (askFrameReady(player)) finish();
    };
    const timeout = setTimeout(() => finish(new Error("等待影片畫面逾時")), 5000);
    events.forEach((event) => player.addEventListener(event, check));
    player.addEventListener("error", fail);
    signal.addEventListener("abort", cancel, { once: true });
    check();
    // A metadata-only preload may never decode the first frame until asked.
    if (!settled) player.preload = "auto";
  });
}

/** Automatic captures are request-local; only an explicit capture pins time. */
function captureFrame({ pin = true } = {}) {
  const player = $<HTMLVideoElement>("#videoPlayer");
  if (!askFrameReady(player)) {
    throw new Error("影片畫面尚未載入");
  }
  const canvas = pin ? $<HTMLCanvasElement>("#askFramePreview") : document.createElement("canvas");
  const scale = Math.min(1, 640 / player.videoWidth);
  canvas.width = Math.max(1, Math.round(player.videoWidth * scale));
  canvas.height = Math.max(1, Math.round(player.videoHeight * scale));
  const timeMs = Math.max(0, Math.floor((player.currentTime || 0) * 1000));
  canvas.getContext("2d")!.drawImage(player, 0, 0, canvas.width, canvas.height);
  const dataUrl = canvas.toDataURL("image/jpeg", 0.7);
  if (!/^data:image\/jpeg;base64,[A-Za-z0-9+/]+={0,2}$/.test(dataUrl)) throw new Error("無法擷取影片畫面");
  const snapshot = { videoId: state.video?.id || "", timeMs, dataUrl };
  if (!pin) return snapshot;
  state.askSnapshot = snapshot;
  // The moment the frame came from is fixed on its own. Removing the picture
  // later does not move the time, so the question still refers to what the
  // viewer was looking at.
  state.askFixedTimeMs = timeMs;
  state.askFixedTimeVideoId = state.video?.id || "";
  $<HTMLDivElement>("#askFrameAttachment").hidden = false;
  $<HTMLInputElement>("#includeFrameInput").checked = true;
  updateAskTimeBadge();
  return snapshot;
}

/** Drop the picture, preserving its fixed time until explicitly released. */
function clearAskSnapshot() {
  state.askSnapshot = null;
  $<HTMLDivElement>("#askFrameAttachment").hidden = true;
  $<HTMLInputElement>("#includeFrameInput").checked = false;
  updateAskTimeBadge();
}

/** The snapshot that belongs to the video on screen, if there is one. */
function currentAskSnapshot() {
  const snapshot = state.askSnapshot;
  return snapshot && snapshot.videoId === state.video?.id ? snapshot : null;
}

/** The moment the question refers to, fixed or taken from the playhead. */
function askFixedTime() {
  const videoId = state.askFixedTimeVideoId;
  if (!videoId || videoId !== state.video?.id) return null;
  const timeMs = Number(state.askFixedTimeMs);
  return Number.isFinite(timeMs) && timeMs >= 0 ? timeMs : null;
}

/** Let the context follow the playhead again. */
function clearAskFixedTime() {
  state.askFixedTimeMs = null;
  state.askFixedTimeVideoId = "";
  state.askSnapshot = null;
  $<HTMLDivElement>("#askFrameAttachment").hidden = true;
  updateAskTimeBadge();
}

function askSnapshotTimeMs() {
  const fixed = askFixedTime();
  if (fixed !== null) return fixed;
  return Math.max(0, Math.floor(($<HTMLVideoElement>("#videoPlayer").currentTime || 0) * 1000));
}

function updateAskTimeBadge() {
  const fixed = askFixedTime();
  const timeMs = fixed !== null ? fixed : ($<HTMLVideoElement>("#videoPlayer").currentTime || 0) * 1000;
  const badge = $<HTMLButtonElement>("#askTimeBadge");
  const text = fixed !== null ? `固定 ${formatTime(timeMs)}` : formatTime(timeMs);
  const title = fixed !== null
    ? "點一下回到固定的時間"
    : "跟著目前播放時間；擷取畫面後會固定在該時間";
  // Called on every timeupdate; only rewrite the badge when it actually changed.
  if (badge.textContent !== text) badge.textContent = text;
  if (badge.title !== title) badge.title = title;
  const disabled = fixed === null;
  if (badge.disabled !== disabled) badge.disabled = disabled;
  const reset = $<HTMLButtonElement>("#askResetTimeButton");
  if (reset && reset.hidden !== disabled) reset.hidden = disabled;
}

async function updateVideo(values: AppVideoUpdate, successMessage = "已儲存", { inlineError = false } = {}) {
  const videoId = state.video?.id;
  if (!videoId) return;
  try {
    const result = await request<AppVideoResponse>(`/api/videos/${videoId}`, {
      method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(values),
    });
    if (state.video?.id === videoId) {
      state.video = { ...state.video, ...result.video };
      renderVideoNav();
    }
    if (successMessage) notify(successMessage);
    return result.video;
  } catch (error: unknown) {
    if (!inlineError) notify((error as Error).message);
    throw error;
  }
}

const LEXICON_SOURCE_LIMIT = 120;
const LIBRARY_SELECTION_KEY = "vidora:library-selection";

function readLibrarySelection() {
  try {
    const raw = window.localStorage.getItem(LIBRARY_SELECTION_KEY);
    const parsed = raw ? JSON.parse(raw) : null;
    if (!parsed || typeof parsed !== "object") return null;
    return {
      folderId: typeof parsed.folderId === "string" ? parsed.folderId : "",
      archived: Boolean(parsed.archived),
    };
  } catch {
    return null;
  }
}

function saveLibrarySelection() {
  try {
    window.localStorage.setItem(LIBRARY_SELECTION_KEY, JSON.stringify({
      folderId: state.currentFolderId || "",
      archived: Boolean(state.archived),
    }));
  } catch { /* private mode must not break the library */ }
}

async function restoreLibrarySelection() {
  const saved = readLibrarySelection();
  if (!saved) return false;
  state.archived = saved.archived;
  state.currentFolderId = saved.folderId || null;
  try {
    await refreshVideos(null);
    return true;
  } catch {
    return false;
  }
}

const REVISION_KIND_LABELS: Record<string, string> = {
  legacy: "升級前字幕", archived: "被取代的字幕",
  manual_batch: "批次校正前", replace: "重新匯入前", retranslate: "重新翻譯前",
  edit: "手動修改前", "source-switch": "更換來源前",
  transcription_correction: "轉錄校正前", ai_correct: "AI 校正前", tidy: "字幕整理前（逐字稿）",
  migration: "遷移時保留",
};

/** The reason is more specific than the kind, so it wins when both exist. */
function revisionLabel(revision: AppSubtitleRevision) {
  return REVISION_KIND_LABELS[revision?.reason]
    || REVISION_KIND_LABELS[revision?.kind]
    || revision?.kind || revision?.revision || "字幕版本";
}

function batchOperations() {
  const operations: AppBatchOperation[] = [];
  const find = $<HTMLInputElement>("#batchFind").value;
  const field = $<HTMLSelectElement>("#batchField").value || "both";
  if (find || $<HTMLInputElement>("#batchRegex").checked) {
    operations.push({
      type: "replace",
      find,
      replace: $<HTMLInputElement>("#batchReplace").value,
      field,
      case_sensitive: $<HTMLInputElement>("#batchCaseSensitive").checked,
      regex: $<HTMLInputElement>("#batchRegex").checked,
    });
    const limit = Number($<HTMLInputElement>("#batchLimit").value || 0);
    if (limit > 0) operations[0].limit = limit;
  }
  if ($<HTMLInputElement>("#batchStripLineBreaks").checked) {
    // Some subtitle files keep the literal two-character "\N" instead of a line
    // break; removing it is a plain literal replacement, never a regex.
    operations.push({
      type: "replace", find: "\\N", replace: "", field, case_sensitive: true,
    });
  }
  return operations;
}

function batchStatus(message: string) {
  $<HTMLParagraphElement>("#batchEditStatus").textContent = message;
}

function renderBatchPreview(result: AppSubtitleBatchPreview | null | undefined, title: string) {
  const list = $<HTMLDivElement>("#batchPreviewList");
  list.replaceChildren();
  const heading = document.createElement("p");
  heading.className = "batch-preview-heading";
  heading.textContent = title;
  list.append(heading);
  (result?.segments || []).slice(0, 20).forEach((segment: AppSegment) => {
    const row = document.createElement("div");
    row.className = "batch-preview-row";
    const time = document.createElement("span");
    time.className = "batch-preview-time";
    time.textContent = formatTime(segment.start_ms);
    const text = document.createElement("span");
    text.className = "batch-preview-text";
    const preview = [segment.source_text, segment.translated_text].filter(Boolean).join(" / ") || "（空白字幕）";
    text.textContent = preview;
    row.append(time, text);
    list.append(row);
  });
  if (!(result?.segments || []).length) {
    const empty = document.createElement("p");
    empty.className = "job-center-empty";
    empty.textContent = "這個版本沒有字幕內容。";
    list.append(empty);
  }
}

function openSubtitleEditor(opener = $<HTMLButtonElement>("#subtitleEditorButton")) {
  if (!state.video) return notify("請先開啟影片");
  state.editingSegmentId = null;
  state.editingTranslationCueId = null;
  state.splittingTranslationCueId = null;
  $<HTMLInputElement>("#transcriptSearch").value = "";
  renderTranscript();
  openDialogById("#subtitleEditorDialog", opener);
}

function openBatchEdit(opener = $<HTMLButtonElement>("#batchEditButton")) {
  if (!state.video) return notify("請先開啟影片");
  $<HTMLDivElement>("#batchPreviewList").replaceChildren();
  batchStatus(`目前字幕修訂 r${state.video.current_subtitle_revision ?? 0}；套用後會保留舊版本。`);
  openDialogById("#batchEditDialog", opener);
  $<HTMLInputElement>("#batchFind").focus();
}

function batchRequired() {
  if (batchOperations().length) return true;
  batchStatus("請先輸入要搜尋的文字，或勾選「移除字面 \\N」。");
  return false;
}

async function previewBatchEdit() {
  if (!state.video) return;
  if (!batchRequired()) return;
  try {
    const result = await request<AppSubtitleBatchPreview>(`/api/videos/${state.video!.id}/subtitles/preview`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        operations: batchOperations(),
        base_revision: state.video.current_subtitle_revision ?? 0,
      }),
    });
    renderBatchPreview(result, result.summary || "沒有需要變更的內容。");
    batchStatus(result.conflict
      ? `字幕已被其他分頁更新（目前 r${result.revision}），套用前請重新載入。`
      : `預覽完成：${result.summary || "沒有需要變更的內容。"}`);
  } catch (error: unknown) {
    batchStatus((error as Error).message);
  }
}

async function applyBatchEdit() {
  if (!state.video) return;
  if (!batchRequired()) return;
  const videoId = state.video.id;
  try {
    const result = await request<AppSubtitleBatchResult>(`/api/videos/${videoId}/subtitles`, {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        operations: batchOperations(),
        base_revision: state.video.current_subtitle_revision ?? 0,
      }),
    });
    if (state.video?.id !== videoId) return;
    if (!result.applied) {
      batchStatus("沒有需要變更的內容。");
      return;
    }
    replaceSubtitleTracks(state.video, result.segments, result.translation_cues, result.revision, result.caption_timeline);
    renderTranscript();
    renderCurrentCaption();
    renderBatchPreview(result, `已套用：${result.summary}`);
    batchStatus(`已建立修訂 r${result.revision}，舊版本仍保留在「版本」清單。`);
    notify(`批次校正完成：${result.summary}`);
  } catch (error: unknown) {
    batchStatus((error as Error).message);
  }
}

/** One cue edit (merge or delete) as its own subtitle revision. */
async function applyCueOperations(operations: AppCueOperation[], description: string, targetVideoId: string | null = null) {
  if (!state.video) return null;
  const videoId = targetVideoId || state.video.id;
  if (state.video.id !== videoId) return null;
  try {
    const result = await request<AppSubtitleBatchResult>(`/api/videos/${videoId}/subtitles`, {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        operations, base_revision: state.video.current_subtitle_revision ?? 0,
      }),
    });
    if (!result.applied) {
      notify("沒有需要變更的內容");
      return result;
    }
    // A slow response must not overwrite the video the user opened meanwhile.
    if (state.video?.id !== videoId) return result;
    replaceSubtitleTracks(state.video, result.segments, result.translation_cues, result.revision, result.caption_timeline);
    // The edited cue can be gone after a merge or a delete.
    state.editingSegmentId = null;
    renderTranscript();
    renderCurrentCaption();
    notify(`${description}：${result.summary}（修訂 r${result.revision}，可從「版本」對照）`);
    return result;
  } catch (error: unknown) {
    notify((error as Error).message);
    return null;
  }
}

const AUTO_SPLIT_MARKER_PREFIX = "vidora:auto-split:";
const AUTO_SPLIT_MAX_MS = 7000;
const AUTO_SPLIT_MAX_WIDTH = 68;
const autoSplitInFlight = new Set();

function autoSplitHandled(videoId: string) {
  try {
    return window.localStorage.getItem(AUTO_SPLIT_MARKER_PREFIX + videoId) === "1";
  } catch {
    return false;
  }
}

function markAutoSplitHandled(videoId: string) {
  try {
    window.localStorage.setItem(AUTO_SPLIT_MARKER_PREFIX + videoId, "1");
  } catch { /* private mode must not break subtitle rendering */ }
}

function clearAutoSplitHandled(videoId: string) {
  try {
    window.localStorage.removeItem(AUTO_SPLIT_MARKER_PREFIX + videoId);
  } catch { /* private mode must not break subtitle import */ }
}

/** Approximate visible width so a CJK cue is not mistaken for a short one. */
function subtitleVisibleWidth(text: string) {
  let total = 0;
  for (const char of String(text ?? "")) {
    if (/\s/u.test(char)) continue;
    total += /[\u2e80-\u9fff\uf900-\ufaff\ufe30-\ufe4f\uff00-\uffef]|[\u{20000}-\u{3fffd}]/u.test(char) ? 2 : 1;
  }
  return total;
}

function hasSentenceBreak(text: string) {
  const value = String(text ?? "").trim();
  return /[。！？!?…；;](?=\s*\S)/u.test(value)
    || /[.!?](?=\s+["“'「『（(]?[A-Z0-9])/u.test(value)
    || /\n\s*\S/u.test(value);
}

function hasLongSubtitleCue(segments: AppSegment[] | null | undefined) {
  return (segments || []).some((segment: AppSegment) => {
    const duration = Number(segment.end_ms) - Number(segment.start_ms);
    return (Number.isFinite(duration) && duration > AUTO_SPLIT_MAX_MS)
      || subtitleVisibleWidth(segment.source_text) > AUTO_SPLIT_MAX_WIDTH
      || subtitleVisibleWidth(segment.translated_text) > AUTO_SPLIT_MAX_WIDTH
      || hasSentenceBreak(segment.source_text)
      || hasSentenceBreak(segment.translated_text);
  });
}

function subtitleJobActive() {
  return Boolean(state.currentJob && ["queued", "running"].includes(state.currentJob.status));
}

/** Split paragraph-length cues into sentence-sized ones as one revision. */
async function splitLongCues() {
  if (!state.video) return notify("請先開啟影片");
  const videoId = state.video.id;
  const revision = state.video.current_subtitle_revision ?? 0;
  const operations = [{ type: "split_long" }];
  try {
    const preview = await request<AppSubtitleBatchPreview>(`/api/videos/${videoId}/subtitles/preview`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        operations,
        base_revision: revision,
      }),
    });
    if (state.video?.id !== videoId) return;
    if (preview.conflict) {
      notify(`字幕已被其他分頁更新（目前 r${preview.revision}），請重新載入後再試`);
      return;
    }
    const change = (preview.changes || []).find((item: AppSubtitleBatchChange) => item.type === "split_long");
    if (!change || !change.pieces) {
      markAutoSplitHandled(videoId);
      notify("目前字幕都已是短句");
      return;
    }
    const message = `要把 ${change.before} 段字幕切成 ${change.after} 段短句嗎？\n`
      + "會保留舊版本，可從「版本」對照或回復。";
    if (!await confirmWorkspaceAction("切成短句？", message, "切成短句")) return;
    if (state.video?.id !== videoId || (state.video.current_subtitle_revision ?? 0) !== revision) return;
    const result = await applyCueOperations(operations, "已切成短句", videoId);
    if (result?.applied) markAutoSplitHandled(videoId);
  } catch (error: unknown) {
    notify((error as Error).message);
  }
}

/**
 * Existing videos may still carry paragraph-sized cues.  Split them on first
 * open, without repeating after the user merges cues deliberately.
 */
async function autoSplitExistingSubtitles(videoId: string) {
  if (!videoId || autoSplitHandled(videoId) || autoSplitInFlight.has(videoId)) return;
  if (state.video?.id !== videoId || !hasLongSubtitleCue(state.video.segments)) return;
  if (repairedCaptionTimeline(state.video)) return;
  if (subtitleJobActive()) return;
  autoSplitInFlight.add(videoId);
  const operations = [{ type: "split_long" }];
  try {
    const preview = await request<AppSubtitleBatchPreview>(`/api/videos/${videoId}/subtitles/preview`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        operations,
        base_revision: state.video!.current_subtitle_revision ?? 0,
      }),
    });
    if (state.video?.id !== videoId) return;
    if (preview.conflict) return;
    const change = (preview.changes || []).find((item: AppSubtitleBatchChange) => item.type === "split_long");
    if (!change || !change.pieces) {
      markAutoSplitHandled(videoId);
      return;
    }
    if (subtitleJobActive()) return;
    const result = await applyCueOperations(operations, "已自動切成短句", videoId);
    if (result?.applied) markAutoSplitHandled(videoId);
  } catch {
    // A background convenience must never prevent a video from opening.
  } finally {
    autoSplitInFlight.delete(videoId);
  }
}

async function openRevisions(opener = $<HTMLButtonElement>("#subtitleRevisionButton")) {
  if (!state.video) return notify("請先開啟影片");
  $<HTMLDivElement>("#revisionList").replaceChildren();
  $<HTMLParagraphElement>("#revisionCurrent").textContent = `目前修訂 r${state.video.current_subtitle_revision ?? 0}`;
  openDialogById("#revisionDialog", opener);
  try {
    const payload = await request<AppSubtitleRevisionList>(`/api/videos/${state.video!.id}/subtitle-revisions`);
    state.subtitleRevisions = payload.revisions || [];
    $<HTMLParagraphElement>("#revisionCurrent").textContent = `目前修訂 r${payload.current_revision ?? 0}，共保留 ${state.subtitleRevisions.length} 個版本`;
    renderRevisions();
  } catch (error: unknown) {
    $<HTMLParagraphElement>("#revisionCurrent").textContent = (error as Error).message;
  }
}

function renderRevisions() {
  const list = $<HTMLDivElement>("#revisionList");
  list.replaceChildren();
  if (!state.subtitleRevisions.length) {
    const empty = document.createElement("p");
    empty.className = "job-center-empty";
    empty.textContent = "還沒有保留的字幕版本。";
    list.append(empty);
    return;
  }
  state.subtitleRevisions.forEach((revision: AppSubtitleRevision) => {
    const row = document.createElement("article");
    row.className = "job-row";
    row.setAttribute("role", "listitem");
    const head = document.createElement("div");
    head.className = "job-row-head";
    const title = document.createElement("span");
    title.className = "job-row-title";
    title.textContent = `r${revision.revision} · ${revisionLabel(revision)}`;
    const meta = document.createElement("span");
    meta.className = "job-row-status";
    window.VidoraTime.watch(meta, () => { meta.textContent = `${revision.segment_count} 段 · ${formatRelativeDate(revision.created_at)}`; });
    head.append(title, meta);
    const actions = document.createElement("div");
    actions.className = "job-row-actions";
    const view = document.createElement("button");
    view.type = "button";
    view.className = "text-button";
    view.textContent = "檢視內容";
    view.addEventListener("click", () => viewRevision(revision));
    actions.append(view);
    row.append(head, actions);
    list.append(row);
  });
}

async function viewRevision(revision: AppSubtitleRevision) {
  try {
    const payload = await request<AppSubtitleRevisionDetailResponse>(`/api/videos/${state.video!.id}/subtitle-revisions/${revision.id}`);
    const version = payload.revision;
    if (!version) return notify("找不到這個字幕版本");
    closeDialogById("#revisionDialog");
    openBatchEdit();
    renderBatchPreview(
      { segments: version.segments, summary: "" },
      `r${version.revision} · ${revisionLabel(version)}（唯讀）`,
    );
    batchStatus("這是保留的舊版本內容，僅供對照；要回復請用批次校正重新套用。");
  } catch (error: unknown) {
    notify((error as Error).message);
  }
}
const FALLBACK_LANGUAGES = [
  { id: "en", code: "en", label: "英文" },
  { id: "zh", code: "zh", label: "中文" },
  { id: "ja", code: "ja", label: "日文" },
  { id: "ko", code: "ko", label: "韓文" },
];

function languageCatalogue() {
  return state.languages.length ? state.languages : FALLBACK_LANGUAGES;
}

function languageEntry(languageId: string | null | undefined) {
  const wanted = String(languageId || "").toLocaleLowerCase();
  return languageCatalogue().find((entry: AppLanguage) => entry.id.toLocaleLowerCase() === wanted) || null;
}

function languageLabel(languageId: string | null | undefined) {
  return languageEntry(languageId)?.label || String(languageId || "");
}

/* Two pickers share one catalogue and one `{mode, ids}` contract: the one in
   the add-video dialog (before a video exists) and the one in the video menu. */
const LANGUAGE_PICKERS: Record<string, AppLanguagePicker> = {
  import: {
    mode: "#importLanguageMode", select: "#transcriptionLanguageSelect",
    candidateRow: "#importLanguageCandidateRow", candidateList: "#importLanguageCandidateList",
    note: "#importLanguageNote",
    hint: "候選模式會請供應商自動偵測，再核對結果是否落在候選清單內。",
  },
  video: {
    mode: "#processingLanguageMode", select: "#processingLanguageSelect",
    candidateRow: "#languageCandidateRow", candidateList: "#languageCandidateList",
    note: "#languageDetectionNote", hint: "",
  },
};

function languagePicker(kind: string) {
  return LANGUAGE_PICKERS[kind] || LANGUAGE_PICKERS.video;
}

function renderLanguageOptions() {
  Object.values(LANGUAGE_PICKERS).forEach((picker: AppLanguagePicker) => {
    const select = $<HTMLSelectElement>(picker.select);
    if (!select) return;
    const previous = select.value;
    select.replaceChildren();
    languageCatalogue().forEach((entry: AppLanguage) => {
      const option = document.createElement("option");
      option.value = entry.id;
      option.textContent = entry.code === entry.id ? entry.label : `${entry.label} · ${entry.code}`;
      select.append(option);
    });
    if (previous && languageEntry(previous)) select.value = previous;
  });
}

function renderLanguagePicker(kind: string, selection: AppLanguageSelection = {}) {
  const picker = languagePicker(kind);
  const ids = Array.isArray(selection.ids) ? selection.ids : [];
  const mode = ["auto", "fixed", "candidates"].includes(selection.mode!) ? selection.mode! : "auto";
  const modeSelect = $<HTMLSelectElement>(picker.mode);
  if (modeSelect) modeSelect.value = mode;
  const languageSelect = $<HTMLSelectElement>(picker.select);
  if (languageSelect) {
    if (ids.length) languageSelect.value = ids[0];
    languageSelect.disabled = mode === "auto";
  }
  const candidateRow = $(picker.candidateRow);
  if (candidateRow) candidateRow.hidden = mode !== "candidates";
  const candidateList = $(picker.candidateList);
  if (candidateList) {
    candidateList.replaceChildren();
    ids.forEach((languageId: string) => {
      const chip = document.createElement("span");
      chip.className = "tag-chip";
      const label = document.createElement("span");
      label.textContent = languageLabel(languageId);
      const remove = document.createElement("button");
      remove.type = "button";
      remove.className = "tag-remove";
      remove.disabled = kind === "import" && state.playlistImportSubmitting;
      remove.textContent = "×";
      remove.setAttribute("aria-label", `移除候選語言 ${languageLabel(languageId)}`);
      remove.addEventListener("click", () => chooseLanguageCandidate(kind, languageId));
      chip.append(label, remove);
      candidateList.append(chip);
    });
  }
  const note = $(picker.note);
  if (note) {
    const parts: string[] = [];
    if (selection.detected) parts.push(`上次偵測結果：${selection.detected_label || selection.detected}`);
    if (selection.mismatch) parts.push("偵測結果不在候選語言內，字幕以實際偵測結果為準。");
    if (mode === "candidates") parts.push(picker.hint);
    note.textContent = parts.filter(Boolean).join(" · ");
    note.hidden = !note.textContent;
  }
  if (kind === "import") {
    if (state.playlistImportSubmitting) setPlaylistImportOptionsDisabled(true);
    updatePlaylistConfirmationOptions();
  }
}

/** The current `{mode, ids}` value of one picker, ready for the API. */
function languageSelectionFrom(kind: string) {
  const picker = languagePicker(kind);
  const mode = $<HTMLSelectElement>(picker.mode)?.value || "auto";
  if (mode === "fixed") {
    const chosen = $<HTMLSelectElement>(picker.select)?.value;
    return { mode: "fixed", ids: chosen ? [chosen] : [] };
  }
  if (mode === "candidates") {
    const current: AppLanguageSelection = kind === "import" ? state.importLanguage : state.video?.language || {};
    return { mode: "candidates", ids: [...(current.ids || [])] };
  }
  return { mode: "auto", ids: [] };
}

function addImportLanguageCandidate() {
  if (state.playlistImportSubmitting) return;
  const chosen = $<HTMLSelectElement>("#transcriptionLanguageSelect")?.value;
  if (!chosen) return;
  const ids = state.importLanguage.ids || [];
  if (ids.includes(chosen)) return notify(`${languageLabel(chosen)}已在候選清單中`);
  if (ids.length >= (state.languageMaxCandidates || 4)) {
    return notify(`候選語言最多 ${state.languageMaxCandidates || 4} 種`);
  }
  state.importLanguage = { mode: "candidates", ids: [...ids, chosen] };
  $<HTMLSelectElement>("#importLanguageMode").value = "candidates";
  renderLanguagePicker("import", state.importLanguage);
}

function chooseLanguageCandidate(kind: string, languageId: string) {
  if (kind === "import" && state.playlistImportSubmitting) return;
  if (kind === "import") {
    state.importLanguage = {
      mode: "candidates",
      ids: (state.importLanguage.ids || []).filter((item: string) => item !== languageId),
    };
    renderLanguagePicker(kind, state.importLanguage);
    return;
  }
  const ids = (state.video?.language?.ids || []).filter((item: string) => item !== languageId);
  saveLanguageSelection(ids.length ? ids : null);
}

function renderLanguageSelection() {
  renderLanguagePicker("video", state.video?.language || {});
}

/** The same rules the server applies, so a bad selection never leaves the page. */
function validateLanguageSelection(selection: AppLanguageChoice, maxCandidates: number | null = null) {
  const limit = maxCandidates || state.languageMaxCandidates || 4;
  if (selection.mode === "auto") return { mode: "auto", ids: [] };
  if (selection.mode === "fixed") {
    if (selection.ids.length !== 1) throw new Error("指定單一語言時必須選擇一種語言。");
    return selection;
  }
  if (selection.ids.length < 2) throw new Error("候選語言至少需要兩種。");
  if (selection.ids.length > limit) throw new Error(`候選語言最多 ${limit} 種。`);
  return selection;
}

/** A validated `{mode, ids}` for one picker, or null after telling the user why. */
function checkedLanguageSelection(kind: string) {
  try {
    return validateLanguageSelection(languageSelectionFrom(kind));
  } catch (error: unknown) {
    notify((error as Error).message);
    return null;
  }
}

async function saveLanguageSelection(candidates: string[] | null = null) {
  if (!state.video) return;
  const mode = $<HTMLSelectElement>("#processingLanguageMode")?.value || "auto";
  let ids: string[] = [];
  if (mode === "fixed") ids = [$<HTMLSelectElement>("#processingLanguageSelect")?.value].filter(Boolean);
  else if (mode === "candidates") ids = candidates ?? (state.video.language?.ids || []);
  try {
    const payload = await request<AppVideoResponse>(`/api/videos/${state.video!.id}/language`, {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ mode, ids }),
    });
    state.video = { ...state.video, language: payload.video.language };
    renderLanguageSelection();
    notify(mode === "auto" ? "已改為自動偵測語言"
      : mode === "fixed" ? `已指定${languageLabel(ids[0])}`
      : `已設定 ${ids.length} 種候選語言`);
  } catch (error: unknown) {
    notify((error as Error).message);
    renderLanguageSelection();
  }
}

function addLanguageCandidate() {
  const current = state.video?.language?.ids || [];
  const chosen = $<HTMLSelectElement>("#processingLanguageSelect")?.value;
  if (!chosen) return;
  if (current.includes(chosen)) return notify(`${languageLabel(chosen)}已在候選清單中`);
  if (current.length >= (state.languageMaxCandidates || 4)) {
    return notify(`候選語言最多 ${state.languageMaxCandidates || 4} 種`);
  }
  saveLanguageSelection([...current, chosen]);
}
function lexiconEntries() {
  return state.lexicon.entries || [];
}

async function openLexicon() {
  openDialogById("#lexiconDialog", $<HTMLButtonElement>("#openLexiconButton"));
  $<HTMLParagraphElement>("#lexiconStatus").textContent = "載入中…";
  try {
    state.lexicon = await request<AppLexicon>("/api/lexicon");
    renderLexicon("詞庫載入完成。");
  } catch (error: unknown) {
    $<HTMLParagraphElement>("#lexiconStatus").textContent = `無法載入詞庫：${(error as Error).message}`;
  }
}

function renderLexicon(message = "") {
  const list = $<HTMLDivElement>("#lexiconList");
  list.replaceChildren();
  lexiconEntries().forEach((entry: AppLexiconEntry, index: number) => {
    const row = document.createElement("div");
    row.className = "lexicon-row";
    row.setAttribute("role", "listitem");
    const source = document.createElement("span");
    source.className = "lexicon-source";
    source.textContent = entry.source;
    const target = document.createElement("span");
    target.className = "lexicon-target";
    target.textContent = entry.target;
    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "tag-remove";
    remove.textContent = "×";
    remove.setAttribute("aria-label", `移除詞彙 ${entry.source}`);
    remove.addEventListener("click", () => {
      state.lexicon.entries.splice(index, 1);
      renderLexicon(`已移除「${entry.source}」，記得儲存。`);
    });
    row.append(source, target, remove);
    list.append(row);
  });
  if (!lexiconEntries().length) {
    const empty = document.createElement("p");
    empty.className = "job-center-empty";
    empty.textContent = "詞庫還是空的，新增術語後翻譯會優先採用。";
    list.append(empty);
  }
  const limit = state.lexicon.limit || 500;
  const sourceLimit = state.lexicon.max_source_length || LEXICON_SOURCE_LIMIT;
  $<HTMLParagraphElement>("#lexiconStatus").textContent = message || `共 ${lexiconEntries().length}／${limit} 筆，原文最多 ${sourceLimit} 個字元。`;
}

function addLexiconEntry() {
  const source = collapseSpaces($<HTMLInputElement>("#lexiconSource").value).slice(0, LEXICON_SOURCE_LIMIT);
  const target = collapseSpaces($<HTMLInputElement>("#lexiconTarget").value).slice(0, LEXICON_SOURCE_LIMIT);
  if (!source || !target) return notify("請輸入原文與對應譯名");
  const entries = lexiconEntries();
  if (entries.length >= (state.lexicon.limit || 500)) return notify("詞庫已達數量上限");
  const existing = entries.findIndex((entry: AppLexiconEntry) => entry.source.toLocaleLowerCase() === source.toLocaleLowerCase());
  if (existing >= 0) {
    // Keep the wording the account already uses and only change the translation.
    entries[existing] = { ...entries[existing], target };
  } else {
    entries.push({ source, target, note: "" });
  }
  entries.sort((left: AppLexiconEntry, right: AppLexiconEntry) => left.source.localeCompare(right.source, "zh-Hant"));
  $<HTMLInputElement>("#lexiconSource").value = "";
  $<HTMLInputElement>("#lexiconTarget").value = "";
  renderLexicon(existing >= 0 ? `已更新「${source}」，記得儲存。` : `已新增「${source}」，記得儲存。`);
}

async function saveLexicon() {
  try {
    state.lexicon = await request<AppLexicon>("/api/lexicon", {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ entries: lexiconEntries(), revision: state.lexicon.revision ?? 0 }),
    });
    renderLexicon(`詞庫已儲存，共 ${lexiconEntries().length} 筆。`);
    notify("翻譯術語已儲存");
  } catch (error: unknown) {
    notify((error as Error).message);
    try {
      state.lexicon = await request<AppLexicon>("/api/lexicon");
      renderLexicon("詞庫已被其他分頁更新，已重新載入。");
    } catch { /* keep the local copy visible */ }
  }
}

const CORRECTION_FIELD_LIMIT = 120;

function correctionRules() {
  return state.correctionLexicon.entries || [];
}

function sortCorrectionRules() {
  // The server orders the same way (SQLite binary collation), so a draft and a
  // reloaded copy always read in the same order.
  state.correctionLexicon.entries.sort((left: AppCorrectionRule, right: AppCorrectionRule) => (
    left.source < right.source ? -1 : left.source > right.source ? 1 : 0
  ));
}

async function openCorrectionLexicon() {
  openDialogById("#correctionLexiconDialog", $<HTMLButtonElement>("#openCorrectionLexiconButton"));
  $<HTMLButtonElement>("#discardCorrectionDraftButton").hidden = true;
  $<HTMLParagraphElement>("#correctionLexiconStatus").textContent = "載入中…";
  try {
    state.correctionLexicon = { ...(await request<AppCorrectionLexiconPayload>("/api/correction-lexicon")), dirty: false };
    renderCorrectionLexicon("詞庫載入完成。");
  } catch (error: unknown) {
    $<HTMLParagraphElement>("#correctionLexiconStatus").textContent = `無法載入轉錄校正詞庫：${(error as Error).message}`;
  }
}

function renderCorrectionLexicon(message = "") {
  const list = $<HTMLDivElement>("#correctionLexiconList");
  list.replaceChildren();
  correctionRules().forEach((rule: AppCorrectionRule, index: number) => {
    const row = document.createElement("div");
    row.className = "lexicon-row";
    row.setAttribute("role", "listitem");
    const source = document.createElement("button");
    source.type = "button";
    source.className = "lexicon-source correction-rule-edit";
    source.textContent = rule.source;
    source.title = "載入到上方欄位修改";
    source.addEventListener("click", () => {
      $<HTMLInputElement>("#correctionSource").value = rule.source;
      $<HTMLInputElement>("#correctionTarget").value = rule.target;
      $<HTMLInputElement>("#correctionSource").focus();
      setCorrectionStatus(`正在編輯「${rule.source}」，按「新增」會用新內容取代。`);
    });
    const arrow = document.createElement("span");
    arrow.className = "correction-rule-arrow";
    arrow.textContent = "→";
    const target = document.createElement("span");
    target.className = "lexicon-target";
    target.textContent = rule.target;
    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "tag-remove";
    remove.textContent = "×";
    remove.setAttribute("aria-label", `移除規則 ${rule.source}`);
    remove.addEventListener("click", () => {
      state.correctionLexicon.entries.splice(index, 1);
      state.correctionLexicon.dirty = true;
      $<HTMLButtonElement>("#discardCorrectionDraftButton").hidden = false;
      renderCorrectionLexicon(`已移除「${rule.source}」，記得儲存。`);
    });
    row.append(source, arrow, target, remove);
    list.append(row);
  });
  if (!correctionRules().length) {
    const empty = document.createElement("p");
    empty.className = "job-center-empty";
    empty.textContent = "還沒有校正規則；新增後只影響之後的轉錄工作。";
    list.append(empty);
  }
  const limit = state.correctionLexicon.limit || 200;
  const fieldLimit = state.correctionLexicon.max_field_length || CORRECTION_FIELD_LIMIT;
  setCorrectionStatus(message || `共 ${correctionRules().length}／${limit} 組，每個欄位最多 ${fieldLimit} 個字元。`
    + "比對分辨英文大小寫、英數底線需完整符合、長詞優先，且只替換一次不連鎖。");
}

function setCorrectionStatus(message: string) {
  $<HTMLParagraphElement>("#correctionLexiconStatus").textContent = message;
}

function addCorrectionRule() {
  const source = collapseSpaces($<HTMLInputElement>("#correctionSource").value).slice(0, CORRECTION_FIELD_LIMIT);
  const target = collapseSpaces($<HTMLInputElement>("#correctionTarget").value).slice(0, CORRECTION_FIELD_LIMIT);
  if (!source || !target) return notify("請輸入辨識原文與校正後的寫法");
  const rules = correctionRules();
  // Case matters, so only an identical source replaces an existing rule.
  const existing = rules.findIndex((rule: AppCorrectionRule) => rule.source === source);
  if (existing < 0 && rules.length >= (state.correctionLexicon.limit || 200)) {
    return notify("校正詞庫已達數量上限");
  }
  if (existing >= 0) {
    rules[existing] = { ...rules[existing], target };
  } else {
    rules.push({ source, target, note: "" });
  }
  sortCorrectionRules();
  state.correctionLexicon.dirty = true;
  $<HTMLButtonElement>("#discardCorrectionDraftButton").hidden = false;
  $<HTMLInputElement>("#correctionSource").value = "";
  $<HTMLInputElement>("#correctionTarget").value = "";
  renderCorrectionLexicon(existing >= 0 ? `已更新「${source}」，記得儲存。` : `已新增「${source}」，記得儲存。`);
}

async function saveCorrectionLexicon() {
  try {
    const saved = await request<AppCorrectionLexiconPayload>("/api/correction-lexicon", {
      method: "PUT", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        entries: correctionRules(), revision: state.correctionLexicon.revision ?? 0,
      }),
    });
    state.correctionLexicon = { ...saved, dirty: false };
    $<HTMLButtonElement>("#discardCorrectionDraftButton").hidden = true;
    renderCorrectionLexicon(`規則已儲存，共 ${correctionRules().length} 組；之後開始的轉錄工作會使用這個版本。`);
    notify("轉錄校正詞庫已儲存");
  } catch (error: unknown) {
    // Keep the draft: the other tab's rules are readable, but nothing is lost.
    state.correctionLexicon.dirty = true;
    $<HTMLButtonElement>("#discardCorrectionDraftButton").hidden = false;
    setCorrectionStatus(`儲存失敗：${(error as Error).message} 你的草稿仍保留在畫面上；可先「放棄未儲存的變更」重新載入遠端版本。`);
    notify((error as Error).message);
  }
}

async function discardCorrectionDraft() {
  $<HTMLInputElement>("#correctionSource").value = "";
  $<HTMLInputElement>("#correctionTarget").value = "";
  try {
    state.correctionLexicon = { ...(await request<AppCorrectionLexiconPayload>("/api/correction-lexicon")), dirty: false };
    $<HTMLButtonElement>("#discardCorrectionDraftButton").hidden = true;
    renderCorrectionLexicon("已重新載入遠端版本。");
  } catch (error: unknown) {
    setCorrectionStatus(`無法載入遠端版本：${(error as Error).message}`);
  }
}

async function closeCorrectionLexicon() {
  if (state.correctionLexicon.dirty
    && !await confirmWorkspaceAction(
      "放棄詞庫變更？", "轉錄校正詞庫有未儲存的變更。", "放棄變更", true,
    )) return;
  state.correctionLexicon.dirty = false;
  closeDialogById("#correctionLexiconDialog");
}

const JOB_KIND_LABELS: Record<string, string> = {
  pipeline: "匯入與處理",
  transcribe: "轉錄",
  ai_correct: "AI 轉錄校正",
  translate: "翻譯",
  translate_preview: "候選翻譯",
  summarize: "簡介與摘要",
  chapters: "影片小節",
  refetch: "重新取得影片",
  export: "輸出字幕影片",
  embed: "字幕副本影片",
};
const JOB_STATUS_LABELS: Record<string, string> = {
  queued: "排隊中",
  running: "處理中",
  completed: "已完成",
  failed: "失敗",
  cancelled: "已取消",
};

function jobKindLabel(kind: string) {
  return JOB_KIND_LABELS[kind] || kind || "工作";
}

function jobStatusLabel(status: string) {
  return JOB_STATUS_LABELS[status] || status || "未知";
}

/**
 * How long a job has been running (or took, once finished) as MM:SS.
 * Queued jobs count from when they were queued; running and finished jobs
 * count from the moment a worker first picked them up.
 */
function jobElapsedText(job: AppJob | null | undefined, now: number = Date.now()) {
  if (!job) return "";
  const started = Date.parse(job.started_at || job.created_at || "");
  if (Number.isNaN(started)) return "";
  const terminal = ["completed", "failed", "cancelled"].includes(job.status);
  const finished = terminal ? Date.parse(job.finished_at || "") : Number.NaN;
  const end = Number.isNaN(finished) ? now : finished;
  const label = terminal
    ? "耗時"
    : job.status === "queued" && !job.started_at ? "已等待" : "已執行";
  return `${label} ${formatElapsed(Math.max(0, end - started))}`;
}

function elapsedLabelNode(job: AppJob, className: string = "job-row-elapsed") {
  const node = document.createElement("span");
  node.className = `elapsed-label ${className}`;
  node.dataset.jobElapsed = job.id;
  node.textContent = jobElapsedText(job);
  return node;
}

/** Every rendered elapsed label, whether in the job list or under the player. */
function elapsedLabelNodes() {
  return [$<HTMLDivElement>("#jobCenterList")]
    .filter((root) => root && typeof root.querySelectorAll === "function")
    .flatMap((root) => [...root.querySelectorAll<HTMLElement>(".elapsed-label")]);
}

/** Keep MM:SS labels moving without re-fetching the job list every second. */
function tickElapsedLabels() {
  if (!state.currentJob && !state.jobCenterTimer) return;
  const nodes = elapsedLabelNodes();
  nodes.forEach((node) => {
    const id = (node as HTMLElement).dataset.jobElapsed;
    // The notice above the player holds the freshest data for the open video.
    const job = state.currentJob?.id === id
      ? state.currentJob
      : state.jobs.find((item: AppJob) => item.id === id) || null;
    const text = jobElapsedText(job);
    if (text && node.textContent !== text) node.textContent = text;
  });
}

async function openJobCenter() {
  openDialogById("#jobCenterDialog", $<HTMLButtonElement>("#openJobCenterButton"));
  await refreshJobs();
  clearVisibleInterval(state.jobCenterTimer);
  state.jobCenterTimer = setVisibleInterval(refreshJobs, 3000);
}

function closeJobCenter() {
  clearVisibleInterval(state.jobCenterTimer);
  state.jobCenterTimer = null;
  closeDialogById("#jobCenterDialog");
}

async function refreshJobs() {
  try {
    const payload = await request<AppJobList>("/api/jobs");
    state.jobs = payload.jobs || [];
  } catch (error: unknown) {
    $<HTMLParagraphElement>("#jobCenterNote").textContent = `無法載入工作：${(error as Error).message}`;
    return;
  }
  renderJobs();
  updateJobBadge();
}

async function refreshJobBadge() {
  try {
    const payload = await request<AppJobList>("/api/jobs?active=1");
    updateJobBadge(payload.jobs || []);
  } catch { /* the badge is optional */ }
}

function updateJobBadge(activeJobs: AppJob[] | null = null) {
  const active = (activeJobs || state.jobs).filter((job: AppJob) => ["queued", "running"].includes(job.status));
  const badge = $<HTMLSpanElement>("#activeJobBadge");
  badge.hidden = !active.length;
  badge.textContent = active.length ? `${active.length} 進行中` : "";
}

function renderJobs() {
  const list = $<HTMLDivElement>("#jobCenterList");
  list.replaceChildren();
  const missing: string[] = [];
  if (!state.config.transcription_available) missing.push("轉錄");
  if (!state.config.ai_available) missing.push("翻譯、摘要與小節");
  $<HTMLParagraphElement>("#jobCenterNote").textContent = missing.length
    ? `尚未設定 ${missing.join("、")}所需的服務金鑰，這些工作不會啟動；網址匯入仍可在背景下載。`
    : "關閉頁面後，工作仍會繼續執行。";
  if (!state.jobs.length) {
    const empty = document.createElement("p");
    empty.className = "job-center-empty";
    empty.textContent = "目前沒有工作紀錄。";
    list.append(empty);
    return;
  }
  state.jobs.forEach((job: AppJob) => {
    const row = document.createElement("article");
    row.className = `job-row ${job.status}`;
    row.setAttribute("role", "listitem");

    const head = document.createElement("div");
    head.className = "job-row-head";
    const title = document.createElement("span");
    title.className = "job-row-title";
    title.textContent = job.video_title || "（影片已刪除）";
    const status = document.createElement("span");
    status.className = "job-row-status";
    status.textContent = `${jobStatusLabel(job.status)} · ${jobKindLabel(job.kind)}`;
    head.append(title, status);

    const detail = document.createElement("p");
    detail.className = "job-row-detail";
    const progressParts = [
      job.step,
      `${job.progress}%`,
      job.attempt > 1 ? `第 ${job.attempt} 次執行` : "",
    ].filter(Boolean);
    detail.append(progressParts.join(" · "));
    const elapsed = elapsedLabelNode(job);
    if (elapsed.textContent) detail.append(detail.textContent ? " · " : "", elapsed);
    if (job.error) detail.append(detail.textContent ? " · " : "", job.error);

    const actions = document.createElement("div");
    actions.className = "job-row-actions";
    if (job.video_title) {
      const open = document.createElement("button");
      open.type = "button";
      open.className = "text-button";
      open.textContent = "開啟影片";
      open.addEventListener("click", () => {
        closeJobCenter();
        openVideo(job.video_id).catch((error: unknown) => notify((error as Error).message));
      });
      actions.append(open);
    }
    if (job.result_asset_id && job.video_id) {
      const output = document.createElement("a");
      output.className = "text-button";
      output.href = `/api/videos/${job.video_id}/exports/${job.result_asset_id}`;
      output.textContent = "下載輸出檔";
      actions.append(output);
    }
    const copyId = job.checkpoint?.embed_video;
    if (job.kind === "embed" && copyId) {
      // A caption copy is a video of its own, so it is opened, not downloaded.
      const copy = document.createElement("button");
      copy.type = "button";
      copy.className = "text-button";
      copy.textContent = "開啟字幕副本";
      copy.addEventListener("click", () => {
        closeJobCenter();
        openVideo(copyId).catch((error: unknown) => notify((error as Error).message));
      });
      actions.append(copy);
    }
    const previewId = job.kind === "translate_preview" ? job.checkpoint?.translation_preview_id : null;
    if (previewId && job.status === "completed") {
      const review = document.createElement("button");
      review.type = "button";
      review.className = "text-button";
      review.textContent = "檢視候選譯文";
      review.addEventListener("click", async () => {
        closeJobCenter();
        try {
          await openVideo(job.video_id);
          await openTranslationPreview(job.video_id, previewId, true);
        } catch (error: unknown) { notify((error as Error).message); }
      });
      actions.append(review);
    }
    const log = document.createElement("a");
    log.className = "text-button";
    log.href = `/api/jobs/${job.id}/logs?download=1`;
    log.textContent = "下載日誌";
    actions.append(log);
    if (["queued", "running"].includes(job.status)) {
      const cancel = document.createElement("button");
      cancel.type = "button";
      cancel.className = "text-button";
      cancel.textContent = "取消";
      cancel.addEventListener("click", () => jobAction(job.id, "cancel"));
      actions.append(cancel);
    }
    if (["failed", "cancelled"].includes(job.status)) {
      const retry = document.createElement("button");
      retry.type = "button";
      retry.className = "text-button";
      retry.textContent = "重試";
      retry.addEventListener("click", () => jobAction(job.id, "retry"));
      actions.append(retry);
    }
    row.append(head, detail, actions);
    list.append(row);
  });
}

async function jobAction(jobId: string, action: string) {
  try {
    await request(`/api/jobs/${jobId}/${action}`, { method: "POST" });
    notify(action === "cancel" ? "已送出取消要求；工作會在下一個階段邊界停止" : "已重新排入工作");
    await refreshJobs();
    if (state.video) await refreshProcessingStatus();
  } catch (error: unknown) {
    notify((error as Error).message);
  }
}

function renderProcessingStatus(job: AppJob | null) {
  const active = Boolean(job && ["queued", "running"].includes(job.status));
  const aiUnavailable = !state.config.ai_available;
  const transcriptionUnavailable = !state.config.transcription_available;
  const processButton = $<HTMLButtonElement>("#processVideoButton");
  processButton.textContent = state.video?.playback?.background && !activeSegments().length
    ? "開始處理" : "重新執行轉錄、翻譯、摘要與小節生成";
  processButton.disabled = !state.video?.has_media || aiUnavailable || transcriptionUnavailable || active;
  processButton.title = transcriptionUnavailable
    ? TRANSCRIPTION_KEY_HINT
    : aiUnavailable
      ? AI_KEY_HINT
      : active ? "背景工作處理中" : "背景執行轉錄、翻譯、摘要與小節生成，可離開頁面稍後查看";
  $<HTMLButtonElement>("#transcribeFromMenuButton").disabled = !state.video?.has_media || active || transcriptionUnavailable;
  $<HTMLButtonElement>("#transcribeButton").disabled = !state.video?.has_media || active || transcriptionUnavailable;
  $<HTMLButtonElement>("#transcribeButton").title = transcriptionUnavailable ? TRANSCRIPTION_KEY_HINT : "需要 FFmpeg 與轉錄服務金鑰";
  $<HTMLButtonElement>("#translateButton").disabled = !activeSegments().length || active || aiUnavailable;
  $<HTMLButtonElement>("#translateButton").title = aiUnavailable ? AI_KEY_HINT : "";
  $<HTMLButtonElement>("#translateMenuButton").disabled = !activeSegments().length || active || aiUnavailable;
  $<HTMLButtonElement>("#translateMenuButton").title = aiUnavailable ? AI_KEY_HINT : "";
  $<HTMLButtonElement>("#importTranscriptMenuButton").disabled = !state.video || active;
  $<HTMLButtonElement>("#batchEditMenuButton").disabled = !activeSegments().length || active;
  $<HTMLButtonElement>("#subtitleRevisionMenuButton").disabled = !state.video || active;
  $<HTMLButtonElement>("#exportMenuButton").disabled = !state.video;
  $<HTMLButtonElement>("#generateSummaryButton").disabled = !state.config.ai_available || !activeSegments().length;
  $<HTMLButtonElement>("#refetchVideoButton").disabled = !state.video?.source_url || active;
  $<HTMLButtonElement>("#embedCaptionsButton").disabled = !state.video?.has_media || !activeSegments().length || active;
  $<HTMLButtonElement>("#deleteVideoButton").disabled = active;
}

async function refreshProcessingStatus() {
  const videoId = state.video?.id;
  if (!videoId || state.jobPolling) return;
  state.jobPolling = true;
  try {
    const payload = await request<AppJobResponse>(`/api/videos/${videoId}/job`);
    if (state.video?.id !== videoId) return;
    const previous = state.currentJob;
    state.currentJob = payload.job;
    renderProcessingStatus(state.currentJob);
    const terminal = state.currentJob
      && ["completed", "failed", "cancelled"].includes(state.currentJob.status);
    const changedToTerminal = terminal && (
      previous?.id !== state.currentJob!.id || ["queued", "running"].includes(previous?.status!)
    );
    if (changedToTerminal && !state.refreshedJobIds.has(state.currentJob!.id)) {
      state.refreshedJobIds.add(state.currentJob!.id);
      await refreshVideos(videoId, { saveProgress: false });
      // An open reading dialog would otherwise keep showing the previous assets.
      if ($<HTMLDialogElement>("#readingDialog").open && state.video?.id === videoId) await openReading();
      const previewId = state.currentJob!.kind === "translate_preview"
        ? state.currentJob!.checkpoint?.translation_preview_id : null;
      if (state.currentJob!.status === "completed" && previewId) {
        await openTranslationPreview(videoId, previewId);
      }
    }
  } catch { /* Polling errors should not interrupt playback. */ }
  finally { state.jobPolling = false; }
}

/** Which caption formats the current container can actually hold (G12). */
const CAPTION_FORMAT_LABELS: Record<string, string> = { srt: "SRT", vtt: "WebVTT", ass: "ASS" };
const CAPTION_LANGUAGE_LABELS: Record<string, string> = { original: "原文", translated: "中文", bilingual: "雙語" };
const CAPTION_CONTAINER_FORMATS: Record<string, string[]> = {
  ".mp4": ["srt"], ".m4v": ["srt"], ".mov": ["srt"], ".mkv": ["srt", "vtt", "ass"],
};
const CAPTION_OUTPUT_MODES: Record<string, AppCaptionOutputMode> = {
  embed: {
    title: "建立內嵌字幕副本",
    subtitle: "輸出成一部新的字幕影片，原影片不會被修改。",
    submit: "建立副本",
  },
  export: {
    title: "背景輸出字幕影片",
    subtitle: "把字幕寫進影片副本並在背景處理，成品可在「處理工作」下載。",
    submit: "開始輸出",
  },
};

function captionFormatSupport() {
  const extension = `.${(state.video?.filename || "").split(".").pop()!.toLowerCase()}`;
  return { extension, formats: CAPTION_CONTAINER_FORMATS[extension] || [] };
}

function captionLanguageDefault() {
  return activeCaptionLanguageDefault();
}

function openCaptionOutput(mode = "embed") {
  if (!state.video?.has_media) return notify("請先上傳影片");
  if (!activeSegments().length) return notify("請先匯入或轉錄字幕");
  state.captionOutputMode = CAPTION_OUTPUT_MODES[mode] ? mode : "embed";
  const config = CAPTION_OUTPUT_MODES[state.captionOutputMode];
  const support = captionFormatSupport();
  $<HTMLHeadingElement>("#captionOutputTitle").textContent = config.title;
  $<HTMLParagraphElement>("#captionOutputSubtitle").textContent = config.subtitle;
  $<HTMLButtonElement>("#captionOutputSubmit").textContent = config.submit;
  $<HTMLSelectElement>("#captionOutputLanguage").value = captionLanguageDefault();
  const formatSelect = $<HTMLSelectElement>("#captionOutputFormat");
  formatSelect.replaceChildren();
  support.formats.forEach((value: string) => {
    const option = document.createElement("option");
    option.value = value;
    option.textContent = CAPTION_FORMAT_LABELS[value] || value;
    formatSelect.append(option);
  });
  const preferred = state.video.settings?.caption_format === "ass" ? "ass" : "srt";
  // Always land on a format the container can actually hold.
  formatSelect.value = support.formats.includes(preferred) ? preferred : (support.formats[0] || "");
  formatSelect.disabled = !support.formats.length;
  $<HTMLButtonElement>("#captionOutputSubmit").disabled = !support.formats.length;
  renderCaptionOutputNote();
  openDialogById("#captionOutputDialog", state.captionOutputMode === "export" ? $<HTMLButtonElement>("#exportCaptionsJobButton") : $<HTMLButtonElement>("#embedCaptionsButton"));
}

function renderCaptionOutputNote() {
  const support = captionFormatSupport();
  const parts: string[] = [];
  if (!support.formats.length) {
    parts.push(`目前容器（${support.extension || "未知"}）不支援寫入字幕，支援 MP4、M4V、MOV 與 MKV。`);
  } else {
    parts.push("支援容器：MKV 可選 SRT、WebVTT、ASS；MP4、M4V 與 MOV 只支援 SRT。");
    const chosen = $<HTMLSelectElement>("#captionOutputFormat").value;
    if (chosen && !support.formats.includes(chosen)) {
      parts.push(`${CAPTION_FORMAT_LABELS[chosen] || chosen} 不適用於這個容器，會改用 ${CAPTION_FORMAT_LABELS[support.formats[0]]}。`);
    } else if (support.formats.length === 1) {
      parts.push("這個容器只能輸出 SRT，ASS 樣式不會保留。");
    }
  }
  if (state.video?.settings?.caption_mode === "none") {
    parts.push("畫面字幕目前設為「無」，這裡的語言選擇只影響輸出檔。");
  }
  parts.push(state.captionOutputMode === "export"
    ? "影片本身不會被修改。"
    : "原影片會保留，副本是媒體庫中的另一部影片。");
  $<HTMLParagraphElement>("#captionOutputNote").textContent = parts.join(" ");
}

async function queueCaptionOutput(mode: string, format: string, language: string) {
  const support = captionFormatSupport();
  if (!support.formats.includes(format)) {
    notify(`這個影片容器只能輸出 ${support.formats.map((item: string) => CAPTION_FORMAT_LABELS[item]).join("、") || "不支援寫入字幕"}`);
    return null;
  }
  const label = CAPTION_LANGUAGE_LABELS[language] || language;
  try {
    const job = await startVideoJob(
      mode === "export" ? "export" : "embed", {},
      `&subtitle_format=${format}&language=${language}`,
    );
    notify(mode === "export"
      ? `已排入背景輸出（${label}${CAPTION_FORMAT_LABELS[format]}）；可在「處理工作」下載成品`
      : `已在背景建立${label}字幕副本；完成後可在「處理工作」開啟`);
    return job;
  } catch (error: unknown) {
    notify((error as Error).message);
    return null;
  }
}

async function submitCaptionOutput() {
  const format = $<HTMLSelectElement>("#captionOutputFormat").value;
  const language = $<HTMLSelectElement>("#captionOutputLanguage").value;
  await queueCaptionOutput(state.captionOutputMode || "embed", format, language);
  closeDialogById("#captionOutputDialog");
}

async function startVideoProcessing() {
  const video = state.video;
  if (!video?.has_media) return notify("請先上傳影片");
  if (!state.config.transcription_available) return notify(TRANSCRIPTION_KEY_HINT);
  if (!state.config.ai_available) return notify(AI_KEY_HINT);
  const { current_subtitle_revision: revision, media_key: mediaKey } = video;
  if (activeSegments().length && !await confirmWorkspaceAction(
    "重新處理影片？",
    "重新處理會以新的轉錄取代現有字幕，再翻譯並產生摘要與 AI 小節；人工小節編修會保留。",
    "重新處理", true,
  )) return;
  if (!isViewingVideo(video.id) || state.video?.current_subtitle_revision !== revision || state.video?.media_key !== mediaKey) return;
  const selection = checkedLanguageSelection("video");
  if (!selection) return;
  try {
    const result = await request<AppJobResponse>(`/api/videos/${video.id}/process`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ language_selection: selection, ...reviewOptions("#jobReviewRounds") }),
    });
    if (state.video?.id !== video.id) return;
    state.currentJob = result.job;
    renderProcessingStatus(state.currentJob);
    notify("背景處理已開始；你可以離開頁面稍後回來查看");
  } catch (error: unknown) { notify((error as Error).message); }
}

async function toggleFavorite() {
  if (!state.video) return;
  try {
    await updateVideo({ favorite: !state.video.favorite }, state.video.favorite ? "已從我的最愛移除" : "已加入我的最愛");
    $<HTMLButtonElement>("#favoriteButton").textContent = state.video.favorite ? "★" : "☆";
    $<HTMLButtonElement>("#favoriteButton").setAttribute("aria-pressed", String(state.video.favorite));
    $<HTMLButtonElement>("#favoriteButton").title = state.video.favorite ? "移除我的最愛" : "加入我的最愛";
  } catch { /* The shared updater reports the error. */ }
}

function cycleCaptionMode() {
  const modes = ["none", "translated", "bilingual"];
  const select = $<HTMLSelectElement>("#captionModeSelect");
  selectPlayerCaptionMode(modes[(modes.indexOf(select.value) + 1) % modes.length]);
}

function syncCaptionModeButtons() {
  document.querySelectorAll<HTMLElement>("[data-caption-mode]").forEach((button) => {
    const selected = button.dataset.captionMode === $<HTMLSelectElement>("#captionModeSelect").value;
    button.setAttribute("aria-pressed", String(selected));
  });
}

function selectDockTab(name: string) {
  [["ask", "#dockTabAsk", "#assistantCard"], ["chapters", "#dockTabChapters", "#chaptersCard"], ["style", "#dockTabStyle", "#settingsCard"]].forEach(([tab, id, panel]) => {
    const selected = name === tab;
    $(panel).hidden = !selected;
    $(id).setAttribute("aria-selected", String(selected));
    $(id).tabIndex = selected ? 0 : -1;
  });
  $<HTMLButtonElement>("#chaptersButton").setAttribute("aria-expanded", String(name === "chapters" && !$("#studyView").classList.contains("assistant-collapsed")));
  if (name === "chapters") void chapterController.load();
}

function toggleAskAiPanel(open: boolean | null = null, tab: string = "ask") {
  const studyView = $("#studyView");
  const shouldOpen = open === null ? studyView.classList.contains("assistant-collapsed") : Boolean(open);
  if (shouldOpen) {
    studyView.classList.remove("theater-mode");
    selectDockTab(tab);
  }
  studyView.classList.toggle("assistant-collapsed", !shouldOpen);
  document.body.classList.toggle("ask-ai-open", shouldOpen);
  $<HTMLButtonElement>("#askAiToggleButton").setAttribute("aria-expanded", String(shouldOpen));
  $<HTMLButtonElement>("#askAiToggleButton").title = shouldOpen ? "關閉 Ask AI" : "開啟 Ask AI";
  $<HTMLButtonElement>("#chaptersButton").setAttribute("aria-expanded", String(shouldOpen && !$("#chaptersCard").hidden));
  if (shouldOpen) {
    (tab === "style" ? $<HTMLButtonElement>("#dockTabStyle") : tab === "chapters" ? $<HTMLButtonElement>("#dockTabChapters") : $<HTMLTextAreaElement>("#questionInput")).focus({ preventScroll: true });
  } else {
    // Closing the panel puts the focus back where the panel was opened, so a
    // keyboard user is never left in the middle of a hidden area.
    $<HTMLButtonElement>("#askAiToggleButton").focus({ preventScroll: true });
  }
}

function toggleSidebar() {
  if (window.matchMedia("(max-width: 860px)").matches) {
    const expanded = document.body.classList.toggle("library-open");
    $<HTMLButtonElement>("#mobileLibraryButton").setAttribute("aria-expanded", String(expanded));
    return;
  }
  const collapsed = document.body.classList.toggle("sidebar-collapsed");
  $<HTMLButtonElement>("#sidebarToggleButton").setAttribute("aria-expanded", String(!collapsed));
  $<HTMLButtonElement>("#sidebarToggleButton").setAttribute("aria-label", collapsed ? "展開媒體庫" : "收合媒體庫");
  $<HTMLButtonElement>("#sidebarToggleButton").title = collapsed ? "展開媒體庫" : "收合媒體庫";
}

function renderChatPlaceholder(text: string, options: { retry?: boolean } = {}) {
  $<HTMLDivElement>("#chatMessages").replaceChildren();
  if (!text) { updateAskPanelDensity(); return; }
  const welcome = document.createElement("div");
  welcome.className = "assistant-welcome";
  const icon = document.createElement("span");
  icon.textContent = "✳";
  const copy = document.createElement("p");
  copy.textContent = text;
  welcome.append(icon, copy);
  if (options.retry) {
    const retry = document.createElement("button");
    retry.type = "button";
    retry.className = "chat-retry-button";
    retry.textContent = "重新載入";
    retry.addEventListener("click", () => loadChatHistory(state.video?.id));
    welcome.append(retry);
  }
  $<HTMLDivElement>("#chatMessages").append(welcome);
  updateAskPanelDensity();
}

async function loadChatHistory(videoId: string | null | undefined) {
  // A first question can start before the background history fetch finishes.
  const token = state.chatToken;
  let loaded = true;
  try {
    const payload = await request<AppChatHistoryResponse>(`/api/videos/${videoId}/chat`);
    if (state.video?.id !== videoId || token !== state.chatToken) return;
    state.chatHistory = payload.messages || [];
  } catch {
    if (state.video?.id !== videoId || token !== state.chatToken) return;
    // A failed load is not an empty conversation, and it must not look like one.
    loaded = false;
    state.chatHistory = [];
  }
  if (state.video?.id !== videoId || token !== state.chatToken) return;
  if (!loaded) {
    renderChatPlaceholder("這次對話載入失敗，請再試一次。", { retry: true });
    return;
  }
  if (!state.chatHistory.length) {
    renderChatPlaceholder(activeSegments().length ? "" : "匯入字幕後，就可以開始詢問影片內容。");
    return;
  }
  $<HTMLDivElement>("#chatMessages").replaceChildren();
  state.chatHistory.forEach((message: AppChatMessage) => {
    addChatMessage(message.role, message.content, {
      sources: message.sources, webSources: message.web_sources,
      context: message.context, metadata: message.metadata,
    });
  });
}

async function clearChatHistory() {
  const videoId = state.video?.id;
  if (state.activeGenerationId) await stopGeneration();
  if (!videoId) return;
  // The server clears first. Only when it says so does the panel empty, so a
  // failed delete never looks like a conversation that is really gone.
  try {
    await request(`/api/videos/${videoId}/chat`, { method: "DELETE" });
  } catch (error: unknown) {
    notify(`清除失敗，這些對話仍然存在：${(error as Error).message}`);
    return;
  }
  state.chatHistory = [];
  state.chatToken += 1;
  renderChatPlaceholder(activeSegments().length ? "" : "匯入字幕後，就可以開始詢問影片內容。");
  $<HTMLTextAreaElement>("#questionInput").value = "";
}

function bindPanelResize(handle: HTMLElement, onResize: (clientX: number) => void, reverseKeyboard: boolean = false) {
  let activePointer: number | null = null;
  handle.addEventListener("pointerdown", (event) => {
    if (event.button !== 0) return;
    event.preventDefault();
    activePointer = event.pointerId;
    handle.setPointerCapture(activePointer);
    document.body.classList.add("resizing-panel");
  });
  handle.addEventListener("pointermove", (event) => {
    if (event.pointerId === activePointer) onResize(event.clientX);
  });
  const finish = (event: PointerEvent) => {
    if (event.pointerId !== activePointer) return;
    activePointer = null;
    document.body.classList.remove("resizing-panel");
  };
  handle.addEventListener("pointerup", finish);
  handle.addEventListener("pointercancel", finish);
  handle.addEventListener("keydown", (event) => {
    if (!["ArrowLeft", "ArrowRight"].includes(event.key)) return;
    event.preventDefault();
    const direction = event.key === "ArrowRight" ? 1 : -1;
    onResize(handle.getBoundingClientRect().left + direction * (reverseKeyboard ? -24 : 24));
  });
}

function changeVideoByOffset(offset: number) {
  const videos = visibleLibraryVideos();
  const index = videos.findIndex((video: AppVideo) => video.id === state.video?.id);
  const next = videos[index + offset];
  if (next) openVideo(next.id).catch((error: unknown) => notify((error as Error).message));
}

const SEEK_STEPS = [5, 10, 20, 40];
const SEEK_ACCELERATION_MS = 1200;
const seekAcceleration = { key: "", count: 0, at: 0 };

function seekStep(key: string) {
  const now = Date.now();
  if (seekAcceleration.key !== key || now - seekAcceleration.at > SEEK_ACCELERATION_MS) {
    seekAcceleration.count = 0;
  }
  seekAcceleration.key = key;
  seekAcceleration.at = now;
  const step = SEEK_STEPS[Math.min(seekAcceleration.count, SEEK_STEPS.length - 1)];
  seekAcceleration.count += 1;
  return step;
}

function changePlaybackRate(delta: number) {
  const player = $<HTMLVideoElement>("#videoPlayer");
  if (player.hidden) return;
  const rate = Math.min(3, Math.max(0.25, Math.round((player.playbackRate + delta) * 100) / 100));
  if (rate === player.playbackRate) return;
  player.playbackRate = rate;
  notify(`播放速度 ${rate}×`);
}

function handleShortcuts(event: KeyboardEvent) {
  if (event.isComposing || event.defaultPrevented || $("#authGate").hidden === false) return;
  const target = event.target as HTMLElement | null;
  const typing = target instanceof HTMLElement && (target.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName));
  const key = event.key.toLowerCase();
  if ((event.metaKey || event.ctrlKey) && key === "b") {
    event.preventDefault(); toggleSidebar(); return;
  }
  if ((event.metaKey || event.ctrlKey) && key === "i") {
    event.preventDefault(); toggleAskAiPanel(); return;
  }
  // Browser-owned chords (⌘R reload, ⌘P print, ⌘F find …) must keep their
  // browser behaviour: single-key shortcuts only fire on unmodified keys
  // (Shift stays available for ? and < >).
  if (event.metaKey || event.ctrlKey || event.altKey) return;
  if (typing || target?.closest?.(".player-controls")) return;
  // A dialog owns the keyboard: it must not also play, seek or switch videos
  // behind the window the user is working in (G13).
  if (anyDialogOpen() && event.key !== "Escape") return;
  const player = $<HTMLVideoElement>("#videoPlayer");
  if ((event.code === "Space" || key === "k") && !player.hidden) { event.preventDefault(); player.paused ? player.play().catch(() => {}) : player.pause(); return; }
  // J/L mirror ←/→ (the video-service convention) and share their acceleration
  // counter, so holding either key — or mixing them — keeps stepping up.
  const seekDirection = event.key === "ArrowRight" || key === "l" ? 1
    : event.key === "ArrowLeft" || key === "j" ? -1 : 0;
  if (seekDirection !== 0 && !player.hidden) {
    event.preventDefault();
    const step = seekStep(seekDirection > 0 ? "ArrowRight" : "ArrowLeft");
    const target = player.currentTime + seekDirection * step;
    const limit = Number.isFinite(player.duration) ? player.duration : target;
    player.currentTime = Math.min(limit, Math.max(0, target));
    return;
  }
  if (/^[0-9]$/.test(event.key) && !player.hidden && Number.isFinite(player.duration)) {
    player.currentTime = player.duration * Number(event.key) / 10; return;
  }
  if (event.key === "?" ) { openDialogById("#shortcutsDialog", $<HTMLButtonElement>("#openShortcutsButton")); return; }
  if (key === "/") { event.preventDefault(); $<HTMLInputElement>("#librarySearch").focus(); return; }
  if (key === "p") return changeVideoByOffset(-1);
  if (key === "n") return changeVideoByOffset(1);
  if (key === "c") return cycleCaptionMode();
  if (key === "r" && state.video) return reloadSubtitles();
  if (key === "m" && !player.hidden) { player.muted = !player.muted; return; }
  if (key === "f" && !player.hidden) {
    void playerControls.toggleFullscreen();
    return;
  }
  if (key === "t") { $("#studyView").classList.toggle("theater-mode"); return; }
  if (key === "<" || key === ",") { event.preventDefault(); changePlaybackRate(-0.25); return; }
  if (key === ">" || key === ".") { event.preventDefault(); changePlaybackRate(0.25); return; }
}

// The shortcuts dialog ships with ⌘ because Apple keyboards label the chord
// that way; everywhere else the same chord is Ctrl and the help must say so.
function localiseShortcutModifiers() {
  const apple = typeof navigator !== "undefined"
    && /Mac|iPhone|iPad|iPod/.test(navigator.platform || navigator.userAgent || "");
  if (apple) return;
  document.querySelectorAll<HTMLElement>('#shortcutsDialog kbd[data-mod="cmd"]').forEach((chip) => {
    chip.textContent = (chip.textContent || "").replace(/⌘/g, "Ctrl");
  });
}

function wireEvents() {
  const confirmDialog = $<HTMLDialogElement>("#workspaceConfirmDialog");
  $("#workspaceConfirmCancel").addEventListener("click", () => settleWorkspaceConfirmation(false));
  $("#workspaceConfirmProceed").addEventListener("click", () => settleWorkspaceConfirmation(true));
  confirmDialog.addEventListener("cancel", (event) => {
    event.preventDefault();
    settleWorkspaceConfirmation(false);
  });
  confirmDialog.addEventListener("close", () => {
    if (!confirmDialog.open) settleWorkspaceConfirmation(false);
  });
  $("#workspaceNameForm").addEventListener("submit", (event) => {
    event.preventDefault();
    void submitWorkspaceName();
  });
  $("#workspaceNameCancel").addEventListener("click", closeWorkspaceName);
  $<HTMLDialogElement>("#workspaceNameDialog").addEventListener("cancel", (event) => {
    event.preventDefault();
    closeWorkspaceName();
  });
  localiseShortcutModifiers();
  $<HTMLButtonElement>("#newVideoButton").addEventListener("click", () => showUrlImportDialog());
  $<HTMLButtonElement>("#emptyCreateButton").addEventListener("click", () => showUrlImportDialog());
  $<HTMLButtonElement>("#emptyUrlImportButton").addEventListener("click", () => showUrlImportDialog());
  $<HTMLButtonElement>("#urlImportTab").addEventListener("click", () => switchAddVideoTab("url"));
  $<HTMLButtonElement>("#fileUploadTab").addEventListener("click", () => switchAddVideoTab("file"));
  $<HTMLButtonElement>("#useImportFileButton").addEventListener("click", useImportFile);
  $<HTMLButtonElement>("#localYouTubeButton").addEventListener("click", () => void importLocalYouTube());
  $<HTMLInputElement>("#processLocalYouTube").addEventListener("change", updateLocalUploadLabel);
  $<HTMLButtonElement>("#chooseUploadFileButton").addEventListener("click", () => $<HTMLInputElement>("#videoFileInput").click());
  $<HTMLInputElement>("#videoFileInput").addEventListener("change", (event) => {
    localYouTubeFile = null;
    updateLocalUploadLabel();
    const file = (event.target as HTMLInputElement).files![0];
    $("#selectedFileName").textContent = file ? `${file.name} · ${formatFileSize(file.size)}` : "MP4、MOV、WebM 等格式";
    const maxBytes = Number(state.config.max_upload_bytes || 2 * 1024 ** 3);
    const tooLarge = file && file.size > maxBytes;
    $<HTMLButtonElement>("#uploadVideoButton").disabled = !file || tooLarge;
    $<HTMLDivElement>("#uploadStatus").hidden = !tooLarge;
    $<HTMLDivElement>("#uploadStatus").textContent = tooLarge ? `檔案超過上傳上限（${Math.floor(maxBytes / 1024 ** 3)} GB），請選擇較小的影片。` : "";
  });
  $<HTMLSelectElement>("#transcriptionLanguageSelect").addEventListener("change", () => {
    state.importLanguage = languageSelectionFrom("import");
    updatePlaylistConfirmationOptions();
  });
  $<HTMLSelectElement>("#urlImportFolderSelect").addEventListener("change", updatePlaylistConfirmationOptions);
  $<HTMLSelectElement>("#importLanguageMode").addEventListener("change", () => {
    state.importLanguage = languageSelectionFrom("import");
    renderLanguagePicker("import", state.importLanguage);
  });
  $<HTMLButtonElement>("#addImportLanguageCandidateButton").addEventListener("click", addImportLanguageCandidate);
  $<HTMLSelectElement>("#processingLanguageSelect").addEventListener("change", () => {
    if (state.video && $<HTMLSelectElement>("#processingLanguageMode").value === "fixed") saveLanguageSelection();
  });
  $<HTMLSelectElement>("#processingLanguageMode").addEventListener("change", (event) => {
    if ((event.target as HTMLSelectElement).value === "candidates") {
      const current = state.video?.language?.ids || [];
      if (current.length < 2) {
        const fallback = [$<HTMLSelectElement>("#processingLanguageSelect").value, "en"].filter(
          (value, index, list) => value && list.indexOf(value) === index,
        );
        return saveLanguageSelection(fallback.slice(0, 2));
      }
    }
    saveLanguageSelection();
  });
  $<HTMLButtonElement>("#addLanguageCandidateButton").addEventListener("click", addLanguageCandidate);
  $<HTMLFormElement>("#fileUploadForm").addEventListener("submit", (event) => {
    event.preventDefault();
    uploadVideo(localYouTubeFile ?? $<HTMLInputElement>("#videoFileInput").files![0]);
  });
  $<HTMLButtonElement>("#cancelUrlImportButton").addEventListener("click", () => {
    state.uploadTargetId = null;
    $<HTMLDialogElement>("#videoUrlDialog").close();
  });
  $<HTMLButtonElement>("#closeAddVideoButton").addEventListener("click", () => {
    state.uploadTargetId = null;
    $<HTMLDialogElement>("#videoUrlDialog").close();
  });
  $<HTMLDialogElement>("#videoUrlDialog").addEventListener("cancel", (event) => {
    if ($<HTMLButtonElement>("#cancelUrlImportButton").disabled) event.preventDefault();
  });
  $<HTMLDialogElement>("#videoUrlDialog").addEventListener("close", () => {
    localYouTubeFile = null;
    cancelImportResolution();
    if (state.playlistImportPreview || state.playlistPreviewRequestUrl) discardPlaylistImportPreview();
    else state.playlistPreviewRequestToken += 1;
  });
  $<HTMLInputElement>("#videoUrlInput").addEventListener("input", () => {
    $<HTMLInputElement>("#processServerYouTube").checked = false;
    cancelImportResolution();
    clearImportFileOffer();
    const value = $<HTMLInputElement>("#videoUrlInput").value.trim();
    if (state.playlistPreviewRequestUrl && value !== state.playlistPreviewRequestUrl) {
      discardPlaylistImportPreview("播放清單網址已變更，舊預覽已取消；請重新預覽。");
    }
    updateUrlImportModeChoice();
  });
  $<HTMLSelectElement>("#urlImportModeSelect").addEventListener("change", () => {
    $<HTMLInputElement>("#processServerYouTube").checked = false;
    cancelImportResolution();
    clearImportFileOffer();
    if (state.playlistImportPreview || state.playlistPreviewRequestUrl) discardPlaylistImportPreview();
    updateUrlImportModeChoice();
  });
  $<HTMLInputElement>("#playlistSearchInput").addEventListener("input", filterPlaylistEntries);
  $<HTMLButtonElement>("#selectAllPlaylistEntriesButton").addEventListener("click", () => {
    if (state.playlistImportSubmitting) return;
    state.playlistEntryNodes.forEach(({ id, checkbox, node, selectable }: AppPlaylistEntryNode) => {
      if (!selectable || node.hidden) return;
      checkbox.checked = true;
      state.playlistSelectedIds.add(id);
    });
    updatePlaylistSelectionCount();
  });
  $<HTMLButtonElement>("#deselectAllPlaylistEntriesButton").addEventListener("click", () => {
    if (state.playlistImportSubmitting) return;
    state.playlistEntryNodes.forEach(({ id, checkbox }: AppPlaylistEntryNode) => {
      checkbox.checked = false;
      state.playlistSelectedIds.delete(id);
    });
    updatePlaylistSelectionCount();
  });
  $<HTMLButtonElement>("#cancelPlaylistPreviewButton").addEventListener("click", () => {
    if (state.playlistImportSubmitting) return;
    discardPlaylistImportPreview("已取消播放清單匯入；尚未建立影片或背景工作。");
  });
  $<HTMLButtonElement>("#importSelectedPlaylistButton").addEventListener("click", importSelectedPlaylistVideos);
  $<HTMLFormElement>("#videoUrlForm").addEventListener("submit", (event) => {
    event.preventDefault();
    importVideoFromUrl($<HTMLInputElement>("#videoUrlInput").value.trim());
  });
  $<HTMLButtonElement>("#placeholderUploadButton").addEventListener("click", () => showUrlImportDialog("file", state.video?.id || null));
  $<HTMLButtonElement>("#importTranscriptButton").addEventListener("click", () => $<HTMLInputElement>("#transcriptFileInput").click());
  $<HTMLInputElement>("#transcriptFileInput").addEventListener("change", (event) => importTranscript((event.target as HTMLInputElement).files![0]));
  $<HTMLButtonElement>("#transcribeButton").addEventListener("click", runTranscription);
  $<HTMLButtonElement>("#transcribeFromMenuButton").addEventListener("click", (event) => runTranscription(event.currentTarget));
  $<HTMLButtonElement>("#processVideoButton").addEventListener("click", startVideoProcessing);
  $<HTMLButtonElement>("#translateButton").addEventListener("click", runTranslation);
  $<HTMLInputElement>("#transcriptSearch").addEventListener("input", debounced(renderTranscript, 200));
  $<HTMLVideoElement>("#videoPlayer").addEventListener("timeupdate", updateAskTimeBadge);
  $<HTMLVideoElement>("#videoPlayer").addEventListener("loadedmetadata", async (event) => {
    const player = event.target as HTMLVideoElement;
    if (!state.video || !Number.isFinite(player.duration)) return;
    const durationMs = Math.round(player.duration * 1000);
    const { id: videoId, media_key: mediaKey } = state.video;
    const source = player.src;
    applySettings();
    const updateResume = window.VidoraUpdates ? await window.VidoraUpdates.restorePlayer(player) : false;
    if (state.video?.id !== videoId || state.video.media_key !== mediaKey || player.src !== source) return;
    if (player.dataset.resumeApplied !== videoId) {
      player.dataset.resumeApplied = videoId;
      const resumeMs = Number(state.video.last_played_ms || 0);
      if (!updateResume && resumeMs > 0 && resumeMs < durationMs - 1000) player.currentTime = resumeMs / 1000;
    }
    if (!videoPlayback?.restore) playbackProgress.ready();
    updateAskTimeBadge();
    if (Math.abs(durationMs - (state.video.duration_ms || 0)) < 100) return;
    state.video.duration_ms = durationMs;
    try {
      await request(`/api/videos/${state.video.id}`, {
        method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ duration_ms: durationMs }),
      });
    } catch { /* Playback should remain usable if metadata could not be saved. */ }
  });
  $<HTMLButtonElement>("#captionSettingsButton").addEventListener("click", () => toggleAskAiPanel(true, "style"));
  $<HTMLButtonElement>("#dockTabAsk").addEventListener("click", () => { selectDockTab("ask"); $<HTMLTextAreaElement>("#questionInput").focus({ preventScroll: true }); });
  $<HTMLButtonElement>("#dockTabStyle").addEventListener("click", () => selectDockTab("style"));
  $<HTMLButtonElement>("#chaptersButton").addEventListener("click", () => toggleAskAiPanel($("#studyView").classList.contains("assistant-collapsed") || ($("#chaptersCard").hidden as boolean), "chapters"));
  $<HTMLButtonElement>("#dockTabChapters").addEventListener("click", () => selectDockTab("chapters"));
  const dockTabs = [["#dockTabAsk", "ask"], ["#dockTabChapters", "chapters"], ["#dockTabStyle", "style"]];
  dockTabs.forEach(([id], index) => {
    $(id).addEventListener("keydown", (event) => {
      if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) return;
      event.preventDefault();
      const target = event.key === "Home" ? 0 : event.key === "End" ? dockTabs.length - 1
        : (index + (event.key === "ArrowRight" ? 1 : -1) + dockTabs.length) % dockTabs.length;
      selectDockTab(dockTabs[target][1]);
      $(dockTabs[target][0]).focus();
    });
  });
  $<HTMLButtonElement>("#settingsToggle").addEventListener("click", (event) => {
    const button = event.currentTarget as HTMLButtonElement;
    const expanded = button.getAttribute("aria-expanded") === "true";
    button.setAttribute("aria-expanded", String(!expanded));
    $<HTMLDivElement>("#settingsBody").hidden = expanded;
  });
  $<HTMLButtonElement>("#resetCaptionStyleButton").addEventListener("click", resetCaptionStyle);
  $<HTMLSelectElement>("#captionModeSelect").addEventListener("change", () => selectPlayerCaptionMode($<HTMLSelectElement>("#captionModeSelect").value));
  document.querySelectorAll<HTMLElement>("[data-caption-mode]").forEach((button) => button.addEventListener("click", () => {
    selectPlayerCaptionMode(button.dataset.captionMode!);
  }));
  $<HTMLButtonElement>("#captionFormatButton").addEventListener("click", () => {
    if (!state.video) return;
    // Presentation only: it must not download a file, touch the playhead, the
    // paused state or the volume (G06).
    const next = state.video.settings.caption_format === "ass" ? "vtt" : "ass";
    state.video.settings = { ...state.video.settings, caption_format: next };
    $<HTMLButtonElement>("#captionFormatButton").textContent = next.toUpperCase();
    applySettings();
    saveSettings();
    notify(captionPresentation().note);
  });
  $<HTMLButtonElement>("#favoriteButton").addEventListener("click", toggleFavorite);
  $<HTMLButtonElement>("#askAiToggleButton").addEventListener("click", () => {
    const open = !$("#studyView").classList.contains("assistant-collapsed");
    if (open && $("#assistantCard").hidden) {
      selectDockTab("ask");
      $<HTMLTextAreaElement>("#questionInput").focus({ preventScroll: true });
      return;
    }
    toggleAskAiPanel();
  });
  $<HTMLButtonElement>("#closeAskAiButton").addEventListener("click", () => toggleAskAiPanel(false));
  $<HTMLButtonElement>("#clearChatButton").addEventListener("click", clearChatHistory);
  $<HTMLButtonElement>("#removeFrameButton").addEventListener("click", () => clearAskSnapshot());
  $<HTMLInputElement>("#includeFrameInput").addEventListener("change", () => {
    if ($<HTMLInputElement>("#includeFrameInput").checked && !currentAskSnapshot()) clearAskFixedTime();
  });
  $<HTMLButtonElement>("#askTimeBadge").addEventListener("click", () => {
    const fixed = askFixedTime();
    if (fixed !== null) seekTo(fixed);
  });
  $<HTMLButtonElement>("#askResetTimeButton").addEventListener("click", () => clearAskFixedTime());
  $<HTMLButtonElement>("#newFolderButton").addEventListener("click", createFolder);
  $<HTMLButtonElement>("#activeFolderTab").addEventListener("click", async () => {
    if (!state.archived) return;
    libraryBrowsingRevision += 1;
    state.archived = false; state.currentFolderId = null;
    try { await refreshVideos(); } catch (error: unknown) { notify((error as Error).message); }
  });
  $<HTMLButtonElement>("#archivedFolderTab").addEventListener("click", async () => {
    if (state.archived) return;
    libraryBrowsingRevision += 1;
    state.archived = true; state.currentFolderId = null;
    try { await refreshVideos(); } catch (error: unknown) { notify((error as Error).message); }
  });
  const renderLibrarySearch = debounced(() => { renderFolderNav(); renderVideoNav(); }, 150);
  $<HTMLInputElement>("#librarySearch").addEventListener("input", (event) => {
    const value = (event.target as HTMLInputElement).value;
    if (state.search !== value) libraryBrowsingRevision += 1;
    state.search = value;
    renderLibrarySearch();
  });
  $<HTMLButtonElement>("#bulkMoveButton").addEventListener("click", moveSelectedVideos);
  $<HTMLButtonElement>("#clearVideoSelection").addEventListener("click", () => { state.selectedVideoIds.clear(); renderVideoNav(); });
  $<HTMLButtonElement>("#refreshLibraryButton").addEventListener("click", () => refreshVideos().catch((error: unknown) => notify((error as Error).message)));
  $<HTMLButtonElement>("#mobileLibraryButton").addEventListener("click", () => {
    const expanded = document.body.classList.toggle("library-open");
    $<HTMLButtonElement>("#mobileLibraryButton").setAttribute("aria-expanded", String(expanded));
  });
  $<HTMLButtonElement>("#sidebarToggleButton").addEventListener("click", toggleSidebar);
  bindPanelResize($<HTMLDivElement>("#sidebarResizeHandle"), (clientX: number) => {
    if (document.body.classList.contains("sidebar-collapsed") || window.matchMedia("(max-width: 860px)").matches) return;
    const width = Math.max(250, Math.min(420, clientX));
    $<HTMLDivElement>("#appShell").style.setProperty("--sidebar-width", `${width}px`);
    $<HTMLDivElement>("#sidebarResizeHandle").setAttribute("aria-valuenow", String(Math.round(width)));
  });
  bindPanelResize($<HTMLDivElement>("#assistantResizeHandle"), (clientX: number) => {
    const maxWidth = Math.min(620, window.innerWidth * 0.48);
    const width = Math.max(320, Math.min(maxWidth, window.innerWidth - clientX));
    $<HTMLDivElement>("#appShell").style.setProperty("--assistant-width", `${width}px`);
    const handle = $<HTMLDivElement>("#assistantResizeHandle");
    // The separator says how far it may go, so a screen reader hears the
    // same limits the pointer does.
    handle.setAttribute("aria-valuemin", "320");
    handle.setAttribute("aria-valuemax", String(Math.round(maxWidth)));
    handle.setAttribute("aria-valuenow", String(Math.round(width)));
  }, true);
  $<HTMLButtonElement>("#moreActionsButton").addEventListener("click", () => {
    const menu = $<HTMLDivElement>("#videoActionsMenu");
    menu.hidden = !menu.hidden;
    $<HTMLButtonElement>("#moreActionsButton").setAttribute("aria-expanded", String(!menu.hidden));
  });
  const closeActionsMenu = (restoreFocus = false) => {
    $<HTMLDivElement>("#videoActionsMenu").hidden = true;
    $<HTMLButtonElement>("#moreActionsButton").setAttribute("aria-expanded", "false");
    if (restoreFocus) $<HTMLButtonElement>("#moreActionsButton").focus();
  };
  // Choosing an action closes the menu; the entries that work inside it (export formats, language candidates) stay open.
  $<HTMLDivElement>("#videoActionsMenu").addEventListener("click", (event) => {
    const item = (event.target as Element).closest<HTMLElement & { disabled?: boolean }>("button, a");
    if (!item || item.disabled || item.id === "exportMenuButton" || item.closest("#languageCandidateRow")) return;
    closeActionsMenu();
  });
  [$<HTMLDivElement>("#videoActionsMenu"), $<HTMLButtonElement>("#moreActionsButton")].forEach((node) => node.addEventListener("keydown", (event) => {
    if ((event as KeyboardEvent).key !== "Escape" || $<HTMLDivElement>("#videoActionsMenu").hidden) return;
    event.preventDefault();
    closeActionsMenu(true);
  }));
  // The dock floats over the page at narrow widths, so Esc dismisses it there (in the question field Esc keeps its own meaning).
  $("#assistantPanel").addEventListener("keydown", (event) => {
    if (event.key !== "Escape" || (event.target as HTMLElement).id === "questionInput") return;
    if (window.matchMedia("(max-width: 1180px)").matches) { event.preventDefault(); toggleAskAiPanel(false); }
  });
  $<HTMLButtonElement>("#renameVideoButton").addEventListener("click", () => {
    const video = state.video;
    if (!video) return;
    openWorkspaceName({
      title: "重新命名影片", label: "影片名稱", initialValue: video.title, maxLength: 240, submitLabel: "儲存名稱",
      isCurrent: () => state.video?.id === video.id,
      async save(title) {
        if (title === video.title) return;
        await updateVideo({ title }, "影片名稱已更新", { inlineError: true });
        if (state.video?.id === video.id) renderVideoTitle();
      },
    });
  });
  $<HTMLSelectElement>("#moveVideoFolderSelect").addEventListener("change", async (event) => {
    if (!state.video || !(event.target as HTMLSelectElement).value || (event.target as HTMLSelectElement).value === state.video.folder_id) return;
    const videoId = state.video.id;
    try {
      await updateVideo({ folder_id: (event.target as HTMLSelectElement).value }, "影片已移至新資料夾");
      state.currentFolderId = (event.target as HTMLSelectElement).value;
      await refreshVideos(videoId);
    } catch { (event.target as HTMLSelectElement).value = state.video!.folder_id!; }
  });
  $<HTMLButtonElement>("#refetchVideoButton").addEventListener("click", async () => {
    const video = state.video;
    if (!video?.source_url) return;
    const { source_url: sourceUrl, current_subtitle_revision: revision } = video;
    if (!await confirmWorkspaceAction(
      "重新取得影片？", "將從原始網址重新下載，並清除既有字幕與摘要。", "重新取得", true,
    )) return;
    if (!isViewingVideo(video.id) || state.video?.source_url !== sourceUrl
      || state.video.current_subtitle_revision !== revision) return;
    try {
      const result = await request<AppVideoResponse>(`/api/videos/${video.id}/refetch`, { method: "POST" });
      await refreshLibraryInBackground(result.video.id, () => false);
      notify("影片已重新取得");
    } catch (error: unknown) { notify((error as Error).message); }
  });
  // Let the viewer confirm the review cost in the reading dialog before queueing.
  $<HTMLButtonElement>("#generateSummaryButton").addEventListener("click", openReading);
  $<HTMLButtonElement>("#editTranscriptButton").addEventListener("click", () => {
    if (!activeSegments().length) { $<HTMLButtonElement>("#importTranscriptButton").click(); return; }
    openSubtitleEditor($<HTMLButtonElement>("#editTranscriptButton"));
    state.editingSegmentId = activeSegments()[0].id;
    renderTranscript();
    $<HTMLDivElement>("#transcriptList").scrollIntoView({ behavior: "smooth", block: "start" });
  });
  $<HTMLButtonElement>("#subtitleEditorButton").addEventListener("click", () => openSubtitleEditor($<HTMLButtonElement>("#subtitleEditorButton")));
  $<HTMLButtonElement>("#closeSubtitleEditorButton").addEventListener("click", () => closeDialogById("#subtitleEditorDialog"));
  $<HTMLButtonElement>("#importTranscriptMenuButton").addEventListener("click", () => {
    if (!state.video) return notify("請先開啟影片");
    openSubtitleEditor($<HTMLButtonElement>("#importTranscriptMenuButton"));
    $<HTMLInputElement>("#transcriptFileInput").click();
  });
  $<HTMLButtonElement>("#translateMenuButton").addEventListener("click", () => runTranslation($<HTMLButtonElement>("#translateMenuButton")));
  $<HTMLButtonElement>("#batchEditMenuButton").addEventListener("click", () => openBatchEdit($<HTMLButtonElement>("#batchEditMenuButton")));
  $<HTMLButtonElement>("#subtitleRevisionMenuButton").addEventListener("click", () => openRevisions($<HTMLButtonElement>("#subtitleRevisionMenuButton")));
  $<HTMLButtonElement>("#exportMenuButton").addEventListener("click", (event) => {
    event.stopPropagation();
    const menu = $<HTMLDivElement>("#exportMenu");
    menu.hidden = !menu.hidden;
    $<HTMLButtonElement>("#exportMenuButton").setAttribute("aria-expanded", String(!menu.hidden));
  });
  $<HTMLButtonElement>("#embedCaptionsButton").addEventListener("click", () => openCaptionOutput("embed"));
  $<HTMLInputElement>("#librarySearch").addEventListener("input", (event) => {
    state.search = (event.target as HTMLInputElement).value;
    clearTimeout(state.searchTimer!);
    state.searchTimer = setTimeout(() => {
      refreshVideos(undefined, { saveProgress: false }).catch((error: unknown) => notify((error as Error).message));
    }, 220);
  });
  $<HTMLInputElement>("#librarySearch").addEventListener("search", () => {
    clearTimeout(state.searchTimer!);
    refreshVideos(undefined, { saveProgress: false }).catch((error: unknown) => notify((error as Error).message));
  });
  $<HTMLButtonElement>("#clearTagFilterButton").addEventListener("click", () => {
    if (state.tags.length) libraryBrowsingRevision += 1;
    state.tags = [];
    refreshVideos(undefined, { saveProgress: false }).catch((error: unknown) => notify((error as Error).message));
  });
  $<HTMLInputElement>("#tagInput").addEventListener("keydown", (event) => {
    if (event.isComposing) return;
    if (event.key === "Enter" || event.key === ",") {
      event.preventDefault();
      commitTagInput();
    } else if (event.key === "Backspace" && !(event.target as HTMLInputElement).value) {
      const tags = videoTags(state.video);
      if (tags.length) saveVideoTags(tags.slice(0, -1));
    }
  });
  $<HTMLInputElement>("#tagInput").addEventListener("blur", () => {
    if ($<HTMLInputElement>("#tagInput").value.trim()) commitTagInput();
  });
  document.querySelectorAll("[data-open-job-center]").forEach((button) => {
    button.addEventListener("click", () => openJobCenter());
  });
  $<HTMLButtonElement>("#splitLongButton").addEventListener("click", splitLongCues);
  $<HTMLButtonElement>("#batchEditButton").addEventListener("click", () => openBatchEdit());
  $<HTMLButtonElement>("#subtitleRevisionButton").addEventListener("click", () => openRevisions());
  $<HTMLButtonElement>("#subtitleLayoutButton").addEventListener("click", openSubtitleLayoutDialog);
  $<HTMLButtonElement>("#closeSubtitleLayoutButton").addEventListener("click", () => closeDialogById("#subtitleLayoutDialog"));
  $<HTMLButtonElement>("#previewSubtitleLayoutButton").addEventListener("click", previewSubtitleLayout);
  $<HTMLButtonElement>("#restoreSubtitleLayoutButton").addEventListener("click", () => restoreSubtitleLayout());
  $<HTMLFormElement>("#subtitleLayoutForm").addEventListener("submit", applySubtitleLayout);
  $<HTMLButtonElement>("#closeBatchEditButton").addEventListener("click", () => closeDialogById("#batchEditDialog"));
  $<HTMLButtonElement>("#closeRevisionButton").addEventListener("click", () => closeDialogById("#revisionDialog"));
  $<HTMLButtonElement>("#previewBatchEditButton").addEventListener("click", () => previewBatchEdit());
  $<HTMLFormElement>("#batchEditForm").addEventListener("submit", (event) => {
    event.preventDefault();
    applyBatchEdit();
  });
  $<HTMLInputElement>("#batchFind").addEventListener("keydown", (event) => {
    if (event.key === "Enter") {
      event.preventDefault();
      previewBatchEdit();
    }
  });
  $<HTMLButtonElement>("#exportCaptionsJobButton").addEventListener("click", () => openCaptionOutput("export"));
  $<HTMLButtonElement>("#closeTranslationPreviewButton").addEventListener("click", () => closeDialogById("#translationPreviewDialog"));
  $<HTMLButtonElement>("#cancelTranslationPreviewButton").addEventListener("click", () => closeDialogById("#translationPreviewDialog"));
  $<HTMLButtonElement>("#applyTranslationPreviewButton").addEventListener("click", applyTranslationPreview);
  $<HTMLButtonElement>("#closeCaptionOutputButton").addEventListener("click", () => closeDialogById("#captionOutputDialog"));
  $<HTMLButtonElement>("#cancelCaptionOutputButton").addEventListener("click", () => closeDialogById("#captionOutputDialog"));
  $<HTMLSelectElement>("#captionOutputFormat").addEventListener("change", renderCaptionOutputNote);
  $<HTMLFormElement>("#captionOutputForm").addEventListener("submit", (event) => {
    event.preventDefault();
    submitCaptionOutput();
  });
  $<HTMLButtonElement>("#openLexiconButton").addEventListener("click", () => openLexicon());
  $<HTMLButtonElement>("#closeLexiconButton").addEventListener("click", () => closeDialogById("#lexiconDialog"));
  $<HTMLButtonElement>("#addLexiconButton").addEventListener("click", addLexiconEntry);
  $<HTMLInputElement>("#lexiconTarget").addEventListener("keydown", (event) => {
    if (event.key === "Enter") {
      event.preventDefault();
      addLexiconEntry();
    }
  });
  $<HTMLFormElement>("#lexiconForm").addEventListener("submit", (event) => {
    event.preventDefault();
    saveLexicon();
  });
  $<HTMLButtonElement>("#openCorrectionLexiconButton").addEventListener("click", () => openCorrectionLexicon());
  $<HTMLButtonElement>("#closeCorrectionLexiconButton").addEventListener("click", closeCorrectionLexicon);
  $<HTMLButtonElement>("#addCorrectionRuleButton").addEventListener("click", addCorrectionRule);
  $<HTMLButtonElement>("#discardCorrectionDraftButton").addEventListener("click", discardCorrectionDraft);
  ["#correctionSource", "#correctionTarget"].forEach((selector) => {
    $(selector).addEventListener("keydown", (event) => {
      if (event.key === "Enter") {
        event.preventDefault();
        addCorrectionRule();
      }
    });
  });
  $<HTMLFormElement>("#correctionLexiconForm").addEventListener("submit", (event) => {
    event.preventDefault();
    saveCorrectionLexicon();
  });
  $<HTMLDialogElement>("#correctionLexiconDialog").addEventListener("cancel", (event) => {
    event.preventDefault();
    void closeCorrectionLexicon();
  });
  $<HTMLButtonElement>("#refreshJobsButton").addEventListener("click", () => refreshJobs());
  $<HTMLButtonElement>("#closeJobCenterButton").addEventListener("click", closeJobCenter);
  $<HTMLDialogElement>("#jobCenterDialog").addEventListener("close", () => {
    clearVisibleInterval(state.jobCenterTimer);
    state.jobCenterTimer = null;
  });
  $<HTMLButtonElement>("#closeFolderDialogButton").addEventListener("click", () => closeDialogById("#folderDialog"));
  $<HTMLFormElement>("#folderForm").addEventListener("submit", (event) => {
    event.preventDefault();
    const folder = currentFolderDialogFolder();
    if (!folder) return folderDialogError("找不到這個資料夾。");
    const name = collapseSpaces($<HTMLInputElement>("#folderNameInput").value);
    if (!name) return folderDialogError("請輸入資料夾名稱。");
    if (name === folder.name) return $<HTMLDialogElement>("#folderDialog").close();
    updateFolder(folder.id, { name }, "資料夾名稱已更新");
  });
  $<HTMLButtonElement>("#folderArchiveButton").addEventListener("click", async () => {
    const folder = currentFolderDialogFolder();
    if (!folder) return folderDialogError("找不到這個資料夾。");
    if (!await confirmWorkspaceAction(
      `封存「${folder.name}」？`, "資料夾中的影片會移到已封存清單。", "封存資料夾",
    ) || currentFolderDialogFolder()?.id !== folder.id) return;
    updateFolder(folder.id, { archived: true }, "資料夾已封存", () => {
      state.archived = true;
      state.currentFolderId = null;
    });
  });
  $<HTMLButtonElement>("#folderRestoreButton").addEventListener("click", () => {
    const folder = currentFolderDialogFolder();
    if (!folder) return folderDialogError("找不到這個資料夾。");
    updateFolder(folder.id, { archived: false }, "資料夾已還原", () => {
      state.archived = false;
      state.currentFolderId = folder.id;
      saveLibrarySelection();
    });
  });
  $<HTMLButtonElement>("#folderDeleteButton").addEventListener("click", () => {
    const folder = currentFolderDialogFolder();
    if (folder) deleteFolder(folder);
  });
  $<HTMLButtonElement>("#openShortcutsButton").addEventListener("click", () => openDialogById("#shortcutsDialog", $<HTMLButtonElement>("#openShortcutsButton")));
  $<HTMLButtonElement>("#readingButton").addEventListener("click", openReading);
  $<HTMLButtonElement>("#readingButton").title = "閱讀摘要與逐字稿";
  $<HTMLButtonElement>("#readingGenerateButton").addEventListener("click", generateReading);
  $<HTMLButtonElement>("#closeReadingButton").addEventListener("click", () => closeDialogById("#readingDialog"));
  $<HTMLDialogElement>("#readingDialog").addEventListener("close", () => {
    if (!$<HTMLDialogElement>("#readingDialog").open) {
      resetReadingCloudVoices();
      readingSavedEnabled = false;
      readingSavedSession?.setTarget(undefined);
      readingCloudAudio?.stop();
    }
  });
  $<HTMLSelectElement>("#readingCloudProvider").addEventListener("change", changeReadingCloudProvider);
  $<HTMLSelectElement>("#readingCloudVoice").addEventListener("change", (event) => {
    if ($<HTMLSelectElement>("#readingCloudProvider").value === "elevenlabs") {
      readingElevenLabsVoice = (event.currentTarget as HTMLSelectElement).value;
    }
    renderReadingCloud();
  });
  $<HTMLButtonElement>("#readingVoiceSettingsButton").addEventListener("click", (event) => {
    void openReadingVoiceSettings(event.currentTarget as HTMLButtonElement);
  });
  $<HTMLButtonElement>("#closeReadingVoiceSettingsButton").addEventListener("click", () => closeDialogById("#readingVoiceSettingsDialog"));
  $<HTMLDialogElement>("#readingVoiceSettingsDialog").addEventListener("close", () => {
    readingVoiceSettingsRequest?.abort();
  });
  $<HTMLButtonElement>("#readingCloudToggle").addEventListener("click", toggleReadingCloud);
  $<HTMLButtonElement>("#readingCloudStop").addEventListener("click", () => {
    readingSavedSession?.cancelAutoplay();
    readingCloudAudio?.stop();
  });
  window.addEventListener("pagehide", () => readingCloudAudio?.stop());
  $<HTMLButtonElement>("#closeShortcutsButton").addEventListener("click", () => closeDialogById("#shortcutsDialog"));
  $<HTMLButtonElement>("#copyReadingButton").addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText(state.activeReadingBody || $("#readingContent").textContent);
      notify("已複製原始內容");
    } catch { notify("瀏覽器未授權剪貼簿存取"); }
  });
  $<HTMLButtonElement>("#refreshFrameButton").addEventListener("click", () => {
    try { captureFrame(); notify(`已擷取 ${$<HTMLButtonElement>("#askTimeBadge").textContent} 的畫面`); }
    catch (error: unknown) { notify((error as Error).message); }
  });
  $<HTMLTextAreaElement>("#questionInput").addEventListener("keydown", (event) => {
    const input = $<HTMLTextAreaElement>("#questionInput");
    // While a Chinese input method is composing, every key belongs to it. The
    // arrow keys move the caret inside the composition, and the enter key
    // confirms the candidate, so none of them may reach the panel.
    if (event.isComposing || event.keyCode === 229) return;
    if (event.key === "Enter" && !event.shiftKey) {
      event.preventDefault(); $<HTMLFormElement>("#askForm").requestSubmit();
      return;
    }
    if (event.key === "Escape") {
      event.preventDefault();
      if (state.activeGenerationId) stopGeneration();
      else { $<HTMLTextAreaElement>("#questionInput").value = ""; state.promptIndex = -1; }
      return;
    }
    // The arrow keys walk back through earlier questions, but only when the
    // caret is not moving through a multi-line text of its own.
    if (event.key === "ArrowUp" && !event.shiftKey && !event.altKey && !event.ctrlKey
      && !event.metaKey && caretCanMove(input)) {
      event.preventDefault();
      recallPrompt(-1);
      return;
    }
    if (event.key === "ArrowDown" && !event.shiftKey && !event.altKey && !event.ctrlKey
      && !event.metaKey && caretCanMove(input)) {
      event.preventDefault();
      recallPrompt(1);
    }
  });
  $<HTMLTextAreaElement>("#questionInput").addEventListener("input", () => {
    if (state.promptIndex !== -1) state.promptIndex = -1;
  });
  $<HTMLButtonElement>("#stopGenerationButton").addEventListener("click", () => stopGeneration());
  $<HTMLButtonElement>("#logoutButton").addEventListener("click", () => signOut(false));
  $<HTMLButtonElement>("#securityButton").addEventListener("click", (event) => {
    openSecurityDialog(event.currentTarget as HTMLElement | null).catch((error: unknown) => notify((error as Error).message));
  });
  $<HTMLButtonElement>("#closeSecurityButton").addEventListener("click", () => closeDialogById("#securityDialog"));
  $<HTMLButtonElement>("#revokeOtherSessionsButton").addEventListener("click", () => revokeOtherSessions());
  $<HTMLUListElement>("#userSessionsList").addEventListener("click", (event) => {
    const button = (event.target as Element).closest<HTMLElement>("[data-revoke-session]");
    if (button) revokeUserSession(button.dataset.revokeSession!);
  });
  $<HTMLButtonElement>("#logoutEverywhereButton").addEventListener("click", () => {
    void signOut(true);
  });
  document.addEventListener("keydown", handleShortcuts);
  document.addEventListener("click", (event) => {
    // A control can be detached by its handler; the original path still marks an inside click.
    const clickedDock = event.composedPath?.().some((node) => node === $("#assistantPanel")
      || node === $<HTMLButtonElement>("#askAiToggleButton") || node === $<HTMLButtonElement>("#chaptersButton"));
    if (document.body.classList.contains("ask-ai-open")
      && window.matchMedia("(max-width: 1180px)").matches && !clickedDock
      && !(event.target as Element).closest(".assistant-column, #askAiToggleButton, #chaptersButton")) {
      toggleAskAiPanel(false);
    }
    if (document.body.classList.contains("library-open") && !(event.target as Element).closest(".sidebar, #mobileLibraryButton")) {
      document.body.classList.remove("library-open");
      $<HTMLButtonElement>("#mobileLibraryButton").setAttribute("aria-expanded", "false");
    }
    if (!(event.target as Element).closest(".actions-menu-wrap, .video-actions-menu")) {
      $<HTMLDivElement>("#videoActionsMenu").hidden = true;
      $<HTMLButtonElement>("#moreActionsButton").setAttribute("aria-expanded", "false");
    }
  });
  $<HTMLButtonElement>("#glossaryToggleButton").addEventListener("click", () => {
    $<HTMLDivElement>("#glossaryPanel").hidden = !$<HTMLDivElement>("#glossaryPanel").hidden;
  });
  $<HTMLButtonElement>("#addGlossaryButton").addEventListener("click", async () => {
    const source = $<HTMLInputElement>("#glossarySource").value.trim();
    const target = $<HTMLInputElement>("#glossaryTarget").value.trim();
    if (!source || !target) return notify("請輸入原文與對應譯名");
    await updateGlossary(-1, { source, target });
    $<HTMLInputElement>("#glossarySource").value = "";
    $<HTMLInputElement>("#glossaryTarget").value = "";
  });
  $<HTMLFormElement>("#askForm").addEventListener("submit", (event) => {
    event.preventDefault();
    const input = $<HTMLTextAreaElement>("#questionInput");
    const question = input.value;
    input.value = "";
    askQuestion(question);
  });
  document.querySelectorAll<HTMLElement>("[data-question]").forEach((button) => {
    button.addEventListener("click", () => askQuestion(button.dataset.question));
  });
  $<HTMLDivElement>("#exportMenu").querySelectorAll<HTMLElement>("[data-format]").forEach((link) => {
    link.addEventListener("click", (event) => {
      event.preventDefault();
      $<HTMLDivElement>("#exportMenu").hidden = true;
      $<HTMLButtonElement>("#exportMenuButton").setAttribute("aria-expanded", "false");
      $<HTMLDivElement>("#videoActionsMenu").hidden = true;
      $<HTMLButtonElement>("#moreActionsButton").setAttribute("aria-expanded", "false");
      downloadExport(link.dataset.format!);
    });
  });
  document.addEventListener("click", (event) => {
    if (!(event.target as Element).closest(".export-menu-wrap")) {
      $<HTMLDivElement>("#exportMenu").hidden = true;
      $<HTMLButtonElement>("#exportMenuButton").setAttribute("aria-expanded", "false");
    }
  });
  $<HTMLButtonElement>("#deleteVideoButton").addEventListener("click", async () => {
    const video = state.video;
    if (!video || !await confirmWorkspaceAction(
      "刪除影片？", `將刪除「${video.title}」與它的字幕。`, "刪除影片", true,
    ) || !isViewingVideo(video.id)) return;
    try {
      await request(`/api/videos/${video.id}`, { method: "DELETE" });
      if (isViewingVideo(video.id)) clearOpenVideo();
      await refreshLibraryInBackground();
      notify("影片已刪除");
    } catch (error: unknown) {
      notify((error as Error).message);
    }
  });
}

function deviceSummary(device: AppDeviceSummary | null | undefined) {
  const browser = device?.browser || "未知瀏覽器";
  const version = device?.version ? ` ${device.version}` : "";
  const platform = device?.os || "未知系統";
  return `${browser}${version} · ${platform}`;
}

function sessionMetaLine(item: AppUserSession) {
  const location = item.location?.label || "位置未知";
  const address = item.ip_address || "IP 未記錄";
  return `${address} · ${location}`;
}

function sessionListItem(item: AppUserSession) {
  const row = document.createElement("li");
  row.className = "security-item";
  const main = document.createElement("div");
  main.className = "security-item-main";
  const title = document.createElement("strong");
  title.textContent = deviceSummary(item.device);
  if (item.current) {
    const badge = document.createElement("span");
    badge.className = "security-badge";
    badge.textContent = "目前裝置";
    title.append(" ", badge);
  }
  const meta = document.createElement("span");
  meta.textContent = sessionMetaLine(item);
  const activity = document.createElement("span");
  const seen = formatRelativeDate(item.last_active_at);
  window.VidoraTime.watch(activity, () => {
    activity.textContent = `最近活動：${seen || "未知"} · 登入時間：${window.VidoraTime.format(item.created_at, { withZone: true })}`;
  });
  main.append(title, meta, activity);
  row.append(main);
  if (!item.current) {
    const revoke = document.createElement("button");
    revoke.type = "button";
    revoke.className = "text-button";
    revoke.dataset.revokeSession = item.jti;
    revoke.textContent = "登出";
    row.append(revoke);
  }
  return row;
}

const LOGIN_ACTIVITY_FLAGS: Record<string, string> = {
  new_device: "新裝置",
  new_network: "新來源網段",
  impossible_travel: "地理位置異常",
  many_ips: "多個來源 IP",
  repeated_failures: "連續登入失敗",
};
const LOGIN_ACTIVITY_REASONS: Record<string, string> = {
  not_allowed: "帳號未獲授權",
  share_not_allowed: "帳號未獲授權存取此分享",
  unverified_email: "電子郵件未驗證",
};

function loginActivityItem(item: AppLoginActivity) {
  const row = document.createElement("li");
  row.className = "security-item";
  if (item.risk === "high") row.classList.add("security-risk-high");
  else if (item.risk === "warning") row.classList.add("security-risk-warning");
  const main = document.createElement("div");
  main.className = "security-item-main";
  const title = document.createElement("strong");
  title.textContent = item.status === "success" ? "登入成功" : "登入失敗";
  if (item.risk !== "normal") {
    const badge = document.createElement("span");
    badge.className = `security-badge security-risk-badge ${item.risk === "high" ? "is-high" : "is-warning"}`;
    badge.textContent = item.risk === "high" ? "高風險" : "請留意";
    title.append(" ", badge);
  }
  const device = document.createElement("span");
  device.textContent = `${deviceSummary(item.device)} · ${item.ip_address || "IP 未記錄"} · ${item.location?.label || "位置未知"}`;
  const when = document.createElement("span");
  window.VidoraTime.watch(when, () => { when.textContent = window.VidoraTime.format(item.created_at, { withZone: true }); });
  const flags = Array.isArray(item.flags) ? item.flags.filter((flag: string) => LOGIN_ACTIVITY_FLAGS[flag]) : [];
  if (item.status === "failed" && item.reason) {
    const reason = document.createElement("span");
    reason.textContent = `原因：${LOGIN_ACTIVITY_REASONS[item.reason] || item.reason}`;
    main.append(title, device, when, reason);
  } else {
    main.append(title, device, when);
  }
  if (flags.length) {
    const tags = document.createElement("span");
    tags.className = "security-flags";
    flags.forEach((flag: string) => {
      const tag = document.createElement("span");
      tag.className = "security-flag";
      tag.textContent = LOGIN_ACTIVITY_FLAGS[flag];
      tags.append(tag);
    });
    main.append(tags);
  }
  row.append(main);
  return row;
}

function renderLoginActivity(events: AppLoginActivity[]) {
  const list = $<HTMLUListElement>("#loginActivityList");
  list.replaceChildren();
  if (!events.length) {
    const empty = document.createElement("li");
    empty.className = "security-empty";
    empty.textContent = "最近 30 天沒有登入紀錄。";
    list.append(empty);
  } else {
    events.forEach((item: AppLoginActivity) => list.append(loginActivityItem(item)));
  }
}

async function loadLoginActivity() {
  const list = $<HTMLUListElement>("#loginActivityList");
  list.setAttribute("aria-busy", "true");
  $<HTMLParagraphElement>("#loginActivityStatus").textContent = "正在載入登入活動…";
  try {
    const payload = await request<AppLoginActivityList>("/api/user/login-activity");
    renderLoginActivity(payload.events || []);
    $<HTMLParagraphElement>("#loginActivityStatus").textContent = "";
  } catch (error: unknown) {
    $<HTMLParagraphElement>("#loginActivityStatus").textContent = (error as Error).message;
  } finally {
    list.setAttribute("aria-busy", "false");
  }
}

function renderUserSessions(sessions: AppUserSession[]) {
  const list = $<HTMLUListElement>("#userSessionsList");
  list.replaceChildren();
  if (!sessions.length) {
    const empty = document.createElement("li");
    empty.className = "security-empty";
    empty.textContent = "目前沒有其他已登入的裝置。";
    list.append(empty);
  } else {
    sessions.forEach((item: AppUserSession) => list.append(sessionListItem(item)));
  }
  $<HTMLButtonElement>("#revokeOtherSessionsButton").disabled = sessions.filter((item: AppUserSession) => !item.current).length === 0;
}

async function loadUserSessions() {
  const list = $<HTMLUListElement>("#userSessionsList");
  list.setAttribute("aria-busy", "true");
  $<HTMLParagraphElement>("#securityStatus").textContent = "正在載入已登入的裝置…";
  try {
    const payload = await request<AppUserSessionList>("/api/user/sessions");
    renderUserSessions(payload.sessions || []);
    $<HTMLParagraphElement>("#securityStatus").textContent = "";
  } catch (error: unknown) {
    $<HTMLParagraphElement>("#securityStatus").textContent = (error as Error).message;
  } finally {
    list.setAttribute("aria-busy", "false");
  }
}

async function openSecurityDialog(opener: HTMLElement | null) {
  openDialogById("#securityDialog", opener);
  await Promise.all([loadUserSessions(), loadLoginActivity()]);
}

async function revokeOtherSessions() {
  const button = $<HTMLButtonElement>("#revokeOtherSessionsButton");
  if (button.disabled || !await confirmWorkspaceAction(
    "登出其他裝置？", "其他瀏覽器開啟的 Vidora 需要重新登入。", "登出其他裝置", true,
  ) || button.disabled) return;
  button.disabled = true;
  try {
    const payload = await request<AppRevokeResult>("/api/user/sessions/revoke-others", { method: "POST" });
    notify(payload.revoked ? `已登出 ${payload.revoked} 個其他裝置` : "沒有其他需要登出的裝置");
    await loadUserSessions();
  } catch (error: unknown) {
    notify((error as Error).message);
    button.disabled = false;
  }
}

async function revokeUserSession(jti: string) {
  if (!await confirmWorkspaceAction(
    "登出這個裝置？", "該裝置需要重新登入才能繼續使用。", "登出裝置", true,
  )) return;
  try {
    await request(`/api/user/sessions/${encodeURIComponent(jti)}`, { method: "DELETE" });
    notify("裝置已登出");
    await loadUserSessions();
  } catch (error: unknown) {
    notify((error as Error).message);
  }
}

let signingOut = false;
let skipLogoutUnloadPrompt = false;

async function signOut(everywhere: boolean) {
  if (signingOut) return;
  signingOut = true;
  try {
    const dirty = chapterController.hasDraft();
    const label = everywhere ? "登出所有裝置" : "登出";
    const message = [
      everywhere ? "目前在其他瀏覽器開啟的 Vidora 也需要重新登入，所有 API 金鑰與已授權的 AI 工具也會失效，需要重新設定。" : "",
      dirty ? "小節編修尚未儲存，登出會放棄這些變更。" : "",
    ].filter(Boolean).join("\n");
    if ((dirty || everywhere) && !await confirmWorkspaceAction(
      `${label}？`, message, label, true,
    )) return;
    await request(`/auth/logout${everywhere ? "?all=1" : ""}`, { method: "POST" });
    skipLogoutUnloadPrompt = true;
    window.location.reload();
  } catch (error: unknown) {
    skipLogoutUnloadPrompt = false;
    notify((error as Error).message);
  } finally {
    signingOut = false;
  }
}

async function openVideoFromHash() {
  const videoId = currentHashVideoId();
  if (!videoId) return false;
  try {
    const payload = await request<AppVideoResponse>(`/api/videos/${videoId}`);
    const video = payload.video;
    state.archived = Boolean(video.folder_archived);
    state.currentFolderId = video.folder_id || null;
    await refreshVideos(video.id);
    return true;
  } catch (error: unknown) {
    if (window.VidoraUpdates?.isTransientError(error)) {
      window.VidoraUpdates.noteUnavailable();
      throw error;
    }
    // Unknown, deleted or someone else's video: say nothing about which one it is.
    notify("找不到連結中的影片，可能已被刪除或不在你的媒體庫");
    window.history.replaceState(null, "", window.location.pathname + window.location.search);
    return false;
  }
}

window.addEventListener("beforeunload", (event) => {
  if (skipLogoutUnloadPrompt) {
    skipLogoutUnloadPrompt = false;
    return;
  }
  if (!chapterController.hasDraft() && !hasWorkspaceNameDraft()) return;
  event.preventDefault();
  event.returnValue = "";
});
window.addEventListener("hashchange", () => {
  settleWorkspaceConfirmation(false);
  const videoId = currentHashVideoId();
  if (!videoId || videoId === state.video?.id) return;
  openVideo(videoId).catch((error: unknown) => notify((error as Error).message));
});

(window as unknown as AppSharingWindow).VidoraSharing?.init({
  request, getVideo: () => state.video, openDialog, closeDialog, dialog: $<HTMLDialogElement>("#shareManagerDialog"),
  getFolder: () => state.archived ? null : state.activeFolders.find((folder: AppFolder) => folder.id === state.currentFolderId),
});
wireEvents();
/** Keep the page, the service information and the running build in agreement (G01). */
function renderBuildInfo() {
  const version = state.config.version || "";
  const commit = state.config.build_commit || "";
  const footer = $(".app-version");
  if (footer && version) {
    footer.textContent = `v${version}`;
    footer.setAttribute("aria-label", `Vidora 版本 ${version}${commit ? `，建置 ${commit}` : ""}`);
  }
  if (footer) footer.title = commit ? `建置 ${commit}` : "未提供建置 commit";
}

// app.js 與 admin.js 各自載入不同頁面，這個名稱在兩個頁面都是全域入口；
// TypeScript 只看得到同一個全域作用域，因此在此明確標示重複宣告是刻意的。
// @ts-expect-error 與 admin.ts 的同名函式共存（兩者不會同時載入）
async function bootstrap() {
  try {
    state.session = await request<AppSession>("/api/session");
    $<HTMLAnchorElement>("#adminNavLink").hidden = !state.session.authenticated || !state.session.admin_role;
    if (!state.session.authenticated) {
      $("#authGate").hidden = false;
      $<HTMLDivElement>("#appShell").hidden = true;
      return;
    }
    state.config = await request<AppConfig>("/api/config");
    try {
      const catalogue = await request<AppLanguageCatalogue>("/api/languages");
      state.languages = catalogue.languages || [];
      state.languageMaxCandidates = catalogue.max_candidates || 4;
    } catch { /* the built-in short list keeps the pickers usable */ }
    renderLanguageOptions();
    renderLanguagePicker("import", state.importLanguage);
    // The style controls come from the schema the server just sent (G07).
    renderCaptionStylePanel();
    renderBuildInfo();
    $<HTMLDivElement>("#appShell").hidden = false;
    $("#authGate").hidden = true;
    renderSession();
    const authError = new URLSearchParams(window.location.search).get("auth_error");
    if (authError) notify(authError === "cancelled" ? "已取消 Google 登入" : "Google 登入未完成");
    if (!await openVideoFromHash() && !await restoreLibrarySelection()) await refreshVideos(null);
    clearVisibleInterval(state.processingTimer);
    state.processingTimer = setVisibleInterval(refreshProcessingStatus, 2500);
    refreshProcessingStatus();
    clearVisibleInterval(state.jobBadgeTimer);
    state.jobBadgeTimer = setVisibleInterval(refreshJobBadge, 10000);
    refreshJobBadge();
    clearInterval(state.elapsedTimer!);
    state.elapsedTimer = setInterval(tickElapsedLabels, 1000);
  } catch (error: unknown) {
    $("#authGate").hidden = false;
    $<HTMLDivElement>("#appShell").hidden = true;
    $<HTMLParagraphElement>("#authMessage").textContent = `Vidora 無法連線：${(error as Error).message}`;
  }
}
bootstrap();
